package importer

import (
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/tideecho/tideecho/internal/model"
)

// rawResolverDoc is the subset of a full Mihomo configuration that controls
// how proxy server names resolve (including declared fake-ip CIDRs so backends
// can actively reject Fake-IP answers). tun, rules and policies are ignored.
type rawResolverDoc struct {
	Hosts map[string]any `yaml:"hosts"`
	DNS   *struct {
		Enable                      *bool          `yaml:"enable"`
		Listen                      any            `yaml:"listen"`
		IPv6                        any            `yaml:"ipv6"`
		UseHosts                    any            `yaml:"use-hosts"`
		Nameserver                  any            `yaml:"nameserver"`
		ProxyServerNameserver       any            `yaml:"proxy-server-nameserver"`
		DefaultNameserver           any            `yaml:"default-nameserver"`
		NameserverPolicy            map[string]any `yaml:"nameserver-policy"`
		ProxyServerNameserverPolicy map[string]any `yaml:"proxy-server-nameserver-policy"`
		FakeIPRange                 any            `yaml:"fake-ip-range"`
		FakeIPRange6                any            `yaml:"fake-ip-range6"`
	} `yaml:"dns"`
}

// extractResolverProfile reads hosts and dns from a full Mihomo document. It
// returns nil when the document has neither (a plain proxy list) or cannot be
// read as a mapping; a broken dns section never fails the node import.
func extractResolverProfile(data []byte) *model.ResolverProfile {
	var doc rawResolverDoc
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil
	}
	return doc.profile()
}

func resolverFromNode(root *yaml.Node) *model.ResolverProfile {
	var doc rawResolverDoc
	if err := root.Decode(&doc); err != nil {
		return nil
	}
	return doc.profile()
}

func (doc rawResolverDoc) profile() *model.ResolverProfile {
	p := &model.ResolverProfile{}
	for domain, value := range doc.Hosts {
		domain = strings.ToLower(strings.TrimSpace(domain))
		values := toStrings(value)
		if domain == "" || len(values) == 0 || len(values) == 1 && values[0] == "lan" {
			continue
		}
		if p.Hosts == nil {
			p.Hosts = map[string][]string{}
		}
		p.Hosts[domain] = values
	}
	if d := doc.DNS; d != nil {
		if b, ok := toBool(d.UseHosts); ok {
			p.UseHosts = &b
		}
		p.Listen = strings.TrimSpace(fmt.Sprint(nonNil(d.Listen)))
		p.IPv6, _ = toBool(d.IPv6)
		// Mihomo ignores the whole dns section unless enable is true and then
		// resolves proxy servers with the system resolver; only hosts apply.
		if d.Enable != nil && *d.Enable {
			p.Nameserver = dropSelfListen(toStrings(d.Nameserver), p.Listen)
			p.ProxyServerNameserver = dropSelfListen(toStrings(d.ProxyServerNameserver), p.Listen)
			p.DefaultNameserver = dropSelfListen(toStrings(d.DefaultNameserver), p.Listen)
			p.NameserverPolicy = extractNameserverPolicy(d.NameserverPolicy, p.Listen)
			p.ProxyServerNameserverPolicy = extractNameserverPolicy(d.ProxyServerNameserverPolicy, p.Listen)
		}
		p.FakeIPRanges = extractValidCIDRs(append(toStrings(d.FakeIPRange), toStrings(d.FakeIPRange6)...))
	}
	if len(p.Hosts) == 0 && len(p.Nameserver) == 0 && len(p.ProxyServerNameserver) == 0 &&
		len(p.NameserverPolicy) == 0 && len(p.ProxyServerNameserverPolicy) == 0 &&
		len(p.DefaultNameserver) == 0 && len(p.FakeIPRanges) == 0 {
		return nil
	}
	return p
}

// extractNameserverPolicy normalizes Mihomo dns.nameserver-policy and
// dns.proxy-server-nameserver-policy domain entries. Comma-separated domain
// keys are expanded, self-listen targets are dropped, and rule-set/geosite
// selectors (which have no rule database in the isolated backend resolver)
// are skipped.
func extractNameserverPolicy(raw map[string]any, listen string) map[string][]string {
	if len(raw) == 0 {
		return nil
	}
	var out map[string][]string
	for rawKey, value := range raw {
		servers := dropSelfListen(toStrings(value), listen)
		if len(servers) == 0 {
			continue
		}
		for _, domain := range splitPolicyDomains(rawKey) {
			if out == nil {
				out = map[string][]string{}
			}
			out[domain] = append([]string(nil), servers...)
		}
	}
	return out
}

