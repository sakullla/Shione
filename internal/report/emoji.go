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
		'☀', '☁', '🌊', '❄', '🎯', '🧭', '⚙', '📌', '🏷',
		// Transport / high-speed / relay
		'🚄', '🚅', '🛸', '🏎', '🚗', '🚢', '🛰', '🛫', '🛬',
		// Billing / multiplier / VIP / bonus / energy
		'💰', '💵', '🎁', '🏆', '🥇', '🎖', '🎫', '🔋', '🪫', '💯',
		// Network / AI / hardware / security / notice
		'🤖', '💻', '🖥', '📱', '🔌', '🔗', '🔑', '🔓', '🧪', '🔔', '📢', '📣',
		// Status / alerts / badges / geometric indicators
		'🚫', '⛔', '❗', '❓', 'ℹ', '🆕', '🆓', '🆙', '🆘',
		'🟩', '🟥', '🟨', '🟦', '🟧', '🟪', '🔶', '🔷', '🔸', '🔹',
		// Region / nature / time / charts / reactions / flags
		'🌈', '🌙', '🌸', '🍁', '🍀', '🌲', '🏝', '🗼', '🗽', '🌉',
		'⏰', '⏳', '📅', '📊', '📈', '📉',
		'💛', '🧡', '🖤', '🤍', '👍', '🎉', '🏴', '🚩':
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

	// --- Transport / High-speed / Relay ---
	case '🚄', '🚅': // High-speed bullet train
		fillPolyAA(dst, []pixelPoint{
			pt(0.10, 0.34), pt(0.68, 0.34), pt(0.92, 0.56),
			pt(0.86, 0.72), pt(0.10, 0.72),
		}, sky)
		fillPolyAA(dst, []pixelPoint{
			pt(0.10, 0.54), pt(0.84, 0.54), pt(0.88, 0.62), pt(0.10, 0.62),
		}, blue)
		fillPolyAA(dst, []pixelPoint{
			pt(0.56, 0.38), pt(0.74, 0.38), pt(0.82, 0.49), pt(0.56, 0.49),
		}, white)
		strokeLineAA(dst, ox+0.10*s, oy+0.80*s, ox+0.90*s, oy+0.80*s, math.Max(1.2, s*0.08), slate, 1.0)
	case '🛸': // Flying saucer / UFO
		fillCircleAA(dst, cx, oy+0.42*s, s*0.22, sky)
		fillPolyAA(dst, []pixelPoint{
			pt(0.08, 0.54), pt(0.28, 0.42), pt(0.72, 0.42),
			pt(0.92, 0.54), pt(0.72, 0.68), pt(0.28, 0.68),
		}, slate)
		fillCircleAA(dst, ox+0.30*s, oy+0.55*s, s*0.06, amberBright)
		fillCircleAA(dst, cx, oy+0.57*s, s*0.06, cyan)
		fillCircleAA(dst, ox+0.70*s, oy+0.55*s, s*0.06, amberBright)
	case '🏎', '🚗': // Car / racing car
		bodyCol := red
		if r == '🚗' {
			bodyCol = blue
		}
		fillPolyAA(dst, []pixelPoint{
			pt(0.12, 0.68), pt(0.18, 0.44), pt(0.36, 0.30),
			pt(0.68, 0.30), pt(0.82, 0.46), pt(0.90, 0.52), pt(0.90, 0.68),
		}, bodyCol)
		fillPolyAA(dst, []pixelPoint{
			pt(0.36, 0.36), pt(0.64, 0.36), pt(0.72, 0.48), pt(0.28, 0.48),
		}, sky)
		fillCircleAA(dst, ox+0.28*s, oy+0.72*s, s*0.11, slate)
		fillCircleAA(dst, ox+0.72*s, oy+0.72*s, s*0.11, slate)
	case '🚢': // Ship / sea cable
		fillPolyAA(dst, []pixelPoint{
			pt(0.30, 0.24), pt(0.70, 0.24), pt(0.74, 0.50), pt(0.26, 0.50),
		}, slate)
		fillPolyAA(dst, []pixelPoint{
			pt(0.44, 0.12), pt(0.56, 0.12), pt(0.56, 0.26), pt(0.44, 0.26),
		}, red)
		fillPolyAA(dst, []pixelPoint{
			pt(0.12, 0.50), pt(0.88, 0.50), pt(0.76, 0.78), pt(0.24, 0.78),
		}, tide)
		strokeLineAA(dst, ox+0.12*s, oy+0.84*s, ox+0.88*s, oy+0.84*s, math.Max(1.3, s*0.09), cyan, 1.0)
	case '🛰': // Satellite
		fillPolyAA(dst, []pixelPoint{
			pt(0.10, 0.24), pt(0.34, 0.12), pt(0.44, 0.32), pt(0.20, 0.44),
		}, blue)
		fillPolyAA(dst, []pixelPoint{
			pt(0.56, 0.68), pt(0.80, 0.56), pt(0.90, 0.76), pt(0.66, 0.88),
		}, blue)
		fillPolyAA(dst, []pixelPoint{
			pt(0.38, 0.36), pt(0.60, 0.36), pt(0.64, 0.64), pt(0.42, 0.64),
		}, slate)
		strokeLineAA(dst, ox+0.28*s, oy+0.74*s, ox+0.44*s, oy+0.58*s, math.Max(1.2, s*0.08), cyan, 1.0)
	case '🛫', '🛬': // Airplane departure / arrival
		if r == '🛫' {
			fillPolyAA(dst, []pixelPoint{
				pt(0.14, 0.64), pt(0.78, 0.28), pt(0.90, 0.34),
				pt(0.56, 0.56), pt(0.22, 0.74),
			}, sky)
			fillPolyAA(dst, []pixelPoint{
				pt(0.38, 0.44), pt(0.52, 0.20), pt(0.60, 0.24), pt(0.54, 0.42),
			}, blue)
		} else {
			fillPolyAA(dst, []pixelPoint{
				pt(0.14, 0.32), pt(0.84, 0.62), pt(0.76, 0.72),
				pt(0.42, 0.56), pt(0.10, 0.42),
			}, sky)
			fillPolyAA(dst, []pixelPoint{
				pt(0.42, 0.44), pt(0.56, 0.24), pt(0.64, 0.28), pt(0.56, 0.50),
			}, blue)
		}
		strokeLineAA(dst, ox+0.12*s, oy+0.84*s, ox+0.88*s, oy+0.84*s, math.Max(1.2, s*0.08), slate, 1.0)

	// --- Billing / Multiplier / VIP / Bonus / Energy ---
	case '💰': // Money bag
		fillPolyAA(dst, []pixelPoint{
			pt(0.34, 0.14), pt(0.66, 0.14), pt(0.58, 0.30), pt(0.42, 0.30),
		}, amber)
		fillCircleAA(dst, cx, oy+0.60*s, s*0.32, amberBright)
		strokeLineAA(dst, ox+0.36*s, oy+0.30*s, ox+0.64*s, oy+0.30*s, math.Max(1.3, s*0.09), orange, 1.0)
		strokeLineAA(dst, cx, oy+0.44*s, cx, oy+0.76*s, math.Max(1.2, s*0.08), orange, 1.0)
	case '💵': // Banknote
		fillPolyAA(dst, []pixelPoint{
			pt(0.08, 0.26), pt(0.92, 0.26), pt(0.92, 0.74), pt(0.08, 0.74),
		}, green)
		fillPolyAA(dst, []pixelPoint{
			pt(0.16, 0.34), pt(0.84, 0.34), pt(0.84, 0.66), pt(0.16, 0.66),
		}, white)
		fillCircleAA(dst, cx, cy, s*0.14, green)
	case '🎁': // Gift box
		fillPolyAA(dst, []pixelPoint{
			pt(0.16, 0.34), pt(0.84, 0.34), pt(0.84, 0.88), pt(0.16, 0.88),
		}, red)
		fillPolyAA(dst, []pixelPoint{
			pt(0.12, 0.26), pt(0.88, 0.26), pt(0.88, 0.42), pt(0.12, 0.42),
		}, orange)
		fillPolyAA(dst, []pixelPoint{
			pt(0.44, 0.26), pt(0.56, 0.26), pt(0.56, 0.88), pt(0.44, 0.88),
		}, amberBright)
		fillCircleAA(dst, ox+0.38*s, oy+0.20*s, s*0.09, amberBright)
		fillCircleAA(dst, ox+0.62*s, oy+0.20*s, s*0.09, amberBright)
	case '🏆': // Trophy
		fillPolyAA(dst, []pixelPoint{
			pt(0.22, 0.16), pt(0.78, 0.16), pt(0.70, 0.56), pt(0.30, 0.56),
		}, amber)
		fillPolyAA(dst, []pixelPoint{
			pt(0.44, 0.56), pt(0.56, 0.56), pt(0.56, 0.76), pt(0.44, 0.76),
		}, amberBright)
		fillPolyAA(dst, []pixelPoint{
			pt(0.28, 0.76), pt(0.72, 0.76), pt(0.76, 0.88), pt(0.24, 0.88),
		}, orange)
	case '🥇', '🎖': // Medal
		fillPolyAA(dst, []pixelPoint{
			pt(0.26, 0.10), pt(0.44, 0.10), pt(0.54, 0.42), pt(0.38, 0.42),
		}, blue)
		fillPolyAA(dst, []pixelPoint{
			pt(0.74, 0.10), pt(0.56, 0.10), pt(0.46, 0.42), pt(0.62, 0.42),
		}, red)
		fillCircleAA(dst, cx, oy+0.64*s, s*0.26, amber)
		fillCircleAA(dst, cx, oy+0.64*s, s*0.16, amberBright)
	case '🎫': // Ticket
		fillPolyAA(dst, []pixelPoint{
			pt(0.10, 0.28), pt(0.90, 0.28), pt(0.90, 0.72), pt(0.10, 0.72),
		}, amber)
		fillPolyAA(dst, []pixelPoint{
			pt(0.22, 0.38), pt(0.78, 0.38), pt(0.78, 0.62), pt(0.22, 0.62),
		}, orange)
	case '🔋', '🪫': // Battery
		fillPolyAA(dst, []pixelPoint{
			pt(0.10, 0.28), pt(0.82, 0.28), pt(0.82, 0.74), pt(0.10, 0.74),
		}, slate)
		fillPolyAA(dst, []pixelPoint{
			pt(0.82, 0.40), pt(0.92, 0.40), pt(0.92, 0.62), pt(0.82, 0.62),
		}, slate)
		if r == '🔋' {
			fillPolyAA(dst, []pixelPoint{
				pt(0.16, 0.34), pt(0.74, 0.34), pt(0.74, 0.68), pt(0.16, 0.68),
			}, green)
		} else {
			fillPolyAA(dst, []pixelPoint{
				pt(0.16, 0.34), pt(0.34, 0.34), pt(0.34, 0.68), pt(0.16, 0.68),
			}, red)
		}
	case '💯': // 100 full score
		fillPolyAA(dst, []pixelPoint{
			pt(0.10, 0.16), pt(0.90, 0.16), pt(0.90, 0.84), pt(0.10, 0.84),
		}, red)
		strokeLineAA(dst, ox+0.24*s, oy+0.30*s, ox+0.24*s, oy+0.64*s, math.Max(1.3, s*0.09), white, 1.0)
		fillCircleAA(dst, ox+0.47*s, oy+0.47*s, s*0.13, white)
		fillCircleAA(dst, ox+0.47*s, oy+0.47*s, s*0.06, red)
		fillCircleAA(dst, ox+0.73*s, oy+0.47*s, s*0.13, white)
		fillCircleAA(dst, ox+0.73*s, oy+0.47*s, s*0.06, red)
		strokeLineAA(dst, ox+0.22*s, oy+0.74*s, ox+0.78*s, oy+0.74*s, math.Max(1.1, s*0.07), white, 1.0)

	// --- Network / AI / Hardware / Security / Notice ---
	case '🤖': // Robot / AI
		strokeLineAA(dst, cx, oy+0.12*s, cx, oy+0.28*s, math.Max(1.2, s*0.08), slate, 1.0)
		fillCircleAA(dst, cx, oy+0.12*s, s*0.07, cyan)
		fillPolyAA(dst, []pixelPoint{
			pt(0.16, 0.28), pt(0.84, 0.28), pt(0.84, 0.84), pt(0.16, 0.84),
		}, slate)
		fillCircleAA(dst, ox+0.36*s, oy+0.50*s, s*0.09, cyan)
		fillCircleAA(dst, ox+0.64*s, oy+0.50*s, s*0.09, cyan)
		strokeLineAA(dst, ox+0.32*s, oy+0.70*s, ox+0.68*s, oy+0.70*s, math.Max(1.2, s*0.08), white, 1.0)
	case '💻', '🖥': // Laptop / Desktop server
		fillPolyAA(dst, []pixelPoint{
			pt(0.16, 0.18), pt(0.84, 0.18), pt(0.84, 0.68), pt(0.16, 0.68),
		}, slate)
		fillPolyAA(dst, []pixelPoint{
			pt(0.22, 0.24), pt(0.78, 0.24), pt(0.78, 0.62), pt(0.22, 0.62),
		}, sky)
		fillPolyAA(dst, []pixelPoint{
			pt(0.08, 0.72), pt(0.92, 0.72), pt(0.86, 0.84), pt(0.14, 0.84),
		}, slate)
	case '📱': // Mobile phone
		fillPolyAA(dst, []pixelPoint{
			pt(0.26, 0.10), pt(0.74, 0.10), pt(0.74, 0.90), pt(0.26, 0.90),
		}, slate)
		fillPolyAA(dst, []pixelPoint{
			pt(0.32, 0.18), pt(0.68, 0.18), pt(0.68, 0.78), pt(0.32, 0.78),
		}, sky)
		fillCircleAA(dst, cx, oy+0.84*s, s*0.04, white)
	case '🔌': // Electric plug
		strokeLineAA(dst, ox+0.36*s, oy+0.12*s, ox+0.36*s, oy+0.34*s, math.Max(1.4, s*0.10), slate, 1.0)
		strokeLineAA(dst, ox+0.64*s, oy+0.12*s, ox+0.64*s, oy+0.34*s, math.Max(1.4, s*0.10), slate, 1.0)
		fillPolyAA(dst, []pixelPoint{
			pt(0.24, 0.34), pt(0.76, 0.34), pt(0.66, 0.66), pt(0.34, 0.66),
		}, tide)
		strokeLineAA(dst, cx, oy+0.66*s, cx, oy+0.90*s, math.Max(1.5, s*0.11), slate, 1.0)
	case '🔗': // Chain link
		strokeLineAA(dst, ox+0.24*s, oy+0.62*s, ox+0.52*s, oy+0.34*s, math.Max(1.8, s*0.16), slate, 1.0)
		strokeLineAA(dst, ox+0.48*s, oy+0.66*s, ox+0.76*s, oy+0.38*s, math.Max(1.8, s*0.16), blue, 1.0)
		strokeLineAA(dst, ox+0.38*s, oy+0.62*s, ox+0.62*s, oy+0.38*s, math.Max(1.3, s*0.10), cyan, 1.0)
	case '🔑': // Key
		fillCircleAA(dst, ox+0.32*s, oy+0.44*s, s*0.20, amber)
		fillCircleAA(dst, ox+0.32*s, oy+0.44*s, s*0.09, white)
		strokeLineAA(dst, ox+0.48*s, oy+0.48*s, ox+0.88*s, oy+0.72*s, math.Max(1.6, s*0.12), amber, 1.0)
		strokeLineAA(dst, ox+0.74*s, oy+0.64*s, ox+0.68*s, oy+0.78*s, math.Max(1.3, s*0.10), amber, 1.0)
	case '🔓': // Unlocked padlock
		strokeArcTopAA(dst, ox+0.62*s, oy+0.38*s, s*0.20, math.Max(1.4, s*0.11), slate)
		fillPolyAA(dst, []pixelPoint{
			pt(0.20, 0.42), pt(0.80, 0.42), pt(0.80, 0.90), pt(0.20, 0.90),
		}, green)
	case '🧪': // Test tube
		strokeLineAA(dst, ox+0.32*s, oy+0.20*s, ox+0.72*s, oy+0.78*s, math.Max(2.2, s*0.22), slate, 0.65)
		strokeLineAA(dst, ox+0.48*s, oy+0.44*s, ox+0.72*s, oy+0.78*s, math.Max(1.8, s*0.18), green, 1.0)
	case '🔔': // Bell
		fillPolyAA(dst, []pixelPoint{
			pt(0.50, 0.14), pt(0.74, 0.34), pt(0.82, 0.72),
			pt(0.18, 0.72), pt(0.26, 0.34),
		}, amber)
		fillCircleAA(dst, cx, oy+0.80*s, s*0.10, orange)
	case '📢', '📣': // Megaphone
		fillPolyAA(dst, []pixelPoint{
			pt(0.14, 0.44), pt(0.78, 0.18), pt(0.78, 0.78), pt(0.14, 0.58),
		}, red)
		fillPolyAA(dst, []pixelPoint{
			pt(0.26, 0.58), pt(0.40, 0.58), pt(0.44, 0.84), pt(0.30, 0.84),
		}, slate)

	// --- Status / Alerts / Badges / Geometric Indicators ---
	case '🚫', '⛔': // Prohibited / No entry
		fillCircleAA(dst, cx, cy, s*0.42, red)
		if r == '⛔' {
			fillPolyAA(dst, []pixelPoint{
				pt(0.22, 0.42), pt(0.78, 0.42), pt(0.78, 0.58), pt(0.22, 0.58),
			}, white)
		} else {
			fillCircleAA(dst, cx, cy, s*0.28, white)
			strokeLineAA(dst, ox+0.24*s, oy+0.24*s, ox+0.76*s, oy+0.76*s, math.Max(1.5, s*0.12), red, 1.0)
		}
	case '❗': // Exclamation
		strokeLineAA(dst, cx, oy+0.14*s, cx, oy+0.62*s, math.Max(2.0, s*0.16), red, 1.0)
		fillCircleAA(dst, cx, oy+0.82*s, s*0.09, red)
	case '❓': // Question mark
		strokeArcTopAA(dst, cx, oy+0.34*s, s*0.18, math.Max(1.6, s*0.13), red)
		strokeLineAA(dst, ox+0.68*s, oy+0.34*s, cx, oy+0.58*s, math.Max(1.6, s*0.13), red, 1.0)
		fillCircleAA(dst, cx, oy+0.80*s, s*0.09, red)
	case 'ℹ': // Info circle
		fillCircleAA(dst, cx, cy, s*0.42, blue)
		fillCircleAA(dst, cx, oy+0.28*s, s*0.07, white)
		strokeLineAA(dst, cx, oy+0.44*s, cx, oy+0.74*s, math.Max(1.5, s*0.12), white, 1.0)
	case '🆕', '🆓', '🆙', '🆘': // Pill status markers
		badgeCol := blue
		switch r {
		case '🆓':
			badgeCol = green
		case '🆙':
			badgeCol = indigo
		case '🆘':
			badgeCol = red
		}
		fillPolyAA(dst, []pixelPoint{
			pt(0.10, 0.18), pt(0.90, 0.18), pt(0.90, 0.82), pt(0.10, 0.82),
		}, badgeCol)
		strokeLineAA(dst, ox+0.26*s, oy+0.50*s, ox+0.74*s, oy+0.50*s, math.Max(1.6, s*0.14), white, 1.0)
		if r == '🆙' {
			strokeLineAA(dst, cx, oy+0.30*s, cx, oy+0.70*s, math.Max(1.5, s*0.12), white, 1.0)
		}
	case '🟩', '🟥', '🟨', '🟦', '🟧', '🟪': // Colored squares
		sqCol := green
		switch r {
		case '🟥':
			sqCol = red
		case '🟨':
			sqCol = amberBright
		case '🟦':
			sqCol = blue
		case '🟧':
			sqCol = orange
		case '🟪':
			sqCol = purple
		}
		fillPolyAA(dst, []pixelPoint{
			pt(0.14, 0.14), pt(0.86, 0.14), pt(0.86, 0.86), pt(0.14, 0.86),
		}, sqCol)
	case '🔶', '🔷', '🔸', '🔹': // Colored diamonds
		dCol := orange
		if r == '🔷' || r == '🔹' {
			dCol = blue
		}
		rad := 0.42
		if r == '🔸' || r == '🔹' {
			rad = 0.28
		}
		fillPolyAA(dst, []pixelPoint{
			{x: cx, y: cy - rad*s},
			{x: cx + rad*s, y: cy},
			{x: cx, y: cy + rad*s},
			{x: cx - rad*s, y: cy},
		}, dCol)

	// --- Region / Nature / Time / Charts / Reactions / Flags ---
	case '🌈': // Rainbow
		strokeArcTopAA(dst, cx, oy+0.76*s, s*0.40, math.Max(1.4, s*0.11), red)
		strokeArcTopAA(dst, cx, oy+0.76*s, s*0.30, math.Max(1.4, s*0.11), amberBright)
		strokeArcTopAA(dst, cx, oy+0.76*s, s*0.20, math.Max(1.4, s*0.11), sky)
	case '🌙': // Crescent moon
		fillCircleAA(dst, cx, cy, s*0.38, amberBright)
		fillCircleAA(dst, ox+0.64*s, oy+0.42*s, s*0.30, color.RGBA{0x1e, 0x29, 0x3b, 0xff})
	case '🌸': // Sakura blossom
		pink := color.RGBA{0xf4, 0x72, 0xb6, 0xff}
		for i := 0; i < 5; i++ {
			ang := -math.Pi/2 + float64(i)*2*math.Pi/5.0
			fillCircleAA(dst, cx+math.Cos(ang)*s*0.22, cy+math.Sin(ang)*s*0.22, s*0.17, pink)
		}
		fillCircleAA(dst, cx, cy, s*0.11, amberBright)
	case '🍁': // Maple leaf
		fillPolyAA(dst, []pixelPoint{
			pt(0.50, 0.08), pt(0.62, 0.34), pt(0.88, 0.32), pt(0.70, 0.54),
			pt(0.82, 0.72), pt(0.56, 0.68), pt(0.50, 0.90), pt(0.44, 0.68),
			pt(0.18, 0.72), pt(0.30, 0.54), pt(0.12, 0.32), pt(0.38, 0.34),
		}, orange)
	case '🍀': // Four-leaf clover
		for _, off := range [][2]float64{{-0.18, -0.18}, {0.18, -0.18}, {-0.18, 0.16}, {0.18, 0.16}} {
			fillCircleAA(dst, cx+off[0]*s, cy+off[1]*s, s*0.18, green)
		}
		strokeLineAA(dst, cx, oy+0.62*s, ox+0.62*s, oy+0.90*s, math.Max(1.3, s*0.09), green, 1.0)
	case '🌲': // Evergreen tree
		fillPolyAA(dst, []pixelPoint{
			pt(0.50, 0.10), pt(0.84, 0.72), pt(0.16, 0.72),
		}, green)
		fillPolyAA(dst, []pixelPoint{
			pt(0.42, 0.72), pt(0.58, 0.72), pt(0.58, 0.90), pt(0.42, 0.90),
		}, orange)
	case '🏝': // Island
		fillPolyAA(dst, []pixelPoint{
			pt(0.12, 0.78), pt(0.32, 0.64), pt(0.68, 0.64), pt(0.88, 0.78),
		}, amberBright)
		strokeLineAA(dst, ox+0.48*s, oy+0.66*s, ox+0.42*s, oy+0.34*s, math.Max(1.4, s*0.10), orange, 1.0)
		fillCircleAA(dst, ox+0.34*s, oy+0.30*s, s*0.15, green)
		fillCircleAA(dst, ox+0.54*s, oy+0.28*s, s*0.15, green)
		strokeLineAA(dst, ox+0.10*s, oy+0.84*s, ox+0.90*s, oy+0.84*s, math.Max(1.4, s*0.09), cyan, 1.0)
	case '🗼': // Tokyo tower
		fillPolyAA(dst, []pixelPoint{
			pt(0.50, 0.08), pt(0.76, 0.88), pt(0.24, 0.88),
		}, red)
		fillPolyAA(dst, []pixelPoint{
			pt(0.34, 0.56), pt(0.66, 0.56), pt(0.68, 0.66), pt(0.32, 0.66),
		}, white)
	case '🗽': // Statue of Liberty
		fillPolyAA(dst, []pixelPoint{
			pt(0.30, 0.88), pt(0.38, 0.36), pt(0.62, 0.36), pt(0.70, 0.88),
		}, cyan)
		fillCircleAA(dst, cx, oy+0.30*s, s*0.14, green)
		fillCircleAA(dst, ox+0.68*s, oy+0.16*s, s*0.09, amberBright)
	case '🌉': // Bridge
		strokeLineAA(dst, ox+0.10*s, oy+0.66*s, ox+0.90*s, oy+0.66*s, math.Max(1.5, s*0.11), orange, 1.0)
		strokeLineAA(dst, ox+0.28*s, oy+0.24*s, ox+0.28*s, oy+0.84*s, math.Max(1.5, s*0.11), red, 1.0)
		strokeLineAA(dst, ox+0.72*s, oy+0.24*s, ox+0.72*s, oy+0.84*s, math.Max(1.5, s*0.11), red, 1.0)
		strokeLineAA(dst, ox+0.28*s, oy+0.28*s, cx, oy+0.56*s, math.Max(1.1, s*0.07), amber, 1.0)
		strokeLineAA(dst, cx, oy+0.56*s, ox+0.72*s, oy+0.28*s, math.Max(1.1, s*0.07), amber, 1.0)
	case '⏰': // Alarm clock
		fillCircleAA(dst, cx, oy+0.54*s, s*0.36, red)
		fillCircleAA(dst, cx, oy+0.54*s, s*0.26, white)
		strokeLineAA(dst, cx, oy+0.54*s, cx, oy+0.36*s, math.Max(1.2, s*0.08), slate, 1.0)
		strokeLineAA(dst, cx, oy+0.54*s, ox+0.64*s, oy+0.54*s, math.Max(1.2, s*0.08), slate, 1.0)
	case '⏳': // Hourglass
		fillPolyAA(dst, []pixelPoint{
			pt(0.24, 0.14), pt(0.76, 0.14), pt(0.50, 0.50),
		}, amberBright)
		fillPolyAA(dst, []pixelPoint{
			pt(0.50, 0.50), pt(0.76, 0.86), pt(0.24, 0.86),
		}, amber)
		strokeLineAA(dst, ox+0.20*s, oy+0.14*s, ox+0.80*s, oy+0.14*s, math.Max(1.4, s*0.09), slate, 1.0)
		strokeLineAA(dst, ox+0.20*s, oy+0.86*s, ox+0.80*s, oy+0.86*s, math.Max(1.4, s*0.09), slate, 1.0)
	case '📅': // Calendar
		fillPolyAA(dst, []pixelPoint{
			pt(0.14, 0.18), pt(0.86, 0.18), pt(0.86, 0.86), pt(0.14, 0.86),
		}, white)
		fillPolyAA(dst, []pixelPoint{
			pt(0.14, 0.18), pt(0.86, 0.18), pt(0.86, 0.38), pt(0.14, 0.38),
		}, red)
		strokeLineAA(dst, ox+0.14*s, oy+0.86*s, ox+0.86*s, oy+0.86*s, math.Max(1.2, s*0.08), slate, 1.0)
	case '📊': // Bar chart
		fillPolyAA(dst, []pixelPoint{pt(0.16, 0.54), pt(0.34, 0.54), pt(0.34, 0.86), pt(0.16, 0.86)}, blue)
		fillPolyAA(dst, []pixelPoint{pt(0.41, 0.24), pt(0.59, 0.24), pt(0.59, 0.86), pt(0.41, 0.86)}, green)
		fillPolyAA(dst, []pixelPoint{pt(0.66, 0.40), pt(0.84, 0.40), pt(0.84, 0.86), pt(0.66, 0.86)}, orange)
	case '📈', '📉': // Chart increasing / decreasing
		fillPolyAA(dst, []pixelPoint{
			pt(0.12, 0.16), pt(0.88, 0.16), pt(0.88, 0.84), pt(0.12, 0.84),
		}, white)
		if r == '📈' {
			strokeLineAA(dst, ox+0.20*s, oy+0.72*s, ox+0.46*s, oy+0.50*s, math.Max(1.5, s*0.10), green, 1.0)
			strokeLineAA(dst, ox+0.46*s, oy+0.50*s, ox+0.60*s, oy+0.60*s, math.Max(1.5, s*0.10), green, 1.0)
			strokeLineAA(dst, ox+0.60*s, oy+0.60*s, ox+0.82*s, oy+0.26*s, math.Max(1.5, s*0.10), green, 1.0)
		} else {
			strokeLineAA(dst, ox+0.20*s, oy+0.28*s, ox+0.46*s, oy+0.50*s, math.Max(1.5, s*0.10), red, 1.0)
			strokeLineAA(dst, ox+0.46*s, oy+0.50*s, ox+0.60*s, oy+0.40*s, math.Max(1.5, s*0.10), red, 1.0)
			strokeLineAA(dst, ox+0.60*s, oy+0.40*s, ox+0.82*s, oy+0.74*s, math.Max(1.5, s*0.10), red, 1.0)
		}
	case '💛', '🧡', '🖤', '🤍':
		hcol := amberBright
		switch r {
		case '🧡':
			hcol = orange
		case '🖤':
			hcol = fg
		case '🤍':
			hcol = slate
		}
		fillCircleAA(dst, ox+0.34*s, oy+0.36*s, s*0.22, hcol)
		fillCircleAA(dst, ox+0.66*s, oy+0.36*s, s*0.22, hcol)
		fillPolyAA(dst, []pixelPoint{
			pt(0.14, 0.44), pt(0.86, 0.44), pt(0.50, 0.88),
		}, hcol)
	case '👍': // Thumbs up
		fillPolyAA(dst, []pixelPoint{
			pt(0.16, 0.44), pt(0.34, 0.44), pt(0.34, 0.84), pt(0.16, 0.84),
		}, blue)
		fillPolyAA(dst, []pixelPoint{
			pt(0.36, 0.44), pt(0.50, 0.18), pt(0.62, 0.22), pt(0.56, 0.42),
			pt(0.84, 0.42), pt(0.80, 0.84), pt(0.36, 0.84),
		}, amberBright)
	case '🎉': // Party popper
		fillPolyAA(dst, []pixelPoint{
			pt(0.14, 0.86), pt(0.38, 0.34), pt(0.66, 0.62),
		}, amber)
		fillCircleAA(dst, ox+0.66*s, oy+0.24*s, s*0.09, red)
		fillCircleAA(dst, ox+0.82*s, oy+0.40*s, s*0.08, cyan)
		fillCircleAA(dst, ox+0.50*s, oy+0.20*s, s*0.07, purple)
	case '🏴', '🚩': // Black / Red flag
		fCol := red
		if r == '🏴' {
			fCol = slate
		}
		strokeLineAA(dst, ox+0.22*s, oy+0.14*s, ox+0.22*s, oy+0.90*s, math.Max(1.4, s*0.10), slate, 1.0)
		fillPolyAA(dst, []pixelPoint{
			pt(0.24, 0.16), pt(0.86, 0.32), pt(0.24, 0.56),
		}, fCol)
	default:
		return false
	}
	return true
}

