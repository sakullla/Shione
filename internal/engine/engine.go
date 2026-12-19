package engine

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tideecho/tideecho/internal/diagnostics"
	"github.com/tideecho/tideecho/internal/model"
)

// Target is one configured network target. Purpose selects which detector
// consumes it. The administrator supplies every URL; the engine never sends
// detection traffic to a hard-coded external address.
type Target struct {
	Purpose targetPurpose
	// URL is the endpoint (scheme://host[:port]/path). Non-HTTP purposes
	// (udp_echo, dns, ssh) still use an http(s) URL whose host:port names the
	// target, so one validator covers every target.
	URL       string
	SizeBytes int64
	// Match carries purpose-specific data: IP locations for entry/exit echo,
	// signer names for the UDP echo, and "region=XX:1.2.3.4" entries for the
	// DNS echo answer table.
	Match string
	// Service binds a purpose service target to one service name
	// ("youtube"); ItemID binds it to an exact item.
	Service string
	ItemID  string
	// HTTPHeader are extra request headers ("Name: Value", separated by \n)
	// sent on latency/service requests, e.g. a downloadable YouTube asset.
	HTTPHeader string
}

// ValidURL reports whether the target has a parseable http(s) URL, or a
// stun://host[:port] URL for PurposeUDPEcho targets.
func (t Target) ValidURL() bool {
	if t.URL == "" {
		return false
	}
	u, err := url.Parse(t.URL)
	if err != nil || u.Host == "" {
		return false
	}
	if t.Purpose == PurposeUDPEcho && strings.EqualFold(u.Scheme, "stun") {
		_, err := parseSTUNURL(t.URL)
		return err == nil
	}
	return u.Scheme == "http" || u.Scheme == "https"
}

// Config configures an Engine for one backend. Node and Targets come from
// the backend configuration; BackendID is stamped on every measurement.
type Config struct {
	Diagnostic       string
	DiagnosticPolicy *diagnostics.Policy
	// PayloadLimit bounds each direction for one node. A nil limit uses the
	// backend target caps. A zero directional limit forbids that transfer.
	PayloadLimit *model.PayloadBytes
	// PayloadRead observes positive increments as the transport consumes a body.
	PayloadRead func(model.Direction, int64)
	// Measured observes completed items, including failures, before the batch ends.
	Measured  func(model.Measurement)
	BackendID string
	// Node is the dialer for the node under test. Run requires it; RunNode
	// takes the path per call.
	Node NodePath
	// Targets are the administrator-configured detection targets.
	Targets []Target
	// CustomProbes are administrator-defined HTTP service unlock probes.
	CustomProbes []model.CustomProbe
	// Prober executes service and echo HTTP logic. Defaults to the native
	// prober; tests inject a fake.
	Prober Prober
	// ExposeIPMapped marks exit IPs listed in the exit echo target's Match
	// as restricted (the IP belongs to the echo service network).
	ExposeIPMapped bool
	// BaseURL overrides the service endpoint host (tests point the eleven
	// services at httptest servers). Production leaves it empty.
	BaseURL string

	LatencySamples  int
	SingleTimeout   time.Duration
	ServiceTimeout  time.Duration
	Timeout         time.Duration
	DownloadSeconds int
	UploadSeconds   int
	DownloadThreads int
	UploadThreads   int

	// ScriptTimeout limits one script run; default DefaultScriptTimeout.
	ScriptTimeout   time.Duration
	ScriptMaxOutput int
	// Clock is injectable so bandwidth sampling can be driven deterministically.
	Clock Clock
}

// Defaults for detector limits.
const (
	DefaultLatencySamples  = 10
	DefaultSingleTimeout   = 5 * time.Second
	DefaultTimeout         = 90 * time.Second
	DefaultDownloadSeconds = 15
	DefaultUploadSeconds   = 15
	DefaultDownloadThreads = 1
	DefaultUploadThreads   = 1
	MaxSpeedThreads        = 32
	DefaultScriptTimeout   = 5 * time.Second
	DefaultScriptMaxOutput = 2000
)

// Clock abstracts time so bandwidth sampling can be driven deterministically
// in tests. Production uses the monotonic clock.
type Clock interface {
	Now() time.Time
}

type wallClock struct{}

func (wallClock) Now() time.Time { return time.Now() }

