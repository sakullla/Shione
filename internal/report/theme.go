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

// heatCell holds calibrated full-cell heatmap colors for latency/speed grading
// and per-second speed heatmap bars, guaranteeing >= 4.5:1 fg/bg contrast.
type heatCell struct {
	bg     color.RGBA
	fg     color.RGBA
	bar    color.RGBA
	barTop color.RGBA
}

// reportPalette holds all theme-specific surface, border, typography, gradient,
// elevation, accent, and semantic badge colors so rendering has zero mutable
// package globals.
type reportPalette struct {
	theme string
	dark  bool
	style string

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
	gridH        color.RGBA // Crisp 1px horizontal table gridline
	gridV        color.RGBA // Crisp 1px vertical table gridline
	headerBg     color.RGBA // Table column header fill
	footerBg     color.RGBA // Structured 2-line metadata footer strip fill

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
	badgeDNSUnlock   badgeColors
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
	style             string
	latencyColor      string
	speedColor        string
	scaleTiers        int
	latencyThresholds []int
	speedThresholds   []float64
	latencyScale      []color.RGBA
	speedScale        []color.RGBA
	lossScale         []color.RGBA
	rateScale         []color.RGBA
	latencyCells      []heatCell
	speedCells        []heatCell
	lossCells         []heatCell
	tintCells         bool
	speedEnabled      bool
}

var (
	defaultBaselineLatencyThresholds = DefaultLatencyThresholds7
	defaultPresetLatencyThresholds   = DefaultLatencyThresholds7
	defaultPresetSpeedThresholds     = DefaultSpeedThresholds7
)

func paletteFor(theme string) reportPalette {
	t := model.NormalizeReportTheme(theme)
	var p reportPalette
	switch t {
	case model.ReportThemeDark:
		p = darkPalette()
	case model.ReportThemeOcean:
		p = oceanPalette()
	case model.ReportThemePaper:
		p = paperPalette()
	default:
		p = lightPalette()
	}
	return p.withColorScaleSpec(ColorScaleSpec{
		Theme:      t,
		Style:      model.ReportStyleModern,
		Preset:     model.ColorPresetDefault,
		ScaleTiers: model.ScaleTiersStandard,
	})
}

func paletteForOptions(opts Options) reportPalette {
	t := model.NormalizeReportTheme(opts.effectiveTheme())
	var p reportPalette
	switch t {
	case model.ReportThemeDark:
		p = darkPalette()
	case model.ReportThemeOcean:
		p = oceanPalette()
	case model.ReportThemePaper:
		p = paperPalette()
	default:
		p = lightPalette()
	}
	return p.withColorScaleSpec(ColorScaleSpec{
		Theme:             t,
		Style:             opts.effectiveStyle(),
		Preset:            opts.effectiveColorPreset(),
		LatencyColor:      opts.effectiveLatencyColor(),
		SpeedColor:        opts.effectiveSpeedColor(),
		ScaleTiers:        opts.effectiveScaleTiers(),
		LatencyThresholds: opts.effectiveLatencyThresholds(),
		SpeedThresholds:   opts.effectiveSpeedThresholds(),
	})
}

func (p reportPalette) withColorGrading(preset string, customLatency []int, customSpeed []float64) reportPalette {
	style := p.style
	if style == "" {
		style = model.ReportStyleModern
	}
	return p.withStyleAndGrading(style, preset, customLatency, customSpeed)
}

func (p reportPalette) withStyleAndGrading(style, preset string, customLatency []int, customSpeed []float64) reportPalette {
	theme := p.theme
	if theme == "" {
		if p.dark {
			theme = model.ReportThemeDark
		} else {
			theme = model.ReportThemeLight
		}
	}
	return p.withColorScaleSpec(ColorScaleSpec{
		Theme:             theme,
		Style:             style,
		Preset:            preset,
		ScaleTiers:        model.ScaleTiersStandard,
		LatencyThresholds: customLatency,
		SpeedThresholds:   customSpeed,
	})
}

