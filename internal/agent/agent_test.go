package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

func noHandler(worker.Executor) http.Handler { return http.NotFoundHandler() }

func TestDefaultsFollowBackoffPolicy(t *testing.T) {
	var o Options
	o.defaults()
	if o.MinBackoff != time.Second || o.MaxBackoff != time.Minute || o.StableAfter != time.Minute {
		t.Fatalf("defaults = %s %s %s, want 1s 60s 60s", o.MinBackoff, o.MaxBackoff, o.StableAfter)
	}
	for i := 0; i < 1000; i++ {
		if d := jitter(10 * time.Second); d < 8*time.Second || d > 12*time.Second {
			t.Fatalf("jitter(10s) = %s outside ±20%%", d)
		}
	}
}

func TestReconnectBacksOffExponentially(t *testing.T) {
	var mu sync.Mutex
	var attempts []time.Time
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/agent/connect" {
			mu.Lock()
			attempts = append(attempts, time.Now())
			mu.Unlock()
		}
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	dir := t.TempDir()
	if err := SaveState(dir, State{Server: server.URL, BackendID: "agent-00000001", Credential: "c"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	var log bytes.Buffer
	err := Run(ctx, Options{DataDir: dir, Log: &log, WorkerHandler: noHandler,
		MinBackoff: 50 * time.Millisecond, MaxBackoff: 200 * time.Millisecond, StableAfter: time.Hour})
	if err != nil {
		t.Fatalf("run = %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(attempts) < 6 {
		t.Fatalf("only %d connection attempts", len(attempts))
	}
	want := []time.Duration{50, 100, 200, 200, 200}
	for i, base := range want {
		gap := attempts[i+1].Sub(attempts[i])
		expected := base * time.Millisecond
		if gap < expected*8/10-10*time.Millisecond || gap > expected*12/10+150*time.Millisecond {
			t.Fatalf("gap %d = %s, want about %s (all: %v)", i, gap, expected, attempts)
		}
	}
	if !strings.Contains(log.String(), "reconnecting in") {
		t.Fatalf("log = %s", log.String())
	}
}

func TestEnrollStoresCredentialAndReportsRefusals(t *testing.T) {
	const code = "shn_secretsecretsecretsecretsecret0123456789"
	used := false
	hits := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.URL.Path != "/v1/agent/enroll" || r.Header.Get("Authorization") != "Enrollment "+code {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{"code": "enrollment_unknown", "error": "enrollment code is not recognized"})
			return
		}
		if used {
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]string{"code": "enrollment_used", "error": "enrollment code has already been used"})
			return
		}
		used = true
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["version"] == "" || body["platform"] == "" {
			t.Errorf("enroll body = %v", body)
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"backend_id": "agent-0000abcd", "credential": "cred-value-0123456789abcdef"})
	}))
	defer server.Close()
	var log bytes.Buffer

	_, err := Enroll(context.Background(), Options{DataDir: t.TempDir(), Server: server.URL, Code: "shn_wrongwrongwrongwrong", Log: &log})
	var rejected *RejectedError
	if !errors.As(err, &rejected) || rejected.Code != "enrollment_unknown" {
		t.Fatalf("unknown code err = %v", err)
	}

	dir := t.TempDir()
	st, err := Enroll(context.Background(), Options{DataDir: dir, Server: server.URL + "/", Code: code, Log: &log})
	if err != nil || st.BackendID != "agent-0000abcd" || st.Server != server.URL {
		t.Fatalf("enroll = %+v err=%v", st, err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, StateFile))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("agent.json mode = %v err=%v", info, err)
		}
	}
	before := hits
	if st, err := Enroll(context.Background(), Options{DataDir: dir, Server: server.URL, Code: code, Log: &log}); err != nil || st.Credential == "" || hits != before {
		t.Fatalf("re-enroll of an enrolled agent contacted the server or failed: %v", err)
	}
	_, err = Enroll(context.Background(), Options{DataDir: t.TempDir(), Server: server.URL, Code: code, Log: &log})
	if !errors.As(err, &rejected) || rejected.Code != "enrollment_used" || strings.Contains(err.Error(), code) {
		t.Fatalf("used code err = %v", err)
	}
	if strings.Contains(log.String(), code) || strings.Contains(log.String(), "cred-value") {
		t.Fatalf("log leaked a secret: %s", log.String())
	}
}

