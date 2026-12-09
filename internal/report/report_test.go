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

func boolPtr(v bool) *bool { return &v }

func TestCardClippingMatchesCompositedLayers(t *testing.T) {
	for _, theme := range model.ReportThemes() {
		pal := paletteFor(theme)
		for _, scale := range []int{1, 2} {
			for _, bounds := range []image.Rectangle{
				image.Rect(0, 0, 100*scale, 130*scale),               // whole card
				image.Rect(0, 42*scale, 100*scale, 65*scale),         // band through the opaque interior
				image.Rect(25*scale, 105*scale, 98*scale, 117*scale), // clipped lower corners and border
			} {
				got, want := image.NewRGBA(bounds), image.NewRGBA(bounds)
				sheetCanvas{img: got, pal: pal, scale: scale}.card(4, 6, 88, 105, 10)
				sheetCanvas{img: want, pal: pal, scale: scale}.roundRectBorder(4, 6, 88, 105, 10, pal.surface, pal.border)
				if !bytes.Equal(got.Pix, want.Pix) {
					t.Errorf("theme=%s scale=%d card pixels changed in %v", theme, scale, bounds)
				}
			}
		}
	}
}

func BenchmarkRenderNodeMatrix(b *testing.B) {
	view := model.ReportView{State: model.TaskCompleted, Page: model.NewPage(0, 40, 40)}
	for i := range 40 {
		view.Nodes = append(view.Nodes, model.NodeView{
			Name: fmt.Sprintf("🇭🇰 香港 %02d · Hong Kong · 中转线路", i+1), Protocol: "vless",
			Metrics: []model.MetricView{
				{ItemID: "latency.tcp", Label: "TCP 延迟", Status: model.StatusSuccess, DisplayValue: "38.50 ms"},
				{ItemID: "latency.http", Label: "HTTP 延迟", Status: model.StatusSuccess, DisplayValue: "120.00 ms"},
				{ItemID: "latency.loss", Label: "丢包率", Status: model.StatusSuccess, DisplayValue: "0%"},
			},
		})
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := RenderView(view); err != nil {
			b.Fatal(err)
		}
	}
}

func TestEmbeddedFontRendersChinese(t *testing.T) {
	face, err := loadedFont()
	if err != nil {
		t.Fatalf("parse embedded font: %v", err)
	}
	han := face.glyphIndex('香')
	if han == 0 {
		t.Fatal("embedded font has no glyph for 香")
	}
	ascii := face.glyphIndex('A')
	if ascii == 0 {
		t.Fatal("embedded font has no glyph for A")
	}
	hanMask := face.mask(han, 20)
	asciiMask := face.mask(ascii, 20)
	if ink(hanMask) == 0 {
		t.Fatal("Chinese glyph rasterized to an empty mask")
	}
	if ink(asciiMask) == 0 {
		t.Fatal("ASCII glyph rasterized to an empty mask")
	}
	if bytes.Equal(hanMask.alpha, asciiMask.alpha) && hanMask.w == asciiMask.w && hanMask.h == asciiMask.h {
		t.Fatal("Chinese and ASCII glyph masks are identical")
	}
	if face.measure("节点报告", 16) <= 0 {
		t.Fatal("measure returned no advance for Chinese text")
	}
	regMask := face.maskW(han, 28, weightRegular)
	boldMask := face.maskW(han, 28, weightBold)
	if ink(boldMask) <= ink(regMask) {
		t.Fatalf("expected Bold variable weight to have more ink than Regular: bold=%d regular=%d", ink(boldMask), ink(regMask))
	}
}

func TestFontBlendMaskExactRoundingAndCacheCap(t *testing.T) {
	// Verify exact nearest-integer rounding in blendMask (no dark truncation bias).
	dst := image.NewRGBA(image.Rect(0, 0, 2, 1))
	dst.SetRGBA(0, 0, color.RGBA{0, 0, 0, 255})
	dst.SetRGBA(1, 0, color.RGBA{10, 20, 30, 255})
	mask := &glyphMask{w: 2, h: 1, alpha: []uint8{128, 255}}
	blendMask(dst, 0, 0, mask, color.RGBA{255, 255, 255, 255})
	if got := dst.RGBAAt(0, 0); got.R != 128 || got.G != 128 || got.B != 128 {
		t.Fatalf("midpoint blend = %v, want {128 128 128 255}", got)
	}
	if got := dst.RGBAAt(1, 0); got.R != 255 || got.G != 255 || got.B != 255 {
		t.Fatalf("opaque blend = %v, want {255 255 255 255}", got)
	}

	// Verify cache capacity soft cap prevents unbounded growth.
	face, err := parseFont(embeddedFont)
	if err != nil {
		t.Fatalf("parseFont: %v", err)
	}
	face.cacheLimit = 8
	for r := rune('A'); r < rune('A'+20); r++ {
		_ = face.maskW(face.glyphIndex(r), 24, weightRegular)
	}
	if n := face.cacheLen(); n == 0 || n > face.cacheLimit {
		t.Fatalf("cacheLen = %d, want in (0, %d]", n, face.cacheLimit)
	}
}