func (p reportPalette) withColorScaleSpec(spec ColorScaleSpec) reportPalette {
	if spec.Theme == "" {
		if p.theme != "" {
			spec.Theme = p.theme
		} else if p.dark {
			spec.Theme = model.ReportThemeDark
		} else {
			spec.Theme = model.ReportThemeLight
		}
	}
	resolved := ResolveColorScales(spec)
	p.theme = resolved.Theme
	p.style = resolved.Style

	// Style-aware gridlines, header, and footer chrome tokens.
	switch resolved.Style {
	case model.ReportStyleClassic:
		if p.dark {
			p.gridH = p.borderStrong
			p.gridV = p.borderStrong
			p.headerBg = blendRGBA(p.surfaceSubtle, p.borderStrong, 0.22)
			p.footerBg = p.surfaceSubtle
		} else {
			p.gridH = color.RGBA{0xd0, 0xd7, 0xe2, 0xff}
			p.gridV = color.RGBA{0xd0, 0xd7, 0xe2, 0xff}
			if p.theme == model.ReportThemePaper {
				p.gridH = p.borderStrong
				p.gridV = p.borderStrong
			}
			p.headerBg = blendRGBA(p.surfaceSubtle, p.border, 0.35)
			p.footerBg = blendRGBA(p.surfaceSubtle, p.border, 0.22)
		}
	case model.ReportStyleMinimal:
		p.gridH = p.rule
		p.gridV = blendRGBA(p.surface, p.rule, 0.65)
		p.headerBg = p.surfaceSubtle
		p.footerBg = p.paper
	default: // modern
		p.gridH = blendRGBA(p.border, p.borderStrong, 0.25)
		p.gridV = p.border
		p.headerBg = p.surfaceSubtle
		p.footerBg = p.surface
	}

	g := colorGrading{
		preset:            resolved.Preset,
		style:             resolved.Style,
		latencyColor:      resolved.LatencyColor,
		speedColor:        resolved.SpeedColor,
		scaleTiers:        resolved.ScaleTiers,
		latencyThresholds: resolved.LatencyThresholds,
		speedThresholds:   resolved.SpeedThresholds,
		latencyCells:      resolved.LatencyCells,
		speedCells:        resolved.SpeedCells,
		lossCells:         resolved.LossCells,
		rateScale:         resolved.RateTones,
		tintCells:         resolved.TintCells,
		speedEnabled:      true,
	}
	g.latencyScale = make([]color.RGBA, len(g.latencyCells))
	for i, c := range g.latencyCells {
		g.latencyScale[i] = c.fg
	}
	g.speedScale = make([]color.RGBA, len(g.speedCells))
	for i, c := range g.speedCells {
		g.speedScale[i] = c.fg
	}
	g.lossScale = make([]color.RGBA, len(g.lossCells))
	for i, c := range g.lossCells {
		g.lossScale[i] = c.fg
	}
	p.grading = g
	return p
}

