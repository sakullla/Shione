package report

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"
	"sync"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/regionflags"
)

const (
	singleNarrowWidth = 720
	singleWideWidth   = 880
	pageMinH          = 320
)

// Unified crisp light-document palette shared across all report layouts.
var (
	sheetPaper     = color.RGBA{0xf8, 0xfa, 0xfc, 0xff} // #F8FAFC canvas
	canvasColor    = color.RGBA{0xff, 0xff, 0xff, 0xff} // #FFFFFF card & header
	tableHeadBg    = color.RGBA{0xf1, 0xf5, 0xf9, 0xff} // #F1F5F9 header / subtle surface
	rowStripeBg    = color.RGBA{0xfa, 0xfb, 0xfd, 0xff} // #FAFBFD alternate row
	ruleColor      = color.RGBA{0xed, 0xf2, 0xf7, 0xff} // #EDF2F7 row divider
	cardBorder     = color.RGBA{0xe2, 0xe8, 0xf0, 0xff} // #E2E8F0 fine border
	borderStrong   = color.RGBA{0xcb, 0xd5, 0xe1, 0xff} // #CBD5E1 chart baseline / strong border
	textColor      = color.RGBA{0x0f, 0x17, 0x2a, 0xff} // #0F172A primary ink
	sheetInk       = textColor
	inkSecondary   = color.RGBA{0x47, 0x55, 0x69, 0xff} // #475569 secondary ink
	mutedColor     = color.RGBA{0x64, 0x74, 0x8b, 0xff} // #64748B muted ink
	subtleMuted    = color.RGBA{0x94, 0xa3, 0xb8, 0xff} // #94A3B8 weak meta / footer
	accentBlue     = color.RGBA{0x25, 0x63, 0xeb, 0xff} // #2563EB single brand accent
	successColor   = color.RGBA{0x05, 0x96, 0x69, 0xff} // #059669 success
	warningColor   = color.RGBA{0xb4, 0x53, 0x09, 0xff} // #B45309 warning
	orangeColor    = color.RGBA{0xc2, 0x41, 0x0c, 0xff} // #C2410C high latency / restricted
	failureColor   = color.RGBA{0xdc, 0x26, 0x26, 0xff} // #DC2626 failure
	infoColor      = color.RGBA{0x02, 0x84, 0xc7, 0xff} // #0284C7 info / download speed
	speedDownColor = infoColor
	speedUpColor   = color.RGBA{0x4f, 0x46, 0xe5, 0xff} // #4F46E5 upload speed
)

func blendPixel(img *image.RGBA, x, y int, col color.RGBA, alpha float64) {
	if img == nil || alpha <= 0 {
		return
	}
	b := img.Bounds()
	if x < b.Min.X || x >= b.Max.X || y < b.Min.Y || y >= b.Max.Y {
		return
	}
	if alpha > 1 {
		alpha = 1
	}
	o := img.PixOffset(x, y)
	img.Pix[o] = uint8(float64(col.R)*alpha + float64(img.Pix[o])*(1-alpha) + 0.5)
	img.Pix[o+1] = uint8(float64(col.G)*alpha + float64(img.Pix[o+1])*(1-alpha) + 0.5)
	img.Pix[o+2] = uint8(float64(col.B)*alpha + float64(img.Pix[o+2])*(1-alpha) + 0.5)
	img.Pix[o+3] = 255
}

func cornerDist(px, py, x, y, w, h, r int) (float64, bool) {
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
	if cx < 0 {
		return 0, false
	}
	dx, dy := float64(px)+0.5-cx, float64(py)+0.5-cy
	return math.Sqrt(dx*dx + dy*dy), true
}

// roundRectAlpha fills a rounded rectangle with an alpha multiplier in [0, 1].
func (c sheetCanvas) roundRectAlpha(x, y, w, h, r int, col color.RGBA, alpha float64) {
	if c.img == nil || w <= 0 || h <= 0 || alpha <= 0 {
		return
	}
	r = min(r, w/2, h/2)
	b := c.img.Bounds()
	y0, y1 := max(y, b.Min.Y), min(y+h, b.Max.Y)
	x0, x1 := max(x, b.Min.X), min(x+w, b.Max.X)
	for py := y0; py < y1; py++ {
		for px := x0; px < x1; px++ {
			cover := 1.0
			if d, inCorner := cornerDist(px, py, x, y, w, h, r); inCorner {
				cover = math.Max(0, math.Min(1, float64(r)-d+0.5))
			}
			if cover <= 0 {
				continue
			}
			blendPixel(c.img, px, py, col, cover*alpha)
		}
	}
}

