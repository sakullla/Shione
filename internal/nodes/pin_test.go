package nodes

import (
	"reflect"
	"testing"
)

func TestPinServerKeepsTLSAndHostIdentity(t *testing.T) {
	cases := []struct {
		name  string
		in    map[string]any
		check func(t *testing.T, out map[string]any)
	}{
		{"trojan sni", map[string]any{"name": "t", "type": "trojan", "server": "node.example.com", "port": 443, "password": "x"},
			func(t *testing.T, out map[string]any) {
				if out["sni"] != "node.example.com" {
					t.Fatalf("sni = %v", out["sni"])
				}
			}},
		{"explicit sni kept", map[string]any{"name": "h", "type": "hysteria2", "server": "node.example.com", "port": 443, "password": "x", "sni": "real.example.com"},
			func(t *testing.T, out map[string]any) {
				if out["sni"] != "real.example.com" {
					t.Fatalf("sni = %v", out["sni"])
				}
			}},
		{"anytls sni", map[string]any{"name": "a", "type": "anytls", "server": "node.example.com", "port": 443, "password": "x"},
			func(t *testing.T, out map[string]any) {
				if out["sni"] != "node.example.com" {
					t.Fatalf("sni = %v", out["sni"])
				}
			}},
		{"vmess ws servername and host", map[string]any{"name": "v", "type": "vmess", "server": "node.example.com", "port": 443, "uuid": "11111111-1111-1111-1111-111111111111",
			"alterId": 0, "cipher": "auto", "tls": true, "network": "ws", "ws-opts": map[string]any{"path": "/ws"}},
			func(t *testing.T, out map[string]any) {
				if out["servername"] != "node.example.com" {
					t.Fatalf("servername = %v", out["servername"])
				}
				ws := out["ws-opts"].(map[string]any)
				if ws["path"] != "/ws" || ws["headers"].(map[string]any)["Host"] != "node.example.com" {
					t.Fatalf("ws-opts = %v", ws)
				}
			}},
		{"vless ws explicit host kept", map[string]any{"name": "l", "type": "vless", "server": "node.example.com", "port": 443, "uuid": "22222222-2222-2222-2222-222222222222",
			"tls": true, "servername": "sni.example.com", "network": "ws", "ws-opts": map[string]any{"headers": map[string]any{"host": "cdn.example.com"}}},
			func(t *testing.T, out map[string]any) {
				if out["servername"] != "sni.example.com" {
					t.Fatalf("servername = %v", out["servername"])
				}
				h := out["ws-opts"].(map[string]any)["headers"].(map[string]any)
				if len(h) != 1 || h["host"] != "cdn.example.com" {
					t.Fatalf("headers = %v", h)
				}
			}},
		{"vmess http obfs host", map[string]any{"name": "v", "type": "vmess", "server": "node.example.com", "port": 80, "uuid": "11111111-1111-1111-1111-111111111111",
			"alterId": 0, "cipher": "auto", "network": "http", "http-opts": map[string]any{"path": []any{"/"}}},
			func(t *testing.T, out map[string]any) {
				h := out["http-opts"].(map[string]any)["headers"].(map[string]any)
				if !reflect.DeepEqual(h["Host"], []any{"node.example.com"}) {
					t.Fatalf("http-opts headers = %v", h)
				}
			}},
		{"shadowsocks no sni", map[string]any{"name": "s", "type": "ss", "server": "node.example.com", "port": 8388, "cipher": "aes-128-gcm", "password": "x"},
			func(t *testing.T, out map[string]any) {
				if _, ok := out["sni"]; ok {
					t.Fatal("ss must not get an sni field")
				}
			}},
	}
	kernel := NewKernel()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := CloneConfig(tc.in)
			out := PinServer(tc.in, "198.51.100.7", "node.example.com")
			if out["server"] != "198.51.100.7" {
				t.Fatalf("server = %v", out["server"])
			}
			if !reflect.DeepEqual(tc.in, before) {
				t.Fatal("PinServer mutated its input")
			}
			tc.check(t, out)
			// The pinned configuration still builds a real outbound.
			if err := kernel.Validate(out); err != nil {
				t.Fatalf("kernel rejected pinned config: %v", err)
			}
		})
	}
}

func TestPinServerNoopCases(t *testing.T) {
	in := map[string]any{"type": "trojan", "server": "192.0.2.1", "port": 443}
	if out := PinServer(in, "192.0.2.1", "192.0.2.1"); !reflect.DeepEqual(out, in) {
		t.Fatalf("same address changed config: %v", out)
	}
	// A hosts mapping onto an IP-literal original adds no name.
	if out := PinServer(map[string]any{"type": "trojan", "server": "192.0.2.1"}, "192.0.2.2", "192.0.2.1"); out["sni"] != nil {
		t.Fatalf("IP original must not set sni: %v", out)
	}
	if !PinLosesTLSName(map[string]any{"type": "socks5", "tls": true}) {
		t.Fatal("verified socks5 TLS cannot be pinned")
	}
	if PinLosesTLSName(map[string]any{"type": "socks5", "tls": true, "skip-cert-verify": true}) || PinLosesTLSName(map[string]any{"type": "trojan"}) {
		t.Fatal("only verified socks5 TLS loses its name")
	}
}
