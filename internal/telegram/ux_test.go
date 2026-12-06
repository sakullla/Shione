package telegram

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/importer"
	"github.com/tideecho/tideecho/internal/model"
)

func (f *fakeTelegram) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.messages)
}

func (e *botEnv) previewCardID(t *testing.T) int64 {
	t.Helper()
	var card int64
	if err := e.bot.db.QueryRow("SELECT card FROM tg_preview_cards WHERE chat=200").Scan(&card); err != nil {
		t.Fatal(err)
	}
	return card
}

// TestCallbacksEditTheTappedCard covers the single living card: navigation
// buttons replace the tapped message instead of sending new ones, prompts
// offer a way back, a rejected edit falls back to a new card, and the
// preview-card anchor follows the message that shows the draft.
func TestCallbacksEditTheTappedCard(t *testing.T) {
	e := newBotEnv(t, false)
	e.send(200, "/preview "+nativeYAML)
	preview := e.api.cardAt(t, 200, 0)
	sent := e.api.count()
	same := func(step string) sentMessage {
		t.Helper()
		c := e.api.cardAt(t, 200, 0)
		if c.ID != preview.ID || e.api.count() != sent {
			t.Fatalf("%s sent a new message: card %d (want %d), messages %d (want %d)", step, c.ID, preview.ID, e.api.count(), sent)
		}
		return c
	}

	e.click(t, 200, preview, "🧪 检测项目")
	items := same("items")
	if !strings.Contains(items.Text, "检测项 · 已选 5/") || !strings.Contains(items.Text, "🔵 连通性") {
		t.Fatalf("items card = %q", items.Text)
	}
	e.click(t, 200, items, lblSelectNone)
	items = same("clear")
	if !strings.Contains(items.Text, "已选 0/") {
		t.Fatalf("cleared items = %q", items.Text)
	}
	e.click(t, 200, items, lblDone) // rejected with a toast; card stays
	if c := same("empty done"); c.Text != items.Text {
		t.Fatalf("empty selection left the items card: %q", c.Text)
	}
	// Dive into the Connectivity category and select TCP latency.
	e.click(t, 200, items, "🔵 连通性 0/4")
	catCard := same("category detail")
	e.click(t, 200, catCard, "○ TCP 延迟")
	catCard = same("toggle")
	findButton(t, catCard, "✓ TCP 延迟")
	e.click(t, 200, catCard, lblDone)
	back := same("done")
	if !strings.Contains(back.Text, "测试预览") || !strings.Contains(back.Text, "检测　1 项：TCP 延迟") {
		t.Fatalf("preview after items = %q", back.Text)
	}

	e.click(t, 200, back, "🖥 执行后端")
	backends := same("backends")
	if !strings.Contains(backends.Text, "🟢 本地　在线") {
		t.Fatalf("backends card = %q", backends.Text)
	}
	findButton(t, backends, "✓ 本地")
	e.click(t, 200, backends, lblDone)

	// Secondary controls live inside the in-place "更多" panel.
	e.click(t, 200, same("backends done"), "🛠 调整")
	more := same("more")
	if !strings.Contains(more.Text, "🛠 调整") {
		t.Fatalf("more card = %q", more.Text)
	}
	e.click(t, 200, more, "🔍 筛选节点")
	e.click(t, 200, same("filter"), lblExclude)
	prompt := same("exclude prompt")
	if !strings.HasPrefix(prompt.Text, "<b>排除关键词</b>") {
		t.Fatalf("prompt = %q", prompt.Text)
	}
	e.click(t, 200, prompt, "← 返回")
	if c := same("prompt back"); !strings.Contains(c.Text, "测试预览") {
		t.Fatalf("back from prompt = %q", c.Text)
	}
	if got := e.previewCardID(t); got != preview.ID {
		t.Fatalf("preview anchor = %d, want %d", got, preview.ID)
	}

	// The keyword prompt still accepts typed input, which answers with a new card.
	e.click(t, 200, e.api.cardAt(t, 200, 0), "🛠 调整")
	e.click(t, 200, e.api.cardAt(t, 200, 0), "🔍 筛选节点")
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblExclude)
	filtered := e.send(200, "Excluded")
	if !strings.Contains(filtered, "排除 Excluded") || !strings.Contains(filtered, "节点　3 个") {
		t.Fatalf("filtered preview = %q", filtered)
	}
	typed := e.api.cardAt(t, 200, 0)
	if typed.ID == preview.ID || e.previewCardID(t) != typed.ID {
		t.Fatalf("typed preview %d anchor %d", typed.ID, e.previewCardID(t))
	}

	// A rejected edit (e.g. a deleted or too old message) sends a new card
	// and moves the anchor to it.
	e.click(t, 200, typed, "🧪 检测项目")
	typedMore := e.api.cardAt(t, 200, 0)
	e.api.mu.Lock()
	e.api.failEdit = true
	e.api.mu.Unlock()
	before := e.api.count()
	e.click(t, 200, typedMore, "🪶 轻量检查")
	fallback := e.api.cardAt(t, 200, 0)
	if e.api.count() != before+1 || fallback.ID == typed.ID || !strings.Contains(fallback.Text, "测试预览") {
		t.Fatalf("edit failure fallback = %+v", fallback)
	}
	if e.previewCardID(t) != fallback.ID {
		t.Fatal("anchor did not follow the fallback card")
	}
}

