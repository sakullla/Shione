package worker

import (
	"context"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tideecho/tideecho/internal/diagnostics"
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
	// StateDir is the restricted directory for the persistent attempt journal.
	StateDir           string
	BackendID          string
	Targets            []engine.Target
	CustomProbes       []model.CustomProbe
	BaseURL            string
	Prober             engine.Prober
	Clock              engine.Clock
	MaxConcurrentNodes int
	// Paths overrides the real kernel factory (tests use a controlled path).
	Paths PathFactory
}

// LocalExecutor runs the engine in this process against the real node
// adapters. It is safe for concurrent use; one Run may execute several nodes
// concurrently, with a separate adapter and detector state for every node.
type LocalExecutor struct {
	opts LocalOptions

	mu         sync.Mutex
	active     map[attemptID]*localAttempt
	journal    *attemptJournal
	probeSlots chan struct{}
	initErr    error
	closed     bool
}

// NewLocalExecutor returns a local executor.
func NewLocalExecutor(opts LocalOptions) *LocalExecutor {
	if opts.Paths == nil {
		opts.Paths = NewKernelPathFactory()
	}
	if opts.MaxConcurrentNodes <= 0 {
		opts.MaxConcurrentNodes = 1
	}
	opts.Targets = append([]engine.Target(nil), opts.Targets...)
	opts.CustomProbes = model.CloneCustomProbes(opts.CustomProbes)
	journal, err := openJournal(opts.StateDir)
	return &LocalExecutor{
		opts:       opts,
		active:     make(map[attemptID]*localAttempt),
		journal:    journal,
		probeSlots: make(chan struct{}, 4),
		initErr:    err,
	}
}

var _ Executor = (*LocalExecutor)(nil)
var _ ProbeExecutor = (*LocalExecutor)(nil)

// RunProbe executes an exit-segment MTR observation directly on this worker.
func (e *LocalExecutor) RunProbe(ctx context.Context, req diagnostics.ProbeRequest) (diagnostics.Segment, error) {
	select {
	case e.probeSlots <- struct{}{}:
		defer func() { <-e.probeSlots }()
	case <-ctx.Done():
		return diagnostics.Segment{}, ctx.Err()
	}
	return diagnostics.MeasureExit(ctx, req, nil), nil
}

// SetTargets replaces the detection targets and, when positive, the default
// node concurrency used by attempts admitted from now on. Attempts already
// running keep the snapshot taken when they were admitted. A reverse-connected
// agent receives these values from the control service at run time.
func (e *LocalExecutor) SetTargets(targets []engine.Target, maxConcurrentNodes int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.opts.Targets = append([]engine.Target(nil), targets...)
	if maxConcurrentNodes > 0 {
		e.opts.MaxConcurrentNodes = maxConcurrentNodes
	}
}

// Targets returns the detection targets new attempts will use.
func (e *LocalExecutor) Targets() []engine.Target {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]engine.Target(nil), e.opts.Targets...)
}

// SetCustomProbes replaces the custom HTTP probes used by attempts admitted
// from now on without affecting already running attempts.
func (e *LocalExecutor) SetCustomProbes(probes []model.CustomProbe) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.opts.CustomProbes = model.CloneCustomProbes(probes)
}

// CustomProbes returns the custom HTTP probes new attempts will use.
func (e *LocalExecutor) CustomProbes() []model.CustomProbe {
	e.mu.Lock()
	defer e.mu.Unlock()
	return model.CloneCustomProbes(e.opts.CustomProbes)
}

// SetConfig atomically replaces detection targets, custom probes and (when
// positive) the default node concurrency for newly admitted attempts.
func (e *LocalExecutor) SetConfig(targets []engine.Target, probes []model.CustomProbe, maxConcurrentNodes int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.opts.Targets = append([]engine.Target(nil), targets...)
	e.opts.CustomProbes = model.CloneCustomProbes(probes)
	if maxConcurrentNodes > 0 {
		e.opts.MaxConcurrentNodes = maxConcurrentNodes
	}
}

