package control

import (
	"context"
	"fmt"
	"math"
	"net/netip"
	"slices"
	"strings"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/importer"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/netinfo"
)

const (
	ExportFormatMihomoYAML = "mihomo_yaml"
	ExportFormatShareLinks = "share_links"
	ExportFormatBase64     = "base64"
	ExportFormatSingBox    = "singbox_json"

	ExportNamingOriginal    = "original"
	ExportNamingWithMetrics = "with_metrics"

	ExportBackendModeSingle = "single"
	ExportBackendModeAny    = "any"
	ExportBackendModeAll    = "all"
)

// ExportNodesRequest configures initiator-only filtered node export from a
// retained task's raw node snapshots.
type ExportNodesRequest struct {
	Format      string `json:"format,omitempty"`
	Naming      string `json:"naming,omitempty"`
	PreviewOnly bool   `json:"preview_only,omitempty"`

	BackendID   string `json:"backend_id,omitempty"`
	BackendMode string `json:"backend_mode,omitempty"`

	Search            string   `json:"search,omitempty"`
	Status            string   `json:"status,omitempty"`
	Protocols         []string `json:"protocols,omitempty"`
	MaxLatencyMS      float64  `json:"max_latency_ms,omitempty"`
	MinDownloadMbps   float64  `json:"min_download_mbps,omitempty"`
	RequireUnlocks    []string `json:"require_unlocks,omitempty"`
	RequireFullUnlock bool     `json:"require_full_unlock,omitempty"`
	NodeIDs           []string `json:"node_ids,omitempty"`
}

// ExportNodesResponse returns the filtered exported configuration alongside
// match counts and explicit skipped-node diagnostics for URI exports.
type ExportNodesResponse struct {
	Format        string                       `json:"format"`
	Naming        string                       `json:"naming"`
	Filename      string                       `json:"filename"`
	ContentType   string                       `json:"content_type"`
	TotalNodes    int                          `json:"total_nodes"`
	MatchedCount  int                          `json:"matched_count"`
	ExportedCount int                          `json:"exported_count"`
	SkippedCount  int                          `json:"skipped_count"`
	Skipped       []importer.SkippedExportNode `json:"skipped,omitempty"`
	Content       string                       `json:"content,omitempty"`
	Links         []string                     `json:"links,omitempty"`
}

