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

	grading colorGrading
}

type colorGrading struct {
	preset            string
	latencyThresholds []int
	speedThresholds   []float64
	latencyScale      []color.RGBA
	speedScale        []color.RGBA
	tintCells         bool
	speedEnabled      bool
}

var (
	defaultBaselineLatencyThresholds = []int{200, 500}
	defaultPresetLatencyThresholds   = []int{100, 200, 350, 600}
	defaultPresetSpeedThresholds     = []float64{10, 50, 150, 300}
)

func paletteFor(theme string) reportPalette {
	var p reportPalette
	switch model.NormalizeReportTheme(theme) {
	case model.ReportThemeDark:
		p = darkPalette()
	case model.ReportThemeOcean:
		p = oceanPalette()
	case model.ReportThemePaper:
		p = paperPalette()
	default:
		p = lightPalette()
	}
	return p.withColorGrading(model.ColorPresetDefault, nil, nil)
}

func paletteForOptions(opts Options) reportPalette {
	return paletteFor(opts.effectiveTheme()).withColorGrading(
		opts.effectiveColorPreset(),
		opts.effectiveLatencyThresholds(),
		opts.effectiveSpeedThresholds(),
	)
}

func (p reportPalette) withColorGrading(preset string, customLatency []int, customSpeed []float64) reportPalette {
	preset = model.NormalizeReportColorPreset(preset)
	g := colorGrading{preset: preset}

	switch preset {
	case model.ColorPresetVivid:
		g.tintCells = true
		g.speedEnabled = true
		g.latencyThresholds = defaultPresetLatencyThresholds
		g.speedThresholds = defaultPresetSpeedThresholds
		if p.dark {
			g.latencyScale = []color.RGBA{
				{0x34, 0xd3, 0x99, 0xff}, // #34D399 Emerald
				{0x4a, 0xde, 0x80, 0xff}, // #4ADE80 Mint
				{0xa3, 0xe6, 0x35, 0xff}, // #A3E635 Lime
				{0xfb, 0xbf, 0x24, 0xff}, // #FBBF24 Amber
				{0xfb, 0x92, 0x3c, 0xff}, // #FB923C Orange
				{0xfb, 0x71, 0x85, 0xff}, // #FB7185 Rose
			}
			g.speedScale = []color.RGBA{
				{0x94, 0xa3, 0xb8, 0xff}, // #94A3B8 Slate
				{0xfb, 0xbf, 0x24, 0xff}, // #FBBF24 Amber
				{0x38, 0xbd, 0xf8, 0xff}, // #38BDF8 Sky
				{0x2d, 0xd4, 0xbf, 0xff}, // #2DD4BF Teal
				{0x34, 0xd3, 0x99, 0xff}, // #34D399 Emerald
				{0xc0, 0x84, 0xfc, 0xff}, // #C084FC Violet
			}
		} else {
			g.latencyScale = []color.RGBA{
				{0x04, 0x78, 0x57, 0xff}, // #047857 Deep Emerald
				{0x15, 0x80, 0x3d, 0xff}, // #15803D Forest Green
				{0x4d, 0x7c, 0x0f, 0xff}, // #4D7C0F Olive Lime
				{0xb4, 0x53, 0x09, 0xff}, // #B45309 Rich Amber
				{0xc2, 0x41, 0x0c, 0xff}, // #C2410C Burnt Orange
				{0xbe, 0x12, 0x3c, 0xff}, // #BE123C Crimson Rose
			}
			g.speedScale = []color.RGBA{
				{0x47, 0x55, 0x69, 0xff}, // #475569 Slate
				{0xb4, 0x53, 0x09, 0xff}, // #B45309 Warm Amber
				{0x03, 0x69, 0xa1, 0xff}, // #0369A1 Ocean Sky
				{0x0f, 0x76, 0x6e, 0xff}, // #0F766E Deep Teal
				{0x04, 0x78, 0x57, 0xff}, // #047857 Deep Emerald
				{0x6d, 0x28, 0xd9, 0xff}, // #6D28D9 Vivid Violet
			}
		}
	case model.ColorPresetHighContrast:
		g.tintCells = false
		g.speedEnabled = true
		g.latencyThresholds = defaultPresetLatencyThresholds
		g.speedThresholds = defaultPresetSpeedThresholds
		if p.dark {
			g.latencyScale = []color.RGBA{
				{0x6e, 0xe7, 0xb7, 0xff}, // #6EE7B7 Bright Emerald
				{0x86, 0xef, 0xac, 0xff}, // #86EFAC Bright Mint
				{0xd9, 0xf9, 0x9d, 0xff}, // #D9F99D Bright Lime
				{0xfd, 0xe0, 0x47, 0xff}, // #FDE047 Bright Yellow
				{0xfd, 0xba, 0x74, 0xff}, // #FDBA74 Bright Peach
				{0xfd, 0xa4, 0xaf, 0xff}, // #FDA4AF Bright Rose
			}
			g.speedScale = []color.RGBA{
				{0xcb, 0xd5, 0xe1, 0xff}, // #CBD5E1 Bright Slate
				{0xfd, 0xe0, 0x47, 0xff}, // #FDE047 Bright Yellow
				{0x7d, 0xd3, 0xfc, 0xff}, // #7DD3FC Bright Sky
				{0x5e, 0xea, 0xd4, 0xff}, // #5EEAD4 Bright Teal
				{0x6e, 0xe7, 0xb7, 0xff}, // #6EE7B7 Bright Emerald
				{0xc7, 0xd2, 0xfe, 0xff}, // #C7D2FE Bright Indigo
			}
		} else {
			g.latencyScale = []color.RGBA{
				{0x06, 0x5f, 0x46, 0xff}, // #065F46 Dark Emerald
				{0x16, 0x65, 0x34, 0xff}, // #166534 Dark Forest
				{0x3f, 0x62, 0x12, 0xff}, // #3F6212 Deep Olive
				{0x92, 0x40, 0x0e, 0xff}, // #92400E Deep Ochre
				{0x9a, 0x34, 0x12, 0xff}, // #9A3412 Deep Rust
				{0x9f, 0x12, 0x39, 0xff}, // #9F1239 Deep Crimson
			}
			g.speedScale = []color.RGBA{
				{0x33, 0x41, 0x55, 0xff}, // #334155 Charcoal Slate
				{0x92, 0x40, 0x0e, 0xff}, // #92400E Deep Ochre
				{0x07, 0x59, 0x85, 0xff}, // #075985 Deep Sky
				{0x11, 0x5e, 0x59, 0xff}, // #115E59 Deep Teal
				{0x06, 0x5f, 0x46, 0xff}, // #065F46 Dark Emerald
				{0x37, 0x30, 0xa3, 0xff}, // #3730A3 Deep Indigo
			}
		}
	case model.ColorPresetOceanGrad:
		g.tintCells = true
		g.speedEnabled = true
		g.latencyThresholds = defaultPresetLatencyThresholds
		g.speedThresholds = defaultPresetSpeedThresholds
		if p.dark {
			g.latencyScale = []color.RGBA{
				{0x22, 0xd3, 0xee, 0xff}, // #22D3EE Crystal Cyan
				{0x2d, 0xd4, 0xbf, 0xff}, // #2DD4BF Seafoam
				{0x38, 0xbd, 0xf8, 0xff}, // #38BDF8 Sky
				{0xfc, 0xd3, 0x4d, 0xff}, // #FCD34D Warm Gold
				{0xfb, 0x92, 0x3c, 0xff}, // #FB923C Coral
				{0xfb, 0x71, 0x85, 0xff}, // #FB7185 Rose
			}
			g.speedScale = []color.RGBA{
				{0x94, 0xa3, 0xb8, 0xff}, // #94A3B8 Mist Slate
				{0x5e, 0xea, 0xd4, 0xff}, // #5EEAD4 Seafoam
				{0x22, 0xd3, 0xee, 0xff}, // #22D3EE Crystal Cyan
				{0x38, 0xbd, 0xf8, 0xff}, // #38BDF8 Ocean Sky
				{0x60, 0xa5, 0xfa, 0xff}, // #60A5FA Bright Azure
				{0x81, 0x8c, 0xf8, 0xff}, // #818CF8 Bioluminescent Indigo
			}
		} else {
			g.latencyScale = []color.RGBA{
				{0x0e, 0x74, 0x90, 0xff}, // #0E7490 Shione Tide
				{0x0f, 0x76, 0x6e, 0xff}, // #0F766E Seafoam Teal
				{0x03, 0x69, 0xa1, 0xff}, // #0369A1 Ocean Sky
				{0xb4, 0x53, 0x09, 0xff}, // #B45309 Warm Sand
				{0xc2, 0x41, 0x0c, 0xff}, // #C2410C Sunset Coral
				{0xbe, 0x12, 0x3c, 0xff}, // #BE123C Reef Crimson
			}
			g.speedScale = []color.RGBA{
				{0x47, 0x55, 0x69, 0xff}, // #475569 Mist Slate
				{0x0f, 0x76, 0x6e, 0xff}, // #0F766E Shallow Teal
				{0x0e, 0x74, 0x90, 0xff}, // #0E7490 Lagoon Cyan
				{0x03, 0x69, 0xa1, 0xff}, // #0369A1 Ocean Sky
				{0x1d, 0x4e, 0xd8, 0xff}, // #1D4ED8 Deep Azure
				{0x43, 0x38, 0xca, 0xff}, // #4338CA Abyssal Indigo
			}
		}
	default:
		g.tintCells = false
		g.speedEnabled = len(customSpeed) > 0
		g.latencyThresholds = defaultBaselineLatencyThresholds
		if p.dark {
			g.latencyScale = []color.RGBA{
				p.success,
				{0x2d, 0xd4, 0xbf, 0xff},
				{0xa3, 0xe6, 0x35, 0xff},
				p.partial,
				{0xfb, 0xa2, 0x30, 0xff},
				p.restricted,
			}
			g.speedScale = []color.RGBA{
				p.muted,
				p.partial,
				p.speedDown,
				p.accent2,
				p.success,
				p.speedUp,
			}
		} else {
			g.latencyScale = []color.RGBA{
				p.success,
				{0x0f, 0x76, 0x6e, 0xff},
				{0x4d, 0x7c, 0x0f, 0xff},
				p.partial,
				{0xc2, 0x41, 0x0c, 0xff},
				p.restricted,
			}
			g.speedScale = []color.RGBA{
				p.muted,
				p.partial,
				p.speedDown,
				p.accent,
				p.success,
				p.speedUp,
			}
		}
	}

	if len(customLatency) >= 2 && len(customLatency) <= 5 {
		g.latencyThresholds = append([]int(nil), customLatency...)
	}
	if len(customSpeed) >= 2 && len(customSpeed) <= 5 {
		g.speedThresholds = append([]float64(nil), customSpeed...)
		g.speedEnabled = true
	}
	p.grading = g
	return p
}

