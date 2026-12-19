package report

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"strings"
	"sync"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/netinfo"
)

const (
	singleNarrowWidth = 720
	singleWideWidth   = 880
	pageMinH          = 180
)

type sheetCanvas struct {
	img   *image.RGBA
	face  *fontFace
	pal   reportPalette
	scale int
}

func (c sheetCanvas) s() int {
	if c.scale <= 0 {
		return 1
	}
	return c.scale
}

func (c sheetCanvas) rect(x, y, w, h int, col color.RGBA) {
	if c.img == nil || w <= 0 || h <= 0 {
		return
	}
	s := c.s()
	c.rectPhys(x*s, y*s, w*s, h*s, col)
}

func (c sheetCanvas) rectPhys(px, py, pw, ph int, col color.RGBA) {
	if c.img == nil || pw <= 0 || ph <= 0 {
		return
	}
	b := c.img.Bounds()
	if py+ph <= b.Min.Y || py >= b.Max.Y {
		return
	}
	draw.Draw(c.img, image.Rect(px, py, px+pw, py+ph), image.NewUniform(col), image.Point{}, draw.Src)
}

func (c sheetCanvas) text(x, y, size int, s string, col color.RGBA) {
	c.textW(x, y, size, weightRegular, s, col)
}

func (c sheetCanvas) textW(x, y, size, weight int, s string, col color.RGBA) {
	if c.img == nil || s == "" {
		return
	}
	sc := c.s()
	c.face.drawTextWScaled(c.img, float64(x*sc), float64(y*sc), s, size*sc, weight, sc, col, c.pal.flagBorder)
}

func (c sheetCanvas) textBaselineW(x, baseline float64, size, weight int, s string, col color.RGBA) {
	if c.img == nil || s == "" {
		return
	}
	sc := c.s()
	physSize := size * sc
	top := baseline*float64(sc) - c.face.ascentPixels(physSize)
	c.face.drawTextWScaled(c.img, x*float64(sc), top, s, physSize, weight, sc, col, c.pal.flagBorder)
}

func (c sheetCanvas) textRightBaselineW(rightX, baseline float64, size, weight int, s string, col color.RGBA) {
	if c.img == nil || s == "" {
		return
	}
	sc := c.s()
	physSize := size * sc
	tw := c.face.measureWScaled(s, physSize, weight, sc)
	top := baseline*float64(sc) - c.face.ascentPixels(physSize)
	c.face.drawTextWScaled(c.img, rightX*float64(sc)-tw, top, s, physSize, weight, sc, col, c.pal.flagBorder)
}

func (c sheetCanvas) textMidW(x, boxY, boxH, size, weight int, s string, col color.RGBA) {
	if c.img == nil || s == "" {
		return
	}
	sc := c.s()
	physSize := size * sc
	top := c.face.centerTop(boxY*sc, boxH*sc, physSize)
	c.face.drawTextWScaled(c.img, float64(x*sc), top, s, physSize, weight, sc, col, c.pal.flagBorder)
}

func (c sheetCanvas) textRightMidW(rightX, boxY, boxH, size, weight int, s string, col color.RGBA) {
	if c.img == nil || s == "" {
		return
	}
	sc := c.s()
	physSize := size * sc
	tw := c.face.measureWScaled(s, physSize, weight, sc)
	top := c.face.centerTop(boxY*sc, boxH*sc, physSize)
	c.face.drawTextWScaled(c.img, float64(rightX*sc)-tw, top, s, physSize, weight, sc, col, c.pal.flagBorder)
}

func (c sheetCanvas) textCenterMidW(x, w, boxY, boxH, size, weight int, s string, col color.RGBA) {
	if c.img == nil || s == "" {
		return
	}
	sc := c.s()
	physSize := size * sc
	tw := c.face.measureWScaled(s, physSize, weight, sc)
	top := c.face.centerTop(boxY*sc, boxH*sc, physSize)
	c.face.drawTextWScaled(c.img, float64(x*sc)+(float64(w*sc)-tw)/2.0, top, s, physSize, weight, sc, col, c.pal.flagBorder)
}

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
	s := c.s()
	c.roundRectAlphaPhys(x*s, y*s, w*s, h*s, r*s, col, alpha)
}

