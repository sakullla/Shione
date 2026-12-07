package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/report"
	"github.com/tideecho/tideecho/internal/worker"
)

func TestParamsThreadsCLIInteractiveLimitsAndPreviewSync(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	if _, err := e.ctrl.SaveSpeed(ctx, "100", control.SpeedLimits{
		DefaultDownloadSeconds: 10,
		DefaultUploadSeconds:   10,
		MaxDownloadSeconds:     30,
		MaxUploadSeconds:       30,
		DefaultDownloadThreads: 2,
		DefaultUploadThreads:   1,
		MaxDownloadThreads:     4,
		MaxUploadThreads:       2,
	}); err != nil {
		t.Fatal(err)
	}

	// 1. /params renders effective thread defaults & limits and interactive quick buttons.
	e.send(200, "/params")
	card := e.api.cardAt(t, 200, 0)
	if !strings.Contains(card.Text, "默认 2T（上限 4T）") || !strings.Contains(card.Text, "默认 1T（上限 2T）") {
		t.Fatalf("params card missing thread defaults/limits: %q", card.Text)
	}
	findButton(t, card, "✓ ↓ 默认")
	findButton(t, card, "↓ 4T")
	findButton(t, card, "↓ 8T")
	findButton(t, card, "✓ ↑ 默认")
	findButton(t, card, "↑ 4T")

	// 2. Clicking a thread count above backend limit returns a rejection toast and leaves params unchanged.
	e.click(t, 200, card, "↓ 8T")
	if toast := e.api.lastToast(); !strings.Contains(toast, "下载线程不能超过 4") || !strings.Contains(toast, "本地") {
		t.Fatalf("expected download thread limit toast, got %q", toast)
	}
	e.click(t, 200, card, "↑ 4T")
	if toast := e.api.lastToast(); !strings.Contains(toast, "上传线程不能超过 2") || !strings.Contains(toast, "本地") {
		t.Fatalf("expected upload thread limit toast, got %q", toast)
	}

	// 3. Clicking a valid thread override persists and updates the card.
	e.click(t, 200, card, "↓ 4T")
	updated := e.api.cardAt(t, 200, 0)
	if !strings.Contains(updated.Text, "下载 4T（上限 4T）") {
		t.Fatalf("updated params card = %q", updated.Text)
	}
	findButton(t, updated, "✓ ↓ 4T")
	prefs, err := e.ctrl.GetUserPreferences(ctx, "200")
	if err != nil || prefs.LastParams.DownloadThreads != 4 {
		t.Fatalf("persisted DownloadThreads = %d err=%v, want 4", prefs.LastParams.DownloadThreads, err)
	}

	// 4. CLI /params supports dl_threads/ul_threads and dthreads/uthreads aliases, rejecting violations.
	if got := e.send(200, "/params dl_threads=8"); !strings.Contains(got, "下载线程不能超过 4") {
		t.Fatalf("CLI dl_threads limit rejection = %q", got)
	}
	if got := e.send(200, "/params ul_threads=4"); !strings.Contains(got, "上传线程不能超过 2") {
		t.Fatalf("CLI ul_threads limit rejection = %q", got)
	}
	e.send(200, "/params dthreads=4 uthreads=2")
	prefs, _ = e.ctrl.GetUserPreferences(ctx, "200")
	if prefs.LastParams.DownloadThreads != 4 || prefs.LastParams.UploadThreads != 2 {
		t.Fatalf("CLI alias persisted = %+v", prefs.LastParams)
	}

	// 5. /test?t=6 node concurrency does NOT conflict with download/upload speed threads.
	parsed, err := parseTestArgs(langZH, "t=6&d=12", nativeYAML, sourceNone, nil)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Launch.Overrides.Thread != 6 || parsed.Launch.Overrides.Duration != 12 {
		t.Fatalf("testargs overrides = %+v", parsed.Launch.Overrides)
	}

	// 6. Preview card syncs download/upload threads.
	e.send(200, "/preview "+nativeYAML)
	prev := e.api.cardAt(t, 200, 0)
	if !strings.Contains(prev.Text, "下载 4T · 上传 2T") {
		t.Fatalf("preview missing thread summary: %q", prev.Text)
	}

	// 7. English /params card, multi-thread downgrade warning & notice contain zero Chinese.
	enUser := &User{ID: 200, LanguageCode: "en-US"}
	if err := e.bot.HandleUpdate(ctx, Update{Message: &Message{MessageID: 50, From: enUser, Chat: Chat{ID: 200, Type: "private"}, Text: "/params"}}); err != nil {
		t.Fatal(err)
	}
	enCard := e.api.cardAt(t, 200, 0)
	if hasHan(strings.ReplaceAll(enCard.Text, "本地", "")) {
		t.Fatalf("EN params card leaked Chinese: %q", enCard.Text)
	}
	for _, row := range enCard.Markup.Rows {
		for _, btn := range row {
			if hasHan(btn.Text) {
				t.Fatalf("EN params button leaked Chinese: %q", btn.Text)
			}
		}
	}

	enWarn := summarizeWarnings(langEN, []string{"old-agent 版本过旧或不支持多线程测速，将自动降级为单线程执行。 / old-agent is outdated or does not support multi-thread speedtest and will automatically downgrade to 1 thread."})
	if len(enWarn) != 1 || hasHan(enWarn[0]) || !strings.Contains(enWarn[0], "1 thread") {
		t.Fatalf("EN summarized warning = %+v", enWarn)
	}
	zhNotices := backendNoticeLines(langZH, []string{control.NoticeMultiThreadUnsupported})
	enNotices := backendNoticeLines(langEN, []string{control.NoticeMultiThreadUnsupported})
	if len(zhNotices) != 1 || !strings.Contains(zhNotices[0], "单线程") || len(enNotices) != 1 || hasHan(enNotices[0]) {
		t.Fatalf("backend notices zh=%v en=%v", zhNotices, enNotices)
	}

	// 8. reportCaption syncs threads, STUN NAT, IP quality, and cross-region unlock hints in ZH & EN.
	now := time.Now()
	started := now.Add(-2 * time.Second)
	score := 12.0
	res := control.TaskResult{
		CreatedAt: now.Add(-3 * time.Second),
		StartedAt: &started,
		ResultSet: model.ResultSet{
			State:       model.TaskCompleted,
			NodeOrder:   []string{"n1", "n2"},
			GeneratedAt: now,
			Measurements: []model.Measurement{
				{NodeID: "n1", Kind: model.MetricDownload, Threads: 4, Status: model.StatusSuccess},
				{NodeID: "n1", Kind: model.MetricUpload, Threads: 2, Status: model.StatusSuccess},
				{NodeID: "n1", ItemID: engine.ItemUDP, NATType: model.NATFullCone, Status: model.StatusSuccess},
				{NodeID: "n2", ItemID: engine.ItemUDP, NATType: model.NATSymmetric, Status: model.StatusSuccess},
				{NodeID: "n1", ItemID: engine.ItemIPRisk, IPQuality: &model.IPQuality{Score: &score, IPType: "residential"}, Status: model.StatusSuccess},
				{NodeID: "n2", ItemID: engine.ItemIPRisk, IPQuality: &model.IPQuality{Score: &score, IPType: "hosting"}, Status: model.StatusSuccess},
				{NodeID: "n1", ItemID: "service.netflix", UnlockRelation: model.UnlockRelationCrossRegion, ExitRegion: "US", ServiceRegion: "JP", Status: model.StatusSuccess},
			},
		},
	}
	zhCap := reportCaption(langZH, res, report.PNGPage{Index: 0, Total: 1})
	for _, want := range []string{"↓4T ↑2T", "NAT Full Cone×1/Symmetric×1", "IP 质量 住宅×1/机房×1", "跨区/DNS 解锁 1 项"} {
		if !strings.Contains(zhCap, want) {
			t.Fatalf("ZH reportCaption missing %q: %q", want, zhCap)
		}
	}
	enCap := reportCaption(langEN, res, report.PNGPage{Index: 0, Total: 1})
	if hasHan(enCap) {
		t.Fatalf("EN reportCaption leaked Chinese: %q", enCap)
	}
	for _, want := range []string{"↓4T ↑2T", "NAT Full Cone×1/Symmetric×1", "Residential×1/Datacenter×1", "Cross-region/DNS unlock: 1"} {
		if !strings.Contains(enCap, want) {
			t.Fatalf("EN reportCaption missing %q: %q", want, enCap)
		}
	}
}

