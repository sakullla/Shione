package telegram

import (
	"bytes"
	"context"
	"fmt"
	"image/png"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

func TestPrivateDirectLaunchAndTwoXHiDPIDelivery(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, true, func(c *Config) { c.PollInterval = time.Hour })

	// Sending YAML directly launches immediately with 1 live progress card.
	reply := e.send(200, nativeYAML)
	if !strings.HasPrefix(reply, "<b>⏳ 排队中 · 0%</b>") || !strings.Contains(reply, "节点 4") {
		t.Fatalf("direct launch reply = %q", reply)
	}
	jobs := e.tasks("200")
	if len(jobs) != 1 {
		t.Fatalf("tasks = %d, want 1", len(jobs))
	}
	e.dispatch(jobs[0].TaskID)
	e.bot.drain(ctx)

	if e.api.photoCount() != 1 {
		t.Fatalf("photos = %d, want 1", e.api.photoCount())
	}
	photo := e.api.photo(0)
	if photo.Method != "sendPhoto" {
		t.Fatalf("2x compact report method = %q, want sendPhoto", photo.Method)
	}
	img2x, err := png.Decode(bytes.NewReader(photo.Data))
	if err != nil {
		t.Fatalf("decode 2x PNG: %v", err)
	}
	if img2x.Bounds().Dx() < 1200 {
		t.Fatalf("expected 2x HiDPI PNG width >= 1200, got %d", img2x.Bounds().Dx())
	}

	// Switch to 1x via /style and verify 1x report is half the pixel width.
	e.send(200, "/style 1x")
	if err := e.bot.DeliverReport(ctx, "200", 200, jobs[0].TaskID); err != nil {
		t.Fatalf("1x report delivery: %v", err)
	}
	img1x, err := png.Decode(bytes.NewReader(e.api.photo(1).Data))
	if err != nil {
		t.Fatalf("decode 1x PNG: %v", err)
	}
	if img2x.Bounds().Dx() < img1x.Bounds().Dx()*3/2 {
		t.Fatalf("2x width %d is not scaled above 1x width %d", img2x.Bounds().Dx(), img1x.Bounds().Dx())
	}

	// /test #fast launches directly with the fast quick preset.
	fastReply := e.send(200, "/test #fast "+nativeYAML)
	if !strings.HasPrefix(fastReply, "<b>⏳ 排队中") {
		t.Fatalf("/test #fast reply = %q", fastReply)
	}
	jobs = e.tasks("200")
	if len(jobs) != 2 {
		t.Fatalf("tasks after /test #fast = %d, want 2", len(jobs))
	}
	fastRes := e.result(jobs[0].TaskID)
	if strings.Contains(strings.Join(fastRes.SelectedItems, ","), engine.ItemDownload) {
		t.Fatalf("/test #fast included download item: %v", fastRes.SelectedItems)
	}
	if fastRes.SortBy != model.SortLatencyAsc {
		t.Fatalf("/test #fast sort_by = %q, want %q", fastRes.SortBy, model.SortLatencyAsc)
	}

	// /test #<saved_rule_name> launches directly with that saved rule.
	rule, err := e.ctrl.SaveRule(ctx, "200", control.RuleInput{
		Name:     "仅延迟",
		Filter:   model.Filter{Exclude: []string{"Excluded"}},
		Items:    []string{engine.ItemTCPPing},
		Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	ruleReply := e.send(200, "/test #"+rule.Name+" "+nativeYAML)
	if !strings.HasPrefix(ruleReply, "<b>⏳ 排队中") {
		t.Fatalf("/test #rule reply = %q", ruleReply)
	}
	jobs = e.tasks("200")
	if len(jobs) != 3 {
		t.Fatalf("tasks after /test #rule = %d, want 3", len(jobs))
	}
	ruleRes := e.result(jobs[0].TaskID)
	if len(ruleRes.NodeOrder) != 3 || strings.Join(ruleRes.SelectedItems, ",") != engine.ItemTCPPing {
		t.Fatalf("rule task nodes=%d items=%v", len(ruleRes.NodeOrder), ruleRes.SelectedItems)
	}

	// Unknown preset name is rejected cleanly without creating a task.
	badPreset := e.send(200, "/test #no_such_preset "+nativeYAML)
	if !strings.Contains(badPreset, "未找到方案") {
		t.Fatalf("unknown preset reply = %q", badPreset)
	}
	if len(e.tasks("200")) != 3 {
		t.Fatalf("unknown preset created a task")
	}
}

func TestDirectLaunchRepairCardsAndOneTapFixes(t *testing.T) {
	ctx := context.Background()

	// 1. All-unavailable items -> concise repair card + 1-tap "剔除不可用项并开测";
	// partially unavailable items degrade cleanly without blocking.
	t.Run("unavailable-items", func(t *testing.T) {
		e := newBotEnv(t, false)
		if _, err := e.ctrl.SaveUserPreferences(ctx, "200", control.UserPreferences{
			LastItems: []string{engine.ServiceNetflix},
		}); err != nil {
			t.Fatal(err)
		}
		reply := e.send(200, nativeYAML)
		if !strings.Contains(reply, "不可用") || !strings.Contains(reply, "Netflix") || strings.Contains(reply, engine.ServiceNetflix) {
			t.Fatalf("unavailable repair card = %q", reply)
		}
		if len(e.tasks("200")) != 0 {
			t.Fatal("blocked launch created a task")
		}
		card := e.api.cardAt(t, 200, 0)
		if btn := findButton(t, card, lblDropUnavailable); btn.Style != "success" {
			t.Fatalf("fix button style = %q, want success", btn.Style)
		}
		e.click(t, 200, card, lblDropUnavailable)
		if got := e.api.cardAt(t, 200, 0).Text; !strings.HasPrefix(got, "<b>⏳ 排队中") {
			t.Fatalf("after 1-tap fix = %q", got)
		}
		jobs := e.tasks("200")
		if len(jobs) != 1 || !slices.Contains(e.result(jobs[0].TaskID).SelectedItems, engine.ItemTCPPing) || slices.Contains(e.result(jobs[0].TaskID).SelectedItems, engine.ServiceNetflix) {
			t.Fatalf("tasks after drop-unavailable = %+v", jobs)
		}
	})

	// 2. All backends offline -> concise repair card naming offline backend.
	t.Run("all-offline", func(t *testing.T) {
		e := newBotEnv(t, false)
		if _, err := e.ctrl.Heartbeat(ctx, "100", "b1", model.BackendOffline, nil); err != nil {
			t.Fatal(err)
		}
		reply := e.send(200, nativeYAML)
		if !strings.Contains(reply, "离线") && !strings.Contains(reply, "在线后端") {
			t.Fatalf("offline repair card = %q", reply)
		}
		if len(e.tasks("200")) != 0 {
			t.Fatal("offline launch created a task")
		}
		findButton(t, e.api.cardAt(t, 200, 0), "🖥 切换后端")
	})

	// 3. Quota exceeded -> concise repair card with recovery buttons, 0 tasks created.
	t.Run("quota-exceeded", func(t *testing.T) {
		e := newBotEnv(t, false)
		if _, err := e.ctrl.SetQuota(ctx, "100", control.QuotaInput{
			Scope: "u:200", BackendID: "b1",
			Limits: control.GroupLimits{Tasks: 0, UploadBytes: -1, DownloadBytes: -1},
		}); err != nil {
			t.Fatal(err)
		}
		reply := e.send(200, nativeYAML)
		if !strings.Contains(reply, "额度不足") {
			t.Fatalf("quota repair card = %q", reply)
		}
		if len(e.tasks("200")) != 0 {
			t.Fatal("quota-blocked launch created a task")
		}
		findButton(t, e.api.cardAt(t, 200, 0), lblSwitchBackend)
		findButton(t, e.api.cardAt(t, 200, 0), lblReview)
	})

	// 4. Concurrency limit exceeded -> repair card + 1-tap "恢复默认参数并开测".
	t.Run("concurrency-limit", func(t *testing.T) {
		e := newBotEnv(t, false)
		if _, err := e.ctrl.RegisterBackend(ctx, "100", control.BackendInput{
			ID: "b1", Name: "本地", Kind: model.BackendLocal, State: model.BackendOnline,
			MaxConcurrentNodes: 2,
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.ctrl.SaveUserPreferences(ctx, "200", control.UserPreferences{
			LastParams: control.Params{Concurrency: 10},
		}); err != nil {
			t.Fatal(err)
		}
		reply := e.send(200, nativeYAML)
		if !strings.Contains(reply, "并发数 10") || !strings.Contains(reply, "上限 2") {
			t.Fatalf("concurrency repair card = %q", reply)
		}
		if len(e.tasks("200")) != 0 {
			t.Fatal("over-concurrency launch created a task")
		}
		e.click(t, 200, e.api.cardAt(t, 200, 0), lblResetParamsRun)
		if got := e.api.cardAt(t, 200, 0).Text; !strings.HasPrefix(got, "<b>⏳ 排队中") {
			t.Fatalf("after param reset = %q", got)
		}
		if len(e.tasks("200")) != 1 {
			t.Fatalf("tasks after param reset = %d, want 1", len(e.tasks("200")))
		}
	})
}

func TestPresetAndStyleCommandsSyncWithWebPreferences(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)

	// /preset card toggles quick preset and persists to shared UserPreferences.
	e.send(200, "/preset")
	card := e.api.cardAt(t, 200, 0)
	if !strings.Contains(card.Text, "默认测试方案") {
		t.Fatalf("preset card = %q", card.Text)
	}
	e.click(t, 200, card, "○ 带宽测速")
	prefs, err := e.ctrl.GetUserPreferences(ctx, "200")
	if err != nil {
		t.Fatal(err)
	}
	if prefs.LastParams.SortBy != model.SortDownloadDesc || len(prefs.DefaultItems) == 0 {
		t.Fatalf("prefs after quick preset = %+v", prefs)
	}

	// Save a rule and set it as default via /preset card.
	rule, err := e.ctrl.SaveRule(ctx, "200", control.RuleInput{
		Name:     "我的默认",
		Filter:   model.Filter{Include: []string{"JP"}},
		Items:    []string{engine.ItemTCPPing},
		Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	e.send(200, "/preset")
	e.click(t, 200, e.api.cardAt(t, 200, 0), "☆ 我的默认")
	prefs, err = e.ctrl.GetUserPreferences(ctx, "200")
	if err != nil || prefs.DefaultRuleID != rule.ID {
		t.Fatalf("default rule not saved in prefs: %+v err=%v", prefs, err)
	}
	// Next raw YAML launches directly using the default rule (only JP Node).
	e.send(200, nativeYAML)
	jobs := e.tasks("200")
	if len(jobs) != 1 {
		t.Fatalf("tasks = %d, want 1", len(jobs))
	}
	res := e.result(jobs[0].TaskID)
	if len(res.NodeOrder) != 1 || res.NodeNames[res.NodeOrder[0]] != "JP Node" {
		t.Fatalf("default rule was not applied: nodes=%v", res.NodeNames)
	}

	// /style toggles theme (dark/light), scale (2x/1x), sort, and mask_ip and syncs with Web.
	e.send(200, "/style")
	styleCard := e.api.cardAt(t, 200, 0)
	e.click(t, 200, styleCard, "🌓 主题：浅色")
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblStyleSort)
	e.click(t, 200, e.api.cardAt(t, 200, 0), "○ 解锁数降序")
	prefs, err = e.ctrl.GetUserPreferences(ctx, "200")
	if err != nil {
		t.Fatal(err)
	}
	if prefs.ReportPrefs.Theme != model.ReportThemeDark || prefs.ReportPrefs.SortBy != model.SortUnlocksDesc {
		t.Fatalf("style prefs = %+v", prefs.ReportPrefs)
	}

	// Render report in dark theme and verify top-left background pixel is dark.
	e.dispatch(jobs[0].TaskID)
	if err := e.bot.DeliverReport(ctx, "200", 200, jobs[0].TaskID); err != nil {
		t.Fatal(err)
	}
	darkImg, err := png.Decode(bytes.NewReader(e.api.photo(0).Data))
	if err != nil {
		t.Fatal(err)
	}
	// Sample paper background outside the top accent bar.
	dr, dg, db, _ := darkImg.At(2, 20).RGBA()

	// Web changes theme back to light -> Telegram picks it up immediately.
	prefs.ReportPrefs.Theme = model.ReportThemeLight
	if _, err := e.ctrl.SaveUserPreferences(ctx, "200", prefs); err != nil {
		t.Fatal(err)
	}
	if err := e.bot.DeliverReport(ctx, "200", 200, jobs[0].TaskID); err != nil {
		t.Fatal(err)
	}
	lightImg, err := png.Decode(bytes.NewReader(e.api.photo(1).Data))
	if err != nil {
		t.Fatal(err)
	}
	lr, lg, lb, _ := lightImg.At(2, 20).RGBA()
	if (dr+dg+db) >= (lr+lg+lb) {
		t.Fatalf("dark theme pixel (%d,%d,%d) was not darker than light theme (%d,%d,%d)", dr, dg, db, lr, lg, lb)
	}
}

func TestUpgradedFilterAndParamsCommands(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)

	// Invalid regex is rejected without corrupting saved filter.
	badRe := e.send(200, "/filter regex [unclosed")
	if !strings.Contains(badRe, "正则无效") {
		t.Fatalf("invalid regex reply = %q", badRe)
	}

	// Regex + protocol filter persists to shared preferences and filters direct launch.
	e.send(200, "/filter regex ^US")
	e.send(200, "/filter proto socks5")
	prefs, err := e.ctrl.GetUserPreferences(ctx, "200")
	if err != nil {
		t.Fatal(err)
	}
	if prefs.LastFilter.IncludeRegex != "^US" || strings.Join(prefs.LastFilter.Protocols, ",") != "socks5" {
		t.Fatalf("filter prefs = %+v", prefs.LastFilter)
	}

	e.send(200, nativeYAML)
	jobs := e.tasks("200")
	if len(jobs) != 1 {
		t.Fatalf("tasks = %d, want 1", len(jobs))
	}
	if n := len(e.result(jobs[0].TaskID).NodeOrder); n != 2 {
		t.Fatalf("regex+proto filtered nodes = %d, want 2 US socks5 nodes", n)
	}

	// Protocol toggle card works in place.
	e.send(200, "/filter")
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblFilterProto)
	protoCard := e.api.cardAt(t, 200, 0)
	findButton(t, protoCard, "✓ socks5")
	e.click(t, 200, protoCard, "○ vmess")
	findButton(t, e.api.cardAt(t, 200, 0), "✓ vmess")
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblAllProtocols)
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblDone)

	// Upgraded /params supports concurrency & sort and enforces backend concurrency cap.
	if _, err := e.ctrl.RegisterBackend(ctx, "100", control.BackendInput{
		ID: "b1", Name: "本地", Kind: model.BackendLocal, State: model.BackendOnline,
		MaxConcurrentNodes: 4,
	}); err != nil {
		t.Fatal(err)
	}
	if reply := e.send(200, "/params concurrency=10"); !strings.Contains(reply, "并发数 10") || !strings.Contains(reply, "上限 4") {
		t.Fatalf("over-cap concurrency reply = %q", reply)
	}
	if reply := e.send(200, "/params concurrency=3 sort=download_desc timeout=30 single=8"); !strings.Contains(reply, "并发　3") || !strings.Contains(reply, "下载降序") {
		t.Fatalf("valid /params reply = %q", reply)
	}
	prefs, err = e.ctrl.GetUserPreferences(ctx, "200")
	if err != nil {
		t.Fatal(err)
	}
	if prefs.LastParams.Concurrency != 3 || prefs.LastParams.SortBy != model.SortDownloadDesc {
		t.Fatalf("params prefs = %+v", prefs.LastParams)
	}
}

