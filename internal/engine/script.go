package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/dop251/goja"

	"github.com/tideecho/tideecho/internal/model"
)

// A custom detection script is a JavaScript program executed by the pure-Go
// goja runtime (no Node.js host objects). Globals available to it:
//
//	setup()                optional, run once before export
//	Export()               returns {success, restricted, text, value}; the
//	                       return value becomes the Measurement
//	__request(url, method, headers, path, bodyBytes)
//	                       performs an HTTP request through the CURRENT node
//	                       path and returns a plain object
//
// Host-imposed restrictions (never delegated to the script):
//
//	timeout   the program runs on its own goroutine and is interrupted by
//	          Runtime.Interrupt when script.Timeout (or the engine default)
//	          elapses; the measurement becomes StatusTimeout/Script owner
//	network   __request is the only network capability and always uses
//	          path.HTTPClient (per-node Mihomo dialing). No direct dial exists.
//	          The global Function constructor is replaced with undefined, but
//	          the goja eval primitive is still reachable through the runtime
//	          (see the comment on scriptVM.run); isolation therefore relies on
//	          the __request bridge returning plain maps of scalars rather than
//	          on removing every language-level escape hatch.
//	memory/output  goja exposes no heap cap, so the host bounds what it can:
//	          fetched bodies are limited by FetchRequest.MaxBytes, the value
//	          returned to the script is a plain map (nothing for the collector
//	          to traverse), and output text is truncated to ScriptMaxOutput.
//	          A hard per-script heap limit is therefore not provided.
//	panic     goja converts Go panics in natives to JS exceptions; any
//	          remaining panic is recovered and attributed to the script only.
//	version   declared version plus a source digest; disabled scripts never run.
type scriptEntry struct {
	script  model.Script
	digest  string
	program *goja.Program
	loadErr error
}

// ScriptSource pairs a script descriptor with its authored source.
// model.Script intentionally carries no raw source.
type ScriptSource struct {
	Script model.Script
	Source string
}

// ExampleExportScriptID is the compiled-in sample script.
const ExampleExportScriptID = "example.export"

// ExampleExportSource is the end-to-end sample: Export() calls the detection
// API (__request through the node) and maps the response to a Measurement.
const ExampleExportSource = `
var ctx = null;
function setup(c) { ctx = c; }
function fetch(url, opts) {
  opts = opts || {};
  return __request(url, opts.method || "GET", opts.headers || {}, opts.path || "", 0);
}
function Export(ctx) {
  var r = fetch(ctx.base_url + "/export", { method: "GET" });
  if (!r || r.error) { return { success: false, text: String((r && r.error) || "no response") }; }
  if (r.status >= 300) { return { success: false, restricted: true, text: "HTTP " + r.status }; }
  return { success: true, text: "HTTP " + r.status + " " + r.proto + " host=" + r.host, value: r.duration_ms };
}
`

// BuiltinScripts returns the compiled-in example script with its descriptor.
func BuiltinScripts() []ScriptSource {
	return []ScriptSource{{
		Script: model.Script{
			ID:          ExampleExportScriptID,
			Name:        "示例检测脚本",
			Version:     "1",
			Description: "经当前节点请求示例地址；Export() 调用检测 API 并把响应映射为测量结果",
			Kind:        model.ScriptCustom,
			Enabled:     true,
			ItemID:      "script.example_export",
			Source:      "builtin:" + ExampleExportScriptID,
		},
		Source: ExampleExportSource,
	}}
}

// NewWithScripts creates an engine whose script registry holds the given
// sources. Compile errors stay attached to the script so a task that selected
// it reports the load failure against that script only.
func NewWithScripts(cfg Config, sources []ScriptSource) *Engine {
	e := New(cfg, nil)
	e.registry = map[string]scriptEntry{}
	for _, s := range sources {
		e.Scripts = append(e.Scripts, s.Script)
		e.registry[s.Script.ID] = compileEntry(s.Script, s.Source)
	}
	return e
}

// compileScript registers a descriptor passed to New, whose model.Script
// carries no raw source text. A script whose Source names a compiled-in
// source ("builtin:<id>") is compiled from it; anything else stays registered
// with a load error so a selection reports the load failure against that
// script instead of executing anything. label() is safe for both cases.
func compileScript(script model.Script) (scriptEntry, error) {
	if source, ok := builtinSource(script); ok {
		return compileEntry(script, source), nil
	}
	return scriptEntry{script: script}, errors.New("no source registered for script " + script.ID)
}

