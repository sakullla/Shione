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

type stagedGroupInput struct {
	Input     control.InputRequest `json:"input"`
	Preset    string               `json:"preset,omitempty"`
	Overrides testOverrides        `json:"overrides,omitempty"`
	// Notes are shown on the scope card only; they are not stored.
	Notes []string `json:"-"`
}

func (s stagedGroupInput) launch() testLaunch {
	return testLaunch{Preset: s.Preset, Overrides: s.Overrides}
}

// testArgsError is an invalid /test argument (bad regular expression, sort
// or number). Its text is user-facing and unescaped.
type testArgsError struct{ msg string }

func (e *testArgsError) Error() string { return e.msg }

func decodeStagedGroupInput(raw string) (stagedGroupInput, error) {
	var staged stagedGroupInput
	if err := json.Unmarshal([]byte(raw), &staged); err == nil && (staged.Input.Value != "" || staged.Input.Kind != "" || staged.Preset != "") {
		return staged, nil
	}
	var legacy control.InputRequest
	if err := json.Unmarshal([]byte(raw), &legacy); err != nil {
		return stagedGroupInput{}, err
	}
	return stagedGroupInput{Input: legacy}, nil
}

// Capture an explicitly submitted group input while the initiator chooses its scope.
// The private payload expires and is removed once the controller owns the task or draft.
func (b *Bot) groupTestInput(ctx context.Context, m *Message, actor, query, args string, l lang) (stagedGroupInput, int64, bool, error) {
	replyDoc, replyText := replySource(m)
	kind := sourceNone
	switch {
	case m.Document != nil:
		kind = sourceFile
	case replyDoc != nil || replyText != "":
		kind = sourceReply
	}
	// Rules of either quota scope may be named; the chosen scope resolves
	// the name again when the test starts.
	personal := b.presetMatcher(ctx, actor, "")
	group := b.presetMatcher(ctx, actor, strconv.FormatInt(m.Chat.ID, 10))
	parsed, err := parseTestArgs(l, query, args, kind, func(token string) bool { return personal(token) || group(token) })
	if err != nil {
		return stagedGroupInput{}, 0, false, &testArgsError{msg: err.Error()}
	}
	preset, rest := parsed.Launch.Preset, parsed.Input
	source := m
	if rest == "" && m.Document == nil {
		if m.ReplyTo == nil || m.ReplyTo.From != nil && m.ReplyTo.From.IsBot {
			// No input: the caller falls back to the choose-quota flow, where
			// these choices do not apply; it tells the user so.
			return stagedGroupInput{Preset: preset, Overrides: parsed.Launch.Overrides}, 0, false, nil
		}
		source = m.ReplyTo
		rest = replyText
	}
	staged := stagedGroupInput{Preset: preset, Overrides: parsed.Launch.Overrides, Notes: parsed.Launch.Notes}
	if source.Document != nil {
		doc := source.Document
		if doc.FileSize > 16<<20 {
			return stagedGroupInput{}, 0, false, errors.New("配置文件超过 16 MiB")
		}
		file, err := b.client.GetFile(ctx, doc.FileID)
		if err != nil {
			return stagedGroupInput{}, 0, false, err
		}
		buf, err := b.client.DownloadFile(ctx, file.FilePath)
		if err != nil {
			return stagedGroupInput{}, 0, false, err
		}
		staged.Input = control.InputRequest{Value: string(buf), FileName: doc.FileName}
		return staged, source.MessageID, true, nil
	}
	input, ok := DetectInput(rest)
	staged.Input = input
	return staged, source.MessageID, ok, nil
}

// claimGroupSource reads a staged input that has not expired and pushes its
// expiry forward in the same statement, so expireGroupSources cannot take the
// row (and turn the card that becomes the progress card into "expired")
// while the launch is being submitted. The row is still removed by the
// launch's cleanup; if the launch stops halfway it expires later as usual.
func (b *Bot) claimGroupSource(ctx context.Context, chat int64, id string) (raw string, command, source int64, err error) {
	err = b.db.QueryRowContext(ctx, "UPDATE tg_group_sources SET expires=max(expires,?) WHERE id=? AND chat=? AND expires>? RETURNING input,command,source",
		b.now().Add(groupSourceClaim).Unix(), id, chat, b.now().Unix()).Scan(&raw, &command, &source)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, 0, nil
	}
	return raw, command, source, err
}

