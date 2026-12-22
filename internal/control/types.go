// Package control implements the TideEcho control service: SQLite
// persistence, authorization, task snapshots and dispatch, reusable rules and
// the HTTP JSON API shared by Telegram and API clients (R1, R3, R4, R5).
package control

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/tideecho/tideecho/internal/diagnostics"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/importer"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

// Params is the reusable speed/timeout parameter set stored in task and rule
// snapshots.
type Params = worker.Params

// User roles.
const (
	RoleAdmin = "admin"
	RoleUser  = "user"
)

// Actor identifies the caller after authentication. Admin is resolved from the
// persisted user record, never trusted from a request header.
type Actor struct {
	ID    string `json:"id"`
	Admin bool   `json:"admin"`
}

// User is an account and its current test authorization.
type User struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Role       string    `json:"role"`
	Authorized bool      `json:"authorized"`
	CreatedAt  time.Time `json:"created_at"`
}

// UserInput creates or updates a user. Role defaults to RoleUser.
type UserInput struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Role string `json:"role"`
}

// Backend is a registered execution location together with the deployment
// configuration used to build its executor. Targets may carry administrator
// configured endpoint URLs but never node credentials.
type Backend struct {
	model.Backend
	Targets            []engine.Target `json:"targets,omitempty"`
	BaseURL            string          `json:"base_url,omitempty"`
	MaxConcurrentNodes int             `json:"max_concurrent_nodes,omitempty"`
	// Version, Platform and Hostname are reported by a reverse-connected agent
	// when it enrolls or connects. Other kinds leave them empty.
	Version  string `json:"version,omitempty"`
	Platform string `json:"platform,omitempty"`
	Hostname string `json:"hostname,omitempty"`
	// Hidden removes the backend from every non-administrator list and makes
	// explicit selection by a non-administrator fail. Administrators still see
	// and use it. Every path that rewrites the record keeps this value.
	Hidden bool `json:"hidden,omitempty"`
	// AgentBuild is the build variant an agent reported ("lite" for the
	// standalone shione-agent; empty for an agent run by the main program).
	AgentBuild string `json:"agent_build,omitempty"`
	// ProbeLatencyMS, ProbeCheckedAt and ConsecutiveFailures record the latest
	// background or manual health probe observation for forward backends.
	ProbeLatencyMS      int        `json:"probe_latency_ms,omitempty"`
	ProbeCheckedAt      *time.Time `json:"probe_checked_at,omitempty"`
	ConsecutiveFailures int        `json:"consecutive_failures,omitempty"`
	// SpeedLimits override the instance duration defaults and limits; zero
	// fields use the instance value.
	SpeedLimits
}

// BackendInput registers or updates a backend. Kernel is reported by the
// backend; the control service records what it is told and never assumes the
// control build's kernel.
type BackendInput struct {
	ID                 string              `json:"id"`
	Name               string              `json:"name"`
	Kind               model.BackendKind   `json:"kind"`
	Address            string              `json:"address,omitempty"`
	State              model.BackendState  `json:"state,omitempty"`
	Kernel             model.KernelVersion `json:"kernel,omitempty"`
	Capacity           model.Capacity      `json:"capacity,omitempty"`
	Targets            []engine.Target     `json:"targets,omitempty"`
	BaseURL            string              `json:"base_url,omitempty"`
	Token              string              `json:"token,omitempty"`
	ClearToken         bool                `json:"clear_token,omitempty"`
	MaxConcurrentNodes int                 `json:"max_concurrent_nodes,omitempty"`
	// Hidden is nil when the request does not carry the field; the stored
	// value is then kept.
	Hidden *bool `json:"hidden,omitempty"`
	// SpeedLimits is nil when the request carries none of the four duration
	// fields; the stored values are then kept.
	*SpeedLimits
}

// backendTargetJSON is one posted backend target. It accepts both the
// snake_case keys GET /v1/admin/backends returns (TargetSpec) and the Go
// field names engine.Target encodes with, so a client can post back exactly
// what it read without losing size_bytes, item_id or http_header.
type backendTargetJSON struct {
	Purpose      string `json:"purpose"`
	URL          string `json:"url"`
	SizeBytes    int64  `json:"size_bytes"`
	SizeBytesGo  int64  `json:"SizeBytes"`
	Match        string `json:"match"`
	Service      string `json:"service"`
	ItemID       string `json:"item_id"`
	ItemIDGo     string `json:"ItemID"`
	HTTPHeader   string `json:"http_header"`
	HTTPHeaderGo string `json:"HTTPHeader"`
}

