package report

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/netinfo"
)

func TestOptionsFromPreferencesWatermarkAndColorGrading(t *testing.T) {
	wmEnabled := true
	prefs := model.ReportPreferences{
		Scale:             2,
		Theme:             model.ReportThemeOcean,
		Brand:             "ShioneLab",
		WatermarkEnabled:  &wmEnabled,
		WatermarkText:     "  Confidential  ",
		WatermarkOpacity:  22,
		ColorPreset:       "VIVID",
		LatencyColor:      " EMERALD ",
		SpeedColor:        " VIOLET ",
		ScaleTiers:        model.ScaleTiersFine,
		LatencyThresholds: []int{20, 40, 70, 110, 160, 240, 350, 500},
		SpeedThresholds:   []float64{8, 16, 40, 80, 200, 400, 800, 1600},
	}
	opts := OptionsFromPreferences(prefs)
	if !opts.watermarkEnabled() {
		t.Fatalf("expected watermarkEnabled() = true")
	}
	if opts.effectiveWatermarkText() != "Confidential" {
		t.Fatalf("effectiveWatermarkText = %q, want Confidential", opts.effectiveWatermarkText())
	}
	if opts.effectiveWatermarkOpacity() != 22 {
		t.Fatalf("effectiveWatermarkOpacity = %d, want 22", opts.effectiveWatermarkOpacity())
	}
	if opts.effectiveColorPreset() != model.ColorPresetVivid {
		t.Fatalf("effectiveColorPreset = %q, want vivid", opts.effectiveColorPreset())
	}
	if opts.effectiveLatencyColor() != model.MonoColorEmerald {
		t.Fatalf("effectiveLatencyColor = %q, want emerald", opts.effectiveLatencyColor())
	}
	if opts.effectiveSpeedColor() != model.MonoColorViolet {
		t.Fatalf("effectiveSpeedColor = %q, want violet", opts.effectiveSpeedColor())
	}
	if opts.effectiveScaleTiers() != model.ScaleTiersFine {
		t.Fatalf("effectiveScaleTiers = %d, want 9", opts.effectiveScaleTiers())
	}
	if len(opts.LatencyThresholds) != 8 || opts.LatencyThresholds[0] != 20 || opts.LatencyThresholds[7] != 500 {
		t.Fatalf("LatencyThresholds mismatch: %v", opts.LatencyThresholds)
	}
	if len(opts.SpeedThresholds) != 8 || opts.SpeedThresholds[0] != 8 || opts.SpeedThresholds[7] != 1600 {
		t.Fatalf("SpeedThresholds mismatch: %v", opts.SpeedThresholds)
	}

	// Mutating original prefs must not affect converted Options.
	wmEnabled = false
	prefs.LatencyThresholds[0] = 999
	prefs.SpeedThresholds[0] = 999
	if !opts.watermarkEnabled() || opts.LatencyThresholds[0] != 20 || opts.SpeedThresholds[0] != 8 {
		t.Fatalf("OptionsFromPreferences did not deep copy new fields")
	}

	// Watermark text falls back to effective brand; opacity defaults and clamps safely.
	fallbackOpts := Options{Brand: "EdgeNet", WatermarkEnabled: boolPtr(true)}
	if got := fallbackOpts.effectiveWatermarkText(); got != "EdgeNet" {
		t.Fatalf("empty WatermarkText fallback = %q, want EdgeNet", got)
	}
	if got := fallbackOpts.effectiveWatermarkOpacity(); got != model.DefaultWatermarkOpacity {
		t.Fatalf("zero opacity = %d, want %d", got, model.DefaultWatermarkOpacity)
	}
	if got := (Options{WatermarkOpacity: 99}).effectiveWatermarkOpacity(); got != model.MaxWatermarkOpacity {
		t.Fatalf("clamped opacity = %d, want %d", got, model.MaxWatermarkOpacity)
	}

	// Invalid thresholds safely fall back to nil (built-in defaults).
	invalidCases := []Options{
		{LatencyThresholds: []int{100}},
		{LatencyThresholds: []int{200, 100}},
		{LatencyThresholds: []int{0, 100}},
		{LatencyThresholds: []int{10, 20, 30, 40, 50, 60, 70, 80, 90}},
		{SpeedThresholds: []float64{10}},
		{SpeedThresholds: []float64{100, 50}},
		{SpeedThresholds: []float64{-5, 100}},
		{SpeedThresholds: []float64{math.NaN(), 100}},
		{SpeedThresholds: []float64{1, 2, 3, 4, 5, 6, 7, 8, 9}},
	}
	for i, tc := range invalidCases {
		if tc.effectiveLatencyThresholds() != nil {
			t.Errorf("case %d: expected nil latency thresholds for invalid input, got %v", i, tc.effectiveLatencyThresholds())
		}
		if tc.effectiveSpeedThresholds() != nil {
			t.Errorf("case %d: expected nil speed thresholds for invalid input, got %v", i, tc.effectiveSpeedThresholds())
		}
	}
}

