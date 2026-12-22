package control

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/diagnostics"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
)

type mockTelegramNotifier struct {
	mu       sync.Mutex
	messages []struct {
		chatID int64
		text   string
	}
	err error
}

func (m *mockTelegramNotifier) SendNotification(_ context.Context, chatID int64, text string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return m.err
	}
	m.messages = append(m.messages, struct {
		chatID int64
		text   string
	}{chatID: chatID, text: text})
	return nil
}

func (m *mockTelegramNotifier) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.messages)
}

func (m *mockTelegramNotifier) last() (int64, string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.messages) == 0 {
		return 0, ""
	}
	last := m.messages[len(m.messages)-1]
	return last.chatID, last.text
}

func multiNodeYAMLInput() InputRequest {
	return InputRequest{
		Kind: model.InputNativeYAML,
		Value: `proxies:
  - name: Node-HK-01
    type: ss
    server: 198.51.100.1
    port: 443
    cipher: aes-128-gcm
    password: secret-password-1
  - name: Node-JP-02
    type: ss
    server: 198.51.100.2
    port: 443
    cipher: aes-128-gcm
    password: secret-password-2
  - name: Node-US-03
    type: ss
    server: 198.51.100.3
    port: 443
    cipher: aes-128-gcm
    password: secret-password-3
`,
	}
}