func (raw backendTargetJSON) target() (engine.Target, error) {
	t := engine.Target{
		URL: raw.URL, SizeBytes: raw.SizeBytes, Match: raw.Match, Service: raw.Service,
		ItemID: raw.ItemID, HTTPHeader: raw.HTTPHeader,
	}
	if t.SizeBytes == 0 {
		t.SizeBytes = raw.SizeBytesGo
	}
	if t.ItemID == "" {
		t.ItemID = raw.ItemIDGo
	}
	if t.HTTPHeader == "" {
		t.HTTPHeader = raw.HTTPHeaderGo
	}
	// The purpose type is unexported; decoding keeps the raw value so an
	// unsupported purpose is still reported by validateBackendTargets.
	purpose, err := json.Marshal(raw.Purpose)
	if err != nil {
		return engine.Target{}, err
	}
	if err := json.Unmarshal(purpose, &t.Purpose); err != nil {
		return engine.Target{}, err
	}
	return t, nil
}

// UnmarshalJSON decodes a backend registration, reading targets in either
// key style (see backendTargetJSON).
func (in *BackendInput) UnmarshalJSON(data []byte) error {
	type plain BackendInput
	aux := struct {
		*plain
		Targets []backendTargetJSON `json:"targets,omitempty"`
	}{plain: (*plain)(in)}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	in.Targets = nil
	if aux.Targets != nil {
		in.Targets = make([]engine.Target, 0, len(aux.Targets))
	}
	for _, raw := range aux.Targets {
		t, err := raw.target()
		if err != nil {
			return err
		}
		in.Targets = append(in.Targets, t)
	}
	return nil
}

// BackendView is the public backend state returned to users and administrators.
type BackendView struct {
	Diagnostics *diagnostics.Offer  `json:"diagnostics,omitempty"`
	ID          string              `json:"id"`
	Name        string              `json:"name"`
	Kind        model.BackendKind   `json:"kind"`
	State       model.BackendState  `json:"state"`
	Kernel      model.KernelVersion `json:"kernel"`
	LastSeen    time.Time           `json:"last_seen"`
	Failure     *model.Failure      `json:"failure,omitempty"`
	// Version and Platform are the agent-reported build and OS/arch.
	Version  string `json:"version,omitempty"`
	Platform string `json:"platform,omitempty"`
	// TargetsMissing marks an agent backend that has no detection targets
	// configured yet; it can only run items that need no target.
	TargetsMissing bool `json:"targets_missing,omitempty"`
	// Hidden is only ever true in an administrator's view: other users never
	// receive hidden backends.
	Hidden bool `json:"hidden,omitempty"`
	// AgentBuild is the agent build variant ("lite" for shione-agent).
	AgentBuild string `json:"agent_build,omitempty"`
	// LegacyAgent marks an agent backend run by the main program ("shione
	// agent run"); it should migrate to the lightweight agent.
	LegacyAgent bool `json:"legacy_agent,omitempty"`
	// ProbeLatencyMS, ProbeCheckedAt and ConsecutiveFailures expose the latest
	// health probe telemetry without leaking internal addresses or credentials.
	ProbeLatencyMS      int        `json:"probe_latency_ms,omitempty"`
	ProbeCheckedAt      *time.Time `json:"probe_checked_at,omitempty"`
	ConsecutiveFailures int        `json:"consecutive_failures,omitempty"`
}

// AdminDiagnosticSummary is a read-only metadata summary of a backend's
// persisted diagnostic policy for admin backend listings. It never exposes
// probe tokens, internal URLs, or authorized entry addresses.
type AdminDiagnosticSummary struct {
	Enabled    bool   `json:"enabled"`
	EntryCount int    `json:"entry_count"`
	Probe      string `json:"probe,omitempty"`
	Target     string `json:"target,omitempty"`
	Family     int    `json:"family,omitempty"`
	Protocol   string `json:"protocol,omitempty"`
	Port       int    `json:"port,omitempty"`
	MaxNodes   int    `json:"max_nodes,omitempty"`
}

