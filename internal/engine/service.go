package engine

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/tideecho/tideecho/internal/model"
)

// serviceRule is the explainable detection condition of one service. Each
// rule describes the request(s) and the signals that classify the reply into
// success (可用), restricted (地区限制), unknown (无法判定) or timeout.
type serviceRule struct {
	ID    string
	Label string
	// Condition is the administrator-visible description.
	Condition string
	// url returns the probe path (and optional extra header) for the
	// service's configured base URL.
	request func(base string) (url, header string)
	// judge classifies an HTTP result.
	judge func(res FetchResult) (model.MeasurementStatus, string)
}

// hostOverride builds the endpoint from Config.BaseURL (tests) or the target.
func serviceURL(base, targetURL string) string {
	if base != "" {
		return base
	}
	return targetURL
}

var (
	countryRe = regexp.MustCompile(`"country"\s*:\s*"([^"]*)"`)
	regionRe  = regexp.MustCompile(`"inServiceArea"\s*:\s*true`)
	caRe      = regexp.MustCompile(`"country"\s*:\s*"CA"`)
	promoRe   = regexp.MustCompile(`"promotion_enabled"\s*:\s*true`)
)

func judgeDisney(res FetchResult) (model.MeasurementStatus, string) {
	if res.Err != nil {
		return model.StatusUnknown, "disney probe did not complete: " + res.Err.Error()
	}
	switch {
	case res.StatusCode == 403 || res.StatusCode == 401:
		return model.StatusRestricted, fmt.Sprintf("disney returned HTTP %d (not available in this region)", res.StatusCode)
	case res.StatusCode < 200 || res.StatusCode >= 400:
		return model.StatusUnknown, fmt.Sprintf("disney returned unexpected HTTP %d", res.StatusCode)
	}
	if regionRe.MatchString(res.Body) {
		return model.StatusSuccess, "disney inServiceArea=true (available)"
	}
	if caRe.MatchString(res.Body) {
		return model.StatusRestricted, "disney country=CA (unavailable outside supported regions)"
	}
	if m := countryRe.FindStringSubmatch(res.Body); len(m) == 2 {
		return model.StatusRestricted, "disney country=" + m[1] + " (unavailable region)"
	}
	if strings.Contains(res.Body, `"inServiceArea":false`) {
		return model.StatusRestricted, "disney inServiceArea=false (unavailable region)"
	}
	return model.StatusUnknown, "disney response carries no recognisable availability signal"
}

func judgeNetflix(res FetchResult) (model.MeasurementStatus, string) {
	if res.Err != nil {
		return model.StatusUnknown, "netflix probe did not complete: " + res.Err.Error()
	}
	if res.StatusCode >= 400 {
		return model.StatusRestricted, fmt.Sprintf("netflix returned HTTP %d", res.StatusCode)
	}
	if promoRe.MatchString(res.Body) {
		return model.StatusSuccess, "netflix promotion_enabled=true (fully available)"
	}
	if m := countryRe.FindStringSubmatch(res.Body); len(m) == 2 {
		return model.StatusRestricted, "netflix country=" + m[1] + " (region-restricted catalogue)"
	}
	return model.StatusUnknown, "netflix response carries no geo/promotion signal"
}

func judgeTikTok(res FetchResult) (model.MeasurementStatus, string) {
	if res.Err != nil {
		return model.StatusUnknown, "tiktok probe did not complete: " + res.Err.Error()
	}
	switch {
	case res.StatusCode == 403:
		return model.StatusRestricted, "tiktok returned HTTP 403 (region blocked)"
	case res.StatusCode < 200 || res.StatusCode >= 400:
		return model.StatusUnknown, fmt.Sprintf("tiktok returned unexpected HTTP %d", res.StatusCode)
	}
	cookies := res.Header["Set-Cookie"]
	if cookies == "" {
		cookies = res.Body
	}
	if !strings.Contains(cookies, "TTRegionCode") {
		return model.StatusUnknown, "tiktok cookie carries no TTRegionCode"
	}
	if m := regexp.MustCompile(`TTRegionCode=([A-Z]{2})`).FindStringSubmatch(cookies); len(m) == 2 {
		if m[1] == "CN" || m[1] == "HK" {
			return model.StatusRestricted, "tiktok TTRegionCode=" + m[1] + " (blocked region)"
		}
		return model.StatusSuccess, "tiktok TTRegionCode=" + m[1] + " (available)"
	}
	return model.StatusUnknown, "tiktok TTRegionCode unrecognised"
}

