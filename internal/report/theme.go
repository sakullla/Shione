package report

import (
	"image/color"
	"strings"

	"github.com/tideecho/tideecho/internal/model"
)

type pillColors struct {
	bg, border, fg, dot color.RGBA
}

type badgeColors struct {
	bg, border, fg color.RGBA
}

// reportPalette holds all theme-specific surface, border, typography, gradient,
// elevation, accent, and semantic badge colors so rendering has zero mutable
// package globals.
type reportPalette struct {
	dark bool

	paper         color.RGBA // Outer canvas background (also used for banded PNG clear)
	surface       color.RGBA // Elevated card & top header background
	surfaceSubtle color.RGBA // Table header / subtle chip fill
	rowStripe     color.RGBA // Alternating table row fill
	plotBg        color.RGBA // Speed chart plot interior
	entryAlt0     color.RGBA // Topology entry group alternating tint A
	entryAlt1     color.RGBA // Topology entry group alternating tint B

	rule         color.RGBA // Subtle horizontal/vertical row divider
	border       color.RGBA // Card / tag / panel border
	borderStrong color.RGBA // Chart baseline / emphasized divider

	ink          color.RGBA // Primary typography
	inkSecondary color.RGBA // Secondary typography
	muted        color.RGBA // Muted column labels & metadata
	subtle       color.RGBA // Footer / watermark / weak indices

	accent          color.RGBA // Brand primary accent (gradient start)
	accent2         color.RGBA // Brand secondary accent (gradient mid)
	accent3         color.RGBA // Brand tertiary accent (gradient end)
	headerGradStart color.RGBA // Subtle header ambient wash left
	headerGradEnd   color.RGBA // Subtle header ambient wash right
	cardShadow      color.RGBA // Soft diffused card shadow (light/paper themes)
	cardHighlight   color.RGBA // Crisp 1px top inner highlight (dark/ocean themes)
	gaugeTrack      color.RGBA // Ring gauge / progress capsule track fill

	speedDown    color.RGBA // Download bandwidth primary
	speedDownEnd color.RGBA // Download bandwidth gradient end
	speedUp      color.RGBA // Upload bandwidth primary
	speedUpEnd   color.RGBA // Upload bandwidth gradient end

	flowPalette []color.RGBA // Distinct per-entry colors for topology Bezier flows

	success    color.RGBA // Success / full unlock / low latency / 0% loss
	partial    color.RGBA // Partial unlock (Originals) / moderate latency / partial loss
	restricted color.RGBA // Region restricted / high latency
	rateLimit  color.RGBA // Rate-limited / challenge / unknown risk control
	failure    color.RGBA // Failure / timeout / severe loss

	badgeSuccess     badgeColors
	badgePartial     badgeColors
	badgeRestricted  badgeColors
	badgeRateLimited badgeColors
	badgeTimeout     badgeColors
	badgeFailure     badgeColors
	badgeInfo        badgeColors
	badgeIndigo      badgeColors
	badgeEntry       badgeColors
	badgeNeutral     badgeColors

	calloutErrorBg     color.RGBA
	calloutErrorBorder color.RGBA
	calloutErrorInk    color.RGBA
	calloutErrorTitle  color.RGBA

	flagBorder color.RGBA
}

func paletteFor(theme string) reportPalette {
	switch model.NormalizeReportTheme(theme) {
	case model.ReportThemeDark:
		return darkPalette()
	case model.ReportThemeOcean:
		return oceanPalette()
	case model.ReportThemePaper:
		return paperPalette()
	default:
		return lightPalette()
	}
}

