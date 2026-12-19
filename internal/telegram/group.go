package telegram

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/control"
)

// scheduleBotDelete queues a bot message in a group for deletion after delay.
// It reuses tg_source_deletes: warn=0 because a short notice never carries
// sensitive input, so a missing delete permission is not reported to anyone.
func (b *Bot) scheduleBotDelete(ctx context.Context, chat, msg int64, delay time.Duration) error {
	if chat >= 0 || msg <= 0 {
		return nil
	}
	_, err := b.db.ExecContext(ctx, "INSERT OR IGNORE INTO tg_source_deletes(chat,message,submitter,next,warn) VALUES(?,?,0,?,0)", chat, msg, b.now().Add(delay).Unix())
	return err
}

// A reply belongs to its author. Do not send its cleanup warning to
// the member who ran the command, including for anonymous senders.
func sourceAuthor(m *Message, id int64) int64 {
	if m.ReplyTo != nil && m.ReplyTo.MessageID == id {
		m = m.ReplyTo
	}
	if m.From == nil || m.From.IsBot || m.SenderChat != nil {
		return 0
	}
	return m.From.ID
}

// queueSensitiveDelete queues a user message that carries subscription input
// for deletion now. Without delete permission the submitter is told privately
// (warn=1), like every other group source message.
func (b *Bot) queueSensitiveDelete(ctx context.Context, chat, msg, submitter int64) error {
	if chat >= 0 || msg <= 0 {
		return nil
	}
	_, err := b.db.ExecContext(ctx, "INSERT OR IGNORE INTO tg_source_deletes(chat,message,submitter) VALUES(?,?,?)", chat, msg, submitter)
	return err
}

// sendGroupNotice sends a short notice into the topic of m and schedules its
// deletion after transientNoticeLife.
func (b *Bot) sendGroupNotice(ctx context.Context, m *Message, text string, keys keyboard) error {
	msg, err := b.client.replyCard(ctx, m.Chat.ID, m.ThreadID, text, keys, m.MessageID)
	if err != nil {
		return err
	}
	return b.scheduleBotDelete(ctx, m.Chat.ID, msg.MessageID, transientNoticeLife)
}

// looksImportable reports whether text carries something /test can import:
// a link with a scheme (subscription or share link), a Clash/Mihomo/sing-box
// configuration or a long base64 payload. Plain words never qualify.
func looksImportable(text string) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return false
	}
	lower := strings.ToLower(trimmed)
	if strings.Contains(lower, "://") {
		return true
	}
	for _, marker := range []string{"proxies:", "proxy-providers:", "\"outbounds\"", "outbounds:"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	for _, field := range strings.Fields(trimmed) {
		if len(field) >= 24 && isLikelyBase64(field) {
			return true
		}
	}
	return false
}

// replyImportable reports whether the message m replies to is a user message
// with a file or importable text.
func replyImportable(m *Message) bool {
	doc, text := replySource(m)
	return doc != nil || looksImportable(text)
}

// mentionRoute classifies a group message that starts with @bot:
//   - "invite": nothing follows (a reply to a member's message without nodes
//     keeps inviting that member);
//   - "test": the text, an attached file or the replied message carries
//     importable input;
//   - "usage": any other text, answered with a short usage notice.
func mentionRoute(m *Message, rest string) string {
	switch {
	case m.Document != nil || looksImportable(rest) || replyImportable(m):
		return "test"
	case strings.TrimSpace(rest) == "":
		return "invite"
	default:
		return "usage"
	}
}

// groupHelpLines lists the group commands; /help and usage notices share them.
func groupHelpLines(l lang, name string) []string {
	return []string{
		tr(l, "不带订阅发起邀请，在私聊或工作台提交。请先核对额度和发图范围。"),
		trf(l, "%s [#方案] [订阅]　发起测试（同样支持 /speed /uspeed /topo /re）", hcode("/test@"+name)),
		trf(l, "%s 订阅链接　查询订阅流量并自动清理原消息", hcode("/subinfo@"+name)),
		trf(l, "%s 查询 BGP 路由", hcode("/bgp@"+name+" 13335")),
		trf(l, "%s [关键词]　查看本群可见执行后端健康与延迟", hcode("/checkslave@"+name)),
		trf(l, "%s [open] [#方案] [包含] [排除]　发起测试邀请；回复成员可定向邀请", hcode("/invite@"+name)),
		trf(l, "%s 订阅链接　同 %s；只发 %s 即发起测试邀请", hcode("@"+name), hcode("/test@"+name), hcode("@"+name)),
	}
}

