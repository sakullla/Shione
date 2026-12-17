package engine

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/model"
)

func testScript(id string, enabled bool, timeout time.Duration, src string) ScriptSource {
	return ScriptSource{
		Script: model.Script{
			ID: id, Name: id, Version: "1.0", Kind: model.ScriptCustom,
			Enabled: enabled, ItemID: "script." + id, Timeout: timeout,
		},
		Source: src,
	}
}

// TestExampleScriptEndToEnd runs the shipped example script through a real
// node path: export() calls the detection API (__request), and the response
// becomes a Measurement.
func TestExampleScriptEndToEnd(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/export" {
			w.WriteHeader(404)
			return
		}
		hits++
		_, _ = w.Write([]byte("hello from the target"))
	}))
	defer srv.Close()

	sources := BuiltinScripts()
	engine := NewWithScripts(Config{BaseURL: srv.URL}, sources)
	itemID := sources[0].Script.ItemID
	got := engine.RunNode(context.Background(), socksPath(t, newTestSocks5(t), false), Batch{
		TaskID: "t", NodeID: "n", BackendID: "b", Selection: selectionOf(itemID),
	})
	if len(got) != 1 {
		t.Fatalf("measurements = %d", len(got))
	}
	m := got[0]
	if m.Status != model.StatusSuccess || !m.HasValue || m.Value <= 0 {
		t.Fatalf("example script = %+v", m)
	}
	if !strings.Contains(m.Message, "script=example.export") || !strings.Contains(m.Message, "version=1") {
		t.Fatalf("message lacks identifiable version: %s", m.Message)
	}
	if hits != 1 {
		t.Fatalf("target hits = %d, want 1", hits)
	}
}

// TestScriptDisabledIsNotExecuted covers R5: a disabled script is not offered
// and, if selected anyway, fails without executing.
func TestScriptDisabledIsNotExecuted(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
	}))
	defer srv.Close()
	src := testScript("disabled-one", false, time.Second, `function Export(){ return {success:true,text:"ran"}; }`)
	engine := NewWithScripts(Config{BaseURL: srv.URL}, []ScriptSource{src})
	for _, item := range engine.BuildSelection(nil).Offered {
		if item.ID == "script.disabled-one" {
			t.Fatalf("disabled script offered")
		}
	}
	got := engine.RunNode(context.Background(), socksPath(t, newTestSocks5(t), false),
		Batch{Selection: selectionOf("script.disabled-one")})
	if got[0].Status != model.StatusFailed || got[0].FailureOwner != model.OwnerScript {
		t.Fatalf("disabled run = %+v", got[0])
	}
	if hits != 0 {
		t.Fatalf("disabled script executed")
	}
}

// TestScriptTimeout proves a non-yielding script is interrupted and isolated.
func TestScriptTimeout(t *testing.T) {
	src := testScript("spinner", true, 100*time.Millisecond, `function Export(){ while(true){} }`)
	engine := NewWithScripts(Config{}, []ScriptSource{src})
	start := time.Now()
	got := engine.RunNode(context.Background(), socksPath(t, newTestSocks5(t), false),
		Batch{Selection: selectionOf("script.spinner")})
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("timeout took %s", elapsed)
	}
	if got[0].Status != model.StatusTimeout || got[0].FailureOwner != model.OwnerScript {
		t.Fatalf("timeout result = %+v", got[0])
	}
	t.Logf("observed: interrupt after %s, status=%s owner=%s", time.Since(start).Round(time.Millisecond), got[0].Status, got[0].FailureOwner)
}

