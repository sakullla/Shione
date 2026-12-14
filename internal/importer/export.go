package importer

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/tideecho/tideecho/internal/model"
)

// SkippedExportNode explains why a node could not be losslessly serialized as
// a standard share link URI.
type SkippedExportNode struct {
	InstanceID string `json:"instance_id,omitempty"`
	Name       string `json:"name"`
	Protocol   string `json:"protocol"`
	Reason     string `json:"reason"`
	ReasonEN   string `json:"reason_en"`
}

// ShareLinkExportResult holds the lossless share-link export output together
// with explicit diagnostics for any complex nodes that require Mihomo YAML.
type ShareLinkExportResult struct {
	Links   []string            `json:"links"`
	Text    string              `json:"text"`
	Base64  string              `json:"base64"`
	Skipped []SkippedExportNode `json:"skipped,omitempty"`
}

// ExportMihomoYAML serializes nodes into a lossless Mihomo/ClashMeta YAML
// document ("proxies:") preserving every nested protocol and transport field.
func ExportMihomoYAML(nodes []model.ProxyNode) ([]byte, error) {
	if len(nodes) == 0 {
		return nil, errors.New("no nodes to export")
	}
	proxies := make([]map[string]any, 0, len(nodes))
	usedNames := make(map[string]int, len(nodes))
	for i, n := range nodes {
		cfg := exportConfigMap(n)
		name := strings.TrimSpace(n.Name)
		if name == "" {
			name = strings.TrimSpace(mapString(cfg, "name"))
		}
		if name == "" {
			proto := strings.TrimSpace(n.Protocol)
			if proto == "" {
				proto = "node"
			}
			name = fmt.Sprintf("%s-%d", proto, i+1)
		}
		name = uniqueExportName(name, usedNames)
		cfg["name"] = name
		proxies = append(proxies, cfg)
	}
	doc := struct {
		Proxies []map[string]any `yaml:"proxies"`
	}{
		Proxies: proxies,
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("encode mihomo yaml: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("finalize mihomo yaml: %w", err)
	}
	return buf.Bytes(), nil
}

// ExportShareLinks encodes nodes into standard share links and their Base64
// subscription payload. Nodes with protocols or advanced Mihomo fields that
// cannot be losslessly represented as standard URIs are never silently
// degraded; they are recorded in Skipped with explicit reasons.
func ExportShareLinks(nodes []model.ProxyNode) (ShareLinkExportResult, error) {
	res := ShareLinkExportResult{
		Links: []string{},
	}
	for _, n := range nodes {
		cfg := exportConfigMap(n)
		name := strings.TrimSpace(n.Name)
		if name == "" {
			name = strings.TrimSpace(mapString(cfg, "name"))
		}
		proto := strings.ToLower(strings.TrimSpace(mapString(cfg, "type")))
		if proto == "" {
			proto = strings.ToLower(strings.TrimSpace(n.Protocol))
		}
		link, skip := encodeNodeShareLink(name, proto, cfg)
		if skip != nil {
			res.Skipped = append(res.Skipped, SkippedExportNode{
				InstanceID: n.InstanceID,
				Name:       name,
				Protocol:   proto,
				Reason:     skip.zh,
				ReasonEN:   skip.en,
			})
			continue
		}
		res.Links = append(res.Links, link)
	}
	res.Text = strings.Join(res.Links, "\n")
	if res.Text != "" {
		res.Base64 = base64.StdEncoding.EncodeToString([]byte(res.Text))
	}
	return res, nil
}

type exportSkipReason struct {
	zh string
	en string
}

func skipUnsupportedProtocol(proto string) *exportSkipReason {
	label := proto
	if label == "" {
		label = "unknown"
	}
	return &exportSkipReason{
		zh: fmt.Sprintf("协议 %s 不支持无损分享链接导出，建议改用 Mihomo YAML", label),
		en: fmt.Sprintf("Protocol %s does not support lossless share-link export; use Mihomo YAML instead", label),
	}
}

func skipUnsupportedFields(fields []string) *exportSkipReason {
	sort.Strings(fields)
	joined := strings.Join(fields, ", ")
	return &exportSkipReason{
		zh: fmt.Sprintf("包含分享链接无法无损表达的字段（%s），建议改用 Mihomo YAML", joined),
		en: fmt.Sprintf("Contains fields that cannot be losslessly represented in a share link (%s); use Mihomo YAML instead", joined),
	}
}

func skipInvalidConfig(zh, en string) *exportSkipReason {
	return &exportSkipReason{zh: zh, en: en}
}

func uniqueExportName(base string, used map[string]int) string {
	if used[base] == 0 {
		used[base] = 1
		return base
	}
	for n := used[base] + 1; ; n++ {
		candidate := fmt.Sprintf("%s (%d)", base, n)
		if used[candidate] == 0 {
			used[base] = n
			used[candidate] = 1
			return candidate
		}
	}
}

func exportConfigMap(n model.ProxyNode) map[string]any {
	out := deepCopyExportMap(n.Config)
	if out == nil {
		out = map[string]any{}
	}
	if _, ok := out["type"]; !ok && n.Protocol != "" {
		out["type"] = n.Protocol
	}
	if _, ok := out["server"]; !ok && n.Server != "" {
		out["server"] = n.Server
	}
	if _, ok := out["port"]; !ok && n.Port > 0 {
		out["port"] = n.Port
	}
	if n.Name != "" {
		out["name"] = n.Name
	}
	return out
}

func deepCopyExportMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = deepCopyExportValue(v)
	}
	return out
}