// groupSourceClaim is how long a claimed staged input stays out of reach of
// the expiry sweep while its launch runs.
const groupSourceClaim = 5 * time.Minute

func (b *Bot) acceptGroupSource(ctx context.Context, l launch, id string, lg lang) error {
	raw, command, source, err := b.claimGroupSource(ctx, l.Chat, id)
	if err != nil {
		return err
	}
	cleanupSource := func() error {
		tx, err := b.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		for _, msg := range []int64{command, source} {
			if msg > 0 {
				if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO tg_source_deletes(chat,message,submitter) VALUES(?,?,?)", l.Chat, msg, l.TGID); err != nil {
					return err
				}
			}
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM tg_group_sources WHERE id=?", id); err != nil {
			return err
		}
		return tx.Commit()
	}

	p, e := b.ctrl.ContinuationDraft(ctx, l.Actor, l.ID)
	if e != nil && !control.IsCode(e, control.CodeNotFound) {
		return e
	}
	if e == nil && (p.Filtered > 0 || p.Valid > 0) {
		if err = cleanupSource(); err != nil {
			return err
		}
		nodes := p.Filtered
		hint := ""
		if nodes == 0 {
			nodes = p.Valid
			hint = trf(lg, "⚠️ 识别到 %d 个有效节点，但均被当前筛选排除\n请调整或清除筛选条件。", p.Valid)
		}
		return b.editGroupConfirmLink(ctx, l, lg, nodes, hint)
	}
	if raw == "" {
		return b.closeGroupCard(ctx, l.Chat, l.Card, b.expiredSourceText(ctx, lg))
	}
	staged, err := decodeStagedGroupInput(raw)
	if err != nil {
		return errors.Join(cleanupSource(), err)
	}
	req, cat, notes, err := b.buildDirectRequest(ctx, l.Actor, l.GroupID, staged.Input, staged.launch(), lg)
	if err != nil {
		cleanErr := cleanupSource()
		var reqErr *control.RequestError
		msgText := esc(err.Error())
		if errors.As(err, &reqErr) {
			msgText = localizeControlError(lg, reqErr)
		}
		return errors.Join(cleanErr, b.edit(ctx, l.Chat, l.Card, msgText, nil))
	}
	req.ContinuationID = l.ID

	b.deliveryMu.Lock()
	status, submitErr := b.ctrl.Submit(ctx, l.Actor, req)
	if submitErr == nil {
		cleanErr := cleanupSource()
		if l.GroupID != "" || b.hasGroupPersonalDelivery(ctx, status.TaskID) {
			kind := "group"
			if l.GroupID == "" {
				kind = "group_personal"
			}
			d := delivery{Task: status.TaskID, Actor: l.Actor, TG: l.TGID, Chat: l.Chat, Thread: l.Thread, Card: l.Card, Kind: kind}
			_ = b.setCardNotes(ctx, d, notes)
			if summary, sumErr := b.ctrl.Summary(ctx, l.Actor, status.TaskID); sumErr == nil {
				body := withNotes(groupSummary(lg, summary.State, summary.Nodes, summary.Successful, summary.Failed, summary.Progress, b.now()), notes)
				keys, keyErr := b.groupTaskKeys(ctx, d, summary.State.Terminal())
				if keyErr == nil && b.edit(ctx, l.Chat, l.Card, body, keys) == nil {
					_ = b.setCard(ctx, d, l.Card, body)
				}
			}
			b.deliveryMu.Unlock()
			return cleanErr
		}
		// Personal quota selected inside a group: bind private progress card and
		// keep the group topic free of node details or personal results.
		cardSess := &session{Actor: l.Actor, TGID: l.TGID, ChatID: l.TGID, Key: "personal", lang: b.langOf(ctx, l.TGID), TaskID: status.TaskID}
		_ = b.bindPrivateProgressCard(ctx, cardSess, status)
		b.deliveryMu.Unlock()
		var keys keyboard
		if name, nameErr := b.botName(ctx); nameErr == nil {
			keys = keyboard{{{Text: tr(lg, lblDMOpen), URL: "https://t.me/" + name}}}
		}
		editErr := b.edit(ctx, l.Chat, l.Card, withNotes(hb(tr(lg, "✅ 已用个人额度开始测试"))+"\n"+tr(lg, "进度与报告在私聊查看"), notes), keys)
		return errors.Join(cleanErr, editErr)
	}
	b.deliveryMu.Unlock()

	// A saved rule whose backends exceed the limit or include one the user
	// may not use is refused, never trimmed or swapped for defaults.
	if req.RuleID != "" && len(req.Backends) == 0 {
		if text, ok := ruleBackendErrorText(lg, submitErr); ok {
			cleanErr := cleanupSource()
			return errors.Join(cleanErr, b.edit(ctx, l.Chat, l.Card, text, nil))
		}
	}

	var reqErr *control.RequestError
	if errors.As(submitErr, &reqErr) {
		if diag, ok := reqErr.Details.(control.DirectLaunchDiagnostics); ok && diag.Valid == 0 && diag.Filtered == 0 {
			cleanErr := cleanupSource()
			editErr := b.edit(ctx, l.Chat, l.Card, formatInputFailure(lg, previewFromDiagnostics(diag), nil), nil)
			return errors.Join(cleanErr, editErr)
		}
	}

	// Fixable blocking condition (quota, restriction, unavailable items, filter,
	// or parameter ceiling): fall back to a preview draft bound to this
	// continuation so the initiator can adjust in DM and raw source messages are
	// still removed from the group chat.
	previewParams := req.Params
	if isParamLimitError(submitErr) {
		previewParams = nil
	}
	// A rule launch leaves req.Backends empty so the server expands the rule;
	// the preview has no rule binding, so pass the rule's own backends or it
	// would fall back to the default backends.
	previewBackends := req.Backends
	if req.RuleID != "" && len(previewBackends) == 0 {
		previewBackends = ruleBackends(cat, req.RuleID)
	}
	p, err = b.ctrl.Preview(ctx, l.Actor, control.PreviewRequest{
		GroupID:        l.GroupID,
		Input:          staged.Input,
		Filter:         req.Filter,
		Items:          req.Items,
		Backends:       previewBackends,
		Params:         previewParams,
		ContinuationID: l.ID,
	})
	if err != nil && previewParams != nil && isParamLimitError(err) {
		p, err = b.ctrl.Preview(ctx, l.Actor, control.PreviewRequest{
			GroupID:        l.GroupID,
			Input:          staged.Input,
			Filter:         req.Filter,
			Items:          req.Items,
			Backends:       previewBackends,
			Params:         nil,
			ContinuationID: l.ID,
		})
	}
	if err != nil || p.Valid == 0 {
		cleanErr := cleanupSource()
		editErr := b.edit(ctx, l.Chat, l.Card, formatInputFailure(lg, p, err), nil)
		return errors.Join(cleanErr, editErr)
	}
	if err = cleanupSource(); err != nil {
		return err
	}
	nodes := p.Filtered
	hint := withNotes(b.directBlockHint(lg, submitErr), notes)
	if nodes == 0 {
		nodes = p.Valid
		if hint == "" {
			hint = trf(lg, "⚠️ 识别到 %d 个有效节点，但均被当前筛选排除\n请调整或清除筛选条件。", p.Valid)
		}
	}
	return b.editGroupConfirmLink(ctx, l, lg, nodes, hint)
}

