package telegram

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/report"
)

type delivery struct {
	Task, Actor, Kind, Last, State string
	TG, Chat, Thread, Card         int64
}

// reportOptions resolves effective HiDPI scale, theme, language, sort order,
// branding, color scales, IP masking and pagination for one task result.
// Precedence:
//   - Group task (res.GroupID != ""): group policy.report_prefs > instance report_defaults > Bot.cfg.PageSize > AutoPageLayout.
//   - Personal / DM task (res.GroupID == ""): user report_prefs > instance report_defaults > Bot.cfg.PageSize > AutoPageLayout.
func (b *Bot) reportOptions(ctx context.Context, actor string, res control.TaskResult, l lang) (report.Options, int, int, error) {
	merged, err := b.ctrl.ResolveScopedReportPreferences(ctx, actor, res.GroupID, res.SortBy, model.ReportPreferences{})
	if err != nil {
		return report.Options{}, 0, 0, err
	}
	if merged.PageSize == 0 && b.cfg.PageSize > 0 {
		merged.PageSize = b.cfg.PageSize
	}
	opts := report.OptionsFromPreferences(merged)
	opts.Lang = model.NormalizeReportLang(string(l))
	if opts.PageSize <= 0 {
		sampleSize := len(res.NodeOrder)
		if sampleSize > 40 {
			sampleSize = 40
		}
		if sampleSize < 1 {
			sampleSize = 1
		}
		sampleView := report.BuildView(res.ResultSet, model.NewPage(0, sampleSize, len(res.NodeOrder)), opts)
		autoSize, autoScale := report.AutoPageLayout(sampleView, opts)
		opts.PageSize = autoSize
		opts.Scale = autoScale
	}
	size := report.EffectivePageSize(opts.PageSize, len(res.NodeOrder))
	total := model.NewPage(0, size, len(res.NodeOrder)).TotalPages
	return opts, size, total, nil
}

// groupImagePolicy determines whether a group task card allows public in-group
// report images, whether automatic image delivery should run, and the localized
// suppression reason when automatic delivery is disabled. Member allowlists
// (ListedOnly) gate quota/initiation only and never suppress group reports.
// In-group direct image delivery is controlled centrally by GroupPolicy.DirectImage:
//   - PrivateDetails=true always suppresses public/auto group images.
//   - DirectImage=true enables automatic in-group report images for both group-quota
//     and personal-quota group tasks, overriding instance DisableAutoReport.
//   - DirectImage=false suppresses automatic in-group report images.
//   - DirectImage=nil preserves legacy defaults (group-quota follows DisableAutoReport;
//     personal-quota stays DM-only).
func (b *Bot) groupImagePolicy(ctx context.Context, d delivery) (publicInGroup, autoReport bool, suppressReason string) {
	if d.Chat >= 0 || (d.Kind != "group" && d.Kind != "group_personal") {
		return false, false, ""
	}
	g, err := b.ctrl.Group(ctx, strconv.FormatInt(d.Chat, 10))
	if err != nil {
		return false, false, ""
	}
	if g.Policy.PrivateDetails {
		return false, false, "ℹ️ 已启用私密详情，默认私聊查看"
	}
	if g.Policy.DirectImageEnabled() {
		return true, true, ""
	}
	if g.Policy.DirectImageDisabled() {
		if d.Kind == "group_personal" {
			return false, false, "ℹ️ 本群已关闭直出图，默认私聊查看"
		}
		return true, false, "ℹ️ 本群已关闭直出图，可点下方获取原图"
	}
	if d.Kind == "group_personal" {
		return false, false, "ℹ️ 本群未开启直出图，默认私聊查看"
	}
	if b.cfg.DisableAutoReport {
		return true, false, "ℹ️ 已关闭自动发图，可点下方获取原图"
	}
	return true, true, ""
}

func (b *Bot) hasGroupPersonalDelivery(ctx context.Context, taskID string) bool {
	if taskID == "" {
		return false
	}
	var ok bool
	return b.db.QueryRowContext(ctx,
		"SELECT EXISTS(SELECT 1 FROM tg_delivery WHERE task=? AND kind='group_personal')",
		taskID,
	).Scan(&ok) == nil && ok
}

func (b *Bot) hasPersonalGroupLaunch(ctx context.Context, taskID, actor string, chat int64) bool {
	if taskID == "" || chat >= 0 {
		return false
	}
	var ok bool
	return b.db.QueryRowContext(ctx,
		"SELECT EXISTS(SELECT 1 FROM tg_launches WHERE task=? AND actor=? AND chat=? AND group_id='')",
		taskID, actor, chat,
	).Scan(&ok) == nil && ok
}

func isTelegramPermissionError(err error) bool {
	var api *APIError
	if !errors.As(err, &api) {
		return false
	}
	if api.Code == 403 {
		return true
	}
	if api.Code == 400 {
		desc := strings.ToLower(api.Description)
		for _, needle := range []string{
			"not enough rights",
			"have no rights",
			"can't send",
			"chat_write_forbidden",
			"send_documents",
			"send_media",
			"send_photos",
			"forbidden",
		} {
			if strings.Contains(desc, needle) {
				return true
			}
		}
	}
	return false
}

func groupDeliveryFailureNote(l lang, state string, page int, err error) string {
	if isTelegramPermissionError(err) {
		return tr(l, "⚠️ 自动发图失败 · 机器人缺少发图或发文件权限，授权后可点下方「群内发原图」补发")
	}
	if page <= 0 {
		page = 1
	}
	switch state {
	case "pending":
		return trf(l, "📬 自动发图受限流 · 第 %d 页稍后重试，也可点下方获取原图", page)
	case "uncertain":
		return trf(l, "⚠️ 第 %d 页送达不确定，请先核对聊天记录再补发。", page)
	default:
		return trf(l, "⚠️ 自动发图失败 · 第 %d 页未送达，可点下方获取原图", page)
	}
}

func (b *Bot) storedGroupDeliveryFailureNote(ctx context.Context, d delivery, l lang) string {
	var state, reason string
	err := b.db.QueryRowContext(ctx, `SELECT state,reason FROM tg_delivery WHERE task=? AND chat=? AND thread=? AND kind=?`, d.Task, d.Chat, d.Thread, d.Kind).Scan(&state, &reason)
	if err != nil || state == "sent" || (state == "pending" && reason == "") {
		return ""
	}
	if reason == "permission" || reason == "机器人缺少发图或发文件权限" {
		return tr(l, "⚠️ 自动发图失败 · 机器人缺少发图或发文件权限，授权后可点下方「群内发原图」补发")
	}
	var page, total int
	if _, e := fmt.Sscanf(reason, "第 %d 页待取/%d", &page, &total); e == nil && page > 0 && total > 1 {
		if receipts := b.pageReceipts(ctx, d, l, total); receipts != "" {
			return receipts + "\n" + groupDeliveryFailureNote(l, state, page, nil)
		}
	}
	if _, e := fmt.Sscanf(reason, "第 %d 页待取", &page); e == nil && page > 0 {
		return groupDeliveryFailureNote(l, state, page, nil)
	}
	return groupDeliveryFailureNote(l, state, 1, nil)
}

