package report

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/netinfo"
)

func TestOptionsAndPreferencesRedesignFields(t *testing.T) {
	prefs := model.ReportPreferences{
		Theme:          model.ReportThemeOcean,
		Style:          "CLASSIC",
		SpeedUnit:      "mbps",
		SingleNodeView: "TABLE",
		HideColumns:    []string{"speed_max", "speed_series"},
	}
	opts := OptionsFromPreferences(prefs)
	if opts.effectiveStyle() != model.ReportStyleClassic {
		t.Fatalf("effectiveStyle = %q, want %q", opts.effectiveStyle(), model.ReportStyleClassic)
	}
	if opts.effectiveSpeedUnit() != model.SpeedUnitMbps {
		t.Fatalf("effectiveSpeedUnit = %q, want %q", opts.effectiveSpeedUnit(), model.SpeedUnitMbps)
	}
	if opts.effectiveSingleNodeView() != model.SingleNodeViewTable {
		t.Fatalf("effectiveSingleNodeView = %q, want %q", opts.effectiveSingleNodeView(), model.SingleNodeViewTable)
	}

	// Empty options fall back safely to canonical defaults: modern, MB/s, card.
	def := normalized(Options{})
	if def.Style != model.ReportStyleModern {
		t.Fatalf("default Style = %q, want modern", def.Style)
	}
	if def.SpeedUnit != model.SpeedUnitMBs {
		t.Fatalf("default SpeedUnit = %q, want MB/s", def.SpeedUnit)
	}
	if def.SingleNodeView != model.SingleNodeViewCard {
		t.Fatalf("default SingleNodeView = %q, want card", def.SingleNodeView)
	}

	// BuildView deep-clones ResultSet.Meta onto ReportView.Meta.
	rs := model.ResultSet{
		TaskID: "t-meta", State: model.TaskCompleted,
		NodeOrder: []string{"n1"}, NodeNames: map[string]string{"n1": "HK-01"},
		Backends: []string{"b1"}, BackendNames: map[string]string{"b1": "本机"},
		Meta: &model.ReportMeta{
			AppVersion:      "v2.5.0",
			BackendVersions: map[string]string{"b1": "1.2.3"},
			HasElapsed:      true,
			ElapsedSeconds:  9.5,
			PingCount:       3,
		},
		GeneratedAt: time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC),
	}
	view := BuildView(rs, model.NewPage(0, 10, 1), Options{})
	if view.Meta == nil || view.Meta.AppVersion != "v2.5.0" || view.Meta.BackendVersions["b1"] != "1.2.3" {
		t.Fatalf("BuildView did not propagate Meta: %+v", view.Meta)
	}
	rs.Meta.BackendVersions["b1"] = "mutated"
	if view.Meta.BackendVersions["b1"] != "1.2.3" {
		t.Fatalf("BuildView did not deep-clone Meta.BackendVersions")
	}
}

