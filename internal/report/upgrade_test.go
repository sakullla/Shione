package report

import (
	"bytes"
	"fmt"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/netinfo"
)

func floatPtr(v float64) *float64 { return &v }

func TestEmbeddedFontHasNewMetricGlyphs(t *testing.T) {
	face, err := loadedFont()
	if err != nil {
		t.Fatalf("loadedFont: %v", err)
	}
	const sample = "→跨区住宅机房商宽移动教育政企代理原生广播低中高风险可通未知入口出流向网关分峰值"
	for _, r := range sample {
		if idx := face.glyphIndex(r); idx == 0 {
			t.Errorf("embedded font missing glyph for %q (U+%04X)", r, r)
		}
	}
}

func TestMultiThreadBandwidthDisplayAndSingleNodeChip(t *testing.T) {
	at := time.Date(2026, 12, 6, 15, 30, 0, 0, time.UTC)

	// 1. Matrix cell formatting: no per-row " · NT" suffix noise (threads move to structured footer);
	//    defaults to MB/s and converts cleanly when Mbps is requested.
	for _, threads := range []int{0, 1, 4, 8} {
		m := model.MetricView{
			ItemID: "bandwidth.download", Kind: model.MetricDownload, Unit: model.UnitMegabit,
			Status: model.StatusSuccess, HasValue: true, Value: 286.42, DisplayValue: "286.42 Mbps",
			Threads: threads,
		}
		for _, lang := range []string{"zh", "en"} {
			if got := matrixValueLang(m, true, lang); got != "35.80 MB/s" {
				t.Errorf("threads=%d lang=%s matrixValueLang = %q, want %q", threads, lang, got, "35.80 MB/s")
			}
			if got := matrixCellValue(m, colKindSpeedAvg, true, lang, model.SpeedUnitMbps); got != "286.4 Mbps" {
				t.Errorf("threads=%d lang=%s matrixCellValue(Mbps) = %q, want %q", threads, lang, got, "286.4 Mbps")
			}
		}
	}

	// 2. BuildView propagates Threads and LinesWithLang includes thread suffix only when > 1.
	rs := model.ResultSet{
		TaskID: "t-threads", State: model.TaskCompleted, GeneratedAt: at,
		NodeOrder: []string{"n1"}, NodeNames: map[string]string{"n1": "HK-01"},
		Backends: []string{"b1"}, BackendNames: map[string]string{"b1": "本机"},
		SelectedItems: []string{"bandwidth.download", "bandwidth.upload"},
		Selection: model.ItemSelection{
			Selected: []string{"bandwidth.download", "bandwidth.upload"},
			Offered: []model.TestItem{
				{ID: "bandwidth.download", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Enabled: true},
				{ID: "bandwidth.upload", Label: "上传速度", Kind: model.MetricUpload, Unit: model.UnitMegabit, Enabled: true},
			},
		},
		Measurements: []model.Measurement{
			{NodeID: "n1", BackendID: "b1", ItemID: "bandwidth.download", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 320.5, Threads: 4,
				Samples: []model.Sample{{Offset: time.Second, Value: 300}, {Offset: 2 * time.Second, Value: 340}}},
			{NodeID: "n1", BackendID: "b1", ItemID: "bandwidth.upload", Kind: model.MetricUpload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 88.2, Threads: 1},
		},
	}
	view := BuildView(rs, model.NewPage(0, 10, 1), Options{Lang: "en"})
	if got := view.Nodes[0].Metrics[0].Threads; got != 4 {
		t.Fatalf("download Threads = %d, want 4", got)
	}
	if got := view.Nodes[0].Metrics[1].Threads; got != 1 {
		t.Fatalf("upload Threads = %d, want 1", got)
	}
	allEN := lineText(AllLines(rs, Options{Lang: "en"}))
	if !strings.Contains(allEN, "320.50 Mbps · 4T") {
		t.Fatalf("EN lines missing 4T tag:\n%s", allEN)
	}
	if strings.Contains(allEN, "1T") {
		t.Fatalf("single-thread upload should not show 1T:\n%s", allEN)
	}
	if containsCJK(allEN) {
		t.Fatalf("EN lines leaked CJK:\n%s", allEN)
	}

	// 3. Single-node speedPanel pixel verification:
	//    - Threads=0 and Threads=1 render identically (no single-thread clutter).
	//    - Threads=4 renders a visible tinted chip in the panel header.
	buildSingle := func(threads int, withSamples bool) []byte {
		var samples []model.Sample
		if withSamples {
			samples = []model.Sample{{Offset: time.Second, Value: 220}, {Offset: 2 * time.Second, Value: 280}, {Offset: 3 * time.Second, Value: 260}}
		}
		v := model.ReportView{
			Title: defaultReportTitleEN, State: model.TaskCompleted,
			BackendNames: map[string]string{"b1": "Local"}, Page: model.NewPage(0, 10, 1), GeneratedAt: at,
			Nodes: []model.NodeView{{
				NodeID: "n1", Name: "HK-01", Protocol: "vless",
				Metrics: []model.MetricView{
					{ItemID: "bandwidth.download", BackendID: "b1", Label: "Download", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 253.33, DisplayValue: "253.33 Mbps", Threads: threads, Samples: samples},
					{ItemID: "bandwidth.upload", BackendID: "b1", Label: "Upload", Kind: model.MetricUpload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 95.10, DisplayValue: "95.10 Mbps", Threads: threads, Samples: samples},
				},
			}},
		}
		data, err := RenderViewWithOptions(v, Options{Scale: 1, Lang: "en"})
		if err != nil {
			t.Fatalf("RenderViewWithOptions(threads=%d, samples=%v): %v", threads, withSamples, err)
		}
		return data
	}
	for _, withSamples := range []bool{true, false} {
		png0 := buildSingle(0, withSamples)
		png1 := buildSingle(1, withSamples)
		png4 := buildSingle(4, withSamples)
		if !bytes.Equal(png0, png1) {
			t.Fatalf("samples=%v: Threads=0 and Threads=1 PNGs differed", withSamples)
		}
		if bytes.Equal(png1, png4) {
			t.Fatalf("samples=%v: Threads=4 PNG matched Threads=1 (thread chip not rendered)", withSamples)
		}
		if _, err := png.Decode(bytes.NewReader(png4)); err != nil {
			t.Fatalf("decode 4T PNG: %v", err)
		}
	}
}

