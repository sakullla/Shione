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
  t,
  lang,
} from "./ui.js";
import { itemLabel } from "./i18n.js";

const picked = (form, key) => form.getAll(key).map(String);
function limitValue(form, key) {
  const value = String(form.get(key) || "").trim();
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
function numberField(label, key, value, extra = {}) {
  return field(label, input(key, "number", value ?? "", { min: 0, ...extra }));
}
const categoryName = {
  connectivity: "连通性",
  bandwidth: "带宽测速",
  topology: "网络拓扑",
  service: "服务可用性",
  script: "扩展脚本",
};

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
      (p.invalid || [])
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
  for (const x of p.failures || []) {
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

function steps(current) {
  return el(
    "ol",
    { class: "wizard-steps", "aria-label": t("新建测试步骤") },
    [t("导入节点"), t("选择检测"), t("确认测试")].map((label, index) =>
      el(
        "li",
        {
          "aria-current": index === current ? "step" : null,
          class: index < current ? "done" : "",
        },
        el(
          "span",
          { "aria-hidden": "true" },
          index < current ? "✓" : index + 1,
        ),
        el("em", { class: "step-label", style: "font-style:normal" }, label),
      ),
    ),
  );
}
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
function backendOption(b, checked, name = "backends") {
  const kind = b.kind === "local" ? t("本机") : t("远端");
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
      el("small", {}, kind),
    ),
    el(
      "span",
      { class: "badge" + (statusTone ? " " + statusTone : "") },
      status,
    ),
  );
}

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
  const [all, catalog] = await Promise.all([
    api("/v1/backends" + query, { signal }),
    rule ? api("/v1/rules" + query, { signal }) : null,
  ]);
  const original = catalog?.rules?.find((r) => r.id === rule);
  if (rule && !original) throw Error(t("当前空间没有这条规则。"));
  const backends = all.backends || [];
  const available = backends.filter((b) => b.state !== "offline");
  const file = el("input", {
    type: "file",
    name: "file",
    "aria-label": t("节点配置文件"),
  });
  const fileName = el("span", { class: "file-name" });
  const source = el("textarea", {
    name: "source",
    rows: 6,
    class: "code",
    placeholder: t("订阅地址、分享链接或配置内容"),
    spellcheck: "false",
    autocomplete: "off",
  });
  const formatHint = el("div", { class: "format-hint", hidden: true });
  function detectInputKind(raw) {
    const v = raw.trim();
    if (!v) return "";
    if (/^https?:\/\/\S+$/i.test(v)) return t("已识别：单条 HTTP(S) 链接");
    if (/^\s*proxies\s*:/m.test(v)) return t("已识别：Clash / Mihomo YAML 配置");
    const lines = v.split(/\r?\n/).map((x) => x.trim()).filter(Boolean);
    const links = lines.filter((l) => /^(vmess|vless|trojan|ss|ssr|hy2|hysteria2|tuic|anytls|https?):\/\//i.test(l));
    if (links.length > 0) return t("已识别：{0} 条分享链接", links.length);
    if (/^[A-Za-z0-9+/=_-]{32,}$/.test(v.replace(/\s+/g, ""))) return t("已识别：Base64 编码订阅");
    return t("已输入 {0} 行文本", lines.length);
  }
  const singleHTTP = (value) => /^https?:\/\/\S+$/i.test(value.trim());
  const addressKind = select("address_kind", [
    ["subscription_url", t("订阅地址（下载节点列表）")],
    ["share_links", t("HTTP(S) 代理节点（直接解析）")],
  ]);
  const addressField = field(t("HTTP(S) 地址用途"), addressKind);
  addressField.hidden = true;
  let addressKindManual = false;
  addressKind.addEventListener("change", () => {
    addressKindManual = true;
  });
  const syncSourceInput = () => {
    const detected = detectInputKind(source.value);
    formatHint.hidden = !detected;
    if (detected) formatHint.replaceChildren(icon("spark"), el("span", {}, detected));
    const isHTTP = singleHTTP(source.value);
    addressField.hidden = !isHTTP;
    addressKind.required = isHTTP;
    addressKind.disabled = !isHTTP;
    if (!isHTTP) {
      addressKindManual = false;
      return;
    }
    if (!addressKindManual) {
      try {
        const url = new URL(source.value.trim());
        addressKind.value =
          url.username || url.password ? "share_links" : "subscription_url";
      } catch {
        /* Leave the current choice for an incomplete address. */
      }
    }
  };
  source.addEventListener("input", syncSourceInput);
  if (state.quickInput) {
    source.value = state.quickInput;
    state.quickInput = "";
    syncSourceInput();
  }
  const root = el("div", { class: "flow" });
  const textField = field(t("订阅或节点配置"), source);
  textField.classList.add("drop-target");
  const fileField = el(
    "label",
    { class: "dropzone" },
    icon("upload", "icon dropzone-icon"),
    el("strong", {}, t("拖入或点击选择文件")),
    el("small", {}, "YAML · " + t("分享链接") + " · Base64 · ≤ 16 MiB"),
    fileName,
    file,
  );
  file.addEventListener("change", () => {
    fileName.textContent = file.files?.[0]?.name || "";
  });
  const paste = btn(t("粘贴内容"), () => switchInput(false));
  const upload = btn(t("选择文件"), () => switchInput(true));
  function switchInput(useFile) {
    textField.hidden = source.disabled = useFile;
    fileField.hidden = file.disabled = !useFile;
    addressField.hidden = addressKind.disabled =
      useFile || !singleHTTP(source.value);
    paste.setAttribute("aria-pressed", String(!useFile));
    upload.setAttribute("aria-pressed", String(useFile));
  }
  switchInput(false);
  // Dropping a file anywhere on the text area switches to file mode.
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
      fileName.textContent = file.files[0]?.name || "";
      switchInput(true);
    });
  }
  const sourceColumn = el(
    "div",
    { class: "flow" },
    el(
      "div",
      { class: "segmented", role: "group", "aria-label": t("输入方式") },
      paste,
      upload,
    ),
    textField,
    formatHint,
    addressField,
    fileField,
  );
  const backendColumn =
    !rule &&
    el(
      "fieldset",
      { class: "flow", style: "gap:8px" },
      el("legend", {}, t("测试后端")),
      backends.length
        ? el(
            "div",
            { class: "option-list" },
            backends.map((b) => backendOption(b, b.id === available[0]?.id)),
          )
        : empty(t("这个空间还没有可用的测试后端。")),
    );
  const setup = form(
    async (data) => {
      const upload = data.get("file"),
        text = String(data.get("source") || "").trim();
      if (upload?.size > 16 * 1024 * 1024)
        throw Error(t("文件过大，请使用 16 MiB 以内的文件。"));
      if (upload?.size && text)
        throw Error(t("请选择上传文件或粘贴内容其中一种。"));
      if (!upload?.size && !text)
        throw Error(t("请添加订阅、分享链接或节点配置。"));
      const content = upload?.size ? await upload.text() : text;
      const kind =
        !upload?.size && singleHTTP(text) ? data.get("address_kind") : "auto";
      if (!kind) throw Error(t("请选择 HTTP(S) 地址用途。"));
      const payload = {
        input: {
          kind,
          value: content,
          file_name: upload?.size ? upload.name : "",
        },
        group_id: groupID,
      };
      if (state.launch?.continuation_id)
        payload.continuation_id = state.launch.continuation_id;
      let preview;
      if (rule)
        preview = await post("/v1/rules/" + enc(rule) + "/preview", {
          input: payload.input,
          ...(payload.continuation_id
            ? { continuation_id: payload.continuation_id }
            : {}),
        });
      else {
        const ids = picked(data, "backends");
        if (!ids.length) throw Error(t("请选择至少一个测试后端。"));
        preview = await post("/v1/preview", {
          ...payload,
          backends: ids,
        });
      }
      if (!root.isConnected || signal?.aborted) return;
      rememberDraft(preview, "options", original);
      root.replaceChildren(editor(preview, false, backends, canSave, original));
      focusStep(root);
    },
    backendColumn
      ? el("div", { class: "import-grid" }, sourceColumn, backendColumn)
      : sourceColumn,
    !rule &&
      !available.length &&
      note(t("暂无在线的执行位置，可切换资源空间或稍后再试。"), "warn"),
    el(
      "div",
      { class: "form-footer" },
      original
        ? el("span", { class: "chip" }, icon("rules"), original.name)
        : el("span"),
      el(
        "div",
        { class: "actions" },
        link(t("返回"), "home", "ghost"),
        el(
          "button",
          { type: "submit", class: "primary", "data-main": "" },
          t("解析并预览"),
          icon("chevron"),
        ),
      ),
    ),
  );
  if (!rule && !available.length)
    setup.querySelector('button[type="submit"]').disabled = true;
  root.append(
    steps(0),
    panel(
      null,
      sectionHead([rule ? t("按规则导入") : t("导入测试节点"), "inbox"]),
      setup,
    ),
  );
  return [
    head(t("新建测试"), [
      icon("layers"),
      groupLabel(groupID),
      state.launch && el("span", { class: "chip" }, icon("telegram"), "Telegram"),
    ]),
    root,
  ];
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
    show(telegramEntry ? t("草稿已取消，请回到 Telegram 重新发起。") : t("草稿已取消。"));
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
      const key = categoryName[item.category] ? item.category : "other";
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
    const unavailable = offered.filter((item) => !item.enabled);
    if (unavailable.length)
      checkboxes.append(
        el(
          "details",
          {},
          el("summary", {}, t("当前后端不支持") + " · " + unavailable.length),
          el(
            "p",
            { class: "muted" },
            unavailable.map((item) => itemLabel(item.label) || t("扩展检测")).join("、"),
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
    // Durations stay empty to use each backend's effective default. The
    // placeholder and max follow the backends currently ticked.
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
          },
          backends,
          items,
          params: {
            ...(p.params || {}),
            latency_samples: Number(data.get("latency_samples")),
            download_seconds: Number(data.get("download_seconds") || 0),
            upload_seconds: Number(data.get("upload_seconds") || 0),
          },
        };
        const dl = limitValue(data, "limit_down"),
          ul = limitValue(data, "limit_up");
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
          ...["topology", "service"]
            .filter((category) => opts.some((i) => i.category === category))
            .map((category) =>
              btn(
                t(categoryName[category]),
                () =>
                  choose(
                    new Set(
                      opts.filter((i) => i.category === category).map((i) => i.id),
                    ),
                  ),
                "secondary btn-sm",
              ),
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
          "fieldset",
          {},
          el("legend", { class: "visually-hidden", style: "position:absolute;width:1px;height:1px;overflow:hidden;clip:rect(0 0 0 0)" }, t("执行后端")),
          el(
            "div",
            { class: "option-list" },
            allBackends.map((b) =>
              backendOption(b, selectedBackends.includes(b.id)),
            ),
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
        ),
      ),
      el(
        "details",
        {},
        el("summary", {}, t("测速参数与单节点流量上限")),
        el(
          "div",
          { class: "field-grid" },
          numberField(
            t("延迟采样次数"),
            "latency_samples",
            p.params?.latency_samples,
            { min: 1 },
          ),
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
        box.placeholder = String(s[dir].default);
        if (s[dir].max > 0) box.max = String(s[dir].max);
        else box.removeAttribute("max");
        speedHints[dir].textContent = s[dir].max > 0
          ? t("默认 {0} 秒，最大 {1} 秒", s[dir].default, s[dir].max)
          : t("默认 {0} 秒，不限最大值", s[dir].default);
      }
    };
    edit.addEventListener("change", (e) => {
      if (e.target?.name === "backends") syncSpeed();
    });
    syncSpeed();
    root.replaceChildren(
      steps(1),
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
    const blocked =
      !(p.filtered > 0 && chosen.size > 0 && backends.length > 0) ||
      !!p.restrictions?.length ||
      !!p.unavailable?.length;
    start.disabled = blocked;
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
    const quota = (v) => (v === -1 ? t("不限") : v ?? t("未知"));
    // Remaining capacity of each selected backend after both the space's share
    // of it and the backend's total apply.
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
      steps(2),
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