func deepCopyExportValue(v any) any {
	switch val := v.(type) {
	case map[string]any:
		return deepCopyExportMap(val)
	case map[any]any:
		out := make(map[string]any, len(val))
		for k, item := range val {
			out[fmt.Sprint(k)] = deepCopyExportValue(item)
		}
		return out
	case []any:
		out := make([]any, len(val))
		for i, item := range val {
			out[i] = deepCopyExportValue(item)
		}
		return out
	case []string:
		out := make([]string, len(val))
		copy(out, val)
		return out
	case []map[string]any:
		out := make([]map[string]any, len(val))
		for i, item := range val {
			out[i] = deepCopyExportMap(item)
		}
		return out
	case float64:
		if !math.IsNaN(val) && !math.IsInf(val, 0) && math.Trunc(val) == val && val >= -1<<53 && val <= 1<<53 {
			return int64(val)
		}
		return val
	case json.Number:
		if n, err := val.Int64(); err == nil {
			return n
		}
		if f, err := val.Float64(); err == nil {
			return f
		}
		return val.String()
	default:
		return val
	}
}

func encodeNodeShareLink(name, proto string, cfg map[string]any) (string, *exportSkipReason) {
	switch proto {
	case "ss", "shadowsocks":
		return encodeSSLink(name, cfg)
	case "ssr", "shadowsocksr":
		return encodeSSRLink(name, cfg)
	case "socks5", "socks":
		return encodeSocks5Link(name, cfg)
	case "vmess":
		return encodeVMessLink(name, cfg)
	case "vless":
		return encodeVLESSLink(name, cfg)
	case "trojan":
		return encodeTrojanLink(name, cfg)
	case "hysteria2", "hy2":
		return encodeHysteria2Link(name, cfg)
	case "tuic":
		return encodeTUICLink(name, cfg)
	case "anytls":
		return encodeAnyTLSLink(name, cfg)
	case "http", "https":
		return encodeHTTPLink(name, proto, cfg)
	default:
		return "", skipUnsupportedProtocol(proto)
	}
}

func isZeroExportValue(v any) bool {
	if v == nil {
		return true
	}
	switch val := v.(type) {
	case string:
		return strings.TrimSpace(val) == ""
	case bool:
		return !val
	case int:
		return val == 0
	case int64:
		return val == 0
	case float64:
		return val == 0
	case []any:
		return len(val) == 0
	case []string:
		return len(val) == 0
	case map[string]any:
		return len(val) == 0
	default:
		return false
	}
}

func checkAllowedKeys(cfg map[string]any, allowed map[string]bool) []string {
	var extra []string
	for k, v := range cfg {
		if allowed[k] {
			continue
		}
		if isZeroExportValue(v) {
			continue
		}
		extra = append(extra, k)
	}
	return extra
}

func exportServerPort(cfg map[string]any) (string, int, *exportSkipReason) {
	server := strings.TrimSpace(mapString(cfg, "server"))
	port := exportInt(cfg, "port")
	if server == "" || port <= 0 || port > 65535 {
		return "", 0, skipInvalidConfig("缺少有效的服务器地址或端口", "Missing valid server or port")
	}
	return server, port, nil
}

func exportInt(m map[string]any, key string) int {
	v, ok := m[key]
	if !ok || v == nil {
		return 0
	}
	switch val := v.(type) {
	case int:
		return val
	case int64:
		return int(val)
	case float64:
		return int(val)
	case json.Number:
		n, _ := val.Int64()
		return int(n)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(val))
		return n
	default:
		return 0
	}
}

func exportStringSlice(m map[string]any, key string) ([]string, bool) {
	v, ok := m[key]
	if !ok || v == nil {
		return nil, true
	}
	switch val := v.(type) {
	case string:
		if strings.TrimSpace(val) == "" {
			return nil, true
		}
		return []string{strings.TrimSpace(val)}, true
	case []string:
		var out []string
		for _, item := range val {
			if s := strings.TrimSpace(item); s != "" {
				out = append(out, s)
			}
		}
		return out, true
	case []any:
		var out []string
		for _, item := range val {
			s := strings.TrimSpace(fmt.Sprint(item))
			if s != "" {
				out = append(out, s)
			}
		}
		return out, true
	default:
		return nil, false
	}
}

func exportMap(m map[string]any, key string) (map[string]any, bool) {
	v, ok := m[key]
	if !ok || v == nil {
		return nil, false
	}
	sub, ok := v.(map[string]any)
	return sub, ok
}

func formatFragment(name string) string {
	if name == "" {
		return ""
	}
	return "#" + url.PathEscape(name)
}

func encodeQuerySorted(q url.Values) string {
	if len(q) == 0 {
		return ""
	}
	return "?" + q.Encode()
}

