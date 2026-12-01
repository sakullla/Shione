package control

import (
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/tideecho/tideecho/internal/importer"
	"github.com/tideecho/tideecho/internal/model"
)

const (
	// UserHeader is the actor header trusted by HeaderAuthenticator. It is not
	// trusted by default.
	UserHeader = "X-TideEcho-User"
	// InternalTokenHeader protects the backend receipt endpoint.
	InternalTokenHeader = "X-TideEcho-Internal-Token"
)

// Server exposes the HTTP JSON API. Authentication is a deployment concern: the
// Authenticate hook returns the authenticated user ID, and authorization is
// always resolved from the persisted user record.
type Server struct {
	ctrl         *Controller
	Authenticate func(*http.Request) (string, bool)
}

// NewServer returns an API server. A nil Authenticate fails closed: every
// user-scoped request is rejected, so no client can impersonate a persisted
// user (including an administrator) just by setting a header. Deployments must
// inject their own authentication. Only an endpoint fronted by a trusted proxy
// that overwrites the header should opt into HeaderAuthenticator.
func NewServer(ctrl *Controller, authenticate func(*http.Request) (string, bool)) *Server {
	if authenticate == nil {
		authenticate = func(*http.Request) (string, bool) { return "", false }
	}
	return &Server{ctrl: ctrl, Authenticate: ctrl.HTTPAuthenticator(authenticate)}
}

// HeaderAuthenticator returns an Authenticate hook that trusts the
// X-TideEcho-User header. It is unsafe on a directly reachable endpoint: the
// caller controls the header and can claim any persisted user ID. Use it only
// behind a trusted front end that strips client-supplied values and sets the
// header itself.
func HeaderAuthenticator() func(*http.Request) (string, bool) {
	return func(r *http.Request) (string, bool) {
		id := strings.TrimSpace(r.Header.Get(UserHeader))
		return id, id != ""
	}
}

// Handler returns the API routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	s.identityRoutes(mux)
	s.taskRoutes(mux)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("POST /v1/preview", s.preview)
	mux.HandleFunc("POST /v1/tasks", s.createTask)
	mux.HandleFunc("GET /v1/tasks", s.listTasks)
	mux.HandleFunc("GET /v1/workspace/{kind}/{key}", s.workspaceLink)
	mux.HandleFunc("GET /v1/tasks/{id}", s.taskStatus)
	mux.HandleFunc("GET /v1/tasks/{id}/result", s.taskResult)
	mux.HandleFunc("GET /v1/tasks/{id}/report.png", s.reportPNG)
	mux.HandleFunc("GET /v1/reports/{number}/image.png", s.reportPNG)
	mux.HandleFunc("GET /v1/reports/{number}/data.json", s.taskResult)
	mux.HandleFunc("POST /v1/tasks/{id}/retest", s.retest)
	mux.HandleFunc("POST /v1/rules", s.saveRule)
	mux.HandleFunc("PUT /v1/rules/{id}", s.saveRule)
	mux.HandleFunc("GET /v1/rules", s.listRules)
	mux.HandleFunc("POST /v1/rules/{id}/submit", s.submitRule)
	mux.HandleFunc("GET /v1/backends", s.listBackends)
	mux.HandleFunc("POST /v1/admin/users", s.adminCreateUser)
	mux.HandleFunc("POST /v1/admin/users/{id}/grant", s.adminGrant)
	mux.HandleFunc("POST /v1/admin/users/{id}/revoke", s.adminRevoke)
	mux.HandleFunc("POST /v1/admin/backends", s.adminRegisterBackend)
	mux.HandleFunc("POST /v1/admin/backends/{id}/heartbeat", s.adminHeartbeat)
	mux.HandleFunc("GET /v1/admin/scripts", s.adminScripts)
	mux.HandleFunc("POST /v1/admin/scripts", s.adminAddScript)
	mux.HandleFunc("POST /v1/admin/scripts/{id}/enable", s.adminEnableScript)
	mux.HandleFunc("POST /v1/admin/scripts/{id}/disable", s.adminDisableScript)
	mux.HandleFunc("POST /v1/internal/receipts", s.internalReceipt)
	return mux
}

