package report

import (
	"fmt"
	"image/color"
	"math"

	"github.com/tideecho/tideecho/internal/model"
)

// Default threshold tables: whole integers in both MB/s and Mbps.
// Speed thresholds are stored in Mbps (1 MB/s = 8 Mbps):
//   - 7-tier standard (6 thresholds): 1, 5, 10, 25, 50, 100 MB/s -> 8, 40, 80, 200, 400, 800 Mbps
//   - 9-tier fine (8 thresholds):     1, 2, 5, 10, 25, 50, 100, 200 MB/s -> 8, 16, 40, 80, 200, 400, 800, 1600 Mbps
var (
	DefaultLatencyThresholds7 = []int{30, 60, 100, 180, 300, 500}
	DefaultLatencyThresholds9 = []int{20, 40, 70, 110, 160, 240, 350, 500}
	DefaultSpeedThresholds7   = []float64{8, 40, 80, 200, 400, 800}
	DefaultSpeedThresholds9   = []float64{8, 16, 40, 80, 200, 400, 800, 1600}
)

// DefaultLatencyThresholds returns a fresh copy of the built-in latency
// threshold table in ms for scaleTiers (7 standard or 9 fine).
func DefaultLatencyThresholds(scaleTiers int) []int {
	if model.NormalizeScaleTiers(scaleTiers) == model.ScaleTiersFine {
		return append([]int(nil), DefaultLatencyThresholds9...)
	}
	return append([]int(nil), DefaultLatencyThresholds7...)
}

// DefaultSpeedThresholds returns a fresh copy of the built-in speed threshold
// table in Mbps for scaleTiers (7 standard or 9 fine).
func DefaultSpeedThresholds(scaleTiers int) []float64 {
	if model.NormalizeScaleTiers(scaleTiers) == model.ScaleTiersFine {
		return append([]float64(nil), DefaultSpeedThresholds9...)
	}
	return append([]float64(nil), DefaultSpeedThresholds7...)
}

// ColorScaleSpec is the pure, theme/style-aware input contract shared between
// Go (internal/report/color_scales.go) and Web (web/src/lib/colorScales.ts).
type ColorScaleSpec struct {
	Theme             string
	Style             string
	Preset            string
	LatencyColor      string
	SpeedColor        string
	ScaleTiers        int
	LatencyThresholds []int
	SpeedThresholds   []float64
}

// ResolvedColorScales holds the fully resolved, contrast-verified scales for
// latency, speed, packet loss (4 tiers), and availability rate (4 tiers).
type ResolvedColorScales struct {
	Theme             string
	Style             string
	Preset            string
	LatencyColor      string
	SpeedColor        string
	ScaleTiers        int
	LatencyThresholds []int
	SpeedThresholds   []float64
	LatencyCells      []heatCell
	SpeedCells        []heatCell
	LossCells         []heatCell
	RateTones         []color.RGBA
	TintCells         bool
}

type oklch struct {
	L float64
	C float64
	H float64
}

type themeSurfaceSpec struct {
	theme      string
	dark       bool
	surface    color.RGBA
	headerBg   color.RGBA
	tintBase   color.RGBA
	tintWeight float64
}

func surfaceSpecFor(theme, style string) themeSurfaceSpec {
	t := model.NormalizeReportTheme(theme)
	s := model.NormalizeReportStyle(style)
	switch t {
	case model.ReportThemeDark:
		surface := color.RGBA{0x14, 0x24, 0x32, 0xff}
		subtle := color.RGBA{0x19, 0x2d, 0x3d, 0xff}
		borderStrong := color.RGBA{0x35, 0x53, 0x67, 0xff}
		headerBg := subtle
		if s == model.ReportStyleClassic {
			headerBg = blendRGBA(subtle, borderStrong, 0.22)
		}
		return themeSurfaceSpec{
			theme:      t,
			dark:       true,
			surface:    surface,
			headerBg:   headerBg,
			tintBase:   surface,
			tintWeight: 0,
		}
	case model.ReportThemeOcean:
		surface := color.RGBA{0x0b, 0x1d, 0x27, 0xff}
		subtle := color.RGBA{0x10, 0x26, 0x33, 0xff}
		borderStrong := color.RGBA{0x29, 0x58, 0x70, 0xff}
		headerBg := subtle
		if s == model.ReportStyleClassic {
			headerBg = blendRGBA(subtle, borderStrong, 0.22)
		}
		return themeSurfaceSpec{
			theme:      t,
			dark:       true,
			surface:    surface,
			headerBg:   headerBg,
			tintBase:   color.RGBA{0x08, 0x24, 0x32, 0xff}, // #082432 deep ocean teal
			tintWeight: 0.26,
		}
	case model.ReportThemePaper:
		surface := color.RGBA{0xff, 0xfd, 0xf9, 0xff}
		subtle := color.RGBA{0xf6, 0xf2, 0xea, 0xff}
		border := color.RGBA{0xe2, 0xda, 0xcd, 0xff}
		headerBg := subtle
		if s == model.ReportStyleClassic {
			headerBg = blendRGBA(subtle, border, 0.35)
		}
		return themeSurfaceSpec{
			theme:      t,
			dark:       false,
			surface:    surface,
			headerBg:   headerBg,
			tintBase:   color.RGBA{0xfb, 0xf6, 0xec, 0xff}, // #FBF6EC warm ivory paper
			tintWeight: 0.22,
		}
	default: // light
		surface := color.RGBA{0xff, 0xff, 0xff, 0xff}
		subtle := color.RGBA{0xf8, 0xfa, 0xfc, 0xff}
		border := color.RGBA{0xe2, 0xe8, 0xf0, 0xff}
		headerBg := subtle
		if s == model.ReportStyleClassic {
			headerBg = blendRGBA(subtle, border, 0.35)
		}
		return themeSurfaceSpec{
			theme:      model.ReportThemeLight,
			dark:       false,
			surface:    surface,
			headerBg:   headerBg,
			tintBase:   surface,
			tintWeight: 0,
		}
	}
}

