package control

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

func newTestEnvWith(t *testing.T, customize func(*Config)) *testEnv {
	t.Helper()
	env := &testEnv{
		t:         t,
		path:      filepath.Join(t.TempDir(), "control.db"),
		executors: map[string]worker.Executor{},
	}
	cfg := Config{
		Path:                 env.path,
		Admins:               []string{"root"},
		DisableGeoAutoUpdate: true,
		ExecutorFor: func(backend Backend) (worker.Executor, error) {
			if executor, ok := env.executors[backend.ID]; ok {
				return executor, nil
			}
			executor := &fakeExecutor{}
			env.executors[backend.ID] = executor
			return executor, nil
		},
		Now: func() time.Time { return time.Now() },
	}
	if customize != nil {
		customize(&cfg)
	}
	ctrl, err := New(cfg)
	if err != nil {
		t.Fatalf("open control: %v", err)
	}
	t.Cleanup(func() { _ = ctrl.Close() })
	env.ctrl = ctrl
	return env
}

type blockingExecutor struct {
	mu          sync.Mutex
	started     chan string
	release     chan struct{}
	active      atomic.Int32
	maxActive   atomic.Int32
	runOrder    []string
	failMessage string
}

func (e *blockingExecutor) Run(ctx context.Context, req worker.ExecRequest) (worker.ExecResult, error) {
	cur := e.active.Add(1)
	for {
		prev := e.maxActive.Load()
		if cur <= prev || e.maxActive.CompareAndSwap(prev, cur) {
			break
		}
	}
	e.mu.Lock()
	e.runOrder = append(e.runOrder, req.TaskID+":"+req.BackendID)
	e.mu.Unlock()
	if e.started != nil {
		e.started <- req.TaskID + ":" + req.BackendID
	}
	if e.release != nil {
		select {
		case <-e.release:
		case <-ctx.Done():
			e.active.Add(-1)
			return worker.ExecResult{}, ctx.Err()
		}
	}
	e.active.Add(-1)
	if e.failMessage != "" {
		return worker.ExecResult{
			TaskID:    req.TaskID,
			BackendID: req.BackendID,
			Attempt:   req.Attempt,
			Failure:   &model.Failure{Code: "test_fail", Owner: model.OwnerBackend, Message: e.failMessage},
		}, nil
	}
	var ms []model.Measurement
	for _, n := range req.Nodes {
		for _, itemID := range req.Selection.Selected {
			ms = append(ms, model.Measurement{
				NodeID:    n.InstanceID,
				BackendID: req.BackendID,
				ItemID:    itemID,
				Status:    model.StatusSuccess,
				Value:     12.5,
				HasValue:  true,
			})
		}
	}
	return worker.ExecResult{
		TaskID:       req.TaskID,
		BackendID:    req.BackendID,
		Attempt:      req.Attempt,
		Measurements: ms,
	}, nil
}

func (e *blockingExecutor) Status(ctx context.Context, taskID, backendID string, attempt int) (worker.ExecStatus, error) {
	return worker.ExecStatus{State: worker.ExecUnknown}, nil
}

func TestSchedulerMultiBackendTrueConcurrency(t *testing.T) {
	ctx := context.Background()
	started := make(chan string, 4)
	release := make(chan struct{})
	execA := &blockingExecutor{started: started, release: release}
	execB := &blockingExecutor{started: started, release: release}

	env := newTestEnvWith(t, func(cfg *Config) {
		cfg.AutoDispatch = true
		cfg.ExecutorFor = func(b Backend) (worker.Executor, error) {
			if b.ID == "b1" {
				return execA, nil
			}
			return execB, nil
		}
	})
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	env.registerBackend("b2", model.BackendOnline)

	t1, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input:    yamlInput(),
		Items:    []string{engine.ItemTCPPing},
		Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatalf("submit t1: %v", err)
	}
	t2, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input:    yamlInput(),
		Items:    []string{engine.ItemTCPPing},
		Backends: []string{"b2"},
	})
	if err != nil {
		t.Fatalf("submit t2: %v", err)
	}

	// Both tasks must reach Run concurrently before release is closed.
	got := map[string]bool{}
	for i := 0; i < 2; i++ {
		select {
		case tag := <-started:
			got[tag] = true
		case <-time.After(3 * time.Second):
			t.Fatalf("expected 2 concurrent starts across b1 and b2, got %v", got)
		}
	}
	if !got[t1.TaskID+":b1"] || !got[t2.TaskID+":b2"] {
		t.Fatalf("unexpected concurrent starts: %v", got)
	}
	close(release)

	waitTerminal(t, env.ctrl, "alice", t1.TaskID)
	waitTerminal(t, env.ctrl, "alice", t2.TaskID)
}