func TestCategoryGroupedItemPickerAndCustomProbes(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)

	// Configure streaming targets and one custom HTTP probe.
	if _, err := e.ctrl.RegisterBackend(ctx, "100", control.BackendInput{
		ID: "b1", Name: "本地", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{
			{Purpose: "latency", URL: "http://127.0.0.1:9"},
			{Purpose: "download", URL: "http://127.0.0.1:9/file", SizeBytes: 1024},
			{Purpose: "service", ItemID: engine.ServiceNetflix, URL: "https://www.netflix.com/title/81280792"},
			{Purpose: "service", ItemID: engine.ServiceYouTube, URL: "https://www.youtube.com/premium"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ctrl.SaveCustomProbes(ctx, "100", []model.CustomProbe{
		{
			ID:      "my_stream",
			Name:    "MyStream Custom",
			Enabled: true,
			URL:     "https://example.com/check",
			Method:  "GET",
			Full:    model.ProbeMatch{StatusCodes: []int{200}},
		},
	}); err != nil {
		t.Fatal(err)
	}

	e.send(200, "/preview "+nativeYAML)
	e.click(t, 200, e.api.cardAt(t, 200, 0), "🧪 检测项目")
	overview := e.api.cardAt(t, 200, 0)
	if !strings.Contains(overview.Text, "🟠 流媒体与 AI") || !strings.Contains(overview.Text, "🧩 自定义服务") {
		t.Fatalf("category overview missing service/custom categories:\n%s", overview.Text)
	}
	findButton(t, overview, "🟠 流媒体与 AI 2/2")
	findButton(t, overview, "🧩 自定义服务 1/1")

	// Toggle entire "流媒体与 AI" category off in 1 click.
	var streamToggleBtn button
	for _, row := range overview.Markup.Rows {
		if len(row) == 2 && strings.HasPrefix(row[0].Text, "🟠 流媒体与 AI") {
			streamToggleBtn = row[1]
		}
	}
	if streamToggleBtn.Text != lblCategoryOff {
		t.Fatalf("expected 整类关 for Streaming & AI, got %+v", streamToggleBtn)
	}
	if err := e.bot.HandleUpdate(ctx, Update{CallbackQuery: &CallbackQuery{
		ID: "cb", From: &User{ID: 200},
		Message: &Message{MessageID: overview.ID, Chat: Chat{ID: 200}},
		Data:    streamToggleBtn.Data,
	}}); err != nil {
		t.Fatal(err)
	}
	overview = e.api.cardAt(t, 200, 0)
	findButton(t, overview, "🟠 流媒体与 AI 0/2")

	// Open "🧩 自定义服务" category and verify custom probe is listed and selectable.
	e.click(t, 200, overview, "🧩 自定义服务 1/1")
	customCard := e.api.cardAt(t, 200, 0)
	findButton(t, customCard, "✓ MyStream Custom")
	e.click(t, 200, customCard, lblDone)
	e.click(t, 200, e.api.cardAt(t, 200, 0), "🚀 立即开测")

	jobs := e.tasks("200")
	if len(jobs) != 1 {
		t.Fatalf("tasks = %d, want 1", len(jobs))
	}
	selected := strings.Join(e.result(jobs[0].TaskID).SelectedItems, ",")
	if !strings.Contains(selected, "service.custom.my_stream") {
		t.Fatalf("custom probe missing from submitted task: %s", selected)
	}
	if strings.Contains(selected, engine.ServiceNetflix) {
		t.Fatalf("toggled-off streaming category still submitted: %s", selected)
	}
}

func TestGroupTopicDirectLaunchRefreshRetestAndSmartPagination(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, true, func(c *Config) { c.PollInterval = time.Hour })
	// Allocate a group with unlimited byte quota so direct launch runs in 1 step.
	if _, err := e.ctrl.AllocateGroup(ctx, "100", control.GroupAllocation{
		ID: "-10001", Name: "直测群", Enabled: true, Backends: []string{"b1"},
		Limits: control.GroupLimits{Tasks: 20, UploadBytes: -1, DownloadBytes: -1},
	}); err != nil {
		t.Fatal(err)
	}

	group := Chat{ID: -10001, Type: "supergroup"}
	msg := &Message{
		From: &User{ID: 200}, Chat: group, ThreadID: 91, MessageID: 501,
		Text:    "/test@TestBot #fast",
		ReplyTo: &Message{From: &User{ID: 200}, Chat: group, ThreadID: 91, MessageID: 500, Text: nativeYAML},
	}
	if err := e.bot.HandleUpdate(ctx, Update{Message: msg}); err != nil {
		t.Fatal(err)
	}

	// Launched directly in 1 step: topic card is already showing live progress (no quota picker or DM confirmation link!).
	topicCard := e.api.cardAt(t, -10001, 91)
	if !strings.HasPrefix(topicCard.Text, "<b>⏳ 排队中") {
		t.Fatalf("expected immediate group progress card, got %q", topicCard.Text)
	}
	if strings.Contains(topicCard.Text, "US Node") {
		t.Fatalf("topic card leaked node names: %q", topicCard.Text)
	}
	findButton(t, topicCard, "🔄 刷新")
	findButton(t, topicCard, "⏹ 中止")

	// Source messages are queued and deleted asynchronously.
	e.bot.cleanGroupSources(ctx)
	e.api.mu.Lock()
	deletedCount := len(e.api.deleted)
	e.api.mu.Unlock()
	if deletedCount != 2 {
		t.Fatalf("deleted messages = %d, want 2 (command + source)", deletedCount)
	}

	// Refresh button works in place.
	e.click(t, 200, topicCard, "🔄 刷新")

	jobs, err := e.ctrl.ScopedTasks(ctx, "200", "-10001")
	if err != nil || len(jobs) != 1 {
		t.Fatalf("group tasks = %v err=%v", jobs, err)
	}
	e.dispatch(jobs[0].TaskID)
	e.bot.drain(ctx)

	doneCard := e.api.cardAt(t, -10001, 91)
	if !strings.HasPrefix(doneCard.Text, "<b>✅ 已完成") {
		t.Fatalf("terminal topic card = %q", doneCard.Text)
	}
	findButton(t, doneCard, lblReportDM)
	findButton(t, doneCard, "🔁 复测")
	if e.api.photoCount() != 1 || e.api.photo(0).ChatID != -10001 || e.api.photo(0).ThreadID != 91 {
		t.Fatalf("group 2x report delivery mismatch: count=%d", e.api.photoCount())
	}

	// Group retest button starts a second task directly in the same topic.
	e.click(t, 200, doneCard, "🔁 复测")
	jobs, err = e.ctrl.ScopedTasks(ctx, "200", "-10001")
	if err != nil || len(jobs) != 2 {
		t.Fatalf("group tasks after retest = %d, want 2", len(jobs))
	}

	// Departed member is denied report retrieval on the old topic card.
	e.api.mu.Lock()
	e.api.nonMember = map[int64]bool{200: true}
	e.api.mu.Unlock()
	beforePhotos := e.api.photoCount()
	e.click(t, 200, doneCard, lblReportDM)
	if e.api.photoCount() != beforePhotos {
		t.Fatal("departed member received private report from group card")
	}
	e.api.mu.Lock()
	e.api.nonMember = nil
	e.api.mu.Unlock()

	// Personal quota chosen in group when group backends are empty launches without leaking to group.
	g2, _ := e.ctrl.Group(ctx, "-10001")
	g2.Policy.Backends = nil
	if _, err := e.ctrl.ConfigureGroup(ctx, "100", g2.ID, g2.Policy); err != nil {
		t.Fatal(err)
	}
	msgPersonal := &Message{
		From: &User{ID: 200}, Chat: group, ThreadID: 92, MessageID: 505,
		Text:    "/test@TestBot",
		ReplyTo: &Message{From: &User{ID: 200}, Chat: group, ThreadID: 92, MessageID: 504, Text: nativeYAML},
	}
	if err := e.bot.HandleUpdate(ctx, Update{Message: msgPersonal}); err != nil {
		t.Fatal(err)
	}
	pTopicCard := e.api.cardAt(t, -10001, 92)
	if !strings.Contains(pTopicCard.Text, "已用个人额度开始测试") || strings.Contains(pTopicCard.Text, "US Node") {
		t.Fatalf("personal-in-group topic card = %q", pTopicCard.Text)
	}
	if dmCard := e.api.cardAt(t, 200, 0); !strings.HasPrefix(dmCard.Text, "<b>⏳ 排队中") {
		t.Fatalf("DM progress card = %q", dmCard.Text)
	}

	// Default PageSize=0 merges 30-node subscription into 1 single PNG report.
	var largeYAML strings.Builder
	largeYAML.WriteString("proxies:\n")
	for i := 1; i <= 30; i++ {
		fmt.Fprintf(&largeYAML, "  - {name: \"Node-%02d\", type: socks5, server: 127.0.0.1, port: %d}\n", i, 2000+i)
	}
	e.send(200, "/test #fast "+largeYAML.String())
	personalJobs := e.tasks("200")
	largeTask := personalJobs[0].TaskID
	e.dispatch(largeTask)
	beforeLarge := e.api.photoCount()
	e.bot.drain(ctx)
	sentPages := e.api.photoCount() - beforeLarge
	if sentPages != 1 {
		t.Fatalf("30-node subscription with default PageSize=0 sent %d pages, want 1 merged report", sentPages)
	}
	if strings.Contains(e.api.photo(beforeLarge).Caption, "第 1/") || !strings.Contains(e.api.photo(beforeLarge).Caption, "30 个节点") {
		t.Fatalf("single-image caption = %q", e.api.photo(beforeLarge).Caption)
	}
}

func TestCategoryOffOnLastSelectedCategoryStaysZero(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	e.send(200, "/preview "+nativeYAML)
	e.click(t, 200, e.api.cardAt(t, 200, 0), "🧪 检测项目")
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblSelectNone)

	// Enable only Connectivity via whole-category toggle.
	overview := e.api.cardAt(t, 200, 0)
	var connToggle button
	for _, row := range overview.Markup.Rows {
		if len(row) == 2 && strings.HasPrefix(row[0].Text, "🔵 连通性") {
			connToggle = row[1]
		}
	}
	if connToggle.Text != lblCategoryOn {
		t.Fatalf("expected 整类开, got %+v", connToggle)
	}
	if err := e.bot.HandleUpdate(ctx, Update{CallbackQuery: &CallbackQuery{
		ID: "cb1", From: &User{ID: 200},
		Message: &Message{MessageID: overview.ID, Chat: Chat{ID: 200}},
		Data:    connToggle.Data,
	}}); err != nil {
		t.Fatal(err)
	}
	overview = e.api.cardAt(t, 200, 0)
	if !strings.Contains(overview.Text, "已选 4/5") {
		t.Fatalf("after enabling connectivity = %q", overview.Text)
	}

	// Disable the ONLY remaining enabled category -> must go to 0/5, NOT all 5/5.
	for _, row := range overview.Markup.Rows {
		if len(row) == 2 && strings.HasPrefix(row[0].Text, "🔵 连通性") {
			connToggle = row[1]
		}
	}
	if connToggle.Text != lblCategoryOff {
		t.Fatalf("expected 整类关, got %+v", connToggle)
	}
	if err := e.bot.HandleUpdate(ctx, Update{CallbackQuery: &CallbackQuery{
		ID: "cb2", From: &User{ID: 200},
		Message: &Message{MessageID: overview.ID, Chat: Chat{ID: 200}},
		Data:    connToggle.Data,
	}}); err != nil {
		t.Fatal(err)
	}
	overview = e.api.cardAt(t, 200, 0)
	if !strings.Contains(overview.Text, "已选 0/5") {
		t.Fatalf("disabling last category inverted selection: %q", overview.Text)
	}

	// Also verify "整类清空" inside category detail view stays at 0.
	e.click(t, 200, overview, "🔵 连通性 0/4")
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblCategoryAll)
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblCategoryNone)
	if detail := e.api.cardAt(t, 200, 0); !strings.Contains(detail.Text, "已选 0/4") {
		t.Fatalf("detail after 整类清空 = %q", detail.Text)
	}
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblBackCategories)
	if back := e.api.cardAt(t, 200, 0); !strings.Contains(back.Text, "已选 0/5") {
		t.Fatalf("overview after 整类清空 = %q", back.Text)
	}
}

