package control

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/diagnostics"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/importer"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

const draftLife = 24 * time.Hour

// Older budget snapshots store only the byte ceilings and use task_budget.strict.
type backendBudget struct {
	Diagnostic *diagnostics.Snapshot `json:"diagnostic,omitempty"`
	model.PayloadBytes
	RequireMetering *bool `json:"require_metering,omitempty"`
	// Estimate is this backend's share of the task reservation: one task plus
	// the byte ceilings of every node. Budgets confirmed before backend quotas
	// existed have none and reserve nothing on the backend.
	Estimate *GroupLimits `json:"estimate,omitempty"`
	// Speed is the duration this backend runs, frozen so later setting changes
	// do not affect the task. Older budgets have none and use the task
	// parameters as stored.
	Speed *FrozenSpeed `json:"speed,omitempty"`
	// UnsupportedItems lists selected items that are known to be unsupported by
	// this backend at confirmation time. They are pre-seeded as attempt=0
	// StatusUnsupported placeholders and filtered out before dispatch.
	UnsupportedItems []string `json:"unsupported_items,omitempty"`
	// PreserveSlaveLatencySamples records that the task did not explicitly
	// specify LatencySamples for a MiaoSpeed backend so dispatch keeps
	// LatencySamples=0 and SlaveClient retains its configured PingAverageOver.
	PreserveSlaveLatencySamples bool `json:"preserve_slave_latency_samples,omitempty"`
}

type draftSnapshot struct {
	Request PreviewRequest
	Preview Preview
	Nodes   []model.ProxyNode
	// Resolver is the subscription's hosts/dns settings frozen with Nodes.
	// It never reaches Preview or any other public view.
	Resolver       *model.ResolverProfile
	Stamp          string
	Caps           map[string]backendBudget
	BackendLimits  map[string]backendLimitPair
	Strict         bool
	RetryOf        string
	RuleID         string
	ImportWarnings []string
}

func (c *Controller) BootstrapAdministrator(ctx context.Context) (string, error) {
	var actor string
	err := c.store.db.QueryRowContext(ctx, "SELECT u.id FROM users u JOIN credentials cr ON cr.user_id=u.id WHERE u.role=? ORDER BY u.created_at,u.id LIMIT 1", RoleAdmin).Scan(&actor)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errors.New("no independent administrator; run tideecho -init-admin first")
	}
	return actor, err
}

func (c *Controller) Preview(ctx context.Context, actor string, r PreviewRequest) (Preview, error) {
	return c.savePreview(ctx, actor, r, "", "")
}

func (c *Controller) savePreview(ctx context.Context, actor string, r PreviewRequest, rule, retry string) (Preview, error) {
	actor, g, err := c.scopeActor(ctx, actor, r.GroupID, false)
	if err != nil {
		return Preview{}, err
	}
	if err = checkBackends(g, r.Backends); err != nil {
		return Preview{}, err
	}
	if len(r.Backends) > 0 {
		r.Backends, err = c.authorizeBackends(ctx, actor, g, r.Backends)
		if err != nil {
			return Preview{}, err
		}
	}
	if r.DraftID != "" {
		old, task, err := c.loadDraft(ctx, actor, r.DraftID)
		if err != nil {
			return Preview{}, err
		}
		if task != "" || old.Preview.Revision != r.Revision || old.Request.GroupID != r.GroupID {
			return Preview{}, requestError(CodeConflict, "draft has changed; open the current preview")
		}
		if r.Input.Value == "" {
			r.Input = old.Request.Input
		}
		if r.ContinuationID != "" && r.ContinuationID != old.Request.ContinuationID {
			return Preview{}, requestError(CodeInvalid, "draft origin cannot change")
		}
		r.ContinuationID = old.Request.ContinuationID
		rule, retry = old.RuleID, old.RetryOf
	}
	if r.Input.Value == "" {
		return Preview{}, requestError(CodeInvalid, "input required")
	}
	if err := r.Filter.Validate(); err != nil {
		return Preview{}, requestError(CodeInvalid, "invalid filter: %s", err.Error())
	}
	report, candidates := c.runImportWithCandidates(ctx, r.Input, r.Filter)
	nodes, err := filterSelectedNodes(report.Nodes, r.SelectedNodeIDs)
	if err != nil {
		return Preview{}, err
	}
	filtered := report.Filtered
	if len(r.SelectedNodeIDs) > 0 {
		filtered = len(nodes)
	}
	d := draftSnapshot{Request: r, Nodes: nodes, Resolver: report.Resolver, ImportWarnings: slices.Clone(report.Warnings), RuleID: rule, RetryOf: retry}
	d.Preview = Preview{Input: redactedInput(r.Input, model.InputKind(report.Kind)), Recognized: report.Recognized, Valid: report.Valid, Filtered: filtered,
		Failures: report.Failures, Invalid: report.Invalid, Warnings: report.Warnings, Duplicates: report.Duplicates, GroupID: r.GroupID, Filter: r.Filter, SelectedBackends: r.Backends, PerNodeLimit: r.PerNodeLimit, SubscriptionInfo: report.SubInfo}
	for _, node := range nodes {
		d.Preview.Nodes = append(d.Preview.Nodes, NodeInfo{InstanceID: node.InstanceID, Name: node.Name, Protocol: node.Protocol, Source: node.Source})
	}
	d.Preview.Candidates = candidates
	if err := c.materialize(ctx, actor, g, &d); err != nil {
		return Preview{}, err
	}
	if r.DraftID == "" {
		d.Preview.DraftID = newID("draft")
		d.Preview.Revision = 1
	} else {
		d.Preview.DraftID = r.DraftID
		d.Preview.Revision = r.Revision + 1
	}
	err = c.storeDraft(ctx, actor, &d, r.Revision)
	if err == nil {
		err = c.store.db.QueryRowContext(ctx, "SELECT number FROM drafts_links WHERE resource=?", d.Preview.DraftID).Scan(&d.Preview.DraftNumber)
	}
	return publicPreview(d.Preview), err
}