// withNotes appends adjustment notes (already localized) to a card text.
func withNotes(text string, notes []string) string {
	if len(notes) == 0 {
		return text
	}
	if text == "" {
		return strings.Join(notes, "\n")
	}
	return text + "\n" + strings.Join(notes, "\n")
}

func (b *Bot) discardGroupSource(ctx context.Context, chat int64, id string, submitter int64) error {
	_, err := b.takeGroupSource(ctx, chat, id, submitter, false)
	return err
}

func isParamLimitError(err error) bool {
	var re *control.RequestError
	if !errors.As(err, &re) {
		return false
	}
	switch re.Details.(type) {
	case control.ConcurrencyLimitExceeded, control.SpeedLimitExceeded:
		return true
	}
	return false
}

func (b *Bot) editGroupConfirmLink(ctx context.Context, l launch, lg lang, nodes int, hint string) error {
	name, err := b.botName(ctx)
	if err != nil {
		return err
	}
	key := keyboard{{{Text: tr(lg, lblDMConfirm), URL: "https://t.me/" + name + "?start=launch_" + l.ID, Style: "primary"}}}
	if b.cfg.MiniAppName != "" {
		key = append(key, []button{{Text: tr(lg, lblAppContinue), URL: miniAppURL(name, b.cfg.MiniAppName, "launch_"+l.ID)}})
	}
	scope := tr(lg, "进度与报告在私聊查看")
	if l.GroupID != "" {
		scope = tr(lg, "进度与摘要显示在本话题")
	}
	lines := []string{hb(trf(lg, "✅ 已接收 %d 个节点，请在私聊确认", nodes))}
	if hint != "" {
		lines = append(lines, hint)
	}
	lines = append(lines, scope)
	return b.edit(ctx, l.Chat, l.Card, strings.Join(lines, "\n"), key)
}

