package telegram

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/control"
)

func handoffInvite(t *testing.T, e *botEnv) string {
	t.Helper()
	setupGroup(t, e)
	e.groupSend(t, 200, 77, "/invite@TestBot open")
	_, id, _ := strings.Cut(findButton(t, e.api.cardAt(t, -10001, 77), lblDMSubmit).URL, "?start=invite_")
	return id
}

func TestHandoffLatePreview(t *testing.T) {
	for _, next := range []int64{301, 302} {
		ctx := context.Background()
		e := newBotEnv(t, false)
		id := handoffInvite(t, e)
		start, release := make(chan struct{}), make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-start:
			default:
				close(start)
			}
			<-release
			_, _ = w.Write([]byte(koipyYAML))
		}))
		defer srv.Close()
		done := make(chan error, 1)
		go func() {
			_, _, _, err := e.bot.previewInviteInput(ctx, id, 301, "A", control.InputRequest{Value: srv.URL + "/sub"}, invitePreviewOptions{})
			done <- err
		}()
		select {
		case <-start:
		case <-time.After(5 * time.Second):
			close(release)
			t.Fatal("slow preview did not start")
		}
		_, _, err := e.bot.releaseInvite(ctx, id, 301)
		if err != nil {
			close(release)
			t.Fatal(err)
		}
		p, _, _, err := e.bot.previewInviteInput(ctx, id, next, "B", control.InputRequest{Value: nativeYAML}, invitePreviewOptions{})
		close(release)
		if err != nil {
			t.Fatal(err)
		}
		lateErr := <-done
		got, ln, err := e.bot.claimInvite(ctx, id, next, "B", true)
		if err != nil {
			t.Fatal(err)
		}
		draft, dErr := e.ctrl.ContinuationDraft(ctx, ln.Actor, id)
		if lateErr == nil || got.DraftID != p.DraftID || dErr != nil || draft.DraftID != p.DraftID {
			t.Errorf("next=%d late error=%v current=%q shared=%q want %q (%v)", next, lateErr, got.DraftID, draft.DraftID, p.DraftID, dErr)
		}
		if _, _, _, err = e.bot.commitInviteDraft(ctx, id, next, "B", p.DraftID, p.Revision); err != nil {
			t.Errorf("new claimant unable to submit: %v", err)
		}
	}
}

func TestHandoffStaleConfirmAndReopen(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	id := handoffInvite(t, e)
	p, inv, ln, err := e.bot.previewInviteInput(ctx, id, 301, "A", control.InputRequest{Value: nativeYAML}, invitePreviewOptions{})
	if err != nil {
		t.Fatal(err)
	}
	text, keys, err := e.bot.invitePreviewConfirmCard(ctx, "301", 301, ln, inv, p, p.Filter, langZH)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.bot.client.sendCard(ctx, 301, 0, text, keys); err != nil {
		t.Fatal(err)
	}
	old := e.api.cardAt(t, 301, 0)
	p2, _, _, err := e.bot.previewInviteInput(ctx, id, 301, "A", control.InputRequest{Value: koipyYAML}, invitePreviewOptions{})
	if err != nil {
		t.Fatal(err)
	}
	e.click(t, 301, old, lblConfirmRun)
	latest, _, _ := e.bot.readInvite(ctx, id)
	if latest.TaskID != "" || latest.DraftID != p2.DraftID {
		t.Fatal("old confirm consumed replacement input")
	}
	e.send(301, "/start invite_"+id)
	card := e.api.cardAt(t, 301, 0)
	if !strings.Contains(card.Text, "6 个有效节点") {
		t.Fatalf("did not resume current preview: %s", card.Text)
	}
	e.click(t, 301, card, lblConfirmRun)
	latest, _, _ = e.bot.readInvite(ctx, id)
	if latest.TaskID == "" || len(e.result(latest.TaskID).NodeOrder) != 6 {
		t.Fatal("current draft was not submitted")
	}
}

