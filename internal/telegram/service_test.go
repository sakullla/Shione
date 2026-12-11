package telegram

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
)

func (e *botEnv) result(taskID string) control.TaskResult {
	e.t.Helper()
	result, err := e.ctrl.Result(context.Background(), "200", taskID)
	if err != nil {
		e.t.Fatalf("result %s: %v", taskID, err)
	}
	return result
}

func nodeNames(result control.TaskResult) []string {
	names := make([]string, 0, len(result.NodeOrder))
	for _, id := range result.NodeOrder {
		names = append(names, result.NodeNames[id])
	}
	return names
}

func waitForTerminal(t *testing.T, env *botEnv, taskID string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		status, err := env.ctrl.Status(context.Background(), "200", taskID)
		if err == nil && status.State.Terminal() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("task %s did not reach a terminal state", taskID)
}

// TestFilterRefreshesSelectionBeforeRun covers R1 on the Telegram path:
// /filter re-runs the preview, /items shows the filtered selection, and
// /rule_save and /run submit the filtered node set.
func TestFilterRefreshesSelectionBeforeRun(t *testing.T) {
	env := newBotEnv(t, false)
	env.send(200, "/preview "+nativeYAML)
	env.send(200, "/backends b1")

	reply := env.send(200, "/filter exclude Excluded")
	if !strings.Contains(reply, "排除 Excluded") || !strings.Contains(reply, "节点　3 个") {
		t.Fatalf("filter reply did not re-run the preview: %q", reply)
	}
	if !strings.Contains(reply, "检测　") {
		t.Fatalf("filter reply carries no refreshed selection counts: %q", reply)
	}
	reply = env.send(200, "/items")
	if !strings.Contains(reply, "已选 5/") || !strings.Contains(reply, "🔵 连通性") {
		t.Fatalf("items screen after filter = %q", reply)
	}
	env.click(t, 200, env.api.cardAt(t, 200, 0), "🔵 连通性 4/4")
	findButton(t, env.api.cardAt(t, 200, 0), "✓ TCP 延迟")

	if reply := env.send(200, "/rule_save 过滤规则"); !strings.Contains(reply, "已保存规则") {
		t.Fatalf("rule save reply = %q", reply)
	}
	rules, err := env.ctrl.Rules(context.Background(), "200")
	if err != nil || len(rules) != 1 {
		t.Fatalf("rules = %+v err=%v", rules, err)
	}
	if joined := strings.Join(rules[0].Items, ","); !strings.Contains(joined, "latency.tcp") || !strings.Contains(joined, "bandwidth.download") {
		t.Fatalf("rule items = %v", rules[0].Items)
	}

	if reply := env.send(200, "/run"); !strings.Contains(reply, "⏳ 排队中") {
		t.Fatalf("run reply = %q", reply)
	}
	if reply := env.send(200, "/rule_run "+rules[0].ID); !strings.Contains(reply, "测试预览") {
		t.Fatalf("rule run reply = %q", reply)
	}
	env.send(200, "/run")
	tasks := env.tasks("200")
	if len(tasks) != 2 {
		t.Fatalf("tasks = %d, want 2", len(tasks))
	}
	for _, task := range tasks {
		env.dispatch(task.TaskID)
		waitForTerminal(t, env, task.TaskID)
		result := env.result(task.TaskID)
		if names := strings.Join(nodeNames(result), ","); strings.Contains(names, "Excluded Node") {
			t.Fatalf("task %s ran the excluded node: %v", task.TaskID, names)
		}
		if len(result.NodeOrder) != 3 {
			t.Fatalf("task %s nodes = %d, want 3 after filter", task.TaskID, len(result.NodeOrder))
		}
	}

	// The screen agrees with control's own preview of the same filter.
	preview, err := env.ctrl.Preview(context.Background(), "200", control.PreviewRequest{
		Input:  control.InputRequest{Kind: model.InputAuto, Value: nativeYAML},
		Filter: model.Filter{Exclude: []string{"Excluded"}}, Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if preview.Filtered != 3 || len(preview.Nodes) != 3 {
		t.Fatalf("control preview filtered=%d nodes=%d", preview.Filtered, len(preview.Nodes))
	}
}

// TestRuleSaveAllItemsPersistsConcreteItems covers an "all" selection: the rule
// must store the concrete available items, not an empty list (the screen shows
// a non-zero item count and /rule_run can reuse the rule).
func TestRuleSaveAllItemsPersistsConcreteItems(t *testing.T) {
	env := newBotEnv(t, false)
	env.send(200, nativeYAML)
	env.send(200, "/backends b1")
	if reply := env.send(200, "/items all"); !strings.Contains(reply, "已全选") {
		t.Fatalf("items all reply = %q", reply)
	}
	if reply := env.send(200, "/rule_save 全部规则"); !strings.Contains(reply, "已保存规则") {
		t.Fatalf("rule save reply = %q", reply)
	}
	rules, err := env.ctrl.Rules(context.Background(), "200")
	if err != nil || len(rules) != 1 {
		t.Fatalf("rules = %+v err=%v", rules, err)
	}
	if len(rules[0].Items) == 0 {
		t.Fatalf("rule saved an empty item list after /items all")
	}
	if reply := env.send(200, "/rule_run "+rules[0].ID); !strings.Contains(reply, "测试预览") {
		t.Fatalf("rule run reply after all-items save = %q", reply)
	}
	if reply := env.send(200, "/run"); !strings.Contains(reply, "⏳ 排队中") {
		t.Fatal(reply)
	}
}

// TestItemsPreselectMatchesSubmissionOnLimitedBackend covers the R1 failure
// boundary: availability comes from control's selection for the selected
// backend, unavailable items cannot be chosen, and the preselected screen is
// accepted by /run unchanged.
func TestItemsPreselectMatchesSubmissionOnLimitedBackend(t *testing.T) {
	env := newBotEnv(t, false)
	ctx := context.Background()
	if _, err := env.ctrl.RegisterBackend(ctx, "100", control.BackendInput{
		ID: "weak", Name: "弱后端", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{{Purpose: "latency", URL: "http://127.0.0.1:9"}},
	}); err != nil {
		t.Fatal(err)
	}
	env.send(200, nativeYAML)
	if reply := env.send(200, "/backends weak"); !strings.Contains(reply, "已选后端：弱后端") {
		t.Fatalf("backends reply = %q", reply)
	}

	reply := env.send(200, "/items")
	if !strings.Contains(reply, "已选 3/4") || !strings.Contains(reply, "⚠️ 不可用") {
		t.Fatalf("limited backend items card = %q", reply)
	}
	if strings.Contains(reply, "🩵 带宽") || strings.Contains(reply, "🟠 流媒体与 AI") {
		t.Fatalf("items screen preselects categories outside backend capability:\n%s", reply)
	}
	env.click(t, 200, env.api.cardAt(t, 200, 0), "🔵 连通性 3/4")
	findButton(t, env.api.cardAt(t, 200, 0), "✓ TCP 延迟")
	if reply := env.send(200, "/items bandwidth.download"); !strings.Contains(reply, "不可用") {
		t.Fatalf("unavailable item was selectable: %q", reply)
	}
	env.send(200, "/params timeout=60 single=10")
	if reply := env.send(200, "/run"); !strings.Contains(reply, "⏳ 排队中") {
		t.Fatalf("run with the preselected screen = %q", reply)
	}
	first := env.tasks("200")[0]
	env.dispatch(first.TaskID)
	waitForTerminal(t, env, first.TaskID)
	if selected := strings.Join(env.result(first.TaskID).SelectedItems, ","); strings.Contains(selected, "bandwidth.download") {
		t.Fatalf("unavailable item was submitted: %v", selected)
	}
}

// TestBackendAddServiceEnablesServiceItems covers R2: an administrator can
// configure service targets through /backend_add, and the service items
// (including Netflix) become selectable and runnable for the tester.
func TestBackendAddServiceEnablesServiceItems(t *testing.T) {
	env := newBotEnv(t, false)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"promotion_enabled":true,"country":"US"}`)
	}))
	t.Cleanup(target.Close)

	if reply := env.send(100, "/backend_add svc 服务 local latency=http://127.0.0.1:9 service="+target.URL); !strings.Contains(reply, "<code>svc</code> 已注册") {
		t.Fatalf("service backend add reply = %q", reply)
	}
	env.send(100, "/backends")
	if reply := env.send(100, "/backends"); !strings.Contains(reply, "服务\u3000") {
		t.Fatalf("service backend not registered: %q", reply)
	}
	findButton(t, env.api.cardAt(t, 100, 0), "○ 服务")
	env.send(200, nativeYAML)
	if reply := env.send(200, "/backends svc"); !strings.Contains(reply, "已选后端：服务") {
		t.Fatalf("backends reply = %q", reply)
	}
	reply := env.send(200, "/items")
	if !strings.Contains(reply, "🟠 流媒体与 AI") {
		t.Fatalf("service category not offered after service target was added: %q", reply)
	}
	env.click(t, 200, env.api.cardAt(t, 200, 0), "🟠 流媒体与 AI 0/12")
	findButton(t, env.api.cardAt(t, 200, 0), "○ Netflix")

	if reply := env.send(200, "/items latency.tcp,service.netflix"); !strings.Contains(reply, "已选 2 项") {
		t.Fatalf("explicit service selection = %q", reply)
	}
	if reply := env.send(200, "/run"); !strings.Contains(reply, "⏳ 排队中") {
		t.Fatalf("run with service item = %q", reply)
	}
	task := env.tasks("200")[0]
	env.dispatch(task.TaskID)
	waitForTerminal(t, env, task.TaskID)
	result := env.result(task.TaskID)
	if strings.Join(result.SelectedItems, ",") != "latency.tcp,service.netflix" {
		t.Fatalf("service task items = %v", result.SelectedItems)
	}
	if len(result.Backends) != 1 || result.Backends[0] != "svc" {
		t.Fatalf("service task backends = %v", result.Backends)
	}
	netflix, ok := result.Find(result.NodeOrder[0], engine.ServiceNetflix, "svc")
	// The fake executor returns numeric measurements; only the item binding
	// and status are asserted here.
	if !ok || netflix.Status != model.StatusUnknown || netflix.HasValue {
		t.Fatalf("netflix measurement = %+v", netflix)
	}
}

// TestBackendAddServiceTargets covers the /backend_add target syntax.
func TestBackendAddServiceTargets(t *testing.T) {
	env := newBotEnv(t, false)
	ctx := context.Background()
	base := "http://127.0.0.1:9"
	if reply := env.send(100, "/backend_add svc-all 全服务 local service="+base); !strings.Contains(reply, "已注册") {
		t.Fatalf("service= reply = %q", reply)
	}
	if reply := env.send(100, "/backend_add svc-nf 网飞 local latency="+base+" service.netflix "+base); !strings.Contains(reply, "已注册") {
		t.Fatalf("service.netflix reply = %q", reply)
	}
	if reply := env.send(100, "/backend_add svc-yt y local service."+engine.ServiceYouTube+"="+base); !strings.Contains(reply, "已注册") {
		t.Fatalf("service.<item> reply = %q", reply)
	}
	if reply := env.send(100, "/backend_add svc-dl d local download="+base+" size=2048 header=\"X-A: b\""); !strings.Contains(reply, "已注册") {
		t.Fatalf("download modifiers reply = %q", reply)
	}
	if reply := env.send(100, "/backend_add bad local latency="+base+" size=abc"); !strings.Contains(reply, "size") {
		t.Fatalf("bad size accepted: %q", reply)
	}
	if reply := env.send(100, "/backend_add bad local size=10"); !strings.Contains(reply, "必须跟在目标之后") {
		t.Fatalf("orphan modifier accepted: %q", reply)
	}

	expect := func(backend string, enabled map[string]bool) {
		t.Helper()
		preview, err := env.ctrl.Preview(ctx, "200", control.PreviewRequest{
			Input: control.InputRequest{Kind: model.InputAuto, Value: nativeYAML}, Backends: []string{backend},
		})
		if err != nil {
			t.Fatalf("preview %s: %v", backend, err)
		}
		for id, want := range enabled {
			item, ok := preview.Selection.Item(id)
			if !ok || item.Enabled != want {
				t.Fatalf("%s item %s enabled=%v, want %v", backend, id, item.Enabled, want)
			}
		}
	}
	expect("svc-all", map[string]bool{engine.ServiceNetflix: true, engine.ServiceClaude: true, engine.ServiceWiki: true})
	expect("svc-nf", map[string]bool{engine.ServiceNetflix: true, engine.ServiceYouTube: false})
	expect("svc-yt", map[string]bool{engine.ServiceYouTube: true, engine.ServiceNetflix: false})
	preview, err := env.ctrl.Preview(ctx, "200", control.PreviewRequest{
		Input: control.InputRequest{Kind: model.InputAuto, Value: nativeYAML}, Backends: []string{"svc-dl"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if item, ok := preview.Selection.Item(engine.ItemDownload); !ok || !item.Enabled {
		t.Fatalf("download target with modifiers not enabled: %+v", item)
	}
}

// TestAutoReportIsSentOncePerTask proves duplicate watchers deliver the
// automatic report once per task.
func TestAutoReportIsSentOncePerTask(t *testing.T) {
	env := newBotEnv(t, true)
	env.send(200, nativeYAML)
	env.send(200, "/items latency.tcp")
	env.send(200, "/backends b1")
	env.send(200, "/run")
	taskID := env.tasks("200")[0].TaskID
	env.bot.drain(context.Background())
	env.bot.drain(context.Background())
	env.dispatch(taskID)
	waitForTerminal(t, env, taskID)
	deadline := time.Now().Add(3 * time.Second)
	for env.api.photoCount() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	if got := env.api.photoCount(); got != 1 {
		t.Fatalf("automatic report photos = %d, want 1", got)
	}
}

// TestParamsShowsEffectiveSpeedAndLimit covers R16 in Telegram: /params shows
// the effective default and limit of the selected backends, refuses a value
// above the limit and a preview against a lowered limit names the backend.
func TestParamsShowsEffectiveSpeedAndLimit(t *testing.T) {
	env := newBotEnv(t, false)
	ctx := context.Background()
	if reply := env.send(200, "/params"); !strings.Contains(reply, "下载 默认 15s") || !strings.Contains(reply, "上限\u3000下载 不限 · 上传 不限") {
		t.Fatalf("unconfigured /params = %q", reply)
	}
	if _, err := env.ctrl.SaveSpeed(ctx, "100", control.SpeedLimits{DefaultDownloadSeconds: 5}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.RegisterBackend(ctx, "100", control.BackendInput{
		ID: "b1", Name: "本地", Kind: model.BackendLocal, State: model.BackendOnline,
		SpeedLimits: &control.SpeedLimits{MaxDownloadSeconds: 15},
	}); err != nil {
		t.Fatal(err)
	}
	reply := env.send(200, "/params")
	if !strings.Contains(reply, "下载 默认 5s") || !strings.Contains(reply, "上限\u3000下载 15s · 上传 不限") {
		t.Fatalf("configured /params = %q", reply)
	}
	if reply := env.send(200, "/params download=30"); !strings.Contains(reply, "下载时长不能超过 15s") || !strings.Contains(reply, "本地") {
		t.Fatalf("over-limit /params = %q", reply)
	}
	if reply := env.send(200, "/params download=12"); !strings.Contains(reply, "下载 12s") {
		t.Fatalf("within-limit /params = %q", reply)
	}
	// The limit drops below the stored value before the preview: the preview
	// is refused and names the backend and its limit.
	if _, err := env.ctrl.RegisterBackend(ctx, "100", control.BackendInput{
		ID: "b1", Name: "本地", Kind: model.BackendLocal, State: model.BackendOnline,
		SpeedLimits: &control.SpeedLimits{MaxDownloadSeconds: 8},
	}); err != nil {
		t.Fatal(err)
	}
	reply = env.send(200, nativeYAML)
	if !strings.Contains(reply, "下载时长 12s 超过后端 本地 的上限 8s") {
		t.Fatalf("over-limit preview = %q", reply)
	}
}

// TestRunRepreviewsWhenDurationMeaningChanges covers R16 on /run: an empty
// duration (each backend's effective default) and an explicit value equal to
// the engine default are different requests, so switching between them after
// the preview must not reuse the old draft.
func TestRunRepreviewsWhenDurationMeaningChanges(t *testing.T) {
	env := newBotEnv(t, false)
	ctx := context.Background()
	if _, err := env.ctrl.SaveSpeed(ctx, "100", control.SpeedLimits{DefaultDownloadSeconds: 5}); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	run := func(want int) {
		t.Helper()
		if reply := env.send(200, "/run"); !strings.Contains(reply, "⏳ 排队中") {
			t.Fatalf("run reply = %q", reply)
		}
		var created []string
		for _, task := range env.tasks("200") {
			if !seen[task.TaskID] {
				seen[task.TaskID] = true
				created = append(created, task.TaskID)
			}
		}
		if len(created) != 1 {
			t.Fatalf("new tasks = %v, want one", created)
		}
		if got := env.result(created[0]).BackendSpeed["b1"]; got.DownloadSeconds != want {
			t.Fatalf("frozen speed = %+v, want download %d", got, want)
		}
	}

	// Previewed with the default (5), then an explicit 10 before /run.
	if reply := env.send(200, "/preview "+nativeYAML); !strings.Contains(reply, "测试预览") {
		t.Fatalf("preview reply = %q", reply)
	}
	env.send(200, "/params download=10")
	run(10)

	// Previewed with an explicit 10, then back to the default before /run.
	env.send(200, "/params download=10")
	if reply := env.send(200, "/preview "+nativeYAML); !strings.Contains(reply, "测试预览") {
		t.Fatalf("preview reply = %q", reply)
	}
	env.send(200, "/params download=0")
	run(5)
}

// TestRunRefusesParamsChangedAfterInputlessPreview: a retest draft has no
// input to preview again, so /params changed after it must not be silently
// ignored by /run; restoring the previewed values lets it run.
func TestRunRefusesParamsChangedAfterInputlessPreview(t *testing.T) {
	env := newBotEnv(t, false)
	env.send(200, "/preview "+nativeYAML)
	env.send(200, "/params download=6")
	if reply := env.send(200, "/run"); !strings.Contains(reply, "⏳ 排队中") {
		t.Fatalf("run reply = %q", reply)
	}
	first := env.tasks("200")[0]
	// Load an inputless preview draft via RetestPreview directly (the same state
	// reached when a blocked retest falls back to the confirmation card).
	l, err := env.bot.reuseOrigin(context.Background(), &session{Actor: "200", TGID: 200, ChatID: 200}, "", first.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	p, err := env.ctrl.RetestPreview(context.Background(), "200", first.TaskID, l)
	if err != nil {
		t.Fatal(err)
	}
	s, err := env.bot.loadSession(context.Background(), "200", 200, l)
	if err != nil {
		t.Fatal(err)
	}
	s.Launch = l
	s.Key = l
	if err := env.bot.acceptPreview(context.Background(), s, p); err != nil {
		t.Fatal(err)
	}
	if err := env.bot.saveSession(context.Background(), s, true); err != nil {
		t.Fatal(err)
	}
	env.send(200, "/params download=9")
	if reply := env.send(200, "/run"); !strings.Contains(reply, "预览后修改了参数") {
		t.Fatalf("run with changed params = %q", reply)
	}
	if n := len(env.tasks("200")); n != 1 {
		t.Fatalf("tasks after refused run = %d, want 1", n)
	}
	env.send(200, "/params download=6")
	if reply := env.send(200, "/run"); !strings.Contains(reply, "⏳ 排队中") {
		t.Fatalf("run with restored params = %q", reply)
	}
	tasks := env.tasks("200")
	if len(tasks) != 2 {
		t.Fatalf("tasks = %d, want 2", len(tasks))
	}
	for _, task := range tasks {
		if got := env.result(task.TaskID).BackendSpeed["b1"]; got.DownloadSeconds != 6 {
			t.Fatalf("task %s frozen speed = %+v, want download 6", task.TaskID, got)
		}
	}
}
