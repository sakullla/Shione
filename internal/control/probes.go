package control

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/importer"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

const customProbesSettingKey = "custom_probes"

// CustomProbeTestRequest runs a single live custom probe test without creating
// a persisted task. When BackendID is set, the specified backend must exist
// and be online; when Node is also supplied, the probe is executed through
// that node on the chosen backend.
type CustomProbeTestRequest struct {
	Probe     model.CustomProbe `json:"probe"`
	BackendID string            `json:"backend_id,omitempty"`
	Node      *InputRequest     `json:"node,omitempty"`
}

// UnmarshalJSON accepts either {"probe": {...}, "backend_id": "...", "node": ...}
// or a flat CustomProbe JSON payload for convenience.
func (r *CustomProbeTestRequest) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if _, hasProbe := raw["probe"]; hasProbe {
		type plain CustomProbeTestRequest
		return json.Unmarshal(data, (*plain)(r))
	}
	return json.Unmarshal(data, &r.Probe)
}

// ProbePresetApplyRequest enables one or more curated RegionRestrictionCheck
// custom probe preset packs in one click.
type ProbePresetApplyRequest struct {
	PackIDs []string `json:"pack_ids,omitempty"`
	All     bool     `json:"all,omitempty"`
}

// ProbePresetPacks returns curated, ready-to-use custom HTTP service probe
// packs including the recommended featured_unlock bundle plus all 13 regional
// and category groups.
func (c *Controller) ProbePresetPacks() []model.ProbePresetPack {
	return cloneProbePresetPacks(engine.ProbePresetPacks())
}

func cloneProbePresetPacks(in []model.ProbePresetPack) []model.ProbePresetPack {
	if len(in) == 0 {
		return []model.ProbePresetPack{}
	}
	out := make([]model.ProbePresetPack, len(in))
	for i, pack := range in {
		pack.Probes = model.CloneCustomProbes(pack.Probes)
		out[i] = pack
	}
	return out
}

// LoadStoredCustomProbes returns all persisted custom HTTP probe rules.
func (c *Controller) LoadStoredCustomProbes(ctx context.Context) ([]model.CustomProbe, error) {
	var stored []model.CustomProbe
	ok, err := c.loadSettingJSON(ctx, customProbesSettingKey, &stored)
	if err != nil {
		return nil, err
	}
	if !ok || len(stored) == 0 {
		return []model.CustomProbe{}, nil
	}
	return normalizeCustomProbeSlice(stored), nil
}

func (c *Controller) loadedCustomProbesBestEffort(ctx context.Context) []model.CustomProbe {
	probes, err := c.LoadStoredCustomProbes(ctx)
	if err != nil || len(probes) == 0 {
		return nil
	}
	return probes
}

