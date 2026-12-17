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