// groupUsageNotice answers "@bot <other text>": it explains the group
// commands instead of creating an invitation, and cleans itself up.
func (b *Bot) groupUsageNotice(ctx context.Context, m *Message, l lang, name string) error {
	text := hb(tr(l, "💡 群内用法")) + "\n" + strings.Join(groupHelpLines(l, name), "\n")
	return b.sendGroupNotice(ctx, m, text, nil)
}

// bareTestNotice answers a group /test without @bot with a usage notice, at
// most once per group within groupNoticeQuiet. The command may belong to
// another bot in the group (such as koipy), so the original message is never
// deleted; when it carries a subscription the notice asks the sender to
// delete it. Groups where the bot is not allocated stay silent.
func (b *Bot) bareTestNotice(ctx context.Context, m *Message, args string) error {
	g, err := b.ctrl.Group(ctx, strconv.FormatInt(m.Chat.ID, 10))
	if err != nil || !g.Enabled {
		return nil
	}
	key := "bare-test:" + strconv.FormatInt(m.Chat.ID, 10)
	stamp, ok := b.allowGroupNotice(key)
	if !ok {
		return nil
	}
	name, err := b.botName(ctx)
	if err != nil {
		b.releaseGroupNotice(key, stamp)
		return err
	}
	l := b.resolveUserLang(ctx, m.From.ID, m.From.LanguageCode)
	lines := []string{
		hb(tr(l, "💡 群内测试需指明机器人")),
		trf(l, "请使用 %s 订阅链接 发起测试，或回复含订阅的消息发送 %s。", hcode("/test@"+name), hcode("/test@"+name)),
	}
	if m.Document != nil || looksImportable(args) {
		lines = append(lines, tr(l, "🔒 原消息含订阅，请自行删除以免泄露。"))
	}
	if err := b.sendGroupNotice(ctx, m, strings.Join(lines, "\n"), nil); err != nil {
		// Nothing was shown: the next bare /test may try again.
		b.releaseGroupNotice(key, stamp)
		return err
	}
	return nil
}

// groupNoticeKey names the throttle bucket of a "testing not enabled" card:
// group-wide reasons (not allocated, disabled) per group, per-member reasons
// per group and member. member reports a per-member reason.
func groupNoticeKey(chat, user int64, reqErr error) (key string, member bool) {
	key = strconv.FormatInt(chat, 10)
	switch {
	case control.IsCode(reqErr, control.CodeNotFound):
	case reqErr != nil && strings.Contains(reqErr.Error(), "group is disabled"):
	default:
		return key + ":" + strconv.FormatInt(user, 10), true
	}
	return key, false
}

// allowGroupNotice reports whether the notice key may be shown now and
// reserves the showing. The caller releases the reservation with
// releaseGroupNotice when the notice could not be sent, so a failed send
// does not mute the group for groupNoticeQuiet.
func (b *Bot) allowGroupNotice(key string) (time.Time, bool) {
	now := b.now()
	for {
		last, loaded := b.groupNotices.LoadOrStore(key, now)
		if !loaded {
			return now, true
		}
		if now.Sub(last.(time.Time)) < groupNoticeQuiet {
			return time.Time{}, false
		}
		if b.groupNotices.CompareAndSwap(key, last, now) {
			return now, true
		}
	}
}

// releaseGroupNotice drops the reservation made by allowGroupNotice at stamp
// unless a later showing replaced it.
func (b *Bot) releaseGroupNotice(key string, stamp time.Time) {
	b.groupNotices.CompareAndDelete(key, stamp)
}

// pruneGroupNotices forgets throttle entries older than groupNoticeQuiet so
// per-member keys do not accumulate.
func (b *Bot) pruneGroupNotices() {
	now := b.now()
	b.groupNotices.Range(func(key, value any) bool {
		if now.Sub(value.(time.Time)) >= groupNoticeQuiet {
			b.groupNotices.CompareAndDelete(key, value)
		}
		return true
	})
}

// hasPersonalAccess reports whether actor may test with personal quota.
func (b *Bot) hasPersonalAccess(ctx context.Context, actor string) bool {
	_, err := b.ctrl.Backends(ctx, actor)
	return err == nil
}

// hasPersonalOnlineBackend reports whether actor has personal testing access
// with at least one usable online backend.
func (b *Bot) hasPersonalOnlineBackend(ctx context.Context, actor string) bool {
	if !b.hasPersonalAccess(ctx, actor) {
		return false
	}
	cat, err := b.ctrl.LightCatalog(ctx, actor, "", nil)
	if err != nil {
		return false
	}
	return hasOnlineBackend(cat)
}