// builtinSource resolves a descriptor's Source reference to compiled-in
// source text. Only "builtin:<id>" references are resolved.
func builtinSource(script model.Script) (string, bool) {
	ref := strings.TrimPrefix(script.Source, "builtin:")
	if ref == script.Source || ref == "" {
		return "", false
	}
	for _, s := range BuiltinScripts() {
		if s.Script.ID == ref {
			return s.Source, true
		}
	}
	return "", false
}

func compileEntry(script model.Script, source string) scriptEntry {
	entry := scriptEntry{script: script, digest: sourceDigest(source)}
	program, err := goja.Compile(script.ID+"@"+ScriptVersion(source, script.Version), source, false)
	if err != nil {
		entry.loadErr = err
		return entry
	}
	entry.program = program
	return entry
}

func sourceDigest(source string) string {
	sum := sha256.Sum256([]byte(source))
	return hex.EncodeToString(sum[:])
}

// ScriptVersion is the identifiable version label of a script source:
// declared version plus a source digest (an edited source with a stale
// version label is still distinguishable).
func ScriptVersion(source, declared string) string {
	d := sourceDigest(source)
	if declared == "" {
		return "sha256:" + d[:16]
	}
	return declared + " sha256:" + d[:16]
}

// label returns the short version shown on measurements. An entry without a
// compiled source (registered through New) has no digest; label stays safe
// and names the declared version only.
func (entry scriptEntry) label() string {
	if entry.digest == "" {
		if entry.script.Version != "" {
			return entry.script.Version
		}
		return "uncompiled"
	}
	if entry.script.Version != "" {
		return entry.script.Version + " sha256:" + entry.digest[:16]
	}
	return "sha256:" + entry.digest[:16]
}

// runScript executes one script item for the current node.
func (r *run) runScript(ctx context.Context, item model.TestItem) model.Measurement {
	entry, ok := r.engine.registry[item.ScriptID]
	if !ok {
		return fail(r.base(item), model.OwnerScript, "script "+item.ScriptID+" is not registered on this backend")
	}
	base := r.base(item)
	base.Kind = model.MetricScript
	base.Unit = model.UnitText
	label := "script=" + entry.script.ID + " version=" + entry.label()
	if !entry.script.Enabled {
		return fail(base, model.OwnerScript, "script is disabled by the administrator; "+label)
	}
	if entry.loadErr != nil {
		return fail(base, model.OwnerScript, "script load failed: "+entry.loadErr.Error()+"; "+label)
	}
	if entry.program == nil {
		return fail(base, model.OwnerScript, "script has no compiled source; "+label)
	}
	started := r.engine.Config.Clock.Now()
	result, runErr := r.executeScript(ctx, entry)
	duration := r.engine.Config.Clock.Now().Sub(started)
	record := model.ScriptRun{
		TaskID: r.batch.TaskID, NodeID: r.batch.NodeID, BackendID: r.batch.BackendID,
		ScriptID: entry.script.ID, Version: entry.label(), StartedAt: started, Duration: duration,
	}

	var m model.Measurement
	switch {
	case errors.Is(runErr, errScriptTimeout):
		m = fail(base, model.OwnerScript, "script timed out after "+r.scriptTimeout(entry).String()+"; "+label)
		m.Status = model.StatusTimeout
	case runErr != nil && result.nodeFailure:
		m = fail(base, model.OwnerNode, "script request through node failed: "+runErr.Error()+"; "+label)
	case runErr != nil:
		m = fail(base, model.OwnerScript, "script failed: "+runErr.Error()+"; "+label)
	case !result.hasExport:
		m = fail(base, model.OwnerScript, "script has no Export() function; "+label)
	case result.restricted:
		m = base
		m.Status = model.StatusRestricted
		m.FailureOwner = model.OwnerScript
		m.HasText = result.text != ""
		m.Text = result.text
		m.Message = "script reported a restriction; " + label
	case result.success:
		m = okText(base, result.text)
		if result.hasValue {
			m.HasValue = true
			m.Value = result.value
			m.Unit = model.UnitMillisecond
		}
		m.Message = label
	default:
		m = fail(base, model.OwnerScript, "script reported failure: "+result.text+"; "+label)
	}
	if result.nodeFailure && (m.FailureOwner == model.OwnerScript || m.FailureOwner == model.OwnerNone) {
		// The script observed a node failure through its request API; the
		// failure belongs to the node, not to the script.
		m = fail(m, model.OwnerNode, "script request could not connect through the node: "+m.Message)
	}
	record.Status = m.Status
	record.Message = m.Message
	r.addScriptRun(record)
	return m
}

