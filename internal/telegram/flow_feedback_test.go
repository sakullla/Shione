package telegram

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/report"
)

func TestReportCaptionScopePeaksAndMissingResults(t *testing.T) {
	r := control.TaskResult{ResultSet: model.ResultSet{
		State:     model.TaskPartial,
		NodeOrder: []string{"a", "b", "c", "d"},
		NodeNames: map[string]string{"a": "secret.example"},
		Measurements: []model.Measurement{
			{NodeID: "a", Kind: model.MetricDownload, Status: model.StatusSuccess, HasValue: true, Value: 80, Stats: &model.Stats{Peak: 240}},
			{NodeID: "b", Kind: model.MetricDownload, Status: model.StatusSuccess, HasValue: true, Value: 160, Samples: []model.Sample{{Value: 200}}},
			{NodeID: "a", Kind: model.MetricUpload, Status: model.StatusSuccess, HasValue: true, Value: 0},
			{NodeID: "c", Kind: model.MetricDownload, Status: model.StatusTimeout, HasValue: true, Value: 800, Stats: &model.Stats{Peak: 800}},
			{NodeID: "d", Kind: model.MetricDownload, Status: model.StatusUnknown},
		},
	}}
	page := report.PNGPage{Index: 1, Total: 2}
	zh := reportCaption(langZH, r, page, model.SpeedUnitMBs)
	for _, want := range []string{"带宽测速", "4 个节点", "第 2/2 页", "全报告", "↓ 最高均速 20 / 采样峰值 30 MB/s", "↑ 最高均速 0 MB/s", "失败或超时 1 项"} {
		if !strings.Contains(zh, want) {
			t.Errorf("missing %q in %s", want, zh)
		}
	}
	en := reportCaption(langEN, r, page, model.SpeedUnitMbps)
	if hasHan(en) || !strings.Contains(en, "Entire report") || !strings.Contains(en, "Best average 160 / Sample peak 240 Mbps") || strings.Contains(zh+en, "secret.example") {
		t.Fatalf("caption language, scope or privacy mismatch: %q / %q", zh, en)
	}
	r.Measurements = r.Measurements[3:]
	if got := reportCaption(langZH, r, page); strings.Contains(got, "均速") || strings.Contains(got, "峰值") {
		t.Fatalf("failed and missing observations became results: %q", got)
	}
}

func TestReportCaptionCompactDurationAndLines(t *testing.T) {
	now := time.Now()
	started := now.Add(-1234 * time.Millisecond)
	r := control.TaskResult{
		CreatedAt: now.Add(-2000 * time.Millisecond), // queue wait 0.766s <= 2s
		StartedAt: &started,
		ResultSet: model.ResultSet{
			State:       model.TaskCompleted,
			NodeOrder:   []string{"a"},
			GeneratedAt: now,
			Measurements: []model.Measurement{
				{NodeID: "a", Kind: model.MetricDownload, Threads: 4, Status: model.StatusSuccess, HasValue: true, Value: 80},
			},
		},
	}
	page := report.PNGPage{Index: 0, Total: 1}
	shortWait := reportCaption(langZH, r, page)
	if !strings.Contains(shortWait, "用时 1.2s") || strings.Contains(shortWait, "总计") || strings.Contains(shortWait, "ms") {
		t.Fatalf("expected 0.1s rounded duration without redundant total: %q", shortWait)
	}
	if lines := strings.Split(shortWait, "\n"); len(lines) > 3 {
		t.Fatalf("caption exceeded 3 lines (%d): %q", len(lines), shortWait)
	}
	r.CreatedAt = now.Add(-5 * time.Second) // queue wait > 2s
	longWait := reportCaption(langZH, r, page)
	if !strings.Contains(longWait, "用时 1.2s") || !strings.Contains(longWait, "总计 5.0s") {
		t.Fatalf("expected total duration when queue wait > 2s: %q", longWait)
	}
}

