package engine

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"sort"
	"strings"

	"github.com/metacubex/mihomo/component/resolver"
	"github.com/metacubex/mihomo/component/trie"
	"github.com/metacubex/mihomo/dns"
	"go.yaml.in/yaml/v3"

	"github.com/tideecho/tideecho/internal/model"
)

// MihomoDNSTokenPrefix marks a base64-encoded Mihomo YAML DNS/hosts payload
// carried inside MiaoSpeed Configs.DNSServers (koipy / MiaoSpeed >= 4.6.5).
const (
	MihomoDNSTokenPrefix   = "mihomo://"
	MaxMihomoDNSTokenBytes = 32 << 10
)

// mihomoDefaultNameservers is Mihomo's own default-nameserver list, used only
// to bootstrap a domain-named nameserver when the subscription omits
// default-nameserver (exactly what Mihomo would do with the same file).
var mihomoDefaultNameservers = []string{"114.114.114.114", "223.5.5.5", "8.8.8.8", "1.0.0.1"}

// maxHostsHops bounds domain-to-domain hosts chains.
const maxHostsHops = 8

// ResolveError is a resolution failure with an address-free cause. Error()
// is the user-facing measurement message; the wrapped error keeps the raw
// detail for in-process inspection only and must not be logged or reported
// because it can name private DNS servers.
type ResolveError struct {
	Cause string
	Err   error
}

func (e *ResolveError) Error() string { return model.SubscriptionDNSFailure(e.Cause) }
func (e *ResolveError) Unwrap() error { return e.Err }

// ServerResolver resolves proxy server host names exactly as a subscription's
// Mihomo configuration asks: the hosts table first (domain-to-domain mappings
// are followed), then proxy-server-nameserver (or nameserver). It owns an
// independent Mihomo DNS resolver and never touches Mihomo's process-wide
// resolvers, so concurrent tasks with different subscriptions do not interfere.
// When the profile names reachable nameservers, a failure is final: the system
// resolver is never consulted. A list made only of "system"/"dhcp://" entries
// asks for the system resolver in Mihomo, so it keeps the hosts table and
// leaves unmapped names to the kernel, like a profile without nameservers.
type ServerResolver struct {
	hosts        *trie.DomainTrie[resolver.HostValue]
	policyTrie   *trie.DomainTrie[bool]
	dns          *dns.Resolver
	hasMain      bool
	mainIsSystem bool
	ipv6         bool
	fakeIPs      []netip.Prefix
}

// ServerResolution is the outcome for one host. Host is the name after hosts
// mapping. IPs is empty only when the profile has no nameservers and the host
// is not mapped to addresses; the caller then keeps Host for the kernel.
type ServerResolution struct {
	Host string
	IPs  []netip.Addr
}

