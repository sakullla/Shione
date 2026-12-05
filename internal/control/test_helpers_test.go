package control

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

const nativeYAMLInput = `proxies:
  - name: "US Node"
    type: socks5
    server: 127.0.0.1
    port: 1080
  - name: "US Node"
    type: socks5
    server: 127.0.0.1
    port: 1081
  - name: "JP Node"
    type: socks5
    server: 127.0.0.1
    port: 1082
  - name: "Excluded Node"
    type: socks5
    server: 127.0.0.1
    port: 1083
`

func yamlInput() InputRequest {
	return InputRequest{Kind: model.InputNativeYAML, Value: nativeYAMLInput}
}

// fakeExecutor records dispatches and returns deterministic measurements.
type fakeExecutor struct {
	mu       sync.Mutex
	requests []worker.ExecRequest
	runFn    func(worker.ExecRequest) (worker.ExecResult, error)
	statusFn func(taskID, backendID string, attempt int) (worker.ExecStatus, error)
}

func (f *fakeExecutor) Run(ctx context.Context, req worker.ExecRequest) (worker.ExecResult, error) {
	f.mu.Lock()
	f.requests = append(f.requests, req)
	runFn := f.runFn
	f.mu.Unlock()
	if runFn != nil {
		return runFn(req)
	}
	return defaultSuccessResult(req), nil
}

func (f *fakeExecutor) Status(ctx context.Context, taskID, backendID string, attempt int) (worker.ExecStatus, error) {
	f.mu.Lock()
	statusFn := f.statusFn
	f.mu.Unlock()
	if statusFn != nil {
		return statusFn(taskID, backendID, attempt)
	}
	return worker.ExecStatus{State: worker.ExecUnknown}, nil
}

func (f *fakeExecutor) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

func (f *fakeExecutor) lastRequest() (worker.ExecRequest, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.requests) == 0 {
		return worker.ExecRequest{}, false
	}
	return f.requests[len(f.requests)-1], true
}

func defaultSuccessResult(req worker.ExecRequest) worker.ExecResult {
	result := worker.ExecResult{TaskID: req.TaskID, BackendID: req.BackendID, Attempt: req.Attempt}
	now := time.Now()
	seen := map[string]bool{}
	for nodeIndex, node := range req.Nodes {
		for itemIndex, itemID := range req.Selection.Selected {
			if seen[node.InstanceID+"/"+itemID] {
				continue
			}
			seen[node.InstanceID+"/"+itemID] = true
			item, _ := req.Selection.Item(itemID)
			result.Measurements = append(result.Measurements, model.Measurement{
				TaskID: req.TaskID, BackendID: req.BackendID, NodeID: node.InstanceID, ItemID: itemID,
				Kind: item.Kind, Unit: item.Unit, Direction: item.Direction,
				Status: model.StatusSuccess, HasValue: true,
				Value:    float64(nodeIndex*100 + itemIndex),
				TestedAt: now, Attempt: req.Attempt,
			})
		}
	}
	return result
}

type testEnv struct {
	t         *testing.T
	path      string
	executors map[string]worker.Executor
	ctrl      *Controller
}

func newTestEnv(t *testing.T, autoDispatch bool) *testEnv {
	t.Helper()
	env := &testEnv{
		t: t, path: filepath.Join(t.TempDir(), "control.db"),
		executors: map[string]worker.Executor{},
	}
	env.ctrl = env.open(autoDispatch, true)
	return env
}

func (e *testEnv) open(autoDispatch bool, cleanup bool) *Controller {
	e.t.Helper()
	ctrl, err := New(Config{
		Path: e.path, Admins: []string{"root"}, AutoDispatch: autoDispatch, DisableGeoAutoUpdate: true,
		ExecutorFor: func(backend Backend) (worker.Executor, error) {
			if executor, ok := e.executors[backend.ID]; ok {
				return executor, nil
			}
			executor := &fakeExecutor{}
			e.executors[backend.ID] = executor
			return executor, nil
		},
		Now: func() time.Time { return time.Now() },
	})
	if err != nil {
		e.t.Fatalf("open control: %v", err)
	}
	if cleanup {
		e.t.Cleanup(func() { _ = ctrl.Close() })
	}
	return ctrl
}

func (e *testEnv) reopen(autoDispatch bool) *Controller {
	e.t.Helper()
	if e.ctrl != nil {
		if err := e.ctrl.Close(); err != nil {
			e.t.Fatalf("close control: %v", err)
		}
	}
	e.ctrl = e.open(autoDispatch, false)
	e.t.Cleanup(func() { _ = e.ctrl.Close() })
	return e.ctrl
}

func (e *testEnv) executor(id string) *fakeExecutor {
	e.t.Helper()
	executor, ok := e.executors[id]
	if !ok {
		e.t.Fatalf("no executor registered for backend %q", id)
	}
	fake, ok := executor.(*fakeExecutor)
	if !ok {
		e.t.Fatalf("executor for %q is %T", id, executor)
	}
	return fake
}

func (e *testEnv) setupUsers(users ...string) {
	e.t.Helper()
	ctx := context.Background()
	for _, id := range users {
		if _, err := e.ctrl.CreateUser(ctx, "root", UserInput{ID: id, Name: id}); err != nil {
			e.t.Fatalf("create user %s: %v", id, err)
		}
		if _, err := e.ctrl.Grant(ctx, "root", id); err != nil {
			e.t.Fatalf("grant user %s: %v", id, err)
		}
	}
}

// registerBackend registers a local backend with the targets the control tests
// select: latency and download. The fake executor ignores the URLs.
func (e *testEnv) registerBackend(id string, state model.BackendState) Backend {
	e.t.Helper()
	backend, err := e.ctrl.RegisterBackend(context.Background(), "root", BackendInput{
		ID: id, Name: id, Kind: model.BackendLocal, State: state,
		Targets: []engine.Target{
			{Purpose: "latency", URL: "http://127.0.0.1:9"},
			{Purpose: "download", URL: "http://127.0.0.1:9/file", SizeBytes: 1024},
		},
	})
	if err != nil {
		e.t.Fatalf("register backend %s: %v", id, err)
	}
	if _, ok := e.executors[id]; !ok {
		e.executors[id] = &fakeExecutor{}
	}
	return backend
}
