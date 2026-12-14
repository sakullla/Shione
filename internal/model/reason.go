package model

import (
	"regexp"
	"strings"
)

// FriendlyReason maps a raw technical failure message (engine, kernel or
// worker text, usually English) to a short user-facing explanation in Chinese
// and English. ok is false when the message is not recognized; callers then
// keep showing the raw message. The raw message itself is never altered and
// stays available as the technical detail.
func FriendlyReason(raw string) (zh, en string, ok bool) {
	msg := strings.TrimSpace(raw)
	if msg == "" {
		return "", "", false
	}
	lower := strings.ToLower(msg)
	for _, r := range reasonRules {
		if r.match(msg, lower) {
			zh, en = r.zh, r.en
			if r.format != nil {
				zh, en = r.format(msg, lower)
			}
			return zh, en, true
		}
	}
	return "", "", false
}

type reasonRule struct {
	match  func(msg, lower string) bool
	zh, en string
	format func(msg, lower string) (string, string)
}

func has(parts ...string) func(msg, lower string) bool {
	return func(_, lower string) bool {
		for _, p := range parts {
			if !strings.Contains(lower, p) {
				return false
			}
		}
		return true
	}
}

func prefix(p string) func(msg, lower string) bool {
	return func(msg, lower string) bool { return strings.HasPrefix(lower, p) || strings.HasPrefix(msg, p) }
}

var (
	noTargetRe   = regexp.MustCompile(`^no (.+?) targets? (?:is )?configured`)
	dialCountRe  = regexp.MustCompile(`^(\d+)/(\d+) tcp dials`)
	httpStatusRe = regexp.MustCompile(`(?:replied|http) (\d{3})`)
)

var targetLabels = map[string][2]string{
	"entry echo": {"入口回显", "entry echo"},
	"exit echo":  {"出口回显", "exit echo"},
	"udp echo":   {"UDP 回显", "UDP echo"},
	"ip risk":    {"IP 风险", "IP risk"},
	"speedtest":  {"测速", "speed test"},
	"ssh":        {"SSH", "SSH"},
	"dns":        {"DNS", "DNS"},
	"latency":    {"延迟", "latency"},
	"download":   {"下载测速", "download"},
	"upload":     {"上传测速", "upload"},
	"service":    {"服务", "service"},
}

// dialCause names the underlying cause of a failed connection attempt.
func dialCause(lower string) (string, string) {
	switch {
	case strings.Contains(lower, "no such host") || strings.Contains(lower, "server misbehaving") || strings.Contains(lower, "lookup "):
		return "节点地址解析失败", "node address could not be resolved"
	case strings.Contains(lower, "connection refused"):
		return "连接被拒绝", "connection refused"
	case strings.Contains(lower, "connection reset"):
		return "连接被重置", "connection reset"
	case strings.Contains(lower, "eof"):
		return "连接被对端关闭", "connection closed by peer"
	case strings.Contains(lower, "network is unreachable") || strings.Contains(lower, "no route to host"):
		return "网络不可达", "network unreachable"
	case strings.Contains(lower, "timed out") || strings.Contains(lower, "timeout") || strings.Contains(lower, "deadline exceeded"):
		return "握手超时", "handshake timed out"
	case strings.Contains(lower, "certificate") || strings.Contains(lower, "x509"):
		return "TLS 证书校验失败", "TLS certificate rejected"
	case strings.Contains(lower, "authentication") || strings.Contains(lower, "auth failed") || strings.Contains(lower, "unauthorized"):
		return "认证失败", "authentication failed"
	}
	return "", ""
}

func withCause(zh, en, lower string) (string, string) {
	if czh, cen := dialCause(lower); czh != "" {
		return zh + "：" + czh, en + ": " + cen
	}
	return zh, en
}

