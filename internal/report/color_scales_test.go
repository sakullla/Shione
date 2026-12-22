package report

import (
	"bytes"
	"image/color"
	"image/png"
	"math"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/model"
)

func TestDefaultDualUnitIntegerThresholds(t *testing.T) {
	lat7 := DefaultLatencyThresholds(7)
	wantLat7 := []int{30, 60, 100, 180, 300, 500}
	if len(lat7) != len(wantLat7) {
		t.Fatalf("lat7 len = %d, want %d", len(lat7), len(wantLat7))
	}
	for i := range wantLat7 {
		if lat7[i] != wantLat7[i] {
			t.Fatalf("lat7[%d] = %d, want %d", i, lat7[i], wantLat7[i])
		}
	}
	lat7[0] = 999
	if DefaultLatencyThresholds(7)[0] != 30 {
		t.Fatal("DefaultLatencyThresholds(7) aliased global slice")
	}

	lat9 := DefaultLatencyThresholds(9)
	wantLat9 := []int{20, 40, 70, 110, 160, 240, 350, 500}
	if len(lat9) != len(wantLat9) {
		t.Fatalf("lat9 len = %d, want %d", len(lat9), len(wantLat9))
	}
	for i := range wantLat9 {
		if lat9[i] != wantLat9[i] {
			t.Fatalf("lat9[%d] = %d, want %d", i, lat9[i], wantLat9[i])
		}
	}

	spd7 := DefaultSpeedThresholds(7)
	wantSpd7 := []float64{8, 40, 80, 200, 400, 800}
	for i, want := range wantSpd7 {
		if spd7[i] != want {
			t.Fatalf("spd7[%d] = %v, want %v", i, spd7[i], want)
		}
		mbs := spd7[i] / 8.0
		if mbs != math.Trunc(mbs) {
			t.Fatalf("spd7[%d]=%v Mbps is not a whole MB/s integer: %v", i, spd7[i], mbs)
		}
	}

	spd9 := DefaultSpeedThresholds(9)
	wantSpd9 := []float64{8, 16, 40, 80, 200, 400, 800, 1600}
	for i, want := range wantSpd9 {
		if spd9[i] != want {
			t.Fatalf("spd9[%d] = %v, want %v", i, spd9[i], want)
		}
		mbs := spd9[i] / 8.0
		if mbs != math.Trunc(mbs) {
			t.Fatalf("spd9[%d]=%v Mbps is not a whole MB/s integer: %v", i, spd9[i], mbs)
		}
	}
}

func TestExhaustiveWCAGContrastMatrix(t *testing.T) {
	themes := model.ReportThemes()
	styles := model.ReportStyles()
	presets := model.ReportColorPresets()
	tierCounts := model.ReportScaleTiers()
	latChips := model.ReportLatencyColors()
	spdChips := model.ReportSpeedColors()

	// 1. All 4 themes x 3 styles x 4 presets x (7 & 9 tiers): latency, speed, loss, rate.
	for _, theme := range themes {
		for _, style := range styles {
			for _, preset := range presets {
				minCR := 4.5
				if preset == model.ColorPresetHighContrast {
					minCR = 7.0
				}
				for _, tiers := range tierCounts {
					pal := paletteForOptions(Options{
						Theme:       theme,
						Style:       style,
						ColorPreset: preset,
						ScaleTiers:  tiers,
					})
					if len(pal.grading.latencyCells) != tiers {
						t.Fatalf("theme=%s style=%s preset=%s tiers=%d latencyCells=%d", theme, style, preset, tiers, len(pal.grading.latencyCells))
					}
					if len(pal.grading.speedCells) != tiers {
						t.Fatalf("theme=%s style=%s preset=%s tiers=%d speedCells=%d", theme, style, preset, tiers, len(pal.grading.speedCells))
					}
					if len(pal.grading.lossCells) != 4 {
						t.Fatalf("lossCells=%d, want 4", len(pal.grading.lossCells))
					}
					if len(pal.grading.rateScale) != 4 {
						t.Fatalf("rateScale=%d, want 4", len(pal.grading.rateScale))
					}

					for i, c := range pal.grading.latencyCells {
						if cr := wcagContrastRatio(c.fg, c.bg); cr < minCR {
							t.Errorf("theme=%s style=%s preset=%s tiers=%d latency[%d] CR=%.2f < %.1f (fg=%s bg=%s)",
								theme, style, preset, tiers, i, cr, minCR, rgbaToHex(c.fg), rgbaToHex(c.bg))
						}
						if preset == model.ColorPresetHighContrast {
							if c.bg != pal.surface {
								t.Errorf("high_contrast theme=%s style=%s latency[%d] bg=%s != surface=%s",
									theme, style, i, rgbaToHex(c.bg), rgbaToHex(pal.surface))
							}
							if cr := wcagContrastRatio(c.fg, pal.rowStripe); cr < minCR {
								t.Errorf("high_contrast theme=%s style=%s latency[%d] on rowStripe CR=%.2f < %.1f",
									theme, style, i, cr, minCR)
							}
						}
					}
					for i, c := range pal.grading.speedCells {
						if cr := wcagContrastRatio(c.fg, c.bg); cr < minCR {
							t.Errorf("theme=%s style=%s preset=%s tiers=%d speed[%d] CR=%.2f < %.1f (fg=%s bg=%s)",
								theme, style, preset, tiers, i, cr, minCR, rgbaToHex(c.fg), rgbaToHex(c.bg))
						}
						if preset == model.ColorPresetHighContrast {
							if c.bg != pal.surface {
								t.Errorf("high_contrast theme=%s style=%s speed[%d] bg=%s != surface=%s",
									theme, style, i, rgbaToHex(c.bg), rgbaToHex(pal.surface))
							}
							if cr := wcagContrastRatio(c.fg, pal.rowStripe); cr < minCR {
								t.Errorf("high_contrast theme=%s style=%s speed[%d] on rowStripe CR=%.2f < %.1f",
									theme, style, i, cr, minCR)
							}
						}
					}
					for i, c := range pal.grading.lossCells {
						if cr := wcagContrastRatio(c.fg, c.bg); cr < minCR {
							t.Errorf("theme=%s style=%s preset=%s tiers=%d loss[%d] CR=%.2f < %.1f (fg=%s bg=%s)",
								theme, style, preset, tiers, i, cr, minCR, rgbaToHex(c.fg), rgbaToHex(c.bg))
						}
					}
					for i, fg := range pal.grading.rateScale {
						for sName, bg := range map[string]color.RGBA{"surface": pal.surface, "headerBg": pal.headerBg} {
							if cr := wcagContrastRatio(fg, bg); cr < minCR {
								t.Errorf("theme=%s style=%s preset=%s rate[%d] on %s CR=%.2f < %.1f (fg=%s bg=%s)",
									theme, style, preset, i, sName, cr, minCR, rgbaToHex(fg), rgbaToHex(bg))
							}
						}
					}
				}
			}
		}
	}

	// 2. All 4 themes x 3 styles x 4 presets x all 6 latency monochrome chips & all 6 speed monochrome chips x (7 & 9 tiers).
	for _, theme := range themes {
		for _, style := range styles {
			for _, preset := range presets {
				minCR := 4.5
				if preset == model.ColorPresetHighContrast {
					minCR = 7.0
				}
				for _, tiers := range tierCounts {
					for _, chip := range latChips {
						if chip == model.MonoColorFollow {
							continue
						}
						res := ResolveColorScales(ColorScaleSpec{
							Theme:        theme,
							Style:        style,
							Preset:       preset,
							LatencyColor: chip,
							ScaleTiers:   tiers,
						})
						for i, c := range res.LatencyCells {
							if cr := wcagContrastRatio(c.fg, c.bg); cr < minCR {
								t.Errorf("mono-lat chip=%s theme=%s style=%s preset=%s tiers=%d [%d] CR=%.2f < %.1f (fg=%s bg=%s)",
									chip, theme, style, preset, tiers, i, cr, minCR, rgbaToHex(c.fg), rgbaToHex(c.bg))
							}
						}
					}
					for _, chip := range spdChips {
						if chip == model.MonoColorFollow {
							continue
						}
						res := ResolveColorScales(ColorScaleSpec{
							Theme:      theme,
							Style:      style,
							Preset:     preset,
							SpeedColor: chip,
							ScaleTiers: tiers,
						})
						for i, c := range res.SpeedCells {
							if cr := wcagContrastRatio(c.fg, c.bg); cr < minCR {
								t.Errorf("mono-spd chip=%s theme=%s style=%s preset=%s tiers=%d [%d] CR=%.2f < %.1f (fg=%s bg=%s)",
									chip, theme, style, preset, tiers, i, cr, minCR, rgbaToHex(c.fg), rgbaToHex(c.bg))
							}
						}
					}
				}
			}
		}
	}
}

