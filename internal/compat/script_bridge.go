package compat

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/netinfo"
)

const shioneBridgePrefix = "SHIONE_V1:"

type bridgeScriptPayload struct {
	Status       string           `json:"status"`
	Text         string           `json:"text,omitempty"`
	Summary      string           `json:"summary,omitempty"`
	Evidence     string           `json:"evidence,omitempty"`
	Region       string           `json:"region,omitempty"`
	RegionSource string           `json:"region_source,omitempty"`
	SiteRegion   string           `json:"site_region,omitempty"`
	PartialLabel string           `json:"partial_label,omitempty"`
	Message      string           `json:"message,omitempty"`
	HasValue     bool             `json:"has_value,omitempty"`
	Value        float64          `json:"value,omitempty"`
	IPQuality    *model.IPQuality `json:"ip_quality,omitempty"`
}

type bridgedScriptPlan struct {
	ItemID   string
	ScriptID string
	Script   Script
	User     bool // true for verbatim user MiaoSpeed scripts
}

func isBridgedServiceItem(id string) bool {
	switch id {
	case engine.ServiceNetflix, engine.ServiceYouTube, engine.ServiceDisney,
		engine.ServiceChatGPT, engine.ServiceOpenAI, engine.ServiceClaude,
		engine.ServiceCopilot, engine.ServiceSpotify, engine.ServiceTikTok,
		engine.ServiceViu, engine.ServiceBilibili, engine.ServiceWiki:
		return true
	default:
		return false
	}
}

func isBridgedNetworkItem(id string) bool {
	switch id {
	case engine.ItemIPRisk, engine.ItemSSH22, engine.ItemDNSRegion:
		return true
	default:
		return false
	}
}

func isBridgedScriptItem(id string) bool {
	return isBridgedServiceItem(id) ||
		isBridgedNetworkItem(id) ||
		strings.HasPrefix(id, model.CustomProbeItemPrefix) ||
		strings.HasPrefix(id, "script.")
}

func bridgeScriptID(itemID string) string {
	sanitized := strings.NewReplacer(".", "_", ":", "_").Replace(itemID)
	sum := sha256.Sum256([]byte(itemID))
	return "shione_" + sanitized + "_" + hex.EncodeToString(sum[:4])
}

func buildBridgedScript(
	itemID string,
	customProbes map[string]model.CustomProbe,
	userScripts map[string]engine.ScriptSource,
	defaultTimeoutMS uint64,
) (bridgedScriptPlan, bool) {
	if defaultTimeoutMS == 0 {
		defaultTimeoutMS = 10000
	}
	scriptID := bridgeScriptID(itemID)

	if isBridgedServiceItem(itemID) {
		src := builtinServiceBridgeJS(itemID)
		if src == "" {
			return bridgedScriptPlan{}, false
		}
		return bridgedScriptPlan{
			ItemID:   itemID,
			ScriptID: scriptID,
			Script: Script{
				ID:            scriptID,
				Type:          "media",
				Content:       src,
				TimeoutMillis: defaultTimeoutMS,
			},
		}, true
	}

	if isBridgedNetworkItem(itemID) {
		src := builtinNetworkBridgeJS(itemID)
		if src == "" {
			return bridgedScriptPlan{}, false
		}
		return bridgedScriptPlan{
			ItemID:   itemID,
			ScriptID: scriptID,
			Script: Script{
				ID:            scriptID,
				Type:          "ip",
				Content:       src,
				TimeoutMillis: defaultTimeoutMS,
			},
		}, true
	}

	if strings.HasPrefix(itemID, model.CustomProbeItemPrefix) {
		probe, ok := customProbes[itemID]
		if !ok {
			return bridgedScriptPlan{}, false
		}
		timeoutMS := defaultTimeoutMS
		if probe.TimeoutSeconds > 0 {
			timeoutMS = uint64(probe.TimeoutSeconds) * 1000
		}
		src := buildCustomProbeBridgeJS(probe.Normalized())
		return bridgedScriptPlan{
			ItemID:   itemID,
			ScriptID: scriptID,
			Script: Script{
				ID:            scriptID,
				Type:          "media",
				Content:       src,
				TimeoutMillis: timeoutMS,
			},
		}, true
	}

	if strings.HasPrefix(itemID, "script.") {
		src, ok := userScripts[itemID]
		if !ok || !src.Script.Enabled || strings.TrimSpace(src.Source) == "" {
			return bridgedScriptPlan{}, false
		}
		timeoutMS := defaultTimeoutMS
		if src.Script.Timeout > 0 {
			timeoutMS = uint64(src.Script.Timeout.Milliseconds())
		}
		verbatim := isMiaoSpeedUserScript(src.Script.Format, src.Source)
		content := src.Source
		if !verbatim {
			content = wrapShioneExportAsMiaoSpeedJS(src.Source)
		}
		return bridgedScriptPlan{
			ItemID:   itemID,
			ScriptID: scriptID,
			User:     verbatim,
			Script: Script{
				ID:            scriptID,
				Type:          "media",
				Content:       content,
				TimeoutMillis: timeoutMS,
			},
		}, true
	}

	return bridgedScriptPlan{}, false
}

var (
	reHandlerDecl = regexp.MustCompile(`\bfunction\s+handler\s*\(`)
	reHandlerVar  = regexp.MustCompile(`\b(?:var|let|const)\s+handler\s*=`)
	reExportDecl  = regexp.MustCompile(`\bfunction\s+Export\s*\(`)
	reExportVar   = regexp.MustCompile(`\b(?:var|let|const)\s+Export\s*=`)
)

func isMiaoSpeedUserScript(format, source string) bool {
	switch model.NormalizeScriptFormat(format) {
	case model.ScriptFormatMiaoSpeed:
		return true
	case model.ScriptFormatShione:
		return false
	default:
		hasExport := reExportDecl.MatchString(source) || reExportVar.MatchString(source)
		hasHandler := reHandlerDecl.MatchString(source) || reHandlerVar.MatchString(source)
		return hasHandler && !hasExport
	}
}

