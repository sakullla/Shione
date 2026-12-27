package report

import (
	"bytes"
	"fmt"
	"image"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/model"
)

// Interleave backend results as BuildView does, including colliding names and
// a timeout on the final row and backend.
func comparisonView() model.ReportView {
	v := model.ReportView{Title: defaultReportTitleZH, State: model.TaskPartial, Page: model.NewPage(0, 50, 4),
		BackendNames: map[string]string{"a": "上海", "b": "上海", "c": "Tokyo • International"}}
	for i := 0; i < 4; i++ {
		n := model.NodeView{Name: "🇭🇰 香港 · Premium", NodeID: fmt.Sprint(i), Protocol: "vless"}
		for _, item := range []string{"bandwidth.download", "bandwidth.upload"} {
			for j, backend := range []string{"a", "b", "c"} {
				avg := float64(8 * (i + j + 1))
				m := model.MetricView{ItemID: item, BackendID: backend, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: avg,
					Samples: []model.Sample{{Offset: time.Second, Value: 0}, {Offset: 2 * time.Second, Value: avg * 2}}}
				if i == 3 && backend == "c" {
					m.Status, m.HasValue, m.Samples, m.Reason = model.StatusTimeout, false, nil, "context deadline exceeded"
				}
				n.Metrics = append(n.Metrics, m)
			}
		}
		v.Nodes = append(v.Nodes, n)
	}
	return v
}

func TestWidePanelsPreserveEveryMeasurement(t *testing.T) {
	face, err := loadedFont()
	if err != nil {
		t.Fatal(err)
	}
	v := comparisonView()
	opts := Options{Lang: "en"}
	raw := sizeMatrix(face, v, opts)
	orig := slices.Clone(raw.cols)
	layouts := raw.panels()
	if len(layouts) != 3 || !slices.Equal(raw.cols, orig) {
		t.Fatalf("panels=%d, input mutated=%t", len(layouts), !slices.Equal(raw.cols, orig))
	}
	pm := preparePanels(face, v, false, opts)
	if pm.stats.okNodes != 3 || pm.stats.totalNodes != 4 || pm.stats.issueNodes != 1 || pm.issues.count != 2 || len(pm.issues.reasons) != 1 {
		t.Fatalf("page counts inflated by panels: %+v / %+v", pm.stats, pm.issues)
	}
	seen := map[int]bool{}
	for _, panel := range append([]preparedMatrix{pm}, pm.more...) {
		l := panel.layout
		if l.width != pm.layout.width || l.width > 1320 || l.name != raw.name || len(panel.rows) != len(v.Nodes) {
			t.Fatalf("panel too wide or lost node identity: %+v", l)
		}
		for _, col := range l.cols {
			if col.backendID != l.cols[0].backendID {
				t.Fatal("split a backend that would fit in its own section")
			}
		}
		if l.backendName(v, "a") == l.backendName(v, "b") {
			t.Fatal("duplicate backends indistinguishable")
		}
		for i := 0; i < len(l.cols); i += 3 {
			col := l.cols[i]
			if i+2 >= len(l.cols) || seen[col.metricIdx] {
				t.Fatalf("split or duplicated: %+v", col)
			}
			seen[col.metricIdx] = true
			for j, kind := range []matrixColKind{colKindSpeedAvg, colKindSpeedMax, colKindSpeedSeries} {
				c := l.cols[i+j]
				if c.kind != kind || c.metricIdx != col.metricIdx || c.backendID != v.Nodes[0].Metrics[c.metricIdx].BackendID {
					t.Fatalf("wrong source column: %+v", c)
				}
				want := 4
				if c.backendID == "c" {
					want = 3
				}
				if panel.success[i+j] != want || panel.rated[i+j] != 4 {
					t.Errorf("column counts %d/%d, want %d/4", panel.success[i+j], panel.rated[i+j], want)
				}
			}
		}
	}
	if len(seen)*3 != len(orig) {
		t.Fatalf("retained %d of %d source columns", 3*len(seen), len(orig))
	}
}