// Ordinary node counts classify a partially observed path as a failed
// node. On diagnostic cards show recorded checks alongside the two paths.
func (b *Bot) topicProgress(ctx context.Context, d delivery, l lang, summary control.TaskSummary, pos, length int) string {
	if summary.State.Terminal() && summary.Diagnostic {
		if lines := b.diagnosticNoteLines(ctx, l, d.Actor, d.Task); len(lines) > 0 {
			quota := tr(l, "本群额度")
			if d.Kind == "group_personal" {
				quota = tr(l, "个人额度")
			}
			header := hb(stateBadge(l, summary.State) + " · " + quota)
			p := summary.Progress
			counts := trf(l, "节点 %d", summary.Nodes) + " · " + trf(l, "检测项 %d/%d", p.Done, p.Total)
			if p.Failed+p.Skipped > 0 {
				counts += " · " + trf(l, "失败 %d · 跳过 %d", p.Failed, p.Skipped)
			}
			block := append([]string{counts}, lines...)
			return header + "\n<blockquote>" + strings.Join(block, "\n") + "</blockquote>"
		}
	}
	return d.groupProgress(l, summary, pos, length, b.now())
}

func (b *Bot) groupCardBody(ctx context.Context, d delivery, l lang, summary control.TaskSummary, failureNote string) string {
	var qPos, qLen int
	if summary.State == model.TaskPending {
		if st, err := b.ctrl.Status(ctx, d.Actor, d.Task); err == nil {
			qPos, qLen = st.QueuePosition, st.QueueLength
		}
	}
	body := b.withCardNotes(ctx, d, b.topicProgress(ctx, d, l, summary, qPos, qLen))
	if !summary.State.Terminal() {
		return body
	}
	if failureNote != "" {
		return body + "\n" + failureNote
	}
	_, autoReport, suppressReason := b.groupImagePolicy(ctx, d)
	if !autoReport && suppressReason != "" {
		return body + "\n" + tr(l, suppressReason)
	}
	if stored := b.storedGroupDeliveryFailureNote(ctx, d, l); stored != "" {
		return body + "\n" + stored
	}
	return body
}

// recordPageFailure keeps the test outcome intact. A resumed upload may
// encounter an uncertain page with no Go error. That still has to stop the
// album, otherwise deliverOne would overwrite the receipt as sent.
func (b *Bot) recordPageFailure(ctx context.Context, d delivery, baseCard string, l lang, page, total int, state string, delay time.Duration, cause error) error {
	if state == "" {
		state = "uncertain"
	}
	reason := fmt.Sprintf("第 %d 页待取", page)
	if total > 1 {
		reason += fmt.Sprintf("/%d", total)
	}
	if isTelegramPermissionError(cause) {
		reason = "机器人缺少发图或发文件权限"
	}
	if err := b.recordDelivery(ctx, d, state, reason, b.now().Add(delay)); err != nil {
		return errors.Join(err, cause)
	}
	if d.Card > 0 {
		note := groupDeliveryFailureNote(l, state, page, cause)
		if d.Chat > 0 {
			switch {
			case state == "uncertain":
				note = trf(l, "⚠️ 第 %d 页送达不确定，请先核对聊天记录再补发。", page)
			case state == "pending":
				note = trf(l, "📬 第 %d 页暂未送达，稍后自动重试。", page)
			case isTelegramPermissionError(cause):
				note = tr(l, "⚠️ 自动发图失败 · 机器人缺少发图或发文件权限。恢复权限后点「获取报告」。")
			default:
				note = trf(l, "⚠️ 第 %d 页未送达，点「获取报告」重新获取，无需复测。", page)
			}
		}
		if errors.Is(cause, control.ErrMembershipUnavailable) {
			note = tr(l, "等待核实群成员身份")
		}
		if total > 1 {
			if receipts := b.pageReceipts(ctx, d, l, total); receipts != "" {
				note = receipts + "\n" + note
			}
		}
		b.updateDeliveryCardFailure(ctx, d, baseCard+"\n"+note, l)
	}
	if cause == nil {
		return fmt.Errorf("report page %d delivery remains %s", page, state)
	}
	return cause
}

func (b *Bot) updateDeliveryCardFailure(ctx context.Context, d delivery, updated string, l lang) {
	var keys keyboard
	var err error
	if d.Chat < 0 {
		keys, err = b.groupTaskKeys(ctx, d, true)
	} else {
		if b.checkPrivateReportAccess(ctx, d.Actor, d.Chat, d.Task) != nil {
			return
		}
		sess := &session{Actor: d.Actor, TGID: d.TG, ChatID: d.Chat, Key: "personal", lang: l}
		keys, err = b.keys(ctx, sess, b.taskChoices(ctx, d.Chat, d.Task, true, true))
	}
	if err != nil {
		return
	}
	unlock := b.lockCard(d)
	defer unlock()
	if b.edit(ctx, d.Chat, d.Card, updated, keys) == nil {
		_, _ = b.db.ExecContext(ctx, `UPDATE tg_delivery SET last_text=? WHERE task=? AND chat=? AND thread=? AND kind=?`,
			updated, d.Task, d.Chat, d.Thread, d.Kind)
	}
}

