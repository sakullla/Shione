package integration

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/agent"
	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

// syncBuffer collects log output written from several goroutines.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// recordingClient keeps every response body so the test can prove no secret
// is echoed by the API.
type recordingClient struct {
	mu     sync.Mutex
	bodies []string
}

func (c *recordingClient) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil || resp.Body == nil {
		return resp, err
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(raw))
	c.mu.Lock()
	c.bodies = append(c.bodies, string(raw))
	c.mu.Unlock()
	return resp, nil
}

func (c *recordingClient) all() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return strings.Join(c.bodies, "\n")
}

// slowTarget serves a download that trickles for several seconds so a tunnel
// can be cut while the attempt is still running.
func newSlowTarget(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/stream", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		chunk := bytes.Repeat([]byte("shione!!"), 2048)
		flusher, _ := w.(http.Flusher)
		for i := 0; i < 40; i++ {
			if _, err := w.Write(chunk); err != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
			select {
			case <-r.Context().Done():
				return
			case <-time.After(100 * time.Millisecond):
			}
		}
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) })
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

type agentProcess struct {
	cancel    context.CancelFunc
	done      chan error
	connected chan struct{}
}

func startAgent(t *testing.T, opts agent.Options) *agentProcess {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	p := &agentProcess{cancel: cancel, done: make(chan error, 1), connected: make(chan struct{}, 16)}
	opts.WorkerHandler = func(exec worker.Executor) http.Handler { return NewWorkerServer(exec, "") }
	opts.OnConnect = func() { p.connected <- struct{}{} }
	go func() { p.done <- agent.Run(ctx, opts) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-p.done:
		case <-time.After(10 * time.Second):
		}
	})
	return p
}

func (p *agentProcess) wait(t *testing.T, timeout time.Duration) error {
	t.Helper()
	select {
	case err := <-p.done:
		p.done <- err
		return err
	case <-time.After(timeout):
		t.Fatal("agent did not stop")
		return nil
	}
}

func agentView(t *testing.T, client *http.Client, base, id string) (control.AdminBackendDetail, bool) {
	t.Helper()
	var list struct {
		Backends []control.AdminBackendDetail `json:"backends"`
	}
	if getJSON(t, client, base+"/v1/admin/backends", "root-token", &list) != http.StatusOK {
		return control.AdminBackendDetail{}, false
	}
	for _, b := range list.Backends {
		if b.ID == id {
			return b, true
		}
	}
	return control.AdminBackendDetail{}, false
}

