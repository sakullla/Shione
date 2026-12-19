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
	"sync"
	"time"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/diagnostics"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/report"
)

const (
	inviteTTL        = 15 * time.Minute
	inviteClaimLease = 2 * time.Minute

	inviteStateOpen           = "open"
	inviteStateClaimed        = "claimed"
	inviteStatePendingConfirm = "pending_confirm"
	inviteStateSubmitted      = "submitted"
	inviteStateCanceled       = "canceled"
	inviteStateExpired        = "expired"
)

type inviteRecord struct {
	ID                  string
	Recipient           int64 // 0 = open FCFS, >0 = targeted TG user ID
	Expires             int64
	Claimed             int64 // legacy compat: 0 open, >0 lease, -1 consumed, -2 committing
	SponsorName         string
	RecipientName       string
	GroupTitle          string
	ClaimedBy           int64
	ClaimGeneration     int64
	DraftConfig         string
	ClaimedName         string
	ClaimExpires        int64
	PresetKind          string // "quick", "rule", "custom"
	PresetID            string
	PresetName          string
	AllowPick           bool
	Backends            []string
	Items               []string
	RequireConfirm      bool
	PersonalGroupReport bool
	State               string
	DraftID             string
	DraftRev            int
	DraftNodes          int
	TaskID              string
	InviteeChat         int64
	CardSyncedState     string
}

type inviteAccessError struct {
	Code           string
	Message        string
	ClaimExpiresAt *time.Time
}

func (e *inviteAccessError) Error() string { return e.Message }

const inviteColumns = inviteInsertColumns + ",claim_generation,draft_config"
const inviteInsertColumns = `id,recipient,expires,claimed,sponsor_name,recipient_name,group_title,claimed_by,claimed_name,claim_expires,preset_kind,preset_id,preset_name,allow_pick,backends,items,require_confirm,personal_group_report,state,draft_id,draft_rev,draft_nodes,task_id,invitee_chat,card_synced_state`

func scanInvite(row interface{ Scan(...any) error }) (inviteRecord, error) {
	var inv inviteRecord
	var allowPick, reqConfirm, personalReport int
	var backendsRaw, itemsRaw string
	err := row.Scan(
		&inv.ID, &inv.Recipient, &inv.Expires, &inv.Claimed,
		&inv.SponsorName, &inv.RecipientName, &inv.GroupTitle,
		&inv.ClaimedBy, &inv.ClaimedName, &inv.ClaimExpires,
		&inv.PresetKind, &inv.PresetID, &inv.PresetName,
		&allowPick, &backendsRaw, &itemsRaw,
		&reqConfirm, &personalReport,
		&inv.State, &inv.DraftID, &inv.DraftRev, &inv.DraftNodes,
		&inv.TaskID, &inv.InviteeChat, &inv.CardSyncedState, &inv.ClaimGeneration, &inv.DraftConfig,
	)
	if err != nil {
		return inviteRecord{}, err
	}
	inv.AllowPick = allowPick != 0
	inv.RequireConfirm = reqConfirm != 0
	inv.PersonalGroupReport = personalReport != 0
	if inv.State == "" {
		inv.State = inviteStateOpen
	}
	_ = json.Unmarshal([]byte(backendsRaw), &inv.Backends)
	_ = json.Unmarshal([]byte(itemsRaw), &inv.Items)
	return inv, nil
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func encodeStringSlice(v []string) string {
	if len(v) == 0 {
		return "[]"
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return "[]"
	}
	return string(raw)
}

func (b *Bot) readInvite(ctx context.Context, id string) (inviteRecord, launch, error) {
	inv, err := scanInvite(b.db.QueryRowContext(ctx, "SELECT "+inviteColumns+" FROM tg_invites WHERE id=?", id))
	if err != nil {
		return inviteRecord{}, launch{}, err
	}
	l, err := b.readLaunch(ctx, id)
	if err != nil {
		return inv, launch{}, err
	}
	return inv, l, nil
}

func (b *Bot) inviteByTask(ctx context.Context, taskID string) (inviteRecord, launch, bool) {
	if taskID == "" {
		return inviteRecord{}, launch{}, false
	}
	inv, err := scanInvite(b.db.QueryRowContext(ctx, "SELECT "+inviteColumns+" FROM tg_invites WHERE task_id=?", taskID))
	if err != nil {
		return inviteRecord{}, launch{}, false
	}
	l, err := b.readLaunch(ctx, inv.ID)
	if err != nil {
		return inv, launch{}, false
	}
	return inv, l, true
}

func (b *Bot) insertInvite(ctx context.Context, inv inviteRecord) error {
	if inv.State == "" {
		inv.State = inviteStateOpen
	}
	_, err := b.db.ExecContext(ctx, `INSERT INTO tg_invites(`+inviteInsertColumns+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING`,
		inv.ID, inv.Recipient, inv.Expires, inv.Claimed,
		inv.SponsorName, inv.RecipientName, inv.GroupTitle,
		inv.ClaimedBy, inv.ClaimedName, inv.ClaimExpires,
		inv.PresetKind, inv.PresetID, inv.PresetName,
		boolInt(inv.AllowPick), encodeStringSlice(inv.Backends), encodeStringSlice(inv.Items),
		boolInt(inv.RequireConfirm), boolInt(inv.PersonalGroupReport),
		inv.State, inv.DraftID, inv.DraftRev, inv.DraftNodes,
		inv.TaskID, inv.InviteeChat, inv.CardSyncedState,
	)
	return err
}

func (b *Bot) updateInviteConfig(ctx context.Context, inv inviteRecord) error {
	return saveInviteConfig(ctx, b.db, inv)
}

func saveInviteConfig(ctx context.Context, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, inv inviteRecord) error {
	res, err := db.ExecContext(ctx, `UPDATE tg_invites SET claim_generation=claim_generation+1,recipient=?,recipient_name=?,claimed_by=?,claimed_name=?,claim_expires=?,preset_kind=?,preset_id=?,preset_name=?,allow_pick=?,backends=?,items=?,require_confirm=?,personal_group_report=?,state=?,draft_id='',draft_rev=0,draft_nodes=0 WHERE id=? AND state IN (?,?) AND claimed<>-2 AND claim_generation=? AND draft_id=? AND draft_rev=?`,
		inv.Recipient, inv.RecipientName, inv.ClaimedBy, inv.ClaimedName, inv.ClaimExpires,
		inv.PresetKind, inv.PresetID, inv.PresetName,
		boolInt(inv.AllowPick), encodeStringSlice(inv.Backends), encodeStringSlice(inv.Items),
		boolInt(inv.RequireConfirm), boolInt(inv.PersonalGroupReport), inv.State, inv.ID,
		inviteStateOpen, inviteStateClaimed, inv.ClaimGeneration, inv.DraftID, inv.DraftRev,
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return inviteChanged()
	}
	return nil
}

// The billing scope and invite configuration must advance together. A new
// preview may have arrived while checking the destination catalog.
func (b *Bot) switchInviteQuota(ctx context.Context, ln launch, inv inviteRecord, toGroup string) error {
	tx, err := b.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE tg_launches SET group_id=? WHERE id=? AND actor=? AND group_id=? AND task='' AND expires>?`, toGroup, ln.ID, ln.Actor, ln.GroupID, b.now().Unix())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return inviteChanged()
	}
	if err = saveInviteConfig(ctx, tx, inv); err != nil {
		return err
	}
	return tx.Commit()
}

func inviteChanged() error {
	return &inviteAccessError{Code: "conflict", Message: "邀请已处理或状态已变更"}
}

// A late preview can share a continuation with a newer claimant. Only remove
// the exact unsubmitted draft created by the superseded operation.
func (b *Bot) dropInviteDraft(ctx context.Context, actor, id, draft string) {
	if draft == "" {
		return
	}
	_, _ = b.db.ExecContext(context.WithoutCancel(ctx), `DELETE FROM drafts WHERE actor=? AND id=? AND task_id='' AND json_extract(snapshot,'$.Request.continuation_id')=? AND NOT EXISTS(SELECT 1 FROM tg_invites WHERE id=? AND draft_id=?)`, actor, draft, id, id, draft)
}

func (b *Bot) clearInviteActiveSlots(ctx context.Context, id string) {
	if id == "" {
		return
	}
	_, _ = b.db.ExecContext(ctx, "DELETE FROM tg_active WHERE slot=? OR slot LIKE ?", "invite_"+id, "invite_%_"+id)
}

func (b *Bot) clearInviteActiveSlotForUser(ctx context.Context, tg int64, id string) error {
	if tg <= 0 || id == "" {
		return nil
	}
	_, err := b.db.ExecContext(ctx, "DELETE FROM tg_active WHERE tgid=? AND (slot=? OR slot LIKE ?)", tg, "invite_"+id, "invite_%_"+id)
	return err
}

func (b *Bot) syncCanceledInviteCard(ctx context.Context, id string) {
	inv, ln, err := b.readInvite(ctx, id)
	if err != nil || ln.Chat >= 0 || inv.State != inviteStateCanceled || inv.CardSyncedState == inviteStateCanceled {
		return
	}
	b.clearInviteActiveSlots(ctx, id)
	_ = b.syncGroupInviteCard(ctx, ln, inv, b.langOf(ctx, ln.TGID))
}

func displayUserName(u *User) string {
	if u == nil {
		return ""
	}
	name := strings.TrimSpace(strings.TrimSpace(u.FirstName) + " " + strings.TrimSpace(u.LastName))
	if name != "" {
		return name
	}
	if u.Username != "" {
		return "@" + u.Username
	}
	if u.ID > 0 {
		return strconv.FormatInt(u.ID, 10)
	}
	return ""
}

func userMention(tgID int64, name string) string {
	label := strings.TrimSpace(name)
	if label == "" && tgID > 0 {
		label = strconv.FormatInt(tgID, 10)
	}
	if tgID > 0 {
		return fmt.Sprintf(`<a href="tg://user?id=%d">%s</a>`, tgID, esc(label))
	}
	return esc(label)
}

func quickPresetIcon(id string) string {
	switch id {
	case "fast":
		return "⚡"
	case "unlock":
		return "🎬"
	case "speed":
		return "🚀"
	case "uspeed":
		return "⬆️"
	case "topology":
		return "🌐"
	case "full":
		return "🌈"
	default:
		return "🧪"
	}
}

func localizedPresetLabel(l lang, kind, id, name string) string {
	if kind == "custom" {
		if name != "" {
			return tr(l, name)
		}
		return tr(l, "自定义检测项")
	}
	if kind == "quick" {
		if name != "" {
			return tr(l, name)
		}
		switch id {
		case "fast":
			return tr(l, "极速连通")
		case "unlock":
			return tr(l, "全量解锁")
		case "speed":
			return tr(l, "带宽测速")
		case "uspeed":
			return tr(l, "上传测速")
		case "topology":
			return tr(l, "拓扑分析")
		case "full":
			return tr(l, "全量综合")
		}
	}
	if name != "" {
		return name
	}
	return tr(l, "默认方案")
}

// invitePayloadParts extracts the 20-char invite ID and any legacy mode prefix
// from deep-link payloads ("<id>" or "<mode>_<id>"). Because nonce() uses
// base64url which may contain '_', split by the fixed 20-byte tail length.
func invitePayloadParts(payload string) (id, legacyMode string) {
	if len(payload) > 21 && payload[len(payload)-21] == '_' {
		return payload[len(payload)-20:], payload[:len(payload)-21]
	}
	return payload, ""
}

func inviteFilter(l lang, tokens []string) (model.Filter, error) {
	var f model.Filter
	if len(tokens) > 2 {
		return f, errors.New(tr(l, "筛选格式：[包含] [排除]，仅排除时用 * 占位。"))
	}
	for i, dst := range []*string{&f.IncludeRegex, &f.ExcludeRegex} {
		if i < len(tokens) && !emptyFilterToken(tokens[i]) {
			pattern, err := koipyRegex(l, tokens[i])
			if err != nil {
				return f, err
			}
			*dst = pattern
		}
	}
	return f, nil
}

// An optional leading items= list leaves the two positional node filters intact.
func inviteOptions(catalog control.CatalogView, lg lang, tokens []string) (model.Filter, []string, error) {
	var items []string
	if raw, ok := strings.CutPrefix(firstField(tokens), "items="); ok {
		names := parseList([]string{raw})
		if len(names) == 0 {
			return model.Filter{}, nil, errors.New(tr(lg, "请在 items= 后填写检测项 ID，用逗号分隔。"))
		}
		for _, name := range names {
			item, ok := offeredItem(catalog.Items, name)
			if !ok {
				return model.Filter{}, nil, errors.New(trf(lg, "❓ 未知检测项：%s", name))
			}
			if !item.Enabled {
				return model.Filter{}, nil, errors.New(trf(lg, "⛔ %s 当前不可用", itemLabel(lg, item)))
			}
			if !slices.Contains(items, item.ID) {
				items = append(items, item.ID)
			}
		}
		tokens = tokens[1:]
	}
	filter, err := inviteFilter(lg, tokens)
	return filter, items, err
}

func (b *Bot) createFilteredInvite(ctx context.Context, l launch, filter model.Filter, items []string) error {
	if err := b.createLaunch(ctx, l); err != nil || filter.Empty() && len(items) == 0 {
		return err
	}
	return b.saveSession(ctx, &session{Key: l.ID, Actor: l.Actor, TGID: l.TGID, ChatID: l.TGID, GroupID: l.GroupID, Launch: l.ID, Filter: filter, Items: items}, false)
}

func pickDefaultQuickPreset(cat control.CatalogView) (kind, id, name string) {
	for _, preferred := range []string{"fast", "speed", "unlock", "topology", "full"} {
		for _, qp := range cat.QuickPresets {
			if qp.ID == preferred && len(qp.Items) > 0 {
				return "quick", qp.ID, qp.Name
			}
		}
	}
	for _, qp := range cat.QuickPresets {
		if len(qp.Items) > 0 {
			return "quick", qp.ID, qp.Name
		}
	}
	return "quick", "full", "全量综合"
}

func onlineBackendsFromCatalog(cat control.CatalogView) []string {
	return resolvedSpaceBackends(cat)
}

func backendNamesSummary(cat control.CatalogView, ids []string) string {
	names := make(map[string]string, len(cat.Backends))
	for _, bk := range cat.Backends {
		n := bk.Name
		if n == "" {
			n = bk.ID
		}
		names[bk.ID] = n
	}
	if len(ids) == 0 {
		ids = resolvedSpaceBackends(cat)
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if n := names[id]; n != "" {
			out = append(out, n)
		} else {
			out = append(out, id)
		}
	}
	if len(out) == 0 {
		return "-"
	}
	return strings.Join(out, ", ")
}

// groupOnboardingCard explains why a group command cannot run (group not
// allocated or disabled, membership not verifiable, member not whitelisted).
// Messages in sensitive carry subscriptions: they are deleted right away and
// the sender is told privately when the bot cannot delete them. A full card is
// shown once per group (group-wide reasons) or per member (member reasons)
// within groupNoticeQuiet. Inside that window a group-wide reason only removes
// the command, while a member still gets a short self-deleting reply so every
// retry has feedback.
func (b *Bot) groupOnboardingCard(ctx context.Context, m *Message, l lang, reqErr error, sensitive []int64) error {
	for _, msg := range sensitive {
		if err := b.queueSensitiveDelete(ctx, m.Chat.ID, msg, sourceAuthor(m, msg)); err != nil {
			return err
		}
	}
	cleanCommand := func(delay time.Duration) error {
		if slices.Contains(sensitive, m.MessageID) {
			return nil
		}
		if delay <= 0 {
			return b.queueGroupCommand(ctx, m.Chat.ID, m.MessageID, m.From.ID)
		}
		return b.scheduleBotDelete(ctx, m.Chat.ID, m.MessageID, delay)
	}
	key, memberReason := groupNoticeKey(m.Chat.ID, m.From.ID, reqErr)
	stamp, ok := b.allowGroupNotice(key)
	groupID := strconv.FormatInt(m.Chat.ID, 10)
	reason := tr(l, "当前群暂不可用，或暂时无法核实成员身份")
	guide := tr(l, "管理员请登录 Web 管理后台「群组分配」，添加上述群 ID 并启用后端与额度。")
	switch {
	case control.IsCode(reqErr, control.CodeNotFound):
		reason = tr(l, "本群尚未在管理后台分配")
		guide = tr(l, "管理员请登录 Web 管理后台「群组分配」，填入上方群 ID 并分配后端与额度。")
	case errors.Is(reqErr, control.ErrMembershipUnavailable):
		reason = tr(l, "暂时无法核实你的群成员身份")
		guide = tr(l, "请稍后重试，或确认机器人已在群内且网络连接正常。")
	case reqErr != nil && strings.Contains(reqErr.Error(), "group is disabled"):
		reason = tr(l, "本群已被停用或群策略已关闭")
		guide = tr(l, "管理员请登录 Web 管理后台「群组策略」重新启用本群。")
	case reqErr != nil && strings.Contains(reqErr.Error(), "group policy does not grant access"):
		reason = tr(l, "本群已开启白名单，你的账号暂未在允许名单中")
		guide = tr(l, "请联系群管理员在 Web 管理后台「群组策略」将你加入白名单。")
	}
	if !ok {
		if !memberReason {
			return cleanCommand(0)
		}
		short := "🚫 " + esc(reason) + "\n" + esc(guide)
		if err := b.sendGroupNotice(ctx, m, short, nil); err != nil {
			return err
		}
		return cleanCommand(transientNoticeLife)
	}
	lines := []string{
		fact(l, "群组 ID", hcode(groupID)),
		fact(l, "原因", esc(reason)),
		fact(l, "指引", esc(guide)),
	}
	text := hb(tr(l, "🚫 本群暂未开通测试")) + "\n<blockquote>" + strings.Join(lines, "\n") + "</blockquote>"
	if err := b.sendGroupNotice(ctx, m, text, nil); err != nil {
		// Nothing was shown: the next trigger may try again.
		b.releaseGroupNotice(key, stamp)
		return err
	}
	return cleanCommand(transientNoticeLife)
}

type groupInviteSeed struct {
	Overrides testOverrides
	Preset    string
	Notes     []string
}

func (b *Bot) startGroupInvite(ctx context.Context, m *Message, actor string, g control.Group, l lang, inviteReply bool, rawArgs string) error {
	return b.startGroupInviteWithSeed(ctx, m, actor, g, l, inviteReply, rawArgs, groupInviteSeed{})
}