func TestSTUNNATSemanticBadgesAndMasking(t *testing.T) {
	at := time.Date(2026, 12, 6, 15, 30, 0, 0, time.UTC)

	for _, theme := range model.ReportThemes() {
		pal := paletteFor(theme)
		badgeCases := []struct {
			natType string
			status  model.MeasurementStatus
			wantBC  badgeColors
			wantZH  string
			wantEN  string
		}{
			{model.NATFullCone, model.StatusSuccess, pal.badgeSuccess, "Full Cone", "Full Cone"},
			{model.NATRestrictedCone, model.StatusSuccess, pal.badgeInfo, "Restricted", "Restricted"},
			{model.NATPortRestrictedCone, model.StatusSuccess, pal.badgePartial, "Port Restricted", "Port Restricted"},
			{model.NATSymmetric, model.StatusSuccess, pal.badgeRestricted, "Symmetric", "Symmetric"},
			{model.NATUDPBlocked, model.StatusRestricted, pal.badgeFailure, "UDP Blocked", "UDP Blocked"},
			{model.NATUnsupported, model.StatusUnsupported, pal.badgeNeutral, "不支持", "Unsupported"},
			{model.NATUnknown, model.StatusUnknown, pal.badgeRateLimited, "UDP 可通 · 未知", "UDP OK · Unknown"},
		}
		for _, tc := range badgeCases {
			m := model.MetricView{ItemID: "network.udp", Status: tc.status, NATType: tc.natType}
			if !useMatrixBadge(m) {
				t.Errorf("theme=%s nat=%s: useMatrixBadge = false, want true", theme, tc.natType)
			}
			bg, brd, fg := pal.metricBadge(m)
			if bg != tc.wantBC.bg || brd != tc.wantBC.border || fg != tc.wantBC.fg {
				t.Errorf("theme=%s nat=%s: badge = (%v,%v,%v), want %v", theme, tc.natType, bg, brd, fg, tc.wantBC)
			}
			if got := matrixValueLang(m, true, "zh"); got != tc.wantZH {
				t.Errorf("nat=%s zh matrixValueLang = %q, want %q", tc.natType, got, tc.wantZH)
			}
			gotEN := matrixValueLang(m, true, "en")
			if gotEN != tc.wantEN {
				t.Errorf("nat=%s en matrixValueLang = %q, want %q", tc.natType, gotEN, tc.wantEN)
			}
			if containsCJK(gotEN) {
				t.Errorf("nat=%s en matrixValueLang leaked CJK: %q", tc.natType, gotEN)
			}
		}
	}

	// Legacy udp_echo without NATType keeps existing non-badge success rendering.
	legacyUDP := model.MetricView{
		ItemID: "network.udp", Status: model.StatusSuccess, HasText: true, Text: "HK-Echo", DisplayValue: "HK-Echo",
	}
	if useMatrixBadge(legacyUDP) {
		t.Fatal("legacy udp_echo success should not use STUN badge")
	}
	if got := matrixValueLang(legacyUDP, true, "zh"); got != "HK-Echo" {
		t.Fatalf("legacy udp_echo value = %q, want HK-Echo", got)
	}

	// STUN measurements through BuildView: MaskIP masks mapped IP in Message and EN has zero CJK.
	rs := model.ResultSet{
		TaskID: "t-stun", State: model.TaskPartial, GeneratedAt: at,
		NodeOrder: []string{"n1", "n2", "n3"},
		NodeNames: map[string]string{"n1": "N1-Full", "n2": "N2-Blocked", "n3": "N3-Unknown"},
		Backends:  []string{"b1"}, BackendNames: map[string]string{"b1": "本机"},
		SelectedItems: []string{"network.udp"},
		Selection: model.ItemSelection{
			Selected: []string{"network.udp"},
			Offered:  []model.TestItem{{ID: "network.udp", Label: "UDP 类型", Kind: model.MetricTopology, Unit: model.UnitText, Enabled: true}},
		},
		Measurements: []model.Measurement{
			{NodeID: "n1", BackendID: "b1", ItemID: "network.udp", Kind: model.MetricTopology, Unit: model.UnitText, Status: model.StatusSuccess, HasText: true, Text: "Full Cone", NATType: model.NATFullCone, Message: "stun=stun://stun.example:3478 nat=full_cone mapped=203.0.113.55:41234"},
			{NodeID: "n2", BackendID: "b1", ItemID: "network.udp", Kind: model.MetricTopology, Unit: model.UnitText, Status: model.StatusRestricted, HasText: true, Text: "UDP Blocked", NATType: model.NATUDPBlocked, Message: "network blocks udp: no stun binding reply"},
			{NodeID: "n3", BackendID: "b1", ItemID: "network.udp", Kind: model.MetricTopology, Unit: model.UnitText, Status: model.StatusUnknown, HasText: true, Text: "UDP 可通（NAT 类型未知）", NATType: model.NATUnknown, Message: "stun=stun://stun.example:3478 nat=unknown mapped=198.51.100.77:51000"},
		},
	}
	enLines := lineText(AllLines(rs, Options{Lang: "en"}))
	if containsCJK(enLines) {
		t.Fatalf("STUN EN lines leaked CJK:\n%s", enLines)
	}
	if strings.Contains(enLines, "203.0.113.55") || strings.Contains(enLines, "198.51.100.77") {
		t.Fatalf("STUN masked lines leaked mapped IP:\n%s", enLines)
	}
	for _, want := range []string{"Full Cone", "UDP Blocked", "UDP OK (NAT Unknown)"} {
		if !strings.Contains(enLines, want) {
			t.Fatalf("STUN EN lines missing %q:\n%s", want, enLines)
		}
	}

	// Render matrix PNG and verify semantic badge background colors appear (green for Full Cone, red for Blocked).
	pal := lightPalette()
	page, err := RenderPage(rs, model.NewPage(0, 10, 3), Options{Scale: 1, Lang: "en"})
	if err != nil {
		t.Fatalf("RenderPage STUN matrix: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(page.PNG))
	if err != nil {
		t.Fatalf("decode STUN matrix PNG: %v", err)
	}
	var greenPx, redPx int
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := color.RGBAModel.Convert(img.At(x, y))
			if c == pal.badgeSuccess.bg {
				greenPx++
			}
			if c == pal.badgeFailure.bg {
				redPx++
			}
		}
	}
	if greenPx < 100 || redPx < 100 {
		t.Fatalf("expected green (Full Cone) and red (UDP Blocked) badge fills, got green=%d red=%d", greenPx, redPx)
	}
}

