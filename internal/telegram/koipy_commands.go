package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/model"
)

// shortcutPresetFor maps koipy scene shortcut commands to Shione built-in quick preset IDs.
func shortcutPresetFor(cmd string) string {
	switch strings.ToLower(strings.TrimPrefix(strings.TrimSpace(cmd), "/")) {
	case "speed":
		return "speed"
	case "uspeed":
		return "uspeed"
	case "topo":
		return "topology"
	default:
		return ""
	}
}

func shortcutUsageText(l lang, cmd string) string {
	switch strings.ToLower(strings.TrimPrefix(strings.TrimSpace(cmd), "/")) {
	case "speed":
		return hb(tr(l, "🚀 /speed 下载测速")) + "\n" +
			tr(l, "用法：/speed 订阅链接 [包含] [排除]，或回复节点消息发送 /speed x [包含] [排除]") + "\n" +
			tr(l, "支持 ?s=、?d=、?t=、?sort=、?mode=parallel|pipeline|serial 参数覆盖。")
	case "uspeed":
		return hb(tr(l, "⬆️ /uspeed 上传测速")) + "\n" +
			tr(l, "用法：/uspeed 订阅链接 [包含] [排除]，或回复节点消息发送 /uspeed x [包含] [排除]") + "\n" +
			tr(l, "需要所选后端已启用上传测速目标；支持 ?s=、?d=、?t=、?sort=、?mode=parallel|pipeline|serial 参数覆盖。")
	case "topo":
		return hb(tr(l, "🌐 /topo 拓扑分析")) + "\n" +
			tr(l, "用法：/topo 订阅链接 [包含] [排除]，或回复节点消息发送 /topo x [包含] [排除]") + "\n" +
			tr(l, "快速检测入口解析、出口地区与 DNS 地区；支持 ?s=、?t=、?mode=parallel|pipeline|serial 参数覆盖。")
	default:
		return testUsageText(l)
	}
}

func extractFirstHTTPURL(text string) string {
	for _, field := range strings.Fields(text) {
		if isSubscriptionURL(field) {
			return field
		}
	}
	return ""
}

func formatTrafficBytes(l lang, n int64) string {
	if n < 0 {
		return tr(l, "不限")
	}
	for _, unit := range []struct {
		size int64
		name string
	}{{1 << 40, "TiB"}, {1 << 30, "GiB"}, {1 << 20, "MiB"}, {1 << 10, "KiB"}} {
		if n >= unit.size {
			v := strconv.FormatFloat(float64(n)/float64(unit.size), 'f', 2, 64)
			return strings.TrimRight(strings.TrimRight(v, "0"), ".") + " " + unit.name
		}
	}
	return fmt.Sprintf("%d B", n)
}

func formatSubInfoCard(l lang, res control.SubInfoResponse, now time.Time) string {
	if !res.Available || res.SubscriptionInfo == nil {
		var block []string
		if res.Source != "" {
			block = append(block, fact(l, "来源", esc(res.Source)))
		}
		block = append(block, tr(l, "ℹ️ 该订阅未提供流量信息（未返回 Subscription-Userinfo 响应头）"))
		return hb(tr(l, "📊 订阅流量查询")) + "\n<blockquote>" + strings.Join(block, "\n") + "</blockquote>"
	}
	info := res.SubscriptionInfo
	used := info.Used()
	remaining := info.Remaining()

	var block []string
	if res.Source != "" {
		block = append(block, fact(l, "来源", esc(res.Source)))
	}
	if info.Total > 0 {
		pct := float64(used) * 100 / float64(info.Total)
		if pct < 0 {
			pct = 0
		}
		if pct > 100 {
			pct = 100
		}
		block = append(block, fmt.Sprintf("%s %.1f%%", progressBar(pct), pct))
		block = append(block, fact(l, "已用", fmt.Sprintf("%s / %s（↑ %s · ↓ %s）",
			formatTrafficBytes(l, used),
			formatTrafficBytes(l, info.Total),
			formatTrafficBytes(l, info.Upload),
			formatTrafficBytes(l, info.Download),
		)))
		block = append(block, fact(l, "剩余", formatTrafficBytes(l, remaining)))
	} else {
		block = append(block, fact(l, "已用", fmt.Sprintf("%s（↑ %s · ↓ %s）",
			formatTrafficBytes(l, used),
			formatTrafficBytes(l, info.Upload),
			formatTrafficBytes(l, info.Download),
		)))
		block = append(block, fact(l, "总量", tr(l, "未标明 / 不限")))
	}
	if info.Expire > 0 {
		exp := time.Unix(info.Expire, 0).Local()
		expStr := exp.Format("2006-01-02 15:04")
		if exp.Before(now) {
			block = append(block, fact(l, "到期", expStr+"（"+tr(l, "已到期")+"）"))
		} else if days := int(exp.Sub(now).Hours() / 24); days >= 1 {
			block = append(block, fact(l, "到期", trf(l, "%s（剩余 %d 天）", expStr, days)))
		} else {
			block = append(block, fact(l, "到期", trf(l, "%s（不足 1 天）", expStr)))
		}
	} else {
		block = append(block, fact(l, "到期", tr(l, "长期有效 / 未标明")))
	}
	return hb(tr(l, "📊 订阅流量概览")) + "\n<blockquote>" + strings.Join(block, "\n") + "</blockquote>"
}