func (b *Bot) startGroupInviteWithSeed(ctx context.Context, m *Message, actor string, g control.Group, l lang, inviteReply bool, rawArgs string, seed groupInviteSeed) error {
	if looksImportable(rawArgs) {
		if err := b.queueSensitiveDelete(ctx, m.Chat.ID, m.MessageID, m.From.ID); err != nil {
			return err
		}
		_, err := b.client.sendCard(ctx, m.Chat.ID, m.ThreadID, tr(l, "❌ 请检查命令参数，订阅或配置请在私聊提交。"), nil)
		return err
	}
	groupID := strconv.FormatInt(m.Chat.ID, 10)
	quotaGroupID := groupID
	var fallbackNotes []string
	cat, err := b.ctrl.LightCatalog(ctx, actor, groupID, nil)
	if err != nil {
		msg := groupLaunchError(l, err)
		_, e := b.client.replyCard(ctx, m.Chat.ID, m.ThreadID, msg, nil, m.MessageID)
		return e
	}
	backends := resolvedSpaceBackends(cat)
	if !hasOnlineBackend(cat) {
		// Group has no usable backend: automatically fall back to personal
		// quota when the initiator has an online personal backend.
		if b.hasPersonalAccess(ctx, actor) {
			if pCat, pErr := b.ctrl.LightCatalog(ctx, actor, "", nil); pErr == nil && hasOnlineBackend(pCat) {
				quotaGroupID = ""
				cat = pCat
				backends = resolvedSpaceBackends(pCat)
				fallbackNotes = append(fallbackNotes, tr(l, "ℹ️ 本群暂无可用执行节点，已自动使用个人额度"))
			}
		}
		if !hasOnlineBackend(cat) {
			// Say why: nothing allocated, not enabled in the group, or offline.
			state := cat.BackendState
			if state == "" || state == control.CatalogBackendsOK {
				state = control.CatalogBackendsOffline
			}
			return b.replyNoBackend(ctx, m, actor, groupID, state, l)
		}
	}

	tokens := splitArgs(rawArgs)
	isOpen := false
	presetToken := seed.Preset
	var rest []string
	for _, tok := range tokens {
		if len(rest) == 0 && strings.EqualFold(tok, "open") && !isOpen {
			isOpen = true
			continue
		}
		if len(rest) == 0 && strings.HasPrefix(tok, "#") && presetToken == "" {
			presetToken = strings.TrimPrefix(tok, "#")
			continue
		}
		rest = append(rest, tok)
	}
	if seed.Preset != "" && len(rest) > 0 && (strings.EqualFold(rest[0], seed.Preset) || strings.EqualFold(rest[0], "#"+seed.Preset)) {
		rest = rest[1:]
	}

	ln := launch{ID: nonce(), Actor: actor, TGID: m.From.ID, Chat: m.Chat.ID, Thread: m.ThreadID, GroupID: quotaGroupID}
	filter, items, err := inviteOptions(cat, l, rest)
	if err != nil {
		_, e := b.client.replyCard(ctx, m.Chat.ID, m.ThreadID, esc(err.Error()), nil, m.MessageID)
		return e
	}
	if filter.IncludeRegex == "" && seed.Overrides.Include != "" {
		filter.IncludeRegex = seed.Overrides.Include
	}
	if filter.ExcludeRegex == "" && seed.Overrides.Exclude != "" {
		filter.ExcludeRegex = seed.Overrides.Exclude
	}
	if len(seed.Overrides.Backends) > 0 {
		ids, unknown := resolveBackendTokens(cat.Backends, seed.Overrides.Backends)
		if unknown != "" {
			_, e := b.client.replyCard(ctx, m.Chat.ID, m.ThreadID, esc(trf(l, "❓ 未知后端：%s", unknown)), nil, m.MessageID)
			return e
		}
		if limit := maxBackendsOf(cat); len(ids) > limit {
			_, e := b.client.replyCard(ctx, m.Chat.ID, m.ThreadID, esc(trf(l, "❌ 单次测试最多 %d 个后端，已指定 %d 个", limit, len(ids))), nil, m.MessageID)
			return e
		}
		if len(ids) > 0 {
			backends = ids
		}
	}

	presetKind, presetID, presetName, defaultItems := defaultSpacePreset(cat)
	if len(items) > 0 {
		presetKind = "custom"
		presetID = "custom"
		presetName = "自定义检测项"
	} else if presetToken != "" {
		resolved := resolvePresetToken(cat, presetToken)
		if !resolved.Found && quotaGroupID != "" && b.hasPersonalOnlineBackend(ctx, actor) {
			if pCat, pErr := b.ctrl.LightCatalog(ctx, actor, "", nil); pErr == nil {
				if pRes := resolvePresetToken(pCat, presetToken); pRes.Found {
					quotaGroupID = ""
					ln.GroupID = ""
					cat = pCat
					backends = resolvedSpaceBackends(pCat)
					resolved = pRes
				}
			}
		}
		if !resolved.Found {
			_, e := b.client.replyCard(ctx, m.Chat.ID, m.ThreadID, trf(l, "❓ 未找到方案：%s · 可直接发送 %s 并在卡片中点击「调整」切换", esc(presetToken), hcode("/invite")), nil, m.MessageID)
			return e
		}
		if resolved.Kind == "quick" {
			if len(resolved.Quick.Items) == 0 {
				_, e := b.client.replyCard(ctx, m.Chat.ID, m.ThreadID, tr(l, "⛔ 当前后端不支持所选方案，请切换其他方案"), nil, m.MessageID)
				return e
			}
			presetKind, presetID, presetName = "quick", resolved.Quick.ID, resolved.Quick.Name
		} else {
			presetKind, presetID, presetName = "rule", resolved.Rule.ID, resolved.Rule.Name
			if rb := filterKnownBackends(resolved.Rule.Backends, cat.Backends); len(rb) > 0 {
				backends = rb
			}
		}
	} else if presetKind == "custom" && len(defaultItems) > 0 {
		items = defaultItems
	}

	sponsorName := displayUserName(m.From)
	recipient := m.From.ID
	recipientName := sponsorName
	if isOpen {
		recipient = 0
		recipientName = ""
	} else if inviteReply && m.ReplyTo != nil && m.ReplyTo.From != nil {
		recipient = m.ReplyTo.From.ID
		recipientName = displayUserName(m.ReplyTo.From)
	}
	groupTitle := strings.TrimSpace(m.Chat.Title)
	if groupTitle == "" {
		groupTitle = strings.TrimSpace(g.Name)
	}
	if groupTitle == "" {
		groupTitle = groupID
	}

	if err = b.createFilteredInvite(ctx, ln, filter, items); err != nil {
		return err
	}
	inv := inviteRecord{
		ID:            ln.ID,
		Recipient:     recipient,
		Expires:       b.now().Add(inviteTTL).Unix(),
		SponsorName:   sponsorName,
		RecipientName: recipientName,
		GroupTitle:    groupTitle,
		PresetKind:    presetKind,
		PresetID:      presetID,
		PresetName:    presetName,
		AllowPick:     true,
		Backends:      backends,
		Items:         items,
		State:         inviteStateOpen,
	}
	if err = b.insertInvite(ctx, inv); err != nil {
		return err
	}
	text, keys, err := b.renderGroupInviteCard(ctx, ln, inv, l, cat)
	if err != nil {
		return err
	}
	notes := append(fallbackNotes, seed.Notes...)
	text = withNotes(text, notes)
	msg, err := b.client.replyCard(ctx, ln.Chat, ln.Thread, text, keys, m.MessageID)
	if err != nil {
		return err
	}
	if _, err = b.db.ExecContext(ctx, "UPDATE tg_launches SET card=? WHERE id=?", msg.MessageID, ln.ID); err != nil {
		return err
	}
	return b.queueGroupCommand(ctx, m.Chat.ID, m.MessageID, m.From.ID)
}

// startGroupInviteFromCallback creates a unified modern group test/invitation
// card when the initiator taps "新测试" on a terminal group task card.
func (b *Bot) startGroupInviteFromCallback(ctx context.Context, q *CallbackQuery, a actionRecord, actor string, g control.Group, l lang) error {
	groupID := strconv.FormatInt(a.Chat, 10)
	quotaGroupID := groupID
	var fallbackNotes []string
	cat, err := b.ctrl.LightCatalog(ctx, actor, groupID, nil)
	if err != nil {
		msg := groupLaunchError(l, err)
		_, e := b.client.sendCard(ctx, a.Chat, a.Thread, msg, nil)
		return e
	}
	backends := resolvedSpaceBackends(cat)
	if !hasOnlineBackend(cat) {
		if b.hasPersonalAccess(ctx, actor) {
			if pCat, pErr := b.ctrl.LightCatalog(ctx, actor, "", nil); pErr == nil && hasOnlineBackend(pCat) {
				quotaGroupID = ""
				cat = pCat
				backends = resolvedSpaceBackends(pCat)
				fallbackNotes = append(fallbackNotes, tr(l, "ℹ️ 本群暂无可用执行节点，已自动使用个人额度"))
			}
		}
		if !hasOnlineBackend(cat) {
			state := cat.BackendState
			if state == "" || state == control.CatalogBackendsOK {
				state = control.CatalogBackendsOffline
			}
			text, keys := b.noBackendCard(ctx, actor, groupID, state, l)
			_, e := b.client.sendCard(ctx, a.Chat, a.Thread, text, keys)
			return e
		}
	}

	presetKind, presetID, presetName, defaultItems := defaultSpacePreset(cat)
	var invItems []string
	if presetKind == "custom" && len(defaultItems) > 0 {
		invItems = defaultItems
	}
	sponsorName := displayUserName(q.From)
	if sponsorName == "" {
		sponsorName = strconv.FormatInt(a.TGID, 10)
	}
	groupTitle := strings.TrimSpace(g.Name)
	if groupTitle == "" && q.Message != nil {
		groupTitle = strings.TrimSpace(q.Message.Chat.Title)
	}
	if groupTitle == "" {
		groupTitle = groupID
	}
	ln := launch{ID: nonce(), Actor: actor, TGID: a.TGID, Chat: a.Chat, Thread: a.Thread, GroupID: quotaGroupID}
	if err = b.createLaunch(ctx, ln); err != nil {
		return err
	}
	inv := inviteRecord{
		ID:            ln.ID,
		Recipient:     a.TGID,
		Expires:       b.now().Add(inviteTTL).Unix(),
		SponsorName:   sponsorName,
		RecipientName: sponsorName,
		GroupTitle:    groupTitle,
		PresetKind:    presetKind,
		PresetID:      presetID,
		PresetName:    presetName,
		AllowPick:     true,
		Backends:      backends,
		Items:         invItems,
		State:         inviteStateOpen,
	}
	if err = b.insertInvite(ctx, inv); err != nil {
		return err
	}
	text, keys, err := b.renderGroupInviteCard(ctx, ln, inv, l, cat)
	if err != nil {
		return err
	}
	text = withNotes(text, fallbackNotes)
	msg, err := b.client.sendCard(ctx, ln.Chat, ln.Thread, text, keys)
	if err != nil {
		return err
	}
	_, err = b.db.ExecContext(ctx, "UPDATE tg_launches SET card=? WHERE id=?", msg.MessageID, ln.ID)
	return err
}

// inviteCard keeps chooseGroup fallback compatible with the redesigned invitation flow.
func (b *Bot) inviteCard(ctx context.Context, l launch, lg lang, recipient int64, origin ...int64) error {
	cat, err := b.ctrl.LightCatalog(ctx, l.Actor, l.GroupID, nil)
	if err != nil {
		return err
	}
	presetKind, presetID, presetName, defaultItems := defaultSpacePreset(cat)
	var invItems []string
	if presetKind == "custom" && len(defaultItems) > 0 {
		invItems = defaultItems
	}
	backends := resolvedSpaceBackends(cat)
	groupTitle := l.GroupID
	if l.Chat < 0 {
		if g, gErr := b.ctrl.Group(ctx, strconv.FormatInt(l.Chat, 10)); gErr == nil && g.Name != "" {
			groupTitle = g.Name
		}
	}
	inv := inviteRecord{
		ID:          l.ID,
		Recipient:   recipient,
		Expires:     b.now().Add(inviteTTL).Unix(),
		SponsorName: strconv.FormatInt(l.TGID, 10),
		GroupTitle:  groupTitle,
		PresetKind:  presetKind,
		PresetID:    presetID,
		PresetName:  presetName,
		AllowPick:   true,
		Backends:    backends,
		Items:       invItems,
		State:       inviteStateOpen,
	}
	if err := b.insertInvite(ctx, inv); err != nil {
		return err
	}
	text, keys, err := b.renderGroupInviteCard(ctx, l, inv, lg, cat)
	if err != nil {
		return err
	}
	if l.Card > 0 {
		return b.edit(ctx, l.Chat, l.Card, text, keys)
	}
	msg, err := b.client.replyCard(ctx, l.Chat, l.Thread, text, keys, origin...)
	if err == nil {
		_, err = b.db.ExecContext(ctx, "UPDATE tg_launches SET card=? WHERE id=?", msg.MessageID, l.ID)
	}
	return err
}

func (b *Bot) inviteQuotaDisplay(ctx context.Context, l lang, chatID int64, groupID string) string {
	if chatID >= 0 {
		return quotaLabel(l, groupID)
	}
	kind := "group"
	if groupID == "" {
		kind = "group_personal"
	}
	public, auto, reason := b.groupImagePolicy(ctx, delivery{Chat: chatID, Kind: kind})
	if !auto && reason == "" {
		return quotaLabel(l, groupID) + " · " + tr(l, "发图策略待核实")
	}
	if groupID == "" {
		if auto {
			return tr(l, "个人额度 · 群内直出图")
		}
		return tr(l, "个人额度 · 私聊看图")
	}
	switch {
	case auto:
		return tr(l, "本群额度 · 群内直出图")
	case public:
		return tr(l, "本群额度 · 群内按需发图")
	default:
		return tr(l, "本群额度 · 私聊看图")
	}
}

func (b *Bot) invitePresetDisplay(l lang, inv inviteRecord) string {
	var base string
	if inv.PresetKind == "custom" && len(inv.Items) > 0 {
		base = trf(l, "自定义检测项 (%d 项)", len(inv.Items))
	} else {
		base = localizedPresetLabel(l, inv.PresetKind, inv.PresetID, inv.PresetName)
	}
	if inv.AllowPick {
		base += " · " + tr(l, "允许自选")
	} else {
		base += " · " + tr(l, "已锁定")
	}
	return base
}

func (b *Bot) inviteModeDisplay(l lang, inv inviteRecord) string {
	if inv.RequireConfirm {
		return tr(l, "需发起人确认")
	}
	return tr(l, "预览后直接开测")
}

func (b *Bot) inviteRecipientDisplay(l lang, ln launch, inv inviteRecord) string {
	if inv.Recipient == 0 {
		if inv.State == inviteStateClaimed && inv.ClaimedBy > 0 {
			return trf(l, "%s 填写中（2 分钟未提交自动释放）", userMention(inv.ClaimedBy, inv.ClaimedName))
		}
		return esc(tr(l, "本群开放"))
	}
	if inv.Recipient == ln.TGID {
		return userMention(ln.TGID, inv.SponsorName) + "（" + esc(tr(l, "仅本人提交")) + "）"
	}
	return userMention(inv.Recipient, inv.RecipientName)
}

func (b *Bot) renderGroupInviteCard(ctx context.Context, ln launch, inv inviteRecord, lg lang, cat control.CatalogView) (string, keyboard, error) {
	return b.renderGroupInviteCardWithPage(ctx, ln, inv, lg, cat, 0)
}

func (b *Bot) renderGroupInviteCardWithPage(ctx context.Context, ln launch, inv inviteRecord, lg lang, cat control.CatalogView, backendPage int) (string, keyboard, error) {
	name, err := b.botName(ctx)
	if err != nil {
		return "", nil, err
	}
	backendsText := esc(backendNamesSummary(cat, inv.Backends))
	presetText := esc(b.invitePresetDisplay(lg, inv))
	quotaText := esc(b.inviteQuotaDisplay(ctx, lg, ln.Chat, ln.GroupID))
	modeText := esc(b.inviteModeDisplay(lg, inv))
	deadline := time.Unix(inv.Expires, 0).Local().Format("15:04")
	sponsorLine := fact(lg, "发起人", userMention(ln.TGID, inv.SponsorName))
	recipientLine := fact(lg, "受邀人", b.inviteRecipientDisplay(lg, ln, inv))

	sess := &session{Actor: ln.Actor, TGID: ln.TGID, ChatID: ln.Chat, ThreadID: ln.Thread, lang: lg}
	var filterLine string
	if sponsorSess, sErr := b.loadSession(ctx, ln.Actor, ln.TGID, ln.ID); sErr == nil && !sponsorSess.Filter.Empty() {
		filterLine = fact(lg, "筛选", filterSummary(lg, sponsorSess.Filter))
	}

	switch inv.State {
	case inviteStateSubmitted:
		return "", nil, nil

	case inviteStateCanceled:
		lines := []string{
			sponsorLine,
			recipientLine,
			fact(lg, "方案", presetText),
			fact(lg, "状态", esc(tr(lg, "已由发起人取消"))),
		}
		text := hb(tr(lg, "⏹ 测试邀请已取消")) + "\n<blockquote>" + strings.Join(lines, "\n") + "</blockquote>"
		keys, err := b.keys(ctx, sess, [][]choice{{{lblReissueInvite, "inv-reissue", inv.ID}}})
		return text, keys, err

	case inviteStateExpired:
		lines := []string{
			sponsorLine,
			recipientLine,
			fact(lg, "方案", presetText),
			fact(lg, "状态", esc(tr(lg, "已超过 15 分钟有效期"))),
		}
		text := hb(tr(lg, "⌛ 测试邀请已过期")) + "\n<blockquote>" + strings.Join(lines, "\n") + "</blockquote>"
		keys, err := b.keys(ctx, sess, [][]choice{{{lblReissueInvite, "inv-reissue", inv.ID}}})
		return text, keys, err

	case inviteStatePendingConfirm:
		inviteeMention := userMention(inv.ClaimedBy, inv.ClaimedName)
		if inv.ClaimedBy == 0 {
			inviteeMention = b.inviteRecipientDisplay(lg, ln, inv)
		}
		lines := []string{
			sponsorLine,
			fact(lg, "受邀人", inviteeMention),
			fact(lg, "已提交", esc(trf(lg, "%d 个有效节点", inv.DraftNodes))),
			fact(lg, "方案", presetText),
			fact(lg, "后端", backendsText),
			fact(lg, "额度", quotaText),
		}
		text := hb(trf(lg, "⏳ 已接收 %d 个节点，等待发起人确认", inv.DraftNodes)) + "\n<blockquote>" + strings.Join(lines, "\n") + "</blockquote>"
		confirmRow := []button{{Text: tr(lg, lblDMConfirmInvite), URL: "https://t.me/" + name + "?start=launch_" + inv.ID, Style: "success"}}
		if b.cfg.MiniAppName != "" {
			confirmRow = append(confirmRow, button{Text: tr(lg, lblAppContinue), URL: miniAppURL(name, b.cfg.MiniAppName, "launch_"+inv.ID)})
		}
		cancelKeys, err := b.keys(ctx, sess, [][]choice{{{lblCancel, "inv-cancel", inv.ID}}})
		if err != nil {
			return "", nil, err
		}
		keys := append(keyboard{confirmRow}, cancelKeys...)
		return text, keys, nil

	default: // open or claimed
		// R1: When >=2 online backends exist without a pinned default and none has
		// been selected on this invite yet, present a 1-step backend picker first.
		if len(inv.Backends) == 0 && needsManualBackendPick(cat) {
			lines := []string{
				sponsorLine,
				recipientLine,
				fact(lg, "方案", presetText),
				fact(lg, "额度", quotaText),
			}
			if filterLine != "" {
				lines = append(lines, filterLine)
			}
			online := onlineBackends(cat)
			pageSlice, curPage, totalPages := paginateBackends(online, backendPage)
			if totalPages > 1 {
				lines = append(lines, fact(lg, "在线后端", trf(lg, "%d 个 · 第 %d/%d 页", len(online), curPage+1, totalPages)))
			}
			hint := tr(lg, "本群有多个在线测速后端，请发起人先点选本次使用的后端：")
			if len(cat.DefaultBackendsPinned) > 0 {
				hint = tr(lg, "⚠️ 本群默认测速后端当前离线，请发起人先点选在线后端：")
			}
			text := hb(tr(lg, "🖥 请先选择测速后端")) + "\n<blockquote>" + strings.Join(lines, "\n") + "</blockquote>\n" + hint
			var rows [][]choice
			var cur []choice
			for _, bk := range pageSlice {
				bName := bk.Name
				if bName == "" {
					bName = bk.ID
				}
				cur = append(cur, choice{backendDot(bk.State) + " " + bName, "inv-pick-backend", inv.ID + "|" + bk.ID})
				if len(cur) == 2 {
					rows = append(rows, cur)
					cur = nil
				}
			}
			if len(cur) > 0 {
				rows = append(rows, cur)
			}
			if nav := backendPagerRow(curPage, totalPages, "inv-pick-page", inv.ID); len(nav) > 0 {
				rows = append(rows, nav)
			}
			if maxBackendsOf(cat) > 1 {
				rows = append(rows, []choice{{lblMultiSelectBackend, "inv-backends", inv.ID}})
			}
			rows = append(rows, []choice{{lblCancel, "inv-cancel", inv.ID}})
			keys, err := b.keys(ctx, sess, rows)
			return text, keys, err
		}

		title := tr(lg, "📨 测试邀请")
		if inv.Recipient == 0 {
			title = tr(lg, "📨 开放测试邀请")
		}
		if inv.State == inviteStateClaimed && inv.ClaimedBy > 0 {
			title = tr(lg, "✍️ 开放邀请 · 填写中")
		}
		lines := []string{
			sponsorLine,
			recipientLine,
			fact(lg, "方案", presetText),
			fact(lg, "后端", backendsText),
			fact(lg, "额度", quotaText),
			fact(lg, "模式", modeText+" · "+trf(lg, "%s 截止", esc(deadline))),
		}
		if filterLine != "" {
			lines = append(lines, filterLine)
		}
		text := hb(title) + "\n<blockquote>" + strings.Join(lines, "\n") + "</blockquote>\n" +
			tr(lg, "请通过下方入口提交节点。仅发起人可调整或取消邀请。")

		var keys keyboard
		dmURL := "https://t.me/" + name + "?start=invite_" + inv.ID
		if b.cfg.MiniAppName != "" {
			appURL := miniAppURL(name, b.cfg.MiniAppName, "invite_"+inv.ID)
			keys = append(keys, []button{
				{Text: tr(lg, lblAppSubmit), URL: appURL, Style: "primary"},
				{Text: tr(lg, lblDMSubmit), URL: dmURL},
			})
		} else {
			keys = append(keys, []button{{Text: tr(lg, lblDMSubmit), URL: dmURL, Style: "primary"}})
		}
		targetLabel := lblToggleOpenInvite
		if inv.Recipient == 0 {
			targetLabel = lblToggleSelfInvite
		}
		ctrlKeys, err := b.keys(ctx, sess, [][]choice{
			{{lblChangeBackend, "inv-backends", inv.ID}, {lblChangePreset, "inv-presets", inv.ID}},
			{{targetLabel, "inv-toggle-target", inv.ID}, {lblCancel, "inv-cancel", inv.ID}},
		})
		if err != nil {
			return "", nil, err
		}
		keys = append(keys, ctrlKeys...)
		return text, keys, nil
	}
}

