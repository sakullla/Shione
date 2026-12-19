package integration

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/telegram"
)

type topicCard struct {
	Chat     int64  `json:"chat_id"`
	Thread   int64  `json:"message_thread_id"`
	ID       int64  `json:"message_id"`
	Text     string `json:"text"`
	Keyboard struct {
		Rows [][]struct {
			Text, URL string
			Data      string `json:"callback_data"`
		} `json:"inline_keyboard"`
	} `json:"reply_markup"`
}

func receiveTopicCard(t *testing.T, cards <-chan topicCard, wanted func(topicCard) bool) topicCard {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case c := <-cards:
			if wanted(c) {
				return c
			}
		case <-deadline:
			t.Fatal("timed out waiting for group card")
		}
	}
}
func TestGroupMiniAppSubmissionUpdatesOriginalTopic(t *testing.T) {
	ctx := context.Background()
	const token = "719:synthetic-test-token"
	const gid = "-10041"
	const actor = 1201
	cards := make(chan topicCard, 32)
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
			result = map[string]any{"id": 44, "is_bot": true, "username": "fixture_bot"}
		case "sendMessage", "editMessageText":
			var card topicCard
			if err := json.NewDecoder(r.Body).Decode(&card); err != nil {
				t.Errorf("decode Bot message: %v", err)
				return
			}
			if card.ID == 0 {
				card.ID = 73
			}
			cards <- card
			result = map[string]any{"message_id": card.ID, "chat": map[string]any{"id": card.Chat}, "message_thread_id": card.Thread}
		}
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}))
	defer transport.Close()
	node, target := newTestSocks5(t), newTestTarget(t)
	app, err := Start(ctx, Config{Role: RoleStandalone, DataDir: t.TempDir(), Control: Control{Listen: "127.0.0.1:0", Admins: []string{"root"}}, Backend: Worker{ID: "local"}, Targets: latencyTargets(target), Telegram: Telegram{Token: token, Username: "fixture_bot", MiniAppName: "workbench", BaseURL: transport.URL, PollIntervalSeconds: 1}})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	limits := control.GroupLimits{Tasks: 1, DownloadBytes: 0, UploadBytes: 0}
	if _, err = app.Controller().AllocateGroup(ctx, "root", control.GroupAllocation{ID: gid, Name: "Fixture forum", Enabled: true, Backends: []string{"local"}, Limits: limits}); err != nil {
		t.Fatal(err)
	}
	user := &telegram.User{ID: actor}
	chat := telegram.Chat{ID: -10041, Type: "supergroup"}
	if err = app.Bot().HandleUpdate(ctx, telegram.Update{Message: &telegram.Message{From: user, Chat: chat, ThreadID: 17, Text: "/test@fixture_bot"}}); err != nil {
		t.Fatal(err)
	}
	menu := receiveTopicCard(t, cards, func(c topicCard) bool { return len(c.Keyboard.Rows) > 0 })
	if menu.Chat != chat.ID || menu.Thread != 17 {
		t.Fatalf("wrong topic: %+v", menu)
	}
	if !strings.Contains(menu.Text, "测试邀请") {
		t.Fatalf("bare /test@bot did not open unified group test/invite card: %+v", menu)
	}
	var start string
	for _, row := range menu.Keyboard.Rows {
		for _, button := range row {
			u, _ := url.Parse(button.URL)
			if u != nil && u.Query().Has("startapp") {
				start = u.Query().Get("startapp")
			}
		}
	}
	if !strings.HasPrefix(start, "invite_") {
		t.Fatalf("Mini App invite link missing on unified card: %+v", menu.Keyboard)
	}
	inviteID := strings.TrimPrefix(start, "invite_")

	values := url.Values{"auth_date": {fmt.Sprint(time.Now().Unix())}, "start_param": {start}, "user": {fmt.Sprintf(`{"id":%d}`, actor)}}
	signed := "auth_date=" + values.Get("auth_date") + "\nstart_param=" + start + "\nuser=" + values.Get("user")
	secret := hmac.New(sha256.New, []byte("WebAppData"))
	secret.Write([]byte(token))
	mac := hmac.New(sha256.New, secret.Sum(nil))
	mac.Write([]byte(signed))
	values.Set("hash", hex.EncodeToString(mac.Sum(nil)))
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 10 * time.Second}
	csrf := ""
	doRequest := func(method, route string, body, out any) (int, []byte) {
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
		req.Header.Set(control.CSRFHeader, csrf)
		res, e := client.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		defer res.Body.Close()
		raw, e := io.ReadAll(res.Body)
		if e != nil {
			t.Fatal(e)
		}
		if out != nil && res.StatusCode >= 200 && res.StatusCode < 300 {
			if e = json.Unmarshal(raw, out); e != nil {
				t.Fatal(e)
			}
		}
		return res.StatusCode, raw
	}
	request := func(method, route string, body, out any) {
		t.Helper()
		code, raw := doRequest(method, route, body, out)
		if code < 200 || code >= 300 {
			t.Fatalf("%s %s: %d %s", method, route, code, raw)
		}
	}
	request("POST", "/v1/auth/mini-app", map[string]string{"init_data": values.Encode()}, nil)
	var me struct {
		CSRF string `json:"csrf_token"`
	}
	request("GET", "/v1/auth/me", nil, &me)
	csrf = me.CSRF
	var invCtx struct {
		ID         string `json:"id"`
		GroupID    string `json:"group_id"`
		QuotaScope string `json:"quota_scope"`
		CanSubmit  bool   `json:"can_submit"`
	}
	request("GET", "/v1/telegram/invites/"+inviteID, nil, &invCtx)
	if invCtx.ID != inviteID || invCtx.GroupID != gid || invCtx.QuotaScope != "group" || !invCtx.CanSubmit {
		t.Fatalf("incorrect invite context %+v", invCtx)
	}
	var preview control.Preview
	request("POST", "/v1/telegram/invites/"+inviteID+"/preview", map[string]any{
		"items": []string{engine.ItemTCPPing},
		"input": control.InputRequest{Kind: model.InputNativeYAML, Value: workingOnlyYAML(node.Port())},
	}, &preview)
	if preview.DraftID == "" || preview.Filtered != 1 {
		t.Fatalf("unexpected invite preview %+v", preview)
	}
	var st struct {
		State  string `json:"state"`
		TaskID string `json:"task_id"`
	}
	confirm := map[string]any{"draft_id": preview.DraftID, "revision": preview.Revision}
	request("POST", "/v1/telegram/invites/"+inviteID+"/submit", confirm, &st)
	if st.State != "submitted" || st.TaskID == "" {
		t.Fatalf("unexpected invite submit %+v", st)
	}
	// Replay submission must not create a second task (returns 409 used or same task_id).
	var dup struct {
		Code   string `json:"code"`
		TaskID string `json:"task_id"`
	}
	dupCode, dupBody := doRequest("POST", "/v1/telegram/invites/"+inviteID+"/submit", confirm, &dup)
	if dupCode == http.StatusConflict {
		if !strings.Contains(string(dupBody), `"used"`) {
			t.Fatalf("unexpected replay conflict body: %s", dupBody)
		}
	} else if dupCode < 200 || dupCode >= 300 || dup.TaskID != st.TaskID {
		t.Fatalf("confirmation replay created another task or failed: status=%d body=%s", dupCode, dupBody)
	}
	waitFor(t, 10*time.Second, "group task completed", func() bool {
		s, e := app.Controller().Status(ctx, fmt.Sprint(actor), st.TaskID)
		return e == nil && s.State == model.TaskCompleted
	})
	card := receiveTopicCard(t, cards, func(c topicCard) bool { return c.ID == menu.ID && strings.Contains(c.Text, "成功 1") })
	if card.Chat != chat.ID || strings.Contains(card.Text, "socks5") || strings.Contains(card.Text, "127.0.0.1") {
		t.Fatalf("unexpected group summary: %+v", card)
	}
	var usage struct {
		Used control.GroupLimits `json:"used"`
	}
	request("GET", "/v1/usage?group_id="+gid, nil, &usage)
	if usage.Used.Tasks != 1 {
		t.Fatalf("group ledger %+v", usage)
	}
}

