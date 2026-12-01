package control

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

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
	lock := c.taskLock(id)
	lock.Lock()
	err := c.cancelState(ctx, id)
	lock.Unlock()
	if err != nil {
		return model.TaskStatus{}, err
	}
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
		cancelled, e := m.Cancel(ctx, id, b.ID, run.Attempt)
		if e == nil {
			_, err = c.observe(ctx, id, b.ID, run.Attempt, cancelled)
			if err != nil {
				return model.TaskStatus{}, err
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
	caps := map[string]model.PayloadBytes{}
	if capsJSON != "" {
		if err = json.Unmarshal([]byte(capsJSON), &caps); err != nil {
			return err
		}
	}
	// Revoke new admissions only. A previously accepted attempt still needs
	// reconciliation even when the owner no longer has testing privileges.
	_, g, authErr := c.scopeActor(ctx, rec.Task.UserID, rec.GroupID, false)
	var wg sync.WaitGroup
	errs := make(chan error, len(runs))
	for _, backendID := range rec.Task.Backends {
		run := runs[backendID]
		if backendTerminal(run.State) {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if run.State == RunPending {
				if authErr != nil && (errors.Is(authErr, ErrMembershipUnavailable) || !IsCode(authErr, CodeForbidden) && !IsCode(authErr, CodeUnauthorized) && !IsCode(authErr, CodeNotFound)) {
					errs <- authErr
					return
				}
				if authErr != nil || checkBackends(g, []string{backendID}) != nil {
					errs <- c.skip(ctx, rec.Task.ID, backendID, "permission_revoked", "authorization revoked before dispatch", model.OwnerTask, RunFailed)
					return
				}
			}
			var limit *model.PayloadBytes
			if v, ok := caps[backendID]; ok {
				limit = &v
			}
			errs <- c.dispatchBackend(ctx, rec, g, backendID, run, scripts, limit, strict)
		}()
	}
	wg.Wait()
	close(errs)
	var all []error
	for e := range errs {
		if e != nil {
			all = append(all, e)
		}
	}
	lock := c.taskLock(id)
	lock.Lock()
	defer lock.Unlock()
	return errors.Join(append(all, c.aggregateTaskLocked(ctx, id))...)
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
func (c *Controller) claim(ctx context.Context, actor string, group Group, id, bid string, old BackendRun, unmetered bool) (int, bool, error) {
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	if _, err = recheckScope(ctx, tx, actor, group); err != nil {
		return 0, false, err
	}
	attempt := old.Attempt + 1
	res, err := tx.ExecContext(ctx, `UPDATE task_backends SET state=?,attempt=?,updated_at=? WHERE task_id=? AND backend_id=? AND state=? AND attempt=?
 AND EXISTS(SELECT 1 FROM tasks WHERE id=? AND state IN (?,?))`, RunRunning, attempt, c.now().UnixNano(), id, bid, old.State, old.Attempt, id, model.TaskPending, model.TaskRunning)
	if err != nil {
		return 0, false, err
	}
	n, err := res.RowsAffected()
	if n == 0 || err != nil {
		return 0, false, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE tasks SET state=?,updated_at=? WHERE id=?", model.TaskRunning, c.now().UnixNano(), id); err != nil {
		return 0, false, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE task_budget SET started=1,unmetered=max(unmetered,?) WHERE task_id=?", unmetered, id); err != nil {
		return 0, false, err
	}
	return attempt, true, tx.Commit()
}
func (c *Controller) dispatchBackend(ctx context.Context, rec *taskRecord, group Group, bid string, run BackendRun, scripts []engine.ScriptSource, limit *model.PayloadBytes, strict bool) error {
	id := rec.Task.ID
	pending := run.State == RunPending
	b, err := c.store.loadBackend(bid)
	if err != nil || b.State == model.BackendOffline {
		if !pending {
			return c.markUncertain(ctx, id, bid)
		}
		return c.skip(ctx, id, bid, CodeBackendOffline, "backend is offline", model.OwnerBackend, RunOffline)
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
	m, managed := exec.(worker.ManagedExecutor)
	if managed {
		probe, cancel := context.WithTimeout(ctx, 3*time.Second)
		caps, e := m.Capabilities(probe)
		cancel()
		if e != nil {
			if !pending {
				return c.markUncertain(ctx, id, bid)
			}
			return c.skip(ctx, id, bid, "executor_unavailable", "cannot verify backend capabilities", model.OwnerBackend, RunFailed)
		}
		managed = caps.Metered && caps.Cancellation
		if strict && !caps.Durable {
			managed = false
		}
	}
	if strict && !managed {
		if !pending {
			return c.markUncertain(ctx, id, bid)
		}
		return c.skip(ctx, id, bid, "upgrade_required", "metered worker upgrade required", model.OwnerBackend, RunFailed)
	}
	if !pending {
		st, e := exec.Status(ctx, id, bid, run.Attempt)
		if e != nil {
			return c.markUncertain(ctx, id, bid)
		}
		if st.State != worker.ExecUnknown {
			if managed {
				return c.monitor(ctx, m, id, bid, run.Attempt, st)
			}
			_, err := c.observe(ctx, id, bid, run.Attempt, st)
			return err
		}
		// Preserve legacy non-transfer recovery for old executors. An unknown
		// managed or bandwidth attempt may have incurred usage and cannot be rerun.
		if managed || strict || run.State == RunReconciling || limit != nil && (limit.UploadBytes > 0 || limit.DownloadBytes > 0) {
			return c.markUncertain(ctx, id, bid)
		}
		if run.Attempt >= c.cfg.MaxAttempts {
			failure := &model.Failure{Code: "attempts_exhausted", Owner: model.OwnerBackend, Message: "legacy recovery attempts exhausted"}
			_, err := c.ApplyReceipt(ctx, Receipt{TaskID: id, BackendID: bid, Attempt: run.Attempt, Final: true, Failure: failure})
			return err
		}
	}
	unmetered := !managed && limit != nil && (limit.UploadBytes > 0 || limit.DownloadBytes > 0)
	attempt, ok, err := c.claim(ctx, rec.Task.UserID, group, id, bid, run, unmetered)
	if err != nil || !ok {
		return err
	}
	req := worker.ExecRequest{TaskID: id, BackendID: bid, Attempt: attempt, Nodes: rec.Nodes, Selection: rec.Task.Selection, Scripts: scripts, Params: rec.Params, PerNodeLimit: limit, Deadline: time.Now().Add(c.cfg.TaskTimeout), MaxConcurrentNodes: b.MaxConcurrentNodes}
	if managed {
		first, e := m.Start(ctx, req)
		if e != nil {
			return c.markUncertain(ctx, id, bid)
		}
		return c.monitor(ctx, m, id, bid, attempt, first)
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
func (c *Controller) monitor(ctx context.Context, m worker.ManagedExecutor, id, bid string, attempt int, st worker.ExecStatus) error {
	for {
		stop, err := c.observe(ctx, id, bid, attempt, st)
		if err != nil || stop {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
		var state model.TaskState
		if err = c.store.db.QueryRowContext(ctx, "SELECT state FROM tasks WHERE id=?", id).Scan(&state); err != nil {
			return err
		}
		if state.Terminal() {
			return nil
		}
		if state == model.TaskCanceling {
			st, err = m.Cancel(ctx, id, bid, attempt)
		} else {
			st, err = m.Status(ctx, id, bid, attempt)
		}
		if err != nil {
			return c.markUncertain(ctx, id, bid)
		}
	}
}
func (c *Controller) observe(ctx context.Context, id, bid string, attempt int, st worker.ExecStatus) (bool, error) {
	terminal := st.State == worker.ExecCompleted || st.State == worker.ExecCanceled || st.State == worker.ExecFailed
	interrupted := st.State == worker.ExecInterrupted || st.State == worker.ExecUnknown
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
