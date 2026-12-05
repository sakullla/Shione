import {
  api,
  post,
  put,
  el,
  field,
  form,
  input,
  check,
  toggleSwitch,
  btn,
  submit,
  head,
  panel,
  empty,
  note,
  split,
  bytes,
  groupLabel,
  state,
  enc,
  route,
  openBookmark,
  reload,
  show,
  link,
  table,
  select,
  icon,
  sectionHead,
  stat,
  tone,
  friendlyMessage,
  retentionLabel,
  fieldError,
  clearFieldErrors,
  clearUnsaved,
  validateNumbers,
  openModal,
  t,
  lang,
} from "./ui.js";
import { itemLabel } from "./i18n.js";

const picked = (fd, key) => fd.getAll(key).map(String);

function limitValueFromString(raw) {
  const value = String(raw ?? "").trim();
  return value === "" ? undefined : Math.round(Number(value) * 1048576);
}

// speedFor combines the effective durations of the chosen backends: the
// smallest default and the smallest limit (0 = unlimited) so one value is
// accepted by all of them. Backends whose durations come from koipy have no
// entry and are ignored.
export function speedFor(backendSpeed, ids) {
  const list = (ids || []).map((id) => backendSpeed?.[id]).filter(Boolean);
  if (!list.length) return null;
  const smallest = (values) => {
    const set = values.filter((v) => v > 0);
    return set.length ? Math.min(...set) : 0;
  };
  return {
    download: {
      default: smallest(list.map((s) => s.default_download_seconds || 0)),
      max: smallest(list.map((s) => s.max_download_seconds || 0)),
    },
    upload: {
      default: smallest(list.map((s) => s.default_upload_seconds || 0)),
      max: smallest(list.map((s) => s.max_upload_seconds || 0)),
    },
  };
}

function maxConcurrencyFor(maxMap, ids) {
  const list = (ids || []).map((id) => Number(maxMap?.[id] || 0)).filter((n) => n > 0);
  return list.length ? Math.min(...list) : 0;
}

function numberField(label, key, value, extra = {}) {
  return field(label, input(key, "number", value ?? "", { min: 0, ...extra }));
}

const categoryName = {
  connectivity: "连通性",
  bandwidth: "带宽测速",
  topology: "网络拓扑",
  service: "流媒体与 AI 解锁",
  custom_service: "自定义服务探测",
  script: "扩展脚本",
};

const PROTOCOL_CHOICES = [
  "vmess",
  "vless",
  "trojan",
  "ss",
  "ssr",
  "hysteria",
  "hy2",
  "tuic",
  "anytls",
  "socks5",
  "http",
  "wireguard",
];

const QUICK_DURATION_SECONDS = [5, 10, 15, 30];

const SORT_OPTIONS = [
  ["original", "原提交顺序"],
  ["name", "节点名称"],
  ["latency_asc", "延迟升序"],
  ["download_desc", "下载降序"],
  ["upload_desc", "上传降序"],
  ["unlocks_desc", "解锁数降序"],
];

const legacyWarningSuffix =
  " 使用旧版执行器，测速流量可能无法统计，开始后也可能无法中止。";
const meteredRestrictionSuffix =
  " 暂时不能执行限额测速。请选择其他执行位置，或改做轻量检查。";

export function summarizeWarnings(warnings) {
  const list = Array.isArray(warnings) ? warnings : [];
  const legacyNames = [];
  const legacySeen = new Set();
  const others = [];
  const otherSeen = new Set();
  for (const raw of list) {
    const s = String(raw || "").trim();
    if (!s) continue;
    if (s.endsWith(legacyWarningSuffix)) {
      const name = s.slice(0, -legacyWarningSuffix.length).trim();
      if (name && !legacySeen.has(name)) {
        legacySeen.add(name);
        legacyNames.push(name);
      }
      continue;
    }
    if (!otherSeen.has(s)) {
      otherSeen.add(s);
      others.push(t(s));
    }
  }
  const out = [];
  if (legacyNames.length) {
    out.push(
      t(
        "{0} 使用旧版执行器，测速流量可能无法统计，开始后也可能无法中止。",
        legacyNames.join(lang === "en" ? ", " : "、"),
      ),
    );
  }
  return out.concat(others);
}

export function summarizeRestrictions(restrictions) {
  const list = Array.isArray(restrictions) ? restrictions : [];
  const meteredNames = [];
  const meteredSeen = new Set();
  const others = [];
  const otherSeen = new Set();
  for (const raw of list) {
    const s = String(raw || "").trim();
    if (!s) continue;
    if (s.endsWith(meteredRestrictionSuffix)) {
      const name = s.slice(0, -meteredRestrictionSuffix.length).trim();
      if (name && !meteredSeen.has(name)) {
        meteredSeen.add(name);
        meteredNames.push(name);
      }
      continue;
    }
    if (!otherSeen.has(s)) {
      otherSeen.add(s);
      others.push(t(s));
    }
  }
  const out = [];
  if (meteredNames.length) {
    out.push(
      t(
        "{0} 暂时不能执行限额测速。请选择其他执行位置，或改做轻量检查。",
        meteredNames.join(lang === "en" ? ", " : "、"),
      ),
    );
  }
  return out.concat(others);
}

function formatImportFailure(x) {
  if (!x) return "";
  if (x.code === "protocol_unsupported" && x.protocol) {
    return t(
      "暂不支持 {0}:// 分享链接。请改用订阅链接、支持的分享链接（vmess/vless/trojan/ss/hy2/tuic/anytls/http）或 Clash/Mihomo YAML 配置。",
      String(x.protocol).toLowerCase(),
    );
  }
  const raw = x.reason || x.message || "";
  return (
    friendlyMessage(raw) ||
    friendlyMessage(x.code) ||
    t(raw || x.code || "无法识别")
  );
}

function uniqueFailureMessages(p) {
  const msgs = [];
  const seen = new Set();
  const push = (m) => {
    if (m && !seen.has(m)) {
      seen.add(m);
      msgs.push(m);
    }
  };
  const unsupportedProtocols = [
    ...new Set(
      (p?.invalid || [])
        .filter((x) => x.code === "protocol_unsupported" && x.protocol)
        .map((x) => String(x.protocol).toLowerCase()),
    ),
  ];
  if (unsupportedProtocols.length) {
    push(
      t(
        "暂不支持 {0}:// 分享链接。请改用订阅链接、支持的分享链接（vmess/vless/trojan/ss/hy2/tuic/anytls/http）或 Clash/Mihomo YAML 配置。",
        unsupportedProtocols.join(" / "),
      ),
    );
  }
  for (const x of p?.failures || []) {
    if (
      unsupportedProtocols.length &&
      (x.code === "protocol_unsupported" || x.code === "empty_node_set")
    ) {
      continue;
    }
    push(formatImportFailure(x));
  }
  return msgs;
}