// roundRect fills a rectangle with anti-aliased rounded corners.
func (c sheetCanvas) roundRect(x, y, w, h, r int, col color.RGBA) {
	c.roundRectAlpha(x, y, w, h, r, col, float64(col.A)/255.0)
}

// roundRectBorder fills a rounded rectangle and strokes an anti-aliased 1px inner border.
func (c sheetCanvas) roundRectBorder(x, y, w, h, r int, fill, border color.RGBA) {
	if c.img == nil || w <= 0 || h <= 0 {
		return
	}
	r = min(r, w/2, h/2)
	b := c.img.Bounds()
	y0, y1 := max(y, b.Min.Y), min(y+h, b.Max.Y)
	x0, x1 := max(x, b.Min.X), min(x+w, b.Max.X)
	fillA := float64(fill.A) / 255.0
	borderA := float64(border.A) / 255.0
	for py := y0; py < y1; py++ {
		for px := x0; px < x1; px++ {
			var outer, inner float64
			if d, inCorner := cornerDist(px, py, x, y, w, h, r); inCorner {
				outer = math.Max(0, math.Min(1, float64(r)-d+0.5))
				inner = math.Max(0, math.Min(1, float64(r-1)-d+0.5))
			} else {
				outer = 1.0
				if px == x || px == x+w-1 || py == y || py == y+h-1 {
					inner = 0.0
				} else {
					inner = 1.0
				}
			}
			if outer <= 0 {
				continue
			}
			if inner > 0 && fillA > 0 {
				blendPixel(c.img, px, py, fill, inner*fillA)
			}
			ring := outer - inner
			if ring > 0 && borderA > 0 {
				// Composite border over fill when fill is opaque so the border stays crisp.
				if fillA > 0 && inner < outer {
					blendPixel(c.img, px, py, fill, ring*fillA)
				}
				blendPixel(c.img, px, py, border, ring*borderA)
			}
		}
	}
}

// card draws a flat crisp white card with a 1px border, using a fast interior
// fill so tall multi-hundred-node tables render quickly across 256px bands.
func (c sheetCanvas) card(x, y, w, h, r int) {
	if c.img == nil || w <= 0 || h <= 0 {
		return
	}
	b := c.img.Bounds()
	if y+h <= b.Min.Y || y >= b.Max.Y {
		return
	}
	inner := image.Rect(x, y, x+w, y+h).Inset(max(1, r))
	if inner.Empty() {
		c.roundRectBorder(x, y, w, h, r, canvasColor, cardBorder)
		return
	}
	c.rect(inner.Min.X, inner.Min.Y, inner.Dx(), inner.Dy(), canvasColor)
	outer := image.Rect(x, y, x+w, y+h)
	for _, strip := range [...]image.Rectangle{
		image.Rect(outer.Min.X, outer.Min.Y, outer.Max.X, inner.Min.Y),
		image.Rect(outer.Min.X, inner.Max.Y, outer.Max.X, outer.Max.Y),
		image.Rect(outer.Min.X, inner.Min.Y, inner.Min.X, inner.Max.Y),
		image.Rect(inner.Max.X, inner.Min.Y, outer.Max.X, inner.Max.Y),
	} {
		if strip.Overlaps(b) {
			sheetCanvas{c.img.SubImage(strip).(*image.RGBA), c.face}.roundRectBorder(x, y, w, h, r, canvasColor, cardBorder)
		}
	}
}

// circle fills an anti-aliased circle centered at (cx, cy) with radius r.
func (c sheetCanvas) circle(cx, cy, r float64, col color.RGBA) {
	if c.img == nil || r <= 0 {
		return
	}
	b := c.img.Bounds()
	if cy+r+1 < float64(b.Min.Y) || cy-r-1 >= float64(b.Max.Y) {
		return
	}
	x0, x1 := int(math.Floor(cx-r-1)), int(math.Ceil(cx+r+1))
	y0, y1 := max(b.Min.Y, int(math.Floor(cy-r-1))), min(b.Max.Y-1, int(math.Ceil(cy+r+1)))
	a := float64(col.A) / 255.0
	for py := y0; py <= y1; py++ {
		for px := x0; px <= x1; px++ {
			dx, dy := float64(px)+0.5-cx, float64(py)+0.5-cy
			cover := math.Max(0, math.Min(1, r-math.Sqrt(dx*dx+dy*dy)+0.5))
			if cover > 0 {
				blendPixel(c.img, px, py, col, cover*a)
			}
		}
	}
}