// TestProgressCardIsNotRepurposed keeps delivery-owned cards intact:
// navigation from a progress card opens a new card.
func TestProgressCardIsNotRepurposed(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	e.send(200, "/test #fast "+nativeYAML)
	progress := e.api.cardAt(t, 200, 0)
	if !strings.HasPrefix(progress.Text, "<b>⏳ 排队中 · 0%</b>") {
		t.Fatalf("progress card = %q", progress.Text)
	}
	e.dispatch(e.tasks("200")[0].TaskID)
	e.bot.drain(ctx)
	terminal := e.api.cardAt(t, 200, 0)
	if terminal.ID != progress.ID || !strings.HasPrefix(terminal.Text, "<b>✅ 已完成</b>") {
		t.Fatalf("terminal card = %+v", terminal)
	}
	// Without an automatic report, fetching it is the primary action; retest
	// and new test follow on one row. All terminal buttons stay neutral.
	if len(terminal.Markup.Rows) != 2 || len(terminal.Markup.Rows[0]) != 1 || terminal.Markup.Rows[0][0].Text != "📥 获取报告" || len(terminal.Markup.Rows[1]) != 2 {
		t.Fatalf("terminal rows = %+v, want [📥 获取报告] / [🔁 复测][➕ 新测试]", terminal.Markup.Rows)
	}
	for _, row := range terminal.Markup.Rows {
		for _, b := range row {
			if b.Style != "" {
				t.Fatalf("terminal button %q style = %q, want neutral", b.Text, b.Style)
			}
		}
	}
	findButton(t, terminal, "🔁 复测")
	e.click(t, 200, terminal, "🔁 复测")
	retest := e.api.cardAt(t, 200, 0)
	if retest.ID == terminal.ID || !strings.Contains(retest.Text, "测试预览") {
		t.Fatalf("retest replaced the progress card: %+v", retest)
	}
	e.api.mu.Lock()
	defer e.api.mu.Unlock()
	for _, m := range e.api.messages {
		if m.ID == terminal.ID && !strings.HasPrefix(m.Text, "<b>✅ 已完成</b>") {
			t.Fatalf("progress card was overwritten: %q", m.Text)
		}
	}
}

// TestHomeAndTaskListNavigateInPlace covers home → tasks → task → home on one
// message.
func TestHomeAndTaskListNavigateInPlace(t *testing.T) {
	e := newBotEnv(t, false)
	e.send(200, "/items latency.tcp")
	e.send(200, nativeYAML)
	e.click(t, 200, e.api.cardAt(t, 200, 0), "🚀 立即开测")
	home := e.send(200, "/start")
	if !strings.HasPrefix(home, "<b>🌊 汐音工作台</b>") || !strings.Contains(home, "直接发送订阅链接、节点或配置文件，确认后开测") {
		t.Fatalf("home = %q", home)
	}
	card := e.api.cardAt(t, 200, 0)
	sent := e.api.count()
	e.click(t, 200, card, "📋 任务与报告")
	list := e.api.cardAt(t, 200, 0)
	if list.ID != card.ID || !strings.HasPrefix(list.Text, "<b>📋 任务与报告 · 第 1/1 页</b>") {
		t.Fatalf("task list = %+v", list)
	}
	task := e.tasks("200")[0]
	row := list.Markup.Rows[0][0]
	if !strings.HasPrefix(row.Text, "⏳ ") || strings.Contains(row.Text, task.TaskID) {
		t.Fatalf("task row = %q", row.Text)
	}
	e.click(t, 200, list, row.Text)
	detail := e.api.cardAt(t, 200, 0)
	if detail.ID != card.ID || !strings.HasPrefix(detail.Text, "<b>⏳ 排队中") || strings.Contains(detail.Text, task.TaskID) {
		t.Fatalf("task detail = %+v", detail)
	}
	findButton(t, detail, "🔄 刷新")
	if got := findButton(t, detail, "⏹ 中止").Style; got != "danger" {
		t.Fatalf("stop button style = %q, want danger", got)
	}
	e.click(t, 200, detail, "⏹ 中止")
	stopped := e.api.cardAt(t, 200, 0)
	if stopped.ID != card.ID || !strings.HasPrefix(stopped.Text, "<b>⏹") {
		t.Fatalf("stopped detail = %+v", stopped)
	}
	e.click(t, 200, stopped, "← 任务列表")
	e.click(t, 200, e.api.cardAt(t, 200, 0), "🏠 主页")
	if c := e.api.cardAt(t, 200, 0); c.ID != card.ID || c.Text != home || e.api.count() != sent {
		t.Fatalf("navigation sent messages or lost the card: %+v", c)
	}
}