func judgeWikipedia(res FetchResult) (model.MeasurementStatus, string) {
	if res.Err != nil {
		return model.StatusUnknown, "wikipedia probe did not complete: " + res.Err.Error()
	}
	switch {
	case res.StatusCode >= 200 && res.StatusCode < 300:
		code := xCacheCode(res.Header)
		return model.StatusSuccess, "wikipedia HTTP 200 xCacheCode=" + code
	case res.StatusCode == 403 || res.StatusCode == 451:
		return model.StatusRestricted, fmt.Sprintf("wikipedia blocked with HTTP %d", res.StatusCode)
	case res.StatusCode == 429:
		return model.StatusRestricted, "wikipedia rate limited (HTTP 429)"
	case res.StatusCode >= 400:
		return model.StatusUnknown, fmt.Sprintf("wikipedia returned unexpected HTTP %d", res.StatusCode)
	}
	return model.StatusUnknown, "wikipedia reply unclear"
}

func judgeOpenAI(res FetchResult) (model.MeasurementStatus, string) {
	if res.Err != nil {
		return model.StatusUnknown, "openai probe did not complete: " + res.Err.Error()
	}
	switch {
	case res.StatusCode >= 200 && res.StatusCode < 300:
		return model.StatusSuccess, "openai HTTP 2xx (available)"
	case res.StatusCode == 403 || res.StatusCode == 1020:
		return model.StatusRestricted, fmt.Sprintf("openai HTTP %d (Cloudflare region block)", res.StatusCode)
	case res.StatusCode == 401 || res.StatusCode == 400:
		// The API answering an unauthenticated request proves reachability.
		return model.StatusSuccess, fmt.Sprintf("openai API reachable (HTTP %d)", res.StatusCode)
	case res.StatusCode == 429:
		return model.StatusRestricted, "openai rate limited"
	}
	return model.StatusUnknown, fmt.Sprintf("openai returned HTTP %d", res.StatusCode)
}

func judgeClaude(res FetchResult) (model.MeasurementStatus, string) {
	if res.Err != nil {
		return model.StatusUnknown, "claude probe did not complete: " + res.Err.Error()
	}
	switch {
	case res.StatusCode >= 200 && res.StatusCode < 400 && !strings.Contains(res.Body, `"isAvailable":false`):
		return model.StatusSuccess, "claude web reachable"
	case res.StatusCode == 403 && strings.Contains(strings.ToLower(res.Body), "region"):
		return model.StatusRestricted, "claude region block (403)"
	case res.StatusCode == 403:
		return model.StatusRestricted, "claude access forbidden (403)"
	case strings.Contains(res.Body, `"isAvailable":false`):
		return model.StatusRestricted, "claude reports not available in this region"
	}
	return model.StatusUnknown, fmt.Sprintf("claude returned HTTP %d without a recognisable signal", res.StatusCode)
}

func judgeYouTube(res FetchResult) (model.MeasurementStatus, string) {
	if res.Err != nil {
		return model.StatusUnknown, "youtube probe did not complete: " + res.Err.Error()
	}
	switch {
	case res.StatusCode >= 200 && res.StatusCode < 300 && res.Length > 0:
		return model.StatusSuccess, "youtube asset download started (available)"
	case res.StatusCode >= 200 && res.StatusCode < 300:
		return model.StatusUnknown, "youtube returned an empty body"
	case res.StatusCode >= 300 && res.StatusCode < 400:
		return model.StatusUnknown, "youtube asset redirected; configure a direct asset URL"
	case res.StatusCode == 403:
		return model.StatusRestricted, "youtube asset denied (403)"
	}
	return model.StatusUnknown, fmt.Sprintf("youtube returned HTTP %d", res.StatusCode)
}

func judgeBilibili(res FetchResult) (model.MeasurementStatus, string) {
	if res.Err != nil {
		return model.StatusUnknown, "bilibili probe did not complete: " + res.Err.Error()
	}
	switch {
	case strings.Contains(strings.ToLower(res.Body), "mainland"):
		return model.StatusRestricted, "bilibili region endpoint reports mainland-only content"
	case strings.Contains(strings.ToLower(res.Body), `"code":-10403`) || strings.Contains(res.Body, `"code":  -10403`):
		return model.StatusRestricted, "bilibili -10403: region restricted"
	case res.StatusCode >= 200 && res.StatusCode < 300:
		return model.StatusSuccess, "bilibili region endpoint available"
	case res.StatusCode == 412:
		return model.StatusUnknown, "bilibili anti-bot check (412) prevented the check"
	}
	return model.StatusUnknown, fmt.Sprintf("bilibili returned HTTP %d", res.StatusCode)
}