func TestSchedulerSameBackendBandwidthSerializesFIFOAndCancelUpdatesQueue(t *testing.T) {
	ctx := context.Background()
	started := make(chan string, 8)
	releaseB1 := make(chan struct{})
	execB1 := &blockingExecutor{started: started, release: releaseB1}
	// Separate fast non-blocking channel for lightweight probe concurrency check.
	var lightStarted atomic.Int32

	env := newTestEnvWith(t, func(cfg *Config) {
		cfg.AutoDispatch = true
		cfg.ExecutorFor = func(b Backend) (worker.Executor, error) {
			return &routingExecutor{
				onRun: func(ctx context.Context, req worker.ExecRequest) (worker.ExecResult, error) {
					if !itemsIncludeBandwidth(req.Selection.Selected) {
						lightStarted.Add(1)
						return (&blockingExecutor{}).Run(ctx, req)
					}
					return execB1.Run(ctx, req)
				},
			}, nil
		}
	})
	env.setupUsers("alice")
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "b1", Name: "B1", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{
			{Purpose: engine.PurposeLatency, URL: "http://127.0.0.1:1/ping"},
			{Purpose: engine.PurposeDownload, URL: "http://127.0.0.1:1/down"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Give alice a finite monthly task quota so we can verify canceling a queued task releases quota.
	if err := env.ctrl.SetPersonalLimits(ctx, "root", "alice", GroupLimits{Tasks: 10, UploadBytes: -1, DownloadBytes: -1}); err != nil {
		t.Fatal(err)
	}

	submitBW := func() model.TaskStatus {
		t.Helper()
		st, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
			Input:    yamlInput(),
			Items:    []string{engine.ItemDownload},
			Backends: []string{"b1"},
		})
		if err != nil {
			t.Fatalf("submit bandwidth: %v", err)
		}
		return st
	}

	t1 := submitBW()
	select {
	case tag := <-started:
		if tag != t1.TaskID+":b1" {
			t.Fatalf("unexpected first start: %s", tag)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("t1 did not start")
	}

	// t2 and t3 target the same backend with bandwidth -> must queue FIFO at pos 1 and 2.
	t2 := submitBW()
	t3 := submitBW()

	sv2, err := env.ctrl.StatusView(ctx, "alice", t2.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	sv3, err := env.ctrl.StatusView(ctx, "alice", t3.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if sv2.QueuePosition != 1 || sv2.QueueLength != 2 {
		t.Fatalf("t2 queue = (%d/%d), want (1/2)", sv2.QueuePosition, sv2.QueueLength)
	}
	if sv3.QueuePosition != 2 || sv3.QueueLength != 2 {
		t.Fatalf("t3 queue = (%d/%d), want (2/2)", sv3.QueuePosition, sv3.QueueLength)
	}

	// ScopedTasks must also expose live queue positions for HistoryPage.
	scopedList, err := env.ctrl.ScopedTasks(ctx, "alice", "")
	if err != nil {
		t.Fatal(err)
	}
	foundPos := map[string]int{}
	for _, st := range scopedList {
		foundPos[st.TaskID] = st.QueuePosition
	}
	if foundPos[t2.TaskID] != 1 || foundPos[t3.TaskID] != 2 {
		t.Fatalf("ScopedTasks queue positions = %v, want t2=1 t3=2", foundPos)
	}

	// Lightweight non-bandwidth task on b1 must NOT be blocked by b1's bandwidth lock.
	tLight, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input:    yamlInput(),
		Items:    []string{engine.ItemTCPPing},
		Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatalf("submit light: %v", err)
	}
	waitTerminal(t, env.ctrl, "alice", tLight.TaskID)
	if lightStarted.Load() != 1 {
		t.Fatalf("lightweight probe should have run concurrently while b1 bandwidth busy")
	}

	// Cancel queued t2 -> must immediately cancel, release quota, and shift t3 to pos 1/1.
	canceled, err := env.ctrl.Cancel(ctx, "alice", t2.TaskID)
	if err != nil {
		t.Fatalf("cancel t2: %v", err)
	}
	if canceled.State != model.TaskCanceled {
		t.Fatalf("t2 state after cancel = %s, want canceled", canceled.State)
	}
	sv3After, err := env.ctrl.StatusView(ctx, "alice", t3.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if sv3After.QueuePosition != 1 || sv3After.QueueLength != 1 {
		t.Fatalf("t3 queue after canceling t2 = (%d/%d), want (1/1)", sv3After.QueuePosition, sv3After.QueueLength)
	}

	// Ensure t2's task_budget is closed (released quota).
	var closed bool
	if err := env.ctrl.store.db.QueryRow("SELECT closed FROM task_budget WHERE task_id=?", t2.TaskID).Scan(&closed); err != nil || !closed {
		t.Fatalf("t2 task_budget closed=%v err=%v, want true", closed, err)
	}

	// Unblock t1 -> t3 automatically starts and finishes.
	close(releaseB1)
	waitTerminal(t, env.ctrl, "alice", t1.TaskID)
	waitTerminal(t, env.ctrl, "alice", t3.TaskID)
}

type routingExecutor struct {
	onRun func(context.Context, worker.ExecRequest) (worker.ExecResult, error)
}

func (r *routingExecutor) Run(ctx context.Context, req worker.ExecRequest) (worker.ExecResult, error) {
	return r.onRun(ctx, req)
}

func (r *routingExecutor) Status(ctx context.Context, taskID, backendID string, attempt int) (worker.ExecStatus, error) {
	return worker.ExecStatus{State: worker.ExecUnknown}, nil
}

func TestDispatchTaskMultiBackendSerialVsParallel(t *testing.T) {
	ctx := context.Background()
	var active atomic.Int32
	var maxConcurrent atomic.Int32
	var mu sync.Mutex
	var order []string

	env := newTestEnvWith(t, func(cfg *Config) {
		cfg.AutoDispatch = false
		cfg.ExecutorFor = func(b Backend) (worker.Executor, error) {
			return &routingExecutor{
				onRun: func(ctx context.Context, req worker.ExecRequest) (worker.ExecResult, error) {
					cur := active.Add(1)
					for {
						prev := maxConcurrent.Load()
						if cur <= prev || maxConcurrent.CompareAndSwap(prev, cur) {
							break
						}
					}
					mu.Lock()
					order = append(order, req.BackendID)
					mu.Unlock()
					time.Sleep(40 * time.Millisecond)
					active.Add(-1)
					return (&blockingExecutor{}).Run(ctx, req)
				},
			}, nil
		}
	})
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	env.registerBackend("b2", model.BackendOnline)
	if _, err := env.ctrl.SaveTaskSettings(ctx, "root", TaskSettings{MaxBackends: 2}); err != nil {
		t.Fatal(err)
	}

	serialParams := Params{BackendMode: model.BackendModeSerial}
	st, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input:    yamlInput(),
		Items:    []string{engine.ItemTCPPing},
		Backends: []string{"b1", "b2"},
		Params:   &serialParams,
	})
	if err != nil {
		t.Fatalf("submit serial: %v", err)
	}
	if err := env.ctrl.DispatchTask(ctx, st.TaskID); err != nil {
		t.Fatalf("dispatch serial: %v", err)
	}
	if maxConcurrent.Load() != 1 {
		t.Fatalf("serial mode ran concurrently: maxConcurrent=%d", maxConcurrent.Load())
	}
	mu.Lock()
	gotOrder := append([]string(nil), order...)
	mu.Unlock()
	if len(gotOrder) != 2 || gotOrder[0] != "b1" || gotOrder[1] != "b2" {
		t.Fatalf("serial order = %v, want [b1 b2]", gotOrder)
	}

	// Now verify parallel mode fans out concurrently across b1 and b2.
	maxConcurrent.Store(0)
	started := make(chan string, 2)
	release := make(chan struct{})
	env.ctrl.cfg.ExecutorFor = func(b Backend) (worker.Executor, error) {
		return &blockingExecutor{started: started, release: release}, nil
	}
	env.ctrl.invalidateExecutor("b1")
	env.ctrl.invalidateExecutor("b2")

	parallelParams := Params{BackendMode: model.BackendModeParallel}
	st2, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input:    yamlInput(),
		Items:    []string{engine.ItemTCPPing},
		Backends: []string{"b1", "b2"},
		Params:   &parallelParams,
	})
	if err != nil {
		t.Fatalf("submit parallel: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- env.ctrl.DispatchTask(ctx, st2.TaskID) }()
	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatalf("parallel mode did not start both backends concurrently")
		}
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("dispatch parallel: %v", err)
	}
}