func pickScaleColor(scale []color.RGBA, bucket, totalBuckets int) color.RGBA {
	if len(scale) == 0 {
		return color.RGBA{0x47, 0x55, 0x69, 0xff}
	}
	if totalBuckets <= 1 || bucket <= 0 {
		return scale[0]
	}
	if bucket >= totalBuckets-1 {
		return scale[len(scale)-1]
	}
	idx := (bucket*(len(scale)-1) + (totalBuckets-1)/2) / (totalBuckets - 1)
	if idx < 0 {
		idx = 0
	}
	if idx >= len(scale) {
		idx = len(scale) - 1
	}
	return scale[idx]
}

func blendRGBA(bg, fg color.RGBA, alpha float64) color.RGBA {
	if alpha <= 0 {
		return bg
	}
	if alpha >= 1 {
		return fg
	}
	return color.RGBA{
		R: uint8(float64(fg.R)*alpha + float64(bg.R)*(1-alpha) + 0.5),
		G: uint8(float64(fg.G)*alpha + float64(bg.G)*(1-alpha) + 0.5),
		B: uint8(float64(fg.B)*alpha + float64(bg.B)*(1-alpha) + 0.5),
		A: 255,
	}
}

func (p reportPalette) tintedBadgeFor(accent color.RGBA) badgeColors {
	bgAlpha, borderAlpha := 0.11, 0.34
	if p.dark {
		bgAlpha, borderAlpha = 0.20, 0.45
	}
	return badgeColors{
		bg:     blendRGBA(p.surface, accent, bgAlpha),
		border: blendRGBA(p.surface, accent, borderAlpha),
		fg:     accent,
	}
}

