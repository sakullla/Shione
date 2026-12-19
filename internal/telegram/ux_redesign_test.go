package telegram

import (
	"context"
	"strings"
	"testing"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
)

func TestUnauthorizedOnboardingRefreshAndBindingLifecycle(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false, func(c *Config) { c.MiniAppName = "workbench" })

	// 1. Unregistered user /start shows friendly onboarding card with copyable ID,
	//    Web /link & admin /grant guidance, Refresh/Help/MiniApp buttons, and NO 9 unusable buttons.
	e.send(300, "/start")
	onboard := e.api.cardAt(t, 300, 0)
	if !strings.Contains(onboard.Text, "尚未开通个人测试") ||
		!strings.Contains(onboard.Text, "<code>300</code>") ||
		!strings.Contains(onboard.Text, "/link") ||
		!strings.Contains(onboard.Text, "/grant 300") {
		t.Fatalf("unregistered /start card = %q", onboard.Text)
	}
	if len(onboard.Markup.Rows) != 2 {
		t.Fatalf("onboarding rows = %d, want 2 (refresh/help + mini app): %+v", len(onboard.Markup.Rows), onboard.Markup.Rows)
	}
	findButton(t, onboard, "🔄 刷新状态")
	findButton(t, onboard, "❓ 使用帮助")
	findButton(t, onboard, "🌐 打开工作台")
	for _, row := range onboard.Markup.Rows {
		for _, btn := range row {
			if strings.Contains(btn.Text, "我的任务") || strings.Contains(btn.Text, "快捷方案") || strings.Contains(btn.Text, "测试配置") {
				t.Fatalf("onboarding card exposed unusable workspace button %q", btn.Text)
			}
		}
	}

	// 2. Unregistered user chitchat, /tasks, /whoami, and pasting YAML all provide copyable ID & onboarding guidance.
	for _, input := range []string{"你好", "/tasks", "/whoami", nativeYAML} {
		reply := e.send(300, input)
		if !strings.Contains(reply, "<code>300</code>") || !strings.Contains(reply, "/link") || strings.Contains(reply, "登录状态已失效") {
			t.Fatalf("unregistered %q reply = %q", input, reply)
		}
	}

	// 3. Help button works from onboarding card and offers Refresh back.
	e.click(t, 300, onboard, "❓ 使用帮助")
	helpCard := e.api.cardAt(t, 300, 0)
	if !strings.Contains(helpCard.Text, "/config") || !strings.Contains(helpCard.Text, "/link") {
		t.Fatalf("onboarding help card = %q", helpCard.Text)
	}
	findButton(t, helpCard, "🔄 刷新状态")

	// 4. Registered-but-unauthorized user gets clear "没有测试权限" onboarding card,
	//    and tapping "🔄 刷新状态" after /grant switches in-place to authorized dashboard.
	if _, err := e.ctrl.CreateUser(ctx, "100", control.UserInput{ID: "301", Name: "UnauthUser"}); err != nil {
		t.Fatal(err)
	}
	e.send(301, "/start")
	u301 := e.api.cardAt(t, 301, 0)
	if !strings.Contains(u301.Text, "没有测试权限") || !strings.Contains(u301.Text, "<code>301</code>") {
		t.Fatalf("registered-unauth /start = %q", u301.Text)
	}
	e.send(100, "/grant 301")
	e.click(t, 301, u301, "🔄 刷新状态")
	u301After := e.api.cardAt(t, 301, 0)
	if u301After.ID != u301.ID || !strings.Contains(u301After.Text, "🌊 汐音工作台") {
		t.Fatalf("refresh after grant did not switch in-place: %+v", u301After)
	}
	findButton(t, u301After, "⚙️ 偏好与设置")

	// 5. Web Admin binds unregistered TG ID 302 (R1 + R4 end-to-end):
	//    onboard -> /link -> confirm -> Web finish -> tap Refresh on onboarding card -> Admin dashboard!
	webAdmin, err := e.ctrl.BootstrapAccount(ctx, "opsadmin", "strong-pass-1234")
	if err != nil {
		t.Fatal(err)
	}
	e.send(302, "/start")
	u302Onboard := e.api.cardAt(t, 302, 0)
	ch, err := e.ctrl.BeginTelegramLink(ctx, webAdmin.ID, "302")
	if err != nil {
		t.Fatalf("admin BeginTelegramLink unregistered tgID failed: %v", err)
	}
	e.send(302, "/link "+ch.Code)
	linkCard := e.api.cardAt(t, 302, 0)
	e.click(t, 302, linkCard, lblConfirmLink)
	confirmedCard := e.api.cardAt(t, 302, 0)
	findButton(t, confirmedCard, "🔄 刷新状态")
	if err := e.ctrl.FinishTelegramLink(ctx, webAdmin.ID, ch.Code); err != nil {
		t.Fatalf("admin FinishTelegramLink failed: %v", err)
	}
	// Tapping Refresh on the OLD onboarding card (created before binding) cleanly re-resolves actor!
	e.click(t, 302, u302Onboard, "🔄 刷新状态")
	u302Dash := e.api.cardAt(t, 302, 0)
	if u302Dash.ID != u302Onboard.ID || !strings.Contains(u302Dash.Text, "🌊 汐音工作台 · opsadmin") {
		t.Fatalf("refresh after web admin bind failed: %+v", u302Dash)
	}
	// Bound admin can now execute admin commands such as /grant.
	if got := e.send(302, "/grant 305"); !strings.Contains(got, "已授权用户") {
		t.Fatalf("bound web admin could not run /grant: %q", got)
	}
}

