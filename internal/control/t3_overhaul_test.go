package control

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/report"
	"github.com/tideecho/tideecho/internal/worker"
)

func TestDirectSubmitAtomicAdmissionAndDiagnostics(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	env.registerBackend("b2", model.BackendOffline)

	api := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer api.Close()

	// 1. Auto-selects default online backend when Backends is omitted, writes 0 drafts.
	status, body := apiDo(t, api.URL, http.MethodPost, "/v1/tasks", "alice", SubmitRequest{
		Direct: true,
		Input:  yamlInput(),
		Items:  []string{engine.ItemTCPPing},
	})
	if status != http.StatusCreated {
		t.Fatalf("direct submit status = %d body = %s", status, body)
	}
	var created model.TaskStatus
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatal(err)
	}
	if created.TaskID == "" || created.ReportNumber <= 0 || !slices.Equal(created.Backends, []string{"b1"}) {
		t.Fatalf("direct submit result = %+v", created)
	}
	var draftCount int
	if err := env.ctrl.store.db.QueryRow("SELECT count(*) FROM drafts").Scan(&draftCount); err != nil || draftCount != 0 {
		t.Fatalf("draft count after direct submit = %d err=%v, want 0", draftCount, err)
	}

	taskCount := func() int {
		var n int
		if err := env.ctrl.store.db.QueryRow("SELECT count(*) FROM tasks").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	beforeTasks := taskCount()

	// 2. Empty nodes after filter -> HTTP 400 with diagnostics, no task created, no quota reserved.
	status, body = apiDo(t, api.URL, http.MethodPost, "/v1/tasks", "alice", SubmitRequest{
		Direct: true,
		Input:  yamlInput(),
		Filter: model.Filter{IncludeRegex: "^DOES_NOT_MATCH$"},
		Items:  []string{engine.ItemTCPPing},
	})
	if status != http.StatusBadRequest {
		t.Fatalf("filtered empty status = %d body = %s", status, body)
	}
	var errResp struct {
		Code    string                  `json:"code"`
		Error   string                  `json:"error"`
		Details DirectLaunchDiagnostics `json:"details"`
	}
	if err := json.Unmarshal(body, &errResp); err != nil {
		t.Fatal(err)
	}
	if errResp.Code != CodeInvalid || errResp.Details.Valid == 0 || errResp.Details.Filtered != 0 {
		t.Fatalf("filtered empty diagnostic = %+v", errResp)
	}
	if taskCount() != beforeTasks {
		t.Fatalf("empty filtered direct submit created a task: %d != %d", taskCount(), beforeTasks)
	}

	// 3. Invalid filter regex -> HTTP 400.
	status, body = apiDo(t, api.URL, http.MethodPost, "/v1/tasks", "alice", SubmitRequest{
		Direct: true,
		Input:  yamlInput(),
		Filter: model.Filter{IncludeRegex: "[invalid"},
		Items:  []string{engine.ItemTCPPing},
	})
	if status != http.StatusBadRequest || !strings.Contains(string(body), CodeInvalid) {
		t.Fatalf("invalid regex status = %d body = %s", status, body)
	}

	// 4. All selected backends offline -> HTTP 409 CodeBackendOffline with offline_backends, no task created.
	status, body = apiDo(t, api.URL, http.MethodPost, "/v1/tasks", "alice", SubmitRequest{
		Direct:   true,
		Input:    yamlInput(),
		Items:    []string{engine.ItemTCPPing},
		Backends: []string{"b2"},
	})
	if status != http.StatusConflict {
		t.Fatalf("all-offline direct submit status = %d body = %s", status, body)
	}
	errResp = struct {
		Code    string                  `json:"code"`
		Error   string                  `json:"error"`
		Details DirectLaunchDiagnostics `json:"details"`
	}{}
	if err := json.Unmarshal(body, &errResp); err != nil {
		t.Fatal(err)
	}
	if errResp.Code != CodeBackendOffline || !slices.Equal(errResp.Details.Offline, []string{"b2"}) {
		t.Fatalf("all-offline diagnostic = %+v", errResp)
	}
	if taskCount() != beforeTasks {
		t.Fatalf("all-offline direct submit created a task")
	}

	// 5. Unavailable item -> HTTP 400 CodeItemDisabled with unavailable diagnostic.
	status, body = apiDo(t, api.URL, http.MethodPost, "/v1/tasks", "alice", SubmitRequest{
		Direct:   true,
		Input:    yamlInput(),
		Items:    []string{"service.nonexistent"},
		Backends: []string{"b1"},
	})
	if status != http.StatusBadRequest {
		t.Fatalf("unavailable item status = %d body = %s", status, body)
	}
	errResp = struct {
		Code    string                  `json:"code"`
		Error   string                  `json:"error"`
		Details DirectLaunchDiagnostics `json:"details"`
	}{}
	if err := json.Unmarshal(body, &errResp); err != nil {
		t.Fatal(err)
	}
	if errResp.Code != CodeItemDisabled || !slices.Contains(errResp.Details.Unavailable, "service.nonexistent") {
		t.Fatalf("unavailable diagnostic = %+v", errResp)
	}

	// 6. Concurrency above backend MaxConcurrentNodes (default 1) -> HTTP 400 CodeInvalid.
	status, body = apiDo(t, api.URL, http.MethodPost, "/v1/tasks", "alice", SubmitRequest{
		Direct:   true,
		Input:    yamlInput(),
		Items:    []string{engine.ItemTCPPing},
		Backends: []string{"b1"},
		Params:   &Params{Concurrency: 8},
	})
	if status != http.StatusBadRequest || !strings.Contains(string(body), "concurrency") {
		t.Fatalf("excess concurrency status = %d body = %s", status, body)
	}

	// 7. Out-of-bounds timeout -> HTTP 400 CodeInvalid.
	status, body = apiDo(t, api.URL, http.MethodPost, "/v1/tasks", "alice", SubmitRequest{
		Direct:   true,
		Input:    yamlInput(),
		Items:    []string{engine.ItemTCPPing},
		Backends: []string{"b1"},
		Params:   &Params{TimeoutSeconds: 999},
	})
	if status != http.StatusBadRequest || !strings.Contains(string(body), "timeout_seconds") {
		t.Fatalf("excess timeout status = %d body = %s", status, body)
	}

	// 8. Quota exceeded -> HTTP 409 CodeQuotaExceeded, zero new tasks and zero extra reservation.
	if err := env.ctrl.SetPersonalLimits(ctx, "root", "alice", GroupLimits{Tasks: 1, UploadBytes: -1, DownloadBytes: -1}); err != nil {
		t.Fatal(err)
	}
	status, body = apiDo(t, api.URL, http.MethodPost, "/v1/tasks", "alice", SubmitRequest{
		Direct:   true,
		Input:    yamlInput(),
		Items:    []string{engine.ItemTCPPing},
		Backends: []string{"b1"},
	})
	if status != http.StatusConflict || !strings.Contains(string(body), CodeQuotaExceeded) {
		t.Fatalf("quota exceeded direct submit status = %d body = %s", status, body)
	}
	if taskCount() != beforeTasks {
		t.Fatalf("quota-exceeded direct submit created a task")
	}

	// 9. Continuation binder runs atomically inside direct submit transaction.
	if err := env.ctrl.SetPersonalLimits(ctx, "root", "alice", GroupLimits{Tasks: 10, UploadBytes: -1, DownloadBytes: -1}); err != nil {
		t.Fatal(err)
	}
	boundCont, boundTask := "", ""
	env.ctrl.SetContinuationBinder(func(_ context.Context, _ *sql.Tx, actor, groupID, continuationID, taskID string) error {
		boundCont, boundTask = continuationID, taskID
		return nil
	})
	contSt, err := env.ctrl.DirectSubmit(ctx, "alice", SubmitRequest{
		Input:          yamlInput(),
		Items:          []string{engine.ItemTCPPing},
		ContinuationID: "cont-direct-1",
	})
	if err != nil {
		t.Fatalf("direct submit with continuation: %v", err)
	}
	if boundCont != "cont-direct-1" || boundTask != contSt.TaskID {
		t.Fatalf("continuation binding = (%q, %q), want (cont-direct-1, %q)", boundCont, boundTask, contSt.TaskID)
	}
}

