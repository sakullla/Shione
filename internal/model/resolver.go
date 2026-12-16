package model

import (
	"sort"
	"strings"
)

// ResolverProfile is the part of a subscription's full Mihomo configuration
// that decides how proxy server host names are resolved: the static hosts
// table and the DNS nameservers. It travels with the frozen node snapshot of a
// task so every backend resolves node servers exactly as the subscription
// intends instead of with the backend's system resolver.
//
// The profile can contain private DoH/DoT endpoints. It is execution input
// only and must never be copied into reports, logs or non-administrator views.
type ResolverProfile struct {
	// Hosts maps a domain (Mihomo hosts syntax, including "*." and "+."
	// wildcards) to one domain or one or more IP addresses.
	Hosts map[string][]string `json:"hosts,omitempty"`
	// UseHosts is nil when the subscription omits use-hosts (Mihomo default:
	// true). An explicit false disables the hosts table.
	UseHosts *bool `json:"use_hosts,omitempty"`
	// Nameserver, ProxyServerNameserver, DefaultNameserver and their policy
	// maps keep the Mihomo address syntax (udp://, tcp://, tls://, https://,
	// quic://, plain IP). Entries that pointed at the subscription's own
	// dns.listen have already been removed: they mean "use this configuration's
	// nameserver".
	Nameserver                  []string            `json:"nameserver,omitempty"`
	ProxyServerNameserver       []string            `json:"proxy_server_nameserver,omitempty"`
	DefaultNameserver           []string            `json:"default_nameserver,omitempty"`
	NameserverPolicy            map[string][]string `json:"nameserver_policy,omitempty"`
	ProxyServerNameserverPolicy map[string][]string `json:"proxy_server_nameserver_policy,omitempty"`
	// Listen is the subscription's dns.listen, kept for diagnostics.
	Listen string `json:"listen,omitempty"`
	IPv6   bool   `json:"ipv6,omitempty"`
	// FakeIPRanges records subscription-declared dns.fake-ip-range /
	// dns.fake-ip-range6 CIDRs so executors reject Fake-IP answers alongside
	// the built-in 198.18.0.0/15 and fc00::/18 ranges.
	FakeIPRanges []string `json:"fake_ip_ranges,omitempty"`
}

// HostsEnabled reports whether the hosts table applies.
func (p *ResolverProfile) HostsEnabled() bool {
	return p != nil && len(p.Hosts) > 0 && (p.UseHosts == nil || *p.UseHosts)
}

// ServerNameservers returns the nameservers used for proxy server names:
// proxy-server-nameserver, or nameserver when it is empty.
func (p *ResolverProfile) ServerNameservers() []string {
	if p == nil {
		return nil
	}
	if len(p.ProxyServerNameserver) > 0 {
		return p.ProxyServerNameserver
	}
	return p.Nameserver
}

// ServerNameserverPolicy returns the domain-to-nameserver policy matching
// ServerNameservers(): proxy-server-nameserver-policy when
// proxy-server-nameserver is set, otherwise nameserver-policy.
func (p *ResolverProfile) ServerNameserverPolicy() map[string][]string {
	if p == nil {
		return nil
	}
	if len(p.ProxyServerNameserver) > 0 {
		return p.ProxyServerNameserverPolicy
	}
	return p.NameserverPolicy
}

// Active reports whether the profile changes how node servers resolve.
func (p *ResolverProfile) Active() bool {
	return p != nil && (p.HostsEnabled() || len(p.ServerNameservers()) > 0 || len(p.ServerNameserverPolicy()) > 0)
}

// Persistable reports whether the profile carries any settings that must be
// persisted with the frozen task snapshot, including subscription-declared
// Fake-IP ranges even when no custom hosts or nameservers are configured.
func (p *ResolverProfile) Persistable() bool {
	return p != nil && (p.Active() || len(p.FakeIPRanges) > 0)
}