func encodeSSLink(name string, cfg map[string]any) (string, *exportSkipReason) {
	allowed := map[string]bool{
		"name": true, "type": true, "server": true, "port": true,
		"cipher": true, "password": true, "udp": true,
		"plugin": true, "plugin-opts": true,
	}
	if extra := checkAllowedKeys(cfg, allowed); len(extra) > 0 {
		return "", skipUnsupportedFields(extra)
	}
	server, port, skip := exportServerPort(cfg)
	if skip != nil {
		return "", skip
	}
	cipher := strings.TrimSpace(mapString(cfg, "cipher"))
	password := mapString(cfg, "password")
	if cipher == "" || password == "" {
		return "", skipInvalidConfig("Shadowsocks 缺少加密方式或密码", "Shadowsocks node missing cipher or password")
	}
	pluginVal := ""
	plugin := strings.TrimSpace(mapString(cfg, "plugin"))
	if plugin != "" {
		opts, _ := exportMap(cfg, "plugin-opts")
		switch plugin {
		case "obfs", "obfs-local", "simple-obfs":
			if extra := checkAllowedKeys(opts, map[string]bool{"mode": true, "host": true}); len(extra) > 0 {
				return "", skipUnsupportedFields(prefixKeys("plugin-opts.", extra))
			}
			parts := []string{"obfs-local"}
			if mode := strings.TrimSpace(mapString(opts, "mode")); mode != "" {
				parts = append(parts, "obfs="+mode)
			}
			if host := strings.TrimSpace(mapString(opts, "host")); host != "" {
				parts = append(parts, "obfs-host="+host)
			}
			pluginVal = strings.Join(parts, ";")
		case "v2ray-plugin":
			if extra := checkAllowedKeys(opts, map[string]bool{"mode": true, "host": true, "path": true, "tls": true}); len(extra) > 0 {
				return "", skipUnsupportedFields(prefixKeys("plugin-opts.", extra))
			}
			parts := []string{"v2ray-plugin"}
			if mode := strings.TrimSpace(mapString(opts, "mode")); mode != "" {
				parts = append(parts, "mode="+mode)
			}
			if host := strings.TrimSpace(mapString(opts, "host")); host != "" {
				parts = append(parts, "host="+host)
			}
			if path := strings.TrimSpace(mapString(opts, "path")); path != "" {
				parts = append(parts, "path="+path)
			}
			if mapBool(opts, "tls") {
				parts = append(parts, "tls")
			}
			pluginVal = strings.Join(parts, ";")
		default:
			return "", skipUnsupportedFields([]string{"plugin:" + plugin})
		}
	} else if opts, ok := exportMap(cfg, "plugin-opts"); ok && len(opts) > 0 {
		return "", skipUnsupportedFields([]string{"plugin-opts"})
	}

	userInfo := base64.RawURLEncoding.EncodeToString([]byte(cipher + ":" + password))
	hostPort := net.JoinHostPort(server, strconv.Itoa(port))
	q := url.Values{}
	if pluginVal != "" {
		q.Set("plugin", pluginVal)
	}
	return "ss://" + userInfo + "@" + hostPort + encodeQuerySorted(q) + formatFragment(name), nil
}

func encodeVMessLink(name string, cfg map[string]any) (string, *exportSkipReason) {
	allowed := map[string]bool{
		"name": true, "type": true, "server": true, "port": true, "udp": true,
		"uuid": true, "alterId": true, "cipher": true,
		"tls": true, "servername": true, "sni": true, "skip-cert-verify": true,
		"client-fingerprint": true, "alpn": true,
		"packet-encoding": true, "global-padding": true, "authenticated-length": true,
		"network": true, "ws-opts": true, "grpc-opts": true, "h2-opts": true, "http-opts": true, "xhttp-opts": true,
	}
	if extra := checkAllowedKeys(cfg, allowed); len(extra) > 0 {
		return "", skipUnsupportedFields(extra)
	}
	server, port, skip := exportServerPort(cfg)
	if skip != nil {
		return "", skip
	}
	uuid := strings.TrimSpace(mapString(cfg, "uuid"))
	if uuid == "" {
		return "", skipInvalidConfig("VMess 缺少 UUID", "VMess node missing UUID")
	}
	netType := strings.ToLower(strings.TrimSpace(mapString(cfg, "network")))
	if netType == "" {
		netType = "tcp"
	}
	if err := validateTransportPresence(cfg, netType); err != nil {
		return "", err
	}
	obj := map[string]any{
		"v":    "2",
		"ps":   name,
		"add":  server,
		"port": port,
		"id":   uuid,
		"aid":  exportInt(cfg, "alterId"),
		"scy":  defaultString(mapString(cfg, "cipher"), "auto"),
		"net":  netType,
		"type": "none",
	}
	if mapBool(cfg, "tls") {
		obj["tls"] = "tls"
	} else {
		obj["tls"] = ""
	}
	if sni := firstNonEmpty(mapString(cfg, "servername"), mapString(cfg, "sni")); sni != "" {
		obj["sni"] = sni
	}
	if mapBool(cfg, "skip-cert-verify") {
		obj["allowInsecure"] = true
	}
	if fp := strings.TrimSpace(mapString(cfg, "client-fingerprint")); fp != "" {
		obj["fp"] = fp
	}
	if alpn, ok := exportStringSlice(cfg, "alpn"); !ok {
		return "", skipUnsupportedFields([]string{"alpn"})
	} else if len(alpn) > 0 {
		obj["alpn"] = strings.Join(alpn, ",")
	}
	if pe := strings.TrimSpace(mapString(cfg, "packet-encoding")); pe != "" {
		obj["packetEncoding"] = pe
	}
	if mapBool(cfg, "global-padding") {
		obj["globalPadding"] = true
	}
	if mapBool(cfg, "authenticated-length") {
		obj["authenticatedLength"] = true
	}

	switch netType {
	case "tcp":
	case "ws":
		path, host, ed, skip := extractWSOpts(cfg)
		if skip != nil {
			return "", skip
		}
		if path != "" {
			obj["path"] = path
		}
		if host != "" {
			obj["host"] = host
		}
		if ed > 0 {
			obj["ed"] = ed
		}
	case "grpc":
		service, skip := extractGRPCOpts(cfg)
		if skip != nil {
			return "", skip
		}
		if service != "" {
			obj["path"] = service
		}
	case "h2":
		path, hosts, skip := extractH2Opts(cfg)
		if skip != nil {
			return "", skip
		}
		if path != "" {
			obj["path"] = path
		}
		if len(hosts) > 0 {
			obj["host"] = strings.Join(hosts, ",")
		}
	case "http":
		path, host, skip := extractHTTPOpts(cfg)
		if skip != nil {
			return "", skip
		}
		obj["net"] = "tcp"
		obj["type"] = "http"
		if path != "" {
			obj["path"] = path
		}
		if host != "" {
			obj["host"] = host
		}
	case "xhttp":
		path, host, mode, skip := extractXHTTPOpts(cfg)
		if skip != nil {
			return "", skip
		}
		if path != "" {
			obj["path"] = path
		}
		if host != "" {
			obj["host"] = host
		}
		if mode != "" {
			obj["mode"] = mode
		}
	default:
		return "", skipUnsupportedFields([]string{"network:" + netType})
	}

	raw, err := json.Marshal(obj)
	if err != nil {
		return "", skipInvalidConfig("编码 VMess JSON 失败", "Failed to encode VMess JSON")
	}
	return "vmess://" + base64.StdEncoding.EncodeToString(raw), nil
}

