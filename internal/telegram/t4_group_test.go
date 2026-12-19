package telegram

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
)

// groupMsg delivers one group message with its own message ID.
func (e *botEnv) groupMsg(t *testing.T, m *Message) {
	t.Helper()
	if m.Chat.ID == 0 {
		m.Chat = Chat{ID: -10001, Type: "supergroup"}
	}
	if err := e.bot.HandleUpdate(context.Background(), Update{Message: m}); err != nil {
		t.Fatal(err)
	}
}

// pendingDelete returns the queued deletion of one group message.
func (e *botEnv) pendingDelete(t *testing.T, chat, msg int64) (next, warn, submitter int64, ok bool) {
	t.Helper()
	err := e.bot.db.QueryRow("SELECT next,warn,submitter FROM tg_source_deletes WHERE chat=? AND message=?", chat, msg).Scan(&next, &warn, &submitter)
	return next, warn, submitter, err == nil
}

func (e *botEnv) countRows(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := e.bot.db.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestMentionRoutesByContent: "@bot" alone invites, "@bot <nodes>" tests and
// "@bot <other text>" answers with a self-cleaning usage notice without
// creating an invitation.
func TestMentionRoutesByContent(t *testing.T) {
	e := newBotEnv(t, false)
	setupGroup(t, e)
	user := &User{ID: 200}

	e.groupMsg(t, &Message{MessageID: 10, From: user, ThreadID: 1, Text: "@TestBot 你好"})
	notice := e.api.cardAt(t, -10001, 1)
	if !strings.Contains(notice.Text, "群内用法") || !strings.Contains(notice.Text, "/invite@testbot") || len(notice.Markup.Rows) != 0 {
		t.Fatalf("usage notice = %+v", notice)
	}
	if n := e.countRows(t, "SELECT count(*) FROM tg_invites"); n != 0 {
		t.Fatalf("@bot text created %d invitations", n)
	}
	if next, warn, _, ok := e.pendingDelete(t, -10001, notice.ID); !ok || warn != 0 || next < e.bot.now().Add(50*time.Second).Unix() {
		t.Fatalf("usage notice cleanup next=%d warn=%d ok=%v", next, warn, ok)
	}
	// "@bot open" is no longer an invitation filter either.
	e.groupMsg(t, &Message{MessageID: 11, From: user, ThreadID: 2, Text: "@TestBot 香港 日本"})
	if c := e.api.cardAt(t, -10001, 2); !strings.Contains(c.Text, "群内用法") {
		t.Fatalf("filter words = %q", c.Text)
	}

	e.groupMsg(t, &Message{MessageID: 12, From: user, ThreadID: 3, Text: "@TestBot " + nativeYAML})
	live := e.api.cardAt(t, -10001, 3)
	if !strings.Contains(live.Text, "⏳ 排队中") || !strings.Contains(live.Text, "节点 4") {
		t.Fatalf("@bot nodes = %q", live.Text)
	}
	findButton(t, live, lblStop)

	// A reply to a member's subscription is a test of that subscription (deletes source & tries direct launch).
	e.groupMsg(t, &Message{MessageID: 14, From: user, ThreadID: 4, Text: "@TestBot",
		ReplyTo: &Message{MessageID: 13, From: &User{ID: 301}, ThreadID: 4, Text: nativeYAML}})
	if c := e.api.cardAt(t, -10001, 4); !strings.Contains(c.Text, "⏳ 排队中") {
		t.Fatalf("@bot reply to subscription = %q", c.Text)
	}

	e.groupMsg(t, &Message{MessageID: 15, From: user, ThreadID: 5, Text: "@TestBot"})
	if c := e.api.cardAt(t, -10001, 5); !strings.Contains(c.Text, "测试邀请") {
		t.Fatalf("@bot alone = %q", c.Text)
	}
	if n := e.countRows(t, "SELECT count(*) FROM tg_invites"); n != 1 {
		t.Fatalf("@bot alone created %d invitations", n)
	}

	// Mentions of another bot stay silent.
	before := e.api.count()
	e.groupMsg(t, &Message{MessageID: 16, From: user, ThreadID: 6, Text: "@OtherBot hi"})
	if e.api.count() != before {
		t.Fatal("answered a mention of another bot")
	}
}

// TestBareGroupTestHintsOnceAndKeepsTheMessage answers a group /test
// without @bot with a self-cleaning usage notice at most once per group in
// ten minutes. The message may belong to another bot (koipy), so it is never
// deleted; a subscription in it only makes the notice ask the sender to
// delete it.
func TestBareGroupTestHintsOnceAndKeepsTheMessage(t *testing.T) {
	e := newBotEnv(t, false)
	now := time.Now()
	e.bot.now = func() time.Time { return now }
	// Not allocated: stay silent.
	e.groupMsg(t, &Message{MessageID: 20, From: &User{ID: 200}, Text: "/test https://example.com/sub"})
	if e.api.count() != 0 {
		t.Fatalf("unallocated group answered: %s", e.api.allMessages())
	}
	setupGroup(t, e)

	e.groupMsg(t, &Message{MessageID: 21, From: &User{ID: 200}, ThreadID: 7, Text: "/test https://example.com/sub?token=secret"})
	hint := e.api.cardAt(t, -10001, 7)
	if !strings.Contains(hint.Text, "/test@testbot") || !strings.Contains(hint.Text, "请自行删除") || strings.Contains(hint.Text, "secret") {
		t.Fatalf("bare /test hint = %q", hint.Text)
	}
	if _, _, _, ok := e.pendingDelete(t, -10001, 21); ok {
		t.Fatal("the original message must never be deleted")
	}
	if next, warn, _, ok := e.pendingDelete(t, -10001, hint.ID); !ok || warn != 0 || next != now.Add(transientNoticeLife).Unix() {
		t.Fatalf("hint cleanup next=%d warn=%d ok=%v", next, warn, ok)
	}

	// Within the quiet window the group gets no second notice.
	sent := e.api.count()
	e.groupMsg(t, &Message{MessageID: 22, From: &User{ID: 301}, ThreadID: 8, Text: "/test"})
	if e.api.count() != sent {
		t.Fatalf("second notice within ten minutes: %s", e.api.lastMessage())
	}
	if _, _, _, ok := e.pendingDelete(t, -10001, 22); ok {
		t.Fatal("a plain /test command must not be deleted")
	}

	now = now.Add(groupNoticeQuiet + time.Minute)
	e.groupMsg(t, &Message{MessageID: 23, From: &User{ID: 200}, ThreadID: 9, Text: "/test"})
	if hint := e.api.cardAt(t, -10001, 9); !strings.Contains(hint.Text, "/test@testbot") || strings.Contains(hint.Text, "请自行删除") {
		t.Fatalf("bare /test without input = %q", hint.Text)
	}
	// Only the expired first notice is removed; user messages never are.
	e.bot.cleanGroupSources(context.Background())
	e.api.mu.Lock()
	deleted := append([][2]int64(nil), e.api.deleted...)
	e.api.mu.Unlock()
	if len(deleted) != 1 || deleted[0] != [2]int64{-10001, hint.ID} {
		t.Fatalf("deleted = %v, want only the expired notice %d", deleted, hint.ID)
	}
}

// TestUnopenedGroupNoticeIsThrottledAndCleaned shows the "not enabled" card
// once per group within ten minutes, removes it after a minute and only
// removes the command on repeated triggers.
func TestUnopenedGroupNoticeIsThrottledAndCleaned(t *testing.T) {
	e := newBotEnv(t, false)
	now := time.Now()
	e.bot.now = func() time.Time { return now }
	other := Chat{ID: -20002, Type: "supergroup"}
	e.groupMsg(t, &Message{MessageID: 30, From: &User{ID: 200}, Chat: other, Text: "/invite@TestBot"})
	if e.api.count() != 1 || !strings.Contains(e.api.lastMessage(), "本群暂未开通测试") {
		t.Fatalf("first notice: %s", e.api.allMessages())
	}
	card := e.api.cardAt(t, -20002, 0)
	if next, warn, _, ok := e.pendingDelete(t, -20002, card.ID); !ok || warn != 0 || next != now.Add(transientNoticeLife).Unix() {
		t.Fatalf("notice cleanup next=%d warn=%d ok=%v", next, warn, ok)
	}
	e.groupMsg(t, &Message{MessageID: 31, From: &User{ID: 301}, Chat: other, Text: "/test@TestBot"})
	if e.api.count() != 1 {
		t.Fatalf("notice repeated within the quiet window: %s", e.api.allMessages())
	}
	if _, warn, _, ok := e.pendingDelete(t, -20002, 31); !ok || warn != 0 {
		t.Fatal("repeated trigger did not queue its command for deletion")
	}
	now = now.Add(groupNoticeQuiet + time.Minute)
	e.groupMsg(t, &Message{MessageID: 32, From: &User{ID: 200}, Chat: other, Text: "/invite@TestBot"})
	if e.api.count() != 2 {
		t.Fatalf("notice not shown again after the quiet window: %d", e.api.count())
	}
}

// TestGroupScopeCardCancelAndExpiryCleanUp: the scope card offers cancel to
// the initiator only; cancel and expiry both delete the source messages and
// leave a button-less card that is cleaned up later.
func TestGroupScopeCardCancelAndExpiryCleanUp(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	registerBackend(t, e, "b2", "二号", false)
	if _, err := e.ctrl.AllocateGroup(ctx, "100", control.GroupAllocation{
		ID: "-10001", Name: "测试群", Enabled: true, Backends: []string{"b1", "b2"},
		Limits: control.GroupLimits{Tasks: 20, DownloadBytes: 50000, UploadBytes: -1},
	}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	e.bot.now = func() time.Time { return now }

	e.groupMsg(t, &Message{MessageID: 40, From: &User{ID: 200}, ThreadID: 9, Text: "/test@TestBot " + nativeYAML})
	card := e.api.cardAt(t, -10001, 9)
	findButton(t, card, lblCancel)
	findButton(t, card, "🟢 本地")
	e.click(t, 301, card, lblCancel)
	if got := e.api.lastToast(); got != toastOwnerOnly {
		t.Fatalf("foreign cancel toast = %q", got)
	}
	e.click(t, 200, card, lblCancel)
	done := e.api.cardAt(t, -10001, 9)
	if done.ID != card.ID || !strings.Contains(done.Text, "已取消") || len(done.Markup.Rows) != 0 {
		t.Fatalf("canceled card = %+v", done)
	}
	if _, warn, _, ok := e.pendingDelete(t, -10001, 40); !ok || warn != 1 {
		t.Fatal("cancel did not queue the source for deletion")
	}
	if next, _, _, ok := e.pendingDelete(t, -10001, card.ID); !ok || next != now.Add(transientNoticeLife).Unix() {
		t.Fatal("canceled card is not cleaned up")
	}

	e.groupMsg(t, &Message{MessageID: 41, From: &User{ID: 200}, ThreadID: 10, Text: "/test@TestBot " + nativeYAML})
	staged := e.api.cardAt(t, -10001, 10)
	var storedCard, storedTG int64
	if err := e.bot.db.QueryRow("SELECT card,tgid FROM tg_group_sources").Scan(&storedCard, &storedTG); err != nil || storedCard != staged.ID || storedTG != 200 {
		t.Fatalf("staged source card=%d tgid=%d err=%v", storedCard, storedTG, err)
	}
	now = now.Add(16 * time.Minute)
	e.bot.drain(ctx)
	expired := e.api.cardAt(t, -10001, 10)
	if expired.ID != staged.ID || !strings.Contains(expired.Text, "输入已过期") || !strings.Contains(expired.Text, "/test@testbot") || len(expired.Markup.Rows) != 0 {
		t.Fatalf("expired card = %+v", expired)
	}
	if _, warn, submitter, ok := e.pendingDelete(t, -10001, 41); !ok || warn != 1 || submitter != 200 {
		t.Fatal("expired source not queued as sensitive")
	}
	if _, _, _, ok := e.pendingDelete(t, -10001, staged.ID); !ok {
		t.Fatal("expired card is not cleaned up")
	}
	if n := e.countRows(t, "SELECT count(*) FROM tg_group_sources"); n != 0 {
		t.Fatalf("%d staged sources left", n)
	}
	// The stale picker buttons are gone; a replayed tap cannot restart it.
	e.click(t, 200, staged, "🟢 本地")
	if n := e.countRows(t, "SELECT count(*) FROM tg_delivery"); n != 0 {
		t.Fatalf("expired input started %d deliveries", n)
	}
}

// TestGroupLaunchDraftCardInPrivate: a group /test without input leads to a
// private draft card with a discard button and the Mini App; confirming
// shows progress in the original topic, discarding closes the group card.
func TestGroupLaunchDraftCardInPrivate(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false, func(c *Config) { c.MiniAppName = "workbench" })
	setupGroup(t, e)
	code := e.launchFor(t, 200, 11, lblGroupQuota)
	e.send(200, "/start launch_"+code)
	draft := e.api.cardAt(t, 200, 0)
	if !strings.Contains(draft.Text, "📝 群测试草稿 · 测试群") || !strings.Contains(draft.Text, "原话题") {
		t.Fatalf("draft card = %q", draft.Text)
	}
	findButton(t, draft, lblDiscardDraft)
	if app := findButton(t, draft, lblAppContinue); !strings.HasSuffix(app.URL, "startapp=launch_"+code) {
		t.Fatalf("draft Mini App = %+v", app)
	}
	e.send(200, nativeYAML)
	confirm := e.api.cardAt(t, 200, 0)
	// The group quota limits download, so the primary action is a quick check.
	e.click(t, 200, confirm, confirm.Markup.Rows[0][0].Text)
	var chat, thread int64
	if err := e.bot.db.QueryRow("SELECT chat,thread FROM tg_delivery WHERE kind='group'").Scan(&chat, &thread); err != nil || chat != -10001 || thread != 11 {
		t.Fatalf("group progress target chat=%d thread=%d err=%v", chat, thread, err)
	}

	second := e.launchFor(t, 200, 12, lblGroupQuota)
	e.send(200, "/start launch_"+second)
	draft = e.api.cardAt(t, 200, 0)
	e.click(t, 200, draft, lblDiscardDraft)
	gone := e.api.cardAt(t, 200, 0)
	if gone.ID != draft.ID || !strings.Contains(gone.Text, "已放弃群测试草稿") {
		t.Fatalf("discarded card = %+v", gone)
	}
	if slot, _ := e.bot.activeKey(ctx, 200); slot != "personal" {
		t.Fatalf("slot after discard = %q", slot)
	}
	if groupCard := e.api.cardAt(t, -10001, 12); !strings.Contains(groupCard.Text, "已取消") || len(groupCard.Markup.Rows) != 0 {
		t.Fatalf("group card after discard = %+v", groupCard)
	}
	if got := e.send(200, "/start launch_"+second); !strings.Contains(got, "入口已过期") {
		t.Fatalf("discarded entry = %q", got)
	}
}

// TestInviteSlotCommandAsksBeforeAbandoning: an invitee who sends another
// command is asked first; keeping the slot still accepts nodes, abandoning
// releases the invitation and runs the command.
func TestInviteSlotCommandAsksBeforeAbandoning(t *testing.T) {
	e := newBotEnv(t, false)
	setupGroup(t, e)
	e.groupMsg(t, &Message{MessageID: 50, From: &User{ID: 200, FirstName: "Sponsor"}, ThreadID: 13, Text: "/invite@TestBot",
		ReplyTo: &Message{MessageID: 49, From: &User{ID: 301, FirstName: "Guest"}, ThreadID: 13, Text: "hi"}})
	invite := e.api.cardAt(t, -10001, 13)
	_, code, _ := strings.Cut(findButton(t, invite, "💬 私聊提交").URL, "?start=invite_")
	e.send(301, "/start invite_"+code)

	e.send(301, "/start")
	ask := e.api.cardAt(t, 301, 0)
	if !strings.Contains(ask.Text, "你正在提交邀请") || !strings.Contains(ask.Text, "/start") {
		t.Fatalf("slot command = %q", ask.Text)
	}
	e.click(t, 301, ask, lblKeepInvite)
	if slot, _ := e.bot.activeKey(context.Background(), 301); !strings.HasPrefix(slot, "invite_") {
		t.Fatalf("slot after keep = %q", slot)
	}
	e.send(301, "/help")
	ask = e.api.cardAt(t, 301, 0)
	e.click(t, 301, ask, lblLeaveInvite)
	if slot, _ := e.bot.activeKey(context.Background(), 301); slot != "personal" {
		t.Fatalf("slot after leave = %q", slot)
	}
	if help := e.api.cardAt(t, 301, 0); !strings.Contains(help.Text, "使用帮助") {
		t.Fatalf("replayed command = %q", help.Text)
	}
	// /cancel still leaves right away; re-entering and sending valid YAML starts immediately.
	e.send(301, "/start invite_"+code)
	if got := e.send(301, "/cancel"); !strings.Contains(got, "已退出本次邀请") {
		t.Fatalf("/cancel = %q", got)
	}
	e.send(301, "/start invite_"+code)
	e.sendDocument(301, "nodes.yaml", []byte(nativeYAML))
	if receipt := e.api.cardAt(t, 301, 0); !strings.Contains(receipt.Text, "已开始测试") {
		t.Fatalf("submission after re-open = %q", receipt.Text)
	}
}

// TestGroupTaskCardRunningButtonsAndOwnerToast names the running DM button
// after what it sends and answers other members with the owner-only toast.
func TestGroupTaskCardRunningButtonsAndOwnerToast(t *testing.T) {
	e := newBotEnv(t, false)
	setupGroup(t, e)
	e.groupMsg(t, &Message{MessageID: 60, From: &User{ID: 200}, ThreadID: 14, Text: "/test@TestBot #fast " + nativeYAML})
	running := e.api.cardAt(t, -10001, 14)
	if len(running.Markup.Rows) < 2 || len(running.Markup.Rows[0]) != 1 || running.Markup.Rows[0][0].Text != lblStop || len(running.Markup.Rows[1]) != 2 {
		t.Fatalf("running group task keyboard = %+v", running.Markup.Rows)
	}
	findButton(t, running, lblLiveReportDM)
	findButton(t, running, lblRefresh)
	checkNoIconMix(t, "group running task card", running.Markup.Rows)
	e.click(t, 301, running, lblStop)
	if got := e.api.lastToast(); got != toastOwnerOnly {
		t.Fatalf("foreign stop toast = %q", got)
	}
}

// TestGroupWithoutUsableBackendExplainsWhy covers the three reasons on
// /invite and /test, the group administrator entry and that hidden backend
// names never appear.
func TestGroupWithoutUsableBackendExplainsWhy(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false, func(c *Config) { c.MiniAppName = "workbench" })
	if _, err := e.ctrl.CreateUser(ctx, "100", control.UserInput{ID: "301", Name: "Guest"}); err != nil {
		t.Fatal(err)
	}
	allocate := func(backends ...string) {
		t.Helper()
		if _, err := e.ctrl.AllocateGroup(ctx, "100", control.GroupAllocation{ID: "-10001", Name: "测试群", Enabled: true, Backends: backends, Limits: control.GroupLimits{Tasks: 20, DownloadBytes: 50000}}); err != nil {
			t.Fatal(err)
		}
	}
	thread := int64(20)
	ask := func(user int64, text string) sentMessage {
		t.Helper()
		thread++
		e.groupMsg(t, &Message{MessageID: thread, From: &User{ID: user}, ThreadID: thread, Text: text})
		return e.api.cardAt(t, -10001, thread)
	}

	allocate()
	if c := ask(301, "/invite@TestBot"); !strings.Contains(c.Text, "本群尚未分配执行节点") {
		t.Fatalf("unallocated = %q", c.Text)
	}

	allocate("b1")
	g, err := e.ctrl.Group(ctx, "-10001")
	if err != nil {
		t.Fatal(err)
	}
	g.Policy.Backends = nil
	if _, err = e.ctrl.ConfigureGroup(ctx, "100", g.ID, g.Policy); err != nil {
		t.Fatal(err)
	}
	member := ask(301, "/invite@TestBot")
	if !strings.Contains(member.Text, "尚未在群内启用") || !strings.Contains(member.Text, "联系群管理员") || len(member.Markup.Rows) != 0 {
		t.Fatalf("not enabled for a member = %+v", member)
	}
	// Admin 100 has personal online backend: /invite auto-falls back to personal quota.
	adminFallback := ask(100, "/invite@TestBot")
	if !strings.Contains(adminFallback.Text, "测试邀请") || !strings.Contains(adminFallback.Text, "自动使用个人额度") {
		t.Fatalf("admin invite personal fallback = %q", adminFallback.Text)
	}
	// noBackendCard directly for a group administrator offers the group space Mini App link.
	adminNoBackendText, adminNoBackendKeys := e.bot.noBackendCard(ctx, "100", "-10001", control.CatalogBackendsNotEnabled, langZH)
	if !strings.Contains(adminNoBackendText, "你是群管理员") {
		t.Fatalf("not enabled for an administrator = %q", adminNoBackendText)
	}
	admin := sentMessage{Text: adminNoBackendText}
	admin.Markup.Rows = adminNoBackendKeys
	if app := findButton(t, admin, lblAppOpen); !strings.HasSuffix(app.URL, "startapp=group_-10001") {
		t.Fatalf("administrator entry = %+v", app)
	}
	// /test without personal rights: the reason instead of a confirmation card, and
	// the subscription is still removed from the chat.
	reason := ask(301, "/test@TestBot "+nativeYAML)
	if !strings.Contains(reason.Text, "尚未在群内启用") {
		t.Fatalf("/test without backends = %q", reason.Text)
	}
	if _, warn, _, ok := e.pendingDelete(t, -10001, thread); !ok || warn != 1 {
		t.Fatal("source of a refused /test is not deleted")
	}
	// With personal rights, /test auto-falls back to personal quota and starts directly.
	personal := ask(200, "/test@TestBot "+nativeYAML)
	if !strings.Contains(personal.Text, "已用个人额度开始测试") || !strings.Contains(personal.Text, "自动使用个人额度") {
		t.Fatalf("personal-fallback direct notice = %q", personal.Text)
	}

	g.Policy.Backends = []string{"b1"}
	if _, err = e.ctrl.ConfigureGroup(ctx, "100", g.ID, g.Policy); err != nil {
		t.Fatal(err)
	}
	if _, err = e.ctrl.Heartbeat(ctx, "100", "b1", model.BackendOffline, nil); err != nil {
		t.Fatal(err)
	}
	offline := ask(301, "/invite@TestBot")
	if !strings.Contains(offline.Text, "均离线或不可用") {
		t.Fatalf("offline = %q", offline.Text)
	}
	for _, c := range []sentMessage{member, admin, reason, offline} {
		if strings.Contains(c.Text, "本地") {
			t.Fatalf("reason card names a backend: %q", c.Text)
		}
	}
}