// Clone returns a deep copy.
func (p *ResolverProfile) Clone() *ResolverProfile {
	if p == nil {
		return nil
	}
	out := *p
	if p.Hosts != nil {
		out.Hosts = make(map[string][]string, len(p.Hosts))
		for k, v := range p.Hosts {
			out.Hosts[k] = append([]string(nil), v...)
		}
	}
	if p.UseHosts != nil {
		v := *p.UseHosts
		out.UseHosts = &v
	}
	out.Nameserver = append([]string(nil), p.Nameserver...)
	out.ProxyServerNameserver = append([]string(nil), p.ProxyServerNameserver...)
	out.DefaultNameserver = append([]string(nil), p.DefaultNameserver...)
	if p.NameserverPolicy != nil {
		out.NameserverPolicy = make(map[string][]string, len(p.NameserverPolicy))
		for k, v := range p.NameserverPolicy {
			out.NameserverPolicy[k] = append([]string(nil), v...)
		}
	}
	if p.ProxyServerNameserverPolicy != nil {
		out.ProxyServerNameserverPolicy = make(map[string][]string, len(p.ProxyServerNameserverPolicy))
		for k, v := range p.ProxyServerNameserverPolicy {
			out.ProxyServerNameserverPolicy[k] = append([]string(nil), v...)
		}
	}
	out.FakeIPRanges = append([]string(nil), p.FakeIPRanges...)
	return &out
}

// HostKeys returns the hosts table keys in a stable order.
func (p *ResolverProfile) HostKeys() []string {
	if p == nil {
		return nil
	}
	keys := make([]string, 0, len(p.Hosts))
	for k := range p.Hosts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// SubscriptionDNSFailurePrefix starts every node failure caused by resolving
// the node server with the subscription's hosts/dns configuration. The rest of
// the message is a short, address-free cause.
const SubscriptionDNSFailurePrefix = "按订阅 DNS 配置解析失败："

// Subscription DNS failure causes (Chinese text used in the message, English
// counterpart used by FriendlyReason).
const (
	ResolveCauseTimeout     = "解析超时"
	ResolveCauseNoAddress   = "没有可用的解析结果"
	ResolveCauseUnreachable = "DNS 服务器不可达"
	ResolveCauseConfig      = "DNS 配置无效"
	ResolveCauseHostsLoop   = "hosts 映射存在循环"
	ResolveCauseNoServer    = "没有可用的 DNS 服务器"
	ResolveCauseFakeIP      = "fake_ip"
)

const (
	resolveFakeIPCauseZH = "解析结果均为 Fake-IP，已拒绝拨号"
	resolveFakeIPZH      = "DNS 解析结果均为 Fake-IP（疑似宿主机 TUN/代理污染），已拒绝拨号"
	resolveFakeIPEN      = "DNS resolved only to Fake-IP addresses (possible host TUN/proxy pollution); dial rejected"
)

var resolveCauseEN = map[string]string{
	ResolveCauseTimeout:     "timed out",
	ResolveCauseNoAddress:   "no usable address",
	ResolveCauseUnreachable: "DNS server unreachable",
	ResolveCauseConfig:      "invalid DNS configuration",
	ResolveCauseHostsLoop:   "hosts mapping loop",
	ResolveCauseNoServer:    "no usable DNS server",
	ResolveCauseFakeIP:      resolveFakeIPEN,
	resolveFakeIPCauseZH:    resolveFakeIPEN,
}

// SubscriptionDNSFailure returns the measurement message for cause.
func SubscriptionDNSFailure(cause string) string {
	if cause == ResolveCauseFakeIP {
		return SubscriptionDNSFailurePrefix + resolveFakeIPCauseZH
	}
	return SubscriptionDNSFailurePrefix + cause
}

func subscriptionDNSReason(msg string) (string, string) {
	cause := strings.TrimSpace(strings.TrimPrefix(msg, SubscriptionDNSFailurePrefix))
	if cause == ResolveCauseFakeIP || cause == resolveFakeIPCauseZH {
		return resolveFakeIPZH, resolveFakeIPEN
	}
	en, ok := resolveCauseEN[cause]
	if !ok {
		en = "unknown cause"
		if cause == "" {
			cause = "原因未知"
		}
	}
	return SubscriptionDNSFailurePrefix + cause, "Resolution with the subscription DNS config failed: " + en
}
