package control

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/tideecho/tideecho/internal/diagnostics"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/importer"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

func applyUsage(tx *sql.Tx, r Receipt) (bool, error) {
	if r.Usage.UploadBytes < 0 || r.Usage.DownloadBytes < 0 {
		return false, requestError(CodeInvalid, "negative payload count")
	}
	result, err := tx.Exec(`INSERT INTO attempt_usage(task_id,backend,attempt,seq,up,down) VALUES(?,?,?,?,?,?)
 ON CONFLICT(task_id,backend,attempt) DO UPDATE SET seq=excluded.seq,up=excluded.up,down=excluded.down
 WHERE (excluded.seq>seq OR (? AND excluded.seq=seq)) AND excluded.up>=up AND excluded.down>=down`,
		r.TaskID, r.BackendID, r.Attempt, r.Sequence, r.Usage.UploadBytes, r.Usage.DownloadBytes, r.Final)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

func (c *Controller) Cancel(ctx context.Context, actor, id string) (model.TaskStatus, error) {
	if _, err := c.actionTask(ctx, actor, id, true); err != nil {
		return model.TaskStatus{}, err
	}
	removedFromQueue, remainingQueued := c.scheduler.removeQueued(id)
	unlock := c.lockTask(id)
	err := c.cancelState(ctx, id)
	var terminalSnap *terminalTaskSnapshot
	if err == nil {
		isEphemeral := c.isEphemeralPending(id) || c.RetentionDays(ctx) == 0
		if rec, lErr := c.store.loadTask(id); lErr == nil && rec.Task.State.Terminal() {
			measurements, _ := c.store.loadMeasurements(id)
			terminalSnap = c.buildTerminalTaskSnapshot(rec, measurements, isEphemeral)
		}
		if isEphemeral {
			_ = c.finalizeEphemeralLocked(ctx, id)
		}
	}
	unlock()
	if err != nil {
		return model.TaskStatus{}, err
	}
	if terminalSnap != nil {
		c.dispatchTerminalObservation(ctx, terminalSnap)
	}
	c.clearPipelineSignals(id)
	if removedFromQueue {
		for _, qid := range remainingQueued {
			c.publishTaskStatus(ctx, qid)
		}
	}
	c.publishTaskStatus(ctx, id)
	// The running monitor observes the durable request. A newly reopened control
	// can also contact each original worker directly without waiting for the queue.
	runs, err := c.store.loadBackendRuns(id)
	if err != nil {
		return model.TaskStatus{}, err
	}
	for _, run := range runs {
		if run.Attempt <= 0 || backendTerminal(run.State) {
			continue
		}
		b, e := c.store.loadBackend(run.BackendID)
		if e != nil {
			if IsCode(e, CodeNotFound) {
				_, agent, aerr := c.isAgentBackend(ctx, run.BackendID)
				if aerr != nil {
					return model.TaskStatus{}, aerr
				}
				if serr := c.settleDeletedBackendAttempt(ctx, id, run.BackendID, run.Attempt, agent); serr != nil {
					return model.TaskStatus{}, serr
				}
			}
			continue
		}
		executor, release, e := c.acquire(b)
		if e != nil {
			continue
		}
		defer release()
		m, ok := executor.(worker.ManagedExecutor)
		if !ok {
			continue
		}
		prior, e := c.loadDispatch(ctx, id, b.ID, run.Attempt)
		if e != nil {
			return model.TaskStatus{}, e
		}
		durable := prior.journal != ""
		if prior.journal != "" {
			m, e = bindJournal(executor, prior.journal)
			if e != nil {
				continue
			}
		} else {
			caps, cErr := c.backendCapabilities(ctx, b, m)
			durable = cErr != nil || caps.Durable
		}
		cancelled, e := m.Cancel(ctx, id, b.ID, run.Attempt)
		if e == nil {
			_, err = c.observe(ctx, id, b.ID, run.Attempt, cancelled, durable)
			if err != nil {
				return model.TaskStatus{}, err
			}
		} else if !durable {
			if serr := c.settleNonDurableAttempt(ctx, id, b.ID, run.Attempt, worker.ExecStatus{}, "executor_canceled", importer.Redact(e.Error())); serr != nil {
				return model.TaskStatus{}, serr
			}
		}
	}
	return c.Status(ctx, actor, id)
}

func (c *Controller) cancelState(ctx context.Context, id string) error {
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var state model.TaskState
	if err = tx.QueryRowContext(ctx, "SELECT state FROM tasks WHERE id=?", id).Scan(&state); err != nil {
		return err
	}
	if state.Terminal() {
		return nil
	}
	if _, err = tx.ExecContext(ctx, "UPDATE task_backends SET state=?,updated_at=? WHERE task_id=? AND state=?", RunFailed, c.now().UnixNano(), id, RunPending); err != nil {
		return err
	}
	var active bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM task_backends WHERE task_id=? AND state IN (?,?))", id, RunRunning, RunReconciling).Scan(&active); err != nil {
		return err
	}
	state = model.TaskCanceled
	if active {
		state = model.TaskCanceling
	} else {
		if _, err = tx.ExecContext(ctx, "UPDATE task_budget SET closed=1,uncertain=0 WHERE task_id=?", id); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, "UPDATE tasks SET state=?,updated_at=? WHERE id=?", state, c.now().UnixNano(), id); err != nil {
		return err
	}
	return tx.Commit()
}