func (b *Bot) handleSubInfoCommand(ctx context.Context, s *session, m *Message, args string) error {
	if ok, err := b.requireUser(ctx, s); !ok || err != nil {
		return err
	}
	l := s.lang
	rawURL := extractFirstHTTPURL(args)
	if rawURL == "" {
		_, replyText := replySource(m)
		rawURL = extractFirstHTTPURL(replyText)
	}
	if rawURL == "" {
		return b.card(ctx, s,
			hb(tr(l, "📊 订阅流量查询"))+"\n"+
				trf(l, "用法：%s，或回复含订阅链接的消息发送 %s。", hcode(tr(l, "/subinfo 订阅链接")), hcode("/subinfo")),
			navRow(homeChoice()),
		)
	}
	b.sendTyping(s.ChatID, s.ThreadID, "typing")
	res, err := b.ctrl.SubInfoScoped(ctx, s.Actor, s.GroupID, rawURL)
	if err != nil {
		var reqErr *control.RequestError
		if errors.As(err, &reqErr) && reqErr.Code == control.CodeInvalid {
			return b.card(ctx, s, tr(l, "❌ 无法查询订阅流量，请检查订阅链接是否有效且可访问。"), navRow(homeChoice()))
		}
		return b.sessionErrorCard(ctx, s, err)
	}
	return b.card(ctx, s, formatSubInfoCard(l, res, b.now()), navRow(homeChoice()))
}

func (b *Bot) handleGroupSubInfo(ctx context.Context, m *Message, actor, groupID, args string, l lang) error {
	argURL := extractFirstHTTPURL(args)
	_, replyText := replySource(m)
	replyURL := extractFirstHTTPURL(replyText)

	// Immediately queue sensitive source deletion before any network fetch so
	// subscription links never linger in group history, even on failure.
	if argURL != "" || looksImportable(args) {
		if err := b.queueSensitiveDelete(ctx, m.Chat.ID, m.MessageID, m.From.ID); err != nil {
			return err
		}
	} else {
		_ = b.queueGroupCommand(ctx, m.Chat.ID, m.MessageID, m.From.ID)
	}
	if m.ReplyTo != nil && (replyURL != "" || replyImportable(m)) {
		if err := b.queueSensitiveDelete(ctx, m.Chat.ID, m.ReplyTo.MessageID, sourceAuthor(m, m.ReplyTo.MessageID)); err != nil {
			return err
		}
	}

	rawURL := argURL
	if rawURL == "" {
		rawURL = replyURL
	}
	if rawURL == "" {
		cmd := "/subinfo"
		if name, err := b.botName(ctx); err == nil && name != "" {
			cmd += "@" + name
		}
		_, err := b.client.sendCard(ctx, m.Chat.ID, m.ThreadID,
			hb(tr(l, "📊 订阅流量查询"))+"\n"+
				trf(l, "用法：%s，或回复含订阅链接的消息发送 %s。", hcode(cmd+" "+tr(l, "订阅链接")), hcode(cmd)),
			nil,
		)
		return err
	}

	b.sendTyping(m.Chat.ID, m.ThreadID, "typing")
	res, err := b.ctrl.SubInfoScoped(ctx, actor, groupID, rawURL)
	if err != nil {
		var reqErr *control.RequestError
		text := tr(l, "❌ 无法查询订阅流量，请检查订阅链接是否有效且可访问。")
		if errors.As(err, &reqErr) && reqErr.Code != control.CodeInvalid {
			text = localizeControlError(l, reqErr)
		}
		_, sendErr := b.client.sendCard(ctx, m.Chat.ID, m.ThreadID, text, nil)
		return sendErr
	}
	_, err = b.client.sendCard(ctx, m.Chat.ID, m.ThreadID, formatSubInfoCard(l, res, b.now()), nil)
	return err
}