func TestButtonStylesReflectActionSemantics(t *testing.T) {
	e := newBotEnv(t, false)
	e.send(200, "/preview "+nativeYAML)
	preview := e.api.cardAt(t, 200, 0)
	// The compatible preview card: confirm, then 2 secondary buttons per row.
	if len(preview.Markup.Rows) != 3 {
		t.Fatalf("preview rows = %d, want 3: %+v", len(preview.Markup.Rows), preview.Markup.Rows)
	}
	if got := findButton(t, preview, "🚀 立即开测").Style; got != "success" {
		t.Fatalf("start button style = %q, want success", got)
	}
	for _, label := range []string{"🧪 检测项目", "🖥 执行后端", "⏱ 执行参数", "🛠 调整"} {
		if got := findButton(t, preview, label).Style; got != "" {
			t.Fatalf("%s button style = %q, want neutral empty", label, got)
		}
	}
	// Secondary panel keeps all controls neutral.
	e.click(t, 200, preview, "🛠 调整")
	more := e.api.cardAt(t, 200, 0)
	for _, label := range []string{"⚡ 快捷方案", "🧪 检测项目", "🔍 筛选节点", "🖥 执行后端", "⏱ 执行参数", "🎨 报告样式", "📚 常用规则", "← 返回"} {
		if got := findButton(t, more, label).Style; got != "" {
			t.Fatalf("more button %q style = %q, want neutral empty", label, got)
		}
	}
	e.click(t, 200, more, "← 返回")
	e.click(t, 200, e.api.cardAt(t, 200, 0), "🧪 检测项目")
	items := e.api.cardAt(t, 200, 0)
	if got := findButton(t, items, lblSelectNone).Style; got != "danger" {
		t.Fatalf("clear button style = %q, want danger", got)
	}
	if got := findButton(t, items, lblDone).Style; got != "" {
		t.Fatalf("done button style = %q, want neutral empty", got)
	}
	e.click(t, 200, items, "🔵 连通性 4/4")
	catCard := e.api.cardAt(t, 200, 0)
	if got := findButton(t, catCard, "✓ TCP 延迟").Style; got != "" {
		t.Fatalf("selected item style = %q, want neutral empty", got)
	}
	if got := findButton(t, catCard, lblCategoryNone).Style; got != "danger" {
		t.Fatalf("category clear style = %q, want danger", got)
	}
}

