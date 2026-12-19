package report

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/diagnostics"
	"github.com/tideecho/tideecho/internal/model"
)

func diagnosticHop(n, sent, received int) diagnostics.Hop {
	h := diagnostics.Hop{Number: n, Sent: sent, Received: &received, Loss: floatPtr(100 * float64(sent-received) / float64(sent))}
	if received > 0 {
		ms := float64(n) * 4.4
		h.Responders = []string{fmt.Sprintf("H%d", n)}
		h.Avg = floatPtr(ms)
		h.Last = floatPtr(ms + 0.6)
		h.Best = floatPtr(ms - 0.4)
		h.Worst = floatPtr(ms + 2)
		h.StdDev = floatPtr(1.3)
	}
	return h
}

func diagnosticFixture() model.ResultSet {
	a := diagnostics.Segment{Side: "entry", Origin: "backend", Target: "privateEntry", Address: "203.0.113.201", Condition: "privateCondition", Requested: 10, Rounds: 10, Family: 4, Protocol: "icmp", Candidate: true, Started: 1796207400, State: "reached"}
	b := diagnostics.Segment{Side: "exit", Origin: "probe", Target: "privateExit", Requested: 10, Rounds: 10, Family: 6, Protocol: "tcp", Port: 443, Started: 1796207412, State: "reached"}
	for i := 1; i <= 6; i++ {
		reply := 10
		if i == 2 {
			reply = 0
		}
		a.Hops = append(a.Hops, diagnosticHop(i, 10, reply))
		if i == 6 {
			reply = 8
		}
		b.Hops = append(b.Hops, diagnosticHop(i, 10, reply))
		if i == 4 {
			alt := diagnosticHop(i, 10, 9)
			alt.Responders = []string{"H7"}
			b.Hops = append(b.Hops, alt)
		}
	}
	a.Hops[0].Private, b.Hops[0].Private = true, true
	for i, asn := range []uint32{4134, 4809, 2914, 2497} {
		h := &a.Hops[i+2]
		h.Country, h.ASN = []string{"CN", "CN", "JP", "JP"}[i], asn
	}
	for i, asn := range []uint32{2497, 2914, 2516, 3491, 45102} {
		h := &b.Hops[i+2]
		h.Country, h.ASN = []string{"JP", "JP", "JP", "HK", "HK"}[i], asn
	}
	b.Hops[4].Best, b.Hops[4].Worst, b.Hops[4].Avg, b.Hops[4].StdDev = floatPtr(15), floatPtr(31), floatPtr(21), floatPtr(4.6)
	a.Destination = &a.Hops[len(a.Hops)-1]
	b.Destination = &b.Hops[len(b.Hops)-1]
	o := &diagnostics.Observation{Mode: diagnostics.Both, Segments: []diagnostics.Segment{a, b}}
	return diagnosticResult(routeItem, o)
}

func diagnosticResult(item string, o *diagnostics.Observation) model.ResultSet {
	return model.ResultSet{TaskID: "privateTask", State: model.TaskCompleted, Backends: []string{"privateBackend"}, NodeOrder: []string{"privateNode"},
		NodeNames: map[string]string{"privateNode": "privateNodeAlias"}, BackendNames: map[string]string{"privateBackend": "privateProbeAlias"},
		GeneratedAt: time.Unix(1796207425, 0).UTC(), SelectedItems: []string{item}, Measurements: []model.Measurement{{NodeID: "privateNode", BackendID: "privateBackend", ItemID: item, Status: model.StatusSuccess, HasText: true, Text: "privateDetail", Diagnostic: o}}}
}
func diagnosticView(rs model.ResultSet, opts Options) model.ReportView {
	return BuildView(rs, model.NewPage(0, 1, len(rs.NodeOrder)), opts)
}

