package engine

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/netinfo"
)

// CustomProbeTestResult is the structured diagnostic returned by TestCustomProbe
// for live single-rule testing in the admin probe editor.
type CustomProbeTestResult struct {
	Status      model.MeasurementStatus `json:"status"`
	UnlockLevel string                  `json:"unlock_level"`
	Summary     string                  `json:"summary"`
	Region      string                  `json:"region,omitempty"`
	HTTPStatus  int                     `json:"http_status,omitempty"`
	FinalURL    string                  `json:"final_url,omitempty"`
	MatchedRule string                  `json:"matched_rule"`
	DurationMS  int64                   `json:"duration_ms"`
	BodySnippet string                  `json:"body_snippet,omitempty"`
	Message     string                  `json:"message,omitempty"`
}

func customProbeSpec(p model.CustomProbe) ItemSpec {
	desc := strings.TrimSpace(p.Description)
	if desc == "" {
		desc = fmt.Sprintf("经节点发起自定义 HTTP 探测（%s）", p.EffectiveMethod())
	}
	return ItemSpec{TestItem: model.TestItem{
		ID:          p.ItemID(),
		Label:       p.Name,
		LabelEN:     strings.TrimSpace(p.NameEN),
		Description: desc,
		Kind:        model.MetricService,
		Unit:        model.UnitText,
		Direction:   model.DirectionNone,
		Version:     Version,
		Category:    CategoryService,
		Group:       strings.TrimSpace(p.Group),
		Enabled:     p.Enabled,
	}}
}

func customProbeRequest(probe model.CustomProbe, baseURL string) FetchRequest {
	targetURL := probe.URL
	if baseURL != "" {
		targetURL = baseURL
	}
	follow := probe.ShouldFollowRedirects()
	return FetchRequest{
		URL:             targetURL,
		Method:          probe.EffectiveMethod(),
		Header:          cloneHeaderMap(probe.Headers),
		Body:            probe.Body,
		FollowRedirects: &follow,
		MaxRedirects:    DefaultMaxRedirects,
		MaxBytes:        DefaultServiceMaxBytes,
		Timeout:         time.Duration(probe.EffectiveTimeoutSeconds()) * time.Second,
	}
}

func (r *run) runCustomProbe(ctx context.Context, item model.TestItem, probe model.CustomProbe) model.Measurement {
	m := r.base(item)
	explicitTimeout := probe.TimeoutSeconds
	probe = probe.Normalized()
	req := customProbeRequest(probe, r.engine.Config.BaseURL)
	if explicitTimeout > 0 {
		req.Timeout = time.Duration(explicitTimeout) * time.Second
		if r.engine.Config.Timeout > 0 && r.engine.Config.Timeout < req.Timeout {
			req.Timeout = r.engine.Config.Timeout
		}
	} else if st := r.engine.serviceTimeout(); st > 0 {
		req.Timeout = st
	}
	res := serviceFetch(ctx, r, req)
	if res.Err != nil || res.NodeErr != nil {
		return classifyServiceFetchError(m, res)
	}
	c, _ := evaluateCustomProbe(probe, res)
	return recordConclusion(m, c)
}

// TestCustomProbe executes one CustomProbe rule directly (when path == nil) or
// through path (when path != nil) and returns structured diagnostics without
// creating a persisted task.
func TestCustomProbe(ctx context.Context, probe model.CustomProbe, path NodePath, prober Prober) (CustomProbeTestResult, error) {
	if err := probe.Validate(); err != nil {
		return CustomProbeTestResult{}, err
	}
	probe = probe.Normalized()
	req := customProbeRequest(probe, "")

	start := time.Now()
	var (
		res FetchResult
		err error
	)
	if path != nil {
		if prober == nil {
			prober = &serviceProbe{}
		}
		res, err = prober.Fetch(ctx, path, req)
	} else {
		res, err = fetchDirectRequest(ctx, req)
	}
	if err != nil && res.Err == nil {
		res.Err = err
	}
	if res.FinalURL == "" {
		res.FinalURL = req.URL
	}
	durMS := time.Since(start).Milliseconds()

	base := model.Measurement{
		ItemID: probe.ItemID(),
		Kind:   model.MetricService,
		Unit:   model.UnitText,
	}
	if res.Err != nil || res.NodeErr != nil {
		m := classifyServiceFetchError(base, res)
		matched := "fetch_error"
		if m.Status == model.StatusFailed {
			matched = "node_error"
		} else if m.Status == model.StatusTimeout {
			matched = "timeout"
		}
		return CustomProbeTestResult{
			Status:      m.Status,
			UnlockLevel: m.UnlockLevel(),
			Summary:     m.UnlockSummary(),
			FinalURL:    res.FinalURL,
			MatchedRule: matched,
			DurationMS:  durMS,
			Message:     m.Message,
		}, nil
	}

	c, matched := evaluateCustomProbe(probe, res)
	m := recordConclusion(base, c)
	return CustomProbeTestResult{
		Status:      m.Status,
		UnlockLevel: m.UnlockLevel(),
		Summary:     m.UnlockSummary(),
		Region:      m.ServiceRegion,
		HTTPStatus:  res.StatusCode,
		FinalURL:    res.FinalURL,
		MatchedRule: matched,
		DurationMS:  durMS,
		BodySnippet: snippetBody(res.Body, 512),
		Message:     m.Message,
	}, nil
}