// TestGroupHelpExplainsMentionRouting lists @bot next to the commands.
func TestGroupHelpExplainsMentionRouting(t *testing.T) {
	e := newBotEnv(t, false)
	setupGroup(t, e)
	e.groupMsg(t, &Message{MessageID: 70, From: &User{ID: 200}, ThreadID: 15, Text: "/help@TestBot"})
	help := e.api.cardAt(t, -10001, 15).Text
	if !strings.Contains(help, "@testbot</code> 订阅链接") || !strings.Contains(help, "/invite@testbot") {
		t.Fatalf("group help = %q", help)
	}
}

// TestGroupNoticesInEnglish checks the new group notices and cards carry no
// Chinese for an English user.
func TestGroupNoticesInEnglish(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false, func(c *Config) { c.MiniAppName = "workbench" })
	setupGroup(t, e)
	en := &User{ID: 200, LanguageCode: "en"}
	noChinese := func(what string, c sentMessage) {
		t.Helper()
		cleaned := strings.ReplaceAll(strings.ReplaceAll(c.Text, "测试群", ""), "本地", "")
		if hasHan(cleaned) {
			t.Errorf("%s text has Chinese: %q", what, c.Text)
		}
		for _, row := range c.Markup.Rows {
			for _, b := range row {
				if hasHan(strings.ReplaceAll(b.Text, "本地", "")) {
					t.Errorf("%s button has Chinese: %q", what, b.Text)
				}
			}
		}
	}
	e.groupMsg(t, &Message{MessageID: 80, From: en, ThreadID: 16, Text: "@TestBot hello there"})
	noChinese("usage", e.api.cardAt(t, -10001, 16))
	e.groupMsg(t, &Message{MessageID: 81, From: en, ThreadID: 17, Text: "/test https://example.com/sub"})
	noChinese("bare test", e.api.cardAt(t, -10001, 17))
	e.groupMsg(t, &Message{MessageID: 82, From: en, ThreadID: 18, Text: "/test@TestBot " + nativeYAML})
	noChinese("direct group running", e.api.cardAt(t, -10001, 18))

	e.groupMsg(t, &Message{MessageID: 83, From: en, ThreadID: 19, Text: "/test@TestBot"})
	noChinese("bare test unified invite", e.api.cardAt(t, -10001, 19))

	g, err := e.ctrl.Group(ctx, "-10001")
	if err != nil {
		t.Fatal(err)
	}
	g.Policy.Backends = nil
	if _, err = e.ctrl.ConfigureGroup(ctx, "100", g.ID, g.Policy); err != nil {
		t.Fatal(err)
	}
	e.groupMsg(t, &Message{MessageID: 84, From: en, ThreadID: 20, Text: "/invite@TestBot"})
	noChinese("personal fallback invite", e.api.cardAt(t, -10001, 20))
	enGuest := &User{ID: 301, LanguageCode: "en"}
	e.groupMsg(t, &Message{MessageID: 85, From: enGuest, ThreadID: 21, Text: "/invite@TestBot"})
	noChinese("no backend", e.api.cardAt(t, -10001, 21))
}

