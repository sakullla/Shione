package compat

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

var _ worker.ManagedExecutor = (*SlaveClient)(nil)

type slaveRunKey struct {
	taskID    string
	backendID string
	attempt   int
}

type nodeDecodedSlot struct {
	measurements []model.Measurement
	scriptRuns   []model.ScriptRun
}

// slaveAccumulator tracks incremental node-level measurements received via
// MiaoSpeed Progress frames, prevents duplicate counting on repeated node
// indices, and enables full-progress recovery when a connection drops after
// all nodes have reported valid progress but before the terminal Result frame.
type slaveAccumulator struct {
	mu      sync.RWMutex
	req     worker.ExecRequest
	plan    slaveExecPlan
	idxByID map[string]int
	byNode  map[int]nodeDecodedSlot
}

func newSlaveAccumulator(req worker.ExecRequest, plan slaveExecPlan) *slaveAccumulator {
	idxByID := make(map[string]int, len(req.Nodes))
	for i, n := range req.Nodes {
		idxByID[n.InstanceID] = i
	}
	return &slaveAccumulator{
		req:     req,
		plan:    plan,
		idxByID: idxByID,
		byNode:  make(map[int]nodeDecodedSlot, len(req.Nodes)),
	}
}

func (a *slaveAccumulator) resolveNodeIndex(index int, proxyName string) (int, bool) {
	name := strings.TrimSpace(proxyName)
	if name != "" {
		idx, ok := a.idxByID[name]
		return idx, ok
	}
	if index >= 0 && index < len(a.req.Nodes) {
		return index, true
	}
	return -1, false
}

func (a *slaveAccumulator) recordProgress(p Progress) bool {
	// Ignore ApiVersion >= 2 initial handshake progress frames with no record.
	if len(p.Record.Matrices) == 0 && strings.TrimSpace(p.Record.ProxyInfo.Name) == "" {
		return false
	}
	idx, ok := a.resolveNodeIndex(p.Index, p.Record.ProxyInfo.Name)
	if !ok {
		return false
	}
	ms, runs := decodeSlotMeasurements(a.req, a.plan, a.req.Nodes[idx], p.Record.Matrices)
	a.mu.Lock()
	a.byNode[idx] = nodeDecodedSlot{measurements: ms, scriptRuns: runs}
	a.mu.Unlock()
	return true
}

func (a *slaveAccumulator) applyTerminal(slots []EntrySlot) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i, slot := range slots {
		idx, ok := a.resolveNodeIndex(i, slot.ProxyInfo.Name)
		if !ok {
			continue
		}
		ms, runs := decodeSlotMeasurements(a.req, a.plan, a.req.Nodes[idx], slot.Matrices)
		a.byNode[idx] = nodeDecodedSlot{measurements: ms, scriptRuns: runs}
	}
}

func (a *slaveAccumulator) complete() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return len(a.req.Nodes) > 0 && len(a.byNode) == len(a.req.Nodes)
}

func (a *slaveAccumulator) snapshotPartial() ([]model.Measurement, []model.ScriptRun) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	var (
		ms   []model.Measurement
		runs []model.ScriptRun
	)
	for i := range a.req.Nodes {
		slot, ok := a.byNode[i]
		if !ok {
			continue
		}
		ms = append(ms, slot.measurements...)
		runs = append(runs, slot.scriptRuns...)
	}
	return ms, runs
}

func (a *slaveAccumulator) snapshotAll() ([]model.Measurement, []model.ScriptRun) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	var (
		ms   []model.Measurement
		runs []model.ScriptRun
	)
	for i, node := range a.req.Nodes {
		slot, ok := a.byNode[i]
		if !ok {
			emptyMs, emptyRuns := decodeSlotMeasurements(a.req, a.plan, node, nil)
			ms = append(ms, emptyMs...)
			runs = append(runs, emptyRuns...)
			continue
		}
		ms = append(ms, slot.measurements...)
		runs = append(runs, slot.scriptRuns...)
	}
	return ms, runs
}

type slaveRun struct {
	mu        sync.Mutex
	key       slaveRunKey
	state     worker.ExecState
	seq       int64
	acc       *slaveAccumulator
	failure   *model.Failure
	updatedAt time.Time
	finished  bool
	canceled  bool
	cancel    context.CancelFunc
}

