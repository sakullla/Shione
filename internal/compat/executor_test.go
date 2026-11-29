package compat

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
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
	_ = server.Close()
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
	result engine.FetchResult
	err    error
}

func (p *stubProber) Fetch(ctx context.Context, path engine.NodePath, req engine.FetchRequest) (engine.FetchResult, error) {
	return p.result, p.err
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
	executor := NewEngineExecutor(EngineExecutorOptions{})
	outcome := executor.RunNode(context.Background(), TaskNode{
		NodeID:    "node-1",
		Selection: selectionForIDs(engine.ItemTCPPing),
	})
	if outcome.Failure == nil || outcome.Failure.Owner != model.OwnerBackend {
		t.Fatalf("missing path factory = %+v, want backend owner", outcome.Failure)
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