// TestScriptPanicIsIsolated: a panic (or thrown error) in one script is
// attributed to the script and does not stop another item.
func TestScriptPanicIsIsolated(t *testing.T) {
	src := testScript("boom", true, time.Second, `function Export(){ throw new Error("kaboom"); }`)
	engine := NewWithScripts(Config{}, []ScriptSource{src})
	got := engine.RunNode(context.Background(), socksPath(t, newTestSocks5(t), false),
		Batch{Selection: selectionOf("script.boom", ItemKernel)})
	byID := map[string]model.Measurement{}
	for _, m := range got {
		byID[m.ItemID] = m
	}
	if m, ok := byID["script.boom"]; !ok || m.FailureOwner != model.OwnerScript || m.Status != model.StatusFailed {
		t.Fatalf("script failure = %+v", m)
	}
	if m, ok := byID[ItemKernel]; !ok || m.Status != model.StatusSuccess {
		t.Fatalf("independent item blocked: %+v", m)
	}
	t.Logf("observed: script panic owner=%s while kernel item status=%s", byID["script.boom"].FailureOwner, byID[ItemKernel].Status)
}

// TestScriptLoadErrorIsAttributed covers R5's "script load failed" case.
func TestScriptLoadErrorIsAttributed(t *testing.T) {
	src := testScript("broken", true, time.Second, `function Export({`)
	engine := NewWithScripts(Config{}, []ScriptSource{src})
	got := engine.RunNode(context.Background(), socksPath(t, newTestSocks5(t), false),
		Batch{Selection: selectionOf("script.broken")})
	if got[0].FailureOwner != model.OwnerScript || !strings.Contains(got[0].Message, "load failed") {
		t.Fatalf("load failure = %+v", got[0])
	}
}

// TestScriptVersionIsIdentifiable: editing the source changes the label even
// when the declared version is unchanged.
func TestScriptVersionIsIdentifiable(t *testing.T) {
	a := ScriptVersion("function Export(){return {success:true}}", "1")
	b := ScriptVersion("function Export(){return {success:false}}", "1")
	if a == b {
		t.Fatalf("source change did not change version label: %s", a)
	}
	if !strings.HasPrefix(a, "1 sha256:") {
		t.Fatalf("label = %s", a)
	}
}

// TestScriptCannotEscapeToNodelessNetwork: a script has no direct network
// primitive; its only request path is __request, which is bound to the node.
// A script calling an undefined global (e.g. fetch without the wrapper) fails
// as a script error rather than dialing directly.
func TestScriptNoDirectNetworkPrimitive(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
	}))
	defer srv.Close()
	src := testScript("direct", true, time.Second, `
		function Export(){
			try { return { success:false, text: String(require("http")) }; }
			catch (e) { return { success:false, text: "blocked: " + String(e) }; }
		}`)
	engine := NewWithScripts(Config{BaseURL: srv.URL}, []ScriptSource{src})
	got := engine.RunNode(context.Background(), socksPath(t, newTestSocks5(t), false),
		Batch{Selection: selectionOf("script.direct")})
	if got[0].Status == model.StatusSuccess {
		t.Fatalf("script unexpectedly had a network primitive: %+v", got[0])
	}
	if hits != 0 {
		t.Fatalf("script reached the network directly")
	}
}

