package model

// FailureOwner attributes a failure to the layer that produced it. Reports
// keep the owner so users can tell "the node is unreachable" apart from
// "the test target restricted access" or "the backend is offline".
type FailureOwner string

const (
	OwnerNone    FailureOwner = ""
	OwnerInput   FailureOwner = "input"
	OwnerNode    FailureOwner = "node"
	OwnerKernel  FailureOwner = "kernel"
	OwnerBackend FailureOwner = "backend"
	OwnerService FailureOwner = "service"
	OwnerTarget  FailureOwner = "target"
	OwnerScript  FailureOwner = "script"
	OwnerTask    FailureOwner = "task"
)

// Failure is a structured, redaction-safe failure record. Code is stable and
// machine readable; Message is meant for display and must not contain
// credentials.
type Failure struct {
	Code      string       `json:"code"`
	Message   string       `json:"message"`
	Owner     FailureOwner `json:"owner,omitempty"`
	TaskID    string       `json:"task_id,omitempty"`
	NodeID    string       `json:"node_id,omitempty"`
	BackendID string       `json:"backend_id,omitempty"`
	ItemID    string       `json:"item_id,omitempty"`
	ScriptID  string       `json:"script_id,omitempty"`
	Retryable bool         `json:"retryable,omitempty"`
}

func (f Failure) Error() string { return f.Message }
