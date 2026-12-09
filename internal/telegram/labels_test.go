package telegram

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/model"
)

// legacyLabels are button names replaced by the shared vocabulary.
var legacyLabels = []string{
	"主页", "⚙️ 设置与方案", "📊 用量与账号", "❓ 使用说明", "开始测试", "⚙️ 切换场景 / 筛选", "返回预览",
	"获取报告", "复测", "新测试", "中止", "刷新", "实时报告", "选页", "我的任务", "🌐 打开 Web 工作台", "打开工作台",
	"在工作台继续", "🌐 查看详情与报告", "🌐 工作台确认", "🌐 浮层提交", "🌐 打开受邀提交页", "更多", "检测项", "后端",
	"参数", "套用规则", "存为规则", "轻量检查", "后端能力", "预览微调", "发送全部页",
}

// navLabels close a card; they must only appear on its last row.
var navLabels = []string{lblHome, lblBack, lblBackConfirm, lblTaskList, lblBackConfig, lblBackSettings}

type cardCase struct {
	name string
	card sentMessage
	// dynamic reports buttons whose text is data (tasks, pages, presets).
	dynamic func(string) bool
	// first is the primary action expected alone on the first row.
	first string
}

func noDynamic(string) bool { return false }

func checkCardLayout(t *testing.T, c cardCase) {
	t.Helper()
	rows := c.card.Markup.Rows
	if len(rows) == 0 {
		t.Fatalf("%s has no buttons", c.name)
	}
	for r, row := range rows {
		for _, b := range row {
			if b.URL != "" && b.Data == "" {
				if !slices.Contains([]string{lblAppOpen, lblAppContinue, lblAppView, lblAppSubmit}, b.Text) {
					t.Errorf("%s: Mini App button %q is not one of the four names", c.name, b.Text)
				}
				continue
			}
			if slices.Contains(legacyLabels, b.Text) {
				t.Errorf("%s: legacy label %q", c.name, b.Text)
			}
			if !c.dynamic(b.Text) && !slices.Contains(vocabulary, b.Text) {
				t.Errorf("%s: button %q is not in the vocabulary", c.name, b.Text)
			}
			if slices.Contains(navLabels, b.Text) && r != len(rows)-1 {
				t.Errorf("%s: navigation %q on row %d of %d", c.name, b.Text, r+1, len(rows))
			}
		}
	}
	checkNoIconMix(t, c.name, rows)
	if c.first != "" && (len(rows[0]) != 1 || rows[0][0].Text != c.first) {
		t.Errorf("%s: first row = %+v, want %q alone", c.name, rows[0], c.first)
	}
}

