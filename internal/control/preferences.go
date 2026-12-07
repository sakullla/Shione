package control

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/report"
)

// UserPreferences stores cross-client (Web, Mini App, Telegram Bot) testing
// and report appearance preferences per canonical user account.
type UserPreferences struct {
	DefaultRuleID string                  `json:"default_rule_id,omitempty"`
	LastBackends  []string                `json:"last_backends,omitempty"`
	LastItems     []string                `json:"last_items,omitempty"`
	LastFilter    model.Filter            `json:"last_filter,omitempty"`
	LastParams    Params                  `json:"last_params,omitempty"`
	ReportPrefs   model.ReportPreferences `json:"report_prefs,omitempty"`
	UpdatedAt     time.Time               `json:"updated_at,omitempty"`
}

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
	GroupID         string                       `json:"group_id,omitempty"`
	Backends        []BackendView                `json:"backends"`
	DefaultBackends []string                     `json:"default_backends"`
	Items           []model.TestItem             `json:"items"`
	BackendItems    map[string]map[string]string `json:"backend_items"`
	BackendSpeed    map[string]SpeedEffective    `json:"backend_speed,omitempty"`
	Speed           SpeedSummary                 `json:"speed"`
	MaxConcurrency  map[string]int               `json:"max_concurrency"`
	DefaultParams   Params                       `json:"default_params"`
	QuickPresets    []QuickPreset                `json:"quick_presets"`
	Rules           []Rule                       `json:"rules"`
	Preferences     UserPreferences              `json:"preferences"`
	ReportDefaults  model.ReportPreferences      `json:"report_defaults"`
	Usage           UsageView                    `json:"usage"`
	RetentionDays   int                          `json:"retention_days"`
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