func TestMeasuredPeaksAreIndependentOfMeans(t *testing.T) {
	face, err := loadedFont()
	if err != nil {
		t.Fatal(err)
	}
	v := model.ReportView{Page: model.NewPage(0, 10, 2)}
	for i, avg := range []float64{80, 160} {
		m := model.MetricView{ItemID: "bandwidth.download", Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: avg,
			Samples: []model.Sample{{Value: []float64{240, 200}[i]}}}
		v.Nodes = append(v.Nodes, model.NodeView{Metrics: []model.MetricView{m}})
	}
	pm := preparePanels(face, v, false, Options{SpeedUnit: model.SpeedUnitMBs})
	summary := map[string]string{}
	for _, it := range pm.summaryItems {
		summary[it.label] = it.val
	}
	if summary["最高下载均速"] != "20.00 MB/s" || summary["下载峰值"] != "30.00 MB/s" {
		t.Fatalf("summary=%v", summary)
	}
	m := v.Nodes[0].Metrics[0]
	m.Samples = nil
	if _, ok := extractPeakSpeedMbps(m); ok {
		t.Fatal("average substituted for absent peak")
	}
	m.Value = 0
	m.Samples = []model.Sample{{Value: 0}, {Value: math.NaN()}, {Value: math.Inf(1)}, {Value: -1}}
	if peak, ok := extractPeakSpeedMbps(m); !ok || peak != 0 || validSamples(m.Samples) != 1 {
		t.Fatal("valid zero discarded or invalid values counted")
	}
	m.Status = model.StatusFailed
	if _, ok := extractPeakSpeedMbps(m); ok {
		t.Fatal("failed observation counted as peak")
	}
}

func TestSparseSpeedTraceLeavesTimeGaps(t *testing.T) {
	for _, tc := range []struct {
		name    string
		samples []model.Sample
		xs      []int
	}{
		{"one", []model.Sample{{Offset: time.Second, Value: 0}}, []int{103}},
		{"missing seconds", []model.Sample{{Offset: time.Second, Value: 0}, {Offset: 4 * time.Second, Value: 16}}, []int{28, 103}},
		{"invalid middle", []model.Sample{{Value: 1}, {Offset: time.Second, Value: math.NaN()}, {Offset: 2 * time.Second, Value: 5}}, []int{3, 103}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			img := image.NewRGBA(image.Rect(0, 0, 106, 24))
			if !sparseTrace(tc.samples) {
				t.Fatal("would produce an interpolated curve")
			}
			drawSparseTrace(sheetCanvas{img: img, pal: paletteForOptions(Options{})}, tc.samples, 0, 106, func(float64) float64 { return 12 })
			for _, x := range tc.xs {
				if img.RGBAAt(x, 12).A == 0 {
					t.Errorf("missing point at %d", x)
				}
			}
			for x := 0; x < 106; x++ {
				if img.RGBAAt(x, 12).A > 0 && !slices.ContainsFunc(tc.xs, func(px int) bool { return px-3 <= x && x <= px+3 }) {
					t.Fatalf("spurious point or interpolated gap at %d", x)
				}
			}
		})
	}
}

// The last window is stamped when the transfer stops, a few milliseconds past
// the full second. It must render the same waveform as an exact final second.
func TestLateFinalSpeedWindowKeepsWaveform(t *testing.T) {
	face, err := loadedFont()
	if err != nil {
		t.Fatal(err)
	}
	render := func(last time.Duration) []byte {
		m := model.MetricView{Status: model.StatusSuccess, HasValue: true, Value: 130}
		for i := 1; i <= 15; i++ {
			m.Samples = append(m.Samples, model.Sample{Offset: time.Duration(i) * time.Second, Value: float64(80 + i*37%100)})
		}
		m.Samples[14].Offset = last
		img := image.NewRGBA(image.Rect(0, 0, 140, 48))
		drawSpeedSeriesCell(sheetCanvas{img: img, face: face, pal: paletteForOptions(Options{})}, 0, 0, 140, 48, m, 400, Options{})
		return img.Pix
	}
	exact := render(15 * time.Second)
	if !slices.Equal(exact, render(15*time.Second+3*time.Millisecond)) {
		t.Error("late final window changed the waveform")
	}
	if slices.Equal(exact, render(16*time.Second)) {
		t.Error("a missing second must keep its gap")
	}
}