func splitPolicyDomains(rawKey string) []string {
	key := strings.ToLower(strings.TrimSpace(rawKey))
	if key == "" || strings.HasPrefix(key, "geosite:") || strings.HasPrefix(key, "rule-set:") {
		return nil
	}
	parts := strings.Split(key, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		domain := strings.TrimSpace(part)
		if domain == "" || strings.HasPrefix(domain, "geosite:") || strings.HasPrefix(domain, "rule-set:") {
			continue
		}
		out = append(out, domain)
	}
	return out
}

func extractValidCIDRs(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, entry := range raw {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(entry)
		if err != nil {
			continue
		}
		canonical := prefix.Masked().String()
		if _, dup := seen[canonical]; dup {
			continue
		}
		seen[canonical] = struct{}{}
		out = append(out, canonical)
	}
	return out
}

// SubStoreResolverUnknownWarning is the import warning when Sub-Store
// converted a subscription URL and the original document, which may carry
// hosts/dns settings, could not be read. Clients show it as is.
const SubStoreResolverUnknownWarning = "未能读取订阅原始配置，其中的 hosts/DNS 设置（如有）不会生效，节点服务器将按执行节点自身的 DNS 解析。" +
	" / Could not read the original subscription config; its hosts/DNS settings (if any) are not applied and node servers resolve with the backend's own DNS."

// resolverProfileFromText extracts the profile from a raw subscription body:
// a full Mihomo YAML document, or the same document base64 encoded. Share
// link lists carry no profile.
func resolverProfileFromText(text string) *model.ResolverProfile {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil
	}
	if p := extractResolverProfile([]byte(trimmed)); p != nil {
		return p
	}
	if decoded, err := decodeBase64Text(trimmed); err == nil {
		return extractResolverProfile([]byte(decoded))
	}
	return nil
}

// dropSelfListen removes nameservers that point back at the configuration's
// own dns.listen (for example proxy-server-nameserver: udp://127.0.0.1:1053
// with listen: 0.0.0.0:1053). In the client that address is Mihomo itself,
// which answers with this configuration's nameserver; a test backend has no
// such listener, so the entry means "use this configuration's nameserver".
func dropSelfListen(servers []string, listen string) []string {
	lHost, lPort, err := net.SplitHostPort(strings.TrimSpace(listen))
	if err != nil || lPort == "" {
		return servers
	}
	out := servers[:0:0]
	for _, s := range servers {
		if pointsAt(s, lHost, lPort) {
			continue
		}
		out = append(out, s)
	}
	return out
}

func pointsAt(server, lHost, lPort string) bool {
	raw := strings.TrimSpace(server)
	if i := strings.IndexByte(raw, '#'); i >= 0 {
		raw = raw[:i]
	}
	scheme := ""
	hostport := raw
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil {
			return false
		}
		scheme, hostport = strings.ToLower(u.Scheme), u.Host
	}
	if scheme != "" && scheme != "udp" && scheme != "tcp" {
		return false
	}
	host, port, err := net.SplitHostPort(hostport)
	if err != nil {
		host, port = strings.Trim(hostport, "[]"), "53"
	}
	if port != lPort {
		return false
	}
	if strings.EqualFold(host, "localhost") || strings.EqualFold(host, lHost) {
		return true
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	// A LAN address (for example a router on port 53) is a real upstream even
	// when the listener binds all interfaces, so only loopback/unspecified
	// addresses are treated as the configuration itself.
	return addr.IsLoopback() || addr.IsUnspecified()
}

func toStrings(v any) []string {
	switch value := v.(type) {
	case nil:
		return nil
	case string:
		if s := strings.TrimSpace(value); s != "" {
			return []string{s}
		}
		return nil
	case []any:
		out := make([]string, 0, len(value))
		for _, item := range value {
			if item == nil {
				continue
			}
			if s := strings.TrimSpace(fmt.Sprint(item)); s != "" {
				out = append(out, s)
			}
		}
		return out
	default:
		if s := strings.TrimSpace(fmt.Sprint(value)); s != "" {
			return []string{s}
		}
		return nil
	}
}

func toBool(v any) (bool, bool) {
	switch value := v.(type) {
	case bool:
		return value, true
	case string:
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "true", "yes", "on":
			return true, true
		case "false", "no", "off":
			return false, true
		}
	}
	return false, false
}

func nonNil(v any) any {
	if v == nil {
		return ""
	}
	return v
}