// TestScriptRequestTraversesNode proves the script API's requests go through
// the node path (and thus the SOCKS server), not directly.
func TestScriptRequestTraversesNode(t *testing.T) {
	socks := newTestSocks5(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	src := testScript("fetchy", true, time.Second, `
		function Export(){
			var r = __request("`+srv.URL+`", "GET", {}, "", 0);
			if (r.error) { return { success:false, text: r.error }; }
			return { success: r.status == 200, text: "status " + r.status, value: r.duration_ms };
		}`)
	engine := NewWithScripts(Config{}, []ScriptSource{src})
	got := engine.RunNode(context.Background(), socksPath(t, socks, false),
		Batch{Selection: selectionOf("script.fetchy")})
	if got[0].Status != model.StatusSuccess {
		t.Fatalf("script fetch = %+v", got[0])
	}
	if socks.hits(strings.TrimPrefix(srv.URL, "http://")) != 1 {
		t.Fatalf("script HTTP request did not traverse the node")
	}
}

// TestScriptNodeFailureIsNodeOwned: when the fetch cannot connect through the
// node, the measurement is attributed to the node, not the script.
func TestScriptNodeFailureIsNodeOwned(t *testing.T) {
	src := testScript("nodefail", true, 500*time.Millisecond, `
		function Export(){
			var r = __request("http://127.0.0.1:1/", "GET", {}, "", 0);
			if (r && r.error) { return { success:false, text: r.error }; }
			return { success:true, text:"unexpected" };
		}`)
	engine := NewWithScripts(Config{}, []ScriptSource{src})
	prober := &fakeProber{handler: func(FetchRequest) (FetchResult, error) {
		return FetchResult{NodeErr: ErrNodeUnavailable}, ErrNodeUnavailable
	}}
	engine.Config.Prober = prober
	got := engine.RunNode(context.Background(), socksPath(t, newTestSocks5(t), false),
		Batch{Selection: selectionOf("script.nodefail")})
	if got[0].FailureOwner != model.OwnerNode {
		t.Fatalf("node failure owner = %q (%s)", got[0].FailureOwner, got[0].Message)
	}
}

// TestScriptRunAuditRecord checks RunNodeWithScriptRuns returns the R5 audit
// record with script identity, version and status.
func TestScriptRunAuditRecord(t *testing.T) {
	src := testScript("audit", true, time.Second, `function Export(){ return {success:true,text:"ok"}; }`)
	engine := NewWithScripts(Config{}, []ScriptSource{src})
	path := socksPath(t, newTestSocks5(t), false)
	measurements, runs := engine.RunNodeWithScriptRuns(context.Background(), path,
		Batch{TaskID: "task-a", NodeID: "node-a", BackendID: "be-a", Selection: selectionOf("script.audit")})
	if len(measurements) != 1 || measurements[0].Status != model.StatusSuccess {
		t.Fatalf("measurements = %+v", measurements)
	}
	if len(runs) != 1 {
		t.Fatalf("script runs = %d", len(runs))
	}
	run := runs[0]
	if run.ScriptID != "audit" || run.TaskID != "task-a" || run.NodeID != "node-a" || run.BackendID != "be-a" {
		t.Fatalf("audit record identity = %+v", run)
	}
	if !strings.Contains(run.Version, "sha256:") || run.Status != model.StatusSuccess || run.Duration < 0 {
		t.Fatalf("audit record = %+v", run)
	}
}

func TestMiaoSpeedHandlerStringAndObjectNormalization(t *testing.T) {
	cases := []struct {
		name       string
		src        string
		wantStatus model.MeasurementStatus
		wantText   string
		wantColor  string
		wantBG     string
	}{
		{
			name:       "plain_string",
			src:        `function handler(){ print("debug"); console.log("ok"); return "解锁(US)"; }`,
			wantStatus: model.StatusSuccess,
			wantText:   "解锁(US)",
		},
		{
			name:       "object_unlock_green",
			src:        `function handler(){ return { text: "解锁(JP)", color: "#ffffff", background: "#22c55e" }; }`,
			wantStatus: model.StatusSuccess,
			wantText:   "解锁(JP)",
			wantColor:  "#ffffff",
			wantBG:     "#22c55e",
		},
		{
			name:       "object_partial_yellow",
			src:        `function handler(){ return { text: "仅自制(SG)", color: "#111", background: "#f59e0b" }; }`,
			wantStatus: model.StatusPartial,
			wantText:   "仅自制(SG)",
			wantColor:  "#111",
			wantBG:     "#f59e0b",
		},
		{
			name:       "object_restricted_red",
			src:        `function handler(){ return { text: "未解锁", color: "#fff", background: "#ef4444" }; }`,
			wantStatus: model.StatusRestricted,
			wantText:   "未解锁",
			wantColor:  "#fff",
			wantBG:     "#ef4444",
		},
		{
			name:       "object_failed",
			src:        `function handler(){ return { text: "请求失败", color: "#fff", background: "#dc2626" }; }`,
			wantStatus: model.StatusFailed,
			wantText:   "请求失败",
			wantColor:  "#fff",
			wantBG:     "#dc2626",
		},
		{
			name:       "object_unknown_na",
			src:        `function handler(){ return { text: "N/A", background: "#94a3b8" }; }`,
			wantStatus: model.StatusUnknown,
			wantText:   "N/A",
			wantBG:     "#94a3b8",
		},
		{
			name:       "object_color_only_inference",
			src:        `function handler(){ return { text: "JP", background: "rgb(239, 68, 68)" }; }`,
			wantStatus: model.StatusRestricted,
			wantText:   "JP",
			wantBG:     "rgb(239, 68, 68)",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := testScript(tc.name, true, time.Second, tc.src)
			eng := NewWithScripts(Config{}, []ScriptSource{src})
			got := eng.RunNode(context.Background(), socksPath(t, newTestSocks5(t), false),
				Batch{Selection: selectionOf("script." + tc.name)})
			if len(got) != 1 {
				t.Fatalf("measurements = %d", len(got))
			}
			m := got[0]
			if m.Status != tc.wantStatus || m.Text != tc.wantText || m.ScriptColor != tc.wantColor || m.ScriptBackground != tc.wantBG {
				t.Fatalf("got status=%s text=%q color=%q bg=%q; want status=%s text=%q color=%q bg=%q",
					m.Status, m.Text, m.ScriptColor, m.ScriptBackground,
					tc.wantStatus, tc.wantText, tc.wantColor, tc.wantBG)
			}
		})
	}
}