// lightPalette implements the default "晨雾白 · Tide Mist" theme aligned with
// the Shione precision tidal design system.
func lightPalette() reportPalette {
	return reportPalette{
		dark: false,

		paper:         color.RGBA{0xf4, 0xf7, 0xfa, 0xff}, // #F4F7FA (Tide Mist canvas)
		surface:       color.RGBA{0xff, 0xff, 0xff, 0xff}, // #FFFFFF
		surfaceSubtle: color.RGBA{0xf0, 0xf5, 0xf9, 0xff}, // #F0F5F9
		rowStripe:     color.RGBA{0xf8, 0xfb, 0xfd, 0xff}, // #F8FBFD
		plotBg:        color.RGBA{0xf6, 0xfa, 0xfd, 0xff}, // #F6FAFD
		entryAlt0:     color.RGBA{0xed, 0xf7, 0xfa, 0xff}, // #EDF7FA (Soft tidal cyan tint)
		entryAlt1:     color.RGBA{0xf1, 0xf5, 0xf9, 0xff}, // #F1F5F9

		rule:         color.RGBA{0xe9, 0xf0, 0xf6, 0xff}, // #E9F0F6
		border:       color.RGBA{0xdc, 0xe5, 0xee, 0xff}, // #DCE5EE
		borderStrong: color.RGBA{0xc2, 0xd1, 0xdf, 0xff}, // #C2D1DF

		ink:          color.RGBA{0x0c, 0x13, 0x22, 0xff}, // #0C1322
		inkSecondary: color.RGBA{0x33, 0x41, 0x55, 0xff}, // #334155
		muted:        color.RGBA{0x5f, 0x70, 0x84, 0xff}, // #5F7084
		subtle:       color.RGBA{0x8c, 0x9c, 0xaf, 0xff}, // #8C9CAF

		accent:          color.RGBA{0x0a, 0x7b, 0x9a, 0xff}, // #0A7B9A (Shione Tide Teal-Blue)
		accent2:         color.RGBA{0x02, 0x84, 0xc7, 0xff}, // #0284C7 (Ocean Sky)
		accent3:         color.RGBA{0x0d, 0x94, 0x88, 0xff}, // #0D9488 (Seafoam Teal)
		headerGradStart: color.RGBA{0xff, 0xff, 0xff, 0xff}, // #FFFFFF
		headerGradEnd:   color.RGBA{0xf1, 0xf8, 0xfc, 0xff}, // #F1F8FC
		cardShadow:      color.RGBA{0x0c, 0x1e, 0x36, 0xff},
		cardHighlight:   color.RGBA{0xff, 0xff, 0xff, 0xb8},
		gaugeTrack:      color.RGBA{0xe2, 0xec, 0xf3, 0xff}, // #E2ECF3

		speedDown:    color.RGBA{0x02, 0x84, 0xc7, 0xff}, // #0284C7 (Sky)
		speedDownEnd: color.RGBA{0x06, 0xb6, 0xd4, 0xff}, // #06B6D4 (Cyan)
		speedUp:      color.RGBA{0x4f, 0x46, 0xe5, 0xff}, // #4F46E5 (Indigo)
		speedUpEnd:   color.RGBA{0x7c, 0x3a, 0xed, 0xff}, // #7C3AED (Violet)

		flowPalette: []color.RGBA{
			{0x0a, 0x7b, 0x9a, 0xff}, // Tide Teal-Blue
			{0x4f, 0x46, 0xe5, 0xff}, // Royal Indigo
			{0xd9, 0x77, 0x06, 0xff}, // Warm Amber
			{0x05, 0x96, 0x69, 0xff}, // Emerald
			{0x02, 0x84, 0xc7, 0xff}, // Ocean Sky
			{0x93, 0x33, 0xea, 0xff}, // Orchid
			{0xea, 0x58, 0x0c, 0xff}, // Tangerine
			{0xe1, 0x1d, 0x48, 0xff}, // Rose
		},

		success:    color.RGBA{0x05, 0x96, 0x69, 0xff}, // #059669 (Emerald)
		partial:    color.RGBA{0xd9, 0x77, 0x06, 0xff}, // #D97706 (Amber)
		restricted: color.RGBA{0xea, 0x58, 0x0c, 0xff}, // #EA580C (Orange)
		rateLimit:  color.RGBA{0x47, 0x55, 0x69, 0xff}, // #475569 (Slate)
		failure:    color.RGBA{0xe1, 0x1d, 0x48, 0xff}, // #E11D48 (Rose)

		badgeSuccess: badgeColors{
			bg:     color.RGBA{0xec, 0xfd, 0xf5, 0xff}, // #ECFDF5
			border: color.RGBA{0xa7, 0xf3, 0xd0, 0xff}, // #A7F3D0
			fg:     color.RGBA{0x04, 0x78, 0x57, 0xff}, // #047857
		},
		badgePartial: badgeColors{
			bg:     color.RGBA{0xff, 0xfa, 0xeb, 0xff}, // #FFFAEB
			border: color.RGBA{0xfd, 0xe6, 0x8a, 0xff}, // #FDE68A
			fg:     color.RGBA{0xb4, 0x53, 0x09, 0xff}, // #B45309
		},
		badgeRestricted: badgeColors{
			bg:     color.RGBA{0xff, 0xf6, 0xed, 0xff}, // #FFF6ED
			border: color.RGBA{0xfe, 0xd7, 0xaa, 0xff}, // #FED7AA
			fg:     color.RGBA{0xc2, 0x41, 0x0c, 0xff}, // #C2410C
		},
		badgeRateLimited: badgeColors{
			bg:     color.RGBA{0xf1, 0xf5, 0xf9, 0xff}, // #F1F5F9
			border: color.RGBA{0xcb, 0xd5, 0xe1, 0xff}, // #CBD5E1
			fg:     color.RGBA{0x33, 0x41, 0x55, 0xff}, // #334155
		},
		badgeTimeout: badgeColors{
			bg:     color.RGBA{0xff, 0xf1, 0xf2, 0xff}, // #FFF1F2
			border: color.RGBA{0xfe, 0xcd, 0xd3, 0xff}, // #FECDD3
			fg:     color.RGBA{0xbe, 0x12, 0x3c, 0xff}, // #BE123C
		},
		badgeFailure: badgeColors{
			bg:     color.RGBA{0xff, 0xee, 0xf0, 0xff}, // #FFEEF0
			border: color.RGBA{0xfd, 0xa4, 0xaf, 0xff}, // #FDA4AF
			fg:     color.RGBA{0xbe, 0x12, 0x3c, 0xff}, // #BE123C
		},
		badgeInfo: badgeColors{
			bg:     color.RGBA{0xec, 0xf8, 0xff, 0xff}, // #ECF8FF
			border: color.RGBA{0xba, 0xe6, 0xfd, 0xff}, // #BAE6FD
			fg:     color.RGBA{0x03, 0x69, 0xa1, 0xff}, // #0369A1
		},
		badgeIndigo: badgeColors{
			bg:     color.RGBA{0xee, 0xf2, 0xff, 0xff}, // #EEF2FF
			border: color.RGBA{0xc7, 0xd2, 0xfe, 0xff}, // #C7D2FE
			fg:     color.RGBA{0x43, 0x38, 0xca, 0xff}, // #4338CA
		},
		badgeEntry: badgeColors{
			bg:     color.RGBA{0xe6, 0xf6, 0xfa, 0xff}, // #E6F6FA (Tidal cyan soft)
			border: color.RGBA{0xa5, 0xe1, 0xef, 0xff}, // #A5E1EF
			fg:     color.RGBA{0x0a, 0x6c, 0x87, 0xff}, // #0A6C87
		},
		badgeNeutral: badgeColors{
			bg:     color.RGBA{0xf1, 0xf5, 0xf9, 0xff}, // #F1F5F9
			border: color.RGBA{0xe2, 0xe8, 0xf0, 0xff}, // #E2E8F0
			fg:     color.RGBA{0x64, 0x74, 0x8b, 0xff}, // #64748B
		},

		calloutErrorBg:     color.RGBA{0xff, 0xf1, 0xf2, 0xff},
		calloutErrorBorder: color.RGBA{0xfe, 0xcd, 0xd3, 0xff},
		calloutErrorInk:    color.RGBA{0x9f, 0x12, 0x39, 0xff},
		calloutErrorTitle:  color.RGBA{0xbe, 0x12, 0x3c, 0xff},

		flagBorder: color.RGBA{0x0c, 0x13, 0x22, 62}, // rgba(12, 19, 34, 0.24)
	}
}

