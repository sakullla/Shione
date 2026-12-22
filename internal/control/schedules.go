package control

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/importer"
	"github.com/tideecho/tideecho/internal/model"
)

const (
	maxScheduleNameRunes = 100
	scheduleTickInterval = 15 * time.Second
)

// AlertConfig defines anomaly thresholds and delivery channels for one schedule.
type AlertConfig struct {
	Enabled          bool     `json:"enabled"`
	MinPassRate      float64  `json:"min_pass_rate,omitempty"`
	AlertOnAllFailed bool     `json:"alert_on_all_failed,omitempty"`
	MaxMinLatencyMS  float64  `json:"max_min_latency_ms,omitempty"`
	RequiredUnlocks  []string `json:"required_unlocks,omitempty"`
	NotifyTelegram   bool     `json:"notify_telegram,omitempty"`
	NotifyWebhook    bool     `json:"notify_webhook,omitempty"`
	TelegramChatID   int64    `json:"telegram_chat_id,omitempty"`
}

func (a AlertConfig) validate() error {
	if a.MinPassRate < 0 || a.MinPassRate > 100 {
		return requestError(CodeInvalid, "alert min_pass_rate must be between 0 and 100")
	}
	if a.MaxMinLatencyMS < 0 {
		return requestError(CodeInvalid, "alert max_min_latency_ms must be non-negative")
	}
	return nil
}

// Schedule is a persisted cron-driven inspection plan attached to a subscription.
type Schedule struct {
	ID                  string       `json:"id"`
	UserID              string       `json:"user_id"`
	GroupID             string       `json:"group_id,omitempty"`
	SubscriptionID      string       `json:"subscription_id"`
	SubscriptionName    string       `json:"subscription_name,omitempty"`
	Name                string       `json:"name"`
	CronExpr            string       `json:"cron_expr"`
	Enabled             bool         `json:"enabled"`
	Backends            []string     `json:"backends"`
	Items               []string     `json:"items,omitempty"`
	RuleID              string       `json:"rule_id,omitempty"`
	Filter              model.Filter `json:"filter"`
	Params              Params       `json:"params"`
	AlertConfig         AlertConfig  `json:"alert_config"`
	ConsecutiveFailures int          `json:"consecutive_failures"`
	PausedReason        string       `json:"paused_reason,omitempty"`
	LastRunAt           *time.Time   `json:"last_run_at,omitempty"`
	LastTaskID          string       `json:"last_task_id,omitempty"`
	LastStatus          string       `json:"last_status,omitempty"`
	NextRunAt           *time.Time   `json:"next_run_at,omitempty"`
	NextRuns            []time.Time  `json:"next_runs,omitempty"`
	CanEdit             bool         `json:"can_edit"`
	CreatedAt           time.Time    `json:"created_at"`
	UpdatedAt           time.Time    `json:"updated_at"`
}

// ScheduleInput creates or updates a schedule.
type ScheduleInput struct {
	GroupID        string       `json:"group_id,omitempty"`
	SubscriptionID string       `json:"subscription_id"`
	Name           string       `json:"name"`
	CronExpr       string       `json:"cron_expr"`
	Enabled        *bool        `json:"enabled,omitempty"`
	Backends       []string     `json:"backends,omitempty"`
	Items          []string     `json:"items,omitempty"`
	RuleID         string       `json:"rule_id,omitempty"`
	Filter         model.Filter `json:"filter"`
	Params         *Params      `json:"params,omitempty"`
	AlertConfig    AlertConfig  `json:"alert_config"`
}

// ScheduleListResponse is returned by GET /v1/schedules.
type ScheduleListResponse struct {
	Schedules              []Schedule `json:"schedules"`
	CanManage              bool       `json:"can_manage"`
	SchedulesEnabled       bool       `json:"schedules_enabled"`
	GroupSchedulesEnabled  bool       `json:"group_schedules_enabled"`
	MinCronIntervalMinutes int        `json:"min_cron_interval_minutes"`
	MaxSchedules           int        `json:"max_schedules"`
	ZeroRetention          bool       `json:"zero_retention"`
	TelegramConfigured     bool       `json:"telegram_configured"`
	WebhookConfigured      bool       `json:"webhook_configured"`
}

// CronPreviewRequest validates a cron expression and previews upcoming firings.
type CronPreviewRequest struct {
	CronExpr string `json:"cron_expr"`
	Count    int    `json:"count,omitempty"`
}

// CronPreviewResponse reports cron validation results and upcoming fire times.
type CronPreviewResponse struct {
	Valid              bool        `json:"valid"`
	CronExpr           string      `json:"cron_expr"`
	NextRuns           []time.Time `json:"next_runs,omitempty"`
	MinIntervalMinutes int         `json:"min_interval_minutes"`
	ActualMinMinutes   int         `json:"actual_min_minutes,omitempty"`
	Timezone           string      `json:"timezone"`
	Error              string      `json:"error,omitempty"`
}

// ---------------------------------------------------------------------------
// Store scan helpers

const scheduleSelect = `SELECT sc.id, sc.user_id, sc.group_id, sc.subscription_id,
	coalesce((SELECT s.name FROM subscriptions s WHERE s.id = sc.subscription_id), ''),
	sc.name, sc.cron_expr, sc.enabled,
	sc.backends_json, sc.items_json, sc.rule_id, sc.filter_json, sc.params_json, sc.alert_config_json,
	sc.consecutive_failures, sc.paused_reason, sc.last_run_at, sc.last_task_id, sc.last_status,
	sc.next_run_at, sc.created_at, sc.updated_at
FROM schedules sc`