// Canonical 7-stop anchor curves in OKLCH for each overall preset.
// Every curve is smoothly resampled to N = len(thresholds) + 1 (3..9 tiers).
var (
	// default latency: strictly clockwise monotonic health spectrum (Emerald -> Sprout -> Lime -> Amber -> Caramel Orange -> Crimson -> Deep Crimson).
	presetDefaultLatencyStops = []oklch{
		{L: 0.62, C: 0.145, H: 162},
		{L: 0.66, C: 0.155, H: 145},
		{L: 0.71, C: 0.160, H: 124},
		{L: 0.75, C: 0.160, H: 82},
		{L: 0.68, C: 0.175, H: 52},
		{L: 0.60, C: 0.195, H: 24},
		{L: 0.51, C: 0.195, H: 14},
	}

	// default speed: Tidal cool jewel ramp (Slate Mist -> Mint -> Emerald Teal -> Tidal Cyan -> Sky Blue -> Royal Indigo -> Starlight Violet).
	presetDefaultSpeedStops = []oklch{
		{L: 0.62, C: 0.025, H: 250},
		{L: 0.68, C: 0.115, H: 168},
		{L: 0.64, C: 0.130, H: 184},
		{L: 0.63, C: 0.145, H: 210},
		{L: 0.60, C: 0.155, H: 242},
		{L: 0.56, C: 0.175, H: 272},
		{L: 0.54, C: 0.195, H: 302},
	}

	// vivid latency: high-chroma monotonic traffic-light spectrum.
	presetVividLatencyStops = []oklch{
		{L: 0.60, C: 0.165, H: 160},
		{L: 0.64, C: 0.175, H: 142},
		{L: 0.69, C: 0.180, H: 118},
		{L: 0.73, C: 0.175, H: 80},
		{L: 0.66, C: 0.195, H: 50},
		{L: 0.58, C: 0.215, H: 24},
		{L: 0.49, C: 0.215, H: 12},
	}

	// vivid speed: calibrated classic proxy-heat flame ramp (Slate -> Ice Sky -> Emerald -> Warm Gold -> Coral Orange -> Vivid Rose-Magenta -> Orchid Magenta).
	presetVividSpeedStops = []oklch{
		{L: 0.62, C: 0.025, H: 250},
		{L: 0.64, C: 0.145, H: 234},
		{L: 0.62, C: 0.155, H: 160},
		{L: 0.74, C: 0.170, H: 86},
		{L: 0.66, C: 0.190, H: 48},
		{L: 0.57, C: 0.205, H: 345},
		{L: 0.52, C: 0.220, H: 325},
	}

	// ocean_grad latency: colorblind-friendly diverging scale (Seafoam Teal -> Lake Cyan -> Azure -> Sand Gold -> Ochre -> Terracotta Orange -> Terracotta Crimson).
	presetOceanLatencyStops = []oklch{
		{L: 0.64, C: 0.130, H: 192},
		{L: 0.63, C: 0.135, H: 218},
		{L: 0.62, C: 0.135, H: 242},
		{L: 0.74, C: 0.130, H: 90},
		{L: 0.68, C: 0.160, H: 64},
		{L: 0.60, C: 0.175, H: 40},
		{L: 0.52, C: 0.185, H: 22},
	}

	// ocean_grad speed: pure deep oceanic teal-blue monochrome ladder.
	presetOceanSpeedStops = []oklch{
		{L: 0.64, C: 0.025, H: 215},
		{L: 0.68, C: 0.095, H: 196},
		{L: 0.64, C: 0.115, H: 208},
		{L: 0.60, C: 0.135, H: 222},
		{L: 0.56, C: 0.155, H: 236},
		{L: 0.52, C: 0.170, H: 250},
		{L: 0.48, C: 0.185, H: 264},
	}

	// Packet loss 4-tier stops: 0% Emerald -> (0%, 1%] Light Lime -> (1%, 5%] Amber-Orange -> >5% Crimson Rose.
	lossTierStops = []oklch{
		{L: 0.62, C: 0.145, H: 162},
		{L: 0.71, C: 0.155, H: 124},
		{L: 0.68, C: 0.175, H: 52},
		{L: 0.56, C: 0.200, H: 18},
	}

	// Availability rate 4-tier stops: >=90% Emerald -> 70-89% Soft Lime -> 50-69% Amber Orange -> <50% Crimson Rose.
	rateTierStops = []oklch{
		{L: 0.62, C: 0.145, H: 162},
		{L: 0.70, C: 0.150, H: 126},
		{L: 0.69, C: 0.170, H: 62},
		{L: 0.56, C: 0.200, H: 18},
	}
)

