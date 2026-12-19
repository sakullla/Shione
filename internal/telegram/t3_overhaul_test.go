package telegram

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

func TestHTMLParseModeAndStrictEscaping(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	if _, err := e.ctrl.RegisterBackend(ctx, "100", control.BackendInput{
		ID: "b-html", Name: `Edge <A>&"B"`, Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{{Purpose: "latency", URL: "http://127.0.0.1:9"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ctrl.SaveUserPreferences(ctx, "200", control.UserPreferences{DefaultBackends: []string{"b-html"}}); err != nil {
		t.Fatal(err)
	}

	e.send(200, "/start")
	home := e.api.cardAt(t, 200, 0)
	if home.ParseMode != "HTML" {
		t.Fatalf("home parse_mode = %q, want HTML", home.ParseMode)
	}
	if !strings.Contains(home.Text, "<b>🌊 汐音工作台</b>") {
		t.Fatalf("home missing HTML header: %q", home.Text)
	}
	if strings.Contains(home.Text, "<A>") || !strings.Contains(home.Text, "Edge &lt;A&gt;&amp;&#34;B&#34;") {
		t.Fatalf("home backend name not strictly escaped: %q", home.Text)
	}

	// Edit preserves parse_mode=HTML.
	e.click(t, 200, home, "⚙️ 偏好与设置")
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblDefaultBackends)
	backends := e.api.cardAt(t, 200, 0)
	if backends.ParseMode != "HTML" {
		t.Fatalf("edited backends parse_mode = %q, want HTML", backends.ParseMode)
	}
	if strings.Contains(backends.Text, "<A>") || !strings.Contains(backends.Text, "Edge &lt;A&gt;&amp;&#34;B&#34;") {
		t.Fatalf("backend name not strictly escaped: %q", backends.Text)
	}

	// Rule name & custom style title/footer/brand with HTML characters are escaped.
	e.send(200, "/preview "+nativeYAML)
	ruleReply := e.send(200, "/rule_save <script>&test")
	if strings.Contains(ruleReply, "<script>") || !strings.Contains(ruleReply, "&lt;script&gt;&amp;test") {
		t.Fatalf("rule save reply not escaped: %q", ruleReply)
	}

	styleReply := e.send(200, "/style title <Title>&1")
	if strings.Contains(styleReply, "<Title>") || !strings.Contains(styleReply, "&lt;Title&gt;&amp;1") {
		t.Fatalf("style title not escaped: %q", styleReply)
	}

	// Report captions also carry parse_mode=HTML.
	e.send(200, "/items latency.tcp")
	e.send(200, "/backends b1")
	e.send(200, "/run")
	taskID := e.tasks("200")[0].TaskID
	e.dispatch(taskID)
	e.send(200, "/report "+taskID)
	if e.api.photoCount() == 0 {
		t.Fatal("expected report photo")
	}
	if p := e.api.photo(0); p.ParseMode != "HTML" || !strings.Contains(p.Caption, "<b>") {
		t.Fatalf("report photo parse_mode=%q caption=%q", p.ParseMode, p.Caption)
	}

	// truncateHTML closes open tags safely.
	longHTML := "<b>" + strings.Repeat("a", 80) + "<code>" + strings.Repeat("b", 80) + "</code></b>"
	cut := truncateHTML(longHTML, 60)
	if !strings.HasSuffix(cut, "…</b>") {
		t.Fatalf("truncateHTML did not close tags cleanly: %q", cut)
	}
}

func TestInteractiveParamsCardAndDurationPresets(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	if _, err := e.ctrl.RegisterBackend(ctx, "100", control.BackendInput{
		ID: "b1", Name: "本地", Kind: model.BackendLocal, State: model.BackendOnline,
		SpeedLimits: &control.SpeedLimits{MaxDownloadSeconds: 20},
	}); err != nil {
		t.Fatal(err)
	}

	// Bare /params opens a compact interactive card (<= 5 rows, <= 12 buttons) with cycle buttons.
	e.send(200, "/params")
	card := e.api.cardAt(t, 200, 0)
	if len(card.Markup.Rows) > 5 || buttonCount(card, true) > 12 {
		t.Fatalf("params card overloaded: %d rows, %d buttons", len(card.Markup.Rows), buttonCount(card, true))
	}
	if !strings.Contains(card.Text, "下载 默认 15s") || !strings.Contains(card.Text, "上传 默认 15s") {
		t.Fatalf("params card = %q", card.Text)
	}
	for _, label := range []string{"↓ 时长：默认", "↑ 时长：默认", "↓ 线程：默认", "↑ 线程：默认", lblConcurrency, lblTimeout, lblNodeLimit, lblResetDefault} {
		findButton(t, card, label)
	}

	// Cycling download duration steps 0 -> 5 -> 10 -> 15 -> 0 (automatically skipping 30s > 20s cap).
	e.click(t, 200, card, "↓ 时长：默认")
	e.click(t, 200, e.api.cardAt(t, 200, 0), "↓ 时长：5s")
	e.click(t, 200, e.api.cardAt(t, 200, 0), "↓ 时长：10s")
	// Cycling upload duration steps 0 -> 5 -> 10.
	e.click(t, 200, e.api.cardAt(t, 200, 0), "↑ 时长：默认")
	e.click(t, 200, e.api.cardAt(t, 200, 0), "↑ 时长：5s")
	card = e.api.cardAt(t, 200, 0)
	findButton(t, card, "↓ 时长：15s")
	findButton(t, card, "↑ 时长：10s")
	prefs, err := e.ctrl.GetUserPreferences(ctx, "200")
	if err != nil || prefs.LastParams.DownloadSeconds != 15 || prefs.LastParams.UploadSeconds != 10 {
		t.Fatalf("persisted params = %+v err=%v", prefs.LastParams, err)
	}
	// One more download cycle skips over-cap 30s and wraps to default (0).
	e.click(t, 200, card, "↓ 时长：15s")
	card = e.api.cardAt(t, 200, 0)
	findButton(t, card, "↓ 时长：默认")

	// Sub-cards: timeout and per-node traffic limit.
	e.click(t, 200, card, lblTimeout)
	e.click(t, 200, e.api.cardAt(t, 200, 0), "○ 总 60s")
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblBackParams)
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblNodeLimit)
	e.click(t, 200, e.api.cardAt(t, 200, 0), "↓ 100 MiB")
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblBackParams)
	card = e.api.cardAt(t, 200, 0)
	if !strings.Contains(card.Text, "总 60s") || !strings.Contains(card.Text, "100 MiB") {
		t.Fatalf("updated params card = %q", card.Text)
	}

	// Reset clears params and per-node limit.
	e.click(t, 200, card, lblResetDefault)
	card = e.api.cardAt(t, 200, 0)
	if !strings.Contains(card.Text, "下载 默认 15s") || !strings.Contains(card.Text, "单节点 不限") {
		t.Fatalf("reset params card = %q", card.Text)
	}

	// Linked from Home (via flat 偏好与设置) and Adjust panel.
	e.send(200, "/start")
	e.click(t, 200, e.api.cardAt(t, 200, 0), "⚙️ 偏好与设置")
	findButton(t, e.api.cardAt(t, 200, 0), "⏱ 执行参数")
	e.send(200, "/preview "+nativeYAML)
	preview := e.api.cardAt(t, 200, 0)
	e.click(t, 200, preview, "🛠 调整")
	findButton(t, e.api.cardAt(t, 200, 0), "⏱ 执行参数")
}