// TestAgentReverseBackendLifecycle drives a real agent through enrollment, the
// WebSocket/HTTP2 tunnel, a test that survives a cut tunnel, restart with the
// stored credential, configuration push, deletion and revocation.
func TestAgentReverseBackendLifecycle(t *testing.T) {
	var serverLog syncBuffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&serverLog, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	ctx := context.Background()
	proxy := newTestSocks5(t)
	target := newSlowTarget(t)
	app, err := Start(ctx, Config{
		Role:    RoleControl,
		DataDir: t.TempDir(),
		Control: Control{
			Listen: "127.0.0.1:0", Admins: []string{"root"}, AutoDispatch: boolPtr(true),
			APIAuth: APIAuth{Mode: "bearer", Tokens: map[string]string{"root-token": "root", "alice-token": "alice"}},
		},
		Users: []User{{ID: "alice", Grant: true}},
	})
	if err != nil {
		t.Fatalf("start control: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })
	base := app.ControlURL()
	recorder := &recordingClient{}
	client := &http.Client{Timeout: 30 * time.Second, Transport: recorder}

	// Non-administrators cannot issue codes.
	if code := postJSON(t, client, base+"/v1/admin/agent-enrollments", "alice-token", control.AgentEnrollmentInput{Name: "edge"}, nil); code != http.StatusForbidden {
		t.Fatalf("non-admin enrollment status = %d", code)
	}
	var issued control.AgentEnrollmentIssued
	if code := postJSON(t, client, base+"/v1/admin/agent-enrollments", "root-token", control.AgentEnrollmentInput{Name: "edge"}, &issued); code != http.StatusCreated {
		t.Fatalf("create enrollment status = %d", code)
	}
	secretCode := issued.Code
	recorder.mu.Lock()
	recorder.bodies = nil // the one response that legitimately shows the code
	recorder.mu.Unlock()

	dataDir := filepath.Join(t.TempDir(), "agent")
	var agentLog syncBuffer
	first := startAgent(t, agent.Options{DataDir: dataDir, Server: base + "/", Code: secretCode, Log: &agentLog})
	select {
	case <-first.connected:
	case err := <-first.done:
		t.Fatalf("agent stopped: %v\n%s", err, agentLog.String())
	case <-time.After(60 * time.Second):
		t.Fatalf("agent never connected\n%s", agentLog.String())
	}
	st, ok, err := agent.LoadState(dataDir)
	if err != nil || !ok || !st.Enrolled() {
		t.Fatalf("agent state = %+v ok=%v err=%v", st, ok, err)
	}
	backendID, credential := st.BackendID, st.Credential
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dataDir, agent.StateFile))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("agent.json mode = %v err=%v", info.Mode(), err)
		}
	}
	waitFor(t, 30*time.Second, "agent online", func() bool {
		v, ok := agentView(t, client, base, backendID)
		return ok && v.State == model.BackendOnline
	})
	view, _ := agentView(t, client, base, backendID)
	if view.Kind != model.BackendAgent || !view.TargetsMissing || view.Version == "" || view.Address != "" {
		t.Fatalf("agent view = %+v", view)
	}

	// The same code cannot be redeemed twice and the refusal never echoes it.
	again, err := agent.Enroll(ctx, agent.Options{DataDir: t.TempDir(), Server: base, Code: secretCode, Log: &agentLog, HTTPClient: client})
	var rejected *agent.RejectedError
	if !errors.As(err, &rejected) || rejected.Code != control.CodeEnrollmentUsed {
		t.Fatalf("second enrollment = %+v err=%v", again, err)
	}

	// Targets saved by the administrator travel through the tunnel.
	targets := []engine.Target{
		{Purpose: "latency", URL: target.URL},
		{Purpose: "download", URL: target.URL + "/stream", SizeBytes: 1 << 20},
	}
	if code := postJSON(t, client, base+"/v1/admin/backends", "root-token", control.BackendInput{ID: backendID, Name: "edge", Targets: targets, MaxConcurrentNodes: 2}, nil); code != http.StatusOK {
		t.Fatalf("save agent targets status = %d", code)
	}
	// The agent logs "applied" only after agent.json was written, so the
	// file is read once, after that signal, instead of being polled while
	// the agent replaces it.
	deadline := time.Now().Add(30 * time.Second)
	for !strings.Contains(agentLog.String(), "applied 2 detection targets") {
		if time.Now().After(deadline) {
			t.Fatalf("agent never applied the pushed targets\n%s", agentLog.String())
		}
		time.Sleep(25 * time.Millisecond)
	}
	if st, _, err := agent.LoadState(dataDir); err != nil || len(st.Targets) != 2 || st.MaxConcurrentNodes != 2 {
		t.Fatalf("agent.json after push = %+v err=%v\n%s", st, err, agentLog.String())
	}
	if v, _ := agentView(t, client, base, backendID); v.TargetsMissing || v.State != model.BackendOnline {
		t.Fatalf("agent view after targets = %+v", v)
	}

	// A test on the agent survives a cut tunnel: the attempt keeps running on
	// the agent and control reconciles it after the reconnect.
	input := control.InputRequest{Kind: model.InputNativeYAML, Value: workingOnlyYAML(proxy.Port())}
	params := control.Params{LatencySamples: 2, DownloadSeconds: 3, TimeoutSeconds: 30, SingleTimeoutSeconds: 5}
	var created model.TaskStatus
	if code := postJSON(t, client, base+"/v1/tasks", "alice-token", control.SubmitRequest{
		Input: input, Items: []string{engine.ItemTCPPing, engine.ItemDownload}, Backends: []string{backendID}, Params: &params,
	}, &created); code != http.StatusCreated {
		t.Fatalf("create agent task status = %d", code)
	}
	db := app.Controller().TelegramDB()
	waitFor(t, 60*time.Second, "agent attempt running", func() bool {
		var state string
		_ = db.QueryRow("SELECT state FROM task_backends WHERE task_id=? AND backend_id=?", created.TaskID, backendID).Scan(&state)
		return state == string(control.RunRunning)
	})
	time.Sleep(300 * time.Millisecond)
	app.Controller().DisconnectAgent(backendID)
	waitFor(t, 20*time.Second, "agent offline after cut", func() bool {
		v, _ := agentView(t, client, base, backendID)
		return v.State == model.BackendOffline
	})
	var midState string
	_ = db.QueryRow("SELECT state FROM tasks WHERE id=?", created.TaskID).Scan(&midState)
	if model.TaskState(midState).Terminal() {
		t.Fatalf("task finished before the tunnel was cut (%s); the test did not exercise reconciliation", midState)
	}
	select {
	case <-first.connected:
	case <-time.After(60 * time.Second):
		t.Fatalf("agent did not reconnect\n%s", agentLog.String())
	}
	var final model.TaskStatus
	waitFor(t, 120*time.Second, "agent task completion", func() bool {
		if getJSON(t, client, base+"/v1/tasks/"+created.TaskID, "alice-token", &final) != http.StatusOK {
			return false
		}
		return final.State.Terminal()
	})
	if final.State != model.TaskCompleted {
		t.Fatalf("agent task state = %s failure=%+v", final.State, final.Failure)
	}
	var result control.TaskResult
	if code := getJSON(t, client, base+"/v1/tasks/"+created.TaskID+"/result", "alice-token", &result); code != http.StatusOK {
		t.Fatalf("agent result status = %d", code)
	}
	if len(result.Measurements) != 2 {
		t.Fatalf("agent measurements = %+v", result.Measurements)
	}
	for _, m := range result.Measurements {
		if m.BackendID != backendID || m.Status != model.StatusSuccess {
			t.Fatalf("agent measurement = %+v", m)
		}
	}
	if code := getJSON(t, client, base+"/v1/tasks/"+created.TaskID+"/report.png", "alice-token", nil); code != http.StatusOK {
		t.Fatalf("agent report status = %d", code)
	}
	var attempts, maxAttempt int
	var down int64
	if err := db.QueryRow("SELECT count(*), max(attempt), sum(down) FROM attempt_usage WHERE task_id=?", created.TaskID).Scan(&attempts, &maxAttempt, &down); err != nil {
		t.Fatal(err)
	}
	if attempts != 1 || maxAttempt != 1 || down <= 0 {
		t.Fatalf("attempt_usage rows=%d max attempt=%d down=%d; usage counted more than once or not at all", attempts, maxAttempt, down)
	}
	var runAttempt int
	_ = db.QueryRow("SELECT attempt FROM task_backends WHERE task_id=?", created.TaskID).Scan(&runAttempt)
	if runAttempt != 1 {
		t.Fatalf("backend run attempt = %d, the cut tunnel caused a rerun", runAttempt)
	}

	// Stopping the agent turns the backend offline; restarting without a code
	// reuses agent.json and the same backend identity.
	first.cancel()
	if err := first.wait(t, 30*time.Second); err != nil {
		t.Fatalf("agent exit after cancel = %v", err)
	}
	waitFor(t, 20*time.Second, "agent offline after stop", func() bool {
		v, _ := agentView(t, client, base, backendID)
		return v.State == model.BackendOffline
	})
	second := startAgent(t, agent.Options{DataDir: dataDir, Log: &agentLog})
	waitFor(t, 60*time.Second, "agent online after restart", func() bool {
		v, _ := agentView(t, client, base, backendID)
		return v.State == model.BackendOnline
	})
	if st, _, _ := agent.LoadState(dataDir); st.BackendID != backendID || st.Credential != credential {
		t.Fatal("restart changed the agent identity")
	}

	// Deleting the backend closes the tunnel; the agent learns its credential
	// was revoked, clears it and stops with ErrRevoked (exit status 78).
	req, _ := http.NewRequest(http.MethodDelete, base+"/v1/admin/backends/"+backendID, nil)
	req.Header.Set("Authorization", "Bearer root-token")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("delete agent backend status = %d", resp.StatusCode)
	}
	if err := second.wait(t, 60*time.Second); !errors.Is(err, agent.ErrRevoked) {
		t.Fatalf("agent exit after delete = %v\n%s", err, agentLog.String())
	}
	st, _, _ = agent.LoadState(dataDir)
	if st.Credential != "" || st.Revoked == "" || st.BackendID != backendID {
		t.Fatalf("state after revocation = %+v", st)
	}

	// Started again with neither credential nor code it explains why and idles
	// instead of reconnecting or exiting.
	var idleLog syncBuffer
	idleCtx, cancelIdle := context.WithTimeout(ctx, 700*time.Millisecond)
	defer cancelIdle()
	connects := 0
	err = agent.Run(idleCtx, agent.Options{DataDir: dataDir, Log: &idleLog,
		WorkerHandler: func(exec worker.Executor) http.Handler { return NewWorkerServer(exec, "") },
		OnConnect:     func() { connects++ }})
	if err != nil || connects != 0 || idleCtx.Err() == nil || !strings.Contains(idleLog.String(), "revoked") {
		t.Fatalf("idle run err=%v connects=%d log=%q", err, connects, idleLog.String())
	}

	// Neither secret appears in any log or API response after issuance.
	everything := agentLog.String() + idleLog.String() + serverLog.String() + recorder.all()
	for name, secret := range map[string]string{"enrollment code": secretCode, "credential": credential} {
		if strings.Contains(everything, secret) {
			t.Fatalf("%s leaked into logs or responses", name)
		}
	}
	if !strings.Contains(agentLog.String(), "enrolled as backend "+backendID) {
		t.Fatalf("agent log lacks progress:\n%s", agentLog.String())
	}
}
