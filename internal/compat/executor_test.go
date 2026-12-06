package compat

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
)

type stubPath struct {
	dialErr error
}

func (p *stubPath) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	if p.dialErr != nil {
		return nil, p.dialErr
	}
	client, server := net.Pipe()
	go func() {
		defer server.Close()
		var buf [512]byte
		_, _ = server.Read(buf[:])
		_, _ = server.Write([]byte("HTTP/1.1 204 No Content\r\nConnection: close\r\n\r\n"))
	}()
	return client, nil
}

func (p *stubPath) DialPacket(ctx context.Context, network, address string) (net.Conn, error) {
	return nil, errors.New("udp not supported by stub")
}

func (p *stubPath) HTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Transport: &http.Transport{DialContext: p.DialContext}, Timeout: timeout}
}

func (p *stubPath) TLSClient(timeout time.Duration, cfg *tls.Config) *http.Client {
	return &http.Client{
		Transport: &http.Transport{DialContext: p.DialContext, TLSClientConfig: cfg},
		Timeout:   timeout,
	}
}

func (p *stubPath) Describe() string  { return "stub://node" }
func (p *stubPath) SupportsUDP() bool { return false }

type stubPaths struct {
	path engine.NodePath
	err  error
}

func (p *stubPaths) Build(node model.ProxyNode) (engine.NodePath, func() error, error) {
	if p.err != nil {
		return nil, nil, p.err
	}
	return p.path, nil, nil
}

type stubProber struct {
	result  engine.FetchResult
	err     error
	handler func(engine.FetchRequest) (engine.FetchResult, error)
	direct  func(url string) (engine.FetchResult, error)
}

func (p *stubProber) Fetch(ctx context.Context, path engine.NodePath, req engine.FetchRequest) (engine.FetchResult, error) {
	if p.handler != nil {
		return p.handler(req)
	}
	return p.result, p.err
}

// FetchDirect makes stubProber a DirectProber so the real engine's entry-IP
// and hijack-reference paths can be exercised without network access.
func (p *stubProber) FetchDirect(ctx context.Context, url string, timeout time.Duration) (engine.FetchResult, error) {
	if p.direct != nil {
		return p.direct(url)
	}
	return engine.FetchResult{}, errors.New("no direct response configured")
}

func selectionForIDs(ids ...string) model.ItemSelection {
	specs := map[string]model.TestItem{}
	for _, spec := range engine.StaticSpecs() {
		specs[spec.TestItem.ID] = spec.TestItem
	}
	selection := model.ItemSelection{}
	for _, id := range ids {
		item, ok := specs[id]
		if !ok {
			item = model.TestItem{ID: id, Enabled: true}
		}
		selection.Offered = append(selection.Offered, item)
		selection.Selected = append(selection.Selected, id)
	}
	return selection
}

func latencyTarget() []engine.Target {
	return []engine.Target{{Purpose: "latency", URL: "http://example.test/generate_204"}}
}

func TestEngineExecutorRunsRealEngine(t *testing.T) {
	executor := NewEngineExecutor(EngineExecutorOptions{
		BackendID: "backend-compat",
		Paths:     &stubPaths{path: &stubPath{}},
		Targets:   latencyTarget(),
	})
	outcome := executor.RunNode(context.Background(), TaskNode{
		TaskID: "task-1", NodeID: "node-1",
		Node:      model.ProxyNode{InstanceID: "node-1", Name: "n1", Protocol: "ss"},
		Selection: selectionForIDs(engine.ItemTCPPing),
		Params:    ExecParams{LatencySamples: 2, Timeout: time.Second, SingleTimeout: time.Second},
	})
	if len(outcome.Measurements) != 1 {
		t.Fatalf("expected one measurement, got %d", len(outcome.Measurements))
	}
	m := outcome.Measurements[0]
	if m.ItemID != engine.ItemTCPPing || m.Status != model.StatusSuccess || !m.HasValue {
		t.Fatalf("real engine did not produce a successful TCP latency: %+v", m)
	}
	if m.NodeID != "node-1" || m.BackendID != "backend-compat" {
		t.Fatalf("measurement identity was not preserved: %+v", m)
	}
}