func TestCatalogPreferencesExtendedRulesAndRuleSubmit(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID:                 "b1",
		Name:               "Node-B1",
		Kind:               model.BackendLocal,
		State:              model.BackendOnline,
		MaxConcurrentNodes: 4,
		Targets: []engine.Target{
			{Purpose: engine.PurposeLatency, URL: "http://127.0.0.1:1/latency"},
			{Purpose: engine.PurposeDownload, URL: "http://127.0.0.1:1/download", SizeBytes: 1 << 20},
		},
	}); err != nil {
		t.Fatal(err)
	}

	api := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer api.Close()

	// Save two rules and verify single is_default invariant + description + sort_by + extended filter.
	r1, err := env.ctrl.SaveRule(ctx, "alice", RuleInput{
		Name:        "Rule One",
		Description: "Fast SS check",
		IsDefault:   true,
		SortBy:      model.SortLatencyAsc,
		Filter:      model.Filter{IncludeRegex: "HK|JP", Protocols: []string{"ss", "trojan"}},
		Items:       []string{engine.ItemTCPPing},
		Backends:    []string{"b1"},
		Params:      &Params{Concurrency: 2, TimeoutSeconds: 30},
	})
	if err != nil {
		t.Fatalf("save r1: %v", err)
	}
	if !r1.IsDefault || r1.Description != "Fast SS check" || r1.SortBy != model.SortLatencyAsc || r1.Params.Concurrency != 2 {
		t.Fatalf("r1 = %+v", r1)
	}
	r2, err := env.ctrl.SaveRule(ctx, "alice", RuleInput{
		Name:        "Rule Two",
		Description: "New default",
		IsDefault:   true,
		SortBy:      model.SortUnlocksDesc,
		Items:       []string{engine.ItemTCPPing},
		Backends:    []string{"b1"},
	})
	if err != nil {
		t.Fatalf("save r2: %v", err)
	}
	r1Reloaded, err := env.ctrl.store.loadRule(r1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if r1Reloaded.IsDefault || !r2.IsDefault {
		t.Fatalf("default flag not exclusive: r1=%v r2=%v", r1Reloaded.IsDefault, r2.IsDefault)
	}

	// Invalid regex / concurrency rejected in SaveRule.
	if _, err := env.ctrl.SaveRule(ctx, "alice", RuleInput{
		Name: "bad-regex", Filter: model.Filter{ExcludeRegex: "("}, Backends: []string{"b1"}, Items: []string{engine.ItemTCPPing},
	}); !IsCode(err, CodeInvalid) {
		t.Fatalf("bad regex rule err = %v", err)
	}
	if _, err := env.ctrl.SaveRule(ctx, "alice", RuleInput{
		Name: "bad-conc", Backends: []string{"b1"}, Items: []string{engine.ItemTCPPing}, Params: &Params{Concurrency: 10},
	}); !IsCode(err, CodeInvalid) {
		t.Fatalf("excess concurrency rule err = %v", err)
	}

	// PUT /v1/preferences & GET /v1/preferences round-trip.
	status, body := apiDo(t, api.URL, http.MethodPut, "/v1/preferences", "alice", UserPreferences{
		DefaultRuleID: r2.ID,
		LastBackends:  []string{"b1"},
		LastItems:     []string{engine.ItemTCPPing},
		LastFilter:    model.Filter{Protocols: []string{"ss"}},
		LastParams:    Params{Concurrency: 2, SortBy: model.SortLatencyAsc},
		ReportPrefs:   model.ReportPreferences{Theme: model.ReportThemeDark, Scale: 2, Brand: "MyBrand"},
	})
	if status != http.StatusOK {
		t.Fatalf("PUT preferences status = %d body = %s", status, body)
	}
	status, body = apiDo(t, api.URL, http.MethodGet, "/v1/preferences", "alice", nil)
	if status != http.StatusOK {
		t.Fatalf("GET preferences status = %d body = %s", status, body)
	}
	var gotPrefs UserPreferences
	if err := json.Unmarshal(body, &gotPrefs); err != nil {
		t.Fatal(err)
	}
	if gotPrefs.DefaultRuleID != r2.ID || gotPrefs.ReportPrefs.Theme != model.ReportThemeDark || gotPrefs.ReportPrefs.Brand != "MyBrand" {
		t.Fatalf("gotPrefs = %+v", gotPrefs)
	}

	// GET /v1/catalog returns side-effect-free catalog, presets, rules, preferences, concurrency caps.
	status, body = apiDo(t, api.URL, http.MethodGet, "/v1/catalog", "alice", nil)
	if status != http.StatusOK {
		t.Fatalf("GET catalog status = %d body = %s", status, body)
	}
	var cat CatalogView
	if err := json.Unmarshal(body, &cat); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cat.DefaultBackends, []string{"b1"}) || cat.MaxConcurrency["b1"] != 4 {
		t.Fatalf("catalog backends/conc = %+v %+v", cat.DefaultBackends, cat.MaxConcurrency)
	}
	if len(cat.QuickPresets) < 4 || len(cat.Rules) != 2 || cat.Preferences.DefaultRuleID != r2.ID {
		t.Fatalf("catalog presets/rules/prefs = %d / %d / %+v", len(cat.QuickPresets), len(cat.Rules), cat.Preferences)
	}
	var draftCount int
	_ = env.ctrl.store.db.QueryRow("SELECT count(*) FROM drafts").Scan(&draftCount)
	if draftCount != 0 {
		t.Fatalf("GET /v1/catalog had draft side effect: %d", draftCount)
	}

	// POST /v1/rules/{id}/submit supports extended payload (ephemeral, filter, params, direct).
	in := yamlInput()
	status, body = apiDo(t, api.URL, http.MethodPost, "/v1/rules/"+r2.ID+"/submit", "alice", RuleSubmitRequest{
		Input:     &in,
		Filter:    &model.Filter{Include: []string{"JP"}},
		Params:    &Params{Concurrency: 2, TimeoutSeconds: 25},
		Ephemeral: true,
		Direct:    true,
	})
	if status != http.StatusCreated {
		t.Fatalf("extended submitRule status = %d body = %s", status, body)
	}
	var ruleTask model.TaskStatus
	if err := json.Unmarshal(body, &ruleTask); err != nil {
		t.Fatal(err)
	}
	if !ruleTask.Ephemeral || ruleTask.TaskID == "" {
		t.Fatalf("extended rule submit task = %+v", ruleTask)
	}

	// Legacy flat InputRequest payload to POST /v1/rules/{id}/submit remains compatible.
	status, body = apiDo(t, api.URL, http.MethodPost, "/v1/rules/"+r2.ID+"/submit", "alice", yamlInput())
	if status != http.StatusCreated {
		t.Fatalf("legacy flat submitRule status = %d body = %s", status, body)
	}
}

