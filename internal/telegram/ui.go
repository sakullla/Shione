package telegram

import (
	"fmt"
	"html"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/importer"
	"github.com/tideecho/tideecho/internal/model"
)

// Presentation rules for every Telegram card:
//   - Telegram HTML parse mode with strict html.EscapeString on all dynamic text;
//   - one bold header line carrying a single emoji marker where appropriate;
//   - "key　value" fact lines (full-width space keeps Chinese values aligned);
//   - copyable <code> spans for commands, IDs and regex patterns;
//   - only warnings that change what the user can do.
//
// Colour semantics are shared by all cards: 🟢/🟡/🔴 backend health,
// ✅/⚠️/❌/⏹ task outcome, and one colour dot per item category.

func esc(s string) string   { return html.EscapeString(s) }
func hb(s string) string    { return "<b>" + s + "</b>" }
func hcode(s string) string { return "<code>" + html.EscapeString(s) + "</code>" }

func fact(l lang, key, value string) string {
	if l == langEN {
		return esc(tr(l, key)) + ": " + value
	}
	return esc(key) + "　" + value
}

// quotaLabel names the resource a draft is charged to.
func quotaLabel(l lang, groupID string) string {
	if groupID == "" {
		return tr(l, "个人额度")
	}
	return tr(l, "群额度")
}

// stateBadge is the coloured state used in card headers.
func stateBadge(l lang, state model.TaskState) string {
	badge := "⏳ " + string(state)
	switch state {
	case model.TaskPending:
		badge = "⏳ 排队中"
	case model.TaskRunning:
		badge = "⏳ 检测中"
	case model.TaskCanceling:
		badge = "⏹ 正在中止"
	case model.TaskPartial:
		badge = "⚠️ 部分完成"
	case model.TaskCompleted:
		badge = "✅ 已完成"
	case model.TaskFailed:
		badge = "❌ 失败"
	case model.TaskCanceled:
		badge = "⏹ 已取消"
	}
	return tr(l, badge)
}

// stateIcon is the leading marker of a task in lists.
func stateIcon(state model.TaskState) string {
	badge, _, _ := strings.Cut(stateBadge(langZH, state), " ")
	return badge
}

func backendDot(state model.BackendState) string {
	switch state {
	case model.BackendOnline:
		return "🟢"
	case model.BackendOffline:
		return "🔴"
	case model.BackendDegraded:
		return "🟡"
	default:
		return "⚪"
	}
}

func backendStateName(l lang, state model.BackendState) string {
	name := "待确认"
	switch state {
	case model.BackendOnline:
		name = "在线"
	case model.BackendOffline:
		name = "离线"
	case model.BackendDegraded:
		name = "受限"
	}
	return tr(l, name)
}

const categoryCustomService = "custom_service"

type category struct{ id, dot, name string }

var categories = []category{
	{engine.CategoryConnectivity, "🔵", "连通性"},
	{engine.CategoryBandwidth, "🩵", "带宽"},
	{engine.CategoryTopology, "🟣", "拓扑"},
	{engine.CategoryService, "🟠", "流媒体与 AI"},
	{categoryCustomService, "🧩", "自定义服务"},
	{engine.CategoryScript, "🟤", "脚本"},
	{"", "⚪", "其他"},
}

func categoryOf(item model.TestItem) category {
	if strings.HasPrefix(item.ID, model.CustomProbeItemPrefix) {
		for _, c := range categories {
			if c.id == categoryCustomService {
				return c
			}
		}
	}
	for _, c := range categories[:len(categories)-1] {
		if c.id == item.Category {
			return c
		}
	}
	return categories[len(categories)-1]
}

func categoryByID(id string) (category, bool) {
	for _, c := range categories {
		if c.id == id {
			return c, true
		}
	}
	return category{}, false
}

func inputKindLabel(l lang, kind model.InputKind) string {
	name := "节点输入"
	switch kind {
	case model.InputSubscriptionURL:
		name = "订阅链接"
	case model.InputNativeYAML:
		name = "节点配置"
	case model.InputShareLinks:
		name = "分享链接"
	case model.InputBase64File:
		name = "Base64 配置"
	case model.InputClashMeta:
		name = "Clash Meta 配置"
	}
	return tr(l, name)
}

func listPreview(l lang, names []string, limit int) string {
	if len(names) <= limit {
		return listJoin(l, names)
	}
	return listJoin(l, names[:limit]) + "…"
}

// itemLabel translates catalog labels; unknown labels (scripts, services) are
// shown as registered.
func itemLabel(l lang, item model.TestItem) string { return tr(l, item.Label) }

var staticItemLabels = func() map[string]string {
	m := make(map[string]string, 32)
	for _, spec := range engine.StaticSpecs() {
		m[spec.TestItem.ID] = spec.TestItem.Label
	}
	return m
}()

// localizeItemID resolves an item identifier (built-in, service, custom probe,
// or script) into a localized user-facing label without leaking raw IDs.
func localizeItemID(l lang, id string, offered []model.TestItem) string {
	id = strings.TrimSpace(id)
	if id == "" {
		return ""
	}
	if item, ok := offeredItem(offered, id); ok && strings.TrimSpace(item.Label) != "" {
		return itemLabel(l, item)
	}
	if label, ok := staticItemLabels[id]; ok {
		return tr(l, label)
	}
	if name, ok := strings.CutPrefix(id, "custom."); ok && name != "" {
		return trf(l, "自定义探测（%s）", name)
	}
	if name, ok := strings.CutPrefix(id, "script."); ok && name != "" {
		return trf(l, "自定义脚本（%s）", name)
	}
	return id
}

func localizeItemIDs(l lang, ids []string, offered []model.TestItem) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if label := localizeItemID(l, id, offered); label != "" && !slices.Contains(out, label) {
			out = append(out, label)
		}
	}
	return out
}

func unavailableItemIDsFromError(reqErr *control.RequestError) []string {
	if reqErr == nil {
		return nil
	}
	switch d := reqErr.Details.(type) {
	case []string:
		return d
	case control.DirectLaunchDiagnostics:
		return d.Unavailable
	}
	return nil
}

func filterSummary(l lang, filter model.Filter) string {
	var parts []string
	if len(filter.Include) > 0 {
		parts = append(parts, trf(l, "包含 %s", esc(listJoin(l, filter.Include))))
	}
	if len(filter.Exclude) > 0 {
		parts = append(parts, trf(l, "排除 %s", esc(listJoin(l, filter.Exclude))))
	}
	if s := strings.TrimSpace(filter.IncludeRegex); s != "" {
		parts = append(parts, trf(l, "包含正则 /%s/", esc(s)))
	}
	if s := strings.TrimSpace(filter.ExcludeRegex); s != "" {
		parts = append(parts, trf(l, "排除正则 /%s/", esc(s)))
	}
	if len(filter.Protocols) > 0 {
		parts = append(parts, trf(l, "协议 %s", esc(listJoin(l, filter.Protocols))))
	}
	return strings.Join(parts, " · ")
}

const (
	legacyExecutorWarningSuffix   = " 使用旧版执行器，测速流量可能无法统计，开始后也可能无法中止。"
	multiThreadWarningSuffix      = " 版本过旧或不支持多线程测速，将自动降级为单线程执行。"
	meteredSpeedRestrictionSuffix = " 暂时不能执行限额测速。请选择其他执行位置，或改做轻量检查。"
)

// summarizeWarnings merges repeated per-backend warnings (such as legacy
// executor notices) into one localized line and deduplicates the rest.
func summarizeWarnings(l lang, warnings []string) []string {
	var legacy []string
	var singleThread []string
	var others []string
	seenLegacy := map[string]bool{}
	seenSingleThread := map[string]bool{}
	seenOther := map[string]bool{}
	for _, w := range warnings {
		w = strings.TrimSpace(w)
		if w == "" {
			continue
		}
		if name, ok := strings.CutSuffix(w, legacyExecutorWarningSuffix); ok {
			name = strings.TrimSpace(name)
			if name != "" && !seenLegacy[name] {
				seenLegacy[name] = true
				legacy = append(legacy, name)
			}
			continue
		}
		zhPart, enPart, hasBilingual := strings.Cut(w, " / ")
		if name, ok := strings.CutSuffix(strings.TrimSpace(zhPart), multiThreadWarningSuffix); ok {
			name = strings.TrimSpace(name)
			if name != "" && !seenSingleThread[name] {
				seenSingleThread[name] = true
				singleThread = append(singleThread, name)
			}
			continue
		}
		var dup int
		if _, err := fmt.Sscanf(w, "有 %d 组节点同名，已按导入顺序分别保留。", &dup); err == nil && w == fmt.Sprintf("有 %d 组节点同名，已按导入顺序分别保留。", dup) {
			w = trf(l, "有 %d 组节点同名，已按导入顺序分别保留。", dup)
		} else if hasBilingual && strings.TrimSpace(zhPart) != "" && strings.TrimSpace(enPart) != "" {
			if l == langEN {
				w = strings.TrimSpace(enPart)
			} else {
				w = strings.TrimSpace(zhPart)
			}
		}
		if !seenOther[w] {
			seenOther[w] = true
			others = append(others, w)
		}
	}
	var out []string
	if len(legacy) > 0 {
		if len(legacy) <= 3 {
			out = append(out, trf(l, "%s 使用旧版执行器，流量统计与中止可能受限", esc(listJoin(l, legacy))))
		} else {
			out = append(out, trf(l, "%s 等 %d 个后端使用旧版执行器，流量统计与中止可能受限", esc(listJoin(l, legacy[:3])), len(legacy)))
		}
	}
	if len(singleThread) > 0 {
		if len(singleThread) <= 3 {
			out = append(out, trf(l, "%s 不支持多线程测速，将自动降级为单线程", esc(listJoin(l, singleThread))))
		} else {
			out = append(out, trf(l, "%s 等 %d 个后端不支持多线程测速，将自动降级为单线程", esc(listJoin(l, singleThread[:3])), len(singleThread)))
		}
	}
	for _, w := range others {
		if len(out) >= 3 {
			break
		}
		out = append(out, esc(truncateRunes(w, 80)))
	}
	return out
}

