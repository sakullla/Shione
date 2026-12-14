package report

import (
	"image"
	"image/color"
	"math"
)

const (
	watermarkAngleDeg    = -28.0
	watermarkFontSize    = 16
	watermarkMaxLogicalW = 320
)

// watermarkOverlay holds a compact pre-rasterized diagonal grayscale alpha
// stamp that tiles seamlessly across arbitrary horizontal render bands with
// minimal memory overhead.
type watermarkOverlay struct {
	stampW int
	stampH int
	alpha  []uint8
	col    color.RGBA
	lut    [256]uint32
	stepX  int
	stepY  int
}

func prepareWatermark(face *fontFace, pal reportPalette, scale int, opts Options) *watermarkOverlay {
	if face == nil || !opts.watermarkEnabled() {
		return nil
	}
	if scale <= 0 {
		scale = 1
	}
	text := fitW(face, opts.effectiveWatermarkText(), watermarkFontSize, weightSemiBold, watermarkMaxLogicalW)
	if text == "" {
		return nil
	}

	physSize := watermarkFontSize * scale
	tw := face.measureWScaled(text, physSize, weightSemiBold, scale)
	if tw <= 0 {
		return nil
	}
	ascent := face.ascentPixels(physSize)
	descent := face.descentPixels(physSize)
	pad := 4 * scale
	srcW := max(1, int(math.Ceil(tw))+2*pad)
	srcH := max(1, int(math.Ceil(ascent+descent))+2*pad)

	srcImg := image.NewRGBA(image.Rect(0, 0, srcW, srcH))
	face.drawTextWScaled(srcImg, float64(pad), float64(pad), text, physSize, weightSemiBold, scale, color.RGBA{255, 255, 255, 255}, color.RGBA{})

	srcAlpha := make([]uint8, srcW*srcH)
	for y := 0; y < srcH; y++ {
		rowOff := y * srcImg.Stride
		dstOff := y * srcW
		for x := 0; x < srcW; x++ {
			o := rowOff + x*4
			v := srcImg.Pix[o]
			if g := srcImg.Pix[o+1]; g > v {
				v = g
			}
			if b := srcImg.Pix[o+2]; b > v {
				v = b
			}
			srcAlpha[dstOff+x] = v
		}
	}

	rad := watermarkAngleDeg * math.Pi / 180.0
	cosA := math.Cos(rad)
	sinA := math.Sin(rad)
	absCos := math.Abs(cosA)
	absSin := math.Abs(sinA)

	rotW := int(math.Ceil(float64(srcW)*absCos+float64(srcH)*absSin)) + 2
	rotH := int(math.Ceil(float64(srcW)*absSin+float64(srcH)*absCos)) + 2
	rotAlpha := make([]uint8, rotW*rotH)

	srcCX := float64(srcW) / 2.0
	srcCY := float64(srcH) / 2.0
	rotCX := float64(rotW) / 2.0
	rotCY := float64(rotH) / 2.0

	minX, minY := rotW, rotH
	maxX, maxY := -1, -1

	sample := func(ix, iy int) float64 {
		if ix < 0 || ix >= srcW || iy < 0 || iy >= srcH {
			return 0
		}
		return float64(srcAlpha[iy*srcW+ix])
	}

	for y := 0; y < rotH; y++ {
		dy := float64(y) + 0.5 - rotCY
		rowOff := y * rotW
		for x := 0; x < rotW; x++ {
			dx := float64(x) + 0.5 - rotCX
			sx := dx*cosA + dy*sinA + srcCX - 0.5
			sy := -dx*sinA + dy*cosA + srcCY - 0.5
			if sx < -1 || sx > float64(srcW) || sy < -1 || sy > float64(srcH) {
				continue
			}
			x0 := int(math.Floor(sx))
			y0 := int(math.Floor(sy))
			fx := sx - float64(x0)
			fy := sy - float64(y0)
			v00 := sample(x0, y0)
			v10 := sample(x0+1, y0)
			v01 := sample(x0, y0+1)
			v11 := sample(x0+1, y0+1)
			top := v00*(1-fx) + v10*fx
			bot := v01*(1-fx) + v11*fx
			val := top*(1-fy) + bot*fy
			if val < 0.5 {
				continue
			}
			if val > 255 {
				val = 255
			}
			u := uint8(val + 0.5)
			if u == 0 {
				continue
			}
			rotAlpha[rowOff+x] = u
			if x < minX {
				minX = x
			}
			if x > maxX {
				maxX = x
			}
			if y < minY {
				minY = y
			}
			if y > maxY {
				maxY = y
			}
		}
	}
	if maxX < minX || maxY < minY {
		return nil
	}

	stampW := maxX - minX + 1
	stampH := maxY - minY + 1
	trimmed := make([]uint8, stampW*stampH)
	for y := 0; y < stampH; y++ {
		copy(trimmed[y*stampW:(y+1)*stampW], rotAlpha[(minY+y)*rotW+minX:(minY+y)*rotW+minX+stampW])
	}

	opacityPct := opts.effectiveWatermarkOpacity()
	wm := &watermarkOverlay{
		stampW: stampW,
		stampH: stampH,
		alpha:  trimmed,
		col:    pal.ink,
		stepX:  max(stampW+96*scale, 240*scale),
		stepY:  max(stampH+76*scale, 160*scale),
	}
	for i := 0; i < 256; i++ {
		a := uint32(math.Round(float64(i) * float64(opacityPct) / 100.0))
		if a > 255 {
			a = 255
		}
		wm.lut[i] = a
	}
	return wm
}