func TestGroupedDiagnosticsPreserveAffectedNodesAndOmissions(t *testing.T) {
	face, err := loadedFont()
	if err != nil {
		t.Fatal(err)
	}
	v := model.ReportView{Page: model.NewPage(0, 50, 16)}
	reasons := []string{"请求超时", "连接被重置", "节点地址解析失败", "经节点 TCP 连接失败", "连接被拒绝", "握手超时", "认证失败", "连接被对端关闭", "远端拒绝目标地址", "服务响应超时", "服务拒绝访问"}
	for i := 0; i < 16; i++ {
		m := model.MetricView{ItemID: "topology.exit_v4", Status: model.StatusFailed, Reason: reasons[max(0, min(i-2, 10))]}
		if i < 3 {
			m.Reason = "context deadline exceeded"
		}
		n := model.NodeView{Name: "同名节点", NodeID: fmt.Sprint(i), Metrics: []model.MetricView{m}}
		if i == 0 {
			m.ItemID = "topology.exit_v6"
			m.Reason = "no route to host"
			n.Metrics = append(n.Metrics, m)
		}
		v.Nodes = append(v.Nodes, n)
	}
	pt := prepareTopology(face, v, Options{})
	if pt.affected != 16 || len(pt.diagnostics) != 17 || len(pt.diagRows) != 12 || pt.diagOmitted != 0 {
		t.Fatalf("affected=%d, raw=%d, rows=%d, omitted=%d", pt.affected, len(pt.diagnostics), len(pt.diagRows), pt.diagOmitted)
	}
	if label := pt.diagRows[0].nodeLabel; !strings.Contains(label, "×3") || !strings.Contains(label, "3. 同名节点") {
		t.Fatalf("joined node identities=%q", label)
	}
	v.Nodes[11].Metrics = append(v.Nodes[11].Metrics, model.MetricView{ItemID: "topology.exit_v6", Status: model.StatusFailed, Reason: "different issue"})
	pt = prepareTopology(face, v, Options{})
	if pt.diagOmitted != 4 || len(pt.diagRows) != 12 {
		t.Fatalf("omitted=%d, expected 4 raw items, rows=%d", pt.diagOmitted, len(pt.diagRows))
	}
}

func TestReportFailurePrivacyAndTimeoutPrecedence(t *testing.T) {
	v := model.ReportView{Failure: &model.Failure{Message: "dial 203.0.113.15 failed"}}
	masked := applyViewOptions(v, Options{})
	if strings.Contains(masked.Failure.Message, "203.0.113.15") || !strings.Contains(v.Failure.Message, "203.0.113.15") {
		t.Fatal("failure IP leaked or original mutated")
	}
	var issues nodeIssues
	for _, item := range []string{"latency.tcp", "latency.http"} {
		issues.add(model.MetricView{ItemID: item, Status: model.StatusFailed, FailureOwner: model.OwnerNode, Reason: "https://private.example/sub?token=secret"}, "", "zh", true)
	}
	if len(issues.reasons) != 1 || len(issues.labels[issues.reasons[0]]) != 2 || strings.Contains(issues.reasons[0], "secret") || !issues.retry {
		t.Fatalf("unsafe or duplicate issue: %+v", issues)
	}
	m := model.MetricView{ItemID: "network.udp", Status: model.StatusTimeout, NATType: model.NATUnknown}
	if got := matrixCellValue(m, colKindMetric, true, "zh", model.SpeedUnitMBs); got != "超时" {
		t.Fatalf("NAT label overrode timeout: %s", got)
	}
}

