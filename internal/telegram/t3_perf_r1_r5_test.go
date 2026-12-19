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
	live := e.api.cardAt(t, -10001, 15)
	if !strings.Contains(live.Text, "⏳ 排队中") || !strings.Contains(live.Text, "节点 4") {
		t.Fatalf("direct group launch card = %q", live.Text)
	}
	if got := fetches.Load(); got != 1 {
		t.Fatalf("fetch count after direct group launch = %d, want 1 (zero double-fetch)", got)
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

	// 1. DM raw input with 2 online unpinned backends -> MUST prompt 1-step backend picker (no blind pick),
	//    and tapping an online backend launches directly!
	e.send(200, nativeYAML)
	dmPicker := e.api.cardAt(t, 200, 0)
	if !strings.Contains(dmPicker.Text, "请先选择测速后端") {
		t.Fatalf("DM raw input blind-picked instead of prompting: %q", dmPicker.Text)
	}
	e.click(t, 200, dmPicker, "🟢 二号")
	dmStarted := e.api.cardAt(t, 200, 0)
	if !strings.HasPrefix(dmStarted.Text, "<b>⏳ 排队中") || !strings.Contains(dmStarted.Text, "二号") {
		t.Fatalf("DM direct launch after backend pick = %q", dmStarted.Text)
	}

	// 2. DM /test with 2 online unpinned backends -> prompts 1-step backend picker, then launches on chosen backend.
	e.send(200, "/test #fast "+nativeYAML)
	launchPicker := e.api.cardAt(t, 200, 0)
	if !strings.Contains(launchPicker.Text, "请先选择测速后端") {
		t.Fatalf("DM /test blind-picked instead of prompting: %q", launchPicker.Text)
	}
	e.click(t, 200, launchPicker, "🟢 二号")
	tasks200 := e.tasks("200")
	if len(tasks200) != 2 {
		t.Fatalf("expected 2 tasks from DM raw + /test after backend pick, got %d", len(tasks200))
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

func TestT3A2AsyncClaimSyncNeverClobbersSubmittedOrCanceledCard(t *testing.T) {
	ctx := context.Background()
	e := newBotEnvWithExecutor(t, true, worker.NewLocalExecutor(worker.LocalOptions{StateDir: t.TempDir(), BackendID: "b1"}), func(c *Config) {
		c.PollInterval = time.Hour
	})
	setupGroup(t, e)

	// Case A: Stale claimed snapshot & delayed async claim sync MUST NOT overwrite a submitted live progress card.
	e.groupMsg(t, &Message{
		MessageID: 201, ThreadID: 81, From: &User{ID: 200, FirstName: "Sponsor"},
		Text: "/invite@TestBot open",
	})
	openCard := e.api.cardAt(t, -10001, 81)
	_, invID, _ := strings.Cut(findButton(t, openCard, "💬 私聊提交").URL, "?start=invite_")

	// Claim invite as member 301 and capture the stale "claimed" snapshot before submission.
	e.send(301, "/start invite_"+invID)
	staleInv, staleLn, err := e.bot.readInvite(ctx, invID)
	if err != nil || staleInv.State != inviteStateClaimed {
		t.Fatalf("claimed snapshot = %+v err=%v", staleInv, err)
	}

	// Member 301 submits nodes -> directly starts and evolves group card into live progress card.
	e.sendDocument(301, "nodes.yaml", []byte(nativeYAML))
	progressCard := e.api.cardAt(t, -10001, 81)
	if progressCard.ID != openCard.ID || !strings.Contains(progressCard.Text, "⏳") {
		t.Fatalf("expected live progress card after submit, got %+v", progressCard)
	}

	// Simulate a delayed background syncGroupInviteCard carrying the stale claimed snapshot!
	if err := e.bot.syncGroupInviteCard(ctx, staleLn, staleInv, langZH); err != nil {
		t.Fatalf("stale syncGroupInviteCard returned err: %v", err)
	}
	afterStaleSync := e.api.cardAt(t, -10001, 81)
	if afterStaleSync.Text != progressCard.Text || strings.Contains(afterStaleSync.Text, "填写中") {
		t.Fatalf("delayed stale claim sync clobbered live progress card!\ngot:  %q\nwant: %q", afterStaleSync.Text, progressCard.Text)
	}
	var syncedState string
	_ = e.bot.db.QueryRowContext(ctx, `SELECT card_synced_state FROM tg_invites WHERE id=?`, invID).Scan(&syncedState)
	if syncedState != inviteStateSubmitted {
		t.Fatalf("card_synced_state = %q, want %q", syncedState, inviteStateSubmitted)
	}

	// Case A2: Real concurrent async claim sync racing with immediate submit under withAsyncDelivery!
	eAsync := newBotEnvWithExecutor(t, true, worker.NewLocalExecutor(worker.LocalOptions{StateDir: t.TempDir(), BackendID: "b1"}), func(c *Config) {
		c.PollInterval = time.Hour
	})
	setupGroup(t, eAsync)
	eAsync.groupMsg(t, &Message{
		MessageID: 203, ThreadID: 83, From: &User{ID: 200, FirstName: "Sponsor"},
		Text: "/invite@TestBot open",
	})
	openCardAsync := eAsync.api.cardAt(t, -10001, 83)
	_, invIDAsync, _ := strings.Cut(findButton(t, openCardAsync, "💬 私聊提交").URL, "?start=invite_")
	asyncCtx := withAsyncDelivery(ctx)
	if err := eAsync.bot.HandleUpdate(asyncCtx, Update{Message: &Message{
		MessageID: 204, From: &User{ID: 301, FirstName: "Guest"}, Chat: Chat{ID: 301, Type: "private"}, Text: "/start invite_" + invIDAsync,
	}}); err != nil {
		t.Fatal(err)
	}
	eAsync.sendDocument(301, "nodes.yaml", []byte(nativeYAML))
	eAsync.bot.Close()
	finalAsyncCard := eAsync.api.cardAt(t, -10001, 83)
	if finalAsyncCard.ID != openCardAsync.ID || !strings.Contains(finalAsyncCard.Text, "⏳") || strings.Contains(finalAsyncCard.Text, "填写中") {
		t.Fatalf("concurrent async claim sync clobbered submitted progress card: %+v", finalAsyncCard)
	}

	// Case B: Stale claimed snapshot MUST NOT clobber a canceled invite card back to '填写中'.
	e.groupMsg(t, &Message{
		MessageID: 202, ThreadID: 82, From: &User{ID: 200, FirstName: "Sponsor"},
		Text: "/invite@TestBot open",
	})
	openCard2 := e.api.cardAt(t, -10001, 82)
	_, invID2, _ := strings.Cut(findButton(t, openCard2, "💬 私聊提交").URL, "?start=invite_")
	e.send(301, "/start invite_"+invID2)
	staleInv2, staleLn2, err := e.bot.readInvite(ctx, invID2)
	if err != nil || staleInv2.State != inviteStateClaimed {
		t.Fatalf("claimed snapshot 2 = %+v err=%v", staleInv2, err)
	}
	e.click(t, 200, e.api.cardAt(t, -10001, 82), lblCancel)
	canceledCard := e.api.cardAt(t, -10001, 82)
	if !strings.Contains(canceledCard.Text, "已取消") {
		t.Fatalf("expected canceled card, got %q", canceledCard.Text)
	}
	if err := e.bot.syncGroupInviteCard(ctx, staleLn2, staleInv2, langZH); err != nil {
		t.Fatalf("stale sync after cancel returned err: %v", err)
	}
	afterCancelSync := e.api.cardAt(t, -10001, 82)
	if !strings.Contains(afterCancelSync.Text, "已取消") || strings.Contains(afterCancelSync.Text, "填写中") {
		t.Fatalf("delayed stale claim sync clobbered canceled card: %q", afterCancelSync.Text)
	}
}

func TestT3A2DMPreviewManualRequiredAndPickBackendOfflineRejection(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	registerBackend(t, e, "b2", "二号", false)
	if _, err := e.ctrl.RegisterBackend(ctx, "100", control.BackendInput{
		ID: "b3", Name: "离线节点", Kind: model.BackendLocal, State: model.BackendOffline,
		Targets: []engine.Target{{Purpose: "latency", URL: "http://127.0.0.1:9"}},
	}); err != nil {
		t.Fatal(err)
	}

	// Seed a stale backend on user 200's session (while UserPreferences has NO pinned DefaultBackends).
	s, err := e.bot.loadSession(ctx, "200", 200, "personal")
	if err != nil {
		t.Fatal(err)
	}
	s.Backends = []string{"b1"}
	if err := e.bot.saveSession(ctx, s, false); err != nil {
		t.Fatal(err)
	}

	// 1. Fresh /preview MUST clear stale sess.Backends under manual_required, show unselected backend,
	//    omit 🚀 立即开测, and present 🖥 执行后端 CTA!
	e.send(200, "/preview "+nativeYAML)
	prevCard := e.api.cardAt(t, 200, 0)
	if !strings.Contains(prevCard.Text, "未选择（请先选择执行后端）") {
		t.Fatalf("DM /preview under manual_required did not show unselected backend: %q", prevCard.Text)
	}
	if strings.Contains(prevCard.Text, "离线节点") {
		t.Fatalf("DM /preview displayed unselected backends as if selected: %q", prevCard.Text)
	}
	for _, row := range prevCard.Markup.Rows {
		for _, btn := range row {
			if btn.Text == lblLaunch {
				t.Fatalf("DM /preview offered clickable launch button without any selected backend: %+v", prevCard.Markup.Rows)
			}
		}
	}
	findButton(t, prevCard, lblBackends)

	// 2. Sending /run before selecting a backend MUST show localized backend-required message + backends button.
	e.send(200, "/run")
	runErrCard := e.api.cardAt(t, 200, 0)
	if !strings.Contains(runErrCard.Text, "请先选择至少一个在线执行后端") {
		t.Fatalf("/run without backend returned unlocalized error: %q", runErrCard.Text)
	}
	findButton(t, runErrCard, lblBackends)

	// 3. Open 🖥 执行后端 picker via the error card shortcut: clicking offline b3 MUST be rejected with toast and NOT select b3.
	e.click(t, 200, runErrCard, lblBackends)
	bkCard := e.api.cardAt(t, 200, 0)
	e.click(t, 200, bkCard, "○ 离线节点")
	if toast := e.api.lastToast(); !strings.Contains(toast, "离线") {
		t.Fatalf("clicking offline backend toast = %q, want offline rejection", toast)
	}
	sAfterOffline, _ := e.bot.loadSession(ctx, "200", 200, "personal")
	if slices.Contains(sAfterOffline.Backends, "b3") {
		t.Fatalf("offline backend b3 was selected into sess.Backends: %v", sAfterOffline.Backends)
	}

	// 4. Selecting online b2 succeeds, returns to preview showing ONLY 二号, and unlocks 🚀 立即开测.
	e.click(t, 200, e.api.cardAt(t, 200, 0), "○ 二号")
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblDone)
	readyPreview := e.api.cardAt(t, 200, 0)
	if !strings.Contains(readyPreview.Text, "二号") || strings.Contains(readyPreview.Text, "未选择") {
		t.Fatalf("preview after selecting b2 = %q", readyPreview.Text)
	}
	findButton(t, readyPreview, lblLaunch)

	// 5. Deselecting an already-selected backend that subsequently went offline MUST still be allowed in pickBackend.
	sWithOffline := &session{Actor: "200", TGID: 200, ChatID: 200, Backends: []string{"b3"}, lang: langZH}
	next, reject, err := e.bot.pickBackend(ctx, sWithOffline, "b3")
	if err != nil || reject != "" || len(next) != 0 {
		t.Fatalf("deselecting offline b3 failed: next=%v reject=%q err=%v", next, reject, err)
	}
}

func TestT3A2ManualReportAndInviteeAllPagesUseSendMediaGroupAlbums(t *testing.T) {
	ctx := context.Background()
	var sb strings.Builder
	sb.WriteString("proxies:\n")
	for i := 1; i <= 20; i++ {
		fmt.Fprintf(&sb, "  - {name: \"Node %02d\", type: trojan, server: 127.0.0.1, port: %d, password: p}\n", i, 4530+i)
	}
	twentyYAML := sb.String()

	e := newBotEnvWithExecutor(t, true, worker.NewLocalExecutor(worker.LocalOptions{StateDir: t.TempDir(), BackendID: "b1"}), func(c *Config) {
		c.PageSize = 10
		c.PollInterval = time.Hour
		c.DisableAutoReport = true
	})
	setupGroup(t, e)

	// Case A: /report <taskID> (DeliverReport -> sendResultReport) batches multi-page output via sendMediaGroup!
	e.send(200, "/test #fast "+twentyYAML)
	dmTask := e.tasks("200")[0].TaskID
	e.dispatch(dmTask)
	e.send(200, "/report "+dmTask)

	var reportAlbumCount int
	for i := range e.api.photoCount() {
		p := e.api.photo(i)
		if p.ChatID == 200 && p.Method == "sendMediaGroup:photo" {
			reportAlbumCount++
		}
	}
	if reportAlbumCount != 2 {
		t.Fatalf("/report multi-page album items = %d, want 2 (total uploads=%d)", reportAlbumCount, e.api.photoCount())
	}

	// Case B: Invitee "📥 发送全部页" (inv-pages-all -> sendInviteeAllPages) batches multi-page output via sendMediaGroup!
	e.groupMsg(t, &Message{
		MessageID: 210, ThreadID: 85, From: &User{ID: 200, FirstName: "Sponsor"},
		ReplyTo: &Message{MessageID: 209, From: &User{ID: 301, FirstName: "Guest"}},
		Text:    "/invite@TestBot",
	})
	_, invID, _ := strings.Cut(findButton(t, e.api.cardAt(t, -10001, 85), "💬 私聊提交").URL, "?start=invite_")
	e.send(301, "/start invite_"+invID)
	e.sendDocument(301, "nodes.yaml", []byte(twentyYAML))
	grpTasks, err := e.ctrl.ScopedTasks(ctx, "200", "-10001")
	if err != nil || len(grpTasks) != 1 {
		t.Fatalf("group tasks = %v err=%v", grpTasks, err)
	}
	e.dispatch(grpTasks[0].TaskID)
	e.bot.drain(ctx)

	// Invitee 301 clicks "私聊看原图" on group done card -> receives page 1 + pagination card with "📥 发送全部页".
	e.click(t, 301, e.api.cardAt(t, -10001, 85), lblReportDM)
	beforeAll := e.api.photoCount()
	e.click(t, 301, e.api.cardAt(t, 301, 0), "📥 发送全部页")

	var inviteeAlbumCount int
	for i := beforeAll; i < e.api.photoCount(); i++ {
		p := e.api.photo(i)
		if p.ChatID == 301 && p.Method == "sendMediaGroup:photo" {
			inviteeAlbumCount++
		}
	}
	if inviteeAlbumCount != 2 {
		t.Fatalf("invitee sendInviteeAllPages album items = %d, want 2 (uploads added=%d)", inviteeAlbumCount, e.api.photoCount()-beforeAll)
	}
}

func TestT3A2ReissueAndQuotaToggleDropOfflineBackends(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	registerBackend(t, e, "b2", "二号", false)
	registerBackend(t, e, "b3", "三号", false)
	if _, err := e.ctrl.AllocateGroup(ctx, "100", control.GroupAllocation{
		ID: "-10001", Name: "重发测试群", Enabled: true, Backends: []string{"b1", "b2", "b3"},
		Limits: control.GroupLimits{Tasks: 20, UploadBytes: -1, DownloadBytes: -1},
	}); err != nil {
		t.Fatal(err)
	}

	// Sponsor creates invite, picks b2, then cancels it.
	e.groupMsg(t, &Message{
		MessageID: 220, ThreadID: 88, From: &User{ID: 200, FirstName: "Sponsor"},
		ReplyTo: &Message{MessageID: 219, From: &User{ID: 301, FirstName: "Guest"}},
		Text:    "/invite@TestBot",
	})
	e.click(t, 200, e.api.cardAt(t, -10001, 88), "🟢 二号")
	e.click(t, 200, e.api.cardAt(t, -10001, 88), lblCancel)

	// Now b2 goes OFFLINE while b1 & b3 remain online (manual_required).
	if _, err := e.ctrl.Heartbeat(ctx, "100", "b2", model.BackendOffline, nil); err != nil {
		t.Fatal(err)
	}

	// Sponsor clicks Reissue -> offline b2 MUST be dropped, prompting 1-step backend picker!
	e.click(t, 200, e.api.cardAt(t, -10001, 88), "🔁 重新发起")
	reissued := e.api.cardAt(t, -10001, 88)
	if !strings.Contains(reissued.Text, "请先选择测速后端") {
		t.Fatalf("reissued invite retained offline b2 instead of prompting backend picker: %q", reissued.Text)
	}
	var newBackendsRaw string
	if err := e.bot.db.QueryRowContext(ctx, `SELECT backends FROM tg_invites ORDER BY rowid DESC LIMIT 1`).Scan(&newBackendsRaw); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(newBackendsRaw, "b2") {
		t.Fatalf("reissued invite persisted offline backend b2: %q", newBackendsRaw)
	}
}

func TestT3A3InviteReportPNGExplicitAutoPageSizeHeadersAndTopology(t *testing.T) {
	ctx := context.Background()
	e := newBotEnvWithExecutor(t, true, worker.NewLocalExecutor(worker.LocalOptions{StateDir: t.TempDir(), BackendID: "b1"}), func(c *Config) {
		c.PollInterval = time.Hour
		c.DisableAutoReport = true
	})
	setupGroup(t, e)

	// Store a large group PageSize=500 (and a conflicting sponsor personal PageSize=25)
	// so omitted page_size inherits the group's 500 (single sheet for 120 nodes, isolated
	// from sponsor personal preferences per R3), whereas explicit ?page_size=0 must
	// override it and trigger AutoPageLayout!
	g, err := e.ctrl.Group(ctx, "-10001")
	if err != nil {
		t.Fatal(err)
	}
	pol := g.Policy
	pol.ReportPrefs = &model.ReportPreferences{PageSize: 500}
	if _, err := e.ctrl.ConfigureGroup(ctx, "100", "-10001", pol); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ctrl.SaveUserPreferences(ctx, "200", control.UserPreferences{
		ReportPrefs: model.ReportPreferences{PageSize: 25},
	}); err != nil {
		t.Fatal(err)
	}

	var sb strings.Builder
	sb.WriteString("proxies:\n")
	for i := 1; i <= 120; i++ {
		fmt.Fprintf(&sb, "  - {name: \"Node %03d\", type: trojan, server: 127.0.0.1, port: %d, password: p}\n", i, 5000+i)
	}
	bigYAML := sb.String()

	e.groupMsg(t, &Message{
		MessageID: 230, ThreadID: 91, From: &User{ID: 200, FirstName: "Sponsor"},
		ReplyTo: &Message{MessageID: 229, From: &User{ID: 301, FirstName: "Guest"}},
		Text:    "/invite@TestBot",
	})
	_, invID, _ := strings.Cut(findButton(t, e.api.cardAt(t, -10001, 91), "💬 私聊提交").URL, "?start=invite_")
	e.send(301, "/start invite_"+invID)
	e.sendDocument(301, "nodes.yaml", []byte(bigYAML))

	tasks, err := e.ctrl.ScopedTasks(ctx, "200", "-10001")
	if err != nil || len(tasks) != 1 {
		t.Fatalf("tasks = %v err=%v", tasks, err)
	}
	e.dispatch(tasks[0].TaskID)

	sess301, err := e.ctrl.TelegramSession(ctx, "301")
	if err != nil {
		t.Fatal(err)
	}
	handler := e.bot.InviteHandler(e.ctrl.HTTPAuthenticator(nil))
	getPNG := func(query string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "http://localhost/v1/telegram/invites/"+invID+"/report.png"+query, nil)
		req.AddCookie(&http.Cookie{Name: control.SessionCookie, Value: sess301.Token})
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// 1. Explicit ?page_size=0 overrides stored PageSize=500, runs AutoPageLayout, and emits all 3 X-Report-* headers.
	p1 := getPNG("?page_size=0&page=1")
	if p1.Code != http.StatusOK || p1.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("page 1 status=%d ct=%q body=%s", p1.Code, p1.Header().Get("Content-Type"), p1.Body.String())
	}
	totalStr := p1.Header().Get("X-Report-Total-Pages")
	sizeStr := p1.Header().Get("X-Report-Page-Size")
	pageStr := p1.Header().Get("X-Report-Page")
	if atoi(totalStr) <= 1 || atoi(sizeStr) <= 0 || atoi(sizeStr) >= 120 || pageStr != "1" {
		t.Fatalf("unexpected auto-paginated headers: total=%q size=%q page=%q", totalStr, sizeStr, pageStr)
	}

	// 2. Page 2 serves cleanly with X-Report-Page: 2 and matching total/page_size headers.
	p2 := getPNG("?page_size=0&page=2")
	if p2.Code != http.StatusOK || p2.Header().Get("X-Report-Page") != "2" ||
		p2.Header().Get("X-Report-Total-Pages") != totalStr || p2.Header().Get("X-Report-Page-Size") != sizeStr {
		t.Fatalf("page 2 status=%d total=%q size=%q page=%q", p2.Code, p2.Header().Get("X-Report-Total-Pages"), p2.Header().Get("X-Report-Page-Size"), p2.Header().Get("X-Report-Page"))
	}

	// 3. Out-of-range page returns 400.
	if bad := getPNG("?page_size=0&page=999"); bad.Code != http.StatusBadRequest {
		t.Fatalf("out-of-range page status=%d, want 400", bad.Code)
	}

	// 4. Topology view with ?view=topology&page_size=0 MUST NOT auto-paginate (TotalPages=1, PageSize=0).
	topo := getPNG("?view=topology&page_size=0")
	if topo.Code != http.StatusOK || topo.Header().Get("X-Report-Total-Pages") != "1" ||
		topo.Header().Get("X-Report-Page-Size") != "0" || topo.Header().Get("X-Report-Page") != "1" {
		t.Fatalf("topology headers: status=%d total=%q size=%q page=%q", topo.Code, topo.Header().Get("X-Report-Total-Pages"), topo.Header().Get("X-Report-Page-Size"), topo.Header().Get("X-Report-Page"))
	}

	// 5. Omitting page_size inherits group -10001's stored PageSize=500 (1 page for 120 nodes), ignoring sponsor personal PageSize=25.
	inherited := getPNG("")
	if inherited.Code != http.StatusOK || inherited.Header().Get("X-Report-Total-Pages") != "1" ||
		inherited.Header().Get("X-Report-Page-Size") != "500" || inherited.Header().Get("X-Report-Page") != "1" {
		t.Fatalf("inherited headers: status=%d total=%q size=%q page=%q", inherited.Code, inherited.Header().Get("X-Report-Total-Pages"), inherited.Header().Get("X-Report-Page-Size"), inherited.Header().Get("X-Report-Page"))
	}
}

