package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/diagnostics"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
)

const (
	diagRetest  = "请从原报告的「🔬 高级诊断」重新确认诊断。"
	diagChanged = "条件已变更，请重新选择诊断。"
	diagFailure = "无法诊断。请检查入口授权、后端能力、节点上限和剩余额度。"
)

var diagnosticLabels = map[string]string{
	diagnostics.Entry: "↗️ 入口线路", diagnostics.Exit: "↘️ 出口线路", diagnostics.Both: "🔀 两段对照",
	"trace_entry": "⚡ 入口快照", "trace_exit": "⚡ 出口快照", "trace_both": "⚡ 双段快照",
	diagnostics.HTTP: "⏱ 请求时序", diagnostics.Stability: "📈 延迟稳定性", diagnostics.Loaded: "📶 负载延迟",
}

func diagnosticReason(l lang, key string) string {
	switch key {
	case "no_probe":
		return tr(l, "未绑定出口探针")
	case "probe_unavailable":
		return tr(l, "出口探针离线或绑定失效")
	case "no_authorized_entry", "unauthorized_entry":
		return tr(l, "入口未获授权")
	case "unauthorized_target":
		return tr(l, "目标未获授权")
	case "permission_denied":
		return tr(l, "探测权限不足")
	case "mtr_unavailable":
		return tr(l, "MTR 工具不可用")
	case "mode_unsupported":
		return tr(l, "协议或地址族不受支持")
	case "json_unavailable", "invalid_report":
		return tr(l, "观测格式不可用")
	case "worker_unsupported":
		return tr(l, "执行端不支持诊断")
	case "worker_unreachable":
		return tr(l, "执行端离线")
	case "timeout":
		return tr(l, "探测超时")
	case "canceled":
		return tr(l, "探测已取消")
	case "no_destination_reply":
		return tr(l, "本次未收到终点响应")
	case "mtr_failed":
		return tr(l, "MTR 执行失败")
	}
	return tr(l, "诊断不可用")
}

// Only a nonce travels through Telegram. Source, card, selection and
// authorization-visible conditions are kept in tg_actions.
type diagnosticAction struct {
	Task, Draft, Invite, Slot, Mode, Conditions, Prepared string
	Revision, Version                                     int
	Card, Expiry                                          int64
	Node, Page                                            int
}

func (d diagnosticAction) button(label, command string) choice {
	data, _ := json.Marshal(d)
	return choice{label, command, string(data)}
}

type diagnosticSource struct {
	group      string
	ids, items []string
	count      int
	params     control.Params
	offers     []diagnostics.Offer
	cat        control.CatalogView
	origin     launch
	invite     inviteRecord
	preview    control.Preview
	result     control.TaskResult
}

func (src diagnosticSource) versions() map[string]string {
	versions := map[string]string{}
	for i, offer := range src.offers {
		if offer.Version != "" {
			versions[src.ids[i]] = offer.Version
		}
	}
	if len(versions) == 0 {
		return nil
	}
	return versions
}

func availableDiagnostics(cat control.CatalogView, ids []string) bool {
	for _, bk := range cat.Backends {
		if bk.Diagnostics != nil && (len(ids) == 0 || slices.Contains(ids, bk.ID)) {
			return true
		}
	}
	return false
}

