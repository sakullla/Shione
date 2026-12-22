package importer

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/model"
)

// SingBoxExportResult holds the lossless sing-box JSON export output together
// with explicit diagnostics for any unsupported or complex nodes that require
// Mihomo YAML instead.
type SingBoxExportResult struct {
	Outbounds []map[string]any    `json:"outbounds"`
	JSON      string              `json:"json"`
	Skipped   []SkippedExportNode `json:"skipped,omitempty"`
}

// ExportSingBoxJSON maps cleaned Mihomo proxy nodes into a standard sing-box
// JSON document ({"outbounds": [...]}). Nodes with unsupported protocols or
// complex Mihomo fields that cannot be losslessly mapped are never silently
// dropped; they are recorded in Skipped with bilingual Chinese/English reasons.
func ExportSingBoxJSON(nodes []model.ProxyNode) (SingBoxExportResult, error) {
	res := SingBoxExportResult{
		Outbounds: []map[string]any{},
	}
	usedTags := make(map[string]int, len(nodes))
	for i, n := range nodes {
		cfg := exportConfigMap(n)
		name := strings.TrimSpace(n.Name)
		if name == "" {
			name = strings.TrimSpace(mapString(cfg, "name"))
		}
		proto := strings.ToLower(strings.TrimSpace(mapString(cfg, "type")))
		if proto == "" {
			proto = strings.ToLower(strings.TrimSpace(n.Protocol))
		}
		if name == "" {
			fallbackProto := proto
			if fallbackProto == "" {
				fallbackProto = "node"
			}
			name = fmt.Sprintf("%s-%d", fallbackProto, i+1)
		}

		outbound, skip := encodeNodeSingBox(proto, cfg)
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
		outbound["tag"] = uniqueExportName(name, usedTags)
		res.Outbounds = append(res.Outbounds, outbound)
	}

	if len(res.Outbounds) > 0 {
		doc := struct {
			Outbounds []map[string]any `json:"outbounds"`
		}{
			Outbounds: res.Outbounds,
		}
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err := enc.Encode(doc); err != nil {
			return SingBoxExportResult{}, fmt.Errorf("encode sing-box json: %w", err)
		}
		res.JSON = strings.TrimRight(buf.String(), "\n")
	}
	return res, nil
}

func skipSingBoxUnsupportedProtocol(proto string) *exportSkipReason {
	label := proto
	if label == "" {
		label = "unknown"
	}
	return &exportSkipReason{
		zh: fmt.Sprintf("协议 %s 不支持无损 sing-box JSON 导出，建议改用 Mihomo YAML", label),
		en: fmt.Sprintf("Protocol %s does not support lossless sing-box JSON export; use Mihomo YAML instead", label),
	}
}

func skipSingBoxUnsupportedFields(fields []string) *exportSkipReason {
	sort.Strings(fields)
	joined := strings.Join(fields, ", ")
	return &exportSkipReason{
		zh: fmt.Sprintf("包含 sing-box JSON 无法无损映射的字段（%s），建议改用 Mihomo YAML", joined),
		en: fmt.Sprintf("Contains fields that cannot be losslessly mapped to sing-box JSON (%s); use Mihomo YAML instead", joined),
	}
}

func encodeNodeSingBox(proto string, cfg map[string]any) (map[string]any, *exportSkipReason) {
	switch proto {
	case "ss", "shadowsocks":
		return encodeSingBoxShadowsocks(cfg)
	case "vmess":
		return encodeSingBoxVMess(cfg)
	case "vless":
		return encodeSingBoxVLESS(cfg)
	case "trojan":
		return encodeSingBoxTrojan(cfg)
	case "hysteria2", "hy2":
		return encodeSingBoxHysteria2(cfg)
	case "tuic":
		return encodeSingBoxTUIC(cfg)
	case "socks5", "socks":
		return encodeSingBoxSocks(cfg)
	case "http", "https":
		return encodeSingBoxHTTP(proto, cfg)
	case "anytls":
		return encodeSingBoxAnyTLS(cfg)
	default:
		return nil, skipSingBoxUnsupportedProtocol(proto)
	}
}

func checkAllowedKeysWithTransport(cfg map[string]any, allowed map[string]bool) []string {
	var extra []string
	unsupportedNet := ""
	if allowed["network"] {
		netType := strings.ToLower(strings.TrimSpace(mapString(cfg, "network")))
		switch netType {
		case "", "tcp", "ws", "httpupgrade", "grpc", "h2", "http":
		default:
			unsupportedNet = netType
		}
	}
	for k, v := range cfg {
		if allowed[k] || isZeroExportValue(v) {
			continue
		}
		if unsupportedNet != "" && k == unsupportedNet+"-opts" {
			continue
		}
		extra = append(extra, k)
	}
	if unsupportedNet != "" {
		extra = append(extra, "network:"+unsupportedNet)
	}
	return extra
}

