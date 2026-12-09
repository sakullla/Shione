package telegram

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"net/http"
	"net/http/httptest"
	"path"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

func TestT3StorageIndexesPresent(t *testing.T) {
	e := newBotEnv(t, false)
	rows, err := e.bot.db.QueryContext(t.Context(), `SELECT name FROM sqlite_master WHERE type='index'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	have := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		have[name] = true
	}
	want := []string{
		"tg_actions_expires",
		"tg_actions_actor_slot",
		"tg_sessions_expires",
		"tg_sessions_tgid",
		"tg_active_slot",
		"tg_launches_expires",
		"tg_invites_state_sync",
		"tg_invites_recipient_state",
		"tg_delivery_task_actor",
		"tg_delivery_task_kind",
		"tg_preview_cards_chat_card",
	}
	for _, idx := range want {
		if !have[idx] {
			t.Errorf("missing expected T3 SQLite index %q", idx)
		}
	}
}

func TestT3HTTPTransportPoolSplitAndOverride(t *testing.T) {
	c := NewClient("tok", nil)
	if c.pollHTTP == nil || c.interactiveHTTP == nil || c.uploadHTTP == nil {
		t.Fatalf("expected 3 HTTP client pools, got poll=%v interactive=%v upload=%v", c.pollHTTP, c.interactiveHTTP, c.uploadHTTP)
	}
	if c.pollHTTP == c.interactiveHTTP || c.interactiveHTTP == c.uploadHTTP || c.pollHTTP == c.uploadHTTP {
		t.Fatal("HTTP client pools must be distinct instances")
	}
	if c.pollHTTP.Transport == c.interactiveHTTP.Transport || c.interactiveHTTP.Transport == c.uploadHTTP.Transport {
		t.Fatal("HTTP transport pools must be isolated")
	}
	if c.pollHTTP.Timeout != 45*time.Second || c.interactiveHTTP.Timeout != 12*time.Second || c.uploadHTTP.Timeout != 90*time.Second {
		t.Fatalf("unexpected timeouts: poll=%v interactive=%v upload=%v", c.pollHTTP.Timeout, c.interactiveHTTP.Timeout, c.uploadHTTP.Timeout)
	}
	if c.httpClientFor("getUpdates") != c.pollHTTP {
		t.Fatal("getUpdates did not route to pollHTTP")
	}
	if c.httpClientFor("sendMessage") != c.interactiveHTTP || c.httpClientFor("answerCallbackQuery") != c.interactiveHTTP {
		t.Fatal("interactive methods did not route to interactiveHTTP")
	}
	if c.httpClientFor("sendPhoto") != c.uploadHTTP || c.httpClientFor("sendMediaGroup") != c.uploadHTTP || c.httpClientFor("sendDocument") != c.uploadHTTP {
		t.Fatal("upload methods did not route to uploadHTTP")
	}
	// Caller-injected c.HTTP still overrides all pools cleanly.
	custom := &http.Client{Timeout: 5 * time.Second}
	c.HTTP = custom
	if c.httpClientFor("getUpdates") != custom || c.httpClientFor("sendPhoto") != custom || c.httpClientFor("sendMessage") != custom {
		t.Fatal("custom c.HTTP override was not respected")
	}
}

func TestT3GroupPerUserUpdateConcurrencyAndSlotNonStarvation(t *testing.T) {
	t.Run("group_per_user_concurrency", func(t *testing.T) {
		e := newBotEnv(t, false)
		setupGroup(t, e)

		started := make(chan struct{})
		release := make(chan struct{})
		subSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-started:
			default:
				close(started)
			}
			<-release
			w.Header().Set("Content-Type", "text/yaml")
			_, _ = w.Write([]byte(nativeYAML))
		}))
		defer subSrv.Close()

		ctx := context.Background()
		user200Done := make(chan error, 1)
		go func() {
			user200Done <- e.bot.HandleUpdate(ctx, Update{Message: &Message{
				MessageID: 10, ThreadID: 1, From: &User{ID: 200, FirstName: "SlowUser"},
				Chat: Chat{ID: -10001, Type: "supergroup"},
				Text: "/test@TestBot " + subSrv.URL,
			}})
		}()

		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("slow subscription fetch never started")
		}

		// User 301 in the SAME group must NOT be blocked by User 200's slow subscription fetch.
		user301Done := make(chan error, 1)
		go func() {
			user301Done <- e.bot.HandleUpdate(ctx, Update{Message: &Message{
				MessageID: 11, ThreadID: 2, From: &User{ID: 301, FirstName: "FastUser"},
				Chat: Chat{ID: -10001, Type: "supergroup"},
				Text: "/invite@TestBot",
			}})
		}()

		select {
		case err := <-user301Done:
			if err != nil {
				t.Fatalf("user 301 failed: %v", err)
			}
		case <-time.After(2 * time.Second):
			close(release)
			t.Fatal("user 301 in same group was blocked by user 200's slow fetch")
		}

		card301 := e.api.cardAt(t, -10001, 2)
		if !strings.Contains(card301.Text, "测试邀请") {
			t.Fatalf("user 301 invite card = %q", card301.Text)
		}

		close(release)
		select {
		case err := <-user200Done:
			if err != nil {
				t.Fatalf("user 200 failed: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("user 200 did not finish after releasing slow fetch")
		}
	})

	t.Run("bot_run_slots_not_starved_by_slow_chat", func(t *testing.T) {
		e := newBotEnv(t, false, func(c *Config) {
			c.MaxConcurrentUpdates = 2
			c.PollInterval = time.Hour
		})
		started := make(chan struct{})
		release := make(chan struct{})
		subSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-started:
			default:
				close(started)
			}
			<-release
			w.Header().Set("Content-Type", "text/yaml")
			_, _ = w.Write([]byte(nativeYAML))
		}))
		defer subSrv.Close()

		// Queue 3 updates for chat 200 (1st blocks on slow HTTP; 2nd and 3rd wait on perKeyTail)
		// followed by 1 fast /start update for chat 201 (grant 201 first).
		e.send(100, "/grant 201")

		var batchDelivered atomic.Bool
		var fastReplied atomic.Bool
		fastDone := make(chan struct{})
		stopPoll := make(chan struct{})
		pollSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			method := path.Base(r.URL.Path)
			if method == "getMe" {
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{"id": 900, "is_bot": true, "username": "TestBot"}})
				return
			}
			if method == "getUpdates" {
				if batchDelivered.CompareAndSwap(false, true) {
					updates := []Update{
						{UpdateID: 1, Message: &Message{MessageID: 1, From: &User{ID: 200}, Chat: Chat{ID: 200, Type: "private"}, Text: subSrv.URL}},
						{UpdateID: 2, Message: &Message{MessageID: 2, From: &User{ID: 200}, Chat: Chat{ID: 200, Type: "private"}, Text: "/help"}},
						{UpdateID: 3, Message: &Message{MessageID: 3, From: &User{ID: 200}, Chat: Chat{ID: 200, Type: "private"}, Text: "/help"}},
						{UpdateID: 4, Message: &Message{MessageID: 4, From: &User{ID: 201}, Chat: Chat{ID: 201, Type: "private"}, Text: "/help"}},
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": updates})
					return
				}
				select {
				case <-r.Context().Done():
				case <-stopPoll:
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": []Update{}})
				return
			}
			// Delegate all non-getUpdates calls to fakeAPI, signaling when chat 201 receives a reply.
			if method == "sendMessage" {
				var body map[string]any
				raw := bytes.NewBuffer(nil)
				_, _ = raw.ReadFrom(r.Body)
				_ = json.Unmarshal(raw.Bytes(), &body)
				if chatID, _ := body["chat_id"].(float64); int64(chatID) == 201 {
					if fastReplied.CompareAndSwap(false, true) {
						close(fastDone)
					}
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{"message_id": 100}})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": true})
		}))
		defer pollSrv.Close()

		e.bot.client.BaseURL = pollSrv.URL
		e.bot.client.HTTP = pollSrv.Client()
		runCtx, cancel := context.WithCancel(context.Background())
		runDone := make(chan error, 1)
		go func() {
			runDone <- e.bot.Run(runCtx)
		}()

		select {
		case <-started:
		case <-time.After(3 * time.Second):
			close(stopPoll)
			cancel()
			close(release)
			<-runDone
			t.Fatal("chat 200 slow fetch did not start")
		}

		// Chat 201 MUST complete immediately even though chat 200 has 3 queued updates (> MaxConcurrentUpdates=2).
		select {
		case <-fastDone:
		case <-time.After(2 * time.Second):
			close(stopPoll)
			cancel()
			close(release)
			<-runDone
			t.Fatal("chat 201 was starved by chat 200's queued updates")
		}

		close(stopPoll)
		close(release)
		cancel()
		<-runDone
	})
}

func TestT3GroupSourceZeroDoubleSubscriptionFetch(t *testing.T) {
	ctx := context.Background()
	e := newBotEnvWithExecutor(t, true, worker.NewLocalExecutor(worker.LocalOptions{StateDir: t.TempDir(), BackendID: "b1"}), func(c *Config) {
		c.PollInterval = time.Hour
	})
	setupGroup(t, e)

	var fetches atomic.Int32
	subSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetches.Add(1)
		w.Header().Set("Content-Type", "text/yaml")
		_, _ = w.Write([]byte(nativeYAML))
	}))
	defer subSrv.Close()

	e.groupMsg(t, &Message{
		MessageID: 40, ThreadID: 15, From: &User{ID: 200, FirstName: "Alice"},
		Text: "/test@TestBot " + subSrv.URL,
	})
	confirm := e.api.cardAt(t, -10001, 15)
	if !strings.Contains(confirm.Text, "群测试就绪") || !strings.Contains(confirm.Text, "4 个有效节点") {
		t.Fatalf("confirm card = %q", confirm.Text)
	}
	if got := fetches.Load(); got != 1 {
		t.Fatalf("fetch count after preview = %d, want 1", got)
	}

	// Clicking 🚀 立即开测 MUST reuse the staged preview draft without fetching the URL again!
	e.click(t, 200, confirm, lblLaunch)
	if got := fetches.Load(); got != 1 {
		t.Fatalf("fetch count after launch = %d, want 1 (zero double-fetch)", got)
	}
	tasks, err := e.ctrl.ScopedTasks(ctx, "200", "-10001")
	if err != nil || len(tasks) != 1 {
		t.Fatalf("expected 1 submitted group task, got %v err=%v", tasks, err)
	}
}

func TestT3PhotoThresholdUniformAndCfgPageSizePrecedenceAndAutoAlbum(t *testing.T) {
	ctx := context.Background()

	// 1. Unified photo clarity threshold for both private and group:
	//    <= 8 MiB, W+H <= 6000, aspect ratio <= 3.0.
	makePNG := func(w, h, totalLen int) []byte {
		var buf bytes.Buffer
		buf.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
		var ihdr [13]byte
		binary.BigEndian.PutUint32(ihdr[0:4], uint32(w))
		binary.BigEndian.PutUint32(ihdr[4:8], uint32(h))
		ihdr[8] = 8 // bit depth
		ihdr[9] = 6 // RGBA
		var lenBuf [4]byte
		binary.BigEndian.PutUint32(lenBuf[:], uint32(len(ihdr)))
		buf.Write(lenBuf[:])
		chunk := append([]byte("IHDR"), ihdr[:]...)
		buf.Write(chunk)
		var crcBuf [4]byte
		binary.BigEndian.PutUint32(crcBuf[:], crc32.ChecksumIEEE(chunk))
		buf.Write(crcBuf[:])
		if totalLen > buf.Len() {
			buf.Write(make([]byte, totalLen-buf.Len()))
		}
		return buf.Bytes()
	}
	for _, group := range []bool{false, true} {
		if !shouldSendAsPhoto(makePNG(1800, 3600, 1024), group) {
			t.Fatalf("group=%v rejected crisp 1800x3600 image", group)
		}
		if shouldSendAsPhoto(makePNG(2000, 4100, 1024), group) {
			t.Fatalf("group=%v allowed W+H=6100 > 6000 as photo", group)
		}
		if shouldSendAsPhoto(makePNG(1000, 3100, 1024), group) {
			t.Fatalf("group=%v allowed ratio=3.1 > 3.0 as photo", group)
		}
		if shouldSendAsPhoto(makePNG(1200, 1200, 9<<20), group) {
			t.Fatalf("group=%v allowed 9 MiB > 8 MiB as photo", group)
		}
	}

	// 2. b.cfg.PageSize is lowest-priority fallback and NEVER overrides user ReportPreferences.PageSize.
	e := newBotEnv(t, true, func(c *Config) {
		c.PageSize = 10
		c.PollInterval = time.Hour
	})
	if _, err := e.ctrl.SaveUserPreferences(ctx, "200", control.UserPreferences{
		ReportPrefs: model.ReportPreferences{PageSize: 25},
	}); err != nil {
		t.Fatal(err)
	}
	res := control.TaskResult{
		ResultSet: model.ResultSet{
			NodeOrder: make([]string, 30),
			NodeNames: map[string]string{},
		},
	}
	for i := range 30 {
		id := fmt.Sprintf("n%d", i)
		res.NodeOrder[i] = id
		res.NodeNames[id] = id
	}
	_, size, total, err := e.bot.reportOptions(ctx, "200", res, langZH)
	if err != nil {
		t.Fatal(err)
	}
	if size != 25 || total != 2 {
		t.Fatalf("user PageSize=25 overridden by cfg.PageSize=10: got size=%d total=%d", size, total)
	}

	// 3. Auto delivery sends multi-page reports via sendMediaGroup albums in both DM and group.
	//    Use 20 nodes with PageSize=10 so each page has crisp aspect ratio <= 3.0 -> sendMediaGroup:photo.
	var sb strings.Builder
	sb.WriteString("proxies:\n")
	for i := 1; i <= 20; i++ {
		fmt.Fprintf(&sb, "  - {name: \"Node %02d\", type: trojan, server: 127.0.0.1, port: %d, password: p}\n", i, 4430+i)
	}
	twentyNodesYAML := sb.String()

	eAlbum := newBotEnv(t, true, func(c *Config) {
		c.PageSize = 10
		c.PollInterval = time.Hour
	})
	setupGroup(t, eAlbum)
	eAlbum.send(200, "/test #fast "+twentyNodesYAML)
	dmTask := eAlbum.tasks("200")[0].TaskID
	eAlbum.dispatch(dmTask)
	eAlbum.bot.drain(ctx)

	var dmAlbumItems int
	for i := range eAlbum.api.photoCount() {
		p := eAlbum.api.photo(i)
		if p.ChatID == 200 && p.Method == "sendMediaGroup:photo" {
			dmAlbumItems++
		}
	}
	if dmAlbumItems != 2 {
		t.Fatalf("expected 2 DM album photo items via sendMediaGroup, got %d (total uploads=%d)", dmAlbumItems, eAlbum.api.photoCount())
	}

	// Group multi-page auto delivery also uses sendMediaGroup album.
	eAlbum.groupMsg(t, &Message{
		MessageID: 55, ThreadID: 19, From: &User{ID: 200},
		Text: "/test@TestBot #fast " + twentyNodesYAML,
	})
	grpTasks, err := eAlbum.ctrl.ScopedTasks(ctx, "200", "-10001")
	if err != nil || len(grpTasks) != 1 {
		t.Fatalf("group tasks = %v err=%v", grpTasks, err)
	}
	eAlbum.dispatch(grpTasks[0].TaskID)
	eAlbum.bot.drain(ctx)

	var grpAlbumItems int
	for i := range eAlbum.api.photoCount() {
		p := eAlbum.api.photo(i)
		if p.ChatID == -10001 && p.Method == "sendMediaGroup:photo" {
			grpAlbumItems++
		}
	}
	if grpAlbumItems != 2 {
		t.Fatalf("expected 2 group album photo items via sendMediaGroup, got %d", grpAlbumItems)
	}
}

func TestT3R1MultiBackendExplicitPickAndGroupDefaultItemsAndInviteHTTPContract(t *testing.T) {
	ctx := context.Background()
	e := newBotEnvWithExecutor(t, true, worker.NewLocalExecutor(worker.LocalOptions{StateDir: t.TempDir(), BackendID: "b1"}), func(c *Config) {
		c.PollInterval = time.Hour
		c.MiniAppName = "shioneapp"
	})
	registerBackend(t, e, "b2", "二号", false)

	// 1. DM raw input with 2 online unpinned backends -> MUST prompt 1-step backend picker (no blind pick).
	e.send(200, nativeYAML)
	dmPicker := e.api.cardAt(t, 200, 0)
	if !strings.Contains(dmPicker.Text, "请先选择测速后端") {
		t.Fatalf("DM raw input blind-picked instead of prompting: %q", dmPicker.Text)
	}
	e.click(t, 200, dmPicker, "🟢 二号")
	dmConfirm := e.api.cardAt(t, 200, 0)
	if !strings.Contains(dmConfirm.Text, "准备就绪") || !strings.Contains(dmConfirm.Text, "二号") {
		t.Fatalf("DM confirm card after backend pick = %q", dmConfirm.Text)
	}

	// 2. DM /test with 2 online unpinned backends -> prompts 1-step backend picker, then launches on chosen backend.
	e.send(200, "/test #fast "+nativeYAML)
	launchPicker := e.api.cardAt(t, 200, 0)
	if !strings.Contains(launchPicker.Text, "请先选择测速后端") {
		t.Fatalf("DM /test blind-picked instead of prompting: %q", launchPicker.Text)
	}
	e.click(t, 200, launchPicker, "🟢 二号")
	tasks200 := e.tasks("200")
	if len(tasks200) != 1 {
		t.Fatalf("expected 1 task from DM /test after backend pick, got %d", len(tasks200))
	}
	res200 := e.result(tasks200[0].TaskID)
	if !slices.Equal(res200.Backends, []string{"b2"}) {
		t.Fatalf("DM /test launched on unexpected backends: %v, want [b2]", res200.Backends)
	}

	// 3. Group with custom DefaultItems (isolated from sponsor's personal DefaultItems) and 2 unpinned backends.
	if _, err := e.ctrl.SaveUserPreferences(ctx, "200", control.UserPreferences{
		DefaultItems: []string{engine.ItemTCPPing},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ctrl.AllocateGroup(ctx, "100", control.GroupAllocation{
		ID: "-10001", Name: "多后端群", Enabled: true, Backends: []string{"b1", "b2"},
		Limits: control.GroupLimits{Tasks: 20, UploadBytes: -1, DownloadBytes: -1},
	}); err != nil {
		t.Fatal(err)
	}
	g, err := e.ctrl.Group(ctx, "-10001")
	if err != nil {
		t.Fatal(err)
	}
	g.Policy.DefaultItems = []string{engine.ItemTCPPing, engine.ItemHTTP}
	if _, err := e.ctrl.ConfigureGroup(ctx, "100", g.ID, g.Policy); err != nil {
		t.Fatal(err)
	}

	// Group /invite prompts 1-step backend picker first (no blind pick).
	e.groupMsg(t, &Message{
		MessageID: 80, ThreadID: 31, From: &User{ID: 200, FirstName: "Sponsor"},
		ReplyTo: &Message{MessageID: 79, From: &User{ID: 301, FirstName: "Guest"}},
		Text:    "/invite@TestBot",
	})
	invPicker := e.api.cardAt(t, -10001, 31)
	if !strings.Contains(invPicker.Text, "请先选择测速后端") {
		t.Fatalf("group /invite blind-picked instead of prompting: %q", invPicker.Text)
	}

	// Also verify HTTP contract while invite has NO backend selected yet (manual_required):
	var unpickedID string
	if err := e.bot.db.QueryRowContext(ctx, `SELECT id FROM tg_invites ORDER BY rowid DESC LIMIT 1`).Scan(&unpickedID); err != nil {
		t.Fatal(err)
	}
	sess301, err := e.ctrl.TelegramSession(ctx, "301")
	if err != nil {
		t.Fatal(err)
	}
	invHandler := e.bot.InviteHandler(e.ctrl.HTTPAuthenticator(nil))
	doHTTP := func(method, path string, body any) *httptest.ResponseRecorder {
		var rdr *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		} else {
			rdr = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, "http://localhost"+path, rdr)
		req.AddCookie(&http.Cookie{Name: control.SessionCookie, Value: sess301.Token})
		if method != http.MethodGet {
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set(control.CSRFHeader, sess301.CSRF)
			req.Header.Set("Origin", "http://localhost")
		}
		rec := httptest.NewRecorder()
		invHandler.ServeHTTP(rec, req)
		return rec
	}

	ctxRec := doHTTP(http.MethodGet, "/v1/telegram/invites/"+unpickedID, nil)
	if ctxRec.Code != http.StatusOK {
		t.Fatalf("GET unpicked invite = %d %s", ctxRec.Code, ctxRec.Body.String())
	}
	var ctxResp inviteContextResponse
	if err := json.Unmarshal(ctxRec.Body.Bytes(), &ctxResp); err != nil {
		t.Fatal(err)
	}
	if ctxResp.BackendSelectionMode != control.BackendSelectionManualRequired {
		t.Fatalf("backend_selection_mode = %q, want manual_required", ctxResp.BackendSelectionMode)
	}
	if len(ctxResp.AvailableBackends) != 2 || ctxResp.MaxBackends < 1 {
		t.Fatalf("available_backends=%+v max_backends=%d", ctxResp.AvailableBackends, ctxResp.MaxBackends)
	}
	// Group custom DefaultItems MUST be reflected on invite context (not sponsor's personal DefaultItems).
	if !slices.Equal(ctxResp.Items, []string{engine.ItemTCPPing, engine.ItemHTTP}) {
		t.Fatalf("invite items = %v, want group DefaultItems [latency.tcp connectivity.http]", ctxResp.Items)
	}
	// Preview without backends under manual_required MUST fail 400.
	if rec := doHTTP(http.MethodPost, "/v1/telegram/invites/"+unpickedID+"/preview", map[string]any{
		"input": map[string]any{"value": nativeYAML},
	}); rec.Code != http.StatusBadRequest {
		t.Fatalf("preview without backends under manual_required = %d %s, want 400", rec.Code, rec.Body.String())
	}
	// Preview with unknown backend MUST fail 400.
	if rec := doHTTP(http.MethodPost, "/v1/telegram/invites/"+unpickedID+"/preview", map[string]any{
		"input":    map[string]any{"value": nativeYAML},
		"backends": []string{"nonexistent"},
	}); rec.Code != http.StatusBadRequest {
		t.Fatalf("preview with unknown backend = %d %s, want 400", rec.Code, rec.Body.String())
	}
	// Preview with explicit online backend b2 MUST succeed 200 and use group DefaultItems!
	okPrev := doHTTP(http.MethodPost, "/v1/telegram/invites/"+unpickedID+"/preview", map[string]any{
		"input":    map[string]any{"value": nativeYAML},
		"backends": []string{"b2"},
	})
	if okPrev.Code != http.StatusOK {
		t.Fatalf("preview with explicit backend b2 = %d %s, want 200", okPrev.Code, okPrev.Body.String())
	}
	var prevResp invitePreviewResponse
	if err := json.Unmarshal(okPrev.Body.Bytes(), &prevResp); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(prevResp.SelectedBackends, []string{"b2"}) {
		t.Fatalf("preview selected backends = %v, want [b2]", prevResp.SelectedBackends)
	}
	if !slices.Equal(prevResp.Selection.Selected, []string{engine.ItemTCPPing, engine.ItemHTTP}) {
		t.Fatalf("preview selected items = %v, want group DefaultItems [latency.tcp connectivity.http]", prevResp.Selection.Selected)
	}

	// Sponsor tapping 🟢 本地 on a fresh invite card evolves it in-place to the compact 3-row invite card (no 🛠 调整).
	e.groupMsg(t, &Message{
		MessageID: 82, ThreadID: 32, From: &User{ID: 200, FirstName: "Sponsor"},
		ReplyTo: &Message{MessageID: 81, From: &User{ID: 301, FirstName: "Guest"}},
		Text:    "/invite@TestBot",
	})
	invPicker2 := e.api.cardAt(t, -10001, 32)
	e.click(t, 200, invPicker2, "🟢 本地")
	compactCard := e.api.cardAt(t, -10001, 32)
	if compactCard.ID != invPicker2.ID || !strings.Contains(compactCard.Text, "测试邀请") {
		t.Fatalf("compact invite card = %+v", compactCard)
	}
	findButton(t, compactCard, lblChangeBackend)
	findButton(t, compactCard, lblChangePreset)
	findButton(t, compactCard, "👥 切换为开放邀请")
	findButton(t, compactCard, lblCancel)
	for _, row := range compactCard.Markup.Rows {
		for _, btn := range row {
			if btn.Text == lblAdjust {
				t.Fatalf("retired 9-button adjust entry still present on compact invite card: %+v", compactCard.Markup.Rows)
			}
		}
	}
}
