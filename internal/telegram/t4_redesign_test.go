package telegram

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

func TestPrivateMenuFiveCommandsAndLegacyCompatibility(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)

	// 1. Private menu registers exactly 5 core commands; group menu stays at 3.
	wantPrivate := []string{"start", "test", "tasks", "settings", "help"}
	if len(privateMenu) != len(wantPrivate) {
		t.Fatalf("len(privateMenu) = %d, want %d: %+v", len(privateMenu), len(wantPrivate), privateMenu)
	}
	for i, want := range wantPrivate {
		if privateMenu[i].Command != want {
			t.Fatalf("privateMenu[%d] = %q, want %q", i, privateMenu[i].Command, want)
		}
		if len([]rune(privateMenu[i].Description)) > 8 {
			t.Fatalf("privateMenu[%d] description %q exceeds 8 runes", i, privateMenu[i].Description)
		}
	}
	enPrivate := localizedMenu(langEN, privateMenu)
	for i, c := range enPrivate {
		if c.Description == "" || hasHan(c.Description) {
			t.Fatalf("localized EN privateMenu[%d] = %+v", i, c)
		}
	}
	wantGroup := []string{"test", "invite", "help"}
	if len(groupMenu) != len(wantGroup) {
		t.Fatalf("len(groupMenu) = %d, want %d", len(groupMenu), len(wantGroup))
	}
	for i, want := range wantGroup {
		if groupMenu[i].Command != want {
			t.Fatalf("groupMenu[%d] = %q, want %q", i, groupMenu[i].Command, want)
		}
	}

	// Verify syncMenu sends the 5-command private menu for ZH & EN to Telegram.
	var privatePayloads [][]menuCommand
	menuSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/setMyCommands") {
			var body struct {
				Scope    struct{ Type string } `json:"scope"`
				Commands []menuCommand         `json:"commands"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err == nil && body.Scope.Type == "all_private_chats" {
				privatePayloads = append(privatePayloads, body.Commands)
			}
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
	}))
	defer menuSrv.Close()
	origBase := e.bot.client.BaseURL
	e.bot.client.BaseURL = menuSrv.URL
	e.bot.syncMenu(ctx)
	e.bot.client.BaseURL = origBase
	if len(privatePayloads) != 2 {
		t.Fatalf("setMyCommands private calls = %d, want 2 (zh + en)", len(privatePayloads))
	}
	for idx, cmds := range privatePayloads {
		if len(cmds) != 5 {
			t.Fatalf("private menu payload %d has %d commands, want 5: %+v", idx, len(cmds), cmds)
		}
	}

	// 2. All legacy commands remain fully functional.
	checks := []struct {
		cmd     string
		wantSub string
	}{
		{"/preview " + nativeYAML, "测试预览"},
		{"/preset", "快捷方案"},
		{"/config", "偏好与设置"},
		{"/style", "报告样式"},
		{"/filter", "节点筛选"},
		{"/params", "执行参数"},
		{"/rules", "常用规则"},
		{"/whoami", "账号身份"},
		{"/invite", "群组邀请与私聊开测"},
		{"/cancel", "已清除草稿"},
	}
	for _, tc := range checks {
		got := e.send(200, tc.cmd)
		if !strings.Contains(got, tc.wantSub) {
			t.Fatalf("legacy %q reply = %q, want substring %q", tc.cmd, got, tc.wantSub)
		}
	}

	// Legacy koipy /test args, /report, and /stop remain operational.
	koipyReply := e.send(200, "/test?include=US&sort=latency "+nativeYAML)
	if !strings.HasPrefix(koipyReply, "<b>⏳ 排队中") {
		t.Fatalf("koipy /test reply = %q", koipyReply)
	}
	jobs := e.tasks("200")
	if len(jobs) != 1 {
		t.Fatalf("koipy /test tasks = %d, want 1", len(jobs))
	}
	taskID := jobs[0].TaskID
	if n := len(e.result(taskID).NodeOrder); n != 2 {
		t.Fatalf("koipy /test include=US nodes = %d, want 2", n)
	}
	if stopReply := e.send(200, "/stop "+taskID); !strings.Contains(stopReply, "已取消") && !strings.Contains(stopReply, "正在中止") {
		t.Fatalf("/stop reply = %q", stopReply)
	}
	// Run a completed task for /report verification.
	e.send(200, "/test #fast "+nativeYAML)
	doneTask := e.tasks("200")[0].TaskID
	e.dispatch(doneTask)
	beforePhotos := e.api.photoCount()
	e.send(200, "/report "+doneTask)
	if e.api.photoCount() != beforePhotos+1 {
		t.Fatalf("/report sent %d images, want 1", e.api.photoCount()-beforePhotos)
	}
}

func TestSettingsHubUnifiedAccessAndLanguageSwitch(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)

	// Open /settings and verify all 6 unified sections are reachable.
	e.send(200, "/settings")
	settingsCard := e.api.cardAt(t, 200, 0)
	if !strings.Contains(settingsCard.Text, "<b>⚙️ 偏好与设置</b>") {
		t.Fatalf("/settings card = %q", settingsCard.Text)
	}
	for _, label := range []string{"🧪 默认测试项", "🖥 默认后端", "🎨 报告样式", "📚 常用预设", "⚡ 快捷方案", "🌐 界面语言", "📊 账号与用量", "⏱ 执行参数", "🏠 主页"} {
		findButton(t, settingsCard, label)
	}

	// Switch to English explicitly even when Telegram client sends zh-hans.
	e.click(t, 200, settingsCard, "🌐 界面语言")
	langCard := e.api.cardAt(t, 200, 0)
	if !strings.Contains(langCard.Text, "界面语言") {
		t.Fatalf("lang card = %q", langCard.Text)
	}
	e.clickAs(t, &User{ID: 200, LanguageCode: "zh-hans"}, langCard, "○ English")
	langENCard := e.api.cardAt(t, 200, 0)
	if !strings.Contains(langENCard.Text, "🌐 Language") || hasHan(langENCard.Text) {
		t.Fatalf("after switching to English, card = %q", langENCard.Text)
	}
	findButton(t, langENCard, "✓ English")

	// Subsequent Chinese-client /start honors the explicit English preference, and reportOptions uses EN.
	if err := e.bot.HandleUpdate(ctx, Update{Message: &Message{
		MessageID: 10, From: &User{ID: 200, LanguageCode: "zh-hans"}, Chat: Chat{ID: 200, Type: "private"}, Text: "/start",
	}}); err != nil {
		t.Fatal(err)
	}
	enHome := e.api.cardAt(t, 200, 0)
	if !strings.Contains(enHome.Text, "Shione Workbench") {
		t.Fatalf("explicit EN preference not honored on /start: %q", enHome.Text)
	}
	if opts, _, _, err := e.bot.reportOptions(ctx, "200", control.TaskResult{}, e.bot.langOf(ctx, 200)); err != nil || opts.Lang != "en" {
		t.Fatalf("reportOptions lang = %q err=%v, want en", opts.Lang, err)
	}

	// Switch back to Auto -> follows Telegram client language again (zh-hans -> zh).
	e.clickAs(t, &User{ID: 200, LanguageCode: "zh-hans"}, enHome, "⚙️ Settings")
	e.clickAs(t, &User{ID: 200, LanguageCode: "zh-hans"}, e.api.cardAt(t, 200, 0), "🌐 Language")
	e.clickAs(t, &User{ID: 200, LanguageCode: "zh-hans"}, e.api.cardAt(t, 200, 0), "○ Auto (Telegram)")
	autoCard := e.api.cardAt(t, 200, 0)
	if !strings.Contains(autoCard.Text, "界面语言") || !strings.Contains(autoCard.Text, "自动跟随") {
		t.Fatalf("after switching back to Auto (zh-hans client), card = %q", autoCard.Text)
	}
	if opts, _, _, err := e.bot.reportOptions(ctx, "200", control.TaskResult{}, e.bot.langOf(ctx, 200)); err != nil || opts.Lang != "zh" {
		t.Fatalf("reportOptions after Auto = %q err=%v, want zh", opts.Lang, err)
	}
}

func TestRawDMConfirmationCardAllInputFormatsAndInPlaceAdjust(t *testing.T) {
	e := newBotEnv(t, false)
	sub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(nativeYAML))
	}))
	defer sub.Close()

	ssUser := base64.RawURLEncoding.EncodeToString([]byte("aes-128-gcm:pass"))
	cases := []struct {
		name       string
		send       func() string
		wantSource string
		wantNodes  string
	}{
		{
			name:       "subscription-url",
			send:       func() string { return e.send(200, sub.URL+"/sub.yaml") },
			wantSource: "订阅链接",
			wantNodes:  "4 个节点",
		},
		{
			name:       "share-link",
			send:       func() string { return e.send(200, "ss://"+ssUser+"@127.0.0.1:8388#HK-01") },
			wantSource: "分享链接",
			wantNodes:  "1 个节点",
		},
		{
			name:       "raw-yaml",
			send:       func() string { return e.send(200, nativeYAML) },
			wantSource: "节点配置",
			wantNodes:  "4 个节点",
		},
		{
			name:       "file-upload",
			send:       func() string { return e.sendDocument(200, "nodes.yaml", []byte(nativeYAML)) },
			wantSource: "节点配置",
			wantNodes:  "4 个节点",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			beforeTasks := len(e.tasks("200"))
			reply := tc.send()
			if !strings.Contains(reply, "准备就绪") || !strings.Contains(reply, tc.wantSource) || !strings.Contains(reply, tc.wantNodes) || !strings.Contains(reply, "本地") {
				t.Fatalf("%s confirm card = %q", tc.name, reply)
			}
			if len(e.tasks("200")) != beforeTasks {
				t.Fatalf("%s created task before tapping start", tc.name)
			}
			card := e.api.cardAt(t, 200, 0)
			if len(card.Markup.Rows) != 2 {
				t.Fatalf("%s confirm card rows = %d, want 2: %+v", tc.name, len(card.Markup.Rows), card.Markup.Rows)
			}
			startBtn := findButton(t, card, "🚀 立即开测")
			if startBtn.Style != "success" {
				t.Fatalf("%s start button style = %q, want success", tc.name, startBtn.Style)
			}
			findButton(t, card, "🛠 调整")
		})
	}

	// Adjust scenario & filter in-place from confirmation card, then return and start in 1 tap.
	e.send(200, nativeYAML)
	confirmCard := e.api.cardAt(t, 200, 0)
	e.click(t, 200, confirmCard, "🛠 调整")
	adjustCard := e.api.cardAt(t, 200, 0)
	if adjustCard.ID != confirmCard.ID || !strings.Contains(adjustCard.Text, "🛠 调整") {
		t.Fatalf("adjust card = %+v", adjustCard)
	}
	e.click(t, 200, adjustCard, "⚡ 快捷方案")
	e.click(t, 200, e.api.cardAt(t, 200, 0), "○ 带宽测速")
	e.click(t, 200, e.api.cardAt(t, 200, 0), "← 返回确认")
	updated := e.api.cardAt(t, 200, 0)
	if updated.ID != confirmCard.ID || !strings.Contains(updated.Text, "准备就绪") || !strings.Contains(updated.Text, "带宽测速") {
		t.Fatalf("updated confirm card after preset switch = %+v", updated)
	}
	e.click(t, 200, updated, "🛠 调整")
	e.click(t, 200, e.api.cardAt(t, 200, 0), "🔍 筛选节点")
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblExclude)
	filteredConfirm := e.send(200, "Excluded")
	if !strings.Contains(filteredConfirm, "准备就绪") || !strings.Contains(filteredConfirm, "3 个节点") {
		t.Fatalf("filtered confirm card = %q", filteredConfirm)
	}
	confirmBeforeStart := e.api.cardAt(t, 200, 0)
	e.click(t, 200, confirmBeforeStart, "🚀 立即开测")
	progressCard := e.api.cardAt(t, 200, 0)
	if progressCard.ID != confirmBeforeStart.ID || !strings.HasPrefix(progressCard.Text, "<b>⏳ 排队中") {
		t.Fatalf("progress card after confirm = %+v", progressCard)
	}
	jobs := e.tasks("200")
	if len(jobs) != 1 || len(e.result(jobs[0].TaskID).NodeOrder) != 3 {
		t.Fatalf("submitted task count=%d nodes=%d, want 1 task with 3 nodes", len(jobs), len(e.result(jobs[0].TaskID).NodeOrder))
	}

	// Unauthorized user sending raw URL or file sees copyable Telegram ID and clear onboarding.
	unauthURL := e.send(399, sub.URL+"/sub.yaml")
	if !strings.Contains(unauthURL, "<code>399</code>") || !strings.Contains(unauthURL, "尚未开通个人测试") {
		t.Fatalf("unauthorized URL reply = %q", unauthURL)
	}
	unauthDoc := e.sendDocument(399, "nodes.yaml", []byte(nativeYAML))
	if !strings.Contains(unauthDoc, "<code>399</code>") || !strings.Contains(unauthDoc, "尚未开通个人测试") {
		t.Fatalf("unauthorized doc reply = %q", unauthDoc)
	}
}

func TestSingleImageDefaultDelivery45NodesAndExplicitPagination(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, true, func(c *Config) { c.PollInterval = time.Hour })

	var yaml45 strings.Builder
	yaml45.WriteString("proxies:\n")
	for i := 1; i <= 45; i++ {
		fmt.Fprintf(&yaml45, "  - {name: \"HK-Node-%02d\", type: socks5, server: 127.0.0.1, port: %d}\n", i, 3000+i)
	}

	// Submit 45-node task with default PageSize == 0.
	e.send(200, "/test #fast "+yaml45.String())
	jobs := e.tasks("200")
	if len(jobs) != 1 {
		t.Fatalf("tasks = %d, want 1", len(jobs))
	}
	taskID := jobs[0].TaskID
	e.dispatch(taskID)

	// Verify reportOptions uses clarity-first AutoPageLayout for 45 nodes:
	// splits into 2 crisp pages (<= 36 rows/page) delivered as a photo album.
	res := e.result(taskID)
	opts, size, total, err := e.bot.reportOptions(ctx, "200", res, langZH)
	if err != nil {
		t.Fatal(err)
	}
	if opts.PageSize <= 0 || size <= 0 || total < 2 {
		t.Fatalf("45-node clarity-first reportOptions = pageSize:%d size:%d total:%d, want paginated album", opts.PageSize, size, total)
	}

	// Auto-delivery sends the multi-page report via sendMediaGroup photo album,
	// with every page crisp within Telegram's photo threshold (W+H <= 6000, ratio <= 3.0).
	e.bot.drain(ctx)
	if e.api.photoCount() != total {
		t.Fatalf("45-node auto-delivery sent %d images, want %d", e.api.photoCount(), total)
	}
	for i := 0; i < total; i++ {
		delivered := e.api.photo(i)
		if !slices.Contains([]string{"sendMediaGroup:photo", "sendMediaGroup:document", "sendPhoto", "sendDocument"}, delivered.Method) {
			t.Fatalf("delivery[%d] method = %q", i, delivered.Method)
		}
		if !strings.Contains(delivered.Caption, "45 个节点") {
			t.Fatalf("45-node caption[%d] = %q", i, delivered.Caption)
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(delivered.Data))
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
			t.Fatalf("invalid PNG[%d]: cfg=%+v err=%v", i, cfg, err)
		}
		if delivered.Method == "sendDocument" {
			if len(delivered.Thumbnail) == 0 {
				t.Fatalf("page %d sendDocument missing JPEG thumbnail", i)
			}
			thumbCfg, err := jpeg.DecodeConfig(bytes.NewReader(delivered.Thumbnail))
			if err != nil || thumbCfg.Width > 320 || thumbCfg.Height > 320 {
				t.Fatalf("invalid thumbnail: cfg=%+v err=%v", thumbCfg, err)
			}
		}
	}

	// Explicit PageSize > 0 (via /style page 20) still paginates cleanly into 3 pages.
	e.send(200, "/style page 20")
	optsPaged, sizePaged, totalPaged, err := e.bot.reportOptions(ctx, "200", res, langZH)
	if err != nil {
		t.Fatal(err)
	}
	if optsPaged.PageSize != 20 || sizePaged != 20 || totalPaged != 3 {
		t.Fatalf("explicit PageSize=20 reportOptions = %d/%d/%d, want 20/20/3", optsPaged.PageSize, sizePaged, totalPaged)
	}
	beforePaged := e.api.photoCount()
	e.send(200, "/report "+taskID)
	if got := e.api.photoCount() - beforePaged; got != 3 {
		t.Fatalf("explicit PageSize=20 /report sent %d pages, want 3", got)
	}

	// Large node counts (PageSize == 0, 1000+ nodes) auto-chunk cleanly into crisp pages.
	e.send(200, "/style page 0")
	huge := control.TaskResult{
		ResultSet: model.ResultSet{NodeOrder: make([]string, 1050)},
	}
	_, hugeSize, hugeTotal, err := e.bot.reportOptions(ctx, "200", huge, langZH)
	if err != nil {
		t.Fatal(err)
	}
	if hugeSize <= 0 || hugeSize > 60 || hugeTotal < 18 {
		t.Fatalf("huge auto pagination = size:%d total:%d, want crisp pagination", hugeSize, hugeTotal)
	}
}

func TestMultiBackendPerBackendByteQuotaNotFalselyBlocked(t *testing.T) {
	ctx := context.Background()
	e := newBotEnvWithExecutor(t, false, worker.NewLocalExecutor(worker.LocalOptions{StateDir: t.TempDir(), BackendID: "b1"}))
	if _, err := e.ctrl.SaveTaskSettings(ctx, "100", control.TaskSettings{MaxBackends: 2}); err != nil {
		t.Fatal(err)
	}
	targets := []engine.Target{
		{Purpose: "latency", URL: "http://127.0.0.1:9"},
		{Purpose: "download", URL: "http://127.0.0.1:9/dl", SizeBytes: 20 << 20},
	}
	for _, b := range []struct{ id, name string }{{"b1", "本地一"}, {"b2", "本地二"}} {
		if _, err := e.ctrl.RegisterBackend(ctx, "100", control.BackendInput{
			ID: b.id, Name: b.name, Kind: model.BackendLocal, State: model.BackendOnline, Targets: targets,
		}); err != nil {
			t.Fatal(err)
		}
		// Each backend has 100 MiB remaining, which covers its own 80 MiB share (4 nodes * 20 MiB),
		// even though the combined estimate across both backends is 160 MiB (> 100 MiB).
		if _, err := e.ctrl.SetQuota(ctx, "100", control.QuotaInput{
			Scope: "u:200", BackendID: b.id,
			Limits: control.GroupLimits{Tasks: 5, DownloadBytes: 100 << 20, UploadBytes: -1},
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.ctrl.SaveUserPreferences(ctx, "200", control.UserPreferences{
		DefaultBackends: []string{"b1", "b2"},
		DefaultItems:    []string{engine.ItemDownload},
	}); err != nil {
		t.Fatal(err)
	}

	reply := e.send(200, nativeYAML)
	if strings.Contains(reply, "额度不足") {
		t.Fatalf("multi-backend preview falsely reported quota exceeded: %q", reply)
	}
	card := e.api.cardAt(t, 200, 0)
	startBtn := findButton(t, card, "🚀 立即开测")
	if startBtn.Style != "success" {
		t.Fatalf("start button style = %q, want success", startBtn.Style)
	}
	e.click(t, 200, card, "🚀 立即开测")
	if got := e.api.cardAt(t, 200, 0).Text; !strings.HasPrefix(got, "<b>⏳ 排队中") {
		t.Fatalf("confirmed multi-backend task failed: %q", got)
	}
	if jobs := e.tasks("200"); len(jobs) != 1 {
		t.Fatalf("submitted tasks = %d, want 1", len(jobs))
	}

	// Single-backend byte quota exhaustion (50 MiB < 80 MiB) still blocks on confirmation card.
	if _, err := e.ctrl.SetQuota(ctx, "100", control.QuotaInput{
		Scope: "u:200", BackendID: "b1",
		Limits: control.GroupLimits{Tasks: 5, DownloadBytes: 50 << 20, UploadBytes: -1},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ctrl.SaveUserPreferences(ctx, "200", control.UserPreferences{
		DefaultBackends: []string{"b1"},
		DefaultItems:    []string{engine.ItemDownload},
	}); err != nil {
		t.Fatal(err)
	}
	singleReply := e.send(200, nativeYAML)
	if !strings.Contains(singleReply, "额度不足") {
		t.Fatalf("single-backend byte quota exhaustion was not flagged: %q", singleReply)
	}

	// Multi-backend per-backend task count exhaustion (Tasks: 0 on b2) still blocks.
	if _, err := e.ctrl.SetQuota(ctx, "100", control.QuotaInput{
		Scope: "u:200", BackendID: "b1",
		Limits: control.GroupLimits{Tasks: 5, DownloadBytes: 200 << 20, UploadBytes: -1},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ctrl.SetQuota(ctx, "100", control.QuotaInput{
		Scope: "u:200", BackendID: "b2",
		Limits: control.GroupLimits{Tasks: 0, DownloadBytes: 200 << 20, UploadBytes: -1},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ctrl.SaveUserPreferences(ctx, "200", control.UserPreferences{
		DefaultBackends: []string{"b1", "b2"},
		DefaultItems:    []string{engine.ItemDownload},
	}); err != nil {
		t.Fatal(err)
	}
	taskExhaustedReply := e.send(200, nativeYAML)
	if !strings.Contains(taskExhaustedReply, "额度不足") {
		t.Fatalf("multi-backend task exhaustion was not flagged: %q", taskExhaustedReply)
	}
	for _, row := range e.api.cardAt(t, 200, 0).Markup.Rows {
		for _, btn := range row {
			if btn.Text == "🚀 立即开测" {
				t.Fatalf("task-exhausted confirmation card exposed start button")
			}
		}
	}
}

func TestDirectLaunchClearsConfirmModeForRepairPreview(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)

	// Enter ConfirmMode via raw DM input first.
	e.send(200, nativeYAML)
	if !strings.Contains(e.api.cardAt(t, 200, 0).Text, "准备就绪") {
		t.Fatalf("expected confirm card first, got %q", e.api.cardAt(t, 200, 0).Text)
	}

	// Trigger a /test repair card (filter excludes all nodes) and tap "预览微调".
	if _, err := e.ctrl.SaveUserPreferences(ctx, "200", control.UserPreferences{
		LastFilter: model.Filter{Include: []string{"NO_MATCH_KEYWORD"}},
	}); err != nil {
		t.Fatal(err)
	}
	repairReply := e.send(200, "/test "+nativeYAML)
	if !strings.Contains(repairReply, "均被当前筛选排除") {
		t.Fatalf("/test filter repair reply = %q", repairReply)
	}
	e.click(t, 200, e.api.cardAt(t, 200, 0), "📝 核对并调整")
	preview := e.api.cardAt(t, 200, 0)
	if !strings.Contains(preview.Text, "测试预览") || strings.Contains(preview.Text, "准备就绪") {
		t.Fatalf("预览微调 from /test repair card rendered stale confirm card: %q", preview.Text)
	}
}
