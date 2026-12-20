package control

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/tideecho/tideecho/internal/diagnostics"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/report"
)

// UserPreferences stores cross-client (Web, Mini App, Telegram Bot) testing
// and report appearance preferences per canonical user account.
type UserPreferences struct {
	DefaultRuleID   string                  `json:"default_rule_id,omitempty"`
	DefaultItems    []string                `json:"default_items,omitempty"`
	DefaultBackends []string                `json:"default_backends,omitempty"`
	LastBackends    []string                `json:"last_backends,omitempty"`
	LastItems       []string                `json:"last_items,omitempty"`
	LastFilter      model.Filter            `json:"last_filter,omitempty"`
	LastParams      Params                  `json:"last_params,omitempty"`
	ReportPrefs     model.ReportPreferences `json:"report_prefs,omitempty"`
	UpdatedAt       time.Time               `json:"updated_at,omitempty"`
}

// Backend selection modes reported by CatalogView and used to enforce explicit
// selection when multiple online backends exist without a pinned default.
const (
	BackendSelectionAutoSingle     = "auto_single"
	BackendSelectionPinned         = "pinned"
	BackendSelectionManualRequired = "manual_required"
	BackendSelectionNone           = "none"

	DefaultItemsSourceCustom = "custom"
	DefaultItemsSourceRule   = "rule"
	DefaultItemsSourcePreset = "preset"
)

// QuickPreset describes a built-in one-click test combination exposed by
// GET /v1/catalog alongside user/group saved rules.
type QuickPreset struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Items       []string `json:"items"`
	SortBy      string   `json:"sort_by,omitempty"`
}

// CatalogView is the side-effect-free initialization payload for the single-page
// direct-launch workbench and Telegram menus (GET /v1/catalog).
type CatalogView struct {
	GroupID               string                       `json:"group_id,omitempty"`
	Backends              []BackendView                `json:"backends"`
	DefaultBackends       []string                     `json:"default_backends"`
	DefaultBackendsPinned []string                     `json:"default_backends_pinned"`
	BackendSelectionMode  string                       `json:"backend_selection_mode"`
	DefaultItems          []string                     `json:"default_items"`
	DefaultItemsSource    string                       `json:"default_items_source"`
	Items                 []model.TestItem             `json:"items"`
	BackendItems          map[string]map[string]string `json:"backend_items"`
	BackendSpeed          map[string]SpeedEffective    `json:"backend_speed,omitempty"`
	Speed                 SpeedSummary                 `json:"speed"`
	MaxConcurrency        map[string]int               `json:"max_concurrency"`
	DefaultParams         Params                       `json:"default_params"`
	QuickPresets          []QuickPreset                `json:"quick_presets"`
	Rules                 []Rule                       `json:"rules"`
	Preferences           UserPreferences              `json:"preferences"`
	ReportDefaults        model.ReportPreferences      `json:"report_defaults"`
	GroupReportPrefs      *model.ReportPreferences     `json:"group_report_prefs,omitempty"`
	Usage                 UsageView                    `json:"usage"`
	RetentionDays         int                          `json:"retention_days"`
	// MaxBackends is the instance limit of backends one test may select.
	MaxBackends int `json:"max_backends"`
	// BackendState is a read-only diagnosis of why the space has no usable
	// backend (see CatalogBackendState). It never names hidden backends.
	BackendState CatalogBackendState `json:"backend_state"`
}

// CatalogBackendState explains whether a space has an online backend the
// actor may use and, when it has none, why.
type CatalogBackendState string

const (
	// CatalogBackendsOK: at least one visible backend is online.
	CatalogBackendsOK CatalogBackendState = "ok"
	// CatalogBackendsUnallocated: the instance grant of the group has no
	// backend (group spaces only).
	CatalogBackendsUnallocated CatalogBackendState = "unallocated"
	// CatalogBackendsNotEnabled: the group is granted backends but the group
	// policy enables none of them (group spaces only). It depends only on the
	// group policy, never on what the actor may see.
	CatalogBackendsNotEnabled CatalogBackendState = "not_enabled"
	// CatalogBackendsOffline: the space has backends, but none the actor may
	// use is online. That covers enabled backends that are all offline, enabled
	// backends that are all hidden from this actor (shown as unavailable
	// without naming them), and a personal space with no visible backend.
	CatalogBackendsOffline CatalogBackendState = "offline"
)