func scanSchedule(row interface{ Scan(...any) error }) (Schedule, error) {
	var (
		sc                                   Schedule
		enabledInt                           int
		backendsJSON, itemsJSON              string
		filterJSON, paramsJSON, alertJSON    string
		lastRunAt, nextRunAt                 int64
		createdAt, updatedAt                 int64
	)
	err := row.Scan(
		&sc.ID, &sc.UserID, &sc.GroupID, &sc.SubscriptionID, &sc.SubscriptionName,
		&sc.Name, &sc.CronExpr, &enabledInt,
		&backendsJSON, &itemsJSON, &sc.RuleID, &filterJSON, &paramsJSON, &alertJSON,
		&sc.ConsecutiveFailures, &sc.PausedReason, &lastRunAt, &sc.LastTaskID, &sc.LastStatus,
		&nextRunAt, &createdAt, &updatedAt,
	)
	if err != nil {
		return Schedule{}, err
	}
	sc.Enabled = enabledInt != 0
	sc.Backends = []string{}
	if strings.TrimSpace(backendsJSON) != "" {
		_ = json.Unmarshal([]byte(backendsJSON), &sc.Backends)
	}
	if strings.TrimSpace(itemsJSON) != "" {
		_ = json.Unmarshal([]byte(itemsJSON), &sc.Items)
	}
	if strings.TrimSpace(filterJSON) != "" {
		_ = json.Unmarshal([]byte(filterJSON), &sc.Filter)
	}
	if strings.TrimSpace(paramsJSON) != "" {
		_ = json.Unmarshal([]byte(paramsJSON), &sc.Params)
	}
	if strings.TrimSpace(alertJSON) != "" {
		_ = json.Unmarshal([]byte(alertJSON), &sc.AlertConfig)
	}
	if lastRunAt > 0 {
		t := time.Unix(0, lastRunAt)
		sc.LastRunAt = &t
	}
	if nextRunAt > 0 {
		t := time.Unix(0, nextRunAt)
		sc.NextRunAt = &t
	}
	sc.CreatedAt = time.Unix(0, createdAt)
	sc.UpdatedAt = time.Unix(0, updatedAt)
	return sc, nil
}

func (c *Controller) loadSchedule(ctx context.Context, id string) (Schedule, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return Schedule{}, requestError(CodeInvalid, "schedule id is required")
	}
	sc, err := scanSchedule(c.store.reader().QueryRowContext(ctx, scheduleSelect+" WHERE sc.id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return Schedule{}, notFound("schedule " + id)
	}
	return sc, err
}

func (c *Controller) authorizeSchedule(ctx context.Context, actor, id string, requireEdit bool) (Schedule, string, Group, bool, error) {
	sc, err := c.loadSchedule(ctx, id)
	if err != nil {
		return Schedule{}, "", Group{}, false, err
	}
	if sc.GroupID == "" {
		u, err := c.requireAuthorized(actor)
		if err != nil {
			return Schedule{}, "", Group{}, false, err
		}
		if sc.UserID != u.ID {
			return Schedule{}, "", Group{}, false, requestError(CodeForbidden, "schedule belongs to another user")
		}
		return sc, u.ID, Group{}, true, nil
	}
	canonical, g, isAdmin, err := c.scopeActorWithRole(ctx, actor, sc.GroupID, requireEdit)
	if err != nil {
		return Schedule{}, "", Group{}, false, err
	}
	return sc, canonical, g, isAdmin, nil
}

func (c *Controller) populateScheduleNextRuns(sc *Schedule, now time.Time) {
	if sc == nil || !sc.Enabled {
		return
	}
	if parsed, err := ParseCron(sc.CronExpr); err == nil {
		if runs, nErr := parsed.NextN(now, 5); nErr == nil {
			sc.NextRuns = runs
		}
	}
}

func effectiveSpaceScheduleCap(settings NotificationSettings, g Group, groupID string) (enabled bool, capCount int) {
	if !settings.SchedulesEnabled {
		return false, 0
	}
	if groupID == "" {
		return true, settings.MaxSchedulesPerUser
	}
	if g.Policy.SchedulesEnabled != nil && !*g.Policy.SchedulesEnabled {
		return false, 0
	}
	capCount = settings.MaxSchedulesPerGroup
	if g.Policy.MaxSchedules > 0 && (capCount <= 0 || g.Policy.MaxSchedules < capCount) {
		capCount = g.Policy.MaxSchedules
	}
	return true, capCount
}

// ---------------------------------------------------------------------------
// Controller CRUD & execution APIs

// PreviewCron validates a cron expression against the instance minimum interval
// and returns the next 5 trigger times in time.Local.
func (c *Controller) PreviewCron(ctx context.Context, actor string, req CronPreviewRequest) (CronPreviewResponse, error) {
	if _, err := c.requireUser(actor); err != nil {
		return CronPreviewResponse{}, err
	}
	settings := c.LoadNotificationSettings(ctx)
	count := req.Count
	if count <= 0 || count > 10 {
		count = 5
	}
	expr := strings.TrimSpace(req.CronExpr)
	tzName, _ := c.now().In(time.Local).Zone()
	if tzName == "" {
		tzName = time.Local.String()
	}
	resp := CronPreviewResponse{
		CronExpr:           expr,
		MinIntervalMinutes: settings.MinCronIntervalMinutes,
		Timezone:           tzName,
	}
	parsed, next5, minGap, err := ValidateCronMinInterval(expr, settings.MinCronIntervalMinutes, c.now())
	if err != nil {
		resp.Valid = false
		resp.Error = err.Error()
		if len(next5) > 0 {
			resp.NextRuns = next5
		}
		if minGap > 0 {
			resp.ActualMinMinutes = int(minGap / time.Minute)
		}
		return resp, nil
	}
	if count != 5 {
		if runs, nErr := parsed.NextN(c.now(), count); nErr == nil {
			next5 = runs
		}
	}
	resp.Valid = true
	resp.NextRuns = next5
	resp.ActualMinMinutes = int(minGap / time.Minute)
	return resp, nil
}

