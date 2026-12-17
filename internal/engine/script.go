package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/dop251/goja"

	"github.com/tideecho/tideecho/internal/model"
)

const (
	scriptNetcatMaxBytes = 16 << 10
	scriptNetcatIdleRead = 200 * time.Millisecond
	scriptFetchMaxRetry  = 5
	scriptMaxColorLen    = 64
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
	case !result.hasEntry:
		msg := result.missingMsg
		if msg == "" {
			msg = "script has no Export() or handler() function"
		}
		m = fail(base, model.OwnerScript, msg+"; "+label)
	case result.mode == model.ScriptFormatMiaoSpeed:
		m = base
		m.Status = result.status
		m.HasText = result.text != ""
		m.Text = result.text
		m.ScriptColor = result.color
		m.ScriptBackground = result.background
		switch m.Status {
		case model.StatusSuccess:
			if result.hasValue {
				m.HasValue = true
				m.Value = result.value
				m.Unit = model.UnitMillisecond
			}
			m.Message = label
		case model.StatusPartial, model.StatusUnknown:
			m.Message = label
		case model.StatusRestricted:
			m.FailureOwner = model.OwnerScript
			m.Message = "script reported a restriction; " + label
		case model.StatusTimeout:
			m.FailureOwner = model.OwnerScript
			m.Message = "script reported timeout: " + result.text + "; " + label
		default:
			m.Status = model.StatusFailed
			m.FailureOwner = model.OwnerScript
			m.Message = "script reported failure: " + result.text + "; " + label
		}
	case result.restricted:
		m = base
		m.Status = model.StatusRestricted
		m.FailureOwner = model.OwnerScript
		m.HasText = result.text != ""
		m.Text = result.text
		m.ScriptColor = result.color
		m.ScriptBackground = result.background
		m.Message = "script reported a restriction; " + label
	case result.success:
		m = okText(base, result.text)
		m.ScriptColor = result.color
		m.ScriptBackground = result.background
		if result.hasValue {
			m.HasValue = true
			m.Value = result.value
			m.Unit = model.UnitMillisecond
		}
		m.Message = label
	default:
		m = fail(base, model.OwnerScript, "script reported failure: "+result.text+"; "+label)
		m.ScriptColor = result.color
		m.ScriptBackground = result.background
	}
	if result.nodeFailure && m.Status == model.StatusFailed && (m.FailureOwner == model.OwnerScript || m.FailureOwner == model.OwnerNone) {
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
	mode        string
	status      model.MeasurementStatus
	success     bool
	restricted  bool
	text        string
	color       string
	background  string
	hasValue    bool
	value       float64
	hasEntry    bool
	missingMsg  string
	nodeFailure bool
}

// executeScript runs the script on a dedicated goroutine so the host can
// interrupt a non-yielding program at the deadline or on cancellation.
func (r *run) executeScript(parent context.Context, entry scriptEntry) (scriptResult, error) {
	timeout := r.scriptTimeout(entry)
	// The script's request API inherits this context, so the deadline and
	// cancellation interrupt blocking __request/fetch/netcat calls too (not only
	// the JS interpreter).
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
		res, err := vm.run(rt, entry.program, entry.script.Format)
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
	// network call was blocked. It lets the host attribute the outcome to the
	// script timeout instead of whatever the transport happened to return
	// first when the deadline and the request error race.
	deadlineHit bool
	rt          *goja.Runtime
	// ctx is the script deadline/cancellation context; network calls derive
	// their request context from it so blocking calls can be interrupted.
	ctx context.Context
}

func (vm *scriptVM) run(rt *goja.Runtime, program *goja.Program, scriptFormat string) (scriptResult, error) {
	var res scriptResult
	vm.rt = rt
	// Defense in depth: each fresh runtime has only plain JS values (host
	// bridges return plain maps of scalars), and the global Function
	// constructor is replaced with undefined before executing user code.
	if err := rt.Set("Function", goja.Undefined()); err != nil {
		return res, err
	}
	if err := vm.installGlobals(rt); err != nil {
		return res, err
	}
	if _, err := rt.RunProgram(program); err != nil {
		return res, err
	}
	// Re-assert Function=undefined in case top-level code did not shadow it.
	if err := rt.Set("Function", goja.Undefined()); err != nil {
		return res, err
	}

	global := rt.GlobalObject()
	format := model.NormalizeScriptFormat(scriptFormat)

	exportFn, hasExport := goja.AssertFunction(global.Get("Export"))
	handlerFn, hasHandler := goja.AssertFunction(global.Get("handler"))

	switch format {
	case model.ScriptFormatShione:
		if !hasExport {
			res.missingMsg = "script has no Export() function"
			return res, nil
		}
		return vm.runExport(rt, global, exportFn)
	case model.ScriptFormatMiaoSpeed:
		if !hasHandler {
			res.missingMsg = "script has no handler() function"
			return res, nil
		}
		return vm.runHandler(rt, handlerFn)
	default:
		if hasExport {
			return vm.runExport(rt, global, exportFn)
		}
		if hasHandler {
			return vm.runHandler(rt, handlerFn)
		}
		res.missingMsg = "script has no Export() or handler() function"
		return res, nil
	}
}