func (b *Bot) taskDiagnostic(ctx context.Context, actor string, tg int64, id string) ([]choice, bool) {
	if id == "" || tg <= 0 {
		return nil, false
	}
	if actor == "" {
		var err error
		actor, err = b.ctrl.ResolveTelegram(ctx, strconv.FormatInt(tg, 10))
		if err != nil {
			return nil, false
		}
	}
	st, err := b.ctrl.StatusView(ctx, actor, id)
	if err != nil || st.Ephemeral || st.ActorID != actor || !st.State.Terminal() {
		return nil, false
	}
	if inv, _, ok := b.inviteByTask(ctx, id); ok && !inv.AllowPick {
		return nil, false
	}
	isDiagnostic := st.DiagnosticMode != ""
	cat, err := b.ctrl.LightCatalog(ctx, actor, st.GroupID, st.Backends)
	if err != nil || !availableDiagnostics(cat, st.Backends) {
		return nil, isDiagnostic
	}
	return []choice{diagnosticAction{Task: id}.button(lblDiagnostic, "diag-open")}, isDiagnostic
}
func (b *Bot) draftDiagnostic(ctx context.Context, s *session, p control.Preview) []choice {
	if p.Filtered < 1 || s.Input == nil || s.Input.Value == "" || p.Params.Diagnostic != "" || len(p.SelectedBackends) == 0 {
		return nil
	}
	cat, err := b.ctrl.LightCatalog(ctx, s.Actor, p.GroupID, p.SelectedBackends)
	if err != nil || !availableDiagnostics(cat, p.SelectedBackends) {
		return nil
	}
	return []choice{diagnosticAction{Draft: p.DraftID, Revision: p.Revision, Version: s.Version, Slot: s.Key}.button(lblDiagnostic, "diag-open")}
}

func (b *Bot) diagnosticSourceFor(ctx context.Context, s *session, d diagnosticAction) (diagnosticSource, error) {
	var src diagnosticSource
	var err error
	actor := s.Actor
	switch {
	case d.Task != "":
		r, e := b.ctrl.Result(ctx, actor, d.Task)
		if e != nil || r.ActorID != actor || !r.State.Terminal() || r.Ephemeral || len(r.NodeOrder) == 0 {
			return src, inviteChanged()
		}
		src.result = r
		if r.DiagnosticParams != nil {
			src.params = *r.DiagnosticParams
		}
		src.group, src.ids, src.items, src.count = r.GroupID, r.Backends, r.SelectedItems, len(r.NodeOrder)
		if d.Node > 0 {
			if d.Node > src.count {
				return src, inviteChanged()
			}
			src.count = 1
		}
		var origin launch
		err = b.db.QueryRowContext(ctx, "SELECT id,actor,tgid,chat,thread,card,group_id,expires,task FROM tg_launches WHERE task=? AND actor=? AND group_id=?", d.Task, actor, r.GroupID).Scan(&origin.ID, &origin.Actor, &origin.TGID, &origin.Chat, &origin.Thread, &origin.Card, &origin.GroupID, &origin.Expires, &origin.Task)
		if s.ChatID < 0 || src.group != "" {
			if err != nil || origin.TGID != s.TGID || origin.Chat >= 0 || (s.ChatID < 0 && (origin.Chat != s.ChatID || origin.Thread != s.ThreadID)) {
				return src, inviteChanged()
			}
		}
		if origin.Chat < 0 {
			if _, e = b.ctrl.RequireGroup(ctx, actor, strconv.FormatInt(origin.Chat, 10), false); e != nil {
				return src, e
			}
			if inv, _, ok := b.inviteByTask(ctx, d.Task); ok {
				if !inv.AllowPick || inv.State != inviteStateSubmitted {
					return src, inviteChanged()
				}
				src.invite = inv
			}
		}
		src.origin = origin
	case d.Invite != "":
		id, _, _ := strings.Cut(d.Invite, "|")
		inv, ln, e := b.claimInvite(ctx, id, s.TGID, "", false)
		if e != nil || !inv.AllowPick || d.Invite != inv.actionValue() || s.ChatID <= 0 {
			return src, inviteChanged()
		}
		actor = ln.Actor
		src.invite, src.origin, src.group = inv, ln, ln.GroupID
		var params *control.Params
		_, src.items, src.ids, params, _, _, _, err = b.resolveInviteExecution(ctx, ln, inv, updatedPresetKind(s), updatedPresetID(s))
		if err != nil {
			return src, err
		}
		if params != nil {
			src.params = *params
		}
		if s.ItemsKnown {
			src.items = s.Items
		}
	default:
		if s.ChatID <= 0 || s.TaskID != "" || d.Version != s.Version || s.DraftID != d.Draft || s.Revision != d.Revision || s.Input == nil || s.Input.Value == "" {
			return src, inviteChanged()
		}
		p, e := b.ctrl.Draft(ctx, s.Actor, d.Draft)
		if e != nil || p.Revision != d.Revision || p.Filtered < 1 || p.GroupID != s.GroupID {
			return src, inviteChanged()
		}
		src.preview = p
		src.params = p.Params
		src.group, src.ids, src.items, src.count = p.GroupID, p.SelectedBackends, p.Selection.Selected, p.Filtered
		if s.Launch != "" {
			ln, e := b.lookupLaunch(ctx, actor, s.Launch)
			if e != nil || ln.TGID != s.TGID {
				return src, inviteChanged()
			}
			src.origin = ln
		}
	}
	if len(src.ids) == 0 {
		return src, inviteChanged()
	}
	src.cat, err = b.ctrl.LightCatalog(ctx, actor, src.group, src.ids)
	if err != nil || !equalStringSets(src.ids, filterOnlineBackends(src.ids, src.cat.Backends)) {
		return src, inviteChanged()
	}
	for _, id := range src.ids {
		i := slices.IndexFunc(src.cat.Backends, func(v control.BackendView) bool { return v.ID == id })
		if i < 0 || src.cat.Backends[i].Diagnostics == nil {
			return src, inviteChanged()
		}
		src.offers = append(src.offers, *src.cat.Backends[i].Diagnostics)
	}
	return src, nil
}

