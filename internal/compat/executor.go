package compat

import (
	"context"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
)

// TaskNode is one node dispatch. The real executor receives the frozen
// selection snapshot and the request scripts exactly as prepared from the
// protocol message.
type TaskNode struct {
	TaskID    string
	BackendID string
	NodeID    string
	Node      model.ProxyNode
	Selection model.ItemSelection
	Scripts   []engine.ScriptSource
	Params    ExecParams
	Upload    bool
}

// NodeResult is the outcome of one node dispatch. Per-item failures stay in
// Measurements with their FailureOwner; Failure is only set when the node
// could not be set up at all.
type NodeResult struct {
	NodeID       string
	Measurements []model.Measurement
	ScriptRuns   []model.ScriptRun
	Failure      *model.Failure
}

// Executor runs one node through a TideEcho test backend. The server maps one
// protocol request to one TaskNode per submitted node, in request order, so
// progress and terminal messages preserve node order.
type Executor interface {
	RunNode(ctx context.Context, task TaskNode) NodeResult
}

// PathFactory turns one imported proxy configuration into an engine dialer.
// The integration layer supplies a factory backed by the pinned Mihomo kernel
// (internal/worker.KernelPathFactory satisfies this interface); tests supply a
// controlled path. There is deliberately no direct-dial fallback here.
type PathFactory interface {
	Build(node model.ProxyNode) (engine.NodePath, func() error, error)
}

// EngineExecutorOptions are backend deployment settings shared by every
// request. Targets and the path factory belong to the backend, never to the
// client message.
type EngineExecutorOptions struct {
	BackendID string
	Paths     PathFactory
	Targets   []engine.Target
	BaseURL   string
	Prober    engine.Prober
	Clock     engine.Clock
}

// EngineExecutor runs the real TideEcho detection engine for each node.
type EngineExecutor struct {
	opts EngineExecutorOptions
}

// NewEngineExecutor returns an executor backed by internal/engine.
func NewEngineExecutor(opts EngineExecutorOptions) *EngineExecutor {
	return &EngineExecutor{opts: opts}
}

var _ Executor = (*EngineExecutor)(nil)

// RunNode implements Executor.
func (e *EngineExecutor) RunNode(ctx context.Context, task TaskNode) NodeResult {
	// The engine stamps successful measurements with the executor's backend
	// identity. Use the same identity on the failure path so both can be
	// persisted side by side.
	task.BackendID = e.opts.BackendID
	if e.opts.Paths == nil {
		return failedNodeResult(task, model.OwnerBackend, "compat executor has no node path factory")
	}
	path, release, err := e.opts.Paths.Build(task.Node)
	if err != nil {
		return failedNodeResult(task, model.OwnerKernel, "node setup failed: "+err.Error())
	}
	if release != nil {
		defer func() { _ = release() }()
	}
	cfg := engine.Config{
		BackendID: e.opts.BackendID,
		Targets:   e.opts.Targets,
		Prober:    e.opts.Prober,
		BaseURL:   e.opts.BaseURL,
		Clock:     e.opts.Clock,
	}
	if task.Params.LatencySamples > 0 {
		cfg.LatencySamples = task.Params.LatencySamples
	}
	if task.Params.DownloadSeconds > 0 {
		cfg.DownloadSeconds = task.Params.DownloadSeconds
	}
	if task.Params.UploadSeconds > 0 {
		cfg.UploadSeconds = task.Params.UploadSeconds
	}
	if task.Params.Timeout > 0 {
		cfg.Timeout = task.Params.Timeout
	}
	if task.Params.SingleTimeout > 0 {
		cfg.SingleTimeout = task.Params.SingleTimeout
	}
	if task.Params.ScriptTimeout > 0 {
		cfg.ScriptTimeout = task.Params.ScriptTimeout
	}
	eng := engine.NewWithScripts(cfg, task.Scripts)
	batch := engine.Batch{
		TaskID: task.TaskID, NodeID: task.NodeID, BackendID: e.opts.BackendID,
		Attempt: 1, Selection: &task.Selection, Selected: task.Selection.Selected,
	}
	measurements, scriptRuns := eng.RunNodeWithScriptRuns(ctx, path, batch)
	return NodeResult{NodeID: task.NodeID, Measurements: measurements, ScriptRuns: scriptRuns}
}

// failedNodeResult records one failure for every selected item. The owner is
// preserved so node setup failures are distinguishable from target failures.
func failedNodeResult(task TaskNode, owner model.FailureOwner, message string) NodeResult {
	out := NodeResult{
		NodeID: task.NodeID,
		Failure: &model.Failure{
			Code: "compat_node_setup", Owner: owner, Message: message,
			TaskID: task.TaskID, NodeID: task.NodeID, BackendID: task.BackendID,
		},
	}
	for _, id := range task.Selection.Selected {
		item, _ := task.Selection.Item(id)
		out.Measurements = append(out.Measurements, model.Measurement{
			TaskID: task.TaskID, NodeID: task.NodeID, BackendID: task.BackendID,
			ItemID: id, Kind: item.Kind, Unit: item.Unit, Direction: item.Direction,
			Status: model.StatusFailed, FailureOwner: owner, Message: message,
			TestedAt: time.Now(), Attempt: 1,
		})
	}
	return out
}