// ExportNodes filters a retained task's original node configurations by test
// metrics and exports them as lossless Mihomo YAML, sing-box JSON, or strict
// share links / Base64. Access is strictly restricted to the task initiator
// (never other group members, group admins, or instance admins), and for
// protected group-subscription tasks additionally requires group management
// privilege; it never consumes quota.
func (c *Controller) ExportNodes(ctx context.Context, actorID, taskID string, req ExportNodesRequest) (ExportNodesResponse, error) {
	if actorID == "" {
		return ExportNodesResponse{}, requestError(CodeUnauthorized, "authentication required")
	}

	rec, err := c.actionTask(ctx, actorID, taskID, false)
	if err != nil {
		if IsCode(err, CodeNotFound) {
			if entry, ok := c.getEphemeral(taskID); ok {
				if authErr := c.authorizeEphemeral(ctx, actorID, entry, false); authErr != nil {
					return ExportNodesResponse{}, authErr
				}
				resolved := actorID
				if validTelegramID(resolved) {
					var rErr error
					resolved, rErr = c.ResolveTelegram(ctx, resolved)
					if rErr != nil {
						return ExportNodesResponse{}, rErr
					}
				}
				if entry.ActorID != resolved {
					return ExportNodesResponse{}, requestError(CodeForbidden, "only the task initiator can export node configurations")
				}
				return ExportNodesResponse{}, requestError(CodeConflict, "zero-retention task does not retain node snapshots for export")
			}
		}
		if IsCode(err, CodeForbidden) {
			return ExportNodesResponse{}, requestError(CodeForbidden, "only the task initiator can export node configurations")
		}
		return ExportNodesResponse{}, err
	}
	if !c.canExportTaskNodes(ctx, actorID, rec) {
		if rec.GroupID != "" && rec.SubscriptionID != "" {
			return ExportNodesResponse{}, requestError(CodeForbidden, "only group admins can export nodes from a protected group subscription")
		}
		return ExportNodesResponse{}, requestError(CodeForbidden, "only the task initiator can export node configurations")
	}
	if c.isEphemeralPending(taskID) {
		return ExportNodesResponse{}, requestError(CodeConflict, "zero-retention task does not retain node snapshots for export")
	}
	if len(rec.Nodes) == 0 {
		return ExportNodesResponse{}, requestError(CodeNotFound, "task node snapshots are not available for export")
	}

	norm, targetBackends, err := normalizeExportRequest(req, rec.Task.Backends)
	if err != nil {
		return ExportNodesResponse{}, err
	}

	measurements, err := c.store.loadMeasurements(rec.Task.ID)
	if err != nil {
		return ExportNodesResponse{}, err
	}
	for i := range measurements {
		model.ReviewServiceEvidence(&measurements[i])
	}

	byNodeBackend := make(map[exportNodeBackendKey][]model.Measurement)
	for _, m := range measurements {
		k := exportNodeBackendKey{nodeID: m.NodeID, backendID: m.BackendID}
		byNodeBackend[k] = append(byNodeBackend[k], m)
	}

	nodeIDAllow := make(map[string]bool, len(norm.NodeIDs))
	for _, id := range norm.NodeIDs {
		if id = strings.TrimSpace(id); id != "" {
			nodeIDAllow[id] = true
		}
	}
	protoAllow := make(map[string]bool, len(norm.Protocols))
	for _, p := range norm.Protocols {
		if p = canonicalExportProtocol(p); p != "" {
			protoAllow[p] = true
		}
	}
	searchQ := strings.ToLower(strings.TrimSpace(norm.Search))

	matched := make([]model.ProxyNode, 0, len(rec.Nodes))
	for _, node := range rec.Nodes {
		if len(nodeIDAllow) > 0 && !nodeIDAllow[node.InstanceID] {
			continue
		}
		if searchQ != "" {
			if !strings.Contains(strings.ToLower(node.Name), searchQ) &&
				!strings.Contains(strings.ToLower(node.Protocol), searchQ) {
				continue
			}
		}
		if len(protoAllow) > 0 && !protoAllow[canonicalExportProtocol(node.Protocol)] {
			continue
		}

		passCount := 0
		bestLatency := math.Inf(1)
		hasLatency := false
		bestDownload := 0.0
		hasDownload := false
		exitCountry := ""
		exitPrio := 0

		for _, bid := range targetBackends {
			list := byNodeBackend[exportNodeBackendKey{nodeID: node.InstanceID, backendID: bid}]
			eval := c.evaluateExportBackend(list)
			if !matchesExportFilters(eval, norm) {
				continue
			}
			passCount++
			if eval.hasLatency && eval.minLatency < bestLatency {
				bestLatency = eval.minLatency
				hasLatency = true
			}
			if eval.hasDownload && eval.maxDownload > bestDownload {
				bestDownload = eval.maxDownload
				hasDownload = true
			}
			if eval.exitCountry != "" && eval.exitPrio > exitPrio {
				exitCountry = eval.exitCountry
				exitPrio = eval.exitPrio
			}
		}

		ok := false
		if norm.BackendMode == ExportBackendModeAll {
			ok = len(targetBackends) > 0 && passCount == len(targetBackends)
		} else {
			ok = passCount > 0
		}
		if !ok {
			continue
		}

		cp := node
		if norm.Naming == ExportNamingWithMetrics {
			cp.Name = formatExportNodeName(node.Name, exitCountry, hasLatency, bestLatency, hasDownload, bestDownload)
		}
		matched = append(matched, cp)
	}

	resp := ExportNodesResponse{
		Format:       norm.Format,
		Naming:       norm.Naming,
		TotalNodes:   len(rec.Nodes),
		MatchedCount: len(matched),
	}

	if len(matched) == 0 {
		if norm.PreviewOnly {
			return resp, nil
		}
		return ExportNodesResponse{}, requestError(CodeInvalid, "no nodes match the current export filters")
	}

	switch norm.Format {
	case ExportFormatMihomoYAML:
		resp.Filename = fmt.Sprintf("shione-%s-nodes.yaml", taskID)
		resp.ContentType = "application/yaml; charset=utf-8"
		resp.ExportedCount = len(matched)
		if !norm.PreviewOnly {
			yamlBytes, err := importer.ExportMihomoYAML(matched)
			if err != nil {
				return ExportNodesResponse{}, requestError(CodeInvalid, "%s", err.Error())
			}
			resp.Content = string(yamlBytes)
		}
	case ExportFormatShareLinks:
		resp.Filename = fmt.Sprintf("shione-%s-links.txt", taskID)
		resp.ContentType = "text/plain; charset=utf-8"
		res, err := importer.ExportShareLinks(matched)
		if err != nil {
			return ExportNodesResponse{}, requestError(CodeInvalid, "%s", err.Error())
		}
		resp.ExportedCount = len(res.Links)
		resp.SkippedCount = len(res.Skipped)
		resp.Skipped = res.Skipped
		if !norm.PreviewOnly {
			resp.Content = res.Text
			resp.Links = res.Links
		}
	case ExportFormatBase64:
		resp.Filename = fmt.Sprintf("shione-%s-sub.txt", taskID)
		resp.ContentType = "text/plain; charset=utf-8"
		res, err := importer.ExportShareLinks(matched)
		if err != nil {
			return ExportNodesResponse{}, requestError(CodeInvalid, "%s", err.Error())
		}
		resp.ExportedCount = len(res.Links)
		resp.SkippedCount = len(res.Skipped)
		resp.Skipped = res.Skipped
		if !norm.PreviewOnly {
			resp.Content = res.Base64
			resp.Links = res.Links
		}
	case ExportFormatSingBox:
		resp.Filename = fmt.Sprintf("shione-%s-singbox.json", taskID)
		resp.ContentType = "application/json; charset=utf-8"
		res, err := importer.ExportSingBoxJSON(matched)
		if err != nil {
			return ExportNodesResponse{}, requestError(CodeInvalid, "%s", err.Error())
		}
		resp.ExportedCount = len(res.Outbounds)
		resp.SkippedCount = len(res.Skipped)
		resp.Skipped = res.Skipped
		if !norm.PreviewOnly {
			resp.Content = res.JSON
		}
	}
	return resp, nil
}