// lightPalette implements the default "晨雾白 · Tide Mist" theme aligned with
// the Shione precision tidal design system and Linear/Vercel neutral hierarchy.
func lightPalette() reportPalette {
	return reportPalette{
		dark: false,

		paper:         color.RGBA{0xf4, 0xf7, 0xfa, 0xff}, // #F4F7FA (Tide Mist canvas)
		surface:       color.RGBA{0xff, 0xff, 0xff, 0xff}, // #FFFFFF
		surfaceSubtle: color.RGBA{0xf5, 0xf7, 0xfa, 0xff}, // #F5F7FA
		rowStripe:     color.RGBA{0xfa, 0xfb, 0xfd, 0xff}, // #FAFBFD
		plotBg:        color.RGBA{0xf8, 0xfa, 0xfc, 0xff}, // #F8FAFC
		entryAlt0:     color.RGBA{0xef, 0xf6, 0xf9, 0xff}, // #EFF6F9 (Soft tidal cyan tint)
		entryAlt1:     color.RGBA{0xf4, 0xf6, 0xf9, 0xff}, // #F4F6F9

		rule:         color.RGBA{0xed, 0xf1, 0xf5, 0xff}, // #EDF1F5 (1px crisp inner hairline)
		border:       color.RGBA{0xdf, 0xe5, 0xec, 0xff}, // #DFE5EC (1px neutral hairline border)
		borderStrong: color.RGBA{0xc5, 0xcf, 0xd9, 0xff}, // #C5CFD9

		ink:          color.RGBA{0x0b, 0x12, 0x20, 0xff}, // #0B1220
		inkSecondary: color.RGBA{0x36, 0x41, 0x52, 0xff}, // #364152
		muted:        color.RGBA{0x47, 0x55, 0x69, 0xff}, // #475569 (>= 6.5:1 on paper/surface)
		subtle:       color.RGBA{0x5b, 0x67, 0x77, 0xff}, // #5B6777 (>= 5.3:1 on paper/surface/surfaceSubtle)

		accent:          color.RGBA{0x0a, 0x7b, 0x9a, 0xff}, // #0A7B9A (Shione Tide Teal-Blue)
		accent2:         color.RGBA{0x02, 0x84, 0xc7, 0xff}, // #0284C7 (Ocean Sky)
		accent3:         color.RGBA{0x0d, 0x94, 0x88, 0xff}, // #0D9488 (Seafoam Teal)
		headerGradStart: color.RGBA{0xff, 0xff, 0xff, 0xff}, // #FFFFFF
		headerGradEnd:   color.RGBA{0xf1, 0xf8, 0xfc, 0xff}, // #F1F8FC
		cardShadow:      color.RGBA{0x09, 0x11, 0x1f, 0xff},
		cardHighlight:   color.RGBA{0xff, 0xff, 0xff, 0xd4},
		gaugeTrack:      color.RGBA{0xe6, 0xed, 0xf3, 0xff}, // #E6EDF3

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
			border: color.RGBA{0xb7, 0xf0, 0xd8, 0xff}, // #B7F0D8
			fg:     color.RGBA{0x04, 0x78, 0x57, 0xff}, // #047857
		},
		badgePartial: badgeColors{
			bg:     color.RGBA{0xff, 0xfb, 0xeb, 0xff}, // #FFFBEB
			border: color.RGBA{0xfd, 0xe6, 0x8a, 0xff}, // #FDE68A
			fg:     color.RGBA{0xb4, 0x53, 0x09, 0xff}, // #B45309
		},
		badgeRestricted: badgeColors{
			bg:     color.RGBA{0xff, 0xf7, 0xed, 0xff}, // #FFF7ED
			border: color.RGBA{0xfe, 0xd7, 0xaa, 0xff}, // #FED7AA
			fg:     color.RGBA{0xc2, 0x41, 0x0c, 0xff}, // #C2410C
		},
		badgeRateLimited: badgeColors{
			bg:     color.RGBA{0xf3, 0xf5, 0xf8, 0xff}, // #F3F5F8
			border: color.RGBA{0xd1, 0xd9, 0xe4, 0xff}, // #D1D9E4
			fg:     color.RGBA{0x36, 0x41, 0x52, 0xff}, // #364152
		},
		badgeTimeout: badgeColors{
			bg:     color.RGBA{0xff, 0xf1, 0xf2, 0xff}, // #FFF1F2
			border: color.RGBA{0xfe, 0xcd, 0xd3, 0xff}, // #FECDD3
			fg:     color.RGBA{0xbe, 0x12, 0x3c, 0xff}, // #BE123C
		},
		badgeFailure: badgeColors{
			bg:     color.RGBA{0xfe, 0xee, 0xf0, 0xff}, // #FEEEFO
			border: color.RGBA{0xfd, 0xa4, 0xaf, 0xff}, // #FDA4AF
			fg:     color.RGBA{0xbe, 0x12, 0x3c, 0xff}, // #BE123C
		},
		badgeInfo: badgeColors{
			bg:     color.RGBA{0xef, 0xf8, 0xff, 0xff}, // #EFF8FF
			border: color.RGBA{0xbf, 0xe4, 0xfd, 0xff}, // #BFE4FD
			fg:     color.RGBA{0x03, 0x69, 0xa1, 0xff}, // #0369A1
		},
		badgeIndigo: badgeColors{
			bg:     color.RGBA{0xee, 0xf2, 0xff, 0xff}, // #EEF2FF
			border: color.RGBA{0xcb, 0xd4, 0xfe, 0xff}, // #CBD4FE
			fg:     color.RGBA{0x43, 0x38, 0xca, 0xff}, // #4338CA
		},
		badgeEntry: badgeColors{
			bg:     color.RGBA{0xea, 0xf6, 0xfa, 0xff}, // #EAF6FA (Tidal cyan soft)
			border: color.RGBA{0xb1, 0xe1, 0xee, 0xff}, // #B1E1EE
			fg:     color.RGBA{0x0a, 0x6c, 0x87, 0xff}, // #0A6C87
		},
		badgeNeutral: badgeColors{
			bg:     color.RGBA{0xf4, 0xf6, 0xf9, 0xff}, // #F4F6F9
			border: color.RGBA{0xe2, 0xe8, 0xf0, 0xff}, // #E2E8F0
			fg:     color.RGBA{0x47, 0x55, 0x69, 0xff}, // #475569
		},

		calloutErrorBg:     color.RGBA{0xff, 0xf2, 0xf3, 0xff},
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
		surfaceSubtle: color.RGBA{0x13, 0x1c, 0x2c, 0xff}, // #131C2C
		rowStripe:     color.RGBA{0x10, 0x19, 0x28, 0xff}, // #101928
		plotBg:        color.RGBA{0x0a, 0x10, 0x1b, 0xff}, // #0A101B
		entryAlt0:     color.RGBA{0x11, 0x20, 0x33, 0xff}, // #112033
		entryAlt1:     color.RGBA{0x14, 0x1f, 0x30, 0xff}, // #141F30

		rule:         color.RGBA{0x19, 0x24, 0x38, 0xff}, // #192438 (1px dark hairline)
		border:       color.RGBA{0x20, 0x2e, 0x45, 0xff}, // #202E45 (1px crisp card border)
		borderStrong: color.RGBA{0x2f, 0x42, 0x60, 0xff}, // #2F4260

		ink:          color.RGBA{0xf3, 0xf6, 0xfa, 0xff}, // #F3F6FA
		inkSecondary: color.RGBA{0xcf, 0xd8, 0xe3, 0xff}, // #CFD8E3
		muted:        color.RGBA{0x9f, 0xb0, 0xc6, 0xff}, // #9FB0C6 (>= 7.4:1 on dark surfaces)
		subtle:       color.RGBA{0x85, 0x96, 0xac, 0xff}, // #8596AC (>= 5.4:1 on paper/surface/surfaceSubtle)

		accent:          color.RGBA{0x38, 0xbd, 0xf8, 0xff}, // #38BDF8 (Bright Tidal Sky)
		accent2:         color.RGBA{0x2d, 0xd4, 0xbf, 0xff}, // #2DD4BF (Bioluminescent Teal)
		accent3:         color.RGBA{0x81, 0x8c, 0xf8, 0xff}, // #818CF8 (Soft Indigo)
		headerGradStart: color.RGBA{0x0e, 0x16, 0x24, 0xff}, // #0E1624
		headerGradEnd:   color.RGBA{0x12, 0x22, 0x37, 0xff}, // #122237
		cardShadow:      color.RGBA{0x02, 0x04, 0x0a, 0xff},
		cardHighlight:   color.RGBA{0xe2, 0xe8, 0xf0, 0x1f}, // Crisp neutral-white 1px specular top edge
		gaugeTrack:      color.RGBA{0x19, 0x26, 0x3b, 0xff}, // #19263B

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
			bg:     color.RGBA{0x08, 0x2b, 0x23, 0xff},
			border: color.RGBA{0x12, 0x54, 0x42, 0xff},
			fg:     color.RGBA{0x6e, 0xe7, 0xb7, 0xff},
		},
		badgePartial: badgeColors{
			bg:     color.RGBA{0x2f, 0x21, 0x08, 0xff},
			border: color.RGBA{0x63, 0x42, 0x0c, 0xff},
			fg:     color.RGBA{0xfc, 0xd3, 0x4d, 0xff},
		},
		badgeRestricted: badgeColors{
			bg:     color.RGBA{0x33, 0x1a, 0x0b, 0xff},
			border: color.RGBA{0x6b, 0x33, 0x15, 0xff},
			fg:     color.RGBA{0xfd, 0xba, 0x74, 0xff},
		},
		badgeRateLimited: badgeColors{
			bg:     color.RGBA{0x15, 0x22, 0x36, 0xff},
			border: color.RGBA{0x2a, 0x41, 0x5e, 0xff},
			fg:     color.RGBA{0x93, 0xc5, 0xfd, 0xff},
		},
		badgeTimeout: badgeColors{
			bg:     color.RGBA{0x31, 0x13, 0x1f, 0xff},
			border: color.RGBA{0x66, 0x23, 0x39, 0xff},
			fg:     color.RGBA{0xfd, 0xa4, 0xaf, 0xff},
		},
		badgeFailure: badgeColors{
			bg:     color.RGBA{0x35, 0x11, 0x1c, 0xff},
			border: color.RGBA{0x69, 0x20, 0x34, 0xff},
			fg:     color.RGBA{0xfd, 0xa4, 0xaf, 0xff},
		},
		badgeInfo: badgeColors{
			bg:     color.RGBA{0x0c, 0x26, 0x3a, 0xff},
			border: color.RGBA{0x0e, 0x5d, 0x8c, 0xff},
			fg:     color.RGBA{0x7d, 0xd3, 0xfc, 0xff},
		},
		badgeIndigo: badgeColors{
			bg:     color.RGBA{0x19, 0x1c, 0x42, 0xff},
			border: color.RGBA{0x3f, 0x3a, 0x9e, 0xff},
			fg:     color.RGBA{0xc7, 0xd2, 0xfe, 0xff},
		},
		badgeEntry: badgeColors{
			bg:     color.RGBA{0x0b, 0x2a, 0x3c, 0xff},
			border: color.RGBA{0x16, 0x54, 0x70, 0xff},
			fg:     color.RGBA{0x7d, 0xd3, 0xfc, 0xff},
		},
		badgeNeutral: badgeColors{
			bg:     color.RGBA{0x15, 0x1f, 0x30, 0xff},
			border: color.RGBA{0x28, 0x37, 0x4f, 0xff},
			fg:     color.RGBA{0x9f, 0xb0, 0xc6, 0xff},
		},

		calloutErrorBg:     color.RGBA{0x28, 0x10, 0x1a, 0xff},
		calloutErrorBorder: color.RGBA{0x66, 0x20, 0x34, 0xff},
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
		surfaceSubtle: color.RGBA{0x0c, 0x28, 0x36, 0xff}, // #0C2836
		rowStripe:     color.RGBA{0x0a, 0x23, 0x30, 0xff}, // #0A2330
		plotBg:        color.RGBA{0x05, 0x16, 0x20, 0xff}, // #051620
		entryAlt0:     color.RGBA{0x0c, 0x2e, 0x3e, 0xff}, // #0C2E3E
		entryAlt1:     color.RGBA{0x0e, 0x2a, 0x38, 0xff}, // #0E2A38

		rule:         color.RGBA{0x12, 0x33, 0x44, 0xff}, // #123344
		border:       color.RGBA{0x18, 0x41, 0x55, 0xff}, // #184155
		borderStrong: color.RGBA{0x25, 0x58, 0x70, 0xff}, // #255870

		ink:          color.RGBA{0xf0, 0xfd, 0xfe, 0xff}, // #F0FDFE (Ice Cyan White)
		inkSecondary: color.RGBA{0xc2, 0xea, 0xfb, 0xff}, // #C2EAFB
		muted:        color.RGBA{0x97, 0xc6, 0xd9, 0xff}, // #97C6D9 (>= 7.8:1 on ocean surfaces)
		subtle:       color.RGBA{0x78, 0xa9, 0xbe, 0xff}, // #78A9BE (>= 5.7:1 on paper/surface/surfaceSubtle)

		accent:          color.RGBA{0x2d, 0xd4, 0xbf, 0xff}, // #2DD4BF (Seafoam Tide)
		accent2:         color.RGBA{0x22, 0xd3, 0xee, 0xff}, // #22D3EE (Crystal Cyan)
		accent3:         color.RGBA{0x38, 0xbd, 0xf8, 0xff}, // #38BDF8 (Deep Sky)
		headerGradStart: color.RGBA{0x08, 0x1f, 0x2b, 0xff}, // #081F2B
		headerGradEnd:   color.RGBA{0x0c, 0x34, 0x45, 0xff}, // #0C3445
		cardShadow:      color.RGBA{0x01, 0x08, 0x0d, 0xff},
		cardHighlight:   color.RGBA{0x99, 0xf6, 0xe4, 0x24}, // Refined seafoam glass top specular edge
		gaugeTrack:      color.RGBA{0x10, 0x32, 0x43, 0xff}, // #103243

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
			bg:     color.RGBA{0x07, 0x31, 0x2c, 0xff},
			border: color.RGBA{0x12, 0x5d, 0x50, 0xff},
			fg:     color.RGBA{0x6e, 0xe7, 0xb7, 0xff},
		},
		badgePartial: badgeColors{
			bg:     color.RGBA{0x2f, 0x25, 0x09, 0xff},
			border: color.RGBA{0x60, 0x4a, 0x10, 0xff},
			fg:     color.RGBA{0xfd, 0xe0, 0x47, 0xff},
		},
		badgeRestricted: badgeColors{
			bg:     color.RGBA{0x34, 0x1c, 0x0e, 0xff},
			border: color.RGBA{0x6a, 0x37, 0x18, 0xff},
			fg:     color.RGBA{0xfd, 0xba, 0x74, 0xff},
		},
		badgeRateLimited: badgeColors{
			bg:     color.RGBA{0x0d, 0x2b, 0x3d, 0xff},
			border: color.RGBA{0x1d, 0x4e, 0x69, 0xff},
			fg:     color.RGBA{0x7d, 0xd3, 0xfc, 0xff},
		},
		badgeTimeout: badgeColors{
			bg:     color.RGBA{0x32, 0x14, 0x22, 0xff},
			border: color.RGBA{0x66, 0x25, 0x3d, 0xff},
			fg:     color.RGBA{0xfd, 0xa4, 0xaf, 0xff},
		},
		badgeFailure: badgeColors{
			bg:     color.RGBA{0x36, 0x12, 0x1f, 0xff},
			border: color.RGBA{0x6b, 0x22, 0x38, 0xff},
			fg:     color.RGBA{0xfd, 0xa4, 0xaf, 0xff},
		},
		badgeInfo: badgeColors{
			bg:     color.RGBA{0x09, 0x2e, 0x41, 0xff},
			border: color.RGBA{0x0f, 0x6b, 0x86, 0xff},
			fg:     color.RGBA{0x67, 0xe8, 0xf9, 0xff},
		},
		badgeIndigo: badgeColors{
			bg:     color.RGBA{0x15, 0x21, 0x46, 0xff},
			border: color.RGBA{0x37, 0x4c, 0x9c, 0xff},
			fg:     color.RGBA{0xc7, 0xd2, 0xfe, 0xff},
		},
		badgeEntry: badgeColors{
			bg:     color.RGBA{0x08, 0x33, 0x3d, 0xff},
			border: color.RGBA{0x14, 0x6b, 0x75, 0xff},
			fg:     color.RGBA{0x5e, 0xea, 0xd4, 0xff},
		},
		badgeNeutral: badgeColors{
			bg:     color.RGBA{0x0d, 0x27, 0x35, 0xff},
			border: color.RGBA{0x1e, 0x46, 0x5a, 0xff},
			fg:     color.RGBA{0x97, 0xc6, 0xd9, 0xff},
		},

		calloutErrorBg:     color.RGBA{0x26, 0x11, 0x1c, 0xff},
		calloutErrorBorder: color.RGBA{0x68, 0x23, 0x38, 0xff},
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
		surfaceSubtle: color.RGBA{0xf2, 0xed, 0xe3, 0xff}, // #F2EDE3
		rowStripe:     color.RGBA{0xfb, 0xf8, 0xf2, 0xff}, // #FBF8F2
		plotBg:        color.RGBA{0xf9, 0xf5, 0xee, 0xff}, // #F9F5EE
		entryAlt0:     color.RGBA{0xed, 0xf2, 0xec, 0xff}, // #EDF2EC (Soft editorial sage-teal)
		entryAlt1:     color.RGBA{0xf0, 0xea, 0xdf, 0xff}, // #F0EADF

		rule:         color.RGBA{0xea, 0xe3, 0xd7, 0xff}, // #EAE3D7
		border:       color.RGBA{0xde, 0xd6, 0xc7, 0xff}, // #DED6C7
		borderStrong: color.RGBA{0xc6, 0xbb, 0xa8, 0xff}, // #C6BBA8

		ink:          color.RGBA{0x1c, 0x19, 0x16, 0xff}, // #1C1916 (Warm Charcoal)
		inkSecondary: color.RGBA{0x42, 0x3c, 0x34, 0xff}, // #423C34
		muted:        color.RGBA{0x54, 0x4c, 0x42, 0xff}, // #544C42 (>= 7.2:1 on warm linen)
		subtle:       color.RGBA{0x63, 0x5b, 0x50, 0xff}, // #635B50 (>= 5.7:1 on paper/surface/surfaceSubtle)

		accent:          color.RGBA{0x0f, 0x6e, 0x6e, 0xff}, // #0F6E6E (Editorial Deep Teal)
		accent2:         color.RGBA{0x1b, 0x70, 0x8c, 0xff}, // #1B708C (Slate Cyan)
		accent3:         color.RGBA{0xb8, 0x6b, 0x2b, 0xff}, // #B86B2B (Warm Bronze)
		headerGradStart: color.RGBA{0xff, 0xfd, 0xf9, 0xff}, // #FFFDF9
		headerGradEnd:   color.RGBA{0xf7, 0xf0, 0xe4, 0xff}, // #F7F0E4
		cardShadow:      color.RGBA{0x36, 0x2c, 0x1e, 0xff},
		cardHighlight:   color.RGBA{0xff, 0xff, 0xff, 0xd4},
		gaugeTrack:      color.RGBA{0xe7, 0xdf, 0xd1, 0xff}, // #E7DFD1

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
			bg:     color.RGBA{0xeb, 0xf7, 0xee, 0xff},
			border: color.RGBA{0xba, 0xe1, 0xc6, 0xff},
			fg:     color.RGBA{0x14, 0x63, 0x31, 0xff},
		},
		badgePartial: badgeColors{
			bg:     color.RGBA{0xfd, 0xf4, 0xe1, 0xff},
			border: color.RGBA{0xef, 0xd4, 0x99, 0xff},
			fg:     color.RGBA{0x92, 0x40, 0x0e, 0xff},
		},
		badgeRestricted: badgeColors{
			bg:     color.RGBA{0xfd, 0xf1, 0xe6, 0xff},
			border: color.RGBA{0xf5, 0xc8, 0xa5, 0xff},
			fg:     color.RGBA{0x9a, 0x34, 0x12, 0xff},
		},
		badgeRateLimited: badgeColors{
			bg:     color.RGBA{0xf1, 0xed, 0xe5, 0xff},
			border: color.RGBA{0xd8, 0xd0, 0xc2, 0xff},
			fg:     color.RGBA{0x44, 0x40, 0x3c, 0xff},
		},
		badgeTimeout: badgeColors{
			bg:     color.RGBA{0xfd, 0xee, 0xf0, 0xff},
			border: color.RGBA{0xf4, 0xc2, 0xca, 0xff},
			fg:     color.RGBA{0x9f, 0x12, 0x39, 0xff},
		},
		badgeFailure: badgeColors{
			bg:     color.RGBA{0xfb, 0xea, 0xed, 0xff},
			border: color.RGBA{0xf1, 0xb2, 0xbe, 0xff},
			fg:     color.RGBA{0x9f, 0x12, 0x39, 0xff},
		},
		badgeInfo: badgeColors{
			bg:     color.RGBA{0xea, 0xf4, 0xf8, 0xff},
			border: color.RGBA{0xb7, 0xda, 0xe6, 0xff},
			fg:     color.RGBA{0x0f, 0x5c, 0x75, 0xff},
		},
		badgeIndigo: badgeColors{
			bg:     color.RGBA{0xf0, 0xed, 0xf7, 0xff},
			border: color.RGBA{0xd2, 0xc9, 0xe6, 0xff},
			fg:     color.RGBA{0x4c, 0x3d, 0x78, 0xff},
		},
		badgeEntry: badgeColors{
			bg:     color.RGBA{0xe9, 0xf4, 0xf2, 0xff},
			border: color.RGBA{0xb6, 0xda, 0xd6, 0xff},
			fg:     color.RGBA{0x0f, 0x62, 0x62, 0xff},
		},
		badgeNeutral: badgeColors{
			bg:     color.RGBA{0xf2, 0xee, 0xe6, 0xff},
			border: color.RGBA{0xdf, 0xd8, 0xcb, 0xff},
			fg:     color.RGBA{0x54, 0x4c, 0x42, 0xff},
		},

		calloutErrorBg:     color.RGBA{0xfd, 0xee, 0xf0, 0xff},
		calloutErrorBorder: color.RGBA{0xf4, 0xc2, 0xca, 0xff},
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

