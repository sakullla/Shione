package telegram

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
)

const koipyYAML = `proxies:
  - {name: "香港 01", type: socks5, server: 127.0.0.1, port: 1080}
  - {name: "日本 02 过期", type: socks5, server: 127.0.0.1, port: 1081}
  - {name: "hk 03", type: socks5, server: 127.0.0.1, port: 1082}
  - {name: "美国 04", type: socks5, server: 127.0.0.1, port: 1083}
  - {name: "日本 05 剩余流量", type: socks5, server: 127.0.0.1, port: 1084}
  - {name: "日本 06", type: socks5, server: 127.0.0.1, port: 1085}
`

func koipySubscription(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/yaml")
		_, _ = io.WriteString(w, koipyYAML)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/sub"
}

// lastTask returns the only task of user 200 with its backends and node
// names.
func (e *botEnv) lastTask(t *testing.T) (model.TaskStatus, []string) {
	t.Helper()
	tasks := e.tasks("200")
	if len(tasks) != 1 {
		t.Fatalf("tasks = %d, want 1", len(tasks))
	}
	res, err := e.ctrl.Result(context.Background(), "200", tasks[0].TaskID)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, key := range res.NodeOrder {
		names = append(names, res.NodeNames[key])
	}
	task := tasks[0]
	task.Backends = res.Backends
	return task, names
}

func registerBackend(t *testing.T, e *botEnv, id, name string, hidden bool) {
	t.Helper()
	in := control.BackendInput{
		ID: id, Name: name, Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{
			{Purpose: "latency", URL: "http://127.0.0.1:9"},
			{Purpose: "download", URL: "http://127.0.0.1:9/file", SizeBytes: 1024},
		},
	}
	if hidden {
		in.Hidden = &hidden
	}
	if _, err := e.ctrl.RegisterBackend(context.Background(), "100", in); err != nil {
		t.Fatal(err)
	}
}