// monoChipBaseColor returns the canonical sRGB base color for each monochrome
// chip identifier (7 standard chips shared across latency and speed selectors).
func monoChipBaseColor(chip string) (color.RGBA, bool) {
	switch chip {
	case model.MonoColorEmerald:
		return color.RGBA{0x10, 0xb9, 0x81, 0xff}, true // #10B981
	case model.MonoColorTeal:
		return color.RGBA{0x14, 0xb8, 0xa6, 0xff}, true // #14B8A6
	case model.MonoColorSky:
		return color.RGBA{0x02, 0x84, 0xc7, 0xff}, true // #0284C7
	case model.MonoColorViolet:
		return color.RGBA{0x93, 0x33, 0xea, 0xff}, true // #9333EA
	case model.MonoColorAmber:
		return color.RGBA{0xd9, 0x77, 0x06, 0xff}, true // #D97706
	case model.MonoColorOrange:
		return color.RGBA{0xf9, 0x73, 0x16, 0xff}, true // #F97316
	case model.MonoColorRose:
		return color.RGBA{0xe1, 0x1d, 0x48, 0xff}, true // #E11D48
	default:
		return color.RGBA{}, false
	}
}

// isPositiveLatencyChip reports whether a latency monochrome chip uses
// "low latency = rich/intense -> high latency = pale/subtle" direction.
func isPositiveLatencyChip(chip string) bool {
	return chip == model.MonoColorEmerald || chip == model.MonoColorTeal || chip == model.MonoColorSky
}

func sanitizeCustomLatencyThresholds(th []int) []int {
	if len(th) < model.MinCustomThresholds || len(th) > model.MaxCustomThresholds {
		return nil
	}
	for i, v := range th {
		if v <= 0 || v > 60000 {
			return nil
		}
		if i > 0 && v <= th[i-1] {
			return nil
		}
	}
	out := make([]int, len(th))
	copy(out, th)
	return out
}

func sanitizeCustomSpeedThresholds(th []float64) []float64 {
	if len(th) < model.MinCustomThresholds || len(th) > model.MaxCustomThresholds {
		return nil
	}
	for i, v := range th {
		if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 || v > 100000 {
			return nil
		}
		if i > 0 && v <= th[i-1] {
			return nil
		}
	}
	out := make([]float64, len(th))
	copy(out, th)
	return out
}

// ResolveColorScales computes the complete, contrast-guaranteed color scales
// for the given specification. Identical inputs always yield identical sRGB
// outputs across Go and TypeScript.
func ResolveColorScales(spec ColorScaleSpec) ResolvedColorScales {
	theme := model.NormalizeReportTheme(spec.Theme)
	style := model.NormalizeReportStyle(spec.Style)
	preset := model.NormalizeReportColorPreset(spec.Preset)
	latColor := model.NormalizeReportLatencyColor(spec.LatencyColor)
	spdColor := model.NormalizeReportSpeedColor(spec.SpeedColor)
	tiers := model.NormalizeScaleTiers(spec.ScaleTiers)

	latThresholds := sanitizeCustomLatencyThresholds(spec.LatencyThresholds)
	if len(latThresholds) == 0 {
		latThresholds = DefaultLatencyThresholds(tiers)
	}
	spdThresholds := sanitizeCustomSpeedThresholds(spec.SpeedThresholds)
	if len(spdThresholds) == 0 {
		spdThresholds = DefaultSpeedThresholds(tiers)
	}

	surf := surfaceSpecFor(theme, style)
	latCount := len(latThresholds) + 1
	spdCount := len(spdThresholds) + 1

	var latCells []heatCell
	if latColor != model.MonoColorFollow {
		latCells = buildMonoScale(latColor, latCount, "latency", preset, style, surf)
	} else {
		latCells = buildPresetScale(presetLatencyStops(preset), latCount, "latency", preset, style, surf)
	}

	var spdCells []heatCell
	if spdColor != model.MonoColorFollow {
		spdCells = buildMonoScale(spdColor, spdCount, "speed", preset, style, surf)
	} else {
		spdCells = buildPresetScale(presetSpeedStops(preset), spdCount, "speed", preset, style, surf)
	}

	lossCells := buildPresetScale(lossTierStops, len(lossTierStops), "loss", preset, style, surf)
	rateTones := buildRateTones(preset, surf)

	return ResolvedColorScales{
		Theme:             theme,
		Style:             style,
		Preset:            preset,
		LatencyColor:      latColor,
		SpeedColor:        spdColor,
		ScaleTiers:        tiers,
		LatencyThresholds: latThresholds,
		SpeedThresholds:   spdThresholds,
		LatencyCells:      latCells,
		SpeedCells:        spdCells,
		LossCells:         lossCells,
		RateTones:         rateTones,
		TintCells:         style != model.ReportStyleMinimal && preset != model.ColorPresetHighContrast,
	}
}