func TestSemanticMonotonicityPresetDifferentiationAndMonoDirection(t *testing.T) {
	// 1. Default latency hue is strictly monotonically decreasing (Emerald ~162 -> Deep Crimson ~14), zero blue backtrack.
	for _, tiers := range model.ReportScaleTiers() {
		res := ResolveColorScales(ColorScaleSpec{
			Theme:      model.ReportThemeLight,
			Style:      model.ReportStyleModern,
			Preset:     model.ColorPresetDefault,
			ScaleTiers: tiers,
		})
		prevH := 360.0
		for i, c := range res.LatencyCells {
			h := rgbaToOKLCH(c.bar).H
			if h > 175 || h < 5 {
				t.Errorf("default latency tiers=%d [%d] bar=%s unexpected hue %.1f (outside health spectrum)", tiers, i, rgbaToHex(c.bar), h)
			}
			if i > 0 && h >= prevH {
				t.Errorf("default latency tiers=%d hue backtracked at [%d]: %.1f >= prev %.1f", tiers, i, h, prevH)
			}
			prevH = h
		}

		// 2. Default speed (after neutral slate tier 0) strictly climbs cool jewel hue (~165 -> ~305), zero red/orange/amber collision.
		prevSpdH := 0.0
		for i := 1; i < len(res.SpeedCells); i++ {
			h := rgbaToOKLCH(res.SpeedCells[i].bar).H
			if h < 155 || h > 315 {
				t.Errorf("default speed tiers=%d [%d] bar=%s hue %.1f collided outside cool jewel range [155,315]",
					tiers, i, rgbaToHex(res.SpeedCells[i].bar), h)
			}
			if i > 1 && h <= prevSpdH {
				t.Errorf("default speed tiers=%d hue not monotonic at [%d]: %.1f <= prev %.1f", tiers, i, h, prevSpdH)
			}
			prevSpdH = h
		}
	}

	// 3. All 4 presets produce genuinely differentiated scales.
	presets := model.ReportColorPresets()
	resolved := make(map[string]ResolvedColorScales, len(presets))
	for _, p := range presets {
		resolved[p] = ResolveColorScales(ColorScaleSpec{Theme: model.ReportThemeLight, Style: model.ReportStyleModern, Preset: p, ScaleTiers: 7})
	}
	for i := 0; i < len(presets); i++ {
		for j := i + 1; j < len(presets); j++ {
			a, b := resolved[presets[i]], resolved[presets[j]]
			same := true
			for k := range a.SpeedCells {
				if a.SpeedCells[k] != b.SpeedCells[k] || a.LatencyCells[k] != b.LatencyCells[k] {
					same = false
					break
				}
			}
			if same {
				t.Errorf("presets %q and %q produced identical scales", presets[i], presets[j])
			}
		}
	}

	// 4. Monochrome chip automatic direction:
	//    - Positive latency chips (emerald, teal, sky): tier 0 MORE intense than tier N-1.
	//    - Warning latency chips (amber, orange, rose): tier 0 MORE subtle than tier N-1.
	//    - All speed chips: tier 0 MORE subtle than tier N-1.
	for _, theme := range []string{model.ReportThemeLight, model.ReportThemeDark} {
		isDark := theme == model.ReportThemeDark
		for _, chip := range []string{model.MonoColorEmerald, model.MonoColorTeal, model.MonoColorSky} {
			res := ResolveColorScales(ColorScaleSpec{Theme: theme, Style: model.ReportStyleModern, LatencyColor: chip, ScaleTiers: 9})
			c0 := rgbaToOKLCH(res.LatencyCells[0].bg)
			cLast := rgbaToOKLCH(res.LatencyCells[8].bg)
			if c0.C <= cLast.C {
				t.Errorf("positive latency chip=%s theme=%s should be richer at tier 0 (C=%.3f <= last %.3f)", chip, theme, c0.C, cLast.C)
			}
			if !isDark && c0.L >= cLast.L {
				t.Errorf("positive latency chip=%s light bg should be darker at tier 0 (L=%.3f >= last %.3f)", chip, c0.L, cLast.L)
			}
			if isDark && c0.L <= cLast.L {
				t.Errorf("positive latency chip=%s dark bg should be brighter at tier 0 (L=%.3f <= last %.3f)", chip, c0.L, cLast.L)
			}
		}
		for _, chip := range []string{model.MonoColorAmber, model.MonoColorOrange, model.MonoColorRose} {
			res := ResolveColorScales(ColorScaleSpec{Theme: theme, Style: model.ReportStyleModern, LatencyColor: chip, ScaleTiers: 9})
			c0 := rgbaToOKLCH(res.LatencyCells[0].bg)
			cLast := rgbaToOKLCH(res.LatencyCells[8].bg)
			if c0.C >= cLast.C {
				t.Errorf("warning latency chip=%s theme=%s should be richer at last tier (C0=%.3f >= last %.3f)", chip, theme, c0.C, cLast.C)
			}
		}
		for _, chip := range []string{model.MonoColorEmerald, model.MonoColorTeal, model.MonoColorSky, model.MonoColorViolet, model.MonoColorOrange, model.MonoColorRose} {
			res := ResolveColorScales(ColorScaleSpec{Theme: theme, Style: model.ReportStyleModern, SpeedColor: chip, ScaleTiers: 9})
			c0 := rgbaToOKLCH(res.SpeedCells[0].bg)
			cLast := rgbaToOKLCH(res.SpeedCells[8].bg)
			if c0.C >= cLast.C {
				t.Errorf("speed chip=%s theme=%s should be richer at last tier (C0=%.3f >= last %.3f)", chip, theme, c0.C, cLast.C)
			}
		}
	}

	// 5. Paper warm-ivory & Ocean deep-teal theme fusion + Modern/Classic/Minimal stratification.
	lightRes := ResolveColorScales(ColorScaleSpec{Theme: model.ReportThemeLight, Style: model.ReportStyleModern})
	paperRes := ResolveColorScales(ColorScaleSpec{Theme: model.ReportThemePaper, Style: model.ReportStyleModern})
	// Speed tier 0 (slate mist) on paper must be warmer (R-B higher) than on light.
	lightWarmth := int(lightRes.SpeedCells[0].bg.R) - int(lightRes.SpeedCells[0].bg.B)
	paperWarmth := int(paperRes.SpeedCells[0].bg.R) - int(paperRes.SpeedCells[0].bg.B)
	if paperWarmth <= lightWarmth {
		t.Errorf("paper theme speed[0].bg=%s (R-B=%d) not warmer than light=%s (R-B=%d)",
			rgbaToHex(paperRes.SpeedCells[0].bg), paperWarmth, rgbaToHex(lightRes.SpeedCells[0].bg), lightWarmth)
	}

	darkRes := ResolveColorScales(ColorScaleSpec{Theme: model.ReportThemeDark, Style: model.ReportStyleModern})
	oceanRes := ResolveColorScales(ColorScaleSpec{Theme: model.ReportThemeOcean, Style: model.ReportStyleModern})
	if darkRes.SpeedCells[0].bg == oceanRes.SpeedCells[0].bg {
		t.Errorf("ocean theme speed[0].bg=%s should diverge from dark theme toward deep teal", rgbaToHex(oceanRes.SpeedCells[0].bg))
	}

	classicRes := ResolveColorScales(ColorScaleSpec{Theme: model.ReportThemeLight, Style: model.ReportStyleClassic})
	minimalRes := ResolveColorScales(ColorScaleSpec{Theme: model.ReportThemeLight, Style: model.ReportStyleMinimal})
	// Classic has higher bg chroma than modern; minimal has lower bg chroma than modern.
	cClassic := rgbaToOKLCH(classicRes.SpeedCells[4].bg).C
	cModern := rgbaToOKLCH(lightRes.SpeedCells[4].bg).C
	cMinimal := rgbaToOKLCH(minimalRes.SpeedCells[4].bg).C
	if !(cClassic > cModern && cModern > cMinimal) {
		t.Errorf("expected style saturation order classic > modern > minimal, got %.4f / %.4f / %.4f", cClassic, cModern, cMinimal)
	}
}