func TestDisplayValueKeepsUnitsAndZero(t *testing.T) {
	cases := []struct {
		name string
		m    model.Measurement
		want string
	}{
		{"zero ms stays a value", model.Measurement{Unit: model.UnitMillisecond, HasValue: true, Value: 0, Status: model.StatusSuccess}, "0.00 ms"},
		{"latency rounding", model.Measurement{Unit: model.UnitMillisecond, HasValue: true, Value: 12.345}, "12.35 ms"},
		{"download", model.Measurement{Unit: model.UnitMegabit, HasValue: true, Value: 123.456}, "123.46 Mbps"},
		{"percent", model.Measurement{Unit: model.UnitPercent, HasValue: true, Value: 33.333}, "33.33%"},
		{"bool true", model.Measurement{Unit: model.UnitBoolean, HasValue: true, Value: 1}, "是"},
		{"bool false is a valid zero", model.Measurement{Unit: model.UnitBoolean, HasValue: true, Value: 0}, "否"},
		{"text observation", model.Measurement{Unit: model.UnitText, HasText: true, Text: "US"}, "US"},
		{"failed has no display value", model.Measurement{Unit: model.UnitMillisecond, Status: model.StatusFailed, Message: "dial failed"}, ""},
	}
	for _, tc := range cases {
		if got := DisplayValue(tc.m); got != tc.want {
			t.Errorf("%s: DisplayValue = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestLinesDistinguishZeroUnselectedAndFailed(t *testing.T) {
	result := sampleResult()
	// Default MaskIP (true) masks raw IP literals in diagnostics.
	lines := AllLines(result, Options{PageSize: 10})
	all := lineText(lines)
	for _, want := range []string{
		"TCP 延迟：成功 0.00 ms",
		"下载速度：失败（连接被拒绝）",
		"未选择：Netflix 可用性",
	} {
		if !strings.Contains(all, want) {
			t.Fatalf("masked report lines missing %q:\n%s", want, all)
		}
	}
	if strings.Contains(all, "127.0.0.1") {
		t.Fatalf("default masked report leaked raw IP:\n%s", all)
	}
	// The raw message stays available as the technical detail, masked by
	// default and preserved with MaskIP=false.
	detailOf := func(opts Options) string {
		for _, v := range BuildViews(result, opts) {
			for _, n := range v.Nodes {
				for _, m := range n.Metrics {
					if m.ItemID == "bandwidth.download" {
						return m.Detail
					}
				}
			}
		}
		return ""
	}
	if got := detailOf(Options{PageSize: 10}); got != "dial tcp 〔IPv4〕:9: connection refused" {
		t.Fatalf("masked technical detail = %q", got)
	}
	if got := detailOf(Options{PageSize: 10, MaskIP: boolPtr(false)}); got != "dial tcp 127.0.0.1:9: connection refused" {
		t.Fatalf("unmasked technical detail = %q", got)
	}
	if !hasLine(lines, "TCP 延迟：成功 0.00 ms", "success", model.StatusSuccess) {
		t.Fatal("valid zero was not rendered as a successful value")
	}
	if !hasLine(lines, "下载速度：失败", "failure", model.StatusFailed) {
		t.Fatal("failure was not rendered as a failure")
	}
	if !hasLine(lines, "未选择：", "muted", "") {
		t.Fatal("unselected items were not rendered as an unselected summary")
	}
}

func TestNodeStateReflectsItemOutcomes(t *testing.T) {
	// Mixed success + failure on the same node must read as partial, not
	// success: a dead node whose only kernel probe succeeded must not look
	// healthy when every selected detection item failed.
	cases := []struct {
		name      string
		statuses  []model.MeasurementStatus
		want      model.MeasurementStatus
		wantLabel string
	}{
		{"all success", []model.MeasurementStatus{model.StatusSuccess, model.StatusSuccess}, model.StatusSuccess, ""},
		{"mixed", []model.MeasurementStatus{model.StatusSuccess, model.StatusFailed}, model.StatusPartial, "部分失败"},
		{"all failed", []model.MeasurementStatus{model.StatusFailed, model.StatusTimeout}, model.StatusFailed, "失败"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rs := sampleResult()
			rs.Measurements = rs.Measurements[:0]
			for i, id := range rs.SelectedItems {
				rs.Measurements = append(rs.Measurements, model.Measurement{
					TaskID: "task-1", NodeID: "n1", BackendID: "b1", ItemID: id,
					Status: tc.statuses[i], HasValue: tc.statuses[i] == model.StatusSuccess,
				})
			}
			view := BuildView(rs, model.Page{Index: 0, Size: 10}, Options{Now: time.Unix(0, 0).UTC()})
			if len(view.Nodes) != 1 || view.Nodes[0].State != tc.want {
				t.Fatalf("node state = %v, want %v", view.Nodes[0].State, tc.want)
			}
			if tc.wantLabel != "" {
				lines := Lines(view)
				var found bool
				for _, line := range lines {
					if strings.HasPrefix(line.Text, "节点：") && strings.Contains(line.Text, tc.wantLabel) {
						found = true
					}
				}
				if !found {
					t.Fatalf("heading missing label %q:\n%s", tc.wantLabel, lineText(lines))
				}
			}
		})
	}
}

func TestSpeedBarsRequireRecordedSamples(t *testing.T) {
	pal := lightPalette()
	for _, scale := range []int{1, 2} {
		t.Run(fmt.Sprintf("scale_%dx", scale), func(t *testing.T) {
			result := sampleResult()
			var speed *model.Measurement
			for i := range result.Measurements {
				if result.Measurements[i].ItemID == "bandwidth.download" {
					speed = &result.Measurements[i]
					break
				}
			}
			if speed == nil {
				t.Fatal("missing speed fixture")
			}
			speed.Status = model.StatusSuccess
			speed.HasValue = true
			speed.Value = 3
			heights := map[bool]int{}
			for _, sampled := range []bool{false, true} {
				if sampled {
					speed.Samples = []model.Sample{{Offset: time.Second, Value: 2}, {Offset: 2 * time.Second, Value: 4}}
				}
				opts := Options{Scale: scale}
				pages, err := RenderPages(result, opts)
				if err != nil {
					t.Fatal(err)
				}
				img, err := png.Decode(bytes.NewReader(pages[0].PNG))
				if err != nil {
					t.Fatal(err)
				}
				wantW := singleNarrowWidth * scale
				if img.Bounds().Dx() != wantW {
					t.Fatalf("samples=%t: width = %d, want %d", sampled, img.Bounds().Dx(), wantW)
				}
				heights[sampled] = img.Bounds().Dy()
				// Inspect the speed plot box: headerH(108) + gap(16) + plotYOffset(98) = 222..328 (logical)
				plotAccent := 0
				for y := 228 * scale; y < 312*scale; y++ {
					for x := 90 * scale; x < (singleNarrowWidth-44)*scale; x++ {
						if color.RGBAModel.Convert(img.At(x, y)) == pal.speedDown {
							plotAccent++
						}
					}
				}
				if (plotAccent > 0) != sampled {
					t.Errorf("samples=%t, chart pixels=%d", sampled, plotAccent)
				}
			}
			if heights[false] >= heights[true] {
				t.Errorf("unsampled height (%d) should be more compact than sampled height (%d)", heights[false], heights[true])
			}
		})
	}
}

func TestRenderPagesProducesPNGWithExpectedSizeAndColors(t *testing.T) {
	pal := lightPalette()
	for _, tc := range []struct {
		name      string
		scale     int
		wantScale int
	}{
		{"explicit 1x", 1, 1},
		{"default 2x", 0, 2},
		{"explicit 2x", 2, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pages, err := RenderPages(sampleResult(), Options{PageSize: 10, Scale: tc.scale, Now: time.Unix(0, 0).UTC()})
			if err != nil {
				t.Fatalf("render: %v", err)
			}
			if len(pages) != 1 {
				t.Fatalf("pages = %d, want 1", len(pages))
			}
			if !bytes.HasPrefix(pages[0].PNG, []byte{0x89, 'P', 'N', 'G'}) {
				t.Fatal("output is not a PNG")
			}
			img, err := png.Decode(bytes.NewReader(pages[0].PNG))
			if err != nil {
				t.Fatalf("decode PNG: %v", err)
			}
			wantW := singleNarrowWidth * tc.wantScale
			if img.Bounds().Dx() != wantW {
				t.Fatalf("width = %d, want %d", img.Bounds().Dx(), wantW)
			}
			if img.Bounds().Dy() < pageMinH*tc.wantScale {
				t.Fatalf("height = %d, want >= %d", img.Bounds().Dy(), pageMinH*tc.wantScale)
			}
			if topAccent := color.RGBAModel.Convert(img.At(2, 1)); topAccent != pal.accent {
				t.Fatalf("header top accent bar = %v, want %v", topAccent, pal.accent)
			}
			if topSurface := color.RGBAModel.Convert(img.At(2, 8*tc.wantScale)); topSurface != pal.surface {
				t.Fatalf("header surface = %v, want %v", topSurface, pal.surface)
			}
			green, red, inked := 0, 0, 0
			for y := 0; y < img.Bounds().Dy(); y++ {
				for x := 0; x < img.Bounds().Dx(); x++ {
					c := color.RGBAModel.Convert(img.At(x, y)).(color.RGBA)
					if c.R < 250 || c.G < 250 || c.B < 250 {
						inked++
					}
					if c.G > 80 && c.G > c.R+30 && c.G > c.B+30 {
						green++
					}
					if c.R > 120 && c.R > c.G+40 && c.R > c.B+40 {
						red++
					}
				}
			}
			if inked < 500*tc.wantScale {
				t.Fatalf("rendered image has only %d non-white pixels", inked)
			}
			if green == 0 {
				t.Fatal("no green success text was rendered")
			}
			if red == 0 {
				t.Fatal("no red failure text was rendered")
			}
		})
	}
}

func TestPaginationSplitsNodesAcrossImages(t *testing.T) {
	result := sampleResult()
	result.NodeOrder = nil
	result.NodeNames = map[string]string{}
	result.Measurements = nil
	for i := 0; i < 45; i++ {
		id := "node-" + pad2(i)
		result.NodeOrder = append(result.NodeOrder, id)
		result.NodeNames[id] = "节点" + pad2(i)
		for _, itemID := range result.SelectedItems {
			result.Measurements = append(result.Measurements, model.Measurement{
				TaskID: result.TaskID, NodeID: id, BackendID: "b1", ItemID: itemID,
				Kind: model.MetricLatency, Unit: model.UnitMillisecond,
				Status: model.StatusSuccess, HasValue: true, Value: float64(i),
			})
		}
	}
	pages, err := RenderPages(result, Options{PageSize: 20})
	if err != nil {
		t.Fatalf("render pages: %v", err)
	}
	if len(pages) != 3 {
		t.Fatalf("pages = %d, want 3", len(pages))
	}
	views := BuildViews(result, Options{PageSize: 20})
	if len(views) != 3 {
		t.Fatalf("views = %d", len(views))
	}
	page0 := lineText(Lines(views[0]))
	if !strings.Contains(page0, "第 1/3 页") || !strings.Contains(page0, "节点00") || strings.Contains(page0, "节点20") {
		t.Fatalf("page 0 content is wrong:\n%s", page0)
	}
	page2 := lineText(Lines(views[2]))
	if !strings.Contains(page2, "第 3/3 页") || !strings.Contains(page2, "节点44") || strings.Contains(page2, "节点39") {
		t.Fatalf("page 2 content is wrong:\n%s", page2)
	}
	for i, page := range pages {
		if page.Index != i || page.Total != 3 {
			t.Fatalf("page meta = %+v", page)
		}
		if _, err := png.Decode(bytes.NewReader(page.PNG)); err != nil {
			t.Fatalf("page %d is not a PNG: %v", i, err)
		}
	}
}

func TestRenderEmptyResultAndLongFailureReason(t *testing.T) {
	result := model.ResultSet{
		TaskID: "task-empty", State: model.TaskFailed,
		Failure: &model.Failure{Code: "empty_node_set", Message: "没有可用的节点"},
	}
	pages, err := RenderPages(result, Options{})
	if err != nil {
		t.Fatalf("render empty: %v", err)
	}
	if len(pages) != 1 {
		t.Fatalf("pages = %d, want 1", len(pages))
	}
	if !strings.Contains(lineText(AllLines(result, Options{})), "没有可用的节点") {
		t.Fatal("task failure reason missing from empty report")
	}

	long := model.ResultSet{
		TaskID: "task-long", State: model.TaskPartial,
		NodeOrder: []string{"n1"}, NodeNames: map[string]string{"n1": "名字很长的节点"},
		Backends: []string{"b1"}, SelectedItems: []string{"bandwidth.download"},
		Selection: model.ItemSelection{
			Selected: []string{"bandwidth.download"},
			Offered:  []model.TestItem{{ID: "bandwidth.download", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Enabled: true}},
		},
		Measurements: []model.Measurement{{
			TaskID: "task-long", NodeID: "n1", BackendID: "b1", ItemID: "bandwidth.download",
			Unit: model.UnitMegabit, Status: model.StatusFailed,
			Message: strings.Repeat("节点拨号失败原因很长", 20),
		}},
	}
	pages, err = RenderPages(long, Options{PageSize: 5})
	if err != nil {
		t.Fatalf("render long reason: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(pages[0].PNG))
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds().Dy() <= pageMinH*2 {
		t.Fatalf("wrapped long reason did not grow the 2x image: height=%d", img.Bounds().Dy())
	}
}

func sampleResult() model.ResultSet {
	offered := []model.TestItem{
		{ID: "latency.tcp", Label: "TCP 延迟", Kind: model.MetricLatency, Unit: model.UnitMillisecond, Enabled: true},
		{ID: "bandwidth.download", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Enabled: true},
		{ID: "service.netflix", Label: "Netflix 可用性", Kind: model.MetricService, Unit: model.UnitText, Enabled: true},
	}
	return model.ResultSet{
		TaskID: "task-1", State: model.TaskPartial,
		NodeOrder: []string{"n1"}, NodeNames: map[string]string{"n1": "香港 01"},
		Backends:      []string{"b1"},
		SelectedItems: []string{"latency.tcp", "bandwidth.download"},
		Selection: model.ItemSelection{
			Selected: []string{"latency.tcp", "bandwidth.download"}, Offered: offered,
		},
		Measurements: []model.Measurement{
			{TaskID: "task-1", NodeID: "n1", BackendID: "b1", ItemID: "latency.tcp",
				Kind: model.MetricLatency, Unit: model.UnitMillisecond, Status: model.StatusSuccess,
				HasValue: true, Value: 0},
			{TaskID: "task-1", NodeID: "n1", BackendID: "b1", ItemID: "bandwidth.download",
				Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusFailed,
				Message: "dial tcp 127.0.0.1:9: connection refused"},
		},
	}
}

func hasLine(lines []Line, contains, kind string, status model.MeasurementStatus) bool {
	for _, line := range lines {
		if !strings.Contains(line.Text, contains) || line.Kind != kind {
			continue
		}
		if status != "" && line.Status != status {
			continue
		}
		return true
	}
	return false
}

func lineText(lines []Line) string {
	var b strings.Builder
	for _, line := range lines {
		b.WriteString(line.Text)
		b.WriteString("\n")
	}
	return b.String()
}

func ink(mask *glyphMask) int {
	if mask == nil {
		return 0
	}
	total := 0
	for _, a := range mask.alpha {
		total += int(a)
	}
	return total
}

func pad2(i int) string { return fmt.Sprintf("%02d", i) }

func TestTopologyGroupsNodesByPrefix(t *testing.T) {
	entry := netinfo.Network{Family: "IPv4", CIDR: "192.0.2.0/24", Country: "JP"}
	exit := netinfo.Network{Family: "IPv6", CIDR: "2001:db8:12::/48", Country: "US"}
	v := model.ReportView{}
	for _, name := range []string{"A", "B", "C"} {
		m := model.MetricView{ItemID: "topology.exit_v6", BackendID: "test"}
		if name != "C" {
			m.Network = &exit
		}
		v.Nodes = append(v.Nodes, model.NodeView{NodeID: name, Name: name, Entries: []netinfo.Network{entry}, Metrics: []model.MetricView{m}})
	}
	in, out := topologyRows(v)
	if len(in) != 1 || len(in[0].nodes) != 3 || len(in[0].exits) != 1 || len(out) != 3 {
		t.Fatalf("entry or exit count mismatch: %v %v", in, out)
	}

	// Masked networks (CIDR cleared) must still group cleanly by Country/ASN/Family.
	maskedEntry := cloneNetwork(entry, true)
	maskedExit := cloneNetwork(exit, true)
	vMasked := model.ReportView{}
	for _, name := range []string{"A", "B", "C"} {
		m := model.MetricView{ItemID: "topology.exit_v6", BackendID: "test"}
		if name != "C" {
			m.Network = &maskedExit
		}
		vMasked.Nodes = append(vMasked.Nodes, model.NodeView{NodeID: name, Name: name, Entries: []netinfo.Network{maskedEntry}, Metrics: []model.MetricView{m}})
	}
	inM, outM := topologyRows(vMasked)
	if len(inM) != 1 || len(inM[0].nodes) != 3 || len(inM[0].exits) != 1 || len(outM) != 3 {
		t.Fatalf("masked entry or exit count mismatch: %v %v", inM, outM)
	}
}

func TestUnlockCellUsesOnlyProductRegion(t *testing.T) {
	m := model.Measurement{ItemID: "service.chatgpt", Status: model.StatusUnknown, Message: "需要人机验证", SiteRegion: "JP"}
	if got := m.UnlockSummary(); got != "需验证" {
		t.Fatal(got)
	}
	m = model.Measurement{ItemID: "service.youtube", Status: model.StatusSuccess, Evidence: "video_time_advanced", ServiceRegion: "JP"}
	if got := m.UnlockSummary(); got != "解锁 🇯🇵 JP" {
		t.Fatal(got)
	}
}

func TestUnpaginatedLargeNodeSetRendersSinglePNG(t *testing.T) {
	result := sampleResult()
	result.NodeOrder = nil
	result.NodeNames = map[string]string{}
	result.NodeProtocols = map[string]string{}
	result.Measurements = nil
	const totalNodes = 300
	for i := 0; i < totalNodes; i++ {
		id := fmt.Sprintf("node-%03d", i)
		result.NodeOrder = append(result.NodeOrder, id)
		result.NodeNames[id] = fmt.Sprintf("🇭🇰 香港 %03d", i+1)
		result.NodeProtocols[id] = "vless"
		for _, itemID := range result.SelectedItems {
			result.Measurements = append(result.Measurements, model.Measurement{
				TaskID: result.TaskID, NodeID: id, BackendID: "b1", ItemID: itemID,
				Kind: model.MetricLatency, Unit: model.UnitMillisecond,
				Status: model.StatusSuccess, HasValue: true, Value: float64(20 + i%300),
			})
		}
	}
	// Default PageSize (0) and default Scale (2) renders all 300 nodes into a single 2x HiDPI PNG.
	start := time.Now()
	pages, err := RenderPages(result, Options{})
	if err != nil {
		t.Fatalf("render 300 nodes: %v", err)
	}
	if len(pages) != 1 || pages[0].Total != 1 || pages[0].NodeCount != totalNodes {
		t.Fatalf("pages = %d (total=%d nodes=%d), want 1 unpaginated page with %d nodes",
			len(pages), pages[0].Total, pages[0].NodeCount, totalNodes)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(pages[0].PNG))
	if err != nil {
		t.Fatalf("decode config: %v", err)
	}
	if cfg.Width < 780*2 {
		t.Fatalf("2x tall PNG width = %d, expected >= %d", cfg.Width, 780*2)
	}
	if cfg.Height < totalNodes*38*2 {
		t.Fatalf("2x tall PNG height = %d, expected >= %d", cfg.Height, totalNodes*38*2)
	}
	if _, err := png.Decode(bytes.NewReader(pages[0].PNG)); err != nil {
		t.Fatalf("decode full tall PNG: %v", err)
	}
	t.Logf("300-node 2x single PNG: %dx%d, %.1f KiB, rendered in %v",
		cfg.Width, cfg.Height, float64(len(pages[0].PNG))/1024.0, time.Since(start))
}

func TestHeightSafetyValveDowngradesTo1xWhenExceedingLimit(t *testing.T) {
	// 2700 nodes * 38 logical px = ~102,800 logical px -> ~205,600 physical px at 2x
	// (> maxRenderHeight 200,000), so the safety valve must gracefully fall back to 1x.
	const totalNodes = 2700
	view := model.ReportView{
		Title: "超大节点安全阀测试", State: model.TaskCompleted,
		BackendNames: map[string]string{"b1": "本机"},
		Page:         model.NewPage(0, totalNodes, totalNodes),
		GeneratedAt:  time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC),
		Nodes:        make([]model.NodeView, totalNodes),
	}
	for i := range totalNodes {
		view.Nodes[i] = model.NodeView{
			NodeID: fmt.Sprintf("n%d", i), Name: fmt.Sprintf("N%04d", i+1), Protocol: "vless",
			State: model.StatusSuccess,
			Metrics: []model.MetricView{
				{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 42, DisplayValue: "42.00 ms"},
			},
		}
	}
	data, err := RenderViewWithOptions(view, Options{Scale: 2})
	if err != nil {
		t.Fatalf("RenderViewWithOptions(2700 nodes): %v", err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("DecodeConfig: %v", err)
	}
	if cfg.Width != 780 {
		t.Fatalf("expected graceful 1x downgrade width=780, got %d", cfg.Width)
	}
	if cfg.Height <= maxRenderHeight/2 || cfg.Height > maxRenderHeight {
		t.Fatalf("downgraded height = %d, expected within (%d, %d]", cfg.Height, maxRenderHeight/2, maxRenderHeight)
	}
}

func TestSingleNodeCompactWidths(t *testing.T) {
	at := time.Date(2026, 12, 2, 10, 30, 0, 0, time.UTC)
	mkView := func(metrics ...model.MetricView) model.ReportView {
		return model.ReportView{
			Title:        "汐音测试报告",
			State:        model.TaskCompleted,
			BackendNames: map[string]string{"b1": "上海"},
			Page:         model.NewPage(0, 10, 1),
			GeneratedAt:  at,
			Nodes:        []model.NodeView{{NodeID: "n1", Name: "🇭🇰 香港 01", Protocol: "vless", Metrics: metrics}},
		}
	}
	down := model.MetricView{
		ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度",
		Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 53.61, DisplayValue: "53.61 Mbps",
		Samples: []model.Sample{{Offset: time.Second, Value: 52.4}, {Offset: 2 * time.Second, Value: 54.79}},
	}
	up := model.MetricView{
		ItemID: "bandwidth.upload", BackendID: "b1", Label: "上传速度",
		Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 41.2, DisplayValue: "41.20 Mbps",
		Samples: []model.Sample{{Offset: time.Second, Value: 39.1}, {Offset: 2 * time.Second, Value: 43.3}},
	}
	tcp := model.MetricView{
		ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟",
		Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 42.5, DisplayValue: "42.50 ms",
	}

	for _, tc := range []struct {
		name      string
		view      model.ReportView
		scale     int
		wantScale int
		wantBaseW int
	}{
		{"1x single download only", mkView(down), 1, 1, singleNarrowWidth},
		{"1x non-speed only", mkView(tcp), 1, 1, singleNarrowWidth},
		{"1x dual speed download+upload", mkView(down, up, tcp), 1, 1, singleWideWidth},
		{"default 2x single download only", mkView(down), 0, 2, singleNarrowWidth},
		{"default 2x dual speed download+upload", mkView(down, up, tcp), 0, 2, singleWideWidth},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, err := RenderViewWithOptions(tc.view, Options{Scale: tc.scale})
			if err != nil {
				t.Fatalf("RenderViewWithOptions: %v", err)
			}
			cfg, err := png.DecodeConfig(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("DecodeConfig: %v", err)
			}
			wantW := tc.wantBaseW * tc.wantScale
			if cfg.Width != wantW {
				t.Fatalf("width = %d, want %d", cfg.Width, wantW)
			}
		})
	}
}

func TestLightAndDarkThemesAcrossAllReportLayouts(t *testing.T) {
	at := time.Date(2026, 12, 2, 10, 30, 0, 0, time.UTC)
	entry := netinfo.Network{Family: "IPv4", CIDR: "203.0.113.0/24", Country: "HK", ASN: 4515, Organization: "HKT"}
	exit := netinfo.Network{Family: "IPv4", CIDR: "198.51.100.0/24", Country: "JP", ASN: 2914, Organization: "NTT"}
	backends := map[string]string{"b1": "上海"}

	cases := map[string]model.ReportView{
		"single": {
			Title: "汐音测试报告", State: model.TaskCompleted, BackendNames: backends, Page: model.NewPage(0, 10, 1), GeneratedAt: at,
			Nodes: []model.NodeView{{NodeID: "n1", Name: "🇭🇰 香港 01", Protocol: "vless", Metrics: []model.MetricView{
				{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 35, DisplayValue: "35.00 ms"},
			}}},
		},
		"matrix": {
			Title: "汐音测试报告", State: model.TaskCompleted, BackendNames: backends, Page: model.NewPage(0, 10, 2), GeneratedAt: at,
			Nodes: []model.NodeView{
				{NodeID: "n1", Name: "🇭🇰 香港 01", Protocol: "vless", Metrics: []model.MetricView{{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 35, DisplayValue: "35.00 ms"}}},
				{NodeID: "n2", Name: "🇯🇵 东京 01", Protocol: "trojan", Metrics: []model.MetricView{{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 65, DisplayValue: "65.00 ms"}}},
			},
		},
		"topology-standalone": {
			Title: "汐音测试报告", State: model.TaskCompleted, BackendNames: backends, Page: model.NewPage(0, 10, 2), GeneratedAt: at,
			Nodes: []model.NodeView{
				{NodeID: "n1", Name: "🇭🇰 香港 01", Entries: []netinfo.Network{entry}, Metrics: []model.MetricView{{ItemID: "topology.exit_v4", BackendID: "b1", Label: "IPv4 出口", Status: model.StatusSuccess, Network: &exit}}},
				{NodeID: "n2", Name: "🇯🇵 东京 01", Entries: []netinfo.Network{entry}, Metrics: []model.MetricView{{ItemID: "topology.exit_v4", BackendID: "b1", Label: "IPv4 出口", Status: model.StatusSuccess, Network: &exit}}},
			},
		},
		"matrix-plus-topology": {
			Title: "汐音测试报告", State: model.TaskCompleted, BackendNames: backends, Page: model.NewPage(0, 10, 2), GeneratedAt: at,
			Nodes: []model.NodeView{
				{NodeID: "n1", Name: "🇭🇰 香港 01", Protocol: "vless", Entries: []netinfo.Network{entry}, Metrics: []model.MetricView{
					{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 35, DisplayValue: "35.00 ms"},
					{ItemID: "topology.exit_v4", BackendID: "b1", Label: "IPv4 出口", Status: model.StatusSuccess, Network: &exit},
				}},
				{NodeID: "n2", Name: "🇯🇵 东京 01", Protocol: "trojan", Entries: []netinfo.Network{entry}, Metrics: []model.MetricView{
					{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 65, DisplayValue: "65.00 ms"},
					{ItemID: "topology.exit_v4", BackendID: "b1", Label: "IPv4 出口", Status: model.StatusSuccess, Network: &exit},
				}},
			},
		},
	}

	for _, theme := range model.ReportThemes() {
		pal := paletteFor(theme)
		for name, view := range cases {
			t.Run(theme+"/"+name, func(t *testing.T) {
				data, err := RenderViewWithOptions(view, Options{Theme: theme})
				if err != nil {
					t.Fatalf("RenderViewWithOptions(%s, %s): %v", theme, name, err)
				}
				img, err := png.Decode(bytes.NewReader(data))
				if err != nil {
					t.Fatalf("decode(%s, %s): %v", theme, name, err)
				}
				// Top 5pt gradient brand ribbon starts at pal.accent (left) and finishes at pal.accent3 (right).
				leftRibbon := color.RGBAModel.Convert(img.At(0, 1))
				if leftRibbon != pal.accent {
					t.Errorf("%s/%s left ribbon pixel = %v, want %v", theme, name, leftRibbon, pal.accent)
				}
				rightRibbon := color.RGBAModel.Convert(img.At(img.Bounds().Dx()-1, 1))
				if rightRibbon != pal.accent3 {
					t.Errorf("%s/%s right ribbon pixel = %v, want %v", theme, name, rightRibbon, pal.accent3)
				}
				// Header ambient wash transitions from headerGradStart (left) to headerGradEnd (right).
				leftHeader := color.RGBAModel.Convert(img.At(0, 16))
				if leftHeader != pal.headerGradStart {
					t.Errorf("%s/%s left header pixel = %v, want %v", theme, name, leftHeader, pal.headerGradStart)
				}
				rightHeader := color.RGBAModel.Convert(img.At(img.Bounds().Dx()-1, 16))
				if rightHeader != pal.headerGradEnd {
					t.Errorf("%s/%s right header pixel = %v, want %v", theme, name, rightHeader, pal.headerGradEnd)
				}
				// Bottom-right outer margin must be cleared to the theme paper color.
				bottomCorner := color.RGBAModel.Convert(img.At(img.Bounds().Dx()-3, img.Bounds().Dy()-3))
				if bottomCorner != pal.paper {
					t.Errorf("%s/%s paper pixel = %v, want %v", theme, name, bottomCorner, pal.paper)
				}
			})
		}
	}
}

func TestUnifiedPacketLossSemantics(t *testing.T) {
	for _, theme := range model.ReportThemes() {
		pal := paletteFor(theme)
		for _, tc := range []struct {
			pct      float64
			wantTone color.RGBA
			wantBg   color.RGBA
		}{
			{0, pal.success, pal.badgeSuccess.bg},
			{10, pal.partial, pal.badgePartial.bg},
			{49.9, pal.partial, pal.badgePartial.bg},
			{50, pal.failure, pal.badgeFailure.bg},
			{100, pal.failure, pal.badgeFailure.bg},
		} {
			if got := pal.lossTone(tc.pct); got != tc.wantTone {
				t.Errorf("theme=%s lossTone(%.1f) = %v, want %v", theme, tc.pct, got, tc.wantTone)
			}
			bg, _, _ := pal.metricBadge(model.MetricView{
				ItemID: "latency.loss", Status: model.StatusSuccess, HasValue: true, Value: tc.pct,
			})
			if bg != tc.wantBg {
				t.Errorf("theme=%s metricBadge(loss=%.1f) bg = %v, want %v", theme, tc.pct, bg, tc.wantBg)
			}
		}
	}
}

func TestSemanticUnlockBadgesAndMetricViewFields(t *testing.T) {
	rs := model.ResultSet{
		TaskID: "task-unlock", State: model.TaskCompleted,
		NodeOrder:     []string{"n1", "n2"},
		NodeNames:     map[string]string{"n1": "🇭🇰 香港 01", "n2": "🇺🇸 洛杉矶 01"},
		NodeProtocols: map[string]string{"n1": "vless", "n2": "trojan"},
		Backends:      []string{"b1"},
		SelectedItems: []string{"service.netflix", "service.youtube", "service.chatgpt", "service.claude", "service.disney"},
		Selection: model.ItemSelection{
			Selected: []string{"service.netflix", "service.youtube", "service.chatgpt", "service.claude", "service.disney"},
			Offered: []model.TestItem{
				{ID: "service.netflix", Label: "Netflix", Kind: model.MetricService, Unit: model.UnitText, Enabled: true},
				{ID: "service.youtube", Label: "YouTube", Kind: model.MetricService, Unit: model.UnitText, Enabled: true},
				{ID: "service.chatgpt", Label: "ChatGPT", Kind: model.MetricService, Unit: model.UnitText, Enabled: true},
				{ID: "service.claude", Label: "Claude", Kind: model.MetricService, Unit: model.UnitText, Enabled: true},
				{ID: "service.disney", Label: "Disney+", Kind: model.MetricService, Unit: model.UnitText, Enabled: true},
			},
		},
		Measurements: []model.Measurement{
			{TaskID: "task-unlock", NodeID: "n1", BackendID: "b1", ItemID: "service.netflix", Kind: model.MetricService, Unit: model.UnitText, Status: model.StatusPartial, Evidence: "http_probe_originals", ServiceRegion: "HK", RegionSource: "目录地区", HasText: true, Text: "仅自制剧 · HK"},
			{TaskID: "task-unlock", NodeID: "n1", BackendID: "b1", ItemID: "service.youtube", Kind: model.MetricService, Unit: model.UnitText, Status: model.StatusSuccess, Evidence: "http_probe_full", ServiceRegion: "HK", RegionSource: "网页市场", HasText: true, Text: "完整解锁 · HK"},
			{TaskID: "task-unlock", NodeID: "n1", BackendID: "b1", ItemID: "service.chatgpt", Kind: model.MetricService, Unit: model.UnitText, Status: model.StatusRestricted, Evidence: "http_probe_restricted", SiteRegion: "HK", HasText: true, Text: "地区受限"},
			{TaskID: "task-unlock", NodeID: "n1", BackendID: "b1", ItemID: "service.claude", Kind: model.MetricService, Unit: model.UnitText, Status: model.StatusUnknown, Message: "触发限流 (HTTP 429)", SiteRegion: "HK"},
			{TaskID: "task-unlock", NodeID: "n1", BackendID: "b1", ItemID: "service.disney", Kind: model.MetricService, Unit: model.UnitText, Status: model.StatusTimeout, Message: "请求超时"},

			{TaskID: "task-unlock", NodeID: "n2", BackendID: "b1", ItemID: "service.netflix", Kind: model.MetricService, Unit: model.UnitText, Status: model.StatusSuccess, Evidence: "http_probe_full", ServiceRegion: "US", RegionSource: "目录地区", HasText: true, Text: "完整解锁 · US"},
			{TaskID: "task-unlock", NodeID: "n2", BackendID: "b1", ItemID: "service.youtube", Kind: model.MetricService, Unit: model.UnitText, Status: model.StatusFailed, Message: "连接被重置"},
			{TaskID: "task-unlock", NodeID: "n2", BackendID: "b1", ItemID: "service.chatgpt", Kind: model.MetricService, Unit: model.UnitText, Status: model.StatusSuccess, Evidence: "http_probe_full", ServiceRegion: "US", SiteRegion: "US", HasText: true, Text: "可用"},
			{TaskID: "task-unlock", NodeID: "n2", BackendID: "b1", ItemID: "service.claude", Kind: model.MetricService, Unit: model.UnitText, Status: model.StatusSuccess, Evidence: "http_probe_full", ServiceRegion: "US", HasText: true, Text: "可用"},
			{TaskID: "task-unlock", NodeID: "n2", BackendID: "b1", ItemID: "service.disney", Kind: model.MetricService, Unit: model.UnitText, Status: model.StatusSuccess, Evidence: "http_probe_full", ServiceRegion: "US", HasText: true, Text: "可用"},
		},
	}

	view := BuildView(rs, model.NewPage(0, 10, 2), Options{})
	nf := view.Nodes[0].Metrics[0]
	if nf.ServiceRegion != "HK" || nf.RegionSource != "目录地区" || nf.Evidence != "http_probe_originals" || nf.UnlockLevel != model.UnlockPartial {
		t.Fatalf("netflix MetricView unlock fields = %+v", nf)
	}
	cg := view.Nodes[0].Metrics[2]
	if cg.SiteRegion != "HK" || cg.UnlockLevel != model.UnlockRestricted {
		t.Fatalf("chatgpt MetricView unlock fields = %+v", cg)
	}
	cl := view.Nodes[0].Metrics[3]
	if cl.UnlockLevel != model.UnlockRateLimited {
		t.Fatalf("claude UnlockLevel = %q, want %q", cl.UnlockLevel, model.UnlockRateLimited)
	}
	ds := view.Nodes[0].Metrics[4]
	if ds.UnlockLevel != model.UnlockTimeout {
		t.Fatalf("disney UnlockLevel = %q, want %q", ds.UnlockLevel, model.UnlockTimeout)
	}

	// Verify distinct badge colors across semantic unlock levels in all 4 themes.
	for _, theme := range model.ReportThemes() {
		pal := paletteFor(theme)
		fullBg, _, _ := pal.metricBadge(view.Nodes[0].Metrics[1])
		partialBg, _, _ := pal.metricBadge(nf)
		restrictedBg, _, _ := pal.metricBadge(cg)
		rateBg, _, _ := pal.metricBadge(cl)
		timeoutBg, _, _ := pal.metricBadge(ds)
		failBg, _, _ := pal.metricBadge(view.Nodes[1].Metrics[1])
		if fullBg != pal.badgeSuccess.bg || partialBg != pal.badgePartial.bg ||
			restrictedBg != pal.badgeRestricted.bg || rateBg != pal.badgeRateLimited.bg ||
			timeoutBg != pal.badgeTimeout.bg || failBg != pal.badgeFailure.bg {
			t.Fatalf("theme=%s unlock badge mapping mismatch", theme)
		}
		if fullBg == partialBg || partialBg == restrictedBg || restrictedBg == rateBg || rateBg == failBg {
			t.Fatalf("theme=%s unlock badges must have distinct semantic colors", theme)
		}

		// Render both themes to PNG cleanly.
		pngBytes, err := RenderViewWithOptions(view, Options{Theme: theme})
		if err != nil {
			t.Fatalf("RenderViewWithOptions(%s): %v", theme, err)
		}
		if _, err := png.Decode(bytes.NewReader(pngBytes)); err != nil {
			t.Fatalf("decode(%s): %v", theme, err)
		}
	}

	lines := lineText(Lines(view))
	if !strings.Contains(lines, "Netflix：部分解锁 仅自制 🇭🇰 HK") {
		t.Fatalf("Lines missing partial unlock label:\n%s", lines)
	}
}

func TestCustomTitleBrandFooterAndHideColumns(t *testing.T) {
	entry := netinfo.Network{Family: "IPv4", CIDR: "203.0.113.0/24", Country: "HK", ASN: 4515, Organization: "HKT"}
	exit := netinfo.Network{Family: "IPv4", CIDR: "198.51.100.0/24", Country: "JP", ASN: 2914, Organization: "NTT"}
	rs := model.ResultSet{
		TaskID: "task-custom", State: model.TaskCompleted,
		NodeOrder:     []string{"n1", "n2"},
		NodeNames:     map[string]string{"n1": "🇭🇰 香港 01", "n2": "🇯🇵 东京 01"},
		NodeProtocols: map[string]string{"n1": "vless", "n2": "trojan"},
		NodeEntrances: map[string][]netinfo.Network{"n1": {entry}, "n2": {entry}},
		Backends:      []string{"b1"},
		SelectedItems: []string{"latency.tcp", "latency.http", "bandwidth.download", "topology.exit_v4"},
		Selection: model.ItemSelection{
			Selected: []string{"latency.tcp", "latency.http", "bandwidth.download", "topology.exit_v4"},
			Offered: []model.TestItem{
				{ID: "latency.tcp", Label: "TCP 延迟", Kind: model.MetricLatency, Unit: model.UnitMillisecond, Enabled: true},
				{ID: "latency.http", Label: "HTTP 延迟", Kind: model.MetricLatency, Unit: model.UnitMillisecond, Enabled: true},
				{ID: "bandwidth.download", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Enabled: true},
				{ID: "topology.exit_v4", Label: "IPv4 出口", Kind: model.MetricTopology, Unit: model.UnitIP, Enabled: true},
			},
		},
		Measurements: []model.Measurement{
			{TaskID: "task-custom", NodeID: "n1", BackendID: "b1", ItemID: "latency.tcp", Kind: model.MetricLatency, Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 30},
			{TaskID: "task-custom", NodeID: "n1", BackendID: "b1", ItemID: "latency.http", Kind: model.MetricLatency, Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 90},
			{TaskID: "task-custom", NodeID: "n1", BackendID: "b1", ItemID: "bandwidth.download", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 150},
			{TaskID: "task-custom", NodeID: "n1", BackendID: "b1", ItemID: "topology.exit_v4", Kind: model.MetricTopology, Unit: model.UnitIP, Status: model.StatusSuccess, Network: &exit},
			{TaskID: "task-custom", NodeID: "n2", BackendID: "b1", ItemID: "latency.tcp", Kind: model.MetricLatency, Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 60},
			{TaskID: "task-custom", NodeID: "n2", BackendID: "b1", ItemID: "latency.http", Kind: model.MetricLatency, Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 140},
			{TaskID: "task-custom", NodeID: "n2", BackendID: "b1", ItemID: "bandwidth.download", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 220},
			{TaskID: "task-custom", NodeID: "n2", BackendID: "b1", ItemID: "topology.exit_v4", Kind: model.MetricTopology, Unit: model.UnitIP, Status: model.StatusSuccess, Network: &exit},
		},
	}

	opts := Options{
		Title:       "晚高峰专享评测",
		Brand:       "AcmeNet",
		Footer:      "内部评测 · 禁止外传",
		Theme:       model.ReportThemeDark,
		HideColumns: []string{"protocol", "entry", "exit", "latency.http"},
	}
	view := BuildView(rs, model.NewPage(0, 10, 2), opts)
	if view.Title != "晚高峰专享评测" {
		t.Fatalf("title = %q", view.Title)
	}
	for _, n := range view.Nodes {
		if n.Protocol != "" || n.Entrance != "" || len(n.Entries) != 0 {
			t.Fatalf("protocol/entry were not hidden: %+v", n)
		}
		if len(n.Metrics) != 2 {
			t.Fatalf("expected 2 remaining metrics (tcp, download), got %d: %+v", len(n.Metrics), n.Metrics)
		}
		for _, m := range n.Metrics {
			if m.ItemID == "latency.http" || m.ItemID == "topology.exit_v4" {
				t.Fatalf("hidden metric leaked into view: %s", m.ItemID)
			}
		}
	}

	fullPages, err := RenderPages(rs, Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	hiddenPages, err := RenderPages(rs, Options{Scale: 1, Title: opts.Title, Brand: opts.Brand, Footer: opts.Footer, Theme: opts.Theme, HideColumns: opts.HideColumns})
	if err != nil {
		t.Fatal(err)
	}
	fullCfg, _ := png.DecodeConfig(bytes.NewReader(fullPages[0].PNG))
	hiddenCfg, _ := png.DecodeConfig(bytes.NewReader(hiddenPages[0].PNG))
	if hiddenCfg.Width >= fullCfg.Width || hiddenCfg.Height >= fullCfg.Height {
		t.Fatalf("hiding protocol/entry/exit/http should produce a more compact image: hidden=%dx%d full=%dx%d",
			hiddenCfg.Width, hiddenCfg.Height, fullCfg.Width, fullCfg.Height)
	}

	// Verify standalone topology and unlock matrix honor custom Title/Brand/Footer without panic.
	topoOnly, err := RenderPages(rs, Options{
		Title:       "定制拓扑图",
		Brand:       "MyISP",
		Footer:      "页脚测试",
		HideColumns: []string{"latency.tcp", "latency.http", "bandwidth.download"},
	})
	if err != nil {
		t.Fatalf("render custom standalone topology: %v", err)
	}
	if _, err := png.Decode(bytes.NewReader(topoOnly[0].PNG)); err != nil {
		t.Fatalf("decode custom standalone topology: %v", err)
	}
}

func TestNodeSortingAcrossPages(t *testing.T) {
	rs := model.ResultSet{
		TaskID: "task-sort", State: model.TaskCompleted,
		NodeOrder: []string{"n1", "n2", "n3", "n4"},
		NodeNames: map[string]string{
			"n1": "Charlie",
			"n2": "Alpha",
			"n3": "Delta",
			"n4": "Bravo",
		},
		Backends:      []string{"b1"},
		SelectedItems: []string{"latency.tcp", "bandwidth.download", "bandwidth.upload", "service.netflix", "service.youtube"},
		Selection: model.ItemSelection{
			Selected: []string{"latency.tcp", "bandwidth.download", "bandwidth.upload", "service.netflix", "service.youtube"},
			Offered: []model.TestItem{
				{ID: "latency.tcp", Label: "TCP 延迟", Kind: model.MetricLatency, Unit: model.UnitMillisecond, Enabled: true},
				{ID: "bandwidth.download", Label: "下载", Kind: model.MetricDownload, Unit: model.UnitMegabit, Enabled: true},
				{ID: "bandwidth.upload", Label: "上传", Kind: model.MetricUpload, Unit: model.UnitMegabit, Enabled: true},
				{ID: "service.netflix", Label: "Netflix", Kind: model.MetricService, Unit: model.UnitText, Enabled: true},
				{ID: "service.youtube", Label: "YouTube", Kind: model.MetricService, Unit: model.UnitText, Enabled: true},
			},
		},
		Measurements: []model.Measurement{
			// n1: 120ms, 50 down, 80 up, 1 full + 1 partial
			{NodeID: "n1", BackendID: "b1", ItemID: "latency.tcp", Kind: model.MetricLatency, Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 120},
			{NodeID: "n1", BackendID: "b1", ItemID: "bandwidth.download", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 50},
			{NodeID: "n1", BackendID: "b1", ItemID: "bandwidth.upload", Kind: model.MetricUpload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 80},
			{NodeID: "n1", BackendID: "b1", ItemID: "service.netflix", Kind: model.MetricService, Status: model.StatusPartial, Evidence: "http_probe_originals"},
			{NodeID: "n1", BackendID: "b1", ItemID: "service.youtube", Kind: model.MetricService, Status: model.StatusSuccess, Evidence: "http_probe_full"},
			// n2: failed latency, 300 down, 20 up, 2 full
			{NodeID: "n2", BackendID: "b1", ItemID: "latency.tcp", Kind: model.MetricLatency, Unit: model.UnitMillisecond, Status: model.StatusFailed},
			{NodeID: "n2", BackendID: "b1", ItemID: "bandwidth.download", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 300},
			{NodeID: "n2", BackendID: "b1", ItemID: "bandwidth.upload", Kind: model.MetricUpload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 20},
			{NodeID: "n2", BackendID: "b1", ItemID: "service.netflix", Kind: model.MetricService, Status: model.StatusSuccess, Evidence: "http_probe_full"},
			{NodeID: "n2", BackendID: "b1", ItemID: "service.youtube", Kind: model.MetricService, Status: model.StatusSuccess, Evidence: "http_probe_full"},
			// n3: 35ms, 180 down, failed up, 0 unlocks
			{NodeID: "n3", BackendID: "b1", ItemID: "latency.tcp", Kind: model.MetricLatency, Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 35},
			{NodeID: "n3", BackendID: "b1", ItemID: "bandwidth.download", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 180},
			{NodeID: "n3", BackendID: "b1", ItemID: "bandwidth.upload", Kind: model.MetricUpload, Unit: model.UnitMegabit, Status: model.StatusFailed},
			{NodeID: "n3", BackendID: "b1", ItemID: "service.netflix", Kind: model.MetricService, Status: model.StatusRestricted},
			{NodeID: "n3", BackendID: "b1", ItemID: "service.youtube", Kind: model.MetricService, Status: model.StatusFailed},
			// n4: 75ms, failed down, 150 up, 1 full
			{NodeID: "n4", BackendID: "b1", ItemID: "latency.tcp", Kind: model.MetricLatency, Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 75},
			{NodeID: "n4", BackendID: "b1", ItemID: "bandwidth.download", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusTimeout},
			{NodeID: "n4", BackendID: "b1", ItemID: "bandwidth.upload", Kind: model.MetricUpload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 150},
			{NodeID: "n4", BackendID: "b1", ItemID: "service.netflix", Kind: model.MetricService, Status: model.StatusSuccess, Evidence: "http_probe_full"},
			{NodeID: "n4", BackendID: "b1", ItemID: "service.youtube", Kind: model.MetricService, Status: model.StatusRestricted},
		},
	}

	cases := []struct {
		sortBy string
		want   []string
	}{
		{model.SortOriginal, []string{"n1", "n2", "n3", "n4"}},
		{model.SortName, []string{"n2", "n4", "n1", "n3"}},
		{model.SortLatencyAsc, []string{"n3", "n4", "n1", "n2"}},
		{model.SortDownloadDesc, []string{"n2", "n3", "n1", "n4"}},
		{model.SortUploadDesc, []string{"n4", "n1", "n2", "n3"}},
		{model.SortUnlocksDesc, []string{"n2", "n1", "n4", "n3"}},
	}

	for _, tc := range cases {
		t.Run(tc.sortBy, func(t *testing.T) {
			// Paginate 2 per page to confirm sorting occurs before pagination.
			views := BuildViews(rs, Options{PageSize: 2, SortBy: tc.sortBy})
			if len(views) != 2 {
				t.Fatalf("views = %d, want 2", len(views))
			}
			var got []string
			for _, v := range views {
				for _, n := range v.Nodes {
					got = append(got, n.NodeID)
				}
			}
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("sort %s = %v, want %v", tc.sortBy, got, tc.want)
			}
		})
	}

	// Render sorted PNG to confirm active sort badge renders cleanly.
	pages, err := RenderPages(rs, Options{SortBy: model.SortLatencyAsc})
	if err != nil {
		t.Fatalf("RenderPages(sorted): %v", err)
	}
	if _, err := png.Decode(bytes.NewReader(pages[0].PNG)); err != nil {
		t.Fatalf("decode sorted PNG: %v", err)
	}
}

func TestMaskIPEnhancedAndUnmaskedOption(t *testing.T) {
	entry := netinfo.Network{Family: "IPv4", CIDR: "203.0.113.0/24", Country: "HK", ASN: 4515, Organization: "HKT"}
	exit := netinfo.Network{Family: "IPv4", CIDR: "198.51.100.0/24", Country: "JP", ASN: 2914, Organization: "NTT"}
	rs := model.ResultSet{
		TaskID: "task-mask", State: model.TaskCompleted,
		NodeOrder:     []string{"n1"},
		NodeNames:     map[string]string{"n1": "🇭🇰 香港 01"},
		NodeEntrances: map[string][]netinfo.Network{"n1": {entry}},
		Backends:      []string{"b1"},
		SelectedItems: []string{"topology.exit_ip", "topology.exit_v4"},
		Selection: model.ItemSelection{
			Selected: []string{"topology.exit_ip", "topology.exit_v4"},
			Offered: []model.TestItem{
				{ID: "topology.exit_ip", Label: "出口 IP 与地区", Kind: model.MetricTopology, Unit: model.UnitIP, Enabled: true},
				{ID: "topology.exit_v4", Label: "IPv4 出口", Kind: model.MetricTopology, Unit: model.UnitIP, Enabled: true},
			},
		},
		Measurements: []model.Measurement{
			{TaskID: "task-mask", NodeID: "n1", BackendID: "b1", ItemID: "topology.exit_ip", Kind: model.MetricTopology, Unit: model.UnitIP, Status: model.StatusSuccess, HasText: true, Text: "ExitIP: 198.51.100.42 Location: 🇯🇵 日本", Network: &exit},
			{TaskID: "task-mask", NodeID: "n1", BackendID: "b1", ItemID: "topology.exit_v4", Kind: model.MetricTopology, Unit: model.UnitIP, Status: model.StatusSuccess, Network: &exit},
		},
	}

	maskedView := BuildView(rs, model.NewPage(0, 10, 1), Options{})
	n := maskedView.Nodes[0]
	if strings.Contains(n.Entrance, "203.0.113") || !strings.Contains(n.Entrance, "AS4515") || !strings.Contains(n.Entrance, "🇭🇰") {
		t.Fatalf("masked Entrance = %q, want flag+region+ASN without CIDR", n.Entrance)
	}
	if n.Entries[0].CIDR != "" {
		t.Fatalf("masked entry CIDR = %q, want empty", n.Entries[0].CIDR)
	}
	exitM := n.Metrics[0]
	if strings.Contains(exitM.Text, "198.51.100") || !strings.Contains(exitM.Text, "AS2914") || !strings.Contains(exitM.Text, "🇯🇵") {
		t.Fatalf("masked exit_ip = %q, want flag+region+ASN without IP", exitM.Text)
	}
	if exitM.Network.CIDR != "" {
		t.Fatalf("masked exit network CIDR = %q, want empty", exitM.Network.CIDR)
	}

	unmaskedView := BuildView(rs, model.NewPage(0, 10, 1), Options{MaskIP: boolPtr(false)})
	if !strings.Contains(unmaskedView.Nodes[0].Entrance, "203.0.113.0/24") {
		t.Fatalf("unmasked Entrance = %q, want CIDR preserved", unmaskedView.Nodes[0].Entrance)
	}
	if unmaskedView.Nodes[0].Entries[0].CIDR != "203.0.113.0/24" {
		t.Fatalf("unmasked entry CIDR = %q", unmaskedView.Nodes[0].Entries[0].CIDR)
	}

	// Render both masked and unmasked topology PNGs cleanly.
	for _, mask := range []bool{true, false} {
		pages, err := RenderPages(rs, Options{MaskIP: boolPtr(mask)})
		if err != nil {
			t.Fatalf("RenderPages(mask=%v): %v", mask, err)
		}
		if _, err := png.Decode(bytes.NewReader(pages[0].PNG)); err != nil {
			t.Fatalf("decode(mask=%v): %v", mask, err)
		}
	}
}

func TestOptionsFromPreferences(t *testing.T) {
	mask := false
	prefs := model.ReportPreferences{
		Scale:       1,
		Theme:       "DARK",
		Title:       "  自定义标题  ",
		Brand:       "  MyBrand ",
		Footer:      "  底部文案 ",
		HideColumns: []string{"protocol", "latency.http"},
		SortBy:      "LATENCY_ASC",
		MaskIP:      &mask,
		PageSize:    25,
	}
	opts := OptionsFromPreferences(prefs)
	if opts.Scale != 1 || opts.Theme != model.ReportThemeDark || opts.Title != "自定义标题" ||
		opts.Brand != "MyBrand" || opts.Footer != "底部文案" || opts.SortBy != model.SortLatencyAsc ||
		opts.PageSize != 25 || opts.maskIPEnabled() {
		t.Fatalf("OptionsFromPreferences mismatch: %+v", opts)
	}
	// Mutating original prefs must not mutate converted opts.
	prefs.HideColumns[0] = "changed"
	mask = true
	if opts.HideColumns[0] != "protocol" || opts.maskIPEnabled() {
		t.Fatalf("OptionsFromPreferences did not deep copy slices/pointers")
	}

	// Nil HideColumns stays nil; non-nil empty []string{} (explicitly show all
	// columns after Merge) stays non-nil empty and hides no columns in BuildView/PNG.
	nilOpts := OptionsFromPreferences(model.ReportPreferences{})
	if nilOpts.HideColumns != nil || nilOpts.hidesColumn("protocol") || nilOpts.hiddenSet() != nil {
		t.Fatalf("nil HideColumns conversion unexpected: %#v", nilOpts.HideColumns)
	}
	mergedShowAll := model.ReportPreferences{HideColumns: []string{"protocol", "latency.tcp"}}.
		Merge(model.ReportPreferences{HideColumns: []string{}})
	showAllOpts := OptionsFromPreferences(mergedShowAll)
	if showAllOpts.HideColumns == nil || len(showAllOpts.HideColumns) != 0 {
		t.Fatalf("non-nil empty HideColumns not preserved: %#v", showAllOpts.HideColumns)
	}
	if showAllOpts.hidesColumn("protocol") || showAllOpts.hidesColumn("latency.tcp") || showAllOpts.hiddenSet() != nil {
		t.Fatalf("non-nil empty HideColumns must not hide any column")
	}
	rs := sampleResult()
	rs.NodeProtocols = map[string]string{"n1": "vless"}
	view := BuildView(rs, model.NewPage(0, 10, 1), showAllOpts)
	if view.Nodes[0].Protocol != "vless" || len(view.Nodes[0].Metrics) != 2 {
		t.Fatalf("explicit empty HideColumns hid columns unexpectedly: proto=%q metrics=%d", view.Nodes[0].Protocol, len(view.Nodes[0].Metrics))
	}
	if _, err := RenderPages(rs, showAllOpts); err != nil {
		t.Fatalf("RenderPages with non-nil empty HideColumns: %v", err)
	}
}

func TestLongNamesAndFlagsWrapWithoutError(t *testing.T) {
	at := time.Date(2026, 12, 2, 10, 30, 0, 0, time.UTC)
	longName := "🇭🇰 " + strings.Repeat("超长香港中转专线节点名称-IPLC-", 4)
	longOrg := strings.Repeat("Very Long International Transit Carrier Organization Ltd. ", 3)
	entry := netinfo.Network{Family: "IPv4", CIDR: "203.0.113.0/24", Country: "HK", ASN: 4515, Organization: longOrg}
	exit := netinfo.Network{Family: "IPv6", CIDR: "2001:db8:abcd:ef01::/64", Country: "US", ASN: 2914, Organization: longOrg}
	view := model.ReportView{
		Title: "汐音测试报告", State: model.TaskPartial, BackendNames: map[string]string{"b1": "上海 · 本机执行点"},
		Page: model.NewPage(0, 10, 2), GeneratedAt: at,
		Nodes: []model.NodeView{
			{NodeID: "n1", Name: longName, Protocol: "vless", Entrance: "香港 · AS4515 · " + longOrg, Entries: []netinfo.Network{entry}, Metrics: []model.MetricView{
				{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 185.4, DisplayValue: "185.40 ms"},
				{ItemID: "topology.exit_v6", BackendID: "b1", Label: "IPv6 出口", Status: model.StatusSuccess, Network: &exit},
			}},
			{NodeID: "n2", Name: "🇯🇵 " + strings.Repeat("东京高速节点", 8), Protocol: "hysteria2", Entries: []netinfo.Network{entry}, Metrics: []model.MetricView{
				{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusTimeout, Reason: strings.Repeat("context deadline exceeded ", 6)},
				{ItemID: "topology.exit_v6", BackendID: "b1", Label: "IPv6 出口", Status: model.StatusSuccess, Network: &exit},
			}},
		},
	}
	data, err := RenderView(view)
	if err != nil {
		t.Fatalf("RenderView(long combined): %v", err)
	}
	if _, err := png.Decode(bytes.NewReader(data)); err != nil {
		t.Fatalf("decode PNG: %v", err)
	}
}

func TestMatrixEntryHeaderFitsColumnWidth(t *testing.T) {
	face, err := loadedFont()
	if err != nil {
		t.Fatal(err)
	}
	view := model.ReportView{
		Title: "汐音测试报告", State: model.TaskCompleted,
		BackendNames: map[string]string{"b1": "本机"},
		Page:         model.NewPage(0, 10, 2),
		GeneratedAt:  time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC),
		Nodes: []model.NodeView{
			{NodeID: "n1", Name: "香港 01", Protocol: "vless", Entrance: "地区未知", Metrics: []model.MetricView{
				{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 25, DisplayValue: "25.00 ms"},
			}},
			{NodeID: "n2", Name: "东京 01", Protocol: "trojan", Entrance: "地区未知", Metrics: []model.MetricView{
				{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 45, DisplayValue: "45.00 ms"},
			}},
		},
	}
	for _, mask := range []bool{true, false} {
		opts := Options{MaskIP: boolPtr(mask)}
		layout := sizeMatrix(face, view, opts)
		wantMin := int(math.Ceil(face.measureW(entryColTitle(mask), 12, weightSemiBold))) + 24
		if layout.entry < wantMin {
			t.Fatalf("mask=%v: entry column width = %d, want >= %d for header %q", mask, layout.entry, wantMin, entryColTitle(mask))
		}
		pngBytes, err := RenderViewWithOptions(view, opts)
		if err != nil {
			t.Fatalf("RenderViewWithOptions(mask=%v): %v", mask, err)
		}
		if _, err := png.Decode(bytes.NewReader(pngBytes)); err != nil {
			t.Fatalf("decode(mask=%v): %v", mask, err)
		}
	}
}