func makeEnhancementViews() (matrixView, singleView, topoView model.ReportView) {
	at := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	entry := netinfo.Network{Family: "IPv4", CIDR: "203.0.113.0/24", Country: "CN", ASN: 4134, Organization: "Chinanet"}
	exitHK := netinfo.Network{Family: "IPv4", CIDR: "198.51.100.0/24", Country: "HK", ASN: 4515, Organization: "HKT"}
	exitJP := netinfo.Network{Family: "IPv4", CIDR: "198.51.101.0/24", Country: "JP", ASN: 2914, Organization: "NTT"}

	matrixView = model.ReportView{
		Title:        defaultReportTitle,
		State:        model.TaskCompleted,
		BackendNames: map[string]string{"b1": "本机"},
		Page:         model.NewPage(0, 20, 3),
		GeneratedAt:  at,
		Nodes: []model.NodeView{
			{
				NodeID: "n1", Name: "🇭🇰 HK-Fast", Protocol: "vless", Entries: []netinfo.Network{entry},
				Metrics: []model.MetricView{
					{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 45, DisplayValue: "45.00 ms"},
					{ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 360, DisplayValue: "360.00 Mbps"},
					{ItemID: "bandwidth.upload", BackendID: "b1", Label: "上传速度", Kind: model.MetricUpload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 180, DisplayValue: "180.00 Mbps"},
				},
			},
			{
				NodeID: "n2", Name: "🇯🇵 JP-Mid", Protocol: "trojan", Entries: []netinfo.Network{entry},
				Metrics: []model.MetricView{
					{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 260, DisplayValue: "260.00 ms"},
					{ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 85, DisplayValue: "85.00 Mbps"},
					{ItemID: "bandwidth.upload", BackendID: "b1", Label: "上传速度", Kind: model.MetricUpload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 35, DisplayValue: "35.00 Mbps"},
				},
			},
			{
				NodeID: "n3", Name: "🇺🇸 US-Slow", Protocol: "ss", Entries: []netinfo.Network{entry},
				Metrics: []model.MetricView{
					{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 680, DisplayValue: "680.00 ms"},
					{ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 6.5, DisplayValue: "6.50 Mbps"},
					{ItemID: "bandwidth.upload", BackendID: "b1", Label: "上传速度", Kind: model.MetricUpload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 4.2, DisplayValue: "4.20 Mbps"},
				},
			},
		},
	}

	singleView = model.ReportView{
		Title:        defaultReportTitle,
		State:        model.TaskCompleted,
		BackendNames: map[string]string{"b1": "本机"},
		Page:         model.NewPage(0, 10, 1),
		GeneratedAt:  at,
		Nodes: []model.NodeView{
			{
				NodeID: "n1", Name: "🇭🇰 HK-Single", Protocol: "vless", Entries: []netinfo.Network{entry},
				Metrics: []model.MetricView{
					{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 48, DisplayValue: "48.00 ms"},
					{
						ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit,
						Status: model.StatusSuccess, HasValue: true, Value: 350, DisplayValue: "350.00 Mbps",
						Samples: []model.Sample{
							{Offset: time.Second, Value: 310},
							{Offset: 2 * time.Second, Value: 370},
							{Offset: 3 * time.Second, Value: 360},
						},
					},
					{
						ItemID: "bandwidth.upload", BackendID: "b1", Label: "上传速度", Kind: model.MetricUpload, Unit: model.UnitMegabit,
						Status: model.StatusSuccess, HasValue: true, Value: 18, DisplayValue: "18.00 Mbps",
						Samples: []model.Sample{
							{Offset: time.Second, Value: 15},
							{Offset: 2 * time.Second, Value: 20},
							{Offset: 3 * time.Second, Value: 19},
						},
					},
				},
			},
		},
	}

	topoView = model.ReportView{
		Title:        defaultReportTitle,
		State:        model.TaskCompleted,
		BackendNames: map[string]string{"b1": "本机"},
		Page:         model.NewPage(0, 20, 2),
		GeneratedAt:  at,
		Nodes: []model.NodeView{
			{
				NodeID: "n1", Name: "🇭🇰 HK-Topo", Protocol: "vless", Entries: []netinfo.Network{entry},
				Metrics: []model.MetricView{
					{ItemID: "topology.node_entry", BackendID: "b1", Label: "入口地区", Status: model.StatusSuccess, Entries: []netinfo.Network{entry}},
					{ItemID: "topology.exit_v4", BackendID: "b1", Label: "IPv4 出口", Status: model.StatusSuccess, Network: &exitHK},
				},
			},
			{
				NodeID: "n2", Name: "🇯🇵 JP-Topo", Protocol: "trojan", Entries: []netinfo.Network{entry},
				Metrics: []model.MetricView{
					{ItemID: "topology.node_entry", BackendID: "b1", Label: "入口地区", Status: model.StatusSuccess, Entries: []netinfo.Network{entry}},
					{ItemID: "topology.exit_v4", BackendID: "b1", Label: "IPv4 出口", Status: model.StatusSuccess, Network: &exitJP},
				},
			},
		},
	}
	return matrixView, singleView, topoView
}