// lineSegment draws an anti-aliased line segment clipped to the current band.
func (c sheetCanvas) lineSegment(x0, y0, x1, y1, thickness float64, col color.RGBA, alpha float64) {
	if c.img == nil || thickness <= 0 || alpha <= 0 {
		return
	}
	r := thickness / 2.0
	b := c.img.Bounds()
	minY := max(b.Min.Y, int(math.Floor(math.Min(y0, y1)-r-1)))
	maxY := min(b.Max.Y-1, int(math.Ceil(math.Max(y0, y1)+r+1)))
	if minY > maxY {
		return
	}
	minX := max(b.Min.X, int(math.Floor(math.Min(x0, x1)-r-1)))
	maxX := min(b.Max.X-1, int(math.Ceil(math.Max(x0, x1)+r+1)))
	vx, vy := x1-x0, y1-y0
	lenSq := vx*vx + vy*vy
	for py := minY; py <= maxY; py++ {
		for px := minX; px <= maxX; px++ {
			fx, fy := float64(px)+0.5, float64(py)+0.5
			t := 0.0
			if lenSq > 0 {
				t = ((fx-x0)*vx + (fy-y0)*vy) / lenSq
				if t < 0 {
					t = 0
				} else if t > 1 {
					t = 1
				}
			}
			dx, dy := fx-(x0+t*vx), fy-(y0+t*vy)
			d := math.Sqrt(dx*dx + dy*dy)
			cover := math.Max(0, math.Min(1, r-d+0.5))
			if cover > 0 {
				blendPixel(c.img, px, py, col, cover*alpha)
			}
		}
	}
}

// sheetHeader draws a clean pure-white top header bar with a crisp 1px bottom rule.
func (c sheetCanvas) sheetHeader(w, h int) {
	if c.img == nil || w <= 0 || h <= 0 {
		return
	}
	c.rect(0, 0, w, h-1, canvasColor)
	c.rect(0, h-1, w, 1, cardBorder)
}

// brandWordmark renders the understated text-only Shione identifier on the right side of a header.
func (c sheetCanvas) brandWordmark(rightX, boxY, boxH int) {
	c.textRightMidW(rightX, boxY, boxH, 13, weightSemiBold, "Shione", subtleMuted)
}

// pill draws a rounded status badge with a leading indicator dot and centered text.
func (c sheetCanvas) pill(x, y, h, size int, text string, bg, border, fg, dot color.RGBA) int {
	padL := 10
	if dot.A > 0 {
		padL = 20
	}
	padR := 10
	tw := int(math.Ceil(c.face.measureW(text, size, weightSemiBold)))
	w := tw + padL + padR
	c.roundRectBorder(x, y, w, h, h/2, bg, border)
	if dot.A > 0 {
		c.circle(float64(x+10), float64(y)+float64(h)/2.0, 3.0, dot)
	}
	c.textMidW(x+padL, y, h, size, weightSemiBold, text, fg)
	return w
}

// tag draws a sleek compact chip (protocol, ASN, address family) and returns its width.
func (c sheetCanvas) tag(x, y, h, size int, text string, bg, border, fg color.RGBA) int {
	pad := 7
	tw := int(math.Ceil(c.face.measureW(text, size, weightMedium)))
	w := tw + pad*2
	c.roundRectBorder(x, y, w, h, 5, bg, border)
	c.textMidW(x+pad, y, h, size, weightMedium, text, fg)
	return w
}

type pillColors struct {
	bg, border, fg, dot color.RGBA
}

// lightStatePillColors returns high-contrast semantic pill styling for light headers.
func lightStatePillColors(state model.TaskState) pillColors {
	switch state {
	case model.TaskCompleted:
		return pillColors{
			bg:     color.RGBA{0xec, 0xfd, 0xf5, 0xff},
			border: color.RGBA{0xa7, 0xf3, 0xd0, 0xff},
			fg:     color.RGBA{0x04, 0x78, 0x57, 0xff},
			dot:    successColor,
		}
	case model.TaskFailed:
		return pillColors{
			bg:     color.RGBA{0xfe, 0xf2, 0xf2, 0xff},
			border: color.RGBA{0xfe, 0xca, 0xca, 0xff},
			fg:     color.RGBA{0xb9, 0x1c, 0x1c, 0xff},
			dot:    failureColor,
		}
	case model.TaskPartial:
		return pillColors{
			bg:     color.RGBA{0xff, 0xfb, 0xeb, 0xff},
			border: color.RGBA{0xfd, 0xe6, 0x8a, 0xff},
			fg:     warningColor,
			dot:    color.RGBA{0xd9, 0x77, 0x06, 0xff},
		}
	default:
		return pillColors{
			bg:     tableHeadBg,
			border: borderStrong,
			fg:     inkSecondary,
			dot:    mutedColor,
		}
	}
}

