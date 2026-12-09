package report

import (
	"strings"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/netinfo"
)

// runningResult is a two-backend task: b1 reported part of its work and is
// still running, b2 has not reported anything yet.
func runningResult(state model.TaskState, outcomes map[string]model.BackendOutcome) model.ResultSet {
	offered := []model.TestItem{
		{ID: "latency.tcp", Label: "TCP 延迟", Kind: model.MetricLatency, Unit: model.UnitMillisecond, Enabled: true},
		{ID: "topology.exit_ip", Label: "出口", Kind: model.MetricTopology, Unit: model.UnitIP, Enabled: true},
	}
	ok := func(node, backend, item string) model.Measurement {
		m := model.Measurement{NodeID: node, BackendID: backend, ItemID: item, Status: model.StatusSuccess, Unit: model.UnitMillisecond, HasValue: true, Value: 42}
		if item == "topology.exit_ip" {
			n := netinfo.Network{Family: "IPv4", Country: "JP", ASN: 2516}
			m.Unit, m.HasValue, m.HasText, m.Text, m.Network = model.UnitIP, false, true, n.String(), &n
		}
		return m
	}
	return model.ResultSet{
		TaskID: "t", State: state,
		NodeOrder: []string{"n1", "n2", "n3"},
		NodeNames: map[string]string{"n1": "A", "n2": "B", "n3": "C"},
		Backends:  []string{"b1", "b2"},
		Selection: model.ItemSelection{Selected: []string{"latency.tcp", "topology.exit_ip"}, Offered: offered},
		Measurements: []model.Measurement{
			ok("n1", "b1", "latency.tcp"),
			ok("n1", "b1", "topology.exit_ip"),
			{NodeID: "n2", BackendID: "b1", ItemID: "latency.tcp", Status: model.StatusFailed,
				Message: "3/3 TCP dials through the node timed out after 5s (handshake did not complete)"},
			ok("n3", "b1", "latency.tcp"),
		},
		BackendStates: outcomes,
		GeneratedAt:   time.Date(2026, 12, 5, 8, 0, 0, 0, time.UTC),
	}
}

func cellStatus(t *testing.T, v model.ReportView, node, backend, item string) model.MetricView {
	t.Helper()
	for _, n := range v.Nodes {
		if n.NodeID != node {
			continue
		}
		for _, m := range n.Metrics {
			if m.BackendID == backend && m.ItemID == item {
				return m
			}
		}
	}
	t.Fatalf("no cell %s/%s/%s", node, backend, item)
	return model.MetricView{}
}

