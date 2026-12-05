package web

import (
	"bytes"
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
	markSVG := read("assets/mark.svg")
	appJS := read("assets/app.js")
	uiJS := read("assets/ui.js")
	wizardJS := read("assets/wizard.js")
	reportsJS := read("assets/reports.js")
	settingsJS := read("assets/settings.js")
	setupJS := read("assets/setup.js")
	i18nJS := read("assets/i18n.js")

	for _, tc := range []struct {
		name      string
		content   string
		forbidden []string
		required  []string
	}{
		{
			name:      "index.html",
			content:   html,
			forbidden: []string{"login-cover", "cover-tags", `class="ocean"`, "shione.png", "#f6f9fb"},
			required:  []string{`id="login-form"`, `id="setup"`, `id="retention-pill"`, `id="content"`, "lang-toggle", "theme-toggle", `id="net-status"`, `id="login-hint"`, `aria-describedby="login-error"`, `<h1 data-i18n="登录汐音">`, `content="#f5f6fb"`, `class="toast-stack"`, `id="route-announcer"`},
		},
		{
			name:      "assets/workspace.css",
			content:   css,
			forbidden: []string{"--grad-soft", "--bg-tint", "shione.png", ".login-cover", ".hero", "--c-violet", "--c-pink", "max-width: 680px", "background: #0f172a", "#0e7490", "#22b8cf", "#66d9e8", "#f6f9fb", "#101923", "#a3ecd6"},
			required:  []string{`:root[data-theme="dark"]`, "--bg: #f5f6fb;", "--brand: #4f46e5;", "--brand-2: #7c3aed;", "--accent: #0891b2;", "--bg: #0b0d1c;", "--brand: #818cf8;", "--accent: #22d3ee;", "--grad: linear-gradient(135deg, #4f46e5, #7c3aed 55%, #0891b2);", "--grad-btn:", "--glass:", "--shadow-card:", "background-image: var(--grad-btn);", "1. TOKENS", "2. BASE", "3. SHELL", "4. COMPONENTS", "5. PAGES", "6. RESPONSIVE", ".badge > .badge-text", ".badge.shrink", ".card-head", ".card-title", "td.cell-truncate", ".truncate", "sk-shimmer", "#notice .toast.warn", "#notice .toast.info", "flex-direction: column;\n    align-items: stretch;\n    gap: var(--space-2);", "tabular-nums", ".confirm-alerts", ".note > span", "#nav-more.current", "background-color: var(--surface);", ".inline-copy", ".is-selected", ".setup-card", ".scope[hidden]", ".retention-tile", ".ephemeral-banner", ".modal-dialog", ".modal-dialog.modal-edit", ".modal-edit-head", ".modal-edit-body", ".modal-edit-footer", ".toggle-switch", ".launch-card", ".preset-strip", ".workbench-grid", ".workbench-aside", ".workbench-mobile-bar", ".scene-card", ".custom-tabs", ".param-context-box", ".preview-drawer.is-stale", ".report-customizer", ".probe-pack-grid", ".probe-test-result", "--control-h:", "--control-h-sm:", "--space-1:", "--space-6:", "--toast-bg", ".field-error", ".net-status", ".page-back", ".nav-prefs", "/* ---- Page: report ---- */", ".launch-kbd", ".backend-offline-hint", ".launch-head.untitled", "body:has(.launch-action-bar) #notice", "body:has(.workbench-mobile-bar) #notice", "--launch-bar-clear", ".getting-started", ".progress-stats", ".ghost.ghost-danger", ".scroll-hints.more-right::after", ".quota-backend-grid", ".meter-mini", ".panel-actions", ".account-section .panel-actions", ".admin-shell", ".admin-nav", ".admin-mobile-switcher", ".admin-subtabs", ".admin-panel", ".overview-kpi-grid", ".overview-alert", ".studio-tabs", ".studio-url-row", ".studio-tier-switcher", ".obs-single-header", ".obs-owner-badge", ".proto-tag", ".bind-steps", ".entity-row", ".danger-zone", ".cell-drawer", ".png-loading", ".dark-canvas", ".batch-bar", ".diff-summary", ".tg-bound-card", ".duration-pill", ".limit-unlimited"},
		},
		{
			name:      "assets/mark.svg",
			content:   markSVG,
			forbidden: []string{"#a3ecd6", "#103d40"},
			required:  []string{"linearGradient", "#4f46e5", "#7c3aed", "#0891b2"},
		},
		{
			name:      "assets/theme.js",
			content:   themeJS,
			forbidden: []string{"--grad", "--bg-tint", "#f6f9fb", "#0a1017"},
			required:  []string{"tide-theme", "tide-lang", "__applyTelegramTheme", "#f5f6fb", "#0b0d1c", `"--brand-2"`},
		},
		{
			name:      "assets/app.js",
			content:   appJS,
			forbidden: []string{"navColors", "waves(", ".ocean", "window.confirm", "#0e7490", "#22b8cf", "#0a1017", "#f6f9fb", "#101923"},
			required:  []string{`id: "nav-more"`, "MainButton", "BackButton", "/v1/setup/status", "/v1/system/info", "beforeunload", `"offline"`, "confirmLeave(", "nav-prefs", "skeleton(skeletonKind[path])", "tide-route-replaced", "pageName(path, resource)", "paintTitle(title)", "crumb-link", "announceRoute(", "handleMiniBack", "closeOverlaysForNavigation", `overview: "实例总览"`, `backends: "执行节点"`, `testing: "检测与测速"`, `integrations: "接入与集成"`, `report: "报告与隐私"`, `members: "成员与审计"`, "resolveAdminRoute(", "legacyAdminRoutes", `t("测试与报告")`, `"#4f46e5"`, `"#818cf8"`},
		},
		{
			name:      "assets/ui.js",
			content:   uiJS,
			forbidden: []string{"function waves(", "window.confirm"},
			required:  []string{"export function card(", "export const tag = ", "export const iconButton = ", "badge-text", "toastTones", "cell-truncate", "empty-title", "export function friendlyMessage(", "export async function copyText(", "export function confirmDialog(", "export function openModal(", "export function toggleSwitch(", "export function actionMenu(", "modal-edit-head", "modal-edit-body", "modal-edit-footer", "headerExtra", "export function retentionLabel(", "content_unparsable", "no (?:valid|usable) nodes", "max_concurrency", "max_seconds", "d.requested_seconds ?? d.requested", "single_timeout_seconds:", "export function fieldError(", "export function clearFieldErrors(", "export function validateNumbers(", "export async function confirmLeave(", "dirtyGuard", `reconciling: "核对中"`, ".inert = true", "MAX_TOASTS", "tasks_unlimited", "account already bound to Telegram", "telegram identity already bound to another account", "no failed nodes to retest"},
		},
		{
			name:      "assets/wizard.js",
			content:   wizardJS,
			forbidden: []string{"categoryColor", "window.confirm", `t("单页直测工作台")`, `show(e.message || t("无法开始测试，请检查配置。"), true)`, `show(e.message || t("预览失败，请检查输入。"), true)`},
			required:  []string{"export function launchWorkbench(", "/v1/catalog", "direct: true", "/v1/preferences", "include_regex", "exclude_regex", "protocols", "concurrency", "sort_by", "preview-drawer", "diag-card", "isItemEnabledForBackends", "shouldAttachRuleID", "syncRuleMeta", "getEffectiveDefaultID", `"connectivity.http"`, "home-quick-card", "workbench-grid", "workbench-aside", "workbench-mobile-bar", "scene-card", "custom-tabs", "syncBandwidthVisibility", "param-context-box", "openSaveRuleModal", "goToAdvancedCustomize", "toggleSwitch(", "summarizeWarnings", "summarizeRestrictions", "addressKindManual", "confirm-alerts", "ephemeral", "format-hint", "validateNumbers(root", "checkFields()", "launch-kbd", "watchActionBar(mobileBar, root)", "previewKey === configKey()", `link(t("管理后端"), "admin/backends", "chip-link")`, "{ back: [t(\"返回工作台\"), \"home\"] }", "launch-dirty-guard", "syncPreviewStale", "duration-pill", `t("清空输入")`, `t("清除文件")`},
		},
		{
			name:      "assets/reports.js",
			content:   reportsJS,
			forbidden: []string{`class: "hero"`, `class: "ocean"`, "linearGradient", "名称、项目、后端或日期", "window.confirm", "styleState.page_size !== 50", "if (styleState.hide_columns.size > 0)", "savedReport.hide_columns?.length", `t("后端总量已用 / 上限")`, `"aria-label": t("删除记录")`},
			required:  []string{"launchWorkbench(", "scrollIntoView", "taskSearchText", "当前无法加载资源用量：", "名称、项目或日期", "ephemeral-banner", "quick-launch", "guide-card", "report-customizer", "hide_columns", `Array.isArray(savedReport.hide_columns)`, `params.set("hide_columns", [...styleState.hide_columns].join(","))`, `params.set("lang", lang)`, "mask_ip", "sort_by", "/v1/preferences", "buildTextSummary", "/retest", "failed_only", "/v1/tasks/batch-delete", "effectiveDefaultID", "backend-offline-hint", "个执行后端离线", "getting-started", "Date.parse(p.started_at)", "progress-stats", "backend_runs", "quickMatch[matrixFilter]", "ghost ghost-danger", "scrollHints(", "quota-backend-card", `t("删除「{0}」", taskName(task))`, `{ back: [t("返回历史"), "history"] }`, "export function failureOwnerLabel(", "export function readableReason(", "obs-single-header", "obs-owner-badge", "proto-tag", "listDetailCell", "cell-drawer", "png-loading", "dark-canvas", "diff-summary", "visibilitychange", `t("导出 CSV")`, `t("保存后端额度")`},
		},
		{
			name:      "assets/settings.js",
			content:   settingsJS,
			forbidden: []string{`"data-color": "violet"`, `"data-color": "cyan"`, "window.confirm"},
			required:  []string{"copyText(", `"/link " + code`, "完成绑定后当前会话将失效，需重新登录。", "/v1/admin/settings", "/v1/auth/password", "admin-shell", "admin-nav", "admin-mobile-switcher", "admin-subtabs", "buildOverviewModule", "LEGACY_ADMIN_ROUTES", "commitTargets", "buildProbesTab", "/v1/admin/probes", "/v1/admin/probes/presets", "/v1/admin/probes/test", "/v1/admin/settings/report", "/v1/admin/settings/targets/test", "/v1/admin/scripts/", "settingsData.custom_probes = probes", "validateProbeRegex", "studio-tabs", "studio-url-row", "studio-tier-switcher", "openCreateAccountModal", "openResetPasswordModal", "openUserLimitsModal", "openGroupAllocationModal", "bind-steps", "toggleSwitch(", "danger-zone", "max_concurrency:", "account-section", "confirmMismatch(", "stopImmediatePropagation()", `role: "tabpanel"`, `"aria-controls": contentHost.id`, `"aria-labelledby"`, "ArrowRight", "confirmLeave(contentHost)", `new Event("tide-route-replaced")`, "openModal(", "tg-bound-card", "strength-bars", "默认时长为 15 秒"},
		},
		{
			name:      "assets/setup.js",
			content:   setupJS,
			forbidden: []string{"window.confirm", "style:"},
			required:  []string{"/v1/setup/complete", "preset-card", "retention-tile", "probe_preset_packs", "probe_preset_ids", `"aria-pressed"`, `"aria-describedby": "setup-error"`, "请输入 1–3650 之间的整数天数。"},
		},
		{
			name:     "assets/i18n.js",
			content:  i18nJS,
			required: []string{`"仅复测失败节点"`, `"批量删除"`, `"按时长持续"`, `"编辑检测目标"`, `"已切换至：{0}"`, `"跨国流媒体"`, `"实例总览"`, `"执行节点"`, `"检测与测速"`, `"接入与集成"`, `"报告与隐私"`, `"成员与审计"`, `"保存为常用方案"`, `"带宽测速时长"`, `"测试与报告"`},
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

// TestBrandIconsUseIndigo keeps the bitmap icons (favicon, touch icon, mark)
// on the 深海靛蓝 palette of mark.svg: indigo/violet, not the old teal.
func TestBrandIconsUseIndigo(t *testing.T) {
	indigo := func(name string, c color.Color) {
		t.Helper()
		r, g, b, a := c.RGBA()
		r, g, b = r>>8, g>>8, b>>8
		if a>>8 < 200 || b < g+60 || r < g {
			t.Errorf("%s: pixel rgb(%d,%d,%d) alpha %d is not the indigo brand colour", name, r, g, b, a>>8)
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
	touch := decode("touch-icon.png", read("assets/touch-icon.png"))
	if touch.Bounds().Dx() != 180 {
		t.Errorf("touch icon is %v, want 180x180", touch.Bounds())
	}
	indigo("touch-icon.png", touch.At(12, 12))
	mark := decode("mark.png", read("assets/mark.png"))
	indigo("mark.png", mark.At(32, 4))
	// favicon.ico: every entry is a PNG of the same mark.
	ico := read("assets/favicon.ico")
	if len(ico) < 6 || binary.LittleEndian.Uint16(ico[2:]) != 1 {
		t.Fatal("favicon.ico is not an icon file")
	}
	n := int(binary.LittleEndian.Uint16(ico[4:]))
	if n < 2 {
		t.Fatalf("favicon.ico has %d sizes", n)
	}
	for i := 0; i < n; i++ {
		e := ico[6+16*i:]
		size, off := binary.LittleEndian.Uint32(e[8:]), binary.LittleEndian.Uint32(e[12:])
		img := decode(fmt.Sprintf("favicon.ico#%d", i), ico[off:off+size])
		w := img.Bounds().Dx()
		indigo(fmt.Sprintf("favicon.ico %dpx", w), img.At(w/2, w/10))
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

	// Verify all embedded assets are served cleanly with CSP on root.
	for _, asset := range []string{
		"/",
		"/assets/workspace.css",
		"/assets/theme.js",
		"/assets/i18n.js",
		"/assets/ui.js",
		"/assets/wizard.js",
		"/assets/reports.js",
		"/assets/settings.js",
		"/assets/setup.js",
		"/assets/app.js",
	} {
		code, hdr, b := do("GET", asset, nil, "")
		if code != http.StatusOK || len(b) == 0 {
			t.Fatalf("GET %s: status=%d len=%d", asset, code, len(b))
		}
		if asset == "/" && !strings.Contains(hdr.Get("Content-Security-Policy"), "script-src 'self'") {
			t.Fatalf("unexpected CSP on /: %q", hdr.Get("Content-Security-Policy"))
		}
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

	// 4. Save and retrieve cross-device preferences including report_prefs.
	code, _, body = do("PUT", "/v1/preferences", map[string]any{
		"last_items": []string{"latency.tcp"},
		"report_prefs": map[string]any{
			"scale":   2,
			"theme":   "dark",
			"brand":   "MyLab",
			"sort_by": "latency_asc",
			"mask_ip": true,
		},
	}, me.CSRF)
	if code != http.StatusOK || !bytes.Contains(body, []byte(`"MyLab"`)) {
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
		"scale":        2,
		"theme":        "dark",
		"brand":        "ShioneQA",
		"sort_by":      "unlocks_desc",
		"hide_columns": []string{"protocol"},
		"mask_ip":      true,
	}, me.CSRF)
	if code != http.StatusOK || !bytes.Contains(body, []byte(`"ShioneQA"`)) {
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
}

func TestWebI18nDictionaryCompleteness(t *testing.T) {
	i18nRaw, err := files.ReadFile("assets/i18n.js")
	if err != nil {
		t.Fatalf("read assets/i18n.js: %v", err)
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
	if len(enMap) < 500 {
		t.Fatalf("parsed unexpectedly few i18n entries: %d", len(enMap))
	}

	tCallRe := regexp.MustCompile(`\b(?:t|has)\(\s*"((?:\\.|[^"\\])*)"`)
	for _, asset := range []string{
		"assets/app.js",
		"assets/ui.js",
		"assets/wizard.js",
		"assets/reports.js",
		"assets/settings.js",
		"assets/setup.js",
	} {
		raw, err := files.ReadFile(asset)
		if err != nil {
			t.Fatalf("read %s: %v", asset, err)
		}
		for _, m := range tCallRe.FindAllStringSubmatch(string(raw), -1) {
			key, err := strconv.Unquote(`"` + m[1] + `"`)
			if err != nil {
				continue
			}
			if hanRe.MatchString(key) && enMap[key] == "" {
				t.Errorf("%s uses untranslated key %q", asset, key)
			}
		}
	}

	htmlRaw, err := files.ReadFile("index.html")
	if err != nil {
		t.Fatalf("read index.html: %v", err)
	}
	htmlAttrRe := regexp.MustCompile(`data-i18n(?:-label)?="([^"]+)"`)
	for _, m := range htmlAttrRe.FindAllStringSubmatch(string(htmlRaw), -1) {
		if hanRe.MatchString(m[1]) && enMap[m[1]] == "" {
			t.Errorf("index.html uses untranslated key %q", m[1])
		}
	}
}
