package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"sync"

	"golang.org/x/text/language"
	"golang.org/x/text/language/display"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/nodes"
)

// DefaultDNSEchoURL is the default DNS echo target. The node resolves the
// random subdomain with its own resolver; the authoritative echo server then
// reports which resolver (and EDNS client subnet) asked, so the DNS region is
// the region of the resolver the node really uses.
const DefaultDNSEchoURL = "http://" + DNSEchoPlaceholder + ".edns.ip-api.com/json"

// DNSEchoPlaceholder is replaced by a fresh random label on every query so no
// resolver cache can answer for the node.
const DNSEchoPlaceholder = "<rand>"

// defaultDNSPort is used by the region-table mode when the target URL does not
// name a port: a DNS query is never sent to the HTTP(S) port of the URL.
const defaultDNSPort = "53"

// DNSEcho is the decoded reply of a DNS echo service.
type DNSEcho struct {
	// ResolverIP is the address of the recursive resolver that queried the
	// echo server on behalf of the node.
	ResolverIP string
	// Region is the resolver's ISO country code when decidable, otherwise the
	// country name reported by the echo service.
	Region string
	// Geo is the raw location text of the resolver ("United States - Google").
	Geo string
	// ISP is the resolver operator when the echo names it.
	ISP string
	// ClientSubnet and ClientGeo describe the EDNS client subnet the resolver
	// forwarded, when present.
	ClientSubnet string
	ClientGeo    string
}

// ParseDNSEcho decodes an EDNS echo JSON reply. It accepts the ip-api layout
// ({"dns":{"ip":..,"geo":"Country - ISP"},"edns":{..}}) and the same object
// under "resolver", with optional country_code/countryCode/country/isp/org
// fields. ok is false when the body carries no resolver address.
func ParseDNSEcho(body string) (DNSEcho, bool) {
	var root map[string]any
	dec := json.NewDecoder(strings.NewReader(strings.TrimSpace(body)))
	dec.UseNumber()
	if err := dec.Decode(&root); err != nil {
		return DNSEcho{}, false
	}
	var resolver map[string]any
	for _, key := range []string{"dns", "resolver"} {
		if obj, ok := root[key].(map[string]any); ok {
			resolver = obj
			break
		}
	}
	if resolver == nil {
		return DNSEcho{}, false
	}
	ip, err := netip.ParseAddr(jsonString(resolver, "ip", "address"))
	if err != nil {
		return DNSEcho{}, false
	}
	out := DNSEcho{ResolverIP: ip.Unmap().String()}
	out.Geo = jsonString(resolver, "geo", "location")
	country, isp := splitEchoGeo(out.Geo)
	if v := jsonString(resolver, "isp", "org", "organization", "asn_organization"); v != "" {
		isp = v
	}
	out.ISP = isp
	if code := echoCountryCode(jsonString(resolver, "country_code", "countryCode")); code != "" {
		out.Region = code
	} else {
		if v := jsonString(resolver, "country", "country_name"); v != "" {
			country = v
		}
		if code := echoCountryCode(country); code != "" {
			out.Region = code
		} else {
			out.Region = country
		}
	}
	if edns, ok := root["edns"].(map[string]any); ok {
		out.ClientSubnet = jsonString(edns, "ip", "subnet")
		out.ClientGeo = jsonString(edns, "geo", "location")
	}
	return out, true
}

// splitEchoGeo splits the ip-api "Country - ISP" geo text.
func splitEchoGeo(geo string) (country, isp string) {
	country, isp, _ = strings.Cut(geo, " - ")
	return strings.TrimSpace(country), strings.TrimSpace(isp)
}

// message renders the resolver details for the measurement message.
func (d DNSEcho) message() string {
	parts := []string{"DNSRegion", "resolver=" + d.ResolverIP}
	if d.Geo != "" {
		parts = append(parts, "geo="+d.Geo)
	}
	if d.ISP != "" {
		parts = append(parts, "isp="+d.ISP)
	}
	if d.ClientSubnet != "" {
		ecs := "ecs=" + d.ClientSubnet
		if d.ClientGeo != "" {
			ecs += " (" + d.ClientGeo + ")"
		}
		parts = append(parts, ecs)
	}
	return strings.Join(parts, "; ")
}

// countryAliases covers echo country names that differ from CLDR English.
var countryAliases = map[string]string{
	"hong kong": "HK", "macao": "MO", "macau": "MO", "taiwan": "TW",
	"republic of korea": "KR", "korea": "KR", "korea, republic of": "KR",
	"russian federation": "RU", "viet nam": "VN", "usa": "US",
	"united states of america": "US", "uk": "GB", "united kingdom": "GB", "great britain": "GB",
	"czech republic": "CZ", "the netherlands": "NL", "turkey": "TR",
	"iran, islamic republic of": "IR", "ivory coast": "CI",
}

