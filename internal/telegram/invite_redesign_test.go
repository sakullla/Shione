package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/worker"
)

func (f *fakeTelegram) lastToast() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.toasts) == 0 {
		return ""
	}
	return f.toasts[len(f.toasts)-1]
}

func TestGroupCommandChecksMembershipOnce(t *testing.T) {
	e := newBotEnv(t, false, func(c *Config) { c.PollInterval = time.Hour })
	setupGroup(t, e)
	for _, cmd := range []string{"/invite@TestBot", "/test@TestBot"} {
		e.api.mu.Lock()
		before := e.api.memberChecks
		e.api.mu.Unlock()
		e.groupSend(t, 200, 9, cmd)
		e.api.mu.Lock()
		checks := e.api.memberChecks - before
		e.api.mu.Unlock()
		if checks != 1 {
			t.Errorf("%s made %d Telegram membership requests, want 1", cmd, checks)
		}
	}
	e.api.mu.Lock()
	e.api.nonMember = map[int64]bool{200: true}
	e.api.mu.Unlock()
	e.groupSend(t, 200, 9, "/invite@TestBot")
	var invites int
	if err := e.bot.db.QueryRow("SELECT count(*) FROM tg_invites").Scan(&invites); err != nil || invites != 2 {
		t.Fatalf("after leaving group: invites=%d err=%v", invites, err)
	}
}