func TestRunClearsRevokedCredential(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]string{"code": "credential_revoked", "error": "agent credential is not valid"})
	}))
	defer server.Close()
	dir := t.TempDir()
	if err := SaveState(dir, State{Server: server.URL, BackendID: "agent-00000002", Credential: "old-credential-0123456789"}); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	err := Run(context.Background(), Options{DataDir: dir, Log: &log, WorkerHandler: noHandler, MinBackoff: 10 * time.Millisecond})
	if !errors.Is(err, ErrRevoked) {
		t.Fatalf("run = %v", err)
	}
	st, _, _ := LoadState(dir)
	if st.Credential != "" || st.Revoked == "" || st.BackendID != "agent-00000002" {
		t.Fatalf("state = %+v", st)
	}
	if strings.Contains(log.String(), "old-credential") {
		t.Fatal("log leaked the credential")
	}
}

func TestRunRejectsUnusableDataDir(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := Run(context.Background(), Options{DataDir: filepath.Join(file, "sub"), WorkerHandler: noHandler, Log: &bytes.Buffer{}})
	if err == nil || !strings.Contains(err.Error(), "data directory") {
		t.Fatalf("run = %v", err)
	}
}

func TestNormalizeServer(t *testing.T) {
	for _, bad := range []string{"", "ftp://x", "example.com", "http://", "https://u:p@x", "http://x/?a=1"} {
		if _, err := NormalizeServer(bad); err == nil {
			t.Fatalf("NormalizeServer(%q) accepted", bad)
		}
	}
	if got, err := NormalizeServer(" https://ctl.example/base/ "); err != nil || got != "https://ctl.example/base" {
		t.Fatalf("NormalizeServer = %q %v", got, err)
	}
}

// TestConcurrentConfigPushesKeepExecutorAndStateInStep: whichever push is
// applied last, the executor and agent.json hold the same targets.
func TestConcurrentConfigPushesKeepExecutorAndStateInStep(t *testing.T) {
	dir := t.TempDir()
	exec := worker.NewLocalExecutor(worker.LocalOptions{BackendID: "agent-00000003"})
	defer exec.Close()
	opts := &Options{DataDir: dir, Log: &bytes.Buffer{}}
	opts.defaults()
	r := &runner{opts: opts, exec: exec, state: State{Server: "http://control", BackendID: "agent-00000003", Credential: "c"}}
	for round := 0; round < 20; round++ {
		var wg sync.WaitGroup
		for i := 0; i < 4; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				body, _ := json.Marshal(worker.AgentConfig{Targets: []engine.Target{{Purpose: "latency", URL: "http://127.0.0.1:9/" + string(rune('a'+i))}}, MaxConcurrentNodes: i + 1})
				rec := httptest.NewRecorder()
				r.applyConfig(rec, httptest.NewRequest(http.MethodPut, "/agent/config", bytes.NewReader(body)))
				if rec.Code != http.StatusOK {
					t.Errorf("apply status = %d", rec.Code)
				}
			}(i)
		}
		wg.Wait()
		st, _, err := LoadState(dir)
		if err != nil {
			t.Fatal(err)
		}
		got := exec.Targets()
		if len(got) != 1 || len(st.Targets) != 1 || got[0].URL != st.Targets[0].URL {
			t.Fatalf("round %d: executor %+v, agent.json %+v", round, got, st.Targets)
		}
	}
}