func encodeSingBoxShadowsocks(cfg map[string]any) (map[string]any, *exportSkipReason) {
	allowed := map[string]bool{
		"name": true, "type": true, "server": true, "port": true,
		"cipher": true, "password": true, "udp": true,
		"udp-over-tcp": true, "udp-over-tcp-version": true,
		"plugin": true, "plugin-opts": true,
	}
	if extra := checkAllowedKeysWithTransport(cfg, allowed); len(extra) > 0 {
		return nil, skipSingBoxUnsupportedFields(extra)
	}
	server, port, skip := exportServerPort(cfg)
	if skip != nil {
		return nil, skip
	}
	method := strings.TrimSpace(mapString(cfg, "cipher"))
	password := mapString(cfg, "password")
	if method == "" || password == "" {
		return nil, skipInvalidConfig("Shadowsocks 缺少加密方式或密码", "Shadowsocks node missing cipher or password")
	}

	out := map[string]any{
		"type":        "shadowsocks",
		"server":      server,
		"server_port": port,
		"method":      method,
		"password":    password,
	}
	if isExplicitFalse(cfg, "udp") {
		out["network"] = "tcp"
	}
	if mapBool(cfg, "udp-over-tcp") {
		if rawVer, exists := cfg["udp-over-tcp-version"]; exists && !isZeroExportValue(rawVer) {
			ver := exportInt(cfg, "udp-over-tcp-version")
			if ver != 1 && ver != 2 {
				return nil, skipSingBoxUnsupportedFields([]string{"udp-over-tcp-version"})
			}
			out["udp_over_tcp"] = map[string]any{
				"enabled": true,
				"version": ver,
			}
		} else {
			out["udp_over_tcp"] = true
		}
	} else if rawVer, exists := cfg["udp-over-tcp-version"]; exists && !isZeroExportValue(rawVer) {
		return nil, skipSingBoxUnsupportedFields([]string{"udp-over-tcp-version"})
	}

	plugin := strings.TrimSpace(mapString(cfg, "plugin"))
	if plugin != "" {
		opts, skip := exportSingBoxMapField(cfg, "plugin-opts", "plugin-opts")
		if skip != nil {
			return nil, skip
		}
		switch plugin {
		case "obfs", "obfs-local", "simple-obfs":
			if extra := checkAllowedKeys(opts, map[string]bool{"mode": true, "host": true}); len(extra) > 0 {
				return nil, skipSingBoxUnsupportedFields(prefixKeys("plugin-opts.", extra))
			}
			out["plugin"] = "obfs-local"
			var parts []string
			if mode := strings.TrimSpace(mapString(opts, "mode")); mode != "" {
				parts = append(parts, "obfs="+mode)
			}
			if host := strings.TrimSpace(mapString(opts, "host")); host != "" {
				parts = append(parts, "obfs-host="+host)
			}
			if len(parts) > 0 {
				out["plugin_opts"] = strings.Join(parts, ";")
			}
		case "v2ray-plugin":
			if extra := checkAllowedKeys(opts, map[string]bool{"mode": true, "host": true, "path": true, "tls": true}); len(extra) > 0 {
				return nil, skipSingBoxUnsupportedFields(prefixKeys("plugin-opts.", extra))
			}
			out["plugin"] = "v2ray-plugin"
			var parts []string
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
			if len(parts) > 0 {
				out["plugin_opts"] = strings.Join(parts, ";")
			}
		default:
			return nil, skipSingBoxUnsupportedFields([]string{"plugin:" + plugin})
		}
	} else {
		opts, skip := exportSingBoxMapField(cfg, "plugin-opts", "plugin-opts")
		if skip != nil {
			return nil, skip
		}
		if len(opts) > 0 {
			return nil, skipSingBoxUnsupportedFields([]string{"plugin-opts"})
		}
	}
	return out, nil
}

func encodeSingBoxVMess(cfg map[string]any) (map[string]any, *exportSkipReason) {
	allowed := map[string]bool{
		"name": true, "type": true, "server": true, "port": true, "udp": true,
		"uuid": true, "alterId": true, "cipher": true,
		"packet-encoding": true, "global-padding": true, "authenticated-length": true,
		"tls": true, "servername": true, "sni": true, "skip-cert-verify": true,
		"alpn": true, "client-fingerprint": true,
		"network": true, "ws-opts": true, "grpc-opts": true,
		"h2-opts": true, "http-opts": true, "httpupgrade-opts": true,
	}
	if extra := checkAllowedKeysWithTransport(cfg, allowed); len(extra) > 0 {
		return nil, skipSingBoxUnsupportedFields(extra)
	}
	server, port, skip := exportServerPort(cfg)
	if skip != nil {
		return nil, skip
	}
	uuid := strings.TrimSpace(mapString(cfg, "uuid"))
	if uuid == "" {
		return nil, skipInvalidConfig("VMess 缺少 UUID", "VMess node missing UUID")
	}
	alterID := exportInt(cfg, "alterId")
	if alterID < 0 {
		return nil, skipInvalidConfig("VMess alterId 无效", "VMess node has invalid alterId")
	}

	out := map[string]any{
		"type":        "vmess",
		"server":      server,
		"server_port": port,
		"uuid":        uuid,
		"security":    defaultString(mapString(cfg, "cipher"), "auto"),
		"alter_id":    alterID,
	}
	if isExplicitFalse(cfg, "udp") {
		out["network"] = "tcp"
	}
	pe, skip := normalizeSingBoxPacketEncoding(cfg)
	if skip != nil {
		return nil, skip
	}
	if pe != "" {
		out["packet_encoding"] = pe
	}
	if mapBool(cfg, "global-padding") {
		out["global_padding"] = true
	}
	if mapBool(cfg, "authenticated-length") {
		out["authenticated_length"] = true
	}

	tlsObj, skip := buildSingBoxTLS(cfg, singBoxTLSOpts{
		defaultEnabled: false,
		allowReality:   false,
		allowUTLS:      true,
	})
	if skip != nil {
		return nil, skip
	}
	if tlsObj != nil {
		out["tls"] = tlsObj
	}

	transportObj, skip := buildSingBoxTransport(cfg)
	if skip != nil {
		return nil, skip
	}
	if transportObj != nil {
		out["transport"] = transportObj
	}
	return out, nil
}

