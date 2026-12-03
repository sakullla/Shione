package control

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
)

func TestHTTPAPIPreviewTaskAndResult(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	api := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer api.Close()
	ctx := context.Background()

	status, body := apiDo(t, api.URL, http.MethodPost, "/v1/preview", "", map[string]any{
		"input": yamlInput(),
	})
	if status != http.StatusUnauthorized {
		t.Fatalf("missing auth status = %d body=%s", status, body)
	}

	status, body = apiDo(t, api.URL, http.MethodPost, "/v1/admin/users", "root", UserInput{ID: "bob", Name: "Bob"})
	if status != http.StatusOK {
		t.Fatalf("create user status = %d body=%s", status, body)
	}
	status, body = apiDo(t, api.URL, http.MethodPost, "/v1/preview", "bob", PreviewRequest{Input: yamlInput()})
	if status != http.StatusForbidden {
		t.Fatalf("unauthorized preview status = %d body=%s", status, body)
	}
	status, body = apiDo(t, api.URL, http.MethodPost, "/v1/admin/users/bob/grant", "root", nil)
	if status != http.StatusOK {
		t.Fatalf("grant status = %d body=%s", status, body)
	}

	previewBody := map[string]any{
		"input":  yamlInput(),
		"filter": model.Filter{Exclude: []string{"Excluded"}},
		"items":  []string{engine.ItemTCPPing},
	}
	status, body = apiDo(t, api.URL, http.MethodPost, "/v1/preview", "bob", previewBody)
	if status != http.StatusOK {
		t.Fatalf("preview status = %d body=%s", status, body)
	}
	if strings.Contains(string(body), "127.0.0.1") || strings.Contains(string(body), "proxies:") {
		t.Fatalf("preview leaked restricted input: %s", body)
	}
	var preview Preview
	if err := json.Unmarshal(body, &preview); err != nil {
		t.Fatal(err)
	}
	if len(preview.Nodes) != 3 || len(preview.Selection.Selected) != 1 {
		t.Fatalf("preview = %+v", preview)
	}

	status, body = apiDo(t, api.URL, http.MethodPost, "/v1/tasks", "bob", map[string]any{
		"input":    yamlInput(),
		"filter":   model.Filter{Exclude: []string{"Excluded"}},
		"items":    []string{engine.ItemTCPPing, engine.ItemDownload},
		"backends": []string{"b1"},
	})
	if status != http.StatusCreated {
		t.Fatalf("create task status = %d body=%s", status, body)
	}
	var created model.TaskStatus
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatal(err)
	}
	status, body = apiDo(t, api.URL, http.MethodGet, "/v1/tasks/"+created.TaskID, "bob", nil)
	if status != http.StatusOK {
		t.Fatalf("status endpoint = %d body=%s", status, body)
	}
	if err := env.ctrl.DispatchTask(ctx, created.TaskID); err != nil {
		t.Fatal(err)
	}
	status, body = apiDo(t, api.URL, http.MethodGet, "/v1/tasks/"+created.TaskID+"/result", "bob", nil)
	if status != http.StatusOK {
		t.Fatalf("result endpoint = %d body=%s", status, body)
	}
	var result TaskResult
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatal(err)
	}
	if result.State != model.TaskCompleted || len(result.Measurements) != 6 {
		t.Fatalf("result = state %s measurements %d", result.State, len(result.Measurements))
	}

	// A second user cannot read bob's task.
	status, _ = apiDo(t, api.URL, http.MethodPost, "/v1/admin/users", "root", UserInput{ID: "carol", Name: "Carol"})
	if status != http.StatusOK {
		t.Fatalf("create carol status = %d", status)
	}
	status, body = apiDo(t, api.URL, http.MethodGet, "/v1/tasks/"+created.TaskID, "carol", nil)
	if status != http.StatusForbidden {
		t.Fatalf("cross-user read status = %d body=%s", status, body)
	}
	jobs, err := env.ctrl.Tasks(ctx, "bob")
	if err != nil || len(jobs) != 1 || jobs[0].ReportNumber <= 0 || jobs[0].Title != "节点测速" {
		t.Fatalf("report list: %+v %v", jobs, err)
	}
	number := strconv.FormatInt(jobs[0].ReportNumber, 10)
	for _, path := range []string{"/v1/workspace/task/" + number, "/v1/reports/" + number + "/data.json", "/v1/reports/" + number + "/image.png"} {
		status, _ = apiDo(t, api.URL, http.MethodGet, path, "carol", nil)
		if status != http.StatusForbidden {
			t.Fatalf("foreign report %s returned %d", path, status)
		}
		status, _ = apiDo(t, api.URL, http.MethodGet, path, "bob", nil)
		if status != http.StatusOK {
			t.Fatalf("own report %s returned %d", path, status)
		}
	}
	status, body = apiDo(t, api.URL, http.MethodGet, "/v1/tasks", "root", nil)
	if status != http.StatusOK || !strings.Contains(string(body), created.TaskID) {
		t.Fatalf("admin task list status = %d body=%s", status, body)
	}
}

