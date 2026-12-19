package report

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/netinfo"
)

// formatBandwidthThreadsSuffix returns a concise " · <N>T" suffix when a
// bandwidth test used multiple threads, leaving legacy/single-thread output empty.
func formatBandwidthThreadsSuffix(threads int) string {
	if threads <= 1 {
		return ""
	}
	return fmt.Sprintf(" · %dT", threads)
}

// formatThreadChip returns "<N>T" for multi-thread speed panels, or "" for
// single-thread / legacy records.
func formatThreadChip(threads int) string {
	if threads <= 1 {
		return ""
	}
	return fmt.Sprintf("%dT", threads)
}

// appendBandwidthThreads appends " · <N>T" to a formatted speed value when
// threads > 1, avoiding duplication if the suffix is already present.
func appendBandwidthThreads(val string, threads int) string {
	suffix := formatBandwidthThreadsSuffix(threads)
	if suffix == "" || val == "" {
		return val
	}
	tag := formatThreadChip(threads)
	if strings.HasSuffix(val, suffix) || strings.HasSuffix(val, " "+tag) {
		return val
	}
	return val + suffix
}

// hasSTUNNATType reports whether m is a network.udp metric carrying an
// explicit STUN NAT classification (distinct from legacy udp_echo).
func hasSTUNNATType(m model.MetricView) bool {
	if m.ItemID != "network.udp" || m.Status == model.StatusTimeout || m.Status == model.StatusFailed {
		return false
	}
	if awaiting(m.Status) || m.Status == StatusMissing || m.Status == StatusUnselected {
		return false
	}
	return strings.TrimSpace(m.NATType) != ""
}

// formatNATTypeLabelLang formats a STUN NATType identifier for PNG badges and
// text lines. Compact mode uses concise matrix-friendly labels; detailed mode
// uses full readable labels for single-node sheets and text summaries.
func formatNATTypeLabelLang(natType, lang string, compact bool) string {
	en := isEnglish(lang)
	switch strings.ToLower(strings.TrimSpace(natType)) {
	case model.NATFullCone:
		return "Full Cone"
	case model.NATRestrictedCone:
		if compact {
			return "Restricted"
		}
		return "Restricted Cone"
	case model.NATPortRestrictedCone:
		if compact {
			return "Port Restricted"
		}
		return "Port Restricted Cone"
	case model.NATSymmetric:
		return "Symmetric"
	case model.NATUDPBlocked:
		return "UDP Blocked"
	case model.NATUnsupported:
		if en {
			return "Unsupported"
		}
		return "不支持"
	case model.NATUnknown:
		if en {
			if compact {
				return "UDP OK · Unknown"
			}
			return "UDP OK (NAT Unknown)"
		}
		if compact {
			return "UDP 可通 · 未知"
		}
		return "UDP 可通（NAT 未知）"
	default:
		return ""
	}
}

// ipQualityRiskLevel returns the normalized risk tier ("low", "medium", "high")
// from explicit RiskLevel or score thresholds (<=15 low, <=50 medium, >50 high).
func ipQualityRiskLevel(q *model.IPQuality) string {
	if q == nil {
		return ""
	}
	switch strings.ToLower(strings.TrimSpace(q.RiskLevel)) {
	case "low":
		return "low"
	case "medium":
		return "medium"
	case "high":
		return "high"
	}
	if q.Score != nil {
		switch {
		case *q.Score <= 15:
			return "low"
		case *q.Score <= 50:
			return "medium"
		default:
			return "high"
		}
	}
	return ""
}

func formatIPScore(score float64) string {
	rounded := math.Round(score*10) / 10
	if rounded == 0 {
		rounded = 0
	}
	return strconv.FormatFloat(rounded, 'f', -1, 64)
}

func formatIPTypeLang(ipType, lang string, compact bool) string {
	en := isEnglish(lang)
	switch strings.ToLower(strings.TrimSpace(ipType)) {
	case "residential":
		if en {
			return "Residential"
		}
		return "住宅"
	case "hosting":
		if en {
			return "Hosting"
		}
		return "机房"
	case "mobile":
		if en {
			return "Mobile"
		}
		return "移动"
	case "business":
		if en {
			return "Business"
		}
		return "商宽"
	case "education":
		if en {
			if compact {
				return "Edu"
			}
			return "Education"
		}
		return "教育"
	case "government":
		if en {
			if compact {
				return "Gov"
			}
			return "Government"
		}
		return "政企"
	default:
		raw := strings.TrimSpace(ipType)
		if raw == "" || (en && containsCJK(raw)) {
			return ""
		}
		return raw
	}
}

func formatRiskLevelLang(level, lang string) string {
	en := isEnglish(lang)
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "low":
		if en {
			return "Low"
		}
		return "低风险"
	case "medium":
		if en {
			return "Medium"
		}
		return "中风险"
	case "high":
		if en {
			return "High"
		}
		return "高风险"
	default:
		return ""
	}
}