// Each invocation owns a task in this process. The persistent backend state
// and worker admission key survive restart. Receipt writes and cancellation
// use a separate short-lived mutex; worker I/O never holds it.
func (c *Controller) DispatchTask(ctx context.Context, id string) error {
	if _, active := c.activeDispatch.LoadOrStore(id, true); active {
		return nil
	}
	defer c.activeDispatch.Delete(id)
	rec, err := c.store.loadTask(id)
	if err != nil {
		return err
	}
	if rec.Task.State.Terminal() {
		return nil
	}
	runs, err := c.store.loadBackendRuns(id)
	if err != nil {
		return err
	}
	scripts, err := scriptsForExecution(ctx, rec, c.store)
	if err != nil {
		return err
	}
	var strict bool
	var capsJSON string
	err = c.store.db.QueryRowContext(ctx, "SELECT strict,caps FROM task_budget WHERE task_id=?", id).Scan(&strict, &capsJSON)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	caps := map[string]backendBudget{}
	if capsJSON != "" {
		if err = json.Unmarshal([]byte(capsJSON), &caps); err != nil {
			return err
		}
	}
	// Revoke new admissions only. A previously accepted attempt still needs
	// reconciliation even when the owner no longer has testing privileges.
	// Scheduled group inspections fall back to persisted group grants if the
	// Telegram Bot membership verifier is temporarily offline.
	_, g, authErr := c.scopeActor(ctx, rec.Task.UserID, rec.GroupID, false)
	if authErr != nil && rec.ScheduleID != "" && rec.GroupID != "" && errors.Is(authErr, ErrMembershipUnavailable) {
		if persisted, gErr := c.Group(ctx, rec.GroupID); gErr == nil {
			if persisted.Enabled && persisted.Policy.Enabled && (persisted.Policy.SchedulesEnabled == nil || *persisted.Policy.SchedulesEnabled) {
				g = persisted
				authErr = nil
			} else {
				authErr = requestError(CodeForbidden, "group is disabled")
			}
		}
	}
	runOne := func(backendID string, run BackendRun) error {
		if run.State == RunPending {
			if authErr != nil && (errors.Is(authErr, ErrMembershipUnavailable) || !IsCode(authErr, CodeForbidden) && !IsCode(authErr, CodeUnauthorized) && !IsCode(authErr, CodeNotFound)) {
				return authErr
			}
			if authErr != nil || checkBackends(g, []string{backendID}) != nil {
				return c.skip(ctx, rec.Task.ID, backendID, "permission_revoked", "authorization revoked before dispatch", model.OwnerTask, RunFailed)
			}
		}
		var limit *model.PayloadBytes
		var speed *FrozenSpeed
		var unsupported []string
		var preserveSlaveLatency bool
		backendStrict := strict
		if v, ok := caps[backendID]; ok {
			limit = &v.PayloadBytes
			speed = v.Speed
			unsupported = v.UnsupportedItems
			preserveSlaveLatency = v.PreserveSlaveLatencySamples
			if v.RequireMetering != nil {
				backendStrict = *v.RequireMetering
			}
		}
		return c.dispatchBackend(ctx, rec, g, backendID, run, scripts, limit, speed, unsupported, preserveSlaveLatency, backendStrict, caps[backendID].Diagnostic)
	}

	var all []error
	mode := model.NormalizeBackendMode(rec.Params.BackendMode)
	switch {
	case mode == model.BackendModeSerial && len(rec.Task.Backends) > 1:
		for _, backendID := range rec.Task.Backends {
			if ctx.Err() != nil {
				all = append(all, ctx.Err())
				break
			}
			run := runs[backendID]
			if backendTerminal(run.State) {
				continue
			}
			if run.State == RunPending {
				var curState model.TaskState
				if sErr := c.store.reader().QueryRowContext(ctx, "SELECT state FROM tasks WHERE id=?", id).Scan(&curState); sErr == nil && (curState == model.TaskCanceling || curState.Terminal()) {
					break
				}
			}
			if e := runOne(backendID, run); e != nil {
				all = append(all, e)
			}
			unlockMid := c.lockTask(id)
			midSnap, _ := c.aggregateTaskLocked(ctx, id)
			unlockMid()
			c.publishTaskStatus(ctx, id)
			if midSnap != nil {
				c.dispatchTerminalObservation(ctx, midSnap)
			}
		}
	case mode == model.BackendModePipeline && len(rec.Task.Backends) > 1:
		sigs := c.initPipelineSignals(id, rec.Task.Backends)
		defer c.clearPipelineSignals(id)
		var wg sync.WaitGroup
		errs := make(chan error, len(rec.Task.Backends))
		for i, backendID := range rec.Task.Backends {
			if ctx.Err() != nil {
				all = append(all, ctx.Err())
				break
			}
			run := runs[backendID]
			if backendTerminal(run.State) {
				c.signalPipelineBackend(id, backendID)
				continue
			}
			if run.State == RunPending {
				var curState model.TaskState
				if sErr := c.store.reader().QueryRowContext(ctx, "SELECT state FROM tasks WHERE id=?", id).Scan(&curState); sErr == nil && (curState == model.TaskCanceling || curState.Terminal()) {
					break
				}
			}
			sigCh := sigs[backendID]
			wg.Add(1)
			go func(bid string, r BackendRun) {
				defer wg.Done()
				defer c.signalPipelineBackend(id, bid)
				errs <- runOne(bid, r)
			}(backendID, run)
			if i+1 < len(rec.Task.Backends) {
				select {
				case <-sigCh:
				case <-ctx.Done():
					all = append(all, ctx.Err())
				}
			}
		}
		wg.Wait()
		close(errs)
		for e := range errs {
			if e != nil {
				all = append(all, e)
			}
		}
	default:
		var wg sync.WaitGroup
		errs := make(chan error, len(rec.Task.Backends))
		for _, backendID := range rec.Task.Backends {
			run := runs[backendID]
			if backendTerminal(run.State) {
				continue
			}
			wg.Add(1)
			go func(bid string, r BackendRun) {
				defer wg.Done()
				errs <- runOne(bid, r)
			}(backendID, run)
		}
		wg.Wait()
		close(errs)
		for e := range errs {
			if e != nil {
				all = append(all, e)
			}
		}
	}
	unlock := c.lockTask(id)
	terminalSnap, aggErr := c.aggregateTaskLocked(ctx, id)
	unlock()
	c.publishTaskStatus(ctx, id)
	if terminalSnap != nil {
		c.dispatchTerminalObservation(ctx, terminalSnap)
	}
	return errors.Join(append(all, aggErr)...)
}

