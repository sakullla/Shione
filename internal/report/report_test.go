package report

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/netinfo"
)

func TestCardClippingMatchesCompositedLayers(t *testing.T) {
	for _, bounds := range []image.Rectangle{
		image.Rect(0, 0, 100, 130),   // whole card
		image.Rect(0, 42, 100, 65),   // band through the opaque interior
		image.Rect(25, 105, 98, 117), // clipped lower corners and border
	} {
		got, want := image.NewRGBA(bounds), image.NewRGBA(bounds)
		sheetCanvas{img: got}.card(4, 6, 88, 105, 10)
		sheetCanvas{img: want}.roundRectBorder(4, 6, 88, 105, 10, canvasColor, cardBorder)
		if !bytes.Equal(got.Pix, want.Pix) {
			t.Errorf("card pixels changed in %v", bounds)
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
	lines := AllLines(result, Options{PageSize: 10})
	var text strings.Builder
	for _, line := range lines {
		text.WriteString(line.Text)
		text.WriteString("\n")
	}
	all := text.String()
	for _, want := range []string{
		"TCP 延迟：成功 0.00 ms",
		"下载速度：失败（dial tcp 127.0.0.1:9: connection refused）",
		"未选择：Netflix 可用性",
	} {
		if !strings.Contains(all, want) {
			t.Fatalf("report lines missing %q:\n%s", want, all)
		}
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
		pages, err := RenderPages(result, Options{})
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(pages[0].PNG))
		if err != nil {
			t.Fatal(err)
		}
		if img.Bounds().Dx() != singleNarrowWidth {
			t.Fatalf("samples=%t: width = %d, want %d", sampled, img.Bounds().Dx(), singleNarrowWidth)
		}
		heights[sampled] = img.Bounds().Dy()
		// Inspect the speed plot box: headerH(104) + gap(16) + plotYOffset(90) = 210..286
		bars := 0
		maxRun := 0
		for y := 215; y < 282; y++ {
			run := 0
			for x := 40; x < singleNarrowWidth-40; x++ {
				if color.RGBAModel.Convert(img.At(x, y)) == speedDownColor {
					bars++
					run++
					if run > maxRun {
						maxRun = run
					}
				} else {
					run = 0
				}
			}
		}
		if (bars > 0) != sampled {
			t.Errorf("samples=%t, chart pixels=%d", sampled, bars)
		}
		if sampled && maxRun > 32 {
			t.Errorf("sampled bar width = %d px, expected bounded <= 32 px", maxRun)
		}
	}
	if heights[false] >= heights[true] {
		t.Errorf("unsampled height (%d) should be more compact than sampled height (%d)", heights[false], heights[true])
	}
}

func TestRenderPagesProducesPNGWithExpectedSizeAndColors(t *testing.T) {
	pages, err := RenderPages(sampleResult(), Options{PageSize: 10, Now: time.Unix(0, 0).UTC()})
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
	if img.Bounds().Dx() != singleNarrowWidth {
		t.Fatalf("width = %d, want %d", img.Bounds().Dx(), singleNarrowWidth)
	}
	if img.Bounds().Dy() < pageMinH {
		t.Fatalf("height = %d, want >= %d", img.Bounds().Dy(), pageMinH)
	}
	if topLeft := color.RGBAModel.Convert(img.At(2, 2)); topLeft != canvasColor {
		t.Fatalf("header top-left = %v, want pure white %v", topLeft, canvasColor)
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
	if inked < 500 {
		t.Fatalf("rendered image has only %d non-white pixels", inked)
	}
	if green == 0 {
		t.Fatal("no green success text was rendered")
	}
	if red == 0 {
		t.Fatal("no red failure text was rendered")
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
	if img.Bounds().Dy() <= pageMinH {
		t.Fatalf("wrapped long reason did not grow the image: height=%d", img.Bounds().Dy())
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
	// Default PageSize (0) renders all nodes into a single unpaginated PNG.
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
	if cfg.Height < totalNodes*38 {
		t.Fatalf("tall PNG height = %d, expected >= %d", cfg.Height, totalNodes*38)
	}
	if _, err := png.Decode(bytes.NewReader(pages[0].PNG)); err != nil {
		t.Fatalf("decode full tall PNG: %v", err)
	}
	t.Logf("300-node single PNG: %dx%d, %.1f KiB, rendered in %v",
		cfg.Width, cfg.Height, float64(len(pages[0].PNG))/1024.0, time.Since(start))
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
		name  string
		view  model.ReportView
		wantW int
	}{
		{"single download only", mkView(down), singleNarrowWidth},
		{"non-speed only", mkView(tcp), singleNarrowWidth},
		{"dual speed download+upload", mkView(down, up, tcp), singleWideWidth},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, err := RenderView(tc.view)
			if err != nil {
				t.Fatalf("RenderView: %v", err)
			}
			cfg, err := png.DecodeConfig(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("DecodeConfig: %v", err)
			}
			if cfg.Width != tc.wantW {
				t.Fatalf("width = %d, want %d", cfg.Width, tc.wantW)
			}
		})
	}
}

func TestLightHeaderAcrossAllReportLayouts(t *testing.T) {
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

	for name, view := range cases {
		t.Run(name, func(t *testing.T) {
			data, err := RenderView(view)
			if err != nil {
				t.Fatalf("RenderView(%s): %v", name, err)
			}
			img, err := png.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("decode(%s): %v", name, err)
			}
			// Top corners must be crisp white (no dark night gradient banner).
			for _, pt := range []image.Point{{2, 2}, {img.Bounds().Dx() - 3, 2}} {
				got := color.RGBAModel.Convert(img.At(pt.X, pt.Y))
				if got != canvasColor {
					t.Errorf("%s header pixel at %v = %v, want white %v", name, pt, got, canvasColor)
				}
			}
		})
	}
}

func TestUnifiedPacketLossSemantics(t *testing.T) {
	for _, tc := range []struct {
		pct      float64
		wantTone color.RGBA
		wantBg   color.RGBA
	}{
		{0, successColor, color.RGBA{0xec, 0xfd, 0xf5, 0xff}},
		{10, warningColor, color.RGBA{0xff, 0xfb, 0xeb, 0xff}},
		{49.9, warningColor, color.RGBA{0xff, 0xfb, 0xeb, 0xff}},
		{50, failureColor, color.RGBA{0xfe, 0xf2, 0xf2, 0xff}},
		{100, failureColor, color.RGBA{0xfe, 0xf2, 0xf2, 0xff}},
	} {
		if got := lossColor(tc.pct); got != tc.wantTone {
			t.Errorf("lossColor(%.1f) = %v, want %v", tc.pct, got, tc.wantTone)
		}
		bg, _, _ := metricBadgeColors(model.MetricView{
			ItemID: "latency.loss", Status: model.StatusSuccess, HasValue: true, Value: tc.pct,
		})
		if bg != tc.wantBg {
			t.Errorf("metricBadgeColors(loss=%.1f) bg = %v, want %v", tc.pct, bg, tc.wantBg)
		}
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