func encodeSingBoxVLESS(cfg map[string]any) (map[string]any, *exportSkipReason) {
	allowed := map[string]bool{
		"name": true, "type": true, "server": true, "port": true, "udp": true,
		"uuid": true, "encryption": true, "flow": true, "packet-encoding": true,
		"tls": true, "servername": true, "sni": true, "skip-cert-verify": true,
		"alpn": true, "client-fingerprint": true, "reality-opts": true,
		"network": true, "ws-opts": true, "grpc-opts": true,
		"h2-opts": true, "http-opts": true, "httpupgrade-opts": true,
	}
	if extra := checkAllowedKeysWithTransport(cfg, allowed); len(extra) > 0 {
		return nil, skipSingBoxUnsupportedFields(extra)
	}
	server, port, skip := exportServerPort(cfg)
	if skip != nil {
		return nil, skip
	}
	uuid := strings.TrimSpace(mapString(cfg, "uuid"))
	if uuid == "" {
		return nil, skipInvalidConfig("VLESS 缺少 UUID", "VLESS node missing UUID")
	}
	if enc := strings.TrimSpace(mapString(cfg, "encryption")); enc != "" && !strings.EqualFold(enc, "none") {
		return nil, skipSingBoxUnsupportedFields([]string{"encryption"})
	}

	out := map[string]any{
		"type":        "vless",
		"server":      server,
		"server_port": port,
		"uuid":        uuid,
	}
	if flow := strings.TrimSpace(mapString(cfg, "flow")); flow != "" {
		out["flow"] = flow
	}
	pe, skip := normalizeSingBoxPacketEncoding(cfg)
	if skip != nil {
		return nil, skip
	}
	if pe != "" {
		out["packet_encoding"] = pe
	}
	if isExplicitFalse(cfg, "udp") {
		out["network"] = "tcp"
	}

	tlsObj, skip := buildSingBoxTLS(cfg, singBoxTLSOpts{
		defaultEnabled: false,
		allowReality:   true,
		allowUTLS:      true,
	})
	if skip != nil {
		return nil, skip
	}
	if tlsObj != nil {
		out["tls"] = tlsObj
	}

	transportObj, skip := buildSingBoxTransport(cfg)
	if skip != nil {
		return nil, skip
	}
	if transportObj != nil {
		out["transport"] = transportObj
	}
	return out, nil
}

func encodeSingBoxTrojan(cfg map[string]any) (map[string]any, *exportSkipReason) {
	allowed := map[string]bool{
		"name": true, "type": true, "server": true, "port": true, "udp": true,
		"password": true, "tls": true, "sni": true, "servername": true,
		"skip-cert-verify": true, "alpn": true, "client-fingerprint": true, "reality-opts": true,
		"network": true, "ws-opts": true, "grpc-opts": true,
		"h2-opts": true, "http-opts": true, "httpupgrade-opts": true,
	}
	if extra := checkAllowedKeysWithTransport(cfg, allowed); len(extra) > 0 {
		return nil, skipSingBoxUnsupportedFields(extra)
	}
	server, port, skip := exportServerPort(cfg)
	if skip != nil {
		return nil, skip
	}
	password := mapString(cfg, "password")
	if password == "" {
		return nil, skipInvalidConfig("Trojan 缺少密码", "Trojan node missing password")
	}
	if isExplicitFalse(cfg, "tls") {
		return nil, skipSingBoxUnsupportedFields([]string{"tls:false"})
	}

	out := map[string]any{
		"type":        "trojan",
		"server":      server,
		"server_port": port,
		"password":    password,
	}
	if isExplicitFalse(cfg, "udp") {
		out["network"] = "tcp"
	}

	tlsObj, skip := buildSingBoxTLS(cfg, singBoxTLSOpts{
		defaultEnabled: true,
		allowReality:   true,
		allowUTLS:      true,
	})
	if skip != nil {
		return nil, skip
	}
	if tlsObj != nil {
		out["tls"] = tlsObj
	}

	transportObj, skip := buildSingBoxTransport(cfg)
	if skip != nil {
		return nil, skip
	}
	if transportObj != nil {
		out["transport"] = transportObj
	}
	return out, nil
}

func encodeSingBoxHysteria2(cfg map[string]any) (map[string]any, *exportSkipReason) {
	allowed := map[string]bool{
		"name": true, "type": true, "server": true, "port": true, "udp": true,
		"password": true, "sni": true, "servername": true,
		"alpn": true, "skip-cert-verify": true,
		"obfs": true, "obfs-password": true, "up": true, "down": true,
	}
	if extra := checkAllowedKeysWithTransport(cfg, allowed); len(extra) > 0 {
		return nil, skipSingBoxUnsupportedFields(extra)
	}
	server, port, skip := exportServerPort(cfg)
	if skip != nil {
		return nil, skip
	}
	password := mapString(cfg, "password")
	if password == "" {
		return nil, skipInvalidConfig("Hysteria2 缺少密码", "Hysteria2 node missing password")
	}

	out := map[string]any{
		"type":        "hysteria2",
		"server":      server,
		"server_port": port,
		"password":    password,
	}
	if isExplicitFalse(cfg, "udp") {
		out["network"] = "tcp"
	}
	if rawUp, exists := cfg["up"]; exists && !isZeroExportValue(rawUp) {
		mbps, ok := parseSingBoxBandwidthMbps(rawUp)
		if !ok {
			return nil, skipSingBoxUnsupportedFields([]string{"up"})
		}
		if mbps > 0 {
			out["up_mbps"] = mbps
		}
	}
	if rawDown, exists := cfg["down"]; exists && !isZeroExportValue(rawDown) {
		mbps, ok := parseSingBoxBandwidthMbps(rawDown)
		if !ok {
			return nil, skipSingBoxUnsupportedFields([]string{"down"})
		}
		if mbps > 0 {
			out["down_mbps"] = mbps
		}
	}

	obfs := strings.TrimSpace(mapString(cfg, "obfs"))
	obfsPass := mapString(cfg, "obfs-password")
	if obfs != "" {
		if !strings.EqualFold(obfs, "salamander") {
			return nil, skipSingBoxUnsupportedFields([]string{"obfs:" + obfs})
		}
		if obfsPass == "" {
			return nil, skipInvalidConfig("Hysteria2 混淆缺少密码", "Hysteria2 obfs missing password")
		}
		out["obfs"] = map[string]any{
			"type":     "salamander",
			"password": obfsPass,
		}
	} else if obfsPass != "" {
		return nil, skipSingBoxUnsupportedFields([]string{"obfs-password"})
	}

	tlsObj, skip := buildSingBoxTLS(cfg, singBoxTLSOpts{
		defaultEnabled: true,
		allowReality:   false,
		allowUTLS:      false,
	})
	if skip != nil {
		return nil, skip
	}
	out["tls"] = tlsObj
	return out, nil
}