// darkPalette implements the "暗夜深蓝 · Abyss" theme aligned with Web dark tokens.
func darkPalette() reportPalette {
	return reportPalette{
		dark: true,

		paper:         color.RGBA{0x07, 0x0c, 0x16, 0xff}, // #070C16 (Abyss canvas)
		surface:       color.RGBA{0x0e, 0x16, 0x24, 0xff}, // #0E1624 (Elevated card)
		surfaceSubtle: color.RGBA{0x14, 0x1f, 0x32, 0xff}, // #141F32
		rowStripe:     color.RGBA{0x11, 0x1b, 0x2c, 0xff}, // #111B2C
		plotBg:        color.RGBA{0x0a, 0x11, 0x1d, 0xff}, // #0A111D
		entryAlt0:     color.RGBA{0x11, 0x22, 0x38, 0xff}, // #112238
		entryAlt1:     color.RGBA{0x16, 0x23, 0x36, 0xff}, // #162336

		rule:         color.RGBA{0x1b, 0x28, 0x3f, 0xff}, // #1B283F
		border:       color.RGBA{0x22, 0x32, 0x4c, 0xff}, // #22324C
		borderStrong: color.RGBA{0x32, 0x47, 0x69, 0xff}, // #324769

		ink:          color.RGBA{0xf1, 0xf5, 0xf9, 0xff}, // #F1F5F9
		inkSecondary: color.RGBA{0xcb, 0xd5, 0xe1, 0xff}, // #CBD5E1
		muted:        color.RGBA{0x90, 0xa4, 0xbd, 0xff}, // #90A4BD
		subtle:       color.RGBA{0x61, 0x74, 0x8d, 0xff}, // #61748D

		accent:          color.RGBA{0x38, 0xbd, 0xf8, 0xff}, // #38BDF8 (Bright Tidal Sky)
		accent2:         color.RGBA{0x2d, 0xd4, 0xbf, 0xff}, // #2DD4BF (Bioluminescent Teal)
		accent3:         color.RGBA{0x81, 0x8c, 0xf8, 0xff}, // #818CF8 (Soft Indigo)
		headerGradStart: color.RGBA{0x0e, 0x16, 0x24, 0xff}, // #0E1624
		headerGradEnd:   color.RGBA{0x12, 0x22, 0x37, 0xff}, // #122237
		cardShadow:      color.RGBA{0x02, 0x05, 0x0c, 0xff},
		cardHighlight:   color.RGBA{0x93, 0xc5, 0xfd, 0x26}, // Subtle crisp top inner highlight
		gaugeTrack:      color.RGBA{0x1c, 0x2b, 0x43, 0xff}, // #1C2B43

		speedDown:    color.RGBA{0x38, 0xbd, 0xf8, 0xff}, // #38BDF8
		speedDownEnd: color.RGBA{0x22, 0xd3, 0xee, 0xff}, // #22D3EE
		speedUp:      color.RGBA{0x81, 0x8c, 0xf8, 0xff}, // #818CF8
		speedUpEnd:   color.RGBA{0xa7, 0x8b, 0xfa, 0xff}, // #A78BFA

		flowPalette: []color.RGBA{
			{0x38, 0xbd, 0xf8, 0xff}, // Sky
			{0x2d, 0xd4, 0xbf, 0xff}, // Teal
			{0x81, 0x8c, 0xf8, 0xff}, // Indigo
			{0x34, 0xd3, 0x99, 0xff}, // Emerald
			{0xfb, 0xbf, 0x24, 0xff}, // Amber
			{0xc0, 0x84, 0xfc, 0xff}, // Purple
			{0xfb, 0x92, 0x3c, 0xff}, // Orange
			{0xfb, 0x71, 0x85, 0xff}, // Rose
		},

		success:    color.RGBA{0x34, 0xd3, 0x99, 0xff}, // #34D399
		partial:    color.RGBA{0xfb, 0xbf, 0x24, 0xff}, // #FBBF24
		restricted: color.RGBA{0xfb, 0x92, 0x3c, 0xff}, // #FB923C
		rateLimit:  color.RGBA{0x93, 0xc5, 0xfd, 0xff}, // #93C5FD
		failure:    color.RGBA{0xfb, 0x71, 0x85, 0xff}, // #FB7185

		badgeSuccess: badgeColors{
			bg:     color.RGBA{0x07, 0x32, 0x27, 0xff},
			border: color.RGBA{0x10, 0x5c, 0x45, 0xff},
			fg:     color.RGBA{0x6e, 0xe7, 0xb7, 0xff},
		},
		badgePartial: badgeColors{
			bg:     color.RGBA{0x38, 0x25, 0x07, 0xff},
			border: color.RGBA{0x6b, 0x45, 0x0a, 0xff},
			fg:     color.RGBA{0xfc, 0xd3, 0x4d, 0xff},
		},
		badgeRestricted: badgeColors{
			bg:     color.RGBA{0x3b, 0x1c, 0x0b, 0xff},
			border: color.RGBA{0x73, 0x35, 0x14, 0xff},
			fg:     color.RGBA{0xfd, 0xba, 0x74, 0xff},
		},
		badgeRateLimited: badgeColors{
			bg:     color.RGBA{0x16, 0x26, 0x3c, 0xff},
			border: color.RGBA{0x2e, 0x47, 0x67, 0xff},
			fg:     color.RGBA{0x93, 0xc5, 0xfd, 0xff},
		},
		badgeTimeout: badgeColors{
			bg:     color.RGBA{0x39, 0x14, 0x22, 0xff},
			border: color.RGBA{0x6e, 0x24, 0x3c, 0xff},
			fg:     color.RGBA{0xfd, 0xa4, 0xaf, 0xff},
		},
		badgeFailure: badgeColors{
			bg:     color.RGBA{0x3b, 0x12, 0x1e, 0xff},
			border: color.RGBA{0x6e, 0x21, 0x36, 0xff},
			fg:     color.RGBA{0xfd, 0xa4, 0xaf, 0xff},
		},
		badgeInfo: badgeColors{
			bg:     color.RGBA{0x0c, 0x2b, 0x40, 0xff},
			border: color.RGBA{0x03, 0x69, 0xa1, 0xff},
			fg:     color.RGBA{0x7d, 0xd3, 0xfc, 0xff},
		},
		badgeIndigo: badgeColors{
			bg:     color.RGBA{0x1c, 0x1c, 0x48, 0xff},
			border: color.RGBA{0x43, 0x38, 0xca, 0xff},
			fg:     color.RGBA{0xc7, 0xd2, 0xfe, 0xff},
		},
		badgeEntry: badgeColors{
			bg:     color.RGBA{0x0c, 0x2e, 0x42, 0xff},
			border: color.RGBA{0x16, 0x5b, 0x7a, 0xff},
			fg:     color.RGBA{0x7d, 0xd3, 0xfc, 0xff},
		},
		badgeNeutral: badgeColors{
			bg:     color.RGBA{0x16, 0x20, 0x33, 0xff},
			border: color.RGBA{0x2b, 0x3b, 0x55, 0xff},
			fg:     color.RGBA{0x94, 0xa3, 0xb8, 0xff},
		},

		calloutErrorBg:     color.RGBA{0x2b, 0x11, 0x1b, 0xff},
		calloutErrorBorder: color.RGBA{0x6e, 0x21, 0x36, 0xff},
		calloutErrorInk:    color.RGBA{0xfd, 0xa4, 0xaf, 0xff},
		calloutErrorTitle:  color.RGBA{0xfb, 0x71, 0x85, 0xff},

		flagBorder: color.RGBA{0xff, 0xff, 0xff, 58}, // rgba(255, 255, 255, 0.23)
	}
}

