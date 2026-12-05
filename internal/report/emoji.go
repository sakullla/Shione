package report

import (
	"image"
	"image/color"
	"math"
	"sort"
	"unicode/utf8"

	"github.com/tideecho/tideecho/internal/regionflags"
)

// isZeroWidthEmojiModifier reports whether r is a non-printing emoji modifier,
// variation selector, or Unicode tag character that must never render as a
// .notdef tofu box or corrupt adjacent glyphs.
func isZeroWidthEmojiModifier(r rune) bool {
	switch {
	case r == 0xFE0F, r == 0xFE0E, r == 0x200D, r == 0x200B, r == 0x200C, r == 0x20E3, r == 0xFEFF:
		return true
	case r >= 0x1F3FB && r <= 0x1F3FF: // Fitzpatrick skin tone modifiers
		return true
	case r >= 0xE0020 && r <= 0xE007F: // Unicode tag characters (subdivision flags)
		return true
	default:
		return false
	}
}

func isRegionalIndicator(r rune) bool {
	return r >= 0x1F1E6 && r <= 0x1F1FF
}

// nextTextToken advances by one atomic visual cluster: either a 2-rune ISO
// regional indicator flag (even if separated by or followed by stray variation
// selectors) or a base rune together with any trailing variation selectors /
// skin-tone modifiers / Unicode tag characters so wrapping and truncation never
// split emoji.
func nextTextToken(s string) (token, rest string, r rune, flag bool) {
	token, rest, r, flag = regionflags.Next(s)
	consumed := len(token)
	if !flag && isRegionalIndicator(r) && rest != "" {
		// Guard regional indicator pairing against stray variation selectors / zero-width chars.
		peekRest := rest
		peekConsumed := consumed
		for peekRest != "" {
			nr, sz := utf8.DecodeRuneInString(peekRest)
			if isZeroWidthEmojiModifier(nr) {
				peekConsumed += sz
				peekRest = peekRest[sz:]
				continue
			}
			if isRegionalIndicator(nr) {
				consumed = peekConsumed + sz
				rest = peekRest[sz:]
				flag = true
			}
			break
		}
	}
	for rest != "" {
		nr, sz := utf8.DecodeRuneInString(rest)
		if !isZeroWidthEmojiModifier(nr) {
			break
		}
		consumed += sz
		rest = rest[sz:]
	}
	return s[:consumed], rest, r, flag
}

func emojiAdvanceFor(size, scale int) float64 {
	if scale <= 0 {
		scale = 1
	}
	return float64(size) + float64(2*scale)
}

func fallbackGlyphAdvanceFor(size, scale int) float64 {
	if scale <= 0 {
		scale = 1
	}
	return float64(size)*0.65 + float64(scale)
}

// isSupportedEmoji reports whether r is covered by the built-in offline vector
// emoji renderer for common proxy/node icons.
func isSupportedEmoji(r rune) bool {
	switch r {
	case '⚡', '🚀', '🔥', '💎', '⭐', '🌟', '✨', '✈',
		'🛡', '🔒', '🔐', '🌐', '🌍', '🌎', '🌏', '👑',
		'🎮', '🎬', '📺', '🎵', '🎶', '🏠', '🏢', '📡', '📶',
		'✅', '✔', '❌', '⚠', '❤', '💙', '💚', '💜',
		'🔴', '🟠', '🟡', '🟢', '🔵', '🟣', '⚪', '⚫',
		'☀', '☁', '🌊', '❄', '🎯', '🧭', '⚙', '📌', '🏷':
		return true
	}
	return false
}

