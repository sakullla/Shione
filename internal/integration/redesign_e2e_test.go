package integration

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/telegram"
)

// TestGroupPrivacyInviteDMDirectLaunchAndMiniAppOneStepSubmit verifies both
// redesigned group privacy submission flows end-to-end:
//  1. Group /invite -> DM claim + raw YAML submission with RequireConfirm=false
//     launches immediately without a secondary confirmation card, sends a DM
//     "已开始测试" receipt, and updates the original group card in place.
//  2. Group /invite -> Mini App one-step HTTP POST /v1/telegram/invites/{id}/submit
//     carrying input directly (without a separate /preview step) atomically
//     validates, launches, completes, and serves results.
func TestGroupPrivacyInviteDMDirectLaunchAndMiniAppOneStepSubmit(t *testing.T) {
	ctx := context.Background()
	const token = "720:redesign-invite-token"
	const gid = "-100942"
	const sponsorID = 1401
	const dmGuestID = 1402
	const miniGuestID = 1403

	cards := make(chan topicCard, 64)
	var nextMsgID int64 = 100
	transport := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var result any = true
		switch path.Base(r.URL.Path) {
		case "getUpdates":
			select {
			case <-r.Context().Done():
				return
			case <-time.After(20 * time.Millisecond):
			}
			result = []any{}
		case "getChatMember":
			result = map[string]any{"status": "member"}
		case "getMe":
			result = map[string]any{"id": 55, "is_bot": true, "username": "redesign_bot"}
		case "sendMessage", "editMessageText":
			var card topicCard
			if err := json.NewDecoder(r.Body).Decode(&card); err != nil {
				t.Errorf("decode Bot message: %v", err)
				return
			}
			if card.ID == 0 {
				nextMsgID++
				card.ID = nextMsgID
			}
			cards <- card
			result = map[string]any{
				"message_id":        card.ID,
				"chat":              map[string]any{"id": card.Chat},
				"message_thread_id": card.Thread,
			}
		case "sendPhoto", "sendDocument":
			nextMsgID++
			result = map[string]any{"message_id": nextMsgID}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}))
	defer transport.Close()

	node, target := newTestSocks5(t), newTestTarget(t)
	app, err := Start(ctx, Config{
		Role:     RoleStandalone,
		DataDir:  t.TempDir(),
		Control:  Control{Listen: "127.0.0.1:0", Admins: []string{"root"}, AutoDispatch: boolPtr(true)},
		Backend:  Worker{ID: "local"},
		Targets:  latencyTargets(target),
		Telegram: Telegram{Token: token, Username: "redesign_bot", MiniAppName: "workbench", BaseURL: transport.URL, PollIntervalSeconds: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	limits := control.GroupLimits{Tasks: 5, DownloadBytes: -1, UploadBytes: -1}
	g, err := app.Controller().AllocateGroup(ctx, "root", control.GroupAllocation{
		ID: gid, Name: "Redesign Privacy Group", Enabled: true, Backends: []string{"local"}, Limits: limits,
	})
	if err != nil {
		t.Fatal(err)
	}
	g.Policy.PrivateDetails = true
	if _, err := app.Controller().ConfigureGroup(ctx, "root", gid, g.Policy); err != nil {
		t.Fatal(err)
	}

	groupChat := telegram.Chat{ID: -100942, Type: "supergroup", Title: "Redesign Privacy Group"}

	// --- Part A: DM private submission with RequireConfirm==false (no secondary confirmation) ---
	if err := app.Bot().HandleUpdate(ctx, telegram.Update{
		UpdateID: 1,
		Message: &telegram.Message{
			MessageID: 10, ThreadID: 31,
			From:    &telegram.User{ID: sponsorID, FirstName: "Sponsor"},
			ReplyTo: &telegram.Message{MessageID: 9, From: &telegram.User{ID: dmGuestID, FirstName: "DMGuest"}},
			Chat:    groupChat,
			Text:    "/invite",
		},
	}); err != nil {
		t.Fatal(err)
	}
	dmInviteCard := receiveTopicCard(t, cards, func(c topicCard) bool {
		return c.Chat == groupChat.ID && strings.Contains(c.Text, "测试邀请")
	})
	var dmInviteID string
	for _, row := range dmInviteCard.Keyboard.Rows {
		for _, btn := range row {
			u, _ := url.Parse(btn.URL)
			if u == nil {
				continue
			}
			if v := u.Query().Get("start"); strings.HasPrefix(v, "invite_") {
				dmInviteID = strings.TrimPrefix(v, "invite_")
			} else if v := u.Query().Get("startapp"); strings.HasPrefix(v, "invite_") && dmInviteID == "" {
				dmInviteID = strings.TrimPrefix(v, "invite_")
			}
		}
	}
	if dmInviteID == "" {
		t.Fatalf("missing invite deep link on DM invite card: %+v", dmInviteCard.Keyboard)
	}

	// Guest claims the invite in DM via /start invite_<id>.
	dmChat := telegram.Chat{ID: dmGuestID, Type: "private"}
	if err := app.Bot().HandleUpdate(ctx, telegram.Update{
		UpdateID: 2,
		Message: &telegram.Message{
			MessageID: 20,
			From:      &telegram.User{ID: dmGuestID, FirstName: "DMGuest"},
			Chat:      dmChat,
			Text:      "/start invite_" + dmInviteID,
		},
	}); err != nil {
		t.Fatal(err)
	}
	_ = receiveTopicCard(t, cards, func(c topicCard) bool { return c.Chat == dmGuestID })

	// Guest sends raw YAML in DM: RequireConfirm=false must start immediately without confirmation card.
	if err := app.Bot().HandleUpdate(ctx, telegram.Update{
		UpdateID: 3,
		Message: &telegram.Message{
			MessageID: 21,
			From:      &telegram.User{ID: dmGuestID, FirstName: "DMGuest"},
			Chat:      dmChat,
			Text:      workingOnlyYAML(node.Port()),
		},
	}); err != nil {
		t.Fatal(err)
	}
	dmReceipt := receiveTopicCard(t, cards, func(c topicCard) bool {
		return c.Chat == dmGuestID && strings.Contains(c.Text, "已开始测试")
	})
	if strings.Contains(dmReceipt.Text, "准备就绪") {
		t.Fatalf("DM private invite submission stopped on confirmation card: %q", dmReceipt.Text)
	}
	// Original group invite card updates in place with progress or terminal completion.
	_ = receiveTopicCard(t, cards, func(c topicCard) bool {
		return c.Chat == groupChat.ID && c.ID == dmInviteCard.ID && !strings.Contains(c.Text, "测试邀请")
	})
	waitFor(t, 10*time.Second, "DM privacy invite task completed", func() bool {
		tasks, err := app.Controller().ScopedTasks(ctx, fmt.Sprint(sponsorID), gid)
		if err != nil || len(tasks) < 1 {
			return false
		}
		return tasks[0].State == model.TaskCompleted
	})

	// --- Part B: Mini App one-step HTTP POST /v1/telegram/invites/{id}/submit with input ---
	if err := app.Bot().HandleUpdate(ctx, telegram.Update{
		UpdateID: 4,
		Message: &telegram.Message{
			MessageID: 30, ThreadID: 32,
			From:    &telegram.User{ID: sponsorID, FirstName: "Sponsor"},
			ReplyTo: &telegram.Message{MessageID: 29, From: &telegram.User{ID: miniGuestID, FirstName: "MiniGuest"}},
			Chat:    groupChat,
			Text:    "/invite",
		},
	}); err != nil {
		t.Fatal(err)
	}
	miniInviteCard := receiveTopicCard(t, cards, func(c topicCard) bool {
		return c.Chat == groupChat.ID && c.Thread == 32 && strings.Contains(c.Text, "测试邀请")
	})
	var startParam string
	for _, row := range miniInviteCard.Keyboard.Rows {
		for _, btn := range row {
			u, _ := url.Parse(btn.URL)
			if u != nil && u.Query().Has("startapp") {
				startParam = u.Query().Get("startapp")
			}
		}
	}
	if !strings.HasPrefix(startParam, "invite_") {
		t.Fatalf("missing startapp=invite_* on second invite card: %+v", miniInviteCard.Keyboard)
	}
	miniInviteID := strings.TrimPrefix(startParam, "invite_")

	values := url.Values{
		"auth_date":   {fmt.Sprint(time.Now().Unix())},
		"start_param": {startParam},
		"user":        {fmt.Sprintf(`{"id":%d,"first_name":"MiniGuest"}`, miniGuestID)},
	}
	signed := "auth_date=" + values.Get("auth_date") + "\nstart_param=" + startParam + "\nuser=" + values.Get("user")
	secret := hmac.New(sha256.New, []byte("WebAppData"))
	secret.Write([]byte(token))
	mac := hmac.New(sha256.New, secret.Sum(nil))
	mac.Write([]byte(signed))
	values.Set("hash", hex.EncodeToString(mac.Sum(nil)))

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 10 * time.Second}
	csrf := ""
	doJSON := func(method, route string, body, out any) int {
		t.Helper()
		var data io.Reader
		if body != nil {
			buf, e := json.Marshal(body)
			if e != nil {
				t.Fatal(e)
			}
			data = bytes.NewReader(buf)
		}
		req, e := http.NewRequest(method, app.ControlURL()+route, data)
		if e != nil {
			t.Fatal(e)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", app.ControlURL())
		req.Header.Set(control.CSRFHeader, csrf)
		res, e := client.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		defer res.Body.Close()
		if out != nil && res.StatusCode >= 200 && res.StatusCode < 300 {
			if e = json.NewDecoder(res.Body).Decode(out); e != nil {
				t.Fatal(e)
			}
		}
		return res.StatusCode
	}

	if code := doJSON("POST", "/v1/auth/mini-app", map[string]string{"init_data": values.Encode()}, nil); code != http.StatusOK {
		t.Fatalf("mini-app auth = %d", code)
	}
	var me struct {
		CSRF string `json:"csrf_token"`
	}
	if code := doJSON("GET", "/v1/auth/me", nil, &me); code != http.StatusOK || me.CSRF == "" {
		t.Fatalf("auth/me = %d csrf=%q", code, me.CSRF)
	}
	csrf = me.CSRF

	// Submit directly in one step with input (zero prior /preview call).
	var sub struct {
		State  string `json:"state"`
		TaskID string `json:"task_id"`
	}
	if code := doJSON("POST", "/v1/telegram/invites/"+miniInviteID+"/submit", map[string]any{
		"input": control.InputRequest{Kind: model.InputNativeYAML, Value: workingOnlyYAML(node.Port())},
	}, &sub); code != http.StatusOK || sub.State != "submitted" || sub.TaskID == "" {
		t.Fatalf("one-step invite submit = %d sub=%+v", code, sub)
	}

	waitFor(t, 10*time.Second, "one-step Mini App invite task completed", func() bool {
		var sv control.TaskStatusView
		return doJSON("GET", "/v1/telegram/invites/"+miniInviteID+"/task", nil, &sv) == http.StatusOK && sv.State == model.TaskCompleted
	})
	var res control.TaskResult
	if code := doJSON("GET", "/v1/telegram/invites/"+miniInviteID+"/result", nil, &res); code != http.StatusOK || len(res.NodeOrder) != 1 {
		t.Fatalf("GET one-step invite result = %d len=%d", code, len(res.NodeOrder))
	}
}

// TestEmbeddedWebBundleAndLegacyDBUpgradeEndToEnd verifies that:
//  1. A legacy schema v8 SQLite database (v0.7/v0.8 layout) upgrades cleanly on
//     startup under integration.Start while preserving accounts, backends, group
//     policies, and user preferences, and immediately runs new tests.
//  2. The embedded Web SPA served by the standalone binary satisfies strict CSP,
//     zero external CDN, Luminous Tide tokens, Mini App template injection, and
//     new consumer-grade UI bundle contracts.
func TestEmbeddedWebBundleAndLegacyDBUpgradeEndToEnd(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	node, target := newTestSocks5(t), newTestTarget(t)

	cfg := Config{
		Role:    RoleStandalone,
		DataDir: dataDir,
		Control: Control{
			Listen:       "127.0.0.1:0",
			Admins:       []string{"root"},
			AutoDispatch: boolPtr(true),
			APIAuth: APIAuth{
				Mode:   "bearer",
				Tokens: map[string]string{"root-token": "root", "alice-token": "alice"},
			},
		},
		Users:   []User{{ID: "alice", Grant: true}},
		Targets: latencyTargets(target),
	}

	// Phase 1: Initialize DB with legacy 4-threshold user/instance report preferences
	// and a legacy group allocation (no report_prefs), then close.
	firstApp, err := Start(ctx, cfg)
	if err != nil {
		t.Fatalf("first start: %v", err)
	}
	if _, err := firstApp.Controller().SaveReportDefaults(ctx, "root", model.ReportPreferences{
		Theme:             model.ReportThemePaper,
		Style:             model.ReportStyleModern,
		ColorPreset:       model.ColorPresetDefault,
		LatencyThresholds: []int{60, 150, 300, 500},
		SpeedThresholds:   []float64{10, 50, 150, 500},
		Brand:             "LegacyInst",
	}); err != nil {
		t.Fatalf("save legacy report defaults: %v", err)
	}
	if _, err := firstApp.Controller().SaveUserPreferences(ctx, "alice", control.UserPreferences{
		DefaultItems:    []string{engine.ItemTCPPing},
		DefaultBackends: []string{firstApp.Config().Backend.ID},
		ReportPrefs: model.ReportPreferences{
			Theme:             model.ReportThemeDark,
			ColorPreset:       model.ColorPresetVivid,
			LatencyThresholds: []int{50, 120, 260, 450},
			SpeedThresholds:   []float64{8, 40, 160, 400},
		},
	}); err != nil {
		t.Fatalf("save prefs: %v", err)
	}
	if _, err := firstApp.Controller().AllocateGroup(ctx, "root", control.GroupAllocation{
		ID:       "-100777",
		Name:     "Legacy Upgraded Group",
		Enabled:  true,
		Backends: []string{firstApp.Config().Backend.ID},
		Limits:   control.GroupLimits{Tasks: 10, DownloadBytes: -1, UploadBytes: -1},
	}); err != nil {
		t.Fatalf("allocate group: %v", err)
	}
	if err := firstApp.Close(); err != nil {
		t.Fatalf("close first app: %v", err)
	}

	// Phase 2: Roll back SQLite schema to legacy v8 layout (no v9+ tables/history).
	dbPath := filepath.Join(dataDir, "tideecho.db")
	raw, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if _, err := raw.Exec(`DROP TABLE IF EXISTS task_resolvers;
DROP TABLE IF EXISTS task_backend_notices;
DELETE FROM migration_history WHERE version >= 9;
PRAGMA user_version = 8;`); err != nil {
		_ = raw.Close()
		t.Fatalf("downgrade fixture to v8: %v", err)
	}
	var preVer int
	if err := raw.QueryRow("PRAGMA user_version").Scan(&preVer); err != nil || preVer != 8 {
		_ = raw.Close()
		t.Fatalf("fixture user_version = %d err=%v, want 8", preVer, err)
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("close raw sqlite: %v", err)
	}

	// Phase 3: Restart full standalone app on the v8 DB -> must auto-upgrade cleanly.
	app, err := Start(ctx, cfg)
	if err != nil {
		t.Fatalf("restart on legacy v8 DB failed: %v", err)
	}
	defer app.Close()

	// Verify schema upgraded back to >= 10.
	checkDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("reopen sqlite: %v", err)
	}
	defer checkDB.Close()
	var postVer int
	if err := checkDB.QueryRow("PRAGMA user_version").Scan(&postVer); err != nil || postVer < 10 {
		t.Fatalf("upgraded user_version = %d err=%v, want >= 10", postVer, err)
	}

	// Verify preserved legacy 4-threshold user/instance preferences and legacy group (nil report_prefs) after DB upgrade.
	instDefaults, err := app.Controller().LoadStoredReportDefaults(ctx)
	if err != nil || instDefaults.Brand != "LegacyInst" || len(instDefaults.LatencyThresholds) != 4 || len(instDefaults.SpeedThresholds) != 4 {
		t.Fatalf("legacy report defaults lost after DB upgrade: %+v err=%v", instDefaults, err)
	}
	prefs, err := app.Controller().GetUserPreferences(ctx, "alice")
	if err != nil || len(prefs.DefaultItems) != 1 || prefs.DefaultItems[0] != engine.ItemTCPPing ||
		prefs.ReportPrefs.Theme != model.ReportThemeDark || len(prefs.ReportPrefs.LatencyThresholds) != 4 || len(prefs.ReportPrefs.SpeedThresholds) != 4 {
		t.Fatalf("user preferences lost after DB upgrade: %+v err=%v", prefs, err)
	}
	groups, err := app.Controller().Groups(ctx, "root")
	if err != nil || len(groups) != 1 || groups[0].ID != "-100777" || groups[0].Name != "Legacy Upgraded Group" || groups[0].Policy.ReportPrefs != nil {
		t.Fatalf("group allocation lost or mutated after DB upgrade: %+v err=%v", groups, err)
	}

	// Verify live embedded Web SPA bundle served by standalone binary.
	httpClient := &http.Client{Timeout: 10 * time.Second}
	fetch := func(route string) (int, http.Header, string) {
		t.Helper()
		resp, err := httpClient.Get(app.ControlURL() + route)
		if err != nil {
			t.Fatalf("GET %s: %v", route, err)
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read %s: %v", route, err)
		}
		return resp.StatusCode, resp.Header, string(b)
	}

	code, hdr, rootHTML := fetch("/")
	if code != http.StatusOK || strings.Contains(rootHTML, "telegram.org/js") {
		t.Fatalf("GET / unexpected: code=%d hasTG=%v", code, strings.Contains(rootHTML, "telegram.org/js"))
	}
	if csp := hdr.Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") || strings.Contains(csp, "telegram.org") {
		t.Fatalf("unexpected standalone CSP: %q", csp)
	}
	code, hdr, miniHTML := fetch("/mini-app")
	if code != http.StatusOK || !strings.Contains(miniHTML, "telegram.org/js") || !strings.Contains(hdr.Get("Content-Security-Policy"), "https://telegram.org") {
		t.Fatalf("GET /mini-app bridge/CSP unexpected: code=%d csp=%q", code, hdr.Get("Content-Security-Policy"))
	}
	code, _, themeBoot := fetch("/assets/theme-boot.js")
	if code != http.StatusOK || !strings.Contains(themeBoot, "#f8f9fb") || !strings.Contains(themeBoot, "#0b0d11") {
		t.Fatalf("theme-boot.js missing light and dark backgrounds: code=%d", code)
	}

	assetRe := regexp.MustCompile(`(?:src|href)="(/assets/[^"]+)"`)
	var combinedCSS, combinedJS strings.Builder
	for _, m := range assetRe.FindAllStringSubmatch(rootHTML, -1) {
		asset := m[1]
		ac, _, body := fetch(asset)
		if ac != http.StatusOK || body == "" {
			t.Fatalf("GET %s failed: code=%d len=%d", asset, ac, len(body))
		}
		for _, cdn := range []string{"fonts.googleapis.com", "cdn.jsdelivr.net", "unpkg.com", "cdnjs.cloudflare.com"} {
			if strings.Contains(body, cdn) {
				t.Fatalf("embedded asset %s references external CDN %q", asset, cdn)
			}
		}
		if strings.HasSuffix(asset, ".css") {
			combinedCSS.WriteString(body)
		} else if strings.HasSuffix(asset, ".js") && !strings.HasSuffix(asset, "theme-boot.js") {
			combinedJS.WriteString(body)
		}
	}
	for _, tok := range []string{"#f8f9fb", "#0b0d11", "#11141b", "#2563eb", "#38bdf8", "tabular-nums"} {
		if !strings.Contains(combinedCSS.String(), tok) {
			t.Fatalf("served CSS missing theme token %q", tok)
		}
	}
	for _, feat := range []string{"/v1/telegram/invites/", "返回测速", "平均延迟", "通过率", "latency_color", "speed_color", "scale_tiers", "实时视觉预览", "启用群独立外观"} {
		if !strings.Contains(combinedJS.String(), feat) {
			t.Fatalf("served JS missing expected feature %q", feat)
		}
	}

	// Verify upgraded instance immediately runs a direct test end-to-end and renders PNG using legacy 4-threshold prefs.
	var created model.TaskStatus
	if code := postJSON(t, httpClient, app.ControlURL()+"/v1/tasks", "alice-token", control.SubmitRequest{
		Direct: true,
		Input:  control.InputRequest{Kind: model.InputNativeYAML, Value: workingOnlyYAML(node.Port())},
		Items:  []string{engine.ItemTCPPing},
	}, &created); code != http.StatusCreated {
		t.Fatalf("direct submit on upgraded DB = %d", code)
	}
	var final model.TaskStatus
	waitFor(t, 20*time.Second, "upgraded DB task completion", func() bool {
		return getJSON(t, httpClient, app.ControlURL()+"/v1/tasks/"+created.TaskID, "alice-token", &final) == http.StatusOK && final.State.Terminal()
	})
	if final.State != model.TaskCompleted {
		t.Fatalf("upgraded DB task state = %s failure=%+v", final.State, final.Failure)
	}
	pngReq, err := http.NewRequest(http.MethodGet, app.ControlURL()+"/v1/tasks/"+created.TaskID+"/report.png?scale=1", nil)
	if err != nil {
		t.Fatal(err)
	}
	pngReq.Header.Set("Authorization", "Bearer alice-token")
	pngResp, err := httpClient.Do(pngReq)
	if err != nil {
		t.Fatalf("GET upgraded legacy-prefs report.png: %v", err)
	}
	pngBody, _ := io.ReadAll(pngResp.Body)
	_ = pngResp.Body.Close()
	if pngResp.StatusCode != http.StatusOK || !bytes.HasPrefix(pngBody, []byte{0x89, 'P', 'N', 'G'}) {
		t.Fatalf("upgraded legacy-prefs report.png failed: status=%d len=%d", pngResp.StatusCode, len(pngBody))
	}
}
