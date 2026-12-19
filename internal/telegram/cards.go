package telegram

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/model"
)

type button struct {
	Text  string `json:"text"`
	Data  string `json:"callback_data,omitempty"`
	URL   string `json:"url,omitempty"`
	Style string `json:"style,omitempty"`
}

// buttonStyle maps a bot action to Telegram Bot API 9.4+ inline button colour
// styles ("primary" blue, "success" green, "danger" red, "" neutral).
// Colour is reserved strictly for single final confirmation ("confirm", "link")
// and explicit destructive/stop actions; all other controls stay neutral.
func buttonStyle(c choice) string {
	switch c.command {
	case "diag-start", "confirm", "link", "light-run", "fix-drop-unavailable", "fix-reset-params", "inv-dm-confirm", "gs-run", "pick-direct-start":
		return "success"
	case "stop", "group-stop", "group-cancel", "items-none", "items-cat-off", "filter-clear", "rule-delete", "inv-cancel", "inv-dm-abandon", "inv-slot-leave", "launch-discard", "pick-cancel":
		return "danger"
	default:
		return ""
	}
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

// keys persists one callback action per button. Catalog labels are
// translated to the session language; composed labels pass through.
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
			case "status", "pages", "page", "morepages", "pages-all", "live-report", "retest", "retest-backend", "retest-preset", "stop", "share", "home", "help", "settings",
				"checkslave-refresh", "group-checkslave-refresh",
				"inv-page", "inv-pages", "inv-pages-all", "inv-dm-confirm", "inv-dm-abandon", "inv-dm-presets", "inv-dm-set-preset",
				"inv-dm-items", "inv-dm-item-cat", "inv-dm-item-toggle", "inv-dm-filter", "inv-dm-resend", "inv-dm-back",
				"inv-cfg", "inv-back", "inv-cancel", "inv-reissue", "inv-presets", "inv-set-quick", "inv-set-rule",
				"inv-items", "inv-item-cat", "inv-item-toggle", "inv-backends", "inv-toggle-backend", "inv-pick-backend", "inv-pick-page",
				"inv-toggle-target", "inv-toggle-quota", "inv-toggle-pick", "inv-toggle-confirm", "inv-toggle-group-report",
				"inv-slot-keep", "inv-slot-leave",
				"gs-run", "gs-cfg", "gs-back", "gs-presets", "gs-set-quick", "gs-set-rule",
				"gs-backends", "gs-toggle-backend", "gs-pick-backend", "gs-pick-page", "gs-pick-preset", "gs-toggle-multi", "gs-multi-toggle",
				"gs-toggle-quota", "gs-clear-filter", "gs-reset-params", "group-cancel":
				version = 0 // Task, invitation and top-level navigation actions recheck access cleanly across refreshes/binding.
			}
			if item.command == "gs-run" || item.command == "gs-pick-backend" {
				sourceID, _, _ := strings.Cut(item.value, "|")
				if err = tx.QueryRowContext(ctx, "SELECT revision FROM tg_group_sources WHERE id=? AND chat=?", sourceID, s.ChatID).Scan(&version); err != nil {
					return nil, err
				}
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO tg_actions(id,actor,tgid,chat,thread,slot,version,command,value,expires) VALUES(?,?,?,?,?,?,?,?,?,?)`, key, s.Actor, s.TGID, s.ChatID, s.ThreadID, s.Key, version, item.command, item.value, b.now().Add(24*time.Hour).Unix())
			if err != nil {
				return nil, err
			}
			buttons = append(buttons, button{Text: tr(s.lang, item.label), Data: key, Style: buttonStyle(item)})
		}
		keys = append(keys, buttons)
	}
	return keys, tx.Commit()
}

// card renders a card with buttons. While a callback is handled the tapped
// message is replaced in place; otherwise (typed input) a new card is sent.
func (b *Bot) card(ctx context.Context, s *session, text string, rows ...[]choice) error {
	keys, err := b.keys(ctx, s, rows)
	if err != nil {
		return err
	}
	_, err = b.show(ctx, s, tr(s.lang, text), keys)
	return err
}

// show edits s.editCard when set and falls back to a new message when the
// edit is rejected (deleted or too old message). It returns the message ID
// that now carries the card.
func (b *Bot) show(ctx context.Context, s *session, text string, keys keyboard) (int64, error) {
	if s.editCard > 0 {
		if err := b.edit(ctx, s.ChatID, s.editCard, text, keys); err == nil {
			return s.editCard, nil
		}
		s.editCard = 0
	}
	msg, err := b.client.sendCard(ctx, s.ChatID, s.ThreadID, text, keys)
	if err != nil {
		return 0, err
	}
	return msg.MessageID, nil
}

func (b *Bot) edit(ctx context.Context, chat, msg int64, text string, keys keyboard) error {
	if keys == nil {
		keys = keyboard{}
	}
	payload := map[string]any{
		"chat_id": chat, "message_id": msg, "text": truncateHTML(text, 4000),
		"parse_mode":               "HTML",
		"disable_web_page_preview": true,
		"reply_markup":             map[string]any{"inline_keyboard": keys},
	}
	err := b.client.call(ctx, "editMessageText", payload, nil)
	var api *APIError
	if errors.As(err, &api) && api.Code == 400 && strings.Contains(strings.ToLower(api.Description), "message is not modified") {
		return nil
	}
	return err
}

// isDeliveryCard reports whether a message is a progress card owned by the
// delivery loop. Such cards are never repurposed by navigation.
func (b *Bot) isDeliveryCard(ctx context.Context, chat, msg int64) bool {
	var n int
	err := b.db.QueryRowContext(ctx, "SELECT count(*) FROM tg_delivery WHERE chat=? AND card=?", chat, msg).Scan(&n)
	return err != nil || n > 0
}

func (b *Bot) botName(ctx context.Context) (string, error) {
	b.usernameMu.Lock()
	defer b.usernameMu.Unlock()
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

// Reuse one membership lookup while building a single card or authorizing a
// single upload. Further updates and deliveries use a fresh context.
type membershipLookupKey struct{}
type uncachedMembershipKey struct{}

func freshMembership(ctx context.Context) context.Context {
	ctx = context.WithValue(ctx, uncachedMembershipKey{}, true)
	return context.WithValue(ctx, membershipLookupKey{}, membershipLookup{})
}

type membershipLookup struct {
	group, tg string
	lookup    func() (control.GroupMembership, error)
}

func (b *Bot) withMembershipLookup(ctx context.Context, group, tg string) context.Context {
	lookup := sync.OnceValues(func() (control.GroupMembership, error) {
		return b.fetchMembership(ctx, group, tg)
	})
	return context.WithValue(ctx, membershipLookupKey{}, membershipLookup{group: group, tg: tg, lookup: lookup})
}

func (b *Bot) membership(ctx context.Context, group, tg string) (control.GroupMembership, error) {
	if check, ok := ctx.Value(membershipLookupKey{}).(membershipLookup); ok && check.group == group && check.tg == tg {
		return check.lookup()
	}
	return b.fetchMembership(ctx, group, tg)
}

func (b *Bot) fetchMembership(ctx context.Context, group, tg string) (control.GroupMembership, error) {
	id, err := strconv.ParseInt(tg, 10, 64)
	if err != nil {
		return control.GroupMembership{}, err
	}
	key := memberCacheKey{group: group, tg: tg}
	if b.memberCacheTTL > 0 && ctx.Value(uncachedMembershipKey{}) == nil {
		now := b.now()
		b.memberCacheMu.Lock()
		if entry, ok := b.memberCache[key]; ok {
			if now.Before(entry.expires) {
				b.memberCacheMu.Unlock()
				return entry.membership, nil
			}
			delete(b.memberCache, key)
		}
		b.memberCacheMu.Unlock()
	}
	var member struct {
		Status   string `json:"status"`
		IsMember bool   `json:"is_member"`
	}
	err = b.client.call(ctx, "getChatMember", map[string]any{"chat_id": group, "user_id": id}, &member)
	admin := member.Status == "administrator" || member.Status == "creator"
	res := control.GroupMembership{Admin: admin, Member: admin || member.Status == "member" || (member.Status == "restricted" && member.IsMember)}
	if err == nil && res.Member && b.memberCacheTTL > 0 {
		now := b.now()
		b.memberCacheMu.Lock()
		if b.memberCache == nil {
			b.memberCache = map[memberCacheKey]memberCacheEntry{}
		}
		if len(b.memberCache) >= maxMemberCacheEntries {
			for k, e := range b.memberCache {
				if !now.Before(e.expires) {
					delete(b.memberCache, k)
				}
			}
			for len(b.memberCache) >= maxMemberCacheEntries {
				var oldestKey memberCacheKey
				var oldestExp time.Time
				first := true
				for k, e := range b.memberCache {
					if first || e.expires.Before(oldestExp) {
						oldestKey = k
						oldestExp = e.expires
						first = false
					}
				}
				if first {
					break
				}
				delete(b.memberCache, oldestKey)
			}
		}
		b.memberCache[key] = memberCacheEntry{membership: res, expires: now.Add(b.memberCacheTTL)}
		b.memberCacheMu.Unlock()
	}
	return res, err
}

func (b *Bot) groupMessage(ctx context.Context, m *Message) error {
	text := m.Text
	if text == "" {
		text = m.Caption
	}
	command := strings.Fields(text)
	// "@bot" alone invites, "@bot <subscription>" (or a file, or a reply to
	// a message with nodes) tests, any other text gets a usage notice.
	usageOnly := false
	if len(command) >= 1 && strings.HasPrefix(command[0], "@") && isBotUsername(command[0][1:]) {
		rest := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), command[0]))
		switch mentionRoute(m, rest) {
		case "test":
			text = "/test" + strings.TrimSpace(text)
		case "usage":
			usageOnly = true
			text = "/help" + command[0]
		default:
			text = "/invite" + strings.TrimSpace(text)
		}
		command = strings.Fields(text)
	}
	if len(command) == 0 || !strings.HasPrefix(command[0], "/") {
		return nil
	}
	bare, query, target, _ := splitCommandQuery(command[0])
	cmd, at := "/"+bare, target != ""
	switch cmd {
	case "/start", "/new", "/test", "/speed", "/uspeed", "/topo", "/re", "/subinfo", "/traffic", "/checkslave", "/checkslaves", "/bgp", "/help", "/invite":
	default:
		return nil
	}
	reply := m.ReplyTo
	inviteReply := cmd == "/invite" && reply != nil && reply.From != nil && reply.From.ID > 0 &&
		!reply.From.IsBot && reply.SenderChat == nil && reply.ForumTopicCreated == nil
	args := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), command[0]))
	// Only messages clearly addressed to this bot run: a command with
	// @bot, or a reply to one of its own messages. A /test without @bot that
	// replies to a member (koipy's usual pattern) only gets the usage notice.
	if !at && cmd != "/invite" && (m.ReplyTo == nil || m.ReplyTo.From == nil || !m.ReplyTo.From.IsBot) {
		if cmd == "/test" || cmd == "/speed" || cmd == "/uspeed" || cmd == "/topo" {
			return b.bareTestNotice(ctx, m, args)
		}
		return nil
	}
	name, err := b.botName(ctx)
	if err != nil {
		return err
	}
	if at && !strings.EqualFold(target, name) || !at && cmd != "/invite" && !strings.EqualFold(m.ReplyTo.From.Username, name) {
		return nil
	}
	l := b.resolveUserLang(ctx, m.From.ID, m.From.LanguageCode)
	if usageOnly {
		return b.groupUsageNotice(ctx, m, l, name)
	}
	say := func(text string) error {
		_, err := b.client.sendCard(ctx, m.Chat.ID, m.ThreadID, text, nil)
		return err
	}
	tg := strconv.FormatInt(m.From.ID, 10)
	actor, err := b.ctrl.ResolveTelegram(ctx, tg)
	if err != nil {
		return err
	}
	groupID := strconv.FormatInt(m.Chat.ID, 10)
	ctx = b.withMembershipLookup(ctx, groupID, tg)
	g, err := b.ctrl.RequireGroup(ctx, actor, groupID, false)
	if err != nil {
		// Subscriptions in the refused message (or in the replied message a
		// /test points at) are removed right away, like any group source.
		var sensitive []int64
		if m.Document != nil || looksImportable(args) {
			sensitive = append(sensitive, m.MessageID)
		}
		if (cmd == "/test" || cmd == "/speed" || cmd == "/uspeed" || cmd == "/topo" || cmd == "/subinfo" || cmd == "/traffic") && replyImportable(m) {
			sensitive = append(sensitive, m.ReplyTo.MessageID)
		}
		return b.groupOnboardingCard(ctx, m, l, err, sensitive)
	}
	if cmd == "/help" {
		return say(hb(tr(l, "汐音 · 群组")) + "\n" + strings.Join(groupHelpLines(l, name), "\n"))
	}
	if cmd == "/bgp" {
		return b.handleBGP(ctx, m, actor, groupID, query, args, l)
	}
	if cmd == "/subinfo" || cmd == "/traffic" {
		return b.handleGroupSubInfo(ctx, m, actor, groupID, args, l)
	}
	if cmd == "/checkslave" || cmd == "/checkslaves" {
		return b.handleGroupCheckSlave(ctx, m, actor, groupID, query, args, l)
	}
	if cmd == "/re" {
		return b.handleGroupQuickRetest(ctx, m, actor, groupID, query, args, l)
	}
	if cmd == "/invite" {
		_, _, _, inviteArgs := splitCommandQuery(text)
		return b.startGroupInvite(ctx, m, actor, g, l, inviteReply, inviteArgs)
	}
	if cmd == "/start" || cmd == "/new" {
		return b.startGroupInvite(ctx, m, actor, g, l, false, "")
	}
	staged, source, hasInput, e := b.groupTestInputWithPreset(ctx, m, actor, query, args, shortcutPresetFor(bare), l)
	if e != nil {
		if m.Document != nil || looksImportable(args) {
			if delErr := b.queueSensitiveDelete(ctx, m.Chat.ID, m.MessageID, m.From.ID); delErr != nil {
				return delErr
			}
		}
		if replyImportable(m) {
			if delErr := b.queueSensitiveDelete(ctx, m.Chat.ID, m.ReplyTo.MessageID, sourceAuthor(m, m.ReplyTo.MessageID)); delErr != nil {
				return delErr
			}
		}
		var argErr *testArgsError
		if errors.As(e, &argErr) {
			return say(groupLaunchError(l, argErr))
		}
		return say(tr(l, "❌ 无法读取配置文件，请重试或私聊发送"))
	}
	if !hasInput {
		seed := groupInviteSeed{
			Overrides: staged.Overrides,
			Preset:    staged.Preset,
			Notes:     staged.Notes,
		}
		replyMember := reply != nil && reply.From != nil && reply.From.ID > 0 &&
			!reply.From.IsBot && reply.SenderChat == nil && reply.ForumTopicCreated == nil
		return b.startGroupInviteWithSeed(ctx, m, actor, g, l, replyMember, args, seed)
	}
	// Input carries a subscription or config: immediately queue sensitive
	// deletion (warn=1) before checking backends or sending the confirmation card.
	if err = b.queueGroupInputDelete(ctx, m, source, args); err != nil {
		return err
	}
	staged.DeletedQueued = true
	personalOK := b.hasPersonalOnlineBackend(ctx, actor)
	state := b.groupBackendState(ctx, actor, groupID)
	groupOK := state == control.CatalogBackendsOK
	if !groupOK && !personalOK {
		return b.replyNoBackend(ctx, m, actor, groupID, state, l)
	}
	return b.handleGroupTestWithInput(ctx, m, actor, groupID, source, staged, groupOK, personalOK, l)
}

// cardMessage is card that also returns the message now carrying the card.
func (b *Bot) cardMessage(ctx context.Context, s *session, text string, rows ...[]choice) (int64, error) {
	keys, err := b.keys(ctx, s, rows)
	if err != nil {
		return 0, err
	}
	return b.show(ctx, s, tr(s.lang, text), keys)
}

// replySource returns the replied message when it can carry nodes: a user
// message with a file or text. Replies to bot messages are not node sources.
func replySource(m *Message) (*Document, string) {
	r := m.ReplyTo
	if r == nil || r.From != nil && r.From.IsBot {
		return nil, ""
	}
	if r.Document != nil {
		return r.Document, ""
	}
	return nil, strings.TrimSpace(strings.TrimSpace(r.Text) + " " + strings.TrimSpace(r.Caption))
}

// handleTestCommand runs a private /test: koipy style positional and query
// arguments (parseTestArgs) choose the input, filters, backends and
// parameters, then the test starts directly.
func (b *Bot) handleTestCommand(ctx context.Context, s *session, m *Message, query, args string) error {
	return b.handleTestCommandWithPreset(ctx, s, m, query, args, "test", "")
}

func (b *Bot) handleTestCommandWithPreset(ctx context.Context, s *session, m *Message, query, args, cmd, defaultPreset string) error {
	if ok, err := b.requireUser(ctx, s); !ok || err != nil {
		return err
	}
	replyDoc, replyText := replySource(m)
	source := sourceNone
	switch {
	case m.Document != nil:
		source = sourceFile
	case replyDoc != nil || replyText != "":
		source = sourceReply
	}
	parsed, err := parseTestArgs(s.lang, query, args, source, b.presetMatcher(ctx, s.Actor, s.GroupID))
	if err != nil {
		return b.reply(ctx, s.ChatID, esc(err.Error()))
	}
	if parsed.Launch.Preset == "" && defaultPreset != "" {
		parsed.Launch.Preset = defaultPreset
	}
	switch {
	case m.Document != nil:
		b.sendTyping(s.ChatID, s.ThreadID, "typing")
		return b.handleDirectDocument(ctx, s, m.Document, parsed.Launch)
	case parsed.Input != "":
		b.sendTyping(s.ChatID, s.ThreadID, "typing")
		return b.handleDirectInput(ctx, s, parsed.Input, parsed.Launch)
	case replyDoc != nil:
		b.sendTyping(s.ChatID, s.ThreadID, "typing")
		return b.handleDirectDocument(ctx, s, replyDoc, parsed.Launch)
	case replyText != "":
		b.sendTyping(s.ChatID, s.ThreadID, "typing")
		return b.handleDirectInput(ctx, s, replyText, parsed.Launch)
	}
	if defaultPreset != "" {
		return b.card(ctx, s, shortcutUsageText(s.lang, cmd), []choice{{lblHelp, "help", ""}, homeChoice()})
	}
	return b.testUsageCard(ctx, s)
}

// testUsageCard answers a bare /test with the short form of the help
// "start a test" section.
func (b *Bot) testUsageCard(ctx context.Context, s *session) error {
	return b.card(ctx, s, testUsageText(s.lang), []choice{{lblHelp, "help", ""}, homeChoice()})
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
	rawText := m.Text
	if rawText == "" {
		rawText = m.Caption
	}
	cmd, args := splitCommand(strings.TrimSpace(rawText))
	if cmd == "start" && strings.HasPrefix(rawText, "/") && strings.HasPrefix(args, "invite_") {
		return b.openInvite(ctx, actor, m.From.ID, strings.TrimPrefix(args, "invite_"), m.From)
	}
	if strings.HasPrefix(key, "invite_") {
		if !strings.HasPrefix(rawText, "/") || m.Document != nil && cmd == "filter" {
			return b.receiveInvite(ctx, m, strings.TrimPrefix(key, "invite_"))
		}
		invID, _ := invitePayloadParts(strings.TrimPrefix(key, "invite_"))
		if cmd != "cancel" && b.inviteSlotLive(ctx, m.From.ID, invID) {
			// Another command would silently drop the invitation: ask first.
			return b.inviteSlotConfirm(ctx, actor, m, key, invID, cmd)
		}
		released, _, releaseErr := b.releaseInvite(ctx, invID, m.From.ID)
		if releaseErr != nil {
			return b.reply(ctx, m.Chat.ID, tr(b.langOf(ctx, m.From.ID), "⌛ 邀请状态已变更，未能确认退出。请重试 /cancel。"))
		}
		if cmd == "cancel" {
			if released.State == inviteStatePendingConfirm {
				return b.reply(ctx, m.Chat.ID, tr(b.langOf(ctx, m.From.ID), "📤 已提交给发起人确认"))
			}
			if released.State == inviteStateSubmitted {
				return b.reply(ctx, m.Chat.ID, tr(b.langOf(ctx, m.From.ID), "⌛ 邀请已提交并进入测试"))
			}
			return b.reply(ctx, m.Chat.ID, tr(b.langOf(ctx, m.From.ID), "👋 已退出本次邀请，未提交任何测试。"))
		}
		key = "personal"
	}
	if strings.HasPrefix(rawText, "/") {
		switch cmd {
		case "start", "new":
			if code, ok := strings.CutPrefix(args, "launch_"); ok {
				launch, err := b.lookupLaunch(ctx, actor, code)
				if err != nil {
					return b.reply(ctx, m.Chat.ID, "⌛ 入口已过期、已使用或不属于你，请回原话题重新发起")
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
					// Save the launch session (with its group scope) first so the
					// error card buttons act on it, not on an empty session.
					if saveErr := b.saveSession(ctx, s, true); saveErr != nil {
						return saveErr
					}
					return b.sessionErrorCard(ctx, s, err)
				}
				if err = b.saveSession(ctx, s, true); err != nil {
					return err
				}
				return b.launchDraftCard(ctx, s, launch)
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
		return b.reply(ctx, m.Chat.ID, "⌛ 入口已过期，请回原话题重新发起，或发送 /start")
	}
	if strings.HasPrefix(rawText, "/") && cmd == "bgp" {
		_, query, target, _ := splitCommandQuery(rawText)
		if target != "" {
			name, err := b.botName(ctx)
			if err != nil || !strings.EqualFold(name, target) {
				return err
			}
		}
		if ok, err := b.requireUser(ctx, s); !ok || err != nil {
			return err
		}
		return b.handleBGP(ctx, m, actor, s.GroupID, query, args, s.lang)
	}
	// Friendly guidance for stray conversational DM text without resetting the
	// session or bumping s.Version (so any open draft/config cards stay usable).
	if m.Document == nil && s.Pending == "" && !strings.HasPrefix(rawText, "/") && looksLikeChitchat(rawText) {
		return b.chitchatCard(ctx, s)
	}
	s.Version++
	var actionErr error
	switch {
	case strings.HasPrefix(rawText, "/") && cmd == "invite":
		actionErr = b.selfInvite(ctx, s, args)
		if args != "" {
			return actionErr
		}
	case strings.HasPrefix(rawText, "/") && (cmd == "test" || cmd == "speed" || cmd == "uspeed" || cmd == "topo"):
		s.Pending = ""
		_, query, _, _ := splitCommandQuery(rawText)
		actionErr = b.handleTestCommandWithPreset(ctx, s, m, query, args, cmd, shortcutPresetFor(cmd))
	case strings.HasPrefix(rawText, "/") && (cmd == "subinfo" || cmd == "traffic"):
		s.Pending = ""
		actionErr = b.handleSubInfoCommand(ctx, s, m, args)
	case strings.HasPrefix(rawText, "/") && (cmd == "checkslave" || cmd == "checkslaves"):
		s.Pending = ""
		_, query, _, _ := splitCommandQuery(rawText)
		actionErr = b.handleCheckSlaveCommand(ctx, s, query, args)
	case strings.HasPrefix(rawText, "/") && cmd == "re":
		s.Pending = ""
		_, query, _, _ := splitCommandQuery(rawText)
		actionErr = b.handleQuickRetestCommand(ctx, s, query, args)
	case strings.HasPrefix(rawText, "/") && cmd == "preview":
		s.Pending = ""
		s.ConfirmMode = false
		switch {
		case m.Document != nil:
			actionErr = b.handleDocument(ctx, s, m.Document)
		case args != "":
			actionErr = b.handleInput(ctx, s, args)
		case m.ReplyTo != nil && m.ReplyTo.Document != nil:
			actionErr = b.handleDocument(ctx, s, m.ReplyTo.Document)
		case m.ReplyTo != nil && strings.TrimSpace(m.ReplyTo.Text+m.ReplyTo.Caption) != "":
			actionErr = b.handleInput(ctx, s, strings.TrimSpace(m.ReplyTo.Text+" "+m.ReplyTo.Caption))
		default:
			if ok, err := b.requireUser(ctx, s); !ok || err != nil {
				actionErr = err
			} else {
				actionErr = b.previewAndReply(ctx, s)
			}
		}
	case m.Document != nil:
		b.sendTyping(s.ChatID, s.ThreadID, "typing")
		var launch testLaunch
		if capPreset, _ := parsePresetAndInput(m.Caption); capPreset != "" {
			launch.Preset = capPreset
		}
		actionErr = b.handleDirectDocument(ctx, s, m.Document, launch)
	case strings.TrimSpace(rawText) == "":
		return nil
	case strings.HasPrefix(rawText, "/"):
		s.Pending = ""
		actionErr = b.handleCommand(ctx, s, rawText)
	case s.Pending != "":
		pending := s.Pending
		s.Pending = ""
		switch pending {
		case "include", "exclude":
			actionErr = b.handleFilter(ctx, s, pending+" "+rawText)
		case "include-regex":
			actionErr = b.handleFilter(ctx, s, "include_regex "+rawText)
		case "exclude-regex":
			actionErr = b.handleFilter(ctx, s, "exclude_regex "+rawText)
		case "save":
			actionErr = b.handleRuleSave(ctx, s, rawText)
		case "style-title":
			actionErr = b.handleStyle(ctx, s, "title "+rawText)
		case "style-brand":
			actionErr = b.handleStyle(ctx, s, "brand "+rawText)
		case "style-footer":
			actionErr = b.handleStyle(ctx, s, "footer "+rawText)
		default:
			b.sendTyping(s.ChatID, s.ThreadID, "typing")
			actionErr = b.handleDirectRawInput(ctx, s, rawText)
		}
	default:
		b.sendTyping(s.ChatID, s.ThreadID, "typing")
		actionErr = b.handleDirectRawInput(ctx, s, rawText)
	}
	return errors.Join(actionErr, b.saveSession(ctx, s, true))
}

type accessInfo struct {
	TGID       string
	Actor      string
	Role       string
	Username   string
	Registered bool
	Authorized bool
}

func (b *Bot) inspectAccess(ctx context.Context, s *session) (accessInfo, error) {
	tgID := strconv.FormatInt(s.TGID, 10)
	info := accessInfo{
		TGID:  tgID,
		Actor: s.Actor,
	}
	if info.Actor == "" {
		if resolved, err := b.ctrl.ResolveTelegram(ctx, tgID); err == nil {
			info.Actor = resolved
		}
	}
	role, err := b.ctrl.Role(ctx, info.Actor)
	if err != nil {
		if control.IsCode(err, control.CodeUnauthorized) {
			return info, nil
		}
		return info, err
	}
	info.Registered = true
	info.Role = role
	if acc, accErr := b.ctrl.Account(ctx, info.Actor); accErr == nil {
		info.Username = acc.Username
	}
	if role == control.RoleAdmin {
		info.Authorized = true
		return info, nil
	}
	if _, bErr := b.ctrl.ScopedBackends(ctx, info.Actor, s.GroupID); bErr == nil {
		info.Authorized = true
	} else if !control.IsCode(bErr, control.CodeForbidden) {
		return info, bErr
	}
	return info, nil
}

func (b *Bot) onboardingCard(ctx context.Context, s *session, info accessInfo) error {
	l := s.lang
	rows := [][]choice{
		{{lblRefreshState, "home", ""}, {lblHelp, "help", ""}},
	}
	keys, err := b.keys(ctx, s, rows)
	if err != nil {
		return err
	}
	if app, ok := b.appButton(ctx, l, lblAppOpen, ""); ok {
		keys = append(keys, []button{app})
	}
	_, err = b.show(ctx, s, formatOnboarding(l, info), keys)
	return err
}

func (b *Bot) helpCard(ctx context.Context, s *session) error {
	l := s.lang
	rows := [][]choice{
		{{lblTasks, "history", ""}, {lblSettings, "settings", ""}},
		navRow(homeChoice()),
	}
	if s.GroupID == "" {
		if info, err := b.inspectAccess(ctx, s); err == nil && !info.Authorized {
			rows = [][]choice{{{lblRefreshState, "home", ""}}}
		}
	}
	return b.card(ctx, s, helpText(l), rows...)
}

func (b *Bot) whoamiCard(ctx context.Context, s *session) error {
	info, err := b.inspectAccess(ctx, s)
	if err != nil {
		return b.replySessionControlError(ctx, s, err)
	}
	var rows [][]choice
	if info.Authorized {
		rows = [][]choice{{{lblAccount, "usage", ""}, homeChoice()}}
	} else {
		rows = [][]choice{{{lblRefreshState, "home", ""}, {lblHelp, "help", ""}}}
	}
	return b.card(ctx, s, formatWhoami(s.lang, info), rows...)
}

func (b *Bot) chitchatCard(ctx context.Context, s *session) error {
	if s.GroupID == "" {
		if info, err := b.inspectAccess(ctx, s); err == nil && !info.Authorized {
			return b.onboardingCard(ctx, s, info)
		}
	}
	l := s.lang
	var rows [][]choice
	if (s.Input != nil || s.DraftID != "") && s.TaskID == "" {
		rows = append(rows, []choice{{lblDraft, "preview", ""}})
	}
	rows = append(rows, []choice{{lblHelp, "help", ""}, {lblSettings, "settings", ""}}, navRow(homeChoice()))
	text := hb(tr(l, "🌊 汐音")) + "\n" +
		tr(l, "请直接发送订阅链接、分享链接或 Clash/Mihomo YAML 配置文件开始测试。") + "\n" +
		trf(l, "也可以点击下方快捷入口，或发送 %s 查看全部命令。", hcode("/help"))
	return b.card(ctx, s, text, rows...)
}

// scopeLabel is the resource name exposed to the Mini App launch API.
func scopeLabel(id string) string {
	if id == "" {
		return "个人"
	}
	return "群共享"
}

func (b *Bot) home(ctx context.Context, s *session) error {
	l := s.lang
	var info accessInfo
	if s.GroupID == "" {
		var err error
		info, err = b.inspectAccess(ctx, s)
		if err != nil {
			return b.sessionErrorCard(ctx, s, err)
		}
		if !info.Authorized {
			return b.onboardingCard(ctx, s, info)
		}
	}
	rows := [][]choice{
		{{lblTasks, "history", ""}, {lblSettings, "settings", ""}},
		{{lblAccount, "usage", ""}, {lblHelp, "help", ""}},
	}
	cat, catErr := b.ctrl.LightCatalog(ctx, s.Actor, s.GroupID, nil)
	text := formatHomeDashboard(l, info, cat, catErr == nil)
	if (s.Input != nil || s.DraftID != "") && s.TaskID == "" {
		rows = append([][]choice{{{lblDraft, "preview", ""}}}, rows...)
		text += "\n" + trf(l, "有未提交的草稿。继续可复用输入，发送 %s 将清除草稿。", hcode("/cancel"))
	}
	keys, err := b.keys(ctx, s, rows)
	if err != nil {
		return err
	}
	if app, ok := b.appButton(ctx, l, lblAppOpen, ""); ok {
		keys = append(keys, []button{app})
	}
	_, err = b.show(ctx, s, text, keys)
	return err
}
func (b *Bot) linkCard(ctx context.Context, s *session, code string) error {
	tgID := strconv.FormatInt(s.TGID, 10)
	if actor, err := b.ctrl.ResolveTelegram(ctx, tgID); err == nil {
		if acc, err := b.ctrl.Account(ctx, actor); err == nil && acc.TelegramID == tgID {
			if acc.Username != "" {
				return b.reply(ctx, s.ChatID, trf(s.lang, "🔗 当前 Telegram 账号已绑定网页账号 %s，请先在网页端解绑后再试", hcode(acc.Username)))
			}
			return b.reply(ctx, s.ChatID, tr(s.lang, "🔗 当前 Telegram 账号已绑定其他网页账号，请先解绑后再试"))
		}
	}
	code = strings.TrimSpace(code)
	if code == "" {
		return b.reply(ctx, s.ChatID, trf(s.lang, "请在网页端账号设置生成绑定码后发送 %s", hcode(tr(s.lang, "/link 绑定码"))))
	}
	target, err := b.ctrl.TelegramLinkTarget(ctx, tgID, code)
	if err != nil {
		return b.sessionErrorCard(ctx, s, err)
	}
	return b.card(ctx, s, hb(tr(s.lang, "🔗 关联账号"))+"\n"+trf(s.lang, "将当前 Telegram 身份关联到 %s？", hcode(target)), []choice{{lblConfirmLink, "link", code}})
}
func (b *Bot) tasksCard(ctx context.Context, s *session, offset int) error {
	tasks, err := b.ctrl.ScopedTasks(ctx, s.Actor, s.GroupID)
	if err != nil {
		return b.replySessionControlError(ctx, s, err)
	}
	l := s.lang
	if len(tasks) == 0 {
		text := hb(tr(l, lblTasks)) + "\n" + tr(l, "暂无任务，发送订阅即可开始。")
		return b.card(ctx, s, text, []choice{homeChoice(), {lblHelp, "help", ""}})
	}
	var rows [][]choice
	if offset < 0 || offset >= len(tasks) {
		offset = 0
	}
	for _, task := range tasks[offset:min(len(tasks), offset+tasksPerPage)] {
		if task.SourceLabel == "" && (strings.TrimSpace(task.Title) == "" || slices.Contains(controlTaskTitles, strings.TrimSpace(task.Title))) {
			// The list omits the source; only fetch status when the title is
			// generic so uploaded filenames or rule names still appear.
			if st, sErr := b.ctrl.Status(ctx, s.Actor, task.TaskID); sErr == nil {
				task.SourceLabel = st.SourceLabel
			}
		}
		rows = append(rows, []choice{{taskListLabel(l, task), "status", task.TaskID}})
	}
	if nav := listNavigation("history", offset, tasksPerPage, len(tasks)); len(nav) != 0 {
		rows = append(rows, nav)
	}
	pages := (len(tasks) + tasksPerPage - 1) / tasksPerPage
	head := tr(l, lblTasks)
	if s.GroupID != "" {
		head = tr(l, "📋 群任务")
	}
	text := hb(head+" · "+trf(l, "第 %d/%d 页", offset/tasksPerPage+1, pages)) + "\n" + trf(l, "共 %d 个任务，点选查看详情与报告。", len(tasks))
	rows = append(rows, navRow(homeChoice()))
	return b.card(ctx, s, text, rows...)
}

// tasksPerPage is the number of tasks on one /tasks page.
const tasksPerPage = 8

// taskListLabel is one task list button: state, time, a distinguishable
// title (the source label when known) and the node count. Long titles are
// cut so the state and time always stay visible.
func taskListLabel(l lang, task model.TaskStatus) string {
	title := strings.TrimSpace(task.SourceLabel)
	if title == "" {
		title = tr(l, strings.TrimSpace(task.Title))
	}
	if title == "" {
		title = tr(l, "节点测试")
	}
	head := stateIcon(task.State) + " " + task.CreatedAt.Local().Format("01/02 15:04")
	tail := ""
	if task.State == model.TaskPending && task.QueuePosition > 0 {
		tail = " · " + trf(l, "排队#%d", task.QueuePosition)
	} else if n := task.Progress.NodesTotal; n > 0 {
		tail = " · " + trf(l, "%d节点", n)
	}
	budget := 32 - len([]rune(head)) - len([]rune(tail)) - 3
	return head + " · " + truncateRunes(title, max(6, budget)) + tail
}

func listNavigation(command string, offset, pageSize, total int) []choice {
	if pageSize <= 0 {
		pageSize = tasksPerPage
	}
	var nav []choice
	if offset > 0 {
		nav = append(nav, choice{lblPrevPage, command, strconv.Itoa(max(0, offset-pageSize))})
	}
	if offset+pageSize < total {
		nav = append(nav, choice{lblNextPage, command, strconv.Itoa(offset + pageSize)})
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
		return b.sessionErrorCard(ctx, s, err)
	}
	return b.reply(ctx, s.ChatID, formatStatus(s.lang, status))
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