func TestDiagnosticPublicPNGAndIndependentDestinations(t *testing.T) {
	rs := diagnosticFixture()
	opts := Options{MaskIP: boolPtr(false)}
	view := diagnosticView(rs, opts)
	obs := view.Nodes[0].Metrics[0].Diagnostic
	if obs == nil || len(obs.Segments) != 2 {
		t.Fatal("BuildView lost route evidence")
	}
	if b, _ := json.Marshal(obs); bytes.Contains(b, []byte("private")) || bytes.Contains(b, []byte("203.0.113")) {
		t.Fatalf("projection leaked %s", b)
	}
	if rs.Measurements[0].Diagnostic.Segments[0].Address == "" {
		t.Fatal("mutated private task")
	}
	blocks := prepareDiagnostics(view, opts).blocks
	if len(blocks) != 2 {
		t.Fatal("expected two independent segments")
	}
	a, b := blocks[0], blocks[1]
	if !strings.Contains(a.endpoint, "🇯🇵 日本") || !strings.Contains(b.endpoint, "AS45102") || a.peak >= b.peak || !a.rows[0].hop.Private {
		t.Fatalf("missing geo or shared scale: %s %s", a.endpoint, b.endpoint)
	}
	if a.facts[2].value != "0%" || b.facts[2].value != "20%" || b.facts[1].value != "8" || missedPct(a.rows[1].hop) != "100%" || diagNumber(a.rows[1].hop.RTT()) != "—" || !strings.Contains(a.note, "限制回复") {
		t.Fatalf("mixed intermediate and destination stats %+v %+v", a, b)
	}
	if !strings.Contains(a.title, "候选") || !strings.Contains(b.title, "出口探针") || !strings.Contains(b.context, "IPv6") || !strings.Contains(b.context, "443") {
		t.Fatal("missing real measurement conditions")
	}
	if b.rows[3].hop.Number != 4 || b.rows[4].hop.Number != 4 || b.rows[3].aliases == b.rows[4].aliases {
		t.Fatal("multipath collapsed")
	}
	image, err := RenderViewWithOptions(view, opts)
	if err != nil {
		t.Fatal(err)
	}
	// Real node and backend names are displayed for clarity (just like matrix
	// and topology reports), while raw entry IPs, condition fingerprints,
	// private target aliases, and hop org/detail must never affect the PNG.
	if !strings.Contains(a.title, "privateNodeAlias") || !strings.Contains(a.title, "privateProbeAlias") {
		t.Fatalf("expected real node and backend names in route header, got %q", a.title)
	}
	if strings.Contains(a.title+a.context+fmt.Sprint(a.pathSteps), "203.0.113") ||
		strings.Contains(a.title+a.context+fmt.Sprint(a.pathSteps), "privateEntry") ||
		strings.Contains(a.title+a.context+fmt.Sprint(a.pathSteps), "privateCondition") ||
		strings.Contains(b.title+b.context+fmt.Sprint(b.pathSteps), "privateExit") {
		t.Fatalf("sensitive entry address, condition, or private target leaked into blocks: %+v %+v", a, b)
	}
	view.Nodes[0].Metrics[0].Diagnostic = rs.Measurements[0].Diagnostic
	other, err := RenderViewWithOptions(view, opts)
	if err != nil || !bytes.Equal(image, other) {
		t.Fatal("raw diagnostic address, condition or private target alias changed PNG")
	}
	opts.WatermarkEnabled = boolPtr(true)
	opts.WatermarkText = "Protected"
	protected, err := RenderViewWithOptions(view, opts)
	if err != nil || bytes.Equal(protected, image) {
		t.Fatal("protected watermark missing")
	}
}

func TestDiagnosticHiddenAndEmptyPageStayPrivate(t *testing.T) {
	apps := appObservations()
	apps["route"] = diagnosticFixture()
	for name, rs := range apps {
		t.Run(name, func(t *testing.T) {
			hidden := Options{HideColumns: rs.SelectedItems, ViewMode: model.ReportViewTopology}
			page := model.NewPage(0, 1, 1)
			v := BuildView(rs, page, hidden)
			if len(v.Nodes[0].Metrics) != 0 {
				t.Fatal("hidden metrics returned")
			}
			sheet := prepareDiagnostics(v, hidden)
			if len(sheet.blocks) != 1 || len(sheet.blocks[0].facts) > 0 || len(sheet.blocks[0].rows) > 0 {
				t.Fatal("missing safe placeholder for a hidden diagnostic")
			}
			if _, err := RenderPage(rs, page, hidden); err != nil {
				t.Fatal(err)
			}
			rs.NodeOrder = append(rs.NodeOrder, "other")
			rs.NodeNames["other"] = "another node"
			missing := BuildView(rs, model.NewPage(1, 1, 2), Options{})
			if blocks := prepareDiagnostics(missing, Options{}).blocks; len(blocks) != 1 || !strings.Contains(blocks[0].title, "#2") {
				t.Fatal("page without observations fell back to ordinary rendering")
			}
			rs.NodeOrder = nil
			empty := BuildView(rs, model.NewPage(0, 1, 0), hidden)
			if len(prepareDiagnostics(empty, hidden).blocks) == 0 {
				t.Fatal("empty diagnostic lost its identity")
			}
			AutoPageLayout(empty, hidden)
		})
	}
}

