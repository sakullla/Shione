package control

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/diagnostics"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

func (c *Controller) diagnosticPolicy(ctx context.Context, id string) (diagnostics.Policy, bool) {
	var p diagnostics.Policy
	found, err := c.loadSettingJSON(ctx, "diagnostic:"+id, &p)
	return p, found && err == nil && p.Validate() == nil
}

func (c *Controller) diagnosticCaps(ctx context.Context, id string) (diagnostics.Capability, error) {
	b, e := c.store.loadBackend(id)
	if e != nil {
		return diagnostics.Capability{}, e
	}
	exec, release, e := c.acquire(b)
	if e != nil {
		return diagnostics.Capability{}, e
	}
	defer release()
	managed, ok := exec.(worker.ManagedExecutor)
	if !ok {
		return diagnostics.Capability{}, requestError(CodeInvalid, "unsupported worker")
	}
	caps, e := c.backendCapabilities(ctx, b, managed)
	if caps.Diagnostics == nil {
		return diagnostics.Capability{}, e
	}
	return *caps.Diagnostics, e
}

func (s *Server) diagnosticSettings(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
		return
	}
	c := s.ctrl
	ctx := r.Context()
	if _, err := c.requireAdmin(actor); err != nil {
		writeError(w, err)
		return
	}
	id := r.PathValue("backend")
	if _, err := c.store.loadBackend(id); err != nil {
		writeError(w, err)
		return
	}
	p, _ := c.diagnosticPolicy(ctx, id)
	if r.Method == http.MethodPut {
		p = diagnostics.Policy{}
		if !decode(w, r, &p) {
			return
		}
		if p.Enabled {
			if e := p.Validate(); e != nil {
				writeError(w, requestError(CodeInvalid, "%s", e))
				return
			}
		} else {
			p = diagnostics.Policy{}
		}
		p.Frozen = nil
		p.Revision = newID("policy")
		c.configMu.Lock()
		if _, err := c.store.loadBackend(id); err != nil {
			c.configMu.Unlock()
			writeError(w, err)
			return
		}
		e := c.saveSettingJSON(ctx, actor, "diagnostic:"+id, "settings.diagnostics", p)
		c.configMu.Unlock()
		if e != nil {
			writeError(w, e)
			return
		}
		c.invalidateCapabilities(id)
		c.store.bumpCatalogVersion()
	}
	caps, _ := c.diagnosticCaps(ctx, id)
	p.Revision = ""
	writeJSON(w, 200, map[string]any{"policy": p, "capabilities": caps})
}

// An offer is an optimistic concurrency check, never an authorization grant.
// Include the actual binding even if the operator reused its display alias.
func diagnosticOffer(id string, p diagnostics.Policy, caps diagnostics.Capability, speed SpeedEffective, items map[string]string) diagnostics.Offer {
	o := p.Offer(caps)
	defaults := (Params{}).Normalized()
	o.Defaults = &diagnostics.ApplicationBudget{
		LatencySamples: defaults.LatencySamples, TimeoutSeconds: defaults.TimeoutSeconds,
		SingleTimeoutSeconds: defaults.SingleTimeoutSeconds,
		DownloadSeconds:      speed.DefaultDownloadSeconds, UploadSeconds: speed.DefaultUploadSeconds,
	}
	for _, item := range []string{engine.ItemTCPPing, engine.ItemHTTP, engine.ItemDownload, engine.ItemUpload} {
		if items[item] == "unavailable" {
			o.UnavailableItems = append(o.UnavailableItems, item)
		}
	}
	h := sha256.New()
	json.NewEncoder(h).Encode([]any{id, p, caps.Versions[p.Probe], caps.Services[p.Probe][p.Target], o.Defaults})
	o.Version = fmt.Sprintf("%x", h.Sum(nil))
	return o
}

func diagnosticReviewRequired() error {
	return requestError(CodeConflict, "review diagnostic settings in node details before retesting")
}

func diagnosticChanged() error {
	return requestError(CodeConflict, "diagnostic settings changed; refresh and confirm again")
}

func diagnosticItems(mode string, selected []string) []string {
	switch {
	case diagnostics.Route(mode):
		return []string{engine.ItemDiagnostic}
	case mode == diagnostics.HTTP:
		return []string{engine.ItemHTTP}
	case mode == diagnostics.Stability:
		return []string{engine.ItemTCPPing}
	case mode == diagnostics.Loaded:
		items := []string{engine.ItemTCPPing}
		for _, id := range []string{engine.ItemDownload, engine.ItemUpload} {
			if slices.Contains(selected, id) {
				items = append(items, id)
			}
		}
		return items
	}
	return nil
}

