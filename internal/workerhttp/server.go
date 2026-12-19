// Package workerhttp serves one worker.Executor over the HTTP contract used by
// worker.RemoteExecutor. It depends only on the worker layer so the lightweight
// agent binary can link it without the control service, Web or report packages.
package workerhttp

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/tideecho/tideecho/internal/buildinfo"
	"github.com/tideecho/tideecho/internal/diagnostics"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/importer"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

// AgentBuildHeader identifies the program that runs a reverse agent. The
// lightweight shione-agent binary sends AgentBuildLite on enrollment and on
// every tunnel dial; agents run by the main program ("shione agent run") do
// not send the header, so the control service can suggest migrating them.
const (
	AgentBuildHeader = "X-Shione-Agent-Build"
	AgentBuildLite   = "lite"
)

// maxWorkerBody bounds one ExecRequest. Node configuration and script sources
// travel in the body, so it is generous but still bounded.
const maxWorkerBody = 64 << 20

// workerServer exposes one worker.Executor over the HTTP contract used by
// worker.RemoteExecutor: POST /run with an ExecRequest and GET /status with
// task_id, backend_id and attempt query parameters. The optional bearer token
// is the same token the control service configures for a remote backend.
type workerServer struct {
	executor worker.Executor
	token    string
}

// New returns the HTTP handler for a remote test backend. An empty
// token disables authentication; deployments should set one whenever the
// listener is reachable beyond loopback.
func New(executor worker.Executor, token string) http.Handler {
	s := &workerServer{executor: executor, token: strings.TrimSpace(token)}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("POST /run", s.run)
	mux.HandleFunc("GET /status", s.status)
	mux.HandleFunc("GET /capabilities", s.capabilities)
	mux.HandleFunc("POST /start", s.start)
	mux.HandleFunc("POST /cancel", s.cancel)
	mux.HandleFunc("POST /probe", s.probe)
	mux.HandleFunc("/journals/{journal}/{action}", s.boundJournal)
	return mux
}