func TestCompactFooterAndInlineScale(t *testing.T) {
	face, err := loadedFont()
	if err != nil {
		t.Fatal(err)
	}
	v := comparisonView()
	v.Meta = &model.ReportMeta{HasElapsed: true, ElapsedSeconds: 12}
	for _, opts := range []Options{
		{Theme: model.ReportThemeDark, ScaleTiers: model.ScaleTiersFine},
		{Theme: model.ReportThemeLight, ScaleTiers: model.ScaleTiersStandard},
	} {
		pal := paletteForOptions(opts)
		for i, value := range pal.grading.speedThresholds {
			if pal.speedHeatCell(value).bar != pal.grading.speedCells[i+1].bar {
				t.Fatalf("wrong inline color at %f", value)
			}
		}
		pm := preparePanels(face, v, false, opts)
		if len(pm.footer.line1Wrapped) != 0 || !strings.Contains(pm.footer.line2Left, "12s") || strings.Contains(pm.footer.line2Left, "上海") {
			t.Fatalf("expected a single footer without duplicate backend names: %+v", pm.footer)
		}
	}
}

func TestReviewUnknownFailureCannotLeakIntoImage(t *testing.T) {
	for _, lang := range []string{"zh", "en"} {
		for _, secret := range []string{"password: example-secret", "X-API-Key: example-secret", "example-secret TCP dials through the node failed", "example-secret", "DNS 回显无结果：回显服务返回 HTTP example-secret"} {
			if s := reportReasonLang(model.MetricView{Reason: secret, Detail: "raw"}, lang); strings.Contains(s, "example-secret") || s == "" {
				t.Errorf("untrusted metric reason %q", s)
			}
			if s := failureTextLang(&model.Failure{Message: secret}, lang); strings.Contains(s, "example-secret") || s == "" {
				t.Errorf("untrusted task reason %q", s)
			}
		}
		for _, mode := range []string{"single", "matrix", "topology"} {
			render := func(text string) []byte {
				m := model.MetricView{ItemID: "latency.tcp", Status: model.StatusFailed, Reason: text, Detail: text}
				if mode == "topology" {
					m.ItemID = "topology.exit_v4"
				}
				n := model.NodeView{Name: "A", Metrics: []model.MetricView{m}}
				v := model.ReportView{Nodes: []model.NodeView{n}, Failure: &model.Failure{Message: text}, State: model.TaskFailed}
				if mode == "matrix" {
					v.Nodes = append(v.Nodes, n)
				}
				v.Page = model.NewPage(0, 10, len(v.Nodes))
				b, err := RenderViewWithOptions(v, Options{Scale: 1, Lang: lang})
				if err != nil {
					t.Fatal(err)
				}
				return b
			}
			if !bytes.Equal(render("X-API-Key: example-secret"), render("password: a-different-secret")) {
				t.Errorf("%s %s PNG differs with private error payload", lang, mode)
			}
		}
	}
}

func TestReviewSingleBackendCollision(t *testing.T) {
	v := comparisonView()
	groups := groupNodeMetricsByBackend(v, v.Nodes[0], localeFor("zh"))
	if groups[0].name != "1 · 上海" || groups[1].name != "2 · 上海" {
		t.Fatalf("ambiguous backend labels %q and %q", groups[0].name, groups[1].name)
	}
}

func TestReviewContinuationHasTimestampBackendAndPageSummary(t *testing.T) {
	face, err := loadedFont()
	if err != nil {
		t.Fatal(err)
	}
	top := func(info topBarInfo) []byte {
		img := image.NewRGBA(image.Rect(0, 0, 780, matrixContHeaderH))
		drawReportTopBar(sheetCanvas{face: face, img: img, pal: lightPalette()}, 780, info)
		return img.Pix
	}
	info := topBarInfo{title: "Example", page: model.NewPage(1, 10, 30), pageTag: "2/3", timestamp: "2026-12-02 10:30 UTC", lang: "en", backends: []string{"Shanghai"}, kpis: []summaryItem{{label: "Healthy", val: "8/10"}}}
	baseline := top(info)
	for _, field := range []string{"timestamp", "backend", "summary"} {
		other := info
		switch field {
		case "timestamp":
			other.timestamp = "2026-12-02 12:30 UTC"
		case "backend":
			other.backends = []string{"Tokyo"}
		case "summary":
			other.kpis = []summaryItem{{label: "Healthy", val: "5/10"}}
		}
		if bytes.Equal(baseline, top(other)) {
			t.Errorf("%s missing on second page", field)
		}
	}
}