// formatIPQualityLang formats structured IPQuality attributes into a concise
// badge label (matrix) or richer summary (single-node sheet / lines). Missing
// fields are omitted rather than guessed.
func formatIPQualityLang(q *model.IPQuality, lang string, compact bool) string {
	if q == nil {
		return ""
	}
	en := isEnglish(lang)
	proxyLbl := "代理"
	nativeLbl := "原生"
	broadcastLbl := "广播"
	if en {
		proxyLbl = "Proxy"
		nativeLbl = "Native"
		broadcastLbl = "Broadcast"
	}

	var parts []string
	if q.Score != nil {
		parts = append(parts, formatIPScore(*q.Score))
	}
	if ipType := formatIPTypeLang(q.IPType, lang, compact); ipType != "" {
		parts = append(parts, ipType)
	}

	if compact {
		// Keep matrix badges concise: at most one highest-signal risk/origin flag.
		switch {
		case q.Tor != nil && *q.Tor:
			parts = append(parts, "Tor")
		case q.VPN != nil && *q.VPN:
			parts = append(parts, "VPN")
		case q.Proxy != nil && *q.Proxy:
			parts = append(parts, proxyLbl)
		case q.IPType == "" && q.Native != nil:
			if *q.Native {
				parts = append(parts, nativeLbl)
			} else {
				parts = append(parts, broadcastLbl)
			}
		}
		if len(parts) == 1 && q.Score != nil {
			if lvl := formatRiskLevelLang(ipQualityRiskLevel(q), lang); lvl != "" {
				parts = append(parts, lvl)
			}
		}
		if len(parts) == 0 {
			if lvl := formatRiskLevelLang(ipQualityRiskLevel(q), lang); lvl != "" {
				parts = append(parts, lvl)
			}
		}
		return strings.Join(parts, " · ")
	}

	if q.Native != nil {
		if *q.Native {
			parts = append(parts, nativeLbl)
		} else {
			parts = append(parts, broadcastLbl)
		}
	}
	if q.Proxy != nil && *q.Proxy {
		parts = append(parts, proxyLbl)
	}
	if q.VPN != nil && *q.VPN {
		parts = append(parts, "VPN")
	}
	if q.Tor != nil && *q.Tor {
		parts = append(parts, "Tor")
	}
	if len(parts) == 1 && q.Score != nil {
		if lvl := formatRiskLevelLang(ipQualityRiskLevel(q), lang); lvl != "" {
			parts = append(parts, lvl)
		}
	}
	if len(parts) == 0 {
		if lvl := formatRiskLevelLang(ipQualityRiskLevel(q), lang); lvl != "" {
			parts = append(parts, lvl)
		}
	}
	return strings.Join(parts, " · ")
}

// isCrossRegionUnlock reports whether a service metric succeeded (full or
// partial) with an exit IP region differing from the service unlock region.
func isCrossRegionUnlock(m model.MetricView) bool {
	if !strings.HasPrefix(m.ItemID, "service.") {
		return false
	}
	if m.Status != model.StatusSuccess && m.Status != model.StatusPartial {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(m.UnlockRelation), model.UnlockRelationCrossRegion)
}

func canonicalISO2(raw string) string {
	code := netinfo.CanonicalCountry(strings.TrimSpace(raw))
	if len(code) == 2 && code[0] >= 'A' && code[0] <= 'Z' && code[1] >= 'A' && code[1] <= 'Z' {
		return code
	}
	return ""
}

// crossRegionHintLang formats the cross-region/DNS unlock annotation. Under
// MaskIP only canonical 2-letter ISO country codes can ever appear in route hints.
func crossRegionHintLang(m model.MetricView, lang string, compact bool) string {
	if !isCrossRegionUnlock(m) {
		return ""
	}
	if compact {
		return "DNS?"
	}
	exitCode := canonicalISO2(m.ExitRegion)
	svcCode := canonicalISO2(m.ServiceRegion)
	route := ""
	if exitCode != "" && svcCode != "" && exitCode != svcCode {
		route = fmt.Sprintf(" (%s→%s)", exitCode, svcCode)
	}
	if isEnglish(lang) {
		return "DNS?" + route
	}
	return "跨区/DNS?" + route
}

// stripCrossRegionSuffix removes a previously appended cross-region suffix so
// formatting between BuildView, matrix, single-node, and EN re-localization is
// strictly idempotent.
func stripCrossRegionSuffix(s string) string {
	for _, marker := range []string{" · 跨区/DNS?", " · DNS?", " · 跨区"} {
		if idx := strings.Index(s, marker); idx >= 0 {
			return strings.TrimSpace(s[:idx])
		}
	}
	return s
}

// formatServiceSummaryLang formats a service unlock summary and attaches the
// compact or detailed cross-region/DNS hint when UnlockRelation == cross_region.
func formatServiceSummaryLang(m model.MetricView, lang string, compact bool) string {
	if !strings.HasPrefix(m.ItemID, "service.") {
		return ""
	}
	base := stripCrossRegionSuffix(localizeServiceSummary(m, lang))
	hint := crossRegionHintLang(m, lang, compact)
	if hint == "" || base == "" {
		return base
	}
	return base + " · " + hint
}