// NewServerResolver builds a resolver for an active profile. It returns
// (nil, nil) for a nil or inactive profile.
func NewServerResolver(p *model.ResolverProfile) (*ServerResolver, error) {
	if !p.Active() {
		return nil, nil
	}
	r := &ServerResolver{
		ipv6:    p.IPv6,
		fakeIPs: ParseFakeIPPrefixes(p.FakeIPRanges),
	}
	if p.HostsEnabled() {
		tree := trie.New[resolver.HostValue]()
		for _, domain := range p.HostKeys() {
			value, err := resolver.NewHostValue(p.Hosts[domain])
			if err != nil {
				continue // Mihomo rejects the same entry; it cannot apply.
			}
			_ = tree.Insert(domain, value)
		}
		tree.Optimize()
		r.hosts = tree
	}
	servers := p.ServerNameservers()
	rawPolicy := p.ServerNameserverPolicy()
	if len(servers) > 0 || len(rawPolicy) > 0 {
		var (
			main           []dns.NameServer
			needBootstrap  bool
			mainSystemSeen bool
			err            error
		)
		if len(servers) > 0 {
			main, needBootstrap, mainSystemSeen, err = parseNameservers(servers)
			if err != nil {
				return nil, &ResolveError{Cause: model.ResolveCauseConfig, Err: err}
			}
		}

		var (
			policies   []dns.Policy
			policyTrie *trie.DomainTrie[bool]
		)
		if len(rawPolicy) > 0 {
			keys := make([]string, 0, len(rawPolicy))
			for k := range rawPolicy {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, domain := range keys {
				if _, derr := trie.ValidAndSplitDomain(domain); derr != nil {
					continue // Ignore non-domain selectors (e.g. geosite:/rule-set:) and invalid patterns.
				}
				pNS, pNeedBoot, pSystemSeen, perr := parseNameservers(rawPolicy[domain])
				if perr != nil {
					return nil, &ResolveError{Cause: model.ResolveCauseConfig, Err: perr}
				}
				if len(pNS) > 0 {
					if policyTrie == nil {
						policyTrie = trie.New[bool]()
					}
					if err := policyTrie.Insert(domain, true); err == nil {
						policies = append(policies, dns.Policy{Domain: domain, NameServers: pNS})
						needBootstrap = needBootstrap || pNeedBoot
					}
				} else if pSystemSeen {
					if policyTrie == nil {
						policyTrie = trie.New[bool]()
					}
					_ = policyTrie.Insert(domain, false)
				}
			}
		}

		if len(main) == 0 && len(policies) == 0 {
			if mainSystemSeen || len(servers) == 0 {
				// Mihomo resolves with the system resolver here: only the
				// hosts table is ours to apply.
				if r.hosts == nil {
					return nil, nil
				}
				return r, nil
			}
			return nil, &ResolveError{Cause: model.ResolveCauseNoServer, Err: errors.New("no supported nameserver")}
		}

		defaults := p.DefaultNameserver
		if len(defaults) == 0 && needBootstrap {
			defaults = mihomoDefaultNameservers
		}
		boot, _, _, err := parseNameservers(defaults)
		if err != nil {
			return nil, &ResolveError{Cause: model.ResolveCauseConfig, Err: err}
		}
		// default-nameserver must be a pure IP (Mihomo enforces the same); a
		// domain here would need the system resolver to bootstrap.
		boot = pureIPNameservers(boot)
		if needBootstrap && len(boot) == 0 {
			return nil, &ResolveError{Cause: model.ResolveCauseConfig, Err: errors.New("domain nameserver without an IP default-nameserver")}
		}
		rs := dns.NewResolver(dns.Config{Main: main, Default: boot, Policy: policies, IPv6: p.IPv6})
		r.dns = rs.Resolver
		r.hasMain = len(main) > 0
		r.mainIsSystem = len(main) == 0 && (mainSystemSeen || len(servers) == 0)
		if policyTrie != nil {
			policyTrie.Optimize()
			r.policyTrie = policyTrie
		}
	}
	return r, nil
}

// Resolve maps host through the hosts table and the configured nameservers.
func (r *ServerResolver) Resolve(ctx context.Context, host string) (ServerResolution, error) {
	var extraFakeIPs []netip.Prefix
	if r != nil {
		extraFakeIPs = r.fakeIPs
	}
	name := strings.TrimSuffix(strings.ToLower(strings.Trim(strings.TrimSpace(host), "[]")), ".")
	if ip, err := netip.ParseAddr(name); err == nil {
		unmapped := ip.Unmap()
		if IsFakeIP(unmapped, extraFakeIPs) {
			return ServerResolution{}, &ResolveError{Cause: model.ResolveCauseFakeIP, Err: errors.New("server address is in fake-ip range")}
		}
		return ServerResolution{Host: name, IPs: []netip.Addr{unmapped}}, nil
	}
	if r == nil {
		return ServerResolution{Host: name}, nil
	}
	if r.hosts != nil {
		seen := map[string]bool{name: true}
		for hop := 0; ; hop++ {
			node := r.hosts.Search(name)
			if node == nil {
				break
			}
			value := node.Data()
			if !value.IsDomain {
				ips, filtered := FilterFakeIPs(value.IPs, r.fakeIPs)
				if len(ips) == 0 && filtered > 0 {
					return ServerResolution{}, &ResolveError{Cause: model.ResolveCauseFakeIP, Err: errors.New("hosts mapped server to fake-ip address")}
				}
				return ServerResolution{Host: name, IPs: ips}, nil
			}
			next := strings.ToLower(strings.TrimSuffix(value.Domain, "."))
			if ip, err := netip.ParseAddr(next); err == nil {
				unmapped := ip.Unmap()
				if IsFakeIP(unmapped, r.fakeIPs) {
					return ServerResolution{}, &ResolveError{Cause: model.ResolveCauseFakeIP, Err: errors.New("hosts mapped server to fake-ip address")}
				}
				return ServerResolution{Host: name, IPs: []netip.Addr{unmapped}}, nil
			}
			if seen[next] || hop >= maxHostsHops {
				return ServerResolution{}, &ResolveError{Cause: model.ResolveCauseHostsLoop, Err: errors.New("hosts chain does not end")}
			}
			seen[next] = true
			name = next
		}
	}
	if r.dns == nil {
		return ServerResolution{Host: name}, nil
	}
	if r.policyTrie != nil {
		if node := r.policyTrie.Search(name); node != nil {
			if !node.Data() {
				// Matched a system-only policy entry; leave resolution to the kernel.
				return ServerResolution{Host: name}, nil
			}
		} else if !r.hasMain {
			if r.mainIsSystem {
				return ServerResolution{Host: name}, nil
			}
			return ServerResolution{}, &ResolveError{Cause: model.ResolveCauseNoServer, Err: errors.New("no supported nameserver")}
		}
	} else if !r.hasMain {
		if r.mainIsSystem {
			return ServerResolution{Host: name}, nil
		}
		return ServerResolution{}, &ResolveError{Cause: model.ResolveCauseNoServer, Err: errors.New("no supported nameserver")}
	}
	ips, err := r.lookup(ctx, name)
	if err != nil {
		return ServerResolution{}, err
	}
	return ServerResolution{Host: name, IPs: ips}, nil
}

func (r *ServerResolver) lookup(ctx context.Context, name string) ([]netip.Addr, error) {
	type answer struct {
		ips []netip.Addr
		err error
	}
	v6 := make(chan answer, 1)
	if r.ipv6 {
		go func() {
			ips, err := r.dns.LookupIPv6(ctx, name)
			v6 <- answer{ips, err}
		}()
	}
	ips4, err4 := r.dns.LookupIPv4(ctx, name)
	var out []netip.Addr
	for _, ip := range ips4 {
		out = append(out, ip.Unmap())
	}
	err := err4
	if r.ipv6 {
		a := <-v6
		for _, ip := range a.ips {
			out = append(out, ip.Unmap())
		}
		// Prefer a transport error over "no record" so the cause is useful.
		if a.err != nil && (err == nil || errors.Is(err, resolver.ErrIPNotFound)) {
			err = a.err
		}
	}
	real, filtered := FilterFakeIPs(out, r.fakeIPs)
	if len(real) > 0 {
		return real, nil
	}
	if filtered > 0 {
		return nil, &ResolveError{Cause: model.ResolveCauseFakeIP, Err: errors.New("dns returned only fake-ip addresses")}
	}
	return nil, classifyResolveError(ctx, err)
}

func classifyResolveError(ctx context.Context, err error) error {
	var ne net.Error
	switch {
	case err == nil, errors.Is(err, resolver.ErrIPNotFound), errors.Is(err, resolver.ErrIPVersion):
		return &ResolveError{Cause: model.ResolveCauseNoAddress, Err: err}
	case ctx.Err() != nil, errors.Is(err, context.DeadlineExceeded), errors.As(err, &ne) && ne.Timeout():
		return &ResolveError{Cause: model.ResolveCauseTimeout, Err: err}
	default:
		return &ResolveError{Cause: model.ResolveCauseUnreachable, Err: err}
	}
}

// parseNameservers follows Mihomo's dns address syntax (config.parseNameServer)
// for the transports a test backend can reach by itself. "system" and "dhcp"
// are skipped (systemSeen reports them) because they mean the backend's own
// system resolver; a "#proxy" routing fragment is dropped because the backend
// has no such proxy group, while "key=value" parameters are kept.
// needBootstrap reports whether any server is addressed by name.
func parseNameservers(servers []string) (out []dns.NameServer, needBootstrap, systemSeen bool, err error) {
	for _, server := range servers {
		server = strings.TrimSpace(server)
		if server == "" {
			continue
		}
		if ip, perr := netip.ParseAddr(server); perr == nil {
			if ip.Is6() {
				server = "udp://[" + server + "]"
			} else {
				server = "udp://" + server
			}
		} else if !strings.Contains(server, "://") {
			if strings.EqualFold(server, "system") {
				systemSeen = true
				continue
			}
			server = "udp://" + server
		}
		u, perr := url.Parse(server)
		if perr != nil {
			return nil, false, systemSeen, perr
		}
		params := map[string]string{}
		for _, part := range strings.Split(u.Fragment, "&") {
			if k, v, ok := strings.Cut(part, "="); ok {
				params[k] = v
			}
		}
		var addr, netType string
		switch strings.ToLower(u.Scheme) {
		case "udp":
			addr, err = hostWithDefaultPort(u.Host, "53")
		case "tcp":
			addr, err = hostWithDefaultPort(u.Host, "53")
			netType = "tcp"
		case "tls":
			addr, err = hostWithDefaultPort(u.Host, "853")
			netType = "tls"
		case "https", "http":
			port := "443"
			if strings.EqualFold(u.Scheme, "http") {
				port = "80"
			}
			addr, err = hostWithDefaultPort(u.Host, port)
			netType = "https"
			if err == nil {
				clean := url.URL{Scheme: strings.ToLower(u.Scheme), Host: addr, Path: u.Path, User: u.User}
				addr = clean.String()
			}
		case "quic":
			addr, err = hostWithDefaultPort(u.Host, "853")
			netType = "quic"
		case "system", "dhcp":
			systemSeen = true
			continue
		default:
			continue // rcode, tailscale, easytier: not reachable here
		}
		if err != nil {
			return nil, false, systemSeen, err
		}
		if host := u.Hostname(); host != "" {
			if _, perr := netip.ParseAddr(host); perr != nil {
				needBootstrap = true
			}
		}
		out = append(out, dns.NameServer{Net: netType, Addr: addr, Params: params})
	}
	return out, needBootstrap, systemSeen, nil
}

func pureIPNameservers(in []dns.NameServer) []dns.NameServer {
	out := in[:0:0]
	for _, ns := range in {
		host := ns.Addr
		if ns.Net == "https" {
			if u, err := url.Parse(ns.Addr); err == nil {
				host = u.Host
			}
		}
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if _, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil {
			out = append(out, ns)
		}
	}
	return out
}

func hostWithDefaultPort(host, port string) (string, error) {
	if host == "" {
		return "", errors.New("nameserver host is empty")
	}
	if h, p, err := net.SplitHostPort(host); err == nil {
		return net.JoinHostPort(h, p), nil
	}
	return net.JoinHostPort(strings.Trim(host, "[]"), port), nil
}

// IsMihomoDNSToken reports whether raw carries a mihomo:// base64 DNS payload.
func IsMihomoDNSToken(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	return len(trimmed) >= len(MihomoDNSTokenPrefix) &&
		strings.EqualFold(trimmed[:len(MihomoDNSTokenPrefix)], MihomoDNSTokenPrefix)
}

type mihomoDNSEncodeDoc struct {
	DNS   *mihomoDNSEncodeSection `yaml:"dns,omitempty"`
	Hosts map[string]any          `yaml:"hosts,omitempty"`
}

type mihomoDNSEncodeSection struct {
	Enable                      bool                `yaml:"enable"`
	IPv6                        bool                `yaml:"ipv6,omitempty"`
	UseHosts                    *bool               `yaml:"use-hosts,omitempty"`
	Nameserver                  []string            `yaml:"nameserver,omitempty"`
	ProxyServerNameserver       []string            `yaml:"proxy-server-nameserver,omitempty"`
	DefaultNameserver           []string            `yaml:"default-nameserver,omitempty"`
	NameserverPolicy            map[string][]string `yaml:"nameserver-policy,omitempty"`
	ProxyServerNameserverPolicy map[string][]string `yaml:"proxy-server-nameserver-policy,omitempty"`
	FakeIPRange                 string              `yaml:"fake-ip-range,omitempty"`
	FakeIPRange6                string              `yaml:"fake-ip-range6,omitempty"`
}

// EncodeMihomoDNSToken serializes an active ResolverProfile into a koipy /
// MiaoSpeed "mihomo://<base64-yaml>" token. Inactive or nil profiles return
// ("", nil). Tokens larger than MaxMihomoDNSTokenBytes are rejected.
func EncodeMihomoDNSToken(p *model.ResolverProfile) (string, error) {
	if p == nil || !p.Active() {
		return "", nil
	}
	var doc mihomoDNSEncodeDoc
	if p.HostsEnabled() {
		doc.Hosts = make(map[string]any, len(p.Hosts))
		for _, k := range p.HostKeys() {
			vals := p.Hosts[k]
			if len(vals) == 1 {
				doc.Hosts[k] = vals[0]
			} else if len(vals) > 1 {
				doc.Hosts[k] = append([]string(nil), vals...)
			}
		}
	}
	hasDNS := len(p.Nameserver) > 0 ||
		len(p.ProxyServerNameserver) > 0 ||
		len(p.DefaultNameserver) > 0 ||
		len(p.NameserverPolicy) > 0 ||
		len(p.ProxyServerNameserverPolicy) > 0 ||
		p.IPv6 ||
		p.UseHosts != nil ||
		len(p.FakeIPRanges) > 0
	if hasDNS {
		sec := &mihomoDNSEncodeSection{
			Enable:                      true,
			IPv6:                        p.IPv6,
			UseHosts:                    p.UseHosts,
			Nameserver:                  append([]string(nil), p.Nameserver...),
			ProxyServerNameserver:       append([]string(nil), p.ProxyServerNameserver...),
			DefaultNameserver:           append([]string(nil), p.DefaultNameserver...),
			NameserverPolicy:            cloneStringSliceMap(p.NameserverPolicy),
			ProxyServerNameserverPolicy: cloneStringSliceMap(p.ProxyServerNameserverPolicy),
		}
		for _, cidr := range p.FakeIPRanges {
			prefix, err := netip.ParsePrefix(strings.TrimSpace(cidr))
			if err != nil {
				continue
			}
			if prefix.Addr().Is6() {
				if sec.FakeIPRange6 == "" {
					sec.FakeIPRange6 = prefix.Masked().String()
				}
			} else if sec.FakeIPRange == "" {
				sec.FakeIPRange = prefix.Masked().String()
			}
		}
		doc.DNS = sec
	}
	if doc.DNS == nil && len(doc.Hosts) == 0 {
		return "", nil
	}
	raw, err := yaml.Marshal(&doc)
	if err != nil {
		return "", fmt.Errorf("encode mihomo dns yaml: %w", err)
	}
	token := MihomoDNSTokenPrefix + base64.StdEncoding.EncodeToString(raw)
	if len(token) > MaxMihomoDNSTokenBytes {
		return nilTokenError(len(token))
	}
	return token, nil
}

func nilTokenError(size int) (string, error) {
	return "", fmt.Errorf("mihomo dns token exceeds %d byte limit (%d bytes)", MaxMihomoDNSTokenBytes, size)
}

type rawMihomoDNSDoc struct {
	Hosts                       map[string]any `yaml:"hosts"`
	DNS                         *rawMihomoDNS  `yaml:"dns"`
	Nameserver                  any            `yaml:"nameserver"`
	ProxyServerNameserver       any            `yaml:"proxy-server-nameserver"`
	DefaultNameserver           any            `yaml:"default-nameserver"`
	NameserverPolicy            map[string]any `yaml:"nameserver-policy"`
	ProxyServerNameserverPolicy map[string]any `yaml:"proxy-server-nameserver-policy"`
	IPv6                        any            `yaml:"ipv6"`
	UseHosts                    any            `yaml:"use-hosts"`
	FakeIPRange                 any            `yaml:"fake-ip-range"`
	FakeIPRange6                any            `yaml:"fake-ip-range6"`
}

type rawMihomoDNS struct {
	Enable                      *bool          `yaml:"enable"`
	IPv6                        any            `yaml:"ipv6"`
	UseHosts                    any            `yaml:"use-hosts"`
	Nameserver                  any            `yaml:"nameserver"`
	ProxyServerNameserver       any            `yaml:"proxy-server-nameserver"`
	DefaultNameserver           any            `yaml:"default-nameserver"`
	NameserverPolicy            map[string]any `yaml:"nameserver-policy"`
	ProxyServerNameserverPolicy map[string]any `yaml:"proxy-server-nameserver-policy"`
	FakeIPRange                 any            `yaml:"fake-ip-range"`
	FakeIPRange6                any            `yaml:"fake-ip-range6"`
}

// ParseMihomoDNSToken decodes a "mihomo://<base64-yaml>" DNS token into a
// ResolverProfile. Tokens larger than MaxMihomoDNSTokenBytes or containing
// invalid base64/YAML return an error.
func ParseMihomoDNSToken(token string) (*model.ResolverProfile, error) {
	trimmed := strings.TrimSpace(token)
	if !IsMihomoDNSToken(trimmed) {
		return nil, errors.New("token does not start with mihomo://")
	}
	if len(trimmed) > MaxMihomoDNSTokenBytes {
		return nil, fmt.Errorf("mihomo dns token exceeds %d byte limit (%d bytes)", MaxMihomoDNSTokenBytes, len(trimmed))
	}
	encoded := strings.TrimSpace(trimmed[len(MihomoDNSTokenPrefix):])
	if encoded == "" {
		return nil, errors.New("mihomo dns token payload is empty")
	}
	raw, err := decodeBase64Any(encoded)
	if err != nil {
		return nil, fmt.Errorf("decode mihomo dns token: %w", err)
	}
	var doc rawMihomoDNSDoc
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("parse mihomo dns yaml: %w", err)
	}
	p := &model.ResolverProfile{}
	for domain, value := range doc.Hosts {
		domain = strings.ToLower(strings.TrimSpace(domain))
		vals := mihomoToStrings(value)
		if domain == "" || len(vals) == 0 || (len(vals) == 1 && vals[0] == "lan") {
			continue
		}
		if p.Hosts == nil {
			p.Hosts = map[string][]string{}
		}
		p.Hosts[domain] = vals
	}
	sec := doc.DNS
	if sec == nil && (doc.Nameserver != nil || doc.ProxyServerNameserver != nil ||
		doc.DefaultNameserver != nil || len(doc.NameserverPolicy) > 0 ||
		len(doc.ProxyServerNameserverPolicy) > 0 || doc.IPv6 != nil ||
		doc.UseHosts != nil || doc.FakeIPRange != nil || doc.FakeIPRange6 != nil) {
		sec = &rawMihomoDNS{
			IPv6:                        doc.IPv6,
			UseHosts:                    doc.UseHosts,
			Nameserver:                  doc.Nameserver,
			ProxyServerNameserver:       doc.ProxyServerNameserver,
			DefaultNameserver:           doc.DefaultNameserver,
			NameserverPolicy:            doc.NameserverPolicy,
			ProxyServerNameserverPolicy: doc.ProxyServerNameserverPolicy,
			FakeIPRange:                 doc.FakeIPRange,
			FakeIPRange6:                doc.FakeIPRange6,
		}
	}
	if sec != nil {
		if b, ok := mihomoToBool(sec.UseHosts); ok {
			p.UseHosts = &b
		}
		p.IPv6, _ = mihomoToBool(sec.IPv6)
		// Inside a mihomo:// DNS token, omitted enable defaults to true; an
		// explicit enable: false disables DNS nameservers while keeping hosts.
		if sec.Enable == nil || *sec.Enable {
			p.Nameserver = mihomoToStrings(sec.Nameserver)
			p.ProxyServerNameserver = mihomoToStrings(sec.ProxyServerNameserver)
			p.DefaultNameserver = mihomoToStrings(sec.DefaultNameserver)
			p.NameserverPolicy = mihomoPolicyMap(sec.NameserverPolicy)
			p.ProxyServerNameserverPolicy = mihomoPolicyMap(sec.ProxyServerNameserverPolicy)
		}
		p.FakeIPRanges = mihomoValidCIDRs(append(mihomoToStrings(sec.FakeIPRange), mihomoToStrings(sec.FakeIPRange6)...))
	}
	if !p.Persistable() {
		return nil, nil
	}
	return p, nil
}