// drawEmojiIcon renders a crisp anti-aliased vector icon directly in physical
// pixel coordinates clipped to dst.Bounds(). Returns true if r was handled.
func drawEmojiIcon(dst *image.RGBA, penX, baseline float64, size, scale int, r rune, fg color.RGBA) bool {
	if !isSupportedEmoji(r) {
		return false
	}
	if dst == nil || size <= 0 {
		return true
	}
	s := float64(size) * 0.92
	if s < 6 {
		s = 6
	}
	cx := penX + emojiAdvanceFor(size, scale)/2.0
	cy := baseline - 0.36*float64(size)
	ox := cx - s/2.0
	oy := cy - s/2.0

	b := dst.Bounds()
	if oy+s+2 < float64(b.Min.Y) || oy-2 >= float64(b.Max.Y) {
		return true
	}

	pt := func(u, v float64) pixelPoint {
		return pixelPoint{x: ox + u*s, y: oy + v*s}
	}

	amber := color.RGBA{0xf5, 0x9e, 0x0b, 0xff}
	amberBright := color.RGBA{0xfb, 0xbf, 0x24, 0xff}
	orange := color.RGBA{0xf9, 0x73, 0x16, 0xff}
	red := color.RGBA{0xef, 0x44, 0x44, 0xff}
	cyan := color.RGBA{0x06, 0xb6, 0xd4, 0xff}
	tide := color.RGBA{0x0e, 0x74, 0x90, 0xff}
	sky := color.RGBA{0x38, 0xbd, 0xf8, 0xff}
	blue := color.RGBA{0x3b, 0x82, 0xf6, 0xff}
	indigo := color.RGBA{0x63, 0x66, 0xf1, 0xff}
	purple := color.RGBA{0xa8, 0x55, 0xf7, 0xff}
	green := color.RGBA{0x10, 0xb9, 0x81, 0xff}
	slate := color.RGBA{0x64, 0x74, 0x8b, 0xff}
	white := color.RGBA{0xff, 0xff, 0xff, 0xff}

	switch r {
	case '⚡': // Lightning bolt
		fillPolyAA(dst, []pixelPoint{
			pt(0.58, 0.05), pt(0.20, 0.54), pt(0.47, 0.54),
			pt(0.38, 0.95), pt(0.80, 0.44), pt(0.53, 0.44),
		}, amber)
	case '🚀': // Sleek rocket
		// Flame
		fillPolyAA(dst, []pixelPoint{
			pt(0.20, 0.80), pt(0.10, 0.92), pt(0.32, 0.86),
		}, orange)
		// Body diagonal
		fillPolyAA(dst, []pixelPoint{
			pt(0.88, 0.12), pt(0.76, 0.48), pt(0.48, 0.76),
			pt(0.24, 0.52), pt(0.52, 0.24),
		}, cyan)
		// Nose highlight
		fillPolyAA(dst, []pixelPoint{
			pt(0.88, 0.12), pt(0.78, 0.34), pt(0.66, 0.22),
		}, red)
		// Window
		fillCircleAA(dst, ox+0.57*s, oy+0.43*s, s*0.10, white)
	case '🔥': // Flame
		fillPolyAA(dst, []pixelPoint{
			pt(0.52, 0.06), pt(0.72, 0.30), pt(0.82, 0.56),
			pt(0.74, 0.82), pt(0.50, 0.94), pt(0.26, 0.82),
			pt(0.18, 0.58), pt(0.32, 0.34), pt(0.40, 0.46),
		}, orange)
		fillPolyAA(dst, []pixelPoint{
			pt(0.50, 0.38), pt(0.64, 0.62), pt(0.58, 0.84),
			pt(0.50, 0.90), pt(0.40, 0.82), pt(0.36, 0.64),
		}, amberBright)
	case '💎': // Faceted diamond
		fillPolyAA(dst, []pixelPoint{
			pt(0.24, 0.16), pt(0.76, 0.16), pt(0.94, 0.42),
			pt(0.50, 0.90), pt(0.06, 0.42),
		}, cyan)
		fillPolyAA(dst, []pixelPoint{
			pt(0.34, 0.16), pt(0.66, 0.16), pt(0.72, 0.42), pt(0.28, 0.42),
		}, sky)
	case '⭐', '🌟': // 5-point star
		var star []pixelPoint
		for i := 0; i < 10; i++ {
			rad := s * 0.46
			if i%2 == 1 {
				rad = s * 0.20
			}
			ang := -math.Pi/2 + float64(i)*math.Pi/5.0
			star = append(star, pixelPoint{x: cx + math.Cos(ang)*rad, y: cy + math.Sin(ang)*rad})
		}
		fillPolyAA(dst, star, amber)
	case '✨': // 4-point sparkle
		fillPolyAA(dst, []pixelPoint{
			pt(0.50, 0.06), pt(0.60, 0.40), pt(0.94, 0.50), pt(0.60, 0.60),
			pt(0.50, 0.94), pt(0.40, 0.60), pt(0.06, 0.50), pt(0.40, 0.40),
		}, amberBright)
	case '✈': // Airplane
		fillPolyAA(dst, []pixelPoint{
			pt(0.92, 0.14), pt(0.74, 0.40), pt(0.84, 0.82), pt(0.72, 0.86),
			pt(0.56, 0.54), pt(0.36, 0.68), pt(0.38, 0.86), pt(0.28, 0.90),
			pt(0.20, 0.72), pt(0.08, 0.64), pt(0.14, 0.56), pt(0.30, 0.56),
			pt(0.44, 0.38), pt(0.14, 0.24), pt(0.20, 0.14), pt(0.60, 0.24),
		}, sky)
	case '🛡': // Shield
		fillPolyAA(dst, []pixelPoint{
			pt(0.50, 0.08), pt(0.86, 0.22), pt(0.82, 0.60),
			pt(0.50, 0.92), pt(0.18, 0.60), pt(0.14, 0.22),
		}, tide)
		fillPolyAA(dst, []pixelPoint{
			pt(0.50, 0.16), pt(0.76, 0.26), pt(0.73, 0.56),
			pt(0.50, 0.82), pt(0.50, 0.16),
		}, cyan)
	case '🔒', '🔐': // Lock
		strokeArcTopAA(dst, cx, oy+0.40*s, s*0.22, math.Max(1.4, s*0.11), slate)
		fillPolyAA(dst, []pixelPoint{
			pt(0.20, 0.42), pt(0.80, 0.42), pt(0.80, 0.90), pt(0.20, 0.90),
		}, amber)
	case '🌐', '🌍', '🌎', '🌏': // Globe
		fillCircleAA(dst, cx, cy, s*0.42, tide)
		fillCircleAA(dst, cx, cy, s*0.34, cyan)
		strokeLineAA(dst, ox+0.14*s, cy, ox+0.86*s, cy, math.Max(1.0, s*0.07), white, 0.75)
		strokeLineAA(dst, cx, oy+0.14*s, cx, oy+0.86*s, math.Max(1.0, s*0.07), white, 0.75)
	case '👑': // Crown
		fillPolyAA(dst, []pixelPoint{
			pt(0.12, 0.78), pt(0.12, 0.30), pt(0.34, 0.50), pt(0.50, 0.20),
			pt(0.66, 0.50), pt(0.88, 0.30), pt(0.88, 0.78),
		}, amber)
	case '🎮': // Gamepad
		fillPolyAA(dst, []pixelPoint{
			pt(0.20, 0.34), pt(0.80, 0.34), pt(0.90, 0.68), pt(0.74, 0.78),
			pt(0.62, 0.62), pt(0.38, 0.62), pt(0.26, 0.78), pt(0.10, 0.68),
		}, indigo)
		fillCircleAA(dst, ox+0.32*s, oy+0.48*s, s*0.07, white)
		fillCircleAA(dst, ox+0.68*s, oy+0.48*s, s*0.07, cyan)
	case '🎬', '📺': // Screen / Video
		fillPolyAA(dst, []pixelPoint{
			pt(0.12, 0.22), pt(0.88, 0.22), pt(0.88, 0.80), pt(0.12, 0.80),
		}, indigo)
		fillPolyAA(dst, []pixelPoint{
			pt(0.42, 0.36), pt(0.68, 0.51), pt(0.42, 0.66),
		}, white)
	case '🎵', '🎶': // Music note
		fillCircleAA(dst, ox+0.34*s, oy+0.74*s, s*0.14, purple)
		strokeLineAA(dst, ox+0.46*s, oy+0.74*s, ox+0.46*s, oy+0.18*s, math.Max(1.4, s*0.10), purple, 1.0)
		fillPolyAA(dst, []pixelPoint{
			pt(0.44, 0.16), pt(0.80, 0.26), pt(0.80, 0.40), pt(0.44, 0.30),
		}, purple)
	case '🏠': // Residential house
		fillPolyAA(dst, []pixelPoint{
			pt(0.50, 0.12), pt(0.92, 0.48), pt(0.08, 0.48),
		}, red)
		fillPolyAA(dst, []pixelPoint{
			pt(0.20, 0.46), pt(0.80, 0.46), pt(0.80, 0.88), pt(0.20, 0.88),
		}, amberBright)
		fillPolyAA(dst, []pixelPoint{
			pt(0.42, 0.60), pt(0.58, 0.60), pt(0.58, 0.88), pt(0.42, 0.88),
		}, tide)
	case '🏢': // Datacenter / building
		fillPolyAA(dst, []pixelPoint{
			pt(0.22, 0.14), pt(0.78, 0.14), pt(0.78, 0.88), pt(0.22, 0.88),
		}, slate)
		for _, wy := range []float64{0.26, 0.46, 0.66} {
			for _, wx := range []float64{0.34, 0.58} {
				fillPolyAA(dst, []pixelPoint{
					pt(wx, wy), pt(wx+0.12, wy), pt(wx+0.12, wy+0.10), pt(wx, wy+0.10),
				}, sky)
			}
		}
	case '📡', '📶': // Signal bars
		for i, h := range []float64{0.24, 0.44, 0.64, 0.82} {
			x0 := 0.12 + float64(i)*0.21
			fillPolyAA(dst, []pixelPoint{
				pt(x0, 0.90-h), pt(x0+0.14, 0.90-h), pt(x0+0.14, 0.90), pt(x0, 0.90),
			}, cyan)
		}
	case '✅', '✔': // Green check
		fillCircleAA(dst, cx, cy, s*0.42, green)
		strokeLineAA(dst, ox+0.28*s, oy+0.52*s, ox+0.44*s, oy+0.68*s, math.Max(1.5, s*0.11), white, 1.0)
		strokeLineAA(dst, ox+0.44*s, oy+0.68*s, ox+0.74*s, oy+0.34*s, math.Max(1.5, s*0.11), white, 1.0)
	case '❌': // Red cross
		strokeLineAA(dst, ox+0.22*s, oy+0.22*s, ox+0.78*s, oy+0.78*s, math.Max(1.6, s*0.13), red, 1.0)
		strokeLineAA(dst, ox+0.78*s, oy+0.22*s, ox+0.22*s, oy+0.78*s, math.Max(1.6, s*0.13), red, 1.0)
	case '⚠': // Warning triangle
		fillPolyAA(dst, []pixelPoint{
			pt(0.50, 0.10), pt(0.92, 0.86), pt(0.08, 0.86),
		}, amber)
		strokeLineAA(dst, cx, oy+0.34*s, cx, oy+0.60*s, math.Max(1.4, s*0.10), white, 1.0)
		fillCircleAA(dst, cx, oy+0.73*s, s*0.06, white)
	case '🔴':
		fillCircleAA(dst, cx, cy, s*0.38, red)
	case '🟠':
		fillCircleAA(dst, cx, cy, s*0.38, orange)
	case '🟡':
		fillCircleAA(dst, cx, cy, s*0.38, amberBright)
	case '🟢':
		fillCircleAA(dst, cx, cy, s*0.38, green)
	case '🔵':
		fillCircleAA(dst, cx, cy, s*0.38, blue)
	case '🟣':
		fillCircleAA(dst, cx, cy, s*0.38, purple)
	case '⚪':
		fillCircleAA(dst, cx, cy, s*0.38, slate)
		fillCircleAA(dst, cx, cy, s*0.30, white)
	case '⚫':
		fillCircleAA(dst, cx, cy, s*0.38, fg)
	case '❤', '💙', '💚', '💜':
		hcol := red
		switch r {
		case '💙':
			hcol = blue
		case '💚':
			hcol = green
		case '💜':
			hcol = purple
		}
		fillCircleAA(dst, ox+0.34*s, oy+0.36*s, s*0.22, hcol)
		fillCircleAA(dst, ox+0.66*s, oy+0.36*s, s*0.22, hcol)
		fillPolyAA(dst, []pixelPoint{
			pt(0.14, 0.44), pt(0.86, 0.44), pt(0.50, 0.88),
		}, hcol)
	case '☀':
		fillCircleAA(dst, cx, cy, s*0.26, amber)
		for i := 0; i < 8; i++ {
			ang := float64(i) * math.Pi / 4.0
			strokeLineAA(dst, cx+math.Cos(ang)*s*0.32, cy+math.Sin(ang)*s*0.32, cx+math.Cos(ang)*s*0.45, cy+math.Sin(ang)*s*0.45, math.Max(1.2, s*0.08), amber, 1.0)
		}
	case '☁':
		fillCircleAA(dst, ox+0.36*s, oy+0.56*s, s*0.22, sky)
		fillCircleAA(dst, ox+0.62*s, oy+0.52*s, s*0.24, sky)
		fillPolyAA(dst, []pixelPoint{
			pt(0.24, 0.56), pt(0.76, 0.56), pt(0.76, 0.76), pt(0.24, 0.76),
		}, sky)
	case '🌊':
		strokeLineAA(dst, ox+0.12*s, oy+0.44*s, ox+0.44*s, oy+0.30*s, math.Max(1.5, s*0.12), cyan, 1.0)
		strokeLineAA(dst, ox+0.44*s, oy+0.30*s, ox+0.66*s, oy+0.52*s, math.Max(1.5, s*0.12), cyan, 1.0)
		strokeLineAA(dst, ox+0.66*s, oy+0.52*s, ox+0.88*s, oy+0.38*s, math.Max(1.5, s*0.12), cyan, 1.0)
		strokeLineAA(dst, ox+0.14*s, oy+0.72*s, ox+0.50*s, oy+0.60*s, math.Max(1.4, s*0.10), tide, 1.0)
		strokeLineAA(dst, ox+0.50*s, oy+0.60*s, ox+0.86*s, oy+0.72*s, math.Max(1.4, s*0.10), tide, 1.0)
	case '❄':
		for i := 0; i < 3; i++ {
			ang := float64(i) * math.Pi / 3.0
			strokeLineAA(dst, cx-math.Cos(ang)*s*0.40, cy-math.Sin(ang)*s*0.40, cx+math.Cos(ang)*s*0.40, cy+math.Sin(ang)*s*0.40, math.Max(1.2, s*0.09), sky, 1.0)
		}
	case '🎯':
		fillCircleAA(dst, cx, cy, s*0.42, red)
		fillCircleAA(dst, cx, cy, s*0.27, white)
		fillCircleAA(dst, cx, cy, s*0.14, red)
	case '🧭', '⚙':
		fillCircleAA(dst, cx, cy, s*0.38, slate)
		fillCircleAA(dst, cx, cy, s*0.16, white)
	case '📌', '🏷':
		fillCircleAA(dst, cx, oy+0.32*s, s*0.22, red)
		strokeLineAA(dst, cx, oy+0.50*s, cx, oy+0.88*s, math.Max(1.4, s*0.10), slate, 1.0)
	default:
		return false
	}
	return true
}

