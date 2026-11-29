package report

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"strings"
	"sync"

	"github.com/tideecho/tideecho/internal/model"
)

const (
	pageWidth  = 1000
	pagePad    = 30
	pageMinH   = 320
	accentBarH = 6
)

var (
	textColor    = color.RGBA{0x1f, 0x23, 0x28, 0xff}
	mutedColor   = color.RGBA{0x5c, 0x66, 0x70, 0xff}
	successColor = color.RGBA{0x1a, 0x7f, 0x37, 0xff}
	failureColor = color.RGBA{0xcf, 0x22, 0x2e, 0xff}
	warningColor = color.RGBA{0x9a, 0x67, 0x00, 0xff}
	accentColor  = color.RGBA{0x09, 0x69, 0xda, 0xff}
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

// RenderView draws one report view and returns PNG bytes.
func RenderView(view model.ReportView) ([]byte, error) {
	face, err := loadedFont()
	if err != nil {
		return nil, err
	}
	type renderRow struct {
		text string
		size int
		col  color.RGBA
		y    float64
	}
	var rows []renderRow
	var rules []float64
	y := float64(pagePad)
	contentWidth := pageWidth - 2*pagePad
	for _, line := range Lines(view) {
		size, col, gap, rule := styleFor(line)
		if line.Kind == "blank" {
			y += 12
			continue
		}
		if rule {
			y += float64(gap) / 2
			rules = append(rules, y)
			y += 10
		} else if gap > 0 {
			y += float64(gap)
		}
		for _, part := range wrapText(face, line.Text, size, contentWidth) {
			rows = append(rows, renderRow{text: part, size: size, col: col, y: y})
			y += lineHeight(size)
		}
	}
	height := int(math.Ceil(y)) + pagePad
	if height < pageMinH {
		height = pageMinH
	}
	img := image.NewRGBA(image.Rect(0, 0, pageWidth, height))
	draw.Draw(img, img.Bounds(), &image.Uniform{C: canvasColor}, image.Point{}, draw.Src)
	// Left accent bar.
	for py := 0; py < accentBarH; py++ {
		for px := 0; px < pageWidth; px++ {
			img.SetRGBA(px, py, accentColor)
		}
	}
	for _, ry := range rules {
		drawRule(img, pagePad, pageWidth-pagePad, int(math.Round(ry)))
	}
	for _, row := range rows {
		face.drawText(img, pagePad, row.y, row.text, row.size, row.col)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, fmt.Errorf("report: encode PNG: %w", err)
	}
	return buf.Bytes(), nil
}

// RenderPages renders every page of a result. The number of images equals the
// pagination of result.NodeOrder; a single image is returned for an empty
// result so the task-level failure reason still has a report.
func RenderPages(result model.ResultSet, opts Options) ([]PNGPage, error) {
	views := BuildViews(result, opts)
	pages := make([]PNGPage, 0, len(views))
	for _, view := range views {
		data, err := RenderView(view)
		if err != nil {
			return nil, err
		}
		pages = append(pages, PNGPage{
			Index: view.Page.Index, Total: view.Page.TotalPages,
			NodeCount: len(view.Nodes), PNG: data,
		})
	}
	return pages, nil
}

func styleFor(line Line) (size int, col color.RGBA, gap int, rule bool) {
	switch line.Kind {
	case "title":
		return 25, accentColor, 0, true
	case "meta":
		return 15, mutedColor, 1, false
	case "heading":
		return 18, textColor, 10, true
	case "success":
		return 15, successColor, 0, false
	case "failure":
		return 15, failureColor, 0, false
	case "warning":
		return 15, warningColor, 0, false
	case "muted":
		return 14, mutedColor, 0, false
	case "legend":
		return 13, mutedColor, 10, true
	default:
		return 15, textColor, 0, false
	}
}

func lineHeight(size int) float64 {
	return math.Ceil(float64(size)*1.45) + 2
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
	for _, r := range text {
		if current.Len() > 0 && face.measure(current.String()+string(r), size) > float64(maxWidth) {
			out = append(out, current.String())
			current.Reset()
			if r == ' ' {
				continue
			}
		}
		current.WriteRune(r)
	}
	if current.Len() > 0 {
		out = append(out, current.String())
	}
	if len(out) == 0 {
		out = []string{""}
	}
	return out
}

func drawRule(img *image.RGBA, x0, x1, y int) {
	if y < 0 || y >= img.Bounds().Max.Y {
		return
	}
	for x := x0; x < x1; x++ {
		if x < 0 || x >= img.Bounds().Max.X {
			continue
		}
		img.SetRGBA(x, y, ruleColor)
	}
}