func (src diagnosticSource) block(l lang, mode string) string {
	if !diagnostics.Valid(mode) || mode == "" {
		return tr(l, "诊断模式不可用")
	}
	for _, o := range src.offers {
		if o.Unavailable != "" {
			return diagnosticReason(l, o.Unavailable)
		}
		if diagnostics.WantsEntry(mode) && !o.Entry {
			return diagnosticReason(l, o.EntryReason)
		}
		if diagnostics.WantsExit(mode) && !o.Exit {
			return diagnosticReason(l, o.ExitReason)
		}
		for _, item := range o.UnavailableItems {
			if mode == diagnostics.HTTP && item == engine.ItemHTTP ||
				(mode == diagnostics.Loaded || mode == diagnostics.Stability) && item == engine.ItemTCPPing ||
				mode == diagnostics.Loaded && (item == engine.ItemDownload || item == engine.ItemUpload) && slices.Contains(src.items, item) {
				return tr(l, "所需检测项不可用")
			}
		}
		if src.count > o.MaxNodes {
			return trf(l, "每次最多 %d 个节点", o.MaxNodes)
		}
	}
	if mode == diagnostics.Loaded && !slices.Contains(src.items, engine.ItemDownload) && !slices.Contains(src.items, engine.ItemUpload) {
		return tr(l, "请先选择下载或上传")
	}
	return ""
}

func diagnosticRange(l lang, src diagnosticSource, public bool, node int) string {
	lines := []string{quotaLabel(l, src.group)}
	if node > 0 {
		label := trf(l, "节点 #%d", node)
		if node <= len(src.result.NodeOrder) {
			if name := strings.TrimSpace(src.result.NodeNames[src.result.NodeOrder[node-1]]); name != "" {
				label = fmt.Sprintf("#%d %s", node, esc(truncateRunes(name, 28)))
			}
		}
		lines = append(lines, label)
	} else if src.count > 0 {
		lines = append(lines, trf(l, "%d 个有效节点", src.count))
	}
	if !public {
		lines = append(lines, esc(backendNamesSummary(src.cat, src.ids)))
	} else {
		lines = append(lines, trf(l, "%d 个后端", len(src.ids)))
	}
	return strings.Join(lines, " · ")
}

