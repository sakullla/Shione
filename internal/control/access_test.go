package control

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
)

// setMaxBackends stores the instance limit of backends per test.
func setMaxBackends(t *testing.T, c *Controller, n int) {
	t.Helper()
	if _, err := c.SaveTaskSettings(context.Background(), "root", TaskSettings{MaxBackends: n}); err != nil {
		t.Fatalf("save task settings: %v", err)
	}
}

// localBackendInput is the payload the Web console posts when editing a
// local backend: it never carries the hidden field.
func localBackendInput(id string) BackendInput {
	return BackendInput{
		ID: id, Name: id, Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{
			{Purpose: "latency", URL: "http://127.0.0.1:9"},
			{Purpose: "download", URL: "http://127.0.0.1:9/file", SizeBytes: 1024},
		},
	}
}

func setHidden(t *testing.T, base, id string, hidden bool) {
	t.Helper()
	in := localBackendInput(id)
	in.Hidden = &hidden
	status, body := apiDo(t, base, http.MethodPost, "/v1/admin/backends", "root", in)
	if status != http.StatusOK && status != http.StatusCreated {
		t.Fatalf("set hidden=%v on %s: status=%d body=%s", hidden, id, status, body)
	}
}

func viewIDs(views []BackendView) []string {
	out := make([]string, 0, len(views))
	for _, v := range views {
		out = append(out, v.ID)
	}
	return out
}

func storedHidden(t *testing.T, c *Controller, id string) bool {
	t.Helper()
	b, err := c.store.loadBackend(id)
	if err != nil {
		t.Fatalf("load backend %s: %v", id, err)
	}
	return b.Hidden
}