func encodeVLESSLink(name string, cfg map[string]any) (string, *exportSkipReason) {
	allowed := map[string]bool{
		"name": true, "type": true, "server": true, "port": true, "udp": true,
		"uuid": true, "encryption": true, "flow": true,
		"tls": true, "servername": true, "sni": true, "alpn": true,
		"skip-cert-verify": true, "client-fingerprint": true, "reality-opts": true,
		"network": true, "ws-opts": true, "grpc-opts": true, "h2-opts": true, "http-opts": true, "xhttp-opts": true,
	}
	if extra := checkAllowedKeys(cfg, allowed); len(extra) > 0 {
		return "", skipUnsupportedFields(extra)
	}
	server, port, skip := exportServerPort(cfg)
	if skip != nil {
		return "", skip
	}
	uuid := strings.TrimSpace(mapString(cfg, "uuid"))
	if uuid == "" {
		return "", skipInvalidConfig("VLESS 缺少 UUID", "VLESS node missing UUID")
	}
	q := url.Values{}
	enc := defaultString(mapString(cfg, "encryption"), "none")
	q.Set("encryption", enc)
	if flow := strings.TrimSpace(mapString(cfg, "flow")); flow != "" {
		q.Set("flow", flow)
	}
	if skip := applyExportTLS(q, cfg, false); skip != nil {
		return "", skip
	}
	if skip := applyExportTransport(q, cfg); skip != nil {
		return "", skip
	}
	u := &url.URL{
		Scheme: "vless",
		User:   url.User(uuid),
		Host:   net.JoinHostPort(server, strconv.Itoa(port)),
	}
	return u.String() + encodeQuerySorted(q) + formatFragment(name), nil
}

func encodeTrojanLink(name string, cfg map[string]any) (string, *exportSkipReason) {
	allowed := map[string]bool{
		"name": true, "type": true, "server": true, "port": true, "udp": true,
		"password": true, "tls": true, "sni": true, "servername": true,
		"alpn": true, "skip-cert-verify": true, "client-fingerprint": true, "reality-opts": true,
		"network": true, "ws-opts": true, "grpc-opts": true, "h2-opts": true, "http-opts": true, "xhttp-opts": true,
	}
	if extra := checkAllowedKeys(cfg, allowed); len(extra) > 0 {
		return "", skipUnsupportedFields(extra)
	}
	server, port, skip := exportServerPort(cfg)
	if skip != nil {
		return "", skip
	}
	password := mapString(cfg, "password")
	if password == "" {
		return "", skipInvalidConfig("Trojan 缺少密码", "Trojan node missing password")
	}
	if rawTLS, exists := cfg["tls"]; exists {
		if b, ok := rawTLS.(bool); ok && !b {
			return "", skipUnsupportedFields([]string{"tls:false"})
		}
	}
	q := url.Values{}
	if skip := applyExportTLS(q, cfg, true); skip != nil {
		return "", skip
	}
	if skip := applyExportTransport(q, cfg); skip != nil {
		return "", skip
	}
	u := &url.URL{
		Scheme: "trojan",
		User:   url.User(password),
		Host:   net.JoinHostPort(server, strconv.Itoa(port)),
	}
	return u.String() + encodeQuerySorted(q) + formatFragment(name), nil
}