func diagnosticScope(l lang, src diagnosticSource, mode string, public bool, node int) string {
	text := diagnosticRange(l, src, public, node)
	if src.origin.Chat < 0 {
		text += "\n" + tr(l, "进度返回原群话题，发图遵循群设置。")
	}
	for i, o := range src.offers {
		if len(src.offers) > 1 {
			text += fmt.Sprintf("\n#%d ", i+1)
		} else {
			text += "\n"
		}
		if mode != "" && !diagnostics.Route(mode) {
			text += tr(l, "后端经节点 → 受控服务")
			params := src.params
			if defaults := o.Defaults; defaults != nil {
				if params.DownloadSeconds <= 0 {
					params.DownloadSeconds = defaults.DownloadSeconds
				}
				if params.UploadSeconds <= 0 {
					params.UploadSeconds = defaults.UploadSeconds
				}
			}
			params = params.Normalized()
			switch mode {
			case diagnostics.Loaded:
				text += " · " + tr(l, "空闲与传输中采样")
				if slices.Contains(src.items, engine.ItemDownload) {
					text += fmt.Sprintf(" ↓ %ds", params.DownloadSeconds)
				}
				if slices.Contains(src.items, engine.ItemUpload) {
					text += fmt.Sprintf(" ↑ %ds", params.UploadSeconds)
				}
			case diagnostics.HTTP:
				text += " · " + tr(l, "首个请求")
			case diagnostics.Stability:
				text += " · " + tr(l, "有效握手样本")
			}
			text += "\n" + trf(l, "最多 %d 个样本 · 单次超时 %d 秒 · 总超时 %d 秒", params.LatencySamples, params.SingleTimeoutSeconds, params.TimeoutSeconds)
			continue
		}
		var sides []string
		if mode == "" || diagnostics.WantsEntry(mode) {
			label := tr(l, "执行后端 → 授权入口")
			if !o.Entry {
				label += " · " + diagnosticReason(l, o.EntryReason)
			}
			sides = append(sides, label)
		}
		if mode == "" || diagnostics.WantsExit(mode) {
			label := tr(l, "出口探针 → 预设目标")
			if o.Exit && !public {
				label += " " + hcode(o.Target)
			}
			if !o.Exit {
				label += " · " + diagnosticReason(l, o.ExitReason)
			}
			sides = append(sides, label)
		}
		n := o.Rounds
		if strings.HasPrefix(mode, "trace_") {
			n = 1
		}
		proto := strings.ToUpper(o.Protocol)
		if o.Port > 0 {
			proto += fmt.Sprintf("/%d", o.Port)
		}
		text += strings.Join(sides, " · ") + "\n" + trf(l, "IPv%d %s · 每段 %d 轮 × 最多 %d 跳 · 上限 %d 秒", o.Family, proto, n, o.Hops, o.Timeout)
	}
	return text
}

func diagnosticSlot(thread, card int64) string {
	return fmt.Sprintf("diag:%d:%d", thread, card)
}

// A failed Telegram edit can produce a different message ID. Keep these
// nonces inactive until we know which message actually holds the keyboard,
// then bind every choice in one statement. Never hold a DB lock over HTTP.
func (b *Bot) diagnosticPanel(ctx context.Context, panel *session, text string, rows ...[]choice) error {
	panel.Key = "diag:pending:" + nonce()
	keys, err := b.keys(ctx, panel, rows)
	if err != nil {
		return err
	}
	msg, err := b.show(ctx, panel, tr(panel.lang, text), keys)
	if err != nil {
		return err
	}
	_, err = b.db.ExecContext(ctx, `UPDATE tg_actions SET slot=?,value=json_set(value,'$.Card',?) WHERE slot=? AND chat=? AND thread=? AND actor=? AND tgid=?`, diagnosticSlot(panel.ThreadID, msg), msg, panel.Key, panel.ChatID, panel.ThreadID, panel.Actor, panel.TGID)
	return err
}