func TestDiagnosticOrdinalSurvivesSortAndPagination(t *testing.T) {
	rs := diagnosticFixture()
	rs.NodeOrder = append(rs.NodeOrder, "another")
	rs.NodeNames["privateNode"] = "Z"
	rs.NodeNames["another"] = "A"
	other := rs.Measurements[0]
	other.NodeID = "another"
	rs.Measurements = append(rs.Measurements, other)
	for _, size := range []int{1, 2} {
		for _, order := range []string{model.SortOriginal, model.SortName} {
			opts := Options{SortBy: order, PageSize: size}
			for _, v := range BuildViews(rs, opts) {
				blocks := prepareDiagnostics(v, opts).blocks
				for i, n := range v.Nodes {
					want := map[string]string{"privateNode": "#1", "another": "#2"}[n.NodeID]
					for _, b := range blocks[2*i : 2*i+2] {
						if !strings.Contains(b.title, want) {
							t.Fatalf("sort %s node %s: got %s, want %s", order, n.Name, b.title, want)
						}
					}
				}
			}
		}
	}
}

func TestDiagnosticHTTPFirstSampleTone(t *testing.T) {
	for _, sample := range []struct {
		state, label string
		group, tone  model.MeasurementStatus
	}{
		{"failed", "请求失败", model.StatusSuccess, model.StatusFailed},
		{"complete", "请求完成", model.StatusRestricted, model.StatusSuccess},
		{"restricted", "请求受限", model.StatusSuccess, model.StatusRestricted},
		{"redirect", "重定向", model.StatusFailed, model.StatusPartial},
		{"unobservable", "阶段不可见", model.StatusSuccess, model.StatusUnknown},
	} {
		rs := appObservations()["http"]
		m := &rs.Measurements[0]
		m.Status, m.Diagnostic.HTTPState = sample.group, sample.state
		b := prepareDiagnostics(diagnosticView(rs, Options{}), Options{}).blocks[0]
		if b.outcome != sample.label || b.tone != sample.tone || !strings.Contains(b.context, StatusLabelLang(sample.group, "zh")) {
			t.Fatalf("first HTTP %s got %+v", sample.state, b)
		}
	}
}

func TestDiagnosticPartialTaskLabel(t *testing.T) {
	if got := TaskStateLabelLang(model.TaskPartial, "zh"); got != "部分完成" {
		t.Errorf("partial task badge = %q", got)
	}
	if got := TaskStateLabelLang(model.TaskPartial, "en"); got != "Partial" {
		t.Errorf("English partial task badge = %q", got)
	}
	if got := StatusLabelLang(model.StatusPartial, "zh"); got != "部分失败" {
		t.Errorf("partial measurement = %q", got)
	}
}