// TestGroupAndInviteCardsUseSharedVocabulary walks the group scope card, the
// running group card, the invitation card, its adjust panel and the invitee
// card: shared names only, navigation last.
func TestGroupAndInviteCardsUseSharedVocabulary(t *testing.T) {
	e := newBotEnv(t, false, func(c *Config) { c.MiniAppName = "workbench" })
	setupGroup(t, e)
	// Card-specific actions without a shared counterpart.
	specific := map[string]bool{
		"💬 私聊提交": true, "👥 切换为开放邀请": true, "💳 切到个人额度": true,
		"☐ 允许受邀人自选": true, "✓ 允许受邀人自选": true, "☐ 需我确认后再测": true, "🔁 重新发起": true,
	}
	dynamic := func(s string) bool { return specific[s] }
	var cases []cardCase

	e.groupMsg(t, &Message{MessageID: 90, From: &User{ID: 200}, ThreadID: 30, Text: "/test@TestBot " + nativeYAML})
	cases = append(cases, cardCase{name: "group running", card: e.api.cardAt(t, -10001, 30), dynamic: dynamic})

	e.groupMsg(t, &Message{MessageID: 92, From: &User{ID: 200, FirstName: "Sponsor"}, ThreadID: 31, Text: "/invite@TestBot",
		ReplyTo: &Message{MessageID: 91, From: &User{ID: 301, FirstName: "Guest"}, ThreadID: 31, Text: "hi"}})
	invite := e.api.cardAt(t, -10001, 31)
	cases = append(cases, cardCase{name: "invite", card: invite, dynamic: dynamic})
	_, code, _ := strings.Cut(findButton(t, invite, "💬 私聊提交").URL, "?start=invite_")
	e.send(301, "/start invite_"+code)
	cases = append(cases, cardCase{name: "invitee", card: e.api.cardAt(t, 301, 0), dynamic: dynamic})
	for _, c := range cases {
		// Private-chat deep links (?start=) are not Mini App buttons.
		var rows keyboard
		for _, row := range c.card.Markup.Rows {
			var kept []button
			for _, bt := range row {
				if !strings.Contains(bt.URL, "?start=") {
					kept = append(kept, bt)
				}
			}
			if len(kept) > 0 {
				rows = append(rows, kept)
			}
		}
		c.card.Markup.Rows = rows
		checkCardLayout(t, c)
	}
}

