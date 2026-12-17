package model

import (
	"fmt"
	"regexp"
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

// Filter implements node filtering by substring, regex and protocol.
// Substring matching is case-insensitive; an empty include list keeps every
// node, and any exclude match always drops the node. Protocols restricts the
// node's proxy protocol when non-empty.
type Filter struct {
	Include      []string `json:"include,omitempty"`
	Exclude      []string `json:"exclude,omitempty"`
	IncludeRegex string   `json:"include_regex,omitempty"`
	ExcludeRegex string   `json:"exclude_regex,omitempty"`
	Protocols    []string `json:"protocols,omitempty"`
}

// Empty reports whether the filter would keep every node.
func (f Filter) Empty() bool {
	return len(f.Include) == 0 &&
		len(f.Exclude) == 0 &&
		strings.TrimSpace(f.IncludeRegex) == "" &&
		strings.TrimSpace(f.ExcludeRegex) == "" &&
		len(f.Protocols) == 0
}

// CompiledFilter is an immutable matcher shared by all nodes in one import.
type CompiledFilter struct {
	include, exclude     []string
	includeRE, excludeRE *regexp.Regexp
	protocols            map[string]bool
}

// Compile prepares regular expressions and normalizes filter terms once.
func (f Filter) Compile() (CompiledFilter, error) {
	var m CompiledFilter
	var err error
	if pattern := strings.TrimSpace(f.IncludeRegex); pattern != "" {
		m.includeRE, err = regexp.Compile(pattern)
		if err != nil {
			return m, fmt.Errorf("include_regex: %w", err)
		}
	}
	if pattern := strings.TrimSpace(f.ExcludeRegex); pattern != "" {
		m.excludeRE, err = regexp.Compile(pattern)
		if err != nil {
			return m, fmt.Errorf("exclude_regex: %w", err)
		}
	}
	for _, term := range f.Include {
		m.include = append(m.include, strings.ToLower(strings.TrimSpace(term)))
	}
	for _, term := range f.Exclude {
		if term = strings.ToLower(strings.TrimSpace(term)); term != "" {
			m.exclude = append(m.exclude, term)
		}
	}
	for _, protocol := range f.Protocols {
		if p := normalizeProtocolName(protocol); p != "" {
			if m.protocols == nil {
				m.protocols = make(map[string]bool)
			}
			m.protocols[p] = true
		}
	}
	return m, nil
}

func (f Filter) Validate() error {
	_, err := f.Compile()
	return err
}

func (f Filter) Match(name string) bool {
	m, err := f.Compile()
	return err == nil && m.matchName(name)
}

func (f Filter) MatchNode(name, protocol string) bool {
	m, err := f.Compile()
	return err == nil && m.MatchNode(name, protocol)
}

func (m CompiledFilter) MatchNode(name, protocol string) bool {
	return (len(m.protocols) == 0 || m.protocols[normalizeProtocolName(protocol)]) && m.matchName(name)
}

func (m CompiledFilter) matchName(name string) bool {
	if len(m.include)+len(m.exclude) > 0 {
		lower := strings.ToLower(name)
		if len(m.include) > 0 && !containsTerm(lower, m.include) {
			return false
		}
		if containsTerm(lower, m.exclude) {
			return false
		}
	}
	return (m.includeRE == nil || m.includeRE.MatchString(name)) && (m.excludeRE == nil || !m.excludeRE.MatchString(name))
}

func containsTerm(name string, terms []string) bool {
	for _, term := range terms {
		if term != "" && strings.Contains(name, term) {
			return true
		}
	}
	return false
}

func normalizeProtocolName(raw string) string {
	p := strings.ToLower(strings.TrimSpace(raw))
	switch p {
	case "shadowsocks":
		return "ss"
	case "hy2":
		return "hysteria2"
	case "hy":
		return "hysteria"
	case "wg":
		return "wireguard"
	default:
		return p
	}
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
//
// Units: Total/Done/Failed/Skipped count check items (one selected item on
// one node on one backend); NodesDone/NodesTotal count nodes, and a node is
// done once every selected item has a result on every backend.
type Progress struct {
	StartedAt  *time.Time `json:"started_at,omitempty"`
	NodesDone  int        `json:"nodes_done,omitempty"`
	NodesTotal int        `json:"nodes_total,omitempty"`
	Total      int        `json:"total"`
	Done       int        `json:"done"`
	Failed     int        `json:"failed"`
	Skipped    int        `json:"skipped"`
	// Backends is the per-backend split persisted with the task. API
	// responses move it to TaskStatus.BackendProgress.
	Backends map[string]BackendProgress `json:"backends,omitempty"`
}

// BackendProgress is the progress of one backend of a task, in the same units
// as Progress: Total/Done/Failed/Skipped count check items of this backend
// (nodes × selected items) and NodesDone counts nodes for which this backend
// has reported every selected item.
type BackendProgress struct {
	Total      int `json:"total"`
	Done       int `json:"done"`
	Failed     int `json:"failed"`
	Skipped    int `json:"skipped"`
	NodesDone  int `json:"nodes_done"`
	NodesTotal int `json:"nodes_total"`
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

// BackendMode controls how a task executes across multiple selected backends.
const (
	BackendModeParallel = "parallel"
	BackendModePipeline = "pipeline"
	BackendModeSerial   = "serial"
)

// ValidBackendMode reports whether mode is empty (default/parallel),
// "parallel", "pipeline", or "serial".
func ValidBackendMode(mode string) bool {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", BackendModeParallel, BackendModePipeline, BackendModeSerial:
		return true
	default:
		return false
	}
}

// NormalizeBackendMode normalizes a multi-backend dispatch mode to "parallel",
// "pipeline", or "serial", defaulting empty or unknown values to "parallel".
func NormalizeBackendMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case BackendModeSerial:
		return BackendModeSerial
	case BackendModePipeline:
		return BackendModePipeline
	default:
		return BackendModeParallel
	}
}