// Batch is a set of items to run on one node. Selection is the frozen
// offered/selected snapshot; nil means "all enabled items". NodeID and
// BackendID are recorded on every measurement.
type Batch struct {
	Server string
	// ServerIPs, when set, are the node server addresses already resolved
	// with the subscription's hosts/dns settings. The entry item reports them
	// instead of resolving Server again with the system resolver.
	ServerIPs []string
	TaskID    string
	NodeID    string
	BackendID string
	Attempt   int
	Selection *model.ItemSelection
	Selected  []string
}

// DynamicSpeedURL is the sentinel download URL indicating dynamic selection
// from a configured pool of speed targets (koipy / MiaoSpeed DYNAMIC:ALL).
const DynamicSpeedURL = "DYNAMIC:ALL"

// IsDynamicSpeedURL reports whether raw is the DYNAMIC:ALL pool sentinel.
func IsDynamicSpeedURL(raw string) bool {
	return strings.EqualFold(strings.TrimSpace(raw), DynamicSpeedURL)
}

// Engine holds detector configuration and compiled scripts. Once configured, it
// can run concurrent batches with independent node paths and measurement state.
type Engine struct {
	Config  Config
	Scripts []model.Script

	registry          map[string]scriptEntry
	customProbes      map[string]model.CustomProbe
	downloadTargetSeq atomic.Uint64
	uploadTargetSeq   atomic.Uint64
}

// New creates an Engine. Scripts are offered only when Enabled is true;
// disabled scripts are never executed. A script that fails to load is still
// registered so a selection of it reports the load error against the script.
func New(cfg Config, scripts []model.Script) *Engine {
	rawSingleTimeout := cfg.SingleTimeout
	if cfg.Timeout <= 0 {
		cfg.Timeout = DefaultTimeout
	}
	if cfg.SingleTimeout <= 0 {
		cfg.SingleTimeout = DefaultSingleTimeout
	}
	if cfg.ServiceTimeout <= 0 {
		if rawSingleTimeout > 0 && rawSingleTimeout < DefaultSingleTimeout {
			cfg.ServiceTimeout = rawSingleTimeout
		} else if cfg.SingleTimeout > DefaultServiceTimeout {
			cfg.ServiceTimeout = cfg.SingleTimeout
		} else {
			cfg.ServiceTimeout = DefaultServiceTimeout
		}
	}
	if cfg.LatencySamples <= 0 {
		cfg.LatencySamples = DefaultLatencySamples
	}
	if cfg.DownloadSeconds <= 0 {
		cfg.DownloadSeconds = DefaultDownloadSeconds
	}
	if cfg.UploadSeconds <= 0 {
		cfg.UploadSeconds = DefaultUploadSeconds
	}
	if cfg.DownloadThreads <= 0 {
		cfg.DownloadThreads = DefaultDownloadThreads
	} else if cfg.DownloadThreads > MaxSpeedThreads {
		cfg.DownloadThreads = MaxSpeedThreads
	}
	if cfg.UploadThreads <= 0 {
		cfg.UploadThreads = DefaultUploadThreads
	} else if cfg.UploadThreads > MaxSpeedThreads {
		cfg.UploadThreads = MaxSpeedThreads
	}
	if cfg.ScriptTimeout <= 0 {
		cfg.ScriptTimeout = DefaultScriptTimeout
	}
	if cfg.ScriptMaxOutput <= 0 {
		cfg.ScriptMaxOutput = DefaultScriptMaxOutput
	}
	if cfg.Clock == nil {
		cfg.Clock = wallClock{}
	}
	if cfg.Prober == nil {
		cfg.Prober = &serviceProbe{}
	}
	cfg.CustomProbes = normalizeCustomProbes(cfg.CustomProbes)
	e := &Engine{
		Config:       cfg,
		Scripts:      copyScripts(scripts),
		registry:     map[string]scriptEntry{},
		customProbes: map[string]model.CustomProbe{},
	}
	for _, probe := range cfg.CustomProbes {
		if itemID := probe.ItemID(); itemID != "" {
			e.customProbes[itemID] = probe
		}
	}
	for _, script := range scripts {
		entry, err := compileScript(script)
		if err != nil {
			entry.loadErr = err
		}
		e.registry[script.ID] = entry
	}
	return e
}