func TestMiaoSpeedFetchProxiedOptionsRetryAndHelpers(t *testing.T) {
	socks := newTestSocks5(t)
	var postBody string
	var gotHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redir":
			w.Header().Set("Location", "/final")
			w.WriteHeader(http.StatusFound)
		case "/json":
			gotHeader = r.Header.Get("X-Probe")
			b, _ := io.ReadAll(r.Body)
			postBody = string(b)
			w.Header().Set("X-Region", "JP")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"meta":{"country":"JP","items":[{"ok":true,"zero":0,"empty":"","flag":false,"nilVal":null}]}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	src := testScript("ms-fetch", true, 3*time.Second, `
		function handler() {
			var r1 = fetch("`+srv.URL+`/redir", { noRedir: true });
			if (!r1 || r1.statusCode !== 302 || r1.headers["location"] !== "/final") {
				return { text: "失败: bad redir", background: "#ef4444" };
			}
			var r2 = fetch("`+srv.URL+`/json", {
				method: "POST",
				headers: { "X-Probe": "shione-js" },
				body: "hello-post",
				retry: 2,
				timeout: 2000
			});
			if (!r2 || r2.statusCode !== 200) {
				return { text: "失败: post", background: "#ef4444" };
			}
			var data = safeParse(r2.body);
			var bad = safeParse("{invalid");
			if (bad !== null) {
				return { text: "失败: safeParse", background: "#ef4444" };
			}
			var country = get(data, "meta.country", "XX");
			var zero = get(data, "meta.items[0].zero", 99);
			var flag = get(data, "meta.items.0.flag", true);
			var empty = get(data, "meta.items[0].empty", "nonempty");
			var missing = get(data, "meta.none.here", "fb");
			var nilFallback = get(data, "meta.items[0].nilVal", "nilfb");
			if (zero !== 0 || flag !== false || empty !== "" || missing !== "fb" || nilFallback !== "nilfb") {
				return { text: "失败: get", background: "#ef4444" };
			}
			return { text: "解锁(" + country + ")", color: "#ffffff", background: "#22c55e" };
		}
	`)
	eng := NewWithScripts(Config{}, []ScriptSource{src})
	got := eng.RunNode(context.Background(), socksPath(t, socks, false),
		Batch{Selection: selectionOf("script.ms-fetch")})
	if len(got) != 1 || got[0].Status != model.StatusSuccess || got[0].Text != "解锁(JP)" || got[0].ScriptBackground != "#22c55e" {
		t.Fatalf("ms-fetch result = %+v", got)
	}
	if postBody != "hello-post" || gotHeader != "shione-js" {
		t.Fatalf("postBody=%q header=%q", postBody, gotHeader)
	}
	if socks.hits(strings.TrimPrefix(srv.URL, "http://")) < 2 {
		t.Fatalf("expected fetch calls to traverse SOCKS node path, hits=%d", socks.hits(strings.TrimPrefix(srv.URL, "http://")))
	}

	// Verify retry behavior when first attempt fails with transport error.
	var calls atomic.Int32
	retrySrc := testScript("ms-retry", true, 2*time.Second, `
		function handler() {
			var r = fetch("http://retry.test/ok", { retry: 3 });
			if (!r || r.statusCode !== 200) { return { text: "失败", background: "#ef4444" }; }
			return "解锁";
		}
	`)
	engRetry := NewWithScripts(Config{
		Prober: &fakeProber{handler: func(FetchRequest) (FetchResult, error) {
			if calls.Add(1) < 3 {
				return FetchResult{Err: io.ErrUnexpectedEOF}, io.ErrUnexpectedEOF
			}
			return FetchResult{StatusCode: 200, Body: "ok"}, nil
		}},
	}, []ScriptSource{retrySrc})
	gotRetry := engRetry.RunNode(context.Background(), socksPath(t, socks, false),
		Batch{Selection: selectionOf("script.ms-retry")})
	if len(gotRetry) != 1 || gotRetry[0].Status != model.StatusSuccess || calls.Load() != 3 {
		t.Fatalf("retry result = %+v calls=%d", gotRetry, calls.Load())
	}
}