// SubscriptionUserInfo holds parsed traffic and expiration metadata from a
// subscription's Subscription-Userinfo HTTP response header. Expire is a Unix
// timestamp in seconds (0 means unknown or unlimited).
type SubscriptionUserInfo struct {
	Upload   int64 `json:"upload"`
	Download int64 `json:"download"`
	Total    int64 `json:"total"`
	Expire   int64 `json:"expire"`
}

// Used returns combined upload and download bytes, clamped at zero.
func (u SubscriptionUserInfo) Used() int64 {
	used := u.Upload + u.Download
	if used < 0 {
		return 0
	}
	return used
}

// Remaining returns remaining bytes when Total > 0, clamped at zero.
func (u SubscriptionUserInfo) Remaining() int64 {
	if u.Total <= 0 {
		return 0
	}
	rem := u.Total - u.Used()
	if rem < 0 {
		return 0
	}
	return rem
}

// TaskStatus is the lightweight status returned by the API and Telegram.
type TaskStatus struct {
	Title        string            `json:"title,omitempty"`
	BackendNames map[string]string `json:"backend_names,omitempty"`
	ReportNumber int64             `json:"report_number,omitempty"`
	Backends     []string          `json:"backends,omitempty"`
	ItemLabels   []string          `json:"item_labels,omitempty"`
	// SourceKind and SourceLabel say where the task's nodes came from
	// without revealing the input itself: SourceKind is "rule" for a task
	// submitted from a saved rule, otherwise the InputKind; SourceLabel is
	// the rule name or the uploaded file name, when known and visible to the
	// reader. Neither ever holds a subscription URL, host or token.
	SourceKind  string    `json:"source_kind,omitempty"`
	SourceLabel string    `json:"source_label,omitempty"`
	GroupID     string    `json:"group_id,omitempty"`
	ActorID     string    `json:"actor_id"`
	CreatedAt   time.Time `json:"created_at"`
	TaskID      string    `json:"task_id"`
	State       TaskState `json:"state"`
	Progress    Progress  `json:"progress"`
	// QueuePosition is the 1-based FIFO queue position while waiting for a
	// scheduler slot; QueueLength is the total number of queued tasks.
	QueuePosition int `json:"queue_position,omitempty"`
	QueueLength   int `json:"queue_length,omitempty"`
	// BackendProgress splits Progress by backend ID, in the same units.
	// Tasks aggregated before it existed have none.
	BackendProgress map[string]BackendProgress `json:"backend_progress,omitempty"`
	Failure         *Failure                   `json:"failure,omitempty"`
	UpdatedAt       time.Time                  `json:"updated_at"`
	Ephemeral       bool                       `json:"ephemeral,omitempty"`
	ExpiresAt       *time.Time                 `json:"expires_at,omitempty"`
}

// SplitBackendProgress moves the persisted per-backend split out of Progress
// into BackendProgress so the API shows it once, at the top level.
func (s *TaskStatus) SplitBackendProgress() {
	if len(s.Progress.Backends) > 0 {
		s.BackendProgress = s.Progress.Backends
	}
	s.Progress.Backends = nil
}
