package control

import (
	"context"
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