func TestIPQualityRiskGradedBadgesAndLegacyCompatibility(t *testing.T) {
	for _, theme := range model.ReportThemes() {
		pal := paletteFor(theme)

		// Legacy nil IPQuality retains badgeIndigo and plain value.
		legacy := model.MetricView{
			ItemID: "network.ip_risk", Unit: model.UnitPercent, Status: model.StatusSuccess,
			HasValue: true, Value: 15, DisplayValue: "15.00%",
		}
		bg, brd, fg := pal.metricBadge(legacy)
		if bg != pal.badgeIndigo.bg || brd != pal.badgeIndigo.border || fg != pal.badgeIndigo.fg {
			t.Errorf("theme=%s legacy ip_risk badge = (%v,%v,%v), want badgeIndigo", theme, bg, brd, fg)
		}
		if got := matrixValueLang(legacy, true, "zh"); got != "15.00%" {
			t.Errorf("legacy ip_risk value = %q, want 15.00%%", got)
		}

		// Structured risk-graded cases across thresholds and flags.
		cases := []struct {
			name       string
			q          *model.IPQuality
			wantBC     badgeColors
			wantMatZH  string
			wantMatEN  string
			wantFullZH string
			wantFullEN string
		}{
			{
				name:       "low residential native",
				q:          &model.IPQuality{Score: floatPtr(5), RiskLevel: "low", IPType: "residential", Native: boolPtr(true)},
				wantBC:     pal.badgeSuccess,
				wantMatZH:  "5 · 住宅",
				wantMatEN:  "5 · Residential",
				wantFullZH: "5 · 住宅 · 原生",
				wantFullEN: "5 · Residential · Native",
			},
			{
				name:       "boundary 15 is low",
				q:          &model.IPQuality{Score: floatPtr(15), IPType: "business"},
				wantBC:     pal.badgeSuccess,
				wantMatZH:  "15 · 商宽",
				wantMatEN:  "15 · Business",
				wantFullZH: "15 · 商宽",
				wantFullEN: "15 · Business",
			},
			{
				name:       "medium hosting proxy",
				q:          &model.IPQuality{Score: floatPtr(35), RiskLevel: "medium", IPType: "hosting", Proxy: boolPtr(true)},
				wantBC:     pal.badgePartial,
				wantMatZH:  "35 · 机房 · 代理",
				wantMatEN:  "35 · Hosting · Proxy",
				wantFullZH: "35 · 机房 · 代理",
				wantFullEN: "35 · Hosting · Proxy",
			},
			{
				name:       "boundary 50 is medium",
				q:          &model.IPQuality{Score: floatPtr(50)},
				wantBC:     pal.badgePartial,
				wantMatZH:  "50 · 中风险",
				wantMatEN:  "50 · Medium",
				wantFullZH: "50 · 中风险",
				wantFullEN: "50 · Medium",
			},
			{
				name:       "high hosting vpn+tor",
				q:          &model.IPQuality{Score: floatPtr(88.5), RiskLevel: "high", IPType: "hosting", VPN: boolPtr(true), Tor: boolPtr(true)},
				wantBC:     pal.badgeFailure,
				wantMatZH:  "88.5 · 机房 · Tor",
				wantMatEN:  "88.5 · Hosting · Tor",
				wantFullZH: "88.5 · 机房 · VPN · Tor",
				wantFullEN: "88.5 · Hosting · VPN · Tor",
			},
			{
				name:       "no score no risk level falls back to indigo",
				q:          &model.IPQuality{IPType: "education"},
				wantBC:     pal.badgeIndigo,
				wantMatZH:  "教育",
				wantMatEN:  "Edu",
				wantFullZH: "教育",
				wantFullEN: "Education",
			},
		}
		for _, tc := range cases {
			m := model.MetricView{ItemID: "network.ip_risk", Status: model.StatusSuccess, IPQuality: tc.q}
			gotBG, gotBrd, gotFG := pal.metricBadge(m)
			if gotBG != tc.wantBC.bg || gotBrd != tc.wantBC.border || gotFG != tc.wantBC.fg {
				t.Errorf("theme=%s %s: badge = (%v,%v,%v), want %v", theme, tc.name, gotBG, gotBrd, gotFG, tc.wantBC)
			}
			if got := matrixValueLang(m, true, "zh"); got != tc.wantMatZH {
				t.Errorf("%s zh matrix = %q, want %q", tc.name, got, tc.wantMatZH)
			}
			if got := matrixValueLang(m, true, "en"); got != tc.wantMatEN {
				t.Errorf("%s en matrix = %q, want %q", tc.name, got, tc.wantMatEN)
			} else if containsCJK(got) {
				t.Errorf("%s en matrix leaked CJK: %q", tc.name, got)
			}
			if got := formatIPQualityLang(tc.q, "zh", false); got != tc.wantFullZH {
				t.Errorf("%s zh full = %q, want %q", tc.name, got, tc.wantFullZH)
			}
			if got := formatIPQualityLang(tc.q, "en", false); got != tc.wantFullEN {
				t.Errorf("%s en full = %q, want %q", tc.name, got, tc.wantFullEN)
			} else if containsCJK(got) {
				t.Errorf("%s en full leaked CJK: %q", tc.name, got)
			}
		}
	}
}

func TestCrossRegionDNSUnlockAnnotationsAndZeroCJK(t *testing.T) {
	at := time.Date(2026, 12, 6, 15, 30, 0, 0, time.UTC)
	pal := lightPalette()

	// Cross-region full unlock preserves badgeSuccess & UnlockLevel="full".
	rs := model.ResultSet{
		TaskID: "t-dns", State: model.TaskCompleted, GeneratedAt: at,
		NodeOrder: []string{"n1"}, NodeNames: map[string]string{"n1": "US-Node"},
		Backends: []string{"b1"}, BackendNames: map[string]string{"b1": "本机"},
		SelectedItems: []string{"service.netflix", "service.youtube", "service.disney", "service.chatgpt"},
		Selection: model.ItemSelection{
			Selected: []string{"service.netflix", "service.youtube", "service.disney", "service.chatgpt"},
			Offered: []model.TestItem{
				{ID: "service.netflix", Label: "Netflix", Kind: model.MetricService, Unit: model.UnitText, Enabled: true},
				{ID: "service.youtube", Label: "YouTube", Kind: model.MetricService, Unit: model.UnitText, Enabled: true},
				{ID: "service.disney", Label: "Disney+", Kind: model.MetricService, Unit: model.UnitText, Enabled: true},
				{ID: "service.chatgpt", Label: "ChatGPT", Kind: model.MetricService, Unit: model.UnitText, Enabled: true},
			},
		},
		Measurements: []model.Measurement{
			{
				NodeID: "n1", BackendID: "b1", ItemID: "service.netflix", Kind: model.MetricService, Unit: model.UnitText,
				Status: model.StatusSuccess, Evidence: "http_probe_full", ServiceRegion: "JP",
				ExitRegion: "US", UnlockRelation: model.UnlockRelationCrossRegion,
				HasText: true, Text: "完整解锁 · 目录地区 🇯🇵 日本",
			},
			{
				NodeID: "n1", BackendID: "b1", ItemID: "service.youtube", Kind: model.MetricService, Unit: model.UnitText,
				Status: model.StatusPartial, Evidence: "http_probe_originals", PartialLabel: "仅自制", ServiceRegion: "SG",
				ExitRegion: "US", UnlockRelation: model.UnlockRelationCrossRegion,
				HasText: true, Text: "仅自制 · SG",
			},
			{
				NodeID: "n1", BackendID: "b1", ItemID: "service.disney", Kind: model.MetricService, Unit: model.UnitText,
				Status: model.StatusSuccess, Evidence: "http_probe_full", ServiceRegion: "US",
				ExitRegion: "US", UnlockRelation: model.UnlockRelationNative,
				HasText: true, Text: "完整解锁 · US",
			},
			{
				NodeID: "n1", BackendID: "b1", ItemID: "service.chatgpt", Kind: model.MetricService, Unit: model.UnitText,
				Status: model.StatusRestricted, Evidence: "http_probe_restricted", ServiceRegion: "CN",
				ExitRegion: "203.0.113.99", UnlockRelation: model.UnlockRelationCrossRegion, // restricted must not get DNS? and raw IP must be masked
				HasText: true, Text: "地区受限",
			},
		},
	}

	zhView := BuildView(rs, model.NewPage(0, 10, 1), Options{Lang: "zh"})
	enView := BuildView(rs, model.NewPage(0, 10, 1), Options{Lang: "en"})

	// 1. Netflix full cross-region
	nfZH := zhView.Nodes[0].Metrics[0]
	nfEN := enView.Nodes[0].Metrics[0]
	if nfZH.UnlockLevel != model.UnlockFull || nfEN.UnlockLevel != model.UnlockFull {
		t.Fatalf("cross-region altered UnlockLevel: zh=%q en=%q", nfZH.UnlockLevel, nfEN.UnlockLevel)
	}
	if bg, _, _ := pal.metricBadge(nfZH); bg != pal.badgeDNSUnlock.bg {
		t.Fatalf("cross-region full unlock badge bg = %v, want badgeDNSUnlock %v", bg, pal.badgeDNSUnlock.bg)
	}
	if got := matrixValueLang(nfZH, true, "zh"); got != "解锁 🇯🇵 JP · DNS?" {
		t.Fatalf("netflix zh matrix = %q, want %q", got, "解锁 🇯🇵 JP · DNS?")
	}
	if got := matrixValueLang(nfEN, true, "en"); got != "Unlocked 🇯🇵 JP · DNS?" {
		t.Fatalf("netflix en matrix = %q, want %q", got, "Unlocked 🇯🇵 JP · DNS?")
	}
	if got := formatServiceSummaryLang(nfZH, "zh", false); got != "解锁 🇯🇵 JP · 跨区/DNS? (US→JP)" {
		t.Fatalf("netflix zh detail = %q", got)
	}
	if got := formatServiceSummaryLang(nfEN, "en", false); got != "Unlocked 🇯🇵 JP · DNS? (US→JP)" {
		t.Fatalf("netflix en detail = %q", got)
	}

	// 2. YouTube partial cross-region
	ytZH := zhView.Nodes[0].Metrics[1]
	ytEN := enView.Nodes[0].Metrics[1]
	if got := matrixValueLang(ytZH, true, "zh"); got != "仅自制 🇸🇬 SG · DNS?" {
		t.Fatalf("youtube zh matrix = %q", got)
	}
	if got := matrixValueLang(ytEN, true, "en"); got != "Originals 🇸🇬 SG · DNS?" {
		t.Fatalf("youtube en matrix = %q", got)
	}
	if bg, _, _ := pal.metricBadge(ytZH); bg != pal.badgePartial.bg {
		t.Fatalf("cross-region partial unlock changed badge color")
	}

	// 3. Disney native stays clean without DNS? and uses native badgeSuccess
	dsZH := zhView.Nodes[0].Metrics[2]
	if strings.Contains(matrixValueLang(dsZH, true, "zh"), "DNS?") {
		t.Fatalf("native unlock should not show DNS?: %q", matrixValueLang(dsZH, true, "zh"))
	}
	if bg, _, _ := pal.metricBadge(dsZH); bg != pal.badgeSuccess.bg {
		t.Fatalf("native full unlock badge bg = %v, want badgeSuccess %v", bg, pal.badgeSuccess.bg)
	}

	// 4. Restricted never shows DNS? and masks bogus IP in ExitRegion
	gptZH := zhView.Nodes[0].Metrics[3]
	if strings.Contains(matrixValueLang(gptZH, true, "zh"), "DNS?") {
		t.Fatalf("restricted unlock should not show DNS?: %q", matrixValueLang(gptZH, true, "zh"))
	}
	if strings.Contains(gptZH.ExitRegion, "203.0.113.99") {
		t.Fatalf("ExitRegion leaked IP under MaskIP: %q", gptZH.ExitRegion)
	}

	// 5. Re-localizing a ZH-built view directly into EN produces zero CJK and no double DNS?.
	directEN := applyViewOptions(zhView, Options{Lang: "en"})
	for _, m := range directEN.Nodes[0].Metrics {
		for _, field := range []string{m.Label, m.Summary, m.DisplayValue, m.Text, m.Reason} {
			if containsCJK(field) {
				t.Fatalf("direct EN %s leaked CJK: %q", m.ItemID, field)
			}
		}
		if strings.Count(m.Summary, "DNS?") > 1 {
			t.Fatalf("direct EN %s duplicated DNS?: %q", m.ItemID, m.Summary)
		}
	}
	enAll := lineText(AllLines(rs, Options{Lang: "en"}))
	if containsCJK(enAll) {
		t.Fatalf("cross-region EN AllLines leaked CJK:\n%s", enAll)
	}
	if !strings.Contains(enAll, "DNS? (US→JP)") || !strings.Contains(enAll, "DNS? (US→SG)") {
		t.Fatalf("cross-region EN AllLines missing route hints:\n%s", enAll)
	}
}