func wrapShioneExportAsMiaoSpeedJS(source string) string {
	return `
var _msFetch = typeof fetch === "function" ? fetch : null;
function handler() {
  function __request(url, method, headers, path, bodyBytes) {
    var t0 = Date.now();
    var reqUrl = String(url || "");
    if (path && reqUrl.indexOf("://") >= 0) {
      try {
        var m = reqUrl.match(/^([a-zA-Z]+:\/\/[^\/]+)/);
        if (m) {
          reqUrl = m[1] + (String(path).charAt(0) === "/" ? path : "/" + path);
        }
      } catch (e) {}
    }
    if (!_msFetch) {
      return { status: 0, error: "fetch unavailable", duration_ms: 0, body: "", headers: {}, final_url: reqUrl, host: "", proto: "" };
    }
    var r = _msFetch(reqUrl, {
      method: method || "GET",
      headers: headers || {},
      timeout: 8000
    });
    var dur = Date.now() - t0;
    if (!r) {
      return { status: 0, error: "request failed", duration_ms: dur, body: "", headers: {}, final_url: reqUrl, host: "", proto: "" };
    }
    var host = "";
    try {
      var hm = String(r.url || reqUrl).match(/^[a-zA-Z]+:\/\/([^\/]+)/);
      if (hm) host = hm[1];
    } catch (e) {}
    return {
      status: Number(r.statusCode || 0),
      proto: "HTTP/1.1",
      host: host,
      duration_ms: dur,
      body: String(r.body || ""),
      headers: r.headers || {},
      final_url: String(r.url || reqUrl),
      error: ""
    };
  }
  try {
    var out = (function() {
` + source + `
      var ctx = { base_url: "" };
      if (typeof setup === "function") {
        setup(ctx);
      }
      if (typeof Export !== "function") {
        return { __shioneErr: "Export() not defined" };
      }
      return Export(ctx);
    })();
    if (out && out.__shioneErr) {
      return { text: "SHIONE_V1:" + JSON.stringify({ status: "failed", message: String(out.__shioneErr) }), color: "#ffffff", background: "#ef4444" };
    }
    if (!out || typeof out !== "object") {
      return { text: "SHIONE_V1:" + JSON.stringify({ status: "failed", message: "Export() returned invalid value" }), color: "#ffffff", background: "#ef4444" };
    }
    var payload = {
      status: out.restricted ? "restricted" : (out.success ? "success" : "failed"),
      text: out.text != null ? String(out.text) : "",
      message: out.text != null ? String(out.text) : ""
    };
    if (typeof out.value === "number" && isFinite(out.value)) {
      payload.has_value = true;
      payload.value = out.value;
    }
    var bg = payload.status === "success" ? "#22c55e" : (payload.status === "restricted" ? "#ef4444" : "#64748b");
    return { text: "SHIONE_V1:" + JSON.stringify(payload), color: "#ffffff", background: bg };
  } catch (e) {
    return { text: "SHIONE_V1:" + JSON.stringify({ status: "failed", message: String(e) }), color: "#ffffff", background: "#ef4444" };
  }
}
`
}

const bridgeJSCommon = `
var _safeParse = (typeof safeParse === "function") ? safeParse : function(s) {
  try { return JSON.parse(String(s || "")); } catch (e) { return null; }
};
var _get = (typeof get === "function") ? get : function(obj, path, defVal) {
  if (obj == null) return defVal;
  var parts = String(path || "").split(".");
  var cur = obj;
  for (var i = 0; i < parts.length; i++) {
    if (cur == null || typeof cur !== "object" || !(parts[i] in cur)) return defVal;
    cur = cur[parts[i]];
  }
  return cur === undefined ? defVal : cur;
};
function _out(obj, bg) {
  return {
    text: "SHIONE_V1:" + JSON.stringify(obj),
    color: "#ffffff",
    background: bg || (obj.status === "success" ? "#22c55e" : (obj.status === "partial" ? "#eab308" : (obj.status === "restricted" ? "#ef4444" : "#64748b")))
  };
}
function _hdr(r, name) {
  if (!r || !r.headers) return "";
  var want = String(name || "").toLowerCase();
  for (var k in r.headers) {
    if (String(k).toLowerCase() === want) {
      var v = r.headers[k];
      return Array.isArray(v) ? v.join("\n") : String(v || "");
    }
  }
  return "";
}
function _cc(s) {
  s = String(s || "").trim().toUpperCase();
  if (/^[A-Z]{2}$/.test(s) && s !== "XX" && s !== "ZZ" && s !== "T1") return s;
  return "";
}
function _traceLoc(r) {
  if (!r || !r.body) return "";
  var m = String(r.body).match(/(?:^|\n)loc=([A-Za-z]{2})\b/);
  return m ? _cc(m[1]) : "";
}
function _isCF(r) {
  if (!r) return false;
  if (_hdr(r, "cf-mitigated").toLowerCase() === "challenge") return true;
  if (r.statusCode !== 403 && r.statusCode !== 503 && r.statusCode !== 429) return false;
  var b = String(r.body || "").toLowerCase();
  var markers = ["just a moment", "attention required", "cf-browser-verification", "checking your browser", "verify you are human", "challenge-platform", "turnstile"];
  for (var i = 0; i < markers.length; i++) {
    if (b.indexOf(markers[i]) >= 0) return true;
  }
  return false;
}
`

