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
