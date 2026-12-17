package compat

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/tideecho/tideecho/internal/model"
)

const (
	// maxMessageBytes bounds one request; proxy payloads are large but not
	// multi-megabyte in practice.
	maxMessageBytes = 32 << 20

	errInvalidPath    = "invalid websocket path"
	errInvalidToken   = "cannot verify the request, please check your token"
	errUploadDisabled = "upload speedtest is disabled on backend"
)

// Config configures one forward WSS MiaoSpeed listener.
type Config struct {
	// Token is the shared secret configured in the original client.
	Token string
	// BuildToken defaults to DefaultBuildToken, the published client default.
	BuildToken string
	// Path is the WebSocket path. Empty means "/".
	Path string
	// UploadEnabled advertises and executes upload speed matrices. R6 requires
	// the original upload capability to be explicitly enabled.
	UploadEnabled bool
	// MaxConcurrentNodes bounds how many nodes execute concurrently per task.
	// Values <= 0 default to 1 (sequential).
	MaxConcurrentNodes int
	// Version is reported in the MiaoSpeedVersion response field.
	Version string
	// BackendID is the deployment identity stamped on dispatched tasks so
	// failure outcomes carry the same backend identity as successful engine
	// measurements.
	BackendID string
	// Executor runs one node. Required.
	Executor Executor
	// IDGenerator and Now are injectable for deterministic tests.
	IDGenerator func() string
	Now         func() time.Time
}

// Server is an http.Handler speaking the forward MiaoSpeed WSS protocol.
type Server struct {
	cfg Config
}

// NewServer validates the configuration and returns a listener.
func NewServer(cfg Config) (*Server, error) {
	if strings.TrimSpace(cfg.Token) == "" {
		return nil, fmt.Errorf("compat: a shared token is required")
	}
	if cfg.Executor == nil {
		return nil, fmt.Errorf("compat: an executor is required")
	}
	if strings.TrimSpace(cfg.BuildToken) == "" {
		cfg.BuildToken = DefaultBuildToken
	}
	cfg.Path = strings.TrimSpace(cfg.Path)
	if cfg.Path == "" {
		cfg.Path = "/"
	}
	if !strings.HasPrefix(cfg.Path, "/") {
		cfg.Path = "/" + cfg.Path
	}
	if cfg.Version == "" {
		cfg.Version = ReferenceMiaoSpeedVersion + "-tideecho.compat"
	}
	if cfg.IDGenerator == nil {
		cfg.IDGenerator = newTaskID
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.MaxConcurrentNodes <= 0 {
		cfg.MaxConcurrentNodes = 1
	}
	return &Server{cfg: cfg}, nil
}

// Handler returns the server as an http.Handler.
func (s *Server) Handler() http.Handler { return s }

func newTaskID() string {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return fmt.Sprintf("task-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(raw[:])
}

// ServeHTTP upgrades a WebSocket connection, authenticates every message and
// executes valid requests against the configured executor.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !isWebSocketUpgrade(r) {
		s.serveHealth(w, r)
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		// Native clients do not send an Origin header; the shared token is the
		// authentication boundary.
		InsecureSkipVerify: true,
	})
	if err != nil {
		return
	}
	conn.SetReadLimit(maxMessageBytes)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer conn.CloseNow()

	sess := &session{conn: conn, now: s.cfg.Now}
	if r.URL.Path != s.cfg.Path {
		sess.writeError("", errInvalidPath)
		_ = conn.Close(websocket.StatusPolicyViolation, "invalid path")
		return
	}
	for {
		messageType, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		if messageType != websocket.MessageText {
			continue
		}
		var req Request
		if err := json.Unmarshal(data, &req); err != nil {
			sess.writeError("", "invalid request")
			_ = conn.Close(websocket.StatusPolicyViolation, "invalid request")
			return
		}
		if !verifyChallenge(req, s.cfg.Token, s.cfg.BuildToken) {
			sess.writeError("", errInvalidToken)
			_ = conn.Close(websocket.StatusPolicyViolation, "unauthorized")
			return
		}
		// The reference clears the challenge after verification and before
		// echoing the request back in the terminal message.
		req.Challenge = ""
		if uploadRequested(req.Options.Matrices) && !s.cfg.UploadEnabled {
			sess.writeError("", errUploadDisabled)
			_ = conn.Close(websocket.StatusPolicyViolation, "upload disabled")
			return
		}
		taskID := s.cfg.IDGenerator()
		go s.runTask(ctx, sess, taskID, req)
	}
}

func (s *Server) serveHealth(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != s.cfg.Path {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status":   "ok",
		"protocol": "miaospeed-forward-wss",
		"version":  s.cfg.Version,
		"upload":   s.cfg.UploadEnabled,
	})
}

// session serialises writes from the read loop and concurrent node tasks.
type session struct {
	conn *websocket.Conn
	mu   sync.Mutex
	now  func() time.Time
}