// groupQuotaRows is the scope picker of a group /test card. "My quota" is
// offered only with personal testing rights and "group quota" only when the
// group has a usable backend; cancel is always there.
func groupQuotaRows(personal, group bool, value string) [][]choice {
	var row []choice
	if personal {
		row = append(row, choice{lblMyQuota, "personal", value})
	}
	if group {
		row = append(row, choice{lblGroupQuota, "group", value})
	}
	cancel := choice{lblCancel, "group-cancel", value}
	if len(row) == 2 {
		return [][]choice{row, {cancel}}
	}
	return [][]choice{append(row, cancel)}
}

// groupBackendState reads the backend diagnosis of a group space. A failed
// catalog read counts as usable so the regular flow reports the real error.
func (b *Bot) groupBackendState(ctx context.Context, actor, groupID string) control.CatalogBackendState {
	cat, err := b.ctrl.LightCatalog(ctx, actor, groupID, nil)
	if err != nil || cat.BackendState == "" {
		return control.CatalogBackendsOK
	}
	if cat.BackendState == control.CatalogBackendsOK && !hasOnlineBackend(cat) {
		return control.CatalogBackendsOffline
	}
	return cat.BackendState
}

// noBackendCard explains why a group has no usable backend: nothing is
// allocated, the group administrators have not enabled the allocation, or the
// enabled backends are offline or unavailable. A group administrator gets the
// group space management entry when the Mini App is configured. Backend names
// are never shown.
func (b *Bot) noBackendCard(ctx context.Context, actor, groupID string, state control.CatalogBackendState, l lang) (string, keyboard) {
	var reason, guide string
	var keys keyboard
	switch state {
	case control.CatalogBackendsUnallocated:
		reason = tr(l, "本群尚未分配执行节点")
		guide = tr(l, "请联系实例管理员在管理后台「群组分配」为本群分配执行节点。")
	case control.CatalogBackendsNotEnabled:
		reason = tr(l, "已分配的执行节点尚未在群内启用")
		guide = tr(l, "请联系群管理员在群空间管理中启用执行节点。")
		if _, err := b.ctrl.RequireGroup(ctx, actor, groupID, true); err == nil {
			guide = tr(l, "你是群管理员：请在群空间管理中勾选群内可用执行节点后重试。")
			if app, ok := b.appButton(ctx, l, lblAppOpen, "group_"+groupID); ok {
				keys = keyboard{{app}}
			}
		}
	default:
		reason = tr(l, "已启用的执行节点均离线或不可用")
		guide = tr(l, "请稍后重试，或联系管理员检查执行节点状态。")
	}
	lines := []string{fact(l, "原因", esc(reason)), fact(l, "指引", esc(guide))}
	return hb(tr(l, "⛔ 本群暂无可用执行节点")) + "\n<blockquote>" + strings.Join(lines, "\n") + "</blockquote>", keys
}

// replyNoBackend answers m with noBackendCard.
func (b *Bot) replyNoBackend(ctx context.Context, m *Message, actor, groupID string, state control.CatalogBackendState, l lang) error {
	text, keys := b.noBackendCard(ctx, actor, groupID, state, l)
	_, err := b.client.replyCard(ctx, m.Chat.ID, m.ThreadID, text, keys, m.MessageID)
	return err
}

