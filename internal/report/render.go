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
	"math"

	"sort"
	"strings"
	"sync"

	"github.com/tideecho/tideecho/internal/model"
)

const (
	pageWidth = 1000
	pageMinH  = 320
)

// Palette shared with the web workspace: night header, indigo→violet→cyan
// accents and semantic green/amber/red states.
var (
	textColor    = color.RGBA{0x13, 0x1a, 0x2e, 0xff}
	mutedColor   = color.RGBA{0x6e, 0x76, 0x90, 0xff}
	successColor = color.RGBA{0x16, 0xa3, 0x4a, 0xff}
	failureColor = color.RGBA{0xdc, 0x26, 0x26, 0xff}
	warningColor = color.RGBA{0xd9, 0x77, 0x06, 0xff}
	ruleColor    = color.RGBA{0xe6, 0xe8, 0xf0, 0xff}
	canvasColor  = color.RGBA{0xff, 0xff, 0xff, 0xff}
	nightColor   = color.RGBA{0x11, 0x13, 0x2a, 0xff}
	lavender     = color.RGBA{0xa5, 0xb4, 0xfc, 0xff}
	headerMuted  = color.RGBA{0xc7, 0xcd, 0xfb, 0xff}
	accentStops  = []color.RGBA{{0x63, 0x66, 0xf1, 0xff}, {0x8b, 0x5c, 0xf6, 0xff}, {0x06, 0xb6, 0xd4, 0xff}}
	headerStops  = []color.RGBA{{0x24, 0x1f, 0x5c, 0xff}, {0x11, 0x13, 0x2a, 0xff}, {0x0a, 0x33, 0x44, 0xff}}
)

// gradRect fills a horizontal linear gradient through evenly spaced stops.
func (c sheetCanvas) gradRect(x, y, w, h int, stops []color.RGBA) {
	if c.img == nil || w <= 0 || h <= 0 || len(stops) == 0 {
		return
	}
	for i := 0; i < w; i++ {
		t := float64(i) / float64(max(1, w-1)) * float64(len(stops)-1)
		k := min(len(stops)-2, int(t))
		if len(stops) == 1 {
			c.rect(x+i, y, 1, h, stops[0])
			continue
		}
		f := t - float64(k)
		a, b := stops[k], stops[k+1]
		mix := func(p, q uint8) uint8 { return uint8(float64(p) + (float64(q)-float64(p))*f + 0.5) }
		c.rect(x+i, y, 1, h, color.RGBA{mix(a.R, b.R), mix(a.G, b.G), mix(a.B, b.B), 255})
	}
}

// roundRect fills a rectangle with anti-aliased rounded corners.
func (c sheetCanvas) roundRect(x, y, w, h, r int, col color.RGBA) {
	if c.img == nil || w <= 0 || h <= 0 {
		return
	}
	r = min(r, w/2, h/2)
	b := c.img.Bounds()
	for py := max(y, b.Min.Y); py < min(y+h, b.Max.Y); py++ {
		for px := max(x, b.Min.X); px < min(x+w, b.Max.X); px++ {
			cover := 1.0
			cx, cy := -1.0, -1.0
			switch {
			case px < x+r && py < y+r:
				cx, cy = float64(x+r), float64(y+r)
			case px >= x+w-r && py < y+r:
				cx, cy = float64(x+w-r), float64(y+r)
			case px < x+r && py >= y+h-r:
				cx, cy = float64(x+r), float64(y+h-r)
			case px >= x+w-r && py >= y+h-r:
				cx, cy = float64(x+w-r), float64(y+h-r)
			}
			if cx >= 0 {
				dx, dy := float64(px)+0.5-cx, float64(py)+0.5-cy
				cover = math.Max(0, math.Min(1, float64(r)-math.Sqrt(dx*dx+dy*dy)+0.5))
			}
			if cover <= 0 {
				continue
			}
			o := c.img.PixOffset(px, py)
			a := cover
			c.img.Pix[o] = uint8(float64(col.R)*a + float64(c.img.Pix[o])*(1-a) + 0.5)
			c.img.Pix[o+1] = uint8(float64(col.G)*a + float64(c.img.Pix[o+1])*(1-a) + 0.5)
			c.img.Pix[o+2] = uint8(float64(col.B)*a + float64(c.img.Pix[o+2])*(1-a) + 0.5)
			c.img.Pix[o+3] = 255
		}
	}
}

