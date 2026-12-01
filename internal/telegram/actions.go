package telegram

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
)

func (b *Bot) action(ctx context.Context, q *CallbackQuery) error {
	if q.From == nil || q.From.IsBot || q.Message == nil {
		return nil
	}
	var a actionRecord
	err := b.db.QueryRowContext(ctx, `SELECT actor,tgid,chat,thread,slot,version,command,value FROM tg_actions WHERE id=? AND expires>?`, q.Data, b.now().Unix()).Scan(&a.Actor, &a.TGID, &a.Chat, &a.Thread, &a.Key, &a.Version, &a.Command, &a.Value)
	actor, resolveErr := b.ctrl.ResolveTelegram(ctx, strconv.FormatInt(q.From.ID, 10))
	if err != nil || resolveErr != nil || a.Actor != actor || q.From.ID != a.TGID || q.Message.Chat.ID != a.Chat || q.Message.ThreadID != a.Thread {
		return b.answer(ctx, q.ID, "入口已失效或属于其他人。请打开当前任务。")
	}
	if a.Chat < 0 {
		if a.Command == "group-new" {
			if _, e := b.ctrl.RequireGroup(ctx, actor, strconv.FormatInt(a.Chat, 10), false); e != nil {
				return b.answer(ctx, q.ID, "当前群权限不可用")
			}
			if e := b.answer(ctx, q.ID, ""); e != nil {
				return e
			}
			return b.card(ctx, &session{Actor: actor, TGID: a.TGID, ChatID: a.Chat, ThreadID: a.Thread}, "发起下一次测试，选择本次额度。", []choice{{"使用我的额度", "personal", ""}, {"使用本群额度", "group", ""}})
		}
		if a.Command == "group-report" || a.Command == "group-stop" {
			status, e := b.ctrl.Status(ctx, actor, a.Value)
			if e != nil || status.GroupID != strconv.FormatInt(a.Chat, 10) {
				return b.answer(ctx, q.ID, "群权限已变更，请重新打开任务。")
			}
			if a.Command == "group-stop" {
				if _, e = b.ctrl.Cancel(ctx, actor, a.Value); e != nil {
					return b.answer(ctx, q.ID, "未能中止，请查看最新状态。")
				}
				return b.answer(ctx, q.ID, "已提交中止请求。")
			}
			if err = b.answer(ctx, q.ID, "正在发送至你的私聊。"); err != nil {
				return err
			}
			return b.sendSinglePage(ctx, &session{TGID: a.TGID, ChatID: a.TGID, Actor: actor}, a.Value, 1)
		}
		if a.Command != "personal" && a.Command != "group" {
			return b.answer(ctx, q.ID, "此操作只能在私聊使用。")
		}
		if err = b.answer(ctx, q.ID, ""); err != nil {
			return err
		}
		return b.chooseGroup(ctx, launch{ID: q.Data, Actor: actor, TGID: a.TGID, Chat: a.Chat, Thread: a.Thread, Card: q.Message.MessageID}, a.Command, a.Value)
	}
	s, err := b.loadSession(ctx, actor, a.TGID, a.Key)
	if err != nil {
		return err
	}
	if a.Version != 0 && a.Version != s.Version {
		if a.Command == "confirm" && s.TaskID != "" && a.Value == draftVersion(s.DraftID, s.Revision) {
			if _, e := b.ctrl.Status(ctx, actor, s.TaskID); e == nil {
				return b.answer(ctx, q.ID, "任务已受理，可在当前卡片查看进度。")
			}
		}
		return b.answer(ctx, q.ID, "草稿已更新，请使用最新卡片或 /start。")
	}
	if err = b.answer(ctx, q.ID, ""); err != nil {
		return err
	}
	if s.GroupID != "" && a.Command != "fresh" {
		if _, err = b.ctrl.RequireGroup(ctx, actor, s.GroupID, false); err != nil {
			return b.replyControlError(ctx, s.ChatID, err)
		}
	}
	s.replyTo = q.Message.MessageID
	s.Version++
	// Live task buttons use the task ID and always re-check access. Draft
	// buttons are tied to one actor, private slot and revision.
	switch a.Command {
	case "fresh":
		s = &session{Key: "personal", TGID: a.TGID, Actor: actor, ChatID: a.Chat, Version: s.Version + 1}
		err = b.reply(ctx, s.ChatID, "发送订阅、节点分享链接或配置文件，创建个人测试。")
	case "history":
		err = b.tasksCard(ctx, s, atoi(a.Value))
	case "rules":
		err = b.rulesCard(ctx, s, atoi(a.Value))
	case "current-preview":
		err = b.previewCard(ctx, s, s.LastPreview, "")
	case "preview":
		if s.Input == nil && s.DraftID != "" {
			err = b.previewCard(ctx, s, s.LastPreview, "")
		} else {
			err = b.previewAndReply(ctx, s)
		}
	case "items":
		err = b.itemsCard(ctx, s, atoi(a.Value))
	case "draft-options":
		err = b.card(ctx, s, "筛选节点或管理常用规则。",
			[]choice{{"包含关键词", "include", ""}, {"排除关键词", "exclude", ""}, {"清除筛选", "filter-clear", ""}},
			[]choice{{"保存规则", "save", ""}, {"常用规则", "rules", ""}},
			[]choice{{"返回预览", "current-preview", ""}})
	case "backends":
		err = b.backendsCard(ctx, s)
	case "capabilities":
		index, page, _ := strings.Cut(a.Value, "/")
		err = b.capabilitiesCard(ctx, s, atoi(index), atoi(page))
	case "pick-item":
		index := atoi(a.Value)
		if index < 0 || index >= len(s.Offered) {
			return b.reply(ctx, a.Chat, "选项已经失效。")
		}
		item := s.Offered[index]
		if !item.Enabled {
			return b.reply(ctx, a.Chat, "此项当前不可用。")
		}
		s.Items = toggled(effectiveItems(s), item.ID)
		s.ItemsKnown = true
		err = b.itemsCard(ctx, s, index/8)
	case "pick-backend":
		s.Backends = toggled(s.Backends, a.Value)
		err = b.backendsCard(ctx, s)
	case "ready":
		if len(s.Items) == 0 {
			err = b.reply(ctx, s.ChatID, "请至少选择一个检测项。")
		} else if len(s.Backends) == 0 {
			err = b.reply(ctx, s.ChatID, "请至少选择一个后端。")
		} else {
			err = b.previewAndReply(ctx, s)
		}
	case "light":
		var items []string
		for _, id := range []string{engine.ItemTCPPing, engine.ItemHTTP, engine.ItemPacketLoss} {
			if item, ok := offeredItem(s.Offered, id); ok && item.Enabled {
				items = append(items, id)
			}
		}
		if len(items) == 0 {
			err = b.reply(ctx, s.ChatID, "此后端没有可用的轻量检测项。")
		} else {
			s.Items = items
			s.ItemsKnown = true
			err = b.previewAndReply(ctx, s)
		}
	case "include", "exclude", "save":
		s.Pending = a.Command
		prompt := "请输入节点名称关键词。"
		if a.Command == "save" {
			prompt = "请输入要保存的规则名称。"
		}
		err = b.reply(ctx, s.ChatID, prompt)
	case "filter-clear":
		err = b.handleFilter(ctx, s, "clear")
	case "confirm":
		if a.Value != draftVersion(s.DraftID, s.Revision) {
			err = b.reply(ctx, a.Chat, "草稿已更新，请重新预览。")
		} else {
			s.confirmCard = q.Message.MessageID
			err = b.confirm(ctx, s, s.DraftID, s.Revision)
		}
	case "status":
		err = b.taskCard(ctx, s, a.Value)
	case "pages":
		err = b.pagesCard(ctx, s, a.Value, 0)
	case "morepages":
		id, p, _ := strings.Cut(a.Value, "|")
		err = b.pagesCard(ctx, s, id, atoi(p))
	case "page":
		id, p, _ := strings.Cut(a.Value, "|")
		err = b.sendSinglePage(ctx, s, id, atoi(p))
	case "stop":
		err = b.stopTask(ctx, s, a.Value)
	case "retest":
		err = b.retestCard(ctx, s, a.Value)
	case "rule":
		if s.Input == nil {
			err = b.reply(ctx, a.Chat, "请先提交订阅，在预览页面选择常用规则。")
		} else {
			err = b.ruleCard(ctx, s, a.Value)
		}
	case "link":
		err = b.ctrl.ConfirmTelegramLink(ctx, strconv.FormatInt(a.TGID, 10), a.Value)
		if err == nil {
			err = b.reply(ctx, a.Chat, "Telegram 身份已确认。请返回网页检查并完成绑定。")
		}
	case "share":
		err = b.share(ctx, s, a.Value)
	default:
		err = b.reply(ctx, a.Chat, "按钮已过期，请重新打开菜单。")
	}
	if err != nil {
		var re *control.RequestError
		if errors.As(err, &re) {
			err = b.replyControlError(ctx, a.Chat, err)
		}
	}
	return errors.Join(err, b.saveSession(ctx, s, true))
}
func (b *Bot) answer(ctx context.Context, id, text string) error {
	return b.client.call(ctx, "answerCallbackQuery", map[string]any{"callback_query_id": id, "text": text}, nil)
}
func atoi(s string) int { n, _ := strconv.Atoi(s); return n }
func toggled(ids []string, id string) []string {
	out := slices.Clone(ids)
	if index := slices.Index(out, id); index >= 0 {
		return slices.Delete(out, index, index+1)
	}
	return append(out, id)
}
func draftVersion(id string, rev int) string { return fmt.Sprintf("%s/%d", id, rev) }
func (s *session) matchesPreview() bool {
	return s.DraftID != "" && slices.Equal(s.LastPreview.SelectedBackends, s.Backends) && slices.Equal(s.LastPreview.Selection.Selected, effectiveItems(s)) && s.Params.Normalized() == s.LastPreview.Params.Normalized() && s.previewed == s.currentKey()
}
func (b *Bot) previewCard(ctx context.Context, s *session, p control.Preview, prefix string) error {
	text := prefix + scopeLabel(p.GroupID) + "测试预览\n\n" + formatPreview(p)
	if p.Estimate.DownloadBytes > 0 || p.Estimate.UploadBytes > 0 {
		text += "\n\n测速流量上限   ↓ " + formatBudgetBytes(p.Estimate.DownloadBytes) + "   ↑ " + formatBudgetBytes(p.Estimate.UploadBytes)
	}
	left := p.Usage.Remaining
	if left.Tasks >= 0 || left.DownloadBytes >= 0 || left.UploadBytes >= 0 {
		text += "\n剩余额度   " + quotaText(left.Tasks, " 次") + "   ↓ " + formatBudgetBytes(left.DownloadBytes) + "   ↑ " + formatBudgetBytes(left.UploadBytes)
	}
	rows := [][]choice{}
	if p.Filtered > 0 && len(p.Selection.Selected) > 0 && len(p.Restrictions) == 0 {
		rows = append(rows, []choice{{"确认并开始测试", "confirm", draftVersion(p.DraftID, p.Revision)}})
	}
	if len(p.Restrictions) > 0 {
		text += "\n限制：" + strings.Join(p.Restrictions, "、")
	}
	var options []choice
	if s.Input != nil {
		rows = append(rows, []choice{{"轻量检查", "light", ""}, {"自选检测项", "items", "0"}, {"执行后端", "backends", ""}})
		options = append(options, choice{"筛选与规则", "draft-options", ""})
	}
	if len(p.BackendItems) > 0 {
		options = append(options, choice{"查看逐后端能力", "capabilities", "0/0"})
	}
	if len(options) > 0 {
		rows = append(rows, options)
	}
	keys, err := b.keys(ctx, s, rows)
	if err != nil {
		return err
	}
	if b.cfg.MiniAppName != "" && s.Launch != "" {
		if name, err := b.botName(ctx); err == nil {
			keys = append(keys, []button{{Text: "在工作台继续", URL: "https://t.me/" + name + "/" + b.cfg.MiniAppName + "?startapp=launch_" + s.Launch}})
		}
	}
	msg, err := b.client.sendCard(ctx, s.ChatID, 0, text, keys)
	if err == nil && s.Launch != "" {
		_, err = b.db.ExecContext(ctx, `INSERT INTO tg_preview_cards(launch,chat,card) VALUES(?,?,?) ON CONFLICT(launch) DO UPDATE SET chat=excluded.chat,card=excluded.card`, s.Launch, s.ChatID, msg.MessageID)
	}
	return err
}
func formatBudgetBytes(n int64) string {
	if n < 0 {
		return "不限"
	}
	for _, unit := range []struct {
		size int64
		name string
	}{{1 << 30, "GiB"}, {1 << 20, "MiB"}, {1 << 10, "KiB"}} {
		if n >= unit.size {
			v := strconv.FormatFloat(float64(n)/float64(unit.size), 'f', 2, 64)
			return strings.TrimRight(strings.TrimRight(v, "0"), ".") + " " + unit.name
		}
	}
	return fmt.Sprintf("%d B", n)
}
func quotaText(n int64, unit string) string {
	if n < 0 {
		return "不限"
	}
	return strconv.FormatInt(n, 10) + unit
}
func (b *Bot) itemsCard(ctx context.Context, s *session, page int) error {
	if page < 0 || page*8 >= len(s.Offered) {
		page = 0
	}
	var rows [][]choice
	for i := page * 8; i < min(len(s.Offered), page*8+8); i++ {
		item := s.Offered[i]
		mark := "□ "
		if slices.Contains(effectiveItems(s), item.ID) {
			mark = "✓ "
		}
		if !item.Enabled {
			continue
		}
		rows = append(rows, []choice{{mark + item.Label, "pick-item", strconv.Itoa(i)}})
	}
	var nav []choice
	if page > 0 {
		nav = append(nav, choice{"上一页", "items", strconv.Itoa(page - 1)})
	}
	if (page+1)*8 < len(s.Offered) {
		nav = append(nav, choice{"下一页", "items", strconv.Itoa(page + 1)})
	}
	nav = append(nav, choice{"查看预览", "ready", ""})
	rows = append(rows, nav)
	return b.card(ctx, s, fmt.Sprintf("选择检测项 · 已选 %d 项 · 第 %d 页", len(effectiveItems(s)), page+1), rows...)
}
func (b *Bot) backendsCard(ctx context.Context, s *session) error {
	backends, err := b.ctrl.ScopedBackends(ctx, s.Actor, s.GroupID)
	if err != nil {
		return err
	}
	var rows [][]choice
	for _, backend := range backends {
		mark := "□ "
		if slices.Contains(s.Backends, backend.ID) {
			mark = "✓ "
		}
		rows = append(rows, []choice{{mark + backend.Name + " · " + backendStateName(backend.State), "pick-backend", backend.ID}})
	}
	rows = append(rows, []choice{{"查看预览", "ready", ""}})
	return b.card(ctx, s, "选择执行后端", rows...)
}
func (b *Bot) rulesCard(ctx context.Context, s *session, offset int) error {
	rules, err := b.ctrl.ScopedRules(ctx, s.Actor, s.GroupID)
	if err != nil {
		return err
	}
	var rows [][]choice
	if offset < 0 || offset >= len(rules) {
		offset = 0
	}
	for _, r := range rules[offset:min(len(rules), offset+12)] {
		rows = append(rows, []choice{{r.Name, "rule", r.ID}})
	}
	if nav := listNavigation("rules", offset, len(rules)); len(nav) != 0 {
		rows = append(rows, nav)
	}
	text := "常用规则"
	if len(rows) == 0 {
		text += "\n还没有规则。可以从测试预览保存当前条件。"
	}
	return b.card(ctx, s, text, rows...)
}
func (b *Bot) confirm(ctx context.Context, s *session, id string, rev int) error {
	if id == "" {
		return b.reply(ctx, s.ChatID, "请先预览输入。")
	}
	b.deliveryMu.Lock()
	defer b.deliveryMu.Unlock()
	// A button owns its preview bubble. A typed /run starts a new status reply.
	if s.Launch != "" {
		var saveErr error
		if s.confirmCard > 0 {
			_, saveErr = b.db.ExecContext(ctx, `INSERT INTO tg_preview_cards(launch,chat,card) VALUES(?,?,?) ON CONFLICT(launch) DO UPDATE SET chat=excluded.chat,card=excluded.card`, s.Launch, s.ChatID, s.confirmCard)
		} else if s.GroupID == "" {
			_, saveErr = b.db.ExecContext(ctx, "DELETE FROM tg_preview_cards WHERE launch=?", s.Launch)
		}
		if saveErr != nil {
			return saveErr
		}
	}
	status, err := b.ctrl.Submit(ctx, s.Actor, control.SubmitRequest{DraftID: id, Revision: rev})
	if err != nil {
		return b.replyControlError(ctx, s.ChatID, err)
	}
	s.TaskID = status.TaskID
	res, err := b.keys(ctx, s, b.taskChoices(ctx, status.TaskID, status.State.Terminal(), true))
	if err != nil {
		return err
	}
	body := "任务已创建\n" + liveStatus(status, b.now())
	kind := "private"
	if s.GroupID != "" {
		kind = "monitor"
	}
	d := delivery{Task: status.TaskID, Chat: s.ChatID, Kind: kind}
	var anchor int64
	err = b.db.QueryRowContext(ctx, "SELECT card FROM tg_delivery WHERE task=? AND chat=? AND kind=?", d.Task, d.Chat, kind).Scan(&anchor)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if anchor > 0 {
		if err = b.edit(ctx, d.Chat, anchor, body, res); err != nil {
			return err
		}
		return b.setCard(ctx, d, anchor, body)
	}
	if kind == "monitor" {
		_, err = b.client.sendCard(ctx, d.Chat, 0, body, res)
		return err
	}
	result, err := b.db.ExecContext(ctx, "UPDATE tg_delivery SET state='uncertain',reason='尚未确认卡片送达' WHERE task=? AND chat=? AND kind='private' AND card=0 AND state='pending' AND next<=?", d.Task, d.Chat, b.now().UnixMilli())
	if err != nil {
		return err
	}
	claimed, err := result.RowsAffected()
	if err != nil || claimed != 1 {
		return err
	}
	msg, err := b.client.sendCard(ctx, d.Chat, 0, body, res)
	if err != nil {
		state, delay := deliveryFault(err)
		return errors.Join(err, b.recordDelivery(ctx, d, state, "卡片投递未完成；可在我的任务中查询", b.now().Add(delay)))
	}
	_, err = b.db.ExecContext(ctx, "UPDATE tg_delivery SET card=?,last_text=?,state='pending',reason='' WHERE task=? AND chat=? AND kind='private'", msg.MessageID, body, d.Task, d.Chat)
	return err
}
func (b *Bot) acceptPreview(ctx context.Context, s *session, p control.Preview) error {
	s.restorePreview(p)
	return b.previewCard(ctx, s, p, "")
}