func (c *Controller) materialize(ctx context.Context, actor string, g Group, d *draftSnapshot) error {
	r := d.Request
	p := &d.Preview
	if r.Params != nil && r.Params.Diagnostic != "" {
		r.Items = diagnosticItems(r.Params.Diagnostic, r.Items)
		if r.DiagnosticVersions != nil && len(r.DiagnosticVersions) != len(r.Backends) {
			return diagnosticChanged()
		}
		if len(r.Backends) == 0 {
			return requestError(CodeInvalid, "select a diagnostic backend")
		}
	}
	admin := c.actorIsAdmin(ctx, actor)
	ids := r.Backends
	if len(ids) == 0 && r.GroupID != "" {
		// A hidden backend in the allocation is not part of a non-administrator's scope.
		ids = nil
		for _, id := range g.Policy.Backends {
			// A load error keeps the ID so backendViewsFor reports it as before.
			if b, lErr := c.store.loadBackend(id); lErr != nil || admin || !b.Hidden {
				ids = append(ids, id)
			}
		}
	}
	var err error
	if r.GroupID != "" && len(ids) == 0 {
		p.Backends = []BackendView{}
	} else {
		p.Backends, err = c.backendViewsFor(ctx, ids)
		if err != nil {
			return err
		}
		p.Backends = visibleViews(p.Backends, admin)
	}
	if g.ID != "" && len(ids) == 0 {
		p.Selection, p.Unavailable = model.ItemSelection{}, slices.Clone(r.Items)
	} else {
		p.Selection, p.Unavailable, err = c.buildVisibleSelection(ctx, r.Items, ids, admin)
	}
	if err != nil {
		return err
	}
	if r.Params != nil && diagnostics.Route(r.Params.Diagnostic) {
		item := model.TestItem{ID: engine.ItemDiagnostic, Label: "MTR", Enabled: true, Kind: model.MetricTopology, Unit: model.UnitText, Category: engine.CategoryTopology}
		if strings.HasPrefix(r.Params.Diagnostic, "trace_") {
			item.Label = "Traceroute"
		}
		p.Selection.Offered = []model.TestItem{item}
		p.Selection.Selected = []string{engine.ItemDiagnostic}
		p.Unavailable = nil
	}
	p.BackendItems = make(map[string]map[string]string, len(p.Backends))
	for _, backend := range p.Backends {
		items := make(map[string]string, len(p.Selection.Offered))
		local := model.ItemSelection{}
		// Remote backends decide item support themselves; local and agent
		// backends use the targets and custom probes pushed by control.
		decidesRemotely := backend.Kind == model.BackendRemote
		if !decidesRemotely && backend.State != model.BackendOffline {
			local, _, err = c.buildSelection(ctx, r.Items, []string{backend.ID})
			if err != nil {
				return err
			}
		}
		for _, item := range p.Selection.Offered {
			status := "unavailable"
			if item.Enabled && backend.State != model.BackendOffline {
				if item.ID == engine.ItemDiagnostic {
					status = "available"
				} else if decidesRemotely {
					status = "unknown"
				} else if offered, ok := local.Item(item.ID); ok && offered.Enabled {
					status = "available"
				}
			}
			items[item.ID] = status
		}
		p.BackendItems[backend.ID] = items
	}
	p.Params = Params{}
	explicitLatencySamples := false
	if r.Params != nil {
		p.Params = *r.Params
		explicitLatencySamples = r.Params.LatencySamples > 0
	}
	// Durations stay as requested: zero means each backend's own default.
	if err = validateParams(p.Params); err != nil {
		return err
	}
	if err = c.checkConcurrency(ctx, g, p.Params, r.Backends); err != nil {
		return err
	}
	p.Params = normalizedParams(p.Params)
	speed, err := loadSpeedSettings(ctx, c.store.reader())
	if err != nil {
		return err
	}
	koipyOpts := c.koipySlaveOptions(ctx)
	// Report every backend in scope so a client can show the limit of any
	// selection it is about to make.
	p.BackendSpeed = nil
	scope, err := c.store.listBackends()
	if err != nil {
		return err
	}
	for _, b := range scope {
		if r.GroupID != "" && !slices.Contains(g.Policy.Backends, b.ID) {
			continue
		}
		if b.Hidden && !admin {
			continue
		}
		if speedConfigurable(b.Kind) {
			if p.BackendSpeed == nil {
				p.BackendSpeed = map[string]SpeedEffective{}
			}
			p.BackendSpeed[b.ID] = effectiveSpeedForBackend(speed, b, koipyOpts)
		}
	}
	if r.PerNodeLimit != nil && (r.PerNodeLimit.DownloadBytes < 0 || r.PerNodeLimit.UploadBytes < 0) {
		return requestError(CodeInvalid, "payload limits must be non-negative")
	}
	limits := g.Policy.Limits
	if r.GroupID == "" {
		limits, err = personalLimits(ctx, c.store.reader(), actor)
		if err != nil {
			return err
		}
	}
	p.Usage, err = readUsage(ctx, c.store.reader(), c.now(), actor, r.GroupID, limits, false)
	if err != nil {
		return err
	}
	d.BackendLimits, err = loadBackendLimits(ctx, c.store.reader(), quotaScopeKey(actor, r.GroupID), r.Backends)
	if err != nil {
		return err
	}
	down, up := slices.Contains(p.Selection.Selected, engine.ItemDownload), slices.Contains(p.Selection.Selected, engine.ItemUpload)
	d.Strict = false
	p.Estimate = GroupLimits{}
	if len(d.Nodes) > 0 && len(p.Selection.Selected) > 0 {
		p.Estimate.Tasks = 1
	}
	d.Caps = make(map[string]backendBudget)
	p.Restrictions = nil
	p.Warnings = slices.Clone(d.ImportWarnings)
	digest := sha256.New()
	for _, id := range r.Backends {
		b, err := c.store.loadBackend(id)
		if err != nil {
			return err
		}
		info := struct {
			ID            string
			State         model.BackendState
			Kind          model.BackendKind
			Address       string
			Targets       []engine.Target
			BaseURL       string
			MaxConcurrent int
		}{b.ID, b.State, b.Kind, b.Address, b.Targets, b.BaseURL, b.MaxConcurrentNodes}
		if err = json.NewEncoder(digest).Encode(info); err != nil {
			return err
		}
		var frozen *FrozenSpeed
		if speedConfigurable(b.Kind) {
			f, e := effectiveSpeedForBackend(speed, b, koipyOpts).freeze(p.Params, b)
			if e != nil {
				return e
			}
			frozen = &f
		}
		// A remote backend with no item catalog may execute the direction.
		// Only a known unavailable item can be removed from its reservation.
		backendDown := down && p.BackendItems[id][engine.ItemDownload] != "unavailable"
		backendUp := up && p.BackendItems[id][engine.ItemUpload] != "unavailable"
		cap := model.PayloadBytes{}
		if backendDown {
			cap.DownloadBytes = engine.DefaultDownloadBytes
		}
		if backendUp {
			cap.UploadBytes = engine.DefaultUploadBytes
		}
		var maxDownloadCap, maxUploadCap int64
		for _, target := range b.Targets {
			if !target.ValidURL() && !engine.IsDynamicSpeedURL(target.URL) {
				continue
			}
			switch {
			case backendDown && target.Purpose == engine.PurposeDownload:
				sz := target.SizeBytes
				if sz <= 0 {
					sz = engine.DefaultDownloadBytes
				}
				if sz > maxDownloadCap {
					maxDownloadCap = sz
				}
			case backendUp && target.Purpose == engine.PurposeUpload:
				sz := target.SizeBytes
				if sz <= 0 {
					sz = engine.DefaultUploadBytes
				}
				if sz > maxUploadCap {
					maxUploadCap = sz
				}
			}
		}
		if backendDown && maxDownloadCap > 0 {
			cap.DownloadBytes = maxDownloadCap
		}
		if backendUp && maxUploadCap > 0 {
			cap.UploadBytes = maxUploadCap
		}
		if r.PerNodeLimit != nil {
			cap.UploadBytes = min(cap.UploadBytes, r.PerNodeLimit.UploadBytes)
			cap.DownloadBytes = min(cap.DownloadBytes, r.PerNodeLimit.DownloadBytes)
		}
		if len(d.Nodes) > 0 {
			n := int64(len(d.Nodes))
			if cap.UploadBytes > (math.MaxInt64-p.Estimate.UploadBytes)/n || cap.DownloadBytes > (math.MaxInt64-p.Estimate.DownloadBytes)/n {
				return requestError(CodeInvalid, "payload limit is too large")
			}
			p.Estimate.UploadBytes += n * cap.UploadBytes
			p.Estimate.DownloadBytes += n * cap.DownloadBytes
		}
		transfer := cap.DownloadBytes > 0 || cap.UploadBytes > 0
		// A koipy slave returns rates, not exact payload bytes. A group can
		// use it only when the measured directions have unlimited budgets.
		// Any finite byte limit that applies here (space, backend total or
		// space-by-backend) requires exact metering.
		bl := d.BackendLimits[id]
		backendBytes := (cap.DownloadBytes > 0 && (bl.Total.DownloadBytes >= 0 || bl.Scope.DownloadBytes >= 0)) || (cap.UploadBytes > 0 && (bl.Total.UploadBytes >= 0 || bl.Scope.UploadBytes >= 0))
		requireMetering := transfer && (r.PerNodeLimit != nil || (r.GroupID != "" && b.Kind != model.BackendMiaoSpeed) || (cap.DownloadBytes > 0 && limits.DownloadBytes >= 0) || (cap.UploadBytes > 0 && limits.UploadBytes >= 0) || backendBytes)
		d.Strict = d.Strict || requireMetering
		estimate := GroupLimits{Tasks: p.Estimate.Tasks}
		if n := int64(len(d.Nodes)); n > 0 {
			estimate.UploadBytes, estimate.DownloadBytes = n*cap.UploadBytes, n*cap.DownloadBytes
		}
		var unsupported []string
		if len(p.Selection.Selected) > 0 || len(p.Unavailable) > 0 {
			var (
				avail map[string]model.TestItem
				known bool
			)
			if b.Kind != model.BackendRemote {
				avail, known = c.backendItemAvailability([]string{b.ID})
			}
			for _, itemID := range p.Selection.Selected {
				if b.Kind != model.BackendRemote && known && itemID != engine.ItemDiagnostic {
					if it, ok := avail[itemID]; !ok || !it.Enabled {
						unsupported = append(unsupported, itemID)
					}
				}
			}
			for _, itemID := range p.Unavailable {
				if !slices.Contains(unsupported, itemID) {
					unsupported = append(unsupported, itemID)
				}
			}
		}
		d.Caps[id] = backendBudget{
			PayloadBytes:                cap,
			RequireMetering:             &requireMetering,
			Estimate:                    &estimate,
			Speed:                       frozen,
			UnsupportedItems:            unsupported,
			PreserveSlaveLatencySamples: b.Kind == model.BackendMiaoSpeed && !explicitLatencySamples,
		}
		resolverActive := d.Resolver.Active() && len(d.Nodes) > 0
		multiThreadActive := speedConfigurable(b.Kind) && frozen != nil && ((cap.DownloadBytes > 0 && frozen.DownloadThreads > 1) || (cap.UploadBytes > 0 && frozen.UploadThreads > 1))
		if transfer || resolverActive || p.Params.Diagnostic != "" {
			exec, release, e := c.acquire(b)
			if e == nil {
				defer release()
			}
			m, ok := exec.(worker.ManagedExecutor)
			caps := worker.Capabilities{}
			if ok && e == nil {
				if p.Params.Diagnostic != "" && r.DiagnosticVersions != nil {
					// A catalog cache hit cannot establish that a probe still has the
					// same binding. Re-read capabilities at preview and admission.
					timeout, cancel := context.WithTimeout(ctx, 3*time.Second)
					caps, e = m.Capabilities(timeout)
					cancel()
					if e == nil {
						c.setCachedCapabilities(b, caps)
					}
				} else {
					caps, e = c.backendCapabilities(ctx, b, m)
				}
			}
			if mode := p.Params.Diagnostic; mode != "" {
				policy, present := c.diagnosticPolicy(ctx, id)
				if !present || e != nil || caps.Diagnostics == nil || !caps.Diagnostics.Available {
					if r.DiagnosticVersions != nil {
						return diagnosticChanged()
					}
					return requestError(CodeInvalid, "diagnostics unavailable on selected backend")
				}
				exitCap, exitOnline := c.diagnosticExitCap(ctx, policy.Probe)
				offer := c.diagnosticOffer(ctx, id, policy, *caps.Diagnostics, p.BackendSpeed[id], p.BackendItems[id])
				if r.DiagnosticVersions != nil && r.DiagnosticVersions[id] != offer.Version {
					return diagnosticChanged()
				}
				for i := range p.Backends {
					if p.Backends[i].ID == id {
						p.Backends[i].Diagnostics = &offer
					}
				}
				for _, item := range diagnosticItems(mode, r.Items) {
					if p.BackendItems[id][item] == "unavailable" {
						return requestError(CodeItemDisabled, "required diagnostic item unavailable")
					}
				}
				if err := validateDiagnostic(policy, *caps.Diagnostics, exitCap, exitOnline, mode, d.Nodes, p.Selection.Selected); err != nil {
					return err
				}
				budget := d.Caps[id]
				budget.Diagnostic, err = freezeDiagnostic(ctx, policy, mode, d.Nodes, d.Resolver)
				if err != nil {
					return err
				}
				d.Caps[id] = budget
				if err := json.NewEncoder(digest).Encode([]any{policy, budget.Diagnostic}); err != nil {
					return err
				}
			}
			// Only a backend that answered can be called outdated; an
			// unreachable one is reported by dispatch instead.
			if resolverActive && e == nil && !caps.SubscriptionDNS {
				if warning := subscriptionDNSUnsupportedWarning(b.Name); !slices.Contains(p.Warnings, warning) {
					p.Warnings = append(p.Warnings, warning)
				}
			}
			if multiThreadActive && e == nil && !caps.MultiThreadSpeed {
				if warning := multiThreadUnsupportedWarning(b.Name); !slices.Contains(p.Warnings, warning) {
					p.Warnings = append(p.Warnings, warning)
				}
			}
			if !transfer {
				continue
			}
			if requireMetering && (!ok || e != nil || !caps.Durable || !caps.Metered || !caps.Cancellation) {
				p.Restrictions = append(p.Restrictions, b.Name+" 暂时不能执行限额测速。请选择其他执行位置，或改做轻量检查。")
			} else if !requireMetering && (!ok || e != nil || !caps.Metered || !caps.Cancellation) {
				warning := b.Name + " 使用旧版执行器，测速流量可能无法统计，开始后也可能无法中止。"
				if !slices.Contains(p.Warnings, warning) {
					p.Warnings = append(p.Warnings, warning)
				}
			}
		}
	}
	if p.Params.Diagnostic != "" {
		p.Params.DiagnosticRevision = c.diagnosticRevision(ctx, r.Backends)
	}
	if err = json.NewEncoder(digest).Encode(p.Selection); err != nil {
		return err
	}
	scripts, err := c.store.listScripts()
	if err != nil {
		return err
	}
	for _, s := range frozenScripts(scripts, p.Selection) {
		fmt.Fprintln(digest, s.Source)
	}
	if probes, pErr := c.LoadStoredCustomProbes(ctx); pErr == nil {
		if frozen := frozenCustomProbes(probes, p.Selection); len(frozen) > 0 {
			if err = json.NewEncoder(digest).Encode(frozen); err != nil {
				return err
			}
		}
	}
	if err = json.NewEncoder(digest).Encode([]any{p.BackendItems, d.Caps, p.Restrictions, p.Warnings, d.Strict, limits, d.BackendLimits}); err != nil {
		return err
	}
	selected := make([]BackendView, 0, len(r.Backends))
	for _, b := range p.Backends {
		if slices.Contains(r.Backends, b.ID) {
			selected = append(selected, b)
		}
	}
	_, adminErr := c.requireAdmin(actor)
	if p.Usage.Backends, err = backendQuotaViews(ctx, c.store.reader(), c.now(), actor, r.GroupID, selected, d.BackendLimits, adminErr == nil); err != nil {
		return err
	}
	d.Stamp = hex.EncodeToString(digest.Sum(nil))
	return nil
}

