// Package regionflags renders ISO regional indicator pairs using an offline flag-icons atlas.
package regionflags

import (
	"bytes"
	_ "embed"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"sync"
	"unicode/utf8"
)

//go:embed flags.png
var PNG []byte

const (
	atlasTileW = 48
	atlasTileH = 36
)

var atlas = sync.OnceValue(func() *image.NRGBA {
	im, err := png.Decode(bytes.NewReader(PNG))
	if err != nil {
		panic(err)
	}
	if src, ok := im.(*image.NRGBA); ok {
		return src
	}
	src := image.NewNRGBA(im.Bounds())
	draw.Draw(src, src.Bounds(), im, im.Bounds().Min, draw.Src)
	return src
})

// DrawOptions configures HiDPI scaling, rounded corners and inset border styling
// when rasterizing a flag from the 48x36 atlas.
type DrawOptions struct {
	// Scale is the display density multiplier (1 or 2). Values <= 0 are inferred
	// from width (2 when width >= 24, otherwise 1).
	Scale int
	// CornerR overrides the rounded corner radius in physical pixels. Values <= 0
	// use a proportional 2.0 * scale radius.
	CornerR float64
	// BorderWidth overrides the inset border width in physical pixels. Values <= 0
	// use a proportional 1.0 * scale stroke.
	BorderWidth float64
	// BorderColor overrides the subtle inset border tint. Zero alpha uses the
	// default light-surface slate rim (rgba(15, 23, 42, 62)).
	BorderColor color.RGBA
}

func indicator(r rune) bool { return r >= 0x1f1e6 && r <= 0x1f1ff }

// Next returns the next token (either a 2-rune regional indicator flag pair or a
// single UTF-8 rune), the remaining string, the first rune, and whether token is
// a flag pair.
func Next(s string) (token, rest string, r rune, flag bool) {
	r, n := utf8.DecodeRuneInString(s)
	if indicator(r) {
		second, m := utf8.DecodeRuneInString(s[n:])
		if indicator(second) {
			n += m
			flag = true
		}
	}
	return s[:n], s[n:], r, flag
}

// Draw renders pair into dst at (x, y) with the requested physical width and 4:3
// aspect ratio using high-quality sampling and scale-appropriate rounded corners.
func Draw(dst *image.RGBA, x, y, width int, pair string) {
	DrawWithOptions(dst, x, y, width, pair, DrawOptions{})
}

// DrawScaled renders pair into dst at (x, y) using an explicit HiDPI scale factor
// for proportional corner radius and border thickness.
func DrawScaled(dst *image.RGBA, x, y, width, scale int, pair string) {
	DrawWithOptions(dst, x, y, width, pair, DrawOptions{Scale: scale})
}

// DrawWithOptions renders pair into dst with explicit scaling, corner and border styling.
func DrawWithOptions(dst *image.RGBA, x, y, width int, pair string, opts DrawOptions) {
	if dst == nil || width <= 0 {
		return
	}
	a, n := utf8.DecodeRuneInString(pair)
	if !indicator(a) {
		return
	}
	var b rune
	for rest := pair[n:]; rest != ""; {
		r, m := utf8.DecodeRuneInString(rest)
		rest = rest[m:]
		if indicator(r) {
			b = r
			break
		}
		// Skip stray variation selectors or zero-width modifiers between indicators.
		if r == 0xFE0F || r == 0xFE0E || r == 0x200D || r == 0x200B || r == 0x200C || r == 0xFEFF {
			continue
		}
		return
	}
	if !indicator(b) {
		return
	}
	// Canonicalize UK (🇺🇰) -> GB (🇬🇧): the flag-icons atlas stores United Kingdom under GB.
	if a == 0x1f1e6+rune('U'-'A') && b == 0x1f1e6+rune('K'-'A') {
		a = 0x1f1e6 + rune('G'-'A')
		b = 0x1f1e6 + rune('B'-'A')
	}
	sx, sy := int(b-0x1f1e6)*atlasTileW, int(a-0x1f1e6)*atlasTileH
	h := max(1, (width*3+2)/4)
	src := atlas()
	sb := src.Bounds()
	if sx < sb.Min.X || sy < sb.Min.Y || sx+atlasTileW > sb.Max.X || sy+atlasTileH > sb.Max.Y {
		return
	}
	bounds := dst.Bounds()
	if x+width <= bounds.Min.X || x >= bounds.Max.X || y+h <= bounds.Min.Y || y >= bounds.Max.Y {
		return
	}

	scale := opts.Scale
	if scale <= 0 {
		if width >= 24 {
			scale = 2
		} else {
			scale = 1
		}
	}
	cornerR := opts.CornerR
	if cornerR <= 0 {
		cornerR = 2.2 * float64(scale)
	}
	maxR := math.Min(float64(width), float64(h)) * 0.45
	if cornerR > maxR {
		cornerR = maxR
	}

	borderW := opts.BorderWidth
	if borderW <= 0 {
		borderW = math.Max(1.0, 0.95*float64(scale))
	}
	borderCol := opts.BorderColor
	if borderCol.A == 0 {
		borderCol = color.RGBA{R: 15, G: 23, B: 42, A: 62}
	}
	borderAlpha := float64(borderCol.A) / 255.0

	fw := float64(width)
	fh := float64(h)
	halfW := fw * 0.5
	halfH := fh * 0.5
	boxX := halfW - cornerR
	boxY := halfH - cornerR

	downsample := width < atlasTileW || h < atlasTileH

	rowStart := max(0, bounds.Min.Y-y)
	rowEnd := min(h, bounds.Max.Y-y)
	colStart := max(0, bounds.Min.X-x)
	colEnd := min(width, bounds.Max.X-x)

	for row := rowStart; row < rowEnd; row++ {
		dy := y + row
		py := float64(row) + 0.5 - halfH
		ay := math.Abs(py) - boxY
		for col := colStart; col < colEnd; col++ {
			dx := x + col
			px := float64(col) + 0.5 - halfW
			ax := math.Abs(px) - boxX

			// Exact signed distance to the rounded rectangle boundary (negative inside).
			ox := math.Max(ax, 0)
			oy := math.Max(ay, 0)
			sdf := math.Hypot(ox, oy) + math.Min(math.Max(ax, ay), 0) - cornerR

			cover := math.Max(0, math.Min(1, 0.5-sdf))
			if cover <= 0 {
				continue
			}

			var sr, sg, sbVal, sa float64
			if downsample {
				sr, sg, sbVal, sa = sampleArea(src, sx, sy, col, row, width, h)
			} else {
				sr, sg, sbVal, sa = sampleBilinear(src, sx, sy, col, row, width, h)
			}
			if sa <= 0.01 {
				continue
			}

			// Anti-aliased inset border along both straight edges and rounded corners.
			innerCover := math.Max(0, math.Min(1, 0.5-(sdf+borderW)))
			ring := cover - innerCover
			if ring > 0 && borderAlpha > 0 {
				ba := (ring / cover) * borderAlpha
				sr = sr*(1-ba) + float64(borderCol.R)*ba
				sg = sg*(1-ba) + float64(borderCol.G)*ba
				sbVal = sbVal*(1-ba) + float64(borderCol.B)*ba
			}

			alpha := sa * cover
			o := dst.PixOffset(dx, dy)
			dst.Pix[o] = uint8(sr*alpha + float64(dst.Pix[o])*(1-alpha) + 0.5)
			dst.Pix[o+1] = uint8(sg*alpha + float64(dst.Pix[o+1])*(1-alpha) + 0.5)
			dst.Pix[o+2] = uint8(sbVal*alpha + float64(dst.Pix[o+2])*(1-alpha) + 0.5)
			dst.Pix[o+3] = 255
		}
	}
}