// Script is a versioned detection script plus its restricted source. Source is
// never included in user-facing responses.
type Script struct {
	model.Script
	Source string `json:"-"`
}

// ScriptInput registers a custom detection script.
type ScriptInput struct {
	ID             string           `json:"id"`
	Name           string           `json:"name"`
	Version        string           `json:"version"`
	Description    string           `json:"description,omitempty"`
	Kind           model.ScriptKind `json:"kind,omitempty"`
	Format         string           `json:"format,omitempty"`
	ItemID         string           `json:"item_id"`
	TimeoutSeconds int              `json:"timeout_seconds,omitempty"`
	Enabled        bool             `json:"enabled"`
	Code           string           `json:"code,omitempty"`
	Source         string           `json:"source"`
}

// ScriptDetail is the administrator-only script descriptor including its source code.
type ScriptDetail struct {
	model.Script
	Code           string `json:"code"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty"`
	Builtin        bool   `json:"builtin"`
}

// ScriptUpdateInput updates fields on an existing detection script (admin only).
// Both "code" and "source" are accepted for script source updates.
type ScriptUpdateInput struct {
	Name           *string           `json:"name,omitempty"`
	Version        *string           `json:"version,omitempty"`
	Description    *string           `json:"description,omitempty"`
	Kind           *model.ScriptKind `json:"kind,omitempty"`
	Format         *string           `json:"format,omitempty"`
	ItemID         *string           `json:"item_id,omitempty"`
	TimeoutSeconds *int              `json:"timeout_seconds,omitempty"`
	Enabled        *bool             `json:"enabled,omitempty"`
	Code           *string           `json:"code,omitempty"`
	Source         *string           `json:"source,omitempty"`
}

// InputRequest is one submitted input. Value carries a subscription URL, raw
// share links, YAML or base64 text. It is stored only in restricted storage.
type InputRequest struct {
	Kind     model.InputKind `json:"kind"`
	Value    string          `json:"value"`
	FileName string          `json:"file_name,omitempty"`
}

func (in InputRequest) importerKind() importer.Kind {
	switch in.Kind {
	case model.InputSubscriptionURL:
		return importer.KindSubscriptionURL
	case model.InputShareLinks:
		return importer.KindShareLinks
	case model.InputNativeYAML:
		return importer.KindNativeYAML
	case model.InputBase64File:
		return importer.KindBase64File
	case model.InputClashMeta:
		return importer.KindClashMeta
	default:
		return importer.KindAuto
	}
}

func (in InputRequest) importerRequest() importer.Request {
	kind := in.importerKind()
	req := importer.Request{Kind: kind, FileName: in.FileName}
	if kind == importer.KindSubscriptionURL {
		req.URL = in.Value
	} else {
		req.Content = in.Value
	}
	return req
}

// PreviewRequest opens the selection screen for one input.
type PreviewRequest struct {
	DiagnosticVersions map[string]string   `json:"diagnostic_versions,omitempty"`
	DraftID            string              `json:"draft_id,omitempty"`
	Revision           int                 `json:"revision,omitempty"`
	GroupID            string              `json:"group_id,omitempty"`
	ContinuationID     string              `json:"continuation_id,omitempty"`
	PerNodeLimit       *model.PayloadBytes `json:"per_node_limit,omitempty"`
	Params             *Params             `json:"params,omitempty"`
	Input              InputRequest        `json:"input"`
	Filter             model.Filter        `json:"filter"`
	SelectedNodeIDs    []string            `json:"selected_node_ids,omitempty"`
	Items              []string            `json:"items,omitempty"`
	RequiredItems      []string            `json:"required_items,omitempty"`
	Backends           []string            `json:"backends,omitempty"`
}

// NodeInfo is the credential-free description of one imported node.
type NodeInfo struct {
	InstanceID string           `json:"instance_id"`
	Name       string           `json:"name"`
	Protocol   string           `json:"protocol"`
	Source     model.NodeSource `json:"source"`
}

