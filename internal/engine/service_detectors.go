package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/model"
)

var (
	reNetflixURLRegion     = regexp.MustCompile(`(?i)/([a-z]{2})(?:-[a-z]{2})?/title/`)
	reNetflixRequestCC     = regexp.MustCompile(`"requestCountry"\s*:\s*\{[^}]*"id"\s*:\s*"([A-Za-z]{2})"`)
	reJSONCountryCode      = regexp.MustCompile(`(?i)"countryCode"\s*:\s*"([A-Za-z]{2})"`)
	reJSONCountry          = regexp.MustCompile(`(?i)"country"\s*:\s*"([A-Za-z]{2})"`)
	reJSONLocaleCountry    = regexp.MustCompile(`(?i)"locale"\s*:\s*"[a-z]{2}[-_]([A-Za-z]{2})"`)
	reYouTubeGL            = regexp.MustCompile(`"INNERTUBE_CONTEXT_GL"\s*:\s*"([A-Za-z]{2})"`)
	reYouTubeShortGL       = regexp.MustCompile(`"GL"\s*:\s*"([A-Za-z]{2})"`)
	reDisneyURLRegion       = regexp.MustCompile(`(?i)/[a-z]{2}-([a-z]{2})(?:/|$|\?)`)
	reDisneyLocation        = regexp.MustCompile(`"location"\s*:\s*"([A-Za-z]{2})"`)
	reDisneyAvailableLocale = regexp.MustCompile(`(?i)"availableLocales"\s*:\s*\[\s*"[a-z]{2}-([a-z]{2})"`)
	reHTMLAttrLangCountry  = regexp.MustCompile(`(?i)<html[^>]+lang="[a-z]{2}-([A-Za-z]{2})"`)
	reSpotifyGeoCountry    = regexp.MustCompile(`"geoCountry"\s*:\s*"([A-Za-z]{2})"`)
	reSpotifyMarket        = regexp.MustCompile(`(?i)"(?:market|geoCountryMarket)"\s*:\s*"([A-Za-z]{2})"`)
	reSpotifyURLIntl       = regexp.MustCompile(`(?i)/intl-([a-z]{2})(?:/|$)`)
	reTikTokCookie         = regexp.MustCompile(`(?mi)(?:^|;[ ]*)TTRegionCode=([A-Za-z]{2})(?:;|$)`)
	reTikTokStoreRegion    = regexp.MustCompile(`(?i)"store_region"\s*:\s*"([A-Za-z]{2})"`)
	reTikTokBodyRegion     = regexp.MustCompile(`(?i)"(?:region|regionCode|ttRegionCode|store_region)"\s*:\s*"([A-Za-z]{2})"`)
	reCopilotRevIpCC       = regexp.MustCompile(`(?i)RevIpCC\s*:\s*"([A-Za-z]{2})"`)
	reCopilotMarket        = regexp.MustCompile(`(?i)(?:mkt=[a-z]{2}-|cc=|"market"\s*:\s*"[a-z]{2}-)([A-Za-z]{2})`)
	reViuURLRegion         = regexp.MustCompile(`(?i)/ott/([a-z]{2})(?:/|$)`)
	reViuAreaID            = regexp.MustCompile(`(?i)"area_id"\s*:\s*"?([A-Za-z]{2})"?`)
	reOpenAIUnsupported    = regexp.MustCompile(`(?i)unsupported_country_region_territory|openai'?s services are not available in your country|country_not_supported`)
	reGenericGeoDenial     = regexp.MustCompile(`(?i)not available in your (?:country|region|location)|unavailable in your (?:country|region|location)|geo[_-]?block`)
)

const youtubeConsentCookie = "YSC=BiCUU3-5Gdk; CONSENT=YES+cb.20220301-11-p0.en+FX+700; GPS=1; VISITOR_INFO1_LIVE=4VwPMkB7W5A; PREF=tz=Asia.Shanghai"

// unsupportedOpenAIRegions lists regions where OpenAI/ChatGPT is policy-blocked
// when only cdn-cgi/trace is available.
var unsupportedOpenAIRegions = map[string]bool{
	"AF": true, "BY": true, "CN": true, "CU": true, "HK": true,
	"IR": true, "KP": true, "MO": true, "RU": true, "SY": true, "VE": true,
}

// unsupportedClaudeRegions lists regions where Anthropic/Claude is policy-blocked
// when claude.ai web triggers a Cloudflare challenge and fallback signals are used.
var unsupportedClaudeRegions = map[string]bool{
	"BY": true, "CN": true, "CU": true, "HK": true,
	"IR": true, "KP": true, "MO": true, "RU": true, "SY": true,
}

// netflixMaxBytes is large enough to read full Netflix title HTML pages (~900 KiB–1.2 MiB)
// where netflix.reactContext, requestCountry, and videoId appear past 650 KiB.
const netflixMaxBytes = 2 << 20

func isOfficialHost(host string, allowed ...string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	for _, a := range allowed {
		if h == a || strings.HasSuffix(h, "."+a) {
			return true
		}
	}
	return false
}

func firstSubmatch(re *regexp.Regexp, s string) string {
	if m := re.FindStringSubmatch(s); len(m) >= 2 {
		return countryCode(m[1])
	}
	return ""
}

func firstNonEmptyCC(vals ...string) string {
	for _, v := range vals {
		if cc := countryCode(v); cc != "" {
			return cc
		}
	}
	return ""
}

// browserNavHeaders clones caller headers and fills in standard browser
// navigation headers without overriding caller-specified values or disabling
// Go's transparent gzip negotiation.
func browserNavHeaders(headers map[string]string) map[string]string {
	hdr := cloneHeaderMap(headers)
	defaults := [][2]string{
		{"Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,*/*;q=0.8"},
		{"Accept-Language", defaultAcceptLanguage},
		{"Sec-Fetch-Dest", "document"},
		{"Sec-Fetch-Mode", "navigate"},
		{"Sec-Fetch-Site", "none"},
		{"Upgrade-Insecure-Requests", "1"},
	}
	for _, kv := range defaults {
		if !hasHeaderKey(hdr, kv[0]) {
			hdr[kv[0]] = kv[1]
		}
	}
	return hdr
}

// serviceHopTimeout budgets one HTTP hop inside a multi-hop service detector so
// a slow primary hop does not exhaust the remaining context budget before
// fallback hops can run.
func serviceHopTimeout(ctx context.Context, r *run, hopCap time.Duration, remainingHops int) time.Duration {
	base := r.engine.serviceTimeout()
	if hopCap > 0 && base > hopCap {
		base = hopCap
	}
	if remainingHops < 1 {
		remainingHops = 1
	}
	if dl, ok := ctx.Deadline(); ok {
		rem := time.Until(dl)
		if rem > 0 {
			slice := rem / time.Duration(remainingHops)
			if slice > 0 && slice < base {
				base = slice
			}
		}
	}
	return base
}

// --- 1. Netflix ---

func extractNetflixRegion(res FetchResult) string {
	return firstNonEmptyCC(
		firstSubmatch(reNetflixRequestCC, res.Body),
		firstSubmatch(reJSONCountryCode, res.Body),
		firstSubmatch(reJSONCountry, res.Body),
		firstSubmatch(reNetflixURLRegion, res.FinalURL),
		firstSubmatch(reNetflixURLRegion, res.HeaderValue("Location")),
		firstSubmatch(reNetflixURLRegion, res.HeaderValue("X-Originating-URL")),
		firstSubmatch(reJSONLocaleCountry, res.Body),
	)
}