// summarizeRestrictions merges repeated per-backend metered speed restrictions
// into one localized line and deduplicates the rest.
func summarizeRestrictions(l lang, restrictions []string) []string {
	var metered []string
	var others []string
	seenMetered := map[string]bool{}
	seenOther := map[string]bool{}
	for _, r := range restrictions {
		r = strings.TrimSpace(r)
		if r == "" {
			continue
		}
		if name, ok := strings.CutSuffix(r, meteredSpeedRestrictionSuffix); ok {
			name = strings.TrimSpace(name)
			if name != "" && !seenMetered[name] {
				seenMetered[name] = true
				metered = append(metered, name)
			}
			continue
		}
		if !seenOther[r] {
			seenOther[r] = true
			others = append(others, r)
		}
	}
	var out []string
	if len(metered) > 0 {
		if len(metered) <= 3 {
			out = append(out, trf(l, "%s 暂不支持限额测速，请切换后端或改做轻量检查", esc(listJoin(l, metered))))
		} else {
			out = append(out, trf(l, "%s 等 %d 个后端暂不支持限额测速，请切换后端或改做轻量检查", esc(listJoin(l, metered[:3])), len(metered)))
		}
	}
	for _, o := range others {
		out = append(out, esc(o))
	}
	return out
}

// validScheme validates a candidate URI scheme against RFC 3986
// (^[a-z][a-z0-9+.-]{0,23}$) so arbitrary text before "://" is never echoed.
func validScheme(raw string) (string, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if len(s) == 0 || len(s) > 24 {
		return "", false
	}
	if s[0] < 'a' || s[0] > 'z' {
		return "", false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '+' || c == '.' || c == '-') {
			return "", false
		}
	}
	return s, true
}

func unsupportedProtocols(p control.Preview) []string {
	var schemes []string
	seen := map[string]bool{}
	for _, entry := range p.Invalid {
		if entry.Code != importer.CodeProtocolUnsupported {
			continue
		}
		candidate := entry.Protocol
		if strings.TrimSpace(candidate) == "" {
			if rest, ok := strings.CutPrefix(strings.ToLower(strings.TrimSpace(entry.Message)), "unsupported share link protocol:"); ok {
				candidate = rest
			}
		}
		scheme, ok := validScheme(candidate)
		if !ok || seen[scheme] {
			continue
		}
		seen[scheme] = true
		schemes = append(schemes, scheme+"://")
		if len(schemes) >= 3 {
			break
		}
	}
	return schemes
}

func hasFailureCode(p control.Preview, code string) bool {
	for _, f := range p.Failures {
		if f.Code == code {
			return true
		}
	}
	return false
}

func friendlyInvalidReason(l lang, entry importer.InvalidEntry) string {
	switch entry.Code {
	case importer.CodeProtocolUnsupported:
		if scheme, ok := validScheme(entry.Protocol); ok {
			return trf(l, "暂不支持 %s:// 协议", scheme)
		}
		return tr(l, "暂不支持的协议")
	case importer.CodeKernelRejected:
		return tr(l, "节点配置校验未通过")
	case importer.CodeContentUnparsable:
		return tr(l, "链接或配置格式无法解析")
	default:
		return tr(l, "节点格式无效")
	}
}

// formatInputFailure explains why an import produced no runnable nodes and
// tells the user what input format or action to try next.
func formatInputFailure(l lang, p control.Preview, err error) string {
	if err != nil {
		if control.IsCode(err, control.CodeForbidden) {
			return tr(l, "🚫 当前账号无权执行此操作")
		}
		if control.IsCode(err, control.CodeNotFound) {
			return tr(l, "🔍 记录已不可用 · /tasks 查看其他任务")
		}
	}
	if p.Valid > 0 && p.Filtered == 0 {
		return trf(l, "⚠️ 识别到 %d 个有效节点，但均被当前筛选排除\n请调整或清除筛选条件。", p.Valid)
	}
	if schemes := unsupportedProtocols(p); len(schemes) > 0 {
		return trf(l, "❌ 暂不支持 %s 分享链接\n请改发订阅链接、支持的分享链接（vmess/vless/trojan/ss/ssr/hy2/tuic/anytls/socks5/http）或 Clash/Mihomo YAML 配置。", listJoin(l, schemes))
	}
	if hasFailureCode(p, importer.CodeProtocolUnsupported) {
		return tr(l, "❌ 暂不支持该分享链接协议\n请改发订阅链接、支持的分享链接（vmess/vless/trojan/ss/ssr/hy2/tuic/anytls/socks5/http）或 Clash/Mihomo YAML 配置。")
	}
	switch {
	case hasFailureCode(p, importer.CodeSubscriptionFetch):
		return tr(l, "❌ 无法拉取订阅链接\n请检查链接是否可访问、未过期，或直接发送配置文件。")
	case hasFailureCode(p, importer.CodeInputTooLarge):
		return tr(l, "❌ 输入内容过大\n请精简节点数量或拆分后重试。")
	case hasFailureCode(p, importer.CodeSubStoreUnreachable), hasFailureCode(p, importer.CodeSubStoreResponse):
		return tr(l, "❌ 订阅转换服务暂时不可用\n请稍后重试，或直接发送 Clash/Mihomo YAML 或分享链接。")
	case hasFailureCode(p, importer.CodeKernelRejected):
		return tr(l, "❌ 节点配置校验未通过\n请检查节点参数是否完整，或改发标准 Clash/Mihomo YAML 配置。")
	}
	if p.Recognized > 0 && p.Valid == 0 {
		if len(p.Invalid) > 0 {
			first := p.Invalid[0]
			where := fmt.Sprintf("#%d", first.Index+1)
			if first.Line > 0 {
				where = trf(l, "第 %d 行", first.Line)
			}
			return trf(l, "❌ 识别到 %d 条节点但均无效（%s：%s）\n请改发订阅链接、支持的分享链接或 Clash/Mihomo YAML 配置。", p.Recognized, where, friendlyInvalidReason(l, first))
		}
		return trf(l, "❌ 识别到 %d 条节点但均无效\n请检查节点配置，支持订阅链接、分享链接或 Clash/Mihomo YAML。", p.Recognized)
	}
	return tr(l, "❌ 未识别到可用节点\n请发送订阅链接、支持的分享链接（vmess/vless/trojan/ss/ssr/hy2/tuic/anytls/socks5/http）或 Clash/Mihomo YAML 配置。")
}

// formatPreview renders the draft card body.
func formatPreview(l lang, p control.Preview) string {
	if p.Filtered == 0 && p.Valid == 0 && (len(p.Failures) > 0 || len(p.Invalid) > 0) {
		return formatInputFailure(l, p, nil)
	}
	head := hb(trf(l, "测试预览 · %s", quotaLabel(l, p.GroupID)))
	nodes := trf(l, "%d 个", p.Filtered)
	if p.Recognized != p.Filtered || p.Valid != p.Filtered {
		nodes += trf(l, "（识别 %d · 有效 %d）", p.Recognized, p.Valid)
	}
	facts := []string{
		fact(l, "节点", nodes),
		fact(l, "来源", inputKindLabel(l, p.Input.Kind)),
	}
	if f := filterSummary(l, p.Filter); f != "" {
		facts = append(facts, fact(l, "筛选", f))
	}
	var labels []string
	for _, id := range p.Selection.Selected {
		if item, ok := p.Selection.Item(id); ok {
			labels = append(labels, esc(itemLabel(l, item)))
		}
	}
	if len(labels) == 0 {
		facts = append(facts, fact(l, "检测", tr(l, "未选择")))
	} else {
		facts = append(facts, fact(l, "检测", trf(l, "%d 项：%s", len(labels), listPreview(l, labels, 3))))
	}
	if len(p.Backends) > 0 {
		if len(p.SelectedBackends) == 0 {
			facts = append(facts, fact(l, "后端", tr(l, "未选择（请先选择执行后端）")))
		} else {
			names := make([]string, 0, len(p.SelectedBackends))
			for _, backend := range p.Backends {
				if !slices.Contains(p.SelectedBackends, backend.ID) {
					continue
				}
				name := esc(backend.Name)
				if backend.State == model.BackendOffline || backend.State == model.BackendDegraded {
					name += trf(l, "（%s）", backendStateName(l, backend.State))
				}
				names = append(names, name)
			}
			if len(names) > 0 {
				facts = append(facts, fact(l, "后端", listJoin(l, names)))
			} else {
				facts = append(facts, fact(l, "后端", tr(l, "未选择（请先选择执行后端）")))
			}
		}
	}
	if tLine := previewThreadsLine(l, p); tLine != "" {
		facts = append(facts, tLine)
	}
	est, left := p.Estimate, p.Usage.Remaining
	limited := left.Tasks >= 0 || left.DownloadBytes >= 0 || left.UploadBytes >= 0
	if est.DownloadBytes > 0 || est.UploadBytes > 0 {
		traffic := "↓ " + formatBudgetBytes(l, est.DownloadBytes) + " ↑ " + formatBudgetBytes(l, est.UploadBytes)
		if !limited {
			traffic += tr(l, " · 剩余不限")
		}
		facts = append(facts, fact(l, "流量", traffic))
	}
	if limited {
		facts = append(facts, fact(l, "额度", trf(l, "剩余 %s · ↓ %s ↑ %s", quotaText(l, left.Tasks), formatBudgetBytes(l, left.DownloadBytes), formatBudgetBytes(l, left.UploadBytes))))
	}
	for _, bq := range p.Usage.Backends {
		r := bq.Remaining
		if r.Tasks < 0 && r.DownloadBytes < 0 && r.UploadBytes < 0 {
			continue
		}
		name := bq.Name
		if name == "" {
			name = bq.ID
		}
		facts = append(facts, fact(l, "后端额度", esc(name)+" · "+trf(l, "剩余 %s · ↓ %s ↑ %s", quotaText(l, r.Tasks), formatBudgetBytes(l, r.DownloadBytes), formatBudgetBytes(l, r.UploadBytes))))
	}
	lines := []string{head, "<blockquote>" + strings.Join(facts, "\n") + "</blockquote>"}
	if p.Valid > 0 && p.Filtered == 0 {
		lines = append(lines, formatInputFailure(l, p, nil))
	} else {
		for i, failure := range p.Failures {
			if i == 3 {
				break
			}
			lines = append(lines, "❌ "+esc(truncateRunes(failure.Message, 80)))
		}
	}
	if n := len(p.Invalid); n > 0 {
		first := p.Invalid[0]
		where := fmt.Sprintf("#%d", first.Index+1)
		if first.Line > 0 {
			where = trf(l, "第 %d 行", first.Line)
		}
		lines = append(lines, esc(truncateRunes(trf(l, "⚠️ 无效 %d 条：%s %s", n, where, friendlyInvalidReason(l, first)), 80)))
	}
	for _, warning := range summarizeWarnings(l, p.Warnings) {
		lines = append(lines, "⚠️ "+warning)
	}
	var unavailable []string
	for _, id := range p.Unavailable {
		if label := localizeItemID(l, id, p.Selection.Offered); label != "" {
			unavailable = append(unavailable, esc(label))
		}
	}
	switch n := len(unavailable); {
	case n > 4:
		lines = append(lines, trf(l, "⚠️ 不可用 %d 项：%s", n, listPreview(l, unavailable, 3)))
	case n > 0:
		lines = append(lines, trf(l, "⚠️ 不可用：%s", listJoin(l, unavailable)))
	}
	if restrictions := summarizeRestrictions(l, p.Restrictions); len(restrictions) > 0 {
		sep := "；"
		if l == langEN {
			sep = "; "
		}
		lines = append(lines, "⛔ "+strings.Join(restrictions, sep))
	}
	return strings.Join(lines, "\n")
}