func (s *session) restorePreview(p control.Preview) {
	s.LastPreview = p
	s.DraftID = p.DraftID
	s.Revision = p.Revision
	s.GroupID = p.GroupID
	s.Backends = p.SelectedBackends
	s.Params = p.Params
	s.ItemsKnown = true
	s.Items = slices.Clone(p.Selection.Selected)
	s.Offered = p.Selection.Offered
	s.Filter = p.Filter
	s.Input = nil
	s.TaskID = ""
	s.previewed = s.currentKey()
}
func (b *Bot) taskChoices(ctx context.Context, id string, terminal, share bool) [][]choice {
	rows := [][]choice{{{"查看任务", "status", id}}}
	if terminal {
		rows = append(rows, []choice{{"获取报告", "pages", id}, {"按原条件复测", "retest", id}}, []choice{{"开始新测试", "fresh", ""}})
	} else {
		rows = append(rows, []choice{{"实时渲染", "page", id + "|1"}, {"中止测试", "stop", id}})
	}
	if share {
		var count int
		if b.db.QueryRowContext(ctx, "SELECT count(*) FROM tg_launches WHERE task=? AND group_id='' AND chat<0", id).Scan(&count) == nil && count > 0 {
			rows = append(rows, []choice{{"向原话题分享摘要", "share", id}})
		}
	}
	return rows
}
func (b *Bot) taskCard(ctx context.Context, s *session, id string) error {
	status, err := b.ctrl.Status(ctx, s.Actor, id)
	if err != nil {
		return err
	}
	s.TaskID = id
	return b.card(ctx, s, formatStatus(status)+b.deliveryNote(ctx, s.Actor, id), b.taskChoices(ctx, id, status.State.Terminal(), true)...)
}
func (b *Bot) pagesCard(ctx context.Context, s *session, id string, offset int) error {
	res, err := b.ctrl.Result(ctx, s.Actor, id)
	if err != nil {
		return err
	}
	total := model.NewPage(0, b.cfg.PageSize, len(res.NodeOrder)).TotalPages
	if total == 1 {
		return b.sendSinglePage(ctx, s, id, 1)
	}
	if offset < 0 || offset >= total {
		offset = 0
	}
	var rows [][]choice
	for i := offset + 1; i <= min(total, offset+8); i++ {
		rows = append(rows, []choice{{fmt.Sprintf("取第 %d 页", i), "page", id + "|" + strconv.Itoa(i)}})
	}
	if offset > 0 {
		rows = append(rows, []choice{{"上一组", "morepages", id + "|" + strconv.Itoa(offset-8)}})
	}
	if offset+8 < total {
		rows = append(rows, []choice{{"下一组", "morepages", id + "|" + strconv.Itoa(offset+8)}})
	}
	return b.card(ctx, s, fmt.Sprintf("逐节点报告 · 共 %d 页", total), rows...)
}
func (b *Bot) share(ctx context.Context, s *session, id string) error {
	var d delivery
	d.Actor = s.Actor
	d.TG = s.TGID
	d.Task = id
	d.Kind = "share"
	err := b.db.QueryRowContext(ctx, "SELECT chat,thread,card FROM tg_launches WHERE task=? AND actor=? AND tgid=? AND group_id='' AND chat<0", id, s.Actor, s.TGID).Scan(&d.Chat, &d.Thread, &d.Card)
	if err != nil {
		return b.reply(ctx, s.ChatID, "此任务没有可分享的原话题。")
	}
	if _, err = b.ctrl.RequireGroup(ctx, s.Actor, strconv.FormatInt(d.Chat, 10), false); err != nil {
		return err
	}
	if _, err = b.ctrl.Summary(ctx, s.Actor, id); err != nil {
		return err
	}
	_, err = b.db.ExecContext(ctx, `INSERT OR IGNORE INTO tg_delivery(task,actor,tgid,chat,thread,card,kind) VALUES(?,?,?,?,?,?,'share')`, id, s.Actor, s.TGID, d.Chat, d.Thread, d.Card)
	if err != nil {
		return err
	}
	if err = b.deliverOne(ctx, d); err != nil {
		return b.reply(ctx, s.ChatID, "原话题投递未完成，可在任务中查询状态。")
	}
	var state string
	if err = b.db.QueryRowContext(ctx, "SELECT state FROM tg_delivery WHERE task=? AND chat=? AND thread=? AND kind='share'", d.Task, d.Chat, d.Thread).Scan(&state); err != nil {
		return err
	}
	if state == "sent" {
		return b.reply(ctx, s.ChatID, "已向原话题分享统计摘要。")
	}
	return b.reply(ctx, s.ChatID, "已记录分享请求。"+b.deliveryNote(ctx, s.Actor, id))
}

