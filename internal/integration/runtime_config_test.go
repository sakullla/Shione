package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOutOfBoxSetupAndLiveHotReload(t *testing.T) {
	ctx := context.Background()
	cfg := DefaultConfig()
	cfg.DataDir = t.TempDir()
	cfg.Control.Listen = "127.0.0.1:0"

	app, err := Start(ctx, cfg)
	if err != nil {
		t.Fatalf("zero-config start failed: %v", err)
	}
	defer app.Close()

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	csrf := ""

	doJSON := func(method, path string, payload any) (int, []byte) {
		t.Helper()
		var body io.Reader
		if payload != nil {
			b, _ := json.Marshal(payload)
			body = bytes.NewReader(b)
		}
		req, err := http.NewRequest(method, app.ControlURL()+path, body)
		if err != nil {
			t.Fatal(err)
		}
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if csrf != "" && method != http.MethodGet {
			req.Header.Set("X-CSRF-Token", csrf)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, b
	}

	// 1. Setup status reports needs_setup=true with default 7-day retention & presets.
	code, body := doJSON(http.MethodGet, "/v1/setup/status", nil)
	if code != 200 || !strings.Contains(string(body), `"needs_setup":true`) || !strings.Contains(string(body), `"retention_days":7`) {
		t.Fatalf("setup status: %d %s", code, body)
	}

	// 2. Complete first-run setup via Web API (creates admin, applies basic preset, sets 7 days).
	code, body = doJSON(http.MethodPost, "/v1/setup/complete", map[string]any{
		"username":       "admin",
		"name":           "Admin",
		"password":       "initial-secret-123",
		"preset_ids":     []string{"basic"},
		"retention_days": 7,
	})
	if code != 200 {
		t.Fatalf("setup complete: %d %s", code, body)
	}
	var setupResp struct {
		CSRF string `json:"csrf_token"`
	}
	if err := json.Unmarshal(body, &setupResp); err != nil || setupResp.CSRF == "" {
		t.Fatalf("missing csrf after setup: %s", body)
	}
	csrf = setupResp.CSRF

	// 3. Second setup attempt is locked out.
	code, _ = doJSON(http.MethodPost, "/v1/setup/complete", map[string]any{
		"username": "attacker",
		"password": "attacker-password-1",
	})
	if code != 409 {
		t.Fatalf("expected 409 on locked setup, got %d", code)
	}

	// 4. Hot-update targets -> preview immediately sees latency.tcp enabled!
	pingSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer pingSrv.Close()
	code, body = doJSON(http.MethodPut, "/v1/admin/settings/targets", map[string]any{
		"targets": []map[string]any{
			{"purpose": "latency", "url": pingSrv.URL + "/ping"},
		},
	})
	if code != 200 {
		t.Fatalf("save targets: %d %s", code, body)
	}
	code, body = doJSON(http.MethodPost, "/v1/preview", map[string]any{
		"input":    map[string]any{"kind": "native_yaml", "value": "proxies:\n  - {name: n1, type: socks5, server: 127.0.0.1, port: 1}\n"},
		"items":    []string{"latency.tcp"},
		"backends": []string{"local-1"},
	})
	if code != 200 || !strings.Contains(string(body), `"selected":["latency.tcp"]`) {
		t.Fatalf("preview did not reflect hot-reloaded target: %d %s", code, body)
	}

	// 5. Hot-update Sub-Store + connectivity test against local mock.
	subSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer subSrv.Close()
	code, body = doJSON(http.MethodPost, "/v1/admin/settings/substore/test", map[string]any{
		"base_url": subSrv.URL,
	})
	if code != 200 || !strings.Contains(string(body), `"ok":true`) {
		t.Fatalf("substore test failed: %d %s", code, body)
	}
	code, body = doJSON(http.MethodPut, "/v1/admin/settings/substore", map[string]any{
		"base_url":        subSrv.URL,
		"target":          "ClashMeta",
		"convert_content": true,
		"timeout_seconds": 15,
	})
	if code != 200 {
		t.Fatalf("save substore: %d %s", code, body)
	}

	// 6. Hot-enable and hot-disable Compat WSS server live.
	code, body = doJSON(http.MethodPut, "/v1/admin/settings/compat", map[string]any{
		"enabled": true,
		"listen":  "127.0.0.1:0",
		"path":    "/ws",
		"token":   "hot-compat-secret",
	})
	if code != 200 || !strings.Contains(string(body), `"has_token":true`) {
		t.Fatalf("enable compat failed: %d %s", code, body)
	}
	if app.CompatURL() == "" {
		t.Fatal("expected compat listener running after hot-reload")
	}
	code, body = doJSON(http.MethodPut, "/v1/admin/settings/compat", map[string]any{
		"enabled": false,
		"listen":  "127.0.0.1:0",
		"path":    "/ws",
	})
	if code != 200 {
		t.Fatalf("disable compat failed: %d %s", code, body)
	}
	if app.CompatURL() != "" {
		t.Fatal("expected compat listener stopped after disable")
	}

	// 7. Admin settings returns sanitized secrets (no raw token!).
	code, body = doJSON(http.MethodGet, "/v1/admin/settings", nil)
	if code != 200 || strings.Contains(string(body), "hot-compat-secret") {
		t.Fatalf("settings leaked secret or failed: %d %s", code, body)
	}

	// 8. System info returns retention & readiness metadata.
	code, body = doJSON(http.MethodGet, "/v1/system/info", nil)
	if code != 200 || !strings.Contains(string(body), `"retention_days":7`) || !strings.Contains(string(body), `"has_targets":true`) {
		t.Fatalf("system info unexpected: %d %s", code, body)
	}
}