// TestRetestFailureCardLeadsBackToTask: a retest that fails before its draft
// exists offers the task and task list, not the caller's draft.
func TestRetestFailureCardLeadsBackToTask(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	e.send(200, "/test #fast "+nativeYAML)
	task := e.tasks("200")[0].TaskID
	e.dispatch(task)
	e.bot.drain(ctx)
	terminal := e.api.cardAt(t, 200, 0)
	// An open personal draft must not take over the error card's buttons.
	e.send(200, "/preview "+nativeYAML)
	// The task's only backend is gone: the retest preview fails.
	if err := e.ctrl.DeleteBackend(ctx, "100", "b1"); err != nil {
		t.Fatal(err)
	}
	e.click(t, 200, terminal, lblRetest)
	card := e.api.cardAt(t, 200, 0)
	back := findButton(t, card, lblBackTask)
	findButton(t, card, lblTasks)
	for _, row := range card.Markup.Rows {
		for _, b := range row {
			if b.Text == lblBack || b.Text == lblBackConfirm {
				t.Fatalf("retest error card points at the draft: %+v", card.Markup.Rows)
			}
		}
	}
	var cmd, value string
	if err := e.bot.db.QueryRow("SELECT command,value FROM tg_actions WHERE id=?", back.Data).Scan(&cmd, &value); err != nil || cmd != "status" || value != task {
		t.Fatalf("back to task = %s %s err=%v (card %q)", cmd, value, err, card.Text)
	}
	e.click(t, 200, card, lblBackTask)
	if detail := e.api.cardAt(t, 200, 0); detail.ID != card.ID {
		t.Fatalf("back to task did not open the task in place: %+v", detail)
	}
}

// TestLaunchEntryErrorKeepsGroupScope: when a group entry's draft cannot be
// read, the launch session (with its group) is saved before the error card,
// so its buttons act in the group scope.
func TestLaunchEntryErrorKeepsGroupScope(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	setupGroup(t, e)
	code := e.launchFor(t, 200, 40, lblGroupQuota)
	e.send(200, "/start launch_"+code)
	e.send(200, "/preview "+nativeYAML)
	if _, err := e.bot.db.Exec("DELETE FROM tg_sessions WHERE slot=?", code); err != nil {
		t.Fatal(err)
	}
	if _, err := e.bot.db.Exec(`UPDATE drafts SET snapshot=json_set(snapshot,'$.Request.group_id',123) WHERE json_extract(snapshot,'$.Request.continuation_id')=?`, code); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ctrl.ContinuationDraft(ctx, "200", code); err == nil || control.IsCode(err, control.CodeNotFound) {
		t.Fatalf("draft read error = %v, want a non-NotFound failure", err)
	}
	e.send(200, "/start launch_"+code)
	card := e.api.cardAt(t, 200, 0)
	if len(card.Markup.Rows) == 0 {
		t.Fatalf("error card without buttons: %q", card.Text)
	}
	s, err := e.bot.loadSession(ctx, "200", 200, code)
	if err != nil || s.GroupID != "-10001" || s.Launch != code {
		t.Fatalf("launch session group=%q launch=%q err=%v", s.GroupID, s.Launch, err)
	}
	var slot string
	if err := e.bot.db.QueryRow("SELECT slot FROM tg_actions WHERE id=?", card.Markup.Rows[0][0].Data).Scan(&slot); err != nil || slot != code {
		t.Fatalf("error card bound to slot %q err=%v", slot, err)
	}
}