func parseCheckSlaveFilter(query, args string) (control.BackendCheckFilter, bool) {
	var f control.BackendCheckFilter
	probeNow := true
	seenSlave := false
	if strings.TrimSpace(query) != "" {
		for _, pair := range strings.Split(query, "&") {
			if strings.TrimSpace(pair) == "" {
				continue
			}
			key, value, _ := strings.Cut(pair, "=")
			key = strings.ToLower(strings.TrimSpace(key))
			if v, err := url.PathUnescape(value); err == nil {
				value = v
			}
			value = strings.TrimSpace(value)
			switch key {
			case "include", "inc":
				for _, tok := range parseList([]string{value}) {
					if !slices.Contains(f.Include, tok) {
						f.Include = append(f.Include, tok)
					}
				}
			case "exclude", "exc":
				for _, tok := range parseList([]string{value}) {
					if !slices.Contains(f.Exclude, tok) {
						f.Exclude = append(f.Exclude, tok)
					}
				}
			case "s", "slave", "slaves":
				tokens := parseList([]string{value})
				if len(tokens) == 1 && !seenSlave {
					f.Slave = tokens[0]
					seenSlave = true
				} else if len(tokens) > 0 {
					seenSlave = true
					if f.Slave != "" {
						if !slices.Contains(f.Include, f.Slave) {
							f.Include = append(f.Include, f.Slave)
						}
						f.Slave = ""
					}
					for _, tok := range tokens {
						if !slices.Contains(f.Include, tok) {
							f.Include = append(f.Include, tok)
						}
					}
				}
			case "probe", "fresh", "now":
				switch strings.ToLower(value) {
				case "0", "false", "no", "off":
					probeNow = false
				default:
					probeNow = true
				}
			}
		}
	}
	tokens := splitArgs(strings.TrimSpace(args))
	if len(tokens) > 0 && !emptyFilterToken(tokens[0]) {
		for _, tok := range parseList([]string{tokens[0]}) {
			if !slices.Contains(f.Include, tok) {
				f.Include = append(f.Include, tok)
			}
		}
	}
	if len(tokens) > 1 && !emptyFilterToken(tokens[1]) {
		for _, tok := range parseList([]string{tokens[1]}) {
			if !slices.Contains(f.Exclude, tok) {
				f.Exclude = append(f.Exclude, tok)
			}
		}
	}
	return f, probeNow
}

func encodeCheckSlaveFilter(f control.BackendCheckFilter) string {
	if f.Slave == "" && len(f.Include) == 0 && len(f.Exclude) == 0 {
		return ""
	}
	raw, err := json.Marshal(f)
	if err != nil {
		return ""
	}
	return string(raw)
}

func decodeCheckSlaveFilter(raw string) control.BackendCheckFilter {
	var f control.BackendCheckFilter
	if strings.TrimSpace(raw) == "" {
		return f
	}
	_ = json.Unmarshal([]byte(raw), &f)
	return f
}

func backendKindLabel(l lang, kind model.BackendKind) string {
	switch kind {
	case model.BackendLocal:
		return tr(l, "本机")
	case model.BackendRemote:
		return tr(l, "远程")
	case model.BackendAgent:
		return "Agent"
	case model.BackendMiaoSpeed:
		return "MiaoSpeed"
	default:
		return string(kind)
	}
}

func formatCheckBackendsCard(l lang, res control.BackendCheckResult, groupSpace bool) string {
	title := tr(l, "🩺 后端健康体检")
	if groupSpace {
		title = tr(l, "🩺 后端健康体检 · 群空间")
	}
	summaryLine := trf(l, "共 %d 个 · 🟢 在线 %d · 🟡 受限 %d · 🔴 离线 %d", res.Total, res.Online, res.Degraded, res.Offline)
	if len(res.Backends) == 0 {
		return hb(title) + "\n" + summaryLine + "\n" + tr(l, "未匹配到当前空间可见的执行后端。")
	}
	limit := min(len(res.Backends), 20)
	lines := make([]string, 0, limit+1)
	for _, bk := range res.Backends[:limit] {
		name := bk.Name
		if name == "" {
			name = bk.ID
		}
		parts := []string{
			backendDot(bk.State) + " " + esc(name),
			esc(backendKindLabel(l, bk.Kind)),
			backendStateName(l, bk.State),
		}
		if bk.LatencyMS > 0 {
			parts = append(parts, fmt.Sprintf("%dms", bk.LatencyMS))
		}
		if bk.Version != "" {
			parts = append(parts, esc(bk.Version))
		}
		line := strings.Join(parts, " · ")
		if bk.State != model.BackendOnline && bk.Error != "" {
			line += "（" + esc(truncateRunes(friendlyFailure(l, bk.Error), 40)) + "）"
		}
		lines = append(lines, line)
	}
	if len(res.Backends) > limit {
		lines = append(lines, trf(l, "… 另有 %d 个后端未展开", len(res.Backends)-limit))
	}
	return hb(title) + "\n" + summaryLine + "\n<blockquote>" + strings.Join(lines, "\n") + "</blockquote>"
}