var (
	countryNamesOnce sync.Once
	countryNames     map[string]string
)

// echoCountryCode maps an ISO code or English country name to the canonical
// ISO alpha-2 code (e.g. "UK"/"uk" -> "GB"); unknown names return "".
func echoCountryCode(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	key := strings.ToLower(name)
	if code, ok := countryAliases[key]; ok {
		return code
	}
	if len(name) == 2 {
		code := strings.ToUpper(name)
		if r, err := language.ParseRegion(code); err == nil && r.IsCountry() {
			canonical := r.Canonicalize().String()
			if canonical == "UK" {
				canonical = "GB"
			}
			if len(canonical) == 2 && canonical != "XX" {
				return canonical
			}
		}
		return ""
	}
	countryNamesOnce.Do(func() {
		countryNames = map[string]string{}
		namer := display.English.Regions()
		for a := 'A'; a <= 'Z'; a++ {
			for b := 'A'; b <= 'Z'; b++ {
				code := string([]rune{a, b})
				if code == "UK" {
					continue
				}
				r, err := language.ParseRegion(code)
				if err != nil || !r.IsCountry() || r.String() != code || r.Canonicalize().String() != code {
					continue
				}
				if n := namer.Name(r); n != "" {
					countryNames[strings.ToLower(n)] = code
				}
			}
		}
	})
	return countryNames[key]
}

// jsonString returns the first non-empty string or number value under keys.
func jsonString(obj map[string]any, keys ...string) string {
	for _, key := range keys {
		switch v := obj[key].(type) {
		case string:
			if s := strings.TrimSpace(v); s != "" {
				return s
			}
		case json.Number:
			return v.String()
		}
	}
	return ""
}

// randomDNSLabel returns 32 lowercase hex characters, a fresh label per query.
func randomDNSLabel() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "tideecho0dns0echo0fallback0label"
	}
	return hex.EncodeToString(b[:])
}

// expandDNSEchoURL substitutes the random-label placeholder.
func expandDNSEchoURL(raw string) string {
	return strings.ReplaceAll(raw, DNSEchoPlaceholder, randomDNSLabel())
}

// hasRegionTable reports whether a DNS target uses the "region=XX:addr" table
// mode (DNS packets to a regional echo resolver) rather than EDNS echo mode.
func hasRegionTable(match string) bool {
	return len(addressRegions(match)) > 0
}

// dnsServerAddr returns the DNS server address of a table-mode target. The
// URL only names the host: without an explicit port the DNS port is used, so
// an https URL never receives DNS packets on 443.
func dnsServerAddr(raw string) (string, error) {
	u, err := url.Parse(strings.ReplaceAll(raw, DNSEchoPlaceholder, "x"))
	if err != nil || u.Hostname() == "" {
		return "", fmt.Errorf("%w: %q has no host", errDNSConfig, raw)
	}
	port := u.Port()
	if port == "" {
		port = defaultDNSPort
	}
	return net.JoinHostPort(u.Hostname(), port), nil
}

// dnsTableQueryName returns the A query name of a table-mode target: the
// "name=" entry of Match (with the random placeholder expanded) or a random
// label under the target host. An IP-literal host without name= has no
// meaningful query name and is reported as a configuration error.
func dnsTableQueryName(t *Target) (string, error) {
	for _, entry := range strings.Split(t.Match, ",") {
		entry = strings.TrimSpace(entry)
		if name, ok := strings.CutPrefix(entry, "name="); ok && strings.TrimSpace(name) != "" {
			return strings.Trim(expandDNSEchoURL(strings.TrimSpace(name)), "."), nil
		}
	}
	if strings.Contains(t.URL, DNSEchoPlaceholder) {
		if host := hostOf(expandDNSEchoURL(t.URL)); host != "" {
			return host, nil
		}
	}
	host := hostOf(t.URL)
	if host == "" {
		return "", fmt.Errorf("%w: target has no host", errDNSConfig)
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return "", fmt.Errorf("%w: region table needs a query name; add name=<domain> to the target match or use a domain URL", errDNSConfig)
	}
	return randomDNSLabel() + "." + host, nil
}

// errDNSConfig marks a DNS target that cannot be queried as configured.
var errDNSConfig = errors.New("dns target misconfigured")