func TestParseTestArgsKoipyForms(t *testing.T) {
	isPreset := func(s string) bool { return s == "常用" }
	cases := []struct {
		name, query, args       string
		source                  testSource
		input, preset, inc, exc string
	}{
		{name: "subscription with filters", args: "https://sub.example 香港|日本 过期|剩余", input: "https://sub.example", inc: "(?i)香港|日本", exc: "(?i)过期|剩余"},
		{name: "reply placeholder", args: "x HK", source: sourceReply, inc: "(?i)HK"},
		{name: "file placeholder only exclude", args: "x * 过期", source: sourceFile, exc: "(?i)过期"},
		{name: "explicit url beats reply", args: "https://sub.example HK", source: sourceReply, input: "https://sub.example", inc: "(?i)HK"},
		{name: "preset kept", args: "#fast https://sub.example JP", input: "https://sub.example", preset: "fast", inc: "(?i)JP"},
		{name: "bare rule name", args: "常用 https://sub.example", input: "https://sub.example", preset: "常用"},
		{name: "pasted node text", args: "proxies:\n  - {name: a}", input: "proxies:\n  - {name: a}"},
		{name: "query filters", query: "include=HK&exclude=%E8%BF%87%E6%9C%9F", args: "https://sub.example", input: "https://sub.example", inc: "(?i)HK", exc: "(?i)过期"},
		{name: "positional beats query", query: "include=HK", args: "https://sub.example JP", input: "https://sub.example", inc: "(?i)JP"},
		{name: "already case-insensitive", args: "https://sub.example (?i)hk", input: "https://sub.example", inc: "(?i)hk"},
	}
	for _, tc := range cases {
		got, err := parseTestArgs(langZH, tc.query, tc.args, tc.source, isPreset)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		ov := got.Launch.Overrides
		if got.Input != tc.input || got.Launch.Preset != tc.preset || ov.Include != tc.inc || ov.Exclude != tc.exc {
			t.Fatalf("%s: got input=%q preset=%q inc=%q exc=%q", tc.name, got.Input, got.Launch.Preset, ov.Include, ov.Exclude)
		}
	}

	got, err := parseTestArgs(langZH, "s=a,B&slave=c&sg=a&sort=HTTP降序&d=10&t=4&foo=1", "https://sub.example", sourceNone, nil)
	if err != nil {
		t.Fatal(err)
	}
	ov := got.Launch.Overrides
	if !slices.Equal(ov.Backends, []string{"a", "B", "c"}) || ov.SortBy != model.SortLatencyAsc || ov.Duration != 10 || ov.Thread != 4 {
		t.Fatalf("query overrides = %+v", ov)
	}
	notes := strings.Join(got.Launch.Notes, "\n")
	if !strings.Contains(notes, "foo") || !strings.Contains(notes, "HTTP降序") {
		t.Fatalf("notes = %q", notes)
	}
	for sortName, want := range map[string]string{"订阅原序": model.SortOriginal, "o": model.SortOriginal, "h": model.SortLatencyAsc, "RTT升序": model.SortLatencyAsc, "平均速度降序": model.SortDownloadDesc, "最大速度降序": model.SortDownloadDesc} {
		if got, approx, ok := koipySort(sortName); !ok || approx || got != want {
			t.Fatalf("sort %q = %q approx=%v ok=%v", sortName, got, approx, ok)
		}
	}
	for _, bad := range []struct{ query, args string }{
		{"", "https://sub.example (abc"},
		{"exclude=[", "https://sub.example"},
		{"sort=随便", "https://sub.example"},
		{"d=abc", "https://sub.example"},
	} {
		if _, err := parseTestArgs(langZH, bad.query, bad.args, sourceNone, nil); err == nil {
			t.Fatalf("%q %q: want error", bad.query, bad.args)
		}
	}

	for _, tc := range []struct{ text, cmd, query, mention, args string }{
		{"/test?s=a,b&include=HK@ShioneBot https://x", "test", "s=a,b&include=HK", "ShioneBot", "https://x"},
		{"/test@ShioneBot?s=a x", "test", "s=a", "ShioneBot", "x"},
		{"/TEST #fast url", "test", "", "", "#fast url"},
		{"/test?include=a@b.c", "test", "include=a@b.c", "", ""},
	} {
		cmd, query, mention, args := splitCommandQuery(tc.text)
		if cmd != tc.cmd || query != tc.query || mention != tc.mention || args != tc.args {
			t.Fatalf("%q: got %q %q %q %q", tc.text, cmd, query, mention, args)
		}
	}
}

