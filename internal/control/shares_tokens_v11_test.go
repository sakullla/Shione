package control

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
)

func TestMigrateV10ToV11IdempotentAndCascades(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	task := mustSubmit(t, env, "alice", []string{"b1"})
	if err := env.ctrl.Close(); err != nil {
		t.Fatal(err)
	}
	env.ctrl = nil

	// Downgrade DB file to exact v10 state by dropping v11 tables & resetting user_version=10.
	raw, err := sql.Open("sqlite", env.path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`
DROP TABLE IF EXISTS task_shares;
DROP TABLE IF EXISTS user_api_tokens;
DELETE FROM migration_history WHERE version >= 11;
PRAGMA user_version = 10;
`); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	ctrl := env.reopen(false)
	if v := schemaVersion(t, ctrl.store.db); v != 12 {
		t.Fatalf("schema version after v10->v12 = %d, want 12", v)
	}
	// Existing task survived migration intact.
	if st, err := ctrl.Status(ctx, "alice", task.TaskID); err != nil || st.TaskID != task.TaskID {
		t.Fatalf("existing task lost after v11 migration: %+v err=%v", st, err)
	}
	// Create a share and a token, then verify reopening is idempotent and preserves both.
	share, err := ctrl.CreateTaskShare(ctx, "alice", task.TaskID, CreateShareRequest{TTL: "24h"})
	if err != nil {
		t.Fatalf("create share after v11: %v", err)
	}
	tok, err := ctrl.CreateAPIToken(ctx, "alice", CreateAPITokenRequest{Name: "cli"})
	if err != nil {
		t.Fatalf("create token after v11: %v", err)
	}

	ctrl2 := env.reopen(false)
	if v := schemaVersion(t, ctrl2.store.db); v != 12 {
		t.Fatalf("reopened v12 version = %d", v)
	}
	if _, err := ctrl2.ShareView(ctx, share.Token); err != nil {
		t.Fatalf("share lost after reopen: %v", err)
	}
	if uid, ok := ctrl2.AuthenticateAPIToken(ctx, tok.Token); !ok || uid != "alice" {
		t.Fatalf("API token lost after reopen: uid=%q ok=%v", uid, ok)
	}

	// Verify ON DELETE CASCADE removes task_shares when task is deleted.
	if err := ctrl2.DispatchTask(ctx, task.TaskID); err != nil {
		t.Fatal(err)
	}
	if err := ctrl2.DeleteTask(ctx, "alice", task.TaskID); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := ctrl2.store.db.QueryRow("SELECT count(*) FROM task_shares WHERE task_id=?", task.TaskID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("task_shares cascade delete failed: count=%d err=%v", count, err)
	}
}

