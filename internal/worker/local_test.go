package worker

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
)

// directPath is a test-only NodePath that dials the configured addresses
// directly. Production code uses NewKernelPathFactory (real Mihomo adapters).
type directPath struct{}

func (directPath) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	var dialer net.Dialer
	return dialer.DialContext(ctx, network, address)
}

func (directPath) DialPacket(ctx context.Context, network, address string) (net.Conn, error) {
	var dialer net.Dialer
	return dialer.DialContext(ctx, network, address)
}

func (directPath) HTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: &http.Transport{DisableKeepAlives: true}}
}

func (directPath) TLSClient(timeout time.Duration, cfg *tls.Config) *http.Client {
	return &http.Client{Timeout: timeout, Transport: &http.Transport{TLSClientConfig: cfg, DisableKeepAlives: true}}
}

func (directPath) Describe() string  { return "test:direct" }
func (directPath) SupportsUDP() bool { return true }

type testPathFactory struct {
	fail map[string]error
}

func (f *testPathFactory) Build(node model.ProxyNode) (engine.NodePath, func() error, error) {
	if err, ok := f.fail[node.Name]; ok {
		return nil, nil, err
	}
	return directPath{}, func() error { return nil }, nil
}

func latencySelection(items ...string) model.ItemSelection {
	selection := model.ItemSelection{Offered: []model.TestItem{
		{ID: engine.ItemTCPPing, Label: "TCP 延迟", Kind: model.MetricLatency, Unit: model.UnitMillisecond, Direction: model.DirectionRoundTrip, Enabled: true},
		{ID: engine.ItemHTTP, Label: "HTTP 时延", Kind: model.MetricHTTP, Unit: model.UnitMillisecond, Direction: model.DirectionRoundTrip, Enabled: true},
	}}
	selection.Selected = items
	return selection
}