func TestMigrateV11ToV12PreservesDataAndTransfersOwnership(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)

	// Populate representative v11 data: task, rule, preferences, share, API token.
	task := mustSubmit(t, env, "alice", []string{"b1"})
	rule, err := env.ctrl.SaveRule(ctx, "alice", RuleInput{
		Name: "v11-rule", Backends: []string{"b1"}, Items: []string{engine.ItemTCPPing},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.SaveUserPreferences(ctx, "alice", UserPreferences{
		DefaultRuleID: rule.ID,
	}); err != nil {
		t.Fatal(err)
	}
	share, err := env.ctrl.CreateTaskShare(ctx, "alice", task.TaskID, CreateShareRequest{TTL: "24h"})
	if err != nil {
		t.Fatal(err)
	}
	tok, err := env.ctrl.CreateAPIToken(ctx, "alice", CreateAPITokenRequest{Name: "v11-token"})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.Close(); err != nil {
		t.Fatal(err)
	}
	env.ctrl = nil

	// Downgrade DB file to exact v11 schema (drop v12 tables & v12 columns on tasks).
	raw, err := sql.Open("sqlite", env.path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`
PRAGMA foreign_keys = OFF;
DROP TABLE IF EXISTS subscription_metrics;
DROP TABLE IF EXISTS schedules;
DROP TABLE IF EXISTS subscriptions;
CREATE TABLE tasks_v11 (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL,
	rule_id TEXT NOT NULL DEFAULT '',
	retry_of TEXT NOT NULL DEFAULT '',
	state TEXT NOT NULL,
	input_kind TEXT NOT NULL,
	input_ref TEXT NOT NULL DEFAULT '',
	input_file TEXT NOT NULL DEFAULT '',
	filter_json TEXT NOT NULL,
	items_json TEXT NOT NULL,
	backends_json TEXT NOT NULL,
	selection_json TEXT NOT NULL,
	params_json TEXT NOT NULL,
	progress_json TEXT NOT NULL,
	failure_json TEXT NOT NULL DEFAULT '',
	recognized INTEGER NOT NULL DEFAULT 0,
	valid INTEGER NOT NULL DEFAULT 0,
	filtered INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL,
	group_id TEXT NOT NULL DEFAULT ''
);
INSERT INTO tasks_v11(id,user_id,rule_id,retry_of,state,input_kind,input_ref,input_file,filter_json,items_json,backends_json,selection_json,params_json,progress_json,failure_json,recognized,valid,filtered,created_at,updated_at,group_id)
	SELECT id,user_id,rule_id,retry_of,state,input_kind,input_ref,input_file,filter_json,items_json,backends_json,selection_json,params_json,progress_json,failure_json,recognized,valid,filtered,created_at,updated_at,group_id FROM tasks;
DROP TABLE tasks;
ALTER TABLE tasks_v11 RENAME TO tasks;
CREATE INDEX tasks_user_idx ON tasks(user_id, created_at);
CREATE INDEX tasks_state_idx ON tasks(state);
CREATE INDEX tasks_group_time ON tasks(group_id, created_at);
CREATE TRIGGER tasks_link_insert AFTER INSERT ON tasks BEGIN
	INSERT INTO tasks_links(resource) VALUES(NEW.id);
END;
DELETE FROM migration_history WHERE version >= 12;
PRAGMA user_version = 11;
PRAGMA foreign_keys = ON;
`); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen triggers v11 -> v12 upgrade with VACUUM INTO backup.
	ctrl := env.reopen(false)
	if v := schemaVersion(t, ctrl.store.db); v != 12 {
		t.Fatalf("schema version after v11->v12 = %d, want 12", v)
	}
	entries, err := os.ReadDir(filepath.Dir(env.path))
	if err != nil {
		t.Fatal(err)
	}
	foundBackup := false
	base := filepath.Base(env.path) + ".pre-v1-"
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), base) && strings.HasSuffix(e.Name(), ".db") {
			foundBackup = true
			break
		}
	}
	if !foundBackup {
		t.Fatalf("expected VACUUM INTO pre-upgrade backup file alongside %s", env.path)
	}

	// All pre-existing v11 records survived intact.
	if st, err := ctrl.Status(ctx, "alice", task.TaskID); err != nil || st.TaskID != task.TaskID {
		t.Fatalf("existing task lost after v12 upgrade: %+v err=%v", st, err)
	}
	if r, err := ctrl.visibleRule(ctx, "alice", rule.ID); err != nil || r.Name != "v11-rule" {
		t.Fatalf("existing rule lost after v12 upgrade: %+v err=%v", r, err)
	}
	if prefs, err := ctrl.GetUserPreferences(ctx, "alice"); err != nil || prefs.DefaultRuleID != rule.ID {
		t.Fatalf("existing preferences lost after v12 upgrade: %+v err=%v", prefs, err)
	}
	if _, err := ctrl.ShareView(ctx, share.Token); err != nil {
		t.Fatalf("existing share lost after v12 upgrade: %v", err)
	}
	if uid, ok := ctrl.AuthenticateAPIToken(ctx, tok.Token); !ok || uid != "alice" {
		t.Fatalf("existing API token lost after v12 upgrade: uid=%q ok=%v", uid, ok)
	}

	// Verify transferTaskHistory moves personal subscriptions, schedules & metrics.
	env.setupUsers("901")
	sub, err := ctrl.CreateSubscription(ctx, "901", SubscriptionInput{
		Name:       "Legacy TG Sub",
		SourceKind: SubSourceNativeYAML,
		Source:     multiNodeYAMLInput().Value,
	})
	if err != nil {
		t.Fatal(err)
	}
	sched, err := ctrl.CreateSchedule(ctx, "901", ScheduleInput{
		SubscriptionID: sub.ID,
		Name:           "Legacy TG Sched",
		CronExpr:       "0 */2 * * *",
		Backends:       []string{"b1"},
		Items:          []string{engine.ItemTCPPing},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ctrl.store.db.ExecContext(ctx, `INSERT INTO subscription_metrics(
		subscription_id, schedule_id, task_id, group_id, user_id, recorded_at, state, nodes_total, nodes_healthy, pass_rate
	) VALUES(?, ?, '', '', '901', ?, 'completed', 3, 3, 100)`, sub.ID, sched.ID, time.Now().UnixNano()); err != nil {
		t.Fatal(err)
	}

	tx, err := ctrl.store.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := transferTaskHistory(ctx, tx, "901", "alice"); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	aliceSubs, err := ctrl.ListSubscriptions(ctx, "alice", "", "", "")
	if err != nil || len(aliceSubs.Subscriptions) != 1 || aliceSubs.Subscriptions[0].ID != sub.ID {
		t.Fatalf("expected transferred subscription under alice, got %+v err=%v", aliceSubs, err)
	}
	aliceScheds, err := ctrl.ListSchedules(ctx, "alice", "", "")
	if err != nil || len(aliceScheds.Schedules) != 1 || aliceScheds.Schedules[0].ID != sched.ID {
		t.Fatalf("expected transferred schedule under alice, got %+v err=%v", aliceScheds, err)
	}
	var metricOwner string
	if err := ctrl.store.db.QueryRow("SELECT user_id FROM subscription_metrics WHERE subscription_id=?", sub.ID).Scan(&metricOwner); err != nil || metricOwner != "alice" {
		t.Fatalf("metric owner after transfer = %q err=%v, want alice", metricOwner, err)
	}
}

func TestSubscriptionsEncryptionIsolationRefreshRunAndTrends(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	env := newTestEnvWith(t, func(cfg *Config) {
		cfg.AutoDispatch = false
		cfg.Now = func() time.Time { return now }
	})
	env.setupUsers("alice", "bob")
	env.registerBackend("b1", model.BackendOnline)

	// Local subscription server returning Subscription-Userinfo and YAML proxies.
	subSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Subscription-Userinfo", "upload=1048576; download=2097152; total=104857600; expire=1893456000")
		w.Header().Set("Content-Type", "text/yaml; charset=utf-8")
		_, _ = io.WriteString(w, multiNodeYAMLInput().Value)
	}))
	defer subSrv.Close()

	api := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer api.Close()

	secretURL := subSrv.URL + "/sub?token=super-secret-token-xyz"
	code, body := apiDo(t, api.URL, http.MethodPost, "/v1/subscriptions", "alice", SubscriptionInput{
		Name:       "My Airport",
		Note:       "Main daily driver",
		Tags:       []string{"HK", "JP", "hk"},
		SourceKind: SubSourceURL,
		Source:     secretURL,
	})
	if code != http.StatusCreated {
		t.Fatalf("create subscription status=%d body=%s", code, body)
	}
	var created Subscription
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatal(err)
	}
	if created.Source != "" || strings.Contains(string(body), "super-secret-token-xyz") {
		t.Fatalf("create response leaked raw source: %s", body)
	}
	if len(created.Tags) != 2 {
		t.Fatalf("expected deduplicated tags, got %v", created.Tags)
	}

	// Verify AES-256-GCM ciphertext at rest does NOT contain plaintext URL or token.
	var rawCipher []byte
	if err := env.ctrl.store.db.QueryRow("SELECT source_cipher FROM subscriptions WHERE id=?", created.ID).Scan(&rawCipher); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawCipher), "super-secret-token-xyz") || strings.Contains(string(rawCipher), subSrv.URL) {
		t.Fatalf("source_cipher in SQLite contains plaintext!")
	}

	// Update subscription metadata with empty source & source_kind="auto" or mismatched kind must preserve original source_kind & preview.
	code, body = apiDo(t, api.URL, http.MethodPut, "/v1/subscriptions/"+created.ID, "alice", SubscriptionInput{
		Name:       "My Airport Renamed",
		Note:       "Updated note",
		Tags:       []string{"HK", "JP"},
		SourceKind: "auto",
		Source:     "",
	})
	if code != http.StatusOK {
		t.Fatalf("update subscription metadata status=%d body=%s", code, body)
	}
	var updatedSub Subscription
	if err := json.Unmarshal(body, &updatedSub); err != nil {
		t.Fatal(err)
	}
	if updatedSub.SourceKind != SubSourceURL || updatedSub.SourcePreview != created.SourcePreview {
		t.Fatalf("update with empty source corrupted source_kind/preview: got kind=%q preview=%q, want kind=%q preview=%q",
			updatedSub.SourceKind, updatedSub.SourcePreview, SubSourceURL, created.SourcePreview)
	}
	code, body = apiDo(t, api.URL, http.MethodPut, "/v1/subscriptions/"+created.ID, "alice", SubscriptionInput{
		Name:       "My Airport",
		Note:       "Main daily driver",
		Tags:       []string{"HK", "JP"},
		SourceKind: SubSourceShareLinks,
		Source:     "",
	})
	if code != http.StatusOK {
		t.Fatalf("update subscription metadata with mismatched source_kind status=%d body=%s", code, body)
	}
	if err := json.Unmarshal(body, &updatedSub); err != nil {
		t.Fatal(err)
	}
	if updatedSub.SourceKind != SubSourceURL || updatedSub.SourcePreview != created.SourcePreview {
		t.Fatalf("update with empty source and mismatched kind corrupted source_kind: got %q, want %q", updatedSub.SourceKind, SubSourceURL)
	}

	// Duplicate name in same scope -> 409.
	if code, _ := apiDo(t, api.URL, http.MethodPost, "/v1/subscriptions", "alice", SubscriptionInput{
		Name: "my airport", SourceKind: SubSourceURL, Source: secretURL,
	}); code != http.StatusConflict {
		t.Fatalf("duplicate subscription name status=%d, want 409", code)
	}

	// List API never returns raw source, only preview.
	code, body = apiDo(t, api.URL, http.MethodGet, "/v1/subscriptions", "alice", nil)
	if code != http.StatusOK || strings.Contains(string(body), "super-secret-token-xyz") {
		t.Fatalf("list subscriptions status=%d leaked or failed: %s", code, body)
	}

	// Personal isolation: bob and even admin root cannot access alice's personal subscription.
	if code, _ := apiDo(t, api.URL, http.MethodGet, "/v1/subscriptions/"+created.ID, "bob", nil); code != http.StatusForbidden {
		t.Fatalf("bob get alice sub status=%d, want 403", code)
	}
	if code, _ := apiDo(t, api.URL, http.MethodGet, "/v1/subscriptions/"+created.ID+"?include_source=1", "root", nil); code != http.StatusForbidden {
		t.Fatalf("admin get alice personal sub status=%d, want 403", code)
	}
	// Owner with include_source=1 gets decrypted plaintext.
	code, body = apiDo(t, api.URL, http.MethodGet, "/v1/subscriptions/"+created.ID+"?include_source=1", "alice", nil)
	if code != http.StatusOK {
		t.Fatalf("alice get with source status=%d body=%s", code, body)
	}
	var fetched Subscription
	if err := json.Unmarshal(body, &fetched); err != nil {
		t.Fatal(err)
	}
	if fetched.Source != secretURL {
		t.Fatalf("decrypted source = %q, want %q", fetched.Source, secretURL)
	}

	// Refresh subscription traffic info.
	code, body = apiDo(t, api.URL, http.MethodPost, "/v1/subscriptions/"+created.ID+"/refresh-info", "alice", nil)
	if code != http.StatusOK {
		t.Fatalf("refresh-info status=%d body=%s", code, body)
	}
	var refreshed SubscriptionRefreshResponse
	if err := json.Unmarshal(body, &refreshed); err != nil {
		t.Fatal(err)
	}
	if !refreshed.Available || refreshed.Subscription.SubInfo == nil || refreshed.Subscription.SubInfo.Total != 104857600 {
		t.Fatalf("unexpected refresh-info response: %+v", refreshed)
	}

	// Run subscription -> complete via ApplyReceipt -> check last_summary and trends.
	code, body = apiDo(t, api.URL, http.MethodPost, "/v1/subscriptions/"+created.ID+"/run", "alice", SubscriptionRunRequest{
		Backends: []string{"b1"},
		Items:    []string{engine.ItemTCPPing, engine.ServiceNetflix},
	})
	if code != http.StatusCreated {
		t.Fatalf("run subscription status=%d body=%s", code, body)
	}
	var runSt model.TaskStatus
	if err := json.Unmarshal(body, &runSt); err != nil {
		t.Fatal(err)
	}
	rec, err := env.ctrl.store.loadTask(runSt.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if rec.SubscriptionID != created.ID {
		t.Fatalf("task subscription_id = %q, want %q", rec.SubscriptionID, created.ID)
	}
	_, err = env.ctrl.ApplyReceipt(ctx, Receipt{
		TaskID:    runSt.TaskID,
		BackendID: "b1",
		Attempt:   1,
		Final:     true,
		Measurements: []model.Measurement{
			{NodeID: rec.Nodes[0].InstanceID, BackendID: "b1", ItemID: engine.ItemTCPPing, Kind: model.MetricLatency, Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 40},
			{NodeID: rec.Nodes[0].InstanceID, BackendID: "b1", ItemID: engine.ServiceNetflix, Kind: model.MetricService, Status: model.StatusSuccess, ServiceRegion: "HK"},
			{NodeID: rec.Nodes[1].InstanceID, BackendID: "b1", ItemID: engine.ItemTCPPing, Kind: model.MetricLatency, Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 80},
			{NodeID: rec.Nodes[1].InstanceID, BackendID: "b1", ItemID: engine.ServiceNetflix, Kind: model.MetricService, Status: model.StatusRestricted},
			{NodeID: rec.Nodes[2].InstanceID, BackendID: "b1", ItemID: engine.ItemTCPPing, Kind: model.MetricLatency, Unit: model.UnitMillisecond, Status: model.StatusTimeout},
			{NodeID: rec.Nodes[2].InstanceID, BackendID: "b1", ItemID: engine.ServiceNetflix, Kind: model.MetricService, Status: model.StatusFailed},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Verify subscription last_summary and trend point.
	subAfter, err := env.ctrl.GetSubscription(ctx, "alice", created.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if subAfter.LastSummary == nil || subAfter.LastSummary.NodesTotal != 3 || subAfter.LastSummary.NodesHealthy != 2 || subAfter.LastSummary.MinLatencyMS != 40 || subAfter.LastSummary.UnlockHits != 1 {
		t.Fatalf("unexpected last_summary: %+v", subAfter.LastSummary)
	}
	code, body = apiDo(t, api.URL, http.MethodGet, "/v1/subscriptions/"+created.ID+"/trends?window=7d", "alice", nil)
	if code != http.StatusOK {
		t.Fatalf("trends status=%d body=%s", code, body)
	}
	var trends SubscriptionTrendsResponse
	if err := json.Unmarshal(body, &trends); err != nil {
		t.Fatal(err)
	}
	if trends.ZeroRetention || len(trends.Points) != 1 || trends.Points[0].TaskID != runSt.TaskID || trends.Points[0].MinLatencyMS != 40 {
		t.Fatalf("unexpected trends: %+v", trends)
	}

	// Group subscription permission isolation: group admin edits, member reads & runs only.
	env.ctrl.SetGroupMemberVerifier(func(ctx context.Context, groupID, telegramID string) (GroupMembership, error) {
		if telegramID == "801" {
			return GroupMembership{Member: true, Admin: true}, nil
		}
		if telegramID == "802" {
			return GroupMembership{Member: true, Admin: false}, nil
		}
		return GroupMembership{}, nil
	})
	if _, err := env.ctrl.AllocateGroup(ctx, "root", GroupAllocation{
		ID: "-10088", Name: "SubGroup", Enabled: true, Backends: []string{"b1"}, Limits: GroupLimits{-1, -1, -1},
	}); err != nil {
		t.Fatal(err)
	}
	if code, _ := apiDo(t, api.URL, http.MethodPost, "/v1/subscriptions", "802", SubscriptionInput{
		GroupID: "-10088", Name: "Member Denied", SourceKind: SubSourceNativeYAML, Source: multiNodeYAMLInput().Value,
	}); code != http.StatusForbidden {
		t.Fatalf("regular member create group sub status=%d, want 403", code)
	}
	code, body = apiDo(t, api.URL, http.MethodPost, "/v1/subscriptions", "801", SubscriptionInput{
		GroupID: "-10088", Name: "Group Pool", SourceKind: SubSourceNativeYAML, Source: multiNodeYAMLInput().Value,
	})
	if code != http.StatusCreated {
		t.Fatalf("group admin create group sub status=%d body=%s", code, body)
	}
	var gSub Subscription
	_ = json.Unmarshal(body, &gSub)

	// Member can list and run, but cannot include_source=1 or delete.
	if code, _ := apiDo(t, api.URL, http.MethodGet, "/v1/subscriptions/"+gSub.ID+"?include_source=1", "802", nil); code != http.StatusForbidden {
		t.Fatalf("member include_source status=%d, want 403", code)
	}
	if code, _ := apiDo(t, api.URL, http.MethodDelete, "/v1/subscriptions/"+gSub.ID, "802", nil); code != http.StatusForbidden {
		t.Fatalf("member delete group sub status=%d, want 403", code)
	}
	if code, _ := apiDo(t, api.URL, http.MethodPost, "/v1/subscriptions/"+gSub.ID+"/run", "802", SubscriptionRunRequest{
		Backends: []string{"b1"}, Items: []string{engine.ItemTCPPing},
	}); code != http.StatusCreated {
		t.Fatalf("member run group sub status=%d, want 201", code)
	}

	// PurgeExpiredTasks cleans up expired trend points when retention window advances.
	now = now.Add(10 * 24 * time.Hour)
	if _, err := env.ctrl.PurgeExpiredTasks(ctx); err != nil {
		t.Fatal(err)
	}
	var remainingMetrics int
	if err := env.ctrl.store.db.QueryRow("SELECT count(*) FROM subscription_metrics WHERE subscription_id=?", created.ID).Scan(&remainingMetrics); err != nil || remainingMetrics != 0 {
		t.Fatalf("expected expired metrics purged, remaining=%d err=%v", remainingMetrics, err)
	}

	// Zero-retention mode: never persists trend points.
	if _, _, err := env.ctrl.SetRetentionDays(ctx, "root", 0); err != nil {
		t.Fatal(err)
	}
	stZero, err := env.ctrl.RunSubscription(ctx, "alice", created.ID, SubscriptionRunRequest{
		Backends: []string{"b1"}, Items: []string{engine.ItemTCPPing},
	})
	if err != nil {
		t.Fatal(err)
	}
	recZero, err := env.ctrl.store.loadTask(stZero.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = env.ctrl.ApplyReceipt(ctx, Receipt{
		TaskID:    stZero.TaskID,
		BackendID: "b1",
		Attempt:   1,
		Final:     true,
		Measurements: []model.Measurement{
			{NodeID: recZero.Nodes[0].InstanceID, BackendID: "b1", ItemID: engine.ItemTCPPing, Kind: model.MetricLatency, Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 25},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.store.db.QueryRow("SELECT count(*) FROM subscription_metrics WHERE subscription_id=?", created.ID).Scan(&remainingMetrics); err != nil || remainingMetrics != 0 {
		t.Fatalf("zero-retention persisted metrics: count=%d err=%v", remainingMetrics, err)
	}
	zeroTrends, err := env.ctrl.SubscriptionTrends(ctx, "alice", created.ID, "30d")
	if err != nil || !zeroTrends.ZeroRetention || len(zeroTrends.Points) != 0 {
		t.Fatalf("unexpected zero-retention trends: %+v err=%v", zeroTrends, err)
	}

	// Deleting subscription preserves already-created historical tasks (restore retention=-1 first).
	if _, _, err := env.ctrl.SetRetentionDays(ctx, "root", -1); err != nil {
		t.Fatal(err)
	}
	stKeep, err := env.ctrl.RunSubscription(ctx, "alice", created.ID, SubscriptionRunRequest{
		Backends: []string{"b1"}, Items: []string{engine.ItemTCPPing},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.DeleteSubscription(ctx, "alice", created.ID); err != nil {
		t.Fatal(err)
	}
	if st, err := env.ctrl.Status(ctx, "alice", stKeep.TaskID); err != nil || st.TaskID != stKeep.TaskID {
		t.Fatalf("deleting subscription should preserve historical tasks: %+v err=%v", st, err)
	}
}

func TestCronParserAndMinIntervalValidation(t *testing.T) {
	base := time.Date(2026, 12, 22, 10, 7, 30, 0, time.Local)

	// Standard 5-field expressions and aliases.
	cases := []struct {
		expr    string
		wantMin time.Duration
	}{
		{"*/15 * * * *", 15 * time.Minute},
		{"0,30 * * * *", 30 * time.Minute},
		{"0 8-18/2 * * 1-5", 2 * time.Hour},
		{"@hourly", time.Hour},
		{"@daily", 24 * time.Hour},
		{"0 0 * * 7", 7 * 24 * time.Hour},
	}
	for _, tc := range cases {
		parsed, next5, minGap, err := ValidateCronMinInterval(tc.expr, 15, base)
		if err != nil {
			t.Fatalf("expr %q unexpected error: %v", tc.expr, err)
		}
		if parsed == nil || len(next5) != 5 {
			t.Fatalf("expr %q next5 len=%d", tc.expr, len(next5))
		}
		for i := 1; i < len(next5); i++ {
			if !next5[i].After(next5[i-1]) {
				t.Fatalf("expr %q next5 not strictly increasing: %v", tc.expr, next5)
			}
		}
		if minGap != tc.wantMin {
			t.Fatalf("expr %q minGap=%v, want %v", tc.expr, minGap, tc.wantMin)
		}
	}

	// Too frequent expression rejected under 15-minute policy.
	if _, _, _, err := ValidateCronMinInterval("*/5 * * * *", 15, base); err == nil {
		t.Fatal("expected */5 to fail 15-minute minimum interval check")
	}

	// Invalid expressions rejected.
	for _, bad := range []string{"", "* * *", "60 * * * *", "*/0 * * * *", "10-5 * * * *", "0 0 31 2 *", "@every 5m"} {
		if _, _, _, err := ValidateCronMinInterval(bad, 15, base); err == nil {
			t.Fatalf("expected invalid cron %q to fail", bad)
		}
	}
}

func TestSchedulesLifecycleAlignmentAlertsAndCircuitBreaker(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.Local)
	env := newTestEnvWith(t, func(cfg *Config) {
		cfg.AutoDispatch = false
		cfg.Now = func() time.Time { return now }
	})
	env.setupUsers("alice", "bob")
	if _, err := env.ctrl.store.db.ExecContext(ctx, "INSERT INTO telegram_bindings(telegram_id, user_id) VALUES(?, ?)", "12345678", "alice"); err != nil {
		t.Fatal(err)
	}
	env.registerBackend("b1", model.BackendOnline)

	// Wire mock Telegram notifier & local signed Webhook receiver.
	tgMock := &mockTelegramNotifier{}
	env.ctrl.SetTelegramNotifier(tgMock)

	const webhookSecret = "shione-webhook-secret-999"
	var (
		whMu       sync.Mutex
		whPayloads []WebhookPayload
		whSigOK    bool
	)
	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		sig := r.Header.Get("X-Shione-Signature-256")
		mac := hmac.New(sha256.New, []byte(webhookSecret))
		mac.Write(body)
		expected := "sha256=" + hex.EncodeToString(mac.Sum(nil))

		var p WebhookPayload
		_ = json.Unmarshal(body, &p)
		whMu.Lock()
		whSigOK = sig == expected
		whPayloads = append(whPayloads, p)
		whMu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer whSrv.Close()

	api := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer api.Close()

	// Admin configures notifications (non-admin forbidden).
	if code, _ := apiDo(t, api.URL, http.MethodGet, "/v1/admin/settings/notifications", "alice", nil); code != http.StatusForbidden {
		t.Fatalf("non-admin get notifications status=%d, want 403", code)
	}
	code, body := apiDo(t, api.URL, http.MethodPut, "/v1/admin/settings/notifications", "root", NotificationSettings{
		SchedulesEnabled:       true,
		MinCronIntervalMinutes: 15,
		MaxSchedulesPerUser:    5,
		MaxSchedulesPerGroup:   5,
		MaxConsecutiveFailures: 2,
		TelegramEnabled:        true,
		PublicBaseURL:          "https://shione.example.com",
		WebhookEnabled:         true,
		WebhookURL:             whSrv.URL + "/hook?key=secret-query",
		WebhookSecret:          webhookSecret,
	})
	if code != http.StatusOK {
		t.Fatalf("save notifications status=%d body=%s", code, body)
	}
	if strings.Contains(string(body), webhookSecret) || strings.Contains(string(body), "secret-query") {
		t.Fatalf("notification settings response leaked secret: %s", body)
	}
	var notifView NotificationSettingsView
	if err := json.Unmarshal(body, &notifView); err != nil {
		t.Fatal(err)
	}
	if !notifView.HasWebhookURL || !notifView.HasWebhookSecret || notifView.WebhookURL != "" || notifView.WebhookSecret != "" {
		t.Fatalf("unexpected sanitized notification view: %+v", notifView)
	}

	// Test webhook endpoint.
	code, body = apiDo(t, api.URL, http.MethodPost, "/v1/admin/settings/notifications/test", "root", TestNotificationRequest{Channel: "webhook"})
	if code != http.StatusOK {
		t.Fatalf("test webhook status=%d body=%s", code, body)
	}
	var testRes TestNotificationResult
	_ = json.Unmarshal(body, &testRes)
	if !testRes.OK || testRes.StatusCode != 200 {
		t.Fatalf("test webhook failed: %+v", testRes)
	}
	whMu.Lock()
	if !whSigOK || len(whPayloads) != 1 || whPayloads[0].Event != "webhook.test" {
		whMu.Unlock()
		t.Fatalf("unexpected test webhook delivery: sigOK=%v payloads=%+v", whSigOK, whPayloads)
	}
	whPayloads = nil
	whMu.Unlock()

	// Preview cron endpoint.
	code, body = apiDo(t, api.URL, http.MethodPost, "/v1/schedules/preview-cron", "alice", CronPreviewRequest{CronExpr: "*/30 * * * *"})
	if code != http.StatusOK {
		t.Fatalf("preview-cron status=%d body=%s", code, body)
	}
	var previewResp CronPreviewResponse
	_ = json.Unmarshal(body, &previewResp)
	if !previewResp.Valid || len(previewResp.NextRuns) != 5 {
		t.Fatalf("unexpected preview-cron response: %+v", previewResp)
	}

	// Create subscription + schedule with alert thresholds.
	sub, err := env.ctrl.CreateSubscription(ctx, "alice", SubscriptionInput{
		Name:       "Prod Sub",
		SourceKind: SubSourceNativeYAML,
		Source:     multiNodeYAMLInput().Value,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Non-admin cannot target arbitrary TelegramChatID (someone else's DM or a group chat).
	for _, badChat := range []int64{99999999, -10099999} {
		if code, _ := apiDo(t, api.URL, http.MethodPost, "/v1/schedules", "alice", ScheduleInput{
			SubscriptionID: sub.ID,
			Name:           "Spoofed Chat",
			CronExpr:       "*/30 * * * *",
			Backends:       []string{"b1"},
			Items:          []string{engine.ItemTCPPing},
			AlertConfig: AlertConfig{
				Enabled:        true,
				NotifyTelegram: true,
				TelegramChatID: badChat,
			},
		}); code != http.StatusForbidden {
			t.Fatalf("spoofed telegram_chat_id=%d status=%d, want 403", badChat, code)
		}
	}
	// Unbound user bob cannot specify any non-zero TelegramChatID.
	bobSub, err := env.ctrl.CreateSubscription(ctx, "bob", SubscriptionInput{
		Name:       "Bob Sub",
		SourceKind: SubSourceNativeYAML,
		Source:     multiNodeYAMLInput().Value,
	})
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := apiDo(t, api.URL, http.MethodPost, "/v1/schedules", "bob", ScheduleInput{
		SubscriptionID: bobSub.ID,
		Name:           "Bob Spoof",
		CronExpr:       "@hourly",
		Backends:       []string{"b1"},
		Items:          []string{engine.ItemTCPPing},
		AlertConfig: AlertConfig{
			Enabled:        true,
			NotifyTelegram: true,
			TelegramChatID: 12345678,
		},
	}); code != http.StatusForbidden {
		t.Fatalf("unbound user non-zero telegram_chat_id status=%d, want 403", code)
	}

	code, body = apiDo(t, api.URL, http.MethodPost, "/v1/schedules", "alice", ScheduleInput{
		SubscriptionID: sub.ID,
		Name:           "Half-Hourly Check",
		CronExpr:       "*/30 * * * *",
		Backends:       []string{"b1"},
		Items:          []string{engine.ItemTCPPing, engine.ServiceNetflix},
		AlertConfig: AlertConfig{
			Enabled:          true,
			MinPassRate:      80,
			AlertOnAllFailed: true,
			MaxMinLatencyMS:  200,
			RequiredUnlocks:  []string{engine.ServiceNetflix},
			NotifyTelegram:   true,
			NotifyWebhook:    true,
			TelegramChatID:   12345678,
		},
	})
	if code != http.StatusCreated {
		t.Fatalf("create schedule status=%d body=%s", code, body)
	}
	var sched Schedule
	_ = json.Unmarshal(body, &sched)
	// Defense in depth: resolveScheduleTelegramChat rejects tampered unauthorized chat IDs even if present in DB.
	tampered := sched
	tampered.AlertConfig.TelegramChatID = 99999999
	if got := env.ctrl.resolveScheduleTelegramChat(ctx, tampered); got != 0 {
		t.Fatalf("resolveScheduleTelegramChat allowed tampered chat_id=%d, want 0", got)
	}

	// Startup forward-alignment: push next_run_at 3 hours into the past and verify align skips backlog storm.
	past := now.Add(-3 * time.Hour)
	if _, err := env.ctrl.store.db.ExecContext(ctx, "UPDATE schedules SET next_run_at=? WHERE id=?", past.UnixNano(), sched.ID); err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.alignOverdueSchedules(ctx, now); err != nil {
		t.Fatal(err)
	}
	triggered, err := env.ctrl.RunDueSchedules(ctx, now)
	if err != nil || triggered != 0 {
		t.Fatalf("expected 0 backlog runs after forward-alignment, got %d err=%v", triggered, err)
	}

	// Advance clock to next trigger (12:30) and run due schedule.
	now = time.Date(2026, 12, 22, 12, 30, 0, 0, time.Local)
	triggered, err = env.ctrl.RunDueSchedules(ctx, now)
	if err != nil || triggered != 1 {
		t.Fatalf("expected 1 due schedule run at 12:30, got %d err=%v", triggered, err)
	}
	reloaded, err := env.ctrl.loadSchedule(ctx, sched.ID)
	if err != nil || reloaded.LastTaskID == "" {
		t.Fatalf("expected schedule last_task_id set, got %+v err=%v", reloaded, err)
	}
	taskRec, err := env.ctrl.store.loadTask(reloaded.LastTaskID)
	if err != nil {
		t.Fatal(err)
	}
	// Complete task with 1/3 healthy (33.3% < 80%), min latency 350ms (> 200ms), and Netflix restricted -> triggers alert!
	_, err = env.ctrl.ApplyReceipt(ctx, Receipt{
		TaskID:    taskRec.Task.ID,
		BackendID: "b1",
		Attempt:   1,
		Final:     true,
		Measurements: []model.Measurement{
			{NodeID: taskRec.Nodes[0].InstanceID, BackendID: "b1", ItemID: engine.ItemTCPPing, Kind: model.MetricLatency, Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 350},
			{NodeID: taskRec.Nodes[0].InstanceID, BackendID: "b1", ItemID: engine.ServiceNetflix, Kind: model.MetricService, Status: model.StatusRestricted},
			{NodeID: taskRec.Nodes[1].InstanceID, BackendID: "b1", ItemID: engine.ItemTCPPing, Kind: model.MetricLatency, Unit: model.UnitMillisecond, Status: model.StatusTimeout},
			{NodeID: taskRec.Nodes[1].InstanceID, BackendID: "b1", ItemID: engine.ServiceNetflix, Kind: model.MetricService, Status: model.StatusFailed},
			{NodeID: taskRec.Nodes[2].InstanceID, BackendID: "b1", ItemID: engine.ItemTCPPing, Kind: model.MetricLatency, Unit: model.UnitMillisecond, Status: model.StatusTimeout},
			{NodeID: taskRec.Nodes[2].InstanceID, BackendID: "b1", ItemID: engine.ServiceNetflix, Kind: model.MetricService, Status: model.StatusFailed},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Verify both Telegram and signed Webhook received the anomaly alert.
	if tgMock.count() != 1 {
		t.Fatalf("expected 1 Telegram alert, got %d", tgMock.count())
	}
	chatID, tgText := tgMock.last()
	if chatID != 12345678 || !strings.Contains(tgText, "可用率") || !strings.Contains(tgText, "最低延迟") || !strings.Contains(tgText, "service.netflix") || !strings.Contains(tgText, "https://shione.example.com/#task/"+taskRec.Task.ID) {
		t.Fatalf("unexpected Telegram alert chatID=%d text=%q", chatID, tgText)
	}
	whMu.Lock()
	if !whSigOK || len(whPayloads) != 1 || whPayloads[0].Event != "schedule.alert" || len(whPayloads[0].Reasons) != 3 {
		whMu.Unlock()
		t.Fatalf("unexpected Webhook alert: sigOK=%v payloads=%+v", whSigOK, whPayloads)
	}
	whMu.Unlock()

	// Consecutive failure circuit breaker (MaxConsecutiveFailures = 2).
	for attempt := 1; attempt <= 2; attempt++ {
		now = now.Add(30 * time.Minute)
		triggered, err = env.ctrl.RunDueSchedules(ctx, now)
		if err != nil || triggered != 1 {
			t.Fatalf("attempt %d RunDueSchedules = %d err=%v", attempt, triggered, err)
		}
		scCur, _ := env.ctrl.loadSchedule(ctx, sched.ID)
		_, err = env.ctrl.ApplyReceipt(ctx, Receipt{
			TaskID:    scCur.LastTaskID,
			BackendID: "b1",
			Attempt:   1,
			Final:     true,
			Failure:   &model.Failure{Code: "backend_error", Owner: model.OwnerBackend, Message: "simulated failure"},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	pausedSched, err := env.ctrl.loadSchedule(ctx, sched.ID)
	if err != nil {
		t.Fatal(err)
	}
	if pausedSched.Enabled || pausedSched.ConsecutiveFailures != 2 || pausedSched.PausedReason == "" {
		t.Fatalf("expected schedule auto-paused after 2 consecutive failures: %+v", pausedSched)
	}

	// Toggle re-enables and clears paused_reason + consecutive_failures.
	code, body = apiDo(t, api.URL, http.MethodPost, "/v1/schedules/"+sched.ID+"/toggle", "alice", map[string]bool{"enabled": true})
	if code != http.StatusOK {
		t.Fatalf("toggle re-enable status=%d body=%s", code, body)
	}
	var resumed Schedule
	_ = json.Unmarshal(body, &resumed)
	if !resumed.Enabled || resumed.ConsecutiveFailures != 0 || resumed.PausedReason != "" {
		t.Fatalf("expected resumed schedule reset: %+v", resumed)
	}

	// Quota exhaustion immediately trips circuit breaker.
	if err := env.ctrl.SetPersonalLimits(ctx, "root", "alice", GroupLimits{Tasks: 0, UploadBytes: -1, DownloadBytes: -1}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(30 * time.Minute)
	triggered, err = env.ctrl.RunDueSchedules(ctx, now)
	if err != nil || triggered != 0 {
		t.Fatalf("expected 0 triggered when quota exhausted, got %d err=%v", triggered, err)
	}
	quotaPaused, err := env.ctrl.loadSchedule(ctx, sched.ID)
	if err != nil {
		t.Fatal(err)
	}
	if quotaPaused.Enabled || !strings.Contains(quotaPaused.PausedReason, "额度") {
		t.Fatalf("expected immediate quota circuit breaker pause: %+v", quotaPaused)
	}

	// Group schedule runs safely via persisted group_grants even if Bot membership verifier goes offline.
	env.ctrl.SetGroupMemberVerifier(func(ctx context.Context, groupID, telegramID string) (GroupMembership, error) {
		if telegramID == "910" {
			return GroupMembership{Member: true, Admin: true}, nil
		}
		return GroupMembership{}, nil
	})
	if _, err := env.ctrl.AllocateGroup(ctx, "root", GroupAllocation{
		ID: "-10099", Name: "SchedGroup", Enabled: true, Backends: []string{"b1"}, Limits: GroupLimits{-1, -1, -1},
	}); err != nil {
		t.Fatal(err)
	}
	gSub, err := env.ctrl.CreateSubscription(ctx, "910", SubscriptionInput{
		GroupID: "-10099", Name: "Group Sub", SourceKind: SubSourceNativeYAML, Source: multiNodeYAMLInput().Value,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Group admin cannot target another group or another user's Telegram chat ID.
	for _, badGroupChat := range []int64{-10088, 12345678} {
		if _, err := env.ctrl.CreateSchedule(ctx, "910", ScheduleInput{
			SubscriptionID: gSub.ID,
			Name:           "Spoofed Group Alert",
			CronExpr:       "@hourly",
			Backends:       []string{"b1"},
			Items:          []string{engine.ItemTCPPing},
			AlertConfig: AlertConfig{
				Enabled:        true,
				NotifyTelegram: true,
				TelegramChatID: badGroupChat,
			},
		}); !IsCode(err, CodeForbidden) {
			t.Fatalf("group admin spoofed chat_id=%d err=%v, want forbidden", badGroupChat, err)
		}
	}
	gSched, err := env.ctrl.CreateSchedule(ctx, "910", ScheduleInput{
		SubscriptionID: gSub.ID,
		Name:           "Group Hourly",
		CronExpr:       "@hourly",
		Backends:       []string{"b1"},
		Items:          []string{engine.ItemTCPPing},
		AlertConfig: AlertConfig{
			Enabled:        true,
			NotifyTelegram: true,
			TelegramChatID: -10099,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := env.ctrl.resolveScheduleTelegramChat(ctx, gSched); got != -10099 {
		t.Fatalf("group schedule chat_id = %d, want -10099", got)
	}
	// Group admin can also target their own bound Telegram ID.
	gSchedSelf, err := env.ctrl.UpdateSchedule(ctx, "910", gSched.ID, ScheduleInput{
		SubscriptionID: gSub.ID,
		Name:           "Group Hourly",
		CronExpr:       "@hourly",
		Backends:       []string{"b1"},
		Items:          []string{engine.ItemTCPPing},
		AlertConfig: AlertConfig{
			Enabled:        true,
			NotifyTelegram: true,
			TelegramChatID: 910,
		},
	})
	if err != nil {
		t.Fatalf("group admin targeting own TG ID failed: %v", err)
	}
	if got := env.ctrl.resolveScheduleTelegramChat(ctx, gSchedSelf); got != 910 {
		t.Fatalf("group schedule self chat_id = %d, want 910", got)
	}
	// Simulate Telegram Bot going offline (nil verifier).
	env.ctrl.SetGroupMemberVerifier(nil)
	now = now.Add(2 * time.Hour)
	triggered, err = env.ctrl.RunDueSchedules(ctx, now)
	if err != nil || triggered != 1 {
		t.Fatalf("expected group schedule to run with persisted grant when Bot offline, got %d err=%v", triggered, err)
	}
	gSchedAfter, err := env.ctrl.loadSchedule(ctx, gSched.ID)
	if err != nil || gSchedAfter.LastTaskID == "" {
		t.Fatalf("expected group schedule task created: %+v err=%v", gSchedAfter, err)
	}
}

func TestRetestWithNodeIDsSubsetAndPermissions(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice", "bob")
	env.registerBackend("b1", model.BackendOnline)

	st, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input:    multiNodeYAMLInput(),
		Items:    []string{engine.ItemTCPPing},
		Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	origRec, err := env.ctrl.store.loadTask(st.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if len(origRec.Nodes) != 3 {
		t.Fatalf("expected 3 nodes, got %d", len(origRec.Nodes))
	}
	// Complete original task with node 0 OK, node 1 failed, node 2 failed.
	_, err = env.ctrl.ApplyReceipt(ctx, Receipt{
		TaskID:    st.TaskID,
		BackendID: "b1",
		Attempt:   1,
		Final:     true,
		Measurements: []model.Measurement{
			{NodeID: origRec.Nodes[0].InstanceID, BackendID: "b1", ItemID: engine.ItemTCPPing, Status: model.StatusSuccess, HasValue: true, Value: 30},
			{NodeID: origRec.Nodes[1].InstanceID, BackendID: "b1", ItemID: engine.ItemTCPPing, Status: model.StatusTimeout},
			{NodeID: origRec.Nodes[2].InstanceID, BackendID: "b1", ItemID: engine.ItemTCPPing, Status: model.StatusFailed},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	api := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer api.Close()

	// Non-initiator cannot retest selected nodes.
	if code, _ := apiDo(t, api.URL, http.MethodPost, "/v1/tasks/"+st.TaskID+"/retest", "bob", RetestRequest{
		NodeIDs: []string{origRec.Nodes[0].InstanceID},
	}); code != http.StatusForbidden {
		t.Fatalf("bob retest node_ids status=%d, want 403", code)
	}

	// Initiator retests an explicit arbitrary subset [node0, node2] (preserving order).
	code, body := apiDo(t, api.URL, http.MethodPost, "/v1/tasks/"+st.TaskID+"/retest", "alice", RetestRequest{
		NodeIDs: []string{origRec.Nodes[2].InstanceID, origRec.Nodes[0].InstanceID, origRec.Nodes[0].InstanceID},
	})
	if code != http.StatusCreated {
		t.Fatalf("alice retest subset status=%d body=%s", code, body)
	}
	var subsetSt model.TaskStatus
	_ = json.Unmarshal(body, &subsetSt)
	subsetRec, err := env.ctrl.store.loadTask(subsetSt.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if len(subsetRec.Nodes) != 2 || subsetRec.Nodes[0].Name != "Node-HK-01" || subsetRec.Nodes[1].Name != "Node-US-03" {
		t.Fatalf("unexpected subset nodes: %+v", subsetRec.Nodes)
	}

	// Combining NodeIDs + FailedOnly intersects both sets -> only node2.
	code, body = apiDo(t, api.URL, http.MethodPost, "/v1/tasks/"+st.TaskID+"/retest", "alice", RetestRequest{
		FailedOnly: true,
		NodeIDs:    []string{origRec.Nodes[0].InstanceID, origRec.Nodes[2].InstanceID},
	})
	if code != http.StatusCreated {
		t.Fatalf("alice retest subset+failed_only status=%d body=%s", code, body)
	}
	var interSt model.TaskStatus
	_ = json.Unmarshal(body, &interSt)
	interRec, err := env.ctrl.store.loadTask(interSt.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if len(interRec.Nodes) != 1 || interRec.Nodes[0].Name != "Node-US-03" {
		t.Fatalf("unexpected intersected subset nodes: %+v", interRec.Nodes)
	}

	// Unknown node IDs return 400 Invalid.
	if code, _ := apiDo(t, api.URL, http.MethodPost, "/v1/tasks/"+st.TaskID+"/retest", "alice", RetestRequest{
		NodeIDs: []string{"no-such-node"},
	}); code != http.StatusBadRequest {
		t.Fatalf("unknown node_ids status=%d, want 400", code)
	}

	// Backwards compatibility: FailedOnly without NodeIDs retests both failed nodes (node1 & node2).
	code, body = apiDo(t, api.URL, http.MethodPost, "/v1/tasks/"+st.TaskID+"/retest", "alice", RetestRequest{
		FailedOnly: true,
	})
	if code != http.StatusCreated {
		t.Fatalf("failed_only retest status=%d body=%s", code, body)
	}
	var failSt model.TaskStatus
	_ = json.Unmarshal(body, &failSt)
	failRec, err := env.ctrl.store.loadTask(failSt.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if len(failRec.Nodes) != 2 || failRec.Nodes[0].Name != "Node-JP-02" || failRec.Nodes[1].Name != "Node-US-03" {
		t.Fatalf("unexpected failed_only nodes: %+v", failRec.Nodes)
	}
}

func TestScheduleRunNowEditDeleteCancelAndGroupGovernance(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 22, 15, 0, 0, 0, time.Local)
	env := newTestEnvWith(t, func(cfg *Config) {
		cfg.AutoDispatch = false
		cfg.Now = func() time.Time { return now }
	})
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)

	api := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer api.Close()

	// Verify notification secret preserve vs clear semantics.
	code, _ := apiDo(t, api.URL, http.MethodPut, "/v1/admin/settings/notifications", "root", NotificationSettings{
		SchedulesEnabled:       true,
		MinCronIntervalMinutes: 15,
		MaxSchedulesPerUser:    5,
		MaxSchedulesPerGroup:   5,
		MaxConsecutiveFailures: 3,
		TelegramEnabled:        true,
		WebhookEnabled:         true,
		WebhookURL:             "https://hooks.example.com/v1/abc",
		WebhookSecret:          "top-secret-123",
	})
	if code != http.StatusOK {
		t.Fatalf("save notifications status=%d", code)
	}
	code, body := apiDo(t, api.URL, http.MethodPut, "/v1/admin/settings/notifications", "root", NotificationSettings{
		SchedulesEnabled:       true,
		MinCronIntervalMinutes: 15,
		MaxSchedulesPerUser:    5,
		MaxSchedulesPerGroup:   5,
		MaxConsecutiveFailures: 3,
		TelegramEnabled:        true,
		WebhookEnabled:         true,
		ClearWebhookSecret:     true,
	})
	if code != http.StatusOK {
		t.Fatalf("update notifications clear secret status=%d body=%s", code, body)
	}
	var nv NotificationSettingsView
	_ = json.Unmarshal(body, &nv)
	if !nv.HasWebhookURL || nv.HasWebhookSecret {
		t.Fatalf("expected URL preserved and secret cleared: %+v", nv)
	}

	sub, err := env.ctrl.CreateSubscription(ctx, "alice", SubscriptionInput{
		Name:       "RunNow Sub",
		SourceKind: SubSourceNativeYAML,
		Source:     multiNodeYAMLInput().Value,
	})
	if err != nil {
		t.Fatal(err)
	}
	sc, err := env.ctrl.CreateSchedule(ctx, "alice", ScheduleInput{
		SubscriptionID: sub.ID,
		Name:           "Initial",
		CronExpr:       "@hourly",
		Backends:       []string{"b1"},
		Items:          []string{engine.ItemTCPPing},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Update schedule via PUT.
	code, body = apiDo(t, api.URL, http.MethodPut, "/v1/schedules/"+sc.ID, "alice", ScheduleInput{
		SubscriptionID: sub.ID,
		Name:           "Updated Name",
		CronExpr:       "*/30 * * * *",
		Backends:       []string{"b1"},
		Items:          []string{engine.ItemTCPPing},
	})
	if code != http.StatusOK {
		t.Fatalf("update schedule status=%d body=%s", code, body)
	}
	var updated Schedule
	_ = json.Unmarshal(body, &updated)
	if updated.Name != "Updated Name" || updated.CronExpr != "*/30 * * * *" {
		t.Fatalf("unexpected updated schedule: %+v", updated)
	}

	// Run-now triggers immediately and Cancel transitions last_status to canceled without tripping breaker.
	code, body = apiDo(t, api.URL, http.MethodPost, "/v1/schedules/"+sc.ID+"/run-now", "alice", nil)
	if code != http.StatusCreated {
		t.Fatalf("run-now status=%d body=%s", code, body)
	}
	var runSt model.TaskStatus
	_ = json.Unmarshal(body, &runSt)
	if _, err := env.ctrl.Cancel(ctx, "alice", runSt.TaskID); err != nil {
		t.Fatal(err)
	}
	afterCancel, err := env.ctrl.loadSchedule(ctx, sc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if afterCancel.LastStatus != string(model.TaskCanceled) || afterCancel.ConsecutiveFailures != 0 || !afterCancel.Enabled {
		t.Fatalf("unexpected schedule state after cancel: %+v", afterCancel)
	}

	// Delete schedule via DELETE preserves task.
	if code, _ := apiDo(t, api.URL, http.MethodDelete, "/v1/schedules/"+sc.ID, "alice", nil); code != http.StatusOK {
		t.Fatalf("delete schedule status=%d", code)
	}
	if _, err := env.ctrl.Status(ctx, "alice", runSt.TaskID); err != nil {
		t.Fatalf("task lost after schedule delete: %v", err)
	}

	// Group policy SchedulesEnabled=false blocks creating group schedules.
	env.ctrl.SetGroupMemberVerifier(func(ctx context.Context, groupID, telegramID string) (GroupMembership, error) {
		if telegramID == "920" {
			return GroupMembership{Member: true, Admin: true}, nil
		}
		return GroupMembership{}, nil
	})
	if _, err := env.ctrl.AllocateGroup(ctx, "root", GroupAllocation{
		ID: "-10092", Name: "GovGroup", Enabled: true, Backends: []string{"b1"}, Limits: GroupLimits{-1, -1, -1},
	}); err != nil {
		t.Fatal(err)
	}
	disabled := false
	g, err := env.ctrl.Group(ctx, "-10092")
	if err != nil {
		t.Fatal(err)
	}
	g.Policy.SchedulesEnabled = &disabled
	if _, err := env.ctrl.ConfigureGroup(ctx, "920", "-10092", g.Policy); err != nil {
		t.Fatal(err)
	}
	gSub, err := env.ctrl.CreateSubscription(ctx, "920", SubscriptionInput{
		GroupID: "-10092", Name: "Gov Sub", SourceKind: SubSourceNativeYAML, Source: multiNodeYAMLInput().Value,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.CreateSchedule(ctx, "920", ScheduleInput{
		SubscriptionID: gSub.ID,
		Name:           "Blocked Group Schedule",
		CronExpr:       "@hourly",
		Backends:       []string{"b1"},
		Items:          []string{engine.ItemTCPPing},
	}); !IsCode(err, CodeForbidden) {
		t.Fatalf("expected forbidden when group schedules disabled, got %v", err)
	}
}

func TestDraftConfirmSubscriptionIDAndTerminalHook(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 22, 16, 0, 0, 0, time.Local)
	env := newTestEnvWith(t, func(cfg *Config) {
		cfg.AutoDispatch = false
		cfg.Now = func() time.Time { return now }
	})
	env.setupUsers("alice", "bob")
	env.registerBackend("b1", model.BackendOnline)

	aliceSub, err := env.ctrl.CreateSubscription(ctx, "alice", SubscriptionInput{
		Name:       "Alice Draft Sub",
		SourceKind: SubSourceNativeYAML,
		Source:     multiNodeYAMLInput().Value,
	})
	if err != nil {
		t.Fatal(err)
	}
	bobSub, err := env.ctrl.CreateSubscription(ctx, "bob", SubscriptionInput{
		Name:       "Bob Draft Sub",
		SourceKind: SubSourceNativeYAML,
		Source:     multiNodeYAMLInput().Value,
	})
	if err != nil {
		t.Fatal(err)
	}

	preview, err := env.ctrl.Preview(ctx, "alice", PreviewRequest{
		Input:    multiNodeYAMLInput(),
		Backends: []string{"b1"},
		Items:    []string{engine.ItemTCPPing},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Cross-user subscription_id must be rejected on draft confirmation.
	if _, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		DraftID:        preview.DraftID,
		Revision:       preview.Revision,
		SubscriptionID: bobSub.ID,
	}); !IsCode(err, CodeForbidden) {
		t.Fatalf("cross-user subscription_id on draft confirm err=%v, want forbidden", err)
	}

	// Valid subscription_id is persisted on task and triggers health summary + trends on completion.
	st, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		DraftID:        preview.DraftID,
		Revision:       preview.Revision,
		SubscriptionID: aliceSub.ID,
	})
	if err != nil {
		t.Fatalf("draft confirm with subscription_id failed: %v", err)
	}
	rec, err := env.ctrl.store.loadTask(st.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if rec.SubscriptionID != aliceSub.ID {
		t.Fatalf("draft-confirmed task subscription_id = %q, want %q", rec.SubscriptionID, aliceSub.ID)
	}
	_, err = env.ctrl.ApplyReceipt(ctx, Receipt{
		TaskID:    st.TaskID,
		BackendID: "b1",
		Attempt:   1,
		Final:     true,
		Measurements: []model.Measurement{
			{NodeID: rec.Nodes[0].InstanceID, BackendID: "b1", ItemID: engine.ItemTCPPing, Kind: model.MetricLatency, Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 55},
			{NodeID: rec.Nodes[1].InstanceID, BackendID: "b1", ItemID: engine.ItemTCPPing, Kind: model.MetricLatency, Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 65},
			{NodeID: rec.Nodes[2].InstanceID, BackendID: "b1", ItemID: engine.ItemTCPPing, Kind: model.MetricLatency, Unit: model.UnitMillisecond, Status: model.StatusTimeout},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	subAfter, err := env.ctrl.GetSubscription(ctx, "alice", aliceSub.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if subAfter.LastTaskID != st.TaskID || subAfter.LastSummary == nil || subAfter.LastSummary.NodesHealthy != 2 || subAfter.LastSummary.MinLatencyMS != 55 {
		t.Fatalf("subscription summary not updated from draft-confirmed task: %+v", subAfter)
	}
	trends, err := env.ctrl.SubscriptionTrends(ctx, "alice", aliceSub.ID, "7d")
	if err != nil || len(trends.Points) != 1 || trends.Points[0].TaskID != st.TaskID {
		t.Fatalf("subscription trends not updated from draft-confirmed task: %+v err=%v", trends, err)
	}

	// Immediate terminal state during confirmWithVersions (legacy=true with 0 nodes) dispatches terminal observation.
	emptyPrev, err := env.ctrl.Preview(ctx, "alice", PreviewRequest{
		Input:    multiNodeYAMLInput(),
		Filter:   model.Filter{Include: []string{"NO-MATCH-ANY-NODE"}},
		Backends: []string{"b1"},
		Items:    []string{engine.ItemTCPPing},
	})
	if err != nil {
		t.Fatal(err)
	}
	stTerm, err := env.ctrl.confirmWithVersions(ctx, "alice", emptyPrev.DraftID, emptyPrev.Revision, true, false, nil, aliceSub.ID)
	if err != nil {
		t.Fatalf("legacy empty confirmWithVersions failed: %v", err)
	}
	if stTerm.State != model.TaskFailed {
		t.Fatalf("expected immediate TaskFailed, got %s", stTerm.State)
	}
	subAfterTerm, err := env.ctrl.GetSubscription(ctx, "alice", aliceSub.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if subAfterTerm.LastTaskID != stTerm.TaskID {
		t.Fatalf("immediate terminal draft confirm did not update subscription last_task_id: got %q, want %q", subAfterTerm.LastTaskID, stTerm.TaskID)
	}
}

func TestScheduleInheritsRuleParamsAndGovernanceFixes(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 22, 17, 0, 0, 0, time.Local)
	env := newTestEnvWith(t, func(cfg *Config) {
		cfg.AutoDispatch = false
		cfg.Now = func() time.Time { return now }
	})
	env.setupUsers("alice")
	b := env.registerBackend("b1", model.BackendOnline)
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "b1", Kind: model.BackendLocal, State: model.BackendOnline, Targets: b.Targets, MaxConcurrentNodes: 8,
	}); err != nil {
		t.Fatal(err)
	}
	rule, err := env.ctrl.SaveRule(ctx, "alice", RuleInput{
		Name:     "Custom Params Rule",
		Backends: []string{"b1"},
		Items:    []string{engine.ItemTCPPing},
		Params: &Params{
			SortBy:          model.SortDownloadDesc,
			Concurrency:     6,
			TimeoutSeconds:  18,
			DownloadSeconds: 8,
			BackendMode:     model.BackendModeSerial,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	sub, err := env.ctrl.CreateSubscription(ctx, "alice", SubscriptionInput{
		Name:       "Rule Param Sub",
		SourceKind: SubSourceNativeYAML,
		Source:     multiNodeYAMLInput().Value,
	})
	if err != nil {
		t.Fatal(err)
	}
	scInherit, err := env.ctrl.CreateSchedule(ctx, "alice", ScheduleInput{
		SubscriptionID: sub.ID,
		Name:           "Rule Inherit Schedule",
		CronExpr:       "@hourly",
		RuleID:         rule.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	stInherit, err := env.ctrl.RunScheduleNow(ctx, "alice", scInherit.ID)
	if err != nil {
		t.Fatal(err)
	}
	recInherit, err := env.ctrl.store.loadTask(stInherit.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if recInherit.Params.SortBy != model.SortDownloadDesc || recInherit.Params.Concurrency != 6 || recInherit.Params.TimeoutSeconds != 18 || recInherit.Params.DownloadSeconds != 8 || recInherit.Params.BackendMode != model.BackendModeSerial {
		t.Fatalf("schedule did not inherit rule.Params: got %+v", recInherit.Params)
	}

	// Explicit schedule Params override rule.Params.
	overrideParams := Params{TimeoutSeconds: 25, SortBy: model.SortLatencyAsc}
	scOverride, err := env.ctrl.CreateSchedule(ctx, "alice", ScheduleInput{
		SubscriptionID: sub.ID,
		Name:           "Rule Override Schedule",
		CronExpr:       "@hourly",
		RuleID:         rule.ID,
		Params:         &overrideParams,
	})
	if err != nil {
		t.Fatal(err)
	}
	stOverride, err := env.ctrl.RunScheduleNow(ctx, "alice", scOverride.ID)
	if err != nil {
		t.Fatal(err)
	}
	recOverride, err := env.ctrl.store.loadTask(stOverride.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if recOverride.Params.TimeoutSeconds != 25 || recOverride.Params.SortBy != model.SortLatencyAsc {
		t.Fatalf("explicit schedule params did not override rule.Params: got %+v", recOverride.Params)
	}

	// 2. Conditional UPDATE in RunScheduleNow / executeScheduledTick never overwrites an already-terminal last_status with pending.
	_, err = env.ctrl.ApplyReceipt(ctx, Receipt{
		TaskID:    stInherit.TaskID,
		BackendID: "b1",
		Attempt:   1,
		Final:     true,
		Measurements: []model.Measurement{
			{NodeID: recInherit.Nodes[0].InstanceID, BackendID: "b1", ItemID: engine.ItemTCPPing, Status: model.StatusSuccess, HasValue: true, Value: 20},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.store.db.ExecContext(ctx,
		`UPDATE schedules SET last_run_at=?, last_task_id=?, last_status=?, updated_at=?
		 WHERE id=? AND NOT (last_task_id=? AND last_status IN ('completed','partial','failed','canceled'))`,
		now.UnixNano(), stInherit.TaskID, string(model.TaskPending), now.UnixNano(), scInherit.ID, stInherit.TaskID,
	); err != nil {
		t.Fatal(err)
	}
	scAfterRace, err := env.ctrl.loadSchedule(ctx, scInherit.ID)
	if err != nil {
		t.Fatal(err)
	}
	if scAfterRace.LastStatus != string(model.TaskCompleted) {
		t.Fatalf("conditional update overwrote terminal status: got %q, want %q", scAfterRace.LastStatus, model.TaskCompleted)
	}

	// 3. RunScheduleNow rejects execution when instance-wide schedules_enabled is false.
	if _, err := env.ctrl.SaveNotificationSettings(ctx, "root", NotificationSettings{
		SchedulesEnabled:       false,
		MinCronIntervalMinutes: 15,
		MaxSchedulesPerUser:    5,
		MaxSchedulesPerGroup:   5,
		MaxConsecutiveFailures: 3,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.RunScheduleNow(ctx, "alice", scInherit.ID); !IsCode(err, CodeForbidden) {
		t.Fatalf("RunScheduleNow when instance schedules disabled err=%v, want forbidden", err)
	}
	// Re-enable instance-wide schedules.
	if _, err := env.ctrl.SaveNotificationSettings(ctx, "root", NotificationSettings{
		SchedulesEnabled:       true,
		MinCronIntervalMinutes: 15,
		MaxSchedulesPerUser:    5,
		MaxSchedulesPerGroup:   5,
		MaxConsecutiveFailures: 3,
	}); err != nil {
		t.Fatal(err)
	}

	// 4. Group schedule creator kicked while Bot is online must be rejected at admission without consuming quota,
	//    and RunScheduleNow respects group SchedulesEnabled=false.
	inGroup := true
	env.ctrl.SetGroupMemberVerifier(func(ctx context.Context, groupID, telegramID string) (GroupMembership, error) {
		if telegramID == "930" && inGroup {
			return GroupMembership{Member: true, Admin: true}, nil
		}
		return GroupMembership{Member: false, Admin: false}, nil
	})
	if _, err := env.ctrl.AllocateGroup(ctx, "root", GroupAllocation{
		ID: "-10093", Name: "KickGroup", Enabled: true, Backends: []string{"b1"}, Limits: GroupLimits{Tasks: 10, UploadBytes: -1, DownloadBytes: -1},
	}); err != nil {
		t.Fatal(err)
	}
	gSub, err := env.ctrl.CreateSubscription(ctx, "930", SubscriptionInput{
		GroupID: "-10093", Name: "Kick Sub", SourceKind: SubSourceNativeYAML, Source: multiNodeYAMLInput().Value,
	})
	if err != nil {
		t.Fatal(err)
	}
	gSched, err := env.ctrl.CreateSchedule(ctx, "930", ScheduleInput{
		SubscriptionID: gSub.ID,
		Name:           "Kick Group Sched",
		CronExpr:       "@hourly",
		Backends:       []string{"b1"},
		Items:          []string{engine.ItemTCPPing},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Disable group schedules_enabled -> RunScheduleNow returns 403 Forbidden.
	disabled := false
	g, err := env.ctrl.Group(ctx, "-10093")
	if err != nil {
		t.Fatal(err)
	}
	g.Policy.SchedulesEnabled = &disabled
	if _, err := env.ctrl.ConfigureGroup(ctx, "930", "-10093", g.Policy); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.RunScheduleNow(ctx, "930", gSched.ID); !IsCode(err, CodeForbidden) {
		t.Fatalf("RunScheduleNow when group schedules disabled err=%v, want forbidden", err)
	}
	// Re-enable group schedules_enabled.
	enabled := true
	g.Policy.SchedulesEnabled = &enabled
	if _, err := env.ctrl.ConfigureGroup(ctx, "930", "-10093", g.Policy); err != nil {
		t.Fatal(err)
	}

	// Disable personal schedules so RunDueSchedules below isolates gSched.
	off := false
	if _, err := env.ctrl.ToggleSchedule(ctx, "alice", scInherit.ID, &off); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.ToggleSchedule(ctx, "alice", scOverride.ID, &off); err != nil {
		t.Fatal(err)
	}

	// Creator removed from group while Bot is online -> scheduled tick must reject admission and consume 0 quota.
	inGroup = false
	now = now.Add(2 * time.Hour)
	triggered, err := env.ctrl.RunDueSchedules(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if triggered != 0 {
		t.Fatalf("expected 0 triggered when creator kicked from group while Bot online, got %d", triggered)
	}
	var groupTasks int
	if err := env.ctrl.store.db.QueryRow("SELECT count(*) FROM tasks WHERE group_id='-10093'").Scan(&groupTasks); err != nil || groupTasks != 0 {
		t.Fatalf("expected 0 tasks admitted (no wasted quota) for kicked creator, got %d err=%v", groupTasks, err)
	}
	reloadedG, err := env.ctrl.loadSchedule(ctx, gSched.ID)
	if err != nil {
		t.Fatal(err)
	}
	if reloadedG.ConsecutiveFailures != 1 || reloadedG.LastStatus != "failed" {
		t.Fatalf("expected failed tick recorded for kicked creator, got %+v", reloadedG)
	}
}

func TestGroupScheduleUpdateOwnershipAndTelegramChatConsistency(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 22, 18, 0, 0, 0, time.Local)
	env := newTestEnvWith(t, func(cfg *Config) {
		cfg.AutoDispatch = false
		cfg.Now = func() time.Time { return now }
	})
	env.registerBackend("b1", model.BackendOnline)

	// Create an additional instance admin with a bound Telegram ID ("777") who is NOT in group -10094,
	// while "root" remains an unbound instance admin.
	if _, err := env.ctrl.CreateUser(ctx, "root", UserInput{ID: "admin_tg", Role: RoleAdmin}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.store.db.ExecContext(ctx, "INSERT INTO telegram_bindings(telegram_id, user_id) VALUES(?, ?)", "777", "admin_tg"); err != nil {
		t.Fatal(err)
	}

	adminInGroup := false
	adminIsGroupAdmin := false
	env.ctrl.SetGroupMemberVerifier(func(ctx context.Context, groupID, telegramID string) (GroupMembership, error) {
		switch telegramID {
		case "940", "941":
			return GroupMembership{Member: true, Admin: true}, nil
		case "777":
			return GroupMembership{Member: adminInGroup, Admin: adminIsGroupAdmin}, nil
		default:
			return GroupMembership{}, nil
		}
	})

	if _, err := env.ctrl.AllocateGroup(ctx, "root", GroupAllocation{
		ID: "-10094", Name: "OwnerGroup", Enabled: true, Backends: []string{"b1"}, Limits: GroupLimits{-1, -1, -1},
	}); err != nil {
		t.Fatal(err)
	}
	gSub, err := env.ctrl.CreateSubscription(ctx, "940", SubscriptionInput{
		GroupID: "-10094", Name: "Owner Sub", SourceKind: SubSourceNativeYAML, Source: multiNodeYAMLInput().Value,
	})
	if err != nil {
		t.Fatal(err)
	}
	gSched, err := env.ctrl.CreateSchedule(ctx, "940", ScheduleInput{
		SubscriptionID: gSub.ID,
		Name:           "Initial Group Check",
		CronExpr:       "@hourly",
		Backends:       []string{"b1"},
		Items:          []string{engine.ItemTCPPing},
		AlertConfig: AlertConfig{
			Enabled:        true,
			NotifyTelegram: true,
			TelegramChatID: -10094,
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Instance admin WITH bound Telegram ("admin_tg" -> "777") who is NOT a member of -10094
	//    updates the schedule. Ownership MUST remain with "940" so RunDueSchedules succeeds.
	updatedByNonMemberAdmin, err := env.ctrl.UpdateSchedule(ctx, "admin_tg", gSched.ID, ScheduleInput{
		SubscriptionID: gSub.ID,
		Name:           "Edited By Non-Member Admin",
		CronExpr:       "@hourly",
		Backends:       []string{"b1"},
		Items:          []string{engine.ItemTCPPing},
		AlertConfig: AlertConfig{
			Enabled:        true,
			NotifyTelegram: true,
			TelegramChatID: 940, // original owner's DM remains valid because ownership stays with 940
		},
	})
	if err != nil {
		t.Fatalf("non-member instance admin update failed: %v", err)
	}
	if updatedByNonMemberAdmin.UserID != "940" {
		t.Fatalf("non-member instance admin overwrote user_id to %q, want %q", updatedByNonMemberAdmin.UserID, "940")
	}
	if got := env.ctrl.resolveScheduleTelegramChat(ctx, updatedByNonMemberAdmin); got != 940 {
		t.Fatalf("resolveScheduleTelegramChat = %d, want 940", got)
	}
	// RunDueSchedules must succeed cleanly without 403 or circuit-breaker failure.
	now = now.Add(2 * time.Hour)
	triggered, err := env.ctrl.RunDueSchedules(ctx, now)
	if err != nil || triggered != 1 {
		t.Fatalf("RunDueSchedules after non-member admin edit = %d err=%v, want 1", triggered, err)
	}
	reloaded, err := env.ctrl.loadSchedule(ctx, gSched.ID)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.LastTaskID == "" || reloaded.ConsecutiveFailures != 0 || !reloaded.Enabled {
		t.Fatalf("unexpected schedule state after RunDueSchedules: %+v", reloaded)
	}
	// Finish task so next RunDueSchedules won't skip due to active task.
	rec1, err := env.ctrl.store.loadTask(reloaded.LastTaskID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.ApplyReceipt(ctx, Receipt{
		TaskID:    rec1.Task.ID,
		BackendID: "b1",
		Attempt:   1,
		Final:     true,
		Measurements: []model.Measurement{
			{NodeID: rec1.Nodes[0].InstanceID, BackendID: "b1", ItemID: engine.ItemTCPPing, Status: model.StatusSuccess, HasValue: true, Value: 30},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// 2. Write-time vs delivery-time TelegramChatID consistency:
	//    When an unbound or non-member instance admin does NOT take ownership (sc.UserID stays "940"),
	//    setting an arbitrary TelegramChatID must be rejected at write time (rather than silently dropped at delivery).
	for _, editor := range []string{"root", "admin_tg"} {
		if _, err := env.ctrl.UpdateSchedule(ctx, editor, gSched.ID, ScheduleInput{
			SubscriptionID: gSub.ID,
			Name:           "Custom Chat Attempt",
			CronExpr:       "@hourly",
			Backends:       []string{"b1"},
			Items:          []string{engine.ItemTCPPing},
			AlertConfig: AlertConfig{
				Enabled:        true,
				NotifyTelegram: true,
				TelegramChatID: 555666777,
			},
		}); !IsCode(err, CodeForbidden) {
			t.Fatalf("editor=%s custom TelegramChatID while owner stays non-admin err=%v, want forbidden", editor, err)
		}
	}

	// 3. When group has ListedOnly=true and instance admin is a regular non-listed member,
	//    ownership still stays with "940" so scheduled execution does not fail ListedOnly policy.
	g, err := env.ctrl.Group(ctx, "-10094")
	if err != nil {
		t.Fatal(err)
	}
	g.Policy.ListedOnly = true
	if _, err := env.ctrl.ConfigureGroup(ctx, "940", "-10094", g.Policy); err != nil {
		t.Fatal(err)
	}
	adminInGroup = true
	adminIsGroupAdmin = false
	updatedListed, err := env.ctrl.UpdateSchedule(ctx, "admin_tg", gSched.ID, ScheduleInput{
		SubscriptionID: gSub.ID,
		Name:           "ListedOnly Non-Listed Member Admin Edit",
		CronExpr:       "@hourly",
		Backends:       []string{"b1"},
		Items:          []string{engine.ItemTCPPing},
		AlertConfig: AlertConfig{
			Enabled:        true,
			NotifyTelegram: true,
			TelegramChatID: -10094,
		},
	})
	if err != nil {
		t.Fatalf("update under ListedOnly failed: %v", err)
	}
	if updatedListed.UserID != "940" {
		t.Fatalf("non-listed regular member instance admin overwrote user_id to %q, want %q", updatedListed.UserID, "940")
	}

	// 4. When instance admin IS a verified group admin (eligible to execute in the group),
	//    ownership transfers to admin_tg, custom TelegramChatID is accepted at both write and delivery,
	//    and RunDueSchedules succeeds.
	adminIsGroupAdmin = true
	updatedByMemberAdmin, err := env.ctrl.UpdateSchedule(ctx, "admin_tg", gSched.ID, ScheduleInput{
		SubscriptionID: gSub.ID,
		Name:           "Edited By Group-Member Instance Admin",
		CronExpr:       "@hourly",
		Backends:       []string{"b1"},
		Items:          []string{engine.ItemTCPPing},
		AlertConfig: AlertConfig{
			Enabled:        true,
			NotifyTelegram: true,
			TelegramChatID: 555666777,
		},
	})
	if err != nil {
		t.Fatalf("member instance admin update failed: %v", err)
	}
	if updatedByMemberAdmin.UserID != "admin_tg" {
		t.Fatalf("member instance admin user_id = %q, want %q", updatedByMemberAdmin.UserID, "admin_tg")
	}
	if got := env.ctrl.resolveScheduleTelegramChat(ctx, updatedByMemberAdmin); got != 555666777 {
		t.Fatalf("resolveScheduleTelegramChat for admin owner = %d, want 555666777", got)
	}
	now = now.Add(2 * time.Hour)
	triggered, err = env.ctrl.RunDueSchedules(ctx, now)
	if err != nil || triggered != 1 {
		t.Fatalf("RunDueSchedules for member instance admin owner = %d err=%v, want 1", triggered, err)
	}
	reloaded2, err := env.ctrl.loadSchedule(ctx, gSched.ID)
	if err != nil {
		t.Fatal(err)
	}
	rec2, err := env.ctrl.store.loadTask(reloaded2.LastTaskID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.ApplyReceipt(ctx, Receipt{
		TaskID:    rec2.Task.ID,
		BackendID: "b1",
		Attempt:   1,
		Final:     true,
		Measurements: []model.Measurement{
			{NodeID: rec2.Nodes[0].InstanceID, BackendID: "b1", ItemID: engine.ItemTCPPing, Status: model.StatusSuccess, HasValue: true, Value: 30},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// 5. Another non-instance-admin group admin ("941") edits the schedule:
	//    ownership transfers to "941", own TelegramChatID is accepted, and RunDueSchedules succeeds.
	updatedByOtherGroupAdmin, err := env.ctrl.UpdateSchedule(ctx, "941", gSched.ID, ScheduleInput{
		SubscriptionID: gSub.ID,
		Name:           "Edited By Group Admin 941",
		CronExpr:       "@hourly",
		Backends:       []string{"b1"},
		Items:          []string{engine.ItemTCPPing},
		AlertConfig: AlertConfig{
			Enabled:        true,
			NotifyTelegram: true,
			TelegramChatID: 941,
		},
	})
	if err != nil {
		t.Fatalf("other group admin update failed: %v", err)
	}
	if updatedByOtherGroupAdmin.UserID != "941" {
		t.Fatalf("other group admin user_id = %q, want %q", updatedByOtherGroupAdmin.UserID, "941")
	}
	if got := env.ctrl.resolveScheduleTelegramChat(ctx, updatedByOtherGroupAdmin); got != 941 {
		t.Fatalf("resolveScheduleTelegramChat for 941 = %d, want 941", got)
	}
	now = now.Add(2 * time.Hour)
	triggered, err = env.ctrl.RunDueSchedules(ctx, now)
	if err != nil || triggered != 1 {
		t.Fatalf("RunDueSchedules for group admin 941 = %d err=%v, want 1", triggered, err)
	}
}

func TestProtectedGroupSubscriptionExportRetestAndAntiPollution(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 22, 18, 0, 0, 0, time.Local)
	env := newTestEnvWith(t, func(cfg *Config) {
		cfg.AutoDispatch = false
		cfg.Now = func() time.Time { return now }
	})
	env.setupUsers("alice")
	env.executors["b1"] = &diagExecutor{}
	env.registerBackend("b1", model.BackendOnline)

	// Enable exit diagnostics on b1 so we can also test the RetestWithOptions diagnostic branch.
	diagPolicy := diagnostics.Policy{
		Enabled: true, Entries: []string{"198.51.100.1"}, Probe: "b1", Target: "test",
		ExitAddress: "203.0.113.11", Family: 4, Protocol: "icmp", Rounds: 4, Hops: 8, MaxNodes: 5, Parallel: 1, Timeout: 6,
	}
	if err := env.ctrl.saveSettingJSON(ctx, "root", "diagnostic:b1", "settings.diagnostics", diagPolicy); err != nil {
		t.Fatal(err)
	}

	env.ctrl.SetGroupMemberVerifier(func(_ context.Context, groupID, tgID string) (GroupMembership, error) {
		if groupID != "-10095" {
			return GroupMembership{}, nil
		}
		switch tgID {
		case "950":
			return GroupMembership{Member: true, Admin: true}, nil
		case "951":
			return GroupMembership{Member: true, Admin: false}, nil
		default:
			return GroupMembership{}, nil
		}
	})
	if _, err := env.ctrl.AllocateGroup(ctx, "root", GroupAllocation{
		ID:       "-10095",
		Name:     "ProtectedSubGroup",
		Enabled:  true,
		Backends: []string{"b1"},
		Limits:   GroupLimits{-1, -1, -1},
	}); err != nil {
		t.Fatal(err)
	}

	// Group admin 950 creates a protected group subscription.
	gSub, err := env.ctrl.CreateSubscription(ctx, "950", SubscriptionInput{
		GroupID:    "-10095",
		Name:       "Protected Airport",
		SourceKind: SubSourceNativeYAML,
		Source:     multiNodeYAMLInput().Value,
	})
	if err != nil {
		t.Fatal(err)
	}

	api := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer api.Close()

	// 1. Non-admin member 951 runs the protected group subscription via POST /v1/subscriptions/{id}/run.
	code, body := apiDo(t, api.URL, http.MethodPost, "/v1/subscriptions/"+gSub.ID+"/run", "951", SubscriptionRunRequest{
		Backends: []string{"b1"},
		Items:    []string{engine.ItemTCPPing},
	})
	if code != http.StatusCreated {
		t.Fatalf("member run protected group subscription status=%d body=%s", code, body)
	}
	var memberRunSt model.TaskStatus
	if err := json.Unmarshal(body, &memberRunSt); err != nil {
		t.Fatal(err)
	}
	memberRec, err := env.ctrl.store.loadTask(memberRunSt.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if memberRec.SubscriptionID != gSub.ID || memberRec.GroupID != "-10095" {
		t.Fatalf("member task metadata = (sub=%q group=%q), want (sub=%q group=%q)", memberRec.SubscriptionID, memberRec.GroupID, gSub.ID, "-10095")
	}

	// Non-admin member must NOT have export permission on StatusView, Result, or helpers.
	memberView, err := env.ctrl.StatusView(ctx, "951", memberRunSt.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if memberView.CanExportNodes {
		t.Fatalf("expected CanExportNodes=false in StatusView for non-admin member running protected group subscription")
	}
	memberRes, err := env.ctrl.Result(ctx, "951", memberRunSt.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if memberRes.CanExportNodes || memberRes.DiagnosticParams != nil {
		t.Fatalf("expected CanExportNodes=false and nil DiagnosticParams in Result for non-admin member, got canExport=%v diagParams=%+v", memberRes.CanExportNodes, memberRes.DiagnosticParams)
	}
	if env.ctrl.canExportTaskNodes(ctx, "951", memberRec) || env.ctrl.canExportNodes(ctx, "951", memberRec, false) {
		t.Fatalf("expected canExportTaskNodes/canExportNodes=false for non-admin member on protected group subscription")
	}
	// Group admin viewing member's task (not initiator) must also see CanExportNodes=false.
	adminViewOfMember, err := env.ctrl.StatusView(ctx, "950", memberRunSt.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if adminViewOfMember.CanExportNodes {
		t.Fatalf("expected CanExportNodes=false for group admin viewing another member's task")
	}

	// 2. RetestWithOptions must preserve SubscriptionID and CanExportNodes=false across full, subset NodeIDs, and diagnostic paths.
	// 2a. Full retest via HTTP.
	code, body = apiDo(t, api.URL, http.MethodPost, "/v1/tasks/"+memberRunSt.TaskID+"/retest", "951", RetestRequest{})
	if code != http.StatusCreated {
		t.Fatalf("member full retest status=%d body=%s", code, body)
	}
	var fullRetestSt model.TaskStatus
	if err := json.Unmarshal(body, &fullRetestSt); err != nil {
		t.Fatal(err)
	}
	fullRetestRec, err := env.ctrl.store.loadTask(fullRetestSt.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if fullRetestRec.SubscriptionID != gSub.ID || fullRetestRec.GroupID != "-10095" {
		t.Fatalf("full retest dropped SubscriptionID: got (sub=%q group=%q), want (sub=%q group=%q)", fullRetestRec.SubscriptionID, fullRetestRec.GroupID, gSub.ID, "-10095")
	}
	if v, err := env.ctrl.StatusView(ctx, "951", fullRetestSt.TaskID); err != nil || v.CanExportNodes {
		t.Fatalf("full retest StatusView CanExportNodes=%v err=%v, want false", v.CanExportNodes, err)
	}
	if r, err := env.ctrl.Result(ctx, "951", fullRetestSt.TaskID); err != nil || r.CanExportNodes {
		t.Fatalf("full retest Result CanExportNodes=%v err=%v, want false", r.CanExportNodes, err)
	}

	// 2b. Subset NodeIDs retest via HTTP.
	code, body = apiDo(t, api.URL, http.MethodPost, "/v1/tasks/"+memberRunSt.TaskID+"/retest", "951", RetestRequest{
		NodeIDs: []string{memberRec.Nodes[0].InstanceID},
	})
	if code != http.StatusCreated {
		t.Fatalf("member NodeIDs retest status=%d body=%s", code, body)
	}
	var subsetRetestSt model.TaskStatus
	if err := json.Unmarshal(body, &subsetRetestSt); err != nil {
		t.Fatal(err)
	}
	subsetRetestRec, err := env.ctrl.store.loadTask(subsetRetestSt.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if subsetRetestRec.SubscriptionID != gSub.ID || len(subsetRetestRec.Nodes) != 1 {
		t.Fatalf("subset retest lost SubscriptionID or nodes: sub=%q nodes=%d", subsetRetestRec.SubscriptionID, len(subsetRetestRec.Nodes))
	}
	if v, err := env.ctrl.StatusView(ctx, "951", subsetRetestSt.TaskID); err != nil || v.CanExportNodes {
		t.Fatalf("subset retest StatusView CanExportNodes=%v err=%v, want false", v.CanExportNodes, err)
	}

	// 2c. Diagnostic retest via RetestWithOptions.
	cat, err := env.ctrl.Catalog(ctx, "951", "-10095", []string{"b1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(cat.Backends) == 0 || cat.Backends[0].Diagnostics == nil || cat.Backends[0].Diagnostics.Version == "" {
		t.Fatalf("expected diagnostic offer on b1 in group catalog, got %+v", cat.Backends)
	}
	diagRetestSt, err := env.ctrl.RetestWithOptions(ctx, "951", memberRunSt.TaskID, RetestRequest{
		Diagnostic:         diagnostics.Exit,
		NodeID:             memberRec.Nodes[0].InstanceID,
		DiagnosticVersions: map[string]string{"b1": cat.Backends[0].Diagnostics.Version},
	})
	if err != nil {
		t.Fatalf("member diagnostic retest failed: %v", err)
	}
	diagRetestRec, err := env.ctrl.store.loadTask(diagRetestSt.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if diagRetestRec.SubscriptionID != gSub.ID || diagRetestRec.GroupID != "-10095" {
		t.Fatalf("diagnostic retest dropped SubscriptionID: got (sub=%q group=%q), want (sub=%q group=%q)", diagRetestRec.SubscriptionID, diagRetestRec.GroupID, gSub.ID, "-10095")
	}
	if v, err := env.ctrl.StatusView(ctx, "951", diagRetestSt.TaskID); err != nil || v.CanExportNodes {
		t.Fatalf("diagnostic retest StatusView CanExportNodes=%v err=%v, want false", v.CanExportNodes, err)
	}
	if r, err := env.ctrl.Result(ctx, "951", diagRetestSt.TaskID); err != nil || r.CanExportNodes {
		t.Fatalf("diagnostic retest Result CanExportNodes=%v err=%v, want false", r.CanExportNodes, err)
	}

	// 3. Anti-pollution: non-admin member 951 must be forbidden (403) from attaching subscription_id
	//    via direct POST /v1/tasks or via draft confirmation.
	fakeInput := InputRequest{
		Kind:  model.InputNativeYAML,
		Value: "proxies:\n  - {name: Fake-Poison, type: ss, server: 192.0.2.99, port: 8388, cipher: aes-128-gcm, password: fake}\n",
	}
	code, body = apiDo(t, api.URL, http.MethodPost, "/v1/tasks", "951", SubmitRequest{
		GroupID:        "-10095",
		Input:          fakeInput,
		Backends:       []string{"b1"},
		Items:          []string{engine.ItemTCPPing},
		SubscriptionID: gSub.ID,
		Direct:         true,
	})
	if code != http.StatusForbidden {
		t.Fatalf("non-admin direct POST /v1/tasks with group subscription_id status=%d body=%s, want 403", code, body)
	}

	memberDraft, err := env.ctrl.Preview(ctx, "951", PreviewRequest{
		GroupID:  "-10095",
		Input:    fakeInput,
		Backends: []string{"b1"},
		Items:    []string{engine.ItemTCPPing},
	})
	if err != nil {
		t.Fatalf("member draft preview failed: %v", err)
	}
	code, body = apiDo(t, api.URL, http.MethodPost, "/v1/tasks", "951", SubmitRequest{
		DraftID:        memberDraft.DraftID,
		Revision:       memberDraft.Revision,
		SubscriptionID: gSub.ID,
	})
	if code != http.StatusForbidden {
		t.Fatalf("non-admin draft confirm POST /v1/tasks with group subscription_id status=%d body=%s, want 403", code, body)
	}
	// Verify subscription health summary and trends were not polluted.
	subCheck, err := env.ctrl.GetSubscription(ctx, "950", gSub.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if subCheck.LastTaskID != "" || subCheck.LastSummary != nil {
		t.Fatalf("protected group subscription was polluted: %+v", subCheck)
	}

	// 4. Allowed paths remain intact:
	// 4a. Group admin 950 running protected group subscription via /run, direct POST /v1/tasks,
	//     and draft confirm succeeds AND retains CanExportNodes=true (including after retest).
	code, body = apiDo(t, api.URL, http.MethodPost, "/v1/subscriptions/"+gSub.ID+"/run", "950", SubscriptionRunRequest{
		Backends: []string{"b1"},
		Items:    []string{engine.ItemTCPPing},
	})
	if code != http.StatusCreated {
		t.Fatalf("group admin run subscription status=%d body=%s", code, body)
	}
	var adminRunSt model.TaskStatus
	if err := json.Unmarshal(body, &adminRunSt); err != nil {
		t.Fatal(err)
	}
	if v, err := env.ctrl.StatusView(ctx, "950", adminRunSt.TaskID); err != nil || !v.CanExportNodes {
		t.Fatalf("group admin StatusView CanExportNodes=%v err=%v, want true", v.CanExportNodes, err)
	}
	if r, err := env.ctrl.Result(ctx, "950", adminRunSt.TaskID); err != nil || !r.CanExportNodes {
		t.Fatalf("group admin Result CanExportNodes=%v err=%v, want true", r.CanExportNodes, err)
	}
	adminRetestSt, err := env.ctrl.RetestWithOptions(ctx, "950", adminRunSt.TaskID, RetestRequest{})
	if err != nil {
		t.Fatalf("group admin retest failed: %v", err)
	}
	adminRetestRec, err := env.ctrl.store.loadTask(adminRetestSt.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if adminRetestRec.SubscriptionID != gSub.ID {
		t.Fatalf("group admin retest lost SubscriptionID: got %q, want %q", adminRetestRec.SubscriptionID, gSub.ID)
	}
	if v, err := env.ctrl.StatusView(ctx, "950", adminRetestSt.TaskID); err != nil || !v.CanExportNodes {
		t.Fatalf("group admin retest StatusView CanExportNodes=%v err=%v, want true", v.CanExportNodes, err)
	}

	code, body = apiDo(t, api.URL, http.MethodPost, "/v1/tasks", "950", SubmitRequest{
		GroupID:        "-10095",
		Input:          multiNodeYAMLInput(),
		Backends:       []string{"b1"},
		Items:          []string{engine.ItemTCPPing},
		SubscriptionID: gSub.ID,
		Direct:         true,
	})
	if code != http.StatusCreated {
		t.Fatalf("group admin direct POST /v1/tasks with group subscription_id status=%d body=%s", code, body)
	}
	adminDraft, err := env.ctrl.Preview(ctx, "950", PreviewRequest{
		GroupID:  "-10095",
		Input:    multiNodeYAMLInput(),
		Backends: []string{"b1"},
		Items:    []string{engine.ItemTCPPing},
	})
	if err != nil {
		t.Fatal(err)
	}
	code, body = apiDo(t, api.URL, http.MethodPost, "/v1/tasks", "950", SubmitRequest{
		DraftID:        adminDraft.DraftID,
		Revision:       adminDraft.Revision,
		SubscriptionID: gSub.ID,
	})
	if code != http.StatusCreated {
		t.Fatalf("group admin draft confirm with group subscription_id status=%d body=%s", code, body)
	}

	// 4b. Non-admin member 951 running an ad-hoc group task (SubscriptionID == "") still has CanExportNodes=true.
	code, body = apiDo(t, api.URL, http.MethodPost, "/v1/tasks", "951", SubmitRequest{
		GroupID:  "-10095",
		Input:    multiNodeYAMLInput(),
		Backends: []string{"b1"},
		Items:    []string{engine.ItemTCPPing},
		Direct:   true,
	})
	if code != http.StatusCreated {
		t.Fatalf("non-admin ad-hoc group task status=%d body=%s", code, body)
	}
	var adhocSt model.TaskStatus
	if err := json.Unmarshal(body, &adhocSt); err != nil {
		t.Fatal(err)
	}
	if v, err := env.ctrl.StatusView(ctx, "951", adhocSt.TaskID); err != nil || !v.CanExportNodes {
		t.Fatalf("non-admin ad-hoc group task StatusView CanExportNodes=%v err=%v, want true", v.CanExportNodes, err)
	}
	if r, err := env.ctrl.Result(ctx, "951", adhocSt.TaskID); err != nil || !r.CanExportNodes {
		t.Fatalf("non-admin ad-hoc group task Result CanExportNodes=%v err=%v, want true", r.CanExportNodes, err)
	}

	// 4c. Personal user running and retesting their own personal subscription preserves SubscriptionID & CanExportNodes=true.
	pSub, err := env.ctrl.CreateSubscription(ctx, "alice", SubscriptionInput{
		Name:       "Alice Personal",
		SourceKind: SubSourceNativeYAML,
		Source:     multiNodeYAMLInput().Value,
	})
	if err != nil {
		t.Fatal(err)
	}
	pRunSt, err := env.ctrl.RunSubscription(ctx, "alice", pSub.ID, SubscriptionRunRequest{
		Backends: []string{"b1"},
		Items:    []string{engine.ItemTCPPing},
	})
	if err != nil {
		t.Fatal(err)
	}
	if v, err := env.ctrl.StatusView(ctx, "alice", pRunSt.TaskID); err != nil || !v.CanExportNodes {
		t.Fatalf("personal sub StatusView CanExportNodes=%v err=%v, want true", v.CanExportNodes, err)
	}
	pRetestSt, err := env.ctrl.RetestWithOptions(ctx, "alice", pRunSt.TaskID, RetestRequest{})
	if err != nil {
		t.Fatal(err)
	}
	pRetestRec, err := env.ctrl.store.loadTask(pRetestSt.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if pRetestRec.SubscriptionID != pSub.ID {
		t.Fatalf("personal sub retest lost SubscriptionID: got %q, want %q", pRetestRec.SubscriptionID, pSub.ID)
	}
	if v, err := env.ctrl.StatusView(ctx, "alice", pRetestSt.TaskID); err != nil || !v.CanExportNodes {
		t.Fatalf("personal sub retest StatusView CanExportNodes=%v err=%v, want true", v.CanExportNodes, err)
	}
}


