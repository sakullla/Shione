package control

import (
	"bytes"
	"context"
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
	s.agentRoutes(mux)
	s.shareRoutes(mux)
	s.tokenRoutes(mux)
	s.subscriptionRoutes(mux)
	s.scheduleRoutes(mux)
	s.notificationRoutes(mux)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /v1/catalog", s.catalog)
	mux.HandleFunc("GET /v1/preferences", s.getPreferences)
	mux.HandleFunc("PUT /v1/preferences", s.savePreferences)
	mux.HandleFunc("POST /v1/subinfo", s.subInfo)
	mux.HandleFunc("GET /v1/bgp/{asn}", s.bgpLookup)
	mux.HandleFunc("POST /v1/preview", s.preview)
	mux.HandleFunc("POST /v1/tasks", s.createTask)
	mux.HandleFunc("GET /v1/tasks", s.listTasks)
	mux.HandleFunc("GET /v1/workspace/{kind}/{key}", s.workspaceLink)
	mux.HandleFunc("GET /v1/tasks/{id}", s.taskStatus)
	mux.HandleFunc("GET /v1/tasks/{id}/events", s.taskEvents)
	mux.HandleFunc("GET /v1/tasks/{id}/result", s.taskResult)
	mux.HandleFunc("GET /v1/tasks/{id}/report.png", s.reportPNG)
	mux.HandleFunc("GET /v1/reports/{number}/image.png", s.reportPNG)
	mux.HandleFunc("GET /v1/reports/{number}/data.json", s.taskResult)
	mux.HandleFunc("POST /v1/tasks/{id}/retest", s.retest)
	mux.HandleFunc("POST /v1/tasks/{id}/export-nodes", s.exportNodes)
	mux.HandleFunc("POST /v1/rules", s.saveRule)
	mux.HandleFunc("PUT /v1/rules/{id}", s.saveRule)
	mux.HandleFunc("GET /v1/rules", s.listRules)
	mux.HandleFunc("POST /v1/rules/{id}/submit", s.submitRule)
	mux.HandleFunc("GET /v1/backends", s.listBackends)
	mux.HandleFunc("GET /v1/backends/check", s.checkBackends)
	mux.HandleFunc("GET /v1/system/info", s.systemInfo)
	mux.HandleFunc("POST /v1/admin/users", s.adminCreateUser)
	mux.HandleFunc("POST /v1/admin/users/{id}/grant", s.adminGrant)
	mux.HandleFunc("POST /v1/admin/users/{id}/revoke", s.adminRevoke)
	mux.HandleFunc("GET /v1/admin/backends", s.adminBackends)
	mux.HandleFunc("POST /v1/admin/backends", s.adminRegisterBackend)
	mux.HandleFunc("POST /v1/admin/backends/koipy/parse", s.adminParseKoipyYAML)
	mux.HandleFunc("POST /v1/admin/backends/koipy", s.adminSaveKoipySlave)
	mux.HandleFunc("PUT /v1/admin/backends/koipy/{id}", s.adminUpdateKoipySlave)
	mux.HandleFunc("DELETE /v1/admin/backends/{id}", s.adminDeleteBackend)
	mux.HandleFunc("POST /v1/admin/backends/{id}/probe", s.adminProbeBackend)
	mux.HandleFunc("POST /v1/admin/backends/{id}/heartbeat", s.adminHeartbeat)
	mux.HandleFunc("GET /v1/compat/reverse/{id}", s.koipyReverse)
	mux.HandleFunc("GET /v1/compat/reverse/{id}/{path...}", s.koipyReverse)
	mux.HandleFunc("GET /v1/admin/settings/diagnostics/{backend}", s.diagnosticSettings)
	mux.HandleFunc("PUT /v1/admin/settings/diagnostics/{backend}", s.diagnosticSettings)
	mux.HandleFunc("GET /v1/admin/settings", s.adminSettings)
	mux.HandleFunc("PUT /v1/admin/settings/retention", s.adminSaveRetention)
	mux.HandleFunc("POST /v1/admin/retention/purge", s.adminPurgeRetention)
	mux.HandleFunc("PUT /v1/admin/settings/targets", s.adminSaveTargets)
	mux.HandleFunc("POST /v1/admin/settings/targets/test", s.adminTestTarget)
	mux.HandleFunc("PUT /v1/admin/settings/substore", s.adminSaveSubStore)
	mux.HandleFunc("POST /v1/admin/settings/substore/test", s.adminTestSubStore)
	mux.HandleFunc("PUT /v1/admin/settings/telegram", s.adminSaveTelegram)
	mux.HandleFunc("PUT /v1/admin/settings/compat", s.adminSaveCompat)
	mux.HandleFunc("PUT /v1/admin/settings/speed", s.adminSaveSpeed)
	mux.HandleFunc("PUT /v1/admin/settings/task", s.adminSaveTask)
	mux.HandleFunc("PUT /v1/admin/settings/report", s.adminSaveReportDefaults)
	mux.HandleFunc("GET /v1/admin/probes", s.adminListProbes)
	mux.HandleFunc("PUT /v1/admin/probes", s.adminSaveProbes)
	mux.HandleFunc("POST /v1/admin/probes", s.adminCreateProbe)
	mux.HandleFunc("PUT /v1/admin/probes/{id}", s.adminUpdateProbe)
	mux.HandleFunc("DELETE /v1/admin/probes/{id}", s.adminDeleteProbe)
	mux.HandleFunc("POST /v1/admin/probes/presets", s.adminApplyProbePresets)
	mux.HandleFunc("POST /v1/admin/probes/test", s.adminTestProbe)
	mux.HandleFunc("GET /v1/admin/scripts", s.adminScripts)
	mux.HandleFunc("POST /v1/admin/scripts", s.adminAddScript)
	mux.HandleFunc("GET /v1/admin/scripts/{id}", s.adminGetScript)
	mux.HandleFunc("PUT /v1/admin/scripts/{id}", s.adminUpdateScript)
	mux.HandleFunc("DELETE /v1/admin/scripts/{id}", s.adminDeleteScript)
	mux.HandleFunc("POST /v1/admin/scripts/{id}/enable", s.adminEnableScript)
	mux.HandleFunc("POST /v1/admin/scripts/{id}/disable", s.adminDisableScript)
	mux.HandleFunc("POST /v1/internal/receipts", s.internalReceipt)
	return GzipMiddleware(mux)
}