func TestDirectBackendDisappearsBeforeComparison(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	registerBackend(t, e, "b2", "二号", false)
	if _, err := e.ctrl.SaveTaskSettings(ctx, "100", control.TaskSettings{MaxBackends: 2}); err != nil {
		t.Fatal(err)
	}
	e.send(200, nativeYAML)
	card := func() sentMessage { return e.api.cardAt(t, 200, 0) }
	e.click(t, 200, card(), lblMultiSelectBackend)
	e.click(t, 200, card(), "○ 🟢 本地")
	e.click(t, 200, card(), "○ 🟢 二号")
	both := card()
	if _, err := e.ctrl.Heartbeat(ctx, "100", "b2", model.BackendOffline, nil); err != nil {
		t.Fatal(err)
	}
	e.click(t, 200, both, "🚀 开始测试（2）")
	updated := card()
	if len(e.tasks("200")) != 0 || updated.ID != both.ID || !strings.Contains(updated.Text, "请核对选择") || !strings.Contains(updated.Text, "本地") {
		t.Fatalf("missing reselection on original card: %+v", updated)
	}
	e.click(t, 200, both, "🚀 开始测试（2）")
	if len(e.tasks("200")) != 0 {
		t.Fatal("replaying a stale two-backend action launched a different test")
	}
	e.click(t, 200, updated, "🚀 开始测试（1）")
	e.click(t, 200, updated, "🚀 开始测试（1）")
	jobs := e.tasks("200")
	if len(jobs) != 1 {
		t.Fatalf("expected exactly one confirmed task, got %d", len(jobs))
	}
	if got := e.result(jobs[0].TaskID).Backends; len(got) != 1 || got[0] != "b1" {
		t.Fatalf("unexpected backends %v", got)
	}
}

func TestPrivatePhotoFailureKeepsTaskAndRecovery(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, true, func(c *Config) { c.PollInterval = time.Hour })
	e.send(200, nativeYAML)
	original := e.api.cardAt(t, 200, 0)
	task := e.tasks("200")[0].TaskID
	e.dispatch(task)
	before := e.result(task)
	e.api.mu.Lock()
	e.api.photoFault, e.api.photoCode = 1, 403
	e.api.mu.Unlock()
	e.bot.drain(ctx)
	card := e.api.cardAt(t, 200, 0)
	if card.ID != original.ID || !strings.Contains(card.Text, stateBadge(langZH, before.State)) || !strings.Contains(card.Text, "自动发图失败") || !strings.Contains(card.Text, "权限") || e.api.photoCount() != 0 {
		t.Fatalf("delivery error hidden or task outcome lost: %q", card.Text)
	}
	e.click(t, 200, card, "📥 获取报告")
	if e.api.photoCount() != 1 || len(e.tasks("200")) != 1 || e.result(task).State != before.State {
		t.Fatalf("manual recovery changed task or did not send report: %d", e.api.photoCount())
	}
}

func TestAlbumRestartUncertainPageNeverMarksDeliverySent(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false, pagedReportConfig)
	e.send(200, nativeYAML)
	task := e.tasks("200")[0].TaskID
	e.dispatch(task)
	// Simulate a restart after page one was delivered and the second
	// Telegram request left without a receipt, before the delivery update.
	if _, err := e.bot.db.ExecContext(ctx, "INSERT INTO tg_pages(task,chat,page,state) VALUES(?,200,1,'sent'),(?,200,2,'uncertain')", task, task); err != nil {
		t.Fatal(err)
	}
	e.bot.Close()
	next, err := New(e.bot.cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	next.drain(ctx)
	next.drain(ctx)
	var state string
	if err := next.db.QueryRowContext(ctx, "SELECT state FROM tg_delivery WHERE task=? AND chat=200", task).Scan(&state); err != nil {
		t.Fatal(err)
	}
	body := e.api.cardAt(t, 200, 0).Text
	if state != "uncertain" || e.api.photoCount() != 0 || !strings.Contains(body, "已送达 1/4 页") || !strings.Contains(body, "第 2 页送达不确定") || !strings.Contains(body, "先核对") {
		t.Fatalf("state=%s photos=%d body=%q", state, e.api.photoCount(), body)
	}
}

