package control

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/tideecho/tideecho/internal/workerhttp"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/net/http2"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

const (
	// AgentBackendHeader names the backend a connecting agent claims.
	AgentBackendHeader = "X-Shione-Backend"
	// AgentVersionHeader carries the agent build version.
	AgentVersionHeader = "X-Shione-Version"
	// agentEndpoint is the placeholder origin of requests sent through a
	// tunnel; the tunnel itself selects the agent.
	agentEndpoint = "http://agent.invalid"
)

var (
	// agentPingInterval and agentPingTimeout bound how long a silently dead
	// tunnel keeps an agent online: two consecutive failed pings close it.
	agentPingInterval = 15 * time.Second
	agentPingTimeout  = 10 * time.Second

	errAgentNotConnected = errors.New("agent backend is not connected")

	// agentPushRetryDelays spaces the re-pushes of a configuration the agent
	// could not persist (HTTP 5xx).
	agentPushRetryDelays = []time.Duration{250 * time.Millisecond, time.Second, 3 * time.Second}
)

// agentSession is one live tunnel. The agent serves HTTP/2 inside the
// WebSocket; control is the HTTP/2 client and reuses the worker protocol.
type agentSession struct {
	backendID string
	// build is the agent build variant reported on connect
	// (workerhttp.AgentBuildHeader); empty for agents run by the main program.
	build  string
	cc     *http2.ClientConn
	conn   net.Conn
	ws     *websocket.Conn
	cancel context.CancelFunc
	done   chan struct{}
	once   sync.Once
	// pushMu serializes configuration pushes. Each push reads the stored
	// backend while holding it, so the last push to arrive carries the
	// latest saved targets.
	pushMu sync.Mutex
}

func (s *agentSession) close() {
	s.once.Do(func() {
		close(s.done)
		if s.cc != nil {
			_ = s.cc.Close()
		}
		if s.conn != nil {
			_ = s.conn.Close()
		}
		if s.ws != nil {
			_ = s.ws.CloseNow()
		}
		if s.cancel != nil {
			s.cancel()
		}
	})
}

// watchedConn reports the first read or write failure of the tunnel so the
// session ends as soon as the agent goes away.
type watchedConn struct {
	net.Conn
	dead chan struct{}
	once sync.Once
}

func (w *watchedConn) fail() { w.once.Do(func() { close(w.dead) }) }

func (w *watchedConn) Read(p []byte) (int, error) {
	n, err := w.Conn.Read(p)
	if err != nil {
		w.fail()
	}
	return n, err
}

func (w *watchedConn) Write(p []byte) (int, error) {
	n, err := w.Conn.Write(p)
	if err != nil {
		w.fail()
	}
	return n, err
}

// agentHub holds at most one session per agent backend.
type agentHub struct {
	mu       sync.Mutex
	sessions map[string]*agentSession
	closed   bool
	active   sync.WaitGroup
	onChange func(backendID string)
}

func newAgentHub() *agentHub {
	return &agentHub{sessions: map[string]*agentSession{}}
}

// attach makes s the current session and returns the one it replaces. The
// caller must call active.Done when its handler ends.
func (h *agentHub) attach(s *agentSession) (*agentSession, bool) {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil, false
	}
	old := h.sessions[s.backendID]
	h.sessions[s.backendID] = s
	h.active.Add(1)
	cb := h.onChange
	h.mu.Unlock()
	if cb != nil {
		cb(s.backendID)
	}
	return old, true
}

// detach removes s if it is still current and reports whether it was.
func (h *agentHub) detach(s *agentSession) bool {
	h.mu.Lock()
	if h.sessions[s.backendID] != s {
		h.mu.Unlock()
		return false
	}
	delete(h.sessions, s.backendID)
	cb := h.onChange
	h.mu.Unlock()
	if cb != nil {
		cb(s.backendID)
	}
	return true
}

func (h *agentHub) get(id string) *agentSession {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.sessions[id]
}

func (h *agentHub) disconnect(id string) {
	if s := h.get(id); s != nil {
		s.close()
	}
}

func (h *agentHub) closeAll() {
	h.mu.Lock()
	h.closed = true
	sessions := make([]*agentSession, 0, len(h.sessions))
	for _, s := range h.sessions {
		sessions = append(sessions, s)
	}
	h.mu.Unlock()
	for _, s := range sessions {
		s.close()
	}
	h.active.Wait()
}

// AgentConnected reports whether an agent backend currently has a tunnel.
func (c *Controller) AgentConnected(id string) bool { return c.agents.get(id) != nil }

// DisconnectAgent closes the current tunnel of an agent backend, if any. The
// agent reconnects with its credential unless the backend was deleted.
func (c *Controller) DisconnectAgent(id string) { c.agents.disconnect(id) }

// agentTransport sends worker requests through the backend's current tunnel.
// Without a tunnel it fails immediately, which dispatch treats like an
// unreachable remote backend (reconcile later, never rerun blindly).
type agentTransport struct {
	hub *agentHub
	id  string
}

func (t agentTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	s := t.hub.get(t.id)
	if s == nil {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, errAgentNotConnected
	}
	return s.cc.RoundTrip(req)
}

// AgentExecutor returns the worker executor of an agent backend. It follows
// whichever tunnel is current, so it survives reconnects.
func (c *Controller) AgentExecutor(backendID string, timeout time.Duration) worker.Executor {
	if timeout <= 0 {
		timeout = c.cfg.TaskTimeout
	}
	return worker.NewRemoteExecutor(worker.RemoteOptions{
		BackendID: backendID,
		Endpoint:  agentEndpoint,
		Client:    &http.Client{Transport: agentTransport{hub: c.agents, id: backendID}, Timeout: timeout},
		Timeout:   timeout,
	})
}