func TestListedOnlyDecoupledAndAutoReportSuppressionReasons(t *testing.T) {
	ctx := context.Background()

	t.Run("listed_only_delivers_auto_image_and_direct_doc_button", func(t *testing.T) {
		e := newBotEnv(t, true, func(c *Config) { c.PollInterval = time.Hour })
		setupGroup(t, e)
		g, _ := e.ctrl.Group(ctx, "-10001")
		g.Policy.ListedOnly = true
		g.Policy.PrivateDetails = false
		g.Policy.TelegramUsers = []string{"200"}
		if _, err := e.ctrl.ConfigureGroup(ctx, "100", g.ID, g.Policy); err != nil {
			t.Fatal(err)
		}
		code := e.launchFor(t, 200, 71, lblGroupQuota)
		p, err := e.ctrl.Preview(ctx, "200", control.PreviewRequest{GroupID: "-10001", ContinuationID: code, Input: control.InputRequest{Value: nativeYAML}, Items: []string{"latency.tcp"}, Backends: []string{"b1"}})
		if err != nil {
			t.Fatal(err)
		}
		task, err := e.ctrl.Submit(ctx, "200", control.SubmitRequest{DraftID: p.DraftID, Revision: p.Revision})
		if err != nil {
			t.Fatal(err)
		}
		e.dispatch(task.TaskID)
		e.bot.drain(ctx)

		if e.api.photoCount() != 1 || e.api.photo(0).ChatID != -10001 {
			t.Fatalf("ListedOnly non-private group should auto-deliver image, got count=%d", e.api.photoCount())
		}
		card := e.api.cardAt(t, -10001, 71)
		findButton(t, card, lblReportGroupDoc)
	})

	t.Run("disable_auto_report_shows_suppression_reason_zh_and_en", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			langCode string
			wantBtn  string
			wantHint string
			noHan    bool
		}{
			{"zh", "zh-hans", lblReportGroupDoc, "已关闭自动发图", false},
			{"en", "en-US", tr(langEN, lblReportGroupDoc), "Auto-report disabled", true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				e := newBotEnv(t, true, func(c *Config) {
					c.PollInterval = time.Hour
					c.DisableAutoReport = true
				})
				setupGroup(t, e)
				l := langFor(tc.langCode)
				if tc.name == "en" {
					if err := e.bot.setUserLangPref(ctx, 200, string(langEN)); err != nil {
						t.Fatal(err)
					}
				}
				code := launchGroupLang(t, e, 200, 72, tc.langCode, tr(l, lblGroupQuota))
				p, err := e.ctrl.Preview(ctx, "200", control.PreviewRequest{GroupID: "-10001", ContinuationID: code, Input: control.InputRequest{Value: nativeYAML}, Items: []string{"latency.tcp"}, Backends: []string{"b1"}})
				if err != nil {
					t.Fatal(err)
				}
				task, err := e.ctrl.Submit(ctx, "200", control.SubmitRequest{DraftID: p.DraftID, Revision: p.Revision})
				if err != nil {
					t.Fatal(err)
				}
				e.dispatch(task.TaskID)
				e.bot.drain(ctx)

				if e.api.photoCount() != 0 {
					t.Fatalf("DisableAutoReport should suppress auto image, got %d", e.api.photoCount())
				}
				card := e.api.cardAt(t, -10001, 72)
				if !strings.Contains(card.Text, tc.wantHint) {
					t.Fatalf("card missing suppression reason %q: %q", tc.wantHint, card.Text)
				}
				if tc.noHan && hasHan(card.Text) {
					t.Fatalf("EN suppression card leaked Chinese: %q", card.Text)
				}
				findButton(t, card, tc.wantBtn)
			})
		}
	})

	t.Run("personal_unshared_group_invite_shows_reason_and_publish_button", func(t *testing.T) {
		e := newBotEnv(t, true, func(c *Config) { c.PollInterval = time.Hour })
		setupGroup(t, e)
		msg := &Message{MessageID: 120, ThreadID: 73, From: &User{ID: 200, FirstName: "Sponsor"}, ReplyTo: &Message{MessageID: 119, From: &User{ID: 301}}, Chat: Chat{ID: -10001, Type: "supergroup"}, Text: "/invite@TestBot"}
		if err := e.bot.HandleUpdate(ctx, Update{Message: msg}); err != nil {
			t.Fatal(err)
		}
		e.click(t, 200, e.api.cardAt(t, -10001, 73), lblAdjust)
		e.click(t, 200, e.api.cardAt(t, -10001, 73), "💳 切到个人额度")
		e.click(t, 200, e.api.cardAt(t, -10001, 73), lblBackInvite)
		_, invID, _ := strings.Cut(findButton(t, e.api.cardAt(t, -10001, 73), "💬 私聊提交").URL, "?start=invite_")
		e.send(301, "/start invite_"+invID)
		e.sendDocument(301, "nodes.yaml", []byte(nativeYAML))
		e.click(t, 301, e.api.cardAt(t, 301, 0), "✅ 确认开测")

		tasks := e.tasks("200")
		e.dispatch(tasks[0].TaskID)
		e.bot.drain(ctx)

		if e.api.photoCount() != 0 {
			t.Fatalf("expected 0 auto images, got %d", e.api.photoCount())
		}
		card := e.api.cardAt(t, -10001, 73)
		if !strings.Contains(card.Text, "本群未开启直出图") {
			t.Fatalf("missing personal unshared suppression reason: %q", card.Text)
		}
		findButton(t, card, lblReportDM)
		findButton(t, card, lblPublishGroupDoc)
	})
}