func netflixIsUnavailableBody(body string) bool {
	lower := strings.ToLower(body)
	return strings.Contains(lower, "netflix is not available") ||
		strings.Contains(lower, "not available in your country") ||
		strings.Contains(lower, "not available in your region") ||
		strings.Contains(lower, "lost your way") ||
		strings.Contains(lower, "page not found") ||
		strings.Contains(lower, "title currently isn't available") ||
		strings.Contains(lower, "oh no! this service is not available")
}

func netflixIsExplicitCountryDenial(body string) bool {
	lower := strings.ToLower(body)
	return strings.Contains(lower, "netflix is not available") ||
		strings.Contains(lower, "not available in your country") ||
		strings.Contains(lower, "not available in your region") ||
		strings.Contains(lower, "oh no! this service is not available") ||
		strings.Contains(lower, `"promotion_enabled":false`)
}

func netflixHasFullSignal(res FetchResult) bool {
	if res.StatusCode != 200 {
		return false
	}
	if netflixIsUnavailableBody(res.Body) {
		return false
	}
	lower := strings.ToLower(res.Body)
	if strings.Contains(lower, "og:video") ||
		strings.Contains(lower, "requestcountry") ||
		strings.Contains(lower, `"countrycode"`) ||
		strings.Contains(lower, `"videoid"`) ||
		strings.Contains(lower, `"titleid"`) ||
		strings.Contains(lower, "netflix.reactcontext") ||
		strings.Contains(lower, "netflix.falcorcache") ||
		strings.Contains(lower, `data-uia="title-info`) ||
		strings.Contains(lower, `data-uia="nmtitle`) ||
		strings.Contains(lower, `"promotion_enabled":true`) {
		return true
	}
	return false
}

func probeNetflix(ctx context.Context, r *run, m model.Measurement, u *url.URL, endpoint string, headers map[string]string) model.Measurement {
	official := isOfficialHost(u.Hostname(), "netflix.com")
	primaryURL := endpoint
	if official && (u.Path == "" || u.Path == "/" || strings.HasSuffix(u.Path, "/title/80018499")) {
		primaryURL = withPath(endpoint, "/title/81280792")
	}

	hop1Timeout := serviceHopTimeout(ctx, r, 6*time.Second, 3)
	if !official {
		hop1Timeout = serviceHopTimeout(ctx, r, 0, 1)
	}
	res := serviceFetch(ctx, r, FetchRequest{URL: primaryURL, MaxBytes: netflixMaxBytes, Timeout: hop1Timeout, Header: browserNavHeaders(headers)})
	if res.Err != nil || res.NodeErr != nil {
		return classifyServiceFetchError(m, res)
	}
	region := extractNetflixRegion(res)

	if res.StatusCode == 429 {
		c := inconclusive("服务限流")
		c.region = region
		return recordConclusion(m, c)
	}
	if isCloudflareChallenge(res) {
		c := inconclusive("触发风控验证")
		c.region = region
		return recordConclusion(m, c)
	}

	if netflixIsExplicitCountryDenial(res.Body) {
		c := serviceRestricted("地区受限", "http_probe_restricted")
		c.region = region
		return recordConclusion(m, c)
	}

	if official {
		if netflixHasFullSignal(res) {
			c := verified("完整解锁", "http_probe_full")
			c.region = region
			return recordConclusion(m, c)
		}
		if ctx.Err() == nil {
			res2 := serviceFetch(ctx, r, FetchRequest{
				URL:      withPath(endpoint, "/title/70143836"),
				MaxBytes: netflixMaxBytes,
				Timeout:  serviceHopTimeout(ctx, r, 5*time.Second, 2),
				Header:   browserNavHeaders(headers),
			})
			if res2.Err == nil && res2.NodeErr == nil {
				if region == "" {
					region = extractNetflixRegion(res2)
				}
				if res2.StatusCode == 429 {
					c := inconclusive("服务限流")
					c.region = region
					return recordConclusion(m, c)
				}
				if isCloudflareChallenge(res2) {
					c := inconclusive("触发风控验证")
					c.region = region
					return recordConclusion(m, c)
				}
				if netflixHasFullSignal(res2) {
					c := verified("完整解锁", "http_probe_full")
					c.region = region
					return recordConclusion(m, c)
				}
			}
		}
		// Fallback to Originals title 80018499 to distinguish Originals Only vs Restricted.
		if ctx.Err() == nil {
			orig := serviceFetch(ctx, r, FetchRequest{
				URL:      withPath(endpoint, "/title/80018499"),
				MaxBytes: netflixMaxBytes,
				Timeout:  serviceHopTimeout(ctx, r, 5*time.Second, 1),
				Header:   browserNavHeaders(headers),
			})
			if orig.Err != nil || orig.NodeErr != nil {
				return classifyServiceFetchError(m, orig)
			}
			if region == "" {
				region = extractNetflixRegion(orig)
			}
			if orig.StatusCode == 429 {
				c := inconclusive("服务限流")
				c.region = region
				return recordConclusion(m, c)
			}
			if isCloudflareChallenge(orig) {
				c := inconclusive("触发风控验证")
				c.region = region
				return recordConclusion(m, c)
			}
			if netflixIsExplicitCountryDenial(orig.Body) || orig.StatusCode == 403 || orig.StatusCode == 404 || netflixIsUnavailableBody(orig.Body) {
				c := serviceRestricted("地区受限", "http_probe_restricted")
				c.region = region
				return recordConclusion(m, c)
			}
			if netflixHasFullSignal(orig) {
				c := partialUnlock("仅自制剧", "http_probe_originals", "仅自制")
				c.region = region
				return recordConclusion(m, c)
			}
			c := inconclusive(fmt.Sprintf("未识别到 Netflix 响应特征 · HTTP %d", orig.StatusCode))
			c.region = region
			return recordConclusion(m, c)
		}
		c := inconclusive("服务响应超时")
		c.status = model.StatusTimeout
		return recordConclusion(m, c)
	}

	if netflixHasFullSignal(res) {
		c := verified("完整解锁", "http_probe_full")
		c.region = region
		return recordConclusion(m, c)
	}

	if res.StatusCode == 404 || res.StatusCode == 403 {
		origURL := withPath(endpoint, "/title/80018499")
		if origURL != primaryURL && ctx.Err() == nil {
			orig := serviceFetch(ctx, r, FetchRequest{URL: origURL, MaxBytes: netflixMaxBytes, Header: cloneHeaderMap(headers)})
			if orig.Err == nil && orig.NodeErr == nil {
				if region == "" {
					region = extractNetflixRegion(orig)
				}
				if orig.StatusCode == 429 {
					c := inconclusive("服务限流")
					c.region = region
					return recordConclusion(m, c)
				}
				if orig.StatusCode == 200 && (netflixHasFullSignal(orig) || strings.Contains(strings.ToLower(orig.Body), "netflix") || region != "") {
					c := partialUnlock("仅自制剧", "http_probe_originals", "仅自制")
					c.region = region
					return recordConclusion(m, c)
				}
				if orig.StatusCode == 403 || orig.StatusCode == 404 || reGenericGeoDenial.MatchString(orig.Body) {
					c := serviceRestricted("地区受限", "http_probe_restricted")
					c.region = region
					return recordConclusion(m, c)
				}
			}
		}
		c := serviceRestricted("地区受限", "http_probe_restricted")
		c.region = region
		return recordConclusion(m, c)
	}

	if res.StatusCode >= 200 && res.StatusCode < 300 {
		c := inconclusive("未识别到 Netflix 响应特征")
		c.region = region
		return recordConclusion(m, c)
	}
	c := inconclusive(fmt.Sprintf("未识别状态 · HTTP %d", res.StatusCode))
	c.region = region
	return recordConclusion(m, c)
}

