package control

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

// statusRunsBody decodes the GET /v1/tasks/{id} response keeping both the
// original status fields and the raw key set.
type statusRunsBody struct {
	model.TaskStatus
	BackendRuns []BackendRun `json:"backend_runs"`
}

func getStatusRuns(t *testing.T, base, taskID, actor string) (statusRunsBody, map[string]json.RawMessage) {
	t.Helper()
	code, body := apiDo(t, base, http.MethodGet, "/v1/tasks/"+taskID, actor, nil)
	if code != http.StatusOK {
		t.Fatalf("status endpoint = %d body=%s", code, body)
	}
	var v statusRunsBody
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatal(err)
	}
	return v, raw
}

func runStates(runs []BackendRun) map[string]BackendRunState {
	out := map[string]BackendRunState{}
	for _, r := range runs {
		out[r.BackendID] = r.State
	}
	return out
}

func TestTaskStatusEndpointIncludesBackendRuns(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	env.registerBackend("b2", model.BackendOnline)
	setMaxBackends(t, env.ctrl, 2)
	api := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer api.Close()

	code, body := apiDo(t, api.URL, http.MethodPost, "/v1/tasks", "alice", map[string]any{
		"input":    yamlInput(),
		"filter":   model.Filter{Exclude: []string{"Excluded"}},
		"items":    []string{engine.ItemTCPPing},
		"backends": []string{"b1", "b2"},
	})
	if code != http.StatusCreated {
		t.Fatalf("create task = %d body=%s", code, body)
	}
	var created model.TaskStatus
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatal(err)
	}

	// Before dispatch: one pending run per task backend, in task order, and
	// every pre-existing status field is still present and unchanged.
	before, raw := getStatusRuns(t, api.URL, created.TaskID, "alice")
	for _, key := range []string{"task_id", "state", "progress", "backend_names", "backends", "actor_id", "created_at", "updated_at", "backend_runs"} {
		if _, ok := raw[key]; !ok {
			t.Fatalf("status response lacks %q: %v", key, raw)
		}
	}
	plain, err := env.ctrl.Status(ctx, "alice", created.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before.TaskStatus.BackendNames, plain.BackendNames) || before.TaskStatus.State != plain.State ||
		before.TaskStatus.TaskID != plain.TaskID || !reflect.DeepEqual(before.TaskStatus.Backends, plain.Backends) ||
		before.TaskStatus.Progress.NodesTotal != plain.Progress.NodesTotal {
		t.Fatalf("status fields changed: endpoint=%+v controller=%+v", before.TaskStatus, plain)
	}
	if len(before.BackendRuns) != 2 || before.BackendRuns[0].BackendID != "b1" || before.BackendRuns[1].BackendID != "b2" {
		t.Fatalf("backend_runs before dispatch = %+v", before.BackendRuns)
	}
	for _, r := range before.BackendRuns {
		if r.State != RunPending {
			t.Fatalf("backend_runs before dispatch = %+v, want pending", before.BackendRuns)
		}
	}

	// While b1 executes, its run is reported as running.
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	env.executor("b1").runFn = func(req worker.ExecRequest) (worker.ExecResult, error) {
		started <- struct{}{}
		<-release
		return defaultSuccessResult(req), nil
	}
	done := make(chan error, 1)
	go func() { done <- env.ctrl.DispatchTask(ctx, created.TaskID) }()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("dispatch finished before b1 ran: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("b1 executor was not called")
	}
	running, _ := getStatusRuns(t, api.URL, created.TaskID, "alice")
	states := runStates(running.BackendRuns)
	if len(running.BackendRuns) != 2 || states["b1"] != RunRunning {
		close(release)
		<-done
		t.Fatalf("backend_runs while running = %+v", running.BackendRuns)
	}
	switch states["b2"] {
	case RunPending, RunRunning, RunCompleted:
	default:
		close(release)
		<-done
		t.Fatalf("b2 state while b1 running = %q", states["b2"])
	}
	if running.TaskStatus.State != model.TaskRunning && running.TaskStatus.State != model.TaskPending {
		close(release)
		<-done
		t.Fatalf("task state while running = %q", running.TaskStatus.State)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	// After completion the status runs match /result exactly.
	after, _ := getStatusRuns(t, api.URL, created.TaskID, "alice")
	code, body = apiDo(t, api.URL, http.MethodGet, "/v1/tasks/"+created.TaskID+"/result", "alice", nil)
	if code != http.StatusOK {
		t.Fatalf("result endpoint = %d body=%s", code, body)
	}
	var result TaskResult
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatal(err)
	}
	if len(result.BackendRuns) != 2 || !reflect.DeepEqual(after.BackendRuns, result.BackendRuns) {
		t.Fatalf("status backend_runs %+v != result backend_runs %+v", after.BackendRuns, result.BackendRuns)
	}
	for _, r := range after.BackendRuns {
		if r.State != RunCompleted || r.Attempt != 1 {
			t.Fatalf("final backend_runs = %+v", after.BackendRuns)
		}
	}

	// Other users still cannot read the task.
	if code, _ := apiDo(t, api.URL, http.MethodPost, "/v1/admin/users", "root", UserInput{ID: "carol", Name: "Carol"}); code != http.StatusOK {
		t.Fatalf("create carol = %d", code)
	}
	if code, _ := apiDo(t, api.URL, http.MethodGet, "/v1/tasks/"+created.TaskID, "carol", nil); code != http.StatusForbidden {
		t.Fatalf("cross-user status = %d", code)
	}
}

func TestTaskStatusEndpointOmitsBackendRunsForFinalizedEphemeralTask(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	api := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer api.Close()

	st, err := env.ctrl.DirectSubmit(ctx, "alice", SubmitRequest{
		Input: yamlInput(), Items: []string{engine.ItemTCPPing}, Backends: []string{"b1"}, Ephemeral: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	pending, _ := getStatusRuns(t, api.URL, st.TaskID, "alice")
	if !pending.TaskStatus.Ephemeral || len(pending.BackendRuns) != 1 || pending.BackendRuns[0].State != RunPending {
		t.Fatalf("pending ephemeral status = %+v", pending)
	}
	if err := env.ctrl.DispatchTask(ctx, st.TaskID); err != nil {
		t.Fatal(err)
	}
	if _, ok := env.ctrl.getEphemeral(st.TaskID); !ok {
		t.Fatal("ephemeral task was not finalized into memory")
	}
	final, raw := getStatusRuns(t, api.URL, st.TaskID, "alice")
	if _, ok := raw["backend_runs"]; ok {
		t.Fatalf("finalized ephemeral status should omit backend_runs: %v", raw)
	}
	if final.TaskStatus.State != model.TaskCompleted || !final.TaskStatus.Ephemeral {
		t.Fatalf("finalized ephemeral status = %+v", final.TaskStatus)
	}
}