func TestRunningReportMarksPendingCells(t *testing.T) {
	result := runningResult(model.TaskRunning, map[string]model.BackendOutcome{
		"b1": {State: model.BackendRunRunning},
		"b2": {State: model.BackendRunPending},
	})
	view := BuildView(result, model.NewPage(0, 10, 3), Options{})

	if m := cellStatus(t, view, "n2", "b1", "topology.exit_ip"); m.Status != StatusPending || !strings.Contains(m.Reason, "等待中") {
		t.Fatalf("unfinished cell of a running backend = %s (%q), want pending", m.Status, m.Reason)
	}
	if m := cellStatus(t, view, "n1", "b2", "latency.tcp"); m.Status != StatusPending {
		t.Fatalf("cell of a backend that has not started = %s, want pending", m.Status)
	}
	// Node states: n1 has only successes and pending cells; n2 has a real
	// failure; n3 has a success and pending cells.
	states := map[string]model.MeasurementStatus{}
	for _, n := range view.Nodes {
		states[n.NodeID] = n.State
	}
	if states["n1"] != StatusPending || states["n3"] != StatusPending {
		t.Fatalf("nodes with only successes and pending cells = %v, want pending", states)
	}
	if states["n2"] != model.StatusFailed {
		t.Fatalf("node with a real failure = %s, want failed", states["n2"])
	}
	// KPI: issues count only the real failure, pending nodes are not done.
	if view.Stats.Issues != 1 || view.Stats.Pending != 2 || view.Stats.Completed != 1 || view.Stats.Healthy != 0 {
		t.Fatalf("stats = %+v, want issues 1, pending 2, completed 1", view.Stats)
	}
	// The failure reason is localized; the raw message is the detail.
	failed := cellStatus(t, view, "n2", "b1", "latency.tcp")
	if !strings.Contains(failed.Reason, "握手超时") || !strings.Contains(failed.Detail, "handshake did not complete") {
		t.Fatalf("failure reason = %q detail = %q", failed.Reason, failed.Detail)
	}
	en := BuildView(result, model.NewPage(0, 10, 3), Options{Lang: "en"})
	if m := cellStatus(t, en, "n2", "b1", "latency.tcp"); !strings.Contains(m.Reason, "Handshake timed out") {
		t.Fatalf("english reason = %q", m.Reason)
	}
	if m := cellStatus(t, en, "n2", "b1", "topology.exit_ip"); StatusLabelLang(m.Status, "en") != "Pending" {
		t.Fatalf("english pending label = %q", StatusLabelLang(m.Status, "en"))
	}

	// The PNG matrix uses the same numbers: availability only counts cells
	// with a result and the summary strip shows "healthy 0/1" and "pending 2".
	face, err := loadedFont()
	if err != nil {
		t.Fatal(err)
	}
	opts := Options{}
	pm := sizeMatrix(face, view, opts).prepare(face, view, false, true, opts)
	// Columns: tcp@b1, tcp@b2, exit@b1, exit@b2.
	if pm.rated[0] != 3 || pm.success[0] != 2 || pm.rated[1] != 0 || pm.rated[2] != 1 {
		t.Fatalf("rated = %v success = %v, want tcp@b1 3 rated / 2 ok, tcp@b2 0 rated, exit@b1 1 rated", pm.rated, pm.success)
	}
	var kpis []string
	for _, row := range pm.summaryRows {
		for _, k := range row {
			kpis = append(kpis, k.label+"="+k.val)
		}
	}
	joined := strings.Join(kpis, ",")
	if !strings.Contains(joined, "正常=0/1") || !strings.Contains(joined, "异常=1") || !strings.Contains(joined, "等待=2") {
		t.Fatalf("summary KPIs = %s", joined)
	}
	// The summary leads with "completed x / total" so "正常 0/1" is not
	// read as a one-node page.
	if !strings.HasPrefix(joined, "已完成=1/3,") {
		t.Fatalf("summary KPIs lack completed/total first: %s", joined)
	}
	enPM := sizeMatrix(face, en, Options{Lang: "en"}).prepare(face, en, false, true, Options{Lang: "en"})
	if k := enPM.summaryRows[0][0]; k.label+"="+k.val != "Completed=1/3" {
		t.Fatalf("english completed KPI = %s=%s", k.label, k.val)
	}
	// Topology diagnostics list only the real failure, never pending cells.
	_, _, diags := topologyRowsLang(view, "zh", true)
	for _, d := range diags {
		if strings.Contains(d.reason, "等待") {
			t.Fatalf("pending cell listed as a probe issue: %+v", d)
		}
	}
	if _, err := RenderPage(result, model.NewPage(0, 10, 3), Options{}); err != nil {
		t.Fatalf("render running report: %v", err)
	}
}

