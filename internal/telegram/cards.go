package telegram

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/control"
)

type button struct {
	Text string `json:"text"`
	Data string `json:"callback_data,omitempty"`
	URL  string `json:"url,omitempty"`
}
type keyboard [][]button
type choice struct{ label, command, value string }
type actionRecord struct {
	Key, Actor, Command, Value string
	TGID, Chat, Thread         int64
	Version                    int
}

func nonce() string {
	var raw [15]byte
	if _, err := rand.Read(raw[:]); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(raw[:])
}
func (b *Bot) keys(ctx context.Context, s *session, rows [][]choice) (keyboard, error) {
	tx, err := b.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var keys keyboard
	for _, row := range rows {
		var buttons []button
		for _, item := range row {
			key := nonce()
			version := s.Version
			switch item.command {
			case "status", "pages", "page", "morepages", "retest", "stop", "share":
				version = 0 // These actions recheck access to a specific submitted task.
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO tg_actions(id,actor,tgid,chat,thread,slot,version,command,value,expires) VALUES(?,?,?,?,?,?,?,?,?,?)`, key, s.Actor, s.TGID, s.ChatID, s.ThreadID, s.Key, version, item.command, item.value, b.now().Add(24*time.Hour).Unix())
			if err != nil {
				return nil, err
			}
			buttons = append(buttons, button{Text: item.label, Data: key})
		}
		keys = append(keys, buttons)
	}
	return keys, tx.Commit()
}
func (b *Bot) card(ctx context.Context, s *session, text string, rows ...[]choice) error {
	keys, err := b.keys(ctx, s, rows)
	if err != nil {
		return err
	}
	_, err = b.client.sendCard(ctx, s.ChatID, s.ThreadID, text, keys)
	return err
}
func (b *Bot) edit(ctx context.Context, chat, msg int64, text string, keys keyboard) error {
	payload := map[string]any{"chat_id": chat, "message_id": msg, "text": truncateRunes(text, 4000), "reply_markup": map[string]any{"inline_keyboard": keys}}
	err := b.client.call(ctx, "editMessageText", payload, nil)
	var api *APIError
	if errors.As(err, &api) && api.Code == 400 && strings.Contains(strings.ToLower(api.Description), "message is not modified") {
		return nil
	}
	return err
}
func (b *Bot) botName(ctx context.Context) (string, error) {
	if b.username != "" {
		return b.username, nil
	}
	var user User
	if err := b.client.call(ctx, "getMe", map[string]any{}, &user); err != nil {
		return "", err
	}
	if user.Username == "" {
		return "", errors.New("Telegram 未返回机器人用户名")
	}
	b.username = user.Username
	return b.username, nil
}
func (b *Bot) membership(ctx context.Context, group, tg string) (control.GroupMembership, error) {
	id, err := strconv.ParseInt(tg, 10, 64)
	if err != nil {
		return control.GroupMembership{}, err
	}
	var member struct {
		Status   string `json:"status"`
		IsMember bool   `json:"is_member"`
	}
	err = b.client.call(ctx, "getChatMember", map[string]any{"chat_id": group, "user_id": id}, &member)
	admin := member.Status == "administrator" || member.Status == "creator"
	return control.GroupMembership{Admin: admin, Member: admin || member.Status == "member" || (member.Status == "restricted" && member.IsMember)}, err
}
func (b *Bot) groupMessage(ctx context.Context, m *Message) error {
	text := m.Text
	if text == "" {
		text = m.Caption
	}
	command := strings.Fields(text)
	if len(command) == 0 || !strings.HasPrefix(command[0], "/") {
		return nil
	}
	cmd, target, at := strings.Cut(strings.ToLower(command[0]), "@")
	switch cmd {
	case "/start", "/new", "/test", "/help", "/invite":
	default:
		return nil
	}
	inviteReply := cmd == "/invite" && m.ReplyTo != nil && m.ReplyTo.From != nil && !m.ReplyTo.From.IsBot
	testReply := cmd == "/test" && m.ReplyTo != nil && m.ReplyTo.From != nil && !m.ReplyTo.From.IsBot
	if !at && !inviteReply && !testReply && (m.ReplyTo == nil || m.ReplyTo.From == nil || !m.ReplyTo.From.IsBot) {
		return nil
	}
	name, err := b.botName(ctx)
	if err != nil {
		return err
	}
	if at && !strings.EqualFold(target, name) || !at && !inviteReply && !testReply && !strings.EqualFold(m.ReplyTo.From.Username, name) {
		return nil
	}
	actor, err := b.ctrl.ResolveTelegram(ctx, strconv.FormatInt(m.From.ID, 10))
	if err != nil {
		return err
	}
	_, err = b.ctrl.RequireGroup(ctx, actor, strconv.FormatInt(m.Chat.ID, 10), false)
	if err != nil {
		_, err = b.client.sendCard(ctx, m.Chat.ID, m.ThreadID, "该群尚未开通，或暂时无法核实成员权限。", nil)
		return err
	}
	s := &session{Actor: actor, TGID: m.From.ID, ChatID: m.Chat.ID, ThreadID: m.ThreadID}
	if cmd == "/help" {
		_, err := b.client.sendCard(ctx, m.Chat.ID, m.ThreadID, "群组测试\n/test@"+name+" 选择个人或群额度。\n回复成员消息并发送 /invite@"+name+"，邀请对方私聊填写订阅。", nil)
		return err
	}
	if cmd == "/invite" {
		if !inviteReply {
			_, err := b.client.sendCard(ctx, m.Chat.ID, m.ThreadID, "请回复受邀成员的消息并发送 /invite@"+name+"。", nil)
			return err
		}
		recipient := strconv.FormatInt(m.ReplyTo.From.ID, 10)
		if err = b.card(ctx, s, "邀请对方私下提交一次订阅。请选择本次测试使用的额度。", []choice{{"使用我的额度", "personal", recipient}, {"使用本群额度", "group", recipient}}); err != nil {
			return err
		}
		return b.queueGroupCommand(ctx, m.Chat.ID, m.MessageID, m.From.ID)
	}
	value := ""
	prompt := "选择本次测试使用的额度。订阅将在私聊或工作台中填写。"
	if cmd == "/test" {
		input, source, ok, e := b.groupTestInput(ctx, m, strings.TrimSpace(strings.TrimPrefix(text, command[0])))
		if e != nil {
			_, err = b.client.sendCard(ctx, m.Chat.ID, m.ThreadID, "未能读取配置文件。请重试或在私聊提交。", nil)
			return err
		}
		if ok {
			raw, e := json.Marshal(input)
			if e != nil {
				return e
			}
			value = "source_" + nonce()
			if _, e = b.db.ExecContext(ctx, "INSERT INTO tg_group_sources(id,chat,command,source,input,expires) VALUES(?,?,?,?,?,?)", value, m.Chat.ID, m.MessageID, source, string(raw), b.now().Add(15*time.Minute).Unix()); e != nil {
				return e
			}
			prompt = "请选择本次测试使用的额度。识别成功后会自动清理群内源消息。"
		}
	}
	if err = b.card(ctx, s, prompt, []choice{{"使用我的额度", "personal", value}, {"使用本群额度", "group", value}}); err != nil {
		return err
	}
	if value == "" {
		return b.queueGroupCommand(ctx, m.Chat.ID, m.MessageID, m.From.ID)
	}
	return nil
}
func (b *Bot) privateMessage(ctx context.Context, m *Message) error {
	tg := strconv.FormatInt(m.From.ID, 10)
	actor, err := b.ctrl.ResolveTelegram(ctx, tg)
	if err != nil {
		return err
	}
	key, err := b.activeKey(ctx, m.From.ID)
	if err != nil {
		return err
	}
	cmd, args := splitCommand(strings.TrimSpace(m.Text))
	if cmd == "start" && strings.HasPrefix(m.Text, "/") && strings.HasPrefix(args, "invite_") {
		return b.openInvite(ctx, actor, m.From.ID, strings.TrimPrefix(args, "invite_"))
	}
	if strings.HasPrefix(key, "invite_") {
		if !strings.HasPrefix(m.Text, "/") {
			return b.receiveInvite(ctx, m, strings.TrimPrefix(key, "invite_"))
		}
		key = "personal"
	}
	if strings.HasPrefix(m.Text, "/") {
		switch cmd {
		case "start", "new":
			if code, ok := strings.CutPrefix(args, "launch_"); ok {
				launch, err := b.lookupLaunch(ctx, actor, code)
				if err != nil {
					return b.reply(ctx, m.Chat.ID, "入口已过期、已使用或不属于你的账号。请返回原话题重开。")
				}
				s, err := b.loadSession(ctx, actor, m.From.ID, code)
				if err != nil {
					return err
				}
				s.GroupID = launch.GroupID
				s.Launch = code
				p, err := b.ctrl.ContinuationDraft(ctx, actor, code)
				if err == nil {
					if s.DraftID != p.DraftID || s.Revision != p.Revision {
						s.Version++
						s.Pending = ""
						s.restorePreview(p)
						// Controller reuses the saved input by draft and revision.
						s.Input = &control.InputRequest{}
					}
					if err = b.saveSession(ctx, s, true); err != nil {
						return err
					}
					return b.previewCard(ctx, s, p, "")
				}
				if !control.IsCode(err, control.CodeNotFound) {
					return b.replyControlError(ctx, s.ChatID, err)
				}
				if err = b.saveSession(ctx, s, true); err != nil {
					return err
				}
				return b.reply(ctx, s.ChatID, fmt.Sprintf("已进入%s草稿。请在这里发送订阅链接或配置文件。", scopeLabel(s.GroupID)))
			}
			key = "personal"
		}
	}
	s, err := b.loadSession(ctx, actor, m.From.ID, key)
	if err != nil {
		return err
	}
	s.replyTo = m.MessageID
	if key != "personal" && s.Launch == "" {
		return b.reply(ctx, m.Chat.ID, "当前入口已经过期。请在原群话题重新发起，或发送 /start 返回个人工作台。")
	}
	s.Version++
	var actionErr error
	switch {
	case strings.HasPrefix(m.Text, "/") && cmd == "invite":
		actionErr = b.selfInvite(ctx, m, actor)
	case strings.HasPrefix(m.Text, "/") && cmd == "test":
		s.Pending = ""
		switch {
		case args != "":
			actionErr = b.handleInput(ctx, s, args)
		case m.ReplyTo != nil && m.ReplyTo.Document != nil:
			actionErr = b.handleDocument(ctx, s, m.ReplyTo.Document)
		case m.ReplyTo != nil && strings.TrimSpace(m.ReplyTo.Text+m.ReplyTo.Caption) != "":
			actionErr = b.handleInput(ctx, s, strings.TrimSpace(m.ReplyTo.Text+" "+m.ReplyTo.Caption))
		default:
			actionErr = b.reply(ctx, s.ChatID, "发送 /test 订阅链接，或回复节点文本、配置文件并发送 /test。也可以直接把订阅发到这里。")
		}
	case m.Document != nil:
		actionErr = b.handleDocument(ctx, s, m.Document)
	case strings.TrimSpace(m.Text) == "":
		return nil
	case strings.HasPrefix(m.Text, "/"):
		s.Pending = ""
		actionErr = b.handleCommand(ctx, s, m.Text)
	case s.Pending != "":
		pending := s.Pending
		s.Pending = ""
		switch pending {
		case "include", "exclude":
			actionErr = b.handleFilter(ctx, s, pending+" "+m.Text)
		case "save":
			actionErr = b.handleRuleSave(ctx, s, m.Text)
		default:
			actionErr = b.handleInput(ctx, s, m.Text)
		}
	default:
		actionErr = b.handleInput(ctx, s, m.Text)
	}
	return errors.Join(actionErr, b.saveSession(ctx, s, true))
}
func scopeLabel(id string) string {
	if id == "" {
		return "个人"
	}
	return "群共享"
}
func (b *Bot) home(ctx context.Context, s *session) error {
	rows := [][]choice{{{"新建个人测试", "fresh", ""}, {"我的任务", "history", ""}}, {{"常用规则", "rules", ""}}}
	if s.Input != nil || s.DraftID != "" && s.TaskID == "" {
		rows = append(rows, []choice{{"继续当前草稿", "preview", ""}})
	}
	return b.card(ctx, s, "汐音 · 节点测试\n选择操作，或直接发送订阅、节点链接或配置文件。", rows...)
}
func (b *Bot) linkCard(ctx context.Context, s *session, code string) error {
	target, err := b.ctrl.TelegramLinkTarget(ctx, strconv.FormatInt(s.TGID, 10), code)
	if err != nil {
		return b.reply(ctx, s.ChatID, "绑定码无效，请在网页重新发起。")
	}
	return b.card(ctx, s, "确认将当前 Telegram 身份关联到独立账号 "+target+"？", []choice{{"确认此身份", "link", code}})
}
func (b *Bot) tasksCard(ctx context.Context, s *session, offset int) error {
	tasks, err := b.ctrl.ScopedTasks(ctx, s.Actor, s.GroupID)
	if err != nil {
		return b.replyControlError(ctx, s.ChatID, err)
	}
	var rows [][]choice
	if offset < 0 || offset >= len(tasks) {
		offset = 0
	}
	for _, task := range tasks[offset:min(len(tasks), offset+12)] {
		rows = append(rows, []choice{{task.CreatedAt.Local().Format("01/02 15:04") + " · " + task.Title + " · " + stateLabel(task.State), "status", task.TaskID}})
	}
	if nav := listNavigation("history", offset, len(tasks)); len(nav) != 0 {
		rows = append(rows, nav)
	}
	title := scopeLabel(s.GroupID) + "的最近任务"
	if len(rows) == 0 {
		title += "\n发送订阅链接或节点配置，可以开始第一次测试。"
	}
	return b.card(ctx, s, title, rows...)
}
func listNavigation(command string, offset, total int) []choice {
	var nav []choice
	if offset > 0 {
		nav = append(nav, choice{"上一页", command, strconv.Itoa(max(0, offset-12))})
	}
	if offset+12 < total {
		nav = append(nav, choice{"下一页", command, strconv.Itoa(offset + 12)})
	}
	return nav
}
func (b *Bot) stopTask(ctx context.Context, s *session, id string) error {
	id, problem := b.taskArg(s, id)
	if problem != "" {
		return b.reply(ctx, s.ChatID, problem)
	}
	status, err := b.ctrl.Cancel(ctx, s.Actor, id)
	if err != nil {
		return b.replyControlError(ctx, s.ChatID, err)
	}
	return b.reply(ctx, s.ChatID, formatStatus(status))
}
func (b *Bot) LaunchHandler(auth func(*http.Request) (string, bool)) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/telegram/launch/{id}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		actor, ok := auth(r)
		if !ok {
			http.Error(w, "请先登录", 401)
			return
		}
		l, err := b.lookupLaunch(r.Context(), actor, r.PathValue("id"))
		if err != nil {
			http.Error(w, "入口不可用", 403)
			return
		}
		info := map[string]any{"group_id": l.GroupID, "continuation_id": l.ID, "resource": scopeLabel(l.GroupID), "expires_at": time.Unix(l.Expires, 0)}
		if p, err := b.ctrl.ContinuationDraft(r.Context(), actor, l.ID); err == nil {
			info["draft_id"] = p.DraftID
		} else if !control.IsCode(err, control.CodeNotFound) {
			http.Error(w, "草稿暂时不可用", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(info)
	})
	return mux
}