func (c *Controller) loadUserPreferencesByID(ctx context.Context, userID string) (UserPreferences, error) {
	var (
		raw       string
		updatedAt int64
	)
	err := c.store.db.QueryRowContext(ctx, "SELECT prefs_json, updated_at FROM user_preferences WHERE user_id = ?", userID).Scan(&raw, &updatedAt)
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
	prefs.ReportPrefs = prefs.ReportPrefs.Normalized()
	if !model.ValidReportTheme(prefs.ReportPrefs.Theme) {
		prefs.ReportPrefs.Theme = ""
	}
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

// SaveUserPreferences validates and persists cross-client user preferences.
func (c *Controller) SaveUserPreferences(ctx context.Context, actor string, in UserPreferences) (UserPreferences, error) {
	userID, admin, err := c.resolvePreferenceActor(ctx, actor)
	if err != nil {
		return UserPreferences{}, err
	}
	if err := in.LastFilter.Validate(); err != nil {
		return UserPreferences{}, requestError(CodeInvalid, "invalid filter: %s", err.Error())
	}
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
	return c.ResolveTaskReportOptions(ctx, actor, "", query)
}

// ResolveTaskReportOptions merges report rendering options for a specific task
// in strict precedence:
// Query override > Task explicit SortBy > User report_prefs > Instance report_defaults > Built-in defaults (2x light).
func (c *Controller) ResolveTaskReportOptions(ctx context.Context, actor, taskSortBy string, query model.ReportPreferences) (report.Options, error) {
	if err := query.Validate(); err != nil {
		return report.Options{}, requestError(CodeInvalid, "invalid report query: %s", err.Error())
	}
	merged := model.DefaultReportPreferences()
	if inst, err := c.LoadStoredReportDefaults(ctx); err == nil {
		merged = merged.Merge(inst)
	} else {
		return report.Options{}, err
	}
	if strings.TrimSpace(actor) != "" {
		userID, _, err := c.resolvePreferenceActor(ctx, actor)
		if err != nil {
			return report.Options{}, err
		}
		userPrefs, err := c.loadUserPreferencesByID(ctx, userID)
		if err != nil {
			return report.Options{}, err
		}
		merged = merged.Merge(userPrefs.ReportPrefs)
	}
	if taskSort := strings.ToLower(strings.TrimSpace(taskSortBy)); taskSort != "" && model.ValidSortBy(taskSort) {
		merged = merged.Merge(model.ReportPreferences{SortBy: taskSort})
	}
	merged = merged.Merge(query)
	return report.OptionsFromPreferences(merged), nil
}

// usableLastBackends keeps the remembered backends the user may still select:
// existing, visible to them and at most the instance limit. Others are
// dropped silently so a stale or hidden choice never resurfaces.
func (c *Controller) usableLastBackends(ctx context.Context, ids []string, admin bool) ([]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	settings, err := loadTaskSettings(ctx, c.store.db)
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

// resolveDefaultBackends returns the single default backend of a scope and the
// backends visible there. The default is the first remembered backend that is
// still visible and online, otherwise the first visible online backend. A test
// selects one backend unless the user chooses more.
func (c *Controller) resolveDefaultBackends(ctx context.Context, actor, groupID string, g Group, prefs UserPreferences) ([]string, []BackendView, error) {
	visible, err := c.ScopedBackends(ctx, actor, groupID)
	if err != nil {
		return nil, nil, err
	}
	onlineSet := make(map[string]bool, len(visible))
	var firstOnline string
	for _, b := range visible {
		if b.State != model.BackendOffline {
			onlineSet[b.ID] = true
			if firstOnline == "" {
				firstOnline = b.ID
			}
		}
	}
	if groupID == "" {
		for _, id := range prefs.LastBackends {
			if onlineSet[id] {
				return []string{id}, visible, nil
			}
		}
	}
	if firstOnline == "" {
		return nil, visible, nil
	}
	return []string{firstOnline}, visible, nil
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
	canonicalActor, g, err := c.scopeActor(ctx, actor, groupID, false)
	if err != nil {
		return CatalogView{}, err
	}
	if len(backendIDs) > 0 {
		backendIDs, err = c.authorizeBackends(ctx, canonicalActor, g, backendIDs)
		if err != nil {
			return CatalogView{}, err
		}
	}
	taskSettings, err := loadTaskSettings(ctx, c.store.db)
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
	defaultBackends, visibleBackends, err := c.resolveDefaultBackends(ctx, actor, groupID, g, prefs)
	if err != nil {
		return CatalogView{}, err
	}

	effectiveIDs := backendIDs
	if len(effectiveIDs) == 0 {
		effectiveIDs = defaultBackends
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

		if stored, loadErr := c.store.loadBackend(b.ID); loadErr == nil {
			capConc := max(1, stored.MaxConcurrentNodes)
			if groupConcCap > 0 && groupConcCap < capConc {
				capConc = groupConcCap
			}
			maxConcurrency[b.ID] = capConc
		}
	}

	speedSummary, err := c.ScopedSpeed(ctx, actor, groupID, backendIDs)
	if err != nil {
		return CatalogView{}, err
	}
	rules, err := c.ScopedRules(ctx, actor, groupID)
	if err != nil {
		return CatalogView{}, err
	}
	usage, err := c.Usage(ctx, actor, groupID)
	if err != nil {
		return CatalogView{}, err
	}
	reportDefaults, err := c.LoadStoredReportDefaults(ctx)
	if err != nil {
		return CatalogView{}, err
	}
	effectiveReportDefaults := model.DefaultReportPreferences().Merge(reportDefaults)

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
	if rules == nil {
		rules = []Rule{}
	}
	backendState := catalogBackendState(groupID, g, len(defaultBackends) > 0)

	return CatalogView{
		GroupID:         groupID,
		Backends:        visibleBackends,
		DefaultBackends: defaultBackends,
		Items:           items,
		BackendItems:    backendItems,
		BackendSpeed:    speedSummary.Backends,
		Speed:           speedSummary,
		MaxConcurrency:  maxConcurrency,
		DefaultParams:   defaultParams,
		QuickPresets:    c.buildQuickPresets(items),
		Rules:           rules,
		Preferences:     prefs,
		ReportDefaults:  effectiveReportDefaults,
		Usage:           usage,
		RetentionDays:   c.RetentionDays(ctx),
		MaxBackends:     taskSettings.MaxBackends,
		BackendState:    backendState,
	}, nil
}