func encodeSingBoxTUIC(cfg map[string]any) (map[string]any, *exportSkipReason) {
	allowed := map[string]bool{
		"name": true, "type": true, "server": true, "port": true, "udp": true,
		"uuid": true, "password": true,
		"sni": true, "servername": true, "alpn": true, "skip-cert-verify": true, "disable-sni": true,
		"udp-relay-mode": true, "congestion-controller": true,
		"reduce-rtt": true, "heartbeat-interval": true,
	}
	if extra := checkAllowedKeysWithTransport(cfg, allowed); len(extra) > 0 {
		return nil, skipSingBoxUnsupportedFields(extra)
	}
	server, port, skip := exportServerPort(cfg)
	if skip != nil {
		return nil, skip
	}
	uuid := strings.TrimSpace(mapString(cfg, "uuid"))
	if uuid == "" {
		return nil, skipInvalidConfig("TUIC 缺少 UUID（sing-box 仅支持 TUIC v5）", "TUIC node missing UUID (sing-box only supports TUIC v5)")
	}

	out := map[string]any{
		"type":        "tuic",
		"server":      server,
		"server_port": port,
		"uuid":        uuid,
	}
	if password := mapString(cfg, "password"); password != "" {
		out["password"] = password
	}
	if cc := strings.TrimSpace(mapString(cfg, "congestion-controller")); cc != "" {
		out["congestion_control"] = cc
	}
	if mode := strings.TrimSpace(mapString(cfg, "udp-relay-mode")); mode != "" {
		out["udp_relay_mode"] = mode
	}
	if mapBool(cfg, "reduce-rtt") {
		out["zero_rtt_handshake"] = true
	}
	if rawHB, exists := cfg["heartbeat-interval"]; exists && !isZeroExportValue(rawHB) {
		ms := exportInt(cfg, "heartbeat-interval")
		if ms <= 0 {
			return nil, skipSingBoxUnsupportedFields([]string{"heartbeat-interval"})
		}
		if ms%1000 == 0 {
			out["heartbeat"] = fmt.Sprintf("%ds", ms/1000)
		} else {
			out["heartbeat"] = fmt.Sprintf("%dms", ms)
		}
	}
	if isExplicitFalse(cfg, "udp") {
		out["network"] = "tcp"
	}

	tlsObj, skip := buildSingBoxTLS(cfg, singBoxTLSOpts{
		defaultEnabled:  true,
		allowReality:    false,
		allowUTLS:       false,
		allowDisableSNI: true,
	})
	if skip != nil {
		return nil, skip
	}
	out["tls"] = tlsObj
	return out, nil
}

func encodeSingBoxSocks(cfg map[string]any) (map[string]any, *exportSkipReason) {
	allowed := map[string]bool{
		"name": true, "type": true, "server": true, "port": true,
		"username": true, "password": true, "udp": true,
	}
	if extra := checkAllowedKeysWithTransport(cfg, allowed); len(extra) > 0 {
		return nil, skipSingBoxUnsupportedFields(extra)
	}
	server, port, skip := exportServerPort(cfg)
	if skip != nil {
		return nil, skip
	}
	username := mapString(cfg, "username")
	password := mapString(cfg, "password")
	if password != "" && username == "" {
		return nil, skipSingBoxUnsupportedFields([]string{"password"})
	}

	out := map[string]any{
		"type":        "socks",
		"server":      server,
		"server_port": port,
		"version":     "5",
	}
	if username != "" {
		out["username"] = username
	}
	if password != "" {
		out["password"] = password
	}
	if isExplicitFalse(cfg, "udp") {
		out["network"] = "tcp"
	}
	return out, nil
}

