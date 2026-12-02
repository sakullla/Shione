package telegram

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/control"
)

type inviteMode struct {
	key, dot, label string
	items           []string
}

// Invite modes carry the colour dot of their item category.
var inviteModes = []inviteMode{
	{"check", "🔵", "连通性", []string{"connectivity.http"}},
	{"topo", "🟣", "拓扑", []string{"topology.node_entry", "topology.exit_ip"}},
	{"down", "🩵", "下行", []string{"bandwidth.download"}},
	{"up", "🩵", "上行", []string{"bandwidth.upload"}},
	{"all", "🌈", "全量", nil},
	{"ping", "🔵", "延迟", []string{"latency.tcp", "latency.loss"}},
	{"udp", "🟣", "UDP 类型", []string{"network.udp"}},
	{"speed", "", "测速", []string{"bandwidth.download"}},
}

func inviteSelection(payload string) (string, inviteMode) {
	for _, mode := range inviteModes {
		if id, ok := strings.CutPrefix(payload, mode.key+"_"); ok && len(id) == 20 {
			return id, mode
		}
	}
	return payload, inviteModes[4] // Existing invitation links used the default selection.
}

// Self-invites use the same one-time private input as group invitations.
func (b *Bot) selfInvite(ctx context.Context, m *Message, actor string) error {
	s := &session{Actor: actor, TGID: m.From.ID, ChatID: m.Chat.ID, lang: b.langOf(ctx, m.From.ID)}
	if ok, err := b.requireUser(ctx, s); !ok || err != nil {
		return err
	}
	l := launch{ID: nonce(), Actor: actor, TGID: m.From.ID, Chat: m.Chat.ID}
	if err := b.createLaunch(ctx, l); err != nil {
		return err
	}
	if err := b.registerInvite(ctx, l.ID, m.From.ID); err != nil {
		return err
	}
	return b.openInvite(ctx, actor, m.From.ID, "speed_"+l.ID)
}
func (b *Bot) registerInvite(ctx context.Context, id string, recipient int64) error {
	_, err := b.db.ExecContext(ctx, "INSERT INTO tg_invites(id,recipient,expires) VALUES(?,?,?) ON CONFLICT(id) DO NOTHING", id, recipient, b.now().Add(15*time.Minute).Unix())
	return err
}
func (b *Bot) inviteCard(ctx context.Context, l launch, lg lang, recipient int64, origin ...int64) error {
	name, err := b.botName(ctx)
	if err != nil {
		return err
	}
	if err = b.registerInvite(ctx, l.ID, recipient); err != nil {
		return err
	}
	keys := keyboard{{{Text: tr(lg, "私聊测速"), URL: "https://t.me/" + name + "?start=invite_speed_" + l.ID, Style: "primary"}}}
	text := tr(lg, "受邀成员请在 15 分钟内私聊提交节点，结果回到本话题。")
	if l.Card > 0 {
		return b.edit(ctx, l.Chat, l.Card, text, keys)
	}
	msg, err := b.client.replyCard(ctx, l.Chat, l.Thread, text, keys, origin...)
	if err == nil {
		_, err = b.db.ExecContext(ctx, "UPDATE tg_launches SET card=? WHERE id=?", msg.MessageID, l.ID)
	}
	return err
}
func (b *Bot) invitedLaunch(ctx context.Context, tg int64, id string) (launch, error) {
	var owner string
	err := b.db.QueryRowContext(ctx, "SELECT l.actor FROM tg_invites i JOIN tg_launches l ON l.id=i.id WHERE i.id=? AND recipient=? AND i.expires>? AND claimed>=0", id, tg, b.now().Unix()).Scan(&owner)
	if err != nil {
		return launch{}, err
	}
	l, err := b.lookupLaunch(ctx, owner, id)
	if err != nil {
		return l, err
	}
	current, err := b.ctrl.ResolveTelegram(ctx, strconv.FormatInt(l.TGID, 10))
	if err != nil || current != owner {
		return l, errors.New("邀请账号已变更")
	}
	if l.Chat < 0 {
		membership, err := b.membership(ctx, strconv.FormatInt(l.Chat, 10), strconv.FormatInt(tg, 10))
		if err != nil || !membership.Member {
			return l, errors.New("无法核实受邀人的群成员身份")
		}
	}
	return l, nil
}
func (b *Bot) openInvite(ctx context.Context, actor string, tg int64, payload string) error {
	id, mode := inviteSelection(payload)
	l, err := b.invitedLaunch(ctx, tg, id)
	if err != nil {
		return b.reply(ctx, tg, "⌛ 邀请已过期、已填写或不属于你")
	}
	if err = b.saveSession(ctx, &session{Key: "invite_" + payload, Actor: actor, TGID: tg, ChatID: tg}, true); err != nil {
		return err
	}
	lg := b.langOf(ctx, tg)
	if mode.key == "speed" {
		prompt := tr(lg, "请在私聊发送订阅、节点链接或配置文件，收到后立即测下载速度。")
		if l.GroupID != "" {
			prompt += "\n" + tr(lg, "结果将回到发起邀请的群话题。")
		}
		return b.reply(ctx, tg, prompt)
	}
	return b.reply(ctx, tg, trf(lg, "📨 邀请 · %s\n请发送订阅链接、节点链接或配置文件。\n发起人可见节点名称和报告，使用%s确认 · /start 退出", tr(lg, mode.label), quotaLabel(lg, l.GroupID)))
}
func (b *Bot) receiveInvite(ctx context.Context, m *Message, payload string) error {
	id, mode := inviteSelection(payload)
	tg := m.From.ID
	l, err := b.invitedLaunch(ctx, tg, id)
	if err != nil {
		return b.reply(ctx, tg, "⌛ 邀请已失效或已填写")
	}
	// A lease also serializes two polling processes during a restart. A saved
	// continuation can be recovered after a crash between preview and handoff.
	now := b.now()
	res, err := b.db.ExecContext(ctx, "UPDATE tg_invites SET claimed=? WHERE id=? AND claimed>=0 AND claimed<=? AND expires>?", now.Add(2*time.Minute).Unix(), id, now.Unix(), now.Unix())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return b.reply(ctx, tg, "⏳ 邀请已处理或正在接收")
	}
	defer b.db.ExecContext(ctx, "UPDATE tg_invites SET claimed=0 WHERE id=? AND claimed=?", id, now.Add(2*time.Minute).Unix())
	sponsor := &session{Key: id, Actor: l.Actor, TGID: l.TGID, ChatID: l.TGID, Launch: id, GroupID: l.GroupID, lang: b.langOf(ctx, l.TGID)}
	lg := b.langOf(ctx, tg)
	previous, err := b.ctrl.ContinuationDraft(ctx, l.Actor, id)
	if err != nil && !control.IsCode(err, control.CodeNotFound) {
		return b.reply(ctx, tg, "❌ 暂时无法读取邀请，请稍后重试")
	}
	if previous.Filtered == 0 {
		input, ok := DetectInput(m.Text)
		if doc := m.Document; doc != nil {
			if doc.FileSize > 16<<20 {
				return b.reply(ctx, tg, "❌ 文件超过 16 MiB")
			}
			file, err := b.client.GetFile(ctx, doc.FileID)
			if err != nil {
				return b.reply(ctx, tg, "❌ 无法读取文件，请重新发送")
			}
			data, err := b.client.DownloadFile(ctx, file.FilePath)
			if err != nil {
				return b.reply(ctx, tg, "❌ 无法读取文件，请重新发送")
			}
			input = control.InputRequest{Value: string(data), FileName: doc.FileName}
			ok = true
		}
		if !ok {
			return b.reply(ctx, tg, msgNoInput)
		}
		sponsor.Items = mode.items
		if mode.key == "speed" {
			id, err := b.ctrl.InviteSpeedBackend(ctx, l.Actor, l.GroupID)
			if err != nil {
				return b.replyControlError(ctx, tg, err)
			}
			sponsor.Backends = []string{id}
		}
		if mode.key == "topo" || mode.key == "check" {
			sponsor.Items, err = b.ctrl.AvailableInviteItems(ctx, l.Actor, l.GroupID, mode.key)
			if err != nil || len(sponsor.Items) == 0 {
				return b.reply(ctx, tg, "⛔ 后端未配置所选检测项")
			}
		}
		sponsor.Input = &input
		sponsor.DraftID = previous.DraftID
		sponsor.Revision = previous.Revision
		previous, err = b.runPreview(ctx, sponsor)
		if err != nil {
			if mode.key == "speed" {
				return b.replyControlError(ctx, tg, err)
			}
			return b.reply(ctx, tg, formatInputFailure(lg, previous, err))
		}
		if previous.Filtered == 0 {
			return b.reply(ctx, tg, formatInputFailure(lg, previous, nil))
		}
	}
	if mode.key == "speed" {
		b.deliveryMu.Lock()
		status, submitErr := b.ctrl.Submit(ctx, l.Actor, control.SubmitRequest{DraftID: previous.DraftID, Revision: previous.Revision})
		if submitErr != nil {
			b.deliveryMu.Unlock()
			return b.replyControlError(ctx, tg, submitErr)
		}
		_, delErr := b.db.ExecContext(ctx, "DELETE FROM tg_active WHERE tgid=? AND slot=?", tg, "invite_"+payload)
		var cardErr error
		if l.GroupID == "" {
			cardSess := &session{Actor: l.Actor, TGID: l.TGID, ChatID: l.TGID, Key: "personal", lang: sponsor.lang, TaskID: status.TaskID}
			cardErr = b.bindPrivateProgressCard(ctx, cardSess, status)
		}
		b.deliveryMu.Unlock()
		if err := errors.Join(delErr, cardErr); err != nil {
			return err
		}
		if l.GroupID != "" {
			text := tr(lg, "已提交测速，进度见原话题。")
			if target, ok := strings.CutPrefix(strconv.FormatInt(l.Chat, 10), "-100"); ok && l.Card > 0 {
				_, err = b.client.replyCard(ctx, tg, 0, text, keyboard{{{Text: tr(lg, "返回原对话"), URL: fmt.Sprintf("https://t.me/c/%s/%d", target, l.Card)}}}, m.MessageID)
				return err
			}
			return b.reply(ctx, tg, text)
		}
		if tg != l.TGID {
			return b.reply(ctx, tg, tr(lg, "✅ 已提交测速"))
		}
		return nil
	}
	sponsor.restorePreview(previous)
	sponsor.Input = &control.InputRequest{}
	sponsor.Version = previous.Revision
	if err = b.saveSession(ctx, sponsor, l.TGID == tg); err != nil {
		return err
	}
	if _, err = b.db.ExecContext(ctx, "UPDATE tg_invites SET claimed=-1 WHERE id=?", id); err != nil {
		return err
	}
	sl := sponsor.lang
	prefix := trf(sl, "📨 邀请已提交 · %s", tr(sl, mode.label)) + "\n"
	if l.GroupID != "" {
		prefix = trf(sl, "📨 邀请已提交 · %s · 进度见原话题", tr(sl, mode.label)) + "\n"
	}
	if err = b.previewCard(ctx, sponsor, previous, prefix); err != nil {
		return b.reply(ctx, tg, "💾 草稿已保存，请发起人点「发起人查看草稿」")
	}
	if tg != l.TGID {
		_, err = b.db.ExecContext(ctx, "DELETE FROM tg_active WHERE tgid=? AND slot=?", tg, "invite_"+payload)
		if err != nil {
			return err
		}
		text := tr(lg, "✅ 已提交 · 发起人确认后在其私聊出报告")
		if l.GroupID != "" {
			text = tr(lg, "✅ 已提交 · 发起人确认后在原话题看进度")
			if target, ok := strings.CutPrefix(strconv.FormatInt(l.Chat, 10), "-100"); ok && l.Card > 0 {
				_, err = b.client.replyCard(ctx, tg, 0, text, keyboard{{{Text: tr(lg, "返回原对话"), URL: fmt.Sprintf("https://t.me/c/%s/%d", target, l.Card)}}}, m.MessageID)
				return err
			}
		}
		_, err = b.client.replyCard(ctx, tg, 0, text, nil, m.MessageID)
		return err
	}
	return nil
}