func TestApplyViewOptionsMasksAllMetricIPsAndMultiEntry(t *testing.T) {
	multi := "🇭🇰 香港 · AS4515 · 203.0.113.0/24 / 🇯🇵 日本 · AS2914 · 198.51.100.0/24"
	gotMulti := stripCIDRAndMaskIP(multi)
	wantMulti := "🇭🇰 香港 · AS4515 / 🇯🇵 日本 · AS2914"
	if gotMulti != wantMulti {
		t.Fatalf("stripCIDRAndMaskIP(multi) = %q, want %q", gotMulti, wantMulti)
	}
	if strings.Contains(gotMulti, "· /") {
		t.Fatalf("dangling separator remained: %q", gotMulti)
	}

	e1 := netinfo.Network{Family: "IPv4", CIDR: "203.0.113.0/24", Country: "HK", ASN: 4515, Organization: "HKT 203.0.113.1"}
	e2 := netinfo.Network{Family: "IPv4", CIDR: "198.51.100.0/24", Country: "JP", ASN: 2914, Organization: "NTT"}
	exit4 := netinfo.Network{Family: "IPv4", CIDR: "192.0.2.0/24", Country: "US", ASN: 13335}
	exit6 := netinfo.Network{Family: "IPv6", CIDR: "2001:db8:abcd::/48", Country: "SG", ASN: 4657}

	rawView := model.ReportView{
		Title: "直接视图脱敏测试", State: model.TaskPartial,
		BackendNames: map[string]string{"b1": "本机"},
		Page:         model.NewPage(0, 10, 1),
		GeneratedAt:  time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC),
		Nodes: []model.NodeView{{
			NodeID: "n1", Name: "🇭🇰 香港 01", Protocol: "vless",
			Entries:  []netinfo.Network{e1, e2},
			Entrance: e1.String() + " / " + e2.String(),
			Metrics: []model.MetricView{
				{ItemID: "topology.exit_ip", BackendID: "b1", Label: "出口 IP", Unit: model.UnitIP, Status: model.StatusSuccess, HasText: true, Text: "ExitIP: 192.0.2.88 Location: 🇺🇸 美国", DisplayValue: "ExitIP: 192.0.2.88 Location: 🇺🇸 美国", Reason: "probe 192.0.2.88 warn", Network: &exit4},
				{ItemID: "topology.node_entry", BackendID: "b1", Label: "入口", Unit: model.UnitIP, Status: model.StatusSuccess, HasText: true, Text: e1.String() + " / " + e2.String(), DisplayValue: e1.String() + " / " + e2.String(), Reason: "entry 203.0.113.5", Entries: []netinfo.Network{e1, e2}},
				{ItemID: "topology.exit_v4", BackendID: "b1", Label: "IPv4 出口", Unit: model.UnitIP, Status: model.StatusSuccess, HasText: true, Text: "192.0.2.0/24", DisplayValue: "192.0.2.0/24", Network: &exit4},
				{ItemID: "topology.exit_v6", BackendID: "b1", Label: "IPv6 出口", Unit: model.UnitIP, Status: model.StatusSuccess, HasText: true, Text: "2001:db8:abcd::/48", DisplayValue: "2001:db8:abcd::/48", Network: &exit6},
				{ItemID: "connectivity.http", BackendID: "b1", Label: "HTTP", Unit: model.UnitText, Status: model.StatusSuccess, HasText: true, Text: "via 198.51.100.44", DisplayValue: "via 198.51.100.44", Reason: "from 2001:db8::9"},
				{ItemID: "service.custom.probe1", BackendID: "b1", Label: "Custom", Unit: model.UnitText, Status: model.StatusSuccess, HasText: true, Text: "edge 203.0.113.77", DisplayValue: "edge 203.0.113.77", Summary: "OK 203.0.113.77"},
			},
		}},
	}

	masked := applyViewOptions(rawView, Options{})
	n := masked.Nodes[0]
	if strings.Contains(n.Entrance, "203.0.113") || strings.Contains(n.Entrance, "198.51.100") || strings.Contains(n.Entrance, "· /") {
		t.Fatalf("masked Entrance = %q", n.Entrance)
	}
	if !strings.Contains(n.Entrance, "AS4515 / ") || !strings.Contains(n.Entrance, "AS2914") {
		t.Fatalf("masked Entrance lost multi-entry structure: %q", n.Entrance)
	}
	leakedIPs := []string{"203.0.113", "198.51.100", "192.0.2", "2001:db8"}
	for _, m := range n.Metrics {
		blob := strings.Join([]string{m.Text, m.DisplayValue, m.Summary, m.Reason}, " | ")
		for _, ip := range leakedIPs {
			if strings.Contains(blob, ip) {
				t.Fatalf("metric %s leaked IP %q in %q", m.ItemID, ip, blob)
			}
		}
		if m.Network != nil && m.Network.CIDR != "" {
			t.Fatalf("metric %s leaked network CIDR %q", m.ItemID, m.Network.CIDR)
		}
		for _, ent := range m.Entries {
			if ent.CIDR != "" {
				t.Fatalf("metric %s leaked entry CIDR %q", m.ItemID, ent.CIDR)
			}
		}
	}
	// Original caller view must not have been mutated.
	if rawView.Nodes[0].Entries[0].CIDR != "203.0.113.0/24" || !strings.Contains(rawView.Nodes[0].Metrics[4].Text, "198.51.100.44") {
		t.Fatalf("applyViewOptions mutated caller ReportView")
	}
	if _, err := RenderViewWithOptions(rawView, Options{}); err != nil {
		t.Fatalf("RenderViewWithOptions(rawView): %v", err)
	}
}