func TestKoipyTestCommandFiltersAndBackends(t *testing.T) {
	ctx := context.Background()
	sub := koipySubscription(t)

	t.Run("positional filters", func(t *testing.T) {
		e := newBotEnv(t, false)
		reply := e.send(200, "/test "+sub+" 香港|日本 过期|剩余")
		if !strings.Contains(reply, "排队中") {
			t.Fatalf("reply = %q", reply)
		}
		_, names := e.lastTask(t)
		if !slices.Equal(names, []string{"香港 01", "日本 06"}) {
			t.Fatalf("nodes = %v", names)
		}
		if strings.Contains(e.api.allMessages(), "sub?") {
			t.Fatal("subscription link leaked")
		}
	})

	t.Run("reply with placeholder", func(t *testing.T) {
		e := newBotEnv(t, false)
		msg := &Message{MessageID: 2, From: &User{ID: 200}, Chat: Chat{ID: 200, Type: "private"}, Text: "/test x HK",
			ReplyTo: &Message{MessageID: 1, From: &User{ID: 200}, Chat: Chat{ID: 200, Type: "private"}, Text: sub}}
		if err := e.bot.HandleUpdate(ctx, Update{Message: msg}); err != nil {
			t.Fatal(err)
		}
		_, names := e.lastTask(t)
		if !slices.Equal(names, []string{"hk 03"}) {
			t.Fatalf("nodes = %v", names)
		}
	})

	t.Run("query selects backend without picker", func(t *testing.T) {
		e := newBotEnv(t, false)
		registerBackend(t, e, "my-home", "家宽", false)
		reply := e.send(200, "/test?s=my-home&include=HK&sort=h "+sub)
		if !strings.Contains(reply, "排队中") || strings.Contains(reply, "已选") {
			t.Fatalf("reply = %q", reply)
		}
		task, names := e.lastTask(t)
		if !slices.Equal(task.Backends, []string{"my-home"}) {
			t.Fatalf("backends = %v", task.Backends)
		}
		if !slices.Equal(names, []string{"hk 03"}) {
			t.Fatalf("nodes = %v", names)
		}
		// The same backend by name (case-insensitive) in the bot-mention form.
		e2 := newBotEnv(t, false)
		registerBackend(t, e2, "my-home", "Home", false)
		e2.send(200, "/test?slave=HOME@ShioneBot "+sub)
		if task, _ := e2.lastTask(t); !slices.Equal(task.Backends, []string{"my-home"}) {
			t.Fatalf("backends by name = %v", task.Backends)
		}
	})

	t.Run("preset form still works", func(t *testing.T) {
		e := newBotEnv(t, false)
		e.send(200, "/test #fast "+sub+" 日本")
		task, names := e.lastTask(t)
		if !slices.Equal(names, []string{"日本 02 过期", "日本 05 剩余流量", "日本 06"}) {
			t.Fatalf("nodes = %v", names)
		}
		if len(task.Backends) != 1 {
			t.Fatalf("backends = %v", task.Backends)
		}
	})

	t.Run("errors", func(t *testing.T) {
		e := newBotEnv(t, false)
		registerBackend(t, e, "b-hidden", "隐藏机", true)
		if reply := e.send(200, "/test "+sub+" (香港"); !strings.Contains(reply, "无效的筛选正则") {
			t.Fatalf("invalid regex reply = %q", reply)
		}
		if reply := e.send(200, "/test?exclude=[ "+sub); !strings.Contains(reply, "无效的筛选正则") {
			t.Fatalf("invalid query regex reply = %q", reply)
		}
		if reply := e.send(200, "/test "+sub+" 新加坡"); !strings.Contains(reply, "筛选") {
			t.Fatalf("zero-node reply = %q", reply)
		}
		// A hidden backend is unknown to an ordinary user.
		if reply := e.send(200, "/test?s=b-hidden "+sub); !strings.Contains(reply, "未知后端") {
			t.Fatalf("hidden backend reply = %q", reply)
		}
		// More explicit backends than the limit are refused.
		registerBackend(t, e, "b2", "二号", false)
		if reply := e.send(200, "/test?s=b1,b2 "+sub); !strings.Contains(reply, "最多 1 个后端") {
			t.Fatalf("too many backends reply = %q", reply)
		}
		if tasks := e.tasks("200"); len(tasks) != 0 {
			t.Fatalf("rejected commands created tasks: %d", len(tasks))
		}
		if reply := e.send(200, "/test?s=b1&foo=1 "+sub); !strings.Contains(e.api.allMessages(), "已忽略未知参数") || !strings.Contains(reply, "排队中") {
			t.Fatalf("unknown key reply = %q", reply)
		}
	})
}

