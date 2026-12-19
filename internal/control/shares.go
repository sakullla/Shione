package control

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/netinfo"
	"github.com/tideecho/tideecho/internal/report"
)

// CreateShareRequest configures a new read-only masked share link.
type CreateShareRequest struct {
	TTL      string `json:"ttl,omitempty"`
	TTLHours int    `json:"ttl_hours,omitempty"`
}

// TaskShare describes one share link owned by a task.
type TaskShare struct {
	ID        string     `json:"id"`
	TaskID    string     `json:"task_id"`
	Token     string     `json:"token"`
	SharePath string     `json:"share_path"`
	CreatedBy string     `json:"created_by"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt time.Time  `json:"expires_at"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
	Active    bool       `json:"active"`
}

// SharedMeta carries non-sensitive share link metadata for anonymous viewers.
type SharedMeta struct {
	ExpiresAt time.Time `json:"expires_at"`
	ReadOnly  bool      `json:"read_only"`
}

// SharedTaskView is the anonymous read-only masked payload returned by
// GET /v1/shares/{token}.
type SharedTaskView struct {
	Share       SharedMeta              `json:"share"`
	Status      TaskStatusView          `json:"status"`
	Result      TaskResult              `json:"result"`
	ReportPrefs model.ReportPreferences `json:"report_prefs,omitempty"`
}

type shareRecord struct {
	id        string
	taskID    string
	token     string
	createdBy string
	createdAt time.Time
	expiresAt time.Time
	revokedAt *time.Time
}

var (
	shareCIDRPattern       = regexp.MustCompile(`\b(?:\d{1,3}(?:\.\d{1,3}){3}/\d{1,2}|[0-9a-fA-F:]*:[0-9a-fA-F:]*/\d{1,3})\b`)
	shareMaskedCIDRPattern = regexp.MustCompile(`(?:〔IPv[46]〕|\[IPv[46]\])/\d{1,3}`)
)

func parseShareTTL(req CreateShareRequest) (time.Duration, error) {
	raw := strings.ToLower(strings.TrimSpace(req.TTL))
	if raw != "" {
		switch raw {
		case "24h", "1d":
			return 24 * time.Hour, nil
		case "7d", "168h":
			return 7 * 24 * time.Hour, nil
		case "30d", "720h":
			return 30 * 24 * time.Hour, nil
		default:
			return 0, requestError(CodeInvalid, "share ttl must be 24h, 7d, or 30d")
		}
	}
	if req.TTLHours != 0 {
		switch req.TTLHours {
		case 24, 168, 720:
			return time.Duration(req.TTLHours) * time.Hour, nil
		default:
			return 0, requestError(CodeInvalid, "ttl_hours must be 24, 168, or 720")
		}
	}
	return 7 * 24 * time.Hour, nil
}

func (c *Controller) authorizeShareManager(ctx context.Context, actor, taskID string) (canonicalActor string, isAdmin bool, rec *taskRecord, isEphemeral bool, err error) {
	actor = strings.TrimSpace(actor)
	if actor == "" {
		return "", false, nil, false, requestError(CodeUnauthorized, "authentication required")
	}
	canonicalActor = actor
	if validTelegramID(canonicalActor) {
		canonicalActor, err = c.ResolveTelegram(ctx, canonicalActor)
		if err != nil {
			return "", false, nil, false, err
		}
	}
	u, uErr := c.store.loadUser(canonicalActor)
	if uErr != nil && !IsCode(uErr, CodeNotFound) {
		return "", false, nil, false, uErr
	}
	if uErr != nil && !validTelegramID(actor) {
		return "", false, nil, false, requestError(CodeUnauthorized, "unknown user")
	}
	isAdmin = uErr == nil && u.Role == RoleAdmin

	if entry, ok := c.getEphemeral(taskID); ok {
		if !isAdmin && entry.ActorID != canonicalActor {
			return "", false, nil, true, requestError(CodeForbidden, "only the task initiator or an administrator can manage share links")
		}
		return canonicalActor, isAdmin, nil, true, nil
	}
	rec, err = c.store.loadTask(taskID)
	if err != nil {
		return "", false, nil, false, err
	}
	if !isAdmin && rec.Task.UserID != canonicalActor {
		return "", false, nil, false, requestError(CodeForbidden, "only the task initiator or an administrator can manage share links")
	}
	if c.isEphemeralPending(taskID) {
		return canonicalActor, isAdmin, rec, true, nil
	}
	return canonicalActor, isAdmin, rec, false, nil
}