// Preview is the structured result of a preview request. It reports import
// counts, filter results, offered items with their enabled state and the
// backend availability shown with the selection screen.
type Preview struct {
	DraftNumber      int64                        `json:"draft_number,omitempty"`
	BackendItems     map[string]map[string]string `json:"backend_items"`
	DraftID          string                       `json:"draft_id"`
	Revision         int                          `json:"revision"`
	GroupID          string                       `json:"group_id,omitempty"`
	Estimate         GroupLimits                  `json:"estimate"`
	Usage            UsageView                    `json:"usage"`
	Filter           model.Filter                 `json:"filter"`
	Params           Params                       `json:"params"`
	SelectedBackends []string                     `json:"selected_backends"`
	PerNodeLimit     *model.PayloadBytes          `json:"per_node_limit,omitempty"`
	Restrictions     []string                     `json:"restrictions,omitempty"`
	Input            model.InputSpec              `json:"input"`
	Recognized       int                          `json:"recognized"`
	Valid            int                          `json:"valid"`
	Filtered         int                          `json:"filtered"`
	Nodes            []NodeInfo                   `json:"nodes"`
	// Candidates are every valid node before the filter, so a client can
	// show how many nodes a filter keeps without importing again. Names are
	// masked like Nodes. The server still applies the filter at launch.
	Candidates  []NodeInfo              `json:"candidates"`
	Selection   model.ItemSelection     `json:"selection"`
	Unavailable []string                `json:"unavailable,omitempty"`
	Backends    []BackendView           `json:"backends,omitempty"`
	Failures    []model.Failure         `json:"failures,omitempty"`
	Invalid     []importer.InvalidEntry `json:"invalid,omitempty"`
	Warnings    []string                `json:"warnings,omitempty"`
	Duplicates  []string                `json:"duplicate_names,omitempty"`
	// BackendSpeed is the effective duration default and limit of each
	// backend in scope whose durations follow task parameters.
	BackendSpeed map[string]SpeedEffective `json:"backend_speed,omitempty"`
	// SubscriptionInfo holds parsed Subscription-Userinfo traffic and expiration
	// counters when the previewed subscription returned that header.
	SubscriptionInfo *model.SubscriptionUserInfo `json:"subscription_info,omitempty"`
}

// SubmitRequest creates a task. Items nil means "all currently enabled items".
type SubmitRequest struct {
	DiagnosticVersions map[string]string   `json:"diagnostic_versions,omitempty"`
	DraftID            string              `json:"draft_id,omitempty"`
	Revision           int                 `json:"revision,omitempty"`
	GroupID            string              `json:"group_id,omitempty"`
	ContinuationID     string              `json:"continuation_id,omitempty"`
	PerNodeLimit       *model.PayloadBytes `json:"per_node_limit,omitempty"`
	Input              InputRequest        `json:"input"`
	Filter             model.Filter        `json:"filter"`
	SelectedNodeIDs    []string            `json:"selected_node_ids,omitempty"`
	Items              []string            `json:"items,omitempty"`
	RequiredItems      []string            `json:"required_items,omitempty"`
	Backends           []string            `json:"backends"`
	Params             *Params             `json:"params,omitempty"`
	// RuleID is internal: rule submission records which rule produced the task.
	RuleID         string `json:"rule_id,omitempty"`
	SubscriptionID string `json:"subscription_id,omitempty"`
	ScheduleID     string `json:"-"`
	Ephemeral      bool   `json:"ephemeral,omitempty"`
	// Direct enables atomic one-step launch without a throwaway draft:
	// omitted backends auto-select default online backends, and empty nodes,
	// all-offline backends, unavailable items, capability restrictions or
	// invalid parameters fail in place with DirectLaunchDiagnostics.
	Direct bool `json:"direct,omitempty"`
}

// DirectLaunchDiagnostics carries structured in-place diagnostics when atomic
// one-step launch rejects a submission without creating a task or reserving
// quota.
type DirectLaunchDiagnostics struct {
	Failures     []model.Failure         `json:"failures,omitempty"`
	Invalid      []importer.InvalidEntry `json:"invalid,omitempty"`
	Unavailable  []string                `json:"unavailable,omitempty"`
	Restrictions []string                `json:"restrictions,omitempty"`
	Warnings     []string                `json:"warnings,omitempty"`
	Recognized   int                     `json:"recognized"`
	Valid        int                     `json:"valid"`
	Filtered     int                     `json:"filtered"`
	Backends     []BackendView           `json:"backends,omitempty"`
	Offline      []string                `json:"offline_backends,omitempty"`
}

