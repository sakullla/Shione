package control

import (
	"context"
	"net/http"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/report"
)

func (c *Controller) ScopedTasks(ctx context.Context, actor, group string) ([]model.TaskStatus, error) {
	views, err := c.scopedTaskViews(ctx, actor, group)
	if err != nil {
		return nil, err
	}
	list := make([]model.TaskStatus, len(views))
	for i := range views {
		list[i] = views[i].TaskStatus
	}
	return list, nil
}

func (c *Controller) scopedTaskViews(ctx context.Context, actor, group string) ([]TaskStatusView, error) {
	var (
		list []TaskStatusView
		err  error
	)
	if group == "" {
		u, uErr := c.requireAuthorized(actor)
		if uErr != nil {
			return nil, uErr
		}
		list, err = c.store.listTaskStatuses(u.ID, u.Role == RoleAdmin, "")
	} else {
		actor, g, sErr := c.scopeActor(ctx, actor, group, false)
		if sErr != nil {
			return nil, sErr
		}
		all := !g.Policy.PrivateDetails
		if !all {
			_, e := c.RequireGroup(ctx, actor, group, true)
			all = e == nil
		}
		list, err = c.store.listTaskStatuses(actor, all, group)
	}
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].State == model.TaskPending {
			if pos, length := c.scheduler.queuePosition(list[i].TaskID); pos > 0 {
				list[i].QueuePosition = pos
				list[i].QueueLength = length
			}
		}
	}
	return list, nil
}
func (c *Controller) ScopedRules(ctx context.Context, actor, group string) ([]Rule, error) {
	if group == "" {
		u, err := c.requireAuthorized(actor)
		if err != nil {
			return nil, err
		}
		return c.scopedRulesFor(u.ID, "", u.Role == RoleAdmin)
	}
	canonical, _, err := c.scopeActor(ctx, actor, group, false)
	if err != nil {
		return nil, err
	}
	return c.scopedRulesFor(canonical, group, c.actorIsAdmin(ctx, canonical))
}

func (c *Controller) scopedRulesFor(canonicalActor, group string, admin bool) ([]Rule, error) {
	var (
		rules []Rule
		err   error
	)
	if group == "" {
		rules, err = c.store.listRules(canonicalActor, admin, "")
	} else {
		rules, err = c.store.listRules("", true, group)
	}
	if err != nil {
		return nil, err
	}
	if !admin {
		rules, err = c.hideFromRules(rules)
	}
	return rules, err
}
func (c *Controller) visibleRule(ctx context.Context, actor, ruleID string) (Rule, error) {
	rule, err := c.store.loadRule(ruleID)
	if err != nil {
		return Rule{}, err
	}
	if rule.GroupID != "" {
		_, _, err = c.scopeActor(ctx, actor, rule.GroupID, false)
		return rule, err
	}
	u, err := c.requireAuthorized(actor)
	if err != nil {
		return Rule{}, err
	}
	if u.Role != RoleAdmin && u.ID != rule.OwnerID {
		return Rule{}, requestError(CodeForbidden, "rule belongs to another user")
	}
	return rule, nil
}

// viewerRule is visibleRule for display: hidden backends are removed for a
// non-administrator. Submitting the rule still checks its stored backends.
func (c *Controller) viewerRule(ctx context.Context, actor, ruleID string) (Rule, error) {
	rule, err := c.visibleRule(ctx, actor, ruleID)
	if err != nil || c.actorIsAdmin(ctx, actor) {
		return rule, err
	}
	rules, err := c.hideFromRules([]Rule{rule})
	if err != nil {
		return Rule{}, err
	}
	return rules[0], nil
}

func (c *Controller) RulePreview(ctx context.Context, actor, ruleID string, in InputRequest, continuation ...string) (Preview, error) {
	r, err := c.visibleRule(ctx, actor, ruleID)
	if err != nil {
		return Preview{}, err
	}
	return c.savePreview(ctx, actor, PreviewRequest{PerNodeLimit: r.PerNodeLimit, ContinuationID: optionalContinuation(continuation), Input: in, Filter: r.Filter, Items: r.Items, Backends: r.Backends, GroupID: r.GroupID, Params: &r.Params}, r.ID, "")
}
func (c *Controller) RetestPreview(ctx context.Context, actor, task string, continuation ...string) (Preview, error) {
	r, err := c.actionTask(ctx, actor, task, false)
	if err != nil {
		return Preview{}, err
	}
	if r.Params.Diagnostic != "" {
		if launch := optionalContinuation(continuation); launch != "" {
			// Telegram inspects the mode to direct the user to Advanced tests.
			// Close its unused launch and return only a non-submittable hint.
			if err := c.DiscardContinuation(ctx, actor, launch); err != nil {
				return Preview{}, err
			}
			return Preview{Params: Params{Diagnostic: r.Params.Diagnostic}}, nil
		}
		return Preview{}, diagnosticReviewRequired()
	}
	return c.savePreview(ctx, actor, PreviewRequest{PerNodeLimit: r.PerNodeLimit, ContinuationID: optionalContinuation(continuation), Input: r.Input, Filter: r.Task.Filter, Items: r.Task.Selection.Selected, Backends: r.Task.Backends, GroupID: r.GroupID, Params: &r.Params}, r.RuleID, r.Task.ID)
}