func builtinServiceBridgeJS(itemID string) string {
	switch itemID {
	case engine.ServiceNetflix:
		return bridgeJSCommon + `
function handler() {
  var hdrs = { "User-Agent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36", "Accept-Language": "en-US,en;q=0.9" };
  var r1 = fetch("https://www.netflix.com/title/81280792", { headers: hdrs, timeout: 8000 });
  if (!r1) return _out({ status: "failed", summary: "经节点连接服务失败", message: "fetch failed" });
  if (r1.statusCode === 429) return _out({ status: "unknown", summary: "服务限流" });
  if (r1.statusCode === 200) {
    var b = String(r1.body || "");
    var m = b.match(/"countryCode":"([A-Za-z]{2})"/) || b.match(/"currentCountry":"([A-Za-z]{2})"/) || String(r1.url || "").match(/netflix\.com\/([a-z]{2})(?:-|\/)/i);
    var cc = m ? _cc(m[1]) : "";
    return _out({ status: "success", summary: "完整解锁", evidence: "http_probe_full", region: cc, region_source: "目录地区" });
  }
  var r2 = fetch("https://www.netflix.com/title/80018499", { headers: hdrs, timeout: 8000 });
  if (!r2) return _out({ status: "failed", summary: "经节点连接服务失败", message: "fetch failed" });
  if (r2.statusCode === 200) {
    var b2 = String(r2.body || "");
    var m2 = b2.match(/"countryCode":"([A-Za-z]{2})"/) || b2.match(/"currentCountry":"([A-Za-z]{2})"/) || String(r2.url || "").match(/netflix\.com\/([a-z]{2})(?:-|\/)/i);
    return _out({ status: "partial", summary: "仅自制", evidence: "http_probe_originals", partial_label: "仅自制", region: m2 ? _cc(m2[1]) : "", region_source: "目录地区" });
  }
  if (r2.statusCode === 403 || r2.statusCode === 404 || r1.statusCode === 403) {
    return _out({ status: "restricted", summary: "地区受限", evidence: "http_probe_restricted" });
  }
  return _out({ status: "unknown", summary: "HTTP " + r2.statusCode });
}
`
	case engine.ServiceYouTube:
		return bridgeJSCommon + `
function handler() {
  var r = fetch("https://www.youtube.com/premium", { headers: { "User-Agent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/124.0.0.0 Safari/537.36", "Accept-Language": "en-US,en;q=0.9" }, timeout: 8000 });
  if (!r) return _out({ status: "failed", summary: "经节点连接服务失败" });
  if (r.statusCode === 429) return _out({ status: "unknown", summary: "服务限流" });
  var b = String(r.body || "");
  if (b.indexOf("YouTube Premium is not available in your country") >= 0 || b.indexOf("not available in your country") >= 0) {
    return _out({ status: "restricted", summary: "地区受限", evidence: "http_probe_restricted" });
  }
  var m = b.match(/"GL":"([A-Za-z]{2})"/) || b.match(/"countryCode":"([A-Za-z]{2})"/) || b.match(/"INNERTUBE_CONTEXT_GL":"([A-Za-z]{2})"/);
  var cc = m ? _cc(m[1]) : "";
  if (r.statusCode === 200 && (cc !== "" || b.indexOf("YouTube Premium") >= 0)) {
    return _out({ status: "success", summary: "完整解锁", evidence: "http_probe_full", region: cc, region_source: "网页市场" });
  }
  return _out({ status: "unknown", summary: "HTTP " + r.statusCode });
}
`
	case engine.ServiceDisney:
		return bridgeJSCommon + `
function handler() {
  var r = fetch("https://www.disneyplus.com/", { headers: { "User-Agent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/124.0.0.0 Safari/537.36", "Accept-Language": "en-US,en;q=0.9" }, timeout: 8000 });
  if (!r) return _out({ status: "failed", summary: "经节点连接服务失败" });
  if (r.statusCode === 429) return _out({ status: "unknown", summary: "服务限流" });
  var u = String(r.url || "");
  var b = String(r.body || "");
  if (u.indexOf("/unavailable") >= 0 || b.indexOf("Disney+ is not available in your region") >= 0 || b.indexOf("Sorry, Disney+ is not available") >= 0) {
    return _out({ status: "restricted", summary: "地区受限", evidence: "http_probe_restricted" });
  }
  if (_isCF(r)) return _out({ status: "unknown", summary: "需要人机验证" });
  if (r.statusCode === 200 || (r.statusCode >= 300 && r.statusCode < 400)) {
    var m = u.match(/disneyplus\.com\/[a-z]{2}-([a-z]{2})\b/i) || b.match(/"countryCode":"([A-Za-z]{2})"/) || b.match(/"region":"([A-Za-z]{2})"/);
    return _out({ status: "success", summary: "完整解锁", evidence: "http_probe_full", region: m ? _cc(m[1]) : "", region_source: "服务区域" });
  }
  if (r.statusCode === 403 || r.statusCode === 451) {
    return _out({ status: "restricted", summary: "地区受限", evidence: "http_probe_restricted" });
  }
  return _out({ status: "unknown", summary: "HTTP " + r.statusCode });
}
`
	case engine.ServiceChatGPT:
		return bridgeJSCommon + `
function handler() {
  var hdrs = { "User-Agent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/124.0.0.0 Safari/537.36" };
  var tr = fetch("https://chatgpt.com/cdn-cgi/trace", { headers: hdrs, timeout: 6000 });
  var loc = _traceLoc(tr);
  var r = fetch("https://chatgpt.com/", { headers: hdrs, timeout: 8000 });
  if (!r) return _out({ status: "failed", summary: "经节点连接服务失败" });
  var b = String(r.body || "").toLowerCase();
  if (b.indexOf("unsupported_country") >= 0 || b.indexOf("not available in your country") >= 0 || b.indexOf("access denied") >= 0) {
    return _out({ status: "restricted", summary: "地区受限", evidence: "http_probe_restricted", region: loc, site_region: loc, region_source: "站点入口" });
  }
  if (r.statusCode === 429) return _out({ status: "unknown", summary: "服务限流", region: loc, site_region: loc });
  if (_isCF(r)) return _out({ status: "unknown", summary: "需要人机验证", region: loc, site_region: loc });
  if (r.statusCode >= 200 && r.statusCode < 400) {
    return _out({ status: "success", summary: "完整解锁", evidence: "http_probe_full", region: loc, site_region: loc, region_source: "站点入口" });
  }
  if (r.statusCode === 403) {
    return _out({ status: "restricted", summary: "地区受限", evidence: "http_probe_restricted", region: loc, site_region: loc, region_source: "站点入口" });
  }
  return _out({ status: "unknown", summary: "HTTP " + r.statusCode, region: loc });
}
`
	case engine.ServiceOpenAI:
		// Never embeds SHIONE_OPENAI_PROBE_KEY or any host secret.
		return bridgeJSCommon + `
function handler() {
  var hdrs = { "User-Agent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/124.0.0.0 Safari/537.36" };
  var tr = fetch("https://api.openai.com/cdn-cgi/trace", { headers: hdrs, timeout: 6000 });
  var loc = _traceLoc(tr);
  var r = fetch("https://api.openai.com/v1/models", { headers: hdrs, timeout: 8000 });
  if (!r) return _out({ status: "failed", summary: "经节点连接服务失败" });
  var b = String(r.body || "").toLowerCase();
  if (b.indexOf("unsupported_country_region_territory") >= 0 || b.indexOf("country, region, or territory not supported") >= 0) {
    return _out({ status: "restricted", summary: "地区受限", evidence: "http_probe_restricted", region: loc, site_region: loc, region_source: "站点入口" });
  }
  if (r.statusCode === 401 || r.statusCode === 200) {
    return _out({ status: "success", summary: "API 可用", evidence: "http_probe_full", region: loc, site_region: loc, region_source: "站点入口" });
  }
  if (r.statusCode === 429) return _out({ status: "unknown", summary: "服务限流", region: loc });
  if (r.statusCode === 403) return _out({ status: "restricted", summary: "地区受限", evidence: "http_probe_restricted", region: loc, site_region: loc });
  return _out({ status: "unknown", summary: "HTTP " + r.statusCode, region: loc });
}
`
	case engine.ServiceClaude:
		return bridgeJSCommon + `
function handler() {
  var hdrs = { "User-Agent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/124.0.0.0 Safari/537.36" };
  var tr = fetch("https://claude.ai/cdn-cgi/trace", { headers: hdrs, timeout: 6000 });
  var loc = _traceLoc(tr);
  var r = fetch("https://claude.ai/login", { headers: hdrs, timeout: 8000 });
  if (!r) return _out({ status: "failed", summary: "经节点连接服务失败" });
  var u = String(r.url || "").toLowerCase();
  var b = String(r.body || "").toLowerCase();
  if (u.indexOf("/unavailable") >= 0 || b.indexOf("app unavailable") >= 0 || b.indexOf("not available in your country") >= 0) {
    return _out({ status: "restricted", summary: "地区受限", evidence: "http_probe_restricted", region: loc, site_region: loc, region_source: "站点入口" });
  }
  if (r.statusCode === 429) return _out({ status: "unknown", summary: "服务限流", region: loc });
  if (_isCF(r)) return _out({ status: "unknown", summary: "需要人机验证", region: loc });
  if (r.statusCode >= 200 && r.statusCode < 400) {
    return _out({ status: "success", summary: "完整解锁", evidence: "http_probe_full", region: loc, site_region: loc, region_source: "站点入口" });
  }
  if (r.statusCode === 403) return _out({ status: "restricted", summary: "地区受限", evidence: "http_probe_restricted", region: loc, site_region: loc });
  return _out({ status: "unknown", summary: "HTTP " + r.statusCode, region: loc });
}
`
	case engine.ServiceCopilot:
		return bridgeJSCommon + `
function handler() {
  var r = fetch("https://copilot.microsoft.com/", { headers: { "User-Agent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/124.0.0.0 Safari/537.36" }, timeout: 8000 });
  if (!r) return _out({ status: "failed", summary: "经节点连接服务失败" });
  var u = String(r.url || "").toLowerCase();
  var b = String(r.body || "");
  if (u.indexOf("cn.bing.com") >= 0 || b.toLowerCase().indexOf("not available in your country") >= 0) {
    return _out({ status: "restricted", summary: "地区受限", evidence: "http_probe_restricted" });
  }
  if (r.statusCode === 429) return _out({ status: "unknown", summary: "服务限流" });
  if (r.statusCode >= 200 && r.statusCode < 400) {
    var m = b.match(/RevIpCC["']?\s*[:=]\s*["']?([A-Za-z]{2})/i) || b.match(/"countryCode":"([A-Za-z]{2})"/);
    return _out({ status: "success", summary: "完整解锁", evidence: "http_probe_full", region: m ? _cc(m[1]) : "", region_source: "站点市场" });
  }
  if (r.statusCode === 403 || r.statusCode === 451) return _out({ status: "restricted", summary: "地区受限", evidence: "http_probe_restricted" });
  return _out({ status: "unknown", summary: "HTTP " + r.statusCode });
}
`
	case engine.ServiceSpotify:
		return bridgeJSCommon + `
function handler() {
  var r = fetch("https://www.spotify.com/", { headers: { "User-Agent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/124.0.0.0 Safari/537.36" }, timeout: 8000 });
  if (!r) return _out({ status: "failed", summary: "经节点连接服务失败" });
  var b = String(r.body || "");
  var u = String(r.url || "");
  if (b.toLowerCase().indexOf("not available in your country") >= 0 || u.indexOf("/unavailable") >= 0) {
    return _out({ status: "restricted", summary: "地区受限", evidence: "http_probe_restricted" });
  }
  if (r.statusCode === 429) return _out({ status: "unknown", summary: "服务限流" });
  if (r.statusCode >= 200 && r.statusCode < 400) {
    var m = u.match(/spotify\.com\/([a-z]{2})-[a-z]{2}\b/i) || b.match(/"geoCountry":"([A-Za-z]{2})"/) || b.match(/"market":"([A-Za-z]{2})"/);
    return _out({ status: "success", summary: "完整解锁", evidence: "http_probe_full", region: m ? _cc(m[1]) : "", region_source: "注册市场" });
  }
  if (r.statusCode === 403) return _out({ status: "restricted", summary: "地区受限", evidence: "http_probe_restricted" });
  return _out({ status: "unknown", summary: "HTTP " + r.statusCode });
}
`
	case engine.ServiceTikTok:
		return bridgeJSCommon + `
function handler() {
  var r = fetch("https://www.tiktok.com/", { headers: { "User-Agent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/124.0.0.0 Safari/537.36" }, timeout: 8000 });
  if (!r) return _out({ status: "failed", summary: "经节点连接服务失败" });
  var b = String(r.body || "");
  var h = _hdr(r, "set-cookie") + "\n" + b;
  if (r.statusCode === 403 || r.statusCode === 451 || b.toLowerCase().indexOf("not available in your region") >= 0) {
    return _out({ status: "restricted", summary: "地区受限", evidence: "http_probe_restricted" });
  }
  if (r.statusCode === 429) return _out({ status: "unknown", summary: "服务限流" });
  var m = h.match(/store_region=([A-Za-z]{2})\b/i) || h.match(/"region":"([A-Za-z]{2})"/) || h.match(/TTRegionCode=([A-Za-z]{2})\b/i);
  if (r.statusCode >= 200 && r.statusCode < 400) {
    return _out({ status: "success", summary: "完整解锁", evidence: "http_probe_full", region: m ? _cc(m[1]) : "", region_source: "站点 Cookie" });
  }
  return _out({ status: "unknown", summary: "HTTP " + r.statusCode });
}
`
	case engine.ServiceViu:
		return bridgeJSCommon + `
function handler() {
  var r = fetch("https://www.viu.com/", { headers: { "User-Agent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/124.0.0.0 Safari/537.36" }, timeout: 8000 });
  if (!r) return _out({ status: "failed", summary: "经节点连接服务失败" });
  var u = String(r.url || "").toLowerCase();
  var b = String(r.body || "").toLowerCase();
  if (u.indexOf("/no-service") >= 0 || b.indexOf("not available in your location") >= 0) {
    return _out({ status: "restricted", summary: "地区受限", evidence: "http_probe_restricted" });
  }
  if (r.statusCode === 429) return _out({ status: "unknown", summary: "服务限流" });
  if (r.statusCode >= 200 && r.statusCode < 400) {
    var m = u.match(/\/ott\/([a-z]{2})\b/i) || u.match(/\/([a-z]{2})\/(?:home|index)/i);
    return _out({ status: "success", summary: "完整解锁", evidence: "http_probe_full", region: m ? _cc(m[1]) : "", region_source: "服务区域" });
  }
  if (r.statusCode === 403) return _out({ status: "restricted", summary: "地区受限", evidence: "http_probe_restricted" });
  return _out({ status: "unknown", summary: "HTTP " + r.statusCode });
}
`
	case engine.ServiceBilibili:
		return bridgeJSCommon + `
function handler() {
  var hdrs = { "User-Agent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/124.0.0.0 Safari/537.36" };
  var r1 = fetch("https://api.bilibili.com/pgc/player/web/playurl?avid=82846771&qn=0&type=&otype=json&ep_id=307247&fourk=1", { headers: hdrs, timeout: 8000 });
  if (!r1) return _out({ status: "failed", summary: "经节点连接服务失败" });
  var j1 = _safeParse(r1.body);
  if (j1 && j1.code === 0) {
    return _out({ status: "success", summary: "完整解锁", evidence: "http_probe_full", region: "CN", region_source: "服务区域" });
  }
  var r2 = fetch("https://api.bilibili.com/pgc/player/web/playurl?avid=18281381&qn=0&type=&otype=json&ep_id=285145&fourk=1", { headers: hdrs, timeout: 8000 });
  var j2 = r2 ? _safeParse(r2.body) : null;
  if (j2 && j2.code === 0) {
    return _out({ status: "partial", summary: "仅海外", evidence: "http_probe_partial", partial_label: "仅海外", region: "HK", region_source: "服务区域" });
  }
  if ((j1 && j1.code === -10403) || (j2 && j2.code === -10403)) {
    return _out({ status: "restricted", summary: "地区受限", evidence: "http_probe_restricted" });
  }
  return _out({ status: "unknown", summary: "HTTP " + r1.statusCode });
}
`
	case engine.ServiceWiki:
		return bridgeJSCommon + `
function handler() {
  var r = fetch("https://en.wikipedia.org/api/rest_v1/page/summary/Go_(programming_language)", { headers: { "User-Agent": "ShioneProbe/1.0" }, timeout: 8000 });
  if (!r) return _out({ status: "failed", summary: "经节点连接服务失败" });
  if (r.statusCode === 200) {
    var j = _safeParse(r.body);
    if (j && j.extract) {
      return _out({ status: "success", summary: "可访问", evidence: "article_extract" });
    }
  }
  if (r.statusCode === 403 || r.statusCode === 451) {
    return _out({ status: "restricted", summary: "地区受限", evidence: "http_probe_restricted" });
  }
  return _out({ status: "unknown", summary: "HTTP " + r.statusCode });
}
`
	default:
		return ""
	}
}