func TestRevokedUserCallbackShowsOnboardingInsteadOfIsolatedError(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)

	// 1. Each authorized Home button gets its own fresh authorized /start card before revocation,
	//    verifying it transitions in-place from authorized -> onboarding (not a stale-version toast).
	for _, btn := range []string{"📋 任务与报告", "⚙️ 偏好与设置", "📊 账号与用量"} {
		e.send(100, "/grant 200")
		e.send(200, "/start")
		oldHome := e.api.cardAt(t, 200, 0)
		if !strings.Contains(oldHome.Text, "🌊 汐音工作台") {
			t.Fatalf("pre-revoke /start for %q = %q", btn, oldHome.Text)
		}
		e.send(100, "/revoke 200")

		e.click(t, 200, oldHome, btn)
		card := e.api.cardAt(t, 200, 0)
		if card.ID != oldHome.ID || !strings.Contains(card.Text, "尚未开通个人测试") || !strings.Contains(card.Text, "<code>200</code>") {
			t.Fatalf("revoked user tapping %q got card %+v (old id=%d), want in-place onboarding card", btn, card, oldHome.ID)
		}
		if strings.Contains(card.Text, "登录状态已失效") {
			t.Fatalf("revoked user tapping %q got isolated expired error: %q", btn, card.Text)
		}
		findButton(t, card, "🔄 刷新状态")
	}

	// 2. Sub-editor callback style-theme must show onboarding and NOT mutate UserPreferences.
	e.send(100, "/grant 200")
	e.send(200, "/style")
	styleCard := e.api.cardAt(t, 200, 0)
	if !strings.Contains(styleCard.Text, "报告样式") {
		t.Fatalf("pre-revoke /style = %q", styleCard.Text)
	}
	e.send(100, "/revoke 200")
	e.click(t, 200, styleCard, "🌓 主题：浅色")
	afterStyle := e.api.cardAt(t, 200, 0)
	if afterStyle.ID != styleCard.ID || !strings.Contains(afterStyle.Text, "尚未开通个人测试") {
		t.Fatalf("revoked style-theme got %+v, want onboarding card", afterStyle)
	}
	if prefs, err := e.ctrl.GetUserPreferences(ctx, "200"); err != nil || prefs.ReportPrefs.Theme == model.ReportThemeDark {
		t.Fatalf("revoked style-theme mutated preferences: %+v err=%v", prefs, err)
	}

	// 3. Deferred-answer callback params-dl must show onboarding and NOT mutate LastParams.
	e.send(100, "/grant 200")
	e.send(200, "/params")
	paramsCard := e.api.cardAt(t, 200, 0)
	if !strings.Contains(paramsCard.Text, "执行参数") {
		t.Fatalf("pre-revoke /params = %q", paramsCard.Text)
	}
	e.send(100, "/revoke 200")
	e.click(t, 200, paramsCard, "↓ 时长：默认")
	afterParams := e.api.cardAt(t, 200, 0)
	if afterParams.ID != paramsCard.ID || !strings.Contains(afterParams.Text, "尚未开通个人测试") {
		t.Fatalf("revoked params-dl got %+v, want onboarding card", afterParams)
	}
	if prefs, err := e.ctrl.GetUserPreferences(ctx, "200"); err != nil || prefs.LastParams.DownloadSeconds != 0 {
		t.Fatalf("revoked params-dl mutated LastParams: %+v err=%v", prefs.LastParams, err)
	}

	// 4. Sub-editor callback style-theme must show onboarding and NOT mutate preferences.
	e.send(100, "/grant 200")
	e.send(200, "/style")
	styleCard2 := e.api.cardAt(t, 200, 0)
	if !strings.Contains(styleCard2.Text, "报告样式") {
		t.Fatalf("pre-revoke /style = %q", styleCard2.Text)
	}
	e.send(100, "/revoke 200")
	e.click(t, 200, styleCard2, "🌓 主题：浅色")
	afterStyle2 := e.api.cardAt(t, 200, 0)
	if afterStyle2.ID != styleCard2.ID || !strings.Contains(afterStyle2.Text, "尚未开通个人测试") {
		t.Fatalf("revoked style-theme got %+v, want onboarding card", afterStyle2)
	}
	if prefs, err := e.ctrl.GetUserPreferences(ctx, "200"); err != nil || prefs.ReportPrefs.Theme == model.ReportThemeDark {
		t.Fatalf("revoked style-theme mutated ReportPrefs: %+v err=%v", prefs.ReportPrefs, err)
	}
}