// TestCardsUseSharedVocabularyAndLayout walks home, settings, confirmation,
// adjust panel, running and finished progress cards, task list, help, the
// bare /test usage card and an error card. Buttons use the shared
// vocabulary, one name per purpose, navigation stays on the last row, the
// primary action owns the first row and English cards contain no Chinese.
func TestCardsUseSharedVocabularyAndLayout(t *testing.T) {
	for _, l := range []lang{langZH, langEN} {
		t.Run(string(l), func(t *testing.T) {
			ctx := context.Background()
			e := newBotEnv(t, false, func(c *Config) { c.MiniAppName = "workbench" })
			code := "zh-hans"
			if l == langEN {
				code = "en"
			}
			user := &User{ID: 200, LanguageCode: code}
			send := func(text string) sentMessage {
				t.Helper()
				if err := e.bot.HandleUpdate(ctx, Update{Message: &Message{MessageID: 1, From: user, Chat: Chat{ID: 200, Type: "private"}, Text: text}}); err != nil {
					t.Fatal(err)
				}
				return e.api.cardAt(t, 200, 0)
			}
			click := func(c sentMessage, label string) sentMessage {
				t.Helper()
				e.clickAs(t, user, c, tr(l, label))
				return e.api.cardAt(t, 200, 0)
			}
			// English cases compare translated vocabulary.
			vocab := map[string]bool{}
			for _, v := range vocabulary {
				vocab[tr(l, v)] = true
			}
			inVocab := func(s string) bool { return vocab[s] }
			localize := func(c cardCase) cardCase {
				// Map translated labels back to the Chinese vocabulary so the
				// layout checks are language independent.
				back := map[string]string{}
				for _, v := range vocabulary {
					back[tr(l, v)] = v
				}
				rows := make(keyboard, len(c.card.Markup.Rows))
				for r, row := range c.card.Markup.Rows {
					rows[r] = slices.Clone(row)
					for i, b := range row {
						if zh, ok := back[b.Text]; ok && inVocab(b.Text) {
							rows[r][i].Text = zh
						}
					}
				}
				c.card.Markup.Rows = rows
				if c.first != "" {
					c.first = tr(langZH, c.first)
				}
				return c
			}
			pageOrTask := func(s string) bool {
				return strings.HasPrefix(s, "⏳") || strings.HasPrefix(s, "✅") || strings.HasPrefix(s, "⚠️") || strings.HasPrefix(s, "❌") || strings.HasPrefix(s, "⏹")
			}
			var cases []cardCase
			home := send("/start")
			cases = append(cases, cardCase{name: "home", card: home, dynamic: noDynamic})
			settings := click(home, lblSettings)
			cases = append(cases, cardCase{name: "settings", card: settings, dynamic: noDynamic})
			help := send("/help")
			cases = append(cases, cardCase{name: "help", card: help, dynamic: noDynamic})
			usage := send("/test")
			cases = append(cases, cardCase{name: "test usage", card: usage, dynamic: noDynamic})
			confirm := send(nativeYAML)
			cases = append(cases, cardCase{name: "confirm", card: confirm, dynamic: noDynamic, first: lblLaunch})
			adjust := click(confirm, lblAdjust)
			cases = append(cases, cardCase{name: "adjust", card: adjust, dynamic: noDynamic})
			if n := buttonCount(adjust, false); n > 9 {
				t.Errorf("adjust panel has %d buttons, want at most 9", n)
			}
			running := send("/test #fast " + nativeYAML)
			cases = append(cases, cardCase{name: "running", card: running, dynamic: noDynamic, first: lblStop})
			e.dispatch(e.tasks("200")[0].TaskID)
			e.bot.drain(ctx)
			terminal := e.api.cardAt(t, 200, 0)
			cases = append(cases, cardCase{name: "terminal", card: terminal, dynamic: noDynamic, first: lblReport})
			list := send("/tasks")
			cases = append(cases, cardCase{name: "task list", card: list, dynamic: pageOrTask})
			quota := &control.RequestError{Code: control.CodeQuotaExceeded, Message: "insufficient remaining quota for this scope"}
			if err := e.bot.replyControlError(ctx, 200, quota); err != nil {
				t.Fatal(err)
			}
			errCard := e.api.cardAt(t, 200, 0)
			cases = append(cases, cardCase{name: "error", card: errCard, dynamic: noDynamic})

			for _, c := range cases {
				for _, row := range c.card.Markup.Rows {
					for _, b := range row {
						if l == langEN && hasHan(strings.ReplaceAll(b.Text, "本地", "")) {
							t.Errorf("%s: English button has Chinese: %q", c.name, b.Text)
						}
					}
				}
				if l == langEN {
					for _, line := range strings.Split(strings.ReplaceAll(c.card.Text, "本地", ""), "\n") {
						if hasHan(line) {
							t.Errorf("%s: English text has Chinese: %q", c.name, line)
						}
					}
				}
				checkCardLayout(t, localize(c))
			}
			// One purpose, one name: collect the labels per command.
			names := map[string]map[string]bool{}
			for _, c := range cases {
				for _, row := range c.card.Markup.Rows {
					for _, b := range row {
						if b.Data == "" {
							continue
						}
						var cmd string
						if err := e.bot.db.QueryRow("SELECT command FROM tg_actions WHERE id=?", b.Data).Scan(&cmd); err != nil {
							t.Fatal(err)
						}
						switch cmd {
						case "home", "settings", "usage", "help", "more", "items", "params", "presets", "rules", "style", "retest", "fresh", "stop", "live-report":
							if names[cmd] == nil {
								names[cmd] = map[string]bool{}
							}
							names[cmd][b.Text] = true
						}
					}
				}
			}
			for cmd, set := range names {
				if len(set) != 1 {
					t.Errorf("command %s has %d names: %v", cmd, len(set), set)
				}
			}
			// Help explains both ways to start and links tasks and settings.
			if !strings.Contains(help.Text, "/test") || len(help.Markup.Rows) != 2 {
				t.Errorf("help = %q %+v", help.Text, help.Markup.Rows)
			}
			findButton(t, help, tr(l, lblTasks))
			findButton(t, help, tr(l, lblSettings))
			findButton(t, usage, tr(l, lblHelp))
			findButton(t, usage, tr(l, lblHome))
			findButton(t, errCard, tr(l, lblAccount))
			if app := findButton(t, home, tr(l, lblAppOpen)); !strings.HasPrefix(app.URL, "https://t.me/testbot/workbench") {
				t.Errorf("home Mini App = %+v", app)
			}
		})
	}
}

