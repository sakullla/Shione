package telegram

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/worker"
)

func TestGroupInviteWithoutMemberOffersPrivateSubmission(t *testing.T) {
	e := newBotEnvWithExecutor(t, true, worker.NewLocalExecutor(worker.LocalOptions{StateDir: t.TempDir(), BackendID: "b1"}), func(c *Config) { c.PollInterval = time.Hour })
	setupGroup(t, e)
	for i, tc := range []struct{ name, text, reply string }{
		{"mention", "@TestBot", "null"},
		{"addressed command", "/invite@TestBot", "null"},
		{"reply to bot prompt", "/invite@TestBot", `{"from":{"id":900,"is_bot":true,"username":"TestBot"}}`},
		{"implicit topic reply", "/invite@TestBot", `{"message_id":51,"from":{"id":301},"forum_topic_created":{"name":"闲聊"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &Message{MessageID: int64(95 + i), ThreadID: 51, From: &User{ID: 200}, Chat: Chat{ID: -10001, Type: "supergroup"}, Text: tc.text}
			if err := json.Unmarshal([]byte(tc.reply), &m.ReplyTo); err != nil {
				t.Fatal(err)
			}
			if err := e.bot.HandleUpdate(t.Context(), Update{Message: m}); err != nil {
				t.Fatal(err)
			}
			card := e.api.cardAt(t, -10001, 51)
			if !strings.Contains(card.Text, "测试邀请") || card.Reply.MessageID != m.MessageID {
				t.Fatalf("group prompt: %s", card.Text)
			}
			_, payload, ok := strings.Cut(findButton(t, card, "💬 私聊提交").URL, "?start=")
			if !ok {
				t.Fatal("missing private submission link")
			}
			if got := e.send(301, "/start "+payload); !strings.Contains(got, "不属于") {
				t.Fatalf("another member could open the invitation: %s", got)
			}
			if got := e.send(200, "/start "+payload); !strings.Contains(got, "受邀提交节点") {
				t.Fatalf("sender could not open the invitation: %s", got)
			}
			if tc.name == "mention" {
				e.sendDocument(200, "nodes.yaml", []byte(nativeYAML))
				previewCard := e.api.cardAt(t, 200, 0)
				if !strings.Contains(previewCard.Text, "受邀预览确认") {
					t.Fatalf("expected invitee preview confirm card, got: %s", previewCard.Text)
				}
				e.click(t, 200, previewCard, "✅ 确认开测")
				tasks, err := e.ctrl.ScopedTasks(t.Context(), "200", "-10001")
				if err != nil || len(tasks) != 1 {
					t.Fatalf("group tasks after submission: %v, %v", tasks, err)
				}
				// Exercise a task that outlives the invitation link.
				now := e.bot.now().Add(16 * time.Minute)
				e.bot.now = func() time.Time { return now }
				if err := e.bot.cleanup(t.Context()); err != nil {
					t.Fatal(err)
				}
				e.dispatch(tasks[0].TaskID)
				e.api.photoFault, e.api.photoCode = 1, 429
				e.bot.drain(t.Context())
				e.bot.cleanGroupSources(t.Context())
				invitation := [2]int64{m.Chat.ID, card.ID}
				if slices.Contains(e.api.deleted, invitation) || e.api.photoCount() != 0 {
					t.Fatal("invitation removed or report sent before retry")
				}
				now = now.Add(time.Minute)
				e.bot.drain(t.Context())
				e.bot.cleanGroupSources(t.Context())
				if e.api.photoCount() == 0 {
					t.Fatal("no group report")
				}
				if photo := e.api.photo(0); photo.ChatID != m.Chat.ID || photo.ThreadID != m.ThreadID {
					t.Fatalf("report destination: %d/%d", photo.ChatID, photo.ThreadID)
				}
				// Legacy auto-delete trigger is removed so the completed group card stays actionable.
				if slices.Contains(e.api.deleted, invitation) {
					t.Fatal("completed group invitation card should remain in place and actionable")
				}
			}
		})
	}
}

func TestInvitationIsBoundToRecipientAndSponsor(t *testing.T) {
	ctx := context.Background()
	e := newBotEnvWithExecutor(t, false, worker.NewLocalExecutor(worker.LocalOptions{StateDir: t.TempDir(), BackendID: "b1"}))
	setupGroup(t, e)
	msg := &Message{From: &User{ID: 200}, Chat: Chat{ID: -10001, Type: "supergroup"}, ThreadID: 51, Text: "/invite@TestBot", ReplyTo: &Message{From: &User{ID: 301}}}
	if err := e.bot.HandleUpdate(ctx, Update{Message: msg}); err != nil {
		t.Fatal(err)
	}
	card := e.api.cardAt(t, -10001, 51)
	inviteBtn := findButton(t, card, "💬 私聊提交")
	if inviteBtn.Style != "primary" {
		t.Fatalf("invite CTA style = %q, want primary", inviteBtn.Style)
	}
	_, code, ok := strings.Cut(inviteBtn.URL, "?start=invite_")
	if !ok {
		t.Fatal("missing invite link")
	}
	if got := e.send(302, "/start invite_"+code); !strings.Contains(got, "不属于") {
		t.Fatal(got)
	}
	if got := e.send(301, "/start invite_"+code); !strings.Contains(got, "受邀提交节点") {
		t.Fatal(got)
	}
	e.sendDocument(301, "nodes.yaml", []byte(nativeYAML))
	preview := e.api.cardAt(t, 301, 0)
	if !strings.Contains(preview.Text, "受邀预览确认") {
		t.Fatalf("expected preview confirmation card: %s", preview.Text)
	}
	e.click(t, 301, preview, "✅ 确认开测")
	if got := e.send(301, "/start invite_"+code); !strings.Contains(got, "已使用") {
		t.Fatalf("replay: %s; history: %s", got, e.api.allMessages())
	}
	if _, err := e.ctrl.Backends(ctx, "301"); err == nil {
		t.Fatal("guest acquired personal grant")
	}
	jobs, err := e.ctrl.ScopedTasks(ctx, "200", "-10001")
	if err != nil || len(jobs) != 1 {
		t.Fatalf("expected one group test: %v %v %s", jobs, err, e.api.allMessages())
	}
	if len(e.result(jobs[0].TaskID).SelectedItems) == 0 {
		t.Fatal("expected selected items from quick preset")
	}
	if got := e.api.cardAt(t, -10001, 51).Text; strings.Contains(got, "US Node") {
		t.Fatal("group saw input")
	}
}

func TestRestrictedGroupReceivesOnlySummary(t *testing.T) {
	for _, mode := range []string{"private", "listed"} {
		t.Run(mode, func(t *testing.T) {
			e := newBotEnv(t, true, func(c *Config) { c.PollInterval = time.Hour })
			setupGroup(t, e)
			ctx := context.Background()
			code := e.launchFor(t, 200, 42, "🏢 本群额度")
			p, err := e.ctrl.Preview(ctx, "200", control.PreviewRequest{GroupID: "-10001", ContinuationID: code, Input: control.InputRequest{Value: nativeYAML}, Items: []string{"latency.tcp"}, Backends: []string{"b1"}})
			if err != nil {
				t.Fatal(err)
			}
			task, err := e.ctrl.Submit(ctx, "200", control.SubmitRequest{DraftID: p.DraftID, Revision: p.Revision})
			if err != nil {
				t.Fatal(err)
			}
			g, err := e.ctrl.Group(ctx, "-10001")
			if err != nil {
				t.Fatal(err)
			}
			g.Policy.PrivateDetails = mode == "private"
			g.Policy.ListedOnly = mode == "listed"
			g.Policy.TelegramUsers = []string{"200"}
			if _, err = e.ctrl.ConfigureGroup(ctx, "100", g.ID, g.Policy); err != nil {
				t.Fatal(err)
			}
			e.dispatch(task.TaskID)
			e.bot.drain(ctx)
			card := e.api.cardAt(t, -10001, 42)
			if !strings.Contains(card.Text, "已完成") || strings.Contains(e.api.allMessages(), "测试已结束") {
				t.Fatalf("unexpected group terminal card: %s", e.api.allMessages())
			}
			if mode == "private" {
				// PrivateDetails suppresses group report images and explains why on the card.
				if e.api.photoCount() != 0 || !strings.Contains(card.Text, "私密详情") {
					t.Fatalf("expected private summary with suppression note and no image: photos=%d text=%q", e.api.photoCount(), card.Text)
				}
			} else {
				// ListedOnly gates group quota/initiation only and no longer blocks group auto-image delivery.
				if e.api.photoCount() != 1 {
					t.Fatalf("expected ListedOnly group to auto-deliver 1 report image, got %d", e.api.photoCount())
				}
			}
		})
	}
}

func TestPrivateTestCommandAndExpiredSelfInvitation(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	if got := e.send(200, "/test"); !strings.Contains(got, "回复") {
		t.Fatal(got)
	}
	// /preview replying to a node message opens preview without launching.
	previewMsg := &Message{From: &User{ID: 200}, Chat: Chat{ID: 200, Type: "private"}, Text: "/preview", ReplyTo: &Message{Text: nativeYAML}}
	if err := e.bot.HandleUpdate(ctx, Update{Message: previewMsg}); err != nil {
		t.Fatal(err)
	}
	if got := e.api.cardAt(t, 200, 0).Text; !strings.Contains(got, "节点　4 个") {
		t.Fatal(got)
	}
	if jobs := e.tasks("200"); len(jobs) != 0 {
		t.Fatal("preview ran before confirmation")
	}
	// /test replying to a node message launches directly in 1 step.
	testMsg := &Message{From: &User{ID: 200}, Chat: Chat{ID: 200, Type: "private"}, Text: "/test", ReplyTo: &Message{Text: nativeYAML}}
	if err := e.bot.HandleUpdate(ctx, Update{Message: testMsg}); err != nil {
		t.Fatal(err)
	}
	if got := e.api.cardAt(t, 200, 0).Text; !strings.HasPrefix(got, "<b>⏳ 排队中") {
		t.Fatalf("expected direct launch progress card, got %q", got)
	}
	if jobs := e.tasks("200"); len(jobs) != 1 {
		t.Fatalf("expected 1 task from direct /test, got %d", len(jobs))
	}
	// Private /invite is retired as a self-invite slot and returns concise guidance instead.
	guide := e.send(200, "/invite")
	if !strings.Contains(guide, "群聊") || !strings.Contains(guide, "/test") {
		t.Fatalf("private /invite guidance = %q", guide)
	}
	if slot, err := e.bot.activeKey(ctx, 200); err != nil || strings.HasPrefix(slot, "invite_") {
		t.Fatalf("private /invite unexpectedly created slot %q err=%v", slot, err)
	}
	// Group invitation expires cleanly after 15m TTL.
	setupGroup(t, e)
	if err := e.bot.HandleUpdate(ctx, Update{Message: &Message{
		MessageID: 15, ThreadID: 52, From: &User{ID: 200},
		Chat: Chat{ID: -10001, Type: "supergroup"}, Text: "/invite@TestBot",
	}}); err != nil {
		t.Fatal(err)
	}
	_, code, ok := strings.Cut(findButton(t, e.api.cardAt(t, -10001, 52), "💬 私聊提交").URL, "?start=invite_")
	if !ok {
		t.Fatal("missing group invite link")
	}
	future := e.bot.now().Add(16 * time.Minute)
	e.bot.now = func() time.Time { return future }
	if got := e.send(200, "/start invite_"+code); !strings.Contains(got, "过期") {
		t.Fatal(got)
	}
}

func TestGroupReplySourceDeletedAfterDraftAndPrivateCardRestored(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, true, func(c *Config) { c.PollInterval = time.Hour })
	setupGroup(t, e)
	group := Chat{ID: -10001, Type: "supergroup"}
	msg := &Message{From: &User{ID: 200}, Chat: group, ThreadID: 76, MessageID: 81, Text: "/test@TestBot", ReplyTo: &Message{From: &User{ID: 200}, Chat: group, ThreadID: 76, MessageID: 79, Text: nativeYAML}}
	if err := e.bot.HandleUpdate(ctx, Update{Message: msg}); err != nil {
		t.Fatal(err)
	}
	card := e.api.cardAt(t, -10001, 76)
	if !strings.Contains(card.Text, "群测试就绪") || !strings.Contains(card.Text, "4 个有效节点") || strings.Contains(card.Text, "US Node") {
		t.Fatalf("confirmation card = %q", card.Text)
	}
	// Sensitive replied source (79) and command (81) are queued immediately on receipt.
	e.bot.cleanGroupSources(ctx)
	e.bot.cleanGroupSources(ctx)
	e.api.mu.Lock()
	d := append([][2]int64(nil), e.api.deleted...)
	e.api.mu.Unlock()
	if len(d) != 2 || d[0][0] != -10001 || d[1][0] != -10001 ||
		!(d[0][1] == 79 && d[1][1] == 81 || d[0][1] == 81 && d[1][1] == 79) {
		t.Fatal(d)
	}
	// Clicking "立即开测" launches in place and edits the confirmation card into progress.
	e.click(t, 200, card, lblLaunch)
	live := e.api.cardAt(t, -10001, 76)
	if live.ID != card.ID || !strings.Contains(live.Text, "⏳ 排队中") {
		t.Fatalf("in-place progress card = %+v", live)
	}
	jobs, err := e.ctrl.ScopedTasks(ctx, "200", "-10001")
	if err != nil || len(jobs) != 1 {
		t.Fatal(err)
	}
	e.dispatch(jobs[0].TaskID)
	e.bot.drain(ctx)
	notice := e.api.cardAt(t, -10001, 76)
	if !strings.Contains(notice.Text, "已完成") || notice.ID != card.ID {
		t.Fatalf("topic card %d, expected %d, body %s", notice.ID, card.ID, notice.Text)
	}
	findButton(t, notice, lblNewTest)
	var groupPages int
	for i := range e.api.photoCount() {
		p := e.api.photo(i)
		if p.ChatID == -10001 {
			groupPages++
			if p.ThreadID != 76 || p.Method != "sendPhoto" {
				t.Fatalf("group report destination or format: %d, %s", p.ThreadID, p.Method)
			}
		}
	}
	if groupPages != 1 {
		t.Fatalf("expected one group image, got %d", groupPages)
	}
	var left int
	if err = e.bot.db.QueryRow("SELECT count(*) FROM tg_group_sources").Scan(&left); err != nil || left != 0 {
		t.Fatal("raw group input retained")
	}
}

func TestReportStillArrivesWhenUserDeletesProgressCard(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, true, func(c *Config) { c.PollInterval = time.Hour })
	e.send(200, "/test #fast "+nativeYAML)
	original := e.api.cardAt(t, 200, 0)
	e.api.mu.Lock()
	for i, m := range e.api.messages {
		if m.ID == original.ID && m.ChatID == original.ChatID {
			e.api.messages = append(e.api.messages[:i], e.api.messages[i+1:]...)
			break
		}
	}
	e.api.mu.Unlock()
	e.dispatch(e.tasks("200")[0].TaskID)
	e.bot.drain(ctx)
	e.bot.drain(ctx)
	e.bot.drain(ctx)
	restored := e.api.cardAt(t, 200, 0)
	findButton(t, restored, "➕ 新测试")
	if restored.ID == original.ID || e.api.photoCount() != 1 {
		t.Fatal("expected a replacement card and exactly one automatic report")
	}
}

func TestInviteFiltersNodesBeforeSubmission(t *testing.T) {
	for _, source := range []string{"group command", "private command", "subscription arguments", "file caption"} {
		t.Run(source, func(t *testing.T) {
			e := newBotEnvWithExecutor(t, true, worker.NewLocalExecutor(worker.LocalOptions{StateDir: t.TempDir(), BackendID: "b1"}), func(c *Config) { c.PollInterval = time.Hour })
			const patterns = " 日本 过期|剩余"
			switch source {
			case "group command":
				setupGroup(t, e)
				m := &Message{MessageID: 5, ThreadID: 51, From: &User{ID: 200}, ReplyTo: &Message{From: &User{ID: 301}}, Chat: Chat{ID: -10001, Type: "supergroup"}, Text: "/invite@TestBot" + patterns}
				if err := e.bot.HandleUpdate(t.Context(), Update{Message: m}); err != nil {
					t.Fatal(err)
				}
				card := e.api.cardAt(t, -10001, 51)
				_, payload, _ := strings.Cut(findButton(t, card, "💬 私聊提交").URL, "?start=")
				e.send(301, "/start "+payload)
				e.sendDocument(301, "nodes.yaml", []byte(koipyYAML))
				e.click(t, 301, e.api.cardAt(t, 301, 0), "✅ 确认开测")
				tasks, err := e.ctrl.ScopedTasks(t.Context(), "200", "-10001")
				if err != nil || len(tasks) != 1 {
					t.Fatalf("group tasks: %v, %v; messages: %s", tasks, err, e.api.allMessages())
				}
				result := e.result(tasks[0].TaskID)
				if len(result.NodeOrder) != 1 || result.NodeNames[result.NodeOrder[0]] != "日本 06" {
					t.Fatalf("group nodes: %v", result.NodeNames)
				}
				return
			case "private command":
				e.send(200, "/test?include=日本&exclude=过期|剩余 #fast "+koipyYAML)
			case "file caption":
				e.sendDocumentWithCaption(200, "nodes.yaml", []byte(koipyYAML), "/test?include=日本&exclude=过期|剩余 #fast")
			case "subscription arguments":
				sub := koipySubscription(t)
				if got := e.send(200, "/test #fast "+sub+" ["); !strings.Contains(got, "无效") {
					t.Fatalf("invalid regex: %s", got)
				}
				e.send(200, "/test #fast "+sub+patterns)
			}
			_, names := e.lastTask(t)
			if !slices.Equal(names, []string{"日本 06"}) {
				t.Fatalf("nodes = %v", names)
			}
		})
	}
}

func TestPrivateSelfInviteUsesSingleLiveProgressCardAndActionableErrors(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, true, func(c *Config) { c.PollInterval = time.Hour })

	// Unsupported protocol returns clear reason + format guidance without launching.
	bad := e.send(200, "/test socks5://127.0.0.1:1080#bad")
	if !strings.Contains(bad, "socks5://") || !strings.Contains(bad, "Clash/Mihomo YAML") {
		t.Fatalf("unexpected direct test error: %q", bad)
	}
	beforeValid := e.api.count()

	// Valid YAML via /test submits immediately and binds ONE live progress card (no extra text confirmation).
	e.send(200, "/test #fast "+nativeYAML)
	if got := e.api.count(); got != beforeValid+1 {
		t.Fatalf("messages after submit = %d (was %d); history:\n%s", got, beforeValid, e.api.allMessages())
	}
	progress := e.api.cardAt(t, 200, 0)
	if !strings.HasPrefix(progress.Text, "<b>⏳ 排队中 · 0%</b>") {
		t.Fatalf("expected live progress card immediately, got: %q", progress.Text)
	}
	if strings.Contains(e.api.allMessages(), "报告将发送到本对话") {
		t.Fatalf("redundant plain-text confirmation was sent:\n%s", e.api.allMessages())
	}

	// Draining edits the same progress card in place and delivers the report.
	jobs := e.tasks("200")
	if len(jobs) != 1 {
		t.Fatalf("tasks = %d, want 1", len(jobs))
	}
	e.dispatch(jobs[0].TaskID)
	e.bot.drain(ctx)
	terminal := e.api.cardAt(t, 200, 0)
	if terminal.ID != progress.ID {
		t.Fatalf("terminal card ID %d != progress card ID %d", terminal.ID, progress.ID)
	}
	if e.api.count() != beforeValid+1 {
		t.Fatalf("drain created extra text messages: %d (want %d)", e.api.count(), beforeValid+1)
	}
	if e.api.photoCount() != 1 {
		t.Fatalf("photos = %d, want 1", e.api.photoCount())
	}
}