func TestGroupPolicyDirectImageOverridesAndPersonalGroupTest(t *testing.T) {
	ctx := context.Background()

	t.Run("direct_image_true_overrides_global_disable_auto_report_for_group_and_personal_test", func(t *testing.T) {
		e := newBotEnv(t, true, func(c *Config) {
			c.PollInterval = time.Hour
			c.DisableAutoReport = true
		})
		setupGroup(t, e)
		g, _ := e.ctrl.Group(ctx, "-10001")
		trVal := true
		g.Policy.DirectImage = &trVal
		if _, err := e.ctrl.ConfigureGroup(ctx, "100", g.ID, g.Policy); err != nil {
			t.Fatal(err)
		}

		// 1. Group-quota test auto-delivers image despite global DisableAutoReport=true.
		code := e.launchFor(t, 200, 95, lblGroupQuota)
		p, err := e.ctrl.Preview(ctx, "200", control.PreviewRequest{GroupID: "-10001", ContinuationID: code, Input: control.InputRequest{Value: nativeYAML}, Items: []string{"latency.tcp"}, Backends: []string{"b1"}})
		if err != nil {
			t.Fatal(err)
		}
		task, err := e.ctrl.Submit(ctx, "200", control.SubmitRequest{DraftID: p.DraftID, Revision: p.Revision})
		if err != nil {
			t.Fatal(err)
		}
		e.dispatch(task.TaskID)
		e.bot.drain(ctx)

		if e.api.photoCount() != 1 || e.api.photo(0).ChatID != -10001 || e.api.photo(0).ThreadID != 95 {
			t.Fatalf("DirectImage=true should override DisableAutoReport for group quota: count=%d", e.api.photoCount())
		}
		findButton(t, e.api.cardAt(t, -10001, 95), lblReportGroupDoc)

		// 2. Personal-quota /test@bot in the same group (switched in place) also updates the group card and auto-delivers image.
		msgPersonal := &Message{
			From: &User{ID: 200}, Chat: Chat{ID: -10001, Type: "supergroup"}, ThreadID: 96, MessageID: 601,
			Text:    "/test@TestBot",
			ReplyTo: &Message{From: &User{ID: 200}, Chat: Chat{ID: -10001, Type: "supergroup"}, ThreadID: 96, MessageID: 600, Text: nativeYAML},
		}
		if err := e.bot.HandleUpdate(ctx, Update{Message: msgPersonal}); err != nil {
			t.Fatal(err)
		}
		e.click(t, 200, e.api.cardAt(t, -10001, 96), lblAdjust)
		e.click(t, 200, e.api.cardAt(t, -10001, 96), "💳 切到个人额度")
		e.click(t, 200, e.api.cardAt(t, -10001, 96), lblBackConfirm)
		e.click(t, 200, e.api.cardAt(t, -10001, 96), lblLaunch)
		tasks := e.tasks("200")
		var personalTaskID string
		for _, tk := range tasks {
			if tk.GroupID == "" {
				personalTaskID = tk.TaskID
				break
			}
		}
		if personalTaskID == "" {
			t.Fatalf("expected personal-quota task, got %+v", tasks)
		}
		e.dispatch(personalTaskID)
		e.bot.drain(ctx)

		if e.api.photoCount() != 2 || e.api.photo(1).ChatID != -10001 || e.api.photo(1).ThreadID != 96 {
			t.Fatalf("DirectImage=true should auto-deliver personal-quota /test image to group: count=%d", e.api.photoCount())
		}
		doneCard := e.api.cardAt(t, -10001, 96)
		findButton(t, doneCard, lblReportGroupDoc)

		// Any current group member can click "群内发原图" for lossless PNG on this public group_personal card.
		e.click(t, 301, doneCard, lblReportGroupDoc)
		if e.api.photoCount() != 3 || e.api.photo(2).Method != "sendDocument" || e.api.photo(2).ChatID != -10001 {
			t.Fatalf("group-report-doc on DirectImage personal task failed: count=%d", e.api.photoCount())
		}

		// Sponsor can trigger group-retest on this personal-quota group card.
		e.click(t, 200, doneCard, lblRetest)
		if toast := e.api.lastToast(); !strings.Contains(toast, "复测") {
			t.Fatalf("group-retest on DirectImage personal task toast = %q", toast)
		}
	})

	t.Run("direct_image_false_suppresses_group_auto_report_zh_and_en", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			langCode string
			wantHint string
			noHan    bool
		}{
			{"zh", "zh-hans", "本群已关闭直出图", false},
			{"en", "en-US", "Group direct images disabled", true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				e := newBotEnv(t, true, func(c *Config) {
					c.PollInterval = time.Hour
					c.DisableAutoReport = false
				})
				setupGroup(t, e)
				g, _ := e.ctrl.Group(ctx, "-10001")
				flVal := false
				g.Policy.DirectImage = &flVal
				if _, err := e.ctrl.ConfigureGroup(ctx, "100", g.ID, g.Policy); err != nil {
					t.Fatal(err)
				}
				l := langFor(tc.langCode)
				if tc.name == "en" {
					if err := e.bot.setUserLangPref(ctx, 200, string(langEN)); err != nil {
						t.Fatal(err)
					}
				}
				code := launchGroupLang(t, e, 200, 97, tc.langCode, tr(l, lblGroupQuota))
				p, err := e.ctrl.Preview(ctx, "200", control.PreviewRequest{GroupID: "-10001", ContinuationID: code, Input: control.InputRequest{Value: nativeYAML}, Items: []string{"latency.tcp"}, Backends: []string{"b1"}})
				if err != nil {
					t.Fatal(err)
				}
				task, err := e.ctrl.Submit(ctx, "200", control.SubmitRequest{DraftID: p.DraftID, Revision: p.Revision})
				if err != nil {
					t.Fatal(err)
				}
				e.dispatch(task.TaskID)
				e.bot.drain(ctx)

				if e.api.photoCount() != 0 {
					t.Fatalf("DirectImage=false should suppress group auto-report even when DisableAutoReport=false, got %d", e.api.photoCount())
				}
				card := e.api.cardAt(t, -10001, 97)
				if !strings.Contains(card.Text, tc.wantHint) {
					t.Fatalf("card missing suppression hint %q: %q", tc.wantHint, card.Text)
				}
				if tc.noHan && hasHan(card.Text) {
					t.Fatalf("EN card leaked Chinese: %q", card.Text)
				}
			})
		}
	})
}