func TestHandoffInviteSelectionConflict(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	id := handoffInvite(t, e)
	inv, ln, err := e.bot.readInvite(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	inv.Backends = []string{"removed"}
	if _, _, _, _, _, _, _, err = e.bot.resolveInviteExecution(ctx, ln, inv, "", ""); err == nil {
		t.Error("removed backend was silently substituted")
	}
	inv.Backends = []string{"b1"}
	inv.PresetKind, inv.PresetID = "rule", "deleted"
	if _, _, _, _, _, _, _, err = e.bot.resolveInviteExecution(ctx, ln, inv, "", ""); err == nil {
		t.Error("removed rule changed to all items")
	}
}

func TestHandoffSourceAuthor(t *testing.T) {
	for _, cmd := range []string{"/test@TestBot", "/test@TestBot x (bad"} {
		e := newBotEnv(t, false)
		setupGroup(t, e)
		e.api.mu.Lock()
		e.api.deleteError = 400
		e.api.mu.Unlock()
		e.groupMsg(t, &Message{MessageID: 22, ThreadID: 9, From: &User{ID: 200}, Text: cmd, ReplyTo: &Message{MessageID: 21, From: &User{ID: 301}, Text: nativeYAML}})
		if _, warn, user, ok := e.pendingDelete(t, -10001, 21); !ok || warn != 1 || user != 301 {
			t.Errorf("%s warns %d instead of author", cmd, user)
			continue
		}
		e.bot.cleanGroupSources(context.Background())
		if !strings.Contains(e.api.cardAt(t, 301, 0).Text, "源消息未能删除") {
			t.Error("author did not receive a private warning")
		}
	}
}

func TestHandoffInviteUploadRechecks(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false, pagedReportConfig)
	id := handoffInvite(t, e)
	p, _, _, err := e.bot.previewInviteInput(ctx, id, 301, "A", control.InputRequest{Value: nativeYAML}, invitePreviewOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_, ln, status, err := e.bot.commitInviteDraft(ctx, id, 301, "A", p.DraftID, p.Revision)
	if err != nil {
		t.Fatal(err)
	}
	e.dispatch(status.TaskID)
	res := e.result(status.TaskID)
	e.api.mu.Lock()
	e.api.nonMember = map[int64]bool{301: true}
	e.api.mu.Unlock()
	_ = e.bot.sendInviteeSinglePage(ctx, ln.Actor, 301, 0, res, 1)
	if e.api.photoCount() != 0 {
		t.Errorf("delivered after invitee left group")
	}
	e.api.mu.Lock()
	e.api.nonMember = nil
	e.api.mediaGroupFault = true
	e.api.afterPhoto = func(int) { e.api.mu.Lock(); e.api.nonMember = map[int64]bool{301: true}; e.api.mu.Unlock() }
	e.api.mu.Unlock()
	before := e.api.photoCount()
	_ = e.bot.sendInviteeAllPages(ctx, ln.Actor, 301, 0, res)
	if e.api.photoCount() != before+1 {
		t.Fatalf("sent %d pages after first upload changed membership", e.api.photoCount()-before)
	}
}

func TestHandoffUnknownAlbumAndManualRetry(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false, pagedReportConfig)
	e.send(200, nativeYAML)
	task := e.tasks("200")[0].TaskID
	e.dispatch(task)
	e.api.mu.Lock()
	e.api.mediaGroupFault = true
	e.api.mediaGroupCode = 500
	e.api.photoFault = 1
	e.api.photoCode = 500
	e.api.mu.Unlock()
	e.bot.drain(ctx)
	var unknown int
	if err := e.bot.db.QueryRowContext(ctx, "SELECT count(*) FROM tg_pages WHERE task=? AND chat=200 AND state='uncertain'", task).Scan(&unknown); err != nil || unknown < 2 {
		t.Fatalf("missing album receipts: %d %v", unknown, err)
	}
	if body := e.api.cardAt(t, 200, 0).Text; !strings.Contains(body, fmt.Sprintf("不确定 1–%d", unknown)) || (unknown == 3 && !strings.Contains(body, "待处理 4")) || !strings.Contains(body, "先核对") {
		t.Errorf("missing unknown range: %s", body)
	}
	s := &session{Actor: "200", ChatID: 200, TGID: 200, lang: langZH}
	if err := e.bot.sendSinglePage(ctx, s, task, 1); err != nil {
		t.Fatal(err)
	}
	if body := e.api.cardAt(t, 200, 0).Text; !strings.Contains(body, "先核对") {
		t.Errorf("manual send encouraged duplicate: %s", body)
	}
}

