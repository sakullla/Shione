package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"strings"

	"github.com/tideecho/tideecho/internal/model"
)

type serviceRule struct{ ID, Label, Condition string }

var serviceRules = map[string]serviceRule{
	ServiceYouTube:  {ServiceYouTube, "YouTube", "经节点请求 YouTube Premium 页面，解析国家代码、试听按钮与地区限制提示"},
	ServiceChatGPT:  {ServiceChatGPT, "ChatGPT", "经节点探测 ChatGPT 站点与客户端接口并读取 cdn-cgi/trace 站点地区"},
	ServiceOpenAI:   {ServiceOpenAI, "OpenAI API", "经节点探测 OpenAI API 地区可用性；配置专用密钥时额外验证 Responses API 生成"},
	ServiceWiki:     {ServiceWiki, "Wikipedia", "经节点调用 Wikipedia API 读取指定百科条目的正文摘要"},
	ServiceDisney:   {ServiceDisney, "Disney+", "经节点请求 Disney+ 页面或区域接口，识别可用地区与 /unavailable 限制"},
	ServiceNetflix:  {ServiceNetflix, "Netflix", "经节点探测 Netflix 非自制剧与自制剧页面，区分完整解锁、仅自制剧与地区受限"},
	ServiceTikTok:   {ServiceTikTok, "TikTok", "经节点探测 TikTok 页面与地区接口，解析 store_region / TTRegionCode 与重定向限制"},
	ServiceClaude:   {ServiceClaude, "Claude", "经节点访问 Claude 官网并追踪重定向与 cdn-cgi/trace，识别地区可用与风控状态"},
	ServiceBilibili: {ServiceBilibili, "哔哩哔哩", "经节点请求哔哩哔哩区域或番剧接口，解析地区码与 -10403 版权地区限制"},
	ServiceCopilot:  {ServiceCopilot, "Copilot", "经节点探测 Microsoft Copilot 站点与会话接口，解析 RevIpCC 市场地区与限制状态"},
	ServiceSpotify:  {ServiceSpotify, "Spotify", "经节点请求 Spotify 页面或注册接口，解析 geoCountry / 市场地区与不可用提示"},
	ServiceViu:      {ServiceViu, "Viu", "经节点访问 Viu 并追踪重定向路径，识别服务区域与 /no-service 限制"},
}

func serviceSpecs() []ItemSpec {
	var specs []ItemSpec
	for _, id := range []string{ServiceYouTube, ServiceDisney, ServiceChatGPT, ServiceOpenAI, ServiceNetflix, ServiceTikTok, ServiceWiki, ServiceClaude, ServiceBilibili, ServiceCopilot, ServiceSpotify, ServiceViu} {
		rule := serviceRules[id]
		specs = append(specs, native(id, rule.Label, model.MetricService, model.UnitText, model.DirectionNone, CategoryService, rule.Condition))
	}
	return specs
}

type conclusion struct {
	status       model.MeasurementStatus
	summary      string
	evidence     string
	region       string
	regionSource string
	siteRegion   string
	partialLabel string
}

func inconclusive(summary string) conclusion {
	return conclusion{status: model.StatusUnknown, summary: summary}
}

func verified(summary, evidence string) conclusion {
	return conclusion{status: model.StatusSuccess, summary: summary, evidence: evidence}
}

func partialUnlock(summary, evidence, label string) conclusion {
	return conclusion{status: model.StatusPartial, summary: summary, evidence: evidence, partialLabel: label}
}

func serviceRestricted(summary, evidence string) conclusion {
	return conclusion{status: model.StatusRestricted, summary: summary, evidence: evidence}
}

func countryCode(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	if len(s) == 2 && s[0] >= 'A' && s[0] <= 'Z' && s[1] >= 'A' && s[1] <= 'Z' && s != "XX" && s != "ZZ" && s != "T1" {
		return s
	}
	return ""
}

func recordConclusion(m model.Measurement, c conclusion) model.Measurement {
	m.Status = c.status
	m.HasText = true
	m.Evidence = c.evidence
	if cc := countryCode(c.region); cc != "" {
		m.ServiceRegion = cc
	} else {
		m.ServiceRegion = strings.TrimSpace(c.region)
	}
	if c.regionSource != "" {
		m.RegionSource = c.regionSource
	}
	m.SiteRegion = countryCode(c.siteRegion)
	m.PartialLabel = strings.TrimSpace(c.partialLabel)
	m.Text = c.summary
	if m.ServiceRegion != "" {
		m.Text += " · " + m.ServiceRegion
	} else {
		m.Text += " · 地区未披露"
	}
	if m.SiteRegion != "" && m.SiteRegion != m.ServiceRegion {
		m.Text += " · 站点入口 " + m.SiteRegion
	}
	m.DescribeServiceRegion()
	m.Message = c.summary
	if c.status != model.StatusSuccess && c.status != model.StatusPartial {
		m.FailureOwner = model.OwnerService
	}
	return m
}

