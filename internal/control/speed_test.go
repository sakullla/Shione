package control

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
)

func TestEffectiveSpeedResolution(t *testing.T) {
	cases := []struct {
		name            string
		global, backend SpeedLimits
		want            SpeedEffective
	}{
		{"unset keeps engine default and no limit", SpeedLimits{}, SpeedLimits{},
			SpeedEffective{DefaultDownloadSeconds: engine.DefaultDownloadSeconds, DefaultUploadSeconds: engine.DefaultUploadSeconds, DefaultDownloadThreads: engine.DefaultDownloadThreads, DefaultUploadThreads: engine.DefaultUploadThreads}},
		{"global default and limit", SpeedLimits{DefaultDownloadSeconds: 5, MaxUploadSeconds: 20}, SpeedLimits{},
			SpeedEffective{DefaultDownloadSeconds: 5, DefaultUploadSeconds: 15, MaxUploadSeconds: 20, DefaultDownloadThreads: 1, DefaultUploadThreads: 1}},
		{"backend overrides global", SpeedLimits{DefaultDownloadSeconds: 5, MaxDownloadSeconds: 30}, SpeedLimits{DefaultDownloadSeconds: 8, MaxDownloadSeconds: 15},
			SpeedEffective{DefaultDownloadSeconds: 8, DefaultUploadSeconds: 15, MaxDownloadSeconds: 15, DefaultDownloadThreads: 1, DefaultUploadThreads: 1}},
		{"global default above backend limit uses the limit", SpeedLimits{DefaultDownloadSeconds: 20}, SpeedLimits{MaxDownloadSeconds: 15},
			SpeedEffective{DefaultDownloadSeconds: 15, DefaultUploadSeconds: 15, MaxDownloadSeconds: 15, DefaultDownloadThreads: 1, DefaultUploadThreads: 1}},
		{"engine default above limit uses the limit", SpeedLimits{MaxUploadSeconds: 4}, SpeedLimits{},
			SpeedEffective{DefaultDownloadSeconds: 15, DefaultUploadSeconds: 4, MaxUploadSeconds: 4, DefaultDownloadThreads: 1, DefaultUploadThreads: 1}},
	}
	for _, tc := range cases {
		if got := effectiveSpeed(tc.global, tc.backend); got != tc.want {
			t.Errorf("%s: effectiveSpeed = %+v, want %+v", tc.name, got, tc.want)
		}
	}
	e := SpeedEffective{DefaultDownloadSeconds: 5, DefaultUploadSeconds: 7, MaxDownloadSeconds: 15}
	if d, u := e.Clamp(60, 0); d != 15 || u != 7 {
		t.Fatalf("Clamp(60,0) = %d,%d, want 15,7", d, u)
	}
	if d, u := e.Clamp(0, 99); d != 5 || u != 99 {
		t.Fatalf("Clamp(0,99) = %d,%d, want 5,99 (upload unlimited)", d, u)
	}
	if err := (SpeedLimits{DefaultDownloadSeconds: 20, MaxDownloadSeconds: 15}).validate(); !IsCode(err, CodeInvalid) {
		t.Fatalf("default above max validate = %v", err)
	}
	if err := (SpeedLimits{DefaultUploadSeconds: 20, MaxUploadSeconds: 15}).validate(); !IsCode(err, CodeInvalid) {
		t.Fatalf("upload default above max validate = %v", err)
	}
	if err := (SpeedLimits{MaxDownloadSeconds: -1}).validate(); !IsCode(err, CodeInvalid) {
		t.Fatalf("negative validate = %v", err)
	}
	if err := (SpeedLimits{DefaultDownloadSeconds: 20}).validate(); err != nil {
		t.Fatalf("default without max validate = %v", err)
	}
}

func speedPreview(t *testing.T, env *testEnv, actor string, backends []string, params *Params) (Preview, error) {
	t.Helper()
	return env.ctrl.Preview(context.Background(), actor, PreviewRequest{
		Input: yamlInput(), Items: []string{engine.ItemTCPPing, engine.ItemDownload}, Backends: backends, Params: params,
	})
}

