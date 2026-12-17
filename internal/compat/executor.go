package compat

import (
	"context"
	"errors"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

// TaskNode is one node dispatch. The real executor receives the frozen
// selection snapshot and the request scripts exactly as prepared from the
// protocol message.
type TaskNode struct {
	TaskID      string
	BackendID   string
	NodeID      string
	Node        model.ProxyNode
	Selection   model.ItemSelection
	Scripts     []engine.ScriptSource
	Params      ExecParams
	Resolver    *model.ResolverProfile
	ResolverErr error
	Upload      bool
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
	// Durations resolves the speed durations a request runs with: an empty
	// value takes the effective default and a value above the effective limit
	// is lowered to it, so a compatibility request is truncated, never
	// rejected. Nil keeps the requested durations (engine default when empty).
	Durations func(ctx context.Context, download, upload int) (int, int)
	// Threads resolves the speed test thread counts a request runs with: an
	// empty value takes the effective default and a value above the effective
	// limit is lowered to it, so a compatibility request is truncated, never
	// rejected. Nil keeps the requested threads (clamped to MaxSpeedThreads).
	Threads func(ctx context.Context, download, upload int) (int, int)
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
	if task.ResolverErr != nil {
		return failedNodeResult(task, model.OwnerInput, "invalid DNS config: "+task.ResolverErr.Error())
	}
	var (
		srvResolver  *engine.ServerResolver
		fakeIPRanges []string
	)
	if task.Resolver.Active() {
		var rerr error
		srvResolver, rerr = engine.NewServerResolver(task.Resolver)
		if rerr != nil {
			msg := rerr.Error()
			var re *engine.ResolveError
			if errors.As(rerr, &re) {
				msg = re.Error()
			}
			return failedNodeResult(task, model.OwnerInput, msg)
		}
		fakeIPRanges = task.Resolver.FakeIPRanges
	}
	resolveTimeout := task.Params.SingleTimeout
	if resolveTimeout < 5*time.Second {
		resolveTimeout = 5 * time.Second
	}
	pinned, entry, perr := worker.PinNodeServer(ctx, srvResolver, fakeIPRanges, task.Node, resolveTimeout)
	if perr != nil {
		msg := perr.Error()
		var re *engine.ResolveError
		if errors.As(perr, &re) {
			msg = re.Error()
		}
		return failedNodeResult(task, model.OwnerInput, msg)
	}
	path, release, err := e.opts.Paths.Build(pinned)
	if err != nil {
		return failedNodeResult(task, model.OwnerKernel, "node setup failed: "+err.Error())
	}
	if release != nil {
		defer func() { _ = release() }()
	}
	cfg := e.engineConfig(ctx, task.Params)
	eng := engine.NewWithScripts(cfg, task.Scripts)
	batchServer, batchIPs := entry.BatchServer(task.Node.Server)
	batch := engine.Batch{
		Server:    batchServer,
		ServerIPs: batchIPs,
		TaskID:    task.TaskID,
		NodeID:    task.NodeID,
		BackendID: e.opts.BackendID,
		Attempt:   1,
		Selection: &task.Selection,
		Selected:  task.Selection.Selected,
	}
	measurements, scriptRuns := eng.RunNodeWithScriptRuns(ctx, path, batch)
	return NodeResult{NodeID: task.NodeID, Measurements: measurements, ScriptRuns: scriptRuns}
}

// engineConfig maps the request parameters onto the engine configuration of
// this backend, applying the duration defaults and limits.
func (e *EngineExecutor) engineConfig(ctx context.Context, params ExecParams) engine.Config {
	cfg := engine.Config{
		BackendID: e.opts.BackendID,
		Targets:   e.opts.Targets,
		Prober:    e.opts.Prober,
		BaseURL:   e.opts.BaseURL,
		Clock:     e.opts.Clock,
	}
	download, upload := params.DownloadSeconds, params.UploadSeconds
	if e.opts.Durations != nil {
		download, upload = e.opts.Durations(ctx, max(download, 0), max(upload, 0))
	}
	dlThreads, ulThreads := params.DownloadThreads, params.UploadThreads
	if e.opts.Threads != nil {
		dlThreads, ulThreads = e.opts.Threads(ctx, max(dlThreads, 0), max(ulThreads, 0))
	}
	if params.LatencySamples > 0 {
		cfg.LatencySamples = params.LatencySamples
	}
	if download > 0 {
		cfg.DownloadSeconds = download
	}
	if upload > 0 {
		cfg.UploadSeconds = upload
	}
	if dlThreads > 0 {
		cfg.DownloadThreads = min(dlThreads, engine.MaxSpeedThreads)
	}
	if ulThreads > 0 {
		cfg.UploadThreads = min(ulThreads, engine.MaxSpeedThreads)
	}
	if params.Timeout > 0 {
		cfg.Timeout = params.Timeout
	}
	if params.SingleTimeout > 0 {
		cfg.SingleTimeout = params.SingleTimeout
	}
	if params.ScriptTimeout > 0 {
		cfg.ScriptTimeout = params.ScriptTimeout
	}
	return cfg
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