func TestGroupDirectLosslessPNGCooldownMemberCheckAndPermissionError(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, true, func(c *Config) {
		c.PollInterval = time.Hour
		c.DisableAutoReport = true
	})
	setupGroup(t, e)
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	e.bot.now = func() time.Time { return now }

	code := e.launchFor(t, 200, 88, lblGroupQuota)
	p, err := e.ctrl.Preview(ctx, "200", control.PreviewRequest{GroupID: "-10001", ContinuationID: code, Input: control.InputRequest{Value: nativeYAML}, Items: []string{"latency.tcp"}, Backends: []string{"b1"}})
	if err != nil {
		t.Fatal(err)
	}
	task, err := e.ctrl.Submit(ctx, "200", control.SubmitRequest{DraftID: p.DraftID, Revision: p.Revision})
	if err != nil {
		t.Fatal(err)
	}
	e.dispatch(task.TaskID)
	e.bot.drain(ctx)

	card := e.api.cardAt(t, -10001, 88)
	if card.Markup.Rows[0][0].Text != lblReportGroupDoc {
		t.Fatalf("primary button = %q, want %q", card.Markup.Rows[0][0].Text, lblReportGroupDoc)
	}
	findButton(t, card, lblReportDM)

	// 1. Current group member 301 (not initiator 200) triggers lossless PNG document upload to topic.
	e.click(t, 301, card, lblReportGroupDoc)
	if e.api.photoCount() != 1 {
		t.Fatalf("expected 1 lossless PNG document, got %d", e.api.photoCount())
	}
	doc := e.api.photo(0)
	if doc.Method != "sendDocument" || doc.ChatID != -10001 || doc.ThreadID != 88 || len(doc.Thumbnail) == 0 {
		t.Fatalf("unexpected lossless document upload: method=%q chat=%d thread=%d thumb=%d", doc.Method, doc.ChatID, doc.ThreadID, len(doc.Thumbnail))
	}

	// 2. Rapid repeat click within 30s is rejected by anti-spam cooldown.
	now = now.Add(5 * time.Second)
	e.click(t, 200, card, lblReportGroupDoc)
	if toast := e.api.lastToast(); !strings.Contains(toast, "刚刚已发送过原图") {
		t.Fatalf("expected cooldown toast, got %q", toast)
	}
	if e.api.photoCount() != 1 {
		t.Fatalf("cooldown failed to block duplicate send, count=%d", e.api.photoCount())
	}

	// 3. After cooldown expires, a departed member is rejected.
	now = now.Add(31 * time.Second)
	e.api.mu.Lock()
	e.api.nonMember = map[int64]bool{301: true}
	e.api.mu.Unlock()
	e.click(t, 301, card, lblReportGroupDoc)
	if toast := e.api.lastToast(); !strings.Contains(toast, "仅当前群成员") {
		t.Fatalf("departed member toast = %q", toast)
	}
	if e.api.photoCount() != 1 {
		t.Fatalf("departed member triggered upload")
	}

	// 4. Permission failure returns explicit toast and clears cooldown so retry succeeds once fixed.
	e.api.mu.Lock()
	e.api.nonMember = nil
	e.api.photoTries = 0
	e.api.photoFault = 1
	e.api.photoCode = 403
	e.api.mu.Unlock()
	e.click(t, 200, card, lblReportGroupDoc)
	if toast := e.api.lastToast(); !strings.Contains(toast, "发送文件的权限") {
		t.Fatalf("permission failure toast = %q", toast)
	}
	if e.api.photoCount() != 1 {
		t.Fatalf("failed upload should not increase count")
	}
	// Immediate retry succeeds (cooldown was released on failure).
	e.click(t, 200, card, lblReportGroupDoc)
	if e.api.photoCount() != 2 || e.api.photo(1).Method != "sendDocument" {
		t.Fatalf("retry after permission fix failed: count=%d", e.api.photoCount())
	}
}