func normalizeCustomProbes(in []model.CustomProbe) []model.CustomProbe {
	if len(in) == 0 {
		return nil
	}
	out := make([]model.CustomProbe, 0, len(in))
	for _, p := range in {
		rawTimeout := p.TimeoutSeconds
		norm := p.Normalized()
		if rawTimeout <= 0 {
			norm.TimeoutSeconds = 0
		}
		out = append(out, norm)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Order != out[j].Order {
			return out[i].Order < out[j].Order
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func (e *Engine) serviceTimeout() time.Duration {
	if e.Config.ServiceTimeout > 0 {
		return e.Config.ServiceTimeout
	}
	if e.Config.SingleTimeout > 0 {
		return e.Config.SingleTimeout
	}
	return DefaultServiceTimeout
}

func (e *Engine) customProbeByItem(itemID string) (model.CustomProbe, bool) {
	p, ok := e.customProbes[itemID]
	return p, ok
}

func copyScripts(in []model.Script) []model.Script {
	out := make([]model.Script, len(in))
	copy(out, in)
	return out
}

// Run executes the batch against Config.Node.
func (e *Engine) Run(ctx context.Context, batch Batch) []model.Measurement {
	results, _ := e.RunWithScriptRuns(ctx, batch)
	return results
}

// RunWithScriptRuns is Run plus the audit records of executed scripts (R5:
// every invocation keeps script id, version, start, duration and status).
func (e *Engine) RunWithScriptRuns(ctx context.Context, batch Batch) ([]model.Measurement, []model.ScriptRun) {
	if e.Config.Node == nil {
		return e.errorBatch(batch, model.OwnerBackend, "engine has no node path configured"), nil
	}
	return e.RunNodeWithScriptRuns(ctx, e.Config.Node, batch)
}

// RunNode executes the batch against path. Items run concurrently and every
// selected item yields exactly one measurement in selection order. An item
// selected but not offered by this backend is recorded as failed with owner
// input, never silently dropped.
func (e *Engine) RunNode(ctx context.Context, path NodePath, batch Batch) []model.Measurement {
	results, _ := e.RunNodeWithScriptRuns(ctx, path, batch)
	return results
}

// RunNodeWithScriptRuns is RunNode plus the script audit records.
func (e *Engine) RunNodeWithScriptRuns(ctx context.Context, path NodePath, batch Batch) ([]model.Measurement, []model.ScriptRun) {
	if path == nil {
		return e.errorBatch(batch, model.OwnerBackend, "engine received no node path"), nil
	}
	if batch.Selection == nil {
		selection := e.BuildSelection(batch.Selected)
		batch.Selection = &selection
	}
	if batch.BackendID == "" {
		batch.BackendID = e.Config.BackendID
	}
	run := newRun(e, path, batch)
	items := run.items()
	results := make([]model.Measurement, len(items))
	// Only RTT loss consumes latency samples. Keep bandwidth and other heavy
	// probes behind the latency barrier to avoid distorting the samples.
	var latency, probes sync.WaitGroup
	var deferred []int
	for i, item := range items {
		switch item.ID {
		case ItemTCPPing, ItemHTTP:
			latency.Go(func() { results[i] = run.runItem(ctx, item) })
		case ItemDiagnostic, ItemEntryIP, ItemNodeEntry, ItemExitIP, ItemExitV4, ItemExitV6, ItemDNSRegion:
			probes.Go(func() { results[i] = run.runItem(ctx, item) })
		default:
			deferred = append(deferred, i)
		}
	}
	latency.Wait()
	for _, i := range deferred {
		if e.Config.Diagnostic == diagnostics.Loaded && (items[i].ID == ItemDownload || items[i].ID == ItemUpload) {
			results[i] = run.runItem(ctx, items[i])
			continue
		}
		probes.Go(func() { results[i] = run.runItem(ctx, items[i]) })
	}
	probes.Wait()
	return results, run.scriptRunRecords()
}

func (e *Engine) errorBatch(batch Batch, owner model.FailureOwner, msg string) []model.Measurement {
	ids := batch.Selected
	if batch.Selection != nil {
		ids = batch.Selection.Selected
	}
	results := make([]model.Measurement, 0, len(ids))
	for _, id := range ids {
		results = append(results, fail(baseMeasurement(batch, model.TestItem{ID: id}, e.Config.Clock.Now()), owner, msg))
	}
	return results
}

// run is the per-batch detector context. Latency samples collected by any
// latency item are kept here so the packet loss item can use the attempted
// denominator without re-running the latency items.
type run struct {
	engine *Engine
	path   NodePath
	batch  Batch
	start  time.Time

	mu              sync.Mutex
	records         map[string]*latencyRecord
	scriptRuns      []model.ScriptRun
	httpObservation *diagnostics.Observation
}

func newRun(e *Engine, path NodePath, batch Batch) *run {
	return &run{
		engine:  e,
		path:    path,
		batch:   batch,
		start:   e.Config.Clock.Now(),
		records: map[string]*latencyRecord{},
	}
}

// items returns the selected items in selection order. Items not offered by
// this backend are still returned (Enabled true) so dispatch can report them.
// A repeated selection is collapsed to one item so two goroutines never share
// one latencyRecord.
func (r *run) items() []model.TestItem {
	selection := r.batch.Selection
	items := make([]model.TestItem, 0, len(selection.Selected))
	seen := map[string]bool{}
	for _, id := range selection.Selected {
		if seen[id] {
			continue
		}
		seen[id] = true
		item, ok := selection.Item(id)
		if !ok {
			item = model.TestItem{ID: id, Enabled: true}
		}
		if item.ScriptID == "" {
			// Resolve a selection snapshot that only carries the item ID to
			// the registered script or custom probe implementing it.
			if script, found := r.engine.scriptByItem(id); found {
				item.ScriptID = script.ID
				item.Kind = model.MetricScript
				item.Unit = model.UnitText
				item.Enabled = script.Enabled
			} else if probe, found := r.engine.customProbeByItem(id); found {
				if item.Label == "" {
					item.Label = probe.Name
				}
				if item.Kind == "" {
					item.Kind = model.MetricService
				}
				if item.Unit == "" {
					item.Unit = model.UnitText
				}
				item.Category = CategoryService
				item.Enabled = item.Enabled && probe.Enabled
			}
		}
		items = append(items, item)
	}
	return items
}

// scriptByItem returns the registered script that implements itemID.
func (e *Engine) scriptByItem(itemID string) (model.Script, bool) {
	for _, script := range e.Scripts {
		if script.ItemID == itemID {
			return script, true
		}
	}
	return model.Script{}, false
}

func (r *run) record(itemID string) *latencyRecord {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec, ok := r.records[itemID]
	if !ok {
		rec = &latencyRecord{}
		r.records[itemID] = rec
	}
	return rec
}

func (r *run) recordIfPresent(itemID string) (*latencyRecord, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec, ok := r.records[itemID]
	return rec, ok
}

// addScriptRun records one script invocation for the batch audit trail.
func (r *run) addScriptRun(record model.ScriptRun) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.scriptRuns = append(r.scriptRuns, record)
}

func (r *run) scriptRunRecords() []model.ScriptRun {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]model.ScriptRun, len(r.scriptRuns))
	copy(out, r.scriptRuns)
	return out
}