func (r *run) scriptTimeout(entry scriptEntry) time.Duration {
	if entry.script.Timeout > 0 {
		return entry.script.Timeout
	}
	return r.engine.Config.ScriptTimeout
}

var errScriptTimeout = errors.New("script execution timed out")

type scriptResult struct {
	success     bool
	restricted  bool
	text        string
	hasValue    bool
	value       float64
	hasExport   bool
	nodeFailure bool
}

// executeScript runs the script on a dedicated goroutine so the host can
// interrupt a non-yielding program at the deadline or on cancellation.
func (r *run) executeScript(parent context.Context, entry scriptEntry) (scriptResult, error) {
	timeout := r.scriptTimeout(entry)
	// The script's request API inherits this context, so the deadline and
	// cancellation interrupt blocking __request calls too (not only the JS
	// interpreter).
	scriptCtx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	type outcome struct {
		result scriptResult
		err    error
	}
	done := make(chan outcome, 1)
	vm := &scriptVM{engine: r.engine, path: r.path, maxOutput: r.engine.Config.ScriptMaxOutput, ctx: scriptCtx}
	rt := goja.New()
	rt.SetMaxCallStackSize(256)
	go func() {
		defer func() {
			if rec := recover(); rec != nil {
				done <- outcome{err: fmt.Errorf("script panic: %v", rec)}
			}
		}()
		res, err := vm.run(rt, entry.program)
		res.nodeFailure = res.nodeFailure || vm.nodeFailure
		// A blocked request cancelled by the script deadline is a script
		// timeout, even if the request surfaced its own error first.
		if vm.deadlineHit && errors.Is(scriptCtx.Err(), context.DeadlineExceeded) && !res.nodeFailure {
			err = errScriptTimeout
		}
		done <- outcome{result: res, err: err}
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case out := <-done:
		return out.result, out.err
	case <-timer.C:
		rt.Interrupt(errScriptTimeout)
		out := <-done
		return scriptResult{nodeFailure: out.result.nodeFailure}, fmt.Errorf("%w (%s)", errScriptTimeout, timeout)
	case <-parent.Done():
		rt.Interrupt(errScriptTimeout)
		<-done
		return scriptResult{}, parent.Err()
	}
}

// scriptVM holds per-run script state. Only one script goroutine touches it.
type scriptVM struct {
	engine      *Engine
	path        NodePath
	maxOutput   int
	nodeFailure bool
	// deadlineHit records that the script context's deadline fired while a
	// __request was blocked. It lets the host attribute the outcome to the
	// script timeout instead of whatever the transport happened to return
	// first when the deadline and the request error race.
	deadlineHit bool
	rt          *goja.Runtime
	// ctx is the script deadline/cancellation context; __request derives its
	// request context from it so blocking network calls can be interrupted.
	ctx context.Context
}