func TestCombinedMatrixTopologySingleNodeAndLegacyRenderWithinLimits(t *testing.T) {
	at := time.Date(2026, 12, 6, 15, 30, 0, 0, time.UTC)
	entry := netinfo.Network{Family: "IPv4", CIDR: "203.0.113.0/24", Country: "HK", ASN: 4515, Organization: "HKT"}
	exitUS := netinfo.Network{Family: "IPv4", CIDR: "198.51.100.0/24", Country: "US", ASN: 13335, Organization: "Cloudflare"}

	items := []model.TestItem{
		{ID: "latency.tcp", Label: "TCP 延迟", Kind: model.MetricLatency, Unit: model.UnitMillisecond, Enabled: true},
		{ID: "bandwidth.download", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Enabled: true},
		{ID: "bandwidth.upload", Label: "上传速度", Kind: model.MetricUpload, Unit: model.UnitMegabit, Enabled: true},
		{ID: "network.udp", Label: "UDP 类型", Kind: model.MetricTopology, Unit: model.UnitText, Enabled: true},
		{ID: "network.ip_risk", Label: "IP 风险", Kind: model.MetricTopology, Unit: model.UnitPercent, Enabled: true},
		{ID: "service.netflix", Label: "Netflix", Kind: model.MetricService, Unit: model.UnitText, Enabled: true},
		{ID: "service.youtube", Label: "YouTube", Kind: model.MetricService, Unit: model.UnitText, Enabled: true},
		{ID: "service.disney", Label: "Disney+", Kind: model.MetricService, Unit: model.UnitText, Enabled: true},
		{ID: "service.chatgpt", Label: "ChatGPT", Kind: model.MetricService, Unit: model.UnitText, Enabled: true},
		{ID: "topology.exit_v4", Label: "IPv4 出口", Kind: model.MetricTopology, Unit: model.UnitText, Enabled: true},
	}
	selected := make([]string, len(items))
	for i, it := range items {
		selected[i] = it.ID
	}

	// Build a dense 12-node combined matrix + topology report exercising every new badge + legacy rows.
	rs := model.ResultSet{
		TaskID: "t-full-upgrade", State: model.TaskPartial, GeneratedAt: at,
		NodeNames:     map[string]string{},
		NodeProtocols: map[string]string{},
		NodeEntrances: map[string][]netinfo.Network{},
		Backends:      []string{"b1"},
		BackendNames:  map[string]string{"b1": "本机"},
		SelectedItems: selected,
		Selection:     model.ItemSelection{Selected: selected, Offered: items},
	}
	natTypes := []struct {
		t string
		s model.MeasurementStatus
	}{
		{model.NATFullCone, model.StatusSuccess},
		{model.NATRestrictedCone, model.StatusSuccess},
		{model.NATPortRestrictedCone, model.StatusSuccess},
		{model.NATSymmetric, model.StatusSuccess},
		{model.NATUDPBlocked, model.StatusRestricted},
		{model.NATUnsupported, model.StatusUnsupported},
		{model.NATUnknown, model.StatusUnknown},
		{"", model.StatusSuccess}, // legacy udp_echo
	}
	for i := 0; i < 12; i++ {
		id := fmt.Sprintf("n%02d", i+1)
		rs.NodeOrder = append(rs.NodeOrder, id)
		rs.NodeNames[id] = fmt.Sprintf("US-Node-%02d", i+1)
		rs.NodeProtocols[id] = "vless"
		rs.NodeEntrances[id] = []netinfo.Network{entry}
		nt := natTypes[i%len(natTypes)]
		threads := 4
		if i%3 == 0 {
			threads = 1 // single-thread legacy
		} else if i%3 == 2 {
			threads = 8
		}
		var iq *model.IPQuality
		if i%4 != 3 { // every 4th node is legacy nil IPQuality
			score := float64((i * 22) % 95)
			ipType := []string{"residential", "hosting", "business", "mobile"}[i%4]
			iq = &model.IPQuality{Score: &score, IPType: ipType, Proxy: boolPtr(i%2 == 1), Tor: boolPtr(i%5 == 4)}
		}
		rs.Measurements = append(rs.Measurements,
			model.Measurement{NodeID: id, BackendID: "b1", ItemID: "latency.tcp", Kind: model.MetricLatency, Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: float64(35 + i*18)},
			model.Measurement{NodeID: id, BackendID: "b1", ItemID: "bandwidth.download", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: float64(180 + i*25), Threads: threads, Samples: []model.Sample{{Offset: time.Second, Value: 180}, {Offset: 2 * time.Second, Value: 220}}},
			model.Measurement{NodeID: id, BackendID: "b1", ItemID: "bandwidth.upload", Kind: model.MetricUpload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: float64(60 + i*10), Threads: threads},
			model.Measurement{NodeID: id, BackendID: "b1", ItemID: "network.udp", Kind: model.MetricTopology, Unit: model.UnitText, Status: nt.s, HasText: true, Text: "legacy", NATType: nt.t},
			model.Measurement{NodeID: id, BackendID: "b1", ItemID: "network.ip_risk", Kind: model.MetricTopology, Unit: model.UnitPercent, Status: model.StatusSuccess, HasValue: true, Value: float64((i * 22) % 95), IPQuality: iq},
			model.Measurement{NodeID: id, BackendID: "b1", ItemID: "service.netflix", Kind: model.MetricService, Unit: model.UnitText, Status: model.StatusSuccess, Evidence: "http_probe_full", ServiceRegion: "JP", ExitRegion: "US", UnlockRelation: model.UnlockRelationCrossRegion, HasText: true, Text: "完整解锁 · JP"},
			model.Measurement{NodeID: id, BackendID: "b1", ItemID: "service.youtube", Kind: model.MetricService, Unit: model.UnitText, Status: model.StatusSuccess, Evidence: "http_probe_full", ServiceRegion: "US", ExitRegion: "US", UnlockRelation: model.UnlockRelationNative, HasText: true, Text: "完整解锁 · US"},
			model.Measurement{NodeID: id, BackendID: "b1", ItemID: "service.disney", Kind: model.MetricService, Unit: model.UnitText, Status: model.StatusPartial, Evidence: "http_probe_originals", PartialLabel: "仅自制", ServiceRegion: "SG", ExitRegion: "US", UnlockRelation: model.UnlockRelationCrossRegion, HasText: true, Text: "仅自制 · SG"},
			model.Measurement{NodeID: id, BackendID: "b1", ItemID: "service.chatgpt", Kind: model.MetricService, Unit: model.UnitText, Status: model.StatusSuccess, Evidence: "http_probe_full", ServiceRegion: "US", HasText: true, Text: "完整解锁 · US"},
			model.Measurement{NodeID: id, BackendID: "b1", ItemID: "topology.exit_v4", Kind: model.MetricTopology, Unit: model.UnitText, Status: model.StatusSuccess, HasText: true, Text: exitUS.String(), Network: &exitUS},
		)
	}

	for _, lang := range []string{"zh", "en"} {
		for _, theme := range model.ReportThemes() {
			opts := Options{Lang: lang, Theme: theme, Scale: 2}
			page, err := RenderPage(rs, model.NewPage(0, 50, len(rs.NodeOrder)), opts)
			if err != nil {
				t.Fatalf("matrix+topo lang=%s theme=%s render: %v", lang, theme, err)
			}
			cfg, err := png.DecodeConfig(bytes.NewReader(page.PNG))
			if err != nil {
				t.Fatalf("matrix+topo lang=%s theme=%s decode: %v", lang, theme, err)
			}
			if cfg.Width <= 0 || cfg.Width > maxRenderWidth || cfg.Height <= 0 || cfg.Height > maxRenderHeight {
				t.Fatalf("matrix+topo lang=%s theme=%s size %dx%d out of limits (%dx%d)", lang, theme, cfg.Width, cfg.Height, maxRenderWidth, maxRenderHeight)
			}
		}
	}

	// Single-node rich sheet with all new metrics (both ZH and EN, all 4 themes).
	singleRS := rs
	singleRS.NodeOrder = []string{"n02"}
	for _, lang := range []string{"zh", "en"} {
		for _, theme := range model.ReportThemes() {
			opts := Options{Lang: lang, Theme: theme, Scale: 2}
			page, err := RenderPage(singleRS, model.NewPage(0, 10, 1), opts)
			if err != nil {
				t.Fatalf("single-node lang=%s theme=%s render: %v", lang, theme, err)
			}
			cfg, err := png.DecodeConfig(bytes.NewReader(page.PNG))
			if err != nil {
				t.Fatalf("single-node lang=%s theme=%s decode: %v", lang, theme, err)
			}
			if cfg.Width <= 0 || cfg.Width > maxRenderWidth || cfg.Height <= 0 || cfg.Height > maxRenderHeight {
				t.Fatalf("single-node lang=%s theme=%s size %dx%d out of limits", lang, theme, cfg.Width, cfg.Height)
			}
		}
	}

	// Verify EN AllLines on dense combined report has zero CJK and zero raw IP leaks.
	allEN := lineText(AllLines(rs, Options{Lang: "en"}))
	if containsCJK(allEN) {
		t.Fatalf("combined EN AllLines leaked CJK:\n%s", allEN)
	}
	if strings.Contains(allEN, "203.0.113.") || strings.Contains(allEN, "198.51.100.") {
		t.Fatalf("combined masked EN AllLines leaked raw IP:\n%s", allEN)
	}

	// Legacy nil/zero ResultSet renders cleanly without panics.
	legacyRS := model.ResultSet{
		TaskID: "t-legacy", State: model.TaskCompleted, GeneratedAt: at,
		NodeOrder:     []string{"n1", "n2"},
		NodeNames:     map[string]string{"n1": "Legacy-1", "n2": "Legacy-2"},
		Backends:      []string{"b1"},
		SelectedItems: []string{"bandwidth.download", "network.udp", "network.ip_risk", "service.netflix"},
		Measurements: []model.Measurement{
			{NodeID: "n1", BackendID: "b1", ItemID: "bandwidth.download", Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 50},
			{NodeID: "n1", BackendID: "b1", ItemID: "network.udp", Unit: model.UnitText, Status: model.StatusSuccess, HasText: true, Text: "FullCone"},
			{NodeID: "n1", BackendID: "b1", ItemID: "network.ip_risk", Unit: model.UnitPercent, Status: model.StatusSuccess, HasValue: true, Value: 22},
			{NodeID: "n1", BackendID: "b1", ItemID: "service.netflix", Unit: model.UnitText, Status: model.StatusSuccess, Evidence: "http_probe_full", ServiceRegion: "US"},
			{NodeID: "n2", BackendID: "b1", ItemID: "bandwidth.download", Status: model.StatusFailed},
			{NodeID: "n2", BackendID: "b1", ItemID: "network.udp", Status: model.StatusUnknown},
			{NodeID: "n2", BackendID: "b1", ItemID: "network.ip_risk", Status: model.StatusRestricted},
			{NodeID: "n2", BackendID: "b1", ItemID: "service.netflix", Status: model.StatusTimeout},
		},
	}
	if page, err := RenderPage(legacyRS, model.NewPage(0, 10, 2), Options{Lang: "en"}); err != nil {
		t.Fatalf("legacy render failed: %v", err)
	} else if _, err := png.Decode(bytes.NewReader(page.PNG)); err != nil {
		t.Fatalf("legacy PNG decode failed: %v", err)
	}
}