// oceanPalette implements the "潮汐青 · Shione Ocean" deep oceanic teal-glass theme.
func oceanPalette() reportPalette {
	return reportPalette{
		dark: true,

		paper:         color.RGBA{0x04, 0x13, 0x1b, 0xff}, // #04131B (Deep Ocean Trench)
		surface:       color.RGBA{0x08, 0x1f, 0x2b, 0xff}, // #081F2B (Ocean Glass Card)
		surfaceSubtle: color.RGBA{0x0d, 0x2b, 0x3b, 0xff}, // #0D2B3B
		rowStripe:     color.RGBA{0x0a, 0x25, 0x33, 0xff}, // #0A2533
		plotBg:        color.RGBA{0x06, 0x18, 0x22, 0xff}, // #061822
		entryAlt0:     color.RGBA{0x0d, 0x32, 0x42, 0xff}, // #0D3242
		entryAlt1:     color.RGBA{0x10, 0x2d, 0x3c, 0xff}, // #102D3C

		rule:         color.RGBA{0x13, 0x38, 0x4a, 0xff}, // #13384A
		border:       color.RGBA{0x1a, 0x46, 0x5c, 0xff}, // #1A465C
		borderStrong: color.RGBA{0x27, 0x5f, 0x7a, 0xff}, // #275F7A

		ink:          color.RGBA{0xec, 0xfe, 0xff, 0xff}, // #ECFEFF (Ice Cyan White)
		inkSecondary: color.RGBA{0xba, 0xe6, 0xfd, 0xff}, // #BAE6FD
		muted:        color.RGBA{0x7f, 0xb3, 0xc7, 0xff}, // #7FB3C7
		subtle:       color.RGBA{0x53, 0x83, 0x98, 0xff}, // #538398

		accent:          color.RGBA{0x2d, 0xd4, 0xbf, 0xff}, // #2DD4BF (Seafoam Tide)
		accent2:         color.RGBA{0x22, 0xd3, 0xee, 0xff}, // #22D3EE (Crystal Cyan)
		accent3:         color.RGBA{0x38, 0xbd, 0xf8, 0xff}, // #38BDF8 (Deep Sky)
		headerGradStart: color.RGBA{0x08, 0x1f, 0x2b, 0xff}, // #081F2B
		headerGradEnd:   color.RGBA{0x0c, 0x34, 0x45, 0xff}, // #0C3445
		cardShadow:      color.RGBA{0x01, 0x09, 0x0e, 0xff},
		cardHighlight:   color.RGBA{0x5e, 0xea, 0xd4, 0x2c}, // Teal glass top edge highlight
		gaugeTrack:      color.RGBA{0x12, 0x37, 0x49, 0xff}, // #123749

		speedDown:    color.RGBA{0x22, 0xd3, 0xee, 0xff}, // #22D3EE
		speedDownEnd: color.RGBA{0x2d, 0xd4, 0xbf, 0xff}, // #2DD4BF
		speedUp:      color.RGBA{0x60, 0xa5, 0xfa, 0xff}, // #60A5FA
		speedUpEnd:   color.RGBA{0x81, 0x8c, 0xf8, 0xff}, // #818CF8

		flowPalette: []color.RGBA{
			{0x2d, 0xd4, 0xbf, 0xff}, // Seafoam
			{0x81, 0x8c, 0xf8, 0xff}, // Indigo
			{0xfb, 0xbf, 0x24, 0xff}, // Warm Gold
			{0x38, 0xbd, 0xf8, 0xff}, // Sky
			{0x34, 0xd3, 0x99, 0xff}, // Mint
			{0xfb, 0x92, 0x3c, 0xff}, // Coral
			{0xc0, 0x84, 0xfc, 0xff}, // Orchid
			{0xfb, 0x71, 0x85, 0xff}, // Rose
		},

		success:    color.RGBA{0x34, 0xd3, 0x99, 0xff}, // #34D399
		partial:    color.RGBA{0xfc, 0xd3, 0x4d, 0xff}, // #FCD34D
		restricted: color.RGBA{0xfb, 0x92, 0x3c, 0xff}, // #FB923C
		rateLimit:  color.RGBA{0x7d, 0xd3, 0xfc, 0xff}, // #7DD3FC
		failure:    color.RGBA{0xfb, 0x71, 0x85, 0xff}, // #FB7185

		badgeSuccess: badgeColors{
			bg:     color.RGBA{0x07, 0x36, 0x30, 0xff},
			border: color.RGBA{0x11, 0x64, 0x55, 0xff},
			fg:     color.RGBA{0x6e, 0xe7, 0xb7, 0xff},
		},
		badgePartial: badgeColors{
			bg:     color.RGBA{0x33, 0x29, 0x09, 0xff},
			border: color.RGBA{0x66, 0x4e, 0x10, 0xff},
			fg:     color.RGBA{0xfd, 0xe0, 0x47, 0xff},
		},
		badgeRestricted: badgeColors{
			bg:     color.RGBA{0x39, 0x1f, 0x0f, 0xff},
			border: color.RGBA{0x71, 0x3b, 0x19, 0xff},
			fg:     color.RGBA{0xfd, 0xba, 0x74, 0xff},
		},
		badgeRateLimited: badgeColors{
			bg:     color.RGBA{0x0e, 0x2f, 0x42, 0xff},
			border: color.RGBA{0x1f, 0x54, 0x70, 0xff},
			fg:     color.RGBA{0x7d, 0xd3, 0xfc, 0xff},
		},
		badgeTimeout: badgeColors{
			bg:     color.RGBA{0x38, 0x16, 0x25, 0xff},
			border: color.RGBA{0x6c, 0x27, 0x40, 0xff},
			fg:     color.RGBA{0xfd, 0xa4, 0xaf, 0xff},
		},
		badgeFailure: badgeColors{
			bg:     color.RGBA{0x3a, 0x14, 0x22, 0xff},
			border: color.RGBA{0x70, 0x24, 0x3b, 0xff},
			fg:     color.RGBA{0xfd, 0xa4, 0xaf, 0xff},
		},
		badgeInfo: badgeColors{
			bg:     color.RGBA{0x09, 0x33, 0x47, 0xff},
			border: color.RGBA{0x0e, 0x74, 0x90, 0xff},
			fg:     color.RGBA{0x67, 0xe8, 0xf9, 0xff},
		},
		badgeIndigo: badgeColors{
			bg:     color.RGBA{0x16, 0x24, 0x4c, 0xff},
			border: color.RGBA{0x3b, 0x52, 0xa8, 0xff},
			fg:     color.RGBA{0xc7, 0xd2, 0xfe, 0xff},
		},
		badgeEntry: badgeColors{
			bg:     color.RGBA{0x09, 0x38, 0x43, 0xff},
			border: color.RGBA{0x14, 0x73, 0x7d, 0xff},
			fg:     color.RGBA{0x5e, 0xea, 0xd4, 0xff},
		},
		badgeNeutral: badgeColors{
			bg:     color.RGBA{0x0e, 0x2b, 0x3a, 0xff},
			border: color.RGBA{0x20, 0x4b, 0x60, 0xff},
			fg:     color.RGBA{0x7f, 0xb3, 0xc7, 0xff},
		},

		calloutErrorBg:     color.RGBA{0x29, 0x13, 0x1e, 0xff},
		calloutErrorBorder: color.RGBA{0x6e, 0x25, 0x3b, 0xff},
		calloutErrorInk:    color.RGBA{0xfd, 0xa4, 0xaf, 0xff},
		calloutErrorTitle:  color.RGBA{0xfb, 0x71, 0x85, 0xff},

		flagBorder: color.RGBA{0xcc, 0xfb, 0xf1, 62}, // rgba(204, 251, 241, 0.24)
	}
}