// buttonCount counts the buttons of a card; withApp includes Mini App links.
func buttonCount(c sentMessage, withApp bool) int {
	n := 0
	for _, row := range c.Markup.Rows {
		for _, b := range row {
			if b.Data != "" || withApp {
				n++
			}
		}
	}
	return n
}

// TestAdjustPanelSubCardsReturnToConfirmation moves quick checks into the
// items card, backend capabilities into the backends card and saving a rule
// into the rules card; each returns to the confirmation in one tap.
func TestAdjustPanelSubCardsReturnToConfirmation(t *testing.T) {
	e := newBotEnv(t, false)
	e.send(200, nativeYAML)
	confirm := e.api.cardAt(t, 200, 0)
	if len(confirm.Markup.Rows) != 2 {
		t.Fatalf("confirm rows = %+v", confirm.Markup.Rows)
	}
	e.click(t, 200, confirm, lblAdjust)
	adjust := e.api.cardAt(t, 200, 0)
	for _, gone := range []string{"轻量检查", "后端能力", "套用规则", "存为规则", lblLight, lblCapabilities, lblSaveRule} {
		for _, row := range adjust.Markup.Rows {
			for _, b := range row {
				if b.Text == gone {
					t.Fatalf("adjust panel still has %q", gone)
				}
			}
		}
	}
	last := adjust.Markup.Rows[len(adjust.Markup.Rows)-1]
	if len(last) != 1 || last[0].Text != lblBackConfirm {
		t.Fatalf("adjust nav = %+v", last)
	}

	e.click(t, 200, adjust, lblItems)
	items := e.api.cardAt(t, 200, 0)
	e.click(t, 200, items, lblLight)
	back := e.api.cardAt(t, 200, 0)
	if back.ID != confirm.ID || !strings.Contains(back.Text, "准备就绪") {
		t.Fatalf("quick check did not return to the confirmation: %q", back.Text)
	}

	e.click(t, 200, back, lblAdjust)
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblSavedPresets)
	rules := e.api.cardAt(t, 200, 0)
	findButton(t, rules, lblSaveRule)
	e.click(t, 200, rules, lblBackConfirm)
	if c := e.api.cardAt(t, 200, 0); !strings.Contains(c.Text, "准备就绪") {
		t.Fatalf("rules back = %q", c.Text)
	}

	e.click(t, 200, e.api.cardAt(t, 200, 0), lblAdjust)
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblBackends)
	backends := e.api.cardAt(t, 200, 0)
	findButton(t, backends, lblCapabilities)
	e.click(t, 200, backends, lblDone)
	if c := e.api.cardAt(t, 200, 0); !strings.Contains(c.Text, "准备就绪") {
		t.Fatalf("backends done = %q", c.Text)
	}
}