func TestSpeedDefaultsFrozenPerBackend(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("a", model.BackendOnline)
	env.registerBackend("b", model.BackendOnline)
	setMaxBackends(t, env.ctrl, 2)
	ctx := context.Background()

	// Nothing configured: default 15 s and no limit.
	p, err := speedPreview(t, env, "alice", []string{"a"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := p.BackendSpeed["a"]; got.DefaultDownloadSeconds != 15 || got.MaxDownloadSeconds != 0 {
		t.Fatalf("unconfigured backend speed = %+v", got)
	}
	if p.Params.DownloadSeconds != 0 || p.Params.LatencySamples == 0 {
		t.Fatalf("preview params must keep the empty duration and normalize the rest: %+v", p.Params)
	}
	st, err := env.ctrl.confirm(ctx, "alice", p.DraftID, p.Revision, false, false)
	if err != nil {
		t.Fatal(err)
	}
	res, err := env.ctrl.Result(ctx, "alice", st.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if got := res.BackendSpeed["a"]; got.DownloadSeconds != 15 || got.UploadSeconds != 15 {
		t.Fatalf("unconfigured frozen speed = %+v", res.BackendSpeed)
	}

	// Global default 5: a new task without durations freezes 5 s.
	if _, err := env.ctrl.SaveSpeed(ctx, "root", SpeedLimits{DefaultDownloadSeconds: 5}); err != nil {
		t.Fatal(err)
	}
	p, err = speedPreview(t, env, "alice", []string{"a", "b"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	st, err = env.ctrl.confirm(ctx, "alice", p.DraftID, p.Revision, false, false)
	if err != nil {
		t.Fatal(err)
	}
	res, err = env.ctrl.Result(ctx, "alice", st.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b"} {
		if got := res.BackendSpeed[id]; got.DownloadSeconds != 5 || got.UploadSeconds != 15 {
			t.Fatalf("backend %s frozen speed = %+v, want download 5 upload 15", id, got)
		}
	}

	// Changing settings after creation does not change the dispatched value.
	if _, err := env.ctrl.SaveSpeed(ctx, "root", SpeedLimits{DefaultDownloadSeconds: 7}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{ID: "a", Name: "a", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets:     []engine.Target{{Purpose: "latency", URL: "http://127.0.0.1:9"}, {Purpose: "download", URL: "http://127.0.0.1:9/file", SizeBytes: 1024}},
		SpeedLimits: &SpeedLimits{DefaultDownloadSeconds: 3, MaxDownloadSeconds: 4}}); err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.DispatchTask(ctx, st.TaskID); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b"} {
		req, ok := env.executor(id).lastRequest()
		if !ok || req.TaskID != st.TaskID {
			t.Fatalf("backend %s was not dispatched", id)
		}
		if req.Params.DownloadSeconds != 5 || req.Params.UploadSeconds != 15 {
			t.Fatalf("backend %s dispatched params %+v, want the frozen 5/15", id, req.Params)
		}
	}
}

func TestSpeedLimitRejectsAndNamesBackend(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("a", model.BackendOnline)
	env.registerBackend("b", model.BackendOnline)
	ctx := context.Background()
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{ID: "a", Name: "Alpha", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets:     []engine.Target{{Purpose: "latency", URL: "http://127.0.0.1:9"}},
		SpeedLimits: &SpeedLimits{MaxDownloadSeconds: 15}}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.SaveSpeed(ctx, "root", SpeedLimits{MaxDownloadSeconds: 40}); err != nil {
		t.Fatal(err)
	}

	_, err := speedPreview(t, env, "alice", []string{"a"}, &Params{DownloadSeconds: 30})
	var re *RequestError
	if !errors.As(err, &re) || re.Code != CodeInvalid {
		t.Fatalf("over-limit preview err = %v", err)
	}
	detail, ok := re.Details.(SpeedLimitExceeded)
	if !ok || detail.BackendID != "a" || detail.BackendName != "Alpha" || detail.MaxSeconds != 15 || detail.Direction != "download" {
		t.Fatalf("over-limit details = %#v", re.Details)
	}
	if !strings.Contains(re.Message, "Alpha") || !strings.Contains(re.Message, "15s") {
		t.Fatalf("over-limit message = %q", re.Message)
	}
	// Direct submission goes through the same check.
	if _, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{Input: yamlInput(), Items: []string{engine.ItemTCPPing}, Backends: []string{"a"}, Params: &Params{DownloadSeconds: 30}}); !IsCode(err, CodeInvalid) {
		t.Fatalf("over-limit submit err = %v", err)
	}
	// Backend b has no override: the instance limit 40 applies.
	p, err := speedPreview(t, env, "alice", []string{"b"}, &Params{DownloadSeconds: 30})
	if err != nil {
		t.Fatalf("b within the instance limit: %v", err)
	}
	if got := p.BackendSpeed["b"]; got.MaxDownloadSeconds != 40 {
		t.Fatalf("b effective limit = %+v", got)
	}
	if got := p.BackendSpeed["a"]; got.MaxDownloadSeconds != 15 {
		t.Fatalf("a effective limit in preview = %+v", got)
	}
	if _, err := speedPreview(t, env, "alice", []string{"b"}, &Params{DownloadSeconds: 41}); !IsCode(err, CodeInvalid) {
		t.Fatalf("b above the instance limit err = %v", err)
	}
	if _, err := speedPreview(t, env, "alice", []string{"b"}, &Params{UploadSeconds: -1}); !IsCode(err, CodeInvalid) {
		t.Fatalf("negative duration err = %v", err)
	}

	// Default above limit is refused at both levels.
	if _, err := env.ctrl.SaveSpeed(ctx, "root", SpeedLimits{DefaultUploadSeconds: 30, MaxUploadSeconds: 20}); !IsCode(err, CodeInvalid) {
		t.Fatalf("global default above max err = %v", err)
	}
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{ID: "b", Name: "b", Kind: model.BackendLocal,
		SpeedLimits: &SpeedLimits{DefaultDownloadSeconds: 30, MaxDownloadSeconds: 20}}); !IsCode(err, CodeInvalid) {
		t.Fatalf("backend default above max err = %v", err)
	}
	if _, err := env.ctrl.SaveSpeed(ctx, "alice", SpeedLimits{}); !IsCode(err, CodeForbidden) && !IsCode(err, CodeUnauthorized) {
		t.Fatalf("non-admin SaveSpeed err = %v", err)
	}

	// A registration without duration fields keeps the stored ones.
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{ID: "a", Name: "Alpha", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{{Purpose: "latency", URL: "http://127.0.0.1:9"}}}); err != nil {
		t.Fatal(err)
	}
	if b, _ := env.ctrl.store.loadBackend("a"); b.MaxDownloadSeconds != 15 {
		t.Fatalf("registration without durations dropped the stored limit: %+v", b.SpeedLimits)
	}
}

func TestSpeedRulesAndRetestUseSameCheck(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("a", model.BackendOnline)
	ctx := context.Background()

	rule, err := env.ctrl.SaveRule(ctx, "alice", RuleInput{Name: "r", Items: []string{engine.ItemTCPPing}, Backends: []string{"a"}, Params: &Params{DownloadSeconds: 20}})
	if err != nil {
		t.Fatal(err)
	}
	if rule.Params.DownloadSeconds != 20 || rule.Params.UploadSeconds != 0 {
		t.Fatalf("rule durations must stay as entered: %+v", rule.Params)
	}
	first, err := env.ctrl.SubmitRule(ctx, "alice", rule.ID, yamlInput())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.SaveSpeed(ctx, "root", SpeedLimits{MaxDownloadSeconds: 15}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.SubmitRule(ctx, "alice", rule.ID, yamlInput()); !IsCode(err, CodeInvalid) {
		t.Fatalf("rule above the new limit err = %v", err)
	}
	if _, err := env.ctrl.Retest(ctx, "alice", first.TaskID); !IsCode(err, CodeInvalid) {
		t.Fatalf("retest above the new limit err = %v", err)
	}
	if _, err := env.ctrl.SaveRule(ctx, "alice", RuleInput{Name: "r2", Items: []string{engine.ItemTCPPing}, Backends: []string{"a"}, Params: &Params{DownloadSeconds: 20}}); !IsCode(err, CodeInvalid) {
		t.Fatalf("saving a rule above the limit err = %v", err)
	}
	// The earlier task keeps its frozen 20 s.
	res, err := env.ctrl.Result(ctx, "alice", first.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if res.BackendSpeed["a"].DownloadSeconds != 20 {
		t.Fatalf("existing task frozen speed = %+v", res.BackendSpeed)
	}
}

func TestSpeedSettingsHTTP(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("a", model.BackendOnline)
	api := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer api.Close()

	status, body := apiDo(t, api.URL, http.MethodPut, "/v1/admin/settings/speed", "alice", SpeedLimits{DefaultDownloadSeconds: 5})
	if status != http.StatusForbidden {
		t.Fatalf("non-admin speed save status = %d body=%s", status, body)
	}
	status, body = apiDo(t, api.URL, http.MethodPut, "/v1/admin/settings/speed", "root", SpeedLimits{DefaultDownloadSeconds: 30, MaxDownloadSeconds: 15})
	if status != http.StatusBadRequest {
		t.Fatalf("default above max status = %d body=%s", status, body)
	}
	status, body = apiDo(t, api.URL, http.MethodPut, "/v1/admin/settings/speed", "root", SpeedLimits{DefaultDownloadSeconds: 5, MaxDownloadSeconds: 15})
	if status != http.StatusOK {
		t.Fatalf("speed save status = %d body=%s", status, body)
	}
	status, body = apiDo(t, api.URL, http.MethodGet, "/v1/admin/settings", "root", nil)
	if status != http.StatusOK {
		t.Fatalf("settings status = %d body=%s", status, body)
	}
	var view SystemSettingsView
	if err := json.Unmarshal(body, &view); err != nil {
		t.Fatal(err)
	}
	if view.Speed.DefaultDownloadSeconds != 5 || view.Speed.MaxDownloadSeconds != 15 {
		t.Fatalf("settings speed = %+v", view.Speed)
	}

	// Backend form round trip: the four fields are read and written flat.
	status, body = apiDo(t, api.URL, http.MethodPost, "/v1/admin/backends", "root", map[string]any{
		"id": "a", "name": "a", "kind": "local", "state": "online", "max_download_seconds": 12, "default_download_seconds": 6,
	})
	if status != http.StatusOK {
		t.Fatalf("backend save status = %d body=%s", status, body)
	}
	status, body = apiDo(t, api.URL, http.MethodGet, "/v1/admin/backends", "root", nil)
	if status != http.StatusOK || !strings.Contains(string(body), `"max_download_seconds":12`) || !strings.Contains(string(body), `"speed_configurable":true`) {
		t.Fatalf("admin backends = %d %s", status, body)
	}

	// Over-limit task creation over HTTP is a 400 naming the backend.
	status, body = apiDo(t, api.URL, http.MethodPost, "/v1/tasks", "alice", map[string]any{
		"input": yamlInput(), "items": []string{engine.ItemTCPPing}, "backends": []string{"a"}, "params": map[string]int{"download_seconds": 13},
	})
	if status != http.StatusBadRequest || !strings.Contains(string(body), "12s") || !strings.Contains(string(body), "backend a") {
		t.Fatalf("over-limit task = %d %s", status, body)
	}
}

func TestScopedSpeedCombinesSelection(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("a", model.BackendOnline)
	env.registerBackend("b", model.BackendOnline)
	ctx := context.Background()
	if _, err := env.ctrl.SaveSpeed(ctx, "root", SpeedLimits{DefaultDownloadSeconds: 8, MaxUploadSeconds: 30}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{ID: "a", Name: "a", Kind: model.BackendLocal, State: model.BackendOnline,
		SpeedLimits: &SpeedLimits{MaxDownloadSeconds: 6, MaxUploadSeconds: 40}}); err != nil {
		t.Fatal(err)
	}
	s, err := env.ctrl.ScopedSpeed(ctx, "alice", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	want := SpeedEffective{DefaultDownloadSeconds: 6, DefaultUploadSeconds: 15, MaxDownloadSeconds: 6, MaxUploadSeconds: 30, DefaultDownloadThreads: 1, DefaultUploadThreads: 1}
	if s.Combined != want || len(s.Backends) != 2 {
		t.Fatalf("combined = %+v backends=%v, want %+v", s.Combined, s.Backends, want)
	}
	s, err = env.ctrl.ScopedSpeed(ctx, "alice", "", []string{"b"})
	if err != nil {
		t.Fatal(err)
	}
	if want := (SpeedEffective{DefaultDownloadSeconds: 8, DefaultUploadSeconds: 15, MaxUploadSeconds: 30, DefaultDownloadThreads: 1, DefaultUploadThreads: 1}); s.Combined != want {
		t.Fatalf("b only = %+v, want %+v", s.Combined, want)
	}
}

// TestEffectiveSpeedForCompatBackend covers the koipy forward entry: its
// backend ID resolves like any backend, and an unregistered ID uses the
// instance settings. A 60 s request against a 15 s limit is truncated.
func TestEffectiveSpeedForCompatBackend(t *testing.T) {
	env := newTestEnv(t, false)
	env.registerBackend("compat", model.BackendOnline)
	ctx := context.Background()
	if _, err := env.ctrl.SaveSpeed(ctx, "root", SpeedLimits{DefaultUploadSeconds: 4, MaxDownloadSeconds: 30}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{ID: "compat", Name: "compat", Kind: model.BackendLocal, State: model.BackendOnline,
		SpeedLimits: &SpeedLimits{MaxDownloadSeconds: 15}}); err != nil {
		t.Fatal(err)
	}
	e, err := env.ctrl.EffectiveSpeed(ctx, "compat")
	if err != nil {
		t.Fatal(err)
	}
	if d, u := e.Clamp(60, 0); d != 15 || u != 4 {
		t.Fatalf("compat clamp = %d,%d, want 15,4", d, u)
	}
	e, err = env.ctrl.EffectiveSpeed(ctx, "unregistered")
	if err != nil {
		t.Fatal(err)
	}
	if d, _ := e.Clamp(60, 0); d != 30 {
		t.Fatalf("unregistered compat clamp = %d, want the instance limit 30", d)
	}
}
