package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/importer"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

func TestPreviewSubmitProgressAndResult(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	ctx := context.Background()

	filter := model.Filter{Exclude: []string{"Excluded"}}
	items := []string{engine.ItemTCPPing, engine.ItemDownload}
	preview, err := env.ctrl.Preview(ctx, "alice", PreviewRequest{Input: yamlInput(), Filter: filter, Items: items})
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if preview.Recognized != 4 || preview.Valid != 4 || preview.Filtered != 3 {
		t.Fatalf("counts = recognized %d valid %d filtered %d", preview.Recognized, preview.Valid, preview.Filtered)
	}
	if len(preview.Nodes) != 3 {
		t.Fatalf("preview nodes = %d, want 3", len(preview.Nodes))
	}
	if preview.Nodes[0].InstanceID != "yaml-0001" || preview.Nodes[2].InstanceID != "yaml-0003" {
		t.Fatalf("instance ids are not import positions: %+v", preview.Nodes)
	}
	if preview.Nodes[0].Name != "US Node" || preview.Nodes[1].Name != "US Node" {
		t.Fatalf("duplicate names should stay independent: %+v", preview.Nodes)
	}
	if preview.Input.Value != "inline" || strings.Contains(preview.Input.Value, "socks5") {
		t.Fatalf("preview input was not redacted: %+v", preview.Input)
	}
	if len(preview.Selection.Selected) != 2 {
		t.Fatalf("selected = %v", preview.Selection.Selected)
	}

	status, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{Input: yamlInput(), Filter: filter, Items: items, Backends: []string{"b1"}})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if status.State != model.TaskPending {
		t.Fatalf("state = %s, want pending", status.State)
	}

	rec, err := env.ctrl.store.loadTask(status.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Input.Value != nativeYAMLInput {
		t.Fatal("restricted input was not persisted for retest")
	}
	if len(rec.Nodes) != 3 {
		t.Fatalf("stored nodes = %d", len(rec.Nodes))
	}

	if err := env.ctrl.DispatchTask(ctx, status.TaskID); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	status, err = env.ctrl.Status(ctx, "alice", status.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if status.State != model.TaskCompleted {
		t.Fatalf("state = %s failure=%+v", status.State, status.Failure)
	}
	if status.Progress.Total != 6 || status.Progress.Done != 6 || status.Progress.Failed != 0 {
		t.Fatalf("progress = %+v", status.Progress)
	}

	result, err := env.ctrl.Result(ctx, "alice", status.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if result.State != model.TaskCompleted {
		t.Fatalf("result state = %s", result.State)
	}
	if len(result.NodeOrder) != 3 || result.NodeOrder[0] != "yaml-0001" || result.NodeOrder[2] != "yaml-0003" {
		t.Fatalf("node order = %v", result.NodeOrder)
	}
	if result.NodeNames["yaml-0001"] != "US Node" || result.NodeNames["yaml-0002"] != "US Node" {
		t.Fatalf("node names = %v", result.NodeNames)
	}
	if len(result.Measurements) != 6 {
		t.Fatalf("measurements = %d, want 3 nodes x 2 items", len(result.Measurements))
	}
	first := result.Measurements[0]
	if !first.HasValue || first.Value != 0 {
		t.Fatalf("valid zero value was not preserved: %+v", first)
	}
	for _, m := range result.Measurements {
		if m.BackendID != "b1" || m.Attempt != 1 {
			t.Fatalf("identity = %+v", m)
		}
		if m.Status != model.StatusSuccess || !m.HasValue {
			t.Fatalf("measurement = %+v", m)
		}
	}
	if len(result.BackendRuns) != 1 || result.BackendRuns[0].State != RunCompleted {
		t.Fatalf("backend runs = %+v", result.BackendRuns)
	}
	raw, _ := json.Marshal(result)
	for _, secret := range []string{"127.0.0.1", "socks5://", `"config":`, "proxies:"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("result leaked restricted input %q: %s", secret, raw)
		}
	}
}

func TestPreviewAndSubmitRejectUnauthorizedUsers(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	ctx := context.Background()
	if _, err := env.ctrl.CreateUser(ctx, "root", UserInput{ID: "bob", Name: "Bob"}); err != nil {
		t.Fatal(err)
	}

	if _, err := env.ctrl.Preview(ctx, "bob", PreviewRequest{Input: yamlInput()}); !IsCode(err, CodeForbidden) {
		t.Fatalf("unauthorized preview error = %v", err)
	}
	if _, err := env.ctrl.Submit(ctx, "bob", SubmitRequest{Input: yamlInput(), Backends: []string{"b1"}}); !IsCode(err, CodeForbidden) {
		t.Fatalf("unauthorized submit error = %v", err)
	}
	if _, err := env.ctrl.Preview(ctx, "ghost", PreviewRequest{Input: yamlInput()}); !IsCode(err, CodeUnauthorized) {
		t.Fatalf("unknown user error = %v", err)
	}

	status, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input: yamlInput(), Items: []string{engine.ItemTCPPing}, Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.Status(ctx, "bob", status.TaskID); !IsCode(err, CodeForbidden) {
		t.Fatalf("cross-user status error = %v", err)
	}
	if _, err := env.ctrl.Result(ctx, "bob", status.TaskID); !IsCode(err, CodeForbidden) {
		t.Fatalf("cross-user result error = %v", err)
	}

	// Revocation between opening the selection screen and submission.
	if _, err := env.ctrl.Revoke(ctx, "root", "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input: yamlInput(), Items: []string{engine.ItemTCPPing}, Backends: []string{"b1"},
	}); !IsCode(err, CodeForbidden) {
		t.Fatalf("post-revoke submit error = %v", err)
	}
	if _, err := env.ctrl.Grant(ctx, "root", "alice"); err != nil {
		t.Fatal(err)
	}
	pending, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input: yamlInput(), Items: []string{engine.ItemTCPPing}, Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatalf("submit after re-grant: %v", err)
	}
	// Revoked between enqueue and dispatch: the queued task is failed and no
	// executor is contacted.
	if _, err := env.ctrl.Revoke(ctx, "root", "alice"); err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.DispatchTask(ctx, pending.TaskID); err != nil {
		t.Fatal(err)
	}
	blocked, err := env.ctrl.Status(ctx, "alice", pending.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if blocked.State != model.TaskFailed || blocked.Failure == nil || blocked.Failure.Code != "permission_revoked" {
		t.Fatalf("dispatch after revoke = %+v", blocked)
	}
	if env.executor("b1").calls() != 0 {
		t.Fatal("executor was contacted after authorization revocation")
	}
}

