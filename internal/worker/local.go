package worker

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/importer"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/nodes"
)

// PathFactory turns one imported node configuration into an engine NodePath.
// The production implementation builds a real Mihomo outbound through the
// pinned kernel (KernelPathFactory); tests inject a controlled path.
type PathFactory interface {
	// Build returns the path and a release function. When Build fails no path
	// exists and the node's items are recorded as failures.
	Build(node model.ProxyNode) (engine.NodePath, func() error, error)
}

// KernelPathFactory builds real outbound adapters with the pinned Mihomo
// kernel. The returned NodePath dials exclusively through that node.
type KernelPathFactory struct {
	Kernel *nodes.Kernel
}

// NewKernelPathFactory returns a factory backed by the real Mihomo kernel.
func NewKernelPathFactory() *KernelPathFactory {
	return &KernelPathFactory{Kernel: nodes.NewKernel()}
}

// Build implements PathFactory.
func (f *KernelPathFactory) Build(node model.ProxyNode) (engine.NodePath, func() error, error) {
	kernel := f.Kernel
	if kernel == nil {
		kernel = nodes.NewKernel()
	}
	n, err := kernel.BuildNode(node)
	if err != nil {
		return nil, nil, err
	}
	return engine.NewNodePath(n), n.Close, nil
}

// LocalOptions configures a LocalExecutor. Targets, BaseURL, Prober and Clock
// belong to the backend deployment and are reused across tasks.
type LocalOptions struct {
	BackendID          string
	Targets            []engine.Target
	BaseURL            string
	Prober             engine.Prober
	Clock              engine.Clock
	MaxConcurrentNodes int
	// Paths overrides the real kernel factory (tests use a controlled path).
	Paths PathFactory
}

// LocalExecutor runs the engine in this process against the real node
// adapters. It is safe for concurrent use; one Run may execute several nodes
// concurrently but every node keeps its own adapter and engine.
type LocalExecutor struct {
	opts LocalOptions

	mu     sync.Mutex
	active map[string]ExecStatus
}

// NewLocalExecutor returns a local executor.
func NewLocalExecutor(opts LocalOptions) *LocalExecutor {
	if opts.Paths == nil {
		opts.Paths = NewKernelPathFactory()
	}
	if opts.MaxConcurrentNodes <= 0 {
		opts.MaxConcurrentNodes = 1
	}
	return &LocalExecutor{opts: opts, active: map[string]ExecStatus{}}
}

var _ Executor = (*LocalExecutor)(nil)

// Run implements Executor.
func (e *LocalExecutor) Run(ctx context.Context, req ExecRequest) (ExecResult, error) {
	if req.BackendID == "" {
		req.BackendID = e.opts.BackendID
	}
	result := ExecResult{TaskID: req.TaskID, BackendID: req.BackendID, Attempt: req.Attempt}
	key := execKey(req.TaskID, req.BackendID, req.Attempt)
	e.startAttempt(req.TaskID, req.BackendID, key)

	selected := selectedItems(req.Selection)
	if len(selected) == 0 {
		result.Failure = backendFailure(req, "no_selected_items", "task has no selected test items")
		e.setActive(key, ExecStatus{State: ExecFailed, Result: &result, Failure: result.Failure, UpdatedAt: time.Now()})
		return result, nil
	}
	if len(req.Nodes) == 0 {
		result.Failure = backendFailure(req, "backend_no_nodes", "backend received no imported nodes")
		e.setActive(key, ExecStatus{State: ExecFailed, Result: &result, Failure: result.Failure, UpdatedAt: time.Now()})
		return result, nil
	}

	concurrency := req.MaxConcurrentNodes
	if concurrency <= 0 {
		concurrency = e.opts.MaxConcurrentNodes
	}
	if concurrency <= 0 {
		concurrency = 1
	}
	if concurrency > len(req.Nodes) {
		concurrency = len(req.Nodes)
	}

	nodeResults := make([][]model.Measurement, len(req.Nodes))
	nodeRuns := make([][]model.ScriptRun, len(req.Nodes))
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
	for i := range req.Nodes {
		i := i
		node := req.Nodes[i]
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				nodeResults[i] = failedNodeMeasurements(req, node, ctx.Err())
				return
			}
			defer func() { <-sem }()
			measurements, runs := e.runNode(ctx, req, node)
			nodeResults[i] = measurements
			nodeRuns[i] = runs
		}()
	}
	wg.Wait()

	for i := range nodeResults {
		result.Measurements = append(result.Measurements, nodeResults[i]...)
		result.ScriptRuns = append(result.ScriptRuns, nodeRuns[i]...)
	}
	sortMeasurements(result.Measurements, req.Nodes, req.Selection)

	state := ExecCompleted
	if ctx.Err() != nil {
		result.Failure = &model.Failure{
			Code: "execution_canceled", Owner: model.OwnerTask,
			Message: importer.Redact("execution canceled: " + ctx.Err().Error()),
			TaskID:  req.TaskID, BackendID: req.BackendID,
		}
		state = ExecFailed
	}
	e.setActive(key, ExecStatus{State: state, Result: &result, Failure: result.Failure, UpdatedAt: time.Now()})
	return result, nil
}