var romanUpper = [...]string{"I", "II", "III", "IV", "V", "VI", "VII", "VIII", "IX", "X", "XI", "XII"}
var romanLower = [...]string{"i", "ii", "iii", "iv", "v", "vi", "vii", "viii", "ix", "x", "xi", "xii"}

// fallbackGlyphText maps unmapped Unicode symbols (circled/enclosed numbers and
// letters, Roman numerals, mathematical styled ASCII, superscripts/subscripts,
// arrows, geometric ornaments, fullwidth ASCII/punctuation) to crisp readable
// text so proxy node names degrade gracefully instead of drawing missing-glyph
// diamonds.
func fallbackGlyphText(r rune) (string, bool) {
	switch {
	// Circled & enclosed numbers
	case r == 0x24EA || r == 0x24FF: // ⓪, ⓿
		return "0", true
	case r >= 0x2460 && r <= 0x2473: // ①..⑳
		return smallIntString(int(r-0x2460) + 1), true
	case r >= 0x3251 && r <= 0x325F: // ㉑..㉟
		return smallIntString(int(r-0x3251) + 21), true
	case r >= 0x32B1 && r <= 0x32BF: // ㊱..㊿
		return smallIntString(int(r-0x32B1) + 36), true
	case r >= 0x2776 && r <= 0x277F: // ❶..❿
		return smallIntString(int(r-0x2776) + 1), true
	case r >= 0x24EB && r <= 0x24F4: // ⓫..⓴
		return smallIntString(int(r-0x24EB) + 11), true
	case r >= 0x2780 && r <= 0x2789: // ➀..➉
		return smallIntString(int(r-0x2780) + 1), true
	case r >= 0x278A && r <= 0x2793: // ➊..➓
		return smallIntString(int(r-0x278A) + 1), true
	case r >= 0x24F5 && r <= 0x24FE: // ⓵..⓾
		return smallIntString(int(r-0x24F5) + 1), true
	case r >= 0x2474 && r <= 0x2487: // ⑴..⒇
		return "(" + smallIntString(int(r-0x2474)+1) + ")", true
	case r >= 0x2488 && r <= 0x249B: // ⒈..⒛
		return smallIntString(int(r-0x2488)+1) + ".", true

	// Enclosed Latin letters
	case r >= 0x24B6 && r <= 0x24CF: // Ⓐ..Ⓩ
		return string(rune('A' + (r - 0x24B6))), true
	case r >= 0x24D0 && r <= 0x24E9: // ⓐ..ⓩ
		return string(rune('a' + (r - 0x24D0))), true
	case r >= 0x249C && r <= 0x24B5: // ⒜..⒵
		return "(" + string(rune('a'+(r-0x249C))) + ")", true
	case r >= 0x1F130 && r <= 0x1F149: // 🄰..🅉
		return string(rune('A' + (r - 0x1F130))), true
	case r >= 0x1F150 && r <= 0x1F169: // 🅐..🅩
		return string(rune('A' + (r - 0x1F150))), true
	case r >= 0x1F170 && r <= 0x1F189: // 🅰..🆉
		return string(rune('A' + (r - 0x1F170))), true

	// Roman numerals
	case r >= 0x2160 && r <= 0x216B: // Ⅰ..Ⅻ
		return romanUpper[r-0x2160], true
	case r >= 0x2170 && r <= 0x217B: // ⅰ..ⅻ
		return romanLower[r-0x2170], true

	// Mathematical styled Latin letters (Bold, Italic, Sans, Mono, etc.)
	case r >= 0x1D400 && r <= 0x1D6A3:
		off := int(r-0x1D400) % 52
		if off < 26 {
			return string(rune('A' + off)), true
		}
		return string(rune('a' + off - 26)), true
	// Mathematical styled digits
	case r >= 0x1D7CE && r <= 0x1D7FF:
		return string(rune('0' + int(r-0x1D7CE)%10)), true

	// Superscript & subscript digits
	case r == 0x2070:
		return "0", true
	case r == 0x00B9:
		return "1", true
	case r == 0x00B2:
		return "2", true
	case r == 0x00B3:
		return "3", true
	case r >= 0x2074 && r <= 0x2079:
		return string(rune('4' + (r - 0x2074))), true
	case r >= 0x2080 && r <= 0x2089:
		return string(rune('0' + (r - 0x2080))), true

	// Fullwidth ASCII (！..～)
	case r >= 0xFF01 && r <= 0xFF5E:
		return string(rune(r - 0xFF00 + 0x20)), true
	}

	switch r {
	// Roman numeral higher letters
	case 'Ⅼ':
		return "L", true
	case 'Ⅽ':
		return "C", true
	case 'Ⅾ':
		return "D", true
	case 'Ⅿ':
		return "M", true
	case 'ⅼ':
		return "l", true
	case 'ⅽ':
		return "c", true
	case 'ⅾ':
		return "d", true
	case 'ⅿ':
		return "m", true

	// BMP math-alphanumeric holes (letterlike symbols)
	case 'ℎ':
		return "h", true
	case 'ℂ':
		return "C", true
	case 'ℍ':
		return "H", true
	case 'ℕ':
		return "N", true
	case 'ℙ':
		return "P", true
	case 'ℚ':
		return "Q", true
	case 'ℝ':
		return "R", true
	case 'ℤ':
		return "Z", true
	case 'ℬ':
		return "B", true
	case 'ℰ':
		return "E", true
	case 'ℱ':
		return "F", true
	case 'ℋ':
		return "H", true
	case 'ℐ':
		return "I", true
	case 'ℒ':
		return "L", true
	case 'ℳ':
		return "M", true
	case 'ℛ':
		return "R", true

	// Superscript / subscript signs
	case '⁺', '₊':
		return "+", true
	case '⁻', '₋':
		return "-", true
	case '⁼', '₌':
		return "=", true
	case '⁽', '₍':
		return "(", true
	case '⁾', '₎':
		return ")", true

	// Arrows
	case '→', '⇒', '➡', '➔', '➜', '➝', '➞', '➟', '➠', '➢', '➣', '➤', '➥', '➦', '➧', '➨', '⟶', '⟹', '↗', '↘':
		return "->", true
	case '←', '⇐', '⬅', '⟵', '⟸', '↖', '↙':
		return "<-", true
	case '↔', '⇔', '⇄', '⇆', '⇌':
		return "<->", true
	case '↑', '⇑', '⬆', '▲', '△', '▴', '▵':
		return "^", true
	case '↓', '⇓', '⬇', '▼', '▽', '▾', '▿':
		return "v", true
	case '↕', '⇕':
		return "^v", true
	case '▶', '▷', '▸', '▹', '►', '▻':
		return ">", true
	case '◀', '◁', '◂', '◃', '◄', '◅':
		return "<", true

	// Geometric & decorative symbols
	case '●', '○', '◎', '◉', '•', '◦', '‣', '⁃', '∙', '▪', '▫', '■', '□', '◆', '◇', '◈', '❖':
		return "·", true
	case '★', '☆', '✦', '✧', '✩', '✪', '✫', '✬', '✭', '✮', '✯', '✰', '✱', '✲', '✳', '✴', '✵', '✶', '✷', '✸', '✹', '✺', '✻', '✼', '✽', '✾', '✿', '❀':
		return "*", true
	case '✓', '☑':
		return "v", true
	case '✕', '✖', '✗', '✘':
		return "x", true
	case '│', '┃', '║':
		return "|", true
	case '─', '━', '═', '—', '–', '―':
		return "-", true

	// CJK / fullwidth punctuation & space
	case '\u3000':
		return " ", true
	case '【', '〔', '「', '『':
		return "[", true
	case '】', '〕', '」', '』':
		return "]", true
	case '《':
		return "<<", true
	case '》':
		return ">>", true
	case '〈':
		return "<", true
	case '〉':
		return ">", true
	case '、':
		return ",", true
	case '。':
		return ".", true
	case '…':
		return "...", true
	case '￥':
		return "Y", true

	// Common typographic / math symbols
	case '™':
		return "TM", true
	case '®':
		return "(R)", true
	case '©':
		return "(C)", true
	case '№':
		return "No.", true
	case '×':
		return "x", true
	case '÷':
		return "/", true
	case '±':
		return "+/-", true
	case '≈':
		return "~", true
	case '≠':
		return "!=", true
	case '≤':
		return "<=", true
	case '≥':
		return ">=", true
	case '∞':
		return "inf", true
	case '‰':
		return "%o", true
	case '°':
		return "deg", true
	}
	return "", false
}

func smallIntString(n int) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	return string([]byte{byte('0' + n/10), byte('0' + n%10)})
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