func pickHeatCell(cells []heatCell, bucket, totalBuckets int) heatCell {
	if len(cells) == 0 {
		return heatCell{
			bg:     color.RGBA{0xf1, 0xf5, 0xf9, 0xff},
			fg:     color.RGBA{0x33, 0x41, 0x55, 0xff},
			bar:    color.RGBA{0x64, 0x74, 0x8b, 0xff},
			barTop: color.RGBA{0x47, 0x55, 0x69, 0xff},
		}
	}
	if totalBuckets <= 1 || bucket <= 0 {
		return cells[0]
	}
	if bucket >= totalBuckets-1 {
		return cells[len(cells)-1]
	}
	idx := (bucket*(len(cells)-1) + (totalBuckets-1)/2) / (totalBuckets - 1)
	if idx < 0 {
		idx = 0
	}
	if idx >= len(cells) {
		idx = len(cells) - 1
	}
	return cells[idx]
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

// lightPalette implements the default "晨雾白 · Alabaster Mist" theme aligned with
// the Shione precision editorial telemetry design system.
func lightPalette() reportPalette {
	return reportPalette{
		theme: model.ReportThemeLight,
		dark:  false,

		paper:         color.RGBA{0xf5, 0xf7, 0xfa, 0xff}, // #F5F7FA (Alabaster Mist canvas)
		surface:       color.RGBA{0xff, 0xff, 0xff, 0xff}, // #FFFFFF
		surfaceSubtle: color.RGBA{0xf8, 0xfa, 0xfc, 0xff}, // #F8FAFC
		rowStripe:     color.RGBA{0xfa, 0xfb, 0xfc, 0xff}, // #FAFBFC
		plotBg:        color.RGBA{0xf8, 0xfa, 0xfc, 0xff}, // #F8FAFC
		entryAlt0:     color.RGBA{0xf5, 0xf7, 0xfa, 0xff}, // #F5F7FA (Calm neutral, no cyan wash)
		entryAlt1:     color.RGBA{0xf8, 0xfa, 0xfc, 0xff}, // #F8FAFC

		rule:         color.RGBA{0xee, 0xf2, 0xf6, 0xff}, // #EEF2F6 (1px crisp inner hairline)
		border:       color.RGBA{0xe2, 0xe8, 0xf0, 0xff}, // #E2E8F0 (1px neutral hairline border)
		borderStrong: color.RGBA{0xcb, 0xd5, 0xe1, 0xff}, // #CBD5E1

		ink:          color.RGBA{0x0b, 0x12, 0x20, 0xff}, // #0B1220
		inkSecondary: color.RGBA{0x36, 0x41, 0x52, 0xff}, // #364152
		muted:        color.RGBA{0x47, 0x55, 0x69, 0xff}, // #475569 (>= 6.5:1 on paper/surface)
		subtle:       color.RGBA{0x5b, 0x67, 0x77, 0xff}, // #5B6777 (>= 5.2:1 on paper/surface/headerBg)

		accent:          color.RGBA{0x0f, 0x6e, 0x82, 0xff}, // #0F6E82 (Shione Editorial Teal-Blue)
		accent2:         color.RGBA{0x1d, 0x6f, 0xa5, 0xff}, // #1D6FA5 (Slate Ocean)
		accent3:         color.RGBA{0x0f, 0x76, 0x6e, 0xff}, // #0F766E (Deep Seafoam)
		headerGradStart: color.RGBA{0xff, 0xff, 0xff, 0xff}, // #FFFFFF
		headerGradEnd:   color.RGBA{0xf5, 0xf8, 0xfb, 0xff}, // #F5F8FB
		cardShadow:      color.RGBA{0x09, 0x11, 0x1f, 0xff},
		cardHighlight:   color.RGBA{0xff, 0xff, 0xff, 0xd4},
		gaugeTrack:      color.RGBA{0xe6, 0xed, 0xf3, 0xff}, // #E6EDF3

		speedDown:    color.RGBA{0x02, 0x84, 0xc7, 0xff}, // #0284C7 (Sky)
		speedDownEnd: color.RGBA{0x06, 0xb6, 0xd4, 0xff}, // #06B6D4 (Cyan)
		speedUp:      color.RGBA{0x4f, 0x46, 0xe5, 0xff}, // #4F46E5 (Indigo)
		speedUpEnd:   color.RGBA{0x7c, 0x3a, 0xed, 0xff}, // #7C3AED (Violet)

		flowPalette: []color.RGBA{
			{0x0f, 0x6e, 0x82, 0xff}, // Editorial Teal-Blue
			{0x4f, 0x46, 0xe5, 0xff}, // Royal Indigo
			{0xd9, 0x77, 0x06, 0xff}, // Warm Amber
			{0x05, 0x96, 0x69, 0xff}, // Emerald
			{0x1d, 0x6f, 0xa5, 0xff}, // Slate Ocean
			{0x93, 0x33, 0xea, 0xff}, // Orchid
			{0xea, 0x58, 0x0c, 0xff}, // Tangerine
			{0xe1, 0x1d, 0x48, 0xff}, // Rose
		},

		success:    color.RGBA{0x05, 0x96, 0x69, 0xff}, // #059669 (Emerald)
		partial:    color.RGBA{0xd9, 0x77, 0x06, 0xff}, // #D97706 (Amber)
		restricted: color.RGBA{0xc2, 0x41, 0x0c, 0xff}, // #C2410C (Terracotta)
		rateLimit:  color.RGBA{0x47, 0x55, 0x69, 0xff}, // #475569 (Slate)
		failure:    color.RGBA{0xe1, 0x1d, 0x48, 0xff}, // #E11D48 (Rose)

		badgeSuccess: badgeColors{
			bg:     color.RGBA{0xed, 0xf8, 0xf2, 0xff}, // #EDF8F2
			border: color.RGBA{0xbf, 0xe8, 0xd2, 0xff}, // #BFE8D2
			fg:     color.RGBA{0x0a, 0x66, 0x4a, 0xff}, // #0A664A
		},
		badgeDNSUnlock: badgeColors{
			bg:     color.RGBA{0xee, 0xf6, 0xfa, 0xff}, // #EEF6FA (Glacial teal-sky)
			border: color.RGBA{0xc4, 0xe0, 0xec, 0xff}, // #C4E0EC
			fg:     color.RGBA{0x0e, 0x5b, 0x78, 0xff}, // #0E5B78
		},
		badgePartial: badgeColors{
			bg:     color.RGBA{0xfc, 0xf7, 0xeb, 0xff}, // #FCF7EB
			border: color.RGBA{0xef, 0xe0, 0xb8, 0xff}, // #EFE0B8
			fg:     color.RGBA{0x8f, 0x4e, 0x08, 0xff}, // #8F4E08
		},
		badgeRestricted: badgeColors{
			bg:     color.RGBA{0xfa, 0xf3, 0xec, 0xff}, // #FAF3EC (Calm terracotta-sand)
			border: color.RGBA{0xee, 0xd3, 0xbc, 0xff}, // #EED3BC
			fg:     color.RGBA{0x9a, 0x41, 0x17, 0xff}, // #9A4117
		},
		badgeRateLimited: badgeColors{
			bg:     color.RGBA{0xf3, 0xf5, 0xf8, 0xff}, // #F3F5F8
			border: color.RGBA{0xd7, 0xdf, 0xe8, 0xff}, // #D7DFE8
			fg:     color.RGBA{0x47, 0x55, 0x69, 0xff}, // #475569
		},
		badgeTimeout: badgeColors{
			bg:     color.RGBA{0xfc, 0xf2, 0xf4, 0xff}, // #FCF2F4
			border: color.RGBA{0xf2, 0xcd, 0xd4, 0xff}, // #F2CDD4
			fg:     color.RGBA{0xa8, 0x18, 0x3d, 0xff}, // #A8183D
		},
		badgeFailure: badgeColors{
			bg:     color.RGBA{0xfa, 0xec, 0xf0, 0xff}, // #FAECF0
			border: color.RGBA{0xee, 0xb8, 0xc4, 0xff}, // #EEB8C4
			fg:     color.RGBA{0x9f, 0x12, 0x39, 0xff}, // #9F1239
		},
		badgeInfo: badgeColors{
			bg:     color.RGBA{0xee, 0xf7, 0xfc, 0xff}, // #EEF7FC
			border: color.RGBA{0xc2, 0xe1, 0xf4, 0xff}, // #C2E1F4
			fg:     color.RGBA{0x0b, 0x63, 0x92, 0xff}, // #0B6392
		},
		badgeIndigo: badgeColors{
			bg:     color.RGBA{0xf0, 0xf2, 0xfc, 0xff}, // #F0F2FC
			border: color.RGBA{0xd0, 0xd7, 0xf8, 0xff}, // #D0D7F8
			fg:     color.RGBA{0x43, 0x38, 0xca, 0xff}, // #4338CA
		},
		badgeEntry: badgeColors{
			bg:     color.RGBA{0xef, 0xf6, 0xf8, 0xff}, // #EFF6F8
			border: color.RGBA{0xcc, 0xe1, 0xe8, 0xff}, // #CCE1E8
			fg:     color.RGBA{0x0f, 0x5b, 0x6e, 0xff}, // #0F5B6E
		},
		badgeNeutral: badgeColors{
			bg:     color.RGBA{0xf4, 0xf6, 0xf9, 0xff}, // #F4F6F9
			border: color.RGBA{0xe2, 0xe8, 0xf0, 0xff}, // #E2E8F0
			fg:     color.RGBA{0x47, 0x55, 0x69, 0xff}, // #475569
		},

		calloutErrorBg:     color.RGBA{0xfd, 0xf7, 0xf7, 0xff}, // #FDF7F7
		calloutErrorBorder: color.RGBA{0xf2, 0xd5, 0xda, 0xff}, // #F2D5DA
		calloutErrorInk:    color.RGBA{0x47, 0x33, 0x39, 0xff}, // #473339 (Calm charcoal-rose body)
		calloutErrorTitle:  color.RGBA{0x9f, 0x12, 0x39, 0xff}, // #9F1239

		flagBorder: color.RGBA{0x0c, 0x13, 0x22, 62}, // rgba(12, 19, 34, 0.24)
	}
}

// darkPalette implements the "暗夜深蓝 · Obsidian Slate" theme aligned with Web dark tokens.
func darkPalette() reportPalette {
	return reportPalette{
		theme: model.ReportThemeDark,
		dark:  true,

		paper:         color.RGBA{0x09, 0x0e, 0x17, 0xff}, // #090E17 (Obsidian Slate canvas)
		surface:       color.RGBA{0x10, 0x17, 0x24, 0xff}, // #101724 (Elevated card)
		surfaceSubtle: color.RGBA{0x15, 0x1e, 0x2e, 0xff}, // #151E2E
		rowStripe:     color.RGBA{0x12, 0x1a, 0x29, 0xff}, // #121A29
		plotBg:        color.RGBA{0x0c, 0x12, 0x1d, 0xff}, // #0C121D
		entryAlt0:     color.RGBA{0x14, 0x1d, 0x2d, 0xff}, // #141D2D
		entryAlt1:     color.RGBA{0x16, 0x20, 0x30, 0xff}, // #162030

		rule:         color.RGBA{0x1b, 0x25, 0x36, 0xff}, // #1B2536 (1px dark hairline)
		border:       color.RGBA{0x24, 0x30, 0x45, 0xff}, // #243045 (1px crisp card border)
		borderStrong: color.RGBA{0x34, 0x45, 0x61, 0xff}, // #344561

		ink:          color.RGBA{0xf3, 0xf6, 0xfa, 0xff}, // #F3F6FA
		inkSecondary: color.RGBA{0xcf, 0xd8, 0xe3, 0xff}, // #CFD8E3
		muted:        color.RGBA{0x9f, 0xb0, 0xc6, 0xff}, // #9FB0C6
		subtle:       color.RGBA{0x8e, 0xa0, 0xb6, 0xff}, // #8EA0B6 (>= 5.0:1 on dark classic headerBg)

		accent:          color.RGBA{0x38, 0xbd, 0xf8, 0xff}, // #38BDF8 (Bright Tidal Sky)
		accent2:         color.RGBA{0x2d, 0xd4, 0xbf, 0xff}, // #2DD4BF (Bioluminescent Teal)
		accent3:         color.RGBA{0x81, 0x8c, 0xf8, 0xff}, // #818CF8 (Soft Indigo)
		headerGradStart: color.RGBA{0x10, 0x17, 0x24, 0xff}, // #101724
		headerGradEnd:   color.RGBA{0x14, 0x23, 0x38, 0xff}, // #142338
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
			bg:     color.RGBA{0x0b, 0x29, 0x22, 0xff}, // #0B2922
			border: color.RGBA{0x16, 0x52, 0x42, 0xff}, // #165242
			fg:     color.RGBA{0x6e, 0xe7, 0xb7, 0xff}, // #6EE7B7
		},
		badgeDNSUnlock: badgeColors{
			bg:     color.RGBA{0x0d, 0x25, 0x36, 0xff}, // #0D2536
			border: color.RGBA{0x1b, 0x4d, 0x6b, 0xff}, // #1B4D6B
			fg:     color.RGBA{0x7d, 0xd3, 0xfc, 0xff}, // #7DD3FC
		},
		badgePartial: badgeColors{
			bg:     color.RGBA{0x2a, 0x20, 0x0c, 0xff}, // #2A200C
			border: color.RGBA{0x59, 0x41, 0x12, 0xff}, // #594112
			fg:     color.RGBA{0xfc, 0xd3, 0x4d, 0xff}, // #FCD34D
		},
		badgeRestricted: badgeColors{
			bg:     color.RGBA{0x2c, 0x19, 0x10, 0xff}, // #2C1910
			border: color.RGBA{0x5e, 0x32, 0x19, 0xff}, // #5E3219
			fg:     color.RGBA{0xfd, 0xba, 0x74, 0xff}, // #FDBA74
		},
		badgeRateLimited: badgeColors{
			bg:     color.RGBA{0x16, 0x22, 0x35, 0xff}, // #162235
			border: color.RGBA{0x2a, 0x41, 0x5e, 0xff}, // #2A415E
			fg:     color.RGBA{0x93, 0xc5, 0xfd, 0xff}, // #93C5FD
		},
		badgeTimeout: badgeColors{
			bg:     color.RGBA{0x2b, 0x13, 0x1d, 0xff}, // #2B131D
			border: color.RGBA{0x5b, 0x23, 0x36, 0xff}, // #5B2336
			fg:     color.RGBA{0xfd, 0xa4, 0xaf, 0xff}, // #FDA4AF
		},
		badgeFailure: badgeColors{
			bg:     color.RGBA{0x30, 0x11, 0x1b, 0xff}, // #30111B
			border: color.RGBA{0x63, 0x20, 0x33, 0xff}, // #632033
			fg:     color.RGBA{0xfb, 0x71, 0x85, 0xff}, // #FB7185
		},
		badgeInfo: badgeColors{
			bg:     color.RGBA{0x0d, 0x25, 0x37, 0xff}, // #0D2537
			border: color.RGBA{0x15, 0x53, 0x7a, 0xff}, // #15537A
			fg:     color.RGBA{0x7d, 0xd3, 0xfc, 0xff}, // #7DD3FC
		},
		badgeIndigo: badgeColors{
			bg:     color.RGBA{0x19, 0x1d, 0x3f, 0xff}, // #191D3F
			border: color.RGBA{0x3b, 0x38, 0x92, 0xff}, // #3B3892
			fg:     color.RGBA{0xc7, 0xd2, 0xfe, 0xff}, // #C7D2FE
		},
		badgeEntry: badgeColors{
			bg:     color.RGBA{0x0e, 0x26, 0x36, 0xff}, // #0E2636
			border: color.RGBA{0x1d, 0x4b, 0x63, 0xff}, // #1D4B63
			fg:     color.RGBA{0x7d, 0xd3, 0xfc, 0xff}, // #7DD3FC
		},
		badgeNeutral: badgeColors{
			bg:     color.RGBA{0x16, 0x20, 0x31, 0xff}, // #162031
			border: color.RGBA{0x28, 0x37, 0x4f, 0xff}, // #28374F
			fg:     color.RGBA{0x9f, 0xb0, 0xc6, 0xff}, // #9FB0C6
		},

		calloutErrorBg:     color.RGBA{0x1b, 0x12, 0x18, 0xff}, // #1B1218
		calloutErrorBorder: color.RGBA{0x4a, 0x23, 0x30, 0xff}, // #4A2330
		calloutErrorInk:    color.RGBA{0xdf, 0xc7, 0xce, 0xff}, // #DFC7CE
		calloutErrorTitle:  color.RGBA{0xfb, 0x71, 0x85, 0xff}, // #FB7185

		flagBorder: color.RGBA{0xff, 0xff, 0xff, 58}, // rgba(255, 255, 255, 0.23)
	}
}