func (sess *session) write(value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return sess.conn.Write(ctx, websocket.MessageText, data)
}

func (sess *session) writeError(id, message string) {
	_ = sess.write(Response{ID: id, Error: message})
}

// writeNodeProgress decrements remaining and writes the Progress frame
// atomically under sess.mu so concurrent workers always emit strictly monotonic
// Queuing counts in wire order.
func (sess *session) writeNodeProgress(taskID, version string, index int, slot EntrySlot, remaining *int) error {
	sess.mu.Lock()
	defer sess.mu.Unlock()
	*remaining--
	rem := max(*remaining, 0)
	data, err := json.Marshal(Response{
		ID:               taskID,
		MiaoSpeedVersion: version,
		Progress:         &Progress{Index: index, Record: slot, Queuing: rem},
	})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return sess.conn.Write(ctx, websocket.MessageText, data)
}

// taskRunnerConfig holds the execution parameters shared between the forward
// Server and the outbound ReverseClient.
type taskRunnerConfig struct {
	UploadEnabled      bool
	MaxConcurrentNodes int
	Version            string
	BackendID          string
	Executor           Executor
	Now                func() time.Time
}

func (s *Server) runnerConfig() taskRunnerConfig {
	return taskRunnerConfig{
		UploadEnabled:      s.cfg.UploadEnabled,
		MaxConcurrentNodes: s.cfg.MaxConcurrentNodes,
		Version:            s.cfg.Version,
		BackendID:          s.cfg.BackendID,
		Executor:           s.cfg.Executor,
		Now:                s.cfg.Now,
	}
}

// runTask executes one authenticated request. Nodes run concurrently up to
// MaxConcurrentNodes; each finished node produces one progress message and the
// terminal result preserves the original request node order.
func (s *Server) runTask(ctx context.Context, sess *session, taskID string, req Request) {
	runCompatTask(ctx, s.runnerConfig(), sess, taskID, req)
}

func runCompatTask(ctx context.Context, cfg taskRunnerConfig, sess *session, taskID string, req Request) {
	defer func() {
		if recovered := recover(); recovered != nil {
			sess.writeError(taskID, "internal server error")
		}
	}()
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	task := prepareTask(req, cfg.UploadEnabled)
	task.TaskID = taskID
	task.BackendID = cfg.BackendID
	if req.Configs.ApiVersion >= 2 {
		if err := sess.write(Response{
			ID: taskID, MiaoSpeedVersion: cfg.Version,
			Progress: &Progress{Index: 0, Queuing: len(task.Nodes)},
		}); err != nil {
			return
		}
	}
	n := len(task.Nodes)
	results := make([]EntrySlot, n)
	if n > 0 {
		concurrency := cfg.MaxConcurrentNodes
		if concurrency <= 0 {
			concurrency = 1
		}
		if concurrency > n {
			concurrency = n
		}
		taskCtx, cancelTask := context.WithCancel(ctx)
		defer cancelTask()

		remaining := n

		jobs := make(chan preparedNode, n)
		for _, node := range task.Nodes {
			jobs <- node
		}
		close(jobs)

		var wg sync.WaitGroup
		for range concurrency {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for node := range jobs {
					if taskCtx.Err() != nil {
						return
					}
					started := nowFn()
					var outcome NodeResult
					if node.Failure != nil {
						outcome = failureOutcome(task, node)
					} else {
						outcome = safeRunNode(taskCtx, cfg.Executor, TaskNode{
							TaskID: taskID, BackendID: cfg.BackendID, NodeID: node.NodeID, Node: node.Proxy,
							Selection: task.Selection, Scripts: task.Scripts, Params: task.Params,
							Resolver: task.Resolver, ResolverErr: task.ResolverErr,
							Upload: task.Upload,
						})
					}
					slot := buildEntrySlot(task, node, outcome)
					slot.InvokeDuration = nowFn().Sub(started).Milliseconds()
					results[node.Index] = slot
					if err := sess.writeNodeProgress(taskID, cfg.Version, node.Index, slot, &remaining); err != nil {
						cancelTask()
						return
					}
				}
			}()
		}
		wg.Wait()
		if taskCtx.Err() != nil {
			return
		}
	}
	_ = sess.write(Response{
		ID: taskID, MiaoSpeedVersion: cfg.Version,
		Result: &TaskResult{Request: req, Results: results},
	})
}

// safeRunNode isolates a detector or executor panic to one node.
func safeRunNode(ctx context.Context, executor Executor, task TaskNode) (out NodeResult) {
	defer func() {
		if recovered := recover(); recovered != nil {
			out = failedNodeResult(task, model.OwnerBackend, fmt.Sprintf("compat executor panic: %v", recovered))
		}
	}()
	return executor.RunNode(ctx, task)
}

func isWebSocketUpgrade(r *http.Request) bool {
	return strings.EqualFold(r.Header.Get("Upgrade"), "websocket") &&
		strings.Contains(strings.ToLower(r.Header.Get("Connection")), "upgrade")
}