func TestAllThemesStylesPresetsChromeAndHeatmapWCAG(t *testing.T) {
	for _, theme := range model.ReportThemes() {
		for _, style := range model.ReportStyles() {
			for _, preset := range model.ReportColorPresets() {
				pal := paletteForOptions(Options{Theme: theme, Style: style, ColorPreset: preset})
				minHeat := 4.5
				if preset == model.ColorPresetHighContrast {
					minHeat = 7.0
				}

				// 1. Chrome text inks against all chrome surfaces (including headerBg and footerBg).
				chromeSurfs := map[string]color.RGBA{
					"paper":         pal.paper,
					"surface":       pal.surface,
					"surfaceSubtle": pal.surfaceSubtle,
					"headerBg":      pal.headerBg,
					"footerBg":      pal.footerBg,
				}
				chromeInks := map[string]color.RGBA{
					"ink":          pal.ink,
					"inkSecondary": pal.inkSecondary,
					"muted":        pal.muted,
					"subtle":       pal.subtle,
				}
				for inkName, fg := range chromeInks {
					for surfName, bg := range chromeSurfs {
						if ratio := wcagContrastRatio(fg, bg); ratio < 4.5 {
							t.Errorf("theme=%s style=%s preset=%s %s on %s contrast=%.2f:1, want >= 4.5:1",
								theme, style, preset, inkName, surfName, ratio)
						}
					}
				}

				// 2. Heatmap cells: latency, speed, packet loss.
				for i, c := range pal.grading.latencyCells {
					if ratio := wcagContrastRatio(c.fg, c.bg); ratio < minHeat {
						t.Errorf("theme=%s style=%s preset=%s latencyCell[%d] contrast=%.2f:1, want >= %.1f:1",
							theme, style, preset, i, ratio, minHeat)
					}
				}
				for i, c := range pal.grading.speedCells {
					if ratio := wcagContrastRatio(c.fg, c.bg); ratio < minHeat {
						t.Errorf("theme=%s style=%s preset=%s speedCell[%d] contrast=%.2f:1, want >= %.1f:1",
							theme, style, preset, i, ratio, minHeat)
					}
				}
				for _, pct := range []float64{0, 15, 75} {
					c := pal.lossHeatCell(pct)
					if ratio := wcagContrastRatio(c.fg, c.bg); ratio < 4.5 {
						t.Errorf("theme=%s style=%s preset=%s lossHeatCell(%.0f) contrast=%.2f:1, want >= 4.5:1",
							theme, style, preset, pct, ratio)
					}
				}

				// 3. Semantic badges.
				badges := map[string]badgeColors{
					"success":     pal.badgeSuccess,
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
				for bName, bc := range badges {
					if ratio := wcagContrastRatio(bc.fg, bc.bg); ratio < 4.5 {
						t.Errorf("theme=%s style=%s badge=%s contrast=%.2f:1, want >= 4.5:1",
							theme, style, bName, ratio)
					}
				}

				// 4. Matrix availability rateTone & top-bar KPI tokens on headerBg and surface.
				kpiSurfs := map[string]color.RGBA{"headerBg": pal.headerBg, "surface": pal.surface}
				for _, pct := range []float64{0, 50, 100} {
					rc := pal.rateTone(pct)
					for sName, bg := range kpiSurfs {
						if ratio := wcagContrastRatio(rc, bg); ratio < 4.5 {
							t.Errorf("theme=%s style=%s preset=%s rateTone(%.0f) on %s contrast=%.2f:1, want >= 4.5:1",
								theme, style, preset, pct, sName, ratio)
						}
					}
				}
				for name, fg := range map[string]color.RGBA{
					"badgeSuccess.fg": pal.badgeSuccess.fg,
					"badgePartial.fg": pal.badgePartial.fg,
					"badgeFailure.fg": pal.badgeFailure.fg,
					"badgeEntry.fg":   pal.badgeEntry.fg,
				} {
					for sName, bg := range kpiSurfs {
						if ratio := wcagContrastRatio(fg, bg); ratio < 4.5 {
							t.Errorf("theme=%s style=%s preset=%s %s on %s contrast=%.2f:1, want >= 4.5:1",
								theme, style, preset, name, sName, ratio)
						}
					}
				}
				for _, ms := range []float64{20, 150, 300, 500, 800} {
					fg := pal.latencyTone(ms)
					for sName, bg := range kpiSurfs {
						if ratio := wcagContrastRatio(fg, bg); ratio < 4.5 {
							t.Errorf("theme=%s style=%s preset=%s latencyTone(%.0f) on %s contrast=%.2f:1, want >= 4.5:1",
								theme, style, preset, ms, sName, ratio)
						}
					}
				}
				for _, mbps := range []float64{5, 30, 100, 220, 450, 800} {
					fg := pal.speedTone(mbps, false)
					for sName, bg := range kpiSurfs {
						if ratio := wcagContrastRatio(fg, bg); ratio < 4.5 {
							t.Errorf("theme=%s style=%s preset=%s speedTone(%.0f) on %s contrast=%.2f:1, want >= 4.5:1",
								theme, style, preset, mbps, sName, ratio)
						}
					}
				}
			}
		}
	}
}

func TestBandwidthTriColumnsHideColumnsAndUnitConversion(t *testing.T) {
	// 1. Unit conversion accuracy (1 MB/s = 8 Mbps).
	if got := formatSpeed(1032.48, model.SpeedUnitMBs); got != "129.06 MB/s" {
		t.Fatalf("formatSpeed(1032.48, MB/s) = %q, want 129.06 MB/s", got)
	}
	if got := formatSpeed(1032.48, model.SpeedUnitMbps); got != "1032.5 Mbps" {
		t.Fatalf("formatSpeed(1032.48, Mbps) = %q, want 1032.5 Mbps", got)
	}
	if got := formatSpeed(35.79, model.SpeedUnitMbps); got != "35.79 Mbps" {
		t.Fatalf("formatSpeed(35.79, Mbps) = %q, want 35.79 Mbps", got)
	}
	if got := formatSpeed(math.NaN(), model.SpeedUnitMBs); got != "0.00 MB/s" {
		t.Fatalf("formatSpeed(NaN, MB/s) = %q, want 0.00 MB/s", got)
	}

	// 1b. Bucket grading guards NaN / -Inf / negative values to bucket 0 (lowest tier).
	pal := paletteFor(model.ReportThemeLight)
	for _, bad := range []float64{math.NaN(), math.Inf(-1), -10, 0} {
		if b, _ := pal.speedBucket(bad); b != 0 {
			t.Fatalf("speedBucket(%v) = %d, want 0", bad, b)
		}
		if b, _ := pal.latencyBucket(bad); b != 0 {
			t.Fatalf("latencyBucket(%v) = %d, want 0", bad, b)
		}
	}
	if pal.speedHeatCell(math.NaN()) != pal.speedHeatCell(0) {
		t.Fatalf("speedHeatCell(NaN) diverged from speedHeatCell(0)")
	}
	if pal.latencyHeatCell(math.NaN()) != pal.latencyHeatCell(0) {
		t.Fatalf("latencyHeatCell(NaN) diverged from latencyHeatCell(0)")
	}

	// 2. Peak extraction priority: Stats.Peak -> Stats.Max -> max(Samples) -> Value.
	mPeak := model.MetricView{
		Status: model.StatusSuccess, HasValue: true, Value: 100,
		Stats:   &model.Stats{Peak: 320, Max: 280},
		Samples: []model.Sample{{Value: 250}},
	}
	if got, ok := extractPeakSpeedMbps(mPeak); !ok || got != 320 {
		t.Fatalf("extractPeak(Stats.Peak) = (%v, %v), want (320, true)", got, ok)
	}
	mMax := model.MetricView{
		Status: model.StatusSuccess, HasValue: true, Value: 100,
		Stats:   &model.Stats{Max: 280},
		Samples: []model.Sample{{Value: 250}},
	}
	if got, ok := extractPeakSpeedMbps(mMax); !ok || got != 280 {
		t.Fatalf("extractPeak(Stats.Max) = (%v, %v), want (280, true)", got, ok)
	}
	mSamples := model.MetricView{
		Status: model.StatusSuccess, HasValue: true, Value: 100,
		Samples: []model.Sample{{Value: 80}, {Value: 245}, {Value: 190}},
	}
	if got, ok := extractPeakSpeedMbps(mSamples); !ok || got != 245 {
		t.Fatalf("extractPeak(Samples) = (%v, %v), want (245, true)", got, ok)
	}
	mAvgOnly := model.MetricView{Status: model.StatusSuccess, HasValue: true, Value: 160}
	if got, ok := extractPeakSpeedMbps(mAvgOnly); !ok || got != 160 {
		t.Fatalf("extractPeak(Value fallback) = (%v, %v), want (160, true)", got, ok)
	}
	mFail := model.MetricView{Status: model.StatusTimeout, HasValue: true, Value: 160, Stats: &model.Stats{Peak: 320}}
	if _, ok := extractPeakSpeedMbps(mFail); ok {
		t.Fatal("extractPeak on non-success metric returned ok=true")
	}

	// 3. Matrix tri-column expansion & HideColumns keys (speed_max, speed_series).
	face, err := loadedFont()
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	view := model.ReportView{
		Title: defaultReportTitle, State: model.TaskCompleted,
		BackendNames: map[string]string{"b1": "HK"}, Page: model.NewPage(0, 10, 2), GeneratedAt: at,
		Nodes: []model.NodeView{
			{
				NodeID: "n1", Name: "HK-01", Protocol: "vless",
				Metrics: []model.MetricView{
					{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 28},
					{ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 320, Threads: 4, Stats: &model.Stats{Peak: 400}, Samples: []model.Sample{{Offset: time.Second, Value: 280}, {Offset: 2 * time.Second, Value: 400}}},
					{ItemID: "bandwidth.upload", BackendID: "b1", Label: "上传速度", Kind: model.MetricUpload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 160, Threads: 4, Stats: &model.Stats{Peak: 200}, Samples: []model.Sample{{Offset: time.Second, Value: 140}, {Offset: 2 * time.Second, Value: 200}}},
				},
			},
			{
				NodeID: "n2", Name: "JP-01", Protocol: "trojan",
				Metrics: []model.MetricView{
					{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 65},
					{ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 160, Threads: 4},
					{ItemID: "bandwidth.upload", BackendID: "b1", Label: "上传速度", Kind: model.MetricUpload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 80, Threads: 4},
				},
			},
		},
	}

	fullML := sizeMatrix(face, view, Options{})
	// 1 latency + 3 download + 3 upload = 7 metric columns.
	if len(fullML.cols) != 7 {
		t.Fatalf("full tri-column count = %d, want 7", len(fullML.cols))
	}
	if fullML.cols[1].kind != colKindSpeedAvg || fullML.cols[2].kind != colKindSpeedMax || fullML.cols[3].kind != colKindSpeedSeries {
		t.Fatalf("download tri-column kinds = %v/%v/%v", fullML.cols[1].kind, fullML.cols[2].kind, fullML.cols[3].kind)
	}
	if fullML.cols[4].kind != colKindSpeedAvg || fullML.cols[5].kind != colKindSpeedMax || fullML.cols[6].kind != colKindSpeedSeries {
		t.Fatalf("upload tri-column kinds = %v/%v/%v", fullML.cols[4].kind, fullML.cols[5].kind, fullML.cols[6].kind)
	}

	noMaxML := sizeMatrix(face, view, Options{HideColumns: []string{"speed_max"}})
	if len(noMaxML.cols) != 5 || noMaxML.width >= fullML.width {
		t.Fatalf("HideColumns=[speed_max]: cols=%d width=%d (full width=%d)", len(noMaxML.cols), noMaxML.width, fullML.width)
	}
	noSeriesML := sizeMatrix(face, view, Options{HideColumns: []string{"speed_series"}})
	if len(noSeriesML.cols) != 5 || noSeriesML.width >= fullML.width {
		t.Fatalf("HideColumns=[speed_series]: cols=%d width=%d (full width=%d)", len(noSeriesML.cols), noSeriesML.width, fullML.width)
	}
	avgOnlyML := sizeMatrix(face, view, Options{HideColumns: []string{"speed_max", "speed_series"}})
	if len(avgOnlyML.cols) != 3 || avgOnlyML.width >= noMaxML.width {
		t.Fatalf("HideColumns=[speed_max,speed_series]: cols=%d width=%d", len(avgOnlyML.cols), avgOnlyML.width)
	}

	// Switching SpeedUnit between MB/s and Mbps changes rendered PNG bytes deterministically.
	pngMBs, err := RenderViewWithOptions(view, Options{Scale: 1, SpeedUnit: model.SpeedUnitMBs})
	if err != nil {
		t.Fatalf("render MB/s: %v", err)
	}
	pngMbps, err := RenderViewWithOptions(view, Options{Scale: 1, SpeedUnit: model.SpeedUnitMbps})
	if err != nil {
		t.Fatalf("render Mbps: %v", err)
	}
	if bytes.Equal(pngMBs, pngMbps) {
		t.Fatal("MB/s and Mbps rendered identical PNG bytes")
	}
}

func TestSpeedSeriesEdgeCasesDeterministicRendering(t *testing.T) {
	face, err := loadedFont()
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

	longSamples := make([]model.Sample, 60)
	for i := range longSamples {
		v := float64(100 + (i*29)%500)
		if i%10 == 5 {
			v = 0 // periodic drops
		}
		longSamples[i] = model.Sample{Offset: time.Duration(i+1) * time.Second, Value: v}
	}

	nodes := []model.NodeView{
		{NodeID: "zero-samples", Name: "0-Samples", Protocol: "vless", Metrics: []model.MetricView{
			{ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 240},
		}},
		{NodeID: "one-sample", Name: "1-Sample", Protocol: "vless", Metrics: []model.MetricView{
			{ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 180, Samples: []model.Sample{{Offset: time.Second, Value: 180}}},
		}},
		{NodeID: "zero-drops", Name: "Zero-Drops", Protocol: "trojan", Metrics: []model.MetricView{
			{ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 210, Samples: []model.Sample{{Value: 350}, {Value: 0}, {Value: 0}, {Value: 280}, {Value: 0}, {Value: 310}}},
		}},
		{NodeID: "all-zero", Name: "All-Zero", Protocol: "ss", Metrics: []model.MetricView{
			{ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 0, Samples: []model.Sample{{Value: 0}, {Value: 0}, {Value: 0}}},
		}},
		{NodeID: "nan-neg", Name: "NaN-Neg", Protocol: "ss", Metrics: []model.MetricView{
			{ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: math.NaN(), Samples: []model.Sample{{Value: math.NaN()}, {Value: -5}, {Value: math.Inf(1)}}},
		}},
		{NodeID: "dense-60", Name: "Dense-60", Protocol: "hy2", Metrics: []model.MetricView{
			{ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 310, Samples: longSamples},
		}},
		{NodeID: "st-failed", Name: "Failed", Protocol: "vless", Metrics: []model.MetricView{
			{ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusFailed},
		}},
		{NodeID: "st-timeout", Name: "Timeout", Protocol: "vless", Metrics: []model.MetricView{
			{ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusTimeout},
		}},
		{NodeID: "st-restricted", Name: "Restricted", Protocol: "vless", Metrics: []model.MetricView{
			{ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusRestricted},
		}},
		{NodeID: "st-unsupported", Name: "Unsupported", Protocol: "vless", Metrics: []model.MetricView{
			{ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusUnsupported},
		}},
		{NodeID: "st-pending", Name: "Pending", Protocol: "vless", Metrics: []model.MetricView{
			{ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: StatusPending},
		}},
		{NodeID: "st-canceled", Name: "Canceled", Protocol: "vless", Metrics: []model.MetricView{
			{ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: StatusCanceled},
		}},
	}

	view := model.ReportView{
		Title: defaultReportTitle, State: model.TaskPartial,
		BackendNames: map[string]string{"b1": "HK"},
		Page:         model.NewPage(0, 50, len(nodes)),
		GeneratedAt:  at,
		Nodes:        nodes,
	}

	for _, style := range model.ReportStyles() {
		for _, theme := range model.ReportThemes() {
			opts := Options{Theme: theme, Style: style, Scale: 1}
			data, err := RenderViewWithOptions(view, opts)
			if err != nil {
				t.Fatalf("theme=%s style=%s render edge cases: %v", theme, style, err)
			}
			if _, err := png.Decode(bytes.NewReader(data)); err != nil {
				t.Fatalf("theme=%s style=%s decode PNG: %v", theme, style, err)
			}

			// Verify 64px banded parity with all edge cases present.
			pal := paletteForOptions(opts)
			ml := sizeMatrix(face, view, opts)
			pm := ml.prepare(face, view, false, opts)
			mh := pm.draw(nil, face, view, pal, 1, opts)

			full := image.NewRGBA(image.Rect(0, 0, ml.width, mh))
			for y := 0; y < mh; y++ {
				for x := 0; x < ml.width; x++ {
					full.SetRGBA(x, y, pal.paper)
				}
			}
			pm.draw(full, face, view, pal, 1, opts)

			banded := image.NewRGBA(image.Rect(0, 0, ml.width, mh))
			for y0 := 0; y0 < mh; y0 += 64 {
				y1 := min(mh, y0+64)
				band := banded.SubImage(image.Rect(0, y0, ml.width, y1)).(*image.RGBA)
				for y := y0; y < y1; y++ {
					for x := 0; x < ml.width; x++ {
						band.SetRGBA(x, y, pal.paper)
					}
				}
				pm.draw(band, face, view, pal, 1, opts)
			}
			if !bytes.Equal(full.Pix, banded.Pix) {
				t.Fatalf("theme=%s style=%s edge-case matrix diverged under 64px banding", theme, style)
			}
		}
	}
}

func TestSingleNodeViewCardVsTableSwitchAndUnits(t *testing.T) {
	at := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	single := model.ReportView{
		Title: defaultReportTitle, State: model.TaskCompleted,
		BackendNames: map[string]string{"b1": "Shione Lab"},
		Page:         model.NewPage(0, 10, 1), GeneratedAt: at,
		Meta: &model.ReportMeta{
			AppVersion:        "v2.4.0",
			BackendVersions:   map[string]string{"b1": "4.8.0-compat"},
			ElapsedSeconds:    12.5,
			HasElapsed:        true,
			TotalTrafficBytes: 129 * 1000 * 1000,
			DownloadThreads:   4,
			UploadThreads:     2,
			PingCount:         3,
		},
		Nodes: []model.NodeView{{
			NodeID: "n1", Name: "ShioneFixture", Protocol: "socks5",
			Metrics: []model.MetricView{
				{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 12.4},
				{
					ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit,
					Status: model.StatusSuccess, HasValue: true, Value: 640, Threads: 4,
					Stats:   &model.Stats{Count: 5, Min: 580, Max: 710, Peak: 710, Mean: 640, StdDev: 32, Total: 129 << 20},
					Samples: []model.Sample{{Offset: time.Second, Value: 580}, {Offset: 2 * time.Second, Value: 660}, {Offset: 3 * time.Second, Value: 710}, {Offset: 4 * time.Second, Value: 640}, {Offset: 5 * time.Second, Value: 610}},
				},
				{
					ItemID: "bandwidth.upload", BackendID: "b1", Label: "上传速度", Kind: model.MetricUpload, Unit: model.UnitMegabit,
					Status: model.StatusSuccess, HasValue: true, Value: 280, Threads: 2,
					Stats:   &model.Stats{Count: 1, Peak: 280, Mean: 280},
					Samples: []model.Sample{{Offset: time.Second, Value: 280}},
				},
			},
		}},
	}

	cardPNG, err := RenderViewWithOptions(single, Options{Scale: 1, SingleNodeView: model.SingleNodeViewCard, SpeedUnit: model.SpeedUnitMBs})
	if err != nil {
		t.Fatalf("render card: %v", err)
	}
	tablePNG, err := RenderViewWithOptions(single, Options{Scale: 1, SingleNodeView: model.SingleNodeViewTable, SpeedUnit: model.SpeedUnitMBs})
	if err != nil {
		t.Fatalf("render table: %v", err)
	}
	cardCfg, err := png.DecodeConfig(bytes.NewReader(cardPNG))
	if err != nil {
		t.Fatal(err)
	}
	tableCfg, err := png.DecodeConfig(bytes.NewReader(tablePNG))
	if err != nil {
		t.Fatal(err)
	}
	if cardCfg.Width != singleWideWidth {
		t.Fatalf("single card width = %d, want %d", cardCfg.Width, singleWideWidth)
	}
	// Table view renders a compact single-row horizontal matrix (strictly shorter than hero card).
	if tableCfg.Height >= cardCfg.Height {
		t.Fatalf("single table height (%d) should be more compact than detail card (%d)", tableCfg.Height, cardCfg.Height)
	}
	if bytes.Equal(cardPNG, tablePNG) {
		t.Fatal("SingleNodeView card vs table produced identical PNGs")
	}

	// SpeedUnit change visibly updates single-node detail card as well.
	cardMbpsPNG, err := RenderViewWithOptions(single, Options{Scale: 1, SingleNodeView: model.SingleNodeViewCard, SpeedUnit: model.SpeedUnitMbps})
	if err != nil {
		t.Fatalf("render card Mbps: %v", err)
	}
	if bytes.Equal(cardPNG, cardMbpsPNG) {
		t.Fatal("single-node detail card did not change when switching MB/s -> Mbps")
	}
}

func TestStructuredTwoLineFooterMetaOmissionAndMasking(t *testing.T) {
	at := time.Date(2026, 12, 18, 12, 30, 0, 0, time.UTC)

	// 1. Full metadata in ZH and EN.
	fullView := model.ReportView{
		Title: defaultReportTitle, State: model.TaskCompleted,
		BackendNames: map[string]string{"b1": "本机"},
		Page:         model.NewPage(0, 10, 2), GeneratedAt: at,
		Meta: &model.ReportMeta{
			AppVersion:        "v2.4.0",
			BackendVersions:   map[string]string{"b1": "1.9.0@203.0.113.5"},
			ElapsedSeconds:    14.6,
			HasElapsed:        true,
			TotalTrafficBytes: 256 * 1000 * 1000,
			DownloadThreads:   4,
			UploadThreads:     2,
			PingCount:         3,
			FilterSummary:     "include=HK exclude=198.51.100.8",
			SortBy:            model.SortDownloadDesc,
		},
		Nodes: []model.NodeView{
			{NodeID: "n1", Name: "HK-01", Metrics: []model.MetricView{{ItemID: "latency.tcp", BackendID: "b1", Status: model.StatusSuccess, HasValue: true, Value: 30}}},
			{NodeID: "n2", Name: "JP-01", Metrics: []model.MetricView{{ItemID: "latency.tcp", BackendID: "b1", Status: model.StatusSuccess, HasValue: true, Value: 60}}},
		},
	}

	zhMeta := buildFooterMeta(fullView, Options{Lang: "zh", Brand: "Shione", Footer: "CustomNote"}, []string{"b1"}, "", "")
	l1ZH := strings.Join(zhMeta.line1Tokens, " · ")
	for _, want := range []string{"v2.4.0", "本机(", "流量 256.0 MB", "线程 ↓4 ↑2", "排序 按下载", "耗时 14.6s", "Ping 3次", "过滤器 "} {
		if !strings.Contains(l1ZH, want) {
			t.Errorf("ZH footer line 1 missing %q: %q", want, l1ZH)
		}
	}
	// IP literals in FilterSummary and BackendVersions are masked under default MaskIP=true.
	if strings.Contains(l1ZH, "203.0.113.5") || strings.Contains(l1ZH, "198.51.100.8") {
		t.Errorf("ZH footer line 1 leaked raw IP under MaskIP=true: %q", l1ZH)
	}
	// Page 1 omits redundant timestamp (already shown in top-right header); keeps brand, custom note, and disclaimer.
	for _, want := range []string{"Shione · CustomNote", "测试结果仅供参考"} {
		if !strings.Contains(zhMeta.line2Left, want) {
			t.Errorf("ZH footer line 2 missing %q: %q", want, zhMeta.line2Left)
		}
	}
	if strings.Contains(zhMeta.line2Left, "2026-12-18 12:30 UTC") {
		t.Errorf("page 1 ZH footer line 2 should omit redundant top-bar timestamp: %q", zhMeta.line2Left)
	}
	// Continuation final page retains timestamp in footer line 2 since continuation top bar omits it.
	contView := fullView
	contView.Page = model.Page{Index: 1, Size: 10, Total: 20, TotalPages: 2}
	contMeta := buildFooterMeta(contView, Options{Lang: "zh", Brand: "Shione", Footer: "CustomNote"}, []string{"b1"}, "", "")
	if !strings.Contains(contMeta.line2Left, "2026-12-18 12:30 UTC") {
		t.Errorf("continuation ZH footer line 2 missing timestamp: %q", contMeta.line2Left)
	}

	enMeta := buildFooterMeta(fullView, Options{Lang: "en", Brand: "Shione"}, []string{"b1"}, "", "")
	l1EN := strings.Join(enMeta.line1Tokens, " · ")
	if containsCJK(l1EN) || containsCJK(enMeta.line2Left) || containsCJK(enMeta.line2Right) {
		t.Errorf("EN footer leaked CJK: l1=%q l2=%q r=%q", l1EN, enMeta.line2Left, enMeta.line2Right)
	}
	for _, want := range []string{"v2.4.0", "Local(", "Traffic 256.0 MB", "Threads ↓4 ↑2", "Sort Download", "Elapsed 14.6s", "Ping 3", "Filter "} {
		if !strings.Contains(l1EN, want) {
			t.Errorf("EN footer line 1 missing %q: %q", want, l1EN)
		}
	}

	// 2. Omission checks: HasElapsed=false must NEVER print Elapsed 0s; PingCount=0 must NEVER print Ping 0.
	legacyView := fullView
	legacyView.Meta = &model.ReportMeta{
		AppVersion:     "v2.4.0",
		HasElapsed:     false,
		ElapsedSeconds: 0,
		PingCount:      0,
	}
	legMeta := buildFooterMeta(legacyView, Options{Lang: "zh"}, []string{"b1"}, "", "")
	l1Leg := strings.Join(legMeta.line1Tokens, " · ")
	if strings.Contains(l1Leg, "耗时 ") || strings.Contains(l1Leg, "Ping ") || strings.Contains(l1Leg, "流量 ") || strings.Contains(l1Leg, "过滤器 ") {
		t.Errorf("legacy footer should omit unset fields, got: %q", l1Leg)
	}

	// 3. Nil Meta renders cleanly without placeholders.
	nilMetaView := fullView
	nilMetaView.Meta = nil
	nilMeta := buildFooterMeta(nilMetaView, Options{Lang: "en"}, []string{"b1"}, "", "")
	l1Nil := strings.Join(nilMeta.line1Tokens, " · ")
	if strings.Contains(l1Nil, "Elapsed ") || strings.Contains(l1Nil, "Ping ") || strings.Contains(l1Nil, "v2.4.0") {
		t.Errorf("nil Meta footer should omit unavailable fields, got: %q", l1Nil)
	}
	if containsCJK(l1Nil) || containsCJK(nilMeta.line2Left) || containsCJK(nilMeta.line2Right) {
		t.Errorf("nil Meta EN footer leaked CJK: %q / %q", l1Nil, nilMeta.line2Left)
	}

	// 4. Explicit Options{SortBy: "original"} must override Meta.SortBy="download_desc",
	//    while unset Options{SortBy: ""} falls back to Meta.SortBy.
	origZH := buildFooterMeta(fullView, Options{Lang: "zh", SortBy: model.SortOriginal}, []string{"b1"}, "", "")
	origL1ZH := strings.Join(origZH.line1Tokens, " · ")
	if !strings.Contains(origL1ZH, "排序 订阅原序") || strings.Contains(origL1ZH, "排序 按下载") {
		t.Errorf("explicit SortOriginal ZH footer = %q, want 排序 订阅原序", origL1ZH)
	}
	origEN := buildFooterMeta(fullView, Options{Lang: "en", SortBy: model.SortOriginal}, []string{"b1"}, "", "")
	origL1EN := strings.Join(origEN.line1Tokens, " · ")
	if !strings.Contains(origL1EN, "Sort Original") || strings.Contains(origL1EN, "Sort Download") {
		t.Errorf("explicit SortOriginal EN footer = %q, want Sort Original", origL1EN)
	}
	fallbackEN := buildFooterMeta(fullView, Options{Lang: "en", SortBy: ""}, []string{"b1"}, "", "")
	fallbackL1EN := strings.Join(fallbackEN.line1Tokens, " · ")
	if !strings.Contains(fallbackL1EN, "Sort Download") {
		t.Errorf("unset opts.SortBy EN footer = %q, want fallback Sort Download from Meta", fallbackL1EN)
	}
}

func TestStyleAndWatermarkCompatibilityAcrossLayouts(t *testing.T) {
	at := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	entry := netinfo.Network{Family: "IPv4", CIDR: "203.0.113.0/24", Country: "CN", ASN: 4134, Organization: "Chinanet"}
	exit := netinfo.Network{Family: "IPv4", CIDR: "198.51.100.0/24", Country: "HK", ASN: 4515, Organization: "HKT"}

	matView := model.ReportView{
		Title: defaultReportTitle, State: model.TaskCompleted,
		BackendNames: map[string]string{"b1": "HK"}, Page: model.NewPage(0, 10, 2), GeneratedAt: at,
		Nodes: []model.NodeView{
			{NodeID: "n1", Name: "HK-01", Protocol: "vless", Metrics: []model.MetricView{
				{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 28},
				{ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 720, Samples: []model.Sample{{Value: 680}, {Value: 740}, {Value: 720}}},
			}},
			{NodeID: "n2", Name: "JP-01", Protocol: "trojan", Metrics: []model.MetricView{
				{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 185},
				{ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 120, Samples: []model.Sample{{Value: 110}, {Value: 130}, {Value: 120}}},
			}},
		},
	}
	topoView := model.ReportView{
		Title: defaultReportTitle, State: model.TaskCompleted,
		BackendNames: map[string]string{"b1": "HK"}, Page: model.NewPage(0, 10, 2), GeneratedAt: at,
		Nodes: []model.NodeView{
			{NodeID: "n1", Name: "HK-01", Entries: []netinfo.Network{entry}, Metrics: []model.MetricView{{ItemID: "topology.exit_v4", BackendID: "b1", Label: "IPv4 出口", Status: model.StatusSuccess, Network: &exit}}},
			{NodeID: "n2", Name: "HK-02", Entries: []netinfo.Network{entry}, Metrics: []model.MetricView{{ItemID: "topology.exit_v4", BackendID: "b1", Label: "IPv4 出口", Status: model.StatusSuccess, Network: &exit}}},
		},
	}

	// All 3 styles must produce visually distinct PNGs on both matrix and topology.
	for _, tc := range []struct {
		name string
		view model.ReportView
	}{{"matrix", matView}, {"topology", topoView}} {
		rendered := map[string][]byte{}
		for _, style := range model.ReportStyles() {
			data, err := RenderViewWithOptions(tc.view, Options{Scale: 1, Theme: model.ReportThemeLight, Style: style})
			if err != nil {
				t.Fatalf("%s style=%s render: %v", tc.name, style, err)
			}
			rendered[style] = data
		}
		if bytes.Equal(rendered[model.ReportStyleModern], rendered[model.ReportStyleClassic]) {
			t.Errorf("%s: modern and classic styles rendered identically", tc.name)
		}
		if bytes.Equal(rendered[model.ReportStyleModern], rendered[model.ReportStyleMinimal]) {
			t.Errorf("%s: modern and minimal styles rendered identically", tc.name)
		}
		if bytes.Equal(rendered[model.ReportStyleClassic], rendered[model.ReportStyleMinimal]) {
			t.Errorf("%s: classic and minimal styles rendered identically", tc.name)
		}
	}

	// Watermark overlays cleanly on all 3 styles across dark and light themes.
	for _, theme := range []string{model.ReportThemeLight, model.ReportThemeDark} {
		for _, style := range model.ReportStyles() {
			plain, err := RenderViewWithOptions(matView, Options{Scale: 1, Theme: theme, Style: style})
			if err != nil {
				t.Fatal(err)
			}
			wm, err := RenderViewWithOptions(matView, Options{Scale: 1, Theme: theme, Style: style, WatermarkEnabled: boolPtr(true), WatermarkText: fmt.Sprintf("Shione %s", style), WatermarkOpacity: 14})
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Equal(plain, wm) {
				t.Errorf("theme=%s style=%s watermark did not modify pixels", theme, style)
			}
		}
	}
}

func TestPolishVisualInvariants(t *testing.T) {
	// 1. Cross-row height scaling must visibly separate slow vs fast nodes.
	fastH := speedSeriesHeightFrac(919.44, 919.44)
	slowH := speedSeriesHeightFrac(32.32, 919.44)
	if fastH < 0.85 || slowH > 0.40 || fastH-slowH < 0.45 {
		t.Fatalf("expected strong height separation for 115 MB/s vs 4 MB/s, got fast=%.3f slow=%.3f", fastH, slowH)
	}
	if z := speedSeriesHeightFrac(0, 919.44); z != 0 {
		t.Fatalf("expected zero speed height 0, got %v", z)
	}

	// 2. ColorPresetVivid bucket 1 (1.25-6.25 MB/s) must be cool sky-blue, not warm amber.
	for _, theme := range []string{model.ReportThemeLight, model.ReportThemeDark} {
		pal := paletteForOptions(Options{Theme: theme, Style: model.ReportStyleModern, ColorPreset: model.ColorPresetVivid})
		slowCell := pal.speedHeatCell(32.32) // 4.04 MB/s -> bucket 1
		if slowCell.bar.B <= slowCell.bar.R {
			t.Errorf("theme=%s vivid slow bucket should be cool blue (B>R), got bar=%+v", theme, slowCell.bar)
		}
	}

	// 3. Inline flag preceded by non-space text includes a leading breathing gap.
	face, err := parseFont(embeddedFont)
	if err != nil {
		t.Fatalf("parseFont: %v", err)
	}
	prefixW := face.measureW("[ikuuu]", 13, weightSemiBold)
	withFlagW := face.measureW("[ikuuu]🇭🇰", 13, weightSemiBold)
	wantMin := prefixW + flagAdvanceFor(13, 1) + 1.5
	if withFlagW < wantMin {
		t.Errorf("expected leading gap before inline flag: got %.2f, want >= %.2f", withFlagW, wantMin)
	}

	// 4. Passive entrance placeholder ("入口为域名，未选择入口解析") must not create a bloated matrix column.
	passiveView := model.ReportView{
		Title: "Unlock Test",
		Nodes: []model.NodeView{
			{
				NodeID:   "n1",
				Name:     "HK-01",
				Protocol: "ANYTLS",
				Entrance: "入口为域名，未选择入口解析",
				Metrics: []model.MetricView{
					{ItemID: "service.netflix", Label: "Netflix", Status: model.StatusSuccess, Summary: "解锁 🇭🇰 HK"},
				},
			},
			{
				NodeID:   "n2",
				Name:     "SG-01",
				Protocol: "ANYTLS",
				Entrance: "Entry is a domain name; entry resolution was not selected",
				Metrics: []model.MetricView{
					{ItemID: "service.netflix", Label: "Netflix", Status: model.StatusUnknown},
				},
			},
		},
	}
	ml := sizeMatrix(face, passiveView, Options{})
	if ml.entry != 0 {
		t.Errorf("expected passive entrance notes to omit entry column, got entry width=%d", ml.entry)
	}
}

func TestUltraWideExitSingleLineAndTopologyUnknownSortLast(t *testing.T) {
	face, err := loadedFont()
	if err != nil {
		t.Fatalf("load font: %v", err)
	}

	// 1. Ultra-wide unlock matrix keeps "🇸🇬 新加坡 · AS49304" on one crisp line.
	metrics := []model.MetricView{
		{ItemID: "latency.tcp", Label: "TCP 延迟", Status: model.StatusSuccess, Unit: model.UnitMillisecond, HasValue: true, Value: 46},
		{ItemID: "topology.exit_ip", Label: "出口", Status: model.StatusSuccess, HasText: true, Text: "🇸🇬 新加坡 · AS49304", Network: &netinfo.Network{Country: "SG", ASN: 49304}},
	}
	for i := 0; i < 12; i++ {
		metrics = append(metrics, model.MetricView{
			ItemID:         fmt.Sprintf("service.svc%d", i),
			Label:          fmt.Sprintf("Service%d", i),
			Status:         model.StatusSuccess,
			Summary:        "解锁 🇺🇸 US",
			UnlockRelation: model.UnlockRelationCrossRegion,
			ServiceRegion:  "US",
			ExitRegion:     "SG",
		})
	}
	wideView := model.ReportView{
		Title: "汐音测试报告",
		Nodes: []model.NodeView{
			{NodeID: "n1", Name: "SG-TEST-02-2.0倍率", Protocol: "ANYTLS", Metrics: metrics},
		},
	}
	opts := Options{Lang: model.ReportLangZH}
	ml := sizeMatrix(face, wideView, opts)
	pm := ml.prepare(face, wideView, false, opts)
	if len(pm.rows) != 1 || len(pm.rows[0].cells) < 2 {
		t.Fatalf("unexpected matrix rows: %+v", pm.rows)
	}
	if len(pm.rows[0].cells[1]) != 1 {
		t.Errorf("exit column wrapped awkwardly into %d lines: %v (col width=%d)", len(pm.rows[0].cells[1]), pm.rows[0].cells[1], ml.cols[1].width)
	}

	// 2. Topology sheet sorts unresolved/unknown exit rows after resolved countries within an entry group.
	entryNet := netinfo.Network{Country: "CN", ASN: 58466, Organization: "CHINANET", Family: "IPv4", CIDR: "116.63.90.0/24"}
	topoView := model.ReportView{
		Title: "汐音 · 节点拓扑分析",
		Nodes: []model.NodeView{
			{
				NodeID:  "n-unknown",
				Name:    "NZ-Timeout",
				Entries: []netinfo.Network{entryNet},
				Metrics: []model.MetricView{
					{ItemID: "topology.exit_ip", Label: "出口", Status: model.StatusTimeout, Reason: "出口回显请求超时"},
				},
			},
			{
				NodeID:  "n-hk",
				Name:    "HK-01",
				Entries: []netinfo.Network{entryNet},
				Metrics: []model.MetricView{
					{ItemID: "topology.exit_ip", Label: "出口", Status: model.StatusSuccess, Network: &netinfo.Network{Country: "HK", ASN: 41378, Organization: "Kirino LLC", Family: "IPv4", CIDR: "212.107.28.0/24"}},
				},
			},
		},
	}
	_, exits, _ := topologyRowsLang(topoView, model.ReportLangZH, true)
	if len(exits) != 2 {
		t.Fatalf("got %d exits, want 2", len(exits))
	}
	if exits[0].network.Country != "HK" || exits[1].network.Country != "" {
		t.Errorf("expected resolved exit HK first and unknown last, got [%q, %q]", exits[0].network.Country, exits[1].network.Country)
	}
}