func (vm *scriptVM) run(rt *goja.Runtime, program *goja.Program) (scriptResult, error) {
	var res scriptResult
	if _, err := rt.RunProgram(program); err != nil {
		return res, err
	}
	// Defense in depth: each fresh runtime has only plain JS values (the one
	// host bridge returns maps of scalars), and the global Function
	// constructor is replaced with undefined. The goja eval primitive remains
	// available to the language; isolation rests on the bridge exposing no Go
	// object to traverse, not on blocking every language construct.
	if err := rt.Set("Function", goja.Undefined()); err != nil {
		return res, err
	}
	vm.rt = rt
	if err := rt.Set("__request", func(args ...goja.Value) goja.Value {
		return rt.ToValue(vm.request(args))
	}); err != nil {
		return res, err
	}
	global := rt.GlobalObject()
	ctxObj := rt.NewObject()
	ctxObj.Set("base_url", vm.engine.Config.BaseURL)
	if v := global.Get("setup"); v != nil && !goja.IsUndefined(v) && !goja.IsNull(v) {
		if setupFn, ok := goja.AssertFunction(v); ok {
			if _, err := setupFn(goja.Undefined(), ctxObj); err != nil {
				return res, err
			}
		}
	}
	fn, ok := goja.AssertFunction(global.Get("Export"))
	if !ok {
		return res, nil
	}
	value, err := fn(goja.Undefined(), ctxObj)
	if err != nil {
		return res, err
	}
	if value == nil || goja.IsUndefined(value) || goja.IsNull(value) {
		return res, errors.New("Export() returned no result")
	}
	res.hasExport = true
	obj := value.ToObject(rt)
	if obj == nil {
		return res, errors.New("Export() must return an object")
	}
	res.success = boolProp(obj, "success")
	res.restricted = boolProp(obj, "restricted")
	if text := obj.Get("text"); text != nil && !goja.IsUndefined(text) && !goja.IsNull(text) {
		res.text = truncate(text.String(), vm.maxOutput)
	}
	if raw := obj.Get("value"); raw != nil && !goja.IsUndefined(raw) && !goja.IsNull(raw) {
		f, ok := raw.Export().(float64)
		if !ok {
			return res, errors.New("Export() value must be a number")
		}
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return res, errors.New("Export() value is not finite")
		}
		res.hasValue = true
		res.value = f
	}
	return res, nil
}

// request is the only network bridge. It returns only plain Go values
// (map[string]interface{} of scalars) so the goja performance collector has
// no host object to traverse and cannot escape into Go internals. Node dial
// failures are recorded so the measurement is attributed to the node.
func (vm *scriptVM) request(args []goja.Value) interface{} {
	argString := func(i int) string {
		if len(args) <= i || goja.IsUndefined(args[i]) || goja.IsNull(args[i]) {
			return ""
		}
		return args[i].String()
	}
	host := argString(0)
	if host == "" {
		return mapError("request requires a host")
	}
	method := strings.ToUpper(argString(1))
	if method == "" {
		method = "GET"
	}
	headers := map[string]string{}
	if len(args) > 2 && !goja.IsUndefined(args[2]) && !goja.IsNull(args[2]) {
		if hm, ok := args[2].Export().(map[string]interface{}); ok {
			for k, v := range hm {
				headers[k] = fmt.Sprint(v)
			}
		}
	}
	path := argString(3)
	var bodyBytes int64
	if len(args) > 4 {
		if f, ok := args[4].Export().(float64); ok && f > 0 {
			bodyBytes = int64(f)
		}
	}
	req := FetchRequest{Method: method, Header: headers, BodyBytes: bodyBytes, Timeout: vm.engine.Config.SingleTimeout,
		MaxBytes: int64(vm.maxOutput) * 8, URL: host}
	if path != "" && strings.HasPrefix(path, "/") {
		req.URL = withPath(host, path)
	}
	if _, err := parseHTTPURL(req.URL); err != nil {
		return mapError(err.Error())
	}
	if vm.path == nil {
		return mapError("no node path")
	}
	start := vm.engine.Config.Clock.Now()
	reqCtx := vm.ctx
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	res, err := vm.engine.Config.Prober.Fetch(reqCtx, vm.path, req)
	elapsed := vm.engine.Config.Clock.Now().Sub(start)
	if err != nil && errors.Is(reqCtx.Err(), context.DeadlineExceeded) && res.NodeErr == nil {
		vm.deadlineHit = true
	}
	if res.NodeErr != nil {
		vm.nodeFailure = true
	}
	out := map[string]interface{}{
		"target":      req.URL,
		"host":        hostOf(req.URL),
		"duration_ms": float64(elapsed) / float64(time.Millisecond),
		"status":      int64(res.StatusCode),
		"proto":       res.Proto,
		"length":      int64(res.Length),
		"hash":        res.Hash,
	}
	if err != nil {
		out["error"] = err.Error()
	}
	return out
}

func mapError(msg string) map[string]interface{} {
	return map[string]interface{}{"error": msg}
}

// boolProp reads a boolean property, tolerating absent properties (goja may
// return nil for a missing key).
func boolProp(obj *goja.Object, name string) bool {
	v := obj.Get(name)
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return false
	}
	return v.ToBoolean()
}

func truncate(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	for max > 0 && !utf8Start(s[max]) {
		max--
	}
	return s[:max] + "...(truncated)"
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }
