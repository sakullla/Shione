package telegram

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

// untranslated are Chinese literals that are intentionally not part of the
// English catalog: API values, operator-facing usage/diagnostics and
// internal delivery bookkeeping that is matched by its Chinese form.
var untranslated = map[string]bool{
	"个人": true, "群共享": true, // Mini App launch API resource values
	"请先登录": true, "入口不可用": true, "草稿暂时不可用": true, // HTTP API errors
	"Telegram 未返回机器人用户名":    true,
	"Telegram 入口已过期或不属于本任务": true,
	"入口已过期、已使用或身份不符":        true,
	"尚未提交订阅、分享链接或节点配置": true,
	legacyExecutorWarningSuffix:   true, // control-owned suffix matched for cross-backend aggregation
	multiThreadWarningSuffix:      true, // control-owned suffix matched for cross-backend aggregation
	meteredSpeedRestrictionSuffix: true, // control-owned suffix matched for cross-backend aggregation
}

func hasHan(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return unicode.Is(unicode.Han, r) }) >= 0
}

// TestEnglishCatalogCoversSources fails when a user-facing Chinese literal in
// this package has no English translation.
func TestEnglishCatalogCoversSources(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	missing := map[string]string{}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") || name == "i18n_en.go" {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		file, err := parser.ParseFile(fset, name, src, parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if ok {
				// Admin command usage, target parsing errors and SQL bookkeeping
				// may stay technical.
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok && (sel.Sel.Name == "ExecContext" || sel.Sel.Name == "recordDelivery") {
					return false
				}
			}
			if fn, ok := n.(*ast.FuncDecl); ok {
				switch fn.Name.Name {
				case "parseTarget", "buildTargets", "handleBackendAdd", "LaunchHandler":
					return false
				case "koipySort": // koipy sort names are input keywords, not UI text
					return false
				}
			}
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			value, err := strconv.Unquote(lit.Value)
			if err != nil || !hasHan(value) || untranslated[value] {
				return true
			}
			if strings.HasPrefix(value, "用法") {
				return true
			}
			if _, ok := enDict[value]; !ok {
				missing[value] = fset.Position(lit.Pos()).String()
			}
			return true
		})
	}
	if len(missing) > 0 {
		var keys []string
		for k := range missing {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var b strings.Builder
		for _, k := range keys {
			b.WriteString(strconv.Quote(k) + "  // " + missing[k] + "\n")
		}
		t.Fatalf("%d literals lack an English translation:\n%s", len(keys), b.String())
	}
	for zh, en := range enDict {
		if hasHan(en) {
			t.Errorf("English entry for %q still contains Chinese: %q", zh, en)
		}
		if strings.Count(zh, "%") != strings.Count(en, "%") {
			t.Errorf("format verbs differ: %q -> %q", zh, en)
		}
	}
}

func TestLanguageDetection(t *testing.T) {
	for code, want := range map[string]lang{"": langZH, "zh-hans": langZH, "ZH": langZH, "en": langEN, "en-US": langEN, "ru": langEN} {
		if got := langFor(code); got != want {
			t.Errorf("langFor(%q) = %s, want %s", code, got, want)
		}
	}
	if tr(langEN, "不存在的短语") != "不存在的短语" {
		t.Error("missing translation did not fall back to Chinese")
	}
}

