package telegram

import (
	"context"
	"strings"
	"testing"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
)

// A group /test #rule that cannot start (personal quota exhausted on the
// rule's backend) falls back to a DM confirmation whose preview uses the
// rule's backends, not the default ones.
func TestGroupRuleFallbackPreviewKeepsRuleBackends(t *testing.T) {
	ctx := context.Background()
	sub := koipySubscription(t)
	e := newBotEnv(t, false)
	registerBackend(t, e, "b2", "二号", false)
	if _, err := e.ctrl.AllocateGroup(ctx, "100", control.GroupAllocation{
		ID: "-10001", Name: "测试群", Enabled: true, Backends: []string{"b1", "b2"},
		Limits: control.GroupLimits{Tasks: 20, UploadBytes: -1, DownloadBytes: -1},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ctrl.SaveRule(ctx, "200", control.RuleInput{
		Name: "二号规则", Items: []string{engine.ItemTCPPing}, Backends: []string{"b2"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ctrl.SetQuota(ctx, "100", control.QuotaInput{
		Scope: "u:200", BackendID: "b2",
		Limits: control.GroupLimits{Tasks: 0, UploadBytes: -1, DownloadBytes: -1},
	}); err != nil {
		t.Fatal(err)
	}

	e.groupSend(t, 200, 91, "/test@TestBot #二号规则 "+sub)
	card := e.api.cardAt(t, -10001, 91)
	if !strings.Contains(card.Text, "群测试就绪") || !strings.Contains(card.Text, "二号规则") || !strings.Contains(card.Text, "二号") || strings.Contains(card.Text, "本地") {
		t.Fatalf("fallback confirmation card must preserve rule backend 二号 only: %q", card.Text)
	}
	if !strings.Contains(card.Text, "额度") {
		t.Fatalf("fallback card lacks quota hint: %q", card.Text)
	}
	if n := len(e.tasks("200")); n != 0 {
		t.Fatalf("quota-blocked rule created %d task(s)", n)
	}
	// Initiator can switch quota in place and launch without leaving the group.
	e.click(t, 200, card, lblAdjust)
	e.click(t, 200, e.api.cardAt(t, -10001, 91), "💳 切回本群额度")
	e.click(t, 200, e.api.cardAt(t, -10001, 91), lblBackConfirm)
	e.click(t, 200, e.api.cardAt(t, -10001, 91), lblLaunch)
	if jobs, err := e.ctrl.ScopedTasks(ctx, "200", "-10001"); err != nil || len(jobs) != 1 {
		t.Fatalf("group tasks after in-place quota switch = %v err=%v", jobs, err)
	}
}

// Launch adjustment notes stored for a group task card stay on the card
// across later progress edits and refreshes.
func TestGroupCardKeepsNotesAcrossProgressEdits(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	if _, err := e.ctrl.AllocateGroup(ctx, "100", control.GroupAllocation{
		ID: "-10001", Name: "直测群", Enabled: true, Backends: []string{"b1"},
		Limits: control.GroupLimits{Tasks: 20, UploadBytes: -1, DownloadBytes: -1},
	}); err != nil {
		t.Fatal(err)
	}
	group := Chat{ID: -10001, Type: "supergroup"}
	msg := &Message{
		From: &User{ID: 200}, Chat: group, ThreadID: 92, MessageID: 601,
		Text:    "/test@TestBot #fast",
		ReplyTo: &Message{From: &User{ID: 200}, Chat: group, ThreadID: 92, MessageID: 600, Text: nativeYAML},
	}
	if err := e.bot.HandleUpdate(ctx, Update{Message: msg}); err != nil {
		t.Fatal(err)
	}
	jobs, err := e.ctrl.ScopedTasks(ctx, "200", "-10001")
	if err != nil || len(jobs) != 1 {
		t.Fatalf("group tasks = %v err=%v", jobs, err)
	}
	card := e.api.cardAt(t, -10001, 92)
	const note = "ℹ️ 测试调整说明"
	d := delivery{Task: jobs[0].TaskID, Chat: -10001, Thread: 92, Kind: "group"}
	if err := e.bot.setCardNotes(ctx, d, []string{note}); err != nil {
		t.Fatal(err)
	}

	e.click(t, 200, card, "🔄 刷新")
	if got := e.api.cardAt(t, -10001, 92).Text; !strings.Contains(got, note) {
		t.Fatalf("refreshed card lost notes: %q", got)
	}
	e.dispatch(jobs[0].TaskID)
	e.bot.drain(ctx)
	var got string
	e.api.mu.Lock()
	for _, m := range e.api.messages {
		if m.ChatID == -10001 && m.ID == card.ID {
			got = m.Text
		}
	}
	e.api.mu.Unlock()
	if !strings.HasPrefix(got, "<b>✅ 已完成") || !strings.Contains(got, note) {
		t.Fatalf("progress edit lost notes: %q", got)
	}
	// No completion notice: the edited card is the last message of the topic.
	if done := e.api.cardAt(t, -10001, 92); done.ID != card.ID || strings.Contains(e.api.allMessages(), "测试已结束") {
		t.Fatalf("completion notice = %+v", done)
	}
}

func TestBackendRunLinesShowSubscriptionDNSNotice(t *testing.T) {
	status := model.TaskStatus{BackendNames: map[string]string{"b1": "本地", "b2": "二号"}}
	one := []control.BackendRun{{BackendID: "b1", State: control.RunCompleted, Notices: []string{control.NoticeSubscriptionDNSUnsupported}}}
	if got := strings.Join(formatBackendRunLines(langZH, status, one), "\n"); !strings.Contains(got, "不支持订阅 DNS") {
		t.Fatalf("zh notice missing: %q", got)
	}
	two := append(one, control.BackendRun{BackendID: "b2", State: control.RunCompleted})
	got := strings.Join(formatBackendRunLines(langEN, status, two), "\n")
	if !strings.Contains(got, "does not support the subscription DNS config") || strings.Count(got, "⚠️") != 1 {
		t.Fatalf("en notice: %q", got)
	}
}