// TestUnifiedGroupFlowConfirmCardAdjustLaunchAndTerminalNewTest covers the T3
// unified group flow end-to-end: immediate sensitive delete, sanitized in-place
// confirmation card with preset/backend/quota adjustment, single-card evolution
// into live progress, double-click idempotency, unified bare commands & terminal
// "新测试" routing into the modern group test/invitation card with personal
// quota fallback.
func TestUnifiedGroupFlowConfirmCardAdjustLaunchAndTerminalNewTest(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false, func(c *Config) {
		c.PollInterval = time.Hour
		c.MiniAppName = "workbench"
	})
	registerBackend(t, e, "b2", "二号", false)
	if _, err := e.ctrl.AllocateGroup(ctx, "100", control.GroupAllocation{
		ID: "-10001", Name: "统一流群", Enabled: true, Backends: []string{"b1", "b2"},
		Limits: control.GroupLimits{Tasks: 20, UploadBytes: -1, DownloadBytes: -1},
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Reply with /test@TestBot to a subscription: replied sensitive source gets warn=1,
	// plain command gets warn=0, and confirmation card is sanitized with default group quota.
	e.groupMsg(t, &Message{
		MessageID: 501, ThreadID: 41, From: &User{ID: 200, FirstName: "Alice"},
		Text:    "/test@TestBot",
		ReplyTo: &Message{MessageID: 500, ThreadID: 41, From: &User{ID: 200}, Text: nativeYAML},
	})
	if _, warn, _, ok := e.pendingDelete(t, -10001, 500); !ok || warn != 1 {
		t.Fatalf("sensitive replied source warn=%d ok=%v, want warn=1 immediate", warn, ok)
	}
	if _, warn, _, ok := e.pendingDelete(t, -10001, 501); !ok || warn != 0 {
		t.Fatalf("plain reply command warn=%d ok=%v, want warn=0", warn, ok)
	}
	// R2: With 2 online unpinned backends in group, /test@TestBot prompts 1-screen
	// backend picker with in-place quick preset switcher & quota toggle; tapping an
	// online backend launches directly in place!
	picker := e.api.cardAt(t, -10001, 41)
	if !strings.Contains(picker.Text, "请先选择测速后端") || !strings.Contains(picker.Text, "本群额度") || strings.Contains(picker.Text, "US Node") {
		t.Fatalf("expected R2 backend picker card, got = %q", picker.Text)
	}
	if findButton(t, picker, lblCancel).Style != "danger" {
		t.Fatalf("picker cancel style = %+v", picker.Markup.Rows)
	}
	// Non-owner cannot switch preset or pick backend on another member's picker card.
	e.click(t, 301, picker, "🎬 全量解锁")
	if got := e.api.lastToast(); got != toastOwnerOnly {
		t.Fatalf("foreign preset toast = %q", got)
	}
	e.click(t, 301, picker, "🟢 本地")
	if got := e.api.lastToast(); got != toastOwnerOnly {
		t.Fatalf("foreign pick toast = %q", got)
	}

	// Owner switches preset in place on the picker card, toggles quota personal -> group,
	// then taps 🟢 二号 to launch directly in place!
	e.click(t, 200, picker, "🎬 全量解锁")
	if got := e.api.cardAt(t, -10001, 41).Text; !strings.Contains(got, "全量解锁") {
		t.Fatalf("preset not updated in place: %q", got)
	}
	e.click(t, 200, e.api.cardAt(t, -10001, 41), "💳 切到个人额度")
	if got := e.api.cardAt(t, -10001, 41).Text; !strings.Contains(got, "个人额度 · 私聊看图") {
		t.Fatalf("personal quota display = %q", got)
	}
	e.click(t, 200, e.api.cardAt(t, -10001, 41), "💳 切回本群额度")
	if got := e.api.cardAt(t, -10001, 41).Text; !strings.Contains(got, "本群额度") {
		t.Fatalf("group quota display = %q", got)
	}
	updated := e.api.cardAt(t, -10001, 41)
	e.click(t, 200, updated, "🟢 二号")
	live := e.api.cardAt(t, -10001, 41)
	if live.ID != picker.ID || !strings.HasPrefix(live.Text, "<b>⏳ 排队中") {
		t.Fatalf("in-place progress card = %+v", live)
	}
	// Replay of stale backend pick is idempotent.
	e.click(t, 200, updated, "🟢 二号")
	if after := e.api.cardAt(t, -10001, 41); after.ID != live.ID || after.Text != live.Text || !strings.Contains(after.Text, "本群额度") {
		t.Fatalf("replayed picker overwrote progress or lost its quota: %q -> %q", live.Text, after.Text)
	}
	jobs, err := e.ctrl.ScopedTasks(ctx, "200", "-10001")
	if err != nil || len(jobs) != 1 {
		t.Fatalf("double-click created %d tasks (err=%v)", len(jobs), err)
	}
	if !slices.Equal(e.result(jobs[0].TaskID).Backends, []string{"b2"}) {
		t.Fatalf("launched backends = %v, want [b2]", e.result(jobs[0].TaskID).Backends)
	}
	e.dispatch(jobs[0].TaskID)
	e.bot.drain(ctx)

	// 3. Terminal group card uses clean max-2-col layout (without noisy "➕ 新测试");
	//    the legacy group-new callback still routes cleanly into the unified invite flow
	//    (with 1-step R1 backend picker when >=2 online backends are unpinned).
	doneCard := e.api.cardAt(t, -10001, 41)
	findButton(t, doneCard, lblReportGroupDoc)
	findButton(t, doneCard, lblReportDM)
	findButton(t, doneCard, lblRetest)
	for _, row := range doneCard.Markup.Rows {
		if len(row) > 2 {
			t.Fatalf("terminal group card row exceeds 2 buttons: %+v", row)
		}
		for _, bt := range row {
			if bt.Text == lblNewTest {
				t.Fatalf("terminal group card should omit noisy lblNewTest: %+v", doneCard.Markup.Rows)
			}
		}
	}
	grp, err := e.ctrl.Group(ctx, "-10001")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.bot.startGroupInviteFromCallback(ctx, &CallbackQuery{
		ID: "cb-group-new", From: &User{ID: 200, FirstName: "User"},
		Message: &Message{MessageID: doneCard.ID, ThreadID: 41, Chat: Chat{ID: -10001, Type: "supergroup"}},
	}, actionRecord{Command: "group-new", TGID: 200, Chat: -10001, Thread: 41}, "200", grp, langZH); err != nil {
		t.Fatal(err)
	}
	newPicker := e.api.cardAt(t, -10001, 41)
	if newPicker.ID == doneCard.ID || !strings.Contains(newPicker.Text, "请先选择测速后端") || !strings.Contains(newPicker.Text, "仅本人提交") {
		t.Fatalf("terminal group-new picker card = %+v", newPicker)
	}
	e.click(t, 200, newPicker, "🟢 本地")
	newInvite := e.api.cardAt(t, -10001, 41)
	if newInvite.ID != newPicker.ID || !strings.Contains(newInvite.Text, "测试邀请") || !strings.Contains(newInvite.Text, "仅本人提交") {
		t.Fatalf("terminal group-new card = %+v", newInvite)
	}
	findButton(t, newInvite, lblAppSubmit)

	// 4. User 301 without personal rights does NOT see the quota toggle button on the picker card.
	e.groupMsg(t, &Message{MessageID: 510, ThreadID: 42, From: &User{ID: 301}, Text: "/test@TestBot " + nativeYAML})
	picker301 := e.api.cardAt(t, -10001, 42)
	for _, row := range picker301.Markup.Rows {
		for _, bt := range row {
			if strings.Contains(bt.Text, "额度") {
				t.Fatalf("single-quota user should not see quota toggle button: %+v", picker301.Markup.Rows)
			}
		}
	}

	// 5. Bare /test@bot, /new@bot, /start@bot, /invite, bare @bot all enter the unified invite flow.
	for i, cmd := range []string{"/test@TestBot", "/new@TestBot", "/start@TestBot", "/invite", "@TestBot"} {
		th := int64(50 + i)
		e.groupMsg(t, &Message{MessageID: 520 + int64(i), ThreadID: th, From: &User{ID: 200}, Text: cmd})
		c := e.api.cardAt(t, -10001, th)
		if !strings.Contains(c.Text, "请先选择测速后端") {
			t.Fatalf("%s did not enter unified R1 backend picker: %q", cmd, c.Text)
		}
		e.click(t, 200, c, "🟢 本地")
		if inv := e.api.cardAt(t, -10001, th); !strings.Contains(inv.Text, "测试邀请") {
			t.Fatalf("%s did not enter unified invite card after backend pick: %q", cmd, inv.Text)
		}
		if _, warn, _, ok := e.pendingDelete(t, -10001, 520+int64(i)); !ok || warn != 0 {
			t.Fatalf("%s plain command delete warn=%d ok=%v, want warn=0", cmd, warn, ok)
		}
	}

	// 6. When group has no enabled backend, group-new callback auto-falls back to personal quota.
	g, _ := e.ctrl.Group(ctx, "-10001")
	g.Policy.Backends = nil
	if g, err = e.ctrl.ConfigureGroup(ctx, "100", g.ID, g.Policy); err != nil {
		t.Fatal(err)
	}
	if err := e.bot.startGroupInviteFromCallback(ctx, &CallbackQuery{
		ID: "cb-group-new-fallback", From: &User{ID: 200, FirstName: "User"},
		Message: &Message{MessageID: doneCard.ID, ThreadID: 41, Chat: Chat{ID: -10001, Type: "supergroup"}},
	}, actionRecord{Command: "group-new", TGID: 200, Chat: -10001, Thread: 41}, "200", g, langZH); err != nil {
		t.Fatal(err)
	}
	fallbackPicker := e.api.cardAt(t, -10001, 41)
	if !strings.Contains(fallbackPicker.Text, "请先选择测速后端") || !strings.Contains(fallbackPicker.Text, "自动使用个人额度") {
		t.Fatalf("group-new personal fallback picker = %q", fallbackPicker.Text)
	}
	e.click(t, 200, fallbackPicker, "🟢 本地")
	fallbackNew := e.api.cardAt(t, -10001, 41)
	if !strings.Contains(fallbackNew.Text, "测试邀请") || !strings.Contains(fallbackNew.Text, "个人额度") {
		t.Fatalf("group-new personal fallback = %q", fallbackNew.Text)
	}
}

// TestGroupReplyToPlainChatRoutesToTargetedInviteWithoutDeletingChat covers
// T3-A2 finding 1: replying /test@bot to a normal chat message must create a
// targeted invitation without deleting the replied chat message or sending
// warn=1 DM alerts, and non-importable /test@bot options (open / items=) also
// route cleanly with warn=0.
func TestGroupReplyToPlainChatRoutesToTargetedInviteWithoutDeletingChat(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false, func(c *Config) { c.PollInterval = time.Hour })
	setupGroup(t, e)
	e.api.mu.Lock()
	e.api.deleteError = 400
	e.api.mu.Unlock()

	e.groupMsg(t, &Message{
		MessageID: 601, ThreadID: 61,
		From:    &User{ID: 200, FirstName: "Sponsor"},
		Text:    "/test@TestBot",
		ReplyTo: &Message{MessageID: 600, ThreadID: 61, From: &User{ID: 301, FirstName: "Guest"}, Text: "今天天气不错"},
	})
	card := e.api.cardAt(t, -10001, 61)
	if !strings.Contains(card.Text, "测试邀请") || !strings.Contains(card.Text, "Guest") {
		t.Fatalf("reply to plain chat should create targeted invite: %q", card.Text)
	}
	if _, _, _, ok := e.pendingDelete(t, -10001, 600); ok {
		t.Fatal("replied normal chat message 600 must NOT be queued for deletion")
	}
	if _, warn, _, ok := e.pendingDelete(t, -10001, 601); !ok || warn != 0 {
		t.Fatalf("plain /test@bot command warn=%d ok=%v, want warn=0", warn, ok)
	}

	// Non-importable /test@bot options route to unified invite with warn=0.
	e.groupMsg(t, &Message{MessageID: 602, ThreadID: 62, From: &User{ID: 200}, Text: "/test@TestBot open"})
	if c := e.api.cardAt(t, -10001, 62); !strings.Contains(c.Text, "开放测试邀请") {
		t.Fatalf("/test@TestBot open = %q", c.Text)
	}
	if _, warn, _, ok := e.pendingDelete(t, -10001, 602); !ok || warn != 0 {
		t.Fatalf("/test@TestBot open delete warn=%d ok=%v, want warn=0", warn, ok)
	}

	e.groupMsg(t, &Message{MessageID: 603, ThreadID: 63, From: &User{ID: 200}, Text: "/test@TestBot items=latency.tcp"})
	if c := e.api.cardAt(t, -10001, 63); !strings.Contains(c.Text, "测试邀请") || !strings.Contains(c.Text, "自定义检测项") {
		t.Fatalf("/test@TestBot items= = %q", c.Text)
	}
	if _, warn, _, ok := e.pendingDelete(t, -10001, 603); !ok || warn != 0 {
		t.Fatalf("/test@TestBot items= delete warn=%d ok=%v, want warn=0", warn, ok)
	}

	e.bot.cleanGroupSources(ctx)
	if strings.Contains(e.api.allMessages(), "源消息未能删除") {
		t.Fatalf("plain commands/chat triggered spurious DM delete warning:\n%s", e.api.allMessages())
	}
}