func TestEngineExecutorAttributesNodeFailure(t *testing.T) {
	executor := NewEngineExecutor(EngineExecutorOptions{
		Paths:   &stubPaths{path: &stubPath{dialErr: errors.New("dial refused")}},
		Targets: latencyTarget(),
	})
	outcome := executor.RunNode(context.Background(), TaskNode{
		NodeID:    "node-1",
		Node:      model.ProxyNode{InstanceID: "node-1", Name: "n1"},
		Selection: selectionForIDs(engine.ItemTCPPing),
		Params:    ExecParams{LatencySamples: 1},
	})
	if len(outcome.Measurements) != 1 {
		t.Fatalf("expected one measurement, got %d", len(outcome.Measurements))
	}
	if owner := outcome.Measurements[0].FailureOwner; owner != model.OwnerNode {
		t.Fatalf("dial failure owner = %q, want node", owner)
	}
}

func TestEngineExecutorAttributesTargetRestriction(t *testing.T) {
	executor := NewEngineExecutor(EngineExecutorOptions{
		Paths:   &stubPaths{path: &stubPath{}},
		Targets: latencyTarget(),
		Prober: &stubProber{result: engine.FetchResult{
			StatusCode: 403, Proto: "HTTP/1.1", Duration: 2 * time.Millisecond,
		}},
	})
	outcome := executor.RunNode(context.Background(), TaskNode{
		NodeID:    "node-1",
		Node:      model.ProxyNode{InstanceID: "node-1", Name: "n1"},
		Selection: selectionForIDs(engine.ItemHTTP),
		Params:    ExecParams{LatencySamples: 1},
	})
	if len(outcome.Measurements) != 1 {
		t.Fatalf("expected one measurement, got %d", len(outcome.Measurements))
	}
	m := outcome.Measurements[0]
	if m.Status != model.StatusRestricted || m.FailureOwner != model.OwnerTarget {
		t.Fatalf("target restriction attribution = status %q owner %q", m.Status, m.FailureOwner)
	}
}

func TestEngineExecutorAttributesNodeSetupFailure(t *testing.T) {
	executor := NewEngineExecutor(EngineExecutorOptions{
		Paths: &stubPaths{err: errors.New("kernel rejected config")},
	})
	outcome := executor.RunNode(context.Background(), TaskNode{
		NodeID:    "node-1",
		Selection: selectionForIDs(engine.ItemTCPPing),
	})
	if outcome.Failure == nil || outcome.Failure.Owner != model.OwnerKernel {
		t.Fatalf("node setup failure = %+v, want kernel owner", outcome.Failure)
	}
	if len(outcome.Measurements) != 1 || outcome.Measurements[0].FailureOwner != model.OwnerKernel {
		t.Fatalf("per-item setup failure not recorded: %+v", outcome.Measurements)
	}
}

func TestEngineExecutorWithoutPathFactoryFailsClosed(t *testing.T) {
	executor := NewEngineExecutor(EngineExecutorOptions{BackendID: "backend-compat"})
	outcome := executor.RunNode(context.Background(), TaskNode{
		TaskID:    "task-1",
		NodeID:    "node-1",
		Selection: selectionForIDs(engine.ItemTCPPing),
	})
	if outcome.Failure == nil || outcome.Failure.Owner != model.OwnerBackend {
		t.Fatalf("missing path factory = %+v, want backend owner", outcome.Failure)
	}
	if outcome.Failure.TaskID != "task-1" || outcome.Failure.BackendID != "backend-compat" {
		t.Fatalf("failure identity = %+v", outcome.Failure)
	}
	if got := outcome.Measurements[0]; got.TaskID != "task-1" || got.BackendID != "backend-compat" {
		t.Fatalf("failure measurement identity = %+v", got)
	}
}