// lossColor maps packet-loss percentages consistently across single-node and matrix reports.
func lossColor(pct float64) color.RGBA {
	switch {
	case pct >= 50:
		return failureColor
	case pct > 0:
		return warningColor
	default:
		return successColor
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

// RenderView draws one report view and returns PNG bytes using constant-memory
// banded streaming so large unpaginated node lists never spike heap usage.
func RenderView(view model.ReportView) ([]byte, error) {
	face, err := loadedFont()
	if err != nil {
		return nil, err
	}
	width := singleNarrowWidth
	var drawBand func(band *image.RGBA)
	var height int

	regular, topology := reportSections(view)
	if topology && len(regular.Nodes) == 0 {
		width = topoWidth
		prepared := prepareTopology(face, view, width, true)
		height = max(pageMinH, prepared.draw(nil, face, view))
		drawBand = func(band *image.RGBA) {
			prepared.draw(band, face, view)
		}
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
		preparedMatrix := matrix.prepare(face, regular)
		matrixH := preparedMatrix.draw(nil, face, regular)
		if !topology {
			height = max(pageMinH, matrixH)
			drawBand = func(band *image.RGBA) {
				preparedMatrix.draw(band, face, regular)
			}
		} else {
			preparedTopo := prepareTopology(face, view, width, false)
			topoH := preparedTopo.draw(nil, face, view)
			height = max(pageMinH, matrixH+topoH)
			drawBand = func(band *image.RGBA) {
				b := band.Bounds()
				if b.Min.Y < matrixH {
					preparedMatrix.draw(band, face, regular)
				}
				if b.Max.Y > matrixH {
					ov0 := max(b.Min.Y, matrixH)
					ov1 := b.Max.Y
					off := (ov0 - b.Min.Y) * band.Stride
					bottom := &image.RGBA{
						Pix:    band.Pix[off : off+(ov1-ov0)*band.Stride],
						Stride: band.Stride,
						Rect:   image.Rect(0, ov0-matrixH, width, ov1-matrixH),
					}
					preparedTopo.draw(bottom, face, view)
				}
			}
		}
	} else {
		width = nodeSheetWidth(view)
		height = max(pageMinH, drawNodeSheet(nil, face, view, width))
		drawBand = func(band *image.RGBA) {
			drawNodeSheet(band, face, view, width)
		}
	}

	if height > maxRenderHeight {
		return nil, fmt.Errorf("报告过大，请减少节点数或指定分页大小")
	}
	data, err := encodeBandedPNG(width, height, drawBand)
	if err != nil {
		return nil, fmt.Errorf("report: encode PNG: %w", err)
	}
	return data, nil
}

// RenderPages renders every page of a result. By default (opts.PageSize <= 0),
// all nodes render onto a single unpaginated image; an explicit positive
// PageSize splits the result across pages.
func RenderPages(result model.ResultSet, opts Options) ([]PNGPage, error) {
	size := EffectivePageSize(opts.PageSize, len(result.NodeOrder))
	total := model.NewPage(0, size, len(result.NodeOrder)).TotalPages
	pages := make([]PNGPage, 0, total)
	for i := 0; i < total; i++ {
		p, err := RenderPage(result, model.NewPage(i, size, len(result.NodeOrder)), opts)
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
	return wrapTextW(face, text, size, weightRegular, maxWidth)
}

var reportLineBreaks = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ")

func wrapTextW(face *fontFace, text string, size, weight, maxWidth int) []string {
	text = reportLineBreaks.Replace(text)
	var out []string
	start, width := 0, 0.0
	for i := 0; i < len(text); {
		token, _, r, _ := regionflags.Next(text[i:])
		advance := face.measureW(token, size, weight)
		if i > start && width+advance > float64(maxWidth) {
			out = append(out, text[start:i])
			start, width = i, 0
			if r == ' ' {
				i += len(token)
				start = i
				continue
			}
		}
		width += advance
		i += len(token)
	}
	if start < len(text) || len(out) == 0 {
		out = append(out, text[start:])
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