func TestPresetReturnPreservesDefaultRuleAndWorksOnInputlessDraft(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	rule, err := e.ctrl.SaveRule(ctx, "200", control.RuleInput{
		Name:     "默认方案A",
		Items:    []string{engine.ItemTCPPing},
		Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatal(err)
	}

	// From an active preview draft: open 更多 -> 快捷方案 -> select default rule -> 返回预览.
	e.send(200, "/preview "+nativeYAML)
	e.click(t, 200, e.api.cardAt(t, 200, 0), "🛠 调整")
	e.click(t, 200, e.api.cardAt(t, 200, 0), "⚡ 快捷方案")
	e.click(t, 200, e.api.cardAt(t, 200, 0), "☆ 默认方案A")
	e.click(t, 200, e.api.cardAt(t, 200, 0), "← 返回")

	preview := e.api.cardAt(t, 200, 0)
	if !strings.Contains(preview.Text, "测试预览") {
		t.Fatalf("返回预览 did not return to preview: %q", preview.Text)
	}
	prefs, err := e.ctrl.GetUserPreferences(ctx, "200")
	if err != nil || prefs.DefaultRuleID != rule.ID {
		t.Fatalf("DefaultRuleID wiped after 返回预览: %+v err=%v", prefs, err)
	}

	// Opening and closing 后端 -> 完成 must NOT wipe DefaultRuleID.
	e.click(t, 200, preview, "🖥 执行后端")
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblDone)
	prefs, err = e.ctrl.GetUserPreferences(ctx, "200")
	if err != nil || prefs.DefaultRuleID != rule.ID {
		t.Fatalf("DefaultRuleID wiped after 后端 -> 完成: %+v err=%v", prefs, err)
	}

	// On an inputless preview draft, opening /preset and tapping 返回 must
	// return to the preview card instead of looping on presetCard.
	e.click(t, 200, e.api.cardAt(t, 200, 0), "🚀 立即开测")
	taskID := e.tasks("200")[0].TaskID
	lCode, err := e.bot.reuseOrigin(ctx, &session{Actor: "200", TGID: 200, ChatID: 200}, "", taskID)
	if err != nil {
		t.Fatal(err)
	}
	rp, err := e.ctrl.RetestPreview(ctx, "200", taskID, lCode)
	if err != nil {
		t.Fatal(err)
	}
	sDraft, err := e.bot.loadSession(ctx, "200", 200, lCode)
	if err != nil {
		t.Fatal(err)
	}
	sDraft.Launch = lCode
	sDraft.Key = lCode
	if err := e.bot.acceptPreview(ctx, sDraft, rp); err != nil {
		t.Fatal(err)
	}
	if err := e.bot.saveSession(ctx, sDraft, true); err != nil {
		t.Fatal(err)
	}
	e.send(200, "/preset")
	e.click(t, 200, e.api.cardAt(t, 200, 0), "← 返回")
	if back := e.api.cardAt(t, 200, 0); !strings.Contains(back.Text, "测试预览") {
		t.Fatalf("inputless draft 返回预览 looped: %q", back.Text)
	}
}