// dnsItem decides the node's DNS region from the configured DNS targets in
// order. A target with a "region=XX:addr" table sends a DNS A query through
// the node (UDP, TCP fallback) and maps the answer; every other target is an
// EDNS echo URL requested over HTTP through the node, so the node's resolver
// resolves the random subdomain and the echo names that resolver. The first
// decided region wins; otherwise the first target's classified outcome is
// reported: unsupported (node cannot carry UDP), failed (target unreachable)
// or unknown (no echo).
func dnsItem(ctx context.Context, r *run, item model.TestItem) model.Measurement {
	base := r.base(item)
	targets := r.engine.targets(PurposeDNS)
	if len(targets) == 0 {
		return fail(base, model.OwnerBackend, "未配置 DNS 回显目标")
	}
	var first *model.Measurement
	for _, target := range targets {
		var (
			m  model.Measurement
			ok bool
		)
		if hasRegionTable(target.Match) {
			m, ok = dnsTableTarget(ctx, r, base, target)
		} else {
			m, ok = dnsEchoTarget(ctx, r, base, target)
		}
		if ok {
			return m
		}
		if first == nil {
			first = &m
		}
		if ctx.Err() != nil {
			break
		}
	}
	return *first
}

// dnsEchoTarget requests one EDNS echo URL through the node.
func dnsEchoTarget(ctx context.Context, r *run, base model.Measurement, target *Target) (model.Measurement, bool) {
	res := r.fetch(ctx, FetchRequest{URL: expandDNSEchoURL(target.URL), MaxBytes: 16 << 10, Header: parseHeaderMap(target.HTTPHeader)})
	switch {
	case res.Invalid:
		return fail(base, model.OwnerInput, "DNS 回显地址无效: "+errText(res.Err)), false
	case res.NodeErr != nil:
		return fail(base, model.OwnerNode, "DNS 回显目标不可达（经节点连接失败）: "+res.NodeErr.Error()), false
	case res.Err != nil && isDeadline(res.Err):
		m := fail(base, model.OwnerTarget, "DNS 回显请求超时: "+res.Err.Error())
		m.Status = model.StatusTimeout
		return m, false
	case res.Err != nil:
		return fail(base, model.OwnerTarget, "DNS 回显目标不可达: "+res.Err.Error()), false
	case !isOKStatus(res.StatusCode):
		return unknownMeasurement(base, fmt.Sprintf("DNS 回显无结果：回显服务返回 HTTP %d", res.StatusCode), ""), false
	}
	echo, ok := ParseDNSEcho(res.Body)
	if !ok {
		return unknownMeasurement(base, "DNS 回显无结果：响应中没有解析器地址", ""), false
	}
	if echo.Region == "" {
		m := unknownMeasurement(base, "DNS 回显未给出解析器地区", "")
		m.Message += "; " + echo.message()
		return m, false
	}
	m := okText(base, echo.Region)
	m.Message = echo.message()
	return m, true
}

// dnsTableTarget queries one region-table DNS echo resolver through the node.
func dnsTableTarget(ctx context.Context, r *run, base model.Measurement, target *Target) (model.Measurement, bool) {
	resolver, ok := r.engine.Config.Prober.(DNSProber)
	if !ok {
		return unknownMeasurement(base, "prober cannot query DNS through the node", ""), false
	}
	region, found, err := resolver.DNSServerRegion(ctx, r.path, []*Target{target})
	switch {
	case err != nil && errors.Is(err, errDNSConfig):
		return fail(base, model.OwnerBackend, "DNS 回显目标配置无效: "+err.Error()), false
	case err != nil && errors.Is(err, nodes.ErrUDPUnsupported):
		return unsupported(base, "节点不支持 UDP，无法经节点发送 DNS 查询（TCP 回退未得到应答）: "+err.Error()), false
	case err != nil && isNodeError(err):
		return fail(base, model.OwnerNode, "dns query through the node failed: "+err.Error()), false
	case err != nil && isDeadline(err):
		m := fail(base, model.OwnerTarget, "DNS 查询超时: "+err.Error())
		m.Status = model.StatusTimeout
		return m, false
	case err != nil:
		return fail(base, model.OwnerTarget, "DNS 回显目标不可达: "+err.Error()), false
	case !found || region == "":
		return unknownMeasurement(base, "DNS 回显无结果：应答地址不在 region= 映射表中", ""), false
	}
	// The region is a textual observation; no fabricated numeric encoding is
	// emitted for a two-letter region code.
	m := okText(base, region)
	m.Message = "DNSRegion"
	return m, true
}
