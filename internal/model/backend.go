package model

import "time"

// BackendKind distinguishes the local single-machine executor from remote
// test backends.
type BackendKind string

const (
	BackendLocal     BackendKind = "local"
	BackendRemote    BackendKind = "remote"
	BackendMiaoSpeed BackendKind = "miaospeed"
	// BackendAgent is a backend that dials the control service itself over a
	// reverse tunnel. It is only created by enrollment, never by manual
	// registration or YAML configuration.
	BackendAgent BackendKind = "agent"
)

// BackendState is the observed reachability of a registered backend.
type BackendState string

const (
	BackendOnline   BackendState = "online"
	BackendOffline  BackendState = "offline"
	BackendDegraded BackendState = "degraded"
	BackendUnknown  BackendState = "unknown"
)

// Capacity limits how much work a backend accepts.
type Capacity struct {
	MaxConcurrentTasks int `json:"max_concurrent_tasks,omitempty"`
	MaxConcurrentNodes int `json:"max_concurrent_nodes,omitempty"`
	MaxBandwidthMbps   int `json:"max_bandwidth_mbps,omitempty"`
}

// Backend is a registered execution location. The kernel version is reported
// by the backend itself, never assumed from the control service build.
type Backend struct {
	ID         string        `json:"id"`
	Name       string        `json:"name"`
	Kind       BackendKind   `json:"kind"`
	Address    string        `json:"address,omitempty"`
	State      BackendState  `json:"state"`
	Kernel     KernelVersion `json:"kernel"`
	Capacity   Capacity      `json:"capacity"`
	LastSeen   time.Time     `json:"last_seen"`
	Registered time.Time     `json:"registered"`
	// Failure keeps the reason the backend is offline or degraded.
	Failure *Failure `json:"failure,omitempty"`
}

// Executor is the minimal identity passed to workers when dispatching work.
type Executor struct {
	ID     string        `json:"id"`
	Name   string        `json:"name"`
	Kind   BackendKind   `json:"kind"`
	Kernel KernelVersion `json:"kernel"`
}

// Executor returns the dispatch identity of the backend.
func (b Backend) Executor() Executor {
	return Executor{ID: b.ID, Name: b.Name, Kind: b.Kind, Kernel: b.Kernel}
}

// ScriptKind separates built-in TideEcho checks, administrator scripts and
// scripts supplied by a compatibility request.
type ScriptKind string

const (
	ScriptBuiltin ScriptKind = "builtin"
	ScriptCustom  ScriptKind = "custom"
	ScriptCompat  ScriptKind = "compat"
)

// Script is a versioned detection script descriptor.
type Script struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Version     string     `json:"version"`
	Description string     `json:"description,omitempty"`
	Kind        ScriptKind `json:"kind"`
	Enabled     bool       `json:"enabled"`
	// ItemID is the selectable test item this script implements.
	ItemID  string        `json:"item_id"`
	Timeout time.Duration `json:"timeout"`
	// Source is a path, module name or content digest, never raw credentials.
	Source string `json:"source,omitempty"`
}

// ScriptRun records one script invocation for a task.
type ScriptRun struct {
	TaskID    string            `json:"task_id"`
	NodeID    string            `json:"node_id"`
	BackendID string            `json:"backend_id"`
	ScriptID  string            `json:"script_id"`
	Version   string            `json:"version"`
	StartedAt time.Time         `json:"started_at"`
	Duration  time.Duration     `json:"duration"`
	Status    MeasurementStatus `json:"status"`
	Message   string            `json:"message,omitempty"`
}