func scenarioLabel(l lang, p control.Preview, cat control.CatalogView, hasCat bool) string {
	selected := p.Selection.Selected
	if len(selected) == 0 {
		return tr(l, "未选择")
	}
	if hasCat {
		if cat.Preferences.DefaultRuleID != "" {
			for _, r := range cat.Rules {
				if r.ID == cat.Preferences.DefaultRuleID {
					ruleItems := intersectAvailable(r.Items, p.Selection.Offered)
					if (len(r.Items) == 0 && len(selected) > 0) || equalStringSets(ruleItems, selected) {
						return trf(l, "默认规则 · %s（%d 项）", esc(r.Name), len(selected))
					}
					break
				}
			}
		}
		for _, qp := range cat.QuickPresets {
			qpAvail := intersectAvailable(qp.Items, p.Selection.Offered)
			if len(qpAvail) > 0 && equalStringSets(qpAvail, selected) {
				return trf(l, "%s（%d 项）", tr(l, qp.Name), len(selected))
			}
		}
	}
	enabled := 0
	for _, it := range p.Selection.Offered {
		if it.Enabled {
			enabled++
		}
	}
	if enabled > 0 && len(selected) == enabled {
		return trf(l, "全量综合（%d 项）", len(selected))
	}
	var labels []string
	for _, id := range selected {
		if item, ok := p.Selection.Item(id); ok {
			labels = append(labels, esc(itemLabel(l, item)))
		}
	}
	return trf(l, "%d 项：%s", len(labels), listPreview(l, labels, 3))
}

// formatConfirmCard renders the concise 1-card confirmation for raw private DM
// input, highlighting source/node count, scenario, active backends, and any
// actionable blockers.
func formatConfirmCard(l lang, p control.Preview, cat control.CatalogView, hasCat, allOffline, quotaBlocked bool) string {
	if p.Filtered == 0 && p.Valid == 0 && (len(p.Failures) > 0 || len(p.Invalid) > 0) {
		return formatInputFailure(l, p, nil)
	}
	sourceNodes := trf(l, "%s · %d 个节点", inputKindLabel(l, p.Input.Kind), p.Filtered)
	if p.Recognized != p.Filtered || p.Valid != p.Filtered {
		sourceNodes += trf(l, "（识别 %d · 有效 %d）", p.Recognized, p.Valid)
	}
	summary := []string{
		fact(l, "来源", sourceNodes),
		fact(l, "方案", scenarioLabel(l, p, cat, hasCat)),
	}
	if len(p.Backends) > 0 {
		names := make([]string, 0, len(p.Backends))
		for _, backend := range p.Backends {
			name := esc(backend.Name)
			if backend.State == model.BackendOffline || backend.State == model.BackendDegraded {
				name += trf(l, "（%s）", backendStateName(l, backend.State))
			}
			names = append(names, name)
		}
		summary = append(summary, fact(l, "后端", listJoin(l, names)))
	}
	if f := filterSummary(l, p.Filter); f != "" {
		summary = append(summary, fact(l, "筛选", f))
	}
	if tLine := previewThreadsLine(l, p); tLine != "" {
		summary = append(summary, tLine)
	}
	left := p.Usage.Remaining
	limited := left.Tasks >= 0 || left.DownloadBytes >= 0 || left.UploadBytes >= 0
	if limited {
		summary = append(summary, fact(l, "额度", trf(l, "剩余 %s · ↓ %s ↑ %s", quotaText(l, left.Tasks), formatBudgetBytes(l, left.DownloadBytes), formatBudgetBytes(l, left.UploadBytes))))
	}
	for _, bq := range p.Usage.Backends {
		r := bq.Remaining
		if r.Tasks < 0 && r.DownloadBytes < 0 && r.UploadBytes < 0 {
			continue
		}
		name := bq.Name
		if name == "" {
			name = bq.ID
		}
		summary = append(summary, fact(l, "后端额度", esc(name)+" · "+trf(l, "剩余 %s · ↓ %s ↑ %s", quotaText(l, r.Tasks), formatBudgetBytes(l, r.DownloadBytes), formatBudgetBytes(l, r.UploadBytes))))
	}
	lines := []string{
		hb(trf(l, "🚀 准备就绪 · %s", quotaLabel(l, p.GroupID))),
		"<blockquote>" + strings.Join(summary, "\n") + "</blockquote>",
	}
	if p.Valid > 0 && p.Filtered == 0 {
		lines = append(lines, formatInputFailure(l, p, nil))
	} else {
		for i, failure := range p.Failures {
			if i == 2 {
				break
			}
			lines = append(lines, "❌ "+esc(truncateRunes(failure.Message, 80)))
		}
	}
	if allOffline {
		lines = append(lines, tr(l, "🔴 当前所选后端离线，请切换在线后端"))
	}
	if quotaBlocked {
		lines = append(lines, tr(l, "💳 额度不足，可减少节点或改做轻量检查"))
	}
	if n := len(p.Invalid); n > 0 {
		first := p.Invalid[0]
		where := fmt.Sprintf("#%d", first.Index+1)
		if first.Line > 0 {
			where = trf(l, "第 %d 行", first.Line)
		}
		lines = append(lines, esc(truncateRunes(trf(l, "⚠️ 无效 %d 条：%s %s", n, where, friendlyInvalidReason(l, first)), 80)))
	}
	for _, warning := range summarizeWarnings(l, p.Warnings) {
		lines = append(lines, "⚠️ "+warning)
	}
	var unavailable []string
	for _, id := range p.Unavailable {
		if label := localizeItemID(l, id, p.Selection.Offered); label != "" {
			unavailable = append(unavailable, esc(label))
		}
	}
	switch n := len(unavailable); {
	case n > 4:
		lines = append(lines, trf(l, "⚠️ 不可用 %d 项：%s", n, listPreview(l, unavailable, 3)))
	case n > 0:
		lines = append(lines, trf(l, "⚠️ 不可用：%s", listJoin(l, unavailable)))
	}
	if restrictions := summarizeRestrictions(l, p.Restrictions); len(restrictions) > 0 {
		sep := "；"
		if l == langEN {
			sep = "; "
		}
		lines = append(lines, "⛔ "+strings.Join(restrictions, sep))
	}
	return strings.Join(lines, "\n")
}

func quotaResourceName(l lang, resource string) string {
	switch resource {
	case control.QuotaResourceTasks:
		return tr(l, "任务数")
	case control.QuotaResourceUpload:
		return tr(l, "上传流量")
	default:
		return tr(l, "下载流量")
	}
}

// quotaExceededText names which limit refused the task: the space, the
// backend's total or the space's share of that backend.
func quotaExceededText(l lang, q control.QuotaExceeded) string {
	resource := quotaResourceName(l, q.Resource)
	name := q.BackendName
	if name == "" {
		name = q.BackendID
	}
	switch q.LimitKind {
	case control.QuotaLimitBackend:
		return trf(l, "💳 后端 %s 的%s总额度不足，请换用其他后端", esc(name), resource)
	case control.QuotaLimitScopeBackend:
		return trf(l, "💳 当前空间在后端 %s 的%s额度不足，可减少节点或换用其他后端", esc(name), resource)
	default:
		return trf(l, "💳 当前空间%s额度不足，可减少节点或改做轻量检查", resource)
	}
}