func (s *Server) actorID(r *http.Request) (string, bool) {
	id, ok := s.Authenticate(r)
	id = strings.TrimSpace(id)
	if !ok || id == "" {
		return "", false
	}
	return id, true
}

func (s *Server) preview(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	var req PreviewRequest
	if !decode(w, r, &req) {
		return
	}
	preview, err := s.ctrl.Preview(r.Context(), actor, req)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, preview)
}

func (s *Server) createTask(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	var req SubmitRequest
	if !decode(w, r, &req) {
		return
	}
	status, err := s.ctrl.Submit(r.Context(), actor, req)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, status)
}

func (s *Server) listTasks(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	tasks, err := s.ctrl.ScopedTasks(r.Context(), actor, r.URL.Query().Get("group_id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tasks": tasks})
}

// Resolve a bookmark through the same authorization checks as its API resource.
func (s *Server) workspaceLink(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, requestError(CodeUnauthorized, "authentication required"))
		return
	}
	kind, key := r.PathValue("kind"), r.PathValue("key")
	table := map[string]string{"task": "tasks_links", "draft": "drafts_links", "rule": "rules_links"}[kind]
	if table == "" {
		http.NotFound(w, r)
		return
	}
	var number int64
	var id string
	query := "SELECT number,resource FROM " + table + " WHERE resource=?"
	if _, err := strconv.ParseInt(key, 10, 64); err == nil {
		query = "SELECT number,resource FROM " + table + " WHERE number=?"
	}
	ctx := r.Context()
	err := s.ctrl.store.db.QueryRowContext(ctx, query, key).Scan(&number, &id)
	if errors.Is(err, sql.ErrNoRows) {
		err = notFound("workspace record")
	}
	var resource any
	if err == nil {
		switch kind {
		case "task":
			resource, err = s.ctrl.Status(ctx, actor, id)
		case "draft":
			resource, err = s.ctrl.Draft(ctx, actor, id)
		case "rule":
			resource, err = s.ctrl.visibleRule(ctx, actor, id)
		}
	}
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"number": number, "resource": resource})
}

func (s *Server) taskStatus(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	status, err := s.ctrl.Status(r.Context(), actor, r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) taskResult(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	id := r.PathValue("id")
	if number := r.PathValue("number"); number != "" {
		var err error
		id, err = s.reportID(r, number)
		if err != nil {
			writeError(w, err)
			return
		}
	}
	result, err := s.ctrl.Result(r.Context(), actor, id)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) retest(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	status, err := s.ctrl.Retest(r.Context(), actor, r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, status)
}

func (s *Server) saveRule(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	var req RuleInput
	if !decode(w, r, &req) {
		return
	}
	req.ID = r.PathValue("id")
	rule, err := s.ctrl.SaveRule(r.Context(), actor, req)
	if err != nil {
		writeError(w, err)
		return
	}
	status := http.StatusCreated
	if req.ID != "" {
		status = http.StatusOK
	}
	writeJSON(w, status, rule)
}

func (s *Server) listRules(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	rules, err := s.ctrl.ScopedRules(r.Context(), actor, r.URL.Query().Get("group_id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rules": rules})
}

func (s *Server) submitRule(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	var req InputRequest
	if !decode(w, r, &req) {
		return
	}
	status, err := s.ctrl.SubmitRule(r.Context(), actor, r.PathValue("id"), req)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, status)
}