func TestPrivateGroupPublishDocInitiatorOnly(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, true, func(c *Config) { c.PollInterval = time.Hour })
	setupGroup(t, e)
	g, _ := e.ctrl.Group(ctx, "-10001")
	g.Policy.PrivateDetails = true
	if _, err := e.ctrl.ConfigureGroup(ctx, "100", g.ID, g.Policy); err != nil {
		t.Fatal(err)
	}
	code := e.launchFor(t, 200, 89, lblGroupQuota)
	p, err := e.ctrl.Preview(ctx, "200", control.PreviewRequest{GroupID: "-10001", ContinuationID: code, Input: control.InputRequest{Value: nativeYAML}, Items: []string{"latency.tcp"}, Backends: []string{"b1"}})
	if err != nil {
		t.Fatal(err)
	}
	task, err := e.ctrl.Submit(ctx, "200", control.SubmitRequest{DraftID: p.DraftID, Revision: p.Revision})
	if err != nil {
		t.Fatal(err)
	}
	e.dispatch(task.TaskID)
	e.bot.drain(ctx)

	card := e.api.cardAt(t, -10001, 89)
	findButton(t, card, lblReportDM)
	findButton(t, card, lblPublishGroupDoc)

	// Non-initiator 301 is blocked from publishing to group.
	e.click(t, 301, card, lblPublishGroupDoc)
	if toast := e.api.lastToast(); !strings.Contains(toast, "仅发起人可公开到本群") {
		t.Fatalf("non-initiator publish toast = %q", toast)
	}
	if e.api.photoCount() != 0 {
		t.Fatalf("non-initiator published report to private group")
	}

	// Initiator 200 can explicitly publish lossless PNG document to group.
	e.click(t, 200, card, lblPublishGroupDoc)
	if e.api.photoCount() != 1 || e.api.photo(0).Method != "sendDocument" || e.api.photo(0).ChatID != -10001 || e.api.photo(0).ThreadID != 89 {
		t.Fatalf("initiator publish failed: count=%d", e.api.photoCount())
	}
}

func TestGroupAutoDeliverPageFailureVisibleAndManualResend(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name     string
		langCode string
		wantNote string
		wantBtn  string
		noHan    bool
	}{
		{"zh", "zh-hans", "自动发图失败", lblReportGroupDoc, false},
		{"en", "en-US", "Auto-report failed", tr(langEN, lblReportGroupDoc), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newBotEnv(t, true, func(c *Config) { c.PollInterval = time.Hour })
			setupGroup(t, e)
			l := langFor(tc.langCode)
			if tc.name == "en" {
				if err := e.bot.setUserLangPref(ctx, 200, string(langEN)); err != nil {
					t.Fatal(err)
				}
			}
			code := launchGroupLang(t, e, 200, 91, tc.langCode, tr(l, lblGroupQuota))
			p, err := e.ctrl.Preview(ctx, "200", control.PreviewRequest{GroupID: "-10001", ContinuationID: code, Input: control.InputRequest{Value: nativeYAML}, Items: []string{"latency.tcp"}, Backends: []string{"b1"}})
			if err != nil {
				t.Fatal(err)
			}
			task, err := e.ctrl.Submit(ctx, "200", control.SubmitRequest{DraftID: p.DraftID, Revision: p.Revision})
			if err != nil {
				t.Fatal(err)
			}
			e.dispatch(task.TaskID)

			// Simulate 403 permission failure during automatic deliverPage.
			e.api.mu.Lock()
			e.api.photoTries = 0
			e.api.photoFault = 1
			e.api.photoCode = 403
			e.api.mu.Unlock()
			e.bot.drain(ctx)

			if e.api.photoCount() != 0 {
				t.Fatalf("expected 0 delivered images on 403 fault, got %d", e.api.photoCount())
			}
			card := e.api.cardAt(t, -10001, 91)
			if !strings.Contains(card.Text, tc.wantNote) {
				t.Fatalf("group terminal card swallowed deliverPage error: %q", card.Text)
			}
			if tc.noHan && hasHan(card.Text) {
				t.Fatalf("EN failure card leaked Chinese: %q", card.Text)
			}

			// After permissions are restored, clicking "群内发原图" resends lossless PNG.
			e.clickAs(t, &User{ID: 200, LanguageCode: tc.langCode}, card, tc.wantBtn)
			if e.api.photoCount() != 1 || e.api.photo(0).Method != "sendDocument" {
				t.Fatalf("manual resend failed: count=%d", e.api.photoCount())
			}
		})
	}
}