// The distinct path fails closed on older servers that ignore new request fields.
func (s *workerServer) boundJournal(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(r) {
		writeWorkerError(w, http.StatusUnauthorized, "invalid worker token")
		return
	}
	binder, ok := s.executor.(worker.JournalExecutor)
	if !ok {
		writeWorkerError(w, http.StatusNotFound, "worker journal unavailable")
		return
	}
	exec, err := binder.BindJournal(r.PathValue("journal"))
	if err != nil {
		writeWorkerError(w, http.StatusConflict, "worker journal identity changed")
		return
	}
	scoped := workerServer{executor: exec, token: s.token}
	switch r.Method + " " + r.PathValue("action") {
	case "POST run":
		scoped.run(w, r)
	case "POST start":
		scoped.start(w, r)
	case "GET status":
		scoped.status(w, r)
	case "POST cancel":
		scoped.cancel(w, r)
	case "GET capabilities":
		scoped.capabilities(w, r)
	case "POST probe":
		scoped.probe(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (s *workerServer) health(w http.ResponseWriter, r *http.Request) {
	writeWorkerJSON(w, http.StatusOK, map[string]string{"status": "ok", "role": "worker"})
}

func (s *workerServer) run(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(r) {
		writeWorkerError(w, http.StatusUnauthorized, "invalid worker token")
		return
	}
	var req worker.ExecRequest
	if err := decodeWorkerJSON(r, &req); err != nil {
		writeWorkerError(w, http.StatusBadRequest, "invalid request: "+importer.Redact(err.Error()))
		return
	}
	// Preserve the synchronous v1 response while an accepted operation can
	// finish and be recovered after the HTTP client disconnects.
	result, err := s.executor.Run(context.WithoutCancel(r.Context()), req)
	if err != nil {
		writeWorkerError(w, http.StatusInternalServerError, importer.Redact(err.Error()))
		return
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
	if result.Failure != nil {
		failure := *result.Failure
		failure.Message = importer.Redact(failure.Message)
		result.Failure = &failure
	}
	writeWorkerJSON(w, http.StatusOK, result)
}

func (s *workerServer) status(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(r) {
		writeWorkerError(w, http.StatusUnauthorized, "invalid worker token")
		return
	}
	query := r.URL.Query()
	attempt, err := strconv.Atoi(query.Get("attempt"))
	if err != nil || attempt <= 0 {
		writeWorkerError(w, http.StatusBadRequest, "attempt must be a positive integer")
		return
	}
	status, err := s.executor.Status(r.Context(), query.Get("task_id"), query.Get("backend_id"), attempt)
	if err != nil {
		writeWorkerError(w, http.StatusInternalServerError, importer.Redact(err.Error()))
		return
	}
	writeWorkerJSON(w, http.StatusOK, status)
}

func (s *workerServer) managed(w http.ResponseWriter, r *http.Request) worker.ManagedExecutor {
	if !s.authorized(r) {
		writeWorkerError(w, http.StatusUnauthorized, "invalid worker token")
		return nil
	}
	executor, ok := s.executor.(worker.ManagedExecutor)
	if !ok {
		writeWorkerError(w, http.StatusNotFound, "worker management unavailable")
		return nil
	}
	return executor
}

func (s *workerServer) capabilities(w http.ResponseWriter, r *http.Request) {
	executor := s.managed(w, r)
	if executor == nil {
		return
	}
	caps, err := executor.Capabilities(r.Context())
	if err != nil {
		writeWorkerError(w, http.StatusServiceUnavailable, "worker journal unavailable")
		return
	}
	if caps.Version == "" {
		caps.Version = buildinfo.Version
	}
	if caps.Kernel == (model.KernelVersion{}) {
		caps.Kernel = engine.KernelVersion()
	}
	writeWorkerJSON(w, http.StatusOK, caps)
}

func (s *workerServer) start(w http.ResponseWriter, r *http.Request) {
	executor := s.managed(w, r)
	if executor == nil {
		return
	}
	var req worker.ExecRequest
	if err := decodeWorkerJSON(r, &req); err != nil {
		writeWorkerError(w, http.StatusBadRequest, "invalid execution request")
		return
	}
	status, err := executor.Start(r.Context(), req)
	if err != nil {
		writeWorkerError(w, http.StatusBadRequest, importer.Redact(err.Error()))
		return
	}
	writeWorkerJSON(w, http.StatusAccepted, status)
}

func (s *workerServer) cancel(w http.ResponseWriter, r *http.Request) {
	executor := s.managed(w, r)
	if executor == nil {
		return
	}
	query := r.URL.Query()
	attempt, err := strconv.Atoi(query.Get("attempt"))
	if err != nil || attempt <= 0 {
		writeWorkerError(w, http.StatusBadRequest, "invalid attempt")
		return
	}
	status, err := executor.Cancel(r.Context(), query.Get("task_id"), query.Get("backend_id"), attempt)
	if err != nil {
		writeWorkerError(w, http.StatusBadRequest, importer.Redact(err.Error()))
		return
	}
	writeWorkerJSON(w, http.StatusOK, status)
}

func (s *workerServer) probe(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(r) {
		writeWorkerError(w, http.StatusUnauthorized, "invalid worker token")
		return
	}
	prober, ok := s.executor.(worker.ProbeExecutor)
	if !ok {
		writeWorkerError(w, http.StatusNotFound, "worker probe unavailable")
		return
	}
	var req diagnostics.ProbeRequest
	if err := decodeWorkerJSON(r, &req); err != nil {
		writeWorkerError(w, http.StatusBadRequest, "invalid probe request")
		return
	}
	seg, err := prober.RunProbe(r.Context(), req)
	if err != nil {
		writeWorkerError(w, http.StatusServiceUnavailable, importer.Redact(err.Error()))
		return
	}
	writeWorkerJSON(w, http.StatusOK, seg)
}

func (s *workerServer) authorized(r *http.Request) bool {
	if s.token == "" {
		return true
	}
	header := strings.TrimSpace(r.Header.Get("Authorization"))
	token := strings.TrimSpace(strings.TrimPrefix(header, "Bearer "))
	if token == header {
		// No bearer prefix: accept an explicit token header for non-Go clients.
		token = strings.TrimSpace(r.Header.Get("X-TideEcho-Worker-Token"))
	}
	return subtle.ConstantTimeCompare([]byte(token), []byte(s.token)) == 1
}

func decodeWorkerJSON(r *http.Request, out any) error {
	defer r.Body.Close()
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxWorkerBody))
	if err := decoder.Decode(out); err != nil {
		return err
	}
	if decoder.More() {
		return errors.New("unexpected trailing JSON")
	}
	return nil
}

func writeWorkerJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeWorkerError(w http.ResponseWriter, status int, message string) {
	writeWorkerJSON(w, status, map[string]string{"error": message})
}