// speedExceededText names the backend whose duration or thread limit refused a task.
func speedExceededText(l lang, e control.SpeedLimitExceeded) string {
	name := e.BackendName
	if name == "" {
		name = e.BackendID
	}
	if e.Kind == "threads" {
		if e.Direction == "upload" {
			return trf(l, "🧵 上传线程 %d 超过后端 %s 的上限 %d", e.RequestedThreads, esc(name), e.MaxThreads)
		}
		return trf(l, "🧵 下载线程 %d 超过后端 %s 的上限 %d", e.RequestedThreads, esc(name), e.MaxThreads)
	}
	if e.Direction == "upload" {
		return trf(l, "⏱ 上传时长 %ds 超过后端 %s 的上限 %ds", e.Requested, esc(name), e.MaxSeconds)
	}
	return trf(l, "⏱ 下载时长 %ds 超过后端 %s 的上限 %ds", e.Requested, esc(name), e.MaxSeconds)
}

// previewThreadsLine formats effective download/upload threads for preview and
// confirmation cards whenever multi-thread or explicit thread overrides apply.
func previewThreadsLine(l lang, p control.Preview) string {
	hasDown, hasUp := false, false
	for _, id := range p.Selection.Selected {
		if id == engine.ItemDownload {
			hasDown = true
		} else if id == engine.ItemUpload {
			hasUp = true
		}
	}
	if !hasDown && !hasUp && p.Params.DownloadThreads == 0 && p.Params.UploadThreads == 0 {
		return ""
	}
	defDL, defUL := engine.DefaultDownloadThreads, engine.DefaultUploadThreads
	first := true
	applySpeed := func(sp control.SpeedEffective) {
		d := max(1, sp.DefaultDownloadThreads)
		u := max(1, sp.DefaultUploadThreads)
		if first {
			defDL, defUL, first = d, u, false
		} else {
			defDL = min(defDL, d)
			defUL = min(defUL, u)
		}
	}
	var targetIDs []string
	if len(p.SelectedBackends) > 0 {
		targetIDs = p.SelectedBackends
	} else if len(p.Backends) > 0 {
		targetIDs = make([]string, 0, len(p.Backends))
		for _, bk := range p.Backends {
			if bk.ID != "" {
				targetIDs = append(targetIDs, bk.ID)
			}
		}
	}
	if len(targetIDs) > 0 {
		for _, id := range targetIDs {
			if sp, ok := p.BackendSpeed[id]; ok {
				applySpeed(sp)
			}
		}
	} else {
		for _, sp := range p.BackendSpeed {
			applySpeed(sp)
		}
	}
	dl := p.Params.DownloadThreads
	if dl <= 0 {
		dl = defDL
	}
	ul := p.Params.UploadThreads
	if ul <= 0 {
		ul = defUL
	}
	if dl <= 1 && ul <= 1 && p.Params.DownloadThreads == 0 && p.Params.UploadThreads == 0 {
		return ""
	}
	return fact(l, "线程", trf(l, "下载 %dT · 上传 %dT", dl, ul))
}

// concurrencyExceededText names the backend or group policy ceiling that refused a task.
func concurrencyExceededText(l lang, e control.ConcurrencyLimitExceeded) string {
	name := e.BackendName
	if name == "" {
		name = e.BackendID
	}
	if e.Source == "group" || name == "" {
		return trf(l, "⚡ 并发数 %d 超过当前策略上限 %d", e.Requested, e.MaxConcurrency)
	}
	return trf(l, "⚡ 并发数 %d 超过后端 %s 的上限 %d", e.Requested, esc(name), e.MaxConcurrency)
}

// speedLimitText refuses a /params duration above the smallest limit of the
// selected backends and names the backends that impose it.
func speedLimitText(l lang, direction string, limit int, speed control.SpeedSummary, max func(control.SpeedEffective) int) string {
	var names []string
	for id, e := range speed.Backends {
		if max(e) == limit {
			name := speed.Names[id]
			if name == "" {
				name = id
			}
			names = append(names, name)
		}
	}
	sort.Strings(names)
	who := strings.Join(names, ", ")
	if direction == "upload" {
		return trf(l, "⏱ 上传时长不能超过 %ds（后端 %s 的上限）", limit, who)
	}
	return trf(l, "⏱ 下载时长不能超过 %ds（后端 %s 的上限）", limit, who)
}

// threadLimitText refuses a /params thread count above the smallest limit of
// the selected backends and names the backends that impose it.
func threadLimitText(l lang, direction string, limit int, speed control.SpeedSummary, maxFn func(control.SpeedEffective) int) string {
	var names []string
	for id, e := range speed.Backends {
		if maxFn(e) == limit {
			name := speed.Names[id]
			if name == "" {
				name = id
			}
			names = append(names, name)
		}
	}
	sort.Strings(names)
	who := strings.Join(names, ", ")
	if who == "" {
		if direction == "upload" {
			return trf(l, "🧵 上传线程不能超过 %d", limit)
		}
		return trf(l, "🧵 下载线程不能超过 %d", limit)
	}
	if direction == "upload" {
		return trf(l, "🧵 上传线程不能超过 %d（后端 %s 的上限）", limit, who)
	}
	return trf(l, "🧵 下载线程不能超过 %d（后端 %s 的上限）", limit, who)
}

// threadsLimit renders a thread limit; zero means unlimited (up to engine hard cap).
func threadsLimit(l lang, threads int) string {
	if threads <= 0 {
		return tr(l, "不限")
	}
	return fmt.Sprintf("%dT", threads)
}

// secondsLimit renders a duration limit; zero means unlimited.
func secondsLimit(l lang, seconds int) string {
	if seconds <= 0 {
		return tr(l, "不限")
	}
	return fmt.Sprintf("%ds", seconds)
}

