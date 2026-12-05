package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/net/http2"

	"github.com/tideecho/tideecho/internal/buildinfo"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/importer"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

// ExitRevoked is the process exit status for a refused enrollment code or a
// revoked credential. systemd units use RestartPreventExitStatus=78 so the
// service is not restarted in a loop.
const ExitRevoked = 78

// Header names shared with the control service.
const (
	backendHeader = "X-Shione-Backend"
	versionHeader = "X-Shione-Version"
)

// ErrRevoked means the control service refused the stored credential. The
// credential has been cleared from agent.json.
var ErrRevoked = errors.New("agent credential was revoked by the control service")

// RejectedError is a refused enrollment. Code is the stable reason, for
// example enrollment_used or enrollment_expired; it never holds the secret.
type RejectedError struct {
	Status  int
	Code    string
	Message string
}

func (e *RejectedError) Error() string {
	msg := e.Message
	if msg == "" {
		msg = http.StatusText(e.Status)
	}
	if e.Code != "" {
		return fmt.Sprintf("enrollment refused (%s): %s", e.Code, msg)
	}
	return "enrollment refused: " + msg
}

// Options configures Enroll and Run.
type Options struct {
	// DataDir holds agent.json and the worker journal (worker-state).
	DataDir string
	// Server is the control service base URL (http or https).
	Server string
	// Code is a one-time enrollment code. It is ignored once enrolled.
	Code string
	// Log receives human-readable progress. It never receives the code or the
	// credential. Defaults to os.Stderr.
	Log io.Writer
	// HTTPClient performs enrollment and the WebSocket dial.
	HTTPClient *http.Client
	// WorkerHandler serves the worker protocol for the executor, normally
	// integration.NewWorkerServer(exec, "").
	WorkerHandler func(worker.Executor) http.Handler
	// Paths overrides the real kernel path factory (tests).
	Paths worker.PathFactory
	// Hostname defaults to os.Hostname.
	Hostname string
	// MinBackoff, MaxBackoff and StableAfter shape reconnection: the delay
	// starts at MinBackoff (1s), doubles up to MaxBackoff (60s) with ±20%
	// jitter, and resets after a connection that lasted StableAfter (60s).
	MinBackoff  time.Duration
	MaxBackoff  time.Duration
	StableAfter time.Duration
	// OnConnect is called after each tunnel opens (tests).
	OnConnect func()
}

func (o *Options) defaults() {
	if o.Log == nil {
		o.Log = os.Stderr
	}
	if o.HTTPClient == nil {
		o.HTTPClient = &http.Client{}
	}
	if o.MinBackoff <= 0 {
		o.MinBackoff = time.Second
	}
	if o.MaxBackoff <= 0 {
		o.MaxBackoff = time.Minute
	}
	if o.MaxBackoff < o.MinBackoff {
		o.MaxBackoff = o.MinBackoff
	}
	if o.StableAfter <= 0 {
		o.StableAfter = time.Minute
	}
	if o.Hostname == "" {
		o.Hostname, _ = os.Hostname()
	}
	o.Server = strings.TrimSpace(o.Server)
	o.Code = strings.TrimSpace(o.Code)
}

func (o *Options) logf(format string, args ...any) {
	line := importer.Redact(fmt.Sprintf(format, args...))
	fmt.Fprintf(o.Log, "%s shione agent: %s\n", time.Now().Format(time.RFC3339), line)
}

// NormalizeServer validates a control service URL and strips a trailing slash.
func NormalizeServer(raw string) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("control service address must be an absolute http:// or https:// URL")
	}
	return raw, nil
}

// Enroll redeems opts.Code and stores the credential in agent.json. An agent
// that is already enrolled keeps its identity and the code is not used.
func Enroll(ctx context.Context, opts Options) (State, error) {
	opts.defaults()
	if err := prepareDataDir(opts.DataDir); err != nil {
		return State{}, err
	}
	st, _, err := LoadState(opts.DataDir)
	if err != nil {
		return State{}, err
	}
	if st.Enrolled() {
		opts.logf("already enrolled as backend %s; the enrollment code was not used", st.BackendID)
		return st, nil
	}
	return enroll(ctx, &opts, st)
}

func isPermanentEnrollmentRejection(status int, code string) bool {
	switch code {
	case "enrollment_unknown", "enrollment_used", "enrollment_expired", "enrollment_revoked":
		return true
	}
	return status == http.StatusUnauthorized || status == http.StatusConflict || status == http.StatusGone
}