func (b *Bot) groupTaskKeys(ctx context.Context, d delivery, terminal bool) (keyboard, error) {
	l := b.langOf(ctx, d.TG)
	s := &session{Actor: d.Actor, TGID: d.TG, ChatID: d.Chat, ThreadID: d.Thread, lang: l}
	var rows [][]choice
	if !terminal {
		rows = [][]choice{
			{{lblStop, "group-stop", d.Task}},
			{{lblLiveReportDM, "group-report", d.Task}, {lblRefresh, "group-refresh", d.Task}},
		}
	} else if publicInGroup, _, _ := b.groupImagePolicy(ctx, d); publicInGroup {
		rows = [][]choice{
			{{lblReportGroupDoc, "group-report-doc", d.Task}, {lblReportDM, "group-report", d.Task}},
			{{lblRetest, "group-retest", d.Task}},
		}
	} else {
		rows = [][]choice{
			{{lblReportDM, "group-report", d.Task}, {lblPublishGroupDoc, "group-publish-doc", d.Task}},
			{{lblRetest, "group-retest", d.Task}},
		}
	}
	if terminal {
		diag, diagnostic := b.taskDiagnostic(ctx, d.Actor, d.TG, d.Task)
		if diagnostic {
			filtered := make([][]choice, 0, len(rows))
			for _, row := range rows {
				row = slices.DeleteFunc(row, func(c choice) bool { return c.command == "group-retest" })
				if len(row) > 0 {
					filtered = append(filtered, row)
				}
			}
			rows = filtered
		}
		if len(diag) > 0 {
			if last := len(rows) - 1; last >= 0 && len(rows[last])+len(diag) <= 2 {
				rows[last] = append(rows[last], diag...)
			} else {
				rows = append(rows, diag)
			}
		}
	}
	keys, err := b.keys(ctx, s, rows)
	if err != nil {
		return nil, err
	}
	if b.cfg.MiniAppName != "" {
		if name, e := b.botName(ctx); e == nil {
			if inv, _, ok := b.inviteByTask(ctx, d.Task); ok {
				keys = append(keys, []button{{Text: tr(l, lblAppView), URL: miniAppURL(name, b.cfg.MiniAppName, "invite_"+inv.ID)}})
			} else {
				keys = append(keys, []button{{Text: tr(l, lblAppOpen), URL: miniAppURL(name, b.cfg.MiniAppName, "")}})
			}
		}
	}
	return keys, nil
}
func (b *Bot) deliveryLoop() {
	defer b.wg.Done()
	timer := time.NewTicker(b.cfg.PollInterval)
	defer timer.Stop()
	var nextCleanup time.Time
	for {
		select {
		case <-b.watchCtx.Done():
			return
		case <-timer.C:
			b.scanDeliveries(b.watchCtx, true)
			b.expireGroupSources(b.watchCtx)
			b.cleanGroupSources(b.watchCtx)
			b.sweepInvites(b.watchCtx)
			if now := b.now(); !now.Before(nextCleanup) {
				nextCleanup = now.Add(time.Hour)
				if err := b.cleanup(b.watchCtx); err != nil && b.watchCtx.Err() == nil {
					slog.Warn("Telegram storage cleanup failed", "error", err)
					nextCleanup = now.Add(time.Minute)
				}
			}
		}
	}
}
func (b *Bot) drain(ctx context.Context) {
	b.scanDeliveries(ctx, false)
	b.expireGroupSources(ctx)
	b.sweepInvites(ctx)
}
func (b *Bot) scanDeliveries(ctx context.Context, background bool) {
	rows, err := b.db.QueryContext(ctx, `SELECT task,actor,tgid,chat,thread,card,kind,last_text,state FROM tg_delivery WHERE state='pending' AND next<=? ORDER BY next,rowid LIMIT 50`, b.now().UnixMilli())
	if err != nil {
		return
	}
	var jobs []delivery
	for rows.Next() {
		var d delivery
		if rows.Scan(&d.Task, &d.Actor, &d.TG, &d.Chat, &d.Thread, &d.Card, &d.Kind, &d.Last, &d.State) != nil {
			break
		}
		jobs = append(jobs, d)
	}
	rows.Close()
	for _, d := range jobs {
		if ctx.Err() != nil {
			return
		}
		if !background {
			_ = b.deliverOne(ctx, d)
			continue
		}
		key := struct {
			task, kind   string
			chat, thread int64
		}{d.Task, d.Kind, d.Chat, d.Thread}
		if _, busy := b.activeDeliveries.LoadOrStore(key, true); busy {
			continue
		}
		select {
		case b.deliverySlots <- struct{}{}:
			b.wg.Add(1)
			go func() {
				defer b.wg.Done()
				defer func() { <-b.deliverySlots; b.activeDeliveries.Delete(key) }()
				_ = b.deliverOne(ctx, d)
			}()
		default:
			b.activeDeliveries.Delete(key)
		}

	}
}
func (b *Bot) recordDelivery(ctx context.Context, d delivery, state, reason string, next time.Time) error {
	_, err := b.db.ExecContext(ctx, `UPDATE tg_delivery SET state=?,reason=?,next=? WHERE task=? AND chat=? AND thread=? AND kind=?`, state, reason, next.UnixMilli(), d.Task, d.Chat, d.Thread, d.Kind)
	return err
}
func (b *Bot) setCard(ctx context.Context, d delivery, msg int64, body string) error {
	_, err := b.db.ExecContext(ctx, `UPDATE tg_delivery SET card=?,last_text=?,state='pending',reason='' WHERE task=? AND chat=? AND thread=? AND kind=?`, msg, body, d.Task, d.Chat, d.Thread, d.Kind)
	return err
}

// setCardNotes stores the launch adjustment notes (already localized) shown
// on a group task card, so progress edits keep them.
func (b *Bot) setCardNotes(ctx context.Context, d delivery, notes []string) error {
	if len(notes) == 0 {
		return nil
	}
	_, err := b.db.ExecContext(ctx, `INSERT OR REPLACE INTO tg_card_notes(task,chat,thread,kind,notes) VALUES(?,?,?,?,?)`, d.Task, d.Chat, d.Thread, d.Kind, strings.Join(notes, "\n"))
	return err
}