func (c *Controller) initPipelineSignals(taskID string, backends []string) map[string]chan struct{} {
	sigs := make(map[string]chan struct{}, len(backends))
	for _, bid := range backends {
		sigs[bid] = make(chan struct{})
	}
	c.pipelineMu.Lock()
	if c.pipelineSignals == nil {
		c.pipelineSignals = map[string]map[string]chan struct{}{}
	}
	c.pipelineSignals[taskID] = sigs
	c.pipelineMu.Unlock()
	return sigs
}

func (c *Controller) signalPipelineBackend(taskID, backendID string) {
	c.pipelineMu.Lock()
	defer c.pipelineMu.Unlock()
	byBackend := c.pipelineSignals[taskID]
	if byBackend == nil {
		return
	}
	if ch, ok := byBackend[backendID]; ok {
		close(ch)
		delete(byBackend, backendID)
	}
}

func (c *Controller) clearPipelineSignals(taskID string) {
	c.pipelineMu.Lock()
	defer c.pipelineMu.Unlock()
	byBackend := c.pipelineSignals[taskID]
	for bid, ch := range byBackend {
		close(ch)
		delete(byBackend, bid)
	}
	delete(c.pipelineSignals, taskID)
}

func (c *Controller) completeUnsupportedBackend(ctx context.Context, id, bid string) error {
	_, err := c.store.db.ExecContext(ctx,
		"UPDATE task_backends SET state=?,failure_json='',updated_at=? WHERE task_id=? AND backend_id=? AND state=?",
		RunCompleted, c.now().UnixNano(), id, bid, RunPending)
	return err
}

func (c *Controller) skip(ctx context.Context, id, bid, code, msg string, owner model.FailureOwner, state BackendRunState) error {
	failure := model.Failure{Code: code, TaskID: id, BackendID: bid, Owner: owner, Message: msg}
	data, err := json.Marshal(failure)
	if err != nil {
		return err
	}
	_, err = c.store.db.ExecContext(ctx, "UPDATE task_backends SET state=?,failure_json=?,updated_at=? WHERE task_id=? AND backend_id=? AND state=?", state, string(data), c.now().UnixNano(), id, bid, RunPending)
	return err
}

func (c *Controller) markUncertain(ctx context.Context, id, bid string) error {
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, "UPDATE task_backends SET state=? WHERE task_id=? AND backend_id=? AND state IN (?,?)", RunReconciling, id, bid, RunRunning, RunReconciling)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE task_budget SET uncertain=1 WHERE task_id=? AND closed=0", id); err != nil {
		return err
	}
	return tx.Commit()
}

