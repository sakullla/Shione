package control

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/model"
)

const (
	// DefaultRetentionDays is the default test record retention window (7 days).
	DefaultRetentionDays = 7
	// MaxRetentionDays is the upper bound for timed retention in days.
	MaxRetentionDays = 3650
	// EphemeralTTL is the in-memory viewing/export window for zero-retention tasks.
	EphemeralTTL = 15 * time.Minute
)

// RetentionPolicy controls how long completed test records are retained.
// Days == 0 means zero-retention (in-memory viewing window only; scrubbed from
// SQLite on completion). Days == -1 means keep forever. Days > 0 retains N days.
type RetentionPolicy struct {
	Days int `json:"days"`
}

// RetentionStatus reports the active policy and stored task footprint.
type RetentionStatus struct {
	Days            int        `json:"days"`
	StoredTasks     int        `json:"stored_tasks"`
	EphemeralTasks  int        `json:"ephemeral_tasks"`
	OldestTaskAt    *time.Time `json:"oldest_task_at,omitempty"`
	LastCleanupAt   *time.Time `json:"last_cleanup_at,omitempty"`
	LastPurgedCount int        `json:"last_purged_count"`
}

type ephemeralEntry struct {
	TaskID       string
	ReportNumber int64
	ActorID      string
	GroupID      string
	ExpiresAt    time.Time
	Status       model.TaskStatus
	Result       TaskResult
	Summary      TaskSummary
}

func validateRetentionDays(days int) error {
	if days == -1 || days == 0 || (days >= 1 && days <= MaxRetentionDays) {
		return nil
	}
	return requestError(CodeInvalid, "retention days must be -1 (forever), 0 (zero-retention), or between 1 and %d", MaxRetentionDays)
}

// RetentionDays returns the effective retention days (persisted setting -> config default -> 7).
func (c *Controller) RetentionDays(ctx context.Context) int {
	var raw string
	err := c.store.db.QueryRowContext(ctx, "SELECT value FROM system_settings WHERE key='retention'").Scan(&raw)
	if err == nil && raw != "" {
		var p RetentionPolicy
		if json.Unmarshal([]byte(raw), &p) == nil && validateRetentionDays(p.Days) == nil {
			return p.Days
		}
	}
	if c.cfg.DefaultRetentionDays != nil && validateRetentionDays(*c.cfg.DefaultRetentionDays) == nil {
		return *c.cfg.DefaultRetentionDays
	}
	return DefaultRetentionDays
}

// SetRetentionDays updates the instance retention policy (admin only) and
// immediately purges newly expired terminal tasks when Days >= 0.
func (c *Controller) SetRetentionDays(ctx context.Context, actor string, days int) (RetentionStatus, int, error) {
	if _, err := c.requireAdmin(actor); err != nil {
		return RetentionStatus{}, 0, err
	}
	if err := validateRetentionDays(days); err != nil {
		return RetentionStatus{}, 0, err
	}
	if err := c.saveRetentionSetting(ctx, actor, days); err != nil {
		return RetentionStatus{}, 0, err
	}
	purged := 0
	if days >= 0 {
		n, err := c.PurgeExpiredTasks(ctx)
		if err != nil {
			return RetentionStatus{}, 0, err
		}
		purged = n
	}
	status, err := c.RetentionStatus(ctx, actor)
	return status, purged, err
}

