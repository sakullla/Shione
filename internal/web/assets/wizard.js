import {
  api,
  post,
  put,
  el,
  field,
  form,
  input,
  check,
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

function backendOption(b, checked, maxConc, name = "backends") {
  const kind =
    b.kind === "local" ? t("本机") : b.kind === "agent" ? t("反向") : t("远端");
  const status =
    b.state === "offline"
      ? t("离线")
      : b.state === "online"
        ? t("在线")
        : t("服务受限");
  const statusTone = tone(b.state);
  return el(
    "label",
    { class: "option-card" },
    el("input", {
      type: "checkbox",
      name,
      value: b.id,
      checked,
      disabled: b.state === "offline",
    }),
    icon("server", "icon option-icon"),
    el(
      "span",
      { class: "option-main" },
      el("strong", {}, b.name || b.id),
      el(
        "small",
        {},
        [kind, maxConc > 0 && t("并发上限 {0}", maxConc)].filter(Boolean).join(" · "),
      ),
    ),
    el(
      "span",
      { class: "badge" + (statusTone ? " " + statusTone : "") },
      status,
    ),
  );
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
  try {
    new RegExp(s);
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

// launchWorkbench renders the unified single-page direct-launch test console.
// Used on both #home (compact mode) and #new / #rule/{id} (full workbench).
export function launchWorkbench({
  mode = "new",
  catalog,
  rule = null,
  canSave = true,
  signal,
} = {}) {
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

  // Determine initial configuration: explicit rule > user default rule > user last prefs > defaults
  const defaultRuleID = getEffectiveDefaultID();
  const initialRule =
    rule ||
    (defaultRuleID ? savedRules.find((r) => r.id === defaultRuleID) : null);

  let activePresetKey = ""; // "preset:<id>" or "rule:<id>" or "custom"
  let activeRule = initialRule || null;

  const onlineIDs = new Set(onlineBackends.map((b) => b.id));
  const pickOnline = (ids) => {
    const valid = (ids || []).filter((id) => onlineIDs.has(id));
    return valid.length ? valid : catalog.default_backends?.length ? [...catalog.default_backends] : onlineBackends.slice(0, 1).map((b) => b.id);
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

  if (initialRule) {
    activePresetKey = "rule:" + initialRule.id;
  } else {
    const curSet = new Set(cfg.items);
    const matchedPreset = effectiveQuickPresets(cfg.backends).find(
      (p) =>
        p.items?.length === curSet.size &&
        p.items.every((id) => curSet.has(id)),
    );
    activePresetKey = matchedPreset ? "preset:" + matchedPreset.id : "custom";
  }

  let useFileMode = false;
  let addressKindManual = false;
  // #new opens the full set of options; the compact home card and saved-rule
  // runs start collapsed.
  let advancedOpen = mode === "new";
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
    const configDirty = configSnapshot() !== initialConfigSnapshot;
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
  // Called when the source changes; refreshes the summary and stale state if a
  // preview drawer is open (the configuration paths refresh themselves).
  const sourceChanged = () => {
    inputVersion++;
    syncDirtyState();
    if (previewData) {
      renderSummary();
      syncPreviewStale();
    }
  };

  const root = el("section", { class: "launch-card" });
  const presetStrip = el("div", {
    class: "preset-strip",
    role: "group",
    "aria-label": t("快捷测试方案"),
  });
  const diagHost = el("div", { class: "flow" });
  const previewHost = el("div", { class: "flow" });
  const summaryChips = el("div", { class: "launch-summary-chips" });

  // Input controls
  const sourceId = "launch-source-" + Math.random().toString(36).slice(2, 8);
  const source = el("textarea", {
    id: sourceId,
    name: "source",
    rows: mode === "home" ? 3 : 5,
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

  // Zero-retention inline switch
  const globalZeroRetention =
    catalog.retention_days === 0 || state.system?.retention_days === 0;
  const ephemeralBox = check(
    "ephemeral",
    t("本次零存留（不写入历史）"),
    globalZeroRetention,
    "1",
    globalZeroRetention,
  );
  const ephemeralInput = ephemeralBox.querySelector("input");

  // Advanced customization controls (held in DOM so user edits stay live)
  const itemsWrap = el("div", { class: "item-groups", tabindex: "-1" });
  const itemCountOut = el("output", { class: "selection-total", "aria-live": "polite" });
  const backendsWrap = el("div", { class: "option-list", tabindex: "-1" });
  const includeInput = input("include", "text", "", {
    placeholder: t("关键词，逗号分隔"),
  });
  const excludeInput = input("exclude", "text", "", {
    placeholder: t("关键词，逗号分隔"),
  });
  const includeRegexInput = input("include_regex", "text", "", {
    class: "code",
    placeholder: t("例如：^(香港|日本).*IPLC"),
    spellcheck: "false",
  });
  const excludeRegexInput = input("exclude_regex", "text", "", {
    class: "code",
    placeholder: t("例如：过期|剩余流量|官网"),
    spellcheck: "false",
  });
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

  // Build item checkboxes grouped by category (dynamically recomputed for selected backends)
  const itemCheckboxes = new Map();
  const categoryOrder = [
    "connectivity",
    "bandwidth",
    "topology",
    "service",
    "custom_service",
    "script",
    "other",
  ];
  function renderItemsSection() {
    itemCheckboxes.clear();
    const enabled = enabledItemsFor(cfg.backends);
    const enabledSet = new Set(enabled.map((i) => i.id));
    cfg.items = cfg.items.filter((id) => enabledSet.has(id));
    const groupItems = new Map();
    for (const item of enabled) {
      const key = itemCategoryKey(item);
      if (!groupItems.has(key)) groupItems.set(key, []);
      const row = check(
        "items",
        itemLabel(item.label) || item.id,
        cfg.items.includes(item.id),
        item.id,
      );
      itemCheckboxes.set(item.id, row.querySelector("input"));
      groupItems.get(key).push(row);
    }
    const nodes = [];
    for (const key of categoryOrder) {
      const controls = groupItems.get(key);
      if (!controls?.length) continue;
      const list = el("div", { class: "check-list" }, controls);
      const toggle = btn(
        t("全选"),
        () => {
          const boxes = [...list.querySelectorAll("input")];
          const on = !boxes.every((b) => b.checked);
          for (const b of boxes) b.checked = on;
          activePresetKey = "custom";
          syncConfigFromControls();
        },
        "link-button btn-sm",
      );
      nodes.push(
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
    const unavailableItems = offered.filter((i) => !enabledSet.has(i.id));
    if (unavailableItems.length) {
      nodes.push(
        el(
          "details",
          {},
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
  }
  renderItemsSection();

  // Build backend checkboxes
  const backendCheckboxes = new Map();
  if (allBackends.length) {
    for (const b of allBackends) {
      const opt = backendOption(
        b,
        cfg.backends.includes(b.id),
        catalog.max_concurrency?.[b.id] || 0,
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

  function pushConfigToControls() {
    renderItemsSection();
    for (const [id, cb] of itemCheckboxes) cb.checked = cfg.items.includes(id);
    for (const [id, cb] of backendCheckboxes) {
      if (!cb.disabled) cb.checked = cfg.backends.includes(id);
    }
    if (cfg.items.length) fieldError(itemsWrap, "");
    if (cfg.backends.length) fieldError(backendsWrap, "");
    includeInput.value = (cfg.filter.include || []).join(", ");
    excludeInput.value = (cfg.filter.exclude || []).join(", ");
    includeRegexInput.value = cfg.filter.include_regex || "";
    excludeRegexInput.value = cfg.filter.exclude_regex || "";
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
    rawLimitDown = limitDownInput.value.trim();
    rawLimitUp = limitUpInput.value.trim();
    sortSelect.value = cfg.params.sort_by || "original";
    renderSummary();
    renderPresets();
    syncSpeedAndConcurrencyHints();
    syncDirtyState();
    syncPreviewStale();
  }

  function syncConfigFromControls({ refreshPresets = false } = {}) {
    cfg.items = [...itemCheckboxes.entries()]
      .filter(([, cb]) => cb.checked)
      .map(([id]) => id);
    cfg.backends = [...backendCheckboxes.entries()]
      .filter(([, cb]) => cb.checked && !cb.disabled)
      .map(([id]) => id);
    if (cfg.items.length) fieldError(itemsWrap, "");
    if (cfg.backends.length) fieldError(backendsWrap, "");
    cfg.filter = {
      include: split(includeInput.value),
      exclude: split(excludeInput.value),
      include_regex: includeRegexInput.value.trim(),
      exclude_regex: excludeRegexInput.value.trim(),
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
    syncConfigFromControls({ refreshPresets: true });
  });
  backendsWrap.addEventListener("change", () => {
    const nextBackends = [...backendCheckboxes.entries()]
      .filter(([, cb]) => cb.checked && !cb.disabled)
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
    syncRuleMeta();
    pushConfigToControls();
  }

  function applySavedRule(r) {
    activePresetKey = "rule:" + r.id;
    activeRule = r;
    if (r.backends?.length) cfg.backends = pickOnline(r.backends);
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
    syncRuleMeta();
    pushConfigToControls();
  }

  let lastPresetRenderKey = "";
  function renderPresets() {
    const effDefaultID = getEffectiveDefaultID();
    const quick = effectiveQuickPresets(cfg.backends);
    const renderKey = JSON.stringify([
      activePresetKey,
      effDefaultID,
      quick.map((p) => [p.id, (p.items || []).length]),
      savedRules.map((r) => [r.id, r.name, r.description || "", Boolean(r.is_default)]),
    ]);
    if (renderKey === lastPresetRenderKey) return;
    lastPresetRenderKey = renderKey;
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
            title: t(p.description || ""),
            onclick: () => applyQuickPreset(p),
          },
          icon(p.id === "fast" ? "zap" : p.id === "unlock" ? "spark" : p.id === "speed" ? "activity" : "layers"),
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
  }

  function renderSummary() {
    itemCountOut.textContent = t("已选 {0} 项", cfg.items.length);
    const filterCount =
      (cfg.filter.include?.length || 0) +
      (cfg.filter.exclude?.length || 0) +
      (cfg.filter.include_regex ? 1 : 0) +
      (cfg.filter.exclude_regex ? 1 : 0) +
      (cfg.filter.protocols?.length || 0);
    const backendNames = cfg.backends
      .map((id) => allBackends.find((b) => b.id === id)?.name || id)
      .slice(0, 2)
      .join("、");
    const backendChipText =
      cfg.backends.length === 0
        ? t("未选后端")
        : cfg.backends.length <= 2
          ? backendNames
          : t("{0} 等 {1} 个后端", backendNames, cfg.backends.length);
    summaryChips.replaceChildren(
      ...[
        el(
          "span",
          { class: "chip" + (cfg.backends.length ? "" : " bad") },
          icon("server"),
          backendChipText,
        ),
        el(
          "span",
          { class: "chip" + (cfg.items.length ? "" : " warn") },
          icon("check"),
          t("{0} 项检测", cfg.items.length),
        ),
        filterCount > 0 &&
          el(
            "span",
            { class: "chip info" },
            icon("filter"),
            t("已设 {0} 项筛选", filterCount),
          ),
        cfg.params.concurrency > 0 &&
          el("span", { class: "chip" }, t("并发 {0}", cfg.params.concurrency)),
        cfg.params.timeout_seconds > 0 &&
          el("span", { class: "chip" }, t("总超时 {0}s", cfg.params.timeout_seconds)),
        cfg.params.single_timeout_seconds > 0 &&
          el("span", { class: "chip" }, t("单项 {0}s", cfg.params.single_timeout_seconds)),
        cfg.params.download_seconds > 0 &&
          el("span", { class: "chip" }, icon("download"), t("下载 {0}s", cfg.params.download_seconds)),
        cfg.params.upload_seconds > 0 &&
          el("span", { class: "chip" }, icon("upload"), t("上传 {0}s", cfg.params.upload_seconds)),
        cfg.per_node_limit &&
          el(
            "span",
            { class: "chip" },
            t(
              "限额 {0}/{1}",
              bytes(cfg.per_node_limit.download_bytes),
              bytes(cfg.per_node_limit.upload_bytes),
            ),
          ),
        el(
          "span",
          { class: "chip", title: t("报告默认排序") },
          icon("list"),
          sortLabel(cfg.params.sort_by),
        ),
        previewData &&
          previewKey === configKey() &&
          el(
            "span",
            { class: "chip " + (previewData.filtered ? "ok" : "bad") },
            icon("eye"),
            t("{0} 个命中节点", previewData.filtered || 0),
          ),
      ].filter(Boolean),
    );
  }

  // Save current config as a reusable rule / preset
  const headerRuleChip = el("span", { class: "chip info", hidden: true });
  const ruleNameInput = input("rule_name", "text", activeRule?.name || "", {
    placeholder: t("例如：晚高峰解锁检测"),
  });
  const ruleDescInput = input("rule_desc", "text", activeRule?.description || "", {
    placeholder: t("可选：方案用途说明"),
  });
  const ruleDefaultBox = check(
    "is_default",
    t("设为默认测试方案"),
    Boolean(activeRule && activeRule.id === getEffectiveDefaultID()),
  );
  const ruleDefaultInput = ruleDefaultBox.querySelector("input");
  const saveRuleHeadActionHost = el("div", { class: "actions" });
  const saveRuleFooterActions = el("div", { class: "actions" });

  function validateRuleForm() {
    syncConfigFromControls();
    clearFieldErrors(saveRuleBox || root);
    const bad = [];
    const title = ruleNameInput.value.trim();
    if (!title) bad.push(fieldError(ruleNameInput, t("请填写规则名称。")));
    for (const [box, label] of [
      [includeRegexInput, t("包含")],
      [excludeRegexInput, t("排除")],
    ]) {
      const msg = regexError(box.value, label);
      if (msg) bad.push(fieldError(box, msg));
    }
    rawLimitDown = limitDownInput.value.trim();
    rawLimitUp = limitUpInput.value.trim();
    const dl = limitValueFromString(rawLimitDown);
    const ul = limitValueFromString(rawLimitUp);
    if ((dl !== undefined) !== (ul !== undefined)) {
      const missing = dl === undefined ? limitDownInput : limitUpInput;
      bad.push(fieldError(missing, t("请同时填写两个方向的上限，禁用的方向填 0。")));
    }
    if (bad.length) {
      bad[0].focus({ preventScroll: true });
      bad[0].scrollIntoView({ block: "center" });
      return null;
    }
    return {
      name: title,
      description: ruleDescInput.value.trim(),
      is_default: Boolean(ruleDefaultInput.checked),
      sort_by: cfg.params.sort_by || "original",
      group_id: groupID,
      items: cfg.items,
      filter: cfg.filter,
      backends: cfg.backends,
      params: cfg.params,
      ...(cfg.per_node_limit ? { per_node_limit: cfg.per_node_limit } : {}),
    };
  }

  async function saveNewRule() {
    const payload = validateRuleForm();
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
    if (saveRuleBox) delete saveRuleBox.dataset.dirty;
    syncRuleMeta();
    renderPresets();
    show(t("规则已保存。"));
  }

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

  async function updateCurrentRule() {
    if (!activeRule) return;
    const payload = validateRuleForm();
    if (!payload) return;
    const wasEffectiveDefault = activeRule.id === getEffectiveDefaultID();
    const updated = await put("/v1/rules/" + enc(activeRule.id), payload);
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
    if (saveRuleBox) delete saveRuleBox.dataset.dirty;
    syncRuleMeta();
    renderPresets();
    show(t("规则已更新。"));
  }

  function syncRuleMeta({ syncInputs = true } = {}) {
    const cur = activeRule;
    const effDefaultID = getEffectiveDefaultID();
    headerRuleChip.hidden = !cur;
    headerRuleChip.textContent = cur ? cur.name : "";
    if (syncInputs) {
      ruleNameInput.value = cur?.name || "";
      ruleDescInput.value = cur?.description || "";
      ruleDefaultInput.checked = Boolean(cur && cur.id === effDefaultID);
      fieldError(ruleNameInput, "");
    }
    if (!canSave) return;
    const isAlreadyDef = Boolean(cur && cur.id === effDefaultID);
    saveRuleHeadActionHost.replaceChildren(
      ...[
        cur &&
          !isAlreadyDef &&
          btn(
            t("设当前方案为默认"),
            async () => {
              if (!activeRule) return;
              const target = activeRule;
              if (canEditRule(target)) {
                const updated = await put(
                  "/v1/rules/" + enc(target.id),
                  ruleFlagPayload(target, true),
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
                await clearEditableDefaultFlags(target.id);
              }
              const nextPrefs = {
                ...prefs,
                default_rule_id: target.id,
                last_backends: cfg.backends,
                last_items: cfg.items,
                last_filter: cfg.filter,
                last_params: cfg.params,
              };
              await put("/v1/preferences", nextPrefs);
              currentDefaultRuleID = target.id;
              prefs.default_rule_id = target.id;
              ruleDefaultInput.checked = true;
              syncRuleMeta({ syncInputs: false });
              renderPresets();
              show(t("已将「{0}」设为默认方案。", target.name));
            },
            "ghost btn-sm",
            "star",
          ),
      ].filter(Boolean),
    );
    const canUpdate = canEditRule(cur);
    saveRuleFooterActions.replaceChildren(
      ...[
        canUpdate &&
          btn(t("更新此规则"), updateCurrentRule, "secondary btn-sm", "save"),
        submit(cur ? t("另存为新规则") : t("保存规则"), "secondary btn-sm", "plus"),
      ].filter(Boolean),
    );
  }

  const saveRuleBox =
    canSave &&
    form(
      async () => {
        await saveNewRule();
      },
      el(
        "div",
        { class: "launch-section-head" },
        el("h3", {}, icon("save"), t("保存为快捷方案")),
        saveRuleHeadActionHost,
      ),
      el(
        "div",
        { class: "field-grid" },
        field(t("规则名称"), ruleNameInput),
        field(t("方案说明（可选）"), ruleDescInput),
      ),
      ruleDefaultBox,
      saveRuleFooterActions,
    );
  if (saveRuleBox) {
    saveRuleBox.classList.add("launch-section-card");
    saveRuleBox.noValidate = true;
  }
  syncRuleMeta();

  // Build collapsible advanced panel
  const advancedPanel = el(
    "div",
    { class: "launch-advanced", hidden: !advancedOpen },
    el(
      "div",
      { class: "launch-section-card" },
      el(
        "div",
        { class: "launch-section-head" },
        el("h3", {}, icon("check"), t("检测项目")),
        el(
          "div",
          { class: "actions" },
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
      ),
      itemsWrap,
    ),
    el(
      "div",
      { class: "launch-section-card" },
      el(
        "div",
        { class: "launch-section-head" },
        el("h3", {}, icon("server"), t("执行后端")),
        el(
          "span",
          { class: "muted" },
          t("在线 {0} / 共 {1}", onlineBackends.length, allBackends.length),
        ),
      ),
      backendsWrap,
    ),
    el(
      "div",
      { class: "launch-section-card" },
      el(
        "div",
        { class: "launch-section-head" },
        el("h3", {}, icon("filter"), t("节点筛选（关键词 / 正则 / 协议）")),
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
        field(t("名称包含"), includeInput),
        field(t("名称排除"), excludeInput),
        field(t("包含正则（可选）"), includeRegexInput),
        field(t("排除正则（可选）"), excludeRegexInput),
      ),
      el("div", { class: "flow" }, el("small", { class: "muted" }, t("按协议筛选（不选则全部参与）")), protoWrap),
    ),
    el(
      "div",
      { class: "launch-section-card" },
      el(
        "div",
        { class: "launch-section-head" },
        el("h3", {}, icon("sliders"), t("执行参数与报告排序")),
      ),
      el(
        "div",
        { class: "field-grid" },
        field(t("并发节点数"), concurrencyInput, concurrencyHint),
        field(t("报告默认排序"), sortSelect),
        field(t("延迟采样次数"), latencySamplesInput),
        field(t("总超时（秒）"), timeoutInput, t("5–300 秒，留空默认")),
        field(t("单项超时（秒）"), singleTimeoutInput, t("1–60 秒，留空默认")),
        (() => {
          const dlId = "launch-dl-sec-" + Math.random().toString(36).slice(2, 8);
          downloadInput.id = dlId;
          return el(
            "div",
            { class: "limit-field" },
            el("div", { class: "limit-field-head" }, el("label", { for: dlId }, t("下载时长（秒）"))),
            downloadInput,
            downloadPresets.node,
            el("small", { class: "hint" }, downloadHint),
          );
        })(),
        (() => {
          const ulId = "launch-ul-sec-" + Math.random().toString(36).slice(2, 8);
          uploadInput.id = ulId;
          return el(
            "div",
            { class: "limit-field" },
            el("div", { class: "limit-field-head" }, el("label", { for: ulId }, t("上传时长（秒）"))),
            uploadInput,
            uploadPresets.node,
            el("small", { class: "hint" }, uploadHint),
          );
        })(),
        field(t("单节点下载（MiB）"), limitDownInput),
        field(t("单节点上传（MiB）"), limitUpInput),
      ),
    ),
    saveRuleBox,
  );

  const toggleAdvancedBtn = el(
    "button",
    {
      type: "button",
      class: "ghost btn-sm",
      "aria-expanded": String(advancedOpen),
      onclick: () => setAdvanced(!advancedOpen),
    },
    icon("sliders"),
    advancedOpen ? t("收起自定义条件") : t("自定义条件"),
  );
  function setAdvanced(open) {
    advancedOpen = open;
    advancedPanel.hidden = !open;
    toggleAdvancedBtn.setAttribute("aria-expanded", String(open));
    toggleAdvancedBtn.replaceChildren(
      icon("sliders"),
      open ? t("收起自定义条件") : t("自定义条件"),
    );
  }

  // checkFields runs the client-side checks before preview/start: number
  // ranges, an empty source, regex syntax and the per-node limit pair. Errors
  // are shown next to their fields (no toast) and the first one is focused,
  // opening the advanced options if it lives there. Returns true when valid.
  function checkFields() {
    syncConfigFromControls();
    clearFieldErrors(root);
    const bad = [];
    const firstNumber = validateNumbers(root, { focus: false });
    if (firstNumber) bad.push(firstNumber);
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
      bad.push(fieldError(itemsWrap, t("请至少选择一个检测项目。")));
    }
    if (!cfg.backends.length) {
      bad.push(
        fieldError(
          backendsWrap,
          onlineBackends.length
            ? t("请至少选择一个在线执行后端。")
            : t("暂无在线的执行位置，可切换资源空间或稍后再试。"),
        ),
      );
    }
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
    if (!bad.length) return true;
    const first = bad.reduce((a, b) =>
      a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_PRECEDING ? b : a,
    );
    if (!advancedOpen && advancedPanel.contains(first)) setAdvanced(true);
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
              cfg.backends = onlineBackends.map((b) => b.id);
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

    if (!advancedOpen) {
      fixes.push(
        btn(t("展开调整条件"), () => setAdvanced(true), "ghost btn-sm", "sliders"),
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
            // The diagnostics card (role=alert) explains the refusal; no toast.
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
    const p = await post("/v1/preview", payload);
    if (!root.isConnected || signal?.aborted) return;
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
    // Omit rule_id if the user cleared the rule's filter or per-node limit so
    // the server does not silently reapply rule.Filter / rule.PerNodeLimit.
    if (!isFilterEmpty(activeRule.filter) && isFilterEmpty(cfg.filter)) return false;
    if (activeRule.per_node_limit && !cfg.per_node_limit) return false;
    return true;
  }

  async function runDirectLaunch() {
    if (startBtn.disabled) return;
    diagHost.replaceChildren();
    if (!checkFields()) return;
    startBtn.disabled = true;
    startBtn.setAttribute("aria-busy", "true");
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
      // Server refusals land in the diagnostics card (role=alert); no toast.
      if (e.name !== "AbortError") renderDiagnostics(e);
    } finally {
      if (startBtn.isConnected) {
        startBtn.removeAttribute("aria-busy");
        startBtn.disabled = !onlineBackends.length;
      }
    }
  }
  startBtn.addEventListener("click", runDirectLaunch);

  const previewBtn = el(
    "button",
    { type: "button", class: "secondary", disabled: !onlineBackends.length },
    icon("eye"),
    t("预览节点与额度"),
  );
  previewBtn.addEventListener("click", async () => {
    if (previewBtn.disabled) return;
    diagHost.replaceChildren();
    if (!checkFields()) return;
    previewBtn.disabled = true;
    previewBtn.setAttribute("aria-busy", "true");
    try {
      await runPreview();
    } catch (e) {
      if (e.name !== "AbortError") renderDiagnostics(e);
    } finally {
      if (previewBtn.isConnected) {
        previewBtn.removeAttribute("aria-busy");
        previewBtn.disabled = !onlineBackends.length;
      }
    }
  });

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

  // #new already says "新建测试" in the page heading, so its card has no
  // title of its own.
  const cardTitle = rule
    ? t("按方案测试 · {0}", rule.name)
    : mode === "home"
      ? t("极速直测")
      : "";
  // Keyboard shortcut hint; hidden on touch screens and in the Mini App.
  const kbdHint = el(
    "span",
    { class: "launch-kbd", title: t("在输入框中按 Ctrl/⌘ + Enter 直接开始测试") },
    el("kbd", {}, "Ctrl/⌘"),
    "+",
    el("kbd", {}, "Enter"),
  );
  // The action bar closes the card and sticks to the bottom of the viewport
  // (above the mobile bottom navigation) while the card scrolls.
  const actionBar = el(
    "div",
    { class: "launch-action-bar" },
    el(
      "div",
      { class: "launch-action-left" },
      summaryChips,
      globalZeroRetention
        ? el("span", { class: "chip warn" }, icon("shield"), t("全局零存留"))
        : ephemeralBox,
    ),
    el(
      "div",
      { class: "launch-action-right" },
      kbdHint,
      previewBtn,
      startBtn,
    ),
  );
  // No backend online: start/preview are disabled; say why and, for
  // administrators in their personal space, link to backend management.
  const offlineNote = () => {
    const n = note(t("暂无在线的执行位置，可切换资源空间或稍后再试。"), "warn");
    n.classList.add("backend-offline-hint");
    n.setAttribute("role", "status");
    if (state.account?.role === "admin" && !state.group)
      n.append(link(t("管理后端"), "admin/backends", "chip-link"));
    return n;
  };

  root.append(
    ...[
      dirtyForm,
      el(
        "div",
        { class: "launch-head" + (cardTitle ? "" : " untitled") },
        el(
          "div",
          { class: "launch-head-title" },
          cardTitle && icon("zap", "icon section-icon"),
          cardTitle && el("h2", {}, cardTitle),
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
      el(
        "div",
        { class: "launch-summary-bar" },
        el(
          "span",
          { class: "muted" },
          t("检测项目、执行后端、节点筛选与执行参数"),
        ),
        toggleAdvancedBtn,
      ),
      diagHost,
      previewHost,
      advancedPanel,
      actionBar,
    ].filter(Boolean),
  );
  watchActionBar(actionBar, root);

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