// ClearContinuationDraft removes any unsubmitted preview draft bound to
// continuation without invoking the continuation discarder, so a reusable
// Telegram launch (such as an open invitation) remains active.
func (c *Controller) ClearContinuationDraft(ctx context.Context, actor, continuation string) error {
	if continuation == "" {
		return nil
	}
	if validTelegramID(actor) {
		var err error
		actor, err = c.ResolveTelegram(ctx, actor)
		if err != nil {
			return err
		}
	}
	_, err := c.store.db.ExecContext(ctx, `DELETE FROM drafts WHERE actor=? AND task_id='' AND json_extract(snapshot,'$.Request.continuation_id')=?`, actor, continuation)
	return err
}
func (c *Controller) viewTask(ctx context.Context, actor, id string) (*taskRecord, error) {
	return c.authorizeRead(ctx, actor, id, false)
}
func (c *Controller) authorizeRead(ctx context.Context, actor, id string, summaryOnly bool) (*taskRecord, error) {
	if actor == "" {
		return nil, requestError(CodeUnauthorized, "authentication required")
	}
	rec, err := c.store.loadTask(id)
	if err != nil {
		return nil, err
	}
	if rec.GroupID != "" {
		actor, g, err := c.scopeActor(ctx, actor, rec.GroupID, false)
		if err != nil {
			return nil, err
		}
		if !summaryOnly && g.Policy.PrivateDetails && actor != rec.Task.UserID {
			if _, err = c.RequireGroup(ctx, actor, rec.GroupID, true); err != nil {
				return nil, err
			}
		}
		return rec, nil
	}
	u, err := c.requireUser(actor)
	if err != nil {
		return nil, err
	}
	if rec.Task.UserID != u.ID && u.Role != RoleAdmin {
		return nil, requestError(CodeForbidden, "task belongs to another user")
	}
	return rec, nil
}