func (c *Controller) storeDraft(ctx context.Context, actor string, d *draftSnapshot, previous int) error {
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	expires := c.now().Add(draftLife).Unix()
	if previous == 0 {
		if _, err = c.store.db.ExecContext(ctx, "DELETE FROM drafts WHERE expires<=?", c.now().Unix()); err != nil {
			return err
		}
		_, err = c.store.db.ExecContext(ctx, "INSERT INTO drafts(id,actor,revision,snapshot,expires) VALUES(?,?,?,?,?)", d.Preview.DraftID, actor, d.Preview.Revision, string(raw), expires)
		return err
	}
	res, err := c.store.db.ExecContext(ctx, "UPDATE drafts SET revision=?,snapshot=?,expires=? WHERE id=? AND actor=? AND revision=? AND task_id=''", d.Preview.Revision, string(raw), expires, d.Preview.DraftID, actor, previous)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return requestError(CodeConflict, "draft already changed or confirmed")
	}
	return err
}

func (c *Controller) loadDraft(ctx context.Context, actor, id string) (draftSnapshot, string, error) {
	var d draftSnapshot
	var data, task string
	err := c.store.reader().QueryRowContext(ctx, "SELECT snapshot,task_id FROM drafts WHERE id=? AND actor=? AND expires>?", id, actor, c.now().Unix()).Scan(&data, &task)
	if errors.Is(err, sql.ErrNoRows) {
		return d, "", notFound("draft has expired or is unavailable")
	}
	if err != nil {
		return d, "", err
	}
	err = json.Unmarshal([]byte(data), &d)
	return d, task, err
}

