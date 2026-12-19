package worker

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/tideecho/tideecho/internal/buildinfo"
	"github.com/tideecho/tideecho/internal/diagnostics"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
)

const (
	checkpointInterval = 250 * time.Millisecond
	attemptLease       = 5 * time.Second
)

var _ ManagedExecutor = (*LocalExecutor)(nil)

type localAttempt struct {
	mu     sync.Mutex
	status ExecStatus
	cancel context.CancelFunc
	done   chan struct{}
	// persistErr is the first failure to checkpoint a running attempt.
	persistErr error
	// targets, customProbes and maxNodes are the executor settings snapshotted
	// at admission, so a later SetTargets/SetConfig does not change a running attempt.
	targets      []engine.Target
	customProbes []model.CustomProbe
	maxNodes     int
}

func (a *localAttempt) recordBytes(dir model.Direction, n int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if dir == model.DirectionUpload {
		a.status.Result.Usage.UploadBytes += n
	} else {
		a.status.Result.Usage.DownloadBytes += n
	}
	a.status.Result.Sequence++
	a.status.UpdatedAt = time.Now()
}

func (a *localAttempt) recordMeasurement(m model.Measurement) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.status.Result.Measurements = append(a.status.Result.Measurements, m)
	a.status.Result.Sequence++
	a.status.UpdatedAt = time.Now()
}

func (a *localAttempt) snapshot() ExecStatus {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.snapshotLocked()
}

// The lease still needs a heartbeat when progress is unchanged.
func (a *localAttempt) checkpointSince(sequence int64) *ExecStatus {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.status.Result.Sequence == sequence {
		return nil
	}
	state := a.snapshotLocked()
	return &state
}

func (a *localAttempt) snapshotLocked() ExecStatus {
	status := a.status
	if status.Result != nil {
		result := *status.Result
		result.Measurements = slices.Clone(result.Measurements)
		result.ScriptRuns = slices.Clone(result.ScriptRuns)
		status.Result = &result
	}
	return status
}

func (e *LocalExecutor) Capabilities(ctx context.Context) (Capabilities, error) {
	diag := diagnostics.Capabilities(ctx)
	caps := Capabilities{
		Diagnostics:      &diag,
		Durable:          e.journal != nil,
		Cancellation:     true,
		Metered:          true,
		SubscriptionDNS:  true,
		MultiThreadSpeed: true,
		Version:          buildinfo.Version,
		Kernel:           engine.KernelVersion(),
	}
	if e.journal != nil {
		caps.JournalID = e.journal.id
	}
	return caps, e.initErr
}

func (e *LocalExecutor) BindJournal(id string) (ManagedExecutor, error) {
	if id == "" || e.journal == nil || e.journal.id != id {
		return nil, errors.New("worker journal identity changed")
	}
	return e, nil
}

func initialAttempt(id attemptID, state ExecState) ExecStatus {
	return ExecStatus{State: state, Result: &ExecResult{TaskID: id.task, BackendID: id.backend, Attempt: id.attempt, Sequence: 1}, UpdatedAt: time.Now()}
}

func (e *LocalExecutor) key(task, backend string, attempt int) (attemptID, error) {
	if backend == "" {
		backend = e.opts.BackendID
	}
	if task == "" || backend == "" || attempt <= 0 {
		return attemptID{}, errors.New("task, backend and positive attempt are required")
	}
	return attemptID{task, backend, attempt}, nil
}

func (e *LocalExecutor) admit(ctx context.Context, req ExecRequest) (attemptID, *localAttempt, bool, error) {
	id, err := e.key(req.TaskID, req.BackendID, req.Attempt)
	if err != nil {
		return id, nil, false, err
	}
	if req.PerNodeLimit != nil && (req.PerNodeLimit.DownloadBytes < 0 || req.PerNodeLimit.UploadBytes < 0) {
		return id, nil, false, errors.New("payload limits must be non-negative")
	}
	if err = ctx.Err(); err != nil {
		return id, nil, false, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return id, nil, false, errors.New("executor closed")
	}
	if e.initErr != nil {
		return id, nil, false, e.initErr
	}
	if active := e.active[id]; active != nil {
		return id, active, false, nil
	}
	status := initialAttempt(id, ExecRunning)
	if e.journal != nil {
		claimed, err := e.journal.claim(ctx, id, status)
		if err != nil || !claimed {
			return id, nil, false, err
		}
	}
	runCtx := context.Background()
	var cancel context.CancelFunc
	if !req.Deadline.IsZero() {
		runCtx, cancel = context.WithDeadline(runCtx, req.Deadline)
	} else {
		runCtx, cancel = context.WithCancel(runCtx)
	}
	a := &localAttempt{
		status:       status,
		cancel:       cancel,
		done:         make(chan struct{}),
		targets:      append([]engine.Target(nil), e.opts.Targets...),
		customProbes: model.CloneCustomProbes(e.opts.CustomProbes),
		maxNodes:     e.opts.MaxConcurrentNodes,
	}
	e.active[id] = a
	req.BackendID = id.backend
	go e.perform(runCtx, id, req, a)
	return id, a, true, nil
}