// withCardNotes appends the stored adjustment notes of d to a card body.
func (b *Bot) withCardNotes(ctx context.Context, d delivery, body string) string {
	var notes string
	if b.db.QueryRowContext(ctx, `SELECT notes FROM tg_card_notes WHERE task=? AND chat=? AND thread=? AND kind=?`, d.Task, d.Chat, d.Thread, d.Kind).Scan(&notes) != nil || notes == "" {
		return body
	}
	return withNotes(body, []string{notes})
}
func deliveryFault(err error) (state string, wait time.Duration) {
	var denied *uploadDenied
	if errors.As(err, &denied) {
		if errors.Is(err, control.ErrMembershipUnavailable) {
			return "pending", 10 * time.Second
		}
		return "failed", 0
	}
	var api *APIError
	if errors.As(err, &api) {
		if api.Code == 429 {
			delay := api.RetryAfter
			if delay <= 0 {
				delay = 1
			}
			return "pending", time.Duration(delay) * time.Second
		}
		if api.Code >= 400 && api.Code < 500 {
			return "failed", 0
		}
	}
	return "uncertain", 0
}
func (b *Bot) deliverOne(ctx context.Context, d delivery) error {
	var next int64
	err := b.db.QueryRowContext(ctx, `SELECT card,last_text,state,next FROM tg_delivery WHERE task=? AND chat=? AND thread=? AND kind=?`, d.Task, d.Chat, d.Thread, d.Kind).Scan(&d.Card, &d.Last, &d.State, &next)
	if err != nil || d.State != "pending" || next > b.now().UnixMilli() {
		return err
	}
	actor, err := b.ctrl.ResolveTelegram(ctx, strconv.FormatInt(d.TG, 10))
	if err != nil {
		return err
	}
	if actor != d.Actor {
		return b.recordDelivery(ctx, d, "failed", "绑定身份已改变", b.now())
	}
	var status model.TaskStatus
	var groupImage bool
	var suppressReason string
	cardCtx := ctx
	if d.Chat < 0 {
		group := strconv.FormatInt(d.Chat, 10)
		cardCtx = b.withMembershipLookup(ctx, group, strconv.FormatInt(d.TG, 10))
		if _, err = b.ctrl.RequireGroup(cardCtx, d.Actor, group, false); err != nil {
			if errors.Is(err, control.ErrMembershipUnavailable) {
				return b.recordDelivery(ctx, d, "pending", "等待核实群成员身份", b.now().Add(10*time.Second))
			}
			return b.recordDelivery(ctx, d, "failed", "群成员或策略不再允许投递", b.now())
		}
		_, groupImage, suppressReason = b.groupImagePolicy(ctx, d)
	}
	body := ""
	l := b.langOf(ctx, d.TG)
	if d.Chat < 0 {
		summary, e := b.ctrl.Summary(cardCtx, d.Actor, d.Task)
		err = e
		if err == nil {
			var qPos, qLen int
			if summary.State == model.TaskPending {
				if st, sErr := b.ctrl.Status(cardCtx, d.Actor, d.Task); sErr == nil {
					qPos, qLen = st.QueuePosition, st.QueueLength
				}
			}
			body = b.topicProgress(cardCtx, d, l, summary, qPos, qLen)
			if summary.State.Terminal() && !groupImage && suppressReason != "" {
				body += "\n" + tr(l, suppressReason)
			}
			status.State = summary.State
		}
	} else {
		var sv control.TaskStatusView
		sv, err = b.ctrl.StatusView(ctx, d.Actor, d.Task)
		if err == nil {
			status = sv.TaskStatus
			body = liveStatusView(l, sv, b.now())
			if status.State.Terminal() && sv.DiagnosticMode != "" {
				body += b.diagnosticNote(cardCtx, l, d.Actor, d.Task)
			}
		}
	}
	if err != nil {
		if errors.Is(err, control.ErrMembershipUnavailable) {
			return b.recordDelivery(ctx, d, "pending", "等待核实群成员身份", b.now().Add(10*time.Second))
		}
		if control.IsCode(err, control.CodeForbidden) || control.IsCode(err, control.CodeNotFound) || control.IsCode(err, control.CodeUnauthorized) {
			return b.recordDelivery(ctx, d, "failed", "报告读取权限已变更", b.now())
		}
		return err
	}
	// The card keeps the launch adjustment notes on every edit; it is the only
	// message of the task besides the report pages (no completion notice).
	card := b.withCardNotes(ctx, d, body)
	var keys keyboard
	if card != d.Last {
		if d.Chat > 0 {
			sess := &session{Actor: d.Actor, TGID: d.TG, ChatID: d.Chat, Key: "personal", lang: l}
			keys, err = b.keys(ctx, sess, b.taskChoices(ctx, d.Chat, d.Task, status.State.Terminal(), true))
			if err != nil {
				return err
			}
		} else if d.Chat < 0 {
			keys, err = b.groupTaskKeys(cardCtx, d, status.State.Terminal())
			if err != nil {
				return err
			}
		}
	}
	// Hold the per-card sharded lock only for the brief card state check + edit/send.
	var stopEarly bool
	if err = func() error {
		unlock := b.lockCard(d)
		defer unlock()
		var curNext int64
		if qErr := b.db.QueryRowContext(ctx, `SELECT card,last_text,state,next FROM tg_delivery WHERE task=? AND chat=? AND thread=? AND kind=?`, d.Task, d.Chat, d.Thread, d.Kind).Scan(&d.Card, &d.Last, &d.State, &curNext); qErr != nil {
			return qErr
		}
		if d.State != "pending" || curNext > b.now().UnixMilli() {
			stopEarly = true
			return nil
		}
		if card != d.Last {
			if keys == nil {
				if d.Chat > 0 {
					sess := &session{Actor: d.Actor, TGID: d.TG, ChatID: d.Chat, Key: "personal", lang: l}
					keys, err = b.keys(ctx, sess, b.taskChoices(ctx, d.Chat, d.Task, status.State.Terminal(), true))
					if err != nil {
						return err
					}
				} else if d.Chat < 0 {
					keys, err = b.groupTaskKeys(cardCtx, d, status.State.Terminal())
					if err != nil {
						return err
					}
				}
			}
			if d.Card == 0 {
				// Mark an unacknowledged send before contacting Telegram. An interrupted
				// send can only be retried by the user; editing a known card is idempotent.
				if err = b.recordDelivery(ctx, d, "uncertain", "尚未确认卡片送达", b.now()); err != nil {
					return err
				}
				var msg *Message
				msg, err = b.client.sendCard(ctx, d.Chat, d.Thread, card, keys)
				if err == nil {
					d.Card = msg.MessageID
				}
			} else {
				err = b.edit(ctx, d.Chat, d.Card, card, keys)
			}
			if err != nil {
				var api *APIError
				if d.Card > 0 && errors.As(err, &api) && api.Code == 400 && strings.Contains(strings.ToLower(api.Description), "message to edit not found") {
					stopEarly = true
					return b.setCard(ctx, d, 0, "")
				}
				st, delay := deliveryFault(err)
				if d.Card > 0 && st == "uncertain" {
					st = "pending"
					delay = time.Second
				}
				_ = b.recordDelivery(ctx, d, st, "卡片投递失败", b.now().Add(delay))
				return err
			}
			if err = b.setCard(ctx, d, d.Card, card); err != nil {
				return err
			}
		}
		if !status.State.Terminal() {
			return b.recordDelivery(ctx, d, "pending", "", b.now().Add(b.cfg.PollInterval))
		}
		return nil
	}(); err != nil || stopEarly || !status.State.Terminal() || d.State != "pending" {
		return err
	}
	if groupImage || (d.Kind == "private" || d.Kind == "monitor") && !b.cfg.DisableAutoReport {
		res, err := b.ctrl.Result(ctx, d.Actor, d.Task)
		if err != nil {
			return b.recordPageFailure(ctx, d, card, l, 1, 0, "failed", 0, err)
		}
		opts, size, total, err := b.reportOptions(ctx, d.Actor, res, l)
		if err != nil {
			return b.recordPageFailure(ctx, d, card, l, 1, 0, "failed", 0, err)
		}
		if total <= 1 {
			page, err := report.RenderPage(res.ResultSet, model.NewPage(0, size, len(res.NodeOrder)), opts)
			if err != nil {
				return b.recordPageFailure(ctx, d, card, l, 1, total, "failed", 0, err)
			}
			state, delay, err := b.deliverPage(ctx, d, res, page, opts.SpeedUnit)
			if err != nil || state != "sent" {
				if err != nil && state == "sent" {
					state = "uncertain"
				}
				return b.recordPageFailure(ctx, d, card, l, page.Index+1, total, state, delay, err)
			}
		} else {
			if err := b.deliverPagesAlbum(ctx, d, res, opts, size, total, card, l); err != nil {
				return err
			}
		}
		if d.Chat > 0 && d.Card > 0 {
			// Every page arrived: retest and new test become the primary
			// actions of the finished progress card.
			b.refreshPrivateTaskKeys(ctx, d, card, l)
		}
	}
	// A group without report images ends with the progress card itself, now
	// edited to its final summary and buttons; no extra completion message.
	return b.recordDelivery(ctx, d, "sent", "", b.now())
}