func (c *Controller) Draft(ctx context.Context, actor, id string) (Preview, error) {
	if validTelegramID(actor) {
		var e error
		actor, e = c.ResolveTelegram(ctx, actor)
		if e != nil {
			return Preview{}, e
		}
	}
	d, _, err := c.loadDraft(ctx, actor, id)
	if err != nil {
		return Preview{}, err
	}
	if _, _, err = c.scopeActor(ctx, actor, d.Request.GroupID, false); err != nil {
		return Preview{}, err
	}
	return c.viewerPreview(ctx, actor, d.Preview)
}

// viewerPreview prepares a stored preview for its viewer: hidden backends are
// removed for non-administrators, then names and addresses are masked.
func (c *Controller) viewerPreview(ctx context.Context, actor string, p Preview) (Preview, error) {
	if !c.actorIsAdmin(ctx, actor) {
		var err error
		if p, err = c.hideFromPreview(p); err != nil {
			return Preview{}, err
		}
	}
	return publicPreview(p), nil
}

// ContinuationDraft resumes the newest unconfirmed draft for this actor and launch.
func (c *Controller) ContinuationDraft(ctx context.Context, actor, continuationID string) (Preview, error) {
	if continuationID == "" {
		return Preview{}, notFound("draft unavailable")
	}
	if validTelegramID(actor) {
		var err error
		actor, err = c.ResolveTelegram(ctx, actor)
		if err != nil {
			return Preview{}, err
		}
	}
	var raw string
	err := c.store.reader().QueryRowContext(ctx, `SELECT snapshot FROM drafts WHERE actor=? AND expires>? AND task_id=''
        AND json_extract(snapshot,'$.Request.continuation_id')=? ORDER BY expires DESC,rowid DESC LIMIT 1`,
		actor, c.now().Unix(), continuationID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return Preview{}, notFound("draft unavailable")
	}
	if err != nil {
		return Preview{}, err
	}
	var d draftSnapshot
	if err = json.Unmarshal([]byte(raw), &d); err != nil {
		return Preview{}, err
	}
	if _, _, err = c.scopeActor(ctx, actor, d.Request.GroupID, false); err != nil {
		return Preview{}, err
	}
	return c.viewerPreview(ctx, actor, d.Preview)
}

func (c *Controller) submit(ctx context.Context, actor string, req SubmitRequest, retry string) (model.TaskStatus, error) {
	if req.DraftID != "" {
		return c.confirmWithVersions(ctx, actor, req.DraftID, req.Revision, false, req.Ephemeral, req.DiagnosticVersions, req.SubscriptionID)
	}
	return c.submitDirect(ctx, actor, req, retry, true)
}

func directDiagnosticsFromPreview(p Preview) DirectLaunchDiagnostics {
	pub := publicPreview(p)
	var offline []string
	for _, b := range pub.Backends {
		if b.State == model.BackendOffline && slices.Contains(pub.SelectedBackends, b.ID) {
			offline = append(offline, b.ID)
		}
	}
	return DirectLaunchDiagnostics{
		Failures:     pub.Failures,
		Invalid:      pub.Invalid,
		Unavailable:  pub.Unavailable,
		Restrictions: pub.Restrictions,
		Warnings:     pub.Warnings,
		Recognized:   pub.Recognized,
		Valid:        pub.Valid,
		Filtered:     pub.Filtered,
		Backends:     pub.Backends,
		Offline:      offline,
	}
}

// submitDirect performs single-pass atomic task admission without writing a
// throwaway draft row. When req.Direct is true, omitted backends automatically
// fall back to the user's preferred or scope-default online backends, and empty
// nodes, all-offline backends, unavailable items, capability restrictions,
// parameter errors or quota failures return structured diagnostics in place
// without creating an empty task or reserving quota.
func (c *Controller) submitDirect(ctx context.Context, actor string, req SubmitRequest, retry string, expandRule bool) (model.TaskStatus, error) {
	return c.submitDirectWithNodes(ctx, actor, req, retry, expandRule, nil, nil, nil)
}