// takeGroupSource removes a staged group input and queues its command and
// source messages for deletion. It reports whether this call removed it, so
// concurrent expiry and cancellation close the card only once. With
// expiredOnly the row is taken only while it is still expired, so an input
// claimed for a launch in the meantime (see claimGroupSource) is left alone.
func (b *Bot) takeGroupSource(ctx context.Context, chat int64, id string, submitter int64, expiredOnly bool) (bool, error) {
	if !strings.HasPrefix(id, "source_") {
		return false, nil
	}
	tx, err := b.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var command, source int64
	var raw string
	query := "DELETE FROM tg_group_sources WHERE id=? AND chat=? RETURNING command,source,input"
	args := []any{id, chat}
	if expiredOnly {
		query = "DELETE FROM tg_group_sources WHERE id=? AND chat=? AND expires<=? RETURNING command,source,input"
		args = append(args, b.now().Unix())
	}
	err = tx.QueryRowContext(ctx, query, args...).Scan(&command, &source, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	staged, _ := decodeStagedGroupInput(raw)
	if !staged.DeletedQueued {
		for _, msg := range []int64{command, source} {
			if msg > 0 {
				if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO tg_source_deletes(chat,message,submitter) VALUES(?,?,?)", chat, msg, submitter); err != nil {
					return false, err
				}
			}
		}
	}
	if staged.DraftLaunchID != "" {
		_, _ = tx.ExecContext(ctx, "DELETE FROM tg_launches WHERE id=? AND task=''", staged.DraftLaunchID)
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	if staged.DraftID != "" && submitter > 0 {
		if actor, aErr := b.ctrl.ResolveTelegram(ctx, strconv.FormatInt(submitter, 10)); aErr == nil {
			_ = b.ctrl.DiscardDraft(ctx, actor, staged.DraftID)
		}
	}
	return true, nil
}

// closeGroupCard leaves a final text without buttons on a group card and
// removes it after transientNoticeLife.
func (b *Bot) closeGroupCard(ctx context.Context, chat, card int64, text string) error {
	if card <= 0 {
		return nil
	}
	err := b.edit(ctx, chat, card, text, nil)
	return errors.Join(err, b.scheduleBotDelete(ctx, chat, card, transientNoticeLife))
}

// expiredSourceText tells the initiator that the staged input expired.
func (b *Bot) expiredSourceText(ctx context.Context, l lang) string {
	cmd := "/test"
	if name, err := b.botName(ctx); err == nil {
		cmd += "@" + name
	}
	return trf(l, "⌛ 输入已过期，请重新发送 %s", hcode(cmd))
}

// expireGroupSources closes staged group /test inputs nobody started: the
// command and source messages are deleted like any sensitive source and the
// scope card says the input expired, then is cleaned up.
func (b *Bot) expireGroupSources(ctx context.Context) {
	rows, err := b.db.QueryContext(ctx, "SELECT id,chat,card,tgid FROM tg_group_sources WHERE expires<=? LIMIT 20", b.now().Unix())
	if err != nil {
		return
	}
	type expired struct {
		id               string
		chat, card, tgid int64
	}
	var jobs []expired
	for rows.Next() {
		var j expired
		if rows.Scan(&j.id, &j.chat, &j.card, &j.tgid) == nil {
			jobs = append(jobs, j)
		}
	}
	rows.Close()
	for _, j := range jobs {
		taken, err := b.takeGroupSource(ctx, j.chat, j.id, j.tgid, true)
		if err != nil || !taken {
			continue
		}
		_ = b.closeGroupCard(ctx, j.chat, j.card, b.expiredSourceText(ctx, b.langOf(ctx, j.tgid)))
	}
}

// launchDraftCard is the private card of a group /test started without
// input: it names the group and quota, tells where progress appears and
// offers to discard the draft or continue in the Mini App.
func (b *Bot) launchDraftCard(ctx context.Context, s *session, ln launch) error {
	l := s.lang
	group := strconv.FormatInt(ln.Chat, 10)
	name := group
	if g, err := b.ctrl.Group(ctx, group); err == nil && strings.TrimSpace(g.Name) != "" {
		name = strings.TrimSpace(g.Name)
	}
	where := tr(l, "确认后在原话题显示进度与摘要。")
	if s.GroupID == "" {
		_, auto, _ := b.groupImagePolicy(ctx, delivery{Chat: ln.Chat, Kind: "group_personal"})
		if !auto {
			where = tr(l, "确认后进度与报告在私聊查看。")
		}
	}
	text := hb(trf(l, "📝 群测试草稿 · %s", esc(name))) + "\n<blockquote>" + fact(l, "额度", esc(b.inviteQuotaDisplay(ctx, l, ln.Chat, s.GroupID))) + "</blockquote>\n" +
		tr(l, "发送订阅链接、节点或配置文件，确认后开测。") + "\n" + where
	keys, err := b.keys(ctx, s, [][]choice{{{lblDiscardDraft, "launch-discard", ""}}})
	if err != nil {
		return err
	}
	if app, ok := b.appButton(ctx, l, lblAppContinue, "launch_"+ln.ID); ok {
		keys = append(keys, []button{app})
	}
	_, err = b.show(ctx, s, text, keys)
	return err
}

// discardLaunchDraft drops a group draft from its private card, closes the
// group scope card and returns to the personal session.
func (b *Bot) discardLaunchDraft(ctx context.Context, s *session) (*session, error) {
	l := s.lang
	// Only a still unused entry owns its group card; a used one may carry
	// the progress of a confirmed task.
	ln, lnErr := b.readLaunch(ctx, s.Launch)
	open := lnErr == nil && ln.Chat < 0 && ln.Task == ""
	if err := b.discardDraft(ctx, s); err != nil && !control.IsCode(err, control.CodeNotFound) {
		return s, b.sessionErrorCard(ctx, s, err)
	}
	if open {
		_ = b.closeGroupCard(ctx, ln.Chat, ln.Card, tr(b.langOf(ctx, ln.TGID), "⏹ 已取消测试"))
	}
	personal, err := b.loadSession(ctx, s.Actor, s.TGID, "personal")
	if err != nil {
		return s, err
	}
	personal.lang = l
	personal.editCard = s.editCard
	personal.Version++
	return personal, b.card(ctx, personal, hb(tr(l, "🗑 已放弃群测试草稿"))+"\n"+tr(l, "可回原话题重新发起，或直接在此发送订阅进行个人测试。"), navRow(homeChoice()))
}

// inviteSlotLive reports whether tg is still submitting invitation id: the
// invitation is open to or claimed by tg and has not expired.
func (b *Bot) inviteSlotLive(ctx context.Context, tg int64, id string) bool {
	inv, ln, err := b.readInvite(ctx, id)
	if err != nil {
		return false
	}
	now := b.now().Unix()
	if inv.Expires <= now || ln.Expires <= now || ln.Task == "discarded" {
		return false
	}
	switch inv.State {
	case inviteStateOpen:
		return inv.Recipient == tg || inv.ClaimedBy == tg
	case inviteStateClaimed:
		return inv.ClaimedBy == tg && inv.ClaimExpires > now
	}
	return false
}

// inviteSlotConfirm asks an invitee who sent another command whether to keep
// submitting or to abandon the invitation and run the command. The message is
// kept on the button so it can be replayed after the invitation is released.
func (b *Bot) inviteSlotConfirm(ctx context.Context, actor string, m *Message, slot, id, cmd string) error {
	l := b.langOf(ctx, m.From.ID)
	inv, _, err := b.readInvite(ctx, id)
	if err != nil || inv.ClaimedBy != m.From.ID {
		return b.reply(ctx, m.Chat.ID, tr(l, "⌛ 邀请已失效或已填写"))
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	s := &session{Actor: actor, TGID: m.From.ID, ChatID: m.Chat.ID, Key: slot, lang: l}
	text := hb(tr(l, "📨 你正在提交邀请")) + "\n" +
		trf(l, "执行 %s 将放弃当前邀请。", hcode("/"+cmd)) + "\n" +
		tr(l, "继续提交请直接发送订阅链接、分享链接或配置文件。")
	return b.card(ctx, s, text, []choice{{lblKeepInvite, "inv-slot-keep", id}, {lblLeaveInvite, "inv-slot-leave", inv.actionValue() + "|" + string(raw)}})
}

// retestErrorCard reports a retest that failed before a retest draft exists.
// Its next steps lead back to the task (and, in the personal scope, the task
// list) instead of acting on whatever draft the caller's session holds.
func (b *Bot) retestErrorCard(ctx context.Context, s *session, id, groupID string, err error) error {
	l := s.lang
	if l == "" {
		l = b.langOf(ctx, s.ChatID)
	}
	text := tr(l, toastRetryLater)
	var reqErr *control.RequestError
	if errors.As(err, &reqErr) {
		text = localizeControlError(l, reqErr)
	}
	var row []choice
	if s.GroupID == "" && groupID == "" {
		row = append(row, choice{lblTasks, "history", ""})
	}
	if !control.IsCode(err, control.CodeNotFound) {
		row = append(row, choice{lblBackTask, "status", id})
	}
	if len(row) == 0 {
		row = append(row, homeChoice())
	}
	if s.ChatID <= 0 || s.Actor == "" {
		_, sendErr := b.client.SendMessage(ctx, s.ChatID, text)
		return sendErr
	}
	// Version 0: the buttons recheck access when tapped and do not depend on
	// the caller's draft revision.
	ks := *s
	ks.Version = 0
	ks.lang = l
	keys, kErr := b.keys(ctx, &ks, [][]choice{row})
	if kErr != nil {
		_, sendErr := b.client.SendMessage(ctx, s.ChatID, text)
		return sendErr
	}
	_, sendErr := b.client.sendCard(ctx, s.ChatID, s.ThreadID, text, keys)
	return sendErr
}