// --- 2. YouTube ---

func probeYouTube(ctx context.Context, r *run, m model.Measurement, u *url.URL, endpoint string, headers map[string]string) model.Measurement {
	hdr := cloneHeaderMap(headers)
	if !hasHeaderKey(hdr, "Accept-Language") {
		hdr["Accept-Language"] = "en"
	}
	if isOfficialHost(u.Hostname(), "youtube.com") && !hasHeaderKey(hdr, "Cookie") {
		hdr["Cookie"] = youtubeConsentCookie
	}
	res := serviceFetch(ctx, r, FetchRequest{URL: endpoint, Header: hdr})
	if res.Err != nil || res.NodeErr != nil {
		return classifyServiceFetchError(m, res)
	}
	return recordConclusion(m, judgeYouTube(res))
}

func judgeYouTube(res FetchResult) conclusion {
	region := firstNonEmptyCC(
		firstSubmatch(reYouTubeGL, res.Body),
		firstSubmatch(reJSONCountryCode, res.Body),
		firstSubmatch(reYouTubeShortGL, res.Body),
	)
	if res.StatusCode == 429 {
		c := inconclusive("服务限流")
		c.region = region
		return c
	}
	if isCloudflareChallenge(res) || strings.Contains(strings.ToLower(res.FinalURL), "/sorry/index") {
		c := inconclusive("需要人机验证")
		c.region = region
		return c
	}
	lower := strings.ToLower(res.Body)
	if strings.Contains(lower, "www.google.cn") {
		c := serviceRestricted("地区受限", "http_probe_restricted")
		c.region = "CN"
		return c
	}
	if strings.Contains(lower, "youtube premium is not available in your country") ||
		strings.Contains(lower, "premium is not available in your country") ||
		strings.Contains(lower, "this video is not available in your country") ||
		reGenericGeoDenial.MatchString(res.Body) {
		c := serviceRestricted("地区受限", "http_probe_restricted")
		c.region = region
		return c
	}
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		if strings.Contains(res.Body, "purchaseButtonOverride") ||
			strings.Contains(lower, "start trial") ||
			region != "" ||
			strings.Contains(lower, "youtube premium") ||
			strings.Contains(lower, "innertube_context_gl") {
			c := verified("完整解锁", "http_probe_full")
			c.region = region
			return c
		}
		return inconclusive("未识别到 YouTube 页面特征")
	}
	if res.StatusCode == 403 || res.StatusCode == 451 {
		return inconclusive("触发风控或拒绝访问")
	}
	return inconclusive(fmt.Sprintf("未识别状态 · HTTP %d", res.StatusCode))
}

// --- 3. Disney+ ---

func probeDisney(ctx context.Context, r *run, m model.Measurement, u *url.URL, endpoint string, headers map[string]string) model.Measurement {
	official := isOfficialHost(u.Hostname(), "disneyplus.com")
	const disneyMaxBytes = 512 << 10
	primaryTimeout := serviceHopTimeout(ctx, r, 7*time.Second, 2)
	if !official {
		primaryTimeout = serviceHopTimeout(ctx, r, 0, 1)
	}
	res := serviceFetch(ctx, r, FetchRequest{
		URL:      endpoint,
		MaxBytes: disneyMaxBytes,
		Timeout:  primaryTimeout,
		Header:   browserNavHeaders(headers),
	})
	if res.NodeErr != nil || isNodeError(res.Err) {
		return classifyServiceFetchError(m, res)
	}
	if res.Err == nil {
		c := judgeDisney(res)
		if c.status == model.StatusSuccess || c.status == model.StatusRestricted || !official || (u.Path != "" && u.Path != "/") {
			return recordConclusion(m, c)
		}
	}
	if official && (u.Path == "" || u.Path == "/") && ctx.Err() == nil {
		alt := serviceFetch(ctx, r, FetchRequest{
			URL:      withPath(endpoint, "/home"),
			MaxBytes: disneyMaxBytes,
			Timeout:  serviceHopTimeout(ctx, r, 6*time.Second, 1),
			Header:   browserNavHeaders(headers),
		})
		if alt.Err == nil && alt.NodeErr == nil {
			return recordConclusion(m, judgeDisney(alt))
		}
		if res.Err != nil {
			return classifyServiceFetchError(m, alt)
		}
	}
	if res.Err != nil {
		return classifyServiceFetchError(m, res)
	}
	return recordConclusion(m, judgeDisney(res))
}

func judgeDisney(res FetchResult) conclusion {
	var data struct {
		Country             string `json:"country"`
		CountryCode         string `json:"countryCode"`
		InServiceArea       *bool  `json:"inServiceArea"`
		InSupportedLocation *bool  `json:"inSupportedLocation"`
	}
	_ = json.Unmarshal([]byte(res.Body), &data)

	region := firstNonEmptyCC(
		data.CountryCode,
		data.Country,
		firstSubmatch(reDisneyLocation, res.Body),
		firstSubmatch(reDisneyAvailableLocale, res.Body),
		firstSubmatch(reJSONCountryCode, res.Body),
		firstSubmatch(reJSONCountry, res.Body),
		firstSubmatch(reJSONLocaleCountry, res.Body),
		firstSubmatch(reHTMLAttrLangCountry, res.Body),
		firstSubmatch(reDisneyURLRegion, res.FinalURL),
		firstSubmatch(reDisneyURLRegion, res.HeaderValue("Location")),
	)

	if res.StatusCode == 429 {
		c := inconclusive("服务限流")
		c.region = region
		return c
	}
	if isCloudflareChallenge(res) {
		c := inconclusive("触发风控验证")
		c.region = region
		return c
	}

	lowerURL := strings.ToLower(res.FinalURL + " " + res.HeaderValue("Location"))
	lowerBody := strings.ToLower(res.Body)
	if strings.Contains(lowerURL, "/unavailable") ||
		strings.Contains(lowerURL, "unavailable") ||
		(data.InServiceArea != nil && !*data.InServiceArea) ||
		(data.InSupportedLocation != nil && !*data.InSupportedLocation) ||
		strings.Contains(res.Body, `"hasContent":false`) ||
		strings.Contains(lowerBody, "forbidden-location") ||
		strings.Contains(lowerBody, "sorry, disney+ is not available") ||
		strings.Contains(lowerBody, "disney+ is not available") ||
		reGenericGeoDenial.MatchString(res.Body) {
		c := serviceRestricted("地区受限", "http_probe_restricted")
		c.region = region
		return c
	}

	if res.StatusCode >= 200 && res.StatusCode < 300 {
		if (data.InServiceArea != nil && *data.InServiceArea) ||
			(data.InSupportedLocation != nil && *data.InSupportedLocation) ||
			strings.Contains(lowerBody, "disneyplus") ||
			strings.Contains(lowerBody, "disney+") ||
			strings.Contains(lowerBody, "disney-plus") ||
			strings.Contains(lowerBody, "bamgrid") ||
			strings.Contains(lowerBody, "dssott") ||
			strings.Contains(lowerBody, "starplus") ||
			strings.Contains(lowerBody, `data-testid="hero`) ||
			(region != "" && strings.Contains(lowerBody, "disney")) {
			c := verified("完整解锁", "http_probe_full")
			c.region = region
			return c
		}
		c := inconclusive("未识别到 Disney+ 状态特征")
		c.region = region
		return c
	}
	if res.StatusCode == 403 || res.StatusCode == 451 {
		c := inconclusive("触发风控或拒绝访问")
		c.region = region
		return c
	}
	c := inconclusive(fmt.Sprintf("未识别状态 · HTTP %d", res.StatusCode))
	c.region = region
	return c
}