func TestSubmitRateLimitUserAndGroupHTTP429(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	env := newTestEnvWith(t, func(cfg *Config) {
		cfg.AutoDispatch = false
		cfg.Now = func() time.Time { return now }
	})
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)

	// Set user limit = 2/min, group limit = 3/min.
	ts := DefaultTaskSettings()
	ts.SubmitRateLimitPerMinute = 2
	ts.GroupSubmitRateLimitPerMinute = 3
	if _, err := env.ctrl.SaveTaskSettings(ctx, "root", ts); err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.SetPersonalLimits(ctx, "root", "alice", GroupLimits{Tasks: 10, UploadBytes: -1, DownloadBytes: -1}); err != nil {
		t.Fatal(err)
	}

	api := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer api.Close()

	reqBody := SubmitRequest{
		Input:    yamlInput(),
		Items:    []string{engine.ItemTCPPing},
		Backends: []string{"b1"},
	}
	for i := 0; i < 2; i++ {
		status, body := apiDo(t, api.URL, http.MethodPost, "/v1/tasks", "alice", reqBody)
		if status != http.StatusCreated {
			t.Fatalf("submit #%d status=%d body=%s", i+1, status, body)
		}
	}

	// 3rd request within same minute must return HTTP 429 with Retry-After and no extra task/quota.
	rawReq, _ := json.Marshal(reqBody)
	httpReq, _ := http.NewRequest(http.MethodPost, api.URL+"/v1/tasks", bytes.NewReader(rawReq))
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set(UserHeader, "alice")
	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("3rd submit status = %d, want 429", resp.StatusCode)
	}
	if resp.Header.Get("Retry-After") == "" {
		t.Fatalf("expected Retry-After header on HTTP 429")
	}
	var errPayload struct {
		Code    string            `json:"code"`
		Error   string            `json:"error"`
		Details RateLimitExceeded `json:"details"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&errPayload); err != nil {
		t.Fatal(err)
	}
	if errPayload.Code != CodeRateLimited || errPayload.Details.Scope != "user" || errPayload.Details.Limit != 2 || errPayload.Details.RetryAfterSeconds < 1 {
		t.Fatalf("unexpected 429 payload: %+v", errPayload)
	}

	// Verify only 2 tasks exist and only 2 tasks counted against monthly quota.
	tasks, err := env.ctrl.Tasks(ctx, "alice")
	if err != nil || len(tasks) != 2 {
		t.Fatalf("tasks len=%d err=%v, want 2", len(tasks), err)
	}
	usage, err := env.ctrl.Usage(ctx, "alice", "")
	if err != nil || usage.Reserved.Tasks != 2 || usage.Remaining.Tasks != 8 {
		t.Fatalf("usage Reserved=%d Remaining=%d err=%v, want Reserved=2 Remaining=8 (rate-limited request must not reserve quota)", usage.Reserved.Tasks, usage.Remaining.Tasks, err)
	}

	// Advancing clock by 61 seconds resets window and allows submission again.
	now = now.Add(61 * time.Second)
	status, body := apiDo(t, api.URL, http.MethodPost, "/v1/tasks", "alice", reqBody)
	if status != http.StatusCreated {
		t.Fatalf("post-cooldown submit status=%d body=%s", status, body)
	}
}

func TestMaintenanceLoopNotBlockedByLongRunningTask(t *testing.T) {
	ctx := context.Background()
	started := make(chan string, 2)
	release := make(chan struct{})
	env := newTestEnvWith(t, func(cfg *Config) {
		cfg.AutoDispatch = true
		cfg.ExecutorFor = func(b Backend) (worker.Executor, error) {
			return &blockingExecutor{started: started, release: release}, nil
		}
	})
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)

	// Start a long-running task on b1.
	t1, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input:    yamlInput(),
		Items:    []string{engine.ItemTCPPing},
		Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("t1 did not start")
	}

	// Insert an expired ephemeral entry and verify sweepEphemeral + PurgeExpiredTasks complete immediately while t1 is blocked.
	env.ctrl.ephemeralMu.Lock()
	env.ctrl.ephemeral["expired_task"] = &ephemeralEntry{
		TaskID:    "expired_task",
		ExpiresAt: time.Now().Add(-time.Minute),
	}
	env.ctrl.ephemeralMu.Unlock()

	env.ctrl.sweepEphemeral()
	if _, ok := env.ctrl.getEphemeral("expired_task"); ok {
		t.Fatal("expired ephemeral entry was not swept while task was running")
	}
	if _, err := env.ctrl.PurgeExpiredTasks(ctx); err != nil {
		t.Fatalf("PurgeExpiredTasks blocked or failed: %v", err)
	}

	close(release)
	waitTerminal(t, env.ctrl, "alice", t1.TaskID)
}

func waitTerminal(t *testing.T, ctrl *Controller, actor, taskID string) model.TaskStatus {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		st, err := ctrl.Status(context.Background(), actor, taskID)
		if err == nil && st.State.Terminal() {
			return st
		}
		time.Sleep(20 * time.Millisecond)
	}
	st, _ := ctrl.Status(context.Background(), actor, taskID)
	t.Fatalf("task %s did not reach terminal state; last=%+v", taskID, st)
	return model.TaskStatus{}
}

func TestSchedulerBandwidthBusySetPreservesMutualExclusionAcrossPolicyToggle(t *testing.T) {
	ctx := context.Background()
	started := make(chan string, 8)
	var (
		mu       sync.Mutex
		releases = map[string]chan struct{}{}
	)

	env := newTestEnvWith(t, func(cfg *Config) {
		cfg.AutoDispatch = true
		cfg.ExecutorFor = func(b Backend) (worker.Executor, error) {
			return &routingExecutor{
				onRun: func(ctx context.Context, req worker.ExecRequest) (worker.ExecResult, error) {
					ch := make(chan struct{})
					mu.Lock()
					releases[req.TaskID] = ch
					mu.Unlock()
					started <- req.TaskID
					select {
					case <-ch:
					case <-ctx.Done():
						return worker.ExecResult{}, ctx.Err()
					}
					return (&blockingExecutor{}).Run(ctx, req)
				},
			}, nil
		}
	})
	env.setupUsers("alice")
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "b1", Name: "B1", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{
			{Purpose: engine.PurposeDownload, URL: "http://127.0.0.1:1/down"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Start with SerializeSameBackendBandwidth=false so two bandwidth tasks run concurrently on b1.
	ts := DefaultTaskSettings()
	ts.SerializeSameBackendBandwidth = boolPtr(false)
	if _, err := env.ctrl.SaveTaskSettings(ctx, "root", ts); err != nil {
		t.Fatal(err)
	}

	submitBW := func() model.TaskStatus {
		t.Helper()
		st, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
			Input:    yamlInput(),
			Items:    []string{engine.ItemDownload},
			Backends: []string{"b1"},
		})
		if err != nil {
			t.Fatalf("submit bandwidth: %v", err)
		}
		return st
	}

	t1 := submitBW()
	t2 := submitBW()
	gotStart := map[string]bool{}
	for i := 0; i < 2; i++ {
		select {
		case id := <-started:
			gotStart[id] = true
		case <-time.After(3 * time.Second):
			t.Fatalf("expected t1 and t2 to start concurrently on b1, got %v", gotStart)
		}
	}
	if !gotStart[t1.TaskID] || !gotStart[t2.TaskID] {
		t.Fatalf("unexpected started set: %v", gotStart)
	}

	// Re-enable SerializeSameBackendBandwidth=true while BOTH t1 and t2 are running.
	ts.SerializeSameBackendBandwidth = boolPtr(true)
	if _, err := env.ctrl.SaveTaskSettings(ctx, "root", ts); err != nil {
		t.Fatal(err)
	}

	// Submit t3 -> must queue behind active bandwidth tasks on b1.
	t3 := submitBW()
	sv3, err := env.ctrl.StatusView(ctx, "alice", t3.TaskID)
	if err != nil || sv3.QueuePosition != 1 || sv3.QueueLength != 1 {
		t.Fatalf("t3 should be queued (1/1), got (%d/%d) err=%v", sv3.QueuePosition, sv3.QueueLength, err)
	}

	// Finish ONLY t1 while t2 is still running -> t3 must NOT start prematurely!
	mu.Lock()
	close(releases[t1.TaskID])
	mu.Unlock()
	waitTerminal(t, env.ctrl, "alice", t1.TaskID)

	select {
	case id := <-started:
		t.Fatalf("t3 (%s) started prematurely while t2 was still running bandwidth on b1", id)
	case <-time.After(150 * time.Millisecond):
	}
	sv3Still, err := env.ctrl.StatusView(ctx, "alice", t3.TaskID)
	if err != nil || sv3Still.QueuePosition != 1 {
		t.Fatalf("t3 must still be queued at pos 1 while t2 runs, got pos=%d state=%s err=%v", sv3Still.QueuePosition, sv3Still.State, err)
	}

	// Now finish t2 -> t3 must start and finish cleanly.
	mu.Lock()
	close(releases[t2.TaskID])
	mu.Unlock()
	waitTerminal(t, env.ctrl, "alice", t2.TaskID)

	select {
	case id := <-started:
		if id != t3.TaskID {
			t.Fatalf("expected t3 (%s) to start, got %s", t3.TaskID, id)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("t3 did not start after t2 finished")
	}
	mu.Lock()
	close(releases[t3.TaskID])
	mu.Unlock()
	waitTerminal(t, env.ctrl, "alice", t3.TaskID)
}