// sampleArea integrates exact box-filter overlap over the 48x36 atlas tile when
// downsampling so fine flag stripes stay crisp without bilinear aliasing.
func sampleArea(src *image.NRGBA, sx, sy, col, row, dstW, dstH int) (r, g, b, a float64) {
	u0 := float64(col) * float64(atlasTileW) / float64(dstW)
	u1 := float64(col+1) * float64(atlasTileW) / float64(dstW)
	v0 := float64(row) * float64(atlasTileH) / float64(dstH)
	v1 := float64(row+1) * float64(atlasTileH) / float64(dstH)

	ix0 := max(0, int(math.Floor(u0)))
	ix1 := min(atlasTileW-1, int(math.Ceil(u1))-1)
	iy0 := max(0, int(math.Floor(v0)))
	iy1 := min(atlasTileH-1, int(math.Ceil(v1))-1)

	var sumW, sumA, sumR, sumG, sumB float64
	for iy := iy0; iy <= iy1; iy++ {
		wy := math.Min(v1, float64(iy+1)) - math.Max(v0, float64(iy))
		if wy <= 0 {
			continue
		}
		for ix := ix0; ix <= ix1; ix++ {
			wx := math.Min(u1, float64(ix+1)) - math.Max(u0, float64(ix))
			if wx <= 0 {
				continue
			}
			w := wx * wy
			c := src.NRGBAAt(sx+ix, sy+iy)
			ca := float64(c.A) / 255.0
			sumW += w
			sumA += w * ca
			sumR += w * ca * float64(c.R)
			sumG += w * ca * float64(c.G)
			sumB += w * ca * float64(c.B)
		}
	}
	if sumW <= 0 || sumA <= 0 {
		return 0, 0, 0, 0
	}
	return sumR / sumA, sumG / sumA, sumB / sumA, sumA / sumW
}

// sampleBilinear samples the 48x36 atlas tile smoothly when rendering at >=1:1.
func sampleBilinear(src *image.NRGBA, sx, sy, col, row, dstW, dstH int) (r, g, b, a float64) {
	fx := (float64(col)+0.5)*float64(atlasTileW)/float64(dstW) - 0.5
	fy := (float64(row)+0.5)*float64(atlasTileH)/float64(dstH) - 0.5
	fx = math.Max(0, math.Min(float64(atlasTileW-1), fx))
	fy = math.Max(0, math.Min(float64(atlasTileH-1), fy))

	x0 := int(fx)
	y0 := int(fy)
	x1 := min(atlasTileW-1, x0+1)
	y1 := min(atlasTileH-1, y0+1)
	wx := fx - float64(x0)
	wy := fy - float64(y0)

	c00 := src.NRGBAAt(sx+x0, sy+y0)
	c10 := src.NRGBAAt(sx+x1, sy+y0)
	c01 := src.NRGBAAt(sx+x0, sy+y1)
	c11 := src.NRGBAAt(sx+x1, sy+y1)

	w00 := (1 - wx) * (1 - wy)
	w10 := wx * (1 - wy)
	w01 := (1 - wx) * wy
	w11 := wx * wy

	sa := (float64(c00.A)*w00 + float64(c10.A)*w10 + float64(c01.A)*w01 + float64(c11.A)*w11) / 255.0
	if sa <= 0 {
		return 0, 0, 0, 0
	}
	sr := float64(c00.R)*w00 + float64(c10.R)*w10 + float64(c01.R)*w01 + float64(c11.R)*w11
	sg := float64(c00.G)*w00 + float64(c10.G)*w10 + float64(c01.G)*w01 + float64(c11.G)*w11
	sb := float64(c00.B)*w00 + float64(c10.B)*w10 + float64(c01.B)*w01 + float64(c11.B)*w11
	return sr, sg, sb, sa
}
