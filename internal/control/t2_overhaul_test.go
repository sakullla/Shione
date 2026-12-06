package control

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/report"
	"github.com/tideecho/tideecho/internal/worker"
)

func doAuthedJSON(t *testing.T, handler http.Handler, actor, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var rBody io.Reader
	if body != "" {
		rBody = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rBody)
	if actor != "" {
		req.Header.Set(UserHeader, actor)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	return w
}

func TestRetestFailedOnlyAndEmptyBody(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice", "bob")
	env.registerBackend("b1", model.BackendOnline)

	// Subscription server that only works on first fetch, proving failed_only
	// retest uses persisted task_nodes snapshots rather than re-fetching input.
	var subFetches atomic.Int32
	subServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := subFetches.Add(1)
		if n > 1 && r.URL.Query().Get("fail_after_first") == "1" {
			http.Error(w, "gone", http.StatusGone)
			return
		}
		_, _ = w.Write([]byte(nativeYAMLInput))
	}))
	defer subServer.Close()

	// Make executor fail the 2nd node ("US Node" #2) and omit the 3rd node ("JP Node"),
	// while passing node 0 and node 3.
	exec := env.executor("b1")
	exec.runFn = func(req worker.ExecRequest) (worker.ExecResult, error) {
		res := defaultSuccessResult(req)
		if len(req.Nodes) == 4 {
			var filtered []model.Measurement
			for _, m := range res.Measurements {
				switch m.NodeID {
				case req.Nodes[1].InstanceID:
					m.Status = model.StatusFailed
					m.HasValue = false
					m.Value = 0
					m.Message = "timeout"
					filtered = append(filtered, m)
				case req.Nodes[2].InstanceID:
					// Omit observation entirely -> missing observation counts as failed.
				default:
					filtered = append(filtered, m)
				}
			}
			res.Measurements = filtered
		}
		return res, nil
	}

	origStatus, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input:    InputRequest{Kind: model.InputSubscriptionURL, Value: subServer.URL + "?fail_after_first=1"},
		Backends: []string{"b1"},
		Items:    []string{engine.ItemTCPPing},
	})
	if err != nil {
		t.Fatalf("submit original task: %v", err)
	}
	if err := env.ctrl.DispatchTask(ctx, origStatus.TaskID); err != nil {
		t.Fatal(err)
	}

	fixedNow := time.Date(2026, 12, 5, 10, 30, 0, 0, time.UTC)
	env.ctrl.now = func() time.Time { return fixedNow }

	api := NewServer(env.ctrl, HeaderAuthenticator()).Handler()

	// Non-initiator is forbidden from failed_only retest.
	w := doAuthedJSON(t, api, "bob", http.MethodPost, "/v1/tasks/"+origStatus.TaskID+"/retest", `{"failed_only":true}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("non-initiator failed_only retest: got %d %s", w.Code, w.Body)
	}

	// Invalid JSON body is rejected with 400.
	w = doAuthedJSON(t, api, "alice", http.MethodPost, "/v1/tasks/"+origStatus.TaskID+"/retest", `{invalid`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid JSON retest: got %d %s", w.Code, w.Body)
	}

	// failed_only retest uses persisted task_nodes (does NOT re-fetch subscription URL).
	fetchesBefore := subFetches.Load()
	w = doAuthedJSON(t, api, "alice", http.MethodPost, "/v1/tasks/"+origStatus.TaskID+"/retest", `{"failed_only":true}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("failed_only retest: got %d %s", w.Code, w.Body)
	}
	if subFetches.Load() != fetchesBefore {
		t.Fatalf("failed_only retest unexpectedly re-fetched subscription URL")
	}
	var failedRetest model.TaskStatus
	if err := json.Unmarshal(w.Body.Bytes(), &failedRetest); err != nil {
		t.Fatal(err)
	}
	retestRec, err := env.ctrl.store.loadTask(failedRetest.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if retestRec.RetryOf != origStatus.TaskID || len(retestRec.Nodes) != 2 || retestRec.Task.FilteredNodes != 2 {
		t.Fatalf("unexpected failed_only task record: retry_of=%q nodes=%d filtered=%d", retestRec.RetryOf, len(retestRec.Nodes), retestRec.Task.FilteredNodes)
	}
	if retestRec.Nodes[0].Port != 1081 || retestRec.Nodes[1].Port != 1082 {
		t.Fatalf("wrong failed node snapshots selected: ports=%d,%d", retestRec.Nodes[0].Port, retestRec.Nodes[1].Port)
	}

	// Dispatch the failed_only retest so all 2 nodes succeed -> subsequent failed_only retest returns 400.
	if err := env.ctrl.DispatchTask(ctx, failedRetest.TaskID); err != nil {
		t.Fatal(err)
	}
	w = doAuthedJSON(t, api, "alice", http.MethodPost, "/v1/tasks/"+failedRetest.TaskID+"/retest", `{"failed_only":true}`)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "no failed nodes to retest") {
		t.Fatalf("zero failed nodes retest: got %d %s", w.Code, w.Body)
	}

	// Empty-body full retest still works identically to before (re-reads original input).
	fullTask, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input:    yamlInput(),
		Backends: []string{"b1"},
		Items:    []string{engine.ItemTCPPing},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.DispatchTask(ctx, fullTask.TaskID); err != nil {
		t.Fatal(err)
	}
	w = doAuthedJSON(t, api, "alice", http.MethodPost, "/v1/tasks/"+fullTask.TaskID+"/retest", "")
	if w.Code != http.StatusCreated {
		t.Fatalf("empty-body full retest: got %d %s", w.Code, w.Body)
	}
	var fullRetest model.TaskStatus
	if err := json.Unmarshal(w.Body.Bytes(), &fullRetest); err != nil {
		t.Fatal(err)
	}
	fullRec, err := env.ctrl.store.loadTask(fullRetest.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if fullRec.Task.FilteredNodes != 4 || len(fullRec.Nodes) != 4 {
		t.Fatalf("empty-body full retest expected 4 nodes, got filtered=%d nodes=%d", fullRec.Task.FilteredNodes, len(fullRec.Nodes))
	}

	// Quota enforcement still applies to failed_only retest.
	if err := env.ctrl.SetPersonalLimits(ctx, "root", "alice", GroupLimits{Tasks: 1, UploadBytes: -1, DownloadBytes: -1}); err != nil {
		t.Fatal(err)
	}
	w = doAuthedJSON(t, api, "alice", http.MethodPost, "/v1/tasks/"+origStatus.TaskID+"/retest", `{"failed_only":true}`)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), CodeQuotaExceeded) {
		t.Fatalf("quota-exceeded failed_only retest: got %d %s", w.Code, w.Body)
	}
	if err := env.ctrl.SetPersonalLimits(ctx, "root", "alice", GroupLimits{Tasks: -1, UploadBytes: -1, DownloadBytes: -1}); err != nil {
		t.Fatal(err)
	}

	// Zero-retention (ephemeral) task returns 404 for initiator and 403 for non-initiator.
	ephemeralTask, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input:     yamlInput(),
		Backends:  []string{"b1"},
		Items:     []string{engine.ItemTCPPing},
		Ephemeral: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.DispatchTask(ctx, ephemeralTask.TaskID); err != nil {
		t.Fatal(err)
	}
	w = doAuthedJSON(t, api, "alice", http.MethodPost, "/v1/tasks/"+ephemeralTask.TaskID+"/retest", `{"failed_only":true}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("zero-retention failed_only retest for initiator: got %d %s", w.Code, w.Body)
	}
	w = doAuthedJSON(t, api, "bob", http.MethodPost, "/v1/tasks/"+ephemeralTask.TaskID+"/retest", `{"failed_only":true}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("zero-retention failed_only retest for non-initiator: got %d %s", w.Code, w.Body)
	}

	// Missing task ID returns 404.
	w = doAuthedJSON(t, api, "alice", http.MethodPost, "/v1/tasks/task_missing/retest", `{"failed_only":true}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing task failed_only retest: got %d %s", w.Code, w.Body)
	}
}

func TestBatchDeleteTasksQuotaConservationAndSkipping(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice", "bob")
	env.registerBackend("b1", model.BackendOnline)

	// Enable per-backend quota and metered download executor so both task count and
	// per-backend byte usage conservation are verified across batch-delete.
	env.executors["b1"] = &meteredStub{}
	if _, err := env.ctrl.SetQuota(ctx, "root", QuotaInput{
		Scope:     "*",
		BackendID: "b1",
		Limits:    GroupLimits{Tasks: 100, UploadBytes: 1 << 30, DownloadBytes: 1 << 30},
	}); err != nil {
		t.Fatal(err)
	}

	submitDownload := func(actor string) model.TaskStatus {
		t.Helper()
		capBytes := model.PayloadBytes{DownloadBytes: 128}
		st, err := env.ctrl.Submit(ctx, actor, SubmitRequest{
			Input:        yamlInput(),
			Backends:     []string{"b1"},
			Items:        []string{engine.ItemDownload},
			PerNodeLimit: &capBytes,
		})
		if err != nil {
			t.Fatalf("submit download for %s: %v", actor, err)
		}
		return st
	}

	// Create 2 completed tasks for alice, 1 active (pending) task for alice, and 1 completed task for bob.
	t1 := submitDownload("alice")
	if err := env.ctrl.DispatchTask(ctx, t1.TaskID); err != nil {
		t.Fatal(err)
	}
	t2 := submitDownload("alice")
	if err := env.ctrl.DispatchTask(ctx, t2.TaskID); err != nil {
		t.Fatal(err)
	}
	activeTask := submitDownload("alice") // stays pending
	bobTask := submitDownload("bob")
	if err := env.ctrl.DispatchTask(ctx, bobTask.TaskID); err != nil {
		t.Fatal(err)
	}

	usageBefore, err := env.ctrl.Usage(ctx, "alice", "")
	if err != nil {
		t.Fatal(err)
	}
	adminUsageBefore, err := env.ctrl.Usage(ctx, "root", "")
	if err != nil {
		t.Fatal(err)
	}
	if usageBefore.Used.Tasks == 0 || usageBefore.Used.DownloadBytes == 0 {
		t.Fatalf("expected non-zero baseline usage, got %+v", usageBefore.Used)
	}

	fixedNow := time.Date(2026, 12, 5, 10, 30, 0, 0, time.UTC)
	env.ctrl.now = func() time.Time { return fixedNow }

	api := NewServer(env.ctrl, HeaderAuthenticator()).Handler()

	// Empty task_ids -> 400.
	w := doAuthedJSON(t, api, "alice", http.MethodPost, "/v1/tasks/batch-delete", `{"task_ids":[]}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("empty batch-delete: got %d %s", w.Code, w.Body)
	}

	// > 200 task_ids -> 400.
	tooMany := make([]string, MaxBatchDeleteTasks+1)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("task_%d", i)
	}
	rawTooMany, _ := json.Marshal(map[string]any{"task_ids": tooMany})
	w = doAuthedJSON(t, api, "alice", http.MethodPost, "/v1/tasks/batch-delete", string(rawTooMany))
	if w.Code != http.StatusBadRequest {
		t.Fatalf(">200 batch-delete: got %d %s", w.Code, w.Body)
	}

	// Batch delete: t1, t2 (deleted), activeTask, bobTask, missing_id (skipped).
	payload, _ := json.Marshal(map[string]any{
		"task_ids": []string{t1.TaskID, t2.TaskID, t1.TaskID, activeTask.TaskID, bobTask.TaskID, "task_missing"},
	})
	w = doAuthedJSON(t, api, "alice", http.MethodPost, "/v1/tasks/batch-delete", string(payload))
	if w.Code != http.StatusOK {
		t.Fatalf("batch-delete: got %d %s", w.Code, w.Body)
	}
	var res BatchDeleteResult
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.Deleted != 2 {
		t.Fatalf("expected deleted=2, got %+v", res)
	}
	for _, wantSkip := range []string{activeTask.TaskID, bobTask.TaskID, "task_missing"} {
		if !slices.Contains(res.Skipped, wantSkip) {
			t.Fatalf("expected %q in skipped, got %+v", wantSkip, res.Skipped)
		}
	}

	// Verify deleted tasks are gone while activeTask and bobTask still exist.
	if _, err := env.ctrl.Status(ctx, "alice", t1.TaskID); !IsCode(err, CodeNotFound) {
		t.Fatalf("t1 should be deleted: %v", err)
	}
	if _, err := env.ctrl.Status(ctx, "alice", t2.TaskID); !IsCode(err, CodeNotFound) {
		t.Fatalf("t2 should be deleted: %v", err)
	}
	if _, err := env.ctrl.Status(ctx, "alice", activeTask.TaskID); err != nil {
		t.Fatalf("activeTask should survive: %v", err)
	}
	if _, err := env.ctrl.Status(ctx, "bob", bobTask.TaskID); err != nil {
		t.Fatalf("bobTask should survive: %v", err)
	}

	// Verify monthly space usage and per-backend usage are strictly conserved.
	usageAfter, err := env.ctrl.Usage(ctx, "alice", "")
	if err != nil {
		t.Fatal(err)
	}
	if usageAfter.Used != usageBefore.Used {
		t.Fatalf("space usage changed after batch-delete: before=%+v after=%+v", usageBefore.Used, usageAfter.Used)
	}
	if len(usageBefore.Backends) != len(usageAfter.Backends) || len(usageAfter.Backends) == 0 {
		t.Fatalf("backend usage entries mismatch: before=%+v after=%+v", usageBefore.Backends, usageAfter.Backends)
	}
	if usageAfter.Backends[0].ScopeUsed != usageBefore.Backends[0].ScopeUsed {
		t.Fatalf("per-backend usage changed after batch-delete: before=%+v after=%+v", usageBefore.Backends[0].ScopeUsed, usageAfter.Backends[0].ScopeUsed)
	}
	adminUsageAfter, err := env.ctrl.Usage(ctx, "root", "")
	if err != nil {
		t.Fatal(err)
	}
	if adminUsageAfter.Backends[0].TotalUsed == nil || adminUsageBefore.Backends[0].TotalUsed == nil ||
		*adminUsageAfter.Backends[0].TotalUsed != *adminUsageBefore.Backends[0].TotalUsed {
		t.Fatalf("instance-wide backend total usage changed after batch-delete: before=%+v after=%+v", adminUsageBefore.Backends[0].TotalUsed, adminUsageAfter.Backends[0].TotalUsed)
	}
}