// CreateTaskShare creates a high-entropy read-only masked share link for a
// persisted non-ephemeral task. Only the task initiator or an instance admin
// may create shares; group tasks additionally require policy.allow_public_share.
func (c *Controller) CreateTaskShare(ctx context.Context, actor, taskID string, req CreateShareRequest) (TaskShare, error) {
	canonicalActor, isAdmin, rec, isEphemeral, err := c.authorizeShareManager(ctx, actor, taskID)
	if err != nil {
		return TaskShare{}, err
	}
	if isEphemeral || c.RetentionDays(ctx) == 0 {
		return TaskShare{}, requestError(CodeForbidden, "zero-retention tasks cannot be shared")
	}
	ttl, err := parseShareTTL(req)
	if err != nil {
		return TaskShare{}, err
	}
	if rec.GroupID != "" {
		g, gErr := c.Group(ctx, rec.GroupID)
		if gErr != nil {
			return TaskShare{}, gErr
		}
		if !g.Enabled || !g.Policy.Enabled {
			return TaskShare{}, requestError(CodeForbidden, "group is disabled")
		}
		if !g.Policy.AllowPublicShare {
			return TaskShare{}, requestError(CodeForbidden, "public sharing is disabled for this group")
		}
		if !isAdmin {
			if _, _, mErr := c.requireGroupMembership(ctx, canonicalActor, rec.GroupID); mErr != nil {
				return TaskShare{}, mErr
			}
		}
	}

	now := c.now()
	expires := now.Add(ttl)
	share := TaskShare{
		ID:        newID("share"),
		TaskID:    rec.Task.ID,
		Token:     opaqueToken(),
		CreatedBy: canonicalActor,
		CreatedAt: now,
		ExpiresAt: expires,
		Active:    true,
	}
	share.SharePath = "/share/" + share.Token

	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return TaskShare{}, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `INSERT INTO task_shares(id,task_id,token,created_by,created_at,expires_at,revoked_at) VALUES(?,?,?,?,?,?,0)`,
		share.ID, share.TaskID, share.Token, share.CreatedBy, now.UnixNano(), expires.UnixNano()); err != nil {
		return TaskShare{}, err
	}
	if err = auditIdentity(tx, now.UnixNano(), canonicalActor, rec.GroupID, "task.share.create", share.TaskID); err != nil {
		return TaskShare{}, err
	}
	if err = tx.Commit(); err != nil {
		return TaskShare{}, err
	}
	return share, nil
}