func TestKoipyGroupTestUsesSameParser(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	setupGroup(t, e)
	sub := koipySubscription(t)
	msg := &Message{From: &User{ID: 200}, MessageID: 70, Chat: Chat{ID: -10001, Type: "supergroup"}, ThreadID: 71,
		Text:    "/test?sort=o@TestBot #speed x 日本 过期",
		ReplyTo: &Message{From: &User{ID: 200}, MessageID: 69, Chat: Chat{ID: -10001, Type: "supergroup"}, ThreadID: 71, Text: sub}}
	if err := e.bot.HandleUpdate(ctx, Update{Message: msg}); err != nil {
		t.Fatal(err)
	}
	// Group quota restricts metered speed; card falls back cleanly with the
	// parsed filters intact so the initiator can switch to personal quota in place.
	card := e.api.cardAt(t, -10001, 71)
	if !strings.Contains(card.Text, "群测试就绪") || !strings.Contains(card.Text, "筛选后 2 个") {
		t.Fatalf("koipy fallback confirm card = %q", card.Text)
	}
	e.click(t, 200, card, lblAdjust)
	e.click(t, 200, e.api.cardAt(t, -10001, 71), "💳 切到个人额度")
	e.click(t, 200, e.api.cardAt(t, -10001, 71), lblBackConfirm)
	e.click(t, 200, e.api.cardAt(t, -10001, 71), lblLaunch)
	task, names := e.lastTask(t)
	if !slices.Equal(names, []string{"日本 05 剩余流量", "日本 06"}) {
		t.Fatalf("nodes = %v", names)
	}
	if task.GroupID != "" {
		t.Fatalf("personal quota task in group scope: %q", task.GroupID)
	}

	bad := &Message{From: &User{ID: 200}, MessageID: 72, Chat: Chat{ID: -10001, Type: "supergroup"}, ThreadID: 73, Text: "/test@TestBot " + sub + " (bad"}
	if err := e.bot.HandleUpdate(ctx, Update{Message: bad}); err != nil {
		t.Fatal(err)
	}
	if got := e.api.cardAt(t, -10001, 73).Text; !strings.Contains(got, "无效的筛选正则") {
		t.Fatalf("group invalid regex reply = %q", got)
	}
}

func TestBackendKeyboardHiddenAndLimit(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	registerBackend(t, e, "b2", "二号", false)
	registerBackend(t, e, "b3", "三号", false)
	registerBackend(t, e, "b-hidden", "隐藏机", true)

	e.send(200, "/preview "+nativeYAML)
	e.click(t, 200, e.api.cardAt(t, 200, 0), "🖥 执行后端")
	card := e.api.cardAt(t, 200, 0)
	if strings.Contains(card.Text, "隐藏机") {
		t.Fatalf("hidden backend listed: %q", card.Text)
	}
	if !strings.Contains(card.Text, "最多 1 个后端") || !strings.Contains(card.Text, "已选 0/3") {
		t.Fatalf("backend card = %q", card.Text)
	}
	findButton(t, card, "○ 本地")
	// Administrators still see (and may pick) the hidden backend, marked.
	e.send(100, "/backends")
	if admin := e.api.cardAt(t, 100, 0).Text; !strings.Contains(admin, "隐藏机") || !strings.Contains(admin, "已隐藏") {
		t.Fatalf("admin backend card = %q", admin)
	}

	// N=1: picking a backend selects it; picking another replaces the selection.
	e.click(t, 200, card, "○ 本地")
	card = e.api.cardAt(t, 200, 0)
	findButton(t, card, "✓ 本地")
	e.click(t, 200, card, "○ 二号")
	card = e.api.cardAt(t, 200, 0)
	findButton(t, card, "✓ 二号")
	findButton(t, card, "○ 本地")

	// A button for a backend hidden after the card was drawn is refused.
	stale := card
	registerBackend(t, e, "b3", "三号", true)
	e.click(t, 200, stale, "○ 三号")
	if toast := e.api.toasts[len(e.api.toasts)-1]; !strings.Contains(toast, "不可用") {
		t.Fatalf("hidden pick toast = %q", toast)
	}
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblDone)
	if reply := e.send(200, "/run"); !strings.Contains(reply, "排队中") {
		t.Fatalf("run reply = %q\n%s", reply, e.api.allMessages())
	}
	task, _ := e.lastTask(t)
	if !slices.Equal(task.Backends, []string{"b2"}) {
		t.Fatalf("submitted backends = %v", task.Backends)
	}

	// N=2: a third backend is refused instead of replacing.
	e2 := newBotEnv(t, false)
	registerBackend(t, e2, "b2", "二号", false)
	registerBackend(t, e2, "b3", "三号", false)
	if _, err := e2.ctrl.SaveTaskSettings(ctx, "100", control.TaskSettings{MaxBackends: 2}); err != nil {
		t.Fatal(err)
	}
	e2.send(200, "/preview "+nativeYAML)
	e2.click(t, 200, e2.api.cardAt(t, 200, 0), "🖥 执行后端")
	e2.click(t, 200, e2.api.cardAt(t, 200, 0), "○ 本地")
	e2.click(t, 200, e2.api.cardAt(t, 200, 0), "○ 二号")
	card = e2.api.cardAt(t, 200, 0)
	findButton(t, card, "✓ 本地")
	findButton(t, card, "✓ 二号")
	e2.click(t, 200, card, "○ 三号")
	if toast := e2.api.toasts[len(e2.api.toasts)-1]; !strings.Contains(toast, "最多 2 个后端") {
		t.Fatalf("limit toast = %q", toast)
	}
	if reply := e2.send(200, "/backends b1,b2,b3"); !strings.Contains(reply, "最多 2 个后端") {
		t.Fatalf("/backends over limit = %q", reply)
	}
}