// base constructs a measurement for item on the run's node.
func (r *run) base(item model.TestItem) model.Measurement {
	return baseMeasurement(r.batch, item, r.engine.Config.Clock.Now())
}

func baseMeasurement(batch Batch, item model.TestItem, now time.Time) model.Measurement {
	return model.Measurement{
		TaskID:    batch.TaskID,
		NodeID:    batch.NodeID,
		BackendID: batch.BackendID,
		ItemID:    item.ID,
		Kind:      item.Kind,
		Unit:      item.Unit,
		Direction: item.Direction,
		Attempt:   batch.Attempt,
		TestedAt:  now,
	}
}

// runItem executes one item with panic isolation and an item deadline.
func (r *run) runItem(parent context.Context, item model.TestItem) (m model.Measurement) {
	e := r.engine
	ctx, cancel := context.WithTimeout(parent, e.Config.Timeout)
	defer cancel()
	defer func() {
		if rec := recover(); rec != nil {
			m = fail(r.base(item), model.OwnerBackend, fmt.Sprintf("detector panic: %v", rec))
		}
		m = r.stamp(m, item)
		if e.Config.Measured != nil {
			e.Config.Measured(m)
		}
	}()
	m = r.dispatch(ctx, item)
	return m
}

// dispatch routes an item to its detector, custom probe or script.
func (r *run) dispatch(ctx context.Context, item model.TestItem) model.Measurement {
	if item.ScriptID != "" {
		return r.runScript(ctx, item)
	}
	if probe, ok := r.engine.customProbeByItem(item.ID); ok {
		if !item.Enabled || !probe.Enabled {
			return fail(r.base(item), model.OwnerInput, "item is disabled on this backend")
		}
		return r.runCustomProbe(ctx, item, probe)
	}
	if item.ID == ItemDiagnostic {
		return r.routeDiagnostic(ctx, item)
	}
	handler := nativeHandlers[item.ID]
	if handler == nil {
		return fail(r.base(item), model.OwnerInput, "item is not implemented by this backend")
	}
	if !item.Enabled {
		// Selected but disabled (e.g. a script disabled after submission).
		return fail(r.base(item), model.OwnerInput, "item is disabled on this backend")
	}
	m := handler(ctx, r, item)
	mode := r.engine.Config.Diagnostic

	if item.ID == ItemHTTP && mode == diagnostics.HTTP {
		m.Diagnostic = r.httpObservation
	}

	if rec, ok := r.recordIfPresent(item.ID); ok {
		if attempts, _ := rec.snapshot(); len(attempts) > 0 {
			m.Samples = rec.samples()
			if item.ID == ItemTCPPing && (mode == diagnostics.Stability || mode == diagnostics.Loaded) {
				m.Diagnostic = &diagnostics.Observation{Mode: mode, Idle: distribution(attempts)}
			}
			if m.HasValue && m.Status == model.StatusSuccess {
				stats := rec.stats()
				m.Stats = &stats
			}
		}
	}
	if !m.HasValue {
		m.Samples = nil
	}
	return m
}