type exportNodeBackendKey struct {
	nodeID    string
	backendID string
}

type exportBackendEval struct {
	healthy     bool
	isPartial   bool
	hasLatency  bool
	minLatency  float64
	hasDownload bool
	maxDownload float64
	unlocks     map[string]string
	exitCountry string
	exitPrio    int
}

func (c *Controller) evaluateExportBackend(list []model.Measurement) exportBackendEval {
	eval := exportBackendEval{
		minLatency: math.Inf(1),
		unlocks:    map[string]string{},
	}
	if len(list) == 0 {
		return eval
	}
	hasSuccess := false
	hasFailure := false
	allAllowed := true
	for _, m := range list {
		switch m.Status {
		case model.StatusSuccess:
			hasSuccess = true
		case model.StatusPartial:
			if strings.HasPrefix(m.ItemID, "service.") {
				hasSuccess = true
			} else {
				hasFailure = true
			}
		case model.StatusSkipped, model.StatusUnsupported:
		default:
			hasFailure = true
			allAllowed = false
		}
		if m.HasValue && m.Unit == model.UnitMillisecond && m.Status == model.StatusSuccess {
			if m.Value < eval.minLatency {
				eval.minLatency = m.Value
				eval.hasLatency = true
			}
		}
		if m.HasValue && (m.Kind == model.MetricDownload || strings.Contains(m.ItemID, "download")) && m.Status == model.StatusSuccess {
			mbps := m.Value
			if m.Unit == model.UnitBytePerSec {
				mbps = (m.Value * 8) / 1_000_000
			}
			if !eval.hasDownload || mbps > eval.maxDownload {
				eval.maxDownload = mbps
				eval.hasDownload = true
			}
		}
		if strings.HasPrefix(m.ItemID, "service.") {
			eval.unlocks[m.ItemID] = m.UnlockLevel()
		}
		if m.Status == model.StatusSuccess {
			prio := 0
			switch m.ItemID {
			case engine.ItemExitIP:
				prio = 3
			case engine.ItemExitV4:
				prio = 2
			case engine.ItemExitV6:
				prio = 1
			}
			if prio > eval.exitPrio {
				if country := c.exitCountryFromMeasurement(m); country != "" {
					eval.exitCountry = country
					eval.exitPrio = prio
				}
			}
		}
	}
	eval.healthy = hasSuccess && allAllowed && !hasFailure
	eval.isPartial = hasSuccess && hasFailure
	return eval
}

func (c *Controller) exitCountryFromMeasurement(m model.Measurement) string {
	if m.Network != nil {
		if code := netinfo.CanonicalCountry(m.Network.Country); code != "" {
			return code
		}
	}
	if strings.HasPrefix(m.Text, "ExitIP: ") {
		raw, loc, _ := strings.Cut(strings.TrimPrefix(m.Text, "ExitIP: "), " Location: ")
		if addr, err := netip.ParseAddr(strings.TrimSpace(raw)); err == nil {
			info := c.geo.Describe(addr, netinfo.Mask(loc))
			if code := netinfo.CanonicalCountry(info.Country); code != "" {
				return code
			}
		}
	}
	return ""
}

func matchesExportFilters(eval exportBackendEval, req ExportNodesRequest) bool {
	switch req.Status {
	case "", "all":
	case "healthy", "ok", "success":
		if !eval.healthy {
			return false
		}
	case "issues", "fail", "failed":
		if eval.healthy {
			return false
		}
	case "partial":
		if !eval.isPartial {
			return false
		}
	}
	if req.MaxLatencyMS > 0 {
		if !eval.hasLatency || eval.minLatency > req.MaxLatencyMS {
			return false
		}
	}
	if req.MinDownloadMbps > 0 {
		if !eval.hasDownload || eval.maxDownload < req.MinDownloadMbps {
			return false
		}
	}
	for _, svc := range req.RequireUnlocks {
		level := eval.unlocks[svc]
		if req.RequireFullUnlock {
			if level != model.UnlockFull {
				return false
			}
		} else {
			if level != model.UnlockFull && level != model.UnlockPartial {
				return false
			}
		}
	}
	return true
}