func TestInviteQuotaAndAudienceReflectPolicy(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, true)
	setupGroup(t, e)
	on, off := true, false
	for _, tc := range []struct {
		direct                       *bool
		private, listed, disableAuto bool
		group, personal              string
	}{
		{nil, false, true, false, "群内直出图", "私聊看图"},
		{nil, false, false, true, "群内按需发图", "私聊看图"},
		{&off, false, true, false, "群内按需发图", "私聊看图"},
		{&on, false, true, true, "群内直出图", "群内直出图"},
		{&on, true, true, false, "私聊看图", "私聊看图"},
	} {
		g, err := e.ctrl.Group(ctx, "-10001")
		if err != nil {
			t.Fatal(err)
		}
		g.Policy.DirectImage, g.Policy.PrivateDetails, g.Policy.ListedOnly = tc.direct, tc.private, tc.listed
		g.Policy.TelegramUsers = []string{"200"}
		if _, err = e.ctrl.ConfigureGroup(ctx, "100", g.ID, g.Policy); err != nil {
			t.Fatal(err)
		}
		e.bot.cfg.DisableAutoReport = tc.disableAuto
		for id, want := range map[string]string{g.ID: "本群额度 · " + tc.group, "": "个人额度 · " + tc.personal} {
			if got := e.bot.inviteQuotaDisplay(ctx, langZH, -10001, id); got != want {
				t.Errorf("policy %+v got %q want %q", tc, got, want)
			}
			if got := e.bot.inviteQuotaDisplay(ctx, langEN, -10001, id); hasHan(got) || !strings.Contains(got, "quota") {
				t.Errorf("EN audience = %q", got)
			}
		}
	}
}

func TestPinnedBackendOfflineNeedsExplicitChoiceWithOneAlternative(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	registerBackend(t, e, "b2", "二号", false)
	if _, err := e.ctrl.SaveUserPreferences(ctx, "200", control.UserPreferences{DefaultBackends: []string{"b2"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ctrl.Heartbeat(ctx, "100", "b2", model.BackendOffline, nil); err != nil {
		t.Fatal(err)
	}
	e.send(200, nativeYAML)
	card := e.api.cardAt(t, 200, 0)
	if len(e.tasks("200")) != 0 || !strings.Contains(card.Text, "默认测速后端当前离线") {
		t.Fatalf("silent fallback from a pinned backend: %q", card.Text)
	}
	e.click(t, 200, card, "🟢 本地")
	jobs := e.tasks("200")
	if len(jobs) != 1 {
		t.Fatalf("selection created %d tasks", len(jobs))
	}
	if got := e.result(jobs[0].TaskID).Backends; len(got) != 1 || got[0] != "b1" {
		t.Fatalf("selection did not reuse the original input: %+v", jobs)
	}
}

func TestGroupInviteDoesNotEchoSubscription(t *testing.T) {
	e := newBotEnv(t, false)
	setupGroup(t, e)
	e.groupSend(t, 200, 71, "/invite@TestBot https://secret.example/sub?token=private")
	body := e.api.cardAt(t, -10001, 71).Text
	if strings.Contains(body, "secret.example") || strings.Contains(body, "token=") || !strings.Contains(body, "私聊提交") {
		t.Fatalf("unexpected invitation input warning: %q", body)
	}
}

func TestManualGroupUploadRechecksPolicyBetweenPages(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false, func(c *Config) { c.PageSize = 1 })
	setupGroup(t, e)
	code := e.launchFor(t, 200, 91, lblGroupQuota)
	p, err := e.ctrl.Preview(ctx, "200", control.PreviewRequest{
		GroupID: "-10001", ContinuationID: code, Input: control.InputRequest{Value: nativeYAML}, Items: []string{"latency.tcp"}, Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	task, err := e.ctrl.Submit(ctx, "200", control.SubmitRequest{DraftID: p.DraftID, Revision: p.Revision})
	if err != nil {
		t.Fatal(err)
	}
	e.dispatch(task.TaskID)
	e.bot.drain(ctx)
	e.api.mu.Lock()
	e.api.mediaGroupFault = true
	e.api.afterPhoto = func(n int) {
		if n != 1 {
			return
		}
		g, err := e.ctrl.Group(ctx, "-10001")
		if err != nil {
			t.Error(err)
			return
		}
		g.Policy.PrivateDetails = true
		if _, err := e.ctrl.ConfigureGroup(ctx, "100", g.ID, g.Policy); err != nil {
			t.Error(err)
		}
	}
	e.api.mu.Unlock()
	e.click(t, 301, e.api.cardAt(t, -10001, 91), lblReportGroupDoc)
	if e.api.photoCount() != 1 || e.api.photo(0).ThreadID != 91 || !strings.Contains(e.api.lastToast(), toastGroupChanged) {
		t.Fatalf("group permissions changed mid-upload, photos=%d toast=%q", e.api.photoCount(), e.api.lastToast())
	}
}