func builtinNetworkBridgeJS(itemID string) string {
	switch itemID {
	case engine.ItemIPRisk:
		return bridgeJSCommon + `
function handler() {
  var urls = ["https://my.ippure.com/v1/info", "https://api.ipapi.is/"];
  for (var i = 0; i < urls.length; i++) {
    var r = fetch(urls[i], { headers: { "User-Agent": "Mozilla/5.0" }, timeout: 6000 });
    if (!r || r.statusCode !== 200) continue;
    var j = _safeParse(r.body);
    if (!j || typeof j !== "object") continue;
    var score = null;
    if (typeof j.fraudScore === "number") score = j.fraudScore;
    else if (typeof j.fraud_score === "number") score = j.fraud_score;
    else if (typeof j.score === "number") score = j.score;
    else if (j.company && typeof j.company.abuser_score === "string") {
      var sm = j.company.abuser_score.match(/([0-9.]+)/);
      if (sm) score = Math.round(Number(sm[1]) * 100);
    }
    var q = {};
    if (score !== null && isFinite(score)) {
      if (score < 0) score = 0;
      if (score > 100) score = 100;
      q.score = score;
      q.risk_level = score <= 20 ? "low" : (score <= 50 ? "medium" : "high");
    }
    if (typeof j.isResidential === "boolean") {
      q.ip_type = j.isResidential ? "residential" : "datacenter";
    } else if (typeof j.is_datacenter === "boolean") {
      q.ip_type = j.is_datacenter ? "datacenter" : "residential";
    }
    if (typeof j.isBroadcast === "boolean") q.native = !j.isBroadcast;
    if (typeof j.is_proxy === "boolean") q.proxy = j.is_proxy;
    if (typeof j.is_vpn === "boolean") q.vpn = j.is_vpn;
    if (typeof j.is_tor === "boolean") q.tor = j.is_tor;
    if (score !== null || q.ip_type || q.native !== undefined || q.proxy !== undefined) {
      var parts = [];
      if (score !== null) parts.push("风险 " + score);
      if (q.ip_type) parts.push(q.ip_type);
      return _out({
        status: "success",
        has_value: score !== null,
        value: score !== null ? score : 0,
        text: parts.join(" · ") || "OK",
        message: "IPRiskScore",
        ip_quality: q
      });
    }
  }
  return _out({ status: "unknown", message: "ip risk endpoints returned no usable data" });
}
`
	case engine.ItemSSH22:
		return bridgeJSCommon + `
function handler() {
  if (typeof netcat !== "function") {
    return _out({ status: "unknown", message: "remote runtime does not expose netcat" });
  }
  var r = netcat("tcp://github.com:22", "SSH-2.0-Shione\r\n", { timeout: 5000 });
  if (!r || r.error) {
    var msg = String((r && r.error) || "ssh22 dial failed");
    if (msg.toLowerCase().indexOf("timeout") >= 0 || msg.toLowerCase().indexOf("deadline") >= 0) {
      return _out({ status: "timeout", message: msg });
    }
    return _out({ status: "failed", message: msg });
  }
  var data = String(r.data || "");
  if (data.indexOf("SSH-") >= 0) {
    return _out({ status: "success", has_value: true, value: 1, text: "SSH 可达" });
  }
  return _out({ status: "success", has_value: true, value: 0, text: "非 SSH 服务" });
}
`
	case engine.ItemDNSRegion:
		return bridgeJSCommon + `
function handler() {
  var r = fetch("https://edns.ip-api.com/json", { headers: { "User-Agent": "Mozilla/5.0" }, timeout: 6000 });
  if (!r) return _out({ status: "failed", message: "edns request failed" });
  if (r.statusCode !== 200) return _out({ status: "unknown", message: "edns HTTP " + r.statusCode });
  var j = _safeParse(r.body);
  var geo = String(_get(j, "dns.geo", "") || "").trim();
  var ip = String(_get(j, "dns.ip", "") || "").trim();
  if (!geo && !ip) {
    return _out({ status: "unknown", message: "edns response missing dns info" });
  }
  return _out({ status: "success", text: geo || ip, message: ip ? ("dns_ip=" + ip) : "" });
}
`
	default:
		return ""
	}
}