func (e *LocalExecutor) runNode(ctx context.Context, req ExecRequest, node model.ProxyNode) ([]model.Measurement, []model.ScriptRun) {
	path, release, err := e.opts.Paths.Build(node)
	if err != nil {
		return failedNodeMeasurements(req, node, err), nil
	}
	defer func() {
		if release != nil {
			_ = release()
		}
	}()

	cfg := engine.Config{
		BackendID: req.BackendID,
		Targets:   e.opts.Targets,
		Prober:    e.opts.Prober,
		BaseURL:   e.opts.BaseURL,
		Clock:     e.opts.Clock,
	}
	// Apply the task snapshot parameters (latency sample count, bandwidth
	// duration and the three timeout limits) so execution matches the stored
	// snapshot instead of the engine defaults (R2/R4).
	cfg = req.Params.EngineConfig(cfg)
	eng := engine.NewWithScripts(cfg, req.Scripts)
	batch := engine.Batch{
		TaskID: req.TaskID, NodeID: node.InstanceID, BackendID: req.BackendID,
		Attempt: req.Attempt, Selection: &req.Selection, Selected: req.Selection.Selected,
	}
	return eng.RunNodeWithScriptRuns(ctx, path, batch)
}

func failedNodeMeasurements(req ExecRequest, node model.ProxyNode, cause error) []model.Measurement {
	reason := "node setup failed"
	if cause != nil {
		reason += ": " + cause.Error()
	}
	reason = importer.Redact(reason)
	selection := req.Selection
	out := make([]model.Measurement, 0, len(selection.Selected))
	seen := map[string]bool{}
	for _, id := range selection.Selected {
		if seen[id] {
			continue
		}
		seen[id] = true
		item, _ := selection.Item(id)
		out = append(out, model.Measurement{
			TaskID: req.TaskID, NodeID: node.InstanceID, BackendID: req.BackendID,
			ItemID: item.ID, Kind: item.Kind, Unit: item.Unit, Direction: item.Direction,
			Status: model.StatusFailed, FailureOwner: model.OwnerKernel,
			Message: reason, TestedAt: time.Now(), Attempt: req.Attempt,
		})
	}
	return out
}

func backendFailure(req ExecRequest, code, message string) *model.Failure {
	return &model.Failure{
		Code: code, Owner: model.OwnerBackend, Message: importer.Redact(message),
		TaskID: req.TaskID, BackendID: req.BackendID,
	}
}

func selectedItems(selection model.ItemSelection) []string {
	seen := map[string]bool{}
	var out []string
	for _, id := range selection.Selected {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// sortMeasurements restores node submission order and then selection order so
// result consumers see a stable sequence regardless of concurrency.
func sortMeasurements(list []model.Measurement, nodes []model.ProxyNode, selection model.ItemSelection) {
	nodeRank := map[string]int{}
	for i, node := range nodes {
		nodeRank[node.InstanceID] = i
	}
	itemRank := map[string]int{}
	for i, id := range selection.Selected {
		if _, ok := itemRank[id]; !ok {
			itemRank[id] = i
		}
	}
	sort.SliceStable(list, func(i, j int) bool {
		ri, okI := nodeRank[list[i].NodeID]
		rj, okJ := nodeRank[list[j].NodeID]
		if okI != okJ {
			return okI
		}
		if okI && ri != rj {
			return ri < rj
		}
		ii, okI2 := itemRank[list[i].ItemID]
		ij, okJ2 := itemRank[list[j].ItemID]
		if okI2 != okJ2 {
			return okI2
		}
		return ii < ij
	})
}

// Status implements Executor. A local attempt is observable only while this
// process owns it; after a restart it is unknown and control retries.
func (e *LocalExecutor) Status(ctx context.Context, taskID, backendID string, attempt int) (ExecStatus, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	status, ok := e.active[execKey(taskID, backendID, attempt)]
	if !ok {
		return ExecStatus{State: ExecUnknown, UpdatedAt: time.Now()}, nil
	}
	return status, nil
}

func (e *LocalExecutor) setActive(key string, status ExecStatus) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.active[key] = status
}

// Bounds for the in-process attempt bookkeeping. A long-running control process
// must not retain every completed attempt forever; the status of an attempt is
// only needed while control verifies a run it does not have the result for.
const (
	maxActiveStatuses     = 1024
	activeStatusRetention = 6 * time.Hour
)

// startAttempt records a new attempt and prunes bookkeeping that can no longer
// be observed: older attempts of the same task/backend are replaced by the new
// one, expired terminal attempts are dropped, and the map is bounded.
func (e *LocalExecutor) startAttempt(taskID, backendID, key string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	prefix := taskID + "\x00" + backendID + "\x00"
	now := time.Now()
	for existing, status := range e.active {
		if existing != key && strings.HasPrefix(existing, prefix) {
			delete(e.active, existing)
			continue
		}
		if terminalExecState(status.State) && !status.UpdatedAt.IsZero() && now.Sub(status.UpdatedAt) > activeStatusRetention {
			delete(e.active, existing)
		}
	}
	e.active[key] = ExecStatus{State: ExecRunning, UpdatedAt: now}
	if len(e.active) < maxActiveStatuses {
		return
	}
	// Drop the oldest terminal attempts first; a live running attempt is never
	// removed here.
	type expired struct {
		key string
		at  time.Time
	}
	var terminal []expired
	for existing, status := range e.active {
		if terminalExecState(status.State) {
			terminal = append(terminal, expired{key: existing, at: status.UpdatedAt})
		}
	}
	sort.Slice(terminal, func(i, j int) bool { return terminal[i].at.Before(terminal[j].at) })
	target := maxActiveStatuses / 2
	for _, entry := range terminal {
		if len(e.active) <= target {
			break
		}
		delete(e.active, entry.key)
	}
}

func terminalExecState(state ExecState) bool {
	return state == ExecCompleted || state == ExecFailed
}

func execKey(taskID, backendID string, attempt int) string {
	return fmt.Sprintf("%s\x00%s\x00%d", taskID, backendID, attempt)
}