// ListTaskShares lists share links created for taskID (initiator or instance admin).
func (c *Controller) ListTaskShares(ctx context.Context, actor, taskID string) ([]TaskShare, error) {
	_, _, _, isEphemeral, err := c.authorizeShareManager(ctx, actor, taskID)
	if err != nil {
		return nil, err
	}
	if isEphemeral {
		return []TaskShare{}, nil
	}
	rows, err := c.store.reader().QueryContext(ctx, `SELECT id,task_id,token,created_by,created_at,expires_at,revoked_at
		FROM task_shares WHERE task_id=? ORDER BY created_at DESC`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	now := c.now()
	out := []TaskShare{}
	for rows.Next() {
		var (
			s                  TaskShare
			created, exp, revk int64
		)
		if err := rows.Scan(&s.ID, &s.TaskID, &s.Token, &s.CreatedBy, &created, &exp, &revk); err != nil {
			return nil, err
		}
		s.CreatedAt = time.Unix(0, created)
		s.ExpiresAt = time.Unix(0, exp)
		s.SharePath = "/share/" + s.Token
		if revk > 0 {
			t := time.Unix(0, revk)
			s.RevokedAt = &t
		}
		s.Active = revk == 0 && now.Before(s.ExpiresAt)
		out = append(out, s)
	}
	return out, rows.Err()
}

// RevokeTaskShare revokes a task's share link immediately.
func (c *Controller) RevokeTaskShare(ctx context.Context, actor, taskID, shareID string) error {
	canonicalActor, _, rec, isEphemeral, err := c.authorizeShareManager(ctx, actor, taskID)
	if err != nil {
		return err
	}
	if isEphemeral {
		return notFound("share link")
	}
	shareID = strings.TrimSpace(shareID)
	if shareID == "" {
		return requestError(CodeInvalid, "share id is required")
	}
	now := c.now()
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var revoked int64
	err = tx.QueryRowContext(ctx, `SELECT revoked_at FROM task_shares WHERE id=? AND task_id=?`, shareID, taskID).Scan(&revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return notFound("share link")
	}
	if err != nil {
		return err
	}
	if revoked == 0 {
		if _, err = tx.ExecContext(ctx, `UPDATE task_shares SET revoked_at=? WHERE id=? AND task_id=?`, now.UnixNano(), shareID, taskID); err != nil {
			return err
		}
		if err = auditIdentity(tx, now.UnixNano(), canonicalActor, rec.GroupID, "task.share.revoke", shareID); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	c.publishTaskStatus(ctx, taskID)
	return nil
}

func (c *Controller) resolveActiveShare(ctx context.Context, token string) (shareRecord, *taskRecord, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return shareRecord{}, nil, notFound("share link is unavailable or expired")
	}
	var (
		sr                 shareRecord
		created, exp, revk int64
	)
	err := c.store.reader().QueryRowContext(ctx, `SELECT id,task_id,token,created_by,created_at,expires_at,revoked_at
		FROM task_shares WHERE token=?`, token).Scan(&sr.id, &sr.taskID, &sr.token, &sr.createdBy, &created, &exp, &revk)
	if errors.Is(err, sql.ErrNoRows) {
		return shareRecord{}, nil, notFound("share link is unavailable or expired")
	}
	if err != nil {
		return shareRecord{}, nil, err
	}
	sr.createdAt = time.Unix(0, created)
	sr.expiresAt = time.Unix(0, exp)
	if revk > 0 {
		t := time.Unix(0, revk)
		sr.revokedAt = &t
		return shareRecord{}, nil, notFound("share link is unavailable or expired")
	}
	if !c.now().Before(sr.expiresAt) {
		return shareRecord{}, nil, notFound("share link is unavailable or expired")
	}
	if c.isEphemeralPending(sr.taskID) {
		return shareRecord{}, nil, notFound("share link is unavailable or expired")
	}
	rec, err := c.store.loadTask(sr.taskID)
	if err != nil {
		if IsCode(err, CodeNotFound) {
			return shareRecord{}, nil, notFound("share link is unavailable or expired")
		}
		return shareRecord{}, nil, err
	}
	if rec.GroupID != "" {
		g, gErr := c.Group(ctx, rec.GroupID)
		if gErr != nil || !g.Enabled || !g.Policy.Enabled || !g.Policy.AllowPublicShare {
			return shareRecord{}, nil, notFound("share link is unavailable or expired")
		}
		// If a Telegram group membership verifier is active, ensure a non-admin
		// initiator has not left the group.
		c.store.policyMu.RLock()
		verify := c.store.memberVerifier
		c.store.policyMu.RUnlock()
		if verify != nil && !c.actorIsAdmin(ctx, rec.Task.UserID) {
			tgID, tgErr := c.telegramForActor(ctx, rec.Task.UserID)
			if tgErr != nil {
				return shareRecord{}, nil, notFound("share link is unavailable or expired")
			}
			m, mErr := verify(ctx, rec.GroupID, tgID)
			if mErr != nil || !m.Member {
				return shareRecord{}, nil, notFound("share link is unavailable or expired")
			}
		}
	}
	return sr, rec, nil
}

// ShareStatusView returns the sanitized TaskStatusView for an active share link.
func (c *Controller) ShareStatusView(ctx context.Context, token string) (TaskStatusView, error) {
	_, rec, err := c.resolveActiveShare(ctx, token)
	if err != nil {
		return TaskStatusView{}, err
	}
	return c.buildSharedStatusView(ctx, rec)
}

func (c *Controller) buildSharedStatusView(ctx context.Context, rec *taskRecord) (TaskStatusView, error) {
	st := statusOf(rec)
	st.BackendNames = c.backendNames(ctx, rec.Task.Backends)
	if st.Progress.NodesTotal == 0 && len(rec.Nodes) > 0 {
		st.Progress.NodesTotal = len(rec.Nodes)
		expected := len(rec.Task.Selection.Selected) * len(rec.Task.Backends)
		if expected > 0 {
			_ = c.store.reader().QueryRowContext(ctx, `SELECT count(*) FROM (SELECT m.node_id FROM measurements m JOIN task_backends b ON m.task_id=b.task_id AND m.backend_id=b.backend_id WHERE m.task_id=? AND (m.attempt=b.attempt OR m.attempt=0) GROUP BY m.node_id HAVING count(*)=?)`, rec.Task.ID, expected).Scan(&st.Progress.NodesDone)
		}
	}
	if st.State == model.TaskPending {
		if pos, length := c.scheduler.queuePosition(rec.Task.ID); pos > 0 {
			st.QueuePosition = pos
			st.QueueLength = length
		}
	}
	runs, err := c.backendRuns(rec)
	if err != nil {
		return TaskStatusView{}, err
	}
	view := TaskStatusView{
		TaskStatus:  st,
		BackendRuns: runs,
	}
	if rec != nil {
		view.DiagnosticMode = rec.Params.Diagnostic
	}
	sanitizeStatusForShare(&view)
	return view, nil
}

func sanitizeReportPrefsForShare(p model.ReportPreferences) model.ReportPreferences {
	out := p.Clone()
	out.MaskIP = boolPtr(true)
	out.Title = maskTextStrict(out.Title)
	out.Brand = maskTextStrict(out.Brand)
	out.Footer = maskTextStrict(out.Footer)
	out.WatermarkText = maskTextStrict(out.WatermarkText)
	return out
}

// ShareView returns the full read-only masked share payload for an active share.
func (c *Controller) ShareView(ctx context.Context, token string) (SharedTaskView, error) {
	sr, rec, err := c.resolveActiveShare(ctx, token)
	if err != nil {
		return SharedTaskView{}, err
	}
	statusView, err := c.buildSharedStatusView(ctx, rec)
	if err != nil {
		return SharedTaskView{}, err
	}
	res, err := c.buildSharedResult(ctx, rec)
	if err != nil {
		return SharedTaskView{}, err
	}
	reportPrefs, err := c.ResolveScopedReportPreferences(ctx, "", rec.GroupID, rec.Params.SortBy, model.ReportPreferences{})
	if err != nil {
		return SharedTaskView{}, err
	}
	return SharedTaskView{
		Share: SharedMeta{
			ExpiresAt: sr.expiresAt,
			ReadOnly:  true,
		},
		Status:      statusView,
		Result:      res,
		ReportPrefs: sanitizeReportPrefsForShare(reportPrefs),
	}, nil
}

func (c *Controller) buildSharedResult(ctx context.Context, rec *taskRecord) (TaskResult, error) {
	measurements, err := c.store.loadMeasurements(rec.Task.ID)
	if err != nil {
		return TaskResult{}, err
	}
	scriptRuns, err := c.store.loadScriptRuns(rec.Task.ID)
	if err != nil {
		return TaskResult{}, err
	}
	runs, err := c.backendRuns(rec)
	if err != nil {
		return TaskResult{}, err
	}
	sortMeasurements(measurements, rec.Nodes, rec.Task.Selection, rec.Task.Backends)
	nodeOrder := make([]string, len(rec.Nodes))
	nodeProtocols := make(map[string]string, len(rec.Nodes))
	nodeNames := make(map[string]string, len(rec.Nodes))
	for i, node := range rec.Nodes {
		nodeOrder[i] = node.InstanceID
		nodeNames[node.InstanceID] = node.Name
		nodeProtocols[node.InstanceID] = node.Protocol
	}
	result := TaskResult{
		StartedAt: rec.Task.Progress.StartedAt,
		CreatedAt: rec.Task.CreatedAt,
		SortBy:    rec.Params.SortBy,
		ResultSet: model.ResultSet{
			BackendNames:  c.backendNames(ctx, rec.Task.Backends),
			TaskID:        rec.Task.ID,
			State:         rec.Task.State,
			NodeOrder:     nodeOrder,
			NodeNames:     nodeNames,
			NodeProtocols: nodeProtocols,
			SelectedItems: append([]string(nil), rec.Task.Selection.Selected...),
			Backends:      append([]string(nil), rec.Task.Backends...),
			Selection:     rec.Task.Selection,
			Measurements:  measurements,
			Failure:       rec.Task.Failure,
			GeneratedAt:   rec.Task.UpdatedAt,
		},
		ScriptRuns: scriptRuns,
	}
	if len(runs) > 0 {
		result.BackendRuns = runs
	}
	if result.BackendSpeed, err = c.frozenSpeeds(ctx, rec.Task.ID); err != nil {
		return TaskResult{}, err
	}
	c.populateResultMeta(ctx, rec, &result)
	c.publicResult(&result, rec.Nodes)
	sanitizeResultForShare(&result)
	return result, nil
}

func maskTextStrict(s string) string {
	if s == "" {
		return ""
	}
	s = shareCIDRPattern.ReplaceAllString(s, "[redacted]")
	s = shareMaskedCIDRPattern.ReplaceAllString(s, "[redacted]")
	s = netinfo.Mask(s)
	return s
}

func maskNetworkStrict(n netinfo.Network) netinfo.Network {
	n.CIDR = ""
	n.Organization = maskTextStrict(n.Organization)
	n.Detail = maskTextStrict(n.Detail)
	return n
}

func maskMeasurementsStrict(list []model.Measurement) []model.Measurement {
	out := make([]model.Measurement, len(list))
	copy(out, list)
	for i := range out {
		m := &out[i]
		if m.Diagnostic != nil {
			m.Diagnostic = m.Diagnostic.Public()
		}
		if m.Network != nil {
			masked := maskNetworkStrict(*m.Network)
			m.Network = &masked
			m.Text = masked.String()
		}
		if len(m.Entries) > 0 {
			entries := make([]netinfo.Network, len(m.Entries))
			display := make([]string, 0, len(m.Entries))
			for j, e := range m.Entries {
				entries[j] = maskNetworkStrict(e)
				display = append(display, entries[j].String())
			}
			m.Entries = entries
			if m.ItemID == engine.ItemNodeEntry {
				m.Text = strings.Join(display, " / ")
			}
		}
		m.Text = maskTextStrict(m.Text)
		m.Message = maskTextStrict(m.Message)
		m.Reason = maskTextStrict(m.Reason)
		m.ReasonEN = maskTextStrict(m.ReasonEN)
	}
	return out
}

func sanitizeStatusForShare(v *TaskStatusView) {
	v.ActorID = ""
	v.GroupID = ""
	v.SourceKind = ""
	v.SourceLabel = ""
	v.Estimate = nil
	v.CanExportNodes = false
	if v.Failure != nil {
		f := *v.Failure
		f.Message = maskTextStrict(f.Message)
		v.Failure = &f
	}
	for id, name := range v.BackendNames {
		v.BackendNames[id] = maskTextStrict(name)
	}
	for i := range v.BackendRuns {
		if f := v.BackendRuns[i].Failure; f != nil {
			cp := *f
			cp.Message = maskTextStrict(cp.Message)
			v.BackendRuns[i].Failure = &cp
		}
	}
}

func sanitizeResultForShare(r *TaskResult) {
	r.ActorID = ""
	r.GroupID = ""
	r.NodeKeys = nil
	r.CanExportNodes = false
	r.DiagnosticParams = nil
	for id, name := range r.NodeNames {
		r.NodeNames[id] = maskTextStrict(name)
	}
	for id, name := range r.BackendNames {
		r.BackendNames[id] = maskTextStrict(name)
	}
	for nodeID, list := range r.NodeEntrances {
		masked := make([]netinfo.Network, len(list))
		for i, n := range list {
			masked[i] = maskNetworkStrict(n)
		}
		r.NodeEntrances[nodeID] = masked
	}
	r.Measurements = maskMeasurementsStrict(r.Measurements)
	for i := range r.ScriptRuns {
		r.ScriptRuns[i].Message = maskTextStrict(r.ScriptRuns[i].Message)
	}
	if r.Failure != nil {
		f := *r.Failure
		f.Message = maskTextStrict(f.Message)
		r.Failure = &f
	}
	for i := range r.BackendRuns {
		if f := r.BackendRuns[i].Failure; f != nil {
			cp := *f
			cp.Message = maskTextStrict(cp.Message)
			r.BackendRuns[i].Failure = &cp
		}
	}
	for id, outcome := range r.BackendStates {
		outcome.Detail = maskTextStrict(outcome.Detail)
		outcome.Reason = maskTextStrict(outcome.Reason)
		outcome.ReasonEN = maskTextStrict(outcome.ReasonEN)
		r.BackendStates[id] = outcome
	}
	if r.Meta != nil {
		meta := r.Meta.Clone()
		meta.FilterSummary = ""
		meta.AppVersion = maskTextStrict(meta.AppVersion)
		for id, ver := range meta.BackendVersions {
			meta.BackendVersions[id] = maskTextStrict(ver)
		}
		r.Meta = meta
	}
}

func (s *Server) shareRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/tasks/{id}/shares", s.createTaskShare)
	mux.HandleFunc("GET /v1/tasks/{id}/shares", s.listTaskShares)
	mux.HandleFunc("DELETE /v1/tasks/{id}/shares/{shareID}", s.revokeTaskShare)
	mux.HandleFunc("GET /v1/shares/{token}", s.getSharedTask)
	mux.HandleFunc("GET /v1/shares/{token}/events", s.sharedTaskEvents)
	mux.HandleFunc("GET /v1/shares/{token}/report.png", s.sharedReportPNG)
}

