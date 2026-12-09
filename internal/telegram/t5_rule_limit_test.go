package telegram

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
)

// saveWideRule saves rule 宽规则 of user 200 on backends b1,b2,b3 (raising the
// limit to allow it) and then lowers the limit to max.
func saveWideRule(t *testing.T, e *botEnv, max int) control.Rule {
	t.Helper()
	ctx := context.Background()
	registerBackend(t, e, "b2", "二号", false)
	registerBackend(t, e, "b3", "三号", false)
	if _, err := e.ctrl.SaveTaskSettings(ctx, "100", control.TaskSettings{MaxBackends: 3}); err != nil {
		t.Fatal(err)
	}
	rule, err := e.ctrl.SaveRule(ctx, "200", control.RuleInput{
		Name: "宽规则", Items: []string{engine.ItemTCPPing}, Backends: []string{"b1", "b2", "b3"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.ctrl.SaveTaskSettings(ctx, "100", control.TaskSettings{MaxBackends: max}); err != nil {
		t.Fatal(err)
	}
	return rule
}

func TestSavedRuleAboveLimitIsRefused(t *testing.T) {
	ctx := context.Background()
	sub := koipySubscription(t)
	for _, form := range []string{"/test #宽规则 ", "/test 宽规则 "} {
		e := newBotEnv(t, false)
		saveWideRule(t, e, 1)
		reply := e.send(200, form+sub)
		if !strings.Contains(reply, "最多 1 个后端") || !strings.Contains(reply, "请编辑规则") {
			t.Fatalf("%q reply = %q", form, reply)
		}
		if n := len(e.tasks("200")); n != 0 {
			t.Fatalf("%q created %d task(s)", form, n)
		}
	}

	// The default rule on a direct launch is refused the same way.
	e := newBotEnv(t, false)
	rule := saveWideRule(t, e, 2)
	if _, err := e.ctrl.SaveUserPreferences(ctx, "200", control.UserPreferences{DefaultRuleID: rule.ID}); err != nil {
		t.Fatal(err)
	}
	if reply := e.send(200, "/test "+sub); !strings.Contains(reply, "最多 2 个后端") || !strings.Contains(reply, "请编辑规则") {
		t.Fatalf("default rule reply = %q", reply)
	}
	if n := len(e.tasks("200")); n != 0 {
		t.Fatalf("default rule created %d task(s)", n)
	}

	// Within the limit the rule runs on all of its backends.
	e = newBotEnv(t, false)
	saveWideRule(t, e, 3)
	if reply := e.send(200, "/test #宽规则 "+sub); !strings.Contains(reply, "排队中") {
		t.Fatalf("rule within limit reply = %q", reply)
	}
	if task, _ := e.lastTask(t); !slices.Equal(task.Backends, []string{"b1", "b2", "b3"}) {
		t.Fatalf("rule backends = %v", task.Backends)
	}
}

func TestSavedRuleWithHiddenBackendIsRefused(t *testing.T) {
	ctx := context.Background()
	sub := koipySubscription(t)
	e := newBotEnv(t, false)
	registerBackend(t, e, "b2", "二号", false)
	if _, err := e.ctrl.SaveTaskSettings(ctx, "100", control.TaskSettings{MaxBackends: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ctrl.SaveRule(ctx, "200", control.RuleInput{
		Name: "含隐藏", Items: []string{engine.ItemTCPPing}, Backends: []string{"b1", "b2"},
	}); err != nil {
		t.Fatal(err)
	}
	// The administrator hides b2 after the rule was saved.
	registerBackend(t, e, "b2", "二号", true)
	reply := e.send(200, "/test #含隐藏 "+sub)
	if !strings.Contains(reply, "不可用的后端") || !strings.Contains(reply, "请编辑规则") {
		t.Fatalf("hidden rule reply = %q", reply)
	}
	if n := len(e.tasks("200")); n != 0 {
		t.Fatalf("hidden rule created %d task(s)", n)
	}
}

func TestGroupRuleAboveLimitIsRefusedAndNotesShown(t *testing.T) {
	ctx := context.Background()
	sub := koipySubscription(t)

	e := newBotEnv(t, false)
	setupGroup(t, e)
	saveWideRule(t, e, 1)
	e.groupSend(t, 200, 81, "/test@TestBot 宽规则 "+sub)
	if got := e.api.cardAt(t, -10001, 81).Text; !strings.Contains(got, "最多 1 个后端") || !strings.Contains(got, "请编辑规则") {
		t.Fatalf("group rule card = %q", got)
	}
	if n := len(e.tasks("200")); n != 0 {
		t.Fatalf("group rule created %d task(s)", n)
	}

	// A remembered personal selection above the limit is cut when falling back to
	// personal quota, and the group card says so.
	e = newBotEnv(t, false)
	setupGroup(t, e)
	registerBackend(t, e, "b2", "二号", false)
	if _, err := e.ctrl.SaveTaskSettings(ctx, "100", control.TaskSettings{MaxBackends: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ctrl.SaveUserPreferences(ctx, "200", control.UserPreferences{DefaultBackends: []string{"b2", "b1"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ctrl.SaveTaskSettings(ctx, "100", control.TaskSettings{MaxBackends: 1}); err != nil {
		t.Fatal(err)
	}
	// Disable group backends so /test@TestBot auto-falls back to personal quota.
	g, err := e.ctrl.Group(ctx, "-10001")
	if err != nil {
		t.Fatal(err)
	}
	g.Policy.Backends = nil
	if _, err := e.ctrl.ConfigureGroup(ctx, "100", g.ID, g.Policy); err != nil {
		t.Fatal(err)
	}
	e.groupSend(t, 200, 82, "/test@TestBot "+sub)
	confirmCard := e.api.cardAt(t, -10001, 82)
	if !strings.Contains(confirmCard.Text, "二号") || !strings.Contains(confirmCard.Text, "已自动使用个人额度") {
		t.Fatalf("group note confirm card = %q", confirmCard.Text)
	}
	e.click(t, 200, confirmCard, lblLaunch)
	if task, _ := e.lastTask(t); !slices.Equal(task.Backends, []string{"b2"}) {
		t.Fatalf("backends = %v", task.Backends)
	}

	// Re-enable group backend: /test?s=b1@TestBot without nodes opens the unified
	// group test/invitation card with b1 pre-selected.
	g.Policy.Backends = []string{"b1"}
	if _, err := e.ctrl.ConfigureGroup(ctx, "100", g.ID, g.Policy); err != nil {
		t.Fatal(err)
	}
	e.groupSend(t, 200, 83, "/test?s=b1@TestBot")
	if got := e.api.cardAt(t, -10001, 83).Text; !strings.Contains(got, "测试邀请") || !strings.Contains(got, "本地") {
		t.Fatalf("no-input query card = %q", got)
	}
}

func TestReplyRuleTokenAndClampNotes(t *testing.T) {
	ctx := context.Background()
	sub := koipySubscription(t)

	got, err := parseTestArgs(langZH, "", "常用 HK", sourceReply, func(s string) bool { return s == "常用" })
	if err != nil || got.Launch.Preset != "常用" || got.Launch.Overrides.Include != "(?i)HK" {
		t.Fatalf("reply rule token = %+v %v", got.Launch, err)
	}

	// Replying with a bare rule name runs the rule.
	e := newBotEnv(t, false)
	saveWideRule(t, e, 3)
	msg := &Message{MessageID: 2, From: &User{ID: 200}, Chat: Chat{ID: 200, Type: "private"}, Text: "/test 宽规则 HK",
		ReplyTo: &Message{MessageID: 1, From: &User{ID: 200}, Chat: Chat{ID: 200, Type: "private"}, Text: sub}}
	if err := e.bot.HandleUpdate(ctx, Update{Message: msg}); err != nil {
		t.Fatal(err)
	}
	task, names := e.lastTask(t)
	if !slices.Equal(task.Backends, []string{"b1", "b2", "b3"}) || !slices.Equal(names, []string{"hk 03"}) {
		t.Fatalf("reply rule task backends=%v nodes=%v", task.Backends, names)
	}

	// The backend card cuts a remembered selection above the limit and says so.
	e = newBotEnv(t, false)
	registerBackend(t, e, "b2", "二号", false)
	if _, err := e.ctrl.SaveTaskSettings(ctx, "100", control.TaskSettings{MaxBackends: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ctrl.SaveUserPreferences(ctx, "200", control.UserPreferences{DefaultBackends: []string{"b2", "b1"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ctrl.SaveTaskSettings(ctx, "100", control.TaskSettings{MaxBackends: 1}); err != nil {
		t.Fatal(err)
	}
	e.send(200, "/backends")
	card := e.api.cardAt(t, 200, 0)
	if !strings.Contains(card.Text, "本次只使用") || !strings.Contains(card.Text, "已选 1/2") {
		t.Fatalf("backend card = %q", card.Text)
	}
	findButton(t, card, "✓ 二号")
}