func pixelDiffStats(t *testing.T, aPNG, bPNG []byte) (changed int, sumDelta int64) {
	t.Helper()
	aImg, err := png.Decode(bytes.NewReader(aPNG))
	if err != nil {
		t.Fatalf("decode aPNG: %v", err)
	}
	bImg, err := png.Decode(bytes.NewReader(bPNG))
	if err != nil {
		t.Fatalf("decode bPNG: %v", err)
	}
	if aImg.Bounds() != bImg.Bounds() {
		t.Fatalf("bounds mismatch: %v vs %v", aImg.Bounds(), bImg.Bounds())
	}
	b := aImg.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			ca := color.RGBAModel.Convert(aImg.At(x, y)).(color.RGBA)
			cb := color.RGBAModel.Convert(bImg.At(x, y)).(color.RGBA)
			if ca != cb {
				changed++
				dr := int(ca.R) - int(cb.R)
				dg := int(ca.G) - int(cb.G)
				db := int(ca.B) - int(cb.B)
				if dr < 0 {
					dr = -dr
				}
				if dg < 0 {
					dg = -dg
				}
				if db < 0 {
					db = -db
				}
				sumDelta += int64(dr + dg + db)
			}
		}
	}
	return changed, sumDelta
}

func TestWatermarkRenderingAcrossLayoutsThemesAndOpacities(t *testing.T) {
	matrixView, singleView, topoView := makeEnhancementViews()
	layouts := []struct {
		name string
		view model.ReportView
	}{
		{"matrix", matrixView},
		{"single", singleView},
		{"topology", topoView},
	}

	for _, layout := range layouts {
		t.Run(layout.name, func(t *testing.T) {
			basePNG, err := RenderViewWithOptions(layout.view, Options{Scale: 1, Theme: model.ReportThemeLight})
			if err != nil {
				t.Fatalf("base render: %v", err)
			}
			// Explicit WatermarkEnabled=false must stay byte-identical to nil default.
			offPNG, err := RenderViewWithOptions(layout.view, Options{
				Scale: 1, Theme: model.ReportThemeLight,
				WatermarkEnabled: boolPtr(false), WatermarkText: "Ignored", WatermarkOpacity: 30,
			})
			if err != nil {
				t.Fatalf("watermark off render: %v", err)
			}
			if !bytes.Equal(basePNG, offPNG) {
				t.Fatalf("WatermarkEnabled=false changed PNG bytes")
			}

			// Enabled watermark modifies pixels across the canvas.
			wm10PNG, err := RenderViewWithOptions(layout.view, Options{
				Scale: 1, Theme: model.ReportThemeLight,
				WatermarkEnabled: boolPtr(true), WatermarkText: "Shione Internal", WatermarkOpacity: 10,
			})
			if err != nil {
				t.Fatalf("watermark 10%% render: %v", err)
			}
			changed10, delta10 := pixelDiffStats(t, basePNG, wm10PNG)
			if changed10 < 150 {
				t.Fatalf("expected visible diagonal watermark pixels, got only %d changed", changed10)
			}

			// Higher opacity produces stronger pixel delta.
			wm30PNG, err := RenderViewWithOptions(layout.view, Options{
				Scale: 1, Theme: model.ReportThemeLight,
				WatermarkEnabled: boolPtr(true), WatermarkText: "Shione Internal", WatermarkOpacity: 30,
			})
			if err != nil {
				t.Fatalf("watermark 30%% render: %v", err)
			}
			_, delta30 := pixelDiffStats(t, basePNG, wm30PNG)
			if delta30 <= delta10*2 {
				t.Fatalf("expected 30%% opacity delta (%d) to exceed 2x 10%% delta (%d)", delta30, delta10)
			}
		})
	}

	// Empty WatermarkText falls back to Brand, and opacity > MaxWatermarkOpacity clamps to MaxWatermarkOpacity.
	brandWM, err := RenderViewWithOptions(matrixView, Options{
		Scale: 1, Brand: "MyBrand", WatermarkEnabled: boolPtr(true), WatermarkOpacity: 80,
	})
	if err != nil {
		t.Fatalf("brand fallback watermark: %v", err)
	}
	explicitWM, err := RenderViewWithOptions(matrixView, Options{
		Scale: 1, Brand: "MyBrand", WatermarkEnabled: boolPtr(true), WatermarkText: "MyBrand", WatermarkOpacity: model.MaxWatermarkOpacity,
	})
	if err != nil {
		t.Fatalf("explicit clamped watermark: %v", err)
	}
	if !bytes.Equal(brandWM, explicitWM) {
		t.Fatalf("empty WatermarkText / clamped opacity did not match Brand + MaxWatermarkOpacity")
	}

	// Works across all 4 themes at 2x HiDPI and preserves strong readability on watermarked background.
	for _, theme := range model.ReportThemes() {
		pal := paletteFor(theme)
		wmBg := blendRGBA(pal.surface, pal.ink, float64(model.DefaultWatermarkOpacity)/100.0)
		if ratio := wcagContrastRatio(pal.ink, wmBg); ratio < 8.0 {
			t.Errorf("theme=%s primary ink contrast over 10%% watermark = %.2f:1, want >= 8.0:1", theme, ratio)
		}
		png2x, err := RenderViewWithOptions(matrixView, Options{
			Scale: 2, Theme: theme, WatermarkEnabled: boolPtr(true), WatermarkText: "⚡ Shione 汐音",
		})
		if err != nil {
			t.Fatalf("theme=%s 2x watermark render: %v", theme, err)
		}
		if _, err := png.Decode(bytes.NewReader(png2x)); err != nil {
			t.Fatalf("theme=%s decode 2x watermark PNG: %v", theme, err)
		}
	}
}