func TestInviteDefaultAllowPickHTTPContractAndCategorizedItemPickers(t *testing.T) {
	ctx := context.Background()
	e := newBotEnvWithExecutor(t, true, worker.NewLocalExecutor(worker.LocalOptions{StateDir: t.TempDir(), BackendID: "b1"}), func(c *Config) {
		c.PollInterval = time.Hour
	})
	setupGroup(t, e)
	if _, err := e.ctrl.SaveSpeed(ctx, "100", control.SpeedLimits{
		DefaultDownloadSeconds: 15,
		DefaultUploadSeconds:   15,
		DefaultDownloadThreads: 2,
		DefaultUploadThreads:   1,
		MaxDownloadThreads:     4,
		MaxUploadThreads:       2,
	}); err != nil {
		t.Fatal(err)
	}

	// 1. New group invite defaults to AllowPick=true without sponsor adjustment.
	msg := &Message{
		MessageID: 201, ThreadID: 95,
		From:    &User{ID: 200, FirstName: "Sponsor"},
		ReplyTo: &Message{MessageID: 200, From: &User{ID: 301, FirstName: "Guest"}},
		Chat:    Chat{ID: -10001, Type: "supergroup", Title: "Picker Group"},
		Text:    "/invite@TestBot",
	}
	if err := e.bot.HandleUpdate(ctx, Update{Message: msg}); err != nil {
		t.Fatal(err)
	}
	card := e.api.cardAt(t, -10001, 95)
	if !strings.Contains(card.Text, "允许自选") {
		t.Fatalf("new invite card should default to AllowPick=true: %q", card.Text)
	}
	_, invID, _ := strings.Cut(findButton(t, card, "💬 私聊提交").URL, "?start=invite_")

	sess301, err := e.ctrl.TelegramSession(ctx, "301")
	if err != nil {
		t.Fatal(err)
	}
	handler := e.bot.InviteHandler(e.ctrl.HTTPAuthenticator(nil))
	doReq := func(method, path string, body any) *httptest.ResponseRecorder {
		var rBody *bytes.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			rBody = bytes.NewReader(raw)
		} else {
			rBody = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, "http://localhost"+path, rBody)
		req.AddCookie(&http.Cookie{Name: control.SessionCookie, Value: sess301.Token})
		if method != http.MethodGet {
			req.Header.Set(control.CSRFHeader, sess301.CSRF)
			req.Header.Set("Origin", "http://localhost")
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// 2. GET /v1/telegram/invites/{id} returns offered_items and effective speed limits.
	rec := doReq(http.MethodGet, "/v1/telegram/invites/"+invID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET invite = %d body=%s", rec.Code, rec.Body.String())
	}
	var ctxResp inviteContextResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &ctxResp); err != nil {
		t.Fatal(err)
	}
	if !ctxResp.AllowPick || len(ctxResp.OfferedItems) == 0 || ctxResp.Speed == nil {
		t.Fatalf("expected allow_pick, offered_items, speed: %+v", ctxResp)
	}
	if ctxResp.Speed.DefaultDownloadThreads != 2 || ctxResp.Speed.MaxDownloadThreads != 4 || ctxResp.Speed.MaxUploadThreads != 2 {
		t.Fatalf("unexpected invite speed limits: %+v", ctxResp.Speed)
	}

	// 3. POST /preview validates custom items and download/upload threads.
	if r := doReq(http.MethodPost, "/v1/telegram/invites/"+invID+"/preview", map[string]any{
		"input": map[string]any{"value": nativeYAML},
		"items": []string{},
	}); r.Code != http.StatusBadRequest {
		t.Fatalf("empty items should fail 400, got %d %s", r.Code, r.Body.String())
	}
	if r := doReq(http.MethodPost, "/v1/telegram/invites/"+invID+"/preview", map[string]any{
		"input": map[string]any{"value": nativeYAML},
		"items": []string{"nonexistent.item"},
	}); r.Code != http.StatusBadRequest {
		t.Fatalf("unknown item should fail 400, got %d %s", r.Code, r.Body.String())
	}
	if r := doReq(http.MethodPost, "/v1/telegram/invites/"+invID+"/preview", map[string]any{
		"input":            map[string]any{"value": nativeYAML},
		"items":            []string{engine.ItemTCPPing, engine.ItemDownload},
		"download_threads": 8,
	}); r.Code != http.StatusBadRequest || !strings.Contains(r.Body.String(), "threads") {
		t.Fatalf("excess download_threads should fail 400 with threads details, got %d %s", r.Code, r.Body.String())
	}

	okPrev := doReq(http.MethodPost, "/v1/telegram/invites/"+invID+"/preview", map[string]any{
		"input":            map[string]any{"value": nativeYAML},
		"items":            []string{engine.ItemTCPPing, engine.ItemHTTP},
		"download_threads": 4,
		"upload_threads":   2,
	})
	if okPrev.Code != http.StatusOK {
		t.Fatalf("valid custom items + threads preview failed: %d %s", okPrev.Code, okPrev.Body.String())
	}
	var prevResp invitePreviewResponse
	if err := json.Unmarshal(okPrev.Body.Bytes(), &prevResp); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(prevResp.Selection.Selected, []string{engine.ItemTCPPing, engine.ItemHTTP}) {
		t.Fatalf("preview selected items = %v, want [latency.tcp http.get]", prevResp.Selection.Selected)
	}
	if prevResp.Params.DownloadThreads != 4 || prevResp.Params.UploadThreads != 2 {
		t.Fatalf("preview params threads = %+v", prevResp.Params)
	}

	// 4. Sponsor locks invite (AllowPick=false) -> custom items/preset/threads overrides are rejected!
	e.click(t, 200, card, lblAdjust)
	e.click(t, 200, e.api.cardAt(t, -10001, 95), "✓ 允许受邀人自选")
	if r := doReq(http.MethodPost, "/v1/telegram/invites/"+invID+"/preview", map[string]any{
		"input": map[string]any{"value": nativeYAML},
		"items": []string{engine.ItemTCPPing},
	}); r.Code != http.StatusBadRequest {
		t.Fatalf("locked invite custom items should return 400, got %d %s", r.Code, r.Body.String())
	}
	if r := doReq(http.MethodPost, "/v1/telegram/invites/"+invID+"/preview", map[string]any{
		"input":       map[string]any{"value": nativeYAML},
		"preset_kind": "quick",
		"preset_id":   "unlock",
	}); r.Code != http.StatusBadRequest {
		t.Fatalf("locked invite preset override should return 400, got %d %s", r.Code, r.Body.String())
	}
	if r := doReq(http.MethodPost, "/v1/telegram/invites/"+invID+"/preview", map[string]any{
		"input": map[string]any{"value": nativeYAML},
	}); r.Code != http.StatusOK {
		t.Fatalf("locked invite default preview should succeed 200, got %d %s", r.Code, r.Body.String())
	}

	// 5. Sponsor categorized "☑️ 自选检测项" picker updates tg_invites.items in place.
	e.click(t, 200, e.api.cardAt(t, -10001, 95), lblPickItems)
	catCard := e.api.cardAt(t, -10001, 95)
	if !strings.Contains(catCard.Text, "自选检测项") {
		t.Fatalf("sponsor item category card = %q", catCard.Text)
	}
	// Open Connectivity category (🔵 连通性).
	var connBtn string
	for _, row := range catCard.Markup.Rows {
		for _, btn := range row {
			if strings.Contains(btn.Text, "连通性") {
				connBtn = btn.Text
			}
		}
	}
	if connBtn == "" {
		t.Fatalf("missing connectivity category button: %+v", catCard.Markup.Rows)
	}
	e.click(t, 200, catCard, connBtn)
	detailCard := e.api.cardAt(t, -10001, 95)
	// Toggle TCP 延迟 off (assuming multiple items are selected from fast preset).
	e.click(t, 200, detailCard, "✓ TCP 延迟")
	invAfterSponsorPick, _, err := e.bot.readInvite(ctx, invID)
	if err != nil || invAfterSponsorPick.PresetKind != "custom" || slices.Contains(invAfterSponsorPick.Items, engine.ItemTCPPing) {
		t.Fatalf("sponsor item toggle did not persist: kind=%q items=%v err=%v", invAfterSponsorPick.PresetKind, invAfterSponsorPick.Items, err)
	}
	// Re-unlock AllowPick so invitee can also pick custom items in DM.
	e.click(t, 200, e.api.cardAt(t, -10001, 95), lblBackAdjust)
	e.click(t, 200, e.api.cardAt(t, -10001, 95), "☐ 允许受邀人自选")
	e.click(t, 200, e.api.cardAt(t, -10001, 95), lblBackInvite)

	// 6. Invitee DM categorized "☑️ 自选检测项" picker updates dmSess.Items without mutating tg_invites.items.
	e.send(301, "/start invite_"+invID)
	dmGuidance := e.api.cardAt(t, 301, 0)
	findButton(t, dmGuidance, lblPickItems)
	e.click(t, 301, dmGuidance, lblPickItems)
	dmCat := e.api.cardAt(t, 301, 0)
	var dmConnBtn string
	for _, row := range dmCat.Markup.Rows {
		for _, btn := range row {
			if strings.Contains(btn.Text, "连通性") {
				dmConnBtn = btn.Text
			}
		}
	}
	e.click(t, 301, dmCat, dmConnBtn)
	// Re-enable TCP 延迟 in invitee's DM draft!
	e.click(t, 301, e.api.cardAt(t, 301, 0), "○ TCP 延迟")
	// Verify tg_invites.items was NOT mutated by invitee.
	invUnchanged, _, _ := e.bot.readInvite(ctx, invID)
	if slices.Contains(invUnchanged.Items, engine.ItemTCPPing) {
		t.Fatalf("invitee DM toggle mutated tg_invites.items: %v", invUnchanged.Items)
	}
	e.click(t, 301, e.api.cardAt(t, 301, 0), lblBack)
	e.sendDocument(301, "nodes.yaml", []byte(nativeYAML))
	dmPrev := e.api.cardAt(t, 301, 0)
	if !strings.Contains(dmPrev.Text, "自定义检测项") {
		t.Fatalf("invitee preview did not reflect custom picked items: %q", dmPrev.Text)
	}
	e.click(t, 301, dmPrev, "✅ 确认开测")
	tasks, err := e.ctrl.ScopedTasks(ctx, "200", "-10001")
	if err != nil || len(tasks) != 1 {
		t.Fatalf("expected 1 submitted group task, got %v err=%v", tasks, err)
	}
	res := e.result(tasks[0].TaskID)
	if !slices.Contains(res.SelectedItems, engine.ItemTCPPing) {
		t.Fatalf("submitted task did not run invitee's custom picked item: %v", res.SelectedItems)
	}
}