func (p reportPalette) latencyBucket(ms float64) (bucket, totalBuckets int) {
	thresholds := p.grading.latencyThresholds
	if len(thresholds) < 2 {
		thresholds = defaultBaselineLatencyThresholds
	}
	totalBuckets = len(thresholds) + 1
	for i, th := range thresholds {
		if ms < float64(th) {
			return i, totalBuckets
		}
	}
	return len(thresholds), totalBuckets
}

func (p reportPalette) latencyTone(ms float64) color.RGBA {
	bucket, total := p.latencyBucket(ms)
	if len(p.grading.latencyScale) == 0 {
		switch {
		case ms < 200:
			return p.success
		case ms < 500:
			return p.partial
		default:
			return p.restricted
		}
	}
	return pickScaleColor(p.grading.latencyScale, bucket, total)
}

func (p reportPalette) speedGraded() bool {
	return p.grading.speedEnabled && len(p.grading.speedThresholds) >= 2 && len(p.grading.speedScale) > 0
}

func (p reportPalette) speedBucket(mbps float64) (bucket, totalBuckets int) {
	thresholds := p.grading.speedThresholds
	if len(thresholds) < 2 {
		thresholds = defaultPresetSpeedThresholds
	}
	totalBuckets = len(thresholds) + 1
	for i, th := range thresholds {
		if mbps < th {
			return i, totalBuckets
		}
	}
	return len(thresholds), totalBuckets
}

func (p reportPalette) speedTone(mbps float64, isUpload bool) color.RGBA {
	if !p.speedGraded() {
		if isUpload {
			return p.speedUp
		}
		return p.speedDown
	}
	bucket, total := p.speedBucket(mbps)
	return pickScaleColor(p.grading.speedScale, bucket, total)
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
			bucket, total := p.latencyBucket(m.Value)
			switch {
			case bucket == 0:
				return p.badgeSuccess.bg, p.badgeSuccess.border, p.badgeSuccess.fg
			case bucket >= total-1:
				return p.badgeRestricted.bg, p.badgeRestricted.border, p.badgeRestricted.fg
			default:
				return p.badgePartial.bg, p.badgePartial.border, p.badgePartial.fg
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