func (b *Bot) handleCheckSlaveCommand(ctx context.Context, s *session, query, args string) error {
	if ok, err := b.requireUser(ctx, s); !ok || err != nil {
		return err
	}
	filter, probeNow := parseCheckSlaveFilter(query, args)
	b.sendTyping(s.ChatID, s.ThreadID, "typing")
	res, err := b.ctrl.CheckBackends(ctx, s.Actor, s.GroupID, filter, probeNow)
	if err != nil {
		return b.sessionErrorCard(ctx, s, err)
	}
	return b.card(ctx, s, formatCheckBackendsCard(s.lang, res, s.GroupID != ""),
		[]choice{{lblRefresh, "checkslave-refresh", encodeCheckSlaveFilter(filter)}},
		navRow(homeChoice()),
	)
}

func (b *Bot) handleCheckSlaveRefresh(ctx context.Context, s *session, encoded string) error {
	filter := decodeCheckSlaveFilter(encoded)
	res, err := b.ctrl.CheckBackends(ctx, s.Actor, s.GroupID, filter, true)
	if err != nil {
		return b.sessionErrorCard(ctx, s, err)
	}
	return b.card(ctx, s, formatCheckBackendsCard(s.lang, res, s.GroupID != ""),
		[]choice{{lblRefresh, "checkslave-refresh", encoded}},
		navRow(homeChoice()),
	)
}

func (b *Bot) handleGroupCheckSlave(ctx context.Context, m *Message, actor, groupID, query, args string, l lang) error {
	filter, probeNow := parseCheckSlaveFilter(query, args)
	b.sendTyping(m.Chat.ID, m.ThreadID, "typing")
	res, err := b.ctrl.CheckBackends(ctx, actor, groupID, filter, probeNow)
	if err != nil {
		var reqErr *control.RequestError
		text := tr(l, toastRetryLater)
		if errors.As(err, &reqErr) {
			text = localizeControlError(l, reqErr)
		}
		_, sendErr := b.client.sendCard(ctx, m.Chat.ID, m.ThreadID, text, nil)
		return sendErr
	}
	s := &session{Actor: actor, TGID: m.From.ID, ChatID: m.Chat.ID, ThreadID: m.ThreadID, GroupID: groupID, Key: "group", lang: l}
	keys, err := b.keys(ctx, s, [][]choice{{{lblRefresh, "group-checkslave-refresh", encodeCheckSlaveFilter(filter)}}})
	if err != nil {
		return err
	}
	_, err = b.client.sendCard(ctx, m.Chat.ID, m.ThreadID, formatCheckBackendsCard(l, res, true), keys)
	return err
}

func (b *Bot) handleGroupCheckSlaveRefresh(ctx context.Context, q *CallbackQuery, a actionRecord, actor string, l lang) error {
	groupID := strconv.FormatInt(a.Chat, 10)
	ctx = b.withMembershipLookup(ctx, groupID, strconv.FormatInt(q.From.ID, 10))
	if _, err := b.ctrl.RequireGroup(ctx, actor, groupID, false); err != nil {
		return b.answer(ctx, q.ID, tr(l, toastGroupChanged))
	}
	filter := decodeCheckSlaveFilter(a.Value)
	res, err := b.ctrl.CheckBackends(ctx, actor, groupID, filter, true)
	if err != nil {
		return b.answer(ctx, q.ID, tr(l, "❌ 暂时无法刷新"))
	}
	s := &session{Actor: actor, TGID: a.TGID, ChatID: a.Chat, ThreadID: a.Thread, GroupID: groupID, Key: "group", lang: l}
	keys, err := b.keys(ctx, s, [][]choice{{{lblRefresh, "group-checkslave-refresh", a.Value}}})
	if err != nil {
		return err
	}
	if err := b.edit(ctx, a.Chat, q.Message.MessageID, formatCheckBackendsCard(l, res, true), keys); err != nil {
		return err
	}
	return b.answer(ctx, q.ID, tr(l, "🔄 已刷新"))
}

