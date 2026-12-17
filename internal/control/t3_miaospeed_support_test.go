package control

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/compat"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

func generateTestCertAndKeyPEM(t *testing.T, cn string, isCA bool) (certPEM, keyPEM string) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: cn},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		BasicConstraintsValid: true,
		IsCA:                  isCA,
	}
	if isCA {
		tmpl.KeyUsage |= x509.KeyUsageCertSign
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	certBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyBytes := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	return string(certBytes), string(keyBytes)
}

type fakeKoipyStatusApplier struct {
	fakeKoipyApplier
	revStatus     map[string]KoipyReverseStatus
	runtimeStatus RuntimeStatus
}

func (f *fakeKoipyStatusApplier) KoipyReverseStatus(id string) KoipyReverseStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	if st, ok := f.revStatus[id]; ok {
		return st
	}
	if f.reverseConn[id] {
		return KoipyReverseStatus{Connected: true, ActiveSessions: 1}
	}
	return KoipyReverseStatus{}
}

func (f *fakeKoipyStatusApplier) RuntimeStatus() RuntimeStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.runtimeStatus
}

// TestScriptSelectionChecksSlaveSupports verifies buildSelectionFrom and
// backendItemAvailability honor SlaveSupports for script.* items.
func TestScriptSelectionChecksSlaveSupports(t *testing.T) {
	ctx := context.Background()
	env := newTestEnvWith(t, func(cfg *Config) {
		cfg.AutoDispatch = false
		cfg.SlaveSupports = map[string]func(string) bool{
			"ms-noscript": func(id string) bool { return id == engine.ItemTCPPing },
			"ms-script":   func(id string) bool { return id == engine.ItemTCPPing || strings.HasPrefix(id, "script.") },
		}
	})
	env.setupUsers("alice")
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "ms-noscript", Name: "NoScript", Kind: model.BackendMiaoSpeed, State: model.BackendOnline,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "ms-script", Name: "WithScript", Kind: model.BackendMiaoSpeed, State: model.BackendOnline,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.AddScript(ctx, "root", ScriptInput{
		ID: "ms_custom", Name: "MS Custom", ItemID: "script.ms_custom",
		Format: model.ScriptFormatMiaoSpeed, Enabled: true,
		Source: `function handler() { return "OK"; }`,
	}); err != nil {
		t.Fatal(err)
	}

	// Slave without script support marks script.ms_custom unavailable.
	p1, err := env.ctrl.Preview(ctx, "alice", PreviewRequest{
		Input: yamlInput(), Items: []string{engine.ItemTCPPing, "script.ms_custom"}, Backends: []string{"ms-noscript"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(p1.Selection.Selected, "script.ms_custom") || !slices.Contains(p1.Unavailable, "script.ms_custom") {
		t.Fatalf("ms-noscript preview selected=%v unavailable=%v", p1.Selection.Selected, p1.Unavailable)
	}
	if p1.BackendItems["ms-noscript"]["script.ms_custom"] != "unavailable" {
		t.Fatalf("ms-noscript backend_items = %+v", p1.BackendItems["ms-noscript"])
	}

	// Slave with script support offers script.ms_custom as available.
	p2, err := env.ctrl.Preview(ctx, "alice", PreviewRequest{
		Input: yamlInput(), Items: []string{engine.ItemTCPPing, "script.ms_custom"}, Backends: []string{"ms-script"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(p2.Selection.Selected, "script.ms_custom") || len(p2.Unavailable) != 0 {
		t.Fatalf("ms-script preview selected=%v unavailable=%v", p2.Selection.Selected, p2.Unavailable)
	}
	if p2.BackendItems["ms-script"]["script.ms_custom"] != "available" {
		t.Fatalf("ms-script backend_items = %+v", p2.BackendItems["ms-script"])
	}
}

// TestSmartDegradationAndRequiredItems covers R3 smart per-backend projection:
// - partial unsupported items degrade to attempt=0 StatusUnsupported + per-backend notice
// - zero skipped-bandwidth budget and zero scheduler bandwidthBusy lock
// - multi-backend with one 0-executable-item backend finalizes cleanly
// - RequiredItems and 0-executable-item submissions still block with CodeItemDisabled.
func TestSmartDegradationAndRequiredItems(t *testing.T) {
	ctx := context.Background()
	env := newTestEnvWith(t, func(cfg *Config) {
		cfg.AutoDispatch = false
		cfg.SlaveSupports = map[string]func(string) bool{
			"ms-topo": func(id string) bool {
				return id == engine.ItemTCPPing || id == engine.ItemExitIP || id == engine.ItemNodeEntry
			},
		}
	})
	env.setupUsers("alice")
	setMaxBackends(t, env.ctrl, 3)

	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "ms-topo", Name: "MiaoTopo", Kind: model.BackendMiaoSpeed, State: model.BackendOnline,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "lat-only", Name: "LatOnly", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{{Purpose: engine.PurposeLatency, URL: "http://127.0.0.1:9"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "full-local", Name: "FullLocal", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{
			{Purpose: engine.PurposeLatency, URL: "http://127.0.0.1:9"},
			{Purpose: engine.PurposeDownload, URL: "http://127.0.0.1:9/dl", SizeBytes: 2048},
			{Purpose: engine.PurposeExitEcho, URL: "http://127.0.0.1:9/exit"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Direct submit with partially unsupported items (e.g. topology.entry_ip + bandwidth.download on ms-topo):
	// degrades cleanly without CodeItemDisabled, zero download budget, pre-seeded StatusUnsupported + notice.
	if err := env.ctrl.SetPersonalLimits(ctx, "root", "alice", GroupLimits{Tasks: 10, DownloadBytes: 0, UploadBytes: 0}); err != nil {
		t.Fatal(err)
	}
	st, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Direct:   true,
		Input:    yamlInput(),
		Items:    []string{engine.ItemTCPPing, engine.ItemExitIP, engine.ItemEntryIP, engine.ItemDownload},
		Backends: []string{"ms-topo"},
	})
	if err != nil {
		t.Fatalf("direct degraded submit failed: %v", err)
	}
	if err := env.ctrl.DispatchTask(ctx, st.TaskID); err != nil {
		t.Fatalf("dispatch degraded task failed: %v", err)
	}
	req, ok := env.executor("ms-topo").lastRequest()
	if !ok {
		t.Fatal("ms-topo was not dispatched")
	}
	if !slices.Contains(req.Selection.Selected, engine.ItemTCPPing) || !slices.Contains(req.Selection.Selected, engine.ItemExitIP) {
		t.Fatalf("dispatched selected missing supported items: %v", req.Selection.Selected)
	}
	if slices.Contains(req.Selection.Selected, engine.ItemEntryIP) || slices.Contains(req.Selection.Selected, engine.ItemDownload) {
		t.Fatalf("dispatched selected leaked unsupported items: %v", req.Selection.Selected)
	}
	res, err := env.ctrl.Result(ctx, "alice", st.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if res.State != model.TaskCompleted {
		t.Fatalf("degraded task state = %s, want completed", res.State)
	}
	var unsupportedCount int
	for _, m := range res.Measurements {
		if m.ItemID == engine.ItemEntryIP || m.ItemID == engine.ItemDownload {
			if m.Status != model.StatusUnsupported || m.Attempt != 0 || m.Message != "当前后端不支持此检测项" {
				t.Fatalf("unexpected unsupported placeholder: %+v", m)
			}
			unsupportedCount++
		}
	}
	if unsupportedCount != len(res.NodeOrder)*2 || len(res.NodeOrder) == 0 {
		t.Fatalf("unsupported placeholder count = %d, want %d", unsupportedCount, len(res.NodeOrder)*2)
	}
	if len(res.BackendRuns) != 1 {
		t.Fatalf("backend runs = %+v", res.BackendRuns)
	}
	var foundNotice bool
	for _, n := range res.BackendRuns[0].Notices {
		if items, ok := ParseUnsupportedItemsNotice(n); ok {
			if slices.Contains(items, engine.ItemEntryIP) && slices.Contains(items, engine.ItemDownload) {
				foundNotice = true
			}
		}
	}
	if !foundNotice {
		t.Fatalf("missing unsupported_items notice in %+v", res.BackendRuns[0].Notices)
	}
	zhNotice, enNotice := backendNoticeText(res.BackendRuns[0].Notices)
	if zhNotice == "" || enNotice == "" {
		t.Fatalf("backendNoticeText empty: zh=%q en=%q", zhNotice, enNotice)
	}

	// Verify scheduler excludes ms-topo from bandwidthBackends because download was unsupported.
	rec, err := env.ctrl.store.loadTask(st.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if bw := env.ctrl.bandwidthBackendsForTask(st.TaskID, rec.Task.Backends, rec.Task.Selection.Selected); len(bw) != 0 {
		t.Fatalf("expected zero bandwidthBackends for skipped-download task, got %v", bw)
	}

	// 2. Draft Preview -> Confirm path with partial degradation also succeeds.
	prev, err := env.ctrl.Preview(ctx, "alice", PreviewRequest{
		Input:    yamlInput(),
		Items:    []string{engine.ItemTCPPing, engine.ItemEntryIP},
		Backends: []string{"ms-topo"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(prev.Unavailable, engine.ItemEntryIP) || !slices.Contains(prev.Selection.Selected, engine.ItemTCPPing) {
		t.Fatalf("preview = selected:%v unavailable:%v", prev.Selection.Selected, prev.Unavailable)
	}
	conf, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{DraftID: prev.DraftID, Revision: prev.Revision})
	if err != nil {
		t.Fatalf("confirm degraded draft failed: %v", err)
	}
	if err := env.ctrl.DispatchTask(ctx, conf.TaskID); err != nil {
		t.Fatal(err)
	}
	confRes, err := env.ctrl.Result(ctx, "alice", conf.TaskID)
	if err != nil || confRes.State != model.TaskCompleted {
		t.Fatalf("confirmed degraded task state=%s err=%v", confRes.State, err)
	}

	// 3. Multi-backend where one backend has 0 executable items finalizes cleanly as TaskCompleted.
	stMulti, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Direct:   true,
		Input:    yamlInput(),
		Items:    []string{engine.ItemExitIP},
		Backends: []string{"full-local", "lat-only"},
	})
	if err != nil {
		t.Fatalf("multi-backend partial submit failed: %v", err)
	}
	if err := env.ctrl.DispatchTask(ctx, stMulti.TaskID); err != nil {
		t.Fatalf("multi-backend dispatch failed: %v", err)
	}
	if exec, ok := env.executors["lat-only"]; ok && exec.(*fakeExecutor).calls() != 0 {
		t.Fatalf("lat-only with 0 executable items should not be invoked, calls=%d", exec.(*fakeExecutor).calls())
	}
	multiRes, err := env.ctrl.Result(ctx, "alice", stMulti.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if multiRes.State != model.TaskCompleted {
		t.Fatalf("multi-backend task state = %s, want completed (runs=%+v)", multiRes.State, multiRes.BackendRuns)
	}
	for _, run := range multiRes.BackendRuns {
		if run.State != RunCompleted {
			t.Fatalf("backend %s run state = %s, want completed", run.BackendID, run.State)
		}
	}

	// 4. RequiredItems missing blocks with CodeItemDisabled (both direct & non-direct).
	_, err = env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Direct:        true,
		Input:         yamlInput(),
		Items:         []string{engine.ItemTCPPing, engine.ItemUpload},
		RequiredItems: []string{engine.ItemUpload},
		Backends:      []string{"ms-topo"},
	})
	var re *RequestError
	if !errors.As(err, &re) || re.Code != CodeItemDisabled {
		t.Fatalf("direct missing RequiredItems err = %v, want %s", err, CodeItemDisabled)
	}
	diag, ok := re.Details.(DirectLaunchDiagnostics)
	if !ok || !slices.Contains(diag.Unavailable, engine.ItemUpload) {
		t.Fatalf("direct RequiredItems diagnostics = %#v", re.Details)
	}

	_, err = env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input:         yamlInput(),
		Items:         []string{engine.ItemTCPPing, engine.ItemUpload},
		RequiredItems: []string{engine.ItemUpload},
		Backends:      []string{"ms-topo"},
	})
	if !IsCode(err, CodeItemDisabled) {
		t.Fatalf("non-direct missing RequiredItems err = %v, want %s", err, CodeItemDisabled)
	}

	// 5. Zero executable items blocks with CodeItemDisabled.
	_, err = env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Direct:   true,
		Input:    yamlInput(),
		Items:    []string{engine.ItemUpload, engine.ItemEntryIP},
		Backends: []string{"ms-topo"},
	})
	if !IsCode(err, CodeItemDisabled) {
		t.Fatalf("zero executable items err = %v, want %s", err, CodeItemDisabled)
	}
}

type streamingUnmeteredExecutor struct {
	mu       sync.Mutex
	caps     worker.Capabilities
	runs     map[string]*streamingRunState
	started  chan worker.ExecRequest
	canceled chan string
}

type streamingRunState struct {
	req      worker.ExecRequest
	state    worker.ExecState
	seq      int64
	ms       []model.Measurement
	canceled bool
}

func newStreamingUnmeteredExecutor(version string) *streamingUnmeteredExecutor {
	return &streamingUnmeteredExecutor{
		caps: worker.Capabilities{
			Cancellation:     true,
			Metered:          false,
			Durable:          false,
			SubscriptionDNS:  true,
			MultiThreadSpeed: true,
			Version:          version,
		},
		runs:     map[string]*streamingRunState{},
		started:  make(chan worker.ExecRequest, 8),
		canceled: make(chan string, 8),
	}
}

func (e *streamingUnmeteredExecutor) Capabilities(context.Context) (worker.Capabilities, error) {
	return e.caps, nil
}
func (e *streamingUnmeteredExecutor) Run(context.Context, worker.ExecRequest) (worker.ExecResult, error) {
	return worker.ExecResult{}, errors.New("Run() should not be called when Cancellation is true")
}
func (e *streamingUnmeteredExecutor) Start(_ context.Context, req worker.ExecRequest) (worker.ExecStatus, error) {
	e.mu.Lock()
	e.runs[req.TaskID] = &streamingRunState{req: req, state: worker.ExecRunning, seq: 1}
	e.mu.Unlock()
	e.started <- req
	return worker.ExecStatus{State: worker.ExecRunning, UpdatedAt: time.Now()}, nil
}
func (e *streamingUnmeteredExecutor) Status(_ context.Context, taskID, backendID string, attempt int) (worker.ExecStatus, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	r, ok := e.runs[taskID]
	if !ok {
		return worker.ExecStatus{State: worker.ExecUnknown}, nil
	}
	return worker.ExecStatus{
		State: r.state,
		Result: &worker.ExecResult{
			TaskID:       taskID,
			BackendID:    backendID,
			Attempt:      attempt,
			Sequence:     r.seq,
			Measurements: slices.Clone(r.ms),
		},
		UpdatedAt: time.Now(),
	}, nil
}
func (e *streamingUnmeteredExecutor) Cancel(_ context.Context, taskID, backendID string, attempt int) (worker.ExecStatus, error) {
	e.mu.Lock()
	r, ok := e.runs[taskID]
	if ok && r.state == worker.ExecRunning {
		r.canceled = true
		r.state = worker.ExecCanceled
		r.seq++
	}
	var ms []model.Measurement
	var seq int64
	if ok {
		ms = slices.Clone(r.ms)
		seq = r.seq
	}
	e.mu.Unlock()
	select {
	case e.canceled <- taskID:
	default:
	}
	return worker.ExecStatus{
		State: worker.ExecCanceled,
		Result: &worker.ExecResult{
			TaskID: taskID, BackendID: backendID, Attempt: attempt, Sequence: seq, Measurements: ms,
		},
		UpdatedAt: time.Now(),
	}, nil
}
func (e *streamingUnmeteredExecutor) pushNode(taskID string, nodeIdx int, finish bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	r := e.runs[taskID]
	if r == nil || r.state != worker.ExecRunning {
		return
	}
	node := r.req.Nodes[nodeIdx]
	for _, itemID := range r.req.Selection.Selected {
		item, _ := r.req.Selection.Item(itemID)
		r.ms = append(r.ms, model.Measurement{
			TaskID: taskID, BackendID: r.req.BackendID, NodeID: node.InstanceID, ItemID: itemID,
			Kind: item.Kind, Unit: item.Unit, Status: model.StatusSuccess, HasValue: true, Value: 25,
			TestedAt: time.Now(), Attempt: r.req.Attempt,
		})
	}
	r.seq++
	if finish {
		r.state = worker.ExecCompleted
	}
}

// TestDispatchDecouplesCancellationStreamingFromMetering verifies that an
// unmetered ManagedExecutor with Cancellation:true (like compat.SlaveClient)
// uses Start()/monitor()/Cancel() for streaming progress and immediate cancel,
// while still being rejected on strict byte-capped runs.
func TestDispatchDecouplesCancellationStreamingFromMetering(t *testing.T) {
	ctx := context.Background()
	exec := newStreamingUnmeteredExecutor("4.8.1-miao")
	env := newTestEnvWith(t, func(cfg *Config) {
		cfg.AutoDispatch = false
		cfg.SlaveSupports = map[string]func(string) bool{
			"ms-stream": func(id string) bool { return id == engine.ItemTCPPing || id == engine.ItemDownload },
		}
		cfg.ExecutorFor = func(b Backend) (worker.Executor, error) {
			if b.ID == "ms-stream" {
				return exec, nil
			}
			return &fakeExecutor{}, nil
		}
	})
	env.setupUsers("alice")
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "ms-stream", Name: "MiaoStream", Kind: model.BackendMiaoSpeed, State: model.BackendOnline,
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Streaming progress receipt lands before terminal completion.
	st, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input: yamlInput(), Items: []string{engine.ItemTCPPing}, Backends: []string{"ms-stream"},
	})
	if err != nil {
		t.Fatal(err)
	}
	evCh, unsub := env.ctrl.SubscribeTaskEvents(st.TaskID)
	defer unsub()

	done := make(chan error, 1)
	go func() { done <- env.ctrl.DispatchTask(ctx, st.TaskID) }()

	req := <-exec.started
	if len(req.Nodes) < 2 {
		t.Fatalf("expected >=2 nodes, got %d", len(req.Nodes))
	}
	// Push node 0 while task is still running.
	exec.pushNode(st.TaskID, 0, false)

	// Wait for live streaming measurement event before completing remaining nodes.
	streamSeen := false
	deadline := time.After(3 * time.Second)
	for !streamSeen {
		select {
		case ev := <-evCh:
			if ev.Type == EventTypeMeasurements {
				streamSeen = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for streaming EventTypeMeasurements before terminal result")
		}
	}

	for i := 1; i < len(req.Nodes); i++ {
		exec.pushNode(st.TaskID, i, i == len(req.Nodes)-1)
	}
	if err := <-done; err != nil {
		t.Fatalf("DispatchTask streaming error: %v", err)
	}
	res, err := env.ctrl.Result(ctx, "alice", st.TaskID)
	if err != nil || res.State != model.TaskCompleted {
		t.Fatalf("streaming task result state=%s err=%v", res.State, err)
	}

	// 2. Cancellation propagates immediately to ManagedExecutor.Cancel().
	stCancel, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input: yamlInput(), Items: []string{engine.ItemTCPPing}, Backends: []string{"ms-stream"},
	})
	if err != nil {
		t.Fatal(err)
	}
	doneCancel := make(chan error, 1)
	go func() { doneCancel <- env.ctrl.DispatchTask(ctx, stCancel.TaskID) }()
	<-exec.started

	if _, err := env.ctrl.Cancel(ctx, "alice", stCancel.TaskID); err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	select {
	case cid := <-exec.canceled:
		if cid != stCancel.TaskID {
			t.Fatalf("canceled task %q, want %q", cid, stCancel.TaskID)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for ManagedExecutor.Cancel")
	}
	if err := <-doneCancel; err != nil {
		t.Fatalf("DispatchTask after cancel err = %v", err)
	}
	afterCancel, err := env.ctrl.Status(ctx, "alice", stCancel.TaskID)
	if err != nil || afterCancel.State != model.TaskCanceled {
		t.Fatalf("canceled task state = %s err=%v", afterCancel.State, err)
	}

	// 3. Strict metered byte-cap request is still rejected for unmetered executor.
	pStrict, err := env.ctrl.Preview(ctx, "alice", PreviewRequest{
		Input:        yamlInput(),
		Items:        []string{engine.ItemDownload},
		Backends:     []string{"ms-stream"},
		PerNodeLimit: &model.PayloadBytes{DownloadBytes: 1024},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(pStrict.Restrictions) == 0 {
		t.Fatalf("expected strict metering restriction for unmetered MiaoSpeed executor, got none")
	}
}

// TestDispatchPipelineLaunchesNextBackendOnFirstCompletedNode verifies R5
// BackendModePipeline starts backend 1 as soon as backend 0 completes node 0
// (while backend 0 is still running remaining nodes), rather than waiting for
// backend 0 to finish all nodes.
func TestDispatchPipelineLaunchesNextBackendOnFirstCompletedNode(t *testing.T) {
	ctx := context.Background()
	exec0 := newStreamingUnmeteredExecutor("v1")
	exec1 := newStreamingUnmeteredExecutor("v1")
	env := newTestEnvWith(t, func(cfg *Config) {
		cfg.AutoDispatch = false
		cfg.ExecutorFor = func(b Backend) (worker.Executor, error) {
			switch b.ID {
			case "b0":
				return exec0, nil
			case "b1":
				return exec1, nil
			default:
				return &fakeExecutor{}, nil
			}
		}
	})
	env.setupUsers("alice")
	env.registerBackend("b0", model.BackendOnline)
	env.registerBackend("b1", model.BackendOnline)
	setMaxBackends(t, env.ctrl, 2)

	st, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input:    yamlInput(),
		Items:    []string{engine.ItemTCPPing},
		Backends: []string{"b0", "b1"},
		Params:   &Params{BackendMode: model.BackendModePipeline},
	})
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() { done <- env.ctrl.DispatchTask(ctx, st.TaskID) }()

	req0 := <-exec0.started
	// b1 must NOT start before b0 reports its first completed node.
	select {
	case <-exec1.started:
		t.Fatal("b1 started before b0 completed any node")
	case <-time.After(250 * time.Millisecond):
	}

	// b0 completes node 0 (still running nodes 1..N-1).
	exec0.pushNode(st.TaskID, 0, false)

	// b1 must start promptly while b0 is STILL running!
	var req1 worker.ExecRequest
	select {
	case req1 = <-exec1.started:
	case <-time.After(3 * time.Second):
		t.Fatal("b1 did not launch after b0 completed first node")
	}

	// Complete both backends concurrently.
	for i := 1; i < len(req0.Nodes); i++ {
		exec0.pushNode(st.TaskID, i, i == len(req0.Nodes)-1)
	}
	for i := 0; i < len(req1.Nodes); i++ {
		exec1.pushNode(st.TaskID, i, i == len(req1.Nodes)-1)
	}
	if err := <-done; err != nil {
		t.Fatalf("pipeline DispatchTask failed: %v", err)
	}
	res, err := env.ctrl.Result(ctx, "alice", st.TaskID)
	if err != nil || res.State != model.TaskCompleted {
		t.Fatalf("pipeline result state=%s err=%v", res.State, err)
	}
}

type versionProbeExecutor struct {
	version string
	fail    atomic.Bool
	probed  atomic.Int32
}

func (v *versionProbeExecutor) Run(context.Context, worker.ExecRequest) (worker.ExecResult, error) {
	return worker.ExecResult{}, nil
}
func (v *versionProbeExecutor) Status(context.Context, string, string, int) (worker.ExecStatus, error) {
	return worker.ExecStatus{State: worker.ExecUnknown}, nil
}
func (v *versionProbeExecutor) ProbeVersion(context.Context) (string, error) {
	v.probed.Add(1)
	if v.fail.Load() {
		return "", errors.New("busy session timeout")
	}
	return v.version, nil
}

// TestReverseAndForwardMiaoSpeedVersionProbing verifies ProbeBackend and
// CheckBackends(..., probeNow=true) probe both forward and connected reverse
// MiaoSpeed slaves, persist MiaoSpeedVersion & ProbeLatencyMS, skip
// disconnected reverse slaves in CheckBackends, and avoid flipping a connected
// reverse slave offline on transient busy timeout.
func TestReverseAndForwardMiaoSpeedVersionProbing(t *testing.T) {
	ctx := context.Background()
	fwdExec := &versionProbeExecutor{version: "4.8.2-fwd"}
	revOnlineExec := &versionProbeExecutor{version: "4.8.9-rev"}
	revOfflineExec := &versionProbeExecutor{version: "4.8.0-off"}

	env := newTestEnvWith(t, func(cfg *Config) {
		cfg.AutoDispatch = false
		cfg.ExecutorFor = func(b Backend) (worker.Executor, error) {
			switch b.ID {
			case "ms-fwd":
				return fwdExec, nil
			case "ms-rev-on":
				return revOnlineExec, nil
			case "ms-rev-off":
				return revOfflineExec, nil
			default:
				return &fakeExecutor{}, nil
			}
		}
	})
	env.setupUsers("alice")

	applier := &fakeKoipyStatusApplier{
		fakeKoipyApplier: fakeKoipyApplier{
			reverseConn: map[string]bool{"ms-rev-on": true, "ms-rev-off": false},
			reverseH:    map[string]http.Handler{},
		},
		revStatus: map[string]KoipyReverseStatus{
			"ms-rev-on": {Connected: true, ControlConnected: true, ActiveSessions: 3},
		},
	}
	env.ctrl.SetSettingsApplier(applier)

	if _, err := env.ctrl.SaveKoipySlave(ctx, "root", KoipySlaveSpec{
		ID: "ms-fwd", Name: "Forward MS", Mode: KoipyModeForward, Address: "127.0.0.1:8765", Token: "tok-f", APIVersion: 3,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.SaveKoipySlave(ctx, "root", KoipySlaveSpec{
		ID: "ms-rev-on", Name: "Reverse Online", Mode: KoipyModeReverse, Token: "tok-r1", APIVersion: 3,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.SaveKoipySlave(ctx, "root", KoipySlaveSpec{
		ID: "ms-rev-off", Name: "Reverse Offline", Mode: KoipyModeReverse, Token: "tok-r2", APIVersion: 3,
	}); err != nil {
		t.Fatal(err)
	}

	// CheckBackends with probeNow=true probes forward + connected reverse, skips disconnected reverse.
	checkRes, err := env.ctrl.CheckBackends(ctx, "alice", "", BackendCheckFilter{}, true)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]BackendCheckItem{}
	for _, item := range checkRes.Backends {
		byID[item.ID] = item
	}
	if byID["ms-fwd"].Version != "4.8.2-fwd" || byID["ms-fwd"].LatencyMS < 1 || byID["ms-fwd"].State != model.BackendOnline {
		t.Fatalf("ms-fwd check = %+v", byID["ms-fwd"])
	}
	if byID["ms-rev-on"].Version != "4.8.9-rev" || byID["ms-rev-on"].LatencyMS < 1 || byID["ms-rev-on"].State != model.BackendOnline {
		t.Fatalf("ms-rev-on check = %+v", byID["ms-rev-on"])
	}
	if revOfflineExec.probed.Load() != 0 {
		t.Fatalf("disconnected reverse slave should not be probed by CheckBackends, probed=%d", revOfflineExec.probed.Load())
	}

	// Manual ProbeBackend on connected reverse slave when busy/failing reports error WITHOUT flipping offline.
	revOnlineExec.fail.Store(true)
	probeRes, err := env.ctrl.ProbeBackend(ctx, "root", "ms-rev-on")
	if err != nil {
		t.Fatal(err)
	}
	if probeRes.Error == "" || probeRes.State != model.BackendOnline {
		t.Fatalf("busy connected reverse ProbeBackend = %+v, want error + stay online", probeRes)
	}
	storedRev, _ := env.ctrl.store.loadBackend("ms-rev-on")
	if storedRev.State != model.BackendOnline || storedRev.Version != "4.8.9-rev" {
		t.Fatalf("stored connected reverse after busy timeout = %+v", storedRev)
	}

	// Manual ProbeBackend on forward slave persists version.
	fwdExec.version = "4.9.0-fwd"
	fwdProbe, err := env.ctrl.ProbeBackend(ctx, "root", "ms-fwd")
	if err != nil || fwdProbe.Version != "4.9.0-fwd" || fwdProbe.Error != "" {
		t.Fatalf("manual forward ProbeBackend = %+v err=%v", fwdProbe, err)
	}
}

// TestMiaoSpeedOverridesAndMultiTargetCaps verifies speedConfigurable returns
// true for MiaoSpeed, saveKoipySlave preserves SpeedLimits & MaxConcurrentNodes,
// and materialize computes max byte cap across multi-target / DYNAMIC:ALL pools.
func TestMiaoSpeedOverridesAndMultiTargetCaps(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")

	applier := &fakeKoipyStatusApplier{
		fakeKoipyApplier: fakeKoipyApplier{reverseConn: map[string]bool{}, reverseH: map[string]http.Handler{}},
	}
	env.ctrl.SetSettingsApplier(applier)

	// Save Koipy slave with SpeedLimits & MaxConcurrentNodes.
	detail, err := env.ctrl.SaveKoipySlave(ctx, "root", KoipySlaveSpec{
		ID:                 "ms-speed",
		Name:               "MS Speed",
		Mode:               KoipyModeForward,
		Address:            "127.0.0.1:8766",
		Token:              "tok-speed",
		APIVersion:         3,
		MaxConcurrentNodes: 4,
		SpeedLimits: &SpeedLimits{
			DefaultDownloadSeconds: 8,
			MaxDownloadSeconds:     12,
			DefaultDownloadThreads: 2,
			MaxDownloadThreads:     4,
		},
		Option: compat.Configs{
			ApiVersion:  3,
			DownloadURL: "DYNAMIC:ALL",
			PingAddress: "https://www.gstatic.com/generate_204",
		},
		SpeedFiles: []string{"https://dl1.example/10mb", "https://dl2.example/20mb"},
	})
	if err != nil {
		t.Fatalf("SaveKoipySlave failed: %v", err)
	}
	if !detail.SpeedConfigurable || detail.MaxConcurrentNodes != 4 || detail.MaxDownloadSeconds != 12 || detail.DefaultDownloadSeconds != 8 {
		t.Fatalf("detail = %+v", detail)
	}

	// Updating Koipy slave WITHOUT re-sending SpeedLimits or MaxConcurrentNodes preserves both!
	detail2, err := env.ctrl.SaveKoipySlave(ctx, "root", KoipySlaveSpec{
		ID:         "ms-speed",
		Name:       "MS Speed Renamed",
		Mode:       KoipyModeForward,
		Address:    "127.0.0.1:8766",
		APIVersion: 3,
		Option:     detail.Koipy.Option,
	})
	if err != nil {
		t.Fatalf("second SaveKoipySlave failed: %v", err)
	}
	if detail2.MaxConcurrentNodes != 4 || detail2.MaxDownloadSeconds != 12 || detail2.DefaultDownloadSeconds != 8 {
		t.Fatalf("update clobbered SpeedLimits/MaxConcurrentNodes: %+v", detail2)
	}

	// Over-limit task duration against MiaoSpeed backend is rejected.
	if _, err := env.ctrl.Preview(ctx, "alice", PreviewRequest{
		Input: yamlInput(), Items: []string{engine.ItemTCPPing}, Backends: []string{"ms-speed"},
		Params: &Params{DownloadSeconds: 20},
	}); !IsCode(err, CodeInvalid) {
		t.Fatalf("over-limit preview against MiaoSpeed err = %v, want %s", err, CodeInvalid)
	}

	// Preview exposes BackendSpeed for MiaoSpeed backend.
	prev, err := env.ctrl.Preview(ctx, "alice", PreviewRequest{
		Input: yamlInput(), Items: []string{engine.ItemTCPPing}, Backends: []string{"ms-speed"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := prev.BackendSpeed["ms-speed"]; got.DefaultDownloadSeconds != 8 || got.MaxDownloadSeconds != 12 {
		t.Fatalf("MiaoSpeed BackendSpeed = %+v", got)
	}

	// Multi-target download pool takes conservative maximum SizeBytes.
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "multi-dl", Name: "MultiDL", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{
			{Purpose: engine.PurposeDownload, URL: "https://dl1.example/a", SizeBytes: 1024},
			{Purpose: engine.PurposeDownload, URL: "https://dl2.example/b", SizeBytes: 4096},
		},
	}); err != nil {
		t.Fatal(err)
	}
	pMulti, err := env.ctrl.Preview(ctx, "alice", PreviewRequest{
		Input: yamlInput(), Items: []string{engine.ItemDownload}, Backends: []string{"multi-dl"},
	})
	if err != nil {
		t.Fatal(err)
	}
	wantDL := int64(len(pMulti.Nodes)) * 4096
	if pMulti.Estimate.DownloadBytes != wantDL {
		t.Fatalf("multi-target download estimate = %d, want %d", pMulti.Estimate.DownloadBytes, wantDL)
	}
}

// TestExpandedKoipyScriptAndCompatPersistenceAndMasking covers Pillar D:
// - Koipy invoker, masked proxy, speed_files, masked CA/mTLS PEM, active_sessions
// - Script format CRUD + validation + legacy SQLite row compatibility
// - CompatSettings max_concurrent_nodes + reverse_targets CRUD + secret masking + RuntimeStatus.CompatReverse
func TestExpandedKoipyScriptAndCompatPersistenceAndMasking(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")

	caPEM, _ := generateTestCertAndKeyPEM(t, "test-ca", true)
	certPEM, keyPEM := generateTestCertAndKeyPEM(t, "test-client", false)

	now := time.Now().UTC().Truncate(time.Second)
	applier := &fakeKoipyStatusApplier{
		fakeKoipyApplier: fakeKoipyApplier{
			reverseConn: map[string]bool{"rev-pool": true},
			reverseH:    map[string]http.Handler{},
		},
		revStatus: map[string]KoipyReverseStatus{
			"rev-pool": {Connected: true, ControlConnected: true, ActiveSessions: 4},
		},
		runtimeStatus: RuntimeStatus{
			CompatRunning: true,
			CompatURL:     "wss://127.0.0.1:8443/ws",
			CompatReverse: []compat.ReverseClientStatus{{
				ID:               "upstream-1",
				URL:              "wss://koipy.example/rev",
				Connected:        true,
				ControlConnected: true,
				ActiveSessions:   2,
				PoolTarget:       2,
				LastConnectedAt:  &now,
			}},
		},
	}
	env.ctrl.SetSettingsApplier(applier)

	// 1. Koipy slave with invoker, authenticated HTTP proxy, speed_files, CA+mTLS PEM.
	fwdDetail, err := env.ctrl.SaveKoipySlave(ctx, "root", KoipySlaveSpec{
		ID:         "fwd-full",
		Name:       "Forward Full",
		Mode:       KoipyModeForward,
		Address:    "10.0.0.10:8765",
		Path:       "/ms",
		Token:      "secret-ms-token-1234",
		Invoker:    "99887766",
		Proxy:      "http://proxyuser:supersecretpass@127.0.0.1:7890",
		SpeedFiles: []string{"https://s1.example/10m", "https://s2.example/20m", "https://s1.example/10m"},
		TLS:        true,
		MTLS:       true,
		CAPEM:      caPEM,
		CertPEM:    certPEM,
		KeyPEM:     keyPEM,
		APIVersion: 3,
		Option:     compat.Configs{ApiVersion: 3, DownloadURL: "DYNAMIC:ALL", PingAddress: "https://www.gstatic.com/generate_204"},
	})
	if err != nil {
		t.Fatalf("SaveKoipySlave fwd-full failed: %v", err)
	}
	rawFwd, _ := json.Marshal(fwdDetail)
	for _, secret := range []string{"secret-ms-token-1234", "supersecretpass", "BEGIN CERTIFICATE", "BEGIN EC PRIVATE KEY"} {
		if strings.Contains(string(rawFwd), secret) {
			t.Fatalf("KoipySlaveView leaked secret %q: %s", secret, rawFwd)
		}
	}
	if fwdDetail.Koipy.Invoker != "99887766" || !fwdDetail.Koipy.HasProxy || fwdDetail.Koipy.ProxyHint != "http://***@127.0.0.1:7890" ||
		len(fwdDetail.Koipy.SpeedFiles) != 2 || !fwdDetail.Koipy.MTLS || !fwdDetail.Koipy.HasCA || !fwdDetail.Koipy.HasClientCert || !fwdDetail.Koipy.HasClientKey {
		t.Fatalf("unexpected KoipySlaveView: %+v", fwdDetail.Koipy)
	}

	// Update omitting proxy/certs preserves them; ClearProxy clears proxy.
	fwdUpdated, err := env.ctrl.SaveKoipySlave(ctx, "root", KoipySlaveSpec{
		ID: "fwd-full", Name: "Forward Full", Mode: KoipyModeForward, Address: "10.0.0.10:8765",
		Path: "/ms", Invoker: "99887766", ClearProxy: true, TLS: true, MTLS: true, APIVersion: 3,
		Option: fwdDetail.Koipy.Option,
	})
	if err != nil {
		t.Fatalf("update fwd-full failed: %v", err)
	}
	if fwdUpdated.Koipy.HasProxy || !fwdUpdated.Koipy.HasCA || !fwdUpdated.Koipy.HasClientCert || !fwdUpdated.Koipy.HasClientKey {
		t.Fatalf("after ClearProxy expected HasProxy=false and certs preserved: %+v", fwdUpdated.Koipy)
	}

	// Reverse Koipy slave exposes ActiveSessions & ControlConnected in AdminBackends.
	if _, err := env.ctrl.SaveKoipySlave(ctx, "root", KoipySlaveSpec{
		ID: "rev-pool", Name: "Rev Pool", Mode: KoipyModeReverse, Token: "rev-tok", PoolSize: 4, APIVersion: 3,
	}); err != nil {
		t.Fatal(err)
	}
	backends, err := env.ctrl.AdminBackends(ctx, "root")
	if err != nil {
		t.Fatal(err)
	}
	foundRev := false
	for _, b := range backends {
		if b.ID == "rev-pool" && b.Koipy != nil {
			foundRev = true
			if !b.Koipy.Connected || !b.Koipy.ControlConnected || b.Koipy.ActiveSessions != 4 || b.Koipy.PoolSize != 4 {
				t.Fatalf("rev-pool AdminBackends koipy = %+v", b.Koipy)
			}
		}
	}
	if !foundRev {
		t.Fatal("rev-pool missing from AdminBackends")
	}

	// 2. Script Format CRUD & invalid format rejection & legacy SQLite row compatibility.
	if _, err := env.ctrl.AddScript(ctx, "root", ScriptInput{
		ID: "bad_fmt", ItemID: "script.bad_fmt", Format: "python", Source: "x",
	}); !IsCode(err, CodeInvalid) {
		t.Fatalf("invalid script format err = %v, want %s", err, CodeInvalid)
	}
	sc, err := env.ctrl.AddScript(ctx, "root", ScriptInput{
		ID: "miao_js", Name: "Miao JS", ItemID: "script.miao_js", Format: "miaospeed", Enabled: true,
		Code: `function handler() { return { text: "解锁", background: "#00ff00" }; }`,
	})
	if err != nil || sc.Format != model.ScriptFormatMiaoSpeed {
		t.Fatalf("AddScript = %+v err=%v", sc, err)
	}
	shioneFmt := "shione"
	updatedSc, err := env.ctrl.UpdateScript(ctx, "root", "miao_js", ScriptUpdateInput{Format: &shioneFmt})
	if err != nil || updatedSc.Format != model.ScriptFormatShione {
		t.Fatalf("UpdateScript format = %+v err=%v", updatedSc, err)
	}
	// Legacy SQLite row without "format" key loads cleanly with Format == "".
	if _, err := env.ctrl.store.db.Exec(`INSERT INTO scripts(id,data,source,updated_at) VALUES(?,?,?,?)`,
		"legacy_sc", `{"id":"legacy_sc","name":"Legacy","kind":"custom","enabled":true,"item_id":"script.legacy"}`,
		`function Export() { return "ok"; }`, time.Now().UnixNano()); err != nil {
		t.Fatal(err)
	}
	legDetail, err := env.ctrl.ScriptDetail(ctx, "root", "legacy_sc")
	if err != nil || legDetail.Format != "" {
		t.Fatalf("legacy script load = %+v err=%v", legDetail, err)
	}

	// 3. CompatSettings outbound reverse_targets + masking + RuntimeStatus.CompatReverse + legacy row compatibility.
	if _, err := env.ctrl.store.db.Exec(`INSERT INTO system_settings(key,value,updated_at) VALUES(?,?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`,
		"compat", `{"enabled":true,"listen":"127.0.0.1:8443","path":"/ws","token":"legacy-compat-tok","upload_enabled":true}`,
		time.Now().UnixNano()); err != nil {
		t.Fatal(err)
	}
	legacySettings, err := env.ctrl.AdminSettings(ctx, "root")
	if err != nil || !legacySettings.Compat.Enabled || !legacySettings.Compat.HasToken || legacySettings.Compat.Token != "" {
		t.Fatalf("legacy compat AdminSettings = %+v err=%v", legacySettings.Compat, err)
	}
	if len(legacySettings.Runtime.CompatReverse) != 1 || legacySettings.Runtime.CompatReverse[0].ActiveSessions != 2 {
		t.Fatalf("RuntimeStatus.CompatReverse = %+v", legacySettings.Runtime.CompatReverse)
	}

	savedCompat, err := env.ctrl.SaveCompat(ctx, "root", CompatSettings{
		Enabled:            true,
		Listen:             "127.0.0.1:8443",
		Path:               "/ws",
		MaxConcurrentNodes: 6,
		ReverseTargets: []CompatReverseTarget{{
			ID:                 "koipy-up",
			URL:                "wss://koipy.example/reverse/node1",
			Token:              "rev-secret-token-9999",
			BuildToken:         "rev-build-secret-8888",
			CAPEM:              caPEM,
			UploadEnabled:      true,
			MaxConcurrentNodes: 3,
			PoolSize:           2,
			Enabled:            true,
		}},
	})
	if err != nil {
		t.Fatalf("SaveCompat with reverse_targets failed: %v", err)
	}
	rawCompat, _ := json.Marshal(savedCompat)
	for _, secret := range []string{"legacy-compat-tok", "rev-secret-token-9999", "rev-build-secret-8888", "BEGIN CERTIFICATE"} {
		if strings.Contains(string(rawCompat), secret) {
			t.Fatalf("SaveCompat leaked secret %q: %s", secret, rawCompat)
		}
	}
	if savedCompat.MaxConcurrentNodes != 6 || len(savedCompat.ReverseTargets) != 1 ||
		!savedCompat.ReverseTargets[0].HasToken || !savedCompat.ReverseTargets[0].HasBuildToken || !savedCompat.ReverseTargets[0].HasCA {
		t.Fatalf("unexpected savedCompat: %+v", savedCompat)
	}

	// Re-saving without re-sending reverse target token preserves stored secrets.
	savedCompat2, err := env.ctrl.SaveCompat(ctx, "root", CompatSettings{
		Enabled:            true,
		Listen:             "127.0.0.1:8443",
		Path:               "/ws",
		MaxConcurrentNodes: 6,
		ReverseTargets: []CompatReverseTarget{{
			ID:        "koipy-up",
			URL:       "wss://koipy.example/reverse/node1",
			ClearCA:   true,
			PoolSize:  4,
			Enabled:   true,
		}},
	})
	if err != nil {
		t.Fatalf("SaveCompat preserve secrets failed: %v", err)
	}
	if !savedCompat2.ReverseTargets[0].HasToken || !savedCompat2.ReverseTargets[0].HasBuildToken || savedCompat2.ReverseTargets[0].HasCA || savedCompat2.ReverseTargets[0].PoolSize != 4 {
		t.Fatalf("unexpected savedCompat2: %+v", savedCompat2.ReverseTargets[0])
	}

	// Invalid reverse URL and duplicate ID rejected.
	if _, err := env.ctrl.SaveCompat(ctx, "root", CompatSettings{
		ReverseTargets: []CompatReverseTarget{{ID: "bad-url", URL: "http://not-ws.example", Token: "t", Enabled: true}},
	}); !IsCode(err, CodeInvalid) {
		t.Fatalf("invalid reverse URL err = %v, want %s", err, CodeInvalid)
	}
	if _, err := env.ctrl.SaveCompat(ctx, "root", CompatSettings{
		ReverseTargets: []CompatReverseTarget{
			{ID: "dup", URL: "wss://a.example/ws", Token: "t1", Enabled: true},
			{ID: "dup", URL: "wss://b.example/ws", Token: "t2", Enabled: true},
		},
	}); !IsCode(err, CodeInvalid) {
		t.Fatalf("duplicate reverse target ID err = %v, want %s", err, CodeInvalid)
	}

	// AdminSettings HTTP endpoint also masks Compat ReverseTargets and returns CompatReverse runtime status.
	srv := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer srv.Close()
	code, body := apiDo(t, srv.URL, http.MethodGet, "/v1/admin/settings", "root", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /v1/admin/settings = %d %s", code, body)
	}
	if strings.Contains(string(body), "rev-secret-token-9999") || strings.Contains(string(body), "rev-build-secret-8888") {
		t.Fatalf("AdminSettings leaked reverse secrets: %s", body)
	}
	if !strings.Contains(string(body), `"compat_reverse"`) || !strings.Contains(string(body), `"reverse_targets"`) {
		t.Fatalf("AdminSettings missing compat_reverse or reverse_targets: %s", body)
	}
}

// TestMiaoSpeedPreservesSlaveOptionDefaultsAndLatencySamples verifies Finding 1:
// unspecified speed and latency parameters fall back to the MiaoSpeed slave's
// configured option (or 0 to defer to MiaoSpeed's native default) instead of
// being overwritten with Shione's hardcoded 15s / 1 thread / 3 samples, while
// explicit overrides and admin Max* limits are still honored.
func TestMiaoSpeedPreservesSlaveOptionDefaultsAndLatencySamples(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	setMaxBackends(t, env.ctrl, 3)

	applier := &fakeKoipyStatusApplier{
		fakeKoipyApplier: fakeKoipyApplier{reverseConn: map[string]bool{}, reverseH: map[string]http.Handler{}},
	}
	env.ctrl.SetSettingsApplier(applier)

	// Slave 1: explicit koipy Option defaults, no SpeedLimits overrides.
	if _, err := env.ctrl.SaveKoipySlave(ctx, "root", KoipySlaveSpec{
		ID: "ms-custom-opt", Name: "CustomOpt", Mode: KoipyModeForward,
		Address: "127.0.0.1:8771", Token: "tok-1", APIVersion: 3,
		Option: compat.Configs{
			ApiVersion:        3,
			DownloadURL:       "https://dl.example/file",
			UploadURL:         "https://ul.example/file",
			PingAddress:       "https://www.gstatic.com/generate_204",
			DownloadDuration:  9,
			UploadDuration:    7,
			DownloadThreading: 3,
			UploadThreading:   2,
			PingAverageOver:   5,
		},
	}); err != nil {
		t.Fatal(err)
	}
	// Slave 2: zero Option defaults (defer to MiaoSpeed binary defaults).
	if _, err := env.ctrl.SaveKoipySlave(ctx, "root", KoipySlaveSpec{
		ID: "ms-native-opt", Name: "NativeOpt", Mode: KoipyModeForward,
		Address: "127.0.0.1:8772", Token: "tok-2", APIVersion: 3,
		Option: compat.Configs{
			ApiVersion:  3,
			DownloadURL: "https://dl.example/file",
			PingAddress: "https://www.gstatic.com/generate_204",
		},
	}); err != nil {
		t.Fatal(err)
	}
	// Bring both online for dispatch.
	for _, id := range []string{"ms-custom-opt", "ms-native-opt"} {
		if _, err := env.ctrl.Heartbeat(ctx, "root", id, model.BackendOnline, nil); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Unspecified params: ms-custom-opt resolves its Option defaults & LatencySamples=0;
	// ms-native-opt receives 0 across all speed/latency fields (never hardcoded 15/1/3).
	st1, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input:    yamlInput(),
		Items:    []string{engine.ItemTCPPing, engine.ItemDownload},
		Backends: []string{"ms-custom-opt", "ms-native-opt"},
	})
	if err != nil {
		t.Fatalf("submit unspecified params failed: %v", err)
	}
	if err := env.ctrl.DispatchTask(ctx, st1.TaskID); err != nil {
		t.Fatalf("dispatch unspecified params failed: %v", err)
	}
	reqCustom, ok := env.executor("ms-custom-opt").lastRequest()
	if !ok {
		t.Fatal("ms-custom-opt was not dispatched")
	}
	if reqCustom.Params.DownloadSeconds != 9 || reqCustom.Params.UploadSeconds != 7 ||
		reqCustom.Params.DownloadThreads != 3 || reqCustom.Params.UploadThreads != 2 ||
		reqCustom.Params.LatencySamples != 0 {
		t.Fatalf("ms-custom-opt unspecified params = %+v, want 9s/7s/3t/2t/0 samples", reqCustom.Params)
	}
	reqNative, ok := env.executor("ms-native-opt").lastRequest()
	if !ok {
		t.Fatal("ms-native-opt was not dispatched")
	}
	if reqNative.Params.DownloadSeconds != 0 || reqNative.Params.UploadSeconds != 0 ||
		reqNative.Params.DownloadThreads != 0 || reqNative.Params.UploadThreads != 0 ||
		reqNative.Params.LatencySamples != 0 {
		t.Fatalf("ms-native-opt unspecified params = %+v, want all zero to preserve slave defaults", reqNative.Params)
	}

	// 2. Explicit task overrides are forwarded verbatim.
	st2, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input:    yamlInput(),
		Items:    []string{engine.ItemTCPPing, engine.ItemDownload},
		Backends: []string{"ms-custom-opt"},
		Params:   &Params{DownloadSeconds: 6, DownloadThreads: 2, LatencySamples: 4},
	})
	if err != nil {
		t.Fatalf("submit explicit params failed: %v", err)
	}
	if err := env.ctrl.DispatchTask(ctx, st2.TaskID); err != nil {
		t.Fatal(err)
	}
	reqOverride, ok := env.executor("ms-custom-opt").lastRequest()
	if !ok {
		t.Fatal("ms-custom-opt was not dispatched on explicit override")
	}
	if reqOverride.Params.DownloadSeconds != 6 || reqOverride.Params.DownloadThreads != 2 || reqOverride.Params.LatencySamples != 4 {
		t.Fatalf("ms-custom-opt explicit override params = %+v, want 6s/2t/4 samples", reqOverride.Params)
	}

	// 3. Admin MaxDownloadSeconds clamps slave Option default (9s -> 8s) and rejects > 8s.
	if _, err := env.ctrl.SaveKoipySlave(ctx, "root", KoipySlaveSpec{
		ID: "ms-custom-opt", Name: "CustomOpt", Mode: KoipyModeForward,
		Address: "127.0.0.1:8771", APIVersion: 3,
		SpeedLimits: &SpeedLimits{MaxDownloadSeconds: 8},
		Option: compat.Configs{
			ApiVersion: 3, DownloadURL: "https://dl.example/file", PingAddress: "https://www.gstatic.com/generate_204",
			DownloadDuration: 9, DownloadThreading: 3, PingAverageOver: 5,
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.Heartbeat(ctx, "root", "ms-custom-opt", model.BackendOnline, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.Preview(ctx, "alice", PreviewRequest{
		Input: yamlInput(), Items: []string{engine.ItemDownload}, Backends: []string{"ms-custom-opt"},
		Params: &Params{DownloadSeconds: 10},
	}); !IsCode(err, CodeInvalid) {
		t.Fatalf("over-limit download duration err = %v, want %s", err, CodeInvalid)
	}
	st3, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input: yamlInput(), Items: []string{engine.ItemDownload}, Backends: []string{"ms-custom-opt"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.DispatchTask(ctx, st3.TaskID); err != nil {
		t.Fatal(err)
	}
	reqClamped, _ := env.executor("ms-custom-opt").lastRequest()
	if reqClamped.Params.DownloadSeconds != 8 {
		t.Fatalf("clamped download duration = %d, want 8", reqClamped.Params.DownloadSeconds)
	}
}

type managedStaticWithLiveProbeExecutor struct {
	capsVersion  string
	probeVersion string
	failProbe    atomic.Bool
	capsCalls    atomic.Int32
	probeCalls   atomic.Int32
}

func (e *managedStaticWithLiveProbeExecutor) Capabilities(context.Context) (worker.Capabilities, error) {
	e.capsCalls.Add(1)
	return worker.Capabilities{
		Cancellation:     true,
		Metered:          false,
		Durable:          false,
		SubscriptionDNS:  true,
		MultiThreadSpeed: true,
		Version:          e.capsVersion,
	}, nil
}
func (e *managedStaticWithLiveProbeExecutor) ProbeVersion(context.Context) (string, error) {
	e.probeCalls.Add(1)
	if e.failProbe.Load() {
		return "", errors.New("slave unreachable")
	}
	return e.probeVersion, nil
}
func (e *managedStaticWithLiveProbeExecutor) Run(ctx context.Context, req worker.ExecRequest) (worker.ExecResult, error) {
	return defaultSuccessResult(req), nil
}
func (e *managedStaticWithLiveProbeExecutor) Start(ctx context.Context, req worker.ExecRequest) (worker.ExecStatus, error) {
	res := defaultSuccessResult(req)
	return worker.ExecStatus{State: worker.ExecCompleted, Result: &res, UpdatedAt: time.Now()}, nil
}
func (e *managedStaticWithLiveProbeExecutor) Status(context.Context, string, string, int) (worker.ExecStatus, error) {
	return worker.ExecStatus{State: worker.ExecUnknown}, nil
}
func (e *managedStaticWithLiveProbeExecutor) Cancel(context.Context, string, string, int) (worker.ExecStatus, error) {
	return worker.ExecStatus{State: worker.ExecCanceled}, nil
}

// TestBackgroundHealthProbeAndExplicitMiaoSpeedProbeVersion verifies Findings 2 & 3:
// - ProbeForwardBackendsOnce (background patrol) probes BOTH forward and connected
//   reverse MiaoSpeed slaves (skipping disconnected reverse slaves)
// - ProbeBackend / ProbeForwardBackendsOnce / CheckBackends call ProbeVersion
//   explicitly even when the executor implements ManagedExecutor with static Capabilities()
// - Preview / DispatchTask use static Capabilities() and never call ProbeVersion().
func TestBackgroundHealthProbeAndExplicitMiaoSpeedProbeVersion(t *testing.T) {
	ctx := context.Background()
	fwdExec := &managedStaticWithLiveProbeExecutor{capsVersion: "stale-fwd", probeVersion: "4.9.1-fwd"}
	revOnExec := &managedStaticWithLiveProbeExecutor{capsVersion: "stale-rev", probeVersion: "4.9.2-rev"}
	revOffExec := &managedStaticWithLiveProbeExecutor{capsVersion: "stale-off", probeVersion: "4.9.0-off"}

	env := newTestEnvWith(t, func(cfg *Config) {
		cfg.AutoDispatch = false
		cfg.ExecutorFor = func(b Backend) (worker.Executor, error) {
			switch b.ID {
			case "ms-fwd-p":
				return fwdExec, nil
			case "ms-rev-on-p":
				return revOnExec, nil
			case "ms-rev-off-p":
				return revOffExec, nil
			default:
				return &fakeExecutor{}, nil
			}
		}
	})
	env.setupUsers("alice")

	applier := &fakeKoipyStatusApplier{
		fakeKoipyApplier: fakeKoipyApplier{
			reverseConn: map[string]bool{"ms-rev-on-p": true, "ms-rev-off-p": false},
			reverseH:    map[string]http.Handler{},
		},
		revStatus: map[string]KoipyReverseStatus{
			"ms-rev-on-p": {Connected: true, ControlConnected: true, ActiveSessions: 1},
		},
	}
	env.ctrl.SetSettingsApplier(applier)

	for _, spec := range []KoipySlaveSpec{
		{ID: "ms-fwd-p", Name: "FwdP", Mode: KoipyModeForward, Address: "127.0.0.1:8781", Token: "t1", APIVersion: 3,
			Option: compat.Configs{ApiVersion: 3, DownloadURL: "https://dl.example/a", PingAddress: "https://www.gstatic.com/generate_204"}},
		{ID: "ms-rev-on-p", Name: "RevOnP", Mode: KoipyModeReverse, Token: "t2", APIVersion: 3,
			Option: compat.Configs{ApiVersion: 3, DownloadURL: "https://dl.example/a", PingAddress: "https://www.gstatic.com/generate_204"}},
		{ID: "ms-rev-off-p", Name: "RevOffP", Mode: KoipyModeReverse, Token: "t3", APIVersion: 3,
			Option: compat.Configs{ApiVersion: 3, PingAddress: "https://www.gstatic.com/generate_204"}},
	} {
		if _, err := env.ctrl.SaveKoipySlave(ctx, "root", spec); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Preview + Submit + DispatchTask on ms-rev-on-p MUST use static Capabilities()
	// and NEVER invoke ProbeVersion (0 reverse sessions burned).
	st, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input: yamlInput(), Items: []string{engine.ItemDownload}, Backends: []string{"ms-rev-on-p"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.DispatchTask(ctx, st.TaskID); err != nil {
		t.Fatal(err)
	}
	if revOnExec.probeCalls.Load() != 0 {
		t.Fatalf("Preview/DispatchTask must not call ProbeVersion, got %d calls", revOnExec.probeCalls.Load())
	}
	if revOnExec.capsCalls.Load() == 0 {
		t.Fatal("expected static Capabilities() to be called during preview/dispatch")
	}

	// 2. Background patrol (ProbeForwardBackendsOnce) probes BOTH forward and
	// connected reverse MiaoSpeed slaves via ProbeVersion and skips disconnected reverse.
	env.ctrl.ProbeForwardBackendsOnce(ctx)
	if fwdExec.probeCalls.Load() != 1 || revOnExec.probeCalls.Load() != 1 || revOffExec.probeCalls.Load() != 0 {
		t.Fatalf("patrol probeCalls fwd=%d revOn=%d revOff=%d, want 1/1/0",
			fwdExec.probeCalls.Load(), revOnExec.probeCalls.Load(), revOffExec.probeCalls.Load())
	}
	bFwd, _ := env.ctrl.store.loadBackend("ms-fwd-p")
	bRevOn, _ := env.ctrl.store.loadBackend("ms-rev-on-p")
	if bFwd.Version != "4.9.1-fwd" || bFwd.ProbeLatencyMS < 1 || bFwd.State != model.BackendOnline {
		t.Fatalf("ms-fwd-p after patrol = %+v", bFwd)
	}
	if bRevOn.Version != "4.9.2-rev" || bRevOn.ProbeLatencyMS < 1 || bRevOn.State != model.BackendOnline {
		t.Fatalf("ms-rev-on-p after patrol = %+v", bRevOn)
	}

	// 3. Manual ProbeBackend calls ProbeVersion explicitly and detects an unreachable
	// forward slave even though static Capabilities() still succeeds!
	fwdExec.failProbe.Store(true)
	probeRes, err := env.ctrl.ProbeBackend(ctx, "root", "ms-fwd-p")
	if err != nil {
		t.Fatal(err)
	}
	if probeRes.Error == "" || probeRes.State != model.BackendOffline {
		t.Fatalf("unreachable forward ProbeBackend = %+v, want error + offline", probeRes)
	}
}

// TestSingleSessionReverseSlaveEndToEndTaskAndProbe verifies Finding 3 end-to-end
// using a real compat.SlaveClient + compat.ReverseClient with default PoolSize=1:
// preview, dispatch, and ProbeBackend complete cleanly without spurious BackendOffline.
func TestSingleSessionReverseSlaveEndToEndTaskAndProbe(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	slaveCfg := compat.Slave{
		ID: "ms-rev-e2e", Comment: "RevE2E", Token: "e2e-rev-tok",
		Reverse: true, Path: "/v1/compat/reverse/ms-rev-e2e", PoolSize: 1, Type: "miaospeed",
		Option: compat.Configs{
			ApiVersion:  3,
			DownloadURL: "https://dl.example/file",
			PingAddress: "https://www.gstatic.com/generate_204",
		},
	}
	slaveClient, err := compat.NewSlaveClient(slaveCfg, "")
	if err != nil {
		t.Fatal(err)
	}
	defer slaveClient.Close()

	env := newTestEnvWith(t, func(cfg *Config) {
		cfg.AutoDispatch = false
		cfg.ExecutorFor = func(b Backend) (worker.Executor, error) {
			if b.ID == "ms-rev-e2e" {
				return slaveClient, nil
			}
			return &fakeExecutor{}, nil
		}
	})
	env.setupUsers("alice")

	applier := &fakeKoipyStatusApplier{
		fakeKoipyApplier: fakeKoipyApplier{reverseConn: map[string]bool{}, reverseH: map[string]http.Handler{}},
	}
	env.ctrl.SetSettingsApplier(applier)

	if _, err := env.ctrl.SaveKoipySlave(ctx, "root", KoipySlaveSpec{
		ID: "ms-rev-e2e", Name: "RevE2E", Mode: KoipyModeReverse,
		Token: "e2e-rev-tok", PoolSize: 1, APIVersion: 3, Option: slaveCfg.Option,
	}); err != nil {
		t.Fatal(err)
	}

	slaveClient.SetReverseStateHook(func(connected bool) {
		applier.mu.Lock()
		applier.reverseConn["ms-rev-e2e"] = connected
		applier.mu.Unlock()
		state := model.BackendOffline
		if connected {
			state = model.BackendOnline
		}
		env.ctrl.SetKoipyReverseState(context.Background(), "ms-rev-e2e", state)
	})

	revSrv := httptest.NewServer(slaveClient.ReverseHandler(ctx))
	defer revSrv.Close()
	wsURL := "ws" + strings.TrimPrefix(revSrv.URL, "http") + "/v1/compat/reverse/ms-rev-e2e"

	revClient, err := compat.NewReverseClient(compat.ReverseClientConfig{
		ID:       "rc-e2e",
		URL:      wsURL,
		Token:    "e2e-rev-tok",
		PoolSize: 1,
		Version:  "4.9.5-e2e",
		Executor: stubCompatExecutor{},
	})
	if err != nil {
		t.Fatal(err)
	}
	revClient.Start(ctx)
	defer revClient.Close()

	// Wait for control + session handshake to complete.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if slaveClient.ControlConnected() && slaveClient.ActiveSessions() >= 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !slaveClient.ControlConnected() || slaveClient.ActiveSessions() < 1 {
		t.Fatalf("reverse client did not connect: control=%v sessions=%d", slaveClient.ControlConnected(), slaveClient.ActiveSessions())
	}

	// Preview + Submit + DispatchTask with transfer item (triggers materialize capability check).
	p, err := env.ctrl.Preview(ctx, "alice", PreviewRequest{
		Input: yamlInput(), Items: []string{engine.ItemTCPPing, engine.ItemDownload}, Backends: []string{"ms-rev-e2e"},
	})
	if err != nil {
		t.Fatal(err)
	}
	st, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{DraftID: p.DraftID, Revision: p.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.DispatchTask(ctx, st.TaskID); err != nil {
		t.Fatalf("single-session reverse DispatchTask failed: %v", err)
	}
	res, err := env.ctrl.Result(ctx, "alice", st.TaskID)
	if err != nil || res.State != model.TaskCompleted {
		t.Fatalf("single-session reverse task state=%s err=%v runs=%+v", res.State, err, res.BackendRuns)
	}

	// Wait briefly for ReverseClient to replenish session, then run ProbeBackend.
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && slaveClient.ActiveSessions() < 1 {
		time.Sleep(20 * time.Millisecond)
	}
	probeRes, err := env.ctrl.ProbeBackend(ctx, "root", "ms-rev-e2e")
	if err != nil || probeRes.Error != "" || probeRes.Version != "4.9.5-e2e" || probeRes.State != model.BackendOnline {
		t.Fatalf("single-session reverse ProbeBackend = %+v err=%v", probeRes, err)
	}
	b, _ := env.ctrl.store.loadBackend("ms-rev-e2e")
	if b.State != model.BackendOnline || b.Version != "4.9.5-e2e" {
		t.Fatalf("persisted reverse backend after probe = %+v", b)
	}
}

// TestDegradedTaskOfflineOrFailedEndsAsTaskFailedWithZeroDone verifies Finding 4:
// pre-seeded attempt=0 StatusUnsupported placeholders count as Skipped (not Done
// or anyObserved), so a degraded task whose backend is offline or fails completely
// resolves to TaskFailed with Done=0 instead of TaskPartial with Done>0.
func TestDegradedTaskOfflineOrFailedEndsAsTaskFailedWithZeroDone(t *testing.T) {
	ctx := context.Background()
	env := newTestEnvWith(t, func(cfg *Config) {
		cfg.AutoDispatch = false
		cfg.SlaveSupports = map[string]func(string) bool{
			"ms-deg": func(id string) bool { return id == engine.ItemTCPPing },
		}
	})
	env.setupUsers("alice")
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "ms-deg", Name: "MiaoDeg", Kind: model.BackendMiaoSpeed, State: model.BackendOnline,
	}); err != nil {
		t.Fatal(err)
	}

	// Case A: Backend goes offline before dispatch -> TaskFailed with Done=0, Skipped=N, Failed=N.
	stOff, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input: yamlInput(), Items: []string{engine.ItemTCPPing, engine.ItemEntryIP}, Backends: []string{"ms-deg"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.Heartbeat(ctx, "root", "ms-deg", model.BackendOffline, nil); err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.DispatchTask(ctx, stOff.TaskID); err != nil {
		t.Fatal(err)
	}
	gotOff, err := env.ctrl.Status(ctx, "alice", stOff.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if gotOff.State != model.TaskFailed {
		t.Fatalf("offline degraded task state = %s, want failed", gotOff.State)
	}
	if gotOff.Progress.Done != 0 || gotOff.Progress.Skipped != gotOff.Progress.NodesTotal || gotOff.Progress.Failed != gotOff.Progress.NodesTotal {
		t.Fatalf("offline degraded task progress = %+v, want Done=0 Skipped=%d Failed=%d",
			gotOff.Progress, gotOff.Progress.NodesTotal, gotOff.Progress.NodesTotal)
	}

	// Case B: Backend is online, executor fails with zero measurements -> TaskFailed with Done=0.
	if _, err := env.ctrl.Heartbeat(ctx, "root", "ms-deg", model.BackendOnline, nil); err != nil {
		t.Fatal(err)
	}
	var failRun atomic.Bool
	failRun.Store(true)
	env.executors["ms-deg"] = &fakeExecutor{
		runFn: func(req worker.ExecRequest) (worker.ExecResult, error) {
			if failRun.Load() {
				return worker.ExecResult{
					TaskID: req.TaskID, BackendID: req.BackendID, Attempt: req.Attempt,
					Failure: &model.Failure{Code: "slave_error", Owner: model.OwnerBackend, Message: "connection dropped"},
				}, nil
			}
			return defaultSuccessResult(req), nil
		},
	}
	stFail, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input: yamlInput(), Items: []string{engine.ItemTCPPing, engine.ItemEntryIP}, Backends: []string{"ms-deg"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.DispatchTask(ctx, stFail.TaskID); err != nil {
		t.Fatal(err)
	}
	gotFail, err := env.ctrl.Status(ctx, "alice", stFail.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if gotFail.State != model.TaskFailed || gotFail.Progress.Done != 0 {
		t.Fatalf("failed degraded task = state:%s progress:%+v, want failed with Done=0", gotFail.State, gotFail.Progress)
	}

	// Case C: Backend succeeds on executable ItemTCPPing -> TaskCompleted with Done=N, Skipped=N, Percent=100.
	failRun.Store(false)
	stOK, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input: yamlInput(), Items: []string{engine.ItemTCPPing, engine.ItemEntryIP}, Backends: []string{"ms-deg"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.DispatchTask(ctx, stOK.TaskID); err != nil {
		t.Fatal(err)
	}
	gotOK, err := env.ctrl.Status(ctx, "alice", stOK.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if gotOK.State != model.TaskCompleted || gotOK.Progress.Done != gotOK.Progress.NodesTotal ||
		gotOK.Progress.Skipped != gotOK.Progress.NodesTotal || gotOK.Progress.Percent() != 100 {
		t.Fatalf("succeeded degraded task = state:%s progress:%+v", gotOK.State, gotOK.Progress)
	}
}

// TestCombineSpeedClampsDefaultsToCombinedLimitsAndStaticKoipyPrecedence verifies:
// - combineSpeed clamps combined Default* <= combined Max* when combining a Local
//   backend (Default=15, Max=0) and a MiaoSpeed backend (Default=0, Max=10)
// - koipySlaveOptions prefers static koipy_config over stored Web records on ID collision.
func TestCombineSpeedClampsDefaultsToCombinedLimitsAndStaticKoipyPrecedence(t *testing.T) {
	local := SpeedEffective{
		DefaultDownloadSeconds: 15,
		DefaultUploadSeconds:   15,
		DefaultDownloadThreads: 4,
		DefaultUploadThreads:   4,
	}
	miao := SpeedEffective{
		MaxDownloadSeconds: 10,
		MaxUploadSeconds:   8,
		MaxDownloadThreads: 2,
		MaxUploadThreads:   3,
	}
	combined := combineSpeed(local, miao, false)
	if combined.MaxDownloadSeconds != 10 || combined.DefaultDownloadSeconds != 10 {
		t.Fatalf("combined download = %+v, want max=10 default=10", combined)
	}
	if combined.MaxUploadSeconds != 8 || combined.DefaultUploadSeconds != 8 {
		t.Fatalf("combined upload = %+v, want max=8 default=8", combined)
	}
	if combined.MaxDownloadThreads != 2 || combined.DefaultDownloadThreads != 2 {
		t.Fatalf("combined download threads = %+v, want max=2 default=2", combined)
	}
	if combined.MaxUploadThreads != 3 || combined.DefaultUploadThreads != 3 {
		t.Fatalf("combined upload threads = %+v, want max=3 default=3", combined)
	}

	// Verify end-to-end through ScopedSpeed and static koipy precedence.
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("local-1", model.BackendOnline)

	// Insert a stored Web record and a colliding static koipy record with the same ID.
	if err := env.ctrl.saveKoipySlavesSetting(ctx, "root", "collide-ms", map[string]KoipySlaveRecord{
		"collide-ms": {
			ID: "collide-ms", Name: "Stored", Mode: KoipyModeForward, Address: "127.0.0.1:8791", Token: "t",
			APIVersion: 3, Source: KoipySourceWeb,
			Option: compat.Configs{ApiVersion: 3, DownloadDuration: 20},
		},
	}); err != nil {
		t.Fatal(err)
	}
	applier := &fakeKoipyStatusApplier{
		fakeKoipyApplier: fakeKoipyApplier{
			staticRecs: map[string]KoipySlaveRecord{
				"collide-ms": {
					ID: "collide-ms", Name: "Static", Mode: KoipyModeForward, Address: "127.0.0.1:8791", Token: "t",
					APIVersion: 3, Source: KoipySourceConfig,
					Option: compat.Configs{ApiVersion: 3, DownloadDuration: 7},
				},
			},
			reverseConn: map[string]bool{},
			reverseH:    map[string]http.Handler{},
		},
	}
	env.ctrl.SetSettingsApplier(applier)

	opts := env.ctrl.koipySlaveOptions(ctx)
	if opts["collide-ms"].DownloadDuration != 7 {
		t.Fatalf("koipySlaveOptions static precedence = %d, want 7", opts["collide-ms"].DownloadDuration)
	}

	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "ms-cap", Name: "MiaoCap", Kind: model.BackendMiaoSpeed, State: model.BackendOnline,
		SpeedLimits: &SpeedLimits{MaxDownloadSeconds: 10},
	}); err != nil {
		t.Fatal(err)
	}
	env.ctrl.cfg.SlaveSupports = map[string]func(string) bool{"ms-cap": func(string) bool { return true }}
	summary, err := env.ctrl.ScopedSpeed(ctx, "alice", "", []string{"local-1", "ms-cap"})
	if err != nil {
		t.Fatal(err)
	}
	if summary.Combined.MaxDownloadSeconds != 10 || summary.Combined.DefaultDownloadSeconds != 10 {
		t.Fatalf("ScopedSpeed.Combined = %+v, want max=10 default=10", summary.Combined)
	}
}

type nonDurableFaultyManagedExecutor struct {
	startErr      error
	cancelUnknown bool
	statusUnknown bool
	started       chan worker.ExecRequest
}

func (e *nonDurableFaultyManagedExecutor) Capabilities(context.Context) (worker.Capabilities, error) {
	return worker.Capabilities{
		Cancellation:     true,
		Metered:          false,
		Durable:          false,
		SubscriptionDNS:  true,
		MultiThreadSpeed: true,
		Version:          "4.9.0-test",
	}, nil
}
func (e *nonDurableFaultyManagedExecutor) Run(context.Context, worker.ExecRequest) (worker.ExecResult, error) {
	return worker.ExecResult{}, errors.New("Run should not be invoked when Cancellation is true")
}
func (e *nonDurableFaultyManagedExecutor) Start(_ context.Context, req worker.ExecRequest) (worker.ExecStatus, error) {
	if e.startErr != nil {
		return worker.ExecStatus{}, e.startErr
	}
	if e.started != nil {
		e.started <- req
	}
	return worker.ExecStatus{State: worker.ExecRunning, UpdatedAt: time.Now()}, nil
}
func (e *nonDurableFaultyManagedExecutor) Status(context.Context, string, string, int) (worker.ExecStatus, error) {
	if e.statusUnknown {
		return worker.ExecStatus{State: worker.ExecUnknown}, nil
	}
	return worker.ExecStatus{State: worker.ExecRunning, UpdatedAt: time.Now()}, nil
}
func (e *nonDurableFaultyManagedExecutor) Cancel(context.Context, string, string, int) (worker.ExecStatus, error) {
	if e.cancelUnknown {
		return worker.ExecStatus{State: worker.ExecUnknown}, nil
	}
	return worker.ExecStatus{State: worker.ExecCanceled, UpdatedAt: time.Now()}, nil
}

// TestNonDurableManagedStartErrorSettlesFailedAndReleasesQuota verifies that when
// a non-durable, non-metered ManagedExecutor returns an error from Start() on a
// non-bandwidth task, dispatch settles immediately to terminal TaskFailed (not
// RunReconciling) and closes/releases the quota reservation.
func TestNonDurableManagedStartErrorSettlesFailedAndReleasesQuota(t *testing.T) {
	ctx := context.Background()
	faulty := &nonDurableFaultyManagedExecutor{startErr: errors.New("ws dial failed")}
	env := newTestEnvWith(t, func(cfg *Config) {
		cfg.AutoDispatch = false
		cfg.SlaveSupports = map[string]func(string) bool{
			"ms-start-err": func(id string) bool { return id == engine.ItemTCPPing },
		}
		cfg.ExecutorFor = func(b Backend) (worker.Executor, error) {
			if b.ID == "ms-start-err" {
				return faulty, nil
			}
			return &fakeExecutor{}, nil
		}
	})
	env.setupUsers("alice")
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "ms-start-err", Name: "MSStartErr", Kind: model.BackendMiaoSpeed, State: model.BackendOnline,
	}); err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.SetPersonalLimits(ctx, "root", "alice", GroupLimits{Tasks: 5, DownloadBytes: -1, UploadBytes: -1}); err != nil {
		t.Fatal(err)
	}

	st, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input: yamlInput(), Items: []string{engine.ItemTCPPing}, Backends: []string{"ms-start-err"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.DispatchTask(ctx, st.TaskID); err != nil {
		t.Fatalf("DispatchTask returned err = %v", err)
	}
	res, err := env.ctrl.Result(ctx, "alice", st.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if res.State != model.TaskFailed {
		t.Fatalf("task state = %s, want failed", res.State)
	}
	if len(res.BackendRuns) != 1 || res.BackendRuns[0].State != RunFailed {
		t.Fatalf("backend runs = %+v, want single RunFailed (not RunReconciling)", res.BackendRuns)
	}
	var closed, uncertain bool
	if err := env.ctrl.store.db.QueryRow("SELECT closed,uncertain FROM task_budget WHERE task_id=?", st.TaskID).Scan(&closed, &uncertain); err != nil {
		t.Fatal(err)
	}
	if !closed || uncertain {
		t.Fatalf("task_budget closed=%v uncertain=%v, want closed=true uncertain=false", closed, uncertain)
	}
	usage, err := env.ctrl.Usage(ctx, "alice", "")
	if err != nil {
		t.Fatal(err)
	}
	if usage.Reserved.Tasks != 0 || usage.PendingReconciliation != 0 {
		t.Fatalf("quota leaked after Start error: usage=%+v", usage)
	}
}

// TestNonDurableManagedCancelUnknownSettlesTerminalAndReleasesQuota verifies that
// canceling a running non-durable ManagedExecutor attempt whose Cancel returns
// ExecUnknown (e.g. after hot-reload or process restart) settles cleanly to a
// terminal state instead of hanging in TaskCanceling/RunReconciling, and releases quota.
func TestNonDurableManagedCancelUnknownSettlesTerminalAndReleasesQuota(t *testing.T) {
	ctx := context.Background()
	faulty := &nonDurableFaultyManagedExecutor{
		cancelUnknown: true,
		started:       make(chan worker.ExecRequest, 2),
	}
	env := newTestEnvWith(t, func(cfg *Config) {
		cfg.AutoDispatch = false
		cfg.SlaveSupports = map[string]func(string) bool{
			"ms-cancel-unk": func(id string) bool { return id == engine.ItemTCPPing },
		}
		cfg.ExecutorFor = func(b Backend) (worker.Executor, error) {
			if b.ID == "ms-cancel-unk" {
				return faulty, nil
			}
			return &fakeExecutor{}, nil
		}
	})
	env.setupUsers("alice")
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "ms-cancel-unk", Name: "MSCancelUnk", Kind: model.BackendMiaoSpeed, State: model.BackendOnline,
	}); err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.SetPersonalLimits(ctx, "root", "alice", GroupLimits{Tasks: 5, DownloadBytes: -1, UploadBytes: -1}); err != nil {
		t.Fatal(err)
	}

	st, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input: yamlInput(), Items: []string{engine.ItemTCPPing}, Backends: []string{"ms-cancel-unk"},
	})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- env.ctrl.DispatchTask(ctx, st.TaskID) }()
	<-faulty.started

	canceledStatus, err := env.ctrl.Cancel(ctx, "alice", st.TaskID)
	if err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatalf("DispatchTask after Cancel failed: %v", err)
	}
	if canceledStatus.State != model.TaskCanceled {
		t.Fatalf("canceled task state = %s, want canceled (not stuck in canceling)", canceledStatus.State)
	}
	res, err := env.ctrl.Result(ctx, "alice", st.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.BackendRuns) != 1 || res.BackendRuns[0].State == RunReconciling || !backendTerminal(res.BackendRuns[0].State) {
		t.Fatalf("backend runs after Cancel(ExecUnknown) = %+v, want terminal state", res.BackendRuns)
	}
	var closed, uncertain bool
	if err := env.ctrl.store.db.QueryRow("SELECT closed,uncertain FROM task_budget WHERE task_id=?", st.TaskID).Scan(&closed, &uncertain); err != nil {
		t.Fatal(err)
	}
	if !closed || uncertain {
		t.Fatalf("task_budget closed=%v uncertain=%v, want closed=true uncertain=false", closed, uncertain)
	}
	usage, err := env.ctrl.Usage(ctx, "alice", "")
	if err != nil {
		t.Fatal(err)
	}
	if usage.Reserved.Tasks != 0 || usage.PendingReconciliation != 0 {
		t.Fatalf("quota leaked after Cancel(ExecUnknown): usage=%+v", usage)
	}
}