// ConcurrencyLimitExceeded is the RequestError detail when requested node
// concurrency exceeds the backend or group policy ceiling.
type ConcurrencyLimitExceeded struct {
	BackendID      string `json:"backend_id,omitempty"`
	BackendName    string `json:"backend_name,omitempty"`
	Requested      int    `json:"requested"`
	MaxConcurrency int    `json:"max_concurrency"`
	Source         string `json:"source"`
}

// RetestRequest optionally scopes a task retest to previously failed nodes,
// a single diagnostic node, or an explicit subset of node instance IDs.
type RetestRequest struct {
	DiagnosticVersions map[string]string `json:"diagnostic_versions,omitempty"`
	// Only the in-process Telegram adapter can bind a diagnostic to a launch.
	ContinuationID string   `json:"-"`
	Diagnostic     string   `json:"diagnostic,omitempty"`
	NodeID         string   `json:"node_id,omitempty"`
	NodeIDs        []string `json:"node_ids,omitempty"`
	FailedOnly     bool     `json:"failed_only,omitempty"`
}

// RuleSubmitRequest executes a saved rule with an input and optional per-run
// overrides. It accepts either nested "input" or legacy top-level kind/value
// fields for backwards compatibility.
type RuleSubmitRequest struct {
	Input          *InputRequest       `json:"input,omitempty"`
	Kind           model.InputKind     `json:"kind,omitempty"`
	Value          string              `json:"value,omitempty"`
	FileName       string              `json:"file_name,omitempty"`
	Filter         *model.Filter       `json:"filter,omitempty"`
	Params         *Params             `json:"params,omitempty"`
	PerNodeLimit   *model.PayloadBytes `json:"per_node_limit,omitempty"`
	ContinuationID string              `json:"continuation_id,omitempty"`
	Ephemeral      bool                `json:"ephemeral,omitempty"`
	Direct         bool                `json:"direct,omitempty"`
}

// Rule is a reusable parameter set: filter, items, speed parameters and
// backends. Input is supplied when the rule is used.
type Rule struct {
	Number       int64               `json:"number,omitempty"`
	PerNodeLimit *model.PayloadBytes `json:"per_node_limit,omitempty"`
	GroupID      string              `json:"group_id,omitempty"`
	ID           string              `json:"id"`
	OwnerID      string              `json:"owner_id"`
	Name         string              `json:"name"`
	Description  string              `json:"description,omitempty"`
	IsDefault    bool                `json:"is_default,omitempty"`
	SortBy       string              `json:"sort_by,omitempty"`
	Filter       model.Filter        `json:"filter"`
	Items        []string            `json:"items,omitempty"`
	Backends     []string            `json:"backends"`
	Params       Params              `json:"params"`
	CreatedAt    time.Time           `json:"created_at"`
	UpdatedAt    time.Time           `json:"updated_at"`
}

// RuleInput saves a rule.
type RuleInput struct {
	ID           string              `json:"-"`
	PerNodeLimit *model.PayloadBytes `json:"per_node_limit,omitempty"`
	GroupID      string              `json:"group_id,omitempty"`
	Name         string              `json:"name"`
	Description  string              `json:"description,omitempty"`
	IsDefault    bool                `json:"is_default,omitempty"`
	SortBy       string              `json:"sort_by,omitempty"`
	Filter       model.Filter        `json:"filter"`
	Items        []string            `json:"items,omitempty"`
	Backends     []string            `json:"backends"`
	Params       *Params             `json:"params,omitempty"`
}

// BackendRunState is the lifecycle of one backend within a multi-backend task.
type BackendRunState string

const (
	RunPending     BackendRunState = "pending"
	RunRunning     BackendRunState = "running"
	RunCompleted   BackendRunState = "completed"
	RunPartial     BackendRunState = "partial"
	RunFailed      BackendRunState = "failed"
	RunOffline     BackendRunState = "offline"
	RunReconciling BackendRunState = "reconciling"
)

