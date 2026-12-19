// Package worker executes one dispatch of a TideEcho test task on a test
// backend. The control service talks to test backends only through the
// Executor interface, so a single process can run the local backend and remote
// backends (HTTP) behind the same contract.
//
// Every execution request carries the frozen task snapshot: the imported nodes
// (with their nested Mihomo transport configuration), the selected item
// snapshot, the script sources selected at submission time and the speed
// parameters. Results are stamped with task, backend, node, item and attempt so
// the control service can deduplicate receipts and reject stale attempts.
package worker

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/diagnostics"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
)

// Params are the per-task speed, timeout, concurrency and sort parameters
// stored in the task snapshot. Zero fields fall back to defaults.
type Params struct {
	Diagnostic           string `json:"diagnostic,omitempty"`
	DiagnosticRevision   string `json:"diagnostic_revision,omitempty"`
	LatencySamples       int    `json:"latency_samples,omitempty"`
	DownloadSeconds      int    `json:"download_seconds,omitempty"`
	UploadSeconds        int    `json:"upload_seconds,omitempty"`
	DownloadThreads      int    `json:"download_threads,omitempty"`
	UploadThreads        int    `json:"upload_threads,omitempty"`
	TimeoutSeconds       int    `json:"timeout_seconds,omitempty"`
	SingleTimeoutSeconds int    `json:"single_timeout_seconds,omitempty"`
	ScriptTimeoutSeconds int    `json:"script_timeout_seconds,omitempty"`
	Concurrency          int    `json:"concurrency,omitempty"`
	SortBy               string `json:"sort_by,omitempty"`
	BackendMode          string `json:"backend_mode,omitempty"`
}

// Normalized applies the documented defaults without mutating p.
func (p Params) Normalized() Params {
	if p.LatencySamples <= 0 {
		p.LatencySamples = engine.DefaultLatencySamples
	}
	if p.DownloadSeconds <= 0 {
		p.DownloadSeconds = engine.DefaultDownloadSeconds
	}
	if p.UploadSeconds <= 0 {
		p.UploadSeconds = engine.DefaultUploadSeconds
	}
	if p.DownloadThreads <= 0 {
		p.DownloadThreads = engine.DefaultDownloadThreads
	} else if p.DownloadThreads > engine.MaxSpeedThreads {
		p.DownloadThreads = engine.MaxSpeedThreads
	}
	if p.UploadThreads <= 0 {
		p.UploadThreads = engine.DefaultUploadThreads
	} else if p.UploadThreads > engine.MaxSpeedThreads {
		p.UploadThreads = engine.MaxSpeedThreads
	}
	if p.TimeoutSeconds <= 0 {
		p.TimeoutSeconds = int(engine.DefaultTimeout / time.Second)
	}
	if p.SingleTimeoutSeconds <= 0 {
		p.SingleTimeoutSeconds = int(engine.DefaultSingleTimeout / time.Second)
	}
	if p.ScriptTimeoutSeconds <= 0 {
		p.ScriptTimeoutSeconds = int(engine.DefaultScriptTimeout / time.Second)
	}
	if p.Concurrency < 0 {
		p.Concurrency = 0
	}
	p.SortBy = strings.ToLower(strings.TrimSpace(p.SortBy))
	p.BackendMode = strings.ToLower(strings.TrimSpace(p.BackendMode))
	return p
}