func launchGroupLang(t *testing.T, e *botEnv, user, thread int64, langCode, choice string) string {
	t.Helper()
	ctx := context.Background()
	l := langFor(langCode)
	e.bot.rememberLang(ctx, user, l)
	actor, err := e.ctrl.ResolveTelegram(ctx, strconv.FormatInt(user, 10))
	if err != nil {
		t.Fatal(err)
	}
	msg, err := e.bot.client.sendCard(ctx, -10001, thread, hb(tr(l, "新测试")), nil)
	if err != nil {
		t.Fatal(err)
	}
	kind := "group"
	if choice == tr(l, lblMyQuota) {
		kind = "personal"
	}
	if err := e.bot.chooseGroup(ctx, launch{ID: nonce(), Actor: actor, TGID: user, Chat: -10001, Thread: thread, Card: msg.MessageID}, kind, "", l); err != nil {
		t.Fatal(err)
	}
	card := e.api.cardAt(t, -10001, thread)
	_, code, ok := strings.Cut(findButton(t, card, tr(l, lblDMFill)).URL, "?start=launch_")
	if !ok {
		t.Fatalf("missing launch button on %+v", card)
	}
	return code
}

func TestInviteMidFlightLockDoesNotDeadlockDMSubmission(t *testing.T) {
	ctx := context.Background()
	e := newBotEnvWithExecutor(t, true, worker.NewLocalExecutor(worker.LocalOptions{StateDir: t.TempDir(), BackendID: "b1"}), func(c *Config) {
		c.PollInterval = time.Hour
	})
	setupGroup(t, e)

	msg := &Message{
		MessageID: 301, ThreadID: 96,
		From:    &User{ID: 200, FirstName: "Sponsor"},
		ReplyTo: &Message{MessageID: 300, From: &User{ID: 301, FirstName: "Guest"}},
		Chat:    Chat{ID: -10001, Type: "supergroup", Title: "Lock Group"},
		Text:    "/invite@TestBot",
	}
	if err := e.bot.HandleUpdate(ctx, Update{Message: msg}); err != nil {
		t.Fatal(err)
	}
	groupCard := e.api.cardAt(t, -10001, 96)
	_, invID, _ := strings.Cut(findButton(t, groupCard, "💬 私聊提交").URL, "?start=invite_")

	// 1. Invitee opens DM while AllowPick=true and picks a custom item / preset.
	e.send(301, "/start invite_"+invID)
	e.click(t, 301, e.api.cardAt(t, 301, 0), lblPickItems)
	dmCat := e.api.cardAt(t, 301, 0)
	var connBtn string
	for _, row := range dmCat.Markup.Rows {
		for _, btn := range row {
			if strings.Contains(btn.Text, "连通性") {
				connBtn = btn.Text
			}
		}
	}
	e.click(t, 301, dmCat, connBtn)
	e.click(t, 301, e.api.cardAt(t, 301, 0), "✓ TCP 延迟")

	// 2. Sponsor locks the invite mid-flight (AllowPick=false).
	e.click(t, 200, groupCard, lblAdjust)
	e.click(t, 200, e.api.cardAt(t, -10001, 96), "✓ 允许受邀人自选")
	e.click(t, 200, e.api.cardAt(t, -10001, 96), lblBackInvite)

	// 3. Invitee clicks Back in DM and sends nodes.yaml — must NOT deadlock; submits under sponsor's locked preset!
	e.click(t, 301, e.api.cardAt(t, 301, 0), lblBack)
	e.sendDocument(301, "nodes.yaml", []byte(nativeYAML))
	prevCard := e.api.cardAt(t, 301, 0)
	if !strings.Contains(prevCard.Text, "受邀预览确认") || !strings.Contains(prevCard.Text, "已锁定") {
		t.Fatalf("DM invitee deadlocked after mid-flight lock: %q", prevCard.Text)
	}
	e.click(t, 301, prevCard, "✅ 确认开测")
	tasks, err := e.ctrl.ScopedTasks(ctx, "200", "-10001")
	if err != nil || len(tasks) != 1 {
		t.Fatalf("expected 1 submitted task after mid-flight lock, got %v err=%v", tasks, err)
	}
	// Task must include TCP 延迟 from sponsor's locked preset (not the invitee's stale deselection).
	if res := e.result(tasks[0].TaskID); !slices.Contains(res.SelectedItems, engine.ItemTCPPing) {
		t.Fatalf("locked preset was not honored after mid-flight lock: %v", res.SelectedItems)
	}
}