func TestScriptSwitchOffersOnlyEnabledItems(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	ctx := context.Background()
	scriptItem := "script.example_export"

	preview, err := env.ctrl.Preview(ctx, "alice", PreviewRequest{Input: yamlInput(), Items: []string{scriptItem}})
	if err != nil {
		t.Fatal(err)
	}
	if len(preview.Selection.Selected) != 0 || !contains(preview.Unavailable, scriptItem) {
		t.Fatalf("disabled script was selectable: selected=%v unavailable=%v", preview.Selection.Selected, preview.Unavailable)
	}
	if _, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input: yamlInput(), Items: []string{scriptItem}, Backends: []string{"b1"},
	}); !IsCode(err, CodeItemDisabled) {
		t.Fatalf("submit of disabled script error = %v", err)
	}

	if _, err := env.ctrl.SetScriptEnabled(ctx, "root", engine.ExampleExportScriptID, true); err != nil {
		t.Fatal(err)
	}
	preview, err = env.ctrl.Preview(ctx, "alice", PreviewRequest{Input: yamlInput(), Items: []string{scriptItem}})
	if err != nil {
		t.Fatal(err)
	}
	item, ok := preview.Selection.Item(scriptItem)
	if !ok || !item.Enabled || item.ScriptID != engine.ExampleExportScriptID {
		t.Fatalf("enabled script item = %+v ok=%v", item, ok)
	}
	if !contains(preview.Selection.Selected, scriptItem) {
		t.Fatalf("enabled script not selected: %v", preview.Selection.Selected)
	}

	status, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input: yamlInput(), Items: []string{scriptItem}, Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Disable after submission but before dispatch: the frozen source is
	// delivered as disabled so no script executes.
	if _, err := env.ctrl.SetScriptEnabled(ctx, "root", engine.ExampleExportScriptID, false); err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.DispatchTask(ctx, status.TaskID); err != nil {
		t.Fatal(err)
	}
	request, ok := env.executor("b1").lastRequest()
	if !ok || len(request.Scripts) != 1 {
		t.Fatalf("dispatch scripts = %+v", request.Scripts)
	}
	if request.Scripts[0].Script.Enabled {
		t.Fatal("disabled script was still enabled in the dispatch snapshot")
	}

	// A new task no longer offers the item.
	preview, err = env.ctrl.Preview(ctx, "alice", PreviewRequest{Input: yamlInput(), Items: []string{scriptItem}})
	if err != nil {
		t.Fatal(err)
	}
	if item, ok := preview.Selection.Item(scriptItem); ok && item.Enabled {
		t.Fatal("disabled script item is still offered as enabled")
	}
	if _, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input: yamlInput(), Items: []string{scriptItem}, Backends: []string{"b1"},
	}); !IsCode(err, CodeItemDisabled) {
		t.Fatalf("submit after disable error = %v", err)
	}
}

