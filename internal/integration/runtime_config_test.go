package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/tideecho/tideecho/internal/compat"
	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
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

type fakeKoipyCompatExecutor struct{}

func (fakeKoipyCompatExecutor) RunNode(_ context.Context, task compat.TaskNode) compat.NodeResult {
	var measurements []model.Measurement
	for _, itemID := range task.Selection.Selected {
		measurements = append(measurements, model.Measurement{
			NodeID:   task.Node.InstanceID,
			ItemID:   itemID,
			Status:   model.StatusSuccess,
			HasValue: true,
			Value:    37,
		})
	}
	return compat.NodeResult{Measurements: measurements}
}

func TestWebManagedKoipyForwardReverseHotReloadAndRestart(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()

	// Start a mock forward MiaoSpeed server.
	const fwdToken = "fwd-koipy-secret-9999"
	const fwdBuildToken = "fwd-build-secret-8888"
	compatSrv, err := compat.NewServer(compat.Config{
		Token:      fwdToken,
		BuildToken: fwdBuildToken,
		Path:       "/miaospeed",
		Version:    "test",
		BackendID:  "ms-fwd",
		Executor:   fakeKoipyCompatExecutor{},
	})
	if err != nil {
		t.Fatal(err)
	}
	fwdMock := httptest.NewServer(compatSrv.Handler())
	defer fwdMock.Close()
	fwdAddr := strings.TrimPrefix(fwdMock.URL, "http://")

	// Also prepare a static koipy_config file to verify read-only coexistence.
	staticKoipyPath := filepath.Join(tmpDir, "koipy.yaml")
	if err := os.WriteFile(staticKoipyPath, []byte(fmt.Sprintf(`slaveConfig:
  slaves:
    - id: static1
      comment: Static Node
      type: miaospeed
      address: %q
      path: /miaospeed
      token: %q
      buildtoken: %q
      option:
        apiVersion: 1
        pingAddress: https://www.gstatic.com/generate_204
`, fwdAddr, fwdToken, fwdBuildToken)), 0o600); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(tmpDir, "config.yaml")
	dataDir := filepath.Join(tmpDir, "data")
	if err := os.WriteFile(cfgPath, []byte(fmt.Sprintf(`role: control
data_dir: %q
koipy_config: %q
control:
  listen: 127.0.0.1:0
  admins: ["root"]
  api_auth:
    mode: header
`, dataDir, staticKoipyPath)), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}
	app, err := Start(ctx, cfg)
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer app.Close()

	doAdmin := func(baseURL, method, path string, payload any) (int, []byte) {
		t.Helper()
		var body io.Reader
		if payload != nil {
			b, _ := json.Marshal(payload)
			body = bytes.NewReader(b)
		}
		req, err := http.NewRequest(method, baseURL+path, body)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set(control.UserHeader, "root")
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, b
	}

	// 1. Static koipy_config slave is visible with source:"config", masked secrets, and read-only.
	code, body := doAdmin(app.ControlURL(), http.MethodGet, "/v1/admin/backends", nil)
	if code != 200 {
		t.Fatalf("admin backends: %d %s", code, body)
	}
	if strings.Contains(string(body), fwdToken) || strings.Contains(string(body), fwdBuildToken) {
		t.Fatalf("admin backends leaked static secrets: %s", body)
	}
	if !strings.Contains(string(body), `"id":"koipy-static1"`) || !strings.Contains(string(body), `"source":"config"`) {
		t.Fatalf("missing static koipy slave metadata: %s", body)
	}
	code, _ = doAdmin(app.ControlURL(), http.MethodPost, "/v1/admin/backends/koipy", control.KoipySlaveSpec{
		ID: "koipy-static1", Mode: control.KoipyModeForward, Address: fwdAddr, Token: "override",
	})
	if code != http.StatusConflict {
		t.Fatalf("expected 409 editing static koipy slave, got %d", code)
	}

	// 2. Parse a forward Koipy YAML snippet and hot-add it via POST /v1/admin/backends/koipy.
	yamlSnippet := fmt.Sprintf(`id: web-fwd
comment: Web Forward
address: %q
path: /miaospeed
token: %q
buildtoken: %q
option:
  apiVersion: 2
  pingAddress: https://www.gstatic.com/generate_204
`, fwdAddr, fwdToken, fwdBuildToken)
	code, body = doAdmin(app.ControlURL(), http.MethodPost, "/v1/admin/backends/koipy/parse", control.KoipyParseRequest{YAML: yamlSnippet})
	if code != 200 {
		t.Fatalf("parse failed: %d %s", code, body)
	}
	var parsed control.KoipyParseResult
	if err := json.Unmarshal(body, &parsed); err != nil || len(parsed.Slaves) != 1 {
		t.Fatalf("parsed = %+v err=%v", parsed, err)
	}
	code, body = doAdmin(app.ControlURL(), http.MethodPost, "/v1/admin/backends/koipy", parsed.Slaves[0])
	if code != 200 {
		t.Fatalf("save forward koipy failed: %d %s", code, body)
	}
	if strings.Contains(string(body), fwdToken) || strings.Contains(string(body), fwdBuildToken) {
		t.Fatalf("save forward response leaked secret: %s", body)
	}

	// Probe forward Koipy slave immediately (no restart!).
	code, body = doAdmin(app.ControlURL(), http.MethodPost, "/v1/admin/backends/web-fwd/probe", nil)
	if code != 200 || !strings.Contains(string(body), `"state":"online"`) {
		t.Fatalf("probe forward koipy failed: %d %s", code, body)
	}

	// Submit a real task to the hot-added forward Koipy slave and verify measurements!
	taskStatus, err := app.Controller().Submit(ctx, "root", control.SubmitRequest{
		Input: control.InputRequest{
			Kind:  model.InputNativeYAML,
			Value: "proxies:\n  - {name: HK-01, type: socks5, server: 127.0.0.1, port: 1080}\n",
		},
		Items:    []string{engine.ItemTCPPing},
		Backends: []string{"web-fwd"},
	})
	if err != nil {
		t.Fatalf("submit to web-fwd failed: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		st, err := app.Controller().Status(ctx, "root", taskStatus.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		if st.State.Terminal() {
			if st.State != model.TaskCompleted {
				t.Fatalf("web-fwd task ended with state=%s", st.State)
			}
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	res, err := app.Controller().Result(ctx, "root", taskStatus.TaskID)
	if err != nil || len(res.Measurements) != 1 || res.Measurements[0].Status != model.StatusSuccess || res.Measurements[0].Value != 37 {
		t.Fatalf("unexpected web-fwd measurements: %+v err=%v", res.Measurements, err)
	}

	// 3. Hot-add a reverse Koipy slave sharing the main control server port (no extra listener!).
	const revToken = "rev-koipy-secret-5555"
	serversBefore := len(app.servers)
	code, body = doAdmin(app.ControlURL(), http.MethodPost, "/v1/admin/backends/koipy", control.KoipySlaveSpec{
		ID:         "web-rev",
		Name:       "Web Reverse",
		Mode:       control.KoipyModeReverse,
		Path:       "/edge",
		Token:      revToken,
		APIVersion: 3,
		Option: compat.Configs{
			PingAddress: "https://www.gstatic.com/generate_204",
		},
	})
	if code != 200 {
		t.Fatalf("save reverse koipy failed: %d %s", code, body)
	}
	if len(app.servers) != serversBefore {
		t.Fatalf("reverse koipy slave opened an extra listener: before=%d after=%d", serversBefore, len(app.servers))
	}
	var revDetail control.AdminBackendDetail
	if err := json.Unmarshal(body, &revDetail); err != nil || revDetail.Koipy == nil {
		t.Fatalf("unexpected reverse detail: %s", body)
	}
	if revDetail.Koipy.ReversePath != "/v1/compat/reverse/web-rev/edge" || !strings.HasSuffix(revDetail.Koipy.ReverseURL, "/v1/compat/reverse/web-rev/edge") {
		t.Fatalf("unexpected reverse url/path: %+v", revDetail.Koipy)
	}

	// Offline reverse probe fails cleanly.
	code, body = doAdmin(app.ControlURL(), http.MethodPost, "/v1/admin/backends/web-rev/probe", nil)
	if code != 200 || !strings.Contains(string(body), `"state":"offline"`) {
		t.Fatalf("expected offline reverse probe before connect: %d %s", code, body)
	}

	// Connect a mock MiaoSpeed reverse client over the shared main control port!
	wsURL := strings.Replace(app.ControlURL(), "http://", "ws://", 1) + "/v1/compat/reverse/web-rev/edge"
	dialCtx, dialCancel := context.WithTimeout(ctx, 5*time.Second)
	defer dialCancel()
	revConn, _, err := websocket.Dial(dialCtx, wsURL, nil)
	if err != nil {
		t.Fatalf("reverse ws dial %s failed: %v", wsURL, err)
	}
	defer revConn.CloseNow()

	now := time.Now().Unix()
	helloSign := signCompat(revToken, "", fmt.Sprintf("reverse-hello|n1|%d", now))
	if err := wsjson.Write(dialCtx, revConn, map[string]any{
		"Type":      "hello",
		"Protocol":  "msr-v1",
		"Nonce":     "n1",
		"Timestamp": now,
		"Sign":      helloSign,
	}); err != nil {
		t.Fatalf("reverse hello write failed: %v", err)
	}
	var ack struct {
		Type string `json:"Type"`
		Sign string `json:"Sign"`
	}
	if err := wsjson.Read(dialCtx, revConn, &ack); err != nil || ack.Type != "ack" || ack.Sign != signCompat(revToken, "", helloSign) {
		t.Fatalf("reverse ack invalid: %+v err=%v", ack, err)
	}

	// Probe reverse Koipy slave now reports online!
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if app.KoipyReverseConnected("web-rev") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	code, body = doAdmin(app.ControlURL(), http.MethodPost, "/v1/admin/backends/web-rev/probe", nil)
	if code != 200 || !strings.Contains(string(body), `"state":"online"`) {
		t.Fatalf("expected online reverse probe while connected: %d %s", code, body)
	}

	// Serve one task over the live reverse WebSocket session.
	revTaskDone := make(chan error, 1)
	go func() {
		var req compat.Request
		readCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if err := wsjson.Read(readCtx, revConn, &req); err != nil {
			revTaskDone <- err
			return
		}
		slots := make([]compat.EntrySlot, 0, len(req.Nodes))
		for _, n := range req.Nodes {
			slots = append(slots, compat.EntrySlot{
				ProxyInfo: compat.ProxyInfo{Name: n.Name, Type: "socks5"},
				Matrices: []compat.MatrixResponse{
					{Type: compat.MatrixRTTPing, Payload: `{"Value":55}`},
				},
			})
		}
		revTaskDone <- wsjson.Write(readCtx, revConn, compat.Response{
			ID:               req.Basics.ID,
			MiaoSpeedVersion: "test-rev",
			Result:           &compat.TaskResult{Request: req, Results: slots},
		})
	}()

	revTask, err := app.Controller().Submit(ctx, "root", control.SubmitRequest{
		Input: control.InputRequest{
			Kind:  model.InputNativeYAML,
			Value: "proxies:\n  - {name: JP-01, type: socks5, server: 127.0.0.1, port: 1081}\n",
		},
		Items:    []string{engine.ItemTCPPing},
		Backends: []string{"web-rev"},
	})
	if err != nil {
		t.Fatalf("submit to web-rev failed: %v", err)
	}
	if err := <-revTaskDone; err != nil {
		t.Fatalf("reverse client task handler failed: %v", err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		st, err := app.Controller().Status(ctx, "root", revTask.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		if st.State.Terminal() {
			if st.State != model.TaskCompleted {
				t.Fatalf("web-rev task ended with state=%s", st.State)
			}
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	revRes, err := app.Controller().Result(ctx, "root", revTask.TaskID)
	if err != nil || len(revRes.Measurements) != 1 || revRes.Measurements[0].Status != model.StatusSuccess || revRes.Measurements[0].Value != 55 {
		t.Fatalf("unexpected web-rev measurements: %+v err=%v", revRes.Measurements, err)
	}

	// Delete web-rev -> hot-unloads reverse route (404) and removes backend!
	code, body = doAdmin(app.ControlURL(), http.MethodDelete, "/v1/admin/backends/web-rev", nil)
	if code != 200 {
		t.Fatalf("delete web-rev failed: %d %s", code, body)
	}
	resp, err := http.Get(app.ControlURL() + "/v1/compat/reverse/web-rev/edge")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for deleted reverse route, got %d", resp.StatusCode)
	}

	// 4. Restart App on the same DataDir -> web-fwd persists & probes online automatically!
	if err := app.Close(); err != nil {
		t.Fatalf("app close failed: %v", err)
	}
	cfg2, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("reload config failed: %v", err)
	}
	app2, err := Start(ctx, cfg2)
	if err != nil {
		t.Fatalf("restart app failed: %v", err)
	}
	defer app2.Close()

	code, body = doAdmin(app2.ControlURL(), http.MethodPost, "/v1/admin/backends/web-fwd/probe", nil)
	if code != 200 || !strings.Contains(string(body), `"state":"online"`) {
		t.Fatalf("probe persisted web-fwd after restart failed: %d %s", code, body)
	}
	code, body = doAdmin(app2.ControlURL(), http.MethodGet, "/v1/admin/backends", nil)
	if code != 200 || strings.Contains(string(body), fwdToken) || strings.Contains(string(body), fwdBuildToken) || strings.Contains(string(body), revToken) {
		t.Fatalf("post-restart admin backends failed or leaked secrets: %d %s", code, body)
	}
}
