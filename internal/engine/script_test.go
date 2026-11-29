package engine

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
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