func TestGroupMiniAppGuestInviteEndToEnd(t *testing.T) {
	ctx := context.Background()
	const token = "719:synthetic-invite-token"
	const gid = "-10042"
	const sponsorID = 1201
	const guestID = 1302
	cards := make(chan topicCard, 32)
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
			result = map[string]any{"id": 44, "is_bot": true, "username": "fixture_bot"}
		case "sendMessage", "editMessageText":
			var card topicCard
			if err := json.NewDecoder(r.Body).Decode(&card); err != nil {
				t.Errorf("decode Bot message: %v", err)
				return
			}
			if card.ID == 0 {
				card.ID = 88
			}
			cards <- card
			result = map[string]any{"message_id": card.ID, "chat": map[string]any{"id": card.Chat}, "message_thread_id": card.Thread}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}))
	defer transport.Close()

	node, target := newTestSocks5(t), newTestTarget(t)
	app, err := Start(ctx, Config{
		Role:     RoleStandalone,
		DataDir:  t.TempDir(),
		Control:  Control{Listen: "127.0.0.1:0", Admins: []string{"root"}},
		Backend:  Worker{ID: "local"},
		Targets:  latencyTargets(target),
		Telegram: Telegram{Token: token, Username: "fixture_bot", MiniAppName: "workbench", BaseURL: transport.URL, PollIntervalSeconds: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	limits := control.GroupLimits{Tasks: 2, DownloadBytes: -1, UploadBytes: -1}
	g, err := app.Controller().AllocateGroup(ctx, "root", control.GroupAllocation{ID: gid, Name: "Private Invite Group", Enabled: true, Backends: []string{"local"}, Limits: limits})
	if err != nil {
		t.Fatal(err)
	}
	g.Policy.PrivateDetails = true
	g.Policy.ReportPrefs = &model.ReportPreferences{
		Theme:        model.ReportThemeDark,
		Style:        model.ReportStyleClassic,
		LatencyColor: model.MonoColorEmerald,
		SpeedColor:   model.MonoColorRose,
		ScaleTiers:   model.ScaleTiersFine,
	}
	if _, err := app.Controller().ConfigureGroup(ctx, "root", gid, g.Policy); err != nil {
		t.Fatal(err)
	}

	// Sponsor invites ungranted guest via targeted reply /invite.
	chat := telegram.Chat{ID: -10042, Type: "supergroup", Title: "Private Invite Group"}
	if err := app.Bot().HandleUpdate(ctx, telegram.Update{Message: &telegram.Message{
		MessageID: 10, ThreadID: 19,
		From:    &telegram.User{ID: sponsorID, FirstName: "Sponsor"},
		ReplyTo: &telegram.Message{MessageID: 9, From: &telegram.User{ID: guestID, FirstName: "Guest"}},
		Chat:    chat,
		Text:    "/invite",
	}}); err != nil {
		t.Fatal(err)
	}
	inviteCard := receiveTopicCard(t, cards, func(c topicCard) bool { return strings.Contains(c.Text, "测试邀请") })
	var startParam string
	for _, row := range inviteCard.Keyboard.Rows {
		for _, btn := range row {
			u, _ := url.Parse(btn.URL)
			if u != nil && u.Query().Has("startapp") {
				startParam = u.Query().Get("startapp")
			}
		}
	}
	if !strings.HasPrefix(startParam, "invite_") {
		t.Fatalf("missing startapp=invite_* button on invite card: %+v", inviteCard.Keyboard)
	}
	inviteID := strings.TrimPrefix(startParam, "invite_")

	// Sign Telegram Mini App initData for ungranted guest.
	values := url.Values{"auth_date": {fmt.Sprint(time.Now().Unix())}, "start_param": {startParam}, "user": {fmt.Sprintf(`{"id":%d,"first_name":"Guest"}`, guestID)}}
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
	if code := doJSON("GET", "/v1/auth/me", nil, &me); code != http.StatusOK {
		t.Fatalf("auth/me = %d", code)
	}
	csrf = me.CSRF

	// Ungranted guest still gets 403 on personal /v1/backends.
	if code := doJSON("GET", "/v1/backends", nil, nil); code != http.StatusForbidden {
		t.Fatalf("guest /v1/backends = %d, want 403", code)
	}

	// Guest fetches invite context (including effective group report_prefs), previews, and submits via /v1/telegram/invites/*.
	var invCtx struct {
		ID          string                  `json:"id"`
		CanSubmit   bool                    `json:"can_submit"`
		GroupID     string                  `json:"group_id"`
		ReportPrefs model.ReportPreferences `json:"report_prefs"`
	}
	if code := doJSON("GET", "/v1/telegram/invites/"+inviteID, nil, &invCtx); code != http.StatusOK || !invCtx.CanSubmit || invCtx.GroupID != gid {
		t.Fatalf("GET invite = %d ctx=%+v", code, invCtx)
	}
	if invCtx.ReportPrefs.Theme != model.ReportThemeDark ||
		invCtx.ReportPrefs.Style != model.ReportStyleClassic ||
		invCtx.ReportPrefs.LatencyColor != model.MonoColorEmerald ||
		invCtx.ReportPrefs.SpeedColor != model.MonoColorRose ||
		invCtx.ReportPrefs.ScaleTiers != model.ScaleTiersFine {
		t.Fatalf("GET invite report_prefs = %+v, want group dark/classic/emerald/rose/9", invCtx.ReportPrefs)
	}

	var prev control.Preview
	if code := doJSON("POST", "/v1/telegram/invites/"+inviteID+"/preview", map[string]any{
		"input": control.InputRequest{Kind: model.InputNativeYAML, Value: workingOnlyYAML(node.Port())},
	}, &prev); code != http.StatusOK || prev.Filtered != 1 {
		t.Fatalf("POST invite preview = %d prev=%+v", code, prev)
	}

	var sub struct {
		State  string `json:"state"`
		TaskID string `json:"task_id"`
	}
	if code := doJSON("POST", "/v1/telegram/invites/"+inviteID+"/submit", map[string]any{
		"draft_id": prev.DraftID,
		"revision": prev.Revision,
	}, &sub); code != http.StatusOK || sub.State != "submitted" || sub.TaskID == "" {
		t.Fatalf("POST invite submit = %d sub=%+v", code, sub)
	}

	waitFor(t, 10*time.Second, "guest invite task completed", func() bool {
		var sv control.TaskStatusView
		code := doJSON("GET", "/v1/telegram/invites/"+inviteID+"/task", nil, &sv)
		return code == http.StatusOK && sv.State == model.TaskCompleted
	})

	var res control.TaskResult
	if code := doJSON("GET", "/v1/telegram/invites/"+inviteID+"/result", nil, &res); code != http.StatusOK || len(res.NodeOrder) != 1 {
		t.Fatalf("GET invite result = %d len=%d", code, len(res.NodeOrder))
	}

	pngReq, _ := http.NewRequest("GET", app.ControlURL()+"/v1/telegram/invites/"+inviteID+"/report.png?scale=1", nil)
	pngRes, err := client.Do(pngReq)
	if err != nil {
		t.Fatal(err)
	}
	invitePNG, _ := io.ReadAll(pngRes.Body)
	pngRes.Body.Close()
	if pngRes.StatusCode != http.StatusOK || pngRes.Header.Get("Content-Type") != "image/png" || !bytes.HasPrefix(invitePNG, []byte{0x89, 'P', 'N', 'G'}) {
		t.Fatalf("GET invite report.png = %d ct=%q len=%d", pngRes.StatusCode, pngRes.Header.Get("Content-Type"), len(invitePNG))
	}
	overrideReq, _ := http.NewRequest("GET", app.ControlURL()+"/v1/telegram/invites/"+inviteID+"/report.png?scale=1&latency_color=sky&speed_color=teal&scale_tiers=7", nil)
	overrideRes, err := client.Do(overrideReq)
	if err != nil {
		t.Fatal(err)
	}
	overridePNG, _ := io.ReadAll(overrideRes.Body)
	overrideRes.Body.Close()
	if overrideRes.StatusCode != http.StatusOK || overrideRes.Header.Get("Content-Type") != "image/png" || !bytes.HasPrefix(overridePNG, []byte{0x89, 'P', 'N', 'G'}) {
		t.Fatalf("GET invite overridden report.png = %d ct=%q len=%d", overrideRes.StatusCode, overrideRes.Header.Get("Content-Type"), len(overridePNG))
	}
	if bytes.Equal(invitePNG, overridePNG) {
		t.Fatal("invite report.png query override (latency_color/speed_color/scale_tiers) did not change rendered PNG")
	}

	// Guest STILL has zero personal testing access after completing the invite!
	if code := doJSON("GET", "/v1/backends", nil, nil); code != http.StatusForbidden {
		t.Fatalf("post-invite guest /v1/backends = %d, want 403", code)
	}
}

// TestGroupScaleTiersOverridesInstanceCustomThresholdsEndToEnd verifies across
// real HTTP endpoints (/v1/catalog?group_id=, /v1/tasks/{id}/report.png, and
// /v1/shares/{token}) that when Instance report_defaults defines custom
// latency_thresholds/speed_thresholds:
//  1. A group's independent report_prefs with scale_tiers=9 (no custom
//     thresholds) clears the inherited custom thresholds in rendered PNGs and
//     SharedTaskView.ReportPrefs.
//  2. A one-off ?scale_tiers=7 or ?scale_tiers=9 query clears inherited custom
//     thresholds on both task and shared PNGs.
//  3. A non-tier override (group theme=dark or query ?theme=dark without
//     scale_tiers) preserves inherited custom thresholds.
func TestGroupScaleTiersOverridesInstanceCustomThresholdsEndToEnd(t *testing.T) {
	ctx := context.Background()
	target := newTestTarget(t)
	app, err := Start(ctx, Config{
		Role:    RoleStandalone,
		DataDir: t.TempDir(),
		Control: Control{
			Listen:       "127.0.0.1:0",
			Admins:       []string{"root"},
			AutoDispatch: boolPtr(false),
			APIAuth: APIAuth{
				Mode: "bearer",
				Tokens: map[string]string{
					"root-token":  "root",
					"alice-token": "7001",
				},
			},
		},
		Users:   []User{{ID: "7001", Name: "AliceAdmin", Grant: true}},
		Targets: latencyTargets(target),
		Backends: []Backend{
			{ID: "edge-local", Name: "Edge Local", Kind: string(model.BackendLocal), State: string(model.BackendOnline), MaxConcurrentNodes: 4},
		},
	})
	if err != nil {
		t.Fatalf("start standalone app: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })

	const (
		groupFine      = "-100961"
		groupThemeOnly = "-100962"
		groupInherit   = "-100963"
	)
	app.Controller().SetGroupMemberVerifier(func(_ context.Context, groupID, tg string) (control.GroupMembership, error) {
		if tg == "7001" && (groupID == groupFine || groupID == groupThemeOnly || groupID == groupInherit) {
			return control.GroupMembership{Member: true, Admin: true}, nil
		}
		return control.GroupMembership{}, nil
	})
	for _, gid := range []string{groupFine, groupThemeOnly, groupInherit} {
		if _, err := app.Controller().AllocateGroup(ctx, "root", control.GroupAllocation{
			ID:       gid,
			Name:     "TierOverride-" + gid,
			Enabled:  true,
			Backends: []string{"edge-local"},
			Limits:   control.GroupLimits{Tasks: 20, DownloadBytes: -1, UploadBytes: -1},
		}); err != nil {
			t.Fatalf("allocate group %s: %v", gid, err)
		}
	}

	base := app.ControlURL()
	client := &http.Client{Timeout: 30 * time.Second}

	// 1. Instance defaults define custom 4-threshold latency & speed scales.
	instLat := []int{50, 150, 300, 600}
	instSpd := []float64{20, 100, 300, 800}
	if code := putJSON(t, client, base+"/v1/admin/settings/report", "root-token", model.ReportPreferences{
		Theme:             model.ReportThemeLight,
		Style:             model.ReportStyleModern,
		ColorPreset:       model.ColorPresetDefault,
		ScaleTiers:        model.ScaleTiersStandard,
		LatencyThresholds: instLat,
		SpeedThresholds:   instSpd,
		Brand:             "InstCustomThresh",
	}, nil); code != http.StatusOK {
		t.Fatalf("PUT /v1/admin/settings/report status = %d", code)
	}

	// 2. Configure the three groups via HTTP PUT /v1/groups/{id}/policy.
	putGroupPolicy := func(gid string, rp *model.ReportPreferences) {
		t.Helper()
		if code := putJSON(t, client, base+"/v1/groups/"+gid+"/policy", "alice-token", control.GroupPolicy{
			Enabled:          true,
			Backends:         []string{"edge-local"},
			Limits:           control.GroupLimits{Tasks: 20, DownloadBytes: -1, UploadBytes: -1},
			AllowPublicShare: true,
			ReportPrefs:      rp,
		}, nil); code != http.StatusOK {
			t.Fatalf("PUT /v1/groups/%s/policy status = %d", gid, code)
		}
	}
	putGroupPolicy(groupFine, &model.ReportPreferences{ScaleTiers: model.ScaleTiersFine})
	putGroupPolicy(groupThemeOnly, &model.ReportPreferences{Theme: model.ReportThemeDark})
	putGroupPolicy(groupInherit, nil)

	// 3. Verify GET /v1/catalog?group_id=... surfaces instance custom thresholds
	//    and each group's stored independent report_prefs accurately.
	var catFine, catThemeOnly, catInherit control.CatalogView
	if code := getJSON(t, client, base+"/v1/catalog?group_id="+groupFine, "alice-token", &catFine); code != http.StatusOK {
		t.Fatalf("GET catalog groupFine = %d", code)
	}
	if !slices.Equal(catFine.ReportDefaults.LatencyThresholds, instLat) || !slices.Equal(catFine.ReportDefaults.SpeedThresholds, instSpd) {
		t.Fatalf("catalog groupFine report_defaults thresholds = (%v, %v), want (%v, %v)",
			catFine.ReportDefaults.LatencyThresholds, catFine.ReportDefaults.SpeedThresholds, instLat, instSpd)
	}
	if catFine.GroupReportPrefs == nil || catFine.GroupReportPrefs.ScaleTiers != model.ScaleTiersFine ||
		len(catFine.GroupReportPrefs.LatencyThresholds) != 0 || len(catFine.GroupReportPrefs.SpeedThresholds) != 0 {
		t.Fatalf("catalog groupFine group_report_prefs = %+v, want scale_tiers=9 with empty custom thresholds", catFine.GroupReportPrefs)
	}

	if code := getJSON(t, client, base+"/v1/catalog?group_id="+groupThemeOnly, "alice-token", &catThemeOnly); code != http.StatusOK {
		t.Fatalf("GET catalog groupThemeOnly = %d", code)
	}
	if catThemeOnly.GroupReportPrefs == nil || catThemeOnly.GroupReportPrefs.Theme != model.ReportThemeDark ||
		catThemeOnly.GroupReportPrefs.ScaleTiers != 0 || len(catThemeOnly.GroupReportPrefs.LatencyThresholds) != 0 {
		t.Fatalf("catalog groupThemeOnly group_report_prefs = %+v, want theme=dark without scale_tiers/thresholds", catThemeOnly.GroupReportPrefs)
	}

	if code := getJSON(t, client, base+"/v1/catalog?group_id="+groupInherit, "alice-token", &catInherit); code != http.StatusOK {
		t.Fatalf("GET catalog groupInherit = %d", code)
	}
	if catInherit.GroupReportPrefs != nil {
		t.Fatalf("catalog groupInherit group_report_prefs = %+v, want nil", catInherit.GroupReportPrefs)
	}

	// 4. Create deterministic completed tasks in each group (Latency=130ms and
	//    Download=50Mbps map to distinct color tiers across custom [50,150,300,600]/
	//    [20,100,300,800], built-in 7-tier, and built-in 9-tier scales).
	createDeterministicTask := func(gid string) model.TaskStatus {
		t.Helper()
		var created model.TaskStatus
		if code := postJSON(t, client, base+"/v1/tasks", "alice-token", control.SubmitRequest{
			Direct:   true,
			GroupID:  gid,
			Backends: []string{"edge-local"},
			Input:    control.InputRequest{Kind: model.InputNativeYAML, Value: workingOnlyYAML(1080)},
			Items:    []string{engine.ItemTCPPing, engine.ItemDownload},
		}, &created); code != http.StatusCreated {
			t.Fatalf("POST /v1/tasks (group=%s) status = %d", gid, code)
		}
		var res control.TaskResult
		if code := getJSON(t, client, base+"/v1/tasks/"+created.TaskID+"/result", "alice-token", &res); code != http.StatusOK || len(res.NodeOrder) != 1 {
			t.Fatalf("GET /v1/tasks/%s/result status=%d nodes=%d", created.TaskID, code, len(res.NodeOrder))
		}
		nodeID := res.NodeOrder[0]
		if _, err := app.Controller().ApplyReceipt(ctx, control.Receipt{
			TaskID:    created.TaskID,
			BackendID: "edge-local",
			Attempt:   1,
			Final:     true,
			Measurements: []model.Measurement{
				{NodeID: nodeID, BackendID: "edge-local", ItemID: engine.ItemTCPPing, Kind: model.MetricLatency, Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 130},
				{NodeID: nodeID, BackendID: "edge-local", ItemID: engine.ItemDownload, Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 50},
			},
		}); err != nil {
			t.Fatalf("ApplyReceipt(%s): %v", created.TaskID, err)
		}
		return created
	}

	taskFine := createDeterministicTask(groupFine)
	taskThemeOnly := createDeterministicTask(groupThemeOnly)
	taskInherit := createDeterministicTask(groupInherit)

	fetchPNG := func(route, token string) []byte {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, base+route, nil)
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", route, err)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status=%d body=%s", route, resp.StatusCode, raw)
		}
		if _, err := png.DecodeConfig(bytes.NewReader(raw)); err != nil {
			t.Fatalf("GET %s invalid PNG: %v", route, err)
		}
		return raw
	}
	// fetchPNGPair fetches two PNGs within the same wall-clock minute so the
	// header timestamp ("2006-01-02 15:04 MST") cannot flake across :59 -> :00.
	fetchPNGPair := func(routeA, routeB, token string) ([]byte, []byte) {
		t.Helper()
		for attempt := 0; attempt < 2; attempt++ {
			minBefore := time.Now().Minute()
			a := fetchPNG(routeA, token)
			b := fetchPNG(routeB, token)
			if time.Now().Minute() == minBefore {
				return a, b
			}
		}
		return fetchPNG(routeA, token), fetchPNG(routeB, token)
	}

	const explicitInstThreshQuery = "&latency_thresholds=50,150,300,600&speed_thresholds=20,100,300,800"

	// 5. Verify /v1/tasks/{id}/report.png:
	//    - groupFine (scale_tiers=9, no custom thresholds): clears instance custom thresholds.
	fineBase, fineQ9 := fetchPNGPair(
		"/v1/tasks/"+taskFine.TaskID+"/report.png?scale=1",
		"/v1/tasks/"+taskFine.TaskID+"/report.png?scale=1&scale_tiers=9",
		"alice-token",
	)
	if !bytes.Equal(fineBase, fineQ9) {
		t.Fatal("groupFine default task PNG diverged from ?scale_tiers=9 (inherited instance custom thresholds were not cleared)")
	}
	fineBase, fineQ7 := fetchPNGPair(
		"/v1/tasks/"+taskFine.TaskID+"/report.png?scale=1",
		"/v1/tasks/"+taskFine.TaskID+"/report.png?scale=1&scale_tiers=7",
		"alice-token",
	)
	if bytes.Equal(fineBase, fineQ7) {
		t.Fatal("groupFine default task PNG (9-tier) unexpectedly matched ?scale_tiers=7")
	}
	fineBase, fineExplicitCustom := fetchPNGPair(
		"/v1/tasks/"+taskFine.TaskID+"/report.png?scale=1",
		"/v1/tasks/"+taskFine.TaskID+"/report.png?scale=1"+explicitInstThreshQuery,
		"alice-token",
	)
	if bytes.Equal(fineBase, fineExplicitCustom) {
		t.Fatal("groupFine default task PNG unexpectedly matched instance custom thresholds")
	}

	//    - groupInherit (inherits instance custom thresholds): ?scale_tiers=7|9
	//      overrides custom thresholds, while ?theme=dark preserves them.
	inhBase, inhExplicitCustom := fetchPNGPair(
		"/v1/tasks/"+taskInherit.TaskID+"/report.png?scale=1",
		"/v1/tasks/"+taskInherit.TaskID+"/report.png?scale=1"+explicitInstThreshQuery,
		"alice-token",
	)
	if !bytes.Equal(inhBase, inhExplicitCustom) {
		t.Fatal("groupInherit default task PNG did not apply inherited instance custom thresholds")
	}
	inhBase, inhQ7 := fetchPNGPair(
		"/v1/tasks/"+taskInherit.TaskID+"/report.png?scale=1",
		"/v1/tasks/"+taskInherit.TaskID+"/report.png?scale=1&scale_tiers=7",
		"alice-token",
	)
	if bytes.Equal(inhBase, inhQ7) {
		t.Fatal("one-off ?scale_tiers=7 query did not override inherited instance custom thresholds on task PNG")
	}
	inhQ7, inhQ9 := fetchPNGPair(
		"/v1/tasks/"+taskInherit.TaskID+"/report.png?scale=1&scale_tiers=7",
		"/v1/tasks/"+taskInherit.TaskID+"/report.png?scale=1&scale_tiers=9",
		"alice-token",
	)
	if bytes.Equal(inhBase, inhQ9) {
		t.Fatal("one-off ?scale_tiers=9 query did not override inherited instance custom thresholds on task PNG")
	}
	if bytes.Equal(inhQ7, inhQ9) {
		t.Fatal("one-off ?scale_tiers=7 and ?scale_tiers=9 produced identical task PNGs")
	}
	inhDark, inhDarkExplicitCustom := fetchPNGPair(
		"/v1/tasks/"+taskInherit.TaskID+"/report.png?scale=1&theme=dark",
		"/v1/tasks/"+taskInherit.TaskID+"/report.png?scale=1&theme=dark"+explicitInstThreshQuery,
		"alice-token",
	)
	if !bytes.Equal(inhDark, inhDarkExplicitCustom) {
		t.Fatal("non-tier ?theme=dark query failed to preserve inherited instance custom thresholds on task PNG")
	}
	inhDark, inhDarkQ7 := fetchPNGPair(
		"/v1/tasks/"+taskInherit.TaskID+"/report.png?scale=1&theme=dark",
		"/v1/tasks/"+taskInherit.TaskID+"/report.png?scale=1&theme=dark&scale_tiers=7",
		"alice-token",
	)
	if bytes.Equal(inhDark, inhDarkQ7) {
		t.Fatal("?theme=dark&scale_tiers=7 did not differ from ?theme=dark preserving custom thresholds")
	}

	//    - groupThemeOnly (group theme=dark without scale_tiers): preserves
	//      inherited instance custom thresholds until overridden by ?scale_tiers=7|9.
	themeBase, themeExplicitCustom := fetchPNGPair(
		"/v1/tasks/"+taskThemeOnly.TaskID+"/report.png?scale=1",
		"/v1/tasks/"+taskThemeOnly.TaskID+"/report.png?scale=1"+explicitInstThreshQuery,
		"alice-token",
	)
	if !bytes.Equal(themeBase, themeExplicitCustom) {
		t.Fatal("groupThemeOnly default task PNG failed to preserve inherited instance custom thresholds")
	}
	themeBase, themeQ9 := fetchPNGPair(
		"/v1/tasks/"+taskThemeOnly.TaskID+"/report.png?scale=1",
		"/v1/tasks/"+taskThemeOnly.TaskID+"/report.png?scale=1&scale_tiers=9",
		"alice-token",
	)
	if bytes.Equal(themeBase, themeQ9) {
		t.Fatal("groupThemeOnly ?scale_tiers=9 did not override inherited instance custom thresholds")
	}

	// 6. Verify /v1/shares/{token} and /v1/shares/{token}/report.png:
	createShare := func(taskID string) control.TaskShare {
		t.Helper()
		var sh control.TaskShare
		if code := postJSON(t, client, base+"/v1/tasks/"+taskID+"/shares", "alice-token", control.CreateShareRequest{TTL: "24h"}, &sh); code != http.StatusCreated {
			t.Fatalf("POST share for %s status = %d", taskID, code)
		}
		return sh
	}
	shareFine := createShare(taskFine.TaskID)
	shareThemeOnly := createShare(taskThemeOnly.TaskID)
	shareInherit := createShare(taskInherit.TaskID)

	var svFine, svThemeOnly, svInherit control.SharedTaskView
	if code := getJSON(t, client, base+"/v1/shares/"+shareFine.Token, "", &svFine); code != http.StatusOK {
		t.Fatalf("GET shareFine view = %d", code)
	}
	if svFine.ReportPrefs.ScaleTiers != model.ScaleTiersFine ||
		len(svFine.ReportPrefs.LatencyThresholds) != 0 ||
		len(svFine.ReportPrefs.SpeedThresholds) != 0 {
		t.Fatalf("shareFine ReportPrefs = %+v, want scale_tiers=9 and cleared custom thresholds", svFine.ReportPrefs)
	}

	if code := getJSON(t, client, base+"/v1/shares/"+shareThemeOnly.Token, "", &svThemeOnly); code != http.StatusOK {
		t.Fatalf("GET shareThemeOnly view = %d", code)
	}
	if svThemeOnly.ReportPrefs.Theme != model.ReportThemeDark ||
		!slices.Equal(svThemeOnly.ReportPrefs.LatencyThresholds, instLat) ||
		!slices.Equal(svThemeOnly.ReportPrefs.SpeedThresholds, instSpd) {
		t.Fatalf("shareThemeOnly ReportPrefs = %+v, want theme=dark and preserved instance custom thresholds", svThemeOnly.ReportPrefs)
	}

	if code := getJSON(t, client, base+"/v1/shares/"+shareInherit.Token, "", &svInherit); code != http.StatusOK {
		t.Fatalf("GET shareInherit view = %d", code)
	}
	if !slices.Equal(svInherit.ReportPrefs.LatencyThresholds, instLat) ||
		!slices.Equal(svInherit.ReportPrefs.SpeedThresholds, instSpd) {
		t.Fatalf("shareInherit ReportPrefs = %+v, want preserved instance custom thresholds", svInherit.ReportPrefs)
	}

	// Shared PNGs mirror the exact same override vs preservation semantics.
	shFineBase, shFineQ9 := fetchPNGPair(
		"/v1/shares/"+shareFine.Token+"/report.png?scale=1",
		"/v1/shares/"+shareFine.Token+"/report.png?scale=1&scale_tiers=9",
		"",
	)
	if !bytes.Equal(shFineBase, shFineQ9) {
		t.Fatal("shareFine PNG diverged from ?scale_tiers=9 (inherited custom thresholds were not cleared)")
	}
	shFineBase, shFineQ7 := fetchPNGPair(
		"/v1/shares/"+shareFine.Token+"/report.png?scale=1",
		"/v1/shares/"+shareFine.Token+"/report.png?scale=1&scale_tiers=7",
		"",
	)
	if bytes.Equal(shFineBase, shFineQ7) {
		t.Fatal("shareFine PNG unexpectedly matched ?scale_tiers=7")
	}

	shInhBase, shInhQ9 := fetchPNGPair(
		"/v1/shares/"+shareInherit.Token+"/report.png?scale=1",
		"/v1/shares/"+shareInherit.Token+"/report.png?scale=1&scale_tiers=9",
		"",
	)
	if bytes.Equal(shInhBase, shInhQ9) {
		t.Fatal("shareInherit ?scale_tiers=9 did not override inherited instance custom thresholds")
	}
	shInhBase, shInhQ7 := fetchPNGPair(
		"/v1/shares/"+shareInherit.Token+"/report.png?scale=1",
		"/v1/shares/"+shareInherit.Token+"/report.png?scale=1&scale_tiers=7",
		"",
	)
	if bytes.Equal(shInhBase, shInhQ7) {
		t.Fatal("shareInherit ?scale_tiers=7 did not override inherited instance custom thresholds")
	}
	shInhDark, shInhDarkExplicitCustom := fetchPNGPair(
		"/v1/shares/"+shareInherit.Token+"/report.png?scale=1&theme=dark",
		"/v1/shares/"+shareInherit.Token+"/report.png?scale=1&theme=dark"+explicitInstThreshQuery,
		"",
	)
	if !bytes.Equal(shInhDark, shInhDarkExplicitCustom) {
		t.Fatal("shareInherit non-tier ?theme=dark query failed to preserve inherited instance custom thresholds")
	}
	shInhDark, shInhDarkQ7 := fetchPNGPair(
		"/v1/shares/"+shareInherit.Token+"/report.png?scale=1&theme=dark",
		"/v1/shares/"+shareInherit.Token+"/report.png?scale=1&theme=dark&scale_tiers=7",
		"",
	)
	if bytes.Equal(shInhDark, shInhDarkQ7) {
		t.Fatal("shareInherit ?theme=dark&scale_tiers=7 did not override inherited custom thresholds")
	}
}