// evaluateCustomProbe applies the fixed priority order:
// Restricted -> Full -> Partial -> 429 -> Cloudflare/challenge -> Unknown.
func evaluateCustomProbe(probe model.CustomProbe, res FetchResult) (conclusion, string) {
	headerBlob := formatHeadersForRegex(res.Header)
	region := extractCustomProbeRegion(probe, res, headerBlob)
	staticURLRegion := probe.EffectiveRegionSource() == "url" &&
		(strings.TrimSpace(res.FinalURL) == "" || strings.TrimSpace(res.FinalURL) == strings.TrimSpace(probe.URL))
	regionSource := "自定义探测"
	if probe.ID == "steam_currency" && netinfo.CanonicalCurrency(region) != "" {
		regionSource = "商店货币"
	}
	nonSuccessRegion := region
	if staticURLRegion {
		nonSuccessRegion = ""
	}

	if matchProbeTier(probe.Restricted, probe.RestrictedURLRegex, res, headerBlob) {
		c := serviceRestricted("地区受限", "http_probe_custom")
		c.region = nonSuccessRegion
		c.regionSource = regionSource
		return c, "restricted"
	}
	if matchProbeTier(probe.Full, probe.FullURLRegex, res, headerBlob) {
		c := verified("完整解锁", "http_probe_custom")
		c.region = region
		c.regionSource = regionSource
		return c, "full"
	}
	if matchProbeTier(probe.Partial, probe.PartialURLRegex, res, headerBlob) {
		label := strings.TrimSpace(probe.PartialLabel)
		if label == "" {
			label = "部分解锁"
		}
		c := partialUnlock(label, "http_probe_custom", label)
		c.region = region
		c.regionSource = regionSource
		return c, "partial"
	}
	if res.StatusCode == 429 {
		c := inconclusive("服务限流")
		c.region = nonSuccessRegion
		c.regionSource = regionSource
		return c, "rate_limit"
	}
	if isCloudflareChallenge(res) {
		c := inconclusive("需要人机验证")
		c.region = nonSuccessRegion
		c.regionSource = regionSource
		return c, "challenge"
	}
	c := inconclusive(fmt.Sprintf("未命中规则 · HTTP %d", res.StatusCode))
	c.region = nonSuccessRegion
	c.regionSource = regionSource
	return c, "none"
}

// matchProbeTier evaluates one tier where topURLRegex (RestrictedURLRegex /
// FullURLRegex / PartialURLRegex) acts as an OR alternative to ProbeMatch m,
// while non-empty fields inside m (including m.URLRegex) are logically ANDed.
func matchProbeTier(m model.ProbeMatch, topURLRegex string, res FetchResult, headerBlob string) bool {
	if !m.Empty() && matchProbeCondition(m, res, headerBlob) {
		return true
	}
	if pattern := strings.TrimSpace(topURLRegex); pattern != "" {
		re, err := regexp.Compile(pattern)
		if err == nil && re.MatchString(res.FinalURL) {
			return true
		}
	}
	return false
}

func matchProbeCondition(m model.ProbeMatch, res FetchResult, headerBlob string) bool {
	if m.Empty() {
		return false
	}
	if len(m.StatusCodes) > 0 {
		matchedCode := false
		for _, code := range m.StatusCodes {
			if res.StatusCode == code {
				matchedCode = true
				break
			}
		}
		if !matchedCode {
			return false
		}
	}
	if pattern := strings.TrimSpace(m.BodyRegex); pattern != "" {
		re, err := regexp.Compile(pattern)
		if err != nil || !re.MatchString(res.Body) {
			return false
		}
	}
	if pattern := strings.TrimSpace(m.HeaderRegex); pattern != "" {
		re, err := regexp.Compile(pattern)
		if err != nil || !re.MatchString(headerBlob) {
			return false
		}
	}
	if pattern := strings.TrimSpace(m.URLRegex); pattern != "" {
		re, err := regexp.Compile(pattern)
		if err != nil || !re.MatchString(res.FinalURL) {
			return false
		}
	}
	return true
}

func formatHeadersForRegex(h map[string]string) string {
	if len(h) == 0 {
		return ""
	}
	keys := make([]string, 0, len(h))
	for k := range h {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		for _, val := range strings.Split(h[k], "\n") {
			b.WriteString(k)
			b.WriteString(": ")
			b.WriteString(val)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

var customRegionTagPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,15}$`)

func extractCustomProbeRegion(probe model.CustomProbe, res FetchResult, headerBlob string) string {
	pattern := strings.TrimSpace(probe.RegionRegex)
	if pattern == "" {
		return ""
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return ""
	}
	var source string
	switch probe.EffectiveRegionSource() {
	case "header":
		source = headerBlob
	case "url":
		source = res.FinalURL
		if strings.TrimSpace(source) == "" {
			source = probe.URL
		}
	default:
		source = res.Body
	}
	sub := re.FindStringSubmatch(source)
	if len(sub) < 2 {
		return ""
	}
	val := ""
	for _, group := range sub[1:] {
		if trimmed := strings.TrimSpace(group); trimmed != "" {
			val = trimmed
			break
		}
	}
	if val == "" {
		return ""
	}
	if cc := countryCode(val); cc != "" {
		return cc
	}
	if cc := netinfo.CountryCodeFromName(val); cc != "" {
		return cc
	}
	if curr := netinfo.CanonicalCurrency(val); curr != "" {
		return curr
	}
	val = strings.ToUpper(val)
	if customRegionTagPattern.MatchString(val) {
		return val
	}
	return ""
}

func snippetBody(body string, maxRunes int) string {
	cleaned := strings.TrimSpace(strings.ReplaceAll(body, "\x00", ""))
	runes := []rune(cleaned)
	if len(runes) <= maxRunes {
		return cleaned
	}
	return string(runes[:maxRunes]) + "..."
}