func (e *LocalExecutor) perform(ctx context.Context, id attemptID, req ExecRequest, a *localAttempt) {
	// A lost response only ends the caller's wait. A short lease records
	// continued ownership and reads cross-process cancellation requests.
	stopLease := make(chan struct{})
	leaseDone := make(chan struct{})
	if e.journal != nil {
		go func() {
			defer close(leaseDone)
			tick := time.NewTicker(checkpointInterval)
			defer tick.Stop()
			var persisted int64 = 1
			for {
				select {
				case <-stopLease:
					return
				case <-tick.C:
					update := a.checkpointSince(persisted)
					stop, err := e.journal.checkpoint(id, update)
					if err != nil {
						a.mu.Lock()
						a.persistErr = err
						a.mu.Unlock()
						a.cancel()
						return
					}
					if update != nil {
						persisted = update.Result.Sequence
					}
					if stop {
						a.cancel()
					}
				}
			}
		}()
	}
	result := e.execute(ctx, req, a)
	close(stopLease)
	if e.journal != nil {
		<-leaseDone
	}
	a.mu.Lock()
	state := ExecCompleted
	if result.Failure != nil && result.Failure.Code == "execution_canceled" {
		state = ExecCanceled
	} else if result.Failure != nil {
		state = ExecFailed
	}
	result.Usage = a.status.Result.Usage
	result.Sequence = a.status.Result.Sequence + 1
	a.status = ExecStatus{State: state, Result: &result, Failure: result.Failure, UpdatedAt: time.Now()}
	if e.journal != nil {
		_, err := e.journal.checkpoint(id, &a.status)
		if err != nil {
			a.persistErr = err
			a.status.State = ExecInterrupted
		} else {
			a.persistErr = nil // final receipt supersedes any earlier failed write
		}
	}
	a.mu.Unlock()
	a.cancel()
	e.mu.Lock()
	if e.journal != nil {
		delete(e.active, id)
	}
	close(a.done)
	e.mu.Unlock()
}

func (e *LocalExecutor) Start(ctx context.Context, req ExecRequest) (ExecStatus, error) {
	id, a, _, err := e.admit(ctx, req)
	if err != nil {
		return ExecStatus{}, err
	}
	if a != nil {
		return a.snapshot(), nil
	}
	return e.Status(ctx, id.task, id.backend, id.attempt)
}

func (e *LocalExecutor) Run(ctx context.Context, req ExecRequest) (ExecResult, error) {
	req = req.withCallerDeadline(ctx)
	id, a, started, err := e.admit(ctx, req)
	if err != nil {
		return ExecResult{}, err
	}
	if a != nil {
		select {
		case <-a.done:
		case <-ctx.Done():
			if !started {
				return ExecResult{}, ctx.Err()
			}
			// The accepted attempt has the same or earlier deadline. Let its
			// deadline timer retain the cause instead of turning it into a stop.
			if ctx.Err() != context.DeadlineExceeded {
				a.cancel()
			}
			<-a.done
		}
		status := a.snapshot()
		return *status.Result, a.persistErr
	}
	// Another executor owns this durable key or already finished it.
	for {
		state, err := e.Status(ctx, id.task, id.backend, id.attempt)
		if err != nil {
			return ExecResult{}, err
		}
		switch state.State {
		case ExecRunning, ExecPending:
		case ExecCompleted, ExecFailed, ExecCanceled:
			if state.Result != nil {
				return *state.Result, nil
			}
			return ExecResult{}, errors.New("terminal attempt has no receipt")
		case ExecInterrupted:
			return *state.Result, errors.New("execution interrupted; usage pending reconciliation")
		default:
			return ExecResult{}, fmt.Errorf("admitted attempt status %q", state.State)
		}
		select {
		case <-ctx.Done():
			return ExecResult{}, ctx.Err()
		case <-time.After(checkpointInterval):
		}
	}
}

func (e *LocalExecutor) Status(ctx context.Context, task, backend string, attempt int) (ExecStatus, error) {
	id, err := e.key(task, backend, attempt)
	if err != nil {
		return ExecStatus{}, err
	}
	e.mu.Lock()
	a := e.active[id]
	e.mu.Unlock()
	if a != nil {
		return a.snapshot(), nil
	}
	if e.initErr != nil {
		return ExecStatus{}, e.initErr
	}
	if e.journal != nil {
		return e.journal.load(ctx, id)
	}
	return ExecStatus{State: ExecUnknown}, nil
}

func (e *LocalExecutor) Cancel(ctx context.Context, task, backend string, attempt int) (ExecStatus, error) {
	id, err := e.key(task, backend, attempt)
	if err != nil {
		return ExecStatus{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return ExecStatus{}, errors.New("executor closed")
	}
	if e.initErr != nil {
		return ExecStatus{}, e.initErr
	}
	if a := e.active[id]; a != nil {
		if a.cancel != nil {
			a.cancel()
		}
		return a.snapshot(), nil
	}
	// Cancel may win the race with admission. Record a tombstone so a delayed
	// POST /start for that key cannot consume bandwidth after cancellation.
	status := initialAttempt(id, ExecCanceled)
	status.Failure = &model.Failure{Code: "execution_canceled", Owner: model.OwnerTask, TaskID: id.task, BackendID: id.backend, Message: "canceled before execution"}
	status.Result.Failure = status.Failure
	if e.journal != nil {
		claimed, err := e.journal.claim(ctx, id, status)
		if err != nil {
			return ExecStatus{}, err
		}
		if !claimed {
			if err = e.journal.stop(ctx, id); err != nil {
				return ExecStatus{}, err
			}
			return e.journal.load(ctx, id)
		}
	} else {
		done := make(chan struct{})
		close(done)
		e.active[id] = &localAttempt{status: status, done: done}
	}
	return status, nil
}

// Close cancels owned executions and flushes their final receipts.
func (e *LocalExecutor) Close() error {
	e.mu.Lock()
	e.closed = true
	var pending []<-chan struct{}
	for _, a := range e.active {
		if a.cancel != nil {
			a.cancel()
		}
		pending = append(pending, a.done)
	}
	e.mu.Unlock()
	for _, done := range pending {
		<-done
	}
	if e.journal != nil {
		return e.journal.db.Close()
	}
	return nil
}