func TestDiagnosticTracePartialAndFailures(t *testing.T) {
	rs := diagnosticFixture()
	o := rs.Measurements[0].Diagnostic
	b := &o.Segments[1]
	b.Hops = nil
	b.Destination = nil
	b.State = "probe_unavailable"
	b.Rounds = 0
	view := diagnosticView(rs, Options{})
	blocks := prepareDiagnostics(view, Options{}).blocks
	if len(blocks) != 2 || blocks[1].outcome != "出口探针不可用" || len(blocks[1].facts) > 0 || blocks[0].outcome != "终点已响应 · 第 6 跳" {
		t.Fatalf("probe outage changed entry %+v", blocks)
	}
	a := &o.Segments[0]
	a.State = "timeout"
	a.Rounds = 3
	a.Hops = []diagnostics.Hop{diagnosticHop(1, 3, 2), diagnosticHop(2, 2, 1)}
	a.Destination = &a.Hops[1]
	view = diagnosticView(rs, Options{})
	partial := prepareDiagnostics(view, Options{}).blocks[0]
	if !strings.Contains(partial.context, "3 / 10") || partial.facts[2].value != "50%" || !strings.Contains(partial.outcome, "超时") {
		t.Fatalf("partial rounds %+v", partial)
	}
	o.Mode = "trace_entry"
	a.State = "no_destination_reply"
	a.Rounds = 1
	a.Requested = 1
	a.Hops = []diagnostics.Hop{diagnosticHop(1, 1, 0)}
	a.Destination = nil
	trace := prepareDiagnostics(diagnosticView(rs, Options{}), Options{}).blocks
	if len(trace) != 1 || strings.Contains(fmt.Sprint(trace), "%") || trace[0].outcome != "本次未收到终点响应" || trace[0].facts[2].value != "—" {
		t.Fatalf("trace gave a loss or reachability verdict %+v", trace)
	}
	a.Hops[0].Responders = []string{"internal.host.example"}
	if strings.Contains(fmt.Sprint(prepareDiagnostics(diagnosticView(rs, Options{}), Options{})), "internal.host") {
		t.Fatal("untrusted hop label leaked")
	}
}

func longDiagnostic() model.ResultSet {
	rs := diagnosticFixture()
	for i := range rs.Measurements[0].Diagnostic.Segments {
		s := &rs.Measurements[0].Diagnostic.Segments[i]
		s.Hops = nil
		for n := 1; n <= 64; n++ {
			s.Hops = append(s.Hops, diagnosticHop(n, 10, 10))
			if n%4 == 0 {
				h := diagnosticHop(n, 10, 7)
				h.Responders = []string{fmt.Sprintf("H%d", 64+n)}
				s.Hops = append(s.Hops, h)
			}
		}
		s.Destination = &s.Hops[len(s.Hops)-2]
	}
	rs.Backends = append(rs.Backends, "privateOtherBackend")
	m := rs.Measurements[0]
	m.BackendID = rs.Backends[1]
	rs.Measurements = append(rs.Measurements, m)
	return rs
}

func TestDiagnosticLongPathPagination(t *testing.T) {
	rs := longDiagnostic()
	opts := Options{Lang: "en"}
	view := diagnosticView(rs, opts)
	size, scale := AutoPageLayout(view, opts)
	if size != 1 || scale != 1 {
		t.Fatalf("unexpected auto layout %d %d", size, scale)
	}
	sheet := prepareDiagnostics(view, opts)
	rows := 0
	for _, b := range sheet.blocks {
		rows += len(b.rows)
		if !strings.Contains(b.context, "Table ") || !strings.Contains(b.context, "UTC") || !strings.Contains(b.title, "Node #1") || !strings.Contains(b.title, "→") {
			t.Fatalf("missing continuation context %+v", b)
		}
	}
	if rows != 320 || len(sheet.blocks) != 16 || sheet.blocks[15].rows[7].hop.Number != 64 {
		t.Fatalf("lost path rows %d, blocks %d", rows, len(sheet.blocks))
	}
	page, err := RenderPage(rs, view.Page, opts)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(page.PNG))
	if err != nil || cfg.Width != diagnosticWidth || cfg.Height < rows*diagnosticRowH {
		t.Fatalf("invalid long render %+v %v", cfg, err)
	}
	t.Logf("two backends, two segments, 320 rows, %dx%d, %d compressed bytes", cfg.Width, cfg.Height, len(page.PNG))
}