func TestHandoffGroupOldSingleCannotLaunch(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	registerBackend(t, e, "b2", "二号", false)
	if _, err := e.ctrl.SaveTaskSettings(ctx, "100", control.TaskSettings{MaxBackends: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ctrl.AllocateGroup(ctx, "100", control.GroupAllocation{ID: "-10001", Name: "A", Enabled: true, Backends: []string{"b1", "b2"}, Limits: control.GroupLimits{Tasks: 20, DownloadBytes: -1, UploadBytes: -1}}); err != nil {
		t.Fatal(err)
	}
	e.groupSend(t, 200, 87, "/test@TestBot "+nativeYAML)
	old := e.api.cardAt(t, -10001, 87)
	e.click(t, 200, old, lblMultiSelectBackend)
	e.click(t, 200, old, "🟢 本地")
	jobs, err := e.ctrl.ScopedTasks(ctx, "200", "-10001")
	if err != nil || len(jobs) != 0 || !strings.Contains(e.api.cardAt(t, -10001, 87).Text, "多选对比") {
		t.Fatalf("old single button launched: %v / %v", jobs, err)
	}
}

func TestHandoffConflictPreservesInputUntilExplicitRetry(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	id := handoffInvite(t, e)
	e.send(301, "/start invite_"+id)
	setBackend := func(backend string) {
		t.Helper()
		inv, _, err := e.bot.readInvite(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		inv.Backends = []string{backend}
		if err = e.bot.updateInviteConfig(ctx, inv); err != nil {
			t.Fatal(err)
		}
	}
	setBackend("removed")
	e.send(301, nativeYAML)
	card := e.api.cardAt(t, 301, 0)
	if !strings.Contains(card.Text, "已保留输入") || !strings.Contains(card.Text, "指定后端") {
		t.Fatal(card.Text)
	}
	setBackend("b1")
	e.click(t, 301, card, retryInvitePreview)
	inv, _, err := e.bot.readInvite(ctx, id)
	if err != nil || inv.TaskID != "" || inv.DraftID == "" {
		t.Fatalf("retry did not restore a reviewable draft: %+v %v", inv, err)
	}
	e.click(t, 301, e.api.cardAt(t, 301, 0), lblConfirmRun)
	inv, _, err = e.bot.readInvite(ctx, id)
	if err != nil || inv.TaskID == "" {
		t.Fatalf("explicit confirmation failed: %+v %v", inv, err)
	}
}

func TestHandoffOldDestructiveActions(t *testing.T) {
	for _, label := range []string{lblResend, lblAbandonInvite, lblLeaveInvite} {
		t.Run(label, func(t *testing.T) {
			ctx := context.Background()
			e := newBotEnv(t, false)
			id := handoffInvite(t, e)
			if _, _, _, err := e.bot.previewInviteInput(ctx, id, 301, "A", control.InputRequest{Value: nativeYAML}, invitePreviewOptions{}); err != nil {
				t.Fatal(err)
			}
			e.send(301, "/start invite_"+id)
			if label == lblLeaveInvite {
				e.send(301, "/help")
			}
			old := e.api.cardAt(t, 301, 0)
			next, _, _, err := e.bot.previewInviteInput(ctx, id, 301, "B", control.InputRequest{Value: koipyYAML}, invitePreviewOptions{})
			if err != nil {
				t.Fatal(err)
			}
			e.click(t, 301, old, label)
			inv, _, err := e.bot.readInvite(ctx, id)
			slot, _ := e.bot.activeKey(ctx, 301)
			if err != nil || inv.DraftID != next.DraftID || slot != "invite_"+id || strings.Contains(e.api.cardAt(t, 301, 0).Text, "使用帮助") {
				t.Fatalf("stale action changed current draft or ran command: %q %q %v", inv.DraftID, slot, err)
			}
			e.send(301, "/start invite_"+id)
			if label == lblLeaveInvite {
				e.send(301, "/help")
			}
			e.click(t, 301, e.api.cardAt(t, 301, 0), label)
			inv, _, err = e.bot.readInvite(ctx, id)
			if err != nil || inv.DraftID != "" {
				t.Fatalf("current action did not release its draft: %v %v", inv, err)
			}
			if label == lblResend {
				e.click(t, 301, e.api.cardAt(t, 301, 0), lblAbandonInvite)
			}
			slot, _ = e.bot.activeKey(ctx, 301)
			if slot != "personal" {
				t.Fatalf("current abandon did not release slot: %q", slot)
			}
		})
	}
}

func TestHandoffSameUserReclaimsEmptyDraft(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	id := handoffInvite(t, e)
	e.send(301, "/start invite_"+id)
	old := e.api.cardAt(t, 301, 0)
	e.send(301, "/cancel")
	e.send(301, "/start invite_"+id)
	e.click(t, 301, old, lblAbandonInvite)
	inv, _, _ := e.bot.readInvite(ctx, id)
	if inv.ClaimedBy != 301 {
		t.Fatalf("old abandon released new lease")
	}
}

func TestHandoffRecheckDocumentFallback(t *testing.T) {
	for _, all := range []bool{false, true} {
		t.Run(fmt.Sprintf("all=%v", all), func(t *testing.T) {
			ctx := context.Background()
			e := newBotEnv(t, false, func(c *Config) { c.PageSize = 3 })
			id := handoffInvite(t, e)
			p, _, _, err := e.bot.previewInviteInput(ctx, id, 301, "A", control.InputRequest{Value: koipyYAML}, invitePreviewOptions{})
			if err != nil {
				t.Fatal(err)
			}
			_, ln, status, err := e.bot.commitInviteDraft(ctx, id, 301, "A", p.DraftID, p.Revision)
			if err != nil {
				t.Fatal(err)
			}
			e.dispatch(status.TaskID)
			res := e.result(status.TaskID)
			e.api.mu.Lock()
			e.api.mediaGroupFault = true
			e.api.photoFault, e.api.photoCode = 1, 400
			e.api.onPhotoFailure = func(method string) {
				if method != "sendPhoto" {
					t.Errorf("expected photo rejection, got %s", method)
				}
				e.api.mu.Lock()
				e.api.nonMember = map[int64]bool{301: true}
				e.api.mu.Unlock()
			}
			e.api.mu.Unlock()
			if all {
				err = e.bot.sendInviteeAllPages(ctx, ln.Actor, 301, 0, res)
			} else {
				err = e.bot.sendInviteeSinglePage(ctx, ln.Actor, 301, 0, res, 1)
			}
			if err != nil || e.api.photoCount() != 0 {
				t.Fatalf("revoked file fallback: %d photos, %v", e.api.photoCount(), err)
			}
			if !strings.Contains(e.api.cardAt(t, 301, 0).Text, "群成员身份") {
				t.Fatal("missing access feedback", e.api.cardAt(t, 301, 0).Text)
			}
		})
	}
}

func TestHandoffQuotaUpdateRollsBackOnConflict(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	id := handoffInvite(t, e)
	p, _, ln, err := e.bot.previewInviteInput(ctx, id, 301, "A", control.InputRequest{Value: nativeYAML}, invitePreviewOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.bot.db.ExecContext(ctx, "CREATE TRIGGER force_invite_conflict BEFORE UPDATE OF preset_kind ON tg_invites BEGIN SELECT RAISE(IGNORE); END"); err != nil {
		t.Fatal(err)
	}
	q := &CallbackQuery{ID: "quota", From: &User{ID: 200}, Message: &Message{MessageID: ln.Card, Chat: Chat{ID: ln.Chat}, ThreadID: ln.Thread}}
	toggle := func() error {
		return e.bot.handleSponsorInviteAction(ctx, q, actionRecord{Command: "inv-toggle-quota", Value: id}, ln.Actor, langZH)
	}
	err = toggle()
	inv, after, _ := e.bot.readInvite(ctx, id)
	if err != nil || after.GroupID != ln.GroupID || inv.DraftID != p.DraftID || strings.Contains(e.api.lastToast(), "已切换") {
		t.Fatalf("conflict partially changed quota %q to %q, toast %q, err %v", ln.GroupID, after.GroupID, e.api.lastToast(), err)
	}
	if _, err = e.bot.db.ExecContext(ctx, "DROP TRIGGER force_invite_conflict"); err != nil {
		t.Fatal(err)
	}
	if err = toggle(); err != nil {
		t.Fatal(err)
	}
	inv, after, _ = e.bot.readInvite(ctx, id)
	if after.GroupID == ln.GroupID || inv.DraftID != "" || !strings.Contains(e.api.lastToast(), "已切换") {
		t.Fatalf("quota did not change: %q %q", after.GroupID, e.api.lastToast())
	}
}

func TestHandoffExpiredLeaseBeforeSweep(t *testing.T) {
	for _, tc := range []struct {
		name, command string
		age           time.Duration
	}{
		{"cancel", "/cancel", inviteClaimLease},
		{"help", "/help", inviteClaimLease + time.Second},
		{"expired-invite", "/cancel", inviteTTL + time.Second},
		{"removed-launch", "/cancel", inviteTTL + time.Second},
		{"text", "", inviteClaimLease},
		{"document", "", inviteClaimLease},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			e := newBotEnv(t, false)
			id := handoffInvite(t, e)
			e.send(200, "/start invite_"+id)
			now := e.bot.now().Add(tc.age)
			e.bot.now = func() time.Time { return now }
			switch tc.name {
			case "removed-launch":
				if _, err := e.bot.db.ExecContext(ctx, "DELETE FROM tg_launches WHERE id=?", id); err != nil {
					t.Fatal(err)
				}
				e.send(200, tc.command)
			case "text":
				e.send(200, nativeYAML)
			case "document":
				e.sendDocumentWithCaption(200, "nodes.yaml", []byte(nativeYAML), "/filter HK")
			default:
				e.send(200, tc.command)
			}
			if slot, err := e.bot.activeKey(ctx, 200); err != nil || slot != "personal" {
				t.Errorf("expired lease retained active slot %q, %v", slot, err)
			}
			if len(e.tasks("200")) != 0 {
				t.Error("unexpected test before personal submission")
			}
			e.send(200, nativeYAML)
			inv, _, err := e.bot.readInvite(ctx, id)
			if (err != nil && tc.name != "removed-launch") || inv.TaskID != "" || inv.DraftID != "" {
				t.Errorf("private input submitted to invitation: %+v, %v", inv, err)
			}
			personal, pErr := e.ctrl.ScopedTasks(ctx, "200", "")
			group, gErr := e.ctrl.ScopedTasks(ctx, "200", "-10001")
			if pErr != nil || gErr != nil || len(personal) != 1 || len(group) != 0 {
				t.Fatalf("tasks personal=%d group=%d errors=%v/%v", len(personal), len(group), pErr, gErr)
			}
		})
	}
}

func TestHandoffCancelConflictNoFalseExit(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	id := handoffInvite(t, e)
	e.send(200, "/start invite_"+id)
	if _, err := e.bot.db.ExecContext(ctx, "UPDATE tg_invites SET claimed=-2 WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
	body := e.send(200, "/cancel")
	if strings.Contains(body, "已退出") || !strings.Contains(body, "状态已变更") {
		t.Fatalf("misleading cancel response: %s", body)
	}
	inv, _, err := e.bot.readInvite(ctx, id)
	if err != nil || inv.Claimed != -2 {
		t.Fatalf("cancel overrode concurrent submit: %+v %v", inv, err)
	}
}
