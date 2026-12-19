package telegram

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
)

// parsePresetAndInput splits an optional leading "#<preset>" token from
// command arguments. Input without a leading "#" is returned unchanged.
func parsePresetAndInput(args string) (preset, rest string) {
	trimmed := strings.TrimSpace(args)
	if !strings.HasPrefix(trimmed, "#") {
		return "", trimmed
	}
	idx := strings.IndexAny(trimmed, " \t\r\n")
	if idx < 0 {
		return strings.TrimPrefix(trimmed, "#"), ""
	}
	return strings.TrimPrefix(trimmed[:idx], "#"), strings.TrimSpace(trimmed[idx+1:])
}

// updateUserPrefs reads, mutates, and persists the canonical account's shared
// preferences. If a stale DefaultRuleID was deleted, it clears it and retries.
func (b *Bot) updateUserPrefs(ctx context.Context, actor string, mutate func(*control.UserPreferences)) error {
	prefs, err := b.ctrl.GetUserPreferences(ctx, actor)
	if err != nil {
		return err
	}
	mutate(&prefs)
	if _, err := b.ctrl.SaveUserPreferences(ctx, actor, prefs); err != nil {
		if control.IsCode(err, control.CodeNotFound) && prefs.DefaultRuleID != "" {
			prefs.DefaultRuleID = ""
			_, err = b.ctrl.SaveUserPreferences(ctx, actor, prefs)
		}
		return err
	}
	return nil
}

// hasActiveDraft reports whether s holds an unsubmitted preview draft.
func hasActiveDraft(s *session) bool {
	return s.TaskID == "" && s.DraftID != "" && s.LastPreview.DraftID != ""
}

// isStandaloneSession reports whether s is editing personal account preferences
// outside an active unsubmitted draft or direct-launch repair flow.
func isStandaloneSession(s *session) bool {
	return s.GroupID == "" && (s.TaskID != "" || (!hasActiveDraft(s) && s.Input == nil))
}

// catalogBackends returns the backend slice to pass to Controller.Catalog:
// nil in standalone private sessions (so Catalog resolves DefaultBackends
// from current UserPreferences.LastBackends), or s.Backends inside an active
// draft, repair flow, or group scope.
func catalogBackends(s *session) []string {
	if isStandaloneSession(s) {
		return nil
	}
	return s.Backends
}

// hasOnlineBackend reports whether cat has at least one visible online backend.
func hasOnlineBackend(cat control.CatalogView) bool {
	if cat.BackendSelectionMode != "" && cat.BackendSelectionMode != control.BackendSelectionNone {
		return true
	}
	for _, bk := range cat.Backends {
		if bk.State != model.BackendOffline {
			return true
		}
	}
	return false
}

// onlineBackends returns all visible non-offline backends in cat.
func onlineBackends(cat control.CatalogView) []control.BackendView {
	out := make([]control.BackendView, 0, len(cat.Backends))
	for _, bk := range cat.Backends {
		if bk.State != model.BackendOffline {
			out = append(out, bk)
		}
	}
	return out
}

// resolvedSpaceBackends returns the backends that may be auto-selected for this
// space (auto_single or pinned). When >=2 online backends exist without a pinned
// default (manual_required), it returns nil and NEVER silently picks one.
func resolvedSpaceBackends(cat control.CatalogView) []string {
	if len(cat.DefaultBackends) > 0 {
		return slices.Clone(cat.DefaultBackends)
	}
	return nil
}

// needsManualBackendPick reports whether the space has >=2 online backends
// without an active pinned default backend and therefore requires an explicit
// 1-step backend choice before launching or inviting.
func needsManualBackendPick(cat control.CatalogView) bool {
	return cat.BackendSelectionMode == control.BackendSelectionManualRequired ||
		(len(cat.DefaultBackends) == 0 && len(onlineBackends(cat)) >= 2)
}

// defaultSpacePreset resolves the space's default test items and preset label
// from CatalogView (honoring GroupPolicy.DefaultItems / UserPreferences.DefaultItems
// before default rules and built-in quick presets).
func defaultSpacePreset(cat control.CatalogView) (kind, id, name string, items []string) {
	if len(cat.DefaultItems) > 0 {
		switch cat.DefaultItemsSource {
		case control.DefaultItemsSourceCustom:
			return "custom", "space_default", "默认配置", slices.Clone(cat.DefaultItems)
		case control.DefaultItemsSourceRule:
			if cat.GroupID == "" && cat.Preferences.DefaultRuleID != "" {
				for _, r := range cat.Rules {
					if r.ID == cat.Preferences.DefaultRuleID {
						return "rule", r.ID, r.Name, slices.Clone(cat.DefaultItems)
					}
				}
			}
			for _, r := range cat.Rules {
				if r.IsDefault {
					return "rule", r.ID, r.Name, slices.Clone(cat.DefaultItems)
				}
			}
		}
		for _, qp := range cat.QuickPresets {
			if len(qp.Items) > 0 && equalStringSets(qp.Items, cat.DefaultItems) {
				return "quick", qp.ID, qp.Name, slices.Clone(qp.Items)
			}
		}
		return "custom", "space_default", "默认配置", slices.Clone(cat.DefaultItems)
	}
	pk, pid, pname := pickDefaultQuickPreset(cat)
	for _, qp := range cat.QuickPresets {
		if qp.ID == pid {
			return pk, pid, pname, slices.Clone(qp.Items)
		}
	}
	return pk, pid, pname, nil
}

func hydrateItemsFromCatalog(s *session, cat control.CatalogView) {
	if len(cat.DefaultItems) > 0 {
		s.Items = intersectAvailable(cat.DefaultItems, s.Offered)
		s.ItemsKnown = true
		return
	}
	if cat.Preferences.DefaultRuleID != "" {
		for _, r := range cat.Rules {
			if r.ID == cat.Preferences.DefaultRuleID {
				s.Items = intersectAvailable(r.Items, s.Offered)
				s.ItemsKnown = true
				return
			}
		}
	}
	if len(cat.Preferences.LastItems) > 0 {
		s.Items = intersectAvailable(cat.Preferences.LastItems, s.Offered)
		s.ItemsKnown = true
		return
	}
	s.Items = nil
	s.ItemsKnown = true
}

// hydratePersonalPrefs loads shared UserPreferences into sess.Filter and
// sess.Params when operating outside an active unsubmitted draft in private
// chat (including after a direct launch or confirmed preview), so Web-side
// edits and post-launch commands never see stale session state or wipe
// unrelated fields during partial updates.
func (b *Bot) hydratePersonalPrefs(ctx context.Context, sess *session) {
	if sess.GroupID != "" || (sess.TaskID == "" && (sess.DraftID != "" || sess.Input != nil)) {
		return
	}
	prefs, err := b.ctrl.GetUserPreferences(ctx, sess.Actor)
	if err != nil {
		return
	}
	sess.Filter = prefs.LastFilter
	sess.Params = prefs.LastParams
}

func (b *Bot) maxConcurrencyFor(ctx context.Context, actor, groupID string, backends []string) (int, string) {
	cat, err := b.ctrl.LightCatalog(ctx, actor, groupID, backends)
	if err != nil {
		return 0, ""
	}
	names := make(map[string]string, len(cat.Backends))
	for _, view := range cat.Backends {
		names[view.ID] = view.Name
	}
	target := backends
	if len(target) == 0 {
		target = cat.DefaultBackends
	}
	if len(target) == 0 {
		for _, view := range cat.Backends {
			target = append(target, view.ID)
		}
	}
	limit := 0
	owner := ""
	for _, id := range target {
		c := cat.MaxConcurrency[id]
		if c <= 0 {
			continue
		}
		if limit == 0 || c < limit {
			limit = c
			owner = names[id]
			if owner == "" {
				owner = id
			}
		}
	}
	return limit, owner
}

type resolvedPreset struct {
	Kind  string // "quick" or "rule"
	Quick control.QuickPreset
	Rule  control.Rule
	Found bool
}

func resolvePresetToken(cat control.CatalogView, token string) resolvedPreset {
	t := strings.TrimSpace(token)
	if t == "" {
		return resolvedPreset{}
	}
	lower := strings.ToLower(t)
	alias := lower
	switch lower {
	case "quick":
		alias = "fast"
	case "all":
		alias = "full"
	case "topo":
		alias = "topology"
	}
	for _, qp := range cat.QuickPresets {
		if strings.EqualFold(qp.ID, alias) || strings.EqualFold(qp.Name, t) {
			return resolvedPreset{Kind: "quick", Quick: qp, Found: true}
		}
	}
	for _, r := range cat.Rules {
		if strings.EqualFold(r.ID, t) || strings.EqualFold(r.Name, t) || (r.Number > 0 && strconv.FormatInt(r.Number, 10) == t) {
			return resolvedPreset{Kind: "rule", Rule: r, Found: true}
		}
	}
	return resolvedPreset{}
}

// ruleHasBackends reports whether ruleID in cat explicitly pins any backend IDs.
func ruleHasBackends(cat control.CatalogView, ruleID string) bool {
	if ruleID == "" {
		return false
	}
	for _, r := range cat.Rules {
		if r.ID == ruleID {
			return len(r.Backends) > 0
		}
	}
	return false
}

// ruleBackends returns the visible backends of the catalog rule ruleID.
func ruleBackends(cat control.CatalogView, ruleID string) []string {
	if ruleID == "" {
		return nil
	}
	for _, r := range cat.Rules {
		if r.ID == ruleID {
			return filterKnownBackends(r.Backends, cat.Backends)
		}
	}
	return nil
}