func TestGroupRefreshNeverResurrectsTerminalOrUncertainDelivery(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, true, func(c *Config) { c.PollInterval = time.Hour })
	if _, err := e.ctrl.AllocateGroup(ctx, "100", control.GroupAllocation{
		ID: "-10001", Name: "私密群", Enabled: true, Backends: []string{"b1"},
		Limits: control.GroupLimits{Tasks: 20, UploadBytes: -1, DownloadBytes: -1},
	}); err != nil {
		t.Fatal(err)
	}
	g, err := e.ctrl.Group(ctx, "-10001")
	if err != nil {
		t.Fatal(err)
	}
	g.Policy.PrivateDetails = true
	if _, err := e.ctrl.ConfigureGroup(ctx, "100", g.ID, g.Policy); err != nil {
		t.Fatal(err)
	}

	group := Chat{ID: -10001, Type: "supergroup"}
	msg := &Message{
		From: &User{ID: 200}, Chat: group, ThreadID: 95, MessageID: 601,
		Text:    "/test@TestBot #fast",
		ReplyTo: &Message{From: &User{ID: 200}, Chat: group, ThreadID: 95, MessageID: 600, Text: nativeYAML},
	}
	if err := e.bot.HandleUpdate(ctx, Update{Message: msg}); err != nil {
		t.Fatal(err)
	}
	staleCard := e.api.cardAt(t, -10001, 95)
	findButton(t, staleCard, "🔄 刷新")

	jobs, err := e.ctrl.ScopedTasks(ctx, "200", "-10001")
	if err != nil || len(jobs) != 1 {
		t.Fatalf("group tasks = %v err=%v", jobs, err)
	}
	e.dispatch(jobs[0].TaskID)
	e.bot.drain(ctx)

	countFinishedNotices := func() int {
		e.api.mu.Lock()
		defer e.api.mu.Unlock()
		n := 0
		for _, m := range e.api.messages {
			if m.ChatID == -10001 && strings.Contains(m.Text, "🏁 测试已结束") {
				n++
			}
		}
		return n
	}
	// Without report images the progress card itself turns into the final
	// summary; no separate completion notice is posted.
	if got := countFinishedNotices(); got != 0 {
		t.Fatalf("finished notices = %d, want 0", got)
	}
	if done := e.api.cardAt(t, -10001, 95); done.ID != staleCard.ID || !strings.Contains(done.Text, "已完成") {
		t.Fatalf("terminal group card = %+v", done)
	}

	// Tap the stale "刷新" button after delivery reached 'sent'.
	e.click(t, 200, staleCard, "🔄 刷新")
	var state string
	if err := e.bot.db.QueryRow("SELECT state FROM tg_delivery WHERE task=? AND kind='group'", jobs[0].TaskID).Scan(&state); err != nil || state != "sent" {
		t.Fatalf("group-refresh mutated sent delivery state to %q (err=%v)", state, err)
	}
	e.bot.drain(ctx)
	if got := countFinishedNotices(); got != 0 {
		t.Fatalf("stale refresh caused a completion notice: count=%d", got)
	}

	// Also verify 'uncertain' state is never reverted to 'pending'.
	if _, err := e.bot.db.Exec("UPDATE tg_delivery SET state='uncertain' WHERE task=? AND kind='group'", jobs[0].TaskID); err != nil {
		t.Fatal(err)
	}
	e.click(t, 200, staleCard, "🔄 刷新")
	if err := e.bot.db.QueryRow("SELECT state FROM tg_delivery WHERE task=? AND kind='group'", jobs[0].TaskID).Scan(&state); err != nil || state != "uncertain" {
		t.Fatalf("group-refresh mutated uncertain delivery state to %q (err=%v)", state, err)
	}
}

