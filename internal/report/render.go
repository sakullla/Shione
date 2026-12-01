package report

import (
	"bytes"
	_ "embed"
	"fmt"
	"github.com/tideecho/tideecho/internal/regionflags"
	"image"
	"image/color"
	"image/draw"
	"image/png"

	"sort"
	"strings"
	"sync"

	"github.com/tideecho/tideecho/internal/model"
)

const (
	pageWidth = 1000
	pageMinH  = 320
)

var (
	textColor    = color.RGBA{0x1f, 0x23, 0x28, 0xff}
	mutedColor   = color.RGBA{0x5c, 0x66, 0x70, 0xff}
	successColor = color.RGBA{0x1a, 0x7f, 0x37, 0xff}
	failureColor = color.RGBA{0xcf, 0x22, 0x2e, 0xff}
	warningColor = color.RGBA{0x9a, 0x67, 0x00, 0xff}
	ruleColor    = color.RGBA{0xd0, 0xd7, 0xde, 0xff}
	canvasColor  = color.RGBA{0xff, 0xff, 0xff, 0xff}
)

var (
	fontOnce    sync.Once
	parsedFont  *fontFace
	fontLoadErr error
)

func loadedFont() (*fontFace, error) {
	fontOnce.Do(func() {
		parsedFont, fontLoadErr = parseFont(embeddedFont)
	})
	return parsedFont, fontLoadErr
}

//go:embed assets/mark.png
var markPNG []byte

//go:embed assets/portrait.png
var portraitPNG []byte
var reportPortrait = sync.OnceValue(func() image.Image {
	im, err := png.Decode(bytes.NewReader(portraitPNG))
	if err != nil {
		panic(err)
	}
	return im
})
var reportMark = sync.OnceValue(func() image.Image {
	mark, err := png.Decode(bytes.NewReader(markPNG))
	if err != nil {
		panic(err)
	}
	return mark
})

func (c sheetCanvas) brand(x, y int) {
	if c.img == nil {
		return
	}
	draw.Draw(c.img, image.Rect(x, y, x+48, y+48), reportMark(), image.Point{}, draw.Src)
	c.text(x+52, y+10, 21, "Shione", canvasColor)
}

// RenderView draws one report view and returns PNG bytes.
func RenderView(view model.ReportView) ([]byte, error) {
	face, err := loadedFont()
	if err != nil {
		return nil, err
	}
	layout := drawNodeSheet
	width := pageWidth
	regular, topology := reportSections(view)
	if topology && len(regular.Nodes) == 0 {
		width, layout = topoWidth, drawTopology
	} else if !singleSite(view) {
		hasService := false
		for _, n := range regular.Nodes {
			for _, m := range n.Metrics {
				if strings.HasPrefix(m.ItemID, "service.") {
					hasService = true
					break
				}
			}
		}
		if hasService {
			regular.Title = "汐音 · 服务解锁测试"
			for i := range regular.Nodes {
				regular.Nodes[i].Entrance = ""
			}
		}
		matrix := sizeMatrix(face, regular)
		width = matrix.width
		if topology {
			width = max(width, topoWidth)
			extra := width - matrix.width
			if extra > 0 && len(matrix.columns) > 0 {
				matrix.name += extra / 4
				extra -= extra / 4
				for i := range matrix.columns {
					inc := extra / (len(matrix.columns) - i)
					matrix.columns[i] += inc
					extra -= inc
				}
				matrix.width = width
			}
		}
		layout = func(img *image.RGBA, f *fontFace, v model.ReportView) int {
			h := matrix.draw(img, f, regular)
			if !topology {
				return h
			}
			var bottom *image.RGBA
			if img != nil {
				bottom = &image.RGBA{Pix: img.Pix[img.PixOffset(0, h):], Stride: img.Stride, Rect: image.Rect(0, 0, width, img.Rect.Dy()-h)}
			}
			return h + drawTopology(bottom, f, v)
		}
	}
	height := max(pageMinH, layout(nil, face, view))
	if int64(width)*int64(height) > 64<<20 {
		return nil, fmt.Errorf("报告过大，请减少每页节点数")
	}
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(img, img.Bounds(), &image.Uniform{C: canvasColor}, image.Point{}, draw.Src)
	layout(img, face, view)
	var buf bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.BestCompression}
	if err := encoder.Encode(&buf, indexedReport(img)); err != nil {
		return nil, fmt.Errorf("report: encode PNG: %w", err)
	}
	return buf.Bytes(), nil
}

