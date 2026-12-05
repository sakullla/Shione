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
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/agent"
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
	banned := []string{"internal/control", "internal/web", "internal/report", "internal/telegram", "internal/compat", "internal/integration"}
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
	for _, want := range []string{"internal/agent", "internal/workerhttp", "internal/worker"} {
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
