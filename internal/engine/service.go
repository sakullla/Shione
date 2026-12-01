package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/tideecho/tideecho/internal/model"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

type serviceRule struct{ ID, Label, Condition string }

var serviceRules = map[string]serviceRule{
	ServiceYouTube:  {ServiceYouTube, "YouTube", "经节点播放指定公开视频，确认正片播放时间推进"},
	ServiceChatGPT:  {ServiceChatGPT, "ChatGPT 网页", "经节点新建匿名网页对话，核对本次随机口令"},
	ServiceOpenAI:   {ServiceOpenAI, "OpenAI API", "经节点调用 Responses API 并核对本次随机口令，使用专用凭据"},
	ServiceWiki:     {ServiceWiki, "Wikipedia", "经节点读取指定百科条目的正文摘要"},
	ServiceDisney:   {ServiceDisney, "Disney+", "经节点读取服务区域资格，播放须有正片证据"},
	ServiceNetflix:  {ServiceNetflix, "Netflix", "经节点读取 Netflix 标题信息，促销与目录地区仅作参考"},
	ServiceTikTok:   {ServiceTikTok, "TikTok", "经节点播放指定 TikTok 视频，主页仅记录服务返回的地区 Cookie"},
	ServiceClaude:   {ServiceClaude, "Claude", "经节点使用 Claude 官网对话，核对助手回复的本次口令"},
	ServiceBilibili: {ServiceBilibili, "哔哩哔哩", "经节点播放指定哔哩哔哩视频，记录播放器推进或内容地区限制"},
	ServiceCopilot:  {ServiceCopilot, "Copilot", "经节点在 Microsoft Copilot 官网验证实际对话及助手回复"},
	ServiceSpotify:  {ServiceSpotify, "Spotify", "经节点检查 Spotify 目标，主页不能验证完整曲目播放"},
	ServiceViu:      {ServiceViu, "Viu", "经节点检查 Viu 目标，页面不能验证正片播放"},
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
	status                    model.MeasurementStatus
	summary, evidence, region string
}

func inconclusive(summary string) conclusion {
	return conclusion{status: model.StatusUnknown, summary: summary}
}
func verified(summary, evidence string) conclusion {
	return conclusion{status: model.StatusSuccess, summary: summary, evidence: evidence}
}
func countryCode(s string) string {
	if len(s) == 2 && s[0] >= 'A' && s[0] <= 'Z' && s[1] >= 'A' && s[1] <= 'Z' && s != "XX" && s != "ZZ" {
		return s
	}
	return ""
}
func recordConclusion(m model.Measurement, c conclusion) model.Measurement {
	m.Status = c.status
	m.HasText = true
	m.Evidence = c.evidence
	m.ServiceRegion = c.region
	m.Text = c.summary
	if c.region != "" {
		m.Text += " · " + c.region
	} else {
		m.Text += " · 地区未披露"
	}
	m.DescribeServiceRegion()
	m.Message = c.summary
	if c.status != model.StatusSuccess {
		m.FailureOwner = model.OwnerService
	}
	return m
}
func challenge() string { var b [8]byte; _, _ = rand.Read(b[:]); return hex.EncodeToString(b[:]) }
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
	if err != nil {
		return recordConclusion(m, inconclusive("服务地址无效"))
	}
	_, isChat := configuredChatSite(item.ID, u)
	if isChat || item.ID == ServiceChatGPT || mediaPage(item.ID, u) != "" {
		c := browserFeature(ctx, r, item.ID, u)
		if item.ID == ServiceChatGPT && u.Scheme == "https" && u.Host == "chatgpt.com" && u.User == nil && ctx.Err() == nil {
			trace := r.fetch(ctx, FetchRequest{URL: "https://chatgpt.com/cdn-cgi/trace", Timeout: 3 * time.Second, MaxBytes: 4096, NoRedirect: true})
			if trace.Err == nil && trace.StatusCode == 200 {
				fields := map[string]string{}
				for _, line := range strings.Split(trace.Body, "\n") {
					k, v, _ := strings.Cut(strings.TrimSpace(line), "=")
					fields[k] = v
				}
				if fields["h"] == "chatgpt.com" {
					m.SiteRegion = countryCode(fields["loc"])
				}
			}
		}
		m = recordConclusion(m, c)
		if m.SiteRegion != "" {
			m.Text += " · 站点入口 " + m.SiteRegion
		}
		return m
	}
	req := FetchRequest{URL: endpoint, Header: parseHeaderMap(target.HTTPHeader), NoRedirect: true}
	token := ""
	switch item.ID {
	case ServiceWiki:
		if u.Hostname() == "www.wikipedia.org" {
			u.Host = "en.wikipedia.org"
		}
		u.Path = "/w/api.php"
		u.RawQuery = "action=query&format=json&prop=extracts&exintro=1&explaintext=1&exsentences=2&titles=Earth"
		req.URL = u.String()
	case ServiceOpenAI:
		if u.Scheme == "https" && u.Host == "api.openai.com" && u.User == nil {
			key := os.Getenv("SHIONE_OPENAI_PROBE_KEY")
			if key == "" {
				return recordConclusion(m, inconclusive("未验证生成 · 需专用密钥"))
			}
			modelName := os.Getenv("SHIONE_OPENAI_PROBE_MODEL")
			if modelName == "" {
				return recordConclusion(m, inconclusive("未配置探测模型"))
			}
			token = challenge()
			data, _ := json.Marshal(map[string]any{"model": modelName, "input": "Reply with exactly " + token, "max_output_tokens": 64, "store": false})
			req = FetchRequest{URL: "https://api.openai.com/v1/responses", Method: "POST", Header: map[string]string{"Authorization": "Bearer " + key, "Content-Type": "application/json"}, Body: string(data), NoRedirect: true}
		}
	}
	res := r.fetch(ctx, req)
	if res.Err != nil || res.NodeErr != nil {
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
	return recordConclusion(m, judgeService(item.ID, res, token))
}

