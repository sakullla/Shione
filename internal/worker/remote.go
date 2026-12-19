package worker

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/diagnostics"
	"github.com/tideecho/tideecho/internal/importer"
)

// RemoteOptions configures an HTTP remote backend.
type RemoteOptions struct {
	BackendID string
	// Endpoint is the base URL of the remote worker, for example
	// "https://worker.example:8443". Paths /run and /status are appended.
	Endpoint string
	Token    string
	Client   *http.Client
	Timeout  time.Duration
}

// RemoteExecutor calls a remote TideEcho worker over HTTP. The wire format is
// the same ExecRequest/ExecResult used locally; node credentials are carried
// only in the request body to the configured backend.
type RemoteExecutor struct {
	opts RemoteOptions
}

// NewRemoteExecutor returns a remote executor.
func NewRemoteExecutor(opts RemoteOptions) *RemoteExecutor {
	opts.Endpoint = strings.TrimRight(strings.TrimSpace(opts.Endpoint), "/")
	if opts.Timeout <= 0 {
		opts.Timeout = 10 * time.Minute
	}
	if opts.Client == nil {
		opts.Client = &http.Client{Timeout: opts.Timeout}
	}
	return &RemoteExecutor{opts: opts}
}

var _ ManagedExecutor = (*RemoteExecutor)(nil)
var _ ProbeExecutor = (*RemoteExecutor)(nil)

func (r *RemoteExecutor) RunProbe(ctx context.Context, req diagnostics.ProbeRequest) (diagnostics.Segment, error) {
	var seg diagnostics.Segment
	if err := r.do(ctx, http.MethodPost, "/probe", req, &seg); err != nil {
		return diagnostics.Segment{}, err
	}
	return seg, nil
}

func (r *RemoteExecutor) BindJournal(id string) (ManagedExecutor, error) {
	raw, err := hex.DecodeString(id)
	if err != nil || len(raw) != 16 {
		return nil, errors.New("invalid worker journal identity")
	}
	opts := r.opts
	opts.Endpoint += "/journals/" + id
	return NewRemoteExecutor(opts), nil
}

func (r *RemoteExecutor) Capabilities(ctx context.Context) (Capabilities, error) {
	var caps Capabilities
	err := r.do(ctx, http.MethodGet, "/capabilities", nil, &caps)
	var response *remoteHTTPError
	if errors.As(err, &response) && (response.code == http.StatusNotFound || response.code == http.StatusMethodNotAllowed) {
		return Capabilities{}, nil
	}
	return caps, err
}

func (r *RemoteExecutor) Start(ctx context.Context, req ExecRequest) (ExecStatus, error) {
	if req.BackendID == "" {
		req.BackendID = r.opts.BackendID
	}
	var status ExecStatus
	err := r.do(ctx, http.MethodPost, "/start", req, &status)
	return status, err
}

func (r *RemoteExecutor) Cancel(ctx context.Context, taskID, backendID string, attempt int) (ExecStatus, error) {
	var status ExecStatus
	err := r.do(ctx, http.MethodPost, "/cancel?"+r.attemptQuery(taskID, backendID, attempt), nil, &status)
	return status, err
}

func (r *RemoteExecutor) attemptQuery(taskID, backendID string, attempt int) string {
	if backendID == "" {
		backendID = r.opts.BackendID
	}
	query := url.Values{}
	query.Set("task_id", taskID)
	query.Set("backend_id", backendID)
	query.Set("attempt", fmt.Sprint(attempt))
	return query.Encode()
}

type remoteHTTPError struct {
	code   int
	detail string
}

func (e *remoteHTTPError) Error() string {
	return fmt.Sprintf("remote backend returned HTTP %d: %s", e.code, e.detail)
}

// Run implements Executor.
func (r *RemoteExecutor) Run(ctx context.Context, req ExecRequest) (ExecResult, error) {
	req = req.withCallerDeadline(ctx)
	if req.BackendID == "" {
		req.BackendID = r.opts.BackendID
	}
	if r.opts.Endpoint == "" {
		return ExecResult{TaskID: req.TaskID, BackendID: req.BackendID, Attempt: req.Attempt},
			errors.New("remote backend has no endpoint")
	}
	var result ExecResult
	if err := r.do(ctx, http.MethodPost, "/run", req, &result); err != nil {
		return ExecResult{TaskID: req.TaskID, BackendID: req.BackendID, Attempt: req.Attempt}, err
	}
	if result.TaskID == "" {
		result.TaskID = req.TaskID
	}
	if result.BackendID == "" {
		result.BackendID = req.BackendID
	}
	if result.Attempt == 0 {
		result.Attempt = req.Attempt
	}
	return result, nil
}

// Status implements Executor.
func (r *RemoteExecutor) Status(ctx context.Context, taskID, backendID string, attempt int) (ExecStatus, error) {
	if r.opts.Endpoint == "" {
		return ExecStatus{State: ExecUnknown, UpdatedAt: time.Now()}, errors.New("remote backend has no endpoint")
	}
	var status ExecStatus
	if err := r.do(ctx, http.MethodGet, "/status?"+r.attemptQuery(taskID, backendID, attempt), nil, &status); err != nil {
		return ExecStatus{State: ExecUnknown, UpdatedAt: time.Now()}, err
	}
	if status.State == "" {
		status.State = ExecUnknown
	}
	return status, nil
}

func (r *RemoteExecutor) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("encode remote request: %w", err)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, r.opts.Endpoint+path, body)
	if err != nil {
		return fmt.Errorf("build remote request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if r.opts.Token != "" {
		req.Header.Set("Authorization", "Bearer "+r.opts.Token)
	}
	resp, err := r.opts.Client.Do(req)
	if err != nil {
		return fmt.Errorf("remote backend request failed: %w", err)
	}
	defer resp.Body.Close()
	limited := io.LimitReader(resp.Body, 64<<20)
	raw, err := io.ReadAll(limited)
	if err != nil {
		return fmt.Errorf("read remote response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &remoteHTTPError{resp.StatusCode, importer.Redact(clip(string(raw), 512))}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("decode remote response: %w", err)
	}
	return nil
}

func clip(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}