// pushAgentConfig sends the backend's targets and concurrency to its agent.
// An agent that is not connected receives them when it next connects.
func (c *Controller) pushAgentConfig(ctx context.Context, id string) error {
	s := c.agents.get(id)
	if s == nil {
		return nil
	}
	return c.pushLatestConfig(ctx, s)
}

// pushLatestConfig reads the stored backend and sends it while holding the
// session's push lock. Pushes therefore arrive in order and the last one
// always reflects the latest save, whatever order the triggers ran in.
//
// An agent that answers 5xx applied the configuration but could not persist
// it; the push is repeated (re-reading the stored backend) after each of
// agentPushRetryDelays. A 4xx rejects the targets themselves and is final.
func (c *Controller) pushLatestConfig(ctx context.Context, s *agentSession) error {
	s.pushMu.Lock()
	defer s.pushMu.Unlock()
	for attempt := 0; ; attempt++ {
		backend, err := c.store.loadBackend(s.backendID)
		if err != nil {
			return err
		}
		probes := c.loadedCustomProbesBestEffort(ctx)
		err = s.pushConfig(ctx, backend, probes)
		var rejected *agentConfigRejected
		if err == nil || !errors.As(err, &rejected) || !rejected.temporary() || attempt >= len(agentPushRetryDelays) {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-s.done:
			return err
		case <-time.After(agentPushRetryDelays[attempt]):
		}
	}
}

func (s *agentSession) pushConfig(ctx context.Context, backend Backend, customProbes []model.CustomProbe) error {
	if s.cc == nil {
		return errAgentNotConnected
	}
	body, err := json.Marshal(worker.AgentConfig{
		Targets:            backend.Targets,
		CustomProbes:       model.CloneCustomProbes(customProbes),
		MaxConcurrentNodes: backend.MaxConcurrentNodes,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, agentEndpoint+"/agent/config", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.cc.RoundTrip(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &agentConfigRejected{status: resp.StatusCode}
	}
	return nil
}

type agentConfigRejected struct{ status int }

// temporary reports a server-side failure (the agent could not persist the
// configuration) as opposed to a rejection of the configuration itself.
func (e *agentConfigRejected) temporary() bool { return e.status >= 500 }

func (e *agentConfigRejected) Error() string {
	return fmt.Sprintf("agent rejected configuration with HTTP %d", e.status)
}

func bearerToken(r *http.Request) string {
	header := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(header) > 7 && strings.EqualFold(header[:7], "bearer ") {
		return strings.TrimSpace(header[7:])
	}
	return ""
}

// serveAgentConnect authenticates an agent, upgrades to WebSocket and keeps
// the tunnel until either side closes it.
func (c *Controller) serveAgentConnect(w http.ResponseWriter, r *http.Request) {
	backend, err := c.authenticateAgent(r.Context(), r.Header.Get(AgentBackendHeader), bearerToken(r))
	if err != nil {
		writeError(w, err)
		return
	}
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return // Accept has written the HTTP error.
	}
	ctx, cancel := context.WithCancel(context.Background())
	conn := &watchedConn{Conn: websocket.NetConn(ctx, ws, websocket.MessageBinary), dead: make(chan struct{})}
	cc, err := (&http2.Transport{}).NewClientConn(conn)
	if err != nil {
		_ = conn.Close()
		cancel()
		return
	}
	s := &agentSession{backendID: backend.ID, build: clipText(r.Header.Get(workerhttp.AgentBuildHeader), 16), cc: cc, conn: conn, ws: ws, cancel: cancel, done: make(chan struct{})}
	old, ok := c.agents.attach(s)
	if !ok {
		s.close()
		return
	}
	defer c.agents.active.Done()
	if old != nil {
		old.close()
	}
	if c.activateAgentSession(ctx, s, clipText(r.Header.Get(AgentVersionHeader), 64)) {
		go s.keepAlive(ctx)
		select {
		case <-s.done:
		case <-conn.dead:
		}
	}
	s.close()
	if c.agents.detach(s) {
		c.setAgentConnected(backend.ID, s, false, "")
	}
}

// activateAgentSession runs after the session is attached. It delivers the
// configuration stored now (not the snapshot read during authentication, so
// a save in between is not lost) before the backend is offered for dispatch,
// then marks the backend online. It reports false when the session must end:
// the push failed, or the backend was deleted after authentication.
func (c *Controller) activateAgentSession(ctx context.Context, s *agentSession, version string) bool {
	pushCtx, pushCancel := context.WithTimeout(ctx, 15*time.Second)
	err := c.pushLatestConfig(pushCtx, s)
	pushCancel()
	var rejected *agentConfigRejected
	if err != nil && !errors.As(err, &rejected) {
		// A deleted backend fails the load; a dead tunnel fails the push.
		return false
	}
	// An agent that refuses the targets still runs target-free items; one
	// that kept failing to persist them (after the retries) runs them from
	// memory and receives them again on its next connect.
	return c.setAgentConnected(s.backendID, s, true, version)
}

func (s *agentSession) keepAlive(ctx context.Context) {
	ticker := time.NewTicker(agentPingInterval)
	defer ticker.Stop()
	failures := 0
	for {
		select {
		case <-s.done:
			return
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		pingCtx, cancel := context.WithTimeout(ctx, agentPingTimeout)
		err := s.cc.Ping(pingCtx)
		cancel()
		if err == nil {
			failures = 0
			continue
		}
		if failures++; failures >= 2 {
			s.close()
			return
		}
	}
}