func TestAuthorizedDashboardAndUnifiedConfigHub(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	if _, err := e.ctrl.RegisterBackend(ctx, "100", control.BackendInput{
		ID: "b2", Name: "东京", Kind: model.BackendLocal, State: model.BackendOffline,
		Targets: []engine.Target{{Purpose: "latency", URL: "http://127.0.0.1:9"}},
	}); err != nil {
		t.Fatal(err)
	}

	// Authorized /start renders exact 2-row 4-button streamlined layout and structured summary.
	e.send(200, "/start")
	home := e.api.cardAt(t, 200, 0)
	if len(home.Markup.Rows) != 2 {
		t.Fatalf("authorized home rows = %d, want 2: %+v", len(home.Markup.Rows), home.Markup.Rows)
	}
	wantRows := [][]string{
		{"📋 任务与报告", "⚙️ 偏好与设置"},
		{"📊 账号与用量", "❓ 使用帮助"},
	}
	for r, want := range wantRows {
		if len(home.Markup.Rows[r]) != len(want) {
			t.Fatalf("row %d buttons = %+v, want %v", r, home.Markup.Rows[r], want)
		}
		for c, label := range want {
			if home.Markup.Rows[r][c].Text != label {
				t.Fatalf("row %d col %d = %q, want %q", r, c, home.Markup.Rows[r][c].Text, label)
			}
		}
	}
	if !strings.Contains(home.Text, "🧪 默认方案") || !strings.Contains(home.Text, "🖥 默认后端") || !strings.Contains(home.Text, "1/2 在线") || !strings.Contains(home.Text, "🎨 报告样式") {
		t.Fatalf("home summary missing fields: %q", home.Text)
	}

	// Open flattened 1-level ⚙️ 偏好与设置 hub (no secondary ⚙️ 测试配置 indirection).
	e.click(t, 200, home, "⚙️ 偏好与设置")
	settingsHub := e.api.cardAt(t, 200, 0)
	if settingsHub.ID != home.ID || !strings.Contains(settingsHub.Text, "<b>⚙️ 偏好与设置</b>") {
		t.Fatalf("settings hub = %+v", settingsHub)
	}
	for _, want := range []string{"<b>⚙️ 偏好与设置</b>", "🧪 默认方案", "🖥 默认后端", "🎨 样式", "🌐 语言"} {
		if !strings.Contains(settingsHub.Text, want) {
			t.Fatalf("settings hub missing %q:\n%s", want, settingsHub.Text)
		}
	}

	// Navigate directly from flat /settings to editors (incl. Account & Usage) and back via "← 偏好与设置".
	for _, editor := range []struct {
		btn, titleSub string
	}{
		{lblDefaultPlan, "默认测试方案"},
		{lblDefaultBackends, "后端 · 已选"},
		{lblParams, "执行参数"},
		{lblAccount, "账号与用量"},
	} {
		e.click(t, 200, e.api.cardAt(t, 200, 0), editor.btn)
		sub := e.api.cardAt(t, 200, 0)
		if !strings.Contains(sub.Text, editor.titleSub) {
			t.Fatalf("editor %q card = %q", editor.btn, sub.Text)
		}
		findButton(t, sub, lblBackSettings)
		e.click(t, 200, sub, lblBackSettings)
		if back := e.api.cardAt(t, 200, 0); !strings.Contains(back.Text, "<b>⚙️ 偏好与设置</b>") {
			t.Fatalf("back from %q did not return to settings hub: %q", editor.btn, back.Text)
		}
	}

	// Standalone "完成" on default backends persists and returns to ⚙️ 偏好与设置.
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblDefaultBackends)
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblDone)
	if afterDone := e.api.cardAt(t, 200, 0); !strings.Contains(afterDone.Text, "<b>⚙️ 偏好与设置</b>") {
		t.Fatalf("standalone backends 完成 did not return to settings hub: %q", afterDone.Text)
	}

	// /config slash command also opens the unified flattened settings hub directly.
	e.send(200, "/config")
	if cmdCfg := e.api.cardAt(t, 200, 0); !strings.Contains(cmdCfg.Text, "<b>⚙️ 偏好与设置</b>") {
		t.Fatalf("/config card = %q", cmdCfg.Text)
	}

	// Active draft surfaces conditional "📝 继续草稿" row on /start.
	e.send(200, "/preview "+nativeYAML)
	e.send(200, "/start")
	homeWithDraft := e.api.cardAt(t, 200, 0)
	findButton(t, homeWithDraft, "📝 继续草稿")

	// truncateHTML closes <blockquote> cleanly when truncating long messages.
	longBlock := "<b>Title</b>\n<blockquote>" + strings.Repeat("x", 100) + "</blockquote>"
	cut := truncateHTML(longBlock, 60)
	if !strings.HasSuffix(cut, "…</blockquote>") {
		t.Fatalf("truncateHTML did not close blockquote: %q", cut)
	}
}

