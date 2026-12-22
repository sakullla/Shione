package control

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

// subscriptionWithPrivateDNS is a full client configuration whose node
// servers depend on hosts and a private DoH nameserver.
const subscriptionWithPrivateDNS = `hosts:
  node-a.fixture.test: edge-a.fixture.test
dns:
  enable: true
  listen: 0.0.0.0:1053
  nameserver:
    - https://doh.private.fixture.test/dns-query/token-path
  proxy-server-nameserver:
    - udp://127.0.0.1:1053
proxies:
  - name: "A"
    type: socks5
    server: node-a.fixture.test
    port: 1080
  - name: "B"
    type: socks5
    server: node-b.fixture.test
    port: 1081
`

var privateDNSFragments = []string{"doh.private.fixture.test", "token-path", "edge-a.fixture.test", "resolver", "nameserver"}

func assertNoPrivateDNS(t *testing.T, what string, body string) {
	t.Helper()
	for _, s := range privateDNSFragments {
		if strings.Contains(body, s) {
			t.Fatalf("%s exposes %q: %s", what, s, body)
		}
	}
}

func TestSubscriptionResolverTravelsWithTaskSnapshot(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	exec := env.executor("b1")
	exec.runFn = func(req worker.ExecRequest) (worker.ExecResult, error) {
		res := defaultSuccessResult(req)
		for i := range res.Measurements {
			if len(req.Nodes) > 1 && res.Measurements[i].NodeID == req.Nodes[1].InstanceID {
				res.Measurements[i].Status = model.StatusFailed
				res.Measurements[i].HasValue = false
				res.Measurements[i].Message = model.SubscriptionDNSFailure(model.ResolveCauseTimeout)
			}
		}
		return res, nil
	}
	input := InputRequest{Kind: model.InputNativeYAML, Value: subscriptionWithPrivateDNS}
	api := NewServer(env.ctrl, HeaderAuthenticator()).Handler()

	// Preview (draft) path: the public preview never shows the settings.
	w := doAuthedJSON(t, api, "alice", http.MethodPost, "/v1/preview", mustJSON(t, PreviewRequest{Input: input, Items: []string{engine.ItemTCPPing}, Backends: []string{"b1"}}))
	if w.Code != http.StatusOK {
		t.Fatalf("preview: %d %s", w.Code, w.Body)
	}
	assertNoPrivateDNS(t, "preview", w.Body.String())
	var preview Preview
	if err := json.Unmarshal(w.Body.Bytes(), &preview); err != nil {
		t.Fatal(err)
	}
	status, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{DraftID: preview.DraftID, Revision: preview.Revision})
	if err != nil {
		t.Fatalf("confirm draft: %v", err)
	}
	if err := env.ctrl.DispatchTask(ctx, status.TaskID); err != nil {
		t.Fatal(err)
	}
	req, ok := exec.lastRequest()
	if !ok || req.Resolver == nil {
		t.Fatalf("dispatch carried no resolver: %+v", req.Resolver)
	}
	if got := req.Resolver.ServerNameservers(); len(got) != 1 || got[0] != "https://doh.private.fixture.test/dns-query/token-path" {
		t.Fatalf("dispatched nameservers = %v (self listen must be normalized away)", got)
	}
	if req.Resolver.Hosts["node-a.fixture.test"][0] != "edge-a.fixture.test" {
		t.Fatalf("dispatched hosts = %v", req.Resolver.Hosts)
	}
	if req.Nodes[0].Config["server"] != "node-a.fixture.test" {
		t.Fatal("control must not rewrite the node snapshot")
	}

	// The snapshot survives a restart (stored with task nodes).
	env.reopen(false)
	exec = env.executor("b1")
	rec, err := env.ctrl.store.loadTask(status.TaskID)
	if err != nil || rec.Resolver == nil || len(rec.Resolver.Nameserver) != 1 {
		t.Fatalf("stored resolver = %+v err=%v", rec.Resolver, err)
	}
	api = NewServer(env.ctrl, HeaderAuthenticator()).Handler()

	// Public status/result views carry the localized failure but no DNS settings.
	for _, path := range []string{"/v1/tasks/" + status.TaskID, "/v1/tasks/" + status.TaskID + "/result"} {
		w = doAuthedJSON(t, api, "alice", http.MethodGet, path, "")
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		assertNoPrivateDNS(t, path, w.Body.String())
	}

	// Retesting only the failed node reuses the frozen snapshot, including
	// its resolver profile.
	retest, err := env.ctrl.RetestWithOptions(ctx, "alice", status.TaskID, RetestRequest{FailedOnly: true})
	if err != nil {
		t.Fatalf("failed-only retest: %v", err)
	}
	if err := env.ctrl.DispatchTask(ctx, retest.TaskID); err != nil {
		t.Fatal(err)
	}
	req, _ = exec.lastRequest()
	if req.TaskID != retest.TaskID || len(req.Nodes) != 1 || req.Resolver == nil || len(req.Resolver.Hosts) != 1 {
		t.Fatalf("retest request nodes=%d resolver=%+v", len(req.Nodes), req.Resolver)
	}

	// A plain proxy list has no resolver and dispatches exactly as before.
	plain, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{Input: yamlInput(), Items: []string{engine.ItemTCPPing}, Backends: []string{"b1"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.DispatchTask(ctx, plain.TaskID); err != nil {
		t.Fatal(err)
	}
	if req, _ = exec.lastRequest(); req.TaskID != plain.TaskID || req.Resolver != nil {
		t.Fatalf("plain list resolver = %+v", req.Resolver)
	}
	raw, _ := json.Marshal(req)
	if strings.Contains(string(raw), `"resolver"`) {
		t.Fatal("a request without a profile must omit the resolver field for older backends")
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// dnsAwareExecutor advertises that it honors ExecRequest.Resolver (a current
// agent or worker). It is not metered, so dispatch still uses Run.
type dnsAwareExecutor struct{ fakeExecutor }

func (e *dnsAwareExecutor) Start(context.Context, worker.ExecRequest) (worker.ExecStatus, error) {
	return worker.ExecStatus{}, errors.New("not used")
}
func (e *dnsAwareExecutor) Cancel(context.Context, string, string, int) (worker.ExecStatus, error) {
	return worker.ExecStatus{}, errors.New("not used")
}
func (e *dnsAwareExecutor) Capabilities(context.Context) (worker.Capabilities, error) {
	return worker.Capabilities{SubscriptionDNS: true}, nil
}

// A backend that does not advertise subscription_dns (an older agent/worker
// or a third-party backend) ignores the resolver field: the preview warns and
// its result carries a bilingual notice instead of silently using its own DNS.
func TestOutdatedBackendIgnoringResolverIsReported(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("old", model.BackendOnline)
	env.executors["new"] = &dnsAwareExecutor{}
	env.registerBackend("new", model.BackendOnline)
	setMaxBackends(t, env.ctrl, 2)

	input := InputRequest{Kind: model.InputNativeYAML, Value: subscriptionWithPrivateDNS}
	preview, err := env.ctrl.Preview(ctx, "alice", PreviewRequest{Input: input, Items: []string{engine.ItemTCPPing}, Backends: []string{"old", "new"}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(preview.Warnings, subscriptionDNSUnsupportedWarning("old")) {
		t.Fatalf("preview warnings = %v, want the outdated-backend notice for old", preview.Warnings)
	}
	if slices.Contains(preview.Warnings, subscriptionDNSUnsupportedWarning("new")) {
		t.Fatalf("a backend that honors the resolver must not be warned about: %v", preview.Warnings)
	}
	status, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{DraftID: preview.DraftID, Revision: preview.Revision})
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
	old, okOld := result.BackendStates["old"]
	fresh, okNew := result.BackendStates["new"]
	if !okOld || !okNew {
		t.Fatalf("backend states = %+v", result.BackendStates)
	}
	if old.Notice == "" || !strings.Contains(old.Notice, "订阅 DNS") || !strings.Contains(old.NoticeEN, "subscription DNS") {
		t.Fatalf("old backend outcome = %+v, want the bilingual notice", old)
	}
	if fresh.Notice != "" || fresh.NoticeEN != "" {
		t.Fatalf("new backend outcome = %+v", fresh)
	}
	raw, _ := json.Marshal(result)
	assertNoPrivateDNS(t, "result", string(raw))

	// A task without a profile never gets the notice.
	plain, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{Input: yamlInput(), Items: []string{engine.ItemTCPPing}, Backends: []string{"old"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.DispatchTask(ctx, plain.TaskID); err != nil {
		t.Fatal(err)
	}
	result, err = env.ctrl.Result(ctx, "alice", plain.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if o := result.BackendStates["old"]; o.Notice != "" {
		t.Fatalf("plain task outcome = %+v", o)
	}
}

// A database already at schema v8 (v0.7.0/v0.8.0) has neither the resolver
// profile table nor the backend notice table. Reopening it with this build
// must add them, so older tasks still load and new tasks with a subscription
// resolver are scheduled, reported and annotated normally.
func TestSchemaV8DatabaseGainsResolverTablesOnUpgrade(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("old", model.BackendOnline)
	before, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{Input: yamlInput(), Items: []string{engine.ItemTCPPing}, Backends: []string{"old"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.DispatchTask(ctx, before.TaskID); err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.Close(); err != nil {
		t.Fatal(err)
	}
	env.ctrl = nil

	// Recreate the v8 layout: no v9 tables, no v9 history row.
	raw, err := sql.Open("sqlite", env.path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`DROP TABLE task_resolvers; DROP TABLE task_backend_notices;
DELETE FROM migration_history WHERE version >= 9; PRAGMA user_version = 8;`); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"task_resolvers", "task_backend_notices"} {
		var n int
		if err := raw.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?", name).Scan(&n); err != nil || n != 0 {
			t.Fatalf("fixture still has %s: n=%d err=%v", name, n, err)
		}
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	ctrl := env.reopen(false)
	db := ctrl.store.db
	if v := schemaVersion(t, db); v != 12 || currentSchemaVersion != 12 {
		t.Fatalf("schema version after upgrade = %d, want 12", v)
	}
	var history int
	if err := db.QueryRow("SELECT count(*) FROM migration_history WHERE version=9").Scan(&history); err != nil || history != 1 {
		t.Fatalf("migration_history v9 count=%d err=%v", history, err)
	}
	if pk := strings.Join(primaryKey(t, db, "task_resolvers"), ","); pk != "task_id" {
		t.Fatalf("task_resolvers primary key %q", pk)
	}
	if pk := strings.Join(primaryKey(t, db, "task_backend_notices"), ","); pk != "task_id,backend_id,code" {
		t.Fatalf("task_backend_notices primary key %q", pk)
	}

	// The task created before the upgrade loads without a profile.
	rec, err := ctrl.store.loadTask(before.TaskID)
	if err != nil || rec.Resolver != nil {
		t.Fatalf("pre-upgrade task resolver = %+v err=%v", rec.Resolver, err)
	}
	if _, err := ctrl.store.loadBackendRuns(before.TaskID); err != nil {
		t.Fatalf("loadBackendRuns on pre-upgrade task: %v", err)
	}
	if _, err := ctrl.Result(ctx, "alice", before.TaskID); err != nil {
		t.Fatalf("result of pre-upgrade task: %v", err)
	}

	// A new task with a subscription resolver is stored, dispatched and
	// annotated for a backend that ignores the profile.
	status, err := ctrl.Submit(ctx, "alice", SubmitRequest{Input: InputRequest{Kind: model.InputNativeYAML, Value: subscriptionWithPrivateDNS}, Items: []string{engine.ItemTCPPing}, Backends: []string{"old"}})
	if err != nil {
		t.Fatalf("submit with resolver after upgrade: %v", err)
	}
	rec, err = ctrl.store.loadTask(status.TaskID)
	if err != nil || rec.Resolver == nil || len(rec.Resolver.Nameserver) != 1 {
		t.Fatalf("stored resolver after upgrade = %+v err=%v", rec.Resolver, err)
	}
	if err := ctrl.DispatchTask(ctx, status.TaskID); err != nil {
		t.Fatal(err)
	}
	if req, ok := env.executor("old").lastRequest(); !ok || req.TaskID != status.TaskID || req.Resolver == nil {
		t.Fatalf("dispatch after upgrade carried no resolver")
	}
	runs, err := ctrl.store.loadBackendRuns(status.TaskID)
	if err != nil {
		t.Fatalf("loadBackendRuns after upgrade: %v", err)
	}
	if !slices.Contains(runs["old"].Notices, NoticeSubscriptionDNSUnsupported) {
		t.Fatalf("backend run notices after upgrade = %+v", runs["old"])
	}
	result, err := ctrl.Result(ctx, "alice", status.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if o := result.BackendStates["old"]; o.Notice == "" {
		t.Fatalf("outcome after upgrade = %+v, want the notice", o)
	}
}

func TestFakeIPOnlyResolverPersistsAcrossReloadAndDispatch(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)

	const fakeIPOnlySub = `dns:
  enable: true
  fake-ip-range: 100.64.0.1/10
  fake-ip-range6: fd00:1234::1/48
proxies:
  - name: "A"
    type: socks5
    server: node-a.fixture.test
    port: 1080
`
	status, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input:    InputRequest{Kind: model.InputNativeYAML, Value: fakeIPOnlySub},
		Items:    []string{engine.ItemTCPPing},
		Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatalf("submit fake-ip-only subscription: %v", err)
	}

	// Reopen SQLite before dispatch to prove FakeIPRanges survives persistence + reload.
	env.reopen(false)
	rec, err := env.ctrl.store.loadTask(status.TaskID)
	if err != nil {
		t.Fatalf("loadTask after reopen: %v", err)
	}
	wantRanges := []string{"100.64.0.0/10", "fd00:1234::/48"}
	if rec.Resolver == nil || !slices.Equal(rec.Resolver.FakeIPRanges, wantRanges) {
		t.Fatalf("reloaded resolver = %+v, want FakeIPRanges=%v", rec.Resolver, wantRanges)
	}
	if rec.Resolver.Active() || !rec.Resolver.Persistable() {
		t.Fatalf("reloaded resolver Active=%v Persistable=%v, want false/true", rec.Resolver.Active(), rec.Resolver.Persistable())
	}

	// Dispatch carries FakeIPRanges to the backend without raising an outdated custom-DNS notice.
	if err := env.ctrl.DispatchTask(ctx, status.TaskID); err != nil {
		t.Fatalf("DispatchTask after reopen: %v", err)
	}
	req, ok := env.executor("b1").lastRequest()
	if !ok || req.Resolver == nil || !slices.Equal(req.Resolver.FakeIPRanges, wantRanges) {
		t.Fatalf("dispatched resolver = %+v, want FakeIPRanges=%v", req.Resolver, wantRanges)
	}
	result, err := env.ctrl.Result(ctx, "alice", status.TaskID)
	if err != nil {
		t.Fatalf("Result: %v", err)
	}
	if o := result.BackendStates["b1"]; o.Notice != "" {
		t.Fatalf("fake-ip-only profile must not trigger custom-DNS notice: %+v", o)
	}
}

func TestNameserverPolicyPersistsAcrossReloadAndStaysRedacted(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)

	const policySub = `dns:
  enable: true
  nameserver:
    - https://doh.pub/dns-query
  nameserver-policy:
    "+.provider.fixture.test":
      - https://198.51.100.238:8080/dns-query
proxies:
  - name: "A"
    type: socks5
    server: hk01.provider.fixture.test
    port: 1080
`
	api := NewServer(env.ctrl, HeaderAuthenticator()).Handler()
	w := doAuthedJSON(t, api, "alice", http.MethodPost, "/v1/preview", mustJSON(t, PreviewRequest{
		Input:    InputRequest{Kind: model.InputNativeYAML, Value: policySub},
		Items:    []string{engine.ItemTCPPing},
		Backends: []string{"b1"},
	}))
	if w.Code != http.StatusOK {
		t.Fatalf("preview: %d %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), "198.51.100.238") {
		t.Fatalf("preview leaks policy DoH: %s", w.Body)
	}
	var preview Preview
	if err := json.Unmarshal(w.Body.Bytes(), &preview); err != nil {
		t.Fatal(err)
	}
	status, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{DraftID: preview.DraftID, Revision: preview.Revision})
	if err != nil {
		t.Fatalf("confirm draft: %v", err)
	}

	env.reopen(false)
	rec, err := env.ctrl.store.loadTask(status.TaskID)
	if err != nil || rec.Resolver == nil {
		t.Fatalf("reloaded resolver = %+v err=%v", rec.Resolver, err)
	}
	wantPolicy := []string{"https://198.51.100.238:8080/dns-query"}
	if !slices.Equal(rec.Resolver.NameserverPolicy["+.provider.fixture.test"], wantPolicy) {
		t.Fatalf("reloaded NameserverPolicy = %v, want %v", rec.Resolver.NameserverPolicy, wantPolicy)
	}
	if err := env.ctrl.DispatchTask(ctx, status.TaskID); err != nil {
		t.Fatalf("DispatchTask: %v", err)
	}
	req, ok := env.executor("b1").lastRequest()
	if !ok || req.Resolver == nil || !slices.Equal(req.Resolver.NameserverPolicy["+.provider.fixture.test"], wantPolicy) {
		t.Fatalf("dispatched resolver = %+v", req.Resolver)
	}
	api = NewServer(env.ctrl, HeaderAuthenticator()).Handler()
	for _, path := range []string{"/v1/tasks/" + status.TaskID, "/v1/tasks/" + status.TaskID + "/result"} {
		w = doAuthedJSON(t, api, "alice", http.MethodGet, path, "")
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		if strings.Contains(w.Body.String(), "198.51.100.238") {
			t.Fatalf("%s leaks policy DoH: %s", path, w.Body)
		}
	}
}