// TestEnglishUserGetsEnglishCards drives a user whose Telegram interface is
// English through home, preview and a callback, and checks no Chinese leaks.
func TestEnglishUserGetsEnglishCards(t *testing.T) {
	e := newBotEnv(t, false)
	ctx := context.Background()
	send := func(text string) {
		t.Helper()
		err := e.bot.HandleUpdate(ctx, Update{Message: &Message{MessageID: 1, From: &User{ID: 200, LanguageCode: "en-US"}, Chat: Chat{ID: 200, Type: "private"}, Text: text}})
		if err != nil {
			t.Fatal(err)
		}
	}
	noChinese := func(what string, c sentMessage) {
		t.Helper()
		// Backend names are data, not interface copy of this package.
		for _, line := range strings.Split(strings.ReplaceAll(c.Text, "本地", ""), "\n") {
			if hasHan(line) {
				t.Fatalf("%s text has Chinese: %q", what, c.Text)
			}
		}
		for _, row := range c.Markup.Rows {
			for _, b := range row {
				if hasHan(strings.ReplaceAll(b.Text, "本地", "")) {
					t.Fatalf("%s button has Chinese: %q", what, b.Text)
				}
			}
		}
	}
	send("/start")
	home := e.api.cardAt(t, 200, 0)
	if !strings.Contains(home.Text, "Shione Workbench") || !strings.Contains(home.Text, "Send a subscription link") {
		t.Fatalf("home = %q", home.Text)
	}
	findButton(t, home, "📋 Tasks & reports")
	findButton(t, home, "⚙️ Settings")
	findButton(t, home, "📊 Account & usage")
	findButton(t, home, "❓ Help")
	noChinese("home", home)

	e.clickAs(t, &User{ID: 200, LanguageCode: "en"}, home, "⚙️ Settings")
	settingsCard := e.api.cardAt(t, 200, 0)
	if settingsCard.ID != home.ID || !strings.Contains(settingsCard.Text, "Settings") {
		t.Fatalf("settings hub = %+v", settingsCard)
	}
	findButton(t, settingsCard, "⚡ Quick presets")
	findButton(t, settingsCard, "🎨 Report style")
	findButton(t, settingsCard, "⚙️ Test config")
	findButton(t, settingsCard, "🌐 Language")
	noChinese("settings hub", settingsCard)

	e.clickAs(t, &User{ID: 200, LanguageCode: "en"}, settingsCard, "⚙️ Test config")
	cfgCard := e.api.cardAt(t, 200, 0)
	if cfgCard.ID != home.ID || !strings.Contains(cfgCard.Text, "Test config") {
		t.Fatalf("config hub = %+v", cfgCard)
	}
	findButton(t, cfgCard, "🧪 Test items")
	findButton(t, cfgCard, "🖥 Backends")
	findButton(t, cfgCard, "🔍 Filter nodes")
	findButton(t, cfgCard, "⏱ Run params")
	noChinese("config hub", cfgCard)

	send("/preset")
	presetCard := e.api.cardAt(t, 200, 0)
	if !strings.Contains(presetCard.Text, "Quick presets") {
		t.Fatalf("preset = %q", presetCard.Text)
	}
	noChinese("preset", presetCard)

	send("/style")
	styleCard := e.api.cardAt(t, 200, 0)
	if !strings.Contains(styleCard.Text, "Report style") {
		t.Fatalf("style = %q", styleCard.Text)
	}
	findButton(t, styleCard, "↕️ Sort order")
	findButton(t, styleCard, "✍️ Title & copy")
	noChinese("style", styleCard)

	e.clickAs(t, &User{ID: 200, LanguageCode: "en"}, styleCard, "↕️ Sort order")
	enSort := e.api.cardAt(t, 200, 0)
	if enSort.ID != styleCard.ID || !strings.Contains(enSort.Text, "<blockquote>") {
		t.Fatalf("en sort sub-view = %+v", enSort)
	}
	noChinese("style sort", enSort)
	e.clickAs(t, &User{ID: 200, LanguageCode: "en"}, enSort, "← Back to style")

	e.clickAs(t, &User{ID: 200, LanguageCode: "en"}, e.api.cardAt(t, 200, 0), "✍️ Title & copy")
	enCopy := e.api.cardAt(t, 200, 0)
	if enCopy.ID != styleCard.ID || !strings.Contains(enCopy.Text, "<blockquote>") {
		t.Fatalf("en text sub-view = %+v", enCopy)
	}
	noChinese("style copy", enCopy)

	send("/preview " + nativeYAML)
	preview := e.api.cardAt(t, 200, 0)
	if !strings.Contains(preview.Text, "Test preview · Personal quota") || !strings.Contains(preview.Text, "Nodes: 4") || !strings.Contains(preview.Text, "Source: Node config") {
		t.Fatalf("preview = %q", preview.Text)
	}
	findButton(t, preview, "🚀 Start test")
	findButton(t, preview, "🧪 Test items")
	findButton(t, preview, "🖥 Backends")
	findButton(t, preview, "🛠 Adjust")
	noChinese("preview", preview)

	// Tap "Adjust" in English and verify the grouped panel is localized.
	e.clickAs(t, &User{ID: 200, LanguageCode: "en"}, preview, "🛠 Adjust")
	more := e.api.cardAt(t, 200, 0)
	if more.ID != preview.ID || !strings.Contains(more.Text, "🛠 Adjust") {
		t.Fatalf("adjust card = %+v", more)
	}
	findButton(t, more, "⚡ Quick presets")
	findButton(t, more, "🔍 Filter nodes")
	findButton(t, more, "📚 Saved rules")
	findButton(t, more, "← Back")
	noChinese("adjust", more)

	e.clickAs(t, &User{ID: 200, LanguageCode: "en"}, more, "← Back")
	preview = e.api.cardAt(t, 200, 0)

	// A callback edits the same card and keeps the language.
	e.clickAs(t, &User{ID: 200, LanguageCode: "en"}, preview, "🖥 Backends")
	backends := e.api.cardAt(t, 200, 0)
	if backends.ID != preview.ID || !strings.Contains(backends.Text, "Backends · 1/1 selected") || !strings.Contains(backends.Text, "online") {
		t.Fatalf("backends card = %+v", backends)
	}
	noChinese("backends", backends)

	// Raw DM input in English renders the concise EN confirmation card and launches on 1 tap.
	send(nativeYAML)
	confirmCard := e.api.cardAt(t, 200, 0)
	if !strings.Contains(confirmCard.Text, "Ready to test") || !strings.Contains(confirmCard.Text, "4 nodes") {
		t.Fatalf("confirm card = %q", confirmCard.Text)
	}
	if confirmCard.ParseMode != "HTML" {
		t.Fatalf("confirm parse_mode = %q, want HTML", confirmCard.ParseMode)
	}
	findButton(t, confirmCard, "🚀 Start test")
	findButton(t, confirmCard, "🛠 Adjust")
	noChinese("confirm", confirmCard)

	e.clickAs(t, &User{ID: 200, LanguageCode: "en"}, confirmCard, "🚀 Start test")
	direct := e.api.cardAt(t, 200, 0)
	if !strings.HasPrefix(direct.Text, "<b>⏳ Queued") {
		t.Fatalf("direct launch = %q", direct.Text)
	}
	if direct.ParseMode != "HTML" {
		t.Fatalf("direct parse_mode = %q, want HTML", direct.ParseMode)
	}
	noChinese("direct", direct)

	send("/help")
	if help := e.api.lastMessage(); !strings.Contains(help, "/tasks") || !strings.Contains(help, "/preset") || !strings.Contains(help, "/style") || hasHan(help) {
		t.Fatalf("help = %q", help)
	}

	send("/test")
	if usage := e.api.lastMessage(); !strings.Contains(usage, "Usage: /test") || hasHan(usage) {
		t.Fatalf("bare /test usage = %q", usage)
	}
}