// drawMissingGlyphFallback renders a subtle clean diamond bullet instead of the
// font's rectangular .notdef tofu box for unmapped Unicode symbols/emoji.
func drawMissingGlyphFallback(dst *image.RGBA, penX, baseline float64, size, scale int, col color.RGBA) {
	if dst == nil || size <= 0 {
		return
	}
	adv := fallbackGlyphAdvanceFor(size, scale)
	cx := penX + adv/2.0
	cy := baseline - 0.34*float64(size)
	r := math.Max(2.2, float64(size)*0.18)
	muted := color.RGBA{R: col.R, G: col.G, B: col.B, A: uint8(float64(col.A) * 0.45)}
	fillPolyAA(dst, []pixelPoint{
		{x: cx, y: cy - r},
		{x: cx + r, y: cy},
		{x: cx, y: cy + r},
		{x: cx - r, y: cy},
	}, muted)
}

func fillCircleAA(dst *image.RGBA, cx, cy, r float64, col color.RGBA) {
	if dst == nil || r <= 0 || col.A == 0 {
		return
	}
	b := dst.Bounds()
	y0 := max(b.Min.Y, int(math.Floor(cy-r-1)))
	y1 := min(b.Max.Y-1, int(math.Ceil(cy+r+1)))
	if y0 > y1 {
		return
	}
	x0 := max(b.Min.X, int(math.Floor(cx-r-1)))
	x1 := min(b.Max.X-1, int(math.Ceil(cx+r+1)))
	a := float64(col.A) / 255.0
	for py := y0; py <= y1; py++ {
		for px := x0; px <= x1; px++ {
			dx, dy := float64(px)+0.5-cx, float64(py)+0.5-cy
			cover := math.Max(0, math.Min(1, r-math.Hypot(dx, dy)+0.5))
			if cover > 0 {
				blendPixel(dst, px, py, col, cover*a)
			}
		}
	}
}