func presetLatencyStops(preset string) []oklch {
	switch preset {
	case model.ColorPresetVivid:
		return presetVividLatencyStops
	case model.ColorPresetOceanGrad:
		return presetOceanLatencyStops
	default: // default & high_contrast
		return presetDefaultLatencyStops
	}
}

func presetSpeedStops(preset string) []oklch {
	switch preset {
	case model.ColorPresetVivid:
		return presetVividSpeedStops
	case model.ColorPresetOceanGrad:
		return presetOceanSpeedStops
	default: // default & high_contrast
		return presetDefaultSpeedStops
	}
}

func buildPresetScale(stops []oklch, count int, kind, preset, style string, surf themeSurfaceSpec) []heatCell {
	sampled := resampleStops(stops, count)
	cells := make([]heatCell, len(sampled))
	for i, stop := range sampled {
		cells[i] = synthesizePresetCell(stop, i, len(sampled), kind, preset, style, surf)
	}
	return cells
}

func synthesizePresetCell(stop oklch, index, total int, kind, preset, style string, surf themeSurfaceSpec) heatCell {
	frac := 0.0
	if total > 1 {
		frac = float64(index) / float64(total-1)
	}
	isNeutral := stop.C < 0.04

	// Vibrant bar & ridge colors for per-second waveforms and accent dots.
	var bar, barTop color.RGBA
	if !surf.dark {
		barL := clampRange(stop.L, 0.48, 0.72)
		bar = oklchToRGBA(barL, stop.C, stop.H)
		barTop = oklchToRGBA(clampRange(barL-0.11, 0.34, 0.60), stop.C*1.05, stop.H)
	} else {
		barL := clampRange(stop.L+0.04, 0.54, 0.78)
		bar = oklchToRGBA(barL, stop.C*0.95, stop.H)
		barTop = oklchToRGBA(clampRange(barL+0.15, 0.68, 0.90), stop.C*0.85, stop.H)
	}

	// High-contrast preset: pure surface background + WCAG AAA (>= 7:1) ink across all styles.
	if preset == model.ColorPresetHighContrast {
		bg := surf.surface
		var fg color.RGBA
		if !surf.dark {
			fgC := stop.C * 0.95
			if isNeutral {
				fgC = 0.025
			}
			fg = oklchToRGBA(0.34, fgC, stop.H)
		} else {
			fgC := stop.C * 0.82
			if isNeutral {
				fgC = 0.020
			}
			fg = oklchToRGBA(0.84, fgC, stop.H)
		}
		fg = ensureFgContrastMulti(fg, []color.RGBA{bg, surf.surface, surf.headerBg}, 7.0)
		return heatCell{bg: bg, fg: fg, bar: bar, barTop: barTop}
	}

	// Modern editorial base tint & foreground ink.
	isVivid := preset == model.ColorPresetVivid
	var bg, fg color.RGBA
	if !surf.dark {
		bgL := 0.958
		bgC := math.Min(0.048, stop.C*0.28)
		fgL := 0.38
		if isVivid {
			bgL = 0.942
			bgC = math.Min(0.072, stop.C*0.42)
			fgL = 0.35
		}
		if isNeutral {
			bgL = 0.956
			bgC = 0.008
		}
		bg = oklchToRGBA(bgL, bgC, stop.H)
		if surf.tintWeight > 0 {
			bg = blendRGBA(bg, surf.tintBase, surf.tintWeight)
		}
		fgC := math.Min(0.155, stop.C*0.90)
		if isNeutral {
			fgC = 0.025
		}
		fg = oklchToRGBA(fgL, fgC, stop.H)
	} else {
		bgL := 0.230
		bgC := math.Min(0.054, stop.C*0.32)
		fgL := 0.82
		if isVivid {
			bgL = 0.250
			bgC = math.Min(0.076, stop.C*0.45)
			fgL = 0.84
		}
		if isNeutral {
			bgL = 0.222
			bgC = 0.010
		}
		bg = oklchToRGBA(bgL, bgC, stop.H)
		if surf.tintWeight > 0 {
			bg = blendRGBA(bg, surf.tintBase, surf.tintWeight)
		}
		fgC := math.Min(0.140, stop.C*0.78)
		if isNeutral {
			fgC = 0.020
		}
		fg = oklchToRGBA(fgL, fgC, stop.H)
	}

	// Ease into the ramp: leave normal readings closer to the surface
	// so outliers and high throughput carry the visual weight.
	bg = blendRGBA(surf.surface, bg, 0.42+0.58*frac)

	switch style {
	case model.ReportStyleClassic:
		if !surf.dark {
			fg = color.RGBA{0x0b, 0x12, 0x20, 0xff} // #0B1220
			alpha := 0.24 + 0.14*frac
			if kind == "speed" {
				alpha = 0.18 + 0.32*frac
			}
			bg = blendRGBA(bg, bar, alpha)
			if surf.tintWeight > 0 {
				bg = blendRGBA(bg, surf.tintBase, surf.tintWeight*0.50)
			}
			bg = ensureBgContrast(bg, fg, 4.5)
		} else {
			fg = color.RGBA{0xf8, 0xfa, 0xfc, 0xff} // #F8FAFC
			alpha := 0.24 + 0.12*frac
			if kind == "speed" {
				alpha = 0.20 + 0.18*frac
			}
			bg = blendRGBA(bg, bar, alpha)
			if surf.tintWeight > 0 {
				bg = blendRGBA(bg, surf.tintBase, surf.tintWeight*0.50)
			}
			bg = ensureBgContrast(bg, fg, 4.5)
		}
	case model.ReportStyleMinimal:
		bg = blendRGBA(surf.surface, bg, 0.18)
		fg = ensureFgContrastMulti(fg, []color.RGBA{bg, surf.surface, surf.headerBg}, 4.5)
	default: // modern
		fg = ensureFgContrastMulti(fg, []color.RGBA{bg, surf.surface, surf.headerBg}, 4.5)
	}

	return heatCell{bg: bg, fg: fg, bar: bar, barTop: barTop}
}