func (b *Bot) queueGroupCommand(ctx context.Context, chat, msg, submitter int64) error {
	if chat >= 0 || msg <= 0 {
		return nil
	}
	// Plain group command messages (e.g. /invite, @bot, bare /test) carry no
	// sensitive subscription content; warn=0 suppresses DM warnings when the
	// bot lacks admin delete permission.
	_, err := b.db.ExecContext(ctx, "INSERT OR IGNORE INTO tg_source_deletes(chat,message,submitter,warn) VALUES(?,?,?,0)", chat, msg, submitter)
	return err
}
func (b *Bot) cleanGroupSources(ctx context.Context) {
	rows, err := b.db.QueryContext(ctx, "SELECT chat,message,submitter,warn FROM tg_source_deletes WHERE next<=? LIMIT 20", b.now().Unix())
	if err != nil {
		return
	}
	var jobs [][4]int64
	for rows.Next() {
		var pair [4]int64
		if rows.Scan(&pair[0], &pair[1], &pair[2], &pair[3]) == nil {
			jobs = append(jobs, pair)
		}
	}
	rows.Close()
	for _, pair := range jobs {
		chat, msg, submitter, warn := pair[0], pair[1], pair[2], pair[3]
		if chat >= 0 || msg <= 0 {
			continue
		}
		err = b.client.call(ctx, "deleteMessage", map[string]any{"chat_id": chat, "message_id": msg}, nil)
		var api *APIError
		if err != nil && !(errors.As(err, &api) && (api.Code == 400 || api.Code == 403)) {
			_, delay := deliveryFault(err)
			if delay <= 0 {
				delay = time.Minute
			}
			_, _ = b.db.ExecContext(ctx, "UPDATE tg_source_deletes SET next=? WHERE chat=? AND message=?", b.now().Add(delay).Unix(), chat, msg)
			continue
		}
		_, _ = b.db.ExecContext(ctx, "DELETE FROM tg_source_deletes WHERE chat=? AND message=?", chat, msg)
		if warn != 0 && err != nil && api != nil && !strings.Contains(strings.ToLower(api.Description), "not found") {
			// Notify the submitter privately only for messages containing sensitive input; never repeat their source in chat.
			if submitter > 0 {
				_ = b.reply(ctx, submitter, trf(b.langOf(ctx, submitter), "⚠️ 群 %s 的源消息未能删除，请授予删除权限或手动清理", strconv.FormatInt(chat, 10)))
			}
		}
	}
}