func (c *Controller) submitDirectWithNodes(ctx context.Context, actor string, req SubmitRequest, retry string, expandRule bool, snapshotNodes []model.ProxyNode, snapshotInput *model.InputSpec, snapshotResolver *model.ResolverProfile) (model.TaskStatus, error) {
	var none model.TaskStatus
	if expandRule && req.Direct && strings.TrimSpace(req.RuleID) != "" && retry == "" {
		rule, err := c.visibleRule(ctx, actor, req.RuleID)
		if err != nil {
			return none, err
		}
		if req.GroupID == "" {
			req.GroupID = rule.GroupID
		}
		if req.Filter.Empty() {
			req.Filter = rule.Filter
		}
		if req.Items == nil {
			req.Items = rule.Items
		}
		if len(req.Backends) == 0 {
			req.Backends = rule.Backends
		}
		if req.Params == nil {
			p := rule.Params
			if p.SortBy == "" && rule.SortBy != "" {
				p.SortBy = rule.SortBy
			}
			req.Params = &p
		}
		if req.PerNodeLimit == nil {
			req.PerNodeLimit = rule.PerNodeLimit
		}
	}

	canonicalActor, g, err := c.scopeActor(ctx, actor, req.GroupID, false)
	if err != nil && isScheduledGroupExecution(ctx, req.GroupID) && errors.Is(err, ErrMembershipUnavailable) {
		canonicalActor = actor
		if validTelegramID(canonicalActor) {
			if resolved, rErr := c.ResolveTelegram(ctx, canonicalActor); rErr == nil {
				canonicalActor = resolved
			}
		}
		if persisted, gErr := c.Group(ctx, req.GroupID); gErr == nil {
			if persisted.Enabled && persisted.Policy.Enabled && (persisted.Policy.SchedulesEnabled == nil || *persisted.Policy.SchedulesEnabled) {
				g = persisted
				err = nil
			} else {
				err = requestError(CodeForbidden, "group is disabled")
			}
		} else {
			err = gErr
		}
	}
	if err == nil && isScheduledGroupExecution(ctx, req.GroupID) && g.Policy.SchedulesEnabled != nil && !*g.Policy.SchedulesEnabled {
		err = requestError(CodeForbidden, "scheduled inspections are disabled in this scope")
	}
	if err != nil {
		return none, err
	}
	if subID := strings.TrimSpace(req.SubscriptionID); subID != "" && req.ScheduleID == "" {
		requireEdit := !isTrustedSubscriptionRun(ctx, subID)
		subRow, _, _, _, sErr := c.authorizeSubscription(ctx, canonicalActor, subID, requireEdit)
		if sErr != nil {
			return none, sErr
		}
		if subRow.sub.GroupID != req.GroupID {
			return none, requestError(CodeForbidden, "subscription belongs to a different space")
		}
		req.SubscriptionID = subRow.sub.ID
	}
	if err := req.Filter.Validate(); err != nil {
		return none, requestError(CodeInvalid, "invalid filter: %s", err.Error())
	}
	if len(snapshotNodes) == 0 && strings.TrimSpace(req.Input.Value) == "" {
		return none, requestError(CodeInvalid, "input required")
	}

	if req.Direct && len(req.Backends) == 0 {
		admin := c.actorIsAdmin(ctx, canonicalActor)
		var pinned []string
		if req.GroupID != "" {
			pinned = g.Policy.DefaultBackends
		} else {
			prefs, pErr := c.loadUserPreferencesByID(ctx, canonicalActor)
			if pErr != nil {
				return none, pErr
			}
			if !admin {
				if prefs, pErr = c.hideFromPreferences(prefs); pErr != nil {
					return none, pErr
				}
			}
			pinned = prefs.DefaultBackends
		}
		taskSettings, tsErr := loadTaskSettings(ctx, c.store.reader())
		if tsErr != nil {
			return none, tsErr
		}
		visible, vErr := c.scopedBackendsFor(ctx, req.GroupID, g, admin)
		if vErr != nil {
			return none, vErr
		}
		defaults, _, mode := resolveDefaultBackends(visible, pinned, taskSettings.MaxBackends)
		if len(defaults) == 0 {
			if mode == BackendSelectionManualRequired {
				return none, &RequestError{
					Code:    CodeInvalid,
					Message: "multiple backends are online; please select a backend explicitly",
					Details: DirectLaunchDiagnostics{Backends: visible},
				}
			}
			var offline []string
			for _, b := range visible {
				if b.State == model.BackendOffline {
					offline = append(offline, b.ID)
				}
			}
			return none, &RequestError{
				Code:    CodeBackendOffline,
				Message: "no online backend available in this scope",
				Details: DirectLaunchDiagnostics{Backends: visible, Offline: offline},
			}
		}
		req.Backends = defaults
	}
	req.Backends, err = c.authorizeBackends(ctx, canonicalActor, g, req.Backends)
	if err != nil {
		return none, err
	}

	previewReq := PreviewRequest{
		DiagnosticVersions: req.DiagnosticVersions,
		GroupID:            req.GroupID,
		ContinuationID:     req.ContinuationID,
		PerNodeLimit:       req.PerNodeLimit,
		Params:             req.Params,
		Input:              req.Input,
		Filter:             req.Filter,
		SelectedNodeIDs:    req.SelectedNodeIDs,
		Items:              req.Items,
		RequiredItems:      req.RequiredItems,
		Backends:           req.Backends,
	}
	var d draftSnapshot
	if len(snapshotNodes) > 0 {
		nodes, err := filterSelectedNodes(slices.Clone(snapshotNodes), req.SelectedNodeIDs)
		if err != nil {
			return none, err
		}
		inRef := redactedInput(req.Input, req.Input.Kind)
		if snapshotInput != nil {
			inRef = *snapshotInput
		}
		d = draftSnapshot{
			Request:  previewReq,
			Nodes:    nodes,
			Resolver: snapshotResolver.Clone(),
			RuleID:   req.RuleID,
			RetryOf:  retry,
		}
		d.Preview = Preview{
			Input:            inRef,
			Recognized:       len(snapshotNodes),
			Valid:            len(snapshotNodes),
			Filtered:         len(nodes),
			GroupID:          req.GroupID,
			Filter:           req.Filter,
			SelectedBackends: req.Backends,
			PerNodeLimit:     req.PerNodeLimit,
		}
		for _, node := range nodes {
			d.Preview.Nodes = append(d.Preview.Nodes, NodeInfo{
				InstanceID: node.InstanceID, Name: node.Name, Protocol: node.Protocol, Source: node.Source,
			})
		}
	} else {
		importReport := c.runImport(ctx, req.Input, req.Filter)
		nodes, err := filterSelectedNodes(importReport.Nodes, req.SelectedNodeIDs)
		if err != nil {
			return none, err
		}
		filtered := importReport.Filtered
		if len(req.SelectedNodeIDs) > 0 {
			filtered = len(nodes)
		}
		d = draftSnapshot{
			Request:        previewReq,
			Nodes:          nodes,
			Resolver:       importReport.Resolver,
			ImportWarnings: slices.Clone(importReport.Warnings),
			RuleID:         req.RuleID,
			RetryOf:        retry,
		}
		d.Preview = Preview{
			Input:            redactedInput(req.Input, model.InputKind(importReport.Kind)),
			Recognized:       importReport.Recognized,
			Valid:            importReport.Valid,
			Filtered:         filtered,
			Failures:         importReport.Failures,
			Invalid:          importReport.Invalid,
			Warnings:         importReport.Warnings,
			Duplicates:       importReport.Duplicates,
			GroupID:          req.GroupID,
			Filter:           req.Filter,
			SelectedBackends: req.Backends,
			PerNodeLimit:     req.PerNodeLimit,
			SubscriptionInfo: importReport.SubInfo,
		}
		for _, node := range nodes {
			d.Preview.Nodes = append(d.Preview.Nodes, NodeInfo{
				InstanceID: node.InstanceID, Name: node.Name, Protocol: node.Protocol, Source: node.Source,
			})
		}
	}

	// Configuration changes serialize with single-pass materialization and admission.
	c.configMu.RLock()
	defer c.configMu.RUnlock()
	if err := c.materialize(ctx, canonicalActor, g, &d); err != nil {
		return none, err
	}
	p := d.Preview
	reqMissing := missingRequiredItems(d.Request.RequiredItems, p.Selection.Selected)
	if req.Direct {
		diag := directDiagnosticsFromPreview(p)
		if len(p.Backends) == 0 || len(diag.Offline) == len(req.Backends) {
			return none, &RequestError{
				Code:    CodeBackendOffline,
				Message: "all selected backends are offline",
				Details: diag,
			}
		}
		if len(d.Nodes) == 0 {
			msg := "no usable nodes were imported"
			if p.Valid > 0 && p.Filtered == 0 {
				msg = "no nodes matched the configured filter"
			} else if len(p.Failures) > 0 && p.Failures[0].Message != "" {
				msg = importer.Redact(p.Failures[0].Message)
			}
			return none, &RequestError{Code: CodeInvalid, Message: msg, Details: diag}
		}
		if len(reqMissing) > 0 {
			diag.Unavailable = mergeUniqueStrings(diag.Unavailable, reqMissing)
			return none, &RequestError{Code: CodeItemDisabled, Message: "selected test item is not available", Details: diag}
		}
		if len(p.Selection.Selected) == 0 {
			if len(p.Unavailable) > 0 {
				return none, &RequestError{Code: CodeItemDisabled, Message: "selected test item is not available", Details: diag}
			}
			return none, &RequestError{Code: CodeInvalid, Message: "no test items selected", Details: diag}
		}
		if len(p.Restrictions) > 0 {
			return none, &RequestError{Code: CodeInvalid, Message: "backend capabilities do not support this budget", Details: diag}
		}
	} else {
		if len(reqMissing) > 0 {
			return none, &RequestError{Code: CodeItemDisabled, Message: "selected test item is not available", Details: mergeUniqueStrings(p.Unavailable, reqMissing)}
		}
		if len(p.Selection.Selected) == 0 {
			if len(p.Unavailable) > 0 {
				return none, &RequestError{Code: CodeItemDisabled, Message: "selected test item is not available", Details: p.Unavailable}
			}
			return none, requestError(CodeInvalid, "no test items selected")
		}
		if len(p.Restrictions) > 0 {
			return none, &RequestError{Code: CodeInvalid, Message: "backend capabilities do not support this budget", Details: p.Restrictions}
		}
	}

	if err := c.checkSubmitRateLimit(ctx, canonicalActor, p.GroupID); err != nil {
		return none, err
	}
	scripts, err := c.store.listScripts()
	if err != nil {
		return none, err
	}
	taskSelection := p.Selection
	if len(p.Unavailable) > 0 {
		taskSelection.Selected = mergeUniqueStrings(p.Selection.Selected, p.Unavailable)
	}
	now := c.now()
	taskID := newID("task")
	rec := &taskRecord{
		GroupID:        p.GroupID,
		RuleID:         d.RuleID,
		RetryOf:        d.RetryOf,
		SubscriptionID: req.SubscriptionID,
		ScheduleID:     req.ScheduleID,
		Params:         p.Params,
		Nodes:          d.Nodes,
		Resolver:       d.Resolver,
		Input:          d.Request.Input,
		Scripts:        frozenScripts(scripts, p.Selection),
		PerNodeLimit:   d.Request.PerNodeLimit,
		Task: model.Task{
			ID: taskID, UserID: canonicalActor, Input: p.Input, Filter: p.Filter,
			Items: taskSelection.Selected, Backends: p.SelectedBackends, Selection: taskSelection,
			State: model.TaskPending, CreatedAt: now, UpdatedAt: now,
			RecognizedNodes: p.Recognized, ValidNodes: p.Valid, FilteredNodes: p.Filtered,
		},
	}
	if len(d.Nodes) == 0 {
		rec.Task.State = model.TaskFailed
		rec.Task.Failure = importTaskFailure(&importer.Report{Failures: p.Failures}, taskID)
	}

	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return none, err
	}
	defer tx.Rollback()
	limits, err := recheckScope(ctx, tx, canonicalActor, g)
	if err != nil {
		return none, err
	}
	u, err := readUsage(ctx, tx, now, canonicalActor, p.GroupID, limits, false)
	if err != nil {
		return none, err
	}
	if res, left, over := exceededResource(p.Estimate, u.Remaining); over {
		return none, quotaExceeded("insufficient remaining quota for this scope", QuotaExceeded{LimitKind: QuotaLimitScope, Resource: res, Remaining: left})
	}
	names := make(map[string]string, len(p.Backends))
	for _, b := range p.Backends {
		names[b.ID] = b.Name
	}
	if err = admitBackendQuotas(ctx, tx, now, canonicalActor, p.GroupID, &d, names); err != nil {
		return none, err
	}
	if err = c.store.insertTask(tx, rec, now); err != nil {
		return none, err
	}
	if err = seedSkippedBackendMeasurements(tx, taskID, taskSelection, rec.Nodes, d.Caps, now); err != nil {
		return none, err
	}
	capJSON, err := json.Marshal(d.Caps)
	if err != nil {
		return none, err
	}
	requestLimit, err := json.Marshal(d.Request.PerNodeLimit)
	if err != nil {
		return none, err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO task_budget(task_id,period,cap_tasks,cap_up,cap_down,closed,strict,caps,requested_limit) VALUES(?,?,?,?,?,?,?,?,?)",
		taskID, u.Period, p.Estimate.Tasks, p.Estimate.UploadBytes, p.Estimate.DownloadBytes, rec.Task.State.Terminal(), d.Strict, string(capJSON), string(requestLimit)); err != nil {
		return none, err
	}
	if continuation := d.Request.ContinuationID; continuation != "" {
		c.store.policyMu.RLock()
		bind := c.continuationBinder
		c.store.policyMu.RUnlock()
		if bind == nil {
			return none, requestError(CodeForbidden, "Telegram continuation unavailable")
		}
		if err = bind(ctx, tx, canonicalActor, p.GroupID, continuation, taskID); err != nil {
			return none, err
		}
	}
	if err = tx.Commit(); err != nil {
		return none, err
	}
	isEphemeral := req.Ephemeral || c.RetentionDays(ctx) == 0
	var terminalSnap *terminalTaskSnapshot
	if rec.Task.State.Terminal() {
		terminalSnap = c.buildTerminalTaskSnapshot(rec, nil, isEphemeral)
	}
	if isEphemeral {
		c.markEphemeralPending(taskID)
		if rec.Task.State.Terminal() {
			unlock := c.lockTask(taskID)
			_ = c.finalizeEphemeralLocked(ctx, taskID)
			unlock()
			if terminalSnap != nil {
				c.dispatchTerminalObservation(ctx, terminalSnap)
			}
			if entry, ok := c.getEphemeral(taskID); ok {
				return entry.Status, nil
			}
		}
	} else if terminalSnap != nil {
		c.dispatchTerminalObservation(ctx, terminalSnap)
	}
	if rec.Task.State == model.TaskPending && c.cfg.AutoDispatch {
		c.enqueueTask(rec)
	}
	st := statusOf(rec)
	st.Ephemeral = isEphemeral
	if st.State == model.TaskPending {
		if pos, length := c.scheduler.queuePosition(taskID); pos > 0 {
			st.QueuePosition = pos
			st.QueueLength = length
		}
	}
	return st, nil
}