func (c sheetCanvas) roundRectAlphaPhys(x, y, w, h, r int, col color.RGBA, alpha float64) {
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

// roundRectAlphaF fills a rounded rectangle using fractional logical bounds
// and radius (e.g. a 3x18pt brand pill with r=1.5), clipped cleanly to the
// current render band.
func (c sheetCanvas) roundRectAlphaF(x, y, w, h, r float64, col color.RGBA, alpha float64) {
	if c.img == nil || w <= 0 || h <= 0 || alpha <= 0 {
		return
	}
	s := float64(c.s())
	rx, ry, rw, rh, rr := x*s, y*s, w*s, h*s, r*s
	maxR := math.Min(rw, rh) / 2.0
	if rr > maxR {
		rr = maxR
	}
	if rr < 0 {
		rr = 0
	}
	b := c.img.Bounds()
	y0 := max(b.Min.Y, int(math.Floor(ry)))
	y1 := min(b.Max.Y, int(math.Ceil(ry+rh)))
	x0 := max(b.Min.X, int(math.Floor(rx)))
	x1 := min(b.Max.X, int(math.Ceil(rx+rw)))
	if x0 >= x1 || y0 >= y1 {
		return
	}
	for py := y0; py < y1; py++ {
		fy := float64(py) + 0.5
		vCov := math.Max(0, math.Min(1, math.Min(fy-ry+0.5, (ry+rh)-fy+0.5)))
		if vCov <= 0 {
			continue
		}
		for px := x0; px < x1; px++ {
			fx := float64(px) + 0.5
			hCov := math.Max(0, math.Min(1, math.Min(fx-rx+0.5, (rx+rw)-fx+0.5)))
			if hCov <= 0 {
				continue
			}
			cover := math.Min(hCov, vCov)
			if rr > 0 {
				var cx, cy float64
				inCorner := false
				switch {
				case fx < rx+rr && fy < ry+rr:
					cx, cy, inCorner = rx+rr, ry+rr, true
				case fx > rx+rw-rr && fy < ry+rr:
					cx, cy, inCorner = rx+rw-rr, ry+rr, true
				case fx < rx+rr && fy > ry+rh-rr:
					cx, cy, inCorner = rx+rr, ry+rh-rr, true
				case fx > rx+rw-rr && fy > ry+rh-rr:
					cx, cy, inCorner = rx+rw-rr, ry+rh-rr, true
				}
				if inCorner {
					d := math.Hypot(fx-cx, fy-cy)
					cover = math.Max(0, math.Min(1, rr-d+0.5))
				}
			}
			if cover > 0 {
				blendPixel(c.img, px, py, col, cover*alpha)
			}
		}
	}
}

// roundRect fills a rectangle with anti-aliased rounded corners.
func (c sheetCanvas) roundRect(x, y, w, h, r int, col color.RGBA) {
	c.roundRectAlpha(x, y, w, h, r, col, float64(col.A)/255.0)
}

// cardRadius returns the canonical logical card corner radius for the active style.
func cardRadius(style string) int {
	switch style {
	case model.ReportStyleClassic:
		return 4
	case model.ReportStyleMinimal:
		return 6
	default:
		return 10
	}
}

// cardBorderColor returns the canonical card hairline border color for the palette.
func cardBorderColor(pal reportPalette) color.RGBA {
	if pal.style == model.ReportStyleClassic {
		return pal.borderStrong
	}
	return pal.border
}

// roundRectBorder fills a rounded rectangle and strokes an anti-aliased 1pt inner border.
func (c sheetCanvas) roundRectBorder(x, y, w, h, r int, fill, border color.RGBA) {
	if c.img == nil || w <= 0 || h <= 0 {
		return
	}
	s := c.s()
	c.roundRectBorderPhys(x*s, y*s, w*s, h*s, r*s, s, fill, border)
}

func (c sheetCanvas) roundRectBorderPhys(x, y, w, h, r, borderW int, fill, border color.RGBA) {
	if c.img == nil || w <= 0 || h <= 0 {
		return
	}
	r = min(r, w/2, h/2)
	if borderW <= 0 {
		borderW = 1
	}
	b := c.img.Bounds()
	y0, y1 := max(y, b.Min.Y), min(y+h, b.Max.Y)
	x0, x1 := max(x, b.Min.X), min(x+w, b.Max.X)
	fillA := float64(fill.A) / 255.0
	borderA := float64(border.A) / 255.0
	innerR := float64(r - borderW)
	for py := y0; py < y1; py++ {
		for px := x0; px < x1; px++ {
			var outer, inner float64
			if d, inCorner := cornerDist(px, py, x, y, w, h, r); inCorner {
				outer = math.Max(0, math.Min(1, float64(r)-d+0.5))
				inner = math.Max(0, math.Min(1, innerR-d+0.5))
			} else {
				outer = 1.0
				if px < x+borderW || px >= x+w-borderW || py < y+borderW || py >= y+h-borderW {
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

// cardBordered draws an elevated themed card with an explicit 1pt border,
// adding a band-safe 2-pass ambient shadow on light/paper themes in modern
// style and a crisp 1px inner top specular hairline on dark/ocean themes.
// A fast interior fill ensures tall multi-hundred-node tables render quickly
// across banded streams with 100% byte-identical output.
func (c sheetCanvas) cardBordered(x, y, w, h, r int, borderCol color.RGBA) {
	if c.img == nil || w <= 0 || h <= 0 {
		return
	}
	s := c.s()
	px, py, pw, ph, pr := x*s, y*s, w*s, h*s, r*s
	b := c.img.Bounds()

	isModern := c.pal.style == "" || c.pal.style == model.ReportStyleModern
	drawShadow := !c.pal.dark && isModern && c.pal.cardShadow.A > 0
	shadowPad := 0
	if drawShadow {
		shadowPad = 2 * s
	}
	if py+ph+shadowPad <= b.Min.Y || py >= b.Max.Y {
		return
	}

	shadowBaseA := float64(c.pal.cardShadow.A) / 255.0
	inner := image.Rect(px, py, px+pw, py+ph).Inset(max(s, pr))
	if inner.Empty() {
		if drawShadow {
			c.roundRectAlphaPhys(px, py+2*s, pw, ph, pr, c.pal.cardShadow, 0.018*shadowBaseA)
			c.roundRectAlphaPhys(px, py+s, pw, ph, pr, c.pal.cardShadow, 0.035*shadowBaseA)
		}
		c.roundRectBorderPhys(px, py, pw, ph, pr, s, c.pal.surface, borderCol)
	} else {
		if drawShadow {
			// Only paint shadow outside the opaque interior (which rectPhys overwrites via draw.Src).
			for _, strip := range [...]image.Rectangle{
				image.Rect(px, py+s, px+pw, inner.Min.Y),
				image.Rect(px, inner.Max.Y, px+pw, py+ph+shadowPad),
				image.Rect(px, inner.Min.Y, inner.Min.X, inner.Max.Y),
				image.Rect(inner.Max.X, inner.Min.Y, px+pw, inner.Max.Y),
			} {
				if !strip.Empty() && strip.Overlaps(b) {
					sub := sheetCanvas{
						img:   c.img.SubImage(strip).(*image.RGBA),
						face:  c.face,
						pal:   c.pal,
						scale: s,
					}
					sub.roundRectAlphaPhys(px, py+2*s, pw, ph, pr, c.pal.cardShadow, 0.018*shadowBaseA)
					sub.roundRectAlphaPhys(px, py+s, pw, ph, pr, c.pal.cardShadow, 0.035*shadowBaseA)
				}
			}
		}
		c.rectPhys(inner.Min.X, inner.Min.Y, inner.Dx(), inner.Dy(), c.pal.surface)
		outer := image.Rect(px, py, px+pw, py+ph)
		for _, strip := range [...]image.Rectangle{
			image.Rect(outer.Min.X, outer.Min.Y, outer.Max.X, inner.Min.Y),
			image.Rect(outer.Min.X, inner.Max.Y, outer.Max.X, outer.Max.Y),
			image.Rect(outer.Min.X, inner.Min.Y, inner.Min.X, inner.Max.Y),
			image.Rect(inner.Max.X, inner.Min.Y, outer.Max.X, inner.Max.Y),
		} {
			if !strip.Empty() && strip.Overlaps(b) {
				sheetCanvas{
					img:   c.img.SubImage(strip).(*image.RGBA),
					face:  c.face,
					pal:   c.pal,
					scale: s,
				}.roundRectBorderPhys(px, py, pw, ph, pr, s, c.pal.surface, borderCol)
			}
		}
	}

	// Crisp 1px inner top specular hairline on dark/ocean cards in modern style.
	if c.pal.dark && isModern && c.pal.cardHighlight.A > 0 {
		hy := py + s
		if hy >= b.Min.Y && hy < b.Max.Y && hy < py+ph-s {
			insetX := max(s, min(pr, pw/2))
			hx0 := max(b.Min.X, px+insetX)
			hx1 := min(b.Max.X, px+pw-insetX)
			hlA := float64(c.pal.cardHighlight.A) / 255.0
			for hx := hx0; hx < hx1; hx++ {
				blendPixel(c.img, hx, hy, c.pal.cardHighlight, hlA)
			}
		}
	}
}

func (c sheetCanvas) card(x, y, w, h, r int) {
	c.cardBordered(x, y, w, h, r, c.pal.border)
}

// circleAlpha fills an anti-aliased circle centered at logical (cx, cy) with
// logical radius r and explicit alpha multiplier in [0, 1].
func (c sheetCanvas) circleAlpha(cx, cy, r float64, col color.RGBA, alpha float64) {
	if c.img == nil || r <= 0 || alpha <= 0 {
		return
	}
	s := float64(c.s())
	cx, cy, r = cx*s, cy*s, r*s
	b := c.img.Bounds()
	if cy+r+1 < float64(b.Min.Y) || cy-r-1 >= float64(b.Max.Y) {
		return
	}
	x0, x1 := int(math.Floor(cx-r-1)), int(math.Ceil(cx+r+1))
	y0, y1 := max(b.Min.Y, int(math.Floor(cy-r-1))), min(b.Max.Y-1, int(math.Ceil(cy+r+1)))
	for py := y0; py <= y1; py++ {
		for px := x0; px <= x1; px++ {
			dx, dy := float64(px)+0.5-cx, float64(py)+0.5-cy
			cover := math.Max(0, math.Min(1, r-math.Sqrt(dx*dx+dy*dy)+0.5))
			if cover > 0 {
				blendPixel(c.img, px, py, col, cover*alpha)
			}
		}
	}
}

// circle fills an anti-aliased circle centered at logical (cx, cy) with logical radius r.
func (c sheetCanvas) circle(cx, cy, r float64, col color.RGBA) {
	c.circleAlpha(cx, cy, r, col, float64(col.A)/255.0)
}

// lineSegment draws an anti-aliased line segment clipped to the current band.
func (c sheetCanvas) lineSegment(x0, y0, x1, y1, thickness float64, col color.RGBA, alpha float64) {
	if c.img == nil || thickness <= 0 || alpha <= 0 {
		return
	}
	s := float64(c.s())
	x0, y0, x1, y1, thickness = x0*s, y0*s, x1*s, y1*s, thickness*s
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

// fillAreaSegment paints a subtle vertical gradient trapezoid below the segment
// (x0,y0)-(x1,y1) down to baseY (in logical coordinates), clipped to the band.
func (c sheetCanvas) fillAreaSegment(x0, y0, x1, y1, baseY float64, col color.RGBA, topAlpha, botAlpha float64) {
	if c.img == nil || x1 <= x0 || topAlpha <= 0 {
		return
	}
	s := float64(c.s())
	x0, y0, x1, y1, baseY = x0*s, y0*s, x1*s, y1*s, baseY*s
	b := c.img.Bounds()
	minY := max(b.Min.Y, int(math.Floor(math.Min(y0, y1))))
	maxY := min(b.Max.Y-1, int(math.Ceil(baseY)))
	if minY > maxY {
		return
	}
	minX := max(b.Min.X, int(math.Floor(x0)))
	maxX := min(b.Max.X-1, int(math.Ceil(x1)))
	dx := x1 - x0
	if dx <= 0 {
		return
	}
	for px := minX; px <= maxX; px++ {
		fx := float64(px) + 0.5
		if fx < x0 || fx > x1 {
			continue
		}
		t := (fx - x0) / dx
		topY := y0 + t*(y1-y0)
		span := math.Max(1.0, baseY-topY)
		yStart := max(minY, int(math.Floor(topY)))
		for py := yStart; py <= maxY; py++ {
			fy := float64(py) + 0.5
			if fy > baseY {
				continue
			}
			cover := 1.0
			if fy < topY {
				cover = math.Max(0, 1.0-(topY-fy))
				if cover <= 0 {
					continue
				}
			}
			frac := math.Max(0, math.Min(1, (fy-topY)/span))
			a := (topAlpha*(1-frac) + botAlpha*frac) * cover
			if a > 0 {
				blendPixel(c.img, px, py, col, a)
			}
		}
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

// RenderView draws one report view using default options (2x HiDPI, light theme)
// and returns PNG bytes via constant-memory banded streaming.
func RenderView(view model.ReportView) ([]byte, error) {
	return RenderViewWithOptions(view, Options{})
}

// RenderViewWithOptions draws one report view with explicit HiDPI scale, theme,
// brand/footer/title customization, column hiding and IP masking controls.
func RenderViewWithOptions(view model.ReportView, opts Options) ([]byte, error) {
	face, err := loadedFont()
	if err != nil {
		return nil, err
	}
	customTitle := opts.hasCustomTitle()
	// A caller may hide the last diagnostic column at render time.
	mode := diagnosticMode(view)
	view = applyViewOptions(view, opts)
	norm := normalized(opts)
	lang := norm.Lang
	loc := localeFor(lang)
	pal := paletteForOptions(norm)
	scale := norm.Scale

	width := singleNarrowWidth
	var height int
	var renderAt func(band *image.RGBA, activeScale int)

	if sheet := prepareDiagnosticMode(view, opts, mode); len(sheet.blocks) > 0 {
		width = diagnosticWidth
		height = max(pageMinH, sheet.draw(sheetCanvas{face: face, pal: pal}, view, opts))
		if (width+height)*scale > autoPageMaxDimSum {
			scale = 1
		}
		renderAt = func(band *image.RGBA, activeScale int) {
			sheet.draw(sheetCanvas{img: band, face: face, pal: pal, scale: activeScale}, view, opts)
		}
	} else if shouldRenderTopology(view, opts) {
		prepared := prepareTopology(face, view, opts)
		width = prepared.width
		height = max(pageMinH, prepared.draw(nil, face, view, pal, 1, opts))
		renderAt = func(band *image.RGBA, activeScale int) {
			prepared.draw(band, face, view, pal, activeScale, opts)
		}
	} else if !singleSite(view) || norm.SingleNodeView == model.SingleNodeViewTable {
		hasService := false
		hasNonService := false
		for _, n := range view.Nodes {
			for _, m := range n.Metrics {
				if strings.HasPrefix(m.ItemID, "service.") {
					hasService = true
				} else {
					hasNonService = true
				}
			}
		}
		pureUnlock := hasService && !hasNonService
		if pureUnlock && !customTitle && loc.isDefaultTitle(view.Title) {
			view.Title = loc.unlockTitle
		}
		preparedMatrix := preparePanels(face, view, pureUnlock, opts)
		width = preparedMatrix.layout.width
		height = max(pageMinH, preparedMatrix.draw(nil, face, view, pal, 1, opts))
		renderAt = func(band *image.RGBA, activeScale int) {
			preparedMatrix.draw(band, face, view, pal, activeScale, opts)
		}
	} else {
		width = nodeSheetWidth(view)
		height = max(pageMinH, drawNodeSheet(nil, face, view, width, pal, 1, opts))
		renderAt = func(band *image.RGBA, activeScale int) {
			drawNodeSheet(band, face, view, width, pal, activeScale, opts)
		}
	}

	// Height/width safety valve: automatically downgrade 2x HiDPI to 1x on
	// extremely tall or wide unpaginated node sets so rendering stays stable.
	if scale > 1 && (height*scale > maxRenderHeight || width*scale > maxRenderWidth) {
		scale = 1
	}
	physW := width * scale
	physH := height * scale
	if physH > maxRenderHeight {
		return nil, fmt.Errorf("%s", loc.reportTooLarge)
	}

	wm := prepareWatermark(face, pal, scale, norm)
	drawBand := func(band *image.RGBA) {
		renderAt(band, scale)
		if wm != nil {
			wm.applyBand(band)
		}
	}
	data, err := encodeBandedPNG(physW, physH, pal.paper, drawBand)
	if err != nil {
		return nil, fmt.Errorf("report: encode PNG: %w", err)
	}
	return data, nil
}

// applyViewOptions ensures direct RenderViewWithOptions callers also get custom
// titles, language localization, hidden-column filtering, and IP masking without
// mutating caller slices.
func applyViewOptions(view model.ReportView, opts Options) model.ReportView {
	lang := opts.effectiveLang()
	loc := localeFor(lang)
	if opts.hasCustomTitle() {
		view.Title = strings.TrimSpace(opts.Title)
	} else if loc.isDefaultTitle(view.Title) {
		view.Title = loc.defaultTitle
	}
	if loc.en && len(view.BackendNames) > 0 {
		bn := make(map[string]string, len(view.BackendNames))
		for k, v := range view.BackendNames {
			bn[k] = loc.localizeBackendName(v)
		}
		view.BackendNames = bn
	}
	hidden := opts.hiddenSet()
	maskIP := opts.maskIPEnabled()
	if view.Failure != nil && maskIP {
		failure := *view.Failure
		failure.Message = loc.maskBrackets(netinfo.Mask(failure.Message))
		view.Failure = &failure
	}
	if view.Meta != nil && maskIP {
		metaCopy := view.Meta.Clone()
		if metaCopy.FilterSummary != "" {
			metaCopy.FilterSummary = loc.maskBrackets(netinfo.Mask(metaCopy.FilterSummary))
		}
		for k, val := range metaCopy.BackendVersions {
			if val != "" {
				metaCopy.BackendVersions[k] = loc.maskBrackets(netinfo.Mask(val))
			}
		}
		view.Meta = metaCopy
	}
	if len(hidden) == 0 && !maskIP && !loc.en {
		return view
	}
	nodes := make([]model.NodeView, len(view.Nodes))
	for i, n := range view.Nodes {
		if hidden["protocol"] {
			n.Protocol = ""
		}
		if hidden["entry"] {
			n.Entries = nil
			n.Entrance = ""
		} else if maskIP {
			rawEntries := n.Entries
			if len(rawEntries) > 0 {
				if n.Entrance != "" {
					unmaskedParts := make([]string, 0, len(rawEntries))
					maskedParts := make([]string, 0, len(rawEntries))
					for _, e := range rawEntries {
						unmaskedParts = append(unmaskedParts, e.String())
						maskedParts = append(maskedParts, formatNetworkLang(e, true, lang))
					}
					if n.Entrance == strings.Join(unmaskedParts, " / ") {
						n.Entrance = strings.Join(maskedParts, " / ")
					} else {
						n.Entrance = stripCIDRAndMaskIPLang(n.Entrance, lang)
					}
				}
				n.Entries = cloneNetworks(rawEntries, true)
			} else if n.Entrance != "" {
				n.Entrance = stripCIDRAndMaskIPLang(n.Entrance, lang)
			}
		} else if loc.en && len(n.Entries) > 0 && n.Entrance != "" {
			parts := make([]string, 0, len(n.Entries))
			for _, e := range n.Entries {
				parts = append(parts, formatNetworkLang(e, false, lang))
			}
			n.Entrance = strings.Join(parts, " / ")
		} else if loc.en && n.Entrance != "" {
			n.Entrance = loc.localizeNetworkTextEN(n.Entrance)
		}
		if len(n.Metrics) > 0 {
			ms := make([]model.MetricView, 0, len(n.Metrics))
			for _, m := range n.Metrics {
				if isHiddenItem(m.ItemID, hidden) {
					continue
				}
				if loc.en {
					m.Label = localizeItemLabel(m.ItemID, m.Label, lang, maskIP)
				}
				rawMetricEntries := m.Entries
				rawMetricNet := m.Network
				rawText := m.Text
				if hidden["entry"] {
					m.Entries = nil
					rawMetricEntries = nil
				} else if maskIP && len(m.Entries) > 0 {
					m.Entries = cloneNetworks(m.Entries, true)
				}
				if maskIP && m.Network != nil {
					cloned := cloneNetwork(*m.Network, true)
					m.Network = &cloned
				}
				if maskIP {
					maskMetricViewLang(&m, rawMetricEntries, rawMetricNet, rawText, lang)
				}
				if loc.en {
					localizeMetricViewLang(&m, rawMetricEntries, rawMetricNet, rawText, maskIP, lang)
				}
				ms = append(ms, m)
			}
			n.Metrics = ms
		}
		nodes[i] = n
	}
	view.Nodes = nodes
	return view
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
	data, err := RenderViewWithOptions(view, opts)
	return PNGPage{Index: page.Index, Total: page.TotalPages, NodeCount: len(view.Nodes), PNG: data}, err
}

func wrapText(face *fontFace, text string, size, maxWidth int) []string {
	return wrapTextW(face, text, size, weightRegular, maxWidth)
}

var reportLineBreaks = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ")

func isCJKOrFullwidth(r rune) bool {
	return (r >= 0x2E80 && r <= 0x9FFF) ||
		(r >= 0xAC00 && r <= 0xD7AF) ||
		(r >= 0xF900 && r <= 0xFAFF) ||
		(r >= 0xFF00 && r <= 0xFFEF)
}

func isBreakAfterDelim(r rune) bool {
	switch r {
	case '-', '/', ':', '.', '|', '·', ',', '_':
		return true
	}
	return false
}

// wrapTextW wraps text into lines fitting within maxWidth, preferring spaces
// and token delimiters (- / : . | · , _) for Latin/ASN/CIDR tokens and natural
// character boundaries for CJK runs before falling back to hard rune breaks.
func wrapTextW(face *fontFace, text string, size, weight, maxWidth int) []string {
	text = reportLineBreaks.Replace(text)
	if text == "" || maxWidth <= 0 {
		return []string{text}
	}
	var out []string
	start := 0
	width := 0.0
	spaceBreak := -1
	spaceNext := -1
	softBreak := -1

	for i := 0; i < len(text); {
		token, _, r, isFlag := nextTextToken(text[i:])
		n := len(token)
		advance := face.measureW(token, size, weight)

		if i > start && width+advance > float64(maxWidth) {
			breakAt := i
			nextStart := i
			if spaceBreak > start {
				// Prefer breaking before the current whitespace-delimited token
				// when that whole token fits on a fresh line (keeps English words,
				// ASNs and CIDRs intact). If the token itself exceeds maxWidth,
				// use a delimiter/CJK break inside it when available.
				wordEnd := spaceNext
				for wordEnd < len(text) && text[wordEnd] != ' ' && text[wordEnd] != '\t' {
					wordEnd++
				}
				if softBreak > spaceNext && face.measureW(text[spaceNext:wordEnd], size, weight) > float64(maxWidth) {
					breakAt = softBreak
					nextStart = softBreak
				} else {
					breakAt = spaceBreak
					nextStart = spaceNext
				}
			} else if softBreak > start {
				breakAt = softBreak
				nextStart = softBreak
			}

			line := strings.TrimRight(text[start:breakAt], " \t")
			out = append(out, line)
			for nextStart < len(text) && (text[nextStart] == ' ' || text[nextStart] == '\t') {
				nextStart++
			}
			start = nextStart
			i = start
			width = 0
			spaceBreak = -1
			spaceNext = -1
			softBreak = -1
			continue
		}

		if r == ' ' || r == '\t' {
			if spaceBreak < 0 || spaceNext < i {
				spaceBreak = i
			}
			spaceNext = i + n
		} else if isBreakAfterDelim(r) || isCJKOrFullwidth(r) || isFlag || isSupportedEmoji(r) {
			softBreak = i + n
		}

		width += advance
		i += n
	}

	if start < len(text) || len(out) == 0 {
		out = append(out, strings.TrimRight(text[start:], " \t"))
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