func TestReviewTopologyTaskSummaryAndGroupedNodes(t *testing.T) {
	face, err := loadedFont()
	if err != nil {
		t.Fatal(err)
	}
	v := model.ReportView{Page: model.NewPage(1, 6, 18), Failure: &model.Failure{Message: "请求超时"}}
	for i := 0; i < 6; i++ {
		m := model.MetricView{ItemID: "topology.exit_v4", Status: model.StatusTimeout, Reason: "context deadline exceeded"}
		if i == 4 {
			m.Status = model.StatusSuccess
		}
		v.Nodes = append(v.Nodes, model.NodeView{Name: "Hong Kong", NodeID: fmt.Sprint(i), Metrics: []model.MetricView{m}})
	}
	pt := prepareTopology(face, v, Options{})
	if len(pt.diagRows) != 1 || len(pt.diagnostics) != 5 || !strings.Contains(pt.diagRows[0].nodeLabel, "#12") || !strings.Contains(pt.diagRows[0].nodeLabel, "#10") {
		t.Errorf("unexpected issue rows %+v", pt.diagRows)
	}
	first, err := RenderViewWithOptions(v, Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	v.Failure = nil
	second, err := RenderViewWithOptions(v, Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("task-level duplicate changed rendered item counts or reasons")
	}
}

func TestReviewValidZeroStatistics(t *testing.T) {
	m := model.MetricView{ItemID: "bandwidth.download", Status: model.StatusSuccess, Unit: model.UnitMegabit, HasValue: true, Stats: &model.Stats{Count: 2}}
	if peak, ok := extractPeakSpeedMbps(m); !ok || peak != 0 {
		t.Error("measured zero peak lost")
	}
	m.Value = 80
	m.Samples = []model.Sample{{Offset: time.Second, Value: 80}, {Offset: 2 * time.Second, Value: 80}}
	render := func(count int) []byte {
		m.Stats = &model.Stats{Count: count, Max: 80, Peak: 80, Min: 80, Mean: 80}
		v := model.ReportView{Page: model.NewPage(0, 1, 1), Nodes: []model.NodeView{{Name: "A", Metrics: []model.MetricView{m}}}}
		b, err := RenderViewWithOptions(v, Options{Scale: 1})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	if bytes.Equal(render(2), render(0)) {
		t.Fatal("zero jitter not distinguished from missing statistics")
	}
}

// The engine flushes a partial final interval. The high bar should occupy
// only 1/11 of the chart, and older samples without offsets still share it evenly.
func TestReviewPartialSpeedWindow(t *testing.T) {
	for _, scale := range []int{1, 2} {
		for _, timed := range []bool{false, true} {
			img := image.NewRGBA(image.Rect(0, 0, 220*scale, 80*scale))
			samples := []model.Sample{{Value: 10}, {Value: 100}}
			if timed {
				samples[0].Offset = time.Second
				samples[1].Offset = 1100 * time.Millisecond
			}
			c := sheetCanvas{img: img, pal: lightPalette(), scale: scale}
			drawSingleNodeHeatmapBars(c, 0, 0, 220, 80, []float64{10, 100}, samples, 100, model.ReportStyleModern)
			first := -1
			for x := 0; x < 220*scale; x++ {
				if img.RGBAAt(x, 20*scale).A != 0 {
					first = x
					break
				}
			}
			want := 110
			if timed {
				want = 200
			}
			if first < want*scale || first > (want+2)*scale {
				t.Fatalf("scale=%d timed=%v bar begins at %d, want near %d", scale, timed, first, want*scale)
			}
		}
	}
}

func classifiedFailureResult() model.ResultSet {
	exit := model.TestItem{ID: "topology.exit_v4", Label: "IPv4 出口", Kind: model.MetricTopology, Unit: model.UnitIP, Enabled: true}
	download := model.TestItem{ID: "bandwidth.download", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Enabled: true}
	rs := model.ResultSet{TaskID: "failure", State: model.TaskFailed, NodeOrder: []string{"a", "b", "c"},
		NodeNames: map[string]string{"a": "Hong Kong", "b": "Tokyo", "c": "Seoul"}, Backends: []string{"local"},
		Selection:   model.ItemSelection{Selected: []string{exit.ID, download.ID}, Offered: []model.TestItem{exit, download}},
		GeneratedAt: time.Date(2026, 12, 2, 10, 30, 0, 0, time.UTC)}
	for _, id := range rs.NodeOrder {
		msg := "exit echo request failed: password: private-value"
		if id == "b" {
			msg = "exit echo response has no IP"
		}
		rs.Measurements = append(rs.Measurements,
			model.Measurement{NodeID: id, BackendID: "local", ItemID: exit.ID, Kind: exit.Kind, Unit: exit.Unit, Status: model.StatusFailed, Message: msg},
			model.Measurement{NodeID: id, BackendID: "local", ItemID: download.ID, Kind: download.Kind, Unit: download.Unit, Status: model.StatusFailed, Message: "download target answered HTTP 403"})
	}
	return rs
}

func TestBuildViewKeepsClassifiedReasonsDistinct(t *testing.T) {
	face, err := loadedFont()
	if err != nil {
		t.Fatal(err)
	}
	rs := classifiedFailureResult()
	for _, lang := range []string{"zh", "en"} {
		opts := Options{Lang: lang}
		v := BuildView(rs, model.NewPage(0, 10, 3), opts)
		want := []string{"出口回显请求失败", "出口回显未返回 IP", "测速目标拒绝请求（HTTP 403）"}
		if lang == "en" {
			want = []string{"Exit echo request failed", "Exit echo returned no IP", "Target rejected the request (HTTP 403)"}
		}
		pt := prepareTopology(face, v, opts)
		if len(pt.diagRows) != 2 || pt.diagRows[0].reason != want[0] || pt.diagRows[1].reason != want[1] || !strings.Contains(pt.diagRows[0].nodeLabel, "×2") {
			t.Errorf("%s exit diagnostics lost cause or count: %+v", lang, pt.diagRows)
		}
		pm := preparePanels(face, v, false, opts)
		for _, reason := range want {
			if len(pm.issues.labels[reason]) == 0 {
				t.Errorf("missing %q among %v", reason, pm.issues.reasons)
			}
		}
		for _, m := range rs.Measurements {
			view := cellStatus(t, v, m.NodeID, m.BackendID, m.ItemID)
			zh, en, ok := model.FriendlyReason(m.Message)
			expected := zh
			if lang == "en" {
				expected = en
			}
			if got := reportReasonLang(view, lang); !ok || got != expected || strings.Contains(got, "private-value") {
				t.Errorf("%s item %s reason=%q, expected %q", lang, m.ItemID, got, expected)
			}
		}
	}
}

func TestClassifiedReasonsNeverEchoDynamicWorkerText(t *testing.T) {
	rs := classifiedFailureResult()
	for _, message := range []string{model.SubscriptionDNSFailure("private-value"), "no private-value targets configured", "DNS 回显无结果：回显服务返回 HTTP private-value", "unclassified private-value"} {
		rs.Measurements[0].Message = message
		for _, lang := range []string{"zh", "en"} {
			v := BuildView(rs, model.NewPage(0, 10, 3), Options{Lang: lang})
			m := cellStatus(t, v, "a", "local", "topology.exit_v4")
			if got := reportReasonLang(m, lang); got != publicReason("原因未知", lang) {
				t.Fatalf("%s unsafe reason %q", lang, got)
			}
		}
	}
}