func TestTaskShareLifecycleMaskingGroupPolicyAndAnonymousEndpoints(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 14, 15, 0, 0, 0, time.UTC)
	env := newTestEnvWith(t, func(cfg *Config) {
		cfg.AutoDispatch = false
		cfg.Now = func() time.Time { return now }
	})
	env.setupUsers("alice", "bob")
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "b1", Name: "b1", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{
			{Purpose: engine.PurposeLatency, URL: "http://127.0.0.1:9"},
			{Purpose: engine.PurposeExitEcho, URL: "http://127.0.0.1:9/exit"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Submit & run a personal task with a measurement carrying an ExitIP so we can verify strict masking.
	st, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input:    yamlInput(),
		Items:    []string{engine.ItemTCPPing, engine.ItemExitIP},
		Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	rec, err := env.ctrl.store.loadTask(st.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = env.ctrl.ApplyReceipt(ctx, Receipt{
		TaskID:    st.TaskID,
		BackendID: "b1",
		Attempt:   1,
		Final:     true,
		Measurements: []model.Measurement{
			{NodeID: rec.Nodes[0].InstanceID, BackendID: "b1", ItemID: engine.ItemTCPPing, Status: model.StatusSuccess, Value: 33, HasValue: true},
			{NodeID: rec.Nodes[0].InstanceID, BackendID: "b1", ItemID: engine.ItemExitIP, Status: model.StatusSuccess, Text: "ExitIP: 203.0.113.42 Location: US", HasText: true},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	api := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer api.Close()

	// Non-initiator (bob) cannot create or list shares -> 403.
	if code, _ := apiDo(t, api.URL, http.MethodPost, "/v1/tasks/"+st.TaskID+"/shares", "bob", CreateShareRequest{TTL: "24h"}); code != http.StatusForbidden {
		t.Fatalf("bob create share status=%d, want 403", code)
	}

	// Initiator creates a 24h share.
	code, body := apiDo(t, api.URL, http.MethodPost, "/v1/tasks/"+st.TaskID+"/shares", "alice", CreateShareRequest{TTL: "24h"})
	if code != http.StatusCreated {
		t.Fatalf("alice create share status=%d body=%s", code, body)
	}
	var share TaskShare
	if err := json.Unmarshal(body, &share); err != nil {
		t.Fatal(err)
	}
	if share.Token == "" || share.SharePath != "/share/"+share.Token || !share.Active {
		t.Fatalf("unexpected share: %+v", share)
	}

	// Anonymous GET /v1/shares/{token} succeeds with strict masking and zero private metadata.
	resp, err := http.Get(api.URL + "/v1/shares/" + share.Token)
	if err != nil {
		t.Fatal(err)
	}
	rawShareBody, _ := readAllAndClose(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("anonymous share status=%d body=%s", resp.StatusCode, rawShareBody)
	}
	for _, forbidden := range []string{"203.0.113.42", "203.0.113.0/24", `"node_keys"`, `"actor_id":"alice"`} {
		if strings.Contains(string(rawShareBody), forbidden) {
			t.Fatalf("anonymous share leaked %q in body: %s", forbidden, rawShareBody)
		}
	}
	var sv SharedTaskView
	if err := json.Unmarshal(rawShareBody, &sv); err != nil {
		t.Fatal(err)
	}
	if !sv.Share.ReadOnly || sv.Result.CanExportNodes || sv.Result.ActorID != "" || len(sv.Result.NodeKeys) != 0 {
		t.Fatalf("unexpected shared view fields: %+v", sv)
	}

	// Anonymous PNG endpoint works even if caller passes mask_ip=false (must still render PNG cleanly).
	pngResp, err := http.Get(api.URL + "/v1/shares/" + share.Token + "/report.png?mask_ip=false")
	if err != nil {
		t.Fatal(err)
	}
	pngBytes, _ := readAllAndClose(pngResp.Body)
	if pngResp.StatusCode != http.StatusOK || !bytes.HasPrefix(pngBytes, []byte{0x89, 'P', 'N', 'G'}) {
		t.Fatalf("anonymous share PNG status=%d len=%d", pngResp.StatusCode, len(pngBytes))
	}

	// Anonymous SSE endpoint returns status + done immediately for completed task.
	sseResp, err := http.Get(api.URL + "/v1/shares/" + share.Token + "/events")
	if err != nil {
		t.Fatal(err)
	}
	frames := readSSEFrames(t, sseResp.Body, func(f sseFrame) bool { return f.event == EventTypeDone })
	sseResp.Body.Close()
	if len(frames) < 2 || frames[0].event != EventTypeStatus || frames[len(frames)-1].event != EventTypeDone {
		t.Fatalf("anonymous share SSE frames = %+v", frames)
	}

	// Revoking share immediately invalidates anonymous endpoints -> 404.
	if code, _ := apiDo(t, api.URL, http.MethodDelete, "/v1/tasks/"+st.TaskID+"/shares/"+share.ID, "alice", nil); code != http.StatusOK {
		t.Fatalf("revoke share status=%d", code)
	}
	revokedResp, err := http.Get(api.URL + "/v1/shares/" + share.Token)
	if err != nil {
		t.Fatal(err)
	}
	revokedResp.Body.Close()
	if revokedResp.StatusCode != http.StatusNotFound {
		t.Fatalf("revoked share status=%d, want 404", revokedResp.StatusCode)
	}

	// Expiry check: create a 24h share, advance clock 25h -> 404.
	shareExp, err := env.ctrl.CreateTaskShare(ctx, "alice", st.TaskID, CreateShareRequest{TTL: "24h"})
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(25 * time.Hour)
	if _, err := env.ctrl.ShareView(ctx, shareExp.Token); !IsCode(err, CodeNotFound) {
		t.Fatalf("expired share err=%v, want not_found", err)
	}

	// Ephemeral / zero-retention task cannot be shared.
	ephTask, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input:     yamlInput(),
		Items:     []string{engine.ItemTCPPing},
		Backends:  []string{"b1"},
		Ephemeral: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.CreateTaskShare(ctx, "alice", ephTask.TaskID, CreateShareRequest{TTL: "24h"}); !IsCode(err, CodeForbidden) {
		t.Fatalf("ephemeral share err=%v, want forbidden", err)
	}

	// Group policy allow_public_share & initiator leaving group.
	memberActive := true
	env.ctrl.SetGroupMemberVerifier(func(ctx context.Context, groupID, telegramID string) (GroupMembership, error) {
		if telegramID == "701" {
			return GroupMembership{Member: memberActive, Admin: false}, nil
		}
		if telegramID == "702" {
			return GroupMembership{Member: true, Admin: false}, nil
		}
		return GroupMembership{}, nil
	})
	if _, err := env.ctrl.AllocateGroup(ctx, "root", GroupAllocation{
		ID: "-10077", Name: "ShareGroup", Enabled: true, Backends: []string{"b1"}, Limits: GroupLimits{-1, -1, -1},
	}); err != nil {
		t.Fatal(err)
	}
	gTask, err := env.ctrl.Submit(ctx, "701", SubmitRequest{
		GroupID:  "-10077",
		Input:    yamlInput(),
		Items:    []string{engine.ItemTCPPing},
		Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Default group policy has allow_public_share=false -> rejected.
	if _, err := env.ctrl.CreateTaskShare(ctx, "701", gTask.TaskID, CreateShareRequest{TTL: "24h"}); !IsCode(err, CodeForbidden) {
		t.Fatalf("group share with allow_public_share=false err=%v, want forbidden", err)
	}
	// Enable allow_public_share=true via group policy -> initiator can share, another group member (702) cannot.
	g, err := env.ctrl.Group(ctx, "-10077")
	if err != nil {
		t.Fatal(err)
	}
	g.Policy.AllowPublicShare = true
	if _, err := env.ctrl.ConfigureGroup(ctx, "root", "-10077", g.Policy); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.CreateTaskShare(ctx, "702", gTask.TaskID, CreateShareRequest{TTL: "24h"}); !IsCode(err, CodeForbidden) {
		t.Fatalf("non-initiator group member share err=%v, want forbidden", err)
	}
	gShare, err := env.ctrl.CreateTaskShare(ctx, "701", gTask.TaskID, CreateShareRequest{TTL: "7d"})
	if err != nil {
		t.Fatalf("group initiator share err=%v", err)
	}
	if _, err := env.ctrl.ShareView(ctx, gShare.Token); err != nil {
		t.Fatalf("active group share failed: %v", err)
	}
	// Initiator leaves group -> share immediately returns 404.
	memberActive = false
	if _, err := env.ctrl.ShareView(ctx, gShare.Token); !IsCode(err, CodeNotFound) {
		t.Fatalf("share after initiator left group err=%v, want not_found", err)
	}
	// Rejoin and toggle allow_public_share=false -> share immediately returns 404.
	memberActive = true
	g.Policy.AllowPublicShare = false
	if _, err := env.ctrl.ConfigureGroup(ctx, "root", "-10077", g.Policy); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.ShareView(ctx, gShare.Token); !IsCode(err, CodeNotFound) {
		t.Fatalf("share after group disabled allow_public_share err=%v, want not_found", err)
	}
}

func TestPersonalAPITokensLifecycleBearerAuthAndLegacyCompat(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 14, 16, 0, 0, 0, time.UTC)
	env := newTestEnvWith(t, func(cfg *Config) {
		cfg.AutoDispatch = false
		cfg.Now = func() time.Time { return now }
	})
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)

	// Legacy static YAML bearer token simulator.
	legacyAuth := func(r *http.Request) (string, bool) {
		if r.Header.Get("Authorization") == "Bearer static-yaml-token" {
			return "alice", true
		}
		return HeaderAuthenticator()(r)
	}
	api := httptest.NewServer(NewServer(env.ctrl, legacyAuth).Handler())
	defer api.Close()

	// Create PAT via HTTP API.
	code, body := apiDo(t, api.URL, http.MethodPost, "/v1/account/tokens", "alice", CreateAPITokenRequest{
		Name:          "automation",
		ExpiresInDays: 7,
	})
	if code != http.StatusCreated {
		t.Fatalf("create PAT status=%d body=%s", code, body)
	}
	var created APITokenCreated
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(created.Token, apiTokenPrefix) || created.Prefix == "" || created.Prefix == created.Token {
		t.Fatalf("unexpected PAT shape: %+v", created)
	}

	// Listing tokens must NEVER return the plaintext secret.
	code, listBody := apiDo(t, api.URL, http.MethodGet, "/v1/account/tokens", "alice", nil)
	if code != http.StatusOK || strings.Contains(string(listBody), created.Token) {
		t.Fatalf("list PAT leaked secret or failed: code=%d body=%s", code, listBody)
	}

	// Authenticate /v1/backends and /v1/tasks using Authorization: Bearer <PAT>.
	req, _ := http.NewRequest(http.MethodGet, api.URL+"/v1/backends", nil)
	req.Header.Set("Authorization", "Bearer "+created.Token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PAT GET /v1/backends status=%d, want 200", resp.StatusCode)
	}

	// Verify last_used_at was populated.
	tokens, err := env.ctrl.ListOwnAPITokens(ctx, "alice")
	if err != nil || len(tokens) != 1 || tokens[0].LastUsedAt == nil {
		t.Fatalf("expected last_used_at set: %+v err=%v", tokens, err)
	}

	// Legacy static YAML bearer token continues to work seamlessly.
	reqLegacy, _ := http.NewRequest(http.MethodGet, api.URL+"/v1/backends", nil)
	reqLegacy.Header.Set("Authorization", "Bearer static-yaml-token")
	respLegacy, err := http.DefaultClient.Do(reqLegacy)
	if err != nil {
		t.Fatal(err)
	}
	respLegacy.Body.Close()
	if respLegacy.StatusCode != http.StatusOK {
		t.Fatalf("legacy static bearer token status=%d, want 200", respLegacy.StatusCode)
	}

	// Revoking user's grant immediately causes PAT /v1/backends to return 403 Forbidden.
	if _, err := env.ctrl.Revoke(ctx, "root", "alice"); err != nil {
		t.Fatal(err)
	}
	reqRevokedGrant, _ := http.NewRequest(http.MethodGet, api.URL+"/v1/backends", nil)
	reqRevokedGrant.Header.Set("Authorization", "Bearer "+created.Token)
	respRevokedGrant, err := http.DefaultClient.Do(reqRevokedGrant)
	if err != nil {
		t.Fatal(err)
	}
	respRevokedGrant.Body.Close()
	if respRevokedGrant.StatusCode != http.StatusForbidden {
		t.Fatalf("PAT after user grant revoked status=%d, want 403", respRevokedGrant.StatusCode)
	}
	if _, err := env.ctrl.Grant(ctx, "root", "alice"); err != nil {
		t.Fatal(err)
	}

	// Admin can inspect and revoke user's PAT; non-admin gets 403.
	if code, _ := apiDo(t, api.URL, http.MethodGet, "/v1/admin/users/alice/tokens", "alice", nil); code != http.StatusForbidden {
		t.Fatalf("non-admin list user tokens status=%d, want 403", code)
	}
	if code, body := apiDo(t, api.URL, http.MethodGet, "/v1/admin/users/alice/tokens", "root", nil); code != http.StatusOK || strings.Contains(string(body), created.Token) {
		t.Fatalf("admin list user tokens status=%d body=%s", code, body)
	}
	if code, _ := apiDo(t, api.URL, http.MethodDelete, "/v1/admin/users/alice/tokens/"+created.ID, "root", nil); code != http.StatusOK {
		t.Fatalf("admin revoke user token status=%d", code)
	}

	// Revoked PAT immediately returns 401.
	reqAfterRevoke, _ := http.NewRequest(http.MethodGet, api.URL+"/v1/backends", nil)
	reqAfterRevoke.Header.Set("Authorization", "Bearer "+created.Token)
	respAfterRevoke, err := http.DefaultClient.Do(reqAfterRevoke)
	if err != nil {
		t.Fatal(err)
	}
	respAfterRevoke.Body.Close()
	if respAfterRevoke.StatusCode != http.StatusUnauthorized {
		t.Fatalf("revoked PAT status=%d, want 401", respAfterRevoke.StatusCode)
	}

	// Expiry enforcement: create 1-day PAT, advance clock 25h -> 401.
	shortTok, err := env.ctrl.CreateAPIToken(ctx, "alice", CreateAPITokenRequest{Name: "short", ExpiresInDays: 1})
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(25 * time.Hour)
	if _, ok := env.ctrl.AuthenticateAPIToken(ctx, shortTok.Token); ok {
		t.Fatal("expired PAT must not authenticate")
	}
}

func TestSubInfoEndpointPreviewPassthroughAndUspeedPreset(t *testing.T) {
	ctx := context.Background()
	subSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Subscription-Userinfo", "upload=1048576; download=2097152; total=10737418240; expire=1800000000")
		w.Header().Set("Content-Type", "text/yaml")
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusOK)
			return
		}
		_, _ = w.Write([]byte(nativeYAMLInput))
	}))
	defer subSrv.Close()

	env := newTestEnv(t, false)
	env.setupUsers("alice")
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "b-up", Name: "Upload Capable", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{
			{Purpose: engine.PurposeLatency, URL: "http://127.0.0.1:9"},
			{Purpose: engine.PurposeDownload, URL: "http://127.0.0.1:9/down"},
			{Purpose: engine.PurposeUpload, URL: "http://127.0.0.1:9/up"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "b-noup", Name: "No Upload", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{
			{Purpose: engine.PurposeLatency, URL: "http://127.0.0.1:9"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	api := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer api.Close()

	// 1. POST /v1/subinfo extracts Subscription-Userinfo and never echoes secret query token.
	secretSubURL := subSrv.URL + "/sub?token=topsecret999"
	code, body := apiDo(t, api.URL, http.MethodPost, "/v1/subinfo", "alice", SubInfoRequest{URL: secretSubURL})
	if code != http.StatusOK {
		t.Fatalf("POST /v1/subinfo status=%d body=%s", code, body)
	}
	if strings.Contains(string(body), "topsecret999") {
		t.Fatalf("/v1/subinfo echoed raw subscription secret: %s", body)
	}
	var subResp SubInfoResponse
	if err := json.Unmarshal(body, &subResp); err != nil {
		t.Fatal(err)
	}
	if !subResp.Available || subResp.SubscriptionInfo == nil || subResp.SubscriptionInfo.Upload != 1048576 || subResp.SubscriptionInfo.Download != 2097152 || subResp.SubscriptionInfo.Total != 10737418240 || subResp.SubscriptionInfo.Expire != 1800000000 {
		t.Fatalf("unexpected subinfo response: %+v", subResp)
	}

	// 2. Preview passes SubscriptionInfo through cleanly.
	prev, err := env.ctrl.Preview(ctx, "alice", PreviewRequest{
		Input:    InputRequest{Kind: model.InputSubscriptionURL, Value: secretSubURL},
		Backends: []string{"b-up"},
	})
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if prev.SubscriptionInfo == nil || prev.SubscriptionInfo.Total != 10737418240 {
		t.Fatalf("Preview.SubscriptionInfo = %+v, want total=10737418240", prev.SubscriptionInfo)
	}

	// 3. Built-in uspeed quick preset: populated on b-up, empty on b-noup.
	catUp, err := env.ctrl.Catalog(ctx, "alice", "", []string{"b-up"})
	if err != nil {
		t.Fatal(err)
	}
	var foundUp *QuickPreset
	for i := range catUp.QuickPresets {
		if catUp.QuickPresets[i].ID == "uspeed" {
			foundUp = &catUp.QuickPresets[i]
			break
		}
	}
	if foundUp == nil || foundUp.SortBy != model.SortUploadDesc || len(foundUp.Items) < 2 {
		t.Fatalf("uspeed preset on b-up = %+v", foundUp)
	}
	catNoUp, err := env.ctrl.Catalog(ctx, "alice", "", []string{"b-noup"})
	if err != nil {
		t.Fatal(err)
	}
	for _, qp := range catNoUp.QuickPresets {
		if qp.ID == "uspeed" && len(qp.Items) != 0 {
			t.Fatalf("uspeed preset on b-noup should have empty items, got %+v", qp.Items)
		}
	}
}

func readAllAndClose(r interface {
	Read([]byte) (int, error)
	Close() error
}) ([]byte, error) {
	defer r.Close()
	var buf bytes.Buffer
	_, err := buf.ReadFrom(r)
	return buf.Bytes(), err
}