func formatBudgetBytes(l lang, n int64) string {
	if n < 0 {
		return tr(l, "不限")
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

func quotaText(l lang, n int64) string {
	if n < 0 {
		return tr(l, "不限")
	}
	return trf(l, "%d 次", n)
}

func formatFilter(l lang, filter model.Filter) string {
	include, exclude := tr(l, "无"), tr(l, "无")
	if len(filter.Include) > 0 {
		include = esc(listJoin(l, filter.Include))
	}
	if len(filter.Exclude) > 0 {
		exclude = esc(listJoin(l, filter.Exclude))
	}
	facts := []string{
		fact(l, "包含", include),
		fact(l, "排除", exclude),
	}
	if incRe := strings.TrimSpace(filter.IncludeRegex); incRe != "" {
		facts = append(facts, fact(l, "包含正则", hcode(incRe)))
	}
	if excRe := strings.TrimSpace(filter.ExcludeRegex); excRe != "" {
		facts = append(facts, fact(l, "排除正则", hcode(excRe)))
	}
	if len(filter.Protocols) > 0 {
		facts = append(facts, fact(l, "协议", esc(listJoin(l, filter.Protocols))))
	} else {
		facts = append(facts, fact(l, "协议", tr(l, "全部")))
	}
	return hb(tr(l, "🔍 节点筛选")) + "\n<blockquote>" + strings.Join(facts, "\n") + "</blockquote>"
}

// itemCounts reports, per category in display order, how many available
// items are selected.
func itemCounts(l lang, sess *session) (lines []string, selected, available, unavailable int) {
	chosen := map[string]bool{}
	for _, id := range effectiveItems(sess) {
		chosen[id] = true
	}
	for _, c := range categories {
		var on, total int
		for _, item := range sess.Offered {
			if categoryOf(item).id != c.id {
				continue
			}
			if !item.Enabled {
				unavailable++
				continue
			}
			total++
			if chosen[item.ID] {
				on++
			}
		}
		if total > 0 {
			lines = append(lines, c.dot+" "+fact(l, c.name, fmt.Sprintf("%d/%d", on, total)))
		}
		selected += on
		available += total
	}
	return lines, selected, available, unavailable
}

// itemSelected reports whether the item is part of the effective selection.
// The effective set is refreshPreview's Items (explicit choice or the items
// control preselects), so the screen never preselects what /run would reject.
func itemSelected(sess *session, item model.TestItem) bool {
	if !item.Enabled {
		return false
	}
	for _, id := range effectiveItems(sess) {
		if id == item.ID {
			return true
		}
	}
	return false
}

func backendRunBadge(l lang, state control.BackendRunState) string {
	switch state {
	case control.RunRunning:
		return tr(l, "🔄 执行中")
	case control.RunCompleted:
		return tr(l, "🟢 已完成")
	case control.RunPartial:
		return tr(l, "🟡 部分完成")
	case control.RunFailed:
		return tr(l, "🔴 失败")
	case control.RunOffline:
		return tr(l, "🔴 离线")
	case control.RunReconciling:
		return tr(l, "🟡 核对中")
	default:
		return tr(l, "⏳ 排队中")
	}
}

func formatBackendRunLines(l lang, status model.TaskStatus, runs []control.BackendRun) []string {
	if len(runs) == 0 {
		if name := statusLocations(l, status); name != "" {
			return []string{fact(l, "后端", esc(name))}
		}
		return nil
	}
	formatOne := func(run control.BackendRun) string {
		name := status.BackendNames[run.BackendID]
		if name == "" {
			name = run.BackendID
		}
		line := esc(name) + " · " + backendRunBadge(l, run.State)
		if counts := backendProgressText(l, status.BackendProgress[run.BackendID]); counts != "" {
			line += " · " + counts
		}
		if run.Failure != nil && strings.TrimSpace(run.Failure.Message) != "" {
			line += "（" + esc(truncateRunes(friendlyFailure(l, run.Failure.Message), 48)) + "）"
		}
		return line
	}
	if len(runs) == 1 {
		out := []string{fact(l, "后端", formatOne(runs[0]))}
		for _, n := range backendNoticeLines(l, runs[0].Notices) {
			out = append(out, "  "+n)
		}
		return out
	}
	out := make([]string, 0, min(len(runs), 6)+1)
	out = append(out, fact(l, "后端", trf(l, "%d 个", len(runs))))
	for i, run := range runs {
		if i == 6 {
			out = append(out, "…")
			break
		}
		out = append(out, "  "+formatOne(run))
		for _, n := range backendNoticeLines(l, run.Notices) {
			out = append(out, "    "+n)
		}
	}
	return out
}

// backendNoticeLines renders a backend run's execution notice codes, such as
// an outdated backend that ignored the subscription DNS settings or items that
// were auto-skipped because the backend does not support them.
func backendNoticeLines(l lang, codes []string) []string {
	var out []string
	for _, code := range codes {
		switch code {
		case control.NoticeSubscriptionDNSUnsupported:
			out = append(out, tr(l, "⚠️ 该执行节点版本过旧或不支持订阅 DNS 配置，节点服务器按其自身 DNS 解析。"))
		case control.NoticeMultiThreadUnsupported:
			out = append(out, tr(l, "⚠️ 该执行节点版本过旧或不支持多线程测速，已自动降级为单线程执行。"))
		default:
			if items, ok := control.ParseUnsupportedItemsNotice(code); ok && len(items) > 0 {
				if labels := localizeItemIDs(l, items, nil); len(labels) > 0 {
					out = append(out, trf(l, "ℹ️ 该后端自动跳过不支持的项：%s", esc(listPreview(l, labels, 4))))
				}
			}
		}
	}
	return out
}

// backendProgressText is one backend's progress in explicit units: check
// items done (success, failure or skip) of its total, and nodes for which it
// reported every selected item.
func backendProgressText(l lang, p model.BackendProgress) string {
	if p.Total <= 0 {
		return ""
	}
	text := trf(l, "检测项 %d/%d", min(p.Total, p.Done+p.Failed+p.Skipped), p.Total)
	if p.NodesTotal > 0 {
		text += " · " + trf(l, "节点 %d/%d", p.NodesDone, p.NodesTotal)
	}
	return text
}

// friendlyFailure is the user-facing explanation of a raw failure message in
// the user's language; unrecognized messages are shown as they are.
func friendlyFailure(l lang, raw string) string {
	raw = strings.TrimSpace(raw)
	if zh, en, ok := model.FriendlyReason(raw); ok {
		if l == langEN {
			return en
		}
		return zh
	}
	return raw
}

func progressBar(percent float64) string {
	n := min(10, max(0, int(percent/10)))
	return strings.Repeat("▰", n) + strings.Repeat("▱", 10-n)
}

func statusLocations(l lang, status model.TaskStatus) string {
	var names []string
	for _, id := range status.Backends {
		if name := status.BackendNames[id]; name != "" {
			names = append(names, name)
		}
	}
	return listJoin(l, names)
}

func elapsed(status model.TaskStatus, now time.Time) string {
	p := status.Progress
	if p.StartedAt == nil {
		return ""
	}
	end := now
	if status.State.Terminal() {
		end = status.UpdatedAt
	}
	if end.Before(*p.StartedAt) {
		return ""
	}
	return end.Sub(*p.StartedAt).Truncate(time.Second).String()
}

// liveStatus is the progress card that delivery keeps editing in place.
func liveStatus(l lang, status model.TaskStatus, now time.Time) string {
	return liveStatusView(l, control.TaskStatusView{TaskStatus: status}, now)
}

// liveStatusView renders the progress card including per-backend run states.
func liveStatusView(l lang, view control.TaskStatusView, now time.Time) string {
	status := view.TaskStatus
	p := status.Progress
	terminal := status.State.Terminal()
	pct := p.Percent()
	if p.Total == 0 && !terminal {
		pct = 0
	}
	head := stateBadge(l, status.State)
	var block []string
	if !terminal {
		head = fmt.Sprintf("%s · %.0f%%", head, pct)
		block = append(block, progressBar(pct))
	}
	if qLine := queuePositionFact(l, status.State, status.QueuePosition, status.QueueLength); qLine != "" {
		block = append(block, qLine)
	}
	if !terminal {
		block = append(block, taskScopeLines(l, view)...)
	}
	var facts []string
	if terminal && len(status.Backends) == 1 {
		if names := statusLocations(l, status); names != "" {
			facts = append(facts, esc(names))
		}
	}
	if p.NodesTotal > 0 {
		facts = append(facts, trf(l, "节点 %d/%d", p.NodesDone, p.NodesTotal))
	}
	if p.Total > 0 {
		facts = append(facts, trf(l, "检测项 %d/%d", min(p.Total, p.Done+p.Failed+p.Skipped), p.Total))
	}
	if d := elapsed(status, now); d != "" {
		facts = append(facts, trf(l, "用时 %s", d))
	}
	switch {
	case len(facts) > 0:
		block = append(block, strings.Join(facts, " · "))
	case !terminal:
		block = append(block, tr(l, "等待后端开始"))
	}
	if !terminal || len(status.Backends) != 1 || len(view.BackendRuns) > 1 || (len(view.BackendRuns) == 1 && view.BackendRuns[0].Failure != nil) {
		block = append(block, formatBackendRunLines(l, status, view.BackendRuns)...)
	} else if len(view.BackendRuns) == 1 {
		block = append(block, backendNoticeLines(l, view.BackendRuns[0].Notices)...)
	}
	if p.Failed > 0 || p.Skipped > 0 {
		block = append(block, fact(l, "异常", trf(l, "失败 %d · 跳过 %d", p.Failed, p.Skipped)))
	}
	if status.Failure != nil && status.Failure.Message != "" {
		block = append(block, fact(l, "原因", esc(truncateRunes(friendlyFailure(l, status.Failure.Message), 120))))
	}
	if len(block) == 0 {
		return hb(head)
	}
	return hb(head) + "\n<blockquote>" + strings.Join(block, "\n") + "</blockquote>"
}

// taskScopeLines summarize what this run covers: node count, backends and
// item count, plus the quota estimate frozen at confirmation when known.
func taskScopeLines(l lang, view control.TaskStatusView) []string {
	status := view.TaskStatus
	var scope []string
	if n := status.Progress.NodesTotal; n > 0 {
		scope = append(scope, trf(l, "节点 %d", n))
	}
	if names := statusLocations(l, status); names != "" {
		scope = append(scope, trf(l, "后端 %s", esc(names)))
	}
	if k := len(status.ItemLabels); k > 0 {
		scope = append(scope, trf(l, "检测项 %d", k))
	}
	var out []string
	if len(scope) > 0 {
		out = append(out, fact(l, "本次", strings.Join(scope, " · ")))
	}
	if est := view.Estimate; est != nil {
		out = append(out, fact(l, "预估额度", trf(l, "任务 %d · ↓ %s · ↑ %s", est.Tasks, formatBudgetBytes(l, est.DownloadBytes), formatBudgetBytes(l, est.UploadBytes))))
	}
	return out
}

// formatStatus is the task detail card opened from the task list or /status.
func formatStatus(l lang, status model.TaskStatus) string {
	return formatStatusView(l, control.TaskStatusView{TaskStatus: status})
}

func formatStatusView(l lang, view control.TaskStatusView) string {
	status := view.TaskStatus
	p := status.Progress
	title := tr(l, strings.TrimSpace(status.Title))
	if title == "" {
		title = tr(l, "节点测试")
	}
	head := hb(stateBadge(l, status.State) + " · " + esc(title))
	when := status.CreatedAt.Local().Format("01/02 15:04")
	if d := elapsed(status, time.Now()); d != "" && status.State.Terminal() {
		when += " · " + trf(l, "用时 %s", d)
	}
	facts := []string{fact(l, "时间", when)}
	if qLine := queuePositionFact(l, status.State, status.QueuePosition, status.QueueLength); qLine != "" {
		facts = append(facts, qLine)
	}
	if p.Total == 0 && !status.State.Terminal() {
		facts = append(facts, fact(l, "进度", tr(l, "等待执行")))
	} else {
		facts = append(facts, fact(l, "进度", fmt.Sprintf("%s %.0f%%", progressBar(p.Percent()), p.Percent())))
		counts := fmt.Sprintf("%d/%d", min(p.Total, p.Done+p.Failed+p.Skipped), p.Total)
		if p.NodesTotal > 0 {
			counts += " · " + trf(l, "节点 %d/%d", p.NodesDone, p.NodesTotal)
		}
		facts = append(facts, fact(l, "检测项", counts))
	}
	facts = append(facts, formatBackendRunLines(l, status, view.BackendRuns)...)
	if len(status.ItemLabels) > 0 {
		labels := make([]string, len(status.ItemLabels))
		for i, label := range status.ItemLabels {
			labels[i] = esc(tr(l, label))
		}
		facts = append(facts, fact(l, "检测", listPreview(l, labels, 4)))
	}
	if p.Failed > 0 || p.Skipped > 0 {
		facts = append(facts, fact(l, "异常", trf(l, "失败 %d · 跳过 %d", p.Failed, p.Skipped)))
	}
	if status.Failure != nil {
		reason := friendlyFailure(l, status.Failure.Message)
		if reason == "" {
			reason = status.Failure.Code
		}
		facts = append(facts, fact(l, "原因", esc(truncateRunes(reason, 120))))
	}
	return head + "\n<blockquote>" + strings.Join(facts, "\n") + "</blockquote>"
}

func queuePositionFact(l lang, state model.TaskState, pos, total int) string {
	if state != model.TaskPending || pos <= 0 {
		return ""
	}
	if total > 1 {
		return fact(l, "排队", trf(l, "第 %d/%d 位 · 等待空闲执行槽位", pos, total))
	}
	return fact(l, "排队", trf(l, "第 %d 位 · 等待空闲执行槽位", pos))
}

func backendModeLabel(l lang, mode string) string {
	switch model.NormalizeBackendMode(mode) {
	case model.BackendModePipeline:
		return tr(l, "流水线")
	case model.BackendModeSerial:
		return tr(l, "串行依次")
	default:
		return tr(l, "并发联测")
	}
}

func sortByLabel(l lang, sortBy string) string {
	switch strings.ToLower(strings.TrimSpace(sortBy)) {
	case model.SortName:
		return tr(l, "按名称")
	case model.SortLatencyAsc:
		return tr(l, "延迟升序")
	case model.SortDownloadDesc:
		return tr(l, "下载降序")
	case model.SortUploadDesc:
		return tr(l, "上传降序")
	case model.SortUnlocksDesc:
		return tr(l, "解锁数降序")
	default:
		return tr(l, "按原顺序")
	}
}

func themeLabel(l lang, theme string) string {
	switch model.NormalizeReportTheme(theme) {
	case model.ReportThemeDark:
		return tr(l, "深色")
	case model.ReportThemeOcean:
		return tr(l, "潮汐青")
	case model.ReportThemePaper:
		return tr(l, "暖纸白")
	default:
		return tr(l, "浅色")
	}
}

func scaleLabel(l lang, scale int) string {
	if scale == 1 {
		return tr(l, "1x 标准")
	}
	return tr(l, "2x 高清")
}

func speedUnitLabel(unit string) string {
	return model.NormalizeSpeedUnit(unit)
}

func reportStyleLabel(l lang, style string) string {
	switch model.NormalizeReportStyle(style) {
	case model.ReportStyleClassic:
		return tr(l, "经典饱满")
	case model.ReportStyleMinimal:
		return tr(l, "克制极简")
	default:
		return tr(l, "现代热力")
	}
}

func singleNodeViewLabel(l lang, view string) string {
	switch model.NormalizeSingleNodeView(view) {
	case model.SingleNodeViewTable:
		return tr(l, "紧凑表格")
	default:
		return tr(l, "详单卡片")
	}
}

func effectiveReportPrefs(prefs model.ReportPreferences, defaults model.ReportPreferences) model.ReportPreferences {
	return model.DefaultReportPreferences().Merge(defaults).Merge(prefs)
}

func formatStyleSummary(l lang, eff model.ReportPreferences) string {
	return fmt.Sprintf("%s · %s · %s · %s", reportStyleLabel(l, eff.Style), themeLabel(l, eff.Theme), speedUnitLabel(eff.SpeedUnit), scaleLabel(l, eff.Scale))
}

func hideColumnLabel(l lang, col string) string {
	switch strings.ToLower(strings.TrimSpace(col)) {
	case "protocol":
		return tr(l, "协议")
	case "entry":
		return tr(l, "入口")
	case "exit":
		return tr(l, "出口")
	case "speed_max":
		return tr(l, "最大速度")
	case "speed_series":
		return tr(l, "每秒时序图")
	case engine.ItemTCPPing:
		return tr(l, "TCP 延迟")
	case engine.ItemHTTP:
		return tr(l, "HTTP 时延")
	case engine.ItemPacketLoss:
		return tr(l, "丢包率")
	case engine.ItemDownload:
		return tr(l, "下载速度")
	case engine.ItemUpload:
		return tr(l, "上传速度")
	default:
		return col
	}
}

func formatStyleCard(l lang, eff model.ReportPreferences) string {
	mask := tr(l, "开启")
	if eff.MaskIP != nil && !*eff.MaskIP {
		mask = tr(l, "关闭")
	}
	pageSize := tr(l, "自动（单图合并）")
	if eff.PageSize > 0 {
		pageSize = trf(l, "%d 个/页", eff.PageSize)
	}
	hidden := tr(l, "无")
	if len(eff.HideColumns) > 0 {
		labels := make([]string, len(eff.HideColumns))
		for i, col := range eff.HideColumns {
			labels[i] = esc(hideColumnLabel(l, col))
		}
		hidden = listJoin(l, labels)
	}
	summary := []string{
		fact(l, "外观风格", reportStyleLabel(l, eff.Style)),
		fact(l, "主题", themeLabel(l, eff.Theme)),
		fact(l, "速度单位", speedUnitLabel(eff.SpeedUnit)),
		fact(l, "单节点样式", singleNodeViewLabel(l, eff.SingleNodeView)),
		fact(l, "清晰度", scaleLabel(l, eff.Scale)),
		fact(l, "排序", sortByLabel(l, eff.SortBy)),
		fact(l, "IP 脱敏", mask),
		fact(l, "每页节点", pageSize),
		fact(l, "隐藏列", hidden),
	}
	if eff.Brand != "" {
		summary = append(summary, fact(l, "品牌", esc(eff.Brand)))
	}
	if eff.Title != "" {
		summary = append(summary, fact(l, "标题", esc(eff.Title)))
	}
	if eff.Footer != "" {
		summary = append(summary, fact(l, "页脚", esc(eff.Footer)))
	}
	lines := []string{
		hb(tr(l, "🎨 报告样式 · 与网页端同步")),
		"<blockquote>" + strings.Join(summary, "\n") + "</blockquote>",
	}
	return strings.Join(lines, "\n")
}

func activePresetLabel(l lang, cat control.CatalogView) string {
	prefs := cat.Preferences
	if cat.DefaultItemsSource == control.DefaultItemsSourceRule && prefs.DefaultRuleID != "" {
		for _, r := range cat.Rules {
			if r.ID == prefs.DefaultRuleID {
				return trf(l, "默认规则 · %s", esc(r.Name))
			}
		}
	}
	items := cat.DefaultItems
	if len(items) == 0 {
		items = prefs.LastItems
	}
	if len(items) == 0 {
		return tr(l, "全量综合")
	}
	for _, qp := range cat.QuickPresets {
		if len(qp.Items) == len(items) && equalStringSets(qp.Items, items) {
			return tr(l, qp.Name)
		}
	}
	return trf(l, "自定义（%d 项）", len(items))
}

func equalStringSets(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := make(map[string]int, len(a))
	for _, s := range a {
		seen[s]++
	}
	for _, s := range b {
		if seen[s] == 0 {
			return false
		}
		seen[s]--
	}
	return true
}

func formatPresetCard(l lang, cat control.CatalogView) string {
	summary := []string{
		fact(l, "当前", activePresetLabel(l, cat)),
	}
	if f := filterSummary(l, cat.Preferences.LastFilter); f != "" {
		summary = append(summary, fact(l, "筛选", f))
	}
	lines := []string{
		hb(tr(l, "🧪 默认测试方案 · 与网页端同步")),
		"<blockquote>" + strings.Join(summary, "\n") + "</blockquote>",
		trf(l, "发送订阅时默认采用当前方案，也可点选下方自选检测项或管理常用预设；前导 %s 可临时切换。", hcode(tr(l, "#方案名"))),
	}
	return strings.Join(lines, "\n")
}

func formatPerNodeLimit(l lang, limit *model.PayloadBytes) string {
	if limit == nil || (limit.DownloadBytes <= 0 && limit.UploadBytes <= 0) {
		return tr(l, "不限")
	}
	dl := tr(l, "不限")
	if limit.DownloadBytes > 0 {
		dl = formatBudgetBytes(l, limit.DownloadBytes)
	}
	ul := tr(l, "不限")
	if limit.UploadBytes > 0 {
		ul = formatBudgetBytes(l, limit.UploadBytes)
	}
	return "↓ " + dl + " ↑ " + ul
}

// formatParams shows the session parameters. An empty duration shows the
// effective default of the selected backends; the limit line shows the
// smallest limit among them.
func formatParams(l lang, params control.Params, limit *model.PayloadBytes, speed control.SpeedEffective, maxConc int) string {
	n := params.Normalized()
	duration := func(value, def int) string {
		if value > 0 {
			return fmt.Sprintf("%ds", value)
		}
		return trf(l, "默认 %ds", def)
	}
	threads := func(value, def int) string {
		if value > 0 {
			return fmt.Sprintf("%dT", value)
		}
		return trf(l, "默认 %dT", max(1, def))
	}
	conc := tr(l, "默认")
	if params.Concurrency > 0 {
		conc = strconv.Itoa(params.Concurrency)
	}
	if maxConc > 0 {
		conc += trf(l, "（上限 %d）", maxConc)
	}
	summary := []string{
		fact(l, "测速", trf(l, "延迟样本 %d · 下载 %s · 上传 %s", n.LatencySamples, duration(params.DownloadSeconds, speed.DefaultDownloadSeconds), duration(params.UploadSeconds, speed.DefaultUploadSeconds))),
		fact(l, "上限", trf(l, "下载 %s · 上传 %s", secondsLimit(l, speed.MaxDownloadSeconds), secondsLimit(l, speed.MaxUploadSeconds))),
		fact(l, "线程", trf(l, "下载 %s（上限 %s） · 上传 %s（上限 %s）", threads(params.DownloadThreads, speed.DefaultDownloadThreads), threadsLimit(l, speed.MaxDownloadThreads), threads(params.UploadThreads, speed.DefaultUploadThreads), threadsLimit(l, speed.MaxUploadThreads))),
		fact(l, "并发", conc+" · "+fact(l, "排序", sortByLabel(l, params.SortBy))),
		fact(l, "多后端调度", backendModeLabel(l, params.BackendMode)),
		fact(l, "超时", trf(l, "总 %ds · 单项 %ds · 脚本 %ds", n.TimeoutSeconds, n.SingleTimeoutSeconds, n.ScriptTimeoutSeconds)),
		fact(l, "单节点流量", formatPerNodeLimit(l, limit)),
	}
	lines := []string{
		hb(tr(l, "⏱ 执行参数")),
		"<blockquote>" + strings.Join(summary, "\n") + "</blockquote>",
		trf(l, "命令示例：%s", hcode("/params download=15 dl_threads=4 ul_threads=4 concurrency=8 mode=pipeline")),
	}
	return strings.Join(lines, "\n")
}

func formatAccountUsageCard(l lang, groupID string, info *accessInfo, u control.UsageView) string {
	var lines []string
	if groupID == "" && info != nil {
		lines = append(lines, hb(trf(l, "📊 账号与用量 · %s", quotaLabel(l, groupID))))
		roleLabel := tr(l, "成员")
		if info.Role == control.RoleAdmin {
			roleLabel = tr(l, "管理员")
		}
		meta := []string{
			"👤 " + fact(l, "身份", roleLabel+" · ID "+hcode(info.TGID)),
		}
		if info.Username != "" {
			meta = append(meta, "🔗 "+fact(l, "网页账号", hcode(info.Username)))
		}
		if u.Period != "" {
			meta = append(meta, "📅 "+fact(l, "周期", esc(u.Period)))
		}
		lines = append(lines, "<blockquote>"+strings.Join(meta, "\n")+"</blockquote>")
	} else {
		lines = append(lines, hb(trf(l, "📊 资源用量 · %s", quotaLabel(l, groupID))))
		if u.Period != "" {
			lines = append(lines, fact(l, "周期", esc(u.Period)))
		}
	}
	quotaPair := func(used, limit, rem int64, isBytes bool) string {
		if isBytes {
			if limit < 0 {
				return trf(l, "已用 %s · 剩余不限", formatBudgetBytes(l, used))
			}
			return trf(l, "已用 %s / %s · 剩余 %s", formatBudgetBytes(l, used), formatBudgetBytes(l, limit), formatBudgetBytes(l, rem))
		}
		if limit < 0 {
			return trf(l, "已用 %d 次 · 剩余不限", used)
		}
		return trf(l, "已用 %d / %d 次 · 剩余 %s", used, limit, quotaText(l, rem))
	}
	lines = append(lines,
		fact(l, "任务", quotaPair(u.Used.Tasks, u.Limits.Tasks, u.Remaining.Tasks, false)),
		fact(l, "下载", quotaPair(u.Used.DownloadBytes, u.Limits.DownloadBytes, u.Remaining.DownloadBytes, true)),
		fact(l, "上传", quotaPair(u.Used.UploadBytes, u.Limits.UploadBytes, u.Remaining.UploadBytes, true)),
	)
	for _, bq := range u.Backends {
		r := bq.Remaining
		if r.Tasks < 0 && r.DownloadBytes < 0 && r.UploadBytes < 0 {
			continue
		}
		name := bq.Name
		if name == "" {
			name = bq.ID
		}
		lines = append(lines, fact(l, "后端额度", esc(name)+" · "+trf(l, "剩余 %s · ↓ %s ↑ %s", quotaText(l, r.Tasks), formatBudgetBytes(l, r.DownloadBytes), formatBudgetBytes(l, r.UploadBytes))))
	}
	return strings.Join(lines, "\n")
}

func formatUsageCard(l lang, groupID string, u control.UsageView) string {
	return formatAccountUsageCard(l, groupID, nil, u)
}

func formatOnboarding(l lang, info accessInfo) string {
	idCode := hcode(info.TGID)
	statusText := tr(l, "未授权 · 账号未注册")
	if info.Registered {
		statusText = tr(l, "未授权 · 没有测试权限")
	}
	meta := []string{
		fact(l, "Telegram ID", idCode),
		fact(l, "状态", statusText),
	}
	if info.Username != "" {
		meta = append(meta, fact(l, "网页账号", hcode(info.Username)))
	}
	var steps []string
	if info.Registered {
		steps = []string{
			trf(l, "1. 已有已授权网页账号：登录网页「账号设置 → Telegram 绑定」输入上方 ID 获取绑定码，再发送 %s", hcode(tr(l, "/link 绑定码"))),
			trf(l, "2. 联系管理员开通个人测试权限（管理员可执行 %s）", hcode("/grant "+info.TGID)),
		}
	} else {
		steps = []string{
			trf(l, "1. 已有网页账号：登录网页「账号设置 → Telegram 绑定」输入上方 ID 获取绑定码，再发送 %s", hcode(tr(l, "/link 绑定码"))),
			trf(l, "2. 尚无网页账号：将上方 ID 发给管理员开通（管理员可执行 %s）", hcode("/grant "+info.TGID)),
		}
	}
	lines := []string{
		hb(tr(l, "🌊 汐音 · 尚未开通个人测试")),
		"<blockquote>" + strings.Join(meta, "\n") + "</blockquote>",
		hb(tr(l, "开通方式")),
		strings.Join(steps, "\n"),
		"",
		tr(l, "完成绑定或授权后，点击下方「刷新状态」即可进入工作台。"),
	}
	return strings.Join(lines, "\n")
}

func formatWhoami(l lang, info accessInfo) string {
	idCode := hcode(info.TGID)
	meta := []string{
		trf(l, "用户 ID：%s", idCode),
	}
	if info.Username != "" {
		meta = append(meta, fact(l, "网页账号", hcode(info.Username)))
	}
	if !info.Registered {
		meta = append(meta, fact(l, "身份", tr(l, "未授权 · 账号未注册")))
	} else {
		label := tr(l, "成员")
		if info.Role == control.RoleAdmin {
			label = tr(l, "管理员")
		}
		access := tr(l, "未开通测试")
		if info.Authorized {
			access = tr(l, "已开通测试")
		}
		meta = append(meta, fact(l, "身份", label+" · "+access))
	}
	lines := []string{
		hb(tr(l, "👤 账号身份")),
		"<blockquote>" + strings.Join(meta, "\n") + "</blockquote>",
	}
	if !info.Authorized {
		lines = append(lines,
			hb(tr(l, "开通方式")),
			trf(l, "1. 已有网页账号：登录网页「账号设置 → Telegram 绑定」输入上方 ID 获取绑定码，再发送 %s", hcode(tr(l, "/link 绑定码"))),
			trf(l, "2. 尚无网页账号：将上方 ID 发给管理员开通（管理员可执行 %s）", hcode("/grant "+info.TGID)),
		)
	}
	return strings.Join(lines, "\n")
}

func formatBackendsSummary(l lang, all []control.BackendView, selected []string) string {
	if len(all) == 0 {
		return tr(l, "尚未注册后端")
	}
	online := 0
	byID := make(map[string]control.BackendView, len(all))
	for _, bv := range all {
		byID[bv.ID] = bv
		if bv.State == model.BackendOnline {
			online++
		}
	}
	var names []string
	for _, id := range selected {
		if bv, ok := byID[id]; ok {
			names = append(names, esc(bv.Name))
		}
	}
	if len(names) == 0 {
		for _, bv := range all {
			names = append(names, esc(bv.Name))
		}
	}
	summary := trf(l, "%s（%d/%d 在线）", listPreview(l, names, 2), online, len(all))
	if online == 0 {
		return "🔴 " + summary
	}
	return summary
}

func formatSpaceBackendsSummary(l lang, cat control.CatalogView) string {
	if len(cat.Backends) == 0 {
		return tr(l, "尚未注册后端")
	}
	if cat.BackendSelectionMode == control.BackendSelectionManualRequired {
		online := len(onlineBackends(cat))
		if len(cat.DefaultBackendsPinned) > 0 {
			return trf(l, "默认后端离线（%d 个在线，需手动选择）", online)
		}
		return trf(l, "每次手动选择（%d/%d 在线）", online, len(cat.Backends))
	}
	return formatBackendsSummary(l, cat.Backends, cat.DefaultBackends)
}

func formatHomeDashboard(l lang, info accessInfo, cat control.CatalogView, hasCat bool) string {
	title := tr(l, "🌊 汐音工作台")
	if info.Username != "" {
		title += " · " + esc(info.Username)
	} else if info.Role == control.RoleAdmin {
		title += " · " + tr(l, "管理员")
	}
	lines := []string{hb(title)}
	if hasCat {
		eff := effectiveReportPrefs(cat.Preferences.ReportPrefs, cat.ReportDefaults)
		summary := []string{
			"🧪 " + fact(l, "默认方案", activePresetLabel(l, cat)),
			"🖥 " + fact(l, "默认后端", formatSpaceBackendsSummary(l, cat)),
			"🎨 " + fact(l, "报告样式", formatStyleSummary(l, eff)),
		}
		lines = append(lines, "<blockquote>"+strings.Join(summary, "\n")+"</blockquote>")
	}
	lines = append(lines, tr(l, "直接发送订阅链接、分享链接或配置文件即可立即开测。"),
		trf(l, "先预检 %s · 临时换方案 %s", hcode(tr(l, "/preview 订阅链接")), hcode(tr(l, "#方案 订阅链接"))))
	return strings.Join(lines, "\n")
}

func langPrefLabel(l lang, pref string) string {
	switch pref {
	case string(langZH):
		return tr(l, "简体中文")
	case string(langEN):
		return "English"
	default:
		if l == langEN {
			return tr(l, "自动跟随") + " (English)"
		}
		return tr(l, "自动跟随") + "（" + tr(l, "简体中文") + "）"
	}
}

func formatSettingsHub(l lang, cat control.CatalogView, eff model.ReportPreferences, langPref string) string {
	pageLabel := tr(l, "自动分页")
	if eff.PageSize > 0 {
		pageLabel = trf(l, "%d 个/页", eff.PageSize)
	}
	summary := []string{
		"🧪 " + fact(l, "默认方案", activePresetLabel(l, cat)),
		"🖥 " + fact(l, "默认后端", formatSpaceBackendsSummary(l, cat)),
		"🎨 " + fact(l, "样式", formatStyleSummary(l, eff)+" · "+pageLabel),
		"🌐 " + fact(l, "语言", langPrefLabel(l, langPref)),
	}
	lines := []string{
		hb(tr(l, "⚙️ 偏好与设置")),
		"<blockquote>" + strings.Join(summary, "\n") + "</blockquote>",
		tr(l, "统一管理默认测试方案、默认后端、报告样式、语言、用量与执行参数，修改与网页端实时同步。"),
	}
	return strings.Join(lines, "\n")
}

func formatItemsCompact(l lang, offered []model.TestItem, selected []string) string {
	var avail []model.TestItem
	for _, it := range offered {
		if it.Enabled {
			avail = append(avail, it)
		}
	}
	if len(avail) == 0 {
		return tr(l, "暂无可用项")
	}
	if selected == nil {
		return trf(l, "全部可用（%d 项）", len(avail))
	}
	var labels []string
	for _, id := range selected {
		if it, ok := offeredItem(offered, id); ok && it.Enabled {
			labels = append(labels, esc(itemLabel(l, it)))
		}
	}
	if len(labels) == 0 {
		return tr(l, "未选择")
	}
	if len(labels) == len(avail) {
		return trf(l, "全部可用（%d 项）", len(avail))
	}
	return trf(l, "已选 %d/%d 项：%s", len(labels), len(avail), listPreview(l, labels, 2))
}

func formatParamsCompact(l lang, params control.Params, limit *model.PayloadBytes, speed control.SpeedEffective) string {
	dur := func(v, def int) string {
		if v > 0 {
			return fmt.Sprintf("%ds", v)
		}
		return trf(l, "默认 %ds", def)
	}
	conc := tr(l, "并发默认")
	if params.Concurrency > 0 {
		conc = trf(l, "并发 %d", params.Concurrency)
	}
	dlText := "↓ " + dur(params.DownloadSeconds, speed.DefaultDownloadSeconds)
	if params.DownloadThreads > 0 {
		dlText += fmt.Sprintf(" %dT", params.DownloadThreads)
	} else if speed.DefaultDownloadThreads > 1 {
		dlText += fmt.Sprintf(" %dT", speed.DefaultDownloadThreads)
	}
	ulText := "↑ " + dur(params.UploadSeconds, speed.DefaultUploadSeconds)
	if params.UploadThreads > 0 {
		ulText += fmt.Sprintf(" %dT", params.UploadThreads)
	} else if speed.DefaultUploadThreads > 1 {
		ulText += fmt.Sprintf(" %dT", speed.DefaultUploadThreads)
	}
	parts := []string{
		conc,
		dlText,
		ulText,
	}
	switch model.NormalizeBackendMode(params.BackendMode) {
	case model.BackendModePipeline:
		parts = append(parts, tr(l, "多后端流水线"))
	case model.BackendModeSerial:
		parts = append(parts, tr(l, "多后端串行"))
	}
	if limit != nil && (limit.DownloadBytes > 0 || limit.UploadBytes > 0) {
		parts = append(parts, formatPerNodeLimit(l, limit))
	}
	return strings.Join(parts, " · ")
}

func formatConfigHub(l lang, itemsSummary, backendsSummary string, filter model.Filter, params control.Params, limit *model.PayloadBytes, speed control.SpeedEffective) string {
	flt := filterSummary(l, filter)
	if flt == "" {
		flt = tr(l, "无筛选")
	}
	summary := []string{
		"🧪 " + fact(l, "检测项目", itemsSummary),
		"🖥 " + fact(l, "执行后端", backendsSummary),
		"🔍 " + fact(l, "节点筛选", flt),
		"⏱ " + fact(l, "执行参数", formatParamsCompact(l, params, limit, speed)),
	}
	lines := []string{
		hb(tr(l, "⚙️ 测试配置")),
		"<blockquote>" + strings.Join(summary, "\n") + "</blockquote>",
		tr(l, "选择下方配置项进行调整，修改后自动与网页端同步。"),
	}
	return strings.Join(lines, "\n")
}

func formatRuleDetail(l lang, rule control.Rule, isDefault bool, backendNames, itemNames []string) string {
	title := trf(l, "📚 规则详情 · %s", esc(rule.Name))
	if isDefault {
		title = "★ " + trf(l, "规则详情 · %s", esc(rule.Name))
	}
	var facts []string
	if isDefault {
		facts = append(facts, fact(l, "状态", tr(l, "当前默认规则")))
	}
	if len(itemNames) == 0 {
		facts = append(facts, fact(l, "检测", tr(l, "默认全部可用项")))
	} else {
		escaped := make([]string, len(itemNames))
		for i, n := range itemNames {
			escaped[i] = esc(n)
		}
		facts = append(facts, fact(l, "检测", trf(l, "%d 项：%s", len(escaped), listPreview(l, escaped, 4))))
	}
	if len(backendNames) > 0 {
		escaped := make([]string, len(backendNames))
		for i, n := range backendNames {
			escaped[i] = esc(n)
		}
		facts = append(facts, fact(l, "后端", listJoin(l, escaped)))
	}
	if f := filterSummary(l, rule.Filter); f != "" {
		facts = append(facts, fact(l, "筛选", f))
	}
	var pParts []string
	if rule.Params.Concurrency > 0 {
		pParts = append(pParts, trf(l, "并发 %d", rule.Params.Concurrency))
	}
	if rule.Params.DownloadSeconds > 0 {
		pParts = append(pParts, trf(l, "下载 %ds", rule.Params.DownloadSeconds))
	}
	if rule.Params.UploadSeconds > 0 {
		pParts = append(pParts, trf(l, "上传 %ds", rule.Params.UploadSeconds))
	}
	if rule.Params.DownloadThreads > 0 {
		pParts = append(pParts, trf(l, "下载 %dT", rule.Params.DownloadThreads))
	}
	if rule.Params.UploadThreads > 0 {
		pParts = append(pParts, trf(l, "上传 %dT", rule.Params.UploadThreads))
	}
	sortBy := rule.Params.SortBy
	if sortBy == "" {
		sortBy = rule.SortBy
	}
	if sortBy != "" && sortBy != model.SortOriginal {
		pParts = append(pParts, sortByLabel(l, sortBy))
	}
	if mode := model.NormalizeBackendMode(rule.Params.BackendMode); mode != model.BackendModeParallel {
		pParts = append(pParts, backendModeLabel(l, mode))
	}
	if len(pParts) > 0 {
		facts = append(facts, fact(l, "参数", strings.Join(pParts, " · ")))
	}
	if rule.PerNodeLimit != nil && (rule.PerNodeLimit.DownloadBytes > 0 || rule.PerNodeLimit.UploadBytes > 0) {
		facts = append(facts, fact(l, "单节点流量", formatPerNodeLimit(l, rule.PerNodeLimit)))
	}
	return hb(title) + "\n<blockquote>" + strings.Join(facts, "\n") + "</blockquote>\n" + trf(l, "快捷直测：%s", hcode("/test #"+rule.Name))
}

const helpZH = `<b>❓ 汐音 · 使用帮助</b>

<b>🚀 开始测试</b>
· 直发即测：直接发送订阅链接、分享链接或配置文件立即开测（支持前导 <code>#方案</code> 临时切换；多后端未固定时弹出一步选测卡）。
· 命令直测：<code>/test</code> [#方案] 链接 [包含] [排除] 支持筛选与参数覆盖（<code>?s=&amp;include=&amp;sort=&amp;d=&amp;t=&amp;mode=parallel|pipeline|serial</code>）。
· 场景快捷：<code>/speed</code> 下载测速 · <code>/uspeed</code> 上传测速 · <code>/topo</code> 拓扑分析 · <code>/re</code> 覆写复测上次任务。
· 实用工具：<code>/subinfo</code>（<code>/traffic</code>）查询订阅流量与到期 · <code>/checkslave</code> 查看可见后端健康与延迟。
· <code>/bgp AS13335</code> 查询 BGP 路由。
· 显式预检：发送 <code>/preview</code> 链接/文件 可先查看节点预览与微调后再开测。
· 高级测试在预览的「调整」或已完成的报告中，需后端支持。

<b>📋 任务与报告</b>
<code>/tasks</code>　最近任务、进度与报告；终态卡支持一键复测、换后端重测与换方案重测
原图未送达时点「获取报告」，无需复测。送达不确定时先核对聊天记录。

<b>⚙️ 偏好与设置</b>
<code>/settings</code>　默认测试方案、默认后端、报告样式、语言、用量与执行参数
<code>/start</code>　工作台主页 · <code>/help</code>　本帮助

<b>👥 群组用法</b>
<code>/test@机器人</code> 订阅　自动清理源消息并直接开测（同样支持 <code>/speed</code> <code>/uspeed</code> <code>/topo</code> <code>/re</code>）
<code>/subinfo@机器人</code> 订阅　查询订阅流量并自动清理原消息 · <code>/checkslave@机器人</code> 体检群内后端
<code>/invite@机器人</code> [open] [包含] [排除]　回复成员可定向邀请，open 供一人领取
不带订阅发起邀请，在私聊或工作台提交。请先核对额度和发图范围。
白名单控制使用资格。私密详情禁止自动群发，其他情况按群直出、额度和实例设置发图。
<code>@机器人</code> 订阅　同 /test@机器人；只发 <code>@机器人</code> 即发起隐私提交邀请

兼容命令：<code>/preview</code> <code>/preset</code> <code>/config</code> <code>/style</code> <code>/filter</code> <code>/params</code> <code>/rules</code> <code>/report</code> <code>/stop</code> <code>/cancel</code> <code>/whoami</code> <code>/link</code> <code>/invite</code>`

func helpText(l lang) string { return tr(l, helpZH) }

// testUsageText is the bare /test reply: the short form of the help section
// on starting a test.
func testUsageText(l lang) string {
	return hb(tr(l, "🚀 /test 直接开测")) + "\n" +
		tr(l, "用法：/test [#方案] 订阅链接 [包含] [排除]，或回复节点消息发送 /test [#方案] x [包含] [排除]") + "\n" +
		tr(l, "直接发送订阅链接也会立即开测；如需先核对节点与方案，请发送 /preview。")
}

const backendAddUsage = `用法 / Usage: /backend_add ID [名称] [local|remote] [地址] [目标…]
目标 targets: latency= download= upload= entry_echo= exit_echo= udp_echo= dns= ip_risk= speedtest= ssh=
修饰 modifiers: size=字节 header="Name: Value"（跟在 download/upload 后）
服务 service: service=URL（全部 all） · service.netflix=URL（单项 one）`