func normalizeExportRequest(req ExportNodesRequest, taskBackends []string) (ExportNodesRequest, []string, error) {
	switch strings.ToLower(strings.TrimSpace(req.Format)) {
	case "", ExportFormatMihomoYAML, "yaml":
		req.Format = ExportFormatMihomoYAML
	case ExportFormatShareLinks, "links":
		req.Format = ExportFormatShareLinks
	case ExportFormatBase64:
		req.Format = ExportFormatBase64
	case ExportFormatSingBox, "singbox", "sing-box", "sing_box":
		req.Format = ExportFormatSingBox
	default:
		return req, nil, requestError(CodeInvalid, "unsupported export format %q", req.Format)
	}

	switch strings.ToLower(strings.TrimSpace(req.Naming)) {
	case "", ExportNamingOriginal:
		req.Naming = ExportNamingOriginal
	case ExportNamingWithMetrics:
		req.Naming = ExportNamingWithMetrics
	default:
		return req, nil, requestError(CodeInvalid, "unsupported naming mode %q", req.Naming)
	}

	req.Status = strings.ToLower(strings.TrimSpace(req.Status))
	switch req.Status {
	case "", "all", "healthy", "ok", "success", "issues", "fail", "failed", "partial":
	default:
		return req, nil, requestError(CodeInvalid, "unsupported status filter %q", req.Status)
	}

	if req.MaxLatencyMS < 0 || math.IsNaN(req.MaxLatencyMS) || math.IsInf(req.MaxLatencyMS, 0) {
		return req, nil, requestError(CodeInvalid, "max_latency_ms must be non-negative")
	}
	if req.MinDownloadMbps < 0 || math.IsNaN(req.MinDownloadMbps) || math.IsInf(req.MinDownloadMbps, 0) {
		return req, nil, requestError(CodeInvalid, "min_download_mbps must be non-negative")
	}

	req.BackendID = strings.TrimSpace(req.BackendID)
	req.BackendMode = strings.ToLower(strings.TrimSpace(req.BackendMode))
	var targetBackends []string
	if req.BackendID != "" {
		if !slices.Contains(taskBackends, req.BackendID) {
			return req, nil, requestError(CodeInvalid, "backend %q is not part of this task", req.BackendID)
		}
		if req.BackendMode == "" {
			req.BackendMode = ExportBackendModeSingle
		}
		if req.BackendMode != ExportBackendModeSingle && req.BackendMode != ExportBackendModeAny && req.BackendMode != ExportBackendModeAll {
			return req, nil, requestError(CodeInvalid, "unsupported backend_mode %q", req.BackendMode)
		}
		targetBackends = []string{req.BackendID}
	} else {
		switch req.BackendMode {
		case "", ExportBackendModeAny:
			req.BackendMode = ExportBackendModeAny
		case ExportBackendModeAll:
			req.BackendMode = ExportBackendModeAll
		case ExportBackendModeSingle:
			if len(taskBackends) > 0 {
				targetBackends = []string{taskBackends[0]}
			}
		default:
			return req, nil, requestError(CodeInvalid, "unsupported backend_mode %q", req.BackendMode)
		}
		if len(targetBackends) == 0 {
			targetBackends = slices.Clone(taskBackends)
		}
		if len(targetBackends) == 0 {
			targetBackends = []string{""}
		}
	}

	unlocks := make([]string, 0, len(req.RequireUnlocks))
	for _, raw := range req.RequireUnlocks {
		item := strings.ToLower(strings.TrimSpace(raw))
		if item == "" {
			continue
		}
		if !strings.HasPrefix(item, "service.") {
			item = "service." + item
		}
		if !slices.Contains(unlocks, item) {
			unlocks = append(unlocks, item)
		}
	}
	req.RequireUnlocks = unlocks

	return req, targetBackends, nil
}

func canonicalExportProtocol(p string) string {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "shadowsocks":
		return "ss"
	case "hy2":
		return "hysteria2"
	default:
		return strings.ToLower(strings.TrimSpace(p))
	}
}

func formatExportNodeName(base, exitCountry string, hasLatency bool, latencyMS float64, hasDownload bool, downloadMbps float64) string {
	var tags []string
	if exitCountry != "" {
		tags = append(tags, exitCountry)
	}
	if hasLatency {
		tags = append(tags, fmt.Sprintf("%.0fms", latencyMS))
	}
	if hasDownload {
		tags = append(tags, fmt.Sprintf("%.1fMbps", downloadMbps))
	}
	if len(tags) == 0 {
		return base
	}
	return base + " [" + strings.Join(tags, " · ") + "]"
}
