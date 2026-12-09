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
)

const (
	singleNarrowWidth = 720
	singleWideWidth   = 880
	pageMinH          = 320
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

// roundRect fills a rectangle with anti-aliased rounded corners.
func (c sheetCanvas) roundRect(x, y, w, h, r int, col color.RGBA) {
	c.roundRectAlpha(x, y, w, h, r, col, float64(col.A)/255.0)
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

// card draws a flat crisp themed card with a 1pt border, using a fast interior
// fill so tall multi-hundred-node tables render quickly across 256px bands.
func (c sheetCanvas) card(x, y, w, h, r int) {
	if c.img == nil || w <= 0 || h <= 0 {
		return
	}
	s := c.s()
	px, py, pw, ph, pr := x*s, y*s, w*s, h*s, r*s
	b := c.img.Bounds()
	if py+ph <= b.Min.Y || py >= b.Max.Y {
		return
	}
	inner := image.Rect(px, py, px+pw, py+ph).Inset(max(s, pr))
	if inner.Empty() {
		c.roundRectBorderPhys(px, py, pw, ph, pr, s, c.pal.surface, c.pal.border)
		return
	}
	c.rectPhys(inner.Min.X, inner.Min.Y, inner.Dx(), inner.Dy(), c.pal.surface)
	outer := image.Rect(px, py, px+pw, py+ph)
	for _, strip := range [...]image.Rectangle{
		image.Rect(outer.Min.X, outer.Min.Y, outer.Max.X, inner.Min.Y),
		image.Rect(outer.Min.X, inner.Max.Y, outer.Max.X, outer.Max.Y),
		image.Rect(outer.Min.X, inner.Min.Y, inner.Min.X, inner.Max.Y),
		image.Rect(inner.Max.X, inner.Min.Y, outer.Max.X, inner.Max.Y),
	} {
		if strip.Overlaps(b) {
			sheetCanvas{
				img:   c.img.SubImage(strip).(*image.RGBA),
				face:  c.face,
				pal:   c.pal,
				scale: s,
			}.roundRectBorderPhys(px, py, pw, ph, pr, s, c.pal.surface, c.pal.border)
		}
	}
}

// circle fills an anti-aliased circle centered at logical (cx, cy) with logical radius r.
func (c sheetCanvas) circle(cx, cy, r float64, col color.RGBA) {
	if c.img == nil || r <= 0 {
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

func lerpRGBA(a, b color.RGBA, t float64) color.RGBA {
	if t <= 0 {
		return a
	}
	if t >= 1 {
		return b
	}
	return color.RGBA{
		R: uint8(float64(a.R)*(1-t) + float64(b.R)*t + 0.5),
		G: uint8(float64(a.G)*(1-t) + float64(b.G)*t + 0.5),
		B: uint8(float64(a.B)*(1-t) + float64(b.B)*t + 0.5),
		A: uint8(float64(a.A)*(1-t) + float64(b.A)*t + 0.5),
	}
}

func lerpRGBA3(a, b, c color.RGBA, t float64) color.RGBA {
	if t <= 0.5 {
		return lerpRGBA(a, b, t*2.0)
	}
	return lerpRGBA(b, c, (t-0.5)*2.0)
}

// hGradientRect fills an axis-aligned rectangle with a smooth horizontal
// 2-stop gradient, clipped to the active band.
func (c sheetCanvas) hGradientRect(x, y, w, h int, left, right color.RGBA) {
	c.hGradientRect3(x, y, w, h, left, lerpRGBA(left, right, 0.5), right)
}

// hGradientRect3 fills an axis-aligned rectangle with a smooth horizontal
// 3-stop gradient, clipped to the active band.
func (c sheetCanvas) hGradientRect3(x, y, w, h int, left, mid, right color.RGBA) {
	if c.img == nil || w <= 0 || h <= 0 {
		return
	}
	s := c.s()
	px, py, pw, ph := x*s, y*s, w*s, h*s
	b := c.img.Bounds()
	y0, y1 := max(py, b.Min.Y), min(py+ph, b.Max.Y)
	x0, x1 := max(px, b.Min.X), min(px+pw, b.Max.X)
	if y0 >= y1 || x0 >= x1 {
		return
	}
	denom := float64(max(1, pw-1))
	opaque := left.A == 255 && mid.A == 255 && right.A == 255
	for gx := x0; gx < x1; gx++ {
		t := float64(gx-px) / denom
		col := lerpRGBA3(left, mid, right, t)
		if opaque {
			for gy := y0; gy < y1; gy++ {
				o := c.img.PixOffset(gx, gy)
				c.img.Pix[o] = col.R
				c.img.Pix[o+1] = col.G
				c.img.Pix[o+2] = col.B
				c.img.Pix[o+3] = 255
			}
		} else {
			a := float64(col.A) / 255.0
			for gy := y0; gy < y1; gy++ {
				blendPixel(c.img, gx, gy, col, a)
			}
		}
	}
}

// hGradientRoundRect fills a rounded rectangle with anti-aliased corners and
// a smooth horizontal 2-stop gradient, clipped strictly to the active band.
func (c sheetCanvas) hGradientRoundRect(x, y, w, h, r int, left, right color.RGBA) {
	if c.img == nil || w <= 0 || h <= 0 {
		return
	}
	s := c.s()
	c.hGradientRoundRectPhys(x*s, y*s, w*s, h*s, r*s, left, right)
}

func (c sheetCanvas) hGradientRoundRectPhys(x, y, w, h, r int, left, right color.RGBA) {
	if c.img == nil || w <= 0 || h <= 0 {
		return
	}
	r = min(r, w/2, h/2)
	b := c.img.Bounds()
	y0, y1 := max(y, b.Min.Y), min(y+h, b.Max.Y)
	x0, x1 := max(x, b.Min.X), min(x+w, b.Max.X)
	if y0 >= y1 || x0 >= x1 {
		return
	}
	denom := float64(max(1, w-1))
	for px := x0; px < x1; px++ {
		t := float64(px-x) / denom
		col := lerpRGBA(left, right, t)
		colA := float64(col.A) / 255.0
		if colA <= 0 {
			continue
		}
		for py := y0; py < y1; py++ {
			cover := 1.0
			if d, inCorner := cornerDist(px, py, x, y, w, h, r); inCorner {
				cover = math.Max(0, math.Min(1, float64(r)-d+0.5))
			}
			if cover <= 0 {
				continue
			}
			if cover >= 1.0 && colA >= 1.0 {
				o := c.img.PixOffset(px, py)
				c.img.Pix[o] = col.R
				c.img.Pix[o+1] = col.G
				c.img.Pix[o+2] = col.B
				c.img.Pix[o+3] = 255
			} else {
				blendPixel(c.img, px, py, col, cover*colA)
			}
		}
	}
}

// softShadowCard renders an elevated themed card. Light/paper themes cast a
// tight, grounded 2-layer hairline drop shadow without hazy spread; dark/ocean
// themes pair a tight underside shadow with a crisp 1px top inner specular
// highlight line. Strictly band-safe and fast on tall multi-hundred-row tables.
func (c sheetCanvas) softShadowCard(x, y, w, h, r int) {
	if c.img == nil || w <= 0 || h <= 0 {
		return
	}
	s := c.s()
	px, py, pw, ph, pr := x*s, y*s, w*s, h*s, r*s
	b := c.img.Bounds()
	// Tight precision shadow extends at most 2 logical px below the card.
	if py+ph+3*s <= b.Min.Y || py-s >= b.Max.Y {
		return
	}

	outer := image.Rect(px, py, px+pw, py+ph)
	inner := outer.Inset(max(s, pr))

	drawShadowLayer := func(sx, sy, sw, sh, sr int, alpha float64) {
		shRect := image.Rect(sx, sy, sx+sw, sy+sh)
		if !shRect.Overlaps(b) {
			return
		}
		if inner.Empty() {
			c.roundRectAlphaPhys(sx, sy, sw, sh, sr, c.pal.cardShadow, alpha)
			return
		}
		// Only paint shadow strips outside the card's opaque interior so tall
		// tables pay zero shadow cost on middle bands.
		for _, strip := range [...]image.Rectangle{
			image.Rect(shRect.Min.X, shRect.Min.Y, shRect.Max.X, inner.Min.Y),
			image.Rect(shRect.Min.X, inner.Max.Y, shRect.Max.X, shRect.Max.Y),
			image.Rect(shRect.Min.X, inner.Min.Y, inner.Min.X, inner.Max.Y),
			image.Rect(inner.Max.X, inner.Min.Y, shRect.Max.X, inner.Max.Y),
		} {
			clipped := strip.Intersect(b)
			if clipped.Empty() {
				continue
			}
			sheetCanvas{
				img:   c.img.SubImage(clipped).(*image.RGBA),
				face:  c.face,
				pal:   c.pal,
				scale: s,
			}.roundRectAlphaPhys(sx, sy, sw, sh, sr, c.pal.cardShadow, alpha)
		}
	}

	if !c.pal.dark {
		drawShadowLayer(px, py+2*s, pw, ph, pr, 0.026)
		drawShadowLayer(px, py+s, pw, ph, pr, 0.044)
	} else {
		drawShadowLayer(px, py+2*s, pw, ph, pr, 0.08)
		drawShadowLayer(px, py+s, pw, ph, pr, 0.14)
	}

	c.card(x, y, w, h, r)

	// Crisp 1px top inner specular highlight for dark/ocean themes.
	if c.pal.dark && c.pal.cardHighlight.A > 0 {
		hy := py + s
		if hy >= b.Min.Y && hy < b.Max.Y {
			inset := max(s+1, pr)
			hx0 := max(b.Min.X, px+inset)
			hx1 := min(b.Max.X, px+pw-inset)
			baseA := float64(c.pal.cardHighlight.A) / 255.0
			fadeSpan := float64(max(1, 18*s))
			for gx := hx0; gx < hx1; gx++ {
				fade := 1.0
				dL := float64(gx - (px + inset))
				dR := float64((px + pw - inset - 1) - gx)
				if dL < fadeSpan {
					fade = math.Min(fade, dL/fadeSpan)
				}
				if dR < fadeSpan {
					fade = math.Min(fade, dR/fadeSpan)
				}
				if fade > 0 {
					blendPixel(c.img, gx, hy, c.pal.cardHighlight, baseA*fade)
				}
			}
		}
	}
}

// ringGauge renders a pixel-level radially anti-aliased circular progress ring
// centered at logical (cx, cy) with logical radius and stroke thickness,
// sweeping clockwise from 12 o'clock for pct in [0, 1]. Strictly band-safe.
func (c sheetCanvas) ringGauge(cx, cy, radius, thickness, pct float64, trackCol, fillStart, fillEnd color.RGBA) {
	if c.img == nil || radius <= 0 || thickness <= 0 {
		return
	}
	s := float64(c.s())
	cx, cy, radius, thickness = cx*s, cy*s, radius*s, thickness*s
	rOuter := radius + thickness/2.0
	rInner := math.Max(0, radius-thickness/2.0)
	b := c.img.Bounds()
	y0 := max(b.Min.Y, int(math.Floor(cy-rOuter-1.5)))
	y1 := min(b.Max.Y-1, int(math.Ceil(cy+rOuter+1.5)))
	if y0 > y1 {
		return
	}
	x0 := max(b.Min.X, int(math.Floor(cx-rOuter-1.5)))
	x1 := min(b.Max.X-1, int(math.Ceil(cx+rOuter+1.5)))

	pct = math.Max(0, math.Min(1, pct))
	sweep := pct * 2.0 * math.Pi
	capR := thickness / 2.0
	startCapX, startCapY := cx, cy-radius
	endAngle := -math.Pi/2.0 + sweep
	endCapX, endCapY := cx+radius*math.Cos(endAngle), cy+radius*math.Sin(endAngle)
	trackA := float64(trackCol.A) / 255.0

	for py := y0; py <= y1; py++ {
		dy := float64(py) + 0.5 - cy
		for px := x0; px <= x1; px++ {
			dx := float64(px) + 0.5 - cx
			d := math.Sqrt(dx*dx + dy*dy)
			if d > rOuter+1.2 || d < rInner-1.2 {
				continue
			}
			ringCover := math.Max(0, math.Min(1, math.Min(rOuter-d, d-rInner)+0.5))
			if ringCover > 0 && trackA > 0 {
				blendPixel(c.img, px, py, trackCol, ringCover*trackA)
			}
			if pct <= 0 {
				continue
			}
			var arcCover float64
			var gradT float64
			if pct >= 0.999 {
				arcCover = ringCover
				ang := math.Atan2(dy, dx) + math.Pi/2.0
				if ang < 0 {
					ang += 2.0 * math.Pi
				}
				gradT = ang / (2.0 * math.Pi)
			} else {
				ang := math.Atan2(dy, dx) + math.Pi/2.0
				if ang < 0 {
					ang += 2.0 * math.Pi
				}
				if ang <= sweep {
					arcCover = ringCover
					gradT = ang / math.Max(1e-6, sweep)
				}
				// Anti-aliased rounded endcaps at start (12 o'clock) and end of arc.
				dStart := math.Hypot(float64(px)+0.5-startCapX, float64(py)+0.5-startCapY)
				cStart := math.Max(0, math.Min(1, capR-dStart+0.5))
				if cStart > arcCover {
					arcCover = cStart
					gradT = 0
				}
				dEnd := math.Hypot(float64(px)+0.5-endCapX, float64(py)+0.5-endCapY)
				cEnd := math.Max(0, math.Min(1, capR-dEnd+0.5))
				if cEnd > arcCover {
					arcCover = cEnd
					gradT = 1
				}
			}
			if arcCover > 0 {
				col := lerpRGBA(fillStart, fillEnd, gradT)
				blendPixel(c.img, px, py, col, arcCover*(float64(col.A)/255.0))
			}
		}
	}
}

// progressCapsule draws a pill-shaped track and an anti-aliased horizontal
// gradient fill bar proportional to ratio in [0, 1]. Strictly band-safe.
func (c sheetCanvas) progressCapsule(x, y, w, h int, ratio float64, trackCol, fillStart, fillEnd color.RGBA) {
	if c.img == nil || w <= 0 || h <= 0 {
		return
	}
	s := c.s()
	px, py, pw, ph := x*s, y*s, w*s, h*s
	b := c.img.Bounds()
	if py+ph <= b.Min.Y || py >= b.Max.Y {
		return
	}
	pr := ph / 2
	if trackCol.A > 0 {
		c.roundRectAlphaPhys(px, py, pw, ph, pr, trackCol, float64(trackCol.A)/255.0)
	}
	if ratio <= 0 {
		return
	}
	if ratio > 1 {
		ratio = 1
	}
	fillW := int(math.Round(float64(pw) * ratio))
	if fillW < ph {
		fillW = min(pw, max(s*2, fillW))
	}
	c.hGradientRoundRectPhys(px, py, fillW, ph, min(pr, fillW/2), fillStart, fillEnd)
}

// cubicBezierRibbon draws a smooth, anti-aliased cubic Bezier ribbon from
// (x0,y0) to (x1,y1) with control points (cx1,cy1) and (cx2,cy2), blending
// color from colStart to colEnd with single-pass per-pixel coverage so
// semi-transparent curves have zero double-blended joint artifacts. Band-safe.
func (c sheetCanvas) cubicBezierRibbon(x0, y0, cx1, cy1, cx2, cy2, x1, y1, thickness float64, colStart, colEnd color.RGBA, alpha float64) {
	if c.img == nil || thickness <= 0 || alpha <= 0 {
		return
	}
	s := float64(c.s())
	x0, y0 = x0*s, y0*s
	cx1, cy1 = cx1*s, cy1*s
	cx2, cy2 = cx2*s, cy2*s
	x1, y1 = x1*s, y1*s
	r := (thickness * s) / 2.0

	b := c.img.Bounds()
	// Convex hull vertical band rejection (O(1) fast path for off-band curves).
	hullMinY := math.Min(math.Min(y0, y1), math.Min(cy1, cy2)) - r - 1.5
	hullMaxY := math.Max(math.Max(y0, y1), math.Max(cy1, cy2)) + r + 1.5
	if hullMaxY < float64(b.Min.Y) || hullMinY >= float64(b.Max.Y) {
		return
	}

	const steps = 40
	var pts [steps + 1][2]float64
	monotonicX := true
	for i := 0; i <= steps; i++ {
		t := float64(i) / float64(steps)
		u := 1.0 - t
		u2, t2 := u*u, t*t
		u3, t3 := u2*u, t2*t
		px := u3*x0 + 3*u2*t*cx1 + 3*u*t2*cx2 + t3*x1
		py := u3*y0 + 3*u2*t*cy1 + 3*u*t2*cy2 + t3*y1
		pts[i] = [2]float64{px, py}
		if i > 0 && px < pts[i-1][0] {
			monotonicX = false
		}
	}

	distSeg := func(fx, fy, ax, ay, bx, by float64) (float64, float64) {
		vx, vy := bx-ax, by-ay
		lenSq := vx*vx + vy*vy
		t := 0.0
		if lenSq > 0 {
			t = ((fx-ax)*vx + (fy-ay)*vy) / lenSq
			if t < 0 {
				t = 0
			} else if t > 1 {
				t = 1
			}
		}
		dx, dy := fx-(ax+t*vx), fy-(ay+t*vy)
		return math.Sqrt(dx*dx + dy*dy), t
	}

	if monotonicX {
		minX := max(b.Min.X, int(math.Floor(pts[0][0]-r-1)))
		maxX := min(b.Max.X-1, int(math.Ceil(pts[steps][0]+r+1)))
		winStart := 0
		for gx := minX; gx <= maxX; gx++ {
			fx := float64(gx) + 0.5
			for winStart < steps-1 && pts[winStart+1][0] < fx-r-1.5 {
				winStart++
			}
			winEnd := winStart
			segMinY, segMaxY := math.MaxFloat64, -math.MaxFloat64
			for k := winStart; k < steps; k++ {
				if pts[k][0] > fx+r+1.5 {
					break
				}
				winEnd = k + 1
				if pts[k][1] < segMinY {
					segMinY = pts[k][1]
				}
				if pts[k][1] > segMaxY {
					segMaxY = pts[k][1]
				}
				if pts[k+1][1] < segMinY {
					segMinY = pts[k+1][1]
				}
				if pts[k+1][1] > segMaxY {
					segMaxY = pts[k+1][1]
				}
			}
			if winEnd <= winStart {
				continue
			}
			gy0 := max(b.Min.Y, int(math.Floor(segMinY-r-1.5)))
			gy1 := min(b.Max.Y-1, int(math.Ceil(segMaxY+r+1.5)))
			for gy := gy0; gy <= gy1; gy++ {
				fy := float64(gy) + 0.5
				bestD := math.MaxFloat64
				bestT := 0.0
				for k := winStart; k < winEnd; k++ {
					d, st := distSeg(fx, fy, pts[k][0], pts[k][1], pts[k+1][0], pts[k+1][1])
					if d < bestD {
						bestD = d
						bestT = (float64(k) + st) / float64(steps)
					}
				}
				cover := math.Max(0, math.Min(1, r-bestD+0.5))
				if cover > 0 {
					col := lerpRGBA(colStart, colEnd, bestT)
					blendPixel(c.img, gx, gy, col, cover*alpha)
				}
			}
		}
		return
	}

	// General non-monotonic fallback: bounding-box single-pass distance check.
	hullMinX := math.Min(math.Min(x0, x1), math.Min(cx1, cx2)) - r - 1.5
	hullMaxX := math.Max(math.Max(x0, x1), math.Max(cx1, cx2)) + r + 1.5
	gy0 := max(b.Min.Y, int(math.Floor(hullMinY)))
	gy1 := min(b.Max.Y-1, int(math.Ceil(hullMaxY)))
	gx0 := max(b.Min.X, int(math.Floor(hullMinX)))
	gx1 := min(b.Max.X-1, int(math.Ceil(hullMaxX)))
	for gy := gy0; gy <= gy1; gy++ {
		fy := float64(gy) + 0.5
		for gx := gx0; gx <= gx1; gx++ {
			fx := float64(gx) + 0.5
			bestD := math.MaxFloat64
			bestT := 0.0
			for k := 0; k < steps; k++ {
				d, st := distSeg(fx, fy, pts[k][0], pts[k][1], pts[k+1][0], pts[k+1][1])
				if d < bestD {
					bestD = d
					bestT = (float64(k) + st) / float64(steps)
				}
			}
			cover := math.Max(0, math.Min(1, r-bestD+0.5))
			if cover > 0 {
				col := lerpRGBA(colStart, colEnd, bestT)
				blendPixel(c.img, gx, gy, col, cover*alpha)
			}
		}
	}
}

// sheetHeader draws a modern themed hero header with a 5pt multi-stop brand
// gradient ribbon, subtle ambient horizontal surface wash, and crisp divider.
func (c sheetCanvas) sheetHeader(w, h int) {
	if c.img == nil || w <= 0 || h <= 0 {
		return
	}
	c.hGradientRect3(0, 0, w, 5, c.pal.accent, c.pal.accent2, c.pal.accent3)
	c.hGradientRect(0, 5, w, max(0, h-6), c.pal.headerGradStart, c.pal.headerGradEnd)
	c.rect(0, h-1, w, 1, c.pal.border)
}

// brandWordmark renders a crisp brand pill with a gradient tide mark on the
// right side of a header and returns its logical width so callers can fit
// adjacent header titles without overlap.
func (c sheetCanvas) brandWordmark(rightX, boxY, boxH int, brand string) int {
	if strings.TrimSpace(brand) == "" {
		brand = defaultReportBrand
	}
	text := fitW(c.face, brand, 12, weightSemiBold, 200)
	tw := int(math.Ceil(c.face.measureW(text, 12, weightSemiBold)))
	pillH := min(26, boxH)
	pillW := tw + 30
	px := rightX - pillW
	py := boxY + (boxH-pillH)/2
	c.roundRectBorder(px, py, pillW, pillH, pillH/2, c.pal.surfaceSubtle, c.pal.border)
	// Crisp mini dual-tone gradient tide bar inside the pill
	c.hGradientRoundRect(px+9, py+(pillH-8)/2, 8, 8, 4, c.pal.accent, c.pal.accent2)
	c.textMidW(px+22, py, pillH, 12, weightSemiBold, text, c.pal.inkSecondary)
	return pillW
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
	view = applyViewOptions(view, opts)
	norm := normalized(opts)
	lang := norm.Lang
	loc := localeFor(lang)
	pal := paletteFor(norm.Theme)
	scale := norm.Scale

	width := singleNarrowWidth
	var height int
	var renderAt func(band *image.RGBA, activeScale int)

	regular, topology := reportSections(view)
	if topology && len(regular.Nodes) == 0 {
		prepared := prepareTopology(face, view, 0, true, opts)
		width = prepared.width
		height = max(pageMinH, prepared.draw(nil, face, view, pal, 1, opts))
		renderAt = func(band *image.RGBA, activeScale int) {
			prepared.draw(band, face, view, pal, activeScale, opts)
		}
	} else if !singleSite(view) {
		hasService := false
		hasNonService := false
		for _, n := range regular.Nodes {
			for _, m := range n.Metrics {
				if strings.HasPrefix(m.ItemID, "service.") {
					hasService = true
				} else {
					hasNonService = true
				}
			}
		}
		pureUnlock := hasService && !hasNonService
		if pureUnlock && !customTitle && loc.isDefaultTitle(regular.Title) {
			regular.Title = loc.unlockTitle
		}
		matrix := sizeMatrix(face, regular, opts)
		width = matrix.width
		var preparedTopo preparedTopology
		if topology {
			preparedTopo = prepareTopology(face, view, width, false, opts)
			if preparedTopo.width > matrix.width {
				width = preparedTopo.width
				extra := width - matrix.width
				if len(matrix.columns) > 0 {
					matrix.name += extra / 4
					extra -= extra / 4
					for i := range matrix.columns {
						inc := extra / (len(matrix.columns) - i)
						matrix.columns[i] += inc
						extra -= inc
					}
				} else {
					matrix.name += extra
				}
				matrix.width = width
			}
		}
		preparedMatrix := matrix.prepare(face, regular, pureUnlock, !topology, opts)
		matrixH := preparedMatrix.draw(nil, face, regular, pal, 1, opts)
		if !topology {
			height = max(pageMinH, matrixH)
			renderAt = func(band *image.RGBA, activeScale int) {
				preparedMatrix.draw(band, face, regular, pal, activeScale, opts)
			}
		} else {
			topoH := preparedTopo.draw(nil, face, view, pal, 1, opts)
			height = max(pageMinH, matrixH+topoH)
			renderAt = func(band *image.RGBA, activeScale int) {
				b := band.Bounds()
				physMatrixH := matrixH * activeScale
				physW := width * activeScale
				if b.Min.Y < physMatrixH {
					preparedMatrix.draw(band, face, regular, pal, activeScale, opts)
				}
				if b.Max.Y > physMatrixH {
					ov0 := max(b.Min.Y, physMatrixH)
					ov1 := b.Max.Y
					off := (ov0 - b.Min.Y) * band.Stride
					bottom := &image.RGBA{
						Pix:    band.Pix[off : off+(ov1-ov0)*band.Stride],
						Stride: band.Stride,
						Rect:   image.Rect(0, ov0-physMatrixH, physW, ov1-physMatrixH),
					}
					preparedTopo.draw(bottom, face, view, pal, activeScale, opts)
				}
			}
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

	drawBand := func(band *image.RGBA) {
		renderAt(band, scale)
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
