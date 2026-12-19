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
		c.configMu.Lock()
		e := c.saveSettingJSON(ctx, actor, "diagnostic:"+id, "settings.diagnostics", p)
		c.configMu.Unlock()
		if e != nil {
			writeError(w, e)
			return
		}
		c.invalidateCapabilities(id)
	}
	caps, _ := c.diagnosticCaps(ctx, id)
	writeJSON(w, 200, map[string]any{"policy": p, "capabilities": caps})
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