func (r *slaveRun) snapshotLocked() worker.ExecStatus {
	var (
		ms   []model.Measurement
		runs []model.ScriptRun
	)
	if r.acc != nil {
		if r.state == worker.ExecCompleted && r.failure == nil {
			ms, runs = r.acc.snapshotAll()
		} else {
			ms, runs = r.acc.snapshotPartial()
		}
	}
	var failureCopy *model.Failure
	if r.failure != nil {
		cp := *r.failure
		failureCopy = &cp
	}
	res := &worker.ExecResult{
		TaskID:       r.key.taskID,
		BackendID:    r.key.backendID,
		Attempt:      r.key.attempt,
		Sequence:     r.seq,
		Measurements: ms,
		ScriptRuns:   runs,
		Failure:      failureCopy,
	}
	return worker.ExecStatus{
		State:     r.state,
		Result:    res,
		Failure:   failureCopy,
		UpdatedAt: r.updatedAt,
	}
}

// Capabilities probes the slave to verify connectivity, authentication, and
// real MiaoSpeedVersion, then reports the ManagedExecutor features supported by
// SlaveClient. Cancellation is true so control streams incremental Progress
// receipts and cancels active WebSocket runs promptly; Metered remains false
// because external MiaoSpeed backends do not enforce Shione's byte-cap journal.
func (c *SlaveClient) Capabilities(ctx context.Context) (worker.Capabilities, error) {
	ver, err := c.ProbeVersion(ctx)
	if err != nil {
		return worker.Capabilities{}, err
	}
	return worker.Capabilities{
		Cancellation:     true,
		Metered:          false,
		Durable:          false,
		SubscriptionDNS:  true,
		MultiThreadSpeed: true,
		Version:          ver,
	}, nil
}

// Start admits a MiaoSpeed execution asynchronously so Status() can observe
// node-level incremental Progress and Cancel() can abort the WebSocket session.
func (c *SlaveClient) Start(_ context.Context, req worker.ExecRequest) (worker.ExecStatus, error) {
	if c.clientCtx.Err() != nil {
		return worker.ExecStatus{}, rejected("slave client closed")
	}
	key := slaveRunKey{taskID: req.TaskID, backendID: req.BackendID, attempt: req.Attempt}

	c.runsMu.Lock()
	c.pruneRunsLocked()
	if existing, ok := c.runs[key]; ok {
		c.runsMu.Unlock()
		existing.mu.Lock()
		snap := existing.snapshotLocked()
		existing.mu.Unlock()
		return snap, nil
	}
	c.runsMu.Unlock()

	plan, err := c.buildExecPlan(req)
	if err != nil {
		return worker.ExecStatus{}, err
	}
	now := time.Now()
	if len(plan.matrices) == 0 {
		run := &slaveRun{
			key:       key,
			state:     worker.ExecFailed,
			seq:       1,
			failure:   &model.Failure{Code: "unsupported", Message: "slave does not support the selected items", Owner: model.OwnerBackend},
			updatedAt: now,
			finished:  true,
		}
		c.runsMu.Lock()
		c.runs[key] = run
		c.runsMu.Unlock()
		run.mu.Lock()
		snap := run.snapshotLocked()
		run.mu.Unlock()
		return snap, nil
	}

	miaoReq, err := c.buildRequest(req.TaskID, plan.nodes, plan.matrices, plan.scripts, &req.Params, req.Resolver)
	if err != nil {
		var refusal rejected
		if errors.As(err, &refusal) {
			run := &slaveRun{
				key:       key,
				state:     worker.ExecFailed,
				seq:       1,
				failure:   &model.Failure{Code: "slave_rejected", Owner: model.OwnerBackend, Message: refusal.Error()},
				updatedAt: now,
				finished:  true,
			}
			c.runsMu.Lock()
			c.runs[key] = run
			c.runsMu.Unlock()
			run.mu.Lock()
			snap := run.snapshotLocked()
			run.mu.Unlock()
			return snap, nil
		}
		return worker.ExecStatus{}, err
	}

	var (
		runCtx    context.Context
		runCancel context.CancelFunc
	)
	if !req.Deadline.IsZero() {
		runCtx, runCancel = context.WithDeadline(c.clientCtx, req.Deadline)
	} else {
		runCtx, runCancel = context.WithCancel(c.clientCtx)
	}

	run := &slaveRun{
		key:       key,
		state:     worker.ExecRunning,
		seq:       1,
		acc:       newSlaveAccumulator(req, plan),
		updatedAt: now,
		cancel:    runCancel,
	}

	c.runsMu.Lock()
	if existing, ok := c.runs[key]; ok {
		c.runsMu.Unlock()
		runCancel()
		existing.mu.Lock()
		snap := existing.snapshotLocked()
		existing.mu.Unlock()
		return snap, nil
	}
	c.runs[key] = run
	c.runsMu.Unlock()

	go c.executeManagedRun(runCtx, run, miaoReq)
	return worker.ExecStatus{State: worker.ExecRunning, UpdatedAt: now}, nil
}