// deliverPagesAlbum renders and delivers multi-page reports via sendMediaGroup
// (up to 10 compatible items per album), falling back gracefully to per-page
// uploads on definite Telegram media-group rejections while preserving per-page
// idempotency in tg_pages.
func (b *Bot) deliverPagesAlbum(ctx context.Context, d delivery, res control.TaskResult, opts report.Options, size, total int, card string, l lang) error {
	const maxMediaGroup = 10
	type stagedPage struct {
		pageNum int
		item    mediaItem
	}
	recordPageFailure := func(pageNum int, state string, delay time.Duration, err error) error {
		return b.recordPageFailure(ctx, d, card, l, pageNum, total, state, delay, err)
	}
	flush := func(batch []stagedPage, replyID int64) error {
		if len(batch) == 0 {
			return nil
		}
		// Atomically claim each page in the batch; skip pages already sent.
		claimed := make([]stagedPage, 0, len(batch))
		for _, sp := range batch {
			if _, err := b.db.ExecContext(ctx, `INSERT OR IGNORE INTO tg_pages(task,chat,page,state) VALUES(?,?,?,'pending')`, d.Task, d.Chat, sp.pageNum); err != nil {
				return err
			}
			resExec, err := b.db.ExecContext(ctx, `UPDATE tg_pages SET state='uncertain' WHERE task=? AND chat=? AND page=? AND state='pending' AND next<=?`, d.Task, d.Chat, sp.pageNum, b.now().UnixMilli())
			if err != nil {
				return err
			}
			n, err := resExec.RowsAffected()
			if err != nil {
				return err
			}
			if n == 1 {
				claimed = append(claimed, sp)
				continue
			}
			var st string
			var nextMs int64
			if qErr := b.db.QueryRowContext(ctx, `SELECT state,next FROM tg_pages WHERE task=? AND chat=? AND page=?`, d.Task, d.Chat, sp.pageNum).Scan(&st, &nextMs); qErr != nil {
				return qErr
			}
			if st != "sent" {
				// This batch has not reached Telegram. Leave any earlier claims
				// eligible for retry without touching the unconfirmed page.
				for _, prev := range claimed {
					if _, err := b.db.ExecContext(ctx, "UPDATE tg_pages SET state='pending' WHERE task=? AND chat=? AND page=? AND state='uncertain'", d.Task, d.Chat, prev.pageNum); err != nil {
						return err
					}
				}
				return recordPageFailure(sp.pageNum, st, time.UnixMilli(nextMs).Sub(b.now()), nil)
			}
		}
		if len(claimed) == 0 {
			return nil
		}
		if err := b.checkDeliveryAccess(ctx, d); err != nil {
			state, delay := "failed", time.Duration(0)
			if errors.Is(err, control.ErrMembershipUnavailable) {
				state, delay = "pending", 10*time.Second
			}
			nextAt := b.now().Add(delay).UnixMilli()
			for _, sp := range claimed {
				_, _ = b.db.ExecContext(ctx, `UPDATE tg_pages SET state=?,receipt=0,next=? WHERE task=? AND chat=? AND page=?`, state, nextAt, d.Task, d.Chat, sp.pageNum)
			}
			return recordPageFailure(claimed[0].pageNum, state, delay, err)
		}
		if len(claimed) >= 2 {
			items := make([]mediaItem, len(claimed))
			for i, sp := range claimed {
				items[i] = sp.item
			}
			ids, err := b.client.sendMediaGroup(ctx, d.Chat, items, d.Thread, replyID)
			if err == nil {
				nowMs := b.now().UnixMilli()
				for i, sp := range claimed {
					_, _ = b.db.ExecContext(ctx, `UPDATE tg_pages SET state='sent',receipt=?,next=? WHERE task=? AND chat=? AND page=?`, ids[i], nowMs, d.Task, d.Chat, sp.pageNum)
				}
				return nil
			}
			var api *APIError
			if !errors.As(err, &api) || !(api.Code == 400 || api.Code == 413 || (api.Code == 429 && api.RetryAfter == 0)) {
				state, delay := deliveryFault(err)
				nextAt := b.now().Add(delay).UnixMilli()
				for _, sp := range claimed {
					_, _ = b.db.ExecContext(ctx, `UPDATE tg_pages SET state=?,receipt=0,next=? WHERE task=? AND chat=? AND page=?`, state, nextAt, d.Task, d.Chat, sp.pageNum)
				}
				return recordPageFailure(claimed[0].pageNum, state, delay, err)
			}
			// Definite media-group rejection: fall back to individual page uploads.
		}
		for i, sp := range claimed {
			if len(claimed) > 1 {
				if err := b.checkDeliveryAccess(ctx, d); err != nil {
					state, delay := "failed", time.Duration(0)
					if errors.Is(err, control.ErrMembershipUnavailable) {
						state, delay = "pending", 10*time.Second
					}
					nextAt := b.now().Add(delay).UnixMilli()
					for _, rem := range claimed[i:] {
						_, _ = b.db.ExecContext(ctx, `UPDATE tg_pages SET state=?,receipt=0,next=? WHERE task=? AND chat=? AND page=?`, state, nextAt, d.Task, d.Chat, rem.pageNum)
					}
					return recordPageFailure(sp.pageNum, state, delay, err)
				}
			}
			rID := replyID
			if i > 0 {
				rID = 0
			}
			id, sendErr := b.client.sendPageTo(ctx, d.Chat, sp.item.Filename, sp.item.Data, sp.item.Caption, d.Thread, rID, func() error { return b.checkDeliveryAccess(freshMembership(ctx), d) })
			if sendErr != nil {
				state, delay := deliveryFault(sendErr)
				nextAt := b.now().Add(delay).UnixMilli()
				_, _ = b.db.ExecContext(ctx, `UPDATE tg_pages SET state=?,receipt=0,next=? WHERE task=? AND chat=? AND page=?`, state, nextAt, d.Task, d.Chat, sp.pageNum)
				// Reset remaining unattempted pages back to pending so a retry can deliver them.
				for _, rem := range claimed[i+1:] {
					_, _ = b.db.ExecContext(ctx, `UPDATE tg_pages SET state='pending',next=? WHERE task=? AND chat=? AND page=?`, nextAt, d.Task, d.Chat, rem.pageNum)
				}
				return recordPageFailure(sp.pageNum, state, delay, sendErr)
			}
			_, _ = b.db.ExecContext(ctx, `UPDATE tg_pages SET state='sent',receipt=?,next=? WHERE task=? AND chat=? AND page=?`, id, b.now().UnixMilli(), d.Task, d.Chat, sp.pageNum)
		}
		return nil
	}

	batch := make([]stagedPage, 0, min(total, maxMediaGroup))
	replyID := d.Card
	for i := 0; i < total; i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		pageNum := i + 1
		var st string
		if qErr := b.db.QueryRowContext(ctx, `SELECT state FROM tg_pages WHERE task=? AND chat=? AND page=?`, d.Task, d.Chat, pageNum).Scan(&st); qErr == nil && st == "sent" {
			continue
		}
		page, err := report.RenderPage(res.ResultSet, model.NewPage(i, size, len(res.NodeOrder)), opts)
		if err != nil {
			if len(batch) > 0 {
				if fErr := flush(batch, replyID); fErr != nil {
					return fErr
				}
			}
			return recordPageFailure(pageNum, "failed", 0, err)
		}
		asPhoto := shouldSendAsPhoto(page.PNG, d.Chat < 0)
		if len(batch) > 0 && asPhoto != batch[0].item.AsPhoto {
			if err := flush(batch, replyID); err != nil {
				return err
			}
			clear(batch)
			batch = batch[:0]
			replyID = 0
		}
		batch = append(batch, stagedPage{
			pageNum: pageNum,
			item: mediaItem{
				Filename: reportFilename(res, pageNum, page.Total),
				Data:     page.PNG,
				Caption:  reportCaption(l, res, page, opts.SpeedUnit),
				AsPhoto:  asPhoto,
			},
		})
		if len(batch) == maxMediaGroup {
			if err := flush(batch, replyID); err != nil {
				return err
			}
			clear(batch)
			batch = batch[:0]
			replyID = 0
		}
	}
	if len(batch) > 0 {
		if err := flush(batch, replyID); err != nil {
			return err
		}
	}
	return nil
}

