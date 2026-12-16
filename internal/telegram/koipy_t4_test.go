package telegram

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

func TestSubInfoPrivateAndGroupWithSensitiveDelete(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	setupGroup(t, e)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/with-info":
			w.Header().Set("Subscription-Userinfo", "upload=1073741824; download=2147483648; total=10737418240; expire=1893456000")
			w.Header().Set("Content-Type", "text/yaml")
			_, _ = io.WriteString(w, koipyYAML)
		case "/no-info":
			w.Header().Set("Content-Type", "text/yaml")
			_, _ = io.WriteString(w, koipyYAML)
		default:
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	secretURL := srv.URL + "/with-info?token=supersecret123"
	noInfoURL := srv.URL + "/no-info?token=secret456"

	// 1. Private /subinfo with direct URL.
	reply := e.send(200, "/subinfo "+secretURL)
	for _, want := range []string{"订阅流量概览", "3 GiB / 10 GiB", "7 GiB", "30.0%"} {
		if !strings.Contains(reply, want) {
			t.Fatalf("private /subinfo missing %q:\n%s", want, reply)
		}
	}
	if strings.Contains(e.api.allMessages(), "supersecret123") {
		t.Fatalf("private /subinfo leaked subscription secret:\n%s", e.api.allMessages())
	}

	// 2. Private /traffic replying to a message containing the URL.
	replyMsg := &Message{
		MessageID: 12,
		From:      &User{ID: 200},
		Chat:      Chat{ID: 200, Type: "private"},
		Text:      "/traffic",
		ReplyTo:   &Message{MessageID: 11, From: &User{ID: 200}, Chat: Chat{ID: 200, Type: "private"}, Text: "my sub " + secretURL},
	}
	if err := e.bot.HandleUpdate(ctx, Update{Message: replyMsg}); err != nil {
		t.Fatal(err)
	}
	if got := e.api.lastMessage(); !strings.Contains(got, "订阅流量概览") || !strings.Contains(got, "7 GiB") {
		t.Fatalf("private /traffic reply = %q", got)
	}

	// 3. Private /subinfo when subscription omits Subscription-Userinfo header.
	noInfoReply := e.send(200, "/subinfo "+noInfoURL)
	if !strings.Contains(noInfoReply, "未提供流量信息") || strings.Contains(noInfoReply, "secret456") {
		t.Fatalf("private /subinfo no-info = %q", noInfoReply)
	}

	// 4. English private /subinfo has no Chinese characters.
	if err := e.bot.HandleUpdate(ctx, Update{Message: &Message{
		MessageID: 15,
		From:      &User{ID: 200, LanguageCode: "en-US"},
		Chat:      Chat{ID: 200, Type: "private"},
		Text:      "/subinfo " + secretURL,
	}}); err != nil {
		t.Fatal(err)
	}
	enCard := e.api.cardAt(t, 200, 0)
	if !strings.Contains(enCard.Text, "Subscription Traffic Overview") || hasHan(enCard.Text) {
		t.Fatalf("English /subinfo card = %q", enCard.Text)
	}

	// 5. Group /subinfo@TestBot & /traffic@TestBot automatically queue sensitive deletion.
	groupMsg := &Message{
		MessageID: 301,
		ThreadID:  40,
		From:      &User{ID: 200},
		Chat:      Chat{ID: -10001, Type: "supergroup"},
		Text:      "/subinfo@TestBot " + secretURL,
	}
	if err := e.bot.HandleUpdate(ctx, Update{Message: groupMsg}); err != nil {
		t.Fatal(err)
	}
	gCard := e.api.cardAt(t, -10001, 40)
	if !strings.Contains(gCard.Text, "订阅流量概览") || !strings.Contains(gCard.Text, "3 GiB / 10 GiB") {
		t.Fatalf("group /subinfo card = %q", gCard.Text)
	}
	if strings.Contains(gCard.Text, "supersecret123") {
		t.Fatalf("group /subinfo leaked URL token: %q", gCard.Text)
	}

	// Reply form in group deletes both command message and replied URL message.
	groupReply := &Message{
		MessageID: 303,
		ThreadID:  41,
		From:      &User{ID: 200},
		Chat:      Chat{ID: -10001, Type: "supergroup"},
		Text:      "/traffic@TestBot",
		ReplyTo:   &Message{MessageID: 302, ThreadID: 41, From: &User{ID: 200}, Chat: Chat{ID: -10001, Type: "supergroup"}, Text: secretURL},
	}
	if err := e.bot.HandleUpdate(ctx, Update{Message: groupReply}); err != nil {
		t.Fatal(err)
	}
	e.bot.cleanGroupSources(ctx)
	e.api.mu.Lock()
	deleted := slices.Clone(e.api.deleted)
	e.api.mu.Unlock()
	for _, wantID := range []int64{301, 302, 303} {
		found := false
		for _, d := range deleted {
			if d[0] == -10001 && d[1] == wantID {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("expected group message %d to be deleted, deleted=%+v", wantID, deleted)
		}
	}
}

func TestCheckSlaveSpaceIsolationFilterAndRefresh(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	registerBackend(t, e, "hk-1", "香港节点", false)
	registerBackend(t, e, "b-hidden", "隐藏内部机", true)
	if _, err := e.ctrl.RegisterBackend(ctx, "100", control.BackendInput{
		ID: "jp-off", Name: "日本离线", Kind: model.BackendLocal, State: model.BackendOffline,
	}); err != nil {
		t.Fatal(err)
	}
	setupGroup(t, e) // Group -10001 only has b1 allocated.

	// 1. Private /checkslave as regular user omits hidden backend and shows online/offline summary.
	reply := e.send(200, "/checkslave")
	for _, want := range []string{"后端健康体检", "本地", "香港节点", "日本离线", "1ms"} {
		if !strings.Contains(reply, want) {
			t.Fatalf("user /checkslave missing %q:\n%s", want, reply)
		}
	}
	if strings.Contains(reply, "隐藏内部机") || strings.Contains(reply, "b-hidden") {
		t.Fatalf("hidden backend leaked to regular user:\n%s", reply)
	}
	card := e.api.cardAt(t, 200, 0)
	findButton(t, card, lblRefresh)

	// Refresh button edits card in place.
	e.click(t, 200, card, lblRefresh)
	refreshed := e.api.cardAt(t, 200, 0)
	if refreshed.ID != card.ID || !strings.Contains(refreshed.Text, "后端健康体检") {
		t.Fatalf("refreshed checkslave card = %+v", refreshed)
	}

	// 2. Admin /checkslave sees hidden backend.
	adminReply := e.send(100, "/checkslave")
	if !strings.Contains(adminReply, "隐藏内部机") {
		t.Fatalf("admin /checkslave missing hidden backend:\n%s", adminReply)
	}

	// 3. Query & positional filters.
	hkOnly := e.send(200, "/checkslave?include=香港")
	if !strings.Contains(hkOnly, "香港节点") || strings.Contains(hkOnly, "日本离线") || strings.Contains(hkOnly, "本地") {
		t.Fatalf("filtered /checkslave?include=香港 = %q", hkOnly)
	}
	noOff := e.send(200, "/checkslaves?exclude=离线")
	if strings.Contains(noOff, "日本离线") || !strings.Contains(noOff, "香港节点") {
		t.Fatalf("filtered /checkslaves?exclude=离线 = %q", noOff)
	}
	bySlave := e.send(200, "/checkslave?slave=hk-1")
	if !strings.Contains(bySlave, "香港节点") || strings.Contains(bySlave, "本地") {
		t.Fatalf("filtered /checkslave?slave=hk-1 = %q", bySlave)
	}
	// Repeated ?s=a&s=b performs union filtering matching ?s=a,b.
	multiSlave := e.send(200, "/checkslave?s=b1&s=hk-1")
	if !strings.Contains(multiSlave, "本地") || !strings.Contains(multiSlave, "香港节点") || strings.Contains(multiSlave, "日本离线") {
		t.Fatalf("repeated /checkslave?s=b1&s=hk-1 = %q", multiSlave)
	}
	byPos := e.send(200, "/checkslave 香港")
	if !strings.Contains(byPos, "香港节点") || strings.Contains(byPos, "本地") {
		t.Fatalf("positional /checkslave 香港 = %q", byPos)
	}

	// 4. Group /checkslave@TestBot only exposes group-allocated backends (b1), never personal hk-1 or hidden.
	gMsg := &Message{
		MessageID: 401,
		ThreadID:  50,
		From:      &User{ID: 200},
		Chat:      Chat{ID: -10001, Type: "supergroup"},
		Text:      "/checkslave@TestBot",
	}
	if err := e.bot.HandleUpdate(ctx, Update{Message: gMsg}); err != nil {
		t.Fatal(err)
	}
	gCard := e.api.cardAt(t, -10001, 50)
	if !strings.Contains(gCard.Text, "后端健康体检 · 群空间") || !strings.Contains(gCard.Text, "本地") {
		t.Fatalf("group /checkslave card = %q", gCard.Text)
	}
	if strings.Contains(gCard.Text, "香港节点") || strings.Contains(gCard.Text, "隐藏内部机") {
		t.Fatalf("group /checkslave leaked out-of-group backend:\n%s", gCard.Text)
	}
	findButton(t, gCard, lblRefresh)
	e.click(t, 200, gCard, lblRefresh)
	if after := e.api.cardAt(t, -10001, 50); after.ID != gCard.ID {
		t.Fatalf("group /checkslave refresh did not edit in place: got %d want %d", after.ID, gCard.ID)
	}

	// 5. English user /checkslave has no Chinese UI text.
	if err := e.bot.HandleUpdate(ctx, Update{Message: &Message{
		MessageID: 20,
		From:      &User{ID: 200, LanguageCode: "en-US"},
		Chat:      Chat{ID: 200, Type: "private"},
		Text:      "/checkslave?slave=b1",
	}}); err != nil {
		t.Fatal(err)
	}
	enCard := e.api.cardAt(t, 200, 0)
	if !strings.Contains(enCard.Text, "Backend Health Check") || hasHan(strings.ReplaceAll(enCard.Text, "本地", "")) {
		t.Fatalf("English /checkslave = %q", enCard.Text)
	}
}

func TestSceneShortcutCommandsAndBackendMode(t *testing.T) {
	ctx := context.Background()
	sub := koipySubscription(t)

	t.Run("speed and topo presets in private chat", func(t *testing.T) {
		e := newBotEnv(t, false)
		reply := e.send(200, "/speed "+sub+" 香港")
		if !strings.Contains(reply, "排队中") {
			t.Fatalf("/speed reply = %q", reply)
		}
		task, names := e.lastTask(t)
		if !slices.Equal(names, []string{"香港 01"}) {
			t.Fatalf("/speed nodes = %v", names)
		}
		res, err := e.ctrl.Result(ctx, "200", task.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(res.Selection.Selected, engine.ItemDownload) || res.SortBy != model.SortDownloadDesc {
			t.Fatalf("/speed items=%v sort=%q", res.Selection.Selected, res.SortBy)
		}

		e2 := newBotEnv(t, false)
		// Default b1 has no topology target -> clear actionable error, 0 tasks created.
		if noTopo := e2.send(200, "/topo "+sub); !strings.Contains(noTopo, "拓扑") {
			t.Fatalf("/topo without topology target reply = %q", noTopo)
		}
		if tasks := e2.tasks("200"); len(tasks) != 0 {
			t.Fatalf("unexpected tasks when topology unavailable: %d", len(tasks))
		}
		if _, err := e2.ctrl.RegisterBackend(ctx, "100", control.BackendInput{
			ID: "b-topo", Name: "拓扑机", Kind: model.BackendLocal, State: model.BackendOnline,
			Targets: []engine.Target{
				{Purpose: "latency", URL: "http://127.0.0.1:9"},
				{Purpose: "exit_echo", URL: "http://127.0.0.1:9/ip"},
			},
		}); err != nil {
			t.Fatal(err)
		}
		reply2 := e2.send(200, "/topo?s=b-topo "+sub+" 日本 过期|剩余")
		if !strings.Contains(reply2, "排队中") {
			t.Fatalf("/topo reply = %q", reply2)
		}
		task2, names2 := e2.lastTask(t)
		if !slices.Equal(names2, []string{"日本 06"}) {
			t.Fatalf("/topo nodes = %v", names2)
		}
		res2, err := e2.ctrl.Result(ctx, "200", task2.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(res2.Selection.Selected, engine.ItemExitIP) || slices.Contains(res2.Selection.Selected, engine.ItemDownload) {
			t.Fatalf("/topo items = %v", res2.Selection.Selected)
		}
	})

	t.Run("uspeed rejects backend without upload and succeeds on upload-enabled backend", func(t *testing.T) {
		e := newBotEnv(t, false)
		// Default b1 has no upload target -> /uspeed returns clear actionable notice and submits 0 tasks.
		reply := e.send(200, "/uspeed "+sub)
		if !strings.Contains(reply, "上传测速") {
			t.Fatalf("/uspeed without upload target reply = %q", reply)
		}
		if tasks := e.tasks("200"); len(tasks) != 0 {
			t.Fatalf("unexpected tasks created when upload disabled: %d", len(tasks))
		}

		// Register b-up with upload target and run /uspeed?s=b-up.
		if _, err := e.ctrl.RegisterBackend(ctx, "100", control.BackendInput{
			ID: "b-up", Name: "上传机", Kind: model.BackendLocal, State: model.BackendOnline,
			Targets: []engine.Target{
				{Purpose: "latency", URL: "http://127.0.0.1:9"},
				{Purpose: "upload", URL: "http://127.0.0.1:9/up", SizeBytes: 1024},
			},
		}); err != nil {
			t.Fatal(err)
		}
		okReply := e.send(200, "/uspeed?s=b-up "+sub+" 香港")
		if !strings.Contains(okReply, "排队中") {
			t.Fatalf("/uspeed?s=b-up reply = %q", okReply)
		}
		task, _ := e.lastTask(t)
		res, err := e.ctrl.Result(ctx, "200", task.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(res.Selection.Selected, engine.ItemUpload) || !slices.Equal(res.Backends, []string{"b-up"}) {
			t.Fatalf("/uspeed?s=b-up items=%v backends=%v", res.Selection.Selected, res.Backends)
		}
	})

	t.Run("multi-backend mode via query and /params", func(t *testing.T) {
		e := newBotEnv(t, false)
		if _, err := e.ctrl.RegisterBackend(ctx, "100", control.BackendInput{
			ID: "b2", Name: "二号", Kind: model.BackendLocal, State: model.BackendOnline,
			MaxConcurrentNodes: 8,
			Targets: []engine.Target{
				{Purpose: "latency", URL: "http://127.0.0.1:9"},
				{Purpose: "download", URL: "http://127.0.0.1:9/file", SizeBytes: 1024},
			},
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.ctrl.SaveTaskSettings(ctx, "100", control.TaskSettings{MaxBackends: 2}); err != nil {
			t.Fatal(err)
		}

		// Invalid mode is refused cleanly.
		if bad := e.send(200, "/test?mode=bogus "+sub); !strings.Contains(bad, "不支持的多后端调度模式") {
			t.Fatalf("bad mode reply = %q", bad)
		}

		// /params mode=serial persists and updates card button.
		pCardText := e.send(200, "/params mode=serial")
		if !strings.Contains(pCardText, "多后端调度") || !strings.Contains(pCardText, "串行依次") {
			t.Fatalf("/params mode=serial card = %q", pCardText)
		}
		pCard := e.api.cardAt(t, 200, 0)
		findButton(t, pCard, lblBackendModeSerial)

		// Toggle via button back to parallel.
		e.click(t, 200, pCard, lblBackendModeSerial)
		toggled := e.api.cardAt(t, 200, 0)
		if !strings.Contains(toggled.Text, "并发联测") {
			t.Fatalf("toggled params card = %q", toggled.Text)
		}
		findButton(t, toggled, lblBackendModeParallel)

		// Query ?mode=serial overrides per launch.
		if r := e.send(200, "/test?s=b1,b2&mode=serial "+sub+" 香港"); !strings.Contains(r, "排队中") {
			t.Fatalf("/test?mode=serial reply = %q", r)
		}
		task, _ := e.lastTask(t)
		prev, err := e.ctrl.RetestPreview(ctx, "200", task.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		if prev.Params.BackendMode != model.BackendModeSerial {
			t.Fatalf("submitted BackendMode = %q, want %q", prev.Params.BackendMode, model.BackendModeSerial)
		}
	})

	t.Run("group /topo@TestBot launches directly and cleans sensitive source", func(t *testing.T) {
		e := newBotEnv(t, false)
		if _, err := e.ctrl.RegisterBackend(ctx, "100", control.BackendInput{
			ID: "b1", Name: "本地", Kind: model.BackendLocal, State: model.BackendOnline,
			Targets: []engine.Target{
				{Purpose: "latency", URL: "http://127.0.0.1:9"},
				{Purpose: "exit_echo", URL: "http://127.0.0.1:9/ip"},
			},
		}); err != nil {
			t.Fatal(err)
		}
		setupGroup(t, e)
		msg := &Message{
			MessageID: 501,
			ThreadID:  61,
			From:      &User{ID: 200},
			Chat:      Chat{ID: -10001, Type: "supergroup"},
			Text:      "/topo@TestBot " + sub + " 香港",
		}
		if err := e.bot.HandleUpdate(ctx, Update{Message: msg}); err != nil {
			t.Fatal(err)
		}
		e.bot.cleanGroupSources(ctx)
		jobs, err := e.ctrl.ScopedTasks(ctx, "200", "-10001")
		if err != nil || len(jobs) != 1 {
			t.Fatalf("group /topo tasks = %+v err=%v", jobs, err)
		}
		res, err := e.ctrl.Result(ctx, "200", jobs[0].TaskID)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(res.Selection.Selected, engine.ItemExitIP) || len(res.NodeOrder) != 1 {
			t.Fatalf("group /topo result items=%v nodes=%d", res.Selection.Selected, len(res.NodeOrder))
		}
	})
}

func TestQuickRetestCommandPrivateAndGroupWithOverrides(t *testing.T) {
	ctx := context.Background()
	sub := koipySubscription(t)

	t.Run("private /re empty history, override retest and ephemeral refusal", func(t *testing.T) {
		e := newBotEnv(t, false)
		if _, err := e.ctrl.RegisterBackend(ctx, "100", control.BackendInput{
			ID: "b2", Name: "二号", Kind: model.BackendLocal, State: model.BackendOnline,
			MaxConcurrentNodes: 8,
			Targets: []engine.Target{
				{Purpose: "latency", URL: "http://127.0.0.1:9"},
				{Purpose: "download", URL: "http://127.0.0.1:9/file", SizeBytes: 1024},
			},
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.ctrl.SaveUserPreferences(ctx, "200", control.UserPreferences{DefaultBackends: []string{"b1"}}); err != nil {
			t.Fatal(err)
		}

		// No prior task -> clear guidance.
		if empty := e.send(200, "/re"); !strings.Contains(empty, "暂无可复测") {
			t.Fatalf("empty /re reply = %q", empty)
		}

		// Initial test on b1 with all 6 nodes.
		if first := e.send(200, "/test #fast "+sub); !strings.Contains(first, "排队中") {
			t.Fatalf("first /test reply = %q", first)
		}
		tasks := e.tasks("200")
		if len(tasks) != 1 {
			t.Fatalf("tasks after first run = %d", len(tasks))
		}

		// /re with backend, thread, duration, sort, mode, and positional include/exclude overrides.
		reReply := e.send(200, "/re?s=b2&t=4&d=10&sort=latency_asc&mode=serial 日本 过期|剩余")
		if !strings.Contains(reReply, "排队中") {
			t.Fatalf("/re override reply = %q", reReply)
		}
		tasks = e.tasks("200")
		if len(tasks) != 2 {
			t.Fatalf("tasks after /re = %d, want 2", len(tasks))
		}
		res, err := e.ctrl.Result(ctx, "200", tasks[0].TaskID)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(res.Backends, []string{"b2"}) {
			t.Fatalf("/re backends = %v, want [b2]", res.Backends)
		}
		var names []string
		for _, k := range res.NodeOrder {
			names = append(names, res.NodeNames[k])
		}
		if !slices.Equal(names, []string{"日本 06"}) {
			t.Fatalf("/re nodes = %v, want [日本 06]", names)
		}
		prev, err := e.ctrl.RetestPreview(ctx, "200", tasks[0].TaskID)
		if err != nil {
			t.Fatal(err)
		}
		if prev.Params.Concurrency != 4 || prev.Params.DownloadSeconds != 10 || prev.Params.SortBy != model.SortLatencyAsc || prev.Params.BackendMode != model.BackendModeSerial {
			t.Fatalf("/re params = %+v", prev.Params)
		}

		// Zero-retention (ephemeral) task refuses /re with clear guidance.
		if _, _, err := e.ctrl.SetRetentionDays(ctx, "100", 0); err != nil {
			t.Fatal(err)
		}
		if ephRun := e.send(200, "/test #fast "+sub+" 香港"); !strings.Contains(ephRun, "排队中") {
			t.Fatalf("ephemeral /test reply = %q", ephRun)
		}
		if ephRe := e.send(200, "/re"); !strings.Contains(ephRe, "零存留") {
			t.Fatalf("ephemeral /re reply = %q", ephRe)
		}
	})

	t.Run("group /re@TestBot locates user latest task and applies overrides", func(t *testing.T) {
		e := newBotEnv(t, false)
		setupGroup(t, e)

		// No prior group task.
		emptyMsg := &Message{
			MessageID: 601, ThreadID: 70, From: &User{ID: 200},
			Chat: Chat{ID: -10001, Type: "supergroup"}, Text: "/re@TestBot",
		}
		if err := e.bot.HandleUpdate(ctx, Update{Message: emptyMsg}); err != nil {
			t.Fatal(err)
		}
		if got := e.api.cardAt(t, -10001, 70).Text; !strings.Contains(got, "暂无可复测") {
			t.Fatalf("empty group /re = %q", got)
		}

		// Initial group /test.
		initMsg := &Message{
			MessageID: 602, ThreadID: 71, From: &User{ID: 200},
			Chat: Chat{ID: -10001, Type: "supergroup"}, Text: "/test@TestBot #fast " + sub,
		}
		if err := e.bot.HandleUpdate(ctx, Update{Message: initMsg}); err != nil {
			t.Fatal(err)
		}
		// Group /re with positional filter & mode override.
		reMsg := &Message{
			MessageID: 603, ThreadID: 71, From: &User{ID: 200},
			Chat: Chat{ID: -10001, Type: "supergroup"}, Text: "/re?mode=serial@TestBot 日本 过期|剩余",
		}
		if err := e.bot.HandleUpdate(ctx, Update{Message: reMsg}); err != nil {
			t.Fatal(err)
		}
		jobs, err := e.ctrl.ScopedTasks(ctx, "200", "-10001")
		if err != nil || len(jobs) != 2 {
			t.Fatalf("group tasks after /re = %+v err=%v", jobs, err)
		}
		res, err := e.ctrl.Result(ctx, "200", jobs[0].TaskID)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, k := range res.NodeOrder {
			names = append(names, res.NodeNames[k])
		}
		prev, err := e.ctrl.RetestPreview(ctx, "200", jobs[0].TaskID)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(names, []string{"日本 06"}) || prev.Params.BackendMode != model.BackendModeSerial {
			t.Fatalf("group /re nodes=%v mode=%q", names, prev.Params.BackendMode)
		}
	})
}

func TestProgressCardQueuePositionDisplayZHAndEN(t *testing.T) {
	now := time.Date(2026, 12, 14, 15, 0, 0, 0, time.UTC)
	status := model.TaskStatus{
		TaskID:        "t-q",
		Title:         "节点测速",
		State:         model.TaskPending,
		QueuePosition: 2,
		QueueLength:   3,
		Backends:      []string{"b1"},
		BackendNames:  map[string]string{"b1": "本地"},
		Progress:      model.Progress{NodesTotal: 4},
		CreatedAt:     now,
	}
	view := control.TaskStatusView{TaskStatus: status}

	zhLive := liveStatusView(langZH, view, now)
	if !strings.Contains(zhLive, "排队　第 2/3 位 · 等待空闲执行槽位") {
		t.Fatalf("zh liveStatusView missing queue line:\n%s", zhLive)
	}
	enLive := liveStatusView(langEN, view, now)
	if !strings.Contains(enLive, "Queue: #2/3 in queue · waiting for free slot") || hasHan(strings.ReplaceAll(enLive, "本地", "")) {
		t.Fatalf("en liveStatusView = %q", enLive)
	}

	zhDetail := formatStatusView(langZH, view)
	if !strings.Contains(zhDetail, "排队　第 2/3 位 · 等待空闲执行槽位") {
		t.Fatalf("zh formatStatusView missing queue line:\n%s", zhDetail)
	}
	enDetail := formatStatusView(langEN, view)
	if !strings.Contains(enDetail, "Queue: #2/3 in queue · waiting for free slot") || hasHan(strings.ReplaceAll(enDetail, "本地", "")) {
		t.Fatalf("en formatStatusView = %q", enDetail)
	}

	zhGroup := groupSummaryWithQueue(langZH, model.TaskPending, 4, 0, 0, model.Progress{}, 1, 1, now)
	if !strings.Contains(zhGroup, "排队　第 1 位 · 等待空闲执行槽位") {
		t.Fatalf("zh groupSummaryWithQueue = %q", zhGroup)
	}
	enGroup := groupSummaryWithQueue(langEN, model.TaskPending, 4, 0, 0, model.Progress{}, 1, 1, now)
	if !strings.Contains(enGroup, "Queue: #1 in queue · waiting for free slot") || hasHan(enGroup) {
		t.Fatalf("en groupSummaryWithQueue = %q", enGroup)
	}

	if lbl := taskListLabel(langZH, status); !strings.Contains(lbl, "排队#2") {
		t.Fatalf("zh taskListLabel = %q", lbl)
	}
	if lbl := taskListLabel(langEN, status); !strings.Contains(lbl, "Queue #2") || hasHan(lbl) {
		t.Fatalf("en taskListLabel = %q", lbl)
	}

	// Running tasks do not render queue lines.
	status.State = model.TaskRunning
	view.TaskStatus = status
	if running := liveStatusView(langZH, view, now); strings.Contains(running, "等待空闲执行槽位") {
		t.Fatalf("running liveStatusView still showed queue line:\n%s", running)
	}
}

func TestInviteEventsSSEAuthorizationAndStreaming(t *testing.T) {
	ctx := context.Background()
	e := newBotEnvWithExecutor(t, true, worker.NewLocalExecutor(worker.LocalOptions{StateDir: t.TempDir(), BackendID: "b1"}), func(c *Config) {
		c.PollInterval = time.Hour
	})
	setupGroup(t, e)
	g, _ := e.ctrl.Group(ctx, "-10001")
	g.Policy.PrivateDetails = true
	if _, err := e.ctrl.ConfigureGroup(ctx, "100", g.ID, g.Policy); err != nil {
		t.Fatal(err)
	}

	// Create open group invite.
	msg := &Message{
		MessageID: 90, ThreadID: 55,
		From: &User{ID: 200, FirstName: "Sponsor"},
		Chat: Chat{ID: -10001, Type: "supergroup", Title: "SSE Group"},
		Text: "/invite open",
	}
	if err := e.bot.HandleUpdate(ctx, Update{Message: msg}); err != nil {
		t.Fatal(err)
	}
	card := e.api.cardAt(t, -10001, 55)
	_, invID, _ := strings.Cut(findButton(t, card, "💬 私聊提交").URL, "?start=invite_")

	sess301, err := e.ctrl.TelegramSession(ctx, "301")
	if err != nil {
		t.Fatal(err)
	}
	sess302, err := e.ctrl.TelegramSession(ctx, "302")
	if err != nil {
		t.Fatal(err)
	}
	sess200, err := e.ctrl.TelegramSession(ctx, "200")
	if err != nil {
		t.Fatal(err)
	}
	webAcc, err := e.ctrl.CreateAccount(ctx, "100", control.AccountInput{Username: "sse_unlinked", Password: "password-1234", Grant: false})
	if err != nil {
		t.Fatal(err)
	}
	sessWeb, err := e.ctrl.Login(ctx, webAcc.Username, "password-1234")
	if err != nil {
		t.Fatal(err)
	}

	handler := e.bot.InviteHandler(e.ctrl.HTTPAuthenticator(nil))
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	doJSON := func(method, path string, sess *control.Session, body any) (*http.Response, []byte) {
		t.Helper()
		var rBody io.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			rBody = bytes.NewReader(raw)
		}
		req, err := http.NewRequestWithContext(ctx, method, srv.URL+path, rBody)
		if err != nil {
			t.Fatal(err)
		}
		if sess != nil {
			req.AddCookie(&http.Cookie{Name: control.SessionCookie, Value: sess.Token})
			if method != http.MethodGet {
				req.Header.Set(control.CSRFHeader, sess.CSRF)
				req.Header.Set("Origin", srv.URL)
			}
		}
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp, data
	}

	// Guest 301 claims and submits an invite task.
	if resp, body := doJSON(http.MethodGet, "/v1/telegram/invites/"+invID, &sess301, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("claim invite = %d body=%s", resp.StatusCode, body)
	}
	resp, body := doJSON(http.MethodPost, "/v1/telegram/invites/"+invID+"/submit", &sess301, map[string]any{
		"input":       map[string]any{"value": nativeYAML},
		"preset_kind": "quick",
		"preset_id":   "fast",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("submit invite = %d body=%s", resp.StatusCode, body)
	}
	var subResp inviteSubmitResponse
	if err := json.Unmarshal(body, &subResp); err != nil || subResp.TaskID == "" {
		t.Fatalf("submit response = %s err=%v", body, err)
	}

	// 1. Auth boundaries on /events: unauthenticated (401), unlinked web (403), unrelated member 302 (403/409).
	if r, _ := doJSON(http.MethodGet, "/v1/telegram/invites/"+invID+"/events", nil, nil); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /events = %d, want 401", r.StatusCode)
	}
	if r, b := doJSON(http.MethodGet, "/v1/telegram/invites/"+invID+"/events", &sessWeb, nil); r.StatusCode != http.StatusForbidden {
		t.Fatalf("unlinked web /events = %d body=%s, want 403", r.StatusCode, b)
	}
	if r, b := doJSON(http.MethodGet, "/v1/telegram/invites/"+invID+"/events", &sess302, nil); r.StatusCode != http.StatusForbidden && r.StatusCode != http.StatusConflict {
		t.Fatalf("unrelated guest /events = %d body=%s, want 403/409", r.StatusCode, b)
	}

	// 2. Authorized invitee 301 streams SSE status + done while task dispatches.
	streamCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	sseReq, err := http.NewRequestWithContext(streamCtx, http.MethodGet, srv.URL+"/v1/telegram/invites/"+invID+"/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	sseReq.AddCookie(&http.Cookie{Name: control.SessionCookie, Value: sess301.Token})
	sseResp, err := srv.Client().Do(sseReq)
	if err != nil {
		t.Fatal(err)
	}
	defer sseResp.Body.Close()
	if sseResp.StatusCode != http.StatusOK {
		t.Fatalf("invitee /events status = %d", sseResp.StatusCode)
	}
	if ct := sseResp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("Content-Type = %q", ct)
	}
	if xab := sseResp.Header.Get("X-Accel-Buffering"); xab != "no" {
		t.Fatalf("X-Accel-Buffering = %q, want no", xab)
	}

	// Dispatch the task in background after SSE connection is established.
	go func() {
		time.Sleep(50 * time.Millisecond)
		_ = e.ctrl.DispatchTask(ctx, subResp.TaskID)
	}()

	var gotEvents []string
	scanner := bufio.NewScanner(sseResp.Body)
	for scanner.Scan() {
		line := scanner.Text()
		if ev, ok := strings.CutPrefix(line, "event: "); ok {
			gotEvents = append(gotEvents, strings.TrimSpace(ev))
		}
	}
	if !slices.Contains(gotEvents, control.EventTypeStatus) || !slices.Contains(gotEvents, control.EventTypeDone) {
		t.Fatalf("invitee SSE events = %v, want status and done", gotEvents)
	}

	// 3. Sponsor 200 can also read terminal SSE snapshot + done immediately.
	spResp, spBody := doJSON(http.MethodGet, "/v1/telegram/invites/"+invID+"/events", &sess200, nil)
	if spResp.StatusCode != http.StatusOK {
		t.Fatalf("sponsor /events = %d body=%s", spResp.StatusCode, spBody)
	}
	text := string(spBody)
	if !strings.Contains(text, "event: status") || !strings.Contains(text, "event: done") {
		t.Fatalf("sponsor SSE body = %q", text)
	}
}

func TestPrivateQuickRetestFailurePreservesSessionAndCleansLaunch(t *testing.T) {
	ctx := context.Background()
	sub := koipySubscription(t)
	e := newBotEnv(t, false)

	// Run an initial task so history exists.
	if first := e.send(200, "/test #fast "+sub); !strings.Contains(first, "排队中") {
		t.Fatalf("first /test reply = %q", first)
	}

	// Open an active preview draft in private chat.
	if prevReply := e.send(200, "/preview "+nativeYAML); !strings.Contains(prevReply, "测试预览") {
		t.Fatalf("preview reply = %q", prevReply)
	}
	sessBefore, err := e.bot.loadSession(ctx, "200", 200, "personal")
	if err != nil {
		t.Fatal(err)
	}
	if sessBefore.DraftID == "" || sessBefore.Input == nil {
		t.Fatalf("expected active preview draft before /re failure, got %+v", sessBefore)
	}
	var unusedBefore int
	if err := e.bot.db.QueryRowContext(ctx, "SELECT count(*) FROM tg_launches WHERE task=''").Scan(&unusedBefore); err != nil {
		t.Fatal(err)
	}

	// Invalid /re overrides (?s=unknown and #badpreset) must fail without polluting session or leaking tg_launches.
	if badSlave := e.send(200, "/re?s=nonexistent"); !strings.Contains(badSlave, "未知后端") {
		t.Fatalf("/re?s=nonexistent reply = %q", badSlave)
	}
	if badPreset := e.send(200, "/re #badpreset"); !strings.Contains(badPreset, "未找到方案") {
		t.Fatalf("/re #badpreset reply = %q", badPreset)
	}

	var unusedAfter int
	if err := e.bot.db.QueryRowContext(ctx, "SELECT count(*) FROM tg_launches WHERE task=''").Scan(&unusedAfter); err != nil {
		t.Fatal(err)
	}
	if unusedAfter != unusedBefore {
		t.Fatalf("leaked tg_launches rows: before=%d after=%d", unusedBefore, unusedAfter)
	}
	activeKey, err := e.bot.activeKey(ctx, 200)
	if err != nil || activeKey != "personal" {
		t.Fatalf("activeKey after failed /re = %q err=%v, want personal", activeKey, err)
	}
	sessAfter, err := e.bot.loadSession(ctx, "200", 200, "personal")
	if err != nil {
		t.Fatal(err)
	}
	if sessAfter.DraftID != sessBefore.DraftID || sessAfter.Launch != sessBefore.Launch || sessAfter.Input == nil {
		t.Fatalf("session corrupted after failed /re: before=%+v after=%+v", sessBefore, sessAfter)
	}

	// Subsequent /filter and /preview continue working cleanly on the intact draft.
	if fltReply := e.send(200, "/filter include alpha"); !strings.Contains(fltReply, "测试预览") {
		t.Fatalf("/filter after failed /re = %q", fltReply)
	}
}

func TestQuickRetestQuickPresetUsesHistoricalBackendWithoutSlaveOverride(t *testing.T) {
	ctx := context.Background()
	sub := koipySubscription(t)
	e := newBotEnv(t, false)

	// Default b1 has no upload or topology target; non-default b-full has both.
	if _, err := e.ctrl.RegisterBackend(ctx, "100", control.BackendInput{
		ID: "b-full", Name: "全能机", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{
			{Purpose: "latency", URL: "http://127.0.0.1:9"},
			{Purpose: "download", URL: "http://127.0.0.1:9/file", SizeBytes: 1024},
			{Purpose: "upload", URL: "http://127.0.0.1:9/up", SizeBytes: 1024},
			{Purpose: "exit_echo", URL: "http://127.0.0.1:9/ip"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ctrl.SaveUserPreferences(ctx, "200", control.UserPreferences{DefaultBackends: []string{"b1"}}); err != nil {
		t.Fatal(err)
	}

	// 1. Run initial task on non-default b-full.
	if r := e.send(200, "/test?s=b-full #fast "+sub+" 香港"); !strings.Contains(r, "排队中") {
		t.Fatalf("initial /test?s=b-full reply = %q", r)
	}
	// /re #uspeed (without ?s=) must evaluate uspeed against b-full and succeed.
	if r := e.send(200, "/re #uspeed"); !strings.Contains(r, "排队中") {
		t.Fatalf("/re #uspeed on b-full history reply = %q", r)
	}
	tasks := e.tasks("200")
	resUp, err := e.ctrl.Result(ctx, "200", tasks[0].TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(resUp.Backends, []string{"b-full"}) || !slices.Contains(resUp.Selection.Selected, engine.ItemUpload) {
		t.Fatalf("/re #uspeed backends=%v items=%v", resUp.Backends, resUp.Selection.Selected)
	}

	// /re #topo (without ?s=) must evaluate topology against b-full and succeed.
	if r := e.send(200, "/re #topo"); !strings.Contains(r, "排队中") {
		t.Fatalf("/re #topo on b-full history reply = %q", r)
	}
	tasks = e.tasks("200")
	resTopo, err := e.ctrl.Result(ctx, "200", tasks[0].TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(resTopo.Backends, []string{"b-full"}) || !slices.Contains(resTopo.Selection.Selected, engine.ItemExitIP) {
		t.Fatalf("/re #topo backends=%v items=%v", resTopo.Backends, resTopo.Selection.Selected)
	}

	// 2. Run a task on b1 (lacks upload/topology) -> /re #uspeed (without ?s=) must refuse cleanly.
	if r := e.send(200, "/test?s=b1 #fast "+sub+" 香港"); !strings.Contains(r, "排队中") {
		t.Fatalf("/test?s=b1 reply = %q", r)
	}
	if r := e.send(200, "/re #uspeed"); !strings.Contains(r, "上传测速") {
		t.Fatalf("/re #uspeed on b1 history should fail cleanly, got %q", r)
	}
}

type blockingFakeExecutor struct {
	*fakeExecutor
	started chan string
	release chan struct{}
}

func (b *blockingFakeExecutor) Run(ctx context.Context, req worker.ExecRequest) (worker.ExecResult, error) {
	select {
	case b.started <- req.TaskID:
	default:
	}
	select {
	case <-b.release:
	case <-ctx.Done():
		return worker.ExecResult{}, ctx.Err()
	}
	return b.fakeExecutor.Run(ctx, req)
}

func TestGroupInitialProgressCardShowsQueuePosition(t *testing.T) {
	ctx := context.Background()
	sub := koipySubscription(t)
	exec := &blockingFakeExecutor{
		fakeExecutor: &fakeExecutor{},
		started:      make(chan string, 4),
		release:      make(chan struct{}),
	}
	api := newFakeTelegram(t)
	ctrl, err := control.New(control.Config{
		Path:                 filepath.Join(t.TempDir(), "queue.db"),
		Admins:               []string{"100"},
		AutoDispatch:         true,
		DisableGeoAutoUpdate: true,
		ExecutorFor: func(backend control.Backend) (worker.Executor, error) {
			return exec, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ctrl.RegisterBackend(ctx, "100", control.BackendInput{
		ID: "b1", Name: "本地", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{
			{Purpose: "latency", URL: "http://127.0.0.1:9"},
			{Purpose: "download", URL: "http://127.0.0.1:9/file", SizeBytes: 1024},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := ctrl.CreateUser(ctx, "100", control.UserInput{ID: "200", Name: "user"}); err != nil {
		t.Fatal(err)
	}
	if _, err := ctrl.Grant(ctx, "100", "200"); err != nil {
		t.Fatal(err)
	}
	if _, err := ctrl.SaveTaskSettings(ctx, "100", control.TaskSettings{
		MaxBackends:        1,
		MaxConcurrentTasks: 1,
	}); err != nil {
		t.Fatal(err)
	}

	client := NewClient(testToken, api.server.Client())
	client.BaseURL = api.server.URL
	bot, err := New(Config{
		Controller:        ctrl,
		Client:            client,
		PollInterval:      time.Hour,
		DisableAutoReport: true,
		MemberCacheTTL:    -1,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		close(exec.release)
		bot.Close()
		_ = ctrl.Close()
	})
	e := &botEnv{t: t, ctrl: ctrl, bot: bot, api: api}
	setupGroup(t, e)
	ctrl.Start()

	// Task 1 occupies the single scheduler slot (it may already transition from
	// queued to running before the initial reply card is rendered).
	if r := e.send(200, "/test #fast "+sub+" 香港"); !strings.Contains(r, "排队中") && !strings.Contains(r, "检测中") {
		t.Fatalf("first task reply = %q", r)
	}
	select {
	case <-exec.started:
	case <-time.After(3 * time.Second):
		t.Fatal("first task did not start in scheduler")
	}

	// Task 2 submitted in group must be queued and its INITIAL topic progress card must show queue position immediately.
	gMsg := &Message{
		MessageID: 701,
		ThreadID:  81,
		From:      &User{ID: 200},
		Chat:      Chat{ID: -10001, Type: "supergroup"},
		Text:      "/test@TestBot #fast " + sub + " 香港",
	}
	if err := e.bot.HandleUpdate(ctx, Update{Message: gMsg}); err != nil {
		t.Fatal(err)
	}
	card := e.api.cardAt(t, -10001, 81)
	if !strings.Contains(card.Text, "排队　第 1 位 · 等待空闲执行槽位") {
		t.Fatalf("initial group progress card missing queue position:\n%s", card.Text)
	}
}

func TestGroupPersonalQuickRetestPersistsNotesOnPrivateProgressCard(t *testing.T) {
	ctx := context.Background()
	sub := koipySubscription(t)
	e := newBotEnv(t, false)
	setupGroup(t, e)

	// Disable group's enabled backends so group /test falls back to personal quota.
	g, err := e.ctrl.Group(ctx, "-10001")
	if err != nil {
		t.Fatal(err)
	}
	g.Policy.Backends = []string{}
	if _, err := e.ctrl.ConfigureGroup(ctx, "100", g.ID, g.Policy); err != nil {
		t.Fatal(err)
	}

	initMsg := &Message{
		MessageID: 801,
		ThreadID:  91,
		From:      &User{ID: 200},
		Chat:      Chat{ID: -10001, Type: "supergroup"},
		Text:      "/test@TestBot #fast " + sub + " 香港",
	}
	if err := e.bot.HandleUpdate(ctx, Update{Message: initMsg}); err != nil {
		t.Fatal(err)
	}

	// Group /re with unknown param key produces a note that must appear on the bound private progress card.
	reMsg := &Message{
		MessageID: 802,
		ThreadID:  91,
		From:      &User{ID: 200},
		Chat:      Chat{ID: -10001, Type: "supergroup"},
		Text:      "/re?foo=bar@TestBot",
	}
	if err := e.bot.HandleUpdate(ctx, Update{Message: reMsg}); err != nil {
		t.Fatal(err)
	}
	dmCard := e.api.cardAt(t, 200, 0)
	if !strings.Contains(dmCard.Text, "已忽略未知参数") || !strings.Contains(dmCard.Text, "foo") {
		t.Fatalf("private progress card missing group-personal /re notes:\n%s", dmCard.Text)
	}
}