func TestCustomProbesCRUDPresetsOnlineTestAndAgentHotSync(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)

	// Enroll & connect an agent session that captures pushed PUT /agent/config payloads.
	agentID := enrollTestAgent(t, env.ctrl)
	var pushMu sync.Mutex
	var pushed []worker.AgentConfig
	s := pipeAgentSession(t, agentID, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == "/agent/config" {
			var cfg worker.AgentConfig
			body, _ := io.ReadAll(r.Body)
			if err := json.Unmarshal(body, &cfg); err == nil {
				pushMu.Lock()
				pushed = append(pushed, cfg)
				pushMu.Unlock()
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"applied":true}`))
			return
		}
		http.NotFound(w, r)
	}))
	attachTestSession(t, env.ctrl, s)
	if !env.ctrl.activateAgentSession(ctx, s, "v1") {
		t.Fatal("failed to activate agent session")
	}

	// Mock target site for live online probe test.
	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Probe-Key") != "secret-1" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte("geo-blocked"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"unlocked":true,"region":"JP"}`))
	}))
	defer mockSite.Close()

	api := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer api.Close()

	// Non-admin rejected from /v1/admin/probes.
	if status, _ := apiDo(t, api.URL, http.MethodGet, "/v1/admin/probes", "alice", nil); status != http.StatusForbidden {
		t.Fatalf("non-admin GET probes status = %d, want 403", status)
	}

	// GET /v1/admin/probes exposes all 13 curated preset packs.
	status, body := apiDo(t, api.URL, http.MethodGet, "/v1/admin/probes", "root", nil)
	if status != http.StatusOK {
		t.Fatalf("GET probes status = %d body = %s", status, body)
	}
	var listResp struct {
		Probes []model.CustomProbe     `json:"probes"`
		Packs  []model.ProbePresetPack `json:"probe_preset_packs"`
	}
	if err := json.Unmarshal(body, &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Packs) != 13 {
		t.Fatalf("probe preset packs = %d, want 13", len(listResp.Packs))
	}

	// Invalid probe rejected strictly.
	badProbe := model.CustomProbe{
		ID:          "Bad ID!",
		Name:        "Bad",
		Enabled:     true,
		URL:         "ftp://invalid",
		Method:      "DELETE",
		Headers:     map[string]string{"X-Test": "line1\r\nline2"},
		TimeoutSeconds: 99,
		Full:        model.ProbeMatch{BodyRegex: "("},
		RegionRegex: "no-capture-group",
	}
	if status, _ := apiDo(t, api.URL, http.MethodPost, "/v1/admin/probes", "root", badProbe); status != http.StatusBadRequest {
		t.Fatalf("invalid probe create status = %d, want 400", status)
	}

	// Online test of valid custom probe via POST /v1/admin/probes/test.
	customProbe := model.CustomProbe{
		ID:             "abema_test",
		Name:           "Abema Custom",
		Description:    "Custom JP service",
		Enabled:        true,
		Order:          5,
		URL:            mockSite.URL,
		Method:         http.MethodGet,
		Headers:        map[string]string{"X-Probe-Key": "secret-1"},
		TimeoutSeconds: 5,
		Full:           model.ProbeMatch{StatusCodes: []int{200}, BodyRegex: `"unlocked":true`},
		Restricted:     model.ProbeMatch{StatusCodes: []int{403}, BodyRegex: `geo-blocked`},
		RegionRegex:    `"region":"([A-Z]{2})"`,
		RegionSource:   "body",
	}
	status, body = apiDo(t, api.URL, http.MethodPost, "/v1/admin/probes/test", "root", CustomProbeTestRequest{
		Probe:     customProbe,
		BackendID: "b1",
	})
	if status != http.StatusOK {
		t.Fatalf("POST probes/test status = %d body = %s", status, body)
	}
	var testRes engine.CustomProbeTestResult
	if err := json.Unmarshal(body, &testRes); err != nil {
		t.Fatal(err)
	}
	if testRes.Status != model.StatusSuccess || testRes.Region != "JP" || testRes.MatchedRule != "full" || testRes.HTTPStatus != 200 {
		t.Fatalf("probe test result = %+v", testRes)
	}

	// Create custom probe -> appears in Catalog, Preview, and hot-syncs to connected agent!
	status, body = apiDo(t, api.URL, http.MethodPost, "/v1/admin/probes", "root", customProbe)
	if status != http.StatusCreated {
		t.Fatalf("POST probes status = %d body = %s", status, body)
	}
	waitUntil(t, 3*time.Second, func() bool {
		pushMu.Lock()
		defer pushMu.Unlock()
		for _, cfg := range pushed {
			for _, p := range cfg.CustomProbes {
				if p.ID == "abema_test" {
					return true
				}
			}
		}
		return false
	})

	// SaveTargets updates BOTH local and connected agent (sharing targets), and agent reports accurate availability!
	streamingSpecs := TargetPresets()[2].Targets
	if len(streamingSpecs) < 10 {
		t.Fatalf("expected full streaming/AI preset targets, got %d", len(streamingSpecs))
	}
	if _, err := env.ctrl.SaveTargets(ctx, "root", append([]TargetSpec{{Purpose: "latency", URL: "http://127.0.0.1:9"}}, streamingSpecs...)); err != nil {
		t.Fatalf("SaveTargets streaming preset: %v", err)
	}
	waitUntil(t, 3*time.Second, func() bool {
		pushMu.Lock()
		defer pushMu.Unlock()
		for _, cfg := range pushed {
			if len(cfg.Targets) >= len(streamingSpecs)+1 {
				return true
			}
		}
		return false
	})

	// Verify agent backend accurately reports "available" for configured items & custom probe,
	// and "unavailable" for unconfigured items (bandwidth.download).
	cat, err := env.ctrl.Catalog(ctx, "alice", "", []string{agentID})
	if err != nil {
		t.Fatalf("Catalog for agent: %v", err)
	}
	if got := cat.BackendItems[agentID][engine.ItemTCPPing]; got != "available" {
		t.Fatalf("agent latency availability = %q, want available", got)
	}
	if got := cat.BackendItems[agentID][engine.ServiceNetflix]; got != "available" {
		t.Fatalf("agent netflix availability = %q, want available", got)
	}
	if got := cat.BackendItems[agentID]["service.custom.abema_test"]; got != "available" {
		t.Fatalf("agent custom probe availability = %q, want available", got)
	}
	if got := cat.BackendItems[agentID][engine.ItemDownload]; got != "unavailable" {
		t.Fatalf("agent unconfigured download availability = %q, want unavailable", got)
	}

	// Apply preset pack twice -> idempotent merge with zero duplicates.
	status, body = apiDo(t, api.URL, http.MethodPost, "/v1/admin/probes/presets", "root", ProbePresetApplyRequest{
		PackIDs: []string{"global"},
	})
	if status != http.StatusOK {
		t.Fatalf("POST probes/presets status = %d body = %s", status, body)
	}
	var presetResp struct {
		Probes []model.CustomProbe `json:"probes"`
		Added  int                 `json:"added"`
	}
	if err := json.Unmarshal(body, &presetResp); err != nil {
		t.Fatal(err)
	}
	if presetResp.Added == 0 {
		t.Fatalf("expected added > 0 on first preset apply")
	}
	status, body = apiDo(t, api.URL, http.MethodPost, "/v1/admin/probes/presets", "root", ProbePresetApplyRequest{
		PackIDs: []string{"global"},
	})
	if status != http.StatusOK {
		t.Fatalf("second POST probes/presets status = %d body = %s", status, body)
	}
	_ = json.Unmarshal(body, &presetResp)
	if presetResp.Added != 0 {
		t.Fatalf("expected idempotent 0 added on duplicate preset apply, got %d", presetResp.Added)
	}

	// Execute a task with the custom probe, then delete the custom probe and confirm
	// the historical task result still preserves the custom probe label cleanly.
	taskSt, err := env.ctrl.DirectSubmit(ctx, "alice", SubmitRequest{
		Input:    yamlInput(),
		Items:    []string{"service.custom.abema_test"},
		Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatalf("submit custom probe task: %v", err)
	}
	if err := env.ctrl.DispatchTask(ctx, taskSt.TaskID); err != nil {
		t.Fatalf("dispatch custom probe task: %v", err)
	}
	if req, ok := env.executor("b1").lastRequest(); !ok || len(req.CustomProbes) != 1 || req.CustomProbes[0].ID != "abema_test" {
		t.Fatalf("dispatched custom probes = %+v", req.CustomProbes)
	}

	// Update and delete custom probe.
	customProbe.Name = "Abema Updated"
	if status, body := apiDo(t, api.URL, http.MethodPut, "/v1/admin/probes/abema_test", "root", customProbe); status != http.StatusOK || !strings.Contains(string(body), "Abema Updated") {
		t.Fatalf("PUT probe status = %d body = %s", status, body)
	}
	if status, _ := apiDo(t, api.URL, http.MethodDelete, "/v1/admin/probes/abema_test", "root", nil); status != http.StatusOK {
		t.Fatalf("DELETE probe status = %d", status)
	}
	histRes, err := env.ctrl.Result(ctx, "alice", taskSt.TaskID)
	if err != nil {
		t.Fatalf("historical result after probe delete: %v", err)
	}
	item, ok := histRes.Selection.Item("service.custom.abema_test")
	if !ok || item.Label != "Abema Custom" {
		t.Fatalf("historical custom probe label lost: %+v ok=%v", item, ok)
	}
}

