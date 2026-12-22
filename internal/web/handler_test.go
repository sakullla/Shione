package web

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"io/fs"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

func signedInit(token string, id int64, now time.Time, start string) string {
	fields := url.Values{"user": {fmt.Sprintf(`{"id":%d}`, id)}, "auth_date": {strconv.FormatInt(now.Unix(), 10)}, "start_param": {start}}
	secret := hmac.New(sha256.New, []byte("WebAppData"))
	secret.Write([]byte(token))
	hash := hmac.New(sha256.New, secret.Sum(nil))
	fmt.Fprintf(hash, "auth_date=%s\nstart_param=%s\nuser=%s", fields.Get("auth_date"), start, fields.Get("user"))
	fields.Set("hash", hex.EncodeToString(hash.Sum(nil)))
	return fields.Encode()
}

func TestMiniAppProof(t *testing.T) {
	now := time.Unix(1800000000, 0)
	data := signedInit("fixture", 123, now, "launch_abc")
	user, start, err := validateInitData(data, "fixture", now)
	if err != nil || user != "123" || start != "launch_abc" {
		t.Fatalf("valid proof: %q %q %v", user, start, err)
	}
	for _, invalid := range []string{data + "&user=111", strings.Replace(data, "launch_abc", "launch_other", 1), signedInit("fixture", 123, now.Add(-6*time.Minute), ""), signedInit("fixture", 123, now.Add(time.Minute), ""), signedInit("other", 123, now, ""), signedInit("fixture", 0, now, "")} {
		if _, _, e := validateInitData(invalid, "fixture", now); e == nil {
			t.Fatal("accepted invalid launch")
		}
	}
}