// paperPalette implements the "暖纸白 · Warm Editorial" warm print-magazine theme.
func paperPalette() reportPalette {
	return reportPalette{
		dark: false,

		paper:         color.RGBA{0xf5, 0xf1, 0xe8, 0xff}, // #F5F1E8 (Warm Linen)
		surface:       color.RGBA{0xff, 0xfd, 0xf9, 0xff}, // #FFFDF9 (Warm Ivory Sheet)
		surfaceSubtle: color.RGBA{0xef, 0xea, 0xe0, 0xff}, // #EFEAE0
		rowStripe:     color.RGBA{0xfa, 0xf7, 0xf0, 0xff}, // #FAF7F0
		plotBg:        color.RGBA{0xf8, 0xf4, 0xec, 0xff}, // #F8F4EC
		entryAlt0:     color.RGBA{0xec, 0xf1, 0xeb, 0xff}, // #ECF1EB (Soft editorial sage-teal)
		entryAlt1:     color.RGBA{0xee, 0xe8, 0xdc, 0xff}, // #EEE8DC

		rule:         color.RGBA{0xe8, 0xe1, 0xd5, 0xff}, // #E8E1D5
		border:       color.RGBA{0xdc, 0xd4, 0xc4, 0xff}, // #DCD4C4
		borderStrong: color.RGBA{0xc4, 0xb9, 0xa5, 0xff}, // #C4B9A5

		ink:          color.RGBA{0x1f, 0x1c, 0x18, 0xff}, // #1F1C18 (Warm Charcoal)
		inkSecondary: color.RGBA{0x44, 0x3e, 0x35, 0xff}, // #443E35
		muted:        color.RGBA{0x73, 0x6a, 0x5d, 0xff}, // #736A5D
		subtle:       color.RGBA{0x9c, 0x92, 0x83, 0xff}, // #9C9283

		accent:          color.RGBA{0x0f, 0x6e, 0x6e, 0xff}, // #0F6E6E (Editorial Deep Teal)
		accent2:         color.RGBA{0x1b, 0x70, 0x8c, 0xff}, // #1B708C (Slate Cyan)
		accent3:         color.RGBA{0xb8, 0x6b, 0x2b, 0xff}, // #B86B2B (Warm Bronze)
		headerGradStart: color.RGBA{0xff, 0xfd, 0xf9, 0xff}, // #FFFDF9
		headerGradEnd:   color.RGBA{0xf7, 0xf0, 0xe4, 0xff}, // #F7F0E4
		cardShadow:      color.RGBA{0x3d, 0x32, 0x22, 0xff},
		cardHighlight:   color.RGBA{0xff, 0xff, 0xff, 0xc8},
		gaugeTrack:      color.RGBA{0xe5, 0xdd, 0xcf, 0xff}, // #E5DDCF

		speedDown:    color.RGBA{0x0f, 0x6e, 0x8c, 0xff}, // #0F6E8C
		speedDownEnd: color.RGBA{0x0d, 0x94, 0x88, 0xff}, // #0D9488
		speedUp:      color.RGBA{0x5b, 0x4b, 0x8a, 0xff}, // #5B4B8A (Editorial Plum-Indigo)
		speedUpEnd:   color.RGBA{0x7c, 0x6b, 0xa8, 0xff}, // #7C6BA8

		flowPalette: []color.RGBA{
			{0x0f, 0x6e, 0x6e, 0xff}, // Deep Teal
			{0xb8, 0x6b, 0x2b, 0xff}, // Warm Bronze
			{0x1b, 0x70, 0x8c, 0xff}, // Slate Blue
			{0x5b, 0x4b, 0x8a, 0xff}, // Plum Indigo
			{0x15, 0x80, 0x3d, 0xff}, // Forest Green
			{0xc2, 0x41, 0x0c, 0xff}, // Terracotta
			{0x85, 0x4d, 0x0e, 0xff}, // Ochre
			{0xbe, 0x12, 0x3c, 0xff}, // Crimson
		},

		success:    color.RGBA{0x15, 0x80, 0x3d, 0xff}, // #15803D (Forest)
		partial:    color.RGBA{0xb4, 0x53, 0x09, 0xff}, // #B45309 (Ochre)
		restricted: color.RGBA{0xc2, 0x41, 0x0c, 0xff}, // #C2410C (Terracotta)
		rateLimit:  color.RGBA{0x57, 0x53, 0x4e, 0xff}, // #57534E (Warm Stone)
		failure:    color.RGBA{0xbe, 0x12, 0x3c, 0xff}, // #BE123C (Crimson)

		badgeSuccess: badgeColors{
			bg:     color.RGBA{0xe9, 0xf6, 0xed, 0xff},
			border: color.RGBA{0xb6, 0xdf, 0xc3, 0xff},
			fg:     color.RGBA{0x14, 0x63, 0x31, 0xff},
		},
		badgePartial: badgeColors{
			bg:     color.RGBA{0xfc, 0xf3, 0xde, 0xff},
			border: color.RGBA{0xef, 0xd2, 0x94, 0xff},
			fg:     color.RGBA{0x92, 0x40, 0x0e, 0xff},
		},
		badgeRestricted: badgeColors{
			bg:     color.RGBA{0xfc, 0xef, 0xe4, 0xff},
			border: color.RGBA{0xf5, 0xc6, 0xa2, 0xff},
			fg:     color.RGBA{0x9a, 0x34, 0x12, 0xff},
		},
		badgeRateLimited: badgeColors{
			bg:     color.RGBA{0xef, 0xeb, 0xe3, 0xff},
			border: color.RGBA{0xd6, 0xce, 0xc0, 0xff},
			fg:     color.RGBA{0x44, 0x40, 0x3c, 0xff},
		},
		badgeTimeout: badgeColors{
			bg:     color.RGBA{0xfc, 0xec, 0xee, 0xff},
			border: color.RGBA{0xf4, 0xc0, 0xc8, 0xff},
			fg:     color.RGBA{0x9f, 0x12, 0x39, 0xff},
		},
		badgeFailure: badgeColors{
			bg:     color.RGBA{0xfb, 0xe9, 0xec, 0xff},
			border: color.RGBA{0xf1, 0xb0, 0xbc, 0xff},
			fg:     color.RGBA{0x9f, 0x12, 0x39, 0xff},
		},
		badgeInfo: badgeColors{
			bg:     color.RGBA{0xe8, 0xf3, 0xf7, 0xff},
			border: color.RGBA{0xb4, 0xd8, 0xe4, 0xff},
			fg:     color.RGBA{0x0f, 0x5c, 0x75, 0xff},
		},
		badgeIndigo: badgeColors{
			bg:     color.RGBA{0xef, 0xec, 0xf6, 0xff},
			border: color.RGBA{0xd0, 0xc7, 0xe5, 0xff},
			fg:     color.RGBA{0x4c, 0x3d, 0x78, 0xff},
		},
		badgeEntry: badgeColors{
			bg:     color.RGBA{0xe7, 0xf3, 0xf1, 0xff},
			border: color.RGBA{0xb3, 0xd8, 0xd4, 0xff},
			fg:     color.RGBA{0x0f, 0x62, 0x62, 0xff},
		},
		badgeNeutral: badgeColors{
			bg:     color.RGBA{0xf0, 0xec, 0xe4, 0xff},
			border: color.RGBA{0xdd, 0xd6, 0xc9, 0xff},
			fg:     color.RGBA{0x73, 0x6a, 0x5d, 0xff},
		},

		calloutErrorBg:     color.RGBA{0xfc, 0xec, 0xee, 0xff},
		calloutErrorBorder: color.RGBA{0xf4, 0xc0, 0xc8, 0xff},
		calloutErrorInk:    color.RGBA{0x88, 0x13, 0x37, 0xff},
		calloutErrorTitle:  color.RGBA{0x9f, 0x12, 0x39, 0xff},

		flagBorder: color.RGBA{0x1f, 0x1c, 0x18, 66}, // rgba(31, 28, 24, 0.26)
	}
}