func encodeSingBoxHTTP(proto string, cfg map[string]any) (map[string]any, *exportSkipReason) {
	allowed := map[string]bool{
		"name": true, "type": true, "server": true, "port": true,
		"username": true, "password": true, "headers": true,
		"tls": true, "sni": true, "servername": true,
		"skip-cert-verify": true, "alpn": true, "client-fingerprint": true,
		"udp": true,
	}
	if extra := checkAllowedKeysWithTransport(cfg, allowed); len(extra) > 0 {
		return nil, skipSingBoxUnsupportedFields(extra)
	}
	server, port, skip := exportServerPort(cfg)
	if skip != nil {
		return nil, skip
	}
	if mapBool(cfg, "udp") {
		return nil, skipSingBoxUnsupportedFields([]string{"udp"})
	}
	username := mapString(cfg, "username")
	password := mapString(cfg, "password")
	if password != "" && username == "" {
		return nil, skipSingBoxUnsupportedFields([]string{"password"})
	}

	out := map[string]any{
		"type":        "http",
		"server":      server,
		"server_port": port,
	}
	if username != "" {
		out["username"] = username
	}
	if password != "" {
		out["password"] = password
	}
	rawHeaders, skip := exportSingBoxMapField(cfg, "headers", "headers")
	if skip != nil {
		return nil, skip
	}
	if len(rawHeaders) > 0 {
		headers, skip := extractSingBoxHeaders(rawHeaders, "headers")
		if skip != nil {
			return nil, skip
		}
		if len(headers) > 0 {
			out["headers"] = headers
		}
	}

	tlsEnabled := proto == "https" || mapBool(cfg, "tls")
	if !tlsEnabled {
		var stray []string
		for _, k := range []string{"sni", "servername", "skip-cert-verify", "alpn", "client-fingerprint"} {
			if v, ok := cfg[k]; ok && !isZeroExportValue(v) {
				stray = append(stray, k)
			}
		}
		if len(stray) > 0 {
			return nil, skipSingBoxUnsupportedFields(stray)
		}
		return out, nil
	}

	tlsObj, skip := buildSingBoxTLS(cfg, singBoxTLSOpts{
		defaultEnabled: true,
		allowReality:   false,
		allowUTLS:      true,
	})
	if skip != nil {
		return nil, skip
	}
	out["tls"] = tlsObj
	return out, nil
}

func encodeSingBoxAnyTLS(cfg map[string]any) (map[string]any, *exportSkipReason) {
	allowed := map[string]bool{
		"name": true, "type": true, "server": true, "port": true, "udp": true,
		"password": true, "sni": true, "servername": true,
		"skip-cert-verify": true, "alpn": true, "client-fingerprint": true,
		"idle-session-check-interval": true, "idle-session-timeout": true, "min-idle-session": true,
	}
	if extra := checkAllowedKeysWithTransport(cfg, allowed); len(extra) > 0 {
		return nil, skipSingBoxUnsupportedFields(extra)
	}
	server, port, skip := exportServerPort(cfg)
	if skip != nil {
		return nil, skip
	}
	password := mapString(cfg, "password")
	if password == "" {
		return nil, skipInvalidConfig("AnyTLS 缺少密码", "AnyTLS node missing password")
	}
	if isExplicitFalse(cfg, "udp") {
		return nil, skipSingBoxUnsupportedFields([]string{"udp:false"})
	}

	out := map[string]any{
		"type":        "anytls",
		"server":      server,
		"server_port": port,
		"password":    password,
	}
	for _, pair := range [][2]string{
		{"idle-session-check-interval", "idle_session_check_interval"},
		{"idle-session-timeout", "idle_session_timeout"},
	} {
		if raw, exists := cfg[pair[0]]; exists && !isZeroExportValue(raw) {
			dur, ok := formatSingBoxSecondsDuration(raw)
			if !ok {
				return nil, skipSingBoxUnsupportedFields([]string{pair[0]})
			}
			out[pair[1]] = dur
		}
	}
	if raw, exists := cfg["min-idle-session"]; exists && !isZeroExportValue(raw) {
		n := exportInt(cfg, "min-idle-session")
		if n <= 0 {
			return nil, skipSingBoxUnsupportedFields([]string{"min-idle-session"})
		}
		out["min_idle_session"] = n
	}

	tlsObj, skip := buildSingBoxTLS(cfg, singBoxTLSOpts{
		defaultEnabled: true,
		allowReality:   false,
		allowUTLS:      true,
	})
	if skip != nil {
		return nil, skip
	}
	out["tls"] = tlsObj
	return out, nil
}

type singBoxTLSOpts struct {
	defaultEnabled  bool
	allowReality    bool
	allowUTLS       bool
	allowDisableSNI bool
}

func buildSingBoxTLS(cfg map[string]any, opts singBoxTLSOpts) (map[string]any, *exportSkipReason) {
	reality, skip := exportSingBoxMapField(cfg, "reality-opts", "reality-opts")
	if skip != nil {
		return nil, skip
	}
	hasReality := len(reality) > 0
	if hasReality && !opts.allowReality {
		return nil, skipSingBoxUnsupportedFields([]string{"reality-opts"})
	}

	enabled := opts.defaultEnabled || mapBool(cfg, "tls") || hasReality
	if !enabled {
		return nil, nil
	}

	tlsObj := map[string]any{
		"enabled": true,
	}
	if sni := strings.TrimSpace(firstNonEmpty(mapString(cfg, "servername"), mapString(cfg, "sni"))); sni != "" {
		tlsObj["server_name"] = sni
	}
	if mapBool(cfg, "skip-cert-verify") {
		tlsObj["insecure"] = true
	}
	if opts.allowDisableSNI && mapBool(cfg, "disable-sni") {
		tlsObj["disable_sni"] = true
	}
	if alpn, ok := exportStringSlice(cfg, "alpn"); !ok {
		return nil, skipSingBoxUnsupportedFields([]string{"alpn"})
	} else if len(alpn) > 0 {
		tlsObj["alpn"] = alpn
	}
	fp := strings.TrimSpace(mapString(cfg, "client-fingerprint"))
	if fp != "" {
		if !opts.allowUTLS {
			return nil, skipSingBoxUnsupportedFields([]string{"client-fingerprint"})
		}
		tlsObj["utls"] = map[string]any{
			"enabled":     true,
			"fingerprint": fp,
		}
	}
	if hasReality {
		if extra := checkAllowedKeys(reality, map[string]bool{"public-key": true, "short-id": true}); len(extra) > 0 {
			return nil, skipSingBoxUnsupportedFields(prefixKeys("reality-opts.", extra))
		}
		pbk := strings.TrimSpace(mapString(reality, "public-key"))
		if pbk == "" {
			return nil, skipInvalidConfig("Reality 缺少 public-key", "Reality config missing public-key")
		}
		if fp == "" {
			return nil, skipInvalidConfig("Reality 缺少 client-fingerprint（sing-box 要求启用 uTLS）", "Reality config missing client-fingerprint (sing-box requires uTLS)")
		}
		realityObj := map[string]any{
			"enabled":    true,
			"public_key": pbk,
		}
		if sid := strings.TrimSpace(mapString(reality, "short-id")); sid != "" {
			realityObj["short_id"] = sid
		}
		tlsObj["reality"] = realityObj
	}
	return tlsObj, nil
}