// Validate checks explicit parameter bounds (zero values mean "use default").
func (p Params) Validate() error {
	if !diagnostics.Valid(p.Diagnostic) {
		return fmt.Errorf("unsupported diagnostic")
	}
	if p.DownloadThreads < 0 || p.DownloadThreads > engine.MaxSpeedThreads {
		return fmt.Errorf("download_threads: must be between 0 and %d", engine.MaxSpeedThreads)
	}
	if p.UploadThreads < 0 || p.UploadThreads > engine.MaxSpeedThreads {
		return fmt.Errorf("upload_threads: must be between 0 and %d", engine.MaxSpeedThreads)
	}
	if p.TimeoutSeconds != 0 && (p.TimeoutSeconds < 5 || p.TimeoutSeconds > 300) {
		return fmt.Errorf("timeout_seconds: must be between 5 and 300")
	}
	if p.SingleTimeoutSeconds != 0 && (p.SingleTimeoutSeconds < 1 || p.SingleTimeoutSeconds > 60) {
		return fmt.Errorf("single_timeout_seconds: must be between 1 and 60")
	}
	if p.ScriptTimeoutSeconds != 0 && (p.ScriptTimeoutSeconds < 1 || p.ScriptTimeoutSeconds > 60) {
		return fmt.Errorf("script_timeout_seconds: must be between 1 and 60")
	}
	if p.Concurrency < 0 {
		return fmt.Errorf("concurrency: must be non-negative")
	}
	if !model.ValidSortBy(p.SortBy) {
		return fmt.Errorf("sort_by: unsupported sort order %q", p.SortBy)
	}
	if !model.ValidBackendMode(p.BackendMode) {
		return fmt.Errorf("backend_mode: must be parallel, pipeline or serial")
	}
	return nil
}

// EngineConfig converts the snapshot into engine configuration. Targets and
// backend identity are supplied by the executor because they belong to the
// backend deployment, not to the task.
func (p Params) EngineConfig(cfg engine.Config) engine.Config {
	p = p.Normalized()
	cfg.LatencySamples = p.LatencySamples
	cfg.DownloadSeconds = p.DownloadSeconds
	cfg.UploadSeconds = p.UploadSeconds
	cfg.DownloadThreads = p.DownloadThreads
	cfg.UploadThreads = p.UploadThreads
	cfg.Timeout = time.Duration(p.TimeoutSeconds) * time.Second
	cfg.SingleTimeout = time.Duration(p.SingleTimeoutSeconds) * time.Second
	cfg.ScriptTimeout = time.Duration(p.ScriptTimeoutSeconds) * time.Second
	return cfg
}

// ExecRequest is one backend dispatch. Nodes and Scripts are the frozen task
// snapshot; they can contain node credentials and must only travel to the
// selected backend.
type ExecRequest struct {
	DiagnosticPolicy   *diagnostics.Policy   `json:"diagnostic_policy,omitempty"`
	PerNodeLimit       *model.PayloadBytes   `json:"per_node_limit,omitempty"`
	Deadline           time.Time             `json:"deadline,omitempty"`
	TaskID             string                `json:"task_id"`
	BackendID          string                `json:"backend_id"`
	Attempt            int                   `json:"attempt"`
	Nodes              []model.ProxyNode     `json:"nodes"`
	Selection          model.ItemSelection   `json:"selection"`
	Scripts            []engine.ScriptSource `json:"scripts,omitempty"`
	CustomProbes       []model.CustomProbe   `json:"custom_probes,omitempty"`
	Params             Params                `json:"params"`
	MaxConcurrentNodes int                   `json:"max_concurrent_nodes,omitempty"`
	// Resolver is the subscription's hosts/dns settings frozen with the node
	// snapshot. When present, node servers are resolved with it instead of
	// the backend's system resolver. Older backends ignore the field. It can
	// name private DNS servers and, like Nodes, only travels to the backend.
	Resolver *model.ResolverProfile `json:"resolver,omitempty"`
}

// A synchronous caller's deadline bounds the attempt even if the HTTP
// connection to a remote worker later disappears.
func (req ExecRequest) withCallerDeadline(ctx context.Context) ExecRequest {
	if deadline, ok := ctx.Deadline(); ok && (req.Deadline.IsZero() || deadline.Before(req.Deadline)) {
		req.Deadline = deadline
	}
	return req
}

// ExecResult is one backend's completed execution. Failure is set when the
// backend could not execute at all (for example no nodes or an internal
// error); per-node and per-item failures stay in Measurements.
type ExecResult struct {
	Usage        model.PayloadBytes  `json:"usage"`
	Sequence     int64               `json:"sequence,omitempty"`
	TaskID       string              `json:"task_id"`
	BackendID    string              `json:"backend_id"`
	Attempt      int                 `json:"attempt"`
	Measurements []model.Measurement `json:"measurements,omitempty"`
	ScriptRuns   []model.ScriptRun   `json:"script_runs,omitempty"`
	Failure      *model.Failure      `json:"failure,omitempty"`
}