func TestReportPreferencesPrecedenceAndEndpointCustomization(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice", "bob")
	env.registerBackend("b1", model.BackendOnline)

	// Submit and complete one task for alice.
	st, err := env.ctrl.DirectSubmit(ctx, "alice", SubmitRequest{
		Input:    yamlInput(),
		Items:    []string{engine.ItemTCPPing},
		Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.DispatchTask(ctx, st.TaskID); err != nil {
		t.Fatal(err)
	}

	api := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer api.Close()

	// 1. Non-admin cannot update instance report defaults.
	if status, _ := apiDo(t, api.URL, http.MethodPut, "/v1/admin/settings/report", "alice", model.ReportPreferences{Theme: model.ReportThemeDark}); status != http.StatusForbidden {
		t.Fatalf("non-admin report defaults status = %d, want 403", status)
	}

	// 2. Built-in default: 2x light, Brand="Shione", MaskIP=true.
	opts, err := env.ctrl.ResolveReportOptions(ctx, "alice", model.ReportPreferences{})
	if err != nil {
		t.Fatal(err)
	}
	if opts.Scale != 2 || opts.Theme != model.ReportThemeLight || opts.Brand != "Shione" || opts.MaskIP == nil || !*opts.MaskIP {
		t.Fatalf("built-in report defaults = %+v", opts)
	}

	// 3. Instance defaults override built-in defaults.
	status, body := apiDo(t, api.URL, http.MethodPut, "/v1/admin/settings/report", "root", model.ReportPreferences{
		Theme:  model.ReportThemeDark,
		Brand:  "OrgBrand",
		Footer: "OrgFooter",
		SortBy: model.SortLatencyAsc,
	})
	if status != http.StatusOK {
		t.Fatalf("PUT report defaults status = %d body = %s", status, body)
	}
	opts, err = env.ctrl.ResolveReportOptions(ctx, "alice", model.ReportPreferences{})
	if err != nil {
		t.Fatal(err)
	}
	if opts.Theme != model.ReportThemeDark || opts.Brand != "OrgBrand" || opts.Footer != "OrgFooter" || opts.SortBy != model.SortLatencyAsc || opts.Scale != 2 {
		t.Fatalf("instance-merged report opts = %+v", opts)
	}

	// 4. User preferences override instance defaults.
	if _, err := env.ctrl.SaveUserPreferences(ctx, "alice", UserPreferences{
		ReportPrefs: model.ReportPreferences{
			Theme:  model.ReportThemeLight,
			Footer: "AliceFooter",
		},
	}); err != nil {
		t.Fatal(err)
	}
	opts, err = env.ctrl.ResolveReportOptions(ctx, "alice", model.ReportPreferences{})
	if err != nil {
		t.Fatal(err)
	}
	if opts.Theme != model.ReportThemeLight || opts.Brand != "OrgBrand" || opts.Footer != "AliceFooter" {
		t.Fatalf("user-merged report opts = %+v", opts)
	}

	// 5. Query parameters override user preferences & instance defaults.
	opts, err = env.ctrl.ResolveReportOptions(ctx, "alice", model.ReportPreferences{
		Scale: 1,
		Theme: model.ReportThemeDark,
		Title: "QueryTitle",
	})
	if err != nil {
		t.Fatal(err)
	}
	if opts.Scale != 1 || opts.Theme != model.ReportThemeDark || opts.Title != "QueryTitle" || opts.Footer != "AliceFooter" {
		t.Fatalf("query-merged report opts = %+v", opts)
	}

	// 6. HTTP /report.png respects scale=1 vs scale=2, rejects invalid params, and enforces cross-user auth.
	fetchPNG := func(user, query string) (int, []byte) {
		req, _ := http.NewRequest(http.MethodGet, api.URL+"/v1/tasks/"+st.TaskID+"/report.png"+query, nil)
		if user != "" {
			req.Header.Set(UserHeader, user)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, data
	}

	if code, _ := fetchPNG("bob", ""); code != http.StatusForbidden {
		t.Fatalf("cross-user report.png code = %d, want 403", code)
	}
	if code, _ := fetchPNG("alice", "?scale=3"); code != http.StatusBadRequest {
		t.Fatalf("invalid scale code = %d, want 400", code)
	}
	if code, _ := fetchPNG("alice", "?theme=neon"); code != http.StatusBadRequest {
		t.Fatalf("invalid theme code = %d, want 400", code)
	}

	code1, png1 := fetchPNG("alice", "?scale=1&theme=dark&title=Custom1x&hide_columns=protocol")
	if code1 != http.StatusOK {
		t.Fatalf("1x report.png status = %d body = %s", code1, string(png1))
	}
	cfg1, err := png.DecodeConfig(bytes.NewReader(png1))
	if err != nil {
		t.Fatalf("decode 1x png: %v", err)
	}

	code2, png2 := fetchPNG("alice", "?scale=2&theme=dark&title=Custom2x&hide_columns=protocol")
	if code2 != http.StatusOK {
		t.Fatalf("2x report.png status = %d body = %s", code2, string(png2))
	}
	cfg2, err := png.DecodeConfig(bytes.NewReader(png2))
	if err != nil {
		t.Fatalf("decode 2x png: %v", err)
	}
	if cfg2.Width <= cfg1.Width || cfg2.Height <= cfg1.Height {
		t.Fatalf("expected 2x PNG (%dx%d) larger than 1x PNG (%dx%d)", cfg2.Width, cfg2.Height, cfg1.Width, cfg1.Height)
	}
	// Verify rendered PNG matches direct report.RenderPage with resolved options.
	res, err := env.ctrl.Result(ctx, "alice", st.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	directOpts, err := env.ctrl.ResolveReportOptions(ctx, "alice", model.ReportPreferences{
		Scale: 2, Theme: model.ReportThemeDark, Title: "Custom2x", HideColumns: []string{"protocol"},
	})
	if err != nil {
		t.Fatal(err)
	}
	page, err := report.RenderPage(res.ResultSet, model.NewPage(0, len(res.NodeOrder), len(res.NodeOrder)), directOpts)
	if err != nil {
		t.Fatal(err)
	}
	directCfg, _ := png.DecodeConfig(bytes.NewReader(page.PNG))
	if cfg2.Width != directCfg.Width || cfg2.Height != directCfg.Height {
		t.Fatalf("HTTP PNG %dx%d != direct RenderPage %dx%d", cfg2.Width, cfg2.Height, directCfg.Width, directCfg.Height)
	}
}

func TestPartialServiceUnlockCountsAsCompleted(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "b1", Name: "b1", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{{Purpose: engine.PurposeService, Service: "netflix", URL: "https://www.netflix.com/title/81280792"}},
	}); err != nil {
		t.Fatal(err)
	}
	env.executors["b1"] = &fakeExecutor{
		runFn: func(req worker.ExecRequest) (worker.ExecResult, error) {
			var out []model.Measurement
			for _, n := range req.Nodes {
				out = append(out, model.Measurement{
					TaskID: req.TaskID, NodeID: n.InstanceID, BackendID: req.BackendID,
					ItemID: engine.ServiceNetflix, Kind: model.MetricService, Unit: model.UnitText,
					Status: model.StatusPartial, HasText: true, Text: "仅自制剧 · US",
					ServiceRegion: "US", Evidence: "http_probe_originals", PartialLabel: "仅自制剧",
					TestedAt: time.Now(), Attempt: req.Attempt,
				})
			}
			return worker.ExecResult{TaskID: req.TaskID, BackendID: req.BackendID, Attempt: req.Attempt, Measurements: out}, nil
		},
	}

	st, err := env.ctrl.DirectSubmit(ctx, "alice", SubmitRequest{
		Input:    yamlInput(),
		Items:    []string{engine.ServiceNetflix},
		Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.DispatchTask(ctx, st.TaskID); err != nil {
		t.Fatal(err)
	}
	final, err := env.ctrl.Status(ctx, "alice", st.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if final.State != model.TaskCompleted {
		t.Fatalf("originals-only service unlock state = %s, want completed (progress=%+v)", final.State, final.Progress)
	}
}

func TestSetupStatusAndCompleteSetupWithProbePresets(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	ctrl, err := New(Config{Path: dir + "/setup.db"})
	if err != nil {
		t.Fatal(err)
	}
	defer ctrl.Close()

	st, err := ctrl.SetupStatusInfo(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !st.NeedsSetup || len(st.ProbePresetPacks) != 13 {
		t.Fatalf("SetupStatusInfo = needs:%v packs:%d", st.NeedsSetup, len(st.ProbePresetPacks))
	}

	acc, _, err := ctrl.CompleteSetup(ctx, SetupRequest{
		Username:       "admin",
		Password:       "strong-password-123",
		PresetIDs:      []string{"basic", "streaming"},
		ProbePresetIDs: []string{"ai"},
	})
	if err != nil {
		t.Fatalf("CompleteSetup: %v", err)
	}
	probes, err := ctrl.ListCustomProbes(ctx, acc.ID)
	if err != nil || len(probes) == 0 {
		t.Fatalf("expected AI probe preset pack enabled during setup, got %d err=%v", len(probes), err)
	}
	settings, err := ctrl.AdminSettings(ctx, acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(settings.ProbePresetPacks) != 13 || len(settings.CustomProbes) == 0 || settings.ReportDefaults.Scale != 2 {
		t.Fatalf("AdminSettings = packs:%d probes:%d report:%+v", len(settings.ProbePresetPacks), len(settings.CustomProbes), settings.ReportDefaults)
	}
}