// --- 4. ChatGPT ---

func fetchTraceSiteRegion(ctx context.Context, r *run, traceURL string) string {
	timeout := 3 * time.Second
	if st := r.engine.serviceTimeout(); st < timeout {
		timeout = st
	}
	trace := serviceFetch(ctx, r, FetchRequest{URL: traceURL, Timeout: timeout, MaxBytes: 4096, NoRedirect: true})
	if trace.Err == nil && trace.NodeErr == nil && trace.StatusCode == 200 {
		loc, _ := parseTraceLoc(trace.Body)
		return loc
	}
	return ""
}

func probeChatGPT(ctx context.Context, r *run, m model.Measurement, u *url.URL, endpoint string, headers map[string]string) model.Measurement {
	official := isOfficialHost(u.Hostname(), "chatgpt.com", "chat.openai.com")
	if official && !strings.HasSuffix(u.Path, "/cdn-cgi/trace") {
		webRes := serviceFetch(ctx, r, FetchRequest{URL: endpoint, Header: cloneHeaderMap(headers)})
		if webRes.Err != nil || webRes.NodeErr != nil {
			return classifyServiceFetchError(m, webRes)
		}
		siteLoc := fetchTraceSiteRegion(ctx, r, withPath(endpoint, "/cdn-cgi/trace"))
		iosRes := serviceFetch(ctx, r, FetchRequest{URL: "https://ios.chat.openai.com/", Header: cloneHeaderMap(headers)})

		c := judgeChatGPTOfficial(webRes, iosRes, siteLoc)
		return recordConclusion(m, c)
	}

	res := serviceFetch(ctx, r, FetchRequest{URL: endpoint, Header: cloneHeaderMap(headers)})
	if res.Err != nil || res.NodeErr != nil {
		return classifyServiceFetchError(m, res)
	}
	c := judgeChatGPT(res)
	if official && c.siteRegion == "" && ctx.Err() == nil {
		c.siteRegion = fetchTraceSiteRegion(ctx, r, withPath(endpoint, "/cdn-cgi/trace"))
		if c.region == "" {
			c.region = c.siteRegion
		}
	}
	return recordConclusion(m, c)
}

func webHasChatGPTSignal(res FetchResult) bool {
	if res.StatusCode == 302 || res.StatusCode == 307 {
		loc := strings.ToLower(res.HeaderValue("Location"))
		if strings.Contains(loc, "unsupported") || strings.Contains(loc, "unavailable") || strings.Contains(loc, "blocked") {
			return false
		}
		return strings.Contains(loc, "chatgpt.com") || strings.Contains(loc, "openai.com") ||
			strings.Contains(loc, "auth0") || strings.Contains(loc, "/auth/") || strings.Contains(loc, "/login")
	}
	if res.StatusCode == 200 || res.StatusCode == 401 {
		lower := strings.ToLower(res.Body)
		return strings.Contains(lower, "chatgpt") || strings.Contains(lower, "openai") ||
			strings.Contains(lower, "oai") || strings.Contains(lower, "__next") ||
			strings.Contains(lower, "unauthorized") || strings.Contains(lower, "detail")
	}
	return false
}

func judgeChatGPTOfficial(webRes, iosRes FetchResult, siteLoc string) conclusion {
	if siteLoc != "" && unsupportedOpenAIRegions[siteLoc] {
		c := serviceRestricted("地区受限", "http_probe_restricted")
		c.region = siteLoc
		c.siteRegion = siteLoc
		return c
	}
	iosBody := iosRes.Body
	if reOpenAIUnsupported.MatchString(webRes.Body) ||
		reOpenAIUnsupported.MatchString(iosBody) ||
		strings.Contains(strings.ToLower(iosBody), "blocked_why_headline") {
		c := serviceRestricted("地区受限", "http_probe_restricted")
		c.region = siteLoc
		c.siteRegion = siteLoc
		return c
	}
	if webRes.StatusCode == 429 || iosRes.StatusCode == 429 {
		c := inconclusive("服务限流")
		c.siteRegion = siteLoc
		return c
	}
	if isCloudflareChallenge(webRes) || isCloudflareChallenge(iosRes) {
		c := inconclusive("需要人机验证")
		c.siteRegion = siteLoc
		return c
	}
	webOK := webHasChatGPTSignal(webRes)
	disallowedISP := iosRes.Err == nil && iosRes.NodeErr == nil &&
		strings.Contains(iosBody, "cf_details") &&
		(strings.Contains(iosBody, "(1)") || strings.Contains(iosBody, "(2)"))
	if disallowedISP {
		if webOK {
			c := partialUnlock("仅网页可用", "http_probe_partial", "仅网页")
			c.region = siteLoc
			c.siteRegion = siteLoc
			return c
		}
		c := serviceRestricted("ISP 受限", "http_probe_restricted")
		c.region = siteLoc
		c.siteRegion = siteLoc
		return c
	}
	if iosRes.Err != nil || iosRes.NodeErr != nil {
		c := inconclusive("客户端接口探测未完成")
		c.siteRegion = siteLoc
		return c
	}
	if iosRes.StatusCode >= 500 || iosRes.StatusCode == 0 {
		c := inconclusive(fmt.Sprintf("客户端接口异常 · HTTP %d", iosRes.StatusCode))
		c.siteRegion = siteLoc
		return c
	}
	if webOK {
		c := verified("完整解锁", "http_probe_full")
		c.region = siteLoc
		c.siteRegion = siteLoc
		return c
	}
	if webRes.StatusCode == 403 {
		c := inconclusive("触发风控或拒绝访问")
		c.siteRegion = siteLoc
		return c
	}
	if webRes.StatusCode == 200 || webRes.StatusCode == 401 {
		c := inconclusive("未识别到 ChatGPT 响应特征")
		c.siteRegion = siteLoc
		return c
	}
	c := inconclusive(fmt.Sprintf("未识别状态 · HTTP %d", webRes.StatusCode))
	c.siteRegion = siteLoc
	return c
}

func judgeChatGPT(res FetchResult) conclusion {
	if loc, host := parseTraceLoc(res.Body); loc != "" && host != "" {
		if unsupportedOpenAIRegions[loc] {
			c := serviceRestricted("地区受限", "http_probe_restricted")
			c.region = loc
			c.siteRegion = loc
			return c
		}
		c := verified("地区可用", "http_probe_full")
		c.region = loc
		c.siteRegion = loc
		return c
	}
	if res.StatusCode == 429 {
		return inconclusive("服务限流")
	}
	if reOpenAIUnsupported.MatchString(res.Body) || strings.Contains(strings.ToLower(res.Body), "blocked_why_headline") {
		return serviceRestricted("地区受限", "http_probe_restricted")
	}
	if isCloudflareChallenge(res) {
		return inconclusive("需要人机验证")
	}
	if strings.Contains(res.Body, "cf_details") && (strings.Contains(res.Body, "(1)") || strings.Contains(res.Body, "(2)")) {
		return partialUnlock("仅网页可用", "http_probe_partial", "仅网页")
	}
	if res.StatusCode == 403 {
		return inconclusive("触发风控或拒绝访问")
	}
	if res.StatusCode == 200 || res.StatusCode == 401 {
		lower := strings.ToLower(res.Body)
		if strings.Contains(lower, "chatgpt") || strings.Contains(lower, "openai") ||
			strings.Contains(lower, "oai") || strings.Contains(lower, "__next") ||
			strings.Contains(lower, "unauthorized") || strings.Contains(lower, "detail") {
			return verified("完整解锁", "http_probe_full")
		}
		return inconclusive("未识别到 ChatGPT 响应特征")
	}
	return inconclusive(fmt.Sprintf("未识别状态 · HTTP %d", res.StatusCode))
}