func TestConfigHubStandaloneParamsAndEmptyItemsDefaultRule(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)

	// Create a rule with empty Items (meaning all available items) and set it as DefaultRuleID
	// while LastItems holds a single-item selection.
	allRule, err := e.ctrl.SaveRule(ctx, "200", control.RuleInput{
		Name:     "全量默认",
		Items:    nil,
		Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.ctrl.SaveUserPreferences(ctx, "200", control.UserPreferences{
		DefaultRuleID: allRule.ID,
		LastItems:     []string{engine.ItemTCPPing},
		LastParams:    control.Params{Concurrency: 2, DownloadSeconds: 5},
	}); err != nil {
		t.Fatal(err)
	}

	// Open standalone backends picker (without modifying params in session),
	// then update LastParams on Web and click "完成" which returns to configCard directly.
	e.send(200, "/backends")
	backendsCard := e.api.cardAt(t, 200, 0)
	if _, err := e.ctrl.SaveUserPreferences(ctx, "200", control.UserPreferences{
		DefaultRuleID: allRule.ID,
		LastItems:     []string{engine.ItemTCPPing},
		LastParams:    control.Params{Concurrency: 6, DownloadSeconds: 10, UploadSeconds: 5},
	}); err != nil {
		t.Fatal(err)
	}
	e.click(t, 200, backendsCard, lblDone)
	cfg := e.api.cardAt(t, 200, 0)
	if !strings.Contains(cfg.Text, "<b>⚙️ 偏好与设置</b>") {
		t.Fatalf("expected settings hub after standalone backends 完成, got %q", cfg.Text)
	}
	// Default rule with empty Items must display the default rule (not LastItems "TCP 延迟").
	if !strings.Contains(cfg.Text, "全量默认") || strings.Contains(cfg.Text, "未选择") || strings.Contains(cfg.Text, "TCP 延迟") {
		t.Fatalf("settings hub misrendered empty-items default rule:\n%s", cfg.Text)
	}
	// Opening ⏱ 执行参数 must display fresh LastParams from Web (not stale session Params).
	e.click(t, 200, cfg, lblParams)
	params := e.api.cardAt(t, 200, 0)
	if !strings.Contains(params.Text, "并发　6") || !strings.Contains(params.Text, "下载 10s") || !strings.Contains(params.Text, "上传 5s") {
		t.Fatalf("params card showed stale params:\n%s", params.Text)
	}
}

func TestEnglishOnboardingAndConfigHubHaveNoChinese(t *testing.T) {
	e := newBotEnv(t, false)
	ctx := context.Background()
	sendEN := func(uid int64, text string) sentMessage {
		t.Helper()
		if err := e.bot.HandleUpdate(ctx, Update{Message: &Message{MessageID: 1, From: &User{ID: uid, LanguageCode: "en-US"}, Chat: Chat{ID: uid, Type: "private"}, Text: text}}); err != nil {
			t.Fatal(err)
		}
		return e.api.cardAt(t, uid, 0)
	}
	checkEN := func(what string, c sentMessage) {
		t.Helper()
		if hasHan(strings.ReplaceAll(c.Text, "本地", "")) {
			t.Fatalf("%s text leaked Chinese: %q", what, c.Text)
		}
		for _, row := range c.Markup.Rows {
			for _, btn := range row {
				if hasHan(strings.ReplaceAll(btn.Text, "本地", "")) {
					t.Fatalf("%s button leaked Chinese: %q", what, btn.Text)
				}
			}
		}
	}

	onboard := sendEN(399, "/start")
	if !strings.Contains(onboard.Text, "<code>399</code>") || !strings.Contains(onboard.Text, "/link") {
		t.Fatalf("EN onboarding = %q", onboard.Text)
	}
	findButton(t, onboard, "🔄 Refresh status")
	findButton(t, onboard, "❓ Help")
	checkEN("EN onboarding", onboard)

	whoami := sendEN(399, "/whoami")
	checkEN("EN unauth whoami", whoami)

	usage := sendEN(200, "/usage")
	if !strings.Contains(usage.Text, "Account & usage") {
		t.Fatalf("EN usage = %q", usage.Text)
	}
	checkEN("EN usage", usage)

	cfg := sendEN(200, "/config")
	if !strings.Contains(cfg.Text, "Settings") {
		t.Fatalf("EN config = %q", cfg.Text)
	}
	checkEN("EN config", cfg)
}