func (b *Bot) syncGroupInviteCard(ctx context.Context, ln launch, inv inviteRecord, lg lang) error {
	if ln.Chat >= 0 || inv.State == inviteStateSubmitted || inv.TaskID != "" {
		return nil
	}
	// Read current state before locking to determine the card/message lock key
	// and fetch LightCatalog without holding the card lock across RPCs.
	curInv, curLn, err := b.readInvite(ctx, inv.ID)
	if err != nil {
		return nil
	}
	if curLn.Chat >= 0 || curInv.State == inviteStateSubmitted || curInv.TaskID != "" || curInv.Claimed == -2 || (curLn.Task != "" && curLn.Task != "discarded") {
		return nil
	}
	if curLn.Card == 0 && (curInv.State == inviteStateCanceled || curInv.State == inviteStateExpired) {
		_, _ = b.db.ExecContext(ctx, "UPDATE tg_invites SET card_synced_state=? WHERE id=? AND state=?", curInv.State, curInv.ID, curInv.State)
		return nil
	}
	cat, _ := b.ctrl.LightCatalog(ctx, curLn.Actor, curLn.GroupID, curInv.Backends)

	unlock := b.lockInviteCard(curLn.Chat, curLn.Card, curInv.ID)
	defer unlock()

	// Re-read SQLite under the per-card lock so a delayed async refresh can
	// never clobber a newer submitted progress card, reissued card, or cancel.
	freshInv, freshLn, err := b.readInvite(ctx, inv.ID)
	if err != nil {
		return nil
	}
	if freshLn.Chat >= 0 || freshInv.State == inviteStateSubmitted || freshInv.TaskID != "" || freshInv.Claimed == -2 || (freshLn.Task != "" && freshLn.Task != "discarded") {
		return nil
	}
	if curLn.Card > 0 && freshLn.Card != curLn.Card {
		return nil
	}
	// Launches created without a group invite card (e.g. retest continuations
	// or superseded reissued invites) must never post a spurious card.
	if freshLn.Card == 0 && (freshInv.State == inviteStateCanceled || freshInv.State == inviteStateExpired) {
		_, _ = b.db.ExecContext(ctx, "UPDATE tg_invites SET card_synced_state=? WHERE id=? AND state=?", freshInv.State, freshInv.ID, freshInv.State)
		return nil
	}
	if freshLn.GroupID != curLn.GroupID || !slices.Equal(freshInv.Backends, curInv.Backends) {
		cat, _ = b.ctrl.LightCatalog(ctx, freshLn.Actor, freshLn.GroupID, freshInv.Backends)
	}
	text, keys, err := b.renderGroupInviteCard(ctx, freshLn, freshInv, lg, cat)
	if err != nil || text == "" {
		return err
	}
	if freshLn.Card > 0 {
		err = b.edit(ctx, freshLn.Chat, freshLn.Card, text, keys)
		if err == nil {
			_, _ = b.db.ExecContext(ctx, "UPDATE tg_invites SET card_synced_state=? WHERE id=? AND state=?", freshInv.State, freshInv.ID, freshInv.State)
			return nil
		}
		var api *APIError
		if !(errors.As(err, &api) && api.Code == 400 && strings.Contains(strings.ToLower(api.Description), "message to edit not found")) {
			return err
		}
	}
	msg, sendErr := b.client.sendCard(ctx, freshLn.Chat, freshLn.Thread, text, keys)
	if sendErr != nil {
		return sendErr
	}
	_, _ = b.db.ExecContext(ctx, "UPDATE tg_launches SET card=? WHERE id=? AND (task='' OR task='discarded')", msg.MessageID, freshLn.ID)
	_, _ = b.db.ExecContext(ctx, "UPDATE tg_invites SET card_synced_state=? WHERE id=? AND state=?", freshInv.State, freshInv.ID, freshInv.State)
	return nil
}

// syncGroupInviteCardAsync refreshes the group card off the critical path when
// handling async Telegram updates so the invitee receives their DM card
// immediately without waiting on an extra group editMessageText RTT.
func (b *Bot) syncGroupInviteCardAsync(ctx context.Context, ln launch, inv inviteRecord, lg lang) {
	if ln.Chat >= 0 || inv.State == inviteStateSubmitted || inv.TaskID != "" {
		return
	}
	if isAsyncDelivery(ctx) {
		lnCopy, invCopy := ln, inv
		if b.startBackground(func(bgCtx context.Context) {
			c, cancel := context.WithTimeout(bgCtx, 15*time.Second)
			defer cancel()
			_ = b.syncGroupInviteCard(c, lnCopy, invCopy, lg)
		}) {
			return
		}
	}
	_ = b.syncGroupInviteCard(ctx, ln, inv, lg)
}

// --- Sponsor Direct Sub-Pickers (9-button adjust panel retired per R5) ---

func (b *Bot) renderInvitePresetsAdjust(ctx context.Context, ln launch, inv inviteRecord, lg lang) (string, keyboard, error) {
	cat, err := b.ctrl.LightCatalog(ctx, ln.Actor, ln.GroupID, inv.Backends)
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
		if inv.PresetKind == "quick" && inv.PresetID == qp.ID {
			prefix = "✓ "
		}
		quickRow = append(quickRow, choice{prefix + tr(lg, qp.Name), "inv-set-quick", inv.ID + "|" + qp.ID})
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
		if inv.PresetKind == "rule" && inv.PresetID == r.ID {
			prefix = "✓ "
		}
		rows = append(rows, []choice{{prefix + r.Name, "inv-set-rule", inv.ID + "|" + r.ID}})
	}
	rows = append(rows, []choice{{lblBackInvite, "inv-back", inv.ID}})
	text := hb(tr(lg, "⚡ 选择邀请测试方案")) + "\n" + tr(lg, "选择后立即生效，当前邀请链接不变。")
	sess := &session{Actor: ln.Actor, TGID: ln.TGID, ChatID: ln.Chat, ThreadID: ln.Thread, lang: lg}
	keys, err := b.keys(ctx, sess, rows)
	return text, keys, err
}

func (b *Bot) renderInviteBackendsAdjust(ctx context.Context, ln launch, inv inviteRecord, lg lang, page ...int) (string, keyboard, error) {
	cat, err := b.ctrl.LightCatalog(ctx, ln.Actor, ln.GroupID, nil)
	if err != nil {
		return "", nil, err
	}
	reqPage := 0
	if len(page) > 0 {
		reqPage = page[0]
	}
	pageSlice, curPage, totalPages := paginateBackends(cat.Backends, reqPage)
	var rows [][]choice
	var lines []string
	var cur []choice
	for _, bk := range pageSlice {
		selected := slices.Contains(inv.Backends, bk.ID)
		mark := "○ "
		if selected {
			mark = "✓ "
		}
		name := bk.Name
		if name == "" {
			name = bk.ID
		}
		lines = append(lines, backendDot(bk.State)+" "+fact(lg, name, backendStateName(lg, bk.State)))
		val := inv.ID + "|" + bk.ID
		if totalPages > 1 {
			val += "|" + strconv.Itoa(curPage)
		}
		btn := choice{mark + name, "inv-toggle-backend", val}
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
	if nav := backendPagerRow(curPage, totalPages, "inv-backends", inv.ID); len(nav) > 0 {
		rows = append(rows, nav)
	}
	rows = append(rows, []choice{{lblBackInvite, "inv-back", inv.ID}})
	title := tr(lg, "🖥 选择邀请执行后端")
	if totalPages > 1 {
		title = trf(lg, "🖥 选择邀请执行后端 · 第 %d/%d 页", curPage+1, totalPages)
	}
	text := hb(title) + "\n<blockquote>" + strings.Join(lines, "\n") + "</blockquote>\n" + tr(lg, "至少保留 1 个在线后端。")
	sess := &session{Actor: ln.Actor, TGID: ln.TGID, ChatID: ln.Chat, ThreadID: ln.Thread, lang: lg}
	keys, err := b.keys(ctx, sess, rows)
	return text, keys, err
}

func (b *Bot) effectiveInviteSelectedItems(ctx context.Context, ln launch, inv inviteRecord, dmSess *session) (control.CatalogView, []string, error) {
	if dmSess != nil && dmSess.ItemsKnown && inv.AllowPick {
		cat, _, _, _, _, _, _, err := b.resolveInviteExecution(ctx, ln, inv, "", "")
		if err != nil {
			return control.CatalogView{}, nil, err
		}
		return cat, intersectAvailable(dmSess.Items, cat.Items), nil
	}
	ovKind, ovID := "", ""
	if dmSess != nil && dmSess.Role != "" && inv.AllowPick {
		ovKind, ovID = updatedPresetKind(dmSess), updatedPresetID(dmSess)
	}
	cat, items, _, _, _, _, _, err := b.resolveInviteExecution(ctx, ln, inv, ovKind, ovID)
	if err != nil {
		return control.CatalogView{}, nil, err
	}
	return cat, intersectAvailable(items, cat.Items), nil
}

func (b *Bot) renderInviteItemsCategories(ctx context.Context, sess *session, invID string, cat control.CatalogView, selected []string, catCmd, backLabel, backCmd string, lg lang) (string, keyboard, error) {
	chosen := make(map[string]bool, len(selected))
	for _, id := range selected {
		chosen[id] = true
	}
	var rows [][]choice
	var cur []choice
	var totalOn, totalAvail int
	for _, c := range categories {
		var on, avail int
		for _, it := range cat.Items {
			if !it.Enabled || categoryOf(it).id != c.id {
				continue
			}
			avail++
			if chosen[it.ID] {
				on++
			}
		}
		if avail == 0 {
			continue
		}
		totalOn += on
		totalAvail += avail
		cur = append(cur, choice{fmt.Sprintf("%s %s (%d/%d)", c.dot, tr(lg, c.name), on, avail), catCmd, invID + "|" + c.id + "|0"})
		if len(cur) == 2 {
			rows = append(rows, cur)
			cur = nil
		}
	}
	if len(cur) > 0 {
		rows = append(rows, cur)
	}
	rows = append(rows, []choice{{backLabel, backCmd, invID}})
	text := hb(tr(lg, lblPickItems)) + "\n" + trf(lg, "已选 %d/%d 项 · 点选分类勾选单项", totalOn, totalAvail)
	keys, err := b.keys(ctx, sess, rows)
	return text, keys, err
}

func (b *Bot) renderInviteItemsCategoryDetail(ctx context.Context, sess *session, invID string, cat control.CatalogView, selected []string, catID string, page int, catCmd, toggleCmd, overviewCmd, backLabel, backCmd string, lg lang) (string, keyboard, error) {
	c, ok := categoryByID(catID)
	if !ok {
		return b.renderInviteItemsCategories(ctx, sess, invID, cat, selected, catCmd, backLabel, backCmd, lg)
	}
	chosen := make(map[string]bool, len(selected))
	for _, id := range selected {
		chosen[id] = true
	}
	var catItems []model.TestItem
	onCount := 0
	for _, it := range cat.Items {
		if !it.Enabled || categoryOf(it).id != catID {
			continue
		}
		catItems = append(catItems, it)
		if chosen[it.ID] {
			onCount++
		}
	}
	if len(catItems) == 0 {
		return b.renderInviteItemsCategories(ctx, sess, invID, cat, selected, catCmd, backLabel, backCmd, lg)
	}
	totalPages := (len(catItems) + itemsPerCategoryPage - 1) / itemsPerCategoryPage
	if page < 0 || page >= totalPages {
		page = 0
	}
	start := page * itemsPerCategoryPage
	end := min(len(catItems), start+itemsPerCategoryPage)
	var rows [][]choice
	var cur []choice
	for _, it := range catItems[start:end] {
		prefix := "○ "
		if chosen[it.ID] {
			prefix = "✓ "
		}
		cur = append(cur, choice{prefix + itemLabel(lg, it), toggleCmd, fmt.Sprintf("%s|%s|%d|%s", invID, catID, page, it.ID)})
		if len(cur) == 2 {
			rows = append(rows, cur)
			cur = nil
		}
	}
	if len(cur) > 0 {
		rows = append(rows, cur)
	}
	var pager []choice
	if page > 0 {
		pager = append(pager, choice{lblPrevPage, catCmd, fmt.Sprintf("%s|%s|%d", invID, catID, page-1)})
	}
	if page+1 < totalPages {
		pager = append(pager, choice{lblNextPage, catCmd, fmt.Sprintf("%s|%s|%d", invID, catID, page+1)})
	}
	if len(pager) > 0 {
		rows = append(rows, pager)
	}
	rows = append(rows, []choice{{lblBackCategories, overviewCmd, invID}, {backLabel, backCmd, invID}})
	text := hb(c.dot+" "+tr(lg, c.name)) + "\n" + trf(lg, "已选 %d/%d 项 · 点击项目切换勾选", onCount, len(catItems))
	keys, err := b.keys(ctx, sess, rows)
	return text, keys, err
}

func (b *Bot) handleSponsorInviteAction(ctx context.Context, q *CallbackQuery, a actionRecord, actor string, lg lang) error {
	toast := func(text string) error { return b.answer(ctx, q.ID, tr(lg, text)) }
	invID, extra, _ := strings.Cut(a.Value, "|")
	inv, ln, err := b.readInvite(ctx, invID)
	if err != nil {
		return toast("⌛ 邀请已失效")
	}
	if q.From.ID != ln.TGID || ln.Actor != actor {
		return toast("🚫 仅发起人可调整或取消此邀请")
	}
	if inv.State == inviteStateSubmitted {
		return toast("⌛ 邀请已提交并进入测试")
	}
	if a.Command == "inv-reissue" {
		if inv.State != inviteStateCanceled && inv.State != inviteStateExpired {
			return toast("⌛ 当前邀请无需重新发起")
		}
		groupID := strconv.FormatInt(ln.Chat, 10)
		if _, err := b.ctrl.RequireGroup(ctx, actor, groupID, false); err != nil {
			return toast("🚫 群权限不可用")
		}
		if ln.GroupID == "" {
			if _, err := b.ctrl.Backends(ctx, actor); err != nil {
				ln.GroupID = groupID
			}
		}
		cat, err := b.ctrl.LightCatalog(ctx, actor, ln.GroupID, nil)
		if err != nil || !hasOnlineBackend(cat) {
			return toast("⛔ 当前空间没有在线可执行后端")
		}
		newID := nonce()
		newLaunch := launch{
			ID: newID, Actor: actor, TGID: ln.TGID,
			Chat: ln.Chat, Thread: ln.Thread, Card: q.Message.MessageID, GroupID: ln.GroupID,
		}
		newInv := inv
		newInv.ID = newID
		newInv.Expires = b.now().Add(inviteTTL).Unix()
		newInv.Claimed = 0
		newInv.ClaimedBy = 0
		newInv.ClaimedName = ""
		newInv.ClaimExpires = 0
		newInv.State = inviteStateOpen
		newInv.DraftID = ""
		newInv.DraftRev = 0
		newInv.DraftNodes = 0
		newInv.TaskID = ""
		newInv.InviteeChat = 0
		newInv.CardSyncedState = ""
		if online := filterOnlineBackends(newInv.Backends, cat.Backends); len(online) > 0 {
			newInv.Backends = online
		} else {
			newInv.Backends = resolvedSpaceBackends(cat)
		}

		tx, txErr := b.db.BeginTx(ctx, nil)
		if txErr != nil {
			return txErr
		}
		defer tx.Rollback()
		// Release tg_launch_origin unique slot on the old launch so the reissued
		// invite updates the exact same group card in place.
		if _, txErr = tx.ExecContext(ctx, "UPDATE tg_launches SET card=0 WHERE id=?", ln.ID); txErr != nil {
			return txErr
		}
		if _, txErr = tx.ExecContext(ctx, `INSERT INTO tg_launches(id,actor,tgid,chat,thread,card,group_id,expires) VALUES(?,?,?,?,?,?,?,?)`,
			newLaunch.ID, newLaunch.Actor, newLaunch.TGID, newLaunch.Chat, newLaunch.Thread, newLaunch.Card, newLaunch.GroupID, b.now().Add(launchLife).Unix()); txErr != nil {
			return txErr
		}
		if _, txErr = tx.ExecContext(ctx, `INSERT INTO tg_invites(`+inviteInsertColumns+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			newInv.ID, newInv.Recipient, newInv.Expires, newInv.Claimed,
			newInv.SponsorName, newInv.RecipientName, newInv.GroupTitle,
			newInv.ClaimedBy, newInv.ClaimedName, newInv.ClaimExpires,
			newInv.PresetKind, newInv.PresetID, newInv.PresetName,
			boolInt(newInv.AllowPick), encodeStringSlice(newInv.Backends), encodeStringSlice(newInv.Items),
			boolInt(newInv.RequireConfirm), boolInt(newInv.PersonalGroupReport),
			newInv.State, newInv.DraftID, newInv.DraftRev, newInv.DraftNodes,
			newInv.TaskID, newInv.InviteeChat, newInv.CardSyncedState,
		); txErr != nil {
			return txErr
		}
		if txErr = tx.Commit(); txErr != nil {
			return txErr
		}
		if oldSess, sErr := b.loadSession(ctx, ln.Actor, ln.TGID, ln.ID); sErr == nil && (!oldSess.Filter.Empty() || len(oldSess.Items) > 0) {
			_ = b.saveSession(ctx, &session{Key: newID, Actor: ln.Actor, TGID: ln.TGID, ChatID: ln.TGID, GroupID: newLaunch.GroupID, Launch: newID, Filter: oldSess.Filter, Items: oldSess.Items}, false)
		}
		_ = b.answer(ctx, q.ID, tr(lg, "🔁 已重新发起邀请"))
		return b.syncGroupInviteCard(ctx, newLaunch, newInv, lg)
	}

	if a.Command == "inv-cancel" {
		res, err := b.db.ExecContext(ctx, "UPDATE tg_invites SET state=?,claimed=-1,claimed_by=0,claim_expires=0,draft_id='',draft_rev=0,draft_nodes=0 WHERE id=? AND state IN (?,?,?)",
			inviteStateCanceled, inv.ID, inviteStateOpen, inviteStateClaimed, inviteStatePendingConfirm)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			latest, latestLn, rErr := b.readInvite(ctx, inv.ID)
			if rErr == nil && latest.State != inviteStateSubmitted {
				_ = b.syncGroupInviteCard(ctx, latestLn, latest, lg)
			}
			return toast("⌛ 邀请状态已变更")
		}
		_ = b.ctrl.DiscardContinuation(ctx, ln.Actor, inv.ID)
		_, _ = b.db.ExecContext(ctx, "UPDATE tg_launches SET task='discarded' WHERE id=? AND task=''", inv.ID)
		b.clearInviteActiveSlots(ctx, inv.ID)
		inv.State = inviteStateCanceled
		inv.ClaimedBy = 0
		inv.ClaimExpires = 0
		inv.DraftID = ""
		inv.DraftRev = 0
		inv.DraftNodes = 0
		_ = b.answer(ctx, q.ID, tr(lg, "⏹ 已取消邀请"))
		return b.syncGroupInviteCard(ctx, ln, inv, lg)
	}

	// All remaining adjustment commands require an active open/claimed invite.
	if inv.Expires <= b.now().Unix() || (inv.State != inviteStateOpen && inv.State != inviteStateClaimed) {
		if inv.Expires <= b.now().Unix() && (inv.State == inviteStateOpen || inv.State == inviteStateClaimed) {
			_, _ = b.db.ExecContext(ctx, "UPDATE tg_invites SET state=?,claimed_by=0,claim_expires=0,draft_id='',draft_rev=0,draft_nodes=0 WHERE id=? AND state IN (?,?)",
				inviteStateExpired, inv.ID, inviteStateOpen, inviteStateClaimed)
			_ = b.ctrl.DiscardContinuation(ctx, ln.Actor, inv.ID)
			inv.State = inviteStateExpired
		}
		if inv.State != inviteStateSubmitted {
			_ = b.syncGroupInviteCard(ctx, ln, inv, lg)
		}
		return toast("⌛ 邀请状态已变更")
	}

	switch a.Command {
	case "inv-back", "inv-cfg":
		b.answerAsync(ctx, q.ID)
		return b.syncGroupInviteCard(ctx, ln, inv, lg)

	case "inv-pick-backend":
		cat, err := b.ctrl.LightCatalog(ctx, ln.Actor, ln.GroupID, nil)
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
		if target == nil || target.State == model.BackendOffline {
			return toast("🔴 该后端当前离线，无法选择")
		}
		inv.Backends = []string{extra}
		if err := b.updateInviteConfig(ctx, inv); err != nil {
			return err
		}
		b.dropInviteDraft(ctx, ln.Actor, inv.ID, inv.DraftID)
		b.answerAsync(ctx, q.ID)
		return b.syncGroupInviteCard(ctx, ln, inv, lg)

	case "inv-pick-page":
		cat, err := b.ctrl.LightCatalog(ctx, ln.Actor, ln.GroupID, nil)
		if err != nil {
			return toast("❌ 暂时无法加载后端")
		}
		b.answerAsync(ctx, q.ID)
		text, keys, err := b.renderGroupInviteCardWithPage(ctx, ln, inv, lg, cat, atoi(extra))
		if err != nil {
			return err
		}
		return b.edit(ctx, ln.Chat, q.Message.MessageID, text, keys)

	case "inv-presets":
		b.answerAsync(ctx, q.ID)
		text, keys, err := b.renderInvitePresetsAdjust(ctx, ln, inv, lg)
		if err != nil {
			return err
		}
		return b.edit(ctx, ln.Chat, q.Message.MessageID, text, keys)

	case "inv-items":
		cat, selected, err := b.effectiveInviteSelectedItems(ctx, ln, inv, nil)
		if err != nil {
			return toast("❌ 暂时无法加载检测项")
		}
		b.answerAsync(ctx, q.ID)
		sess := &session{Actor: ln.Actor, TGID: ln.TGID, ChatID: ln.Chat, ThreadID: ln.Thread, lang: lg}
		text, keys, err := b.renderInviteItemsCategories(ctx, sess, inv.ID, cat, selected, "inv-item-cat", lblBackInvite, "inv-back", lg)
		if err != nil {
			return err
		}
		return b.edit(ctx, ln.Chat, q.Message.MessageID, text, keys)

	case "inv-item-cat":
		catID, pageStr, _ := strings.Cut(extra, "|")
		cat, selected, err := b.effectiveInviteSelectedItems(ctx, ln, inv, nil)
		if err != nil {
			return toast("❌ 暂时无法加载检测项")
		}
		b.answerAsync(ctx, q.ID)
		sess := &session{Actor: ln.Actor, TGID: ln.TGID, ChatID: ln.Chat, ThreadID: ln.Thread, lang: lg}
		text, keys, err := b.renderInviteItemsCategoryDetail(ctx, sess, inv.ID, cat, selected, catID, atoi(pageStr), "inv-item-cat", "inv-item-toggle", "inv-items", lblBackInvite, "inv-back", lg)
		if err != nil {
			return err
		}
		return b.edit(ctx, ln.Chat, q.Message.MessageID, text, keys)

	case "inv-item-toggle":
		parts := strings.SplitN(extra, "|", 3)
		if len(parts) != 3 {
			return toast("⌛ 选项已失效")
		}
		catID, page, itemID := parts[0], atoi(parts[1]), parts[2]
		cat, selected, err := b.effectiveInviteSelectedItems(ctx, ln, inv, nil)
		if err != nil {
			return toast("❌ 暂时无法加载检测项")
		}
		offered, ok := offeredItem(cat.Items, itemID)
		if !ok || !offered.Enabled {
			return toast("⛔ 该项当前不可用")
		}
		next := toggled(selected, itemID)
		if len(next) == 0 {
			return toast("☑️ 请至少保留 1 个检测项")
		}
		inv.PresetKind = "custom"
		inv.PresetID = "custom"
		inv.PresetName = "自定义检测项"
		inv.Items = next
		if err := b.updateInviteConfig(ctx, inv); err != nil {
			return err
		}
		if sponsorSess, sErr := b.loadSession(ctx, ln.Actor, ln.TGID, ln.ID); sErr == nil && len(sponsorSess.Items) > 0 {
			sponsorSess.Items = slices.Clone(next)
			_ = b.saveSession(ctx, sponsorSess, false)
		}
		b.dropInviteDraft(ctx, ln.Actor, inv.ID, inv.DraftID)
		b.answerAsync(ctx, q.ID)
		sess := &session{Actor: ln.Actor, TGID: ln.TGID, ChatID: ln.Chat, ThreadID: ln.Thread, lang: lg}
		text, keys, err := b.renderInviteItemsCategoryDetail(ctx, sess, inv.ID, cat, next, catID, page, "inv-item-cat", "inv-item-toggle", "inv-items", lblBackInvite, "inv-back", lg)
		if err != nil {
			return err
		}
		return b.edit(ctx, ln.Chat, q.Message.MessageID, text, keys)

	case "inv-set-quick":
		cat, err := b.ctrl.LightCatalog(ctx, ln.Actor, ln.GroupID, inv.Backends)
		if err != nil {
			return toast("❌ 暂时无法加载方案")
		}
		found := false
		for _, qp := range cat.QuickPresets {
			if qp.ID == extra && len(qp.Items) > 0 {
				inv.PresetKind, inv.PresetID, inv.PresetName = "quick", qp.ID, qp.Name
				inv.Items = nil
				found = true
				break
			}
		}
		if !found {
			return toast("⛔ 当前后端不支持该方案")
		}
		if err := b.updateInviteConfig(ctx, inv); err != nil {
			return err
		}
		b.dropInviteDraft(ctx, ln.Actor, inv.ID, inv.DraftID)
		_ = b.answer(ctx, q.ID, tr(lg, "✅ 已切换方案"))
		return b.syncGroupInviteCard(ctx, ln, inv, lg)

	case "inv-set-rule":
		cat, err := b.ctrl.LightCatalog(ctx, ln.Actor, ln.GroupID, nil)
		if err != nil {
			return toast("❌ 暂时无法加载规则")
		}
		found := false
		for _, r := range cat.Rules {
			if r.ID == extra {
				inv.PresetKind, inv.PresetID, inv.PresetName = "rule", r.ID, r.Name
				inv.Items = nil
				if rb := filterKnownBackends(r.Backends, cat.Backends); len(rb) > 0 {
					inv.Backends = rb
				}
				found = true
				break
			}
		}
		if !found {
			return toast("⌛ 规则已不存在")
		}
		if err := b.updateInviteConfig(ctx, inv); err != nil {
			return err
		}
		b.dropInviteDraft(ctx, ln.Actor, inv.ID, inv.DraftID)
		_ = b.answer(ctx, q.ID, tr(lg, "✅ 已切换方案"))
		return b.syncGroupInviteCard(ctx, ln, inv, lg)

	case "inv-backends":
		b.answerAsync(ctx, q.ID)
		text, keys, err := b.renderInviteBackendsAdjust(ctx, ln, inv, lg, atoi(extra))
		if err != nil {
			return err
		}
		return b.edit(ctx, ln.Chat, q.Message.MessageID, text, keys)

	case "inv-toggle-backend":
		backendID, pageStr, _ := strings.Cut(extra, "|")
		cat, err := b.ctrl.LightCatalog(ctx, ln.Actor, ln.GroupID, nil)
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
		next := slices.Clone(inv.Backends)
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
					return toast(trf(lg, "🖥 单次最多选择 %d 个后端", limit))
				}
			} else {
				next = append(next, backendID)
			}
		}
		// Ensure at least one selected backend is online.
		hasOnline := false
		for _, id := range next {
			for _, bk := range cat.Backends {
				if bk.ID == id && bk.State != model.BackendOffline {
					hasOnline = true
				}
			}
		}
		if !hasOnline {
			return toast("⛔ 至少保留 1 个在线后端")
		}
		inv.Backends = next
		if err := b.updateInviteConfig(ctx, inv); err != nil {
			return err
		}
		b.dropInviteDraft(ctx, ln.Actor, inv.ID, inv.DraftID)
		b.answerAsync(ctx, q.ID)
		text, keys, err := b.renderInviteBackendsAdjust(ctx, ln, inv, lg, atoi(pageStr))
		if err != nil {
			return err
		}
		return b.edit(ctx, ln.Chat, q.Message.MessageID, text, keys)

	case "inv-toggle-target":
		prevClaimedBy := inv.ClaimedBy
		if inv.Recipient != 0 {
			inv.Recipient = 0
			inv.RecipientName = ""
			inv.State = inviteStateOpen
			inv.ClaimedBy = 0
			inv.ClaimedName = ""
			inv.ClaimExpires = 0
			_ = b.answer(ctx, q.ID, tr(lg, "✅ 已切换为本群开放（先到先得）"))
		} else {
			inv.Recipient = ln.TGID
			inv.RecipientName = inv.SponsorName
			inv.State = inviteStateOpen
			inv.ClaimedBy = 0
			inv.ClaimedName = ""
			inv.ClaimExpires = 0
			_ = b.answer(ctx, q.ID, tr(lg, "✅ 已切换为仅发起人本人提交"))
		}
		if err := b.updateInviteConfig(ctx, inv); err != nil {
			return err
		}
		b.dropInviteDraft(ctx, ln.Actor, inv.ID, inv.DraftID)
		if prevClaimedBy > 0 {
			b.clearInviteActiveSlotForUser(ctx, prevClaimedBy, inv.ID)
		}
		return b.syncGroupInviteCard(ctx, ln, inv, lg)

	case "inv-toggle-quota":
		target := strconv.FormatInt(ln.Chat, 10)
		if ln.GroupID != "" {
			if _, err := b.ctrl.Backends(ctx, ln.Actor); err != nil {
				return toast("🚫 你还没有个人测试权限，保持使用本群额度")
			}
			target = ""
		} else if _, err := b.ctrl.RequireGroup(ctx, ln.Actor, target, false); err != nil {
			return toast("🚫 群权限不可用")
		}
		cat, err := b.ctrl.LightCatalog(ctx, ln.Actor, target, nil)
		if err != nil || !hasOnlineBackend(cat) {
			if target == "" {
				return toast("⛔ 个人空间暂无在线后端，保持使用本群额度")
			}
			return toast("⛔ 本群暂无在线后端")
		}
		if rb := filterOnlineBackends(inv.Backends, cat.Backends); len(rb) > 0 {
			inv.Backends = rb
		} else {
			inv.Backends = resolvedSpaceBackends(cat)
		}
		if inv.PresetKind == "rule" {
			kind, id, name, items := defaultSpacePreset(cat)
			inv.PresetKind, inv.PresetID, inv.PresetName = kind, id, name
			inv.Items = nil
			if kind == "custom" {
				inv.Items = items
			}
		}
		if err = b.switchInviteQuota(ctx, ln, inv, target); err != nil {
			var conflict *inviteAccessError
			if errors.As(err, &conflict) {
				return toast("⌛ 邀请状态已变更")
			}
			return err
		}
		b.dropInviteDraft(ctx, ln.Actor, inv.ID, inv.DraftID)
		if target == "" {
			_ = toast("✅ 已切换为个人额度")
		} else {
			_ = toast("✅ 已切换为本群额度")
		}
		latest, updated, err := b.readInvite(ctx, invID)
		if err != nil {
			return err
		}
		return b.syncGroupInviteCard(ctx, updated, latest, lg)

	case "inv-toggle-pick":
		inv.AllowPick = !inv.AllowPick
		if err := b.updateInviteConfig(ctx, inv); err != nil {
			return err
		}
		b.dropInviteDraft(ctx, ln.Actor, inv.ID, inv.DraftID)
		if inv.AllowPick {
			_ = b.answer(ctx, q.ID, tr(lg, "✅ 已允许受邀人自选方案与检测项"))
		} else {
			_ = b.answer(ctx, q.ID, tr(lg, "🔒 已锁定方案，受邀人不可更改"))
		}
		return b.syncGroupInviteCard(ctx, ln, inv, lg)

	case "inv-toggle-confirm":
		inv.RequireConfirm = !inv.RequireConfirm
		if err := b.updateInviteConfig(ctx, inv); err != nil {
			return err
		}
		b.dropInviteDraft(ctx, ln.Actor, inv.ID, inv.DraftID)
		b.answerAsync(ctx, q.ID)
		return b.syncGroupInviteCard(ctx, ln, inv, lg)

	case "inv-toggle-group-report":
		_ = b.answer(ctx, q.ID, tr(lg, "ℹ️ 群内出图已由群内测试策略统一控制"))
		return b.syncGroupInviteCard(ctx, ln, inv, lg)
	}
	return toast("⌛ 未知操作")
}