func encodeHysteria2Link(name string, cfg map[string]any) (string, *exportSkipReason) {
	allowed := map[string]bool{
		"name": true, "type": true, "server": true, "port": true, "udp": true,
		"password": true, "sni": true, "obfs": true, "obfs-password": true,
		"up": true, "down": true, "alpn": true, "skip-cert-verify": true, "fingerprint": true,
	}
	if extra := checkAllowedKeys(cfg, allowed); len(extra) > 0 {
		return "", skipUnsupportedFields(extra)
	}
	server, port, skip := exportServerPort(cfg)
	if skip != nil {
		return "", skip
	}
	password := mapString(cfg, "password")
	if password == "" {
		return "", skipInvalidConfig("Hysteria2 缺少密码", "Hysteria2 node missing password")
	}
	q := url.Values{}
	if sni := strings.TrimSpace(mapString(cfg, "sni")); sni != "" {
		q.Set("sni", sni)
	}
	if obfs := strings.TrimSpace(mapString(cfg, "obfs")); obfs != "" {
		q.Set("obfs", obfs)
	}
	if obfsPass := mapString(cfg, "obfs-password"); obfsPass != "" {
		q.Set("obfs-password", obfsPass)
	}
	if up := strings.TrimSpace(mapString(cfg, "up")); up != "" {
		q.Set("up", up)
	}
	if down := strings.TrimSpace(mapString(cfg, "down")); down != "" {
		q.Set("down", down)
	}
	if alpn, ok := exportStringSlice(cfg, "alpn"); !ok {
		return "", skipUnsupportedFields([]string{"alpn"})
	} else if len(alpn) > 0 {
		q.Set("alpn", strings.Join(alpn, ","))
	}
	if mapBool(cfg, "skip-cert-verify") {
		q.Set("insecure", "1")
	}
	if fp := strings.TrimSpace(mapString(cfg, "fingerprint")); fp != "" {
		q.Set("pinSHA256", fp)
	}
	u := &url.URL{
		Scheme: "hysteria2",
		User:   url.User(password),
		Host:   net.JoinHostPort(server, strconv.Itoa(port)),
	}
	return u.String() + encodeQuerySorted(q) + formatFragment(name), nil
}

func encodeTUICLink(name string, cfg map[string]any) (string, *exportSkipReason) {
	allowed := map[string]bool{
		"name": true, "type": true, "server": true, "port": true, "udp": true,
		"uuid": true, "password": true, "token": true,
		"sni": true, "alpn": true, "udp-relay-mode": true,
		"congestion-controller": true, "skip-cert-verify": true,
	}
	if extra := checkAllowedKeys(cfg, allowed); len(extra) > 0 {
		return "", skipUnsupportedFields(extra)
	}
	server, port, skip := exportServerPort(cfg)
	if skip != nil {
		return "", skip
	}
	uuid := strings.TrimSpace(mapString(cfg, "uuid"))
	password := mapString(cfg, "password")
	token := strings.TrimSpace(mapString(cfg, "token"))
	if uuid == "" && token == "" {
		return "", skipInvalidConfig("TUIC 缺少 UUID 或 Token", "TUIC node missing UUID or token")
	}
	q := url.Values{}
	if token != "" {
		q.Set("token", token)
	}
	if sni := strings.TrimSpace(mapString(cfg, "sni")); sni != "" {
		q.Set("sni", sni)
	}
	if alpn, ok := exportStringSlice(cfg, "alpn"); !ok {
		return "", skipUnsupportedFields([]string{"alpn"})
	} else if len(alpn) > 0 {
		q.Set("alpn", strings.Join(alpn, ","))
	}
	if mode := strings.TrimSpace(mapString(cfg, "udp-relay-mode")); mode != "" {
		q.Set("udp-relay-mode", mode)
	}
	if cc := strings.TrimSpace(mapString(cfg, "congestion-controller")); cc != "" {
		q.Set("congestion-controller", cc)
	}
	if mapBool(cfg, "skip-cert-verify") {
		q.Set("insecure", "1")
	}
	var user *url.Userinfo
	if uuid != "" {
		if password != "" {
			user = url.UserPassword(uuid, password)
		} else {
			user = url.User(uuid)
		}
	}
	u := &url.URL{
		Scheme: "tuic",
		User:   user,
		Host:   net.JoinHostPort(server, strconv.Itoa(port)),
	}
	return u.String() + encodeQuerySorted(q) + formatFragment(name), nil
}