// parseRetestArgs parses /re[?query] [#preset] [include] [exclude].
func parseRetestArgs(l lang, query, args string) (testLaunch, error) {
	ov, notes, err := parseTestQuery(l, query)
	if err != nil {
		return testLaunch{}, err
	}
	preset, rest := parsePresetAndInput(args)
	if preset == "" {
		preset = ov.QueryRule
	}
	ov.QueryRule = ""
	positional := splitArgs(rest)
	if len(positional) > 2 {
		notes = append(notes, trf(l, "ℹ️ 已忽略多余参数：%s", esc(strings.Join(positional[2:], " "))))
		positional = positional[:2]
	}
	if len(positional) > 0 && !emptyFilterToken(positional[0]) {
		ov.Include = positional[0]
	}
	if len(positional) > 1 && !emptyFilterToken(positional[1]) {
		ov.Exclude = positional[1]
	}
	if ov.Include, err = koipyRegex(l, ov.Include); err != nil {
		return testLaunch{}, err
	}
	if ov.Exclude, err = koipyRegex(l, ov.Exclude); err != nil {
		return testLaunch{}, err
	}
	return testLaunch{Preset: preset, Overrides: ov, Notes: notes}, nil
}

func (b *Bot) applyRetestOverridesToDraft(ctx context.Context, actor, groupID string, base control.Preview, launch testLaunch, l lang) (control.Preview, []string, error) {
	if launch.Preset == "" && launch.Overrides.empty() {
		return base, launch.Notes, nil
	}
	cat, err := b.ctrl.LightCatalog(ctx, actor, groupID, nil)
	if err != nil {
		return control.Preview{}, nil, err
	}
	p := base.Params
	req := control.SubmitRequest{
		GroupID:      groupID,
		Filter:       base.Filter,
		Items:        slices.Clone(base.Selection.Selected),
		Backends:     slices.Clone(base.SelectedBackends),
		Params:       &p,
		PerNodeLimit: base.PerNodeLimit,
	}
	var resolvedQuickID string
	if launch.Preset != "" {
		resolved := resolvePresetToken(cat, launch.Preset)
		if !resolved.Found {
			return control.Preview{}, nil, errors.New(trf(l, "❓ 未找到方案：%s · 发送 /preset 查看可用方案", launch.Preset))
		}
		if resolved.Kind == "quick" {
			resolvedQuickID = resolved.Quick.ID
			req.Items = slices.Clone(resolved.Quick.Items)
			if resolved.Quick.SortBy != "" {
				req.Params.SortBy = resolved.Quick.SortBy
			}
		} else {
			r := resolved.Rule
			req.RuleID = r.ID
			req.Filter = r.Filter
			req.Items = slices.Clone(r.Items)
			if len(r.Backends) > 0 {
				req.Backends = slices.Clone(r.Backends)
			}
			rp := r.Params
			if rp.SortBy == "" {
				rp.SortBy = r.SortBy
			}
			req.Params = &rp
			req.PerNodeLimit = r.PerNodeLimit
		}
	}
	ovNotes, err := applyTestOverrides(l, cat, &req, launch.Overrides)
	if err != nil {
		return control.Preview{}, nil, err
	}
	// When a rule was selected by #rule and no ?s= override was given, applyTestOverrides
	// clears req.Backends for direct Submit; Preview has no rule expansion so keep rule backends.
	if req.RuleID != "" && len(req.Backends) == 0 {
		if rb := ruleBackends(cat, req.RuleID); len(rb) > 0 {
			req.Backends = rb
		} else {
			req.Backends = slices.Clone(base.SelectedBackends)
		}
	}
	if resolvedQuickID != "" && len(req.Backends) > 0 {
		if scopedCat, cErr := b.ctrl.LightCatalog(ctx, actor, groupID, req.Backends); cErr == nil {
			if sr := resolvePresetToken(scopedCat, resolvedQuickID); sr.Found && sr.Kind == "quick" {
				req.Items = slices.Clone(sr.Quick.Items)
			}
		}
	}
	if resolvedQuickID == "uspeed" && len(req.Items) == 0 {
		return control.Preview{}, nil, exclusivePresetUnavailableError("uspeed")
	}
	if resolvedQuickID == "topology" && len(req.Items) == 0 {
		return control.Preview{}, nil, exclusivePresetUnavailableError("topology")
	}
	updated, err := b.ctrl.Preview(ctx, actor, control.PreviewRequest{
		DraftID:       base.DraftID,
		Revision:      base.Revision,
		GroupID:       groupID,
		Input:         control.InputRequest{},
		Filter:        req.Filter,
		Items:         req.Items,
		RequiredItems: requiredItemsForPreset(resolvedQuickID, req.Items),
		Backends:      req.Backends,
		Params:        req.Params,
		PerNodeLimit:  req.PerNodeLimit,
	})
	if err != nil {
		return control.Preview{}, nil, err
	}
	notes := append(append([]string(nil), launch.Notes...), ovNotes...)
	return updated, notes, nil
}