func (p reportPalette) flowColor(idx int) color.RGBA {
	if len(p.flowPalette) == 0 {
		return p.accent
	}
	if idx < 0 {
		idx = 0
	}
	return p.flowPalette[idx%len(p.flowPalette)]
}

func (p reportPalette) statePill(state model.TaskState) pillColors {
	switch state {
	case model.TaskCompleted:
		return pillColors{
			bg:     p.badgeSuccess.bg,
			border: p.badgeSuccess.border,
			fg:     p.badgeSuccess.fg,
			dot:    p.success,
		}
	case model.TaskFailed:
		return pillColors{
			bg:     p.badgeFailure.bg,
			border: p.badgeFailure.border,
			fg:     p.badgeFailure.fg,
			dot:    p.failure,
		}
	case model.TaskPartial:
		return pillColors{
			bg:     p.badgePartial.bg,
			border: p.badgePartial.border,
			fg:     p.badgePartial.fg,
			dot:    p.partial,
		}
	default:
		return pillColors{
			bg:     p.surfaceSubtle,
			border: p.borderStrong,
			fg:     p.inkSecondary,
			dot:    p.muted,
		}
	}
}

func (p reportPalette) lossTone(pct float64) color.RGBA {
	switch {
	case pct >= 50:
		return p.failure
	case pct > 0:
		return p.partial
	default:
		return p.success
	}
}