// TestGroupTestDeletesSensitiveSourceOnParseOrAttachmentError covers T3-A2
// finding 2: invalid /test arguments or failed/oversized attachments must still
// queue warn=1 deletion on any sensitive command or replied source message.
func TestGroupTestDeletesSensitiveSourceOnParseOrAttachmentError(t *testing.T) {
	e := newBotEnv(t, false, func(c *Config) { c.PollInterval = time.Hour })
	setupGroup(t, e)

	// 1. Invalid regex with inline subscription URL.
	e.groupMsg(t, &Message{MessageID: 610, ThreadID: 64, From: &User{ID: 200}, Text: "/test@TestBot https://example.com/sub?token=secret (bad"})
	if c := e.api.cardAt(t, -10001, 64); !strings.Contains(c.Text, "无效的筛选正则") {
		t.Fatalf("bad regex reply = %q", c.Text)
	}
	if _, warn, _, ok := e.pendingDelete(t, -10001, 610); !ok || warn != 1 {
		t.Fatalf("inline sub with bad regex warn=%d ok=%v, want warn=1", warn, ok)
	}

	// 2. Invalid regex replying to sensitive YAML.
	e.groupMsg(t, &Message{
		MessageID: 612, ThreadID: 65, From: &User{ID: 200}, Text: "/test@TestBot x (bad",
		ReplyTo: &Message{MessageID: 611, ThreadID: 65, From: &User{ID: 200}, Text: nativeYAML},
	})
	if c := e.api.cardAt(t, -10001, 65); !strings.Contains(c.Text, "无效的筛选正则") {
		t.Fatalf("reply bad regex reply = %q", c.Text)
	}
	if _, warn, _, ok := e.pendingDelete(t, -10001, 611); !ok || warn != 1 {
		t.Fatalf("replied YAML with bad regex warn=%d ok=%v, want warn=1", warn, ok)
	}

	// 3. Oversized attached config file (> 16 MiB).
	e.groupMsg(t, &Message{
		MessageID: 613, ThreadID: 66, From: &User{ID: 200}, Caption: "/test@TestBot",
		Document: &Document{FileID: "huge", FileName: "sub.yaml", FileSize: 17 << 20},
	})
	if c := e.api.cardAt(t, -10001, 66); !strings.Contains(c.Text, "无法读取配置文件") {
		t.Fatalf("oversized doc reply = %q", c.Text)
	}
	if _, warn, _, ok := e.pendingDelete(t, -10001, 613); !ok || warn != 1 {
		t.Fatalf("oversized attachment warn=%d ok=%v, want warn=1", warn, ok)
	}

	// 4. Reply to an attachment whose download fails.
	e.groupMsg(t, &Message{
		MessageID: 615, ThreadID: 67, From: &User{ID: 200}, Text: "/test@TestBot",
		ReplyTo: &Message{
			MessageID: 614, ThreadID: 67, From: &User{ID: 200},
			Document: &Document{FileID: "missing-file", FileName: "nodes.yaml", FileSize: 128},
		},
	})
	if c := e.api.cardAt(t, -10001, 67); !strings.Contains(c.Text, "无法读取配置文件") {
		t.Fatalf("failed reply doc reply = %q", c.Text)
	}
	if _, warn, _, ok := e.pendingDelete(t, -10001, 614); !ok || warn != 1 {
		t.Fatalf("replied unreadable doc warn=%d ok=%v, want warn=1", warn, ok)
	}
}

// TestStaleGroupCancelNeverOverwritesOrDeletesLiveOrTerminalTaskCard covers
// T3-A2 finding 3: replaying a stale group-cancel callback after launch (or
// against any delivery card) must return toastExpired without overwriting or
// scheduling deletion of the task card.
func TestStaleGroupCancelNeverOverwritesOrDeletesLiveOrTerminalTaskCard(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false, func(c *Config) { c.PollInterval = time.Hour })
	registerBackend(t, e, "b2", "二号", false)
	if _, err := e.ctrl.AllocateGroup(ctx, "100", control.GroupAllocation{
		ID: "-10001", Name: "测试群", Enabled: true, Backends: []string{"b1", "b2"},
		Limits: control.GroupLimits{Tasks: 20, DownloadBytes: 50000, UploadBytes: -1},
	}); err != nil {
		t.Fatal(err)
	}

	e.groupMsg(t, &Message{MessageID: 620, ThreadID: 68, From: &User{ID: 200}, Text: "/test@TestBot " + nativeYAML})
	confirm := e.api.cardAt(t, -10001, 68)
	e.click(t, 200, confirm, "🟢 本地")
	live := e.api.cardAt(t, -10001, 68)
	if live.ID != confirm.ID || !strings.HasPrefix(live.Text, "<b>⏳ 排队中") {
		t.Fatalf("expected live progress card, got %+v", live)
	}

	// Replay stale cancel button while task is running.
	e.click(t, 200, confirm, lblCancel)
	if got := e.api.lastToast(); got != toastExpired {
		t.Fatalf("stale cancel on running card toast = %q, want %q", got, toastExpired)
	}
	if after := e.api.cardAt(t, -10001, 68); after.ID != live.ID || !strings.HasPrefix(after.Text, "<b>⏳ 排队中") {
		t.Fatalf("stale cancel overwrote running card: %+v", after)
	}
	if _, _, _, ok := e.pendingDelete(t, -10001, live.ID); ok {
		t.Fatal("stale cancel scheduled deletion of running progress card")
	}

	// Finish task and replay stale cancel button on terminal card.
	jobs, err := e.ctrl.ScopedTasks(ctx, "200", "-10001")
	if err != nil || len(jobs) != 1 {
		t.Fatalf("tasks = %v err=%v", jobs, err)
	}
	e.dispatch(jobs[0].TaskID)
	e.bot.drain(ctx)
	done := e.api.cardAt(t, -10001, 68)
	if done.ID != live.ID || !strings.HasPrefix(done.Text, "<b>✅ 已完成") {
		t.Fatalf("expected terminal card, got %+v", done)
	}

	e.click(t, 200, confirm, lblCancel)
	if got := e.api.lastToast(); got != toastExpired {
		t.Fatalf("stale cancel on terminal card toast = %q, want %q", got, toastExpired)
	}
	if after := e.api.cardAt(t, -10001, 68); after.ID != done.ID || !strings.HasPrefix(after.Text, "<b>✅ 已完成") {
		t.Fatalf("stale cancel overwrote terminal card: %+v", after)
	}
	if _, _, _, ok := e.pendingDelete(t, -10001, done.ID); ok {
		t.Fatal("stale cancel scheduled deletion of terminal task card")
	}

	// Legacy non-source_ group-cancel on a delivery card is also blocked.
	legacySess := &session{Actor: "200", TGID: 200, ChatID: -10001, ThreadID: 68, lang: langZH}
	legacyKeys, err := e.bot.keys(ctx, legacySess, [][]choice{{{lblCancel, "group-cancel", ""}}})
	if err != nil {
		t.Fatal(err)
	}
	legacyCancelCard := sentMessage{ID: done.ID, ChatID: -10001, ThreadID: 68}
	legacyCancelCard.Markup.Rows = legacyKeys
	e.click(t, 200, legacyCancelCard, lblCancel)
	if got := e.api.lastToast(); got != toastExpired {
		t.Fatalf("legacy cancel on delivery card toast = %q, want %q", got, toastExpired)
	}
	if after := e.api.cardAt(t, -10001, 68); !strings.HasPrefix(after.Text, "<b>✅ 已完成") {
		t.Fatalf("legacy cancel overwrote delivery card: %+v", after)
	}
}