// Replace the current panel in place. Its start nonce is consumed together
// with the other choices on that panel, before any task creation.
func (b *Bot) diagnosticAction(ctx context.Context, q *CallbackQuery, a actionRecord, actor string, l lang) error {
	toast := func(key string) error { return b.answer(ctx, q.ID, tr(l, key)) }
	if a.Actor != actor || a.TGID != q.From.ID {
		return toast(toastOwnerOnly)
	}
	var d diagnosticAction
	now := b.now()
	if json.Unmarshal([]byte(a.Value), &d) != nil || d.Card != 0 && d.Card != q.Message.MessageID || a.Command != "diag-back" && d.Expiry != 0 && d.Expiry <= now.Unix() {
		return toast(toastExpired)
	}
	if b.isDeliveryCard(ctx, a.Chat, q.Message.MessageID) {
		var task string
		if err := b.db.QueryRowContext(ctx, "SELECT task FROM tg_delivery WHERE chat=? AND thread=? AND card=?", a.Chat, a.Thread, q.Message.MessageID).Scan(&task); err != nil || task != d.Task {
			return toast(toastExpired)
		}
	}
	key := diagnosticSlot(a.Thread, q.Message.MessageID)
	if a.Command != "diag-open" && a.Key != key {
		return toast(toastExpired)
	}
	res, err := b.db.ExecContext(ctx, `DELETE FROM tg_actions WHERE chat=? AND tgid=? AND (id=? OR slot=?) AND EXISTS(SELECT 1 FROM tg_actions WHERE id=?)`, a.Chat, a.TGID, q.Data, key, q.Data)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return toast(toastExpired)
	}
	ctx = freshMembership(ctx)
	s, err := b.loadSession(ctx, actor, a.TGID, d.Slot)
	if err != nil {
		return toast(toastExpired)
	}
	s.ChatID, s.ThreadID, s.editCard, s.lang = a.Chat, a.Thread, q.Message.MessageID, l
	panel := &session{Actor: actor, TGID: a.TGID, ChatID: a.Chat, ThreadID: a.Thread, Key: key, editCard: q.Message.MessageID, lang: l}
	if a.Command == "diag-back" && d.Task != "" {
		if a.Chat < 0 {
			if _, e := b.ctrl.RequireGroup(ctx, actor, strconv.FormatInt(a.Chat, 10), false); e != nil {
				return toast(toastGroupChanged)
			}
			a.Command, a.Value = "group-refresh", d.Task
			return b.groupAction(ctx, q, a, actor, l)
		}
		b.answerAsync(ctx, q.ID)
		return b.taskCard(ctx, s, d.Task)
	}
	src, err := b.diagnosticSourceFor(ctx, s, d)
	if err != nil {
		return toast(diagChanged)
	}
	b.answerAsync(ctx, q.ID)
	if a.Command == "diag-back" {
		if d.Invite != "" {
			s.InviteDiagnostic, s.InviteVersions = "", nil
			if err = b.saveSession(ctx, s, true); err != nil {
				return err
			}
			text, keys, e := b.inviteGuidanceCard(ctx, actor, s.TGID, src.origin, src.invite, l)
			if e != nil {
				return e
			}
			_, err = b.show(ctx, s, text, keys)
			return err
		}
		return b.previewCard(ctx, s, src.preview, "")
	}
	d.Card = q.Message.MessageID
	if d.Expiry == 0 {
		d.Expiry = now.Add(10 * time.Minute).Unix()
	}
	conditions, _ := json.Marshal(src.offers)
	back := d.button(lblBack, "diag-back")
	if d.Task != "" {
		back = d.button(lblDiagBackReport, "diag-back")
	}
	menu := func(warning string) error {
		d.Mode, d.Prepared, d.Conditions = "", "", string(conditions)
		// Defer budgets and paths to the confirmation of the chosen mode.
		available := func(modes ...string) []choice {
			var row []choice
			for _, mode := range modes {
				if src.block(l, mode) != "" {
					continue
				}
				pick := d
				pick.Mode = mode
				row = append(row, pick.button(diagnosticLabels[mode], "diag-pick"))
			}
			return row
		}
		paths := available(diagnostics.Entry, diagnostics.Exit, diagnostics.Both)
		traces := available("trace_entry", "trace_exit", "trace_both")
		apps := available(diagnostics.Stability, diagnostics.HTTP, diagnostics.Loaded)
		title := lblDiagnostic
		var rows [][]choice
		traceView := a.Command == "diag-more" && len(traces) > 0
		if traceView {
			title = "⚡ 快速路径快照"
			rows = append(rows, traces)
		} else {
			if len(paths) > 0 {
				rows = append(rows, paths)
			}
			if len(apps) > 0 {
				rows = append(rows, apps)
			}
		}
		text := hb(tr(l, title)) + "\n" + diagnosticRange(l, src, a.Chat < 0, d.Node)
		if warning != "" {
			text += "\n" + warning
		}
		if !traceView && len(paths) < 3 {
			reasons := []string{}
			for _, mode := range []string{diagnostics.Entry, diagnostics.Exit} {
				if reason := src.block(l, mode); reason != "" && !slices.Contains(reasons, reason) {
					reasons = append(reasons, reason)
				}
			}
			if len(reasons) > 0 {
				text += "\n" + strings.Join(reasons, " · ")
			}
		}
		var tools []choice
		if d.Task != "" && len(src.result.NodeOrder) > 1 {
			tools = append(tools, d.button(lblDiagPickNode, "diag-nodes"))
		}
		if traceView {
			tools = append(tools, d.button(lblDiagMTRToggle, "diag-menu"))
		} else if len(traces) > 0 {
			tools = append(tools, d.button(lblDiagTraceToggle, "diag-more"))
		}
		if len(tools) > 0 {
			rows = append(rows, tools)
		}
		rows = append(rows, []choice{back})
		return b.diagnosticPanel(ctx, panel, text, rows...)
	}
	switch a.Command {
	case "diag-open", "diag-menu", "diag-more":
		if d.Invite != "" && s.InviteDiagnostic != "" {
			s.InviteDiagnostic, s.InviteVersions = "", nil
			if err = b.saveSession(ctx, s, true); err != nil {
				return err
			}
		}
		return menu("")
	case "diag-nodes":
		var rows [][]choice
		var listLines []string
		page := max(0, d.Page)
		end := min(page+8, len(src.result.NodeOrder))
		for i := page; i < end; i++ {
			pick := d
			pick.Node = i + 1
			num := fmt.Sprintf("#%d", i+1)
			btnLabel := "📍 " + num
			nodeID := src.result.NodeOrder[i]
			if name := strings.TrimSpace(src.result.NodeNames[nodeID]); name != "" {
				listLines = append(listLines, fmt.Sprintf("%s %s", hb(num), esc(truncateRunes(name, 36))))
			} else {
				listLines = append(listLines, hb(num))
			}
			if (i-page)%2 == 0 {
				rows = append(rows, []choice{})
			}
			rows[len(rows)-1] = append(rows[len(rows)-1], pick.button(btnLabel, "diag-menu"))
		}
		d.Node = 0
		nav := []choice{d.button(lblDiagAllNodes, "diag-menu")}
		if page > 0 {
			prev := d
			prev.Page = page - 8
			nav = append(nav, prev.button(lblPrevPage, "diag-nodes"))
		}
		if end < len(src.result.NodeOrder) {
			next := d
			next.Page = page + 8
			nav = append(nav, next.button(lblNextPage, "diag-nodes"))
		}
		rows = append(rows, nav, []choice{back})
		body := hb(tr(l, "按原报告节点序号选择"))
		if len(listLines) > 0 {
			body += "\n" + strings.Join(listLines, "\n")
		}
		return b.diagnosticPanel(ctx, panel, body, rows...)
	}
	if d.Conditions != string(conditions) {
		return menu(tr(l, diagChanged))
	}
	if reason := src.block(l, d.Mode); reason != "" {
		return menu(reason)
	}
	if a.Command == "diag-start" {
		if d.Invite != "" {
			return menu(tr(l, diagChanged))
		}
		if d.Task != "" {
			st, e := b.startReportDiagnostic(ctx, s, src, d)
			if e != nil {
				var reqErr *control.RequestError
				if errors.As(e, &reqErr) {
					return menu(localizeControlError(l, reqErr))
				}
				return menu(tr(l, diagFailure))
			}
			if a.Chat > 0 {
				if e = b.taskCard(ctx, s, d.Task); e != nil {
					return e
				}
				if st.GroupID == "" && !b.hasGroupPersonalDelivery(ctx, st.TaskID) {
					active, err := b.activeKey(ctx, s.TGID)
					if err != nil {
						return err
					}
					current, err := b.loadSession(ctx, s.Actor, s.TGID, active)
					if err != nil {
						return err
					}
					if current.TaskID == d.Task {
						current.TaskID = st.TaskID
						if err = b.saveSession(ctx, current, false); err != nil {
							return err
						}
					}
					return b.bindPrivateProgressCard(ctx, s, st)
				}
			}
			return b.diagnosticPanel(ctx, panel, hb(tr(l, "诊断已开始"))+"\n"+tr(l, "进度返回原群话题，发图遵循群设置。"), []choice{back})
		}
		p, e := b.ctrl.Draft(ctx, actor, d.Prepared)
		if e != nil || p.Params.Diagnostic != d.Mode || p.Revision != 1 || p.GroupID != src.group {
			return menu(tr(l, diagChanged))
		}
		s.confirmCard = s.editCard
		s.Version++
		if e = b.confirm(ctx, s, p.DraftID, p.Revision); e != nil {
			return e
		}
		if s.TaskID != "" {
			s.Input = nil
			s.LastPreview = p
			s.DraftID, s.Revision = p.DraftID, p.Revision
			return b.saveSession(ctx, s, true)
		}
		return nil
	}
	if a.Command != "diag-pick" {
		return menu(tr(l, diagChanged))
	}
	text := hb(tr(l, diagnosticLabels[d.Mode])) + "\n" + diagnosticScope(l, src, d.Mode, a.Chat < 0, d.Node)
	if d.Invite != "" {
		s.InviteDiagnostic, s.InviteVersions = d.Mode, src.versions()
		if err = b.saveSession(ctx, s, true); err != nil {
			return err
		}
		return b.diagnosticPanel(ctx, panel, text+"\n"+tr(l, "发送订阅或文件后核对开销，再确认诊断。"), []choice{d.button(lblDiagChangeMode, "diag-menu")}, []choice{back})
	}
	if d.Draft != "" {
		params := src.preview.Params
		params.Diagnostic, params.DiagnosticRevision = d.Mode, ""
		p, e := b.ctrl.Preview(ctx, actor, control.PreviewRequest{DiagnosticVersions: src.versions(), GroupID: s.GroupID, Input: *s.Input, Filter: src.preview.Filter, Items: src.items, Backends: src.ids, Params: &params, PerNodeLimit: src.preview.PerNodeLimit, ContinuationID: s.Launch})
		if e != nil {
			var reqErr *control.RequestError
			if errors.As(e, &reqErr) {
				return menu(localizeControlError(l, reqErr))
			}
			return menu(tr(l, diagFailure))
		}
		if p.Filtered != src.count || len(p.Restrictions) > 0 || len(p.Unavailable) > 0 {
			return menu(tr(l, diagFailure))
		}
		if blocked, _ := previewQuotaStatus(p); blocked {
			return menu(tr(l, "剩余额度不足"))
		}
		d.Prepared = p.DraftID
		text += "\n" + diagnosticEstimate(l, p)
	} else {
		text += "\n" + tr(l, "1 次任务 · 沿用原流量上限")
	}
	return b.diagnosticPanel(ctx, panel, text, []choice{d.button(lblStartDiagnostic, "diag-start")}, []choice{d.button(lblDiagChangeMode, "diag-menu"), back})
}