func strokeLineAA(dst *image.RGBA, x0, y0, x1, y1, thickness float64, col color.RGBA, alpha float64) {
	if dst == nil || thickness <= 0 || alpha <= 0 || col.A == 0 {
		return
	}
	r := thickness / 2.0
	b := dst.Bounds()
	minY := max(b.Min.Y, int(math.Floor(math.Min(y0, y1)-r-1)))
	maxY := min(b.Max.Y-1, int(math.Ceil(math.Max(y0, y1)+r+1)))
	if minY > maxY {
		return
	}
	minX := max(b.Min.X, int(math.Floor(math.Min(x0, x1)-r-1)))
	maxX := min(b.Max.X-1, int(math.Ceil(math.Max(x0, x1)+r+1)))
	vx, vy := x1-x0, y1-y0
	lenSq := vx*vx + vy*vy
	a := alpha * float64(col.A) / 255.0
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
			cover := math.Max(0, math.Min(1, r-math.Hypot(dx, dy)+0.5))
			if cover > 0 {
				blendPixel(dst, px, py, col, cover*a)
			}
		}
	}
}

func strokeArcTopAA(dst *image.RGBA, cx, cy, radius, thickness float64, col color.RGBA) {
	const segs = 10
	prevX := cx - radius
	prevY := cy
	for i := 1; i <= segs; i++ {
		ang := math.Pi - float64(i)*math.Pi/float64(segs)
		nx := cx + math.Cos(ang)*radius
		ny := cy - math.Sin(ang)*radius
		strokeLineAA(dst, prevX, prevY, nx, ny, thickness, col, 1.0)
		prevX, prevY = nx, ny
	}
}