func TestHiddenBackendInvisibleAndRefusedToNonAdministrators(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	env.registerBackend("b2", model.BackendOnline)
	c, ctx := env.ctrl, context.Background()
	api := httptest.NewServer(NewServer(c, HeaderAuthenticator()).Handler())
	defer api.Close()
	items := []string{engine.ItemTCPPing}

	// Prepared while b2 is visible: a draft, a rule and a task using it.
	draft, err := c.Preview(ctx, "alice", PreviewRequest{Input: yamlInput(), Backends: []string{"b2"}, Items: items})
	if err != nil {
		t.Fatal(err)
	}
	rule, err := c.SaveRule(ctx, "alice", RuleInput{Name: "on b2", Backends: []string{"b2"}, Items: items})
	if err != nil {
		t.Fatal(err)
	}
	task, err := c.Submit(ctx, "alice", SubmitRequest{Input: yamlInput(), Backends: []string{"b2"}, Items: items})
	if err != nil {
		t.Fatal(err)
	}

	setHidden(t, api.URL, "b2", true)
	if !storedHidden(t, c, "b2") {
		t.Fatal("b2 not hidden")
	}

	// Lists.
	views, err := c.Backends(ctx, "alice")
	if err != nil || slices.Contains(viewIDs(views), "b2") || !slices.Contains(viewIDs(views), "b1") {
		t.Fatalf("alice backends %v %v", viewIDs(views), err)
	}
	status, body := apiDo(t, api.URL, http.MethodGet, "/v1/backends", "alice", nil)
	if status != http.StatusOK || strings.Contains(string(body), `"b2"`) {
		t.Fatalf("GET /v1/backends status=%d body=%s", status, body)
	}
	catalog, err := c.Catalog(ctx, "alice", "", nil)
	if err != nil || slices.Contains(viewIDs(catalog.Backends), "b2") || slices.Contains(catalog.DefaultBackends, "b2") {
		t.Fatalf("catalog %v defaults %v %v", viewIDs(catalog.Backends), catalog.DefaultBackends, err)
	}
	p, err := c.Preview(ctx, "alice", PreviewRequest{Input: yamlInput(), Items: items})
	if err != nil || slices.Contains(viewIDs(p.Backends), "b2") || p.BackendItems["b2"] != nil {
		t.Fatalf("preview backends %v %v", viewIDs(p.Backends), err)
	}
	if _, ok := p.BackendSpeed["b2"]; ok {
		t.Fatal("preview speed lists hidden backend")
	}
	usage, err := c.Usage(ctx, "alice", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range usage.Backends {
		if b.ID == "b2" {
			t.Fatal("usage lists hidden backend")
		}
	}
	speed, err := c.ScopedSpeed(ctx, "alice", "", nil)
	if _, ok := speed.Backends["b2"]; err != nil || ok {
		t.Fatalf("scoped speed lists hidden backend %v", err)
	}

	// Explicit selections.
	forbidden := func(name string, err error) {
		t.Helper()
		if !IsCode(err, CodeForbidden) {
			t.Fatalf("%s with hidden backend: %v", name, err)
		}
		if strings.Contains(err.Error(), "b2") {
			t.Fatalf("%s error names the hidden backend: %v", name, err)
		}
	}
	_, err = c.Preview(ctx, "alice", PreviewRequest{Input: yamlInput(), Backends: []string{"b2"}, Items: items})
	forbidden("preview", err)
	_, err = c.Submit(ctx, "alice", SubmitRequest{Input: yamlInput(), Backends: []string{"b2"}, Items: items})
	forbidden("submit", err)
	_, err = c.Submit(ctx, "alice", SubmitRequest{Input: yamlInput(), Backends: []string{"b2"}, Items: items, Direct: true})
	forbidden("direct submit", err)
	_, err = c.Submit(ctx, "alice", SubmitRequest{DraftID: draft.DraftID, Revision: draft.Revision})
	forbidden("confirm", err)
	_, err = c.SaveRule(ctx, "alice", RuleInput{Name: "new", Backends: []string{"b2"}, Items: items})
	forbidden("save rule", err)
	_, err = c.SubmitRule(ctx, "alice", rule.ID, yamlInput())
	forbidden("submit rule", err)
	_, err = c.RulePreview(ctx, "alice", rule.ID, yamlInput())
	forbidden("rule preview", err)
	_, err = c.Retest(ctx, "alice", task.TaskID)
	forbidden("retest", err)
	_, err = c.Catalog(ctx, "alice", "", []string{"b2"})
	forbidden("catalog", err)
	status, body = apiDo(t, api.URL, http.MethodGet, "/v1/catalog?backends=b2", "alice", nil)
	if status != http.StatusForbidden {
		t.Fatalf("GET /v1/catalog?backends=b2 status=%d body=%s", status, body)
	}
	status, body = apiDo(t, api.URL, http.MethodPost, "/v1/tasks", "alice", SubmitRequest{Input: yamlInput(), Backends: []string{"b2"}, Items: items})
	if status != http.StatusForbidden {
		t.Fatalf("POST /v1/tasks status=%d body=%s", status, body)
	}

	// Remembered backends drop the hidden one.
	prefs, err := c.SaveUserPreferences(ctx, "alice", UserPreferences{LastBackends: []string{"b2", "b1"}})
	if err != nil || !slices.Equal(prefs.LastBackends, []string{"b1"}) {
		t.Fatalf("last backends %v %v", prefs.LastBackends, err)
	}

	// Administrators still see and use it.
	views, err = c.Backends(ctx, "root")
	if err != nil {
		t.Fatal(err)
	}
	var seen bool
	for _, v := range views {
		if v.ID == "b2" {
			seen = v.Hidden
		} else if v.Hidden {
			t.Fatalf("%s marked hidden", v.ID)
		}
	}
	if !seen {
		t.Fatalf("admin view lacks hidden b2: %+v", views)
	}
	if _, err = c.Submit(ctx, "root", SubmitRequest{Input: yamlInput(), Backends: []string{"b2"}, Items: items}); err != nil {
		t.Fatalf("admin submit on hidden backend: %v", err)
	}
	if _, err = c.Catalog(ctx, "root", "", []string{"b2"}); err != nil {
		t.Fatalf("admin catalog: %v", err)
	}

	// Unhiding restores access.
	setHidden(t, api.URL, "b2", false)
	views, _ = c.Backends(ctx, "alice")
	if !slices.Contains(viewIDs(views), "b2") {
		t.Fatalf("unhidden backend not listed: %v", viewIDs(views))
	}
	if _, err = c.Submit(ctx, "alice", SubmitRequest{Input: yamlInput(), Backends: []string{"b2"}, Items: items}); err != nil {
		t.Fatalf("submit after unhide: %v", err)
	}
	if _, err = c.Retest(ctx, "alice", task.TaskID); err != nil {
		t.Fatalf("retest after unhide: %v", err)
	}
}

func TestHiddenBackendSurvivesRecordRewrites(t *testing.T) {
	env := newTestEnv(t, false)
	env.registerBackend("b1", model.BackendOnline)
	c, ctx := env.ctrl, context.Background()
	api := httptest.NewServer(NewServer(c, HeaderAuthenticator()).Handler())
	defer api.Close()
	setHidden(t, api.URL, "b1", true)

	// Web edit: the payload omits hidden.
	status, body := apiDo(t, api.URL, http.MethodPost, "/v1/admin/backends", "root", map[string]any{
		"id": "b1", "name": "renamed", "kind": model.BackendLocal, "max_concurrent_nodes": 3,
	})
	if status != http.StatusOK && status != http.StatusCreated {
		t.Fatalf("web edit status=%d body=%s", status, body)
	}
	if !storedHidden(t, c, "b1") {
		t.Fatal("web edit cleared hidden")
	}
	// Telegram /backend add re-registers with a bare input.
	if _, err := c.RegisterBackend(ctx, "root", BackendInput{ID: "b1", Name: "b1", Kind: model.BackendLocal}); err != nil {
		t.Fatal(err)
	}
	if !storedHidden(t, c, "b1") {
		t.Fatal("bare re-register cleared hidden")
	}
	// Heartbeat.
	if _, err := c.Heartbeat(ctx, "root", "b1", model.BackendOffline, nil); err != nil {
		t.Fatal(err)
	}
	if !storedHidden(t, c, "b1") {
		t.Fatal("heartbeat cleared hidden")
	}
	// Startup seed.
	if _, err := c.SeedConfiguredBackend(ctx, BackendInput{ID: "b1", Name: "b1", Kind: model.BackendLocal}); err != nil {
		t.Fatal(err)
	}
	if !storedHidden(t, c, "b1") {
		t.Fatal("seed cleared hidden")
	}

	// Agent backend: admin edit and agent connection state changes.
	agentID := enrollTestAgent(t, c)
	hidden := true
	if _, err := c.RegisterBackend(ctx, "root", BackendInput{ID: agentID, Name: "edge", Kind: model.BackendAgent, Hidden: &hidden}); err != nil {
		t.Fatal(err)
	}
	if !storedHidden(t, c, agentID) {
		t.Fatal("agent not hidden")
	}
	if _, err := c.RegisterBackend(ctx, "root", BackendInput{ID: agentID, Name: "edge-2", Kind: model.BackendAgent, MaxConcurrentNodes: 2}); err != nil {
		t.Fatal(err)
	}
	if !storedHidden(t, c, agentID) {
		t.Fatal("agent edit cleared hidden")
	}
	c.setAgentConnected(agentID, nil, false, "")
	if !storedHidden(t, c, agentID) {
		t.Fatal("agent state update cleared hidden")
	}
	unhide := false
	if _, err := c.RegisterBackend(ctx, "root", BackendInput{ID: agentID, Name: "edge", Kind: model.BackendAgent, Hidden: &unhide}); err != nil {
		t.Fatal(err)
	}
	if storedHidden(t, c, agentID) {
		t.Fatal("agent not unhidden")
	}
}

func TestHiddenBackendInGroupAllocation(t *testing.T) {
	env := newTestEnv(t, false)
	env.registerBackend("b1", model.BackendOnline)
	env.registerBackend("b2", model.BackendOnline)
	c, ctx := env.ctrl, context.Background()
	group := "-100077"
	if _, err := c.AllocateGroup(ctx, "root", GroupAllocation{ID: group, Name: "G", Enabled: true, Backends: []string{"b1", "b2"}, Limits: GroupLimits{Tasks: 10}}); err != nil {
		t.Fatal(err)
	}
	c.SetGroupMemberVerifier(func(ctx context.Context, g, tg string) (GroupMembership, error) {
		return GroupMembership{Member: true, Admin: tg == "103"}, nil
	})
	hidden := true
	in := localBackendInput("b2")
	in.Hidden = &hidden
	if _, err := c.RegisterBackend(ctx, "root", in); err != nil {
		t.Fatal(err)
	}
	items := []string{engine.ItemTCPPing}
	for _, member := range []string{"101", "103"} { // ordinary member and group admin
		views, err := c.ScopedBackends(ctx, member, group)
		if err != nil || !slices.Equal(viewIDs(views), []string{"b1"}) {
			t.Fatalf("%s group backends %v %v", member, viewIDs(views), err)
		}
		p, err := c.Preview(ctx, member, PreviewRequest{GroupID: group, Input: yamlInput(), Items: items})
		if err != nil || slices.Contains(viewIDs(p.Backends), "b2") {
			t.Fatalf("%s group preview %v %v", member, viewIDs(p.Backends), err)
		}
		if _, err = c.Preview(ctx, member, PreviewRequest{GroupID: group, Input: yamlInput(), Backends: []string{"b2"}, Items: items}); !IsCode(err, CodeForbidden) {
			t.Fatalf("%s group preview on hidden backend: %v", member, err)
		}
		if _, err = c.Submit(ctx, member, SubmitRequest{GroupID: group, Input: yamlInput(), Backends: []string{"b2"}, Items: items}); !IsCode(err, CodeForbidden) {
			t.Fatalf("%s group submit on hidden backend: %v", member, err)
		}
		usage, err := c.Usage(ctx, member, group)
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range usage.Backends {
			if b.ID == "b2" {
				t.Fatalf("%s group usage lists hidden backend", member)
			}
		}
	}
	if _, err := c.SaveRule(ctx, "103", RuleInput{GroupID: group, Name: "r", Backends: []string{"b2"}, Items: items}); !IsCode(err, CodeForbidden) {
		t.Fatalf("group rule on hidden backend: %v", err)
	}
	// A direct launch in the group only picks the visible backend.
	s, err := c.Submit(ctx, "101", SubmitRequest{GroupID: group, Input: yamlInput(), Items: items, Direct: true})
	if err != nil || !slices.Equal(s.Backends, []string{"b1"}) {
		t.Fatalf("group direct %v %v", s.Backends, err)
	}
}

func TestMaxBackendsPerTest(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	for _, id := range []string{"b1", "b2", "b3"} {
		env.registerBackend(id, model.BackendOnline)
	}
	c, ctx := env.ctrl, context.Background()
	api := httptest.NewServer(NewServer(c, HeaderAuthenticator()).Handler())
	defer api.Close()
	items := []string{engine.ItemTCPPing}

	settings, err := c.LoadTaskSettings(ctx)
	if err != nil || settings.MaxBackends != 1 {
		t.Fatalf("default task settings %+v %v", settings, err)
	}
	catalog, err := c.Catalog(ctx, "alice", "", nil)
	if err != nil || catalog.MaxBackends != 1 || len(catalog.DefaultBackends) != 0 || catalog.BackendSelectionMode != BackendSelectionManualRequired || catalog.BackendState != CatalogBackendsOK {
		t.Fatalf("default catalog max=%d defaults=%v mode=%q state=%q %v", catalog.MaxBackends, catalog.DefaultBackends, catalog.BackendSelectionMode, catalog.BackendState, err)
	}

	tooMany := func(name, actor string, err error, limit int) {
		t.Helper()
		if !IsCode(err, CodeInvalid) {
			t.Fatalf("%s for %s: %v", name, actor, err)
		}
		var re *RequestError
		if !errors.As(err, &re) || !strings.Contains(re.Message, "at most") {
			t.Fatalf("%s message %v", name, err)
		}
		d, ok := re.Details.(TooManyBackends)
		if !ok || d.MaxBackends != limit {
			t.Fatalf("%s details %#v", name, re.Details)
		}
	}
	two := []string{"b1", "b2"}
	for _, actor := range []string{"alice", "root"} {
		_, err = c.Submit(ctx, actor, SubmitRequest{Input: yamlInput(), Backends: two, Items: items})
		tooMany("submit", actor, err, 1)
		_, err = c.Preview(ctx, actor, PreviewRequest{Input: yamlInput(), Backends: two, Items: items})
		tooMany("preview", actor, err, 1)
		_, err = c.SaveRule(ctx, actor, RuleInput{Name: "two", Backends: two, Items: items})
		tooMany("save rule", actor, err, 1)
		_, err = c.Catalog(ctx, actor, "", two)
		tooMany("catalog", actor, err, 1)
	}
	// Duplicates count once.
	if _, err = c.Submit(ctx, "alice", SubmitRequest{Input: yamlInput(), Backends: []string{"b1", "b1"}, Items: items}); err != nil {
		t.Fatalf("duplicate selection: %v", err)
	}
	status, body := apiDo(t, api.URL, http.MethodPost, "/v1/tasks", "alice", SubmitRequest{Input: yamlInput(), Backends: two, Items: items})
	if status != http.StatusBadRequest || !strings.Contains(string(body), "at most 1") || !strings.Contains(string(body), "max_backends") {
		t.Fatalf("POST /v1/tasks over limit status=%d body=%s", status, body)
	}

	// Settings endpoint.
	status, body = apiDo(t, api.URL, http.MethodPut, "/v1/admin/settings/task", "alice", TaskSettings{MaxBackends: 3})
	if status != http.StatusForbidden {
		t.Fatalf("non-admin task settings status=%d body=%s", status, body)
	}
	for _, raw := range []any{map[string]any{"max_backends": 0}, map[string]any{"max_backends": -2}, map[string]any{}} {
		status, body = apiDo(t, api.URL, http.MethodPut, "/v1/admin/settings/task", "root", raw)
		if status != http.StatusBadRequest {
			t.Fatalf("invalid task settings %v status=%d body=%s", raw, status, body)
		}
	}
	status, body = apiDo(t, api.URL, http.MethodPut, "/v1/admin/settings/task", "root", TaskSettings{MaxBackends: 3})
	if status != http.StatusOK {
		t.Fatalf("save task settings status=%d body=%s", status, body)
	}
	var audited int
	if err = c.store.db.QueryRow("SELECT COUNT(*) FROM identity_audit WHERE action='settings.task' AND actor='root'").Scan(&audited); err != nil || audited != 1 {
		t.Fatalf("audit rows %d %v", audited, err)
	}
	status, body = apiDo(t, api.URL, http.MethodGet, "/v1/admin/settings", "root", nil)
	var view SystemSettingsView
	if status != http.StatusOK || json.Unmarshal(body, &view) != nil || view.Task.MaxBackends != 3 {
		t.Fatalf("admin settings status=%d body=%s", status, body)
	}
	status, body = apiDo(t, api.URL, http.MethodGet, "/v1/catalog", "alice", nil)
	if status != http.StatusOK || !strings.Contains(string(body), `"max_backends":3`) {
		t.Fatalf("catalog status=%d body=%s", status, body)
	}
	all := []string{"b1", "b2", "b3"}
	s, err := c.Submit(ctx, "alice", SubmitRequest{Input: yamlInput(), Backends: all, Items: items})
	if err != nil || len(s.Backends) != 3 {
		t.Fatalf("three backends %v %v", s.Backends, err)
	}
	if _, err = c.Submit(ctx, "alice", SubmitRequest{Input: yamlInput(), Backends: append(all, "b4"), Items: items}); IsCode(err, CodeInvalid) && strings.Contains(err.Error(), "at most") {
		t.Fatalf("unknown fourth backend reported as limit: %v", err)
	}

	// Direct launch with three online backends and no pinned default refuses silent selection.
	if _, err = c.Submit(ctx, "alice", SubmitRequest{Input: yamlInput(), Items: items, Direct: true}); !IsCode(err, CodeInvalid) {
		t.Fatalf("direct unpinned multi-backend err = %v, want %s", err, CodeInvalid)
	}
	catalog, err = c.Catalog(ctx, "alice", "", nil)
	if err != nil || len(catalog.DefaultBackends) != 0 || catalog.BackendSelectionMode != BackendSelectionManualRequired {
		t.Fatalf("catalog defaults %v mode=%q %v", catalog.DefaultBackends, catalog.BackendSelectionMode, err)
	}
	// Remembered LastBackends alone must NOT silently auto-select when multiple backends are online.
	if _, err = c.SaveUserPreferences(ctx, "alice", UserPreferences{LastBackends: []string{"b3", "b2"}}); err != nil {
		t.Fatal(err)
	}
	if _, err = c.Submit(ctx, "alice", SubmitRequest{Input: yamlInput(), Items: items, Direct: true}); !IsCode(err, CodeInvalid) {
		t.Fatalf("direct with only last_backends err = %v, want %s", err, CodeInvalid)
	}
	// An explicit pinned default backend is used when it is online.
	if _, err = c.SaveUserPreferences(ctx, "alice", UserPreferences{DefaultBackends: []string{"b3"}, LastBackends: []string{"b3", "b2"}}); err != nil {
		t.Fatal(err)
	}
	s, err = c.Submit(ctx, "alice", SubmitRequest{Input: yamlInput(), Items: items, Direct: true})
	if err != nil || !slices.Equal(s.Backends, []string{"b3"}) {
		t.Fatalf("direct pinned %v %v", s.Backends, err)
	}

	// Lowering the limit refuses an older rule over it and trims preferences.
	rule, err := c.SaveRule(ctx, "alice", RuleInput{Name: "all", Backends: all, Items: items})
	if err != nil {
		t.Fatal(err)
	}
	setMaxBackends(t, c, 2)
	_, err = c.SubmitRule(ctx, "alice", rule.ID, yamlInput())
	tooMany("submit rule", "alice", err, 2)
	prefs, err := c.SaveUserPreferences(ctx, "alice", UserPreferences{LastBackends: all})
	if err != nil || !slices.Equal(prefs.LastBackends, []string{"b1", "b2"}) {
		t.Fatalf("trimmed last backends %v %v", prefs.LastBackends, err)
	}
}