func TestHTTPAdminScriptSwitchAndReceiptIngestion(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	env.ctrl.cfg.InternalToken = "internal-secret"
	api := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer api.Close()
	status, body := apiDo(t, api.URL, http.MethodPost,
		"/v1/admin/scripts/"+engine.ExampleExportScriptID+"/enable", "root", nil)
	if status != http.StatusOK {
		t.Fatalf("enable script status = %d body=%s", status, body)
	}
	scriptItem := "script.example_export"
	status, body = apiDo(t, api.URL, http.MethodPost, "/v1/preview", "alice", PreviewRequest{
		Input: yamlInput(), Items: []string{scriptItem},
	})
	if status != http.StatusOK {
		t.Fatalf("preview status = %d body=%s", status, body)
	}
	var preview Preview
	if err := json.Unmarshal(body, &preview); err != nil {
		t.Fatal(err)
	}
	item, ok := preview.Selection.Item(scriptItem)
	if !ok || !item.Enabled {
		t.Fatalf("enabled script item = %+v ok=%v", item, ok)
	}
	status, body = apiDo(t, api.URL, http.MethodPost,
		"/v1/admin/scripts/"+engine.ExampleExportScriptID+"/disable", "root", nil)
	if status != http.StatusOK {
		t.Fatalf("disable script status = %d body=%s", status, body)
	}

	status, body = apiDo(t, api.URL, http.MethodPost, "/v1/tasks", "alice", map[string]any{
		"input":    yamlInput(),
		"filter":   model.Filter{Exclude: []string{"Excluded"}},
		"items":    []string{engine.ItemTCPPing},
		"backends": []string{"b1"},
	})
	if status != http.StatusCreated {
		t.Fatalf("create task status = %d body=%s", status, body)
	}
	var created model.TaskStatus
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatal(err)
	}
	rec, err := env.ctrl.store.loadTask(created.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	receipt := Receipt{
		TaskID: created.TaskID, BackendID: "b1", Attempt: 1, Final: true,
		Measurements: []model.Measurement{{
			TaskID: created.TaskID, BackendID: "b1", NodeID: rec.Nodes[0].InstanceID,
			ItemID: engine.ItemTCPPing, Status: model.StatusSuccess, HasValue: true, Value: 7,
		}},
	}
	status, body = apiDo(t, api.URL, http.MethodPost, "/v1/internal/receipts", "", receipt)
	if status != http.StatusUnauthorized {
		t.Fatalf("receipt without token status = %d body=%s", status, body)
	}
	status, body = apiDoWithToken(t, api.URL, "/v1/internal/receipts", "internal-secret", receipt)
	if status != http.StatusOK || !strings.Contains(string(body), "true") {
		t.Fatalf("receipt status = %d body=%s", status, body)
	}
	status, body = apiDoWithToken(t, api.URL, "/v1/internal/receipts", "internal-secret", receipt)
	if status != http.StatusOK || !strings.Contains(string(body), "false") {
		t.Fatalf("duplicate receipt status = %d body=%s", status, body)
	}
	status, body = apiDo(t, api.URL, http.MethodGet, "/v1/tasks/"+created.TaskID+"/result", "alice", nil)
	if status != http.StatusOK {
		t.Fatalf("result status = %d body=%s", status, body)
	}
	if !strings.Contains(string(body), "\"attempt\":1") {
		t.Fatalf("receipt attempt not recorded: %s", body)
	}
}

