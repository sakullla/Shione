package control

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/netinfo"
	"github.com/tideecho/tideecho/internal/report"
	"github.com/tideecho/tideecho/internal/worker"
)

// twoBackendTask submits a task on b1 and b2 (3 nodes × TCP + download) and
// returns it with its node IDs.
func twoBackendTask(t *testing.T, env *testEnv) (model.TaskStatus, []string) {
	t.Helper()
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	env.registerBackend("b2", model.BackendOnline)
	setMaxBackends(t, env.ctrl, 2)
	status, err := env.ctrl.Submit(context.Background(), "alice", SubmitRequest{
		Input: yamlInput(), Filter: model.Filter{Exclude: []string{"Excluded"}},
		Items: []string{engine.ItemTCPPing, engine.ItemDownload}, Backends: []string{"b1", "b2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	rec, err := env.ctrl.store.loadTask(status.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	var nodes []string
	for _, n := range rec.Nodes {
		nodes = append(nodes, n.InstanceID)
	}
	if len(nodes) != 3 {
		t.Fatalf("nodes = %v", nodes)
	}
	return status, nodes
}

func measure(taskID, backend, node, item string, status model.MeasurementStatus, attempt int) model.Measurement {
	m := model.Measurement{TaskID: taskID, BackendID: backend, NodeID: node, ItemID: item, Status: status, Attempt: attempt}
	if status == model.StatusSuccess {
		m.HasValue, m.Value = true, 12
	} else {
		m.Message = "3/3 TCP dials through the node timed out after 5s (handshake did not complete)"
	}
	return m
}

func TestStatusReportsProgressPerBackend(t *testing.T) {
	env := newTestEnv(t, false)
	status, nodes := twoBackendTask(t, env)
	ctx := context.Background()
	id := status.TaskID

	// b1 reported 3 of its 6 checks (node 1 complete); b2 nothing yet.
	if applied, err := env.ctrl.ApplyReceipt(ctx, Receipt{TaskID: id, BackendID: "b1", Attempt: 1, Measurements: []model.Measurement{
		measure(id, "b1", nodes[0], engine.ItemTCPPing, model.StatusSuccess, 1),
		measure(id, "b1", nodes[0], engine.ItemDownload, model.StatusFailed, 1),
		measure(id, "b1", nodes[1], engine.ItemTCPPing, model.StatusSuccess, 1),
	}}); err != nil || !applied {
		t.Fatalf("receipt applied=%v err=%v", applied, err)
	}
	got, err := env.ctrl.Status(ctx, "alice", id)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != model.TaskRunning {
		t.Fatalf("state = %s", got.State)
	}
	wantB1 := model.BackendProgress{Total: 6, Done: 2, Failed: 1, NodesDone: 1, NodesTotal: 3}
	wantB2 := model.BackendProgress{Total: 6, NodesTotal: 3}
	if got.BackendProgress["b1"] != wantB1 || got.BackendProgress["b2"] != wantB2 {
		t.Fatalf("backend progress = %+v, want b1 %+v b2 %+v", got.BackendProgress, wantB1, wantB2)
	}
	// The overall progress keeps its fields and units: checks across all
	// backends; a node is done only when every backend reported it.
	p := got.Progress
	if p.Total != 12 || p.Done != 2 || p.Failed != 1 || p.Skipped != 0 || p.NodesDone != 0 || p.NodesTotal != 3 || p.Backends != nil {
		t.Fatalf("overall progress = %+v", p)
	}
	for _, bp := range got.BackendProgress {
		if bp.Done+bp.Failed+bp.Skipped > bp.Total || bp.NodesDone > bp.NodesTotal {
			t.Fatalf("backend progress exceeds its total: %+v", bp)
		}
	}
	// The JSON exposes backend_progress at the top level only.
	raw, _ := json.Marshal(got)
	if !bytes.Contains(raw, []byte(`"backend_progress":{"b1":{"total":6,"done":2,"failed":1,"skipped":0,"nodes_done":1,"nodes_total":3}`)) ||
		bytes.Contains(raw, []byte(`"progress":{"started_at"`)) && bytes.Contains(raw, []byte(`"backends":{`)) {
		t.Fatalf("status JSON = %s", raw)
	}
	view, err := env.ctrl.StatusView(ctx, "alice", id)
	if err != nil || view.BackendProgress["b1"] != wantB1 {
		t.Fatalf("status view progress = %+v err=%v", view.BackendProgress, err)
	}
	list, err := env.ctrl.Tasks(ctx, "alice")
	if err != nil || len(list) != 1 || list[0].BackendProgress["b2"] != wantB2 || list[0].Progress.Backends != nil {
		t.Fatalf("task list progress = %+v err=%v", list, err)
	}

	// The running report: unfinished cells are pending, only the real
	// failure is an issue.
	result, err := env.ctrl.Result(ctx, "alice", id)
	if err != nil {
		t.Fatal(err)
	}
	if result.BackendStates["b1"].State != model.BackendRunPending || result.BackendStates["b2"].State != model.BackendRunPending {
		t.Fatalf("backend states = %+v", result.BackendStates)
	}
	rv := report.BuildView(result.ResultSet, model.NewPage(0, 10, 3), report.Options{})
	if rv.Stats.Issues != 1 || rv.Stats.Pending != 2 || rv.Stats.Healthy != 0 {
		t.Fatalf("running report stats = %+v", rv.Stats)
	}
	for _, n := range rv.Nodes {
		for _, m := range n.Metrics {
			if m.BackendID == "b2" && m.Status != report.StatusPending {
				t.Fatalf("b2 cell %s/%s = %s, want pending", n.NodeID, m.ItemID, m.Status)
			}
		}
	}
	summary, err := env.ctrl.Summary(ctx, "alice", id)
	if err != nil || summary.Failed != 1 || summary.Successful != 0 {
		t.Fatalf("running summary = %+v err=%v", summary, err)
	}

	// b2 is skipped (invalid targets): its cells give the skip reason.
	if applied, err := env.ctrl.ApplyReceipt(ctx, Receipt{TaskID: id, BackendID: "b2", Attempt: 1, Final: true,
		Failure: &model.Failure{Code: "invalid_targets", Owner: model.OwnerBackend, Message: "invalid backend targets"}}); err != nil || !applied {
		t.Fatalf("b2 failure applied=%v err=%v", applied, err)
	}
	got, _ = env.ctrl.Status(ctx, "alice", id)
	if bp := got.BackendProgress["b2"]; bp.Failed != 6 || bp.Done != 0 {
		t.Fatalf("skipped backend progress = %+v", bp)
	}
	result, _ = env.ctrl.Result(ctx, "alice", id)
	rv = report.BuildView(result.ResultSet, model.NewPage(0, 10, 3), report.Options{})
	for _, n := range rv.Nodes {
		for _, m := range n.Metrics {
			if m.BackendID == "b2" && (m.Status != report.StatusMissing || m.Reason != "后端跳过：检测目标配置无效") {
				t.Fatalf("skipped cell = %s %q", m.Status, m.Reason)
			}
		}
	}
	// The raw message and the localized reason travel in data.json too.
	for _, m := range result.Measurements {
		if m.Status == model.StatusFailed && (m.Reason == "" || m.ReasonEN == "" || !strings.Contains(m.Message, "handshake")) {
			t.Fatalf("public measurement reason = %q / %q, message %q", m.Reason, m.ReasonEN, m.Message)
		}
	}
}

func TestCanceledTaskReportsCanceledCells(t *testing.T) {
	env := newTestEnv(t, false)
	status, nodes := twoBackendTask(t, env)
	ctx := context.Background()
	id := status.TaskID
	if _, err := env.ctrl.ApplyReceipt(ctx, Receipt{TaskID: id, BackendID: "b1", Attempt: 1, Measurements: []model.Measurement{
		measure(id, "b1", nodes[0], engine.ItemTCPPing, model.StatusSuccess, 1),
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.Cancel(ctx, "alice", id); err != nil {
		t.Fatal(err)
	}
	result, err := env.ctrl.Result(ctx, "alice", id)
	if err != nil {
		t.Fatal(err)
	}
	rv := report.BuildView(result.ResultSet, model.NewPage(0, 10, 3), report.Options{})
	canceled := 0
	for _, n := range rv.Nodes {
		for _, m := range n.Metrics {
			if m.Status == report.StatusCanceled {
				canceled++
			}
		}
	}
	if canceled != 11 || rv.Stats.Issues != 0 {
		t.Fatalf("canceled cells = %d stats = %+v (state %s)", canceled, rv.Stats, result.State)
	}
}

// ---- geo databases ----

type geoRange struct {
	prefix string
	value  any
}

// writeTestMMDB writes a minimal IPv4 MaxMind DB (24-bit records).
func writeTestMMDB(t *testing.T, path, dbType string, ranges []geoRange) string {
	t.Helper()
	type node struct {
		kids [2]any
		id   int
	}
	type leaf int
	var data bytes.Buffer
	root := &node{}
	for _, r := range ranges {
		p := netip.MustParsePrefix(r.prefix)
		offset := data.Len()
		data.Write(mmdbValue(t, r.value))
		ip := p.Addr().As4()
		cur := root
		for i := 0; i < p.Bits(); i++ {
			bit := (ip[i/8] >> (7 - uint(i%8))) & 1
			if i == p.Bits()-1 {
				cur.kids[bit] = leaf(offset)
				break
			}
			next, ok := cur.kids[bit].(*node)
			if !ok {
				next = &node{}
				cur.kids[bit] = next
			}
			cur = next
		}
	}
	var nodes []*node
	queue := []*node{root}
	for len(queue) > 0 {
		n := queue[0]
		queue = queue[1:]
		n.id = len(nodes)
		nodes = append(nodes, n)
		for _, k := range n.kids {
			if child, ok := k.(*node); ok {
				queue = append(queue, child)
			}
		}
	}
	count := len(nodes)
	var out bytes.Buffer
	for _, n := range nodes {
		for _, k := range n.kids {
			v := count
			switch k := k.(type) {
			case *node:
				v = k.id
			case leaf:
				v = count + 16 + int(k)
			}
			out.Write([]byte{byte(v >> 16), byte(v >> 8), byte(v)})
		}
	}
	out.Write(make([]byte, 16))
	out.Write(data.Bytes())
	out.WriteString("\xAB\xCD\xEFMaxMind.com")
	out.Write(mmdbValue(t, map[string]any{
		"node_count": uint32(count), "record_size": uint16(24), "ip_version": uint16(4),
		"database_type": dbType, "languages": []any{"en"},
		"binary_format_major_version": uint16(2), "binary_format_minor_version": uint16(0),
		"build_epoch": uint64(time.Now().Unix()), "description": map[string]any{"en": "test"},
	}))
	if err := os.WriteFile(path, out.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func mmdbValue(t *testing.T, v any) []byte {
	t.Helper()
	ctrl := func(typ, size int) []byte {
		var ext []byte
		if typ > 7 {
			ext = []byte{byte(typ - 7)}
			typ = 0
		}
		var head []byte
		switch {
		case size < 29:
			head = []byte{byte(typ<<5 | size)}
		case size < 285:
			head = []byte{byte(typ<<5 | 29), byte(size - 29)}
		default:
			s := size - 285
			head = []byte{byte(typ<<5 | 30), byte(s >> 8), byte(s)}
		}
		return append(head, ext...)
	}
	uintBytes := func(x uint64) []byte {
		var buf [8]byte
		binary.BigEndian.PutUint64(buf[:], x)
		b := buf[:]
		for len(b) > 0 && b[0] == 0 {
			b = b[1:]
		}
		return b
	}
	switch v := v.(type) {
	case string:
		return append(ctrl(2, len(v)), v...)
	case uint16:
		b := uintBytes(uint64(v))
		return append(ctrl(5, len(b)), b...)
	case uint32:
		b := uintBytes(uint64(v))
		return append(ctrl(6, len(b)), b...)
	case uint64:
		b := uintBytes(v)
		return append(ctrl(9, len(b)), b...)
	case []any:
		out := ctrl(11, len(v))
		for _, item := range v {
			out = append(out, mmdbValue(t, item)...)
		}
		return out
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := ctrl(7, len(keys))
		for _, k := range keys {
			out = append(out, mmdbValue(t, k)...)
			out = append(out, mmdbValue(t, v[k])...)
		}
		return out
	}
	t.Fatalf("unsupported value %T", v)
	return nil
}

const geoYAML = `proxies:
  - name: "IP Node"
    type: socks5
    server: 1.1.1.1
    port: 1080
  - name: "Domain Node"
    type: socks5
    server: node.example.com
    port: 1081
`

// geoTask runs one task on a backend with an exit echo target and returns its
// public result. The exit echo reports the address and ASN/organization.
func geoTask(t *testing.T, geo *netinfo.Manager, items []string) TaskResult {
	t.Helper()
	env := &testEnv{t: t, path: filepath.Join(t.TempDir(), "control.db"), executors: map[string]worker.Executor{}}
	ctrl, err := New(Config{Path: env.path, Admins: []string{"root"}, Geo: geo,
		ExecutorFor: func(b Backend) (worker.Executor, error) { return env.executors[b.ID], nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ctrl.Close() })
	env.ctrl = ctrl
	env.setupUsers("alice")
	if _, err := ctrl.RegisterBackend(context.Background(), "root", BackendInput{
		ID: "g1", Name: "g1", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{
			{Purpose: "latency", URL: "http://127.0.0.1:9"},
			{Purpose: "exit_echo", URL: "http://127.0.0.1:9/ip"},
			{Purpose: "dns", URL: engine.DefaultDNSEchoURL},
		},
	}); err != nil {
		t.Fatal(err)
	}
	env.executors["g1"] = &fakeExecutor{runFn: func(req worker.ExecRequest) (worker.ExecResult, error) {
		res := worker.ExecResult{TaskID: req.TaskID, BackendID: req.BackendID, Attempt: req.Attempt}
		for _, n := range req.Nodes {
			for _, item := range req.Selection.Selected {
				m := model.Measurement{TaskID: req.TaskID, BackendID: req.BackendID, NodeID: n.InstanceID, ItemID: item, Attempt: req.Attempt, Status: model.StatusSuccess}
				switch item {
				case engine.ItemExitIP:
					m.Unit, m.HasText = model.UnitIP, true
					m.Text = "ExitIP: 1.1.1.1 Location: 未知"
					m.Message = engine.EchoNetwork{ASN: "AS13335", Organization: "Cloudflare; Inc.", ISP: "Cloudflare"}.String()
				case engine.ItemNodeEntry:
					m.Status, m.Message = model.StatusFailed, "lookup node.example.com: no such host"
				case engine.ItemDNSRegion:
					// The echo named the resolver but not its region.
					m.Status, m.Message = model.StatusUnknown, "DNS 回显未给出解析器地区; DNSRegion; resolver=1.1.1.1"
				default:
					m.HasValue, m.Value = true, 10
				}
				res.Measurements = append(res.Measurements, m)
			}
		}
		return res, nil
	}}
	ctx := context.Background()
	status, err := ctrl.Submit(ctx, "alice", SubmitRequest{Input: InputRequest{Kind: model.InputNativeYAML, Value: geoYAML}, Items: items, Backends: []string{"g1"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := ctrl.DispatchTask(ctx, status.TaskID); err != nil {
		t.Fatal(err)
	}
	result, err := ctrl.Result(ctx, "alice", status.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func nodeByName(t *testing.T, r TaskResult, name string) string {
	t.Helper()
	for id, n := range r.NodeNames {
		if n == name {
			return id
		}
	}
	t.Fatalf("no node %q in %v", name, r.NodeNames)
	return ""
}

func exitOf(t *testing.T, r TaskResult) model.Measurement {
	t.Helper()
	return itemOf(t, r, engine.ItemExitIP)
}

func itemOf(t *testing.T, r TaskResult, item string) model.Measurement {
	t.Helper()
	for _, m := range r.Measurements {
		if m.ItemID == item {
			return m
		}
	}
	t.Fatalf("no %s measurement", item)
	return model.Measurement{}
}

func TestGeoAttributionWithoutDatabases(t *testing.T) {
	r := geoTask(t, netinfo.NewManager(netinfo.GeoConfig{Logf: t.Logf}), []string{engine.ItemTCPPing, engine.ItemExitIP, engine.ItemDNSRegion})
	ipNode, domainNode := nodeByName(t, r, "IP Node"), nodeByName(t, r, "Domain Node")
	// Neither database is configured: the entry says both, in zh and en.
	if got := r.NodeEntranceNotes[ipNode]; got != "未配置地区库；未配置 ASN 库" {
		t.Fatalf("ip entry note = %q", got)
	}
	if got := r.NodeEntranceNotesEN[ipNode]; got != "No geo database configured; No ASN database configured" {
		t.Fatalf("ip entry note (en) = %q", got)
	}
	if got := r.NodeEntranceNotes[domainNode]; got != "入口为域名，未选择入口解析" {
		t.Fatalf("domain entry note = %q", got)
	}
	exit := exitOf(t, r)
	// The echo supplied the ASN, so only the region is explained.
	if exit.NetworkNote != "未配置地区库" || exit.NetworkNoteEN != "No geo database configured" || exit.Network == nil {
		t.Fatalf("exit note = %q / %q network = %+v", exit.NetworkNote, exit.NetworkNoteEN, exit.Network)
	}
	// ASN and organization reported by the echo fill the attribution; the
	// organization keeps its "; " and the message no longer carries them.
	if exit.Network.ASN != 13335 || exit.Network.Organization != "Cloudflare; Inc." || exit.Message != "" {
		t.Fatalf("exit attribution = %+v message %q", exit.Network, exit.Message)
	}
	// The DNS resolver has no region without a database: the cell stays
	// unknown, with a localized reason and the database note.
	if dns := itemOf(t, r, engine.ItemDNSRegion); dns.Status != model.StatusUnknown || dns.NetworkNote != "未配置地区库" || !strings.HasPrefix(dns.Reason, "未知：") || dns.ReasonEN == "" {
		t.Fatalf("dns without database = %s note %q reason %q / %q", dns.Status, dns.NetworkNote, dns.Reason, dns.ReasonEN)
	}
	rv := report.BuildView(r.ResultSet, model.NewPage(0, 10, 2), report.Options{})
	if !strings.Contains(rv.Nodes[0].Entrance+rv.Nodes[1].Entrance, "未配置地区库") {
		t.Fatalf("report entrances = %q / %q", rv.Nodes[0].Entrance, rv.Nodes[1].Entrance)
	}
}

func TestGeoAttributionWithDatabases(t *testing.T) {
	dir := t.TempDir()
	country := writeTestMMDB(t, filepath.Join(dir, "country.mmdb"), "GeoLite2-Country", []geoRange{
		{"1.1.1.0/24", map[string]any{"country": map[string]any{"iso_code": "JP"}}},
	})
	asn := writeTestMMDB(t, filepath.Join(dir, "asn.mmdb"), "GeoLite2-ASN", []geoRange{
		{"1.1.1.0/24", map[string]any{"autonomous_system_number": uint32(64500), "autonomous_system_organization": "Test Org"}},
	})
	geo := netinfo.NewManager(netinfo.GeoConfig{CountryPath: country, ASNPath: asn, Logf: t.Logf})
	if !geo.Databases().HasCountry() || !geo.Databases().HasASN() {
		t.Fatalf("test databases not loaded: %+v", geo.Status())
	}
	r := geoTask(t, geo, []string{engine.ItemTCPPing, engine.ItemExitIP, engine.ItemNodeEntry, engine.ItemDNSRegion})
	ipNode, domainNode := nodeByName(t, r, "IP Node"), nodeByName(t, r, "Domain Node")
	entries := r.NodeEntrances[ipNode]
	if len(entries) != 1 || entries[0].Country != "JP" || entries[0].ASN != 64500 || entries[0].Organization != "Test Org" {
		t.Fatalf("ip entry = %+v", entries)
	}
	if _, ok := r.NodeEntranceNotes[ipNode]; ok {
		t.Fatalf("attributed entry has a note: %q", r.NodeEntranceNotes[ipNode])
	}
	// Entry resolution was selected but failed for the domain entry.
	if got := r.NodeEntranceNotes[domainNode]; !strings.HasPrefix(got, "入口解析失败：") || !strings.Contains(got, "域名解析失败") {
		t.Fatalf("domain entry note = %q", got)
	}
	// The English text is stored with it, so English reports carry no
	// Chinese.
	if got := r.NodeEntranceNotesEN[domainNode]; !strings.HasPrefix(got, "Entry resolution failed: ") || hasHan(got) {
		t.Fatalf("domain entry note (en) = %q", got)
	}
	en := report.BuildView(r.ResultSet, model.NewPage(0, 10, 2), report.Options{Lang: "en"})
	for _, n := range en.Nodes {
		if hasHan(n.Entrance) || hasHan(n.EntranceNote) {
			t.Fatalf("english entrance keeps chinese: %q / %q", n.Entrance, n.EntranceNote)
		}
	}
	exit := exitOf(t, r)
	// The resolver address named by the DNS echo is attributed by the
	// country database.
	if dns := itemOf(t, r, engine.ItemDNSRegion); dns.Status != model.StatusSuccess || dns.Text != netinfo.Region("JP") || dns.Reason != "" {
		t.Fatalf("dns with database = %s %q reason %q", dns.Status, dns.Text, dns.Reason)
	}
	// The database wins over the echo; the region is complete.
	if exit.Network == nil || exit.Network.Country != "JP" || exit.Network.ASN != 64500 || exit.Network.Organization != "Test Org" || exit.NetworkNote != "" {
		t.Fatalf("exit network = %+v note %q", exit.Network, exit.NetworkNote)
	}
}

// ---- preview candidates, presets, DNS target migration ----

func TestPreviewReturnsCandidatesBeforeFilter(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	p, err := env.ctrl.Preview(context.Background(), "alice", PreviewRequest{
		Input: yamlInput(), Filter: model.Filter{Include: []string{"JP"}}, Items: []string{engine.ItemTCPPing},
	})
	if err != nil {
		t.Fatal(err)
	}
	if p.Valid != 4 || len(p.Candidates) != p.Valid || p.Filtered != 1 || len(p.Nodes) != 1 {
		t.Fatalf("valid %d candidates %d filtered %d nodes %d", p.Valid, len(p.Candidates), p.Filtered, len(p.Nodes))
	}
	// A filter that removes everything keeps the import failure.
	p, err = env.ctrl.Preview(context.Background(), "alice", PreviewRequest{
		Input: yamlInput(), Filter: model.Filter{Include: []string{"nothing-matches"}}, Items: []string{engine.ItemTCPPing},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Candidates) != 4 || p.Filtered != 0 || len(p.Failures) == 0 || p.Failures[0].Code != "filtered_empty" {
		t.Fatalf("empty filter preview: candidates %d filtered %d failures %+v", len(p.Candidates), p.Filtered, p.Failures)
	}
	// The stored draft returns the same candidates.
	d, err := env.ctrl.Draft(context.Background(), "alice", p.DraftID)
	if err != nil || len(d.Candidates) != 4 {
		t.Fatalf("draft candidates %d err %v", len(d.Candidates), err)
	}
}

func TestTopologyPresetIncludesEntryResolution(t *testing.T) {
	c := &Controller{}
	items := []model.TestItem{
		{ID: engine.ItemNodeEntry, Enabled: true}, {ID: engine.ItemExitIP, Enabled: true},
		{ID: engine.ItemTCPPing, Enabled: true},
	}
	for _, p := range c.buildQuickPresets(items) {
		if p.ID == "topology" {
			if !slices.Contains(p.Items, engine.ItemNodeEntry) || !slices.Contains(p.Items, engine.ItemExitIP) {
				t.Fatalf("topology preset = %v", p.Items)
			}
			return
		}
	}
	t.Fatal("no topology preset")
}

func TestLegacyDNSTargetIsMigrated(t *testing.T) {
	env := newTestEnv(t, false)
	ctx := context.Background()
	legacy := "https://1.1.1.1/cdn-cgi/trace"
	if err := env.ctrl.saveSettingJSON(ctx, "", "targets", "", []TargetSpec{
		{Purpose: "latency", URL: "https://www.gstatic.com/generate_204"},
		{Purpose: "dns", URL: legacy},
		{Purpose: "exit_echo", URL: legacy},
	}); err != nil {
		t.Fatal(err)
	}
	b := env.registerBackend("b1", model.BackendOnline)
	if err := env.ctrl.updateBackend(ctx, b.ID, func(b *Backend) {
		b.Targets = append(b.Targets, engine.Target{Purpose: engine.PurposeDNS, URL: legacy})
	}); err != nil {
		t.Fatal(err)
	}
	env.reopen(false)

	targets, ok, err := env.ctrl.LoadStoredTargets(ctx)
	if err != nil || !ok {
		t.Fatalf("stored targets ok=%v err=%v", ok, err)
	}
	for _, target := range targets {
		switch target.Purpose {
		case engine.PurposeDNS:
			if target.URL != engine.DefaultDNSEchoURL {
				t.Fatalf("dns target = %q", target.URL)
			}
		case engine.PurposeExitEcho:
			if target.URL != legacy {
				t.Fatalf("exit echo target was changed: %q", target.URL)
			}
		}
	}
	stored, err := env.ctrl.store.loadBackend("b1")
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range stored.Targets {
		if target.Purpose == engine.PurposeDNS && target.URL != engine.DefaultDNSEchoURL {
			t.Fatalf("backend dns target = %q", target.URL)
		}
	}
	for _, preset := range TargetPresets() {
		for _, spec := range preset.Targets {
			if spec.Purpose == "dns" && spec.URL != engine.DefaultDNSEchoURL {
				t.Fatalf("preset %s dns target = %q", preset.ID, spec.URL)
			}
		}
	}
}

// ---- lightweight agent commands ----

func TestAgentCommandsUseLightweightAgent(t *testing.T) {
	join := AgentJoinCommands("https://ctl.example", "shn_code", "v1.2.3")
	if join.Image != "ghcr.io/sakullla/shione-agent:v1.2.3" ||
		!strings.Contains(join.Docker, "ghcr.io/sakullla/shione-agent:v1.2.3 enroll --server 'https://ctl.example' --code 'shn_code'") ||
		strings.Contains(join.Docker, " agent ") ||
		join.Shell != "curl -fsSL 'https://ctl.example/install/agent.sh' | sudo sh -s -- --server 'https://ctl.example' --code 'shn_code'" {
		t.Fatalf("join commands = %+v", join)
	}
	if got := AgentJoinCommands("", "c", "v1.2.3-4-gabcdef").Image; got != AgentImage+":latest" {
		t.Fatalf("development build image = %q", got)
	}

	env := newTestEnv(t, false)
	api := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer api.Close()
	status, body := apiDo(t, api.URL, http.MethodPost, "/v1/admin/agent-enrollments", "root", AgentEnrollmentInput{Name: "edge"})
	if status != http.StatusCreated {
		t.Fatalf("issue status = %d body = %s", status, body)
	}
	var issued AgentEnrollmentIssued
	if err := json.Unmarshal(body, &issued); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(issued.Commands.Image, AgentImage+":") || !strings.Contains(issued.Commands.Docker, AgentImage) ||
		!strings.Contains(issued.Commands.Shell, api.URL+"/install/agent.sh") || !strings.Contains(issued.Commands.Docker, issued.Code) {
		t.Fatalf("issued commands = %+v", issued.Commands)
	}

	// An agent enrolled by the lightweight build is not flagged; one run by
	// the main program (no build header) gets migration commands.
	enroll := func(build string) string {
		issued, err := env.ctrl.CreateAgentEnrollment(context.Background(), "root", AgentEnrollmentInput{Name: "e" + build})
		if err != nil {
			t.Fatal(err)
		}
		req, _ := http.NewRequest(http.MethodPost, api.URL+"/v1/agent/enroll", strings.NewReader(`{"hostname":"h"}`))
		req.Header.Set("Authorization", "Enrollment "+issued.Code)
		if build != "" {
			req.Header.Set("X-Shione-Agent-Build", build)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out AgentEnrollResult
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || out.BackendID == "" {
			t.Fatalf("enroll: %v %+v", err, out)
		}
		return out.BackendID
	}
	lite, old := enroll("lite"), enroll("")
	status, body = apiDo(t, api.URL, http.MethodGet, "/v1/admin/backends", "root", nil)
	if status != http.StatusOK {
		t.Fatalf("admin backends status = %d", status)
	}
	var listed struct {
		Backends []AdminBackendDetail `json:"backends"`
	}
	if err := json.Unmarshal(body, &listed); err != nil {
		t.Fatal(err)
	}
	for _, b := range listed.Backends {
		switch b.ID {
		case lite:
			if b.LegacyAgent || b.Migration != nil || b.AgentBuild != "lite" {
				t.Fatalf("lite agent = %+v", b)
			}
		case old:
			if !b.LegacyAgent || b.Migration == nil || !strings.Contains(b.Migration.Docker, "docker pull "+AgentImage) ||
				!strings.Contains(b.Migration.Shell, api.URL+"/install/agent.sh") || strings.Contains(b.Migration.Shell, "--code") {
				t.Fatalf("legacy agent = %+v migration %+v", b.BackendView, b.Migration)
			}
		}
	}
}

// ---- hidden backends in rules, preferences and drafts ----

func TestHiddenBackendsLeftOutOfSavedViews(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	env.registerBackend("b2", model.BackendOnline)
	setMaxBackends(t, env.ctrl, 2)
	c, ctx := env.ctrl, context.Background()
	api := httptest.NewServer(NewServer(c, HeaderAuthenticator()).Handler())
	defer api.Close()
	items := []string{engine.ItemTCPPing}

	draft, err := c.Preview(ctx, "alice", PreviewRequest{Input: yamlInput(), Backends: []string{"b1", "b2"}, Items: items})
	if err != nil {
		t.Fatal(err)
	}
	saved, err := c.SaveRule(ctx, "alice", RuleInput{Name: "both", Backends: []string{"b1", "b2"}, Items: items})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.SaveUserPreferences(ctx, "alice", UserPreferences{LastBackends: []string{"b2", "b1"}}); err != nil {
		t.Fatal(err)
	}
	setHidden(t, api.URL, "b2", true)

	rules, err := c.ScopedRules(ctx, "alice", "")
	if err != nil || len(rules) != 1 || !slices.Equal(rules[0].Backends, []string{"b1"}) {
		t.Fatalf("alice rules = %+v err=%v", rules, err)
	}
	prefs, err := c.GetUserPreferences(ctx, "alice")
	if err != nil || !slices.Equal(prefs.LastBackends, []string{"b1"}) {
		t.Fatalf("alice preferences = %+v err=%v", prefs.LastBackends, err)
	}
	cat, err := c.Catalog(ctx, "alice", "", nil)
	if err != nil || slices.Contains(cat.Preferences.LastBackends, "b2") || slices.Contains(cat.Rules[0].Backends, "b2") {
		t.Fatalf("catalog prefs %v rules %+v err=%v", cat.Preferences.LastBackends, cat.Rules, err)
	}
	d, err := c.Draft(ctx, "alice", draft.DraftID)
	if err != nil || slices.Contains(d.SelectedBackends, "b2") || slices.Contains(viewIDs(d.Backends), "b2") || d.BackendItems["b2"] != nil {
		t.Fatalf("draft selected %v backends %v err=%v", d.SelectedBackends, viewIDs(d.Backends), err)
	}
	status, body := apiDo(t, api.URL, http.MethodGet, "/v1/rules", "alice", nil)
	if status != http.StatusOK || strings.Contains(string(body), `"b2"`) {
		t.Fatalf("GET /v1/rules = %d %s", status, body)
	}
	// A bookmarked rule and draft are filtered the same way.
	for _, path := range []string{"/v1/workspace/rule/" + saved.ID, "/v1/workspace/draft/" + draft.DraftID} {
		status, body = apiDo(t, api.URL, http.MethodGet, path, "alice", nil)
		if status != http.StatusOK || strings.Contains(string(body), `"b2"`) {
			t.Fatalf("GET %s = %d %s", path, status, body)
		}
	}
	status, body = apiDo(t, api.URL, http.MethodGet, "/v1/preferences", "alice", nil)
	if status != http.StatusOK || strings.Contains(string(body), `"b2"`) {
		t.Fatalf("GET /v1/preferences = %d %s", status, body)
	}
	// Administrators still see the hidden backend.
	adminRules, err := c.ScopedRules(ctx, "root", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range adminRules {
		if r.Name == "both" && !slices.Contains(r.Backends, "b2") {
			t.Fatalf("admin rule lost hidden backend: %+v", r)
		}
	}
}

func TestItemAvailabilityIgnoresHiddenBackends(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	c, ctx := env.ctrl, context.Background()
	// b2 is the only backend with an exit echo target, and it is hidden.
	hide := true
	if _, err := c.RegisterBackend(ctx, "root", BackendInput{ID: "b2", Name: "b2", Kind: model.BackendLocal, State: model.BackendOnline, Hidden: &hide,
		Targets: []engine.Target{{Purpose: "exit_echo", URL: "http://127.0.0.1:9/ip"}}}); err != nil {
		t.Fatal(err)
	}
	p, err := c.Preview(ctx, "alice", PreviewRequest{Input: yamlInput()})
	if err != nil {
		t.Fatal(err)
	}
	if item, ok := p.Selection.Item(engine.ItemExitIP); !ok || item.Enabled {
		t.Fatalf("non-admin preview offers an item only a hidden backend runs: %+v", item)
	}
	admin, err := c.Preview(ctx, "root", PreviewRequest{Input: yamlInput()})
	if err != nil {
		t.Fatal(err)
	}
	if item, ok := admin.Selection.Item(engine.ItemExitIP); !ok || !item.Enabled {
		t.Fatalf("admin preview lost the exit item: %+v", item)
	}
}

func hasHan(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

// TestGeoAttributionExplainsMissingASN covers a loaded country database with
// the ASN database missing, and an ASN database without an entry for the
// address: the region is shown and the ASN/organization gap has a reason
// instead of a bare dash.
func TestGeoAttributionExplainsMissingASN(t *testing.T) {
	dir := t.TempDir()
	country := writeTestMMDB(t, filepath.Join(dir, "country.mmdb"), "GeoLite2-Country", []geoRange{
		{"1.1.1.0/24", map[string]any{"country": map[string]any{"iso_code": "JP"}}},
	})
	t.Setenv("SHIONE_ASN_MMDB", "")
	onlyCountry := netinfo.NewManager(netinfo.GeoConfig{CountryPath: country, Logf: t.Logf})
	if !onlyCountry.Databases().HasCountry() || onlyCountry.Databases().HasASN() {
		t.Fatalf("unexpected databases: %+v", onlyCountry.Status())
	}
	r := geoTask(t, onlyCountry, []string{engine.ItemTCPPing, engine.ItemExitIP})
	ipNode := nodeByName(t, r, "IP Node")
	if e := r.NodeEntrances[ipNode]; len(e) != 1 || e[0].Country != "JP" || e[0].ASN != 0 {
		t.Fatalf("ip entry = %+v", e)
	}
	if got, en := r.NodeEntranceNotes[ipNode], r.NodeEntranceNotesEN[ipNode]; got != "未配置 ASN 库" || en != "No ASN database configured" {
		t.Fatalf("entry note without ASN database = %q / %q", got, en)
	}
	view := report.BuildView(r.ResultSet, model.NewPage(0, 10, 2), report.Options{})
	if got := view.Nodes[0].Entrance + view.Nodes[1].Entrance; !strings.Contains(got, "未配置 ASN 库") {
		t.Fatalf("report entrance = %q", got)
	}
	enView := report.BuildView(r.ResultSet, model.NewPage(0, 10, 2), report.Options{Lang: "en"})
	if got := enView.Nodes[0].Entrance + enView.Nodes[1].Entrance; !strings.Contains(got, "No ASN database configured") || hasHan(got) {
		t.Fatalf("english report entrance = %q", got)
	}
	// The exit got its ASN from the echo: nothing is missing.
	if exit := exitOf(t, r); exit.NetworkNote != "" || exit.Network == nil || exit.Network.ASN != 13335 {
		t.Fatalf("exit with echo ASN = %+v note %q", exit.Network, exit.NetworkNote)
	}

	// An ASN database that does not cover the address.
	asn := writeTestMMDB(t, filepath.Join(dir, "asn.mmdb"), "GeoLite2-ASN", []geoRange{
		{"8.8.8.0/24", map[string]any{"autonomous_system_number": uint32(15169), "autonomous_system_organization": "Google"}},
	})
	noHit := netinfo.NewManager(netinfo.GeoConfig{CountryPath: country, ASNPath: asn, Logf: t.Logf})
	if !noHit.Databases().HasASN() {
		t.Fatalf("asn database not loaded: %+v", noHit.Status())
	}
	r = geoTask(t, noHit, []string{engine.ItemTCPPing, engine.ItemExitIP})
	ipNode = nodeByName(t, r, "IP Node")
	if got, en := r.NodeEntranceNotes[ipNode], r.NodeEntranceNotesEN[ipNode]; got != "ASN 库未收录该地址" || en != "Address not found in the ASN database" {
		t.Fatalf("entry note without ASN hit = %q / %q", got, en)
	}
}

// TestGeoAutoUpdateIsAConfigSwitch: the background refresh follows the
// environment by default and Config can turn it off; production code does
// not depend on the testing package to do so.
func TestGeoAutoUpdateIsAConfigSwitch(t *testing.T) {
	t.Setenv("SHIONE_GEO_AUTO_UPDATE", "")
	path := filepath.Join(t.TempDir(), "control.db")
	if cfg := geoConfig(path, true); !cfg.AutoUpdate || cfg.DataDir == "" {
		t.Fatalf("default geo config = %+v, want auto update into the data dir", cfg)
	}
	if cfg := geoConfig(path, false); cfg.AutoUpdate {
		t.Fatalf("disabled geo config still updates: %+v", cfg)
	}
	t.Setenv("SHIONE_GEO_AUTO_UPDATE", "false")
	if cfg := geoConfig(path, true); cfg.AutoUpdate {
		t.Fatalf("SHIONE_GEO_AUTO_UPDATE=false ignored: %+v", cfg)
	}

	fset := token.NewFileSet()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			if imp.Path.Value == `"testing"` {
				t.Fatalf("%s imports the testing package", name)
			}
		}
	}
}