func judgeCopilot(res FetchResult) (model.MeasurementStatus, string) {
	if res.Err != nil {
		return model.StatusUnknown, "copilot probe did not complete: " + res.Err.Error()
	}
	switch {
	case res.StatusCode >= 200 && res.StatusCode < 300:
		return model.StatusSuccess, "copilot endpoint reachable"
	case res.StatusCode == 404:
		return model.StatusSuccess, "copilot endpoint reachable (404 route)"
	case res.StatusCode == 403 || res.StatusCode == 401:
		return model.StatusRestricted, fmt.Sprintf("copilot denied (HTTP %d)", res.StatusCode)
	}
	return model.StatusUnknown, fmt.Sprintf("copilot returned HTTP %d", res.StatusCode)
}

func judgeSpotify(res FetchResult) (model.MeasurementStatus, string) {
	if res.Err != nil {
		return model.StatusUnknown, "spotify probe did not complete: " + res.Err.Error()
	}
	switch {
	case res.StatusCode >= 200 && res.StatusCode < 300, res.StatusCode == 404:
		return model.StatusSuccess, fmt.Sprintf("spotify host reachable (HTTP %d)", res.StatusCode)
	case res.StatusCode == 403:
		return model.StatusRestricted, "spotify denied (403)"
	}
	return model.StatusUnknown, fmt.Sprintf("spotify returned HTTP %d", res.StatusCode)
}

func judgeViu(res FetchResult) (model.MeasurementStatus, string) {
	if res.Err != nil {
		return model.StatusUnknown, "viu probe did not complete: " + res.Err.Error()
	}
	switch {
	case res.StatusCode >= 200 && res.StatusCode < 400:
		return model.StatusSuccess, "viu host reachable"
	case res.StatusCode == 403:
		return model.StatusRestricted, "viu denied (403)"
	}
	return model.StatusUnknown, fmt.Sprintf("viu returned HTTP %d", res.StatusCode)
}

func xCacheCode(h map[string]string) string {
	for k, v := range h {
		if strings.EqualFold(k, "x-cache") {
			return v
		}
	}
	return ""
}

func passThrough(base string) (string, string) {
	return base, ""
}

// serviceRules maps every service item to its rule.
var serviceRules = map[string]*serviceRule{
	ServiceYouTube: {
		ID: ServiceYouTube, Label: "YouTube",
		Condition: "经节点 GET 时间戳请求延迟目标的视频素材地址（如 i.ytimg.com/vi/<id>/mqdefault.jpg）；返回完整 non-empty 2xx 主体判可用，403 判地区限制，3xx/空主体/其它记未知",
		request:   func(base string) (string, string) { return base, "" },
		judge:     judgeYouTube,
	},
	ServiceDisney: {
		ID: ServiceDisney, Label: "Disney+",
		Condition: "经节点请求 Disney+ 的 auth 地区接口；HTTP 200 且 inServiceArea=true 判可用；country=CA 或 inServiceArea=false、401/403 判地区限制；无信号记未知",
		request:   func(base string) (string, string) { return withPath(base, "/stable/20211026/get"), "" },
		judge:     judgeDisney,
	},
	ServiceOpenAI: {
		ID: ServiceOpenAI, Label: "OpenAI/ChatGPT",
		Condition: "经节点请求 OpenAI 的无鉴权 API 路径；2xx 判可用；400/401（API 可达但未鉴权）判可用；403/1020 判地区限制；429 判限制；其它记未知",
		request:   func(base string) (string, string) { return withPath(base, "/v1/models"), "" },
		judge:     judgeOpenAI,
	},
	ServiceNetflix: {
		ID: ServiceNetflix, Label: "Netflix",
		Condition: "经节点请求 Netflix 标题页面；HTTP 200 且响应含 promotion_enabled=true 判完全可用；含 country=<非支持地区> 判地区受限；400+ 判受限；无信号记未知",
		request:   func(base string) (string, string) { return withPath(base, "/title/81215567"), "" },
		judge:     judgeNetflix,
	},
	ServiceTikTok: {
		ID: ServiceTikTok, Label: "TikTok",
		Condition: "经节点请求 TikTok 首页；HTTP 403 判地区限制；200 且 Set-Cookie 含 TTRegionCode 且非 CN/HK 判可用；CN/HK 判限制；无 RegionCode 记未知",
		request:   func(base string) (string, string) { return passThrough(base) },
		judge:     judgeTikTok,
	},
	ServiceWiki: {
		ID: ServiceWiki, Label: "Wikipedia",
		Condition: "经节点请求 Wikipedia 随机页面（重定向跟随）；2xx 判可用并记录 xCacheCode；403/451 判限制；429 判限速；其它 4xx 记未知",
		request:   func(base string) (string, string) { return withPath(base, "/wiki/Special:Random"), "" },
		judge:     judgeWikipedia,
	},
	ServiceClaude: {
		ID: ServiceClaude, Label: "Claude",
		Condition: "经节点请求 Claude 网页；2xx/3xx 且未声明 isAvailable=false 判可用；403 或响应声明地区不可用判限制；其它记未知",
		request:   func(base string) (string, string) { return passThrough(base) },
		judge:     judgeClaude,
	},
	ServiceBilibili: {
		ID: ServiceBilibili, Label: "哔哩哔哩",
		Condition: "经节点请求哔哩哔哩地区接口；响应含 mainland/大陆 或 code=-10403 判地区限制；2xx 判可用；412 反爬记未知",
		request:   func(base string) (string, string) { return withPath(base, "/x/web-interface/region"), "" },
		judge:     judgeBilibili,
	},
	ServiceCopilot: {
		ID: ServiceCopilot, Label: "Copilot",
		Condition: "经节点请求 GitHub Copilot 接口；2xx 或 404（路由存在但需鉴权）判可用；401/403 判限制；其它记未知",
		request:   func(base string) (string, string) { return withPath(base, "/copilot_internal/v2/token"), "" },
		judge:     judgeCopilot,
	},
	ServiceSpotify: {
		ID: ServiceSpotify, Label: "Spotify",
		Condition: "经节点请求 Spotify 主页；2xx 或 404 判可用；403 判限制；其它记未知",
		request:   func(base string) (string, string) { return passThrough(base) },
		judge:     judgeSpotify,
	},
	ServiceViu: {
		ID: ServiceViu, Label: "Viu",
		Condition: "经节点请求 Viu 页面；2xx/3xx 判可用；403 判限制；其它记未知",
		request:   func(base string) (string, string) { return passThrough(base) },
		judge:     judgeViu,
	},
}