func (p reportPalette) latencyTone(ms float64) color.RGBA {
	switch {
	case ms < 200:
		return p.success
	case ms < 500:
		return p.partial
	default:
		return p.restricted
	}
}

func (p reportPalette) rateTone(pct float64) color.RGBA {
	switch {
	case pct >= 80:
		return p.success
	case pct >= 50:
		return p.partial
	default:
		return p.failure
	}
}

func (p reportPalette) metricTone(s model.MeasurementStatus) color.RGBA {
	switch s {
	case model.StatusSuccess:
		return p.success
	case model.StatusFailed, model.StatusTimeout:
		return p.failure
	case model.StatusPartial:
		return p.partial
	case model.StatusRestricted:
		return p.restricted
	case model.StatusUnknown:
		return p.rateLimit
	default:
		return p.muted
	}
}

// metricDotColor returns the semantic accent dot color corresponding to a
// matrix badge cell (unlock level, STUN NAT type, IP risk tier, or status).
func (p reportPalette) metricDotColor(m model.MetricView) color.RGBA {
	if awaiting(m.Status) || m.Status == StatusMissing || m.Status == StatusUnselected {
		return p.subtle
	}
	if hasSTUNNATType(m) {
		return p.natTone(m.NATType)
	}
	if m.ItemID == "network.ip_risk" && m.Status == model.StatusSuccess {
		return p.ipQualityTone(m.IPQuality)
	}
	if strings.HasPrefix(m.ItemID, "service.") {
		bc := p.serviceBadge(m)
		switch bc {
		case p.badgeSuccess:
			return p.success
		case p.badgePartial:
			return p.partial
		case p.badgeRestricted:
			return p.restricted
		case p.badgeTimeout, p.badgeFailure:
			return p.failure
		case p.badgeNeutral:
			return p.subtle
		default:
			return p.rateLimit
		}
	}
	return p.metricTone(m.Status)
}