func filterKnownBackends(ids []string, visible []control.BackendView) []string {
	if len(ids) == 0 {
		return nil
	}
	known := make(map[string]bool, len(visible))
	for _, b := range visible {
		known[b.ID] = true
	}
	var out []string
	for _, id := range ids {
		if known[id] && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// scopedLightCatalog queries LightCatalog scoped to backends when non-empty,
// falling back to the unscoped space catalog if the selection is empty or stale.
func (b *Bot) scopedLightCatalog(ctx context.Context, actor, groupID string, backends []string) (control.CatalogView, error) {
	if len(backends) > 0 {
		if cat, err := b.ctrl.LightCatalog(ctx, actor, groupID, backends); err == nil {
			return cat, nil
		}
	}
	return b.ctrl.LightCatalog(ctx, actor, groupID, nil)
}

// requiredItemsForPreset returns the required item(s) for exclusive scene
// presets (/uspeed, /topo) so control blocks with CodeItemDisabled instead of
// degrading away the core requested check.
func requiredItemsForPreset(presetID string, items []string) []string {
	switch presetID {
	case "uspeed":
		return []string{engine.ItemUpload}
	case "topology":
		for _, id := range []string{engine.ItemNodeEntry, engine.ItemExitIP, engine.ItemExitV4, engine.ItemExitV6, engine.ItemDNSRegion} {
			if slices.Contains(items, id) {
				return []string{id}
			}
		}
		return []string{engine.ItemExitIP}
	default:
		return nil
	}
}

type exclusivePresetUnavailable struct {
	PresetID string
	Items    []string
}

func exclusivePresetUnavailableError(presetID string) *control.RequestError {
	switch presetID {
	case "uspeed":
		return &control.RequestError{
			Code:    control.CodeItemDisabled,
			Message: "⚠️ 当前所选后端未启用上传测速目标，无法执行上传测速（/uspeed）",
			Details: exclusivePresetUnavailable{PresetID: "uspeed", Items: []string{engine.ItemUpload}},
		}
	case "topology":
		return &control.RequestError{
			Code:    control.CodeItemDisabled,
			Message: "⚠️ 当前所选后端未启用拓扑检测目标，无法执行拓扑分析（/topo）",
			Details: exclusivePresetUnavailable{PresetID: "topology", Items: []string{engine.ItemExitIP}},
		}
	default:
		return nil
	}
}

func (s *session) clearPickPreset() {
	s.PickPresetKind, s.PickPresetID, s.PickPresetName = "", "", ""
}

// buildDirectRequest builds a direct launch from the preset or rule named by
// launch.Preset (else the default rule or remembered preferences), then
// applies the /test overrides and keeps the backends within the visible ones
// and the per-test limit. notes are user-facing adjustments.
func (b *Bot) buildDirectRequest(ctx context.Context, actor, groupID string, input control.InputRequest, launch testLaunch, l lang) (control.SubmitRequest, control.CatalogView, []string, error) {
	req, cat, err := b.baseDirectRequest(ctx, actor, groupID, input, launch.Preset, l)
	if err != nil {
		return req, cat, nil, err
	}
	notes, err := applyTestOverrides(l, cat, &req, launch.Overrides)
	if err != nil {
		return req, cat, nil, &testArgsError{msg: err.Error()}
	}
	if launch.Preset != "" {
		resolved := resolvePresetToken(cat, launch.Preset)
		if resolved.Found && resolved.Kind == "quick" {
			if len(launch.Overrides.Backends) > 0 && len(req.Backends) > 0 {
				if scopedCat, cErr := b.ctrl.LightCatalog(ctx, actor, groupID, req.Backends); cErr == nil {
					if scopedResolved := resolvePresetToken(scopedCat, resolved.Quick.ID); scopedResolved.Found && scopedResolved.Kind == "quick" {
						req.Items = append([]string(nil), scopedResolved.Quick.Items...)
					}
				}
			}
			if resolved.Quick.ID == "uspeed" {
				if len(req.Items) == 0 {
					return req, cat, nil, exclusivePresetUnavailableError("uspeed")
				}
				req.RequiredItems = requiredItemsForPreset("uspeed", req.Items)
			}
			if resolved.Quick.ID == "topology" {
				if len(req.Items) == 0 {
					return req, cat, nil, exclusivePresetUnavailableError("topology")
				}
				req.RequiredItems = requiredItemsForPreset("topology", req.Items)
			}
		}
	}
	return req, cat, notes, nil
}

func (b *Bot) baseDirectRequest(ctx context.Context, actor, groupID string, input control.InputRequest, presetToken string, l lang) (control.SubmitRequest, control.CatalogView, error) {
	cat, err := b.ctrl.LightCatalog(ctx, actor, groupID, nil)
	if err != nil {
		return control.SubmitRequest{}, control.CatalogView{}, err
	}
	req := control.SubmitRequest{
		Direct:  true,
		GroupID: groupID,
		Input:   input,
	}
	prefs := cat.Preferences
	if presetToken != "" {
		resolved := resolvePresetToken(cat, presetToken)
		if !resolved.Found {
			return control.SubmitRequest{}, cat, &testArgsError{msg: trf(l, "❓ 未找到方案：%s · 发送 /preset 查看可用方案", presetToken)}
		}
		if resolved.Kind == "quick" {
			req.Items = append([]string(nil), resolved.Quick.Items...)
			var p control.Params
			if groupID == "" {
				req.Filter = prefs.LastFilter
				p = prefs.LastParams
			}
			if resolved.Quick.SortBy != "" {
				p.SortBy = resolved.Quick.SortBy
			}
			req.Params = &p
			req.Backends = resolvedSpaceBackends(cat)
			return req, cat, nil
		}
		r := resolved.Rule
		req.RuleID = r.ID
		req.Filter = r.Filter
		req.Items = append([]string(nil), r.Items...)
		req.Backends = append([]string(nil), r.Backends...)
		p := r.Params
		if p.SortBy == "" {
			p.SortBy = r.SortBy
		}
		req.Params = &p
		req.PerNodeLimit = r.PerNodeLimit
		return req, cat, nil
	}

	if groupID == "" {
		if len(prefs.DefaultItems) > 0 {
			req.Filter = prefs.LastFilter
			p := prefs.LastParams
			req.Params = &p
			req.Backends = resolvedSpaceBackends(cat)
			req.Items = slices.Clone(prefs.DefaultItems)
			return req, cat, nil
		}
		if prefs.DefaultRuleID != "" {
			for _, r := range cat.Rules {
				if r.ID == prefs.DefaultRuleID {
					req.RuleID = r.ID
					req.Filter = r.Filter
					req.Items = append([]string(nil), r.Items...)
					req.Backends = append([]string(nil), r.Backends...)
					p := r.Params
					if p.SortBy == "" {
						p.SortBy = r.SortBy
					}
					req.Params = &p
					req.PerNodeLimit = r.PerNodeLimit
					return req, cat, nil
				}
			}
		}
		req.Filter = prefs.LastFilter
		p := prefs.LastParams
		req.Params = &p
		req.Backends = resolvedSpaceBackends(cat)
		if len(prefs.LastItems) > 0 {
			req.Items = append([]string(nil), prefs.LastItems...)
		} else if len(cat.DefaultItems) > 0 {
			req.Items = slices.Clone(cat.DefaultItems)
		}
		return req, cat, nil
	}

	// Group space: strictly isolated from personal preferences.
	if cat.DefaultItemsSource == control.DefaultItemsSourceRule {
		for _, r := range cat.Rules {
			if r.IsDefault {
				req.RuleID = r.ID
				req.Filter = r.Filter
				req.Items = append([]string(nil), r.Items...)
				req.Backends = append([]string(nil), r.Backends...)
				p := r.Params
				if p.SortBy == "" {
					p.SortBy = r.SortBy
				}
				req.Params = &p
				req.PerNodeLimit = r.PerNodeLimit
				return req, cat, nil
			}
		}
	}
	req.Backends = resolvedSpaceBackends(cat)
	if len(cat.DefaultItems) > 0 {
		req.Items = slices.Clone(cat.DefaultItems)
	}
	return req, cat, nil
}

func previewFromDiagnostics(diag control.DirectLaunchDiagnostics) control.Preview {
	return control.Preview{
		Recognized:   diag.Recognized,
		Valid:        diag.Valid,
		Filtered:     diag.Filtered,
		Failures:     diag.Failures,
		Invalid:      diag.Invalid,
		Unavailable:  diag.Unavailable,
		Restrictions: diag.Restrictions,
		Warnings:     diag.Warnings,
		Backends:     diag.Backends,
	}
}

func (b *Bot) directBlockHint(l lang, err error) string {
	var reqErr *control.RequestError
	if !errors.As(err, &reqErr) {
		return ""
	}
	switch {
	case reqErr.Code == control.CodeQuotaExceeded:
		if q, ok := reqErr.Details.(control.QuotaExceeded); ok {
			return quotaExceededText(l, q)
		}
		return tr(l, "💳 额度不足，可减少节点或改做轻量检查")
	case reqErr.Code == control.CodeRateLimited:
		return rateLimitedText(l, reqErr)
	case reqErr.Code == control.CodeBackendOffline:
		return tr(l, "🔴 所选后端离线，请切换在线后端")
	case reqErr.Code == control.CodeItemDisabled:
		if _, ok := reqErr.Details.(exclusivePresetUnavailable); ok && reqErr.Message != "" {
			return esc(tr(l, reqErr.Message))
		}
		if labels := localizeItemIDs(l, unavailableItemIDsFromError(reqErr), nil); len(labels) > 0 {
			return trf(l, "⚠️ 以下检测项在当前后端不可用：%s", esc(listPreview(l, labels, 4)))
		}
		return tr(l, "⚠️ 部分检测项在当前后端不可用")
	}
	if speed, ok := reqErr.Details.(control.SpeedLimitExceeded); ok {
		return speedExceededText(l, speed)
	}
	if conc, ok := reqErr.Details.(control.ConcurrencyLimitExceeded); ok {
		return concurrencyExceededText(l, conc)
	}
	if diag, ok := reqErr.Details.(control.DirectLaunchDiagnostics); ok {
		if diag.Valid > 0 && diag.Filtered == 0 {
			return trf(l, "⚠️ 识别到 %d 个有效节点，但均被当前筛选排除\n请调整或清除筛选条件。", diag.Valid)
		}
		if len(diag.Restrictions) > 0 {
			sep := "；"
			if l == langEN {
				sep = "; "
			}
			return "⛔ " + strings.Join(summarizeRestrictions(l, diag.Restrictions), sep)
		}
	}
	return ""
}

func (b *Bot) extractDirectPreset(ctx context.Context, sess *session, text string) (string, testLaunch) {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "#") {
		return text, testLaunch{}
	}
	preset, rest := parsePresetAndInput(trimmed)
	if preset == "" || rest == "" {
		return text, testLaunch{}
	}
	if b.presetMatcher(ctx, sess.Actor, sess.GroupID)(preset) {
		return rest, testLaunch{Preset: preset}
	}
	lowerRest := strings.ToLower(rest)
	if !strings.Contains(lowerRest, "proxies:") && !strings.Contains(lowerRest, "outbounds") &&
		(isSubscriptionURL(rest) || strings.Contains(rest, "://")) {
		return rest, testLaunch{Preset: preset}
	}
	return text, testLaunch{}
}

func (b *Bot) handleDirectRawInput(ctx context.Context, sess *session, text string) error {
	if ok, err := b.requireUser(ctx, sess); !ok || err != nil {
		return err
	}
	inputText, launch := b.extractDirectPreset(ctx, sess, text)
	req, ok := DetectInput(inputText)
	if !ok {
		return b.replyHint(ctx, sess.ChatID, "📭 输入为空")
	}
	return b.directLaunch(ctx, sess, req, launch)
}

func (b *Bot) handleConfirmInput(ctx context.Context, sess *session, text string) error {
	return b.handleDirectRawInput(ctx, sess, text)
}

func (b *Bot) handleConfirmDocument(ctx context.Context, sess *session, doc *Document) error {
	return b.handleDirectDocument(ctx, sess, doc, testLaunch{})
}

// confirmInput prepares a preview draft hydrated from the user's current
// scenario/preferences and presents 1 concise confirmation card.
func (b *Bot) confirmInput(ctx context.Context, sess *session, input control.InputRequest) error {
	b.resetChoice(sess)
	sess.ConfirmMode = true
	sess.Input = &input
	sess.DraftID = ""
	sess.Revision = 0
	sess.TaskID = ""
	req, cat, err := b.baseDirectRequest(ctx, sess.Actor, sess.GroupID, input, "", sess.lang)
	if err != nil {
		var reqErr *control.RequestError
		if errors.As(err, &reqErr) {
			return b.replySessionControlError(ctx, sess, err)
		}
		return b.reply(ctx, sess.ChatID, esc(err.Error()))
	}
	if len(cat.Backends) == 0 {
		return b.noVisibleBackendCard(ctx, sess)
	}
	if req.RuleID == "" && req.PerNodeLimit == nil && sess.PerNodeLimit != nil {
		cp := *sess.PerNodeLimit
		req.PerNodeLimit = &cp
	}
	sess.Offered = append([]model.TestItem(nil), cat.Items...)
	if len(req.Backends) > 0 {
		sess.Backends = append([]string(nil), req.Backends...)
	} else if rb := ruleBackends(cat, req.RuleID); len(rb) > 0 {
		sess.Backends = rb
	} else {
		sess.Backends = append([]string(nil), cat.DefaultBackends...)
	}
	if req.Items != nil {
		sess.Items = append([]string(nil), req.Items...)
	} else {
		sess.Items = nil
	}
	sess.ItemsKnown = true
	sess.Filter = req.Filter
	if req.Params != nil {
		sess.Params = *req.Params
	} else {
		sess.Params = control.Params{}
	}
	sess.PerNodeLimit = req.PerNodeLimit
	if len(sess.Backends) == 0 && needsManualBackendPick(cat) {
		return b.directBackendPickCard(ctx, sess, cat, false)
	}
	preview, err := b.refreshPreview(ctx, sess)
	if err != nil {
		var reqErr *control.RequestError
		if errors.As(err, &reqErr) && reqErr.Code == control.CodeInvalid {
			if speed, ok := reqErr.Details.(control.SpeedLimitExceeded); ok {
				return b.card(ctx, sess, speedExceededText(sess.lang, speed),
					[]choice{{lblResetParamsRun, "fix-reset-params", ""}},
					[]choice{{lblParams, "params", ""}},
				)
			}
			if conc, ok := reqErr.Details.(control.ConcurrencyLimitExceeded); ok {
				return b.card(ctx, sess, concurrencyExceededText(sess.lang, conc),
					[]choice{{lblResetParamsRun, "fix-reset-params", ""}},
					[]choice{{lblParams, "params", ""}},
				)
			}
		}
		return b.replySessionControlError(ctx, sess, err)
	}
	return b.confirmReadyCard(ctx, sess, preview, "")
}

func (b *Bot) handleDirectInput(ctx context.Context, sess *session, text string, launch testLaunch) error {
	if ok, err := b.requireUser(ctx, sess); !ok || err != nil {
		return err
	}
	req, ok := DetectInput(text)
	if !ok {
		return b.replyHint(ctx, sess.ChatID, "📭 输入为空")
	}
	return b.directLaunch(ctx, sess, req, launch)
}

func (b *Bot) handleDirectDocument(ctx context.Context, sess *session, doc *Document, launch testLaunch) error {
	if ok, err := b.requireUser(ctx, sess); !ok || err != nil {
		return err
	}
	if doc.FileSize > 16<<20 {
		return b.replyHint(ctx, sess.ChatID, "❌ 文件超过 16 MiB")
	}
	file, err := b.client.GetFile(ctx, doc.FileID)
	if err != nil {
		return b.sessionErrorCard(ctx, sess, err)
	}
	data, err := b.client.DownloadFile(ctx, file.FilePath)
	if err != nil {
		return b.sessionErrorCard(ctx, sess, err)
	}
	req := control.InputRequest{Kind: model.InputAuto, Value: string(data), FileName: doc.FileName}
	return b.directLaunch(ctx, sess, req, launch)
}

func (b *Bot) directLaunch(ctx context.Context, sess *session, input control.InputRequest, launch testLaunch) error {
	b.resetChoice(sess)
	sess.ConfirmMode = false
	sess.Input = &input
	sess.DraftID = ""
	sess.Revision = 0
	sess.TaskID = ""
	req, cat, notes, err := b.buildDirectRequest(ctx, sess.Actor, sess.GroupID, input, launch, sess.lang)
	if err != nil {
		var reqErr *control.RequestError
		if errors.As(err, &reqErr) {
			if reqErr.Code == control.CodeItemDisabled {
				if len(cat.Items) > 0 {
					sess.Offered = append([]model.TestItem(nil), cat.Items...)
				}
				if len(req.Backends) > 0 {
					sess.Backends = append([]string(nil), req.Backends...)
				} else if len(cat.DefaultBackends) > 0 {
					sess.Backends = append([]string(nil), cat.DefaultBackends...)
				}
			}
			return b.sessionErrorCard(ctx, sess, err)
		}
		return b.reply(ctx, sess.ChatID, esc(err.Error()))
	}
	if len(cat.Backends) == 0 {
		return b.noVisibleBackendCard(ctx, sess)
	}
	// Adjustment notes are attached to the progress card (or shown with a
	// failure) so a direct /test produces a single message.
	sess.notes = append(append([]string(nil), launch.Notes...), notes...)
	if req.RuleID == "" && req.PerNodeLimit == nil && sess.PerNodeLimit != nil {
		cp := *sess.PerNodeLimit
		req.PerNodeLimit = &cp
	}
	sess.Offered = append([]model.TestItem(nil), cat.Items...)
	if len(req.Backends) > 0 {
		sess.Backends = append([]string(nil), req.Backends...)
	} else if rb := ruleBackends(cat, req.RuleID); len(rb) > 0 {
		// The server expands the rule; mirror its visible backends.
		sess.Backends = rb
	} else {
		sess.Backends = append([]string(nil), cat.DefaultBackends...)
	}
	if req.Items != nil {
		sess.Items = append([]string(nil), req.Items...)
	} else {
		sess.Items = nil
	}
	sess.ItemsKnown = true
	sess.Filter = req.Filter
	if req.Params != nil {
		sess.Params = *req.Params
	} else {
		sess.Params = control.Params{}
	}
	sess.PerNodeLimit = req.PerNodeLimit
	populateSessionPickPreset(sess, cat, launch.Preset, req.RuleID)
	// The controller can auto-select the sole online backend even when
	// a different default was pinned. Ask before changing that choice.
	usesDefault := len(launch.Overrides.Backends) == 0 && !ruleHasBackends(cat, req.RuleID)
	pinnedOffline := usesDefault && len(selectedBackendsOfflineNames(cat.Backends, cat.DefaultBackendsPinned)) > 0
	if pinnedOffline || (len(sess.Backends) == 0 && usesDefault && needsManualBackendPick(cat)) {
		if pinnedOffline {
			sess.Backends = filterOnlineBackends(cat.DefaultBackendsPinned, cat.Backends)
			sess.PickMulti = len(cat.DefaultBackendsPinned) > 1
		}
		if launch.Overrides.Thread > 0 {
			sess.PendingThread = launch.Overrides.Thread
		}
		return b.directBackendPickCard(ctx, sess, cat, true)
	}
	return b.submitDirectSession(ctx, sess, req)
}

func populateSessionPickPreset(sess *session, cat control.CatalogView, presetToken, ruleID string) {
	if presetToken != "" {
		if res := resolvePresetToken(cat, presetToken); res.Found {
			if res.Kind == "quick" {
				sess.PickPresetKind, sess.PickPresetID, sess.PickPresetName = "quick", res.Quick.ID, res.Quick.Name
				return
			}
			sess.PickPresetKind, sess.PickPresetID, sess.PickPresetName = "rule", res.Rule.ID, res.Rule.Name
			return
		}
	}
	if ruleID != "" {
		for _, r := range cat.Rules {
			if r.ID == ruleID {
				sess.PickPresetKind, sess.PickPresetID, sess.PickPresetName = "rule", r.ID, r.Name
				return
			}
		}
	}
	if len(sess.Items) > 0 {
		for _, qp := range cat.QuickPresets {
			if len(qp.Items) > 0 && equalStringSets(qp.Items, sess.Items) {
				sess.PickPresetKind, sess.PickPresetID, sess.PickPresetName = "quick", qp.ID, qp.Name
				return
			}
		}
	}
	pk, pid, pname, _ := defaultSpacePreset(cat)
	sess.PickPresetKind, sess.PickPresetID, sess.PickPresetName = pk, pid, pname
}

func sessionPickPresetDisplay(l lang, sess *session, cat control.CatalogView) string {
	if sess.PickPresetKind != "" || sess.PickPresetName != "" {
		return localizedPresetLabel(l, sess.PickPresetKind, sess.PickPresetID, sess.PickPresetName)
	}
	return activePresetLabel(l, cat)
}

// quickPresetSwitchRows builds compact 1-layer quick preset switcher rows
// (up to 3 per row for <=3 presets, or 2 per row for 4+).
func quickPresetSwitchRows(l lang, cat control.CatalogView, activeKind, activeID, cmd, prefixVal string) [][]choice {
	var valid []control.QuickPreset
	for _, qp := range cat.QuickPresets {
		if len(qp.Items) > 0 {
			valid = append(valid, qp)
		}
	}
	if len(valid) == 0 {
		return nil
	}
	perRow := 3
	if len(valid) == 4 {
		perRow = 2
	}
	var rows [][]choice
	var row []choice
	for _, qp := range valid {
		mark := quickPresetIcon(qp.ID) + " "
		if activeKind == "quick" && activeID == qp.ID {
			mark = "✓ "
		}
		val := qp.ID
		if prefixVal != "" {
			val = prefixVal + "|" + qp.ID
		}
		row = append(row, choice{mark + tr(l, qp.Name), cmd, val})
		if len(row) == perRow {
			rows = append(rows, row)
			row = nil
		}
	}
	if len(row) > 0 {
		rows = append(rows, row)
	}
	return rows
}

const backendsPerPage = 16

func paginateBackends(list []control.BackendView, page int) (slice []control.BackendView, curPage, totalPages int) {
	if len(list) == 0 {
		return nil, 0, 1
	}
	totalPages = (len(list) + backendsPerPage - 1) / backendsPerPage
	if page < 0 {
		page = 0
	}
	if page >= totalPages {
		page = totalPages - 1
	}
	start := page * backendsPerPage
	end := min(len(list), start+backendsPerPage)
	return list[start:end], page, totalPages
}

func backendPagerRow(page, totalPages int, cmd, valuePrefix string) []choice {
	if totalPages <= 1 {
		return nil
	}
	makeVal := func(p int) string {
		if valuePrefix == "" {
			return strconv.Itoa(p)
		}
		return valuePrefix + "|" + strconv.Itoa(p)
	}
	var nav []choice
	if page > 0 {
		nav = append(nav, choice{lblPrevPage, cmd, makeVal(page - 1)})
	}
	if page+1 < totalPages {
		nav = append(nav, choice{lblNextPage, cmd, makeVal(page + 1)})
	}
	return nav
}

// directBackendPickCard presents a 1-screen online backend picker when >=2
// online backends exist without a pinned default backend (R1). Row 1 provides
// in-place quick preset switching; tapping an online backend starts the test
// immediately in single mode, or toggles multi-backend comparison when
// max_backends > 1.
func (b *Bot) directBackendPickCard(ctx context.Context, sess *session, cat control.CatalogView, directRun bool, notices ...string) error {
	l := sess.lang
	limit := maxBackendsOf(cat)
	var lines []string
	for _, note := range notices {
		if note != "" {
			lines = append(lines, note)
		}
	}
	if sess.PickMulti {
		selected := filterOnlineBackends(sess.Backends, cat.Backends)
		if len(selected) != len(sess.Backends) || len(selected) > limit {
			lines = append(lines, tr(l, "⚠️ 后端可用性或上限已变化，请核对选择后再开始。"))
		}
		sess.Backends = selected[:min(limit, len(selected))]
	}
	if !directRun || limit <= 1 {
		sess.PickMulti = false
	}
	online := onlineBackends(cat)
	if scoped := filterOnlineBackends(sess.Backends, cat.Backends); len(scoped) > 0 {
		if scopedCat, cErr := b.ctrl.LightCatalog(ctx, sess.Actor, sess.GroupID, scoped); cErr == nil {
			cat = scopedCat
			online = onlineBackends(cat)
		}
	}
	pageSlice, curPage, totalPages := paginateBackends(online, sess.BackendPage)
	sess.BackendPage = curPage

	facts := []string{
		fact(l, "方案", esc(sessionPickPresetDisplay(l, sess, cat))),
	}
	if totalPages > 1 {
		facts = append(facts, fact(l, "在线后端", trf(l, "%d 个 · 第 %d/%d 页", len(online), curPage+1, totalPages)))
	}
	if sess.PickMulti {
		selText := trf(l, "未选择（最多 %d 个）", limit)
		if len(sess.Backends) > 0 {
			selText = backendNamesSummary(cat, sess.Backends)
		}
		facts = append(facts, fact(l, "已选后端", esc(selText)))
	}

	if len(selectedBackendsOfflineNames(cat.Backends, cat.DefaultBackendsPinned)) > 0 {
		lines = append(lines, tr(l, "⚠️ 默认测速后端当前离线，请手动选择在线后端。"))
	}
	switch {
	case len(online) == 0:
		lines = append(lines, tr(l, "🔴 当前没有可用的在线后端"))
	case sess.PickMulti:
		lines = append(lines, trf(l, "勾选 1–%d 个在线后端对比测速，选好后点击下方开始测试：", limit))
	case !directRun:
		lines = append(lines, tr(l, "选择在线后端后预览，再确认开测。"))
	case limit > 1:
		lines = append(lines, tr(l, "点选在线后端立即单测，或切换多选对比："))
	default:
		lines = append(lines, tr(l, "点选在线后端即可立即开测："))
	}

	var rows [][]choice
	if len(online) == 0 {
		rows = append(rows, []choice{{lblRefresh, "pick-backend-page", map[bool]string{true: "1|0", false: "0|0"}[directRun]}})
	} else if directRun {
		rows = append(rows, quickPresetSwitchRows(l, cat, sess.PickPresetKind, sess.PickPresetID, "pick-direct-preset", "")...)
	}

	var row []choice
	for _, bk := range pageSlice {
		name := bk.Name
		if name == "" {
			name = bk.ID
		}
		if sess.PickMulti {
			mark := "○ "
			if slices.Contains(sess.Backends, bk.ID) {
				mark = "✓ "
			}
			row = append(row, choice{mark + backendDot(bk.State) + " " + name, "pick-direct-toggle", bk.ID})
		} else {
			cmd := "pick-direct-backend"
			if !directRun {
				cmd = "pick-launch-backend"
			}
			row = append(row, choice{backendDot(bk.State) + " " + name, cmd, bk.ID})
		}
		if len(row) == 2 {
			rows = append(rows, row)
			row = nil
		}
	}
	if len(row) > 0 {
		rows = append(rows, row)
	}
	if nav := backendPagerRow(curPage, totalPages, "pick-backend-page", map[bool]string{true: "1", false: "0"}[directRun]); len(nav) > 0 {
		rows = append(rows, nav)
	}
	if directRun && len(online) > 0 && limit > 1 {
		if sess.PickMulti {
			if len(sess.Backends) > 0 {
				rows = append(rows, []choice{{trf(l, "🚀 开始测试（%d）", len(sess.Backends)), "pick-direct-start", ""}})
			}
			rows = append(rows, []choice{{lblSingleSelectBackend, "pick-backend-multi", ""}})
		} else {
			rows = append(rows, []choice{{lblMultiSelectBackend, "pick-backend-multi", ""}})
		}
	}
	rows = append(rows, []choice{{lblSettings, "settings", ""}, homeChoice()})

	title := tr(l, "🖥 请先选择测速后端")
	if sess.PickMulti {
		title = tr(l, "🖥 选择测速后端 · 多选对比")
	}
	text := hb(title) + "\n<blockquote>" + strings.Join(facts, "\n") + "</blockquote>\n" + strings.Join(lines, "\n")
	return b.card(ctx, sess, text, rows...)
}

func selectedBackendsOfflineNames(backends []control.BackendView, selected []string) []string {
	byID := make(map[string]control.BackendView, len(backends))
	for _, bk := range backends {
		byID[bk.ID] = bk
	}
	var names []string
	for _, id := range selected {
		if bk, ok := byID[id]; ok && bk.State == model.BackendOffline {
			name := bk.Name
			if name == "" {
				name = bk.ID
			}
			names = append(names, name)
		}
	}
	return names
}

// launchFromDirectPicker submits either a fresh direct input or a retest draft
// after the user finishes choosing backend(s) or a preset.
func (b *Bot) launchFromDirectPicker(ctx context.Context, sess *session) error {
	if sess.Input != nil && sess.Input.Value == "" && sess.DraftID != "" {
		preview, err := b.refreshPreview(ctx, sess)
		if err != nil {
			return b.replySessionControlError(ctx, sess, err)
		}
		allOffline := allBackendsOffline(preview.Backends)
		hasSelectedOffline := len(selectedBackendsOfflineNames(preview.Backends, preview.SelectedBackends)) > 0
		quotaBlocked, _ := previewQuotaStatus(preview)
		if preview.Filtered > 0 && len(preview.Selection.Selected) > 0 &&
			len(preview.Unavailable) == 0 && len(preview.Restrictions) == 0 &&
			!allOffline && !hasSelectedOffline && !quotaBlocked && len(preview.SelectedBackends) > 0 {
			sess.confirmCard = sess.editCard
			return b.confirm(ctx, sess, preview.DraftID, preview.Revision)
		}
		sess.ConfirmMode = true
		return b.confirmReadyCard(ctx, sess, preview, "")
	}
	return b.directLaunchWithSession(ctx, sess)
}

func (b *Bot) directLaunchWithSession(ctx context.Context, sess *session) error {
	if sess.Input == nil {
		return b.noInputCard(ctx, sess)
	}
	if len(sess.Backends) > 0 {
		// A stale explicit choice cannot authorize a different backend or a
		// smaller comparison. Keep the input and ask the user to choose again.
		cat, err := b.ctrl.LightCatalog(ctx, sess.Actor, sess.GroupID, nil)
		if err != nil {
			return b.sessionErrorCard(ctx, sess, err)
		}
		if sess.PickPresetKind == "rule" && !slices.ContainsFunc(cat.Rules, func(r control.Rule) bool { return r.ID == sess.PickPresetID }) {
			return b.directBackendPickCard(ctx, sess, cat, true, tr(sess.lang, "⌛ 规则已不存在，请先切换方案。"))
		}
		online := filterOnlineBackends(sess.Backends, cat.Backends)
		if len(online) != len(sess.Backends) || len(online) > maxBackendsOf(cat) {
			sess.PickMulti = len(sess.Backends) > 1
			if !sess.PickMulti {
				sess.Backends = nil
				return b.directBackendPickCard(ctx, sess, cat, true, tr(sess.lang, "🔴 该测速后端当前离线或不可用，请重新选择。"))
			}
			return b.directBackendPickCard(ctx, sess, cat, true)
		}
	}
	params := sess.Params
	if sess.PendingThread > 0 && len(sess.Backends) > 0 {
		if cat, err := b.scopedLightCatalog(ctx, sess.Actor, sess.GroupID, sess.Backends); err == nil {
			applyThreadOverrideForBackends(cat, sess.Backends, &params, sess.PendingThread)
		} else {
			params.Concurrency = sess.PendingThread
		}
	}
	items := effectiveItems(sess)
	var reqItems []string
	if sess.PickPresetKind == "quick" {
		reqItems = requiredItemsForPreset(sess.PickPresetID, items)
	}
	req := control.SubmitRequest{
		Direct:        true,
		GroupID:       sess.GroupID,
		Input:         *sess.Input,
		Filter:        sess.Filter,
		Items:         items,
		RequiredItems: reqItems,
		Backends:      append([]string(nil), sess.Backends...),
		Params:        &params,
		PerNodeLimit:  sess.PerNodeLimit,
	}
	if !sess.ItemsKnown && len(req.Items) == 0 {
		req.Items = nil
	}
	return b.submitDirectSession(ctx, sess, req)
}

func (b *Bot) submitDirectSession(ctx context.Context, sess *session, req control.SubmitRequest) error {
	if err := b.ensureLaunch(ctx, sess); err != nil {
		return b.reply(ctx, sess.ChatID, esc(err.Error()))
	}
	req.ContinuationID = sess.Launch

	if sess.Launch != "" {
		if sess.editCard > 0 {
			_, _ = b.db.ExecContext(ctx, `INSERT INTO tg_preview_cards(launch,chat,card) VALUES(?,?,?) ON CONFLICT(launch) DO UPDATE SET chat=excluded.chat,card=excluded.card`, sess.Launch, sess.ChatID, sess.editCard)
		} else if sess.GroupID == "" {
			_, _ = b.db.ExecContext(ctx, "DELETE FROM tg_preview_cards WHERE launch=?", sess.Launch)
		}
	}
	status, err := b.ctrl.Submit(ctx, sess.Actor, req)
	notes := sess.notes
	sess.notes = nil
	if err != nil {
		if len(notes) > 0 {
			if nErr := b.reply(ctx, sess.ChatID, strings.Join(notes, "\n")); nErr != nil {
				return nErr
			}
		}
		if req.RuleID != "" && len(req.Backends) == 0 {
			if text, ok := ruleBackendErrorText(sess.lang, err); ok {
				return b.reply(ctx, sess.ChatID, text)
			}
		}
		return b.handleDirectLaunchFailure(ctx, sess, err)
	}
	sess.TaskID = status.TaskID
	kind := "private"
	if sess.GroupID != "" || b.hasGroupPersonalDelivery(ctx, status.TaskID) {
		kind = "monitor"
	}
	d := delivery{Task: status.TaskID, Chat: sess.ChatID, Kind: kind}
	_ = b.setCardNotes(ctx, d, notes)
	var anchor int64
	_ = b.db.QueryRowContext(ctx, "SELECT card FROM tg_delivery WHERE task=? AND chat=? AND kind=?", d.Task, d.Chat, kind).Scan(&anchor)
	sv := control.TaskStatusView{TaskStatus: status}
	if full, svErr := b.ctrl.StatusView(ctx, sess.Actor, status.TaskID); svErr == nil {
		sv = full
	}
	if anchor > 0 {
		res, keyErr := b.keys(ctx, sess, b.taskChoices(ctx, sess.ChatID, status.TaskID, status.State.Terminal(), true))
		if keyErr != nil {
			return keyErr
		}
		body := b.withCardNotes(ctx, d, liveStatusView(sess.lang, sv, b.now()))
		unlock := b.lockCard(d)
		editErr := b.edit(ctx, d.Chat, anchor, body, res)
		if editErr == nil {
			editErr = b.setCard(ctx, d, anchor, body)
		}
		unlock()
		return editErr
	}
	if kind == "private" {
		return b.bindPrivateProgressCard(ctx, sess, status)
	}
	res, keyErr := b.keys(ctx, sess, b.taskChoices(ctx, sess.ChatID, status.TaskID, status.State.Terminal(), true))
	if keyErr != nil {
		return keyErr
	}
	_, sendErr := b.show(ctx, sess, b.withCardNotes(ctx, d, liveStatusView(sess.lang, sv, b.now())), res)
	return sendErr
}

func (b *Bot) handleDirectLaunchFailure(ctx context.Context, sess *session, err error) error {
	l := sess.lang
	var reqErr *control.RequestError
	if !errors.As(err, &reqErr) {
		return b.sessionErrorCard(ctx, sess, err)
	}
	diag, hasDiag := reqErr.Details.(control.DirectLaunchDiagnostics)

	// Zero valid nodes (invalid syntax, unsupported protocol, fetch error):
	// return actionable guidance without config buttons.
	if reqErr.Code == control.CodeInvalid && hasDiag && diag.Valid == 0 && diag.Filtered == 0 {
		return b.noticeCard(ctx, sess.ChatID, formatInputFailure(l, previewFromDiagnostics(diag), nil), []choice{{lblHelp, "help", ""}})
	}

	// All valid nodes were excluded by filter.
	if reqErr.Code == control.CodeInvalid && hasDiag && diag.Valid > 0 && diag.Filtered == 0 {
		text := formatInputFailure(l, previewFromDiagnostics(diag), nil)
		if f := filterSummary(l, sess.Filter); f != "" {
			text += "\n" + fact(l, "筛选", f)
		}
		return b.card(ctx, sess, text,
			[]choice{{lblClearFilter, "filter-clear", ""}},
			[]choice{{lblFilter, "draft-options", ""}, {lblReview, "preview", ""}},
		)
	}

	// All selected backends offline or no online backend in scope.
	if reqErr.Code == control.CodeBackendOffline {
		text := tr(l, "🔴 当前没有可用的在线后端")
		if hasDiag && len(diag.Offline) > 0 {
			var names []string
			for _, view := range diag.Backends {
				if slices.Contains(diag.Offline, view.ID) {
					names = append(names, view.Name)
				}
			}
			if len(names) > 0 {
				text = trf(l, "🔴 所选后端离线：%s\n请切换在线后端后重试。", esc(listJoin(l, names)))
			}
		}
		if hasDiag && len(diag.Backends) > 0 {
			return b.card(ctx, sess, text,
				[]choice{{lblSwitchBackend, "backends", ""}, {lblReview, "preview", ""}},
			)
		}
		// No backend is visible at all: nothing on the draft can fix it.
		return b.noVisibleBackendCard(ctx, sess)
	}

	// Selected items unavailable on selected backend(s).
	if reqErr.Code == control.CodeItemDisabled {
		labels := localizeItemIDs(l, unavailableItemIDsFromError(reqErr), sess.Offered)
		text := tr(l, "⚠️ 部分检测项在当前后端不可用")
		if len(labels) > 0 {
			text = trf(l, "⚠️ 以下检测项在当前后端不可用：%s", esc(listPreview(l, labels, 4)))
		}
		return b.card(ctx, sess, text,
			[]choice{{lblDropUnavailable, "fix-drop-unavailable", ""}},
			[]choice{{lblItems, "items", ""}, {lblSwitchBackend, "backends", ""}, {lblReview, "preview", ""}},
		)
	}

	// Capability restrictions (e.g. metered speed on legacy backend).
	if reqErr.Code == control.CodeInvalid && hasDiag && len(diag.Restrictions) > 0 {
		sep := "；"
		if l == langEN {
			sep = "; "
		}
		text := "⛔ " + strings.Join(summarizeRestrictions(l, diag.Restrictions), sep)
		return b.card(ctx, sess, text,
			[]choice{{lblLightRun, "light-run", ""}, {lblSwitchBackend, "backends", ""}},
			[]choice{{lblReview, "preview", ""}},
		)
	}

	// Quota exceeded.
	if reqErr.Code == control.CodeQuotaExceeded {
		text := tr(l, "💳 额度不足，可减少节点或改做轻量检查")
		if quota, ok := reqErr.Details.(control.QuotaExceeded); ok {
			text = quotaExceededText(l, quota)
		}
		return b.card(ctx, sess, text,
			[]choice{{lblLightRun, "light-run", ""}, {lblFilter, "draft-options", ""}},
			[]choice{{lblSwitchBackend, "backends", ""}, {lblReview, "preview", ""}},
		)
	}

	// Speed duration or concurrency limit exceeded.
	if reqErr.Code == control.CodeInvalid {
		if speed, ok := reqErr.Details.(control.SpeedLimitExceeded); ok {
			return b.card(ctx, sess, speedExceededText(l, speed),
				[]choice{{lblResetParamsRun, "fix-reset-params", ""}},
				[]choice{{lblReview, "preview", ""}},
			)
		}
		if conc, ok := reqErr.Details.(control.ConcurrencyLimitExceeded); ok {
			return b.card(ctx, sess, concurrencyExceededText(l, conc),
				[]choice{{lblResetParamsRun, "fix-reset-params", ""}},
				[]choice{{lblReview, "preview", ""}},
			)
		}
	}

	return b.sessionErrorCard(ctx, sess, err)
}

// ---------------------------------------------------------------------------
// /preset and /style commands & interactive cards

func (b *Bot) handlePreset(ctx context.Context, sess *session, args string) error {
	if ok, err := b.requireUser(ctx, sess); !ok || err != nil {
		return err
	}
	trimmed := strings.TrimSpace(args)
	if trimmed == "" {
		return b.presetCard(ctx, sess, 0)
	}
	if strings.EqualFold(trimmed, "clear") || strings.EqualFold(trimmed, "reset") {
		if sess.GroupID == "" {
			if err := b.updateUserPrefs(ctx, sess.Actor, func(p *control.UserPreferences) {
				p.DefaultRuleID = ""
				p.DefaultItems = nil
				p.LastItems = nil
			}); err != nil {
				return b.sessionErrorCard(ctx, sess, err)
			}
		}
		sess.Items, sess.ItemsKnown = nil, false
		return b.presetCard(ctx, sess, 0)
	}
	cat, err := b.ctrl.LightCatalog(ctx, sess.Actor, sess.GroupID, catalogBackends(sess))
	if err != nil {
		return b.replySessionControlError(ctx, sess, err)
	}
	resolved := resolvePresetToken(cat, strings.TrimPrefix(trimmed, "#"))
	if !resolved.Found {
		return b.reply(ctx, sess.ChatID, trf(sess.lang, "❓ 未找到方案：%s · 发送 /preset 查看可用方案", esc(trimmed)))
	}
	if resolved.Kind == "quick" {
		if err := b.applyQuickPreset(ctx, sess, resolved.Quick); err != nil {
			return b.sessionErrorCard(ctx, sess, err)
		}
		return b.presetCard(ctx, sess, 0)
	}
	if err := b.applyDefaultRule(ctx, sess, resolved.Rule); err != nil {
		return b.sessionErrorCard(ctx, sess, err)
	}
	return b.presetCard(ctx, sess, 0)
}

func (b *Bot) applyQuickPreset(ctx context.Context, sess *session, qp control.QuickPreset) error {
	items := append([]string(nil), qp.Items...)
	sess.Items = items
	sess.ItemsKnown = true
	sess.ItemsModified = false
	if qp.SortBy != "" {
		sess.Params.SortBy = qp.SortBy
	}
	if sess.GroupID != "" {
		return nil
	}
	return b.updateUserPrefs(ctx, sess.Actor, func(p *control.UserPreferences) {
		p.DefaultRuleID = ""
		p.DefaultItems = items
		p.LastItems = items
		if qp.SortBy != "" {
			p.LastParams.SortBy = qp.SortBy
		}
	})
}

func (b *Bot) applyDefaultRule(ctx context.Context, sess *session, rule control.Rule) error {
	sess.Filter = rule.Filter
	sess.Items = append([]string(nil), rule.Items...)
	sess.ItemsKnown = true
	sess.ItemsModified = false
	sess.Backends = append([]string(nil), rule.Backends...)
	sess.Params = rule.Params
	if sess.Params.SortBy == "" {
		sess.Params.SortBy = rule.SortBy
	}
	if sess.GroupID != "" {
		return nil
	}
	return b.updateUserPrefs(ctx, sess.Actor, func(p *control.UserPreferences) {
		p.DefaultRuleID = rule.ID
		p.DefaultItems = nil
		p.LastBackends = append([]string(nil), rule.Backends...)
		p.LastItems = append([]string(nil), rule.Items...)
		p.LastFilter = rule.Filter
		p.LastParams = sess.Params
	})
}

const presetRulesPerPage = 6

func (b *Bot) presetCard(ctx context.Context, sess *session, offset int) error {
	sess.ItemsModified = false
	sess.BackendsModified = false
	cat, err := b.ctrl.LightCatalog(ctx, sess.Actor, sess.GroupID, catalogBackends(sess))
	if err != nil {
		return b.replySessionControlError(ctx, sess, err)
	}
	l := sess.lang
	prefs := cat.Preferences
	var rows [][]choice
	var quickRow []choice
	for _, qp := range cat.QuickPresets {
		mark := "○ "
		if prefs.DefaultRuleID == "" {
			activeItems := cat.DefaultItems
			if len(activeItems) == 0 {
				activeItems = prefs.LastItems
			}
			if (len(activeItems) == 0 && qp.ID == "full") || (len(activeItems) > 0 && equalStringSets(qp.Items, activeItems)) {
				mark = "✓ "
			}
		}
		quickRow = append(quickRow, choice{mark + tr(l, qp.Name), "preset-quick", qp.ID})
		if len(quickRow) == 2 {
			rows = append(rows, quickRow)
			quickRow = nil
		}
	}
	if len(quickRow) > 0 {
		rows = append(rows, quickRow)
	}
	if offset < 0 || offset >= len(cat.Rules) {
		offset = 0
	}
	var ruleRow []choice
	for _, r := range cat.Rules[offset:min(len(cat.Rules), offset+presetRulesPerPage)] {
		mark := "☆ "
		if prefs.DefaultRuleID == r.ID {
			mark = "★ "
		}
		ruleRow = append(ruleRow, choice{mark + r.Name, "preset-rule", r.ID})
		if len(ruleRow) == 2 {
			rows = append(rows, ruleRow)
			ruleRow = nil
		}
	}
	if len(ruleRow) > 0 {
		rows = append(rows, ruleRow)
	}
	var ruleNav []choice
	if offset > 0 {
		ruleNav = append(ruleNav, choice{lblPrevPage, "presets", strconv.Itoa(max(0, offset-presetRulesPerPage))})
	}
	if offset+presetRulesPerPage < len(cat.Rules) {
		ruleNav = append(ruleNav, choice{lblNextPage, "presets", strconv.Itoa(offset + presetRulesPerPage)})
	}
	if len(ruleNav) > 0 {
		rows = append(rows, ruleNav)
	}
	if hasActiveDraft(sess) {
		rows = append(rows, []choice{{lblItems, "items", ""}, {lblFilter, "draft-options", ""}}, []choice{{lblParams, "params", ""}})
		backLabel := lblBack
		if sess.ConfirmMode {
			backLabel = lblBackConfirm
		}
		backCmd := "current-preview"
		if sess.Input != nil {
			backCmd = "preview"
		}
		rows = append(rows, []choice{{backLabel, backCmd, ""}})
	} else {
		rows = append(rows, []choice{{lblItems, "items", ""}, {lblSavedPresets, "rules", ""}})
		rows = append(rows, []choice{{lblBackSettings, "settings", ""}, homeChoice()})
	}
	return b.card(ctx, sess, formatPresetCard(l, cat), rows...)
}

var commonHideColumns = []string{
	"protocol", "entry", "exit",
	"speed_max", "speed_series",
	engine.ItemTCPPing, engine.ItemHTTP, engine.ItemPacketLoss,
	engine.ItemDownload, engine.ItemUpload,
}

func (b *Bot) handleStyle(ctx context.Context, sess *session, args string) error {
	if ok, err := b.requireUser(ctx, sess); !ok || err != nil {
		return err
	}
	l := sess.lang
	trimmed := strings.TrimSpace(args)
	if trimmed == "" {
		return b.styleCard(ctx, sess)
	}
	fields := strings.Fields(trimmed)
	cmd := strings.ToLower(fields[0])
	rest := strings.TrimSpace(strings.TrimPrefix(trimmed, fields[0]))

	var mutate func(*model.ReportPreferences)
	switch cmd {
	case model.ReportThemeLight, model.ReportThemeDark, model.ReportThemeOcean, model.ReportThemePaper:
		theme := cmd
		mutate = func(rp *model.ReportPreferences) { rp.Theme = theme }
	case model.ReportStyleModern, model.ReportStyleClassic, model.ReportStyleMinimal:
		style := cmd
		mutate = func(rp *model.ReportPreferences) { rp.Style = style }
	case "style", "visual":
		v := strings.ToLower(strings.TrimSpace(rest))
		if v == "" || !model.ValidReportStyle(v) {
			return b.reply(ctx, sess.ChatID, "用法：/style style modern|classic|minimal")
		}
		mutate = func(rp *model.ReportPreferences) { rp.Style = v }
	case "mb/s", "mbs":
		mutate = func(rp *model.ReportPreferences) { rp.SpeedUnit = model.SpeedUnitMBs }
	case "mbps":
		mutate = func(rp *model.ReportPreferences) { rp.SpeedUnit = model.SpeedUnitMbps }
	case "unit", "speed_unit":
		v := strings.ToLower(strings.TrimSpace(rest))
		switch v {
		case "mb/s", "mbs":
			mutate = func(rp *model.ReportPreferences) { rp.SpeedUnit = model.SpeedUnitMBs }
		case "mbps":
			mutate = func(rp *model.ReportPreferences) { rp.SpeedUnit = model.SpeedUnitMbps }
		default:
			return b.reply(ctx, sess.ChatID, "用法：/style unit MB/s|Mbps")
		}
	case model.SingleNodeViewCard, model.SingleNodeViewTable:
		view := cmd
		mutate = func(rp *model.ReportPreferences) { rp.SingleNodeView = view }
	case "single", "single_node_view":
		v := strings.ToLower(strings.TrimSpace(rest))
		if v == "" || !model.ValidSingleNodeView(v) {
			return b.reply(ctx, sess.ChatID, "用法：/style single card|table")
		}
		mutate = func(rp *model.ReportPreferences) { rp.SingleNodeView = v }
	case "1x", "1":
		mutate = func(rp *model.ReportPreferences) { rp.Scale = 1 }
	case "2x", "2":
		mutate = func(rp *model.ReportPreferences) { rp.Scale = 2 }
	case "sort", "sort_by":
		v := strings.ToLower(strings.TrimSpace(rest))
		if v == "" || !model.ValidSortBy(v) {
			return b.reply(ctx, sess.ChatID, "用法：/style sort original|name|latency_asc|download_desc|upload_desc|unlocks_desc")
		}
		mutate = func(rp *model.ReportPreferences) { rp.SortBy = v }
	case "mask", "mask_ip":
		switch strings.ToLower(strings.TrimSpace(rest)) {
		case "on", "true", "1":
			v := true
			mutate = func(rp *model.ReportPreferences) { rp.MaskIP = &v }
		case "off", "false", "0":
			v := false
			mutate = func(rp *model.ReportPreferences) { rp.MaskIP = &v }
		default:
			return b.reply(ctx, sess.ChatID, "用法：/style mask on|off")
		}
	case "title":
		title := rest
		if strings.EqualFold(title, "clear") || title == "-" {
			title = ""
		}
		mutate = func(rp *model.ReportPreferences) { rp.Title = title }
	case "brand":
		brand := rest
		if strings.EqualFold(brand, "clear") || brand == "-" {
			brand = ""
		}
		mutate = func(rp *model.ReportPreferences) { rp.Brand = brand }
	case "footer":
		footer := rest
		if strings.EqualFold(footer, "clear") || footer == "-" {
			footer = ""
		}
		mutate = func(rp *model.ReportPreferences) { rp.Footer = footer }
	case "hide", "hide_columns":
		if rest == "" {
			return b.styleHideCard(ctx, sess)
		}
		switch strings.ToLower(rest) {
		case "none", "all", "show":
			mutate = func(rp *model.ReportPreferences) { rp.HideColumns = []string{} }
		case "clear", "reset", "-":
			mutate = func(rp *model.ReportPreferences) { rp.HideColumns = nil }
		default:
			cols := parseList(strings.Fields(rest))
			mutate = func(rp *model.ReportPreferences) { rp.HideColumns = cols }
		}
	case "page", "page_size":
		if rest == "" {
			return b.stylePageCard(ctx, sess)
		}
		if strings.EqualFold(rest, "auto") || strings.EqualFold(rest, "clear") || rest == "0" {
			mutate = func(rp *model.ReportPreferences) { rp.PageSize = 0 }
		} else {
			n, err := strconv.Atoi(rest)
			if err != nil || n < 0 || n > 500 {
				return b.reply(ctx, sess.ChatID, "❌ 每页节点数须为 0–500（0 为自动）")
			}
			mutate = func(rp *model.ReportPreferences) { rp.PageSize = n }
		}
	case "reset", "clear":
		mutate = func(rp *model.ReportPreferences) { *rp = model.ReportPreferences{} }
	default:
		return b.reply(ctx, sess.ChatID, "用法：/style light|dark|ocean|paper|modern|classic|minimal|MB/s|Mbps|card|table|2x|1x|sort [方式]|mask on|off|page [数]|hide [列]|brand [名]|title [文本]|footer [文本]|reset")
	}

	if err := b.updateUserPrefs(ctx, sess.Actor, func(p *control.UserPreferences) {
		mutate(&p.ReportPrefs)
	}); err != nil {
		return b.reply(ctx, sess.ChatID, trf(l, "❌ 样式设置无效：%s", esc(err.Error())))
	}
	return b.styleCard(ctx, sess)
}

func (b *Bot) styleCard(ctx context.Context, sess *session) error {
	l := sess.lang
	prefs, err := b.ctrl.GetUserPreferences(ctx, sess.Actor)
	if err != nil {
		return b.replySessionControlError(ctx, sess, err)
	}
	defaults, err := b.ctrl.LoadStoredReportDefaults(ctx)
	if err != nil {
		return b.replySessionControlError(ctx, sess, err)
	}
	eff := effectiveReportPrefs(prefs.ReportPrefs, defaults)
	mark := func(active bool, label string) string {
		if active {
			return "✓ " + tr(l, label)
		}
		return "○ " + tr(l, label)
	}
	maskLabel := "🛡 " + tr(l, "IP 脱敏：开")
	if eff.MaskIP != nil && !*eff.MaskIP {
		maskLabel = "🛡 " + tr(l, "IP 脱敏：关")
	}
	curTheme := model.NormalizeReportTheme(eff.Theme)
	curStyle := model.NormalizeReportStyle(eff.Style)
	curUnit := model.NormalizeSpeedUnit(eff.SpeedUnit)
	nextUnit := model.SpeedUnitMbps
	unitLabel := "⚡ " + tr(l, "单位：MB/s")
	if curUnit == model.SpeedUnitMbps {
		nextUnit = model.SpeedUnitMBs
		unitLabel = "⚡ " + tr(l, "单位：Mbps")
	}
	curSingle := model.NormalizeSingleNodeView(eff.SingleNodeView)
	nextSingle := model.SingleNodeViewTable
	singleLabel := "📋 " + tr(l, "单节点：详单卡片")
	if curSingle == model.SingleNodeViewTable {
		nextSingle = model.SingleNodeViewCard
		singleLabel = "📋 " + tr(l, "单节点：紧凑表格")
	}
	rows := [][]choice{
		{
			{mark(curTheme == model.ReportThemeLight, "浅色"), "style-theme", model.ReportThemeLight},
			{mark(curTheme == model.ReportThemeDark, "深色"), "style-theme", model.ReportThemeDark},
		},
		{
			{mark(curTheme == model.ReportThemeOcean, "潮汐青"), "style-theme", model.ReportThemeOcean},
			{mark(curTheme == model.ReportThemePaper, "暖纸白"), "style-theme", model.ReportThemePaper},
		},
		{
			{mark(curStyle == model.ReportStyleModern, "现代热力"), "style-visual", model.ReportStyleModern},
			{mark(curStyle == model.ReportStyleClassic, "经典饱满"), "style-visual", model.ReportStyleClassic},
			{mark(curStyle == model.ReportStyleMinimal, "克制极简"), "style-visual", model.ReportStyleMinimal},
		},
		{
			{unitLabel, "style-unit", nextUnit},
			{singleLabel, "style-single", nextSingle},
		},
		{
			{mark(eff.Scale != 1, "2x 高清"), "style-scale", "2"},
			{mark(eff.Scale == 1, "1x 标准"), "style-scale", "1"},
		},
		{
			{maskLabel, "style-mask", "toggle"},
			{lblStyleSort, "style-sort-menu", ""},
		},
		{
			{lblHideColumns, "style-hide", ""},
			{lblPageSize, "style-page", ""},
			{lblStyleText, "style-text", ""},
		},
	}
	nav := []choice{{lblResetDefault, "style-reset", ""}}
	if hasActiveDraft(sess) {
		backLabel := lblBack
		if sess.ConfirmMode {
			backLabel = lblBackConfirm
		}
		nav = append(nav, choice{backLabel, "current-preview", ""})
	} else {
		nav = append(nav, choice{lblSettings, "settings", ""}, homeChoice())
	}
	rows = append(rows, nav)
	return b.card(ctx, sess, formatStyleCard(l, eff), rows...)
}

func (b *Bot) styleSortCard(ctx context.Context, sess *session) error {
	l := sess.lang
	prefs, err := b.ctrl.GetUserPreferences(ctx, sess.Actor)
	if err != nil {
		return b.replySessionControlError(ctx, sess, err)
	}
	defaults, err := b.ctrl.LoadStoredReportDefaults(ctx)
	if err != nil {
		return b.replySessionControlError(ctx, sess, err)
	}
	eff := effectiveReportPrefs(prefs.ReportPrefs, defaults)
	mark := func(active bool, label string) string {
		if active {
			return "✓ " + tr(l, label)
		}
		return "○ " + tr(l, label)
	}
	rows := [][]choice{
		{
			{mark(eff.SortBy == "" || eff.SortBy == model.SortOriginal, "按原顺序"), "style-sort", model.SortOriginal},
			{mark(eff.SortBy == model.SortName, "按名称"), "style-sort", model.SortName},
		},
		{
			{mark(eff.SortBy == model.SortLatencyAsc, "延迟升序"), "style-sort", model.SortLatencyAsc},
			{mark(eff.SortBy == model.SortDownloadDesc, "下载降序"), "style-sort", model.SortDownloadDesc},
		},
		{
			{mark(eff.SortBy == model.SortUploadDesc, "上传降序"), "style-sort", model.SortUploadDesc},
			{mark(eff.SortBy == model.SortUnlocksDesc, "解锁数降序"), "style-sort", model.SortUnlocksDesc},
		},
		{{lblBackStyle, "style", ""}},
	}
	text := hb(tr(l, lblStyleSort)) + "\n<blockquote>" + fact(l, "当前", sortByLabel(l, eff.SortBy)) + "</blockquote>\n" +
		tr(l, "选择节点在 PNG 报告中的排列顺序，选择后立即生效。")
	return b.card(ctx, sess, text, rows...)
}

func (b *Bot) styleTextCard(ctx context.Context, sess *session) error {
	l := sess.lang
	prefs, err := b.ctrl.GetUserPreferences(ctx, sess.Actor)
	if err != nil {
		return b.replySessionControlError(ctx, sess, err)
	}
	defaults, err := b.ctrl.LoadStoredReportDefaults(ctx)
	if err != nil {
		return b.replySessionControlError(ctx, sess, err)
	}
	eff := effectiveReportPrefs(prefs.ReportPrefs, defaults)
	valOrDef := func(v string) string {
		if strings.TrimSpace(v) == "" {
			return tr(l, "默认")
		}
		return esc(v)
	}
	summary := []string{
		fact(l, "标题", valOrDef(eff.Title)),
		fact(l, "品牌", valOrDef(eff.Brand)),
		fact(l, "页脚", valOrDef(eff.Footer)),
	}
	rows := [][]choice{
		{{lblStyleTitle, "style-title", ""}, {lblStyleBrand, "style-brand", ""}},
		{{lblStyleFooter, "style-footer", ""}},
		{{lblBackStyle, "style", ""}},
	}
	text := hb(tr(l, lblStyleText)) + "\n<blockquote>" + strings.Join(summary, "\n") + "</blockquote>\n" +
		tr(l, "选择要自定义的报告文案，留空则沿用实例默认设置。")
	return b.card(ctx, sess, text, rows...)
}

func (b *Bot) styleHideCard(ctx context.Context, sess *session) error {
	l := sess.lang
	prefs, err := b.ctrl.GetUserPreferences(ctx, sess.Actor)
	if err != nil {
		return b.replySessionControlError(ctx, sess, err)
	}
	defaults, err := b.ctrl.LoadStoredReportDefaults(ctx)
	if err != nil {
		return b.replySessionControlError(ctx, sess, err)
	}
	eff := effectiveReportPrefs(prefs.ReportPrefs, defaults)
	var rows [][]choice
	var row []choice
	for _, col := range commonHideColumns {
		mark := "○ "
		if slices.Contains(eff.HideColumns, col) {
			mark = "✓ "
		}
		row = append(row, choice{mark + hideColumnLabel(l, col), "style-hide-toggle", col})
		if len(row) == 2 {
			rows, row = append(rows, row), nil
		}
	}
	if len(row) > 0 {
		rows = append(rows, row)
	}
	rows = append(rows, []choice{{lblShowAll, "style-hide-clear", ""}, {lblBackStyle, "style", ""}})
	cur := tr(l, "无")
	if len(eff.HideColumns) > 0 {
		labels := make([]string, len(eff.HideColumns))
		for i, col := range eff.HideColumns {
			labels[i] = esc(hideColumnLabel(l, col))
		}
		cur = listJoin(l, labels)
	}
	text := hb(tr(l, lblHideColumns)) + "\n<blockquote>" + fact(l, "已隐藏", cur) + "</blockquote>\n" + tr(l, "勾选的列不会出现在 PNG 报告中。")
	return b.card(ctx, sess, text, rows...)
}

func (b *Bot) stylePageCard(ctx context.Context, sess *session) error {
	l := sess.lang
	prefs, err := b.ctrl.GetUserPreferences(ctx, sess.Actor)
	if err != nil {
		return b.replySessionControlError(ctx, sess, err)
	}
	defaults, err := b.ctrl.LoadStoredReportDefaults(ctx)
	if err != nil {
		return b.replySessionControlError(ctx, sess, err)
	}
	eff := effectiveReportPrefs(prefs.ReportPrefs, defaults)
	mark := func(active bool, label string) string {
		if active {
			return "✓ " + label
		}
		return "○ " + label
	}
	rows := [][]choice{
		{
			{mark(eff.PageSize == 0, tr(l, "自动（单图）")), "style-set-page", "0"},
			{mark(eff.PageSize == 15, "15"), "style-set-page", "15"},
			{mark(eff.PageSize == 25, "25"), "style-set-page", "25"},
		},
		{
			{mark(eff.PageSize == 50, "50"), "style-set-page", "50"},
			{mark(eff.PageSize == 100, "100"), "style-set-page", "100"},
			{lblBackStyle, "style", ""},
		},
	}
	cur := tr(l, "自动（单图合并）")
	if eff.PageSize > 0 {
		cur = trf(l, "%d 个/页", eff.PageSize)
	}
	text := hb(tr(l, lblPageSize)) + "\n<blockquote>" + fact(l, "当前", cur) + "</blockquote>\n" + trf(l, "默认合并为单张长图直出；也可发送 %s 设定分页（0–500）。", hcode("/style page 30"))
	return b.card(ctx, sess, text, rows...)
}

func (b *Bot) ensureOffered(ctx context.Context, s *session) error {
	if isStandaloneSession(s) {
		reqBackends := catalogBackends(s)
		if s.BackendsModified {
			reqBackends = s.Backends
		}
		cat, err := b.ctrl.LightCatalog(ctx, s.Actor, s.GroupID, reqBackends)
		if err != nil {
			return err
		}
		s.Offered = append([]model.TestItem(nil), cat.Items...)
		if !s.BackendsModified {
			s.Backends = filterKnownBackends(cat.DefaultBackendsPinned, cat.Backends)
		}
		if !s.ItemsModified {
			hydrateItemsFromCatalog(s, cat)
		}
		return nil
	}
	if len(s.Offered) > 0 {
		return nil
	}
	cat, err := b.ctrl.LightCatalog(ctx, s.Actor, s.GroupID, s.Backends)
	if err != nil {
		return err
	}
	s.Offered = append([]model.TestItem(nil), cat.Items...)
	if !s.ItemsKnown && s.GroupID == "" && len(cat.DefaultItems) > 0 {
		s.Items = intersectAvailable(cat.DefaultItems, s.Offered)
		s.ItemsKnown = true
	} else if !s.ItemsKnown && s.Items == nil {
		var enabled []string
		for _, it := range s.Offered {
			if it.Enabled {
				enabled = append(enabled, it.ID)
			}
		}
		s.Items = enabled
	}
	return nil
}

// formatCardBackTarget returns the command to navigate back to from standalone
// configuration cards.
func backCommandFor(s *session) (label, cmd string) {
	if hasActiveDraft(s) {
		if s.ConfirmMode {
			return lblBackConfirm, "current-preview"
		}
		return lblBack, "current-preview"
	}
	return lblHome, "home"
}