func validateDiagnostic(p diagnostics.Policy, caps diagnostics.Capability, mode string, nodes []model.ProxyNode, items []string) error {
	if !diagnostics.Valid(mode) || !caps.Available || p.Validate() != nil || len(nodes) > p.MaxNodes {
		return requestError(CodeInvalid, "diagnostic unavailable or node limit exceeded")
	}
	required := diagnosticItems(mode, items)
	if mode == diagnostics.Loaded && len(required) < 2 {
		return requestError(CodeInvalid, "select download or upload for loaded latency")
	}
	for _, id := range required {
		if !slices.Contains(items, id) {
			return requestError(CodeInvalid, "required diagnostic item unavailable")
		}
	}
	if !diagnostics.Route(mode) {
		return nil
	}
	o := p.Offer(caps)
	if diagnostics.WantsExit(mode) && !o.Exit {
		return requestError(CodeInvalid, "exit probe unavailable")
	}
	if diagnostics.WantsEntry(mode) && !o.Entry {
		return requestError(CodeInvalid, "entry MTR unavailable")
	}
	if len(p.Entries) == 0 {
		return requestError(CodeForbidden, "no authorized entry")
	}
	for _, n := range nodes {
		if ip, e := netip.ParseAddr(strings.Trim(n.Server, "[]")); e == nil && !slices.Contains(p.Entries, ip.String()) {
			return requestError(CodeForbidden, "entry not authorized for diagnostics")
		}
	}
	return nil
}

func (c *Controller) diagnosticRevision(ctx context.Context, ids []string) string {
	h := sha256.New()
	list := slices.Clone(ids)
	slices.Sort(list)
	for _, id := range list {
		p, ok := c.diagnosticPolicy(ctx, id)
		if !ok {
			return ""
		}
		json.NewEncoder(h).Encode([]any{id, p})
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func (c *Controller) sameDiagnosticPolicies(ctx context.Context, ids []string, revision string) bool {
	return revision != "" && revision == c.diagnosticRevision(ctx, ids)
}

// Pin the selected candidate at confirmation. Never ask the controller to
// query arbitrary subscription nameservers. The worker must independently
// match this candidate using its own resolver before measuring.
func freezeDiagnostic(ctx context.Context, p diagnostics.Policy, caps diagnostics.Capability, mode string, nodes []model.ProxyNode, profile *model.ResolverProfile) (*diagnostics.Snapshot, error) {
	if !diagnostics.Route(mode) {
		return nil, nil
	}
	s := &diagnostics.Snapshot{Entries: map[string]string{}}
	if diagnostics.WantsExit(mode) {
		s.ProbeVersion = caps.Versions[p.Probe]
		s.TargetVersion = caps.Services[p.Probe][p.Target].Version
	}
	var resolver *engine.ServerResolver
	if profile.HostsEnabled() {
		resolver, _ = engine.NewServerResolver(&model.ResolverProfile{Hosts: profile.Hosts})
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for _, n := range nodes {
		host := n.Server
		var candidates []string
		if resolver != nil {
			pinned, entry, err := worker.PinNodeServer(ctx, resolver, profile.FakeIPRanges, n, 3*time.Second)
			if err != nil {
				return nil, requestError(CodeForbidden, "entry could not be confirmed")
			}
			host, candidates = entry.BatchServer(pinned.Server)
		}
		addr, ok := diagnostics.ResolveEntry(ctx, p, host, candidates)
		if !ok {
			return nil, requestError(CodeForbidden, "entry not authorized for diagnostics")
		}
		s.Entries[n.InstanceID] = addr
	}
	return s, nil
}

// Runtime availability can drop independently on either segment. A changed
// grant always invalidates the whole request, including journal replay.
func (c *Controller) permitDiagnostic(ctx context.Context, rec *taskRecord, req *worker.ExecRequest, caps diagnostics.Capability, frozen *diagnostics.Snapshot) bool {
	mode := req.Params.Diagnostic
	if mode == "" {
		return rec.Params.Diagnostic == ""
	}
	policy, ok := c.diagnosticPolicy(ctx, req.BackendID)
	if !ok || mode != rec.Params.Diagnostic || !caps.Available || !c.sameDiagnosticPolicies(ctx, rec.Task.Backends, req.Params.DiagnosticRevision) {
		return false
	}
	if diagnostics.Route(mode) {
		if frozen == nil {
			return false
		}
		for _, node := range req.Nodes {
			if !slices.Contains(policy.Entries, frozen.Entries[node.InstanceID]) {
				return false
			}
		}
		if diagnostics.WantsExit(mode) && (frozen.ProbeVersion == "" || frozen.TargetVersion == "") {
			return false
		}
		policy.Frozen = frozen
		policy.Geo = c.geo
	} else if validateDiagnostic(policy, caps, mode, req.Nodes, req.Selection.Selected) != nil {
		return false
	}
	req.DiagnosticPolicy = &policy
	return true
}

// Results can be shared by a whole group or served from a zero-retention
// cache. Never mutate an observation another reader may still be using.
func diagnosticProjection(result TaskResult, canExport bool) TaskResult {
	if canExport {
		return result
	}
	result.DiagnosticParams = nil
	cloned := false
	for i, m := range result.Measurements {
		if m.Diagnostic == nil {
			continue
		}
		if !cloned {
			result.Measurements = slices.Clone(result.Measurements)
			cloned = true
		}
		result.Measurements[i].Diagnostic = m.Diagnostic.Public()
	}
	return result
}