// --- Shared Atomic Claim / Preview / Commit / Release / Sweep ---

func (b *Bot) verifyInviteActors(ctx context.Context, ln launch, tg int64, checkInviteeMember bool) error {
	current, err := b.ctrl.ResolveTelegram(ctx, strconv.FormatInt(ln.TGID, 10))
	if err != nil || current != ln.Actor {
		return &inviteAccessError{Code: "sponsor_changed", Message: "发起人账号绑定已变更"}
	}
	if ln.Chat < 0 {
		groupID := strconv.FormatInt(ln.Chat, 10)
		g, err := b.ctrl.Group(ctx, groupID)
		if err != nil || !g.Enabled || !g.Policy.Enabled {
			return &inviteAccessError{Code: "group_disabled", Message: "本群已停用或不再可用"}
		}
		sponsorCtx := b.withMembershipLookup(ctx, groupID, strconv.FormatInt(ln.TGID, 10))
		if checkInviteeMember && tg != ln.TGID {
			var (
				wg         sync.WaitGroup
				sponsorErr error
				inviteeErr error
			)
			wg.Add(2)
			go func() {
				defer wg.Done()
				if _, err := b.ctrl.RequireGroup(sponsorCtx, ln.Actor, groupID, false); err != nil {
					sponsorErr = &inviteAccessError{Code: "group_disabled", Message: "发起人已不再具备该群使用资格"}
					return
				}
				if ln.GroupID == "" {
					if _, err := b.ctrl.Backends(sponsorCtx, ln.Actor); err != nil {
						sponsorErr = &inviteAccessError{Code: "group_disabled", Message: "发起人的个人测试权限已变更"}
					}
				}
			}()
			go func() {
				defer wg.Done()
				m, err := b.membership(ctx, groupID, strconv.FormatInt(tg, 10))
				if err != nil || !m.Member {
					inviteeErr = &inviteAccessError{Code: "not_group_member", Message: "仅当前群成员可参与此邀请"}
				}
			}()
			wg.Wait()
			if sponsorErr != nil {
				return sponsorErr
			}
			if inviteeErr != nil {
				return inviteeErr
			}
			return nil
		}
		if _, err := b.ctrl.RequireGroup(sponsorCtx, ln.Actor, groupID, false); err != nil {
			return &inviteAccessError{Code: "group_disabled", Message: "发起人已不再具备该群使用资格"}
		}
		if ln.GroupID == "" {
			if _, err := b.ctrl.Backends(sponsorCtx, ln.Actor); err != nil {
				return &inviteAccessError{Code: "group_disabled", Message: "发起人的个人测试权限已变更"}
			}
		}
		if checkInviteeMember {
			m, err := b.membership(sponsorCtx, groupID, strconv.FormatInt(tg, 10))
			if err != nil || !m.Member {
				return &inviteAccessError{Code: "not_group_member", Message: "仅当前群成员可参与此邀请"}
			}
		}
	}
	return nil
}

// claimInvite validates access and (for open invites) atomically acquires or
// refreshes the 2-minute lease for tg. A DM message or callback may only
// continue a live claim. Only an explicit entry can take a new lease.
func (b *Bot) claimInvite(ctx context.Context, id string, tg int64, name string, autoClaim bool) (inviteRecord, launch, error) {
	inv, ln, err := b.readInvite(ctx, id)
	if err != nil {
		return inviteRecord{}, launch{}, &inviteAccessError{Code: "not_found", Message: "邀请不存在或已失效"}
	}
	now := b.now()
	nowUnix := now.Unix()
	if inv.State == inviteStateCanceled || (ln.Task == "discarded" && inv.State != inviteStateExpired) {
		return inv, ln, &inviteAccessError{Code: "canceled", Message: "此邀请已被发起人取消"}
	}
	if inv.State == inviteStateSubmitted || inv.State == inviteStatePendingConfirm {
		return inv, ln, &inviteAccessError{Code: "used", Message: "此邀请已提交完成"}
	}
	if inv.State == inviteStateExpired || inv.Expires <= nowUnix || ln.Expires <= nowUnix {
		if inv.State == inviteStateOpen || inv.State == inviteStateClaimed {
			_, _ = b.db.ExecContext(ctx, "UPDATE tg_invites SET state=?,claimed_by=0,claim_expires=0,draft_id='',draft_rev=0,draft_nodes=0 WHERE id=? AND state IN (?,?)",
				inviteStateExpired, inv.ID, inviteStateOpen, inviteStateClaimed)
			_ = b.ctrl.DiscardContinuation(ctx, ln.Actor, inv.ID)
			b.clearInviteActiveSlots(ctx, inv.ID)
			inv.State = inviteStateExpired
			_ = b.syncGroupInviteCard(ctx, ln, inv, b.langOf(ctx, ln.TGID))
		}
		return inv, ln, &inviteAccessError{Code: "expired", Message: "此邀请已过期（超过 15 分钟有效期）"}
	}
	if err := b.verifyInviteActors(ctx, ln, tg, true); err != nil {
		return inv, ln, err
	}
	now = b.now()
	nowUnix = now.Unix()
	if inv.Recipient > 0 && inv.Recipient != tg {
		return inv, ln, &inviteAccessError{Code: "wrong_recipient", Message: "此邀请已定向发给其他群成员，不属于你"}
	}
	if name == "" {
		name = strconv.FormatInt(tg, 10)
	}
	if inv.Recipient == 0 {
		leaseUntil := now.Add(inviteClaimLease).Unix()
		prevClaimer := inv.ClaimedBy
		wasSameClaimer := inv.State == inviteStateClaimed && inv.ClaimedBy == tg && inv.ClaimExpires > nowUnix
		if !autoClaim && !wasSameClaimer {
			if inv.State == inviteStateClaimed && inv.ClaimExpires > nowUnix {
				exp := time.Unix(inv.ClaimExpires, 0)
				return inv, ln, &inviteAccessError{Code: "claimed_by_other", Message: "此开放邀请正由其他群成员填写中，请稍后再试", ClaimExpiresAt: &exp}
			}
			return inv, ln, &inviteAccessError{Code: "claim_expired", Message: inviteErrorBanner("claim_expired")}
		}
		var draftID string
		var draftRev, draftNodes int
		if wasSameClaimer {
			draftID, draftRev, draftNodes = inv.DraftID, inv.DraftRev, inv.DraftNodes
		}
		current, err := scanInvite(b.db.QueryRowContext(ctx, `UPDATE tg_invites
            SET state=?, claimed_by=?, claimed_name=?, claim_expires=?, claimed=?, invitee_chat=?,
                claim_generation=claim_generation+?,draft_id=?,draft_rev=?,draft_nodes=?
            WHERE id=? AND recipient=0 AND expires>? AND claimed<>-2 AND claim_generation=? AND draft_id=?
              AND (state=? OR (state=? AND (claimed_by=? OR claim_expires<=?))) RETURNING `+inviteColumns,
			inviteStateClaimed, tg, name, leaseUntil, leaseUntil, tg,
			boolInt(!wasSameClaimer), draftID, draftRev, draftNodes,
			inv.ID, nowUnix, inv.ClaimGeneration, inv.DraftID, inviteStateOpen, inviteStateClaimed, tg, nowUnix))
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return inv, ln, err
		}
		if err != nil {
			latest, _, _ := b.readInvite(ctx, id)
			var exp *time.Time
			if latest.ClaimExpires > nowUnix {
				t := time.Unix(latest.ClaimExpires, 0)
				exp = &t
			}
			return latest, ln, &inviteAccessError{Code: "claimed_by_other", Message: "此开放邀请正由其他群成员填写中，请稍后再试", ClaimExpiresAt: exp}
		}
		if !wasSameClaimer {
			b.dropInviteDraft(ctx, ln.Actor, inv.ID, inv.DraftID)
			if prevClaimer != 0 && prevClaimer != tg {
				b.clearInviteActiveSlotForUser(ctx, prevClaimer, inv.ID)
			}
		}
		inv = current
		if !wasSameClaimer && ln.Chat < 0 {
			b.syncGroupInviteCardAsync(ctx, ln, inv, b.langOf(ctx, ln.TGID))
		}
		return inv, ln, nil
	}

	// Targeted invite: record recipient display name and DM chat.
	if inv.ClaimedBy != tg || inv.InviteeChat != tg || (inv.ClaimedName == "" && name != "") {
		if inv.RecipientName != "" && (name == "" || name == strconv.FormatInt(tg, 10)) {
			name = inv.RecipientName
		}
		current, err := scanInvite(b.db.QueryRowContext(ctx, "UPDATE tg_invites SET claimed_by=?,claimed_name=?,invitee_chat=? WHERE id=? AND recipient=? AND state=? AND claimed<>-2 AND claim_generation=? AND expires>? RETURNING "+inviteColumns, tg, name, tg, inv.ID, tg, inviteStateOpen, inv.ClaimGeneration, b.now().Unix()))
		if errors.Is(err, sql.ErrNoRows) {
			return inv, ln, inviteChanged()
		}
		if err != nil {
			return inv, ln, err
		}
		inv = current
	}
	return inv, ln, nil
}