// refreshPrivateTaskKeys re-renders the keyboard of a finished private
// progress card after its report delivery changed.
func (b *Bot) refreshPrivateTaskKeys(ctx context.Context, d delivery, body string, l lang) {
	sess := &session{Actor: d.Actor, TGID: d.TG, ChatID: d.Chat, Key: "personal", lang: l}
	keys, err := b.keys(ctx, sess, b.taskChoices(ctx, d.Chat, d.Task, true, true))
	if err != nil {
		return
	}
	unlock := b.lockCard(d)
	defer unlock()
	_ = b.edit(ctx, d.Chat, d.Card, body, keys)
}

func (b *Bot) deliverPage(ctx context.Context, d delivery, res control.TaskResult, p report.PNGPage, unit string) (string, time.Duration, error) {
	page := p.Index + 1
	// An uncertain page is never sent again by the background loop, even
	// after a restart. A definite 429 response explicitly permits a retry.
	_, err := b.db.ExecContext(ctx, `INSERT OR IGNORE INTO tg_pages(task,chat,page,state) VALUES(?,?,?,'pending')`, d.Task, d.Chat, page)
	if err != nil {
		return "", 0, err
	}
	result, err := b.db.ExecContext(ctx, `UPDATE tg_pages SET state='uncertain' WHERE task=? AND chat=? AND page=? AND state='pending' AND next<=?`, d.Task, d.Chat, page, b.now().UnixMilli())
	if err != nil {
		return "", 0, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return "", 0, err
	}
	if n == 0 {
		var state string
		var next int64
		err = b.db.QueryRowContext(ctx, `SELECT state,next FROM tg_pages WHERE task=? AND chat=? AND page=?`, d.Task, d.Chat, page).Scan(&state, &next)
		return state, time.UnixMilli(next).Sub(b.now()), err
	}
	var id int64
	var delay time.Duration
	state := "sent"
	if err = b.checkDeliveryAccess(ctx, d); err != nil {
		state = "failed"
		if errors.Is(err, control.ErrMembershipUnavailable) {
			state, delay = "pending", 10*time.Second
		}
	} else {
		id, err = b.client.sendPageTo(ctx, d.Chat, reportFilename(res, page, p.Total), p.PNG, reportCaption(b.langOf(ctx, d.TG), res, p, unit), d.Thread, d.Card, func() error { return b.checkDeliveryAccess(freshMembership(ctx), d) })
		if err != nil {
			state, delay = deliveryFault(err)
		}
	}
	_, writeErr := b.db.ExecContext(ctx, `UPDATE tg_pages SET state=?,receipt=?,next=? WHERE task=? AND chat=? AND page=?`, state, id, b.now().Add(delay).UnixMilli(), d.Task, d.Chat, page)
	return state, delay, errors.Join(err, writeErr)
}

// Recheck the audience immediately before each upload, including after a retry.
func (b *Bot) checkDeliveryAccess(ctx context.Context, d delivery) error {
	if d.Kind != "group" && d.Kind != "group_personal" {
		return b.checkPrivateReportAccess(ctx, d.Actor, d.Chat, d.Task)
	}
	groupID := strconv.FormatInt(d.Chat, 10)
	ctx = b.withMembershipLookup(ctx, groupID, strconv.FormatInt(d.TG, 10))
	g, err := b.ctrl.RequireGroup(ctx, d.Actor, groupID, false)
	if err != nil {
		return err
	}
	if g.Policy.PrivateDetails || g.Policy.DirectImageDisabled() {
		return errors.New("group report details are restricted")
	}
	resultGroup, err := b.ctrl.ResultGroupID(ctx, d.Actor, d.Task)
	if err != nil {
		return err
	}
	if d.Kind == "group_personal" {
		if !g.Policy.DirectImageEnabled() || resultGroup != "" || !b.hasPersonalGroupLaunch(ctx, d.Task, d.Actor, d.Chat) {
			return errors.New("personal group report is not permitted")
		}
		return nil
	}
	if !g.Policy.DirectImageEnabled() && b.cfg.DisableAutoReport {
		return errors.New("group report auto-delivery is disabled")
	}
	if resultGroup != groupID {
		return errors.New("report belongs to another audience")
	}
	return nil
}

// Keep the funding source visible as the picker becomes a progress card.
// Delivery policy is evaluated separately, including after policy changes.
func (d delivery) groupProgress(l lang, summary control.TaskSummary, pos, length int, now time.Time) string {
	quota := tr(l, "本群额度")
	if d.Kind == "group_personal" {
		quota = tr(l, "个人额度")
	}
	return groupSummaryWithQueue(l, summary.State, summary.Nodes, summary.Successful, summary.Failed, summary.Progress, pos, length, now, quota)
}

// groupSummary is the topic card body: counts only, never node names, inputs
// or task IDs.
func groupSummary(l lang, state model.TaskState, nodes, ok, failed int, p model.Progress, now time.Time) string {
	return groupSummaryWithQueue(l, state, nodes, ok, failed, p, 0, 0, now)
}

func groupSummaryWithQueue(l lang, state model.TaskState, nodes, ok, failed int, p model.Progress, queuePos, queueLen int, now time.Time, quota ...string) string {
	terminal := state.Terminal()
	head := stateBadge(l, state)
	var block []string
	if !terminal && p.Total > 0 {
		head = fmt.Sprintf("%s · %.0f%%", head, p.Percent())
		block = append(block, progressBar(p.Percent()))
	}
	if len(quota) > 0 {
		head += " · " + quota[0]
	}
	if qLine := queuePositionFact(l, state, queuePos, queueLen); qLine != "" {
		block = append(block, qLine)
	}
	block = append(block, trf(l, "节点 %d · 成功 %d · 失败 %d", nodes, ok, failed))
	if !terminal && p.Total > 0 {
		facts := []string{trf(l, "检测项 %d/%d", min(p.Total, p.Done+p.Failed+p.Skipped), p.Total)}
		if p.NodesTotal > 0 {
			facts = append([]string{trf(l, "节点 %d/%d", p.NodesDone, p.NodesTotal)}, facts...)
		}
		if p.StartedAt != nil {
			facts = append(facts, trf(l, "用时 %s", now.Sub(*p.StartedAt).Truncate(time.Second).String()))
		}
		block = append(block, strings.Join(facts, " · "))
	}
	return hb(head) + "\n<blockquote>" + strings.Join(block, "\n") + "</blockquote>"
}