func newHTTP204Server(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestLocalExecutorRunsRealEngineAgainstControlledPath(t *testing.T) {
	srv := newHTTP204Server(t)

	target := engine.Target{Purpose: "latency", URL: srv.URL}
	executor := NewLocalExecutor(LocalOptions{
		BackendID: "backend-1", Targets: []engine.Target{target},
		Paths: &testPathFactory{}, MaxConcurrentNodes: 2,
	})
	req := ExecRequest{
		TaskID: "task-1", BackendID: "backend-1", Attempt: 3,
		Nodes: []model.ProxyNode{
			{InstanceID: "node-a", Name: "A"},
			{InstanceID: "node-b", Name: "B"},
		},
		Selection: latencySelection(engine.ItemTCPPing),
		Params:    Params{LatencySamples: 2, SingleTimeoutSeconds: 2, TimeoutSeconds: 5},
	}
	result, err := executor.Run(context.Background(), req)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if result.Failure != nil {
		t.Fatalf("unexpected backend failure: %+v", result.Failure)
	}
	if len(result.Measurements) != 2 {
		t.Fatalf("measurements = %d, want 2", len(result.Measurements))
	}
	for _, m := range result.Measurements {
		if m.TaskID != "task-1" || m.BackendID != "backend-1" || m.Attempt != 3 {
			t.Fatalf("identity not stamped: %+v", m)
		}
		if m.NodeID != "node-a" && m.NodeID != "node-b" {
			t.Fatalf("unexpected node id %q", m.NodeID)
		}
		if m.Status != model.StatusSuccess || !m.HasValue {
			t.Fatalf("measurement = %+v, want success with value", m)
		}
	}
	status, err := executor.Status(context.Background(), "task-1", "backend-1", 3)
	if err != nil {
		t.Fatal(err)
	}
	if status.State != ExecCompleted || status.Result == nil {
		t.Fatalf("status = %+v, want completed with result", status)
	}
	unknown, _ := executor.Status(context.Background(), "task-1", "backend-1", 99)
	if unknown.State != ExecUnknown {
		t.Fatalf("unknown attempt state = %q", unknown.State)
	}
}

func TestLocalExecutorAppliesTaskParams(t *testing.T) {
	srv := newHTTP204Server(t)

	executor := NewLocalExecutor(LocalOptions{
		BackendID: "backend-1",
		Targets:   []engine.Target{{Purpose: "latency", URL: srv.URL}},
		Paths:     &testPathFactory{},
	})
	result, err := executor.Run(context.Background(), ExecRequest{
		TaskID: "task-params", BackendID: "backend-1", Attempt: 1,
		Nodes:     []model.ProxyNode{{InstanceID: "node-a", Name: "A"}},
		Selection: latencySelection(engine.ItemTCPPing),
		Params:    Params{LatencySamples: 1, SingleTimeoutSeconds: 2, TimeoutSeconds: 5},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Failure != nil || len(result.Measurements) != 1 {
		t.Fatalf("result = failure %+v measurements %d", result.Failure, len(result.Measurements))
	}
	m := result.Measurements[0]
	if m.Status != model.StatusSuccess {
		t.Fatalf("measurement = %+v", m)
	}
	// The task requested one sample; the engine default is 10.
	if len(m.Samples) != 1 {
		t.Fatalf("samples = %d, want the requested 1", len(m.Samples))
	}
	if m.Stats == nil || m.Stats.Count != 1 {
		t.Fatalf("stats = %+v, want one sample", m.Stats)
	}
}

func TestParamsEngineConfigMapsAllFields(t *testing.T) {
	params := Params{
		LatencySamples: 1, DownloadSeconds: 2, UploadSeconds: 3,
		TimeoutSeconds: 4, SingleTimeoutSeconds: 5, ScriptTimeoutSeconds: 6,
	}
	cfg := params.EngineConfig(engine.Config{})
	if cfg.LatencySamples != 1 || cfg.DownloadSeconds != 2 || cfg.UploadSeconds != 3 {
		t.Fatalf("sample/duration fields not mapped: %+v", cfg)
	}
	if cfg.Timeout != 4*time.Second || cfg.SingleTimeout != 5*time.Second || cfg.ScriptTimeout != 6*time.Second {
		t.Fatalf("timeout fields not mapped: %+v", cfg)
	}
}

func TestLocalExecutorRetainsPriorAttemptReceipt(t *testing.T) {
	srv := newHTTP204Server(t)
	executor := NewLocalExecutor(LocalOptions{
		BackendID: "backend-1",
		Targets:   []engine.Target{{Purpose: "latency", URL: srv.URL}},
		Paths:     &testPathFactory{},
	})
	req := ExecRequest{
		TaskID: "task-prune", BackendID: "backend-1", Attempt: 1,
		Nodes:     []model.ProxyNode{{InstanceID: "node-a", Name: "A"}},
		Selection: latencySelection(engine.ItemTCPPing),
		Params:    Params{LatencySamples: 1, SingleTimeoutSeconds: 2, TimeoutSeconds: 5},
	}
	if _, err := executor.Run(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	req.Attempt = 2
	if _, err := executor.Run(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	old, err := executor.Status(context.Background(), "task-prune", "backend-1", 1)
	if err != nil {
		t.Fatal(err)
	}
	if old.State != ExecCompleted || old.Result == nil {
		t.Fatalf("older attempt status = %q, want original receipt", old.State)
	}
	current, err := executor.Status(context.Background(), "task-prune", "backend-1", 2)
	if err != nil {
		t.Fatal(err)
	}
	if current.State != ExecCompleted {
		t.Fatalf("current attempt status = %q", current.State)
	}
}

func TestLocalExecutorRunsScriptThroughEngine(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/export" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()

	selection := model.ItemSelection{
		Offered: []model.TestItem{{
			ID: "script.example_export", Label: "示例检测脚本", Kind: model.MetricScript,
			Unit: model.UnitText, ScriptID: engine.ExampleExportScriptID, Enabled: true,
		}},
		Selected: []string{"script.example_export"},
	}
	executor := NewLocalExecutor(LocalOptions{
		BackendID: "backend-1", BaseURL: server.URL, Paths: &testPathFactory{},
	})
	result, err := executor.Run(context.Background(), ExecRequest{
		TaskID: "task-script", BackendID: "backend-1", Attempt: 1,
		Nodes:     []model.ProxyNode{{InstanceID: "node-a", Name: "A"}},
		Selection: selection, Scripts: engine.BuiltinScripts(),
		Params: Params{ScriptTimeoutSeconds: 2, SingleTimeoutSeconds: 2},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Measurements) != 1 || len(result.ScriptRuns) != 1 {
		t.Fatalf("measurements=%d scriptRuns=%d", len(result.Measurements), len(result.ScriptRuns))
	}
	m := result.Measurements[0]
	if m.Status != model.StatusSuccess {
		t.Fatalf("script measurement = %+v", m)
	}
	if !strings.Contains(m.Message, "script="+engine.ExampleExportScriptID) {
		t.Fatalf("script label missing from message %q", m.Message)
	}
	if result.ScriptRuns[0].Status != model.StatusSuccess {
		t.Fatalf("script run = %+v", result.ScriptRuns[0])
	}
}

func TestLocalExecutorRecordsNodeSetupFailurePerItem(t *testing.T) {
	executor := NewLocalExecutor(LocalOptions{
		BackendID: "backend-1",
		Paths:     &testPathFactory{fail: map[string]error{"broken": errors.New("kernel rejected: uuid=secret")}},
	})
	result, err := executor.Run(context.Background(), ExecRequest{
		TaskID: "task-fail", BackendID: "backend-1", Attempt: 1,
		Nodes:     []model.ProxyNode{{InstanceID: "node-bad", Name: "broken"}},
		Selection: latencySelection(engine.ItemTCPPing, engine.ItemHTTP),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Measurements) != 2 {
		t.Fatalf("measurements = %d, want one per selected item", len(result.Measurements))
	}
	for _, m := range result.Measurements {
		if m.Status != model.StatusFailed || m.FailureOwner != model.OwnerKernel {
			t.Fatalf("measurement = %+v", m)
		}
		if strings.Contains(m.Message, "secret") {
			t.Fatalf("credential leaked in message: %q", m.Message)
		}
	}
}

// gatedPathFactory holds every Build until gate is closed.
type gatedPathFactory struct{ gate chan struct{} }

func (f gatedPathFactory) Build(model.ProxyNode) (engine.NodePath, func() error, error) {
	<-f.gate
	return directPath{}, func() error { return nil }, nil
}

func TestSetTargetsAppliesToLaterAttemptsOnly(t *testing.T) {
	srv := newHTTP204Server(t)
	gate := make(chan struct{})
	executor := NewLocalExecutor(LocalOptions{BackendID: "agent-1", Paths: gatedPathFactory{gate: gate}})
	defer executor.Close()
	req := ExecRequest{
		TaskID: "task-1", BackendID: "agent-1", Attempt: 1,
		Nodes:     []model.ProxyNode{{InstanceID: "node-a", Name: "A"}},
		Selection: latencySelection(engine.ItemTCPPing),
		Params:    Params{LatencySamples: 1, SingleTimeoutSeconds: 2, TimeoutSeconds: 5},
	}
	if _, err := executor.Start(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	target := engine.Target{Purpose: "latency", URL: srv.URL}
	executor.SetTargets([]engine.Target{target}, 3)
	if got := executor.Targets(); len(got) != 1 || got[0].URL != target.URL {
		t.Fatalf("Targets() = %+v", got)
	}
	close(gate)
	first, err := executor.Run(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Measurements) != 1 || first.Measurements[0].Status == model.StatusSuccess {
		t.Fatalf("attempt admitted before SetTargets used the new targets: %+v", first.Measurements)
	}
	req.Attempt = 2
	second, err := executor.Run(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Measurements) != 1 || second.Measurements[0].Status != model.StatusSuccess {
		t.Fatalf("attempt after SetTargets = %+v", second.Measurements)
	}
}

func TestLocalExecutorCustomProbesHotUpdateAndExecRequestPassthrough(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1":
			_, _ = w.Write([]byte(`{"ok":"v1","cc":"JP"}`))
		case "/v2":
			_, _ = w.Write([]byte(`{"ok":"v2","cc":"US"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	probeV1 := model.CustomProbe{
		ID:           "demo",
		Name:         "Demo",
		Enabled:      true,
		URL:          srv.URL + "/v1",
		Full:         model.ProbeMatch{StatusCodes: []int{200}, BodyRegex: `"ok":"v1"`},
		RegionRegex:  `"cc":"([A-Z]{2})"`,
		RegionSource: "body",
	}
	probeV2 := probeV1.Clone()
	probeV2.URL = srv.URL + "/v2"
	probeV2.Full = model.ProbeMatch{StatusCodes: []int{200}, BodyRegex: `"ok":"v2"`}

	executor := NewLocalExecutor(LocalOptions{
		BackendID:    "backend-1",
		CustomProbes: []model.CustomProbe{probeV1},
		Paths:        &testPathFactory{},
	})
	defer executor.Close()

	sel := model.ItemSelection{
		Offered: []model.TestItem{{
			ID: "service.custom.demo", Label: "Demo", Kind: model.MetricService,
			Unit: model.UnitText, Category: engine.CategoryService, Enabled: true,
		}},
		Selected: []string{"service.custom.demo"},
	}

	// Uses LocalOptions.CustomProbes (v1 -> JP).
	res1, err := executor.Run(context.Background(), ExecRequest{
		TaskID: "t1", BackendID: "backend-1", Attempt: 1,
		Nodes:     []model.ProxyNode{{InstanceID: "n1", Name: "N1"}},
		Selection: sel,
		Params:    Params{SingleTimeoutSeconds: 2, TimeoutSeconds: 5, Concurrency: 2, SortBy: model.SortLatencyAsc},
	})
	if err != nil || len(res1.Measurements) != 1 || res1.Measurements[0].Status != model.StatusSuccess || res1.Measurements[0].ServiceRegion != "JP" {
		t.Fatalf("v1 result = %+v err=%v", res1.Measurements, err)
	}

	// ExecRequest.CustomProbes overrides local probe definition (v2 -> US).
	res2, err := executor.Run(context.Background(), ExecRequest{
		TaskID: "t2", BackendID: "backend-1", Attempt: 1,
		Nodes:        []model.ProxyNode{{InstanceID: "n1", Name: "N1"}},
		Selection:    sel,
		CustomProbes: []model.CustomProbe{probeV2},
		Params:       Params{SingleTimeoutSeconds: 2, TimeoutSeconds: 5},
	})
	if err != nil || len(res2.Measurements) != 1 || res2.Measurements[0].Status != model.StatusSuccess || res2.Measurements[0].ServiceRegion != "US" {
		t.Fatalf("req override result = %+v err=%v", res2.Measurements, err)
	}

	// Hot update via SetCustomProbes applies to subsequent attempts.
	executor.SetCustomProbes([]model.CustomProbe{probeV2})
	if got := executor.CustomProbes(); len(got) != 1 || got[0].URL != probeV2.URL {
		t.Fatalf("CustomProbes() = %+v", got)
	}
	res3, err := executor.Run(context.Background(), ExecRequest{
		TaskID: "t3", BackendID: "backend-1", Attempt: 1,
		Nodes:     []model.ProxyNode{{InstanceID: "n1", Name: "N1"}},
		Selection: sel,
		Params:    Params{SingleTimeoutSeconds: 2, TimeoutSeconds: 5},
	})
	if err != nil || len(res3.Measurements) != 1 || res3.Measurements[0].Status != model.StatusSuccess || res3.Measurements[0].ServiceRegion != "US" {
		t.Fatalf("hot-updated result = %+v err=%v", res3.Measurements, err)
	}
}

func TestParamsValidateBounds(t *testing.T) {
	if err := (Params{TimeoutSeconds: 30, SingleTimeoutSeconds: 8, Concurrency: 4, SortBy: model.SortDownloadDesc, BackendMode: model.BackendModeSerial}).Validate(); err != nil {
		t.Fatalf("valid params rejected: %v", err)
	}
	if got := (Params{BackendMode: " SERIAL "}).Normalized().BackendMode; got != model.BackendModeSerial {
		t.Fatalf("normalized backend_mode = %q, want serial", got)
	}
	for _, bad := range []Params{
		{TimeoutSeconds: 4},
		{TimeoutSeconds: 301},
		{SingleTimeoutSeconds: 61},
		{Concurrency: -1},
		{SortBy: "invalid_sort"},
		{BackendMode: "invalid_mode"},
	} {
		if err := bad.Validate(); err == nil {
			t.Fatalf("invalid params accepted: %+v", bad)
		}
	}
}

func TestLocalExecutorCapabilitiesIncludeVersionAndKernel(t *testing.T) {
	exec := NewLocalExecutor(LocalOptions{BackendID: "local", Paths: &testPathFactory{}})
	caps, err := exec.Capabilities(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if caps.Version == "" {
		t.Fatal("Capabilities.Version must be non-empty")
	}
	if caps.Kernel.Name != "mihomo" || caps.Kernel.CoreVersion == "" {
		t.Fatalf("Capabilities.Kernel = %+v, want mihomo kernel version", caps.Kernel)
	}
}
