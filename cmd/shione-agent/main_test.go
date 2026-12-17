package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/agent"
	"github.com/tideecho/tideecho/internal/compat"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
	"github.com/tideecho/tideecho/internal/workerhttp"
)

// The lightweight agent must not link the control plane.
func TestDependenciesStayLight(t *testing.T) {
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go tool not on PATH")
	}
	out, err := exec.Command(goTool, "list", "-deps", ".").Output()
	if err != nil {
		t.Fatal(err)
	}
	deps := strings.Fields(string(out))
	if len(deps) == 0 {
		t.Fatal("go list returned no packages")
	}
	banned := []string{"internal/control", "internal/web", "internal/report", "internal/telegram", "internal/integration"}
	for _, pkg := range deps {
		for _, b := range banned {
			if strings.HasSuffix(pkg, "/"+b) || strings.Contains(pkg, "/"+b+"/") {
				t.Errorf("shione-agent depends on %s", pkg)
			}
		}
		if strings.Contains(pkg, "chromedp") {
			t.Errorf("shione-agent depends on %s", pkg)
		}
	}
	for _, want := range []string{"internal/agent", "internal/workerhttp", "internal/worker", "internal/compat"} {
		found := false
		for _, pkg := range deps {
			found = found || strings.HasSuffix(pkg, "/"+want)
		}
		if !found {
			t.Errorf("shione-agent does not link %s", want)
		}
	}
}

func runCLI(t *testing.T, client *http.Client, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	code := run(ctx, args, &stdout, &stderr, client)
	return code, stdout.String(), stderr.String()
}

func TestVersionAndUsage(t *testing.T) {
	code, out, _ := runCLI(t, nil, "-version")
	var info map[string]any
	if code != 0 || json.Unmarshal([]byte(out), &info) != nil {
		t.Fatalf("-version: %d %q", code, out)
	}
	if info["build"] != "lite" || info["version"] == "" || info["kernel"] == nil {
		t.Fatalf("version info: %v", info)
	}
	for _, args := range [][]string{nil, {"serve"}, {"agent"}, {"run", "extra"}} {
		if code, _, errOut := runCLI(t, nil, args...); code != 2 || !strings.Contains(errOut, "shione-agent enroll") {
			t.Fatalf("%v: %d %q", args, code, errOut)
		}
	}
	// enroll without server/code and without an existing credential.
	t.Setenv("SHIONE_AGENT_SERVER", "")
	t.Setenv("SHIONE_AGENT_CODE", "")
	if code, _, _ := runCLI(t, nil, "enroll", "--data-dir", t.TempDir()); code != 2 {
		t.Fatalf("enroll without code: %d", code)
	}
}

type fakeControl struct {
	mu      sync.Mutex
	headers map[string]http.Header
	counts  map[string]int
}

func (f *fakeControl) record(path string, h http.Header) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.headers == nil {
		f.headers = map[string]http.Header{}
	}
	if f.counts == nil {
		f.counts = map[string]int{}
	}
	f.headers[path] = h.Clone()
	f.counts[path]++
}

func (f *fakeControl) count(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.counts[path]
}

func (f *fakeControl) header(path string) http.Header {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.headers[path]
}