type customProbeJSConfig struct {
	URL                string            `json:"url"`
	Method             string            `json:"method"`
	Headers            map[string]string `json:"headers,omitempty"`
	Body               string            `json:"body,omitempty"`
	NoRedir            bool              `json:"noRedir"`
	TimeoutMS          int               `json:"timeoutMs"`
	Restricted         model.ProbeMatch  `json:"restricted"`
	Full               model.ProbeMatch  `json:"full"`
	Partial            model.ProbeMatch  `json:"partial"`
	RestrictedURLRegex string            `json:"restrictedUrlRegex,omitempty"`
	FullURLRegex       string            `json:"fullUrlRegex,omitempty"`
	PartialURLRegex    string            `json:"partialUrlRegex,omitempty"`
	PartialLabel       string            `json:"partialLabel,omitempty"`
	RegionRegex        string            `json:"regionRegex,omitempty"`
	RegionSource       string            `json:"regionSource,omitempty"`
}

func buildCustomProbeBridgeJS(probe model.CustomProbe) string {
	cfg := customProbeJSConfig{
		URL:                probe.URL,
		Method:             probe.EffectiveMethod(),
		Headers:            probe.Headers,
		Body:               probe.Body,
		NoRedir:            !probe.ShouldFollowRedirects(),
		TimeoutMS:          probe.EffectiveTimeoutSeconds() * 1000,
		Restricted:         probe.Restricted,
		Full:               probe.Full,
		Partial:            probe.Partial,
		RestrictedURLRegex: probe.RestrictedURLRegex,
		FullURLRegex:       probe.FullURLRegex,
		PartialURLRegex:    probe.PartialURLRegex,
		PartialLabel:       probe.PartialLabel,
		RegionRegex:        probe.RegionRegex,
		RegionSource:       probe.EffectiveRegionSource(),
	}
	cfgJSON, _ := json.Marshal(cfg)
	return bridgeJSCommon + `
var _cfg = ` + string(cfgJSON) + `;
function _compileRe(pat) {
  pat = String(pat || "").trim();
  if (!pat) return null;
  var flags = "";
  var m = pat.match(/^\(\?([ims]+)\)/);
  if (m) {
    var f = m[1];
    if (f.indexOf("i") >= 0) flags += "i";
    if (f.indexOf("m") >= 0) flags += "m";
    pat = pat.slice(m[0].length);
  }
  try { return new RegExp(pat, flags); } catch (e) { return null; }
}
function _formatHeaders(h) {
  if (!h) return "";
  var keys = Object.keys(h).sort();
  var out = "";
  for (var i = 0; i < keys.length; i++) {
    var k = keys[i];
    var vals = Array.isArray(h[k]) ? h[k] : String(h[k] || "").split("\n");
    for (var j = 0; j < vals.length; j++) {
      out += k + ": " + vals[j] + "\n";
    }
  }
  return out;
}
function _tierEmpty(m) {
  if (!m) return true;
  return (!m.status_codes || m.status_codes.length === 0) &&
    !String(m.body_regex || "").trim() &&
    !String(m.header_regex || "").trim() &&
    !String(m.url_regex || "").trim();
}
function _matchCond(m, r, headerBlob) {
  if (_tierEmpty(m)) return false;
  if (m.status_codes && m.status_codes.length > 0) {
    var okCode = false;
    for (var i = 0; i < m.status_codes.length; i++) {
      if (Number(m.status_codes[i]) === Number(r.statusCode)) { okCode = true; break; }
    }
    if (!okCode) return false;
  }
  if (String(m.body_regex || "").trim()) {
    var reB = _compileRe(m.body_regex);
    if (!reB || !reB.test(String(r.body || ""))) return false;
  }
  if (String(m.header_regex || "").trim()) {
    var reH = _compileRe(m.header_regex);
    if (!reH || !reH.test(headerBlob)) return false;
  }
  if (String(m.url_regex || "").trim()) {
    var reU = _compileRe(m.url_regex);
    if (!reU || !reU.test(String(r.url || ""))) return false;
  }
  return true;
}
function _matchTier(m, topUrlRe, r, headerBlob) {
  if (_matchCond(m, r, headerBlob)) return true;
  if (String(topUrlRe || "").trim()) {
    var re = _compileRe(topUrlRe);
    if (re && re.test(String(r.url || ""))) return true;
  }
  return false;
}
function handler() {
  var r = fetch(_cfg.url, {
    method: _cfg.method || "GET",
    headers: _cfg.headers || {},
    body: _cfg.body || "",
    noRedir: !!_cfg.noRedir,
    timeout: _cfg.timeoutMs || 8000
  });
  if (!r) return _out({ status: "failed", summary: "经节点连接服务失败", message: "fetch failed" });
  var headerBlob = _formatHeaders(r.headers);
  var finalURL = String(r.url || "").trim();
  var region = "";
  if (String(_cfg.regionRegex || "").trim()) {
    var reR = _compileRe(_cfg.regionRegex);
    if (reR) {
      var src = String(r.body || "");
      if (_cfg.regionSource === "header") src = headerBlob;
      else if (_cfg.regionSource === "url") src = finalURL || String(_cfg.url || "");
      var rm = src.match(reR);
      if (rm && rm.length > 1) {
        for (var i = 1; i < rm.length; i++) {
          var grp = String(rm[i] || "").trim();
          if (grp) { region = grp; break; }
        }
      }
    }
  }
  var staticURLRegion = (_cfg.regionSource === "url") && (!finalURL || finalURL === String(_cfg.url || "").trim());
  var nonSuccessRegion = staticURLRegion ? "" : region;
  if (_matchTier(_cfg.restricted, _cfg.restrictedUrlRegex, r, headerBlob)) {
    return _out({ status: "restricted", summary: "地区受限", evidence: "http_probe_custom", region: nonSuccessRegion });
  }
  if (_matchTier(_cfg.full, _cfg.fullUrlRegex, r, headerBlob)) {
    return _out({ status: "success", summary: "完整解锁", evidence: "http_probe_custom", region: region });
  }
  if (_matchTier(_cfg.partial, _cfg.partialUrlRegex, r, headerBlob)) {
    var lbl = String(_cfg.partialLabel || "").trim() || "部分解锁";
    return _out({ status: "partial", summary: lbl, partial_label: lbl, evidence: "http_probe_custom", region: region });
  }
  if (r.statusCode === 429) {
    return _out({ status: "unknown", summary: "服务限流", region: nonSuccessRegion });
  }
  if (_isCF(r)) {
    return _out({ status: "unknown", summary: "需要人机验证", region: nonSuccessRegion });
  }
  return _out({ status: "unknown", summary: "未命中规则 · HTTP " + r.statusCode, region: nonSuccessRegion });
}
`
}