// claim writes the attempt and the consumed task count before calling a worker.
func (c *Controller) claim(ctx context.Context, actor string, group Group, req worker.ExecRequest, journal string, old BackendRun, unmetered bool) (bool, error) {
	id, bid, attempt := req.TaskID, req.BackendID, req.Attempt
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if _, err = recheckScope(ctx, tx, actor, group); err != nil {
		return false, err
	}

	res, err := tx.ExecContext(ctx, `UPDATE task_backends SET state=?,attempt=?,updated_at=? WHERE task_id=? AND backend_id=? AND state=? AND attempt=?
 AND EXISTS(SELECT 1 FROM tasks WHERE id=? AND state IN (?,?))`, RunRunning, attempt, c.now().UnixNano(), id, bid, old.State, old.Attempt, id, model.TaskPending, model.TaskRunning)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if n == 0 || err != nil {
		return false, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE tasks SET state=?,updated_at=?,progress_json=json_insert(progress_json,'$.started_at',?) WHERE id=?`, model.TaskRunning, c.now().UnixNano(), c.now().UTC().Format(time.RFC3339Nano), id); err != nil {
		return false, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE task_budget SET started=1,unmetered=max(unmetered,?) WHERE task_id=?", unmetered, id); err != nil {
		return false, err
	}
	if journal != "" {
		raw, err := json.Marshal(req)
		if err != nil {
			return false, err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO attempt_dispatch(task_id,backend,attempt,journal,request) VALUES(?,?,?,?,?)", id, bid, attempt, journal, raw); err != nil {
			return false, err
		}
	}
	return true, tx.Commit()
}

type durableDispatch struct {
	journal string
	request []byte
}

func (c *Controller) loadDispatch(ctx context.Context, id, bid string, attempt int) (durableDispatch, error) {
	var d durableDispatch
	err := c.store.db.QueryRowContext(ctx, "SELECT journal,request FROM attempt_dispatch WHERE task_id=? AND backend=? AND attempt=?", id, bid, attempt).Scan(&d.journal, &d.request)
	if errors.Is(err, sql.ErrNoRows) {
		return d, nil
	}
	return d, err
}

func bindJournal(exec worker.Executor, id string) (worker.ManagedExecutor, error) {
	binder, ok := exec.(worker.JournalExecutor)
	if !ok {
		return nil, errors.New("worker does not support journal-bound requests")
	}
	return binder.BindJournal(id)
}

// projectBackendSelection removes items known to be unsupported by one backend
// so the worker only runs executable items while the task keeps the full matrix.
func projectBackendSelection(s model.ItemSelection, unsupported []string) (model.ItemSelection, []string) {
	if len(unsupported) == 0 {
		return s, nil
	}
	var skipped []string
	selected := make([]string, 0, len(s.Selected))
	for _, id := range s.Selected {
		if slices.Contains(unsupported, id) {
			skipped = append(skipped, id)
		} else {
			selected = append(selected, id)
		}
	}
	s.Selected = selected
	return s, skipped
}

// Per-backend caps are frozen at confirmation. A known unavailable or
// zero-budget direction is never offered to a worker, including older workers.
func projectPayloadSelection(s model.ItemSelection, limit *model.PayloadBytes) (model.ItemSelection, []string) {
	if limit == nil {
		return s, nil
	}
	var skipped []string
	selected := make([]string, 0, len(s.Selected))
	for _, id := range s.Selected {
		if (id == engine.ItemDownload && limit.DownloadBytes == 0) || (id == engine.ItemUpload && limit.UploadBytes == 0) {
			skipped = append(skipped, id)
		} else {
			selected = append(selected, id)
		}
	}
	s.Selected = selected
	return s, skipped
}

func (c *Controller) dispatchBackend(ctx context.Context, rec *taskRecord, group Group, bid string, run BackendRun, scripts []engine.ScriptSource, limit *model.PayloadBytes, speed *FrozenSpeed, unsupported []string, preserveSlaveLatency bool, strict bool, frozen *diagnostics.Snapshot) error {
	if err := c.dispatchBackendOnce(ctx, rec, group, bid, run, scripts, limit, speed, unsupported, preserveSlaveLatency, strict, frozen); err != nil {
		return err
	}
	return c.settleLostAgentAttempt(ctx, rec.Task.ID, bid)
}

// isAgentBackend reports whether bid is (or was, before deletion) a
// reverse-connected agent backend. Enrollment rows outlive the backend.
func (c *Controller) isAgentBackend(ctx context.Context, bid string) (exists, agent bool, err error) {
	b, err := c.store.loadBackend(bid)
	if err == nil {
		return true, b.Kind == model.BackendAgent, nil
	}
	if !IsCode(err, CodeNotFound) {
		return false, false, err
	}
	err = c.store.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM agent_enrollments WHERE used_by_backend=?)", bid).Scan(&agent)
	return false, agent, err
}

// deletedBackendFailure returns the explicit failure recorded when a backend
// is deleted before its active task run finishes.
func deletedBackendFailure(taskID, bid string, agent, started bool) *model.Failure {
	msg := "the backend was deleted before it reported this attempt's result"
	if agent {
		msg = "the agent backend was deleted before it reported this attempt's result"
	}
	if !started {
		msg = "the backend was deleted before execution started"
		if agent {
			msg = "the agent backend was deleted before execution started"
		}
	}
	return &model.Failure{
		Code:      "backend_deleted",
		Owner:     model.OwnerBackend,
		TaskID:    taskID,
		BackendID: bid,
		Message:   msg,
	}
}

// settleDeletedBackendAttempt closes an already-started attempt whose backend
// no longer exists. Once deleted (along with any agent credential), the
// backend can never reconnect or report a final receipt, so settling
// immediately avoids leaving tasks stuck in reconciling or canceling.
func (c *Controller) settleDeletedBackendAttempt(ctx context.Context, id, bid string, attempt int, agent bool) error {
	if attempt <= 0 {
		return nil
	}
	_, err := c.ApplyReceipt(ctx, Receipt{
		TaskID:    id,
		BackendID: bid,
		Attempt:   attempt,
		Final:     true,
		Failure:   deletedBackendFailure(id, bid, agent, true),
	})
	return err
}

// settleDeletedBackendRun settles one non-terminal backend run after its
// backend record has been deleted.
func (c *Controller) settleDeletedBackendRun(ctx context.Context, id, bid string, agent bool) error {
	unlock := c.lockTask(id)
	runs, err := c.store.loadBackendRuns(id)
	if err != nil {
		unlock()
		return err
	}
	run, ok := runs[bid]
	if !ok || backendTerminal(run.State) {
		unlock()
		return nil
	}
	if run.Attempt <= 0 || run.State == RunPending {
		failure := deletedBackendFailure(id, bid, agent, false)
		err = c.skip(ctx, id, bid, failure.Code, failure.Message, failure.Owner, RunFailed)
		var terminalSnap *terminalTaskSnapshot
		if err == nil {
			terminalSnap, err = c.aggregateTaskLocked(ctx, id)
		}
		unlock()
		c.publishTaskStatus(ctx, id)
		if terminalSnap != nil {
			c.dispatchTerminalObservation(ctx, terminalSnap)
		}
		return err
	}
	attempt := run.Attempt
	unlock()
	return c.settleDeletedBackendAttempt(ctx, id, bid, attempt, agent)
}

// settleDeletedBackendTasks settles every active task run targeting a backend
// that has just been deleted so tasks do not remain stuck in running,
// reconciling or canceling.
func (c *Controller) settleDeletedBackendTasks(ctx context.Context, bid string) error {
	_, agent, err := c.isAgentBackend(ctx, bid)
	if err != nil {
		return err
	}
	rows, err := c.store.db.QueryContext(ctx, `SELECT tb.task_id
		FROM task_backends tb
		JOIN tasks t ON t.id = tb.task_id
		WHERE tb.backend_id = ?
		  AND tb.state IN (?, ?, ?)
		  AND t.state IN (?, ?, ?)`,
		bid,
		string(RunPending), string(RunRunning), string(RunReconciling),
		string(model.TaskPending), string(model.TaskRunning), string(model.TaskCanceling))
	if err != nil {
		return err
	}
	var taskIDs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		taskIDs = append(taskIDs, id)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	var errs []error
	for _, id := range taskIDs {
		if err := c.settleDeletedBackendRun(ctx, id, bid, agent); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// settleLostAgentAttempt ends a reconciling attempt that can no longer report.
// If the backend has been deleted (agent or otherwise), it settles immediately
// because no final receipt can ever arrive. Existing agent backends that are
// disconnected or crashed wait until their deadline plus AgentAttemptGrace so
// a reconnecting agent can still report its final usage; existing remote and
// local backends keep reconciling until reported.
func (c *Controller) settleLostAgentAttempt(ctx context.Context, id, bid string) error {
	runs, err := c.store.loadBackendRuns(id)
	if err != nil {
		return err
	}
	run := runs[bid]
	if run.State != RunReconciling || run.Attempt <= 0 {
		return nil
	}
	exists, agent, err := c.isAgentBackend(ctx, bid)
	if err != nil {
		return err
	}
	if !exists {
		return c.settleDeletedBackendAttempt(ctx, id, bid, run.Attempt, agent)
	}
	if !agent {
		return nil
	}
	prior, err := c.loadDispatch(ctx, id, bid, run.Attempt)
	if err != nil {
		return err
	}
	if len(prior.request) > 0 {
		var req worker.ExecRequest
		if err := json.Unmarshal(prior.request, &req); err != nil {
			return err
		}
		if !req.Deadline.IsZero() && time.Now().Before(req.Deadline.Add(c.cfg.AgentAttemptGrace)) {
			return nil
		}
	}
	failure := &model.Failure{Code: "execution_interrupted", Owner: model.OwnerBackend, TaskID: id, BackendID: bid,
		Message: "the agent did not report this attempt's result before its deadline; it was interrupted and is not rerun"}
	if b, e := c.store.loadBackend(bid); e == nil && b.State == model.BackendOffline {
		failure.Code, failure.Message = "backend_disconnected", "the agent stayed disconnected past this attempt's deadline"
	}
	_, err = c.ApplyReceipt(ctx, Receipt{TaskID: id, BackendID: bid, Attempt: run.Attempt, Final: true, Failure: failure})
	return err
}

// speed is the backend's frozen duration; it overrides the task parameters so
// setting changes after confirmation never alter the dispatched request.
func (c *Controller) dispatchBackendOnce(ctx context.Context, rec *taskRecord, group Group, bid string, run BackendRun, scripts []engine.ScriptSource, limit *model.PayloadBytes, speed *FrozenSpeed, unsupported []string, preserveSlaveLatency bool, strict bool, frozen *diagnostics.Snapshot) error {
	id := rec.Task.ID
	pending := run.State == RunPending
	b, err := c.store.loadBackend(bid)
	if err != nil || b.State == model.BackendOffline {
		if !pending {
			return c.markUncertain(ctx, id, bid)
		}
		return c.skip(ctx, id, bid, CodeBackendOffline, "backend is offline", model.OwnerBackend, RunOffline)
	}
	selection, skippedUnsupported := projectBackendSelection(rec.Task.Selection, unsupported)
	selection, skippedPayload := projectPayloadSelection(selection, limit)
	if pending && len(selection.Selected) == 0 {
		if len(skippedUnsupported) > 0 && len(skippedPayload) == 0 {
			return c.completeUnsupportedBackend(ctx, id, bid)
		}
		return c.skip(ctx, id, bid, "no_executable_items", "no selected items are executable within this backend budget", model.OwnerBackend, RunFailed)
	}
	if limit != nil && limit.DownloadBytes == 0 && limit.UploadBytes == 0 {
		strict = false
	}
	if b.Kind == model.BackendLocal && len(validateBackendTargets(b.Targets)) > 0 {
		return c.skip(ctx, id, bid, "invalid_targets", "invalid backend targets", model.OwnerBackend, RunFailed)
	}
	exec, release, err := c.acquire(b)
	if err != nil {
		if !pending {
			return c.markUncertain(ctx, id, bid)
		}
		return c.skip(ctx, id, bid, "executor_unavailable", "executor unavailable", model.OwnerBackend, RunFailed)
	}
	defer release()
	var prior durableDispatch
	if !pending {
		prior, err = c.loadDispatch(ctx, id, bid, run.Attempt)
		if err != nil {
			return err
		}
	}
	journal := ""
	resolverHonored := false
	multiThreadHonored := false
	var diagCaps diagnostics.Capability
	canManage := false
	isMetered := false
	isDurable := false
	m, hasManaged := exec.(worker.ManagedExecutor)
	if hasManaged {
		var (
			caps worker.Capabilities
			e    error
		)
		if pending {
			caps, e = c.backendCapabilities(ctx, b, m)
		} else {
			probe, cancel := context.WithTimeout(ctx, 3*time.Second)
			caps, e = m.Capabilities(probe)
			cancel()
			if e == nil {
				c.setCachedCapabilities(b, caps)
			} else {
				c.invalidateCapabilities(b.ID)
			}
		}
		resolverHonored = caps.SubscriptionDNS
		multiThreadHonored = caps.MultiThreadSpeed
		if caps.Diagnostics != nil {
			diagCaps = *caps.Diagnostics
		}
		if e != nil {
			if !pending {
				return c.markUncertain(ctx, id, bid)
			}
			return c.skip(ctx, id, bid, "executor_unavailable", "cannot verify backend capabilities", model.OwnerBackend, RunFailed)
		}
		isDurable = caps.Durable
		if isDurable {
			journal = caps.JournalID
		}
		canManage = caps.Cancellation
		isMetered = caps.Metered && caps.Cancellation
	}
	if b.Kind == model.BackendMiaoSpeed && !hasManaged {
		multiThreadHonored = true
	}
	if prior.journal != "" && (!canManage || !isDurable || prior.journal != journal) {
		return c.markUncertain(ctx, id, bid)
	}
	if !pending {
		journal = prior.journal
	}
	if canManage && journal != "" {
		m, err = bindJournal(exec, journal)
		if err != nil {
			if !pending {
				return c.markUncertain(ctx, id, bid)
			}
			return c.skip(ctx, id, bid, "journal_unavailable", "worker journal is unavailable", model.OwnerBackend, RunFailed)
		}
		exec = m
	}
	if strict && (!isMetered || !isDurable) {
		if !pending {
			return c.markUncertain(ctx, id, bid)
		}
		return c.skip(ctx, id, bid, "upgrade_required", "metered worker upgrade required", model.OwnerBackend, RunFailed)
	}
	if !pending {
		st, e := exec.Status(ctx, id, bid, run.Attempt)
		if e != nil {
			if canManage && !isDurable && !isMetered && prior.journal == "" {
				return c.settleNonDurableAttempt(ctx, id, bid, run.Attempt, worker.ExecStatus{}, "executor_error", importer.Redact(e.Error()))
			}
			return c.markUncertain(ctx, id, bid)
		}
		if st.State != worker.ExecUnknown {
			if canManage {
				return c.monitor(ctx, m, id, bid, run.Attempt, st, isDurable)
			}
			_, err := c.observe(ctx, id, bid, run.Attempt, st, isDurable)
			return err
		}
		if prior.journal != "" {
			// A matching journal reported no admission. Resend the exact original key and deadline.
			// A lost first response or concurrent arrival is deduplicated by the journal itself.
			return c.replayDispatch(ctx, m, rec, run, prior, diagCaps, frozen)
		}
		if canManage && !isDurable && !isMetered && !strict {
			if rec.Task.State == model.TaskCanceling {
				return c.settleNonDurableAttempt(ctx, id, bid, run.Attempt, st, "executor_canceled", "backend canceled")
			}
			if run.State == RunReconciling || (limit != nil && (limit.UploadBytes > 0 || limit.DownloadBytes > 0)) {
				return c.settleNonDurableAttempt(ctx, id, bid, run.Attempt, st, "executor_interrupted", "backend execution was interrupted")
			}
		}
		// Preserve legacy non-transfer recovery for old executors. An unknown
		// metered or bandwidth attempt may have incurred usage and cannot be rerun.
		if isMetered || strict || run.State == RunReconciling || limit != nil && (limit.UploadBytes > 0 || limit.DownloadBytes > 0) {
			return c.markUncertain(ctx, id, bid)
		}
		if run.Attempt >= c.cfg.MaxAttempts {
			failure := &model.Failure{Code: "attempts_exhausted", Owner: model.OwnerBackend, Message: "legacy recovery attempts exhausted"}
			_, err := c.ApplyReceipt(ctx, Receipt{TaskID: id, BackendID: bid, Attempt: run.Attempt, Final: true, Failure: failure})
			return err
		}
	}
	unmetered := !isMetered && limit != nil && (limit.UploadBytes > 0 || limit.DownloadBytes > 0)
	attempt := run.Attempt + 1
	maxConcurrent := max(1, b.MaxConcurrentNodes)
	if group.ID != "" {
		if groupLimit := effectiveGroupMaxConcurrency(group); groupLimit > 0 && groupLimit < maxConcurrent {
			maxConcurrent = groupLimit
		}
	}
	customProbes := frozenCustomProbes(c.loadedCustomProbesBestEffort(ctx), selection)
	execParams := withFrozenSpeedForBackend(rec.Params, b.Kind, speed, preserveSlaveLatency)
	hasDownload := slices.Contains(selection.Selected, engine.ItemDownload)
	hasUpload := slices.Contains(selection.Selected, engine.ItemUpload)
	multiThreadRequested := speedConfigurable(b.Kind) && ((hasDownload && execParams.DownloadThreads > 1) || (hasUpload && execParams.UploadThreads > 1))
	if multiThreadRequested && !multiThreadHonored {
		if hasDownload && execParams.DownloadThreads > 1 {
			execParams.DownloadThreads = engine.DefaultDownloadThreads
		}
		if hasUpload && execParams.UploadThreads > 1 {
			execParams.UploadThreads = engine.DefaultUploadThreads
		}
	}
	req := worker.ExecRequest{
		TaskID: id, BackendID: bid, Attempt: attempt, Nodes: rec.Nodes, Selection: selection,
		Scripts: scripts, CustomProbes: customProbes, Params: execParams,
		PerNodeLimit: limit, Deadline: time.Now().Add(c.cfg.TaskTimeout), MaxConcurrentNodes: maxConcurrent,
		Resolver: rec.Resolver,
	}
	if !c.permitDiagnostic(ctx, rec, &req, diagCaps, frozen) {
		return c.skip(ctx, id, bid, "diagnostic_denied", "diagnostic policy or capability changed", model.OwnerBackend, RunFailed)
	}
	ok, err := c.claim(ctx, rec.Task.UserID, group, req, journal, run, unmetered)
	if err != nil || !ok {
		return err
	}
	if rec.Resolver.Active() && !resolverHonored {
		// The backend ignores the resolver field and resolves node servers
		// with its own DNS; say so on its result instead of staying silent.
		if err := c.store.addBackendNotice(id, bid, NoticeSubscriptionDNSUnsupported); err != nil {
			return err
		}
	}
	if multiThreadRequested && !multiThreadHonored {
		if err := c.store.addBackendNotice(id, bid, NoticeMultiThreadUnsupported); err != nil {
			return err
		}
	}

	// Agent-native exit probe orchestration:
	// - Exit-only (mtr_exit / trace_exit): run directly on the bound exit agent.
	// - Dual-segment (mtr_both / trace_both): run entry on this backend and exit
	//   in parallel on the bound exit agent, merging both segments into the receipt.
	diagMode := req.Params.Diagnostic
	if diagnostics.WantsExit(diagMode) && req.DiagnosticPolicy != nil {
		if !diagnostics.WantsEntry(diagMode) {
			exitSeg := c.runExitProbeSegment(ctx, *req.DiagnosticPolicy, diagMode)
			result := worker.ExecResult{TaskID: id, BackendID: bid, Attempt: attempt}
			mergeExitSegmentIntoResult(&result, diagMode, req.Nodes, bid, exitSeg)
			receipt := receiptFromResult(result, id, bid, attempt)
			receipt.Final = true
			_, err = c.ApplyReceipt(ctx, receipt)
			return err
		}
		exitCtx, cancelExit := context.WithCancel(ctx)
		defer cancelExit()
		exitCh := make(chan diagnostics.Segment, 1)
		exitPolicy := *req.DiagnosticPolicy
		go func() {
			exitCh <- c.runExitProbeSegment(exitCtx, exitPolicy, diagMode)
		}()
		mergeResult := func(result *worker.ExecResult) {
			exitSeg := <-exitCh
			mergeExitSegmentIntoResult(result, diagMode, req.Nodes, bid, exitSeg)
		}
		if canManage {
			first, e := m.Start(ctx, req)
			if e != nil {
				cancelExit()
				<-exitCh
				if !isDurable && !isMetered && (limit == nil || (limit.UploadBytes == 0 && limit.DownloadBytes == 0)) {
					result := worker.ExecResult{
						Failure: &model.Failure{
							Code:    "executor_error",
							Owner:   model.OwnerBackend,
							Message: importer.Redact(e.Error()),
						},
					}
					_, err = c.ApplyReceipt(ctx, receiptFromResult(result, id, bid, attempt))
					return err
				}
				return c.markUncertain(ctx, id, bid)
			}
			return c.monitorWithFinalize(ctx, m, id, bid, attempt, first, isDurable, cancelExit, mergeResult)
		}
		runCtx, cancel := context.WithTimeout(ctx, c.cfg.TaskTimeout)
		defer cancel()
		result, e := exec.Run(runCtx, req)
		if e != nil {
			cancelExit()
			<-exitCh
			if limit != nil && (limit.UploadBytes > 0 || limit.DownloadBytes > 0) {
				return c.markUncertain(ctx, id, bid)
			}
			result.Failure = &model.Failure{Code: "executor_error", Owner: model.OwnerBackend, Message: importer.Redact(e.Error())}
		} else {
			mergeResult(&result)
		}
		if len(result.Measurements) == 0 && result.Failure == nil {
			result.Failure = &model.Failure{Code: "backend_no_results", Owner: model.OwnerBackend, Message: "backend returned neither measurements nor a failure"}
		}
		_, err = c.ApplyReceipt(ctx, receiptFromResult(result, id, bid, attempt))
		return err
	}
	if canManage {
		first, e := m.Start(ctx, req)
		if e != nil {
			if !isDurable && !isMetered && (limit == nil || (limit.UploadBytes == 0 && limit.DownloadBytes == 0)) {
				result := worker.ExecResult{
					Failure: &model.Failure{
						Code:    "executor_error",
						Owner:   model.OwnerBackend,
						Message: importer.Redact(e.Error()),
					},
				}
				_, err = c.ApplyReceipt(ctx, receiptFromResult(result, id, bid, attempt))
				return err
			}
			return c.markUncertain(ctx, id, bid)
		}
		return c.monitor(ctx, m, id, bid, attempt, first, isDurable)
	}
	runCtx, cancel := context.WithTimeout(ctx, c.cfg.TaskTimeout)
	defer cancel()
	result, e := exec.Run(runCtx, req)
	if e != nil {
		if limit != nil && (limit.UploadBytes > 0 || limit.DownloadBytes > 0) {
			return c.markUncertain(ctx, id, bid)
		}
		result.Failure = &model.Failure{Code: "executor_error", Owner: model.OwnerBackend, Message: importer.Redact(e.Error())}
	}
	if len(result.Measurements) == 0 && result.Failure == nil {
		result.Failure = &model.Failure{Code: "backend_no_results", Owner: model.OwnerBackend, Message: "backend returned neither measurements nor a failure"}
	}
	_, err = c.ApplyReceipt(ctx, receiptFromResult(result, id, bid, attempt))
	return err
}

func (c *Controller) replayDispatch(ctx context.Context, m worker.ManagedExecutor, rec *taskRecord, run BackendRun, prior durableDispatch, caps diagnostics.Capability, frozen *diagnostics.Snapshot) error {
	if len(prior.request) == 0 {
		return nil
	} // A concurrent final receipt already settled this attempt.
	var req worker.ExecRequest
	if err := json.Unmarshal(prior.request, &req); err != nil {
		return err
	}
	var state model.TaskState
	if err := c.store.db.QueryRowContext(ctx, "SELECT state FROM tasks WHERE id=?", req.TaskID).Scan(&state); err != nil {
		return err
	}
	if state.Terminal() {
		return nil
	}
	_, group, authErr := c.scopeActor(ctx, rec.Task.UserID, rec.GroupID, false)
	if authErr != nil && (errors.Is(authErr, ErrMembershipUnavailable) || !IsCode(authErr, CodeForbidden) && !IsCode(authErr, CodeUnauthorized) && !IsCode(authErr, CodeNotFound)) {
		return authErr
	}
	var st worker.ExecStatus
	var err error
	if !c.permitDiagnostic(ctx, rec, &req, caps, frozen) || state == model.TaskCanceling || authErr != nil || checkBackends(group, []string{req.BackendID}) != nil || !req.Deadline.After(time.Now()) {
		st, err = m.Cancel(ctx, req.TaskID, req.BackendID, run.Attempt)
	} else {
		st, err = m.Start(ctx, req)
	}
	if err != nil {
		return c.markUncertain(ctx, req.TaskID, req.BackendID)
	}
	return c.monitor(ctx, m, req.TaskID, req.BackendID, run.Attempt, st, true)
}

func (c *Controller) settleNonDurableAttempt(ctx context.Context, id, bid string, attempt int, st worker.ExecStatus, fallbackCode, fallbackMsg string) error {
	var result worker.ExecResult
	if st.Result != nil {
		result = *st.Result
	}
	if result.Failure == nil {
		result.Failure = st.Failure
	}
	if result.Failure == nil {
		code, msg := fallbackCode, fallbackMsg
		var taskState model.TaskState
		if err := c.store.reader().QueryRowContext(ctx, "SELECT state FROM tasks WHERE id=?", id).Scan(&taskState); err == nil && taskState == model.TaskCanceling {
			code, msg = "executor_canceled", "backend canceled"
		}
		if code == "" {
			code, msg = "executor_interrupted", "backend execution was interrupted"
		}
		result.Failure = &model.Failure{Code: code, Owner: model.OwnerBackend, Message: msg}
	}
	receipt := receiptFromResult(result, id, bid, attempt)
	receipt.Final = true
	_, err := c.ApplyReceipt(ctx, receipt)
	return err
}

func (c *Controller) monitor(ctx context.Context, m worker.ManagedExecutor, id, bid string, attempt int, st worker.ExecStatus, durable bool) error {
	return c.monitorWithFinalize(ctx, m, id, bid, attempt, st, durable, nil, nil)
}

func (c *Controller) monitorWithFinalize(ctx context.Context, m worker.ManagedExecutor, id, bid string, attempt int, st worker.ExecStatus, durable bool, onCancel func(), finalize func(*worker.ExecResult)) error {
	for {
		stop, err := c.observeWithFinalize(ctx, id, bid, attempt, st, durable, finalize)
		if err != nil || stop {
			return err
		}
		select {
		case <-ctx.Done():
			if onCancel != nil {
				onCancel()
			}
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
		var state model.TaskState
		if err = c.store.db.QueryRowContext(ctx, "SELECT state FROM tasks WHERE id=?", id).Scan(&state); err != nil {
			return err
		}
		if state.Terminal() {
			if onCancel != nil {
				onCancel()
			}
			return nil
		}
		if state == model.TaskCanceling {
			if onCancel != nil {
				onCancel()
			}
			st, err = m.Cancel(ctx, id, bid, attempt)
		} else {
			st, err = m.Status(ctx, id, bid, attempt)
		}
		if err != nil {
			if onCancel != nil {
				onCancel()
			}
			if !durable {
				return c.settleNonDurableAttempt(ctx, id, bid, attempt, worker.ExecStatus{}, "executor_error", importer.Redact(err.Error()))
			}
			return c.markUncertain(ctx, id, bid)
		}
	}
}

func (c *Controller) observe(ctx context.Context, id, bid string, attempt int, st worker.ExecStatus, durable bool) (bool, error) {
	return c.observeWithFinalize(ctx, id, bid, attempt, st, durable, nil)
}

func (c *Controller) observeWithFinalize(ctx context.Context, id, bid string, attempt int, st worker.ExecStatus, durable bool, finalize func(*worker.ExecResult)) (bool, error) {
	terminal := st.State == worker.ExecCompleted || st.State == worker.ExecCanceled || st.State == worker.ExecFailed
	interrupted := st.State == worker.ExecInterrupted || st.State == worker.ExecUnknown
	if interrupted && !durable {
		return true, c.settleNonDurableAttempt(ctx, id, bid, attempt, st, "executor_interrupted", "backend execution was interrupted")
	}
	if st.Result != nil || terminal {
		var result worker.ExecResult
		if st.Result != nil {
			result = *st.Result
		}
		if result.Failure == nil {
			result.Failure = st.Failure
		}
		if result.Failure == nil && (st.State == worker.ExecFailed || st.State == worker.ExecCanceled) {
			result.Failure = &model.Failure{Code: "executor_" + string(st.State), Owner: model.OwnerBackend, Message: fmt.Sprint("backend ", st.State)}
		}
		if terminal && finalize != nil {
			finalize(&result)
		}
		receipt := receiptFromResult(result, id, bid, attempt)
		receipt.Final = terminal
		if _, err := c.ApplyReceipt(ctx, receipt); err != nil {
			return true, err
		}
	}
	if interrupted {
		return true, c.markUncertain(ctx, id, bid)
	}
	return terminal, nil
}