func TestCanceledAndSkippedCells(t *testing.T) {
	canceled := runningResult(model.TaskCanceled, map[string]model.BackendOutcome{
		"b1": {State: model.BackendRunCanceled},
		"b2": {State: model.BackendRunCanceled},
	})
	view := BuildView(canceled, model.NewPage(0, 10, 3), Options{})
	if m := cellStatus(t, view, "n2", "b1", "topology.exit_ip"); m.Status != StatusCanceled || StatusLabel(m.Status) != "已取消" {
		t.Fatalf("unfinished cell of a canceled task = %s", m.Status)
	}
	if view.Stats.Issues != 1 || view.Stats.Canceled != 2 {
		t.Fatalf("canceled stats = %+v", view.Stats)
	}

	skipped := runningResult(model.TaskPartial, map[string]model.BackendOutcome{
		"b1": {State: model.BackendRunCompleted},
		"b2": {State: model.BackendRunFailed, Code: "invalid_targets", Reason: "后端跳过：检测目标配置无效", ReasonEN: "Backend skipped: invalid detection targets", Detail: "invalid backend targets"},
	})
	view = BuildView(skipped, model.NewPage(0, 10, 3), Options{})
	m := cellStatus(t, view, "n1", "b2", "latency.tcp")
	if m.Status != StatusMissing || m.Reason != "后端跳过：检测目标配置无效" || m.Detail != "invalid backend targets" {
		t.Fatalf("skipped backend cell = %s %q %q", m.Status, m.Reason, m.Detail)
	}
	if m := cellStatus(t, view, "n2", "b1", "topology.exit_ip"); m.Status != StatusMissing || m.Reason != localeFor("zh").missingReason {
		t.Fatalf("cell missing from a completed backend = %s %q", m.Status, m.Reason)
	}
	en := BuildView(skipped, model.NewPage(0, 10, 3), Options{Lang: "en"})
	if m := cellStatus(t, en, "n1", "b2", "latency.tcp"); m.Reason != "Backend skipped: invalid detection targets" {
		t.Fatalf("english skipped reason = %q", m.Reason)
	}

	// Results without backend states (older tasks) keep the previous meaning.
	legacy := runningResult(model.TaskPartial, nil)
	view = BuildView(legacy, model.NewPage(0, 10, 3), Options{})
	if m := cellStatus(t, view, "n1", "b2", "latency.tcp"); m.Status != StatusMissing {
		t.Fatalf("legacy missing cell = %s", m.Status)
	}
}

func TestReportTimestampsCarryZone(t *testing.T) {
	result := runningResult(model.TaskCompleted, nil)
	shanghai := time.FixedZone("CST", 8*3600)
	result.GeneratedAt = time.Date(2026, 12, 5, 16, 30, 0, 0, shanghai)
	zh := lineText(AllLines(result, Options{}))
	en := lineText(AllLines(result, Options{Lang: "en"}))
	if !strings.Contains(zh, "生成时间：2026-12-05 16:30 CST") {
		t.Fatalf("chinese timestamp lacks the zone:\n%s", zh)
	}
	if !strings.Contains(en, "Generated: 2026-12-05 16:30 CST") {
		t.Fatalf("english timestamp lacks the zone:\n%s", en)
	}
}

func TestEntranceNoteExplainsMissingRegion(t *testing.T) {
	result := runningResult(model.TaskCompleted, nil)
	result.NodeEntrances = map[string][]netinfo.Network{"n1": {{Family: "IPv4", CIDR: "203.0.113.0/24"}}}
	result.NodeEntranceNotes = map[string]string{"n1": "未配置地区库", "n2": "入口为域名，未选择入口解析"}
	view := BuildView(result, model.NewPage(0, 10, 3), Options{})
	if got := view.Nodes[0].Entrance; !strings.Contains(got, "未配置地区库") {
		t.Fatalf("entrance without region = %q", got)
	}
	if got := view.Nodes[1].Entrance; got != "入口为域名，未选择入口解析" {
		t.Fatalf("domain entrance = %q", got)
	}
	en := BuildView(result, model.NewPage(0, 10, 3), Options{Lang: "en"})
	if got := en.Nodes[0].Entrance; !strings.Contains(got, "No geo database configured") {
		t.Fatalf("english entrance note = %q", got)
	}
}

func TestFinishedReportSummaryHasNoCompletedKPI(t *testing.T) {
	result := runningResult(model.TaskCompleted, map[string]model.BackendOutcome{
		"b1": {State: model.BackendRunCompleted},
		"b2": {State: model.BackendRunCompleted},
	})
	view := BuildView(result, model.NewPage(0, 10, 3), Options{})
	face, err := loadedFont()
	if err != nil {
		t.Fatal(err)
	}
	pm := sizeMatrix(face, view, Options{}).prepare(face, view, false, true, Options{})
	for _, row := range pm.summaryRows {
		for _, k := range row {
			if k.label == localeFor("zh").kpiCompleted {
				t.Fatalf("finished report shows %s=%s", k.label, k.val)
			}
		}
	}
}