var regionCookie = regexp.MustCompile("(?mi)(?:^|;[ ]*)TTRegionCode=([A-Z]{2})(?:;|$)")

func judgeService(id string, res FetchResult, token string) conclusion {
	c := inconclusive("未验证播放")
	var data struct {
		Country       string
		InServiceArea *bool
		Code          int
		Error         struct{ Code string }
		Query         struct {
			Pages map[string]struct {
				PageID         int
				Title, Extract string
			}
		}
		Status string
		Output []struct {
			Type, Role, Status string
			Content            []struct{ Type, Text string }
		}
	}
	_ = json.Unmarshal([]byte(res.Body), &data)
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		if (id == ServiceOpenAI && data.Error.Code == "unsupported_country_region_territory") || (id == ServiceClaude && strings.Contains(strings.ToLower(res.Body), "not available in your region")) {
			return conclusion{status: model.StatusRestricted, summary: "服务明确限制地区", evidence: "explicit_region_denial"}
		}
		switch res.StatusCode {
		case 401:
			return inconclusive("需要登录或授权")
		case 403, 412:
			return inconclusive("服务拒绝访问")
		case 429:
			return inconclusive("服务限流")
		}
		return inconclusive(fmt.Sprintf("未验证 · HTTP %d", res.StatusCode))
	}
	switch id {
	case ServiceOpenAI:
		if token != "" && data.Status == "completed" {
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
	case ServiceWiki:
		for _, p := range data.Query.Pages {
			if p.PageID > 0 && p.Title == "Earth" && len([]rune(strings.TrimSpace(p.Extract))) >= 40 {
				return verified("已读取文章", "article_extract")
			}
		}
		return inconclusive("未取得文章正文")
	case ServiceDisney:
		c.region = countryCode(data.Country)
		if data.InServiceArea != nil && !*data.InServiceArea {
			c.status = model.StatusRestricted
			c.summary = "服务区域受限"
			c.evidence = "explicit_region_denial"
		}
	case ServiceNetflix:
		c.region = countryCode(data.Country)
	case ServiceTikTok:
		if v := regionCookie.FindStringSubmatch(res.Header["Set-Cookie"]); len(v) == 2 {
			c.region = countryCode(v[1])
		}
	case ServiceBilibili:
		if data.Code == -10403 {
			return conclusion{status: model.StatusRestricted, summary: "内容地区受限", evidence: "explicit_region_denial"}
		}
	case ServiceCopilot, ServiceClaude:
		c.summary = "未验证对话"
	}
	return c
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