// decodeScriptMeasurement converts a MiaoSpeed TEST_SCRIPT MatrixResponse into
// a Shione Measurement (and optional ScriptRun). It handles both structured
// SHIONE_V1 bridge payloads and plain/colored MiaoSpeed script results.
func decodeScriptMeasurement(base model.Measurement, res scriptResult, plan bridgedScriptPlan) (model.Measurement, model.ScriptRun) {
	m := base
	m.ScriptColor = strings.TrimSpace(res.Color)
	m.ScriptBackground = strings.TrimSpace(res.Background)
	run := model.ScriptRun{
		TaskID:    base.TaskID,
		NodeID:    base.NodeID,
		BackendID: base.BackendID,
		ScriptID:  plan.ScriptID,
		Version:   "miaospeed",
		StartedAt: time.Now(),
		Duration:  time.Duration(max(res.TimeElapsed, 0)) * time.Millisecond,
	}

	rawText := strings.TrimSpace(res.Text)
	if strings.HasPrefix(rawText, shioneBridgePrefix) {
		var p bridgeScriptPayload
		if err := json.Unmarshal([]byte(strings.TrimPrefix(rawText, shioneBridgePrefix)), &p); err == nil {
			m = applyBridgePayload(m, p)
			run.Status = m.Status
			run.Message = m.Message
			return m, run
		}
	}

	// Plain or native MiaoSpeed script output.
	if rawText == "" {
		m.Status = model.StatusUnknown
		m.Message = "script returned empty output"
		run.Status = m.Status
		run.Message = m.Message
		return m, run
	}
	m.HasText = true
	m.Text = rawText
	m.Status = engine.ClassifyScriptResult(rawText, m.ScriptBackground)
	switch m.Status {
	case model.StatusFailed:
		m.FailureOwner = model.OwnerScript
		m.Message = rawText
	case model.StatusRestricted:
		if strings.HasPrefix(m.ItemID, "service.") {
			m.FailureOwner = model.OwnerService
			if strings.HasPrefix(m.ItemID, model.CustomProbeItemPrefix) {
				m.Evidence = "http_probe_custom"
			} else {
				m.Evidence = "http_probe_restricted"
			}
		} else {
			m.FailureOwner = model.OwnerScript
		}
		m.Message = rawText
	case model.StatusSuccess:
		if strings.HasPrefix(m.ItemID, "service.") {
			if strings.HasPrefix(m.ItemID, model.CustomProbeItemPrefix) {
				m.Evidence = "http_probe_custom"
			} else {
				m.Evidence = "http_probe_full"
			}
		}
		m.FailureOwner = ""
		m.Message = ""
	case model.StatusPartial:
		if strings.HasPrefix(m.ItemID, "service.") {
			if strings.HasPrefix(m.ItemID, model.CustomProbeItemPrefix) {
				m.Evidence = "http_probe_custom"
			} else {
				m.Evidence = "http_probe_partial"
			}
		}
		m.FailureOwner = ""
		m.Message = rawText
	default:
		m.Message = rawText
	}
	run.Status = m.Status
	run.Message = m.Message
	return m, run
}