// pill draws a rounded label and returns its width.
func (c sheetCanvas) pill(x, y, size int, text string, bg, fg color.RGBA) int {
	pad := size * 3 / 4
	w := int(c.face.measure(text, size)) + 2*pad + 2
	h := size + size*3/4
	c.roundRect(x, y, w, h, h/2, bg)
	c.text(x+pad, y+(h-size)/2-size/8, size, text, fg)
	return w
}

// header paints the night banner with the brand accent strip along its base.
func (c sheetCanvas) header(w, h int) {
	c.gradRect(0, 0, w, h, headerStops)
	c.gradRect(0, h-4, w, 4, accentStops)
}

// stateTone maps a task state to the pill colour.
func stateTone(state model.TaskState) color.RGBA {
	switch state {
	case model.TaskCompleted:
		return successColor
	case model.TaskFailed:
		return failureColor
	case model.TaskPartial:
		return warningColor
	default:
		return color.RGBA{0x64, 0x74, 0x8b, 0xff}
	}
}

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
	return keyOut(im)
})
var reportMark = sync.OnceValue(func() image.Image {
	mark, err := png.Decode(bytes.NewReader(markPNG))
	if err != nil {
		panic(err)
	}
	return keyOut(mark)
})

// keyOut makes the flat backdrop of the bundled artwork transparent so the
// mascot sits on any header colour. Only the region connected to the image
// border is removed, so dark outlines inside the drawing are kept.
func keyOut(src image.Image) *image.NRGBA {
	b := src.Bounds()
	out := image.NewNRGBA(b)
	draw.Draw(out, b, src, b.Min, draw.Src)
	key := out.NRGBAAt(b.Min.X, b.Min.Y)
	dist := func(x, y int) float64 {
		c := out.NRGBAAt(x, y)
		dr, dg, db := float64(c.R)-float64(key.R), float64(c.G)-float64(key.G), float64(c.B)-float64(key.B)
		return math.Sqrt(dr*dr + dg*dg + db*db)
	}
	const hard, soft = 26.0, 70.0
	seen := make([]bool, b.Dx()*b.Dy())
	var queue []image.Point
	push := func(x, y int) {
		if x < b.Min.X || y < b.Min.Y || x >= b.Max.X || y >= b.Max.Y {
			return
		}
		i := (y-b.Min.Y)*b.Dx() + x - b.Min.X
		if seen[i] {
			return
		}
		seen[i] = true
		d := dist(x, y)
		if d >= soft {
			return
		}
		c := out.NRGBAAt(x, y)
		if d <= hard {
			c.A = 0
			queue = append(queue, image.Point{x, y})
		} else {
			c.A = uint8(255 * (d - hard) / (soft - hard))
		}
		out.SetNRGBA(x, y, c)
	}
	for x := b.Min.X; x < b.Max.X; x++ {
		push(x, b.Min.Y)
		push(x, b.Max.Y-1)
	}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		push(b.Min.X, y)
		push(b.Max.X-1, y)
	}
	for len(queue) > 0 {
		p := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		push(p.X+1, p.Y)
		push(p.X-1, p.Y)
		push(p.X, p.Y+1)
		push(p.X, p.Y-1)
	}
	return out
}

func (c sheetCanvas) brand(x, y int) {
	if c.img == nil {
		return
	}
	draw.Draw(c.img, image.Rect(x, y, x+48, y+48), reportMark(), image.Point{}, draw.Over)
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
	pal := color.Palette{canvasColor, sea, sheetInk, sheetTeal, sheetBlue, failureColor, warningColor, successColor, nightColor}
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

// failureText shows the readable message and keeps the machine code only as a
// fallback when no message exists.
func failureText(f *model.Failure) string {
	if f.Message != "" {
		return f.Message
	}
	return f.Code
}
