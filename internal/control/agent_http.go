package control

import (
	"encoding/json"
	"github.com/tideecho/tideecho/internal/workerhttp"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	// maxEnrollBody bounds the unauthenticated enrollment request.
	maxEnrollBody = 64 << 10
	// enrollLimit and enrollWindow bound enrollment attempts per source IP so
	// codes cannot be guessed online.
	enrollLimit  = 30
	enrollWindow = time.Minute
)

func (s *Server) agentRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/admin/agent-enrollments", s.agentEnrollmentCreate)
	mux.HandleFunc("GET /v1/admin/agent-enrollments", s.agentEnrollmentList)
	mux.HandleFunc("DELETE /v1/admin/agent-enrollments/{id}", s.agentEnrollmentRevoke)
	mux.HandleFunc("POST /v1/agent/enroll", s.agentEnroll)
	mux.HandleFunc("GET /v1/agent/connect", s.ctrl.serveAgentConnect)
}

func (s *Server) agentEnrollmentCreate(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	var req AgentEnrollmentInput
	if !decode(w, r, &req) {
		return
	}
	issued, err := s.ctrl.CreateAgentEnrollment(r.Context(), actor, req)
	if err != nil {
		writeError(w, err)
		return
	}
	issued.Commands = AgentJoinCommands(requestOrigin(r), issued.Code, issued.Version)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, issued)
}

func (s *Server) agentEnrollmentList(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	list, err := s.ctrl.AgentEnrollments(r.Context(), actor)
	identityResponse(w, map[string]any{"enrollments": list}, err)
}

func (s *Server) agentEnrollmentRevoke(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	err := s.ctrl.RevokeAgentEnrollment(r.Context(), actor, r.PathValue("id"))
	identityResponse(w, map[string]bool{"revoked": err == nil}, err)
}

// agentEnroll redeems an enrollment code sent as "Authorization: Enrollment
// <code>". The code never appears in a response, error or audit entry.
func (s *Server) agentEnroll(w http.ResponseWriter, r *http.Request) {
	if !s.ctrl.enrollLimiter.allow(clientIP(r), s.ctrl.now()) {
		writeError(w, requestError(CodeRateLimited, "too many enrollment attempts; try again later"))
		return
	}
	header := strings.TrimSpace(r.Header.Get("Authorization"))
	code := ""
	if len(header) > 11 && strings.EqualFold(header[:11], "enrollment ") {
		code = strings.TrimSpace(header[11:])
	}
	var req AgentEnrollRequest
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxEnrollBody))
	if err := decoder.Decode(&req); err != nil && err != io.EOF {
		writeError(w, requestError(CodeInvalid, "invalid enrollment request body"))
		return
	}
	if build := strings.TrimSpace(r.Header.Get(workerhttp.AgentBuildHeader)); build != "" {
		req.Build = build
	}
	result, err := s.ctrl.EnrollAgent(r.Context(), code, req)
	if err != nil {
		writeError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// rateLimiter is a fixed-window in-memory counter per key.
type rateLimiter struct {
	mu      sync.Mutex
	limit   int
	window  time.Duration
	windows map[string]rateWindow
}

type rateWindow struct {
	start time.Time
	count int
}

func (l *rateLimiter) allow(key string, now time.Time) bool {
	ok, _ := l.allowWithLimit(key, l.limit, now)
	return ok
}

type rateLimitSpec struct {
	key   string
	limit int
}

// allowWithLimit enforces a per-key fixed-window limit and returns the
// remaining cooldown duration when the limit has been reached.
func (l *rateLimiter) allowWithLimit(key string, limit int, now time.Time) (bool, time.Duration) {
	if limit <= 0 {
		return true, 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.pruneLocked(now)
	w := l.windowForLocked(key, now)
	if w.count >= limit {
		l.windows[key] = w
		return false, l.retryAfterLocked(w, now)
	}
	w.count++
	l.windows[key] = w
	return true, 0
}

// allowAll atomically verifies every positive limit in specs before recording
// usage on any of them. It returns the index of the first exceeded spec and
// its remaining cooldown duration, or (-1, 0) when all pass.
func (l *rateLimiter) allowAll(specs []rateLimitSpec, now time.Time) (int, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.pruneLocked(now)
	active := make([]rateWindow, len(specs))
	for i, sp := range specs {
		if sp.limit <= 0 {
			continue
		}
		w := l.windowForLocked(sp.key, now)
		active[i] = w
		if w.count >= sp.limit {
			l.windows[sp.key] = w
			return i, l.retryAfterLocked(w, now)
		}
	}
	for i, sp := range specs {
		if sp.limit <= 0 {
			continue
		}
		w := active[i]
		w.count++
		l.windows[sp.key] = w
	}
	return -1, 0
}

func (l *rateLimiter) pruneLocked(now time.Time) {
	if l.windows == nil {
		l.windows = map[string]rateWindow{}
	}
	if len(l.windows) > 4096 {
		for k, v := range l.windows {
			if now.Sub(v.start) >= l.window {
				delete(l.windows, k)
			}
		}
	}
}

func (l *rateLimiter) windowForLocked(key string, now time.Time) rateWindow {
	w, ok := l.windows[key]
	if !ok || now.Sub(w.start) >= l.window || now.Before(w.start) {
		return rateWindow{start: now}
	}
	return w
}

func (l *rateLimiter) retryAfterLocked(w rateWindow, now time.Time) time.Duration {
	rem := l.window - now.Sub(w.start)
	if rem < time.Second {
		return time.Second
	}
	return rem
}