// Report backgrounds are flat. Keep frequent colors exact and map antialiased
// edge pixels to the nearest palette entry so the original PNG travels well on mobile.
func indexedReport(src *image.RGBA) *image.Paletted {
	type swatch struct {
		color color.RGBA
		count int
	}
	hist := map[color.RGBA]int{}
	for y := 0; y < src.Bounds().Dy(); y++ {
		for x := 0; x < src.Bounds().Dx(); x++ {
			hist[src.RGBAAt(x, y)]++
		}
	}
	swatches := make([]swatch, 0, len(hist))
	for col, n := range hist {
		swatches = append(swatches, swatch{col, n})
	}
	sort.Slice(swatches, func(i, j int) bool {
		a, b := swatches[i], swatches[j]
		if a.count != b.count {
			return a.count > b.count
		}
		if a.color.R != b.color.R {
			return a.color.R < b.color.R
		}
		if a.color.G != b.color.G {
			return a.color.G < b.color.G
		}
		return a.color.B < b.color.B
	})
	pal := color.Palette{canvasColor, sea, sheetInk, sheetTeal, sheetBlue, failureColor, warningColor}
	index := make(map[color.RGBA]uint8, len(hist))
	for i, c := range pal {
		index[c.(color.RGBA)] = uint8(i)
	}
	for _, s := range swatches {
		if _, ok := index[s.color]; ok {
			continue
		}
		if len(pal) < 256 {
			index[s.color] = uint8(len(pal))
			pal = append(pal, s.color)
		} else {
			index[s.color] = uint8(pal.Index(s.color))
		}
	}
	dst := image.NewPaletted(src.Bounds(), pal)
	for y := 0; y < src.Bounds().Dy(); y++ {
		for x := 0; x < src.Bounds().Dx(); x++ {
			dst.Pix[y*dst.Stride+x] = index[src.RGBAAt(x, y)]
		}
	}
	return dst
}

// RenderPages renders every page of a result. The number of images equals the
// pagination of result.NodeOrder; a single image is returned for an empty
// result so the task-level failure reason still has a report.
func RenderPages(result model.ResultSet, opts Options) ([]PNGPage, error) {
	total := model.NewPage(0, opts.PageSize, len(result.NodeOrder)).TotalPages
	pages := make([]PNGPage, 0, total)
	for i := 0; i < total; i++ {
		p, err := RenderPage(result, model.NewPage(i, opts.PageSize, len(result.NodeOrder)), opts)
		if err != nil {
			return nil, err
		}
		pages = append(pages, p)
	}
	return pages, nil
}

// RenderPage renders only the requested slice of nodes.
func RenderPage(result model.ResultSet, page model.Page, opts Options) (PNGPage, error) {
	view := BuildView(result, page, opts)
	data, err := RenderView(view)
	return PNGPage{Index: page.Index, Total: page.TotalPages, NodeCount: len(view.Nodes), PNG: data}, err
}

func wrapText(face *fontFace, text string, size, maxWidth int) []string {
	text = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ").Replace(text)
	if text == "" {
		return []string{""}
	}
	if face.measure(text, size) <= float64(maxWidth) {
		return []string{text}
	}
	var out []string
	var current strings.Builder
	for text != "" {
		token, rest, r, _ := regionflags.Next(text)
		text = rest
		if current.Len() > 0 && face.measure(current.String()+token, size) > float64(maxWidth) {
			out = append(out, current.String())
			current.Reset()
			if r == ' ' {
				continue
			}
		}
		current.WriteString(token)
	}
	if current.Len() > 0 {
		out = append(out, current.String())
	}
	if len(out) == 0 {
		out = []string{""}
	}
	return out
}