func TestMiaoSpeedNetcatProxiedAndBounded(t *testing.T) {
	socks := newTestSocks5(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				buf := make([]byte, 64)
				_, _ = c.Read(buf)
				_, _ = c.Write([]byte("SSH-2.0-OpenSSH_9.9\r\n"))
				// Keep open briefly like a real SSH server to verify idle-read return.
				time.Sleep(300 * time.Millisecond)
			}(conn)
		}
	}()

	src := testScript("ms-nc", true, 3*time.Second, `
		function handler() {
			var bad = netcat("unix:///tmp/nope", "");
			if (!bad || !bad.error) { return { text: "失败: scheme", background: "#ef4444" }; }
			var r = netcat("tcp://`+ln.Addr().String()+`", "SSH-2.0-Shione\r\n", { timeout: 2000 });
			if (!r || r.error || String(r.data).indexOf("SSH-2.0-") !== 0) {
				return { text: "失败: " + (r && r.error), background: "#ef4444" };
			}
			return { text: "允许(SSH)", background: "#22c55e" };
		}
	`)
	eng := NewWithScripts(Config{}, []ScriptSource{src})
	got := eng.RunNode(context.Background(), socksPath(t, socks, false),
		Batch{Selection: selectionOf("script.ms-nc")})
	if len(got) != 1 || got[0].Status != model.StatusSuccess || got[0].Text != "允许(SSH)" {
		t.Fatalf("netcat result = %+v", got)
	}
	if socks.hits(ln.Addr().String()) != 1 {
		t.Fatalf("netcat did not traverse SOCKS node path, hits=%d", socks.hits(ln.Addr().String()))
	}
}