func fillPolyAA(dst *image.RGBA, poly []pixelPoint, col color.RGBA) {
	if dst == nil || len(poly) < 3 || col.A == 0 {
		return
	}
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for _, p := range poly {
		minX = math.Min(minX, p.x)
		minY = math.Min(minY, p.y)
		maxX = math.Max(maxX, p.x)
		maxY = math.Max(maxY, p.y)
	}
	b := dst.Bounds()
	y0 := max(b.Min.Y, int(math.Floor(minY)))
	y1 := min(b.Max.Y-1, int(math.Ceil(maxY)))
	if y0 > y1 {
		return
	}
	x0 := max(b.Min.X, int(math.Floor(minX)))
	x1 := min(b.Max.X-1, int(math.Ceil(maxX)))
	if x0 > x1 {
		return
	}
	const subRows = 4
	colA := float64(col.A) / 255.0
	xs := make([]float64, 0, len(poly))
	rowCov := make([]float64, x1-x0+1)
	for py := y0; py <= y1; py++ {
		clear(rowCov)
		for sub := 0; sub < subRows; sub++ {
			sy := float64(py) + (float64(sub)+0.5)/float64(subRows)
			xs = xs[:0]
			last := poly[len(poly)-1]
			for _, p := range poly {
				if (last.y <= sy && sy < p.y) || (p.y <= sy && sy < last.y) {
					ix := last.x + (sy-last.y)*(p.x-last.x)/(p.y-last.y)
					xs = append(xs, ix)
				}
				last = p
			}
			sort.Float64s(xs)
			for k := 0; k+1 < len(xs); k += 2 {
				sx0, sx1 := xs[k], xs[k+1]
				if sx1 <= sx0 {
					continue
				}
				pxStart := max(x0, int(math.Floor(sx0)))
				pxEnd := min(x1, int(math.Ceil(sx1))-1)
				for px := pxStart; px <= pxEnd; px++ {
					l := math.Max(sx0, float64(px))
					r := math.Min(sx1, float64(px+1))
					if r > l {
						rowCov[px-x0] += (r - l) / float64(subRows)
					}
				}
			}
		}
		for px := x0; px <= x1; px++ {
			cov := rowCov[px-x0]
			if cov > 0 {
				if cov > 1 {
					cov = 1
				}
				blendPixel(dst, px, py, col, cov*colA)
			}
		}
	}
}