func challenge() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func serviceFetch(ctx context.Context, r *run, req FetchRequest) FetchResult {
	if req.Timeout <= 0 {
		req.Timeout = r.engine.serviceTimeout()
	}
	if req.MaxBytes <= 0 {
		req.MaxBytes = DefaultServiceMaxBytes
	}
	return r.fetch(ctx, req)
}

func classifyServiceFetchError(m model.Measurement, res FetchResult) model.Measurement {
	if res.NodeErr != nil || isNodeError(res.Err) {
		return fail(m, model.OwnerNode, "经节点连接服务失败")
	}
	if isDeadline(res.Err) {
		c := inconclusive("服务响应超时")
		c.status = model.StatusTimeout
		return recordConclusion(m, c)
	}
	return recordConclusion(m, inconclusive("服务请求未完成"))
}

func isCloudflareChallenge(res FetchResult) bool {
	if strings.EqualFold(strings.TrimSpace(res.HeaderValue("Cf-Mitigated")), "challenge") {
		return true
	}
	if res.StatusCode != 403 && res.StatusCode != 503 && res.StatusCode != 429 {
		return false
	}
	lower := strings.ToLower(res.Body)
	for _, marker := range []string{
		"just a moment",
		"attention required",
		"cf-browser-verification",
		"checking your browser",
		"verify you are human",
		"verifying you are human",
		"challenge-platform",
		"turnstile",
		"unusual traffic",
		"cdn-cgi/challenge-platform",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func parseTraceLoc(body string) (loc, host string) {
	fields := map[string]string{}
	for _, line := range strings.Split(body, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok {
			fields[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return countryCode(fields["loc"]), fields["h"]
}

func cloneHeaderMap(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func hasHeaderKey(h map[string]string, name string) bool {
	for k := range h {
		if strings.EqualFold(k, name) {
			return true
		}
	}
	return false
}

func serviceItem(ctx context.Context, r *run, item model.TestItem) model.Measurement {
	m := r.base(item)
	target := findServiceTarget(r.engine.Config.Targets, item.ID)
	if target == nil {
		return okStatus(m, model.StatusUnsupported, "后端未配置此服务")
	}
	endpoint := target.URL
	if r.engine.Config.BaseURL != "" {
		endpoint = r.engine.Config.BaseURL
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return recordConclusion(m, inconclusive("服务地址无效"))
	}
	baseHeaders := parseHeaderMap(target.HTTPHeader)

	switch item.ID {
	case ServiceNetflix:
		return probeNetflix(ctx, r, m, u, endpoint, baseHeaders)
	case ServiceYouTube:
		return probeYouTube(ctx, r, m, u, endpoint, baseHeaders)
	case ServiceDisney:
		return probeDisney(ctx, r, m, u, endpoint, baseHeaders)
	case ServiceChatGPT:
		return probeChatGPT(ctx, r, m, u, endpoint, baseHeaders)
	case ServiceOpenAI:
		return probeOpenAI(ctx, r, m, u, endpoint, baseHeaders)
	case ServiceClaude:
		return probeClaude(ctx, r, m, u, endpoint, baseHeaders)
	case ServiceCopilot:
		return probeCopilot(ctx, r, m, u, endpoint, baseHeaders)
	case ServiceSpotify:
		return probeSpotify(ctx, r, m, u, endpoint, baseHeaders)
	case ServiceTikTok:
		return probeTikTok(ctx, r, m, u, endpoint, baseHeaders)
	case ServiceViu:
		return probeViu(ctx, r, m, u, endpoint, baseHeaders)
	case ServiceBilibili:
		return probeBilibili(ctx, r, m, u, endpoint, baseHeaders)
	case ServiceWiki:
		return probeWikipedia(ctx, r, m, u, endpoint, baseHeaders)
	default:
		return okStatus(m, model.StatusUnsupported, "未知服务项")
	}
}

// okStatus stamps a measurement with a status and a message without a value.
func okStatus(m model.Measurement, status model.MeasurementStatus, message string) model.Measurement {
	m.Status = status
	m.Message = message
	if status == model.StatusRestricted {
		m.FailureOwner = model.OwnerService
	}
	return m
}

// nativeServiceHandlers registers service items in the dispatch table.
func init() {
	for id := range serviceRules {
		handler := serviceItem
		nativeHandlers[id] = handler
	}
}
