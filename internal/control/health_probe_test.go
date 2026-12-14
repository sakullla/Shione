package control

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

type probeFakeManagedExecutor struct {
	fail atomic.Bool
	caps worker.Capabilities
}

func (p *probeFakeManagedExecutor) Run(ctx context.Context, req worker.ExecRequest) (worker.ExecResult, error) {
	return defaultSuccessResult(req), nil
}
func (p *probeFakeManagedExecutor) Status(ctx context.Context, taskID, backendID string, attempt int) (worker.ExecStatus, error) {
	return worker.ExecStatus{State: worker.ExecUnknown}, nil
}
func (p *probeFakeManagedExecutor) Start(ctx context.Context, req worker.ExecRequest) (worker.ExecStatus, error) {
	return worker.ExecStatus{State: worker.ExecCompleted}, nil
}
func (p *probeFakeManagedExecutor) Cancel(ctx context.Context, taskID, backendID string, attempt int) (worker.ExecStatus, error) {
	return worker.ExecStatus{State: worker.ExecCanceled}, nil
}
func (p *probeFakeManagedExecutor) Capabilities(ctx context.Context) (worker.Capabilities, error) {
	if p.fail.Load() {
		return worker.Capabilities{}, errors.New("dial tcp 10.0.0.55:9090: connect: connection refused")
	}
	return p.caps, nil
}

type probeFakeMiaoSpeedExecutor struct {
	fail atomic.Bool
}

func (p *probeFakeMiaoSpeedExecutor) Run(ctx context.Context, req worker.ExecRequest) (worker.ExecResult, error) {
	return defaultSuccessResult(req), nil
}
func (p *probeFakeMiaoSpeedExecutor) Status(ctx context.Context, taskID, backendID string, attempt int) (worker.ExecStatus, error) {
	return worker.ExecStatus{State: worker.ExecUnknown}, nil
}
func (p *probeFakeMiaoSpeedExecutor) Probe(ctx context.Context) error {
	if p.fail.Load() {
		return errors.New("ws dial failed: bearer secret_token_1234567890abcdef")
	}
	return nil
}

func TestForwardHealthProbeTransitionsThresholdBusyProtectionAndRecovery(t *testing.T) {
	ctx := context.Background()
	remoteExec := &probeFakeManagedExecutor{
		caps: worker.Capabilities{
			Durable:      true,
			Cancellation: true,
			Metered:      true,
			Version:      "v0.18.0-remote",
			Kernel:       model.KernelVersion{Name: "mihomo", CoreVersion: "v1.19.34"},
		},
	}
	msExec := &probeFakeMiaoSpeedExecutor{}

	env := newTestEnvWith(t, func(cfg *Config) {
		cfg.AutoDispatch = false
		cfg.SlaveSupports = map[string]func(string) bool{
			"ms-fwd": func(string) bool { return true },
		}
		cfg.ExecutorFor = func(b Backend) (worker.Executor, error) {
			switch b.ID {
			case "rem-1":
				return remoteExec, nil
			case "ms-fwd":
				return msExec, nil
			default:
				return &fakeExecutor{}, nil
			}
		}
	})
	env.setupUsers("alice")

	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "rem-1", Name: "Tokyo Remote", Kind: model.BackendRemote, Address: "http://10.0.0.55:9090", State: model.BackendUnknown,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "ms-fwd", Name: "HK MiaoSpeed", Kind: model.BackendMiaoSpeed, Address: "10.0.0.66:8765", State: model.BackendUnknown,
	}); err != nil {
		t.Fatal(err)
	}

	// Probe #1 (healthy): both become online with latency, version and checked_at.
	env.ctrl.ProbeForwardBackendsOnce(ctx)
	rem, err := env.ctrl.store.loadBackend("rem-1")
	if err != nil {
		t.Fatal(err)
	}
	if rem.State != model.BackendOnline || rem.ProbeLatencyMS < 1 || rem.ProbeCheckedAt == nil || rem.Version != "v0.18.0-remote" || rem.ConsecutiveFailures != 0 {
		t.Fatalf("rem-1 after healthy probe: %+v", rem)
	}
	ms, err := env.ctrl.store.loadBackend("ms-fwd")
	if err != nil {
		t.Fatal(err)
	}
	if ms.State != model.BackendOnline || ms.ProbeLatencyMS < 1 || ms.ProbeCheckedAt == nil {
		t.Fatalf("ms-fwd after healthy probe: %+v", ms)
	}

	// Simulate failures with default threshold = 2.
	remoteExec.fail.Store(true)
	msExec.fail.Store(true)

	// Failure #1: consecutive_failures=1 < threshold(2) -> still online (no flapping!).
	env.ctrl.ProbeForwardBackendsOnce(ctx)
	rem, _ = env.ctrl.store.loadBackend("rem-1")
	if rem.State != model.BackendOnline || rem.ConsecutiveFailures != 1 {
		t.Fatalf("after 1 failure want online+failures=1, got state=%s failures=%d", rem.State, rem.ConsecutiveFailures)
	}

	// Simulate rem-1 being busy running a task during failure #2 -> must NOT be marked offline!
	env.ctrl.scheduler.mu.Lock()
	env.ctrl.scheduler.running["busy_task"] = runningTask{id: "busy_task", backends: []string{"rem-1"}}
	env.ctrl.scheduler.mu.Unlock()

	env.ctrl.ProbeForwardBackendsOnce(ctx)
	rem, _ = env.ctrl.store.loadBackend("rem-1")
	ms, _ = env.ctrl.store.loadBackend("ms-fwd")
	if rem.State != model.BackendOnline {
		t.Fatalf("busy rem-1 must NOT be marked offline during active task; state=%s", rem.State)
	}
	if ms.State != model.BackendOffline || ms.ConsecutiveFailures != 2 {
		t.Fatalf("idle ms-fwd should be offline after 2 failures; state=%s failures=%d", ms.State, ms.ConsecutiveFailures)
	}
	if ms.Failure == nil || strings.Contains(ms.Failure.Message, "secret_token_1234567890abcdef") {
		t.Fatalf("ms-fwd failure must be redacted: %+v", ms.Failure)
	}

	// Release busy task on rem-1 -> next failure reaches threshold -> offline.
	env.ctrl.scheduler.finish("busy_task")
	env.ctrl.ProbeForwardBackendsOnce(ctx)
	rem, _ = env.ctrl.store.loadBackend("rem-1")
	if rem.State != model.BackendOffline || rem.ConsecutiveFailures != 2 {
		t.Fatalf("idle rem-1 should now be offline; state=%s failures=%d", rem.State, rem.ConsecutiveFailures)
	}

	// Recovery: once reachable again, single probe restores online and resets failures.
	remoteExec.fail.Store(false)
	env.ctrl.ProbeForwardBackendsOnce(ctx)
	rem, _ = env.ctrl.store.loadBackend("rem-1")
	if rem.State != model.BackendOnline || rem.ConsecutiveFailures != 0 || rem.Failure != nil || rem.ProbeLatencyMS < 1 {
		t.Fatalf("rem-1 did not recover cleanly: %+v", rem)
	}
}