func TestInviteSchemaMigrationIdempotentAndDropsLegacyTrigger(t *testing.T) {
	e := newBotEnv(t, false)
	// Simulate an upgraded database that still had the legacy auto-delete trigger.
	if _, err := e.bot.db.Exec(`CREATE TRIGGER IF NOT EXISTS tg_delete_delivered_invitation
		AFTER UPDATE OF state ON tg_delivery
		WHEN NEW.kind='group' AND NEW.state='sent' AND OLD.state<>'sent'
		BEGIN
			SELECT 1;
		END`); err != nil {
		t.Fatal(err)
	}
	if err := e.bot.openDelivery(); err != nil {
		t.Fatalf("second openDelivery() failed: %v", err)
	}
	var triggerCount int
	if err := e.bot.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='trigger' AND name='tg_delete_delivered_invitation'`).Scan(&triggerCount); err != nil {
		t.Fatal(err)
	}
	if triggerCount != 0 {
		t.Fatalf("legacy trigger tg_delete_delivered_invitation still exists (%d)", triggerCount)
	}
	// Verify extended tg_invites columns and tg_source_deletes.warn exist.
	for _, col := range []string{"sponsor_name", "claimed_by", "claim_expires", "preset_kind", "allow_pick", "require_confirm", "personal_group_report", "state", "task_id"} {
		var found int
		if err := e.bot.db.QueryRow(`SELECT count(*) FROM pragma_table_info('tg_invites') WHERE name=?`, col).Scan(&found); err != nil || found != 1 {
			t.Fatalf("tg_invites missing column %q (found=%d err=%v)", col, found, err)
		}
	}
	var warnCol int
	if err := e.bot.db.QueryRow(`SELECT count(*) FROM pragma_table_info('tg_source_deletes') WHERE name='warn'`).Scan(&warnCol); err != nil || warnCol != 1 {
		t.Fatalf("tg_source_deletes missing warn column (found=%d err=%v)", warnCol, err)
	}
}

func TestUnallocatedDisabledAndAllowlistedGroupOnboardingCard(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)

	// 1. Unallocated group shows copyable group ID and admin allocation path.
	unallocMsg := &Message{MessageID: 10, ThreadID: 5, From: &User{ID: 200, FirstName: "Alice"}, Chat: Chat{ID: -100999, Type: "supergroup", Title: "Unalloc"}, Text: "/invite"}
	if err := e.bot.HandleUpdate(ctx, Update{Message: unallocMsg}); err != nil {
		t.Fatal(err)
	}
	card := e.api.cardAt(t, -100999, 5)
	if !strings.Contains(card.Text, "<code>-100999</code>") || !strings.Contains(card.Text, "尚未在管理后台分配") || !strings.Contains(card.Text, "群组分配") {
		t.Fatalf("unallocated onboarding card = %q", card.Text)
	}

	// 2. Disabled group shows disabled reason.
	setupGroup(t, e)
	g, err := e.ctrl.Group(ctx, "-10001")
	if err != nil {
		t.Fatal(err)
	}
	g.Policy.Enabled = false
	if _, err := e.ctrl.ConfigureGroup(ctx, "100", g.ID, g.Policy); err != nil {
		t.Fatal(err)
	}
	disMsg := &Message{MessageID: 11, ThreadID: 5, From: &User{ID: 200}, Chat: Chat{ID: -10001, Type: "supergroup"}, Text: "/invite"}
	if err := e.bot.HandleUpdate(ctx, Update{Message: disMsg}); err != nil {
		t.Fatal(err)
	}
	disCard := e.api.cardAt(t, -10001, 5)
	if !strings.Contains(disCard.Text, "<code>-10001</code>") || !strings.Contains(disCard.Text, "停用") {
		t.Fatalf("disabled onboarding card = %q", disCard.Text)
	}

	// 3. Allowlist group rejects non-listed member with allowlist guidance.
	g.Policy.Enabled = true
	g.Policy.ListedOnly = true
	g.Policy.TelegramUsers = []string{"200"}
	if _, err := e.ctrl.ConfigureGroup(ctx, "100", g.ID, g.Policy); err != nil {
		t.Fatal(err)
	}
	nonListed := &Message{MessageID: 12, ThreadID: 5, From: &User{ID: 301}, Chat: Chat{ID: -10001, Type: "supergroup"}, Text: "/invite"}
	if err := e.bot.HandleUpdate(ctx, Update{Message: nonListed}); err != nil {
		t.Fatal(err)
	}
	allowCard := e.api.cardAt(t, -10001, 5)
	if !strings.Contains(allowCard.Text, "<code>-10001</code>") || !strings.Contains(allowCard.Text, "白名单") {
		t.Fatalf("allowlist onboarding card = %q", allowCard.Text)
	}
}

func TestNonAdminCommandDeleteSuppressesDMWarningWhileSensitiveSourceWarns(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false, func(c *Config) { c.PollInterval = time.Hour })
	setupGroup(t, e)
	e.api.mu.Lock()
	e.api.deleteError = 400
	e.api.mu.Unlock()

	// 1. Plain /invite command without sensitive content: delete fails silently with ZERO DM warnings.
	invMsg := &Message{MessageID: 40, ThreadID: 9, From: &User{ID: 200}, Chat: Chat{ID: -10001, Type: "supergroup"}, Text: "/invite"}
	if err := e.bot.HandleUpdate(ctx, Update{Message: invMsg}); err != nil {
		t.Fatal(err)
	}
	e.bot.cleanGroupSources(ctx)
	if strings.Contains(e.api.allMessages(), "源消息未能删除") {
		t.Fatalf("plain /invite triggered spurious DM delete warning:\n%s", e.api.allMessages())
	}

	// 2. Group /test carrying sensitive YAML: queued immediately on receipt (warn=1)
	// and delete failure STILL warns user privately without waiting for a button tap.
	testMsg := &Message{MessageID: 41, ThreadID: 9, From: &User{ID: 200}, Chat: Chat{ID: -10001, Type: "supergroup"}, Text: "/test@TestBot " + nativeYAML}
	if err := e.bot.HandleUpdate(ctx, Update{Message: testMsg}); err != nil {
		t.Fatal(err)
	}
	e.bot.cleanGroupSources(ctx)
	if !strings.Contains(e.api.allMessages(), "源消息未能删除") {
		t.Fatalf("sensitive /test source did NOT send DM delete warning:\n%s", e.api.allMessages())
	}
}

func TestOpenInviteConcurrentClaimLeaseExpiryAndSweep(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false, func(c *Config) { c.PollInterval = time.Hour })
	setupGroup(t, e)

	// Bare /invite open #unlock creates an open first-come-first-served invite.
	msg := &Message{MessageID: 50, ThreadID: 12, From: &User{ID: 200, FirstName: "Sponsor"}, Chat: Chat{ID: -10001, Type: "supergroup", Title: "Dev Group"}, Text: "/invite open #unlock"}
	if err := e.bot.HandleUpdate(ctx, Update{Message: msg}); err != nil {
		t.Fatal(err)
	}
	card := e.api.cardAt(t, -10001, 12)
	if !strings.Contains(card.Text, "开放测试邀请") || !strings.Contains(card.Text, "全量解锁") {
		t.Fatalf("open invite card = %q", card.Text)
	}
	_, invID, ok := strings.Cut(findButton(t, card, "💬 私聊提交").URL, "?start=invite_")
	if !ok {
		t.Fatalf("missing invite link on card: %+v", card.Markup)
	}

	// Concurrent claim race between members 301 and 302: exactly 1 succeeds!
	var wg sync.WaitGroup
	results := make([]error, 2)
	users := []struct {
		id   int64
		name string
	}{{301, "Bob"}, {302, "Carol"}}
	for i, u := range users {
		wg.Add(1)
		go func(idx int, tg int64, name string) {
			defer wg.Done()
			_, _, results[idx] = e.bot.claimInvite(ctx, invID, tg, name, true)
		}(i, u.id, u.name)
	}
	wg.Wait()
	winners, conflicts := 0, 0
	var winnerID int64
	for i, err := range results {
		if err == nil {
			winners++
			winnerID = users[i].id
		} else if strings.Contains(err.Error(), "正由其他群成员填写中") {
			conflicts++
		} else {
			t.Fatalf("unexpected claim error for user %d: %v", users[i].id, err)
		}
	}
	if winners != 1 || conflicts != 1 {
		t.Fatalf("concurrent open claim: winners=%d conflicts=%d results=%v", winners, conflicts, results)
	}

	// Group card updated in place to claimed state.
	claimedCard := e.api.cardAt(t, -10001, 12)
	if claimedCard.ID != card.ID || !strings.Contains(claimedCard.Text, "填写中") {
		t.Fatalf("claimed card did not edit in place: id=%d want=%d text=%q", claimedCard.ID, card.ID, claimedCard.Text)
	}

	// After 2m lease expires, sweepInvites releases lease back to open and updates group card in place.
	now := e.bot.now().Add(3 * time.Minute)
	e.bot.now = func() time.Time { return now }
	e.bot.sweepInvites(ctx)
	reopened := e.api.cardAt(t, -10001, 12)
	if reopened.ID != card.ID || !strings.Contains(reopened.Text, "本群开放") {
		t.Fatalf("card after lease sweep = %q", reopened.Text)
	}

	// Loser can now claim it!
	loserID := int64(302)
	if winnerID == 302 {
		loserID = 301
	}
	if _, _, err := e.bot.claimInvite(ctx, invID, loserID, "Next", true); err != nil {
		t.Fatalf("claim after lease expiry failed: %v", err)
	}

	// After 15m TTL passes, sweepInvites expires the invite and removes submit buttons.
	now = now.Add(13 * time.Minute)
	e.bot.now = func() time.Time { return now }
	e.bot.sweepInvites(ctx)
	expiredCard := e.api.cardAt(t, -10001, 12)
	if expiredCard.ID != card.ID || !strings.Contains(expiredCard.Text, "测试邀请已过期") {
		t.Fatalf("expired card = %q", expiredCard.Text)
	}
	findButton(t, expiredCard, "🔁 重新发起")
	if strings.Contains(expiredCard.Text, "私聊提交") {
		t.Fatalf("expired card leaked submit copy: %q", expiredCard.Text)
	}
	for _, row := range expiredCard.Markup.Rows {
		for _, btn := range row {
			if strings.Contains(btn.URL, "invite_") {
				t.Fatalf("expired card kept dead submit button: %+v", btn)
			}
		}
	}
}

func TestSponsorAdjustmentPanelRequireConfirmAndReissueInPlace(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false, func(c *Config) {
		c.PollInterval = time.Hour
		c.MiniAppName = "shioneapp"
	})
	setupGroup(t, e)

	// Targeted invite to member 301.
	msg := &Message{
		MessageID: 60, ThreadID: 21,
		From:    &User{ID: 200, FirstName: "Sponsor"},
		ReplyTo: &Message{MessageID: 59, From: &User{ID: 301, FirstName: "Guest"}},
		Chat:    Chat{ID: -10001, Type: "supergroup", Title: "Alpha Group"},
		Text:    "/invite",
	}
	if err := e.bot.HandleUpdate(ctx, Update{Message: msg}); err != nil {
		t.Fatal(err)
	}
	card := e.api.cardAt(t, -10001, 21)
	// With MiniAppName configured, primary button is Mini App startapp=invite_<id>.
	miniBtn := findButton(t, card, "🌐 网页提交")
	if miniBtn.Style != "primary" || !strings.Contains(miniBtn.URL, "?startapp=invite_") {
		t.Fatalf("mini app CTA = %+v", miniBtn)
	}
	dmBtn := findButton(t, card, "💬 私聊提交")
	_, invID, _ := strings.Cut(dmBtn.URL, "?start=invite_")

	// Non-sponsor clicking Change preset or Cancel gets explicit toast and card does NOT change.
	e.click(t, 301, card, lblChangePreset)
	if toast := e.api.lastToast(); !strings.Contains(toast, "仅发起人") {
		t.Fatalf("non-sponsor preset toast = %q", toast)
	}
	if after := e.api.cardAt(t, -10001, 21); after.Text != card.Text {
		t.Fatalf("non-sponsor mutated card: %q", after.Text)
	}

	// Sponsor switches preset directly on the compact invite card in place.
	e.click(t, 200, card, lblChangePreset)
	e.click(t, 200, e.api.cardAt(t, -10001, 21), "🎬 全量解锁")
	updatedCard := e.api.cardAt(t, -10001, 21)
	if updatedCard.ID != card.ID || !strings.Contains(updatedCard.Text, "全量解锁") {
		t.Fatalf("preset not updated in place: %q", updatedCard.Text)
	}
	// Enable RequireConfirm on the invite and verify pending_confirm & reissue preserve it.
	if _, err := e.bot.db.ExecContext(ctx, "UPDATE tg_invites SET require_confirm=1 WHERE id=?", invID); err != nil {
		t.Fatal(err)
	}
	invRec, lnRec, _ := e.bot.readInvite(ctx, invID)
	e.bot.syncGroupInviteCard(ctx, lnRec, invRec, langZH)
	updatedCard = e.api.cardAt(t, -10001, 21)
	if updatedCard.ID != card.ID || !strings.Contains(updatedCard.Text, "需发起人确认") || !strings.Contains(updatedCard.Text, "允许自选") {
		t.Fatalf("updated invite card = %q", updatedCard.Text)
	}

	// Simulate sponsor NEVER having started DM with the bot (403 on DM sendMessage).
	e.api.mu.Lock()
	e.api.blockedDM = map[int64]bool{200: true}
	e.api.mu.Unlock()

	// Invitee 301 opens DM, switches preset, sends YAML, filters, and submits for confirmation!
	e.send(301, "/start invite_"+invID)
	guidance := e.api.cardAt(t, 301, 0)
	if !strings.Contains(guidance.Text, "Alpha Group") || !strings.Contains(guidance.Text, "绝不发往群聊") {
		t.Fatalf("DM guidance card = %q", guidance.Text)
	}
	findButton(t, guidance, "🌐 网页提交")
	findButton(t, guidance, "⚡ 快捷方案")
	findButton(t, guidance, "❌ 放弃邀请")

	e.sendDocument(301, "nodes.yaml", []byte(nativeYAML))
	preview := e.api.cardAt(t, 301, 0)
	if !strings.Contains(preview.Text, "受邀预览确认") {
		t.Fatalf("preview confirm card = %q", preview.Text)
	}
	// Keyword filter in DM preview card.
	e.click(t, 301, preview, "🔍 关键词筛选")
	e.send(301, "JP")
	filteredPreview := e.api.cardAt(t, 301, 0)
	if !strings.Contains(filteredPreview.Text, "筛选后 1 个") {
		t.Fatalf("filtered preview card = %q", filteredPreview.Text)
	}
	e.click(t, 301, filteredPreview, "📤 提交给发起人确认")

	// Verify tg_active cleared for invitee 301.
	if slot, _ := e.bot.activeKey(ctx, 301); strings.HasPrefix(slot, "invite_") {
		t.Fatalf("tg_active not cleared after submit: %q", slot)
	}

	// Verify group card updated in place to pending_confirm with DIRECT sponsor links and NO phantom button text!
	pendingCard := e.api.cardAt(t, -10001, 21)
	if pendingCard.ID != card.ID || !strings.Contains(pendingCard.Text, "等待发起人确认") {
		t.Fatalf("pending_confirm group card = %+v", pendingCard)
	}
	if strings.Contains(e.api.allMessages(), "发起人查看草稿") {
		t.Fatalf("legacy phantom button text leaked into messages:\n%s", e.api.allMessages())
	}
	confirmDM := findButton(t, pendingCard, "✅ 前往私聊确认")
	if !strings.Contains(confirmDM.URL, "?start=launch_"+invID) {
		t.Fatalf("sponsor confirm DM link = %q", confirmDM.URL)
	}
	confirmWeb := findButton(t, pendingCard, "🌐 在工作台继续")
	if !strings.Contains(confirmWeb.URL, "?startapp=launch_"+invID) {
		t.Fatalf("sponsor confirm web link = %q", confirmWeb.URL)
	}

	// Sponsor cancels pending invite -> card converges to canceled -> sponsor clicks Reissue -> edits SAME card in place!
	e.api.mu.Lock()
	e.api.blockedDM[200] = false
	e.api.mu.Unlock()
	e.click(t, 200, pendingCard, "✖ 取消")
	canceledCard := e.api.cardAt(t, -10001, 21)
	if canceledCard.ID != card.ID || !strings.Contains(canceledCard.Text, "测试邀请已取消") {
		t.Fatalf("canceled card = %+v", canceledCard)
	}
	e.click(t, 200, canceledCard, "🔁 重新发起")
	reissuedCard := e.api.cardAt(t, -10001, 21)
	if reissuedCard.ID != card.ID || !strings.Contains(reissuedCard.Text, "测试邀请") || !strings.Contains(reissuedCard.Text, "需发起人确认") {
		t.Fatalf("reissued card did not preserve config in place: %+v", reissuedCard)
	}
	newDM := findButton(t, reissuedCard, "💬 私聊提交")
	if newDM.URL == dmBtn.URL {
		t.Fatal("reissued invite reused old ID instead of generating a new ID")
	}
}

func TestInviteeSingleTaskReportClosureInPrivateGroupAndPersonalQuota(t *testing.T) {
	ctx := context.Background()
	e := newBotEnvWithExecutor(t, true, worker.NewLocalExecutor(worker.LocalOptions{StateDir: t.TempDir(), BackendID: "b1"}), func(c *Config) {
		c.PollInterval = time.Hour
	})
	setupGroup(t, e)
	// Enable PrivateDetails + ListedOnly (only sponsor 200 is on allowlist; invitee 301 is a regular ungranted group member).
	g, err := e.ctrl.Group(ctx, "-10001")
	if err != nil {
		t.Fatal(err)
	}
	g.Policy.PrivateDetails = true
	g.Policy.ListedOnly = true
	g.Policy.TelegramUsers = []string{"200"}
	if _, err := e.ctrl.ConfigureGroup(ctx, "100", g.ID, g.Policy); err != nil {
		t.Fatal(err)
	}

	// Sponsor 200 invites ungranted member 301.
	msg := &Message{
		MessageID: 70, ThreadID: 33,
		From:    &User{ID: 200, FirstName: "Sponsor"},
		ReplyTo: &Message{MessageID: 69, From: &User{ID: 301, FirstName: "Guest"}},
		Chat:    Chat{ID: -10001, Type: "supergroup"},
		Text:    "/invite",
	}
	if err := e.bot.HandleUpdate(ctx, Update{Message: msg}); err != nil {
		t.Fatal(err)
	}
	card := e.api.cardAt(t, -10001, 33)
	_, invID, _ := strings.Cut(findButton(t, card, "💬 私聊提交").URL, "?start=invite_")
	e.send(301, "/start invite_"+invID)
	e.sendDocument(301, "nodes.yaml", []byte(nativeYAML))
	e.click(t, 301, e.api.cardAt(t, 301, 0), "✅ 确认开测")

	tasks, err := e.ctrl.ScopedTasks(ctx, "200", "-10001")
	if err != nil || len(tasks) != 1 {
		t.Fatalf("tasks = %v err=%v", tasks, err)
	}
	e.dispatch(tasks[0].TaskID)
	e.bot.drain(ctx)

	// Group topic must NOT have any report image (PrivateDetails + ListedOnly).
	if e.api.photoCount() != 0 {
		t.Fatalf("private/listed group leaked %d report images", e.api.photoCount())
	}
	doneCard := e.api.cardAt(t, -10001, 33)

	// Unrelated 3rd member 302 clicking "私聊看原图" MUST be rejected!
	e.click(t, 302, doneCard, lblReportDM)
	if toast := e.api.lastToast(); !strings.Contains(toast, "仅发起人可操作") {
		t.Fatalf("3rd party group-report toast = %q", toast)
	}
	if e.api.photoCount() != 0 {
		t.Fatal("3rd party received report image")
	}

	// Verified ungranted invitee 301 clicking "私聊看原图" MUST receive the report in DM!
	e.click(t, 301, doneCard, lblReportDM)
	if e.api.photoCount() != 1 || e.api.photo(0).ChatID != 301 {
		t.Fatalf("invitee did not receive DM report: count=%d", e.api.photoCount())
	}
	// Invitee 301 STILL has NO personal grant and cannot list personal or group tasks!
	if _, err := e.ctrl.Backends(ctx, "301"); err == nil {
		t.Fatal("invitee gained personal backends grant")
	}
	if _, err := e.ctrl.ScopedTasks(ctx, "301", "-10001"); err == nil {
		t.Fatal("non-allowlisted invitee gained ScopedTasks access")
	}

	// If invitee 301 leaves the group, fail-closed immediately blocks subsequent report requests!
	e.api.mu.Lock()
	e.api.nonMember = map[int64]bool{301: true}
	e.api.mu.Unlock()
	e.click(t, 301, doneCard, lblReportDM)
	if e.api.photoCount() != 1 {
		t.Fatal("removed member was still able to fetch report image")
	}
	if toast := e.api.lastToast(); !strings.Contains(toast, "群成员身份") {
		t.Fatalf("removed member toast = %q", toast)
	}
}

func TestPersonalQuotaGroupInviteDeliveryAndGroupPolicyDirectImage(t *testing.T) {
	for _, allowDirectImage := range []bool{false, true} {
		name := "direct_image_off"
		if allowDirectImage {
			name = "direct_image_on"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			e := newBotEnvWithExecutor(t, true, worker.NewLocalExecutor(worker.LocalOptions{StateDir: t.TempDir(), BackendID: "b1"}), func(c *Config) {
				c.PollInterval = time.Hour
			})
			setupGroup(t, e)
			g, _ := e.ctrl.Group(ctx, "-10001")
			g.Policy.DirectImage = &allowDirectImage
			if _, err := e.ctrl.ConfigureGroup(ctx, "100", g.ID, g.Policy); err != nil {
				t.Fatal(err)
			}

			msg := &Message{
				MessageID: 80, ThreadID: 44,
				From:    &User{ID: 200, FirstName: "Sponsor"},
				ReplyTo: &Message{MessageID: 79, From: &User{ID: 301, FirstName: "Guest"}},
				Chat:    Chat{ID: -10001, Type: "supergroup"},
				Text:    "/invite",
			}
			if err := e.bot.HandleUpdate(ctx, Update{Message: msg}); err != nil {
				t.Fatal(err)
			}
			card := e.api.cardAt(t, -10001, 44)
			_, invID, _ := strings.Cut(findButton(t, card, "💬 私聊提交").URL, "?start=invite_")
			if _, err := e.bot.db.ExecContext(ctx, "UPDATE tg_launches SET group_id='' WHERE id=?", invID); err != nil {
				t.Fatal(err)
			}
			invRec, lnRec, _ := e.bot.readInvite(ctx, invID)
			e.bot.syncGroupInviteCard(ctx, lnRec, invRec, langZH)
			updated := e.api.cardAt(t, -10001, 44)
			if allowDirectImage && !strings.Contains(updated.Text, "个人额度 · 群内直出图") {
				t.Fatalf("expected direct-image quota display, got: %q", updated.Text)
			}
			if !allowDirectImage && !strings.Contains(updated.Text, "个人额度 · 私聊看图") {
				t.Fatalf("expected DM-only quota display, got: %q", updated.Text)
			}

			e.send(301, "/start invite_"+invID)
			e.sendDocument(301, "nodes.yaml", []byte(nativeYAML))
			e.click(t, 301, e.api.cardAt(t, 301, 0), "✅ 确认开测")

			tasks := e.tasks("200")
			if len(tasks) != 1 || tasks[0].GroupID != "" {
				t.Fatalf("expected 1 personal-quota task, got %+v", tasks)
			}
			e.dispatch(tasks[0].TaskID)
			e.bot.drain(ctx)

			groupCard := e.api.cardAt(t, -10001, 44)
			if groupCard.ID != card.ID || !strings.Contains(groupCard.Text, "完成") {
				t.Fatalf("personal-quota group card did not update in place to terminal state: %+v", groupCard)
			}
			if allowDirectImage {
				if e.api.photoCount() != 1 || e.api.photo(0).ChatID != -10001 {
					t.Fatalf("expected group report image when policy.direct_image=true, got count=%d", e.api.photoCount())
				}
			} else {
				if e.api.photoCount() != 0 {
					t.Fatalf("expected no group image when policy.direct_image=false, got %d", e.api.photoCount())
				}
				// Invitee 301 can still fetch the report privately from the group card!
				e.click(t, 301, groupCard, lblReportDM)
				if e.api.photoCount() != 1 || e.api.photo(0).ChatID != 301 {
					t.Fatalf("invitee failed to fetch personal-quota report privately: count=%d", e.api.photoCount())
				}
			}
		})
	}
}

func TestGuestInviteHTTPAPIIsolationAndLifecycle(t *testing.T) {
	ctx := context.Background()
	e := newBotEnvWithExecutor(t, true, worker.NewLocalExecutor(worker.LocalOptions{StateDir: t.TempDir(), BackendID: "b1"}), func(c *Config) {
		c.PollInterval = time.Hour
	})
	setupGroup(t, e)
	// Restrict group to PrivateDetails so only sponsor + invitee of THIS invite may see its result/PNG.
	g, _ := e.ctrl.Group(ctx, "-10001")
	g.Policy.PrivateDetails = true
	if _, err := e.ctrl.ConfigureGroup(ctx, "100", g.ID, g.Policy); err != nil {
		t.Fatal(err)
	}

	// Create an open group invite with allow_pick=true.
	msg := &Message{MessageID: 90, ThreadID: 55, From: &User{ID: 200, FirstName: "Sponsor"}, Chat: Chat{ID: -10001, Type: "supergroup", Title: "HTTP Group"}, Text: "/invite open"}
	if err := e.bot.HandleUpdate(ctx, Update{Message: msg}); err != nil {
		t.Fatal(err)
	}
	// New group invites default to allow_pick=true without needing sponsor adjustment.
	card := e.api.cardAt(t, -10001, 55)
	_, invID, _ := strings.Cut(findButton(t, card, "💬 私聊提交").URL, "?start=invite_")

	// Mint real Telegram Mini App sessions for ungranted guests 301, 302 and sponsor 200.
	sess301, err := e.ctrl.TelegramSession(ctx, "301")
	if err != nil {
		t.Fatal(err)
	}
	sess302, err := e.ctrl.TelegramSession(ctx, "302")
	if err != nil {
		t.Fatal(err)
	}
	sess200, err := e.ctrl.TelegramSession(ctx, "200")
	if err != nil {
		t.Fatal(err)
	}
	// Also create a web-only account NOT bound to Telegram.
	webAcc, err := e.ctrl.CreateAccount(ctx, "100", control.AccountInput{Username: "unlinked_web", Password: "password-1234", Grant: false})
	if err != nil {
		t.Fatal(err)
	}
	sessWeb, err := e.ctrl.Login(ctx, webAcc.Username, "password-1234")
	if err != nil {
		t.Fatal(err)
	}

	handler := e.bot.InviteHandler(e.ctrl.HTTPAuthenticator(nil))
	doReq := func(method, path string, sess *control.Session, body any) *httptest.ResponseRecorder {
		var rBody *bytes.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			rBody = bytes.NewReader(raw)
		} else {
			rBody = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, "http://localhost"+path, rBody)
		if sess != nil {
			req.AddCookie(&http.Cookie{Name: control.SessionCookie, Value: sess.Token})
			if method != http.MethodGet {
				req.Header.Set(control.CSRFHeader, sess.CSRF)
				req.Header.Set("Origin", "http://localhost")
			}
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// 1. Unauthenticated -> 401 unauthorized.
	if rec := doReq(http.MethodGet, "/v1/telegram/invites/"+invID, nil, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET = %d body=%s", rec.Code, rec.Body.String())
	}

	// 2. Unlinked web account -> 403 telegram_unlinked.
	if rec := doReq(http.MethodGet, "/v1/telegram/invites/"+invID, &sessWeb, nil); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "telegram_unlinked") {
		t.Fatalf("unlinked GET = %d body=%s", rec.Code, rec.Body.String())
	}

	// 3. Guest 301 opens & claims open invite -> 200 with available_presets populated.
	rec := doReq(http.MethodGet, "/v1/telegram/invites/"+invID, &sess301, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("guest 301 GET = %d body=%s", rec.Code, rec.Body.String())
	}
	var ctxResp inviteContextResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &ctxResp); err != nil {
		t.Fatal(err)
	}
	if ctxResp.State != inviteStateClaimed || !ctxResp.CanSubmit || !ctxResp.AllowPick || len(ctxResp.AvailablePresets) == 0 {
		t.Fatalf("unexpected context response: %+v", ctxResp)
	}

	// 4. Guest 302 attempting to open while 301 holds 2m lease -> 409 claimed_by_other (no leaked data).
	rec = doReq(http.MethodGet, "/v1/telegram/invites/"+invID, &sess302, nil)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "claimed_by_other") {
		t.Fatalf("guest 302 concurrent GET = %d body=%s", rec.Code, rec.Body.String())
	}

	// 5. Guest 301 releases -> guest 302 can now claim, or 301 re-claims.
	if rec := doReq(http.MethodPost, "/v1/telegram/invites/"+invID+"/release", &sess301, nil); rec.Code != http.StatusOK {
		t.Fatalf("release = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodGet, "/v1/telegram/invites/"+invID, &sess301, nil); rec.Code != http.StatusOK {
		t.Fatalf("re-claim by 301 = %d body=%s", rec.Code, rec.Body.String())
	}

	// 6. Guest 301 previews invalid input -> error without consuming invite, then previews valid YAML with preset override.
	if rec := doReq(http.MethodPost, "/v1/telegram/invites/"+invID+"/preview", &sess301, map[string]any{
		"input": map[string]any{"value": "not-a-node"},
	}); rec.Code == http.StatusOK {
		var pResp invitePreviewResponse
		_ = json.Unmarshal(rec.Body.Bytes(), &pResp)
		if pResp.Filtered != 0 {
			t.Fatalf("expected 0 filtered for invalid input: %+v", pResp)
		}
	}
	rec = doReq(http.MethodPost, "/v1/telegram/invites/"+invID+"/preview", &sess301, map[string]any{
		"input":       map[string]any{"value": nativeYAML},
		"preset_kind": "quick",
		"preset_id":   "unlock",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("preview = %d body=%s", rec.Code, rec.Body.String())
	}
	var prevResp invitePreviewResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &prevResp); err != nil {
		t.Fatal(err)
	}
	if prevResp.Filtered != 4 || prevResp.Preset.ID != "unlock" {
		t.Fatalf("unexpected preview: filtered=%d preset=%+v", prevResp.Filtered, prevResp.Preset)
	}

	// 7. Guest 301 submits -> 200 submitted with task_id; duplicate submit -> 409!
	rec = doReq(http.MethodPost, "/v1/telegram/invites/"+invID+"/submit", &sess301, map[string]any{
		"draft_id": prevResp.DraftID,
		"revision": prevResp.Revision,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("submit = %d body=%s", rec.Code, rec.Body.String())
	}
	var subResp inviteSubmitResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &subResp); err != nil {
		t.Fatal(err)
	}
	if subResp.State != inviteStateSubmitted || subResp.TaskID == "" {
		t.Fatalf("unexpected submit response: %+v", subResp)
	}
	if dup := doReq(http.MethodPost, "/v1/telegram/invites/"+invID+"/submit", &sess301, map[string]any{
		"draft_id": prevResp.DraftID,
		"revision": prevResp.Revision,
	}); dup.Code != http.StatusConflict {
		t.Fatalf("duplicate submit = %d body=%s, want 409", dup.Code, dup.Body.String())
	}

	// Dispatch task to completion.
	e.dispatch(subResp.TaskID)
	e.bot.drain(ctx)

	// 8. Both guest 301 and sponsor 200 can read /task, /result, and /report.png!
	for _, pair := range []struct {
		who  string
		sess *control.Session
	}{{"invitee 301", &sess301}, {"sponsor 200", &sess200}} {
		if r := doReq(http.MethodGet, "/v1/telegram/invites/"+invID+"/task", pair.sess, nil); r.Code != http.StatusOK {
			t.Fatalf("%s GET /task = %d body=%s", pair.who, r.Code, r.Body.String())
		}
		if r := doReq(http.MethodGet, "/v1/telegram/invites/"+invID+"/result", pair.sess, nil); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "US Node") {
			t.Fatalf("%s GET /result = %d body=%s", pair.who, r.Code, r.Body.String())
		}
		rPNG := doReq(http.MethodGet, "/v1/telegram/invites/"+invID+"/report.png?scale=1", pair.sess, nil)
		if rPNG.Code != http.StatusOK || rPNG.Header().Get("Content-Type") != "image/png" {
			t.Fatalf("%s GET /report.png = %d ct=%q", pair.who, rPNG.Code, rPNG.Header().Get("Content-Type"))
		}
		if _, err := png.Decode(bytes.NewReader(rPNG.Body.Bytes())); err != nil {
			t.Fatalf("%s report.png invalid PNG: %v", pair.who, err)
		}
	}

	// 9. Unrelated member 302 is blocked from /task, /result, /report.png AND GET invite!
	for _, suffix := range []string{"", "/task", "/result", "/report.png"} {
		r := doReq(http.MethodGet, "/v1/telegram/invites/"+invID+suffix, &sess302, nil)
		if r.Code != http.StatusForbidden && r.Code != http.StatusConflict {
			t.Fatalf("3rd party 302 GET %s = %d body=%s", suffix, r.Code, r.Body.String())
		}
	}

	// 10. Guest 301 still has ZERO personal access on control service!
	if _, err := e.ctrl.Backends(ctx, strconv.Itoa(301)); err == nil {
		t.Fatal("guest 301 acquired personal Backends access via HTTP invite API")
	}

	// 11. If guest 301 leaves the group, /result and /report.png immediately return 403!
	e.api.mu.Lock()
	e.api.nonMember = map[int64]bool{301: true}
	e.api.mu.Unlock()
	if r := doReq(http.MethodGet, "/v1/telegram/invites/"+invID+"/result", &sess301, nil); r.Code != http.StatusForbidden {
		t.Fatalf("removed invitee GET /result = %d, want 403", r.Code)
	}
}

func TestInviteReviewP0NoCrossUserDraftHijackAndPresetPreserved(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, true, func(c *Config) { c.PollInterval = time.Hour })
	setupGroup(t, e)

	msg := &Message{MessageID: 101, ThreadID: 61, From: &User{ID: 200, FirstName: "Sponsor"}, Chat: Chat{ID: -10001, Type: "supergroup"}, Text: "/invite open"}
	if err := e.bot.HandleUpdate(ctx, Update{Message: msg}); err != nil {
		t.Fatal(err)
	}
	card := e.api.cardAt(t, -10001, 61)
	_, invID, _ := strings.Cut(findButton(t, card, "💬 私聊提交").URL, "?start=invite_")

	origInv, _, err := e.bot.readInvite(ctx, invID)
	if err != nil {
		t.Fatal(err)
	}

	sess301, _ := e.ctrl.TelegramSession(ctx, "301")
	sess302, _ := e.ctrl.TelegramSession(ctx, "302")
	sess200, _ := e.ctrl.TelegramSession(ctx, "200")
	invHandler := e.bot.InviteHandler(e.ctrl.HTTPAuthenticator(nil))
	launchHandler := e.bot.LaunchHandler(e.ctrl.HTTPAuthenticator(nil))

	do := func(h http.Handler, method, path string, sess *control.Session, body any) *httptest.ResponseRecorder {
		var rBody *bytes.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			rBody = bytes.NewReader(raw)
		} else {
			rBody = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, "http://localhost"+path, rBody)
		req.AddCookie(&http.Cookie{Name: control.SessionCookie, Value: sess.Token})
		if method != http.MethodGet {
			req.Header.Set(control.CSRFHeader, sess.CSRF)
			req.Header.Set("Origin", "http://localhost")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// Member 301 claims and previews private YAML while choosing an override preset ("unlock").
	if rec := do(invHandler, http.MethodGet, "/v1/telegram/invites/"+invID, &sess301, nil); rec.Code != http.StatusOK {
		t.Fatalf("301 GET = %d %s", rec.Code, rec.Body.String())
	}
	prevRec := do(invHandler, http.MethodPost, "/v1/telegram/invites/"+invID+"/preview", &sess301, map[string]any{
		"input":       map[string]any{"value": nativeYAML},
		"preset_kind": "quick",
		"preset_id":   "unlock",
	})
	if prevRec.Code != http.StatusOK {
		t.Fatalf("301 preview = %d %s", prevRec.Code, prevRec.Body.String())
	}
	var prev301 invitePreviewResponse
	_ = json.Unmarshal(prevRec.Body.Bytes(), &prev301)

	// 1. Sponsor MUST NOT prematurely access invitee 301's unsubmitted draft via /start launch_ or /v1/telegram/launch/!
	if got := e.send(200, "/start launch_"+invID); !strings.Contains(got, "过期") && !strings.Contains(got, "不属于") {
		t.Fatalf("sponsor prematurely opened launch_ before pending_confirm: %q", got)
	}
	if rec := do(launchHandler, http.MethodGet, "/v1/telegram/launch/"+invID, &sess200, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("sponsor GET /v1/telegram/launch/%s = %d, want 403", invID, rec.Code)
	}

	// 2. Lease expires (3m later) WITHOUT sweeping; member 302 directly takes over via claimInvite.
	now := e.bot.now().Add(3 * time.Minute)
	e.bot.now = func() time.Time { return now }
	if rec := do(invHandler, http.MethodGet, "/v1/telegram/invites/"+invID, &sess302, nil); rec.Code != http.StatusOK {
		t.Fatalf("302 handover GET = %d %s", rec.Code, rec.Body.String())
	}
	// Invitee 301's unsubmitted draft MUST be wiped and sponsor's default preset preserved!
	if _, dErr := e.ctrl.ContinuationDraft(ctx, "200", invID); !control.IsCode(dErr, control.CodeNotFound) {
		t.Fatalf("301's unsubmitted draft survived lease handover: err=%v", dErr)
	}
	afterHandover, _, _ := e.bot.readInvite(ctx, invID)
	if afterHandover.DraftID != "" || afterHandover.PresetID != origInv.PresetID {
		t.Fatalf("handover state leaked draft or preset: draft=%q preset=%q wantPreset=%q", afterHandover.DraftID, afterHandover.PresetID, origInv.PresetID)
	}
	// Member 302 attempting empty submit OR replaying 301's draft_id MUST fail!
	if rec := do(invHandler, http.MethodPost, "/v1/telegram/invites/"+invID+"/submit", &sess302, map[string]any{}); rec.Code != http.StatusBadRequest {
		t.Fatalf("302 empty submit = %d %s, want 400", rec.Code, rec.Body.String())
	}
	if rec := do(invHandler, http.MethodPost, "/v1/telegram/invites/"+invID+"/submit", &sess302, map[string]any{
		"draft_id": prev301.DraftID, "revision": prev301.Revision,
	}); rec.Code != http.StatusBadRequest && rec.Code != http.StatusConflict {
		t.Fatalf("302 replaying 301 draft_id = %d %s, want 400/409", rec.Code, rec.Body.String())
	}

	// 3. Member 302 previews their own nodes; sponsor edits target on the card -> draft MUST be invalidated!
	prevRec302 := do(invHandler, http.MethodPost, "/v1/telegram/invites/"+invID+"/preview", &sess302, map[string]any{
		"input": map[string]any{"value": nativeYAML},
	})
	if prevRec302.Code != http.StatusOK {
		t.Fatalf("302 preview = %d %s", prevRec302.Code, prevRec302.Body.String())
	}
	e.click(t, 200, e.api.cardAt(t, -10001, 61), "👤 切回仅本人提交")
	if _, dErr := e.ctrl.ContinuationDraft(ctx, "200", invID); !control.IsCode(dErr, control.CodeNotFound) {
		t.Fatalf("302's draft survived sponsor target edit: err=%v", dErr)
	}
}

func TestInviteReviewP1StaleSponsorButtonsDoNotOverwriteSubmittedCard(t *testing.T) {
	ctx := context.Background()
	e := newBotEnvWithExecutor(t, true, worker.NewLocalExecutor(worker.LocalOptions{StateDir: t.TempDir(), BackendID: "b1"}), func(c *Config) {
		c.PollInterval = time.Hour
	})
	setupGroup(t, e)

	msg := &Message{MessageID: 102, ThreadID: 62, From: &User{ID: 200, FirstName: "Sponsor"}, ReplyTo: &Message{MessageID: 101, From: &User{ID: 301}}, Chat: Chat{ID: -10001, Type: "supergroup"}, Text: "/invite"}
	if err := e.bot.HandleUpdate(ctx, Update{Message: msg}); err != nil {
		t.Fatal(err)
	}
	staleOpenCard := e.api.cardAt(t, -10001, 62)
	_, invID, _ := strings.Cut(findButton(t, staleOpenCard, "💬 私聊提交").URL, "?start=invite_")

	e.send(301, "/start invite_"+invID)
	e.sendDocument(301, "nodes.yaml", []byte(nativeYAML))
	e.click(t, 301, e.api.cardAt(t, 301, 0), "✅ 确认开测")

	tasks, _ := e.ctrl.ScopedTasks(ctx, "200", "-10001")
	e.dispatch(tasks[0].TaskID)
	e.bot.drain(ctx)
	completedCard := e.api.cardAt(t, -10001, 62)
	findButton(t, completedCard, lblReportDM)

	// Clicking stale Change preset or Cancel from the original open invite card MUST NOT overwrite the completed card!
	e.click(t, 200, staleOpenCard, lblChangePreset)
	if toast := e.api.lastToast(); !strings.Contains(toast, "已提交") {
		t.Fatalf("stale preset toast = %q", toast)
	}
	e.click(t, 200, staleOpenCard, "✖ 取消")
	if toast := e.api.lastToast(); !strings.Contains(toast, "已提交") {
		t.Fatalf("stale cancel toast = %q", toast)
	}
	afterCard := e.api.cardAt(t, -10001, 62)
	if afterCard.Text != completedCard.Text {
		t.Fatalf("stale sponsor callback overwrote completed card: got=%q want=%q", afterCard.Text, completedCard.Text)
	}
	findButton(t, afterCard, lblReportDM)
}

func TestInviteReviewP1PendingConfirmExpiryAndDiscardLifecycleSync(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, true, func(c *Config) { c.PollInterval = time.Hour })
	setupGroup(t, e)
	sess200, _ := e.ctrl.TelegramSession(ctx, "200")
	handler := e.bot.InviteHandler(e.ctrl.HTTPAuthenticator(nil))

	// Case A: Expired pending_confirm cannot be submitted even before sweepInvites runs.
	msgA := &Message{MessageID: 110, ThreadID: 63, From: &User{ID: 200}, ReplyTo: &Message{MessageID: 109, From: &User{ID: 301}}, Chat: Chat{ID: -10001, Type: "supergroup"}, Text: "/invite"}
	_ = e.bot.HandleUpdate(ctx, Update{Message: msgA})
	_, invA, _ := strings.Cut(findButton(t, e.api.cardAt(t, -10001, 63), "💬 私聊提交").URL, "?start=invite_")
	if _, err := e.bot.db.ExecContext(ctx, "UPDATE tg_invites SET require_confirm=1 WHERE id=?", invA); err != nil {
		t.Fatal(err)
	}

	e.send(301, "/start invite_"+invA)
	e.sendDocument(301, "nodes.yaml", []byte(nativeYAML))
	e.click(t, 301, e.api.cardAt(t, 301, 0), "📤 提交给发起人确认")
	recA, _, _ := e.bot.readInvite(ctx, invA)
	if recA.State != inviteStatePendingConfirm {
		t.Fatalf("state = %q, want pending_confirm", recA.State)
	}

	// Advance past 15m TTL WITHOUT running sweepInvites yet.
	expiredNow := e.bot.now().Add(16 * time.Minute)
	e.bot.now = func() time.Time { return expiredNow }
	if _, err := e.ctrl.Submit(ctx, "200", control.SubmitRequest{DraftID: recA.DraftID, Revision: recA.DraftRev}); !control.IsCode(err, control.CodeForbidden) {
		t.Fatalf("expired pending_confirm Submit = %v, want CodeForbidden", err)
	}
	// GET /v1/telegram/invites/{id} MUST return 410 expired and expire the card!
	reqA := httptest.NewRequest(http.MethodGet, "http://localhost/v1/telegram/invites/"+invA, nil)
	reqA.AddCookie(&http.Cookie{Name: control.SessionCookie, Value: sess200.Token})
	respA := httptest.NewRecorder()
	handler.ServeHTTP(respA, reqA)
	if respA.Code != http.StatusGone || !strings.Contains(respA.Body.String(), "expired") {
		t.Fatalf("expired pending_confirm GET = %d %s", respA.Code, respA.Body.String())
	}

	// Case B: Discarding a pending_confirm draft from Web/DM marks tg_invites canceled and syncs the group card!
	msgB := &Message{MessageID: 112, ThreadID: 64, From: &User{ID: 200}, ReplyTo: &Message{MessageID: 111, From: &User{ID: 301}}, Chat: Chat{ID: -10001, Type: "supergroup"}, Text: "/invite"}
	_ = e.bot.HandleUpdate(ctx, Update{Message: msgB})
	cardB := e.api.cardAt(t, -10001, 64)
	_, invB, _ := strings.Cut(findButton(t, cardB, "💬 私聊提交").URL, "?start=invite_")
	if _, err := e.bot.db.ExecContext(ctx, "UPDATE tg_invites SET require_confirm=1 WHERE id=?", invB); err != nil {
		t.Fatal(err)
	}

	e.send(301, "/start invite_"+invB)
	e.sendDocument(301, "nodes.yaml", []byte(nativeYAML))
	e.click(t, 301, e.api.cardAt(t, 301, 0), "📤 提交给发起人确认")
	recB, _, _ := e.bot.readInvite(ctx, invB)

	// Simulate Web DELETE /v1/drafts/{id} via ctrl.DiscardDraft.
	if err := e.ctrl.DiscardDraft(ctx, "200", recB.DraftID); err != nil {
		t.Fatal(err)
	}
	// GET /v1/telegram/invites/{id} returns 410 canceled, and sweepInvites syncs group card to canceled!
	reqB := httptest.NewRequest(http.MethodGet, "http://localhost/v1/telegram/invites/"+invB, nil)
	reqB.AddCookie(&http.Cookie{Name: control.SessionCookie, Value: sess200.Token})
	respB := httptest.NewRecorder()
	handler.ServeHTTP(respB, reqB)
	if respB.Code != http.StatusGone || !strings.Contains(respB.Body.String(), "canceled") {
		t.Fatalf("discarded pending_confirm GET = %d %s", respB.Code, respB.Body.String())
	}
	e.bot.sweepInvites(ctx)
	afterB := e.api.cardAt(t, -10001, 64)
	if afterB.ID != cardB.ID || !strings.Contains(afterB.Text, "测试邀请已取消") {
		t.Fatalf("discarded pending_confirm group card = %+v", afterB)
	}
}

func TestInviteReviewP2NonClaimerCannotClearClaimerDMSlot(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false, func(c *Config) { c.PollInterval = time.Hour })
	setupGroup(t, e)

	msg := &Message{MessageID: 120, ThreadID: 65, From: &User{ID: 200}, Chat: Chat{ID: -10001, Type: "supergroup"}, Text: "/invite open"}
	_ = e.bot.HandleUpdate(ctx, Update{Message: msg})
	_, invID, _ := strings.Cut(findButton(t, e.api.cardAt(t, -10001, 65), "💬 私聊提交").URL, "?start=invite_")

	// Member 301 claims via DM.
	e.send(301, "/start invite_"+invID)
	if slot, _ := e.bot.activeKey(ctx, 301); slot != "invite_"+invID {
		t.Fatalf("301 active slot = %q, want invite_%s", slot, invID)
	}

	// Member 302 calls POST /v1/telegram/invites/{id}/release -> 409 claimed_by_other, and 301's DM slot stays intact!
	sess302, _ := e.ctrl.TelegramSession(ctx, "302")
	handler := e.bot.InviteHandler(e.ctrl.HTTPAuthenticator(nil))
	req := httptest.NewRequest(http.MethodPost, "http://localhost/v1/telegram/invites/"+invID+"/release", nil)
	req.AddCookie(&http.Cookie{Name: control.SessionCookie, Value: sess302.Token})
	req.Header.Set(control.CSRFHeader, sess302.CSRF)
	req.Header.Set("Origin", "http://localhost")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "claimed_by_other") {
		t.Fatalf("non-claimer POST /release = %d %s, want 409 claimed_by_other", rec.Code, rec.Body.String())
	}
	if slot, _ := e.bot.activeKey(ctx, 301); slot != "invite_"+invID {
		t.Fatalf("non-claimer cleared 301's DM active slot! got %q", slot)
	}
}

func TestInviteReviewP2PersonalQuotaGroupInviteRetestSucceeds(t *testing.T) {
	ctx := context.Background()
	e := newBotEnvWithExecutor(t, true, worker.NewLocalExecutor(worker.LocalOptions{StateDir: t.TempDir(), BackendID: "b1"}), func(c *Config) {
		c.PollInterval = time.Hour
	})
	setupGroup(t, e)

	msg := &Message{MessageID: 130, ThreadID: 66, From: &User{ID: 200}, ReplyTo: &Message{MessageID: 129, From: &User{ID: 301}}, Chat: Chat{ID: -10001, Type: "supergroup"}, Text: "/invite"}
	_ = e.bot.HandleUpdate(ctx, Update{Message: msg})
	_, invID, _ := strings.Cut(findButton(t, e.api.cardAt(t, -10001, 66), "💬 私聊提交").URL, "?start=invite_")
	if _, err := e.bot.db.ExecContext(ctx, "UPDATE tg_launches SET group_id='' WHERE id=?", invID); err != nil {
		t.Fatal(err)
	}

	e.send(301, "/start invite_"+invID)
	e.sendDocument(301, "nodes.yaml", []byte(nativeYAML))
	e.click(t, 301, e.api.cardAt(t, 301, 0), "✅ 确认开测")

	tasks := e.tasks("200")
	if len(tasks) != 1 {
		t.Fatalf("tasks = %d, want 1", len(tasks))
	}
	e.dispatch(tasks[0].TaskID)
	e.bot.drain(ctx)

	doneCard := e.api.cardAt(t, -10001, 66)
	e.click(t, 200, doneCard, "🔁 复测")
	if toast := e.api.lastToast(); !strings.Contains(toast, "已在本话题发起复测") {
		t.Fatalf("personal-quota group-retest toast = %q", toast)
	}
	tasksAfter := e.tasks("200")
	if len(tasksAfter) != 2 || tasksAfter[0].GroupID != "" {
		t.Fatalf("expected 2 personal-quota tasks after retest, got %+v", tasksAfter)
	}
	e.dispatch(tasksAfter[0].TaskID)
	e.bot.drain(ctx)
	retestCard := e.api.cardAt(t, -10001, 66)
	if !strings.Contains(retestCard.Text, "完成") {
		t.Fatalf("retest card did not reach terminal state: %+v", retestCard)
	}
}

func TestInviteReviewA2ExpiredStaysExpiredAfterSweepAndReopen(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false, func(c *Config) { c.PollInterval = time.Hour })
	setupGroup(t, e)
	sess301, _ := e.ctrl.TelegramSession(ctx, "301")
	handler := e.bot.InviteHandler(e.ctrl.HTTPAuthenticator(nil))

	do := func(method, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://localhost"+path, nil)
		req.AddCookie(&http.Cookie{Name: control.SessionCookie, Value: sess301.Token})
		if method != http.MethodGet {
			req.Header.Set(control.CSRFHeader, sess301.CSRF)
			req.Header.Set("Origin", "http://localhost")
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// Case 1: Expired via sweepInvites -> GET, POST /release, and DM /start MUST all report expired, NOT canceled.
	msg1 := &Message{MessageID: 140, ThreadID: 71, From: &User{ID: 200}, ReplyTo: &Message{MessageID: 139, From: &User{ID: 301}}, Chat: Chat{ID: -10001, Type: "supergroup"}, Text: "/invite"}
	_ = e.bot.HandleUpdate(ctx, Update{Message: msg1})
	_, inv1, _ := strings.Cut(findButton(t, e.api.cardAt(t, -10001, 71), "💬 私聊提交").URL, "?start=invite_")

	future := e.bot.now().Add(16 * time.Minute)
	e.bot.now = func() time.Time { return future }
	e.bot.sweepInvites(ctx)

	// Case 2: Expired on first post-expiry access WITHOUT prior sweep -> second access MUST ALSO report expired, NOT canceled.
	msg2 := &Message{MessageID: 142, ThreadID: 72, From: &User{ID: 200}, ReplyTo: &Message{MessageID: 141, From: &User{ID: 301}}, Chat: Chat{ID: -10001, Type: "supergroup"}, Text: "/invite"}
	_ = e.bot.HandleUpdate(ctx, Update{Message: msg2})
	_, inv2, _ := strings.Cut(findButton(t, e.api.cardAt(t, -10001, 72), "💬 私聊提交").URL, "?start=invite_")
	future2 := future.Add(16 * time.Minute)
	e.bot.now = func() time.Time { return future2 }

	for _, id := range []string{inv1, inv2} {
		// Trigger twice to confirm post-DiscardContinuation stability.
		for attempt := 1; attempt <= 2; attempt++ {
			if rec := do(http.MethodGet, "/v1/telegram/invites/"+id); rec.Code != http.StatusGone || !strings.Contains(rec.Body.String(), `"code":"expired"`) {
				t.Fatalf("inv=%s attempt=%d GET = %d %s, want 410 expired", id, attempt, rec.Code, rec.Body.String())
			}
			if rec := do(http.MethodPost, "/v1/telegram/invites/"+id+"/release"); rec.Code != http.StatusGone || !strings.Contains(rec.Body.String(), `"code":"expired"`) {
				t.Fatalf("inv=%s attempt=%d POST /release = %d %s, want 410 expired", id, attempt, rec.Code, rec.Body.String())
			}
			if got := e.send(301, "/start invite_"+id); !strings.Contains(got, "过期") || strings.Contains(got, "取消") {
				t.Fatalf("inv=%s attempt=%d DM /start = %q, want expired not canceled", id, attempt, got)
			}
		}
	}
}

func TestInviteReviewA2DMSelfInviteCustomAllowsLaunchContinuation(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false, func(c *Config) {
		c.PollInterval = time.Hour
		c.MiniAppName = "shioneapp"
	})
	setupGroup(t, e)

	// Private /invite now shows concise guidance without creating a self-invite slot.
	guide := e.send(200, "/invite")
	if !strings.Contains(guide, "群聊") || !strings.Contains(guide, "/test") {
		t.Fatalf("private /invite guidance = %q", guide)
	}
	if slot, _ := e.bot.activeKey(ctx, 200); strings.HasPrefix(slot, "invite_") {
		t.Fatalf("private /invite unexpectedly created invite slot %q", slot)
	}

	// Group invite with require_confirm transitions to pending_confirm and serves GET /v1/telegram/launch/<id> with draft_id!
	msg := &Message{MessageID: 150, ThreadID: 73, From: &User{ID: 200}, ReplyTo: &Message{MessageID: 149, From: &User{ID: 301}}, Chat: Chat{ID: -10001, Type: "supergroup"}, Text: "/invite"}
	if err := e.bot.HandleUpdate(ctx, Update{Message: msg}); err != nil {
		t.Fatal(err)
	}
	_, invID, _ := strings.Cut(findButton(t, e.api.cardAt(t, -10001, 73), "💬 私聊提交").URL, "?start=invite_")
	if _, err := e.bot.db.ExecContext(ctx, "UPDATE tg_invites SET require_confirm=1 WHERE id=?", invID); err != nil {
		t.Fatal(err)
	}
	e.send(301, "/start invite_"+invID)
	e.sendDocument(301, "nodes.yaml", []byte(nativeYAML))
	e.click(t, 301, e.api.cardAt(t, 301, 0), "📤 提交给发起人确认")

	inv, _, err := e.bot.readInvite(ctx, invID)
	if err != nil || inv.State != inviteStatePendingConfirm {
		t.Fatalf("after pending_confirm submit: state=%q err=%v, want pending_confirm", inv.State, err)
	}

	// "在工作台继续" (?startapp=launch_<id>) calls GET /v1/telegram/launch/<id> -> MUST return 200 OK with draft_id!
	sess200, _ := e.ctrl.TelegramSession(ctx, "200")
	req := httptest.NewRequest(http.MethodGet, "http://localhost/v1/telegram/launch/"+invID, nil)
	req.AddCookie(&http.Cookie{Name: control.SessionCookie, Value: sess200.Token})
	rec := httptest.NewRecorder()
	e.bot.LaunchHandler(e.ctrl.HTTPAuthenticator(nil)).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"draft_id"`) {
		t.Fatalf("GET /v1/telegram/launch/%s = %d %s, want 200 with draft_id", invID, rec.Code, rec.Body.String())
	}
}