// deliveryNote lists delivery problems worth the user's attention.
func (b *Bot) deliveryNote(ctx context.Context, l lang, actor, task string) string {
	rows, err := b.db.QueryContext(ctx, `SELECT state,reason FROM tg_delivery WHERE task=? AND actor=?`, task, actor)
	if err != nil {
		return ""
	}
	defer rows.Close()
	var notes []string
	labels := map[string]string{"uncertain": "📬 送达不确定", "failed": "📬 送达失败", "pending": "📬 投递中"}
	for rows.Next() {
		var state, reason string
		if rows.Scan(&state, &reason) != nil || state == "sent" || state == "pending" && reason == "" {
			continue
		}
		note := tr(l, labels[state])
		var page int
		if reason == "permission" {
			reason = "机器人缺少发图或发文件权限"
		} else if _, e := fmt.Sscanf(reason, "第 %d 页待取", &page); e == nil {
			reason = trf(l, "第 %d 页待取", page)
		}
		if reason != "" {
			note += " · " + tr(l, reason)
		}
		if state == "uncertain" {
			note += " · " + tr(l, "先核对聊天记录，再按需获取")
		}
		notes = append(notes, note)
	}
	if len(notes) == 0 {
		return ""
	}
	return "\n" + strings.Join(notes, "\n")
}
func (b *Bot) sendSinglePage(ctx context.Context, s *session, task string, page int) error {
	res, err := b.privateResult(ctx, s.Actor, s.ChatID, task)
	if err != nil {
		return b.sessionErrorCard(ctx, s, err)
	}
	l := b.langOf(ctx, s.ChatID)
	opts, size, _, err := b.reportOptions(ctx, s.Actor, res, l)
	if err != nil {
		return b.sessionErrorCard(ctx, s, err)
	}
	selection := model.NewPage(page-1, size, len(res.NodeOrder))
	if page < 1 || page > selection.TotalPages {
		return b.reply(ctx, s.ChatID, trf(s.lang, "页码须在 1–%d 之间", selection.TotalPages))
	}
	p, err := report.RenderPage(res.ResultSet, selection, opts)
	if err != nil {
		return err
	}
	if err := b.checkPrivateReportAccess(ctx, s.Actor, s.ChatID, task); err != nil {
		return b.sessionErrorCard(ctx, s, err)
	}
	_, err = b.client.sendPageTo(ctx, s.ChatID, reportFilename(res, page, p.Total), p.PNG, reportCaption(l, res, p, opts.SpeedUnit), 0, s.replyTo, func() error { return b.checkPrivateReportAccess(freshMembership(ctx), s.Actor, s.ChatID, task) })
	if err != nil {
		var denied *uploadDenied
		if errors.As(err, &denied) {
			return b.sessionErrorCard(ctx, s, denied.error)
		}
		return b.reply(ctx, s.ChatID, manualDeliveryMessage(l, &manualUploadError{cause: err}))
	}
	return nil
}

// sendAllPages renders and sends every page of a task report to a private chat,
// batching compatible pages with sendMediaGroup and gracefully falling back to
// per-page uploads if Telegram rejects the media group.
func (b *Bot) sendAllPages(ctx context.Context, s *session, task string) error {
	res, err := b.privateResult(ctx, s.Actor, s.ChatID, task)
	if err != nil {
		return b.sessionErrorCard(ctx, s, err)
	}
	if err := b.deliverReportPages(ctx, s.Actor, s.ChatID, s.replyTo, res); err != nil {
		var reqErr *control.RequestError
		if errors.As(err, &reqErr) {
			return b.sessionErrorCard(ctx, s, err)
		}
		return b.reply(ctx, s.ChatID, manualDeliveryMessage(s.lang, err))
	}
	return nil
}

func (b *Bot) deliverReportPages(ctx context.Context, actor string, chatID, replyTo int64, result control.TaskResult) error {
	return b.deliverCheckedPages(ctx, actor, chatID, replyTo, result, func() error { return b.checkPrivateReportAccess(freshMembership(ctx), actor, chatID, result.TaskID) })
}

