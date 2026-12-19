package telegram

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/model"
)

type stagedGroupInput struct {
	Input            control.InputRequest `json:"input"`
	Preset           string               `json:"preset,omitempty"`
	Overrides        testOverrides        `json:"overrides,omitempty"`
	SponsorName      string               `json:"sponsor_name,omitempty"`
	QuotaScope       string               `json:"quota_scope,omitempty"` // "group" or "personal"
	PresetKind       string               `json:"preset_kind,omitempty"` // "quick", "rule", or "custom"
	PresetID         string               `json:"preset_id,omitempty"`
	PresetName       string               `json:"preset_name,omitempty"`
	Items            []string             `json:"items,omitempty"`
	Backends         []string             `json:"backends,omitempty"`
	ValidCount       int                  `json:"valid_count,omitempty"`
	FilteredCount    int                  `json:"filtered_count,omitempty"`
	BlockHint        string               `json:"block_hint,omitempty"`
	CanClearFilter   bool                 `json:"can_clear_filter,omitempty"`
	CanResetParams   bool                 `json:"can_reset_params,omitempty"`
	IgnorePrefFilter bool                 `json:"ignore_pref_filter,omitempty"`
	IgnorePrefParams bool                 `json:"ignore_pref_params,omitempty"`
	StoredNotes      []string             `json:"notes,omitempty"`
	DeletedQueued    bool                 `json:"deleted_queued,omitempty"`
	AutoLaunch       bool                 `json:"auto_launch,omitempty"`
	MultiSelect      bool                 `json:"multi_select,omitempty"`
	BackendPage      int                  `json:"backend_page,omitempty"`
	DraftID          string               `json:"draft_id,omitempty"`
	DraftRev         int                  `json:"draft_rev,omitempty"`
	DraftLaunchID    string               `json:"draft_launch_id,omitempty"`
	DraftQuotaScope  string               `json:"draft_quota_scope,omitempty"`
	DraftPresetKind  string               `json:"draft_preset_kind,omitempty"`
	DraftPresetID    string               `json:"draft_preset_id,omitempty"`
	DraftBackends    []string             `json:"draft_backends,omitempty"`
	// Notes are transient launch notes before staging.
	Notes []string `json:"-"`
}

func (s stagedGroupInput) draftMatchesCurrent() bool {
	return s.DraftID != "" &&
		s.DraftLaunchID != "" &&
		s.DraftQuotaScope == s.QuotaScope &&
		s.DraftPresetKind == s.PresetKind &&
		s.DraftPresetID == s.PresetID &&
		slices.Equal(s.DraftBackends, s.Backends) &&
		!s.IgnorePrefFilter &&
		!s.IgnorePrefParams
}

func (s stagedGroupInput) launch() testLaunch {
	return testLaunch{Preset: s.Preset, Overrides: s.Overrides}
}

func (s stagedGroupInput) effectiveGroupID(chat int64) string {
	if s.QuotaScope == "personal" {
		return ""
	}
	return strconv.FormatInt(chat, 10)
}

// testArgsError is an invalid /test argument (bad regular expression, sort
// or number). Its text is user-facing and unescaped.
type testArgsError struct{ msg string }

func (e *testArgsError) Error() string { return e.msg }

// Group cards may show localized argument errors and known control failures,
// never raw file, transport, database or subscription errors.
func groupLaunchError(l lang, err error) string {
	var argErr *testArgsError
	var reqErr *control.RequestError
	text := tr(l, toastRetryLater)
	switch {
	case errors.As(err, &argErr):
		text = esc(argErr.Error())
	case errors.As(err, &reqErr):
		text = localizeControlError(l, reqErr)
	}
	if looksImportable(text) {
		return tr(l, "❌ 请检查命令参数，订阅或配置请在私聊提交。")
	}
	return text
}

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
	return b.groupTestInputWithPreset(ctx, m, actor, query, args, "", l)
}