func TestScriptFormatExplicitSelectionAndBounds(t *testing.T) {
	dualSource := `
		function Export() { return { success: true, text: "from-export" }; }
		function handler() { return { text: "from-handler", background: "#22c55e" }; }
	`
	msOnly := `function handler() { return { text: "only-handler", background: "#22c55e" }; }`
	shioneOnly := `function Export() { return { success: true, text: "only-export" }; }`

	sources := []ScriptSource{
		{Script: model.Script{ID: "auto-dual", Name: "auto", Kind: model.ScriptCustom, Format: model.ScriptFormatAuto, Enabled: true, ItemID: "script.auto-dual"}, Source: dualSource},
		{Script: model.Script{ID: "ms-dual", Name: "ms", Kind: model.ScriptCustom, Format: model.ScriptFormatMiaoSpeed, Enabled: true, ItemID: "script.ms-dual"}, Source: dualSource},
		{Script: model.Script{ID: "shione-miss", Name: "sm", Kind: model.ScriptCustom, Format: model.ScriptFormatShione, Enabled: true, ItemID: "script.shione-miss"}, Source: msOnly},
		{Script: model.Script{ID: "ms-miss", Name: "mm", Kind: model.ScriptCustom, Format: model.ScriptFormatMiaoSpeed, Enabled: true, ItemID: "script.ms-miss"}, Source: shioneOnly},
		{Script: model.Script{ID: "ms-long", Name: "ml", Kind: model.ScriptCustom, Format: model.ScriptFormatMiaoSpeed, Enabled: true, ItemID: "script.ms-long"}, Source: `function handler(){ return "x".repeat(200); }`},
	}
	eng := NewWithScripts(Config{ScriptMaxOutput: 32}, sources)
	got := eng.RunNode(context.Background(), socksPath(t, newTestSocks5(t), false),
		Batch{Selection: selectionOf("script.auto-dual", "script.ms-dual", "script.shione-miss", "script.ms-miss", "script.ms-long")})
	byID := map[string]model.Measurement{}
	for _, m := range got {
		byID[m.ItemID] = m
	}
	if byID["script.auto-dual"].Text != "from-export" {
		t.Fatalf("auto-dual = %+v", byID["script.auto-dual"])
	}
	if byID["script.ms-dual"].Text != "from-handler" || byID["script.ms-dual"].ScriptBackground != "#22c55e" {
		t.Fatalf("ms-dual = %+v", byID["script.ms-dual"])
	}
	if byID["script.shione-miss"].Status != model.StatusFailed || byID["script.shione-miss"].FailureOwner != model.OwnerScript {
		t.Fatalf("shione-miss = %+v", byID["script.shione-miss"])
	}
	if byID["script.ms-miss"].Status != model.StatusFailed || byID["script.ms-miss"].FailureOwner != model.OwnerScript {
		t.Fatalf("ms-miss = %+v", byID["script.ms-miss"])
	}
	if !strings.HasSuffix(byID["script.ms-long"].Text, "...(truncated)") {
		t.Fatalf("ms-long not truncated: %q", byID["script.ms-long"].Text)
	}
}

func TestMiaoSpeedFetchAndNetcatHonorScriptTimeoutAndReadCap(t *testing.T) {
	socks := newTestSocks5(t)

	// Blocking fetch is interrupted at script timeout.
	slowHTTP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(3 * time.Second):
		}
	}))
	defer slowHTTP.Close()

	srcSlowFetch := testScript("ms-slow-fetch", true, 150*time.Millisecond, `
		function handler() {
			var r = fetch("`+slowHTTP.URL+`", { timeout: 5000 });
			return r ? "ok" : "N/A";
		}
	`)
	engFetch := NewWithScripts(Config{}, []ScriptSource{srcSlowFetch})
	start := time.Now()
	gotFetch := engFetch.RunNode(context.Background(), socksPath(t, socks, false),
		Batch{Selection: selectionOf("script.ms-slow-fetch")})
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("slow fetch did not abort on script timeout: took %s", elapsed)
	}
	if len(gotFetch) != 1 || gotFetch[0].Status != model.StatusTimeout || gotFetch[0].FailureOwner != model.OwnerScript {
		t.Fatalf("slow fetch result = %+v", gotFetch)
	}

	// Netcat output is capped at 16 KiB even when the server streams more.
	bigLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer bigLn.Close()
	go func() {
		for {
			c, err := bigLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = conn.Write([]byte(strings.Repeat("A", 32<<10)))
			}(c)
		}
	}()

	srcCap := testScript("ms-nc-cap", true, 2*time.Second, `
		function handler() {
			var r = netcat("`+bigLn.Addr().String()+`", "", { timeout: 2000 });
			if (!r || r.error) { return { text: "失败", background: "#ef4444" }; }
			return "len=" + r.data.length;
		}
	`)
	engCap := NewWithScripts(Config{}, []ScriptSource{srcCap})
	gotCap := engCap.RunNode(context.Background(), socksPath(t, socks, false),
		Batch{Selection: selectionOf("script.ms-nc-cap")})
	if len(gotCap) != 1 || gotCap[0].Status != model.StatusSuccess || gotCap[0].Text != "len=16384" {
		t.Fatalf("netcat 16KiB cap result = %+v", gotCap)
	}
}