func TestPreviewThreadsLineFiltersSelectedBackendsOnly(t *testing.T) {
	base := control.Preview{
		Selection: model.ItemSelection{Selected: []string{engine.ItemDownload}},
		BackendSpeed: map[string]control.SpeedEffective{
			"b1": {DefaultDownloadThreads: 1, DefaultUploadThreads: 1},
			"b2": {DefaultDownloadThreads: 4, DefaultUploadThreads: 2},
		},
	}

	// Selecting only b2 must show b2's 4T/2T defaults even though b1 has 1T in BackendSpeed.
	pB2 := base
	pB2.SelectedBackends = []string{"b2"}
	zh := previewThreadsLine(langZH, pB2)
	en := previewThreadsLine(langEN, pB2)
	if !strings.Contains(zh, "下载 4T · 上传 2T") {
		t.Fatalf("b2-only ZH thread line = %q, want 4T/2T", zh)
	}
	if hasHan(en) || !strings.Contains(en, "DL 4T · UL 2T") {
		t.Fatalf("b2-only EN thread line = %q, want DL 4T · UL 2T", en)
	}

	// Selecting only b1 (1T/1T) with no explicit override stays uncluttered.
	pB1 := base
	pB1.SelectedBackends = []string{"b1"}
	if got := previewThreadsLine(langZH, pB1); got != "" {
		t.Fatalf("b1-only single-thread line = %q, want empty", got)
	}

	// Selecting both b1 and b2 combines via min(1,4)=1 -> uncluttered.
	pBoth := base
	pBoth.SelectedBackends = []string{"b1", "b2"}
	if got := previewThreadsLine(langZH, pBoth); got != "" {
		t.Fatalf("combined [b1,b2] line = %q, want empty", got)
	}
}

func TestDeliveryNoteLocalizesPermissionReason(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, true, func(c *Config) { c.PollInterval = time.Hour })
	setupGroup(t, e)
	code := e.launchFor(t, 200, 97, lblGroupQuota)
	p, err := e.ctrl.Preview(ctx, "200", control.PreviewRequest{GroupID: "-10001", ContinuationID: code, Input: control.InputRequest{Value: nativeYAML}, Items: []string{"latency.tcp"}, Backends: []string{"b1"}})
	if err != nil {
		t.Fatal(err)
	}
	task, err := e.ctrl.Submit(ctx, "200", control.SubmitRequest{DraftID: p.DraftID, Revision: p.Revision})
	if err != nil {
		t.Fatal(err)
	}
	e.dispatch(task.TaskID)
	e.api.mu.Lock()
	e.api.photoTries = 0
	e.api.photoFault = 1
	e.api.photoCode = 403
	e.api.mu.Unlock()
	e.bot.drain(ctx)

	zhNote := e.bot.deliveryNote(ctx, langZH, "200", task.TaskID)
	if strings.Contains(zhNote, "permission") || !strings.Contains(zhNote, "机器人缺少发图或发文件权限") {
		t.Fatalf("ZH deliveryNote = %q, want localized Chinese reason", zhNote)
	}
	enNote := e.bot.deliveryNote(ctx, langEN, "200", task.TaskID)
	if hasHan(enNote) || !strings.Contains(enNote, "Bot lacks permission to send images or files") {
		t.Fatalf("EN deliveryNote = %q, want localized English reason without Chinese", enNote)
	}
}
