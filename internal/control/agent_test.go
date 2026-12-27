package control

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
	"golang.org/x/net/http2"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/importer"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

func enrollOverHTTP(t *testing.T, base, code string) (int, map[string]string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, base+"/v1/agent/enroll", strings.NewReader(`{"hostname":"edge-1","version":"v9.9.9","platform":"linux/amd64"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if code != "" {
		req.Header.Set("Authorization", "Enrollment "+code)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out := map[string]string{}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestAgentEnrollmentAdminAPI(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	api := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer api.Close()

	if status, body := apiDo(t, api.URL, http.MethodPost, "/v1/admin/agent-enrollments", "", AgentEnrollmentInput{Name: "x"}); status != http.StatusUnauthorized {
		t.Fatalf("anonymous create status = %d body=%s", status, body)
	}
	if status, body := apiDo(t, api.URL, http.MethodPost, "/v1/admin/agent-enrollments", "alice", AgentEnrollmentInput{Name: "x"}); status != http.StatusForbidden {
		t.Fatalf("non-admin create status = %d body=%s", status, body)
	}
	if status, body := apiDo(t, api.URL, http.MethodGet, "/v1/admin/agent-enrollments", "alice", nil); status != http.StatusForbidden {
		t.Fatalf("non-admin list status = %d body=%s", status, body)
	}
	if status, body := apiDo(t, api.URL, http.MethodPost, "/v1/admin/agent-enrollments", "root", AgentEnrollmentInput{Name: "x", TTLHours: 5}); status != http.StatusBadRequest {
		t.Fatalf("invalid ttl status = %d body=%s", status, body)
	}

	before := time.Now()
	status, body := apiDo(t, api.URL, http.MethodPost, "/v1/admin/agent-enrollments", "root", AgentEnrollmentInput{Name: "edge"})
	if status != http.StatusCreated {
		t.Fatalf("create status = %d body=%s", status, body)
	}
	var issued AgentEnrollmentIssued
	if err := json.Unmarshal(body, &issued); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(issued.Code, agentCodePrefix) || len(issued.Code) < 40 || issued.Version == "" || issued.ID == "" {
		t.Fatalf("issued = %+v", issued)
	}
	if ttl := issued.ExpiresAt.Sub(before); ttl < 23*time.Hour || ttl > 25*time.Hour {
		t.Fatalf("default ttl = %s, want 24h", ttl)
	}
	for _, hours := range []int{1, 168} {
		status, body := apiDo(t, api.URL, http.MethodPost, "/v1/admin/agent-enrollments", "root", AgentEnrollmentInput{Name: "ttl", TTLHours: hours})
		if status != http.StatusCreated {
			t.Fatalf("ttl %d status = %d body=%s", hours, status, body)
		}
		var other AgentEnrollmentIssued
		_ = json.Unmarshal(body, &other)
		if ttl := other.ExpiresAt.Sub(other.CreatedAt); ttl != time.Duration(hours)*time.Hour {
			t.Fatalf("ttl %d issued %s", hours, ttl)
		}
	}

	status, body = apiDo(t, api.URL, http.MethodGet, "/v1/admin/agent-enrollments", "root", nil)
	if status != http.StatusOK || strings.Contains(string(body), issued.Code) || strings.Contains(string(body), `"code"`) {
		t.Fatalf("list status = %d leaked code or wrong body=%s", status, body)
	}
	var listed struct {
		Enrollments []AgentEnrollment `json:"enrollments"`
	}
	if err := json.Unmarshal(body, &listed); err != nil || len(listed.Enrollments) != 3 {
		t.Fatalf("listed = %+v err=%v", listed, err)
	}

	if status, body := apiDo(t, api.URL, http.MethodDelete, "/v1/admin/agent-enrollments/"+issued.ID, "alice", nil); status != http.StatusForbidden {
		t.Fatalf("non-admin revoke status = %d body=%s", status, body)
	}
	if status, body := apiDo(t, api.URL, http.MethodDelete, "/v1/admin/agent-enrollments/"+issued.ID, "root", nil); status != http.StatusOK {
		t.Fatalf("revoke status = %d body=%s", status, body)
	}
	_, body = apiDo(t, api.URL, http.MethodGet, "/v1/admin/agent-enrollments", "root", nil)
	if strings.Contains(string(body), issued.ID) {
		t.Fatalf("revoked enrollment still listed: %s", body)
	}
}

func TestAgentEnrollRedeemsOnceWithDistinctRefusals(t *testing.T) {
	env := newTestEnv(t, false)
	ctx := context.Background()
	api := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer api.Close()
	if _, err := env.ctrl.SaveTargets(ctx, "root", []TargetSpec{{Purpose: "latency", URL: "http://127.0.0.1:9"}}); err != nil {
		t.Fatal(err)
	}

	issue := func(name string) AgentEnrollmentIssued {
		t.Helper()
		issued, err := env.ctrl.CreateAgentEnrollment(ctx, "root", AgentEnrollmentInput{Name: name})
		if err != nil {
			t.Fatal(err)
		}
		return issued
	}
	good := issue("edge")
	status, out := enrollOverHTTP(t, api.URL, good.Code)
	if status != http.StatusOK || out["backend_id"] == "" || out["credential"] == "" {
		t.Fatalf("enroll status = %d out=%v", status, out)
	}
	backendID, credential := out["backend_id"], out["credential"]
	if !strings.HasPrefix(backendID, "agent-") || len(backendID) != len("agent-")+8 {
		t.Fatalf("backend id = %q", backendID)
	}
	backend, err := env.ctrl.store.loadBackend(backendID)
	if err != nil {
		t.Fatal(err)
	}
	if backend.Kind != model.BackendAgent || backend.State != model.BackendOffline || backend.Name != "edge" ||
		backend.Version != "v9.9.9" || backend.Hostname != "edge-1" || len(backend.Targets) != 1 {
		t.Fatalf("created backend = %+v", backend)
	}
	if _, err := env.ctrl.authenticateAgent(ctx, backendID, credential); err != nil {
		t.Fatalf("issued credential refused: %v", err)
	}
	if _, err := env.ctrl.authenticateAgent(ctx, backendID, credential+"x"); !IsCode(err, CodeCredentialRevoked) {
		t.Fatalf("wrong credential err = %v", err)
	}

	cases := []struct {
		name   string
		code   string
		status int
		want   string
	}{
		{"used", good.Code, http.StatusConflict, CodeEnrollmentUsed},
		{"unknown", agentCodePrefix + "doesnotexist0000000000", http.StatusUnauthorized, CodeEnrollmentUnknown},
		{"missing", "", http.StatusUnauthorized, CodeEnrollmentUnknown},
	}
	expired := issue("old")
	if _, err := env.ctrl.store.db.Exec("UPDATE agent_enrollments SET expires_at=? WHERE id=?", time.Now().Add(-time.Minute).UnixNano(), expired.ID); err != nil {
		t.Fatal(err)
	}
	cases = append(cases, struct {
		name   string
		code   string
		status int
		want   string
	}{"expired", expired.Code, http.StatusGone, CodeEnrollmentExpired})
	revoked := issue("withdrawn")
	if err := env.ctrl.RevokeAgentEnrollment(ctx, "root", revoked.ID); err != nil {
		t.Fatal(err)
	}
	cases = append(cases, struct {
		name   string
		code   string
		status int
		want   string
	}{"revoked", revoked.Code, http.StatusGone, CodeEnrollmentRevoked})
	for _, tc := range cases {
		status, out := enrollOverHTTP(t, api.URL, tc.code)
		if status != tc.status || out["code"] != tc.want {
			t.Fatalf("%s: status=%d out=%v, want %d %s", tc.name, status, out, tc.status, tc.want)
		}
		if tc.code != "" && strings.Contains(out["error"], tc.code) {
			t.Fatalf("%s: error echoes the code", tc.name)
		}
	}
	if err := env.ctrl.RevokeAgentEnrollment(ctx, "root", good.ID); !IsCode(err, CodeConflict) {
		t.Fatalf("revoking a used code err = %v", err)
	}

	// Only hashes are stored: no table holds the code or the credential.
	for _, query := range []string{
		"SELECT quote(code_hash)||name||created_by FROM agent_enrollments",
		"SELECT quote(secret_hash)||backend_id FROM agent_credentials",
		"SELECT data FROM backends",
		"SELECT actor||action||subject FROM identity_audit",
	} {
		rows, err := env.ctrl.store.db.Query(query)
		if err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		for rows.Next() {
			var text string
			if err := rows.Scan(&text); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(text, good.Code) || strings.Contains(text, strings.TrimPrefix(good.Code, agentCodePrefix)) || strings.Contains(text, credential) {
				t.Fatalf("%s stores a secret in plain text", query)
			}
		}
		rows.Close()
	}

	// The administrator can edit name, targets and concurrency but not the kind.
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{ID: backendID, Kind: model.BackendRemote, Address: "http://x"}); !IsCode(err, CodeInvalid) {
		t.Fatalf("changing agent kind err = %v", err)
	}
	updated, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{ID: backendID, Name: "renamed", MaxConcurrentNodes: 4})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Kind != model.BackendAgent || updated.State != model.BackendOffline || updated.Name != "renamed" || updated.MaxConcurrentNodes != 4 || updated.Version != "v9.9.9" {
		t.Fatalf("updated agent = %+v", updated)
	}
	targetURL := func(id string) string {
		t.Helper()
		b, err := env.ctrl.store.loadBackend(id)
		if err != nil {
			t.Fatal(err)
		}
		if len(b.Targets) != 1 {
			return ""
		}
		return b.Targets[0].URL
	}
	saveShared := func(url string) {
		t.Helper()
		if _, err := env.ctrl.SaveTargets(ctx, "root", []TargetSpec{{Purpose: "latency", URL: url}}); err != nil {
			t.Fatal(err)
		}
	}
	// Saving without own targets uses the shared ones and keeps following them.
	if got := targetURL(backendID); got != "http://127.0.0.1:9" {
		t.Fatalf("agent saved without targets uses %q, want the shared target", got)
	}
	saveShared("http://127.0.0.1:10")
	if got := targetURL(backendID); got != "http://127.0.0.1:10" {
		t.Fatalf("agent did not follow the shared targets: %q", got)
	}
	// Own targets survive a shared change until they are cleared again.
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{ID: backendID, Targets: []engine.Target{{Purpose: "latency", URL: "http://127.0.0.1:11"}}}); err != nil {
		t.Fatal(err)
	}
	saveShared("http://127.0.0.1:12")
	if got := targetURL(backendID); got != "http://127.0.0.1:11" {
		t.Fatalf("own agent targets were replaced: %q", got)
	}
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{ID: backendID}); err != nil {
		t.Fatal(err)
	}
	if got := targetURL(backendID); got != "http://127.0.0.1:12" {
		t.Fatalf("cleared agent targets = %q, want the shared target", got)
	}
	// Local backends inherit too; remote ones configure their own targets.
	for _, tc := range []struct {
		in   BackendInput
		want string
	}{
		{BackendInput{ID: "inherit-local", Kind: model.BackendLocal}, "http://127.0.0.1:12"},
		{BackendInput{ID: "inherit-remote", Kind: model.BackendRemote, Address: "http://127.0.0.1:1"}, ""},
	} {
		if _, err := env.ctrl.RegisterBackend(ctx, "root", tc.in); err != nil {
			t.Fatal(err)
		}
		if got := targetURL(tc.in.ID); got != tc.want {
			t.Fatalf("%s target = %q, want %q", tc.in.ID, got, tc.want)
		}
	}

	// Deleting the backend deletes its credential in the same change.
	if err := env.ctrl.DeleteBackend(ctx, "root", backendID); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.authenticateAgent(ctx, backendID, credential); !IsCode(err, CodeCredentialRevoked) {
		t.Fatalf("credential after delete err = %v", err)
	}
	var n int
	_ = env.ctrl.store.db.QueryRow("SELECT count(*) FROM agent_credentials").Scan(&n)
	if n != 0 {
		t.Fatalf("credentials left after delete: %d", n)
	}
}

func TestAgentConnectRefusesBadCredential(t *testing.T) {
	env := newTestEnv(t, false)
	api := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer api.Close()
	req, _ := http.NewRequest(http.MethodGet, api.URL+"/v1/agent/connect", nil)
	req.Header.Set("Authorization", "Bearer not-a-credential")
	req.Header.Set(AgentBackendHeader, "agent-00000000")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]string
	_ = json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode != http.StatusUnauthorized || out["code"] != CodeCredentialRevoked {
		t.Fatalf("connect status = %d body=%v", resp.StatusCode, out)
	}
}

func TestEnrollmentRateLimit(t *testing.T) {
	l := &rateLimiter{limit: 2, window: time.Minute}
	now := time.Now()
	if !l.allow("a", now) || !l.allow("a", now) || l.allow("a", now) {
		t.Fatal("limit not enforced")
	}
	if !l.allow("b", now) || !l.allow("a", now.Add(time.Minute)) {
		t.Fatal("limit not scoped per key or window")
	}
}

func TestRedactHidesAgentSecrets(t *testing.T) {
	code := agentCodePrefix + "AbCdEfGhIjKlMnOpQrStUvWxYz0123456789-_xyz"
	for _, text := range []string{
		"agent enroll --code " + code,
		`{"credential":"s3cr3t-credential-value"}`,
		"Authorization: Bearer s3cr3t-credential-value-0123",
		"GET /x?credential=s3cr3t-credential-value",
	} {
		out := importer.Redact(text)
		if strings.Contains(out, "s3cr3t") || strings.Contains(out, "AbCdEf") {
			t.Fatalf("Redact(%q) = %q", text, out)
		}
	}
}

// enrollTestAgent creates an agent backend through a real enrollment.
func enrollTestAgent(t *testing.T, c *Controller) string {
	id, _ := enrollTestAgentCredential(t, c)
	return id
}

func enrollTestAgentCredential(t *testing.T, c *Controller) (string, string) {
	t.Helper()
	ctx := context.Background()
	issued, err := c.CreateAgentEnrollment(ctx, "root", AgentEnrollmentInput{Name: "edge"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := c.EnrollAgent(ctx, issued.Code, AgentEnrollRequest{Hostname: "edge"})
	if err != nil {
		t.Fatal(err)
	}
	return res.BackendID, res.Credential
}

// attachTestSession attaches a session without a tunnel; it is enough for
// the hub and online-state bookkeeping.
func attachTestSession(t *testing.T, c *Controller, s *agentSession) {
	t.Helper()
	if s.done == nil {
		s.done = make(chan struct{})
	}
	if _, ok := c.agents.attach(s); !ok {
		t.Fatal("attach refused")
	}
	var once sync.Once
	t.Cleanup(func() {
		c.agents.detach(s)
		once.Do(c.agents.active.Done)
	})
}

// pipeAgentSession is a session whose HTTP/2 tunnel runs over an in-memory
// pipe to handler, standing in for the agent side.
func pipeAgentSession(t *testing.T, id string, handler http.Handler) *agentSession {
	t.Helper()
	client, server := net.Pipe()
	go (&http2.Server{}).ServeConn(server, &http2.ServeConnOpts{Handler: handler})
	cc, err := (&http2.Transport{}).NewClientConn(client)
	if err != nil {
		t.Fatal(err)
	}
	s := &agentSession{backendID: id, cc: cc, conn: client, done: make(chan struct{})}
	t.Cleanup(func() { s.close(); _ = server.Close() })
	return s
}

// lostAgentStub is a journal-backed agent worker. Start admits the attempt
// and reports one usage receipt; Status and Cancel fail while unreachable and
// otherwise report status.
type lostAgentStub struct {
	fakeExecutor
	mu        sync.Mutex
	starts    int
	req       worker.ExecRequest
	reachable bool
	status    worker.ExecStatus
}

func (s *lostAgentStub) Capabilities(context.Context) (worker.Capabilities, error) {
	return worker.Capabilities{Durable: true, Metered: true, Cancellation: true, JournalID: "agent-journal"}, nil
}
func (s *lostAgentStub) BindJournal(id string) (worker.ManagedExecutor, error) {
	if id != "agent-journal" {
		return nil, errors.New("changed journal")
	}
	return s, nil
}
func (s *lostAgentStub) usageReceipt(state worker.ExecState) worker.ExecStatus {
	return worker.ExecStatus{State: state, Result: &worker.ExecResult{Sequence: 1, Usage: model.PayloadBytes{DownloadBytes: 5}}}
}
func (s *lostAgentStub) Start(_ context.Context, req worker.ExecRequest) (worker.ExecStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.starts++
	s.req = req
	return s.usageReceipt(worker.ExecRunning), nil
}
func (s *lostAgentStub) Status(context.Context, string, string, int) (worker.ExecStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.reachable {
		return worker.ExecStatus{}, errAgentNotConnected
	}
	return s.status, nil
}
func (s *lostAgentStub) Cancel(ctx context.Context, task, backend string, attempt int) (worker.ExecStatus, error) {
	return s.Status(ctx, task, backend, attempt)
}
func (s *lostAgentStub) set(reachable bool, status worker.ExecStatus) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reachable, s.status = reachable, status
}
func (s *lostAgentStub) snapshot() (int, worker.ExecRequest) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.starts, s.req
}

type lostAttemptFacts struct {
	task      model.TaskState
	run       BackendRun
	closed    bool
	uncertain bool
	usageRows int
	seq       int64
	down      int64
}

func loadLostAttemptFacts(t *testing.T, c *Controller, id, bid string) lostAttemptFacts {
	t.Helper()
	var f lostAttemptFacts
	if err := c.store.db.QueryRow("SELECT state FROM tasks WHERE id=?", id).Scan(&f.task); err != nil {
		t.Fatal(err)
	}
	runs, err := c.store.loadBackendRuns(id)
	if err != nil {
		t.Fatal(err)
	}
	f.run = runs[bid]
	if err := c.store.db.QueryRow("SELECT closed,uncertain FROM task_budget WHERE task_id=?", id).Scan(&f.closed, &f.uncertain); err != nil {
		t.Fatal(err)
	}
	if err := c.store.db.QueryRow("SELECT count(*),coalesce(max(seq),0),coalesce(sum(down),0) FROM attempt_usage WHERE task_id=?", id).Scan(&f.usageRows, &f.seq, &f.down); err != nil {
		t.Fatal(err)
	}
	return f
}

// expireStoredDeadline rewrites the durable request deadline of every
// attempt of a backend run, standing in for the wall clock passing it.
func expireStoredDeadline(t *testing.T, c *Controller, id, bid string, at time.Time) {
	t.Helper()
	rows, err := c.store.db.Query("SELECT attempt,request FROM attempt_dispatch WHERE task_id=? AND backend=?", id, bid)
	if err != nil {
		t.Fatal(err)
	}
	type stored struct {
		attempt int
		request []byte
	}
	var all []stored
	for rows.Next() {
		var s stored
		if err = rows.Scan(&s.attempt, &s.request); err != nil {
			t.Fatal(err)
		}
		all = append(all, s)
	}
	rows.Close()
	if len(all) == 0 {
		t.Fatal("no stored dispatch request to expire")
	}
	for _, s := range all {
		var fields map[string]json.RawMessage
		if err = json.Unmarshal(s.request, &fields); err != nil {
			t.Fatal(err)
		}
		if fields["deadline"], err = json.Marshal(at); err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = c.store.db.Exec("UPDATE attempt_dispatch SET request=? WHERE task_id=? AND backend=? AND attempt=?", raw, id, bid, s.attempt); err != nil {
			t.Fatal(err)
		}
	}
}

// TestLostAgentAttemptEndsWithExplicitFailure covers attempts whose agent
// can no longer report: the tunnel never returns, the agent crashed and
// reports the attempt interrupted, or the backend was deleted. Existing
// backends stay reconciling until their deadline plus grace, then end with an
// explicit failure; a deleted backend can never report again and settles
// immediately. In every case the budget is closed, usage is counted once and
// nothing reruns. An existing offline remote backend keeps reconciling.
func TestLostAgentAttemptEndsWithExplicitFailure(t *testing.T) {
	cases := []struct {
		name      string
		remote    bool
		cancel    bool
		immediate bool
		lose      func(t *testing.T, c *Controller, stub *lostAgentStub, s *agentSession, bid string)
		code      string
		final     model.TaskState
	}{
		{
			name: "tunnel never returns",
			lose: func(t *testing.T, c *Controller, _ *lostAgentStub, s *agentSession, bid string) {
				s.close()
				c.agents.detach(s)
				c.setAgentConnected(bid, s, false, "")
			},
			code: "backend_disconnected", final: model.TaskFailed,
		},
		{
			name: "agent crashed and reports interrupted",
			lose: func(t *testing.T, c *Controller, stub *lostAgentStub, _ *agentSession, _ string) {
				stub.set(true, stub.usageReceipt(worker.ExecInterrupted))
			},
			cancel: true,
			code:   "execution_interrupted", final: model.TaskCanceled,
		},
		{
			name:      "backend deleted mid task",
			immediate: true,
			lose: func(t *testing.T, c *Controller, _ *lostAgentStub, s *agentSession, bid string) {
				if err := c.DeleteBackend(context.Background(), "root", bid); err != nil {
					t.Fatal(err)
				}
				c.agents.detach(s)
			},
			code: "backend_deleted", final: model.TaskFailed,
		},
		{
			name:   "remote backend keeps reconciling",
			remote: true,
			lose: func(t *testing.T, c *Controller, _ *lostAgentStub, _ *agentSession, bid string) {
				if err := c.updateBackend(context.Background(), bid, func(b *Backend) { b.State = model.BackendOffline }); err != nil {
					t.Fatal(err)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newTestEnv(t, false)
			env.setupUsers("alice")
			c := env.ctrl
			ctx := context.Background()
			// A long deadline keeps the "before the deadline" checks independent
			// of machine load; the test then moves the stored deadline into the
			// past instead of sleeping through it.
			c.cfg.TaskTimeout = time.Minute
			c.cfg.AgentAttemptGrace = 300 * time.Millisecond
			targets := []engine.Target{{Purpose: "latency", URL: "http://127.0.0.1:9"}, {Purpose: "download", URL: "http://127.0.0.1:9/f", SizeBytes: 1024}}
			var bid string
			var session *agentSession
			if tc.remote {
				bid = "r1"
				if _, err := c.RegisterBackend(ctx, "root", BackendInput{ID: bid, Kind: model.BackendRemote, Address: "http://127.0.0.1:19", State: model.BackendOnline, Targets: targets}); err != nil {
					t.Fatal(err)
				}
			} else {
				bid = enrollTestAgent(t, c)
				if _, err := c.RegisterBackend(ctx, "root", BackendInput{ID: bid, Name: "edge", Targets: targets}); err != nil {
					t.Fatal(err)
				}
				session = &agentSession{backendID: bid}
				attachTestSession(t, c, session)
				if !c.setAgentConnected(bid, session, true, "v1") {
					t.Fatal("agent not marked online")
				}
			}
			stub := &lostAgentStub{}
			env.executors[bid] = stub
			limit := model.PayloadBytes{DownloadBytes: 64}
			st, err := c.Submit(ctx, "alice", SubmitRequest{Input: yamlInput(), Items: []string{engine.ItemDownload}, Backends: []string{bid}, PerNodeLimit: &limit})
			if err != nil {
				t.Fatal(err)
			}
			// The attempt is admitted and reports usage, then the tunnel drops.
			if err = c.DispatchTask(ctx, st.TaskID); err != nil {
				t.Fatal(err)
			}
			tc.lose(t, c, stub, session, bid)
			if tc.immediate {
				// Deleting the backend settles the task right away without waiting
				// for the attempt deadline or a later Recover tick.
				f := loadLostAttemptFacts(t, c, st.TaskID, bid)
				if f.task != tc.final || f.run.State != RunFailed || f.run.Failure == nil || f.run.Failure.Code != tc.code {
					t.Fatalf("immediately after delete: task=%s run=%+v failure=%+v", f.task, f.run, f.run.Failure)
				}
				if !f.closed || f.uncertain {
					t.Fatalf("budget not closed after delete: %+v", f)
				}
				// Recover remains idempotent and the settled task can be deleted.
				if err = c.Recover(ctx); err != nil {
					t.Fatal(err)
				}
				if err = c.DeleteTask(ctx, "alice", st.TaskID); err != nil {
					t.Fatalf("DeleteTask after deleted backend: %v", err)
				}
				usage, err := c.Usage(ctx, "alice", "")
				if err != nil {
					t.Fatal(err)
				}
				if usage.PendingReconciliation != 0 || usage.Reserved.DownloadBytes != 0 || usage.Used.DownloadBytes != 5 {
					t.Fatalf("usage after delete+cleanup: %+v", usage)
				}
				return
			}
			if err = c.Recover(ctx); err != nil {
				t.Fatal(err)
			}
			f := loadLostAttemptFacts(t, c, st.TaskID, bid)
			if f.task.Terminal() || f.run.State != RunReconciling || f.closed || !f.uncertain {
				t.Fatalf("before the deadline: %+v", f)
			}
			if tc.cancel {
				if _, err = c.Cancel(ctx, "alice", st.TaskID); err != nil {
					t.Fatal(err)
				}
				if f = loadLostAttemptFacts(t, c, st.TaskID, bid); f.task != model.TaskCanceling {
					t.Fatalf("after cancel: %+v", f)
				}
			}
			expireStoredDeadline(t, c, st.TaskID, bid, time.Now().Add(-c.cfg.AgentAttemptGrace-time.Second))
			for i := 0; i < 2; i++ {
				if err = c.Recover(ctx); err != nil {
					t.Fatal(err)
				}
			}
			f = loadLostAttemptFacts(t, c, st.TaskID, bid)
			starts, _ := stub.snapshot()
			if starts != 1 || f.usageRows != 1 || f.seq != 1 || f.down != 5 || f.run.Attempt != 1 {
				t.Fatalf("rerun or usage counted again: starts=%d %+v", starts, f)
			}
			usage, err := c.Usage(ctx, "alice", "")
			if err != nil {
				t.Fatal(err)
			}
			if tc.remote {
				if f.task.Terminal() || f.run.State != RunReconciling || !f.uncertain || usage.PendingReconciliation != 1 {
					t.Fatalf("remote backend behaviour changed: %+v usage=%+v", f, usage)
				}
				return
			}
			if f.task != tc.final || f.run.State != RunFailed || f.run.Failure == nil || f.run.Failure.Code != tc.code {
				t.Fatalf("final: task=%s run=%+v failure=%+v", f.task, f.run, f.run.Failure)
			}
			if !f.closed || f.uncertain || usage.PendingReconciliation != 0 || usage.Reserved.DownloadBytes != 0 || usage.Used.DownloadBytes != 5 {
				t.Fatalf("budget not settled: %+v usage=%+v", f, usage)
			}
		})
	}
}

// TestDeletedBackendStuckCancelingSettlesAndDeletes covers three regression
// paths for tasks whose backend was deleted:
//  1. A task already stuck in TaskCanceling + RunReconciling (e.g. from an
//     earlier version or race) settles immediately on Recover before deadline.
//  2. Calling Cancel on a task whose reconciling backend was already removed
//     transitions straight to TaskCanceled instead of sticking in TaskCanceling.
//  3. Deleting a remote backend mid-task (not in agent_enrollments) or a
//     pending task's backend also settles immediately and allows DeleteTask.
func TestDeletedBackendStuckCancelingSettlesAndDeletes(t *testing.T) {
	t.Run("recover settles stuck canceling task immediately", func(t *testing.T) {
		env := newTestEnv(t, false)
		env.setupUsers("alice")
		c := env.ctrl
		ctx := context.Background()
		c.cfg.TaskTimeout = 30 * time.Minute
		c.cfg.AgentAttemptGrace = 2 * time.Minute
		targets := []engine.Target{{Purpose: "latency", URL: "http://127.0.0.1:9"}, {Purpose: "download", URL: "http://127.0.0.1:9/f", SizeBytes: 1024}}

		bid := enrollTestAgent(t, c)
		if _, err := c.RegisterBackend(ctx, "root", BackendInput{ID: bid, Name: "edge", Targets: targets}); err != nil {
			t.Fatal(err)
		}
		session := &agentSession{backendID: bid}
		attachTestSession(t, c, session)
		if !c.setAgentConnected(bid, session, true, "v1") {
			t.Fatal("agent not marked online")
		}
		env.executors[bid] = &lostAgentStub{}
		limit := model.PayloadBytes{DownloadBytes: 64}
		st, err := c.Submit(ctx, "alice", SubmitRequest{Input: yamlInput(), Items: []string{engine.ItemDownload}, Backends: []string{bid}, PerNodeLimit: &limit})
		if err != nil {
			t.Fatal(err)
		}
		if err = c.DispatchTask(ctx, st.TaskID); err != nil {
			t.Fatal(err)
		}
		// Simulate the pre-fix stuck DB state: backend deleted while the task
		// was already left in TaskCanceling + RunReconciling well before deadline.
		if err = c.deleteBackendRecord(ctx, "root", bid); err != nil {
			t.Fatal(err)
		}
		c.agents.detach(session)
		if _, err = c.store.db.ExecContext(ctx, "UPDATE tasks SET state=? WHERE id=?", model.TaskCanceling, st.TaskID); err != nil {
			t.Fatal(err)
		}

		if err = c.Recover(ctx); err != nil {
			t.Fatal(err)
		}
		f := loadLostAttemptFacts(t, c, st.TaskID, bid)
		if f.task != model.TaskCanceled || f.run.State != RunFailed || f.run.Failure == nil || f.run.Failure.Code != "backend_deleted" || !f.closed || f.uncertain {
			t.Fatalf("after Recover: %+v failure=%+v", f, f.run.Failure)
		}
		if err = c.DeleteTask(ctx, "alice", st.TaskID); err != nil {
			t.Fatalf("DeleteTask after Recover: %v", err)
		}
	})

	t.Run("cancel settles already-deleted backend immediately", func(t *testing.T) {
		env := newTestEnv(t, false)
		env.setupUsers("alice")
		c := env.ctrl
		ctx := context.Background()
		c.cfg.TaskTimeout = 30 * time.Minute
		targets := []engine.Target{{Purpose: "latency", URL: "http://127.0.0.1:9"}, {Purpose: "download", URL: "http://127.0.0.1:9/f", SizeBytes: 1024}}

		bid := enrollTestAgent(t, c)
		if _, err := c.RegisterBackend(ctx, "root", BackendInput{ID: bid, Name: "edge", Targets: targets}); err != nil {
			t.Fatal(err)
		}
		session := &agentSession{backendID: bid}
		attachTestSession(t, c, session)
		if !c.setAgentConnected(bid, session, true, "v1") {
			t.Fatal("agent not marked online")
		}
		env.executors[bid] = &lostAgentStub{}
		limit := model.PayloadBytes{DownloadBytes: 64}
		st, err := c.Submit(ctx, "alice", SubmitRequest{Input: yamlInput(), Items: []string{engine.ItemDownload}, Backends: []string{bid}, PerNodeLimit: &limit})
		if err != nil {
			t.Fatal(err)
		}
		if err = c.DispatchTask(ctx, st.TaskID); err != nil {
			t.Fatal(err)
		}
		// Remove backend row without running settleDeletedBackendTasks to test Cancel directly.
		if err = c.deleteBackendRecord(ctx, "root", bid); err != nil {
			t.Fatal(err)
		}
		c.agents.detach(session)

		canceled, err := c.Cancel(ctx, "alice", st.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		if canceled.State != model.TaskCanceled {
			t.Fatalf("Cancel state = %s, want canceled", canceled.State)
		}
		if err = c.DeleteTask(ctx, "alice", st.TaskID); err != nil {
			t.Fatalf("DeleteTask after Cancel: %v", err)
		}
	})

	t.Run("deleted remote backend and pending task settle immediately", func(t *testing.T) {
		env := newTestEnv(t, false)
		env.setupUsers("alice")
		c := env.ctrl
		ctx := context.Background()
		c.cfg.TaskTimeout = 30 * time.Minute
		targets := []engine.Target{{Purpose: "latency", URL: "http://127.0.0.1:9"}, {Purpose: "download", URL: "http://127.0.0.1:9/f", SizeBytes: 1024}}

		bid := "remote-del"
		if _, err := c.RegisterBackend(ctx, "root", BackendInput{ID: bid, Kind: model.BackendRemote, Address: "http://127.0.0.1:19", State: model.BackendOnline, Targets: targets}); err != nil {
			t.Fatal(err)
		}
		env.executors[bid] = &lostAgentStub{}
		limit := model.PayloadBytes{DownloadBytes: 64}
		running, err := c.Submit(ctx, "alice", SubmitRequest{Input: yamlInput(), Items: []string{engine.ItemDownload}, Backends: []string{bid}, PerNodeLimit: &limit})
		if err != nil {
			t.Fatal(err)
		}
		if err = c.DispatchTask(ctx, running.TaskID); err != nil {
			t.Fatal(err)
		}
		pending, err := c.Submit(ctx, "alice", SubmitRequest{Input: yamlInput(), Items: []string{engine.ItemTCPPing}, Backends: []string{bid}})
		if err != nil {
			t.Fatal(err)
		}

		if err = c.DeleteBackend(ctx, "root", bid); err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{running.TaskID, pending.TaskID} {
			f := loadLostAttemptFacts(t, c, id, bid)
			if f.task != model.TaskFailed || f.run.State != RunFailed || f.run.Failure == nil || f.run.Failure.Code != "backend_deleted" || !f.closed || f.uncertain {
				t.Fatalf("task %s after remote DeleteBackend: %+v failure=%+v", id, f, f.run.Failure)
			}
			if err = c.DeleteTask(ctx, "alice", id); err != nil {
				t.Fatalf("DeleteTask(%s) after remote DeleteBackend: %v", id, err)
			}
		}
	})
}

// TestAgentConfigPushesFollowLatestSave proves that activation delivers the
// configuration stored at that moment (not the authentication snapshot), that
// pushes on one session never overlap, and that the last push delivered
// carries the latest save even when an earlier push stalls on the agent.
func TestAgentConfigPushesFollowLatestSave(t *testing.T) {
	env := newTestEnv(t, false)
	c := env.ctrl
	ctx := context.Background()
	bid := enrollTestAgent(t, c)
	var mu sync.Mutex
	var received []string
	inFlight, overlapped := 0, false
	holding := false
	held := make(chan struct{})
	release := make(chan struct{})
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var cfg worker.AgentConfig
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &cfg)
		url := ""
		if len(cfg.Targets) > 0 {
			url = cfg.Targets[0].URL
		}
		mu.Lock()
		received = append(received, url)
		inFlight++
		overlapped = overlapped || inFlight > 1
		hold := holding
		holding = false
		mu.Unlock()
		if hold {
			close(held)
			<-release
		}
		mu.Lock()
		inFlight--
		mu.Unlock()
		_, _ = w.Write([]byte(`{"applied":true}`))
	})
	s := pipeAgentSession(t, bid, handler)
	target := func(name string) []engine.Target {
		return []engine.Target{{Purpose: "latency", URL: "http://127.0.0.1:9/" + name}}
	}
	// Saved after authentication but before the session was attached.
	if err := c.updateBackend(ctx, bid, func(b *Backend) { b.Targets = target("v1") }); err != nil {
		t.Fatal(err)
	}
	attachTestSession(t, c, s)
	if !c.activateAgentSession(ctx, s, "v1") {
		t.Fatal("activation failed")
	}
	mu.Lock()
	if len(received) != 1 || received[0] != "http://127.0.0.1:9/v1" {
		t.Fatalf("activation push = %v", received)
	}
	holding = true
	mu.Unlock()
	if b, _ := c.store.loadBackend(bid); b.State != model.BackendOnline {
		t.Fatalf("state after activation = %s", b.State)
	}
	// Two quick saves: the first push stalls on the agent. The second waits
	// for it instead of racing it, and is delivered last.
	if _, err := c.RegisterBackend(ctx, "root", BackendInput{ID: bid, Name: "edge", Targets: target("v2")}); err != nil {
		t.Fatal(err)
	}
	<-held
	if _, err := c.RegisterBackend(ctx, "root", BackendInput{ID: bid, Name: "edge", Targets: target("v3")}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	mu.Lock()
	during := len(received)
	mu.Unlock()
	close(release)
	if during != 2 {
		t.Fatalf("a push was sent while another was in flight: %d received", during)
	}
	waitUntil(t, 5*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(received) == 3 && received[2] == "http://127.0.0.1:9/v3"
	})
	mu.Lock()
	defer mu.Unlock()
	if overlapped {
		t.Fatal("pushes overlapped")
	}
}

// TestAgentSessionRacingDeleteIsClosed covers a connect that authenticated
// just before the backend was deleted: DeleteBackend found no session to
// close, so activation must refuse and close it.
func TestAgentSessionRacingDeleteIsClosed(t *testing.T) {
	env := newTestEnv(t, false)
	c := env.ctrl
	ctx := context.Background()
	bid, credential := enrollTestAgentCredential(t, c)
	// Authentication succeeds, then the backend is deleted before attach.
	if _, err := c.authenticateAgent(ctx, bid, credential); err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteBackend(ctx, "root", bid); err != nil {
		t.Fatal(err)
	}
	s := &agentSession{backendID: bid}
	attachTestSession(t, c, s)
	if c.setAgentConnected(bid, s, true, "v1") {
		t.Fatal("deleted backend was marked online")
	}
	select {
	case <-s.done:
	default:
		t.Fatal("session for a deleted backend left open")
	}
	if _, err := c.store.loadBackend(bid); !IsCode(err, CodeNotFound) {
		t.Fatalf("deleted backend recreated: %v", err)
	}
}

// TestLateOfflineDoesNotHideReconnect: an old session's close that lands
// after a new session went online must not mark the backend offline.
func TestLateOfflineDoesNotHideReconnect(t *testing.T) {
	env := newTestEnv(t, false)
	c := env.ctrl
	bid := enrollTestAgent(t, c)
	old := &agentSession{backendID: bid}
	attachTestSession(t, c, old)
	if !c.setAgentConnected(bid, old, true, "v1") {
		t.Fatal("old session not online")
	}
	old.close()
	c.agents.detach(old)
	fresh := &agentSession{backendID: bid}
	attachTestSession(t, c, fresh)
	if !c.setAgentConnected(bid, fresh, true, "v2") {
		t.Fatal("new session not online")
	}
	// The old handler's offline write arrives late.
	c.setAgentConnected(bid, old, false, "")
	// A replaced session cannot report itself online either.
	if c.setAgentConnected(bid, old, true, "v1") {
		t.Fatal("replaced session marked online")
	}
	b, err := c.store.loadBackend(bid)
	if err != nil || b.State != model.BackendOnline || b.Version != "v2" {
		t.Fatalf("backend after late offline = %+v err=%v", b, err)
	}
	fresh.close()
	c.agents.detach(fresh)
	c.setAgentConnected(bid, fresh, false, "")
	if b, _ = c.store.loadBackend(bid); b.State != model.BackendOffline {
		t.Fatalf("backend after last close = %s", b.State)
	}
}

func waitUntil(t *testing.T, timeout time.Duration, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("condition not reached")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// probeFailExecutor answers every status probe with an error, like a busy
// agent whose probe times out.
type probeFailExecutor struct{ *fakeExecutor }

func (probeFailExecutor) Status(context.Context, string, string, int) (worker.ExecStatus, error) {
	return worker.ExecStatus{}, errors.New("probe timed out")
}

// TestFailedProbeKeepsConnectedAgentOnline: an agent's state follows its
// tunnel. A failed probe or an offline heartbeat while the session is live
// leaves it online and selectable; without a session neither can mark it
// online.
func TestFailedProbeKeepsConnectedAgentOnline(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	c := env.ctrl
	ctx := context.Background()
	bid := enrollTestAgent(t, c)
	if _, err := c.RegisterBackend(ctx, "root", BackendInput{
		ID: bid, Name: "edge", Targets: []engine.Target{{Purpose: engine.PurposeLatency, URL: "http://127.0.0.1:9"}},
	}); err != nil {
		t.Fatal(err)
	}
	env.executors[bid] = probeFailExecutor{&fakeExecutor{}}
	s := &agentSession{backendID: bid}
	attachTestSession(t, c, s)
	if !c.setAgentConnected(bid, s, true, "v1") {
		t.Fatal("session not online")
	}
	res, err := c.ProbeBackend(ctx, "root", bid)
	if err != nil || res.Error == "" {
		t.Fatalf("probe = %+v err=%v; want a reported probe error", res, err)
	}
	if res.State != model.BackendOnline {
		t.Fatalf("probe view state = %s", res.State)
	}
	if b, _ := c.store.loadBackend(bid); b.State != model.BackendOnline || b.Failure != nil {
		t.Fatalf("stored backend after failed probe = %s failure=%+v", b.State, b.Failure)
	}
	if view, err := c.Heartbeat(ctx, "root", bid, model.BackendOffline, &model.Failure{Code: CodeBackendOffline, Message: "manual"}); err != nil || view.State != model.BackendOnline {
		t.Fatalf("offline heartbeat on a live agent = %+v err=%v", view, err)
	}
	preview, err := c.Preview(ctx, "alice", PreviewRequest{Input: yamlInput(), Items: []string{engine.ItemTCPPing}, Backends: []string{bid}})
	if err != nil {
		t.Fatal(err)
	}
	if got := preview.BackendItems[bid][engine.ItemTCPPing]; got != "available" {
		t.Fatalf("agent item status after failed probe = %q; want available", got)
	}

	// Without a session the agent is offline and a probe or heartbeat
	// cannot bring it back.
	s.close()
	c.agents.detach(s)
	c.setAgentConnected(bid, s, false, "")
	if view, err := c.Heartbeat(ctx, "root", bid, model.BackendOnline, nil); err != nil || view.State != model.BackendOffline {
		t.Fatalf("online heartbeat without a tunnel = %+v err=%v", view, err)
	}
	if res, _ := c.ProbeBackend(ctx, "root", bid); res.State != model.BackendOffline || res.Error == "" {
		t.Fatalf("probe without a tunnel = %+v", res)
	}
}

// TestAgentConfigPushRetriesServerErrors: an agent that could not persist a
// pushed configuration answers 5xx; control pushes again until it is stored.
// A 4xx rejection of the targets is final and does not end the session.
func TestAgentConfigPushRetriesServerErrors(t *testing.T) {
	previous := agentPushRetryDelays
	agentPushRetryDelays = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
	t.Cleanup(func() { agentPushRetryDelays = previous })
	env := newTestEnv(t, false)
	c := env.ctrl
	ctx := context.Background()

	pushes := func(statuses ...int) (*agentSession, func() int) {
		bid := enrollTestAgent(t, c)
		var mu sync.Mutex
		count := 0
		s := pipeAgentSession(t, bid, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			mu.Lock()
			status := http.StatusOK
			if count < len(statuses) {
				status = statuses[count]
			}
			count++
			mu.Unlock()
			w.WriteHeader(status)
		}))
		attachTestSession(t, c, s)
		return s, func() int { mu.Lock(); defer mu.Unlock(); return count }
	}

	// Two persistence failures, then success: three pushes, online.
	s, count := pushes(http.StatusInternalServerError, http.StatusServiceUnavailable)
	if !c.activateAgentSession(ctx, s, "v1") {
		t.Fatal("activation failed")
	}
	if got := count(); got != 3 {
		t.Fatalf("pushes after two 5xx = %d, want 3", got)
	}
	if err := c.pushAgentConfig(ctx, s.backendID); err != nil {
		t.Fatalf("later push = %v", err)
	}

	// A persistent 5xx is retried len(agentPushRetryDelays) times and then
	// reported; activation still succeeds since the agent applied it.
	s, count = pushes(500, 500, 500, 500)
	if !c.activateAgentSession(ctx, s, "v1") {
		t.Fatal("activation failed after persistent 5xx")
	}
	if got := count(); got != 1+len(agentPushRetryDelays) {
		t.Fatalf("pushes after persistent 5xx = %d", got)
	}
	if err := c.pushAgentConfig(ctx, s.backendID); err != nil {
		t.Fatalf("push after the agent recovered = %v", err)
	}

	// A 4xx rejection is not retried.
	s, count = pushes(http.StatusBadRequest)
	if !c.activateAgentSession(ctx, s, "v1") {
		t.Fatal("activation failed after 4xx")
	}
	if got := count(); got != 1 {
		t.Fatalf("pushes after 4xx = %d, want 1", got)
	}
	s, _ = pushes(http.StatusBadRequest)
	var rejected *agentConfigRejected
	if err := c.pushLatestConfig(ctx, s); !errors.As(err, &rejected) || rejected.temporary() {
		t.Fatalf("4xx push error = %v", err)
	}
}

type composeSpec struct {
	Services map[string]struct {
		Image       string            `yaml:"image"`
		Init        bool              `yaml:"init"`
		Restart     string            `yaml:"restart"`
		Environment map[string]string `yaml:"environment"`
		Volumes     []string          `yaml:"volumes"`
	} `yaml:"services"`
	Volumes map[string]struct {
		External bool `yaml:"external"`
	} `yaml:"volumes"`
}

func parseComposeSpec(t *testing.T, raw string) composeSpec {
	t.Helper()
	var spec composeSpec
	if err := yaml.Unmarshal([]byte(raw), &spec); err != nil {
		t.Fatalf("invalid compose YAML: %v\n%s", err, raw)
	}
	return spec
}

func TestAgentCommandsComposeYAML(t *testing.T) {
	// Root compose.agent.yaml exists and defines the lightweight agent service.
	rootCompose, err := os.ReadFile(filepath.Join("..", "..", "compose.agent.yaml"))
	if err != nil {
		t.Fatalf("read compose.agent.yaml: %v", err)
	}
	rootSpec := parseComposeSpec(t, string(rootCompose))
	rootSvc, ok := rootSpec.Services["shione-agent"]
	if !ok {
		t.Fatalf("compose.agent.yaml missing shione-agent service: %+v", rootSpec)
	}
	if !strings.HasPrefix(rootSvc.Image, AgentImage+":") || !rootSvc.Init || rootSvc.Restart != "unless-stopped" {
		t.Fatalf("compose.agent.yaml service = %+v", rootSvc)
	}
	if _, hasServer := rootSvc.Environment["SHIONE_AGENT_SERVER"]; !hasServer {
		t.Fatalf("compose.agent.yaml missing SHIONE_AGENT_SERVER: %+v", rootSvc.Environment)
	}
	if _, hasCode := rootSvc.Environment["SHIONE_AGENT_CODE"]; !hasCode {
		t.Fatalf("compose.agent.yaml missing SHIONE_AGENT_CODE: %+v", rootSvc.Environment)
	}
	if rootSvc.Environment["SHIONE_DATA_DIR"] != "/var/lib/shione" {
		t.Fatalf("compose.agent.yaml SHIONE_DATA_DIR = %q", rootSvc.Environment["SHIONE_DATA_DIR"])
	}
	if len(rootSvc.Volumes) != 1 || rootSvc.Volumes[0] != "shione-agent:/var/lib/shione" {
		t.Fatalf("compose.agent.yaml volumes = %v", rootSvc.Volumes)
	}
	if vol, ok := rootSpec.Volumes["shione-agent"]; !ok || vol.External {
		t.Fatalf("compose.agent.yaml top-level volumes = %+v", rootSpec.Volumes)
	}

	// AgentJoinCommands produces valid Compose YAML alongside unchanged Docker/Shell.
	join := AgentJoinCommands("https://ctl.example", "shn_secret0123", "v1.2.3")
	if join.Image != AgentImage+":v1.2.3" ||
		!strings.Contains(join.Docker, "enroll --server 'https://ctl.example' --code 'shn_secret0123'") ||
		join.Shell != "curl -fsSL 'https://ctl.example/install/agent.sh' | sudo sh -s -- --server 'https://ctl.example' --code 'shn_secret0123'" {
		t.Fatalf("join commands broke compatibility: %+v", join)
	}
	joinSpec := parseComposeSpec(t, join.Compose)
	joinSvc := joinSpec.Services["shione-agent"]
	if joinSvc.Image != AgentImage+":v1.2.3" || !joinSvc.Init || joinSvc.Restart != "unless-stopped" ||
		joinSvc.Environment["SHIONE_AGENT_SERVER"] != "https://ctl.example" ||
		joinSvc.Environment["SHIONE_AGENT_CODE"] != "shn_secret0123" ||
		joinSvc.Environment["SHIONE_DATA_DIR"] != "/var/lib/shione" ||
		len(joinSvc.Volumes) != 1 || joinSvc.Volumes[0] != "shione-agent:/var/lib/shione" {
		t.Fatalf("join compose service = %+v\n%s", joinSvc, join.Compose)
	}
	if vol, ok := joinSpec.Volumes["shione-agent"]; !ok || vol.External {
		t.Fatalf("join compose volumes = %+v", joinSpec.Volumes)
	}

	// Placeholder server, special YAML/Compose characters, and non-release tag.
	quoted := AgentJoinCommands("", `shn_code$1"quote`, "v1.2.3-4-gabcdef")
	quotedSpec := parseComposeSpec(t, quoted.Compose)
	quotedSvc := quotedSpec.Services["shione-agent"]
	if quotedSvc.Image != AgentImage+":latest" ||
		quotedSvc.Environment["SHIONE_AGENT_SERVER"] != agentServerPlaceholder ||
		quotedSvc.Environment["SHIONE_AGENT_CODE"] != `shn_code$$1"quote` {
		t.Fatalf("quoted join compose service = %+v\n%s", quotedSvc, quoted.Compose)
	}

	// AgentMigrationCommands reuses external shione-agent volume without a code.
	mig := AgentMigrationCommands("https://ctl.example", "v1.2.3")
	if mig.Image != AgentImage+":v1.2.3" ||
		!strings.Contains(mig.Docker, "docker pull "+AgentImage+":v1.2.3") ||
		mig.Shell != "curl -fsSL 'https://ctl.example/install/agent.sh' | sudo sh -s --" {
		t.Fatalf("migration commands broke compatibility: %+v", mig)
	}
	migSpec := parseComposeSpec(t, mig.Compose)
	migSvc := migSpec.Services["shione-agent"]
	if migSvc.Image != AgentImage+":v1.2.3" || !migSvc.Init || migSvc.Restart != "unless-stopped" ||
		migSvc.Environment["SHIONE_DATA_DIR"] != "/var/lib/shione" ||
		len(migSvc.Volumes) != 1 || migSvc.Volumes[0] != "shione-agent:/var/lib/shione" {
		t.Fatalf("migration compose service = %+v\n%s", migSvc, mig.Compose)
	}
	if _, hasCode := migSvc.Environment["SHIONE_AGENT_CODE"]; hasCode {
		t.Fatalf("migration compose should not include SHIONE_AGENT_CODE: %+v", migSvc.Environment)
	}
	if vol, ok := migSpec.Volumes["shione-agent"]; !ok || !vol.External {
		t.Fatalf("migration compose must reuse external shione-agent volume: %+v", migSpec.Volumes)
	}

	// HTTP endpoints expose compose alongside docker and shell.
	env := newTestEnv(t, false)
	api := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer api.Close()

	status, body := apiDo(t, api.URL, http.MethodPost, "/v1/admin/agent-enrollments", "root", AgentEnrollmentInput{Name: "compose-edge"})
	if status != http.StatusCreated {
		t.Fatalf("issue status = %d body = %s", status, body)
	}
	var issued AgentEnrollmentIssued
	if err := json.Unmarshal(body, &issued); err != nil {
		t.Fatal(err)
	}
	apiJoinSpec := parseComposeSpec(t, issued.Commands.Compose)
	if apiJoinSpec.Services["shione-agent"].Environment["SHIONE_AGENT_CODE"] != issued.Code ||
		apiJoinSpec.Services["shione-agent"].Environment["SHIONE_AGENT_SERVER"] != api.URL {
		t.Fatalf("API issued compose = %s", issued.Commands.Compose)
	}

	// Enroll a legacy agent (no lite header) and check migration.compose in /v1/admin/backends.
	if status, out := enrollOverHTTP(t, api.URL, issued.Code); status != http.StatusOK || out["backend_id"] == "" {
		t.Fatalf("legacy enroll = %d %v", status, out)
	}
	status, body = apiDo(t, api.URL, http.MethodGet, "/v1/admin/backends", "root", nil)
	if status != http.StatusOK {
		t.Fatalf("backends status = %d body = %s", status, body)
	}
	var resp struct {
		Backends []AdminBackendDetail `json:"backends"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatal(err)
	}
	foundMigration := false
	for _, b := range resp.Backends {
		if b.Kind == model.BackendAgent && b.Migration != nil {
			foundMigration = true
			spec := parseComposeSpec(t, b.Migration.Compose)
			if !spec.Volumes["shione-agent"].External {
				t.Fatalf("API migration compose missing external volume:\n%s", b.Migration.Compose)
			}
		}
	}
	if !foundMigration {
		t.Fatalf("expected migration commands for legacy agent in %+v", resp.Backends)
	}
}