function detectInputKind(raw) {
  const v = raw.trim();
  if (!v) return "";
  if (/^https?:\/\/\S+$/i.test(v)) return t("已识别：单条 HTTP(S) 链接");
  if (/^\s*proxies\s*:/m.test(v)) return t("已识别：Clash / Mihomo YAML 配置");
  const lines = v.split(/\r?\n/).map((x) => x.trim()).filter(Boolean);
  const links = lines.filter((l) =>
    /^(vmess|vless|trojan|ss|hysteria|hysteria2|hy2|tuic|anytls|https?):\/\//i.test(l),
  );
  if (links.length > 0) return t("已识别：{0} 条分享链接", links.length);
  const unsupportedLinks = lines.filter((l) => /^(ssr|socks5?):\/\//i.test(l));
  if (unsupportedLinks.length > 0) {
    const scheme = unsupportedLinks[0].split("://")[0].toLowerCase();
    return t(
      "暂不支持 {0}:// 分享链接。请改用订阅链接、支持的分享链接（vmess/vless/trojan/ss/hy2/tuic/anytls/http）或 Clash/Mihomo YAML 配置。",
      scheme,
    );
  }
  if (/^[A-Za-z0-9+/=_-]{32,}$/.test(v.replace(/\s+/g, "")))
    return t("已识别：Base64 编码订阅");
  return t("已输入 {0} 行文本", lines.length);
}

const singleHTTP = (value) => /^https?:\/\/\S+$/i.test(String(value || "").trim());

// backendOption renders one selectable execution backend: name, kind,
// version/platform, how many items it can run, and its state. Offline
// backends cannot be picked and say why; hidden backends (administrators
// only) carry a badge.
function backendOption(b, checked, maxConc, name = "backends", { itemsAvailable = -1 } = {}) {
  const kind =
    b.kind === "local" ? t("本机") : b.kind === "agent" ? t("反向") : t("远端");
  const offline = b.state === "offline";
  const status = offline
    ? t("离线")
    : b.state === "online"
      ? t("在线")
      : t("服务受限");
  const statusTone = tone(b.state);
  const meta = [
    kind,
    b.version && t("版本 {0}", b.version),
    b.platform,
    maxConc > 0 && t("并发上限 {0}", maxConc),
    itemsAvailable >= 0 && t("可执行 {0} 项", itemsAvailable),
  ].filter(Boolean);
  return el(
    "label",
    {
      class: "option-card backend-card" + (offline ? " is-offline" : ""),
      "data-backend": b.id,
    },
    el("input", {
      type: "checkbox",
      name,
      value: b.id,
      checked,
      disabled: offline,
    }),
    icon("server", "icon option-icon"),
    el(
      "span",
      { class: "option-main" },
      el("strong", { title: b.name || b.id }, b.name || b.id),
      el("small", { title: meta.join(" · ") }, meta.join(" · ")),
      offline && el("small", { class: "option-reason" }, t("离线，暂不可选")),
      !offline &&
        b.targets_missing &&
        el("small", { class: "option-reason" }, t("未配置检测目标，仅可执行不依赖目标的检测项")),
    ),
    el(
      "span",
      { class: "option-badges" },
      b.hidden &&
        el(
          "span",
          { class: "badge info shrink backend-hidden-badge", title: t("已隐藏：仅管理员可见") },
          el("span", { class: "badge-text" }, t("隐藏")),
        ),
      el(
        "span",
        { class: "badge" + (statusTone ? " " + statusTone : "") },
        status,
      ),
    ),
  );
}

// Region shortcuts for the quick filter. Each region is a set of name words
// (matched anywhere, case-insensitive) and short codes matched only when no
// Latin letter touches them, so "TW" does not hit "Network" nor "UK"
// "Ukraine". A tag adds the region's expression as one alternative of the
// include regular expression; the syntax is valid for both the browser and
// the server (RE2), so the count here is what the server keeps.
const REGION_TAGS = [
  ["HK", "香港", ["香港", "hong ?kong", "🇭🇰"], ["hk", "hkg"]],
  ["JP", "日本", ["日本", "japan", "东京", "大阪", "tokyo", "osaka", "🇯🇵"], ["jp", "jpn"]],
  ["SG", "新加坡", ["新加坡", "singapore", "狮城", "🇸🇬"], ["sg", "sgp"]],
  ["TW", "台湾", ["台湾", "taiwan", "台北", "🇹🇼"], ["tw", "twn"]],
  ["US", "美国", ["美国", "united ?states", "洛杉矶", "los ?angeles", "🇺🇸"], ["us", "usa"]],
  ["KR", "韩国", ["韩国", "korea", "首尔", "seoul", "🇰🇷"], ["kr", "kor"]],
  ["GB", "英国", ["英国", "united ?kingdom", "london", "伦敦", "🇬🇧"], ["uk", "gb"]],
  ["DE", "德国", ["德国", "germany", "frankfurt", "法兰克福", "🇩🇪"], ["de"]],
].map(([code, label, words, codes]) => {
  const pattern =
    "(?:" +
    [...words, "(?:^|[^a-z])(?:" + codes.join("|") + ")(?:[^a-z]|$)"].join("|") +
    ")";
  return { code, label, pattern, re: new RegExp(pattern, "iu") };
});

// splitAlternatives splits a regular expression at its top-level "|".
function splitAlternatives(body) {
  const parts = [];
  let depth = 0,
    inClass = false,
    from = 0;
  for (let i = 0; i < body.length; i++) {
    const c = body[i];
    if (c === "\\") {
      i++;
      continue;
    }
    if (inClass) {
      if (c === "]") inClass = false;
      continue;
    }
    if (c === "[") {
      inClass = true;
      if (body[i + 1] === "^") i++;
      if (body[i + 1] === "]") i++;
    } else if (c === "(") depth++;
    else if (c === ")") depth = Math.max(0, depth - 1);
    else if (c === "|" && depth === 0) {
      parts.push(body.slice(from, i));
      from = i + 1;
    }
  }
  parts.push(body.slice(from));
  return parts.filter((p) => p !== "");
}

// regionParts reads an include expression as its alternatives; region
// shortcuts are recognized by their exact expression.
export function regionParts(includeRegex) {
  let s = String(includeRegex || "").trim();
  const insensitive = s.startsWith("(?i)");
  if (insensitive) s = s.slice(4);
  return { insensitive, parts: s ? splitAlternatives(s) : [] };
}

// regionSelected tells whether the region's shortcut is in the expression.
export function regionSelected(includeRegex, code) {
  const region = REGION_TAGS.find((r) => r.code === code);
  const { insensitive, parts } = regionParts(includeRegex);
  return Boolean(region && insensitive && parts.includes(region.pattern));
}

// toggleRegionRegex adds or removes a region alternative. Other alternatives
// typed by the user are kept (any alternative matches, like the include
// keywords); the result is case-insensitive.
export function toggleRegionRegex(includeRegex, code) {
  const region = REGION_TAGS.find((r) => r.code === code);
  if (!region) return includeRegex || "";
  const on = regionSelected(includeRegex, code);
  let { parts } = regionParts(includeRegex);
  parts = on ? parts.filter((p) => p !== region.pattern) : [...parts, region.pattern];
  return parts.length ? "(?i)" + parts.join("|") : "";
}

// re2Unsupported names a construct JavaScript accepts but the server's RE2
// engine rejects: look-around, back-references and \u escapes.
export function re2Unsupported(pattern) {
  const s = String(pattern || "");
  let inClass = false;
  for (let i = 0; i < s.length; i++) {
    const c = s[i];
    if (c === "\\") {
      const n = s[i + 1] || "";
      if (n === "u") return "escape";
      if (!inClass && (/[1-9]/.test(n) || (n === "k" && s[i + 2] === "<"))) return "backref";
      i++;
      continue;
    }
    if (inClass) {
      if (c === "]") inClass = false;
      continue;
    }
    if (c === "[") {
      inClass = true;
      if (s[i + 1] === "^") i++;
      if (s[i + 1] === "]") i++;
      continue;
    }
    if (c === "(" && s[i + 1] === "?") {
      const rest = s.slice(i + 2, i + 4);
      if (rest[0] === "=" || rest[0] === "!" || rest === "<=" || rest === "<!") return "lookaround";
    }
  }
  return "";
}

const normalizeProtocol = (raw) => {
  const p = String(raw || "").trim().toLowerCase();
  return (
    { shadowsocks: "ss", hy2: "hysteria2", hy: "hysteria", wg: "wireguard" }[p] || p
  );
};

// filterRegex compiles a filter regular expression the way the server reads
// it: a leading (?i) makes it case-insensitive. It returns null when empty
// and throws on invalid syntax.
export function filterRegex(pattern) {
  let s = String(pattern || "").trim();
  if (!s) return null;
  let flags = "u";
  if (s.startsWith("(?i)")) {
    s = s.slice(4);
    flags += "i";
  }
  try {
    return new RegExp(s, flags);
  } catch {
    return new RegExp(s, flags.replace("u", ""));
  }
}

// filterMatches mirrors model.Filter.MatchNode so the workbench can count
// the nodes a filter keeps without asking the server again.
export function filterMatches(filter, name, protocol) {
  const f = filter || {};
  const wanted = (f.protocols || []).map(normalizeProtocol).filter(Boolean);
  if (wanted.length && !wanted.includes(normalizeProtocol(protocol))) return false;
  const lower = String(name || "").toLowerCase();
  const inc = (f.include || []).map((x) => String(x).trim().toLowerCase()).filter(Boolean);
  if (inc.length && !inc.some((x) => lower.includes(x))) return false;
  const incRe = filterRegex(f.include_regex);
  if (incRe && !incRe.test(String(name || ""))) return false;
  const exc = (f.exclude || []).map((x) => String(x).trim().toLowerCase()).filter(Boolean);
  if (exc.some((x) => lower.includes(x))) return false;
  const excRe = filterRegex(f.exclude_regex);
  if (excRe && excRe.test(String(name || ""))) return false;
  return true;
}

// regionsOf names the region shortcuts a node name matches.
function regionsOf(name) {
  const s = String(name || "");
  return REGION_TAGS.filter((r) => r.re.test(s)).map((r) => r.code);
}

function itemCategoryKey(item) {
  if (String(item.id || "").startsWith("service.custom.")) return "custom_service";
  return categoryName[item.category] ? item.category : "other";
}

function sortLabel(sortBy) {
  const found = SORT_OPTIONS.find(([v]) => v === (sortBy || "original"));
  return found ? t(found[1]) : t("原提交顺序");
}

function regexError(pattern, label) {
  const s = String(pattern || "").trim();
  if (!s) return "";
  const unsupported = re2Unsupported(s);
  if (unsupported === "lookaround")
    return t("{0}正则表达式使用了服务端不支持的前瞻/后顾写法（如 (?=…)、(?!…)），请改写后重试。", label);
  if (unsupported === "backref")
    return t("{0}正则表达式使用了服务端不支持的反向引用（如 \\1），请改写后重试。", label);
  if (unsupported === "escape")
    return t("{0}正则表达式使用了服务端不支持的 \\u 转义，请直接输入对应字符。", label);
  try {
    filterRegex(s);
    return "";
  } catch {
    return t("{0}正则表达式语法无效，请检查后重试。", label);
  }
}

function validateRegexClient(pattern, label) {
  const message = regexError(pattern, label);
  if (message) throw Error(message);
}

// The sticky launch action bar shares the bottom of the viewport with the
// toast (#notice). While the bar sits near the bottom, publish how far its top
// is from the viewport bottom; workspace.css lifts the toast above it so a
// notice never covers preview/start.
let toastLiftBar = null;
let toastLiftFrame = 0;
let toastLiftObserver = null;
let toastLiftBound = false;
function updateToastLift() {
  toastLiftFrame = 0;
  const rootStyle = document.documentElement.style;
  const bar = toastLiftBar;
  if (!bar?.isConnected) {
    rootStyle.removeProperty("--launch-bar-clear");
    return;
  }
  const r = bar.getBoundingClientRect();
  const vh = window.innerHeight;
  // Only a bar in the lower band (where the toast lives) needs clearance.
  const lift = r.height > 0 && r.top < vh && r.bottom > vh - 220 ? Math.ceil(vh - r.top) : 0;
  rootStyle.setProperty("--launch-bar-clear", lift + "px");
}
function scheduleToastLift() {
  if (!toastLiftFrame) toastLiftFrame = requestAnimationFrame(updateToastLift);
}
function watchActionBar(bar, card) {
  toastLiftBar = bar;
  if (!toastLiftBound) {
    toastLiftBound = true;
    // Capture catches scrolls of any container, not only the window.
    window.addEventListener("scroll", scheduleToastLift, { passive: true, capture: true });
    window.addEventListener("resize", scheduleToastLift);
  }
  toastLiftObserver?.disconnect();
  if (typeof ResizeObserver === "function") {
    // The card changes size when options open/close, which moves the bar.
    toastLiftObserver = new ResizeObserver(scheduleToastLift);
    toastLiftObserver.observe(bar);
    toastLiftObserver.observe(card);
  }
  scheduleToastLift();
}

// Transient state carried from #home "高级自定义" into #new.
let pendingHomeTransfer = null;

function sceneIconFor(id) {
  if (id === "fast") return "zap";
  if (id === "unlock") return "spark";
  if (id === "speed") return "activity";
  if (id === "full") return "layers";
  if (id === "topology") return "globe";
  return "sliders";
}

const SCENE_FALLBACK_DESC = {
  fast: "快速验证节点可用性、TCP 延迟、丢包与出口 IP",
  unlock: "检测主流流媒体与 AI 服务解锁状态及落地地区",
  speed: "测试节点下载与上传带宽速率及出口信息",
  full: "运行当前后端支持的全部可用检测项目",
  default: "按推荐组合快速开展节点检测",
};

function sceneFallbackDesc(id) {
  return SCENE_FALLBACK_DESC[id] || SCENE_FALLBACK_DESC.default;
}

// launchWorkbench renders the streamlined #home quick-launch card or the
// dual-column #new / #rule/{id} focused test workbench.
export function launchWorkbench({
  mode = "new",
  catalog,
  rule = null,
  canSave = true,
  signal,
} = {}) {
  const isHome = mode === "home";
  const groupID = catalog.group_id || state.launch?.group_id || state.group || "";
  const allBackends = catalog.backends || [];
  const onlineBackends = allBackends.filter((b) => b.state !== "offline");
  const offered = catalog.items || [];
  const baseQuickPresets = catalog.quick_presets || [];
  let savedRules = [...(catalog.rules || [])];
  const prefs = catalog.preferences || {};
  const labelMap = new Map(
    offered.map((i) => [i.id, itemLabel(i.label || i.id)]),
  );

  function isItemEnabledForBackends(item, backendIDs) {
    const ids = (backendIDs || []).filter(Boolean);
    if (!ids.length) return Boolean(item.enabled);
    const matrix = catalog.backend_items || {};
    let sawAny = false;
    for (const bid of ids) {
      const m = matrix[bid];
      if (m && Object.hasOwn(m, item.id)) {
        sawAny = true;
        if (m[item.id] === "unavailable") return false;
      }
    }
    return sawAny ? true : Boolean(item.enabled);
  }

  function enabledItemsFor(backendIDs) {
    return offered.filter((i) => isItemEnabledForBackends(i, backendIDs));
  }

  function effectiveQuickPresets(backendIDs) {
    const enabled = enabledItemsFor(backendIDs);
    const enabledSet = new Set(enabled.map((i) => i.id));
    const serviceIDs = enabled
      .filter((i) => i.category === "service" || i.kind === "service")
      .map((i) => i.id);
    const keep = (ids) => [...new Set((ids || []).filter((id) => enabledSet.has(id)))];
    return baseQuickPresets.map((p) => {
      let items;
      if (p.id === "fast") {
        items = keep(["latency.tcp", "connectivity.http", "latency.loss", "topology.exit_ip"]);
      } else if (p.id === "unlock") {
        items = keep(["latency.tcp", "topology.exit_ip", ...serviceIDs]);
      } else if (p.id === "speed") {
        items = keep(["latency.tcp", "bandwidth.download", "bandwidth.upload", "topology.exit_ip"]);
      } else if (p.id === "full") {
        items = enabled.map((i) => i.id);
      } else {
        items = keep(p.items);
      }
      return { ...p, items };
    });
  }

  const canEditRule = (r) =>
    Boolean(
      r &&
        (r.group_id
          ? canSave
          : state.account?.id && r.owner_id === state.account.id),
    );
  const isFallbackDefaultCandidate = (r) =>
    Boolean(
      r?.is_default &&
        (r.group_id ||
          (state.account?.id && r.owner_id === state.account.id)),
    );
  let currentDefaultRuleID = prefs.default_rule_id || "";
  const getEffectiveDefaultID = () =>
    currentDefaultRuleID ||
    savedRules.find((r) => isFallbackDefaultCandidate(r))?.id ||
    "";

  const transfer = mode === "new" ? pendingHomeTransfer : null;
  if (mode === "new") pendingHomeTransfer = null;

  // Determine initial configuration: explicit rule > home transfer > user default rule > user last prefs > defaults
  const defaultRuleID = getEffectiveDefaultID();
  const transferredRule =
    !rule && transfer?.ruleId
      ? savedRules.find((r) => r.id === transfer.ruleId) || null
      : null;
  const initialRule =
    rule ||
    transferredRule ||
    (defaultRuleID ? savedRules.find((r) => r.id === defaultRuleID) : null);

  let activePresetKey = ""; // "preset:<id>" or "rule:<id>" or "custom"
  let activeRule = initialRule || null;

  const onlineIDs = new Set(onlineBackends.map((b) => b.id));
  // The administrator caps how many backends one test may use (default 1).
  const maxBackends = Math.max(1, Math.floor(Number(catalog.max_backends) || 1));
  // backendAdjustText explains, once, why a rule or the last selection lost
  // backends (offline, hidden/unknown, or above the cap).
  let backendAdjustText = "";
  const fitBackends = (ids) => {
    const unique = [...new Set((ids || []).filter(Boolean))];
    const usable = unique.filter((id) => onlineIDs.has(id));
    const kept = usable.slice(0, maxBackends);
    return {
      ids: kept,
      dropped: unique.length - usable.length,
      truncated: usable.length - kept.length,
    };
  };
  const pickOnline = (ids, origin = "") => {
    const fit = fitBackends(ids);
    const parts = [];
    if (fit.dropped > 0)
      parts.push(t("已剔除 {0} 个离线或不可用的后端", fit.dropped));
    if (fit.truncated > 0)
      parts.push(
        t("单次测试最多 {0} 个后端，已截断为 {1} 个", maxBackends, fit.ids.length),
      );
    if (parts.length)
      backendAdjustText = (origin ? origin + t("：") : "") + parts.join(t("；"));
    if (fit.ids.length) return fit.ids;
    const fallback = fitBackends(catalog.default_backends).ids;
    return fallback.length ? fallback : onlineBackends.slice(0, 1).map((b) => b.id);
  };
  const pickEnabledItems = (ids, backendIDs) => {
    const enabled = enabledItemsFor(backendIDs);
    const enabledIDs = new Set(enabled.map((i) => i.id));
    const valid = (ids || []).filter((id) => enabledIDs.has(id));
    if (valid.length) return valid;
    const firstPreset = effectiveQuickPresets(backendIDs).find((p) => (p.items || []).length > 0);
    return firstPreset ? [...firstPreset.items] : enabled.map((i) => i.id);
  };

  const initialBackends = pickOnline(
    initialRule?.backends?.length ? initialRule.backends : prefs.last_backends,
    initialRule?.backends?.length
      ? t("方案「{0}」", initialRule.name)
      : t("上次选择"),
  );

  let cfg = {
    backends: initialBackends,
    items: pickEnabledItems(
      initialRule?.items?.length ? initialRule.items : prefs.last_items,
      initialBackends,
    ),
    filter: {
      include: [...(initialRule?.filter?.include || prefs.last_filter?.include || [])],
      exclude: [...(initialRule?.filter?.exclude || prefs.last_filter?.exclude || [])],
      include_regex: initialRule?.filter?.include_regex || prefs.last_filter?.include_regex || "",
      exclude_regex: initialRule?.filter?.exclude_regex || prefs.last_filter?.exclude_regex || "",
      protocols: [...(initialRule?.filter?.protocols || prefs.last_filter?.protocols || [])],
    },
    params: {
      concurrency: initialRule?.params?.concurrency || prefs.last_params?.concurrency || 0,
      latency_samples:
        initialRule?.params?.latency_samples ||
        prefs.last_params?.latency_samples ||
        catalog.default_params?.latency_samples ||
        3,
      timeout_seconds:
        initialRule?.params?.timeout_seconds || prefs.last_params?.timeout_seconds || 0,
      single_timeout_seconds:
        initialRule?.params?.single_timeout_seconds ||
        prefs.last_params?.single_timeout_seconds ||
        0,
      download_seconds:
        initialRule?.params?.download_seconds || prefs.last_params?.download_seconds || 0,
      upload_seconds:
        initialRule?.params?.upload_seconds || prefs.last_params?.upload_seconds || 0,
      sort_by:
        initialRule?.sort_by ||
        initialRule?.params?.sort_by ||
        prefs.last_params?.sort_by ||
        catalog.default_params?.sort_by ||
        "original",
    },
    per_node_limit: initialRule?.per_node_limit || null,
  };

  if (transfer?.presetKey?.startsWith("preset:")) {
    const pid = transfer.presetKey.slice("preset:".length);
    const matched = effectiveQuickPresets(cfg.backends).find(
      (p) => p.id === pid && (p.items || []).length > 0,
    );
    if (matched) {
      activeRule = null;
      activePresetKey = "preset:" + matched.id;
      cfg.items = pickEnabledItems(matched.items, cfg.backends);
      if (matched.sort_by) cfg.params.sort_by = matched.sort_by;
    }
  }
  if (!activePresetKey) {
    if (activeRule) {
      activePresetKey = "rule:" + activeRule.id;
    } else {
      const curSet = new Set(cfg.items);
      const matchedPreset = effectiveQuickPresets(cfg.backends).find(
        (p) =>
          p.items?.length === curSet.size &&
          p.items.every((id) => curSet.has(id)),
      );
      activePresetKey = matchedPreset ? "preset:" + matchedPreset.id : "custom";
    }
  }

  let useFileMode = false;
  let addressKindManual = false;
  let customOpen = false;
  let activeCustomTab = "items";
  let itemSearchTerm = "";
  let previewData = null;
  let activePreviewDrawer = null;
  // previewKey records what the preview was computed for; the summary only
  // shows its node count while source and configuration still match.
  let previewKey = "";
  let inputVersion = 0;
  let launchSubmitted = false;
  let initialConfigSnapshot = "";
  let rawLimitDown = "";
  let rawLimitUp = "";
  const configSnapshot = () =>
    JSON.stringify([
      cfg.backends,
      cfg.items,
      cfg.filter,
      cfg.params,
      cfg.per_node_limit,
      rawLimitDown,
      rawLimitUp,
    ]);
  const configKey = () =>
    [
      inputVersion,
      useFileMode ? "file" : "text",
      addressKind.disabled ? "" : addressKind.value,
      configSnapshot(),
    ].join("|");
  const dirtyForm = el("form", {
    class: "launch-dirty-guard",
    "aria-hidden": "true",
    hidden: true,
  });
  const syncDirtyState = () => {
    if (launchSubmitted || !initialConfigSnapshot) {
      delete dirtyForm.dataset.dirty;
      return;
    }
    const hasSource = useFileMode
      ? Boolean(file.files?.length)
      : Boolean(source.value.trim());
    const configDirty = !isHome && configSnapshot() !== initialConfigSnapshot;
    if (hasSource || configDirty) dirtyForm.dataset.dirty = "true";
    else delete dirtyForm.dataset.dirty;
  };
  const syncPreviewStale = () => {
    if (!previewData || !activePreviewDrawer) return;
    const stale = previewKey !== configKey();
    activePreviewDrawer.drawer.classList.toggle("is-stale", stale);
    activePreviewDrawer.staleBar.hidden = !stale;
    activePreviewDrawer.confirmDraftBtn.disabled = activePreviewDrawer.blocked || stale;
  };
  const sourceChanged = () => {
    inputVersion++;
    syncDirtyState();
    if (previewData) {
      renderSummary();
      syncPreviewStale();
    } else if (initialConfigSnapshot) {
      // Loaded nodes belong to the previous source: drop the live count.
      renderSummary();
    }
  };

  const root = el("section", {
    class: isHome ? "home-quick-card launch-card" : "workbench-root",
  });
  const presetStrip = el("div", {
    class: isHome ? "home-quick-presets preset-strip" : "scene-host flow",
    role: isHome ? "group" : undefined,
    "aria-label": isHome ? t("快捷测试方案") : undefined,
  });
  const diagHost = el("div", { class: "flow" });
  const previewHost = el("div", { class: "flow" });
  const homeSummaryChips = el("div", { class: "launch-summary-chips" });

  // Input controls
  const sourceId = "launch-source-" + Math.random().toString(36).slice(2, 8);
  const source = el("textarea", {
    id: sourceId,
    name: "source",
    rows: isHome ? 3 : 5,
    class: "code",
    placeholder: t("粘贴订阅地址、分享链接、Base64 或 Clash/Mihomo YAML，也可直接拖入文件…"),
    spellcheck: "false",
    autocomplete: "off",
  });
  const file = el("input", {
    type: "file",
    name: "file",
    "aria-label": t("节点配置文件"),
  });
  const fileName = el("span", { class: "file-name" });
  const clearSourceBtn = el(
    "button",
    {
      type: "button",
      class: "ghost btn-sm input-clear-btn",
      hidden: true,
      onclick: () => {
        source.value = "";
        fieldError(source, "");
        diagHost.replaceChildren();
        syncSourceInput();
        sourceChanged();
        source.focus();
      },
    },
    icon("close"),
    t("清空输入"),
  );
  const clearFileBtn = el(
    "button",
    {
      type: "button",
      class: "ghost btn-sm input-clear-btn",
      hidden: true,
      onclick: () => {
        file.value = "";
        fileName.textContent = "";
        clearFileBtn.hidden = true;
        fieldError(file, "");
        diagHost.replaceChildren();
        sourceChanged();
      },
    },
    icon("close"),
    t("清除文件"),
  );
  const formatHint = el("div", { class: "format-hint", hidden: true });
  const addressKind = select("address_kind", [
    ["subscription_url", t("订阅地址（下载节点列表）")],
    ["share_links", t("HTTP(S) 代理节点（直接解析）")],
  ]);
  const addressField = field(t("HTTP(S) 地址用途"), addressKind);
  addressField.hidden = true;
  addressKind.addEventListener("change", () => {
    addressKindManual = true;
    sourceChanged();
  });

  const syncSourceInput = () => {
    clearSourceBtn.hidden = !source.value;
    const detected = detectInputKind(source.value);
    formatHint.hidden = !detected;
    if (detected) formatHint.replaceChildren(icon("spark"), el("span", {}, detected));
    const isHTTP = !useFileMode && singleHTTP(source.value);
    addressField.hidden = !isHTTP;
    addressKind.disabled = !isHTTP;
    if (!isHTTP) {
      addressKindManual = false;
      return;
    }
    if (!addressKindManual) {
      try {
        const u = new URL(source.value.trim());
        addressKind.value =
          u.username || u.password ? "share_links" : "subscription_url";
      } catch {}
    }
  };
  source.addEventListener("input", () => {
    diagHost.replaceChildren();
    syncSourceInput();
    sourceChanged();
  });
  if (state.quickInput) {
    source.value = state.quickInput;
    state.quickInput = "";
    syncSourceInput();
  }

  const textField = el(
    "div",
    { class: "flow drop-target" },
    el(
      "div",
      { class: "limit-field-head" },
      el("label", { for: sourceId }, t("订阅或节点配置")),
      clearSourceBtn,
    ),
    el("div", { class: "textarea-wrap" }, source),
  );
  const fileField = el(
    "label",
    { class: "dropzone" },
    icon("upload", "icon dropzone-icon"),
    el("strong", {}, t("拖入或点击选择文件")),
    el("small", {}, "YAML · " + t("分享链接") + " · Base64 · ≤ 16 MiB"),
    fileName,
    file,
  );
  const fileArea = el("div", { class: "flow" }, fileField, clearFileBtn);
  file.addEventListener("change", () => {
    const pickedFile = file.files?.[0];
    fileName.textContent = pickedFile?.name || "";
    clearFileBtn.hidden = !pickedFile;
    diagHost.replaceChildren();
    sourceChanged();
  });
  const pasteBtn = el(
    "button",
    { type: "button", class: "btn-sm", onclick: () => switchInput(false) },
    t("粘贴内容"),
  );
  const uploadBtn = el(
    "button",
    { type: "button", class: "btn-sm", onclick: () => switchInput(true) },
    t("选择文件"),
  );
  function switchInput(useFile) {
    useFileMode = useFile;
    textField.hidden = source.disabled = useFile;
    fileArea.hidden = file.disabled = !useFile;
    addressField.hidden = addressKind.disabled = useFile || !singleHTTP(source.value);
    pasteBtn.setAttribute("aria-pressed", String(!useFile));
    uploadBtn.setAttribute("aria-pressed", String(useFile));
    if (!useFile) syncSourceInput();
    sourceChanged();
  }
  switchInput(false);
  if (transfer?.useFile && transfer.files?.length) {
    try {
      file.files = transfer.files;
      const pickedFile = file.files[0];
      fileName.textContent = pickedFile?.name || "";
      clearFileBtn.hidden = !pickedFile;
      switchInput(true);
    } catch {}
  }

  for (const zone of [textField, fileField]) {
    zone.addEventListener("dragover", (e) => {
      if (![...(e.dataTransfer?.types || [])].includes("Files")) return;
      e.preventDefault();
      zone.classList.add("over");
    });
    zone.addEventListener("dragleave", () => zone.classList.remove("over"));
    zone.addEventListener("drop", (e) => {
      zone.classList.remove("over");
      if (!e.dataTransfer?.files?.length) return;
      e.preventDefault();
      file.files = e.dataTransfer.files;
      const pickedFile = file.files[0];
      fileName.textContent = pickedFile?.name || "";
      clearFileBtn.hidden = !pickedFile;
      switchInput(true);
    });
  }

  // Zero-retention switch (modern toggleSwitch)
  const globalZeroRetention =
    catalog.retention_days === 0 || state.system?.retention_days === 0;
  const ephemeralBox = toggleSwitch(
    "ephemeral",
    isHome ? t("本次零存留") : t("本次零存留（不写入历史）"),
    globalZeroRetention || Boolean(transfer?.ephemeral),
    {
      value: "1",
      disabled: globalZeroRetention,
      compact: true,
      description: isHome ? "" : t("仅在内存中保留 15 分钟供查看导出"),
    },
  );
  const ephemeralInput = ephemeralBox.input;

  // Customization controls (mounted in full workbench, kept in memory for home mode)
  const itemsWrap = el("div", { class: "item-groups", tabindex: "-1" });
  const itemCountOut = el("output", { class: "selection-total", "aria-live": "polite" });
  const itemSearchInput = input("item_search", "search", "", {
    placeholder: t("搜索检测项目名称…"),
    "aria-label": t("搜索检测项目"),
  });
  const backendsWrap = el("div", { class: "option-list", tabindex: "-1" });
  const includeInput = input("include", "text", "", {
    placeholder: t("关键词，逗号分隔"),
  });
  const excludeInput = input("exclude", "text", "", {
    placeholder: t("关键词，逗号分隔"),
  });
  // Quick filter: keyword or regular expression, case-insensitive like the
  // Telegram /test filters. A loaded rule whose regex has no (?i) keeps its
  // case sensitivity until the field is edited.
  const includeRegexInput = input("include_regex", "text", "", {
    class: "code",
    placeholder: t("例如：香港|日本 或 IPLC"),
    spellcheck: "false",
    autocomplete: "off",
  });
  const excludeRegexInput = input("exclude_regex", "text", "", {
    class: "code",
    placeholder: t("例如：过期|剩余|官网"),
    spellcheck: "false",
    autocomplete: "off",
  });
  const regexInsensitive = { include: true, exclude: true };
  const displayRegex = (v) => String(v || "").replace(/^\(\?i\)/, "");
  const storedRegex = (box, key) => {
    const v = box.value.trim();
    return v ? (regexInsensitive[key] && !v.startsWith("(?i)") ? "(?i)" + v : v) : "";
  };
  includeRegexInput.addEventListener("input", () => (regexInsensitive.include = true));
  excludeRegexInput.addEventListener("input", () => (regexInsensitive.exclude = true));
  const protoWrap = el("div", { class: "proto-chips" });
  const protoInputs = new Map();
  for (const proto of PROTOCOL_CHOICES) {
    const cb = el("input", {
      type: "checkbox",
      name: "protocols",
      value: proto,
      onchange: () => {
        syncConfigFromControls();
      },
    });
    protoInputs.set(proto, cb);
    protoWrap.append(
      el("label", { class: "proto-chip" }, cb, proto.toUpperCase()),
    );
  }

  const concurrencyInput = input("concurrency", "number", "", { min: 1, step: 1 });
  const concurrencyHint = el("span");
  const latencySamplesInput = input("latency_samples", "number", "3", {
    min: 1,
    max: 20,
    step: 1,
  });
  const timeoutInput = input("timeout_seconds", "number", "", {
    min: 5,
    max: 300,
    step: 1,
    placeholder: "60",
  });
  const singleTimeoutInput = input("single_timeout_seconds", "number", "", {
    min: 1,
    max: 60,
    step: 1,
    placeholder: "10",
  });
  const downloadInput = input("download_seconds", "number", "", { min: 1, step: 1 });
  const uploadInput = input("upload_seconds", "number", "", { min: 1, step: 1 });
  const downloadHint = el("span");
  const uploadHint = el("span");
  function buildDurationPresets(targetInput, label) {
    const pills = QUICK_DURATION_SECONDS.map((sec) =>
      el(
        "button",
        {
          type: "button",
          class: "duration-pill",
          "data-sec": String(sec),
          "aria-pressed": "false",
          onclick: () => {
            targetInput.value = String(sec);
            fieldError(targetInput, "");
            syncConfigFromControls();
          },
        },
        sec + "s",
      ),
    );
    return {
      pills,
      node: el(
        "div",
        { class: "duration-presets", role: "group", "aria-label": label },
        ...pills,
      ),
    };
  }
  const downloadPresets = buildDurationPresets(downloadInput, t("下载时长快捷档位"));
  const uploadPresets = buildDurationPresets(uploadInput, t("上传时长快捷档位"));
  const limitDownInput = input("limit_down", "number", "", {
    min: 0,
    step: "any",
    placeholder: t("后端默认"),
  });
  const limitUpInput = input("limit_up", "number", "", {
    min: 0,
    step: "any",
    placeholder: t("后端默认"),
  });
  const sortSelect = select(
    "sort_by",
    SORT_OPTIONS.map(([v, l]) => [v, t(l)]),
    cfg.params.sort_by || "original",
  );

  // Contextual bandwidth fields (shown only when bandwidth.download / bandwidth.upload selected,
  // or when per-node limits already have values from a saved rule).
  const dlSecId = "launch-dl-sec-" + Math.random().toString(36).slice(2, 8);
  downloadInput.id = dlSecId;
  const downloadSecWrap = el(
    "div",
    { class: "limit-field" },
    el("div", { class: "limit-field-head" }, el("label", { for: dlSecId }, t("下载时长（秒）"))),
    downloadInput,
    downloadPresets.node,
    el("small", { class: "hint" }, downloadHint),
  );
  const ulSecId = "launch-ul-sec-" + Math.random().toString(36).slice(2, 8);
  uploadInput.id = ulSecId;
  const uploadSecWrap = el(
    "div",
    { class: "limit-field" },
    el("div", { class: "limit-field-head" }, el("label", { for: ulSecId }, t("上传时长（秒）"))),
    uploadInput,
    uploadPresets.node,
    el("small", { class: "hint" }, uploadHint),
  );
  const bandwidthBox = el(
    "div",
    { class: "param-context-box", hidden: true },
    el(
      "div",
      { class: "launch-section-head" },
      el("h3", {}, icon("activity"), t("带宽测速时长")),
      el("small", { class: "muted" }, t("仅在勾选下载或上传测速时生效")),
    ),
    el("div", { class: "field-grid" }, downloadSecWrap, uploadSecWrap),
  );
  const limitDownWrap = field(t("单节点下载（MiB）"), limitDownInput);
  const limitUpWrap = field(t("单节点上传（MiB）"), limitUpInput);

  function syncBandwidthVisibility() {
    const hasDownload = cfg.items.includes("bandwidth.download");
    const hasUpload = cfg.items.includes("bandwidth.upload");
    const hasBandwidth = hasDownload || hasUpload;
    const hasSavedLimit = Boolean(
      cfg.per_node_limit || limitDownInput.value.trim() || limitUpInput.value.trim(),
    );
    bandwidthBox.hidden = !hasBandwidth;
    downloadSecWrap.hidden = !hasDownload;
    downloadInput.disabled = !hasDownload;
    uploadSecWrap.hidden = !hasUpload;
    uploadInput.disabled = !hasUpload;
    const showLimits = hasBandwidth || hasSavedLimit;
    limitDownWrap.hidden = !showLimits;
    limitDownInput.disabled = !showLimits;
    limitUpWrap.hidden = !showLimits;
    limitUpInput.disabled = !showLimits;
  }

  // Build item checkboxes grouped by category with live search filtering
  const itemCheckboxes = new Map();
  let itemGroupRefs = [];
  let itemSearchEmpty = null;
  const categoryOrder = [
    "connectivity",
    "bandwidth",
    "topology",
    "service",
    "custom_service",
    "script",
    "other",
  ];
  function applyItemSearchFilter() {
    const term = itemSearchTerm.trim().toLocaleLowerCase();
    let totalVisible = 0;
    for (const grp of itemGroupRefs) {
      let groupVisible = 0;
      let groupSelected = 0;
      for (const entry of grp.entries) {
        const hit = !term || entry.hay.includes(term);
        entry.row.hidden = !hit;
        if (hit) groupVisible++;
        if (entry.cb.checked) groupSelected++;
      }
      grp.card.hidden = groupVisible === 0;
      grp.countEl.textContent = `${groupSelected} / ${grp.entries.length}`;
      const visibleEntries = grp.entries.filter((e) => !e.row.hidden);
      const allVisibleOn =
        visibleEntries.length > 0 && visibleEntries.every((e) => e.cb.checked);
      grp.toggleBtn.textContent = allVisibleOn ? t("清空") : t("全选");
      totalVisible += groupVisible;
    }
    if (itemSearchEmpty) itemSearchEmpty.hidden = !term || totalVisible > 0;
  }

  function renderItemsSection() {
    itemCheckboxes.clear();
    itemGroupRefs = [];
    const enabled = enabledItemsFor(cfg.backends);
    const enabledSet = new Set(enabled.map((i) => i.id));
    cfg.items = cfg.items.filter((id) => enabledSet.has(id));
    const groupItems = new Map();
    for (const item of enabled) {
      const key = itemCategoryKey(item);
      if (!groupItems.has(key)) groupItems.set(key, []);
      const displayLabel = itemLabel(item.label) || item.id;
      const row = check("items", displayLabel, cfg.items.includes(item.id), item.id);
      const cb = row.querySelector("input");
      itemCheckboxes.set(item.id, cb);
      const hay = [
        displayLabel,
        item.label || "",
        item.id || "",
        t(categoryName[key] || "其他检测"),
      ]
        .join(" ")
        .toLocaleLowerCase();
      groupItems.get(key).push({ item, row, cb, hay });
    }
    const nodes = [];
    for (const key of categoryOrder) {
      const entries = groupItems.get(key);
      if (!entries?.length) continue;
      const list = el("div", { class: "check-list" }, entries.map((e) => e.row));
      const countEl = el("small", { class: "muted" });
      const toggleBtn = btn(
        t("全选"),
        () => {
          const targetBoxes = entries.filter((e) => !e.row.hidden).map((e) => e.cb);
          if (!targetBoxes.length) return;
          const on = !targetBoxes.every((b) => b.checked);
          for (const b of targetBoxes) b.checked = on;
          activePresetKey = "custom";
          syncConfigFromControls({ refreshPresets: true });
        },
        "link-button btn-sm",
      );
      const card = el(
        "div",
        { class: "item-group-card" },
        el(
          "div",
          { class: "item-group-head" },
          el(
            "span",
            { class: "actions", style: "gap:6px" },
            el("strong", {}, t(categoryName[key] || "其他检测")),
            countEl,
          ),
          toggleBtn,
        ),
        list,
      );
      itemGroupRefs.push({ card, entries, countEl, toggleBtn });
      nodes.push(card);
    }
    itemSearchEmpty = el(
      "div",
      { class: "empty", hidden: true },
      el("p", {}, t("没有匹配的检测项目。")),
      btn(
        t("清除搜索"),
        () => {
          itemSearchTerm = "";
          itemSearchInput.value = "";
          applyItemSearchFilter();
          itemSearchInput.focus();
        },
        "secondary btn-sm",
      ),
    );
    nodes.push(itemSearchEmpty);

    const unavailableItems = offered.filter((i) => !enabledSet.has(i.id));
    if (unavailableItems.length) {
      nodes.push(
        el(
          "details",
          { class: "fold-card" },
          el("summary", {}, t("当前后端不支持") + " · " + unavailableItems.length),
          el(
            "p",
            { class: "muted" },
            unavailableItems.map((item) => itemLabel(item.label) || item.id).join("、"),
          ),
          state.account?.role === "admin" &&
            !state.group &&
            el(
              "div",
              { class: "actions" },
              link(t("前往配置检测目标"), "admin/targets", "secondary btn-sm", "target"),
            ),
        ),
      );
    }
    itemsWrap.replaceChildren(...nodes);
    applyItemSearchFilter();
  }
  itemSearchInput.addEventListener("input", () => {
    itemSearchTerm = itemSearchInput.value;
    applyItemSearchFilter();
  });
  renderItemsSection();

  // Build backend checkboxes
  const backendCheckboxes = new Map();
  const offlineIDs = new Set(allBackends.filter((b) => b.state === "offline").map((b) => b.id));
  const availableCount = (id) => {
    const m = catalog.backend_items?.[id];
    return m ? Object.values(m).filter((v) => v === "available").length : -1;
  };
  if (allBackends.length) {
    for (const b of allBackends) {
      const opt = backendOption(
        b,
        cfg.backends.includes(b.id),
        catalog.max_concurrency?.[b.id] || 0,
        "backends",
        { itemsAvailable: availableCount(b.id) },
      );
      backendCheckboxes.set(b.id, opt.querySelector("input"));
      backendsWrap.append(opt);
    }
  } else {
    backendsWrap.append(empty(t("这个空间还没有可用的测试后端。")));
  }

  function syncSpeedAndConcurrencyHints() {
    const ids = cfg.backends;
    const s = speedFor(catalog.backend_speed, ids);
    for (const [dir, box, hint, presetGroup] of [
      ["download", downloadInput, downloadHint, downloadPresets],
      ["upload", uploadInput, uploadHint, uploadPresets],
    ]) {
      const defSec = s ? s[dir].default || 15 : 15;
      const maxSec = s ? s[dir].max || 0 : 0;
      if (!s) {
        box.placeholder = String(defSec);
        box.removeAttribute("max");
        hint.textContent = t("默认 {0} 秒", defSec);
      } else {
        box.placeholder = String(defSec);
        if (maxSec > 0) box.max = String(maxSec);
        else box.removeAttribute("max");
        hint.textContent =
          maxSec > 0
            ? t("默认 {0} 秒，最大 {1} 秒", defSec, maxSec)
            : t("默认 {0} 秒，不限最大值", defSec);
      }
      const typed = Number(box.value || 0);
      const activeSec = typed > 0 ? typed : defSec;
      for (const pill of presetGroup.pills) {
        const sec = Number(pill.dataset.sec || 0);
        const overMax = maxSec > 0 && sec > maxSec;
        pill.disabled = overMax;
        const selected = !overMax && activeSec === sec;
        pill.classList.toggle("is-selected", selected);
        pill.setAttribute("aria-pressed", String(selected));
      }
    }
    const maxC = maxConcurrencyFor(catalog.max_concurrency, ids);
    if (maxC > 0) {
      concurrencyInput.max = String(maxC);
      concurrencyInput.placeholder = String(maxC);
      concurrencyHint.textContent = t("策略上限：{0} 并发", maxC);
    } else {
      concurrencyInput.removeAttribute("max");
      concurrencyInput.placeholder = t("自动");
      concurrencyHint.textContent = t("留空按后端默认并发执行");
    }
  }

  // Backend selection state: "已选 x / 最多 N", the cap (N > 1 disables the
  // rest once full; N = 1 replaces the choice) and the one-time adjustment
  // notice of a rule or the last selection.
  const backendCountChip = el("span", { class: "chip backend-count", "aria-live": "polite" });
  const backendLimitNote = el(
    "small",
    { class: "muted backend-limit-note" },
    maxBackends === 1
      ? t("单次测试使用 1 个后端，点选其他后端即替换当前选择（上限由管理员设置）。")
      : t("单次测试最多可选 {0} 个后端（上限由管理员设置），选满后其余后端暂不可选。", maxBackends),
  );
  const backendNotice = el("div", { class: "backend-adjust", role: "status" });
  function syncBackendSelectionUI() {
    const count = cfg.backends.length;
    backendCountChip.textContent = t("已选 {0} / 最多 {1}", count, maxBackends);
    backendCountChip.className = "chip backend-count" + (count ? " ok" : " warn");
    const capped = maxBackends > 1 && count >= maxBackends;
    for (const [id, cb] of backendCheckboxes) {
      if (offlineIDs.has(id)) continue;
      const blocked = capped && !cb.checked;
      cb.disabled = blocked;
      const card = cb.closest(".backend-card");
      if (card) {
        card.classList.toggle("is-capped", blocked);
        card.title = blocked ? t("已达单次上限 {0} 个后端", maxBackends) : "";
      }
    }
    if (backendAdjustText) {
      if (backendNotice.dataset.text !== backendAdjustText) {
        backendNotice.dataset.text = backendAdjustText;
        backendNotice.replaceChildren(note(backendAdjustText, "warn"));
      }
    } else if (backendNotice.dataset.text) {
      delete backendNotice.dataset.text;
      backendNotice.replaceChildren();
    }
  }

  // Quick filter (step 1): the nodes of the last preview (before filtering)
  // let the hit count follow every keystroke and tag click locally. The
  // server still applies the filter when the test starts.
  let candidates = null;
  let candidatesVersion = -1;
  const currentCandidates = () =>
    candidates && candidatesVersion === inputVersion ? candidates : null;
  const quickHitText = el("span", { class: "quick-hit-text" });
  const quickLoadBtn = btn(
    t("载入节点"),
    () => handlePreviewClick(),
    "secondary btn-sm",
    "eye",
  );
  const quickHitList = el("div", { class: "quick-hit-list" });
  const quickHit = el(
    "div",
    { class: "quick-hit", role: "status", "aria-live": "polite" },
    icon("filter"),
    quickHitText,
    quickLoadBtn,
  );
  const regionButtons = new Map();
  const regionTagsWrap = el("div", {
    class: "quick-tags",
    role: "group",
    "aria-label": t("地区快捷筛选"),
  });
  for (const { code, label } of REGION_TAGS) {
    const count = el("small", { class: "quick-tag-count" });
    const b = el(
      "button",
      {
        type: "button",
        class: "quick-tag",
        "aria-pressed": "false",
        "data-region": code,
        onclick: () => toggleRegion(code),
      },
      el("span", {}, t(label)),
      count,
    );
    regionButtons.set(code, { b, count });
    regionTagsWrap.append(b);
  }
  const protoTagsWrap = el("div", {
    class: "quick-tags",
    role: "group",
    "aria-label": t("协议快捷筛选"),
    hidden: true,
  });
  let protoTagsKey = "";
  function toggleRegion(code) {
    // The field is the source of truth (it may hold typed alternatives).
    const current = storedRegex(includeRegexInput, "include");
    cfg.filter = { ...cfg.filter, include_regex: toggleRegionRegex(current, code) };
    pushConfigToControls();
  }
  function toggleQuickProtocol(p) {
    const list = (cfg.filter.protocols || []).map((x) => String(x).toLowerCase());
    const protocols = list.includes(p) ? list.filter((x) => x !== p) : [...list, p];
    cfg.filter = { ...cfg.filter, protocols };
    pushConfigToControls();
  }
  // quickState is the live outcome of the filter on the loaded nodes.
  function quickState() {
    for (const [val, label] of [
      [cfg.filter.include_regex, t("包含")],
      [cfg.filter.exclude_regex, t("排除")],
    ]) {
      const message = regexError(val, label);
      if (message) return { error: message, cands: currentCandidates(), hits: [] };
    }
    const cands = currentCandidates();
    if (!cands) return { cands: null, hits: [] };
    return {
      cands,
      hits: cands.filter((n) => filterMatches(cfg.filter, n.name, n.protocol)),
    };
  }
  function renderQuickFilter() {
    const q = quickState();
    const cands = q.cands;
    for (const [code, ref] of regionButtons) {
      const on = regionSelected(cfg.filter.include_regex, code);
      const n = cands ? cands.filter((c) => regionsOf(c.name).includes(code)).length : null;
      ref.b.hidden = Boolean(cands) && !n && !on;
      ref.b.classList.toggle("is-selected", on);
      ref.b.setAttribute("aria-pressed", String(on));
      ref.count.textContent = n === null ? "" : String(n);
    }
    const protos = cands
      ? [...new Set(cands.map((c) => normalizeProtocol(c.protocol)).filter(Boolean))].sort()
      : [];
    const chosen = (cfg.filter.protocols || []).map(normalizeProtocol);
    const key = protos.join(",") + "|" + chosen.join(",");
    if (key !== protoTagsKey) {
      protoTagsKey = key;
      protoTagsWrap.hidden = protos.length < 2 && !chosen.length;
      protoTagsWrap.replaceChildren(
        ...protos.map((p) => {
          const on = chosen.includes(p);
          return el(
            "button",
            {
              type: "button",
              class: "quick-tag" + (on ? " is-selected" : ""),
              "aria-pressed": String(on),
              onclick: () => toggleQuickProtocol(p),
            },
            p.toUpperCase(),
          );
        }),
      );
    }
    quickLoadBtn.hidden = Boolean(cands);
    quickHit.classList.toggle("bad", Boolean(q.error) || (cands && !q.hits.length));
    if (q.error) {
      quickHitText.textContent = q.error;
    } else if (cands) {
      quickHitText.textContent = t("命中 {0} / 共 {1} 个节点", q.hits.length, cands.length);
    } else {
      quickHitText.textContent = t("载入节点后可实时查看命中数");
    }
    const listKey = cands ? q.hits.map((n) => n.instance_id || n.name).join("\n") : "";
    if (quickHitList.dataset.key !== listKey) {
      quickHitList.dataset.key = listKey;
      quickHitList.replaceChildren(
        cands && q.hits.length > 0
          ? el(
              "details",
              { class: "fold-card" },
              el("summary", {}, t("命中节点") + " · " + q.hits.length),
              el(
                "ul",
                { class: "node-list" },
                q.hits.slice(0, 300).map((n) =>
                  el(
                    "li",
                    {},
                    el("span", { title: n.name }, n.name),
                    n.protocol && el("span", { class: "chip" }, n.protocol),
                  ),
                ),
              ),
            )
          : "",
      );
    }
  }

  const advancedFilterFold = el(
    "details",
    { class: "fold-card" },
    el("summary", {}, t("更多筛选条件")),
    el(
      "div",
      { class: "field-grid" },
      field(t("名称包含"), includeInput, t("关键词，逗号分隔，命中任一即保留")),
      field(t("名称排除"), excludeInput),
    ),
    el(
      "div",
      { class: "flow" },
      el("small", { class: "muted" }, t("按协议筛选（不选则全部参与）")),
      protoWrap,
    ),
  );
  const quickFilterBox = el(
    "div",
    { class: "quick-filter" },
    el(
      "div",
      { class: "launch-section-head" },
      el("h3", {}, icon("filter"), t("快速筛选")),
      btn(
        t("重置筛选"),
        () => {
          cfg.filter = {
            include: [],
            exclude: [],
            include_regex: "",
            exclude_regex: "",
            protocols: [],
          };
          pushConfigToControls();
        },
        "ghost btn-sm",
      ),
    ),
    el(
      "div",
      { class: "field-grid" },
      field(t("包含（关键字或正则）"), includeRegexInput),
      field(t("排除（关键字或正则）"), excludeRegexInput),
    ),
    regionTagsWrap,
    protoTagsWrap,
    quickHit,
    quickHitList,
    advancedFilterFold,
  );

  const advParamsBadge = el("span", { class: "custom-count", hidden: true });
  const advancedParamsFold = el(
    "details",
    {
      class: "fold-card",
      open:
        cfg.params.timeout_seconds > 0 ||
        cfg.params.single_timeout_seconds > 0 ||
        (cfg.params.latency_samples && cfg.params.latency_samples !== 3) ||
        Boolean(cfg.per_node_limit)
          ? "open"
          : null,
    },
    el("summary", {}, t("高级执行参数"), advParamsBadge),
    el(
      "div",
      { class: "field-grid" },
      field(t("延迟采样次数"), latencySamplesInput),
      field(t("总超时（秒）"), timeoutInput, t("5–300 秒，留空默认")),
      field(t("单项超时（秒）"), singleTimeoutInput, t("1–60 秒，留空默认")),
      limitDownWrap,
      limitUpWrap,
    ),
  );

  // Customization tab count badges (populated in renderSummary)
  const tabCounts = {
    items: el("span", { class: "custom-count" }),
    params: el("span", { class: "custom-count" }),
  };

  // Summary elements (right sticky aside + mobile bar)
  const headerRuleChip = el("span", { class: "chip info", hidden: true });
  const sceneStatusChip = el("span", { class: "chip" });
  const summaryStatusChip = el("span", { class: "chip" });
  const summarySceneVal = el("dd", {});
  const summaryBackendsVal = el("dd", {});
  const summaryItemsVal = el("dd", {});
  const summaryFilterVal = el("dd", {});
  const summaryParamsVal = el("dd", {});
  const summaryPreviewRow = el("div", { class: "summary-item", hidden: true });
  const summaryPreviewVal = el("dd", {});
  summaryPreviewRow.append(el("dt", {}, t("节点预览")), summaryPreviewVal);
  const mobileBarSummary = el("span", { class: "muted", style: "font-size:0.82rem" });

  function getActiveSceneName() {
    if (activeRule) {
      return activePresetKey === "custom"
        ? t("{0}（已微调）", activeRule.name)
        : activeRule.name;
    }
    if (activePresetKey.startsWith("preset:")) {
      const pid = activePresetKey.slice("preset:".length);
      const found = effectiveQuickPresets(cfg.backends).find((p) => p.id === pid);
      if (found) return t(found.name);
    }
    return t("自定义配置");
  }

  function pushConfigToControls() {
    renderItemsSection();
    for (const [id, cb] of itemCheckboxes) cb.checked = cfg.items.includes(id);
    for (const [id, cb] of backendCheckboxes) {
      if (!offlineIDs.has(id)) cb.checked = cfg.backends.includes(id);
    }
    if (cfg.items.length) fieldError(itemsWrap, "");
    if (cfg.backends.length) fieldError(backendsWrap, "");
    includeInput.value = (cfg.filter.include || []).join(", ");
    excludeInput.value = (cfg.filter.exclude || []).join(", ");
    regexInsensitive.include =
      !cfg.filter.include_regex || cfg.filter.include_regex.startsWith("(?i)");
    regexInsensitive.exclude =
      !cfg.filter.exclude_regex || cfg.filter.exclude_regex.startsWith("(?i)");
    includeRegexInput.value = displayRegex(cfg.filter.include_regex);
    excludeRegexInput.value = displayRegex(cfg.filter.exclude_regex);
    if ((cfg.filter.include || []).length || (cfg.filter.exclude || []).length)
      advancedFilterFold.open = true;
    const protoSet = new Set((cfg.filter.protocols || []).map((p) => p.toLowerCase()));
    for (const [p, cb] of protoInputs) cb.checked = protoSet.has(p);
    concurrencyInput.value = cfg.params.concurrency > 0 ? String(cfg.params.concurrency) : "";
    latencySamplesInput.value = String(cfg.params.latency_samples || 3);
    timeoutInput.value = cfg.params.timeout_seconds > 0 ? String(cfg.params.timeout_seconds) : "";
    singleTimeoutInput.value =
      cfg.params.single_timeout_seconds > 0 ? String(cfg.params.single_timeout_seconds) : "";
    downloadInput.value = cfg.params.download_seconds > 0 ? String(cfg.params.download_seconds) : "";
    uploadInput.value = cfg.params.upload_seconds > 0 ? String(cfg.params.upload_seconds) : "";
    limitDownInput.value =
      cfg.per_node_limit?.download_bytes != null
        ? String(Number((cfg.per_node_limit.download_bytes / 1048576).toFixed(2)))
        : "";
    limitUpInput.value =
      cfg.per_node_limit?.upload_bytes != null
        ? String(Number((cfg.per_node_limit.upload_bytes / 1048576).toFixed(2)))
        : "";
    if (cfg.per_node_limit) advancedParamsFold.open = true;
    rawLimitDown = limitDownInput.value.trim();
    rawLimitUp = limitUpInput.value.trim();
    sortSelect.value = cfg.params.sort_by || "original";
    applyItemSearchFilter();
    syncBandwidthVisibility();
    renderSummary();
    renderPresets();
    syncSpeedAndConcurrencyHints();
    syncRuleMeta();
    syncDirtyState();
    syncPreviewStale();
  }

  function syncConfigFromControls({ refreshPresets = false } = {}) {
    cfg.items = [...itemCheckboxes.entries()]
      .filter(([, cb]) => cb.checked)
      .map(([id]) => id);
    cfg.backends = [...backendCheckboxes.entries()]
      .filter(([id, cb]) => cb.checked && !offlineIDs.has(id))
      .map(([id]) => id);
    if (cfg.items.length) fieldError(itemsWrap, "");
    if (cfg.backends.length) fieldError(backendsWrap, "");
    cfg.filter = {
      include: split(includeInput.value),
      exclude: split(excludeInput.value),
      include_regex: storedRegex(includeRegexInput, "include"),
      exclude_regex: storedRegex(excludeRegexInput, "exclude"),
      protocols: [...protoInputs.entries()]
        .filter(([, cb]) => cb.checked)
        .map(([p]) => p),
    };
    cfg.params = {
      concurrency: Math.max(0, Number(concurrencyInput.value || 0)),
      latency_samples: Math.max(1, Number(latencySamplesInput.value || 3)),
      timeout_seconds: Math.max(0, Number(timeoutInput.value || 0)),
      single_timeout_seconds: Math.max(0, Number(singleTimeoutInput.value || 0)),
      download_seconds: Math.max(0, Number(downloadInput.value || 0)),
      upload_seconds: Math.max(0, Number(uploadInput.value || 0)),
      sort_by: sortSelect.value || "original",
    };
    rawLimitDown = limitDownInput.value.trim();
    rawLimitUp = limitUpInput.value.trim();
    const dl = limitValueFromString(rawLimitDown);
    const ul = limitValueFromString(rawLimitUp);
    cfg.per_node_limit =
      dl !== undefined && ul !== undefined
        ? { download_bytes: dl, upload_bytes: ul }
        : null;
    applyItemSearchFilter();
    syncBandwidthVisibility();
    renderSummary();
    if (refreshPresets) renderPresets();
    syncSpeedAndConcurrencyHints();
    syncDirtyState();
    syncPreviewStale();
  }

  for (const elNode of [
    includeInput,
    excludeInput,
    includeRegexInput,
    excludeRegexInput,
    concurrencyInput,
    latencySamplesInput,
    timeoutInput,
    singleTimeoutInput,
    downloadInput,
    uploadInput,
    limitDownInput,
    limitUpInput,
    sortSelect,
  ]) {
    elNode.addEventListener("input", () => {
      syncConfigFromControls();
    });
    elNode.addEventListener("change", () => {
      syncConfigFromControls();
    });
  }
  itemsWrap.addEventListener("change", () => {
    activePresetKey = "custom";
    syncRuleMeta();
    syncConfigFromControls({ refreshPresets: true });
  });
  backendsWrap.addEventListener("change", (e) => {
    const picked = e.target;
    if (picked?.name === "backends" && picked.checked) {
      const chosen = [...backendCheckboxes.entries()].filter(
        ([id, cb]) => cb.checked && !offlineIDs.has(id),
      );
      if (chosen.length > maxBackends) {
        if (maxBackends === 1) {
          // Single choice: the new backend replaces the previous one.
          for (const [, cb] of chosen) if (cb !== picked) cb.checked = false;
        } else {
          picked.checked = false;
          show(t("单次测试最多可选 {0} 个后端（上限由管理员设置）。", maxBackends), "warn");
        }
      }
    }
    backendAdjustText = "";
    const nextBackends = [...backendCheckboxes.entries()]
      .filter(([id, cb]) => cb.checked && !offlineIDs.has(id))
      .map(([id]) => id);
    cfg.backends = nextBackends;
    renderItemsSection();
    if (!cfg.items.length && nextBackends.length) {
      cfg.items = pickEnabledItems([], nextBackends);
      for (const [id, cb] of itemCheckboxes) cb.checked = cfg.items.includes(id);
    }
    syncConfigFromControls({ refreshPresets: true });
  });

  function applyQuickPreset(preset) {
    activePresetKey = "preset:" + preset.id;
    activeRule = null;
    cfg.items = pickEnabledItems(preset.items || [], cfg.backends);
    if (preset.sort_by) cfg.params.sort_by = preset.sort_by;
    pushConfigToControls();
  }

  function applySavedRule(r) {
    activePresetKey = "rule:" + r.id;
    activeRule = r;
    backendAdjustText = "";
    if (r.backends?.length) cfg.backends = pickOnline(r.backends, t("方案「{0}」", r.name));
    const adjusted = backendAdjustText;
    if (adjusted) queueMicrotask(() => show(adjusted, "warn"));
    renderItemsSection();
    if (r.items?.length) cfg.items = pickEnabledItems(r.items, cfg.backends);
    cfg.filter = {
      include: [...(r.filter?.include || [])],
      exclude: [...(r.filter?.exclude || [])],
      include_regex: r.filter?.include_regex || "",
      exclude_regex: r.filter?.exclude_regex || "",
      protocols: [...(r.filter?.protocols || [])],
    };
    cfg.params = {
      concurrency: r.params?.concurrency || 0,
      latency_samples: r.params?.latency_samples || 3,
      timeout_seconds: r.params?.timeout_seconds || 0,
      single_timeout_seconds: r.params?.single_timeout_seconds || 0,
      download_seconds: r.params?.download_seconds || 0,
      upload_seconds: r.params?.upload_seconds || 0,
      sort_by: r.sort_by || r.params?.sort_by || "original",
    };
    cfg.per_node_limit = r.per_node_limit || null;
    pushConfigToControls();
  }

  let lastPresetRenderKey = "";
  function renderPresets() {
    const effDefaultID = getEffectiveDefaultID();
    const quick = effectiveQuickPresets(cfg.backends);
    const renderKey = JSON.stringify([
      isHome,
      activePresetKey,
      effDefaultID,
      quick.map((p) => [p.id, (p.items || []).length]),
      savedRules.map((r) => [
        r.id,
        r.name,
        r.description || "",
        Boolean(r.is_default),
        (r.items || []).length,
        (r.backends || []).length,
      ]),
    ]);
    if (renderKey === lastPresetRenderKey) return;
    lastPresetRenderKey = renderKey;

    if (isHome) {
      const buttons = [];
      for (const p of quick) {
        if (!(p.items || []).length) continue;
        const selected = activePresetKey === "preset:" + p.id;
        buttons.push(
          el(
            "button",
            {
              type: "button",
              class: "preset-pill" + (selected ? " is-selected" : ""),
              "aria-pressed": String(selected),
              title: t(p.description || sceneFallbackDesc(p.id)),
              onclick: () => applyQuickPreset(p),
            },
            icon(sceneIconFor(p.id)),
            t(p.name),
            el("small", {}, p.items.length),
          ),
        );
      }
      for (const r of savedRules) {
        const selected = activePresetKey === "rule:" + r.id;
        const isDef = Boolean(effDefaultID && r.id === effDefaultID);
        buttons.push(
          el(
            "button",
            {
              type: "button",
              class: "preset-pill" + (selected ? " is-selected" : ""),
              "aria-pressed": String(selected),
              title: r.description || t("已保存方案"),
              onclick: () => applySavedRule(r),
            },
            icon(isDef ? "star" : "rules"),
            r.name,
            isDef && el("small", {}, t("默认")),
          ),
        );
      }
      presetStrip.replaceChildren(...buttons);
      return;
    }

    // Full workbench: visual scene cards separating built-in scenes & saved rules
    const sections = [];
    const builtInCards = quick
      .filter((p) => (p.items || []).length > 0)
      .map((p) => {
        const selected = activePresetKey === "preset:" + p.id;
        const previewLabels = (p.items || [])
          .slice(0, 3)
          .map((id) => labelMap.get(id) || id)
          .join(" · ");
        return el(
          "button",
          {
            type: "button",
            class: "scene-card" + (selected ? " is-selected" : ""),
            "aria-pressed": String(selected),
            onclick: () => applyQuickPreset(p),
          },
          el(
            "div",
            { class: "scene-card-head" },
            el("span", { class: "scene-card-icon", "aria-hidden": "true" }, icon(sceneIconFor(p.id))),
            selected && el("span", { class: "chip ok" }, t("当前")),
          ),
          el("span", { class: "scene-card-title" }, t(p.name)),
          el(
            "span",
            { class: "scene-card-desc" },
            t(p.description || sceneFallbackDesc(p.id)),
          ),
          el(
            "span",
            { class: "scene-card-meta" },
            el("span", { class: "scene-card-meta-count" }, t("{0} 项检测", p.items.length)),
            previewLabels && el("span", { class: "scene-card-meta-preview muted" }, previewLabels),
          ),
        );
      });
    if (builtInCards.length) {
      sections.push(
        el("div", { class: "scene-section-label" }, el("span", {}, t("内置推荐场景"))),
        el("div", { class: "scene-grid", role: "group", "aria-label": t("内置推荐场景") }, ...builtInCards),
      );
    }
    if (savedRules.length) {
      const ruleCards = savedRules.map((r) => {
        const selected = activePresetKey === "rule:" + r.id;
        const isDef = Boolean(effDefaultID && r.id === effDefaultID);
        return el(
          "button",
          {
            type: "button",
            class: "scene-card" + (selected ? " is-selected" : ""),
            "aria-pressed": String(selected),
            onclick: () => applySavedRule(r),
          },
          el(
            "div",
            { class: "scene-card-head" },
            el("span", { class: "scene-card-icon", "aria-hidden": "true" }, icon(isDef ? "star" : "rules")),
            isDef
              ? el("span", { class: "chip info" }, t("默认"))
              : selected && el("span", { class: "chip ok" }, t("当前")),
          ),
          el("span", { class: "scene-card-title" }, r.name),
          el(
            "span",
            { class: "scene-card-desc" },
            r.description ||
              t("{0} 项检测 · {1} 个后端", (r.items || []).length, (r.backends || []).length),
          ),
          el(
            "span",
            { class: "scene-card-meta" },
            el("span", { class: "scene-card-meta-count" }, t("{0} 项检测", (r.items || []).length)),
            el("span", { class: "scene-card-meta-preview muted" }, sortLabel(r.sort_by || r.params?.sort_by)),
          ),
        );
      });
      sections.push(
        el(
          "div",
          { class: "scene-section-label" },
          el("span", {}, t("我的常用方案")),
          link(t("管理规则"), "rules", "chip-link"),
        ),
        el("div", { class: "scene-grid", role: "group", "aria-label": t("我的常用方案") }, ...ruleCards),
      );
    }
    presetStrip.replaceChildren(...sections);
  }

  // launchBlockers lists what keeps the test from starting; Start stays
  // disabled and the summary says why until each is fixed. A missing source
  // is reported on the field when Start is pressed.
  let launchButtons = [];
  let launchBusy = false;
  const blockersHost = el("div", {
    class: "launch-blockers",
    id: "launch-blockers-" + Math.random().toString(36).slice(2, 8),
    role: "status",
    "aria-live": "polite",
    hidden: true,
  });
  function launchBlockers() {
    const out = [];
    if (!onlineBackends.length) out.push(t("暂无在线的执行后端"));
    else if (!cfg.backends.length) out.push(t("未选择执行后端：请在「执行后端」中选择后端"));
    if (!cfg.items.length) out.push(t("未选择检测项目：请选择场景或勾选检测项目"));
    const quick = quickState();
    if (quick.error) out.push(quick.error);
    else if (quick.cands && !quick.hits.length)
      out.push(t("筛选后没有命中节点：请调整包含或排除条件"));
    return out;
  }
  function renderBlockers(blockers) {
    const key = blockers.join("\n");
    if (blockersHost.dataset.key !== key) {
      blockersHost.dataset.key = key;
      blockersHost.hidden = !blockers.length;
      blockersHost.replaceChildren(
        ...(blockers.length
          ? [
              el("strong", {}, icon("alert"), t("暂不能开始测试")),
              el("ul", {}, blockers.map((b) => el("li", {}, b))),
            ]
          : []),
      );
    }
    for (const b of launchButtons) {
      if (launchBusy) continue;
      b.disabled = blockers.length > 0;
      if (blockers.length) b.setAttribute("aria-describedby", blockersHost.id);
      else b.removeAttribute("aria-describedby");
    }
  }

  function renderSummary() {
    itemCountOut.textContent = t("已选 {0} 项", cfg.items.length);
    const regexCount =
      (cfg.filter.include_regex ? 1 : 0) + (cfg.filter.exclude_regex ? 1 : 0);
    const filterCount =
      (cfg.filter.include?.length || 0) +
      (cfg.filter.exclude?.length || 0) +
      regexCount +
      (cfg.filter.protocols?.length || 0);
    const hasDownload = cfg.items.includes("bandwidth.download");
    const hasUpload = cfg.items.includes("bandwidth.upload");
    const advParamCount =
      (cfg.params.latency_samples && cfg.params.latency_samples !== 3 ? 1 : 0) +
      (cfg.params.timeout_seconds > 0 ? 1 : 0) +
      (cfg.params.single_timeout_seconds > 0 ? 1 : 0) +
      (cfg.per_node_limit ? 1 : 0);
    const paramModCount =
      advParamCount +
      (cfg.params.concurrency > 0 ? 1 : 0) +
      (cfg.params.sort_by && cfg.params.sort_by !== "original" ? 1 : 0) +
      (hasDownload && cfg.params.download_seconds > 0 ? 1 : 0) +
      (hasUpload && cfg.params.upload_seconds > 0 ? 1 : 0);

    tabCounts.items.textContent = String(cfg.items.length);
    tabCounts.params.textContent = String(paramModCount);
    tabCounts.params.hidden = paramModCount === 0;
    syncBackendSelectionUI();
    renderQuickFilter();

    advParamsBadge.textContent = String(advParamCount);
    advParamsBadge.hidden = advParamCount === 0;

    const backendNames = cfg.backends
      .map((id) => allBackends.find((b) => b.id === id)?.name || id)
      .slice(0, 2)
      .join("、");
    const backendText =
      cfg.backends.length === 0
        ? t("未选后端")
        : cfg.backends.length <= 2
          ? backendNames
          : t("{0} 等 {1} 个后端", backendNames, cfg.backends.length);

    const activeSceneName = getActiveSceneName();
    sceneStatusChip.textContent = activeSceneName;
    sceneStatusChip.className = "chip" + (activeRule ? " info" : "");

    const blockers = launchBlockers();
    renderBlockers(blockers);
    const ready = blockers.length === 0;
    const freshPreview = previewData && previewKey === configKey();
    summaryStatusChip.textContent = !onlineBackends.length
      ? t("无在线后端")
      : !ready
        ? t("待完善")
        : freshPreview
          ? t("{0} 个命中节点", previewData.filtered || 0)
          : t("可开测");
    summaryStatusChip.className =
      "chip " +
      (!onlineBackends.length || !ready
        ? "warn"
        : freshPreview
          ? previewData.filtered
            ? "ok"
            : "bad"
          : "ok");

    summarySceneVal.textContent = activeSceneName;
    summaryBackendsVal.textContent =
      backendText + " · " + t("已选 {0} / 最多 {1}", cfg.backends.length, maxBackends);
    summaryItemsVal.textContent = t("{0} 项检测", cfg.items.length);

    if (filterCount === 0) {
      summaryFilterVal.textContent = t("全部节点");
    } else {
      const fParts = [];
      if (cfg.filter.include?.length) fParts.push(t("含 {0}", cfg.filter.include.length));
      if (cfg.filter.exclude?.length) fParts.push(t("排 {0}", cfg.filter.exclude.length));
      if (regexCount > 0) fParts.push(t("正则 {0}", regexCount));
      if (cfg.filter.protocols?.length)
        fParts.push(cfg.filter.protocols.map((p) => p.toUpperCase()).join("/"));
      summaryFilterVal.textContent = fParts.join(" · ");
    }
    const quick = quickState();
    if (quick.cands && !quick.error)
      summaryFilterVal.textContent +=
        " · " + t("命中 {0} / 共 {1}", quick.hits.length, quick.cands.length);

    const pParts = [sortLabel(cfg.params.sort_by)];
    if (cfg.params.concurrency > 0) pParts.push(t("并发 {0}", cfg.params.concurrency));
    if (hasDownload && cfg.params.download_seconds > 0)
      pParts.push(t("下载 {0}s", cfg.params.download_seconds));
    if (hasUpload && cfg.params.upload_seconds > 0)
      pParts.push(t("上传 {0}s", cfg.params.upload_seconds));
    if (cfg.params.timeout_seconds > 0)
      pParts.push(t("总超时 {0}s", cfg.params.timeout_seconds));
    if (cfg.params.single_timeout_seconds > 0)
      pParts.push(t("单项 {0}s", cfg.params.single_timeout_seconds));
    if (cfg.per_node_limit) {
      pParts.push(
        t(
          "限额 {0}/{1}",
          bytes(cfg.per_node_limit.download_bytes),
          bytes(cfg.per_node_limit.upload_bytes),
        ),
      );
    }
    summaryParamsVal.textContent = pParts.join(" · ");

    summaryPreviewRow.hidden = !freshPreview;
    summaryPreviewVal.textContent = freshPreview
      ? t("{0} 个命中节点", previewData.filtered || 0)
      : "";

    mobileBarSummary.textContent = blockers.length
      ? blockers[0]
      : freshPreview
        ? t("{0} 个命中节点 · {1} 项检测", previewData.filtered || 0, cfg.items.length)
        : t("{0} 项检测 · {1}", cfg.items.length, backendText);
    mobileBarSummary.classList.toggle("is-blocked", blockers.length > 0);

    if (isHome) {
      homeSummaryChips.replaceChildren(
        ...[
          el(
            "span",
            { class: "chip" + (cfg.backends.length ? "" : " bad") },
            icon("server"),
            backendText,
          ),
          el(
            "span",
            { class: "chip" + (cfg.items.length ? "" : " warn") },
            icon("check"),
            t("{0} 项检测", cfg.items.length),
          ),
          globalZeroRetention
            ? el("span", { class: "chip warn" }, icon("shield"), t("全局零存留"))
            : ephemeralBox,
        ].filter(Boolean),
      );
    }
  }

  // Rule saving helpers & modal ("保存为常用方案")
  function ruleFlagPayload(ruleObj, isDefault) {
    return {
      name: ruleObj.name,
      description: ruleObj.description || "",
      is_default: Boolean(isDefault),
      sort_by: ruleObj.sort_by || ruleObj.params?.sort_by || "original",
      group_id: ruleObj.group_id || "",
      items: ruleObj.items || [],
      filter: ruleObj.filter || {},
      backends: ruleObj.backends || [],
      params: ruleObj.params || {},
      ...(ruleObj.per_node_limit ? { per_node_limit: ruleObj.per_node_limit } : {}),
    };
  }
  async function clearEditableDefaultFlags(excludeID = "") {
    for (const other of savedRules) {
      if (other.id !== excludeID && other.is_default && canEditRule(other)) {
        await put("/v1/rules/" + enc(other.id), ruleFlagPayload(other, false));
        other.is_default = false;
      }
    }
  }

  const saveRuleTriggerBtn =
    canSave &&
    btn(
      t("保存为常用方案"),
      () => openSaveRuleModal(),
      "ghost btn-sm",
      "save",
    );

  function syncRuleMeta() {
    const cur = activeRule;
    headerRuleChip.hidden = !cur;
    headerRuleChip.textContent = cur ? cur.name : "";
    if (saveRuleTriggerBtn) {
      const canUpdate = canEditRule(cur);
      saveRuleTriggerBtn.replaceChildren(
        icon("save"),
        canUpdate ? t("更新或另存方案") : t("保存为常用方案"),
      );
    }
  }

  function openSaveRuleModal() {
    syncConfigFromControls();
    const cur = activeRule;
    const effDefaultID = getEffectiveDefaultID();
    const canUpdate = canEditRule(cur);
    const isCurDef = Boolean(cur && cur.id === effDefaultID);

    const nameEl = input("rule_name", "text", cur?.name || "", {
      required: true,
      placeholder: t("例如：晚高峰解锁检测"),
    });
    const descEl = input("rule_desc", "text", cur?.description || "", {
      placeholder: t("可选：方案用途说明"),
    });
    const defSwitch = toggleSwitch("is_default", t("设为默认测试方案"), isCurDef, {
      description: t("下次进入新建测试与快捷启动时自动选中此方案"),
    });
    const modalErr = el("p", { class: "error-text", role: "alert", hidden: true });

    let modal;
    function buildRulePayload() {
      clearFieldErrors(ruleForm);
      modalErr.hidden = true;
      const title = nameEl.value.trim();
      if (!title) {
        fieldError(nameEl, t("请填写规则名称。"));
        nameEl.focus();
        return null;
      }
      if (!cfg.items.length) {
        modalErr.textContent = t("请至少选择一个检测项目。");
        modalErr.hidden = false;
        return null;
      }
      if (!cfg.backends.length) {
        modalErr.textContent = t("请至少选择一个在线执行后端。");
        modalErr.hidden = false;
        return null;
      }
      for (const [val, label] of [
        [cfg.filter.include_regex, t("包含")],
        [cfg.filter.exclude_regex, t("排除")],
      ]) {
        const msg = regexError(val, label);
        if (msg) {
          modalErr.textContent = msg;
          modalErr.hidden = false;
          return null;
        }
      }
      const dl = limitValueFromString(limitDownInput.value.trim());
      const ul = limitValueFromString(limitUpInput.value.trim());
      if ((dl !== undefined) !== (ul !== undefined)) {
        modalErr.textContent = t("请同时填写两个方向的上限，禁用的方向填 0。");
        modalErr.hidden = false;
        return null;
      }
      return {
        name: title,
        description: descEl.value.trim(),
        is_default: Boolean(defSwitch.input.checked),
        sort_by: cfg.params.sort_by || "original",
        group_id: groupID,
        items: cfg.items,
        filter: cfg.filter,
        backends: cfg.backends,
        params: cfg.params,
        ...(cfg.per_node_limit ? { per_node_limit: cfg.per_node_limit } : {}),
      };
    }

    async function persistNewRule() {
      const payload = buildRulePayload();
      if (!payload) return;
      const created = await post("/v1/rules", payload);
      if (created.is_default) {
        savedRules = savedRules.map((x) =>
          canEditRule(x) ? { ...x, is_default: false } : x,
        );
        await put("/v1/preferences", {
          ...prefs,
          default_rule_id: created.id,
          last_backends: cfg.backends,
          last_items: cfg.items,
          last_filter: cfg.filter,
          last_params: cfg.params,
        });
        currentDefaultRuleID = created.id;
        prefs.default_rule_id = created.id;
      }
      savedRules.push(created);
      activeRule = created;
      activePresetKey = "rule:" + created.id;
      delete ruleForm.dataset.dirty;
      await modal.close(true);
      syncRuleMeta();
      renderPresets();
      renderSummary();
      show(t("规则已保存。"));
    }

    async function persistUpdateRule() {
      if (!cur) return;
      const payload = buildRulePayload();
      if (!payload) return;
      const wasEffectiveDefault = cur.id === getEffectiveDefaultID();
      const updated = await put("/v1/rules/" + enc(cur.id), payload);
      const idx = savedRules.findIndex((x) => x.id === updated.id);
      if (idx >= 0) savedRules[idx] = updated;
      if (updated.is_default) {
        savedRules = savedRules.map((x) =>
          canEditRule(x) ? { ...x, is_default: x.id === updated.id } : x,
        );
        await put("/v1/preferences", {
          ...prefs,
          default_rule_id: updated.id,
          last_backends: cfg.backends,
          last_items: cfg.items,
          last_filter: cfg.filter,
          last_params: cfg.params,
        });
        currentDefaultRuleID = updated.id;
        prefs.default_rule_id = updated.id;
      } else if (wasEffectiveDefault) {
        await clearEditableDefaultFlags(updated.id);
        await put("/v1/preferences", {
          ...prefs,
          default_rule_id: "",
          last_backends: cfg.backends,
          last_items: cfg.items,
          last_filter: cfg.filter,
          last_params: cfg.params,
        });
        currentDefaultRuleID = "";
        prefs.default_rule_id = "";
      }
      activeRule = updated;
      activePresetKey = "rule:" + updated.id;
      delete ruleForm.dataset.dirty;
      await modal.close(true);
      syncRuleMeta();
      renderPresets();
      renderSummary();
      show(t("规则已更新。"));
    }

    const snapshotChips = el(
      "div",
      { class: "chips" },
      el("span", { class: "chip" }, icon("check"), t("{0} 项检测", cfg.items.length)),
      el("span", { class: "chip" }, icon("server"), t("{0} 个后端", cfg.backends.length)),
      el("span", { class: "chip" }, icon("list"), sortLabel(cfg.params.sort_by)),
    );

    const ruleForm = form(
      async () => {
        await persistNewRule();
      },
      el("div", { class: "flow" }, field(t("规则名称"), nameEl), field(t("方案说明（可选）"), descEl)),
      defSwitch,
      el(
        "div",
        { class: "summary-ephemeral" },
        el("small", { class: "muted", style: "display:block;margin-bottom:6px" }, t("将保存当前配置：")),
        snapshotChips,
      ),
      modalErr,
    );
    ruleForm.noValidate = true;

    modal = openModal({
      title: canUpdate ? t("保存或更新常用方案") : t("保存为常用方案"),
      subtitle: t("保存当前检测项目、执行后端、筛选条件与参数，方便一键复用。"),
      icon: "save",
      size: "md",
      body: (h) => {
        ruleForm.id = h.formId;
        return ruleForm;
      },
      footer: (h) => [
        el(
          "div",
          { class: "actions" },
          cur &&
            !isCurDef &&
            btn(
              t("设当前方案为默认"),
              async () => {
                if (canEditRule(cur)) {
                  const updated = await put(
                    "/v1/rules/" + enc(cur.id),
                    ruleFlagPayload(cur, true),
                  );
                  savedRules = savedRules.map((x) =>
                    x.id === updated.id
                      ? { ...updated, is_default: true }
                      : canEditRule(x)
                        ? { ...x, is_default: false }
                        : x,
                  );
                  activeRule = { ...updated, is_default: true };
                } else {
                  await clearEditableDefaultFlags(cur.id);
                }
                await put("/v1/preferences", {
                  ...prefs,
                  default_rule_id: cur.id,
                  last_backends: cfg.backends,
                  last_items: cfg.items,
                  last_filter: cfg.filter,
                  last_params: cfg.params,
                });
                currentDefaultRuleID = cur.id;
                prefs.default_rule_id = cur.id;
                delete ruleForm.dataset.dirty;
                await h.close(true);
                syncRuleMeta();
                renderPresets();
                renderSummary();
                show(t("已将「{0}」设为默认方案。", cur.name));
              },
              "ghost btn-sm",
              "star",
            ),
        ),
        el(
          "div",
          { class: "actions" },
          btn(t("取消"), () => h.requestClose("cancel"), "ghost"),
          canUpdate &&
            btn(t("更新此规则"), persistUpdateRule, "secondary", "save"),
          el(
            "button",
            { type: "submit", form: h.formId, class: "primary" },
            icon(canUpdate ? "plus" : "save"),
            canUpdate ? t("另存为新规则") : t("保存规则"),
          ),
        ),
      ],
      initialFocus: nameEl,
    });
  }

  // Progressive-disclosure customization panes (used in #new and #rule/{id})
  const paneItems = el(
    "div",
    { class: "custom-pane", role: "tabpanel", id: "wb-pane-items" },
    el(
      "div",
      { class: "item-search-bar" },
      itemSearchInput,
      itemCountOut,
      btn(
        t("全选可用项"),
        () => {
          cfg.items = enabledItemsFor(cfg.backends).map((i) => i.id);
          activePresetKey = "custom";
          pushConfigToControls();
        },
        "ghost btn-sm",
      ),
      btn(
        t("清空"),
        () => {
          cfg.items = [];
          activePresetKey = "custom";
          pushConfigToControls();
        },
        "ghost btn-sm",
      ),
    ),
    itemsWrap,
  );

  const offlineCount = allBackends.filter((b) => b.state === "offline").length;
  // Step 3: execution backends are always on screen.
  const backendsBody = el(
    "div",
    { class: "flow" },
    el(
      "div",
      { class: "launch-section-head" },
      el(
        "span",
        { class: "muted" },
        t("在线 {0} / 共 {1}", onlineBackends.length, allBackends.length),
      ),
      offlineCount > 0 &&
        state.account?.role === "admin" &&
        !state.group &&
        link(t("管理后端"), "admin/backends", "chip-link"),
    ),
    backendLimitNote,
    backendNotice,
    backendsWrap,
  );

  const paneParams = el(
    "div",
    { class: "custom-pane", role: "tabpanel", id: "wb-pane-params", hidden: true },
    bandwidthBox,
    el(
      "div",
      { class: "field-grid" },
      field(t("并发节点数"), concurrencyInput, concurrencyHint),
      field(t("报告默认排序"), sortSelect),
    ),
    advancedParamsFold,
  );

  const customPanes = {
    items: paneItems,
    params: paneParams,
  };
  const customTabDefs = [
    ["items", "check", t("检测项目")],
    ["params", "sliders", t("参数与排序")],
  ];
  const customTabButtons = new Map();
  const customTabsBar = el(
    "div",
    { class: "custom-tabs", role: "tablist", "aria-label": t("自定义微调分组") },
    customTabDefs.map(([key, iconName, label]) => {
      const b = el(
        "button",
        {
          type: "button",
          role: "tab",
          class: "custom-tab",
          "aria-selected": "false",
          "aria-controls": customPanes[key].id,
          onclick: () => openCustomTab(key),
          onkeydown: (e) => {
            if (e.key !== "ArrowLeft" && e.key !== "ArrowRight") return;
            e.preventDefault();
            const keys = customTabDefs.map((d) => d[0]);
            const idx = keys.indexOf(key);
            const nextKey =
              keys[(idx + (e.key === "ArrowRight" ? 1 : -1) + keys.length) % keys.length];
            openCustomTab(nextKey);
            customTabButtons.get(nextKey)?.focus();
          },
        },
        icon(iconName),
        el("span", {}, label),
        tabCounts[key],
      );
      customTabButtons.set(key, b);
      return b;
    }),
  );
  const customBodyHost = el(
    "div",
    { class: "flow", hidden: true },
    paneItems,
    paneParams,
  );
  const toggleCustomBtn = el(
    "button",
    {
      type: "button",
      class: "ghost btn-sm",
      "aria-expanded": "false",
      onclick: () => setCustomOpen(!customOpen),
    },
    icon("sliders"),
    t("展开微调"),
  );
  function syncCustomTabsUI() {
    customBodyHost.hidden = !customOpen;
    toggleCustomBtn.setAttribute("aria-expanded", String(customOpen));
    toggleCustomBtn.replaceChildren(
      icon("sliders"),
      customOpen ? t("收起微调") : t("展开微调"),
    );
    for (const [key, b] of customTabButtons) {
      const selected = customOpen && activeCustomTab === key;
      b.classList.toggle("is-selected", selected);
      b.setAttribute("aria-selected", String(selected));
      customPanes[key].hidden = !selected;
    }
  }
  function setCustomOpen(open) {
    customOpen = Boolean(open);
    syncCustomTabsUI();
  }
  function openCustomTab(key) {
    if (customPanes[key]) activeCustomTab = key;
    customOpen = true;
    syncCustomTabsUI();
  }
  syncCustomTabsUI();

  // Client-side checks before preview / start; reveals the exact tab & fold if needed.
  function checkFields() {
    syncConfigFromControls();
    clearFieldErrors(root);
    const bad = [];
    if (!isHome) {
      const firstNumber = validateNumbers(root, { focus: false });
      if (firstNumber) bad.push(firstNumber);
    }
    if (useFileMode) {
      const upload = file.files?.[0];
      if (!upload)
        bad.push(fieldError(file, t("请添加订阅、分享链接或节点配置。")));
      else if (upload.size > 16 * 1024 * 1024)
        bad.push(fieldError(file, t("文件过大，请使用 16 MiB 以内的文件。")));
    } else if (!source.value.trim()) {
      bad.push(fieldError(source, t("请添加订阅、分享链接或节点配置。")));
    }
    if (!cfg.items.length) {
      bad.push(fieldError(isHome ? source : itemsWrap, t("请至少选择一个检测项目。")));
    }
    if (!cfg.backends.length) {
      bad.push(
        fieldError(
          isHome ? source : backendsWrap,
          onlineBackends.length
            ? t("请至少选择一个在线执行后端。")
            : t("暂无在线的执行位置，可切换资源空间或稍后再试。"),
        ),
      );
    }
    if (!isHome) {
      for (const [box, label] of [
        [includeRegexInput, t("包含")],
        [excludeRegexInput, t("排除")],
      ]) {
        const message = regexError(box.value, label);
        if (message) bad.push(fieldError(box, message));
      }
      rawLimitDown = limitDownInput.value.trim();
      rawLimitUp = limitUpInput.value.trim();
      const dl = limitValueFromString(rawLimitDown);
      const ul = limitValueFromString(rawLimitUp);
      if ((dl !== undefined) !== (ul !== undefined)) {
        const missing = dl === undefined ? limitDownInput : limitUpInput;
        if (!missing.hasAttribute("aria-invalid"))
          bad.push(fieldError(missing, t("请同时填写两个方向的上限，禁用的方向填 0。")));
      }
    }
    if (!bad.length) return true;
    const first = bad.reduce((a, b) =>
      a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_PRECEDING ? b : a,
    );
    if (!isHome) {
      for (const [key, pane] of Object.entries(customPanes)) {
        if (pane.contains(first)) {
          openCustomTab(key);
          break;
        }
      }
      let foldEl = first.closest("details");
      while (foldEl) {
        foldEl.open = true;
        foldEl = foldEl.parentElement?.closest("details");
      }
    }
    first.focus({ preventScroll: true });
    first.scrollIntoView({ block: "center" });
    return false;
  }

  async function readInputPayload() {
    const upload = useFileMode ? file.files?.[0] : null;
    const text = useFileMode ? "" : source.value.trim();
    if (upload && upload.size > 16 * 1024 * 1024)
      throw Error(t("文件过大，请使用 16 MiB 以内的文件。"));
    if (!upload && !text) throw Error(t("请添加订阅、分享链接或节点配置。"));
    const content = upload ? await upload.text() : text;
    const kind =
      !upload && singleHTTP(text) ? addressKind.value || "subscription_url" : "auto";
    return {
      kind,
      value: content,
      file_name: upload ? upload.name : "",
    };
  }

  function validateLaunchConfig() {
    syncConfigFromControls();
    validateRegexClient(cfg.filter.include_regex, t("包含"));
    validateRegexClient(cfg.filter.exclude_regex, t("排除"));
    rawLimitDown = limitDownInput.value.trim();
    rawLimitUp = limitUpInput.value.trim();
    const dl = limitValueFromString(rawLimitDown);
    const ul = limitValueFromString(rawLimitUp);
    if ((dl !== undefined) !== (ul !== undefined)) {
      throw Error(t("请同时填写两个方向的上限，禁用的方向填 0。"));
    }
    if (!cfg.items.length) throw Error(t("请至少选择一个检测项目。"));
    if (!cfg.backends.length) {
      throw Error(
        onlineBackends.length
          ? t("请至少选择一个在线执行后端。")
          : t("暂无在线的执行位置，可切换资源空间或稍后再试。"),
      );
    }
  }

  function rememberPreferencesAsync() {
    const payload = {
      default_rule_id: getEffectiveDefaultID(),
      last_backends: cfg.backends,
      last_items: cfg.items,
      last_filter: cfg.filter,
      last_params: cfg.params,
      report_prefs: prefs.report_prefs || {},
    };
    put("/v1/preferences", payload).catch(() => {});
  }

  function goToAdvancedCustomize() {
    if (!useFileMode && source.value.trim()) {
      state.quickInput = source.value;
    }
    pendingHomeTransfer = {
      presetKey: activePresetKey,
      ruleId: activeRule?.id || "",
      ephemeral: Boolean(ephemeralInput?.checked && !globalZeroRetention),
      useFile: useFileMode,
      files: useFileMode && file.files?.length ? file.files : null,
    };
    delete dirtyForm.dataset.dirty;
    route("new");
  }

  function renderDiagnostics(err) {
    const data = err?.data || {};
    const details = data.details && typeof data.details === "object" ? data.details : null;
    const alerts = [];
    const fixes = [];

    const mainMsg = err?.message || t("无法开始测试，请检查配置。");
    alerts.push(note(mainMsg, "bad"));

    if (details) {
      for (const msg of uniqueFailureMessages(details)) {
        if (msg !== mainMsg) alerts.push(note(msg, "bad"));
      }
      for (const w of summarizeWarnings(details.warnings)) {
        alerts.push(note(w, "warn"));
      }
      for (const r of summarizeRestrictions(details.restrictions)) {
        alerts.push(note(t("执行能力限制") + " · " + r, "warn"));
      }
      if ((details.unavailable || []).length > 0) {
        const names = details.unavailable.map((id) => labelMap.get(id) || id).join("、");
        alerts.push(note(t("当前后端无法执行：") + names, "warn"));
        const dropSet = new Set(details.unavailable);
        fixes.push(
          btn(
            t("剔除不支持项并重试"),
            async () => {
              cfg.items = cfg.items.filter((id) => !dropSet.has(id));
              activePresetKey = "custom";
              pushConfigToControls();
              await runDirectLaunch();
            },
            "secondary btn-sm",
            "zap",
          ),
        );
      }
      if ((details.offline_backends || []).length > 0 && onlineBackends.length > 0) {
        fixes.push(
          btn(
            t("切换至在线后端"),
            async () => {
              cfg.backends = fitBackends(onlineBackends.map((b) => b.id)).ids;
              pushConfigToControls();
              await runDirectLaunch();
            },
            "secondary btn-sm",
            "server",
          ),
        );
      }
      if (details.valid > 0 && details.filtered === 0) {
        fixes.push(
          btn(
            t("清空筛选条件"),
            () => {
              cfg.filter = {
                include: [],
                exclude: [],
                include_regex: "",
                exclude_regex: "",
                protocols: [],
              };
              pushConfigToControls();
              diagHost.replaceChildren();
              show(t("已清空节点筛选条件，可重新开始测试。"));
            },
            "secondary btn-sm",
            "filter",
          ),
        );
      }
      if ((details.restrictions || []).length > 0) {
        const fast = effectiveQuickPresets(cfg.backends).find((p) => p.id === "fast");
        if (fast?.items?.length) {
          fixes.push(
            btn(
              t("改用极速连通检测"),
              async () => {
                applyQuickPreset(fast);
                await runDirectLaunch();
              },
              "secondary btn-sm",
              "zap",
            ),
          );
        }
      }
      if (details.max_concurrency > 0) {
        fixes.push(
          btn(
            t("调整并发至上限 ({0})", details.max_concurrency),
            async () => {
              cfg.params.concurrency = details.max_concurrency;
              pushConfigToControls();
              await runDirectLaunch();
            },
            "secondary btn-sm",
            "sliders",
          ),
        );
      }
      if (
        details.max_seconds > 0 &&
        (details.direction === "download" || details.direction === "upload")
      ) {
        const dir = details.direction;
        const dirLabel = dir === "upload" ? t("上传") : t("下载");
        fixes.push(
          btn(
            t("调整{0}时长至上限 ({1} 秒)", dirLabel, details.max_seconds),
            async () => {
              cfg.params[dir + "_seconds"] = details.max_seconds;
              pushConfigToControls();
              await runDirectLaunch();
            },
            "secondary btn-sm",
            "sliders",
          ),
        );
      }
      if (data.code === "quota_exceeded") {
        fixes.push(link(t("查看资源用量"), "usage", "secondary btn-sm", "usage"));
      }
    }

    if (isHome) {
      fixes.push(
        btn(t("高级自定义"), goToAdvancedCustomize, "ghost btn-sm", "sliders"),
      );
    } else if (!customOpen) {
      fixes.push(
        btn(t("展开微调"), () => setCustomOpen(true), "ghost btn-sm", "sliders"),
      );
    }

    diagHost.replaceChildren(
      el(
        "div",
        { class: "diag-card", role: "alert" },
        el(
          "div",
          { class: "diag-head" },
          el("strong", {}, icon("alert"), t("启动已拦截（未创建空任务，未扣减额度）")),
          el(
            "button",
            {
              type: "button",
              class: "icon-button",
              "aria-label": t("关闭提示"),
              onclick: () => diagHost.replaceChildren(),
            },
            icon("close"),
          ),
        ),
        el("div", { class: "confirm-alerts" }, ...alerts),
        fixes.length > 0 && el("div", { class: "diag-actions" }, ...fixes),
      ),
    );
    diagHost.scrollIntoView({ block: "nearest" });
  }

  function renderPreviewDrawer(p, key = configKey()) {
    previewData = p;
    previewKey = key;
    renderSummary();
    const est = p.estimate || {};
    const remain = p.usage?.remaining || {};
    const quotaFmt = (v) => (v === -1 ? t("不限") : (v ?? t("未知")));
    const capabilities = Object.entries(p.backend_items || {}).map(([id, items]) => [
      allBackends.find((b) => b.id === id)?.name || id,
      ...["available", "unavailable", "unknown"].map(
        (st) =>
          Object.entries(items || {})
            .filter(([, value]) => value === st)
            .map(([item]) => labelMap.get(item) || item)
            .join("、") || "—",
      ),
    ]);
    const failureMsgs = uniqueFailureMessages(p);
    const mergedWarnings = summarizeWarnings(p.warnings);
    const mergedRestrictions = summarizeRestrictions(p.restrictions);
    const blocked =
      !(p.filtered > 0 && (p.selection?.selected?.length || 0) > 0 && (p.selected_backends?.length || 0) > 0) ||
      !!p.restrictions?.length ||
      !!p.unavailable?.length;

    const confirmDraftBtn = el(
      "button",
      {
        type: "button",
        class: "primary btn-sm",
        disabled: blocked,
        onclick: async () => {
          if (previewKey !== configKey()) {
            syncPreviewStale();
            return;
          }
          confirmDraftBtn.disabled = true;
          confirmDraftBtn.setAttribute("aria-busy", "true");
          try {
            const body = { draft_id: p.draft_id, revision: p.revision };
            if (ephemeralInput?.checked && !globalZeroRetention) body.ephemeral = true;
            const res = await post("/v1/tasks", body);
            launchSubmitted = true;
            clearUnsaved(root);
            rememberPreferencesAsync();
            state.launch = null;
            openBookmark("report", res.report_number);
          } catch (e) {
            if (e.name !== "AbortError") renderDiagnostics(e);
          } finally {
            if (confirmDraftBtn.isConnected) {
              confirmDraftBtn.removeAttribute("aria-busy");
              confirmDraftBtn.disabled = blocked || previewKey !== configKey();
            }
          }
        },
      },
      icon("play"),
      t("按预览确认开测"),
    );

    const repreviewBtn = btn(
      t("重新预览"),
      async () => {
        diagHost.replaceChildren();
        if (!checkFields()) return;
        try {
          await runPreview();
        } catch (e) {
          if (e.name !== "AbortError") renderDiagnostics(e);
        }
      },
      "secondary btn-sm",
      "refresh",
    );
    const staleBar = el(
      "div",
      { class: "preview-stale-bar", role: "status", hidden: true },
      el(
        "span",
        {},
        icon("alert"),
        t("配置或节点源已变更，当前预览已过期，需重新预览后再确认开测。"),
      ),
      repreviewBtn,
    );

    const backendQuota = p.usage?.backends || [];
    const previewContent = el(
      "div",
      { class: "preview-content flow" },
      el(
        "div",
        { class: "stats inset-stats" },
        stat(t("已识别"), p.recognized ?? "—", null),
        stat(t("有效"), p.valid ?? "—", null),
        stat(t("筛选后"), p.filtered ?? "—", null, { tone: p.filtered ? "ok" : "bad" }),
        stat(
          t("预估下载上限"),
          bytes(est.download_bytes),
          t("剩余") + " " + bytes(remain.download_bytes),
        ),
        stat(
          t("预估上传上限"),
          bytes(est.upload_bytes),
          t("剩余") + " " + bytes(remain.upload_bytes),
        ),
        stat(
          t("任务数"),
          est.tasks ?? "—",
          t("剩余") + " " + quotaFmt(remain.tasks),
        ),
      ),
      (failureMsgs.length > 0 ||
        mergedWarnings.length > 0 ||
        mergedRestrictions.length > 0 ||
        (p.unavailable || []).length > 0) &&
        el(
          "div",
          { class: "confirm-alerts" },
          ...failureMsgs.map((x) => note(x, "bad")),
          ...mergedWarnings.map((x) => note(x, "warn")),
          ...mergedRestrictions.map((x) => note(t("执行能力限制") + " · " + x, "warn")),
          (p.unavailable || []).length > 0 &&
            note(
              t("当前后端无法执行：") +
                p.unavailable.map((id) => labelMap.get(id) || id).join("、"),
              "warn",
            ),
        ),
      p.nodes?.length > 0 &&
        el(
          "details",
          { open: p.nodes.length <= 15 ? "open" : null },
          el("summary", {}, t("节点清单") + " · " + p.nodes.length),
          el(
            "ul",
            { class: "node-list" },
            p.nodes.map((n) =>
              el(
                "li",
                {},
                el("span", {}, n.name),
                el("span", { class: "chip" }, n.protocol),
              ),
            ),
          ),
        ),
      capabilities.length > 0 &&
        el(
          "details",
          {},
          el("summary", {}, t("各后端检测能力")),
          table([t("后端"), t("可执行"), t("不可执行"), t("能力未知")], capabilities),
        ),
      backendQuota.length > 0 &&
        el(
          "details",
          {},
          el("summary", {}, t("各后端剩余额度")),
          el(
            "div",
            { class: "backend-remaining" },
            table(
              [t("执行后端"), t("任务数"), t("下载流量"), t("上传流量")],
              backendQuota.map((b) => [
                b.name || b.id,
                quotaFmt(b.remaining?.tasks),
                bytes(b.remaining?.download_bytes),
                bytes(b.remaining?.upload_bytes),
              ]),
              { nowrap: [0] },
            ),
          ),
        ),
      (p.invalid?.length || 0) > 0 &&
        el(
          "details",
          {},
          el("summary", {}, t("无效条目") + " · " + p.invalid.length),
          el(
            "ul",
            { class: "node-list" },
            p.invalid.map((x) => el("li", {}, formatImportFailure(x))),
          ),
        ),
    );
    const drawer = el(
      "div",
      { class: "preview-drawer" },
      el(
        "div",
        { class: "preview-drawer-head" },
        el(
          "strong",
          {},
          icon("eye", "icon section-icon"),
          " ",
          t("节点与额度预览"),
          " · ",
          t("{0} 个命中节点", p.filtered || 0),
        ),
        el(
          "div",
          { class: "actions" },
          confirmDraftBtn,
          btn(
            t("关闭预览"),
            () => {
              previewData = null;
              activePreviewDrawer = null;
              previewHost.replaceChildren();
              renderSummary();
            },
            "ghost btn-sm",
            "close",
          ),
        ),
      ),
      staleBar,
      previewContent,
    );
    activePreviewDrawer = { drawer, staleBar, confirmDraftBtn, blocked };
    previewHost.replaceChildren(drawer);
    syncPreviewStale();
    previewHost.scrollIntoView({ block: "nearest" });
  }

  async function runPreview() {
    diagHost.replaceChildren();
    const inputObj = await readInputPayload();
    validateLaunchConfig();
    const payload = {
      input: inputObj,
      group_id: groupID,
      backends: cfg.backends,
      items: cfg.items,
      filter: cfg.filter,
      params: cfg.params,
      ...(cfg.per_node_limit ? { per_node_limit: cfg.per_node_limit } : {}),
      ...(state.launch?.continuation_id
        ? { continuation_id: state.launch.continuation_id }
        : {}),
    };
    const key = configKey();
    const version = inputVersion;
    const p = await post("/v1/preview", payload);
    if (!root.isConnected || signal?.aborted) return;
    // Nodes before filtering drive the live quick-filter count until the
    // source changes.
    candidates = Array.isArray(p.candidates) ? p.candidates : p.nodes || [];
    candidatesVersion = version;
    renderPreviewDrawer(p, key);
  }

  const startBtn = el(
    "button",
    {
      type: "button",
      class: "primary",
      "data-main": "",
      disabled: !onlineBackends.length,
    },
    icon("play"),
    t("开始测试"),
  );
  const mobileStartBtn = el(
    "button",
    {
      type: "button",
      class: "primary btn-sm",
      "data-main": "",
      disabled: !onlineBackends.length,
    },
    icon("play"),
    t("开始测试"),
  );

  launchButtons = [startBtn, mobileStartBtn];

  function setLaunchBusy(busy) {
    launchBusy = busy;
    for (const b of [startBtn, mobileStartBtn]) {
      if (!b.isConnected) continue;
      if (busy) {
        b.disabled = true;
        b.setAttribute("aria-busy", "true");
      } else {
        b.removeAttribute("aria-busy");
      }
    }
    if (!busy) renderBlockers(launchBlockers());
  }

  function isFilterEmpty(f) {
    if (!f) return true;
    return (
      !(f.include || []).length &&
      !(f.exclude || []).length &&
      !String(f.include_regex || "").trim() &&
      !String(f.exclude_regex || "").trim() &&
      !(f.protocols || []).length
    );
  }

  function shouldAttachRuleID() {
    if (!activeRule) return false;
    if (!isFilterEmpty(activeRule.filter) && isFilterEmpty(cfg.filter)) return false;
    if (activeRule.per_node_limit && !cfg.per_node_limit) return false;
    return true;
  }

  async function runDirectLaunch() {
    if (startBtn.disabled) return;
    diagHost.replaceChildren();
    if (!checkFields()) return;
    setLaunchBusy(true);
    try {
      const inputObj = await readInputPayload();
      validateLaunchConfig();
      const payload = {
        direct: true,
        input: inputObj,
        group_id: groupID,
        backends: cfg.backends,
        items: cfg.items,
        filter: cfg.filter,
        params: cfg.params,
        ...(cfg.per_node_limit ? { per_node_limit: cfg.per_node_limit } : {}),
        ...(shouldAttachRuleID() ? { rule_id: activeRule.id } : {}),
        ...(ephemeralInput?.checked && !globalZeroRetention ? { ephemeral: true } : {}),
        ...(state.launch?.continuation_id
          ? { continuation_id: state.launch.continuation_id }
          : {}),
      };
      const result = await post("/v1/tasks", payload);
      if (!root.isConnected || signal?.aborted) return;
      launchSubmitted = true;
      clearUnsaved(root);
      rememberPreferencesAsync();
      state.launch = null;
      openBookmark("report", result.report_number);
    } catch (e) {
      if (e.name !== "AbortError") renderDiagnostics(e);
    } finally {
      setLaunchBusy(false);
    }
  }
  startBtn.addEventListener("click", runDirectLaunch);
  mobileStartBtn.addEventListener("click", runDirectLaunch);

  const previewBtn = el(
    "button",
    { type: "button", class: "secondary", disabled: !onlineBackends.length },
    icon("eye"),
    t("预览节点与额度"),
  );
  const mobilePreviewBtn = el(
    "button",
    { type: "button", class: "secondary btn-sm", disabled: !onlineBackends.length },
    icon("eye"),
    t("预览"),
  );
  async function handlePreviewClick() {
    if (previewBtn.disabled) return;
    diagHost.replaceChildren();
    if (!checkFields()) return;
    for (const b of [previewBtn, mobilePreviewBtn]) {
      b.disabled = true;
      b.setAttribute("aria-busy", "true");
    }
    try {
      await runPreview();
    } catch (e) {
      if (e.name !== "AbortError") renderDiagnostics(e);
    } finally {
      for (const b of [previewBtn, mobilePreviewBtn]) {
        if (!b.isConnected) continue;
        b.removeAttribute("aria-busy");
        b.disabled = !onlineBackends.length;
      }
    }
  }
  previewBtn.addEventListener("click", handlePreviewClick);
  mobilePreviewBtn.addEventListener("click", handlePreviewClick);

  // Support Ctrl/Cmd+Enter inside textarea to trigger 1-click direct launch
  source.addEventListener("keydown", (e) => {
    if ((e.metaKey || e.ctrlKey) && e.key === "Enter") {
      e.preventDefault();
      runDirectLaunch();
    }
  });

  // Sync initial controls & summary, then snapshot baseline for dirtyGuard
  pushConfigToControls();
  initialConfigSnapshot = configSnapshot();
  syncDirtyState();

  // Keyboard shortcut hint; hidden on touch screens and in the Mini App.
  const kbdHint = el(
    "span",
    { class: "launch-kbd", title: t("在输入框中按 Ctrl/⌘ + Enter 直接开始测试") },
    el("kbd", {}, "Ctrl/⌘"),
    "+",
    el("kbd", {}, "Enter"),
  );

  // No backend online notice
  const offlineNote = () => {
    const n = note(t("暂无在线的执行位置，可切换资源空间或稍后再试。"), "warn");
    n.classList.add("backend-offline-hint");
    n.setAttribute("role", "status");
    if (state.account?.role === "admin" && !state.group)
      n.append(link(t("管理后端"), "admin/backends", "chip-link"));
    return n;
  };

  if (isHome) {
    const advancedBtn = el(
      "button",
      {
        type: "button",
        class: "ghost",
        onclick: goToAdvancedCustomize,
      },
      icon("sliders"),
      t("高级自定义"),
      icon("arrowRight"),
    );
    root.append(
      ...[
        dirtyForm,
        el(
          "div",
          { class: "home-quick-head" },
          el(
            "div",
            { class: "launch-head-title" },
            icon("zap", "icon section-icon"),
            el("h2", {}, t("极速直测")),
            headerRuleChip,
          ),
          el(
            "div",
            { class: "segmented", role: "group", "aria-label": t("输入方式") },
            pasteBtn,
            uploadBtn,
          ),
        ),
        baseQuickPresets.length + savedRules.length > 0 && presetStrip,
        el(
          "div",
          { class: "launch-input-row" },
          textField,
          formatHint,
          addressField,
          fileArea,
        ),
        !onlineBackends.length && offlineNote(),
        diagHost,
        onlineBackends.length > 0 && blockersHost,
        el(
          "div",
          { class: "home-quick-actions" },
          el("div", { class: "launch-action-left" }, homeSummaryChips),
          el(
            "div",
            { class: "launch-action-right" },
            advancedBtn,
            kbdHint,
            startBtn,
          ),
        ),
      ].filter(Boolean),
    );
    toastLiftBar = null;
    scheduleToastLift();
    return root;
  }

  // Full #new and #rule/{id} workbench: 1 source & quick filter, 2 what to
  // test, 3 where to run it, then the always-visible confirmation summary.
  const stepHead = (num, title, ...end) =>
    el(
      "div",
      { class: "workbench-step-head" },
      el(
        "div",
        { class: "workbench-step-title" },
        el("span", { class: "workbench-step-num", "aria-hidden": "true" }, num),
        el("h2", {}, title),
        num === "1" && headerRuleChip,
      ),
      ...end,
    );
  const stepSourceCard = el(
    "section",
    { class: "workbench-card workbench-step-source" },
    stepHead(
      "1",
      t("来源与快速筛选"),
      el(
        "div",
        { class: "segmented", role: "group", "aria-label": t("输入方式") },
        pasteBtn,
        uploadBtn,
      ),
    ),
    el(
      "div",
      { class: "launch-input-row" },
      textField,
      formatHint,
      addressField,
      fileArea,
    ),
    quickFilterBox,
  );

  const hasScenes = baseQuickPresets.length + savedRules.length > 0;
  const stepItemsCard = el(
    "section",
    { class: "workbench-card workbench-step-items" },
    stepHead("2", t("检测内容"), sceneStatusChip),
    hasScenes && presetStrip,
    el(
      "div",
      { class: "workbench-custom-head" },
      el("span", { class: "muted" }, t("按需微调检测项目、参数与报告排序")),
      toggleCustomBtn,
    ),
    customTabsBar,
    customBodyHost,
  );

  const stepBackendsCard = el(
    "section",
    { class: "workbench-card workbench-step-backends" },
    stepHead("3", t("执行后端"), backendCountChip),
    !onlineBackends.length && offlineNote(),
    backendsBody,
  );

  const summaryCard = el(
    "section",
    { class: "workbench-summary-card", "aria-label": t("配置摘要") },
    el(
      "div",
      { class: "workbench-summary-head" },
      el("h2", {}, icon("zap", "icon section-icon"), t("确认并开始")),
      summaryStatusChip,
    ),
    el(
      "dl",
      { class: "summary-list" },
      el("div", { class: "summary-item" }, el("dt", {}, t("当前方案")), summarySceneVal),
      el("div", { class: "summary-item" }, el("dt", {}, t("执行后端")), summaryBackendsVal),
      el("div", { class: "summary-item" }, el("dt", {}, t("检测项目")), summaryItemsVal),
      el("div", { class: "summary-item" }, el("dt", {}, t("节点筛选")), summaryFilterVal),
      el("div", { class: "summary-item" }, el("dt", {}, t("运行参数")), summaryParamsVal),
      summaryPreviewRow,
    ),
    el(
      "div",
      { class: "summary-ephemeral" },
      globalZeroRetention
        ? el(
            "div",
            { class: "flow", style: "gap:4px" },
            el("span", { class: "chip warn" }, icon("shield"), t("全局零存留")),
            el("small", { class: "muted" }, t("当前实例已启用全局零存留，结果不写入历史。")),
          )
        : ephemeralBox,
    ),
    el(
      "div",
      { class: "summary-actions" },
      blockersHost,
      startBtn,
      el("div", { class: "summary-secondary-row" }, previewBtn),
      saveRuleTriggerBtn,
      el("div", { style: "display:flex;justify-content:center" }, kbdHint),
    ),
  );

  const mobileBar = el(
    "div",
    { class: "workbench-mobile-bar" },
    mobileBarSummary,
    el("div", { class: "actions" }, mobilePreviewBtn, mobileStartBtn),
  );

  root.append(
    dirtyForm,
    el(
      "div",
      { class: "workbench-grid" },
      el(
        "div",
        { class: "workbench-main" },
        stepSourceCard,
        diagHost,
        previewHost,
        stepItemsCard,
        stepBackendsCard,
      ),
      el("aside", { class: "workbench-aside" }, summaryCard),
    ),
    mobileBar,
  );
  watchActionBar(mobileBar, root);

  return root;
}

// wizard serves #new, #rule/{id} and legacy #draft/{id} routes.
export async function wizard({ draft, rule = "", canSave, signal } = {}) {
  if (draft) {
    const saved = history.state?.draft === draft.draft_id ? history.state : {};
    const query = draft.group_id ? "?group_id=" + enc(draft.group_id) : "";
    const [available, rules] = await Promise.all([
      api("/v1/backends" + query, { signal }),
      saved.rule ? api("/v1/rules" + query, { signal }) : null,
    ]);
    const original = rules?.rules?.find((r) => r.id === saved.rule);
    return [
      head(t("确认测试"), [icon("layers"), groupLabel(draft.group_id)]),
      editor(
        draft,
        saved.step !== "options",
        available.backends || [],
        canSave,
        original,
      ),
    ];
  }
  const groupID = state.launch?.group_id ?? state.group;
  const query = groupID ? "?group_id=" + enc(groupID) : "";
  const catalog = await api("/v1/catalog" + query, { signal });
  const original = rule
    ? (catalog.rules || []).find((r) => r.id === rule)
    : null;
  if (rule && !original) throw Error(t("当前空间没有这条规则。"));

  const allBackends = catalog.backends || [];
  const offlineCount = allBackends.filter((b) => b.state === "offline").length;
  const offlineHint =
    offlineCount > 0 &&
    offlineCount < allBackends.length &&
    el(
      "p",
      { class: "note warn backend-offline-hint", role: "status" },
      icon("alert"),
      el("span", {}, t("{0} 个执行后端离线，测试仅使用在线后端。", offlineCount)),
      state.account?.role === "admin" &&
        !state.group &&
        link(t("管理后端"), "admin/backends", "chip-link"),
    );

  return [
    head(
      rule ? t("使用方案测试") : t("新建测试"),
      [
        icon("layers"),
        groupLabel(groupID),
        state.launch && el("span", { class: "chip" }, icon("telegram"), "Telegram"),
      ],
      { back: [t("返回工作台"), "home"] },
    ),
    offlineHint,
    launchWorkbench({
      mode: rule ? "rule" : "new",
      catalog,
      rule: original,
      canSave,
      signal,
    }),
  ];
}

// Legacy draft editor/confirmation kept for ?draft=N bookmarks and Telegram
// deep-links carrying a draft_id.
function rememberDraft(p, step, rule) {
  const url = new URL(location.href);
  const number = p.draft_number || url.searchParams.get("draft");
  if (!number) return;
  url.hash = "";
  url.searchParams.delete("rule");
  url.searchParams.delete("report");
  url.searchParams.set("draft", number);
  history.replaceState({ step, rule: rule?.id, draft: p.draft_id }, "", url);
}

function focusStep(root) {
  const heading = root.querySelector("h2");
  if (root.isConnected && heading) {
    heading.tabIndex = -1;
    heading.focus({ preventScroll: true });
    root.scrollIntoView({ block: "start" });
  }
}

function editor(preview, restored, allBackends, canSave, original) {
  const root = el("div", { class: "flow" });
  const telegramEntry = Boolean(
    state.launch || (restored && state.source === "telegram"),
  );
  function closed() {
    root.replaceChildren(
      panel(
        t("草稿已失效"),
        note(
          telegramEntry
            ? t("草稿已取消。请回到原 Telegram 会话重新发起。")
            : t("草稿已取消或不可访问。"),
          "warn",
        ),
        link(t("返回工作台"), "home"),
      ),
    );
  }
  async function withDraft(work) {
    try {
      return await work();
    } catch (e) {
      if (e.status === 404) {
        closed();
        return;
      }
      throw e;
    }
  }
  async function discard(p, reimport) {
    const result = await withDraft(() =>
      api("/v1/drafts/" + enc(p.draft_id), { method: "DELETE" }),
    );
    if (!result) return;
    if (!root.isConnected) return;
    state.launch = null;
    show(
      telegramEntry
        ? t("草稿已取消，请回到 Telegram 重新发起。")
        : t("草稿已取消。"),
    );
    const path = reimport
      ? original
        ? "rule/" + enc(original.id)
        : "new"
      : "home";
    if (location.hash === "#" + path) reload();
    else route(path);
  }
  function discardActions(p) {
    return [
      btn(t("取消草稿"), () => discard(p, false), "ghost"),
      !telegramEntry && btn(t("重新导入"), () => discard(p, true), "ghost"),
    ];
  }
  function settings(p) {
    rememberDraft(p, "options", original);
    const offered = p.selection?.offered || [],
      chosen = new Set(p.selection?.selected || []);
    const opts = offered.filter((i) => i.enabled),
      light = opts.filter((i) =>
        ["latency.tcp", "connectivity.http", "latency.http"].includes(i.id),
      );
    const selectedBackends = p.selected_backends?.length
      ? p.selected_backends
      : (p.backends || []).map((b) => b.id);
    const checkboxes = el("div", { class: "item-groups" });
    const groupItems = new Map();
    for (const item of opts) {
      const key = itemCategoryKey(item);
      if (!groupItems.has(key)) groupItems.set(key, []);
      groupItems
        .get(key)
        .push(
          check(
            "items",
            itemLabel(item.label) || t("扩展检测"),
            chosen.has(item.id),
            item.id,
          ),
        );
    }
    for (const [key, controls] of groupItems) {
      const list = el("div", { class: "check-list" }, controls);
      const toggle = btn(
        t("全选"),
        () => {
          const boxes = [...list.querySelectorAll("input")];
          const on = !boxes.every((b) => b.checked);
          for (const b of boxes) b.checked = on;
          updateCount();
        },
        "link-button btn-sm",
      );
      checkboxes.append(
        el(
          "fieldset",
          {},
          el(
            "legend",
            {},
            t(categoryName[key] || "其他检测"),
            el("small", {}, controls.length),
            toggle,
          ),
          list,
        ),
      );
    }
    const count = el("output", {
      class: "selection-total",
      "aria-live": "polite",
    });
    const updateCount = () => {
      count.textContent = t(
        "已选 {0} 项",
        checkboxes.querySelectorAll("input:checked:not(:disabled)").length,
      );
    };
    checkboxes.addEventListener("change", updateCount);
    updateCount();
    const choose = (ids) => {
      for (const n of checkboxes.querySelectorAll("input"))
        n.checked = ids.has(n.value);
      updateCount();
    };
    const speedInputs = {
      download: input("download_seconds", "number", p.params?.download_seconds || "", { min: 1 }),
      upload: input("upload_seconds", "number", p.params?.upload_seconds || "", { min: 1 }),
    };
    const speedHints = { download: el("span"), upload: el("span") };
    const per = p.per_node_limit;
    const edit = form(
      async (data) => {
        const items = picked(data, "items"),
          backends = picked(data, "backends");
        if (!items.length || !backends.length)
          throw Error(t("至少选择一个检测项目和一个后端。"));
        const changes = {
          draft_id: p.draft_id,
          revision: p.revision,
          group_id: p.group_id || "",
          filter: {
            include: split(data.get("include")),
            exclude: split(data.get("exclude")),
            include_regex: String(data.get("include_regex") || "").trim(),
            exclude_regex: String(data.get("exclude_regex") || "").trim(),
            protocols: picked(data, "protocols"),
          },
          backends,
          items,
          params: {
            ...(p.params || {}),
            concurrency: Number(data.get("concurrency") || 0),
            latency_samples: Number(data.get("latency_samples") || 3),
            download_seconds: Number(data.get("download_seconds") || 0),
            upload_seconds: Number(data.get("upload_seconds") || 0),
            sort_by: String(data.get("sort_by") || "original"),
          },
        };
        const dl = limitValueFromString(data.get("limit_down")),
          ul = limitValueFromString(data.get("limit_up"));
        if (dl !== undefined || ul !== undefined) {
          if (dl === undefined || ul === undefined)
            throw Error(t("请同时填写两个方向的上限，禁用的方向填 0。"));
          changes.per_node_limit = { download_bytes: dl, upload_bytes: ul };
        }
        const next = await withDraft(() => post("/v1/preview", changes));
        if (next && root.isConnected) confirm(next);
      },
      el(
        "section",
        { class: "form-section" },
        el("h3", {}, t("检测项目"), count),
        el(
          "div",
          { class: "presets" },
          light.length > 0 &&
            btn(
              t("轻量连通性检查"),
              () => choose(new Set(light.map((i) => i.id))),
              "secondary btn-sm",
              "zap",
            ),
          btn(
            t("选择全部可用项"),
            () => choose(new Set(opts.map((i) => i.id))),
            "secondary btn-sm",
          ),
          btn(t("清空"), () => choose(new Set()), "ghost btn-sm"),
        ),
        checkboxes,
      ),
      el(
        "section",
        { class: "form-section" },
        el("h3", {}, t("执行后端")),
        el(
          "div",
          { class: "option-list" },
          allBackends.map((b) =>
            backendOption(b, selectedBackends.includes(b.id), 0),
          ),
        ),
      ),
      el(
        "section",
        { class: "form-section" },
        el("h3", {}, t("节点筛选")),
        el(
          "div",
          { class: "field-grid" },
          field(
            t("名称包含"),
            input("include", "text", p.filter?.include?.join(", ") || "", {
              placeholder: t("关键词，逗号分隔"),
            }),
          ),
          field(
            t("名称排除"),
            input("exclude", "text", p.filter?.exclude?.join(", ") || "", {
              placeholder: t("关键词，逗号分隔"),
            }),
          ),
          field(
            t("包含正则（可选）"),
            input("include_regex", "text", p.filter?.include_regex || "", {
              class: "code",
            }),
          ),
          field(
            t("排除正则（可选）"),
            input("exclude_regex", "text", p.filter?.exclude_regex || "", {
              class: "code",
            }),
          ),
        ),
      ),
      el(
        "details",
        {},
        el("summary", {}, t("测速参数与单节点流量上限")),
        el(
          "div",
          { class: "field-grid" },
          numberField(t("并发节点数"), "concurrency", p.params?.concurrency || "", { min: 1 }),
          field(
            t("报告默认排序"),
            select(
              "sort_by",
              SORT_OPTIONS.map(([v, l]) => [v, t(l)]),
              p.params?.sort_by || "original",
            ),
          ),
          numberField(t("延迟采样次数"), "latency_samples", p.params?.latency_samples || 3, { min: 1 }),
          field(t("下载时长（秒）"), speedInputs.download, speedHints.download),
          field(t("上传时长（秒）"), speedInputs.upload, speedHints.upload),
          numberField(
            t("单节点下载（MiB）"),
            "limit_down",
            per ? per.download_bytes / 1048576 : "",
            { step: "any", placeholder: t("后端默认") },
          ),
          numberField(
            t("单节点上传（MiB）"),
            "limit_up",
            per ? per.upload_bytes / 1048576 : "",
            { step: "any", placeholder: t("后端默认") },
          ),
        ),
      ),
      el(
        "div",
        { class: "form-footer" },
        el("div", { class: "actions", style: "margin:0" }, discardActions(p)),
        el(
          "div",
          { class: "actions" },
          el(
            "button",
            { type: "submit", class: "primary", "data-main": "" },
            t("检查额度与测试范围"),
            icon("chevron"),
          ),
        ),
      ),
    );
    const syncSpeed = () => {
      const ids = [...edit.querySelectorAll('input[name="backends"]:checked')].map((n) => n.value);
      const s = speedFor(p.backend_speed, ids);
      for (const dir of ["download", "upload"]) {
        const box = speedInputs[dir];
        if (!s) {
          box.placeholder = "";
          box.removeAttribute("max");
          speedHints[dir].textContent = "";
          continue;
        }
        const defSec = s[dir].default || 15;
        box.placeholder = String(defSec);
        if (s[dir].max > 0) box.max = String(s[dir].max);
        else box.removeAttribute("max");
        speedHints[dir].textContent =
          s[dir].max > 0
            ? t("默认 {0} 秒，最大 {1} 秒", defSec, s[dir].max)
            : t("默认 {0} 秒，不限最大值", defSec);
      }
    };
    edit.addEventListener("change", (e) => {
      if (e.target?.name === "backends") syncSpeed();
    });
    syncSpeed();
    root.replaceChildren(
      el(
        "div",
        { class: "split" },
        panel(null, sectionHead([t("调整检测条件"), "sliders"]), edit),
        el("aside", {}, summary(p)),
      ),
    );
    focusStep(root);
  }
  function summary(p, { omitAlerts = false } = {}) {
    const labels = new Map(
      (p.selection?.offered || []).map((item) => [
        item.id,
        itemLabel(item.label || item.id),
      ]),
    );
    const capabilities = Object.entries(p.backend_items || {}).map(
      ([id, items]) => [
        allBackends.find((b) => b.id === id)?.name || id,
        ...["available", "unavailable", "unknown"].map(
          (st) =>
            Object.entries(items || {})
              .filter(([, value]) => value === st)
              .map(([item]) => labels.get(item) || item)
              .join("、") || "—",
        ),
      ],
    );
    const mergedWarnings = omitAlerts ? [] : summarizeWarnings(p.warnings);
    const mergedRestrictions = omitAlerts ? [] : summarizeRestrictions(p.restrictions);
    const failureMsgs = omitAlerts ? [] : uniqueFailureMessages(p);
    return panel(
      null,
      sectionHead([t("节点预览"), "layers"]),
      el(
        "div",
        { class: "stats inset-stats", style: "grid-template-columns:repeat(3,1fr);gap:8px" },
        stat(t("已识别"), p.recognized ?? "—", null),
        stat(t("有效"), p.valid ?? "—", null),
        stat(t("筛选后"), p.filtered ?? "—", null, { tone: p.filtered ? "ok" : "bad" }),
      ),
      failureMsgs.map((x) => note(x, "bad")),
      mergedWarnings.map((x) => note(x, "warn")),
      mergedRestrictions.map((x) => note(t("执行能力限制") + " · " + x, "warn")),
      !omitAlerts &&
        (p.unavailable || []).length > 0 &&
        note(
          t("当前后端无法执行：") +
            p.unavailable.map((id) => labels.get(id) || t("扩展检测")).join("、"),
          "warn",
        ),
      p.nodes?.length > 0 &&
        el(
          "details",
          {},
          el("summary", {}, t("节点清单") + " · " + p.nodes.length),
          el(
            "ul",
            { class: "node-list" },
            p.nodes.map((n) =>
              el(
                "li",
                {},
                el("span", {}, n.name),
                el("span", { class: "chip" }, n.protocol),
              ),
            ),
          ),
        ),
      capabilities.length > 0 &&
        el(
          "details",
          {},
          el("summary", {}, t("各后端检测能力")),
          table([t("后端"), t("可执行"), t("不可执行"), t("能力未知")], capabilities),
        ),
      (p.invalid?.length || 0) > 0 &&
        el(
          "details",
          {},
          el("summary", {}, t("无效条目") + " · " + p.invalid.length),
          el(
            "ul",
            { class: "node-list" },
            p.invalid.map((x) => el("li", {}, formatImportFailure(x))),
          ),
        ),
    );
  }
  function confirm(p) {
    rememberDraft(p, "confirm", original);
    const est = p.estimate || {},
      remain = p.usage?.remaining || {};
    const chosen = new Set(p.selection?.selected || []),
      selected = (p.selection?.offered || []).filter((i) => chosen.has(i.id));
    const backends = (p.selected_backends || []).map(
      (id) => (p.backends || []).find((b) => b.id === id)?.name || id,
    );
    const name = input("name", "text", original?.name || "", {
      required: true,
      placeholder: t("例如：常用连通性"),
    });
    function ruleData() {
      const title = name.value.trim();
      if (!title) throw Error(t("请填写规则名称。"));
      return {
        name: title,
        group_id: p.group_id || "",
        items: [...chosen],
        filter: p.filter || {},
        backends: p.selected_backends || [],
        params: p.params || {},
        ...(p.per_node_limit ? { per_node_limit: p.per_node_limit } : {}),
      };
    }
    const saveRule = form(
      async () => {
        await post("/v1/rules", ruleData());
        show(t("规则已保存。"));
        if (!original) name.value = "";
      },
      field(t("规则名称"), name),
      el(
        "div",
        { class: "actions" },
        original &&
          (original.group_id || original.owner_id === state.account.id) &&
          btn(t("更新此规则"), async () => {
            await put("/v1/rules/" + enc(original.id), ruleData());
            show(t("规则已更新。"));
          }),
        submit(original ? t("另存为新规则") : t("保存规则"), "secondary", "save"),
      ),
    );
    const globalZeroRetention = state.system?.retention_days === 0;
    const ephemeralBox = check(
      "ephemeral",
      t("本次测试零存留（完成后仅内存中保留 15 分钟供查看导出，不写入任务历史）"),
      globalZeroRetention,
      "1",
      globalZeroRetention,
    );
    const ephemeralInput = ephemeralBox.querySelector("input");
    const retentionBox = el(
      "div",
      { class: "retention-confirm-box" },
      el(
        "div",
        { class: "retention-confirm-head" },
        icon("shield", "icon"),
        el("strong", {}, t("记录留存策略")),
        el(
          "span",
          { class: "chip" + (globalZeroRetention ? " warn" : "") },
          retentionLabel(state.system?.retention_days),
        ),
      ),
      globalZeroRetention
        ? el(
            "p",
            { class: "muted" },
            t("当前实例已开启全局零存留，测试完成后不会写入历史记录。"),
          )
        : ephemeralBox,
    );
    const start = el(
      "button",
      { type: "button", class: "primary btn-lg", "data-main": "" },
      icon("play"),
      t("确认并开始测试"),
    );
    const blocked =
      !(p.filtered > 0 && chosen.size > 0 && backends.length > 0) ||
      !!p.restrictions?.length ||
      !!p.unavailable?.length;
    start.disabled = blocked;
    start.addEventListener("click", async () => {
      if (start.disabled) return;
      start.disabled = true;
      start.setAttribute("aria-busy", "true");
      try {
        const body = { draft_id: p.draft_id, revision: p.revision };
        if (ephemeralInput?.checked && !globalZeroRetention) {
          body.ephemeral = true;
        }
        const result = await withDraft(() => post("/v1/tasks", body));
        if (!result) return;
        state.launch = null;
        openBookmark("report", result.report_number);
      } catch (e) {
        if (e.status === 409) {
          const fresh = await withDraft(() =>
            api("/v1/drafts/" + enc(p.draft_id)),
          ).catch(() => null);
          if (fresh) settings(fresh);
        }
        show(e.message || t("操作失败，请稍后重试。"), true);
      } finally {
        if (start.isConnected) {
          start.removeAttribute("aria-busy");
          start.disabled = blocked;
        }
      }
    });
    const labelMap = new Map(
      (p.selection?.offered || []).map((item) => [
        item.id,
        itemLabel(item.label || item.id),
      ]),
    );
    const mergedRestrictions = summarizeRestrictions(p.restrictions);
    const mergedWarnings = summarizeWarnings(p.warnings);
    const failureMsgs = uniqueFailureMessages(p);
    const confirmAlerts = [
      ...failureMsgs.map((x) => note(x, "bad")),
      ...(p.filtered === 0 && !failureMsgs.length
        ? [note(t("当前筛选后没有可用节点，请返回调整筛选或重新导入。"), "bad")]
        : []),
      ...(chosen.size === 0
        ? [note(t("未选择任何检测项目，请返回修改条件。"), "warn")]
        : []),
      ...(backends.length === 0
        ? [note(t("未选择任何执行后端，请返回修改条件。"), "warn")]
        : []),
      ...mergedRestrictions.map((x) => note(t("执行能力限制") + " · " + x, "warn")),
      ...((p.unavailable || []).length > 0
        ? [
            note(
              t("当前后端无法执行：") +
                p.unavailable
                  .map((id) => labelMap.get(id) || t("扩展检测"))
                  .join("、"),
              "warn",
            ),
          ]
        : []),
      ...mergedWarnings.map((x) => note(x, "warn")),
    ];
    const quota = (v) => (v === -1 ? t("不限") : (v ?? t("未知")));
    const backendQuota = p.usage?.backends || [];
    const backendRemaining =
      backendQuota.length > 0 &&
      el(
        "div",
        { class: "backend-remaining" },
        el("h3", { class: "sub-heading" }, t("各后端剩余额度")),
        table(
          [t("执行后端"), t("任务数"), t("下载流量"), t("上传流量")],
          backendQuota.map((b) => [
            b.name || b.id,
            quota(b.remaining?.tasks),
            bytes(b.remaining?.download_bytes),
            bytes(b.remaining?.upload_bytes),
          ]),
          { nowrap: [0] },
        ),
      );
    root.replaceChildren(
      el(
        "div",
        { class: "split" },
        panel(
          null,
          sectionHead([t("提交前确认"), "ok"]),
          confirmAlerts.length > 0 &&
            el("div", { class: "confirm-alerts" }, ...confirmAlerts),
          el(
            "div",
            { class: "confirm-hero" },
            el(
              "strong",
              {},
              t("{0} 个节点 · {1} 项检测", p.filtered || 0, chosen.size),
            ),
            el(
              "span",
              { class: "muted" },
              p.group_id
                ? t("使用群「{0}」额度", groupLabel(p.group_id))
                : t("使用我的额度"),
            ),
          ),
          el(
            "dl",
            { class: "kv" },
            el("dt", {}, t("执行后端")),
            el(
              "dd",
              { class: "chips" },
              backends.map((b) =>
                el("span", { class: "chip" }, icon("server"), b),
              ),
            ),
            el("dt", {}, t("检测项目")),
            el(
              "dd",
              { class: "chips" },
              selected.map((i) =>
                el("span", { class: "chip" }, itemLabel(i.label || i.id)),
              ),
            ),
          ),
          el(
            "div",
            { class: "stats inset-stats" },
            stat(t("任务数"), est.tasks ?? "—", t("剩余") + " " + quota(remain.tasks), {
              icon: "rules",
            }),
            stat(
              t("下载上限"),
              bytes(est.download_bytes),
              t("剩余") + " " + bytes(remain.download_bytes),
              { icon: "download" },
            ),
            stat(
              t("上传上限"),
              bytes(est.upload_bytes),
              t("剩余") + " " + bytes(remain.upload_bytes),
              { icon: "upload" },
            ),
          ),
          backendRemaining,
          retentionBox,
          el(
            "div",
            { class: "form-footer" },
            el(
              "div",
              { class: "actions", style: "margin:0" },
              btn(t("修改条件"), () => settings(p), "secondary", "back"),
              discardActions(p),
            ),
            el("div", { class: "actions" }, start),
          ),
        ),
        el(
          "aside",
          {},
          summary(p, { omitAlerts: true }),
          canSave &&
            panel(
              null,
              el(
                "details",
                { style: "border:0;padding:0" },
                el("summary", {}, t("将检测条件保存为规则")),
                saveRule,
              ),
            ),
        ),
      ),
    );
    focusStep(root);
  }
  if (restored) confirm(preview);
  else settings(preview);
  return root;
}