func TestExtremeValuesLegacyThresholdsAndLossRateBuckets(t *testing.T) {
	// 1. Extreme values clamp deterministically without panic or out-of-range index.
	lat7 := DefaultLatencyThresholds7
	spd7 := DefaultSpeedThresholds7
	for _, low := range []float64{0, -1, -999, math.NaN(), math.Inf(-1)} {
		if b := LatencyBucket(low, lat7); b != 0 {
			t.Errorf("LatencyBucket(%v) = %d, want 0", low, b)
		}
		if b := SpeedBucket(low, spd7); b != 0 {
			t.Errorf("SpeedBucket(%v) = %d, want 0", low, b)
		}
	}
	for _, high := range []float64{9999, 100000, math.Inf(1)} {
		if b := LatencyBucket(high, lat7); b != len(lat7) {
			t.Errorf("LatencyBucket(%v) = %d, want %d", high, b, len(lat7))
		}
		if b := SpeedBucket(high, spd7); b != len(spd7) {
			t.Errorf("SpeedBucket(%v) = %d, want %d", high, b, len(spd7))
		}
	}

	// 2. Packet loss 4-tier calibration: 0% / (0,1%] / (1,5%] / >5%.
	lossCases := []struct {
		pct  float64
		want int
	}{
		{math.NaN(), 0}, {math.Inf(-1), 0}, {-5, 0}, {0, 0},
		{0.01, 1}, {0.5, 1}, {1.0, 1},
		{1.01, 2}, {3.0, 2}, {5.0, 2},
		{5.01, 3}, {8.0, 3}, {50.0, 3}, {100.0, 3}, {math.Inf(1), 3},
	}
	for _, tc := range lossCases {
		if got := LossBucket(tc.pct); got != tc.want {
			t.Errorf("LossBucket(%v) = %d, want %d", tc.pct, got, tc.want)
		}
	}

	// 3. Availability rate 4-tier calibration: >=90% / 70-89% / 50-69% / <50%.
	rateCases := []struct {
		pct  float64
		want int
	}{
		{math.Inf(1), 0}, {100, 0}, {90, 0},
		{89.9, 1}, {70, 1},
		{69.9, 2}, {50, 2},
		{49.9, 3}, {0, 3}, {-1, 3}, {math.NaN(), 3}, {math.Inf(-1), 3},
	}
	for _, tc := range rateCases {
		if got := RateBucket(tc.pct); got != tc.want {
			t.Errorf("RateBucket(%v) = %d, want %d", tc.pct, got, tc.want)
		}
	}

	// 4. Legacy 2..5 custom thresholds & extended 6..8 thresholds produce exact N=len+1 cells with valid WCAG contrast.
	for _, th := range [][]int{
		{80, 250},
		{50, 150, 400},
		{100, 200, 350, 600}, // legacy default 4 thresholds
		{40, 80, 160, 320, 640},
		{30, 60, 100, 180, 300, 500},
		{20, 40, 70, 110, 160, 240, 350, 500},
	} {
		res := ResolveColorScales(ColorScaleSpec{
			Theme:             model.ReportThemeLight,
			Style:             model.ReportStyleModern,
			Preset:            model.ColorPresetDefault,
			LatencyThresholds: th,
		})
		if len(res.LatencyCells) != len(th)+1 {
			t.Fatalf("custom lat=%v cells=%d, want %d", th, len(res.LatencyCells), len(th)+1)
		}
		for i, c := range res.LatencyCells {
			if cr := wcagContrastRatio(c.fg, c.bg); cr < 4.5 {
				t.Errorf("custom lat=%v cell[%d] CR=%.2f < 4.5", th, i, cr)
			}
		}
	}

	// 5. Invalid/corrupt preferences safely fall back without error.
	fallback := ResolveColorScales(ColorScaleSpec{
		Theme:             "broken_theme",
		Style:             "broken_style",
		Preset:            "legacy_unknown",
		LatencyColor:      "violet", // invalid for latency
		SpeedColor:        "amber",  // invalid for speed
		ScaleTiers:        42,
		LatencyThresholds: []int{300, 100}, // unsorted
		SpeedThresholds:   []float64{10},   // too short
	})
	if fallback.Theme != model.ReportThemeLight || fallback.Style != model.ReportStyleModern ||
		fallback.Preset != model.ColorPresetDefault || fallback.LatencyColor != model.MonoColorFollow ||
		fallback.SpeedColor != model.MonoColorFollow || fallback.ScaleTiers != 7 ||
		len(fallback.LatencyCells) != 7 || len(fallback.SpeedCells) != 7 {
		t.Fatalf("corrupt spec fallback mismatch: %+v", fallback)
	}
}