// ListSchedules returns all schedules visible in a personal or group scope.
func (c *Controller) ListSchedules(ctx context.Context, actor, groupID, subscriptionID string) (ScheduleListResponse, error) {
	groupID = strings.TrimSpace(groupID)
	subscriptionID = strings.TrimSpace(subscriptionID)
	canonical, g, isAdmin, err := c.scopeActorWithRole(ctx, actor, groupID, false)
	if err != nil {
		return ScheduleListResponse{}, err
	}
	canManage := true
	if groupID != "" {
		canManage = isAdmin
	}

	var (
		sqlQuery string
		args     []any
	)
	if groupID == "" {
		sqlQuery = scheduleSelect + " WHERE sc.group_id = '' AND sc.user_id = ?"
		args = []any{canonical}
	} else {
		sqlQuery = scheduleSelect + " WHERE sc.group_id = ?"
		args = []any{groupID}
	}
	if subscriptionID != "" {
		sqlQuery += " AND sc.subscription_id = ?"
		args = append(args, subscriptionID)
	}
	sqlQuery += " ORDER BY sc.updated_at DESC"

	rows, err := c.store.reader().QueryContext(ctx, sqlQuery, args...)
	if err != nil {
		return ScheduleListResponse{}, err
	}
	defer rows.Close()

	now := c.now()
	list := make([]Schedule, 0)
	for rows.Next() {
		sc, err := scanSchedule(rows)
		if err != nil {
			return ScheduleListResponse{}, err
		}
		sc.CanEdit = canManage
		c.populateScheduleNextRuns(&sc, now)
		list = append(list, sc)
	}
	if err := rows.Err(); err != nil {
		return ScheduleListResponse{}, err
	}

	settings := c.LoadNotificationSettings(ctx)
	spaceEnabled, maxCap := effectiveSpaceScheduleCap(settings, g, groupID)
	return ScheduleListResponse{
		Schedules:              list,
		CanManage:              canManage,
		SchedulesEnabled:       settings.SchedulesEnabled,
		GroupSchedulesEnabled:  spaceEnabled,
		MinCronIntervalMinutes: settings.MinCronIntervalMinutes,
		MaxSchedules:           maxCap,
		ZeroRetention:          c.RetentionDays(ctx) == 0,
		TelegramConfigured:     settings.TelegramEnabled && c.hasTelegramNotifier(),
		WebhookConfigured:      settings.WebhookEnabled && strings.TrimSpace(settings.WebhookURL) != "",
	}, nil
}

// CreateSchedule creates a cron-driven inspection plan attached to an existing
// subscription in the same personal or group scope.
func (c *Controller) CreateSchedule(ctx context.Context, actor string, in ScheduleInput) (Schedule, error) {
	subRow, canonical, g, _, err := c.authorizeSubscription(ctx, actor, in.SubscriptionID, true)
	if err != nil {
		return Schedule{}, err
	}
	groupID := subRow.sub.GroupID
	if strings.TrimSpace(in.GroupID) != "" && strings.TrimSpace(in.GroupID) != groupID {
		return Schedule{}, requestError(CodeInvalid, "schedule group_id does not match subscription space")
	}

	settings := c.LoadNotificationSettings(ctx)
	spaceEnabled, maxCap := effectiveSpaceScheduleCap(settings, g, groupID)
	if !spaceEnabled {
		return Schedule{}, requestError(CodeForbidden, "scheduled inspections are disabled in this scope")
	}
	if maxCap > 0 {
		var existingCount int
		if groupID == "" {
			err = c.store.reader().QueryRowContext(ctx, "SELECT count(*) FROM schedules WHERE group_id='' AND user_id=?", canonical).Scan(&existingCount)
		} else {
			err = c.store.reader().QueryRowContext(ctx, "SELECT count(*) FROM schedules WHERE group_id=?", groupID).Scan(&existingCount)
		}
		if err != nil {
			return Schedule{}, err
		}
		if existingCount >= maxCap {
			return Schedule{}, requestError(CodeConflict, "schedule limit (%d) reached for this space", maxCap)
		}
	}

	sc, err := c.validateScheduleInput(ctx, canonical, canonical, groupID, g, settings, in, true)
	if err != nil {
		return Schedule{}, err
	}
	now := c.now()
	sc.ID = newID("sched")
	sc.UserID = canonical
	sc.GroupID = groupID
	sc.SubscriptionID = subRow.sub.ID
	sc.CreatedAt = now
	sc.UpdatedAt = now
	if sc.Enabled {
		parsed, _ := ParseCron(sc.CronExpr)
		next, err := parsed.Next(now)
		if err != nil {
			return Schedule{}, requestError(CodeInvalid, "invalid cron schedule: %s", err.Error())
		}
		sc.NextRunAt = &next
	}

	if err := c.saveScheduleTx(ctx, canonical, "schedule.create", sc, true); err != nil {
		return Schedule{}, err
	}
	saved, err := c.loadSchedule(ctx, sc.ID)
	if err != nil {
		return Schedule{}, err
	}
	saved.CanEdit = true
	c.populateScheduleNextRuns(&saved, now)
	return saved, nil
}

