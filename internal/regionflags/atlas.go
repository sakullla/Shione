// Package regionflags renders ISO regional indicator pairs using an offline flag-icons atlas.
package regionflags

import (
	"bytes"
	_ "embed"
	"image"

	"image/png"
	"sync"
	"unicode/utf8"
)

//go:embed flags.png
var PNG []byte
var atlas = sync.OnceValue(func() image.Image {
	im, err := png.Decode(bytes.NewReader(PNG))
	if err != nil {
		panic(err)
	}
	return im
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
	rect := image.Rect(x, y, x+width, y+width*3/4)
	src := atlas()
	for row := 0; row < rect.Dy(); row++ {
		for col := 0; col < rect.Dx(); col++ {
			c := src.At(sx+col*48/rect.Dx(), sy+row*36/rect.Dy())
			if _, _, _, a := c.RGBA(); a != 0 {
				dst.Set(x+col, y+row, c)
			}
		}
	}
}