func (c *Controller) confirm(ctx context.Context, actor, id string, revision int, legacy bool, ephemeral bool) (model.TaskStatus, error) {
	return c.confirmWithVersions(ctx, actor, id, revision, legacy, ephemeral, nil, "")
}

func (c *Controller) confirmWithVersions(ctx context.Context, actor, id string, revision int, legacy bool, ephemeral bool, versions map[string]string, subscriptionID string) (model.TaskStatus, error) {
	var none model.TaskStatus
	if validTelegramID(actor) {
		var e error
		actor, e = c.ResolveTelegram(ctx, actor)
		if e != nil {
			return none, e
		}
	}
	d, task, err := c.loadDraft(ctx, actor, id)
	if err != nil {
		return none, err
	}
	actor, g, err := c.scopeActor(ctx, actor, d.Request.GroupID, false)
	if err != nil {
		return none, err
	}
	if revision != d.Preview.Revision {
		return none, requestError(CodeConflict, "draft changed; review the current preview")
	}
	if task != "" {
		return c.Status(ctx, actor, task)
	}
	if _, err = c.authorizeBackends(ctx, actor, g, d.Request.Backends); err != nil {
		return none, err
	}
	subscriptionID = strings.TrimSpace(subscriptionID)
	if subscriptionID != "" {
		requireEdit := !isTrustedSubscriptionRun(ctx, subscriptionID)
		subRow, _, _, _, sErr := c.authorizeSubscription(ctx, actor, subscriptionID, requireEdit)
		if sErr != nil {
			return none, sErr
		}
		if subRow.sub.GroupID != d.Request.GroupID {
			return none, requestError(CodeForbidden, "subscription belongs to a different space")
		}
		subscriptionID = subRow.sub.ID
	}
	// Configuration changes serialize with the last capability check and admission.
	c.configMu.RLock()
	defer c.configMu.RUnlock()
	if versions != nil && d.Preview.Params.Diagnostic != "" {
		if d.Request.DiagnosticVersions != nil && !maps.Equal(versions, d.Request.DiagnosticVersions) {
			return none, diagnosticChanged()
		}
		d.Request.DiagnosticVersions = versions
	}
	stamp := d.Stamp
	if err = c.materialize(ctx, actor, g, &d); err != nil {
		return none, err
	}
	if d.Stamp != stamp {
		d.Preview.Revision++
		if err = c.storeDraft(ctx, actor, &d, revision); err != nil {
			return none, err
		}
		return none, &RequestError{Code: CodeConflict, Message: "budget, backend or selection changed; review the new preview", Details: d.Preview}
	}
	p := d.Preview
	reqMissing := missingRequiredItems(d.Request.RequiredItems, p.Selection.Selected)
	if len(reqMissing) > 0 {
		return none, &RequestError{Code: CodeItemDisabled, Message: "selected test item is not available", Details: mergeUniqueStrings(p.Unavailable, reqMissing)}
	}
	if len(p.Selection.Selected) == 0 {
		if len(p.Unavailable) > 0 {
			return none, &RequestError{Code: CodeItemDisabled, Message: "selected test item is not available", Details: p.Unavailable}
		}
		return none, requestError(CodeInvalid, "no test items selected")
	}
	if len(p.Restrictions) > 0 {
		return none, &RequestError{Code: CodeInvalid, Message: "backend capabilities do not support this budget", Details: p.Restrictions}
	}
	if !legacy && len(d.Nodes) == 0 {
		return none, requestError(CodeInvalid, "no usable nodes in this preview")
	}
	if err := c.checkSubmitRateLimit(ctx, actor, p.GroupID); err != nil {
		return none, err
	}
	scripts, err := c.store.listScripts()
	if err != nil {
		return none, err
	}
	taskSelection := p.Selection
	if len(p.Unavailable) > 0 {
		taskSelection.Selected = mergeUniqueStrings(p.Selection.Selected, p.Unavailable)
	}
	now := c.now()
	taskID := newID("task")
	rec := &taskRecord{GroupID: p.GroupID, RuleID: d.RuleID, RetryOf: d.RetryOf, SubscriptionID: subscriptionID, Params: p.Params, Nodes: d.Nodes, Resolver: d.Resolver, Input: d.Request.Input, Scripts: frozenScripts(scripts, p.Selection), Task: model.Task{
		ID: taskID, UserID: actor, Input: p.Input, Filter: p.Filter, Items: taskSelection.Selected, Backends: p.SelectedBackends, Selection: taskSelection, State: model.TaskPending,
		CreatedAt: now, UpdatedAt: now, RecognizedNodes: p.Recognized, ValidNodes: p.Valid, FilteredNodes: p.Filtered}}
	if len(d.Nodes) == 0 {
		rec.Task.State = model.TaskFailed
		rec.Task.Failure = importTaskFailure(&importer.Report{Failures: p.Failures}, taskID)
	}
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return none, err
	}
	defer tx.Rollback()
	var current string
	var v int
	err = tx.QueryRowContext(ctx, "SELECT revision,task_id FROM drafts WHERE id=? AND actor=? AND expires>?", id, actor, now.Unix()).Scan(&v, &current)
	if err != nil || v != revision {
		return none, requestError(CodeConflict, "draft expired or changed")
	}
	if current != "" {
		tx.Rollback()
		return c.Status(ctx, actor, current)
	}
	limits, err := recheckScope(ctx, tx, actor, g)
	if err != nil {
		return none, err
	}
	if p.Usage.Limits != limits {
		return none, requestError(CodeConflict, "budget policy changed; refresh preview")
	}
	u, err := readUsage(ctx, tx, now, actor, p.GroupID, limits, false)
	if err != nil {
		return none, err
	}
	if res, left, over := exceededResource(p.Estimate, u.Remaining); over {
		return none, quotaExceeded("insufficient remaining quota for this scope", QuotaExceeded{LimitKind: QuotaLimitScope, Resource: res, Remaining: left})
	}
	names := make(map[string]string, len(p.Backends))
	for _, b := range p.Backends {
		names[b.ID] = b.Name
	}
	if err = admitBackendQuotas(ctx, tx, now, actor, p.GroupID, &d, names); err != nil {
		return none, err
	}
	if err = c.store.insertTask(tx, rec, now); err != nil {
		return none, err
	}
	// Keep the user's full selection visible in reports even when an item
	// cannot run on this backend. Unsupported items are pre-seeded as attempt=0
	// StatusUnsupported placeholders and never consume payload quota.
	if err = seedSkippedBackendMeasurements(tx, taskID, taskSelection, rec.Nodes, d.Caps, now); err != nil {
		return none, err
	}
	capJSON, err := json.Marshal(d.Caps)
	if err != nil {
		return none, err
	}
	requestLimit, err := json.Marshal(d.Request.PerNodeLimit)
	if err != nil {
		return none, err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO task_budget(task_id,period,cap_tasks,cap_up,cap_down,closed,strict,caps,requested_limit) VALUES(?,?,?,?,?,?,?,?,?)", taskID, u.Period, p.Estimate.Tasks, p.Estimate.UploadBytes, p.Estimate.DownloadBytes, rec.Task.State.Terminal(), d.Strict, string(capJSON), string(requestLimit)); err != nil {
		return none, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE drafts SET task_id=? WHERE id=?", taskID, id); err != nil {
		return none, err
	}
	if continuation := d.Request.ContinuationID; continuation != "" {
		c.store.policyMu.RLock()
		bind := c.continuationBinder
		c.store.policyMu.RUnlock()
		if bind == nil {
			return none, requestError(CodeForbidden, "Telegram continuation unavailable")
		}
		if err = bind(ctx, tx, actor, p.GroupID, continuation, taskID); err != nil {
			return none, err
		}
	}
	if err = tx.Commit(); err != nil {
		return none, err
	}
	isEphemeral := ephemeral || c.RetentionDays(ctx) == 0
	var terminalSnap *terminalTaskSnapshot
	if rec.Task.State.Terminal() {
		terminalSnap = c.buildTerminalTaskSnapshot(rec, nil, isEphemeral)
	}
	if isEphemeral {
		c.markEphemeralPending(taskID)
		if rec.Task.State.Terminal() {
			unlock := c.lockTask(taskID)
			_ = c.finalizeEphemeralLocked(ctx, taskID)
			unlock()
			if terminalSnap != nil {
				c.dispatchTerminalObservation(ctx, terminalSnap)
			}
			if entry, ok := c.getEphemeral(taskID); ok {
				return entry.Status, nil
			}
		}
	} else if terminalSnap != nil {
		c.dispatchTerminalObservation(ctx, terminalSnap)
	}
	if rec.Task.State == model.TaskPending && c.cfg.AutoDispatch {
		c.enqueueTask(rec)
	}
	st := statusOf(rec)
	st.Ephemeral = isEphemeral
	if st.State == model.TaskPending {
		if pos, length := c.scheduler.queuePosition(taskID); pos > 0 {
			st.QueuePosition = pos
			st.QueueLength = length
		}
	}
	return st, nil
}