// stamp enforces identity fields so a detector cannot forge node or backend
// identity, and guarantees a status.
func (r *run) stamp(m model.Measurement, item model.TestItem) model.Measurement {
	m.TaskID = r.batch.TaskID
	m.NodeID = r.batch.NodeID
	m.BackendID = r.batch.BackendID
	m.ItemID = item.ID
	m.Attempt = r.batch.Attempt
	if m.Kind == "" {
		m.Kind = item.Kind
	}
	if m.Unit == "" {
		m.Unit = item.Unit
	}
	if m.Direction == model.DirectionNone {
		m.Direction = item.Direction
	}
	if m.Status == "" {
		m.Status = model.StatusFailed
		m.FailureOwner = model.OwnerBackend
		if m.Message == "" {
			m.Message = "detector returned no status"
		}
	}
	if m.Status != model.StatusSuccess {
		m.HasValue = false
	}
	if m.Stats != nil && !m.HasValue {
		m.Stats = nil
	}
	if m.TestedAt.IsZero() {
		m.TestedAt = r.engine.Config.Clock.Now()
	}
	return m
}

func fail(m model.Measurement, owner model.FailureOwner, msg string) model.Measurement {
	m.Status = model.StatusFailed
	m.FailureOwner = owner
	m.HasValue = false
	m.Message = msg
	return m
}

// target returns the first configured target with the purpose.
func (e *Engine) target(purpose targetPurpose) *Target {
	for i := range e.Config.Targets {
		if e.Config.Targets[i].Purpose == purpose && e.Config.Targets[i].ValidURL() {
			return &e.Config.Targets[i]
		}
	}
	return nil
}

func (e *Engine) targets(purpose targetPurpose) []*Target {
	var out []*Target
	for i := range e.Config.Targets {
		if e.Config.Targets[i].Purpose == purpose && e.Config.Targets[i].ValidURL() {
			out = append(out, &e.Config.Targets[i])
		}
	}
	return out
}

// speedTargets returns all valid targets for a bandwidth purpose rotated by
// the per-purpose round-robin counter so multi-target pools spread load evenly
// across nodes while preserving single-target behavior when only one target exists.
func (e *Engine) speedTargets(purpose targetPurpose) []*Target {
	list := e.targets(purpose)
	if len(list) <= 1 {
		return list
	}
	var seq uint64
	switch purpose {
	case PurposeDownload:
		seq = e.downloadTargetSeq.Add(1) - 1
	case PurposeUpload:
		seq = e.uploadTargetSeq.Add(1) - 1
	default:
		return list
	}
	start := int(seq % uint64(len(list)))
	if start == 0 {
		return list
	}
	rotated := make([]*Target, len(list))
	for i := range list {
		rotated[i] = list[(start+i)%len(list)]
	}
	return rotated
}

// findServiceTarget resolves the configured target for a service item.
func findServiceTarget(targets []Target, itemID string) *Target {
	for i := range targets {
		t := &targets[i]
		if t.Purpose != PurposeService || !t.ValidURL() {
			continue
		}
		if t.ItemID != "" && t.ItemID == itemID {
			return t
		}
		if t.ItemID == "" && t.Service != "" && "service."+t.Service == itemID {
			return t
		}
	}
	return nil
}

// parseHeaders parses "Name: Value" lines separated by newlines.
func parseHeaders(raw string) [][2]string {
	var headers [][2]string
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		headers = append(headers, [2]string{strings.TrimSpace(name), strings.TrimSpace(value)})
	}
	return headers
}