func (s *Server) listBackends(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	backends, err := s.ctrl.ScopedBackends(r.Context(), actor, r.URL.Query().Get("group_id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"backends": backends})
}

func (s *Server) adminCreateUser(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	var req UserInput
	if !decode(w, r, &req) {
		return
	}
	user, err := s.ctrl.CreateUser(r.Context(), actor, req)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, user)
}

func (s *Server) adminGrant(w http.ResponseWriter, r *http.Request) {
	s.adminGrantAction(w, r, true)
}

func (s *Server) adminRevoke(w http.ResponseWriter, r *http.Request) {
	s.adminGrantAction(w, r, false)
}

func (s *Server) adminGrantAction(w http.ResponseWriter, r *http.Request, grant bool) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	userID := r.PathValue("id")
	var (
		user User
		err  error
	)
	if grant {
		user, err = s.ctrl.Grant(r.Context(), actor, userID)
	} else {
		user, err = s.ctrl.Revoke(r.Context(), actor, userID)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, user)
}

func (s *Server) adminRegisterBackend(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	var req BackendInput
	if !decode(w, r, &req) {
		return
	}
	backend, err := s.ctrl.RegisterBackend(r.Context(), actor, req)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, backendView(backend))
}

func (s *Server) adminHeartbeat(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	var req struct {
		State   model.BackendState `json:"state"`
		Failure *model.Failure     `json:"failure,omitempty"`
	}
	if !decode(w, r, &req) {
		return
	}
	view, err := s.ctrl.Heartbeat(r.Context(), actor, r.PathValue("id"), req.State, req.Failure)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) adminScripts(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	scripts, err := s.ctrl.Scripts(r.Context(), actor)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"scripts": scripts})
}

func (s *Server) adminAddScript(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	var req ScriptInput
	if !decode(w, r, &req) {
		return
	}
	script, err := s.ctrl.AddScript(r.Context(), actor, req)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, script)
}

func (s *Server) adminEnableScript(w http.ResponseWriter, r *http.Request) {
	s.adminScriptAction(w, r, true)
}

func (s *Server) adminDisableScript(w http.ResponseWriter, r *http.Request) {
	s.adminScriptAction(w, r, false)
}

func (s *Server) adminScriptAction(w http.ResponseWriter, r *http.Request, enabled bool) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	script, err := s.ctrl.SetScriptEnabled(r.Context(), actor, r.PathValue("id"), enabled)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, script)
}

func (s *Server) internalReceipt(w http.ResponseWriter, r *http.Request) {
	if s.ctrl.cfg.InternalToken == "" {
		http.NotFound(w, r)
		return
	}
	token := r.Header.Get(InternalTokenHeader)
	if subtle.ConstantTimeCompare([]byte(token), []byte(s.ctrl.cfg.InternalToken)) != 1 {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "invalid internal token"})
		return
	}
	var receipt Receipt
	if !decode(w, r, &receipt) {
		return
	}
	applied, err := s.ctrl.ApplyReceipt(r.Context(), receipt)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"applied": applied})
}

func decode(w http.ResponseWriter, r *http.Request, out any) bool {
	body := io.LimitReader(r.Body, 32<<20)
	decoder := json.NewDecoder(body)
	if err := decoder.Decode(out); err != nil {
		writeError(w, &RequestError{Code: CodeInvalid, Message: "invalid JSON body: " + importer.Redact(err.Error())})
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	code := "internal_error"
	message := "internal error"
	var details any
	var reqErr *RequestError
	if errors.As(err, &reqErr) {
		code = reqErr.Code
		message = importer.Redact(reqErr.Message)
		details = reqErr.Details
		switch reqErr.Code {
		case CodeUnauthorized:
			status = http.StatusUnauthorized
		case CodeForbidden:
			status = http.StatusForbidden
		case CodeNotFound:
			status = http.StatusNotFound
		case CodeInvalid, CodeItemDisabled:
			status = http.StatusBadRequest
		case CodeConflict:
			status = http.StatusConflict
		}
	}
	payload := map[string]any{"error": message, "code": code}
	if details != nil {
		payload["details"] = details
	}
	writeJSON(w, status, payload)
}
