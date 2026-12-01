package telegram

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
)

// Presentation rules for every Telegram card:
//   - plain text, no parse mode;
//   - one header line carrying a single emoji marker;
//   - "key　value" fact lines (full-width space keeps Chinese values aligned);
//   - at most one emoji per line and per button;
//   - only warnings that change what the user can do.
//
// Colour semantics are shared by all cards: 🟢/🟡/🔴 backend health,
// ✅/⚠️/❌/⏹ task outcome, and one colour dot per item category.

func fact(l lang, key, value string) string {
	if l == langEN {
		return tr(l, key) + ": " + value
	}
	return key + "　" + value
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

type category struct{ id, dot, name string }

var categories = []category{
	{engine.CategoryConnectivity, "🔵", "连通性"},
	{engine.CategoryBandwidth, "🩵", "带宽"},
	{engine.CategoryTopology, "🟣", "拓扑"},
	{engine.CategoryService, "🟠", "服务"},
	{engine.CategoryScript, "🟤", "脚本"},
	{"", "⚪", "其他"},
}

func categoryOf(item model.TestItem) category {
	for _, c := range categories[:len(categories)-1] {
		if c.id == item.Category {
			return c
		}
	}
	return categories[len(categories)-1]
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

func filterSummary(l lang, filter model.Filter) string {
	var parts []string
	if len(filter.Include) > 0 {
		parts = append(parts, trf(l, "包含 %s", listJoin(l, filter.Include)))
	}
	if len(filter.Exclude) > 0 {
		parts = append(parts, trf(l, "排除 %s", listJoin(l, filter.Exclude)))
	}
	return strings.Join(parts, " · ")
}

// formatPreview renders the draft card body.
func formatPreview(l lang, p control.Preview) string {
	lines := []string{trf(l, "📦 测试预览 · %s", quotaLabel(l, p.GroupID))}
	nodes := trf(l, "%d 个", p.Filtered)
	if p.Recognized != p.Filtered || p.Valid != p.Filtered {
		nodes += trf(l, "（识别 %d · 有效 %d）", p.Recognized, p.Valid)
	}
	lines = append(lines, fact(l, "节点", nodes), fact(l, "来源", inputKindLabel(l, p.Input.Kind)))
	if f := filterSummary(l, p.Filter); f != "" {
		lines = append(lines, fact(l, "筛选", f))
	}
	var labels []string
	for _, id := range p.Selection.Selected {
		if item, ok := p.Selection.Item(id); ok {
			labels = append(labels, itemLabel(l, item))
		}
	}
	if len(labels) == 0 {
		lines = append(lines, fact(l, "检测", tr(l, "未选择")))
	} else {
		lines = append(lines, fact(l, "检测", trf(l, "%d 项：%s", len(labels), listPreview(l, labels, 3))))
	}
	if len(p.Backends) > 0 {
		names := make([]string, 0, len(p.Backends))
		for _, backend := range p.Backends {
			names = append(names, backend.Name+trf(l, "（%s）", backendStateName(l, backend.State)))
		}
		lines = append(lines, fact(l, "后端", listJoin(l, names)))
	}
	est, left := p.Estimate, p.Usage.Remaining
	limited := left.Tasks >= 0 || left.DownloadBytes >= 0 || left.UploadBytes >= 0
	if est.DownloadBytes > 0 || est.UploadBytes > 0 {
		traffic := "↓ " + formatBudgetBytes(l, est.DownloadBytes) + " ↑ " + formatBudgetBytes(l, est.UploadBytes)
		if !limited {
			traffic += tr(l, " · 剩余不限")
		}
		lines = append(lines, fact(l, "流量", traffic))
	}
	if limited {
		lines = append(lines, fact(l, "额度", trf(l, "剩余 %s · ↓ %s ↑ %s", quotaText(l, left.Tasks), formatBudgetBytes(l, left.DownloadBytes), formatBudgetBytes(l, left.UploadBytes))))
	}
	for i, failure := range p.Failures {
		if i == 3 {
			break
		}
		lines = append(lines, "❌ "+truncateRunes(failure.Message, 80))
	}
	if n := len(p.Invalid); n > 0 {
		first := p.Invalid[0]
		where := fmt.Sprintf("#%d", first.Index)
		if first.Line > 0 {
			where = trf(l, "第 %d 行", first.Line)
		}
		lines = append(lines, truncateRunes(trf(l, "⚠️ 无效 %d 条：%s %s", n, where, first.Message), 80))
	}
	for i, warning := range p.Warnings {
		if i == 3 {
			break
		}
		lines = append(lines, "⚠️ "+truncateRunes(warning, 80))
	}
	var unavailable []string
	for _, id := range p.Unavailable {
		if item, ok := p.Selection.Item(id); ok {
			unavailable = append(unavailable, itemLabel(l, item))
		}
	}
	switch n := len(unavailable); {
	case n > 4:
		lines = append(lines, trf(l, "⚠️ 不可用 %d 项：%s", n, listPreview(l, unavailable, 3)))
	case n > 0:
		lines = append(lines, trf(l, "⚠️ 不可用：%s", listJoin(l, unavailable)))
	}
	if len(p.Restrictions) > 0 {
		lines = append(lines, "⛔ "+strings.Join(p.Restrictions, "；"))
	}
	return strings.Join(lines, "\n")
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
		include = listJoin(l, filter.Include)
	}
	if len(filter.Exclude) > 0 {
		exclude = listJoin(l, filter.Exclude)
	}
	return tr(l, "🔍 筛选") + "\n" + fact(l, "包含", include) + "\n" + fact(l, "排除", exclude)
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

// formatItems is the typed /items listing; numbers address Offered.
func formatItems(l lang, sess *session) string {
	_, selected, available, _ := itemCounts(l, sess)
	lines := []string{trf(l, "☑️ 检测项 · 已选 %d/%d", selected, available)}
	for _, c := range categories {
		header := false
		for i, item := range sess.Offered {
			if categoryOf(item).id != c.id {
				continue
			}
			if !header {
				lines = append(lines, c.dot+" "+tr(l, c.name))
				header = true
			}
			mark := "⬜"
			switch {
			case !item.Enabled:
				mark = "⛔"
			case itemSelected(sess, item):
				mark = "✅"
			}
			line := fmt.Sprintf("%d. %s %s", i+1, mark, itemLabel(l, item))
			if !item.Enabled {
				line += tr(l, " · 不可用")
			}
			lines = append(lines, line)
		}
	}
	lines = append(lines, tr(l, "用 /items 1,3 选择 · /items all 全选"))
	return strings.Join(lines, "\n")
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

func formatBackends(l lang, list []control.BackendView) string {
	if len(list) == 0 {
		return tr(l, "🖥 尚未注册后端")
	}
	lines := []string{tr(l, "🖥 后端")}
	for i, backend := range list {
		lines = append(lines, fmt.Sprintf("%d. %s %s · %s", i+1, backendDot(backend.State), backend.Name, backendStateName(l, backend.State)))
	}
	lines = append(lines, tr(l, "用 /backends 1,2 选择"))
	return strings.Join(lines, "\n")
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
	p := status.Progress
	terminal := status.State.Terminal()
	pct := p.Percent()
	if p.Total == 0 && !terminal {
		pct = 0
	}
	head := stateBadge(l, status.State)
	lines := []string{head}
	if !terminal {
		lines[0] = fmt.Sprintf("%s · %.0f%%", head, pct)
		lines = append(lines, progressBar(pct))
	}
	var facts []string
	if p.NodesTotal > 0 {
		facts = append(facts, trf(l, "节点 %d/%d", p.NodesDone, p.NodesTotal))
	}
	if p.Total > 0 {
		facts = append(facts, trf(l, "项目 %d/%d", p.Done+p.Failed+p.Skipped, p.Total))
	}
	if d := elapsed(status, now); d != "" {
		facts = append(facts, trf(l, "用时 %s", d))
	}
	switch {
	case len(facts) > 0:
		lines = append(lines, strings.Join(facts, " · "))
	case !terminal:
		lines = append(lines, tr(l, "等待后端开始"))
	}
	if name := statusLocations(l, status); name != "" {
		lines = append(lines, fact(l, "后端", name))
	}
	if p.Failed > 0 || p.Skipped > 0 {
		lines = append(lines, fact(l, "异常", trf(l, "失败 %d · 跳过 %d", p.Failed, p.Skipped)))
	}
	if status.Failure != nil && status.Failure.Message != "" {
		lines = append(lines, fact(l, "原因", truncateRunes(status.Failure.Message, 120)))
	}
	return strings.Join(lines, "\n")
}

// formatStatus is the task detail card opened from the task list or /status.
func formatStatus(l lang, status model.TaskStatus) string {
	p := status.Progress
	title := status.Title
	if title == "" {
		title = tr(l, "节点测试")
	}
	lines := []string{stateBadge(l, status.State) + " · " + title}
	when := status.CreatedAt.Local().Format("01/02 15:04")
	if d := elapsed(status, time.Now()); d != "" && status.State.Terminal() {
		when += " · " + trf(l, "用时 %s", d)
	}
	lines = append(lines, fact(l, "时间", when))
	if p.Total == 0 && !status.State.Terminal() {
		lines = append(lines, fact(l, "进度", tr(l, "等待执行")))
	} else {
		lines = append(lines, fact(l, "进度", fmt.Sprintf("%s %.0f%%", progressBar(p.Percent()), p.Percent())))
		counts := fmt.Sprintf("%d/%d", p.Done+p.Failed+p.Skipped, p.Total)
		if p.NodesTotal > 0 {
			counts += " · " + trf(l, "节点 %d/%d", p.NodesDone, p.NodesTotal)
		}
		lines = append(lines, fact(l, "项目", counts))
	}
	if name := statusLocations(l, status); name != "" {
		lines = append(lines, fact(l, "后端", name))
	}
	if len(status.ItemLabels) > 0 {
		labels := make([]string, len(status.ItemLabels))
		for i, label := range status.ItemLabels {
			labels[i] = tr(l, label)
		}
		lines = append(lines, fact(l, "检测", listPreview(l, labels, 4)))
	}
	if p.Failed > 0 || p.Skipped > 0 {
		lines = append(lines, fact(l, "异常", trf(l, "失败 %d · 跳过 %d", p.Failed, p.Skipped)))
	}
	if status.Failure != nil {
		reason := status.Failure.Message
		if reason == "" {
			reason = status.Failure.Code
		}
		lines = append(lines, fact(l, "原因", truncateRunes(reason, 120)))
	}
	return strings.Join(lines, "\n")
}

func formatParams(l lang, params control.Params) string {
	n := params.Normalized()
	return tr(l, "⚙️ 参数") + "\n" +
		fact(l, "测速", trf(l, "延迟样本 %d · 下载 %ds · 上传 %ds", n.LatencySamples, n.DownloadSeconds, n.UploadSeconds)) + "\n" +
		fact(l, "超时", trf(l, "总 %ds · 单项 %ds · 脚本 %ds", n.TimeoutSeconds, n.SingleTimeoutSeconds, n.ScriptTimeoutSeconds))
}

const helpZH = `🌊 汐音 · 命令
发送订阅、节点链接或配置文件即可开始。

/test　导入节点（可回复消息）
/tasks　我的任务
/report　获取报告
/rules　常用规则
/invite　邀请他人提交
/stop　中止任务
/cancel　清除草稿
/start　主页

群内：/test@机器人 发起 · 回复成员 /invite 邀请`

func helpText(l lang) string { return tr(l, helpZH) }

const backendAddUsage = `用法 / Usage: /backend_add ID [名称] [local|remote] [地址] [目标…]
目标 targets: latency= download= upload= entry_echo= exit_echo= udp_echo= dns= ip_risk= speedtest= ssh=
修饰 modifiers: size=字节 header="Name: Value"（跟在 download/upload 后）
服务 service: service=URL（全部 all） · service.netflix=URL（单项 one）`