// execute performs the admitted attempt through the engine.
func (e *LocalExecutor) execute(ctx context.Context, req ExecRequest, progress *localAttempt) ExecResult {
	result := ExecResult{TaskID: req.TaskID, BackendID: req.BackendID, Attempt: req.Attempt}
	selected := selectedItems(req.Selection)
	if len(selected) == 0 {
		result.Failure = backendFailure(req, "no_selected_items", "task has no selected test items")
		return result
	}
	if len(req.Nodes) == 0 {
		result.Failure = backendFailure(req, "backend_no_nodes", "backend received no imported nodes")
		return result
	}

	if req.Params.Diagnostic != "" && (req.DiagnosticPolicy == nil || req.DiagnosticPolicy.Validate() != nil || len(req.Nodes) > req.DiagnosticPolicy.MaxNodes || req.Params.Validate() != nil) {
		result.Failure = backendFailure(req, "diagnostic_denied", "diagnostic policy unavailable")
		return result
	}
	concurrency := req.MaxConcurrentNodes
	if concurrency <= 0 {
		concurrency = progress.maxNodes
	}
	if req.Params.Concurrency > 0 {
		if concurrency <= 0 || req.Params.Concurrency < concurrency {
			concurrency = req.Params.Concurrency
		}
	}
	if concurrency <= 0 {
		concurrency = 1
	}
	if req.Params.Diagnostic != "" {
		concurrency = min(concurrency, req.DiagnosticPolicy.Parallel)
	}
	if concurrency > len(req.Nodes) {
		concurrency = len(req.Nodes)
	}

	// One resolver per attempt: nodes of the same subscription share its
	// cache, and other tasks never see this subscription's DNS settings.
	servers, serversErr := engine.NewServerResolver(req.Resolver)

	cfg := engine.Config{
		Diagnostic: req.Params.Diagnostic, DiagnosticPolicy: req.DiagnosticPolicy,
		PayloadLimit: req.PerNodeLimit,
		PayloadRead:  progress.recordBytes,
		Measured:     progress.recordMeasurement,
		BackendID:    req.BackendID,
		Targets:      progress.targets,
		CustomProbes: mergeCustomProbes(progress.customProbes, req.CustomProbes),
		Prober:       e.opts.Prober,
		BaseURL:      e.opts.BaseURL,
		Clock:        e.opts.Clock,
	}
	// Apply the task snapshot parameters (latency sample count, bandwidth
	// duration and the three timeout limits) so execution matches the stored
	// snapshot instead of the engine defaults (R2/R4).
	cfg = req.Params.EngineConfig(cfg)
	eng := engine.NewWithScripts(cfg, req.Scripts)

	nodeResults := make([][]model.Measurement, len(req.Nodes))
	nodeRuns := make([][]model.ScriptRun, len(req.Nodes))
	// Workers claim nodes in submission order as slots become available.
	// Queued nodes occupy no goroutine and never build a path after cancellation.
	var next atomic.Int64
	var wg sync.WaitGroup
	for range concurrency {
		wg.Go(func() {
			for {
				i := int(next.Add(1) - 1)
				if i >= len(req.Nodes) {
					return
				}
				node := req.Nodes[i]
				if err := ctx.Err(); err != nil {
					nodeResults[i] = failedNodeMeasurements(req, node, err)
					continue
				}
				nodeResults[i], nodeRuns[i] = e.runNode(ctx, req, node, eng, servers, serversErr)
			}
		})
	}
	wg.Wait()

	var measurements, runs int
	for i := range nodeResults {
		measurements += len(nodeResults[i])
		runs += len(nodeRuns[i])
	}
	if measurements > 0 {
		result.Measurements = make([]model.Measurement, 0, measurements)
	}
	if runs > 0 {
		result.ScriptRuns = make([]model.ScriptRun, 0, runs)
	}
	for i := range nodeResults {
		result.Measurements = append(result.Measurements, nodeResults[i]...)
		result.ScriptRuns = append(result.ScriptRuns, nodeRuns[i]...)
	}
	sortMeasurements(result.Measurements, req.Nodes, req.Selection)

	if err := ctx.Err(); err != nil {
		code := "execution_canceled"
		if err == context.DeadlineExceeded {
			code = "execution_timeout"
		}
		result.Failure = &model.Failure{
			Code: code, Owner: model.OwnerTask, Message: err.Error(),
			TaskID: req.TaskID, BackendID: req.BackendID,
		}
	}
	return result
}

func (e *LocalExecutor) runNode(ctx context.Context, req ExecRequest, node model.ProxyNode, eng *engine.Engine, servers *engine.ServerResolver, serversErr error) ([]model.Measurement, []model.ScriptRun) {
	if serversErr != nil {
		return resolveFailedMeasurements(req, node, serversErr), nil
	}
	server, serverIPs := node.Server, []string(nil)
	var fakeIPRanges []string
	if req.Resolver != nil {
		fakeIPRanges = req.Resolver.FakeIPRanges
	}
	pinned, entry, err := PinNodeServer(ctx, servers, fakeIPRanges, node, resolveTimeout(req.Params))
	if err != nil {
		return resolveFailedMeasurements(req, node, err), nil
	}
	node = pinned
	server, serverIPs = entry.BatchServer(node.Server)
	path, release, err := e.opts.Paths.Build(node)
	if err != nil {
		return failedNodeMeasurements(req, node, err), nil
	}
	defer func() {
		if release != nil {
			_ = release()
		}
	}()

	batch := engine.Batch{Server: server, ServerIPs: serverIPs,
		TaskID: req.TaskID, NodeID: node.InstanceID, BackendID: req.BackendID,
		Attempt: req.Attempt, Selection: &req.Selection, Selected: req.Selection.Selected,
	}
	return eng.RunNodeWithScriptRuns(ctx, path, batch)
}

func mergeCustomProbes(base, override []model.CustomProbe) []model.CustomProbe {
	if len(override) == 0 {
		return model.CloneCustomProbes(base)
	}
	if len(base) == 0 {
		return model.CloneCustomProbes(override)
	}
	out := model.CloneCustomProbes(base)
	indexByID := make(map[string]int, len(out))
	for i, p := range out {
		indexByID[p.ID] = i
	}
	for _, p := range override {
		cp := p.Clone()
		if idx, ok := indexByID[cp.ID]; ok {
			out[idx] = cp
		} else {
			indexByID[cp.ID] = len(out)
			out = append(out, cp)
		}
	}
	return out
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
