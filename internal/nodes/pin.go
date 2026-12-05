package nodes

import (
	"net/netip"
	"strings"
)

// PinServer returns a copy of a raw proxy configuration whose server is
// replaced by address (an IP resolved with the subscription's hosts/dns, or a
// hosts-mapped domain) while the TLS and HTTP identity keeps using the
// original domain. Without this, a node whose certificate or CDN routing
// depends on the server name would fail once the server became an IP:
//
//   - the SNI field (servername for vmess/vless, sni for the others) is set to
//     the original domain when the subscription left it empty;
//   - vmess/vless websocket and vmess HTTP obfuscation, which otherwise send
//     the server as the Host header, get the original domain as Host.
//
// Explicit values from the subscription are never overwritten. When original
// is itself an IP or equals address, the configuration is returned unchanged
// (still copied).
func PinServer(raw map[string]any, address, original string) map[string]any {
	cfg := CloneConfig(raw)
	if cfg == nil || address == "" {
		return cfg
	}
	original = strings.TrimSpace(original)
	if strings.EqualFold(address, original) {
		return cfg
	}
	cfg["server"] = address
	if _, err := netip.ParseAddr(strings.Trim(original, "[]")); err == nil || original == "" {
		return cfg
	}
	proto := strings.ToLower(stringValue(cfg["type"]))
	if key := sniKey(proto); key != "" && strings.TrimSpace(stringValue(cfg[key])) == "" {
		cfg[key] = original
	}
	network := strings.ToLower(stringValue(cfg["network"]))
	switch {
	case (proto == "vmess" || proto == "vless") && network == "ws":
		setHeaderIfMissing(cfg, "ws-opts", original, false)
	case proto == "vmess" && network == "http":
		setHeaderIfMissing(cfg, "http-opts", original, true)
	}
	return cfg
}

// sniKey names the field that carries the TLS server name for a protocol.
// Protocols without TLS (or without a server-name option) return "".
func sniKey(proto string) string {
	switch proto {
	case "vmess", "vless":
		return "servername"
	case "trojan", "anytls", "hysteria", "hysteria2", "tuic", "http", "gost-relay", "masque", "shadowquic", "trusttunnel":
		return "sni"
	default:
		return ""
	}
}

// setHeaderIfMissing sets <opts>.headers.Host unless any Host header exists.
// listValue stores the header as a list (vmess http-opts uses []string).
func setHeaderIfMissing(cfg map[string]any, optsKey, host string, listValue bool) {
	opts, _ := cfg[optsKey].(map[string]any)
	if opts == nil {
		opts = map[string]any{}
	}
	headers, _ := opts["headers"].(map[string]any)
	if headers == nil {
		headers = map[string]any{}
	}
	for k, v := range headers {
		if strings.EqualFold(k, "host") && strings.TrimSpace(stringValue(v)) != "" && stringValue(v) != "[]" {
			return
		}
	}
	if listValue {
		headers["Host"] = []any{host}
	} else {
		headers["Host"] = host
	}
	opts["headers"] = headers
	cfg[optsKey] = opts
}

// PinLosesTLSName reports whether replacing the server of this configuration
// by an IP would lose a TLS name that cannot be restored through a
// configuration field (socks5 over TLS verifies the certificate against the
// server field itself).
func PinLosesTLSName(raw map[string]any) bool {
	proto := strings.ToLower(stringValue(raw["type"]))
	if proto != "socks5" {
		return false
	}
	tls, _ := raw["tls"].(bool)
	skip, _ := raw["skip-cert-verify"].(bool)
	return tls && !skip
}