func TestMonoColorAndFineTierPNGRendering(t *testing.T) {
	at := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	view := model.ReportView{
		Title:        "Color System Check",
		State:        model.TaskCompleted,
		BackendNames: map[string]string{"b1": "本机"},
		Page:         model.NewPage(0, 20, 3),
		GeneratedAt:  at,
		Items: []model.ItemView{
			{ItemID: "latency.tcp", Label: "TCP 延迟", Unit: model.UnitMillisecond, Selected: true, Enabled: true},
			{ItemID: "latency.loss", Label: "丢包率", Unit: model.UnitPercent, Selected: true, Enabled: true},
			{ItemID: "bandwidth.download", Label: "下载速度", Unit: model.UnitMegabit, Selected: true, Enabled: true},
		},
		Nodes: []model.NodeView{
			{
				NodeID: "n1", Name: "HK-Direct", Protocol: "VLESS", State: model.StatusSuccess,
				Metrics: []model.MetricView{
					{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 18, DisplayValue: "18 ms"},
					{ItemID: "latency.loss", BackendID: "b1", Label: "丢包率", Unit: model.UnitPercent, Status: model.StatusSuccess, HasValue: true, Value: 0, DisplayValue: "0%"},
					{ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 1200, DisplayValue: "150 MB/s", Samples: []model.Sample{{Offset: time.Second, Value: 900}, {Offset: 2 * time.Second, Value: 1300}}},
				},
			},
			{
				NodeID: "n2", Name: "US-Transit", Protocol: "TROJAN", State: model.StatusSuccess,
				Metrics: []model.MetricView{
					{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 220, DisplayValue: "220 ms"},
					{ItemID: "latency.loss", BackendID: "b1", Label: "丢包率", Unit: model.UnitPercent, Status: model.StatusSuccess, HasValue: true, Value: 0.5, DisplayValue: "0.5%"},
					{ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 120, DisplayValue: "15 MB/s", Samples: []model.Sample{{Offset: time.Second, Value: 110}, {Offset: 2 * time.Second, Value: 140}}},
				},
			},
			{
				NodeID: "n3", Name: "EU-Lossy", Protocol: "SS", State: model.StatusSuccess,
				Metrics: []model.MetricView{
					{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 540, DisplayValue: "540 ms"},
					{ItemID: "latency.loss", BackendID: "b1", Label: "丢包率", Unit: model.UnitPercent, Status: model.StatusSuccess, HasValue: true, Value: 8.0, DisplayValue: "8%"},
					{ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 6, DisplayValue: "0.75 MB/s", Samples: []model.Sample{{Offset: time.Second, Value: 5}, {Offset: 2 * time.Second, Value: 7}}},
				},
			},
		},
	}

	combos := []struct {
		name     string
		latColor string
		spdColor string
	}{
		{"emerald-lat_rose-spd", model.MonoColorEmerald, model.MonoColorRose},
		{"rose-lat_emerald-spd", model.MonoColorRose, model.MonoColorEmerald},
	}
	for _, theme := range model.ReportThemes() {
		basePNG, err := RenderViewWithOptions(view, Options{Scale: 1, Theme: theme, ScaleTiers: 9})
		if err != nil {
			t.Fatalf("theme=%s base PNG: %v", theme, err)
		}
		for _, cb := range combos {
			out, err := RenderViewWithOptions(view, Options{
				Scale:        1,
				Theme:        theme,
				LatencyColor: cb.latColor,
				SpeedColor:   cb.spdColor,
				ScaleTiers:   9,
			})
			if err != nil {
				t.Fatalf("theme=%s combo=%s render: %v", theme, cb.name, err)
			}
			if _, err := png.Decode(bytes.NewReader(out)); err != nil {
				t.Fatalf("theme=%s combo=%s invalid PNG: %v", theme, cb.name, err)
			}
			if bytes.Equal(basePNG, out) {
				t.Fatalf("theme=%s combo=%s rendered identically to preset default", theme, cb.name)
			}
		}
	}
}