func (s *Server) actorID(r *http.Request) (string, bool) {
	id, ok := s.Authenticate(r)
	id = strings.TrimSpace(id)
	if !ok || id == "" {
		return "", false
	}
	return id, true
}

func (s *Server) catalog(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	var backendIDs []string
	for _, entry := range r.URL.Query()["backends"] {
		for _, part := range strings.Split(entry, ",") {
			if id := strings.TrimSpace(part); id != "" {
				backendIDs = append(backendIDs, id)
			}
		}
	}
	view, err := s.ctrl.Catalog(r.Context(), actor, r.URL.Query().Get("group_id"), backendIDs)
	identityResponse(w, view, err)
}

func (s *Server) getPreferences(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	prefs, err := s.ctrl.GetUserPreferences(r.Context(), actor)
	identityResponse(w, prefs, err)
}

func (s *Server) savePreferences(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	var req UserPreferences
	if !decode(w, r, &req) {
		return
	}
	saved, err := s.ctrl.SaveUserPreferences(r.Context(), actor, req)
	identityResponse(w, saved, err)
}

func (s *Server) subInfo(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	var req SubInfoRequest
	if !decode(w, r, &req) {
		return
	}
	res, err := s.ctrl.SubInfoScoped(r.Context(), actor, req.GroupID, req.URL)
	identityResponse(w, res, err)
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
	tasks, err := s.ctrl.scopedTaskViews(r.Context(), actor, r.URL.Query().Get("group_id"))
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
	if errors.Is(err, sql.ErrNoRows) && kind == "task" {
		if num, parseErr := strconv.ParseInt(key, 10, 64); parseErr == nil {
			if entry, ok := s.ctrl.getEphemeralByNumber(num); ok {
				number, id, err = entry.ReportNumber, entry.TaskID, nil
			}
		} else if entry, ok := s.ctrl.getEphemeral(key); ok {
			number, id, err = entry.ReportNumber, entry.TaskID, nil
		}
	}
	if errors.Is(err, sql.ErrNoRows) {
		err = notFound("workspace record")
	}
	var resource any
	if err == nil {
		switch kind {
		case "task":
			status, rec, statusErr := s.ctrl.status(ctx, actor, id)
			err = statusErr
			view := TaskStatusView{TaskStatus: status}
			if rec != nil {
				view.DiagnosticMode = rec.Params.Diagnostic
			}
			resource = view
		case "draft":
			resource, err = s.ctrl.Draft(ctx, actor, id)
		case "rule":
			resource, err = s.ctrl.viewerRule(ctx, actor, id)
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
	status, err := s.ctrl.StatusView(r.Context(), actor, r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) taskEvents(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	id := r.PathValue("id")
	s.ctrl.ServeTaskEvents(w, r, id, func(ctx context.Context) (TaskStatusView, error) {
		return s.ctrl.StatusView(ctx, actor, id)
	})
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
	var req RetestRequest
	if r.Body != nil {
		raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			writeError(w, &RequestError{Code: CodeInvalid, Message: "invalid JSON body: " + importer.Redact(err.Error())})
			return
		}
		if len(bytes.TrimSpace(raw)) > 0 {
			if err := json.Unmarshal(raw, &req); err != nil {
				writeError(w, &RequestError{Code: CodeInvalid, Message: "invalid JSON body: " + importer.Redact(err.Error())})
				return
			}
		}
	}
	status, err := s.ctrl.RetestWithOptions(r.Context(), actor, r.PathValue("id"), req)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, status)
}

func (s *Server) exportNodes(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	var req ExportNodesRequest
	if r.Body != nil {
		raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			writeError(w, &RequestError{Code: CodeInvalid, Message: "invalid JSON body: " + importer.Redact(err.Error())})
			return
		}
		if len(bytes.TrimSpace(raw)) > 0 {
			if err := json.Unmarshal(raw, &req); err != nil {
				writeError(w, &RequestError{Code: CodeInvalid, Message: "invalid JSON body: " + importer.Redact(err.Error())})
				return
			}
		}
	}
	res, err := s.ctrl.ExportNodes(r.Context(), actor, r.PathValue("id"), req)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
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
	var req RuleSubmitRequest
	if !decode(w, r, &req) {
		return
	}
	status, err := s.ctrl.SubmitRuleWithOptions(r.Context(), actor, r.PathValue("id"), req)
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

func (s *Server) checkBackends(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	q := r.URL.Query()
	splitQuery := func(key string) []string {
		var out []string
		for _, entry := range q[key] {
			for _, part := range strings.Split(entry, ",") {
				if v := strings.TrimSpace(part); v != "" {
					out = append(out, v)
				}
			}
		}
		return out
	}
	probeNow := false
	if raw := strings.TrimSpace(q.Get("probe")); raw != "" {
		if parsed, err := strconv.ParseBool(raw); err == nil {
			probeNow = parsed
		}
	}
	res, err := s.ctrl.CheckBackends(r.Context(), actor, strings.TrimSpace(q.Get("group_id")), BackendCheckFilter{
		Include: splitQuery("include"),
		Exclude: splitQuery("exclude"),
		Slave:   strings.TrimSpace(q.Get("slave")),
	}, probeNow)
	identityResponse(w, res, err)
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

func (s *Server) adminParseKoipyYAML(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	var req KoipyParseRequest
	if !decode(w, r, &req) {
		return
	}
	slaves, err := s.ctrl.ParseKoipySlavesYAML(r.Context(), actor, req.YAML)
	if err != nil {
		writeError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, KoipyParseResult{Slaves: slaves})
}

func (s *Server) adminSaveKoipySlave(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	var req KoipySlaveSpec
	if !decode(w, r, &req) {
		return
	}
	saved, err := s.ctrl.saveKoipySlave(r.Context(), actor, req, requestOrigin(r), false)
	identityResponse(w, saved, err)
}

func (s *Server) adminUpdateKoipySlave(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	var req KoipySlaveSpec
	if !decode(w, r, &req) {
		return
	}
	req.ID = r.PathValue("id")
	saved, err := s.ctrl.saveKoipySlave(r.Context(), actor, req, requestOrigin(r), true)
	identityResponse(w, saved, err)
}

func (s *Server) koipyReverse(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		http.NotFound(w, r)
		return
	}
	h := s.ctrl.koipyReverseHandler(id)
	if h == nil {
		http.NotFound(w, r)
		return
	}
	h.ServeHTTP(w, r)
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

func (s *Server) systemInfo(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	info, err := s.ctrl.SystemInfo(r.Context(), actor)
	identityResponse(w, info, err)
}

func (s *Server) adminBackends(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	list, err := s.ctrl.adminBackends(r.Context(), actor, requestOrigin(r))
	identityResponse(w, map[string]any{"backends": list}, err)
}

func (s *Server) adminDeleteBackend(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	err := s.ctrl.DeleteBackend(r.Context(), actor, r.PathValue("id"))
	identityResponse(w, map[string]bool{"deleted": err == nil}, err)
}

func (s *Server) adminProbeBackend(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	res, err := s.ctrl.ProbeBackend(r.Context(), actor, r.PathValue("id"))
	identityResponse(w, res, err)
}

func (s *Server) adminSettings(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	view, err := s.ctrl.AdminSettings(r.Context(), actor)
	identityResponse(w, view, err)
}

func (s *Server) adminSaveRetention(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	var req RetentionPolicy
	if !decode(w, r, &req) {
		return
	}
	status, purged, err := s.ctrl.SetRetentionDays(r.Context(), actor, req.Days)
	identityResponse(w, map[string]any{"retention": status, "purged": purged}, err)
}

func (s *Server) adminPurgeRetention(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	var req struct {
		All bool `json:"all"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&req)
	if req.All {
		purged, status, err := s.ctrl.PurgeAllTasks(r.Context(), actor)
		identityResponse(w, map[string]any{"purged": purged, "retention": status}, err)
		return
	}
	if _, err := s.ctrl.requireAdmin(actor); err != nil {
		writeError(w, err)
		return
	}
	purged, err := s.ctrl.PurgeExpiredTasks(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	status, err := s.ctrl.RetentionStatus(r.Context(), actor)
	identityResponse(w, map[string]any{"purged": purged, "retention": status}, err)
}

func (s *Server) adminSaveTargets(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	var req struct {
		Targets []TargetSpec `json:"targets"`
	}
	if !decode(w, r, &req) {
		return
	}
	saved, err := s.ctrl.SaveTargets(r.Context(), actor, req.Targets)
	identityResponse(w, map[string]any{"targets": saved}, err)
}

func (s *Server) adminTestTarget(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	var req struct {
		TargetSpec
		Target *TargetSpec `json:"target,omitempty"`
	}
	if !decode(w, r, &req) {
		return
	}
	spec := req.TargetSpec
	if strings.TrimSpace(spec.URL) == "" && req.Target != nil {
		spec = *req.Target
	}
	res, err := s.ctrl.TestTarget(r.Context(), actor, spec)
	identityResponse(w, res, err)
}

func (s *Server) adminSaveSubStore(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	var req SubStoreSettings
	if !decode(w, r, &req) {
		return
	}
	saved, err := s.ctrl.SaveSubStore(r.Context(), actor, req)
	identityResponse(w, saved, err)
}

func (s *Server) adminSaveSpeed(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	var req SpeedLimits
	if !decode(w, r, &req) {
		return
	}
	saved, err := s.ctrl.SaveSpeed(r.Context(), actor, req)
	identityResponse(w, saved, err)
}

func (s *Server) adminSaveTask(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	req, err := s.ctrl.LoadTaskSettings(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	// Require max_backends to be supplied explicitly in PUT /v1/admin/settings/task.
	req.MaxBackends = 0
	if !decode(w, r, &req) {
		return
	}
	saved, err := s.ctrl.SaveTaskSettings(r.Context(), actor, req)
	identityResponse(w, saved, err)
}

func (s *Server) adminSaveReportDefaults(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	var req model.ReportPreferences
	if !decode(w, r, &req) {
		return
	}
	saved, err := s.ctrl.SaveReportDefaults(r.Context(), actor, req)
	identityResponse(w, saved, err)
}

func (s *Server) adminListProbes(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	probes, err := s.ctrl.ListCustomProbes(r.Context(), actor)
	identityResponse(w, map[string]any{
		"probes":             probes,
		"probe_preset_packs": s.ctrl.ProbePresetPacks(),
	}, err)
}

func (s *Server) adminSaveProbes(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	var req struct {
		Probes []model.CustomProbe `json:"probes"`
	}
	if !decode(w, r, &req) {
		return
	}
	saved, err := s.ctrl.SaveCustomProbes(r.Context(), actor, req.Probes)
	identityResponse(w, map[string]any{"probes": saved}, err)
}

func (s *Server) adminCreateProbe(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	var req model.CustomProbe
	if !decode(w, r, &req) {
		return
	}
	created, err := s.ctrl.CreateCustomProbe(r.Context(), actor, req)
	if err != nil {
		writeError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) adminUpdateProbe(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	var req model.CustomProbe
	if !decode(w, r, &req) {
		return
	}
	updated, err := s.ctrl.UpdateCustomProbe(r.Context(), actor, r.PathValue("id"), req)
	identityResponse(w, updated, err)
}

func (s *Server) adminDeleteProbe(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	err := s.ctrl.DeleteCustomProbe(r.Context(), actor, r.PathValue("id"))
	identityResponse(w, map[string]bool{"deleted": err == nil}, err)
}

func (s *Server) adminApplyProbePresets(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	var req ProbePresetApplyRequest
	if !decode(w, r, &req) {
		return
	}
	saved, added, err := s.ctrl.ApplyProbePresetPacks(r.Context(), actor, req.PackIDs, req.All)
	identityResponse(w, map[string]any{"probes": saved, "added": added}, err)
}

func (s *Server) adminTestProbe(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	var req CustomProbeTestRequest
	if !decode(w, r, &req) {
		return
	}
	res, err := s.ctrl.TestCustomProbe(r.Context(), actor, req)
	identityResponse(w, res, err)
}

func (s *Server) adminTestSubStore(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	var req struct {
		BaseURL string `json:"base_url"`
	}
	if !decode(w, r, &req) {
		return
	}
	res, err := s.ctrl.TestSubStore(r.Context(), actor, req.BaseURL)
	identityResponse(w, res, err)
}

func (s *Server) adminSaveTelegram(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	var req TelegramSettings
	if !decode(w, r, &req) {
		return
	}
	saved, err := s.ctrl.SaveTelegram(r.Context(), actor, req)
	identityResponse(w, saved, err)
}

func (s *Server) adminSaveCompat(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	var req CompatSettings
	if !decode(w, r, &req) {
		return
	}
	saved, err := s.ctrl.SaveCompat(r.Context(), actor, req)
	identityResponse(w, saved, err)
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

func (s *Server) adminGetScript(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	detail, err := s.ctrl.ScriptDetail(r.Context(), actor, r.PathValue("id"))
	identityResponse(w, detail, err)
}

func (s *Server) adminUpdateScript(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	var req ScriptUpdateInput
	if !decode(w, r, &req) {
		return
	}
	detail, err := s.ctrl.UpdateScript(r.Context(), actor, r.PathValue("id"), req)
	identityResponse(w, detail, err)
}

func (s *Server) adminDeleteScript(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	err := s.ctrl.DeleteScript(r.Context(), actor, r.PathValue("id"))
	identityResponse(w, map[string]bool{"deleted": err == nil}, err)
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

func decodeOptional(w http.ResponseWriter, r *http.Request, out any) bool {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeError(w, &RequestError{Code: CodeInvalid, Message: "invalid JSON body: " + importer.Redact(err.Error())})
		return false
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return true
	}
	if err := json.Unmarshal(raw, out); err != nil {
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
		case CodeConflict, CodeEnrollmentUsed, CodeQuotaExceeded, CodeBackendOffline:
			status = http.StatusConflict
		case CodeEnrollmentUnknown, CodeCredentialRevoked:
			status = http.StatusUnauthorized
		case CodeEnrollmentExpired, CodeEnrollmentRevoked:
			status = http.StatusGone
		case CodeBGPUnavailable:
			status = http.StatusBadGateway
		case CodeRateLimited:
			status = http.StatusTooManyRequests
			if rl, ok := details.(RateLimitExceeded); ok && rl.RetryAfterSeconds > 0 {
				w.Header().Set("Retry-After", strconv.Itoa(rl.RetryAfterSeconds))
			}
		}
	}
	payload := map[string]any{"error": message, "code": code}
	if details != nil {
		payload["details"] = details
	}
	writeJSON(w, status, payload)
}