func TestCombinedMatrixTopologyOmitsDuplicateFooter(t *testing.T) {
	face, err := loadedFont()
	if err != nil {
		t.Fatal(err)
	}
	pal := lightPalette()
	entry := netinfo.Network{Family: "IPv4", CIDR: "203.0.113.0/24", Country: "HK", ASN: 4515, Organization: "HKT"}
	exit := netinfo.Network{Family: "IPv4", CIDR: "198.51.100.0/24", Country: "JP", ASN: 2914, Organization: "NTT"}
	view := model.ReportView{
		Title: "组合报告", State: model.TaskCompleted,
		BackendNames: map[string]string{"b1": "本机"},
		Page:         model.NewPage(0, 10, 2),
		GeneratedAt:  time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC),
		Nodes: []model.NodeView{
			{NodeID: "n1", Name: "🇭🇰 香港 01", Protocol: "vless", Entries: []netinfo.Network{entry}, Metrics: []model.MetricView{
				{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 30, DisplayValue: "30.00 ms"},
				{ItemID: "topology.exit_v4", BackendID: "b1", Label: "IPv4 出口", Status: model.StatusSuccess, Network: &exit},
			}},
			{NodeID: "n2", Name: "🇯🇵 东京 01", Protocol: "trojan", Entries: []netinfo.Network{entry}, Metrics: []model.MetricView{
				{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 60, DisplayValue: "60.00 ms"},
				{ItemID: "topology.exit_v4", BackendID: "b1", Label: "IPv4 出口", Status: model.StatusSuccess, Network: &exit},
			}},
		},
	}
	regular, topo := reportSections(view)
	if !topo {
		t.Fatal("expected topology section")
	}
	opts := Options{Brand: "BrandX", Footer: "FootY"}
	ml := sizeMatrix(face, regular, opts)
	withFooter := ml.prepare(face, regular, false, true, opts).draw(nil, face, regular, pal, 1, opts)
	withoutFooter := ml.prepare(face, regular, false, false, opts).draw(nil, face, regular, pal, 1, opts)
	if withFooter-withoutFooter != 30 {
		t.Fatalf("expected stacked matrix to omit 30pt footer, got with=%d without=%d", withFooter, withoutFooter)
	}
	// Also render combined image to ensure seam between matrix and topology is valid.
	pngBytes, err := RenderViewWithOptions(view, opts)
	if err != nil {
		t.Fatalf("RenderViewWithOptions(combined): %v", err)
	}
	if _, err := png.Decode(bytes.NewReader(pngBytes)); err != nil {
		t.Fatalf("decode combined PNG: %v", err)
	}
}

func TestTopologyEntryBadgeDynamicWidthAndFit(t *testing.T) {
	face, err := loadedFont()
	if err != nil {
		t.Fatal(err)
	}
	const colW = 76
	txt1, bw1 := entryBadgeLayout(face, colW, "#1")
	if txt1 != "#1" || bw1 != 36 {
		t.Fatalf("single entry badge = (%q, %d), want (#1, 36)", txt1, bw1)
	}
	txt4, bw4 := entryBadgeLayout(face, colW, "#1,2,3,4")
	if txt4 != "#1,2,3,4" || bw4 <= 42 || bw4 > colW-12 {
		t.Fatalf("4-entry badge = (%q, %d), expected expanded width in (42, %d]", txt4, bw4, colW-12)
	}
	txtLong, bwLong := entryBadgeLayout(face, colW, "#1,2,3,4,5,6,7,8,9")
	if !strings.HasSuffix(txtLong, "…") || bwLong > colW-12 {
		t.Fatalf("long entry badge = (%q, %d), expected ellipsized fit within %d", txtLong, bwLong, colW-12)
	}
	if measured := face.measureW(txtLong, 11, weightBold); measured > float64(bwLong-14)+1.0 {
		t.Fatalf("badge text width %.1f exceeds inner width %d", measured, bwLong-14)
	}

	// Render a multi-entry topology sheet with 4 entries on one node.
	entries := []netinfo.Network{
		{Family: "IPv4", CIDR: "203.0.110.0/24", Country: "HK", ASN: 4515, Organization: "HKT"},
		{Family: "IPv4", CIDR: "203.0.111.0/24", Country: "SG", ASN: 4657, Organization: "StarHub"},
		{Family: "IPv4", CIDR: "203.0.112.0/24", Country: "JP", ASN: 2914, Organization: "NTT"},
		{Family: "IPv4", CIDR: "203.0.113.0/24", Country: "US", ASN: 13335, Organization: "Cloudflare"},
	}
	exit := netinfo.Network{Family: "IPv4", CIDR: "198.51.100.0/24", Country: "JP", ASN: 2914, Organization: "NTT"}
	view := model.ReportView{
		Title: "多入口拓扑", State: model.TaskCompleted,
		BackendNames: map[string]string{"b1": "本机"},
		Page:         model.NewPage(0, 10, 1),
		GeneratedAt:  time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC),
		Nodes: []model.NodeView{
			{NodeID: "n1", Name: "多入口节点", Entries: entries, Metrics: []model.MetricView{
				{ItemID: "topology.exit_v4", BackendID: "b1", Label: "IPv4 出口", Status: model.StatusSuccess, Network: &exit},
			}},
		},
	}
	pngBytes, err := RenderViewWithOptions(view, Options{MaskIP: boolPtr(false)})
	if err != nil {
		t.Fatalf("RenderViewWithOptions(multi-entry topology): %v", err)
	}
	if _, err := png.Decode(bytes.NewReader(pngBytes)); err != nil {
		t.Fatalf("decode multi-entry topology PNG: %v", err)
	}
}

func TestTidePaletteTokensAndTimestampFormat(t *testing.T) {
	light := lightPalette()
	if light.dark || light.paper != (color.RGBA{0xf4, 0xf7, 0xfa, 0xff}) {
		t.Fatalf("light paper = %#v (dark=%v), want #f4f7fa", light.paper, light.dark)
	}
	if light.surface != (color.RGBA{0xff, 0xff, 0xff, 0xff}) {
		t.Fatalf("light surface = %#v, want #ffffff", light.surface)
	}
	if light.accent != (color.RGBA{0x0a, 0x7b, 0x9a, 0xff}) {
		t.Fatalf("light accent = %#v, want #0a7b9a", light.accent)
	}
	if light.flagBorder.A < 55 {
		t.Fatalf("light flagBorder alpha = %d, want >= 55 for crisp white-field flags", light.flagBorder.A)
	}

	dark := darkPalette()
	if !dark.dark || dark.paper != (color.RGBA{0x07, 0x0c, 0x16, 0xff}) {
		t.Fatalf("dark paper = %#v (dark=%v), want #070c16", dark.paper, dark.dark)
	}
	if dark.surface != (color.RGBA{0x0e, 0x16, 0x24, 0xff}) {
		t.Fatalf("dark surface = %#v, want #0e1624", dark.surface)
	}
	if dark.accent != (color.RGBA{0x38, 0xbd, 0xf8, 0xff}) {
		t.Fatalf("dark accent = %#v, want #38bdf8", dark.accent)
	}
	if dark.flagBorder.A < 50 {
		t.Fatalf("dark flagBorder alpha = %d, want >= 50 for crisp dark-cell flags", dark.flagBorder.A)
	}

	ocean := oceanPalette()
	if !ocean.dark || ocean.paper != (color.RGBA{0x04, 0x13, 0x1b, 0xff}) {
		t.Fatalf("ocean paper = %#v (dark=%v), want #04131b", ocean.paper, ocean.dark)
	}
	if ocean.accent != (color.RGBA{0x2d, 0xd4, 0xbf, 0xff}) {
		t.Fatalf("ocean accent = %#v, want #2dd4bf", ocean.accent)
	}
	if ocean.cardHighlight.A == 0 || len(ocean.flowPalette) < 6 {
		t.Fatalf("ocean palette missing dark highlight or flow colors")
	}

	paper := paperPalette()
	if paper.dark || paper.paper != (color.RGBA{0xf5, 0xf1, 0xe8, 0xff}) {
		t.Fatalf("paper canvas = %#v (dark=%v), want #f5f1e8", paper.paper, paper.dark)
	}
	if paper.accent != (color.RGBA{0x0f, 0x6e, 0x6e, 0xff}) {
		t.Fatalf("paper accent = %#v, want #0f6e6e", paper.accent)
	}
	if paper.flagBorder.A < 55 || len(paper.flowPalette) < 6 {
		t.Fatalf("paper palette missing flagBorder or flow colors")
	}

	// Ensure all 4 themes resolve via paletteFor and effectiveTheme with distinct paper backgrounds.
	seenPaper := map[color.RGBA]string{}
	for _, theme := range model.ReportThemes() {
		if got := (Options{Theme: theme}).effectiveTheme(); got != theme {
			t.Fatalf("effectiveTheme(%q) = %q", theme, got)
		}
		pal := paletteFor(theme)
		if prev, dup := seenPaper[pal.paper]; dup {
			t.Fatalf("themes %q and %q share identical paper color %v", prev, theme, pal.paper)
		}
		seenPaper[pal.paper] = theme
	}

	if reportTimestampFormat != "2006-01-02 15:04 MST" {
		t.Fatalf("reportTimestampFormat = %q", reportTimestampFormat)
	}
}