func enroll(ctx context.Context, opts *Options, st State) (State, error) {
	server, err := NormalizeServer(opts.Server)
	if err != nil {
		return State{}, err
	}
	if opts.Code == "" {
		return State{}, errors.New("an enrollment code is required")
	}
	body, _ := json.Marshal(map[string]string{
		"hostname": opts.Hostname,
		"version":  buildinfo.Version,
		"platform": runtime.GOOS + "/" + runtime.GOARCH,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server+"/v1/agent/enroll", bytes.NewReader(body))
	if err != nil {
		return State{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Enrollment "+opts.Code)
	client := *opts.HTTPClient
	if client.Timeout == 0 {
		client.Timeout = 30 * time.Second
	}
	resp, err := client.Do(req)
	if err != nil {
		return State{}, fmt.Errorf("cannot reach control service: %s", importer.Redact(err.Error()))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		var payload struct {
			Error string `json:"error"`
			Code  string `json:"code"`
		}
		_ = json.Unmarshal(raw, &payload)
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
			msg := importer.Redact(payload.Error)
			if msg == "" {
				msg = http.StatusText(resp.StatusCode)
			}
			return State{}, fmt.Errorf("control service temporarily refused enrollment (%d): %s", resp.StatusCode, msg)
		}
		rejected := &RejectedError{Status: resp.StatusCode, Code: payload.Code, Message: importer.Redact(payload.Error)}
		if isPermanentEnrollmentRejection(resp.StatusCode, payload.Code) {
			st.RejectedCodeHash = hashEnrollmentCode(opts.Code)
			st.Revoked = rejected.Error()
			if saveErr := SaveState(opts.DataDir, st); saveErr != nil {
				opts.logf("cannot persist rejected enrollment code hash: %v", saveErr)
			}
		}
		return State{}, rejected
	}
	var result struct {
		BackendID  string `json:"backend_id"`
		Credential string `json:"credential"`
	}
	if err := json.Unmarshal(raw, &result); err != nil || result.BackendID == "" || result.Credential == "" {
		return State{}, errors.New("control service returned an invalid enrollment response")
	}
	st = State{Server: server, BackendID: result.BackendID, Credential: result.Credential,
		Targets: st.Targets, CustomProbes: st.CustomProbes, MaxConcurrentNodes: st.MaxConcurrentNodes}
	if err := SaveState(opts.DataDir, st); err != nil {
		return State{}, err
	}
	opts.logf("enrolled as backend %s with %s", st.BackendID, server)
	return st, nil
}

// runner is one running agent.
type runner struct {
	opts *Options
	exec *worker.LocalExecutor

	mu    sync.Mutex
	state State
}

// Run enrolls when needed, then keeps a tunnel to the control service until
// ctx ends. It returns nil on cancellation, ErrRevoked after the credential
// was refused (and cleared), a *RejectedError when the given code was
// refused, or another error when it cannot start.
//
// Without a credential and without a code it logs the reason and idles until
// ctx ends instead of exiting, so a container restart policy does not loop.
func Run(ctx context.Context, opts Options) error {
	opts.defaults()
	if opts.WorkerHandler == nil {
		return errors.New("agent: worker handler is required")
	}
	if err := prepareDataDir(opts.DataDir); err != nil {
		return err
	}
	st, _, err := LoadState(opts.DataDir)
	if err != nil {
		return err
	}
	if !st.Enrolled() {
		if opts.Code == "" || opts.Server == "" {
			reason := "this agent is not enrolled"
			if st.Revoked != "" {
				reason = st.Revoked
			}
			opts.logf("%s; set SHIONE_AGENT_SERVER and a fresh SHIONE_AGENT_CODE (or run the join command from the control service) to enroll. Idle until stopped.", reason)
			<-ctx.Done()
			return nil
		}
		if st.isRejectedCode(opts.Code) {
			reason := "the configured enrollment code was already rejected or revoked"
			if st.Revoked != "" {
				reason = st.Revoked
			}
			opts.logf("%s; generate a new enrollment code in the control service and update SHIONE_AGENT_CODE to enroll. Idle until stopped.", reason)
			<-ctx.Done()
			return nil
		}
		if st, err = enroll(ctx, &opts, st); err != nil {
			return err
		}
	} else if opts.Code != "" {
		opts.logf("already enrolled as backend %s; the enrollment code was not used", st.BackendID)
	}
	exec := worker.NewLocalExecutor(worker.LocalOptions{
		StateDir:           filepath.Join(opts.DataDir, "worker-state"),
		BackendID:          st.BackendID,
		Targets:            st.Targets,
		CustomProbes:       st.CustomProbes,
		MaxConcurrentNodes: st.MaxConcurrentNodes,
		Paths:              opts.Paths,
	})
	defer exec.Close()
	if _, err := exec.Capabilities(ctx); err != nil {
		return fmt.Errorf("open worker journal: %w", err)
	}
	r := &runner{opts: &opts, exec: exec, state: st}
	return r.loop(ctx)
}

func (r *runner) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /agent/config", r.applyConfig)
	mux.Handle("/", r.opts.WorkerHandler(r.exec))
	return mux
}

// applyConfig receives targets and concurrency pushed by the control service.
// Running attempts keep their snapshot; the file keeps them across restarts.
func (r *runner) applyConfig(w http.ResponseWriter, req *http.Request) {
	var cfg worker.AgentConfig
	if err := json.NewDecoder(io.LimitReader(req.Body, 4<<20)).Decode(&cfg); err != nil {
		http.Error(w, `{"error":"invalid configuration"}`, http.StatusBadRequest)
		return
	}
	if problems := engine.ValidateTargets(cfg.Targets); len(problems) > 0 {
		r.opts.logf("rejected pushed targets: %v", problems[0])
		http.Error(w, `{"error":"invalid targets"}`, http.StatusBadRequest)
		return
	}
	if err := model.ValidateCustomProbes(cfg.CustomProbes); err != nil {
		r.opts.logf("rejected pushed custom probes: %v", err)
		http.Error(w, `{"error":"invalid custom probes"}`, http.StatusBadRequest)
		return
	}
	// The executor and agent.json change together so concurrent pushes cannot
	// leave them disagreeing.
	r.mu.Lock()
	r.exec.SetConfig(cfg.Targets, cfg.CustomProbes, cfg.MaxConcurrentNodes)
	r.state.Targets = cfg.Targets
	r.state.CustomProbes = model.CloneCustomProbes(cfg.CustomProbes)
	if cfg.MaxConcurrentNodes > 0 {
		r.state.MaxConcurrentNodes = cfg.MaxConcurrentNodes
	}
	err := SaveState(r.opts.DataDir, r.state)
	r.mu.Unlock()
	if err != nil {
		// The executor already runs with the new targets, but they would be
		// lost on restart: report a server error so the control service
		// pushes again instead of counting this as delivered.
		r.opts.logf("cannot persist pushed configuration: %v", err)
		http.Error(w, `{"error":"cannot persist configuration"}`, http.StatusInternalServerError)
		return
	}
	if len(cfg.Targets) == 0 && len(cfg.CustomProbes) == 0 {
		r.opts.logf("control service has no detection targets or custom probes configured for this backend")
	} else {
		r.opts.logf("applied %d detection targets and %d custom probes from the control service", len(cfg.Targets), len(cfg.CustomProbes))
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"applied":true}`))
}

func (r *runner) loop(ctx context.Context) error {
	handler := r.handler()
	backoff := r.opts.MinBackoff
	for {
		started := time.Now()
		err := r.session(ctx, handler)
		if ctx.Err() != nil {
			return nil
		}
		if errors.Is(err, ErrRevoked) {
			r.mu.Lock()
			r.state.Credential = ""
			r.state.Revoked = "the control service revoked backend " + r.state.BackendID + " (it was deleted)"
			if h := hashEnrollmentCode(r.opts.Code); h != "" {
				r.state.RejectedCodeHash = h
			}
			saveErr := SaveState(r.opts.DataDir, r.state)
			r.mu.Unlock()
			if saveErr != nil {
				r.opts.logf("cannot clear the revoked credential: %v", saveErr)
			}
			r.opts.logf("the control service refused this agent's credential; the backend was deleted. Generate a new join command in the control service and run it again.")
			return ErrRevoked
		}
		if time.Since(started) >= r.opts.StableAfter {
			backoff = r.opts.MinBackoff
		}
		wait := jitter(backoff)
		r.opts.logf("connection to the control service ended (%v); reconnecting in %s", err, wait.Round(time.Millisecond))
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
		backoff = min(backoff*2, r.opts.MaxBackoff)
	}
}

// jitter spreads reconnects by ±20%.
func jitter(d time.Duration) time.Duration {
	return time.Duration(float64(d) * (0.8 + 0.4*rand.Float64()))
}

func (r *runner) session(ctx context.Context, handler http.Handler) error {
	r.mu.Lock()
	st := r.state
	r.mu.Unlock()
	header := http.Header{}
	header.Set("Authorization", "Bearer "+st.Credential)
	header.Set(backendHeader, st.BackendID)
	header.Set(versionHeader, buildinfo.Version)
	ws, resp, err := websocket.Dial(ctx, st.Server+"/v1/agent/connect", &websocket.DialOptions{
		HTTPClient: r.opts.HTTPClient,
		HTTPHeader: header,
	})
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusUnauthorized {
			var payload struct {
				Code string `json:"code"`
			}
			if resp.Body != nil {
				_ = json.NewDecoder(io.LimitReader(resp.Body, 1024)).Decode(&payload)
			}
			if payload.Code == "credential_revoked" {
				return ErrRevoked
			}
		}
		return fmt.Errorf("connect: %s", importer.Redact(err.Error()))
	}
	connCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	conn := websocket.NetConn(connCtx, ws, websocket.MessageBinary)
	defer conn.Close()
	r.opts.logf("connected to %s as backend %s", st.Server, st.BackendID)
	if r.opts.OnConnect != nil {
		r.opts.OnConnect()
	}
	// The control service pings every 15s; a silent link is probed and closed.
	server := &http2.Server{ReadIdleTimeout: 45 * time.Second, PingTimeout: 15 * time.Second}
	server.ServeConn(conn, &http2.ServeConnOpts{Context: connCtx, Handler: handler})
	return errors.New("tunnel closed")
}