// UpdateSchedule updates an existing schedule's cron, backends, items, filter,
// params, or alert configuration.
func (c *Controller) UpdateSchedule(ctx context.Context, actor, id string, in ScheduleInput) (Schedule, error) {
	existing, canonical, g, _, err := c.authorizeSchedule(ctx, actor, id, true)
	if err != nil {
		return Schedule{}, err
	}
	subID := strings.TrimSpace(in.SubscriptionID)
	if subID == "" {
		subID = existing.SubscriptionID
	}
	if subID != existing.SubscriptionID {
		subRow, _, _, _, err := c.authorizeSubscription(ctx, actor, subID, true)
		if err != nil {
			return Schedule{}, err
		}
		if subRow.sub.GroupID != existing.GroupID {
			return Schedule{}, requestError(CodeForbidden, "cannot move schedule across spaces")
		}
	}

	nextUserID := existing.UserID
	if existing.GroupID != "" && canonical != existing.UserID {
		if !c.actorIsAdmin(ctx, canonical) {
			nextUserID = canonical
		} else if tg, m, mErr := c.requireGroupMembership(ctx, canonical, existing.GroupID); mErr == nil && (m.Admin || !g.Policy.ListedOnly || slices.Contains(g.Policy.TelegramUsers, tg)) {
			nextUserID = canonical
		}
	}

	settings := c.LoadNotificationSettings(ctx)
	sc, err := c.validateScheduleInput(ctx, canonical, nextUserID, existing.GroupID, g, settings, in, existing.Enabled)
	if err != nil {
		return Schedule{}, err
	}
	now := c.now()
	sc.ID = existing.ID
	sc.UserID = nextUserID
	sc.GroupID = existing.GroupID
	sc.SubscriptionID = subID
	sc.LastRunAt = existing.LastRunAt
	sc.LastTaskID = existing.LastTaskID
	sc.LastStatus = existing.LastStatus
	sc.CreatedAt = existing.CreatedAt
	sc.UpdatedAt = now
	if sc.Enabled {
		spaceEnabled, _ := effectiveSpaceScheduleCap(settings, g, existing.GroupID)
		if !spaceEnabled {
			return Schedule{}, requestError(CodeForbidden, "scheduled inspections are disabled in this scope")
		}
		sc.ConsecutiveFailures = 0
		sc.PausedReason = ""
		parsed, _ := ParseCron(sc.CronExpr)
		next, err := parsed.Next(now)
		if err != nil {
			return Schedule{}, requestError(CodeInvalid, "invalid cron schedule: %s", err.Error())
		}
		sc.NextRunAt = &next
	} else {
		sc.ConsecutiveFailures = existing.ConsecutiveFailures
		sc.PausedReason = existing.PausedReason
		sc.NextRunAt = nil
	}

	if err := c.saveScheduleTx(ctx, canonical, "schedule.update", sc, false); err != nil {
		return Schedule{}, err
	}
	saved, err := c.loadSchedule(ctx, sc.ID)
	if err != nil {
		return Schedule{}, err
	}
	saved.CanEdit = true
	c.populateScheduleNextRuns(&saved, now)
	return saved, nil
}