func floorDiv(a, d int) int {
	q := a / d
	r := a % d
	if r != 0 && ((r < 0) != (d < 0)) {
		q--
	}
	return q
}

// applyBand composites the staggered diagonal watermark tiles onto band using
// global physical coordinates so banded rendering is pixel-identical to
// full-canvas rendering.
func (w *watermarkOverlay) applyBand(band *image.RGBA) {
	if w == nil || band == nil || w.stampW <= 0 || w.stampH <= 0 || w.stepX <= 0 || w.stepY <= 0 {
		return
	}
	b := band.Bounds()
	if b.Empty() {
		return
	}

	firstRow := floorDiv(b.Min.Y-w.stampH, w.stepY)
	lastRow := floorDiv(b.Max.Y-1, w.stepY)
	colR, colG, colB := uint32(w.col.R), uint32(w.col.G), uint32(w.col.B)

	for row := firstRow; row <= lastRow; row++ {
		tileY := row * w.stepY
		y0 := max(b.Min.Y, tileY)
		y1 := min(b.Max.Y, tileY+w.stampH)
		if y0 >= y1 {
			continue
		}
		xShift := 0
		if row&1 != 0 {
			xShift = w.stepX / 2
		}
		firstCol := floorDiv(b.Min.X-xShift-w.stampW, w.stepX)
		lastCol := floorDiv(b.Max.X-1-xShift, w.stepX)
		for col := firstCol; col <= lastCol; col++ {
			tileX := col*w.stepX + xShift
			x0 := max(b.Min.X, tileX)
			x1 := min(b.Max.X, tileX+w.stampW)
			if x0 >= x1 {
				continue
			}
			for py := y0; py < y1; py++ {
				sy := py - tileY
				srcRow := w.alpha[sy*w.stampW : (sy+1)*w.stampW]
				for px := x0; px < x1; px++ {
					sa := srcRow[px-tileX]
					if sa == 0 {
						continue
					}
					a := w.lut[sa]
					if a == 0 {
						continue
					}
					inv := 255 - a
					o := band.PixOffset(px, py)
					band.Pix[o] = uint8((colR*a + uint32(band.Pix[o])*inv + 127) / 255)
					band.Pix[o+1] = uint8((colG*a + uint32(band.Pix[o+1])*inv + 127) / 255)
					band.Pix[o+2] = uint8((colB*a + uint32(band.Pix[o+2])*inv + 127) / 255)
					band.Pix[o+3] = 255
				}
			}
		}
	}
}
