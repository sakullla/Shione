package model

import (
	"strings"
	"testing"
)

func TestFriendlyReason(t *testing.T) {
	cases := []struct {
		raw, zh, en string
	}{
		{"dns query failed: invalid dns tcp packet size", "DNS 目标不是 DNS 服务器", "not a DNS server"},
		{"dns query through the node failed: dial tcp: i/o timeout", "经节点查询 DNS 失败：握手超时", "DNS query through the node failed"},
		{"no exit echo target configured", "目标未配置：后端没有配置出口回显目标", "no exit echo target"},
		{"no speedtest target configured", "目标未配置：后端没有配置测速目标", "Target not configured"},
		{"未配置 DNS 回显目标", "目标未配置", "DNS echo"},
		{"3/3 TCP dials through the node timed out after 5s (handshake did not complete)", "握手超时", "Handshake timed out"},
		{"3/3 TCP dials through the node failed: tcp dial through node failed: EOF", "经节点建立连接失败：连接被对端关闭", "closed by peer"},
		{"exit echo through node timed out: context deadline exceeded", "握手超时", "Handshake timed out"},
		{"tls handshake timed out: i/o timeout", "握手超时", "TLS handshake"},
		{"udp not supported by adapter anytls", "不支持：节点不支持 UDP", "Unsupported"},
		{"invalid backend targets", "后端跳过：检测目标配置无效", "Backend skipped"},
		{"backend is offline", "后端跳过：后端离线", "Backend skipped"},
		{"exit echo replied 503; IP not returned", "HTTP 503", "HTTP 503"},
		{"DNS 回显目标不可达（经节点连接失败）: dial tcp: connection refused", "失败：经节点无法连接 DNS 回显服务：连接被拒绝", "unreachable through the node"},
		{"DNS 回显目标不可达: EOF", "失败：DNS 回显服务不可达", "Failed"},
		{"DNS 回显无结果：回显服务返回 HTTP 502", "未知：DNS 回显服务返回 HTTP 502", "HTTP 502"},
		{"DNS 回显未给出解析器地区; DNSRegion; resolver=8.8.8.8", "未知", "Unknown"},
		{"节点不支持 UDP，无法经节点发送 DNS 查询（TCP 回退未得到应答）: x", "不支持", "Unsupported"},
		{SubscriptionDNSFailure(ResolveCauseTimeout), "按订阅 DNS 配置解析失败：解析超时", "subscription DNS config failed: timed out"},
		{SubscriptionDNSFailure(ResolveCauseUnreachable), "按订阅 DNS 配置解析失败：DNS 服务器不可达", "DNS server unreachable"},
		{SubscriptionDNSFailure(ResolveCauseNoAddress), "没有可用的解析结果", "no usable address"},
		{SubscriptionDNSFailure(ResolveCauseHostsLoop), "hosts 映射存在循环", "hosts mapping loop"},
		{"按订阅 DNS 配置解析失败：something", "按订阅 DNS 配置解析失败：something", "unknown cause"},
	}
	for _, tc := range cases {
		zh, en, ok := FriendlyReason(tc.raw)
		if !ok || !strings.Contains(zh, tc.zh) || !strings.Contains(en, tc.en) {
			t.Errorf("FriendlyReason(%q) = %q / %q (ok=%v), want %q / %q", tc.raw, zh, en, ok, tc.zh, tc.en)
		}
	}
	if _, _, ok := FriendlyReason("something entirely new"); ok {
		t.Error("an unknown message must stay raw")
	}
	if _, _, ok := FriendlyReason(""); ok {
		t.Error("an empty message has no reason")
	}
}