func TestReportI18nEnglishZeroHardcodedChinese(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"", model.ReportLangZH},
		{"zh", model.ReportLangZH},
		{"zh-CN", model.ReportLangZH},
		{"en", model.ReportLangEN},
		{"EN-US", model.ReportLangEN},
		{"en_GB", model.ReportLangEN},
		{"ja", model.ReportLangZH},
	} {
		if got := model.NormalizeReportLang(tc.in); got != tc.want {
			t.Fatalf("NormalizeReportLang(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// Verify model.Measurement.UnlockSummaryLang("en") across semantic levels.
	for _, tc := range []struct {
		m    model.Measurement
		want string
	}{
		{model.Measurement{ItemID: "service.netflix", Status: model.StatusSuccess, Evidence: "http_probe_full", ServiceRegion: "US"}, "Unlocked 🇺🇸 US"},
		{model.Measurement{ItemID: "service.netflix", Status: model.StatusPartial, Evidence: "http_probe_originals", ServiceRegion: "JP"}, "Originals 🇯🇵 JP"},
		{model.Measurement{ItemID: "service.chatgpt", Status: model.StatusRestricted, Evidence: "http_probe_restricted"}, "Restricted"},
		{model.Measurement{ItemID: "service.claude", Status: model.StatusUnknown, Message: "触发限流 (HTTP 429)"}, "Rate Ltd"},
		{model.Measurement{ItemID: "service.chatgpt", Status: model.StatusUnknown, Message: "需要人机验证"}, "Challenge"},
		{model.Measurement{ItemID: "service.disney", Status: model.StatusTimeout}, "Timeout"},
		{model.Measurement{ItemID: "service.youtube", Status: model.StatusFailed}, "Failed"},
	} {
		got := tc.m.UnlockSummaryLang("en")
		if got != tc.want {
			t.Fatalf("UnlockSummaryLang(en) = %q, want %q", got, tc.want)
		}
		if containsCJK(got) {
			t.Fatalf("UnlockSummaryLang(en) leaked CJK: %q", got)
		}
	}

	entry := netinfo.Network{Family: "IPv4", CIDR: "203.0.113.0/24", Country: "HK", ASN: 4515, Organization: "HKT"}
	exit := netinfo.Network{Family: "IPv4", CIDR: "198.51.100.0/24", Country: "JP", ASN: 2914, Organization: "NTT"}
	at := time.Date(2026, 12, 4, 15, 4, 0, 0, time.UTC)

	rs := model.ResultSet{
		TaskID: "task-en", State: model.TaskPartial, GeneratedAt: at,
		NodeOrder:     []string{"n1", "n2"},
		NodeNames:     map[string]string{"n1": "🇭🇰 HK-01", "n2": "🇯🇵 JP-01"},
		NodeProtocols: map[string]string{"n1": "vless", "n2": "trojan"},
		NodeEntrances: map[string][]netinfo.Network{"n1": {entry}, "n2": {entry}},
		Backends:      []string{"local"},
		BackendNames:  map[string]string{"local": "本机"},
		SelectedItems: []string{"latency.tcp", "bandwidth.download", "service.netflix", "service.chatgpt", "topology.exit_v4"},
		Selection: model.ItemSelection{
			Selected: []string{"latency.tcp", "bandwidth.download", "service.netflix", "service.chatgpt", "topology.exit_v4"},
			Offered: []model.TestItem{
				{ID: "latency.tcp", Label: "TCP 延迟", Kind: model.MetricLatency, Unit: model.UnitMillisecond, Enabled: true},
				{ID: "bandwidth.download", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Enabled: true},
				{ID: "service.netflix", Label: "Netflix", Kind: model.MetricService, Unit: model.UnitText, Enabled: true},
				{ID: "service.chatgpt", Label: "ChatGPT", Kind: model.MetricService, Unit: model.UnitText, Enabled: true},
				{ID: "topology.exit_v4", Label: "IPv4 出口", Kind: model.MetricTopology, Unit: model.UnitIP, Enabled: true},
				{ID: "service.disney", Label: "Disney+", Kind: model.MetricService, Unit: model.UnitText, Enabled: true},
			},
		},
		Measurements: []model.Measurement{
			{NodeID: "n1", BackendID: "local", ItemID: "latency.tcp", Kind: model.MetricLatency, Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 32.5},
			{NodeID: "n1", BackendID: "local", ItemID: "bandwidth.download", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 210.4, Samples: []model.Sample{{Offset: time.Second, Value: 190}, {Offset: 2 * time.Second, Value: 230}}},
			{NodeID: "n1", BackendID: "local", ItemID: "service.netflix", Kind: model.MetricService, Status: model.StatusPartial, Evidence: "http_probe_originals", ServiceRegion: "HK"},
			{NodeID: "n1", BackendID: "local", ItemID: "service.chatgpt", Kind: model.MetricService, Status: model.StatusRestricted, Evidence: "http_probe_restricted", Message: "地区受限"},
			{NodeID: "n1", BackendID: "local", ItemID: "topology.exit_v4", Kind: model.MetricTopology, Status: model.StatusSuccess, Network: &exit},

			{NodeID: "n2", BackendID: "local", ItemID: "latency.tcp", Kind: model.MetricLatency, Unit: model.UnitMillisecond, Status: model.StatusTimeout, Message: "请求超时"},
			{NodeID: "n2", BackendID: "local", ItemID: "bandwidth.download", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusFailed, Message: "连接被重置"},
			{NodeID: "n2", BackendID: "local", ItemID: "service.netflix", Kind: model.MetricService, Status: model.StatusSuccess, Evidence: "http_probe_full", ServiceRegion: "JP"},
			{NodeID: "n2", BackendID: "local", ItemID: "service.chatgpt", Kind: model.MetricService, Status: model.StatusUnknown, Message: "触发限流 (HTTP 429)"},
			{NodeID: "n2", BackendID: "local", ItemID: "topology.exit_v4", Kind: model.MetricTopology, Status: model.StatusTimeout, Message: "请求超时"},
		},
	}

	enOpts := Options{Lang: "en", SortBy: model.SortDownloadDesc, Now: at}
	view := BuildView(rs, model.NewPage(0, 10, 2), enOpts)
	if containsCJK(view.Title) || view.Title != defaultReportTitleEN {
		t.Fatalf("EN title = %q, want %q", view.Title, defaultReportTitleEN)
	}
	if view.BackendNames["local"] != "Local" {
		t.Fatalf("EN backend name = %q, want Local", view.BackendNames["local"])
	}
	for _, n := range view.Nodes {
		if containsCJK(n.Entrance) {
			t.Fatalf("EN node entrance leaked CJK: %q", n.Entrance)
		}
		for _, m := range n.Metrics {
			for _, field := range []string{m.Label, m.Summary, m.DisplayValue, m.Reason} {
				if containsCJK(field) {
					t.Fatalf("EN metric %s leaked CJK in %q", m.ItemID, field)
				}
			}
		}
	}
	if view.Nodes[1].Metrics[3].Summary != "Rate Ltd" {
		t.Fatalf("EN rate-limited Summary = %q, want Rate Ltd", view.Nodes[1].Metrics[3].Summary)
	}
	allEN := lineText(AllLines(rs, enOpts))
	if containsCJK(allEN) {
		t.Fatalf("EN AllLines leaked CJK:\n%s", allEN)
	}
	for _, want := range []string{"Shione Test Report", "TCP Latency", "Download", "Originals", "Restricted", "Rate limited (HTTP 429)", "Request timed out", "Connection reset"} {
		if !strings.Contains(allEN, want) {
			t.Fatalf("EN AllLines missing %q:\n%s", want, allEN)
		}
	}

	// Render EN PNG across matrix+topology, standalone topology, and single-node in all 4 themes.
	for _, theme := range model.ReportThemes() {
		opts := Options{Lang: "en", Theme: theme, SortBy: model.SortDownloadDesc}
		if pages, err := RenderPages(rs, opts); err != nil {
			t.Fatalf("EN matrix+topo (%s): %v", theme, err)
		} else if _, err := png.Decode(bytes.NewReader(pages[0].PNG)); err != nil {
			t.Fatalf("decode EN matrix+topo (%s): %v", theme, err)
		}

		// Single-node EN
		singleRS := rs
		singleRS.NodeOrder = []string{"n1"}
		if pages, err := RenderPages(singleRS, opts); err != nil {
			t.Fatalf("EN single (%s): %v", theme, err)
		} else if _, err := png.Decode(bytes.NewReader(pages[0].PNG)); err != nil {
			t.Fatalf("decode EN single (%s): %v", theme, err)
		}

		// Standalone topology EN
		topoOpts := opts
		topoOpts.HideColumns = []string{"latency.tcp", "bandwidth.download", "service.netflix", "service.chatgpt"}
		if pages, err := RenderPages(rs, topoOpts); err != nil {
			t.Fatalf("EN topology (%s): %v", theme, err)
		} else if _, err := png.Decode(bytes.NewReader(pages[0].PNG)); err != nil {
			t.Fatalf("decode EN topology (%s): %v", theme, err)
		}
	}
}

func TestMixedUnlockMatrixPreservesEntranceAndAllFooterBars(t *testing.T) {
	face, err := loadedFont()
	if err != nil {
		t.Fatal(err)
	}
	entry := netinfo.Network{Family: "IPv4", CIDR: "203.0.113.0/24", Country: "HK", ASN: 4515, Organization: "HKT"}
	at := time.Date(2026, 12, 4, 15, 4, 0, 0, time.UTC)

	mixed := model.ReportView{
		Title: defaultReportTitle, State: model.TaskCompleted,
		BackendNames: map[string]string{"b1": "上海"},
		Page:         model.NewPage(0, 10, 2), GeneratedAt: at,
		Nodes: []model.NodeView{
			{NodeID: "n1", Name: "🇭🇰 HK-01", Protocol: "vless", Entrance: formatNetwork(entry, true), Entries: []netinfo.Network{entry}, Metrics: []model.MetricView{
				{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 32, DisplayValue: "32.00 ms"},
				{ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 300, DisplayValue: "300.00 Mbps"},
				{ItemID: "service.netflix", BackendID: "b1", Label: "Netflix", Kind: model.MetricService, Status: model.StatusSuccess, Summary: "解锁 🇭🇰 HK", UnlockLevel: model.UnlockFull},
				{ItemID: "service.youtube", BackendID: "b1", Label: "YouTube", Kind: model.MetricService, Status: model.StatusSuccess, Summary: "解锁 🇭🇰 HK", UnlockLevel: model.UnlockFull},
			}},
			{NodeID: "n2", Name: "🇯🇵 JP-01", Protocol: "trojan", Entrance: formatNetwork(entry, true), Entries: []netinfo.Network{entry}, Metrics: []model.MetricView{
				{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusFailed},
				{ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 150, DisplayValue: "150.00 Mbps"},
				{ItemID: "service.netflix", BackendID: "b1", Label: "Netflix", Kind: model.MetricService, Status: model.StatusRestricted, Summary: "地区受限", UnlockLevel: model.UnlockRestricted},
				{ItemID: "service.youtube", BackendID: "b1", Label: "YouTube", Kind: model.MetricService, Status: model.StatusSuccess, Summary: "解锁 🇯🇵 JP", UnlockLevel: model.UnlockFull},
			}},
		},
	}

	ml := sizeMatrix(face, mixed, Options{})
	if ml.entry == 0 {
		t.Fatal("mixed unlock matrix lost Entrance column")
	}
	pm := ml.prepare(face, mixed, false, true, Options{})
	if pm.groupHeaderH == 0 || len(pm.groups) < 4 {
		t.Fatalf("expected column group headers for mixed matrix, got h=%d groups=%+v", pm.groupHeaderH, pm.groups)
	}
	if pm.colMaxBW[1] != 300 {
		t.Fatalf("colMaxBW[download] = %.1f, want 300", pm.colMaxBW[1])
	}
	if pm.success[0] != 1 || pm.success[1] != 2 || pm.success[2] != 1 || pm.success[3] != 2 {
		t.Fatalf("success counts = %v, want [1 2 1 2]", pm.success)
	}

	// Render 1x and inspect footer progress bar pixels in BOTH non-service (col 0: tcp, col 1: download) and service (col 2, col 3) columns.
	pal := lightPalette()
	data, err := RenderViewWithOptions(mixed, Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	// Footer progress bar sits near the bottom of the matrix card (y = matrixHeaderH+14 + summaryH + 14 + totalHeaderH + bodyH + 34).
	footerBarY := matrixHeaderH + 14 + pm.summaryH + 14 + pm.groupHeaderH + pm.headerRowH + pm.bodyH + 34
	colStartX := 24 + 48 + ml.name + 82 + ml.entry
	for i, cw := range ml.columns {
		colored := 0
		for x := colStartX + 4; x < colStartX+cw-4; x++ {
			c := color.RGBAModel.Convert(img.At(x, footerBarY+2)).(color.RGBA)
			if c == pal.success || c == pal.partial || c == pal.failure {
				colored++
			}
		}
		if colored == 0 {
			t.Fatalf("matrix column %d missing availability bar in footer at y=%d", i, footerBarY+2)
		}
		colStartX += cw
	}

	// Hiding entry via HideColumns hides Entrance cleanly.
	hiddenView := applyViewOptions(mixed, Options{HideColumns: []string{"entry"}})
	if sizeMatrix(face, hiddenView, Options{HideColumns: []string{"entry"}}).entry != 0 {
		t.Fatal("HideColumns=[entry] did not hide Entrance column")
	}

	// Wide 12-service matrix stays compact enough for 2x HiDPI (width*2 <= maxRenderWidth).
	wide := model.ReportView{
		Title: defaultReportTitle, State: model.TaskCompleted,
		BackendNames: map[string]string{"b1": "本机"},
		Page:         model.NewPage(0, 10, 2), GeneratedAt: at,
	}
	for r := 0; r < 2; r++ {
		n := model.NodeView{NodeID: fmt.Sprintf("n%d", r), Name: fmt.Sprintf("🇭🇰 Hong Kong Premium %02d", r+1), Protocol: "vless", Entrance: formatNetwork(entry, true)}
		n.Metrics = append(n.Metrics,
			model.MetricView{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 35, DisplayValue: "35.00 ms"},
			model.MetricView{ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 250, DisplayValue: "250.00 Mbps"},
		)
		for s := 0; s < 12; s++ {
			n.Metrics = append(n.Metrics, model.MetricView{
				ItemID: fmt.Sprintf("service.svc%d", s), BackendID: "b1", Label: fmt.Sprintf("Service%d", s+1),
				Kind: model.MetricService, Status: model.StatusSuccess, Summary: "解锁 🇺🇸 US", UnlockLevel: model.UnlockFull,
			})
		}
		wide.Nodes = append(wide.Nodes, n)
	}
	widePNG, err := RenderViewWithOptions(wide, Options{Scale: 2})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(widePNG))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Width > maxRenderWidth || cfg.Width < 1600 {
		t.Fatalf("wide 12-service 2x PNG width = %d, expected crisp 2x <= %d", cfg.Width, maxRenderWidth)
	}
}

func TestSummaryStripWrapsWithoutSilentTruncation(t *testing.T) {
	face, err := loadedFont()
	if err != nil {
		t.Fatal(err)
	}
	view := model.ReportView{
		Title: defaultReportTitle, State: model.TaskPartial,
		BackendNames: map[string]string{"b1": "本机"},
		Page:         model.NewPage(0, 10, 2),
		GeneratedAt:  time.Date(2026, 12, 4, 15, 4, 0, 0, time.UTC),
		Nodes: []model.NodeView{
			{NodeID: "n1", Name: "N1", Protocol: "vless", State: model.StatusSuccess, Metrics: []model.MetricView{
				{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 28.5, DisplayValue: "28.50 ms"},
				{ItemID: "bandwidth.download", BackendID: "b1", Label: "DL", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 420.5, DisplayValue: "420.50 Mbps"},
				{ItemID: "service.netflix", BackendID: "b1", Label: "NF", Kind: model.MetricService, Status: model.StatusSuccess, Summary: "解锁 🇺🇸 US"},
			}},
			{NodeID: "n2", Name: "N2", Protocol: "vless", State: model.StatusPartial, Metrics: []model.MetricView{
				{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP", Unit: model.UnitMillisecond, Status: model.StatusFailed},
				{ItemID: "bandwidth.download", BackendID: "b1", Label: "DL", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusFailed},
				{ItemID: "service.netflix", BackendID: "b1", Label: "NF", Kind: model.MetricService, Status: model.StatusPartial, Summary: "仅自制 🇺🇸 US"},
			}},
		},
	}
	opts := Options{SortBy: model.SortDownloadDesc, Lang: "en"}
	ml := sizeMatrix(face, view, opts)
	pm := ml.prepare(face, view, false, true, opts)
	totalKPIs := 0
	for _, row := range pm.summaryRows {
		totalKPIs += len(row)
	}
	if totalKPIs != 6 {
		t.Fatalf("expected all 6 summary KPIs retained, got %d across %d rows", totalKPIs, len(pm.summaryRows))
	}
	if len(pm.summaryRows) < 2 || pm.summaryH <= 40 {
		t.Fatalf("narrow matrix with 6 KPIs + sort tag should wrap onto >=2 rows, got rows=%d h=%d", len(pm.summaryRows), pm.summaryH)
	}
	if _, err := RenderViewWithOptions(view, opts); err != nil {
		t.Fatal(err)
	}
}

func TestSingleNodeSpeedAxisTicksMultilineBadgesAndMultiBackend(t *testing.T) {
	at := time.Date(2026, 12, 4, 15, 4, 0, 0, time.UTC)
	pal := lightPalette()

	// 1. Speed chart Y-axis Mbps & X-axis time ticks + multiline semantic badge styling.
	longService := "Unlocked 🇺🇸 US · Verified Full Streaming Catalog & Originals Across Multiple Regions"
	single := model.ReportView{
		Title: defaultReportTitleEN, State: model.TaskCompleted,
		BackendNames: map[string]string{"b1": "Tokyo"},
		Page:         model.NewPage(0, 10, 1), GeneratedAt: at,
		Nodes: []model.NodeView{{
			NodeID: "n1", Name: "🇯🇵 JP-Premium", Protocol: "vless",
			Metrics: []model.MetricView{
				{
					ItemID: "bandwidth.download", BackendID: "b1", Label: "Download",
					Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess,
					HasValue: true, Value: 240.5, DisplayValue: "240.50 Mbps",
					Samples: []model.Sample{
						{Offset: time.Second, Value: 210},
						{Offset: 2 * time.Second, Value: 255},
						{Offset: 3 * time.Second, Value: 260},
						{Offset: 4 * time.Second, Value: 237},
					},
				},
				{
					ItemID: "service.custom.stream", BackendID: "b1", Label: "Custom Stream",
					Kind: model.MetricService, Status: model.StatusSuccess,
					HasText: true, Summary: longService, UnlockLevel: model.UnlockFull,
				},
			},
		}},
	}

	pngBytes, err := RenderViewWithOptions(single, Options{Scale: 1, Lang: "en"})
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		t.Fatal(err)
	}
	// Y-axis gutter: plotX = margin(24)+16 = 40, yAxis gutter is [42..88], plotY = 104+16+90 = 210..280.
	yAxisInk := 0
	for y := 214; y <= 284; y++ {
		for x := 42; x <= 88; x++ {
			if color.RGBAModel.Convert(img.At(x, y)) != pal.plotBg {
				yAxisInk++
			}
		}
	}
	if yAxisInk < 20 {
		t.Fatalf("expected Y-axis Mbps tick labels in left plot gutter, found only %d non-bg pixels", yAxisInk)
	}
	// X-axis label strip: baseline is innerY(220)+innerH(60)=280, labels sit in [284..304].
	xAxisInk := 0
	for y := 284; y <= 304; y++ {
		for x := 88; x <= singleNarrowWidth-44; x++ {
			if color.RGBAModel.Convert(img.At(x, y)) != pal.plotBg {
				xAxisInk++
			}
		}
	}
	if xAxisInk < 15 {
		t.Fatalf("expected X-axis time tick labels below plot baseline, found only %d non-bg pixels", xAxisInk)
	}
	// Multiline service value must keep its badgeSuccess background container.
	badgePixels := 0
	for y := 340; y < img.Bounds().Dy()-30; y++ {
		for x := singleNarrowWidth / 2; x < singleNarrowWidth-30; x++ {
			if color.RGBAModel.Convert(img.At(x, y)) == pal.badgeSuccess.bg {
				badgePixels++
			}
		}
	}
	if badgePixels < 2000 {
		t.Fatalf("expected multiline metric value to keep semantic badge container, found only %d badge pixels", badgePixels)
	}

	// 2. Single-node multi-backend stays on detail sheet (not matrix).
	multiB := model.ReportView{
		Title: defaultReportTitle, State: model.TaskPartial,
		BackendNames: map[string]string{"sh": "上海", "tk": "东京"},
		Page:         model.NewPage(0, 10, 1), GeneratedAt: at,
		Nodes: []model.NodeView{{
			NodeID: "n1", Name: "🇭🇰 香港 01", Protocol: "vless",
			Metrics: []model.MetricView{
				{ItemID: "bandwidth.download", BackendID: "sh", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 180, DisplayValue: "180.00 Mbps", Samples: []model.Sample{{Offset: time.Second, Value: 180}}},
				{ItemID: "latency.tcp", BackendID: "sh", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 35, DisplayValue: "35.00 ms"},
				{ItemID: "bandwidth.download", BackendID: "tk", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 290, DisplayValue: "290.00 Mbps", Samples: []model.Sample{{Offset: time.Second, Value: 290}}},
				{ItemID: "latency.tcp", BackendID: "tk", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusTimeout, Reason: "context deadline exceeded"},
			},
		}},
	}
	if !singleSite(multiB) {
		t.Fatal("single-node multi-backend view should stay on detail sheet (singleSite == true)")
	}
	mbPNG, err := RenderViewWithOptions(multiB, Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	mbCfg, err := png.DecodeConfig(bytes.NewReader(mbPNG))
	if err != nil {
		t.Fatal(err)
	}
	if mbCfg.Width != singleNarrowWidth {
		t.Fatalf("single-node multi-backend width = %d, want detail sheet width %d", mbCfg.Width, singleNarrowWidth)
	}
	if mbCfg.Height < 650 {
		t.Fatalf("single-node multi-backend height = %d, expected stacked backend detail sections", mbCfg.Height)
	}
}

func TestTopologyNumericSortingAdaptiveWidthBadgesAndDiagnostics(t *testing.T) {
	face, err := loadedFont()
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 4, 15, 4, 0, 0, time.UTC)
	exit := netinfo.Network{Family: "IPv4", CIDR: "198.51.100.0/24", Country: "JP", ASN: 2914, Organization: "NTT"}

	// Build 12 distinct entries + 1 multi-entry node (#1,2,3,4) + 1 failed probe node.
	var nodes []model.NodeView
	var entries []netinfo.Network
	for i := 1; i <= 12; i++ {
		e := netinfo.Network{Family: "IPv4", CIDR: fmt.Sprintf("203.0.%d.0/24", 100+i), Country: "HK", ASN: uint32(4500 + i), Organization: "Carrier"}
		entries = append(entries, e)
		nodes = append(nodes, model.NodeView{
			NodeID: fmt.Sprintf("n%02d", i), Name: fmt.Sprintf("Node-%02d", i),
			Entries: []netinfo.Network{e},
			Metrics: []model.MetricView{{ItemID: "topology.exit_v4", BackendID: "b1", Label: "IPv4 出口", Status: model.StatusSuccess, Network: &exit}},
		})
	}
	// Multi-entry node referencing entries 1,2,3,4
	nodes = append(nodes, model.NodeView{
		NodeID: "n-multi", Name: "Multi-Entry",
		Entries: entries[:4],
		Metrics: []model.MetricView{{ItemID: "topology.exit_v4", BackendID: "b1", Label: "IPv4 出口", Status: model.StatusSuccess, Network: &exit}},
	})
	// Failed exit node without entry (must sort last as "—" and emit diagnostic)
	nodes = append(nodes, model.NodeView{
		NodeID: "n-fail", Name: "Dead-Node",
		Metrics: []model.MetricView{{ItemID: "topology.exit_v4", BackendID: "b1", Label: "IPv4 出口", Status: model.StatusTimeout, Reason: "context deadline exceeded"}},
	})

	view := model.ReportView{
		Title: defaultReportTitle, State: model.TaskPartial,
		BackendNames: map[string]string{"b1": "本机"},
		Page:         model.NewPage(0, 50, len(nodes)), GeneratedAt: at,
		Nodes: nodes,
	}

	_, exits, diags := topologyRowsLang(view, "en", false)
	var order []string
	for _, ex := range exits {
		order = append(order, ex.entry)
	}
	wantOrder := []string{"1", "1,2,3,4", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "12", "—"}
	if strings.Join(order, "|") != strings.Join(wantOrder, "|") {
		t.Fatalf("topology numeric entry order = %v, want %v", order, wantOrder)
	}
	if len(diags) != 1 || !strings.Contains(diags[0].reason, "timed out") {
		t.Fatalf("topology diagnostics = %+v, want 1 timeout diagnostic", diags)
	}

	pt := prepareTopology(face, view, 0, true, Options{MaskIP: boolPtr(false), Lang: "en"})
	if len(pt.exitSections) != 14 {
		t.Fatalf("expected 14 grouped exit sections, got %d", len(pt.exitSections))
	}
	if pt.exitSections[1].entryTag != "#1,2,3,4" {
		t.Fatalf("section[1].entryTag = %q, want #1,2,3,4", pt.exitSections[1].entryTag)
	}
	badgeText, _ := entryBadgeLayout(face, min(180, (pt.width-48)/3), pt.exitSections[1].entryTag)
	if badgeText != "#1,2,3,4" {
		t.Fatalf("multi-entry section header badge clipped to %q", badgeText)
	}
	if len(pt.summaryRows) == 0 || len(pt.diagLines) == 0 {
		t.Fatalf("expected topology summary and diagnostics, got summary=%d diags=%d", len(pt.summaryRows), len(pt.diagLines))
	}
	if pngBytes, err := RenderViewWithOptions(view, Options{MaskIP: boolPtr(false), Lang: "en"}); err != nil {
		t.Fatal(err)
	} else if _, err := png.Decode(bytes.NewReader(pngBytes)); err != nil {
		t.Fatal(err)
	}

	// Single-node pure topology adapts to a compact width (< 1360).
	singleTopo := model.ReportView{
		Title: defaultReportTitle, State: model.TaskCompleted,
		BackendNames: map[string]string{"b1": "本机"},
		Page:         model.NewPage(0, 10, 1), GeneratedAt: at,
		Nodes: []model.NodeView{{
			NodeID: "n1", Name: "HK-01",
			Entries: []netinfo.Network{entries[0]},
			Metrics: []model.MetricView{{ItemID: "topology.exit_v4", BackendID: "b1", Label: "IPv4 出口", Status: model.StatusSuccess, Network: &exit}},
		}},
	}
	stPNG, err := RenderViewWithOptions(singleTopo, Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	stCfg, err := png.DecodeConfig(bytes.NewReader(stPNG))
	if err != nil {
		t.Fatal(err)
	}
	if stCfg.Width >= topoMaxWidth || stCfg.Width < singleNarrowWidth {
		t.Fatalf("single-node pure topology width = %d, expected compact width in [%d, %d)", stCfg.Width, singleNarrowWidth, topoMaxWidth)
	}
}

func TestEmojiRenderingNoTofuAndSmartWordWrap(t *testing.T) {
	face, err := loadedFont()
	if err != nil {
		t.Fatal(err)
	}

	// 1. Variation selector U+FE0F adds zero advance and high-frequency emoji draw colored ink.
	if w1, w2 := face.measureW("✈️", 14, weightRegular), face.measureW("✈", 14, weightRegular); math.Abs(w1-w2) > 0.01 {
		t.Fatalf("U+FE0F changed width: with=%.2f without=%.2f", w1, w2)
	}
	bg := color.RGBA{0xff, 0xff, 0xff, 0xff}
	fg := color.RGBA{0x0f, 0x1d, 0x2c, 0xff}
	img := image.NewRGBA(image.Rect(0, 0, 320, 48))
	for y := 0; y < 48; y++ {
		for x := 0; x < 320; x++ {
			img.SetRGBA(x, y, bg)
		}
	}
	sample := "⚡🚀🔥💎⭐✈️🏠🟢🛡️🧠"
	endX := face.drawTextWScaled(img, 8, 10, sample, 20, weightSemiBold, 1, fg, color.RGBA{})
	if endX <= 120 {
		t.Fatalf("expected positive pen advance for emoji sample, got %.1f", endX)
	}
	colored := 0
	for y := 0; y < 48; y++ {
		for x := 0; x < 320; x++ {
			c := img.RGBAAt(x, y)
			if c != bg && (c.R != c.G || c.G != c.B) {
				colored++
			}
		}
	}
	if colored < 200 {
		t.Fatalf("expected crisp colored vector emoji pixels, found only %d", colored)
	}

	// Unknown unmapped emoji must NOT render the font's .notdef glyph 0 mask.
	notdefMask := face.maskW(0, 20, weightRegular)
	unkImg := image.NewRGBA(image.Rect(0, 0, 40, 40))
	notdefImg := image.NewRGBA(image.Rect(0, 0, 40, 40))
	face.drawTextWScaled(unkImg, 4, 8, "\U0001F9E0", 20, weightRegular, 1, fg, color.RGBA{})
	if notdefMask != nil {
		blendMask(notdefImg, 4+notdefMask.xoff, int(math.Round(8+face.ascentPixels(20)))+notdefMask.yoff, notdefMask, fg)
		if bytes.Equal(unkImg.Pix, notdefImg.Pix) {
			t.Fatal("unknown emoji fell back to raw .notdef tofu box")
		}
	}

	// 2. Smart word wrapping keeps English words and CIDRs intact at boundaries.
	words := wrapTextW(face, "Very Long International Transit Carrier", 13, weightRegular, 120)
	for _, line := range words {
		if face.measureW(line, 13, weightRegular) > 120.5 {
			t.Fatalf("wrapped line %q exceeds maxWidth 120", line)
		}
	}
	if len(words) < 2 || words[0] != "Very Long" {
		t.Fatalf("English word wrap broke mid-word: %#v", words)
	}

	cidrLines := wrapTextW(face, "香港 · AS4515 · 203.0.113.0/24", 12, weightRegular, 145)
	foundIntactCIDR := false
	for _, line := range cidrLines {
		if line == "203.0.113.0/24" {
			foundIntactCIDR = true
		}
	}
	if !foundIntactCIDR {
		t.Fatalf("CIDR split unnecessarily instead of wrapping at word boundary: %#v", cidrLines)
	}

	ipv6Lines := wrapTextW(face, "2001:db8:abcd:ef01::/64", 12, weightRegular, 110)
	if len(ipv6Lines) < 2 || !strings.HasSuffix(ipv6Lines[0], ":") {
		t.Fatalf("narrow IPv6 CIDR should break at ':' boundary, got %#v", ipv6Lines)
	}

	hyphenLines := wrapTextW(face, "HK-IPLC-Premium-Node", 13, weightSemiBold, 100)
	if len(hyphenLines) < 2 || !strings.HasSuffix(hyphenLines[0], "-") {
		t.Fatalf("hyphenated token should break at '-' boundary, got %#v", hyphenLines)
	}
}

func TestEnglishReportTranslatesPublicResultAndEnginePayloads(t *testing.T) {
	entry := netinfo.Network{Family: "IPv4", CIDR: "203.0.113.0/24", Country: "HK", ASN: 4515, Organization: "HKT"}
	exit4 := netinfo.Network{Family: "IPv4", CIDR: "198.51.100.0/24", Country: "JP", ASN: 2914, Organization: "NTT"}
	exit6 := netinfo.Network{Family: "IPv6", CIDR: "2001:db8:12::/48", Country: "US", ASN: 13335, Organization: "Cloudflare"}
	backendNet := netinfo.Network{Family: "IPv4", CIDR: "192.0.2.0/24", Country: "SG", ASN: 4657, Organization: "StarHub"}

	// Simulate real control.publicResult + engine measurement outputs (Chinese Region/Network.String/Reason/PartialLabel).
	svcFull := model.Measurement{
		NodeID: "n1", BackendID: "b1", ItemID: "service.netflix",
		Kind: model.MetricService, Unit: model.UnitText, Status: model.StatusSuccess,
		Evidence: "http_probe_full", ServiceRegion: "HK", HasText: true, Text: "完整解锁 · HK",
	}
	svcFull.DescribeServiceRegion()

	svcMainland := model.Measurement{
		NodeID: "n1", BackendID: "b1", ItemID: "service.custom.bili",
		Kind: model.MetricService, Unit: model.UnitText, Status: model.StatusPartial,
		Evidence: "http_probe_custom", PartialLabel: "仅大陆", ServiceRegion: "CN",
		HasText: true, Text: "仅大陆 · CN",
	}
	svcMainland.DescribeServiceRegion()

	svcOverseas := model.Measurement{
		NodeID: "n1", BackendID: "b1", ItemID: "service.custom.iqiyi",
		Kind: model.MetricService, Unit: model.UnitText, Status: model.StatusPartial,
		Evidence: "http_probe_custom", PartialLabel: "仅海外", ServiceRegion: "SG",
		HasText: true, Text: "仅海外 · SG",
	}
	svcOverseas.DescribeServiceRegion()

	svcWebOnly := model.Measurement{
		NodeID: "n1", BackendID: "b1", ItemID: "service.chatgpt",
		Kind: model.MetricService, Unit: model.UnitText, Status: model.StatusPartial,
		Evidence: "http_probe_partial", PartialLabel: "仅网页", ServiceRegion: "US",
		HasText: true, Text: "仅网页可用 · US",
	}
	svcWebOnly.DescribeServiceRegion()

	rs := model.ResultSet{
		TaskID: "task-public-en", State: model.TaskPartial,
		GeneratedAt:   time.Date(2026, 12, 4, 15, 4, 0, 0, time.UTC),
		NodeOrder:     []string{"n1"},
		NodeNames:     map[string]string{"n1": "HK-01"},
		NodeProtocols: map[string]string{"n1": "vless"},
		NodeEntrances: map[string][]netinfo.Network{"n1": {entry}},
		Backends:      []string{"b1"},
		BackendNames:  map[string]string{"b1": "本机"},
		Failure:       &model.Failure{Code: "task_failed", Message: "本次检测没有成功项，可在节点观测中查看原因。"},
		SelectedItems: []string{
			"network.dns", "topology.node_entry", "topology.entry_ip", "topology.exit_ip", "topology.exit_v4", "topology.exit_v6",
			"service.netflix", "service.custom.bili", "service.custom.iqiyi", "service.chatgpt",
		},
		Selection: model.ItemSelection{
			Selected: []string{
				"network.dns", "topology.node_entry", "topology.entry_ip", "topology.exit_ip", "topology.exit_v4", "topology.exit_v6",
				"service.netflix", "service.custom.bili", "service.custom.iqiyi", "service.chatgpt",
			},
			Offered: []model.TestItem{
				{ID: "network.dns", Label: "DNS 地区", Kind: model.MetricTopology, Unit: model.UnitText, Enabled: true},
				{ID: "topology.node_entry", Label: "节点入口解析", Kind: model.MetricTopology, Unit: model.UnitText, Enabled: true},
				{ID: "topology.entry_ip", Label: "后端公网出口", Kind: model.MetricTopology, Unit: model.UnitText, Enabled: true},
				{ID: "topology.exit_ip", Label: "出口 IP 与地区", Kind: model.MetricTopology, Unit: model.UnitText, Enabled: true},
				{ID: "topology.exit_v4", Label: "IPv4 出口", Kind: model.MetricTopology, Unit: model.UnitText, Enabled: true},
				{ID: "topology.exit_v6", Label: "IPv6 出口", Kind: model.MetricTopology, Unit: model.UnitText, Enabled: true},
				{ID: "service.netflix", Label: "Netflix", Kind: model.MetricService, Unit: model.UnitText, Enabled: true},
				{ID: "service.custom.bili", Label: "BiliCustom", Kind: model.MetricService, Unit: model.UnitText, Enabled: true},
				{ID: "service.custom.iqiyi", Label: "IqiyiCustom", Kind: model.MetricService, Unit: model.UnitText, Enabled: true},
				{ID: "service.chatgpt", Label: "ChatGPT", Kind: model.MetricService, Unit: model.UnitText, Enabled: true},
			},
		},
		Measurements: []model.Measurement{
			{NodeID: "n1", BackendID: "b1", ItemID: "network.dns", Kind: model.MetricTopology, Unit: model.UnitText, Status: model.StatusSuccess, HasText: true, Text: netinfo.Region("JP")},
			{NodeID: "n1", BackendID: "b1", ItemID: "topology.node_entry", Kind: model.MetricTopology, Unit: model.UnitText, Status: model.StatusSuccess, HasText: true, Text: entry.String(), Entries: []netinfo.Network{entry}},
			{NodeID: "n1", BackendID: "b1", ItemID: "topology.entry_ip", Kind: model.MetricTopology, Unit: model.UnitText, Status: model.StatusSuccess, HasText: true, Text: backendNet.String(), Network: &backendNet},
			{NodeID: "n1", BackendID: "b1", ItemID: "topology.exit_ip", Kind: model.MetricTopology, Unit: model.UnitText, Status: model.StatusSuccess, HasText: true, Text: exit4.String(), Network: &exit4},
			{NodeID: "n1", BackendID: "b1", ItemID: "topology.exit_v4", Kind: model.MetricTopology, Unit: model.UnitText, Status: model.StatusSuccess, HasText: true, Text: exit4.String(), Network: &exit4},
			{NodeID: "n1", BackendID: "b1", ItemID: "topology.exit_v6", Kind: model.MetricTopology, Unit: model.UnitText, Status: model.StatusSuccess, HasText: true, Text: exit6.String(), Network: &exit6},
			svcFull, svcMainland, svcOverseas, svcWebOnly,
		},
	}

	for _, mask := range []bool{true, false} {
		opts := Options{Lang: "en", MaskIP: boolPtr(mask)}
		view := BuildView(rs, model.NewPage(0, 10, 1), opts)
		if containsCJK(view.Nodes[0].Entrance) {
			t.Fatalf("mask=%v EN Entrance leaked CJK: %q", mask, view.Nodes[0].Entrance)
		}
		for _, m := range view.Nodes[0].Metrics {
			for _, field := range []string{m.Label, m.Summary, m.DisplayValue, m.Text, m.RegionSource, m.Reason} {
				if containsCJK(field) {
					t.Fatalf("mask=%v EN metric %s leaked CJK in %q", mask, m.ItemID, field)
				}
			}
			if !mask && m.ItemID == "topology.exit_ip" && !strings.Contains(m.DisplayValue, "198.51.100.0/24") {
				t.Fatalf("mask=false exit_ip lost CIDR: %q", m.DisplayValue)
			}
		}
		all := lineText(AllLines(rs, opts))
		if containsCJK(all) {
			t.Fatalf("mask=%v EN AllLines leaked CJK:\n%s", mask, all)
		}
		for _, want := range []string{"🇯🇵 Japan", "Mainland", "Overseas", "Web Only", "No test items succeeded"} {
			if !strings.Contains(all, want) {
				t.Fatalf("mask=%v EN AllLines missing %q:\n%s", mask, want, all)
			}
		}
		// Also verify direct applyViewOptions + RenderViewWithOptions on a ZH-built view with Lang="en".
		zhView := BuildView(rs, model.NewPage(0, 10, 1), Options{Lang: "zh", MaskIP: boolPtr(mask)})
		enDirect := applyViewOptions(zhView, opts)
		if containsCJK(enDirect.Nodes[0].Entrance) {
			t.Fatalf("mask=%v direct EN Entrance leaked CJK: %q", mask, enDirect.Nodes[0].Entrance)
		}
		for _, m := range enDirect.Nodes[0].Metrics {
			for _, field := range []string{m.Label, m.Summary, m.DisplayValue, m.Text, m.Reason} {
				if containsCJK(field) {
					t.Fatalf("mask=%v direct EN metric %s leaked CJK in %q", mask, m.ItemID, field)
				}
			}
		}
		if pngBytes, err := RenderViewWithOptions(zhView, opts); err != nil {
			t.Fatalf("mask=%v direct EN PNG render: %v", mask, err)
		} else if _, err := png.Decode(bytes.NewReader(pngBytes)); err != nil {
			t.Fatalf("mask=%v direct EN PNG decode: %v", mask, err)
		}
	}

	// Verify all built-in engine & control Chinese failure reasons translate with zero CJK.
	reasons := []string{
		"本次检测没有成功项，可在节点观测中查看原因。",
		"经节点连接服务失败",
		"服务请求未完成",
		"后端未配置此服务",
		"服务地址无效",
		"未知服务项",
		"回显地址族与检测目标不符",
		"未记录入口主机",
		"入口主机解析无结果",
		"未命中规则 · HTTP 403",
		"未识别状态 · HTTP 502",
		"客户端接口异常 · HTTP 500",
		"未识别到 Netflix 响应特征 · HTTP 404",
		"服务响应超时",
		"触发风控验证",
		"触发风控或拒绝访问",
		"服务限流风控",
		"内容地区受限",
		"ISP 受限",
		"未识别到哔哩哔哩响应特征",
	}
	for _, zh := range reasons {
		gotReason := ReasonLang(model.Measurement{Status: model.StatusUnknown, Message: zh}, "en")
		if gotReason == "" || containsCJK(gotReason) {
			t.Fatalf("ReasonLang(%q, en) leaked CJK or empty: %q", zh, gotReason)
		}
		gotReport := reportReasonLang(model.MetricView{Reason: zh}, "en")
		if gotReport == "" || containsCJK(gotReport) {
			t.Fatalf("reportReasonLang(%q, en) leaked CJK or empty: %q", zh, gotReport)
		}
	}
}

func TestTopologyExitRowHeightMatchesDrawWeight(t *testing.T) {
	face, err := loadedFont()
	if err != nil {
		t.Fatal(err)
	}
	entry := netinfo.Network{Family: "IPv4", CIDR: "203.0.113.0/24", Country: "HK", ASN: 4515, Organization: "HKT"}
	exit := netinfo.Network{Family: "IPv6", CIDR: "2001:db8:abcd:ef01::/64", Country: "US", ASN: 13335, Organization: "Cloudflare Inc."}
	view := model.ReportView{
		Title: defaultReportTitleEN, State: model.TaskCompleted,
		BackendNames: map[string]string{"b1": "Local"},
		Page:         model.NewPage(0, 10, 1),
		GeneratedAt:  time.Date(2026, 12, 4, 15, 4, 0, 0, time.UTC),
		Nodes: []model.NodeView{{
			NodeID: "n1", Name: "VeryLongPremiumTransitNodeName-WithMultipleSegments-01",
			Entries: []netinfo.Network{entry},
			Metrics: []model.MetricView{{ItemID: "topology.exit_v6", BackendID: "b1", Label: "IPv6 Exit", Status: model.StatusSuccess, Network: &exit}},
		}},
	}
	pt := prepareTopology(face, view, 0, true, Options{MaskIP: boolPtr(false), Lang: "en"})
	if len(pt.exitSections) != 1 || len(pt.exitSections[0].rows) != 1 {
		t.Fatalf("unexpected topology exit sections=%d", len(pt.exitSections))
	}
	row := pt.exitSections[0].rows[0]
	for col := 0; col < pt.outColNode; col++ {
		wt := exitColWeight(col, pt.outColCIDR, pt.outColNode)
		lines := wrapTextW(face, row.vals[col], 13, wt, pt.outWidths[col]-20)
		needH := max(40, 19*len(lines)+18)
		if row.h < needH {
			t.Fatalf("col %d (wt=%d) drawn lines=%d need height %d > prepared height %d", col, wt, len(lines), needH, row.h)
		}
	}
	nodeLines := 0
	for _, nl := range row.nodeLines {
		nodeLines += len(nl)
	}
	if needH := max(40, 19*nodeLines+18); row.h < needH {
		t.Fatalf("node col drawn lines=%d need height %d > prepared height %d", nodeLines, needH, row.h)
	}
}

func TestEmojiTagCharactersAndStrayModifiersAndDeclutteredCells(t *testing.T) {
	face, err := loadedFont()
	if err != nil {
		t.Fatal(err)
	}
	// 1. Unicode tag characters (subdivision flag sequences) add zero advance.
	englandTag := "🏴\U000E0067\U000E0062\U000E0065\U000E006E\U000E0067\U000E007F"
	if w1, w2 := face.measureW(englandTag, 14, weightRegular), face.measureW("🏴", 14, weightRegular); math.Abs(w1-w2) > 0.01 {
		t.Fatalf("Unicode tag chars changed advance: with=%.2f without=%.2f", w1, w2)
	}
	tok, rest, _, flag := nextTextToken("🇰\uFE0F🇷 韩国")
	if !flag || tok != "🇰\uFE0F🇷" || rest != " 韩国" {
		t.Fatalf("stray variation selector broke flag pairing: (%q, %q, %v)", tok, rest, flag)
	}
	tok2, rest2, _, flag2 := nextTextToken("🇭🇰\uFE0F 香港")
	if !flag2 || tok2 != "🇭🇰\uFE0F" || rest2 != " 香港" {
		t.Fatalf("trailing variation selector split flag cluster: (%q, %q, %v)", tok2, rest2, flag2)
	}

	// 2. De-cluttered matrix cells: normal successful latency/loss skip bordered pills; failures & unlocks keep pills.
	if useMatrixBadge(model.MetricView{ItemID: "latency.tcp", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 42}) {
		t.Fatal("successful latency cell should not render a heavy bordered badge")
	}
	if useMatrixBadge(model.MetricView{ItemID: "latency.loss", Unit: model.UnitPercent, Status: model.StatusSuccess, HasValue: true, Value: 0}) {
		t.Fatal("successful packet loss cell should not render a heavy bordered badge")
	}
	if !useMatrixBadge(model.MetricView{ItemID: "latency.tcp", Unit: model.UnitMillisecond, Status: model.StatusTimeout}) {
		t.Fatal("timeout latency cell must keep semantic badge")
	}
	if !useMatrixBadge(model.MetricView{ItemID: "service.netflix", Status: model.StatusSuccess}) {
		t.Fatal("service unlock cell must keep semantic badge")
	}
}

func TestVectorPrimitivesAreBandSafeAcrossThemes(t *testing.T) {
	const logicalW, logicalH = 320, 220
	for _, theme := range model.ReportThemes() {
		pal := paletteFor(theme)
		for _, scale := range []int{1, 2} {
			drawScene := func(img *image.RGBA) {
				c := sheetCanvas{img: img, pal: pal, scale: scale}
				c.hGradientRect3(0, 0, logicalW, 6, pal.accent, pal.accent2, pal.accent3)
				c.softShadowCard(14, 16, 130, 80, 12)
				c.softShadowCard(160, 16, 146, 180, 12)
				c.hGradientRoundRect(24, 30, 110, 16, 8, pal.speedDown, pal.speedDownEnd)
				c.ringGauge(80, 148, 22, 5, 0.78, pal.gaugeTrack, pal.success, pal.accent3)
				c.progressCapsule(20, 188, 120, 6, 0.65, pal.gaugeTrack, pal.speedUp, pal.speedUpEnd)
				c.cubicBezierRibbon(170, 52, 215, 52, 245, 160, 290, 160, 3.2, pal.flowColor(0), pal.flowColor(1), 0.68)
				c.cubicBezierRibbon(290, 60, 220, 120, 260, 180, 172, 172, 2.2, pal.flowColor(2), pal.flowColor(3), 0.55)
			}

			physW, physH := logicalW*scale, logicalH*scale
			full := image.NewRGBA(image.Rect(0, 0, physW, physH))
			for y := 0; y < physH; y++ {
				for x := 0; x < physW; x++ {
					full.SetRGBA(x, y, pal.paper)
				}
			}
			drawScene(full)

			// Render in narrow 37px horizontal bands to force crossings through shadows,
			// ring gauges, rounded capsules, and Bezier ribbons.
			banded := image.NewRGBA(image.Rect(0, 0, physW, physH))
			for y0 := 0; y0 < physH; y0 += 37 {
				y1 := min(physH, y0+37)
				band := banded.SubImage(image.Rect(0, y0, physW, y1)).(*image.RGBA)
				for y := y0; y < y1; y++ {
					for x := 0; x < physW; x++ {
						band.SetRGBA(x, y, pal.paper)
					}
				}
				drawScene(band)
			}

			if !bytes.Equal(full.Pix, banded.Pix) {
				t.Fatalf("theme=%s scale=%dx: banded primitive rendering diverged from full-frame render", theme, scale)
			}
		}
	}
}

func TestMatrixBandwidthBarsPeakHighlightAndHealthGauge(t *testing.T) {
	at := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	view := model.ReportView{
		Title:        defaultReportTitle,
		State:        model.TaskPartial,
		BackendNames: map[string]string{"b1": "上海"},
		Page:         model.NewPage(0, 10, 3),
		GeneratedAt:  at,
		Nodes: []model.NodeView{
			{
				NodeID: "n1", Name: "🇭🇰 HK-01", Protocol: "vless",
				Metrics: []model.MetricView{
					{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 36, DisplayValue: "36.00 ms"},
					{ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 420.5, DisplayValue: "420.50 Mbps"},
					{ItemID: "bandwidth.upload", BackendID: "b1", Label: "上传速度", Kind: model.MetricUpload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 185.0, DisplayValue: "185.00 Mbps"},
				},
			},
			{
				NodeID: "n2", Name: "🇯🇵 JP-02", Protocol: "trojan",
				Metrics: []model.MetricView{
					{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 180, DisplayValue: "180.00 ms"},
					{ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 140.0, DisplayValue: "140.00 Mbps"},
					{ItemID: "bandwidth.upload", BackendID: "b1", Label: "上传速度", Kind: model.MetricUpload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 60.0, DisplayValue: "60.00 Mbps"},
				},
			},
			{
				NodeID: "n3", Name: "🇺🇸 US-03", Protocol: "ss",
				Metrics: []model.MetricView{
					{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusTimeout},
					{ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusFailed},
					{ItemID: "bandwidth.upload", BackendID: "b1", Label: "上传速度", Kind: model.MetricUpload, Unit: model.UnitMegabit, Status: model.StatusFailed},
				},
			},
		},
	}

	face, err := loadedFont()
	if err != nil {
		t.Fatal(err)
	}
	ml := sizeMatrix(face, view, Options{})
	pm := ml.prepare(face, view, false, true, Options{})
	if pm.colBWCount[1] != 2 || pm.colMaxBW[1] != 420.5 {
		t.Fatalf("download bw stats = count:%d max:%.1f, want 2 / 420.5", pm.colBWCount[1], pm.colMaxBW[1])
	}
	if pm.colBWCount[2] != 2 || pm.colMaxBW[2] != 185.0 {
		t.Fatalf("upload bw stats = count:%d max:%.1f, want 2 / 185.0", pm.colBWCount[2], pm.colMaxBW[2])
	}
	foundGauge := false
	for _, row := range pm.summaryRows {
		for _, k := range row {
			if k.hasGauge && k.gaugePct > 0.6 && k.gaugePct < 0.7 {
				foundGauge = true
			}
		}
	}
	if !foundGauge {
		t.Fatalf("expected Healthy KPI card to configure ringGauge (~67%%), rows=%+v", pm.summaryRows)
	}

	for _, theme := range model.ReportThemes() {
		pal := paletteFor(theme)
		data, err := RenderViewWithOptions(view, Options{Scale: 1, Theme: theme})
		if err != nil {
			t.Fatalf("theme=%s render: %v", theme, err)
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("theme=%s decode: %v", theme, err)
		}
		// Verify both download and upload speed gradient endpoints appear in the matrix body.
		var downPx, upPx int
		b := img.Bounds()
		for y := matrixHeaderH + pm.summaryH; y < b.Max.Y-40; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				c := color.RGBAModel.Convert(img.At(x, y)).(color.RGBA)
				if c == pal.speedDown {
					downPx++
				}
				if c == pal.speedUp {
					upPx++
				}
			}
		}
		if downPx < 20 || upPx < 20 {
			t.Fatalf("theme=%s expected download/upload speed bar ink, got down=%d up=%d", theme, downPx, upPx)
		}
	}
}

func TestTopologyBezierFlowGraphAndLargeDegradation(t *testing.T) {
	face, err := loadedFont()
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)

	// 1. Moderate topology (2 entries -> 4 exits): Bezier flow canvas is enabled and draws colored curves.
	e1 := netinfo.Network{Family: "IPv4", CIDR: "113.108.10.0/24", Country: "CN", ASN: 4134, Organization: "Chinanet"}
	e2 := netinfo.Network{Family: "IPv4", CIDR: "203.0.113.0/24", Country: "HK", ASN: 4515, Organization: "HKT"}
	exits := []netinfo.Network{
		{Family: "IPv4", CIDR: "198.51.100.0/24", Country: "JP", ASN: 2914, Organization: "NTT"},
		{Family: "IPv4", CIDR: "198.51.101.0/24", Country: "SG", ASN: 7473, Organization: "Singtel"},
		{Family: "IPv4", CIDR: "198.51.102.0/24", Country: "US", ASN: 13335, Organization: "Cloudflare"},
		{Family: "IPv4", CIDR: "198.51.103.0/24", Country: "GB", ASN: 2856, Organization: "BT"},
	}
	moderate := model.ReportView{
		Title: defaultReportTitle, State: model.TaskCompleted,
		BackendNames: map[string]string{"b1": "上海"},
		Page:         model.NewPage(0, 50, 4), GeneratedAt: at,
		Nodes: []model.NodeView{
			{NodeID: "n1", Name: "🇯🇵 JP-01", Entries: []netinfo.Network{e1}, Metrics: []model.MetricView{{ItemID: "topology.exit_v4", BackendID: "b1", Label: "IPv4 出口", Status: model.StatusSuccess, Network: &exits[0]}}},
			{NodeID: "n2", Name: "🇸🇬 SG-02", Entries: []netinfo.Network{e1}, Metrics: []model.MetricView{{ItemID: "topology.exit_v4", BackendID: "b1", Label: "IPv4 出口", Status: model.StatusSuccess, Network: &exits[1]}}},
			{NodeID: "n3", Name: "🇺🇸 US-03", Entries: []netinfo.Network{e2}, Metrics: []model.MetricView{{ItemID: "topology.exit_v4", BackendID: "b1", Label: "IPv4 出口", Status: model.StatusSuccess, Network: &exits[2]}}},
			{NodeID: "n4", Name: "🇬🇧 GB-04", Entries: []netinfo.Network{e2}, Metrics: []model.MetricView{{ItemID: "topology.exit_v4", BackendID: "b1", Label: "IPv4 出口", Status: model.StatusSuccess, Network: &exits[3]}}},
		},
	}

	pt := prepareTopology(face, moderate, 0, true, Options{Lang: "en"})
	if !pt.flow.enabled || len(pt.flow.entries) != 2 || len(pt.flow.exits) != 4 || len(pt.flow.edges) != 4 {
		t.Fatalf("moderate topology flow = enabled:%v entries:%d exits:%d edges:%d", pt.flow.enabled, len(pt.flow.entries), len(pt.flow.exits), len(pt.flow.edges))
	}
	// Verify English flow labels have zero hardcoded CJK.
	locEN := localeFor("en")
	for _, s := range []string{locEN.flowTitle, locEN.flowEntryHeader, locEN.flowExitHeader, locEN.flowSummaryTag(2, 4), locEN.flowNodeBadge(3)} {
		if containsCJK(s) {
			t.Fatalf("English topology flow string leaked CJK: %q", s)
		}
	}

	for _, theme := range model.ReportThemes() {
		pal := paletteFor(theme)
		data, err := RenderViewWithOptions(moderate, Options{Scale: 1, Theme: theme, Lang: "en"})
		if err != nil {
			t.Fatalf("theme=%s render moderate topology: %v", theme, err)
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("theme=%s decode moderate topology: %v", theme, err)
		}
		// Middle corridor of the flow canvas should contain non-background ribbon pixels.
		flowTop := matrixHeaderH + 14 + max(kpiCardH, pt.summaryH) + 14 + 40 + 26
		flowBot := flowTop + pt.flow.diagramH
		midX0 := pt.width/2 - 30
		midX1 := pt.width/2 + 30
		ribbonPx := 0
		for y := flowTop; y < flowBot && y < img.Bounds().Max.Y; y++ {
			for x := midX0; x < midX1; x++ {
				if color.RGBAModel.Convert(img.At(x, y)) != pal.plotBg {
					ribbonPx++
				}
			}
		}
		if ribbonPx < 80 {
			t.Fatalf("theme=%s expected visible Bezier ribbons in flow corridor, got %d pixels", theme, ribbonPx)
		}
	}

	// Hidden entry or hidden exit disables flow canvas cleanly.
	if ptHideIn := prepareTopology(face, moderate, 0, true, Options{HideColumns: []string{"entry"}}); ptHideIn.flow.enabled {
		t.Fatal("flow graph should disable when entry column is hidden")
	}
	if ptHideOut := prepareTopology(face, moderate, 0, true, Options{HideColumns: []string{"exit"}}); ptHideOut.flow.enabled {
		t.Fatal("flow graph should disable when exit column is hidden")
	}

	// 2. Oversized topology (13 entries > 12) degrades gracefully to tables without flow canvas.
	var bigNodes []model.NodeView
	for i := 1; i <= 13; i++ {
		ent := netinfo.Network{Family: "IPv4", CIDR: fmt.Sprintf("203.0.%d.0/24", i), Country: "HK", ASN: uint32(4500 + i), Organization: "ISP"}
		ex := netinfo.Network{Family: "IPv4", CIDR: fmt.Sprintf("198.51.%d.0/24", i), Country: "JP", ASN: uint32(2900 + i), Organization: "ExitISP"}
		bigNodes = append(bigNodes, model.NodeView{
			NodeID: fmt.Sprintf("n%02d", i), Name: fmt.Sprintf("Node-%02d", i),
			Entries: []netinfo.Network{ent},
			Metrics: []model.MetricView{{ItemID: "topology.exit_v4", BackendID: "b1", Label: "IPv4 出口", Status: model.StatusSuccess, Network: &ex}},
		})
	}
	bigTopo := model.ReportView{
		Title: defaultReportTitle, State: model.TaskCompleted,
		BackendNames: map[string]string{"b1": "上海"},
		Page:         model.NewPage(0, 50, len(bigNodes)), GeneratedAt: at,
		Nodes: bigNodes,
	}
	ptBig := prepareTopology(face, bigTopo, 0, true, Options{MaskIP: boolPtr(false)})
	if ptBig.flow.enabled {
		t.Fatalf("oversized topology with %d entries (>%d) should gracefully disable flow canvas", len(ptBig.groups), topoFlowMaxEntries)
	}
	if data, err := RenderViewWithOptions(bigTopo, Options{Scale: 1, MaskIP: boolPtr(false)}); err != nil {
		t.Fatalf("render oversized topology: %v", err)
	} else if _, err := png.Decode(bytes.NewReader(data)); err != nil {
		t.Fatalf("decode oversized topology: %v", err)
	}

	// 3. Oversized exits (25 exits > 24 with 2 entries) also degrades gracefully.
	var wideExitNodes []model.NodeView
	for i := 1; i <= 25; i++ {
		ent := e1
		if i > 12 {
			ent = e2
		}
		ex := netinfo.Network{Family: "IPv4", CIDR: fmt.Sprintf("198.51.%d.0/24", i), Country: "US", ASN: uint32(13000 + i), Organization: "Carrier"}
		wideExitNodes = append(wideExitNodes, model.NodeView{
			NodeID: fmt.Sprintf("w%02d", i), Name: fmt.Sprintf("Wide-%02d", i),
			Entries: []netinfo.Network{ent},
			Metrics: []model.MetricView{{ItemID: "topology.exit_v4", BackendID: "b1", Label: "IPv4 出口", Status: model.StatusSuccess, Network: &ex}},
		})
	}
	wideExitTopo := model.ReportView{
		Title: defaultReportTitle, State: model.TaskCompleted,
		BackendNames: map[string]string{"b1": "上海"},
		Page:         model.NewPage(0, 50, len(wideExitNodes)), GeneratedAt: at,
		Nodes: wideExitNodes,
	}
	ptWide := prepareTopology(face, wideExitTopo, 0, true, Options{MaskIP: boolPtr(false)})
	if ptWide.flow.enabled {
		t.Fatalf("oversized topology with %d exits (>%d) should gracefully disable flow canvas", ptWide.uniqueExits, topoFlowMaxExits)
	}
}