// TestDirectTestProducesOneProgressCard keeps /test to one message: notes
// sit at the end of the progress card, which shows the run's nodes, backend,
// items and quota estimate, with stop alone on the first row.
func TestDirectTestProducesOneProgressCard(t *testing.T) {
	e := newBotEnv(t, false)
	before := e.api.count()
	e.send(200, "/test?foo=1 "+nativeYAML)
	if got := e.api.count() - before; got != 1 {
		t.Fatalf("/test sent %d messages, want 1:\n%s", got, e.api.allMessages())
	}
	card := e.api.cardAt(t, 200, 0)
	for _, want := range []string{"已忽略未知参数", "本次", "节点 4", "后端 本地", "检测项", "预估额度"} {
		if !strings.Contains(card.Text, want) {
			t.Fatalf("progress card lacks %q: %q", want, card.Text)
		}
	}
	if rows := card.Markup.Rows; len(rows[0]) != 1 || rows[0][0].Text != lblStop || rows[0][0].Style != "danger" {
		t.Fatalf("running rows = %+v", rows)
	}
	// The notes stay when delivery edits the card.
	e.dispatch(e.tasks("200")[0].TaskID)
	e.bot.drain(context.Background())
	if done := e.api.cardAt(t, 200, 0); done.ID != card.ID || !strings.Contains(done.Text, "已忽略未知参数") {
		t.Fatalf("terminal card lost notes: %q", done.Text)
	}
}