func (b *Bot) groupTestInputWithPreset(ctx context.Context, m *Message, actor, query, args, defaultPreset string, l lang) (stagedGroupInput, int64, bool, error) {
	replyDoc, replyText := replySource(m)
	replyHasInput := replyDoc != nil || looksImportable(replyText)
	kind := sourceNone
	switch {
	case m.Document != nil:
		kind = sourceFile
	case replyHasInput:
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
	if preset == "" && defaultPreset != "" {
		preset = defaultPreset
	}
	source := m
	if rest == "" && m.Document == nil {
		if !replyHasInput {
			// No importable input (including replies to normal member chat messages):
			// caller routes to the unified group test/invitation card.
			return stagedGroupInput{Preset: preset, Overrides: parsed.Launch.Overrides, Notes: parsed.Launch.Notes}, 0, false, nil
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
		b.sendTyping(m.Chat.ID, m.ThreadID, "typing")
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
	if !looksImportable(rest) {
		return stagedGroupInput{Preset: preset, Overrides: parsed.Launch.Overrides, Notes: parsed.Launch.Notes}, 0, false, nil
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
	cleanupSource := func(alreadyQueued bool) error {
		tx, err := b.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if !alreadyQueued {
			for _, msg := range []int64{command, source} {
				if msg > 0 {
					if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO tg_source_deletes(chat,message,submitter) VALUES(?,?,?)", l.Chat, msg, l.TGID); err != nil {
						return err
					}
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
		staged, _ := decodeStagedGroupInput(raw)
		if err = cleanupSource(staged.DeletedQueued); err != nil {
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
		return errors.Join(cleanupSource(false), err)
	}
	req, cat, notes, err := b.buildDirectRequest(ctx, l.Actor, l.GroupID, staged.Input, staged.launch(), lg)
	if err != nil {
		cleanErr := cleanupSource(staged.DeletedQueued)
		msgText := groupLaunchError(lg, err)
		return errors.Join(cleanErr, b.edit(ctx, l.Chat, l.Card, msgText, nil))
	}
	req.ContinuationID = l.ID

	status, submitErr := b.ctrl.Submit(ctx, l.Actor, req)
	if submitErr == nil {
		cleanErr := cleanupSource(staged.DeletedQueued)
		if l.GroupID != "" || b.hasGroupPersonalDelivery(ctx, status.TaskID) {
			kind := "group"
			if l.GroupID == "" {
				kind = "group_personal"
			}
			d := delivery{Task: status.TaskID, Actor: l.Actor, TG: l.TGID, Chat: l.Chat, Thread: l.Thread, Card: l.Card, Kind: kind}
			_ = b.setCardNotes(ctx, d, notes)
			if summary, sumErr := b.ctrl.Summary(ctx, l.Actor, status.TaskID); sumErr == nil {
				body := withNotes(d.groupProgress(lg, summary, status.QueuePosition, status.QueueLength, b.now()), notes)
				keys, keyErr := b.groupTaskKeys(ctx, d, summary.State.Terminal())
				if keyErr == nil {
					unlock := b.lockCard(d)
					if b.edit(ctx, l.Chat, l.Card, body, keys) == nil {
						_ = b.setCard(ctx, d, l.Card, body)
					}
					unlock()
				}
			}
			return cleanErr
		}
		// Personal quota selected inside a group: bind private progress card and
		// keep the group topic free of node details or personal results.
		cardSess := &session{Actor: l.Actor, TGID: l.TGID, ChatID: l.TGID, Key: "personal", lang: b.langOf(ctx, l.TGID), TaskID: status.TaskID}
		_ = b.bindPrivateProgressCard(ctx, cardSess, status)
		var keys keyboard
		if name, nameErr := b.botName(ctx); nameErr == nil {
			keys = keyboard{{{Text: tr(lg, lblDMOpen), URL: "https://t.me/" + name}}}
		}
		editErr := b.edit(ctx, l.Chat, l.Card, withNotes(hb(tr(lg, "✅ 已用个人额度开始测试"))+"\n"+tr(lg, "进度与报告在私聊查看"), notes), keys)
		return errors.Join(cleanErr, editErr)
	}

	// A saved rule whose backends exceed the limit or include one the user
	// may not use is refused, never trimmed or swapped for defaults.
	if req.RuleID != "" && len(req.Backends) == 0 {
		if text, ok := ruleBackendErrorText(lg, submitErr); ok {
			cleanErr := cleanupSource(staged.DeletedQueued)
			return errors.Join(cleanErr, b.edit(ctx, l.Chat, l.Card, text, nil))
		}
	}

	var reqErr *control.RequestError
	if errors.As(submitErr, &reqErr) {
		if diag, ok := reqErr.Details.(control.DirectLaunchDiagnostics); ok && diag.Valid == 0 && diag.Filtered == 0 {
			cleanErr := cleanupSource(staged.DeletedQueued)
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
		cleanErr := cleanupSource(staged.DeletedQueued)
		editErr := b.edit(ctx, l.Chat, l.Card, formatInputFailure(lg, p, err), nil)
		return errors.Join(cleanErr, editErr)
	}
	if err = cleanupSource(staged.DeletedQueued); err != nil {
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
	scope := b.inviteQuotaDisplay(ctx, lg, l.Chat, l.GroupID)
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

// queueGroupInputDelete immediately queues cleanup for a group /test message
// with subscription input: only messages that actually carry an attached file
// or importable text get warn=1 (DM alert if bot lacks delete permission);
// plain commands or non-sensitive messages use warn=0 (silent delete attempt).
func (b *Bot) queueGroupInputDelete(ctx context.Context, m *Message, source int64, args string) error {
	if m.Chat.ID >= 0 {
		return nil
	}
	msgSensitive := m.Document != nil || looksImportable(args)
	if source == m.MessageID {
		if msgSensitive {
			return b.queueSensitiveDelete(ctx, m.Chat.ID, m.MessageID, m.From.ID)
		}
		return b.queueGroupCommand(ctx, m.Chat.ID, m.MessageID, m.From.ID)
	}
	if source > 0 && replyImportable(m) {
		if err := b.queueSensitiveDelete(ctx, m.Chat.ID, source, m.From.ID); err != nil {
			return err
		}
	}
	if msgSensitive {
		return b.queueSensitiveDelete(ctx, m.Chat.ID, m.MessageID, m.From.ID)
	}
	return b.queueGroupCommand(ctx, m.Chat.ID, m.MessageID, m.From.ID)
}

func stagedPresetDisplay(l lang, staged stagedGroupInput) string {
	return localizedPresetLabel(l, staged.PresetKind, staged.PresetID, staged.PresetName)
}

func (b *Bot) handleGroupTestWithInput(ctx context.Context, m *Message, actor, groupID string, source int64, staged stagedGroupInput, groupOK, personalOK bool, l lang) error {
	b.sendTyping(m.Chat.ID, m.ThreadID, "typing")
	quotaGroupID := groupID
	staged.SponsorName = displayUserName(m.From)
	if staged.SponsorName == "" {
		staged.SponsorName = strconv.FormatInt(m.From.ID, 10)
	}
	staged.StoredNotes = append([]string(nil), staged.Notes...)
	staged.Notes = nil
	if groupOK {
		staged.QuotaScope = "group"
	} else {
		quotaGroupID = ""
		staged.QuotaScope = "personal"
		staged.StoredNotes = append(staged.StoredNotes, tr(l, "ℹ️ 本群暂无可用执行节点，已自动使用个人额度"))
	}

	// If the command explicitly names a personal saved rule not present in the
	// group space, automatically run under personal quota when available.
	if quotaGroupID != "" && staged.Preset != "" && personalOK {
		if gCat, err := b.ctrl.LightCatalog(ctx, actor, quotaGroupID, nil); err == nil && !resolvePresetToken(gCat, staged.Preset).Found {
			if pCat, pErr := b.ctrl.LightCatalog(ctx, actor, "", nil); pErr == nil && resolvePresetToken(pCat, staged.Preset).Found {
				quotaGroupID = ""
				staged.QuotaScope = "personal"
			}
		}
	}

	return b.launchDirectGroupInput(ctx, m, actor, quotaGroupID, source, staged, l)
}

func filterOnlineBackends(ids []string, visible []control.BackendView) []string {
	online := make(map[string]bool, len(visible))
	for _, bk := range visible {
		if bk.State != model.BackendOffline {
			online[bk.ID] = true
		}
	}
	var out []string
	for _, id := range ids {
		if online[id] && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

func (b *Bot) previewStagedGroupDraft(ctx context.Context, actor, quotaGroupID string, staged stagedGroupInput, cat control.CatalogView, continuationID string) (control.Preview, error) {
	var items []string
	if staged.PresetKind == "custom" && len(staged.Items) > 0 {
		items = slices.Clone(staged.Items)
	} else if staged.PresetKind == "quick" {
		for _, qp := range cat.QuickPresets {
			if qp.ID == staged.PresetID {
				items = slices.Clone(qp.Items)
				break
			}
		}
	} else if staged.PresetKind == "rule" {
		for _, r := range cat.Rules {
			if r.ID == staged.PresetID {
				items = slices.Clone(r.Items)
				break
			}
		}
	}
	var filter model.Filter
	if staged.Overrides.Include != "" {
		filter.IncludeRegex = staged.Overrides.Include
	}
	if staged.Overrides.Exclude != "" {
		filter.ExcludeRegex = staged.Overrides.Exclude
	}
	var params *control.Params
	if staged.Overrides.SortBy != "" || staged.Overrides.Duration > 0 || staged.Overrides.Thread > 0 || staged.Overrides.DownloadThreads > 0 || staged.Overrides.UploadThreads > 0 || staged.Overrides.BackendMode != "" {
		p := control.Params{
			SortBy:          staged.Overrides.SortBy,
			DownloadSeconds: staged.Overrides.Duration,
			UploadSeconds:   staged.Overrides.Duration,
			BackendMode:     staged.Overrides.BackendMode,
		}
		if staged.Overrides.Thread > 0 {
			applyThreadOverrideForBackends(cat, staged.Backends, &p, staged.Overrides.Thread)
		}
		if staged.Overrides.DownloadThreads > 0 {
			p.DownloadThreads = staged.Overrides.DownloadThreads
		}
		if staged.Overrides.UploadThreads > 0 {
			p.UploadThreads = staged.Overrides.UploadThreads
		}
		params = &p
	}
	return b.ctrl.Preview(ctx, actor, control.PreviewRequest{
		GroupID:        quotaGroupID,
		Input:          staged.Input,
		Filter:         filter,
		Items:          items,
		Backends:       staged.Backends,
		Params:         params,
		ContinuationID: continuationID,
	})
}

func (b *Bot) previewStagedGroupCounts(ctx context.Context, actor, quotaGroupID string, staged stagedGroupInput, cat control.CatalogView) (control.Preview, error) {
	p, err := b.previewStagedGroupDraft(ctx, actor, quotaGroupID, staged, cat, "")
	if err == nil && p.DraftID != "" {
		_ = b.ctrl.DiscardDraft(ctx, actor, p.DraftID)
	}
	return p, err
}

func populateStagedFromRequest(staged *stagedGroupInput, req control.SubmitRequest, cat control.CatalogView) {
	if staged.Preset != "" {
		res := resolvePresetToken(cat, staged.Preset)
		if res.Found {
			if res.Kind == "quick" {
				staged.PresetKind, staged.PresetID, staged.PresetName = "quick", res.Quick.ID, res.Quick.Name
			} else {
				staged.PresetKind, staged.PresetID, staged.PresetName = "rule", res.Rule.ID, res.Rule.Name
			}
		}
	}
	if staged.PresetKind == "" {
		if req.RuleID != "" {
			for _, r := range cat.Rules {
				if r.ID == req.RuleID {
					staged.PresetKind, staged.PresetID, staged.PresetName = "rule", r.ID, r.Name
					break
				}
			}
		}
		if staged.PresetKind == "" {
			pk, pid, pname, defItems := defaultSpacePreset(cat)
			staged.PresetKind, staged.PresetID, staged.PresetName = pk, pid, pname
			if pk == "custom" {
				staged.Items = defItems
			}
		}
	}
	if len(req.Backends) > 0 {
		staged.Backends = slices.Clone(req.Backends)
	} else if req.RuleID != "" {
		if rb := ruleBackends(cat, req.RuleID); len(rb) > 0 {
			staged.Backends = rb
		}
	}
	if len(staged.Backends) == 0 {
		staged.Backends = resolvedSpaceBackends(cat)
	}
}

func (b *Bot) launchDirectGroupInput(ctx context.Context, m *Message, actor, quotaGroupID string, source int64, staged stagedGroupInput, l lang) error {
	req, cat, buildNotes, err := b.buildDirectRequest(ctx, actor, quotaGroupID, staged.Input, staged.launch(), l)
	if err != nil {
		var reqErr *control.RequestError
		if errors.As(err, &reqErr) && reqErr.Code == control.CodeItemDisabled && len(cat.Backends) > 0 {
			populateStagedFromRequest(&staged, req, cat)
			staged.StoredNotes = append(slices.Clone(staged.StoredNotes), buildNotes...)
			hint := b.directBlockHint(l, err)
			if hint == "" {
				hint = localizeControlError(l, reqErr)
			}
			staged.BlockHint = hint
			if staged.ValidCount == 0 {
				if p, pErr := b.previewStagedGroupCounts(ctx, actor, quotaGroupID, staged, cat); pErr == nil && p.Valid > 0 {
					staged.ValidCount = p.Valid
					staged.FilteredCount = p.Filtered
				}
			}
			return b.stageAndSendGroupSourceCard(ctx, m, actor, source, staged, l)
		}
		msgText := groupLaunchError(l, err)
		_, e := b.client.sendCard(ctx, m.Chat.ID, m.ThreadID, msgText, nil)
		return e
	}
	allNotes := append(slices.Clone(staged.StoredNotes), buildNotes...)
	// R1/R2: When >=2 online backends exist without a pinned default and the command
	// did not specify a backend or rule with backends, prompt 1-step backend pick
	// right in the group; tapping any backend immediately launches the test.
	if len(req.Backends) == 0 && (req.RuleID == "" || !ruleHasBackends(cat, req.RuleID)) && needsManualBackendPick(cat) {
		populateStagedFromRequest(&staged, req, cat)
		staged.Backends = nil
		staged.AutoLaunch = true
		staged.MultiSelect = false
		staged.StoredNotes = allNotes
		return b.stageAndSendGroupSourceCard(ctx, m, actor, source, staged, l)
	}
	ln := launch{
		ID:      nonce(),
		Actor:   actor,
		TGID:    m.From.ID,
		Chat:    m.Chat.ID,
		Thread:  m.ThreadID,
		GroupID: quotaGroupID,
	}
	if err := b.createLaunch(ctx, ln); err != nil {
		return err
	}
	req.ContinuationID = ln.ID

	status, submitErr := b.ctrl.Submit(ctx, actor, req)
	if submitErr == nil {
		if ln.GroupID != "" || b.hasGroupPersonalDelivery(ctx, status.TaskID) {
			kind := "group"
			if ln.GroupID == "" {
				kind = "group_personal"
			}
			d := delivery{Task: status.TaskID, Actor: actor, TG: m.From.ID, Chat: m.Chat.ID, Thread: m.ThreadID, Kind: kind}
			_ = b.setCardNotes(ctx, d, allNotes)
			if summary, sumErr := b.ctrl.Summary(ctx, actor, status.TaskID); sumErr == nil {
				body := withNotes(d.groupProgress(l, summary, status.QueuePosition, status.QueueLength, b.now()), allNotes)
				keys, keyErr := b.groupTaskKeys(ctx, d, summary.State.Terminal())
				if keyErr == nil {
					unlock := b.lockCard(d)
					if msg, sendErr := b.client.sendCard(ctx, m.Chat.ID, m.ThreadID, body, keys); sendErr == nil {
						_ = b.setCard(ctx, d, msg.MessageID, body)
						_, _ = b.db.ExecContext(ctx, "UPDATE tg_launches SET card=? WHERE id=?", msg.MessageID, ln.ID)
					}
					unlock()
				}
			}
			return nil
		}
		cardSess := &session{Actor: actor, TGID: m.From.ID, ChatID: m.From.ID, Key: "personal", lang: b.langOf(ctx, m.From.ID), TaskID: status.TaskID}
		_ = b.bindPrivateProgressCard(ctx, cardSess, status)
		var keys keyboard
		if name, nameErr := b.botName(ctx); nameErr == nil {
			keys = keyboard{{{Text: tr(l, lblDMOpen), URL: "https://t.me/" + name}}}
		}
		_, sendErr := b.client.sendCard(ctx, m.Chat.ID, m.ThreadID, withNotes(hb(tr(l, "✅ 已用个人额度开始测试"))+"\n"+tr(l, "进度与报告在私聊查看"), allNotes), keys)
		return sendErr
	}
	_, _ = b.db.ExecContext(ctx, "DELETE FROM tg_launches WHERE id=? AND task=''", ln.ID)

	// A saved rule whose backends exceed the limit or include an unavailable
	// backend is refused directly, never silently trimmed.
	if req.RuleID != "" && len(req.Backends) == 0 {
		if text, ok := ruleBackendErrorText(l, submitErr); ok {
			_, e := b.client.sendCard(ctx, m.Chat.ID, m.ThreadID, text, nil)
			return e
		}
	}

	var reqErr *control.RequestError
	if errors.As(submitErr, &reqErr) {
		if diag, ok := reqErr.Details.(control.DirectLaunchDiagnostics); ok {
			if diag.Valid == 0 && diag.Filtered == 0 {
				_, e := b.client.sendCard(ctx, m.Chat.ID, m.ThreadID, formatInputFailure(l, previewFromDiagnostics(diag), nil), nil)
				return e
			}
			staged.ValidCount = diag.Valid
			staged.FilteredCount = diag.Filtered
			if diag.Valid > 0 && diag.Filtered == 0 {
				staged.CanClearFilter = true
			}
		}
	}
	if isParamLimitError(submitErr) {
		staged.CanResetParams = true
	}

	// Fixable blocking condition: fall back to the in-place adjustable
	// confirmation card with a clear reason so the initiator can adjust right here.
	populateStagedFromRequest(&staged, req, cat)
	staged.StoredNotes = allNotes
	hint := b.directBlockHint(l, submitErr)
	if hint == "" {
		hint = groupLaunchError(l, submitErr)
	}
	staged.BlockHint = hint
	if staged.ValidCount == 0 {
		if p, pErr := b.previewStagedGroupCounts(ctx, actor, quotaGroupID, staged, cat); pErr == nil && p.Valid > 0 {
			staged.ValidCount = p.Valid
			staged.FilteredCount = p.Filtered
		}
	}
	return b.stageAndSendGroupSourceCard(ctx, m, actor, source, staged, l)
}

func (b *Bot) stageAndSendGroupSourceCard(ctx context.Context, m *Message, actor string, source int64, staged stagedGroupInput, l lang) error {
	raw, err := json.Marshal(staged)
	if err != nil {
		return err
	}
	sourceID := "source_" + nonce()
	expires := b.now().Add(15 * time.Minute).Unix()
	if _, err = b.db.ExecContext(ctx,
		"INSERT INTO tg_group_sources(id,chat,command,source,input,expires,tgid) VALUES(?,?,?,?,?,?,?)",
		sourceID, m.Chat.ID, m.MessageID, source, string(raw), expires, m.From.ID,
	); err != nil {
		return err
	}
	text, keys, err := b.renderGroupSourceCard(ctx, actor, m.From.ID, m.Chat.ID, m.ThreadID, sourceID, staged, expires, l)
	if err != nil {
		_, _ = b.db.ExecContext(ctx, "DELETE FROM tg_group_sources WHERE id=?", sourceID)
		return err
	}
	msg, err := b.client.sendCard(ctx, m.Chat.ID, m.ThreadID, text, keys)
	if err != nil {
		_, _ = b.db.ExecContext(ctx, "DELETE FROM tg_group_sources WHERE id=?", sourceID)
		if staged.DraftLaunchID != "" {
			_, _ = b.db.ExecContext(ctx, "DELETE FROM tg_launches WHERE id=? AND task=''", staged.DraftLaunchID)
		}
		if staged.DraftID != "" {
			_ = b.ctrl.DiscardDraft(ctx, actor, staged.DraftID)
		}
		return err
	}
	if staged.DraftLaunchID != "" {
		_, _ = b.db.ExecContext(ctx, "UPDATE tg_launches SET card=? WHERE id=?", msg.MessageID, staged.DraftLaunchID)
	}
	_, err = b.db.ExecContext(ctx, "UPDATE tg_group_sources SET card=? WHERE id=?", msg.MessageID, sourceID)
	return err
}

func (b *Bot) readGroupSource(ctx context.Context, chat int64, id string) (stagedGroupInput, int64, int64, int64, error) {
	var raw string
	var tgid, card, expires int64
	err := b.db.QueryRowContext(ctx,
		"SELECT input,tgid,card,expires FROM tg_group_sources WHERE id=? AND chat=?",
		id, chat,
	).Scan(&raw, &tgid, &card, &expires)
	if err != nil {
		return stagedGroupInput{}, 0, 0, 0, err
	}
	staged, err := decodeStagedGroupInput(raw)
	if err != nil {
		return stagedGroupInput{}, 0, 0, 0, err
	}
	return staged, tgid, card, expires, nil
}

func (b *Bot) saveGroupSource(ctx context.Context, chat int64, id string, staged stagedGroupInput) error {
	raw, err := json.Marshal(staged)
	if err != nil {
		return err
	}
	_, err = b.db.ExecContext(ctx, "UPDATE tg_group_sources SET input=? WHERE id=? AND chat=?", string(raw), id, chat)
	return err
}

func (b *Bot) renderGroupSourceCard(ctx context.Context, actor string, tgID, chatID, threadID int64, sourceID string, staged stagedGroupInput, expires int64, l lang) (string, keyboard, error) {
	quotaGroupID := staged.effectiveGroupID(chatID)
	cat, _ := b.ctrl.LightCatalog(ctx, actor, quotaGroupID, staged.Backends)

	var nodeText string
	switch {
	case staged.ValidCount > 0 && staged.FilteredCount > 0 && staged.FilteredCount != staged.ValidCount:
		nodeText = esc(trf(l, "%d 个有效节点（筛选后 %d 个）", staged.ValidCount, staged.FilteredCount))
	case staged.ValidCount > 0 && staged.FilteredCount == 0 && (staged.Overrides.Include != "" || staged.Overrides.Exclude != ""):
		nodeText = esc(trf(l, "%d 个有效节点（当前筛选后 0 个）", staged.ValidCount))
	case staged.ValidCount > 0:
		nodeText = esc(trf(l, "%d 个有效节点", staged.ValidCount))
	default:
		nodeText = esc(tr(l, "订阅链接（开测时拉取）"))
	}

	// R2: When >=2 online backends exist without a pinned default (or in multi-select
	// comparison mode), show a 1-screen backend picker with in-place quick preset
	// switching and optional quota toggle right on the group card.
	limit := maxBackendsOf(cat)
	if limit <= 1 {
		staged.MultiSelect = false
	}
	if (len(staged.Backends) == 0 && needsManualBackendPick(cat)) || staged.MultiSelect {
		selectedOnline := filterOnlineBackends(staged.Backends, cat.Backends)
		if len(selectedOnline) > limit {
			selectedOnline = selectedOnline[:limit]
		}
		lines := []string{
			fact(l, "发起人", userMention(tgID, staged.SponsorName)),
			fact(l, "方案", esc(stagedPresetDisplay(l, staged))),
			fact(l, "额度", esc(b.inviteQuotaDisplay(ctx, l, chatID, quotaGroupID))),
		}
		if staged.MultiSelect {
			selText := trf(l, "未选择（最多 %d 个）", limit)
			if len(selectedOnline) > 0 {
				selText = backendNamesSummary(cat, selectedOnline)
			}
			lines = append(lines, fact(l, "已选后端", esc(selText)))
		}
		if staged.Overrides.Include != "" || staged.Overrides.Exclude != "" {
			f := model.Filter{IncludeRegex: staged.Overrides.Include, ExcludeRegex: staged.Overrides.Exclude}
			lines = append(lines, fact(l, "筛选", filterSummary(l, f)))
		}
		var hint string
		switch {
		case len(cat.DefaultBackendsPinned) > 0:
			hint = tr(l, "⚠️ 本群默认测速后端当前离线，请发起人先点选在线后端：")
		case staged.MultiSelect:
			hint = trf(l, "勾选 1–%d 个在线后端对比测速，选好后点击下方开始测试：", limit)
		case limit > 1:
			hint = tr(l, "点选在线后端立即单测，或切换多选对比：")
		default:
			hint = tr(l, "点选在线后端即可立即开测：")
		}
		online := onlineBackends(cat)
		pageSlice, curPage, totalPages := paginateBackends(online, staged.BackendPage)
		if totalPages > 1 {
			lines = append(lines, fact(l, "在线后端", trf(l, "%d 个 · 第 %d/%d 页", len(online), curPage+1, totalPages)))
		}
		title := tr(l, "🖥 请先选择测速后端")
		if staged.MultiSelect {
			title = tr(l, "🖥 选择测速后端 · 多选对比")
		}
		text := hb(title) + "\n<blockquote>" + strings.Join(lines, "\n") + "</blockquote>\n" + hint
		if staged.BlockHint != "" {
			text += "\n" + staged.BlockHint
		}
		if len(staged.StoredNotes) > 0 {
			text += "\n" + strings.Join(staged.StoredNotes, "\n")
		}
		var rows [][]choice
		rows = append(rows, quickPresetSwitchRows(l, cat, staged.PresetKind, staged.PresetID, "gs-pick-preset", sourceID)...)
		var cur []choice
		for _, bk := range pageSlice {
			name := bk.Name
			if name == "" {
				name = bk.ID
			}
			if staged.MultiSelect {
				mark := "○ "
				if slices.Contains(selectedOnline, bk.ID) {
					mark = "✓ "
				}
				cur = append(cur, choice{mark + backendDot(bk.State) + " " + name, "gs-multi-toggle", sourceID + "|" + bk.ID})
			} else {
				cur = append(cur, choice{backendDot(bk.State) + " " + name, "gs-pick-backend", sourceID + "|" + bk.ID})
			}
			if len(cur) == 2 {
				rows = append(rows, cur)
				cur = nil
			}
		}
		if len(cur) > 0 {
			rows = append(rows, cur)
		}
		if nav := backendPagerRow(curPage, totalPages, "gs-pick-page", sourceID); len(nav) > 0 {
			rows = append(rows, nav)
		}
		if limit > 1 {
			if staged.MultiSelect {
				if len(selectedOnline) > 0 {
					rows = append(rows, []choice{{trf(l, "🚀 开始测试（%d）", len(selectedOnline)), "gs-run", sourceID}})
				}
				rows = append(rows, []choice{{lblSingleSelectBackend, "gs-toggle-multi", sourceID}})
			} else {
				rows = append(rows, []choice{{lblMultiSelectBackend, "gs-toggle-multi", sourceID}})
			}
		}
		groupID := strconv.FormatInt(chatID, 10)
		groupOK := b.groupBackendState(ctx, actor, groupID) == control.CatalogBackendsOK
		personalOK := b.hasPersonalOnlineBackend(ctx, actor)
		if groupOK && personalOK {
			quotaBtn := lblSwitchPersonalQuota
			if quotaGroupID == "" {
				quotaBtn = lblSwitchGroupQuota
			}
			rows = append(rows, []choice{{quotaBtn, "gs-toggle-quota", sourceID}})
		}
		rows = append(rows, []choice{{lblCancel, "group-cancel", sourceID}})
		sess := &session{Actor: actor, TGID: tgID, ChatID: chatID, ThreadID: threadID, lang: l}
		keys, err := b.keys(ctx, sess, rows)
		return text, keys, err
	}

	lines := []string{
		fact(l, "发起人", userMention(tgID, staged.SponsorName)),
		fact(l, "节点", nodeText),
		fact(l, "方案", esc(stagedPresetDisplay(l, staged))),
		fact(l, "后端", esc(backendNamesSummary(cat, staged.Backends))),
		fact(l, "额度", esc(b.inviteQuotaDisplay(ctx, l, chatID, quotaGroupID))),
	}
	if staged.Overrides.Include != "" || staged.Overrides.Exclude != "" {
		f := model.Filter{IncludeRegex: staged.Overrides.Include, ExcludeRegex: staged.Overrides.Exclude}
		lines = append(lines, fact(l, "筛选", filterSummary(l, f)))
	}
	lines = append(lines, fact(l, "截止", esc(time.Unix(expires, 0).Local().Format("15:04"))))

	text := hb(tr(l, "🧪 群测试就绪")) + "\n<blockquote>" + strings.Join(lines, "\n") + "</blockquote>"
	if staged.BlockHint != "" {
		text += "\n" + staged.BlockHint
	}
	if len(staged.StoredNotes) > 0 {
		text += "\n" + strings.Join(staged.StoredNotes, "\n")
	}

	rows := [][]choice{
		{{lblLaunch, "gs-run", sourceID}, {lblAdjust, "gs-cfg", sourceID}},
	}
	var fixRow []choice
	if staged.BlockHint != "" && (staged.CanClearFilter || ((staged.Overrides.Include != "" || staged.Overrides.Exclude != "") && staged.ValidCount > 0 && staged.FilteredCount == 0)) {
		fixRow = append(fixRow, choice{lblClearFilter, "gs-clear-filter", sourceID})
	}
	if staged.BlockHint != "" && (staged.CanResetParams || staged.Overrides.Duration > 0 || staged.Overrides.Thread > 0) {
		fixRow = append(fixRow, choice{lblResetDefault, "gs-reset-params", sourceID})
	}
	if len(fixRow) > 0 {
		rows = append(rows, fixRow)
	}
	rows = append(rows, []choice{{lblCancel, "group-cancel", sourceID}})

	sess := &session{Actor: actor, TGID: tgID, ChatID: chatID, ThreadID: threadID, lang: l}
	keys, err := b.keys(ctx, sess, rows)
	return text, keys, err
}

func (b *Bot) renderGroupSourceAdjustCard(ctx context.Context, actor string, tgID, chatID, threadID int64, sourceID string, staged stagedGroupInput, l lang) (string, keyboard, error) {
	quotaGroupID := staged.effectiveGroupID(chatID)
	groupID := strconv.FormatInt(chatID, 10)
	cat, _ := b.ctrl.LightCatalog(ctx, actor, quotaGroupID, staged.Backends)
	groupOK := b.groupBackendState(ctx, actor, groupID) == control.CatalogBackendsOK
	personalOK := b.hasPersonalOnlineBackend(ctx, actor)

	lines := []string{
		fact(l, "方案", esc(stagedPresetDisplay(l, staged))),
		fact(l, "后端", esc(backendNamesSummary(cat, staged.Backends))),
		fact(l, "额度", esc(b.inviteQuotaDisplay(ctx, l, chatID, quotaGroupID))),
	}
	text := hb(tr(l, "🛠 调整测试配置")) + "\n<blockquote>" + strings.Join(lines, "\n") + "</blockquote>"

	rows := [][]choice{
		{{lblPresets, "gs-presets", sourceID}, {lblBackends, "gs-backends", sourceID}},
	}
	if groupOK && personalOK {
		quotaBtn := tr(l, "💳 切到个人额度")
		if quotaGroupID == "" {
			quotaBtn = tr(l, "💳 切回本群额度")
		}
		rows = append(rows, []choice{{quotaBtn, "gs-toggle-quota", sourceID}})
	}
	rows = append(rows, []choice{{lblBackConfirm, "gs-back", sourceID}, {lblCancel, "group-cancel", sourceID}})

	sess := &session{Actor: actor, TGID: tgID, ChatID: chatID, ThreadID: threadID, lang: l}
	keys, err := b.keys(ctx, sess, rows)
	return text, keys, err
}

func (b *Bot) renderGroupSourcePresetsCard(ctx context.Context, actor string, tgID, chatID, threadID int64, sourceID string, staged stagedGroupInput, l lang) (string, keyboard, error) {
	quotaGroupID := staged.effectiveGroupID(chatID)
	cat, err := b.ctrl.LightCatalog(ctx, actor, quotaGroupID, staged.Backends)
	if err != nil {
		return "", nil, err
	}
	var rows [][]choice
	var quickRow []choice
	for _, qp := range cat.QuickPresets {
		if len(qp.Items) == 0 {
			continue
		}
		prefix := quickPresetIcon(qp.ID) + " "
		if staged.PresetKind == "quick" && staged.PresetID == qp.ID {
			prefix = "✓ "
		}
		quickRow = append(quickRow, choice{prefix + tr(l, qp.Name), "gs-set-quick", sourceID + "|" + qp.ID})
		if len(quickRow) == 2 {
			rows = append(rows, quickRow)
			quickRow = nil
		}
	}
	if len(quickRow) > 0 {
		rows = append(rows, quickRow)
	}
	for _, r := range cat.Rules {
		prefix := "📌 "
		if staged.PresetKind == "rule" && staged.PresetID == r.ID {
			prefix = "✓ 📌 "
		}
		rows = append(rows, []choice{{prefix + r.Name, "gs-set-rule", sourceID + "|" + r.ID}})
	}
	rows = append(rows, []choice{{lblBackAdjust, "gs-cfg", sourceID}})
	text := hb(tr(l, "⚡ 选择测试方案")) + "\n" + tr(l, "选择后立即生效，返回确认卡即可开测。")
	sess := &session{Actor: actor, TGID: tgID, ChatID: chatID, ThreadID: threadID, lang: l}
	keys, err := b.keys(ctx, sess, rows)
	return text, keys, err
}

func (b *Bot) renderGroupSourceBackendsCard(ctx context.Context, actor string, tgID, chatID, threadID int64, sourceID string, staged stagedGroupInput, l lang, page ...int) (string, keyboard, error) {
	quotaGroupID := staged.effectiveGroupID(chatID)
	cat, err := b.ctrl.LightCatalog(ctx, actor, quotaGroupID, nil)
	if err != nil {
		return "", nil, err
	}
	reqPage := 0
	if len(page) > 0 {
		reqPage = page[0]
	}
	pageSlice, curPage, totalPages := paginateBackends(cat.Backends, reqPage)
	var rows [][]choice
	var cur []choice
	for _, bk := range pageSlice {
		selected := slices.Contains(staged.Backends, bk.ID)
		mark := ""
		if selected {
			mark = "✓ "
		}
		name := bk.Name
		if name == "" {
			name = bk.ID
		}
		label := fmt.Sprintf("%s%s %s (%s)", mark, backendDot(bk.State), name, backendStateName(l, bk.State))
		val := sourceID + "|" + bk.ID
		if totalPages > 1 {
			val += "|" + strconv.Itoa(curPage)
		}
		btn := choice{label, "gs-toggle-backend", val}
		if totalPages > 1 {
			cur = append(cur, btn)
			if len(cur) == 2 {
				rows = append(rows, cur)
				cur = nil
			}
		} else {
			rows = append(rows, []choice{btn})
		}
	}
	if len(cur) > 0 {
		rows = append(rows, cur)
	}
	if nav := backendPagerRow(curPage, totalPages, "gs-backends", sourceID); len(nav) > 0 {
		rows = append(rows, nav)
	}
	rows = append(rows, []choice{{lblBackAdjust, "gs-cfg", sourceID}})
	title := tr(l, "🖥 选择执行后端")
	if totalPages > 1 {
		title = trf(l, "🖥 选择执行后端 · 第 %d/%d 页", curPage+1, totalPages)
	}
	text := hb(title) + "\n" + tr(l, "至少保留 1 个在线后端。")
	sess := &session{Actor: actor, TGID: tgID, ChatID: chatID, ThreadID: threadID, lang: l}
	keys, err := b.keys(ctx, sess, rows)
	return text, keys, err
}

func (b *Bot) buildStagedSubmitRequest(ctx context.Context, actor, quotaGroupID string, staged stagedGroupInput, l lang) (control.SubmitRequest, control.CatalogView, []string, error) {
	launchArgs := staged.launch()
	if staged.PresetKind != "custom" && staged.PresetID != "" {
		launchArgs.Preset = staged.PresetID
	}
	if staged.PresetKind != "rule" && len(staged.Backends) > 0 && len(launchArgs.Overrides.Backends) == 0 {
		launchArgs.Overrides.Backends = slices.Clone(staged.Backends)
	}
	req, cat, notes, err := b.buildDirectRequest(ctx, actor, quotaGroupID, staged.Input, launchArgs, l)
	if err != nil {
		return req, cat, notes, err
	}
	if staged.PresetKind == "custom" && len(staged.Items) > 0 {
		req.Items = slices.Clone(staged.Items)
	}
	if len(staged.Backends) > 0 && len(staged.Overrides.Backends) == 0 {
		known := filterKnownBackends(staged.Backends, cat.Backends)
		if len(known) > 0 {
			if req.RuleID == "" {
				req.Backends = known
			} else if rb := ruleBackends(cat, req.RuleID); !slices.Equal(known, rb) {
				req.Backends = known
			}
			if staged.Overrides.Thread > 0 {
				var p control.Params
				if req.Params != nil {
					p = *req.Params
				}
				if p.Concurrency == staged.Overrides.Thread && backendsAllMiaoSpeed(cat.Backends, known) {
					p.Concurrency = 0
				}
				applyThreadOverrideForBackends(cat, known, &p, staged.Overrides.Thread)
				if staged.Overrides.DownloadThreads > 0 {
					p.DownloadThreads = staged.Overrides.DownloadThreads
				}
				if staged.Overrides.UploadThreads > 0 {
					p.UploadThreads = staged.Overrides.UploadThreads
				}
				req.Params = &p
			}
		}
	}
	if staged.IgnorePrefFilter {
		req.Filter = model.Filter{}
	}
	if staged.IgnorePrefParams {
		req.Params = nil
	}
	if (staged.IgnorePrefFilter || staged.IgnorePrefParams) && req.RuleID != "" {
		// Keep the rule's expanded backends (plus Items/PerNodeLimit and the
		// untouched Filter/Params side already copied onto req) and clear RuleID
		// so control.submitDirectWithNodes does not re-inject the cleared field.
		if len(req.Backends) == 0 {
			if rb := ruleBackends(cat, req.RuleID); len(rb) > 0 {
				req.Backends = rb
			}
		}
		req.RuleID = ""
	}
	return req, cat, notes, nil
}

func (b *Bot) handleGroupSourceAction(ctx context.Context, q *CallbackQuery, a actionRecord, actor string, l lang) error {
	toast := func(text string) error { return b.answer(ctx, q.ID, tr(l, text)) }
	sourceID, extra, _ := strings.Cut(a.Value, "|")
	groupID := strconv.FormatInt(a.Chat, 10)
	if _, err := b.ctrl.RequireGroup(ctx, actor, groupID, false); err != nil {
		return toast(toastGroupChanged)
	}

	runStaged := func(staged stagedGroupInput, command, source int64) error {
		cleanupSource := func() error {
			tx, err := b.db.BeginTx(ctx, nil)
			if err != nil {
				return err
			}
			defer tx.Rollback()
			if !staged.DeletedQueued {
				for _, msg := range []int64{command, source} {
					if msg > 0 {
						if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO tg_source_deletes(chat,message,submitter) VALUES(?,?,?)", a.Chat, msg, a.TGID); err != nil {
							return err
						}
					}
				}
			}
			if _, err = tx.ExecContext(ctx, "DELETE FROM tg_group_sources WHERE id=?", sourceID); err != nil {
				return err
			}
			return tx.Commit()
		}

		quotaGroupID := staged.effectiveGroupID(a.Chat)
		if quotaGroupID == "" && !b.hasPersonalAccess(ctx, actor) {
			return toast("🚫 你还没有个人测试权限，请切换为本群额度")
		}

		var (
			ln          launch
			req         control.SubmitRequest
			cat         control.CatalogView
			allNotes    []string
			reusedDraft bool
		)
		if staged.draftMatchesCurrent() {
			// Reuse the already-imported preview draft bound to staged.DraftLaunchID
			// so remote subscription URLs are NEVER fetched a second time!
			ln = launch{
				ID:      staged.DraftLaunchID,
				Actor:   actor,
				TGID:    a.TGID,
				Chat:    a.Chat,
				Thread:  a.Thread,
				Card:    q.Message.MessageID,
				GroupID: quotaGroupID,
			}
			_, _ = b.db.ExecContext(ctx, "UPDATE tg_launches SET card=? WHERE id=? AND task=''", q.Message.MessageID, ln.ID)
			req = control.SubmitRequest{
				DraftID:  staged.DraftID,
				Revision: staged.DraftRev,
			}
			allNotes = slices.Clone(staged.StoredNotes)
			reusedDraft = true
		} else {
			if staged.DraftLaunchID != "" {
				_, _ = b.db.ExecContext(ctx, "DELETE FROM tg_launches WHERE id=? AND task=''", staged.DraftLaunchID)
			}
			if staged.DraftID != "" {
				_ = b.ctrl.DiscardDraft(ctx, actor, staged.DraftID)
			}
			staged.DraftID = ""
			staged.DraftRev = 0
			staged.DraftLaunchID = ""

			ln = launch{
				ID:      nonce(),
				Actor:   actor,
				TGID:    a.TGID,
				Chat:    a.Chat,
				Thread:  a.Thread,
				Card:    q.Message.MessageID,
				GroupID: quotaGroupID,
			}
			if err := b.createLaunch(ctx, ln); err != nil {
				return err
			}
			var chosen, task string
			if err := b.db.QueryRowContext(ctx, "SELECT id,task FROM tg_launches WHERE chat=? AND thread=? AND card=?", ln.Chat, ln.Thread, ln.Card).Scan(&chosen, &task); err != nil {
				return err
			}
			if chosen != ln.ID || task != "" {
				return toast("✅ 任务已受理，进度见当前卡片")
			}
			var buildNotes []string
			var err error
			req, cat, buildNotes, err = b.buildStagedSubmitRequest(ctx, actor, quotaGroupID, staged, l)
			if err != nil {
				_, _ = b.db.ExecContext(ctx, "DELETE FROM tg_launches WHERE id=? AND task=''", ln.ID)
				var reqErr *control.RequestError
				if errors.As(err, &reqErr) && reqErr.Code == control.CodeItemDisabled {
					populateStagedFromRequest(&staged, req, cat)
					hint := b.directBlockHint(l, err)
					if hint == "" {
						hint = localizeControlError(l, reqErr)
					}
					staged.BlockHint = hint
					if saveErr := b.saveGroupSource(ctx, a.Chat, sourceID, staged); saveErr != nil {
						return saveErr
					}
					_, _, _, expires, _ := b.readGroupSource(ctx, a.Chat, sourceID)
					b.answerAsync(ctx, q.ID)
					text, keys, renderErr := b.renderGroupSourceCard(ctx, actor, a.TGID, a.Chat, a.Thread, sourceID, staged, expires, l)
					if renderErr != nil {
						return renderErr
					}
					return b.edit(ctx, a.Chat, q.Message.MessageID, text, keys)
				}
				msgText := groupLaunchError(l, err)
				b.answerAsync(ctx, q.ID)
				return errors.Join(cleanupSource(), b.edit(ctx, a.Chat, q.Message.MessageID, msgText, nil))
			}
			allNotes = append(slices.Clone(staged.StoredNotes), buildNotes...)
			req.ContinuationID = ln.ID
		}

		status, submitErr := b.ctrl.Submit(ctx, actor, req)
		if submitErr == nil {
			cleanErr := cleanupSource()
			if ln.GroupID != "" || b.hasGroupPersonalDelivery(ctx, status.TaskID) {
				kind := "group"
				if ln.GroupID == "" {
					kind = "group_personal"
				}
				d := delivery{Task: status.TaskID, Actor: actor, TG: a.TGID, Chat: a.Chat, Thread: a.Thread, Card: q.Message.MessageID, Kind: kind}
				_ = b.setCardNotes(ctx, d, allNotes)
				if summary, sumErr := b.ctrl.Summary(ctx, actor, status.TaskID); sumErr == nil {
					body := withNotes(d.groupProgress(l, summary, status.QueuePosition, status.QueueLength, b.now()), allNotes)
					keys, keyErr := b.groupTaskKeys(ctx, d, summary.State.Terminal())
					if keyErr == nil {
						unlock := b.lockCard(d)
						if b.edit(ctx, a.Chat, q.Message.MessageID, body, keys) == nil {
							_ = b.setCard(ctx, d, q.Message.MessageID, body)
						}
						unlock()
					}
				}
				b.answerAsync(ctx, q.ID)
				return cleanErr
			}
			cardSess := &session{Actor: actor, TGID: a.TGID, ChatID: a.TGID, Key: "personal", lang: b.langOf(ctx, a.TGID), TaskID: status.TaskID}
			_ = b.bindPrivateProgressCard(ctx, cardSess, status)
			b.answerAsync(ctx, q.ID)
			var keys keyboard
			if name, nameErr := b.botName(ctx); nameErr == nil {
				keys = keyboard{{{Text: tr(l, lblDMOpen), URL: "https://t.me/" + name}}}
			}
			editErr := b.edit(ctx, a.Chat, q.Message.MessageID, withNotes(hb(tr(l, "✅ 已用个人额度开始测试"))+"\n"+tr(l, "进度与报告在私聊查看"), allNotes), keys)
			return errors.Join(cleanErr, editErr)
		}
		if reusedDraft {
			_ = b.ctrl.DiscardDraft(ctx, actor, staged.DraftID)
			staged.DraftID = ""
			staged.DraftRev = 0
			staged.DraftLaunchID = ""
			cat, _ = b.ctrl.LightCatalog(ctx, actor, quotaGroupID, staged.Backends)
		}
		_, _ = b.db.ExecContext(ctx, "DELETE FROM tg_launches WHERE id=? AND task=''", ln.ID)

		if req.RuleID != "" && len(req.Backends) == 0 {
			if text, ok := ruleBackendErrorText(l, submitErr); ok {
				b.answerAsync(ctx, q.ID)
				return errors.Join(cleanupSource(), b.edit(ctx, a.Chat, q.Message.MessageID, text, nil))
			}
		}
		var reqErr *control.RequestError
		if errors.As(submitErr, &reqErr) {
			if diag, ok := reqErr.Details.(control.DirectLaunchDiagnostics); ok {
				if diag.Valid == 0 && diag.Filtered == 0 {
					b.answerAsync(ctx, q.ID)
					return errors.Join(cleanupSource(), b.edit(ctx, a.Chat, q.Message.MessageID, formatInputFailure(l, previewFromDiagnostics(diag), nil), nil))
				}
				staged.ValidCount = diag.Valid
				staged.FilteredCount = diag.Filtered
				if diag.Valid > 0 && diag.Filtered == 0 {
					staged.CanClearFilter = true
				}
			}
		}
		if isParamLimitError(submitErr) {
			staged.CanResetParams = true
		}
		populateStagedFromRequest(&staged, req, cat)
		hint := b.directBlockHint(l, submitErr)
		if hint == "" {
			hint = groupLaunchError(l, submitErr)
		}
		staged.BlockHint = hint
		if err := b.saveGroupSource(ctx, a.Chat, sourceID, staged); err != nil {
			return err
		}
		_, _, _, expires, _ := b.readGroupSource(ctx, a.Chat, sourceID)
		b.answerAsync(ctx, q.ID)
		text, keys, err := b.renderGroupSourceCard(ctx, actor, a.TGID, a.Chat, a.Thread, sourceID, staged, expires, l)
		if err != nil {
			return err
		}
		return b.edit(ctx, a.Chat, q.Message.MessageID, text, keys)
	}

	if a.Command == "gs-run" {
		raw, command, source, err := b.claimGroupSource(ctx, a.Chat, sourceID)
		if err != nil {
			return err
		}
		if raw == "" {
			var existingTask string
			if b.db.QueryRowContext(ctx, "SELECT task FROM tg_launches WHERE chat=? AND thread=? AND card=?", a.Chat, a.Thread, q.Message.MessageID).Scan(&existingTask) == nil && existingTask != "" {
				return toast("✅ 任务已受理，进度见当前卡片")
			}
			b.answerAsync(ctx, q.ID)
			return b.closeGroupCard(ctx, a.Chat, q.Message.MessageID, b.expiredSourceText(ctx, l))
		}
		staged, err := decodeStagedGroupInput(raw)
		if err != nil {
			return err
		}
		if staged.MultiSelect && len(staged.Backends) == 0 {
			return toast("🖥 请至少选择 1 个在线后端")
		}
		staged.MultiSelect = false
		return runStaged(staged, command, source)
	}

	if a.Command == "gs-pick-backend" {
		raw, command, source, err := b.claimGroupSource(ctx, a.Chat, sourceID)
		if err != nil {
			return err
		}
		if raw == "" {
			// The original card may now carry a submitted task. An old
			// backend button must never turn it back into an expiry notice.
			if b.isDeliveryCard(ctx, a.Chat, q.Message.MessageID) {
				return toast("✅ 任务已受理，进度见当前卡片")
			}
			b.answerAsync(ctx, q.ID)
			return b.closeGroupCard(ctx, a.Chat, q.Message.MessageID, b.expiredSourceText(ctx, l))
		}
		staged, err := decodeStagedGroupInput(raw)
		if err != nil {
			return err
		}
		cat, cErr := b.ctrl.LightCatalog(ctx, actor, staged.effectiveGroupID(a.Chat), nil)
		if cErr != nil {
			return toast("❌ 暂时无法加载后端")
		}
		var target *control.BackendView
		for i := range cat.Backends {
			if cat.Backends[i].ID == extra {
				target = &cat.Backends[i]
				break
			}
		}
		if target == nil || target.State == model.BackendOffline {
			return toast("🔴 该后端当前离线，无法选择")
		}
		staged.Backends = []string{extra}
		staged.Overrides.Backends = nil
		staged.BlockHint = ""
		staged.AutoLaunch = false
		staged.MultiSelect = false
		return runStaged(staged, command, source)
	}

	staged, _, _, expires, err := b.readGroupSource(ctx, a.Chat, sourceID)
	if err != nil || expires <= b.now().Unix() {
		if err == nil {
			_, _ = b.takeGroupSource(ctx, a.Chat, sourceID, a.TGID, true)
			_ = b.closeGroupCard(ctx, a.Chat, q.Message.MessageID, b.expiredSourceText(ctx, l))
		}
		return toast(toastExpired)
	}

	switch a.Command {
	case "gs-back":
		b.answerAsync(ctx, q.ID)
		text, keys, err := b.renderGroupSourceCard(ctx, actor, a.TGID, a.Chat, a.Thread, sourceID, staged, expires, l)
		if err != nil {
			return err
		}
		return b.edit(ctx, a.Chat, q.Message.MessageID, text, keys)

	case "gs-cfg":
		b.answerAsync(ctx, q.ID)
		text, keys, err := b.renderGroupSourceAdjustCard(ctx, actor, a.TGID, a.Chat, a.Thread, sourceID, staged, l)
		if err != nil {
			return err
		}
		return b.edit(ctx, a.Chat, q.Message.MessageID, text, keys)

	case "gs-pick-preset":
		cat, err := b.scopedLightCatalog(ctx, actor, staged.effectiveGroupID(a.Chat), staged.Backends)
		if err != nil {
			return toast("❌ 暂时无法加载方案")
		}
		found := false
		for _, qp := range cat.QuickPresets {
			if qp.ID == extra && len(qp.Items) > 0 {
				staged.PresetKind, staged.PresetID, staged.PresetName = "quick", qp.ID, qp.Name
				staged.Preset = qp.ID
				staged.Items = nil
				staged.BlockHint = ""
				found = true
				break
			}
		}
		if !found {
			return toast("⛔ 当前后端不支持该方案")
		}
		if err := b.saveGroupSource(ctx, a.Chat, sourceID, staged); err != nil {
			return err
		}
		_ = b.answer(ctx, q.ID, tr(l, "✅ 已切换方案"))
		text, keys, err := b.renderGroupSourceCard(ctx, actor, a.TGID, a.Chat, a.Thread, sourceID, staged, expires, l)
		if err != nil {
			return err
		}
		return b.edit(ctx, a.Chat, q.Message.MessageID, text, keys)

	case "gs-pick-page":
		staged.BackendPage = atoi(extra)
		if err := b.saveGroupSource(ctx, a.Chat, sourceID, staged); err != nil {
			return err
		}
		b.answerAsync(ctx, q.ID)
		text, keys, err := b.renderGroupSourceCard(ctx, actor, a.TGID, a.Chat, a.Thread, sourceID, staged, expires, l)
		if err != nil {
			return err
		}
		return b.edit(ctx, a.Chat, q.Message.MessageID, text, keys)

	case "gs-toggle-multi":
		staged.MultiSelect = !staged.MultiSelect
		if !staged.MultiSelect && staged.AutoLaunch {
			staged.Backends = nil
		}
		if err := b.saveGroupSource(ctx, a.Chat, sourceID, staged); err != nil {
			return err
		}
		b.answerAsync(ctx, q.ID)
		text, keys, err := b.renderGroupSourceCard(ctx, actor, a.TGID, a.Chat, a.Thread, sourceID, staged, expires, l)
		if err != nil {
			return err
		}
		return b.edit(ctx, a.Chat, q.Message.MessageID, text, keys)

	case "gs-multi-toggle":
		cat, err := b.ctrl.LightCatalog(ctx, actor, staged.effectiveGroupID(a.Chat), nil)
		if err != nil {
			return toast("❌ 暂时无法加载后端")
		}
		var target *control.BackendView
		for i := range cat.Backends {
			if cat.Backends[i].ID == extra {
				target = &cat.Backends[i]
				break
			}
		}
		if target == nil {
			return toast("⌛ 后端已不可用")
		}
		next := filterOnlineBackends(staged.Backends, cat.Backends)
		if idx := slices.Index(next, extra); idx >= 0 {
			next = slices.Delete(next, idx, idx+1)
		} else {
			if target.State == model.BackendOffline {
				return toast("🔴 该后端当前离线，无法选择")
			}
			limit := maxBackendsOf(cat)
			if len(next) >= limit {
				if limit == 1 {
					next = []string{extra}
				} else {
					return toast(trf(l, "🖥 单次最多选择 %d 个后端", limit))
				}
			} else {
				next = append(next, extra)
			}
		}
		staged.Backends = next
		staged.Overrides.Backends = nil
		staged.BlockHint = ""
		staged.MultiSelect = true
		if err := b.saveGroupSource(ctx, a.Chat, sourceID, staged); err != nil {
			return err
		}
		b.answerAsync(ctx, q.ID)
		text, keys, err := b.renderGroupSourceCard(ctx, actor, a.TGID, a.Chat, a.Thread, sourceID, staged, expires, l)
		if err != nil {
			return err
		}
		return b.edit(ctx, a.Chat, q.Message.MessageID, text, keys)

	case "gs-presets":
		b.answerAsync(ctx, q.ID)
		text, keys, err := b.renderGroupSourcePresetsCard(ctx, actor, a.TGID, a.Chat, a.Thread, sourceID, staged, l)
		if err != nil {
			return err
		}
		return b.edit(ctx, a.Chat, q.Message.MessageID, text, keys)

	case "gs-set-quick":
		cat, err := b.ctrl.LightCatalog(ctx, actor, staged.effectiveGroupID(a.Chat), staged.Backends)
		if err != nil {
			return toast("❌ 暂时无法加载方案")
		}
		found := false
		for _, qp := range cat.QuickPresets {
			if qp.ID == extra && len(qp.Items) > 0 {
				staged.PresetKind, staged.PresetID, staged.PresetName = "quick", qp.ID, qp.Name
				staged.Preset = qp.ID
				staged.Items = nil
				staged.BlockHint = ""
				found = true
				break
			}
		}
		if !found {
			return toast("⛔ 当前后端不支持该方案")
		}
		if err := b.saveGroupSource(ctx, a.Chat, sourceID, staged); err != nil {
			return err
		}
		_ = b.answer(ctx, q.ID, tr(l, "✅ 已切换方案"))
		text, keys, err := b.renderGroupSourceAdjustCard(ctx, actor, a.TGID, a.Chat, a.Thread, sourceID, staged, l)
		if err != nil {
			return err
		}
		return b.edit(ctx, a.Chat, q.Message.MessageID, text, keys)

	case "gs-set-rule":
		cat, err := b.ctrl.LightCatalog(ctx, actor, staged.effectiveGroupID(a.Chat), nil)
		if err != nil {
			return toast("❌ 暂时无法加载规则")
		}
		found := false
		for _, r := range cat.Rules {
			if r.ID == extra {
				staged.PresetKind, staged.PresetID, staged.PresetName = "rule", r.ID, r.Name
				staged.Preset = r.ID
				staged.Items = nil
				staged.BlockHint = ""
				if rb := filterKnownBackends(r.Backends, cat.Backends); len(rb) > 0 {
					staged.Backends = rb
				}
				found = true
				break
			}
		}
		if !found {
			return toast("⌛ 规则已不存在")
		}
		if err := b.saveGroupSource(ctx, a.Chat, sourceID, staged); err != nil {
			return err
		}
		_ = b.answer(ctx, q.ID, tr(l, "✅ 已切换方案"))
		text, keys, err := b.renderGroupSourceAdjustCard(ctx, actor, a.TGID, a.Chat, a.Thread, sourceID, staged, l)
		if err != nil {
			return err
		}
		return b.edit(ctx, a.Chat, q.Message.MessageID, text, keys)

	case "gs-backends":
		b.answerAsync(ctx, q.ID)
		text, keys, err := b.renderGroupSourceBackendsCard(ctx, actor, a.TGID, a.Chat, a.Thread, sourceID, staged, l, atoi(extra))
		if err != nil {
			return err
		}
		return b.edit(ctx, a.Chat, q.Message.MessageID, text, keys)

	case "gs-toggle-backend":
		backendID, pageStr, _ := strings.Cut(extra, "|")
		cat, err := b.ctrl.LightCatalog(ctx, actor, staged.effectiveGroupID(a.Chat), nil)
		if err != nil {
			return toast("❌ 暂时无法加载后端")
		}
		var target *control.BackendView
		for i := range cat.Backends {
			if cat.Backends[i].ID == backendID {
				target = &cat.Backends[i]
				break
			}
		}
		if target == nil {
			return toast("⌛ 后端已不可用")
		}
		next := slices.Clone(staged.Backends)
		if idx := slices.Index(next, backendID); idx >= 0 {
			if len(next) <= 1 {
				return toast("🖥 请至少保留 1 个后端")
			}
			next = slices.Delete(next, idx, idx+1)
		} else {
			if target.State == model.BackendOffline {
				return toast("🔴 该后端当前离线，无法选择")
			}
			limit := maxBackendsOf(cat)
			if len(next) >= limit {
				if limit == 1 {
					next = []string{backendID}
				} else {
					return toast(trf(l, "🖥 单次最多选择 %d 个后端", limit))
				}
			} else {
				next = append(next, backendID)
			}
		}
		if len(filterOnlineBackends(next, cat.Backends)) == 0 {
			return toast("⛔ 至少保留 1 个在线后端")
		}
		staged.Backends = next
		staged.Overrides.Backends = nil
		staged.BlockHint = ""
		if err := b.saveGroupSource(ctx, a.Chat, sourceID, staged); err != nil {
			return err
		}
		b.answerAsync(ctx, q.ID)
		text, keys, err := b.renderGroupSourceBackendsCard(ctx, actor, a.TGID, a.Chat, a.Thread, sourceID, staged, l, atoi(pageStr))
		if err != nil {
			return err
		}
		return b.edit(ctx, a.Chat, q.Message.MessageID, text, keys)

	case "gs-toggle-quota":
		if staged.effectiveGroupID(a.Chat) != "" {
			if !b.hasPersonalAccess(ctx, actor) {
				return toast("🚫 你还没有个人测试权限，保持使用本群额度")
			}
			cat, err := b.ctrl.LightCatalog(ctx, actor, "", nil)
			if err != nil || !hasOnlineBackend(cat) {
				return toast("⛔ 个人空间暂无在线后端，保持使用本群额度")
			}
			staged.QuotaScope = "personal"
			if rb := filterOnlineBackends(staged.Backends, cat.Backends); len(rb) > 0 {
				staged.Backends = rb
			} else {
				staged.Backends = resolvedSpaceBackends(cat)
			}
			if staged.PresetKind == "rule" {
				pk, pid, pname, defItems := defaultSpacePreset(cat)
				staged.PresetKind, staged.PresetID, staged.PresetName = pk, pid, pname
				if pk == "custom" {
					staged.Preset = ""
					staged.Items = defItems
				} else {
					staged.Preset = pid
					staged.Items = nil
				}
			}
			staged.BlockHint = ""
			_ = b.answer(ctx, q.ID, tr(l, "✅ 已切换为个人额度"))
		} else {
			cat, err := b.ctrl.LightCatalog(ctx, actor, groupID, nil)
			if err != nil || !hasOnlineBackend(cat) {
				return toast("⛔ 本群暂无在线后端")
			}
			staged.QuotaScope = "group"
			if rb := filterOnlineBackends(staged.Backends, cat.Backends); len(rb) > 0 {
				staged.Backends = rb
			} else {
				staged.Backends = resolvedSpaceBackends(cat)
			}
			if staged.PresetKind == "rule" {
				pk, pid, pname, defItems := defaultSpacePreset(cat)
				staged.PresetKind, staged.PresetID, staged.PresetName = pk, pid, pname
				if pk == "custom" {
					staged.Preset = ""
					staged.Items = defItems
				} else {
					staged.Preset = pid
					staged.Items = nil
				}
			}
			staged.BlockHint = ""
			_ = b.answer(ctx, q.ID, tr(l, "✅ 已切换为本群额度"))
		}
		if err := b.saveGroupSource(ctx, a.Chat, sourceID, staged); err != nil {
			return err
		}
		if staged.AutoLaunch || staged.MultiSelect || len(staged.Backends) == 0 {
			text, keys, err := b.renderGroupSourceCard(ctx, actor, a.TGID, a.Chat, a.Thread, sourceID, staged, expires, l)
			if err != nil {
				return err
			}
			return b.edit(ctx, a.Chat, q.Message.MessageID, text, keys)
		}
		text, keys, err := b.renderGroupSourceAdjustCard(ctx, actor, a.TGID, a.Chat, a.Thread, sourceID, staged, l)
		if err != nil {
			return err
		}
		return b.edit(ctx, a.Chat, q.Message.MessageID, text, keys)

	case "gs-clear-filter":
		staged.Overrides.Include = ""
		staged.Overrides.Exclude = ""
		staged.IgnorePrefFilter = true
		staged.CanClearFilter = false
		staged.BlockHint = ""
		if staged.ValidCount > 0 {
			staged.FilteredCount = staged.ValidCount
		}
		if err := b.saveGroupSource(ctx, a.Chat, sourceID, staged); err != nil {
			return err
		}
		_ = b.answer(ctx, q.ID, "")
		text, keys, err := b.renderGroupSourceCard(ctx, actor, a.TGID, a.Chat, a.Thread, sourceID, staged, expires, l)
		if err != nil {
			return err
		}
		return b.edit(ctx, a.Chat, q.Message.MessageID, text, keys)

	case "gs-reset-params":
		staged.Overrides.Duration = 0
		staged.Overrides.Thread = 0
		staged.Overrides.SortBy = ""
		staged.IgnorePrefParams = true
		staged.CanResetParams = false
		staged.BlockHint = ""
		if err := b.saveGroupSource(ctx, a.Chat, sourceID, staged); err != nil {
			return err
		}
		_ = b.answer(ctx, q.ID, "")
		text, keys, err := b.renderGroupSourceCard(ctx, actor, a.TGID, a.Chat, a.Thread, sourceID, staged, expires, l)
		if err != nil {
			return err
		}
		return b.edit(ctx, a.Chat, q.Message.MessageID, text, keys)
	}
	return toast("⌛ 未知操作")
}