func (b *Bot) deliverCheckedPages(ctx context.Context, actor string, chatID, replyTo int64, result control.TaskResult, check func() error) error {
	if len(result.NodeOrder) == 0 && result.Failure == nil {
		return b.reply(ctx, chatID, "📭 任务没有可渲染的节点")
	}
	l := b.langOf(ctx, chatID)
	opts, size, total, err := b.reportOptions(ctx, actor, result, l)
	if err != nil {
		return err
	}
	const maxMediaGroup = 10
	batch := make([]mediaItem, 0, min(total, maxMediaGroup))
	states := make([]string, total)
	start := 0
	flush := func() error {
		err := b.sendCheckedBatch(ctx, chatID, replyTo, batch, check, states[start:start+len(batch)])
		start += len(batch)
		var upload *manualUploadError
		if errors.As(err, &upload) {
			upload.states = states
		}
		clear(batch)
		batch = batch[:0]
		replyTo = 0
		return err
	}
	for i := 0; i < total; i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		page, err := report.RenderPage(result.ResultSet, model.NewPage(i, size, len(result.NodeOrder)), opts)
		if err != nil {
			return err
		}
		asPhoto := shouldSendAsPhoto(page.PNG, chatID < 0)
		if len(batch) > 0 && asPhoto != batch[0].AsPhoto {
			if err := flush(); err != nil {
				return err
			}
		}
		batch = append(batch, mediaItem{
			Filename: reportFilename(result, page.Index+1, page.Total),
			Data:     page.PNG,
			Caption:  reportCaption(l, result, page, opts.SpeedUnit),
			AsPhoto:  asPhoto,
		})
		if len(batch) == maxMediaGroup || i+1 == total {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	return nil
}

func (b *Bot) sendReportBatch(ctx context.Context, actor string, chatID, replyTo int64, task string, batch []mediaItem) error {
	return b.sendCheckedBatch(ctx, chatID, replyTo, batch, func() error { return b.checkPrivateReportAccess(ctx, actor, chatID, task) }, make([]string, len(batch)))
}

func (b *Bot) sendCheckedBatch(ctx context.Context, chatID, replyTo int64, batch []mediaItem, check func() error, states []string) error {
	if len(batch) > 1 {
		if err := check(); err != nil {
			return err
		}
		_, err := b.client.sendMediaGroup(ctx, chatID, batch, 0, replyTo)
		if err == nil {
			for i := range states {
				states[i] = "sent"
			}
			return nil
		}
		// A missing receipt or broken connection can mean Telegram already
		// delivered the album. Only split batches on a definite rejection.
		var api *APIError
		if !errors.As(err, &api) || !(api.Code == 400 || api.Code == 413 || api.Code == 429 && api.RetryAfter == 0) {
			for i := range states {
				states[i], _ = deliveryFault(err)
			}
			return &manualUploadError{cause: err, states: states}
		}
	}
	for i, item := range batch {
		if err := check(); err != nil {
			return err
		}
		if _, err := b.client.sendPageTo(ctx, chatID, item.Filename, item.Data, item.Caption, 0, replyTo, check); err != nil {
			var denied *uploadDenied
			if errors.As(err, &denied) {
				return denied.error
			}
			states[i], _ = deliveryFault(err)
			return &manualUploadError{cause: err, states: states}
		}
		states[i] = "sent"
		replyTo = 0
	}
	return nil
}

// Resolve the destination again immediately before each private upload. A web
// account can keep access to the task after its Telegram chat has been unlinked.
func (b *Bot) checkPrivateRecipient(ctx context.Context, actor string, chat int64) error {
	if chat <= 0 {
		return errors.New(tr(b.langOf(ctx, chat), "报告只能在私聊获取"))
	}
	current, err := b.ctrl.ResolveTelegram(ctx, strconv.FormatInt(chat, 10))
	if err != nil {
		return err
	}
	if current != actor {
		return &control.RequestError{Code: control.CodeForbidden, Message: "报告接收身份已改变"}
	}
	return nil
}

func (b *Bot) checkPrivateReportAccess(ctx context.Context, actor string, chat int64, task string) error {
	if err := b.checkPrivateRecipient(ctx, actor, chat); err != nil {
		return err
	}
	_, err := b.ctrl.ResultGroupID(ctx, actor, task)
	return err
}

func (b *Bot) privateResult(ctx context.Context, actor string, chat int64, task string) (control.TaskResult, error) {
	if err := b.checkPrivateRecipient(ctx, actor, chat); err != nil {
		return control.TaskResult{}, err
	}
	return b.ctrl.Result(ctx, actor, task)
}
func reportFilename(r control.TaskResult, page, total int) string {
	stamp := r.CreatedAt.Local().Format("2006-01-02-150405")
	if total <= 1 {
		return fmt.Sprintf("Shione-Report-%s.png", stamp)
	}
	return fmt.Sprintf("Shione-Report-%s-%d.png", stamp, page)
}
func reportCaption(l lang, r control.TaskResult, p report.PNGPage, units ...string) string {
	summary := trf(l, "%d 个节点", len(r.NodeOrder))
	if p.Total > 1 {
		summary = trf(l, "%d 个节点 · 第 %d/%d 页", len(r.NodeOrder), p.Index+1, p.Total)
	}
	unit := model.SpeedUnitMBs
	if len(units) != 0 {
		unit = model.NormalizeSpeedUnit(units[0])
	}
	title, highlights := reportOverview(l, r.ResultSet, unit)
	diagnostic := diagnosticSummary(l, r.ResultSet)
	if diagnostic != "" {
		title = tr(l, lblDiagnostic)
	}
	text := hb(stateBadge(l, r.State)+" · "+title) + " · " + summary + diagnostic
	if highlights != "" {
		if p.Total > 1 {
			highlights = fact(l, "全报告", highlights)
		}
		text += "\n" + highlights
	}
	if r.State.Terminal() {
		var meta []string
		hasRun := r.StartedAt != nil && !r.GeneratedAt.Before(*r.StartedAt)
		hasTotal := !r.CreatedAt.IsZero() && !r.GeneratedAt.Before(r.CreatedAt)
		if hasRun {
			run := r.GeneratedAt.Sub(*r.StartedAt)
			meta = append(meta, trf(l, "用时 %s", formatCaptionDuration(run)))
			if hasTotal {
				total := r.GeneratedAt.Sub(r.CreatedAt)
				if total-run > 2*time.Second {
					meta = append(meta, trf(l, "总计 %s", formatCaptionDuration(total)))
				}
			}
		} else if hasTotal {
			meta = append(meta, trf(l, "用时 %s", formatCaptionDuration(r.GeneratedAt.Sub(r.CreatedAt))))
		}
		if extra := reportMetricHighlights(l, r); extra != "" {
			meta = append(meta, extra)
		}
		if len(meta) > 0 {
			text += "\n" + strings.Join(meta, " · ")
		}
	}
	return text
}

func formatCaptionDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	return d.Round(100 * time.Millisecond).String()
}

func reportMetricHighlights(l lang, r control.TaskResult) string {
	var parts []string
	var maxDLT, maxULT int
	natCounts := map[string]int{}
	var ipRes, ipDC, ipOther int
	crossRegion := 0
	for _, m := range r.Measurements {
		switch {
		case m.Kind == model.MetricDownload && m.Threads > maxDLT:
			maxDLT = m.Threads
		case m.Kind == model.MetricUpload && m.Threads > maxULT:
			maxULT = m.Threads
		case m.ItemID == "network.udp" && m.NATType != "":
			natCounts[m.NATType]++
		case m.ItemID == "network.ip_risk" && m.IPQuality != nil:
			switch strings.ToLower(strings.TrimSpace(m.IPQuality.IPType)) {
			case "residential", "isp":
				ipRes++
			case "hosting", "datacenter":
				ipDC++
			default:
				ipOther++
			}
		case strings.HasPrefix(m.ItemID, "service.") && m.UnlockRelation == model.UnlockRelationCrossRegion:
			crossRegion++
		}
	}
	var threadTags []string
	if maxDLT > 1 {
		threadTags = append(threadTags, fmt.Sprintf("↓%dT", maxDLT))
	}
	if maxULT > 1 {
		threadTags = append(threadTags, fmt.Sprintf("↑%dT", maxULT))
	}
	if len(threadTags) > 0 {
		parts = append(parts, trf(l, "线程 %s", strings.Join(threadTags, " ")))
	}
	if len(natCounts) > 0 {
		order := []struct {
			key   string
			label string
		}{
			{model.NATFullCone, "Full Cone"},
			{model.NATRestrictedCone, "Restricted"},
			{model.NATPortRestrictedCone, "Port Restricted"},
			{model.NATSymmetric, "Symmetric"},
			{model.NATUDPBlocked, "Blocked"},
			{model.NATUnknown, "Unknown"},
		}
		var natParts []string
		for _, entry := range order {
			if c := natCounts[entry.key]; c > 0 {
				natParts = append(natParts, fmt.Sprintf("%s×%d", entry.label, c))
			}
		}
		if len(natParts) > 0 {
			parts = append(parts, "NAT "+strings.Join(natParts, "/"))
		}
	}
	if ipRes+ipDC+ipOther > 0 {
		var ipParts []string
		if ipRes > 0 {
			ipParts = append(ipParts, trf(l, "住宅×%d", ipRes))
		}
		if ipDC > 0 {
			ipParts = append(ipParts, trf(l, "机房×%d", ipDC))
		}
		if ipOther > 0 && ipRes+ipDC == 0 {
			ipParts = append(ipParts, trf(l, "已测×%d", ipOther))
		}
		if len(ipParts) > 0 {
			parts = append(parts, trf(l, "IP 质量 %s", strings.Join(ipParts, "/")))
		}
	}
	if crossRegion > 0 {
		parts = append(parts, trf(l, "跨区/DNS 解锁 %d 项", crossRegion))
	}
	return strings.Join(parts, " · ")
}