func TestDiagnosticInterruptedPathAndPageNumber(t *testing.T) {
	rs := diagnosticFixture()
	copyNode := rs.Measurements[0]
	copyNode.NodeID = "other"
	rs.NodeOrder = append(rs.NodeOrder, copyNode.NodeID)
	rs.Measurements = append(rs.Measurements, copyNode)
	o := copyNode.Diagnostic
	a := &o.Segments[0]
	a.State, a.Destination, a.Rounds = "canceled", nil, 3
	a.Hops = []diagnostics.Hop{diagnosticHop(1, 3, 2), diagnosticHop(2, 2, 0)}
	a.Hops[0].Responders = []string{"H1234", "H1235", "H1236", "H1237", "H1238"}
	b := &o.Segments[1]
	b.State, b.Destination = "no_destination_reply", nil
	b.Hops = []diagnostics.Hop{diagnosticHop(1, 10, 0), diagnosticHop(2, 10, 0)}
	opts := Options{PageSize: 1}
	pages, err := RenderPages(rs, opts)
	if err != nil || len(pages) != 2 || pages[1].Total != 2 || pages[1].Index != 1 || pages[1].NodeCount != 1 || bytes.Equal(pages[0].PNG, pages[1].PNG) {
		t.Fatalf("node pagination, pages %d error %v", len(pages), err)
	}
	v := BuildView(rs, model.NewPage(1, 1, 2), opts)
	http := diagnosticView(appObservations()["http"], opts)
	v.Nodes[0].Metrics = append(v.Nodes[0].Metrics, http.Nodes[0].Metrics...)
	blocks := prepareDiagnostics(v, opts).blocks
	if len(blocks) != 3 || !strings.Contains(blocks[0].title, "节点 #2") || !strings.Contains(blocks[0].outcome, "取消") || blocks[0].facts[1].value != "—" {
		t.Fatal("missing cancellation, ordinal or invented replies")
	}
	rows := blocks[0].rows
	if len(rows) != 4 || missedPct(rows[0].hop) != "33.3%" || rows[2].aliases != "H1238" || rows[2].hop.Number != 1 || !rows[2].continuation {
		t.Fatal(rows)
	}
	if blocks[1].outcome != "本次未收到终点响应" || blocks[1].facts[3].value != "—" || blocks[2].outcome != "请求完成" {
		t.Fatal("confused unreachable endpoint with HTTP result")
	}
}

func TestDiagnosticMissingUploadIsolatedByBackend(t *testing.T) {
	o := &diagnostics.Observation{Mode: diagnostics.Loaded, Idle: &diagnostics.Distribution{Count: 3, Median: floatPtr(20)}}
	v := diagnosticView(diagnosticResult("latency.tcp", o), Options{})
	v.Nodes[0].Metrics = append(v.Nodes[0].Metrics,
		model.MetricView{ItemID: "bandwidth.upload", BackendID: "privateBackend", Status: StatusCanceled},
		model.MetricView{ItemID: "bandwidth.upload", BackendID: "second", Status: model.StatusTimeout},
		model.MetricView{ItemID: "privateItem", Label: "privateHost", Status: "privateStatus", Reason: "privateReason"},
	)
	blocks := prepareDiagnostics(v, Options{}).blocks
	if len(blocks) != 3 || blocks[0].facts[0].value != "20.0 ms" || blocks[0].facts[4].value != "—" || blocks[1].facts[0].value != "—" || !strings.Contains(blocks[0].context, "上传") {
		t.Fatalf("baseline missing or crossed backends %+v", blocks)
	}
	if strings.Contains(blocks[2].context+blocks[2].outcome, "private") {
		t.Fatal("leaked fallback text")
	}
}

func appObservations() map[string]model.ResultSet {
	idle := &diagnostics.Distribution{Count: 3, Median: floatPtr(25), P95: floatPtr(30), Variation: floatPtr(7.5)}
	return map[string]model.ResultSet{
		"stability": diagnosticResult("latency.tcp", &diagnostics.Observation{Mode: diagnostics.Stability, Idle: idle}),
		"loaded":    diagnosticResult("bandwidth.download", &diagnostics.Observation{Mode: diagnostics.Loaded, Idle: &diagnostics.Distribution{Count: 5, Median: floatPtr(30)}, Load: &diagnostics.Distribution{Count: 4, Timeouts: 1, Median: floatPtr(90)}, Delta: floatPtr(60)}),
		"http":      diagnosticResult("connectivity.http", &diagnostics.Observation{Mode: diagnostics.HTTP, Reused: true, HTTPState: "complete", HTTPStatus: 200, Phases: map[string]float64{"wait": 18.75, "ttfb": 22.35, "privateField": 200}}),
	}
}