// TestMissingCellOfFinishedTaskIsNeverPending: once the task is no longer
// pending or running, a backend that still reads as active (a synthesized
// run without a persisted row) ended without the result.
func TestMissingCellOfFinishedTaskIsNeverPending(t *testing.T) {
	for _, state := range []model.TaskState{model.TaskCompleted, model.TaskPartial, model.TaskFailed, ""} {
		result := runningResult(state, map[string]model.BackendOutcome{
			"b1": {State: model.BackendRunCompleted},
			"b2": {State: model.BackendRunPending},
		})
		view := BuildView(result, model.NewPage(0, 10, 3), Options{})
		m := cellStatus(t, view, "n1", "b2", "latency.tcp")
		if m.Status != StatusMissing || m.Reason != localeFor("zh").backendEndedReason {
			t.Fatalf("task %q: cell of a still-active backend = %s %q, want missing", state, m.Status, m.Reason)
		}
		if view.Stats.Pending != 0 {
			t.Fatalf("task %q: pending nodes = %d", state, view.Stats.Pending)
		}
	}
	// A running task keeps waiting cells.
	running := runningResult(model.TaskRunning, map[string]model.BackendOutcome{
		"b1": {State: model.BackendRunCompleted},
		"b2": {State: model.BackendRunPending},
	})
	if m := cellStatus(t, BuildView(running, model.NewPage(0, 10, 3), Options{}), "n1", "b2", "latency.tcp"); m.Status != StatusPending {
		t.Fatalf("running task cell = %s, want pending", m.Status)
	}
}

func TestPendingServiceCellsUseNeutralBadge(t *testing.T) {
	for _, theme := range model.ReportThemes() {
		pal := paletteFor(theme)
		for _, status := range []model.MeasurementStatus{StatusPending, StatusCanceled} {
			m := model.MetricView{ItemID: "service.netflix", Status: status, Reason: "等待中：后端仍在执行"}
			if got := pal.serviceBadge(m); got != pal.badgeNeutral {
				t.Fatalf("%s %s service badge = %+v, want neutral %+v", theme, status, got, pal.badgeNeutral)
			}
			// A rate-limit-looking hint must not win over the waiting state.
			m.Reason = "rate limited"
			if bg, _, _ := pal.metricBadge(m); bg != pal.badgeNeutral.bg {
				t.Fatalf("%s %s metric badge is not neutral", theme, status)
			}
		}
	}
}

// TestNodeSheetBackendBadgeIgnoresWaitingCells covers the single-node,
// multi-backend sheet: pending and canceled cells stay out of the backend
// badge's denominator and never make it red.
func TestNodeSheetBackendBadgeIgnoresWaitingCells(t *testing.T) {
	pal := paletteFor("light")
	zh, en := localeFor("zh"), localeFor("en")
	if text, bc, ok := backendBarBadge(pal, zh, 0, 0, 2, 0); !ok || bc != pal.badgeNeutral || text != "等待 2" {
		t.Fatalf("pending-only backend badge = %q %+v", text, bc)
	}
	if text, bc, ok := backendBarBadge(pal, en, 0, 0, 0, 2); !ok || bc != pal.badgeNeutral || text != "Canceled 2" {
		t.Fatalf("canceled-only backend badge = %q %+v", text, bc)
	}
	if text, bc, _ := backendBarBadge(pal, zh, 1, 1, 1, 0); bc != pal.badgeSuccess || text != "1/1 · 等待 1" {
		t.Fatalf("partly reported backend badge = %q %+v", text, bc)
	}
	if text, bc, _ := backendBarBadge(pal, zh, 0, 1, 1, 0); bc != pal.badgeFailure || text != "0/1 · 等待 1" {
		t.Fatalf("real failure badge = %q %+v", text, bc)
	}
	if _, _, ok := backendBarBadge(pal, zh, 0, 0, 0, 0); ok {
		t.Fatal("empty backend got a badge")
	}

	// The single-node, two-backend sheet renders while b2 is pending.
	result := runningResult(model.TaskRunning, map[string]model.BackendOutcome{
		"b1": {State: model.BackendRunRunning},
		"b2": {State: model.BackendRunPending},
	})
	result.NodeOrder = []string{"n1"}
	if _, err := RenderPage(result, model.NewPage(0, 10, 1), Options{}); err != nil {
		t.Fatalf("render single-node running sheet: %v", err)
	}
}