// metricBadge maps semantic metrics (including unlock levels, STUN NAT types,
// latency, packet loss, risk-graded IP quality and bandwidth) into
// high-contrast theme-aware badge colors.
func (p reportPalette) metricBadge(m model.MetricView) (bg, border, fg color.RGBA) {
	if strings.HasPrefix(m.ItemID, "service.") {
		bc := p.serviceBadge(m)
		return bc.bg, bc.border, bc.fg
	}
	if hasSTUNNATType(m) {
		if bc, ok := p.natBadge(m.NATType); ok {
			return bc.bg, bc.border, bc.fg
		}
	}
	switch m.Status {
	case model.StatusTimeout:
		return p.badgeTimeout.bg, p.badgeTimeout.border, p.badgeTimeout.fg
	case model.StatusFailed:
		return p.badgeFailure.bg, p.badgeFailure.border, p.badgeFailure.fg
	case model.StatusRestricted:
		return p.badgeRestricted.bg, p.badgeRestricted.border, p.badgeRestricted.fg
	case model.StatusPartial:
		return p.badgePartial.bg, p.badgePartial.border, p.badgePartial.fg
	case model.StatusUnknown:
		return p.badgeRateLimited.bg, p.badgeRateLimited.border, p.badgeRateLimited.fg
	case model.StatusSuccess:
		if m.Unit == model.UnitMillisecond && m.HasValue {
			switch {
			case m.Value < 200:
				return p.badgeSuccess.bg, p.badgeSuccess.border, p.badgeSuccess.fg
			case m.Value < 500:
				return p.badgePartial.bg, p.badgePartial.border, p.badgePartial.fg
			default:
				return p.badgeRestricted.bg, p.badgeRestricted.border, p.badgeRestricted.fg
			}
		}
		if m.ItemID == "latency.loss" && m.HasValue {
			switch p.lossTone(m.Value) {
			case p.failure:
				return p.badgeFailure.bg, p.badgeFailure.border, p.badgeFailure.fg
			case p.partial:
				return p.badgePartial.bg, p.badgePartial.border, p.badgePartial.fg
			default:
				return p.badgeSuccess.bg, p.badgeSuccess.border, p.badgeSuccess.fg
			}
		}
		if m.ItemID == "network.ip_risk" {
			bc := p.ipQualityBadge(m.IPQuality)
			return bc.bg, bc.border, bc.fg
		}
		if m.Unit == model.UnitMegabit && m.HasValue {
			return p.badgeInfo.bg, p.badgeInfo.border, p.badgeInfo.fg
		}
		return p.badgeSuccess.bg, p.badgeSuccess.border, p.badgeSuccess.fg
	default:
		return p.badgeNeutral.bg, p.badgeNeutral.border, p.badgeNeutral.fg
	}
}

func (p reportPalette) natBadge(natType string) (badgeColors, bool) {
	switch strings.ToLower(strings.TrimSpace(natType)) {
	case model.NATFullCone:
		return p.badgeSuccess, true
	case model.NATRestrictedCone:
		return p.badgeInfo, true
	case model.NATPortRestrictedCone:
		return p.badgePartial, true
	case model.NATSymmetric:
		return p.badgeRestricted, true
	case model.NATUDPBlocked:
		return p.badgeFailure, true
	case model.NATUnsupported:
		return p.badgeNeutral, true
	case model.NATUnknown:
		return p.badgeRateLimited, true
	default:
		return badgeColors{}, false
	}
}

func (p reportPalette) natTone(natType string) color.RGBA {
	switch strings.ToLower(strings.TrimSpace(natType)) {
	case model.NATFullCone:
		return p.success
	case model.NATRestrictedCone:
		return p.speedDown
	case model.NATPortRestrictedCone:
		return p.partial
	case model.NATSymmetric:
		return p.restricted
	case model.NATUDPBlocked:
		return p.failure
	case model.NATUnsupported:
		return p.muted
	case model.NATUnknown:
		return p.rateLimit
	default:
		return p.ink
	}
}

// ipQualityBadge maps structured IPQuality risk tiers to emerald/amber/rose
// badges while preserving badgeIndigo for legacy measurements with nil IPQuality.
func (p reportPalette) ipQualityBadge(q *model.IPQuality) badgeColors {
	switch ipQualityRiskLevel(q) {
	case "low":
		return p.badgeSuccess
	case "medium":
		return p.badgePartial
	case "high":
		return p.badgeFailure
	default:
		return p.badgeIndigo
	}
}

func (p reportPalette) ipQualityTone(q *model.IPQuality) color.RGBA {
	switch ipQualityRiskLevel(q) {
	case "low":
		return p.success
	case "medium":
		return p.partial
	case "high":
		return p.failure
	default:
		return p.accent
	}
}

func (p reportPalette) serviceBadge(m model.MetricView) badgeColors {
	// Cells without a result yet (still running or canceled) are neither
	// restricted nor rate limited; keep them neutral.
	if awaiting(m.Status) {
		return p.badgeNeutral
	}
	level := strings.ToLower(strings.TrimSpace(m.UnlockLevel))
	if level == "" {
		switch m.Status {
		case model.StatusSuccess:
			level = model.UnlockFull
		case model.StatusPartial:
			level = model.UnlockPartial
		case model.StatusRestricted:
			level = model.UnlockRestricted
		case model.StatusTimeout:
			level = model.UnlockTimeout
		case model.StatusFailed:
			level = model.UnlockFailed
		case model.StatusUnsupported, model.StatusSkipped:
			level = model.UnlockUnsupported
		default:
			hint := m.Summary + " " + m.Reason + " " + m.Text
			lowerHint := strings.ToLower(hint)
			switch {
			case strings.Contains(hint, "限流") || strings.Contains(lowerHint, "rate"):
				level = model.UnlockRateLimited
			case strings.Contains(hint, "验证") || strings.Contains(hint, "风控") || strings.Contains(hint, "登录") || strings.Contains(hint, "密钥") ||
				strings.Contains(lowerHint, "challenge") || strings.Contains(lowerHint, "captcha") || strings.Contains(lowerHint, "login") || strings.Contains(lowerHint, "key"):
				level = model.UnlockChallenge
			default:
				level = model.UnlockUnknown
			}
		}
	}
	switch level {
	case model.UnlockFull:
		return p.badgeSuccess
	case model.UnlockPartial:
		return p.badgePartial
	case model.UnlockRestricted:
		return p.badgeRestricted
	case model.UnlockRateLimited, model.UnlockChallenge:
		return p.badgeRateLimited
	case model.UnlockTimeout:
		return p.badgeTimeout
	case model.UnlockFailed:
		return p.badgeFailure
	case model.UnlockUnsupported:
		return p.badgeNeutral
	default:
		return p.badgeRateLimited
	}
}