// TestGroupRuleFallbackClearFilterAndResetParamsBypassRuleReinjection covers
// T3-A2 finding 4: clearing filter or resetting params on a confirmation card
// that fell back from a saved rule must clear RuleID (while preserving rule
// items/backends/untouched settings) so control does not re-inject the blocked
// filter or parameters.
func TestGroupRuleFallbackClearFilterAndResetParamsBypassRuleReinjection(t *testing.T) {
	ctx := context.Background()

	t.Run("rule-filter-clear", func(t *testing.T) {
		e := newBotEnv(t, false, func(c *Config) { c.PollInterval = time.Hour })
		if _, err := e.ctrl.AllocateGroup(ctx, "100", control.GroupAllocation{
			ID: "-10001", Name: "规则群", Enabled: true, Backends: []string{"b1"},
			Limits: control.GroupLimits{Tasks: 20, UploadBytes: -1, DownloadBytes: -1},
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.ctrl.SaveRule(ctx, "200", control.RuleInput{
			Name:     "空筛选规则",
			Items:    []string{engine.ItemTCPPing},
			Backends: []string{"b1"},
			Filter:   model.Filter{IncludeRegex: "^NoSuchNode$"},
			Params:   &control.Params{TimeoutSeconds: 45},
		}); err != nil {
			t.Fatal(err)
		}

		e.groupMsg(t, &Message{MessageID: 630, ThreadID: 69, From: &User{ID: 200}, Text: "/test@TestBot #空筛选规则 " + nativeYAML})
		card := e.api.cardAt(t, -10001, 69)
		if !strings.Contains(card.Text, "筛选排除") {
			t.Fatalf("expected filter exclusion hint: %q", card.Text)
		}
		e.click(t, 200, card, lblClearFilter)
		e.click(t, 200, e.api.cardAt(t, -10001, 69), lblLaunch)

		tasks := e.tasks("200")
		if len(tasks) != 1 {
			t.Fatalf("expected 1 task after clearing rule filter, got %d (card=%q)", len(tasks), e.api.cardAt(t, -10001, 69).Text)
		}
		res := e.result(tasks[0].TaskID)
		if len(res.NodeOrder) != 4 || len(res.SelectedItems) != 1 || res.SelectedItems[0] != engine.ItemTCPPing {
			t.Fatalf("unexpected task result nodes=%d items=%v", len(res.NodeOrder), res.SelectedItems)
		}
	})

	t.Run("rule-params-reset", func(t *testing.T) {
		e := newBotEnv(t, false, func(c *Config) { c.PollInterval = time.Hour })
		if _, err := e.ctrl.RegisterBackend(ctx, "100", control.BackendInput{
			ID: "b1", Name: "本地", Kind: model.BackendLocal, State: model.BackendOnline,
			MaxConcurrentNodes: 16,
			Targets: []engine.Target{
				{Purpose: "latency", URL: "http://127.0.0.1:9"},
				{Purpose: "download", URL: "http://127.0.0.1:9/file", SizeBytes: 1024},
			},
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.ctrl.AllocateGroup(ctx, "100", control.GroupAllocation{
			ID: "-10001", Name: "规则群", Enabled: true, Backends: []string{"b1"},
			Limits: control.GroupLimits{Tasks: 20, UploadBytes: -1, DownloadBytes: -1},
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.ctrl.SaveRule(ctx, "200", control.RuleInput{
			Name:     "高并发规则",
			Items:    []string{engine.ItemTCPPing},
			Backends: []string{"b1"},
			Filter:   model.Filter{Include: []string{"US"}},
			Params:   &control.Params{Concurrency: 10},
		}); err != nil {
			t.Fatal(err)
		}
		// Lower backend concurrency ceiling after rule creation.
		if _, err := e.ctrl.RegisterBackend(ctx, "100", control.BackendInput{
			ID: "b1", Name: "本地", Kind: model.BackendLocal, State: model.BackendOnline,
			MaxConcurrentNodes: 2,
			Targets: []engine.Target{
				{Purpose: "latency", URL: "http://127.0.0.1:9"},
				{Purpose: "download", URL: "http://127.0.0.1:9/file", SizeBytes: 1024},
			},
		}); err != nil {
			t.Fatal(err)
		}

		e.groupMsg(t, &Message{MessageID: 631, ThreadID: 70, From: &User{ID: 200}, Text: "/test@TestBot #高并发规则 " + nativeYAML})
		card := e.api.cardAt(t, -10001, 70)
		if !strings.Contains(card.Text, "并发数 10") {
			t.Fatalf("expected concurrency ceiling hint: %q", card.Text)
		}
		e.click(t, 200, card, lblResetDefault)
		e.click(t, 200, e.api.cardAt(t, -10001, 70), lblLaunch)

		tasks := e.tasks("200")
		if len(tasks) != 1 {
			t.Fatalf("expected 1 task after resetting rule params, got %d (card=%q)", len(tasks), e.api.cardAt(t, -10001, 70).Text)
		}
		res := e.result(tasks[0].TaskID)
		if len(res.NodeOrder) != 2 || len(res.SelectedItems) != 1 || res.SelectedItems[0] != engine.ItemTCPPing {
			t.Fatalf("expected 2 US nodes with latency.tcp, got nodes=%d items=%v", len(res.NodeOrder), res.SelectedItems)
		}
		for _, id := range res.NodeOrder {
			if !strings.Contains(res.NodeNames[id], "US") {
				t.Fatalf("rule filter was not preserved: node=%q", res.NodeNames[id])
			}
		}
	})
}

func TestBotReportOptionsScopedGroupAndPersonalPrecedence(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	setupGroup(t, e)

	// Allocate a second group B (-10002) that keeps ReportPrefs nil (inherits instance defaults).
	if _, err := e.ctrl.AllocateGroup(ctx, "100", control.GroupAllocation{
		ID: "-10002", Name: "群 B", Enabled: true, Backends: []string{"b1"},
		Limits: control.GroupLimits{Tasks: 20, UploadBytes: -1, DownloadBytes: -1},
	}); err != nil {
		t.Fatal(err)
	}

	// Instance defaults: paper + ocean_grad + amber/sky + 7 tiers.
	if _, err := e.ctrl.SaveReportDefaults(ctx, "100", model.ReportPreferences{
		Theme:        model.ReportThemePaper,
		Style:        model.ReportStyleModern,
		ColorPreset:  model.ColorPresetOceanGrad,
		LatencyColor: model.MonoColorAmber,
		SpeedColor:   model.MonoColorSky,
		ScaleTiers:   model.ScaleTiersStandard,
	}); err != nil {
		t.Fatal(err)
	}

	// Group A (-10001): dark + emerald/rose + 9 tiers.
	gA, err := e.ctrl.Group(ctx, "-10001")
	if err != nil {
		t.Fatal(err)
	}
	polA := gA.Policy
	polA.ReportPrefs = &model.ReportPreferences{
		Theme:        model.ReportThemeDark,
		LatencyColor: model.MonoColorEmerald,
		SpeedColor:   model.MonoColorRose,
		ScaleTiers:   model.ScaleTiersFine,
	}
	if _, err := e.ctrl.ConfigureGroup(ctx, "100", "-10001", polA); err != nil {
		t.Fatal(err)
	}

	// User 200 personal prefs: ocean + minimal + sky/violet + 9 tiers.
	if _, err := e.ctrl.SaveUserPreferences(ctx, "200", control.UserPreferences{
		ReportPrefs: model.ReportPreferences{
			Theme:        model.ReportThemeOcean,
			Style:        model.ReportStyleMinimal,
			LatencyColor: model.MonoColorSky,
			SpeedColor:   model.MonoColorViolet,
			ScaleTiers:   model.ScaleTiersFine,
		},
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Group A task uses Group A report_prefs > Instance defaults (NOT user 200 personal prefs).
	optsA, _, _, err := e.bot.reportOptions(ctx, "200", control.TaskResult{GroupID: "-10001"}, langZH)
	if err != nil {
		t.Fatal(err)
	}
	if optsA.Theme != model.ReportThemeDark || optsA.Style != model.ReportStyleModern ||
		optsA.ColorPreset != model.ColorPresetOceanGrad || optsA.LatencyColor != model.MonoColorEmerald ||
		optsA.SpeedColor != model.MonoColorRose || optsA.ScaleTiers != model.ScaleTiersFine {
		t.Fatalf("Group A reportOptions = %+v", optsA)
	}

	// 2. Group B task (no group report_prefs) inherits Instance defaults (NOT user 200 personal prefs).
	optsB, _, _, err := e.bot.reportOptions(ctx, "200", control.TaskResult{GroupID: "-10002"}, langZH)
	if err != nil {
		t.Fatal(err)
	}
	if optsB.Theme != model.ReportThemePaper || optsB.Style != model.ReportStyleModern ||
		optsB.ColorPreset != model.ColorPresetOceanGrad || optsB.LatencyColor != model.MonoColorAmber ||
		optsB.SpeedColor != model.MonoColorSky || optsB.ScaleTiers != model.ScaleTiersStandard {
		t.Fatalf("Group B reportOptions = %+v", optsB)
	}

	// 3. Personal / DM task (GroupID == "") uses user 200 personal prefs > Instance defaults.
	optsDM, _, _, err := e.bot.reportOptions(ctx, "200", control.TaskResult{GroupID: ""}, langZH)
	if err != nil {
		t.Fatal(err)
	}
	if optsDM.Theme != model.ReportThemeOcean || optsDM.Style != model.ReportStyleMinimal ||
		optsDM.ColorPreset != model.ColorPresetOceanGrad || optsDM.LatencyColor != model.MonoColorSky ||
		optsDM.SpeedColor != model.MonoColorViolet || optsDM.ScaleTiers != model.ScaleTiersFine {
		t.Fatalf("DM reportOptions = %+v", optsDM)
	}

	// 4. Disabling Group A independent appearance immediately falls back to Instance defaults.
	polA.ReportPrefs = nil
	if _, err := e.ctrl.ConfigureGroup(ctx, "100", "-10001", polA); err != nil {
		t.Fatal(err)
	}
	optsAFallback, _, _, err := e.bot.reportOptions(ctx, "200", control.TaskResult{GroupID: "-10001"}, langZH)
	if err != nil {
		t.Fatal(err)
	}
	if optsAFallback.Theme != model.ReportThemePaper || optsAFallback.LatencyColor != model.MonoColorAmber ||
		optsAFallback.SpeedColor != model.MonoColorSky || optsAFallback.ScaleTiers != model.ScaleTiersStandard {
		t.Fatalf("Group A after clearing report_prefs = %+v, want instance defaults", optsAFallback)
	}
}

func TestBotReportOptionsScaleTiersClearsInheritedCustomThresholds(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	setupGroup(t, e)

	if _, err := e.ctrl.AllocateGroup(ctx, "100", control.GroupAllocation{
		ID: "-10002", Name: "群 B", Enabled: true, Backends: []string{"b1"},
		Limits: control.GroupLimits{Tasks: 20, UploadBytes: -1, DownloadBytes: -1},
	}); err != nil {
		t.Fatal(err)
	}

	instLat := []int{50, 150, 300, 600}
	instSpd := []float64{20, 100, 300, 800}
	if _, err := e.ctrl.SaveReportDefaults(ctx, "100", model.ReportPreferences{
		Theme:             model.ReportThemeLight,
		ScaleTiers:        model.ScaleTiersStandard,
		LatencyThresholds: instLat,
		SpeedThresholds:   instSpd,
	}); err != nil {
		t.Fatal(err)
	}

	// Group A (-10001): explicit ScaleTiers=9 (no custom thresholds) clears inherited instance custom thresholds.
	gA, err := e.ctrl.Group(ctx, "-10001")
	if err != nil {
		t.Fatal(err)
	}
	polA := gA.Policy
	polA.ReportPrefs = &model.ReportPreferences{ScaleTiers: model.ScaleTiersFine}
	if _, err := e.ctrl.ConfigureGroup(ctx, "100", "-10001", polA); err != nil {
		t.Fatal(err)
	}

	// Group B (-10002): Theme=dark only (ScaleTiers=0) preserves inherited instance custom thresholds.
	gB, err := e.ctrl.Group(ctx, "-10002")
	if err != nil {
		t.Fatal(err)
	}
	polB := gB.Policy
	polB.ReportPrefs = &model.ReportPreferences{Theme: model.ReportThemeDark}
	if _, err := e.ctrl.ConfigureGroup(ctx, "100", "-10002", polB); err != nil {
		t.Fatal(err)
	}

	optsA, _, _, err := e.bot.reportOptions(ctx, "200", control.TaskResult{GroupID: "-10001"}, langZH)
	if err != nil {
		t.Fatal(err)
	}
	if optsA.ScaleTiers != model.ScaleTiersFine || optsA.LatencyThresholds != nil || optsA.SpeedThresholds != nil {
		t.Fatalf("Group A reportOptions = %+v, want ScaleTiers=9 and nil custom thresholds", optsA)
	}

	optsB, _, _, err := e.bot.reportOptions(ctx, "200", control.TaskResult{GroupID: "-10002"}, langZH)
	if err != nil {
		t.Fatal(err)
	}
	if optsB.Theme != model.ReportThemeDark ||
		!slices.Equal(optsB.LatencyThresholds, instLat) ||
		!slices.Equal(optsB.SpeedThresholds, instSpd) {
		t.Fatalf("Group B reportOptions = %+v, want Theme=dark and preserved instance custom thresholds", optsB)
	}

	// Personal DM task: user 200 with ScaleTiers=9 clears inherited instance custom thresholds.
	if _, err := e.ctrl.SaveUserPreferences(ctx, "200", control.UserPreferences{
		ReportPrefs: model.ReportPreferences{ScaleTiers: model.ScaleTiersFine},
	}); err != nil {
		t.Fatal(err)
	}
	optsDMFine, _, _, err := e.bot.reportOptions(ctx, "200", control.TaskResult{GroupID: ""}, langZH)
	if err != nil {
		t.Fatal(err)
	}
	if optsDMFine.ScaleTiers != model.ScaleTiersFine || optsDMFine.LatencyThresholds != nil || optsDMFine.SpeedThresholds != nil {
		t.Fatalf("DM (ScaleTiers=9) reportOptions = %+v, want ScaleTiers=9 and nil custom thresholds", optsDMFine)
	}

	// Personal DM task: user 200 with Theme=ocean only (ScaleTiers=0) preserves inherited instance custom thresholds.
	if _, err := e.ctrl.SaveUserPreferences(ctx, "200", control.UserPreferences{
		ReportPrefs: model.ReportPreferences{Theme: model.ReportThemeOcean},
	}); err != nil {
		t.Fatal(err)
	}
	optsDMTheme, _, _, err := e.bot.reportOptions(ctx, "200", control.TaskResult{GroupID: ""}, langZH)
	if err != nil {
		t.Fatal(err)
	}
	if optsDMTheme.Theme != model.ReportThemeOcean ||
		!slices.Equal(optsDMTheme.LatencyThresholds, instLat) ||
		!slices.Equal(optsDMTheme.SpeedThresholds, instSpd) {
		t.Fatalf("DM (Theme=ocean) reportOptions = %+v, want Theme=ocean and preserved instance custom thresholds", optsDMTheme)
	}
}