func TestMultiBackendWarningsMergedAndStatesSimplified(t *testing.T) {
	e := newBotEnv(t, false)
	ctx := context.Background()
	for _, b := range []struct {
		id, name string
		state    string
	}{
		{"b2", "香港", "unknown"},
		{"b3", "日本", "offline"},
		{"b4", "新加坡", "degraded"},
	} {
		if _, err := e.ctrl.RegisterBackend(ctx, "100", control.BackendInput{
			ID: b.id, Name: b.name, Kind: model.BackendLocal, State: model.BackendState(b.state),
			Targets: []engine.Target{
				{Purpose: "latency", URL: "http://127.0.0.1:9"},
				{Purpose: "download", URL: "http://127.0.0.1:9/file", SizeBytes: 1024},
			},
		}); err != nil {
			t.Fatal(err)
		}
	}
	// The preview runs on all four backends: raise the per-test limit and
	// select them explicitly (the default is a single backend).
	if _, err := e.ctrl.SaveTaskSettings(ctx, "100", control.TaskSettings{MaxBackends: 4}); err != nil {
		t.Fatal(err)
	}
	e.send(200, "/backends b1,b2,b3,b4")
	e.send(200, "/preview "+nativeYAML)
	preview := e.api.cardAt(t, 200, 0).Text
	// Legacy executor warnings from multiple backends merge into one line.
	if got := strings.Count(preview, "旧版执行器"); got != 1 {
		t.Fatalf("expected 1 merged legacy warning, got %d:\n%s", got, preview)
	}
	// Online and unknown backends do not append state parentheses; offline/degraded do.
	if strings.Contains(preview, "待确认") || strings.Contains(preview, "本地（在线）") {
		t.Fatalf("preview repeated non-abnormal backend states:\n%s", preview)
	}
	if !strings.Contains(preview, "日本（离线）") || !strings.Contains(preview, "新加坡（受限）") {
		t.Fatalf("preview omitted abnormal backend states:\n%s", preview)
	}

	// English preview merges and localizes legacy warnings without Chinese leakage.
	if err := e.bot.HandleUpdate(ctx, Update{Message: &Message{MessageID: 9, From: &User{ID: 200, LanguageCode: "en-US"}, Chat: Chat{ID: 200, Type: "private"}, Text: "/preview " + nativeYAML}}); err != nil {
		t.Fatal(err)
	}
	enPreview := e.api.cardAt(t, 200, 0).Text
	if !strings.Contains(enPreview, "Legacy executor") {
		t.Fatalf("expected localized English legacy warning:\n%s", enPreview)
	}
	if strings.Contains(enPreview, "旧版执行器") {
		t.Fatalf("Chinese legacy warning leaked into English preview:\n%s", enPreview)
	}

	// Metered speed restrictions also merge across backends in both ZH and EN.
	restrictions := []string{
		"HK" + meteredSpeedRestrictionSuffix,
		"JP" + meteredSpeedRestrictionSuffix,
		"SG" + meteredSpeedRestrictionSuffix,
		"US" + meteredSpeedRestrictionSuffix,
	}
	zhRes := summarizeRestrictions(langZH, restrictions)
	if len(zhRes) != 1 || !strings.Contains(zhRes[0], "等 4 个后端") {
		t.Fatalf("zh restrictions = %v", zhRes)
	}
	enRes := summarizeRestrictions(langEN, restrictions)
	if len(enRes) != 1 || !strings.Contains(enRes[0], "4 backends") || hasHan(enRes[0]) {
		t.Fatalf("en restrictions = %v", enRes)
	}
}