func buildSingBoxTransport(cfg map[string]any) (map[string]any, *exportSkipReason) {
	netType := strings.ToLower(strings.TrimSpace(mapString(cfg, "network")))
	if netType == "" {
		netType = "tcp"
	}
	if skip := validateSingBoxTransportPresence(cfg, netType); skip != nil {
		return nil, skip
	}

	switch netType {
	case "tcp":
		return nil, nil
	case "ws":
		return buildSingBoxWSTransport(cfg)
	case "httpupgrade":
		return buildSingBoxHTTPUpgradeTransport(cfg)
	case "grpc":
		return buildSingBoxGRPCTransport(cfg)
	case "h2":
		return buildSingBoxH2Transport(cfg)
	case "http":
		return buildSingBoxHTTPTransport(cfg)
	default:
		return nil, skipSingBoxUnsupportedFields([]string{"network:" + netType})
	}
}

func validateSingBoxTransportPresence(cfg map[string]any, netType string) *exportSkipReason {
	optsByNet := map[string]string{
		"ws":          "ws-opts",
		"grpc":        "grpc-opts",
		"h2":          "h2-opts",
		"http":        "http-opts",
		"httpupgrade": "httpupgrade-opts",
		"xhttp":       "xhttp-opts",
	}
	var extra []string
	for n, key := range optsByNet {
		if n == netType {
			continue
		}
		// Allow ws-opts when network is explicitly httpupgrade (only if httpupgrade-opts is absent).
		if netType == "httpupgrade" && key == "ws-opts" {
			if huOpts, ok := cfg["httpupgrade-opts"]; !ok || isZeroExportValue(huOpts) {
				continue
			}
		}
		if v, ok := cfg[key]; ok && !isZeroExportValue(v) {
			extra = append(extra, key)
		}
	}
	if len(extra) > 0 {
		return skipSingBoxUnsupportedFields(extra)
	}
	return nil
}

func buildSingBoxWSTransport(cfg map[string]any) (map[string]any, *exportSkipReason) {
	opts, skip := exportSingBoxMapField(cfg, "ws-opts", "ws-opts")
	if skip != nil {
		return nil, skip
	}
	if len(opts) == 0 {
		return map[string]any{"type": "ws"}, nil
	}
	if mapBool(opts, "v2ray-http-upgrade") {
		return buildSingBoxHTTPUpgradeFromOpts(opts, "ws-opts")
	}

	allowed := map[string]bool{
		"path": true, "headers": true,
		"max-early-data": true, "early-data-header-name": true,
		"v2ray-http-upgrade": true,
	}
	if extra := checkAllowedKeys(opts, allowed); len(extra) > 0 {
		return nil, skipSingBoxUnsupportedFields(prefixKeys("ws-opts.", extra))
	}

	tr := map[string]any{
		"type": "ws",
	}
	if path := strings.TrimSpace(mapString(opts, "path")); path != "" {
		tr["path"] = path
	}
	if rawHeaders, skip := exportSingBoxMapField(opts, "headers", "ws-opts.headers"); skip != nil {
		return nil, skip
	} else if len(rawHeaders) > 0 {
		headers, skip := extractSingBoxHeaders(rawHeaders, "ws-opts.headers")
		if skip != nil {
			return nil, skip
		}
		if len(headers) > 0 {
			tr["headers"] = headers
		}
	}
	if rawED, exists := opts["max-early-data"]; exists && !isZeroExportValue(rawED) {
		ed := exportInt(opts, "max-early-data")
		if ed <= 0 {
			return nil, skipSingBoxUnsupportedFields([]string{"ws-opts.max-early-data"})
		}
		tr["max_early_data"] = ed
	}
	if edHeader := strings.TrimSpace(mapString(opts, "early-data-header-name")); edHeader != "" {
		tr["early_data_header_name"] = edHeader
	}
	return tr, nil
}

func buildSingBoxHTTPUpgradeTransport(cfg map[string]any) (map[string]any, *exportSkipReason) {
	huOpts, skip := exportSingBoxMapField(cfg, "httpupgrade-opts", "httpupgrade-opts")
	if skip != nil {
		return nil, skip
	}
	if len(huOpts) > 0 {
		return buildSingBoxHTTPUpgradeFromOpts(huOpts, "httpupgrade-opts")
	}
	wsOpts, skip := exportSingBoxMapField(cfg, "ws-opts", "ws-opts")
	if skip != nil {
		return nil, skip
	}
	if len(wsOpts) > 0 {
		return buildSingBoxHTTPUpgradeFromOpts(wsOpts, "ws-opts")
	}
	return map[string]any{"type": "httpupgrade"}, nil
}