func TestApplyConfigPersistsAndValidatesCustomProbes(t *testing.T) {
	dir := t.TempDir()
	exec := worker.NewLocalExecutor(worker.LocalOptions{BackendID: "agent-00000004"})
	defer exec.Close()
	opts := &Options{DataDir: dir, Log: &bytes.Buffer{}}
	opts.defaults()
	r := &runner{opts: opts, exec: exec, state: State{Server: "http://control", BackendID: "agent-00000004", Credential: "c"}}

	// Invalid custom probe is rejected with 400.
	badBody, _ := json.Marshal(worker.AgentConfig{
		CustomProbes: []model.CustomProbe{{ID: "BAD_ID", Name: "Bad", URL: "https://example.com"}},
	})
	rec := httptest.NewRecorder()
	r.applyConfig(rec, httptest.NewRequest(http.MethodPut, "/agent/config", bytes.NewReader(badBody)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid probe status = %d, want 400", rec.Code)
	}

	// Valid custom probes are persisted to agent.json and applied to executor.
	goodProbe := model.CustomProbe{
		ID:      "abema",
		Name:    "AbemaTV",
		Enabled: true,
		URL:     "https://api.abema.io/v1/ip/check",
		Full:    model.ProbeMatch{StatusCodes: []int{200}},
	}
	goodBody, _ := json.Marshal(worker.AgentConfig{
		Targets:            []engine.Target{{Purpose: "latency", URL: "http://127.0.0.1:9/"}},
		CustomProbes:       []model.CustomProbe{goodProbe},
		MaxConcurrentNodes: 4,
	})
	rec = httptest.NewRecorder()
	r.applyConfig(rec, httptest.NewRequest(http.MethodPut, "/agent/config", bytes.NewReader(goodBody)))
	if rec.Code != http.StatusOK {
		t.Fatalf("valid config status = %d, body = %s", rec.Code, rec.Body.String())
	}
	st, ok, err := LoadState(dir)
	if err != nil || !ok || len(st.CustomProbes) != 1 || st.CustomProbes[0].ID != "abema" {
		t.Fatalf("persisted state = %+v ok=%v err=%v", st, ok, err)
	}
	gotProbes := exec.CustomProbes()
	if len(gotProbes) != 1 || gotProbes[0].ID != "abema" {
		t.Fatalf("executor custom probes = %+v", gotProbes)
	}
}

func TestRunRejectedCodeAvoidsRestartStormAndAcceptsFreshCode(t *testing.T) {
	const (
		badCode   = "shn_usedcode0123456789abcdef0123456789"
		freshCode = "shn_freshcode9876543210fedcba987654321"
	)
	var mu sync.Mutex
	enrollHits := 0
	connectHits := 0
	connectedCh := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/agent/enroll":
			mu.Lock()
			enrollHits++
			mu.Unlock()
			if r.Header.Get("Authorization") != "Enrollment "+freshCode {
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(map[string]string{
					"code":  "enrollment_used",
					"error": "enrollment code has already been used",
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{
				"backend_id": "agent-0000beef",
				"credential": "fresh-cred-0123456789abcdef",
			})
		case "/v1/agent/connect":
			mu.Lock()
			connectHits++
			mu.Unlock()
			select {
			case connectedCh <- struct{}{}:
			default:
			}
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	dir := t.TempDir()
	var log bytes.Buffer

	// First attempt with a refused code hits control once, records only its hash, and returns RejectedError.
	err := Run(context.Background(), Options{
		DataDir: dir, Server: server.URL, Code: badCode, Log: &log, WorkerHandler: noHandler,
	})
	var rejected *RejectedError
	if !errors.As(err, &rejected) || rejected.Code != "enrollment_used" {
		t.Fatalf("first Run = %v, want enrollment_used RejectedError", err)
	}
	st, ok, err := LoadState(dir)
	if err != nil || !ok || st.Enrolled() || st.RejectedCodeHash != hashEnrollmentCode(badCode) || st.Revoked == "" {
		t.Fatalf("state after rejection = %+v ok=%v err=%v", st, ok, err)
	}
	rawState, _ := os.ReadFile(filepath.Join(dir, StateFile))
	if strings.Contains(string(rawState), badCode) || strings.Contains(log.String(), badCode) {
		t.Fatalf("plain enrollment code leaked into state or log")
	}

	// Simulated container restart with the same stale code idles cleanly with zero extra enrollment calls.
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()
	log.Reset()
	if err := Run(ctx, Options{
		DataDir: dir, Server: server.URL, Code: badCode, Log: &log, WorkerHandler: noHandler,
	}); err != nil {
		t.Fatalf("restart with rejected code = %v, want nil on ctx cancel", err)
	}
	mu.Lock()
	hitsAfterRestart := enrollHits
	mu.Unlock()
	if hitsAfterRestart != 1 {
		t.Fatalf("enrollHits after stale restart = %d, want 1", hitsAfterRestart)
	}
	if !strings.Contains(log.String(), "Idle until stopped") || strings.Contains(log.String(), badCode) {
		t.Fatalf("stale restart log = %q", log.String())
	}

	// Providing a fresh code immediately enrolls, clears RejectedCodeHash, and starts connecting.
	ctx2, cancel2 := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel2()
	go func() {
		select {
		case <-connectedCh:
			cancel2()
		case <-ctx2.Done():
		}
	}()
	if err := Run(ctx2, Options{
		DataDir: dir, Server: server.URL, Code: freshCode, Log: &log, WorkerHandler: noHandler,
		MinBackoff: 50 * time.Millisecond, MaxBackoff: 50 * time.Millisecond,
	}); err != nil {
		t.Fatalf("Run with fresh code = %v", err)
	}
	mu.Lock()
	gotEnroll, gotConnect := enrollHits, connectHits
	mu.Unlock()
	if gotEnroll != 2 || gotConnect < 1 {
		t.Fatalf("after fresh code: enrollHits=%d connectHits=%d", gotEnroll, gotConnect)
	}
	st, _, err = LoadState(dir)
	if err != nil || !st.Enrolled() || st.BackendID != "agent-0000beef" || st.RejectedCodeHash != "" || st.Revoked != "" {
		t.Fatalf("state after fresh enroll = %+v err=%v", st, err)
	}
}

func TestRunRevokedBackendRecordsStaleComposeCodeAndAvoidsStorm(t *testing.T) {
	const (
		staleCode = "shn_stalecode0123456789abcdef012345678"
		freshCode = "shn_newcode0123456789abcdef0123456789a"
	)
	var mu sync.Mutex
	enrollHits := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/agent/connect":
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{"code": "credential_revoked", "error": "agent credential is not valid"})
		case "/v1/agent/enroll":
			mu.Lock()
			enrollHits++
			mu.Unlock()
			if r.Header.Get("Authorization") != "Enrollment "+freshCode {
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(map[string]string{"code": "enrollment_used", "error": "already used"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"backend_id": "agent-00009999", "credential": "new-cred-0123456789"})
		}
	}))
	defer server.Close()

	dir := t.TempDir()
	if err := SaveState(dir, State{Server: server.URL, BackendID: "agent-00000009", Credential: "old-cred-0123456789"}); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	// Compose keeps SHIONE_AGENT_CODE in env after first enrollment; when revoked, its hash is recorded.
	err := Run(context.Background(), Options{
		DataDir: dir, Server: server.URL, Code: staleCode, Log: &log, WorkerHandler: noHandler, MinBackoff: 10 * time.Millisecond,
	})
	if !errors.Is(err, ErrRevoked) {
		t.Fatalf("revoked Run = %v, want ErrRevoked", err)
	}
	st, _, _ := LoadState(dir)
	if st.Credential != "" || st.RejectedCodeHash != hashEnrollmentCode(staleCode) {
		t.Fatalf("state after revocation = %+v", st)
	}

	// Container restart with the same stale SHIONE_AGENT_CODE makes zero calls to /v1/agent/enroll.
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()
	if err := Run(ctx, Options{
		DataDir: dir, Server: server.URL, Code: staleCode, Log: &log, WorkerHandler: noHandler,
	}); err != nil {
		t.Fatalf("restart after revocation = %v", err)
	}
	mu.Lock()
	gotHits := enrollHits
	mu.Unlock()
	if gotHits != 0 {
		t.Fatalf("enrollHits after revocation restart = %d, want 0", gotHits)
	}

	// Replacing SHIONE_AGENT_CODE with a fresh code immediately triggers enrollment.
	err = Run(context.Background(), Options{
		DataDir: dir, Server: server.URL, Code: freshCode, Log: &log, WorkerHandler: noHandler, MinBackoff: 10 * time.Millisecond,
	})
	if !errors.Is(err, ErrRevoked) {
		// Re-enrollment succeeded and then connect returned credential_revoked on this test server.
		t.Fatalf("Run with fresh code = %v, want ErrRevoked after enroll+connect", err)
	}
	mu.Lock()
	gotHits = enrollHits
	mu.Unlock()
	if gotHits != 1 {
		t.Fatalf("enrollHits after fresh code = %d, want 1", gotHits)
	}
	st, _, _ = LoadState(dir)
	if st.BackendID != "agent-00009999" {
		t.Fatalf("state after re-enroll = %+v", st)
	}
}