// serviceSpecs returns one ItemSpec per service from serviceRules in the R2
// order.
func serviceSpecs() []ItemSpec {
	var specs []ItemSpec
	for _, id := range []string{ServiceYouTube, ServiceDisney, ServiceOpenAI, ServiceNetflix, ServiceTikTok,
		ServiceWiki, ServiceClaude, ServiceBilibili, ServiceCopilot, ServiceSpotify, ServiceViu} {
		rule := serviceRules[id]
		specs = append(specs, native(id, rule.Label, model.MetricService, model.UnitText, model.DirectionNone,
			CategoryService, rule.Condition, true))
	}
	return specs
}

// serviceItem runs one service probe through the node.
func serviceItem(ctx context.Context, r *run, item model.TestItem) model.Measurement {
	base := r.base(item)
	rule := serviceRules[item.ID]
	if rule == nil {
		return fail(base, model.OwnerInput, "no service rule for "+item.ID)
	}
	target := findServiceTarget(r.engine.Config.Targets, item.ID)
	if target == nil {
		return okStatus(base, model.StatusUnsupported, fmt.Sprintf("service probe for %s is not configured on this backend", item.ID))
	}
	endpoint := serviceURL(r.engine.Config.BaseURL, target.URL)
	probeURL, _ := rule.request(endpoint)
	header := map[string]string{}
	for name, value := range parseHeaderMap(target.HTTPHeader) {
		header[name] = value
	}
	res := r.fetch(ctx, FetchRequest{URL: probeURL, Header: header, MaxBytes: 1 << 20, Timeout: r.engine.Config.SingleTimeout})
	if res.NodeErr != nil || (res.Err != nil && isNodeError(res.Err)) {
		return fail(base, model.OwnerNode, "service probe could not connect through the node: "+errText(firstErr(res)))
	}
	if res.Err != nil && isDeadline(res.Err) {
		base.Status = model.StatusTimeout
		base.FailureOwner = model.OwnerService
		base.Message = "service probe timed out: " + res.Err.Error()
		return base
	}
	status, message := rule.judge(res)
	switch status {
	case model.StatusSuccess:
		m := okText(base, rule.Label+" available: "+message)
		m.Message = message
		return m
	case model.StatusRestricted:
		return okStatus(base, model.StatusRestricted, message)
	case model.StatusTimeout:
		base.Status = model.StatusTimeout
		base.FailureOwner = model.OwnerService
		base.Message = message
		return base
	default:
		base.Status = model.StatusUnknown
		base.FailureOwner = model.OwnerService
		base.Message = message
		return base
	}
}

func firstErr(res FetchResult) error {
	if res.NodeErr != nil {
		return res.NodeErr
	}
	return res.Err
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