func (s *Server) createTaskShare(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, requestError(CodeUnauthorized, "authentication required"))
		return
	}
	var req CreateShareRequest
	if r.Body != nil {
		if !decodeOptional(w, r, &req) {
			return
		}
	}
	share, err := s.ctrl.CreateTaskShare(r.Context(), actor, r.PathValue("id"), req)
	if err != nil {
		writeError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, share)
}

func (s *Server) listTaskShares(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, requestError(CodeUnauthorized, "authentication required"))
		return
	}
	shares, err := s.ctrl.ListTaskShares(r.Context(), actor, r.PathValue("id"))
	identityResponse(w, map[string]any{"shares": shares}, err)
}

func (s *Server) revokeTaskShare(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, requestError(CodeUnauthorized, "authentication required"))
		return
	}
	err := s.ctrl.RevokeTaskShare(r.Context(), actor, r.PathValue("id"), r.PathValue("shareID"))
	identityResponse(w, map[string]bool{"revoked": err == nil}, err)
}

func (s *Server) getSharedTask(w http.ResponseWriter, r *http.Request) {
	view, err := s.ctrl.ShareView(r.Context(), r.PathValue("token"))
	identityResponse(w, view, err)
}

func (s *Server) sharedTaskEvents(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	sr, _, err := s.ctrl.resolveActiveShare(r.Context(), token)
	if err != nil {
		writeError(w, err)
		return
	}
	s.ctrl.serveTaskEvents(w, r, sr.taskID, func(ctx context.Context) (TaskStatusView, error) {
		return s.ctrl.ShareStatusView(ctx, token)
	}, true)
}