func TestUnsupportedProtocolShowsActionableGuidanceWithoutButtons(t *testing.T) {
	e := newBotEnv(t, false)
	ctx := context.Background()

	// Chinese private chat
	reply := e.send(200, "socks5://user:pass@127.0.0.1:1080#my-socks")
	if !strings.Contains(reply, "socks5://") || !strings.Contains(reply, "Clash/Mihomo YAML") {
		t.Fatalf("expected actionable socks5 guidance, got: %q", reply)
	}
	card := e.api.cardAt(t, 200, 0)
	if len(card.Markup.Rows) != 1 || len(card.Markup.Rows[0]) != 1 || card.Markup.Rows[0][0].Text != "❓ 使用帮助" {
		t.Fatalf("zero-valid-node card should only link the help: %+v", card.Markup.Rows)
	}

	// English private chat
	if err := e.bot.HandleUpdate(ctx, Update{Message: &Message{MessageID: 10, From: &User{ID: 200, LanguageCode: "en-US"}, Chat: Chat{ID: 200, Type: "private"}, Text: "socks5://127.0.0.1:1080"}}); err != nil {
		t.Fatal(err)
	}
	enCard := e.api.cardAt(t, 200, 0)
	if !strings.Contains(enCard.Text, "Unsupported share link protocol: socks5://") || hasHan(enCard.Text) {
		t.Fatalf("unexpected English socks5 error: %q", enCard.Text)
	}
	if len(enCard.Markup.Rows) != 1 || enCard.Markup.Rows[0][0].Text != "❓ Help" {
		t.Fatalf("English zero-valid-node card should only link the help: %+v", enCard.Markup.Rows)
	}

	// Valid nodes excluded by filter keep actionable filter-clear recovery.
	e.send(200, "/preview "+nativeYAML)
	filteredReply := e.send(200, "/filter include NoSuchNode")
	if !strings.Contains(filteredReply, "筛选排除") {
		t.Fatalf("filtered empty reply = %q", filteredReply)
	}
	filteredCard := e.api.cardAt(t, 200, 0)
	if got := findButton(t, filteredCard, lblClearFilter).Style; got != "danger" {
		t.Fatalf("clear filter button style = %q, want danger", got)
	}

	// Group /test replying to socks5:// shows actionable guidance without leaking credentials.
	setupGroup(t, e)
	group := Chat{ID: -10001, Type: "supergroup"}
	msg := &Message{
		From: &User{ID: 200}, Chat: group, ThreadID: 88, MessageID: 91, Text: "/test@TestBot",
		ReplyTo: &Message{From: &User{ID: 200}, Chat: group, ThreadID: 88, MessageID: 90, Text: "socks5://secretuser:secretpass@1.2.3.4:1080#PrivateNode"},
	}
	if err := e.bot.HandleUpdate(ctx, Update{Message: msg}); err != nil {
		t.Fatal(err)
	}
	e.click(t, 200, e.api.cardAt(t, -10001, 88), "🏢 本群额度")
	groupErr := e.api.cardAt(t, -10001, 88).Text
	if !strings.Contains(groupErr, "socks5://") || !strings.Contains(groupErr, "Clash/Mihomo YAML") {
		t.Fatalf("group socks5 error = %q", groupErr)
	}
	if strings.Contains(groupErr, "secret") || strings.Contains(groupErr, "PrivateNode") {
		t.Fatalf("group error leaked source secrets: %q", groupErr)
	}

	// Group /test replying to text with secrets/spaces before "://" must not echo raw prefix.
	msgPrefixSecret := &Message{
		From: &User{ID: 200}, Chat: group, ThreadID: 89, MessageID: 93, Text: "/test@TestBot",
		ReplyTo: &Message{From: &User{ID: 200}, Chat: group, ThreadID: 89, MessageID: 92, Text: "token=secret123 socks5://1.2.3.4:1080"},
	}
	if err := e.bot.HandleUpdate(ctx, Update{Message: msgPrefixSecret}); err != nil {
		t.Fatal(err)
	}
	e.click(t, 200, e.api.cardAt(t, -10001, 89), "🏢 本群额度")
	groupSecretErr := e.api.cardAt(t, -10001, 89).Text
	if !strings.Contains(groupSecretErr, "暂不支持该分享链接协议") || strings.Contains(groupSecretErr, "secret123") || strings.Contains(groupSecretErr, "token=") {
		t.Fatalf("group error leaked prefix before '://': %q", groupSecretErr)
	}

	// unsupportedProtocols validates RFC 3986 scheme syntax and caps listed schemes at 3.
	capped := unsupportedProtocols(control.Preview{
		Invalid: []importer.InvalidEntry{
			{Code: importer.CodeProtocolUnsupported, Protocol: "token=secret socks5"},
			{Code: importer.CodeProtocolUnsupported, Protocol: "socks5"},
			{Code: importer.CodeProtocolUnsupported, Protocol: "ssr"},
			{Code: importer.CodeProtocolUnsupported, Protocol: "wireguard"},
			{Code: importer.CodeProtocolUnsupported, Protocol: "extra-proto"},
		},
	})
	if got := strings.Join(capped, ","); got != "socks5://,ssr://,wireguard://" {
		t.Fatalf("unsupportedProtocols = %v, want 3 valid schemes", capped)
	}
	if reason := friendlyInvalidReason(langZH, importer.InvalidEntry{Code: importer.CodeProtocolUnsupported, Protocol: "token=secret socks5"}); strings.Contains(reason, "secret") || reason != "暂不支持的协议" {
		t.Fatalf("friendlyInvalidReason leaked non-scheme: %q", reason)
	}

	// Mixed input (valid share link + unsupported link) where valid nodes are excluded by filter
	// must explain filter exclusion rather than reporting an unsupported-protocol failure.
	ssUser := base64.RawURLEncoding.EncodeToString([]byte("aes-128-gcm:secret"))
	mixed := "ss://" + ssUser + "@127.0.0.1:8388#Valid-SS\nsocks5://127.0.0.1:1080#Bad-Socks"
	e.send(200, "/preview "+mixed)
	mixedFiltered := e.send(200, "/filter include NoSuchNode")
	if !strings.Contains(mixedFiltered, "筛选排除") {
		t.Fatalf("mixed filtered preview did not explain filter exclusion: %q", mixedFiltered)
	}
	if strings.Contains(mixedFiltered, "暂不支持 socks5:// 分享链接") {
		t.Fatalf("mixed filtered preview showed unsupported-protocol block instead of filter exclusion: %q", mixedFiltered)
	}
}