// oceanPalette implements the "潮汐青 · Pelagic Slate-Teal" deep oceanic teal-glass theme.
func oceanPalette() reportPalette {
	return reportPalette{
		theme: model.ReportThemeOcean,
		dark:  true,

		paper:         color.RGBA{0x06, 0x13, 0x1a, 0xff}, // #06131A (Pelagic Slate-Teal canvas)
		surface:       color.RGBA{0x0b, 0x1d, 0x27, 0xff}, // #0B1D27 (Ocean Glass Card)
		surfaceSubtle: color.RGBA{0x10, 0x26, 0x33, 0xff}, // #102633
		rowStripe:     color.RGBA{0x0d, 0x21, 0x2d, 0xff}, // #0D212D
		plotBg:        color.RGBA{0x08, 0x17, 0x20, 0xff}, // #081720
		entryAlt0:     color.RGBA{0x0f, 0x27, 0x35, 0xff}, // #0F2735
		entryAlt1:     color.RGBA{0x11, 0x2b, 0x3a, 0xff}, // #112B3A

		rule:         color.RGBA{0x14, 0x31, 0x40, 0xff}, // #143140
		border:       color.RGBA{0x1b, 0x3f, 0x52, 0xff}, // #1B3F52
		borderStrong: color.RGBA{0x29, 0x58, 0x70, 0xff}, // #295870

		ink:          color.RGBA{0xf0, 0xfd, 0xfe, 0xff}, // #F0FDFE (Ice Cyan White)
		inkSecondary: color.RGBA{0xc2, 0xea, 0xfb, 0xff}, // #C2EAFB
		muted:        color.RGBA{0x97, 0xc6, 0xd9, 0xff}, // #97C6D9
		subtle:       color.RGBA{0x80, 0xb0, 0xc5, 0xff}, // #80B0C5 (>= 5.2:1 on ocean classic headerBg)

		accent:          color.RGBA{0x2d, 0xd4, 0xbf, 0xff}, // #2DD4BF (Seafoam Tide)
		accent2:         color.RGBA{0x22, 0xd3, 0xee, 0xff}, // #22D3EE (Crystal Cyan)
		accent3:         color.RGBA{0x38, 0xbd, 0xf8, 0xff}, // #38BDF8 (Deep Sky)
		headerGradStart: color.RGBA{0x0b, 0x1d, 0x27, 0xff}, // #0B1D27
		headerGradEnd:   color.RGBA{0x0f, 0x32, 0x42, 0xff}, // #0F3242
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
			bg:     color.RGBA{0x0a, 0x2e, 0x2a, 0xff}, // #0A2E2A
			border: color.RGBA{0x15, 0x5a, 0x4e, 0xff}, // #155A4E
			fg:     color.RGBA{0x6e, 0xe7, 0xb7, 0xff}, // #6EE7B7
		},
		badgeDNSUnlock: badgeColors{
			bg:     color.RGBA{0x0a, 0x2c, 0x3b, 0xff}, // #0A2C3B
			border: color.RGBA{0x17, 0x59, 0x73, 0xff}, // #175973
			fg:     color.RGBA{0x67, 0xe8, 0xf9, 0xff}, // #67E8F9
		},
		badgePartial: badgeColors{
			bg:     color.RGBA{0x2a, 0x22, 0x0c, 0xff}, // #2A220C
			border: color.RGBA{0x5a, 0x46, 0x14, 0xff}, // #5A4614
			fg:     color.RGBA{0xfd, 0xe0, 0x47, 0xff}, // #FDE047
		},
		badgeRestricted: badgeColors{
			bg:     color.RGBA{0x2e, 0x1b, 0x12, 0xff}, // #2E1B12
			border: color.RGBA{0x60, 0x35, 0x1b, 0xff}, // #60351B
			fg:     color.RGBA{0xfd, 0xba, 0x74, 0xff}, // #FDBA74
		},
		badgeRateLimited: badgeColors{
			bg:     color.RGBA{0x0e, 0x29, 0x3a, 0xff}, // #0E293A
			border: color.RGBA{0x1e, 0x4d, 0x68, 0xff}, // #1E4D68
			fg:     color.RGBA{0x7d, 0xd3, 0xfc, 0xff}, // #7DD3FC
		},
		badgeTimeout: badgeColors{
			bg:     color.RGBA{0x2c, 0x14, 0x20, 0xff}, // #2C1420
			border: color.RGBA{0x5e, 0x25, 0x3b, 0xff}, // #5E253B
			fg:     color.RGBA{0xfd, 0xa4, 0xaf, 0xff}, // #FDA4AF
		},
		badgeFailure: badgeColors{
			bg:     color.RGBA{0x31, 0x12, 0x1e, 0xff}, // #31121E
			border: color.RGBA{0x65, 0x22, 0x36, 0xff}, // #652236
			fg:     color.RGBA{0xfb, 0x71, 0x85, 0xff}, // #FB7185
		},
		badgeInfo: badgeColors{
			bg:     color.RGBA{0x0a, 0x2d, 0x3e, 0xff}, // #0A2D3E
			border: color.RGBA{0x14, 0x63, 0x7c, 0xff}, // #14637C
			fg:     color.RGBA{0x67, 0xe8, 0xf9, 0xff}, // #67E8F9
		},
		badgeIndigo: badgeColors{
			bg:     color.RGBA{0x16, 0x22, 0x43, 0xff}, // #162243
			border: color.RGBA{0x37, 0x4b, 0x94, 0xff}, // #374B94
			fg:     color.RGBA{0xc7, 0xd2, 0xfe, 0xff}, // #C7D2FE
		},
		badgeEntry: badgeColors{
			bg:     color.RGBA{0x0b, 0x2e, 0x38, 0xff}, // #0B2E38
			border: color.RGBA{0x18, 0x5e, 0x6b, 0xff}, // #185E6B
			fg:     color.RGBA{0x5e, 0xea, 0xd4, 0xff}, // #5EEAD4
		},
		badgeNeutral: badgeColors{
			bg:     color.RGBA{0x0f, 0x27, 0x35, 0xff}, // #0F2735
			border: color.RGBA{0x1f, 0x46, 0x5b, 0xff}, // #1F465B
			fg:     color.RGBA{0x97, 0xc6, 0xd9, 0xff}, // #97C6D9
		},

		calloutErrorBg:     color.RGBA{0x1b, 0x14, 0x1c, 0xff}, // #1B141C
		calloutErrorBorder: color.RGBA{0x4d, 0x24, 0x34, 0xff}, // #4D2434
		calloutErrorInk:    color.RGBA{0xdc, 0xc6, 0xce, 0xff}, // #DCC6CE
		calloutErrorTitle:  color.RGBA{0xfb, 0x71, 0x85, 0xff}, // #FB7185

		flagBorder: color.RGBA{0xcc, 0xfb, 0xf1, 62}, // rgba(204, 251, 241, 0.24)
	}
}