func TestCheckBackendsSpaceIsolationAndHTTPFiltering(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("hk-1", model.BackendOnline)
	env.registerBackend("us-1", model.BackendOffline)
	hidden := true
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "secret-admin", Name: "Internal Secret", Kind: model.BackendRemote,
		Address: "http://192.168.99.9:8080", Token: "super_secret_tok", State: model.BackendOnline, Hidden: &hidden,
	}); err != nil {
		t.Fatal(err)
	}

	api := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer api.Close()

	// Non-admin user must NOT see hidden backend or any internal address/token.
	status, body := apiDo(t, api.URL, http.MethodGet, "/v1/backends/check", "alice", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /v1/backends/check status=%d body=%s", status, body)
	}
	if strings.Contains(string(body), "secret-admin") || strings.Contains(string(body), "192.168.99.9") || strings.Contains(string(body), "super_secret_tok") {
		t.Fatalf("non-admin /v1/backends/check leaked hidden backend or credentials: %s", body)
	}
	var res BackendCheckResult
	if err := json.Unmarshal(body, &res); err != nil {
		t.Fatal(err)
	}
	if res.Total != 2 || res.Online != 1 || res.Offline != 1 {
		t.Fatalf("unexpected counts: %+v", res)
	}

	// Filter by include & exclude query params.
	status, body = apiDo(t, api.URL, http.MethodGet, "/v1/backends/check?include=hk&exclude=us", "alice", nil)
	if status != http.StatusOK {
		t.Fatalf("filtered check status=%d body=%s", status, body)
	}
	var filtered BackendCheckResult
	if err := json.Unmarshal(body, &filtered); err != nil {
		t.Fatal(err)
	}
	if filtered.Total != 1 || filtered.Backends[0].ID != "hk-1" {
		t.Fatalf("filtered result = %+v, want only hk-1", filtered)
	}

	// Admin sees hidden backend too, still without raw address/token.
	status, body = apiDo(t, api.URL, http.MethodGet, "/v1/backends/check", "root", nil)
	if status != http.StatusOK {
		t.Fatalf("admin check status=%d body=%s", status, body)
	}
	if !strings.Contains(string(body), "secret-admin") || strings.Contains(string(body), "192.168.99.9") {
		t.Fatalf("admin check unexpected: %s", body)
	}

	// Group space isolation: group only granted hk-1 -> check with group_id only shows hk-1.
	env.ctrl.SetGroupMemberVerifier(func(ctx context.Context, groupID, telegramID string) (GroupMembership, error) {
		return GroupMembership{Member: telegramID == "501"}, nil
	})
	if _, err := env.ctrl.AllocateGroup(ctx, "root", GroupAllocation{
		ID: "-10099", Name: "G", Enabled: true, Backends: []string{"hk-1"}, Limits: GroupLimits{-1, -1, -1},
	}); err != nil {
		t.Fatal(err)
	}
	groupRes, err := env.ctrl.CheckBackends(ctx, "501", "-10099", BackendCheckFilter{}, false)
	if err != nil {
		t.Fatalf("group CheckBackends: %v", err)
	}
	if groupRes.Total != 1 || groupRes.Backends[0].ID != "hk-1" {
		t.Fatalf("group CheckBackends = %+v, want only hk-1", groupRes)
	}
	_ = time.Now()
}