func encodeAnyTLSLink(name string, cfg map[string]any) (string, *exportSkipReason) {
	allowed := map[string]bool{
		"name": true, "type": true, "server": true, "port": true, "udp": true,
		"password": true, "sni": true, "skip-cert-verify": true, "alpn": true,
		"client-fingerprint": true, "fingerprint": true, "client-metadata": true,
		"idle-session-check-interval": true, "idle-session-timeout": true, "min-idle-session": true,
	}
	if extra := checkAllowedKeys(cfg, allowed); len(extra) > 0 {
		return "", skipUnsupportedFields(extra)
	}
	server, port, skip := exportServerPort(cfg)
	if skip != nil {
		return "", skip
	}
	password := mapString(cfg, "password")
	if password == "" {
		return "", skipInvalidConfig("AnyTLS 缺少密码", "AnyTLS node missing password")
	}
	q := url.Values{}
	if sni := strings.TrimSpace(mapString(cfg, "sni")); sni != "" {
		q.Set("sni", sni)
	}
	if mapBool(cfg, "skip-cert-verify") {
		q.Set("insecure", "1")
	}
	if alpn, ok := exportStringSlice(cfg, "alpn"); !ok {
		return "", skipUnsupportedFields([]string{"alpn"})
	} else if len(alpn) > 0 {
		q.Set("alpn", strings.Join(alpn, ","))
	}
	if fp := strings.TrimSpace(mapString(cfg, "client-fingerprint")); fp != "" {
		q.Set("fp", fp)
	}
	if pin := strings.TrimSpace(mapString(cfg, "fingerprint")); pin != "" {
		q.Set("fingerprint", pin)
	}
	if metadata := strings.TrimSpace(mapString(cfg, "client-metadata")); metadata != "" {
		q.Set("client_metadata", metadata)
	}
	for _, key := range []string{"idle-session-check-interval", "idle-session-timeout", "min-idle-session"} {
		if _, exists := cfg[key]; exists && !isZeroExportValue(cfg[key]) {
			q.Set(strings.ReplaceAll(key, "-", "_"), strconv.Itoa(exportInt(cfg, key)))
		}
	}
	if rawUDP, exists := cfg["udp"]; exists {
		if b, ok := rawUDP.(bool); ok && !b {
			q.Set("udp", "false")
		}
	}
	u := &url.URL{
		Scheme: "anytls",
		User:   url.User(password),
		Host:   net.JoinHostPort(server, strconv.Itoa(port)),
	}
	return u.String() + encodeQuerySorted(q) + formatFragment(name), nil
}

func encodeHTTPLink(name, proto string, cfg map[string]any) (string, *exportSkipReason) {
	allowed := map[string]bool{
		"name": true, "type": true, "server": true, "port": true,
		"username": true, "password": true, "tls": true, "sni": true,
	}
	if extra := checkAllowedKeys(cfg, allowed); len(extra) > 0 {
		return "", skipUnsupportedFields(extra)
	}
	server, port, skip := exportServerPort(cfg)
	if skip != nil {
		return "", skip
	}
	scheme := "http"
	if proto == "https" || mapBool(cfg, "tls") {
		scheme = "https"
	}
	q := url.Values{}
	if sni := strings.TrimSpace(mapString(cfg, "sni")); sni != "" {
		if scheme != "https" {
			return "", skipUnsupportedFields([]string{"sni"})
		}
		q.Set("sni", sni)
	}
	var user *url.Userinfo
	username := mapString(cfg, "username")
	password := mapString(cfg, "password")
	if username != "" {
		if password != "" {
			user = url.UserPassword(username, password)
		} else {
			user = url.User(username)
		}
	} else if password != "" {
		return "", skipUnsupportedFields([]string{"password"})
	}
	u := &url.URL{
		Scheme: scheme,
		User:   user,
		Host:   net.JoinHostPort(server, strconv.Itoa(port)),
	}
	return u.String() + encodeQuerySorted(q) + formatFragment(name), nil
}

func encodeSocks5Link(name string, cfg map[string]any) (string, *exportSkipReason) {
	allowed := map[string]bool{
		"name": true, "type": true, "server": true, "port": true,
		"username": true, "password": true, "tls": true, "skip-cert-verify": true,
		"udp": true, "fingerprint": true,
	}
	if extra := checkAllowedKeys(cfg, allowed); len(extra) > 0 {
		return "", skipUnsupportedFields(extra)
	}
	server, port, skip := exportServerPort(cfg)
	if skip != nil {
		return "", skip
	}
	var user *url.Userinfo
	username := mapString(cfg, "username")
	password := mapString(cfg, "password")
	if username != "" {
		if password != "" {
			user = url.UserPassword(username, password)
		} else {
			user = url.User(username)
		}
	} else if password != "" {
		return "", skipUnsupportedFields([]string{"password"})
	}
	q := url.Values{}
	if mapBool(cfg, "tls") {
		q.Set("tls", "1")
	}
	if mapBool(cfg, "skip-cert-verify") {
		q.Set("insecure", "1")
	}
	if fp := strings.TrimSpace(mapString(cfg, "fingerprint")); fp != "" {
		q.Set("fingerprint", fp)
	}
	if rawUDP, exists := cfg["udp"]; exists {
		if b, ok := rawUDP.(bool); ok && !b {
			q.Set("udp", "false")
		}
	}
	u := &url.URL{
		Scheme: "socks5",
		User:   user,
		Host:   net.JoinHostPort(server, strconv.Itoa(port)),
	}
	return u.String() + encodeQuerySorted(q) + formatFragment(name), nil
}