func (c *SlaveClient) executeManagedRun(runCtx context.Context, run *slaveRun, miaoReq Request) {
	defer func() {
		if run.cancel != nil {
			run.cancel()
		}
	}()

	result, _, err := c.exchangeStream(runCtx, miaoReq, func(frame Response) {
		if frame.Progress == nil {
			return
		}
		if run.acc.recordProgress(*frame.Progress) {
			run.mu.Lock()
			if !run.finished {
				run.seq++
				run.updatedAt = time.Now()
			}
			run.mu.Unlock()
		}
	})

	run.mu.Lock()
	defer run.mu.Unlock()
	if run.finished {
		return
	}
	run.finished = true
	run.updatedAt = time.Now()

	if run.canceled {
		run.state = worker.ExecCanceled
		run.seq++
		return
	}

	if err != nil {
		var refusal rejected
		if errors.As(err, &refusal) {
			if c.clientCtx.Err() != nil {
				run.state = worker.ExecCanceled
			} else {
				run.state = worker.ExecFailed
				run.failure = &model.Failure{Code: "slave_rejected", Owner: model.OwnerBackend, Message: refusal.Error()}
			}
			run.seq++
			return
		}
		// Progress recovery: if every node already delivered a valid Progress
		// frame before the peer disconnected or stalled, finalize successfully.
		if runCtx.Err() == nil && c.clientCtx.Err() == nil && run.acc.complete() {
			run.state = worker.ExecCompleted
			run.seq++
			return
		}
		if errors.Is(err, context.Canceled) {
			run.state = worker.ExecCanceled
			run.seq++
			return
		}
		code := "slave_error"
		if errors.Is(err, errSlaveStalled) || errors.Is(err, context.DeadlineExceeded) {
			code = "slave_timeout"
		}
		run.state = worker.ExecFailed
		run.failure = &model.Failure{Code: code, Owner: model.OwnerBackend, Message: err.Error()}
		run.seq++
		return
	}

	if result == nil || result.Request.Basics.ID != run.key.taskID {
		run.state = worker.ExecFailed
		run.failure = &model.Failure{Code: "slave_error", Owner: model.OwnerBackend, Message: "unexpected slave task ID"}
		run.seq++
		return
	}

	run.acc.applyTerminal(result.Results)
	run.state = worker.ExecCompleted
	run.seq++
}

// Status reports the latest state and incremental measurements of a managed run.
func (c *SlaveClient) Status(_ context.Context, taskID, backendID string, attempt int) (worker.ExecStatus, error) {
	key := slaveRunKey{taskID: taskID, backendID: backendID, attempt: attempt}
	c.runsMu.Lock()
	run, ok := c.runs[key]
	c.runsMu.Unlock()
	if !ok {
		return worker.ExecStatus{State: worker.ExecUnknown}, nil
	}
	run.mu.Lock()
	snap := run.snapshotLocked()
	run.mu.Unlock()
	return snap, nil
}

// Cancel aborts an active MiaoSpeed run immediately, closing its WebSocket and
// transitioning its state to ExecCanceled.
func (c *SlaveClient) Cancel(_ context.Context, taskID, backendID string, attempt int) (worker.ExecStatus, error) {
	key := slaveRunKey{taskID: taskID, backendID: backendID, attempt: attempt}
	c.runsMu.Lock()
	run, ok := c.runs[key]
	c.runsMu.Unlock()
	if !ok {
		return worker.ExecStatus{State: worker.ExecUnknown}, nil
	}
	run.mu.Lock()
	var cancelFn context.CancelFunc
	if !run.finished {
		run.canceled = true
		run.finished = true
		run.state = worker.ExecCanceled
		run.seq++
		run.updatedAt = time.Now()
		cancelFn = run.cancel
	}
	snap := run.snapshotLocked()
	run.mu.Unlock()
	if cancelFn != nil {
		cancelFn()
	}
	return snap, nil
}

func (c *SlaveClient) pruneRunsLocked() {
	const (
		maxFinishedRuns = 64
		finishedTTL     = 10 * time.Minute
	)
	now := time.Now()
	finishedCount := 0
	for key, run := range c.runs {
		run.mu.Lock()
		isFin := run.finished
		age := now.Sub(run.updatedAt)
		run.mu.Unlock()
		if !isFin {
			continue
		}
		if age > finishedTTL {
			delete(c.runs, key)
			continue
		}
		finishedCount++
	}
	if finishedCount <= maxFinishedRuns {
		return
	}
	for key, run := range c.runs {
		if finishedCount <= maxFinishedRuns {
			break
		}
		run.mu.Lock()
		isFin := run.finished
		run.mu.Unlock()
		if isFin {
			delete(c.runs, key)
			finishedCount--
		}
	}
}