func TestGroupSourceFallbackDeletesSourceOnParamLimitOrFilterEmpty(t *testing.T) {
	ctx := context.Background()

	t.Run("over-concurrency-param", func(t *testing.T) {
		e := newBotEnvWithExecutor(t, false, worker.NewLocalExecutor(worker.LocalOptions{StateDir: t.TempDir(), BackendID: "b1"}))
		if _, err := e.ctrl.RegisterBackend(ctx, "100", control.BackendInput{
			ID: "b1", Name: "本地", Kind: model.BackendLocal, State: model.BackendOnline,
			MaxConcurrentNodes: 2,
			SpeedLimits:        &control.SpeedLimits{MaxDownloadSeconds: 30},
			Targets: []engine.Target{
				{Purpose: "latency", URL: "http://127.0.0.1:9"},
				{Purpose: "download", URL: "http://127.0.0.1:9/file", SizeBytes: 1024},
			},
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.ctrl.AllocateGroup(ctx, "100", control.GroupAllocation{
			ID: "-10001", Name: "限并发群", Enabled: true, Backends: []string{"b1"},
			Limits: control.GroupLimits{Tasks: 20, UploadBytes: -1, DownloadBytes: -1},
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.ctrl.SaveUserPreferences(ctx, "200", control.UserPreferences{
			LastParams: control.Params{Concurrency: 10},
		}); err != nil {
			t.Fatal(err)
		}

		group := Chat{ID: -10001, Type: "supergroup"}
		msg := &Message{
			From: &User{ID: 200}, Chat: group, ThreadID: 96, MessageID: 701,
			Text:    "/test?d=60@TestBot #speed",
			ReplyTo: &Message{From: &User{ID: 200}, Chat: group, ThreadID: 96, MessageID: 700, Text: nativeYAML},
		}
		if err := e.bot.HandleUpdate(ctx, Update{Message: msg}); err != nil {
			t.Fatal(err)
		}
		// Source messages are queued for immediate deletion on receipt.
		e.bot.cleanGroupSources(ctx)
		e.api.mu.Lock()
		deleted := len(e.api.deleted)
		e.api.mu.Unlock()
		if deleted != 2 {
			t.Fatalf("source messages not deleted immediately on receipt: deleted=%d", deleted)
		}

		card := e.api.cardAt(t, -10001, 96)
		if strings.Contains(card.Text, "未识别到可用节点") {
			t.Fatalf("misleading no-nodes error on param ceiling: %q", card.Text)
		}
		if !strings.Contains(card.Text, "60s") && !strings.Contains(card.Text, "上限") {
			t.Fatalf("expected speed duration limit hint on fallback card: %q", card.Text)
		}
		// Reset params in place and launch right from the confirmation card.
		e.click(t, 200, card, lblResetDefault)
		e.click(t, 200, e.api.cardAt(t, -10001, 96), lblLaunch)
		if live := e.api.cardAt(t, -10001, 96); !strings.Contains(live.Text, "⏳ 排队中") {
			t.Fatalf("in-place launch after param reset = %q", live.Text)
		}
		var left int
		if err := e.bot.db.QueryRow("SELECT count(*) FROM tg_group_sources").Scan(&left); err != nil || left != 0 {
			t.Fatalf("raw group source retained: %d %v", left, err)
		}
	})

	t.Run("filter-excludes-all", func(t *testing.T) {
		e := newBotEnv(t, false)
		if _, err := e.ctrl.AllocateGroup(ctx, "100", control.GroupAllocation{
			ID: "-10001", Name: "筛选群", Enabled: true, Backends: []string{"b1"},
			Limits: control.GroupLimits{Tasks: 20, UploadBytes: -1, DownloadBytes: -1},
		}); err != nil {
			t.Fatal(err)
		}

		group := Chat{ID: -10001, Type: "supergroup"}
		msg := &Message{
			From: &User{ID: 200}, Chat: group, ThreadID: 97, MessageID: 711,
			Text:    "/test?include=^NoSuchNode$@TestBot",
			ReplyTo: &Message{From: &User{ID: 200}, Chat: group, ThreadID: 97, MessageID: 710, Text: nativeYAML},
		}
		if err := e.bot.HandleUpdate(ctx, Update{Message: msg}); err != nil {
			t.Fatal(err)
		}
		e.bot.cleanGroupSources(ctx)
		e.api.mu.Lock()
		deleted := len(e.api.deleted)
		e.api.mu.Unlock()
		if deleted != 2 {
			t.Fatalf("source messages not deleted immediately on receipt: deleted=%d", deleted)
		}

		card := e.api.cardAt(t, -10001, 97)
		if !strings.Contains(card.Text, "筛选排除") {
			t.Fatalf("expected filter exclusion hint: %q", card.Text)
		}
		// Clear filter in place on the confirmation card and launch immediately.
		e.click(t, 200, card, lblClearFilter)
		e.click(t, 200, e.api.cardAt(t, -10001, 97), lblLaunch)
		if live := e.api.cardAt(t, -10001, 97); !strings.Contains(live.Text, "⏳ 排队中") {
			t.Fatalf("in-place launch after clearing filter = %q", live.Text)
		}
		var left int
		if err := e.bot.db.QueryRow("SELECT count(*) FROM tg_group_sources").Scan(&left); err != nil || left != 0 {
			t.Fatalf("raw group source retained: %d %v", left, err)
		}
	})
}

func TestFilterAndParamsHydrateWebPreferencesAfterFreshSession(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	if _, err := e.ctrl.RegisterBackend(ctx, "100", control.BackendInput{
		ID: "b1", Name: "本地", Kind: model.BackendLocal, State: model.BackendOnline,
		MaxConcurrentNodes: 8,
		Targets: []engine.Target{
			{Purpose: "latency", URL: "http://127.0.0.1:9"},
			{Purpose: "download", URL: "http://127.0.0.1:9/file", SizeBytes: 1024},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Simulate preferences edited on Web.
	if _, err := e.ctrl.SaveUserPreferences(ctx, "200", control.UserPreferences{
		LastFilter: model.Filter{Include: []string{"VIP"}, IncludeRegex: "^HK"},
		LastParams: control.Params{Concurrency: 3, TimeoutSeconds: 45},
	}); err != nil {
		t.Fatal(err)
	}

	// Reset Telegram session via /cancel.
	e.send(200, "/cancel")

	// /filter must hydrate from Web UserPreferences instead of showing empty defaults.
	e.send(200, "/filter")
	filterText := e.api.cardAt(t, 200, 0).Text
	if !strings.Contains(filterText, "VIP") || !strings.Contains(filterText, "^HK") {
		t.Fatalf("/filter did not hydrate Web preferences: %q", filterText)
	}

	// Partial /filter update must NOT wipe Include / IncludeRegex.
	e.send(200, "/filter proto vmess")
	prefs, err := e.ctrl.GetUserPreferences(ctx, "200")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(prefs.LastFilter.Include, ",") != "VIP" || prefs.LastFilter.IncludeRegex != "^HK" || strings.Join(prefs.LastFilter.Protocols, ",") != "vmess" {
		t.Fatalf("partial /filter wiped Web preferences: %+v", prefs.LastFilter)
	}

	// After another fresh reset, tapping protocol callback must ALSO hydrate and preserve existing fields.
	e.send(200, "/cancel")
	e.send(200, "/filter")
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblFilterProto)
	e.click(t, 200, e.api.cardAt(t, 200, 0), "○ vless")
	prefs, err = e.ctrl.GetUserPreferences(ctx, "200")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(prefs.LastFilter.Include, ",") != "VIP" || prefs.LastFilter.IncludeRegex != "^HK" || strings.Join(prefs.LastFilter.Protocols, ",") != "vmess,vless" {
		t.Fatalf("protocol callback wiped Web preferences: %+v", prefs.LastFilter)
	}

	// /params must hydrate Web preferences and preserve Concurrency/Timeout on partial update.
	e.send(200, "/cancel")
	paramsReply := e.send(200, "/params")
	if !strings.Contains(paramsReply, "并发　3") || !strings.Contains(paramsReply, "总 45s") {
		t.Fatalf("/params did not hydrate Web preferences: %q", paramsReply)
	}
	e.send(200, "/params sort=download_desc")
	prefs, err = e.ctrl.GetUserPreferences(ctx, "200")
	if err != nil {
		t.Fatal(err)
	}
	if prefs.LastParams.Concurrency != 3 || prefs.LastParams.TimeoutSeconds != 45 || prefs.LastParams.SortBy != model.SortDownloadDesc {
		t.Fatalf("partial /params wiped Web preferences: %+v", prefs.LastParams)
	}
}

func TestEnglishUsageHintsContainNoChinese(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	cases := []string{
		"/style bogus",
		"/style sort bogus",
		"/style mask bogus",
		"/filter bogus",
		"/filter include",
		"/filter regex",
		"/filter exclude_regex",
		"/filter proto",
		"/params bogus",
	}
	for _, cmd := range cases {
		if err := e.bot.HandleUpdate(ctx, Update{Message: &Message{
			MessageID: 1, From: &User{ID: 200, LanguageCode: "en-US"},
			Chat: Chat{ID: 200, Type: "private"}, Text: cmd,
		}}); err != nil {
			t.Fatalf("%s: %v", cmd, err)
		}
		got := e.api.lastMessage()
		if !strings.HasPrefix(got, "Usage:") || hasHan(got) {
			t.Fatalf("%s in EN = %q, want English Usage: with no Chinese", cmd, got)
		}
	}
}

func TestPostDirectLaunchHydratesWebPreferencesWithoutFresh(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	if _, err := e.ctrl.RegisterBackend(ctx, "100", control.BackendInput{
		ID: "b1", Name: "本地", Kind: model.BackendLocal, State: model.BackendOnline,
		MaxConcurrentNodes: 8,
		Targets: []engine.Target{
			{Purpose: "latency", URL: "http://127.0.0.1:9"},
			{Purpose: "download", URL: "http://127.0.0.1:9/file", SizeBytes: 1024},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Complete a normal /test direct launch (leaves sess.Input != nil && sess.TaskID != "").
	reply := e.send(200, "/test "+nativeYAML)
	if !strings.HasPrefix(reply, "<b>⏳ 排队中") {
		t.Fatalf("direct launch reply = %q", reply)
	}
	taskID := e.tasks("200")[0].TaskID

	// Web updates LastFilter and LastParams while Telegram session stays in post-launch state.
	if _, err := e.ctrl.SaveUserPreferences(ctx, "200", control.UserPreferences{
		LastFilter: model.Filter{Include: []string{"VIP"}, IncludeRegex: "^JP"},
		LastParams: control.Params{Concurrency: 4, TimeoutSeconds: 60},
	}); err != nil {
		t.Fatal(err)
	}

	// Without tapping "新测试", /filter must hydrate Web preferences.
	e.send(200, "/filter")
	filterCard := e.api.cardAt(t, 200, 0)
	if !strings.Contains(filterCard.Text, "VIP") || !strings.Contains(filterCard.Text, "^JP") {
		t.Fatalf("post-launch /filter missed Web prefs: %q", filterCard.Text)
	}

	// Partial /filter update must NOT revive a draft from the submitted task and
	// must preserve Web-configured Include & IncludeRegex.
	e.send(200, "/filter proto vmess")
	if card := e.api.cardAt(t, 200, 0); strings.Contains(card.Text, "测试预览") {
		t.Fatalf("post-launch /filter unexpectedly revived a preview draft: %q", card.Text)
	}
	prefs, err := e.ctrl.GetUserPreferences(ctx, "200")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(prefs.LastFilter.Include, ",") != "VIP" || prefs.LastFilter.IncludeRegex != "^JP" || strings.Join(prefs.LastFilter.Protocols, ",") != "vmess" {
		t.Fatalf("post-launch /filter wiped Web prefs: %+v", prefs.LastFilter)
	}

	// Protocol callback must also hydrate and preserve Web prefs.
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblFilterProto)
	e.click(t, 200, e.api.cardAt(t, 200, 0), "○ vless")
	prefs, err = e.ctrl.GetUserPreferences(ctx, "200")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(prefs.LastFilter.Include, ",") != "VIP" || prefs.LastFilter.IncludeRegex != "^JP" || strings.Join(prefs.LastFilter.Protocols, ",") != "vmess,vless" {
		t.Fatalf("post-launch protocol callback wiped Web prefs: %+v", prefs.LastFilter)
	}

	// Without tapping "新测试", /params must hydrate Web preferences and keep them on partial update.
	paramsReply := e.send(200, "/params")
	if !strings.Contains(paramsReply, "并发　4") || !strings.Contains(paramsReply, "总 60s") {
		t.Fatalf("post-launch /params missed Web prefs: %q", paramsReply)
	}
	e.send(200, "/params sort=download_desc")
	prefs, err = e.ctrl.GetUserPreferences(ctx, "200")
	if err != nil {
		t.Fatal(err)
	}
	if prefs.LastParams.Concurrency != 4 || prefs.LastParams.TimeoutSeconds != 60 || prefs.LastParams.SortBy != model.SortDownloadDesc {
		t.Fatalf("post-launch /params wiped Web prefs: %+v", prefs.LastParams)
	}

	// The already-submitted task reference remains intact.
	if statusReply := e.send(200, "/status"); !strings.Contains(statusReply, "排队中") || e.tasks("200")[0].TaskID != taskID {
		t.Fatalf("submitted task session was corrupted: %q", statusReply)
	}
}

func TestOneOffRuleDirectLaunchDoesNotPollutePersonalPrefsOnPartialUpdate(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	if _, err := e.ctrl.RegisterBackend(ctx, "100", control.BackendInput{
		ID: "b1", Name: "本地", Kind: model.BackendLocal, State: model.BackendOnline,
		MaxConcurrentNodes: 8,
		Targets: []engine.Target{
			{Purpose: "latency", URL: "http://127.0.0.1:9"},
			{Purpose: "download", URL: "http://127.0.0.1:9/file", SizeBytes: 1024},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Configure personal preferences.
	if _, err := e.ctrl.SaveUserPreferences(ctx, "200", control.UserPreferences{
		LastFilter: model.Filter{Include: []string{"US"}, IncludeRegex: "^US"},
		LastParams: control.Params{Concurrency: 2, TimeoutSeconds: 40},
	}); err != nil {
		t.Fatal(err)
	}

	// Save a distinct one-off rule (not set as default).
	ruleParams := control.Params{Concurrency: 6, TimeoutSeconds: 90}
	if _, err := e.ctrl.SaveRule(ctx, "200", control.RuleInput{
		Name:     "临时规则",
		Filter:   model.Filter{Exclude: []string{"Excluded"}},
		Items:    []string{engine.ItemTCPPing},
		Backends: []string{"b1"},
		Params:   &ruleParams,
	}); err != nil {
		t.Fatal(err)
	}

	// Run one-off /test #临时规则 <YAML>.
	reply := e.send(200, "/test #临时规则 "+nativeYAML)
	if !strings.HasPrefix(reply, "<b>⏳ 排队中") {
		t.Fatalf("one-off rule launch reply = %q", reply)
	}
	if got := len(e.result(e.tasks("200")[0].TaskID).NodeOrder); got != 3 {
		t.Fatalf("one-off rule nodes = %d, want 3", got)
	}

	// Subsequent partial /filter and /params updates must mutate personal
	// preferences, NOT overwrite them with the one-off rule's filter/params.
	e.send(200, "/filter proto socks5")
	e.send(200, "/params sort=latency_asc")

	prefs, err := e.ctrl.GetUserPreferences(ctx, "200")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(prefs.LastFilter.Include, ",") != "US" || prefs.LastFilter.IncludeRegex != "^US" || len(prefs.LastFilter.Exclude) != 0 || strings.Join(prefs.LastFilter.Protocols, ",") != "socks5" {
		t.Fatalf("one-off rule polluted personal LastFilter: %+v", prefs.LastFilter)
	}
	if prefs.LastParams.Concurrency != 2 || prefs.LastParams.TimeoutSeconds != 40 || prefs.LastParams.SortBy != model.SortLatencyAsc {
		t.Fatalf("one-off rule polluted personal LastParams: %+v", prefs.LastParams)
	}
}

func TestPostSubmitPreviewLifecycleAndNoCodeConflict(t *testing.T) {
	e := newBotEnv(t, false)

	// Part A: Direct /test launch -> /start has no "继续草稿" -> /preview (no args)
	// creates a live editable draft whose 检测项/后端/更多/筛选节点 all stay in preview.
	if reply := e.send(200, "/test "+nativeYAML); !strings.HasPrefix(reply, "<b>⏳ 排队中") {
		t.Fatalf("direct launch reply = %q", reply)
	}
	e.send(200, "/start")
	home := e.api.cardAt(t, 200, 0)
	for _, row := range home.Markup.Rows {
		for _, btn := range row {
			if btn.Text == "继续草稿" {
				t.Fatalf("home showed 继续草稿 after submitted task: %+v", home.Markup.Rows)
			}
		}
	}

	// Open /preview without args to tune the last submitted input as a new draft.
	if reply := e.send(200, "/preview"); !strings.Contains(reply, "测试预览") {
		t.Fatalf("post-launch /preview = %q", reply)
	}
	preview := e.api.cardAt(t, 200, 0)
	e.click(t, 200, preview, "🧪 检测项目")
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblDone)
	if c := e.api.cardAt(t, 200, 0); !strings.Contains(c.Text, "测试预览") {
		t.Fatalf("检测项 -> 完成 after post-launch /preview ejected from preview: %q", c.Text)
	}

	e.click(t, 200, e.api.cardAt(t, 200, 0), "🖥 执行后端")
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblDone)
	if c := e.api.cardAt(t, 200, 0); !strings.Contains(c.Text, "测试预览") {
		t.Fatalf("后端 -> 完成 after post-launch /preview ejected from preview: %q", c.Text)
	}

	e.click(t, 200, e.api.cardAt(t, 200, 0), "🛠 调整")
	e.click(t, 200, e.api.cardAt(t, 200, 0), "⚡ 快捷方案")
	e.click(t, 200, e.api.cardAt(t, 200, 0), "← 返回")
	if c := e.api.cardAt(t, 200, 0); !strings.Contains(c.Text, "测试预览") {
		t.Fatalf("快捷方案 -> 返回预览 did not return to preview: %q", c.Text)
	}

	e.click(t, 200, e.api.cardAt(t, 200, 0), "🛠 调整")
	e.click(t, 200, e.api.cardAt(t, 200, 0), "🔍 筛选节点")
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblExclude)
	if filtered := e.send(200, "Excluded"); !strings.Contains(filtered, "测试预览") || !strings.Contains(filtered, "节点　3 个") {
		t.Fatalf("draft filter after post-launch /preview = %q", filtered)
	}

	// Confirm the draft -> Part B: post-confirm commands must never hit CodeConflict.
	e.click(t, 200, e.api.cardAt(t, 200, 0), "🚀 立即开测")
	if c := e.api.cardAt(t, 200, 0); !strings.HasPrefix(c.Text, "<b>⏳ 排队中") {
		t.Fatalf("confirm reply = %q", c.Text)
	}

	e.send(200, "/start")
	home = e.api.cardAt(t, 200, 0)
	for _, row := range home.Markup.Rows {
		for _, btn := range row {
			if btn.Text == "继续草稿" {
				t.Fatalf("home showed 继续草稿 after confirmed preview: %+v", home.Markup.Rows)
			}
		}
	}

	for _, cmd := range []string{"/filter include US", "/items", "/backends b1", "/preview"} {
		out := e.send(200, cmd)
		if strings.Contains(out, "条件已变更") {
			t.Fatalf("post-confirm %s hit CodeConflict: %q", cmd, out)
		}
	}
	if c := e.api.cardAt(t, 200, 0); !strings.Contains(c.Text, "测试预览") {
		t.Fatalf("post-confirm /preview did not open fresh preview: %q", c.Text)
	}
}

func TestStandaloneItemsRefreshesCustomProbesAndProtectsLastBackends(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	if _, err := e.ctrl.RegisterBackend(ctx, "100", control.BackendInput{
		ID: "b2", Name: "备用", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{
			{Purpose: "latency", URL: "http://127.0.0.1:9"},
			{Purpose: "download", URL: "http://127.0.0.1:9/file", SizeBytes: 1024},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Personal preferences use b1 + tcp latency.
	if _, err := e.ctrl.SaveUserPreferences(ctx, "200", control.UserPreferences{
		LastBackends: []string{"b1"},
		LastItems:    []string{engine.ItemTCPPing},
	}); err != nil {
		t.Fatal(err)
	}

	// Save a one-off rule targeting b2 with download speed.
	if _, err := e.ctrl.SaveRule(ctx, "200", control.RuleInput{
		Name:     "备用测速",
		Items:    []string{engine.ItemTCPPing, engine.ItemDownload},
		Backends: []string{"b2"},
	}); err != nil {
		t.Fatal(err)
	}

	// Run one-off rule (leaves sess.Backends=["b2"], sess.Offered without custom probes).
	if reply := e.send(200, "/test #备用测速 "+nativeYAML); !strings.HasPrefix(reply, "<b>⏳ 排队中") {
		t.Fatalf("one-off rule launch = %q", reply)
	}

	// Admin saves a new custom HTTP probe, and Web edits user's LastItems.
	if _, err := e.ctrl.SaveCustomProbes(ctx, "100", []model.CustomProbe{
		{
			ID:      "fresh_probe",
			Name:    "FreshProbe",
			Enabled: true,
			URL:     "https://example.com/check",
			Method:  "GET",
			Full:    model.ProbeMatch{StatusCodes: []int{200}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ctrl.SaveUserPreferences(ctx, "200", control.UserPreferences{
		LastBackends: []string{"b1"},
		LastItems:    []string{engine.ItemTCPPing, engine.ItemHTTP},
	}); err != nil {
		t.Fatal(err)
	}

	// Without tapping "新测试", bare /items opens interactive card showing FreshProbe and hydrating Web's LastItems.
	itemsText := e.send(200, "/items")
	if !strings.Contains(itemsText, "已选 2/6") || !strings.Contains(itemsText, "🧩 自定义服务") {
		t.Fatalf("/items did not reload newly added custom probe and hydrate Web LastItems:\n%s", itemsText)
	}
	e.click(t, 200, e.api.cardAt(t, 200, 0), "🧩 自定义服务 0/1")
	findButton(t, e.api.cardAt(t, 200, 0), "○ FreshProbe")

	// Without tapping "新测试", /preset -> 检测项 must show FreshProbe, allow
	// toggling it, and preserve LastBackends=["b1"] on 完成.
	e.send(200, "/preset")
	e.click(t, 200, e.api.cardAt(t, 200, 0), "🧪 检测项目")
	overview := e.api.cardAt(t, 200, 0)
	if !strings.Contains(overview.Text, "已选 2/6") {
		t.Fatalf("standalone items overview did not hydrate Web LastItems + new custom probe: %q", overview.Text)
	}
	e.click(t, 200, overview, "🧩 自定义服务 0/1")
	e.click(t, 200, e.api.cardAt(t, 200, 0), "○ FreshProbe")
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblDone)

	prefs, err := e.ctrl.GetUserPreferences(ctx, "200")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(prefs.LastItems, ","), "service.custom.fresh_probe") {
		t.Fatalf("custom probe was not saved into LastItems: %v", prefs.LastItems)
	}
	if strings.Join(prefs.LastBackends, ",") != "b1" {
		t.Fatalf("LastBackends overwritten by stale one-off rule backend: got %v, want [b1]", prefs.LastBackends)
	}
}

func TestStandalonePresetAndParamsUsePreferredBackendAfterOneOffRule(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	if _, err := e.ctrl.RegisterBackend(ctx, "100", control.BackendInput{
		ID: "b1", Name: "全能主节点", Kind: model.BackendLocal, State: model.BackendOnline,
		MaxConcurrentNodes: 6,
		SpeedLimits:        &control.SpeedLimits{MaxDownloadSeconds: 15},
		Targets: []engine.Target{
			{Purpose: "latency", URL: "http://127.0.0.1:9"},
			{Purpose: "download", URL: "http://127.0.0.1:9/file", SizeBytes: 1024},
			{Purpose: "service", ItemID: engine.ServiceNetflix, URL: "https://www.netflix.com/title/81280792"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ctrl.RegisterBackend(ctx, "100", control.BackendInput{
		ID: "b2", Name: "精简备用", Kind: model.BackendLocal, State: model.BackendOnline,
		MaxConcurrentNodes: 2,
		SpeedLimits:        &control.SpeedLimits{MaxDownloadSeconds: 5},
		Targets: []engine.Target{
			{Purpose: "latency", URL: "http://127.0.0.1:9"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := e.ctrl.SaveUserPreferences(ctx, "200", control.UserPreferences{
		DefaultBackends: []string{"b1"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ctrl.SaveRule(ctx, "200", control.RuleInput{
		Name:     "精简规则",
		Items:    []string{engine.ItemTCPPing},
		Backends: []string{"b2"},
	}); err != nil {
		t.Fatal(err)
	}

	// Run a one-off rule on reduced-target backend b2.
	if reply := e.send(200, "/test #精简规则 "+nativeYAML); !strings.HasPrefix(reply, "<b>⏳ 排队中") {
		t.Fatalf("one-off rule launch = %q", reply)
	}

	// Clicking "带宽测速" on /preset must resolve items against personal b1
	// (including bandwidth.download), not stale b2, and mark itself active.
	e.send(200, "/preset")
	e.click(t, 200, e.api.cardAt(t, 200, 0), "○ 带宽测速")
	findButton(t, e.api.cardAt(t, 200, 0), "✓ 带宽测速")
	prefs, err := e.ctrl.GetUserPreferences(ctx, "200")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(prefs.LastItems, ","), engine.ItemDownload) {
		t.Fatalf("preset-quick used stale b2 items instead of b1: %v", prefs.LastItems)
	}

	// Text /preset unlock must also resolve b1's streaming items.
	e.send(200, "/preset unlock")
	prefs, err = e.ctrl.GetUserPreferences(ctx, "200")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(prefs.LastItems, ","), engine.ServiceNetflix) {
		t.Fatalf("/preset unlock used stale b2 items instead of b1: %v", prefs.LastItems)
	}

	// /params must evaluate speed and concurrency limits against b1 (15s / 6), not stale b2 (5s / 2).
	if reply := e.send(200, "/params download=12 concurrency=4"); !strings.Contains(reply, "下载 12s") || !strings.Contains(reply, "并发　4（上限 6）") {
		t.Fatalf("/params used stale b2 limits: %q", reply)
	}

	// Even if stale backend b2 is deleted, /preset buttons and /params concurrency
	// validation continue working seamlessly against b1.
	if err := e.ctrl.DeleteBackend(ctx, "100", "b2"); err != nil {
		t.Fatal(err)
	}
	e.send(200, "/preset")
	e.click(t, 200, e.api.cardAt(t, 200, 0), "○ 极速连通")
	findButton(t, e.api.cardAt(t, 200, 0), "✓ 极速连通")
	if reply := e.send(200, "/params concurrency=9"); !strings.Contains(reply, "并发数 9") || !strings.Contains(reply, "上限 6") {
		t.Fatalf("/params after stale backend deletion failed cap check: %q", reply)
	}
}

func TestStylePreservesHideColumnsNilVsEmptySlice(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)

	// Instance default hides "protocol".
	if _, err := e.ctrl.SaveReportDefaults(ctx, "100", model.ReportPreferences{
		HideColumns: []string{"protocol"},
	}); err != nil {
		t.Fatal(err)
	}

	// 1. User HideColumns is nil (inherit): toggling /style must keep HideColumns == nil
	//    so reportOptions still inherits instance default ["protocol"].
	e.send(200, "/style dark")
	prefs, err := e.ctrl.GetUserPreferences(ctx, "200")
	if err != nil {
		t.Fatal(err)
	}
	if prefs.ReportPrefs.HideColumns != nil {
		t.Fatalf("HideColumns = %#v, want nil (inherit)", prefs.ReportPrefs.HideColumns)
	}
	opts, _, _, err := e.bot.reportOptions(ctx, "200", control.TaskResult{}, langZH)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(opts.HideColumns, ",") != "protocol" {
		t.Fatalf("inherited HideColumns = %v, want [protocol]", opts.HideColumns)
	}

	// 2. Web sets explicit empty slice []string{} (show all columns, overriding instance default):
	//    Telegram /style text command and inline callback must preserve non-nil []string{}.
	prefs.ReportPrefs.HideColumns = []string{}
	if _, err := e.ctrl.SaveUserPreferences(ctx, "200", prefs); err != nil {
		t.Fatal(err)
	}
	e.send(200, "/style 1x")
	e.click(t, 200, e.api.cardAt(t, 200, 0), "🌓 主题：深色")
	prefs, err = e.ctrl.GetUserPreferences(ctx, "200")
	if err != nil {
		t.Fatal(err)
	}
	if prefs.ReportPrefs.HideColumns == nil || len(prefs.ReportPrefs.HideColumns) != 0 {
		t.Fatalf("HideColumns after /style edits = %#v, want non-nil []string{}", prefs.ReportPrefs.HideColumns)
	}
	opts, _, _, err = e.bot.reportOptions(ctx, "200", control.TaskResult{}, langZH)
	if err != nil {
		t.Fatal(err)
	}
	if len(opts.HideColumns) != 0 {
		t.Fatalf("explicit show-all HideColumns was clobbered: %v", opts.HideColumns)
	}

	// 3. Explicit non-empty HideColumns is also preserved across /style edits.
	prefs.ReportPrefs.HideColumns = []string{"entry"}
	if _, err := e.ctrl.SaveUserPreferences(ctx, "200", prefs); err != nil {
		t.Fatal(err)
	}
	e.send(200, "/style sort latency_asc")
	prefs, err = e.ctrl.GetUserPreferences(ctx, "200")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(prefs.ReportPrefs.HideColumns, ",") != "entry" {
		t.Fatalf("HideColumns after /style sort = %#v, want [entry]", prefs.ReportPrefs.HideColumns)
	}

	// 4. /style reset clears HideColumns back to nil so instance defaults apply again.
	e.send(200, "/style reset")
	prefs, err = e.ctrl.GetUserPreferences(ctx, "200")
	if err != nil {
		t.Fatal(err)
	}
	if prefs.ReportPrefs.HideColumns != nil {
		t.Fatalf("HideColumns after /style reset = %#v, want nil", prefs.ReportPrefs.HideColumns)
	}
	opts, _, _, err = e.bot.reportOptions(ctx, "200", control.TaskResult{}, langZH)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(opts.HideColumns, ",") != "protocol" {
		t.Fatalf("HideColumns after reset = %v, want [protocol]", opts.HideColumns)
	}
}