// ColorReferenceCellHex holds exact sRGB #RRGGBB values for cross-language parity checks.
type ColorReferenceCellHex struct {
	Bg     string
	Fg     string
	Bar    string
	BarTop string
}

// ColorReferenceVector defines one deterministic cross-language test vector
// shared between Go (internal/report/color_scales_test.go) and Web
// (web/src/lib/colorScales.test.ts).
type ColorReferenceVector struct {
	Name              string
	Spec              ColorScaleSpec
	SampleLatencyMs   float64
	WantLatencyBucket int
	WantLatencyCell   ColorReferenceCellHex
	SampleSpeedMbps   float64
	WantSpeedBucket   int
	WantSpeedCell     ColorReferenceCellHex
	SampleLossPct     float64
	WantLossBucket    int
	WantLossCell      ColorReferenceCellHex
	SampleRatePct     float64
	WantRateBucket    int
	WantRateTone      string
}

// ColorScaleReferenceVectors returns frozen golden reference vectors covering
// all 4 themes, 3 styles, 4 presets, 7 & 9 tiers, monochrome chips, custom
// thresholds, and packet loss / availability rate calibration.
// Frontend colorScales.test.ts validates against these exact vectors.
func ColorScaleReferenceVectors() []ColorReferenceVector {
	return []ColorReferenceVector{
		{
			Name: "light_modern_default_7",
			Spec: ColorScaleSpec{
				Theme: model.ReportThemeLight, Style: model.ReportStyleModern,
				Preset: model.ColorPresetDefault, ScaleTiers: 7,
			},
			SampleLatencyMs: 25, WantLatencyBucket: 0,
			WantLatencyCell: ColorReferenceCellHex{Bg: "#EFFDF6", Fg: "#005034", Bar: "#009F6C", BarTop: "#007952"},
			SampleSpeedMbps: 250, WantSpeedBucket: 4,
			WantSpeedCell: ColorReferenceCellHex{Bg: "#EAF5FF", Fg: "#00476E", Bar: "#0088CD", BarTop: "#00669C"},
			SampleLossPct: 8.0, WantLossBucket: 3,
			WantLossCell:  ColorReferenceCellHex{Bg: "#FFECEC", Fg: "#800021", Bar: "#CF2845", BarTop: "#A1002C"},
			SampleRatePct: 92, WantRateBucket: 0, WantRateTone: "#005034",
		},
		{
			Name: "paper_modern_default_7",
			Spec: ColorScaleSpec{
				Theme: model.ReportThemePaper, Style: model.ReportStyleModern,
				Preset: model.ColorPresetDefault, ScaleTiers: 7,
			},
			SampleLatencyMs: 150, WantLatencyBucket: 3,
			WantLatencyCell: ColorReferenceCellHex{Bg: "#FEF4E2", Fg: "#573D00", Bar: "#D29A00", BarTop: "#A57700"},
			SampleSpeedMbps: 60, WantSpeedBucket: 2,
			WantSpeedCell: ColorReferenceCellHex{Bg: "#EBFBF5", Fg: "#004E46", Bar: "#00A294", BarTop: "#007D72"},
			SampleLossPct: 0.5, WantLossBucket: 1,
			WantLossCell:  ColorReferenceCellHex{Bg: "#F5F9E7", Fg: "#384A00", Bar: "#8EB133", BarTop: "#6E8E00"},
			SampleRatePct: 78, WantRateBucket: 1, WantRateTone: "#354B00",
		},
		{
			Name: "dark_modern_vivid_9",
			Spec: ColorScaleSpec{
				Theme: model.ReportThemeDark, Style: model.ReportStyleModern,
				Preset: model.ColorPresetVivid, ScaleTiers: 9,
			},
			SampleLatencyMs: 380, WantLatencyBucket: 7,
			WantLatencyCell: ColorReferenceCellHex{Bg: "#3C0E12", Fg: "#FFB4B2", Bar: "#DF3647", BarTop: "#FF8283"},
			SampleSpeedMbps: 1200, WantSpeedBucket: 7,
			WantSpeedCell: ColorReferenceCellHex{Bg: "#35102C", Fg: "#FFABE3", Bar: "#C742A4", BarTop: "#F47BD0"},
			SampleLossPct: 3.0, WantLossBucket: 2,
			WantLossCell:  ColorReferenceCellHex{Bg: "#311605", Fg: "#FFB88E", Bar: "#F3822E", BarTop: "#FFC6A5"},
			SampleRatePct: 62, WantRateBucket: 2, WantRateTone: "#FFB169",
		},
		{
			Name: "ocean_classic_ocean_grad_7",
			Spec: ColorScaleSpec{
				Theme: model.ReportThemeOcean, Style: model.ReportStyleClassic,
				Preset: model.ColorPresetOceanGrad, ScaleTiers: 7,
			},
			SampleLatencyMs: 200, WantLatencyBucket: 4,
			WantLatencyCell: ColorReferenceCellHex{Bg: "#533B1A", Fg: "#F4F6FA", Bar: "#E58D24", BarTop: "#FFC895"},
			SampleSpeedMbps: 500, WantSpeedBucket: 5,
			WantSpeedCell: ColorReferenceCellHex{Bg: "#043A62", Fg: "#F4F6FA", Bar: "#0077CC", BarTop: "#53A6F8"},
			SampleLossPct: 0.0, WantLossBucket: 0,
			WantLossCell:  ColorReferenceCellHex{Bg: "#0C3C36", Fg: "#F4F6FA", Bar: "#1EAC78", BarTop: "#6EDAA8"},
			SampleRatePct: 40, WantRateBucket: 3, WantRateTone: "#FFA9AB",
		},
		{
			Name: "light_minimal_high_contrast_9",
			Spec: ColorScaleSpec{
				Theme: model.ReportThemeLight, Style: model.ReportStyleMinimal,
				Preset: model.ColorPresetHighContrast, ScaleTiers: 9,
			},
			SampleLatencyMs: 45, WantLatencyBucket: 2,
			WantLatencyCell: ColorReferenceCellHex{Bg: "#FFFFFF", Fg: "#204200", Bar: "#6EAE40", BarTop: "#4B8D03"},
			SampleSpeedMbps: 1800, WantSpeedBucket: 8,
			WantSpeedCell: ColorReferenceCellHex{Bg: "#FFFFFF", Fg: "#4C0082", Bar: "#8547CA", BarTop: "#671BAA"},
			SampleLossPct: 6.0, WantLossBucket: 3,
			WantLossCell:  ColorReferenceCellHex{Bg: "#FFFFFF", Fg: "#6D001B", Bar: "#CF2845", BarTop: "#A1002C"},
			SampleRatePct: 95, WantRateBucket: 0, WantRateTone: "#005034",
		},
		{
			Name: "dark_classic_mono_emerald_rose_9",
			Spec: ColorScaleSpec{
				Theme: model.ReportThemeDark, Style: model.ReportStyleClassic,
				Preset: model.ColorPresetDefault, LatencyColor: model.MonoColorEmerald,
				SpeedColor: model.MonoColorRose, ScaleTiers: 9,
			},
			SampleLatencyMs: 15, WantLatencyBucket: 0,
			WantLatencyCell: ColorReferenceCellHex{Bg: "#1C7154", Fg: "#F4F6FA", Bar: "#40C596", BarTop: "#79EBBE"},
			SampleSpeedMbps: 900, WantSpeedBucket: 7,
			WantSpeedCell: ColorReferenceCellHex{Bg: "#8B363A", Fg: "#F4F6FA", Bar: "#FD666E", BarTop: "#FFABAA"},
			SampleLossPct: 1.0, WantLossBucket: 1,
			WantLossCell:  ColorReferenceCellHex{Bg: "#3B491E", Fg: "#F4F6FA", Bar: "#9BBD4A", BarTop: "#CCED89"},
			SampleRatePct: 85, WantRateBucket: 1, WantRateTone: "#B1D27A",
		},
		{
			Name: "paper_modern_mono_rose_sky_7",
			Spec: ColorScaleSpec{
				Theme: model.ReportThemePaper, Style: model.ReportStyleModern,
				Preset: model.ColorPresetDefault, LatencyColor: model.MonoColorRose,
				SpeedColor: model.MonoColorSky, ScaleTiers: 7,
			},
			SampleLatencyMs: 420, WantLatencyBucket: 5,
			WantLatencyCell: ColorReferenceCellHex{Bg: "#FEE0DE", Fg: "#660016", Bar: "#C43544", BarTop: "#A20028"},
			SampleSpeedMbps: 15, WantSpeedBucket: 1,
			WantSpeedCell: ColorReferenceCellHex{Bg: "#EEF5FA", Fg: "#24516E", Bar: "#8CB4D1", BarTop: "#6C95B2"},
			SampleLossPct: 4.0, WantLossBucket: 2,
			WantLossCell:  ColorReferenceCellHex{Bg: "#FEF2E9", Fg: "#693000", Bar: "#E97200", BarTop: "#B85900"},
			SampleRatePct: 55, WantRateBucket: 2, WantRateTone: "#623600",
		},
		{
			Name: "ocean_minimal_mono_amber_violet_custom4",
			Spec: ColorScaleSpec{
				Theme: model.ReportThemeOcean, Style: model.ReportStyleMinimal,
				Preset: model.ColorPresetDefault, LatencyColor: model.MonoColorAmber,
				SpeedColor:        model.MonoColorViolet,
				LatencyThresholds: []int{50, 150, 300, 500},
				SpeedThresholds:   []float64{20, 100, 300, 800},
			},
			SampleLatencyMs: 180, WantLatencyBucket: 2,
			WantLatencyCell: ColorReferenceCellHex{Bg: "#0D1B23", Fg: "#F9B580", Bar: "#A86E3E", BarTop: "#CC9468"},
			SampleSpeedMbps: 450, WantSpeedBucket: 3,
			WantSpeedCell: ColorReferenceCellHex{Bg: "#0D1B28", Fg: "#DDC5FF", Bar: "#AE6FF2", BarTop: "#CBA3FF"},
			SampleLossPct: 0.2, WantLossBucket: 1,
			WantLossCell:  ColorReferenceCellHex{Bg: "#0B1C23", Fg: "#B4D277", Bar: "#9BBD4A", BarTop: "#CCED89"},
			SampleRatePct: 30, WantRateBucket: 3, WantRateTone: "#FFA9AB",
		},
	}
}