func TestWatermarkBandSafetyAcrossThemesAndScales(t *testing.T) {
	face, err := loadedFont()
	if err != nil {
		t.Fatal(err)
	}
	const logicalW, logicalH = 420, 310
	for _, theme := range model.ReportThemes() {
		pal := paletteFor(theme)
		for _, scale := range []int{1, 2} {
			opts := Options{
				Theme:            theme,
				Scale:            scale,
				WatermarkEnabled: boolPtr(true),
				WatermarkText:    "Shione 汐音 Watermark",
				WatermarkOpacity: 16,
			}
			wm := prepareWatermark(face, pal, scale, opts)
			if wm == nil {
				t.Fatalf("theme=%s scale=%d prepareWatermark returned nil", theme, scale)
			}

			physW, physH := logicalW*scale, logicalH*scale
			full := image.NewRGBA(image.Rect(0, 0, physW, physH))
			for y := 0; y < physH; y++ {
				for x := 0; x < physW; x++ {
					full.SetRGBA(x, y, pal.surface)
				}
			}
			wm.applyBand(full)

			banded := image.NewRGBA(image.Rect(0, 0, physW, physH))
			for y0 := 0; y0 < physH; y0 += 37 {
				y1 := min(physH, y0+37)
				band := banded.SubImage(image.Rect(0, y0, physW, y1)).(*image.RGBA)
				for y := y0; y < y1; y++ {
					for x := 0; x < physW; x++ {
						band.SetRGBA(x, y, pal.surface)
					}
				}
				wm.applyBand(band)
			}

			if !bytes.Equal(full.Pix, banded.Pix) {
				t.Fatalf("theme=%s scale=%d watermark applyBand is not band-safe", theme, scale)
			}
		}
	}
}