// ToggleSchedule enables or disables a schedule. Re-enabling clears any
// circuit-breaker paused_reason, resets consecutive_failures, and forward-aligns
// next_run_at to the next future trigger time.
func (c *Controller) ToggleSchedule(ctx context.Context, actor, id string, enabled *bool) (Schedule, error) {
	existing, canonical, g, _, err := c.authorizeSchedule(ctx, actor, id, true)
	if err != nil {
		return Schedule{}, err
	}
	target := !existing.Enabled
	if enabled != nil {
		target = *enabled
	}
	now := c.now()
	var nextNano int64
	consecutive := existing.ConsecutiveFailures
	pausedReason := existing.PausedReason

	if target {
		settings := c.LoadNotificationSettings(ctx)
		spaceEnabled, _ := effectiveSpaceScheduleCap(settings, g, existing.GroupID)
		if !spaceEnabled {
			return Schedule{}, requestError(CodeForbidden, "scheduled inspections are disabled in this scope")
		}
		parsed, _, _, err := ValidateCronMinInterval(existing.CronExpr, settings.MinCronIntervalMinutes, now)
		if err != nil {
			return Schedule{}, requestError(CodeInvalid, "cron schedule violates current policy: %s", err.Error())
		}
		next, err := parsed.Next(now)
		if err != nil {
			return Schedule{}, requestError(CodeInvalid, "invalid cron schedule: %s", err.Error())
		}
		nextNano = next.UnixNano()
		consecutive = 0
		pausedReason = ""
	}

	enabledInt := 0
	if target {
		enabledInt = 1
	}
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return Schedule{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE schedules
		SET enabled=?, consecutive_failures=?, paused_reason=?, next_run_at=?, updated_at=?
		WHERE id=?`,
		enabledInt, consecutive, pausedReason, nextNano, now.UnixNano(), existing.ID,
	); err != nil {
		return Schedule{}, err
	}
	if existing.GroupID != "" {
		action := "schedule.disable"
		if target {
			action = "schedule.enable"
		}
		if err := auditIdentity(tx, now.UnixNano(), canonical, existing.GroupID, action, existing.ID); err != nil {
			return Schedule{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Schedule{}, err
	}
	saved, err := c.loadSchedule(ctx, existing.ID)
	if err != nil {
		return Schedule{}, err
	}
	saved.CanEdit = true
	c.populateScheduleNextRuns(&saved, now)
	return saved, nil
}

// DeleteSchedule removes a schedule while preserving already-created tasks.
func (c *Controller) DeleteSchedule(ctx context.Context, actor, id string) error {
	existing, canonical, _, _, err := c.authorizeSchedule(ctx, actor, id, true)
	if err != nil {
		return err
	}
	now := c.now()
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM schedules WHERE id = ?", existing.ID); err != nil {
		return err
	}
	if existing.GroupID != "" {
		if err := auditIdentity(tx, now.UnixNano(), canonical, existing.GroupID, "schedule.delete", existing.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// RunScheduleNow triggers an immediate one-off execution of a schedule,
// attributing the resulting task to both the subscription and schedule.
func (c *Controller) RunScheduleNow(ctx context.Context, actor, id string) (model.TaskStatus, error) {
	sc, canonical, g, _, err := c.authorizeSchedule(ctx, actor, id, true)
	if err != nil {
		return model.TaskStatus{}, err
	}
	settings := c.LoadNotificationSettings(ctx)
	spaceEnabled, _ := effectiveSpaceScheduleCap(settings, g, sc.GroupID)
	if !spaceEnabled {
		return model.TaskStatus{}, requestError(CodeForbidden, "scheduled inspections are disabled in this scope")
	}
	subRow, err := c.loadSubscriptionRow(ctx, sc.SubscriptionID)
	if err != nil {
		return model.TaskStatus{}, err
	}
	plainSource, err := c.decryptSubscriptionSource(ctx, subRow.cipher)
	if err != nil {
		return model.TaskStatus{}, err
	}
	st, err := c.submitScheduledTask(ctx, canonical, sc, subRow, plainSource, false)
	if err != nil {
		return model.TaskStatus{}, err
	}
	now := c.now()
	_, _ = c.store.db.ExecContext(ctx,
		`UPDATE schedules SET last_run_at=?, last_task_id=?, last_status=?, updated_at=?
		 WHERE id=? AND NOT (last_task_id=? AND last_status IN ('completed','partial','failed','canceled'))`,
		now.UnixNano(), st.TaskID, string(st.State), now.UnixNano(), sc.ID, st.TaskID,
	)
	return st, nil
}

func (c *Controller) validateScheduleTelegramChatID(ctx context.Context, actor, groupID string, chatID int64) error {
	if chatID == 0 {
		return nil
	}
	if c.actorIsAdmin(ctx, actor) {
		return nil
	}
	var boundTG int64
	if tgID, err := c.TelegramIDForActor(ctx, actor); err == nil {
		if parsed, pErr := strconv.ParseInt(tgID, 10, 64); pErr == nil && parsed != 0 {
			boundTG = parsed
		}
	}
	if groupID == "" {
		if boundTG != 0 && chatID == boundTG {
			return nil
		}
		return requestError(CodeForbidden, "telegram_chat_id must match your bound Telegram account")
	}
	if gid, err := strconv.ParseInt(groupID, 10, 64); err == nil && gid < 0 && chatID == gid {
		return nil
	}
	if boundTG != 0 && chatID == boundTG {
		return nil
	}
	return requestError(CodeForbidden, "telegram_chat_id must match this group or your bound Telegram account")
}

func (c *Controller) validateScheduleInput(ctx context.Context, actor, ownerUserID, groupID string, g Group, settings NotificationSettings, in ScheduleInput, defaultEnabled bool) (Schedule, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return Schedule{}, requestError(CodeInvalid, "schedule name is required")
	}
	if len([]rune(name)) > maxScheduleNameRunes {
		return Schedule{}, requestError(CodeInvalid, "schedule name exceeds %d characters", maxScheduleNameRunes)
	}
	cronExpr := strings.TrimSpace(in.CronExpr)
	if _, _, _, err := ValidateCronMinInterval(cronExpr, settings.MinCronIntervalMinutes, c.now()); err != nil {
		return Schedule{}, requestError(CodeInvalid, "%s", err.Error())
	}
	if err := in.Filter.Validate(); err != nil {
		return Schedule{}, requestError(CodeInvalid, "invalid filter: %s", err.Error())
	}
	if err := in.AlertConfig.validate(); err != nil {
		return Schedule{}, err
	}
	if err := c.validateScheduleTelegramChatID(ctx, ownerUserID, groupID, in.AlertConfig.TelegramChatID); err != nil {
		return Schedule{}, err
	}
	backends, err := c.validateOptionalScopedBackends(ctx, actor, g, in.Backends)
	if err != nil {
		return Schedule{}, err
	}
	ruleID := strings.TrimSpace(in.RuleID)
	if ruleID != "" {
		if err := c.validateSubscriptionRuleScope(ctx, actor, groupID, ruleID); err != nil {
			return Schedule{}, err
		}
	}
	params := Params{}
	if in.Params != nil {
		params = *in.Params
		if params.Diagnostic != "" {
			return Schedule{}, requestError(CodeInvalid, "scheduled inspections do not support diagnostic modes")
		}
		if err := validateParams(params); err != nil {
			return Schedule{}, err
		}
		if len(backends) > 0 {
			if err := c.checkSpeed(ctx, params, backends); err != nil {
				return Schedule{}, err
			}
			if err := c.checkConcurrency(ctx, g, params, backends); err != nil {
				return Schedule{}, err
			}
		}
		if params != (Params{}) {
			params = normalizedParams(params)
		}
	}
	enabled := defaultEnabled
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	alert := in.AlertConfig
	alert.RequiredUnlocks = cleanStringList(alert.RequiredUnlocks)
	return Schedule{
		Name:        name,
		CronExpr:    cronExpr,
		Enabled:     enabled,
		Backends:    backends,
		Items:       cleanStringList(in.Items),
		RuleID:      ruleID,
		Filter:      in.Filter,
		Params:      params,
		AlertConfig: alert,
	}, nil
}

func (c *Controller) saveScheduleTx(ctx context.Context, actor, action string, sc Schedule, isCreate bool) error {
	backendsJSON, _ := json.Marshal(nonNilStrings(sc.Backends))
	itemsJSON, _ := json.Marshal(nonNilStrings(sc.Items))
	filterJSON, _ := json.Marshal(sc.Filter)
	paramsJSON, _ := json.Marshal(sc.Params)
	alertJSON, _ := json.Marshal(sc.AlertConfig)
	enabledInt := 0
	if sc.Enabled {
		enabledInt = 1
	}
	var lastRunNano, nextRunNano int64
	if sc.LastRunAt != nil {
		lastRunNano = sc.LastRunAt.UnixNano()
	}
	if sc.NextRunAt != nil {
		nextRunNano = sc.NextRunAt.UnixNano()
	}
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if isCreate {
		_, err = tx.ExecContext(ctx, `INSERT INTO schedules(
			id, user_id, group_id, subscription_id, name, cron_expr, enabled,
			backends_json, items_json, rule_id, filter_json, params_json, alert_config_json,
			consecutive_failures, paused_reason, last_run_at, last_task_id, last_status,
			next_run_at, created_at, updated_at
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			sc.ID, sc.UserID, sc.GroupID, sc.SubscriptionID, sc.Name, sc.CronExpr, enabledInt,
			string(backendsJSON), string(itemsJSON), sc.RuleID, string(filterJSON), string(paramsJSON), string(alertJSON),
			sc.ConsecutiveFailures, sc.PausedReason, lastRunNano, sc.LastTaskID, sc.LastStatus,
			nextRunNano, sc.CreatedAt.UnixNano(), sc.UpdatedAt.UnixNano(),
		)
	} else {
		_, err = tx.ExecContext(ctx, `UPDATE schedules SET
			user_id=?, subscription_id=?, name=?, cron_expr=?, enabled=?,
			backends_json=?, items_json=?, rule_id=?, filter_json=?, params_json=?, alert_config_json=?,
			consecutive_failures=?, paused_reason=?, next_run_at=?, updated_at=?
			WHERE id=?`,
			sc.UserID, sc.SubscriptionID, sc.Name, sc.CronExpr, enabledInt,
			string(backendsJSON), string(itemsJSON), sc.RuleID, string(filterJSON), string(paramsJSON), string(alertJSON),
			sc.ConsecutiveFailures, sc.PausedReason, nextRunNano, sc.UpdatedAt.UnixNano(), sc.ID,
		)
	}
	if err != nil {
		return err
	}
	if sc.GroupID != "" && action != "" {
		if err := auditIdentity(tx, sc.UpdatedAt.UnixNano(), actor, sc.GroupID, action, sc.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ---------------------------------------------------------------------------
// Background scheduler loop, startup alignment & circuit breaker

// scheduleLoop runs under Controller.Start(). On startup it forward-aligns all
// overdue schedules so downtime never triggers a backlog storm.
func (c *Controller) scheduleLoop(ctx context.Context) {
	_ = c.alignOverdueSchedules(ctx, c.now())
	ticker := time.NewTicker(scheduleTickInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_, _ = c.RunDueSchedules(ctx, c.now())
		}
	}
}

// alignOverdueSchedules advances every enabled schedule whose next_run_at is in
// the past (or unset) to the next future trigger time relative to `now`,
// preventing backlog catch-up storms after process restart.
func (c *Controller) alignOverdueSchedules(ctx context.Context, now time.Time) error {
	rows, err := c.store.reader().QueryContext(ctx,
		"SELECT id, cron_expr FROM schedules WHERE enabled = 1 AND (next_run_at <= 0 OR next_run_at < ?)",
		now.UnixNano(),
	)
	if err != nil {
		return err
	}
	type pair struct {
		id       string
		cronExpr string
	}
	var items []pair
	for rows.Next() {
		var p pair
		if err := rows.Scan(&p.id, &p.cronExpr); err != nil {
			rows.Close()
			return err
		}
		items = append(items, p)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	for _, item := range items {
		parsed, err := ParseCron(item.cronExpr)
		if err != nil {
			continue
		}
		next, err := parsed.Next(now)
		if err != nil {
			continue
		}
		_, _ = c.store.db.ExecContext(ctx, "UPDATE schedules SET next_run_at=? WHERE id=? AND enabled=1", next.UnixNano(), item.id)
	}
	return nil
}

// RunDueSchedules scans enabled schedules due at or before `now`, advances
// their next_run_at, and dispatches tasks through the full admission & quota
// pipeline. Exported so tests with AutoDispatch=false can drive scheduling
// deterministically.
func (c *Controller) RunDueSchedules(ctx context.Context, now time.Time) (int, error) {
	settings := c.LoadNotificationSettings(ctx)
	if !settings.SchedulesEnabled {
		return 0, nil
	}
	rows, err := c.store.reader().QueryContext(ctx,
		scheduleSelect+" WHERE sc.enabled = 1 AND sc.next_run_at > 0 AND sc.next_run_at <= ? ORDER BY sc.next_run_at ASC",
		now.UnixNano(),
	)
	if err != nil {
		return 0, err
	}
	var due []Schedule
	for rows.Next() {
		sc, err := scanSchedule(rows)
		if err != nil {
			rows.Close()
			return 0, err
		}
		due = append(due, sc)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()

	triggered := 0
	for _, sc := range due {
		if ctx.Err() != nil {
			return triggered, ctx.Err()
		}
		parsed, pErr := ParseCron(sc.CronExpr)
		if pErr != nil {
			c.tripScheduleBreaker(ctx, sc, settings, "Cron 表达式无效: "+pErr.Error(), now)
			continue
		}
		nextRun, nErr := parsed.Next(now)
		if nErr != nil {
			c.tripScheduleBreaker(ctx, sc, settings, "无法计算下次执行时间: "+nErr.Error(), now)
			continue
		}
		// Atomically advance next_run_at before launching so overlapping ticks never double-fire.
		res, err := c.store.db.ExecContext(ctx,
			"UPDATE schedules SET next_run_at=? WHERE id=? AND enabled=1 AND next_run_at<=?",
			nextRun.UnixNano(), sc.ID, now.UnixNano(),
		)
		if err != nil {
			continue
		}
		if n, _ := res.RowsAffected(); n == 0 {
			continue
		}

		// Skip if a previous run for this schedule is still active.
		var active bool
		if err := c.store.reader().QueryRowContext(ctx,
			"SELECT EXISTS(SELECT 1 FROM tasks WHERE schedule_id=? AND state IN (?,?,?))",
			sc.ID, string(model.TaskPending), string(model.TaskRunning), string(model.TaskCanceling),
		).Scan(&active); err == nil && active {
			continue
		}

		if err := c.executeScheduledTick(ctx, sc, settings, now); err == nil {
			triggered++
		}
	}
	return triggered, nil
}

func (c *Controller) executeScheduledTick(ctx context.Context, sc Schedule, settings NotificationSettings, now time.Time) error {
	// Governance & persisted authorization check.
	if sc.GroupID != "" {
		g, err := c.Group(ctx, sc.GroupID)
		if err != nil || !g.Enabled || !g.Policy.Enabled {
			c.tripScheduleBreaker(ctx, sc, settings, "所属群空间已停用或不存在，计划已自动暂停", now)
			return errors.New("group disabled")
		}
		if g.Policy.SchedulesEnabled != nil && !*g.Policy.SchedulesEnabled {
			c.tripScheduleBreaker(ctx, sc, settings, "群策略已关闭定时巡检，计划已自动暂停", now)
			return errors.New("group schedules disabled")
		}
	} else {
		if _, err := c.requireAuthorized(sc.UserID); err != nil {
			c.tripScheduleBreaker(ctx, sc, settings, "创建者账号测速权限已失效，计划已自动暂停", now)
			return err
		}
	}

	subRow, err := c.loadSubscriptionRow(ctx, sc.SubscriptionID)
	if err != nil {
		c.recordScheduleFailure(ctx, sc, settings, "关联订阅源不存在或不可读", false, now)
		return err
	}
	plainSource, err := c.decryptSubscriptionSource(ctx, subRow.cipher)
	if err != nil {
		c.recordScheduleFailure(ctx, sc, settings, "订阅源解密失败", false, now)
		return err
	}

	st, err := c.submitScheduledTask(ctx, sc.UserID, sc, subRow, plainSource, true)
	if err != nil {
		reason := importer.Redact(err.Error())
		if IsCode(err, CodeQuotaExceeded) {
			c.recordScheduleFailure(ctx, sc, settings, "月度额度已耗尽: "+reason, true, now)
		} else {
			c.recordScheduleFailure(ctx, sc, settings, "巡检任务发起失败: "+reason, false, now)
		}
		return err
	}

	_, _ = c.store.db.ExecContext(ctx,
		`UPDATE schedules SET last_run_at=?, last_task_id=?, last_status=?, updated_at=?
		 WHERE id=? AND NOT (last_task_id=? AND last_status IN ('completed','partial','failed','canceled'))`,
		now.UnixNano(), st.TaskID, string(st.State), now.UnixNano(), sc.ID, st.TaskID,
	)
	return nil
}

func (c *Controller) submitScheduledTask(ctx context.Context, actor string, sc Schedule, subRow subscriptionRow, plainSource string, background bool) (model.TaskStatus, error) {
	ruleID := strings.TrimSpace(sc.RuleID)
	if ruleID == "" {
		ruleID = subRow.sub.DefaultRuleID
	}
	backends := cleanStringList(sc.Backends)
	items := cleanStringList(sc.Items)
	filter := sc.Filter
	params := sc.Params
	var perNodeLimit *model.PayloadBytes

	if ruleID != "" {
		if rule, err := c.store.loadRule(ruleID); err == nil && rule.GroupID == sc.GroupID {
			if len(backends) == 0 {
				backends = rule.Backends
			}
			if len(items) == 0 {
				items = rule.Items
			}
			if filter.Empty() {
				filter = rule.Filter
			}
			if params == (Params{}) || params == normalizedParams(Params{}) {
				params = rule.Params
				if params.SortBy == "" && rule.SortBy != "" {
					params.SortBy = rule.SortBy
				}
			}
			perNodeLimit = rule.PerNodeLimit
		} else {
			ruleID = ""
		}
	}
	if len(backends) == 0 && len(subRow.sub.DefaultBackends) > 0 {
		backends = subRow.sub.DefaultBackends
	}
	if len(items) == 0 && len(subRow.sub.DefaultItems) > 0 {
		items = subRow.sub.DefaultItems
	}
	if len(items) == 0 && subRow.sub.DefaultPresetID != "" {
		var g Group
		if sc.GroupID != "" {
			g, _ = c.Group(ctx, sc.GroupID)
		}
		if resolved, sortBy := c.resolveQuickPresetItems(ctx, actor, sc.GroupID, g, backends, subRow.sub.DefaultPresetID); len(resolved) > 0 {
			items = resolved
			if params.SortBy == "" && sortBy != "" {
				params.SortBy = sortBy
			}
		}
	}

	submitReq := SubmitRequest{
		GroupID:        sc.GroupID,
		PerNodeLimit:   perNodeLimit,
		Input:          InputRequest{Kind: subscriptionInputKind(subRow.sub.SourceKind), Value: plainSource},
		Filter:         filter,
		Items:          items,
		Backends:       backends,
		Params:         &params,
		RuleID:         ruleID,
		SubscriptionID: sc.SubscriptionID,
		ScheduleID:     sc.ID,
		Direct:         true,
	}
	if background && sc.GroupID != "" {
		ctx = withScheduledGroupExecution(ctx, sc.GroupID)
	}
	return c.submitDirectWithNodes(ctx, actor, submitReq, "", false, nil, nil, nil)
}

type scheduledGroupExecKey struct{}

func withScheduledGroupExecution(ctx context.Context, groupID string) context.Context {
	return context.WithValue(ctx, scheduledGroupExecKey{}, groupID)
}

func isScheduledGroupExecution(ctx context.Context, groupID string) bool {
	if groupID == "" || ctx == nil {
		return false
	}
	v, _ := ctx.Value(scheduledGroupExecKey{}).(string)
	return v == groupID
}

// recordScheduleFailure increments consecutive_failures and automatically
// pauses the schedule when immediatePause is true (e.g., quota exhausted) or
// when consecutive_failures reaches the configured threshold.
func (c *Controller) recordScheduleFailure(ctx context.Context, sc Schedule, settings NotificationSettings, reason string, immediatePause bool, now time.Time) {
	failures := sc.ConsecutiveFailures + 1
	maxFailures := settings.MaxConsecutiveFailures
	if maxFailures <= 0 {
		maxFailures = DefaultMaxConsecutiveFailures
	}
	shouldPause := immediatePause || failures >= maxFailures
	enabledInt := 1
	pausedReason := ""
	if shouldPause {
		enabledInt = 0
		pausedReason = reason
		if !immediatePause {
			pausedReason = fmt.Sprintf("连续失败 %d 次，已自动暂停：%s", failures, reason)
		}
	}
	_, _ = c.store.db.ExecContext(ctx, `UPDATE schedules
		SET enabled=?, consecutive_failures=?, paused_reason=?, last_run_at=?, last_status='failed', updated_at=?
		WHERE id=?`,
		enabledInt, failures, pausedReason, now.UnixNano(), now.UnixNano(), sc.ID,
	)
	if shouldPause {
		sc.Enabled = false
		sc.ConsecutiveFailures = failures
		sc.PausedReason = pausedReason
		c.dispatchScheduleCircuitBreakerAlert(ctx, sc, settings, pausedReason)
	}
}

func (c *Controller) tripScheduleBreaker(ctx context.Context, sc Schedule, settings NotificationSettings, reason string, now time.Time) {
	c.recordScheduleFailure(ctx, sc, settings, reason, true, now)
}

// ---------------------------------------------------------------------------
// HTTP routes for schedules

func (s *Server) scheduleRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/schedules", func(w http.ResponseWriter, r *http.Request) {
		actor, ok := s.identityActor(w, r)
		if !ok {
			return
		}
		q := r.URL.Query()
		res, err := s.ctrl.ListSchedules(r.Context(), actor, q.Get("group_id"), q.Get("subscription_id"))
		identityResponse(w, res, err)
	})
	mux.HandleFunc("POST /v1/schedules", func(w http.ResponseWriter, r *http.Request) {
		actor, ok := s.identityActor(w, r)
		if !ok {
			return
		}
		var req ScheduleInput
		if !decode(w, r, &req) {
			return
		}
		sc, err := s.ctrl.CreateSchedule(r.Context(), actor, req)
		if err != nil {
			writeError(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusCreated, sc)
	})
	mux.HandleFunc("PUT /v1/schedules/{id}", func(w http.ResponseWriter, r *http.Request) {
		actor, ok := s.identityActor(w, r)
		if !ok {
			return
		}
		var req ScheduleInput
		if !decode(w, r, &req) {
			return
		}
		sc, err := s.ctrl.UpdateSchedule(r.Context(), actor, r.PathValue("id"), req)
		identityResponse(w, sc, err)
	})
	mux.HandleFunc("DELETE /v1/schedules/{id}", func(w http.ResponseWriter, r *http.Request) {
		actor, ok := s.identityActor(w, r)
		if !ok {
			return
		}
		err := s.ctrl.DeleteSchedule(r.Context(), actor, r.PathValue("id"))
		identityResponse(w, map[string]bool{"deleted": err == nil}, err)
	})
	mux.HandleFunc("POST /v1/schedules/{id}/toggle", func(w http.ResponseWriter, r *http.Request) {
		actor, ok := s.identityActor(w, r)
		if !ok {
			return
		}
		var req struct {
			Enabled *bool `json:"enabled,omitempty"`
		}
		if !decodeOptional(w, r, &req) {
			return
		}
		sc, err := s.ctrl.ToggleSchedule(r.Context(), actor, r.PathValue("id"), req.Enabled)
		identityResponse(w, sc, err)
	})
	mux.HandleFunc("POST /v1/schedules/{id}/run-now", func(w http.ResponseWriter, r *http.Request) {
		actor, ok := s.identityActor(w, r)
		if !ok {
			return
		}
		st, err := s.ctrl.RunScheduleNow(r.Context(), actor, r.PathValue("id"))
		if err != nil {
			writeError(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusCreated, st)
	})
	mux.HandleFunc("POST /v1/schedules/preview-cron", func(w http.ResponseWriter, r *http.Request) {
		actor, ok := s.identityActor(w, r)
		if !ok {
			return
		}
		var req CronPreviewRequest
		if !decode(w, r, &req) {
			return
		}
		res, err := s.ctrl.PreviewCron(r.Context(), actor, req)
		identityResponse(w, res, err)
	})
}