// --- 5. OpenAI API ---

func probeOpenAI(ctx context.Context, r *run, m model.Measurement, u *url.URL, endpoint string, headers map[string]string) model.Measurement {
	if u.Scheme == "https" && u.Host == "api.openai.com" && u.User == nil {
		key := strings.TrimSpace(os.Getenv("SHIONE_OPENAI_PROBE_KEY"))
		modelName := strings.TrimSpace(os.Getenv("SHIONE_OPENAI_PROBE_MODEL"))
		if key != "" && modelName != "" {
			token := challenge()
			payload, _ := json.Marshal(map[string]any{
				"model":             modelName,
				"input":             "Reply with exactly " + token,
				"max_output_tokens": 64,
				"store":             false,
			})
			req := FetchRequest{
				URL:        "https://api.openai.com/v1/responses",
				Method:     http.MethodPost,
				Header:     map[string]string{"Authorization": "Bearer " + key, "Content-Type": "application/json"},
				Body:       string(payload),
				NoRedirect: true,
			}
			res := serviceFetch(ctx, r, req)
			if res.Err != nil || res.NodeErr != nil {
				return classifyServiceFetchError(m, res)
			}
			return recordConclusion(m, judgeOpenAI(res, token))
		}
		if u.Path == "" || u.Path == "/" {
			endpoint = withPath(endpoint, "/v1/models")
		}
	}
	res := serviceFetch(ctx, r, FetchRequest{URL: endpoint, Header: cloneHeaderMap(headers)})
	if res.Err != nil || res.NodeErr != nil {
		return classifyServiceFetchError(m, res)
	}
	return recordConclusion(m, judgeOpenAI(res, ""))
}