func TestNodeHealthStatsIgnoreServiceRestrictedAndNonCoreUnknown(t *testing.T) {
	result := model.ResultSet{
		TaskID:      "t-health",
		State:       model.TaskCompleted,
		GeneratedAt: time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC),
		NodeOrder:   []string{"healthy-geo", "dead-core", "partial-core", "unknown-only"},
		NodeNames: map[string]string{
			"healthy-geo":  "HK-01",
			"dead-core":    "Dead-02",
			"partial-core": "Partial-03",
			"unknown-only": "Unknown-04",
		},
		Backends: []string{"b1"},
		Selection: model.ItemSelection{
			Selected: []string{
				"latency.tcp", "bandwidth.download", "topology.exit_ip",
				"network.ip_risk", "network.udp", "network.ssh22",
				"service.chatgpt", "service.claude",
			},
			Offered: []model.TestItem{
				{ID: "latency.tcp", Label: "TCP 延迟", Kind: model.MetricLatency, Unit: model.UnitMillisecond, Enabled: true},
				{ID: "bandwidth.download", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Enabled: true},
				{ID: "topology.exit_ip", Label: "出口", Kind: model.MetricTopology, Unit: model.UnitIP, Enabled: true},
				{ID: "network.ip_risk", Label: "IP 风险", Kind: model.MetricTopology, Unit: model.UnitPercent, Enabled: true},
				{ID: "network.udp", Label: "UDP 类型", Kind: model.MetricTopology, Unit: model.UnitText, Enabled: true},
				{ID: "network.ssh22", Label: "SSH 22", Kind: model.MetricTopology, Unit: model.UnitBoolean, Enabled: true},
				{ID: "service.chatgpt", Label: "ChatGPT", Kind: model.MetricService, Unit: model.UnitText, Enabled: true},
				{ID: "service.claude", Label: "Claude", Kind: model.MetricService, Unit: model.UnitText, Enabled: true},
			},
		},
		Measurements: []model.Measurement{
			// healthy-geo: all core items OK; ChatGPT geo-restricted; Claude CAPTCHA unknown; IP risk unknown; UDP unsupported; SSH skipped -> Healthy!
			{NodeID: "healthy-geo", BackendID: "b1", ItemID: "latency.tcp", Status: model.StatusSuccess, HasValue: true, Value: 32},
			{NodeID: "healthy-geo", BackendID: "b1", ItemID: "bandwidth.download", Status: model.StatusSuccess, HasValue: true, Value: 280},
			{NodeID: "healthy-geo", BackendID: "b1", ItemID: "topology.exit_ip", Status: model.StatusSuccess, HasText: true, Text: "ExitIP: 1.2.3.4 Location: HK"},
			{NodeID: "healthy-geo", BackendID: "b1", ItemID: "network.ip_risk", Status: model.StatusUnknown, Message: "no quality fields"},
			{NodeID: "healthy-geo", BackendID: "b1", ItemID: "network.udp", Status: model.StatusUnsupported, Message: "udp unsupported"},
			{NodeID: "healthy-geo", BackendID: "b1", ItemID: "network.ssh22", Status: model.StatusSkipped, Message: "skipped"},
			{NodeID: "healthy-geo", BackendID: "b1", ItemID: "service.chatgpt", Status: model.StatusRestricted, Message: "地区受限"},
			{NodeID: "healthy-geo", BackendID: "b1", ItemID: "service.claude", Status: model.StatusUnknown, Message: "需要人机验证"},

			// dead-core: core connectivity failed -> Issues!
			{NodeID: "dead-core", BackendID: "b1", ItemID: "latency.tcp", Status: model.StatusTimeout},
			{NodeID: "dead-core", BackendID: "b1", ItemID: "bandwidth.download", Status: model.StatusFailed},
			{NodeID: "dead-core", BackendID: "b1", ItemID: "topology.exit_ip", Status: model.StatusFailed},
			{NodeID: "dead-core", BackendID: "b1", ItemID: "network.ip_risk", Status: model.StatusFailed},
			{NodeID: "dead-core", BackendID: "b1", ItemID: "network.udp", Status: model.StatusUnsupported},
			{NodeID: "dead-core", BackendID: "b1", ItemID: "network.ssh22", Status: model.StatusSkipped},
			{NodeID: "dead-core", BackendID: "b1", ItemID: "service.chatgpt", Status: model.StatusFailed},
			{NodeID: "dead-core", BackendID: "b1", ItemID: "service.claude", Status: model.StatusFailed},

			// partial-core: TCP ok, but download failed -> Partial -> Issues!
			{NodeID: "partial-core", BackendID: "b1", ItemID: "latency.tcp", Status: model.StatusSuccess, HasValue: true, Value: 45},
			{NodeID: "partial-core", BackendID: "b1", ItemID: "bandwidth.download", Status: model.StatusFailed},
			{NodeID: "partial-core", BackendID: "b1", ItemID: "topology.exit_ip", Status: model.StatusSuccess, HasText: true, Text: "ExitIP: 5.6.7.8 Location: JP"},
			{NodeID: "partial-core", BackendID: "b1", ItemID: "network.ip_risk", Status: model.StatusUnknown},
			{NodeID: "partial-core", BackendID: "b1", ItemID: "network.udp", Status: model.StatusUnsupported},
			{NodeID: "partial-core", BackendID: "b1", ItemID: "network.ssh22", Status: model.StatusSkipped},
			{NodeID: "partial-core", BackendID: "b1", ItemID: "service.chatgpt", Status: model.StatusSuccess},
			{NodeID: "partial-core", BackendID: "b1", ItemID: "service.claude", Status: model.StatusSuccess},

			// unknown-only: core exit unknown + everything else unknown -> NOT healthy.
			{NodeID: "unknown-only", BackendID: "b1", ItemID: "latency.tcp", Status: model.StatusUnknown},
			{NodeID: "unknown-only", BackendID: "b1", ItemID: "bandwidth.download", Status: model.StatusUnknown},
			{NodeID: "unknown-only", BackendID: "b1", ItemID: "topology.exit_ip", Status: model.StatusUnknown},
			{NodeID: "unknown-only", BackendID: "b1", ItemID: "network.ip_risk", Status: model.StatusUnknown},
			{NodeID: "unknown-only", BackendID: "b1", ItemID: "network.udp", Status: model.StatusUnsupported},
			{NodeID: "unknown-only", BackendID: "b1", ItemID: "network.ssh22", Status: model.StatusSkipped},
			{NodeID: "unknown-only", BackendID: "b1", ItemID: "service.chatgpt", Status: model.StatusUnknown},
			{NodeID: "unknown-only", BackendID: "b1", ItemID: "service.claude", Status: model.StatusUnknown},
		},
	}

	view := BuildView(result, model.NewPage(0, 10, 4), Options{})
	states := map[string]model.MeasurementStatus{}
	for _, n := range view.Nodes {
		states[n.NodeID] = n.State
	}
	if states["healthy-geo"] != model.StatusSuccess {
		t.Fatalf("healthy-geo state = %s, want success", states["healthy-geo"])
	}
	if states["dead-core"] != model.StatusFailed {
		t.Fatalf("dead-core state = %s, want failed", states["dead-core"])
	}
	if states["partial-core"] != model.StatusPartial {
		t.Fatalf("partial-core state = %s, want partial", states["partial-core"])
	}
	if states["unknown-only"] != model.StatusUnknown {
		t.Fatalf("unknown-only state = %s, want unknown", states["unknown-only"])
	}
	if view.Stats.Healthy != 1 || view.Stats.Issues != 2 || view.Stats.Completed != 4 {
		t.Fatalf("stats = %+v, want Healthy=1 Issues=2 Completed=4", view.Stats)
	}
}