// Keep the version server-side with the callback nonce. Even an empty
// draft is specific to one lease and must not outlive a re-claim.
func (inv inviteRecord) actionValue() string {
	return inv.ID + "|" + strconv.FormatInt(inv.ClaimGeneration, 10) + ":" + draftVersion(inv.DraftID, inv.DraftRev)
}

func (b *Bot) releaseInvite(ctx context.Context, id string, tg int64) (inviteRecord, launch, error) {
	inv, ln, err := b.readInvite(ctx, id)
	// Expiry cleanup may have removed the launch before the active DM
	// slot. Only detach this user's stale slot in that case.
	if errors.Is(err, sql.ErrNoRows) {
		return inv, ln, b.clearInviteActiveSlotForUser(ctx, tg, id)
	}
	if err != nil {
		return inv, ln, err
	}
	if inv.ClaimedBy != tg || (inv.State != inviteStateClaimed && inv.State != inviteStateOpen) {
		return inv, ln, b.clearInviteActiveSlotForUser(ctx, tg, id)
	}
	return b.releaseClaim(ctx, inv, ln, tg, "")
}

// Release only the snapshot the caller saw. Cleanup and held-command
// authorization share the same transaction as the lease comparison.
func (b *Bot) releaseClaim(ctx context.Context, inv inviteRecord, ln launch, tg int64, slot string) (inviteRecord, launch, error) {
	tx, err := b.db.BeginTx(ctx, nil)
	if err != nil {
		return inv, ln, err
	}
	defer tx.Rollback()
	now := b.now().Unix()
	// Unlike submission, cancelling an expired claim is safe while its
	// exact generation and draft still match. Replaying a held command
	// additionally requires a live lease.
	state := inviteStateOpen
	if inv.Expires <= now || ln.Expires <= now {
		state = inviteStateExpired
	}
	if slot != "" && (state == inviteStateExpired || (inv.Recipient == 0 && inv.ClaimExpires <= now)) {
		return inv, ln, inviteChanged()
	}
	current, err := scanInvite(tx.QueryRowContext(ctx, `UPDATE tg_invites
  SET state=?,claimed_by=0,claimed_name='',claim_expires=0,claimed=0,
      claim_generation=claim_generation+1,draft_id='',draft_rev=0,draft_nodes=0,draft_config=''
  WHERE id=? AND state IN ('open','claimed') AND claimed<>-2 AND claimed_by=?
    AND claim_generation=? AND draft_id=? AND draft_rev=? AND claim_expires=?
    AND (recipient=? OR recipient=0) RETURNING `+inviteColumns,
		state, inv.ID, tg, inv.ClaimGeneration, inv.DraftID, inv.DraftRev, inv.ClaimExpires, tg))
	if errors.Is(err, sql.ErrNoRows) {
		return inv, ln, inviteChanged()
	}
	if err != nil {
		return inv, ln, err
	}
	if slot != "" {
		res, err := tx.ExecContext(ctx, "DELETE FROM tg_active WHERE tgid=? AND slot=?", tg, slot)
		if err != nil {
			return inv, ln, err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return inv, ln, inviteChanged()
		}
	} else if _, err = tx.ExecContext(ctx, "DELETE FROM tg_active WHERE tgid=? AND (slot=? OR slot LIKE ?)", tg, "invite_"+inv.ID, "invite_%_"+inv.ID); err != nil {
		return inv, ln, err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM tg_sessions WHERE tgid=? AND (slot=? OR slot LIKE ?)", tg, "invite_"+inv.ID, "invite_%_"+inv.ID); err != nil {
		return inv, ln, err
	}
	if err = tx.Commit(); err != nil {
		return inv, ln, err
	}
	if current.State == inviteStateExpired {
		_ = b.ctrl.DiscardContinuation(ctx, ln.Actor, inv.ID)
	} else {
		b.dropInviteDraft(ctx, ln.Actor, inv.ID, inv.DraftID)
	}
	if inv.Recipient == 0 || current.State == inviteStateExpired {
		_ = b.syncGroupInviteCard(ctx, ln, current, b.langOf(ctx, ln.TGID))
	}
	return current, ln, nil
}

// Match the live lease as well as the preview the caller actually saw.
// A repeat claim by the same user after release starts a new generation.
const currentInviteDraft = ` WHERE id=? AND state IN ('open','claimed') AND claimed<>-2 AND expires>? AND claimed_by=? AND claim_generation=? AND draft_id=? AND draft_rev=? AND (recipient=? OR (recipient=0 AND claim_expires>?))`

func (b *Bot) resetInviteDraft(ctx context.Context, ln launch, inv inviteRecord, tg int64) error {
	now := b.now().Unix()
	res, err := b.db.ExecContext(ctx, `UPDATE tg_invites SET claim_generation=claim_generation+1,draft_id='',draft_rev=0,draft_nodes=0`+currentInviteDraft, inv.ID, now, tg, inv.ClaimGeneration, inv.DraftID, inv.DraftRev, tg, now)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return inviteChanged()
	}
	b.dropInviteDraft(ctx, ln.Actor, inv.ID, inv.DraftID)
	return nil
}

func (b *Bot) resolveInviteExecution(ctx context.Context, ln launch, inv inviteRecord, overrideKind, overrideID string, overrideBackends ...[]string) (cat control.CatalogView, items []string, backends []string, params *control.Params, presetKind, presetID, presetName string, err error) {
	cat, err = b.ctrl.LightCatalog(ctx, ln.Actor, ln.GroupID, nil)
	if err != nil {
		return
	}
	var requestedBackends []string
	if len(overrideBackends) > 0 && len(overrideBackends[0]) > 0 {
		requestedBackends = overrideBackends[0]
	} else {
		requestedBackends = inv.Backends
	}
	usable := filterOnlineBackends(requestedBackends, cat.Backends)
	if len(requestedBackends) == 0 {
		usable = resolvedSpaceBackends(cat)
	} else if !equalStringSets(usable, requestedBackends) {
		err = &inviteAccessError{Code: "backend_offline", Message: "指定后端离线或已移除，请重新选择后端。"}
		return
	}
	if len(usable) == 0 {
		if hasOnlineBackend(cat) {
			err = &inviteAccessError{Code: "invalid_request", Message: "请先选择测速后端"}
		} else {
			err = &inviteAccessError{Code: "invalid_request", Message: "当前空间没有在线可执行后端"}
		}
		return
	}
	backends = usable
	// Only re-query LightCatalog for a narrower backend subset when multiple
	// backends exist and the selected subset differs from DefaultBackends.
	if len(cat.Backends) > 1 && !slices.Equal(backends, cat.DefaultBackends) {
		cat, err = b.ctrl.LightCatalog(ctx, ln.Actor, ln.GroupID, backends)
		if err != nil {
			return
		}
	}

	presetKind, presetID, presetName = inv.PresetKind, inv.PresetID, inv.PresetName
	if inv.AllowPick && overrideID != "" {
		if overrideKind == "" {
			overrideKind = "quick"
		}
		switch overrideKind {
		case "quick":
			for _, qp := range cat.QuickPresets {
				if qp.ID == overrideID && len(qp.Items) > 0 {
					presetKind, presetID, presetName = "quick", qp.ID, qp.Name
					break
				}
			}
		case "rule":
			for _, r := range cat.Rules {
				if r.ID == overrideID {
					presetKind, presetID, presetName = "rule", r.ID, r.Name
					break
				}
			}
		}
	}

	switch presetKind {
	case "custom":
		items = slices.Clone(inv.Items)
	case "rule":
		for _, r := range cat.Rules {
			if r.ID == presetID {
				items = slices.Clone(r.Items)
				p := r.Params
				params = &p
				if len(requestedBackends) == 0 && len(r.Backends) > 0 {
					backends = filterOnlineBackends(r.Backends, cat.Backends)
					if !equalStringSets(backends, r.Backends) {
						err = &inviteAccessError{Code: "backend_offline", Message: "指定后端离线或已移除，请重新选择后端。"}
						return
					}
				}
				break
			}
		}
	default: // "quick" or empty
		if presetID == "" {
			var defItems []string
			presetKind, presetID, presetName, defItems = defaultSpacePreset(cat)
			if len(defItems) > 0 {
				items = defItems
			}
		}
		if presetKind == "quick" {
			for _, qp := range cat.QuickPresets {
				if qp.ID == presetID {
					items = slices.Clone(qp.Items)
					if qp.SortBy != "" {
						p := cat.Preferences.LastParams
						p.SortBy = qp.SortBy
						params = &p
					}
					if presetName == "" {
						presetName = qp.Name
					}
					break
				}
			}
		}
	}
	if (len(items) == 0 && presetKind != "custom") || (inv.AllowPick && overrideID != "" && (presetKind != overrideKind || presetID != overrideID)) {
		err = &inviteAccessError{Code: "preset_unavailable", Message: "指定方案已失效，请重新选择方案。"}
	}
	return
}

type invitePreviewOptions struct {
	DiagnosticVersions map[string]string
	Diagnostic         string
	Filter             *model.Filter
	PresetKind         string
	PresetID           string
	Items              []string
	ItemsSet           bool
	Backends           []string
	BackendsSet        bool
	DownloadThreads    int
	UploadThreads      int
}

func (b *Bot) previewInviteInput(ctx context.Context, id string, tg int64, name string, input control.InputRequest, opts invitePreviewOptions) (control.Preview, inviteRecord, launch, error) {
	inv, ln, err := b.claimInvite(ctx, id, tg, name, true)
	if err != nil {
		return control.Preview{}, inv, ln, err
	}
	return b.previewClaimedInviteInput(ctx, inv, ln, tg, input, opts)
}

func (b *Bot) previewClaimedInviteInput(ctx context.Context, inv inviteRecord, ln launch, tg int64, input control.InputRequest, opts invitePreviewOptions) (control.Preview, inviteRecord, launch, error) {
	lg := b.langOf(ctx, tg)
	if opts.DownloadThreads < 0 || opts.UploadThreads < 0 {
		return control.Preview{}, inv, ln, &inviteAccessError{Code: "invalid_request", Message: tr(lg, "测速线程数不能为负数")}
	}
	hasPresetOverride := strings.TrimSpace(opts.PresetKind) != "" || strings.TrimSpace(opts.PresetID) != ""
	hasThreadOverride := opts.DownloadThreads > 0 || opts.UploadThreads > 0
	if !diagnostics.Valid(opts.Diagnostic) {
		return control.Preview{}, inv, ln, &inviteAccessError{Code: "invalid_request", Message: tr(lg, "诊断模式不可用")}
	}
	if !inv.AllowPick && (opts.ItemsSet || hasPresetOverride || hasThreadOverride || opts.Diagnostic != "") {
		return control.Preview{}, inv, ln, &inviteAccessError{Code: "invalid_request", Message: tr(lg, "发起人已锁定本次测试方案与检测项，不允许修改")}
	}
	var overrideBackends []string
	if opts.BackendsSet && len(opts.Backends) > 0 {
		catCheck, cErr := b.ctrl.LightCatalog(ctx, ln.Actor, ln.GroupID, nil)
		if cErr != nil {
			return control.Preview{}, inv, ln, cErr
		}
		// Only enforce the sponsor backend lock when at least one sponsor-selected
		// backend is currently online; if all sponsor backends went offline, allow
		// picking from the space's available online backends instead of deadlocking.
		if !inv.AllowPick && len(inv.Backends) > 0 && !equalStringSets(opts.Backends, inv.Backends) {
			if len(filterOnlineBackends(inv.Backends, catCheck.Backends)) > 0 {
				return control.Preview{}, inv, ln, &inviteAccessError{Code: "invalid_request", Message: tr(lg, "发起人已锁定本次测试方案与检测项，不允许修改")}
			}
		}
		limit := maxBackendsOf(catCheck)
		byID := make(map[string]control.BackendView, len(catCheck.Backends))
		for _, bk := range catCheck.Backends {
			byID[bk.ID] = bk
		}
		seen := make(map[string]bool, len(opts.Backends))
		for _, raw := range opts.Backends {
			bid := strings.TrimSpace(raw)
			if bid == "" || seen[bid] {
				continue
			}
			bk, ok := byID[bid]
			if !ok {
				return control.Preview{}, inv, ln, &inviteAccessError{Code: "invalid_request", Message: trf(lg, "❓ 未知后端：%s", bid)}
			}
			if bk.State == model.BackendOffline {
				return control.Preview{}, inv, ln, &inviteAccessError{Code: "backend_offline", Message: tr(lg, "🔴 该后端当前离线，无法选择")}
			}
			seen[bid] = true
			overrideBackends = append(overrideBackends, bid)
		}
		if len(overrideBackends) == 0 {
			return control.Preview{}, inv, ln, &inviteAccessError{Code: "invalid_request", Message: tr(lg, "请先选择测速后端")}
		}
		if len(overrideBackends) > limit {
			return control.Preview{}, inv, ln, &inviteAccessError{Code: "invalid_request", Message: trf(lg, "🖥 单次最多选择 %d 个后端", limit)}
		}
	}
	var (
		cat                     control.CatalogView
		items, backends         []string
		params                  *control.Params
		effKind, effID, effName string
		err                     error
	)
	if inv.AllowPick && opts.ItemsSet {
		inv.PresetKind, inv.PresetID, inv.PresetName = "custom", "custom", "自定义检测项"
	}
	if len(overrideBackends) > 0 {
		cat, items, backends, params, effKind, effID, effName, err = b.resolveInviteExecution(ctx, ln, inv, opts.PresetKind, opts.PresetID, overrideBackends)
	} else {
		cat, items, backends, params, effKind, effID, effName, err = b.resolveInviteExecution(ctx, ln, inv, opts.PresetKind, opts.PresetID)
	}
	if err != nil {
		return control.Preview{}, inv, ln, err
	}
	if inv.AllowPick && opts.ItemsSet {
		var cleaned []string
		seen := make(map[string]bool, len(opts.Items))
		for _, raw := range opts.Items {
			itemID := strings.TrimSpace(raw)
			if itemID == "" || seen[itemID] {
				continue
			}
			offered, ok := offeredItem(cat.Items, itemID)
			if !ok {
				return control.Preview{}, inv, ln, &inviteAccessError{Code: "invalid_request", Message: trf(lg, "❓ 未知检测项：%s", itemID)}
			}
			if !offered.Enabled {
				return control.Preview{}, inv, ln, &inviteAccessError{Code: "invalid_request", Message: trf(lg, "⛔ %s 当前不可用", itemLabel(lg, offered))}
			}
			seen[itemID] = true
			cleaned = append(cleaned, itemID)
		}
		if len(cleaned) == 0 && (opts.Diagnostic == "" || opts.Diagnostic == diagnostics.Loaded) {
			return control.Preview{}, inv, ln, &inviteAccessError{Code: "invalid_request", Message: tr(lg, "☑️ 请至少选择 1 个检测项")}
		}
		items = cleaned
		effKind, effID, effName = "custom", "custom", "自定义检测项"
	} else if inv.AllowPick && strings.TrimSpace(opts.PresetID) != "" && effID != strings.TrimSpace(opts.PresetID) {
		return control.Preview{}, inv, ln, &inviteAccessError{Code: "invalid_request", Message: tr(lg, "⛔ 所选方案当前不可用")}
	}
	if opts.DownloadThreads > 0 || opts.UploadThreads > 0 || opts.Diagnostic != "" {
		var p control.Params
		if params != nil {
			p = *params
		}
		if opts.DownloadThreads > 0 {
			p.DownloadThreads = opts.DownloadThreads
		}
		if opts.UploadThreads > 0 {
			p.UploadThreads = opts.UploadThreads
		}
		p.Diagnostic = opts.Diagnostic
		p.DiagnosticRevision = ""
		params = &p
	}
	sponsorSess, err := b.loadSession(ctx, ln.Actor, ln.TGID, ln.ID)
	if err != nil {
		return control.Preview{}, inv, ln, err
	}
	effFilter := sponsorSess.Filter
	if effFilter.Empty() && opts.Filter != nil {
		effFilter = *opts.Filter
	}
	if len(items) == 0 && len(sponsorSess.Items) > 0 && inv.PresetKind == "custom" {
		items = slices.Clone(sponsorSess.Items)
	}
	req := control.PreviewRequest{
		DiagnosticVersions: opts.DiagnosticVersions,
		GroupID:            ln.GroupID,
		Input:              input,
		Filter:             effFilter,
		Items:              items,
		Backends:           backends,
		Params:             params,
		ContinuationID:     inv.ID,
	}
	p, err := b.ctrl.Preview(ctx, ln.Actor, req)
	if err != nil {
		return p, inv, ln, err
	}
	if p.Filtered > 0 {
		// Return the invitee's effective preset on the in-memory response without
		// mutating tg_invites.preset_* so abandoning an open invite preserves the
		// sponsor's default preset cleanly.
		if inv.AllowPick && (opts.ItemsSet || (effID != "" && (effKind != inv.PresetKind || effID != inv.PresetID))) {
			inv.PresetKind, inv.PresetID, inv.PresetName = effKind, effID, effName
			if effKind == "custom" {
				inv.Items = slices.Clone(items)
			}
		}
		config, _ := json.Marshal(inviteDraftConfig{effKind, effID, effName})
		now := b.now().Unix()
		res, err := b.db.ExecContext(ctx, `UPDATE tg_invites SET draft_id=?,draft_rev=?,draft_nodes=?,draft_config=?`+currentInviteDraft,
			p.DraftID, p.Revision, p.Filtered, string(config), inv.ID, now, tg, inv.ClaimGeneration, inv.DraftID, inv.DraftRev, tg, now)
		if err != nil {
			b.dropInviteDraft(ctx, ln.Actor, inv.ID, p.DraftID)
			return control.Preview{}, inv, ln, err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			b.dropInviteDraft(ctx, ln.Actor, inv.ID, p.DraftID)
			return control.Preview{}, inv, ln, inviteChanged()
		}
		b.dropInviteDraft(ctx, ln.Actor, inv.ID, inv.DraftID)
		inv.DraftID, inv.DraftRev, inv.DraftNodes, inv.DraftConfig = p.DraftID, p.Revision, p.Filtered, string(config)
	} else {
		b.dropInviteDraft(ctx, ln.Actor, inv.ID, p.DraftID)
	}
	return p, inv, ln, nil
}

type inviteDraftConfig struct{ Kind, ID, Name string }

func (b *Bot) currentInvitePreview(ctx context.Context, ln launch, inv inviteRecord, tg int64) (control.Preview, error) {
	if inv.DraftID == "" {
		return control.Preview{}, inviteChanged()
	}
	p, err := b.ctrl.Draft(ctx, ln.Actor, inv.DraftID)
	if err != nil || p.Revision != inv.DraftRev || p.DraftID != inv.DraftID {
		return control.Preview{}, inviteChanged()
	}
	now := b.now().Unix()
	var ok int
	if err = b.db.QueryRowContext(ctx, "SELECT 1 FROM tg_invites"+currentInviteDraft, inv.ID, now, tg, inv.ClaimGeneration, inv.DraftID, inv.DraftRev, tg, now).Scan(&ok); err != nil {
		return control.Preview{}, inviteChanged()
	}
	return p, nil
}

func applyInvitePreview(inv *inviteRecord, p control.Preview) {
	var cfg inviteDraftConfig
	if json.Unmarshal([]byte(inv.DraftConfig), &cfg) == nil {
		inv.PresetKind, inv.PresetID, inv.PresetName = cfg.Kind, cfg.ID, cfg.Name
	}
	inv.Backends = slices.Clone(p.SelectedBackends)
	if inv.PresetKind == "custom" {
		inv.Items = slices.Clone(p.Selection.Selected)
	}
}