// catalogBackendState derives CatalogBackendState for one space. online
// reports whether any backend the actor may use is online. In a group space
// not_enabled is decided from the group policy restricted to the allocation,
// not from the actor's visible list, so hidden backends enabled by the group
// admin are reported as offline/unavailable rather than "not enabled".
func catalogBackendState(groupID string, g Group, online bool) CatalogBackendState {
	switch {
	case online:
		return CatalogBackendsOK
	case groupID == "":
		return CatalogBackendsOffline
	case len(g.Backends) == 0:
		return CatalogBackendsUnallocated
	}
	for _, id := range g.Policy.Backends {
		if slices.Contains(g.Backends, id) {
			return CatalogBackendsOffline
		}
	}
	return CatalogBackendsNotEnabled
}

func (c *Controller) resolvePreferenceActor(ctx context.Context, actor string) (string, bool, error) {
	actor = strings.TrimSpace(actor)
	if actor == "" {
		return "", false, &RequestError{Code: CodeUnauthorized, Message: "authentication required"}
	}
	if u, err := c.store.loadUser(actor); err == nil {
		return u.ID, u.Role == RoleAdmin, nil
	} else if !IsCode(err, CodeNotFound) {
		return "", false, err
	}
	if validTelegramID(actor) {
		resolved, err := c.ResolveTelegram(ctx, actor)
		if err != nil {
			return "", false, err
		}
		if u, err := c.store.loadUser(resolved); err == nil {
			return u.ID, u.Role == RoleAdmin, nil
		}
		return resolved, false, nil
	}
	return "", false, &RequestError{Code: CodeUnauthorized, Message: "unknown user"}
}

func validLatencyThresholds(vals []int) bool {
	if len(vals) < model.MinCustomThresholds || len(vals) > model.MaxCustomThresholds {
		return false
	}
	for i, v := range vals {
		if v <= 0 || v > 60000 {
			return false
		}
		if i > 0 && v <= vals[i-1] {
			return false
		}
	}
	return true
}

func validSpeedThresholds(vals []float64) bool {
	if len(vals) < model.MinCustomThresholds || len(vals) > model.MaxCustomThresholds {
		return false
	}
	for i, v := range vals {
		if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 || v > 100000 {
			return false
		}
		if i > 0 && v <= vals[i-1] {
			return false
		}
	}
	return true
}

func sanitizeStoredReportPrefs(p model.ReportPreferences) model.ReportPreferences {
	p = p.Normalized()
	if !model.ValidReportTheme(p.Theme) {
		p.Theme = ""
	}
	if !model.ValidReportStyle(p.Style) {
		p.Style = ""
	}
	if !model.ValidSpeedUnit(p.SpeedUnit) {
		p.SpeedUnit = ""
	}
	if !model.ValidSingleNodeView(p.SingleNodeView) {
		p.SingleNodeView = ""
	}
	if !model.ValidReportViewMode(p.ViewMode) {
		p.ViewMode = ""
	}
	if !model.ValidSortBy(p.SortBy) {
		p.SortBy = ""
	}
	if !model.ValidReportColorPreset(p.ColorPreset) {
		p.ColorPreset = ""
	}
	if !model.ValidReportLatencyColor(p.LatencyColor) {
		p.LatencyColor = ""
	}
	if !model.ValidReportSpeedColor(p.SpeedColor) {
		p.SpeedColor = ""
	}
	if !model.ValidScaleTiers(p.ScaleTiers) {
		p.ScaleTiers = 0
	}
	if len(p.LatencyThresholds) > 0 && !validLatencyThresholds(p.LatencyThresholds) {
		p.LatencyThresholds = nil
	}
	if len(p.SpeedThresholds) > 0 && !validSpeedThresholds(p.SpeedThresholds) {
		p.SpeedThresholds = nil
	}
	if p.Scale != 0 && p.Scale != 1 && p.Scale != 2 {
		p.Scale = 0
	}
	if p.PageSize < 0 || p.PageSize > 500 {
		p.PageSize = 0
	}
	if p.WatermarkOpacity < 0 || p.WatermarkOpacity > model.MaxWatermarkOpacity {
		p.WatermarkOpacity = 0
	}
	return p
}

func (c *Controller) loadUserPreferencesByID(ctx context.Context, userID string) (UserPreferences, error) {
	var (
		raw       string
		updatedAt int64
	)
	err := c.store.reader().QueryRowContext(ctx, "SELECT prefs_json, updated_at FROM user_preferences WHERE user_id = ?", userID).Scan(&raw, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return UserPreferences{}, nil
	}
	if err != nil {
		return UserPreferences{}, err
	}
	var prefs UserPreferences
	if err := json.Unmarshal([]byte(raw), &prefs); err != nil {
		return UserPreferences{}, err
	}
	prefs.ReportPrefs = sanitizeStoredReportPrefs(prefs.ReportPrefs)
	if updatedAt > 0 {
		prefs.UpdatedAt = time.Unix(0, updatedAt)
	}
	return prefs, nil
}

