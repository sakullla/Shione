package telegram

import (
	"context"
	"errors"
	"fmt"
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

func stateLabel(s model.TaskState) string { return report.TaskStateLabel(s) }
func (b *Bot) deliveryLoop() {
	defer b.wg.Done()
	timer := time.NewTicker(b.cfg.PollInterval)
	defer timer.Stop()
	for {
		select {
		case <-b.watchCtx.Done():
			return
		case <-timer.C:
			b.drain(b.watchCtx)
		}
	}
}
func (b *Bot) drain(ctx context.Context) {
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
		_ = b.deliverOne(ctx, d)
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
func deliveryFault(err error) (state string, wait time.Duration) {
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
	b.deliveryMu.Lock()
	defer b.deliveryMu.Unlock()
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
	if d.Chat < 0 {
		if _, err = b.ctrl.RequireGroup(ctx, d.Actor, strconv.FormatInt(d.Chat, 10), false); err != nil {
			if errors.Is(err, control.ErrMembershipUnavailable) {
				return b.recordDelivery(ctx, d, "pending", "等待核实群成员身份", b.now().Add(10*time.Second))
			}
			return b.recordDelivery(ctx, d, "failed", "群成员或策略不再允许投递", b.now())
		}
	}
	body := ""
	if d.Chat < 0 {
		summary, e := b.ctrl.Summary(ctx, d.Actor, d.Task)
		err = e
		if err == nil {
			body = fmt.Sprintf("节点测试 · %s\n节点 %d · 成功 %d · 失败 %d", stateLabel(summary.State), summary.Nodes, summary.Successful, summary.Failed)
			status.State = summary.State
		}
	} else {
		status, err = b.ctrl.Status(ctx, d.Actor, d.Task)
		if err == nil {
			body = formatStatus(status)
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
	if body != d.Last {
		var keys keyboard
		if d.Chat > 0 {
			sess := &session{Actor: d.Actor, TGID: d.TG, ChatID: d.Chat, Key: "personal"}
			keys, err = b.keys(ctx, sess, b.taskChoices(ctx, d.Task, status.State.Terminal(), true))
			if err != nil {
				return err
			}
		}
		if d.Card == 0 {
			// Mark an unacknowledged send before contacting Telegram. An interrupted
			// send can only be retried by the user; editing a known card is idempotent.
			if err = b.recordDelivery(ctx, d, "uncertain", "尚未确认卡片送达", b.now()); err != nil {
				return err
			}
			var msg *Message
			msg, err = b.client.sendCard(ctx, d.Chat, d.Thread, body, keys)
			if err == nil {
				d.Card = msg.MessageID
			}
		} else {
			err = b.edit(ctx, d.Chat, d.Card, body, keys)
		}
		if err != nil {
			st, delay := deliveryFault(err)
			if d.Card > 0 && st == "uncertain" {
				st = "pending"
				delay = time.Second
			}
			_ = b.recordDelivery(ctx, d, st, "卡片投递失败", b.now().Add(delay))
			return err
		}
		if err = b.setCard(ctx, d, d.Card, body); err != nil {
			return err
		}
	}
	if !status.State.Terminal() {
		return b.recordDelivery(ctx, d, "pending", "", b.now().Add(b.cfg.PollInterval))
	}
	if d.Kind == "private" && !b.cfg.DisableAutoReport {
		res, err := b.ctrl.Result(ctx, d.Actor, d.Task)
		if err != nil {
			return err
		}
		pages, err := report.RenderPages(res.ResultSet, report.Options{PageSize: b.cfg.PageSize, Now: b.now()})
		if err != nil {
			return err
		}
		for _, page := range pages {
			state, delay, err := b.deliverPage(ctx, d, page)
			if err != nil || state != "sent" {
				if state != "" {
					_ = b.recordDelivery(ctx, d, state, fmt.Sprintf("第 %d 页待取", page.Index+1), b.now().Add(delay))
				}
				return err
			}
		}
	}
	return b.recordDelivery(ctx, d, "sent", "", b.now())
}
func (b *Bot) deliverPage(ctx context.Context, d delivery, p report.PNGPage) (string, time.Duration, error) {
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
	if _, err = b.privateResult(ctx, d.Actor, d.Chat, d.Task); err != nil {
		state = "failed"
		if errors.Is(err, control.ErrMembershipUnavailable) {
			state, delay = "pending", 10*time.Second
		}
	} else {
		id, err = b.client.sendPage(ctx, d.Chat, fmt.Sprintf("tideecho-%s-%d.png", d.Task, page), p.PNG, fmt.Sprintf("任务 %s · 第 %d/%d 页", d.Task, page, p.Total))
		if err != nil {
			state, delay = deliveryFault(err)
		}
	}
	_, writeErr := b.db.ExecContext(ctx, `UPDATE tg_pages SET state=?,receipt=?,next=? WHERE task=? AND chat=? AND page=?`, state, id, b.now().Add(delay).UnixMilli(), d.Task, d.Chat, page)
	return state, delay, errors.Join(err, writeErr)
}

func (b *Bot) deliveryNote(ctx context.Context, actor, task string) string {
	rows, err := b.db.QueryContext(ctx, `SELECT state,reason FROM tg_delivery WHERE task=? AND actor=?`, task, actor)
	if err != nil {
		return ""
	}
	defer rows.Close()
	var notes []string
	labels := map[string]string{"uncertain": "送达情况不确定", "failed": "投递失败", "pending": "投递进行中", "sent": "已投递"}
	for rows.Next() {
		var state, reason string
		if rows.Scan(&state, &reason) == nil {
			notes = append(notes, strings.TrimSpace(labels[state]+" "+reason))
		}
	}
	if len(notes) == 0 {
		return ""
	}
	return "\n" + strings.Join(notes, "\n")
}
func (b *Bot) sendSinglePage(ctx context.Context, s *session, task string, page int) error {
	res, err := b.privateResult(ctx, s.Actor, s.ChatID, task)
	if err != nil {
		return b.replyControlError(ctx, s.ChatID, err)
	}
	pages, err := report.RenderPages(res.ResultSet, report.Options{PageSize: b.cfg.PageSize, Now: b.now()})
	if err != nil {
		return err
	}
	if page < 1 || page > len(pages) {
		return b.reply(ctx, s.ChatID, fmt.Sprintf("页码须在 1–%d 之间。", len(pages)))
	}
	p := pages[page-1]
	if _, err := b.privateResult(ctx, s.Actor, s.ChatID, task); err != nil {
		return b.replyControlError(ctx, s.ChatID, err)
	}
	_, err = b.client.sendPage(ctx, s.ChatID, fmt.Sprintf("tideecho-%s-%d.png", task, page), p.PNG, fmt.Sprintf("任务 %s · 第 %d/%d 页", task, page, p.Total))
	return err
}

// Resolve the destination again immediately before each private upload. A web
// account can keep access to the task after its Telegram chat has been unlinked.
func (b *Bot) privateResult(ctx context.Context, actor string, chat int64, task string) (control.TaskResult, error) {
	if chat <= 0 {
		return control.TaskResult{}, errors.New("逐节点报告只能在私聊获取")
	}
	current, err := b.ctrl.ResolveTelegram(ctx, strconv.FormatInt(chat, 10))
	if err != nil {
		return control.TaskResult{}, err
	}
	if current != actor {
		return control.TaskResult{}, &control.RequestError{Code: control.CodeForbidden, Message: "报告接收身份已改变"}
	}
	return b.ctrl.Result(ctx, actor, task)
}