func buildSingBoxHTTPUpgradeFromOpts(opts map[string]any, keyPrefix string) (map[string]any, *exportSkipReason) {
	allowed := map[string]bool{
		"path": true, "host": true, "headers": true, "v2ray-http-upgrade": true,
	}
	if extra := checkAllowedKeys(opts, allowed); len(extra) > 0 {
		return nil, skipSingBoxUnsupportedFields(prefixKeys(keyPrefix+".", extra))
	}

	tr := map[string]any{
		"type": "httpupgrade",
	}
	host := strings.TrimSpace(mapString(opts, "host"))
	rawHeaders, skip := exportSingBoxMapField(opts, "headers", keyPrefix+".headers")
	if skip != nil {
		return nil, skip
	}
	if len(rawHeaders) > 0 {
		headers := make(map[string]any)
		for k, v := range rawHeaders {
			if isZeroExportValue(v) {
				continue
			}
			vals, ok := exportStringSlice(rawHeaders, k)
			if !ok {
				return nil, skipSingBoxUnsupportedFields([]string{keyPrefix + ".headers." + k})
			}
			if len(vals) == 0 {
				continue
			}
			if strings.EqualFold(k, "host") {
				if len(vals) != 1 {
					return nil, skipSingBoxUnsupportedFields([]string{keyPrefix + ".headers." + k})
				}
				if host != "" && !strings.EqualFold(host, vals[0]) {
					return nil, skipSingBoxUnsupportedFields([]string{keyPrefix + ".headers." + k})
				}
				host = vals[0]
				continue
			}
			if len(vals) == 1 {
				headers[k] = vals[0]
			} else {
				headers[k] = vals
			}
		}
		if len(headers) > 0 {
			tr["headers"] = headers
		}
	}
	if host != "" {
		tr["host"] = host
	}
	if path := strings.TrimSpace(mapString(opts, "path")); path != "" {
		tr["path"] = path
	}
	return tr, nil
}

func buildSingBoxGRPCTransport(cfg map[string]any) (map[string]any, *exportSkipReason) {
	opts, skip := exportSingBoxMapField(cfg, "grpc-opts", "grpc-opts")
	if skip != nil {
		return nil, skip
	}
	if len(opts) == 0 {
		return map[string]any{"type": "grpc"}, nil
	}
	if extra := checkAllowedKeys(opts, map[string]bool{"grpc-service-name": true}); len(extra) > 0 {
		return nil, skipSingBoxUnsupportedFields(prefixKeys("grpc-opts.", extra))
	}
	tr := map[string]any{
		"type": "grpc",
	}
	if svc := strings.TrimSpace(mapString(opts, "grpc-service-name")); svc != "" {
		tr["service_name"] = svc
	}
	return tr, nil
}

func buildSingBoxH2Transport(cfg map[string]any) (map[string]any, *exportSkipReason) {
	opts, skip := exportSingBoxMapField(cfg, "h2-opts", "h2-opts")
	if skip != nil {
		return nil, skip
	}
	if len(opts) == 0 {
		return map[string]any{"type": "http"}, nil
	}
	if extra := checkAllowedKeys(opts, map[string]bool{"path": true, "host": true}); len(extra) > 0 {
		return nil, skipSingBoxUnsupportedFields(prefixKeys("h2-opts.", extra))
	}
	hosts, ok := exportStringSlice(opts, "host")
	if !ok {
		return nil, skipSingBoxUnsupportedFields([]string{"h2-opts.host"})
	}
	tr := map[string]any{
		"type": "http",
	}
	if len(hosts) > 0 {
		tr["host"] = hosts
	}
	if path := strings.TrimSpace(mapString(opts, "path")); path != "" {
		tr["path"] = path
	}
	return tr, nil
}

func buildSingBoxHTTPTransport(cfg map[string]any) (map[string]any, *exportSkipReason) {
	opts, skip := exportSingBoxMapField(cfg, "http-opts", "http-opts")
	if skip != nil {
		return nil, skip
	}
	if len(opts) == 0 {
		return map[string]any{"type": "http"}, nil
	}
	if extra := checkAllowedKeys(opts, map[string]bool{"method": true, "path": true, "headers": true}); len(extra) > 0 {
		return nil, skipSingBoxUnsupportedFields(prefixKeys("http-opts.", extra))
	}
	paths, ok := exportStringSlice(opts, "path")
	if !ok || len(paths) > 1 {
		return nil, skipSingBoxUnsupportedFields([]string{"http-opts.path"})
	}

	tr := map[string]any{
		"type": "http",
	}
	if method := strings.TrimSpace(mapString(opts, "method")); method != "" {
		tr["method"] = method
	}
	if len(paths) == 1 && paths[0] != "" {
		tr["path"] = paths[0]
	}
	rawHeaders, skip := exportSingBoxMapField(opts, "headers", "http-opts.headers")
	if skip != nil {
		return nil, skip
	}
	if len(rawHeaders) > 0 {
		var hosts []string
		headers := make(map[string]any)
		for k, v := range rawHeaders {
			if isZeroExportValue(v) {
				continue
			}
			vals, ok := exportStringSlice(rawHeaders, k)
			if !ok {
				return nil, skipSingBoxUnsupportedFields([]string{"http-opts.headers." + k})
			}
			if len(vals) == 0 {
				continue
			}
			if strings.EqualFold(k, "host") {
				hosts = append(hosts, vals...)
				continue
			}
			if len(vals) == 1 {
				headers[k] = vals[0]
			} else {
				headers[k] = vals
			}
		}
		if len(hosts) > 0 {
			tr["host"] = hosts
		}
		if len(headers) > 0 {
			tr["headers"] = headers
		}
	}
	return tr, nil
}

func exportSingBoxMapField(m map[string]any, key, fullKey string) (map[string]any, *exportSkipReason) {
	raw, exists := m[key]
	if !exists || isZeroExportValue(raw) {
		return nil, nil
	}
	sub, ok := raw.(map[string]any)
	if !ok {
		return nil, skipSingBoxUnsupportedFields([]string{fullKey})
	}
	return sub, nil
}