func (b *Bot) handleQuickRetestCommand(ctx context.Context, s *session, query, args string) error {
	if ok, err := b.requireUser(ctx, s); !ok || err != nil {
		return err
	}
	l := s.lang
	launch, err := parseRetestArgs(l, query, args)
	if err != nil {
		return b.reply(ctx, s.ChatID, esc(err.Error()))
	}
	taskID := s.TaskID
	if taskID == "" {
		if tasks, listErr := b.ctrl.ScopedTasks(ctx, s.Actor, s.GroupID); listErr == nil && len(tasks) > 0 {
			taskID = tasks[0].TaskID
		}
	}
	if taskID == "" {
		return b.card(ctx, s, tr(l, "📭 暂无可复测的历史任务，请先发送订阅或配置文件发起一次测试。"), navRow(homeChoice()))
	}
	status, err := b.ctrl.Status(ctx, s.Actor, taskID)
	if err != nil {
		if control.IsCode(err, control.CodeNotFound) {
			return b.card(ctx, s, tr(l, "⌛ 上一次任务已过期或已清理，无法复测，请重新发送订阅链接。"), navRow(homeChoice()))
		}
		return b.retestErrorCard(ctx, s, taskID, "", err)
	}
	if status.Ephemeral {
		return b.card(ctx, s, tr(l, "🔒 上一次任务启用了零存留模式，未保留原始订阅，无法复测，请重新发送订阅链接。"), navRow(homeChoice()))
	}
	b.sendTyping(s.ChatID, s.ThreadID, "typing")
	launchID, err := b.reuseOrigin(ctx, s, status.GroupID, taskID)
	if err != nil {
		return b.retestErrorCard(ctx, s, taskID, status.GroupID, err)
	}
	p, err := b.ctrl.RetestPreview(ctx, s.Actor, taskID, launchID)
	if err != nil {
		_, _ = b.db.ExecContext(ctx, "DELETE FROM tg_launches WHERE id=? AND task=''", launchID)
		return b.retestErrorCard(ctx, s, taskID, status.GroupID, err)
	}
	if b.rejectImplicitDiagnostic(ctx, s.Actor, p) {
		return b.card(ctx, s, tr(l, diagRetest), []choice{{lblBack, "status", taskID}})
	}
	updated, notes, err := b.applyRetestOverridesToDraft(ctx, s.Actor, status.GroupID, p, launch, l)
	if err != nil {
		_ = b.ctrl.DiscardDraft(ctx, s.Actor, p.DraftID)
		_, _ = b.db.ExecContext(ctx, "DELETE FROM tg_launches WHERE id=? AND task=''", launchID)
		var reqErr *control.RequestError
		if errors.As(err, &reqErr) {
			return b.sessionErrorCard(ctx, s, err)
		}
		return b.reply(ctx, s.ChatID, esc(err.Error()))
	}
	s.Launch = launchID
	s.Key = launchID
	s.ConfirmMode = false
	p = updated
	s.restorePreview(p)
	s.Input = &control.InputRequest{}
	s.notes = notes

	allOffline := allBackendsOffline(p.Backends)
	hasSelectedOffline := len(selectedBackendsOfflineNames(p.Backends, p.SelectedBackends)) > 0
	quotaBlocked, _ := previewQuotaStatus(p)
	if p.Filtered > 0 && len(p.Selection.Selected) > 0 && len(p.Unavailable) == 0 &&
		len(p.Restrictions) == 0 && !allOffline && !hasSelectedOffline && !quotaBlocked && len(p.SelectedBackends) > 0 {
		s.confirmCard = s.editCard
		return b.confirm(ctx, s, p.DraftID, p.Revision)
	}
	s.ConfirmMode = true
	return b.confirmReadyCard(ctx, s, p, "")
}