func TestInviteReviewA2CardlessRetestInviteNeverPostsSpuriousCardOnExpiry(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false, func(c *Config) { c.PollInterval = time.Hour })
	setupGroup(t, e)

	// Simulate a cardless personal-quota retest continuation (Card=0, State=pending_confirm).
	id := nonce()
	if err := e.bot.createLaunch(ctx, launch{ID: id, Actor: "200", TGID: 200, Chat: -10001, Thread: 75, Card: 0, GroupID: ""}); err != nil {
		t.Fatal(err)
	}
	if err := e.bot.insertInvite(ctx, inviteRecord{
		ID: id, Recipient: 301, Expires: e.bot.now().Add(inviteTTL).Unix(),
		State: inviteStatePendingConfirm, SponsorName: "200", GroupTitle: "Test",
	}); err != nil {
		t.Fatal(err)
	}
	beforeCount := e.api.count()
	future := e.bot.now().Add(16 * time.Minute)
	e.bot.now = func() time.Time { return future }
	e.bot.sweepInvites(ctx)
	if afterCount := e.api.count(); afterCount != beforeCount {
		t.Fatalf("cardless retest expiry posted %d spurious message(s):\n%s", afterCount-beforeCount, e.api.allMessages())
	}
}

func TestReportFourThemesInStyleAndInviteReportPNG(t *testing.T) {
	ctx := context.Background()
	e := newBotEnvWithExecutor(t, false, worker.NewLocalExecutor(worker.LocalOptions{StateDir: t.TempDir(), BackendID: "b1"}), func(c *Config) {
		c.PollInterval = time.Hour
	})
	setupGroup(t, e)

	// 1. /style renders 2x2 theme buttons (light, dark, ocean, paper) in ZH and EN.
	e.send(200, "/style")
	zhCard := e.api.cardAt(t, 200, 0)
	findButton(t, zhCard, "✓ 浅色")
	findButton(t, zhCard, "○ 深色")
	findButton(t, zhCard, "○ 潮汐青")
	findButton(t, zhCard, "○ 暖纸白")

	// Tap Ocean and Paper buttons via callbacks and verify persistence + labels.
	e.click(t, 200, zhCard, "○ 潮汐青")
	if c := e.api.cardAt(t, 200, 0); !strings.Contains(c.Text, "主题　潮汐青") {
		t.Fatalf("ocean style card = %q", c.Text)
	}
	if prefs, err := e.ctrl.GetUserPreferences(ctx, "200"); err != nil || prefs.ReportPrefs.Theme != "ocean" {
		t.Fatalf("ocean pref = %+v err=%v", prefs, err)
	}
	e.click(t, 200, e.api.cardAt(t, 200, 0), "○ 暖纸白")
	if c := e.api.cardAt(t, 200, 0); !strings.Contains(c.Text, "主题　暖纸白") {
		t.Fatalf("paper style card = %q", c.Text)
	}
	if prefs, err := e.ctrl.GetUserPreferences(ctx, "200"); err != nil || prefs.ReportPrefs.Theme != "paper" {
		t.Fatalf("paper pref = %+v err=%v", prefs, err)
	}

	// Text /style commands support all 4 themes and reject invalid ones.
	for _, tc := range []struct {
		cmd  string
		want string
	}{
		{"/style ocean", "ocean"},
		{"/style paper", "paper"},
		{"/style dark", "dark"},
		{"/style light", "light"},
	} {
		e.send(200, tc.cmd)
		if prefs, err := e.ctrl.GetUserPreferences(ctx, "200"); err != nil || prefs.ReportPrefs.Theme != tc.want {
			t.Fatalf("%s -> theme=%q err=%v", tc.cmd, prefs.ReportPrefs.Theme, err)
		}
	}
	if bad := e.send(200, "/style neon"); !strings.Contains(bad, "ocean|paper") {
		t.Fatalf("invalid theme reply = %q", bad)
	}

	// English /style card renders all 4 theme names without Chinese leakage.
	enUser := &User{ID: 200, LanguageCode: "en-US"}
	if err := e.bot.HandleUpdate(ctx, Update{Message: &Message{MessageID: 10, From: enUser, Chat: Chat{ID: 200, Type: "private"}, Text: "/style ocean"}}); err != nil {
		t.Fatal(err)
	}
	enCard := e.api.cardAt(t, 200, 0)
	if !strings.Contains(enCard.Text, "Theme: Ocean") || hasHan(enCard.Text) {
		t.Fatalf("EN ocean style card = %q", enCard.Text)
	}
	findButton(t, enCard, "✓ Ocean")
	findButton(t, enCard, "○ Paper")
	findButton(t, enCard, "○ Light")
	findButton(t, enCard, "○ Dark")

	// 2. GET /v1/telegram/invites/{id}/report.png accepts all 4 themes and rejects invalid themes.
	msg := &Message{
		MessageID: 90, ThreadID: 48,
		From: &User{ID: 200, FirstName: "Sponsor"},
		Chat: Chat{ID: -10001, Type: "supergroup"},
		Text: "/invite #fast",
	}
	if err := e.bot.HandleUpdate(ctx, Update{Message: msg}); err != nil {
		t.Fatal(err)
	}
	_, invID, _ := strings.Cut(findButton(t, e.api.cardAt(t, -10001, 48), "💬 私聊提交").URL, "?start=invite_")
	e.send(200, "/start invite_"+invID)
	e.send(200, nativeYAML)
	e.click(t, 200, e.api.cardAt(t, 200, 0), "✅ 确认开测")
	jobs, err := e.ctrl.ScopedTasks(ctx, "200", "-10001")
	if err != nil || len(jobs) != 1 {
		t.Fatalf("invite tasks = %v err=%v", jobs, err)
	}
	e.dispatch(jobs[0].TaskID)

	sess200, err := e.ctrl.TelegramSession(ctx, "200")
	if err != nil {
		t.Fatal(err)
	}
	handler := e.bot.InviteHandler(e.ctrl.HTTPAuthenticator(nil))
	for _, theme := range []string{"light", "dark", "ocean", "paper"} {
		req := httptest.NewRequest(http.MethodGet, "http://localhost/v1/telegram/invites/"+invID+"/report.png?theme="+theme, nil)
		req.AddCookie(&http.Cookie{Name: control.SessionCookie, Value: sess200.Token})
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("report.png?theme=%s status=%d body=%s", theme, rec.Code, rec.Body.String())
		}
		if _, err := png.DecodeConfig(bytes.NewReader(rec.Body.Bytes())); err != nil {
			t.Fatalf("report.png?theme=%s invalid PNG: %v", theme, err)
		}
	}
	badReq := httptest.NewRequest(http.MethodGet, "http://localhost/v1/telegram/invites/"+invID+"/report.png?theme=neon", nil)
	badReq.AddCookie(&http.Cookie{Name: control.SessionCookie, Value: sess200.Token})
	badRec := httptest.NewRecorder()
	handler.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("report.png?theme=neon status=%d, want 400", badRec.Code)
	}
}