func judgeOpenAI(res FetchResult, token string) conclusion {
	if loc, host := parseTraceLoc(res.Body); loc != "" && host != "" {
		if unsupportedOpenAIRegions[loc] {
			c := serviceRestricted("地区受限", "http_probe_restricted")
			c.region = loc
			c.siteRegion = loc
			return c
		}
		c := verified("地区可用", "http_probe_full")
		c.region = loc
		c.siteRegion = loc
		return c
	}

	var data struct {
		Error struct {
			Code    string `json:"code"`
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
		Object string `json:"object"`
		Status string `json:"status"`
		Output []struct {
			Type, Role, Status string
			Content            []struct{ Type, Text string }
		} `json:"output"`
	}
	_ = json.Unmarshal([]byte(res.Body), &data)

	if data.Error.Code == "unsupported_country_region_territory" || reOpenAIUnsupported.MatchString(res.Body) {
		return serviceRestricted("地区受限", "http_probe_restricted")
	}
	if res.StatusCode == 429 {
		return inconclusive("服务限流")
	}
	if isCloudflareChallenge(res) {
		return inconclusive("需要人机验证")
	}
	if token != "" {
		if res.StatusCode == 200 && data.Status == "completed" {
			for _, o := range data.Output {
				if o.Role == "assistant" && o.Type == "message" && o.Status == "completed" {
					for _, part := range o.Content {
						if part.Type == "output_text" && strings.TrimSpace(part.Text) == token {
							return verified("已生成回复", "responses_challenge")
						}
					}
				}
			}
		}
		return inconclusive("未验证生成")
	}
	if res.StatusCode == 401 {
		lower := strings.ToLower(res.Body)
		if data.Error.Code == "invalid_api_key" ||
			data.Error.Type == "invalid_request_error" ||
			strings.Contains(lower, "invalid_api_key") ||
			strings.Contains(lower, "missing") ||
			strings.Contains(lower, "bearer") ||
			strings.Contains(lower, "api key") ||
			strings.Contains(lower, "unauthorized") ||
			strings.Contains(lower, `"error"`) {
			return verified("地区可用", "http_probe_full")
		}
		return inconclusive("需要授权")
	}
	if res.StatusCode == 200 {
		if data.Object == "list" || strings.Contains(strings.ToLower(res.Body), `"data"`) || strings.Contains(strings.ToLower(res.Body), "openai") {
			return verified("地区可用", "http_probe_full")
		}
		return inconclusive("未识别到 OpenAI 响应特征")
	}
	if res.StatusCode == 403 {
		return inconclusive("触发风控或拒绝访问")
	}
	return inconclusive(fmt.Sprintf("未识别状态 · HTTP %d", res.StatusCode))
}

// --- 6. Claude ---

func probeClaude(ctx context.Context, r *run, m model.Measurement, u *url.URL, endpoint string, headers map[string]string) model.Measurement {
	res := serviceFetch(ctx, r, FetchRequest{URL: endpoint, Header: cloneHeaderMap(headers)})
	if res.Err != nil || res.NodeErr != nil {
		return classifyServiceFetchError(m, res)
	}
	siteLoc := ""
	official := isOfficialHost(u.Hostname(), "claude.ai")
	if official && ctx.Err() == nil {
		siteLoc = fetchTraceSiteRegion(ctx, r, withPath(endpoint, "/cdn-cgi/trace"))
	}
	c := judgeClaude(res, siteLoc)
	// Official claude.ai now routinely answers non-browser HTTP clients with a
	// Cloudflare Turnstile challenge (HTTP 403 cf-mitigated: challenge). Fall
	// back to Anthropic's unchallenged API endpoint + cdn-cgi/trace region,
	// matching probeChatGPT's official fallback strategy.
	if official && c.status == model.StatusUnknown && isCloudflareChallenge(res) && ctx.Err() == nil {
		if siteLoc != "" && unsupportedClaudeRegions[siteLoc] {
			rc := serviceRestricted("地区受限", "http_probe_restricted")
			rc.region = siteLoc
			rc.siteRegion = siteLoc
			return recordConclusion(m, rc)
		}
		apiHdr := cloneHeaderMap(headers)
		apiHdr["Content-Type"] = "application/json"
		apiHdr["anthropic-version"] = "2023-06-01"
		apiRes := serviceFetch(ctx, r, FetchRequest{
			URL:    "https://api.anthropic.com/v1/messages",
			Method: http.MethodPost,
			Header: apiHdr,
			Body:   "{}",
		})
		if apiRes.Err == nil && apiRes.NodeErr == nil {
			apiLower := strings.ToLower(apiRes.Body)
			if apiRes.StatusCode == 403 && (strings.Contains(apiLower, "request_not_allowed") ||
				strings.Contains(apiLower, "not available") ||
				strings.Contains(apiLower, "country") ||
				strings.Contains(apiLower, "region") ||
				strings.Contains(apiLower, "unsupported")) {
				rc := serviceRestricted("地区受限", "http_probe_restricted")
				rc.region = siteLoc
				rc.siteRegion = siteLoc
				return recordConclusion(m, rc)
			}
			if apiRes.StatusCode == 401 && (strings.Contains(apiLower, "authentication_error") || strings.Contains(apiLower, "x-api-key")) {
				vc := verified("完整解锁", "http_probe_full")
				vc.region = siteLoc
				vc.siteRegion = siteLoc
				return recordConclusion(m, vc)
			}
		}
	}
	return recordConclusion(m, c)
}

func judgeClaude(res FetchResult, siteLoc string) conclusion {
	lowerURL := strings.ToLower(res.FinalURL + " " + res.HeaderValue("Location"))
	lowerBody := strings.ToLower(res.Body)

	if strings.Contains(lowerURL, "app-unavailable-in-region") ||
		strings.Contains(lowerURL, "/unavailable") ||
		strings.Contains(lowerURL, "unavailable") ||
		strings.Contains(lowerBody, "app-unavailable-in-region") ||
		strings.Contains(lowerBody, "not available in your region") ||
		strings.Contains(lowerBody, "claude is not available") ||
		reGenericGeoDenial.MatchString(res.Body) {
		c := serviceRestricted("地区受限", "http_probe_restricted")
		c.region = siteLoc
		c.siteRegion = siteLoc
		return c
	}
	if res.StatusCode == 429 {
		c := inconclusive("服务限流")
		c.siteRegion = siteLoc
		return c
	}
	if isCloudflareChallenge(res) {
		c := inconclusive("需要人机验证")
		c.siteRegion = siteLoc
		return c
	}
	if res.StatusCode == 403 {
		c := inconclusive("触发风控或拒绝访问")
		c.siteRegion = siteLoc
		return c
	}
	if res.StatusCode == 200 || res.StatusCode == 302 || res.StatusCode == 307 || res.StatusCode == 401 {
		if strings.Contains(lowerBody, "claude") ||
			strings.Contains(lowerBody, "anthropic") ||
			strings.Contains(lowerURL, "/login") ||
			siteLoc != "" {
			c := verified("完整解锁", "http_probe_full")
			c.region = siteLoc
			c.siteRegion = siteLoc
			return c
		}
		return inconclusive("未识别到 Claude 响应特征")
	}
	c := inconclusive(fmt.Sprintf("未识别状态 · HTTP %d", res.StatusCode))
	c.siteRegion = siteLoc
	return c
}

// --- 7. Microsoft Copilot ---

func probeCopilot(ctx context.Context, r *run, m model.Measurement, u *url.URL, endpoint string, headers map[string]string) model.Measurement {
	res := serviceFetch(ctx, r, FetchRequest{URL: endpoint, Header: cloneHeaderMap(headers)})
	if res.Err != nil || res.NodeErr != nil {
		return classifyServiceFetchError(m, res)
	}
	chatOK := false
	chatChecked := false
	if isOfficialHost(u.Hostname(), "copilot.microsoft.com") && ctx.Err() == nil {
		chatRes := serviceFetch(ctx, r, FetchRequest{
			URL:    withPath(endpoint, "/turing/conversation/chats") + "?bundleVersion=1.1342.3-cplt.12",
			Header: cloneHeaderMap(headers),
		})
		if chatRes.Err == nil && chatRes.NodeErr == nil {
			chatChecked = true
			var payload struct {
				Chats  []json.RawMessage `json:"chats"`
				Result struct {
					Value string `json:"value"`
				} `json:"result"`
			}
			if err := json.Unmarshal([]byte(chatRes.Body), &payload); err == nil {
				if strings.EqualFold(payload.Result.Value, "Success") ||
					(chatRes.StatusCode == 200 && payload.Chats != nil && payload.Result.Value == "") {
					chatOK = true
				}
			}
		}
	}
	return recordConclusion(m, judgeCopilot(res, chatChecked, chatOK))
}

func judgeCopilot(res FetchResult, chatChecked, chatOK bool) conclusion {
	region := firstNonEmptyCC(
		firstSubmatch(reCopilotRevIpCC, res.Body),
		firstSubmatch(reCopilotMarket, res.HeaderValue("Set-Cookie")),
		firstSubmatch(reCopilotMarket, res.FinalURL),
		firstSubmatch(reCopilotMarket, res.Body),
		firstSubmatch(reJSONCountryCode, res.Body),
	)
	if res.StatusCode == 429 {
		c := inconclusive("服务限流")
		c.region = region
		return c
	}
	if isCloudflareChallenge(res) {
		c := inconclusive("需要人机验证")
		c.region = region
		return c
	}
	lowerURL := strings.ToLower(res.FinalURL + " " + res.HeaderValue("Location"))
	lowerBody := strings.ToLower(res.Body)
	if strings.Contains(lowerURL, "cn.bing.com") ||
		strings.Contains(lowerURL, "unavailable") ||
		strings.Contains(lowerBody, "copilot is not available") ||
		strings.Contains(lowerBody, "copilot isn't available") ||
		reGenericGeoDenial.MatchString(res.Body) {
		c := serviceRestricted("地区受限", "http_probe_restricted")
		c.region = region
		return c
	}
	if chatChecked {
		if chatOK {
			c := verified("完整解锁", "http_probe_full")
			c.region = region
			return c
		}
		if region == "CN" || region == "HK" || region == "RU" {
			c := serviceRestricted("地区受限", "http_probe_restricted")
			c.region = region
			return c
		}
	}
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		if region == "CN" || region == "HK" {
			c := serviceRestricted("地区受限", "http_probe_restricted")
			c.region = region
			return c
		}
		if strings.Contains(lowerBody, "copilot") ||
			strings.Contains(lowerBody, "bing") ||
			strings.Contains(lowerBody, "microsoft") ||
			region != "" {
			c := verified("完整解锁", "http_probe_full")
			c.region = region
			return c
		}
		return inconclusive("未识别到 Copilot 响应特征")
	}
	if res.StatusCode == 403 || res.StatusCode == 451 {
		c := inconclusive("触发风控或拒绝访问")
		c.region = region
		return c
	}
	c := inconclusive(fmt.Sprintf("未识别状态 · HTTP %d", res.StatusCode))
	c.region = region
	return c
}

// --- 8. Spotify ---

func probeSpotify(ctx context.Context, r *run, m model.Measurement, u *url.URL, endpoint string, headers map[string]string) model.Measurement {
	res := serviceFetch(ctx, r, FetchRequest{URL: endpoint, Header: cloneHeaderMap(headers)})
	if res.Err != nil || res.NodeErr != nil {
		return classifyServiceFetchError(m, res)
	}
	c := judgeSpotify(res)
	// Align with RegionRestrictionCheck: if open.spotify.com didn't expose geoCountry, probe signup page.
	if c.region == "" && isOfficialHost(u.Hostname(), "spotify.com") && !strings.Contains(u.Path, "signup") && ctx.Err() == nil {
		signup := serviceFetch(ctx, r, FetchRequest{URL: "https://www.spotify.com/tw/signup", Header: cloneHeaderMap(headers)})
		if signup.Err == nil && signup.NodeErr == nil {
			if sc := judgeSpotify(signup); sc.region != "" || sc.status == model.StatusRestricted {
				c = sc
			}
		}
	}
	return recordConclusion(m, c)
}