func TestDiagnosticApplicationData(t *testing.T) {
	apps := appObservations()
	facts := func(name string) diagnosticBlock {
		return prepareDiagnostics(diagnosticView(apps[name], Options{}), Options{}).blocks[0]
	}
	if v := facts("stability").facts[5].value; v != "7.5 ms" {
		t.Fatalf("adjacent variation %s", v)
	}
	apps["stability"].Measurements[0].Diagnostic.Idle.Variation = nil
	if v := facts("stability").facts[5].value; v != "样本不足" {
		t.Fatal(v)
	}
	if b := facts("loaded"); b.facts[4].value != "+60.0 ms" || strings.Contains(fmt.Sprint(b), "上传") {
		t.Fatal(b)
	}
	apps["loaded"].Measurements[0].Diagnostic.Load.Count = 1
	if b := facts("loaded"); b.facts[4].value != "—" {
		t.Fatal("invented delta")
	}
	if b := facts("http"); b.facts[0].value != "—" || !strings.Contains(b.note, "复用") || b.facts[4].value != "22.4 ms" {
		t.Fatal(b)
	}
}

func TestDiagnosticRenderSamples(t *testing.T) {
	dir := os.Getenv("TIDEECHO_REPORT_SAMPLES")
	if dir == "" {
		t.Skip("set TIDEECHO_REPORT_SAMPLES")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	samples := appObservations()
	phases := appObservations()["http"]
	phases.Measurements[0].Diagnostic.Reused = false
	phases.Measurements[0].Diagnostic.Phases = map[string]float64{"dns": 8.6, "connection": 96.1, "tls": 53.1, "wait": 38.2, "ttfb": 135.9}
	samples["phases"] = phases
	firstFailed := appObservations()["http"]
	http := firstFailed.Measurements[0].Diagnostic
	http.HTTPState, http.HTTPStatus, http.Reused = "failed", 0, false
	http.Phases = map[string]float64{"connection": 42}
	samples["first-failed"] = firstFailed
	samples["hidden"] = diagnosticFixture()
	samples["route"] = diagnosticFixture()
	standard := diagnosticFixture()
	standard.Measurements[0].Diagnostic.Segments[0].Protocol = "tcp"
	standard.Measurements[0].Diagnostic.Segments[0].Port = 443
	standard.Measurements[0].Diagnostic.Segments[1].Family = 4
	samples["standard"] = standard
	trace := diagnosticFixture()
	o := trace.Measurements[0].Diagnostic
	o.Mode = "trace_entry"
	o.Segments = o.Segments[:1]
	a := &o.Segments[0]
	a.Rounds, a.Requested = 1, 1
	a.Hops = []diagnostics.Hop{diagnosticHop(1, 1, 1), diagnosticHop(2, 1, 0), diagnosticHop(3, 1, 1)}
	for i := range a.Hops {
		h := &a.Hops[i]
		h.Best, h.Last, h.Worst, h.StdDev = h.Avg, h.Avg, h.Avg, nil
	}
	a.Hops[0].Private = true
	a.Hops[2].Country, a.Hops[2].ASN = "JP", 2497
	a.Destination = &a.Hops[2]
	samples["trace"] = trace
	partial := diagnosticFixture()
	partial.State = model.TaskPartial
	b := &partial.Measurements[0].Diagnostic.Segments[1]
	b.State, b.Rounds, b.Destination = "timeout", 3, nil
	b.Hops = []diagnostics.Hop{diagnosticHop(1, 3, 2), diagnosticHop(2, 2, 0)}
	samples["partial"] = partial
	samples["long"] = longDiagnostic()
	outage := diagnosticFixture()
	s := &outage.Measurements[0].Diagnostic.Segments[1]
	s.State = "probe_unavailable"
	s.Hops = nil
	s.Destination = nil
	s.Rounds = 0
	outage.State = model.TaskPartial
	samples["outage"] = outage
	for name, rs := range samples {
		for _, lang := range []string{"zh", "en"} {
			theme := model.ReportThemeLight
			if lang == "en" {
				theme = model.ReportThemeDark
			}
			opts := Options{Lang: lang, Theme: theme}
			if name == "hidden" {
				opts.HideColumns = []string{routeItem}
			}
			page, err := RenderPage(rs, model.NewPage(0, 1, 1), opts)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "diag-"+lang+"-"+name+".png"), page.PNG, 0644); err != nil {
				t.Fatal(err)
			}
		}
	}
}
