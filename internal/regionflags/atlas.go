// Package regionflags renders ISO regional indicator pairs using an offline flag-icons atlas.
package regionflags

import (
	"bytes"
	_ "embed"
	"image"
	"image/draw"
	"image/png"
	"sync"
	"unicode/utf8"
)

//go:embed flags.png
var PNG []byte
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

func indicator(r rune) bool { return r >= 0x1f1e6 && r <= 0x1f1ff }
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
func Draw(dst *image.RGBA, x, y, width int, pair string) {
	a, n := utf8.DecodeRuneInString(pair)
	b, _ := utf8.DecodeRuneInString(pair[n:])
	sx, sy := int(b-0x1f1e6)*48, int(a-0x1f1e6)*36
	h := max(1, width*3/4)
	if width <= 0 || h <= 0 {
		return
	}
	src := atlas()
	bounds := dst.Bounds()
	// Sample with bilinear filtering and frame with a subtle 1px border + 2px rounded corners
	// so light flags (e.g. JP, KR, SG) remain crisp against white or tinted backgrounds.
	const cornerR = 2.0
	for row := 0; row < h; row++ {
		dy := y + row
		if dy < bounds.Min.Y || dy >= bounds.Max.Y {
			continue
		}
		fy := (float64(row)+0.5)*36.0/float64(h) - 0.5
		if fy < 0 {
			fy = 0
		}
		if fy > 35 {
			fy = 35
		}
		y0 := int(fy)
		y1 := min(35, y0+1)
		wy := fy - float64(y0)
		for col := 0; col < width; col++ {
			dx := x + col
			if dx < bounds.Min.X || dx >= bounds.Max.X {
				continue
			}
			// Rounded corner coverage
			cover := 1.0
			cx, cy := -1.0, -1.0
			switch {
			case float64(col) < cornerR && float64(row) < cornerR:
				cx, cy = cornerR, cornerR
			case float64(col) >= float64(width)-cornerR && float64(row) < cornerR:
				cx, cy = float64(width)-cornerR, cornerR
			case float64(col) < cornerR && float64(row) >= float64(h)-cornerR:
				cx, cy = cornerR, float64(h)-cornerR
			case float64(col) >= float64(width)-cornerR && float64(row) >= float64(h)-cornerR:
				cx, cy = float64(width)-cornerR, float64(h)-cornerR
			}
			if cx >= 0 {
				ddx, ddy := float64(col)+0.5-cx, float64(row)+0.5-cy
				d := cornerR - (ddx*ddx+ddy*ddy)/(cornerR*cornerR)*cornerR // smooth approx
				if ddx*ddx+ddy*ddy > (cornerR+0.5)*(cornerR+0.5) {
					continue
				}
				dist := ddx*ddx + ddy*ddy
				if dist > (cornerR-0.5)*(cornerR-0.5) {
					// exact sqrt only on the few corner pixels
					r := cornerR - sqrtF(dist) + 0.5
					if r <= 0 {
						continue
					}
					if r < 1 {
						cover = r
					}
				}
				_ = d
			}

			fx := (float64(col)+0.5)*48.0/float64(width) - 0.5
			if fx < 0 {
				fx = 0
			}
			if fx > 47 {
				fx = 47
			}
			x0 := int(fx)
			x1 := min(47, x0+1)
			wx := fx - float64(x0)

			r00, g00, b00, a00 := src.NRGBAAt(sx+x0, sy+y0).RGBA()
			r10, g10, b10, a10 := src.NRGBAAt(sx+x1, sy+y0).RGBA()
			r01, g01, b01, a01 := src.NRGBAAt(sx+x0, sy+y1).RGBA()
			r11, g11, b11, a11 := src.NRGBAAt(sx+x1, sy+y1).RGBA()

			w00 := (1 - wx) * (1 - wy)
			w10 := wx * (1 - wy)
			w01 := (1 - wx) * wy
			w11 := wx * wy
			sa := (float64(a00)*w00 + float64(a10)*w10 + float64(a01)*w01 + float64(a11)*w11) / 65535.0
			if sa <= 0.01 {
				continue
			}
			sr := (float64(r00)*w00 + float64(r10)*w10 + float64(r01)*w01 + float64(r11)*w11) / 257.0
			sg := (float64(g00)*w00 + float64(g10)*w10 + float64(g01)*w01 + float64(g11)*w11) / 257.0
			sb := (float64(b00)*w00 + float64(b10)*w10 + float64(b01)*w01 + float64(b11)*w11) / 257.0

			// Subtle 1px inset border (14% slate ink) so white flags pop cleanly.
			if row == 0 || row == h-1 || col == 0 || col == width-1 {
				const ba = 0.14
				sr = sr*(1-ba) + 15*ba
				sg = sg*(1-ba) + 23*ba
				sb = sb*(1-ba) + 42*ba
			}

			alpha := sa * cover
			o := dst.PixOffset(dx, dy)
			dst.Pix[o] = uint8(sr*alpha + float64(dst.Pix[o])*(1-alpha) + 0.5)
			dst.Pix[o+1] = uint8(sg*alpha + float64(dst.Pix[o+1])*(1-alpha) + 0.5)
			dst.Pix[o+2] = uint8(sb*alpha + float64(dst.Pix[o+2])*(1-alpha) + 0.5)
			dst.Pix[o+3] = 255
		}
	}
}

func sqrtF(v float64) float64 {
	if v <= 0 {
		return 0
	}
	z := v
	for i := 0; i < 6; i++ {
		z = 0.5 * (z + v/z)
	}
	return z
}