func TestColorPresetsWCAGContrastAndThresholdBoundaries(t *testing.T) {
	// 1. Default preset enables 7-tier latency [30,60,100,180,300,500] and speed [8,40,80,200,400,800] heatmap grading.
	for _, theme := range model.ReportThemes() {
		optPal := paletteForOptions(Options{Theme: theme, ColorPreset: model.ColorPresetDefault})
		if b0, _ := optPal.latencyBucket(29.9); b0 != 0 {
			t.Fatalf("theme=%s default latency 29.9ms bucket = %d, want 0", theme, b0)
		}
		if b1, _ := optPal.latencyBucket(30.0); b1 != 1 {
			t.Fatalf("theme=%s default latency 30ms bucket = %d, want 1", theme, b1)
		}
		if b3, _ := optPal.latencyBucket(100.0); b3 != 3 {
			t.Fatalf("theme=%s default latency 100ms bucket = %d, want 3", theme, b3)
		}
		if b6, _ := optPal.latencyBucket(500.0); b6 != 6 {
			t.Fatalf("theme=%s default latency 500ms bucket = %d, want 6", theme, b6)
		}
		if !optPal.speedGraded() {
			t.Fatalf("theme=%s default preset should enable heatmap speed grading by default", theme)
		}
		if optPal.speedHeatCell(5).bg == optPal.speedHeatCell(900).bg {
			t.Fatalf("theme=%s default speed heatmap did not differentiate slow vs ultra-fast cells", theme)
		}
	}

	// 2. Contrast check for all ColorPresets across all 4 themes and all 3 visual styles.
	allPresets := model.ReportColorPresets()
	for _, theme := range model.ReportThemes() {
		for _, style := range model.ReportStyles() {
			for _, preset := range allPresets {
				pal := paletteForOptions(Options{Theme: theme, Style: style, ColorPreset: preset})
				minRatio := 4.5
				if preset == model.ColorPresetHighContrast {
					minRatio = 7.0
				}
				for i, cell := range pal.grading.latencyCells {
					if ratio := wcagContrastRatio(cell.fg, cell.bg); ratio < minRatio {
						t.Errorf("theme=%s style=%s preset=%s latencyCell[%d] fg(%#v)/bg(%#v) contrast=%.2f:1, want >= %.1f:1",
							theme, style, preset, i, cell.fg, cell.bg, ratio, minRatio)
					}
				}
				for i, cell := range pal.grading.speedCells {
					if ratio := wcagContrastRatio(cell.fg, cell.bg); ratio < minRatio {
						t.Errorf("theme=%s style=%s preset=%s speedCell[%d] fg(%#v)/bg(%#v) contrast=%.2f:1, want >= %.1f:1",
							theme, style, preset, i, cell.fg, cell.bg, ratio, minRatio)
					}
				}
			}
		}
	}
	activePresets := []string{model.ColorPresetVivid, model.ColorPresetHighContrast, model.ColorPresetOceanGrad}

	// 3. Exact boundary semantics for 2, 3, 4, and 5 latency & speed thresholds.
	latCases := [][]int{
		{100, 300},
		{50, 150, 400},
		{50, 120, 250, 500},
		{40, 80, 160, 320, 640},
	}
	for _, th := range latCases {
		pal := paletteForOptions(Options{
			Theme: model.ReportThemeLight, ColorPreset: model.ColorPresetVivid, LatencyThresholds: th,
		})
		seen := make(map[color.RGBA]bool)
		// Check value strictly below first threshold
		prevCol := pal.latencyTone(float64(th[0]) - 0.1)
		seen[prevCol] = true
		for i, bound := range th {
			belowCol := pal.latencyTone(float64(bound) - 0.01)
			atCol := pal.latencyTone(float64(bound))
			if belowCol == atCol {
				t.Errorf("latency th=%v idx=%d: value below (%v) and at (%v) produced same color %v",
					th, i, float64(bound)-0.01, bound, atCol)
			}
			bBelow, _ := pal.latencyBucket(float64(bound) - 0.01)
			bAt, _ := pal.latencyBucket(float64(bound))
			if bBelow != i || bAt != i+1 {
				t.Errorf("latency th=%v idx=%d: buckets (%d, %d), want (%d, %d)", th, i, bBelow, bAt, i, i+1)
			}
			seen[atCol] = true
		}
		if len(seen) != len(th)+1 {
			t.Errorf("latency th=%v produced %d distinct colors, want %d", th, len(seen), len(th)+1)
		}
	}

	spdCases := [][]float64{
		{20, 100},
		{10, 50, 200},
		{10, 50, 150, 300},
		{5, 20, 80, 200, 500},
	}
	for _, th := range spdCases {
		pal := paletteForOptions(Options{
			Theme: model.ReportThemeDark, ColorPreset: model.ColorPresetDefault, SpeedThresholds: th,
		})
		if !pal.speedGraded() {
			t.Fatalf("custom SpeedThresholds=%v did not enable speed grading", th)
		}
		seen := make(map[color.RGBA]bool)
		seen[pal.speedTone(th[0]-0.1, false)] = true
		for i, bound := range th {
			belowCol := pal.speedTone(bound-0.01, false)
			atCol := pal.speedTone(bound, false)
			if belowCol == atCol {
				t.Errorf("speed th=%v idx=%d: below and at produced same color %v", th, i, atCol)
			}
			bBelow, _ := pal.speedBucket(bound - 0.01)
			bAt, _ := pal.speedBucket(bound)
			if bBelow != i || bAt != i+1 {
				t.Errorf("speed th=%v idx=%d: buckets (%d, %d), want (%d, %d)", th, i, bBelow, bAt, i, i+1)
			}
			seen[atCol] = true
		}
		if len(seen) != len(th)+1 {
			t.Errorf("speed th=%v produced %d distinct colors, want %d", th, len(seen), len(th)+1)
		}
	}

	// 4. Visual PNG verification across matrix and single-node layouts for every preset & custom thresholds.
	matrixView, singleView, _ := makeEnhancementViews()
	baseMatPNG, err := RenderViewWithOptions(matrixView, Options{Scale: 1, Theme: model.ReportThemeLight})
	if err != nil {
		t.Fatalf("base matrix: %v", err)
	}
	baseSinglePNG, err := RenderViewWithOptions(singleView, Options{Scale: 1, Theme: model.ReportThemeLight})
	if err != nil {
		t.Fatalf("base single: %v", err)
	}

	for _, preset := range activePresets {
		matPNG, err := RenderViewWithOptions(matrixView, Options{Scale: 1, Theme: model.ReportThemeLight, ColorPreset: preset})
		if err != nil {
			t.Fatalf("matrix preset=%s: %v", preset, err)
		}
		if bytes.Equal(baseMatPNG, matPNG) {
			t.Fatalf("matrix preset=%s rendered identically to default", preset)
		}
		singlePNG, err := RenderViewWithOptions(singleView, Options{Scale: 1, Theme: model.ReportThemeLight, ColorPreset: preset})
		if err != nil {
			t.Fatalf("single preset=%s: %v", preset, err)
		}
		if bytes.Equal(baseSinglePNG, singlePNG) {
			t.Fatalf("single preset=%s rendered identically to default", preset)
		}
		// Verify speedPanel used the graded fast tier color for 350 Mbps download.
		pal := paletteForOptions(Options{Theme: model.ReportThemeLight, ColorPreset: preset})
		wantFast := pal.speedHeatCell(350).barTop
		img, err := png.Decode(bytes.NewReader(singlePNG))
		if err != nil {
			t.Fatalf("decode single preset=%s: %v", preset, err)
		}
		foundFast := false
		b := img.Bounds()
		for y := b.Min.Y; y < b.Max.Y && !foundFast; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				if color.RGBAModel.Convert(img.At(x, y)) == wantFast {
					foundFast = true
					break
				}
			}
		}
		if !foundFast {
			t.Errorf("single preset=%s did not paint expected fast speed color %#v", preset, wantFast)
		}
	}

	// Custom latency/speed thresholds under default preset visibly change matrix rendering.
	customMatPNG, err := RenderViewWithOptions(matrixView, Options{
		Scale:             1,
		Theme:             model.ReportThemeLight,
		ColorPreset:       model.ColorPresetDefault,
		LatencyThresholds: []int{30, 80},
		SpeedThresholds:   []float64{50, 200},
	})
	if err != nil {
		t.Fatalf("custom threshold matrix: %v", err)
	}
	if bytes.Equal(baseMatPNG, customMatPNG) {
		t.Fatalf("custom thresholds under default preset had no visual effect")
	}
}