func buildMonoScale(chip string, count int, kind, preset, style string, surf themeSurfaceSpec) []heatCell {
	baseRGBA, ok := monoChipBaseColor(chip)
	if !ok {
		if kind == "speed" {
			return buildPresetScale(presetSpeedStops(preset), count, kind, preset, style, surf)
		}
		return buildPresetScale(presetLatencyStops(preset), count, kind, preset, style, surf)
	}
	base := rgbaToOKLCH(baseRGBA)
	reverse := kind == "latency" && isPositiveLatencyChip(chip)

	cells := make([]heatCell, count)
	for i := 0; i < count; i++ {
		frac := 0.0
		if count > 1 {
			frac = float64(i) / float64(count-1)
		}
		t := frac
		if reverse {
			t = 1.0 - frac
		}
		h := math.Mod(base.H+(t-0.5)*6.0+360.0, 360.0)

		var bar, barTop color.RGBA
		if !surf.dark {
			barL := 0.80 - 0.30*t
			barC := base.C * (0.34 + 0.56*t)
			bar = oklchToRGBA(barL, barC, h)
			barTop = oklchToRGBA(clampRange(barL-0.10, 0.32, 0.70), barC*1.05, h)
		} else {
			barL := 0.44 + 0.30*t
			barC := base.C * (0.34 + 0.56*t)
			bar = oklchToRGBA(barL, barC, h)
			barTop = oklchToRGBA(clampRange(barL+0.12, 0.56, 0.90), barC*0.92, h)
		}

		if preset == model.ColorPresetHighContrast {
			bg := surf.surface
			var fg color.RGBA
			if !surf.dark {
				fgL := 0.42 - 0.17*t
				fgC := base.C * (0.25 + 0.75*t)
				fg = oklchToRGBA(fgL, fgC, h)
			} else {
				fgL := 0.74 + 0.19*t
				fgC := base.C * (0.25 + 0.75*t)
				fg = oklchToRGBA(fgL, fgC, h)
			}
			fg = ensureFgContrastMulti(fg, []color.RGBA{bg, surf.surface, surf.headerBg}, 7.0)
			cells[i] = heatCell{bg: bg, fg: fg, bar: bar, barTop: barTop}
			continue
		}

		var bg, fg color.RGBA
		if !surf.dark {
			bgL := 0.976 - 0.064*t
			bgC := math.Min(0.064, base.C*(0.07+0.28*t))
			bg = oklchToRGBA(bgL, bgC, h)
			if surf.tintWeight > 0 {
				bg = blendRGBA(bg, surf.tintBase, surf.tintWeight*(1.0-0.35*t))
			}
			fgL := 0.44 - 0.14*t
			fgC := base.C * (0.40 + 0.62*t)
			fg = oklchToRGBA(fgL, fgC, h)
		} else {
			bgL := 0.190 + 0.090*t
			bgC := math.Min(0.068, base.C*(0.08+0.32*t))
			bg = oklchToRGBA(bgL, bgC, h)
			if surf.tintWeight > 0 {
				bg = blendRGBA(bg, surf.tintBase, surf.tintWeight*(1.0-0.35*t))
			}
			fgL := 0.75 + 0.15*t
			fgC := base.C * (0.38 + 0.58*t)
			fg = oklchToRGBA(fgL, fgC, h)
		}

		switch style {
		case model.ReportStyleClassic:
			if !surf.dark {
				fg = color.RGBA{0x0b, 0x12, 0x20, 0xff}
				bg = blendRGBA(bg, bar, 0.15+0.28*t)
				if surf.tintWeight > 0 {
					bg = blendRGBA(bg, surf.tintBase, surf.tintWeight*0.45)
				}
				bg = ensureBgContrast(bg, fg, 4.5)
			} else {
				fg = color.RGBA{0xf8, 0xfa, 0xfc, 0xff}
				bg = blendRGBA(bg, bar, 0.15+0.28*t)
				if surf.tintWeight > 0 {
					bg = blendRGBA(bg, surf.tintBase, surf.tintWeight*0.45)
				}
				bg = ensureBgContrast(bg, fg, 4.5)
			}
		case model.ReportStyleMinimal:
			bg = blendRGBA(surf.surface, bg, 0.12)
			fg = ensureFgContrastMulti(fg, []color.RGBA{bg, surf.surface, surf.headerBg}, 4.5)
		default: // modern
			fg = ensureFgContrastMulti(fg, []color.RGBA{bg, surf.surface, surf.headerBg}, 4.5)
		}

		cells[i] = heatCell{bg: bg, fg: fg, bar: bar, barTop: barTop}
	}
	return cells
}