func cellToHex(c heatCell) ColorReferenceCellHex {
	return ColorReferenceCellHex{
		Bg:     rgbaToHex(c.bg),
		Fg:     rgbaToHex(c.fg),
		Bar:    rgbaToHex(c.bar),
		BarTop: rgbaToHex(c.barTop),
	}
}

func TestCrossLanguageColorReferenceVectors(t *testing.T) {
	vecs := ColorScaleReferenceVectors()
	if len(vecs) < 8 {
		t.Fatalf("expected >= 8 cross-language reference vectors, got %d", len(vecs))
	}
	for _, vec := range vecs {
		t.Run(vec.Name, func(t *testing.T) {
			res := ResolveColorScales(vec.Spec)
			lb := LatencyBucket(vec.SampleLatencyMs, res.LatencyThresholds)
			if lb != vec.WantLatencyBucket {
				t.Fatalf("latency bucket = %d, want %d", lb, vec.WantLatencyBucket)
			}
			if got := cellToHex(res.LatencyCells[lb]); got != vec.WantLatencyCell {
				t.Fatalf("latency cell = %+v, want %+v", got, vec.WantLatencyCell)
			}
			sb := SpeedBucket(vec.SampleSpeedMbps, res.SpeedThresholds)
			if sb != vec.WantSpeedBucket {
				t.Fatalf("speed bucket = %d, want %d", sb, vec.WantSpeedBucket)
			}
			if got := cellToHex(res.SpeedCells[sb]); got != vec.WantSpeedCell {
				t.Fatalf("speed cell = %+v, want %+v", got, vec.WantSpeedCell)
			}
			lob := LossBucket(vec.SampleLossPct)
			if lob != vec.WantLossBucket {
				t.Fatalf("loss bucket = %d, want %d", lob, vec.WantLossBucket)
			}
			if got := cellToHex(res.LossCells[lob]); got != vec.WantLossCell {
				t.Fatalf("loss cell = %+v, want %+v", got, vec.WantLossCell)
			}
			rb := RateBucket(vec.SampleRatePct)
			if rb != vec.WantRateBucket {
				t.Fatalf("rate bucket = %d, want %d", rb, vec.WantRateBucket)
			}
			if got := rgbaToHex(res.RateTones[rb]); got != vec.WantRateTone {
				t.Fatalf("rate tone = %s, want %s", got, vec.WantRateTone)
			}
		})
	}
}