func extractSingBoxHeaders(raw map[string]any, keyPrefix string) (map[string]any, *exportSkipReason) {
	headers := make(map[string]any)
	for k, v := range raw {
		if isZeroExportValue(v) {
			continue
		}
		vals, ok := exportStringSlice(raw, k)
		if !ok {
			return nil, skipSingBoxUnsupportedFields([]string{keyPrefix + "." + k})
		}
		if len(vals) == 0 {
			continue
		}
		if len(vals) == 1 {
			headers[k] = vals[0]
		} else {
			headers[k] = vals
		}
	}
	if len(headers) == 0 {
		return nil, nil
	}
	return headers, nil
}

func isExplicitFalse(cfg map[string]any, key string) bool {
	v, exists := cfg[key]
	if !exists || v == nil {
		return false
	}
	switch val := v.(type) {
	case bool:
		return !val
	case string:
		switch strings.ToLower(strings.TrimSpace(val)) {
		case "false", "0", "no", "off":
			return true
		}
	}
	return false
}

func normalizeSingBoxPacketEncoding(cfg map[string]any) (string, *exportSkipReason) {
	raw, exists := cfg["packet-encoding"]
	if !exists || isZeroExportValue(raw) {
		return "", nil
	}
	pe, ok := raw.(string)
	if !ok {
		return "", skipSingBoxUnsupportedFields([]string{"packet-encoding"})
	}
	switch strings.ToLower(strings.TrimSpace(pe)) {
	case "":
		return "", nil
	case "packet", "packetaddr":
		return "packetaddr", nil
	case "xudp":
		return "xudp", nil
	default:
		return "", skipSingBoxUnsupportedFields([]string{"packet-encoding"})
	}
}

func isASCIIUint(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func parseSingBoxBandwidthMbps(v any) (int, bool) {
	switch val := v.(type) {
	case int:
		return val, val >= 0
	case int64:
		if val < 0 || uint64(val) > uint64(math.MaxInt) {
			return 0, false
		}
		return int(val), true
	case float64:
		if math.IsNaN(val) || math.IsInf(val, 0) || val < 0 || math.Trunc(val) != val || val > float64(math.MaxInt) {
			return 0, false
		}
		return int(val), true
	case json.Number:
		n, err := val.Int64()
		if err != nil || n < 0 || uint64(n) > uint64(math.MaxInt) {
			return 0, false
		}
		return int(n), true
	case string:
		s := strings.TrimSpace(val)
		if s == "" {
			return 0, true
		}
		// Bare integer without unit defaults to Mbps in Mihomo.
		if isASCIIUint(s) {
			n, err := strconv.ParseUint(s, 10, 64)
			if err != nil || n > uint64(math.MaxInt) {
				return 0, false
			}
			return int(n), true
		}

		// Distinguish uppercase "Bps" (Bytes/s = 8 bits/s) from lowercase "bps"
		// (bits/s) before any prefix normalization, matching Mihomo's StringToBps.
		var bitsFactor uint64
		var rest string
		var isBytes bool
		switch {
		case strings.HasSuffix(s, "Bps"):
			bitsFactor = 8
			isBytes = true
			rest = s[:len(s)-3]
		case strings.HasSuffix(s, "bps"):
			bitsFactor = 1
			rest = s[:len(s)-3]
		default:
			return 0, false
		}

		var mul, div uint64 = bitsFactor, 1_000_000
		if len(rest) > 0 {
			prefix := rest[len(rest)-1]
			if !isBytes && prefix >= 'a' && prefix <= 'z' {
				prefix -= 'a' - 'A'
			}
			switch prefix {
			case 'T':
				mul, div = bitsFactor*1_000_000, 1
				rest = rest[:len(rest)-1]
			case 'G':
				mul, div = bitsFactor*1_000, 1
				rest = rest[:len(rest)-1]
			case 'M':
				mul, div = bitsFactor, 1
				rest = rest[:len(rest)-1]
			case 'K':
				mul, div = bitsFactor, 1_000
				rest = rest[:len(rest)-1]
			}
		}

		numStr := strings.TrimSpace(rest)
		if !isASCIIUint(numStr) {
			return 0, false
		}
		num, err := strconv.ParseUint(numStr, 10, 64)
		if err != nil {
			return 0, false
		}
		if num == 0 {
			return 0, true
		}
		if num > math.MaxUint64/mul {
			return 0, false
		}
		total := num * mul
		if total%div != 0 {
			return 0, false
		}
		mbps := total / div
		if mbps > uint64(math.MaxInt) {
			return 0, false
		}
		return int(mbps), true
	default:
		return 0, false
	}
}

func formatSingBoxSecondsDuration(v any) (string, bool) {
	switch val := v.(type) {
	case int:
		if val < 0 {
			return "", false
		}
		return fmt.Sprintf("%ds", val), true
	case int64:
		if val < 0 {
			return "", false
		}
		return fmt.Sprintf("%ds", val), true
	case float64:
		if math.IsNaN(val) || math.IsInf(val, 0) || val < 0 || math.Trunc(val) != val {
			return "", false
		}
		return fmt.Sprintf("%ds", int64(val)), true
	case json.Number:
		n, err := val.Int64()
		if err != nil || n < 0 {
			return "", false
		}
		return fmt.Sprintf("%ds", n), true
	case string:
		s := strings.TrimSpace(val)
		if s == "" {
			return "", false
		}
		if n, err := strconv.Atoi(s); err == nil {
			if n < 0 {
				return "", false
			}
			return fmt.Sprintf("%ds", n), true
		}
		if d, err := time.ParseDuration(s); err == nil && d >= 0 {
			return s, true
		}
		return "", false
	default:
		return "", false
	}
}