func buildRateTones(preset string, surf themeSurfaceSpec) []color.RGBA {
	minCR := 4.5
	if preset == model.ColorPresetHighContrast {
		minCR = 7.0
	}
	tones := make([]color.RGBA, len(rateTierStops))
	bgs := []color.RGBA{surf.surface, surf.headerBg}
	for i, stop := range rateTierStops {
		var fg color.RGBA
		if !surf.dark {
			fg = oklchToRGBA(0.38, math.Min(0.155, stop.C*0.92), stop.H)
		} else {
			fg = oklchToRGBA(0.82, math.Min(0.145, stop.C*0.80), stop.H)
		}
		tones[i] = ensureFgContrastMulti(fg, bgs, minCR)
	}
	return tones
}

// LatencyBucket maps a latency measurement in ms to a deterministic tier index
// in [0, len(thresholds)]. Invalid / <= 0 values clamp to 0; +Inf / huge values
// clamp to len(thresholds).
func LatencyBucket(ms float64, thresholds []int) int {
	if len(thresholds) < model.MinCustomThresholds {
		thresholds = DefaultLatencyThresholds7
	}
	if math.IsNaN(ms) || math.IsInf(ms, -1) || ms <= 0 {
		return 0
	}
	if math.IsInf(ms, 1) {
		return len(thresholds)
	}
	for i, th := range thresholds {
		if ms < float64(th) {
			return i
		}
	}
	return len(thresholds)
}

// SpeedBucket maps a speed measurement in Mbps to a deterministic tier index
// in [0, len(thresholds)]. Invalid / <= 0 values clamp to 0; +Inf / huge values
// clamp to len(thresholds).
func SpeedBucket(mbps float64, thresholds []float64) int {
	if len(thresholds) < model.MinCustomThresholds {
		thresholds = DefaultSpeedThresholds7
	}
	if math.IsNaN(mbps) || math.IsInf(mbps, -1) || mbps <= 0 {
		return 0
	}
	if math.IsInf(mbps, 1) {
		return len(thresholds)
	}
	for i, th := range thresholds {
		if mbps < th {
			return i
		}
	}
	return len(thresholds)
}

// LossBucket maps a packet loss percentage to the 4-tier industry-standard scale:
//   - 0: 0% (clean)
//   - 1: (0%, 1%] (mild)
//   - 2: (1%, 5%] (warning)
//   - 3: > 5% (severe)
func LossBucket(pct float64) int {
	if math.IsNaN(pct) || math.IsInf(pct, -1) || pct <= 0 {
		return 0
	}
	if math.IsInf(pct, 1) || pct > 5.0 {
		return 3
	}
	if pct > 1.0 {
		return 2
	}
	return 1
}