func TestT3A3LockedInviteOfflineSponsorBackendFallback(t *testing.T) {
	ctx := context.Background()
	e := newBotEnvWithExecutor(t, false, worker.NewLocalExecutor(worker.LocalOptions{StateDir: t.TempDir(), BackendID: "b1"}), func(c *Config) {
		c.PollInterval = time.Hour
	})
	registerBackend(t, e, "b2", "二号", false)
	registerBackend(t, e, "b3", "三号", false)
	if _, err := e.ctrl.AllocateGroup(ctx, "100", control.GroupAllocation{
		ID: "-10001", Name: "锁定回退群", Enabled: true, Backends: []string{"b1", "b2", "b3"},
		Limits: control.GroupLimits{Tasks: 20, UploadBytes: -1, DownloadBytes: -1},
	}); err != nil {
		t.Fatal(err)
	}

	// Sponsor creates invite, picks b1, and locks AllowPick=false.
	e.groupMsg(t, &Message{
		MessageID: 240, ThreadID: 92, From: &User{ID: 200, FirstName: "Sponsor"},
		ReplyTo: &Message{MessageID: 239, From: &User{ID: 301, FirstName: "Guest"}},
		Text:    "/invite@TestBot",
	})
	e.click(t, 200, e.api.cardAt(t, -10001, 92), "🟢 本地")
	_, invID, _ := strings.Cut(findButton(t, e.api.cardAt(t, -10001, 92), "💬 私聊提交").URL, "?start=invite_")
	if _, err := e.bot.db.ExecContext(ctx, "UPDATE tg_invites SET allow_pick=0 WHERE id=?", invID); err != nil {
		t.Fatal(err)
	}

	sess301, err := e.ctrl.TelegramSession(ctx, "301")
	if err != nil {
		t.Fatal(err)
	}
	handler := e.bot.InviteHandler(e.ctrl.HTTPAuthenticator(nil))
	doReq := func(method, path string, body any) *httptest.ResponseRecorder {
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
		handler.ServeHTTP(rec, req)
		return rec
	}

	// 1. While sponsor backend b1 is ONLINE, locked invite MUST reject backend override to b2!
	getOnline := doReq(http.MethodGet, "/v1/telegram/invites/"+invID, nil)
	if getOnline.Code != http.StatusOK {
		t.Fatalf("GET online locked invite = %d %s", getOnline.Code, getOnline.Body.String())
	}
	var ctxOnline inviteContextResponse
	_ = json.Unmarshal(getOnline.Body.Bytes(), &ctxOnline)
	if ctxOnline.AllowPick || ctxOnline.BackendSelectionMode != control.BackendSelectionPinned {
		t.Fatalf("online locked invite context: allow_pick=%v mode=%q", ctxOnline.AllowPick, ctxOnline.BackendSelectionMode)
	}
	if rec := doReq(http.MethodPost, "/v1/telegram/invites/"+invID+"/preview", map[string]any{
		"input":    map[string]any{"value": nativeYAML},
		"backends": []string{"b2"},
	}); rec.Code != http.StatusBadRequest {
		t.Fatalf("locked invite with online sponsor backend allowed override: %d %s", rec.Code, rec.Body.String())
	}

	// 2. Now sponsor backend b1 goes OFFLINE while b2 & b3 stay ONLINE:
	//    GET reports manual_required, and POST /preview with available online backend b2 MUST succeed!
	if _, err := e.ctrl.Heartbeat(ctx, "100", "b1", model.BackendOffline, nil); err != nil {
		t.Fatal(err)
	}
	getOffline := doReq(http.MethodGet, "/v1/telegram/invites/"+invID, nil)
	if getOffline.Code != http.StatusOK {
		t.Fatalf("GET offline-sponsor locked invite = %d %s", getOffline.Code, getOffline.Body.String())
	}
	var ctxOffline inviteContextResponse
	_ = json.Unmarshal(getOffline.Body.Bytes(), &ctxOffline)
	if ctxOffline.AllowPick || ctxOffline.BackendSelectionMode != control.BackendSelectionManualRequired || len(ctxOffline.AvailableBackends) != 3 {
		t.Fatalf("offline-sponsor locked invite context: allow_pick=%v mode=%q avail=%+v", ctxOffline.AllowPick, ctxOffline.BackendSelectionMode, ctxOffline.AvailableBackends)
	}

	// Picking available online backend b2 succeeds (no deadlock).
	okPrev := doReq(http.MethodPost, "/v1/telegram/invites/"+invID+"/preview", map[string]any{
		"input":    map[string]any{"value": nativeYAML},
		"backends": []string{"b2"},
	})
	if okPrev.Code != http.StatusOK {
		t.Fatalf("locked invite offline fallback preview failed: %d %s", okPrev.Code, okPrev.Body.String())
	}
	var prevResp invitePreviewResponse
	_ = json.Unmarshal(okPrev.Body.Bytes(), &prevResp)
	if !slices.Equal(prevResp.SelectedBackends, []string{"b2"}) {
		t.Fatalf("fallback preview selected backends = %v, want [b2]", prevResp.SelectedBackends)
	}

	// Exceeding max_backends=1 is still rejected 400.
	if rec := doReq(http.MethodPost, "/v1/telegram/invites/"+invID+"/preview", map[string]any{
		"input":    map[string]any{"value": nativeYAML},
		"backends": []string{"b2", "b3"},
	}); rec.Code != http.StatusBadRequest {
		t.Fatalf("over-limit fallback backends = %d %s, want 400", rec.Code, rec.Body.String())
	}

	// Items lock (!AllowPick) is still enforced even during offline backend fallback!
	if rec := doReq(http.MethodPost, "/v1/telegram/invites/"+invID+"/preview", map[string]any{
		"input":    map[string]any{"value": nativeYAML},
		"backends": []string{"b2"},
		"items":    []string{engine.ItemTCPPing},
	}); rec.Code != http.StatusBadRequest {
		t.Fatalf("locked invite allowed item override during offline backend fallback: %d %s", rec.Code, rec.Body.String())
	}
}