// reuseOrigin binds a fresh attempt to its own progress card, even when
// a previous group task is used as the source for retest.
func (b *Bot) reuseOrigin(ctx context.Context, s *session, group, previous string) (string, error) {
	l := launch{ID: nonce(), Actor: s.Actor, TGID: s.TGID, Chat: s.ChatID, GroupID: group}
	if group != "" {
		if _, err := b.ctrl.RequireGroup(ctx, s.Actor, group, false); err != nil {
			return "", err
		}
		var origin launch
		var err error
		if previous != "" {
			err = b.db.QueryRowContext(ctx, "SELECT chat,thread FROM tg_launches WHERE task=? AND group_id=?", previous, group).Scan(&origin.Chat, &origin.Thread)
		} else if s.Launch != "" && s.GroupID == group {
			origin, err = b.readLaunch(ctx, s.Launch)
		} else {
			return "", errors.New("请先从相应群话题发起操作")
		}
		if err != nil || origin.Chat >= 0 {
			return "", errors.New("缺少原话题，请从群内重新发起")
		}
		l.Chat = origin.Chat
		l.Thread = origin.Thread
	}
	if err := b.createLaunch(ctx, l); err != nil {
		return "", err
	}
	return l.ID, nil
}
func (b *Bot) retestCard(ctx context.Context, s *session, id string) error {
	status, err := b.ctrl.Status(ctx, s.Actor, id)
	if err != nil {
		return b.replyControlError(ctx, s.ChatID, err)
	}
	l, err := b.reuseOrigin(ctx, s, status.GroupID, id)
	if err != nil {
		return b.replyControlError(ctx, s.ChatID, err)
	}
	p, err := b.ctrl.RetestPreview(ctx, s.Actor, id, l)
	if err != nil {
		return b.replyControlError(ctx, s.ChatID, err)
	}
	s.Launch = l
	s.Key = l
	return b.acceptPreview(ctx, s, p)
}
func (b *Bot) ruleCard(ctx context.Context, s *session, id string) error {
	rules, err := b.ctrl.ScopedRules(ctx, s.Actor, s.GroupID)
	if err != nil {
		return b.replyControlError(ctx, s.ChatID, err)
	}
	if !slices.ContainsFunc(rules, func(r control.Rule) bool { return r.ID == id }) {
		return b.reply(ctx, s.ChatID, "所选规则不属于当前资源。")
	}
	l, err := b.reuseOrigin(ctx, s, s.GroupID, "")
	if err != nil {
		return b.replyControlError(ctx, s.ChatID, err)
	}
	p, err := b.ctrl.RulePreview(ctx, s.Actor, id, *s.Input, l)
	if err != nil {
		return b.replyControlError(ctx, s.ChatID, err)
	}
	s.Launch = l
	return b.acceptPreview(ctx, s, p)
}