// ExecState is the observed lifecycle of one dispatched attempt.
type ExecState string

const (
	ExecPending   ExecState = "pending"
	ExecRunning   ExecState = "running"
	ExecCompleted ExecState = "completed"
	ExecFailed    ExecState = "failed"
	ExecCanceled  ExecState = "canceled"
	// ExecInterrupted means admission is durable but final usage is uncertain.
	// Keep the reservation and reconcile this attempt without rerunning it.
	ExecInterrupted ExecState = "interrupted"
	// ExecUnknown means the executor cannot observe the attempt (for example a
	// control service that restarted after a local run). The control service
	// may retry with a new attempt.
	ExecUnknown ExecState = "unknown"
)

// ExecStatus is returned when the control service verifies a running attempt
// before deciding whether to retry it.
type ExecStatus struct {
	State     ExecState      `json:"state"`
	Result    *ExecResult    `json:"result,omitempty"`
	Failure   *model.Failure `json:"failure,omitempty"`
	UpdatedAt time.Time      `json:"updated_at"`
}

// AgentConfig is the deployment configuration the control service pushes to a
// reverse-connected agent with PUT /agent/config. Targets belong to the
// backend, not to a task, so they travel separately from ExecRequest.
type AgentConfig struct {
	Targets            []engine.Target     `json:"targets"`
	CustomProbes       []model.CustomProbe `json:"custom_probes,omitempty"`
	MaxConcurrentNodes int                 `json:"max_concurrent_nodes,omitempty"`
}

// Capabilities reports the execution guarantees available on a backend.
type Capabilities struct {
	Diagnostics  *diagnostics.Capability `json:"diagnostics,omitempty"`
	JournalID    string                  `json:"journal_id,omitempty"`
	Durable      bool                    `json:"durable"`
	Cancellation bool                    `json:"cancellation"`
	Metered      bool                    `json:"metered"`
	// SubscriptionDNS reports that the backend honors ExecRequest.Resolver.
	// Older agents and workers omit it and resolve node servers with their
	// own system DNS.
	SubscriptionDNS bool `json:"subscription_dns,omitempty"`
	// MultiThreadSpeed reports that the backend honors Params.DownloadThreads
	// and Params.UploadThreads. Older agents and workers omit it and execute
	// single-threaded bandwidth tests.
	MultiThreadSpeed bool `json:"multi_thread_speed,omitempty"`
	// Version is the release version of the worker binary.
	Version string `json:"version,omitempty"`
	// Kernel describes the compiled-in proxy kernel of the worker.
	Kernel model.KernelVersion `json:"kernel,omitzero"`
}

// JournalExecutor binds all attempt operations to the specified durable journal.
// A replacement worker must reject the request before reading or changing a key.
type JournalExecutor interface {
	ManagedExecutor
	BindJournal(id string) (ManagedExecutor, error)
}

// ManagedExecutor admits an attempt independently of the caller's connection.
type ManagedExecutor interface {
	Executor
	Start(context.Context, ExecRequest) (ExecStatus, error)
	Cancel(context.Context, string, string, int) (ExecStatus, error)
	Capabilities(context.Context) (Capabilities, error)
}

// ProbeExecutor runs an exit-segment MTR observation on a Shione worker/agent.
type ProbeExecutor interface {
	RunProbe(ctx context.Context, req diagnostics.ProbeRequest) (diagnostics.Segment, error)
}

// Executor runs and reports task attempts on one backend.
type Executor interface {
	// Run executes req synchronously. A returned error means the dispatch could
	// not reach a decision; a returned result may carry a backend-level
	// Failure. Partial measurements must be preserved even on error.
	Run(ctx context.Context, req ExecRequest) (ExecResult, error)
	// Status reports a previous attempt. ExecUnknown lets control retry.
	Status(ctx context.Context, taskID, backendID string, attempt int) (ExecStatus, error)
}