func newTestControl(t *testing.T) (*control.Controller, control.Account) {
	t.Helper()
	dir := t.TempDir()
	// DisableGeoAutoUpdate: a long browser run must never start a real
	// geo database download.
	ctrl, err := control.New(control.Config{Path: filepath.Join(dir, "control.db"), AutoDispatch: true, DisableGeoAutoUpdate: true, ExecutorFor: func(b control.Backend) (worker.Executor, error) {
		return worker.NewLocalExecutor(worker.LocalOptions{BackendID: b.ID, Targets: b.Targets, StateDir: filepath.Join(dir, "worker")}), nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ctrl.Close() })
	a, err := ctrl.BootstrapAccount(context.Background(), "test-admin", "workspace-fixture")
	if err != nil {
		t.Fatal(err)
	}
	_, err = ctrl.RegisterBackend(context.Background(), a.ID, control.BackendInput{ID: "local-fixture", Name: "受控执行点", Kind: model.BackendLocal, State: model.BackendOnline, Targets: []engine.Target{{Purpose: engine.PurposeLatency, URL: "http://127.0.0.1:1/check"}}})
	if err != nil {
		t.Fatal(err)
	}
	return ctrl, a
}

func TestPublicPageSessionsAndMiniApp(t *testing.T) {
	ctrl, _ := newTestControl(t)
	h := NewHandler(ctrl, "fixture", control.NewServer(ctrl, nil).Handler())
	s := httptest.NewServer(h)
	defer s.Close()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	do := func(method, path string, data any, extra map[string]string) (int, []byte) {
		t.Helper()
		var body io.Reader
		if data != nil {
			encoded, _ := json.Marshal(data)
			body = bytes.NewReader(encoded)
		}
		req, err := http.NewRequest(method, s.URL+path, body)
		if err != nil {
			t.Fatal(err)
		}
		if data != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		for k, v := range extra {
			req.Header.Set(k, v)
		}
		r, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		return r.StatusCode, b
	}
	code, b := do("GET", "/", nil, nil)
	if code != 200 || len(b) == 0 {
		t.Fatal("/", code)
	}
	if bytes.Contains(b, []byte("telegram.org/js")) {
		t.Fatal("standalone page loads remote SDK")
	}
	assetRe := regexp.MustCompile(`(?:src|href)="(/assets/[^"]+)"`)
	matches := assetRe.FindAllSubmatch(b, -1)
	if len(matches) < 3 {
		t.Fatalf("expected embedded assets in index.html, got %d", len(matches))
	}
	for _, m := range matches {
		p := string(m[1])
		code, ab := do("GET", p, nil, nil)
		if code != 200 || len(ab) == 0 {
			t.Fatalf("GET %s: code=%d len=%d", p, code, len(ab))
		}
	}
	if code, fb := do("GET", "/assets/flags.png", nil, nil); code != 200 || !bytes.HasPrefix(fb, []byte{0x89, 'P', 'N', 'G'}) {
		t.Fatalf("GET /assets/flags.png: code=%d len=%d", code, len(fb))
	}
	code, b = do("GET", "/mini-app", nil, nil)
	if code != 200 || !bytes.Contains(b, []byte("telegram.org/js")) {
		t.Fatal("Mini App bridge missing")
	}
	if code, _ = do("GET", "/v1/auth/me", nil, nil); code != 401 {
		t.Fatal(code)
	}
	if code, _ = do("POST", "/v1/auth/mini-app", map[string]string{"init_data": "invalid"}, nil); code != 401 {
		t.Fatal(code)
	}
	signed := map[string]string{"init_data": signedInit("fixture", 123, time.Now(), "launch_abc")}
	if code, _ = do("POST", "/v1/auth/mini-app", signed, map[string]string{"Origin": "https://other.invalid"}); code != 403 {
		t.Fatal(code)
	}
	code, b = do("POST", "/v1/auth/mini-app", signed, nil)
	var auth map[string]string
	if json.Unmarshal(b, &auth) != nil || code != 200 || auth["start_param"] != "launch_abc" || auth["csrf_token"] == "" {
		t.Fatal(code, string(b))
	}
	code, b = do("GET", "/v1/auth/me", nil, nil)
	if code != 200 || !bytes.Contains(b, []byte(`"source":"telegram"`)) {
		t.Fatal(code, string(b))
	}
	if code, _ = do("POST", "/v1/auth/logout", map[string]string{}, nil); code != 401 {
		t.Fatal(code)
	}
	if code, _ = do("POST", "/v1/auth/logout", map[string]string{}, map[string]string{control.CSRFHeader: auth["csrf_token"]}); code != 200 {
		t.Fatal(code)
	}
}

func TestMiniAppInviteGuestSessionAndRoutes(t *testing.T) {
	ctrl, _ := newTestControl(t)
	apiMux := http.NewServeMux()
	auth := ctrl.HTTPAuthenticator(nil)
	apiMux.HandleFunc("/v1/telegram/invites/{id}", func(w http.ResponseWriter, r *http.Request) {
		actor, ok := auth(r)
		if !ok {
			http.Error(w, `{"code":"unauthorized","error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":     r.PathValue("id"),
			"actor":  actor,
			"method": r.Method,
		})
	})
	apiMux.HandleFunc("GET /v1/telegram/invites/{id}/report.png", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := auth(r); !ok {
			http.Error(w, `{"code":"unauthorized","error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		pageSize, _ := strconv.Atoi(r.URL.Query().Get("page_size"))
		if page > 1 && pageSize <= 0 {
			http.Error(w, `{"code":"invalid_request","error":"页码超出范围"}`, http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	})
	apiMux.HandleFunc("GET /v1/telegram/launch/{id}", func(w http.ResponseWriter, r *http.Request) {
		actor, ok := auth(r)
		if !ok {
			http.Error(w, "请先登录", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"group_id":        "-100999",
			"continuation_id": r.PathValue("id"),
			"draft_id":        "draft_pending_1",
			"actor":           actor,
		})
	})
	apiMux.Handle("/", control.NewServer(ctrl, nil).Handler())

	s := httptest.NewServer(NewHandler(ctrl, "invite-fixture-token", apiMux))
	defer s.Close()

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	do := func(method, path string, data any, extra map[string]string) (int, []byte) {
		t.Helper()
		var body io.Reader
		if data != nil {
			encoded, _ := json.Marshal(data)
			body = bytes.NewReader(encoded)
		}
		req, err := http.NewRequest(method, s.URL+path, body)
		if err != nil {
			t.Fatal(err)
		}
		if data != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		for k, v := range extra {
			req.Header.Set(k, v)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, b
	}

	// Browser ?invite=<id> route serves standalone shell HTML without remote Telegram SDK.
	code, html := do("GET", "/?invite=inv_demo_123", nil, nil)
	if code != http.StatusOK || len(html) == 0 || bytes.Contains(html, []byte("telegram.org/js")) {
		t.Fatalf("GET /?invite=... unexpected: code=%d len=%d", code, len(html))
	}

	// Unauthenticated guest invite API call is rejected with 401.
	if code, _ = do("GET", "/v1/telegram/invites/inv_demo_123", nil, nil); code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated guest invite = %d, want 401", code)
	}

	// Mini App signs in an ungranted Telegram guest with start_param=invite_inv_demo_123.
	signed := map[string]string{
		"init_data": signedInit("invite-fixture-token", 998877, time.Now(), "invite_inv_demo_123"),
	}
	code, body := do("POST", "/v1/auth/mini-app", signed, nil)
	var authResp struct {
		CSRF       string `json:"csrf_token"`
		StartParam string `json:"start_param"`
	}
	if code != http.StatusOK || json.Unmarshal(body, &authResp) != nil || authResp.StartParam != "invite_inv_demo_123" || authResp.CSRF == "" {
		t.Fatalf("mini-app invite auth failed: code=%d body=%s", code, body)
	}

	// /v1/auth/me returns source=telegram and authorized=false (no personal grants).
	code, body = do("GET", "/v1/auth/me", nil, nil)
	if code != http.StatusOK || !bytes.Contains(body, []byte(`"source":"telegram"`)) || !bytes.Contains(body, []byte(`"authorized":false`)) {
		t.Fatalf("guest /v1/auth/me unexpected: code=%d body=%s", code, body)
	}

	// Guest still cannot access personal workspace APIs.
	if code, _ = do("GET", "/v1/backends", nil, nil); code != http.StatusForbidden {
		t.Fatalf("guest /v1/backends = %d, want 403", code)
	}
	if code, _ = do("GET", "/v1/catalog", nil, nil); code != http.StatusForbidden {
		t.Fatalf("guest /v1/catalog = %d, want 403", code)
	}

	// Guest can call /v1/telegram/invites/{id}, and POST requires valid CSRF token.
	code, body = do("GET", "/v1/telegram/invites/inv_demo_123", nil, nil)
	if code != http.StatusOK || !bytes.Contains(body, []byte(`"id":"inv_demo_123"`)) {
		t.Fatalf("guest GET invite failed: code=%d body=%s", code, body)
	}
	if code, _ = do("POST", "/v1/telegram/invites/inv_demo_123", map[string]any{}, nil); code != http.StatusUnauthorized {
		t.Fatalf("guest POST invite without CSRF = %d, want 401", code)
	}
	if code, body = do("POST", "/v1/telegram/invites/inv_demo_123", map[string]any{}, map[string]string{control.CSRFHeader: authResp.CSRF}); code != http.StatusOK || !bytes.Contains(body, []byte(`"method":"POST"`)) {
		t.Fatalf("guest POST invite with CSRF failed: code=%d body=%s", code, body)
	}

	// Paginated report.png requires explicit page_size when requesting page > 1, and returns PNG when supplied.
	if code, _ = do("GET", "/v1/telegram/invites/inv_demo_123/report.png?page=2", nil, nil); code != http.StatusBadRequest {
		t.Fatalf("paginated report.png without page_size = %d, want 400", code)
	}
	if code, body = do("GET", "/v1/telegram/invites/inv_demo_123/report.png?page=2&page_size=25", nil, nil); code != http.StatusOK || !bytes.HasPrefix(body, []byte{0x89, 'P', 'N', 'G'}) {
		t.Fatalf("paginated report.png with page_size=25 failed: code=%d len=%d", code, len(body))
	}

	// Workspace launch handoff route resolves group_id, continuation_id, and draft_id for sponsor confirmation.
	if code, body = do("GET", "/v1/telegram/launch/inv_demo_123", nil, nil); code != http.StatusOK || !bytes.Contains(body, []byte(`"group_id":"-100999"`)) || !bytes.Contains(body, []byte(`"draft_id":"draft_pending_1"`)) {
		t.Fatalf("GET /v1/telegram/launch/inv_demo_123 failed: code=%d body=%s", code, body)
	}
}

func TestMiniAppInviteMidFlightLockAndBackendChange(t *testing.T) {
	ctrl, _ := newTestControl(t)
	auth := ctrl.HTTPAuthenticator(nil)

	// Simulate stateful invite API matching internal/telegram/invite_http.go mid-flight lock & backend drift.
	allowPick := true
	udpEnabled := true
	maxDlThreads := 8
	draftValid := false

	apiMux := http.NewServeMux()
	apiMux.HandleFunc("GET /v1/telegram/invites/{id}", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := auth(r); !ok {
			http.Error(w, `{"code":"unauthorized","error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":         r.PathValue("id"),
			"state":      "claimed",
			"can_submit": true,
			"allow_pick": allowPick,
			"preset":     map[string]any{"kind": "quick", "id": "fast", "name": "Fast", "items": []string{"latency.tcp"}},
			"offered_items": []map[string]any{
				{"id": "latency.tcp", "label": "TCP", "enabled": true},
				{"id": "network.udp", "label": "UDP", "enabled": udpEnabled},
			},
			"speed": map[string]any{
				"default_download_threads": 1,
				"max_download_threads":     maxDlThreads,
			},
		})
	})
	apiMux.HandleFunc("POST /v1/telegram/invites/{id}/preview", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := auth(r); !ok {
			http.Error(w, `{"code":"unauthorized","error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		var req struct {
			PresetKind      string   `json:"preset_kind"`
			PresetID        string   `json:"preset_id"`
			Items           []string `json:"items"`
			DownloadThreads int      `json:"download_threads"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		hasOverride := req.PresetKind != "" || req.PresetID != "" || req.Items != nil || req.DownloadThreads > 0
		if !allowPick && hasOverride {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"code":"invalid_request","error":"发起人已锁定本次测试方案与检测项，不允许修改"}`))
			return
		}
		if req.DownloadThreads > maxDlThreads {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"code":"invalid_request","error":"下载线程数超过上限"}`))
			return
		}
		for _, it := range req.Items {
			if it == "network.udp" && !udpEnabled {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"code":"invalid_request","error":"UDP 当前不可用"}`))
				return
			}
		}
		draftValid = true
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"draft_id": "draft_1",
			"revision": 1,
			"filtered": 1,
		})
	})
	apiMux.HandleFunc("POST /v1/telegram/invites/{id}/submit", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := auth(r); !ok {
			http.Error(w, `{"code":"unauthorized","error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		if !draftValid {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"code":"invalid_request","error":"请先预览有效节点后再提交"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": r.PathValue("id"), "state": "submitted", "task_id": "task_ok"})
	})
	apiMux.Handle("/", control.NewServer(ctrl, nil).Handler())

	s := httptest.NewServer(NewHandler(ctrl, "invite-midflight-token", apiMux))
	defer s.Close()

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	do := func(method, path string, data any, csrf string) (int, []byte) {
		t.Helper()
		var body io.Reader
		if data != nil {
			b, _ := json.Marshal(data)
			body = bytes.NewReader(b)
		}
		req, err := http.NewRequest(method, s.URL+path, body)
		if err != nil {
			t.Fatal(err)
		}
		if data != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if csrf != "" {
			req.Header.Set(control.CSRFHeader, csrf)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		out, _ := io.ReadAll(res.Body)
		return res.StatusCode, out
	}

	code, body := do("POST", "/v1/auth/mini-app", map[string]string{
		"init_data": signedInit("invite-midflight-token", 887766, time.Now(), "invite_inv_mid"),
	}, "")
	var authResp struct {
		CSRF string `json:"csrf_token"`
	}
	if code != http.StatusOK || json.Unmarshal(body, &authResp) != nil || authResp.CSRF == "" {
		t.Fatalf("mini-app auth failed: code=%d body=%s", code, body)
	}

	// 1. Mid-flight backend change disables network.udp and lowers thread cap to 4.
	udpEnabled = false
	maxDlThreads = 4
	if code, _ = do("POST", "/v1/telegram/invites/inv_mid/preview", map[string]any{
		"items":            []string{"latency.tcp", "network.udp"},
		"download_threads": 8,
	}, authResp.CSRF); code != http.StatusBadRequest {
		t.Fatalf("stale override preview = %d, want 400", code)
	}
	// Resync GET reflects updated offered_items & speed; pruned retry succeeds.
	if code, body = do("GET", "/v1/telegram/invites/inv_mid", nil, ""); code != http.StatusOK || !bytes.Contains(body, []byte(`"max_download_threads":4`)) {
		t.Fatalf("resync GET failed: code=%d body=%s", code, body)
	}
	if code, _ = do("POST", "/v1/telegram/invites/inv_mid/preview", map[string]any{
		"items":            []string{"latency.tcp"},
		"download_threads": 4,
	}, authResp.CSRF); code != http.StatusOK {
		t.Fatalf("pruned preview retry = %d, want 200", code)
	}

	// 2. Post-preview mid-flight sponsor lock clears draft; submit returns 400 invalid_request.
	allowPick = false
	draftValid = false
	if code, _ = do("POST", "/v1/telegram/invites/inv_mid/submit", map[string]any{
		"draft_id": "draft_1",
		"revision": 1,
	}, authResp.CSRF); code != http.StatusBadRequest {
		t.Fatalf("stale draft submit after lock = %d, want 400", code)
	}
	// Resync GET flips allow_pick=false; subsequent override-free preview + submit succeed.
	if code, body = do("GET", "/v1/telegram/invites/inv_mid", nil, ""); code != http.StatusOK || !bytes.Contains(body, []byte(`"allow_pick":false`)) {
		t.Fatalf("resync GET after lock failed: code=%d body=%s", code, body)
	}
	if code, _ = do("POST", "/v1/telegram/invites/inv_mid/preview", map[string]any{
		"input": map[string]any{"kind": "auto", "value": "ss://demo"},
	}, authResp.CSRF); code != http.StatusOK {
		t.Fatalf("locked override-free preview = %d, want 200", code)
	}
	if code, body = do("POST", "/v1/telegram/invites/inv_mid/submit", map[string]any{
		"draft_id": "draft_1",
		"revision": 1,
	}, authResp.CSRF); code != http.StatusOK || !bytes.Contains(body, []byte(`"submitted"`)) {
		t.Fatalf("submit after resync = %d body=%s, want 200 submitted", code, body)
	}
}

func TestEmbeddedBundleAndDesignContract(t *testing.T) {
	read := func(name string) string {
		t.Helper()
		b, err := files.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		return string(b)
	}

	html := read("dist/index.html")
	themeBoot := read("dist/assets/theme-boot.js")
	markSVG := read("dist/assets/mark.svg")

	for _, req := range []string{
		`data-mini="{{.Mini}}"`,
		`{{if .Mini}}<script src="https://telegram.org/js/telegram-web-app.js"></script>{{end}}`,
		`<meta name="theme-color" content="#f6f7f9"`,
		`/assets/theme-boot.js`,
		`/assets/favicon.ico`,
		`/assets/touch-icon.png`,
		`<script type="module"`,
		`rel="stylesheet"`,
	} {
		if !strings.Contains(html, req) {
			t.Errorf("dist/index.html missing %q", req)
		}
	}
	for _, bad := range []string{"fonts.googleapis.com", "cdn.jsdelivr.net", "unpkg.com", "cdnjs.cloudflare.com"} {
		if strings.Contains(html, bad) {
			t.Errorf("dist/index.html references external CDN %q", bad)
		}
	}

	for _, req := range []string{"tide-theme", "tide-lang", "__applyTelegramTheme", "#f6f7f9", "#090b0f", "#2563eb", "#38bdf8"} {
		if !strings.Contains(themeBoot, req) {
			t.Errorf("dist/assets/theme-boot.js missing %q", req)
		}
	}
	for _, req := range []string{"linearGradient", "#0ea5e9", "#3b82f6", "#8b5cf6"} {
		if !strings.Contains(markSVG, req) {
			t.Errorf("dist/assets/mark.svg missing %q", req)
		}
	}

	var allCSS, allJS strings.Builder
	entries, err := fs.ReadDir(files, "dist/assets")
	if err != nil {
		t.Fatalf("readdir dist/assets: %v", err)
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasSuffix(name, ".css") {
			allCSS.WriteString(read("dist/assets/" + name))
		} else if strings.HasSuffix(name, ".js") && name != "theme-boot.js" {
			allJS.WriteString(read("dist/assets/" + name))
		}
	}

	css := allCSS.String()
	js := allJS.String()
	if css == "" || js == "" {
		t.Fatalf("missing compiled css (%d) or js (%d) assets in dist/assets", len(css), len(js))
	}
	for _, req := range []string{`data-theme=dark`, "#f6f7f9", "#0f172a", "#2563eb", "#090b0f", "#10131a", "#f4f6fa", "#38bdf8", "tabular-nums"} {
		if !strings.Contains(css, req) {
			t.Errorf("compiled CSS missing token %q", req)
		}
	}
	for _, retired := range []string{"#f1f5fc", "#070b16", "#0e1526", "#f7f8fa", "#0b0c0e", "#0f628b"} {
		if strings.Contains(css, retired) {
			t.Errorf("compiled CSS still contains retired palette token %q", retired)
		}
	}
	for _, req := range []string{
		"/v1/catalog",
		"/v1/preferences",
		"/v1/tasks/batch-delete",
		"/v1/setup/complete",
		"/v1/admin/agent-enrollments",
		"/v1/admin/backends/koipy/parse",
		"/v1/admin/backends/koipy",
		"/v1/admin/probes/test",
		"/v1/telegram/invites/",
		"/v1/telegram/launch/",
		"#invite/",
		"invite_",
		"/report.png",
		"page_size",
		"sponsor_changed",
		"compose.yaml",
		"/export-nodes",
		"mihomo_yaml",
		"share_links",
		"download_threads",
		"upload_threads",
		"offered_items",
		"speed-chart",
		"刷新邀请配置",
		"ocean",
		"paper",
		"潮汐青",
		"暖纸白",
		"1:1 原图",
		"clear_token",
		"clear_build_token",
		"compat_url",
		"群内自动直出图",
		"仅发摘要卡片",
		"确认切换为零存留模式？",
		"确认覆盖导入",
		"default_items",
		"default_backends",
		"backend_selection_mode",
		"测速后端",
		"常用预设",
		"个人默认配置",
		"群默认测试项目",
		"群默认测速后端",
		"全局执行与测速参数",
		"返回测速",
		"平均延迟",
		"通过率",
		"item_not_available",
		"pipeline",
		"DYNAMIC:ALL",
		"speed_files",
		"reverse_targets",
		"compat_reverse",
		"miaospeed",
		"latency_color",
		"speed_color",
		"scale_tiers",
		"group_report_prefs",
		"潮汐标准",
		"经典热力",
		"深海单色",
		"高对比度",
		"延迟单一色谱",
		"速度单一色谱",
		"7 档标准",
		"9 档精细",
		"实时视觉预览",
		"report-visual-preview",
		"启用群独立外观",
		"群报告外观配置",
		"/v1/subscriptions",
		"/v1/schedules",
		"/v1/admin/settings/notifications",
		"singbox_json",
		"node_ids",
		"featured_unlock",
		"#subscriptions",
		"#schedules",
		"订阅库",
		"定时巡检",
		"解锁矩阵",
		"报告洞察",
		"离线二维码",
	} {
		if !strings.Contains(js, req) {
			t.Errorf("compiled JS bundle missing expected feature/endpoint %q", req)
		}
	}
	for _, bad := range []string{"fonts.googleapis.com", "cdn.jsdelivr.net", "unpkg.com", "cdnjs.cloudflare.com"} {
		if strings.Contains(css, bad) || strings.Contains(js, bad) {
			t.Errorf("compiled bundle references external CDN %q", bad)
		}
	}
}

// TestBrandIconsUsePrecisionTide keeps the bitmap icons (favicon, touch icon, mark)
// on the Shione Precision Tide palette of mark.svg (#0a7b9a -> #0284c7 -> #14b8a6),
// not the legacy indigo/violet palette.
func TestBrandIconsUsePrecisionTide(t *testing.T) {
	tideCyan := func(name string, c color.Color) {
		t.Helper()
		r, g, b, a := c.RGBA()
		r, g, b, a = r>>8, g>>8, b>>8, a>>8
		if a < 200 || r > 40 || g < 100 || b < 140 || b <= g || g <= r+60 {
			t.Errorf("%s: pixel rgb(%d,%d,%d) alpha %d is not the Precision Tide brand colour", name, r, g, b, a)
		}
	}
	tideTeal := func(name string, c color.Color) {
		t.Helper()
		r, g, b, a := c.RGBA()
		r, g, b, a = r>>8, g>>8, b>>8, a>>8
		if a < 200 || r > 40 || g < 150 || b < 150 {
			t.Errorf("%s: pixel rgb(%d,%d,%d) alpha %d is not the Precision Tide teal stop", name, r, g, b, a)
		}
	}
	decode := func(name string, raw []byte) image.Image {
		t.Helper()
		img, err := png.Decode(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("decode %s: %v", name, err)
		}
		return img
	}
	read := func(name string) []byte {
		t.Helper()
		raw, err := files.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	touch := decode("touch-icon.png", read("dist/assets/touch-icon.png"))
	if touch.Bounds().Dx() != 180 || touch.Bounds().Dy() != 180 {
		t.Errorf("touch icon is %v, want 180x180", touch.Bounds())
	}
	tideCyan("touch-icon.png top-left", touch.At(12, 12))
	tideTeal("touch-icon.png bottom-right", touch.At(168, 168))
	mark := decode("mark.png", read("dist/assets/mark.png"))
	if mark.Bounds().Dx() != 64 || mark.Bounds().Dy() != 64 {
		t.Errorf("mark icon is %v, want 64x64", mark.Bounds())
	}
	if _, _, _, cornerA := mark.At(0, 0).RGBA(); cornerA>>8 != 0 {
		t.Errorf("mark.png corner alpha = %d, want 0 (rounded square)", cornerA>>8)
	}
	tideCyan("mark.png", mark.At(32, 4))
	// favicon.ico: every entry is a PNG of the same mark.
	ico := read("dist/assets/favicon.ico")
	if len(ico) < 6 || binary.LittleEndian.Uint16(ico[2:]) != 1 {
		t.Fatal("favicon.ico is not an icon file")
	}
	n := int(binary.LittleEndian.Uint16(ico[4:]))
	if n < 3 {
		t.Fatalf("favicon.ico has %d sizes, want >= 3", n)
	}
	for i := 0; i < n; i++ {
		e := ico[6+16*i:]
		size, off := binary.LittleEndian.Uint32(e[8:]), binary.LittleEndian.Uint32(e[12:])
		img := decode(fmt.Sprintf("favicon.ico#%d", i), ico[off:off+size])
		w := img.Bounds().Dx()
		tideCyan(fmt.Sprintf("favicon.ico %dpx", w), img.At(w/2, w/10))
	}
}

func TestWorkspaceInBrowser(t *testing.T) {
	// Optional browser run with the host's installed Playwright and Chromium.
	core := os.Getenv("TIDEECHO_PLAYWRIGHT_CORE")
	if core == "" {
		t.Skip("set TIDEECHO_PLAYWRIGHT_CORE to an installed playwright-core module")
	}
	ctrl, admin := newTestControl(t)
	_, err := ctrl.RegisterBackend(context.Background(), admin.ID, control.BackendInput{
		ID: "z-remote-fixture", Name: "未公布目录的远端", Kind: model.BackendRemote, State: model.BackendOnline, Address: "http://127.0.0.1:1",
	})
	if err != nil {
		t.Fatal(err)
	}
	// The instance keeps the default limit (N = 1): browser.cjs checks the
	// single-choice workbench first, then raises N to 2 through the admin
	// page for the multi-backend flows.
	if got, err := ctrl.LoadTaskSettings(context.Background()); err != nil || got.MaxBackends != 1 {
		t.Fatalf("default max backends: %+v %v", got, err)
	}
	const groupID = "-100321"
	// An offline backend for the "offline" empty state (browser.cjs 7d).
	_, err = ctrl.RegisterBackend(context.Background(), admin.ID, control.BackendInput{
		ID: "z-offline-fixture", Name: "离线执行点", Kind: model.BackendRemote, State: model.BackendOffline, Address: "http://127.0.0.1:1",
	})
	if err != nil {
		t.Fatal(err)
	}
	ctrl.SetGroupMemberVerifier(func(_ context.Context, group, telegramID string) (control.GroupMembership, error) {
		// 321 is a member of every fixture group and an admin of all but
		// the first one.
		if telegramID != "321" {
			return control.GroupMembership{}, nil
		}
		switch group {
		case groupID:
			return control.GroupMembership{Member: true}, nil
		case "-100322", "-100323", "-100324":
			return control.GroupMembership{Member: true, Admin: true}, nil
		}
		return control.GroupMembership{}, nil
	})
	_, err = ctrl.AllocateGroup(context.Background(), admin.ID, control.GroupAllocation{
		ID: groupID, Name: "受控测试群", Enabled: true, Backends: []string{"local-fixture"},
		Limits: control.GroupLimits{Tasks: 2, DownloadBytes: 1024, UploadBytes: 1024},
	})
	if err != nil {
		t.Fatal(err)
	}
	// A group granted a backend that its policy does not enable: the
	// workbench must show the reason instead of a blank page (browser.cjs).
	const idleGroupID = "-100322"
	idle, err := ctrl.AllocateGroup(context.Background(), admin.ID, control.GroupAllocation{
		ID: idleGroupID, Name: "未启用节点的群", Enabled: true, Backends: []string{"local-fixture"},
		Limits: control.GroupLimits{Tasks: 2, DownloadBytes: 1024, UploadBytes: 1024},
	})
	if err != nil {
		t.Fatal(err)
	}
	idlePolicy := idle.Policy
	idlePolicy.Backends = []string{}
	if _, err = ctrl.ConfigureGroup(context.Background(), admin.ID, idleGroupID, idlePolicy); err != nil {
		t.Fatal(err)
	}
	// A group without any allocated backend and one whose only backend is
	// offline: the workbench explains each without a group management entry
	// (browser.cjs 7d).
	for _, g := range []control.GroupAllocation{
		{ID: "-100323", Name: "未分配节点的群", Enabled: true},
		{ID: "-100324", Name: "节点离线的群", Enabled: true, Backends: []string{"z-offline-fixture"}},
	} {
		g.Limits = control.GroupLimits{Tasks: 2, DownloadBytes: 1024, UploadBytes: 1024}
		if _, err = ctrl.AllocateGroup(context.Background(), admin.ID, g); err != nil {
			t.Fatal(err)
		}
	}
	const botToken = "browser-fixture-token"
	var ordinary, byRule, fetchedAsProxy atomic.Int32
	subscription := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("flow") {
		case "ordinary":
			ordinary.Add(1)
		case "rule":
			byRule.Add(1)
		case "proxy":
			fetchedAsProxy.Add(1)
		default:
			http.NotFound(w, r)
			return
		}
		fmt.Fprintln(w, "proxies:\n  - {name: boundary-node, type: socks5, server: 127.0.0.1, port: 1}")
	}))
	defer subscription.Close()
	s := httptest.NewServer(NewHandler(ctrl, botToken, control.NewServer(ctrl, nil).Handler()))
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/browser.cjs", s.URL, core)
	cmd.Env = append(os.Environ(), "TIDEECHO_FIXTURE_TOKEN="+botToken, "TIDEECHO_FIXTURE_SUB="+subscription.URL)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("browser check: %v\n%s", err, out)
	}
	if ordinary.Load() < 1 || byRule.Load() < 1 {
		t.Fatalf("subscription was not fetched by both workflows: regular=%d rule=%d", ordinary.Load(), byRule.Load())
	}
	if fetchedAsProxy.Load() != 0 {
		t.Fatalf("HTTP proxy was fetched as a subscription %d times", fetchedAsProxy.Load())
	}
	t.Log(string(out))
}

func TestInstallScriptIsPublic(t *testing.T) {
	ctrl, _ := newTestControl(t)
	s := httptest.NewServer(NewHandler(ctrl, "", control.NewServer(ctrl, nil).Handler()))
	defer s.Close()
	res, err := http.Get(s.URL + "/install/agent.sh")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "text/x-shellscript; charset=utf-8" {
		t.Fatalf("status %d type %q", res.StatusCode, res.Header.Get("Content-Type"))
	}
	text := string(body)
	// Test binaries carry the "dev" build version, which maps to the latest release.
	if !strings.HasPrefix(text, "#!/bin/sh\n") || !strings.Contains(text, "DEFAULT_VERSION='latest'") || !strings.Contains(text, "DEFAULT_REPO='sakullla/Shione'") {
		t.Fatalf("unexpected installer:\n%.300s", text)
	}
	if res, err := http.Post(s.URL+"/install/agent.sh", "text/plain", nil); err != nil || res.StatusCode == http.StatusOK {
		t.Fatalf("POST accepted: %v", err)
	} else {
		res.Body.Close()
	}
}

func TestWebHandlerDirectLaunchProbesAndReportCustomization(t *testing.T) {
	ctrl, _ := newTestControl(t)
	h := NewHandler(ctrl, "", control.NewServer(ctrl, nil).Handler())
	s := httptest.NewServer(h)
	defer s.Close()

	// Local mock endpoint for custom probe live testing.
	probeTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Test-Header") != "shione" {
			http.Error(w, "missing header", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"available":true,"country":"JP"}`))
	}))
	defer probeTarget.Close()

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	do := func(method, path string, data any, csrf string) (int, http.Header, []byte) {
		t.Helper()
		var body io.Reader
		if data != nil {
			encoded, _ := json.Marshal(data)
			body = bytes.NewReader(encoded)
		}
		req, err := http.NewRequest(method, s.URL+path, body)
		if err != nil {
			t.Fatal(err)
		}
		if data != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if csrf != "" {
			req.Header.Set(control.CSRFHeader, csrf)
		}
		r, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		return r.StatusCode, r.Header, b
	}

	// Verify root page, CSP, Mini App CSP, flags.png, and all referenced Vite assets.
	code, hdr, rootHTML := do("GET", "/", nil, "")
	if code != http.StatusOK || len(rootHTML) == 0 {
		t.Fatalf("GET /: status=%d len=%d", code, len(rootHTML))
	}
	if csp := hdr.Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") || !strings.Contains(csp, "img-src 'self' data: blob:") || strings.Contains(csp, "telegram.org") {
		t.Fatalf("unexpected standalone CSP on /: %q", csp)
	}
	if hdr.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing nosniff header")
	}
	code, hdr, _ = do("GET", "/?invite=inv_csp_check", nil, "")
	if code != http.StatusOK || !strings.Contains(hdr.Get("Content-Security-Policy"), "img-src 'self' data: blob:") || strings.Contains(hdr.Get("Content-Security-Policy"), "telegram.org") {
		t.Fatalf("unexpected invite standalone CSP: status=%d csp=%q", code, hdr.Get("Content-Security-Policy"))
	}
	code, hdr, _ = do("GET", "/mini-app", nil, "")
	if code != http.StatusOK || !strings.Contains(hdr.Get("Content-Security-Policy"), "https://telegram.org") || !strings.Contains(hdr.Get("Content-Security-Policy"), "img-src 'self' data: blob:") {
		t.Fatalf("unexpected Mini App CSP: status=%d csp=%q", code, hdr.Get("Content-Security-Policy"))
	}
	assetRe := regexp.MustCompile(`(?:src|href)="(/assets/[^"]+)"`)
	for _, m := range assetRe.FindAllSubmatch(rootHTML, -1) {
		asset := string(m[1])
		code, _, b := do("GET", asset, nil, "")
		if code != http.StatusOK || len(b) == 0 {
			t.Fatalf("GET %s: status=%d len=%d", asset, code, len(b))
		}
	}
	if code, hdr, b := do("GET", "/assets/flags.png", nil, ""); code != http.StatusOK || hdr.Get("Content-Type") != "image/png" || len(b) == 0 {
		t.Fatalf("GET /assets/flags.png: status=%d type=%q len=%d", code, hdr.Get("Content-Type"), len(b))
	}

	// Log in as bootstrapped admin to obtain session cookie + CSRF token.
	code, _, body := do("POST", "/v1/auth/login", map[string]string{
		"username": "test-admin",
		"password": "workspace-fixture",
	}, "")
	if code != http.StatusOK {
		t.Fatalf("login failed: %d %s", code, body)
	}
	code, _, body = do("GET", "/v1/auth/me", nil, "")
	var me struct {
		CSRF string `json:"csrf_token"`
	}
	if code != http.StatusOK || json.Unmarshal(body, &me) != nil || me.CSRF == "" {
		t.Fatalf("auth/me failed: %d %s", code, body)
	}

	// 1. GET /v1/catalog initializes the single-page workbench.
	code, _, body = do("GET", "/v1/catalog", nil, "")
	if code != http.StatusOK || !bytes.Contains(body, []byte(`"quick_presets"`)) || !bytes.Contains(body, []byte(`"backends"`)) {
		t.Fatalf("catalog failed: %d %s", code, body)
	}

	// 2. Direct launch with invalid input returns structured diagnostics without creating a task.
	code, _, body = do("POST", "/v1/tasks", map[string]any{
		"direct": true,
		"input":  map[string]any{"kind": "auto", "value": "not-a-valid-proxy-config"},
	}, me.CSRF)
	if code != http.StatusBadRequest || !bytes.Contains(body, []byte(`"details"`)) {
		t.Fatalf("expected structured 400 diagnostics on bad direct input: %d %s", code, body)
	}

	// 3. Direct launch with valid node creates task in one step and renders customized 2x dark PNG.
	code, _, body = do("POST", "/v1/tasks", map[string]any{
		"direct": true,
		"input": map[string]any{
			"kind":  "auto",
			"value": "proxies:\n  - {name: direct-node, type: socks5, server: 127.0.0.1, port: 1}",
		},
		"items": []string{"latency.tcp"},
	}, me.CSRF)
	if code != http.StatusCreated {
		t.Fatalf("direct launch failed: %d %s", code, body)
	}
	var created struct {
		TaskID       string `json:"task_id"`
		ReportNumber int64  `json:"report_number"`
	}
	if err := json.Unmarshal(body, &created); err != nil || created.ReportNumber <= 0 {
		t.Fatalf("unexpected task response: %s", body)
	}

	// Wait briefly for local task completion, then request customized 2x dark PNG report.
	waitTerminal := func(taskID string) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			code, _, body = do("GET", "/v1/tasks/"+taskID, nil, "")
			if code == http.StatusOK {
				var st struct {
					State model.TaskState `json:"state"`
				}
				if json.Unmarshal(body, &st) == nil && st.State.Terminal() {
					return
				}
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("task %s did not reach terminal state in time: %s", taskID, body)
	}
	waitTerminal(created.TaskID)
	pngPath := fmt.Sprintf("/v1/reports/%d/image.png?scale=2&theme=dark&title=CustomTitle&brand=ShioneLab&footer=QA&sort_by=name&mask_ip=true&hide_columns=protocol", created.ReportNumber)
	code, hdr, pngBytes := do("GET", pngPath, nil, "")
	if code != http.StatusOK || hdr.Get("Content-Type") != "image/png" || !bytes.HasPrefix(pngBytes, []byte{0x89, 'P', 'N', 'G'}) {
		t.Fatalf("customized report PNG failed: code=%d type=%q len=%d", code, hdr.Get("Content-Type"), len(pngBytes))
	}
	for _, theme := range []string{"ocean", "paper"} {
		themedPath := fmt.Sprintf("/v1/reports/%d/image.png?scale=1&theme=%s&latency_color=emerald&speed_color=rose&scale_tiers=9", created.ReportNumber, theme)
		code, hdr, pngBytes = do("GET", themedPath, nil, "")
		if code != http.StatusOK || hdr.Get("Content-Type") != "image/png" || !bytes.HasPrefix(pngBytes, []byte{0x89, 'P', 'N', 'G'}) {
			t.Fatalf("report PNG theme=%s failed: code=%d type=%q len=%d", theme, code, hdr.Get("Content-Type"), len(pngBytes))
		}
	}

	// 4. Save and retrieve cross-device preferences including report_prefs (mono colors & 9-tier).
	code, _, body = do("PUT", "/v1/preferences", map[string]any{
		"last_items": []string{"latency.tcp"},
		"report_prefs": map[string]any{
			"scale":         2,
			"theme":         "dark",
			"brand":         "MyLab",
			"sort_by":       "latency_asc",
			"mask_ip":       true,
			"color_preset":  "vivid",
			"latency_color": "emerald",
			"speed_color":   "rose",
			"scale_tiers":   9,
		},
	}, me.CSRF)
	if code != http.StatusOK || !bytes.Contains(body, []byte(`"MyLab"`)) || !bytes.Contains(body, []byte(`"latency_color":"emerald"`)) || !bytes.Contains(body, []byte(`"speed_color":"rose"`)) || !bytes.Contains(body, []byte(`"scale_tiers":9`)) {
		t.Fatalf("save preferences failed: %d %s", code, body)
	}

	// 5. Admin custom probe studio: apply preset pack, create custom probe, live test, and save report defaults.
	code, _, body = do("POST", "/v1/admin/probes/presets", map[string]any{"pack_ids": []string{"ai"}}, me.CSRF)
	if code != http.StatusOK || !bytes.Contains(body, []byte(`"added"`)) {
		t.Fatalf("apply probe preset failed: %d %s", code, body)
	}

	customProbe := map[string]any{
		"id":              "web_qa_probe",
		"name":            "Web QA Service",
		"enabled":         true,
		"url":             probeTarget.URL,
		"method":          "GET",
		"headers":         map[string]string{"X-Test-Header": "shione"},
		"timeout_seconds": 5,
		"full": map[string]any{
			"status_codes": []int{200},
			"body_regex":   `"available":true`,
		},
		"region_regex":  `"country":"([A-Z]{2})"`,
		"region_source": "body",
	}
	code, _, body = do("POST", "/v1/admin/probes/test", map[string]any{"probe": customProbe}, me.CSRF)
	if code != http.StatusOK || !bytes.Contains(body, []byte(`"region":"JP"`)) || !bytes.Contains(body, []byte(`"matched_rule":"full"`)) {
		t.Fatalf("live probe test failed: %d %s", code, body)
	}
	code, _, body = do("POST", "/v1/admin/probes", customProbe, me.CSRF)
	if code != http.StatusCreated {
		t.Fatalf("create custom probe failed: %d %s", code, body)
	}
	code, _, body = do("PUT", "/v1/admin/settings/report", map[string]any{
		"scale":              2,
		"theme":              "dark",
		"brand":              "ShioneQA",
		"sort_by":            "unlocks_desc",
		"hide_columns":       []string{"protocol"},
		"mask_ip":            true,
		"color_preset":       "ocean_grad",
		"latency_color":      "teal",
		"speed_color":        "violet",
		"scale_tiers":        9,
		"latency_thresholds": []int{20, 40, 70, 110, 160, 240, 350, 500},
		"speed_thresholds":   []float64{8, 16, 40, 80, 200, 400, 800, 1600},
	}, me.CSRF)
	if code != http.StatusOK || !bytes.Contains(body, []byte(`"ShioneQA"`)) || !bytes.Contains(body, []byte(`"latency_color":"teal"`)) || !bytes.Contains(body, []byte(`"scale_tiers":9`)) {
		t.Fatalf("save report defaults failed: %d %s", code, body)
	}

	// 6. Explicit empty hide_columns in personal prefs and ?hide_columns= query override inherited hidden columns.
	code, _, body = do("PUT", "/v1/preferences", map[string]any{
		"last_items": []string{"latency.tcp"},
		"report_prefs": map[string]any{
			"scale":        2,
			"theme":        "dark",
			"brand":        "MyLab",
			"sort_by":      "latency_asc",
			"hide_columns": []string{},
			"mask_ip":      true,
		},
	}, me.CSRF)
	if code != http.StatusOK || !bytes.Contains(body, []byte(`"hide_columns":[]`)) {
		t.Fatalf("expected explicit empty hide_columns in saved preferences: %d %s", code, body)
	}
	clearPNGPath := fmt.Sprintf("/v1/reports/%d/image.png?scale=2&theme=dark&sort_by=name&hide_columns=&mask_ip=true&lang=en", created.ReportNumber)
	code, hdr, pngBytes = do("GET", clearPNGPath, nil, "")
	if code != http.StatusOK || hdr.Get("Content-Type") != "image/png" || !bytes.HasPrefix(pngBytes, []byte{0x89, 'P', 'N', 'G'}) {
		t.Fatalf("report PNG with empty hide_columns= and lang=en failed: code=%d type=%q len=%d", code, hdr.Get("Content-Type"), len(pngBytes))
	}

	// 7. Failed-only retest, single-target connectivity test (multiline headers), script CRUD, audit filters & batch delete.
	code, _, body = do("POST", "/v1/tasks/"+created.TaskID+"/retest", map[string]any{"failed_only": true}, me.CSRF)
	if code != http.StatusCreated {
		t.Fatalf("failed-only retest failed: %d %s", code, body)
	}
	var retested struct {
		TaskID string `json:"task_id"`
	}
	if err := json.Unmarshal(body, &retested); err != nil || retested.TaskID == "" {
		t.Fatalf("unexpected failed-only retest response: %s", body)
	}
	waitTerminal(retested.TaskID)

	code, _, body = do("POST", "/v1/admin/settings/targets/test", map[string]any{
		"purpose":     "latency",
		"url":         probeTarget.URL,
		"http_header": "X-Test-Header: shione\nAccept: application/json",
	}, me.CSRF)
	if code != http.StatusOK || !bytes.Contains(body, []byte(`"ok":true`)) || !bytes.Contains(body, []byte(`"status_code":200`)) {
		t.Fatalf("single-target test with multiline headers failed: %d %s", code, body)
	}

	code, _, body = do("POST", "/v1/admin/scripts", map[string]any{
		"id":      "web_qa_script",
		"name":    "Web QA Script",
		"item_id": "script.web_qa",
		"version": "1",
		"source":  "echo ok",
		"enabled": true,
	}, me.CSRF)
	if code != http.StatusCreated && code != http.StatusOK {
		t.Fatalf("create script failed: %d %s", code, body)
	}
	code, _, body = do("GET", "/v1/admin/scripts/web_qa_script", nil, "")
	if code != http.StatusOK || !bytes.Contains(body, []byte(`"echo ok"`)) {
		t.Fatalf("get script failed: %d %s", code, body)
	}
	code, _, body = do("PUT", "/v1/admin/scripts/web_qa_script", map[string]any{
		"name":    "Web QA Script v2",
		"item_id": "script.web_qa",
		"version": "2",
		"code":    "echo v2",
		"enabled": false,
	}, me.CSRF)
	if code != http.StatusOK || !bytes.Contains(body, []byte(`"Web QA Script v2"`)) || !bytes.Contains(body, []byte(`"echo v2"`)) {
		t.Fatalf("update script failed: %d %s", code, body)
	}
	code, _, body = do("DELETE", "/v1/admin/scripts/web_qa_script", nil, me.CSRF)
	if code != http.StatusOK {
		t.Fatalf("delete script failed: %d %s", code, body)
	}

	code, _, body = do("GET", "/v1/admin/audit?q=script&limit=10&offset=0", nil, "")
	if code != http.StatusOK || !bytes.Contains(body, []byte(`"actor_name"`)) {
		t.Fatalf("filtered audit query failed: %d %s", code, body)
	}

	code, _, body = do("POST", "/v1/tasks/batch-delete", map[string]any{
		"task_ids": []string{created.TaskID, retested.TaskID},
	}, me.CSRF)
	if code != http.StatusOK || !bytes.Contains(body, []byte(`"deleted":2`)) {
		t.Fatalf("batch delete failed: %d %s", code, body)
	}

	// 8. Agent Docker Compose enrollment and Koipy YAML parse endpoint through web handler.
	code, _, body = do("POST", "/v1/admin/agent-enrollments", map[string]any{
		"name":      "compose-qa-agent",
		"ttl_hours": 24,
	}, me.CSRF)
	if code != http.StatusCreated || !bytes.Contains(body, []byte(`"compose"`)) || !bytes.Contains(body, []byte(`SHIONE_AGENT_CODE`)) {
		t.Fatalf("agent compose enrollment failed: %d %s", code, body)
	}
	code, _, body = do("POST", "/v1/admin/backends/koipy/parse", map[string]any{
		"yaml": "id: qa-ms\ncomment: QA MiaoSpeed\naddress: 127.0.0.1:8765\npath: /ws\ntoken: secret-token\n",
	}, me.CSRF)
	if code != http.StatusOK || !bytes.Contains(body, []byte(`"qa-ms"`)) {
		t.Fatalf("koipy yaml parse failed: %d %s", code, body)
	}

	// 9. Global speed thread limits round-trip through web handler.
	code, _, body = do("PUT", "/v1/admin/settings/speed", map[string]any{
		"default_download_seconds": 15,
		"max_download_seconds":     30,
		"default_upload_seconds":   10,
		"max_upload_seconds":       20,
		"default_download_threads": 4,
		"max_download_threads":     8,
		"default_upload_threads":   2,
		"max_upload_threads":       4,
	}, me.CSRF)
	if code != http.StatusOK || !bytes.Contains(body, []byte(`"default_download_threads":4`)) || !bytes.Contains(body, []byte(`"max_download_threads":8`)) {
		t.Fatalf("save speed thread limits failed: %d %s", code, body)
	}
}