func recheckScope(ctx context.Context, tx *sql.Tx, actor string, g Group) (GroupLimits, error) {
	if g.ID != "" {
		current, err := readGroup(tx.QueryRowContext(ctx, "SELECT allocation,policy FROM group_grants WHERE group_id=?", g.ID))
		if err != nil {
			return GroupLimits{}, err
		}
		a, _ := json.Marshal(g)
		b, _ := json.Marshal(current)
		if string(a) != string(b) {
			return GroupLimits{}, requestError(CodeConflict, "group authorization changed; refresh preview")
		}
		return current.Policy.Limits, nil
	}
	var allowed bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM users u WHERE u.id=? AND (u.role='admin' OR EXISTS(SELECT 1 FROM grants WHERE user_id=u.id)))", actor).Scan(&allowed); err != nil {
		return GroupLimits{}, err
	}
	if !allowed {
		return GroupLimits{}, requestError(CodeForbidden, "personal authorization revoked")
	}
	return personalLimits(ctx, tx, actor)
}

func filterSelectedNodes(nodes []model.ProxyNode, selectedIDs []string) ([]model.ProxyNode, error) {
	if len(selectedIDs) == 0 {
		return nodes, nil
	}
	want := make(map[string]struct{}, len(selectedIDs))
	for _, raw := range selectedIDs {
		if id := strings.TrimSpace(raw); id != "" {
			want[id] = struct{}{}
		}
	}
	if len(want) == 0 {
		return nil, requestError(CodeInvalid, "selected_node_ids matched no nodes")
	}
	out := make([]model.ProxyNode, 0, min(len(nodes), len(want)))
	seen := make(map[string]struct{}, len(want))
	for _, node := range nodes {
		if _, ok := want[node.InstanceID]; !ok {
			continue
		}
		if _, dup := seen[node.InstanceID]; dup {
			continue
		}
		seen[node.InstanceID] = struct{}{}
		out = append(out, node)
	}
	if len(out) == 0 {
		return nil, requestError(CodeInvalid, "selected_node_ids matched no nodes")
	}
	return out, nil
}