// BackendRun is the per-backend summary of a task. It makes an offline backend
// visible without discarding other backends' measurements.
type BackendRun struct {
	BackendID string          `json:"backend_id"`
	State     BackendRunState `json:"state"`
	Attempt   int             `json:"attempt"`
	Failure   *model.Failure  `json:"failure,omitempty"`
	UpdatedAt time.Time       `json:"updated_at"`
	// Notices are stable execution notice codes for this backend, such as
	// NoticeSubscriptionDNSUnsupported.
	Notices []string `json:"notices,omitempty"`
}

// TaskResult is the structured API result. It embeds model.ResultSet (the
// record shared with the report renderer) and adds per-backend states and the
// script audit trail. Credentials are never part of this value.
type TaskResult struct {
	DiagnosticParams *Params           `json:"diagnostic_params,omitempty"`
	StartedAt        *time.Time        `json:"started_at,omitempty"`
	NodeKeys         map[string]string `json:"node_keys,omitempty"`
	ActorID          string            `json:"actor_id"`
	CreatedAt        time.Time         `json:"created_at"`
	GroupID          string            `json:"group_id,omitempty"`
	Ephemeral        bool              `json:"ephemeral,omitempty"`
	ExpiresAt        *time.Time        `json:"expires_at,omitempty"`
	CanExportNodes   bool              `json:"can_export_nodes,omitempty"`
	SortBy           string            `json:"sort_by,omitempty"`
	SubscriptionID   string            `json:"subscription_id,omitempty"`
	ScheduleID       string            `json:"schedule_id,omitempty"`
	model.ResultSet
	BackendRuns []BackendRun      `json:"backend_runs,omitempty"`
	ScriptRuns  []model.ScriptRun `json:"script_runs,omitempty"`
	// BackendSpeed is the speed duration frozen for each backend at
	// confirmation. Tasks created before duration limits have none.
	BackendSpeed map[string]FrozenSpeed `json:"backend_speed,omitempty"`
}

// Receipt is a backend result delivery. The same receipt may be delivered more
// than once; (TaskID, BackendID, Attempt) identifies it.
type Receipt struct {
	Usage        model.PayloadBytes  `json:"usage"`
	Sequence     int64               `json:"sequence,omitempty"`
	TaskID       string              `json:"task_id"`
	BackendID    string              `json:"backend_id"`
	Attempt      int                 `json:"attempt"`
	Measurements []model.Measurement `json:"measurements,omitempty"`
	ScriptRuns   []model.ScriptRun   `json:"script_runs,omitempty"`
	Failure      *model.Failure      `json:"failure,omitempty"`
	// Final marks the end of that backend's attempt. Control then updates the
	// backend run state and aggregates the task.
	Final bool `json:"final"`
}

// Error codes exposed by the API.
const (
	CodeBGPUnavailable = "bgp_unavailable"
	CodeUnauthorized   = "unauthorized"
	CodeForbidden      = "forbidden"
	CodeNotFound       = "not_found"
	CodeInvalid        = "invalid_request"
	CodeConflict       = "conflict"
	CodeItemDisabled   = "item_not_available"
	CodeBackendOffline = "backend_offline"
	// CodeQuotaExceeded (HTTP 409) carries QuotaExceeded details naming the
	// space, backend total or space-by-backend limit and the resource.
	CodeQuotaExceeded = "quota_exceeded"

	// Agent enrollment and connection outcomes. They are distinct so the agent
	// and the operator can tell why a code or credential was refused.
	CodeEnrollmentUnknown = "enrollment_unknown"
	CodeEnrollmentUsed    = "enrollment_used"
	CodeEnrollmentExpired = "enrollment_expired"
	CodeEnrollmentRevoked = "enrollment_revoked"
	CodeCredentialRevoked = "credential_revoked"
	CodeRateLimited       = "rate_limited"
)

// RequestError is a stable, redaction-safe API error.
type RequestError struct {
	Code    string
	Message string
	Err     error
	Details any
}

func (e *RequestError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	return e.Code
}

func (e *RequestError) Unwrap() error { return e.Err }

func requestError(code, format string, args ...any) *RequestError {
	return &RequestError{Code: code, Message: fmt.Sprintf(format, args...)}
}

// IsCode reports whether err carries code.
func IsCode(err error, code string) bool {
	var re *RequestError
	return errors.As(err, &re) && re.Code == code
}