func TestBareItemsBackendsAndFullStyleCoverage(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)

	// Bare /items and /backends open interactive cards.
	e.send(200, "/items")
	itemsCard := e.api.cardAt(t, 200, 0)
	if len(itemsCard.Markup.Rows) == 0 {
		t.Fatalf("bare /items did not open interactive card: %+v", itemsCard)
	}
	findButton(t, itemsCard, lblSelectAll)
	e.send(200, "/backends")
	backendsCard := e.api.cardAt(t, 200, 0)
	if len(backendsCard.Markup.Rows) == 0 {
		t.Fatalf("bare /backends did not open interactive card: %+v", backendsCard)
	}
	findButton(t, backendsCard, lblDone)

	// /style covers all 9 model.ReportPreferences fields.
	e.send(200, "/style")
	sc := e.api.cardAt(t, 200, 0)
	e.click(t, 200, sc, "🌓 主题：浅色")
	e.click(t, 200, e.api.cardAt(t, 200, 0), "🖼 清晰度：2x 高清")
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblStyleSort)
	e.click(t, 200, e.api.cardAt(t, 200, 0), "○ 上传降序")
	e.click(t, 200, e.api.cardAt(t, 200, 0), "🛡 IP 脱敏：开")
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblHideColumns)
	e.click(t, 200, e.api.cardAt(t, 200, 0), "○ 协议")
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblBackStyle)
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblPageSize)
	e.click(t, 200, e.api.cardAt(t, 200, 0), "○ 50")
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblStyleText)
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblStyleBrand)
	e.send(200, "TideLab")
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblStyleText)
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblStyleTitle)
	e.send(200, "Weekly Check")
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblStyleText)
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblStyleFooter)
	e.send(200, "Internal Use")

	prefs, err := e.ctrl.GetUserPreferences(ctx, "200")
	if err != nil {
		t.Fatal(err)
	}
	rp := prefs.ReportPrefs
	if rp.Theme != model.ReportThemeDark || rp.Scale != 1 || rp.SortBy != model.SortUploadDesc ||
		rp.MaskIP == nil || *rp.MaskIP || len(rp.HideColumns) != 1 || rp.HideColumns[0] != "protocol" ||
		rp.PageSize != 50 || rp.Brand != "TideLab" || rp.Title != "Weekly Check" || rp.Footer != "Internal Use" {
		t.Fatalf("unexpected ReportPrefs = %+v", rp)
	}
	finalStyle := e.api.cardAt(t, 200, 0).Text
	for _, want := range []string{"深色", "1x 标准", "上传降序", "IP 脱敏关", "50 个/页", "隐藏 1 列", "TideLab", "Weekly Check", "Internal Use"} {
		if !strings.Contains(finalStyle, want) {
			t.Fatalf("style summary missing %q:\n%s", want, finalStyle)
		}
	}
}