func applyBridgePayload(base model.Measurement, p bridgeScriptPayload) model.Measurement {
	m := base
	m.Status = parseBridgeStatus(p.Status)
	m.FailureOwner = ""

	if p.HasValue && !math.IsNaN(p.Value) && !math.IsInf(p.Value, 0) {
		m.HasValue = true
		m.Value = p.Value
	}
	if p.IPQuality != nil {
		m.IPQuality = p.IPQuality.Clone()
	}

	if strings.HasPrefix(m.ItemID, "service.") {
		m.HasText = true
		m.Evidence = strings.TrimSpace(p.Evidence)
		if cc := netinfo.CanonicalCountry(p.Region); cc != "" {
			m.ServiceRegion = cc
		} else if cc := netinfo.CountryCodeFromName(p.Region); cc != "" {
			m.ServiceRegion = cc
		} else if curr := netinfo.CanonicalCurrency(p.Region); curr != "" {
			m.ServiceRegion = curr
		} else {
			m.ServiceRegion = strings.TrimSpace(p.Region)
		}
		if p.RegionSource != "" && !(m.ItemID == model.CustomProbeItemPrefix+"steam_currency" && p.RegionSource == "自定义探测" && netinfo.CanonicalCurrency(m.ServiceRegion) != "") {
			m.RegionSource = p.RegionSource
		}
		if sc := netinfo.CanonicalCountry(p.SiteRegion); sc != "" {
			m.SiteRegion = sc
		}
		m.PartialLabel = strings.TrimSpace(p.PartialLabel)

		summary := strings.TrimSpace(p.Summary)
		if summary == "" {
			summary = strings.TrimSpace(p.Text)
		}
		if summary == "" {
			summary = string(m.Status)
		}
		m.Text = summary
		if m.ServiceRegion != "" {
			m.Text += " · " + m.ServiceRegion
		} else if m.Status == model.StatusSuccess || m.Status == model.StatusPartial || m.Status == model.StatusRestricted {
			m.Text += " · 地区未披露"
		}
		if m.SiteRegion != "" && m.SiteRegion != m.ServiceRegion {
			m.Text += " · 站点入口 " + m.SiteRegion
		}
		m.DescribeServiceRegion()
		m.Message = summary
		if m.Status != model.StatusSuccess && m.Status != model.StatusPartial {
			m.FailureOwner = model.OwnerService
			if m.Status == model.StatusFailed && strings.Contains(summary, "经节点") {
				m.FailureOwner = model.OwnerNode
			}
		}
		return m
	}

	if txt := strings.TrimSpace(p.Text); txt != "" {
		m.HasText = true
		m.Text = txt
	} else if sum := strings.TrimSpace(p.Summary); sum != "" {
		m.HasText = true
		m.Text = sum
	}
	if msg := strings.TrimSpace(p.Message); msg != "" {
		m.Message = msg
	} else if m.Status != model.StatusSuccess {
		m.Message = m.Text
	}
	if m.Status == model.StatusFailed || m.Status == model.StatusTimeout {
		if strings.HasPrefix(m.ItemID, "script.") {
			m.FailureOwner = model.OwnerScript
		} else {
			m.FailureOwner = model.OwnerNode
		}
	} else if m.Status == model.StatusRestricted {
		m.FailureOwner = model.OwnerScript
	}
	return m
}

func parseBridgeStatus(s string) model.MeasurementStatus {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "success", "ok":
		return model.StatusSuccess
	case "partial":
		return model.StatusPartial
	case "restricted":
		return model.StatusRestricted
	case "timeout":
		return model.StatusTimeout
	case "unsupported":
		return model.StatusUnsupported
	case "failed", "error":
		return model.StatusFailed
	default:
		return model.StatusUnknown
	}
}