func TestAdminOverhaulEndpointsAndFieldPreservation(t *testing.T) {
	ctrl, _ := newTestControl(t)
	h := NewHandler(ctrl, "", control.NewServer(ctrl, nil).Handler())
	s := httptest.NewServer(h)
	defer s.Close()

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	do := func(method, path string, data any, csrf string) (int, []byte) {
		t.Helper()
		var body io.Reader
		if data != nil {
			encoded, err := json.Marshal(data)
			if err != nil {
				t.Fatal(err)
			}
			body = bytes.NewReader(encoded)
		}
		req, err := http.NewRequest(method, s.URL+path, body)
		if err != nil {
			t.Fatal(err)
		}
		if data != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if csrf != "" {
			req.Header.Set(control.CSRFHeader, csrf)
		}
		r, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		return r.StatusCode, b
	}

	if code, body := do("POST", "/v1/auth/login", map[string]string{
		"username": "test-admin",
		"password": "workspace-fixture",
	}, ""); code != http.StatusOK {
		t.Fatalf("login failed: %d %s", code, body)
	}
	code, body := do("GET", "/v1/auth/me", nil, "")
	var me struct {
		CSRF string `json:"csrf_token"`
	}
	if code != http.StatusOK || json.Unmarshal(body, &me) != nil || me.CSRF == "" {
		t.Fatalf("auth/me failed: %d %s", code, body)
	}

	// 1. Telegram & Compat clear_token / clear_build_token round-trip.
	code, body = do("PUT", "/v1/admin/settings/telegram", map[string]any{
		"token":    "123456:fixture-token",
		"username": "ShioneTestBot",
	}, me.CSRF)
	if code != http.StatusOK || !bytes.Contains(body, []byte(`"has_token":true`)) {
		t.Fatalf("save telegram token failed: %d %s", code, body)
	}
	code, body = do("PUT", "/v1/admin/settings/telegram", map[string]any{
		"clear_token": true,
		"username":    "ShioneTestBot",
	}, me.CSRF)
	if code != http.StatusOK || bytes.Contains(body, []byte(`"has_token":true`)) {
		t.Fatalf("clear telegram token failed: %d %s", code, body)
	}

	code, body = do("PUT", "/v1/admin/settings/compat", map[string]any{
		"enabled":     false,
		"listen":      "127.0.0.1:0",
		"path":        "/ws",
		"token":       "compat-secret",
		"build_token": "compat-build-secret",
	}, me.CSRF)
	if code != http.StatusOK || !bytes.Contains(body, []byte(`"has_token":true`)) || !bytes.Contains(body, []byte(`"has_build_token":true`)) {
		t.Fatalf("save compat secrets failed: %d %s", code, body)
	}
	code, body = do("PUT", "/v1/admin/settings/compat", map[string]any{
		"enabled":           false,
		"listen":            "127.0.0.1:0",
		"path":              "/ws",
		"clear_token":       true,
		"clear_build_token": true,
	}, me.CSRF)
	if code != http.StatusOK || bytes.Contains(body, []byte(`"has_token":true`)) || bytes.Contains(body, []byte(`"has_build_token":true`)) {
		t.Fatalf("clear compat secrets failed: %d %s", code, body)
	}

	// 2. Koipy slave preserves all 13 option fields and supports clear_build_token.
	koipyOpts := map[string]any{
		"STUNURL":           "udp://stun.miwifi.com:3478",
		"DownloadURL":       "https://speed.cloudflare.com/__down?bytes=1000000",
		"DownloadDuration":  12,
		"DownloadThreading": 4,
		"PingAverageOver":   3,
		"PingAddress":       "https://www.gstatic.com/generate_204",
		"TaskRetry":         2,
		"DNSServers":        []string{"1.1.1.1", "8.8.8.8"},
		"TaskTimeout":       15000,
		"ApiVersion":        2,
		"UploadURL":         "https://speed.cloudflare.com/__up",
		"UploadDuration":    8,
		"UploadThreading":   2,
	}
	code, body = do("POST", "/v1/admin/backends/koipy", map[string]any{
		"id":          "koipy-t6",
		"name":        "Koipy T6",
		"mode":        "reverse",
		"path":        "/ws",
		"token":       "koipy-token",
		"build_token": "koipy-build",
		"api_version": 2,
		"option":      koipyOpts,
		"create_only": true,
	}, me.CSRF)
	if code != http.StatusCreated && code != http.StatusOK {
		t.Fatalf("create koipy slave failed: %d %s", code, body)
	}
	code, body = do("PUT", "/v1/admin/backends/koipy/koipy-t6", map[string]any{
		"id":                "koipy-t6",
		"name":              "Koipy T6 Updated",
		"mode":              "reverse",
		"path":              "/ws",
		"clear_build_token": true,
		"api_version":       2,
		"option":            koipyOpts,
	}, me.CSRF)
	if code != http.StatusOK {
		t.Fatalf("update koipy slave failed: %d %s", code, body)
	}
	for _, want := range []string{`"STUNURL":"udp://stun.miwifi.com:3478"`, `"PingAverageOver":3`, `"TaskRetry":2`, `"TaskTimeout":15000`, `"UploadThreading":2`, `"1.1.1.1"`} {
		if !bytes.Contains(body, []byte(want)) {
			t.Errorf("updated koipy slave missing preserved option %s: %s", want, body)
		}
	}
	if bytes.Contains(body, []byte(`"has_build_token":true`)) {
		t.Errorf("expected clear_build_token to clear koipy build_token: %s", body)
	}

	// 3. Group allocation + policy strict decoding (DisallowUnknownFields) and visibility modes.
	code, body = do("PUT", "/v1/admin/groups/-100999", map[string]any{
		"id":              "-100999",
		"name":            "T6 Group",
		"enabled":         true,
		"backends":        []string{"local-fixture"},
		"limits":          map[string]any{"tasks": 50, "download_bytes": 1048576, "upload_bytes": 1048576},
		"max_concurrency": 3,
	}, me.CSRF)
	if code != http.StatusOK {
		t.Fatalf("allocate group failed: %d %s", code, body)
	}
	code, _ = do("PUT", "/v1/groups/-100999/policy", map[string]any{
		"enabled":       true,
		"backends":      []string{"local-fixture"},
		"limits":        map[string]any{"tasks": 20, "download_bytes": 1048576, "upload_bytes": 1048576},
		"unknown_field": "must-fail",
	}, me.CSRF)
	if code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown field on group policy, got %d", code)
	}
	code, body = do("PUT", "/v1/groups/-100999/policy", map[string]any{
		"enabled":          true,
		"backends":         []string{"local-fixture"},
		"limits":           map[string]any{"tasks": 20, "download_bytes": 1048576, "upload_bytes": 1048576},
		"max_concurrency":  3,
		"listed_only":      true,
		"telegram_users":   []string{"123456"},
		"private_details":  false,
		"direct_image":     true,
		"default_items":    []string{"latency.tcp"},
		"default_backends": []string{"local-fixture"},
		"report_prefs": map[string]any{
			"theme":         "ocean",
			"style":         "classic",
			"color_preset":  "vivid",
			"latency_color": "emerald",
			"speed_color":   "rose",
			"scale_tiers":   9,
		},
	}, me.CSRF)
	if code != http.StatusOK || !bytes.Contains(body, []byte(`"direct_image":true`)) || !bytes.Contains(body, []byte(`"max_concurrency":3`)) || !bytes.Contains(body, []byte(`"default_items":["latency.tcp"]`)) || !bytes.Contains(body, []byte(`"default_backends":["local-fixture"]`)) || !bytes.Contains(body, []byte(`"latency_color":"emerald"`)) || !bytes.Contains(body, []byte(`"scale_tiers":9`)) {
		t.Fatalf("save group policy failed: %d %s", code, body)
	}
	code, _ = do("PUT", "/v1/groups/-100999/policy", map[string]any{
		"enabled":  true,
		"backends": []string{"local-fixture"},
		"limits":   map[string]any{"tasks": 20, "download_bytes": 1048576, "upload_bytes": 1048576},
		"report_prefs": map[string]any{
			"latency_color": "invalid_chip",
		},
	}, me.CSRF)
	if code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid report_prefs on group policy, got %d", code)
	}

	// 3b. Personal space default_items & default_backends round-trip on PUT /v1/preferences.
	code, body = do("PUT", "/v1/preferences", map[string]any{
		"default_items":    []string{"latency.tcp"},
		"default_backends": []string{"local-fixture"},
	}, me.CSRF)
	if code != http.StatusOK || !bytes.Contains(body, []byte(`"default_items":["latency.tcp"]`)) || !bytes.Contains(body, []byte(`"default_backends":["local-fixture"]`)) {
		t.Fatalf("save personal defaults failed: %d %s", code, body)
	}

	// 4. Audit filtered & paginated query.
	code, body = do("GET", "/v1/admin/audit?action=settings&limit=2&offset=0", nil, "")
	if code != http.StatusOK {
		t.Fatalf("filtered audit failed: %d %s", code, body)
	}
	var auditPage []map[string]any
	if err := json.Unmarshal(body, &auditPage); err != nil || len(auditPage) == 0 || len(auditPage) > 2 {
		t.Fatalf("unexpected audit page: len=%d err=%v body=%s", len(auditPage), err, body)
	}
}