func TestMergedScaleTiersOverridesInheritedCustomThresholdsInRenderer(t *testing.T) {
	// Simulate an instance default (or legacy upgraded preference) with custom 4-threshold scales.
	inst := model.DefaultReportPreferences().Merge(model.ReportPreferences{
		Theme:             model.ReportThemeLight,
		ScaleTiers:        model.ScaleTiersStandard,
		LatencyThresholds: []int{50, 150, 300, 600},
		SpeedThresholds:   []float64{20, 100, 300, 800},
	})

	// Non-tier override (e.g., theme or task sort) retains inherited custom 4-threshold (5-cell) scales.
	themeOnlyOpts := OptionsFromPreferences(inst.Merge(model.ReportPreferences{Theme: model.ReportThemeDark}))
	themeOnlyScales := ResolveColorScales(ColorScaleSpec{
		Theme:             themeOnlyOpts.Theme,
		Style:             themeOnlyOpts.Style,
		Preset:            themeOnlyOpts.ColorPreset,
		LatencyColor:      themeOnlyOpts.LatencyColor,
		SpeedColor:        themeOnlyOpts.SpeedColor,
		ScaleTiers:        themeOnlyOpts.ScaleTiers,
		LatencyThresholds: themeOnlyOpts.LatencyThresholds,
		SpeedThresholds:   themeOnlyOpts.SpeedThresholds,
	})
	if len(themeOnlyScales.LatencyCells) != 5 || len(themeOnlyScales.SpeedCells) != 5 {
		t.Fatalf("theme-only override lost inherited custom thresholds: lat=%d spd=%d, want 5/5",
			len(themeOnlyScales.LatencyCells), len(themeOnlyScales.SpeedCells))
	}

	// Higher-priority Group/User/Query explicit ScaleTiers=9 switches renderer to built-in 9-tier scales.
	fineOpts := OptionsFromPreferences(inst.Merge(model.ReportPreferences{ScaleTiers: model.ScaleTiersFine}))
	fineScales := ResolveColorScales(ColorScaleSpec{
		Theme:             fineOpts.Theme,
		Style:             fineOpts.Style,
		Preset:            fineOpts.ColorPreset,
		LatencyColor:      fineOpts.LatencyColor,
		SpeedColor:        fineOpts.SpeedColor,
		ScaleTiers:        fineOpts.ScaleTiers,
		LatencyThresholds: fineOpts.LatencyThresholds,
		SpeedThresholds:   fineOpts.SpeedThresholds,
	})
	if fineScales.ScaleTiers != model.ScaleTiersFine || len(fineScales.LatencyCells) != 9 || len(fineScales.SpeedCells) != 9 {
		t.Fatalf("ScaleTiers=9 override shadowed by inherited custom thresholds: tiers=%d lat=%d spd=%d",
			fineScales.ScaleTiers, len(fineScales.LatencyCells), len(fineScales.SpeedCells))
	}
	if fineScales.LatencyThresholds[0] != DefaultLatencyThresholds9[0] || fineScales.SpeedThresholds[len(fineScales.SpeedThresholds)-1] != DefaultSpeedThresholds9[len(DefaultSpeedThresholds9)-1] {
		t.Fatalf("ScaleTiers=9 resolved unexpected thresholds: lat=%v spd=%v", fineScales.LatencyThresholds, fineScales.SpeedThresholds)
	}

	// Higher-priority explicit ScaleTiers=7 switches renderer to built-in 7-tier scales.
	stdOpts := OptionsFromPreferences(inst.Merge(model.ReportPreferences{ScaleTiers: model.ScaleTiersStandard}))
	stdScales := ResolveColorScales(ColorScaleSpec{
		Theme:             stdOpts.Theme,
		Style:             stdOpts.Style,
		Preset:            stdOpts.ColorPreset,
		LatencyColor:      stdOpts.LatencyColor,
		SpeedColor:        stdOpts.SpeedColor,
		ScaleTiers:        stdOpts.ScaleTiers,
		LatencyThresholds: stdOpts.LatencyThresholds,
		SpeedThresholds:   stdOpts.SpeedThresholds,
	})
	if stdScales.ScaleTiers != model.ScaleTiersStandard || len(stdScales.LatencyCells) != 7 || len(stdScales.SpeedCells) != 7 {
		t.Fatalf("ScaleTiers=7 override shadowed by inherited custom thresholds: tiers=%d lat=%d spd=%d",
			stdScales.ScaleTiers, len(stdScales.LatencyCells), len(stdScales.SpeedCells))
	}
}