func (b *Bot) commitInviteDraft(ctx context.Context, id string, tg int64, name string, draftID string, draftRev int, expected ...inviteSubmitRequest) (inviteRecord, launch, model.TaskStatus, error) {
	inv, ln, err := b.claimInvite(ctx, id, tg, name, false)
	if err != nil {
		return inv, ln, model.TaskStatus{}, err
	}
	if inv.DraftID == "" || strings.TrimSpace(draftID) == "" {
		return inv, ln, model.TaskStatus{}, &inviteAccessError{Code: "invalid_request", Message: "请先预览有效节点后再提交"}
	}
	p, err := b.currentInvitePreview(ctx, ln, inv, tg)
	if err != nil {
		return inv, ln, model.TaskStatus{}, &inviteAccessError{Code: "invalid_request", Message: "请先预览有效节点后再提交"}
	}
	if p.DraftID != inv.DraftID || p.DraftID != draftID || (draftRev > 0 && p.Revision != draftRev) {
		return inv, ln, model.TaskStatus{}, &inviteAccessError{Code: "conflict", Message: "预览草稿已更新，请重新预览后再提交"}
	}
	// Recheck Mini App choices only on a live claim. Replays retain the
	// invitation's normal used/expired response.
	if len(expected) > 0 {
		req := expected[0]
		if req.Diagnostic != p.Params.Diagnostic {
			return inv, ln, model.TaskStatus{}, &inviteAccessError{Code: "conflict", Message: "诊断条件已变更，请重新预览。"}
		}
		if len(req.Backends) > 0 && len(p.SelectedBackends) > 0 && !equalStringSets(req.Backends, p.SelectedBackends) {
			return inv, ln, model.TaskStatus{}, &inviteAccessError{Code: "conflict", Message: "测速后端已变更，请重新预览后再提交"}
		}
	}
	if p.Params.Diagnostic != "" && (!inv.AllowPick || draftRev != p.Revision) {
		return inv, ln, model.TaskStatus{}, inviteChanged()
	}
	if p.Filtered == 0 {
		return inv, ln, model.TaskStatus{}, &inviteAccessError{Code: "invalid_request", Message: "没有符合条件的有效节点"}
	}
	if name == "" {
		name = inv.ClaimedName
	}
	if name == "" {
		name = strconv.FormatInt(tg, 10)
	}
	nowUnix := b.now().Unix()

	if inv.RequireConfirm {
		res, err := b.db.ExecContext(ctx, `UPDATE tg_invites
			SET state=?, draft_id=?, draft_rev=?, draft_nodes=?, claimed=-1, claimed_by=?, claimed_name=?, invitee_chat=?
			`+currentInviteDraft,
			inviteStatePendingConfirm, p.DraftID, p.Revision, p.Filtered, tg, name, tg,
			inv.ID, nowUnix, tg, inv.ClaimGeneration, inv.DraftID, inv.DraftRev, tg, nowUnix,
		)
		if err != nil {
			return inv, ln, model.TaskStatus{}, err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return inv, ln, model.TaskStatus{}, &inviteAccessError{Code: "conflict", Message: "邀请已处理或状态已变更"}
		}
		inv.State = inviteStatePendingConfirm
		inv.DraftID = p.DraftID
		inv.DraftRev = p.Revision
		inv.DraftNodes = p.Filtered
		inv.ClaimedBy = tg
		inv.ClaimedName = name
		inv.InviteeChat = tg

		// Prepare sponsor session so sponsor can confirm via DM (?start=launch_<id>) or Mini App (?startapp=launch_<id>).
		sponsorSess, sErr := b.loadSession(ctx, ln.Actor, ln.TGID, ln.ID)
		if sErr == nil {
			sponsorSess.Launch = ln.ID
			sponsorSess.GroupID = ln.GroupID
			sponsorSess.restorePreview(p)
			sponsorSess.Input = &control.InputRequest{}
			sponsorSess.Version = p.Revision
			_ = b.saveSession(ctx, sponsorSess, ln.TGID == tg)
			// Best-effort DM notification to sponsor; ignore errors if sponsor never started DM with bot.
			sl := sponsorSess.lang
			prefix := trf(sl, "📨 受邀人已提交 %d 个节点 · 等待你确认", p.Filtered) + "\n"
			if ln.Chat < 0 {
				prefix = trf(sl, "📨 群邀请已提交 %d 个节点 · 确认后在原话题同步进度", p.Filtered) + "\n"
			}
			_ = b.previewCard(ctx, sponsorSess, p, prefix)
		}
		b.clearInviteActiveSlots(ctx, inv.ID)
		if ln.Chat < 0 {
			_ = b.syncGroupInviteCard(ctx, ln, inv, b.langOf(ctx, ln.TGID))
		}
		return inv, ln, model.TaskStatus{}, nil
	}

	// Direct launch mode: acquire atomic commit lock so concurrent clicks produce at most 1 task.
	lockRes, err := b.db.ExecContext(ctx, `UPDATE tg_invites
		SET claimed=-2, claimed_by=?, claimed_name=?, invitee_chat=?
		`+currentInviteDraft,
		tg, name, tg, inv.ID, nowUnix, tg, inv.ClaimGeneration, inv.DraftID, inv.DraftRev, tg, nowUnix,
	)
	if err != nil {
		return inv, ln, model.TaskStatus{}, err
	}
	if n, _ := lockRes.RowsAffected(); n != 1 {
		return inv, ln, model.TaskStatus{}, &inviteAccessError{Code: "conflict", Message: "邀请已处理或正在提交中"}
	}

	status, submitErr := b.ctrl.Submit(ctx, ln.Actor, control.SubmitRequest{DraftID: p.DraftID, Revision: p.Revision})
	if submitErr != nil {
		_, _ = b.db.ExecContext(ctx, "UPDATE tg_invites SET claimed=0 WHERE id=? AND claimed=-2", inv.ID)
		return inv, ln, model.TaskStatus{}, submitErr
	}
	b.clearInviteActiveSlots(ctx, inv.ID)
	inv.State = inviteStateSubmitted
	inv.TaskID = status.TaskID
	inv.Claimed = -1
	inv.ClaimedBy = tg
	inv.ClaimedName = name
	inv.InviteeChat = tg

	if ln.Chat < 0 {
		kind := "group"
		if ln.GroupID == "" {
			kind = "group_personal"
		}
		d := delivery{Task: status.TaskID, Actor: ln.Actor, TG: ln.TGID, Chat: ln.Chat, Thread: ln.Thread, Card: ln.Card, Kind: kind}
		if summary, sumErr := b.ctrl.Summary(ctx, ln.Actor, status.TaskID); sumErr == nil {
			sl := b.langOf(ctx, ln.TGID)
			body := d.groupProgress(sl, summary, status.QueuePosition, status.QueueLength, b.now())
			if keys, kErr := b.groupTaskKeys(ctx, d, summary.State.Terminal()); kErr == nil && ln.Card > 0 {
				unlockMsg := b.lockInviteCard(ln.Chat, ln.Card, inv.ID)
				unlockCard := b.lockCard(d)
				if b.edit(ctx, ln.Chat, ln.Card, body, keys) == nil {
					_ = b.setCard(ctx, d, ln.Card, body)
					_, _ = b.db.ExecContext(ctx, "UPDATE tg_invites SET card_synced_state=? WHERE id=? AND state=?", inviteStateSubmitted, inv.ID, inviteStateSubmitted)
				}
				unlockCard()
				unlockMsg()
			}
		}
	} else {
		cardSess := &session{Actor: ln.Actor, TGID: ln.TGID, ChatID: ln.TGID, Key: "personal", lang: b.langOf(ctx, ln.TGID), TaskID: status.TaskID}
		_ = b.bindPrivateProgressCard(ctx, cardSess, status)
	}
	return inv, ln, status, nil
}