func TestWebI18nDictionaryCompleteness(t *testing.T) {
	dictPath := filepath.Join("..", "..", "web", "src", "i18n", "dict.ts")
	i18nRaw, err := os.ReadFile(dictPath)
	if err != nil {
		t.Fatalf("read %s: %v", dictPath, err)
	}
	entryRe := regexp.MustCompile(`(?m)^\s*"((?:\\.|[^"\\])*)"\s*:\s*\n?\s*"((?:\\.|[^"\\])*)"\s*,`)
	placeholderRe := regexp.MustCompile(`\{\d+\}`)
	hanRe := regexp.MustCompile(`[\p{Han}]`)

	enMap := make(map[string]string)
	for _, m := range entryRe.FindAllStringSubmatch(string(i18nRaw), -1) {
		key, err := strconv.Unquote(`"` + m[1] + `"`)
		if err != nil {
			t.Fatalf("unquote i18n key %q: %v", m[1], err)
		}
		val, err := strconv.Unquote(`"` + m[2] + `"`)
		if err != nil {
			t.Fatalf("unquote i18n value for %q: %v", key, err)
		}
		if _, dup := enMap[key]; dup {
			t.Errorf("duplicate i18n key %q", key)
		}
		enMap[key] = val
		kp := placeholderRe.FindAllString(key, -1)
		vp := placeholderRe.FindAllString(val, -1)
		sort.Strings(kp)
		sort.Strings(vp)
		if strings.Join(kp, ",") != strings.Join(vp, ",") {
			t.Errorf("i18n placeholder mismatch for %q => %q", key, val)
		}
	}
	if len(enMap) < 1500 {
		t.Fatalf("parsed unexpectedly few i18n entries: %d", len(enMap))
	}

	tCallRe := regexp.MustCompile(`\bt\(\s*"((?:\\.|[^"\\])*)"`)
	srcRoot := filepath.Join("..", "..", "web", "src")
	err = filepath.WalkDir(srcRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() || filepath.Base(path) == "dict.ts" {
			return nil
		}
		if !strings.HasSuffix(path, ".ts") && !strings.HasSuffix(path, ".tsx") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range tCallRe.FindAllStringSubmatch(string(raw), -1) {
			key, err := strconv.Unquote(`"` + m[1] + `"`)
			if err != nil {
				continue
			}
			if hanRe.MatchString(key) && enMap[key] == "" {
				t.Errorf("%s uses untranslated key %q", path, key)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", srcRoot, err)
	}
}

func TestShareRouteStaticAssetCachingETag304AndGzip(t *testing.T) {
	ctrl, _ := newTestControl(t)
	h := NewHandler(ctrl, "fixture", control.NewServer(ctrl, nil).Handler())
	s := httptest.NewServer(h)
	defer s.Close()

	// Disable automatic decompression so we can inspect raw Content-Encoding: gzip.
	client := &http.Client{Transport: &http.Transport{DisableCompression: true}}

	// 1. GET /share/{token} serves SPA index.html with standalone CSP and no-store.
	resp, err := client.Get(s.URL + "/share/demo-token-123")
	if err != nil {
		t.Fatal(err)
	}
	shareHTML, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /share/{token} status=%d, want 200", resp.StatusCode)
	}
	if resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("GET /share/{token} headers unexpected: %v", resp.Header)
	}
	if bytes.Contains(shareHTML, []byte("telegram.org/js")) {
		t.Fatal("/share/{token} must not load remote Telegram SDK")
	}

	// 2. /assets/flags.png -> max-age=86400, ETag, 304 on If-None-Match, never gzipped.
	reqFlags, _ := http.NewRequest(http.MethodGet, s.URL+"/assets/flags.png", nil)
	reqFlags.Header.Set("Accept-Encoding", "gzip")
	respFlags, err := client.Do(reqFlags)
	if err != nil {
		t.Fatal(err)
	}
	flagsBody, _ := io.ReadAll(respFlags.Body)
	respFlags.Body.Close()
	if respFlags.StatusCode != http.StatusOK || !bytes.HasPrefix(flagsBody, []byte{0x89, 'P', 'N', 'G'}) {
		t.Fatalf("flags.png status=%d len=%d", respFlags.StatusCode, len(flagsBody))
	}
	flagsETag := respFlags.Header.Get("ETag")
	if flagsETag == "" || respFlags.Header.Get("Cache-Control") != "public, max-age=86400" {
		t.Fatalf("flags.png cache headers: ETag=%q Cache-Control=%q", flagsETag, respFlags.Header.Get("Cache-Control"))
	}
	if respFlags.Header.Get("Content-Encoding") != "" {
		t.Fatalf("flags.png must not be gzipped: Content-Encoding=%q", respFlags.Header.Get("Content-Encoding"))
	}

	reqFlags304, _ := http.NewRequest(http.MethodGet, s.URL+"/assets/flags.png", nil)
	reqFlags304.Header.Set("If-None-Match", flagsETag)
	respFlags304, err := client.Do(reqFlags304)
	if err != nil {
		t.Fatal(err)
	}
	respFlags304.Body.Close()
	if respFlags304.StatusCode != http.StatusNotModified {
		t.Fatalf("flags.png If-None-Match status=%d, want 304", respFlags304.StatusCode)
	}

	// 3. Unhashed /assets/theme-boot.js -> revalidatable max-age=86400 (NOT immutable), ETag, 304, gzipped.
	reqJS, _ := http.NewRequest(http.MethodGet, s.URL+"/assets/theme-boot.js", nil)
	reqJS.Header.Set("Accept-Encoding", "gzip")
	respJS, err := client.Do(reqJS)
	if err != nil {
		t.Fatal(err)
	}
	jsGZ, _ := io.ReadAll(respJS.Body)
	respJS.Body.Close()
	if respJS.StatusCode != http.StatusOK {
		t.Fatalf("theme-boot.js status=%d", respJS.StatusCode)
	}
	jsETag := respJS.Header.Get("ETag")
	if jsETag == "" || respJS.Header.Get("Cache-Control") != "public, max-age=86400" {
		t.Fatalf("unhashed theme-boot.js cache headers: ETag=%q Cache-Control=%q, want max-age=86400", jsETag, respJS.Header.Get("Cache-Control"))
	}
	if respJS.Header.Get("Content-Encoding") != "gzip" || !strings.Contains(respJS.Header.Get("Vary"), "Accept-Encoding") {
		t.Fatalf("theme-boot.js expected gzip+Vary: CE=%q Vary=%q", respJS.Header.Get("Content-Encoding"), respJS.Header.Get("Vary"))
	}
	zr, err := gzip.NewReader(bytes.NewReader(jsGZ))
	if err != nil {
		t.Fatalf("gunzip theme-boot.js: %v", err)
	}
	plainJS, err := io.ReadAll(zr)
	_ = zr.Close()
	if err != nil || !bytes.Contains(plainJS, []byte("__applyTelegramTheme")) {
		t.Fatalf("decompressed theme-boot.js invalid: len=%d err=%v", len(plainJS), err)
	}

	reqJS304, _ := http.NewRequest(http.MethodGet, s.URL+"/assets/theme-boot.js", nil)
	reqJS304.Header.Set("If-None-Match", jsETag)
	respJS304, err := client.Do(reqJS304)
	if err != nil {
		t.Fatal(err)
	}
	respJS304.Body.Close()
	if respJS304.StatusCode != http.StatusNotModified {
		t.Fatalf("theme-boot.js If-None-Match status=%d, want 304", respJS304.StatusCode)
	}

	// 4. Vite content-hashed asset (discovered from /share/{token} HTML) -> immutable cache, ETag, 304, gzip.
	assetRe := regexp.MustCompile(`(?:src|href)="(/assets/[^"]+)"`)
	var hashedPath string
	for _, m := range assetRe.FindAllSubmatch(shareHTML, -1) {
		p := string(m[1])
		if isHashedAsset(strings.TrimPrefix(p, "/assets/")) {
			hashedPath = p
			break
		}
	}
	if hashedPath == "" {
		t.Fatal("no content-hashed Vite asset found in index.html")
	}
	reqHashed, _ := http.NewRequest(http.MethodGet, s.URL+hashedPath, nil)
	reqHashed.Header.Set("Accept-Encoding", "gzip")
	respHashed, err := client.Do(reqHashed)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(respHashed.Body)
	respHashed.Body.Close()
	if respHashed.StatusCode != http.StatusOK {
		t.Fatalf("GET %s status=%d", hashedPath, respHashed.StatusCode)
	}
	hashedETag := respHashed.Header.Get("ETag")
	if hashedETag == "" || respHashed.Header.Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Fatalf("hashed asset %s cache headers: ETag=%q Cache-Control=%q", hashedPath, hashedETag, respHashed.Header.Get("Cache-Control"))
	}
	if respHashed.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("hashed asset %s expected gzip, got %q", hashedPath, respHashed.Header.Get("Content-Encoding"))
	}
	reqHashed304, _ := http.NewRequest(http.MethodGet, s.URL+hashedPath, nil)
	reqHashed304.Header.Set("If-None-Match", hashedETag)
	respHashed304, err := client.Do(reqHashed304)
	if err != nil {
		t.Fatal(err)
	}
	respHashed304.Body.Close()
	if respHashed304.StatusCode != http.StatusNotModified {
		t.Fatalf("hashed asset %s If-None-Match status=%d, want 304", hashedPath, respHashed304.StatusCode)
	}
}