// ResolverProfileFromDNSServers builds a ResolverProfile from a MiaoSpeed
// Configs.DNSServers list containing optional mihomo:// tokens and/or plain
// DNS server addresses.
func ResolverProfileFromDNSServers(servers []string) (*model.ResolverProfile, error) {
	var (
		profile *model.ResolverProfile
		plain   []string
	)
	for _, entry := range servers {
		s := strings.TrimSpace(entry)
		if s == "" {
			continue
		}
		if IsMihomoDNSToken(s) {
			parsed, err := ParseMihomoDNSToken(s)
			if err != nil {
				return nil, err
			}
			if parsed != nil && profile == nil {
				profile = parsed
			}
			continue
		}
		plain = append(plain, s)
	}
	if profile != nil {
		if len(profile.ServerNameservers()) == 0 && len(profile.ServerNameserverPolicy()) == 0 && len(plain) > 0 {
			profile.Nameserver = plain
		}
		return profile, nil
	}
	if len(plain) > 0 {
		return &model.ResolverProfile{Nameserver: plain}, nil
	}
	return nil, nil
}

func decodeBase64Any(encoded string) ([]byte, error) {
	encodings := []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	}
	var lastErr error
	for _, enc := range encodings {
		if b, err := enc.DecodeString(encoded); err == nil {
			return b, nil
		} else {
			lastErr = err
		}
	}
	return nil, lastErr
}

func cloneStringSliceMap(in map[string][]string) map[string][]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string][]string, len(in))
	for k, v := range in {
		out[k] = append([]string(nil), v...)
	}
	return out
}

func mihomoToStrings(v any) []string {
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
	case []string:
		out := make([]string, 0, len(value))
		for _, item := range value {
			if s := strings.TrimSpace(item); s != "" {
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

func mihomoToBool(v any) (bool, bool) {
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

func mihomoPolicyMap(raw map[string]any) map[string][]string {
	if len(raw) == 0 {
		return nil
	}
	var out map[string][]string
	for rawKey, value := range raw {
		servers := mihomoToStrings(value)
		if len(servers) == 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(rawKey))
		if key == "" || strings.HasPrefix(key, "geosite:") || strings.HasPrefix(key, "rule-set:") {
			continue
		}
		for _, part := range strings.Split(key, ",") {
			domain := strings.TrimSpace(part)
			if domain == "" || strings.HasPrefix(domain, "geosite:") || strings.HasPrefix(domain, "rule-set:") {
				continue
			}
			if out == nil {
				out = map[string][]string{}
			}
			out[domain] = append([]string(nil), servers...)
		}
	}
	return out
}

func mihomoValidCIDRs(raw []string) []string {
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