func TestDirectLaunchClampsRememberedBackends(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	registerBackend(t, e, "b2", "二号", false)
	if _, err := e.ctrl.SaveTaskSettings(ctx, "100", control.TaskSettings{MaxBackends: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ctrl.SaveUserPreferences(ctx, "200", control.UserPreferences{DefaultBackends: []string{"b2", "b1"}}); err != nil {
		t.Fatal(err)
	}
	// The administrator lowers the limit after the preference was saved.
	if _, err := e.ctrl.SaveTaskSettings(ctx, "100", control.TaskSettings{MaxBackends: 1}); err != nil {
		t.Fatal(err)
	}
	if reply := e.send(200, "/test "+nativeYAML); !strings.Contains(reply, "排队中") {
		t.Fatalf("reply = %q", reply)
	}
	task, _ := e.lastTask(t)
	if !slices.Equal(task.Backends, []string{"b2"}) {
		t.Fatalf("backends = %v", task.Backends)
	}
}

func TestProgressTextUsesBackendUnits(t *testing.T) {
	status := model.TaskStatus{
		State:        model.TaskRunning,
		Backends:     []string{"b1", "b2"},
		BackendNames: map[string]string{"b1": "本地", "b2": "香港"},
		Progress:     model.Progress{Total: 8, Done: 3, Failed: 1, NodesDone: 1, NodesTotal: 2},
		BackendProgress: map[string]model.BackendProgress{
			"b1": {Total: 4, Done: 3, Failed: 1, NodesDone: 2, NodesTotal: 2},
			"b2": {Total: 4, NodesTotal: 2},
		},
	}
	view := control.TaskStatusView{TaskStatus: status, BackendRuns: []control.BackendRun{
		{BackendID: "b1", State: control.RunCompleted},
		{BackendID: "b2", State: control.RunFailed, Failure: &model.Failure{Message: "context deadline exceeded"}},
	}}
	zh := liveStatusView(langZH, view, status.UpdatedAt)
	for _, want := range []string{"节点 1/2", "检测项 4/8", "本地 · 🟢 已完成 · 检测项 4/4 · 节点 2/2", "香港 · 🔴 失败 · 检测项 0/4 · 节点 0/2"} {
		if !strings.Contains(zh, want) {
			t.Fatalf("zh progress missing %q:\n%s", want, zh)
		}
	}
	en := liveStatusView(langEN, view, status.UpdatedAt)
	if !strings.Contains(en, "Tests 4/8") || !strings.Contains(en, "Tests 4/4 · Nodes 2/2") || hasHan(strings.ReplaceAll(strings.ReplaceAll(en, "本地", ""), "香港", "")) {
		t.Fatalf("en progress:\n%s", en)
	}
	detail := formatStatusView(langZH, view)
	if !strings.Contains(detail, "检测项　4/8 · 节点 1/2") {
		t.Fatalf("status detail:\n%s", detail)
	}
}