func encodeSSRLink(name string, cfg map[string]any) (string, *exportSkipReason) {
	allowed := map[string]bool{
		"name": true, "type": true, "server": true, "port": true,
		"cipher": true, "password": true, "protocol": true, "protocol-param": true,
		"obfs": true, "obfs-param": true, "udp": true,
	}
	if extra := checkAllowedKeys(cfg, allowed); len(extra) > 0 {
		return "", skipUnsupportedFields(extra)
	}
	server, port, skip := exportServerPort(cfg)
	if skip != nil {
		return "", skip
	}
	cipher := strings.TrimSpace(mapString(cfg, "cipher"))
	password := mapString(cfg, "password")
	protocol := strings.TrimSpace(mapString(cfg, "protocol"))
	obfs := strings.TrimSpace(mapString(cfg, "obfs"))
	if cipher == "" || password == "" || protocol == "" || obfs == "" {
		return "", skipInvalidConfig("SSR 缺少必要字段（加密方式、密码、协议或混淆）", "SSR node missing required cipher, password, protocol or obfs")
	}
	host := server
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		host = "[" + host + "]"
	}
	passB64 := base64.RawURLEncoding.EncodeToString([]byte(password))
	core := fmt.Sprintf("%s:%d:%s:%s:%s:%s", host, port, protocol, cipher, obfs, passB64)

	var params []string
	if obfsParam := mapString(cfg, "obfs-param"); obfsParam != "" {
		params = append(params, "obfsparam="+base64.RawURLEncoding.EncodeToString([]byte(obfsParam)))
	}
	if protoParam := mapString(cfg, "protocol-param"); protoParam != "" {
		params = append(params, "protoparam="+base64.RawURLEncoding.EncodeToString([]byte(protoParam)))
	}
	if name != "" {
		params = append(params, "remarks="+base64.RawURLEncoding.EncodeToString([]byte(name)))
	}
	if rawUDP, exists := cfg["udp"]; exists {
		if b, ok := rawUDP.(bool); ok && !b {
			params = append(params, "udp=false")
		}
	}
	payload := core
	if len(params) > 0 {
		payload += "/?" + strings.Join(params, "&")
	}
	return "ssr://" + base64.RawURLEncoding.EncodeToString([]byte(payload)), nil
}

func applyExportTLS(q url.Values, cfg map[string]any, defaultTLS bool) *exportSkipReason {
	reality, hasReality := exportMap(cfg, "reality-opts")
	if hasReality && len(reality) > 0 {
		if extra := checkAllowedKeys(reality, map[string]bool{"public-key": true, "short-id": true}); len(extra) > 0 {
			return skipUnsupportedFields(prefixKeys("reality-opts.", extra))
		}
		q.Set("security", "reality")
		if pbk := strings.TrimSpace(mapString(reality, "public-key")); pbk != "" {
			q.Set("pbk", pbk)
		}
		if sid := strings.TrimSpace(mapString(reality, "short-id")); sid != "" {
			q.Set("sid", sid)
		}
	} else if mapBool(cfg, "tls") || defaultTLS {
		q.Set("security", "tls")
	} else {
		q.Set("security", "none")
	}
	if sni := firstNonEmpty(mapString(cfg, "servername"), mapString(cfg, "sni")); sni != "" {
		q.Set("sni", sni)
	}
	if alpn, ok := exportStringSlice(cfg, "alpn"); !ok {
		return skipUnsupportedFields([]string{"alpn"})
	} else if len(alpn) > 0 {
		q.Set("alpn", strings.Join(alpn, ","))
	}
	if mapBool(cfg, "skip-cert-verify") {
		q.Set("insecure", "1")
	}
	if fp := strings.TrimSpace(mapString(cfg, "client-fingerprint")); fp != "" {
		q.Set("fp", fp)
	}
	return nil
}

func applyExportTransport(q url.Values, cfg map[string]any) *exportSkipReason {
	netType := strings.ToLower(strings.TrimSpace(mapString(cfg, "network")))
	if netType == "" {
		netType = "tcp"
	}
	if skip := validateTransportPresence(cfg, netType); skip != nil {
		return skip
	}
	q.Set("type", netType)
	switch netType {
	case "tcp":
		return nil
	case "ws":
		path, host, ed, skip := extractWSOpts(cfg)
		if skip != nil {
			return skip
		}
		if path != "" {
			q.Set("path", path)
		}
		if host != "" {
			q.Set("host", host)
		}
		if ed > 0 {
			q.Set("ed", strconv.Itoa(ed))
		}
		return nil
	case "grpc":
		service, skip := extractGRPCOpts(cfg)
		if skip != nil {
			return skip
		}
		if service != "" {
			q.Set("serviceName", service)
		}
		return nil
	case "h2":
		path, hosts, skip := extractH2Opts(cfg)
		if skip != nil {
			return skip
		}
		if path != "" {
			q.Set("path", path)
		}
		if len(hosts) > 0 {
			q.Set("host", strings.Join(hosts, ","))
		}
		return nil
	case "http":
		path, host, skip := extractHTTPOpts(cfg)
		if skip != nil {
			return skip
		}
		if path != "" {
			q.Set("path", path)
		}
		if host != "" {
			q.Set("host", host)
		}
		return nil
	case "xhttp":
		path, host, mode, skip := extractXHTTPOpts(cfg)
		if skip != nil {
			return skip
		}
		if path != "" {
			q.Set("path", path)
		}
		if host != "" {
			q.Set("host", host)
		}
		if mode != "" {
			q.Set("mode", mode)
		}
		return nil
	default:
		return skipUnsupportedFields([]string{"network:" + netType})
	}
}