func TestHTTPRulesEndpoint(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	api := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer api.Close()

	status, body := apiDo(t, api.URL, http.MethodPost, "/v1/rules", "alice", RuleInput{
		Name: "http rule", Filter: model.Filter{Exclude: []string{"Excluded"}},
		Items: []string{engine.ItemTCPPing}, Backends: []string{"b1"},
	})
	if status != http.StatusCreated {
		t.Fatalf("save rule status = %d body=%s", status, body)
	}
	var rule Rule
	if err := json.Unmarshal(body, &rule); err != nil {
		t.Fatal(err)
	}
	status, body = apiDo(t, api.URL, http.MethodPost, "/v1/rules/"+rule.ID+"/submit", "alice", yamlInput())
	if status != http.StatusCreated {
		t.Fatalf("submit rule status = %d body=%s", status, body)
	}
	var task model.TaskStatus
	if err := json.Unmarshal(body, &task); err != nil {
		t.Fatal(err)
	}
	if task.TaskID == "" {
		t.Fatal("no task id")
	}
	status, body = apiDo(t, api.URL, http.MethodGet, "/v1/rules", "alice", nil)
	if status != http.StatusOK || !strings.Contains(string(body), rule.ID) {
		t.Fatalf("list rules status = %d body=%s", status, body)
	}
}

func TestProbeHTTPProgressThenFinal(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	env.ctrl.cfg.InternalToken = "internal-secret"
	api := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer api.Close()

	status, body := apiDo(t, api.URL, http.MethodPost, "/v1/tasks", "alice", map[string]any{
		"input":    yamlInput(),
		"filter":   model.Filter{Include: []string{"JP"}},
		"items":    []string{engine.ItemTCPPing},
		"backends": []string{"b1"},
	})
	if status != http.StatusCreated {
		t.Fatalf("create task status = %d body=%s", status, body)
	}
	var created model.TaskStatus
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatal(err)
	}
	rec, err := env.ctrl.store.loadTask(created.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rec.Nodes) != 1 {
		t.Fatalf("filtered nodes = %d", len(rec.Nodes))
	}
	nodeID := rec.Nodes[0].InstanceID
	receipt := func(value float64, final bool) Receipt {
		return Receipt{
			TaskID: created.TaskID, BackendID: "b1", Attempt: 1, Final: final,
			Measurements: []model.Measurement{{
				TaskID: created.TaskID, BackendID: "b1", NodeID: nodeID,
				ItemID: engine.ItemTCPPing, Status: model.StatusSuccess, HasValue: true,
				Value: value, Attempt: 1,
			}},
		}
	}
	if status, body = apiDoWithToken(t, api.URL, "/v1/internal/receipts", "internal-secret", receipt(1, false)); status != http.StatusOK || !strings.Contains(string(body), "true") {
		t.Fatalf("progress receipt status = %d body=%s", status, body)
	}
	if status, body = apiDoWithToken(t, api.URL, "/v1/internal/receipts", "internal-secret", receipt(2, true)); status != http.StatusOK || !strings.Contains(string(body), "true") {
		t.Fatalf("final receipt status = %d body=%s", status, body)
	}
	if status, body = apiDoWithToken(t, api.URL, "/v1/internal/receipts", "internal-secret", receipt(3, true)); status != http.StatusOK || !strings.Contains(string(body), "false") {
		t.Fatalf("duplicate final receipt status = %d body=%s", status, body)
	}
	status, body = apiDo(t, api.URL, http.MethodGet, "/v1/tasks/"+created.TaskID+"/result", "alice", nil)
	if status != http.StatusOK {
		t.Fatalf("result status = %d body=%s", status, body)
	}
	var result TaskResult
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatal(err)
	}
	if result.State != model.TaskCompleted || len(result.Measurements) != 1 || result.Measurements[0].Value != 2 {
		t.Fatalf("result = state %s measurements %+v", result.State, result.Measurements)
	}
	if len(result.BackendRuns) != 1 || result.BackendRuns[0].State != RunCompleted {
		t.Fatalf("backend runs = %+v", result.BackendRuns)
	}
}

func TestDefaultServerRejectsSpoofedAdmin(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	api := httptest.NewServer(NewServer(env.ctrl, nil).Handler())
	defer api.Close()

	status, body := apiDo(t, api.URL, http.MethodPost, "/v1/admin/users", "root", UserInput{ID: "mallory", Name: "Mallory"})
	if status != http.StatusUnauthorized {
		t.Fatalf("default server accepted a spoofed admin: status=%d body=%s", status, body)
	}
	status, body = apiDo(t, api.URL, http.MethodGet, "/v1/tasks", "root", nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("default server accepted a spoofed user: status=%d body=%s", status, body)
	}

	// Header trust is an explicit opt-in, not the default.
	trusted := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer trusted.Close()
	status, body = apiDo(t, trusted.URL, http.MethodPost, "/v1/admin/users", "root", UserInput{ID: "mallory", Name: "Mallory"})
	if status != http.StatusOK {
		t.Fatalf("explicit header authenticator status=%d body=%s", status, body)
	}
}