func (vm *scriptVM) installGlobals(rt *goja.Runtime) error {
	if err := rt.Set("__request", func(args ...goja.Value) goja.Value {
		return rt.ToValue(vm.request(args))
	}); err != nil {
		return err
	}
	if err := rt.Set("fetch", func(args ...goja.Value) goja.Value {
		return vm.fetch(args)
	}); err != nil {
		return err
	}
	if err := rt.Set("netcat", func(args ...goja.Value) goja.Value {
		return rt.ToValue(vm.netcat(args))
	}); err != nil {
		return err
	}
	if err := rt.Set("safeParse", func(args ...goja.Value) goja.Value {
		return scriptSafeParse(rt, args)
	}); err != nil {
		return err
	}
	if err := rt.Set("get", func(args ...goja.Value) goja.Value {
		return scriptGet(rt, args)
	}); err != nil {
		return err
	}
	noop := func(args ...goja.Value) goja.Value { return goja.Undefined() }
	if err := rt.Set("print", noop); err != nil {
		return err
	}
	console := map[string]interface{}{
		"log":   noop,
		"info":  noop,
		"warn":  noop,
		"error": noop,
		"debug": noop,
	}
	return rt.Set("console", console)
}

func (vm *scriptVM) runExport(rt *goja.Runtime, global *goja.Object, fn goja.Callable) (scriptResult, error) {
	var res scriptResult
	res.mode = model.ScriptFormatShione
	ctxObj := rt.NewObject()
	_ = ctxObj.Set("base_url", vm.engine.Config.BaseURL)
	if v := global.Get("setup"); v != nil && !goja.IsUndefined(v) && !goja.IsNull(v) {
		if setupFn, ok := goja.AssertFunction(v); ok {
			if _, err := setupFn(goja.Undefined(), ctxObj); err != nil {
				return res, err
			}
		}
	}
	value, err := fn(goja.Undefined(), ctxObj)
	if err != nil {
		return res, err
	}
	if value == nil || goja.IsUndefined(value) || goja.IsNull(value) {
		return res, errors.New("Export() returned no result")
	}
	res.hasEntry = true
	obj := value.ToObject(rt)
	if obj == nil {
		return res, errors.New("Export() must return an object")
	}
	res.success = boolProp(obj, "success")
	res.restricted = boolProp(obj, "restricted")
	if text := obj.Get("text"); text != nil && !goja.IsUndefined(text) && !goja.IsNull(text) {
		res.text = truncate(text.String(), vm.maxOutput)
	}
	res.color = boundedColorProp(obj, "color")
	res.background = boundedColorProp(obj, "background")
	if raw := obj.Get("value"); raw != nil && !goja.IsUndefined(raw) && !goja.IsNull(raw) {
		f, ok := exportFloat(raw)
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

func (vm *scriptVM) runHandler(rt *goja.Runtime, fn goja.Callable) (scriptResult, error) {
	var res scriptResult
	res.mode = model.ScriptFormatMiaoSpeed
	value, err := fn(goja.Undefined())
	if err != nil {
		return res, err
	}
	if value == nil || goja.IsUndefined(value) || goja.IsNull(value) {
		return res, errors.New("handler() returned no result")
	}
	res.hasEntry = true
	if s, ok := value.Export().(string); ok {
		res.text = truncate(strings.TrimSpace(s), vm.maxOutput)
		res.status = model.StatusSuccess
		res.success = true
		return res, nil
	}
	obj := value.ToObject(rt)
	if obj == nil {
		res.text = truncate(strings.TrimSpace(value.String()), vm.maxOutput)
		res.status = model.StatusSuccess
		res.success = true
		return res, nil
	}
	if text := obj.Get("text"); text != nil && !goja.IsUndefined(text) && !goja.IsNull(text) {
		res.text = truncate(strings.TrimSpace(text.String()), vm.maxOutput)
	}
	res.color = boundedColorProp(obj, "color")
	res.background = boundedColorProp(obj, "background")
	if raw := obj.Get("value"); raw != nil && !goja.IsUndefined(raw) && !goja.IsNull(raw) {
		if f, ok := exportFloat(raw); ok && !math.IsNaN(f) && !math.IsInf(f, 0) {
			res.hasValue = true
			res.value = f
		}
	}
	res.status = ClassifyScriptResult(res.text, res.background)
	res.success = res.status == model.StatusSuccess
	res.restricted = res.status == model.StatusRestricted
	return res, nil
}

// fetch implements the MiaoSpeed/koipy fetch(url, opts) global strictly through
// vm.path. Zero direct dialing is permitted.
func (vm *scriptVM) fetch(args []goja.Value) goja.Value {
	rawURL := strings.TrimSpace(jsArgString(args, 0))
	if rawURL == "" {
		return goja.Null()
	}
	if _, err := parseHTTPURL(rawURL); err != nil {
		return goja.Null()
	}
	if vm.path == nil {
		return goja.Null()
	}
	method := "GET"
	headers := map[string]string{}
	var body string
	var noRedir bool
	retries := 1
	timeout := vm.engine.Config.SingleTimeout

	if len(args) > 1 && args[1] != nil && !goja.IsUndefined(args[1]) && !goja.IsNull(args[1]) {
		if opts := args[1].ToObject(vm.rt); opts != nil {
			if m := strings.ToUpper(strings.TrimSpace(jsObjString(opts, "method"))); m != "" {
				method = m
			}
			if hv := opts.Get("headers"); hv != nil && !goja.IsUndefined(hv) && !goja.IsNull(hv) {
				if hm, ok := hv.Export().(map[string]interface{}); ok {
					for k, v := range hm {
						if k != "" && v != nil {
							headers[k] = fmt.Sprint(v)
						}
					}
				}
			}
			if bv := opts.Get("body"); bv != nil && !goja.IsUndefined(bv) && !goja.IsNull(bv) {
				body = bv.String()
			}
			if boolProp(opts, "noRedir") || boolProp(opts, "no_redir") {
				noRedir = true
			} else if fr := opts.Get("followRedirects"); fr != nil && !goja.IsUndefined(fr) && !goja.IsNull(fr) && !fr.ToBoolean() {
				noRedir = true
			}
			if rv := opts.Get("retry"); rv != nil && !goja.IsUndefined(rv) && !goja.IsNull(rv) {
				if f, ok := exportFloat(rv); ok {
					retries = int(f)
				}
			}
			if tv := opts.Get("timeout"); tv != nil && !goja.IsUndefined(tv) && !goja.IsNull(tv) {
				if f, ok := exportFloat(tv); ok && f > 0 {
					timeout = time.Duration(f) * time.Millisecond
				}
			}
		}
	}
	if retries < 1 {
		retries = 1
	}
	if retries > scriptFetchMaxRetry {
		retries = scriptFetchMaxRetry
	}
	reqCtx := vm.ctx
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	timeout = clampToContextDeadline(reqCtx, timeout, vm.engine.Config.SingleTimeout)
	maxBytes := int64(vm.maxOutput) * 8
	if maxBytes < DefaultServiceMaxBytes {
		maxBytes = DefaultServiceMaxBytes
	}
	follow := !noRedir
	req := FetchRequest{
		URL:             rawURL,
		Method:          method,
		Header:          headers,
		Body:            body,
		NoRedirect:      noRedir,
		FollowRedirects: &follow,
		MaxBytes:        maxBytes,
		Timeout:         timeout,
	}

	for attempt := 0; attempt < retries; attempt++ {
		if reqCtx.Err() != nil {
			if errors.Is(reqCtx.Err(), context.DeadlineExceeded) {
				vm.deadlineHit = true
			}
			return goja.Null()
		}
		attemptTimeout := clampToContextDeadline(reqCtx, timeout, vm.engine.Config.SingleTimeout)
		req.Timeout = attemptTimeout
		attemptCtx, cancel := context.WithTimeout(reqCtx, attemptTimeout)
		res, err := vm.engine.Config.Prober.Fetch(attemptCtx, vm.path, req)
		cancel()
		if err != nil {
			if errors.Is(reqCtx.Err(), context.DeadlineExceeded) && res.NodeErr == nil {
				vm.deadlineHit = true
			}
			if res.NodeErr != nil {
				vm.nodeFailure = true
			}
			continue
		}
		headersOut := make(map[string]interface{}, len(res.Header)*2)
		for k, v := range res.Header {
			headersOut[k] = v
			lower := strings.ToLower(k)
			if _, exists := headersOut[lower]; !exists {
				headersOut[lower] = v
			}
		}
		finalURL := res.FinalURL
		if finalURL == "" {
			finalURL = rawURL
		}
		return vm.rt.ToValue(map[string]interface{}{
			"statusCode": int64(res.StatusCode),
			"status":     int64(res.StatusCode),
			"body":       res.Body,
			"headers":    headersOut,
			"url":        finalURL,
			"ok":         res.StatusCode >= 200 && res.StatusCode < 300,
		})
	}
	return goja.Null()
}

// netcat implements the MiaoSpeed/koipy netcat(addr, payload, opts) global
// strictly through vm.path.DialContext. Zero direct dialing is permitted.
func (vm *scriptVM) netcat(args []goja.Value) map[string]interface{} {
	rawAddr := strings.TrimSpace(jsArgString(args, 0))
	if rawAddr == "" {
		return map[string]interface{}{"data": "", "error": "netcat requires an address"}
	}
	addr := rawAddr
	if idx := strings.Index(addr, "://"); idx >= 0 {
		scheme := strings.ToLower(addr[:idx])
		if scheme != "tcp" {
			return map[string]interface{}{"data": "", "error": "unsupported netcat scheme: " + scheme}
		}
		addr = addr[idx+3:]
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil || strings.TrimSpace(host) == "" || strings.TrimSpace(port) == "" {
		return map[string]interface{}{"data": "", "error": "invalid netcat address"}
	}
	if vm.path == nil {
		return map[string]interface{}{"data": "", "error": "no node path"}
	}
	payload := jsArgString(args, 1)
	timeout := vm.engine.Config.SingleTimeout
	maxBytes := scriptNetcatMaxBytes
	if len(args) > 2 && args[2] != nil && !goja.IsUndefined(args[2]) && !goja.IsNull(args[2]) {
		if opts := args[2].ToObject(vm.rt); opts != nil {
			if tv := opts.Get("timeout"); tv != nil && !goja.IsUndefined(tv) && !goja.IsNull(tv) {
				if f, ok := exportFloat(tv); ok && f > 0 {
					timeout = time.Duration(f) * time.Millisecond
				}
			}
			if mv := opts.Get("maxBytes"); mv != nil && !goja.IsUndefined(mv) && !goja.IsNull(mv) {
				if f, ok := exportFloat(mv); ok && f > 0 {
					if int(f) < maxBytes {
						maxBytes = int(f)
					}
				}
			}
		}
	}
	reqCtx := vm.ctx
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	timeout = clampToContextDeadline(reqCtx, timeout, vm.engine.Config.SingleTimeout)
	dialCtx, cancel := context.WithTimeout(reqCtx, timeout)
	defer cancel()

	conn, err := vm.path.DialContext(dialCtx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		if errors.Is(err, ErrNodeUnavailable) {
			vm.nodeFailure = true
		} else if errors.Is(reqCtx.Err(), context.DeadlineExceeded) {
			vm.deadlineHit = true
		}
		return map[string]interface{}{"data": "", "error": err.Error()}
	}
	defer conn.Close()

	deadline := time.Now().Add(timeout)
	if dl, ok := reqCtx.Deadline(); ok && dl.Before(deadline) {
		deadline = dl
	}
	_ = conn.SetDeadline(deadline)

	if payload != "" {
		if _, err := io.WriteString(conn, payload); err != nil {
			if errors.Is(reqCtx.Err(), context.DeadlineExceeded) {
				vm.deadlineHit = true
			}
			return map[string]interface{}{"data": "", "error": err.Error()}
		}
	}

	var buf []byte
	chunk := make([]byte, 4096)
	var readErr error
	for len(buf) < maxBytes {
		want := maxBytes - len(buf)
		if want > len(chunk) {
			want = len(chunk)
		}
		if len(buf) > 0 {
			idle := time.Now().Add(scriptNetcatIdleRead)
			if idle.After(deadline) {
				idle = deadline
			}
			_ = conn.SetReadDeadline(idle)
		}
		n, err := conn.Read(chunk[:want])
		if n > 0 {
			buf = append(buf, chunk[:n]...)
		}
		if err != nil {
			readErr = err
			break
		}
	}
	if len(buf) > 0 {
		return map[string]interface{}{"data": string(buf)}
	}
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		if errors.Is(reqCtx.Err(), context.DeadlineExceeded) {
			vm.deadlineHit = true
		}
		return map[string]interface{}{"data": "", "error": readErr.Error()}
	}
	return map[string]interface{}{"data": ""}
}

func scriptSafeParse(rt *goja.Runtime, args []goja.Value) goja.Value {
	if len(args) == 0 || args[0] == nil || goja.IsUndefined(args[0]) || goja.IsNull(args[0]) {
		return goja.Null()
	}
	raw, ok := args[0].Export().(string)
	if !ok || strings.TrimSpace(raw) == "" {
		return goja.Null()
	}
	var out any
	if err := json.Unmarshal([]byte(raw), &out); err != nil || out == nil {
		return goja.Null()
	}
	return rt.ToValue(out)
}

func scriptGet(rt *goja.Runtime, args []goja.Value) goja.Value {
	hasDefault := len(args) >= 3 && args[2] != nil && !goja.IsUndefined(args[2])
	defVal := goja.Undefined()
	if hasDefault {
		defVal = args[2]
	}
	if len(args) < 2 || args[0] == nil || goja.IsUndefined(args[0]) || goja.IsNull(args[0]) {
		return defVal
	}
	path := strings.TrimSpace(jsArgString(args, 1))
	if path == "" {
		return defVal
	}
	segments := splitGetPath(path)
	if len(segments) == 0 {
		return defVal
	}
	cur := args[0]
	for _, seg := range segments {
		if cur == nil || goja.IsUndefined(cur) || goja.IsNull(cur) {
			return defVal
		}
		obj := cur.ToObject(rt)
		if obj == nil {
			return defVal
		}
		cur = obj.Get(seg)
	}
	if cur == nil || goja.IsUndefined(cur) {
		return defVal
	}
	if goja.IsNull(cur) {
		if hasDefault {
			return defVal
		}
		return goja.Null()
	}
	return cur
}

func splitGetPath(path string) []string {
	var out []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for i := 0; i < len(path); i++ {
		switch path[i] {
		case '.':
			flush()
		case '[':
			flush()
			end := strings.IndexByte(path[i+1:], ']')
			if end < 0 {
				cur.WriteByte('[')
				continue
			}
			inner := strings.Trim(strings.TrimSpace(path[i+1:i+1+end]), `"'`)
			if inner != "" {
				out = append(out, inner)
			}
			i += end + 1
		default:
			cur.WriteByte(path[i])
		}
	}
	flush()
	return out
}

// ClassifyScriptResult infers a Shione MeasurementStatus from MiaoSpeed/koipy
// script text and background color hints while preserving caller-provided text
// and color metadata.
func ClassifyScriptResult(text, background string) model.MeasurementStatus {
	t := strings.TrimSpace(text)
	tl := strings.ToLower(t)
	switch {
	case t == "", tl == "n/a", tl == "na", tl == "unknown",
		strings.HasPrefix(tl, "n/a"), strings.Contains(t, "未知"):
		return model.StatusUnknown
	case strings.Contains(t, "超时") || strings.Contains(tl, "timeout"):
		return model.StatusTimeout
	case strings.Contains(t, "失败") || strings.Contains(t, "错误") ||
		strings.Contains(tl, "failed") || strings.Contains(tl, "error"):
		return model.StatusFailed
	case strings.Contains(t, "未解锁") || strings.Contains(t, "受限") ||
		strings.Contains(t, "禁止") || strings.Contains(t, "不可用") ||
		strings.Contains(t, "不允许") || strings.Contains(t, "屏蔽") ||
		strings.Contains(t, "拒绝") || strings.Contains(t, "不支持") ||
		strings.Contains(tl, "restricted") || strings.Contains(tl, "blocked") ||
		strings.Contains(tl, "denied") || tl == "no" || strings.HasPrefix(tl, "no("):
		return model.StatusRestricted
	case strings.HasPrefix(t, "仅") || strings.Contains(t, "仅自制") ||
		strings.Contains(t, "仅网页") || strings.Contains(t, "仅限") ||
		strings.Contains(t, "部分") || strings.Contains(tl, "originals") ||
		strings.Contains(tl, "partial") || strings.Contains(tl, "web only"):
		return model.StatusPartial
	case strings.Contains(t, "解锁") || strings.Contains(t, "允许") ||
		strings.Contains(t, "可用") || strings.Contains(t, "原生") ||
		strings.Contains(tl, "unlocked") || tl == "yes" ||
		strings.HasPrefix(tl, "yes(") || tl == "ok" || strings.HasPrefix(tl, "ok("):
		return model.StatusSuccess
	}
	if r, g, b, ok := parseCSSColorRGB(background); ok {
		maxC := max(r, max(g, b))
		minC := min(r, min(g, b))
		if maxC-minC <= 20 {
			return model.StatusUnknown
		}
		if g > r+25 && g > b+25 {
			return model.StatusSuccess
		}
		if r > 150 && g > 110 && b < 130 && r >= g-30 {
			return model.StatusPartial
		}
		if r > g+35 && r > b+35 {
			return model.StatusRestricted
		}
	}
	return model.StatusSuccess
}

func parseCSSColorRGB(raw string) (int, int, int, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return 0, 0, 0, false
	}
	switch s {
	case "green", "lime", "lightgreen", "forestgreen", "mediumseagreen":
		return 34, 197, 94, true
	case "yellow", "gold", "orange", "amber", "khaki":
		return 234, 179, 8, true
	case "red", "crimson", "tomato", "firebrick", "indianred":
		return 239, 68, 68, true
	case "gray", "grey", "darkgray", "darkgrey", "lightgray", "lightgrey", "silver":
		return 148, 163, 184, true
	}
	if strings.HasPrefix(s, "#") {
		hexStr := s[1:]
		switch len(hexStr) {
		case 3:
			r, err1 := strconv.ParseInt(strings.Repeat(hexStr[0:1], 2), 16, 32)
			g, err2 := strconv.ParseInt(strings.Repeat(hexStr[1:2], 2), 16, 32)
			b, err3 := strconv.ParseInt(strings.Repeat(hexStr[2:3], 2), 16, 32)
			if err1 == nil && err2 == nil && err3 == nil {
				return int(r), int(g), int(b), true
			}
		case 6, 8:
			r, err1 := strconv.ParseInt(hexStr[0:2], 16, 32)
			g, err2 := strconv.ParseInt(hexStr[2:4], 16, 32)
			b, err3 := strconv.ParseInt(hexStr[4:6], 16, 32)
			if err1 == nil && err2 == nil && err3 == nil {
				return int(r), int(g), int(b), true
			}
		}
		return 0, 0, 0, false
	}
	if (strings.HasPrefix(s, "rgb(") || strings.HasPrefix(s, "rgba(")) && strings.HasSuffix(s, ")") {
		inner := s[strings.IndexByte(s, '(')+1 : len(s)-1]
		parts := strings.Split(inner, ",")
		if len(parts) >= 3 {
			r, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
			g, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
			b, err3 := strconv.Atoi(strings.TrimSpace(parts[2]))
			if err1 == nil && err2 == nil && err3 == nil {
				return r, g, b, true
			}
		}
	}
	return 0, 0, 0, false
}

func clampToContextDeadline(ctx context.Context, want, fallback time.Duration) time.Duration {
	if want <= 0 {
		want = fallback
	}
	if want <= 0 {
		want = DefaultSingleTimeout
	}
	if dl, ok := ctx.Deadline(); ok {
		rem := time.Until(dl)
		if rem <= 0 {
			return time.Millisecond
		}
		if rem < want {
			return rem
		}
	}
	return want
}

func jsArgString(args []goja.Value, idx int) string {
	if len(args) <= idx || args[idx] == nil || goja.IsUndefined(args[idx]) || goja.IsNull(args[idx]) {
		return ""
	}
	return args[idx].String()
}

func jsObjString(obj *goja.Object, name string) string {
	v := obj.Get(name)
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return ""
	}
	return v.String()
}

func boundedColorProp(obj *goja.Object, name string) string {
	s := strings.TrimSpace(jsObjString(obj, name))
	if len(s) > scriptMaxColorLen {
		s = s[:scriptMaxColorLen]
	}
	return s
}

func exportFloat(v goja.Value) (float64, bool) {
	switch x := v.Export().(type) {
	case float64:
		return x, true
	case int64:
		return float64(x), true
	case int:
		return float64(x), true
	default:
		return 0, false
	}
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