func missingRequiredItems(required, selected []string) []string {
	if len(required) == 0 {
		return nil
	}
	var missing []string
	seen := make(map[string]bool, len(required))
	for _, raw := range required {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if !slices.Contains(selected, id) {
			missing = append(missing, id)
		}
	}
	return missing
}

func mergeUniqueStrings(lists ...[]string) []string {
	var out []string
	seen := map[string]bool{}
	for _, list := range lists {
		for _, raw := range list {
			id := strings.TrimSpace(raw)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func seedSkippedBackendMeasurements(tx *sql.Tx, taskID string, selection model.ItemSelection, nodes []model.ProxyNode, caps map[string]backendBudget, now time.Time) error {
	for bid, cap := range caps {
		remaining, skippedUnsupported := projectBackendSelection(selection, cap.UnsupportedItems)
		_, skippedPayload := projectPayloadSelection(remaining, &cap.PayloadBytes)
		if len(skippedUnsupported) == 0 && len(skippedPayload) == 0 {
			continue
		}
		receipt := Receipt{TaskID: taskID, BackendID: bid}
		for _, id := range skippedUnsupported {
			item, _ := selection.Item(id)
			for _, node := range nodes {
				receipt.Measurements = append(receipt.Measurements, model.Measurement{
					NodeID: node.InstanceID, ItemID: id, Kind: item.Kind, Unit: item.Unit, Direction: item.Direction,
					Status: model.StatusUnsupported, Message: "当前后端不支持此检测项",
				})
			}
		}
		for _, id := range skippedPayload {
			item, _ := selection.Item(id)
			for _, node := range nodes {
				receipt.Measurements = append(receipt.Measurements, model.Measurement{
					NodeID: node.InstanceID, ItemID: id, Kind: item.Kind, Unit: item.Unit, Direction: item.Direction,
					Status: model.StatusSkipped, Message: "payload limit is zero",
				})
			}
		}
		if len(receipt.Measurements) > 0 {
			if err := applyMeasurements(tx, receipt, now); err != nil {
				return err
			}
		}
		if len(skippedUnsupported) > 0 {
			if err := addBackendNoticeTx(tx, taskID, bid, UnsupportedItemsNotice(skippedUnsupported)); err != nil {
				return err
			}
		}
	}
	return nil
}