// sweepInvites releases expired 2-minute open-invite claim leases and
// transitions expired invites to terminal state while refreshing group cards.
func (b *Bot) sweepInvites(ctx context.Context) {
	nowUnix := b.now().Unix()

	// 1. Release expired open-invite leases.
	leaseRows, err := b.db.QueryContext(ctx, `SELECT id FROM tg_invites WHERE recipient=0 AND state=? AND claim_expires>0 AND claim_expires<=? AND expires>? LIMIT 20`,
		inviteStateClaimed, nowUnix, nowUnix)
	if err == nil {
		var ids []string
		for leaseRows.Next() {
			var id string
			if leaseRows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		leaseRows.Close()
		for _, id := range ids {
			previous, priorLaunch, readErr := b.readInvite(ctx, id)
			if readErr != nil {
				continue
			}
			res, uErr := b.db.ExecContext(ctx, `UPDATE tg_invites
				SET state=?, claimed_by=0, claimed_name='', claim_expires=0, claimed=0, claim_generation=claim_generation+1, draft_id='', draft_rev=0, draft_nodes=0
				WHERE id=? AND recipient=0 AND state=? AND claim_expires>0 AND claim_expires<=? AND claimed<>-2 AND claim_generation=? AND draft_id=?`,
				inviteStateOpen, id, inviteStateClaimed, nowUnix, previous.ClaimGeneration, previous.DraftID)
			if uErr != nil {
				continue
			}
			if n, _ := res.RowsAffected(); n == 1 {
				b.clearInviteActiveSlots(ctx, id)
				if inv, ln, rErr := b.readInvite(ctx, id); rErr == nil {
					b.dropInviteDraft(ctx, priorLaunch.Actor, id, previous.DraftID)
					_ = b.syncGroupInviteCard(ctx, ln, inv, b.langOf(ctx, ln.TGID))
				}
			}
		}
	}

	// 2. Expire invites whose 15-minute TTL has passed.
	expRows, err := b.db.QueryContext(ctx, `SELECT id FROM tg_invites WHERE state IN (?,?,?) AND expires<=? LIMIT 20`,
		inviteStateOpen, inviteStateClaimed, inviteStatePendingConfirm, nowUnix)
	if err == nil {
		var ids []string
		for expRows.Next() {
			var id string
			if expRows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		expRows.Close()
		for _, id := range ids {
			res, uErr := b.db.ExecContext(ctx, `UPDATE tg_invites
				SET state=?, claimed_by=0, claim_expires=0, draft_id='', draft_rev=0, draft_nodes=0
				WHERE id=? AND state IN (?,?,?) AND expires<=?`,
				inviteStateExpired, id, inviteStateOpen, inviteStateClaimed, inviteStatePendingConfirm, nowUnix)
			if uErr != nil {
				continue
			}
			if n, _ := res.RowsAffected(); n == 1 {
				b.clearInviteActiveSlots(ctx, id)
				if inv, ln, rErr := b.readInvite(ctx, id); rErr == nil {
					_ = b.ctrl.DiscardContinuation(ctx, ln.Actor, id)
					_ = b.syncGroupInviteCard(ctx, ln, inv, b.langOf(ctx, ln.TGID))
				}
			}
		}
	}

	// 3. Sync canceled group cards whose draft was discarded from DM or Web.
	cancelRows, err := b.db.QueryContext(ctx, `SELECT id FROM tg_invites WHERE state=? AND card_synced_state<>? LIMIT 20`,
		inviteStateCanceled, inviteStateCanceled)
	if err == nil {
		var ids []string
		for cancelRows.Next() {
			var id string
			if cancelRows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		cancelRows.Close()
		for _, id := range ids {
			b.syncCanceledInviteCard(ctx, id)
		}
	}
}

// authorizeInviteTask verifies that tg (either sponsor or the verified invitee
// of this single invite) is still permitted to read the invite's single task.
func (b *Bot) authorizeInviteTask(ctx context.Context, invID, taskID string, tg int64) (inviteRecord, launch, bool, error) {
	var (
		inv inviteRecord
		ln  launch
		err error
	)
	if invID != "" {
		inv, ln, err = b.readInvite(ctx, invID)
	} else {
		var ok bool
		inv, ln, ok = b.inviteByTask(ctx, taskID)
		if !ok {
			err = sql.ErrNoRows
		}
	}
	if err != nil {
		return inviteRecord{}, launch{}, false, &inviteAccessError{Code: "not_found", Message: "邀请记录不存在"}
	}
	if inv.TaskID == "" || (taskID != "" && inv.TaskID != taskID) {
		return inv, ln, false, &inviteAccessError{Code: "not_found", Message: "该邀请尚未生成测试任务"}
	}
	isSponsor := tg == ln.TGID
	isInvitee := tg > 0 && tg == inv.ClaimedBy
	if !isSponsor && !isInvitee {
		return inv, ln, false, &inviteAccessError{Code: "forbidden", Message: "你无权查看此次邀请的测试报告"}
	}
	currentSponsor, err := b.ctrl.ResolveTelegram(ctx, strconv.FormatInt(ln.TGID, 10))
	if err != nil || currentSponsor != ln.Actor {
		return inv, ln, isSponsor, &inviteAccessError{Code: "sponsor_changed", Message: "发起人账号绑定已变更"}
	}
	if ln.Chat < 0 {
		groupID := strconv.FormatInt(ln.Chat, 10)
		g, err := b.ctrl.Group(ctx, groupID)
		if err != nil || !g.Enabled || !g.Policy.Enabled {
			return inv, ln, isSponsor, &inviteAccessError{Code: "group_disabled", Message: "本群已停用，无法查看报告"}
		}
		if isSponsor {
			if _, err := b.ctrl.RequireGroup(ctx, ln.Actor, groupID, false); err != nil {
				return inv, ln, true, &inviteAccessError{Code: "group_disabled", Message: "群权限已变更，无法查看报告"}
			}
		} else {
			m, err := b.membership(ctx, groupID, strconv.FormatInt(tg, 10))
			if err != nil || !m.Member {
				return inv, ln, false, &inviteAccessError{Code: "not_group_member", Message: "你已不在该群中，无法查看报告"}
			}
		}
	}
	return inv, ln, isSponsor, nil
}

// --- Personal Private /invite (retired self-invite slot state machine per R5) ---

func (b *Bot) selfInvite(ctx context.Context, s *session, _ string) error {
	if ok, err := b.requireUser(ctx, s); !ok || err != nil {
		return err
	}
	l := s.lang
	text := hb(tr(l, "📨 群组邀请与私聊开测")) + "\n" +
		tr(l, "/invite 用于在群聊中邀请群成员提交节点测试。") + "\n" +
		trf(l, "在私聊中请直接发送订阅链接、分享链接或配置文件，或使用 %s 快捷开测。", hcode(tr(l, "/test 链接")))
	return b.card(ctx, s, text,
		[]choice{{lblSettings, "settings", ""}, {lblHelp, "help", ""}},
		navRow(homeChoice()),
	)
}

// --- Bot Private Chat Invitee Flow (R4) ---

func (b *Bot) inviteGuidanceCard(ctx context.Context, actor string, tg int64, ln launch, inv inviteRecord, lg lang) (string, keyboard, error) {
	cat, _ := b.ctrl.LightCatalog(ctx, ln.Actor, ln.GroupID, inv.Backends)
	remainMin := max(1, int(time.Until(time.Unix(inv.Expires, 0)).Minutes()+0.5))
	if !b.now().IsZero() {
		remainMin = max(1, int(time.Unix(inv.Expires, 0).Sub(b.now()).Minutes()+0.5))
	}
	deadline := time.Unix(inv.Expires, 0).Local().Format("15:04")
	groupTitle := inv.GroupTitle
	if groupTitle == "" {
		groupTitle = ln.GroupID
	}
	lines := []string{
		fact(lg, "来源群", esc(groupTitle)),
		fact(lg, "发起人", esc(inv.SponsorName)),
		fact(lg, "额度", esc(b.inviteQuotaDisplay(ctx, lg, ln.Chat, ln.GroupID))),
		fact(lg, "方案", esc(b.invitePresetDisplay(lg, inv))),
		fact(lg, "后端", esc(backendNamesSummary(cat, inv.Backends))),
		fact(lg, "模式", esc(b.inviteModeDisplay(lg, inv))),
		fact(lg, "有效期", esc(trf(lg, "约 %d 分钟（截止 %s）", remainMin, deadline))),
		fact(lg, "隐私", esc(tr(lg, "原始订阅仅用于本次解析，绝不发往群聊"))),
	}
	if sponsorSess, sErr := b.loadSession(ctx, ln.Actor, ln.TGID, ln.ID); sErr == nil && !sponsorSess.Filter.Empty() {
		lines = append(lines, fact(lg, "预设筛选", filterSummary(lg, sponsorSess.Filter)))
	}
	prompt := tr(lg, "请直接发送订阅链接、分享链接或 Clash/Mihomo YAML 配置文件，解析通过后将直接开测。")
	if inv.RequireConfirm {
		prompt = tr(lg, "请直接发送订阅链接、分享链接或 Clash/Mihomo YAML 配置文件，解析通过后将提交给发起人确认。")
	}
	text := hb(tr(lg, "📨 受邀提交节点")) + "\n<blockquote>" + strings.Join(lines, "\n") + "</blockquote>\n" + prompt

	var keys keyboard
	if b.cfg.MiniAppName != "" {
		if name, err := b.botName(ctx); err == nil {
			keys = append(keys, []button{{Text: tr(lg, lblAppSubmit), URL: miniAppURL(name, b.cfg.MiniAppName, "invite_"+inv.ID), Style: "primary"}})
		}
	}
	var rows [][]choice
	if inv.AllowPick {
		rows = append(rows, []choice{{lblPresets, "inv-dm-presets", inv.ID}, {lblPickItems, "inv-dm-items", inv.ID}})
	}
	rows = append(rows, []choice{{lblAbandonInvite, "inv-dm-abandon", inv.actionValue()}})
	dmSess := &session{Actor: actor, TGID: tg, ChatID: tg, Key: "invite_" + inv.ID, lang: lg}
	btnKeys, err := b.keys(ctx, dmSess, rows)
	if err != nil {
		return "", nil, err
	}
	keys = append(keys, btnKeys...)
	return text, keys, nil
}

func (b *Bot) invitePreviewConfirmCard(ctx context.Context, actor string, tg int64, ln launch, inv inviteRecord, p control.Preview, filter model.Filter, lg lang) (string, keyboard, error) {
	applyInvitePreview(&inv, p)
	cat, _ := b.ctrl.LightCatalog(ctx, ln.Actor, ln.GroupID, inv.Backends)
	nodeText := trf(lg, "%d 个有效节点", p.Filtered)
	if p.Valid != p.Filtered {
		nodeText = trf(lg, "共 %d 个，筛选后 %d 个", p.Valid, p.Filtered)
	}
	lines := []string{
		fact(lg, "节点", esc(nodeText)),
		fact(lg, "额度", esc(b.inviteQuotaDisplay(ctx, lg, ln.Chat, ln.GroupID))),
		fact(lg, "方案", esc(b.invitePresetDisplay(lg, inv))),
		fact(lg, "后端", esc(backendNamesSummary(cat, inv.Backends))),
		fact(lg, "模式", esc(b.inviteModeDisplay(lg, inv))),
	}
	if !filter.Empty() {
		lines = append(lines, fact(lg, "筛选", filterSummary(lg, filter)))
	}
	if warnings := summarizeWarnings(lg, p.Warnings); len(warnings) > 0 {
		lines = append(lines, fact(lg, "提示", esc(strings.Join(warnings, "；"))))
	}
	text := hb(tr(lg, "📋 受邀预览确认")) + "\n<blockquote>" + strings.Join(lines, "\n") + "</blockquote>"

	cta := lblConfirmRun
	if p.Params.Diagnostic != "" {
		cta = lblStartDiagnostic
		text = b.diagnosticPreviewText(ctx, ln.Actor, p, lg) + "\n" + text
	}
	if inv.RequireConfirm {
		cta = lblSubmitSponsorConfirm
	}
	rows := [][]choice{
		{{cta, "inv-dm-confirm", inv.ID + "|" + draftVersion(p.DraftID, p.Revision)}},
	}
	if inv.AllowPick {
		rows = append(rows, []choice{{lblPresets, "inv-dm-presets", inv.ID}, {lblPickItems, "inv-dm-items", inv.ID}})
	}
	// A Mini App draft can be confirmed or used as the starting selection
	// for new input. Keyword filtering needs matching local input.
	current, _ := b.loadSession(ctx, actor, tg, "invite_"+inv.ID)
	if current != nil && current.Input != nil && current.DraftID == p.DraftID && current.Revision == p.Revision {
		rows = append(rows, []choice{{lblKeywordFilter, "inv-dm-filter", inv.ID}, {lblResend, "inv-dm-resend", inv.actionValue()}})
	} else {
		rows = append(rows, []choice{{lblResend, "inv-dm-resend", inv.actionValue()}})
	}
	rows = append(rows, []choice{{lblAbandonInvite, "inv-dm-abandon", inv.actionValue()}})
	dmSess := &session{Actor: actor, TGID: tg, ChatID: tg, Key: "invite_" + inv.ID, lang: lg}
	keys, err := b.keys(ctx, dmSess, rows)
	return text, keys, err
}

func (b *Bot) openInvite(ctx context.Context, actor string, tg int64, payload string, from *User) error {
	lg := b.langOf(ctx, tg)
	id, legacyMode := invitePayloadParts(payload)
	inv, ln, err := b.claimInvite(ctx, id, tg, displayUserName(from), true)
	if err != nil {
		var accErr *inviteAccessError
		if errors.As(err, &accErr) {
			return b.reply(ctx, tg, tr(lg, inviteErrorBanner(accErr.Code)))
		}
		return b.reply(ctx, tg, tr(lg, "⌛ 邀请已过期、已填写或不属于你"))
	}

	slot := "invite_" + inv.ID
	if ln.Chat > 0 && legacyMode != "" {
		slot = "invite_" + legacyMode + "_" + inv.ID
	}
	dmSess := &session{Key: slot, Actor: actor, TGID: tg, ChatID: tg, Launch: inv.ID, lang: lg}
	if inv.DraftID != "" {
		if p, pErr := b.currentInvitePreview(ctx, ln, inv, tg); pErr == nil && p.Filtered > 0 {
			previous, _ := b.loadSession(ctx, actor, tg, slot)
			dmSess.restorePreview(p)
			dmSess.InviteDiagnostic = p.Params.Diagnostic
			if previous != nil && previous.DraftID == p.DraftID && previous.Revision == p.Revision {
				dmSess.Input = previous.Input
			}
			if err = b.saveSession(ctx, dmSess, true); err != nil {
				return err
			}
			text, keys, kErr := b.invitePreviewConfirmCard(ctx, actor, tg, ln, inv, p, p.Filter, lg)
			if kErr != nil {
				return kErr
			}
			_, err = b.client.sendCard(ctx, tg, 0, text, keys)
			return err
		}
	}
	if err = b.saveSession(ctx, dmSess, true); err != nil {
		return err
	}

	// Group invitation: render rich structured R4 guidance card with action buttons.
	if ln.Chat < 0 {
		text, keys, err := b.inviteGuidanceCard(ctx, actor, tg, ln, inv, lg)
		if err != nil {
			return err
		}
		_, err = b.client.sendCard(ctx, tg, 0, text, keys)
		return err
	}

	// Personal self-invite (DM /invite): concise prompt with filter hint and exit button.
	hint := tr(lg, "可发送「订阅链接 香港 过期」，或在文件说明写 /filter 香港 过期。仅排除时用 * 占位。")
	if sponsorSess, sErr := b.loadSession(ctx, ln.Actor, ln.TGID, ln.ID); sErr == nil && !sponsorSess.Filter.Empty() {
		hint = tr(lg, "本次邀请的节点筛选") + "\n" + filterSummary(lg, sponsorSess.Filter)
	}
	label := localizedPresetLabel(lg, inv.PresetKind, inv.PresetID, inv.PresetName)
	prompt := hb(trf(lg, "📨 快捷提交 · %s", label)) + "\n" + tr(lg, "请发送订阅链接、节点链接或配置文件。") + "\n" + hint
	keys, err := b.keys(ctx, dmSess, [][]choice{{{lblAbandonInvite, "inv-dm-abandon", inv.actionValue()}}})
	if err != nil {
		return err
	}
	_, err = b.client.sendCard(ctx, tg, 0, prompt, keys)
	return err
}

func inviteErrorBanner(code string) string {
	switch code {
	case "canceled":
		return "⏹ 测试邀请已取消"
	case "expired":
		return "⌛ 测试邀请已过期（超过 15 分钟有效期）"
	case "used":
		return "✅ 测试邀请已使用"
	case "wrong_recipient":
		return "🚫 此邀请已定向发给其他群成员，不属于你"
	case "claim_expired":
		return "⌛ 领取已过期，本次输入未提交。请重新打开邀请，或再次发送进行个人测试。"
	case "claimed_by_other":
		return "⏳ 开放邀请 · 他人填写中，若对方放弃或 2 分钟内未提交将自动释放"
	case "not_group_member":
		return "🚫 仅当前群成员可参与此邀请"
	case "group_disabled":
		return "🚫 本群暂未开通测试或群权限已变更"
	case "sponsor_changed":
		return "🚫 发起人身份已变更，请重新发起"
	default:
		return "⌛ 邀请已过期、已填写或不属于你"
	}
}

func (b *Bot) receiveInvite(ctx context.Context, m *Message, payload string) error {
	tg := m.From.ID
	lg := b.langOf(ctx, tg)
	actor, err := b.ctrl.ResolveTelegram(ctx, strconv.FormatInt(tg, 10))
	if err != nil {
		return err
	}
	id, _ := invitePayloadParts(payload)
	inv, ln, err := b.claimInvite(ctx, id, tg, displayUserName(m.From), false)
	if err != nil {
		var accErr *inviteAccessError
		if errors.As(err, &accErr) {
			b.clearInviteActiveSlotForUser(ctx, tg, id)
			return b.reply(ctx, tg, tr(lg, inviteErrorBanner(accErr.Code)))
		}
		return b.reply(ctx, tg, tr(lg, "⌛ 邀请已失效或已填写"))
	}

	slot := "invite_" + payload
	dmSess, _ := b.loadSession(ctx, actor, tg, slot)
	dmSess.Key = slot
	dmSess.Launch = inv.ID
	dmSess.lang = lg
	if m.Document != nil || dmSess.Pending != "inv-filter" {
		b.sendTyping(tg, 0, "typing")
	}

	// Handle keyword filter reply when invitee tapped "🔍 关键词筛选" on preview confirmation card.
	if m.Document == nil && dmSess.Pending == "inv-filter" && dmSess.Input != nil {
		raw := strings.TrimSpace(m.Text)
		dmSess.Pending = ""
		if strings.EqualFold(raw, "clear") || raw == "清除" || raw == "*" {
			dmSess.Filter = model.Filter{}
		} else {
			tokens := splitArgs(raw)
			if len(tokens) == 1 && !strings.ContainsAny(tokens[0], "|.*+?()[]") {
				dmSess.Filter = model.Filter{Include: []string{tokens[0]}}
			} else {
				f, fErr := inviteFilter(lg, tokens)
				if fErr != nil {
					return b.reply(ctx, tg, esc(fErr.Error()))
				}
				dmSess.Filter = f
			}
		}
		opts, cleared := inviteeDMPreviewOptions(inv, dmSess, &dmSess.Filter)
		if cleared {
			_ = b.saveSession(ctx, dmSess, true)
		}
		p, updatedInv, updatedLn, pErr := b.previewClaimedInviteInput(ctx, inv, ln, tg, *dmSess.Input, opts)
		if pErr != nil || p.Filtered == 0 {
			_ = b.saveSession(ctx, dmSess, true)
			return b.reply(ctx, tg, formatInputFailure(lg, p, pErr))
		}
		dmSess.DraftID, dmSess.Revision = p.DraftID, p.Revision
		_ = b.saveSession(ctx, dmSess, true)
		text, keys, err := b.invitePreviewConfirmCard(ctx, actor, tg, updatedLn, updatedInv, p, dmSess.Filter, lg)
		if err != nil {
			return err
		}
		_, err = b.client.replyCard(ctx, tg, 0, text, keys, m.MessageID)
		return err
	}

	// Parse input (text subscription/share links/YAML or uploaded document <= 16 MiB) + optional inline filter.
	text := strings.TrimSpace(m.Text)
	var filterArgs string
	if m.Document == nil && !strings.ContainsAny(text, "\n\r") {
		if i := strings.IndexAny(text, " \t"); i > 0 && isSubscriptionURL(text[:i]) {
			text, filterArgs = text[:i], text[i:]
		}
	} else if cmd, args := splitCommand(strings.TrimSpace(m.Caption)); m.Document != nil && cmd == "filter" && strings.HasPrefix(strings.TrimSpace(m.Caption), "/") {
		filterArgs = args
	}

	sponsorSess, err := b.loadSession(ctx, ln.Actor, ln.TGID, ln.ID)
	if err != nil {
		return err
	}
	var filterOverride *model.Filter
	if filterArgs != "" {
		if !sponsorSess.Filter.Empty() {
			return b.reply(ctx, tg, tr(lg, "邀请已指定筛选，请直接发送订阅链接或文件。"))
		}
		f, fErr := inviteFilter(lg, splitArgs(filterArgs))
		if fErr != nil {
			return b.reply(ctx, tg, esc(fErr.Error()))
		}
		filterOverride = &f
		dmSess.Filter = f
	} else if !dmSess.Filter.Empty() {
		f := dmSess.Filter
		filterOverride = &f
	}

	input, ok := DetectInput(text)
	if doc := m.Document; doc != nil {
		if doc.FileSize > 16<<20 {
			return b.reply(ctx, tg, tr(lg, "❌ 文件超过 16 MiB"))
		}
		file, err := b.client.GetFile(ctx, doc.FileID)
		if err != nil {
			return b.reply(ctx, tg, tr(lg, "❌ 无法读取文件，请重新发送"))
		}
		data, err := b.client.DownloadFile(ctx, file.FilePath)
		if err != nil {
			return b.reply(ctx, tg, tr(lg, "❌ 无法读取文件，请重新发送"))
		}
		input = control.InputRequest{Value: string(data), FileName: doc.FileName}
		ok = true
	}
	if !ok {
		return b.reply(ctx, tg, tr(lg, msgNoInput))
	}

	opts, cleared := inviteeDMPreviewOptions(inv, dmSess, filterOverride)
	if cleared {
		_ = b.saveSession(ctx, dmSess, true)
	}
	p, updatedInv, updatedLn, pErr := b.previewClaimedInviteInput(ctx, inv, ln, tg, input, opts)
	if conflict := inviteSelectionConflict(pErr); conflict != nil {
		dmSess.Input = &input
		dmSess.DraftID, dmSess.Revision = "", 0
		if err = b.saveSession(ctx, dmSess, true); err != nil {
			return err
		}
		body, keys, kErr := b.inviteSelectionCard(ctx, dmSess, inv, conflict)
		if kErr != nil {
			return kErr
		}
		_, err = b.client.replyCard(ctx, tg, 0, body, keys, m.MessageID)
		return err
	}
	if pErr != nil && opts.Diagnostic != "" {
		dmSess.InviteDiagnostic, dmSess.InviteVersions = "", nil
		if err = b.saveSession(ctx, dmSess, true); err != nil {
			return err
		}
		text, keys, err := b.inviteGuidanceCard(ctx, actor, tg, ln, inv, lg)
		if err != nil {
			return err
		}
		_, err = b.client.replyCard(ctx, tg, 0, tr(lg, diagFailure)+"\n"+text, keys, m.MessageID)
		return err
	}
	if pErr != nil || p.Filtered == 0 {
		return b.reply(ctx, tg, formatInputFailure(lg, p, pErr))
	}

	// Personal self-invite in direct mode submits straight into a single live progress card.
	if updatedLn.Chat > 0 && p.Params.Diagnostic == "" {
		if updatedInv.RequireConfirm {
			// Custom item picker for self-invite: transition to pending_confirm so
			// "在工作台继续" (?startapp=launch_<id>) passes lookupLaunch cleanly.
			now := b.now().Unix()
			res, updateErr := b.db.ExecContext(ctx, `UPDATE tg_invites SET state=?,claimed=-1`+currentInviteDraft, inviteStatePendingConfirm, inv.ID, now, tg, updatedInv.ClaimGeneration, p.DraftID, p.Revision, tg, now)
			if updateErr != nil {
				return updateErr
			}
			if n, _ := res.RowsAffected(); n != 1 {
				return b.reply(ctx, tg, tr(lg, toastExpired))
			}
			sponsorSess.Launch = updatedLn.ID
			sponsorSess.restorePreview(p)
			sponsorSess.Items = []string{}
			sponsorSess.Input = &control.InputRequest{}
			sponsorSess.Version = p.Revision
			if err := b.saveSession(ctx, sponsorSess, true); err != nil {
				return err
			}
			b.clearInviteActiveSlots(ctx, inv.ID)
			return b.itemsCategoryOverviewCard(ctx, sponsorSess)
		}
		_, _, _, submitErr := b.commitInviteDraft(ctx, inv.ID, tg, displayUserName(m.From), p.DraftID, p.Revision)
		if submitErr != nil {
			return b.replyControlError(ctx, tg, submitErr)
		}
		return nil
	}

	// Group invitation (R2): when input is valid with no blocking issues,
	// immediately commit (direct launch if RequireConfirm==false, or submit for
	// sponsor approval if RequireConfirm==true) without a second confirmation tap.
	quotaBlocked, _ := previewQuotaStatus(p)
	hasBlocker := p.Params.Diagnostic != "" || allBackendsOffline(p.Backends) || len(p.Unavailable) > 0 || len(p.Restrictions) > 0 || quotaBlocked || len(p.Selection.Selected) == 0
	if !hasBlocker {
		committedInv, committedLn, _, submitErr := b.commitInviteDraft(ctx, inv.ID, tg, displayUserName(m.From), p.DraftID, p.Revision)
		if submitErr == nil {
			text, keys := b.inviteSubmittedReceipt(ctx, committedInv, committedLn, lg)
			_, err = b.client.replyCard(ctx, tg, 0, text, keys, m.MessageID)
			return err
		}
		var accErr *inviteAccessError
		if errors.As(submitErr, &accErr) {
			b.clearInviteActiveSlotForUser(ctx, tg, inv.ID)
			return b.reply(ctx, tg, tr(lg, inviteErrorBanner(accErr.Code)))
		}
		var reqErr *control.RequestError
		if errors.As(submitErr, &reqErr) {
			return b.replyControlError(ctx, tg, submitErr)
		}
		return b.reply(ctx, tg, tr(lg, "❌ 提交失败，请稍后重试"))
	}

	// Fixable blocking condition: fall back to the interactive DM preview card
	// so the invitee can adjust preset/items/filter, resend, or abandon.
	dmSess.Input = &input
	dmSess.DraftID = p.DraftID
	dmSess.Revision = p.Revision
	dmSess.Pending = ""
	if err := b.saveSession(ctx, dmSess, true); err != nil {
		return err
	}
	effFilter := sponsorSess.Filter
	if effFilter.Empty() {
		effFilter = dmSess.Filter
	}
	cardText, keys, err := b.invitePreviewConfirmCard(ctx, actor, tg, updatedLn, updatedInv, p, effFilter, lg)
	if err != nil {
		return err
	}
	_, err = b.client.replyCard(ctx, tg, 0, cardText, keys, m.MessageID)
	return err
}

func inviteSelectionConflict(err error) *inviteAccessError {
	var conflict *inviteAccessError
	if errors.As(err, &conflict) && (conflict.Code == "backend_offline" || conflict.Code == "preset_unavailable") {
		return conflict
	}
	return nil
}

const retryInvitePreview = "🔄 重新检查"

func (b *Bot) inviteSelectionCard(ctx context.Context, s *session, inv inviteRecord, conflict *inviteAccessError) (string, keyboard, error) {
	rows := [][]choice{{{retryInvitePreview, "inv-dm-back", inv.ID}}}
	if inv.AllowPick && conflict.Code == "preset_unavailable" {
		rows = append(rows, []choice{{lblPresets, "inv-dm-presets", inv.ID}})
	}
	rows = append(rows, []choice{{lblResend, "inv-dm-resend", inv.actionValue()}, {lblAbandonInvite, "inv-dm-abandon", inv.actionValue()}})
	keys, err := b.keys(ctx, s, rows)
	return tr(s.lang, conflict.Message) + "\n" + tr(s.lang, "已保留输入，尚未开测。请在发起人调整配置后重新检查。"), keys, err
}

func (b *Bot) inviteSubmittedReceipt(ctx context.Context, committedInv inviteRecord, committedLn launch, lg lang) (string, keyboard) {
	var keys keyboard
	if link := groupMessageLink(committedLn.Chat, committedLn.Card); link != "" {
		keys = append(keys, []button{{Text: tr(lg, lblBackGroup), URL: link, Style: "primary"}})
	}
	if committedInv.State == inviteStatePendingConfirm {
		text := hb(tr(lg, "📤 已提交给发起人确认")) + "\n" +
			trf(lg, "已接收 %d 个节点，发起人确认后将在原群话题同步进度。", committedInv.DraftNodes)
		return text, keys
	}
	hint := tr(lg, "进度已同步到原群话题，完成后可点击群卡片「私聊看原图」获取完整报告。")
	if committedLn.Chat < 0 {
		kind := "group"
		if committedLn.GroupID == "" {
			kind = "group_personal"
		}
		if pub, _, _ := b.groupImagePolicy(ctx, delivery{Task: committedInv.TaskID, Chat: committedLn.Chat, Kind: kind}); pub {
			hint = tr(lg, "进度已同步到原群话题，完成后可在群卡片点击「群内发原图」获取完整无损报告。")
		}
	}
	text := hb(tr(lg, "🚀 已开始测试")) + "\n" + hint
	return text, keys
}

func updatedPresetKind(s *session) string {
	if s == nil || s.Role == "" {
		return ""
	}
	kind, _, _ := strings.Cut(s.Role, "|")
	return kind
}

func updatedPresetID(s *session) string {
	if s == nil || s.Role == "" {
		return ""
	}
	_, id, _ := strings.Cut(s.Role, "|")
	return id
}

// inviteeDMPreviewOptions builds preview options from an invitee's DM session.
// When the sponsor has locked the invite (AllowPick == false), any stale DM
// preset or custom-item choices are cleared instead of being forwarded as
// overrides, preventing a mid-flight lock from deadlocking DM submission.
func inviteeDMPreviewOptions(inv inviteRecord, dmSess *session, filter *model.Filter) (invitePreviewOptions, bool) {
	opts := invitePreviewOptions{Filter: filter}
	if dmSess == nil {
		return opts, false
	}
	opts.Diagnostic, opts.DiagnosticVersions = dmSess.InviteDiagnostic, dmSess.InviteVersions
	if !inv.AllowPick {
		cleared := dmSess.Role != "" || dmSess.ItemsKnown || len(dmSess.Items) > 0
		if cleared {
			dmSess.Role = ""
			dmSess.Items = nil
			dmSess.ItemsKnown = false
		}
		return opts, cleared
	}
	if dmSess.ItemsKnown {
		opts.Items = dmSess.Items
		opts.ItemsSet = true
		return opts, false
	}
	opts.PresetKind = updatedPresetKind(dmSess)
	opts.PresetID = updatedPresetID(dmSess)
	return opts, false
}

func groupMessageLink(chatID, msgID int64) string {
	if target, ok := strings.CutPrefix(strconv.FormatInt(chatID, 10), "-100"); ok && msgID > 0 {
		return fmt.Sprintf("https://t.me/c/%s/%d", target, msgID)
	}
	return ""
}

func (b *Bot) handleInviteeDMAction(ctx context.Context, q *CallbackQuery, a actionRecord, actor string, lg lang) error {
	toast := func(text string) error { return b.answer(ctx, q.ID, tr(lg, text)) }
	tg := q.From.ID

	// Invitee single-task pagination callbacks (for restricted/personal group invite reports).
	if a.Command == "inv-page" || a.Command == "inv-pages-all" || a.Command == "inv-pages" {
		invID, pageStr, _ := strings.Cut(a.Value, "|")
		inv, ln, _, authErr := b.authorizeInviteTask(ctx, invID, "", tg)
		if authErr != nil {
			return toast("🚫 群成员身份或群策略已变更，无法查看报告")
		}
		res, err := b.ctrl.Result(ctx, ln.Actor, inv.TaskID)
		if err != nil {
			return toast("❌ 暂时无法获取报告")
		}
		_ = b.answer(ctx, q.ID, "")
		if a.Command == "inv-pages-all" {
			sponsorActor := ln.Actor
			replyMsgID := q.Message.MessageID
			b.sendTyping(tg, 0, "upload_photo")
			return b.offloadDelivery(ctx, func(bgCtx context.Context) error {
				return b.sendInviteeAllPages(bgCtx, sponsorActor, tg, replyMsgID, res)
			})
		}
		if a.Command == "inv-pages" {
			_, size, total, oErr := b.reportOptions(ctx, ln.Actor, res, lg)
			if oErr != nil {
				return oErr
			}
			text, keys, pErr := b.inviteePagePicker(ctx, invID, tg, res, size, total, atoi(pageStr), lg)
			if pErr != nil {
				return pErr
			}
			return b.edit(ctx, tg, q.Message.MessageID, text, keys)
		}
		sponsorActor := ln.Actor
		replyMsgID := q.Message.MessageID
		pageNum := atoi(pageStr)
		b.sendTyping(tg, 0, "upload_photo")
		return b.offloadDelivery(ctx, func(bgCtx context.Context) error {
			return b.sendInviteeSinglePage(bgCtx, sponsorActor, tg, replyMsgID, res, pageNum)
		})
	}

	invID, extra, _ := strings.Cut(a.Value, "|")

	if a.Command == "inv-dm-abandon" || a.Command == "inv-slot-leave" || a.Command == "inv-dm-resend" {
		version, payload, _ := strings.Cut(extra, "|")
		seen, ln, err := b.readInvite(ctx, invID)
		if err != nil || seen.ClaimedBy != tg || seen.actionValue() != invID+"|"+version {
			return toast("🔄 草稿已更新，请使用最新卡片")
		}
		if a.Command != "inv-dm-resend" {
			var held Message
			var slot string
			if a.Command == "inv-slot-leave" {
				if json.Unmarshal([]byte(payload), &held) != nil || held.From == nil || held.From.ID != tg || held.Chat.ID != tg || a.Key == "" {
					return toast(toastExpired)
				}
				slot = a.Key
			}
			if _, _, err = b.releaseClaim(ctx, seen, ln, tg, slot); err != nil {
				return toast(toastExpired)
			}
			_ = b.answer(ctx, q.ID, tr(lg, "👋 已放弃本次邀请"))
			if err = b.edit(ctx, tg, q.Message.MessageID, tr(lg, "👋 已退出本次邀请，未提交任何测试。"), nil); err != nil {
				return err
			}
			if slot != "" {
				return b.privateMessage(ctx, &held)
			}
			return nil
		}
	}
	// The invitee sent another command while submitting (inviteSlotConfirm).
	if a.Command == "inv-slot-keep" {
		_ = b.answer(ctx, q.ID, "")
		text := hb(tr(lg, "✍️ 继续提交邀请")) + "\n" + tr(lg, "请直接发送订阅链接、分享链接或 Clash/Mihomo YAML 配置文件。")
		if !b.inviteSlotLive(ctx, tg, invID) {
			text = tr(lg, "⌛ 邀请已失效或已填写")
		}
		return b.edit(ctx, tg, q.Message.MessageID, text, nil)
	}
	inv, ln, err := b.claimInvite(ctx, invID, tg, displayUserName(q.From), false)
	if err != nil {
		var accErr *inviteAccessError
		if errors.As(err, &accErr) {
			b.clearInviteActiveSlotForUser(ctx, tg, invID)
			return toast(inviteErrorBanner(accErr.Code))
		}
		return toast("⌛ 邀请已失效")
	}

	dmSess, _ := b.loadSession(ctx, actor, tg, "invite_"+inv.ID)
	dmSess.Key = "invite_" + inv.ID
	dmSess.Launch = inv.ID
	dmSess.lang = lg

	// Apply any temporary invitee preset or custom item override stored in dmSess
	// without mutating tg_invites (so abandoning an open invite keeps sponsor's default).
	displayInv := inv
	if inv.AllowPick {
		if dmSess.ItemsKnown && len(dmSess.Items) > 0 {
			displayInv.PresetKind = "custom"
			displayInv.PresetID = "custom"
			displayInv.PresetName = "自定义检测项"
			displayInv.Items = slices.Clone(dmSess.Items)
		} else if dmSess.Role != "" {
			if _, _, _, _, effKind, effID, effName, rErr := b.resolveInviteExecution(ctx, ln, inv, updatedPresetKind(dmSess), updatedPresetID(dmSess)); rErr == nil && effID != "" {
				displayInv.PresetKind, displayInv.PresetID, displayInv.PresetName = effKind, effID, effName
			}
		}
	}

	switch a.Command {
	case "inv-dm-back":
		_ = b.answer(ctx, q.ID, "")
		var flt *model.Filter
		if !dmSess.Filter.Empty() {
			f := dmSess.Filter
			flt = &f
		}
		opts, cleared := inviteeDMPreviewOptions(inv, dmSess, flt)
		if cleared {
			_ = b.saveSession(ctx, dmSess, true)
		}
		if dmSess.Input != nil {
			if p, updatedInv, updatedLn, pErr := b.previewClaimedInviteInput(ctx, inv, ln, tg, *dmSess.Input, opts); pErr == nil && p.Filtered > 0 {
				dmSess.DraftID, dmSess.Revision = p.DraftID, p.Revision
				_ = b.saveSession(ctx, dmSess, true)
				effFilter := dmSess.Filter
				if sponsorSess, sErr := b.loadSession(ctx, updatedLn.Actor, updatedLn.TGID, updatedLn.ID); sErr == nil && !sponsorSess.Filter.Empty() {
					effFilter = sponsorSess.Filter
				}
				text, keys, err := b.invitePreviewConfirmCard(ctx, actor, tg, updatedLn, updatedInv, p, effFilter, lg)
				if err != nil {
					return err
				}
				return b.edit(ctx, tg, q.Message.MessageID, text, keys)
			} else if conflict := inviteSelectionConflict(pErr); conflict != nil {
				body, keys, kErr := b.inviteSelectionCard(ctx, dmSess, inv, conflict)
				if kErr != nil {
					return kErr
				}
				return b.edit(ctx, tg, q.Message.MessageID, body, keys)
			}
		}
		text, keys, err := b.inviteGuidanceCard(ctx, actor, tg, ln, displayInv, lg)
		if err != nil {
			return err
		}
		return b.edit(ctx, tg, q.Message.MessageID, text, keys)

	case "inv-dm-items":
		if !inv.AllowPick {
			return toast("🔒 发起人已锁定本次测试方案")
		}
		cat, selected, err := b.effectiveInviteSelectedItems(ctx, ln, inv, dmSess)
		if err != nil {
			return toast("❌ 暂时无法加载检测项")
		}
		_ = b.answer(ctx, q.ID, "")
		text, keys, err := b.renderInviteItemsCategories(ctx, dmSess, inv.ID, cat, selected, "inv-dm-item-cat", lblBack, "inv-dm-back", lg)
		if err != nil {
			return err
		}
		if availableDiagnostics(cat, inv.Backends) {
			diag, err := b.keys(ctx, dmSess, [][]choice{{diagnosticAction{Invite: inv.actionValue(), Slot: "invite_" + inv.ID}.button(lblDiagnostic, "diag-open")}})
			if err != nil {
				return err
			}
			keys = insertBeforeNav(keys, diag[0])
		}
		return b.edit(ctx, tg, q.Message.MessageID, text, keys)

	case "inv-dm-item-cat":
		if !inv.AllowPick {
			return toast("🔒 发起人已锁定本次测试方案")
		}
		catID, pageStr, _ := strings.Cut(extra, "|")
		cat, selected, err := b.effectiveInviteSelectedItems(ctx, ln, inv, dmSess)
		if err != nil {
			return toast("❌ 暂时无法加载检测项")
		}
		_ = b.answer(ctx, q.ID, "")
		text, keys, err := b.renderInviteItemsCategoryDetail(ctx, dmSess, inv.ID, cat, selected, catID, atoi(pageStr), "inv-dm-item-cat", "inv-dm-item-toggle", "inv-dm-items", lblBack, "inv-dm-back", lg)
		if err != nil {
			return err
		}
		return b.edit(ctx, tg, q.Message.MessageID, text, keys)

	case "inv-dm-item-toggle":
		if !inv.AllowPick {
			return toast("🔒 发起人已锁定本次测试方案")
		}
		parts := strings.SplitN(extra, "|", 3)
		if len(parts) != 3 {
			return toast("⌛ 选项已失效")
		}
		catID, page, itemID := parts[0], atoi(parts[1]), parts[2]
		cat, selected, err := b.effectiveInviteSelectedItems(ctx, ln, inv, dmSess)
		if err != nil {
			return toast("❌ 暂时无法加载检测项")
		}
		offered, ok := offeredItem(cat.Items, itemID)
		if !ok || !offered.Enabled {
			return toast("⛔ 该项当前不可用")
		}
		next := toggled(selected, itemID)
		if len(next) == 0 {
			return toast("☑️ 请至少保留 1 个检测项")
		}
		dmSess.Items = next
		dmSess.ItemsKnown = true
		dmSess.Role = "custom|custom"
		_ = b.saveSession(ctx, dmSess, true)
		_ = b.answer(ctx, q.ID, "")
		text, keys, err := b.renderInviteItemsCategoryDetail(ctx, dmSess, inv.ID, cat, next, catID, page, "inv-dm-item-cat", "inv-dm-item-toggle", "inv-dm-items", lblBack, "inv-dm-back", lg)
		if err != nil {
			return err
		}
		return b.edit(ctx, tg, q.Message.MessageID, text, keys)

	case "inv-dm-presets":
		if !inv.AllowPick {
			return toast("🔒 发起人已锁定本次测试方案")
		}
		cat, err := b.ctrl.LightCatalog(ctx, ln.Actor, ln.GroupID, inv.Backends)
		if err != nil {
			return toast("❌ 暂时无法加载方案")
		}
		var rows [][]choice
		var cur []choice
		for _, qp := range cat.QuickPresets {
			if len(qp.Items) == 0 {
				continue
			}
			prefix := quickPresetIcon(qp.ID) + " "
			if displayInv.PresetKind == "quick" && displayInv.PresetID == qp.ID {
				prefix = "✓ "
			}
			cur = append(cur, choice{prefix + tr(lg, qp.Name), "inv-dm-set-preset", inv.ID + "|quick:" + qp.ID})
			if len(cur) == 2 {
				rows = append(rows, cur)
				cur = nil
			}
		}
		if len(cur) > 0 {
			rows = append(rows, cur)
		}
		for _, r := range cat.Rules {
			prefix := "📌 "
			if displayInv.PresetKind == "rule" && displayInv.PresetID == r.ID {
				prefix = "✓ "
			}
			rows = append(rows, []choice{{prefix + r.Name, "inv-dm-set-preset", inv.ID + "|rule:" + r.ID}})
		}
		rows = append(rows, []choice{{lblBack, "inv-dm-back", inv.ID}})
		b.answerAsync(ctx, q.ID)
		keys, err := b.keys(ctx, dmSess, rows)
		if err != nil {
			return err
		}
		return b.edit(ctx, tg, q.Message.MessageID, hb(tr(lg, "⚡ 选择本次测试方案"))+"\n"+tr(lg, "选择后请直接发送订阅链接或配置文件。"), keys)

	case "inv-dm-set-preset":
		if !inv.AllowPick {
			return toast("🔒 发起人已锁定本次测试方案")
		}
		kind, pid, _ := strings.Cut(extra, ":")
		cat, err := b.ctrl.LightCatalog(ctx, ln.Actor, ln.GroupID, inv.Backends)
		if err != nil {
			return toast("❌ 暂时无法加载方案")
		}
		found := false
		if kind == "quick" {
			for _, qp := range cat.QuickPresets {
				if qp.ID == pid && len(qp.Items) > 0 {
					displayInv.PresetKind, displayInv.PresetID, displayInv.PresetName = "quick", qp.ID, qp.Name
					found = true
					break
				}
			}
		} else if kind == "rule" {
			for _, r := range cat.Rules {
				if r.ID == pid {
					displayInv.PresetKind, displayInv.PresetID, displayInv.PresetName = "rule", r.ID, r.Name
					found = true
					break
				}
			}
		}
		if !found {
			return toast("⛔ 所选方案当前不可用")
		}
		dmSess.Role = displayInv.PresetKind + "|" + displayInv.PresetID
		dmSess.Items = nil
		dmSess.ItemsKnown = false
		_ = b.saveSession(ctx, dmSess, true)
		_ = b.answer(ctx, q.ID, tr(lg, "✅ 已切换方案"))
		if dmSess.Input != nil {
			var flt *model.Filter
			if !dmSess.Filter.Empty() {
				f := dmSess.Filter
				flt = &f
			}
			if p, updatedInv, updatedLn, pErr := b.previewClaimedInviteInput(ctx, inv, ln, tg, *dmSess.Input, invitePreviewOptions{
				Diagnostic: dmSess.InviteDiagnostic, DiagnosticVersions: dmSess.InviteVersions,
				Filter:     flt,
				PresetKind: updatedPresetKind(dmSess),
				PresetID:   updatedPresetID(dmSess),
			}); pErr == nil && p.Filtered > 0 {
				dmSess.DraftID, dmSess.Revision = p.DraftID, p.Revision
				_ = b.saveSession(ctx, dmSess, true)
				effFilter := dmSess.Filter
				if sponsorSess, sErr := b.loadSession(ctx, updatedLn.Actor, updatedLn.TGID, updatedLn.ID); sErr == nil && !sponsorSess.Filter.Empty() {
					effFilter = sponsorSess.Filter
				}
				text, keys, err := b.invitePreviewConfirmCard(ctx, actor, tg, updatedLn, updatedInv, p, effFilter, lg)
				if err != nil {
					return err
				}
				return b.edit(ctx, tg, q.Message.MessageID, text, keys)
			} else if conflict := inviteSelectionConflict(pErr); conflict != nil {
				body, keys, kErr := b.inviteSelectionCard(ctx, dmSess, inv, conflict)
				if kErr != nil {
					return kErr
				}
				return b.edit(ctx, tg, q.Message.MessageID, body, keys)
			}
		}
		text, keys, err := b.inviteGuidanceCard(ctx, actor, tg, ln, displayInv, lg)
		if err != nil {
			return err
		}
		return b.edit(ctx, tg, q.Message.MessageID, text, keys)

	case "inv-dm-filter":
		if sponsorSess, sErr := b.loadSession(ctx, ln.Actor, ln.TGID, ln.ID); sErr == nil && !sponsorSess.Filter.Empty() {
			return toast("🔒 发起人已预设节点筛选条件")
		}
		dmSess.Pending = "inv-filter"
		_ = b.saveSession(ctx, dmSess, true)
		_ = b.answer(ctx, q.ID, "")
		return b.reply(ctx, tg, tr(lg, "🔍 请发送筛选关键词，格式：[包含] [排除]（仅排除时用 * 占位，发送「清除」可重置）。"))

	case "inv-dm-resend":
		if a.Value != inv.actionValue() {
			return toast(toastExpired)
		}
		if err := b.resetInviteDraft(ctx, ln, inv, tg); err != nil {
			return toast(toastExpired)
		}
		displayInv.ClaimGeneration++
		displayInv.DraftID, displayInv.DraftRev, displayInv.DraftNodes = "", 0, 0
		dmSess.InviteDiagnostic, dmSess.InviteVersions = "", nil
		dmSess.Pending = ""
		dmSess.Input = nil
		dmSess.DraftID = ""
		dmSess.Revision = 0
		_ = b.saveSession(ctx, dmSess, true)
		_ = b.answer(ctx, q.ID, tr(lg, "🔁 请重新发送订阅或文件"))
		text, keys, err := b.inviteGuidanceCard(ctx, actor, tg, ln, displayInv, lg)
		if err != nil {
			return err
		}
		return b.edit(ctx, tg, q.Message.MessageID, text, keys)

	case "inv-dm-confirm":
		if inv.DraftID == "" || extra != draftVersion(inv.DraftID, inv.DraftRev) {
			return toast("🔄 草稿已更新，请使用最新卡片")
		}
		committedInv, committedLn, _, submitErr := b.commitInviteDraft(ctx, inv.ID, tg, displayUserName(q.From), inv.DraftID, inv.DraftRev)
		if submitErr != nil {
			var accErr *inviteAccessError
			if errors.As(submitErr, &accErr) {
				return toast(accErr.Message)
			}
			var reqErr *control.RequestError
			if errors.As(submitErr, &reqErr) {
				_ = b.answer(ctx, q.ID, "")
				return b.replyControlError(ctx, tg, submitErr)
			}
			return toast("❌ 提交失败，请稍后重试")
		}
		_ = b.answer(ctx, q.ID, tr(lg, "✅ 已提交"))
		text, keys := b.inviteSubmittedReceipt(ctx, committedInv, committedLn, lg)
		return b.edit(ctx, tg, q.Message.MessageID, text, keys)
	}
	return toast("⌛ 未知操作")
}

// --- Invitee Single-Task Report Rendering Helpers ---

// Every upload, including after album rejection, gets a fresh identity
// and membership check. The cached render alone never grants access.
func (b *Bot) checkInviteeUpload(ctx context.Context, sponsor string, tg int64, task string) error {
	ctx = freshMembership(ctx)
	inv, ln, _, err := b.authorizeInviteTask(ctx, "", task, tg)
	if err != nil || ln.Actor != sponsor || inv.State != inviteStateSubmitted || ln.Task != task {
		return &inviteAccessError{Code: "forbidden", Message: "🚫 群成员身份或群策略已变更，无法查看报告"}
	}
	if err := b.verifyInviteActors(ctx, ln, tg, false); err != nil {
		return err
	}
	if group, err := b.ctrl.ResultGroupID(ctx, sponsor, task); err != nil || group != ln.GroupID {
		return &inviteAccessError{Code: "forbidden", Message: "🚫 群成员身份或群策略已变更，无法查看报告"}
	}
	return nil
}

func (b *Bot) sendInviteeSinglePage(ctx context.Context, sponsorActor string, inviteeChat, replyTo int64, res control.TaskResult, page int) error {
	lg := b.langOf(ctx, inviteeChat)
	opts, size, _, err := b.reportOptions(ctx, sponsorActor, res, lg)
	if err != nil {
		return err
	}
	selection := model.NewPage(page-1, size, len(res.NodeOrder))
	if page < 1 || page > selection.TotalPages {
		return b.reply(ctx, inviteeChat, trf(lg, "页码须在 1–%d 之间", selection.TotalPages))
	}
	p, err := report.RenderPage(res.ResultSet, selection, opts)
	if err != nil {
		return err
	}
	if err := b.checkInviteeUpload(ctx, sponsorActor, inviteeChat, res.TaskID); err != nil {
		return b.reply(ctx, inviteeChat, tr(lg, "🚫 群成员身份或群策略已变更，无法查看报告"))
	}
	_, err = b.client.sendPageTo(ctx, inviteeChat, reportFilename(res, page, p.Total), p.PNG, reportCaption(lg, res, p, opts.SpeedUnit), 0, replyTo, func() error { return b.checkInviteeUpload(ctx, sponsorActor, inviteeChat, res.TaskID) })
	if err != nil {
		var denied *uploadDenied
		if errors.As(err, &denied) {
			return b.reply(ctx, inviteeChat, tr(lg, "🚫 群成员身份或群策略已变更，无法查看报告"))
		}
		return b.reply(ctx, inviteeChat, manualDeliveryMessage(lg, &manualUploadError{cause: err}))
	}
	return nil
}

func (b *Bot) sendInviteeAllPages(ctx context.Context, sponsorActor string, inviteeChat, replyTo int64, res control.TaskResult) error {
	lg := b.langOf(ctx, inviteeChat)
	err := b.deliverCheckedPages(ctx, sponsorActor, inviteeChat, replyTo, res, func() error {
		return b.checkInviteeUpload(ctx, sponsorActor, inviteeChat, res.TaskID)
	})
	if err == nil {
		return nil
	}
	var access *inviteAccessError
	if errors.As(err, &access) {
		return b.reply(ctx, inviteeChat, tr(lg, "🚫 群成员身份或群策略已变更，无法查看报告"))
	}
	return b.reply(ctx, inviteeChat, manualDeliveryMessage(lg, err))
}

// sendInviteePagesCard sends the invitee the same page picker the task owner
// gets. Every page tap rechecks the invitation authorization.
func (b *Bot) sendInviteePagesCard(ctx context.Context, invID string, inviteeTG int64, total int, lg lang) error {
	inv, ln, _, err := b.authorizeInviteTask(ctx, invID, "", inviteeTG)
	if err != nil {
		return err
	}
	res, err := b.ctrl.Result(ctx, ln.Actor, inv.TaskID)
	if err != nil {
		return err
	}
	_, size, total, err := b.reportOptions(ctx, ln.Actor, res, lg)
	if err != nil {
		return err
	}
	text, keys, err := b.inviteePagePicker(ctx, invID, inviteeTG, res, size, total, 0, lg)
	if err != nil {
		return err
	}
	_, err = b.client.sendCard(ctx, inviteeTG, 0, text, keys)
	return err
}

func (b *Bot) inviteePagePicker(ctx context.Context, invID string, inviteeTG int64, res control.TaskResult, size, total, offset int, lg lang) (string, keyboard, error) {
	rows := pagePickerRows(lg, "inv-page", "inv-pages", "inv-pages-all", invID, total, size, len(res.NodeOrder), offset)
	actor, _ := b.ctrl.ResolveTelegram(ctx, strconv.FormatInt(inviteeTG, 10))
	dmSess := &session{Actor: actor, TGID: inviteeTG, ChatID: inviteeTG, Key: "invite_report_" + invID, lang: lg}
	keys, err := b.keys(ctx, dmSess, rows)
	if err != nil {
		return "", nil, err
	}
	return pagePickerText(lg, total, len(res.NodeOrder)), keys, nil
}
