package web

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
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
	ctrl, err := control.New(control.Config{Path: filepath.Join(dir, "control.db"), AutoDispatch: true, ExecutorFor: func(b control.Backend) (worker.Executor, error) {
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
	for _, p := range []string{"/", "/assets/app.js", "/assets/workspace.css"} {
		code, b := do("GET", p, nil, nil)
		if code != 200 || len(b) == 0 {
			t.Fatal(p, code)
		}
		if p == "/" && bytes.Contains(b, []byte("telegram.org/js")) {
			t.Fatal("standalone page loads remote SDK")
		}
	}
	code, b := do("GET", "/mini-app", nil, nil)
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

func TestMinimalistVisualAssets(t *testing.T) {
	read := func(name string) string {
		t.Helper()
		b, err := files.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		return string(b)
	}
	html := read("index.html")
	css := read("assets/workspace.css")
	themeJS := read("assets/theme.js")
	appJS := read("assets/app.js")
	uiJS := read("assets/ui.js")
	wizardJS := read("assets/wizard.js")
	reportsJS := read("assets/reports.js")
	settingsJS := read("assets/settings.js")
	setupJS := read("assets/setup.js")

	for _, tc := range []struct {
		name      string
		content   string
		forbidden []string
		required  []string
	}{
		{
			name:      "index.html",
			content:   html,
			forbidden: []string{"login-cover", "cover-tags", `class="ocean"`, "shione.png"},
			required:  []string{`id="login-form"`, `id="setup"`, `id="retention-pill"`, `id="content"`, "lang-toggle", "theme-toggle"},
		},
		{
			name:      "assets/workspace.css",
			content:   css,
			forbidden: []string{"--grad", "--grad-soft", "--bg-tint", "shione.png", ".login-cover", ".hero", "--c-violet", "--c-pink"},
			required:  []string{`:root[data-theme="dark"]`, ".confirm-alerts", ".note > span", "#nav-more.current", "background-color: var(--surface);", ".inline-copy", ".is-selected", ".setup-card", ".admin-tabs", ".retention-tile", ".ephemeral-banner", ".modal-dialog"},
		},
		{
			name:      "assets/theme.js",
			content:   themeJS,
			forbidden: []string{"--grad", "--bg-tint"},
			required:  []string{"tide-theme", "tide-lang", "__applyTelegramTheme"},
		},
		{
			name:      "assets/app.js",
			content:   appJS,
			forbidden: []string{"navColors", "waves(", ".ocean", "window.confirm"},
			required:  []string{`id: "nav-more"`, "MainButton", "BackButton", "/v1/setup/status", "/v1/system/info"},
		},
		{
			name:      "assets/ui.js",
			content:   uiJS,
			forbidden: []string{"function waves(", "window.confirm"},
			required:  []string{"export function friendlyMessage(", "export async function copyText(", "export function confirmDialog(", "export function retentionLabel(", "content_unparsable", "no (?:valid|usable) nodes"},
		},
		{
			name:      "assets/wizard.js",
			content:   wizardJS,
			forbidden: []string{"categoryColor", "window.confirm"},
			required:  []string{"summarizeWarnings", "summarizeRestrictions", "addressKindManual", "confirm-alerts", "ephemeral", "format-hint"},
		},
		{
			name:      "assets/reports.js",
			content:   reportsJS,
			forbidden: []string{`class: "hero"`, `class: "ocean"`, "linearGradient", "名称、项目、后端或日期", "window.confirm"},
			required:  []string{"scrollIntoView", "taskSearchText", "当前无法加载资源用量：", "名称、项目或日期", "ephemeral-banner", "quick-launch", "guide-card"},
		},
		{
			name:      "assets/settings.js",
			content:   settingsJS,
			forbidden: []string{`"data-color": "violet"`, `"data-color": "cyan"`, "window.confirm"},
			required:  []string{"copyText(", `"/link " + code`, "完成绑定后当前会话将失效，需重新登录。", "/v1/admin/settings", "/v1/auth/password", "admin-tabs"},
		},
		{
			name:      "assets/setup.js",
			content:   setupJS,
			forbidden: []string{"window.confirm"},
			required:  []string{"/v1/setup/complete", "preset-card", "retention-tile"},
		},
	} {
		for _, bad := range tc.forbidden {
			if strings.Contains(tc.content, bad) {
				t.Errorf("%s still contains forbidden token %q", tc.name, bad)
			}
		}
		for _, req := range tc.required {
			if !strings.Contains(tc.content, req) {
				t.Errorf("%s missing expected token %q", tc.name, req)
			}
		}
	}
	if got := strings.Count(wizardJS, `split(data.get("include"))`); got != 1 {
		t.Errorf("assets/wizard.js should read include filter only in step 1 (got %d occurrences)", got)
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
	const groupID = "-100321"
	ctrl.SetGroupMemberVerifier(func(_ context.Context, group, telegramID string) (control.GroupMembership, error) {
		return control.GroupMembership{Member: group == groupID && telegramID == "321"}, nil
	})
	_, err = ctrl.AllocateGroup(context.Background(), admin.ID, control.GroupAllocation{
		ID: groupID, Name: "受控测试群", Enabled: true, Backends: []string{"local-fixture"},
		Limits: control.GroupLimits{Tasks: 2, DownloadBytes: 1024, UploadBytes: 1024},
	})
	if err != nil {
		t.Fatal(err)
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
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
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