func TestEnrollTransientErrorDoesNotPoisonCode(t *testing.T) {
	const code = "shn_transient0123456789abcdef012345678"
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		if attempts == 1 {
			http.Error(w, "starting up", http.StatusServiceUnavailable)
			return
		}
		if attempts == 2 {
			w.WriteHeader(http.StatusTooManyRequests)
			_ = json.NewEncoder(w).Encode(map[string]string{"code": "rate_limited", "error": "try again later"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"backend_id": "agent-00001111", "credential": "cred-0123456789"})
	}))
	defer server.Close()

	dir := t.TempDir()
	for i := 0; i < 2; i++ {
		_, err := Enroll(context.Background(), Options{DataDir: dir, Server: server.URL, Code: code, Log: &bytes.Buffer{}})
		var rejected *RejectedError
		if err == nil || errors.As(err, &rejected) {
			t.Fatalf("attempt %d err = %v, want transient non-RejectedError", i+1, err)
		}
		if st, _, _ := LoadState(dir); st.RejectedCodeHash != "" {
			t.Fatalf("transient error poisoned RejectedCodeHash: %+v", st)
		}
	}
	st, err := Enroll(context.Background(), Options{DataDir: dir, Server: server.URL, Code: code, Log: &bytes.Buffer{}})
	if err != nil || !st.Enrolled() || st.BackendID != "agent-00001111" {
		t.Fatalf("enrollment after transient errors = %+v err=%v", st, err)
	}
}

func TestAgentExecutorAdvertisesMultiThreadSpeed(t *testing.T) {
	exec := worker.NewLocalExecutor(worker.LocalOptions{
		StateDir:  filepath.Join(t.TempDir(), "worker-state"),
		BackendID: "agent-caps",
	})
	defer exec.Close()
	caps, err := exec.Capabilities(context.Background())
	if err != nil {
		t.Fatalf("agent executor capabilities: %v", err)
	}
	if !caps.MultiThreadSpeed {
		t.Fatalf("agent executor must advertise multi_thread_speed=true, got %+v", caps)
	}
}