// GetUserPreferences returns the caller's saved cross-client preferences.
func (c *Controller) GetUserPreferences(ctx context.Context, actor string) (UserPreferences, error) {
	userID, admin, err := c.resolvePreferenceActor(ctx, actor)
	if err != nil {
		return UserPreferences{}, err
	}
	prefs, err := c.loadUserPreferencesByID(ctx, userID)
	if err != nil || admin {
		return prefs, err
	}
	return c.hideFromPreferences(prefs)
}

func cleanStringList(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func pruneUserPreferencesBackendTx(ctx context.Context, tx *sql.Tx, backendID string, now time.Time) error {
	rows, err := tx.QueryContext(ctx, `SELECT user_id, prefs_json FROM user_preferences`)
	if err != nil {
		return err
	}
	type prefRow struct {
		userID string
		raw    string
	}
	var all []prefRow
	for rows.Next() {
		var r prefRow
		if err := rows.Scan(&r.userID, &r.raw); err != nil {
			rows.Close()
			return err
		}
		all = append(all, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	drop := func(list []string) ([]string, bool) {
		if len(list) == 0 {
			return list, false
		}
		out := make([]string, 0, len(list))
		for _, id := range list {
			if id != backendID {
				out = append(out, id)
			}
		}
		if len(out) == len(list) {
			return list, false
		}
		if len(out) == 0 {
			return nil, true
		}
		return out, true
	}

	for _, r := range all {
		var prefs UserPreferences
		if err := json.Unmarshal([]byte(r.raw), &prefs); err != nil {
			return err
		}
		var changedDefault, changedLast bool
		prefs.DefaultBackends, changedDefault = drop(prefs.DefaultBackends)
		prefs.LastBackends, changedLast = drop(prefs.LastBackends)
		if !changedDefault && !changedLast {
			continue
		}
		prefs.UpdatedAt = now
		updated, err := json.Marshal(prefs)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE user_preferences SET prefs_json = ?, updated_at = ? WHERE user_id = ?`,
			string(updated), now.UnixNano(), r.userID); err != nil {
			return err
		}
	}
	return nil
}

func (c *Controller) validateDefaultItems(ctx context.Context, items []string) ([]string, error) {
	cleaned := cleanStringList(items)
	if len(cleaned) == 0 {
		return nil, nil
	}
	sel, unavailable, err := c.buildSelectionFrom(ctx, cleaned, nil, false)
	if err != nil {
		return nil, err
	}
	if len(unavailable) > 0 {
		return nil, requestError(CodeInvalid, "unknown or disabled test item: %s", strings.Join(unavailable, ", "))
	}
	return sel.Selected, nil
}

// SaveUserPreferences validates and persists cross-client user preferences.
func (c *Controller) SaveUserPreferences(ctx context.Context, actor string, in UserPreferences) (UserPreferences, error) {
	userID, admin, err := c.resolvePreferenceActor(ctx, actor)
	if err != nil {
		return UserPreferences{}, err
	}
	if err := in.LastFilter.Validate(); err != nil {
		return UserPreferences{}, requestError(CodeInvalid, "invalid filter: %s", err.Error())
	}
	in.LastParams.Diagnostic = ""
	in.LastParams.DiagnosticRevision = ""
	if err := validateParams(in.LastParams); err != nil {
		return UserPreferences{}, err
	}
	if err := in.ReportPrefs.Validate(); err != nil {
		return UserPreferences{}, requestError(CodeInvalid, "invalid report preferences: %s", err.Error())
	}
	in.DefaultRuleID = strings.TrimSpace(in.DefaultRuleID)
	if in.DefaultRuleID != "" {
		if _, err := c.visibleRule(ctx, actor, in.DefaultRuleID); err != nil {
			return UserPreferences{}, err
		}
	}
	in.DefaultItems, err = c.validateDefaultItems(ctx, in.DefaultItems)
	if err != nil {
		return UserPreferences{}, err
	}
	in.DefaultBackends = cleanStringList(in.DefaultBackends)
	if len(in.DefaultBackends) > 0 {
		in.DefaultBackends, err = c.authorizeBackends(ctx, userID, Group{}, in.DefaultBackends)
		if err != nil {
			return UserPreferences{}, err
		}
	}
	in.LastBackends, err = c.usableLastBackends(ctx, cleanStringList(in.LastBackends), admin)
	if err != nil {
		return UserPreferences{}, err
	}
	in.LastItems = cleanStringList(in.LastItems)
	in.ReportPrefs = in.ReportPrefs.Normalized()
	in.LastParams.SortBy = strings.ToLower(strings.TrimSpace(in.LastParams.SortBy))
	now := c.now()
	in.UpdatedAt = now

	raw, err := json.Marshal(in)
	if err != nil {
		return UserPreferences{}, err
	}
	if _, err := c.store.db.ExecContext(ctx, `INSERT INTO user_preferences(user_id, prefs_json, updated_at) VALUES(?, ?, ?)
		ON CONFLICT(user_id) DO UPDATE SET prefs_json = excluded.prefs_json, updated_at = excluded.updated_at`,
		userID, string(raw), now.UnixNano()); err != nil {
		return UserPreferences{}, err
	}
	return in, nil
}

// ResolveReportOptions merges report rendering options in strict precedence:
// Query override > User report_prefs > Instance report_defaults > Built-in defaults (2x light).
func (c *Controller) ResolveReportOptions(ctx context.Context, actor string, query model.ReportPreferences) (report.Options, error) {
	return c.ResolveScopedReportOptions(ctx, actor, "", "", query)
}

// ResolveScopedReportPreferences merges report preferences for a personal or
// group-scoped task in strict precedence:
//   - Group task (groupID != ""): Query override > Task explicit SortBy > Group policy.report_prefs > Instance report_defaults > Built-in defaults.
//   - Personal / DM task (groupID == ""): Query override > Task explicit SortBy > User report_prefs > Instance report_defaults > Built-in defaults.
func (c *Controller) ResolveScopedReportPreferences(ctx context.Context, actor, groupID, taskSortBy string, query model.ReportPreferences) (model.ReportPreferences, error) {
	if err := query.Validate(); err != nil {
		return model.ReportPreferences{}, requestError(CodeInvalid, "invalid report query: %s", err.Error())
	}
	merged := model.DefaultReportPreferences()
	if inst, err := c.LoadStoredReportDefaults(ctx); err == nil {
		merged = merged.Merge(inst)
	} else {
		return model.ReportPreferences{}, err
	}
	groupID = strings.TrimSpace(groupID)
	if groupID != "" {
		g, err := c.Group(ctx, groupID)
		if err != nil && !IsCode(err, CodeNotFound) {
			return model.ReportPreferences{}, err
		}
		if err == nil && g.Policy.ReportPrefs != nil {
			merged = merged.Merge(sanitizeStoredReportPrefs(*g.Policy.ReportPrefs))
		}
	} else if strings.TrimSpace(actor) != "" {
		userID, _, err := c.resolvePreferenceActor(ctx, actor)
		if err != nil {
			return model.ReportPreferences{}, err
		}
		userPrefs, err := c.loadUserPreferencesByID(ctx, userID)
		if err != nil {
			return model.ReportPreferences{}, err
		}
		merged = merged.Merge(userPrefs.ReportPrefs)
	}
	if taskSort := strings.ToLower(strings.TrimSpace(taskSortBy)); taskSort != "" && model.ValidSortBy(taskSort) {
		merged = merged.Merge(model.ReportPreferences{SortBy: taskSort})
	}
	merged = merged.Merge(query)
	return merged, nil
}

// ResolveScopedReportOptions converts ResolveScopedReportPreferences into
// renderer Options.
func (c *Controller) ResolveScopedReportOptions(ctx context.Context, actor, groupID, taskSortBy string, query model.ReportPreferences) (report.Options, error) {
	merged, err := c.ResolveScopedReportPreferences(ctx, actor, groupID, taskSortBy, query)
	if err != nil {
		return report.Options{}, err
	}
	return report.OptionsFromPreferences(merged), nil
}

// ResolveTaskReportPreferences merges report preferences for a personal task in
// strict precedence:
// Query override > Task explicit SortBy > User report_prefs > Instance report_defaults > Built-in defaults (2x light).
func (c *Controller) ResolveTaskReportPreferences(ctx context.Context, actor, taskSortBy string, query model.ReportPreferences) (model.ReportPreferences, error) {
	return c.ResolveScopedReportPreferences(ctx, actor, "", taskSortBy, query)
}

// ResolveTaskReportOptions merges report rendering options for a personal task
// in strict precedence:
// Query override > Task explicit SortBy > User report_prefs > Instance report_defaults > Built-in defaults (2x light).
func (c *Controller) ResolveTaskReportOptions(ctx context.Context, actor, taskSortBy string, query model.ReportPreferences) (report.Options, error) {
	return c.ResolveScopedReportOptions(ctx, actor, "", taskSortBy, query)
}

// usableLastBackends keeps the remembered backends the user may still select:
// existing, visible to them and at most the instance limit. Others are
// dropped silently so a stale or hidden choice never resurfaces.
func (c *Controller) usableLastBackends(ctx context.Context, ids []string, admin bool) ([]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	settings, err := loadTaskSettings(ctx, c.store.reader())
	if err != nil {
		return nil, err
	}
	var out []string
	for _, id := range ids {
		if len(out) >= settings.MaxBackends {
			break
		}
		b, err := c.store.loadBackend(id)
		if err != nil {
			if IsCode(err, CodeNotFound) {
				continue
			}
			return nil, err
		}
		if b.Hidden && !admin {
			continue
		}
		out = append(out, id)
	}
	return out, nil
}

// resolveDefaultBackends enforces the explicit multi-backend selection policy:
//   - 0 visible online backends  -> [], mode "none"
//   - 1 visible online backend   -> [onlyOnline], mode "auto_single"
//   - >= 2 visible online        -> online subset of pinned (up to maxBackends)
//     with mode "pinned", OR [] with mode "manual_required" when unpinned or all
//     pinned backends are offline.
//
// It never silently falls back to LastBackends or alphabetical first backend
// when multiple online backends are available.
func resolveDefaultBackends(visible []BackendView, pinned []string, maxBackends int) ([]string, []string, string) {
	if maxBackends < 1 {
		maxBackends = DefaultMaxBackends
	}
	visibleSet := make(map[string]bool, len(visible))
	onlineSet := make(map[string]bool, len(visible))
	var onlineIDs []string
	for _, b := range visible {
		visibleSet[b.ID] = true
		if b.State != model.BackendOffline {
			onlineSet[b.ID] = true
			onlineIDs = append(onlineIDs, b.ID)
		}
	}
	visiblePinned := make([]string, 0, len(pinned))
	seenPinned := make(map[string]bool, len(pinned))
	for _, id := range pinned {
		id = strings.TrimSpace(id)
		if id == "" || seenPinned[id] || !visibleSet[id] {
			continue
		}
		seenPinned[id] = true
		visiblePinned = append(visiblePinned, id)
	}
	switch len(onlineIDs) {
	case 0:
		return []string{}, visiblePinned, BackendSelectionNone
	case 1:
		return []string{onlineIDs[0]}, visiblePinned, BackendSelectionAutoSingle
	default:
		pinnedOnline := make([]string, 0, min(len(visiblePinned), maxBackends))
		for _, id := range visiblePinned {
			if onlineSet[id] {
				pinnedOnline = append(pinnedOnline, id)
				if len(pinnedOnline) >= maxBackends {
					break
				}
			}
		}
		if len(pinnedOnline) > 0 {
			return pinnedOnline, visiblePinned, BackendSelectionPinned
		}
		return []string{}, visiblePinned, BackendSelectionManualRequired
	}
}

// resolveDefaultItems determines the space's default test items with strict
// personal/group isolation:
//   - Personal space: prefs.DefaultItems -> prefs.DefaultRuleID / personal is_default rule -> prefs.LastItems -> fast preset.
//   - Group space:    g.Policy.DefaultItems -> group is_default rule -> fast preset (never reads personal prefs/rules).
func resolveDefaultItems(groupID string, g Group, prefs UserPreferences, rules []Rule, items []model.TestItem, presets []QuickPreset) ([]string, string) {
	enabledSet := make(map[string]bool, len(items))
	for _, it := range items {
		if it.Enabled {
			enabledSet[it.ID] = true
		}
	}
	filterEnabled := func(ids []string) []string {
		out := make([]string, 0, len(ids))
		seen := make(map[string]bool, len(ids))
		for _, id := range ids {
			id = strings.TrimSpace(id)
			if id == "" || seen[id] || !enabledSet[id] {
				continue
			}
			seen[id] = true
			out = append(out, id)
		}
		return out
	}

	if groupID != "" {
		if len(g.Policy.DefaultItems) > 0 {
			if got := filterEnabled(g.Policy.DefaultItems); len(got) > 0 {
				return got, DefaultItemsSourceCustom
			}
		}
		for _, r := range rules {
			if r.GroupID == groupID && r.IsDefault {
				if got := filterEnabled(r.Items); len(got) > 0 {
					return got, DefaultItemsSourceRule
				}
			}
		}
	} else {
		if len(prefs.DefaultItems) > 0 {
			if got := filterEnabled(prefs.DefaultItems); len(got) > 0 {
				return got, DefaultItemsSourceCustom
			}
		}
		if prefs.DefaultRuleID != "" {
			for _, r := range rules {
				if r.GroupID == "" && r.ID == prefs.DefaultRuleID {
					if got := filterEnabled(r.Items); len(got) > 0 {
						return got, DefaultItemsSourceRule
					}
				}
			}
		}
		for _, r := range rules {
			if r.GroupID == "" && r.IsDefault {
				if got := filterEnabled(r.Items); len(got) > 0 {
					return got, DefaultItemsSourceRule
				}
			}
		}
		if len(prefs.LastItems) > 0 {
			if got := filterEnabled(prefs.LastItems); len(got) > 0 {
				return got, DefaultItemsSourceCustom
			}
		}
	}

	for _, preset := range presets {
		if preset.ID == "fast" {
			if got := filterEnabled(preset.Items); len(got) > 0 {
				return got, DefaultItemsSourcePreset
			}
			break
		}
	}
	for _, preset := range presets {
		if got := filterEnabled(preset.Items); len(got) > 0 {
			return got, DefaultItemsSourcePreset
		}
	}
	return []string{}, DefaultItemsSourcePreset
}

func (c *Controller) buildQuickPresets(items []model.TestItem) []QuickPreset {
	enabled := make(map[string]bool, len(items))
	var serviceIDs []string
	// Never nil: an empty space must serialize "items": [] for every preset.
	allEnabled := []string{}
	for _, it := range items {
		if !it.Enabled {
			continue
		}
		enabled[it.ID] = true
		allEnabled = append(allEnabled, it.ID)
		if it.Category == engine.CategoryService || it.Kind == model.MetricService {
			serviceIDs = append(serviceIDs, it.ID)
		}
	}
	filterEnabled := func(ids ...string) []string {
		out := make([]string, 0, len(ids))
		seen := make(map[string]bool, len(ids))
		for _, id := range ids {
			if enabled[id] && !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
		}
		return out
	}

	fastItems := filterEnabled(engine.ItemTCPPing, engine.ItemHTTP, engine.ItemPacketLoss, engine.ItemExitIP)
	unlockItems := filterEnabled(append([]string{engine.ItemTCPPing, engine.ItemExitIP}, serviceIDs...)...)
	speedItems := filterEnabled(engine.ItemTCPPing, engine.ItemDownload, engine.ItemUpload, engine.ItemExitIP)
	uspeedItems := []string{}
	if enabled[engine.ItemUpload] {
		uspeedItems = filterEnabled(engine.ItemTCPPing, engine.ItemUpload, engine.ItemExitIP)
	}
	// Entry resolution is part of the topology preset whenever it is
	// available: without it a domain entry has no region or ASN.
	topologyItems := filterEnabled(engine.ItemNodeEntry, engine.ItemExitIP, engine.ItemExitV4, engine.ItemExitV6, engine.ItemDNSRegion)

	return []QuickPreset{
		{
			ID:          "fast",
			Name:        "极速连通",
			Description: "TCP/HTTP 延迟、丢包与出口地区，低流量秒出结果",
			Items:       fastItems,
			SortBy:      model.SortLatencyAsc,
		},
		{
			ID:          "unlock",
			Name:        "全量解锁",
			Description: "延迟、出口地区与全部已启用流媒体/AI 及自定义服务解锁探测",
			Items:       unlockItems,
			SortBy:      model.SortUnlocksDesc,
		},
		{
			ID:          "speed",
			Name:        "带宽测速",
			Description: "延迟、下载与上传吞吐测速及出口地区",
			Items:       speedItems,
			SortBy:      model.SortDownloadDesc,
		},
		{
			ID:          "uspeed",
			Name:        "上传测速",
			Description: "延迟、上传吞吐测速及出口地区（需后端启用上传目标）",
			Items:       uspeedItems,
			SortBy:      model.SortUploadDesc,
		},
		{
			ID:          "topology",
			Name:        "拓扑分析",
			Description: "入口解析、出口 IPv4/IPv6 与 DNS 地区，生成入口与出口的地区、ASN 与组织归属",
			Items:       topologyItems,
			SortBy:      model.SortOriginal,
		},
		{
			ID:          "full",
			Name:        "全量综合",
			Description: "执行当前后端已启用的全部检测项",
			Items:       allEnabled,
			SortBy:      model.SortOriginal,
		},
	}
}

// Catalog returns the side-effect-free initialization state for one scope:
// visible backends, default online backends, offered test items (including
// enabled custom probes), per-backend availability, speed and concurrency
// limits, quick presets, saved rules, user preferences, report defaults and
// quota usage.
func (c *Controller) Catalog(ctx context.Context, actor, groupID string, backendIDs []string) (CatalogView, error) {
	return c.buildCatalog(ctx, actor, groupID, backendIDs, true, true)
}

// LightCatalog returns the same initialization state as Catalog while skipping
// the monthly Usage() ledger scan and reusing a single scopeActor check and
// cached item availability. Intended for high-frequency Telegram interactions.
func (c *Controller) LightCatalog(ctx context.Context, actor, groupID string, backendIDs []string) (CatalogView, error) {
	return c.buildCatalog(ctx, actor, groupID, backendIDs, false, true)
}

// LightCatalogBasic returns the same initialization state as LightCatalog
// while also skipping per-backend diagnostic capability RPCs. Ideal for
// Telegram card creation and validation paths that do not render diagnostics.
func (c *Controller) LightCatalogBasic(ctx context.Context, actor, groupID string, backendIDs []string) (CatalogView, error) {
	return c.buildCatalog(ctx, actor, groupID, backendIDs, false, false)
}

func (c *Controller) buildCatalog(ctx context.Context, actor, groupID string, backendIDs []string, includeUsage, includeDiagnostics bool) (CatalogView, error) {
	canonicalActor, g, groupAdmin, err := c.scopeActorWithRole(ctx, actor, groupID, false)
	if err != nil {
		return CatalogView{}, err
	}
	if len(backendIDs) > 0 {
		backendIDs, err = c.authorizeBackends(ctx, canonicalActor, g, backendIDs)
		if err != nil {
			return CatalogView{}, err
		}
	}
	taskSettings, err := loadTaskSettings(ctx, c.store.reader())
	if err != nil {
		return CatalogView{}, err
	}

	prefs, err := c.loadUserPreferencesByID(ctx, canonicalActor)
	if err != nil {
		return CatalogView{}, err
	}
	admin := c.actorIsAdmin(ctx, canonicalActor)
	if !admin {
		if prefs, err = c.hideFromPreferences(prefs); err != nil {
			return CatalogView{}, err
		}
	}
	visibleBackends, err := c.scopedBackendsFor(ctx, groupID, g, admin)
	if err != nil {
		return CatalogView{}, err
	}
	pinnedSource := prefs.DefaultBackends
	if groupID != "" {
		pinnedSource = g.Policy.DefaultBackends
	}
	defaultBackends, defaultBackendsPinned, selectionMode := resolveDefaultBackends(visibleBackends, pinnedSource, taskSettings.MaxBackends)

	effectiveIDs := backendIDs
	if len(effectiveIDs) == 0 {
		effectiveIDs = defaultBackends
	}
	if len(effectiveIDs) == 0 {
		for _, b := range visibleBackends {
			if b.State != model.BackendOffline {
				effectiveIDs = append(effectiveIDs, b.ID)
			}
		}
	}
	if len(effectiveIDs) == 0 {
		for _, b := range visibleBackends {
			effectiveIDs = append(effectiveIDs, b.ID)
		}
	}

	var selection model.ItemSelection
	if groupID != "" && len(effectiveIDs) == 0 {
		selection = model.ItemSelection{}
	} else {
		selection, _, err = c.buildVisibleSelection(ctx, nil, effectiveIDs, admin)
		if err != nil {
			return CatalogView{}, err
		}
	}
	selection = publicItems(selection)

	storedByID := make(map[string]Backend, len(visibleBackends))
	if allStored, listErr := c.store.listBackends(); listErr == nil {
		for _, sb := range allStored {
			storedByID[sb.ID] = sb
		}
	}

	backendItems := make(map[string]map[string]string, len(visibleBackends))
	maxConcurrency := make(map[string]int, len(visibleBackends))
	groupConcCap := effectiveGroupMaxConcurrency(g)
	for _, b := range visibleBackends {
		itemMap := make(map[string]string, len(selection.Offered))
		decidesRemotely := b.Kind == model.BackendRemote
		localSel := model.ItemSelection{}
		if !decidesRemotely && b.State != model.BackendOffline {
			localSel, _, err = c.buildSelection(ctx, nil, []string{b.ID})
			if err != nil {
				return CatalogView{}, err
			}
		}
		// Evaluate each visible backend's item capability independently of
		// effectiveIDs so switching to another online backend shows its real
		// support rather than inheriting another backend's disabled items.
		for _, it := range selection.Offered {
			status := "unavailable"
			if b.State != model.BackendOffline {
				if decidesRemotely {
					status = "unknown"
				} else if offered, ok := localSel.Item(it.ID); ok && offered.Enabled {
					status = "available"
				}
			}
			itemMap[it.ID] = status
		}
		backendItems[b.ID] = itemMap

		if stored, ok := storedByID[b.ID]; ok {
			capConc := max(1, stored.MaxConcurrentNodes)
			if groupConcCap > 0 && groupConcCap < capConc {
				capConc = groupConcCap
			}
			maxConcurrency[b.ID] = capConc
		}
	}

	speedSummary, err := c.speedSummaryFor(ctx, visibleBackends, backendIDs)
	if err != nil {
		return CatalogView{}, err
	}
	rules, err := c.scopedRulesFor(canonicalActor, groupID, admin)
	if err != nil {
		return CatalogView{}, err
	}
	var usage UsageView
	if includeUsage {
		usage, err = c.usageFor(ctx, canonicalActor, groupID, g, groupAdmin)
		if err != nil {
			return CatalogView{}, err
		}
	}
	reportDefaults, err := c.LoadStoredReportDefaults(ctx)
	if err != nil {
		return CatalogView{}, err
	}
	effectiveReportDefaults := model.DefaultReportPreferences().Merge(reportDefaults)
	var groupReportPrefs *model.ReportPreferences
	if groupID != "" && g.Policy.ReportPrefs != nil {
		clean := sanitizeStoredReportPrefs(*g.Policy.ReportPrefs)
		if !clean.IsEmpty() {
			groupReportPrefs = &clean
		}
	}

	defaultParams := Params{
		DownloadSeconds: speedSummary.Combined.DefaultDownloadSeconds,
		UploadSeconds:   speedSummary.Combined.DefaultUploadSeconds,
		SortBy:          model.SortOriginal,
	}.Normalized()

	items := selection.Offered
	if items == nil {
		items = []model.TestItem{}
	}
	if visibleBackends == nil {
		visibleBackends = []BackendView{}
	}
	if defaultBackends == nil {
		defaultBackends = []string{}
	}
	if defaultBackendsPinned == nil {
		defaultBackendsPinned = []string{}
	}
	if rules == nil {
		rules = []Rule{}
	}
	quickPresets := c.buildQuickPresets(items)
	defaultItems, defaultItemsSource := resolveDefaultItems(groupID, g, prefs, rules, items, quickPresets)
	backendState := catalogBackendState(groupID, g, selectionMode != BackendSelectionNone)

	if includeDiagnostics {
		type diagTask struct {
			idx    int
			view   BackendView
			policy diagnostics.Policy
			speed  SpeedEffective
		}
		var tasks []diagTask
		for i, b := range visibleBackends {
			policy, present := c.diagnosticPolicy(ctx, b.ID)
			if !present {
				continue
			}
			speed, found := speedSummary.Backends[b.ID]
			if !found && speedConfigurable(b.Kind) {
				single, err := c.speedSummaryFor(ctx, []BackendView{b}, nil)
				if err != nil {
					return CatalogView{}, err
				}
				speed = single.Backends[b.ID]
			}
			tasks = append(tasks, diagTask{idx: i, view: b, policy: policy, speed: speed})
		}
		if len(tasks) > 0 {
			offers := make([]diagnostics.Offer, len(tasks))
			var wg sync.WaitGroup
			for tIdx, dt := range tasks {
				wg.Add(1)
				go func(pos int, item diagTask) {
					defer wg.Done()
					caps, capErr := c.diagnosticCaps(ctx, item.view.ID)
					if capErr != nil {
						caps = diagnostics.Capability{Reason: "worker_unreachable"}
					}
					offers[pos] = c.diagnosticOffer(ctx, item.view.ID, item.policy, caps, item.speed, backendItems[item.view.ID])
				}(tIdx, dt)
			}
			wg.Wait()
			for tIdx, dt := range tasks {
				o := offers[tIdx]
				visibleBackends[dt.idx].Diagnostics = &o
			}
		}
	}
	return CatalogView{
		GroupID:               groupID,
		Backends:              visibleBackends,
		DefaultBackends:       defaultBackends,
		DefaultBackendsPinned: defaultBackendsPinned,
		BackendSelectionMode:  selectionMode,
		DefaultItems:          defaultItems,
		DefaultItemsSource:    defaultItemsSource,
		Items:                 items,
		BackendItems:          backendItems,
		BackendSpeed:          speedSummary.Backends,
		Speed:                 speedSummary,
		MaxConcurrency:        maxConcurrency,
		DefaultParams:         defaultParams,
		QuickPresets:          quickPresets,
		Rules:                 rules,
		Preferences:           prefs,
		ReportDefaults:        effectiveReportDefaults,
		GroupReportPrefs:      groupReportPrefs,
		Usage:                 usage,
		RetentionDays:         c.RetentionDays(ctx),
		MaxBackends:           taskSettings.MaxBackends,
		BackendState:          backendState,
	}, nil
}