func judgeSpotify(res FetchResult) conclusion {
	region := firstNonEmptyCC(
		firstSubmatch(reSpotifyGeoCountry, res.Body),
		firstSubmatch(reJSONCountryCode, res.Body),
		firstSubmatch(reJSONCountry, res.Body),
		firstSubmatch(reSpotifyMarket, res.Body),
		firstSubmatch(reSpotifyURLIntl, res.FinalURL),
	)
	if res.StatusCode == 429 {
		c := inconclusive("服务限流")
		c.region = region
		return c
	}
	if isCloudflareChallenge(res) {
		c := inconclusive("触发风控验证")
		c.region = region
		return c
	}
	lowerURL := strings.ToLower(res.FinalURL + " " + res.HeaderValue("Location"))
	lowerBody := strings.ToLower(res.Body)
	if strings.Contains(lowerURL, "/not-available") ||
		strings.Contains(lowerURL, "/unavailable") ||
		strings.Contains(lowerBody, `"is_country_launched":false`) ||
		strings.Contains(lowerBody, "spotify is currently not available in your country") ||
		reGenericGeoDenial.MatchString(res.Body) {
		c := serviceRestricted("地区受限", "http_probe_restricted")
		c.region = region
		return c
	}
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		if region != "" || strings.Contains(lowerBody, "spotify") || strings.Contains(lowerBody, `"is_country_launched":true`) {
			c := verified("完整解锁", "http_probe_full")
			c.region = region
			return c
		}
		return inconclusive("未识别到 Spotify 响应特征")
	}
	if res.StatusCode == 403 || res.StatusCode == 451 {
		c := inconclusive("触发风控或拒绝访问")
		c.region = region
		return c
	}
	c := inconclusive(fmt.Sprintf("未识别状态 · HTTP %d", res.StatusCode))
	c.region = region
	return c
}

// --- 9. TikTok ---

func probeTikTok(ctx context.Context, r *run, m model.Measurement, u *url.URL, endpoint string, headers map[string]string) model.Measurement {
	official := isOfficialHost(u.Hostname(), "tiktok.com")
	storeRegion := ""
	// Official tiktok.com homepage is heavy and frequently stalls non-browser
	// clients; probe the lightweight store_region API first and fall back to the
	// main page only when the API cannot yield a definitive decision.
	if official && !strings.Contains(u.Path, "store_region") {
		apiHdr := cloneHeaderMap(headers)
		if !hasHeaderKey(apiHdr, "Accept") {
			apiHdr["Accept"] = "application/json, text/plain, */*"
		}
		if !hasHeaderKey(apiHdr, "Referer") {
			apiHdr["Referer"] = "https://www.tiktok.com/"
		}
		postRes := serviceFetch(ctx, r, FetchRequest{
			URL:      withPath(endpoint, "/passport/web/store_region/"),
			Method:   http.MethodPost,
			MaxBytes: 32 << 10,
			Timeout:  serviceHopTimeout(ctx, r, 4*time.Second, 2),
			Header:   apiHdr,
		})
		if postRes.NodeErr != nil || isNodeError(postRes.Err) {
			return classifyServiceFetchError(m, postRes)
		}
		if postRes.Err == nil {
			storeRegion = firstNonEmptyCC(
				firstSubmatch(reTikTokStoreRegion, postRes.Body),
				firstSubmatch(reTikTokCookie, postRes.HeaderValue("Set-Cookie")),
				firstSubmatch(reTikTokBodyRegion, postRes.Body),
			)
			if storeRegion != "" {
				if storeRegion == "CN" || storeRegion == "HK" {
					c := serviceRestricted("地区受限", "http_probe_restricted")
					c.region = storeRegion
					c.regionSource = "区域接口"
					return recordConclusion(m, c)
				}
				if postRes.StatusCode >= 200 && postRes.StatusCode < 300 {
					c := verified("完整解锁", "http_probe_full")
					c.region = storeRegion
					c.regionSource = "区域接口"
					return recordConclusion(m, c)
				}
			}
			finalLower := strings.TrimRight(strings.TrimSpace(strings.ToLower(postRes.FinalURL)), "/")
			locLower := strings.TrimRight(strings.TrimSpace(strings.ToLower(postRes.HeaderValue("Location"))), "/")
			if strings.HasSuffix(finalLower, "/about") || strings.HasSuffix(locLower, "/about") ||
				strings.Contains(finalLower+" "+locLower, "/status") {
				c := serviceRestricted("地区受限", "http_probe_restricted")
				c.region = storeRegion
				return recordConclusion(m, c)
			}
		}
	}

	mainTimeout := serviceHopTimeout(ctx, r, 6*time.Second, 1)
	if !official {
		mainTimeout = serviceHopTimeout(ctx, r, 0, 1)
	}
	res := serviceFetch(ctx, r, FetchRequest{
		URL:      endpoint,
		MaxBytes: 512 << 10,
		Timeout:  mainTimeout,
		Header:   browserNavHeaders(headers),
	})
	if res.Err != nil || res.NodeErr != nil {
		return classifyServiceFetchError(m, res)
	}
	return recordConclusion(m, judgeTikTok(res, storeRegion))
}

func judgeTikTok(res FetchResult, storeRegion string) conclusion {
	cookieCC := firstSubmatch(reTikTokCookie, res.HeaderValue("Set-Cookie"))
	bodyCC := firstNonEmptyCC(
		storeRegion,
		firstSubmatch(reTikTokStoreRegion, res.Body),
		firstSubmatch(reTikTokBodyRegion, res.Body),
		firstSubmatch(reJSONCountry, res.Body),
	)
	region := firstNonEmptyCC(cookieCC, bodyCC)
	regionSource := ""
	if cookieCC != "" {
		regionSource = "站点 Cookie"
	} else if bodyCC != "" {
		regionSource = "区域接口"
	}

	if res.StatusCode == 429 {
		c := inconclusive("服务限流")
		c.region = region
		c.regionSource = regionSource
		return c
	}
	if isCloudflareChallenge(res) {
		c := inconclusive("需要人机验证")
		c.region = region
		c.regionSource = regionSource
		return c
	}

	finalLower := strings.TrimRight(strings.TrimSpace(strings.ToLower(res.FinalURL)), "/")
	locLower := strings.TrimRight(strings.TrimSpace(strings.ToLower(res.HeaderValue("Location"))), "/")
	lowerURL := finalLower + " " + locLower
	lowerBody := strings.ToLower(res.Body)
	// Normal unlocked TikTok SPA HTML embeds client-side i18n error strings
	// such as "acct_geo_block_restriction_error_desc":"...not available in your country or region.",
	// so only apply the generic body denial regex when the response is not the
	// normal TikTok web application shell.
	isTikTokAppShell := strings.Contains(res.Body, "acct_geo_block_restriction") ||
		strings.Contains(res.Body, "__UNIVERSAL_DATA_FOR_REHYDRATION__") ||
		strings.Contains(res.Body, "SIGI_STATE")
	if strings.HasSuffix(finalLower, "/about") ||
		strings.HasSuffix(locLower, "/about") ||
		strings.Contains(lowerURL, "/status") ||
		strings.Contains(lowerURL, "landing") ||
		strings.Contains(lowerBody, "tiktok is currently unavailable") ||
		(!isTikTokAppShell && reGenericGeoDenial.MatchString(res.Body)) ||
		region == "CN" || region == "HK" {
		c := serviceRestricted("地区受限", "http_probe_restricted")
		c.region = region
		c.regionSource = regionSource
		return c
	}

	if res.StatusCode >= 200 && res.StatusCode < 300 {
		if region != "" {
			c := verified("完整解锁", "http_probe_full")
			c.region = region
			c.regionSource = regionSource
			return c
		}
		return inconclusive("未识别到 TikTok 地区特征")
	}
	if res.StatusCode == 403 || res.StatusCode == 451 {
		c := inconclusive("触发风控或拒绝访问")
		c.region = region
		c.regionSource = regionSource
		return c
	}
	c := inconclusive(fmt.Sprintf("未识别状态 · HTTP %d", res.StatusCode))
	c.region = region
	c.regionSource = regionSource
	return c
}

// --- 10. Viu ---