func (b *Bot) lastGroupUserTask(ctx context.Context, m *Message, actor, groupID string) string {
	// If replying directly to one of our bot's task cards in this group, prefer
	// that card's task when owned by the caller.
	if m.ReplyTo != nil && m.ReplyTo.MessageID > 0 {
		var taskID string
		if b.db.QueryRowContext(ctx,
			"SELECT task FROM tg_delivery WHERE chat=? AND card=? AND tgid=? LIMIT 1",
			m.Chat.ID, m.ReplyTo.MessageID, m.From.ID,
		).Scan(&taskID) == nil && taskID != "" {
			return taskID
		}
	}
	var taskID string
	if b.db.QueryRowContext(ctx,
		"SELECT task FROM tg_launches WHERE chat=? AND tgid=? AND task<>'' AND task<>'discarded' ORDER BY rowid DESC LIMIT 1",
		m.Chat.ID, m.From.ID,
	).Scan(&taskID) == nil && taskID != "" {
		return taskID
	}
	if tasks, err := b.ctrl.ScopedTasks(ctx, actor, groupID); err == nil {
		for _, t := range tasks {
			if t.ActorID == actor {
				return t.TaskID
			}
		}
	}
	return ""
}

func (b *Bot) handleGroupQuickRetest(ctx context.Context, m *Message, actor, groupID, query, args string, l lang) error {
	say := func(text string) error {
		_, err := b.client.sendCard(ctx, m.Chat.ID, m.ThreadID, text, nil)
		return err
	}
	retestLaunch, err := parseRetestArgs(l, query, args)
	if err != nil {
		return say(esc(err.Error()))
	}
	taskID := b.lastGroupUserTask(ctx, m, actor, groupID)
	if taskID == "" {
		return say(tr(l, "📭 你在本群暂无可复测的历史任务，请先使用 /test 发起一次测试。"))
	}
	status, err := b.ctrl.Status(ctx, actor, taskID)
	if err != nil {
		if control.IsCode(err, control.CodeNotFound) {
			return say(tr(l, "⌛ 上一次任务已过期或已清理，无法复测，请重新发起测试。"))
		}
		var reqErr *control.RequestError
		if errors.As(err, &reqErr) {
			return say(localizeControlError(l, reqErr))
		}
		return say(tr(l, toastRetryLater))
	}
	if status.Ephemeral {
		return say(tr(l, "🔒 上一次任务启用了零存留模式，未保留原始订阅，无法复测。"))
	}

	retestGroupID := groupID
	retestKind := "group"
	if status.GroupID == "" {
		retestGroupID = ""
		retestKind = "group_personal"
	}
	newLaunch := launch{ID: nonce(), Actor: actor, TGID: m.From.ID, Chat: m.Chat.ID, Thread: m.ThreadID, GroupID: retestGroupID}
	if err := b.createLaunch(ctx, newLaunch); err != nil {
		return say(tr(l, "❌ 暂时无法发起复测"))
	}
	b.sendTyping(m.Chat.ID, m.ThreadID, "typing")
	p, err := b.ctrl.RetestPreview(ctx, actor, taskID, newLaunch.ID)
	if err != nil {
		_, _ = b.db.ExecContext(ctx, "DELETE FROM tg_launches WHERE id=? AND task=''", newLaunch.ID)
		var reqErr *control.RequestError
		if errors.As(err, &reqErr) {
			return say(localizeControlError(l, reqErr))
		}
		return say(tr(l, "❌ 无法复用原任务配置"))
	}
	if b.rejectImplicitDiagnostic(ctx, actor, p) {
		return say(tr(l, diagRetest))
	}
	updated, notes, err := b.applyRetestOverridesToDraft(ctx, actor, retestGroupID, p, retestLaunch, l)
	if err != nil {
		var reqErr *control.RequestError
		if errors.As(err, &reqErr) && reqErr.Code == control.CodeItemDisabled {
			name, nameErr := b.botName(ctx)
			var keys keyboard
			if nameErr == nil {
				keys = keyboard{{{Text: tr(l, lblDMAdjust), URL: "https://t.me/" + name + "?start=launch_" + newLaunch.ID, Style: "primary"}}}
				if b.cfg.MiniAppName != "" {
					keys = append(keys, []button{{Text: tr(l, lblAppContinue), URL: miniAppURL(name, b.cfg.MiniAppName, "launch_"+newLaunch.ID)}})
				}
			}
			lines := []string{hb(tr(l, "⚠️ 复测未能直接启动，请在私聊调整")), localizeControlError(l, reqErr)}
			_, sendErr := b.client.replyCard(ctx, m.Chat.ID, m.ThreadID, strings.Join(lines, "\n"), keys, m.MessageID)
			return sendErr
		}
		_ = b.ctrl.DiscardDraft(ctx, actor, p.DraftID)
		_, _ = b.db.ExecContext(ctx, "DELETE FROM tg_launches WHERE id=? AND task=''", newLaunch.ID)
		if errors.As(err, &reqErr) {
			return say(localizeControlError(l, reqErr))
		}
		return say(esc(err.Error()))
	}
	p = updated
	if p.Filtered == 0 {
		_ = b.ctrl.DiscardDraft(ctx, actor, p.DraftID)
		_, _ = b.db.ExecContext(ctx, "DELETE FROM tg_launches WHERE id=? AND task=''", newLaunch.ID)
		return say(formatInputFailure(l, p, nil))
	}

	st, subErr := b.ctrl.Submit(ctx, actor, control.SubmitRequest{DraftID: p.DraftID, Revision: p.Revision})
	if subErr == nil {
		if retestKind == "group_personal" && !b.hasGroupPersonalDelivery(ctx, st.TaskID) {
			_ = b.setCardNotes(ctx, delivery{Task: st.TaskID, Chat: m.From.ID, Kind: "private"}, notes)
			cardSess := &session{Actor: actor, TGID: m.From.ID, ChatID: m.From.ID, Key: "personal", lang: b.langOf(ctx, m.From.ID), TaskID: st.TaskID, notes: notes}
			_ = b.bindPrivateProgressCard(ctx, cardSess, st)
			var keys keyboard
			if name, nameErr := b.botName(ctx); nameErr == nil {
				keys = keyboard{{{Text: tr(l, lblDMOpen), URL: "https://t.me/" + name}}}
			}
			_, sendErr := b.client.sendCard(ctx, m.Chat.ID, m.ThreadID, withNotes(hb(tr(l, "✅ 已用个人额度发起复测"))+"\n"+tr(l, "进度与报告在私聊查看"), notes), keys)
			return sendErr
		}
		d := delivery{Task: st.TaskID, Actor: actor, TG: m.From.ID, Chat: m.Chat.ID, Thread: m.ThreadID, Kind: retestKind}
		_ = b.setCardNotes(ctx, d, notes)
		if summary, sumErr := b.ctrl.Summary(ctx, actor, st.TaskID); sumErr == nil {
			body := withNotes(d.groupProgress(l, summary, st.QueuePosition, st.QueueLength, b.now()), notes)
			keys, keyErr := b.groupTaskKeys(ctx, d, summary.State.Terminal())
			if keyErr == nil {
				unlock := b.lockCard(d)
				if msg, sendErr := b.client.sendCard(ctx, m.Chat.ID, m.ThreadID, body, keys); sendErr == nil {
					_ = b.setCard(ctx, d, msg.MessageID, body)
				}
				unlock()
			}
		}
		return nil
	}

	name, nameErr := b.botName(ctx)
	var keys keyboard
	if nameErr == nil {
		keys = keyboard{{{Text: tr(l, lblDMAdjust), URL: "https://t.me/" + name + "?start=launch_" + newLaunch.ID, Style: "primary"}}}
		if b.cfg.MiniAppName != "" {
			keys = append(keys, []button{{Text: tr(l, lblAppContinue), URL: miniAppURL(name, b.cfg.MiniAppName, "launch_"+newLaunch.ID)}})
		}
	}
	lines := []string{hb(tr(l, "⚠️ 复测未能直接启动，请在私聊调整"))}
	if hint := b.directBlockHint(l, subErr); hint != "" {
		lines = append(lines, hint)
	}
	_, err = b.client.replyCard(ctx, m.Chat.ID, m.ThreadID, strings.Join(lines, "\n"), keys, m.MessageID)
	return err
}

func rateLimitedText(l lang, reqErr *control.RequestError) string {
	if rl, ok := reqErr.Details.(control.RateLimitExceeded); ok {
		sec := max(1, rl.RetryAfterSeconds)
		if rl.Scope == "group" {
			return trf(l, "🚦 本群提交过于频繁，请 %d 秒后再试", sec)
		}
		return trf(l, "🚦 提交过于频繁，请 %d 秒后再试", sec)
	}
	return tr(l, "🚦 提交过于频繁，请稍后再试")
}