func TestSingleNodeMetricTileFitMatchesDrawnGeometryAndAvoidsOverlap(t *testing.T) {
	face, err := loadedFont()
	if err != nil {
		t.Fatal(err)
	}
	const narrowTileW = (singleNarrowWidth - 48 - 12) / 2 // 330pt on 720pt narrow single-node sheet

	// 1. Borderline long badge / latency / text metrics that exceed exact drawn
	// geometry must NOT claim fitsTile=true (they fall back cleanly to wideRows).
	borderlineBadge := model.MetricView{
		ItemID: "service.netflix", Status: model.StatusSuccess,
		UnlockLevel: model.UnlockFull,
	}
	// Long label + medium badge value that used to pass 12pt/62pad or hit w-96 truncation:
	if metricFitsTile(face, "IP 质量与风控检测", "88.5 · Hosting · VPN · Tor", borderlineBadge, true, narrowTileW) {
		t.Fatal("oversized label+badge must fall back to wideRows on narrow 330pt tile")
	}
	// Tight badge where label(13pt)+val(13pt)+76 > 330 must not squeeze or truncate:
	if metricFitsTile(face, "Disney+ Streaming", "Originals 🇸🇬 SG · Cross-Region", borderlineBadge, true, narrowTileW) {
		t.Fatal("wide badge value must fall back to wideRows rather than truncating in tile")
	}

	// 2. Any metric that DOES pass metricFitsTile must have >= 16pt clear gap
	// between label and value/badge AND zero badge truncation.
	fitCases := []struct {
		name    string
		label   string
		val     string
		m       model.MetricView
		isBadge bool
	}{
		{"short tcp", "TCP 延迟", "38.40 ms", model.MetricView{ItemID: "latency.tcp", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 38.4}, false},
		{"short loss", "RTT 丢包率", "0%", model.MetricView{ItemID: "latency.loss", Unit: model.UnitPercent, Status: model.StatusSuccess, HasValue: true, Value: 0}, false},
		{"short unlock", "Netflix", "解锁 🇭🇰 HK", borderlineBadge, true},
		{"medium stun", "UDP 类型", "Port Restricted Cone", model.MetricView{ItemID: "network.udp", Status: model.StatusSuccess, NATType: model.NATPortRestrictedCone}, true},
		{"short exit", "出口地区", "🇭🇰 香港 · AS4515", model.MetricView{ItemID: "topology.exit_ip", Status: model.StatusSuccess}, false},
	}
	for _, tc := range fitCases {
		if !metricFitsTile(face, tc.label, tc.val, tc.m, tc.isBadge, narrowTileW) {
			continue
		}
		labelW := int(math.Ceil(face.measureW(tc.label, 13, weightMedium)))
		labelRight := tileLabelLeft + labelW
		if tc.isBadge {
			tw := int(math.Ceil(face.measureW(tc.val, 13, weightSemiBold)))
			maxBadgeW := max(40, narrowTileW-tileLabelLeft-labelW-tileMinGap-tileRightPad)
			if tw+tileBadgePadX > maxBadgeW {
				t.Fatalf("%s: badge width %d exceeds maxBadgeW %d (would truncate prematurely)", tc.name, tw+tileBadgePadX, maxBadgeW)
			}
			bw := min(maxBadgeW, tw+tileBadgePadX)
			bx := narrowTileW - tileRightPad - bw
			if bx-labelRight < tileMinGap {
				t.Fatalf("%s: badge left %d - label right %d = %d < min gap %d", tc.name, bx, labelRight, bx-labelRight, tileMinGap)
			}
		} else {
			wt := weightSemiBold
			if isTileLatencyOrLoss(tc.m) {
				wt = weightBold
			}
			valW := int(math.Ceil(face.measureW(tc.val, 15, wt)))
			if isTileLatencyOrLoss(tc.m) {
				valW = max(tileLatencyBarW, valW)
			}
			valLeft := narrowTileW - tileRightPad - valW
			if valLeft-labelRight < tileMinGap {
				t.Fatalf("%s: value left %d - label right %d = %d < min gap %d", tc.name, valLeft, labelRight, valLeft-labelRight, tileMinGap)
			}
		}
	}

	// 3. Render a 720pt narrow single-node sheet with both compact and borderline
	// fallback metrics and verify crisp rendering in light & dark themes.
	at := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	view := model.ReportView{
		Title: defaultReportTitleEN, State: model.TaskCompleted,
		BackendNames: map[string]string{"b1": "Local"},
		Page:         model.NewPage(0, 10, 1), GeneratedAt: at,
		Nodes: []model.NodeView{{
			NodeID: "n1", Name: "🇭🇰 HK-Compact", Protocol: "vless",
			Metrics: []model.MetricView{
				{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP Latency", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 42.8, DisplayValue: "42.80 ms"},
				{ItemID: "network.udp", BackendID: "b1", Label: "UDP NAT", Status: model.StatusSuccess, NATType: model.NATPortRestrictedCone},
				{ItemID: "service.netflix", BackendID: "b1", Label: "Netflix Streaming", Status: model.StatusSuccess, Summary: "Unlocked 🇺🇸 US · Cross-Region", UnlockLevel: model.UnlockFull},
				{ItemID: "network.ip_risk", BackendID: "b1", Label: "IP Risk Quality", Status: model.StatusSuccess, IPQuality: &model.IPQuality{Score: floatPtr(78), RiskLevel: "high", IPType: "hosting", Proxy: boolPtr(true), VPN: boolPtr(true)}},
			},
		}},
	}
	for _, theme := range []string{model.ReportThemeLight, model.ReportThemeDark} {
		data, err := RenderViewWithOptions(view, Options{Scale: 1, Theme: theme, Lang: "en"})
		if err != nil {
			t.Fatalf("theme=%s render narrow single-node: %v", theme, err)
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("theme=%s decode: %v", theme, err)
		}
		if cfg.Width != singleNarrowWidth {
			t.Fatalf("theme=%s width = %d, want %d", theme, cfg.Width, singleNarrowWidth)
		}
	}
}

func TestBandedShadowClippingMatchesFullFrameForKPIAndFlowCards(t *testing.T) {
	face, err := loadedFont()
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	e1 := netinfo.Network{Family: "IPv4", CIDR: "113.108.10.0/24", Country: "CN", ASN: 4134, Organization: "Chinanet"}
	ex1 := netinfo.Network{Family: "IPv4", CIDR: "198.51.100.0/24", Country: "JP", ASN: 2914, Organization: "NTT"}
	ex2 := netinfo.Network{Family: "IPv4", CIDR: "198.51.101.0/24", Country: "US", ASN: 13335, Organization: "Cloudflare"}

	pal := lightPalette()
	opts := Options{Theme: model.ReportThemeLight, Scale: 1}

	// Verify standalone topology (KPI cards + Bezier flow card) produces byte-identical
	// pixels when sliced right through the 5pt shadow below KPI and flow cards.
	topoView := model.ReportView{
		Title: defaultReportTitle, State: model.TaskCompleted,
		BackendNames: map[string]string{"b1": "上海"},
		Page:         model.NewPage(0, 10, 2), GeneratedAt: at,
		Nodes: []model.NodeView{
			{NodeID: "n1", Name: "JP-01", Entries: []netinfo.Network{e1}, Metrics: []model.MetricView{{ItemID: "topology.exit_v4", BackendID: "b1", Label: "IPv4 出口", Status: model.StatusSuccess, Network: &ex1}}},
			{NodeID: "n2", Name: "US-02", Entries: []netinfo.Network{e1}, Metrics: []model.MetricView{{ItemID: "topology.exit_v4", BackendID: "b1", Label: "IPv4 出口", Status: model.StatusSuccess, Network: &ex2}}},
		},
	}
	pt := prepareTopology(face, topoView, 0, true, opts)
	h := pt.draw(nil, face, topoView, pal, 1, opts)

	kpiBottom := matrixHeaderH + 14 + max(kpiCardH, pt.summaryH)
	flowBottom := kpiBottom + 14 + pt.flow.cardH

	full := image.NewRGBA(image.Rect(0, 0, pt.width, h))
	for y := 0; y < h; y++ {
		for x := 0; x < pt.width; x++ {
			full.SetRGBA(x, y, pal.paper)
		}
	}
	pt.draw(full, face, topoView, pal, 1, opts)

	// Cut horizontal bands at exact card bottoms (kpiBottom+1 and flowBottom+1)
	// so the lower 4px of each softShadowCard lands in the NEXT band.
	seams := []int{0, kpiBottom + 1, flowBottom + 1, h}
	banded := image.NewRGBA(image.Rect(0, 0, pt.width, h))
	for i := 0; i < len(seams)-1; i++ {
		y0, y1 := seams[i], seams[i+1]
		band := banded.SubImage(image.Rect(0, y0, pt.width, y1)).(*image.RGBA)
		for y := y0; y < y1; y++ {
			for x := 0; x < pt.width; x++ {
				band.SetRGBA(x, y, pal.paper)
			}
		}
		pt.draw(band, face, topoView, pal, 1, opts)
	}
	if !bytes.Equal(full.Pix, banded.Pix) {
		t.Fatalf("topology banded render with seams at card shadow edges (%v) diverged from full-frame render", seams)
	}

	// Same shadow-seam check for matrix KPI grid.
	matView := model.ReportView{
		Title: defaultReportTitle, State: model.TaskCompleted,
		BackendNames: map[string]string{"b1": "上海"},
		Page:         model.NewPage(0, 10, 2), GeneratedAt: at,
		Nodes: []model.NodeView{
			{NodeID: "n1", Name: "HK-01", Protocol: "vless", Metrics: []model.MetricView{{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 35, DisplayValue: "35.00 ms"}}},
			{NodeID: "n2", Name: "JP-01", Protocol: "trojan", Metrics: []model.MetricView{{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 65, DisplayValue: "65.00 ms"}}},
		},
	}
	ml := sizeMatrix(face, matView, opts)
	pm := ml.prepare(face, matView, false, true, opts)
	mh := pm.draw(nil, face, matView, pal, 1, opts)
	mKpiBottom := matrixHeaderH + 14 + max(kpiCardH, pm.summaryH)

	mFull := image.NewRGBA(image.Rect(0, 0, ml.width, mh))
	for y := 0; y < mh; y++ {
		for x := 0; x < ml.width; x++ {
			mFull.SetRGBA(x, y, pal.paper)
		}
	}
	pm.draw(mFull, face, matView, pal, 1, opts)

	mBanded := image.NewRGBA(image.Rect(0, 0, ml.width, mh))
	for _, seg := range [][2]int{{0, mKpiBottom + 1}, {mKpiBottom + 1, mh}} {
		band := mBanded.SubImage(image.Rect(0, seg[0], ml.width, seg[1])).(*image.RGBA)
		for y := seg[0]; y < seg[1]; y++ {
			for x := 0; x < ml.width; x++ {
				band.SetRGBA(x, y, pal.paper)
			}
		}
		pm.draw(band, face, matView, pal, 1, opts)
	}
	if !bytes.Equal(mFull.Pix, mBanded.Pix) {
		t.Fatalf("matrix banded render with seam at KPI shadow edge (y=%d) diverged from full-frame render", mKpiBottom+1)
	}
}

func TestBrandWordmarkDynamicWidthPreventsTitleOverlap(t *testing.T) {
	face, err := loadedFont()
	if err != nil {
		t.Fatal(err)
	}
	pal := lightPalette()
	longBrand := "Shione Enterprise Telemetry Cloud Edition"
	longTitle := "Ultra Long Custom Benchmark Title That Must Truncate Cleanly Before Reaching The Brand Pill"
	pillW := sheetCanvas{face: face, pal: pal, scale: 1}.brandWordmark(700, 17, 26, longBrand)
	if pillW <= 180 {
		t.Fatalf("expected long brand pillW > 180, got %d", pillW)
	}

	at := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	entry := netinfo.Network{Family: "IPv4", CIDR: "203.0.113.0/24", Country: "HK", ASN: 4515, Organization: "HKT"}
	exit := netinfo.Network{Family: "IPv4", CIDR: "198.51.100.0/24", Country: "JP", ASN: 2914, Organization: "NTT"}

	layouts := map[string]struct {
		view       model.ReportView
		titleBandY [2]int
	}{
		"matrix": {
			view: model.ReportView{
				Title: longTitle, State: model.TaskCompleted, BackendNames: map[string]string{"b1": "Local"},
				Page: model.NewPage(0, 10, 2), GeneratedAt: at,
				Nodes: []model.NodeView{
					{NodeID: "n1", Name: "HK-01", Protocol: "vless", Metrics: []model.MetricView{{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 35, DisplayValue: "35.00 ms"}}},
					{NodeID: "n2", Name: "JP-01", Protocol: "trojan", Metrics: []model.MetricView{{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 55, DisplayValue: "55.00 ms"}}},
				},
			},
			titleBandY: [2]int{16, 42},
		},
		"single": {
			view: model.ReportView{
				Title: longTitle, State: model.TaskCompleted, BackendNames: map[string]string{"b1": "Local"},
				Page: model.NewPage(0, 10, 1), GeneratedAt: at,
				Nodes: []model.NodeView{
					{NodeID: "n1", Name: "HK-01", Protocol: "vless", Metrics: []model.MetricView{{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 35, DisplayValue: "35.00 ms"}}},
				},
			},
			titleBandY: [2]int{14, 34},
		},
		"topology": {
			view: model.ReportView{
				Title: longTitle, State: model.TaskCompleted, BackendNames: map[string]string{"b1": "Local"},
				Page: model.NewPage(0, 10, 2), GeneratedAt: at,
				Nodes: []model.NodeView{
					{NodeID: "n1", Name: "HK-01", Entries: []netinfo.Network{entry}, Metrics: []model.MetricView{{ItemID: "topology.exit_v4", BackendID: "b1", Label: "IPv4 Exit", Status: model.StatusSuccess, Network: &exit}}},
					{NodeID: "n2", Name: "JP-01", Entries: []netinfo.Network{entry}, Metrics: []model.MetricView{{ItemID: "topology.exit_v4", BackendID: "b1", Label: "IPv4 Exit", Status: model.StatusSuccess, Network: &exit}}},
				},
			},
			titleBandY: [2]int{16, 42},
		},
	}

	for name, tc := range layouts {
		data, err := RenderViewWithOptions(tc.view, Options{Scale: 1, Theme: model.ReportThemeLight, Title: longTitle, Brand: longBrand})
		if err != nil {
			t.Fatalf("%s render: %v", name, err)
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("%s decode: %v", name, err)
		}
		// Inspect a clean 10px gutter immediately left of the brand pill; it must contain
		// only header gradient pixels (no dark title text ink colliding into the brand pill).
		w := img.Bounds().Dx()
		pillLeft := w - 24 - pillW
		for y := tc.titleBandY[0]; y < tc.titleBandY[1]; y++ {
			for x := pillLeft - 11; x <= pillLeft-2; x++ {
				got := color.RGBAModel.Convert(img.At(x, y)).(color.RGBA)
				want := lerpRGBA(pal.headerGradStart, pal.headerGradEnd, float64(x)/float64(max(1, w-1)))
				dr := int(got.R) - int(want.R)
				dg := int(got.G) - int(want.G)
				db := int(got.B) - int(want.B)
				if dr < -2 || dr > 2 || dg < -2 || dg > 2 || db < -2 || db > 2 {
					t.Fatalf("%s: title text overlapped brand gutter at (%d,%d): got=%v want=%v (pillLeft=%d)", name, x, y, got, want, pillLeft)
				}
			}
		}
	}
}

func TestPrecisionMinimalistVisualInvariantsAndBandedEquivalence(t *testing.T) {
	face, err := loadedFont()
	if err != nil {
		t.Fatal(err)
	}

	// 1. Tight hairline card shadow: no horizontal side bloat or >2px bottom haze,
	// while keeping grounded 1-2px underside shadow and single-encoding Bento metric tiles.
	for _, theme := range model.ReportThemes() {
		pal := paletteFor(theme)
		img := image.NewRGBA(image.Rect(0, 0, 260, 120))
		for y := 0; y < 120; y++ {
			for x := 0; x < 260; x++ {
				img.SetRGBA(x, y, pal.paper)
			}
		}
		c := sheetCanvas{img: img, face: face, pal: pal, scale: 1}
		m := model.MetricView{
			ItemID: "latency.tcp", Unit: model.UnitMillisecond,
			Status: model.StatusSuccess, HasValue: true, Value: 42.5,
		}
		drawMetricTile(c, 20, 20, 220, 52, "TCP 延迟", "42.50 ms", m, pal.success, false)

		// Outside left edge and 3px below card must stay pure paper (tight shadow, zero diffuse haze).
		if got := img.RGBAAt(19, 46); got != pal.paper {
			t.Fatalf("theme=%s left exterior pixel = %v, want pure paper %v (no side shadow bloat)", theme, got, pal.paper)
		}
		if got := img.RGBAAt(130, 75); got != pal.paper {
			t.Fatalf("theme=%s 3px-below shadow pixel = %v, want pure paper %v", theme, got, pal.paper)
		}
		// 1px directly below card bottom should carry grounded shadow darkening.
		if got := img.RGBAAt(130, 72); got == pal.paper {
			t.Fatalf("theme=%s expected grounded 1px bottom shadow below card", theme)
		}
		// Left interior edge of Bento tile must be pure surface (redundant left stripe removed).
		if got := img.RGBAAt(22, 46); got != pal.surface {
			t.Fatalf("theme=%s tile left interior = %v, want pure surface %v (no left color bar)", theme, got, pal.surface)
		}
		// Single semantic status dot center at (x+14, y+h/2) renders semantic tone.
		if got := img.RGBAAt(34, 46); got != pal.success {
			t.Fatalf("theme=%s tile status dot center = %v, want %v", theme, got, pal.success)
		}
	}

	// 2. All 4 themes render single-node, matrix, and topology flow sheets with byte-exact
	// banded equivalence (64px strips crossing cards, speed plots, capsules, and Bezier ports).
	at := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	e1 := netinfo.Network{Family: "IPv4", CIDR: "113.108.10.0/24", Country: "CN", ASN: 4134, Organization: "Chinanet"}
	e2 := netinfo.Network{Family: "IPv4", CIDR: "203.0.113.0/24", Country: "HK", ASN: 4515, Organization: "HKT"}
	ex1 := netinfo.Network{Family: "IPv4", CIDR: "198.51.100.0/24", Country: "JP", ASN: 2914, Organization: "NTT"}
	ex2 := netinfo.Network{Family: "IPv4", CIDR: "198.51.101.0/24", Country: "US", ASN: 13335, Organization: "Cloudflare"}

	singleView := model.ReportView{
		Title: defaultReportTitle, State: model.TaskCompleted,
		BackendNames: map[string]string{"b1": "上海"},
		Page:         model.NewPage(0, 10, 1), GeneratedAt: at,
		Nodes: []model.NodeView{{
			NodeID: "n1", Name: "🇭🇰 HK-01", Protocol: "vless", Entrance: formatNetwork(e2, true),
			Metrics: []model.MetricView{
				{
					ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度",
					Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess,
					HasValue: true, Value: 312.4, DisplayValue: "312.40 Mbps",
					Samples: []model.Sample{
						{Offset: time.Second, Value: 280},
						{Offset: 2 * time.Second, Value: 345},
						{Offset: 3 * time.Second, Value: 312},
					},
				},
				{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 34.2, DisplayValue: "34.20 ms"},
				{ItemID: "service.netflix", BackendID: "b1", Label: "Netflix", Kind: model.MetricService, Status: model.StatusSuccess, Summary: "解锁 🇭🇰 HK", UnlockLevel: model.UnlockFull},
			},
		}},
	}
	matrixView := model.ReportView{
		Title: defaultReportTitle, State: model.TaskPartial,
		BackendNames: map[string]string{"b1": "上海"},
		Page:         model.NewPage(0, 10, 2), GeneratedAt: at,
		Nodes: []model.NodeView{
			{NodeID: "n1", Name: "🇭🇰 HK-01", Protocol: "vless", Entrance: formatNetwork(e2, true), Metrics: []model.MetricView{
				{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 32, DisplayValue: "32.00 ms"},
				{ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 360, DisplayValue: "360.00 Mbps"},
				{ItemID: "service.netflix", BackendID: "b1", Label: "Netflix", Kind: model.MetricService, Status: model.StatusSuccess, Summary: "解锁 🇭🇰 HK", UnlockLevel: model.UnlockFull},
			}},
			{NodeID: "n2", Name: "🇯🇵 JP-02", Protocol: "trojan", Entrance: formatNetwork(e1, true), Metrics: []model.MetricView{
				{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusTimeout},
				{ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 180, DisplayValue: "180.00 Mbps"},
				{ItemID: "service.netflix", BackendID: "b1", Label: "Netflix", Kind: model.MetricService, Status: model.StatusPartial, Summary: "仅自制 🇯🇵 JP", UnlockLevel: model.UnlockPartial},
			}},
		},
	}
	topoView := model.ReportView{
		Title: defaultReportTitle, State: model.TaskCompleted,
		BackendNames: map[string]string{"b1": "上海"},
		Page:         model.NewPage(0, 10, 2), GeneratedAt: at,
		Nodes: []model.NodeView{
			{NodeID: "n1", Name: "🇯🇵 JP-01", Entries: []netinfo.Network{e1}, Metrics: []model.MetricView{{ItemID: "topology.exit_v4", BackendID: "b1", Label: "IPv4 出口", Status: model.StatusSuccess, Network: &ex1}}},
			{NodeID: "n2", Name: "🇺🇸 US-02", Entries: []netinfo.Network{e2}, Metrics: []model.MetricView{{ItemID: "topology.exit_v4", BackendID: "b1", Label: "IPv4 出口", Status: model.StatusSuccess, Network: &ex2}}},
		},
	}

	checkBanded := func(t *testing.T, label string, pal reportPalette, w, h int, drawFn func(dst *image.RGBA)) {
		t.Helper()
		full := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				full.SetRGBA(x, y, pal.paper)
			}
		}
		drawFn(full)

		banded := image.NewRGBA(image.Rect(0, 0, w, h))
		for y0 := 0; y0 < h; y0 += 64 {
			y1 := min(h, y0+64)
			band := banded.SubImage(image.Rect(0, y0, w, y1)).(*image.RGBA)
			for y := y0; y < y1; y++ {
				for x := 0; x < w; x++ {
					band.SetRGBA(x, y, pal.paper)
				}
			}
			drawFn(band)
		}
		if !bytes.Equal(full.Pix, banded.Pix) {
			t.Fatalf("%s: banded 64px render diverged from full-frame render", label)
		}
	}

	for _, theme := range model.ReportThemes() {
		pal := paletteFor(theme)
		opts := Options{Theme: theme, Scale: 1}

		sw := nodeSheetWidth(singleView)
		sh := drawNodeSheet(nil, face, singleView, sw, pal, 1, opts)
		checkBanded(t, theme+"/single", pal, sw, sh, func(dst *image.RGBA) {
			drawNodeSheet(dst, face, singleView, sw, pal, 1, opts)
		})

		ml := sizeMatrix(face, matrixView, opts)
		pm := ml.prepare(face, matrixView, false, true, opts)
		mh := pm.draw(nil, face, matrixView, pal, 1, opts)
		checkBanded(t, theme+"/matrix", pal, ml.width, mh, func(dst *image.RGBA) {
			pm.draw(dst, face, matrixView, pal, 1, opts)
		})

		pt := prepareTopology(face, topoView, 0, true, opts)
		th := pt.draw(nil, face, topoView, pal, 1, opts)
		checkBanded(t, theme+"/topology", pal, pt.width, th, func(dst *image.RGBA) {
			pt.draw(dst, face, topoView, pal, 1, opts)
		})
	}
}
