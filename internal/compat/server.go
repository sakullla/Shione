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

// runTask executes one authenticated request. Nodes run in request order; each
// finished node produces one progress message and the terminal result follows.
func (s *Server) runTask(ctx context.Context, sess *session, taskID string, req Request) {
	defer func() {
		if recovered := recover(); recovered != nil {
			sess.writeError(taskID, "internal server error")
		}
	}()
	task := prepareTask(req, s.cfg.UploadEnabled)
	task.TaskID = taskID
	task.BackendID = s.cfg.BackendID
	if req.Configs.ApiVersion >= 2 {
		_ = sess.write(Response{
			ID: taskID, MiaoSpeedVersion: s.cfg.Version,
			Progress: &Progress{Index: 0, Queuing: len(task.Nodes)},
		})
	}
	results := make([]EntrySlot, 0, len(task.Nodes))
	for _, node := range task.Nodes {
		if ctx.Err() != nil {
			return
		}
		started := s.cfg.Now()
		var outcome NodeResult
		if node.Failure != nil {
			outcome = failureOutcome(task, node)
		} else {
			outcome = safeRunNode(ctx, s.cfg.Executor, TaskNode{
				TaskID: taskID, BackendID: s.cfg.BackendID, NodeID: node.NodeID, Node: node.Proxy,
				Selection: task.Selection, Scripts: task.Scripts, Params: task.Params,
				Upload: task.Upload,
			})
		}
		slot := buildEntrySlot(task, node, outcome)
		slot.InvokeDuration = s.cfg.Now().Sub(started).Milliseconds()
		results = append(results, slot)
		err := sess.write(Response{
			ID: taskID, MiaoSpeedVersion: s.cfg.Version,
			Progress: &Progress{Index: node.Index, Record: slot, Queuing: len(task.Nodes) - node.Index - 1},
		})
		if err != nil {
			return
		}
	}
	_ = sess.write(Response{
		ID: taskID, MiaoSpeedVersion: s.cfg.Version,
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