func probeViu(ctx context.Context, r *run, m model.Measurement, u *url.URL, endpoint string, headers map[string]string) model.Measurement {
	res := serviceFetch(ctx, r, FetchRequest{URL: endpoint, Header: cloneHeaderMap(headers)})
	if res.Err != nil || res.NodeErr != nil {
		return classifyServiceFetchError(m, res)
	}
	return recordConclusion(m, judgeViu(res))
}

func judgeViu(res FetchResult) conclusion {
	region := firstNonEmptyCC(
		firstSubmatch(reViuURLRegion, res.FinalURL),
		firstSubmatch(reViuURLRegion, res.HeaderValue("Location")),
		firstSubmatch(reJSONCountryCode, res.Body),
		firstSubmatch(reJSONCountry, res.Body),
		firstSubmatch(reViuAreaID, res.Body),
	)
	if res.StatusCode == 429 {
		c := inconclusive("服务限流")
		c.region = region
		return c
	}
	if isCloudflareChallenge(res) {
		c := inconclusive("触发风控验证")
		c.region = region
		return c
	}
	lowerURL := strings.ToLower(res.FinalURL + " " + res.HeaderValue("Location"))
	lowerBody := strings.ToLower(res.Body)
	if strings.Contains(lowerURL, "no-service") ||
		strings.Contains(lowerURL, "/unavailable") ||
		strings.Contains(lowerBody, "no-service") ||
		strings.Contains(lowerBody, "block access") ||
		strings.Contains(lowerBody, "viu is not available") ||
		reGenericGeoDenial.MatchString(res.Body) {
		c := serviceRestricted("地区受限", "http_probe_restricted")
		c.region = region
		return c
	}
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		if region != "" || strings.Contains(lowerBody, "viu.com") || strings.Contains(lowerBody, "/ott/") || strings.Contains(lowerBody, "viu") {
			c := verified("完整解锁", "http_probe_full")
			c.region = region
			return c
		}
		return inconclusive("未识别到 Viu 响应特征")
	}
	if res.StatusCode == 403 || res.StatusCode == 451 {
		c := inconclusive("触发风控或拒绝访问")
		c.region = region
		return c
	}
	c := inconclusive(fmt.Sprintf("未识别状态 · HTTP %d", res.StatusCode))
	c.region = region
	return c
}

// --- 11. Bilibili ---

func probeBilibili(ctx context.Context, r *run, m model.Measurement, u *url.URL, endpoint string, headers map[string]string) model.Measurement {
	res := serviceFetch(ctx, r, FetchRequest{URL: endpoint, Header: cloneHeaderMap(headers)})
	if res.Err != nil || res.NodeErr != nil {
		return classifyServiceFetchError(m, res)
	}
	return recordConclusion(m, judgeBilibili(res))
}

func judgeBilibili(res FetchResult) conclusion {
	if res.StatusCode == 429 || res.StatusCode == 412 {
		return inconclusive("服务限流风控")
	}
	var data struct {
		Code    *int   `json:"code"`
		Message string `json:"message"`
		Data    struct {
			CountryCode int    `json:"country_code"`
			Country     string `json:"country"`
		} `json:"data"`
	}
	if json.Unmarshal([]byte(res.Body), &data) == nil && data.Code != nil {
		switch *data.Code {
		case -10403:
			return serviceRestricted("内容地区受限", "http_probe_restricted")
		case -412:
			return inconclusive("服务限流风控")
		case 0:
			// Support api.bilibili.com/x/web-interface/zone country_code mapping.
			if data.Data.CountryCode != 0 {
				switch data.Data.CountryCode {
				case 86:
					c := verified("完整解锁", "http_probe_full")
					c.region = "CN"
					return c
				case 886:
					c := verified("完整解锁", "http_probe_full")
					c.region = "TW"
					return c
				case 852:
					c := verified("完整解锁", "http_probe_full")
					c.region = "HK"
					return c
				case 853:
					c := verified("完整解锁", "http_probe_full")
					c.region = "MO"
					return c
				default:
					return serviceRestricted("内容地区受限", "http_probe_restricted")
				}
			}
			return verified("完整解锁", "http_probe_full")
		}
	}
	lower := strings.ToLower(res.Body)
	if strings.Contains(res.Body, "抱歉，根据版权方要求") ||
		strings.Contains(res.Body, "地区限制") ||
		reGenericGeoDenial.MatchString(res.Body) {
		return serviceRestricted("内容地区受限", "http_probe_restricted")
	}
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		if strings.Contains(res.Body, "__INITIAL_STATE__") ||
			strings.Contains(res.Body, "__playinfo__") ||
			strings.Contains(lower, "bilibili") {
			return verified("完整解锁", "http_probe_full")
		}
		return inconclusive("未识别到哔哩哔哩响应特征")
	}
	if res.StatusCode == 403 {
		return inconclusive("服务拒绝访问")
	}
	return inconclusive(fmt.Sprintf("未识别状态 · HTTP %d", res.StatusCode))
}

// --- 12. Wikipedia ---

func probeWikipedia(ctx context.Context, r *run, m model.Measurement, u *url.URL, endpoint string, headers map[string]string) model.Measurement {
	targetURL := endpoint
	uCopy := *u
	if uCopy.Hostname() == "www.wikipedia.org" {
		uCopy.Host = "en.wikipedia.org"
	}
	uCopy.Path = "/w/api.php"
	uCopy.RawQuery = "action=query&format=json&prop=extracts&exintro=1&explaintext=1&exsentences=2&titles=Earth"
	targetURL = uCopy.String()

	res := serviceFetch(ctx, r, FetchRequest{URL: targetURL, Header: cloneHeaderMap(headers)})
	if res.Err != nil || res.NodeErr != nil {
		return classifyServiceFetchError(m, res)
	}
	return recordConclusion(m, judgeWikipedia(res))
}

func judgeWikipedia(res FetchResult) conclusion {
	if res.StatusCode == 429 {
		return inconclusive("服务限流")
	}
	if res.StatusCode == 403 {
		return inconclusive("服务拒绝访问")
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return inconclusive(fmt.Sprintf("未识别状态 · HTTP %d", res.StatusCode))
	}
	var data struct {
		Query struct {
			Pages map[string]struct {
				PageID         int
				Title, Extract string
			}
		}
	}
	_ = json.Unmarshal([]byte(res.Body), &data)
	for _, p := range data.Query.Pages {
		if p.PageID > 0 && p.Title == "Earth" && len([]rune(strings.TrimSpace(p.Extract))) >= 40 {
			return verified("已读取文章", "article_extract")
		}
	}
	return inconclusive("未取得文章正文")
}

// judgeService evaluates a single HTTP response for a built-in service ID.
// Exposed inside the engine package for focused unit tests.
func judgeService(id string, res FetchResult, token string) conclusion {
	switch id {
	case ServiceOpenAI:
		return judgeOpenAI(res, token)
	case ServiceYouTube:
		return judgeYouTube(res)
	case ServiceDisney:
		return judgeDisney(res)
	case ServiceChatGPT:
		return judgeChatGPT(res)
	case ServiceClaude:
		return judgeClaude(res, "")
	case ServiceCopilot:
		return judgeCopilot(res, false, false)
	case ServiceSpotify:
		return judgeSpotify(res)
	case ServiceTikTok:
		return judgeTikTok(res, "")
	case ServiceViu:
		return judgeViu(res)
	case ServiceBilibili:
		return judgeBilibili(res)
	case ServiceWiki:
		return judgeWikipedia(res)
	default:
		return inconclusive("未识别服务")
	}
}