// Reusing the original private subscription requires ownership. A group admin
// may stop a task charged to their group without gaining reuse of its input.
func (c *Controller) actionTask(ctx context.Context, actor, id string, stop bool) (*taskRecord, error) {
	rec, err := c.viewTask(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	if validTelegramID(actor) {
		actor, err = c.ResolveTelegram(ctx, actor)
		if err != nil {
			return nil, err
		}
	}
	if rec.Task.UserID != actor {
		if !stop {
			return nil, requestError(CodeForbidden, "only the initiator can reuse this private input")
		}
		if rec.GroupID != "" {
			if _, err = c.RequireGroup(ctx, actor, rec.GroupID, true); err != nil {
				return nil, err
			}
		}
	}
	return rec, nil
}

type TaskSummary struct {
	Diagnostic bool            `json:"-"`
	Progress   model.Progress  `json:"progress"`
	State      model.TaskState `json:"state"`
	Nodes      int             `json:"nodes"`
	Successful int             `json:"successful"`
	Failed     int             `json:"failed"`
}

func (c *Controller) Summary(ctx context.Context, actor, id string) (TaskSummary, error) {
	if entry, ok := c.getEphemeral(id); ok {
		if err := c.authorizeEphemeral(ctx, actor, entry, true); err != nil {
			return TaskSummary{}, err
		}
		return entry.Summary, nil
	}
	rec, err := c.authorizeRead(ctx, actor, id, true)
	if err != nil {
		return TaskSummary{}, err
	}
	summary := TaskSummary{Diagnostic: rec.Params.Diagnostic != "", Progress: rec.Task.Progress, State: rec.Task.State, Nodes: len(rec.Nodes)}
	summary.Progress.Backends = nil
	measurements, err := c.store.loadMeasurements(id)
	if err != nil {
		return TaskSummary{}, err
	}
	for i := range measurements {
		model.ReviewServiceEvidence(&measurements[i])
	}
	runs, err := c.backendRuns(rec)
	if err != nil {
		return TaskSummary{}, err
	}
	// The task and backend states let the view tell pending cells from
	// failures, so a running task is not summarized as failing.
	result := model.ResultSet{SelectedItems: rec.Task.Selection.Selected, Selection: rec.Task.Selection, Backends: rec.Task.Backends, Measurements: measurements,
		State: rec.Task.State, BackendStates: backendOutcomes(runs, rec.Task.State)}
	for _, n := range rec.Nodes {
		result.NodeOrder = append(result.NodeOrder, n.InstanceID)
	}
	for _, view := range report.BuildViews(result, report.Options{}) {
		for _, n := range view.Nodes {
			switch n.State {
			case model.StatusSuccess:
				summary.Successful++
			case model.StatusFailed, model.StatusPartial:
				summary.Failed++
			}
		}
	}
	return summary, nil
}
func (s *Server) taskRoutes(mux *http.ServeMux) {
	handle := func(pattern string, fn func(*http.Request, string) (any, error)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			actor, ok := s.identityActor(w, r)
			if !ok {
				return
			}
			v, err := fn(r, actor)
			identityResponse(w, v, err)
		})
	}
	handle("GET /v1/drafts/{id}", func(r *http.Request, a string) (any, error) { return s.ctrl.Draft(r.Context(), a, r.PathValue("id")) })
	handle("DELETE /v1/drafts/{id}", func(r *http.Request, a string) (any, error) {
		return map[string]bool{"discarded": true}, s.ctrl.DiscardDraft(r.Context(), a, r.PathValue("id"))
	})
	handle("GET /v1/usage", func(r *http.Request, a string) (any, error) {
		return s.ctrl.Usage(r.Context(), a, r.URL.Query().Get("group_id"))
	})
	handle("POST /v1/tasks/{id}/cancel", func(r *http.Request, a string) (any, error) { return s.ctrl.Cancel(r.Context(), a, r.PathValue("id")) })
	handle("DELETE /v1/tasks/{id}", func(r *http.Request, a string) (any, error) {
		return map[string]bool{"deleted": true}, s.ctrl.DeleteTask(r.Context(), a, r.PathValue("id"))
	})
	handle("POST /v1/tasks/clear", func(r *http.Request, a string) (any, error) {
		n, err := s.ctrl.ClearTasks(r.Context(), a, r.URL.Query().Get("group_id"))
		return map[string]int{"deleted": n}, err
	})
	mux.HandleFunc("POST /v1/tasks/batch-delete", func(w http.ResponseWriter, r *http.Request) {
		a, ok := s.identityActor(w, r)
		if !ok {
			return
		}
		var req struct {
			TaskIDs []string `json:"task_ids"`
		}
		if !decode(w, r, &req) {
			return
		}
		res, err := s.ctrl.BatchDeleteTasks(r.Context(), a, req.TaskIDs)
		identityResponse(w, res, err)
	})
	handle("DELETE /v1/rules/{id}", func(r *http.Request, a string) (any, error) {
		return map[string]bool{"deleted": true}, s.ctrl.DeleteRule(r.Context(), a, r.PathValue("id"))
	})
	handle("GET /v1/tasks/{id}/summary", func(r *http.Request, a string) (any, error) { return s.ctrl.Summary(r.Context(), a, r.PathValue("id")) })
	handle("POST /v1/tasks/{id}/retest-preview", func(r *http.Request, a string) (any, error) {
		return s.ctrl.RetestPreview(r.Context(), a, r.PathValue("id"))
	})
	mux.HandleFunc("POST /v1/rules/{id}/preview", func(w http.ResponseWriter, r *http.Request) {
		a, ok := s.identityActor(w, r)
		if !ok {
			return
		}
		var v struct {
			Input          InputRequest `json:"input"`
			ContinuationID string       `json:"continuation_id,omitempty"`
		}
		if !decode(w, r, &v) {
			return
		}
		p, err := s.ctrl.RulePreview(r.Context(), a, r.PathValue("id"), v.Input, v.ContinuationID)
		identityResponse(w, p, err)
	})
	handle("GET /v1/admin/users/{id}/limits", func(r *http.Request, a string) (any, error) {
		return s.ctrl.PersonalLimits(r.Context(), a, r.PathValue("id"))
	})
	mux.HandleFunc("PUT /v1/admin/quota", func(w http.ResponseWriter, r *http.Request) {
		a, ok := s.identityActor(w, r)
		if !ok {
			return
		}
		var v QuotaInput
		if !decode(w, r, &v) {
			return
		}
		saved, err := s.ctrl.SetQuota(r.Context(), a, v)
		identityResponse(w, saved, err)
	})
	mux.HandleFunc("PUT /v1/admin/users/{id}/limits", func(w http.ResponseWriter, r *http.Request) {
		a, ok := s.identityActor(w, r)
		if !ok {
			return
		}
		var v GroupLimits
		if !decode(w, r, &v) {
			return
		}
		err := s.ctrl.SetPersonalLimits(r.Context(), a, r.PathValue("id"), v)
		identityResponse(w, v, err)
	})
}

func optionalContinuation(v []string) string {
	if len(v) > 0 {
		return v[0]
	}
	return ""
}