func TestHomeShortcutsUsageFreshRulesAndPresetPagination(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false, func(c *Config) { c.MiniAppName = "workbench" })

	// Home has streamlined 2-row 4-button grid + Mini App shortcut.
	e.send(200, "/start")
	home := e.api.cardAt(t, 200, 0)
	for _, label := range []string{"📋 任务与报告", "⚙️ 偏好与设置", "📊 账号与用量", "❓ 使用帮助", "🌐 打开工作台"} {
		findButton(t, home, label)
	}
	if appBtn := findButton(t, home, "🌐 打开工作台"); !strings.Contains(appBtn.URL, "/workbench") {
		t.Fatalf("mini app button url = %q", appBtn.URL)
	}

	// Account & Usage card works from Home.
	e.click(t, 200, home, "📊 账号与用量")
	usage := e.api.cardAt(t, 200, 0)
	if !strings.Contains(usage.Text, "账号与用量") {
		t.Fatalf("usage card = %q", usage.Text)
	}
	e.click(t, 200, usage, "🏠 主页")

	// Flattened Settings hub links directly to default test plan, backends, style, language, usage, and params.
	e.click(t, 200, e.api.cardAt(t, 200, 0), "⚙️ 偏好与设置")
	cfg := e.api.cardAt(t, 200, 0)
	for _, label := range []string{lblDefaultPlan, lblDefaultBackends, lblStyle, lblLanguage, "📊 账号与用量", lblParams, lblHome} {
		findButton(t, cfg, label)
	}
	e.click(t, 200, cfg, "🏠 主页")

	// Create 8 rules to test both /preset pagination (no 6-rule truncation) and /rules inspect/default/unset/delete.
	var ruleIDs []string
	for i := 1; i <= 8; i++ {
		r, err := e.ctrl.SaveRule(ctx, "200", control.RuleInput{
			Name:     fmt.Sprintf("规则-%02d", i),
			Items:    []string{engine.ItemTCPPing},
			Backends: []string{"b1"},
		})
		if err != nil {
			t.Fatal(err)
		}
		ruleIDs = append(ruleIDs, r.ID)
	}

	// /preset paginates beyond 6 rules (newest first: 08..03 on page 1, 02..01 on page 2).
	e.send(200, "/preset")
	p1 := e.api.cardAt(t, 200, 0)
	findButton(t, p1, "☆ 规则-08")
	findButton(t, p1, lblNextPage)
	e.click(t, 200, p1, lblNextPage)
	p2 := e.api.cardAt(t, 200, 0)
	findButton(t, p2, "☆ 规则-01")
	findButton(t, p2, lblPrevPage)

	// Standalone /rules supports inspect -> set default -> unset default -> delete.
	e.send(200, "/rules")
	rulesCard := e.api.cardAt(t, 200, 0)
	e.click(t, 200, rulesCard, "📌 规则-01")
	detail := e.api.cardAt(t, 200, 0)
	if !strings.Contains(detail.Text, "规则详情 · 规则-01") {
		t.Fatalf("rule detail = %q", detail.Text)
	}
	e.click(t, 200, detail, lblSetDefault)
	detail = e.api.cardAt(t, 200, 0)
	findButton(t, detail, lblUnsetDefault)
	if prefs, _ := e.ctrl.GetUserPreferences(ctx, "200"); prefs.DefaultRuleID != ruleIDs[0] {
		t.Fatalf("default rule not set: %+v", prefs)
	}
	e.click(t, 200, detail, lblUnsetDefault)
	detail = e.api.cardAt(t, 200, 0)
	findButton(t, detail, lblSetDefault)
	if prefs, _ := e.ctrl.GetUserPreferences(ctx, "200"); prefs.DefaultRuleID != "" {
		t.Fatalf("default rule not unset: %+v", prefs)
	}
	e.click(t, 200, detail, lblDeleteRule)
	rulesAfter, _ := e.ctrl.Rules(ctx, "200")
	if len(rulesAfter) != 7 {
		t.Fatalf("rules after delete = %d, want 7", len(rulesAfter))
	}
}