func (b *Bot) capabilitiesCard(ctx context.Context, s *session, index, page int) error {
	matrix := s.LastPreview.BackendItems
	backends := slices.Sorted(maps.Keys(matrix))
	if index < 0 || index >= len(backends) {
		return b.reply(ctx, s.ChatID, "该预览没有后端能力记录。")
	}
	id := backends[index]
	items := slices.Sorted(maps.Keys(matrix[id]))
	if page < 0 || page*10 >= len(items) {
		page = 0
	}
	lines := []string{fmt.Sprintf("后端 %s · %d/%d", id, index+1, len(backends))}
	for _, item := range items[page*10 : min(len(items), page*10+10)] {
		label := item
		if offered, ok := offeredItem(s.Offered, item); ok && offered.Label != "" {
			label = offered.Label + " (" + item + ")"
		}
		state := "未知"
		switch matrix[id][item] {
		case "available":
			state = "可用"
		case "unavailable":
			state = "不可用"
		}
		lines = append(lines, label+" · "+state)
	}
	var nav, pages []choice
	choiceFor := func(label string, backend, offset int) choice {
		return choice{label, "capabilities", fmt.Sprintf("%d/%d", backend, offset)}
	}
	if index > 0 {
		nav = append(nav, choiceFor("上一个后端", index-1, 0))
	}
	if index+1 < len(backends) {
		nav = append(nav, choiceFor("下一个后端", index+1, 0))
	}
	if page > 0 {
		pages = append(pages, choiceFor("上一页", index, page-1))
	}
	if (page+1)*10 < len(items) {
		pages = append(pages, choiceFor("下一页", index, page+1))
	}
	var rows [][]choice
	if len(nav) != 0 {
		rows = append(rows, nav)
	}
	if len(pages) != 0 {
		rows = append(rows, pages)
	}
	rows = append(rows, []choice{{"返回预览", "current-preview", ""}})
	return b.card(ctx, s, strings.Join(lines, "\n"), rows...)
}