// paperPalette implements the "暖纸白 · Warm Editorial" warm print-magazine theme.
func paperPalette() reportPalette {
	return reportPalette{
		theme: model.ReportThemePaper,
		dark:  false,

		paper:         color.RGBA{0xf4, 0xf0, 0xe8, 0xff}, // #F4F0E8 (Warm Linen)
		surface:       color.RGBA{0xff, 0xfd, 0xf9, 0xff}, // #FFFDF9 (Warm Ivory Sheet)
		surfaceSubtle: color.RGBA{0xf6, 0xf2, 0xea, 0xff}, // #F6F2EA
		rowStripe:     color.RGBA{0xfa, 0xf7, 0xf1, 0xff}, // #FAF7F1
		plotBg:        color.RGBA{0xf9, 0xf6, 0xf0, 0xff}, // #F9F6F0
		entryAlt0:     color.RGBA{0xf5, 0xf1, 0xe9, 0xff}, // #F5F1E9 (Calm warm neutral)
		entryAlt1:     color.RGBA{0xf1, 0xec, 0xe2, 0xff}, // #F1ECE2

		rule:         color.RGBA{0xec, 0xe6, 0xdc, 0xff}, // #ECE6DC
		border:       color.RGBA{0xe2, 0xda, 0xcd, 0xff}, // #E2DACD
		borderStrong: color.RGBA{0xcb, 0xc1, 0xb0, 0xff}, // #CBC1B0

		ink:          color.RGBA{0x1c, 0x19, 0x16, 0xff}, // #1C1916 (Warm Charcoal)
		inkSecondary: color.RGBA{0x42, 0x3c, 0x34, 0xff}, // #423C34
		muted:        color.RGBA{0x54, 0x4c, 0x42, 0xff}, // #544C42
		subtle:       color.RGBA{0x63, 0x5b, 0x50, 0xff}, // #635B50

		accent:          color.RGBA{0x0f, 0x6b, 0x6b, 0xff}, // #0F6B6B (Editorial Deep Teal)
		accent2:         color.RGBA{0x1d, 0x6b, 0x85, 0xff}, // #1D6B85 (Slate Cyan)
		accent3:         color.RGBA{0xa8, 0x64, 0x2a, 0xff}, // #A8642A (Warm Bronze)
		headerGradStart: color.RGBA{0xff, 0xfd, 0xf9, 0xff}, // #FFFDF9
		headerGradEnd:   color.RGBA{0xf7, 0xf1, 0xe7, 0xff}, // #F7F1E7
		cardShadow:      color.RGBA{0x36, 0x2c, 0x1e, 0xff},
		cardHighlight:   color.RGBA{0xff, 0xff, 0xff, 0xd4},
		gaugeTrack:      color.RGBA{0xe7, 0xdf, 0xd1, 0xff}, // #E7DFD1

		speedDown:    color.RGBA{0x0f, 0x6e, 0x8c, 0xff}, // #0F6E8C
		speedDownEnd: color.RGBA{0x0d, 0x94, 0x88, 0xff}, // #0D9488
		speedUp:      color.RGBA{0x5b, 0x4b, 0x8a, 0xff}, // #5B4B8A (Editorial Plum-Indigo)
		speedUpEnd:   color.RGBA{0x7c, 0x6b, 0xa8, 0xff}, // #7C6BA8

		flowPalette: []color.RGBA{
			{0x0f, 0x6b, 0x6b, 0xff}, // Deep Teal
			{0xa8, 0x64, 0x2a, 0xff}, // Warm Bronze
			{0x1d, 0x6b, 0x85, 0xff}, // Slate Blue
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
			bg:     color.RGBA{0xee, 0xf6, 0xf0, 0xff}, // #EEF6F0
			border: color.RGBA{0xc2, 0xdf, 0xca, 0xff}, // #C2DFCA
			fg:     color.RGBA{0x14, 0x61, 0x31, 0xff}, // #146131
		},
		badgeDNSUnlock: badgeColors{
			bg:     color.RGBA{0xed, 0xf4, 0xf7, 0xff}, // #EDF4F7
			border: color.RGBA{0xc0, 0xda, 0xe4, 0xff}, // #C0DAE4
			fg:     color.RGBA{0x11, 0x5a, 0x72, 0xff}, // #115A72
		},
		badgePartial: badgeColors{
			bg:     color.RGBA{0xfb, 0xf4, 0xe5, 0xff}, // #FBF4E5
			border: color.RGBA{0xec, 0xd6, 0xa4, 0xff}, // #ECD6A4
			fg:     color.RGBA{0x8c, 0x47, 0x0a, 0xff}, // #8C470A
		},
		badgeRestricted: badgeColors{
			bg:     color.RGBA{0xfa, 0xf0, 0xe6, 0xff}, // #FAF0E6
			border: color.RGBA{0xef, 0xcb, 0xb0, 0xff}, // #EFCBB0
			fg:     color.RGBA{0x94, 0x39, 0x14, 0xff}, // #943914
		},
		badgeRateLimited: badgeColors{
			bg:     color.RGBA{0xf1, 0xed, 0xe5, 0xff}, // #F1EDE5
			border: color.RGBA{0xd8, 0xd0, 0xc2, 0xff}, // #D8D0C2
			fg:     color.RGBA{0x44, 0x40, 0x3c, 0xff}, // #44403C
		},
		badgeTimeout: badgeColors{
			bg:     color.RGBA{0xfb, 0xf0, 0xf2, 0xff}, // #FBF0F2
			border: color.RGBA{0xef, 0xc4, 0xcc, 0xff}, // #EFC4CC
			fg:     color.RGBA{0x9f, 0x15, 0x39, 0xff}, // #9F1539
		},
		badgeFailure: badgeColors{
			bg:     color.RGBA{0xf9, 0xea, 0xee, 0xff}, // #F9EAEE
			border: color.RGBA{0xeb, 0xb2, 0xbf, 0xff}, // #EBB2BF
			fg:     color.RGBA{0x9b, 0x12, 0x37, 0xff}, // #9B1237
		},
		badgeInfo: badgeColors{
			bg:     color.RGBA{0xec, 0xf4, 0xf7, 0xff}, // #ECF4F7
			border: color.RGBA{0xbc, 0xd8, 0xe3, 0xff}, // #BCD8E3
			fg:     color.RGBA{0x0f, 0x5b, 0x73, 0xff}, // #0F5B73
		},
		badgeIndigo: badgeColors{
			bg:     color.RGBA{0xf1, 0xee, 0xf6, 0xff}, // #F1EEF6
			border: color.RGBA{0xd4, 0xcb, 0xe5, 0xff}, // #D4CBE5
			fg:     color.RGBA{0x4c, 0x3d, 0x78, 0xff}, // #4C3D78
		},
		badgeEntry: badgeColors{
			bg:     color.RGBA{0xed, 0xf4, 0xf2, 0xff}, // #EDF4F2
			border: color.RGBA{0xc2, 0xdb, 0xd6, 0xff}, // #C2DBD6
			fg:     color.RGBA{0x0f, 0x5e, 0x5e, 0xff}, // #0F5E5E
		},
		badgeNeutral: badgeColors{
			bg:     color.RGBA{0xf3, 0xef, 0xe7, 0xff}, // #F3EFE7
			border: color.RGBA{0xe2, 0xda, 0xcd, 0xff}, // #E2DACD
			fg:     color.RGBA{0x54, 0x4c, 0x42, 0xff}, // #544C42
		},

		calloutErrorBg:     color.RGBA{0xfc, 0xf6, 0xf5, 0xff}, // #FCF6F5
		calloutErrorBorder: color.RGBA{0xee, 0xd5, 0xd2, 0xff}, // #EED5D2
		calloutErrorInk:    color.RGBA{0x4a, 0x37, 0x39, 0xff}, // #4A3739
		calloutErrorTitle:  color.RGBA{0x9b, 0x1c, 0x31, 0xff}, // #9B1C31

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
	bucket := LossBucket(pct)
	if len(p.grading.lossScale) == 4 {
		return p.grading.lossScale[bucket]
	}
	switch bucket {
	case 3:
		return p.failure
	case 2:
		return p.restricted
	case 1:
		return p.partial
	default:
		return p.success
	}
}

func (p reportPalette) lossHeatCell(pct float64) heatCell {
	bucket := LossBucket(pct)
	if len(p.grading.lossCells) == 4 {
		return p.grading.lossCells[bucket]
	}
	bc := p.badgeSuccess
	bar := p.success
	switch bucket {
	case 3:
		bc = p.badgeFailure
		bar = p.failure
	case 2:
		bc = p.badgeRestricted
		bar = p.restricted
	case 1:
		bc = p.badgePartial
		bar = p.partial
	}
	return heatCell{bg: bc.bg, fg: bc.fg, bar: bar, barTop: bar}
}

func (p reportPalette) latencyBucket(ms float64) (bucket, totalBuckets int) {
	thresholds := p.grading.latencyThresholds
	if len(thresholds) < model.MinCustomThresholds {
		thresholds = defaultBaselineLatencyThresholds
	}
	return LatencyBucket(ms, thresholds), len(thresholds) + 1
}

func (p reportPalette) latencyHeatCell(ms float64) heatCell {
	bucket, total := p.latencyBucket(ms)
	if len(p.grading.latencyCells) > 0 {
		return pickHeatCell(p.grading.latencyCells, bucket, total)
	}
	fg := p.latencyTone(ms)
	return heatCell{bg: p.surface, fg: fg, bar: fg, barTop: fg}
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
	return p.grading.speedEnabled && len(p.grading.speedThresholds) >= model.MinCustomThresholds && len(p.grading.speedScale) > 0
}

func (p reportPalette) speedBucket(mbps float64) (bucket, totalBuckets int) {
	thresholds := p.grading.speedThresholds
	if len(thresholds) < model.MinCustomThresholds {
		thresholds = defaultPresetSpeedThresholds
	}
	return SpeedBucket(mbps, thresholds), len(thresholds) + 1
}

func (p reportPalette) speedHeatCell(mbps float64) heatCell {
	bucket, total := p.speedBucket(mbps)
	if len(p.grading.speedCells) > 0 {
		return pickHeatCell(p.grading.speedCells, bucket, total)
	}
	fg := p.speedTone(mbps, false)
	return heatCell{bg: p.surface, fg: fg, bar: fg, barTop: fg}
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
	bucket := RateBucket(pct)
	if len(p.grading.rateScale) == 4 {
		return p.grading.rateScale[bucket]
	}
	switch bucket {
	case 0:
		return p.badgeSuccess.fg
	case 1, 2:
		return p.badgePartial.fg
	default:
		return p.badgeFailure.fg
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
		case p.badgeDNSUnlock:
			return p.accent2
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
			switch LossBucket(m.Value) {
			case 3:
				return p.badgeFailure.bg, p.badgeFailure.border, p.badgeFailure.fg
			case 2:
				return p.badgeRestricted.bg, p.badgeRestricted.border, p.badgeRestricted.fg
			case 1:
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
		if isDNSAssistedUnlock(m) {
			return p.badgeDNSUnlock
		}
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

// isDNSAssistedUnlock reports whether a full service unlock relies on
// cross-region / DNS proxy routing (distinguished visually from native IP
// unlocks via pal.badgeDNSUnlock).
func isDNSAssistedUnlock(m model.MetricView) bool {
	if strings.EqualFold(strings.TrimSpace(m.UnlockRelation), model.UnlockRelationCrossRegion) {
		return true
	}
	for _, s := range []string{m.Summary, m.DisplayValue, m.Text, m.Reason} {
		if strings.Contains(s, "DNS?") || strings.Contains(s, "跨区/DNS") {
			return true
		}
	}
	return false
}