// TestEngineExecutorHijackRegression exercises the real engine: the hijack
// item runs through the controlled prober, and the compat mapping must fill
// SpeedIP/RealIP from the engine's own exit/entry IP measurements without
// fabricating addresses.
func TestEngineExecutorHijackRegression(t *testing.T) {
	for _, tc := range []struct {
		name       string
		nodeHash   string
		directHash string
		hijacked   bool
	}{
		{name: "identical content", nodeHash: "same-hash", directHash: "same-hash", hijacked: false},
		{name: "different content", nodeHash: "node-hash", directHash: "direct-hash", hijacked: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prober := &stubProber{
				handler: func(req engine.FetchRequest) (engine.FetchResult, error) {
					switch {
					case strings.Contains(req.URL, "speed"):
						return engine.FetchResult{
							StatusCode: 200, Hash: tc.nodeHash, Length: 4096,
							Duration: time.Millisecond,
						}, nil
					case strings.Contains(req.URL, "exit"):
						return engine.FetchResult{
							StatusCode: 200, Body: "IP: 203.0.113.7 Location: US",
							Duration: time.Millisecond,
						}, nil
					default:
						return engine.FetchResult{}, fmt.Errorf("unexpected node request %s", req.URL)
					}
				},
				direct: func(url string) (engine.FetchResult, error) {
					switch {
					case strings.Contains(url, "speed"):
						return engine.FetchResult{StatusCode: 200, Hash: tc.directHash, Length: 4096}, nil
					case strings.Contains(url, "entry"):
						return engine.FetchResult{StatusCode: 200, Body: "IP: 198.51.100.9 Location: SG"}, nil
					default:
						return engine.FetchResult{}, fmt.Errorf("unexpected direct request %s", url)
					}
				},
			}
			executor := NewEngineExecutor(EngineExecutorOptions{
				BackendID: "backend-hijack",
				Paths:     &stubPaths{path: &stubPath{}},
				Prober:    prober,
				Targets: []engine.Target{
					{Purpose: engine.PurposeSpeedtest, URL: "http://speed.test/file.bin"},
					{Purpose: engine.PurposeExitEcho, URL: "http://exit.test/ip"},
					{Purpose: engine.PurposeEntryEcho, URL: "http://entry.test/ip"},
				},
			})
			req := Request{
				Options: Options{Matrices: []MatrixEntry{{Type: MatrixHijack}}},
				Nodes:   []Node{{Name: "0", Payload: "name: n0\ntype: ss\nserver: 1.2.3.4\nport: 443\n"}},
			}
			task := prepareTask(req, false)
			task.TaskID = "task-hijack"
			node := task.Nodes[0]
			outcome := executor.RunNode(context.Background(), TaskNode{
				TaskID: task.TaskID, NodeID: node.NodeID, Node: node.Proxy,
				Selection: task.Selection, Params: task.Params,
			})
			measured := map[string]model.Measurement{}
			for _, m := range outcome.Measurements {
				measured[m.ItemID] = m
				if m.TaskID != "task-hijack" || m.BackendID != "backend-hijack" {
					t.Fatalf("measurement identity = %+v", m)
				}
			}
			exit, entry := measured[engine.ItemExitIP], measured[engine.ItemEntryIP]
			if !exit.HasText || !entry.HasText {
				t.Fatalf("engine did not measure both IPs: exit=%+v entry=%+v", exit, entry)
			}
			slot := buildEntrySlot(task, node, outcome)
			if len(slot.Matrices) != 1 || slot.Matrices[0].Type != MatrixHijack {
				t.Fatalf("hijack matrices = %+v", slot.Matrices)
			}
			hijack := decodePayload[hijackResult](t, slot.Matrices[0])
			t.Logf("hijack payload: %s", slot.Matrices[0].Payload)
			exitIP, _ := parseKeyValue(exit.Text, "ExitIP")
			entryIP, _ := parseKeyValue(entry.Text, "EntryIP")
			if hijack.SpeedIP == "" || hijack.SpeedIP != exitIP {
				t.Fatalf("SpeedIP = %q, want engine exit IP %q", hijack.SpeedIP, exitIP)
			}
			if hijack.RealIP == "" || hijack.RealIP != entryIP {
				t.Fatalf("RealIP = %q, want engine entry IP %q", hijack.RealIP, entryIP)
			}
			verdict := measured[engine.ItemSpeedHijack]
			if hijack.Hijacked == nil || *hijack.Hijacked != (verdict.Value != 0) {
				t.Fatalf("Hijacked = %v, engine verdict = %+v", hijack.Hijacked, verdict)
			}
			if *hijack.Hijacked != tc.hijacked {
				t.Fatalf("Hijacked = %v, want %v", *hijack.Hijacked, tc.hijacked)
			}
		})
	}
}

