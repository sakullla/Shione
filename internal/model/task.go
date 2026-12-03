package model

import (
	"strings"
	"time"
)

// TaskState is the lifecycle state of a test task.
type TaskState string

const (
	TaskPending   TaskState = "pending"
	TaskRunning   TaskState = "running"
	TaskPartial   TaskState = "partial"
	TaskCompleted TaskState = "completed"
	TaskFailed    TaskState = "failed"
	TaskCanceling TaskState = "canceling"
	TaskCanceled  TaskState = "canceled"
)

// Terminal reports whether no further transitions are expected.
func (s TaskState) Terminal() bool {
	switch s {
	case TaskCompleted, TaskPartial, TaskFailed, TaskCanceled:
		return true
	}
	return false
}

// InputKind identifies the submitted input form.
type InputKind string

const (
	InputSubscriptionURL InputKind = "subscription_url"
	InputShareLinks      InputKind = "share_links"
	InputNativeYAML      InputKind = "native_yaml"
	InputBase64File      InputKind = "base64_file"
	InputClashMeta       InputKind = "clash_meta"
	InputAuto            InputKind = "auto"
)

// InputSpec is the task snapshot of the submitted input. Value normally holds
// a subscription URL or the raw text; secrets must be stored in restricted
// storage and represented by a reference when the task is shared.
type InputSpec struct {
	Kind     InputKind `json:"kind"`
	Value    string    `json:"value,omitempty"`
	FileName string    `json:"file_name,omitempty"`
}

// Filter implements the R1 name include/exclude filter. Matching is a case
// insensitive substring test. An empty include list keeps every node; any
// exclude match always drops the node.
type Filter struct {
	Include []string `json:"include,omitempty"`
	Exclude []string `json:"exclude,omitempty"`
}

// Empty reports whether the filter would keep every name.
func (f Filter) Empty() bool { return len(f.Include) == 0 && len(f.Exclude) == 0 }

// Match reports whether name passes the filter.
func (f Filter) Match(name string) bool {
	lower := strings.ToLower(name)
	if len(f.Include) > 0 {
		found := false
		for _, want := range f.Include {
			want = strings.ToLower(strings.TrimSpace(want))
			if want != "" && strings.Contains(lower, want) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	for _, deny := range f.Exclude {
		deny = strings.ToLower(strings.TrimSpace(deny))
		if deny != "" && strings.Contains(lower, deny) {
			return false
		}
	}
	return true
}

// Task is the immutable submission snapshot plus mutable lifecycle fields.
type Task struct {
	ID       string    `json:"id"`
	UserID   string    `json:"user_id"`
	Input    InputSpec `json:"input"`
	Filter   Filter    `json:"filter"`
	Items    []string  `json:"items"`
	Backends []string  `json:"backends"`
	// Selection snapshots the offered item definitions (label/unit/kind/
	// version/enabled) at submission time so later admin changes do not alter
	// an existing task's meaning.
	Selection ItemSelection `json:"selection,omitempty"`

	State    TaskState `json:"state"`
	Failure  *Failure  `json:"failure,omitempty"`
	Progress Progress  `json:"progress"`

	RecognizedNodes int `json:"recognized_nodes"`
	ValidNodes      int `json:"valid_nodes"`
	FilteredNodes   int `json:"filtered_nodes"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Progress is the aggregate node/item execution progress of one task.
type Progress struct {
	StartedAt  *time.Time `json:"started_at,omitempty"`
	NodesDone  int        `json:"nodes_done,omitempty"`
	NodesTotal int        `json:"nodes_total,omitempty"`
	Total      int        `json:"total"`
	Done       int        `json:"done"`
	Failed     int        `json:"failed"`
	Skipped    int        `json:"skipped"`
}

// Percent returns completion in the range [0,100]. A task with no work is
// reported as complete.
func (p Progress) Percent() float64 {
	if p.Total <= 0 {
		return 100
	}
	done := p.Done + p.Failed + p.Skipped
	if done >= p.Total {
		return 100
	}
	return float64(done) * 100 / float64(p.Total)
}

// TaskStatus is the lightweight status returned by the API and Telegram.
type TaskStatus struct {
	Title        string            `json:"title,omitempty"`
	BackendNames map[string]string `json:"backend_names,omitempty"`
	ReportNumber int64             `json:"report_number,omitempty"`
	Backends     []string          `json:"backends,omitempty"`
	ItemLabels   []string          `json:"item_labels,omitempty"`
	GroupID      string            `json:"group_id,omitempty"`
	ActorID      string            `json:"actor_id"`
	CreatedAt    time.Time         `json:"created_at"`
	TaskID       string            `json:"task_id"`
	State        TaskState         `json:"state"`
	Progress     Progress          `json:"progress"`
	Failure      *Failure          `json:"failure,omitempty"`
	UpdatedAt    time.Time         `json:"updated_at"`
	Ephemeral    bool              `json:"ephemeral,omitempty"`
	ExpiresAt    *time.Time        `json:"expires_at,omitempty"`
}