// TestTerminalKeysFollowReportDelivery leads with retest/new test once the
// report reached the chat.
func TestTerminalKeysFollowReportDelivery(t *testing.T) {
	e := newBotEnv(t, true)
	e.send(200, "/test #fast "+nativeYAML)
	card := e.api.cardAt(t, 200, 0)
	e.dispatch(e.tasks("200")[0].TaskID)
	deadline := time.Now().Add(5 * time.Second)
	for {
		e.bot.drain(context.Background())
		var done sentMessage
		e.api.mu.Lock()
		for _, m := range e.api.messages {
			if m.ID == card.ID {
				done = m
			}
		}
		e.api.mu.Unlock()
		if rows := done.Markup.Rows; len(rows) == 2 && rows[0][0].Text == lblRetest && rows[1][0].Text == lblReport {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("delivered terminal rows = %+v (photos %d)", done.Markup.Rows, e.api.photoCount())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestTaskListIsDistinguishableAndPaged shows source label and node count,
// the page number, a card for an empty list and an explanation for an
// unavailable task.
func TestTaskListIsDistinguishableAndPaged(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	e.send(200, "/tasks")
	empty := e.api.cardAt(t, 200, 0)
	findButton(t, empty, lblHome)
	findButton(t, empty, lblHelp)

	e.sendDocumentWithCaption(200, "nodes.yaml", []byte(nativeYAML), "/test")
	e.send(200, "/tasks")
	list := e.api.cardAt(t, 200, 0)
	if !strings.HasPrefix(list.Text, "<b>📋 任务与报告 · 第 1/1 页</b>") {
		t.Fatalf("list = %q", list.Text)
	}
	row := list.Markup.Rows[0][0].Text
	if !strings.Contains(row, "nodes.yaml") || !strings.Contains(row, "4节点") || len([]rune(row)) > 34 {
		t.Fatalf("task row = %q", row)
	}
	long := taskListLabel(langZH, model.TaskStatus{State: model.TaskCompleted, SourceLabel: strings.Repeat("很长的文件名", 10), Progress: model.Progress{NodesTotal: 12}})
	if !strings.HasPrefix(long, "✅ ") || !strings.HasSuffix(long, "12节点") || len([]rune(long)) > 34 {
		t.Fatalf("long label = %q", long)
	}

	s := &session{Actor: "200", TGID: 200, ChatID: 200, Key: "personal", lang: langZH}
	if err := e.bot.taskCard(ctx, s, "missing-task"); err != nil {
		t.Fatal(err)
	}
	gone := e.api.cardAt(t, 200, 0)
	if !strings.Contains(gone.Text, "任务已不可用") || len(gone.Markup.Rows) != 1 || gone.Markup.Rows[0][0].Text != lblTaskList {
		t.Fatalf("unavailable task card = %+v", gone)
	}
}

// TestPagePickerHasNoPageCap shares the owner picker layout with invitees:
// two per row, eight per group, group navigation and "send all pages".
func TestPagePickerHasNoPageCap(t *testing.T) {
	rows := pagePickerRows(langZH, "inv-page", "inv-pages", "inv-pages-all", "inv1", 20, 2, 40, 16)
	var labels []string
	for _, row := range rows {
		if len(row) > 2 {
			t.Fatalf("row with %d buttons", len(row))
		}
		for _, c := range row {
			labels = append(labels, c.label)
		}
	}
	for _, want := range []string{"📄 第 17 页 (33–34)", "📄 第 20 页 (39–40)", lblPrevGroup, lblAllPages} {
		if !slices.Contains(labels, want) {
			t.Fatalf("picker lacks %q: %v", want, labels)
		}
	}
	if slices.Contains(labels, lblNextGroup) {
		t.Fatalf("last group offers next: %v", labels)
	}
	first := pagePickerRows(langZH, "page", "morepages", "pages-all", "t", 20, 2, 40, 0)
	if nav := first[len(first)-2]; len(nav) != 1 || nav[0].label != lblNextGroup || nav[0].value != "t|8" {
		t.Fatalf("first group nav = %+v", nav)
	}
}

// TestCallbackFeedbackSeparatesExpiredOwnerAndGroup answers stale, foreign
// and group-revoked taps with distinct toasts, and unknown commands with a
// toast only.
func TestCallbackFeedbackSeparatesExpiredOwnerAndGroup(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	e.send(200, "/start")
	home := e.api.cardAt(t, 200, 0)
	tap := func(user int64, data string, msg sentMessage) {
		t.Helper()
		if err := e.bot.HandleUpdate(ctx, Update{CallbackQuery: &CallbackQuery{ID: "q", From: &User{ID: user}, Message: &Message{MessageID: msg.ID, Chat: Chat{ID: msg.ChatID}}, Data: data}}); err != nil {
			t.Fatal(err)
		}
	}
	tap(200, "no-such-button", home)
	if got := e.api.lastToast(); got != toastExpired {
		t.Fatalf("expired toast = %q", got)
	}
	tap(301, findButton(t, home, lblSettings).Data, home)
	if got := e.api.lastToast(); got != toastOwnerOnly {
		t.Fatalf("foreign toast = %q", got)
	}
	if _, err := e.bot.db.Exec(`INSERT INTO tg_actions(id,actor,tgid,chat,thread,slot,version,command,value,expires) VALUES('retired','200',200,200,0,'personal',0,'retired-command','',?)`, time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	sent := e.api.count()
	tap(200, "retired", home)
	if got := e.api.lastToast(); got != toastExpired || e.api.count() != sent {
		t.Fatalf("unknown command toast = %q, messages %d -> %d", got, sent, e.api.count())
	}

	setupGroup(t, e)
	code := e.launchFor(t, 200, 7, "🏢 本群额度")
	e.send(200, "/start launch_"+code)
	e.send(200, nativeYAML)
	groupConfirm := e.api.cardAt(t, 200, 0)
	if _, err := e.ctrl.AllocateGroup(ctx, "100", control.GroupAllocation{ID: "-10001", Name: "测试群", Enabled: false, Backends: []string{"b1"}}); err != nil {
		t.Fatal(err)
	}
	tap(200, findButton(t, groupConfirm, lblAdjust).Data, groupConfirm)
	if got := e.api.lastToast(); got != toastGroupChanged {
		t.Fatalf("group toast = %q", got)
	}
}

// TestErrorCardsOfferNextStep turns control errors into cards with a button
// that leads to where the problem can be solved.
func TestErrorCardsOfferNextStep(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	cases := []struct {
		err  error
		want []string
	}{
		{&control.RequestError{Code: control.CodeQuotaExceeded, Message: "quota"}, []string{lblAccount, lblHome}},
		{&control.RequestError{Code: control.CodeBackendOffline, Message: "offline"}, []string{lblBackends, lblHome}},
		{&control.RequestError{Code: control.CodeNotFound, Message: "not found"}, []string{lblTasks}},
		{&control.RequestError{Code: control.CodeConflict, Message: "conflict"}, []string{lblHome}},
		{errors.New("boom"), []string{lblHome}},
	}
	for _, c := range cases {
		if err := e.bot.replyControlError(ctx, 200, c.err); err != nil {
			t.Fatal(err)
		}
		card := e.api.cardAt(t, 200, 0)
		var got []string
		for _, row := range card.Markup.Rows {
			for _, b := range row {
				got = append(got, b.Text)
			}
		}
		if !slices.Equal(got, c.want) {
			t.Fatalf("%v buttons = %v, want %v", c.err, got, c.want)
		}
		// The next-step button works.
		e.click(t, 200, card, c.want[0])
	}
	// Group chats keep plain text.
	if err := e.bot.replyControlError(ctx, -10001, cases[0].err); err != nil {
		t.Fatal(err)
	}
	if c := e.api.cardAt(t, -10001, 0); len(c.Markup.Rows) != 0 {
		t.Fatalf("group error card = %+v", c.Markup.Rows)
	}
	// Input problems link the help.
	if err := e.bot.replyHint(ctx, 200, "📭 输入为空"); err != nil {
		t.Fatal(err)
	}
	if c := e.api.cardAt(t, 200, 0); c.Text != "📭 输入为空" || c.Markup.Rows[0][0].Text != lblHelp {
		t.Fatalf("hint card = %+v", c)
	}
}

// TestSessionErrorCardActsOnFailingDraft keeps the next steps of an error
// raised in a group launch draft on that draft: the backends and usage
// buttons open the group draft's cards and never touch the personal session.
func TestSessionErrorCardActsOnFailingDraft(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	setupGroup(t, e)
	code := e.launchFor(t, 200, 7, "🏢 本群额度")
	e.send(200, "/start launch_"+code)
	e.send(200, nativeYAML)
	s, err := e.bot.loadSession(ctx, "200", 200, code)
	if err != nil || s.GroupID != "-10001" || !hasActiveDraft(s) {
		t.Fatalf("group draft = %+v err=%v", s, err)
	}
	draft := s.DraftID
	personalRows := func() int {
		var n int
		if err := e.bot.db.QueryRow(`SELECT COUNT(*) FROM tg_sessions WHERE actor='200' AND tgid=200 AND slot='personal'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	beforePersonal := personalRows()
	activeSlot := func() string {
		var slot string
		if err := e.bot.db.QueryRow(`SELECT slot FROM tg_active WHERE tgid=200`).Scan(&slot); err != nil {
			t.Fatal(err)
		}
		return slot
	}

	// A backend error offers the group draft's backends and a way back to it.
	if err := e.bot.sessionErrorCard(ctx, s, &control.RequestError{Code: control.CodeBackendOffline, Message: "offline"}); err != nil {
		t.Fatal(err)
	}
	card := e.api.cardAt(t, 200, 0)
	if got := card.Markup.Rows; len(got) != 1 || len(got[0]) != 2 || got[0][0].Text != lblBackends || got[0][1].Text != lblBackConfirm {
		t.Fatalf("group draft error buttons = %+v", got)
	}
	e.click(t, 200, card, lblBackends)
	backends := e.api.cardAt(t, 200, 0)
	if !strings.Contains(backends.Text, "后端 · 已选") || e.api.lastToast() != "" {
		t.Fatalf("backends card = %q toast=%q", backends.Text, e.api.lastToast())
	}
	if slot := activeSlot(); slot != code {
		t.Fatalf("active slot = %q, want group draft %q", slot, code)
	}
	if after, err := e.bot.loadSession(ctx, "200", 200, code); err != nil || after.DraftID != draft || after.GroupID != "-10001" {
		t.Fatalf("group draft after = %+v err=%v", after, err)
	}

	// A quota error opens the group's usage, not the personal account card.
	s, err = e.bot.loadSession(ctx, "200", 200, code)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.bot.sessionErrorCard(ctx, s, &control.RequestError{Code: control.CodeQuotaExceeded, Message: "quota"}); err != nil {
		t.Fatal(err)
	}
	card = e.api.cardAt(t, 200, 0)
	e.click(t, 200, card, lblAccount)
	usage := e.api.cardAt(t, 200, 0)
	if !strings.Contains(usage.Text, "资源用量") || strings.Contains(usage.Text, "账号与用量") {
		t.Fatalf("usage card = %q", usage.Text)
	}
	if slot := activeSlot(); slot != code || personalRows() != beforePersonal {
		t.Fatalf("active slot = %q personal rows %d -> %d", slot, beforePersonal, personalRows())
	}

	// The back button returns to the group draft's confirmation card.
	s, _ = e.bot.loadSession(ctx, "200", 200, code)
	if err := e.bot.sessionErrorCard(ctx, s, errors.New("boom")); err != nil {
		t.Fatal(err)
	}
	card = e.api.cardAt(t, 200, 0)
	e.click(t, 200, card, lblBackConfirm)
	if back := e.api.cardAt(t, 200, 0); findButton(t, back, lblAdjust).Data == "" {
		t.Fatalf("back card = %+v", back)
	}
}

// TestConfirmCardBlockedFirstRowResolves puts the button that lifts a block
// first when no light check can run: usage for a quota block, another
// backend for a backend restriction.
func TestConfirmCardBlockedFirstRowResolves(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	e.send(200, nativeYAML)
	s, err := e.bot.loadSession(ctx, "200", 200, "personal")
	if err != nil || !hasActiveDraft(s) {
		t.Fatalf("draft = %+v err=%v", s, err)
	}
	base := s.LastPreview
	unlimited := control.GroupLimits{Tasks: -1, DownloadBytes: -1, UploadBytes: -1}

	quota := base
	quota.Restrictions = nil
	quota.Usage.Backends = nil
	quota.Usage.Remaining = control.GroupLimits{Tasks: 0, DownloadBytes: -1, UploadBytes: -1}
	quota.Estimate.Tasks = 1
	restricted := base
	restricted.Usage.Backends = nil
	restricted.Usage.Remaining = unlimited
	restricted.Restrictions = []string{"b1 暂时不能执行限额测速。请选择其他执行位置，或改做轻量检查。"}
	for _, c := range []struct {
		p       control.Preview
		offered []model.TestItem
		want    string
	}{
		{quota, s.Offered, lblAccount},
		{restricted, nil, lblSwitchBackend},
	} {
		cs := *s
		cs.Offered = c.offered
		cs.editCard = 0
		if err := e.bot.confirmReadyCard(ctx, &cs, c.p, ""); err != nil {
			t.Fatal(err)
		}
		card := e.api.cardAt(t, 200, 0)
		if len(card.Markup.Rows) == 0 || card.Markup.Rows[0][0].Text != c.want {
			t.Fatalf("blocked first row = %+v, want %s", card.Markup.Rows, c.want)
		}
		e.click(t, 200, card, c.want)
	}
}

// TestInteractiveRequestsRetryOnceOnRateLimit retries a 429 within 5s once
// and a broken connection of an idempotent call once, only while handling
// an update.
func TestInteractiveRequestsRetryOnceOnRateLimit(t *testing.T) {
	var hits, retryAfter atomic.Int32
	retryAfter.Store(1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		if strings.HasSuffix(r.URL.Path, "/editMessageText") && n == 1 {
			hj, _ := w.(http.Hijacker)
			conn, _, _ := hj.Hijack()
			_ = conn.Close()
			return
		}
		if n == 1 {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":false,"error_code":429,"description":"Too Many Requests","parameters":{"retry_after":` + strconv.Itoa(int(retryAfter.Load())) + `}}`))
			return
		}
		writeAPI(w, 200, true)
	}))
	defer srv.Close()
	c := NewClient(testToken, srv.Client())
	c.BaseURL = srv.URL
	ctx := withInteractiveRetry(context.Background())
	if err := c.call(ctx, "answerCallbackQuery", map[string]any{"callback_query_id": "q"}, nil); err != nil || hits.Load() != 2 {
		t.Fatalf("429 retry: err=%v hits=%d", err, hits.Load())
	}
	hits.Store(0)
	if err := c.call(context.Background(), "answerCallbackQuery", map[string]any{"callback_query_id": "q"}, nil); err == nil || hits.Load() != 1 {
		t.Fatalf("background call retried: err=%v hits=%d", err, hits.Load())
	}
	hits.Store(0)
	retryAfter.Store(30)
	if err := c.call(ctx, "sendMessage", map[string]any{"chat_id": 1, "text": "x"}, nil); err == nil || hits.Load() != 1 {
		t.Fatalf("long retry_after retried: err=%v hits=%d", err, hits.Load())
	}
	hits.Store(0)
	if err := c.call(ctx, "editMessageText", map[string]any{"chat_id": 1, "message_id": 1, "text": "x"}, nil); err != nil || hits.Load() != 2 {
		t.Fatalf("network retry: err=%v hits=%d", err, hits.Load())
	}
}