func TestEngineExecutorRunsRequestScript(t *testing.T) {
	const itemID = "compat.script:s1"
	const scriptID = "compat:s1"
	descriptor := model.Script{
		ID: scriptID, Name: "s1", Version: "compat", Kind: model.ScriptCompat,
		Enabled: true, ItemID: itemID,
	}
	selection := model.ItemSelection{
		Selected: []string{itemID},
		Offered: []model.TestItem{{
			ID: itemID, Kind: model.MetricScript, Unit: model.UnitText,
			ScriptID: scriptID, Enabled: true,
		}},
	}
	executor := NewEngineExecutor(EngineExecutorOptions{Paths: &stubPaths{path: &stubPath{}}})
	outcome := executor.RunNode(context.Background(), TaskNode{
		NodeID:    "node-1",
		Node:      model.ProxyNode{InstanceID: "node-1", Name: "n1"},
		Selection: selection,
		Scripts: []engine.ScriptSource{{
			Script: descriptor,
			Source: `function Export(ctx) { return { success: true, text: "script-ok" }; }`,
		}},
	})
	if len(outcome.Measurements) != 1 {
		t.Fatalf("expected one script measurement, got %d", len(outcome.Measurements))
	}
	m := outcome.Measurements[0]
	if m.Status != model.StatusSuccess || m.Text != "script-ok" {
		t.Fatalf("request script did not run: %+v", m)
	}
	if len(outcome.ScriptRuns) != 1 || outcome.ScriptRuns[0].ScriptID != scriptID {
		t.Fatalf("script audit trail missing: %+v", outcome.ScriptRuns)
	}
}

// TestEngineConfigTruncatesDurations covers R16: a koipy forward request
// asking for 60 s against a 15 s limit runs 15 s; an empty duration takes the
// effective default. The request is never rejected.
func TestEngineConfigTruncatesDurations(t *testing.T) {
	limit := func(ctx context.Context, download, upload int) (int, int) {
		if download == 0 {
			download = 5
		}
		if upload == 0 {
			upload = 6
		}
		return min(download, 15), upload
	}
	exec := NewEngineExecutor(EngineExecutorOptions{BackendID: "compat", Durations: limit})
	cfg := exec.engineConfig(context.Background(), ExecParams{DownloadSeconds: 60, UploadSeconds: 0, LatencySamples: 3})
	if cfg.DownloadSeconds != 15 || cfg.UploadSeconds != 6 || cfg.LatencySamples != 3 || cfg.BackendID != "compat" {
		t.Fatalf("engine config = download %d upload %d samples %d backend %q, want 15/6/3/compat",
			cfg.DownloadSeconds, cfg.UploadSeconds, cfg.LatencySamples, cfg.BackendID)
	}
	plain := NewEngineExecutor(EngineExecutorOptions{BackendID: "compat"})
	if cfg := plain.engineConfig(context.Background(), ExecParams{DownloadSeconds: 60}); cfg.DownloadSeconds != 60 || cfg.UploadSeconds != 0 {
		t.Fatalf("without limits engine config = download %d upload %d", cfg.DownloadSeconds, cfg.UploadSeconds)
	}
}

func TestEngineConfigTruncatesThreadsAndMapsRequestThreading(t *testing.T) {
	req := Request{Configs: Configs{
		DownloadDuration:  10,
		UploadDuration:    8,
		DownloadThreading: 16,
		UploadThreading:   6,
	}}
	params := paramsFromRequest(req)
	if params.DownloadThreads != 16 || params.UploadThreads != 6 {
		t.Fatalf("paramsFromRequest threads = %d/%d, want 16/6", params.DownloadThreads, params.UploadThreads)
	}

	clamp := func(ctx context.Context, download, upload int) (int, int) {
		if download == 0 {
			download = 2
		}
		if upload == 0 {
			upload = 3
		}
		return min(download, 8), min(upload, 4)
	}
	exec := NewEngineExecutor(EngineExecutorOptions{BackendID: "compat", Threads: clamp})
	cfg := exec.engineConfig(context.Background(), params)
	if cfg.DownloadThreads != 8 || cfg.UploadThreads != 4 {
		t.Fatalf("clamped threads = %d/%d, want 8/4", cfg.DownloadThreads, cfg.UploadThreads)
	}
	cfgDefault := exec.engineConfig(context.Background(), ExecParams{})
	if cfgDefault.DownloadThreads != 2 || cfgDefault.UploadThreads != 3 {
		t.Fatalf("default threads = %d/%d, want 2/3", cfgDefault.DownloadThreads, cfgDefault.UploadThreads)
	}

	// Without hook, hard cap engine.MaxSpeedThreads still protects engine.Config.
	plain := NewEngineExecutor(EngineExecutorOptions{BackendID: "compat"})
	cfgHardCap := plain.engineConfig(context.Background(), ExecParams{DownloadThreads: 99, UploadThreads: 50})
	if cfgHardCap.DownloadThreads != engine.MaxSpeedThreads || cfgHardCap.UploadThreads != engine.MaxSpeedThreads {
		t.Fatalf("hard-capped threads = %d/%d, want %d", cfgHardCap.DownloadThreads, cfgHardCap.UploadThreads, engine.MaxSpeedThreads)
	}
}