func TestDeleteRuleClearsDanglingDefaultRulePreference(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)

	r1, err := env.ctrl.SaveRule(ctx, "alice", RuleInput{
		Name: "primary", Items: []string{engine.ItemTCPPing}, Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	r2, err := env.ctrl.SaveRule(ctx, "alice", RuleInput{
		Name: "secondary", Items: []string{engine.ItemTCPPing}, Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := env.ctrl.SaveUserPreferences(ctx, "alice", UserPreferences{
		DefaultRuleID: r1.ID,
		LastItems:     []string{engine.ItemTCPPing},
		ReportPrefs:   model.ReportPreferences{Theme: model.ReportThemeDark, HideColumns: []string{}},
	}); err != nil {
		t.Fatal(err)
	}

	// Deleting unrelated rule r2 keeps alice's default_rule_id intact.
	if err := env.ctrl.DeleteRule(ctx, "alice", r2.ID); err != nil {
		t.Fatal(err)
	}
	prefs, err := env.ctrl.GetUserPreferences(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if prefs.DefaultRuleID != r1.ID {
		t.Fatalf("deleting unrelated rule cleared default_rule_id: %+v", prefs)
	}

	// Deleting r1 clears default_rule_id while preserving all other preference fields.
	if err := env.ctrl.DeleteRule(ctx, "alice", r1.ID); err != nil {
		t.Fatal(err)
	}
	prefs, err = env.ctrl.GetUserPreferences(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if prefs.DefaultRuleID != "" {
		t.Fatalf("expected dangling default_rule_id to be cleared, got %q", prefs.DefaultRuleID)
	}
	if !slices.Equal(prefs.LastItems, []string{engine.ItemTCPPing}) || prefs.ReportPrefs.Theme != model.ReportThemeDark || prefs.ReportPrefs.HideColumns == nil {
		t.Fatalf("other preference fields were damaged: %+v", prefs)
	}
}

func TestAdminScriptsCRUDAndBuiltinProtection(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	fixedNow := time.Date(2026, 12, 5, 10, 30, 0, 0, time.UTC)
	env.ctrl.now = func() time.Time { return fixedNow }

	api := NewServer(env.ctrl, HeaderAuthenticator()).Handler()

	// Create a custom script.
	created, err := env.ctrl.AddScript(ctx, "root", ScriptInput{
		ID:             "custom_echo",
		Name:           "Custom Echo",
		Version:        "1.0",
		Description:    "initial description",
		ItemID:         "script.custom_echo",
		TimeoutSeconds: 12,
		Enabled:        false,
		Source:         "function Export() { return { status: 'success' }; }",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Non-admin is forbidden on GET/PUT/DELETE.
	for _, tc := range []struct {
		method string
		body   string
	}{
		{http.MethodGet, ""},
		{http.MethodPut, `{"name":"Hack"}`},
		{http.MethodDelete, ""},
	} {
		w := doAuthedJSON(t, api, "alice", tc.method, "/v1/admin/scripts/"+created.ID, tc.body)
		if w.Code != http.StatusForbidden {
			t.Fatalf("non-admin %s script: got %d %s", tc.method, w.Code, w.Body)
		}
	}

	// GET /v1/admin/scripts/{id} returns full detail including source code.
	w := doAuthedJSON(t, api, "root", http.MethodGet, "/v1/admin/scripts/"+created.ID, "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET script: got %d %s", w.Code, w.Body)
	}
	var detail ScriptDetail
	if err := json.Unmarshal(w.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.ID != created.ID || detail.Code != "function Export() { return { status: 'success' }; }" || detail.TimeoutSeconds != 12 || detail.Builtin {
		t.Fatalf("unexpected custom script detail: %+v", detail)
	}

	// GET built-in script shows builtin: true and its code.
	w = doAuthedJSON(t, api, "root", http.MethodGet, "/v1/admin/scripts/"+engine.ExampleExportScriptID, "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET builtin script: got %d %s", w.Code, w.Body)
	}
	var builtinDetail ScriptDetail
	if err := json.Unmarshal(w.Body.Bytes(), &builtinDetail); err != nil {
		t.Fatal(err)
	}
	if !builtinDetail.Builtin || strings.TrimSpace(builtinDetail.Code) == "" {
		t.Fatalf("unexpected builtin script detail: %+v", builtinDetail)
	}

	// PUT /v1/admin/scripts/{id} updates name, description, and code.
	w = doAuthedJSON(t, api, "root", http.MethodPut, "/v1/admin/scripts/"+created.ID,
		`{"name":"Updated Echo","description":"new desc","code":"function Export() { return { status: 'success', text: 'v2' }; }","enabled":true}`)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT script: got %d %s", w.Code, w.Body)
	}
	var updated ScriptDetail
	if err := json.Unmarshal(w.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}
	if updated.Name != "Updated Echo" || updated.Description != "new desc" || !updated.Enabled || !strings.Contains(updated.Code, "v2") {
		t.Fatalf("unexpected updated script: %+v", updated)
	}

	// PUT with empty code -> 400; missing script -> 404.
	w = doAuthedJSON(t, api, "root", http.MethodPut, "/v1/admin/scripts/"+created.ID, `{"code":"   "}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("PUT empty code: got %d %s", w.Code, w.Body)
	}
	w = doAuthedJSON(t, api, "root", http.MethodGet, "/v1/admin/scripts/missing_script", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("GET missing script: got %d %s", w.Code, w.Body)
	}

	// DELETE built-in script is rejected with 409 Conflict.
	w = doAuthedJSON(t, api, "root", http.MethodDelete, "/v1/admin/scripts/"+engine.ExampleExportScriptID, "")
	if w.Code != http.StatusConflict {
		t.Fatalf("DELETE builtin script: expected 409, got %d %s", w.Code, w.Body)
	}

	// DELETE custom script succeeds and removes it.
	w = doAuthedJSON(t, api, "root", http.MethodDelete, "/v1/admin/scripts/"+created.ID, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"deleted":true`) {
		t.Fatalf("DELETE custom script: got %d %s", w.Code, w.Body)
	}
	w = doAuthedJSON(t, api, "root", http.MethodGet, "/v1/admin/scripts/"+created.ID, "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("GET deleted script: expected 404, got %d %s", w.Code, w.Body)
	}
}

func TestAdminTestTargetEndpoint(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	fixedNow := time.Date(2026, 12, 5, 10, 30, 0, 0, time.UTC)
	env.ctrl.now = func() time.Time { return fixedNow }

	api := NewServer(env.ctrl, HeaderAuthenticator()).Handler()

	// Save one baseline target to prove TestTarget never modifies stored settings.
	if _, err := env.ctrl.SaveTargets(ctx, "root", []TargetSpec{
		{Purpose: "latency", URL: "https://baseline.example/204"},
	}); err != nil {
		t.Fatal(err)
	}

	var gotHeader, gotRange, gotMethod string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeader = r.Header.Get("X-Probe-Test")
		gotRange = r.Header.Get("Range")
		gotMethod = r.Method
		switch r.URL.Path {
		case "/ok":
			w.WriteHeader(http.StatusNoContent)
		case "/down":
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write([]byte("chunk"))
		case "/up":
			w.WriteHeader(http.StatusOK)
		case "/err503":
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srv.Close()

	// Non-admin -> 403.
	w := doAuthedJSON(t, api, "alice", http.MethodPost, "/v1/admin/settings/targets/test",
		fmt.Sprintf(`{"purpose":"latency","url":%q}`, srv.URL+"/ok"))
	if w.Code != http.StatusForbidden {
		t.Fatalf("non-admin target test: got %d %s", w.Code, w.Body)
	}

	// Successful latency target with custom header.
	w = doAuthedJSON(t, api, "root", http.MethodPost, "/v1/admin/settings/targets/test",
		fmt.Sprintf(`{"purpose":"latency","url":%q,"http_header":"X-Probe-Test: ok-1"}`, srv.URL+"/ok"))
	if w.Code != http.StatusOK {
		t.Fatalf("target test /ok: got %d %s", w.Code, w.Body)
	}
	var res TargetTestResult
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if !res.OK || res.StatusCode != http.StatusNoContent || res.Error != "" || gotHeader != "ok-1" {
		t.Fatalf("unexpected /ok result: %+v header=%q", res, gotHeader)
	}

	// Download target sets bounded Range header.
	w = doAuthedJSON(t, api, "root", http.MethodPost, "/v1/admin/settings/targets/test",
		fmt.Sprintf(`{"purpose":"download","url":%q}`, srv.URL+"/down"))
	if w.Code != http.StatusOK {
		t.Fatalf("target test /down: got %d %s", w.Code, w.Body)
	}
	if gotMethod != http.MethodGet || gotRange != "bytes=0-1023" {
		t.Fatalf("download target probe method=%q range=%q", gotMethod, gotRange)
	}

	// Upload target uses empty POST.
	w = doAuthedJSON(t, api, "root", http.MethodPost, "/v1/admin/settings/targets/test",
		fmt.Sprintf(`{"purpose":"upload","url":%q}`, srv.URL+"/up"))
	if w.Code != http.StatusOK || gotMethod != http.MethodPost {
		t.Fatalf("upload target probe: code=%d method=%q body=%s", w.Code, gotMethod, w.Body)
	}

	// 503 endpoint returns ok=false, status_code=503.
	w = doAuthedJSON(t, api, "root", http.MethodPost, "/v1/admin/settings/targets/test",
		fmt.Sprintf(`{"purpose":"latency","url":%q}`, srv.URL+"/err503"))
	if w.Code != http.StatusOK {
		t.Fatalf("target test /err503: got %d %s", w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.OK || res.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected ok=false status=503, got %+v", res)
	}

	// Slow endpoint honors bounded timeout / context cancellation.
	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer slowSrv.Close()
	shortCtx, cancel := context.WithTimeout(ctx, 80*time.Millisecond)
	defer cancel()
	timeoutRes, err := env.ctrl.TestTarget(shortCtx, "root", TargetSpec{Purpose: "latency", URL: slowSrv.URL})
	if err != nil || timeoutRes.OK || timeoutRes.Error == "" {
		t.Fatalf("expected bounded timeout error result, got res=%+v err=%v", timeoutRes, err)
	}

	// Invalid spec -> 400.
	w = doAuthedJSON(t, api, "root", http.MethodPost, "/v1/admin/settings/targets/test",
		`{"purpose":"latency","url":"ftp://bad.example/file"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid target scheme: got %d %s", w.Code, w.Body)
	}

	// Verify stored targets were NOT modified.
	stored, ok, err := env.ctrl.LoadStoredTargets(ctx)
	if err != nil || !ok || len(stored) != 1 || stored[0].URL != "https://baseline.example/204" {
		t.Fatalf("TestTarget mutated stored targets: ok=%v err=%v targets=%+v", ok, err, stored)
	}
}

func TestAuditActorNameAndFilters(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.registerBackend("b1", model.BackendOnline)

	// Create named admin account and a named web account bound to Telegram 7001.
	alice, err := env.ctrl.CreateAccount(ctx, "root", AccountInput{
		Username: "alice_login",
		Password: "alice-password",
		Name:     "Alice Ops",
		Grant:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := linkIdentitiesForTest(t, env.ctrl, alice.ID, "7001"); err != nil {
		t.Fatal(err)
	}

	// Set up a group where 7001 (bound to alice / "Alice Ops") is group admin.
	g, err := env.ctrl.AllocateGroup(ctx, "root", GroupAllocation{
		ID: "-2001", Name: "Ops Group", Enabled: true, Backends: []string{"b1"},
		Limits: GroupLimits{Tasks: 10, UploadBytes: -1, DownloadBytes: -1},
	})
	if err != nil {
		t.Fatal(err)
	}
	env.ctrl.SetGroupMemberVerifier(func(_ context.Context, group, tg string) (GroupMembership, error) {
		if group == "-2001" && tg == "7001" {
			return GroupMembership{Member: true, Admin: true}, nil
		}
		return GroupMembership{}, nil
	})
	if _, err := env.ctrl.ConfigureGroup(ctx, alice.ID, g.ID, g.Policy); err != nil {
		t.Fatal(err)
	}
	if _, _, err := env.ctrl.SetRetentionDays(ctx, "root", 14); err != nil {
		t.Fatal(err)
	}

	fixedNow := time.Date(2026, 12, 5, 10, 30, 0, 0, time.UTC)
	env.ctrl.now = func() time.Time { return fixedNow }

	api := NewServer(env.ctrl, HeaderAuthenticator()).Handler()

	// Default admin audit returns JSON array with actor_name populated.
	w := doAuthedJSON(t, api, "root", http.MethodGet, "/v1/admin/audit", "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET admin audit: got %d %s", w.Code, w.Body)
	}
	var all []AuditEntry
	if err := json.Unmarshal(w.Body.Bytes(), &all); err != nil {
		t.Fatalf("admin audit must remain array-compatible: %v (%s)", err, w.Body)
	}
	if len(all) < 3 {
		t.Fatalf("expected >= 3 audit entries, got %d", len(all))
	}
	for _, e := range all {
		if e.ActorName == "" {
			t.Fatalf("expected actor_name populated on every entry, got %+v", e)
		}
	}

	// Filter by exact action.
	w = doAuthedJSON(t, api, "root", http.MethodGet, "/v1/admin/audit?action=settings.retention", "")
	if w.Code != http.StatusOK {
		t.Fatalf("audit action filter: got %d %s", w.Code, w.Body)
	}
	var retentionOnly []AuditEntry
	if err := json.Unmarshal(w.Body.Bytes(), &retentionOnly); err != nil {
		t.Fatal(err)
	}
	if len(retentionOnly) != 1 || retentionOnly[0].Action != "settings.retention" {
		t.Fatalf("unexpected action filter results: %+v", retentionOnly)
	}

	// Filter by action category prefix ("settings").
	w = doAuthedJSON(t, api, "root", http.MethodGet, "/v1/admin/audit?action=settings", "")
	if w.Code != http.StatusOK {
		t.Fatalf("audit action prefix filter: got %d %s", w.Code, w.Body)
	}
	var settingsOnly []AuditEntry
	if err := json.Unmarshal(w.Body.Bytes(), &settingsOnly); err != nil {
		t.Fatal(err)
	}
	if len(settingsOnly) == 0 {
		t.Fatal("expected settings prefix filter to match settings.retention")
	}
	for _, e := range settingsOnly {
		if !strings.HasPrefix(e.Action, "settings.") {
			t.Fatalf("unexpected non-settings entry: %+v", e)
		}
	}

	// Filter by actor name ("Alice Ops") and username ("alice_login").
	for _, actorParam := range []string{"Alice+Ops", "alice_login", alice.ID} {
		w = doAuthedJSON(t, api, "root", http.MethodGet, "/v1/admin/audit?actor="+actorParam, "")
		if w.Code != http.StatusOK {
			t.Fatalf("audit actor=%s: got %d %s", actorParam, w.Code, w.Body)
		}
		var byActor []AuditEntry
		if err := json.Unmarshal(w.Body.Bytes(), &byActor); err != nil {
			t.Fatal(err)
		}
		if len(byActor) == 0 {
			t.Fatalf("expected entries for actor=%s", actorParam)
		}
		for _, e := range byActor {
			if e.ActorName != "Alice Ops" {
				t.Fatalf("expected actor_name 'Alice Ops', got %+v", e)
			}
		}
	}

	// Filter by free-text q matching actor_name.
	w = doAuthedJSON(t, api, "root", http.MethodGet, "/v1/admin/audit?q=alice+ops", "")
	if w.Code != http.StatusOK {
		t.Fatalf("audit q filter: got %d %s", w.Code, w.Body)
	}
	var searched []AuditEntry
	if err := json.Unmarshal(w.Body.Bytes(), &searched); err != nil {
		t.Fatal(err)
	}
	if len(searched) == 0 {
		t.Fatal("expected q=alice ops to match Alice Ops entries")
	}

	// Pagination with limit & offset.
	w1 := doAuthedJSON(t, api, "root", http.MethodGet, "/v1/admin/audit?limit=2&offset=0", "")
	w2 := doAuthedJSON(t, api, "root", http.MethodGet, "/v1/admin/audit?limit=2&offset=2", "")
	var page1, page2 []AuditEntry
	_ = json.Unmarshal(w1.Body.Bytes(), &page1)
	_ = json.Unmarshal(w2.Body.Bytes(), &page2)
	if len(page1) != 2 || len(page2) == 0 || page1[0].Action != all[0].Action || page2[0].Action != all[2].Action {
		t.Fatalf("pagination mismatch: all=%d page1=%+v page2=%+v", len(all), page1, page2)
	}

	// Invalid limit/offset -> 400.
	for _, bad := range []string{"limit=0", "limit=999", "limit=abc", "offset=-1"} {
		w = doAuthedJSON(t, api, "root", http.MethodGet, "/v1/admin/audit?"+bad, "")
		if w.Code != http.StatusBadRequest {
			t.Fatalf("bad audit query %s: expected 400, got %d %s", bad, w.Code, w.Body)
		}
	}

	// Group audit populates actor_name and supports filters.
	w = doAuthedJSON(t, api, alice.ID, http.MethodGet, "/v1/groups/-2001/audit?action=group.configure", "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET group audit: got %d %s", w.Code, w.Body)
	}
	var groupEntries []AuditEntry
	if err := json.Unmarshal(w.Body.Bytes(), &groupEntries); err != nil {
		t.Fatal(err)
	}
	if len(groupEntries) != 1 || groupEntries[0].ActorName != "Alice Ops" || groupEntries[0].GroupID != "-2001" {
		t.Fatalf("unexpected group audit entries: %+v", groupEntries)
	}
}

func TestReportPNGEndpointLangParameter(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)

	st := mustSubmit(t, env, "alice", []string{"b1"})
	if err := env.ctrl.DispatchTask(ctx, st.TaskID); err != nil {
		t.Fatal(err)
	}

	res, err := env.ctrl.Result(ctx, "alice", st.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := env.ctrl.store.loadTask(st.TaskID)
	if err != nil {
		t.Fatal(err)
	}

	fixedNow := time.Date(2026, 12, 5, 10, 30, 0, 0, time.UTC)
	env.ctrl.now = func() time.Time { return fixedNow }

	api := NewServer(env.ctrl, HeaderAuthenticator()).Handler()

	fetchPNG := func(path string) []byte {
		t.Helper()
		w := doAuthedJSON(t, api, "alice", http.MethodGet, path, "")
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s: got %d %s", path, w.Code, w.Body)
		}
		if ct := w.Header().Get("Content-Type"); ct != "image/png" {
			t.Fatalf("GET %s content-type = %q, want image/png", path, ct)
		}
		raw := w.Body.Bytes()
		if _, err := png.DecodeConfig(bytes.NewReader(raw)); err != nil {
			t.Fatalf("GET %s invalid PNG: %v", path, err)
		}
		return raw
	}

	pngDefault := fetchPNG("/v1/tasks/" + st.TaskID + "/report.png?scale=1")
	pngZH := fetchPNG("/v1/tasks/" + st.TaskID + "/report.png?scale=1&lang=zh")
	pngEN := fetchPNG("/v1/tasks/" + st.TaskID + "/report.png?scale=1&lang=en")
	pngENUS := fetchPNG("/v1/tasks/" + st.TaskID + "/report.png?scale=1&lang=en-US")
	pngInvalid := fetchPNG("/v1/tasks/" + st.TaskID + "/report.png?scale=1&lang=fr")
	pngByNumberEN := fetchPNG(fmt.Sprintf("/v1/reports/%d/image.png?scale=1&lang=en", rec.ReportNumber))

	// Note: PNG footer embeds current minute timestamp; compare against direct RenderPage
	// using the same opts if rendered within the same minute, and verify EN != ZH.
	if bytes.Equal(pngEN, pngZH) {
		t.Fatal("expected ?lang=en PNG to differ from ?lang=zh PNG")
	}
	if !bytes.Equal(pngDefault, pngZH) {
		t.Fatal("expected default PNG (no ?lang) to match ?lang=zh")
	}
	if !bytes.Equal(pngInvalid, pngZH) {
		t.Fatal("expected unsupported ?lang=fr to fall back safely to zh")
	}
	if !bytes.Equal(pngEN, pngENUS) {
		t.Fatal("expected ?lang=en-US to normalize to ?lang=en")
	}
	if !bytes.Equal(pngEN, pngByNumberEN) {
		t.Fatal("expected /v1/reports/{number}/image.png?lang=en to match /v1/tasks/{id}/report.png?lang=en")
	}

	// Verify direct wiring into T1 report.Options.Lang produces byte-identical EN PNG.
	opts, err := env.ctrl.ResolveTaskReportOptions(ctx, "alice", res.SortBy, model.ReportPreferences{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	opts.Lang = model.ReportLangEN
	opts.Now = fixedNow
	directPage, err := report.RenderPage(res.ResultSet, model.NewPage(0, len(res.NodeOrder), len(res.NodeOrder)), opts)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(pngEN, directPage.PNG) {
		t.Fatal("HTTP ?lang=en PNG did not match direct report.RenderPage with Options{Lang: 'en'}")
	}
}

func TestMultilineTargetHTTPHeadersAcrossSaveRegisterAndTest(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	api := NewServer(env.ctrl, HeaderAuthenticator()).Handler()

	var gotA, gotB string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotA = r.Header.Get("X-Probe-A")
		gotB = r.Header.Get("X-Probe-B")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	validHeader := "X-Probe-A: alpha\nX-Probe-B: beta\n"

	// 1. SaveTargets accepts valid multiline '\n' headers.
	savePayload, _ := json.Marshal(map[string]any{
		"targets": []TargetSpec{{Purpose: "latency", URL: srv.URL, HTTPHeader: validHeader}},
	})
	w := doAuthedJSON(t, api, "root", http.MethodPut, "/v1/admin/settings/targets", string(savePayload))
	if w.Code != http.StatusOK {
		t.Fatalf("SaveTargets valid multiline header: got %d %s", w.Code, w.Body)
	}
	stored, ok, err := env.ctrl.LoadStoredTargets(ctx)
	if err != nil || !ok || len(stored) != 1 || stored[0].HTTPHeader != validHeader {
		t.Fatalf("stored targets = %+v ok=%v err=%v", stored, ok, err)
	}

	// 2. RegisterBackend accepts valid multiline '\n' headers.
	regPayload, _ := json.Marshal(map[string]any{
		"id": "b-hdr", "name": "Header Backend", "kind": "local", "state": "online",
		"targets": []TargetSpec{{Purpose: "latency", URL: srv.URL, HTTPHeader: validHeader}},
	})
	w = doAuthedJSON(t, api, "root", http.MethodPost, "/v1/admin/backends", string(regPayload))
	if w.Code != http.StatusOK {
		t.Fatalf("RegisterBackend valid multiline header: got %d %s", w.Code, w.Body)
	}
	backend, err := env.ctrl.store.loadBackend("b-hdr")
	if err != nil || len(backend.Targets) != 1 || backend.Targets[0].HTTPHeader != validHeader {
		t.Fatalf("registered backend targets = %+v err=%v", backend.Targets, err)
	}

	// 3. TestTarget accepts valid multiline '\n' headers (with and without purpose)
	//    and sends all header lines to the probed server.
	for _, purpose := range []string{"latency", ""} {
		gotA, gotB = "", ""
		testPayload, _ := json.Marshal(TargetSpec{Purpose: purpose, URL: srv.URL, HTTPHeader: validHeader})
		w = doAuthedJSON(t, api, "root", http.MethodPost, "/v1/admin/settings/targets/test", string(testPayload))
		if w.Code != http.StatusOK {
			t.Fatalf("TestTarget(purpose=%q) valid multiline header: got %d %s", purpose, w.Code, w.Body)
		}
		var res TargetTestResult
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		if !res.OK || res.StatusCode != http.StatusNoContent || gotA != "alpha" || gotB != "beta" {
			t.Fatalf("TestTarget(purpose=%q) res=%+v headers=(%q,%q)", purpose, res, gotA, gotB)
		}
	}

	// 4. CRLF and malformed header lines are rejected with 400 across all 3 paths.
	badHeaders := []string{
		"X-Probe-A: 1\r\nInjected: 2",
		"MalformedWithoutColon",
		"Bad Name: value",
		"X-Ctrl: bad\x00value",
	}
	for _, bad := range badHeaders {
		pSave, _ := json.Marshal(map[string]any{
			"targets": []TargetSpec{{Purpose: "latency", URL: srv.URL, HTTPHeader: bad}},
		})
		if w := doAuthedJSON(t, api, "root", http.MethodPut, "/v1/admin/settings/targets", string(pSave)); w.Code != http.StatusBadRequest {
			t.Fatalf("SaveTargets bad header %q: got %d %s", bad, w.Code, w.Body)
		}
		pReg, _ := json.Marshal(map[string]any{
			"id": "b-hdr", "name": "Header Backend", "kind": "local", "state": "online",
			"targets": []TargetSpec{{Purpose: "latency", URL: srv.URL, HTTPHeader: bad}},
		})
		if w := doAuthedJSON(t, api, "root", http.MethodPost, "/v1/admin/backends", string(pReg)); w.Code != http.StatusBadRequest {
			t.Fatalf("RegisterBackend bad header %q: got %d %s", bad, w.Code, w.Body)
		}
		for _, purpose := range []string{"latency", ""} {
			pTest, _ := json.Marshal(TargetSpec{Purpose: purpose, URL: srv.URL, HTTPHeader: bad})
			if w := doAuthedJSON(t, api, "root", http.MethodPost, "/v1/admin/settings/targets/test", string(pTest)); w.Code != http.StatusBadRequest {
				t.Fatalf("TestTarget(purpose=%q) bad header %q: got %d %s", purpose, bad, w.Code, w.Body)
			}
		}
	}
}

func TestCloudflareBandwidthPresetAndV8Migration(t *testing.T) {
	ctx := context.Background()

	// Verify built-in bandwidth preset uses duration-driven Cloudflare config.
	var bwPreset *TargetPreset
	for _, p := range TargetPresets() {
		if p.ID == "bandwidth" {
			cp := p
			bwPreset = &cp
			break
		}
	}
	if bwPreset == nil || len(bwPreset.Targets) != 2 {
		t.Fatalf("bandwidth preset = %+v", bwPreset)
	}
	if bwPreset.Targets[0].Purpose != "download" || bwPreset.Targets[0].URL != "https://speed.cloudflare.com/__down?bytes=52428800" || bwPreset.Targets[0].SizeBytes != 0 {
		t.Fatalf("bandwidth download preset = %+v", bwPreset.Targets[0])
	}
	if bwPreset.Targets[1].Purpose != "upload" || bwPreset.Targets[1].URL != "https://speed.cloudflare.com/__up" || bwPreset.Targets[1].SizeBytes != 0 {
		t.Fatalf("bandwidth upload preset = %+v", bwPreset.Targets[1])
	}

	// Build a v7 database containing both untouched legacy Cloudflare presets and
	// custom targets in system_settings and backends, then reopen to run v8 migration.
	env := newTestEnv(t, false)
	env.registerBackend("b-legacy", model.BackendOnline)
	env.registerBackend("b-custom", model.BackendOnline)

	legacyShared := []TargetSpec{
		{Purpose: "latency", URL: "https://www.gstatic.com/generate_204"},
		{Purpose: "download", URL: legacyCloudflareDownloadURL, SizeBytes: legacyCloudflareDownloadBytes},
		{Purpose: "upload", URL: legacyCloudflareUploadURL, SizeBytes: legacyCloudflareUploadBytes},
		{Purpose: "download", URL: "https://custom.example/dl", SizeBytes: legacyCloudflareDownloadBytes},
		{Purpose: "upload", URL: legacyCloudflareUploadURL, SizeBytes: 5 << 20},
		{Purpose: "download", URL: legacyCloudflareDownloadURL, SizeBytes: legacyCloudflareDownloadBytes, HTTPHeader: "X-Keep: 1"},
	}
	if _, err := env.ctrl.SaveTargets(ctx, "root", legacyShared); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "b-legacy", Name: "Legacy", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{
			{Purpose: engine.PurposeLatency, URL: "https://www.gstatic.com/generate_204"},
			{Purpose: engine.PurposeDownload, URL: legacyCloudflareDownloadURL, SizeBytes: legacyCloudflareDownloadBytes},
			{Purpose: engine.PurposeUpload, URL: legacyCloudflareUploadURL, SizeBytes: legacyCloudflareUploadBytes},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "b-custom", Name: "Custom", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{
			{Purpose: engine.PurposeDownload, URL: legacyCloudflareDownloadURL, SizeBytes: 50 << 20},
			{Purpose: engine.PurposeUpload, URL: "https://custom.example/up", SizeBytes: legacyCloudflareUploadBytes},
			{Purpose: engine.PurposeUpload, URL: legacyCloudflareUploadURL, SizeBytes: legacyCloudflareUploadBytes, HTTPHeader: "X-Custom: yes"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.Close(); err != nil {
		t.Fatal(err)
	}
	env.ctrl = nil

	// Roll back PRAGMA user_version to 7 so reopening triggers v7 -> v8 migration.
	raw, err := sql.Open("sqlite", env.path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec("DELETE FROM migration_history WHERE version >= 8; PRAGMA user_version = 7;"); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	ctrl := env.reopen(false)
	if v := schemaVersion(t, ctrl.store.db); v != 10 {
		t.Fatalf("schema version after v8 migration = %d, want 10", v)
	}
	var v8History int
	if err := ctrl.store.db.QueryRow("SELECT count(*) FROM migration_history WHERE version=8").Scan(&v8History); err != nil || v8History != 1 {
		t.Fatalf("migration_history v8 count=%d err=%v", v8History, err)
	}

	// Verify system_settings targets: exact-match legacy upgraded, custom entries untouched.
	sharedAfter, ok, err := ctrl.LoadStoredTargets(ctx)
	if err != nil || !ok || len(sharedAfter) != len(legacyShared) {
		t.Fatalf("shared targets after v8 = %+v ok=%v err=%v", sharedAfter, ok, err)
	}
	if sharedAfter[0].URL != "https://www.gstatic.com/generate_204" {
		t.Fatalf("latency target altered: %+v", sharedAfter[0])
	}
	if sharedAfter[1].URL != cloudflareDownloadURL || sharedAfter[1].SizeBytes != 0 {
		t.Fatalf("legacy cloudflare download not upgraded: %+v", sharedAfter[1])
	}
	if sharedAfter[2].URL != cloudflareUploadURL || sharedAfter[2].SizeBytes != 0 {
		t.Fatalf("legacy cloudflare upload not upgraded: %+v", sharedAfter[2])
	}
	if sharedAfter[3].URL != "https://custom.example/dl" || sharedAfter[3].SizeBytes != legacyCloudflareDownloadBytes {
		t.Fatalf("custom download URL unexpectedly modified: %+v", sharedAfter[3])
	}
	if sharedAfter[4].URL != legacyCloudflareUploadURL || sharedAfter[4].SizeBytes != 5<<20 {
		t.Fatalf("custom cloudflare upload SizeBytes unexpectedly modified: %+v", sharedAfter[4])
	}
	if sharedAfter[5].URL != legacyCloudflareDownloadURL || sharedAfter[5].SizeBytes != legacyCloudflareDownloadBytes || sharedAfter[5].HTTPHeader != "X-Keep: 1" {
		t.Fatalf("custom cloudflare download with header unexpectedly modified: %+v", sharedAfter[5])
	}

	// Verify b-legacy targets upgraded cleanly.
	bLegacy, err := ctrl.store.loadBackend("b-legacy")
	if err != nil || len(bLegacy.Targets) != 3 {
		t.Fatalf("b-legacy after v8 = %+v err=%v", bLegacy, err)
	}
	if bLegacy.Targets[1].URL != cloudflareDownloadURL || bLegacy.Targets[1].SizeBytes != 0 {
		t.Fatalf("b-legacy download not upgraded: %+v", bLegacy.Targets[1])
	}
	if bLegacy.Targets[2].URL != cloudflareUploadURL || bLegacy.Targets[2].SizeBytes != 0 {
		t.Fatalf("b-legacy upload not upgraded: %+v", bLegacy.Targets[2])
	}

	// Verify b-custom targets untouched.
	bCustom, err := ctrl.store.loadBackend("b-custom")
	if err != nil || len(bCustom.Targets) != 3 {
		t.Fatalf("b-custom after v8 = %+v err=%v", bCustom, err)
	}
	if bCustom.Targets[0].URL != legacyCloudflareDownloadURL || bCustom.Targets[0].SizeBytes != 50<<20 {
		t.Fatalf("b-custom download altered: %+v", bCustom.Targets[0])
	}
	if bCustom.Targets[1].URL != "https://custom.example/up" || bCustom.Targets[1].SizeBytes != legacyCloudflareUploadBytes {
		t.Fatalf("b-custom upload URL altered: %+v", bCustom.Targets[1])
	}
	if bCustom.Targets[2].URL != legacyCloudflareUploadURL || bCustom.Targets[2].SizeBytes != legacyCloudflareUploadBytes || bCustom.Targets[2].HTTPHeader != "X-Custom: yes" {
		t.Fatalf("b-custom upload with header altered: %+v", bCustom.Targets[2])
	}
}

func TestMigrateLegacyCloudflare100MiBDownloadTargets(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.registerBackend("b-cf100", model.BackendOnline)

	if _, err := env.ctrl.SaveTargets(ctx, "root", []TargetSpec{
		{Purpose: "download", URL: legacyCloudflare100MiBDownloadURL},
		{Purpose: "download", URL: "https://custom.example/dl?bytes=104857600"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "b-cf100", Name: "CF100", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{
			{Purpose: engine.PurposeDownload, URL: legacyCloudflare100MiBDownloadURL},
			{Purpose: engine.PurposeUpload, URL: cloudflareUploadURL},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.Close(); err != nil {
		t.Fatal(err)
	}
	env.ctrl = nil

	reopened := env.reopen(false)

	shared, ok, err := reopened.LoadStoredTargets(ctx)
	if err != nil || !ok || len(shared) != 2 {
		t.Fatalf("shared targets = %+v ok=%v err=%v", shared, ok, err)
	}
	if shared[0].URL != cloudflareDownloadURL {
		t.Fatalf("shared[0].URL = %q, want %q", shared[0].URL, cloudflareDownloadURL)
	}
	if shared[1].URL != "https://custom.example/dl?bytes=104857600" {
		t.Fatalf("custom download URL altered: %q", shared[1].URL)
	}
	b, err := reopened.store.loadBackend("b-cf100")
	if err != nil || len(b.Targets) != 2 {
		t.Fatalf("backend = %+v err=%v", b, err)
	}
	if b.Targets[0].URL != cloudflareDownloadURL {
		t.Fatalf("backend download URL = %q, want %q", b.Targets[0].URL, cloudflareDownloadURL)
	}
}

func TestMigrateLegacyCustomProbes(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	legacy := []model.CustomProbe{
		{
			ID: "google_location", Name: "Google 地区归属", Enabled: true, Order: 30,
			URL: "https://bard.google.com/_/BardChatUi/data/batchexecute", Method: "POST",
			Full: model.ProbeMatch{StatusCodes: []int{200}, BodyRegex: `K4WWud`}, RegionRegex: `\[\[\\"([A-Z]{2,3})\\",\\"`,
		},
		{
			ID: "claude_web", Name: "Claude Web (直测)", Enabled: false, Order: 40,
			URL: "https://claude.ai/", Method: "GET",
			Full: model.ProbeMatch{StatusCodes: []int{200, 302, 401}, BodyRegex: `(?i)claude|anthropic`},
		},
		{
			ID: "copilot_chat", Name: "Copilot 会话接口", Enabled: true, Order: 50,
			URL: "https://copilot.microsoft.com/turing/conversation/chats?bundleVersion=1.1342.3-cplt.12", Method: "GET",
			Full: model.ProbeMatch{StatusCodes: []int{200}, BodyRegex: `"value"\s*:\s*"Success"`},
		},
	}
	if _, err := env.ctrl.SaveCustomProbes(ctx, "root", legacy); err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.Close(); err != nil {
		t.Fatal(err)
	}
	env.ctrl = nil

	reopened := env.reopen(false)
	got, err := reopened.LoadStoredCustomProbes(ctx)
	if err != nil || len(got) != 3 {
		t.Fatalf("probes = %+v err=%v", got, err)
	}
	byID := map[string]model.CustomProbe{}
	for _, p := range got {
		byID[p.ID] = p
	}
	if !strings.Contains(byID["google_location"].URL, "gemini.google.com") {
		t.Fatalf("google_location URL not migrated: %q", byID["google_location"].URL)
	}
	if !strings.Contains(byID["claude_web"].URL, "/cdn-cgi/trace") || byID["claude_web"].Enabled {
		t.Fatalf("claude_web not migrated or Enabled altered: %+v", byID["claude_web"])
	}
	if !strings.Contains(byID["copilot_chat"].Full.BodyRegex, `"chats"`) {
		t.Fatalf("copilot_chat Full.BodyRegex not migrated: %q", byID["copilot_chat"].Full.BodyRegex)
	}
}