// RateBucket maps an availability percentage [0..100] to the 4-tier scale:
//   - 0: >= 90% (excellent emerald)
//   - 1: 70–89% (soft lime)
//   - 2: 50–69% (amber orange)
//   - 3: < 50% (crimson rose)
func RateBucket(pct float64) int {
	if math.IsNaN(pct) || math.IsInf(pct, -1) || pct < 50.0 {
		return 3
	}
	if math.IsInf(pct, 1) || pct >= 90.0 {
		return 0
	}
	if pct >= 70.0 {
		return 1
	}
	return 2
}

// --- Pure OKLCH / sRGB / WCAG 2.1 math (zero external dependencies) ---

func clamp01(v float64) float64 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 1
	}
	return v
}

func clampRange(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func srgbToLinear(c float64) float64 {
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

func linearToSRGB(c float64) float64 {
	if c <= 0 {
		return 0
	}
	if c >= 1 {
		return 1
	}
	if c <= 0.0031308 {
		return 12.92 * c
	}
	return 1.055*math.Pow(c, 1.0/2.4) - 0.055
}

func rgbaToOKLCH(c color.RGBA) oklch {
	r := srgbToLinear(float64(c.R) / 255.0)
	g := srgbToLinear(float64(c.G) / 255.0)
	b := srgbToLinear(float64(c.B) / 255.0)

	l := 0.4122214708*r + 0.5363325363*g + 0.0514459929*b
	m := 0.2119034982*r + 0.6806995451*g + 0.1073969566*b
	s := 0.0883024619*r + 0.2817188376*g + 0.6299787005*b

	l_ := math.Cbrt(l)
	m_ := math.Cbrt(m)
	s_ := math.Cbrt(s)

	L := 0.2104542553*l_ + 0.7936177850*m_ - 0.0040720468*s_
	a := 1.9779984951*l_ - 2.4285922050*m_ + 0.4505937099*s_
	bLab := 0.0259040371*l_ + 0.7827717662*m_ - 0.8086757660*s_

	C := math.Hypot(a, bLab)
	H := math.Atan2(bLab, a) * 180.0 / math.Pi
	if H < 0 {
		H += 360.0
	}
	return oklch{L: L, C: C, H: H}
}

func oklchToLinearSRGB(L, C, H float64) (r, g, b float64) {
	hRad := H * math.Pi / 180.0
	a := C * math.Cos(hRad)
	bLab := C * math.Sin(hRad)

	l_ := L + 0.3963377774*a + 0.2158037573*bLab
	m_ := L - 0.1055613458*a - 0.0638541728*bLab
	s_ := L - 0.0894841775*a - 1.2914855480*bLab

	l := l_ * l_ * l_
	m := m_ * m_ * m_
	s := s_ * s_ * s_

	r = +4.0767416621*l - 3.3077115913*m + 0.2309699292*s
	g = -1.2684380046*l + 2.6097574011*m - 0.3413193965*s
	b = -0.0041960863*l - 0.7034186147*m + 1.7076147010*s
	return r, g, b
}

func linearInGamut(r, g, b float64) bool {
	const eps = 1e-6
	return r >= -eps && r <= 1+eps && g >= -eps && g <= 1+eps && b >= -eps && b <= 1+eps
}

func oklchToRGBA(L, C, H float64) color.RGBA {
	L = clamp01(L)
	if C < 0 {
		C = 0
	}
	r, g, b := oklchToLinearSRGB(L, C, H)
	if !linearInGamut(r, g, b) {
		lo, hi := 0.0, C
		for i := 0; i < 16; i++ {
			mid := (lo + hi) * 0.5
			mr, mg, mb := oklchToLinearSRGB(L, mid, H)
			if linearInGamut(mr, mg, mb) {
				lo = mid
			} else {
				hi = mid
			}
		}
		r, g, b = oklchToLinearSRGB(L, lo, H)
	}
	return color.RGBA{
		R: uint8(math.Round(linearToSRGB(clamp01(r)) * 255.0)),
		G: uint8(math.Round(linearToSRGB(clamp01(g)) * 255.0)),
		B: uint8(math.Round(linearToSRGB(clamp01(b)) * 255.0)),
		A: 255,
	}
}

func interpolateOKLCH(a, b oklch, t float64) oklch {
	if t <= 0 {
		return a
	}
	if t >= 1 {
		return b
	}
	dh := math.Mod(b.H-a.H+540.0, 360.0) - 180.0
	if a.C < 0.04 || b.C < 0.04 || math.Abs(dh) > 110.0 {
		aRad := a.H * math.Pi / 180.0
		bRad := b.H * math.Pi / 180.0
		aa, ab := a.C*math.Cos(aRad), a.C*math.Sin(aRad)
		ba, bb := b.C*math.Cos(bRad), b.C*math.Sin(bRad)
		L := a.L + (b.L-a.L)*t
		ca := aa + (ba-aa)*t
		cb := ab + (bb-ab)*t
		C := math.Hypot(ca, cb)
		H := math.Atan2(cb, ca) * 180.0 / math.Pi
		if H < 0 {
			H += 360.0
		}
		return oklch{L: L, C: C, H: H}
	}
	H := math.Mod(a.H+dh*t+360.0, 360.0)
	return oklch{
		L: a.L + (b.L-a.L)*t,
		C: a.C + (b.C-a.C)*t,
		H: H,
	}
}

func resampleStops(stops []oklch, count int) []oklch {
	if count <= 0 || len(stops) == 0 {
		return nil
	}
	if count == 1 || len(stops) == 1 {
		return []oklch{stops[0]}
	}
	out := make([]oklch, count)
	maxIdx := float64(len(stops) - 1)
	for i := 0; i < count; i++ {
		pos := float64(i) * maxIdx / float64(count-1)
		idx := int(math.Floor(pos))
		if idx >= len(stops)-1 {
			out[i] = stops[len(stops)-1]
			continue
		}
		frac := pos - float64(idx)
		out[i] = interpolateOKLCH(stops[idx], stops[idx+1], frac)
	}
	return out
}

func relLuminance(c color.RGBA) float64 {
	r := srgbToLinear(float64(c.R) / 255.0)
	g := srgbToLinear(float64(c.G) / 255.0)
	b := srgbToLinear(float64(c.B) / 255.0)
	return 0.2126*r + 0.7152*g + 0.0722*b
}

func contrastRatio(a, b color.RGBA) float64 {
	l1 := relLuminance(a)
	l2 := relLuminance(b)
	if l1 < l2 {
		l1, l2 = l2, l1
	}
	return (l1 + 0.05) / (l2 + 0.05)
}

func passesAllContrast(fg color.RGBA, bgs []color.RGBA, minCR float64) bool {
	for _, bg := range bgs {
		if contrastRatio(fg, bg) < minCR {
			return false
		}
	}
	return true
}

func ensureFgContrastMulti(fg color.RGBA, bgs []color.RGBA, minCR float64) color.RGBA {
	if len(bgs) == 0 || passesAllContrast(fg, bgs, minCR) {
		return fg
	}
	isDarkBg := relLuminance(bgs[0]) <= 0.179
	orig := rgbaToOKLCH(fg)

	cand := func(t float64) color.RGBA {
		if isDarkBg {
			L := orig.L + t*(0.995-orig.L)
			C := orig.C * (1.0 - 0.65*t*t)
			return oklchToRGBA(L, C, orig.H)
		}
		L := orig.L*(1.0-t) + 0.01*t
		C := orig.C * (1.0 - 0.55*t*t)
		return oklchToRGBA(L, C, orig.H)
	}

	if !passesAllContrast(cand(1.0), bgs, minCR) {
		if isDarkBg {
			return color.RGBA{0xff, 0xff, 0xff, 0xff}
		}
		return color.RGBA{0x00, 0x00, 0x00, 0xff}
	}

	lo, hi := 0.0, 1.0
	for i := 0; i < 20; i++ {
		mid := (lo + hi) * 0.5
		if passesAllContrast(cand(mid), bgs, minCR) {
			hi = mid
		} else {
			lo = mid
		}
	}
	return cand(hi)
}

func ensureBgContrast(bg, fg color.RGBA, minCR float64) color.RGBA {
	if contrastRatio(fg, bg) >= minCR {
		return bg
	}
	lightInk := relLuminance(fg) > 0.5
	orig := rgbaToOKLCH(bg)

	cand := func(t float64) color.RGBA {
		if lightInk {
			L := orig.L*(1.0-t) + 0.12*t
			C := orig.C * (1.0 - 0.35*t)
			return oklchToRGBA(L, C, orig.H)
		}
		L := orig.L + t*(0.95-orig.L)
		C := orig.C * (1.0 - 0.35*t)
		return oklchToRGBA(L, C, orig.H)
	}

	if contrastRatio(fg, cand(1.0)) < minCR {
		if lightInk {
			return color.RGBA{0x0e, 0x16, 0x24, 0xff}
		}
		return color.RGBA{0xf8, 0xfa, 0xfc, 0xff}
	}

	lo, hi := 0.0, 1.0
	for i := 0; i < 20; i++ {
		mid := (lo + hi) * 0.5
		if contrastRatio(fg, cand(mid)) >= minCR {
			hi = mid
		} else {
			lo = mid
		}
	}
	return cand(hi)
}

func rgbaToHex(c color.RGBA) string {
	return fmt.Sprintf("#%02X%02X%02X", c.R, c.G, c.B)
}