func TestMultiBackendPartialFailureKeepsOtherResults(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("online", model.BackendOnline)
	env.registerBackend("offline", model.BackendOffline)
	setMaxBackends(t, env.ctrl, 2)
	ctx := context.Background()

	status, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input: yamlInput(), Filter: model.Filter{Exclude: []string{"Excluded"}},
		Items: []string{engine.ItemTCPPing}, Backends: []string{"online", "offline"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.DispatchTask(ctx, status.TaskID); err != nil {
		t.Fatal(err)
	}
	status, err = env.ctrl.Status(ctx, "alice", status.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if status.State != model.TaskPartial {
		t.Fatalf("state = %s failure=%+v", status.State, status.Failure)
	}
	result, err := env.ctrl.Result(ctx, "alice", status.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Measurements) != 3 {
		t.Fatalf("online backend results were not preserved: %d", len(result.Measurements))
	}
	for _, m := range result.Measurements {
		if m.BackendID != "online" {
			t.Fatalf("unexpected backend %q", m.BackendID)
		}
	}
	if len(result.BackendRuns) != 2 {
		t.Fatalf("backend runs = %+v", result.BackendRuns)
	}
	if result.BackendRuns[0].State != RunCompleted {
		t.Fatalf("online run = %+v", result.BackendRuns[0])
	}
	if result.BackendRuns[1].State != RunOffline || result.BackendRuns[1].Failure == nil ||
		result.BackendRuns[1].Failure.Code != CodeBackendOffline {
		t.Fatalf("offline run = %+v", result.BackendRuns[1])
	}
	if env.executor("offline").calls() != 0 {
		t.Fatal("offline backend was executed")
	}

	// All backends offline: the task fails with a task-level reason.
	allOffline, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input: yamlInput(), Items: []string{engine.ItemTCPPing}, Backends: []string{"offline"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.DispatchTask(ctx, allOffline.TaskID); err != nil {
		t.Fatal(err)
	}
	allOffline, _ = env.ctrl.Status(ctx, "alice", allOffline.TaskID)
	if allOffline.State != model.TaskFailed {
		t.Fatalf("all-offline state = %s", allOffline.State)
	}
	if allOffline.Failure == nil || allOffline.Failure.Code != CodeBackendOffline {
		t.Fatalf("all-offline failure = %+v", allOffline.Failure)
	}
}

func TestExecutorErrorLeavesOtherBackendResults(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("broken", model.BackendOnline)
	env.registerBackend("working", model.BackendOnline)
	setMaxBackends(t, env.ctrl, 2)
	broken := env.executor("broken")
	broken.runFn = func(req worker.ExecRequest) (worker.ExecResult, error) {
		return worker.ExecResult{}, errors.New("dial password=secret failed")
	}
	ctx := context.Background()
	status, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input: yamlInput(), Filter: model.Filter{Exclude: []string{"Excluded"}},
		Items: []string{engine.ItemTCPPing}, Backends: []string{"broken", "working"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.DispatchTask(ctx, status.TaskID); err != nil {
		t.Fatal(err)
	}
	status, _ = env.ctrl.Status(ctx, "alice", status.TaskID)
	if status.State != model.TaskPartial {
		t.Fatalf("state = %s", status.State)
	}
	if status.Failure == nil || status.Failure.Code != "executor_error" {
		t.Fatalf("failure = %+v", status.Failure)
	}
	if strings.Contains(status.Failure.Message, "secret") {
		t.Fatalf("failure leaked credential: %q", status.Failure.Message)
	}
	result, _ := env.ctrl.Result(ctx, "alice", status.TaskID)
	if len(result.Measurements) != 3 {
		t.Fatalf("working backend results = %d", len(result.Measurements))
	}
}

func TestReceiptDeduplicationAndStaleAttempt(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	ctx := context.Background()
	status, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input: yamlInput(), Filter: model.Filter{Exclude: []string{"Excluded"}},
		Items: []string{engine.ItemTCPPing}, Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	rec, err := env.ctrl.store.loadTask(status.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	measurement := func(value float64) model.Measurement {
		return model.Measurement{
			TaskID: status.TaskID, BackendID: "b1", NodeID: rec.Nodes[0].InstanceID,
			ItemID: engine.ItemTCPPing, Status: model.StatusSuccess, HasValue: true,
			Value: value, Attempt: 1,
		}
	}
	receipt := Receipt{
		TaskID: status.TaskID, BackendID: "b1", Attempt: 1,
		Measurements: []model.Measurement{measurement(5)}, Final: true,
	}
	applied, err := env.ctrl.ApplyReceipt(ctx, receipt)
	if err != nil || !applied {
		t.Fatalf("first receipt applied=%v err=%v", applied, err)
	}
	applied, err = env.ctrl.ApplyReceipt(ctx, receipt)
	if err != nil || applied {
		t.Fatalf("duplicate receipt applied=%v err=%v", applied, err)
	}
	result, _ := env.ctrl.Result(ctx, "alice", status.TaskID)
	if len(result.Measurements) != 1 || result.Measurements[0].Value != 5 {
		t.Fatalf("deduplicated measurements = %+v", result.Measurements)
	}

	// Stale attempt: a second backend keeps the task non-terminal so attempt 2
	// is recorded as current before attempt 1 arrives.
	env.registerBackend("b2", model.BackendOnline)
	setMaxBackends(t, env.ctrl, 2)
	stale, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input: yamlInput(), Filter: model.Filter{Exclude: []string{"Excluded"}},
		Items: []string{engine.ItemTCPPing}, Backends: []string{"b1", "b2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	staleRec, _ := env.ctrl.store.loadTask(stale.TaskID)
	makeReceipt := func(attempt int, value float64) Receipt {
		return Receipt{
			TaskID: stale.TaskID, BackendID: "b1", Attempt: attempt, Final: true,
			Measurements: []model.Measurement{{
				TaskID: stale.TaskID, BackendID: "b1", NodeID: staleRec.Nodes[0].InstanceID,
				ItemID: engine.ItemTCPPing, Status: model.StatusSuccess, HasValue: true,
				Value: value, Attempt: attempt,
			}},
		}
	}
	if applied, err := env.ctrl.ApplyReceipt(ctx, makeReceipt(2, 20)); err != nil || !applied {
		t.Fatalf("attempt 2 applied=%v err=%v", applied, err)
	}
	if applied, err := env.ctrl.ApplyReceipt(ctx, makeReceipt(1, 10)); err != nil || applied {
		t.Fatalf("stale attempt applied=%v err=%v", applied, err)
	}
	result, _ = env.ctrl.Result(ctx, "alice", stale.TaskID)
	found := false
	for _, m := range result.Measurements {
		if m.BackendID == "b1" && m.NodeID == staleRec.Nodes[0].InstanceID {
			found = true
			if m.Value != 20 || m.Attempt != 2 {
				t.Fatalf("stale attempt overwrote result: %+v", m)
			}
		}
	}
	if !found {
		t.Fatal("attempt 2 measurement missing")
	}

	if _, err := env.ctrl.ApplyReceipt(ctx, Receipt{
		TaskID: stale.TaskID, BackendID: "unknown", Attempt: 3, Final: true,
	}); !IsCode(err, CodeInvalid) {
		t.Fatalf("unknown backend receipt error = %v", err)
	}
}

func TestRecoveryRetriesUnstartedAndUnknownAttempts(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	ctx := context.Background()

	first, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input: yamlInput(), Filter: model.Filter{Exclude: []string{"Excluded"}},
		Items: []string{engine.ItemTCPPing}, Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctrl := env.reopen(false)
	if err := ctrl.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	status, _ := ctrl.Status(ctx, "alice", first.TaskID)
	if status.State != model.TaskCompleted {
		t.Fatalf("recovered pending task state = %s", status.State)
	}
	if env.executor("b1").calls() != 1 {
		t.Fatalf("executor calls = %d", env.executor("b1").calls())
	}

	// Simulate a process crash with a dispatch marked running.
	second, err := ctrl.Submit(ctx, "alice", SubmitRequest{
		Input: yamlInput(), Filter: model.Filter{Exclude: []string{"Excluded"}},
		Items: []string{engine.ItemTCPPing}, Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	rec, _ := ctrl.store.loadTask(second.TaskID)
	rec.Task.State = model.TaskRunning
	if err := ctrl.store.updateTask(rec, ctrl.now()); err != nil {
		t.Fatal(err)
	}
	if err := ctrl.store.setBackendRun(second.TaskID, "b1", RunRunning, 1, nil, ctrl.now()); err != nil {
		t.Fatal(err)
	}
	ctrl = env.reopen(false)
	if err := ctrl.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	request, ok := env.executor("b1").lastRequest()
	if !ok || request.TaskID != second.TaskID || request.Attempt != 2 {
		t.Fatalf("recovery request = %+v ok=%v", request, ok)
	}
	status, _ = ctrl.Status(ctx, "alice", second.TaskID)
	if status.State != model.TaskCompleted {
		t.Fatalf("retried task state = %s", status.State)
	}

	// An executor that still reports running must not be retried.
	third, err := ctrl.Submit(ctx, "alice", SubmitRequest{
		Input: yamlInput(), Filter: model.Filter{Exclude: []string{"Excluded"}},
		Items: []string{engine.ItemTCPPing}, Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	rec, _ = ctrl.store.loadTask(third.TaskID)
	rec.Task.State = model.TaskRunning
	_ = ctrl.store.updateTask(rec, ctrl.now())
	_ = ctrl.store.setBackendRun(third.TaskID, "b1", RunRunning, 1, nil, ctrl.now())
	fake := env.executor("b1")
	fake.statusFn = func(taskID, backendID string, attempt int) (worker.ExecStatus, error) {
		if taskID == third.TaskID {
			return worker.ExecStatus{State: worker.ExecRunning}, nil
		}
		return worker.ExecStatus{State: worker.ExecUnknown}, nil
	}
	before := fake.calls()
	ctrl = env.reopen(false)
	if err := ctrl.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	if fake.calls() != before {
		t.Fatalf("running attempt was retried: calls %d -> %d", before, fake.calls())
	}
	status, _ = ctrl.Status(ctx, "alice", third.TaskID)
	if status.State != model.TaskRunning {
		t.Fatalf("running task state = %s", status.State)
	}

	// A completed remote attempt is adopted from Status even when the result
	// does not repeat the task/backend identity.
	fourth, err := ctrl.Submit(ctx, "alice", SubmitRequest{
		Input: yamlInput(), Filter: model.Filter{Exclude: []string{"Excluded"}},
		Items: []string{engine.ItemTCPPing}, Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	fourthRec, _ := ctrl.store.loadTask(fourth.TaskID)
	fourthRec.Task.State = model.TaskRunning
	_ = ctrl.store.updateTask(fourthRec, ctrl.now())
	_ = ctrl.store.setBackendRun(fourth.TaskID, "b1", RunRunning, 1, nil, ctrl.now())
	fake.statusFn = func(taskID, backendID string, attempt int) (worker.ExecStatus, error) {
		switch taskID {
		case third.TaskID:
			return worker.ExecStatus{State: worker.ExecRunning}, nil
		case fourth.TaskID:
			return worker.ExecStatus{State: worker.ExecCompleted, Result: &worker.ExecResult{
				Measurements: []model.Measurement{{
					NodeID: fourthRec.Nodes[0].InstanceID, ItemID: engine.ItemTCPPing,
					Status: model.StatusSuccess, HasValue: true, Value: 42, Attempt: 1,
				}},
			}}, nil
		}
		return worker.ExecStatus{State: worker.ExecUnknown}, nil
	}
	before = fake.calls()
	ctrl = env.reopen(false)
	if err := ctrl.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	if fake.calls() != before {
		t.Fatalf("completed attempt was retried: calls %d -> %d", before, fake.calls())
	}
	result, err := ctrl.Result(ctx, "alice", fourth.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if result.State != model.TaskCompleted || len(result.Measurements) != 1 || result.Measurements[0].Value != 42 {
		t.Fatalf("adopted result = state %s measurements %+v", result.State, result.Measurements)
	}
	if result.Measurements[0].TaskID != fourth.TaskID || result.Measurements[0].BackendID != "b1" {
		t.Fatalf("adopted measurement identity = %+v", result.Measurements[0])
	}
}

func TestRulesAndRetest(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	ctx := context.Background()

	params := Params{LatencySamples: 3}
	filter := model.Filter{Exclude: []string{"Excluded"}}
	rule, err := env.ctrl.SaveRule(ctx, "alice", RuleInput{
		Name: "daily", Filter: filter, Items: []string{engine.ItemTCPPing},
		Backends: []string{"b1"}, Params: &params,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rule.Params.LatencySamples != 3 || len(rule.Items) != 1 {
		t.Fatalf("rule = %+v", rule)
	}

	first, err := env.ctrl.SubmitRule(ctx, "alice", rule.ID, yamlInput())
	if err != nil {
		t.Fatal(err)
	}
	rec, _ := env.ctrl.store.loadTask(first.TaskID)
	if rec.RuleID != rule.ID || rec.Params.LatencySamples != 3 || len(rec.Nodes) != 3 {
		t.Fatalf("rule task snapshot = %+v", rec)
	}
	if err := env.ctrl.DispatchTask(ctx, first.TaskID); err != nil {
		t.Fatal(err)
	}
	first, _ = env.ctrl.Status(ctx, "alice", first.TaskID)
	if first.State != model.TaskCompleted {
		t.Fatalf("rule task state = %s", first.State)
	}

	second, err := env.ctrl.Retest(ctx, "alice", first.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if second.TaskID == first.TaskID {
		t.Fatal("retest reused the original task id")
	}
	rec, _ = env.ctrl.store.loadTask(second.TaskID)
	if rec.RetryOf != first.TaskID || rec.Params.LatencySamples != 3 {
		t.Fatalf("retest snapshot = retry_of=%q params=%+v", rec.RetryOf, rec.Params)
	}
	if len(rec.Task.Filter.Exclude) != 1 || len(rec.Nodes) != 3 {
		t.Fatalf("retest conditions = %+v", rec.Task)
	}
	if err := env.ctrl.DispatchTask(ctx, second.TaskID); err != nil {
		t.Fatal(err)
	}
	second, _ = env.ctrl.Status(ctx, "alice", second.TaskID)
	if second.State != model.TaskCompleted {
		t.Fatalf("retest state = %s", second.State)
	}
	tasks, err := env.ctrl.Tasks(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 2 {
		t.Fatalf("task records = %d, want 2", len(tasks))
	}
}

func TestRetestRecordsInvalidSubscriptionFailure(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	ctx := context.Background()

	ok := true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !ok {
			http.Error(w, "subscription gone", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/yaml")
		_, _ = w.Write([]byte(nativeYAMLInput))
	}))
	defer server.Close()

	first, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input:  InputRequest{Kind: model.InputSubscriptionURL, Value: server.URL + "/sub"},
		Filter: model.Filter{Exclude: []string{"Excluded"}},
		Items:  []string{engine.ItemTCPPing}, Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.DispatchTask(ctx, first.TaskID); err != nil {
		t.Fatal(err)
	}
	first, _ = env.ctrl.Status(ctx, "alice", first.TaskID)
	if first.State != model.TaskCompleted {
		t.Fatalf("first subscription task state = %s", first.State)
	}
	rec, _ := env.ctrl.store.loadTask(first.TaskID)
	if rec.Input.Kind != model.InputSubscriptionURL || !strings.HasPrefix(rec.Input.Value, "http://") {
		t.Fatalf("stored subscription input = %+v", rec.Input)
	}
	if rec.Task.Input.Value != "http://"+strings.TrimPrefix(server.URL, "http://") {
		t.Fatalf("subscription snapshot was not redacted: %+v", rec.Task.Input)
	}

	ok = false
	second, err := env.ctrl.Retest(ctx, "alice", first.TaskID)
	if err != nil {
		t.Fatalf("retest: %v", err)
	}
	if second.State != model.TaskFailed {
		t.Fatalf("retest state = %s", second.State)
	}
	if second.Failure == nil || second.Failure.Code != importer.CodeSubscriptionFetch {
		t.Fatalf("retest failure = %+v", second.Failure)
	}
	first, _ = env.ctrl.Status(ctx, "alice", first.TaskID)
	if first.State != model.TaskCompleted {
		t.Fatalf("original task was modified: %s", first.State)
	}
}

func TestItemFailureReturnsPartialAndKeepsResults(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	fake := env.executor("b1")
	fake.runFn = func(req worker.ExecRequest) (worker.ExecResult, error) {
		result := defaultSuccessResult(req)
		for i := range result.Measurements {
			if result.Measurements[i].ItemID == engine.ItemTCPPing {
				result.Measurements[i].Status = model.StatusFailed
				result.Measurements[i].FailureOwner = model.OwnerNode
				result.Measurements[i].HasValue = false
				result.Measurements[i].Message = "node unreachable"
			}
		}
		return result, nil
	}
	ctx := context.Background()
	status, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input: yamlInput(), Filter: model.Filter{Exclude: []string{"Excluded"}},
		Items: []string{engine.ItemTCPPing, engine.ItemDownload}, Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.DispatchTask(ctx, status.TaskID); err != nil {
		t.Fatal(err)
	}
	status, _ = env.ctrl.Status(ctx, "alice", status.TaskID)
	if status.State != model.TaskPartial {
		t.Fatalf("state = %s", status.State)
	}
	result, _ := env.ctrl.Result(ctx, "alice", status.TaskID)
	failed, succeeded := 0, 0
	for _, m := range result.Measurements {
		switch m.ItemID {
		case engine.ItemTCPPing:
			failed++
			if m.Status != model.StatusFailed || m.Message != "node unreachable" {
				t.Fatalf("failed measurement = %+v", m)
			}
		case engine.ItemDownload:
			succeeded++
			if m.Status != model.StatusSuccess || !m.HasValue {
				t.Fatalf("successful measurement = %+v", m)
			}
		}
	}
	if failed != 3 || succeeded != 3 {
		t.Fatalf("measurement split failed=%d succeeded=%d", failed, succeeded)
	}
}

func TestProbeFinalReceiptAfterProgress(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	ctx := context.Background()
	status, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input: yamlInput(), Filter: model.Filter{Exclude: []string{"Excluded"}},
		Items: []string{engine.ItemTCPPing}, Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	rec, err := env.ctrl.store.loadTask(status.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	nodeID := rec.Nodes[0].InstanceID
	measurement := func(value float64) model.Measurement {
		return model.Measurement{
			TaskID: status.TaskID, BackendID: "b1", NodeID: nodeID,
			ItemID: engine.ItemTCPPing, Status: model.StatusSuccess, HasValue: true,
			Value: value, Attempt: 1,
		}
	}

	progress := Receipt{
		TaskID: status.TaskID, BackendID: "b1", Attempt: 1, Final: false,
		Measurements: []model.Measurement{measurement(1)},
	}
	if applied, err := env.ctrl.ApplyReceipt(ctx, progress); err != nil || !applied {
		t.Fatalf("progress receipt applied=%v err=%v", applied, err)
	}
	result, _ := env.ctrl.Result(ctx, "alice", status.TaskID)
	if len(result.Measurements) != 1 || result.Measurements[0].Value != 1 {
		t.Fatalf("progress measurements = %+v", result.Measurements)
	}

	// The terminal receipt of the same attempt must replace the progress value
	// and land the backend state even though the attempt number is unchanged.
	final := Receipt{
		TaskID: status.TaskID, BackendID: "b1", Attempt: 1, Final: true,
		Measurements: []model.Measurement{measurement(2)},
		Failure: &model.Failure{
			Code: "probe_final", Owner: model.OwnerBackend, TaskID: status.TaskID,
			BackendID: "b1", Message: "terminal receipt",
		},
	}
	if applied, err := env.ctrl.ApplyReceipt(ctx, final); err != nil || !applied {
		t.Fatalf("final receipt applied=%v err=%v", applied, err)
	}
	result, _ = env.ctrl.Result(ctx, "alice", status.TaskID)
	found := false
	for _, m := range result.Measurements {
		if m.NodeID == nodeID && m.ItemID == engine.ItemTCPPing {
			found = true
			if m.Value != 2 || m.Attempt != 1 {
				t.Fatalf("terminal measurement did not replace progress: %+v", m)
			}
		}
	}
	if !found {
		t.Fatal("terminal measurement missing")
	}
	if len(result.BackendRuns) != 1 || result.BackendRuns[0].State != RunFailed ||
		result.BackendRuns[0].Failure == nil || result.BackendRuns[0].Failure.Code != "probe_final" {
		t.Fatalf("backend run = %+v", result.BackendRuns)
	}
	if result.State != model.TaskPartial || result.Failure == nil || result.Failure.Code != "probe_final" {
		t.Fatalf("task aggregate = state %s failure %+v", result.State, result.Failure)
	}

	// A repeated terminal receipt and a late progress receipt of the same
	// attempt are both rejected and cannot change the stored result.
	if applied, err := env.ctrl.ApplyReceipt(ctx, final); err != nil || applied {
		t.Fatalf("duplicate final applied=%v err=%v", applied, err)
	}
	lateProgress := progress
	lateProgress.Measurements = []model.Measurement{measurement(99)}
	if applied, err := env.ctrl.ApplyReceipt(ctx, lateProgress); err != nil || applied {
		t.Fatalf("progress after final applied=%v err=%v", applied, err)
	}
	result, _ = env.ctrl.Result(ctx, "alice", status.TaskID)
	for _, m := range result.Measurements {
		if m.NodeID == nodeID && m.ItemID == engine.ItemTCPPing && m.Value != 2 {
			t.Fatalf("late receipt overwrote terminal value: %+v", m)
		}
	}
}

func TestProbeStaleAttemptAfterNewerProgress(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	env.registerBackend("b2", model.BackendOnline)
	setMaxBackends(t, env.ctrl, 2)
	ctx := context.Background()
	status, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input: yamlInput(), Filter: model.Filter{Exclude: []string{"Excluded"}},
		Items: []string{engine.ItemTCPPing}, Backends: []string{"b1", "b2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	rec, _ := env.ctrl.store.loadTask(status.TaskID)
	nodeID := rec.Nodes[0].InstanceID
	makeReceipt := func(attempt int, value float64, final bool) Receipt {
		return Receipt{
			TaskID: status.TaskID, BackendID: "b1", Attempt: attempt, Final: final,
			Measurements: []model.Measurement{{
				TaskID: status.TaskID, BackendID: "b1", NodeID: nodeID,
				ItemID: engine.ItemTCPPing, Status: model.StatusSuccess, HasValue: true,
				Value: value, Attempt: attempt,
			}},
		}
	}
	if applied, err := env.ctrl.ApplyReceipt(ctx, makeReceipt(2, 20, false)); err != nil || !applied {
		t.Fatalf("attempt 2 progress applied=%v err=%v", applied, err)
	}
	if applied, err := env.ctrl.ApplyReceipt(ctx, makeReceipt(1, 10, true)); err != nil || applied {
		t.Fatalf("stale attempt 1 final applied=%v err=%v", applied, err)
	}
	result, _ := env.ctrl.Result(ctx, "alice", status.TaskID)
	if len(result.Measurements) != 1 || result.Measurements[0].Value != 20 || result.Measurements[0].Attempt != 2 {
		t.Fatalf("stale attempt overwrote newer progress: %+v", result.Measurements)
	}
}

// currentAttemptMeasurements returns the reported measurements of one backend.
func currentAttemptMeasurements(result TaskResult, backendID string) []model.Measurement {
	var out []model.Measurement
	for _, m := range result.Measurements {
		if m.BackendID == backendID {
			out = append(out, m)
		}
	}
	return out
}

func measurementViews(list []model.Measurement) []string {
	out := make([]string, len(list))
	for i, m := range list {
		out[i] = fmt.Sprintf("%s/%s@%d=%v", m.NodeID, m.ItemID, m.Attempt, m.Value)
	}
	return out
}

// TestResultFiltersByCurrentAttempt covers a retest whose current attempt only
// reports part of the previous attempt's nodes, and a retest whose current
// attempt fails without values.
func TestResultFiltersByCurrentAttempt(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	env.registerBackend("b2", model.BackendOnline)
	setMaxBackends(t, env.ctrl, 2)
	ctx := context.Background()
	// b2 stays pending (no dispatch) so the task remains non-terminal across
	// the retests of b1.
	status := mustSubmit(t, env, "alice", []string{"b1", "b2"})
	rec, err := env.ctrl.store.loadTask(status.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rec.Nodes) < 2 {
		t.Fatalf("expected at least two nodes, got %d", len(rec.Nodes))
	}
	nodeOne, nodeTwo := rec.Nodes[0].InstanceID, rec.Nodes[1].InstanceID
	success := func(nodeID string, attempt int, value float64) model.Measurement {
		return model.Measurement{
			TaskID: status.TaskID, BackendID: "b1", NodeID: nodeID,
			ItemID: engine.ItemTCPPing, Status: model.StatusSuccess, HasValue: true,
			Value: value, Attempt: attempt,
		}
	}
	if applied, err := env.ctrl.ApplyReceipt(ctx, Receipt{
		TaskID: status.TaskID, BackendID: "b1", Attempt: 1, Final: true,
		Measurements: []model.Measurement{success(nodeOne, 1, 11), success(nodeTwo, 1, 12)},
	}); err != nil || !applied {
		t.Fatalf("attempt 1 applied=%v err=%v", applied, err)
	}

	// (a) Attempt 2 only reports nodeTwo.
	if applied, err := env.ctrl.ApplyReceipt(ctx, Receipt{
		TaskID: status.TaskID, BackendID: "b1", Attempt: 2, Final: true,
		Measurements: []model.Measurement{success(nodeTwo, 2, 22)},
	}); err != nil || !applied {
		t.Fatalf("attempt 2 applied=%v err=%v", applied, err)
	}
	result, err := env.ctrl.Result(ctx, "alice", status.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	got := currentAttemptMeasurements(result, "b1")
	if want := []string{nodeTwo + "/" + engine.ItemTCPPing + "@2=22"}; !slices.Equal(measurementViews(got), want) {
		t.Fatalf("retest result = %v, want only %v", measurementViews(got), want)
	}
	stored, err := env.ctrl.store.loadMeasurements(status.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored) != 1 || stored[0].Attempt != 2 || stored[0].Value != 22 {
		t.Fatalf("loadMeasurements mixed attempts: %+v", stored)
	}

	// (b) Attempt 3 fails without reporting values.
	failure := &model.Failure{
		Code: "probe_failed", Owner: model.OwnerBackend, TaskID: status.TaskID,
		BackendID: "b1", Message: "retest failed",
	}
	if applied, err := env.ctrl.ApplyReceipt(ctx, Receipt{
		TaskID: status.TaskID, BackendID: "b1", Attempt: 3, Final: true, Failure: failure,
	}); err != nil || !applied {
		t.Fatalf("attempt 3 applied=%v err=%v", applied, err)
	}
	result, err = env.ctrl.Result(ctx, "alice", status.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if got := currentAttemptMeasurements(result, "b1"); len(got) != 0 {
		t.Fatalf("failed retest exposed older values: %v", measurementViews(got))
	}
	var b1 BackendRun
	for _, run := range result.BackendRuns {
		if run.BackendID == "b1" {
			b1 = run
		}
	}
	if b1.State != RunFailed || b1.Attempt != 3 || b1.Failure == nil || b1.Failure.Code != "probe_failed" {
		t.Fatalf("backend run after failed retest = %+v", b1)
	}
}

// TestResultDoesNotMixAttemptsAcrossBackends verifies that every backend is
// filtered by its own current attempt, which may differ between backends.
func TestResultDoesNotMixAttemptsAcrossBackends(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	env.registerBackend("b2", model.BackendOnline)
	setMaxBackends(t, env.ctrl, 2)
	ctx := context.Background()
	status := mustSubmit(t, env, "alice", []string{"b1", "b2"})
	rec, err := env.ctrl.store.loadTask(status.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	nodeID := rec.Nodes[0].InstanceID
	makeReceipt := func(backendID string, attempt int, value float64) Receipt {
		return Receipt{
			TaskID: status.TaskID, BackendID: backendID, Attempt: attempt, Final: true,
			Measurements: []model.Measurement{{
				TaskID: status.TaskID, BackendID: backendID, NodeID: nodeID,
				ItemID: engine.ItemTCPPing, Status: model.StatusSuccess, HasValue: true,
				Value: value, Attempt: attempt,
			}},
		}
	}
	// b1 runs attempt 1 then retests at attempt 2; b2 stays on attempt 1.
	// Middle receipts are non-final so the task stays non-terminal until the
	// last one.
	for _, receipt := range []Receipt{
		nonFinal(makeReceipt("b1", 1, 11)),
		nonFinal(makeReceipt("b2", 1, 21)),
		makeReceipt("b1", 2, 12),
	} {
		if applied, err := env.ctrl.ApplyReceipt(ctx, receipt); err != nil || !applied {
			t.Fatalf("receipt %s@%d applied=%v err=%v", receipt.BackendID, receipt.Attempt, applied, err)
		}
	}
	result, err := env.ctrl.Result(ctx, "alice", status.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := measurementViews(currentAttemptMeasurements(result, "b1")), []string{nodeID + "/" + engine.ItemTCPPing + "@2=12"}; !slices.Equal(got, want) {
		t.Fatalf("b1 result = %v, want %v", got, want)
	}
	if got, want := measurementViews(currentAttemptMeasurements(result, "b2")), []string{nodeID + "/" + engine.ItemTCPPing + "@1=21"}; !slices.Equal(got, want) {
		t.Fatalf("b2 result = %v, want %v", got, want)
	}

	// The progress aggregate is likewise built only from current attempts:
	// b1 contributes one current measurement and b2 one, never b1's attempt 1.
	planned := len(rec.Nodes) * len(rec.Task.Selection.Selected)
	// b1's partially reported attempt 2 counts as done for the current rows
	// with the unreported slots failed; a mixed view would inflate the count.
	want := model.Progress{NodesDone: 1, NodesTotal: len(rec.Nodes), Total: 2 * planned, Done: 2, Failed: planned - 1}
	if got, err := env.ctrl.Status(ctx, "alice", status.TaskID); err != nil || !reflect.DeepEqual(got.Progress, want) {
		t.Fatalf("progress = %+v (err %v), want %+v", got.Progress, err, want)
	}
}

func nonFinal(receipt Receipt) Receipt {
	receipt.Final = false
	return receipt
}

func mustSubmit(t *testing.T, env *testEnv, actorID string, backends []string) model.TaskStatus {
	t.Helper()
	status, err := env.ctrl.Submit(context.Background(), actorID, SubmitRequest{
		Input: yamlInput(), Filter: model.Filter{Exclude: []string{"Excluded"}},
		Items: []string{engine.ItemTCPPing}, Backends: backends,
	})
	if err != nil {
		t.Fatal(err)
	}
	return status
}

func TestHeartbeatRedactsFailure(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	ctx := context.Background()
	view, err := env.ctrl.Heartbeat(ctx, "root", "b1", model.BackendOffline, &model.Failure{
		Code: "heartbeat_failed", Owner: model.OwnerBackend,
		Message: "probe failed password=secret token=abc",
	})
	if err != nil {
		t.Fatal(err)
	}
	if view.Failure == nil || strings.Contains(view.Failure.Message, "secret") || strings.Contains(view.Failure.Message, "abc") {
		t.Fatalf("heartbeat response leaked failure credentials: %+v", view.Failure)
	}
	views, err := env.ctrl.Backends(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if len(views) != 1 || views[0].Failure == nil || strings.Contains(views[0].Failure.Message, "secret") {
		t.Fatalf("backend view leaked failure credentials: %+v", views)
	}
	stored, err := env.ctrl.store.loadBackend("b1")
	if err != nil {
		t.Fatal(err)
	}
	if stored.Failure == nil || strings.Contains(stored.Failure.Message, "secret") {
		t.Fatalf("stored heartbeat failure was not redacted: %+v", stored.Failure)
	}
}

func TestBackendTargetsAreValidated(t *testing.T) {
	env := newTestEnv(t, false)
	ctx := context.Background()
	for name, targets := range map[string][]engine.Target{
		"missing url":     {{Purpose: "latency", URL: ""}},
		"unknown purpose": {{Purpose: "latencey", URL: "http://127.0.0.1:9"}},
		"non-http scheme": {{Purpose: "latency", URL: "socks5://127.0.0.1:9"}},
	} {
		_, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
			ID: name, Kind: model.BackendLocal, State: model.BackendOnline, Targets: targets,
		})
		if !IsCode(err, CodeInvalid) {
			t.Fatalf("register %s error = %v", name, err)
		}
	}
}

func TestSelectionUsesBackendTargets(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	ctx := context.Background()
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "latency-only", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{{Purpose: "latency", URL: "http://127.0.0.1:9"}},
	}); err != nil {
		t.Fatal(err)
	}
	items := []string{engine.ItemTCPPing, engine.ItemDownload}
	preview, err := env.ctrl.Preview(ctx, "alice", PreviewRequest{
		Input: yamlInput(), Items: items, Backends: []string{"latency-only"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !contains(preview.Selection.Selected, engine.ItemTCPPing) || contains(preview.Selection.Selected, engine.ItemDownload) {
		t.Fatalf("selected = %v", preview.Selection.Selected)
	}
	if !contains(preview.Unavailable, engine.ItemDownload) {
		t.Fatalf("unavailable = %v", preview.Unavailable)
	}
	if item, ok := preview.Selection.Item(engine.ItemDownload); !ok || item.Enabled {
		t.Fatalf("download item = %+v ok=%v", item, ok)
	}
	// Partially unsupported items degrade cleanly rather than failing the whole
	// task, while requesting only unavailable items or missing RequiredItems
	// still fails with CodeItemDisabled.
	degraded, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input: yamlInput(), Items: items, Backends: []string{"latency-only"},
	})
	if err != nil {
		t.Fatalf("degraded submit err = %v", err)
	}
	if err := env.ctrl.DispatchTask(ctx, degraded.TaskID); err != nil {
		t.Fatal(err)
	}
	degradedRes, err := env.ctrl.Result(ctx, "alice", degraded.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if degradedRes.State != model.TaskCompleted {
		t.Fatalf("degraded task state = %s, want completed", degradedRes.State)
	}
	unsupportedDL := 0
	for _, m := range degradedRes.Measurements {
		if m.ItemID == engine.ItemDownload && m.Status == model.StatusUnsupported {
			unsupportedDL++
		}
	}
	if unsupportedDL != len(degradedRes.NodeOrder) || len(degradedRes.NodeOrder) == 0 {
		t.Fatalf("unsupported download placeholders = %d, want %d", unsupportedDL, len(degradedRes.NodeOrder))
	}
	if _, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input: yamlInput(), Items: []string{engine.ItemDownload}, Backends: []string{"latency-only"},
	}); !IsCode(err, CodeItemDisabled) {
		t.Fatalf("submit with zero executable items error = %v", err)
	}
	if _, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input: yamlInput(), Items: items, RequiredItems: []string{engine.ItemDownload}, Backends: []string{"latency-only"},
	}); !IsCode(err, CodeItemDisabled) {
		t.Fatalf("submit with missing required item error = %v", err)
	}

	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "full", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{
			{Purpose: "latency", URL: "http://127.0.0.1:9"},
			{Purpose: "download", URL: "http://127.0.0.1:9/file", SizeBytes: 1024},
		},
	}); err != nil {
		t.Fatal(err)
	}
	preview, err = env.ctrl.Preview(ctx, "alice", PreviewRequest{
		Input: yamlInput(), Items: items, Backends: []string{"full"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(preview.Selection.Selected) != 2 {
		t.Fatalf("selected with full backend = %v", preview.Selection.Selected)
	}
}

func contains(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

func TestMultiBackendSameNodeResultsStayDistinct(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	env.registerBackend("b2", model.BackendOnline)
	setMaxBackends(t, env.ctrl, 2)
	for id, offset := range map[string]float64{"b1": 1, "b2": 2} {
		offset := offset
		env.executor(id).runFn = func(req worker.ExecRequest) (worker.ExecResult, error) {
			result := defaultSuccessResult(req)
			for i := range result.Measurements {
				result.Measurements[i].Value += offset
			}
			return result, nil
		}
	}
	ctx := context.Background()
	status, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input: yamlInput(), Filter: model.Filter{Include: []string{"JP"}},
		Items: []string{engine.ItemTCPPing}, Backends: []string{"b1", "b2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.DispatchTask(ctx, status.TaskID); err != nil {
		t.Fatal(err)
	}
	result, err := env.ctrl.Result(ctx, "alice", status.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if result.State != model.TaskCompleted || len(result.Measurements) != 2 {
		t.Fatalf("result = state %s measurements %d", result.State, len(result.Measurements))
	}
	nodeID := result.NodeOrder[0]
	first, ok := result.Find(nodeID, engine.ItemTCPPing, "b1")
	if !ok || first.Value != 1 {
		t.Fatalf("backend b1 measurement = %+v ok=%v", first, ok)
	}
	second, ok := result.Find(nodeID, engine.ItemTCPPing, "b2")
	if !ok || second.Value != 2 {
		t.Fatalf("backend b2 measurement = %+v ok=%v", second, ok)
	}
}

func TestBackendTargetsAndHeartbeatPersist(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	ctx := context.Background()
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "b1", Name: "backend one", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{
			{Purpose: "latency", URL: "http://127.0.0.1:9"},
			{Purpose: "download", URL: "http://127.0.0.1:9/file", SizeBytes: 1024},
		},
		MaxConcurrentNodes: 2,
	}); err != nil {
		t.Fatal(err)
	}
	loaded, err := env.ctrl.store.loadBackend("b1")
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Targets) != 2 || string(loaded.Targets[0].Purpose) != "latency" ||
		loaded.Targets[1].SizeBytes != 1024 || loaded.MaxConcurrentNodes != 2 {
		t.Fatalf("persisted backend targets = %+v", loaded)
	}

	before := loaded.LastSeen
	view, err := env.ctrl.Heartbeat(ctx, "root", "b1", model.BackendOffline, &model.Failure{
		Code: "heartbeat_timeout", Owner: model.OwnerBackend, Message: "last heartbeat timed out",
	})
	if err != nil {
		t.Fatal(err)
	}
	if view.State != model.BackendOffline || view.Failure == nil {
		t.Fatalf("heartbeat view = %+v", view)
	}
	if !view.LastSeen.Equal(before) {
		t.Fatalf("failed heartbeat changed last successful time: %v -> %v", before, view.LastSeen)
	}
	views, err := env.ctrl.Backends(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if len(views) != 1 || views[0].State != model.BackendOffline {
		t.Fatalf("backend views = %+v", views)
	}
}

func TestAutoDispatchRunsQueuedTask(t *testing.T) {
	env := newTestEnv(t, true)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	ctx := context.Background()
	status, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input: yamlInput(), Filter: model.Filter{Exclude: []string{"Excluded"}},
		Items: []string{engine.ItemTCPPing}, Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		current, err := env.ctrl.Status(ctx, "alice", status.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		if current.State.Terminal() {
			if current.State != model.TaskCompleted {
				t.Fatalf("auto dispatch state = %s failure=%+v", current.State, current.Failure)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("auto dispatch did not finish: %+v", current)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if env.executor("b1").calls() != 1 {
		t.Fatalf("executor calls = %d", env.executor("b1").calls())
	}
}