var reasonRules = []reasonRule{
	// Node server resolved with the subscription's own hosts/dns settings.
	{match: prefix(SubscriptionDNSFailurePrefix), format: func(msg, _ string) (string, string) { return subscriptionDNSReason(msg) }},
	// Fake-IP pollution guard (both subscription DNS and system DNS paths).
	{match: func(_, lower string) bool {
		return strings.Contains(lower, "fake_ip") || strings.Contains(lower, "fake-ip")
	}, zh: resolveFakeIPZH, en: resolveFakeIPEN},

	// Configuration of the backend.
	{match: func(_, lower string) bool { return noTargetRe.MatchString(lower) }, format: func(_, lower string) (string, string) {
		name := noTargetRe.FindStringSubmatch(lower)[1]
		label, ok := targetLabels[name]
		if !ok {
			label = [2]string{name, name}
		}
		return "目标未配置：后端没有配置" + label[0] + "目标", "Target not configured: the backend has no " + label[1] + " target"
	}},
	{match: prefix("未配置 dns 回显目标"), zh: "目标未配置：后端没有配置 DNS 回显目标", en: "Target not configured: the backend has no DNS echo target"},
	{match: has("item is not implemented"), zh: "该后端不支持此检测项", en: "This backend does not support the item"},
	{match: has("item is disabled"), zh: "该检测项已在后端停用", en: "The item is disabled on this backend"},
	{match: has("script is disabled"), zh: "脚本已被管理员停用", en: "The script is disabled by the administrator"},
	{match: has("invalid backend targets"), zh: "后端跳过：检测目标配置无效", en: "Backend skipped: invalid detection targets"},
	{match: has("backend is offline"), zh: "后端跳过：后端离线", en: "Backend skipped: backend offline"},
	{match: has("no selected items are executable"), zh: "后端跳过：所选检测项在此后端的额度内均不可执行", en: "Backend skipped: no selected item fits this backend's budget"},
	{match: has("authorization revoked"), zh: "后端跳过：发起人权限已撤销", en: "Backend skipped: authorization revoked"},
	{match: has("metered worker upgrade required"), zh: "后端跳过：执行器版本过旧，无法计量流量", en: "Backend skipped: worker upgrade required for metering"},
	{match: has("executor unavailable"), zh: "后端跳过：执行器不可用", en: "Backend skipped: executor unavailable"},
	{match: has("cannot verify backend capabilities"), zh: "后端跳过：无法确认后端能力", en: "Backend skipped: capabilities could not be verified"},
	{match: has("worker journal is unavailable"), zh: "后端跳过：执行记录不可用", en: "Backend skipped: worker journal unavailable"},
	{match: has("agent disconnected"), zh: "执行节点已断开", en: "Agent disconnected"},
	{match: has("did not report this attempt"), zh: "执行节点未在时限内返回结果，已中止", en: "The agent did not report before the deadline"},
	{match: has("stayed disconnected"), zh: "执行节点断开超过时限", en: "The agent stayed disconnected past the deadline"},
	{match: has("backend was deleted"), zh: "执行节点已被删除", en: "The agent backend was deleted"},
	{match: has("backend returned neither measurements"), zh: "后端没有返回任何结果", en: "The backend returned no results"},
	{match: has("canceled before execution"), zh: "已取消：尚未开始执行", en: "Canceled before execution"},
	{match: has("legacy recovery attempts exhausted"), zh: "多次重试后仍未完成", en: "Retries exhausted"},

	// DNS region.
	{match: prefix("DNS 回显地址无效"), zh: "DNS 回显目标配置无效", en: "Invalid DNS echo target"},
	{match: prefix("DNS 回显目标配置无效"), zh: "DNS 回显目标配置无效", en: "Invalid DNS echo target"},
	{match: prefix("DNS 回显目标不可达（经节点连接失败）"), format: func(_, lower string) (string, string) {
		return withCause("失败：经节点无法连接 DNS 回显服务", "Failed: the DNS echo service is unreachable through the node", lower)
	}},
	{match: prefix("DNS 回显目标不可达"), zh: "失败：DNS 回显服务不可达", en: "Failed: the DNS echo service is unreachable"},
	{match: prefix("DNS 回显请求超时"), zh: "DNS 回显请求超时", en: "DNS echo request timed out"},
	{match: prefix("DNS 查询超时"), zh: "DNS 查询超时", en: "DNS query timed out"},
	{match: prefix("DNS 回显无结果：回显服务返回 HTTP"), format: func(msg, _ string) (string, string) {
		code := strings.TrimSpace(strings.TrimPrefix(msg, "DNS 回显无结果：回显服务返回 HTTP"))
		return "未知：DNS 回显服务返回 HTTP " + code, "Unknown: the DNS echo service replied HTTP " + code
	}},
	{match: prefix("DNS 回显无结果：响应中没有解析器地址"), zh: "未知：DNS 回显没有给出解析器地址", en: "Unknown: the DNS echo named no resolver"},
	{match: prefix("DNS 回显无结果：应答地址不在"), zh: "未知：应答地址不在 region= 映射表中", en: "Unknown: the answer is not in the region= table"},
	{match: prefix("DNS 回显未给出解析器地区"), zh: "未知：DNS 回显未给出解析器地区", en: "Unknown: the DNS echo gave no resolver region"},
	{match: prefix("节点不支持 UDP"), zh: "不支持：节点不支持 UDP，无法经节点查询 DNS", en: "Unsupported: the node does not support UDP for DNS queries"},
	{match: has("invalid dns tcp packet size"), zh: "DNS 查询失败：DNS 目标不是 DNS 服务器，请改用 DNS 回显目标", en: "DNS query failed: the DNS target is not a DNS server; use a DNS echo target"},
	{match: has("dns query through the node failed"), format: func(_, lower string) (string, string) {
		return withCause("经节点查询 DNS 失败", "DNS query through the node failed", lower)
	}},
	{match: has("prober cannot query dns"), zh: "该后端不能经节点查询 DNS", en: "This backend cannot query DNS through the node"},
	{match: has("udp not supported"), zh: "不支持：节点不支持 UDP", en: "Unsupported: the node does not support UDP"},
	{match: has("network blocks udp"), zh: "UDP 被阻断：未收到回显", en: "UDP blocked: no echo reply"},
	{match: has("empty udp reply"), zh: "UDP 回显为空", en: "Empty UDP reply"},
	{match: has("udp session through node failed"), zh: "经节点建立 UDP 会话失败", en: "UDP session through the node failed"},
	{match: has("udp destination resolve failed"), zh: "UDP 目标解析失败", en: "UDP destination could not be resolved"},

	// Connection through the node.
	{match: has("tcp dials through the node timed out"), zh: "握手超时：经节点建立连接未在时限内完成", en: "Handshake timed out: connecting through the node did not finish in time"},
	{match: has("tcp dials through the node failed"), format: func(msg, lower string) (string, string) {
		zh, en := "经节点建立连接失败", "Connecting through the node failed"
		if m := dialCountRe.FindStringSubmatch(lower); m != nil && strings.Contains(lower, "count as rtt loss") {
			return "部分连接失败（" + m[1] + "/" + m[2] + " 次），已计入丢包", "Some connections failed (" + m[1] + "/" + m[2] + "), counted as loss"
		}
		return withCause(zh, en, lower)
	}},
	{match: has("tcp dials timed out after"), format: func(_, lower string) (string, string) {
		if m := dialCountRe.FindStringSubmatch(lower); m != nil {
			return "部分连接超时（" + m[1] + "/" + m[2] + " 次），已计入丢包", "Some connections timed out (" + m[1] + "/" + m[2] + "), counted as loss"
		}
		return "连接超时", "Connection timed out"
	}},
	{match: func(_, lower string) bool {
		return strings.HasPrefix(lower, "all ") && strings.Contains(lower, "tcp dials timed out")
	}, zh: "全部连接超时", en: "Every connection timed out"},
	{match: has("failed to create session"), zh: "建立节点会话时连接关闭", en: "Node session closed while connecting"},
	{match: has("tcp dial through node failed"), format: func(_, lower string) (string, string) {
		return withCause("经节点建立连接失败", "Connecting through the node failed", lower)
	}},
	{match: has("failed to dial through the node"), format: func(_, lower string) (string, string) {
		return withCause("经节点建立连接失败", "Connecting through the node failed", lower)
	}},
	{match: has("transfer failed after connecting"), zh: "连接后传输中断", en: "Transfer interrupted after connecting"},
	{match: has("download timed out waiting for response headers"), zh: "等待下载目标返回响应头超时", en: "Timed out waiting for the download target's response headers"},
	{match: has("did not finish before its deadline"), zh: "检测未在时限内完成", en: "The check did not finish in time"},
	{match: has("node is not initialized"), zh: "节点未能初始化", en: "The node could not be initialized"},
	{match: has("kernel rejected proxy protocol"), zh: "内核不支持该节点协议", en: "The kernel does not support this protocol"},
	{match: has("kernel rejected proxy configuration"), zh: "内核拒绝了节点配置", en: "The kernel rejected the node configuration"},

	// Exit / entry echo.
	{match: has("exit echo through node timed out"), zh: "握手超时：经节点查询出口未在时限内完成", en: "Handshake timed out: the exit query through the node did not finish"},
	{match: has("exit echo unreachable through node"), format: func(_, lower string) (string, string) {
		return withCause("经节点无法访问出口回显服务", "Exit echo unreachable through the node", lower)
	}},
	{match: has("exit echo request timed out"), zh: "出口回显请求超时", en: "Exit echo request timed out"},
	{match: has("exit echo request failed"), zh: "出口回显请求失败", en: "Exit echo request failed"},
	{match: has("exit echo response has no ip"), zh: "出口回显未返回 IP", en: "Exit echo returned no IP"},
	{match: has("exit echo replied 429"), zh: "出口回显服务限流（HTTP 429）", en: "Exit echo rate limited (HTTP 429)"},
	{match: has("exit echo deliberately hides"), zh: "出口回显服务隐藏了 IP", en: "The exit echo hides the IP"},
	{match: has("exit echo replied"), format: func(_, lower string) (string, string) {
		code := ""
		if m := httpStatusRe.FindStringSubmatch(lower); m != nil {
			code = m[1]
		}
		return "出口回显返回 HTTP " + code + "，未给出 IP", "Exit echo replied HTTP " + code + " without an IP"
	}},
	{match: has("exit ip belongs to the echo provider"), zh: "出口 IP 属于回显服务自身网段", en: "The exit IP belongs to the echo provider"},
	{match: has("entry echo query failed"), zh: "后端查询本机出口失败", en: "Backend IP query failed"},
	{match: has("entry echo reply"), zh: "后端 IP 回显未返回地址", en: "Backend IP echo returned no address"},
	{match: has("prober does not support backend-side"), zh: "该后端不支持直连查询", en: "This backend cannot query directly"},

	// TLS / SSH / speed test / risk.
	{match: has("tls handshake timed out"), zh: "握手超时：TLS 握手未在时限内完成", en: "Handshake timed out: TLS handshake did not finish"},
	{match: has("tls handshake through node failed"), zh: "经节点建立 TLS 连接失败", en: "TLS connection through the node failed"},
	{match: has("tls verification failed"), zh: "TLS 证书校验失败", en: "TLS verification failed"},
	{match: has("ssh dial timed out"), zh: "SSH 连接超时", en: "SSH connection timed out"},
	{match: has("ssh handshake timed out"), zh: "握手超时：SSH 握手未在时限内完成", en: "Handshake timed out: SSH handshake did not finish"},
	{match: has("ssh handshake failed"), zh: "SSH 握手失败", en: "SSH handshake failed"},
	{match: has("ssh dial"), format: func(_, lower string) (string, string) {
		return withCause("SSH 连接失败", "SSH connection failed", lower)
	}},
	{match: has("speedtest target"), format: func(_, lower string) (string, string) {
		return withCause("经节点访问测速目标失败", "Speed test target unreachable through the node", lower)
	}},
	{match: has("target answered http 403"), zh: "测速目标拒绝请求（HTTP 403）", en: "Target rejected the request (HTTP 403)"},
	{match: has("remote: invalid target addr"), zh: "远端拒绝目标地址", en: "Remote rejected the target address"},
	{match: has("ip risk endpoint"), zh: "IP 风险查询服务不可用", en: "IP risk service unavailable"},
	{match: has("ip risk connection closed before http response"), zh: "收到风险查询响应前连接已关闭，无法判断 IP 风险", en: "The connection closed before a response arrived, so IP risk is unknown"},
	{match: has("ip risk request failed"), zh: "IP 风险查询失败", en: "IP risk query failed"},
	{match: has("ip risk response could not be parsed"), zh: "IP 风险结果无法解析", en: "IP risk result could not be parsed"},
	{match: has("hijack undecidable"), zh: "无法判定测速劫持：后端直连测速不可用", en: "Speed hijack undecidable: direct download unavailable"},
	{match: has("no latency samples"), zh: "没有延迟样本：请同时选择 TCP 或 HTTP 延迟", en: "No latency samples: select TCP or HTTP latency as well"},
	{match: has("target responded with an error status"), zh: "目标返回错误状态", en: "Target returned an error status"},
	{match: has("non-2xx/3xx"), zh: "目标返回非成功状态", en: "Target returned a non-success status"},
	{match: has("detector panic"), zh: "检测器内部错误", en: "Internal detector error"},
	{match: has("script timed out"), zh: "脚本执行超时", en: "Script timed out"},
	{match: has("script failed"), zh: "脚本执行失败", en: "Script failed"},
	{match: has("script reported failure"), zh: "脚本报告失败", en: "Script reported failure"},

	// Generic fallbacks.
	{match: has("context deadline exceeded"), zh: "请求超时", en: "Request timed out"},
	{match: has("i/o timeout"), zh: "请求超时", en: "Request timed out"},
	{match: has("timed out"), zh: "请求超时", en: "Request timed out"},
	{match: has("no such host"), zh: "域名解析失败", en: "Name resolution failed"},
	{match: has("connection refused"), zh: "连接被拒绝", en: "Connection refused"},
	{match: has("connection reset"), zh: "连接被重置", en: "Connection reset"},
}