func validateTransportPresence(cfg map[string]any, netType string) *exportSkipReason {
	optsByNet := map[string]string{
		"ws":    "ws-opts",
		"grpc":  "grpc-opts",
		"h2":    "h2-opts",
		"http":  "http-opts",
		"xhttp": "xhttp-opts",
	}
	var extra []string
	for n, key := range optsByNet {
		if n == netType {
			continue
		}
		if v, ok := cfg[key]; ok && !isZeroExportValue(v) {
			extra = append(extra, key)
		}
	}
	if len(extra) > 0 {
		return skipUnsupportedFields(extra)
	}
	return nil
}

func extractWSOpts(cfg map[string]any) (string, string, int, *exportSkipReason) {
	opts, ok := exportMap(cfg, "ws-opts")
	if !ok || len(opts) == 0 {
		return "/", "", 0, nil
	}
	if extra := checkAllowedKeys(opts, map[string]bool{"path": true, "headers": true, "max-early-data": true}); len(extra) > 0 {
		return "", "", 0, skipUnsupportedFields(prefixKeys("ws-opts.", extra))
	}
	host := ""
	if headers, hasHeaders := exportMap(opts, "headers"); hasHeaders {
		var extra []string
		for k, v := range headers {
			if isZeroExportValue(v) {
				continue
			}
			if strings.EqualFold(k, "host") {
				if vals, ok := exportStringSlice(headers, k); ok && len(vals) == 1 {
					host = vals[0]
				} else {
					extra = append(extra, "ws-opts.headers."+k)
				}
			} else {
				extra = append(extra, "ws-opts.headers."+k)
			}
		}
		if len(extra) > 0 {
			return "", "", 0, skipUnsupportedFields(extra)
		}
	}
	path := defaultString(mapString(opts, "path"), "/")
	ed := exportInt(opts, "max-early-data")
	return path, host, ed, nil
}

func extractGRPCOpts(cfg map[string]any) (string, *exportSkipReason) {
	opts, ok := exportMap(cfg, "grpc-opts")
	if !ok || len(opts) == 0 {
		return "", nil
	}
	if extra := checkAllowedKeys(opts, map[string]bool{"grpc-service-name": true}); len(extra) > 0 {
		return "", skipUnsupportedFields(prefixKeys("grpc-opts.", extra))
	}
	return strings.TrimSpace(mapString(opts, "grpc-service-name")), nil
}

func extractH2Opts(cfg map[string]any) (string, []string, *exportSkipReason) {
	opts, ok := exportMap(cfg, "h2-opts")
	if !ok || len(opts) == 0 {
		return "/", nil, nil
	}
	if extra := checkAllowedKeys(opts, map[string]bool{"path": true, "host": true}); len(extra) > 0 {
		return "", nil, skipUnsupportedFields(prefixKeys("h2-opts.", extra))
	}
	hosts, ok := exportStringSlice(opts, "host")
	if !ok {
		return "", nil, skipUnsupportedFields([]string{"h2-opts.host"})
	}
	return defaultString(mapString(opts, "path"), "/"), hosts, nil
}

func extractHTTPOpts(cfg map[string]any) (string, string, *exportSkipReason) {
	opts, ok := exportMap(cfg, "http-opts")
	if !ok || len(opts) == 0 {
		return "/", "", nil
	}
	if extra := checkAllowedKeys(opts, map[string]bool{"path": true, "headers": true, "method": true}); len(extra) > 0 {
		return "", "", skipUnsupportedFields(prefixKeys("http-opts.", extra))
	}
	if method := strings.TrimSpace(mapString(opts, "method")); method != "" && !strings.EqualFold(method, "GET") {
		return "", "", skipUnsupportedFields([]string{"http-opts.method"})
	}
	paths, ok := exportStringSlice(opts, "path")
	if !ok || len(paths) > 1 {
		return "", "", skipUnsupportedFields([]string{"http-opts.path"})
	}
	path := "/"
	if len(paths) == 1 {
		path = paths[0]
	}
	host := ""
	if headers, hasHeaders := exportMap(opts, "headers"); hasHeaders {
		var extra []string
		for k, v := range headers {
			if isZeroExportValue(v) {
				continue
			}
			if strings.EqualFold(k, "host") {
				if vals, ok := exportStringSlice(headers, k); ok && len(vals) == 1 {
					host = vals[0]
				} else {
					extra = append(extra, "http-opts.headers."+k)
				}
			} else {
				extra = append(extra, "http-opts.headers."+k)
			}
		}
		if len(extra) > 0 {
			return "", "", skipUnsupportedFields(extra)
		}
	}
	return path, host, nil
}

func extractXHTTPOpts(cfg map[string]any) (string, string, string, *exportSkipReason) {
	opts, ok := exportMap(cfg, "xhttp-opts")
	if !ok || len(opts) == 0 {
		return "", "", "", nil
	}
	if extra := checkAllowedKeys(opts, map[string]bool{"path": true, "host": true, "mode": true}); len(extra) > 0 {
		return "", "", "", skipUnsupportedFields(prefixKeys("xhttp-opts.", extra))
	}
	return strings.TrimSpace(mapString(opts, "path")),
		strings.TrimSpace(mapString(opts, "host")),
		strings.TrimSpace(mapString(opts, "mode")),
		nil
}

func prefixKeys(prefix string, keys []string) []string {
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = prefix + k
	}
	return out
}
