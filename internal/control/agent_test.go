package control

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/importer"
	"github.com/tideecho/tideecho/internal/model"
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
	views, err := env.ctrl.AdminBackends(ctx, "root")
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range views {
		if v.ID == backendID && (!v.TargetsMissing || v.Version != "v9.9.9") {
			t.Fatalf("agent view without targets = %+v", v.BackendView)
		}
	}
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{ID: backendID, Targets: []engine.Target{{Purpose: "latency", URL: "http://127.0.0.1:9"}}}); err != nil {
		t.Fatal(err)
	}
	if b, _ := env.ctrl.store.loadBackend(backendID); backendView(b).TargetsMissing {
		t.Fatal("targets_missing set after targets were saved")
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