func newFakeControl(t *testing.T) (*fakeControl, *httptest.Server) {
	f := &fakeControl{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.record(r.URL.Path, r.Header)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/agent/enroll":
			if r.Header.Get("Authorization") != "Enrollment good-code" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"enrollment code was already used","code":"enrollment_used"}`))
				return
			}
			_, _ = w.Write([]byte(`{"backend_id":"agent-0001","credential":"secret-credential"}`))
		case "/v1/agent/connect":
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"revoked","code":"credential_revoked"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return f, srv
}

// Enrollment and the tunnel dial carry the lite build marker; the data
// directory keeps the format of the main program's agent.
func TestEnrollAndRunMarkLiteBuild(t *testing.T) {
	control, srv := newFakeControl(t)
	dir := t.TempDir()
	code, _, errOut := runCLI(t, srv.Client(), "agent", "enroll", "--server", srv.URL, "--code", "used-code", "--data-dir", dir)
	if code != agent.ExitRevoked || !strings.Contains(errOut, "enrollment_used") || strings.Contains(errOut, "used-code") {
		t.Fatalf("refused enrollment: %d %q", code, errOut)
	}

	code, _, errOut = runCLI(t, srv.Client(), "enroll", "--server", srv.URL, "--code", "good-code", "--data-dir", dir)
	if code != 0 {
		t.Fatalf("enroll: %d %s", code, errOut)
	}
	if got := control.header("/v1/agent/enroll").Get(workerhttp.AgentBuildHeader); got != workerhttp.AgentBuildLite {
		t.Fatalf("enroll build header %q", got)
	}
	st, _, err := agent.LoadState(dir)
	if err != nil || !st.Enrolled() || st.BackendID != "agent-0001" {
		t.Fatalf("state: %+v %v", st, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "agent.json")); err != nil {
		t.Fatal(err)
	}

	// The control service refuses the credential on the tunnel dial: the
	// agent exits with status 78 so systemd and Docker stop restarting it.
	code, _, errOut = runCLI(t, srv.Client(), "run", "--data-dir", dir)
	if code != agent.ExitRevoked {
		t.Fatalf("run with revoked credential: %d %s", code, errOut)
	}
	h := control.header("/v1/agent/connect")
	if h.Get(workerhttp.AgentBuildHeader) != workerhttp.AgentBuildLite || h.Get("X-Shione-Backend") != "agent-0001" {
		t.Fatalf("tunnel headers: %v", h)
	}
}

func TestComposeRestartWithStaleRevokedCodeIdlesThenEnrollsFreshCode(t *testing.T) {
	control, srv := newFakeControl(t)
	dir := t.TempDir()
	t.Setenv("SHIONE_DATA_DIR", dir)
	t.Setenv("SHIONE_AGENT_SERVER", srv.URL)
	t.Setenv("SHIONE_AGENT_CODE", "used-code")

	// 1. First Compose start with a rejected code exits 78 and records its hash.
	code, _, errOut := runCLI(t, srv.Client(), "run")
	if code != agent.ExitRevoked || !strings.Contains(errOut, "enrollment_used") || strings.Contains(errOut, "used-code") {
		t.Fatalf("first compose run: code=%d err=%q", code, errOut)
	}
	if got := control.count("/v1/agent/enroll"); got != 1 {
		t.Fatalf("enroll count after first run = %d, want 1", got)
	}
	st, ok, err := agent.LoadState(dir)
	if err != nil || !ok || st.RejectedCodeHash == "" {
		t.Fatalf("state after refused compose run = %+v ok=%v err=%v", st, ok, err)
	}

	// 2. Restart with the same stale env var idles instead of storming control.
	var stdout, stderr bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()
	if exitCode := run(ctx, []string{"run"}, &stdout, &stderr, srv.Client()); exitCode != 0 {
		t.Fatalf("stale restart exit = %d stderr=%q", exitCode, stderr.String())
	}
	if got := control.count("/v1/agent/enroll"); got != 1 {
		t.Fatalf("enroll count after stale restart = %d, want 1", got)
	}
	if !strings.Contains(stderr.String(), "Idle until stopped") || strings.Contains(stderr.String(), "used-code") {
		t.Fatalf("stale restart stderr = %q", stderr.String())
	}

	// 3. Updating SHIONE_AGENT_CODE to a fresh code enrolls immediately, then
	// records good-code's hash when the tunnel reports credential_revoked.
	t.Setenv("SHIONE_AGENT_CODE", "good-code")
	code, _, errOut = runCLI(t, srv.Client(), "run")
	if code != agent.ExitRevoked {
		t.Fatalf("run with fresh code (revoked connect): code=%d err=%q", code, errOut)
	}
	if got := control.count("/v1/agent/enroll"); got != 2 {
		t.Fatalf("enroll count after fresh code = %d, want 2", got)
	}
	if got := control.count("/v1/agent/connect"); got != 1 {
		t.Fatalf("connect count after fresh code = %d, want 1", got)
	}

	// 4. Restarting with the now-stale good-code idles with zero further enroll requests.
	stderr.Reset()
	ctx2, cancel2 := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel2()
	if exitCode := run(ctx2, []string{"run"}, &stdout, &stderr, srv.Client()); exitCode != 0 {
		t.Fatalf("post-revocation restart exit = %d stderr=%q", exitCode, stderr.String())
	}
	if got := control.count("/v1/agent/enroll"); got != 2 {
		t.Fatalf("enroll count after post-revocation restart = %d, want 2", got)
	}
}

type fakeCompatExec struct {
	delay     time.Duration
	inFlight  atomic.Int32
	maxActive atomic.Int32
}

func (e *fakeCompatExec) RunNode(_ context.Context, task compat.TaskNode) compat.NodeResult {
	cur := e.inFlight.Add(1)
	for {
		prev := e.maxActive.Load()
		if cur <= prev || e.maxActive.CompareAndSwap(prev, cur) {
			break
		}
	}
	if e.delay > 0 {
		time.Sleep(e.delay)
	}
	e.inFlight.Add(-1)

	ms := make([]model.Measurement, 0, len(task.Selection.Selected))
	for _, itemID := range task.Selection.Selected {
		val := 42.0
		if itemID == engine.ItemUpload {
			val = 88.0
		}
		ms = append(ms, model.Measurement{
			NodeID:   task.NodeID,
			ItemID:   itemID,
			Status:   model.StatusSuccess,
			HasValue: true,
			Value:    val,
		})
	}
	return compat.NodeResult{NodeID: task.NodeID, Measurements: ms}
}

func TestMiaoSpeedReverseValidation(t *testing.T) {
	dir := t.TempDir()
	// Missing token -> exit 2 without leaking anything.
	code, _, errOut := runCLI(t, nil, "run", "--data-dir", dir, "--miaospeed-connect", "ws://127.0.0.1:19999/rev")
	if code != 2 || !strings.Contains(errOut, "miaospeed-token") {
		t.Fatalf("missing token: code=%d err=%q", code, errOut)
	}
	// Invalid URL scheme -> exit 2.
	code, _, errOut = runCLI(t, nil, "run", "--data-dir", dir, "--miaospeed-connect", "http://127.0.0.1:19999/rev", "--miaospeed-token", "top-secret-token")
	if code != 2 || strings.Contains(errOut, "top-secret-token") {
		t.Fatalf("invalid url: code=%d err=%q", code, errOut)
	}
	// Invalid concurrency -> exit 2.
	code, _, errOut = runCLI(t, nil, "run", "--data-dir", dir, "--miaospeed-connect", "ws://127.0.0.1:19999/rev", "--miaospeed-token", "tok", "--miaospeed-concurrency", "0")
	if code != 2 || !strings.Contains(errOut, "miaospeed-concurrency") {
		t.Fatalf("invalid concurrency flag: code=%d err=%q", code, errOut)
	}
	// Invalid SHIONE_MIAOSPEED_CONCURRENCY env -> exit 2.
	t.Setenv("SHIONE_MIAOSPEED_CONCURRENCY", "not-a-number")
	code, _, errOut = runCLI(t, nil, "run", "--data-dir", dir, "--miaospeed-connect", "ws://127.0.0.1:19999/rev", "--miaospeed-token", "tok")
	if code != 2 || !strings.Contains(errOut, "SHIONE_MIAOSPEED_CONCURRENCY") {
		t.Fatalf("invalid concurrency env: code=%d err=%q", code, errOut)
	}
}

func TestMiaoSpeedReverseStandaloneAndSkipVerify(t *testing.T) {
	const (
		revToken      = "agent-msr-token-secret"
		revBuildToken = "agent-msr-build-secret"
	)

	// 1. Standalone mode via CLI flags over ws:// with concurrency=2 and upload=true.
	slave, err := compat.NewSlaveClient(compat.Slave{
		ID:         "agent-standalone",
		Reverse:    true,
		Path:       "/rev",
		Token:      revToken,
		BuildToken: revBuildToken,
		PoolSize:   2,
		Option: compat.Configs{
			ApiVersion:  3,
			PingAddress: "https://www.gstatic.com/generate_204",
			UploadURL:   "https://speed.example.test/upload",
		},
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer slave.Close()

	srvCtx, srvCancel := context.WithCancel(context.Background())
	defer srvCancel()
	revSrv := httptest.NewServer(slave.ReverseHandler(srvCtx))
	defer revSrv.Close()
	wsURL := strings.Replace(revSrv.URL, "http://", "ws://", 1) + "/rev?secret=do-not-log"

	exec := &fakeCompatExec{delay: 50 * time.Millisecond}
	agentCtx, agentCancel := context.WithCancel(context.Background())
	var stdout, stderr bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- runWithCompatExecutor(agentCtx, []string{
			"run",
			"--data-dir", t.TempDir(),
			"--miaospeed-connect", wsURL,
			"--miaospeed-token", revToken,
			"--miaospeed-build-token", revBuildToken,
			"--miaospeed-upload",
			"--miaospeed-concurrency", "2",
		}, &stdout, &stderr, nil, exec)
	}()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && (!slave.ReverseConnected() || !slave.ControlConnected()) {
		time.Sleep(15 * time.Millisecond)
	}
	if !slave.ReverseConnected() || !slave.ControlConnected() {
		agentCancel()
		<-done
		t.Fatalf("standalone shione-agent failed to connect msr-v1: stderr=%q", stderr.String())
	}

	ver, err := slave.ProbeVersion(context.Background())
	if err != nil || !strings.Contains(ver, "shione-agent") {
		agentCancel()
		<-done
		t.Fatalf("ProbeVersion = (%q, %v), want *-shione-agent", ver, err)
	}

	sel := model.ItemSelection{
		Selected: []string{engine.ItemTCPPing, engine.ItemUpload},
		Offered: []model.TestItem{
			{ID: engine.ItemTCPPing, Kind: model.MetricLatency, Enabled: true},
			{ID: engine.ItemUpload, Kind: model.MetricUpload, Direction: model.DirectionUpload, Enabled: true},
		},
	}
	res, err := slave.Run(context.Background(), worker.ExecRequest{
		TaskID:    "t-agent-rev",
		BackendID: "agent-standalone",
		Attempt:   1,
		Selection: sel,
		Nodes: []model.ProxyNode{
			{InstanceID: "n1", Name: "n1", Protocol: "socks5", Server: "127.0.0.1", Port: 1080, Config: map[string]any{"name": "n1", "type": "socks5", "server": "127.0.0.1", "port": 1080}},
			{InstanceID: "n2", Name: "n2", Protocol: "socks5", Server: "127.0.0.1", Port: 1081, Config: map[string]any{"name": "n2", "type": "socks5", "server": "127.0.0.1", "port": 1081}},
		},
	})
	if err != nil || res.Failure != nil {
		agentCancel()
		<-done
		t.Fatalf("slave.Run via shione-agent failed: res=%+v err=%v", res, err)
	}
	if exec.maxActive.Load() < 2 {
		t.Fatalf("expected concurrency >= 2, got maxActive=%d", exec.maxActive.Load())
	}
	agentCancel()
	if code := <-done; code != 0 {
		t.Fatalf("standalone exit code = %d, stderr=%q", code, stderr.String())
	}
	if strings.Contains(stderr.String(), revToken) || strings.Contains(stderr.String(), revBuildToken) || strings.Contains(stderr.String(), "do-not-log") {
		t.Fatalf("stderr leaked secrets: %q", stderr.String())
	}

	// 2. Env-var mode with SHIONE_MIAOSPEED_SKIP_VERIFY=true against self-signed TLS wss://.
	tlsSlave, err := compat.NewSlaveClient(compat.Slave{
		ID:      "agent-tls",
		Reverse: true,
		Path:    "/rev-tls",
		Token:   revToken,
		Option:  compat.Configs{ApiVersion: 2, PingAddress: "https://www.gstatic.com/generate_204"},
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer tlsSlave.Close()
	tlsSrv := httptest.NewTLSServer(tlsSlave.ReverseHandler(srvCtx))
	defer tlsSrv.Close()
	wssURL := strings.Replace(tlsSrv.URL, "https://", "wss://", 1) + "/rev-tls"

	t.Setenv("SHIONE_DATA_DIR", t.TempDir())
	t.Setenv("SHIONE_MIAOSPEED_CONNECT", wssURL)
	t.Setenv("SHIONE_MIAOSPEED_TOKEN", revToken)
	t.Setenv("SHIONE_MIAOSPEED_SKIP_VERIFY", "true")
	t.Setenv("SHIONE_MIAOSPEED_CONCURRENCY", "2")

	tlsCtx, tlsCancel := context.WithCancel(context.Background())
	var tlsOut, tlsErr bytes.Buffer
	tlsDone := make(chan int, 1)
	go func() {
		tlsDone <- runWithCompatExecutor(tlsCtx, []string{"run"}, &tlsOut, &tlsErr, nil, &fakeCompatExec{})
	}()

	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && !tlsSlave.ReverseConnected() {
		time.Sleep(15 * time.Millisecond)
	}
	connected := tlsSlave.ReverseConnected()
	tlsCancel()
	if code := <-tlsDone; code != 0 || !connected {
		t.Fatalf("TLS skip-verify env mode failed: connected=%v code=%d stderr=%q", connected, code, tlsErr.String())
	}
}

func TestMiaoSpeedReverseAlongsideShioneAgent(t *testing.T) {
	const revToken = "combined-rev-token"
	slave, err := compat.NewSlaveClient(compat.Slave{
		ID:      "agent-combined",
		Reverse: true,
		Path:    "/rev",
		Token:   revToken,
		Option:  compat.Configs{ApiVersion: 2, PingAddress: "https://www.gstatic.com/generate_204"},
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer slave.Close()

	srvCtx, srvCancel := context.WithCancel(context.Background())
	defer srvCancel()
	revSrv := httptest.NewServer(slave.ReverseHandler(srvCtx))
	defer revSrv.Close()
	wsURL := strings.Replace(revSrv.URL, "http://", "ws://", 1) + "/rev"

	var sawReverseWhileConnecting atomic.Bool
	ctrl := &fakeControl{}
	ctrlSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctrl.record(r.URL.Path, r.Header)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/agent/enroll":
			_, _ = w.Write([]byte(`{"backend_id":"agent-0001","credential":"secret-credential"}`))
		case "/v1/agent/connect":
			// Wait briefly for the concurrent msr-v1 reverse client to connect before returning revoked.
			waitUntil := time.Now().Add(3 * time.Second)
			for time.Now().Before(waitUntil) && !slave.ReverseConnected() {
				time.Sleep(15 * time.Millisecond)
			}
			sawReverseWhileConnecting.Store(slave.ReverseConnected())
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"revoked","code":"credential_revoked"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ctrlSrv.Close()

	dir := t.TempDir()
	code, _, errOut := runCLI(t, ctrlSrv.Client(), "enroll", "--server", ctrlSrv.URL, "--code", "good-code", "--data-dir", dir)
	if code != 0 {
		t.Fatalf("enroll failed: %d %q", code, errOut)
	}

	var stdout, stderr bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	exitCode := runWithCompatExecutor(ctx, []string{
		"run",
		"--data-dir", dir,
		"--miaospeed-connect", wsURL,
		"--miaospeed-token", revToken,
	}, &stdout, &stderr, ctrlSrv.Client(), &fakeCompatExec{})
	if exitCode != agent.ExitRevoked {
		t.Fatalf("combined mode exit = %d, want %d; stderr=%q", exitCode, agent.ExitRevoked, stderr.String())
	}
	if !sawReverseWhileConnecting.Load() {
		t.Fatalf("expected msr-v1 reverse client connected concurrently with Shione agent tunnel; stderr=%q", stderr.String())
	}
	if ctrl.count("/v1/agent/connect") != 1 {
		t.Fatalf("expected Shione agent tunnel dial, count=%d", ctrl.count("/v1/agent/connect"))
	}
	if !strings.Contains(stderr.String(), "connecting outbound MiaoSpeed reverse msr-v1") {
		t.Fatalf("expected outbound reverse startup log, stderr=%q", stderr.String())
	}
}