func diagnosticEstimate(l lang, p control.Preview) string {
	return trf(l, "任务 %d 次 · 预计 ↓ %s ↑ %s", p.Estimate.Tasks, formatBudgetBytes(l, p.Estimate.DownloadBytes), formatBudgetBytes(l, p.Estimate.UploadBytes))
}

func (b *Bot) startReportDiagnostic(ctx context.Context, s *session, src diagnosticSource, d diagnosticAction) (model.TaskStatus, error) {
	ln := launch{ID: nonce(), Actor: s.Actor, TGID: s.TGID, Chat: s.TGID, GroupID: src.group}
	if src.origin.Chat < 0 {
		ln.Chat, ln.Thread = src.origin.Chat, src.origin.Thread
	}
	if err := b.createLaunch(ctx, ln); err != nil {
		return model.TaskStatus{}, err
	}
	if src.invite.ID != "" && src.group == "" {
		inv := src.invite
		inv.ID, inv.Expires, inv.Claimed, inv.ClaimExpires = ln.ID, b.now().Add(inviteTTL).Unix(), -1, 0
		inv.State, inv.TaskID, inv.CardSyncedState = inviteStatePendingConfirm, "", ""
		inv.DraftID, inv.DraftRev, inv.DraftNodes = "", 0, src.count
		if err := b.insertInvite(ctx, inv); err != nil {
			_, _ = b.db.ExecContext(ctx, "DELETE FROM tg_launches WHERE id=? AND task=''", ln.ID)
			return model.TaskStatus{}, err
		}
	}
	req := control.RetestRequest{DiagnosticVersions: src.versions(), Diagnostic: d.Mode, ContinuationID: ln.ID}
	if d.Node > 0 {
		req.NodeID = src.result.NodeOrder[d.Node-1]
	}
	st, err := b.ctrl.RetestWithOptions(ctx, s.Actor, d.Task, req)
	if err != nil {
		_, _ = b.db.ExecContext(ctx, "DELETE FROM tg_invites WHERE id=? AND task_id=''", ln.ID)
		_, _ = b.db.ExecContext(ctx, "DELETE FROM tg_launches WHERE id=? AND task=''", ln.ID)
	}
	return st, err
}

func (b *Bot) diagnosticPreviewText(ctx context.Context, actor string, p control.Preview, l lang) string {
	src := diagnosticSource{params: p.Params, group: p.GroupID, ids: p.SelectedBackends, items: p.Selection.Selected, count: p.Filtered}
	src.cat, _ = b.ctrl.LightCatalog(ctx, actor, p.GroupID, p.SelectedBackends)
	for _, bk := range src.cat.Backends {
		if slices.Contains(src.ids, bk.ID) && bk.Diagnostics != nil {
			src.offers = append(src.offers, *bk.Diagnostics)
		}
	}
	return hb(tr(l, diagnosticLabels[p.Params.Diagnostic])) + "\n" + diagnosticScope(l, src, p.Params.Diagnostic, false, 0) + "\n" + diagnosticEstimate(l, p)
}

// Quick retests reuse a task's parameters. Diagnostic parameters require a
// fresh, explicit choice, including the current probe and quota conditions.
func (b *Bot) rejectImplicitDiagnostic(ctx context.Context, actor string, p control.Preview) bool {
	if p.Params.Diagnostic == "" {
		return false
	}
	_ = b.ctrl.DiscardDraft(ctx, actor, p.DraftID)
	return true
}