func TestExpandedVectorEmojisAndFallbackGlyphMapping(t *testing.T) {
	face, err := loadedFont()
	if err != nil {
		t.Fatal(err)
	}

	// 1. Verify 50+ newly added high-frequency proxy node vector emojis render colored ink.
	newEmojis := []rune{
		'🚄', '🚅', '🛸', '🏎', '🚗', '🚢', '🛰', '🛫', '🛬',
		'💰', '💵', '🎁', '🏆', '🥇', '🎖', '🎫', '🔋', '🪫', '💯',
		'🤖', '💻', '🖥', '📱', '🔌', '🔗', '🔑', '🔓', '🧪', '🔔', '📢', '📣',
		'🚫', '⛔', '❗', '❓', 'ℹ', '🆕', '🆓', '🆙', '🆘',
		'🟩', '🟥', '🟨', '🟦', '🟧', '🟪', '🔶', '🔷', '🔸', '🔹',
		'🌈', '🌙', '🌸', '🍁', '🍀', '🌲', '🏝', '🗼', '🗽', '🌉',
		'⏰', '⏳', '📅', '📊', '📈', '📉',
		'💛', '🧡', '🖤', '🤍', '👍', '🎉', '🏴', '🚩',
	}
	if len(newEmojis) < 30 {
		t.Fatalf("expected >= 30 new emojis, got %d", len(newEmojis))
	}

	bg := color.RGBA{0xff, 0xff, 0xff, 0xff}
	fg := color.RGBA{0x0b, 0x12, 0x20, 0xff}
	for _, r := range newEmojis {
		if !isSupportedEmoji(r) {
			t.Errorf("isSupportedEmoji(%q / U+%04X) = false, want true", r, r)
			continue
		}
		img := image.NewRGBA(image.Rect(0, 0, 36, 36))
		for y := 0; y < 36; y++ {
			for x := 0; x < 36; x++ {
				img.SetRGBA(x, y, bg)
			}
		}
		if !drawEmojiIcon(img, 4, 26, 20, 1, r, fg) {
			t.Errorf("drawEmojiIcon(%q / U+%04X) returned false", r, r)
			continue
		}
		ink := 0
		for y := 0; y < 36; y++ {
			for x := 0; x < 36; x++ {
				if img.RGBAAt(x, y) != bg {
					ink++
				}
			}
		}
		if ink < 16 {
			t.Errorf("emoji %q (U+%04X) drew too few pixels (%d)", r, r, ink)
		}
		// Variation selector U+FE0F must not alter advance width.
		wPlain := face.measureW(string(r), 14, weightRegular)
		wVS := face.measureW(string(r)+"\uFE0F", 14, weightRegular)
		if math.Abs(wPlain-wVS) > 0.01 {
			t.Errorf("emoji %q U+FE0F altered width: %.2f vs %.2f", r, wPlain, wVS)
		}
	}

	// Unknown unmapped emoji 🧠 remains unmapped so existing fallback diamond contract holds.
	if isSupportedEmoji('\U0001F9E0') {
		t.Fatalf("expected U+1F9E0 to remain unmapped for fallback test coverage")
	}

	// 2. Verify graceful fallback text mapping across all categories.
	fbCases := []struct {
		r    rune
		want string
	}{
		// Circled / enclosed numbers
		{'⓪', "0"}, {'①', "1"}, {'⑳', "20"}, {'㉑', "21"}, {'㊿', "50"},
		{'❶', "1"}, {'❿', "10"}, {'⓫', "11"}, {'⑴', "(1)"}, {'⒈', "1."},
		// Enclosed Latin letters
		{'Ⓐ', "A"}, {'Ⓩ', "Z"}, {'ⓐ', "a"}, {'⒜', "(a)"}, {'🄰', "A"}, {'🅐', "A"}, {'🅰', "A"}, {'🆉', "Z"},
		// Roman numerals
		{'Ⅰ', "I"}, {'Ⅳ', "IV"}, {'Ⅻ', "XII"}, {'ⅰ', "i"}, {'ⅸ', "ix"}, {'Ⅿ', "M"},
		// Mathematical styled ASCII
		{'𝐀', "A"}, {'𝐙', "Z"}, {'𝐚', "a"}, {'𝐳', "z"}, {'𝟎', "0"}, {'𝟗', "9"}, {'𝙑', "V"}, {'𝙄', "I"}, {'𝙋', "P"},
		// Superscript / subscript
		{'⁰', "0"}, {'¹', "1"}, {'²', "2"}, {'³', "3"}, {'⁹', "9"}, {'₀', "0"}, {'₉', "9"}, {'⁺', "+"}, {'⁻', "-"},
		// Arrows
		{'→', "->"}, {'➔', "->"}, {'➤', "->"}, {'←', "<-"}, {'⇔', "<->"}, {'▶', ">"}, {'◀', "<"}, {'▲', "^"}, {'▼', "v"},
		// Geometric & decorative
		{'●', "·"}, {'◆', "·"}, {'■', "·"}, {'✦', "*"}, {'❖', "·"}, {'✿', "*"}, {'✕', "x"},
		// Fullwidth ASCII & CJK punctuation
		{'Ａ', "A"}, {'０', "0"}, {'！', "!"}, {'【', "["}, {'】', "]"}, {'《', "<<"}, {'》', ">>"}, {'、', ","}, {'。', "."}, {'…', "..."}, {'￥', "Y"}, {'\u3000', " "},
		// Common typographic / math
		{'™', "TM"}, {'®', "(R)"}, {'©', "(C)"}, {'№', "No."}, {'×', "x"}, {'±', "+/-"}, {'≤', "<="}, {'≥', ">="}, {'∞', "inf"},
	}
	for _, tc := range fbCases {
		got, ok := fallbackGlyphText(tc.r)
		if !ok || got != tc.want {
			t.Errorf("fallbackGlyphText(%q / U+%04X) = (%q, %v), want (%q, true)", tc.r, tc.r, got, ok, tc.want)
		}
	}

	// 3. Verify runes missing from embedded NotoSansSC-VF.ttf render their graceful
	//    fallback glyphs rather than the missing-glyph diamond.
	missingCandidates := []rune{'𝐀', '𝟎', '𝙑', '🅰', '🆉', '㉑', '❶', '➔', '➤', '✦', '❖'}
	testedMissing := 0
	for _, r := range missingCandidates {
		if face.glyphIndex(r) != 0 {
			continue
		}
		testedMissing++
		fbText, ok := fallbackGlyphText(r)
		if !ok {
			t.Fatalf("missing candidate %q (U+%04X) had no fallbackGlyphText", r, r)
		}
		gotW := face.measureW(string(r), 16, weightSemiBold)
		wantW := face.measureW(fbText, 16, weightSemiBold)
		if math.Abs(gotW-wantW) > 0.01 {
			t.Errorf("rune %q (U+%04X) width=%.2f, want fallback %q width=%.2f", r, r, gotW, fbText, wantW)
		}

		gotImg := image.NewRGBA(image.Rect(0, 0, 48, 32))
		wantImg := image.NewRGBA(image.Rect(0, 0, 48, 32))
		diamondImg := image.NewRGBA(image.Rect(0, 0, 48, 32))
		face.drawTextWScaled(gotImg, 4, 4, string(r), 16, weightSemiBold, 1, fg, color.RGBA{})
		face.drawTextWScaled(wantImg, 4, 4, fbText, 16, weightSemiBold, 1, fg, color.RGBA{})
		drawMissingGlyphFallback(diamondImg, 4, 4+face.ascentPixels(16), 16, 1, fg)

		if !bytes.Equal(gotImg.Pix, wantImg.Pix) {
			t.Errorf("rune %q (U+%04X) rendered differently from fallback text %q", r, r, fbText)
		}
		if bytes.Equal(gotImg.Pix, diamondImg.Pix) {
			t.Errorf("rune %q (U+%04X) fell back to missing-glyph diamond instead of graceful text", r, r)
		}
	}
	if testedMissing == 0 {
		t.Fatal("expected at least one candidate rune to be missing from embedded font")
	}

	// 4. End-to-end PNG render with real-world emoji/symbol-rich airport node names + watermark + preset.
	at := time.Date(2026, 12, 14, 14, 0, 0, 0, time.UTC)
	richView := model.ReportView{
		Title:        defaultReportTitle,
		State:        model.TaskCompleted,
		BackendNames: map[string]string{"b1": "HK"},
		Page:         model.NewPage(0, 10, 3),
		GeneratedAt:  at,
		Nodes: []model.NodeView{
			{
				NodeID: "n1", Name: "🇭🇰 🚄 𝐇𝐊-𝟎𝟏 𝐈𝐏𝐋𝐂 ❶ ➔ 0.5x 🤖", Protocol: "vless",
				Metrics: []model.MetricView{
					{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 38, DisplayValue: "38.00 ms"},
					{ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 420, DisplayValue: "420.00 Mbps"},
				},
			},
			{
				NodeID: "n2", Name: "🇯🇵 🌸 🗼 𝐉𝐏-㉑ ❖ 🆓 🔋 0.1x", Protocol: "hy2",
				Metrics: []model.MetricView{
					{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 125, DisplayValue: "125.00 ms"},
					{ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 165, DisplayValue: "165.00 Mbps"},
				},
			},
			{
				NodeID: "n3", Name: "🇺🇸 🗽 🛸 🅰-✦ 𝐕𝐈𝐏 ⏰ 🚫", Protocol: "trojan",
				Metrics: []model.MetricView{
					{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 290, DisplayValue: "290.00 ms"},
					{ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 42, DisplayValue: "42.00 Mbps"},
				},
			},
		},
	}
	pngBytes, err := RenderViewWithOptions(richView, Options{
		Scale:            2,
		Theme:            model.ReportThemeOcean,
		ColorPreset:      model.ColorPresetOceanGrad,
		WatermarkEnabled: boolPtr(true),
		WatermarkText:    "Shione Pro",
		WatermarkOpacity: 14,
	})
	if err != nil {
		t.Fatalf("RenderViewWithOptions(richView): %v", err)
	}
	if _, err := png.Decode(bytes.NewReader(pngBytes)); err != nil {
		t.Fatalf("decode richView PNG: %v", err)
	}
}