func (c *Controller) saveRetentionSetting(ctx context.Context, actor string, days int) error {
	raw, err := json.Marshal(RetentionPolicy{Days: days})
	if err != nil {
		return err
	}
	now := c.now().UnixNano()
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `INSERT INTO system_settings(key,value,updated_at) VALUES('retention',?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`, string(raw), now); err != nil {
		return err
	}
	if actor != "" {
		if err = auditIdentity(tx, now, actor, "", "settings.retention", strconv.Itoa(days)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// RetentionStatus returns the current retention policy and storage counts (admin only).
func (c *Controller) RetentionStatus(ctx context.Context, actor string) (RetentionStatus, error) {
	if _, err := c.requireAdmin(actor); err != nil {
		return RetentionStatus{}, err
	}
	return c.retentionStatus(ctx)
}

func (c *Controller) retentionStatus(ctx context.Context) (RetentionStatus, error) {
	c.sweepEphemeral()
	st := RetentionStatus{Days: c.RetentionDays(ctx)}
	var oldest sql.NullInt64
	if err := c.store.db.QueryRowContext(ctx, "SELECT count(*), min(created_at) FROM tasks").Scan(&st.StoredTasks, &oldest); err != nil {
		return st, err
	}
	if oldest.Valid && oldest.Int64 > 0 {
		t := time.Unix(0, oldest.Int64)
		st.OldestTaskAt = &t
	}
	c.ephemeralMu.RLock()
	st.EphemeralTasks = len(c.ephemeral)
	if !c.lastCleanupAt.IsZero() {
		t := c.lastCleanupAt
		st.LastCleanupAt = &t
	}
	st.LastPurgedCount = c.lastPurgedCount
	c.ephemeralMu.RUnlock()
	return st, nil
}

func (c *Controller) markEphemeralPending(taskID string) {
	c.ephemeralMu.Lock()
	c.ephemeralPending[taskID] = true
	c.ephemeralMu.Unlock()
}

func (c *Controller) isEphemeralPending(taskID string) bool {
	c.ephemeralMu.RLock()
	ok := c.ephemeralPending[taskID]
	c.ephemeralMu.RUnlock()
	return ok
}

func (c *Controller) sweepEphemeral() {
	now := c.now()
	c.ephemeralMu.Lock()
	defer c.ephemeralMu.Unlock()
	for id, entry := range c.ephemeral {
		if !now.Before(entry.ExpiresAt) {
			delete(c.ephemeralByNum, entry.ReportNumber)
			delete(c.ephemeral, id)
		}
	}
}

func (c *Controller) getEphemeral(id string) (*ephemeralEntry, bool) {
	c.sweepEphemeral()
	c.ephemeralMu.RLock()
	entry, ok := c.ephemeral[id]
	c.ephemeralMu.RUnlock()
	return entry, ok
}

func (c *Controller) getEphemeralByNumber(num int64) (*ephemeralEntry, bool) {
	c.sweepEphemeral()
	c.ephemeralMu.RLock()
	id, ok := c.ephemeralByNum[num]
	var entry *ephemeralEntry
	if ok {
		entry, ok = c.ephemeral[id]
	}
	c.ephemeralMu.RUnlock()
	return entry, ok
}

func (c *Controller) authorizeEphemeral(ctx context.Context, actor string, entry *ephemeralEntry, summaryOnly bool) error {
	if actor == "" {
		return requestError(CodeUnauthorized, "authentication required")
	}
	if entry.GroupID != "" {
		resolved, g, err := c.scopeActor(ctx, actor, entry.GroupID, false)
		if err != nil {
			return err
		}
		if !summaryOnly && g.Policy.PrivateDetails && resolved != entry.ActorID {
			if _, err = c.RequireGroup(ctx, resolved, entry.GroupID, true); err != nil {
				return err
			}
		}
		return nil
	}
	u, err := c.requireUser(actor)
	if err != nil {
		return err
	}
	if entry.ActorID != u.ID && u.Role != RoleAdmin {
		return requestError(CodeForbidden, "task belongs to another user")
	}
	return nil
}

// finalizeEphemeralLocked snapshots a completed zero-retention task into the
// in-memory viewing window and scrubs all persistent SQLite records while
// preserving sanitized monthly usage counters. Caller must hold taskLock(taskID).
func (c *Controller) finalizeEphemeralLocked(ctx context.Context, taskID string) error {
	rec, err := c.store.loadTask(taskID)
	if err != nil {
		if IsCode(err, CodeNotFound) {
			c.ephemeralMu.Lock()
			delete(c.ephemeralPending, taskID)
			c.ephemeralMu.Unlock()
			return nil
		}
		return err
	}
	if !rec.Task.State.Terminal() {
		return nil
	}
	status, result, summary, err := c.buildTaskSnapshots(ctx, rec)
	if err != nil {
		return err
	}
	expires := c.now().Add(EphemeralTTL)
	status.Ephemeral = true
	status.ExpiresAt = &expires
	result.Ephemeral = true
	result.ExpiresAt = &expires

	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := rollupAndDeleteTaskTx(ctx, tx, taskID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}

	entry := &ephemeralEntry{
		TaskID:       taskID,
		ReportNumber: rec.ReportNumber,
		ActorID:      rec.Task.UserID,
		GroupID:      rec.GroupID,
		ExpiresAt:    expires,
		Status:       status,
		Result:       result,
		Summary:      summary,
	}
	c.ephemeralMu.Lock()
	delete(c.ephemeralPending, taskID)
	c.ephemeral[taskID] = entry
	if rec.ReportNumber > 0 {
		c.ephemeralByNum[rec.ReportNumber] = taskID
	}
	c.ephemeralMu.Unlock()
	return nil
}

func (c *Controller) buildTaskSnapshots(ctx context.Context, rec *taskRecord) (model.TaskStatus, TaskResult, TaskSummary, error) {
	status := statusOf(rec)
	status.BackendNames = c.backendNames(ctx, rec.Task.Backends)
	if status.Progress.NodesTotal == 0 && len(rec.Nodes) > 0 {
		status.Progress.NodesTotal = len(rec.Nodes)
	}
	measurements, err := c.store.loadMeasurements(rec.Task.ID)
	if err != nil {
		return model.TaskStatus{}, TaskResult{}, TaskSummary{}, err
	}
	scriptRuns, err := c.store.loadScriptRuns(rec.Task.ID)
	if err != nil {
		return model.TaskStatus{}, TaskResult{}, TaskSummary{}, err
	}
	runs, err := c.store.loadBackendRuns(rec.Task.ID)
	if err != nil {
		return model.TaskStatus{}, TaskResult{}, TaskSummary{}, err
	}
	sortMeasurements(measurements, rec.Nodes, rec.Task.Selection, rec.Task.Backends)
	nodeOrder := make([]string, len(rec.Nodes))
	nodeProtocols := make(map[string]string, len(rec.Nodes))
	nodeNames := make(map[string]string, len(rec.Nodes))
	for i, node := range rec.Nodes {
		nodeOrder[i] = node.InstanceID
		nodeNames[node.InstanceID] = node.Name
		nodeProtocols[node.InstanceID] = node.Protocol
	}
	keys, err := c.nodeKeys(ctx, rec)
	if err != nil {
		return model.TaskStatus{}, TaskResult{}, TaskSummary{}, err
	}
	result := TaskResult{
		StartedAt: rec.Task.Progress.StartedAt,
		NodeKeys:  keys,
		ActorID:   rec.Task.UserID,
		GroupID:   rec.GroupID,
		CreatedAt: rec.Task.CreatedAt,
		SortBy:    rec.Params.SortBy,
		ResultSet: model.ResultSet{
			BackendNames:  status.BackendNames,
			TaskID:        rec.Task.ID,
			State:         rec.Task.State,
			NodeOrder:     nodeOrder,
			NodeNames:     nodeNames,
			NodeProtocols: nodeProtocols,
			SelectedItems: append([]string(nil), rec.Task.Selection.Selected...),
			Backends:      append([]string(nil), rec.Task.Backends...),
			Selection:     rec.Task.Selection,
			Measurements:  measurements,
			Failure:       rec.Task.Failure,
			GeneratedAt:   rec.Task.UpdatedAt,
		},
		ScriptRuns: scriptRuns,
	}
	for _, id := range rec.Task.Backends {
		run := runs[id]
		if run.BackendID == "" {
			run.BackendID = id
			run.State = RunPending
		}
		result.BackendRuns = append(result.BackendRuns, run)
	}
	if result.BackendSpeed, err = c.frozenSpeeds(ctx, rec.Task.ID); err != nil {
		return model.TaskStatus{}, TaskResult{}, TaskSummary{}, err
	}
	c.populateResultMeta(ctx, rec, &result)
	c.publicResult(&result, rec.Nodes)

	summary := TaskSummary{
		Diagnostic: rec.Params.Diagnostic != "",
		Progress:   rec.Task.Progress,
		State:      rec.Task.State,
		Nodes:      len(rec.Nodes),
	}
	summary.Progress.Backends = nil
	byNodeOK := make(map[string]bool, len(rec.Nodes))
	byNodeFail := make(map[string]bool, len(rec.Nodes))
	for _, m := range result.Measurements {
		if observationCompleted(m) {
			byNodeOK[m.NodeID] = true
		} else if m.Status != model.StatusSkipped {
			byNodeFail[m.NodeID] = true
		}
	}
	for _, n := range rec.Nodes {
		if byNodeFail[n.InstanceID] {
			summary.Failed++
		} else if byNodeOK[n.InstanceID] {
			summary.Successful++
		}
	}
	return status, result, summary, nil
}

// rollupAndDeleteTaskTx preserves sanitized monthly usage counters before
// removing the task and all cascading child records (inputs, nodes, measurements).
func rollupAndDeleteTaskTx(ctx context.Context, tx *sql.Tx, taskID string) error {
	var (
		userID, groupID, period string
		started, up, down       int64
	)
	err := tx.QueryRowContext(ctx, `
		SELECT t.user_id, t.group_id, b.period, b.started, coalesce(sum(a.up),0), coalesce(sum(a.down),0)
		FROM tasks t
		JOIN task_budget b ON b.task_id = t.id
		LEFT JOIN attempt_usage a ON a.task_id = t.id
		WHERE t.id = ?
		GROUP BY t.id`, taskID).Scan(&userID, &groupID, &period, &started, &up, &down)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil && period != "" && (started > 0 || up > 0 || down > 0) {
		if _, err = tx.ExecContext(ctx, `
			INSERT INTO usage_archive(period, group_id, user_id, backend_id, tasks, up, down)
			VALUES(?, ?, ?, '', ?, ?, ?)
			ON CONFLICT(period, group_id, user_id, backend_id) DO UPDATE SET
				tasks = tasks + excluded.tasks,
				up = up + excluded.up,
				down = down + excluded.down`,
			period, groupID, userID, started, up, down); err != nil {
			return err
		}
	}
	if err == nil && period != "" {
		if err = archiveBackendUsageTx(ctx, tx, taskID, period, groupID, userID, started); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM drafts WHERE task_id = ?", taskID); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM tasks WHERE id = ?", taskID); err != nil {
		return err
	}
	return nil
}

// archiveBackendUsageTx splits a task's usage by backend so backend quotas
// keep counting it after the task is deleted. It follows readBackendUsage
// exactly: only the backends frozen in task_budget.caps are counted, each once
// when the task started, with bytes from that backend's attempts; so cleanup
// never changes backend usage. The row with an empty backend_id written by the
// caller stays the space total.
func archiveBackendUsageTx(ctx context.Context, tx *sql.Tx, taskID, period, groupID, userID string, started int64) error {
	rows, err := tx.QueryContext(ctx, `
		SELECT k.backend, coalesce(sum(a.up),0), coalesce(sum(a.down),0)
		FROM (SELECT DISTINCT j.key AS backend FROM task_budget b, json_each(CASE WHEN json_valid(b.caps) THEN b.caps ELSE '{}' END) j WHERE b.task_id = ?) k
		LEFT JOIN attempt_usage a ON a.task_id = ? AND a.backend = k.backend
		GROUP BY k.backend`, taskID, taskID)
	if err != nil {
		return err
	}
	type split struct {
		backend  string
		up, down int64
	}
	var splits []split
	for rows.Next() {
		var s split
		if err = rows.Scan(&s.backend, &s.up, &s.down); err != nil {
			rows.Close()
			return err
		}
		splits = append(splits, s)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, s := range splits {
		if s.backend == "" || (started == 0 && s.up == 0 && s.down == 0) {
			continue
		}
		if _, err = tx.ExecContext(ctx, `
			INSERT INTO usage_archive(period, group_id, user_id, backend_id, tasks, up, down)
			VALUES(?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(period, group_id, user_id, backend_id) DO UPDATE SET
				tasks = tasks + excluded.tasks,
				up = up + excluded.up,
				down = down + excluded.down`,
			period, groupID, userID, s.backend, started, s.up, s.down); err != nil {
			return err
		}
	}
	return nil
}

// PurgeExpiredTasks physically removes terminal tasks older than the configured
// retention window (or all terminal tasks when retention is 0) and expired drafts.
func (c *Controller) PurgeExpiredTasks(ctx context.Context) (int, error) {
	c.sweepEphemeral()
	now := c.now()
	days := c.RetentionDays(ctx)
	if _, err := c.store.db.ExecContext(ctx, "DELETE FROM drafts WHERE expires <= ?", now.Unix()); err != nil {
		return 0, err
	}
	if days < 0 {
		return 0, nil
	}
	var cutoff int64
	if days == 0 {
		cutoff = now.Add(time.Second).UnixNano()
	} else {
		cutoff = now.Add(-time.Duration(days) * 24 * time.Hour).UnixNano()
	}
	rows, err := c.store.db.QueryContext(ctx,
		`SELECT id FROM tasks WHERE state IN (?,?,?,?) AND updated_at < ? ORDER BY updated_at`,
		string(model.TaskCompleted), string(model.TaskPartial), string(model.TaskFailed), string(model.TaskCanceled), cutoff)
	if err != nil {
		return 0, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()

	purged := 0
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	for _, id := range ids {
		if err := rollupAndDeleteTaskTx(ctx, tx, id); err != nil {
			return 0, err
		}
		purged++
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM subscription_metrics WHERE recorded_at < ?", cutoff); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	c.ephemeralMu.Lock()
	c.lastCleanupAt = now
	c.lastPurgedCount = purged
	c.ephemeralMu.Unlock()
	return purged, nil
}

// PurgeAllTasks removes every terminal task across the instance (admin only).
func (c *Controller) PurgeAllTasks(ctx context.Context, actor string) (int, RetentionStatus, error) {
	if _, err := c.requireAdmin(actor); err != nil {
		return 0, RetentionStatus{}, err
	}
	rows, err := c.store.db.QueryContext(ctx,
		`SELECT id FROM tasks WHERE state IN (?,?,?,?)`,
		string(model.TaskCompleted), string(model.TaskPartial), string(model.TaskFailed), string(model.TaskCanceled))
	if err != nil {
		return 0, RetentionStatus{}, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, RetentionStatus{}, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, RetentionStatus{}, err
	}
	rows.Close()

	purged := 0
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, RetentionStatus{}, err
	}
	defer tx.Rollback()
	for _, id := range ids {
		if err := rollupAndDeleteTaskTx(ctx, tx, id); err != nil {
			return 0, RetentionStatus{}, err
		}
		purged++
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM subscription_metrics"); err != nil {
		return 0, RetentionStatus{}, err
	}
	if err := auditIdentity(tx, c.now().UnixNano(), actor, "", "tasks.purge_all", fmt.Sprintf("%d", purged)); err != nil {
		return 0, RetentionStatus{}, err
	}
	if err := tx.Commit(); err != nil {
		return 0, RetentionStatus{}, err
	}
	c.ephemeralMu.Lock()
	c.ephemeral = map[string]*ephemeralEntry{}
	c.ephemeralByNum = map[int64]string{}
	c.lastCleanupAt = c.now()
	c.lastPurgedCount = purged
	c.ephemeralMu.Unlock()

	status, err := c.retentionStatus(ctx)
	return purged, status, err
}

const MaxBatchDeleteTasks = 200

// BatchDeleteResult reports the outcome of POST /v1/tasks/batch-delete.
type BatchDeleteResult struct {
	Deleted int      `json:"deleted"`
	Skipped []string `json:"skipped"`
}

func (c *Controller) authorizeDeletePersisted(ctx context.Context, actor string, rec *taskRecord) error {
	if !rec.Task.State.Terminal() {
		return requestError(CodeConflict, "active task cannot be deleted; cancel it first")
	}
	if validTelegramID(actor) {
		var err error
		actor, err = c.ResolveTelegram(ctx, actor)
		if err != nil {
			return err
		}
	}
	if rec.GroupID != "" {
		if rec.Task.UserID != actor {
			if _, err := c.RequireGroup(ctx, actor, rec.GroupID, true); err != nil {
				return err
			}
		}
		return nil
	}
	u, err := c.requireUser(actor)
	if err != nil {
		return err
	}
	if rec.Task.UserID != u.ID && u.Role != RoleAdmin {
		return requestError(CodeForbidden, "task belongs to another user")
	}
	return nil
}

func (c *Controller) authorizeDeleteEphemeral(ctx context.Context, actor string, entry *ephemeralEntry) error {
	if err := c.authorizeEphemeral(ctx, actor, entry, false); err != nil {
		return err
	}
	if entry.GroupID != "" {
		resolved := actor
		if validTelegramID(resolved) {
			var err error
			resolved, err = c.ResolveTelegram(ctx, resolved)
			if err != nil {
				return err
			}
		}
		if entry.ActorID != resolved {
			if _, err := c.RequireGroup(ctx, resolved, entry.GroupID, true); err != nil {
				return err
			}
		}
	}
	return nil
}

// DeleteTask destroys an in-memory ephemeral task immediately or deletes a
// persisted terminal task owned by actor (or managed by an admin).
func (c *Controller) DeleteTask(ctx context.Context, actor, id string) error {
	if entry, ok := c.getEphemeral(id); ok {
		if err := c.authorizeDeleteEphemeral(ctx, actor, entry); err != nil {
			return err
		}
		c.ephemeralMu.Lock()
		delete(c.ephemeralByNum, entry.ReportNumber)
		delete(c.ephemeral, id)
		c.ephemeralMu.Unlock()
		return nil
	}
	rec, err := c.viewTask(ctx, actor, id)
	if err != nil {
		return err
	}
	if err := c.authorizeDeletePersisted(ctx, actor, rec); err != nil {
		return err
	}
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := rollupAndDeleteTaskTx(ctx, tx, id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if removed, remaining := c.scheduler.removeQueued(id); removed {
		for _, qid := range remaining {
			c.publishTaskStatus(ctx, qid)
		}
	}
	c.publishTaskStatus(ctx, id)
	return nil
}

// BatchDeleteTasks deletes up to MaxBatchDeleteTasks authorized terminal tasks
// while preserving monthly space and per-backend usage via rollupAndDeleteTaskTx.
// Active, missing, or unauthorized task IDs are skipped rather than failing the batch.
func (c *Controller) BatchDeleteTasks(ctx context.Context, actor string, taskIDs []string) (BatchDeleteResult, error) {
	if strings.TrimSpace(actor) == "" {
		return BatchDeleteResult{}, requestError(CodeUnauthorized, "authentication required")
	}
	if len(taskIDs) == 0 {
		return BatchDeleteResult{}, requestError(CodeInvalid, "at least one task id is required")
	}
	if len(taskIDs) > MaxBatchDeleteTasks {
		return BatchDeleteResult{}, requestError(CodeInvalid, "at most %d task_ids are allowed per request", MaxBatchDeleteTasks)
	}

	unique := make([]string, 0, len(taskIDs))
	seen := make(map[string]bool, len(taskIDs))
	for _, raw := range taskIDs {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		unique = append(unique, id)
	}
	if len(unique) == 0 {
		return BatchDeleteResult{}, requestError(CodeInvalid, "at least one task id is required")
	}

	res := BatchDeleteResult{Skipped: []string{}}
	var (
		persistedIDs []string
		ephemeralIDs []string
	)
	for _, id := range unique {
		if entry, ok := c.getEphemeral(id); ok {
			if err := c.authorizeDeleteEphemeral(ctx, actor, entry); err != nil {
				if IsCode(err, CodeForbidden) || IsCode(err, CodeNotFound) || IsCode(err, CodeUnauthorized) {
					res.Skipped = append(res.Skipped, id)
					continue
				}
				return BatchDeleteResult{}, err
			}
			ephemeralIDs = append(ephemeralIDs, id)
			continue
		}
		rec, err := c.viewTask(ctx, actor, id)
		if err != nil {
			if IsCode(err, CodeNotFound) || IsCode(err, CodeForbidden) || IsCode(err, CodeUnauthorized) {
				res.Skipped = append(res.Skipped, id)
				continue
			}
			return BatchDeleteResult{}, err
		}
		if err := c.authorizeDeletePersisted(ctx, actor, rec); err != nil {
			if IsCode(err, CodeConflict) || IsCode(err, CodeForbidden) || IsCode(err, CodeNotFound) || IsCode(err, CodeUnauthorized) {
				res.Skipped = append(res.Skipped, id)
				continue
			}
			return BatchDeleteResult{}, err
		}
		persistedIDs = append(persistedIDs, id)
	}

	if len(persistedIDs) > 0 {
		tx, err := c.store.db.BeginTx(ctx, nil)
		if err != nil {
			return BatchDeleteResult{}, err
		}
		defer tx.Rollback()
		for _, id := range persistedIDs {
			var state string
			err := tx.QueryRowContext(ctx, "SELECT state FROM tasks WHERE id = ?", id).Scan(&state)
			if errors.Is(err, sql.ErrNoRows) || (err == nil && !model.TaskState(state).Terminal()) {
				res.Skipped = append(res.Skipped, id)
				continue
			}
			if err != nil {
				return BatchDeleteResult{}, err
			}
			if err := rollupAndDeleteTaskTx(ctx, tx, id); err != nil {
				return BatchDeleteResult{}, err
			}
			res.Deleted++
		}
		if err := tx.Commit(); err != nil {
			return BatchDeleteResult{}, err
		}
	}

	if len(ephemeralIDs) > 0 {
		c.ephemeralMu.Lock()
		for _, id := range ephemeralIDs {
			if entry, ok := c.ephemeral[id]; ok {
				delete(c.ephemeralByNum, entry.ReportNumber)
				delete(c.ephemeral, id)
				res.Deleted++
			} else {
				res.Skipped = append(res.Skipped, id)
			}
		}
		c.ephemeralMu.Unlock()
	}

	return res, nil
}

// ClearTasks deletes all terminal tasks visible to actor in the specified scope.
func (c *Controller) ClearTasks(ctx context.Context, actor, groupID string) (int, error) {
	var (
		query string
		args  []any
	)
	if groupID == "" {
		u, err := c.requireAuthorized(actor)
		if err != nil {
			return 0, err
		}
		if u.Role == RoleAdmin {
			query = `SELECT id FROM tasks WHERE group_id='' AND state IN (?,?,?,?)`
			args = []any{string(model.TaskCompleted), string(model.TaskPartial), string(model.TaskFailed), string(model.TaskCanceled)}
		} else {
			query = `SELECT id FROM tasks WHERE group_id='' AND user_id=? AND state IN (?,?,?,?)`
			args = []any{u.ID, string(model.TaskCompleted), string(model.TaskPartial), string(model.TaskFailed), string(model.TaskCanceled)}
		}
	} else {
		resolved, _, err := c.scopeActor(ctx, actor, groupID, true)
		if err != nil {
			return 0, err
		}
		_ = resolved
		query = `SELECT id FROM tasks WHERE group_id=? AND state IN (?,?,?,?)`
		args = []any{groupID, string(model.TaskCompleted), string(model.TaskPartial), string(model.TaskFailed), string(model.TaskCanceled)}
	}
	rows, err := c.store.db.QueryContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()
	if len(ids) == 0 {
		return 0, nil
	}
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	for _, id := range ids {
		if err := rollupAndDeleteTaskTx(ctx, tx, id); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return len(ids), nil
}

// DeleteRule removes a saved rule owned by actor (or managed by admin / group admin)
// and clears any dangling user_preferences.default_rule_id references.
func (c *Controller) DeleteRule(ctx context.Context, actor, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return requestError(CodeInvalid, "rule id is required")
	}
	rule, err := c.store.loadRule(id)
	if err != nil {
		return err
	}
	if rule.GroupID != "" {
		resolved, _, err := c.scopeActor(ctx, actor, rule.GroupID, true)
		if err != nil {
			return err
		}
		actor = resolved
	} else {
		u, err := c.requireAuthorized(actor)
		if err != nil {
			return err
		}
		if u.Role != RoleAdmin && u.ID != rule.OwnerID {
			return requestError(CodeForbidden, "rule belongs to another user")
		}
		actor = u.ID
	}
	now := c.now()
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "DELETE FROM rules WHERE id=?", id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE subscriptions SET default_rule_id='' WHERE default_rule_id=?", id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE schedules SET rule_id='' WHERE rule_id=?", id); err != nil {
		return err
	}
	if err = clearDefaultRuleRefsTx(ctx, tx, id, now); err != nil {
		return err
	}
	if rule.GroupID != "" {
		if err = auditIdentity(tx, now.UnixNano(), actor, rule.GroupID, "rule.delete", id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func clearDefaultRuleRefsTx(ctx context.Context, tx *sql.Tx, ruleID string, now time.Time) error {
	rows, err := tx.QueryContext(ctx, `SELECT user_id, prefs_json FROM user_preferences
		WHERE json_valid(prefs_json) AND json_extract(prefs_json, '$.default_rule_id') = ?`, ruleID)
	if err != nil {
		return err
	}
	type prefRow struct {
		userID string
		raw    string
	}
	var matches []prefRow
	for rows.Next() {
		var r prefRow
		if err := rows.Scan(&r.userID, &r.raw); err != nil {
			rows.Close()
			return err
		}
		matches = append(matches, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, m := range matches {
		var prefs UserPreferences
		if err := json.Unmarshal([]byte(m.raw), &prefs); err != nil {
			return err
		}
		if prefs.DefaultRuleID != ruleID {
			continue
		}
		prefs.DefaultRuleID = ""
		prefs.UpdatedAt = now
		updated, err := json.Marshal(prefs)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE user_preferences SET prefs_json = ?, updated_at = ? WHERE user_id = ?`,
			string(updated), now.UnixNano(), m.userID); err != nil {
			return err
		}
	}
	return nil
}
