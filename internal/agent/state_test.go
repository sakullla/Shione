package agent

import (
	"bytes"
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
	"github.com/tideecho/tideecho/internal/worker"
)

var errBusy = errors.New("destination busy")

// stubRename makes the first failures renames fail with errBusy (or fail
// forever when failures < 0) and treats errBusy as transient.
func stubRename(t *testing.T, failures int) *int {
	t.Helper()
	prevRename, prevRetryable, prevBackoff := renameFile, renameRetryable, renameBackoff
	t.Cleanup(func() { renameFile, renameRetryable, renameBackoff = prevRename, prevRetryable, prevBackoff })
	calls := 0
	renameFile = func(from, to string) error {
		calls++
		if failures < 0 || calls <= failures {
			return &os.LinkError{Op: "rename", Old: from, New: to, Err: errBusy}
		}
		return os.Rename(from, to)
	}
	renameRetryable = func(err error) bool { return errors.Is(err, errBusy) }
	renameBackoff = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
	return &calls
}

func TestSaveStateRetriesTransientRename(t *testing.T) {
	dir := t.TempDir()
	calls := stubRename(t, 2)
	want := State{Server: "http://control", BackendID: "agent-1", Credential: "c", MaxConcurrentNodes: 3}
	if err := SaveState(dir, want); err != nil {
		t.Fatalf("SaveState = %v", err)
	}
	if *calls != 3 {
		t.Fatalf("rename calls = %d, want 3", *calls)
	}
	got, ok, err := LoadState(dir)
	if err != nil || !ok || got.BackendID != want.BackendID || got.MaxConcurrentNodes != 3 {
		t.Fatalf("state = %+v ok=%v err=%v", got, ok, err)
	}
	if leftovers, _ := filepath.Glob(filepath.Join(dir, ".agent-*.json")); len(leftovers) != 0 {
		t.Fatalf("temporary files left: %v", leftovers)
	}
}

func TestSaveStateGivesUpAfterRetries(t *testing.T) {
	dir := t.TempDir()
	calls := stubRename(t, -1)
	if err := SaveState(dir, State{BackendID: "agent-1"}); !errors.Is(err, errBusy) {
		t.Fatalf("SaveState = %v, want the rename error", err)
	}
	if *calls != 1+len(renameBackoff) {
		t.Fatalf("rename calls = %d", *calls)
	}
	if _, ok, _ := LoadState(dir); ok {
		t.Fatal("agent.json written despite the failure")
	}
}

func TestSaveStateDoesNotRetryOtherErrors(t *testing.T) {
	calls := stubRename(t, 0)
	renameFile = func(string, string) error { *calls++; return errors.New("disk gone") }
	if err := SaveState(t.TempDir(), State{}); err == nil || *calls != 1 {
		t.Fatalf("SaveState = %v after %d calls", err, *calls)
	}
}

// TestSaveStateWhileReaderHoldsFile replaces agent.json while another handle
// keeps it open, as a concurrent LoadState does. On Windows the first rename
// attempts fail with a sharing/access-denied error and are retried.
func TestSaveStateWhileReaderHoldsFile(t *testing.T) {
	dir := t.TempDir()
	if err := SaveState(dir, State{BackendID: "old"}); err != nil {
		t.Fatal(err)
	}
	held, err := os.Open(filepath.Join(dir, StateFile))
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		time.Sleep(60 * time.Millisecond)
		_ = held.Close()
	}()
	err = SaveState(dir, State{BackendID: "new"})
	wg.Wait()
	if err != nil {
		t.Fatalf("SaveState with an open reader on %s = %v", runtime.GOOS, err)
	}
	if st, _, _ := LoadState(dir); st.BackendID != "new" {
		t.Fatalf("state = %+v", st)
	}
}

// TestApplyConfigReportsPersistFailure: a pushed configuration that cannot be
// written to agent.json is answered with 5xx (so control pushes again) and is
// not logged as applied.
func TestApplyConfigReportsPersistFailure(t *testing.T) {
	stubRename(t, -1)
	dir := t.TempDir()
	exec := worker.NewLocalExecutor(worker.LocalOptions{BackendID: "agent-1"})
	defer exec.Close()
	var log bytes.Buffer
	opts := &Options{DataDir: dir, Log: &log, WorkerHandler: noHandler}
	opts.defaults()
	r := &runner{opts: opts, exec: exec, state: State{Server: "http://control", BackendID: "agent-1", Credential: "c"}}
	body, _ := json.Marshal(worker.AgentConfig{Targets: []engine.Target{{Purpose: "latency", URL: "http://127.0.0.1:9/"}}})
	rec := httptest.NewRecorder()
	r.handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/agent/config", bytes.NewReader(body)))
	if rec.Code < 500 {
		t.Fatalf("status = %d, want 5xx", rec.Code)
	}
	if strings.Contains(log.String(), "applied") || !strings.Contains(log.String(), "cannot persist") {
		t.Fatalf("log = %q", log.String())
	}
	// Once the file can be written again the same push succeeds.
	renameFile = os.Rename
	rec = httptest.NewRecorder()
	r.handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/agent/config", bytes.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("status after recovery = %d", rec.Code)
	}
	if st, _, _ := LoadState(dir); len(st.Targets) != 1 {
		t.Fatalf("state after recovery = %+v", st)
	}
}
