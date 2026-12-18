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
	"strconv"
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
	ctrl, err := New(Config{Path: dir + "/setup.db", DisableGeoAutoUpdate: true})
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

func TestCustomProbeBackendAndNodeSelection(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)

	// Track whether the control-host direct fetch ever hits the target.
	directHits := 0
	mockSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		directHits++
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer mockSite.Close()

	probe := model.CustomProbe{
		ID:      "sel_probe",
		Name:    "Selection Probe",
		Enabled: true,
		URL:     mockSite.URL,
		Full:    model.ProbeMatch{StatusCodes: []int{200}},
	}

	// Register a MiaoSpeed slave, an online Remote backend, and an online Agent backend.
	env.ctrl.cfg.SlaveSupports = map[string]func(string) bool{"koipy-1": func(string) bool { return true }}
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "koipy-1", Name: "Koipy", Kind: model.BackendMiaoSpeed, State: model.BackendOnline,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "remote-1", Name: "Remote-1", Kind: model.BackendRemote, Address: "http://127.0.0.1:19999", State: model.BackendOnline,
	}); err != nil {
		t.Fatal(err)
	}
	remoteCalled := false
	env.executors["remote-1"] = &fakeExecutor{
		runFn: func(req worker.ExecRequest) (worker.ExecResult, error) {
			remoteCalled = true
			return worker.ExecResult{
				TaskID: req.TaskID, BackendID: req.BackendID, Attempt: req.Attempt,
				Measurements: []model.Measurement{{
					TaskID: req.TaskID, NodeID: req.Nodes[0].InstanceID, BackendID: req.BackendID,
					ItemID: probe.ItemID(), Kind: model.MetricService, Unit: model.UnitText,
					Status: model.StatusSuccess, HasText: true, Text: "完整解锁 · JP",
					ServiceRegion: "JP", Evidence: "http_probe_custom",
				}},
			}, nil
		},
	}
	agentID := enrollTestAgent(t, env.ctrl)
	s := &agentSession{backendID: agentID}
	attachTestSession(t, env.ctrl, s)
	if !env.ctrl.setAgentConnected(agentID, s, true, "v1") {
		t.Fatal("failed to mark agent online")
	}

	// 1. Non-local backends (MiaoSpeed, agent, or remote) without a sample node are rejected (no silent control-host fallback).
	for _, bid := range []string{"koipy-1", agentID, "remote-1"} {
		if _, err := env.ctrl.TestCustomProbe(ctx, "root", CustomProbeTestRequest{
			Probe: probe, BackendID: bid,
		}); !IsCode(err, CodeInvalid) {
			t.Fatalf("non-local %s without node err = %v, want %s", bid, err, CodeInvalid)
		}
	}
	if directHits != 0 {
		t.Fatalf("expected 0 direct control-host hits, got %d", directHits)
	}

	// 2. MiaoSpeed backend with a sample node executes through the backend executor.
	koipyCalled := false
	env.executors["koipy-1"] = &fakeExecutor{
		runFn: func(req worker.ExecRequest) (worker.ExecResult, error) {
			koipyCalled = true
			return worker.ExecResult{
				TaskID: req.TaskID, BackendID: req.BackendID, Attempt: req.Attempt,
				Measurements: []model.Measurement{{
					TaskID: req.TaskID, NodeID: req.Nodes[0].InstanceID, BackendID: req.BackendID,
					ItemID: probe.ItemID(), Kind: model.MetricService, Unit: model.UnitText,
					Status: model.StatusSuccess, HasText: true, Text: "完整解锁 · SG",
					ServiceRegion: "SG", Evidence: "miaospeed_script",
				}},
			}, nil
		},
	}
	sampleNode := yamlInput()
	koipyRes, err := env.ctrl.TestCustomProbe(ctx, "root", CustomProbeTestRequest{
		Probe: probe, BackendID: "koipy-1", Node: &sampleNode,
	})
	if err != nil || !koipyCalled || koipyRes.Status != model.StatusSuccess || koipyRes.Region != "SG" {
		t.Fatalf("MiaoSpeed custom probe test = (%+v, %v) koipyCalled=%v", koipyRes, err, koipyCalled)
	}

	// 3. Sample node without BackendID auto-selects online BackendRemote when agent is offline.
	s.close()
	env.ctrl.agents.detach(s)
	env.ctrl.setAgentConnected(agentID, s, false, "")
	res, err := env.ctrl.TestCustomProbe(ctx, "root", CustomProbeTestRequest{
		Probe: probe, Node: &sampleNode,
	})
	if err != nil {
		t.Fatalf("remote auto-selected probe test failed: %v", err)
	}
	if !remoteCalled || res.Status != model.StatusSuccess || res.Region != "JP" {
		t.Fatalf("remote probe test = %+v remoteCalled=%v", res, remoteCalled)
	}
	if directHits != 0 {
		t.Fatalf("expected 0 direct control-host hits when remote executed, got %d", directHits)
	}

	// 4. Sample node with ALL eligible backends offline returns CodeBackendOffline (no control-host fallback).
	if _, err := env.ctrl.Heartbeat(ctx, "root", "remote-1", model.BackendOffline, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.Heartbeat(ctx, "root", "koipy-1", model.BackendOffline, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.TestCustomProbe(ctx, "root", CustomProbeTestRequest{
		Probe: probe, Node: &sampleNode,
	}); !IsCode(err, CodeBackendOffline) {
		t.Fatalf("node with no online backend err = %v, want %s", err, CodeBackendOffline)
	}
	if directHits != 0 {
		t.Fatalf("expected 0 direct control-host hits when all backends offline, got %d", directHits)
	}
}

func TestCatalogPerBackendCapabilitiesIndependentOfEffectiveIDs(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")

	// b_min only supports latency; b_full supports latency, download and netflix; b_rem is remote.
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "b_min", Name: "Minimal", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{{Purpose: engine.PurposeLatency, URL: "http://127.0.0.1:1/lat"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "b_full", Name: "Full", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{
			{Purpose: engine.PurposeLatency, URL: "http://127.0.0.1:1/lat"},
			{Purpose: engine.PurposeDownload, URL: "http://127.0.0.1:1/dl", SizeBytes: 1 << 20},
			{Purpose: engine.PurposeService, Service: "netflix", URL: "https://www.netflix.com/title/81280792"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "b_rem", Name: "Remote", Kind: model.BackendRemote, Address: "http://127.0.0.1:19998", State: model.BackendOnline,
	}); err != nil {
		t.Fatal(err)
	}

	// Pin b_min in user preferences so effectiveIDs defaults to ["b_min"].
	if _, err := env.ctrl.SaveUserPreferences(ctx, "alice", UserPreferences{
		DefaultBackends: []string{"b_min"},
	}); err != nil {
		t.Fatal(err)
	}

	cat, err := env.ctrl.Catalog(ctx, "alice", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cat.DefaultBackends, []string{"b_min"}) {
		t.Fatalf("DefaultBackends = %v, want [b_min]", cat.DefaultBackends)
	}
	if got := cat.BackendItems["b_min"][engine.ItemDownload]; got != "unavailable" {
		t.Fatalf("b_min download = %q, want unavailable", got)
	}
	if got := cat.BackendItems["b_full"][engine.ItemDownload]; got != "available" {
		t.Fatalf("b_full download = %q, want available", got)
	}
	if got := cat.BackendItems["b_full"][engine.ServiceNetflix]; got != "available" {
		t.Fatalf("b_full netflix = %q, want available", got)
	}
	if got := cat.BackendItems["b_rem"][engine.ItemDownload]; got != "unknown" {
		t.Fatalf("b_rem download = %q, want unknown", got)
	}
	if got := cat.BackendItems["b_rem"][engine.ServiceNetflix]; got != "unknown" {
		t.Fatalf("b_rem netflix = %q, want unknown", got)
	}
}

func TestTaskSortByExposedAndAppliedInReportPNG(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)

	// Return distinct latencies so sort order visibly changes node order.
	env.executor("b1").runFn = func(req worker.ExecRequest) (worker.ExecResult, error) {
		var out []model.Measurement
		for i, n := range req.Nodes {
			val := float64(500 - i*100) // reverse latency order
			out = append(out, model.Measurement{
				TaskID: req.TaskID, NodeID: n.InstanceID, BackendID: req.BackendID,
				ItemID: engine.ItemTCPPing, Kind: model.MetricLatency, Unit: model.UnitMillisecond,
				Direction: model.DirectionRoundTrip, Status: model.StatusSuccess,
				HasValue: true, Value: val, TestedAt: time.Now(), Attempt: req.Attempt,
			})
		}
		return worker.ExecResult{TaskID: req.TaskID, BackendID: req.BackendID, Attempt: req.Attempt, Measurements: out}, nil
	}

	// Instance default = download_desc, user default = name, task explicit = latency_asc.
	if _, err := env.ctrl.SaveReportDefaults(ctx, "root", model.ReportPreferences{SortBy: model.SortDownloadDesc}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.SaveUserPreferences(ctx, "alice", UserPreferences{
		ReportPrefs: model.ReportPreferences{SortBy: model.SortName},
	}); err != nil {
		t.Fatal(err)
	}

	st, err := env.ctrl.DirectSubmit(ctx, "alice", SubmitRequest{
		Input:    yamlInput(),
		Items:    []string{engine.ItemTCPPing},
		Backends: []string{"b1"},
		Params:   &Params{SortBy: model.SortLatencyAsc},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.DispatchTask(ctx, st.TaskID); err != nil {
		t.Fatal(err)
	}

	res, err := env.ctrl.Result(ctx, "alice", st.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if res.SortBy != model.SortLatencyAsc {
		t.Fatalf("TaskResult.SortBy = %q, want %q", res.SortBy, model.SortLatencyAsc)
	}

	// Precedence: Query > Task explicit SortBy > User ReportPrefs > Instance defaults > original.
	optsTask, err := env.ctrl.ResolveTaskReportOptions(ctx, "alice", res.SortBy, model.ReportPreferences{})
	if err != nil || optsTask.SortBy != model.SortLatencyAsc {
		t.Fatalf("task-level resolved SortBy = %q err=%v, want %q", optsTask.SortBy, err, model.SortLatencyAsc)
	}
	optsQuery, err := env.ctrl.ResolveTaskReportOptions(ctx, "alice", res.SortBy, model.ReportPreferences{SortBy: model.SortUploadDesc})
	if err != nil || optsQuery.SortBy != model.SortUploadDesc {
		t.Fatalf("query-overridden SortBy = %q err=%v, want %q", optsQuery.SortBy, err, model.SortUploadDesc)
	}
	optsNoTaskSort, err := env.ctrl.ResolveTaskReportOptions(ctx, "alice", "", model.ReportPreferences{})
	if err != nil || optsNoTaskSort.SortBy != model.SortName {
		t.Fatalf("user-fallback SortBy = %q err=%v, want %q", optsNoTaskSort.SortBy, err, model.SortName)
	}

	// Also verify ephemeral task snapshot exposes SortBy.
	ephSt, err := env.ctrl.DirectSubmit(ctx, "alice", SubmitRequest{
		Input:     yamlInput(),
		Items:     []string{engine.ItemTCPPing},
		Backends:  []string{"b1"},
		Params:    &Params{SortBy: model.SortUnlocksDesc},
		Ephemeral: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.DispatchTask(ctx, ephSt.TaskID); err != nil {
		t.Fatal(err)
	}
	ephRes, err := env.ctrl.Result(ctx, "alice", ephSt.TaskID)
	if err != nil || ephRes.SortBy != model.SortUnlocksDesc {
		t.Fatalf("ephemeral TaskResult.SortBy = %q err=%v, want %q", ephRes.SortBy, err, model.SortUnlocksDesc)
	}
}

func TestConfigureGroupZeroMaxConcurrencyInheritsAllocation(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "b1", Name: "b1", Kind: model.BackendLocal, State: model.BackendOnline, MaxConcurrentNodes: 8,
		Targets: []engine.Target{{Purpose: engine.PurposeLatency, URL: "http://127.0.0.1:1/lat"}},
	}); err != nil {
		t.Fatal(err)
	}
	env.ctrl.SetGroupMemberVerifier(func(_ context.Context, groupID, telegramID string) (GroupMembership, error) {
		return GroupMembership{Member: groupID == "-100999", Admin: telegramID == "5001"}, nil
	})
	if _, err := env.ctrl.CreateUser(ctx, "root", UserInput{ID: "5001", Name: "gadmin", Role: RoleUser}); err != nil {
		t.Fatal(err)
	}

	alloc, err := env.ctrl.AllocateGroup(ctx, "root", GroupAllocation{
		ID: "-100999", Name: "ConcGroup", Enabled: true, Backends: []string{"b1"},
		Limits: GroupLimits{Tasks: 10, UploadBytes: -1, DownloadBytes: -1}, MaxConcurrency: 4,
	})
	if err != nil {
		t.Fatalf("AllocateGroup: %v", err)
	}
	if alloc.Policy.MaxConcurrency != 4 {
		t.Fatalf("initial policy max_concurrency = %d, want 4", alloc.Policy.MaxConcurrency)
	}

	// Omitting max_concurrency (0) inherits the instance allocation ceiling (4) without 403.
	updated, err := env.ctrl.ConfigureGroup(ctx, "5001", "-100999", GroupPolicy{
		Enabled: true, Backends: []string{"b1"},
		Limits: GroupLimits{Tasks: 10, UploadBytes: -1, DownloadBytes: -1},
		// MaxConcurrency intentionally 0
	})
	if err != nil {
		t.Fatalf("ConfigureGroup with max_concurrency=0 failed: %v", err)
	}
	if updated.Policy.MaxConcurrency != 4 {
		t.Fatalf("inherited max_concurrency = %d, want 4", updated.Policy.MaxConcurrency)
	}

	// Exceeding allocation ceiling still rejected with CodeForbidden.
	if _, err := env.ctrl.ConfigureGroup(ctx, "5001", "-100999", GroupPolicy{
		Enabled: true, Backends: []string{"b1"},
		Limits: GroupLimits{Tasks: 10, UploadBytes: -1, DownloadBytes: -1}, MaxConcurrency: 5,
	}); !IsCode(err, CodeForbidden) {
		t.Fatalf("ConfigureGroup exceeding allocation err = %v, want %s", err, CodeForbidden)
	}

	// Narrowing to 2 succeeds and checkConcurrency rejects 3.
	narrowed, err := env.ctrl.ConfigureGroup(ctx, "5001", "-100999", GroupPolicy{
		Enabled: true, Backends: []string{"b1"},
		Limits: GroupLimits{Tasks: 10, UploadBytes: -1, DownloadBytes: -1}, MaxConcurrency: 2,
	})
	if err != nil || narrowed.Policy.MaxConcurrency != 2 {
		t.Fatalf("narrowed group = %+v err=%v", narrowed, err)
	}
	if _, err := env.ctrl.DirectSubmit(ctx, "5001", SubmitRequest{
		GroupID: "-100999", Input: yamlInput(), Items: []string{engine.ItemTCPPing}, Backends: []string{"b1"},
		Params: &Params{Concurrency: 3},
	}); !IsCode(err, CodeInvalid) {
		t.Fatalf("group concurrency 3 > 2 err = %v, want %s", err, CodeInvalid)
	}
}

func TestStreamingPresetChatGPTURLAndSaveCustomProbesNegativeTimeout(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)

	// 1. Streaming preset configures chatgpt with official root URL (not /cdn-cgi/trace).
	foundChatGPT := false
	for _, preset := range TargetPresets() {
		if preset.ID != "streaming" {
			continue
		}
		for _, target := range preset.Targets {
			if target.Service == "chatgpt" {
				foundChatGPT = true
				if target.URL != "https://chatgpt.com/" {
					t.Fatalf("streaming chatgpt preset URL = %q, want %q", target.URL, "https://chatgpt.com/")
				}
			}
		}
	}
	if !foundChatGPT {
		t.Fatal("streaming preset missing chatgpt target")
	}

	// 2. SaveCustomProbes validates BEFORE normalizing so negative TimeoutSeconds is rejected.
	_, err := env.ctrl.SaveCustomProbes(ctx, "root", []model.CustomProbe{{
		ID:             "neg_timeout",
		Name:           "Negative Timeout",
		Enabled:        true,
		URL:            "https://example.com/",
		TimeoutSeconds: -5,
		Full:           model.ProbeMatch{StatusCodes: []int{200}},
	}})
	if !IsCode(err, CodeInvalid) {
		t.Fatalf("SaveCustomProbes with TimeoutSeconds=-5 err = %v, want %s", err, CodeInvalid)
	}
}

func TestSubmitRuleWithOptionsExplicitEmptyFilterOverridesRuleFilter(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)

	rule, err := env.ctrl.SaveRule(ctx, "alice", RuleInput{
		Name:     "JP-Only",
		Filter:   model.Filter{Include: []string{"JP"}},
		Items:    []string{engine.ItemTCPPing},
		Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatal(err)
	}

	in := yamlInput()
	emptyFilter := model.Filter{}
	st, err := env.ctrl.SubmitRuleWithOptions(ctx, "alice", rule.ID, RuleSubmitRequest{
		Input:  &in,
		Filter: &emptyFilter,
		Direct: true,
	})
	if err != nil {
		t.Fatalf("SubmitRuleWithOptions with explicit empty filter: %v", err)
	}
	rec, err := env.ctrl.store.loadTask(st.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Task.FilteredNodes != 4 || !rec.Task.Filter.Empty() {
		t.Fatalf("explicit empty filter was overwritten: filtered=%d filter=%+v", rec.Task.FilteredNodes, rec.Task.Filter)
	}
}

func TestReportHideColumnsClearingAndInheritance(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)

	// Submit & complete one task so we can render real PNGs over HTTP.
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

	// Helper to send raw JSON so we test exact wire semantics for omitted, null, and [] hide_columns.
	putRawJSON := func(path, user, rawJSON string) (int, []byte) {
		t.Helper()
		req, err := http.NewRequest(http.MethodPut, api.URL+path, strings.NewReader(rawJSON))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(UserHeader, user)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, data
	}

	fetchPNG := func(path string) []byte {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, api.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set(UserHeader, "alice")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status=%d body=%s", path, resp.StatusCode, string(data))
		}
		if _, err := png.DecodeConfig(bytes.NewReader(data)); err != nil {
			t.Fatalf("GET %s invalid PNG: %v", path, err)
		}
		return data
	}

	// 1. Unit check parseReportQueryPrefs for absent vs empty vs none vs values.
	for _, tc := range []struct {
		query   string
		wantNil bool
		want    []string
	}{
		{"", true, nil},
		{"?theme=dark", true, nil},
		{"?hide_columns=", false, []string{}},
		{"?hide_columns=none", false, []string{}},
		{"?hide_columns=NONE", false, []string{}},
		{"?hide_columns=%20,%20none%20", false, []string{}},
		{"?hide_columns=protocol,entry", false, []string{"protocol", "entry"}},
		{"?hide_columns=protocol&hide_columns=none", false, []string{"protocol"}},
	} {
		req := httptest.NewRequest(http.MethodGet, "/v1/tasks/t1/report.png"+tc.query, nil)
		parsed, err := ParseReportQueryPrefs(req)
		if err != nil {
			t.Fatalf("parseReportQueryPrefs(%q) err=%v", tc.query, err)
		}
		if tc.wantNil {
			if parsed.HideColumns != nil {
				t.Fatalf("parseReportQueryPrefs(%q) HideColumns=%#v, want nil", tc.query, parsed.HideColumns)
			}
		} else {
			if parsed.HideColumns == nil || !slices.Equal(parsed.HideColumns, tc.want) {
				t.Fatalf("parseReportQueryPrefs(%q) HideColumns=%#v, want non-nil %#v", tc.query, parsed.HideColumns, tc.want)
			}
		}
	}

	// 2. Set instance default hide_columns = ["protocol"].
	if code, body := putRawJSON("/v1/admin/settings/report", "root", `{"hide_columns":["protocol"]}`); code != http.StatusOK {
		t.Fatalf("PUT instance report defaults status=%d body=%s", code, body)
	}

	// 2a. User saves preferences omitting hide_columns -> inherits ["protocol"].
	if code, body := putRawJSON("/v1/preferences", "alice", `{"report_prefs":{"theme":"light"}}`); code != http.StatusOK {
		t.Fatalf("PUT prefs (omit hide_columns) status=%d body=%s", code, body)
	}
	prefs, err := env.ctrl.GetUserPreferences(ctx, "alice")
	if err != nil || prefs.ReportPrefs.HideColumns != nil {
		t.Fatalf("omitted hide_columns got %#v err=%v, want nil", prefs.ReportPrefs.HideColumns, err)
	}
	opts, err := env.ctrl.ResolveTaskReportOptions(ctx, "alice", "", model.ReportPreferences{})
	if err != nil || !slices.Equal(opts.HideColumns, []string{"protocol"}) {
		t.Fatalf("omitted hide_columns resolved = %#v err=%v, want [protocol]", opts.HideColumns, err)
	}

	// 2b. User saves preferences with "hide_columns": null -> still inherits ["protocol"].
	if code, body := putRawJSON("/v1/preferences", "alice", `{"report_prefs":{"hide_columns":null}}`); code != http.StatusOK {
		t.Fatalf("PUT prefs (null hide_columns) status=%d body=%s", code, body)
	}
	prefs, err = env.ctrl.GetUserPreferences(ctx, "alice")
	if err != nil || prefs.ReportPrefs.HideColumns != nil {
		t.Fatalf("null hide_columns got %#v err=%v, want nil", prefs.ReportPrefs.HideColumns, err)
	}
	opts, err = env.ctrl.ResolveTaskReportOptions(ctx, "alice", "", model.ReportPreferences{})
	if err != nil || !slices.Equal(opts.HideColumns, []string{"protocol"}) {
		t.Fatalf("null hide_columns resolved = %#v err=%v, want [protocol]", opts.HideColumns, err)
	}

	// 2c. Query ?hide_columns= and ?hide_columns=none clear inherited instance default ["protocol"].
	res, err := env.ctrl.Result(ctx, "alice", st.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	pageSpec := model.NewPage(0, len(res.NodeOrder), len(res.NodeOrder))
	expectedHidden, err := report.RenderPage(res.ResultSet, pageSpec, report.Options{Scale: 2, Theme: model.ReportThemeLight, Brand: "Shione", HideColumns: []string{"protocol"}})
	if err != nil {
		t.Fatal(err)
	}
	expectedAll, err := report.RenderPage(res.ResultSet, pageSpec, report.Options{Scale: 2, Theme: model.ReportThemeLight, Brand: "Shione", HideColumns: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(expectedHidden.PNG, expectedAll.PNG) {
		t.Fatal("test fixture sanity: expected hide_columns=[protocol] PNG to differ from show-all PNG")
	}

	// Without hide_columns query param -> inherits instance ["protocol"].
	pngInherited := fetchPNG("/v1/tasks/" + st.TaskID + "/report.png")
	if !bytes.Equal(pngInherited, expectedHidden.PNG) {
		t.Fatal("GET report.png without hide_columns did not inherit instance hide_columns=[protocol]")
	}
	// With ?hide_columns= -> clears inherited hide_columns and shows all columns.
	pngClearedEmpty := fetchPNG("/v1/tasks/" + st.TaskID + "/report.png?hide_columns=")
	if !bytes.Equal(pngClearedEmpty, expectedAll.PNG) {
		t.Fatal("GET report.png?hide_columns= did not clear inherited instance hide_columns")
	}
	// With ?hide_columns=none -> clears inherited hide_columns and shows all columns.
	pngClearedNone := fetchPNG("/v1/tasks/" + st.TaskID + "/report.png?hide_columns=none")
	if !bytes.Equal(pngClearedNone, expectedAll.PNG) {
		t.Fatal("GET report.png?hide_columns=none did not clear inherited instance hide_columns")
	}

	// 3. User explicitly saves "hide_columns": [] via PUT /v1/preferences -> persists [] and overrides instance default.
	if code, body := putRawJSON("/v1/preferences", "alice", `{"report_prefs":{"hide_columns":[]}}`); code != http.StatusOK {
		t.Fatalf("PUT prefs (empty hide_columns) status=%d body=%s", code, body)
	} else if !strings.Contains(string(body), `"hide_columns":[]`) {
		t.Fatalf("PUT prefs response did not preserve empty hide_columns: %s", body)
	}
	if code, body := apiDo(t, api.URL, http.MethodGet, "/v1/preferences", "alice", nil); code != http.StatusOK || !strings.Contains(string(body), `"hide_columns":[]`) {
		t.Fatalf("GET /v1/preferences did not return empty hide_columns: status=%d body=%s", code, body)
	}
	opts, err = env.ctrl.ResolveTaskReportOptions(ctx, "alice", "", model.ReportPreferences{})
	if err != nil || opts.HideColumns == nil || len(opts.HideColumns) != 0 {
		t.Fatalf("explicit empty user hide_columns resolved = %#v err=%v, want non-nil empty []string{}", opts.HideColumns, err)
	}
	pngUserCleared := fetchPNG("/v1/tasks/" + st.TaskID + "/report.png")
	if !bytes.Equal(pngUserCleared, expectedAll.PNG) {
		t.Fatal("GET report.png with user hide_columns=[] did not override instance hide_columns=[protocol]")
	}

	// 4. User sets personal hide_columns = ["protocol"], and ?hide_columns= overrides it on both /report.png and /reports/{number}/image.png.
	if code, body := putRawJSON("/v1/preferences", "alice", `{"report_prefs":{"hide_columns":["protocol"]}}`); code != http.StatusOK {
		t.Fatalf("PUT prefs ([protocol]) status=%d body=%s", code, body)
	}
	if pngPersonal := fetchPNG("/v1/tasks/" + st.TaskID + "/report.png"); !bytes.Equal(pngPersonal, expectedHidden.PNG) {
		t.Fatal("GET report.png did not apply personal hide_columns=[protocol]")
	}
	if pngOverridden := fetchPNG("/v1/tasks/" + st.TaskID + "/report.png?hide_columns="); !bytes.Equal(pngOverridden, expectedAll.PNG) {
		t.Fatal("GET report.png?hide_columns= did not override personal hide_columns=[protocol]")
	}
	if pngOverriddenNone := fetchPNG("/v1/tasks/" + st.TaskID + "/report.png?hide_columns=none"); !bytes.Equal(pngOverriddenNone, expectedAll.PNG) {
		t.Fatal("GET report.png?hide_columns=none did not override personal hide_columns=[protocol]")
	}
}

func TestReportFourThemesEndToEndControlAndEndpoint(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)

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

	// 1. parseReportQueryPrefs accepts all 4 themes (including mixed-case/whitespace) and empty,
	// and rejects unsupported theme names.
	for _, tc := range []struct {
		query string
		want  string
	}{
		{"", ""},
		{"?theme=", ""},
		{"?theme=light", model.ReportThemeLight},
		{"?theme=dark", model.ReportThemeDark},
		{"?theme=ocean", model.ReportThemeOcean},
		{"?theme=paper", model.ReportThemePaper},
		{"?theme=%20OCEAN%20", model.ReportThemeOcean},
		{"?theme=Paper", model.ReportThemePaper},
	} {
		req := httptest.NewRequest(http.MethodGet, "/v1/tasks/t1/report.png"+tc.query, nil)
		parsed, err := ParseReportQueryPrefs(req)
		if err != nil {
			t.Fatalf("parseReportQueryPrefs(%q) err = %v", tc.query, err)
		}
		if parsed.Theme != tc.want {
			t.Fatalf("parseReportQueryPrefs(%q).Theme = %q, want %q", tc.query, parsed.Theme, tc.want)
		}
	}
	for _, bad := range []string{"neon", "sepia", "midnight"} {
		req := httptest.NewRequest(http.MethodGet, "/v1/tasks/t1/report.png?theme="+bad, nil)
		if _, err := ParseReportQueryPrefs(req); !IsCode(err, CodeInvalid) {
			t.Fatalf("parseReportQueryPrefs(theme=%q) err = %v, want %s", bad, err, CodeInvalid)
		}
	}

	// 2. Instance defaults (PUT /v1/admin/settings/report) accept all 4 themes (normalized),
	// reflect in AdminSettings and Catalog, and reject invalid themes.
	if status, body := apiDo(t, api.URL, http.MethodPut, "/v1/admin/settings/report", "root", model.ReportPreferences{Theme: "neon"}); status != http.StatusBadRequest {
		t.Fatalf("invalid instance theme status = %d body = %s, want 400", status, body)
	}
	for _, theme := range []string{"OCEAN", model.ReportThemePaper, model.ReportThemeDark, model.ReportThemeLight, model.ReportThemeOcean} {
		want := strings.ToLower(strings.TrimSpace(theme))
		status, body := apiDo(t, api.URL, http.MethodPut, "/v1/admin/settings/report", "root", model.ReportPreferences{Theme: theme})
		if status != http.StatusOK {
			t.Fatalf("PUT instance report theme=%q status=%d body=%s", theme, status, body)
		}
		var saved model.ReportPreferences
		if err := json.Unmarshal(body, &saved); err != nil {
			t.Fatal(err)
		}
		if saved.Theme != want {
			t.Fatalf("PUT instance report theme=%q returned %q, want %q", theme, saved.Theme, want)
		}
		settings, err := env.ctrl.AdminSettings(ctx, "root")
		if err != nil || settings.ReportDefaults.Theme != want {
			t.Fatalf("AdminSettings ReportDefaults.Theme = %q err=%v, want %q", settings.ReportDefaults.Theme, err, want)
		}
		cat, err := env.ctrl.Catalog(ctx, "alice", "", nil)
		if err != nil || cat.ReportDefaults.Theme != want {
			t.Fatalf("Catalog ReportDefaults.Theme = %q err=%v, want %q", cat.ReportDefaults.Theme, err, want)
		}
	}

	// 3. User preferences (PUT/GET /v1/preferences) accept all 4 themes + "" (inherit) and reject invalid themes.
	if status, body := apiDo(t, api.URL, http.MethodPut, "/v1/preferences", "alice", UserPreferences{
		ReportPrefs: model.ReportPreferences{Theme: "sepia"},
	}); status != http.StatusBadRequest {
		t.Fatalf("invalid user theme status = %d body = %s, want 400", status, body)
	}
	// Instance default is currently "ocean".
	// Empty user theme inherits instance default ("ocean").
	if status, body := apiDo(t, api.URL, http.MethodPut, "/v1/preferences", "alice", UserPreferences{
		ReportPrefs: model.ReportPreferences{Theme: ""},
	}); status != http.StatusOK {
		t.Fatalf("PUT empty user theme status=%d body=%s", status, body)
	}
	if opts, err := env.ctrl.ResolveReportOptions(ctx, "alice", model.ReportPreferences{}); err != nil || opts.Theme != model.ReportThemeOcean {
		t.Fatalf("inherited instance ocean theme = %q err=%v, want ocean", opts.Theme, err)
	}
	// Explicit user theme "Paper" normalizes to "paper" and overrides instance default ("ocean").
	if status, body := apiDo(t, api.URL, http.MethodPut, "/v1/preferences", "alice", UserPreferences{
		ReportPrefs: model.ReportPreferences{Theme: " Paper "},
	}); status != http.StatusOK {
		t.Fatalf("PUT paper user theme status=%d body=%s", status, body)
	}
	status, body := apiDo(t, api.URL, http.MethodGet, "/v1/preferences", "alice", nil)
	if status != http.StatusOK {
		t.Fatalf("GET preferences status=%d body=%s", status, body)
	}
	var gotPrefs UserPreferences
	if err := json.Unmarshal(body, &gotPrefs); err != nil {
		t.Fatal(err)
	}
	if gotPrefs.ReportPrefs.Theme != model.ReportThemePaper {
		t.Fatalf("GET preferences theme = %q, want %q", gotPrefs.ReportPrefs.Theme, model.ReportThemePaper)
	}
	if opts, err := env.ctrl.ResolveReportOptions(ctx, "alice", model.ReportPreferences{}); err != nil || opts.Theme != model.ReportThemePaper {
		t.Fatalf("user paper theme = %q err=%v, want paper", opts.Theme, err)
	}
	// Query override supersedes user preference across all 4 themes.
	for _, theme := range model.ReportThemes() {
		opts, err := env.ctrl.ResolveReportOptions(ctx, "alice", model.ReportPreferences{Theme: theme})
		if err != nil || opts.Theme != theme {
			t.Fatalf("ResolveReportOptions(query theme=%q) = %q err=%v", theme, opts.Theme, err)
		}
	}

	// 4. Clearing instance defaults back to "" restores built-in default "light" (backward compatibility).
	if _, err := env.ctrl.SaveReportDefaults(ctx, "root", model.ReportPreferences{}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.SaveUserPreferences(ctx, "alice", UserPreferences{}); err != nil {
		t.Fatal(err)
	}
	if opts, err := env.ctrl.ResolveReportOptions(ctx, "alice", model.ReportPreferences{}); err != nil || opts.Theme != model.ReportThemeLight {
		t.Fatalf("built-in fallback theme = %q err=%v, want light", opts.Theme, err)
	}

	// 5. HTTP PNG endpoints (/v1/tasks/{id}/report.png and /v1/reports/{number}/image.png)
	// accept all 4 themes and reject invalid theme queries with 400.
	fetchPNG := func(path string) (int, []byte) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, api.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set(UserHeader, "alice")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, data
	}

	for _, theme := range model.ReportThemes() {
		for _, path := range []string{
			"/v1/tasks/" + st.TaskID + "/report.png?scale=1&theme=" + theme,
			"/v1/reports/" + strconv.FormatInt(st.ReportNumber, 10) + "/image.png?scale=1&theme=" + theme,
		} {
			code, data := fetchPNG(path)
			if code != http.StatusOK {
				t.Fatalf("GET %s status=%d body=%s", path, code, string(data))
			}
			if _, err := png.DecodeConfig(bytes.NewReader(data)); err != nil {
				t.Fatalf("GET %s invalid PNG: %v", path, err)
			}
		}
	}
	if code, _ := fetchPNG("/v1/tasks/" + st.TaskID + "/report.png?theme=invalid"); code != http.StatusBadRequest {
		t.Fatalf("GET report.png?theme=invalid status=%d, want 400", code)
	}
	if code, _ := fetchPNG("/v1/reports/" + strconv.FormatInt(st.ReportNumber, 10) + "/image.png?theme=invalid"); code != http.StatusBadRequest {
		t.Fatalf("GET reports/{number}/image.png?theme=invalid status=%d, want 400", code)
	}
}
