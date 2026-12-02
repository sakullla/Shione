package telegram

import (
	"context"
	"strings"
	"testing"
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
	e.send(200, nativeYAML)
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

	e.click(t, 200, preview, "☑️ 检测项")
	items := same("items")
	if !strings.Contains(items.Text, "☑️ 检测项 · 已选 5/") || !strings.Contains(items.Text, "🔵 连通性") {
		t.Fatalf("items card = %q", items.Text)
	}
	e.click(t, 200, items, "清空")
	items = same("clear")
	if !strings.Contains(items.Text, "已选 0/") {
		t.Fatalf("cleared items = %q", items.Text)
	}
	e.click(t, 200, items, "✔️ 完成") // rejected with a toast; card stays
	if c := same("empty done"); c.Text != items.Text {
		t.Fatalf("empty selection left the items card: %q", c.Text)
	}
	e.click(t, 200, items, "⬜ TCP 延迟")
	items = same("toggle")
	findButton(t, items, "✅ TCP 延迟")
	e.click(t, 200, items, "✔️ 完成")
	back := same("done")
	if !strings.Contains(back.Text, "📦 测试预览") || !strings.Contains(back.Text, "检测　1 项：TCP 延迟") {
		t.Fatalf("preview after items = %q", back.Text)
	}

	e.click(t, 200, back, "🖥 后端")
	backends := same("backends")
	if !strings.Contains(backends.Text, "🟢 本地　在线") {
		t.Fatalf("backends card = %q", backends.Text)
	}
	findButton(t, backends, "✅ 本地")
	e.click(t, 200, backends, "✔️ 完成")

	e.click(t, 200, same("backends done"), "🔍 筛选")
	e.click(t, 200, same("filter"), "➖ 排除")
	prompt := same("exclude prompt")
	if !strings.HasPrefix(prompt.Text, "➖ 排除关键词") {
		t.Fatalf("prompt = %q", prompt.Text)
	}
	e.click(t, 200, prompt, "↩️ 返回")
	if c := same("prompt back"); !strings.Contains(c.Text, "📦 测试预览") {
		t.Fatalf("back from prompt = %q", c.Text)
	}
	if got := e.previewCardID(t); got != preview.ID {
		t.Fatalf("preview anchor = %d, want %d", got, preview.ID)
	}

	// The keyword prompt still accepts typed input, which answers with a new card.
	e.click(t, 200, e.api.cardAt(t, 200, 0), "🔍 筛选")
	e.click(t, 200, e.api.cardAt(t, 200, 0), "➖ 排除")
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
	e.api.mu.Lock()
	e.api.failEdit = true
	e.api.mu.Unlock()
	before := e.api.count()
	e.click(t, 200, typed, "⚡ 轻量检查")
	fallback := e.api.cardAt(t, 200, 0)
	if e.api.count() != before+1 || fallback.ID == typed.ID || !strings.Contains(fallback.Text, "📦 测试预览") {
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
	e.send(200, nativeYAML)
	e.click(t, 200, e.api.cardAt(t, 200, 0), "⚡ 轻量检查")
	e.click(t, 200, e.api.cardAt(t, 200, 0), "▶️ 开始测试")
	progress := e.api.cardAt(t, 200, 0)
	if !strings.HasPrefix(progress.Text, "⏳ 排队中 · 0%") {
		t.Fatalf("progress card = %q", progress.Text)
	}
	e.dispatch(e.tasks("200")[0].TaskID)
	e.bot.drain(ctx)
	terminal := e.api.cardAt(t, 200, 0)
	if terminal.ID != progress.ID || !strings.HasPrefix(terminal.Text, "✅ 已完成") {
		t.Fatalf("terminal card = %+v", terminal)
	}
	findButton(t, terminal, "🔁 复测")
	e.click(t, 200, terminal, "🔁 复测")
	retest := e.api.cardAt(t, 200, 0)
	if retest.ID == terminal.ID || !strings.Contains(retest.Text, "📦 测试预览") {
		t.Fatalf("retest replaced the progress card: %+v", retest)
	}
	e.api.mu.Lock()
	defer e.api.mu.Unlock()
	for _, m := range e.api.messages {
		if m.ID == terminal.ID && !strings.HasPrefix(m.Text, "✅ 已完成") {
			t.Fatalf("progress card was overwritten: %q", m.Text)
		}
	}
}

// TestHomeAndTaskListNavigateInPlace covers home → tasks → task → home on one
// message.
func TestHomeAndTaskListNavigateInPlace(t *testing.T) {
	e := newBotEnv(t, false)
	e.send(200, nativeYAML)
	e.send(200, "/items latency.tcp")
	e.send(200, "/run")
	home := e.send(200, "/start")
	if home != "🌊 汐音\n发送订阅链接、节点链接或配置文件开始测试。" {
		t.Fatalf("home = %q", home)
	}
	card := e.api.cardAt(t, 200, 0)
	sent := e.api.count()
	e.click(t, 200, card, "📋 我的任务")
	list := e.api.cardAt(t, 200, 0)
	if list.ID != card.ID || !strings.HasPrefix(list.Text, "📋 我的任务 · 共 1 个") {
		t.Fatalf("task list = %+v", list)
	}
	task := e.tasks("200")[0]
	row := list.Markup.Rows[0][0]
	if !strings.HasPrefix(row.Text, "⏳ ") || strings.Contains(row.Text, task.TaskID) {
		t.Fatalf("task row = %q", row.Text)
	}
	e.click(t, 200, list, row.Text)
	detail := e.api.cardAt(t, 200, 0)
	if detail.ID != card.ID || !strings.HasPrefix(detail.Text, "⏳ 排队中") || strings.Contains(detail.Text, task.TaskID) {
		t.Fatalf("task detail = %+v", detail)
	}
	findButton(t, detail, "🔄 刷新")
	e.click(t, 200, detail, "⏹ 中止")
	stopped := e.api.cardAt(t, 200, 0)
	if stopped.ID != card.ID || !strings.HasPrefix(stopped.Text, "⏹") {
		t.Fatalf("stopped detail = %+v", stopped)
	}
	e.click(t, 200, stopped, "📋 我的任务")
	e.click(t, 200, e.api.cardAt(t, 200, 0), "🏠 主页")
	if c := e.api.cardAt(t, 200, 0); c.ID != card.ID || c.Text != home || e.api.count() != sent {
		t.Fatalf("navigation sent messages or lost the card: %+v", c)
	}
}

func TestButtonStylesReflectActionSemantics(t *testing.T) {
	e := newBotEnv(t, false)
	e.send(200, nativeYAML)
	preview := e.api.cardAt(t, 200, 0)
	if got := findButton(t, preview, "▶️ 开始测试").Style; got != "success" {
		t.Fatalf("start button style = %q, want success", got)
	}
	if got := findButton(t, preview, "⚡ 轻量检查").Style; got != "primary" {
		t.Fatalf("light button style = %q, want primary", got)
	}
	if got := findButton(t, preview, "🔍 筛选").Style; got != "" {
		t.Fatalf("filter button style = %q, want neutral empty", got)
	}
	e.click(t, 200, preview, "☑️ 检测项")
	items := e.api.cardAt(t, 200, 0)
	if got := findButton(t, items, "清空").Style; got != "danger" {
		t.Fatalf("clear button style = %q, want danger", got)
	}
	if got := findButton(t, items, "✔️ 完成").Style; got != "success" {
		t.Fatalf("done button style = %q, want success", got)
	}
	if got := findButton(t, items, "✅ TCP 延迟").Style; got != "success" {
		t.Fatalf("selected item style = %q, want success", got)
	}
}
