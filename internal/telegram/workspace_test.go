package telegram

import (
	"context"
	"encoding/json"
	"github.com/tideecho/tideecho/internal/control"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func (f *fakeTelegram) cardAt(t *testing.T, chat, thread int64) sentMessage {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.messages) - 1; i >= 0; i-- {
		m := f.messages[i]
		if m.ChatID == chat && m.ThreadID == thread {
			return m
		}
	}
	t.Fatalf("missing card in chat %d topic %d", chat, thread)
	return sentMessage{}
}
func findButton(t *testing.T, c sentMessage, label string) button {
	t.Helper()
	for _, row := range c.Markup.Rows {
		for _, b := range row {
			if b.Text == label {
				return b
			}
		}
	}
	t.Fatalf("missing button %s on %q %+v", label, c.Text, c.Markup.Rows)
	return button{}
}
func (e *botEnv) click(t *testing.T, user int64, c sentMessage, label string) {
	t.Helper()
	bt := findButton(t, c, label)
	err := e.bot.HandleUpdate(context.Background(), Update{CallbackQuery: &CallbackQuery{ID: "callback", From: &User{ID: user}, Message: &Message{MessageID: c.ID, Chat: Chat{ID: c.ChatID}, ThreadID: c.ThreadID}, Data: bt.Data}})
	if err != nil {
		t.Fatal(err)
	}
}
func (e *botEnv) groupSend(t *testing.T, tg, thread int64, text string) {
	t.Helper()
	err := e.bot.HandleUpdate(context.Background(), Update{Message: &Message{From: &User{ID: tg}, MessageID: 50, Chat: Chat{ID: -10001, Type: "supergroup"}, ThreadID: thread, Text: text}})
	if err != nil {
		t.Fatal(err)
	}
}
func setupGroup(t *testing.T, e *botEnv) {
	t.Helper()
	_, err := e.ctrl.AllocateGroup(context.Background(), "100", control.GroupAllocation{ID: "-10001", Name: "测试群", Enabled: true, Backends: []string{"b1"}, Limits: control.GroupLimits{Tasks: 20, UploadBytes: 0, DownloadBytes: 50000}})
	if err != nil {
		t.Fatal(err)
	}
}
func (e *botEnv) launchFor(t *testing.T, user, thread int64, label string) string {
	t.Helper()
	ctx := context.Background()
	actor, err := e.ctrl.ResolveTelegram(ctx, strconv.FormatInt(user, 10))
	if err != nil {
		t.Fatal(err)
	}
	msg, err := e.bot.client.sendCard(ctx, -10001, thread, hb(tr(langZH, "新测试")), nil)
	if err != nil {
		t.Fatal(err)
	}
	kind := "group"
	if label == lblMyQuota {
		kind = "personal"
	}
	if err := e.bot.chooseGroup(ctx, launch{ID: nonce(), Actor: actor, TGID: user, Chat: -10001, Thread: thread, Card: msg.MessageID}, kind, "", langZH); err != nil {
		t.Fatal(err)
	}
	target := findButton(t, e.api.cardAt(t, -10001, thread), lblDMFill).URL
	_, code, ok := strings.Cut(target, "?start=launch_")
	if !ok {
		t.Fatal(target)
	}
	return code
}
func TestTopicInputsAndPrivateDraftRemainIsolated(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	setupGroup(t, e)
	for _, txt := range []string{"普通聊天", "/test@different_bot", nativeYAML} {
		e.groupSend(t, 200, 19, txt)
	}
	if got := e.api.allMessages(); got != "" {
		t.Fatalf("unaddressed group traffic: %s", got)
	}
	e.send(200, "/preview "+nativeYAML)
	personal := e.api.cardAt(t, 200, 0)
	c1 := e.launchFor(t, 200, 19, "🏢 本群额度")
	c2 := e.launchFor(t, 301, 29, "🏢 本群额度") // No personal grant or existing account.
	e.send(200, "/start launch_"+c1)
	e.send(200, strings.ReplaceAll(nativeYAML, "US Node", "secret-a"))
	confirm := e.api.cardAt(t, 200, 0)
	e.click(t, 301, confirm, lblLaunch)
	e.click(t, 200, confirm, lblLaunch)
	e.click(t, 200, confirm, lblLaunch)
	e.send(301, "/start launch_"+c2)
	e.send(301, strings.ReplaceAll(nativeYAML, "US Node", "secret-b"))
	e.click(t, 301, e.api.cardAt(t, 301, 0), lblLaunch)
	e.click(t, 200, personal, "🚀 立即开测")
	my, err := e.ctrl.ScopedTasks(ctx, "200", "")
	if err != nil || len(my) != 1 {
		t.Fatalf("personal tasks=%v err=%v", my, err)
	}
	group, err := e.ctrl.ScopedTasks(ctx, "301", "-10001")
	if err != nil || len(group) != 2 {
		t.Fatalf("group tasks=%v err=%v; msgs=%s", group, err, e.api.allMessages())
	}
	for _, job := range group {
		e.dispatch(job.TaskID)
	}
	e.bot.drain(ctx)
	for _, pair := range []struct {
		source string
		thread int64
	}{{c1, 19}, {c2, 29}} {
		l, err := e.bot.readLaunch(ctx, pair.source)
		if err != nil || l.Task == "" || l.Thread != pair.thread {
			t.Fatalf("launch=%v err=%v", l, err)
		}
		text := e.api.cardAt(t, -10001, pair.thread).Text
		if !strings.Contains(text, "节点 4") || strings.Contains(text, "secret") || strings.Contains(text, l.Task) {
			t.Fatalf("topic summary = %q", text)
		}
	}
}
func TestMiniAppLaunchChecksOwnerMembershipAndOriginalTarget(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	setupGroup(t, e)
	code := e.launchFor(t, 200, 123, "🏢 本群额度")
	read := func(actor string) int {
		h := e.bot.LaunchHandler(func(*http.Request) (string, bool) { return actor, true })
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/v1/telegram/launch/"+code, nil))
		return w.Code
	}
	if read("301") != 403 || read("200") != 200 {
		t.Fatal("forwarded launch was not isolated")
	}
	e.api.mu.Lock()
	e.api.nonMember = map[int64]bool{200: true}
	e.api.mu.Unlock()
	if read("200") != 403 {
		t.Fatal("departed member still resolved launch")
	}
	e.api.mu.Lock()
	e.api.nonMember = nil
	e.api.mu.Unlock()
	p, err := e.ctrl.Preview(ctx, "200", control.PreviewRequest{GroupID: "-10001", ContinuationID: code, Input: control.InputRequest{Value: nativeYAML}, Items: []string{"latency.tcp"}, Backends: []string{"b1"}})
	if err != nil {
		t.Fatal(err)
	}
	status, err := e.ctrl.Submit(ctx, "200", control.SubmitRequest{DraftID: p.DraftID, Revision: p.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if read("200") != 403 {
		t.Fatal("consumed launch reopened")
	}
	e.dispatch(status.TaskID)
	e.api.mu.Lock()
	e.api.failEdit = true
	e.api.mu.Unlock()
	e.bot.drain(ctx)
	var st string
	var topic int64
	if err = e.bot.db.QueryRow("SELECT state,thread FROM tg_delivery WHERE task=?", status.TaskID).Scan(&st, &topic); err != nil || st != "failed" || topic != 123 {
		t.Fatalf("closed topic=%s %d %v", st, topic, err)
	}
	if _, err = e.ctrl.Result(ctx, "200", status.TaskID); err != nil {
		t.Fatal(err)
	}
}
func TestPagedDeliveryRetriesOnlyUnsentPageAfterRateLimit(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false, pagedReportConfig)
	e.send(200, nativeYAML)
	e.send(200, "/items latency.tcp")
	e.send(200, "/run")
	id := e.tasks("200")[0].TaskID
	e.dispatch(id)
	e.api.mu.Lock()
	e.api.mediaGroupFault = true
	e.api.photoFault = 2
	e.api.photoCode = 429
	e.api.mu.Unlock()
	e.bot.drain(ctx)
	if n := e.api.photoCount(); n != 1 {
		t.Fatalf("first pass delivered %d", n)
	}
	e.bot.Close()
	next, err := New(e.bot.cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	next.drain(ctx)
	if n := e.api.photoCount(); n != 1 {
		t.Fatalf("rate limit bypassed: %d", n)
	}
	time.Sleep(1100 * time.Millisecond)
	next.drain(ctx)
	if n := e.api.photoCount(); n != 4 {
		t.Fatalf("after restart got %d pages", n)
	}
	for i := range 4 {
		if !strings.Contains(e.api.photo(i).Filename, "-"+strconv.Itoa(i+1)+".png") {
			t.Fatal("duplicate or missing page")
		}
	}
}

func TestPersonalShareRequiresExplicitOwnerConsent(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	setupGroup(t, e)
	code := e.launchFor(t, 200, 71, "👤 我的额度")
	e.send(200, "/start launch_"+code)
	e.send(200, "/preview "+nativeYAML)
	e.send(200, "/items latency.tcp")
	e.send(200, "/run")
	task := e.tasks("200")[0].TaskID
	e.dispatch(task)
	e.bot.drain(ctx)
	if got := e.api.cardAt(t, -10001, 71).Text; strings.Contains(got, "节点 4") {
		t.Fatalf("personal result leaked to group: %q", got)
	}
	card := e.api.cardAt(t, 200, 0)
	e.click(t, 301, card, lblShare)
	if got := e.api.cardAt(t, -10001, 71).Text; strings.Contains(got, "节点 4") {
		t.Fatalf("foreign callback shared personal result: %q", got)
	}
	e.click(t, 200, card, lblShare)
	got := e.api.cardAt(t, -10001, 71).Text
	if !strings.Contains(got, "节点 4") || strings.Contains(got, task) || strings.Contains(got, "US Node") {
		t.Fatalf("shared summary %q", got)
	}
}

func TestUncertainPageRemainsManualAfterRestart(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false, pagedReportConfig)
	e.send(200, nativeYAML)
	e.send(200, "/items latency.tcp")
	e.send(200, "/run")
	task := e.tasks("200")[0].TaskID
	e.dispatch(task)
	e.api.mu.Lock()
	e.api.mediaGroupFault = true
	e.api.photoFault, e.api.photoCode = 2, 500
	e.api.mu.Unlock()
	e.bot.drain(ctx)
	next, err := New(e.bot.cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	next.drain(ctx)
	if e.api.photoCount() != 1 || !strings.Contains(next.deliveryNote(ctx, langZH, "200", task), "不确定") {
		t.Fatalf("automatic replay or missing status: %v", e.api.photoCount())
	}
	e.click(t, 200, e.api.cardAt(t, 200, 0), "📥 获取报告")
	e.click(t, 200, e.api.cardAt(t, 200, 0), "📄 第 2 页 (2–2)")
	if e.api.photoCount() != 2 || !strings.Contains(e.api.photo(1).Filename, "-2.png") {
		t.Fatal("manual page selection did not deliver the requested page")
	}
}

func TestGroupCardCannotSwitchResourceOnReplay(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	setupGroup(t, e)
	msg, err := e.bot.client.sendCard(ctx, -10001, 79, hb("新测试"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.bot.chooseGroup(ctx, launch{ID: nonce(), Actor: "200", TGID: 200, Chat: -10001, Thread: 79, Card: msg.MessageID}, "personal", "", langZH); err != nil {
		t.Fatal(err)
	}
	first := findButton(t, e.api.cardAt(t, -10001, 79), lblDMFill)
	if err := e.bot.chooseGroup(ctx, launch{ID: nonce(), Actor: "200", TGID: 200, Chat: -10001, Thread: 79, Card: msg.MessageID}, "group", "", langZH); err != nil {
		t.Fatal(err)
	}
	after := findButton(t, e.api.cardAt(t, -10001, 79), lblDMFill)
	var n int
	if err := e.bot.db.QueryRowContext(ctx, "SELECT count(*) FROM tg_launches WHERE card=? AND chat=?", msg.MessageID, int64(-10001)).Scan(&n); err != nil || n != 1 || first.URL != after.URL {
		t.Fatalf("origin has %d launches: %v", n, err)
	}
}

func TestPollingRecoversAfterTransientFailure(t *testing.T) {
	e := newBotEnv(t, false)
	e.api.pollFault = true
	e.api.queueUpdate(Update{UpdateID: 12, Message: &Message{From: &User{ID: 200}, Chat: Chat{ID: 200}, Text: "/whoami"}})
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- e.bot.Run(ctx) }()
	for e.bot.Offset() < 13 && ctx.Err() == nil {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil || e.bot.Offset() != 13 || !strings.Contains(e.api.allMessages(), "用户 ID：<code>200</code>") {
		t.Fatalf("restart-free recovery offset=%d error=%v", e.bot.Offset(), err)
	}
}

func TestTelegramLinkButtonVerifiesBothParticipants(t *testing.T) {
	e := newBotEnv(t, false)
	ctx := context.Background()
	account, err := e.ctrl.CreateAccount(ctx, "100", control.AccountInput{Username: "browser-user", Password: "a-strong-password", Grant: true})
	if err != nil {
		t.Fatal(err)
	}
	challenge, err := e.ctrl.BeginTelegramLink(ctx, account.ID, "200")
	if err != nil {
		t.Fatal(err)
	}
	e.send(200, "/link "+challenge.Code)
	card := e.api.cardAt(t, 200, 0)
	if !strings.Contains(card.Text, "browser-user") {
		t.Fatal(card.Text)
	}
	e.click(t, 301, card, lblConfirmLink)
	if err = e.ctrl.FinishTelegramLink(ctx, account.ID, challenge.Code); !control.IsCode(err, control.CodeForbidden) {
		t.Fatalf("accepted forwarded button, err=%v", err)
	}
	e.click(t, 200, card, lblConfirmLink)
	before, err := e.ctrl.ResolveTelegram(ctx, "200")
	if err != nil || before != "200" {
		t.Fatalf("linked before browser confirmation: %s %v", before, err)
	}
	if err = e.ctrl.FinishTelegramLink(ctx, account.ID, challenge.Code); err != nil {
		t.Fatal(err)
	}
	after, err := e.ctrl.ResolveTelegram(ctx, "200")
	if err != nil || after != account.ID {
		t.Fatalf("wrong bound identity: %s %v", after, err)
	}
}

func TestContinuationRestoresLatestDraftInBothClients(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	setupGroup(t, e)
	code := e.launchFor(t, 200, 53, "🏢 本群额度")
	p, err := e.ctrl.Preview(ctx, "200", control.PreviewRequest{GroupID: "-10001", ContinuationID: code, Input: control.InputRequest{Value: nativeYAML}, Items: []string{"latency.tcp"}, Backends: []string{"b1"}})
	if err != nil {
		t.Fatal(err)
	}
	e.send(200, "/start launch_"+code)
	e.click(t, 200, e.api.cardAt(t, 200, 0), "🧪 检测项目")
	e.click(t, 200, e.api.cardAt(t, 200, 0), "🪶 轻量检查")
	var launchInfo struct {
		Draft string `json:"draft_id"`
	}
	w := httptest.NewRecorder()
	e.bot.LaunchHandler(func(*http.Request) (string, bool) { return "200", true }).ServeHTTP(w, httptest.NewRequest("GET", "/v1/telegram/launch/"+code, nil))
	if err = json.Unmarshal(w.Body.Bytes(), &launchInfo); err != nil || launchInfo.Draft != p.DraftID {
		t.Fatalf("resumed wrong draft: %v %s", err, w.Body.String())
	}
	resumed, err := e.ctrl.Draft(ctx, "200", launchInfo.Draft)
	if err != nil || resumed.Revision <= p.Revision || resumed.Recognized != p.Recognized {
		t.Fatalf("revision=%v err=%v", resumed.Revision, err)
	}
}

func TestCapabilityCardsKeepUnknownSeparateFromUnavailable(t *testing.T) {
	e := newBotEnv(t, false)
	ctx := context.Background()
	s := &session{Actor: "200", TGID: 200, ChatID: 200, Key: "personal", Version: 1}
	p := control.Preview{BackendItems: map[string]map[string]string{"b1": {"latency.tcp": "available", "speed.upload": "unavailable"}, "b2": {"latency.tcp": "unknown"}}}
	s.LastPreview = p
	if err := e.bot.saveSession(ctx, s, true); err != nil {
		t.Fatal(err)
	}
	if err := e.bot.previewCard(ctx, s, p, ""); err != nil {
		t.Fatal(err)
	}
	e.click(t, 200, e.api.cardAt(t, 200, 0), "📡 后端能力")
	card := e.api.cardAt(t, 200, 0)
	if !strings.Contains(card.Text, "speed.upload · 不可用") || !strings.Contains(card.Text, "latency.tcp · 可用") {
		t.Fatal(card.Text)
	}
	e.click(t, 200, card, lblNextBackend)
	card = e.api.cardAt(t, 200, 0)
	if !strings.Contains(card.Text, "latency.tcp · 未知") {
		t.Fatal(card.Text)
	}
	e.click(t, 200, card, "← 返回")
	findButton(t, e.api.cardAt(t, 200, 0), "📡 后端能力")
}

// clickAs taps a button as a specific Telegram user (with language code).
func (e *botEnv) clickAs(t *testing.T, user *User, c sentMessage, label string) {
	t.Helper()
	bt := findButton(t, c, label)
	err := e.bot.HandleUpdate(context.Background(), Update{CallbackQuery: &CallbackQuery{ID: "callback", From: user, Message: &Message{MessageID: c.ID, Chat: Chat{ID: c.ChatID}, ThreadID: c.ThreadID}, Data: bt.Data}})
	if err != nil {
		t.Fatal(err)
	}
}

func TestQuotaExceededRepliesNameBackendAndResource(t *testing.T) {
	e := newBotEnv(t, false)
	ctx := context.Background()
	if _, err := e.ctrl.SetQuota(ctx, "100", control.QuotaInput{Scope: "u:200", BackendID: "b1", Limits: control.GroupLimits{Tasks: 0, UploadBytes: -1, DownloadBytes: -1}}); err != nil {
		t.Fatal(err)
	}
	_, err := e.ctrl.Submit(ctx, "200", control.SubmitRequest{Input: control.InputRequest{Kind: "native_yaml", Value: "proxies:\n  - {name: a, type: socks5, server: 127.0.0.1, port: 1080}\n"}, Items: []string{"latency.tcp"}, Backends: []string{"b1"}})
	if !control.IsCode(err, control.CodeQuotaExceeded) {
		t.Fatalf("want quota_exceeded, got %v", err)
	}
	if err = e.bot.replyControlError(ctx, 200, err); err != nil {
		t.Fatal(err)
	}
	if got := e.api.lastMessage(); !strings.Contains(got, "后端 本地") || !strings.Contains(got, "任务数") {
		t.Fatalf("zh reply %q", got)
	}
	e.bot.rememberLang(ctx, 200, langEN)
	cases := map[control.QuotaExceeded]string{
		{LimitKind: control.QuotaLimitBackend, BackendID: "b1", BackendName: "Tokyo", Resource: control.QuotaResourceDownload}:    "Backend Tokyo has not enough total download traffic quota",
		{LimitKind: control.QuotaLimitScopeBackend, BackendID: "b1", BackendName: "Tokyo", Resource: control.QuotaResourceUpload}: "not enough upload traffic quota on backend Tokyo",
		{LimitKind: control.QuotaLimitScope, Resource: control.QuotaResourceTasks}:                                                "This space has not enough task quota",
	}
	for details, want := range cases {
		err := &control.RequestError{Code: control.CodeQuotaExceeded, Message: "x", Details: details}
		if e := e.bot.replyControlError(ctx, 200, err); e != nil {
			t.Fatal(e)
		}
		if got := e.api.lastMessage(); !strings.Contains(got, want) {
			t.Fatalf("en reply %q, want %q", got, want)
		}
	}
	preview := control.Preview{Usage: control.UsageView{Remaining: control.GroupLimits{Tasks: -1, UploadBytes: -1, DownloadBytes: -1}, Backends: []control.BackendQuotaView{
		{ID: "b1", Name: "Tokyo", Remaining: control.GroupLimits{Tasks: 2, UploadBytes: -1, DownloadBytes: 1 << 20}},
		{ID: "b2", Name: "Free", Remaining: control.GroupLimits{Tasks: -1, UploadBytes: -1, DownloadBytes: -1}},
	}}}
	text := formatPreview(langZH, preview)
	if !strings.Contains(text, "后端额度　Tokyo") || strings.Contains(text, "Free") {
		t.Fatalf("preview %q", text)
	}
}