func TestPerBackendProgressLiveActivePageMediaGroupAnd2xThumbnails(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false, func(c *Config) { c.PageSize = 2 })
	// Two backends per test need a limit above the default of one.
	if _, err := e.ctrl.SaveTaskSettings(ctx, "100", control.TaskSettings{MaxBackends: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ctrl.RegisterBackend(ctx, "100", control.BackendInput{
		ID: "b2", Name: "香港节点", Kind: model.BackendLocal, State: model.BackendOffline,
		Targets: []engine.Target{{Purpose: "latency", URL: "http://127.0.0.1:9"}},
	}); err != nil {
		t.Fatal(err)
	}

	e.send(200, "/preview "+nativeYAML)
	e.send(200, "/items latency.tcp")
	e.send(200, "/backends b1,b2")
	e.send(200, "/run")
	taskID := e.tasks("200")[0].TaskID

	// Initial progress card shows per-backend runs via StatusView.
	prog := e.api.cardAt(t, 200, 0)
	if !strings.Contains(prog.Text, "本地") || !strings.Contains(prog.Text, "香港节点") {
		t.Fatalf("progress card missing per-backend runs: %q", prog.Text)
	}

	// While running: select page 2 via 选页, then tapping 实时报告 respects active page 2.
	e.click(t, 200, prog, "📄 选页")
	pagesCard := e.api.cardAt(t, 200, 0)
	findButton(t, pagesCard, "📄 第 1 页 (1–2)")
	findButton(t, pagesCard, "📄 第 2 页 (3–4)")
	findButton(t, pagesCard, "📥 发送全部页")
	e.click(t, 200, pagesCard, "📄 第 2 页 (3–4)")
	if e.api.photoCount() != 1 || !strings.Contains(e.api.photo(0).Filename, "-2.png") {
		t.Fatalf("expected page 2, got %+v", e.api.photos)
	}
	e.click(t, 200, prog, "📊 实时报告")
	if e.api.photoCount() != 2 || !strings.Contains(e.api.photo(1).Filename, "-2.png") {
		t.Fatalf("live report did not respect active page 2: count=%d last=%s", e.api.photoCount(), e.api.photo(e.api.photoCount()-1).Filename)
	}

	// Complete task and verify per-backend states update on drain (b1 completed, b2 offline).
	e.dispatch(taskID)
	e.bot.drain(ctx)
	done := e.api.cardAt(t, 200, 0)
	if !strings.Contains(done.Text, "本地 · 🟢 已完成") || !strings.Contains(done.Text, "香港节点 · 🔴 离线") {
		t.Fatalf("terminal progress card missing per-backend states: %q", done.Text)
	}

	// "发送全部页" uses sendMediaGroup, and falls back to single-page sends when sendMediaGroup fails.
	beforePhotos := e.api.photoCount()
	e.click(t, 200, done, "📥 获取报告")
	e.click(t, 200, e.api.cardAt(t, 200, 0), "📥 发送全部页")
	e.api.mu.Lock()
	mgCount := e.api.mediaGroups
	e.api.mediaGroupFault = true
	e.api.mediaGroupCode = 429
	e.api.mu.Unlock()
	if mgCount != 1 || e.api.photoCount() != beforePhotos+2 {
		t.Fatalf("sendMediaGroup count=%d photos=%d (before=%d)", mgCount, e.api.photoCount(), beforePhotos)
	}
	e.click(t, 200, e.api.cardAt(t, 200, 0), "📥 发送全部页")
	if e.api.photoCount() != beforePhotos+4 {
		t.Fatalf("media group fallback did not deliver both pages: count=%d", e.api.photoCount())
	}

	// Both attachments reached Telegram, but only one receipt came back.
	// Signal uncertainty without re-sending either file.
	e.api.mu.Lock()
	e.api.mediaGroupFault = false
	e.api.partialReceipts = true
	e.api.mu.Unlock()
	batch := []mediaItem{{Filename: "p1.png", AsPhoto: true}, {Filename: "p2.png", AsPhoto: true}}
	if err := e.bot.sendReportBatch(ctx, "200", 200, 0, taskID, batch); err == nil || !strings.Contains(err.Error(), "incomplete media group receipts") || e.api.photoCount() != beforePhotos+6 {
		t.Fatalf("incomplete album receipt: err=%v delivered=%d", err, e.api.photoCount()-beforePhotos-4)
	}

	// Report options pass user language (EN vs ZH).
	optsEN, _, _, err := e.bot.reportOptions(ctx, "200", control.TaskResult{}, langEN)
	if err != nil || optsEN.Lang != model.ReportLangEN {
		t.Fatalf("EN reportOptions lang=%q err=%v", optsEN.Lang, err)
	}

	// 2x PNG > 6MP (2600x2600 = 6.76MP) still produces a crisp <=320px <=150KB JPEG thumbnail.
	bigImg := image.NewRGBA(image.Rect(0, 0, 2600, 2600))
	for y := 0; y < 2600; y += 50 {
		for x := 0; x < 2600; x += 50 {
			bigImg.SetRGBA(x, y, color.RGBA{R: 14, G: 116, B: 144, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&pngBuf, bigImg); err != nil {
		t.Fatal(err)
	}
	thumbBytes, err := buildReportThumbnail(pngBuf.Bytes())
	if err != nil || len(thumbBytes) == 0 {
		t.Fatalf("expected thumbnail for >6MP PNG: len=%d err=%v", len(thumbBytes), err)
	}
	if len(thumbBytes) > maxThumbnailBytes {
		t.Fatalf("thumbnail size %d exceeds %d", len(thumbBytes), maxThumbnailBytes)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(thumbBytes))
	if err != nil || cfg.Width > 320 || cfg.Height > 320 || cfg.Width <= 0 || cfg.Height <= 0 {
		t.Fatalf("invalid thumbnail dimensions %dx%d err=%v", cfg.Width, cfg.Height, err)
	}
}

func TestGroupEdgeCasesChitchatAndR5BindingConflicts(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false, func(c *Config) { c.PageSize = 2; c.MiniAppName = "workbench" })
	setupGroup(t, e)

	// 1. User 301 has no personal grant, only group access: bare /test@TestBot
	// goes straight into the unified modern group test/invitation card locked to 301.
	e.groupSend(t, 301, 60, "/test@TestBot")
	onlyGroup := e.api.cardAt(t, -10001, 60)
	if !strings.Contains(onlyGroup.Text, "测试邀请") || !strings.Contains(onlyGroup.Text, "仅本人提交") {
		t.Fatalf("unified invite card without personal rights = %q", onlyGroup.Text)
	}
	findButton(t, onlyGroup, lblAppSubmit)
	findButton(t, onlyGroup, "💬 私聊提交")
	findButton(t, onlyGroup, lblChangeBackend)
	findButton(t, onlyGroup, lblChangePreset)
	findButton(t, onlyGroup, lblCancel)
	// Legacy chooseGroup callback still falls back to lblGroupQuota + cancel once
	// a user's personal grant is revoked.
	if _, err := e.ctrl.CreateUser(ctx, "100", control.UserInput{ID: "303", Name: "Carol"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ctrl.Grant(ctx, "100", "303"); err != nil {
		t.Fatal(err)
	}
	legacyMsg, err := e.bot.client.sendCard(ctx, -10001, 61, hb("新测试"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.ctrl.Revoke(ctx, "100", "303"); err != nil {
		t.Fatal(err)
	}
	if err := e.bot.chooseGroup(ctx, launch{ID: nonce(), Actor: "303", TGID: 303, Chat: -10001, Thread: 61, Card: legacyMsg.MessageID}, "personal", "", langZH); err != nil {
		t.Fatal(err)
	}
	denied := e.api.cardAt(t, -10001, 61)
	findButton(t, denied, lblGroupQuota)
	findButton(t, denied, lblCancel)
	e.click(t, 303, denied, lblGroupQuota)
	fallback := e.api.cardAt(t, -10001, 61)
	findButton(t, fallback, lblDMFill)

	// 2. Group /test immediately cleans up sensitive source messages even on 0-valid / parse failure.
	badMsg := &Message{
		From: &User{ID: 200}, Chat: Chat{ID: -10001, Type: "supergroup"}, ThreadID: 62, MessageID: 901,
		Text:    "/test@TestBot",
		ReplyTo: &Message{From: &User{ID: 200}, Chat: Chat{ID: -10001, Type: "supergroup"}, ThreadID: 62, MessageID: 900, Text: "wireguard://127.0.0.1:51820#secret"},
	}
	if err := e.bot.HandleUpdate(ctx, Update{Message: badMsg}); err != nil {
		t.Fatal(err)
	}
	e.bot.cleanGroupSources(ctx)
	e.api.mu.Lock()
	delCount := len(e.api.deleted)
	e.api.mu.Unlock()
	if delCount < 2 {
		t.Fatalf("sensitive source messages not deleted on 0-valid failure: deleted=%d", delCount)
	}

	// 3. group-report on multi-page task sends page 1 AND pagination card to DM;
	//    group-retest failure provides clickable DM & Mini App adjustment links.
	group := Chat{ID: -10001, Type: "supergroup"}
	if _, err := e.ctrl.AllocateGroup(ctx, "100", control.GroupAllocation{
		ID: "-10001", Name: "测试群", Enabled: true, Backends: []string{"b1"},
		Limits: control.GroupLimits{Tasks: 1, UploadBytes: -1, DownloadBytes: -1},
	}); err != nil {
		t.Fatal(err)
	}
	okMsg := &Message{
		From: &User{ID: 200}, Chat: group, ThreadID: 63, MessageID: 911,
		Text:    "/test@TestBot #fast",
		ReplyTo: &Message{From: &User{ID: 200}, Chat: group, ThreadID: 63, MessageID: 910, Text: nativeYAML},
	}
	if err := e.bot.HandleUpdate(ctx, Update{Message: okMsg}); err != nil {
		t.Fatal(err)
	}
	jobs, err := e.ctrl.ScopedTasks(ctx, "200", "-10001")
	if err != nil || len(jobs) != 1 {
		t.Fatalf("group tasks = %+v err=%v", jobs, err)
	}
	e.dispatch(jobs[0].TaskID)
	e.bot.drain(ctx)
	topicDone := e.api.cardAt(t, -10001, 63)

	// group-report sends page 1 + pagesCard to DM.
	e.click(t, 200, topicDone, lblReportDM)
	dmCard := e.api.cardAt(t, 200, 0)
	if !strings.Contains(dmCard.Text, "报告 · 共 2 页") {
		t.Fatalf("group-report multi-page DM missing pagination card: %q", dmCard.Text)
	}
	findButton(t, dmCard, "📥 发送全部页")

	// group-retest fails (Tasks limit = 1 already exhausted) -> posts clickable DM & Mini App buttons in topic.
	e.click(t, 200, topicDone, "🔁 复测")
	retestFallback := e.api.cardAt(t, -10001, 63)
	dmBtn := findButton(t, retestFallback, lblDMAdjust)
	if !strings.Contains(dmBtn.URL, "?start=launch_") {
		t.Fatalf("group-retest DM link = %q", dmBtn.URL)
	}
	appBtn := findButton(t, retestFallback, "🌐 在工作台继续")
	if !strings.Contains(appBtn.URL, "?startapp=launch_") {
		t.Fatalf("group-retest Mini App link = %q", appBtn.URL)
	}

	// 4. Private menu registers 6 core commands, and private /invite shows concise guidance
	//    instead of creating a redundant self-invite slot state machine.
	if len(privateMenu) != 6 {
		t.Fatalf("len(privateMenu) = %d, want 6: %+v", len(privateMenu), privateMenu)
	}
	e.send(200, "/invite")
	inviteGuide := e.api.cardAt(t, 200, 0)
	if !strings.Contains(inviteGuide.Text, "群聊") || !strings.Contains(inviteGuide.Text, "/test") {
		t.Fatalf("private /invite guidance = %q", inviteGuide.Text)
	}
	if slot, _ := e.bot.activeKey(ctx, 200); strings.HasPrefix(slot, "invite_") {
		t.Fatalf("private /invite unexpectedly created invite slot %q", slot)
	}

	// 5. Stray DM chitchat gives friendly guidance without resetting active draft or bumping version.
	e.send(200, "/preview "+nativeYAML)
	previewCard := e.api.cardAt(t, 200, 0)
	chatReply := e.send(200, "你好")
	if strings.Contains(chatReply, "未识别到可用节点") || !strings.Contains(chatReply, "订阅链接") {
		t.Fatalf("chitchat reply = %q", chatReply)
	}
	// Original preview card buttons still work because session & version were NOT reset!
	e.click(t, 200, previewCard, "🧪 检测项目")
	if c := e.api.cardAt(t, 200, 0); !strings.Contains(c.Text, "检测项 · 已选") {
		t.Fatalf("chitchat broke active preview card: %q", c.Text)
	}

	// 6. R5 binding conflict errors show distinct localized messages.
	acc1, err := e.ctrl.CreateAccount(ctx, "100", control.AccountInput{Username: "web1", Password: "password-1234", Grant: true})
	if err != nil {
		t.Fatal(err)
	}
	ch1, err := e.ctrl.BeginTelegramLink(ctx, acc1.ID, "500")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ctrl.ConfirmTelegramLink(ctx, "500", ch1.Code); err != nil {
		t.Fatal(err)
	}
	if err := e.ctrl.FinishTelegramLink(ctx, acc1.ID, ch1.Code); err != nil {
		t.Fatal(err)
	}
	// Verify localizeControlError produces distinct localized ZH and EN messages for all 3 R5 conflicts.
	for _, tc := range []struct {
		raw, zhSub, enSub string
	}{
		{"account already bound to Telegram", "目标网页账号已绑定", "target web account is already bound"},
		{"telegram identity already bound to another account", "当前 Telegram 账号已绑定", "already bound to another web account"},
		{"account roles conflict", "账号角色冲突", "roles conflict"},
	} {
		reqErr := &control.RequestError{Code: control.CodeConflict, Message: tc.raw}
		if got := localizeControlError(langZH, reqErr); !strings.Contains(got, tc.zhSub) {
			t.Fatalf("ZH %q => %q", tc.raw, got)
		}
		if got := localizeControlError(langEN, reqErr); !strings.Contains(got, tc.enSub) {
			t.Fatalf("EN %q => %q", tc.raw, got)
		}
	}
	// End-to-end /link with conflict returns localized reason (not generic invalid code).
	acc2, err := e.ctrl.CreateAccount(ctx, "100", control.AccountInput{Username: "web2", Password: "password-5678", Grant: true})
	if err != nil {
		t.Fatal(err)
	}
	ch2, err := e.ctrl.BeginTelegramLink(ctx, acc2.ID, "501")
	if err != nil {
		t.Fatal(err)
	}
	// Bind acc2 to 502 behind the scenes before 501 confirms ch2, or insert a competing binding.
	ch2b, err := e.ctrl.BeginTelegramLink(ctx, acc2.ID, "502")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ctrl.ConfirmTelegramLink(ctx, "502", ch2b.Code); err != nil {
		t.Fatal(err)
	}
	if err := e.ctrl.FinishTelegramLink(ctx, acc2.ID, ch2b.Code); err != nil {
		t.Fatal(err)
	}
	// Now 501 trying old ch2 gets expired/invalid localized message (not swallowed).
	if reply := e.send(501, "/link "+ch2.Code); !strings.Contains(reply, "绑定码无效或已过期") {
		t.Fatalf("/link expired reply = %q", reply)
	}
	// Simulate an active challenge whose target account was subsequently bound to verify /link shows R5 conflict.
	acc3, err := e.ctrl.CreateAccount(ctx, "100", control.AccountInput{Username: "web3", Password: "password-9012", Grant: true})
	if err != nil {
		t.Fatal(err)
	}
	ch3, err := e.ctrl.BeginTelegramLink(ctx, acc3.ID, "503")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.ctrl.TelegramDB().ExecContext(ctx, "INSERT INTO telegram_bindings VALUES(?,?)", "509", acc3.ID); err != nil {
		t.Fatal(err)
	}
	if reply := e.send(503, "/link "+ch3.Code); !strings.Contains(reply, "目标网页账号已绑定") {
		t.Fatalf("/link R5 conflict reply = %q", reply)
	}

	// Already-bound Telegram user 500 is pre-intercepted at /link entry for both empty and arbitrary codes.
	if reply := e.send(500, "/link"); !strings.Contains(reply, "已绑定网页账号 <code>web1</code>") {
		t.Fatalf("bare /link on already-bound account = %q", reply)
	}
	if reply := e.send(500, "/link bogus-code"); !strings.Contains(reply, "已绑定网页账号 <code>web1</code>") {
		t.Fatalf("/link bogus on already-bound account = %q", reply)
	}
}

func TestPreviewParamsAndProtocolFilterRefreshBeforeConfirmAndDirectLaunchPerNodeLimit(t *testing.T) {
	ctx := context.Background()
	e := newBotEnvWithExecutor(t, false, worker.NewLocalExecutor(worker.LocalOptions{StateDir: t.TempDir(), BackendID: "b1"}))
	// Configure download target so PerNodeLimit visibly changes the preview traffic estimate.
	if _, err := e.ctrl.RegisterBackend(ctx, "100", control.BackendInput{
		ID: "b1", Name: "本地", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{
			{Purpose: "latency", URL: "http://127.0.0.1:9"},
			{Purpose: "download", URL: "http://127.0.0.1:9/dl", SizeBytes: 100 << 20},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// 1. From active preview, modify /params (duration + per-node limit) -> 返回预览 -> 开始测试.
	e.send(200, "/preview "+nativeYAML)
	preview1 := e.api.cardAt(t, 200, 0)
	e.click(t, 200, preview1, "🛠 调整")
	e.click(t, 200, e.api.cardAt(t, 200, 0), "⏱ 执行参数")
	e.click(t, 200, e.api.cardAt(t, 200, 0), "↓ 时长：默认")
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblNodeLimit)
	e.click(t, 200, e.api.cardAt(t, 200, 0), "↓ 10 MiB")
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblBackParams)
	e.click(t, 200, e.api.cardAt(t, 200, 0), "← 返回")
	preview2 := e.api.cardAt(t, 200, 0)
	// Preview must have been refreshed with the 10 MiB per-node limit (4 nodes * 10 MiB = 40 MiB, not 400 MiB).
	if !strings.Contains(preview2.Text, "↓ 40 MiB") {
		t.Fatalf("preview did not refresh PerNodeLimit on 返回预览:\n%s", preview2.Text)
	}
	sess, err := e.bot.loadSession(ctx, "200", 200, "personal")
	if err != nil {
		t.Fatal(err)
	}
	if sess.LastPreview.Params.DownloadSeconds != 5 || sess.LastPreview.PerNodeLimit == nil || sess.LastPreview.PerNodeLimit.DownloadBytes != 10<<20 {
		t.Fatalf("refreshed preview did not persist new params/limit: params=%+v limit=%+v", sess.LastPreview.Params, sess.LastPreview.PerNodeLimit)
	}
	e.click(t, 200, preview2, "🚀 立即开测")
	if len(e.tasks("200")) != 1 {
		t.Fatalf("expected 1 submitted task, got %d", len(e.tasks("200")))
	}

	// 2. From active preview, change protocol filter -> 完成 -> 返回 -> preview must re-run and reflect 0 matching nodes.
	e.send(200, "/preview "+nativeYAML)
	pProto := e.api.cardAt(t, 200, 0)
	e.click(t, 200, pProto, "🛠 调整")
	e.click(t, 200, e.api.cardAt(t, 200, 0), "🔍 筛选节点")
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblFilterProto)
	e.click(t, 200, e.api.cardAt(t, 200, 0), "○ vmess")
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblDone)
	e.click(t, 200, e.api.cardAt(t, 200, 0), "← 返回")
	refreshedProto := e.api.cardAt(t, 200, 0)
	if !strings.Contains(refreshedProto.Text, "均被当前筛选排除") {
		t.Fatalf("protocol filter change was ignored on 返回预览:\n%s", refreshedProto.Text)
	}
	findButton(t, refreshedProto, lblClearFilter)
	e.click(t, 200, refreshedProto, lblClearFilter)

	// 3. Standalone PerNodeLimit set in /params is honored on one-step directLaunch (strict quota proof:
	//    task #1 reserved 40 MiB, monthly limit = 100 MiB => 60 MiB remaining; target = 100 MiB/node =>
	//    4 nodes need 400 MiB without PerNodeLimit, but only 40 MiB <= 60 MiB when PerNodeLimit = 10 MiB!).
	if err := e.ctrl.SetPersonalLimits(ctx, "100", "200", control.GroupLimits{
		Tasks: 10, DownloadBytes: 100 << 20, UploadBytes: -1,
	}); err != nil {
		t.Fatal(err)
	}
	e.send(200, "/cancel")
	e.send(200, "/params limit_down=10")
	directReply := e.send(200, nativeYAML)
	if !strings.HasPrefix(directReply, "<b>⏳ 排队中") {
		t.Fatalf("direct launch ignored PerNodeLimit from /params: %q", directReply)
	}
}

func TestStyleHideColumnsAndHTMLEscapingConsistency(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	if _, err := e.ctrl.RegisterBackend(ctx, "100", control.BackendInput{
		ID: "b1", Name: `Edge <A>&"B"`, Kind: model.BackendLocal, State: model.BackendOnline,
		SpeedLimits: &control.SpeedLimits{MaxDownloadSeconds: 10},
		Targets: []engine.Target{
			{Purpose: "latency", URL: "http://127.0.0.1:9"},
			{Purpose: "service", ItemID: engine.ServiceNetflix, URL: "http://127.0.0.1:9"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// 1. /style 隐藏列 uses engine.ItemHTTP ("connectivity.http"), localized properly in ZH and EN.
	e.send(200, "/style")
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblHideColumns)
	hideCard := e.api.cardAt(t, 200, 0)
	findButton(t, hideCard, "○ HTTP 时延")
	e.click(t, 200, hideCard, "○ HTTP 时延")
	prefs, err := e.ctrl.GetUserPreferences(ctx, "200")
	if err != nil || len(prefs.ReportPrefs.HideColumns) != 1 || prefs.ReportPrefs.HideColumns[0] != engine.ItemHTTP {
		t.Fatalf("HideColumns = %#v (err=%v), want [%s]", prefs.ReportPrefs.HideColumns, err, engine.ItemHTTP)
	}

	// 2. EN "Streaming & AI" is escaped as "Streaming &amp; AI" in HTML cards (overview and detail).
	enUser := &User{ID: 200, LanguageCode: "en-US"}
	if err := e.bot.HandleUpdate(ctx, Update{Message: &Message{MessageID: 1, From: enUser, Chat: Chat{ID: 200, Type: "private"}, Text: "/items"}}); err != nil {
		t.Fatal(err)
	}
	enOverview := e.api.cardAt(t, 200, 0)
	if !strings.Contains(enOverview.Text, "Streaming &amp; AI") || strings.Contains(enOverview.Text, "Streaming & AI") {
		t.Fatalf("EN items overview has unescaped '&': %q", enOverview.Text)
	}
	e.clickAs(t, enUser, enOverview, "🟠 Streaming & AI 0/1")
	enDetail := e.api.cardAt(t, 200, 0)
	if !strings.Contains(enDetail.Text, "Streaming &amp; AI") || strings.Contains(enDetail.Text, "Streaming & AI") {
		t.Fatalf("EN category detail has unescaped '&': %q", enDetail.Text)
	}

	// 3. Group /test with unknown preset containing HTML chars escapes once (no double escaping).
	setupGroup(t, e)
	badPresetMsg := &Message{
		From: &User{ID: 200}, Chat: Chat{ID: -10001, Type: "supergroup"}, ThreadID: 88, MessageID: 951,
		Text:    "/test@TestBot #bad<tag>",
		ReplyTo: &Message{From: &User{ID: 200}, Chat: Chat{ID: -10001, Type: "supergroup"}, ThreadID: 88, MessageID: 950, Text: nativeYAML},
	}
	if err := e.bot.HandleUpdate(ctx, Update{Message: badPresetMsg}); err != nil {
		t.Fatal(err)
	}
	groupErr := e.api.cardAt(t, -10001, 88).Text
	if !strings.Contains(groupErr, "&lt;tag&gt;") || strings.Contains(groupErr, "&amp;lt;") {
		t.Fatalf("group unknown preset error double-escaped or unescaped: %q", groupErr)
	}

	// 4. Plain-text callback toast does NOT HTML-escape backend names (explicit over-cap params-dl).
	e.send(200, "/params")
	s, err := e.bot.loadSession(ctx, "200", 200, "personal")
	if err != nil {
		t.Fatal(err)
	}
	overCapKeys, err := e.bot.keys(ctx, s, [][]choice{{{"↓ 30s", "params-dl", "30"}}})
	if err != nil {
		t.Fatal(err)
	}
	e.api.mu.Lock()
	e.api.toasts = nil
	e.api.mu.Unlock()
	if err := e.bot.HandleUpdate(ctx, Update{CallbackQuery: &CallbackQuery{
		ID:      "cb-over-cap",
		From:    &User{ID: 200},
		Data:    overCapKeys[0][0].Data,
		Message: &Message{MessageID: e.api.cardAt(t, 200, 0).ID, Chat: Chat{ID: 200, Type: "private"}},
	}}); err != nil {
		t.Fatal(err)
	}
	e.api.mu.Lock()
	toasts := append([]string(nil), e.api.toasts...)
	e.api.mu.Unlock()
	if len(toasts) == 0 || !strings.Contains(toasts[len(toasts)-1], `Edge <A>&"B"`) || strings.Contains(toasts[len(toasts)-1], "&lt;") {
		t.Fatalf("callback toast should be plain text without HTML entities: %+v", toasts)
	}
}