// migrateLegacyCustomProbes gently upgrades untouched built-in preset rules
// stored in system_settings whose upstream endpoints or detection rules were
// refined (bard.google.com, claude.ai, copilot_chat, sora HEAD-only,
// google_gemini restricted regions, prime_video headers/denial, hbo_max ->
// max.com, bahamut_anime TW region, abema_tv 451, steam_currency age-gate).
// Admin-customized rules are never overwritten, and each probe's
// Enabled/Order/TimeoutSeconds are preserved. Idempotent at startup.
func (c *Controller) migrateLegacyCustomProbes(ctx context.Context) error {
	var stored []model.CustomProbe
	ok, err := c.loadSettingJSON(ctx, customProbesSettingKey, &stored)
	if err != nil || !ok || len(stored) == 0 {
		return err
	}
	presetByID := map[string]model.CustomProbe{}
	for _, pack := range engine.ProbePresetPacks() {
		for _, p := range pack.Probes {
			if _, exists := presetByID[p.ID]; !exists {
				presetByID[p.ID] = p.Normalized()
			}
		}
	}
	changed := false
	for i := range stored {
		p := &stored[i]
		preset, exists := presetByID[p.ID]
		if !exists {
			continue
		}
		switch p.ID {
		case "google_location":
			if strings.Contains(strings.ToLower(p.URL), "bard.google.com") ||
				p.RegionRegex == `\[\[\\"([A-Z]{2,3})\\",\\"` {
				p.URL = preset.URL
				p.RegionRegex = preset.RegionRegex
				p.Description = preset.Description
				changed = true
			}
		case "google_gemini":
			if p.RegionRegex == `\[\[\\"([A-Z]{2,3})\\",\\"` ||
				(strings.Contains(strings.ToLower(p.URL), "gemini.google.com/_/bardchatui/data/batchexecute") &&
					p.Restricted.BodyRegex == `(?i)unsupported|not available in your country` &&
					p.RestrictedURLRegex == "") {
				p.Headers = preset.Clone().Headers
				p.Restricted = preset.Restricted.Clone()
				p.RestrictedURLRegex = preset.RestrictedURLRegex
				p.Full = preset.Full.Clone()
				p.RegionRegex = preset.RegionRegex
				p.RegionSource = preset.RegionSource
				p.Description = preset.Description
				changed = true
			}
		case "claude_web":
			if strings.TrimRight(strings.TrimSpace(strings.ToLower(p.URL)), "/") == "https://claude.ai" {
				p.URL = preset.URL
				p.Description = preset.Description
				p.Restricted = preset.Restricted.Clone()
				p.RestrictedURLRegex = preset.RestrictedURLRegex
				p.Full = preset.Full.Clone()
				p.FullURLRegex = preset.FullURLRegex
				p.RegionRegex = preset.RegionRegex
				p.RegionSource = preset.RegionSource
				changed = true
			}
		case "copilot_chat":
			if p.Full.BodyRegex == `"value"\s*:\s*"Success"` {
				p.Full.BodyRegex = preset.Full.BodyRegex
				p.Description = preset.Description
				changed = true
			}
		case "sora":
			if strings.EqualFold(p.EffectiveMethod(), "HEAD") &&
				p.Full.HeaderRegex == `(?i)Location:` &&
				strings.Contains(strings.ToLower(p.URL), "sora.com") {
				p.URL = preset.URL
				p.Method = preset.Method
				p.FollowRedirects = preset.Clone().FollowRedirects
				p.Headers = preset.Clone().Headers
				p.Restricted = preset.Restricted.Clone()
				p.RestrictedURLRegex = preset.RestrictedURLRegex
				p.Full = preset.Full.Clone()
				p.FullURLRegex = preset.FullURLRegex
				p.Description = preset.Description
				changed = true
			}
		case "prime_video":
			if strings.TrimRight(strings.TrimSpace(strings.ToLower(p.URL)), "/") == "https://www.primevideo.com" &&
				p.Restricted.BodyRegex == `(?i)not available in your location|vpn or proxy` &&
				len(p.Headers) == 0 {
				p.Headers = preset.Clone().Headers
				p.Restricted = preset.Restricted.Clone()
				p.RestrictedURLRegex = preset.RestrictedURLRegex
				p.Full = preset.Full.Clone()
				p.RegionRegex = preset.RegionRegex
				p.RegionSource = preset.RegionSource
				p.Description = preset.Description
				changed = true
			}
		case "hbo_max":
			if strings.TrimRight(strings.TrimSpace(strings.ToLower(p.URL)), "/") == "https://www.hbomax.com" &&
				p.Restricted.BodyRegex == `(?i)not available in your region|geo-?blocked` {
				p.URL = preset.URL
				p.Headers = preset.Clone().Headers
				p.Restricted = preset.Restricted.Clone()
				p.RestrictedURLRegex = preset.RestrictedURLRegex
				p.Full = preset.Full.Clone()
				p.RegionRegex = preset.RegionRegex
				p.RegionSource = preset.RegionSource
				p.Description = preset.Description
				if strings.TrimSpace(p.Name) == "HBO Max" {
					p.Name = preset.Name
				}
				changed = true
			}
		case "bahamut_anime":
			if strings.Contains(strings.ToLower(p.URL), "ani.gamer.com.tw/ajax/token.php") &&
				strings.TrimSpace(p.RegionRegex) == "" &&
				p.Restricted.BodyRegex == `(?i)error|無法觀看|地區限制` {
				p.Headers = preset.Clone().Headers
				p.Restricted = preset.Restricted.Clone()
				p.Full = preset.Full.Clone()
				p.RegionRegex = preset.RegionRegex
				p.RegionSource = preset.RegionSource
				p.Description = preset.Description
				changed = true
			}
		case "abema_tv":
			if strings.Contains(strings.ToLower(p.URL), "api.abema.io/v1/ip/check") &&
				len(p.Restricted.StatusCodes) == 1 && p.Restricted.StatusCodes[0] == 403 &&
				strings.TrimSpace(p.Restricted.BodyRegex) == "" {
				p.Headers = preset.Clone().Headers
				p.Restricted = preset.Restricted.Clone()
				p.Description = preset.Description
				changed = true
			}
		case "steam_currency":
			if strings.Contains(strings.ToLower(p.URL), "store.steampowered.com/app/761830") &&
				p.RegionRegex == `"priceCurrency"\s*:\s*"([A-Z]{3})"` &&
				len(p.Headers) == 0 {
				p.Headers = preset.Clone().Headers
				p.Full = preset.Full.Clone()
				p.RegionRegex = preset.RegionRegex
				p.RegionSource = preset.RegionSource
				p.Description = preset.Description
				if strings.TrimSpace(p.Name) == "Steam 商店货币" {
					p.Name = preset.Name
				}
				changed = true
			}
		}
		if strings.TrimSpace(p.Group) == "" && preset.Group != "" {
			p.Group = preset.Group
			changed = true
		}
		if strings.TrimSpace(p.NameEN) == "" && preset.NameEN != "" && strings.TrimSpace(p.Name) == preset.Name {
			p.NameEN = preset.NameEN
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return c.saveSettingJSON(ctx, "", customProbesSettingKey, "", normalizeCustomProbeSlice(stored))
}

func normalizeCustomProbeSlice(in []model.CustomProbe) []model.CustomProbe {
	if len(in) == 0 {
		return []model.CustomProbe{}
	}
	out := make([]model.CustomProbe, len(in))
	for i, p := range in {
		out[i] = p.Normalized()
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Order != out[j].Order {
			return out[i].Order < out[j].Order
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// ListCustomProbes returns all administrator-managed custom HTTP service probes.
func (c *Controller) ListCustomProbes(ctx context.Context, actor string) ([]model.CustomProbe, error) {
	if _, err := c.requireAdmin(actor); err != nil {
		return nil, err
	}
	return c.LoadStoredCustomProbes(ctx)
}

// SaveCustomProbes validates, persists and hot-syncs the complete custom probe list.
func (c *Controller) SaveCustomProbes(ctx context.Context, actor string, probes []model.CustomProbe) ([]model.CustomProbe, error) {
	if _, err := c.requireAdmin(actor); err != nil {
		return nil, err
	}
	if err := model.ValidateCustomProbes(probes); err != nil {
		return nil, requestError(CodeInvalid, "%s", err.Error())
	}
	clean := normalizeCustomProbeSlice(probes)
	c.configMu.Lock()
	defer c.configMu.Unlock()
	if err := c.saveCustomProbesLocked(ctx, actor, "settings.probes", clean); err != nil {
		return nil, err
	}
	return model.CloneCustomProbes(clean), nil
}

// CreateCustomProbe validates and appends a single custom probe rule.
func (c *Controller) CreateCustomProbe(ctx context.Context, actor string, probe model.CustomProbe) (model.CustomProbe, error) {
	if _, err := c.requireAdmin(actor); err != nil {
		return model.CustomProbe{}, err
	}
	if err := probe.Validate(); err != nil {
		return model.CustomProbe{}, requestError(CodeInvalid, "%s", err.Error())
	}
	probe = probe.Normalized()

	c.configMu.Lock()
	defer c.configMu.Unlock()
	existing, err := c.LoadStoredCustomProbes(ctx)
	if err != nil {
		return model.CustomProbe{}, err
	}
	for _, cur := range existing {
		if cur.ID == probe.ID {
			return model.CustomProbe{}, requestError(CodeConflict, "custom probe %q already exists", probe.ID)
		}
	}
	updated := normalizeCustomProbeSlice(append(existing, probe))
	if err := c.saveCustomProbesLocked(ctx, actor, "settings.probes.create", updated); err != nil {
		return model.CustomProbe{}, err
	}
	return probe.Clone(), nil
}

// UpdateCustomProbe validates and replaces an existing custom probe rule by ID.
func (c *Controller) UpdateCustomProbe(ctx context.Context, actor, id string, probe model.CustomProbe) (model.CustomProbe, error) {
	if _, err := c.requireAdmin(actor); err != nil {
		return model.CustomProbe{}, err
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return model.CustomProbe{}, requestError(CodeInvalid, "probe id is required")
	}
	if strings.TrimSpace(probe.ID) == "" {
		probe.ID = id
	} else if strings.TrimSpace(probe.ID) != id {
		return model.CustomProbe{}, requestError(CodeInvalid, "probe id %q does not match path id %q", probe.ID, id)
	}
	if err := probe.Validate(); err != nil {
		return model.CustomProbe{}, requestError(CodeInvalid, "%s", err.Error())
	}
	probe = probe.Normalized()

	c.configMu.Lock()
	defer c.configMu.Unlock()
	existing, err := c.LoadStoredCustomProbes(ctx)
	if err != nil {
		return model.CustomProbe{}, err
	}
	found := false
	for i, cur := range existing {
		if cur.ID == id {
			existing[i] = probe
			found = true
			break
		}
	}
	if !found {
		return model.CustomProbe{}, notFound("custom probe " + id)
	}
	updated := normalizeCustomProbeSlice(existing)
	if err := c.saveCustomProbesLocked(ctx, actor, "settings.probes.update", updated); err != nil {
		return model.CustomProbe{}, err
	}
	return probe.Clone(), nil
}

// DeleteCustomProbe removes a custom probe rule by ID. Historical tasks keep
// their frozen selection labels and remain readable.
func (c *Controller) DeleteCustomProbe(ctx context.Context, actor, id string) error {
	if _, err := c.requireAdmin(actor); err != nil {
		return err
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return requestError(CodeInvalid, "probe id is required")
	}
	c.configMu.Lock()
	defer c.configMu.Unlock()
	existing, err := c.LoadStoredCustomProbes(ctx)
	if err != nil {
		return err
	}
	updated := make([]model.CustomProbe, 0, len(existing))
	found := false
	for _, cur := range existing {
		if cur.ID == id {
			found = true
			continue
		}
		updated = append(updated, cur)
	}
	if !found {
		return notFound("custom probe " + id)
	}
	return c.saveCustomProbesLocked(ctx, actor, "settings.probes.delete", normalizeCustomProbeSlice(updated))
}

func validateAndCollectProbePresets(packIDs []string, all bool) ([]model.CustomProbe, error) {
	packs := engine.ProbePresetPacks()
	byID := make(map[string]model.ProbePresetPack, len(packs))
	for _, pack := range packs {
		byID[pack.ID] = pack
	}
	for _, raw := range packIDs {
		if strings.EqualFold(strings.TrimSpace(raw), "all") {
			all = true
			break
		}
	}
	var selected []model.ProbePresetPack
	if all {
		selected = packs
	} else {
		seenPack := map[string]bool{}
		for _, raw := range packIDs {
			id := strings.TrimSpace(raw)
			if id == "" || seenPack[id] {
				continue
			}
			pack, ok := byID[id]
			if !ok {
				return nil, requestError(CodeInvalid, "unknown probe preset pack %q", id)
			}
			seenPack[id] = true
			selected = append(selected, pack)
		}
	}
	if len(selected) == 0 {
		return nil, requestError(CodeInvalid, "at least one probe preset pack is required")
	}
	var out []model.CustomProbe
	seenProbe := map[string]bool{}
	for _, pack := range selected {
		for _, p := range pack.Probes {
			np := p.Normalized()
			if seenProbe[np.ID] {
				continue
			}
			seenProbe[np.ID] = true
			out = append(out, np)
		}
	}
	return out, nil
}

// ApplyProbePresetPacks merges one or more curated preset packs into the saved
// custom probe list without duplicating existing probe IDs, and hot-syncs all
// local and online agent backends.
func (c *Controller) ApplyProbePresetPacks(ctx context.Context, actor string, packIDs []string, all bool) ([]model.CustomProbe, int, error) {
	if _, err := c.requireAdmin(actor); err != nil {
		return nil, 0, err
	}
	incoming, err := validateAndCollectProbePresets(packIDs, all)
	if err != nil {
		return nil, 0, err
	}
	c.configMu.Lock()
	defer c.configMu.Unlock()
	existing, err := c.LoadStoredCustomProbes(ctx)
	if err != nil {
		return nil, 0, err
	}
	seen := make(map[string]bool, len(existing))
	for _, p := range existing {
		seen[p.ID] = true
	}
	added := 0
	for _, p := range incoming {
		if seen[p.ID] {
			continue
		}
		seen[p.ID] = true
		existing = append(existing, p)
		added++
	}
	clean := normalizeCustomProbeSlice(existing)
	if err := model.ValidateCustomProbes(clean); err != nil {
		return nil, 0, requestError(CodeInvalid, "%s", err.Error())
	}
	if err := c.saveCustomProbesLocked(ctx, actor, "settings.probes.presets", clean); err != nil {
		return nil, 0, err
	}
	return model.CloneCustomProbes(clean), added, nil
}

func (c *Controller) saveCustomProbesLocked(ctx context.Context, actor, action string, clean []model.CustomProbe) error {
	if err := c.saveSettingJSON(ctx, actor, customProbesSettingKey, action, clean); err != nil {
		return err
	}
	backends, err := c.store.listBackends()
	if err != nil {
		return err
	}
	for _, b := range backends {
		switch b.Kind {
		case model.BackendLocal:
			c.execMu.Lock()
			if lease := c.executors[b.ID]; lease != nil {
				if local, ok := lease.exec.(*worker.LocalExecutor); ok {
					local.SetCustomProbes(clean)
				}
			}
			c.execMu.Unlock()
			c.retireExecutor(b.ID)
		case model.BackendAgent:
			if c.agents.get(b.ID) != nil {
				go func(id string) {
					pushCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
					defer cancel()
					_ = c.pushAgentConfig(pushCtx, id)
				}(b.ID)
			}
		}
	}
	return nil
}

func frozenCustomProbes(all []model.CustomProbe, selection model.ItemSelection) []model.CustomProbe {
	if len(all) == 0 {
		return nil
	}
	wanted := map[string]bool{}
	for _, id := range selection.Selected {
		if probeID, ok := model.CustomProbeID(id); ok {
			wanted[probeID] = true
		}
	}
	if len(wanted) == 0 {
		return nil
	}
	var out []model.CustomProbe
	for _, p := range all {
		if wanted[p.ID] {
			out = append(out, p.Clone())
		}
	}
	return out
}

// TestCustomProbe executes one live test of a custom HTTP probe rule (admin
// only). When BackendID is set, it validates that the backend exists and is
// online; when Node is also supplied, it runs the probe through the node via
// the selected backend.
func (c *Controller) TestCustomProbe(ctx context.Context, actor string, req CustomProbeTestRequest) (engine.CustomProbeTestResult, error) {
	if _, err := c.requireAdmin(actor); err != nil {
		return engine.CustomProbeTestResult{}, err
	}
	if err := req.Probe.Validate(); err != nil {
		return engine.CustomProbeTestResult{}, requestError(CodeInvalid, "%s", err.Error())
	}
	probe := req.Probe.Normalized()
	probe.Enabled = true

	var (
		backend    Backend
		hasBackend bool
	)
	if bid := strings.TrimSpace(req.BackendID); bid != "" {
		b, err := c.store.loadBackend(bid)
		if err != nil {
			return engine.CustomProbeTestResult{}, err
		}
		if b.State == model.BackendOffline {
			return engine.CustomProbeTestResult{}, requestError(CodeBackendOffline, "backend %q is offline", b.Name)
		}
		backend = b
		hasBackend = true
	}

	timeout := time.Duration(probe.EffectiveTimeoutSeconds()+5) * time.Second
	if timeout < 10*time.Second {
		timeout = 10 * time.Second
	}
	testCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// If the administrator supplied a sample node, always execute through an
	// eligible online backend executor rather than falling back to control-host fetch.
	if req.Node != nil && strings.TrimSpace(req.Node.Value) != "" {
		rep := c.runImport(testCtx, *req.Node, model.Filter{})
		if len(rep.Nodes) == 0 {
			msg := "no usable node found in sample input"
			if len(rep.Failures) > 0 && rep.Failures[0].Message != "" {
				msg = importer.Redact(rep.Failures[0].Message)
			}
			return engine.CustomProbeTestResult{}, requestError(CodeInvalid, "%s", msg)
		}
		node := rep.Nodes[0]
		if !hasBackend {
			// Auto-select the first online eligible backend (preferring local,
			// agent, or remote before falling back to MiaoSpeed).
			if list, err := c.store.listBackends(); err == nil {
				for _, b := range list {
					if b.State == model.BackendOnline && (b.Kind == model.BackendLocal || b.Kind == model.BackendAgent || b.Kind == model.BackendRemote) {
						backend = b
						hasBackend = true
						break
					}
				}
				if !hasBackend {
					for _, b := range list {
						if b.State == model.BackendOnline && b.Kind == model.BackendMiaoSpeed {
							backend = b
							hasBackend = true
							break
						}
					}
				}
			}
		}
		if !hasBackend {
			return engine.CustomProbeTestResult{}, requestError(CodeBackendOffline, "no online backend available to test probe through sample node")
		}
		return c.testCustomProbeViaBackend(testCtx, backend, probe, node, rep.Resolver)
	}

	// Without a sample node, direct control-host testing is only valid when no
	// backend was selected or a local backend was explicitly selected.
	if hasBackend && backend.Kind != model.BackendLocal {
		return engine.CustomProbeTestResult{}, requestError(CodeInvalid, "testing custom probe on non-local backend %q requires a sample node", backend.Name)
	}

	return engine.TestCustomProbe(testCtx, probe, nil, nil)
}

func (c *Controller) testCustomProbeViaBackend(ctx context.Context, backend Backend, probe model.CustomProbe, node model.ProxyNode, resolver *model.ResolverProfile) (engine.CustomProbeTestResult, error) {
	exec, release, err := c.acquire(backend)
	if err != nil {
		return engine.CustomProbeTestResult{}, requestError(CodeBackendOffline, "backend executor unavailable: %s", importer.Redact(err.Error()))
	}
	defer release()
	item := model.TestItem{
		ID:       probe.ItemID(),
		Label:    probe.Name,
		LabelEN:  probe.NameEN,
		Kind:     model.MetricService,
		Unit:     model.UnitText,
		Category: engine.CategoryService,
		Group:    probe.Group,
		Enabled:  true,
	}
	start := time.Now()
	res, err := exec.Run(ctx, worker.ExecRequest{
		TaskID:             newID("probetest"),
		BackendID:          backend.ID,
		Attempt:            1,
		Nodes:              []model.ProxyNode{node},
		Selection:          model.ItemSelection{Offered: []model.TestItem{item}, Selected: []string{item.ID}},
		CustomProbes:       []model.CustomProbe{probe},
		Params:             Params{SingleTimeoutSeconds: probe.EffectiveTimeoutSeconds(), TimeoutSeconds: max(10, probe.EffectiveTimeoutSeconds()+5)}.Normalized(),
		MaxConcurrentNodes: 1,
		Resolver:           resolver,
	})
	durMS := time.Since(start).Milliseconds()
	if err != nil {
		return engine.CustomProbeTestResult{}, requestError(CodeBackendOffline, "backend probe execution failed: %s", importer.Redact(err.Error()))
	}
	if res.Failure != nil && len(res.Measurements) == 0 {
		return engine.CustomProbeTestResult{
			Status:      model.StatusFailed,
			UnlockLevel: "failed",
			Summary:     "后端执行失败",
			MatchedRule: "backend_error",
			DurationMS:  durMS,
			Message:     importer.Redact(res.Failure.Message),
		}, nil
	}
	for _, m := range res.Measurements {
		if m.ItemID != probe.ItemID() {
			continue
		}
		matched := "none"
		switch m.Status {
		case model.StatusRestricted:
			matched = "restricted"
		case model.StatusSuccess:
			matched = "full"
		case model.StatusPartial:
			matched = "partial"
		case model.StatusTimeout:
			matched = "timeout"
		case model.StatusFailed:
			matched = "node_error"
		}
		return engine.CustomProbeTestResult{
			Status:      m.Status,
			UnlockLevel: m.UnlockLevel(),
			Summary:     m.UnlockSummary(),
			Region:      m.ServiceRegion,
			FinalURL:    probe.URL,
			MatchedRule: matched,
			DurationMS:  durMS,
			Message:     importer.Redact(m.Message),
		}, nil
	}
	return engine.CustomProbeTestResult{
		Status:      model.StatusUnknown,
		UnlockLevel: "unknown",
		Summary:     "未返回结果",
		MatchedRule: "none",
		DurationMS:  durMS,
		Message:     fmt.Sprintf("backend %s returned no measurement for %s", backend.Name, probe.ItemID()),
	}, nil
}
