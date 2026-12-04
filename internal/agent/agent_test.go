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