func apiDo(t *testing.T, base, method, path, actor string, body any) (int, []byte) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, base+path, reader)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if actor != "" {
		req.Header.Set(UserHeader, actor)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, raw
}

func apiDoWithToken(t *testing.T, base, path, token string, body any) (int, []byte) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, base+path, bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(InternalTokenHeader, token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, out
}

// TestAdminBackendTargetsRoundTrip: a client that posts back the backend it
// read from GET /v1/admin/backends (snake_case TargetSpec keys) keeps every
// target field, and the Go field names engine.Target encodes with still work.
func TestAdminBackendTargetsRoundTrip(t *testing.T) {
	env := newTestEnv(t, false)
	api := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer api.Close()
	want := []TargetSpec{
		{Purpose: "download", URL: "https://speed.example/100mb", SizeBytes: 100 << 20},
		{Purpose: "service", URL: "https://www.youtube.com/", Service: "youtube", HTTPHeader: "X-Probe: 1"},
		{Purpose: "service", URL: "https://www.netflix.com/title/1", ItemID: "netflix", HTTPHeader: "Accept-Language: en"},
	}
	targets, err := toEngineTargets(want)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.RegisterBackend(context.Background(), "root", BackendInput{
		ID: "rb", Name: "remote", Kind: model.BackendRemote, Address: "http://127.0.0.1:9", Targets: targets,
	}); err != nil {
		t.Fatal(err)
	}
	read := func() map[string]any {
		t.Helper()
		status, body := apiDo(t, api.URL, http.MethodGet, "/v1/admin/backends", "root", nil)
		if status != http.StatusOK {
			t.Fatalf("list status=%d body=%s", status, body)
		}
		var list struct {
			Backends []map[string]any `json:"backends"`
		}
		if err := json.Unmarshal(body, &list); err != nil {
			t.Fatal(err)
		}
		for _, b := range list.Backends {
			if b["id"] == "rb" {
				return b
			}
		}
		t.Fatalf("backend rb missing: %s", body)
		return nil
	}
	specs := func(b map[string]any) []TargetSpec {
		t.Helper()
		raw, _ := json.Marshal(b["targets"])
		var out []TargetSpec
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	first := read()
	if got := specs(first); !equalTargetSpecs(got, want) {
		t.Fatalf("GET targets = %+v", got)
	}
	// GET -> POST the same object -> GET.
	if status, body := apiDo(t, api.URL, http.MethodPost, "/v1/admin/backends", "root", first); status != http.StatusOK {
		t.Fatalf("post back status=%d body=%s", status, body)
	}
	if got := specs(read()); !equalTargetSpecs(got, want) {
		t.Fatalf("targets after GET->POST->GET = %+v, want %+v", got, want)
	}
	// Go field names (what engine.Target marshals to) remain accepted.
	if status, body := apiDo(t, api.URL, http.MethodPost, "/v1/admin/backends", "root", BackendInput{
		ID: "rb", Name: "remote", Kind: model.BackendRemote, Address: "http://127.0.0.1:9", Targets: targets,
	}); status != http.StatusOK {
		t.Fatalf("post Go keys status=%d body=%s", status, body)
	}
	if got := specs(read()); !equalTargetSpecs(got, want) {
		t.Fatalf("targets after Go-key POST = %+v", got)
	}
	// An unsupported purpose is still reported, not silently dropped.
	status, body := apiDo(t, api.URL, http.MethodPost, "/v1/admin/backends", "root", map[string]any{
		"id": "rb", "name": "remote", "kind": "remote", "address": "http://127.0.0.1:9",
		"targets": []map[string]any{{"purpose": "bogus", "url": "https://x.example/"}},
	})
	if status != http.StatusBadRequest || !strings.Contains(string(body), "bogus") {
		t.Fatalf("bogus purpose status=%d body=%s", status, body)
	}
}

func equalTargetSpecs(a, b []TargetSpec) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
