package report

import (
	"bytes"
	_ "embed"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"strings"
	"sync"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/regionflags"
)

const (
	pageWidth = 1000
	pageMinH  = 320
)

// Unified palette shared with the web workspace: deep night header with
// indigo/violet/cyan ambient glow, cool slate paper, crisp white cards and
// harmonious semantic states.
var (
	textColor    = color.RGBA{0x0f, 0x17, 0x2a, 0xff}
	inkSecondary = color.RGBA{0x33, 0x41, 0x55, 0xff}
	mutedColor   = color.RGBA{0x64, 0x74, 0x8b, 0xff}
	subtleMuted  = color.RGBA{0x94, 0xa3, 0xb8, 0xff}
	successColor = color.RGBA{0x05, 0x96, 0x69, 0xff}
	failureColor = color.RGBA{0xdc, 0x26, 0x26, 0xff}
	warningColor = color.RGBA{0xd9, 0x77, 0x06, 0xff}
	orangeColor  = color.RGBA{0xea, 0x58, 0x0c, 0xff}
	infoColor    = color.RGBA{0x02, 0x84, 0xc7, 0xff}
	ruleColor    = color.RGBA{0xed, 0xf0, 0xf6, 0xff}
	cardBorder   = color.RGBA{0xe2, 0xe7, 0xf1, 0xff}
	canvasColor  = color.RGBA{0xff, 0xff, 0xff, 0xff}
	tableHeadBg  = color.RGBA{0xf7, 0xf9, 0xfc, 0xff}
	rowStripeBg  = color.RGBA{0xfa, 0xfb, 0xfd, 0xff}
	nightColor   = color.RGBA{0x0b, 0x10, 0x24, 0xff}
	lavender     = color.RGBA{0xa5, 0xb4, 0xfc, 0xff}
	headerMuted  = color.RGBA{0xc7, 0xd2, 0xfe, 0xff}
	accentStops  = []color.RGBA{{0x63, 0x66, 0xf1, 0xff}, {0x8b, 0x5c, 0xf6, 0xff}, {0x06, 0xb6, 0xd4, 0xff}}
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

func lerpColor(a, b color.RGBA, t float64) color.RGBA {
	if t <= 0 {
		return a
	}
	if t >= 1 {
		return b
	}
	return color.RGBA{
		R: uint8(float64(a.R) + (float64(b.R)-float64(a.R))*t + 0.5),
		G: uint8(float64(a.G) + (float64(b.G)-float64(a.G))*t + 0.5),
		B: uint8(float64(a.B) + (float64(b.B)-float64(a.B))*t + 0.5),
		A: 255,
	}
}

// gradRect fills a horizontal linear gradient through evenly spaced stops.
func (c sheetCanvas) gradRect(x, y, w, h int, stops []color.RGBA) {
	if c.img == nil || w <= 0 || h <= 0 || len(stops) == 0 {
		return
	}
	b := c.img.Bounds()
	if y+h <= b.Min.Y || y >= b.Max.Y {
		return
	}
	for i := 0; i < w; i++ {
		if len(stops) == 1 {
			c.rect(x+i, y, 1, h, stops[0])
			continue
		}
		t := float64(i) / float64(max(1, w-1)) * float64(len(stops)-1)
		k := min(len(stops)-2, int(t))
		f := t - float64(k)
		c.rect(x+i, y, 1, h, lerpColor(stops[k], stops[k+1], f))
	}
}

// gradRectV fills a vertical linear gradient from top to bottom.
func (c sheetCanvas) gradRectV(x, y, w, h int, top, bottom color.RGBA) {
	if c.img == nil || w <= 0 || h <= 0 {
		return
	}
	b := c.img.Bounds()
	y0, y1 := max(y, b.Min.Y), min(y+h, b.Max.Y)
	if y0 >= y1 {
		return
	}
	for py := y0; py < y1; py++ {
		t := float64(py-y) / float64(max(1, h-1))
		c.rect(x, py, w, 1, lerpColor(top, bottom, t))
	}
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

// card draws an elevated white card with a subtle drop shadow and crisp 1px border.
func (c sheetCanvas) card(x, y, w, h, r int) {
	if c.img == nil || w <= 0 || h <= 0 {
		return
	}
	b := c.img.Bounds()
	if y+h+6 <= b.Min.Y || y-2 >= b.Max.Y {
		return
	}
	drawLayers := func(c sheetCanvas) {
		shadowCol := color.RGBA{0x0f, 0x17, 0x2a, 0xff}
		c.roundRectAlpha(x-1, y+3, w+2, h+2, r+2, shadowCol, 0.03)
		c.roundRectAlpha(x, y+1, w, h+1, r+1, shadowCol, 0.04)
		c.roundRectBorder(x, y, w, h, r, canvasColor, cardBorder)
	}
	// The opaque interior hides both shadows. Composite only the four
	// surrounding strips, preserving the original antialiasing at the edges.
	inner := image.Rect(x, y, x+w, y+h).Inset(max(1, r))
	if inner.Empty() {
		drawLayers(c)
		return
	}
	c.rect(inner.Min.X, inner.Min.Y, inner.Dx(), inner.Dy(), canvasColor)
	outer := image.Rect(x-1, y, x+w+1, y+h+5)
	for _, strip := range [...]image.Rectangle{
		image.Rect(outer.Min.X, outer.Min.Y, outer.Max.X, inner.Min.Y),
		image.Rect(outer.Min.X, inner.Max.Y, outer.Max.X, outer.Max.Y),
		image.Rect(outer.Min.X, inner.Min.Y, inner.Min.X, inner.Max.Y),
		image.Rect(inner.Max.X, inner.Min.Y, outer.Max.X, inner.Max.Y),
	} {
		if strip.Overlaps(b) {
			drawLayers(sheetCanvas{c.img.SubImage(strip).(*image.RGBA), c.face})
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

// pill draws a rounded status badge with a leading indicator dot and centered text.
func (c sheetCanvas) pill(x, y, h, size int, text string, bg, border, fg, dot color.RGBA) int {
	padL := 12
	if dot.A > 0 {
		padL = 22
	}
	padR := 12
	tw := int(math.Ceil(c.face.measureW(text, size, weightSemiBold)))
	w := tw + padL + padR
	c.roundRectBorder(x, y, w, h, h/2, bg, border)
	if dot.A > 0 {
		c.circle(float64(x+11), float64(y)+float64(h)/2.0, 3.2, dot)
	}
	c.textMidW(x+padL, y, h, size, weightSemiBold, text, fg)
	return w
}

// tag draws a sleek compact chip (protocol, ASN, address family) and returns its width.
func (c sheetCanvas) tag(x, y, h, size int, text string, bg, border, fg color.RGBA) int {
	pad := 8
	tw := int(math.Ceil(c.face.measureW(text, size, weightMedium)))
	w := tw + pad*2
	c.roundRectBorder(x, y, w, h, 6, bg, border)
	c.textMidW(x+pad, y, h, size, weightMedium, text, fg)
	return w
}

// header paints the signature Shione deep-night ambient gradient banner with
// subtle tide-wave ribbons and a smooth full-color brand accent strip.
func (c sheetCanvas) header(w, h int) {
	if c.img == nil || w <= 0 || h <= 0 {
		return
	}
	b := c.img.Bounds()
	yStart := max(0, b.Min.Y)
	yEnd := min(h, b.Max.Y)
	if yStart >= yEnd {
		return
	}
	xEnd := min(w, b.Max.X)
	fw, fh := float64(max(1, w)), float64(max(1, h))
	for py := yStart; py < yEnd; py++ {
		ny := float64(py) / fh
		for px := 0; px < xEnd; px++ {
			nx := float64(px) / fw
			r, g, bl := 12.0, 16.0, 36.0 // #0C1024 base

			// Left-top indigo radial aura
			dx1, dy1 := (nx-0.06)*1.35, (ny-0.05)*1.6
			g1 := math.Exp(-(dx1*dx1 + dy1*dy1) * 2.2)
			r += 72 * g1
			g += 62 * g1
			bl += 165 * g1

			// Upper-right violet glow
			dx2, dy2 := (nx-0.88)*1.5, (ny-0.08)*1.6
			g2 := math.Exp(-(dx2*dx2 + dy2*dy2) * 2.6)
			r += 82 * g2
			g += 46 * g2
			bl += 155 * g2

			// Lower-right ocean cyan glow
			dx3, dy3 := (nx-0.84)*1.3, (ny-1.02)*1.5
			g3 := math.Exp(-(dx3*dx3 + dy3*dy3) * 2.4)
			r += 8 * g3
			g += 112 * g3
			bl += 140 * g3

			o := c.img.PixOffset(px, py)
			c.img.Pix[o] = uint8(min(255.0, r))
			c.img.Pix[o+1] = uint8(min(255.0, g))
			c.img.Pix[o+2] = uint8(min(255.0, bl))
			c.img.Pix[o+3] = 255
		}
	}

	// Subtle decorative tide-wave contours across the right half (matching web hero).
	const waves = 10
	for i := 0; i < waves; i++ {
		k := float64(i) / float64(waves-1)
		waveCol := color.RGBA{
			R: uint8(178 - 96*k),
			G: uint8(184 + 44*k),
			B: 255,
			A: 255,
		}
		baseAlpha := 0.055 + 0.085*(1-k)
		for px := int(fw * 0.28); px < xEnd; px++ {
			nx := float64(px) / fw
			fade := math.Max(0, math.Min(1, (nx-0.28)/0.30))
			wy := fh*(0.42+0.52*k) +
				fh*(0.11*math.Sin(nx*7.0-k*1.1)+0.08*math.Cos(nx*11.5+k*1.6))*(0.3+0.7*nx)
			iy := int(math.Floor(wy))
			frac := wy - float64(iy)
			a := baseAlpha * fade
			if iy >= 0 && iy < h-3 {
				blendPixel(c.img, px, iy, waveCol, a*(1-frac))
			}
			if iy+1 >= 0 && iy+1 < h-3 {
				blendPixel(c.img, px, iy+1, waveCol, a*frac)
			}
		}
	}

	// Smooth 3px indigo -> violet -> cyan accent bar at the bottom edge.
	c.gradRect(0, h-3, w, 3, accentStops)
}

type pillColors struct {
	bg, border, fg, dot color.RGBA
}

// statePillColors returns dark-header-friendly semantic pill styling for task states.
func statePillColors(state model.TaskState) pillColors {
	switch state {
	case model.TaskCompleted:
		return pillColors{
			bg:     color.RGBA{0x06, 0x4e, 0x3b, 0xd8},
			border: color.RGBA{0x34, 0xd3, 0x99, 0x99},
			fg:     color.RGBA{0xd1, 0xfa, 0xe5, 0xff},
			dot:    color.RGBA{0x34, 0xd3, 0x99, 0xff},
		}
	case model.TaskFailed:
		return pillColors{
			bg:     color.RGBA{0x7f, 0x1d, 0x1d, 0xe0},
			border: color.RGBA{0xf8, 0x71, 0x71, 0xaa},
			fg:     color.RGBA{0xfe, 0xe2, 0xe2, 0xff},
			dot:    color.RGBA{0xf8, 0x71, 0x71, 0xff},
		}
	case model.TaskPartial:
		return pillColors{
			bg:     color.RGBA{0x78, 0x35, 0x0f, 0xd8},
			border: color.RGBA{0xfb, 0xbf, 0x24, 0xaa},
			fg:     color.RGBA{0xfe, 0xf3, 0xc7, 0xff},
			dot:    color.RGBA{0xfb, 0xbf, 0x24, 0xff},
		}
	default:
		return pillColors{
			bg:     color.RGBA{0x1e, 0x29, 0x3b, 0xd8},
			border: color.RGBA{0x94, 0xa3, 0xb8, 0x88},
			fg:     color.RGBA{0xe2, 0xe8, 0xf0, 0xff},
			dot:    color.RGBA{0x94, 0xa3, 0xb8, 0xff},
		}
	}
}

// stateTone maps a task state to a single semantic colour.
func stateTone(state model.TaskState) color.RGBA {
	switch state {
	case model.TaskCompleted:
		return successColor
	case model.TaskFailed:
		return failureColor
	case model.TaskPartial:
		return warningColor
	default:
		return mutedColor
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
	return im
})

var reportMark = sync.OnceValue(func() image.Image {
	mark, err := png.Decode(bytes.NewReader(markPNG))
	if err != nil {
		panic(err)
	}
	return mark
})

func (c sheetCanvas) brand(rightX, y int) {
	if c.img == nil {
		return
	}
	mark := reportMark()
	mw, mh := mark.Bounds().Dx(), mark.Bounds().Dy()
	b := c.img.Bounds()
	if y+mh <= b.Min.Y || y >= b.Max.Y {
		return
	}
	labelW := int(math.Ceil(c.face.measureW("Shione", 19, weightBold)))
	subW := int(math.Ceil(c.face.measureW("汐音检测", 11, weightMedium)))
	textW := max(labelW, subW)
	totalW := mw + 10 + textW
	startX := rightX - totalW
	draw.Draw(c.img, image.Rect(startX, y, startX+mw, y+mh), mark, image.Point{}, draw.Over)
	c.textW(startX+mw+10, y+3, 19, weightBold, "Shione", canvasColor)
	c.textW(startX+mw+10, y+26, 11, weightMedium, "汐音检测", lavender)
}

// RenderView draws one report view and returns PNG bytes using constant-memory
// banded streaming so large unpaginated node lists never spike heap usage.
func RenderView(view model.ReportView) ([]byte, error) {
	face, err := loadedFont()
	if err != nil {
		return nil, err
	}
	width := pageWidth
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
		height = max(pageMinH, drawNodeSheet(nil, face, view))
		drawBand = func(band *image.RGBA) {
			drawNodeSheet(band, face, view)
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
