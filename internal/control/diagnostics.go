package control

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/tideecho/tideecho/internal/diagnostics"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

// ProbeBackendOption describes a Shione backend/agent that can be selected
// directly in the Admin UI as an exit route probe without environment variables.
type ProbeBackendOption struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Kind      string   `json:"kind"`
	State     string   `json:"state"`
	Available bool     `json:"available"`
	MTR       bool     `json:"mtr"`
	Features  []string `json:"features,omitempty"`
	Reason    string   `json:"reason,omitempty"`
}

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
	if b.State == model.BackendOffline {
		return diagnostics.Capability{Reason: "worker_unreachable"}, requestError(CodeInvalid, "backend offline")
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

func (c *Controller) diagnosticExitCap(ctx context.Context, probeID string) (*diagnostics.Capability, bool) {
	probeID = strings.TrimSpace(probeID)
	if probeID == "" {
		return nil, false
	}
	b, err := c.store.loadBackend(probeID)
	if err != nil || b.Kind == model.BackendMiaoSpeed || b.State == model.BackendOffline {
		return nil, false
	}
	caps, err := c.diagnosticCaps(ctx, probeID)
	if err != nil {
		return nil, false
	}
	return &caps, true
}

func (c *Controller) probeBackendOptions(ctx context.Context) []ProbeBackendOption {
	backends, err := c.store.listBackends()
	if err != nil {
		return nil
	}
	out := make([]ProbeBackendOption, 0, len(backends))
	for _, b := range backends {
		if b.Kind == model.BackendMiaoSpeed {
			continue
		}
		opt := ProbeBackendOption{
			ID:    b.ID,
			Name:  b.Name,
			Kind:  string(b.Kind),
			State: string(b.State),
		}
		if b.State == model.BackendOffline {
			opt.Reason = "worker_unreachable"
		} else {
			caps, capErr := c.diagnosticCaps(ctx, b.ID)
			if capErr != nil {
				opt.Reason = "worker_unreachable"
			} else {
				opt.Available = caps.Available
				opt.MTR = caps.MTR
				opt.Features = slices.Clone(caps.Features)
				opt.Reason = caps.Reason
			}
		}
		out = append(out, opt)
	}
	return out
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
			if p.Probe != "" {
				pb, err := c.store.loadBackend(p.Probe)
				if err != nil {
					writeError(w, requestError(CodeInvalid, "selected exit probe backend does not exist"))
					return
				}
				if pb.Kind == model.BackendMiaoSpeed {
					writeError(w, requestError(CodeInvalid, "selected exit probe backend does not support diagnostics"))
					return
				}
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
	writeJSON(w, 200, map[string]any{
		"policy":         p,
		"capabilities":   caps,
		"probe_backends": c.probeBackendOptions(ctx),
	})
}

// An offer is an optimistic concurrency check, never an authorization grant.
// Include the live exit agent binding and capability so any change invalidates
// stale drafts before confirmation.
func (c *Controller) diagnosticOffer(ctx context.Context, id string, p diagnostics.Policy, caps diagnostics.Capability, speed SpeedEffective, items map[string]string) diagnostics.Offer {
	exitCap, exitOnline := c.diagnosticExitCap(ctx, p.Probe)
	o := p.OfferWithExit(caps, exitCap, exitOnline)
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
	json.NewEncoder(h).Encode([]any{id, p, exitOnline, exitCap, o.Defaults})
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

func validateDiagnostic(p diagnostics.Policy, caps diagnostics.Capability, exitCap *diagnostics.Capability, exitOnline bool, mode string, nodes []model.ProxyNode, items []string) error {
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
	o := p.OfferWithExit(caps, exitCap, exitOnline)
	if diagnostics.WantsExit(mode) && !o.Exit {
		return requestError(CodeInvalid, "exit probe unavailable")
	}
	if diagnostics.WantsEntry(mode) {
		if len(p.Entries) == 0 {
			return requestError(CodeForbidden, "no authorized entry")
		}
		if !o.Entry {
			return requestError(CodeInvalid, "entry MTR unavailable")
		}
		for _, n := range nodes {
			if ip, e := netip.ParseAddr(strings.Trim(n.Server, "[]")); e == nil && !slices.Contains(p.Entries, ip.String()) {
				return requestError(CodeForbidden, "entry not authorized for diagnostics")
			}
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
func freezeDiagnostic(ctx context.Context, p diagnostics.Policy, mode string, nodes []model.ProxyNode, profile *model.ResolverProfile) (*diagnostics.Snapshot, error) {
	if !diagnostics.Route(mode) {
		return nil, nil
	}
	s := &diagnostics.Snapshot{}
	if diagnostics.WantsExit(mode) {
		s.ProbeBackend = p.Probe
		s.ExitAddress = p.ExitAddress
	}
	if !diagnostics.WantsEntry(mode) {
		return s, nil
	}
	s.Entries = map[string]string{}
	var resolver *engine.ServerResolver
	if profile.HostsEnabled() {
		resolver, _ = engine.NewServerResolver(&model.ResolverProfile{Hosts: profile.Hosts})
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	// Resolve unique hosts concurrently (bounded to 8 goroutines) to avoid
	// serial DNS timeouts across multi-node subscriptions, while checking
	// outcomes in original node order for deterministic errors.
	type entryOutcome struct {
		addr string
		err  error
	}
	if resolver == nil {
		uniqueHosts := make([]string, 0, len(nodes))
		hostIndex := make(map[string]int, len(nodes))
		for _, n := range nodes {
			if _, exists := hostIndex[n.Server]; !exists {
				hostIndex[n.Server] = len(uniqueHosts)
				uniqueHosts = append(uniqueHosts, n.Server)
			}
		}
		outcomes := make([]entryOutcome, len(uniqueHosts))
		sem := make(chan struct{}, min(8, max(1, len(uniqueHosts))))
		var wg sync.WaitGroup
		for idx, host := range uniqueHosts {
			wg.Add(1)
			go func(i int, h string) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				addr, ok := diagnostics.ResolveEntry(ctx, p, h, nil)
				if !ok {
					outcomes[i] = entryOutcome{err: requestError(CodeForbidden, "entry not authorized for diagnostics")}
					return
				}
				outcomes[i] = entryOutcome{addr: addr}
			}(idx, host)
		}
		wg.Wait()
		for _, n := range nodes {
			out := outcomes[hostIndex[n.Server]]
			if out.err != nil {
				return nil, out.err
			}
			s.Entries[n.InstanceID] = out.addr
		}
		return s, nil
	}

	outcomes := make([]entryOutcome, len(nodes))
	sem := make(chan struct{}, min(8, max(1, len(nodes))))
	var wg sync.WaitGroup
	for idx, n := range nodes {
		wg.Add(1)
		go func(i int, node model.ProxyNode) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			pinned, entry, err := worker.PinNodeServer(ctx, resolver, profile.FakeIPRanges, node, 3*time.Second)
			if err != nil {
				outcomes[i] = entryOutcome{err: requestError(CodeForbidden, "entry could not be confirmed")}
				return
			}
			host, candidates := entry.BatchServer(pinned.Server)
			addr, ok := diagnostics.ResolveEntry(ctx, p, host, candidates)
			if !ok {
				outcomes[i] = entryOutcome{err: requestError(CodeForbidden, "entry not authorized for diagnostics")}
				return
			}
			outcomes[i] = entryOutcome{addr: addr}
		}(idx, n)
	}
	wg.Wait()
	for i, n := range nodes {
		if outcomes[i].err != nil {
			return nil, outcomes[i].err
		}
		s.Entries[n.InstanceID] = outcomes[i].addr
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
		if diagnostics.WantsEntry(mode) {
			for _, node := range req.Nodes {
				if !slices.Contains(policy.Entries, frozen.Entries[node.InstanceID]) {
					return false
				}
			}
		}
		if diagnostics.WantsExit(mode) && (frozen.ProbeBackend == "" || frozen.ExitAddress == "" || frozen.ProbeBackend != policy.Probe || frozen.ExitAddress != policy.ExitAddress) {
			return false
		}
		policy.Frozen = frozen
	} else if validateDiagnostic(policy, caps, nil, false, mode, req.Nodes, req.Selection.Selected) != nil {
		return false
	}
	req.DiagnosticPolicy = &policy
	return true
}

func fallbackExitSegment(p diagnostics.Policy, mode, state string) diagnostics.Segment {
	rounds := p.Rounds
	if strings.HasPrefix(mode, "trace_") {
		rounds = 1
	}
	return diagnostics.Segment{
		Side:      "exit",
		Origin:    "probe",
		Target:    p.ExitTargetLabel(),
		Family:    p.Family,
		Protocol:  p.Protocol,
		Port:      p.Port,
		Requested: rounds,
		State:     state,
		Started:   time.Now().Unix(),
	}
}

// runExitProbeSegment runs the exit route observation on the Shione backend/agent
// configured in policy.Probe over its authenticated worker tunnel.
func (c *Controller) runExitProbeSegment(ctx context.Context, p diagnostics.Policy, mode string) diagnostics.Segment {
	if ctx.Err() != nil {
		return fallbackExitSegment(p, mode, "canceled")
	}
	if p.Probe == "" || p.ExitAddress == "" {
		return fallbackExitSegment(p, mode, "probe_unavailable")
	}
	b, err := c.store.loadBackend(p.Probe)
	if err != nil || b.Kind == model.BackendMiaoSpeed || b.State == model.BackendOffline {
		return fallbackExitSegment(p, mode, "probe_unavailable")
	}
	exec, release, err := c.acquire(b)
	if err != nil {
		return fallbackExitSegment(p, mode, "probe_unavailable")
	}
	defer release()
	prober, ok := exec.(worker.ProbeExecutor)
	if !ok {
		return fallbackExitSegment(p, mode, "probe_unavailable")
	}
	rounds := p.Rounds
	if strings.HasPrefix(mode, "trace_") {
		rounds = 1
	}
	req := diagnostics.ProbeRequest{
		Address:  p.ExitAddress,
		Target:   p.ExitTargetLabel(),
		Revision: p.Revision,
		Family:   p.Family,
		Protocol: p.Protocol,
		Port:     p.Port,
		Rounds:   rounds,
		Hops:     p.Hops,
		Timeout:  p.Timeout,
	}
	probeCtx, cancel := context.WithTimeout(ctx, time.Duration(p.Timeout+5)*time.Second)
	defer cancel()
	seg, err := prober.RunProbe(probeCtx, req)
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return fallbackExitSegment(p, mode, "canceled")
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(probeCtx.Err(), context.DeadlineExceeded) {
			return fallbackExitSegment(p, mode, "timeout")
		}
		return fallbackExitSegment(p, mode, "probe_unavailable")
	}
	if seg.Side != "exit" || seg.Target != req.Target || !seg.Safe() {
		return fallbackExitSegment(p, mode, "invalid_report")
	}
	return seg
}

func applyRouteDiagnosticStatus(m *model.Measurement, o *diagnostics.Observation) {
	completed := 0
	anyRounds := false
	for _, s := range o.Segments {
		if (s.State == "reached" || s.State == "no_destination_reply") && s.Rounds == s.Requested {
			completed++
		}
		if s.Rounds > 0 {
			anyRounds = true
		}
	}
	if completed == 0 && !anyRounds {
		m.Status = model.StatusFailed
		m.FailureOwner = model.OwnerBackend
		m.Message = "route observation unavailable"
		return
	}
	m.FailureOwner = ""
	m.Message = ""
	if completed < len(o.Segments) {
		m.Status = model.StatusPartial
	} else {
		m.Status = model.StatusSuccess
	}
}

func mergeExitSegmentIntoResult(result *worker.ExecResult, mode string, nodes []model.ProxyNode, backendID string, exitSeg diagnostics.Segment) {
	if result == nil {
		return
	}
	if !diagnostics.WantsEntry(mode) {
		result.Measurements = make([]model.Measurement, 0, len(nodes))
		now := time.Now()
		for _, n := range nodes {
			obs := &diagnostics.Observation{
				Mode:     mode,
				Segments: []diagnostics.Segment{exitSeg},
			}
			m := model.Measurement{
				TaskID:     result.TaskID,
				NodeID:     n.InstanceID,
				BackendID:  backendID,
				ItemID:     engine.ItemDiagnostic,
				Kind:       model.MetricTopology,
				Unit:       model.UnitText,
				HasText:    true,
				Text:       engine.ItemDiagnostic,
				Diagnostic: obs,
				Attempt:    result.Attempt,
				TestedAt:   now,
			}
			applyRouteDiagnosticStatus(&m, obs)
			result.Measurements = append(result.Measurements, m)
		}
		return
	}
	for i := range result.Measurements {
		m := &result.Measurements[i]
		if m.ItemID != engine.ItemDiagnostic {
			continue
		}
		if m.Diagnostic == nil {
			m.Diagnostic = &diagnostics.Observation{Mode: mode}
		}
		m.Diagnostic.Mode = mode
		replaced := false
		for j := range m.Diagnostic.Segments {
			if m.Diagnostic.Segments[j].Side == "exit" {
				m.Diagnostic.Segments[j] = exitSeg
				replaced = true
				break
			}
		}
		if !replaced {
			m.Diagnostic.Segments = append(m.Diagnostic.Segments, exitSeg)
		}
		applyRouteDiagnosticStatus(m, m.Diagnostic)
	}
}

// Restrict raw addresses, internal conditions and diagnostic budgets to the
// initiator of a retained task. Group peers, admins, exports and shares only
// see sanitized public route observations.
func diagnosticProjection(result TaskResult, owner bool) TaskResult {
	if !owner {
		result.DiagnosticParams = nil
	}
	result.Measurements = slices.Clone(result.Measurements)
	for i, m := range result.Measurements {
		if m.Diagnostic != nil && !owner {
			result.Measurements[i].Diagnostic = m.Diagnostic.Public()
		}
	}
	return result
}