func TestDNSUnlockBadgeWCAGDistinctBgAndServiceRouting(t *testing.T) {
	for _, theme := range model.ReportThemes() {
		for _, style := range model.ReportStyles() {
			pal := paletteForOptions(Options{Theme: theme, Style: style})

			// 1. All 11 semantic badges (including badgeDNSUnlock) pass WCAG AA >= 4.5:1.
			allBadges := map[string]badgeColors{
				"success":     pal.badgeSuccess,
				"dnsUnlock":   pal.badgeDNSUnlock,
				"partial":     pal.badgePartial,
				"restricted":  pal.badgeRestricted,
				"rateLimited": pal.badgeRateLimited,
				"timeout":     pal.badgeTimeout,
				"failure":     pal.badgeFailure,
				"info":        pal.badgeInfo,
				"indigo":      pal.badgeIndigo,
				"entry":       pal.badgeEntry,
				"neutral":     pal.badgeNeutral,
			}
			for name, bc := range allBadges {
				if cr := wcagContrastRatio(bc.fg, bc.bg); cr < 4.5 {
					t.Errorf("theme=%s style=%s badge=%s fg/bg CR=%.2f < 4.5 (fg=%s bg=%s)",
						theme, style, name, cr, rgbaToHex(bc.fg), rgbaToHex(bc.bg))
				}
			}

			// 2. badgeDNSUnlock.fg also passes AA >= 4.5:1 on surface and headerBg.
			for sName, bg := range map[string]color.RGBA{"surface": pal.surface, "headerBg": pal.headerBg} {
				if cr := wcagContrastRatio(pal.badgeDNSUnlock.fg, bg); cr < 4.5 {
					t.Errorf("theme=%s style=%s badgeDNSUnlock.fg on %s CR=%.2f < 4.5", theme, style, sName, cr)
				}
			}

			// 3. Callout error title & body ink pass AA >= 4.5:1 on calloutErrorBg.
			if cr := wcagContrastRatio(pal.calloutErrorTitle, pal.calloutErrorBg); cr < 4.5 {
				t.Errorf("theme=%s style=%s calloutErrorTitle on calloutErrorBg CR=%.2f < 4.5", theme, style, cr)
			}
			if cr := wcagContrastRatio(pal.calloutErrorInk, pal.calloutErrorBg); cr < 4.5 {
				t.Errorf("theme=%s style=%s calloutErrorInk on calloutErrorBg CR=%.2f < 4.5", theme, style, cr)
			}

			// 4. Distinct .bg across all 7 unlock semantic levels (including native vs DNS unlock).
			unlockBgs := map[string]color.RGBA{
				"full":        pal.badgeSuccess.bg,
				"dnsUnlock":   pal.badgeDNSUnlock.bg,
				"partial":     pal.badgePartial.bg,
				"restricted":  pal.badgeRestricted.bg,
				"rateLimited": pal.badgeRateLimited.bg,
				"timeout":     pal.badgeTimeout.bg,
				"failure":     pal.badgeFailure.bg,
			}
			seen := make(map[color.RGBA]string, len(unlockBgs))
			for lvl, bg := range unlockBgs {
				if prev, dup := seen[bg]; dup {
					t.Errorf("theme=%s style=%s unlock level %q shares identical bg %s with %q",
						theme, style, lvl, rgbaToHex(bg), prev)
				}
				seen[bg] = lvl
			}

			// 5. serviceBadge routing: native full -> badgeSuccess, DNS/cross-region full -> badgeDNSUnlock,
			//    partial with DNS? -> badgePartial, restricted with cross-region -> badgeRestricted.
			nativeFull := model.MetricView{
				ItemID: "service.disney", Status: model.StatusSuccess,
				UnlockLevel: model.UnlockFull, UnlockRelation: model.UnlockRelationNative,
				Summary: "解锁 US",
			}
			dnsRelFull := model.MetricView{
				ItemID: "service.netflix", Status: model.StatusSuccess,
				UnlockLevel: model.UnlockFull, UnlockRelation: model.UnlockRelationCrossRegion,
				Summary: "解锁 JP",
			}
			dnsTextFull := model.MetricView{
				ItemID: "service.netflix", Status: model.StatusSuccess,
				UnlockLevel: model.UnlockFull,
				Summary:     "解锁 🇺🇸 US · DNS?",
			}
			dnsPartial := model.MetricView{
				ItemID: "service.youtube", Status: model.StatusPartial,
				UnlockLevel: model.UnlockPartial, UnlockRelation: model.UnlockRelationCrossRegion,
				Summary: "仅自制 SG · DNS?",
			}
			dnsRestricted := model.MetricView{
				ItemID: "service.chatgpt", Status: model.StatusRestricted,
				UnlockLevel: model.UnlockRestricted, UnlockRelation: model.UnlockRelationCrossRegion,
				Summary: "地区受限",
			}

			if got := pal.serviceBadge(nativeFull); got != pal.badgeSuccess {
				t.Errorf("theme=%s native full unlock badge = %+v, want badgeSuccess", theme, got)
			}
			if got := pal.serviceBadge(dnsRelFull); got != pal.badgeDNSUnlock {
				t.Errorf("theme=%s cross-region full unlock badge = %+v, want badgeDNSUnlock", theme, got)
			}
			if got := pal.serviceBadge(dnsTextFull); got != pal.badgeDNSUnlock {
				t.Errorf("theme=%s DNS?-text full unlock badge = %+v, want badgeDNSUnlock", theme, got)
			}
			if got := pal.serviceBadge(dnsPartial); got != pal.badgePartial {
				t.Errorf("theme=%s DNS partial unlock badge = %+v, want badgePartial", theme, got)
			}
			if got := pal.serviceBadge(dnsRestricted); got != pal.badgeRestricted {
				t.Errorf("theme=%s cross-region restricted badge = %+v, want badgeRestricted", theme, got)
			}
			if got := pal.metricDotColor(dnsRelFull); got == pal.success || got == pal.rateLimit {
				t.Errorf("theme=%s DNS unlock dot color %s should be distinct from native success (%s) and rateLimit (%s)",
					theme, rgbaToHex(got), rgbaToHex(pal.success), rgbaToHex(pal.rateLimit))
			}

			// 6. flagBorder alpha invariant preserved.
			if pal.dark && pal.flagBorder.A < 50 {
				t.Errorf("theme=%s dark flagBorder.A=%d < 50", theme, pal.flagBorder.A)
			}
			if !pal.dark && pal.flagBorder.A < 55 {
				t.Errorf("theme=%s light flagBorder.A=%d < 55", theme, pal.flagBorder.A)
			}
		}
	}
}