func (s *Server) sharedReportPNG(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	_, rec, err := s.ctrl.resolveActiveShare(r.Context(), token)
	if err != nil {
		writeError(w, err)
		return
	}
	res, err := s.ctrl.buildSharedResult(r.Context(), rec)
	if err != nil {
		writeError(w, err)
		return
	}
	queryPrefs, err := ParseReportQueryPrefs(r)
	if err != nil {
		writeError(w, err)
		return
	}
	// Shared PNG reports always enforce MaskIP=true and ignore query watermark
	// overrides so anonymous viewers cannot disable or tamper with anti-theft
	// watermarks configured by the group or instance.
	queryPrefs.MaskIP = boolPtr(true)
	queryPrefs.WatermarkEnabled = nil
	queryPrefs.WatermarkText = ""
	queryPrefs.WatermarkOpacity = 0
	opts, err := s.ctrl.ResolveScopedReportOptions(r.Context(), "", rec.GroupID, res.SortBy, queryPrefs)
	if err != nil {
		writeError(w, err)
		return
	}
	opts.MaskIP = boolPtr(true)
	if opts.WatermarkEnabled != nil && *opts.WatermarkEnabled && strings.TrimSpace(opts.WatermarkText) == "" {
		basePrefs, err := s.ctrl.ResolveScopedReportPreferences(r.Context(), "", rec.GroupID, res.SortBy, model.ReportPreferences{})
		if err != nil {
			writeError(w, err)
			return
		}
		if pinnedBrand := strings.TrimSpace(basePrefs.Brand); pinnedBrand != "" {
			opts.WatermarkText = pinnedBrand
		}
	}
	if ExplicitAutoPageSizeQuery(r) {
		opts.PageSize = 0
	}
	opts.Lang = parseReportQueryLang(r)
	if opts.Now.IsZero() {
		opts.Now = s.ctrl.now()
	}
	if opts.PageSize <= 0 && opts.ViewMode != model.ReportViewTopology {
		sampleSize := len(res.NodeOrder)
		if sampleSize > 40 {
			sampleSize = 40
		}
		if sampleSize < 1 {
			sampleSize = 1
		}
		sampleView := report.BuildView(res.ResultSet, model.NewPage(0, sampleSize, len(res.NodeOrder)), opts)
		autoSize, autoScale := report.AutoPageLayout(sampleView, opts)
		opts.PageSize = autoSize
		opts.Scale = autoScale
	}
	index := 1
	if raw := strings.TrimSpace(r.URL.Query().Get("page")); raw != "" {
		if parsed, parseErr := strconv.Atoi(raw); parseErr == nil && parsed > 0 {
			index = parsed
		}
	}
	size := report.EffectivePageSize(opts.PageSize, len(res.NodeOrder))
	selected := model.NewPage(index-1, size, len(res.NodeOrder))
	if index > selected.TotalPages {
		writeError(w, requestError(CodeInvalid, "page out of range"))
		return
	}
	page, err := report.RenderPage(res.ResultSet, selected, opts)
	if err != nil {
		writeError(w, err)
		return
	}
	totalPages := max(1, selected.TotalPages)
	currentPage := max(1, selected.Index+1)
	if currentPage > totalPages {
		currentPage = totalPages
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Report-Total-Pages", strconv.Itoa(totalPages))
	w.Header().Set("X-Report-Page-Size", strconv.Itoa(opts.PageSize))
	w.Header().Set("X-Report-Page", strconv.Itoa(currentPage))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(page.PNG)
}
