import {
  api,
  post,
  el,
  head,
  panel,
  link,
  btn,
  badge,
  table,
  listRow,
  empty,
  note,
  stat,
  shortDate,
  bytes,
  groupQuery,
  state,
  groupLabel,
  select,
  input,
  field,
  enc,
  statusName,
  terminal,
  openBookmark,
  reload,
  show,
  icon,
  chipIcon,
  toneColor,
  stateIcon,
  sectionHead,
  meter,
  t,
} from "./ui.js";
import { itemLabel } from "./i18n.js";
function taskName(t0) {
  if (t0.title) return itemLabel(t0.title);
  const items = t0.item_labels || [];
  if (!items.length) return t("节点检测");
  return items.length === 1
    ? itemLabel(items[0])
    : t("{0}等 {1} 项检测", itemLabel(items[0]), items.length);
}
function historyRows(data) {
  return el(
    "div",
    { class: "task-list" },
    data.map((task) => {
      const nodes = task.progress?.nodes_total;
      return el(
        "a",
        { class: "task-row", href: "?report=" + task.report_number },
        chipIcon(stateIcon(task.state), toneColor(task.state)),
        el(
          "span",
          { class: "task-summary" },
          el("strong", {}, taskName(task)),
          el(
            "small",
            {},
            [
              shortDate(task.created_at || task.updated_at),
              nodes && t("{0} 个节点", nodes),
            ]
              .filter(Boolean)
              .join(" · "),
          ),
        ),
        badge(task.state),
        el("span", { class: "task-count" }, progress(task)),
        el(
          "span",
          { class: "task-arrow", "aria-hidden": "true" },
          icon("chevron"),
        ),
      );
    }),
  );
}
function progress(task) {
  const p = task.progress || {};
  if (!p.total) return terminal(task.state) ? t("无检测记录") : t("等待执行");
  const done = (p.done || 0) + (p.failed || 0) + (p.skipped || 0);
  return t("{0} / {1} 项", done, p.total);
}
export async function history(signal) {
  const { tasks } = await api("/v1/tasks" + groupQuery(), { signal });
  const rows = tasks || [];
  const heading = head(
    t("任务历史"),
    [icon("layers"), groupLabel(state.group)],
    link(t("新建测试"), "new", "primary", "new"),
  );
  if (!rows.length)
    return [
      heading,
      panel(
        null,
        empty(t("还没有测试记录。"), link(t("开始首次检测"), "new", "primary")),
      ),
    ];
  const query = input("history-search", "search", "", {
    placeholder: t("名称、项目或日期"),
  });
  const count = (fn) => rows.filter(fn).length;
  const statesList = [
    ["", t("全部状态"), rows.length],
    ["active", t("进行中"), count((x) => !terminal(x.state))],
    ["completed", t("已完成"), count((x) => x.state === "completed")],
    ["partial", t("部分完成"), count((x) => x.state === "partial")],
    ["failed", t("失败"), count((x) => x.state === "failed")],
    ["canceled", t("已取消"), count((x) => x.state === "canceled")],
  ];
  let activeState = "";
  const pillButtons = [];
  const pillBar = el(
    "div",
    { class: "filter-pills", role: "group", "aria-label": t("任务状态") },
    statesList
      .filter(([val, , n]) => val === "" || n > 0)
      .map(([val, label, n]) => {
        const b = el(
          "button",
          {
            type: "button",
            class: "filter-pill",
            "aria-pressed": String(val === activeState),
            onclick: () => {
              activeState = val;
              for (const x of pillButtons)
                x.btn.setAttribute("aria-pressed", String(x.val === activeState));
              reset();
            },
          },
          label,
          el("span", { class: "pill-count" }, n),
        );
        pillButtons.push({ val, btn: b });
        return b;
      }),
  );
  const list = el("div", {});
  const total = el("span", { class: "result-count", "aria-live": "polite" });
  let limit = 20;
  function draw() {
    const term = query.value.trim().toLocaleLowerCase();
    const hits = rows.filter(
      (x) =>
        (!activeState ||
          (activeState === "active"
            ? !terminal(x.state)
            : x.state === activeState)) &&
        [taskName(x), ...(x.item_labels || []), shortDate(x.created_at)]
          .join(" ")
          .toLocaleLowerCase()
          .includes(term),
    );
    total.textContent =
      hits.length === rows.length
        ? t("共 {0} 项", rows.length)
        : t("{0} / {1} 项", hits.length, rows.length);
    list.replaceChildren(
      hits.length
        ? historyRows(hits.slice(0, limit))
        : empty(
            t("没有符合条件的测试。"),
            btn(t("清除筛选"), () => {
              query.value = "";
              activeState = "";
              for (const x of pillButtons)
                x.btn.setAttribute("aria-pressed", String(x.val === ""));
              reset();
              query.focus();
            }),
          ),
    );
    if (hits.length > limit)
      list.append(
        el(
          "div",
          { class: "actions pager" },
          btn(t("显示更多（{0}）", hits.length - limit), () => {
            limit += 20;
            draw();
          }),
        ),
      );
  }
  function reset() {
    limit = 20;
    draw();
  }
  query.addEventListener("input", reset);
  draw();
  return [
    heading,
    panel(
      null,
      el(
        "div",
        { class: "history-bar" },
        field(t("搜索任务"), query),
        pillBar,
      ),
      total,
      list,
    ),
  ];
}
export async function home(signal) {
  const [tasks, usage, backends] = await Promise.allSettled(
    ["/v1/tasks", "/v1/usage", "/v1/backends"].map((path) =>
      api(path + groupQuery(), { signal }),
    ),
  );
  const rows = tasks.value?.tasks || [],
    data = usage.value,
    bs = backends.value?.backends || [];
  const hero = el(
    "section",
    { class: "hero" },
    el("div", { class: "ocean", "aria-hidden": "true" }),
    el("p", { class: "subtitle" }, icon("layers"), groupLabel(state.group)),
    el("h1", {}, t("检测工作台")),
    el(
      "div",
      { class: "actions" },
      link(t("＋ 新建测试"), "new", "primary btn-lg"),
      rows.length > 0 && link(t("任务历史"), "history", "ghost-light btn-lg"),
    ),
  );
  const active = (list) => list.filter((x) => !terminal(x.state)).length;
  const activeValue = el(
    "span",
    {},
    tasks.status === "fulfilled" ? active(rows) : "—",
  );
  const online = bs.filter((b) => b.state === "online").length;
  const taskLimit = data?.limits?.tasks;
  const recent = el(
    "div",
    {},
    tasks.status === "rejected"
      ? note(tasks.reason.message, "bad")
      : rows.length
        ? historyRows(rows.slice(0, 6))
        : empty(t("还没有测试。"), link(t("开始首次检测"), "new", "primary")),
  );
  // Keep the recent list current while tasks run, without re-rendering the page.
  if (rows.some((x) => !terminal(x.state))) {
    let timer,
      last = "";
    const tick = async () => {
      try {
        const fresh =
          (await api("/v1/tasks" + groupQuery(), { signal })).tasks || [];
        if (signal.aborted) return;
        const top = fresh.slice(0, 6);
        const key = top.map((x) => x.task_id + x.state + progress(x)).join();
        if (key !== last) {
          last = key;
          recent.replaceChildren(historyRows(top));
          activeValue.textContent = active(fresh);
        }
        if (fresh.some((x) => !terminal(x.state)))
          timer = setTimeout(tick, 4000);
      } catch {
        if (!signal.aborted) timer = setTimeout(tick, 8000);
      }
    };
    timer = setTimeout(tick, 4000);
    signal.addEventListener("abort", () => clearTimeout(timer), { once: true });
  }
  return [
    hero,
    el(
      "div",
      { class: "stats" },
      stat(t("执行中"), activeValue, null, { icon: "activity", color: "violet" }),
      stat(
        t("本期任务"),
        data
          ? el(
              "span",
              {},
              data.used?.tasks ?? 0,
              el(
                "small",
                {},
                " / " +
                  (taskLimit === -1 || taskLimit == null ? t("不限") : taskLimit),
              ),
            )
          : "—",
        data?.period ? data.period + " · UTC" : null,
        { icon: "rules", color: "blue" },
      ),
      stat(
        t("测速流量"),
        data
          ? bytes(
              (data.used?.download_bytes || 0) + (data.used?.upload_bytes || 0),
            )
          : "—",
        null,
        { icon: "download", color: "cyan" },
      ),
      stat(
        t("在线后端"),
        backends.status === "fulfilled"
          ? el("span", {}, online, el("small", {}, " / " + bs.length))
          : "—",
        null,
        {
          icon: "server",
          color: "green",
          tone: bs.length && !online ? "bad" : "",
        },
      ),
    ),
    el(
      "div",
      { class: "columns" },
      panel(
        null,
        sectionHead(
          [t("近期任务"), "history", "teal"],
          null,
          rows.length > 0 && link(t("查看全部"), "history", "chip-link"),
        ),
        recent,
      ),
      panel(
        null,
        sectionHead([t("测试后端"), "server", "green"]),
        backends.status === "rejected"
          ? note(backends.reason.message, "bad")
          : bs.length
            ? el(
                "div",
                { class: "list" },
                bs.map((b) =>
                  listRow(
                    {
                      icon: "server",
                      color: b.state === "online" ? "green" : "slate",
                      text: b.name || b.id,
                    },
                    b.kind === "local" ? t("本机执行") : t("远端执行"),
                    badge(b.state),
                  ),
                ),
              )
            : empty(t("当前空间还没有分配后端。")),
      ),
    ),
  ];
}
export async function usagePage(signal) {
  const u = await api("/v1/usage" + groupQuery(), { signal });
  const keys = ["tasks", "download_bytes", "upload_bytes"],
    titles = [t("任务数"), t("下载流量"), t("上传流量")],
    colors = ["blue", "cyan", "violet"];
  const format = (k) => (n) =>
    k === "tasks" ? (n === -1 ? t("不限") : String(n ?? t("未知"))) : bytes(n);
  const rows = keys.map((k, i) => [
    titles[i],
    format(k)(u.limits?.[k]),
    format(k)(u.used?.[k]),
    format(k)(u.reserved?.[k]),
    format(k)(u.remaining?.[k]),
  ]);
  const members = Object.entries(u.members || {});
  return [
    head(t("资源用量"), [icon("layers"), groupLabel(state.group)]),
    panel(
      null,
      sectionHead([t("当期额度"), "usage", "pink"], (u.period || "") + " · UTC"),
      el(
        "div",
        { class: "stats" },
        keys.map((k, i) =>
          el(
            "div",
            { class: "stat", "data-color": colors[i] },
            meter(
              titles[i],
              u.used?.[k],
              u.reserved?.[k],
              u.limits?.[k],
              format(k),
            ),
            el(
              "small",
              {},
              t("可用") +
                " " +
                format(k)(u.remaining?.[k]) +
                (u.reserved?.[k]
                  ? " · " + t("预留") + " " + format(k)(u.reserved[k])
                  : ""),
            ),
          ),
        ),
      ),
      u.legacy_unknown ? note(t("升级前的历史用量未知。"), "plain") : null,
      u.pending_reconciliation
        ? note(t("有执行用量待核对，后端回报后结算。"), "warn")
        : null,
      el(
        "details",
        {},
        el("summary", {}, t("额度明细")),
        table(
          [t("资源"), t("额度"), t("已用"), t("已预留"), t("可用")],
          rows,
          { nowrap: [0] },
        ),
      ),
    ),
    members.length > 0 &&
      panel(
        null,
        sectionHead([t("群成员用量"), "users", "violet"]),
        table(
          [t("成员"), t("任务数"), t("下载"), t("上传")],
          members.map(([id, v], index) => [
            u.member_names?.[id] ||
              (id === state.account.id ? t("我") : t("成员 {0}", index + 1)),
            v.tasks,
            bytes(v.download_bytes),
            bytes(v.upload_bytes),
          ]),
        ),
      ),
  ];
}
export async function rules(signal) {
  const { rules } = await api("/v1/rules" + groupQuery(), { signal });
  return [
    head(t("常用规则"), [icon("layers"), groupLabel(state.group)]),
    panel(
      null,
      rules?.length
        ? el(
            "div",
            { class: "list" },
            rules.map((r) =>
              listRow(
                { icon: "rules", color: "orange", text: r.name },
                el(
                  "span",
                  { class: "chips" },
                  el(
                    "span",
                    { class: "chip", "data-color": "blue" },
                    t("{0} 项检测", r.items?.length || 0),
                  ),
                  el(
                    "span",
                    { class: "chip", "data-color": "green" },
                    t("{0} 个后端", (r.backends || []).length),
                  ),
                ),
                el(
                  "a",
                  { class: "secondary", href: "?rule=" + r.number },
                  icon("play"),
                  t("使用规则"),
                ),
              ),
            ),
          )
        : empty(
            t("在测试确认页可把当前条件存为规则。"),
            link(t("去新建测试"), "new", "primary"),
          ),
    ),
  ];
}
const labels = (r) =>
  new Map(
    (r.selection?.offered || []).map((i) => [i.id, itemLabel(i.label || i.id)]),
  );
const backendLabel = (r, id) =>
  r.backend_names?.[id] ||
  (id === "local"
    ? t("本机")
    : t("执行位置 {0}", Math.max(1, (r.backends || []).indexOf(id) + 1)));
function observations(r) {
  const found = new Map(
    (r.measurements || []).map((m) => [
      JSON.stringify([m.node_id, m.backend_id, m.item_id]),
      m,
    ]),
  );
  const names = labels(r),
    selected = new Set(r.selected_items || []),
    items = [...new Set([...selected, ...names.keys()])],
    out = [];
  for (const [index, id] of (r.node_order || []).entries()) {
    for (const b of r.backends || [])
      for (const item of items) {
        const m = found.get(JSON.stringify([id, b, item])) || {
          node_id: id,
          backend_id: b,
          item_id: item,
          status: selected.has(item) ? "missing" : "unselected",
        };
        out.push({
          ...m,
          name: r.node_names?.[id] || t("节点 {0}", index + 1),
          label: names.get(item) || item,
        });
      }
  }
  return out;
}
function withFlags(text) {
  return String(text)
    .split(/(\p{Regional_Indicator}{2})/u)
    .map((part) => {
      if (!/^\p{Regional_Indicator}{2}$/u.test(part)) return part;
      const [a, b] = Array.from(part, (r) => r.codePointAt(0) - 0x1f1e6);
      const flag = el("span", {
        class: "region-flag",
        role: "img",
        "aria-label": String.fromCharCode(65 + a, 65 + b),
      });
      flag.style.backgroundPosition = -b * 20 + "px " + -a * 15 + "px";
      return flag;
    });
}
function numeric(v) {
  return Number.isFinite(v) ? Number(v.toFixed(3)).toString() : "—";
}
function formatValue(m) {
  if (m.has_value) return numeric(m.value) + (m.unit ? " " + m.unit : "");
  if (m.has_text) return m.text;
  return "—";
}
// Worker messages are kept verbatim in JSON. The table shows a short reading
// first and keeps the original text one click away.
export function readableReason(raw) {
  raw = String(raw || "").trim();
  if (!raw) return { text: "", raw: "" };
  const kv = Object.fromEntries(
    [...raw.matchAll(/(\w+)=(\S+)/g)].map((x) => [x[1], x[2]]),
  );
  if (kv.total_bytes && kv.elapsed)
    return {
      text: t(
        "传输 {0} · 用时 {1}",
        bytes(Number(kv.total_bytes)),
        kv.elapsed.replace(/ms$/, " ms").replace(/(\d)s$/, "$1 s"),
      ),
      raw,
    };
  let m,
    text = "";
  if ((m = raw.match(/(\d+)\/(\d+) TCP dials through the node failed/)))
    text = t("{0}/{1} 次经节点 TCP 连接失败", m[1], m[2]);
  else if (/all HTTP requests through the node failed/.test(raw))
    text = t("经节点的 HTTP 请求全部失败");
  else if (/failed to create session: EOF/.test(raw))
    text = t("建立节点会话时连接关闭");
  else if (/context deadline exceeded|timed out|i\/o timeout/i.test(raw))
    text = t("请求超时");
  else if ((m = raw.match(/answered HTTP (\d{3})/)))
    text = t("目标返回 HTTP {0}", m[1]);
  else if (/no [\w ]+ target configured/.test(raw))
    text = t("后端未配置此检测目标");
  else if (/invalid target addr/.test(raw)) text = t("远端拒绝目标地址");
  else return { text: t(raw), raw: "" };
  if (/refused/i.test(raw) && !/timed out|deadline/i.test(raw))
    text += t("（目标拒绝连接）");
  return { text, raw };
}
function reasonCell(m) {
  const { text, raw } = readableReason(m.message);
  if (!text) return el("span", { class: "reason none" }, "—");
  if (!raw) return el("span", { class: "reason" }, text);
  return el(
    "details",
    { class: "reason" },
    el("summary", { "data-more": t("原文"), "data-less": t("收起") }, text),
    el("code", {}, raw),
  );
}
function metricToneClass(m) {
  if (["failed", "timeout"].includes(m.status)) return "bad";
  if (m.status === "restricted") return "warn";
  if (m.status === "unknown") return "info";
  if (["unselected", "missing", "skipped", "unsupported"].includes(m.status))
    return "muted";
  if (m.status === "success") {
    if (m.unit === "ms" && m.has_value) {
      if (m.value < 200) return "ok";
      if (m.value < 500) return "warn";
      return "slow";
    }
    if (m.item_id === "latency.loss" && m.has_value) {
      if (m.value >= 50) return "bad";
      if (m.value > 0) return "warn";
      return "ok";
    }
    if (m.unit === "Mbps" && m.has_value) return "speed";
    if (String(m.item_id || "").startsWith("service.")) return "ok";
    return "neutral";
  }
  return "neutral";
}
function metricPill(m, { compact = false } = {}) {
  const cls = metricToneClass(m);
  let text = formatValue(m);
  if (m.status !== "success" && (text === "—" || !text)) {
    text = statusName(m.status);
  }
  if (compact && m.status === "success" && m.has_value && Number.isFinite(m.value)) {
    const decimals = m.unit === "%" ? (m.value % 1 === 0 ? 0 : 1) : 2;
    text = Number(m.value.toFixed(decimals)).toString() + (m.unit ? " " + m.unit : "");
  }
  const { text: reason } = readableReason(m.message);
  return el(
    "span",
    {
      class: "val-pill " + cls,
      title: reason || undefined,
    },
    ...withFlags(text),
  );
}
function measurements(r) {
  const all = observations(r),
    nodesOrder = r.node_order || [],
    selectedItems = r.selected_items || [],
    backends = r.backends || [],
    multi = backends.length > 1,
    namesMap = labels(r),
    holder = el("div", {}),
    inspector = el("div", { class: "matrix-inspector", hidden: true }),
    total = el("span", { class: "result-count", "aria-live": "polite" }),
    search = input("search", "search", "", { placeholder: t("按名称搜索") });

  const canMatrix = nodesOrder.length > 1 && selectedItems.length > 0;
  let viewMode = canMatrix ? "matrix" : "list";
  let matrixFilter = "all"; // all | ok | fail
  let matrixSortCol = -1; // -1: original, -2: name, >=0: metric col index
  let matrixSortDir = 1;

  const where = select("where", [
    ["", t("所有后端")],
    ...backends.map((b) => [b, backendLabel(r, b)]),
  ]);
  const failure = select("failure", [
    ["", t("已选项目")],
    ["any", t("全部项目")],
    ["unselected", t("未选")],
    ...Array.from(
      new Set(all.flatMap((m) => (m.failure_owner ? [m.failure_owner] : []))),
    ).map((o) => [o, t("失败归属") + " · " + o]),
    ["failed", t("执行失败")],
    ["timeout", t("超时")],
    ["restricted", t("受限")],
    ["missing", t("无结果")],
  ]);
  const metric = select("metric", [["", t("全部指标")], ...namesMap.entries()]);
  const order = select("order", [
    ["original", t("提交顺序")],
    ["name", t("节点名称")],
    ["asc", t("数值升序")],
    ["desc", t("数值降序")],
  ]);

  const modeMatrixBtn = el(
    "button",
    {
      type: "button",
      class: "btn-sm",
      "aria-pressed": String(viewMode === "matrix"),
      onclick: () => setViewMode("matrix"),
    },
    icon("grid"),
    t("矩阵视图"),
  );
  const modeListBtn = el(
    "button",
    {
      type: "button",
      class: "btn-sm",
      "aria-pressed": String(viewMode === "list"),
      onclick: () => setViewMode("list"),
    },
    icon("list"),
    t("明细列表"),
  );
  const modeSwitch =
    canMatrix &&
    el(
      "div",
      { class: "segmented", role: "group", "aria-label": t("展示方式") },
      modeMatrixBtn,
      modeListBtn,
    );

  // Quick status pills for matrix view
  const matrixFilterButtons = [];
  const matrixQuickBar = el(
    "div",
    { class: "filter-pills", role: "group", "aria-label": t("快速筛选") },
    [
      ["all", t("全部节点")],
      ["ok", t("全部成功")],
      ["fail", t("含失败项")],
    ].map(([val, label]) => {
      const b = el(
        "button",
        {
          type: "button",
          class: "filter-pill",
          "aria-pressed": String(val === matrixFilter),
          onclick: () => {
            matrixFilter = val;
            for (const x of matrixFilterButtons)
              x.btn.setAttribute("aria-pressed", String(x.val === matrixFilter));
            page = 0;
            redraw();
          },
        },
        label,
      );
      matrixFilterButtons.push({ val, btn: b });
      return b;
    }),
  );

  const listOnlyControls = [
    multi && field(t("执行位置"), where),
    field(t("指标"), metric),
    field(t("显示"), failure),
    field(t("排序"), order),
  ].filter(Boolean);

  function setViewMode(mode) {
    viewMode = mode;
    modeMatrixBtn.setAttribute("aria-pressed", String(mode === "matrix"));
    modeListBtn.setAttribute("aria-pressed", String(mode === "list"));
    for (const c of listOnlyControls) c.hidden = mode === "matrix";
    matrixQuickBar.hidden = mode !== "matrix";
    inspector.hidden = true;
    page = 0;
    redraw();
  }

  // Build lookup for fast matrix rendering
  const byKey = new Map(
    all.map((m) => [JSON.stringify([m.node_id, m.backend_id, m.item_id]), m]),
  );
  const matrixCols = [];
  for (const itemID of selectedItems) {
    for (const b of backends) {
      matrixCols.push({
        itemID,
        backendID: b,
        label: namesMap.get(itemID) || itemID,
        backend: multi ? backendLabel(r, b) : "",
      });
    }
  }

  let page = 0;
  function redrawMatrix() {
    inspector.hidden = true;
    const term = search.value.trim().toLocaleLowerCase();
    let nodeRows = nodesOrder.map((id, idx) => {
      const name = r.node_names?.[id] || t("节点 {0}", idx + 1);
      const proto = r.node_protocols?.[id] || "";
      const cells = matrixCols.map(
        (col) =>
          byKey.get(JSON.stringify([id, col.backendID, col.itemID])) || {
            node_id: id,
            backend_id: col.backendID,
            item_id: col.itemID,
            status: "missing",
          },
      );
      const hasFail = cells.some((m) =>
        ["failed", "timeout", "restricted", "missing"].includes(m.status),
      );
      const allOk = cells.length > 0 && cells.every((m) => m.status === "success");
      return { id, idx, name, proto, cells, hasFail, allOk };
    });

    nodeRows = nodeRows.filter(
      (n) =>
        n.name.toLocaleLowerCase().includes(term) &&
        (matrixFilter === "all" ||
          (matrixFilter === "ok" && n.allOk) ||
          (matrixFilter === "fail" && n.hasFail)),
    );

    if (matrixSortCol === -2) {
      nodeRows.sort((a, b) => a.name.localeCompare(b.name, "zh-CN") * matrixSortDir);
    } else if (matrixSortCol >= 0) {
      nodeRows.sort((a, b) => {
        const ma = a.cells[matrixSortCol],
          mb = b.cells[matrixSortCol];
        const va = ma?.status === "success" && ma?.has_value ? ma.value : null;
        const vb = mb?.status === "success" && mb?.has_value ? mb.value : null;
        if (va === null && vb === null) return 0;
        if (va === null) return 1;
        if (vb === null) return -1;
        return (va - vb) * matrixSortDir;
      });
    }

    const size = 50,
      last = Math.max(0, Math.ceil(nodeRows.length / size) - 1);
    page = Math.min(page, last);
    const slice = nodeRows.slice(page * size, (page + 1) * size);
    total.textContent = t("共 {0} 个节点", nodeRows.length);

    if (!slice.length) {
      holder.replaceChildren(empty(t("没有符合条件的观测。")));
      return;
    }

    const toggleSort = (colIdx) => {
      if (matrixSortCol === colIdx) {
        if (matrixSortDir === 1) matrixSortDir = -1;
        else {
          matrixSortCol = -1;
          matrixSortDir = 1;
        }
      } else {
        matrixSortCol = colIdx;
        matrixSortDir = 1;
      }
      redraw();
    };

    const sortArrow = (colIdx) =>
      matrixSortCol === colIdx ? (matrixSortDir === 1 ? " ↑" : " ↓") : "";

    const headRow = el(
      "tr",
      {},
      el("th", { scope: "col", class: "col-idx nowrap" }, "#"),
      el(
        "th",
        { scope: "col", class: "col-node sticky-col" },
        el(
          "button",
          {
            type: "button",
            class: "th-sort",
            onclick: () => toggleSort(-2),
          },
          t("节点"),
          sortArrow(-2),
        ),
      ),
      matrixCols.map((col, ci) =>
        el(
          "th",
          { scope: "col", class: "col-metric nowrap" },
          el(
            "button",
            {
              type: "button",
              class: "th-sort",
              onclick: () => toggleSort(ci),
            },
            col.label,
            sortArrow(ci),
            col.backend && el("small", { class: "th-sub" }, col.backend),
          ),
        ),
      ),
    );

    const okTotals = matrixCols.map(() => 0);
    const bodyRows = slice.map((nr) => {
      const tds = nr.cells.map((m, ci) => {
        if (m.status === "success") okTotals[ci]++;
        const { text: reason, raw } = readableReason(m.message);
        const pill = metricPill(m, { compact: true });
        const clickable = Boolean(reason);
        if (clickable) {
          pill.classList.add("has-detail");
          pill.setAttribute("tabindex", "0");
          pill.setAttribute("role", "button");
          const showDetail = () => {
            inspector.replaceChildren(
              el(
                "div",
                { class: "inspector-head" },
                el(
                  "span",
                  { class: "node-name" },
                  ...withFlags(nr.name),
                  el("small", {}, " · " + matrixCols[ci].label),
                ),
                el(
                  "button",
                  {
                    type: "button",
                    class: "icon-button",
                    "aria-label": t("关闭提示"),
                    onclick: () => (inspector.hidden = true),
                  },
                  icon("close"),
                ),
              ),
              el("p", { class: "inspector-text" }, reason),
              raw && el("code", {}, raw),
            );
            inspector.hidden = false;
          };
          pill.addEventListener("click", showDetail);
          pill.addEventListener("keydown", (e) => {
            if (e.key === "Enter" || e.key === " ") {
              e.preventDefault();
              showDetail();
            }
          });
        }
        return el("td", { class: "col-metric nowrap" }, pill);
      });
      return el(
        "tr",
        { class: nr.hasFail ? "row-has-fail" : "" },
        el("td", { class: "col-idx nowrap muted" }, String(nr.idx + 1).padStart(2, "0")),
        el(
          "td",
          { class: "col-node sticky-col" },
          el(
            "span",
            { class: "node-name" },
            ...withFlags(nr.name),
            nr.proto && el("span", { class: "proto-tag" }, nr.proto.toUpperCase()),
          ),
        ),
        ...tds,
      );
    });

    const summaryRow = el(
      "tr",
      { class: "matrix-summary" },
      el("td", { class: "col-idx" }),
      el("td", { class: "col-node sticky-col" }, t("本页成功率")),
      okTotals.map((ok, ci) => {
        const pct = slice.length ? (100 * ok) / slice.length : 0;
        const toneCls = pct >= 80 ? "ok" : pct >= 50 ? "warn" : "bad";
        const bar = el("i");
        bar.style.width = pct.toFixed(1) + "%";
        return el(
          "td",
          { class: "col-metric nowrap" },
          el(
            "div",
            { class: "rate-cell " + toneCls },
            el("strong", {}, pct.toFixed(1) + "%"),
            el("span", { class: "rate-bar", "aria-hidden": "true" }, bar),
          ),
        );
      }),
    );

    holder.replaceChildren(
      el(
        "div",
        { class: "table-wrap matrix-wrap" },
        el(
          "table",
          { class: "matrix-table" },
          el("thead", {}, headRow),
          el("tbody", {}, ...bodyRows),
          el("tfoot", {}, summaryRow),
        ),
      ),
    );

    if (last) {
      const prev = btn(t("上一页"), () => {
          page--;
          redraw();
        }),
        next = btn(t("下一页"), () => {
          page++;
          redraw();
        });
      prev.disabled = page === 0;
      next.disabled = page === last;
      holder.append(
        el(
          "div",
          { class: "actions pager" },
          prev,
          el("small", {}, page + 1 + " / " + (last + 1)),
          next,
        ),
      );
    }
  }

  function redrawList() {
    let rows = all.filter(
      (m) =>
        m.name.toLowerCase().includes(search.value.toLowerCase()) &&
        (!where.value || where.value === m.backend_id) &&
        (!metric.value || m.item_id === metric.value) &&
        (!failure.value
          ? m.status !== "unselected"
          : failure.value === "any" ||
            failure.value === m.status ||
            failure.value === m.failure_owner),
    );
    if (order.value === "name")
      rows.sort((a, b) => a.name.localeCompare(b.name, "zh-CN"));
    if (["asc", "desc"].includes(order.value))
      rows.sort(
        (a, b) =>
          a.item_id.localeCompare(b.item_id) ||
          String(a.unit || "").localeCompare(String(b.unit || "")) ||
          Number(!!b.has_value) - Number(!!a.has_value) ||
          (a.has_value && b.has_value
            ? (a.value - b.value) * (order.value === "asc" ? 1 : -1)
            : 0),
      );
    const size = 50,
      last = Math.max(0, Math.ceil(rows.length / size) - 1);
    page = Math.min(page, last);
    const slice = rows.slice(page * size, (page + 1) * size);
    total.textContent = t("共 {0} 条", rows.length);
    const cols = multi
      ? [t("节点"), t("后端"), t("指标"), t("结果"), t("状态"), t("说明")]
      : [t("节点"), t("指标"), t("结果"), t("状态"), t("说明")];
    holder.replaceChildren(
      slice.length
        ? table(
            cols,
            slice.map((m) =>
              [
                el("span", { class: "node-name" }, ...withFlags(m.name)),
                multi && backendLabel(r, m.backend_id),
                m.label,
                metricPill(m),
                badge(m.status),
                reasonCell(m),
              ].filter((c) => c !== false),
            ),
            { nowrap: multi ? [1, 2, 3, 4] : [1, 2, 3] },
          )
        : empty(t("没有符合条件的观测。")),
    );
    if (last) {
      const prev = btn(t("上一页"), () => {
          page--;
          redraw();
        }),
        next = btn(t("下一页"), () => {
          page++;
          redraw();
        });
      prev.disabled = page === 0;
      next.disabled = page === last;
      holder.append(
        el(
          "div",
          { class: "actions pager" },
          prev,
          el("small", {}, page + 1 + " / " + (last + 1)),
          next,
        ),
      );
    }
  }

  function redraw() {
    if (viewMode === "matrix") redrawMatrix();
    else redrawList();
  }

  for (const n of [search, where, failure, metric, order])
    n.addEventListener("input", () => {
      page = 0;
      redraw();
    });
  for (const c of listOnlyControls) c.hidden = viewMode === "matrix";
  matrixQuickBar.hidden = viewMode !== "matrix";
  redraw();

  return panel(
    null,
    sectionHead([t("节点观测"), "activity", "blue"], null, modeSwitch),
    el(
      "div",
      { class: "filters" },
      field(t("节点"), search),
      matrixQuickBar,
      ...listOnlyControls,
    ),
    total,
    inspector,
    holder,
  );
}
export function compareReports(a, b) {
  const group = (r) => {
    const keys = r.node_keys || {},
      ids = new Map(),
      counts = new Map();
    for (const id of r.node_order || []) {
      const k = keys[id];
      if (k) {
        counts.set(k, (counts.get(k) || 0) + 1);
        ids.set(id, k);
      }
    }
    return { ids, counts };
  };
  const x = group(a),
    y = group(b);
  const mk = (k, m) => JSON.stringify([k, m.backend_id, m.item_id]);
  const other = new Map(
    (b.measurements || []).map((m) => [mk(y.ids.get(m.node_id), m), m]),
  );
  const matched = new Set(),
    rows = [];
  const append = (r, m, valueA, valueB, verdict) =>
    rows.push([
      r.node_names?.[m.node_id] || t("未命名节点"),
      backendLabel(r, m.backend_id),
      labels(r).get(m.item_id) || m.item_id,
      valueA,
      valueB,
      verdict,
    ]);
  for (const m of a.measurements || []) {
    const key = x.ids.get(m.node_id),
      unique = key && x.counts.get(key) === 1 && y.counts.get(key) === 1;
    const n = unique ? other.get(mk(key, m)) : null;
    if (n) matched.add(n);
    const compatible = n && m.unit === n.unit;
    const delta =
      compatible && m.has_value && n.has_value
        ? numeric(n.value - m.value) + (m.unit ? " " + m.unit : "")
        : "—";
    append(
      a,
      m,
      formatValue(m) + " · " + statusName(m.status),
      n ? formatValue(n) + " · " + statusName(n.status) : "—",
      !unique
        ? t("节点无法唯一匹配")
        : !n
          ? t("对照任务无此后端或项目")
          : !compatible
            ? t("单位不同")
            : delta,
    );
  }
  for (const n of b.measurements || [])
    if (!matched.has(n))
      append(
        b,
        n,
        "—",
        formatValue(n) + " · " + statusName(n.status),
        t("对照任务独有或无法匹配"),
      );
  return rows;
}
async function comparison(result, signal) {
  const query = result.group_id ? "?group_id=" + enc(result.group_id) : "";
  const { tasks } = await api("/v1/tasks" + query, { signal });
  const options = (tasks || []).filter(
    (x) => x.task_id !== result.task_id && terminal(x.state),
  );
  if (!options.length) return note(t("暂无可比较的已结束任务。"), "plain");
  const selectTask = select(
    "task",
    options.map((x) => [
      x.task_id,
      shortDate(x.created_at || x.updated_at) + " · " + taskName(x),
    ]),
  );
  const view = el("div", { class: "flow" });
  const names = (r, ids) =>
    (ids || []).map((id) => backendLabel(r, id)).join("、");
  const items = (r) =>
    (r.selected_items || [])
      .map((id) => labels(r).get(id) || t("扩展检测"))
      .join("、");
  return el(
    "div",
    { class: "flow" },
    el(
      "div",
      { class: "toolbar" },
      el("div", { style: "flex:1;min-width:220px" }, field(t("对照任务"), selectTask)),
      btn(
        t("比较两次测量"),
        async () => {
          const other = await api(
            "/v1/tasks/" + enc(selectTask.value) + "/result",
            { signal },
          );
          const rows = compareReports(result, other);
          view.replaceChildren(
            el(
              "dl",
              { class: "kv" },
              el("dt", {}, t("本次后端")),
              el("dd", {}, names(result, result.backends)),
              el("dt", {}, t("对照后端")),
              el("dd", {}, names(other, other.backends)),
              el("dt", {}, t("本次选项")),
              el("dd", {}, items(result)),
              el("dt", {}, t("对照选项")),
              el("dd", {}, items(other)),
            ),
            rows.length
              ? table(
                  [
                    t("节点"),
                    t("后端"),
                    t("项目"),
                    t("当前任务"),
                    t("对照任务"),
                    t("差值（对照−当前）"),
                  ],
                  rows,
                  { nowrap: [2] },
                )
              : empty(t("这两项任务均无测量。")),
          );
        },
        "secondary",
        "compare",
      ),
    ),
    view,
  );
}
function formatDurationNs(ns) {
  const sec = ns / 1e9;
  if (!Number.isFinite(sec) || sec <= 0) return "";
  if (sec < 1) return Math.round(sec * 1000) + " ms";
  return sec.toFixed(2) + " s";
}
function svgEl(tag, attrs = {}) {
  const node = document.createElementNS("http://www.w3.org/2000/svg", tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (v !== undefined && v !== null) node.setAttribute(k, String(v));
  }
  return node;
}
function speedReadout(m) {
  const upload = m.item_id === "bandwidth.upload";
  const valid =
    m.status === "success" && m.has_value && Number.isFinite(m.value);
  const samples = valid ? m.samples || [] : [];
  const peak = samples.reduce((p, s) => Math.max(p, s.value), 0);
  const totalNs = samples.length ? samples[samples.length - 1].offset : 0;
  const durText = formatDurationNs(totalNs);

  const defaultSummary = samples.length
    ? t("峰值") + " " + peak.toFixed(2) + " Mbps"
    : t("无速率样本");
  const footLeft = el("span", { class: "speed-foot-main" }, defaultSummary);

  let chart = null;
  if (samples.length === 1) {
    const gauge = el("i");
    gauge.style.width = "100%";
    chart = el(
      "div",
      { class: "speed-single-gauge", "aria-label": t("分段速率") },
      el("div", { class: "speed-gauge-track" }, gauge),
    );
  } else if (samples.length > 1) {
    const W = 400,
      H = 74,
      padY = 6;
    const gradId =
      "spg-" + (upload ? "u" : "d") + "-" + Math.random().toString(36).slice(2, 8);
    const svg = svgEl("svg", {
      viewBox: `0 0 ${W} ${H}`,
      class: "speed-chart-svg",
      preserveAspectRatio: "none",
      role: "img",
      "aria-label": t("分段速率"),
    });
    const defs = svgEl("defs");
    const grad = svgEl("linearGradient", {
      id: gradId,
      x1: "0",
      y1: "0",
      x2: "0",
      y2: "1",
    });
    grad.append(
      svgEl("stop", { offset: "0%", "stop-color": "currentColor", "stop-opacity": "0.52" }),
      svgEl("stop", { offset: "100%", "stop-color": "currentColor", "stop-opacity": "0.06" }),
    );
    defs.append(grad);
    svg.append(defs);

    // Subtle mid reference line + average dashed line
    const baseY = H - 2;
    const plotH = H - padY - 4;
    svg.append(
      svgEl("line", {
        x1: 0,
        y1: (padY + plotH / 2).toFixed(1),
        x2: W,
        y2: (padY + plotH / 2).toFixed(1),
        class: "speed-grid-line",
      }),
    );
    if (peak > 0 && valid && m.value > 0) {
      const avgY = baseY - (plotH * m.value) / peak;
      svg.append(
        svgEl("line", {
          x1: 0,
          y1: avgY.toFixed(1),
          x2: W,
          y2: avgY.toFixed(1),
          class: "speed-avg-line",
        }),
      );
    }

    let previous = 0;
    const end = totalNs > 0 ? totalNs : samples.length;
    samples.forEach((s, i) => {
      const x0 =
        totalNs > 0 ? (previous / end) * W : (i / samples.length) * W;
      const x1 =
        totalNs > 0 ? (s.offset / end) * W : ((i + 1) / samples.length) * W;
      previous = s.offset;
      const gap = samples.length > 24 ? 1.5 : 3;
      const bw = Math.max(2, x1 - x0 - gap);
      const bh = peak > 0 && s.value > 0 ? Math.max(4, (plotH * s.value) / peak) : 0;
      const by = baseY - bh;
      const g = svgEl("g", { class: "speed-bar-group" });
      if (bh > 0) {
        g.append(
          svgEl("rect", {
            x: (x0 + gap / 2).toFixed(1),
            y: by.toFixed(1),
            width: bw.toFixed(1),
            height: bh.toFixed(1),
            rx: 2.5,
            fill: `url(#${gradId})`,
            class: "speed-bar-fill",
          }),
          svgEl("rect", {
            x: (x0 + gap / 2).toFixed(1),
            y: by.toFixed(1),
            width: bw.toFixed(1),
            height: Math.min(3, bh).toFixed(1),
            rx: 1.5,
            fill: "currentColor",
          }),
        );
      }
      // Invisible full-height hit target for smooth hover readout
      const hit = svgEl("rect", {
        x: x0.toFixed(1),
        y: 0,
        width: Math.max(4, x1 - x0).toFixed(1),
        height: H,
        fill: "transparent",
      });
      const tip = (s.offset / 1e9).toFixed(2) + " s · " + numeric(s.value) + " Mbps";
      const titleEl = svgEl("title");
      titleEl.textContent = tip;
      hit.append(titleEl);
      g.append(hit);
      g.addEventListener("mouseenter", () => {
        footLeft.textContent = tip;
        footLeft.classList.add("active");
      });
      g.addEventListener("mouseleave", () => {
        footLeft.textContent = defaultSummary;
        footLeft.classList.remove("active");
      });
      svg.append(g);
    });
    svg.append(
      svgEl("line", {
        x1: 0,
        y1: baseY,
        x2: W,
        y2: baseY,
        class: "speed-base-line",
      }),
    );
    chart = el("div", { class: "speed-chart-box" }, svg);
  }

  return el(
    "div",
    { class: "speed-readout" + (upload ? " upload" : "") },
    el(
      "div",
      { class: "speed-head" },
      el(
        "h3",
        {},
        chipIcon(upload ? "upload" : "download", upload ? "violet" : "cyan"),
        upload ? t("平均上传") : t("平均下载"),
      ),
      durText && el("span", { class: "speed-dur" }, durText),
    ),
    el(
      "div",
      { class: "speed-value" },
      valid ? m.value.toFixed(2) : statusName(m.status),
      valid && el("small", {}, "Mbps"),
    ),
    chart,
    el(
      "small",
      { class: "speed-foot" },
      footLeft,
      samples.length > 0 &&
        el(
          "span",
          {},
          t(samples.length === 1 ? "1 段采样" : "{0} 段采样", samples.length),
        ),
    ),
  );
}
async function copyPNG(href) {
  if (!navigator.clipboard || typeof ClipboardItem === "undefined") {
    show(t("当前浏览器不支持直接复制图片，请点击下载 PNG。"), true);
    return;
  }
  const res = await fetch(href, { credentials: "same-origin" });
  if (!res.ok) throw Error(t("无法获取报告图，请重试。"));
  const blob = await res.blob();
  await navigator.clipboard.write([new ClipboardItem({ "image/png": blob })]);
  show(t("已复制报告图到剪贴板。"));
}
function openLightbox({ getSrc, getDownload, count, getPage, setPage }) {
  let zoomed = false;
  const img = el("img", {
    src: getSrc(),
    alt: t("节点检测报告图"),
    class: "lightbox-img",
  });
  const pageText = el("span", { class: "lightbox-page" });
  const prevBtn = el(
    "button",
    {
      type: "button",
      class: "secondary btn-sm",
      onclick: () => {
        if (getPage() > 1) {
          setPage(getPage() - 1);
          sync();
        }
      },
    },
    icon("back"),
    t("上一页"),
  );
  const nextBtn = el(
    "button",
    {
      type: "button",
      class: "secondary btn-sm",
      onclick: () => {
        if (getPage() < count) {
          setPage(getPage() + 1);
          sync();
        }
      },
    },
    t("下一页"),
    icon("chevron"),
  );
  const dlLink = el(
    "a",
    { class: "secondary btn-sm", href: getSrc(), download: getDownload() },
    icon("download"),
    t("下载 PNG"),
  );
  const rawLink = el(
    "a",
    {
      class: "secondary btn-sm",
      href: getSrc(),
      target: "_blank",
      rel: "noopener",
    },
    icon("external"),
    t("新窗口打开"),
  );
  const copyBtn = btn(
    t("复制图片"),
    () => copyPNG(getSrc()),
    "secondary btn-sm",
    "copy",
  );
  const closeBtn = el(
    "button",
    {
      type: "button",
      class: "icon-button lightbox-close",
      "aria-label": t("关闭预览"),
      onclick: close,
    },
    icon("close"),
  );
  const stage = el(
    "div",
    {
      class: "lightbox-stage",
      onclick: (e) => {
        if (e.target === stage) close();
      },
    },
    img,
  );
  img.addEventListener("click", () => {
    zoomed = !zoomed;
    img.classList.toggle("zoomed", zoomed);
  });
  function sync() {
    img.src = getSrc();
    dlLink.href = getSrc();
    dlLink.download = getDownload();
    rawLink.href = getSrc();
    pageText.textContent = getPage() + " / " + count;
    prevBtn.disabled = getPage() <= 1;
    nextBtn.disabled = getPage() >= count;
  }
  const dialog = el(
    "div",
    {
      class: "lightbox-backdrop",
      role: "dialog",
      "aria-modal": "true",
      "aria-label": t("查看报告原图"),
      onclick: (e) => {
        if (e.target === dialog) close();
      },
    },
    el(
      "div",
      { class: "lightbox-bar" },
      el(
        "div",
        { class: "actions" },
        count > 1 && prevBtn,
        count > 1 && pageText,
        count > 1 && nextBtn,
      ),
      el("div", { class: "actions" }, copyBtn, dlLink, rawLink, closeBtn),
    ),
    stage,
  );
  function onKey(e) {
    if (e.key === "Escape") close();
    else if (e.key === "ArrowLeft" && count > 1 && getPage() > 1) {
      setPage(getPage() - 1);
      sync();
    } else if (e.key === "ArrowRight" && count > 1 && getPage() < count) {
      setPage(getPage() + 1);
      sync();
    }
  }
  function close() {
    document.removeEventListener("keydown", onKey);
    dialog.remove();
  }
  document.addEventListener("keydown", onKey);
  sync();
  document.body.append(dialog);
  closeBtn.focus();
}
export async function detail(id, status, signal, number) {
  const path = "/v1/tasks/" + enc(id);
  const live = !terminal(status.state);
  const actions = [link(t("返回历史"), "history", "ghost", "back")];
  if (live && !["canceling", "cancelling"].includes(status.state))
    actions.push(
      btn(
        t("取消任务"),
        async () => {
          if (window.confirm(t("停止这项任务？已完成的测量会保留。"))) {
            await post(path + "/cancel");
            reload();
          }
        },
        "danger",
        "stop",
      ),
    );
  if (live) {
    const label = el("div", { class: "row", role: "status" });
    const big = el("strong", {}, "—");
    const bar = el("progress", { class: "bar", "aria-label": t("检测进度") });
    const connection = el("p", { class: "hint", role: "status" });
    const paint = (current) => {
      const p = current.progress || {};
      const finished = (p.done || 0) + (p.failed || 0) + (p.skipped || 0);
      const text = [
        progress(current),
        p.nodes_total &&
          t("节点 {0} / {1}", p.nodes_done || 0, p.nodes_total),
      ]
        .filter(Boolean)
        .join(" · ");
      if (label.textContent !== statusName(current.state) + text)
        label.replaceChildren(badge(current.state), el("span", {}, text));
      big.textContent = p.total
        ? Math.floor((100 * finished) / p.total) + "%"
        : t("准备中");
      bar.max = Math.max(1, p.total || 0);
      if (p.total) bar.value = finished;
      else bar.removeAttribute("value");
    };
    paint(status);
    let timer;
    async function refresh() {
      try {
        const current = await api(path, { signal });
        if (signal.aborted) return;
        if (terminal(current.state)) {
          reload();
          return;
        }
        paint(current);
        connection.textContent = "";
      } catch (error) {
        if (signal.aborted) return;
        if ([403, 404].includes(error.status)) {
          reload();
          return;
        }
        connection.textContent = t("连接中断，正在重试…");
      }
      timer = setTimeout(refresh, 2500);
    }
    timer = setTimeout(refresh, 2000);
    signal.addEventListener("abort", () => clearTimeout(timer), { once: true });
    return [
      head(
        t("任务进度"),
        taskName(status) + " · " + shortDate(status.created_at),
        ...actions,
      ),
      panel(
        null,
        sectionHead([t("执行进度"), "activity", "violet"]),
        el(
          "div",
          { class: "progress-box" },
          el("div", { class: "progress-numbers" }, big, label),
          bar,
          connection,
        ),
      ),
    ];
  }
  const result = await api(path + "/result", { signal });
  const keys = result.node_order || [],
    all = result.measurements || [],
    failed = new Set(
      all
        .filter((m) => ["failed", "timeout"].includes(m.status))
        .map((m) => m.node_id),
    );
  const okCount = all.filter((m) => m.status === "success").length;
  const single = keys.length === 1 && result.backends?.length === 1;
  const speeds = single
    ? all.filter((m) =>
        ["bandwidth.download", "bandwidth.upload"].includes(m.item_id),
      )
    : [];
  const stamp = (result.created_at || status.created_at || "")
    .slice(0, 19)
    .replace(/:/g, "-")
    .replace("T", "_");
  const filename = [t("汐音"), t("检测报告"), stamp].filter(Boolean).join("-");
  const downloadPath = "/v1/reports/" + enc(number);
  const png = el(
    "a",
    {
      class: "secondary btn-sm",
      href: downloadPath + "/image.png",
      download: filename + ".png",
    },
    icon("image"),
    t("下载 PNG"),
  );
  const copyImgBtn = btn(
    t("复制图片"),
    () => copyPNG(png.href),
    "secondary btn-sm",
    "copy",
  );
  const json = el(
    "a",
    {
      href: downloadPath + "/data.json",
      download: filename + ".json",
      class: "secondary btn-sm",
    },
    icon("code"),
    t("下载 JSON"),
  );
  const image = el("img", {
    src: png.href,
    alt: t("节点检测报告图"),
    class: "result-image",
    decoding: "async",
  });
  const imageIssue = el(
    "div",
    { class: "image-issue", hidden: true },
    note(t("报告图未载入，明细见下方。"), "warn"),
    btn(
      t("重新载入"),
      () => {
        image.src = png.href;
      },
      "secondary",
      "refresh",
    ),
  );
  image.addEventListener("error", () => {
    image.hidden = true;
    imageIssue.hidden = false;
  });
  image.addEventListener("load", () => {
    image.hidden = false;
    imageIssue.hidden = true;
  });
  const fullSize = el(
    "a",
    {
      href: png.href,
      target: "_blank",
      rel: "noopener",
      class: "result-image-link",
      "aria-label": t("查看报告原图"),
      title: t("点击放大查看原图"),
      onclick: (e) => {
        if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0)
          return;
        e.preventDefault();
        openLightbox({
          getSrc: () => png.href,
          getDownload: () => png.download,
          count: 1,
          getPage: () => 1,
          setPage: () => {},
        });
      },
    },
    image,
    el("span", { class: "zoom-hint", "aria-hidden": "true" }, icon("zoom"), t("点击放大")),
  );
  const compareBox = el("div", {});
  const disclosure = el(
    "details",
    {},
    el("summary", {}, t("与历史任务比较")),
    compareBox,
  );
  disclosure.addEventListener("toggle", async () => {
    if (!disclosure.open || compareBox.childNodes.length) return;
    try {
      compareBox.append(await comparison(result, signal));
    } catch (e) {
      if (!signal.aborted) compareBox.append(note(e.message, "bad"));
    }
  });
  actions.push(
    btn(
      t("按原条件复测"),
      async () => {
        const p = await post(path + "/retest-preview");
        openBookmark("draft", p.draft_number);
      },
      "primary",
      "refresh",
    ),
  );
  const canvas = el("div", { class: "sheet-canvas" }, fullSize, imageIssue);
  const rate = all.length ? Math.round((100 * okCount) / all.length) : 0;
  const rateTone = !all.length
    ? ""
    : rate >= 80
      ? "ok"
      : rate >= 50
        ? "warn"
        : "bad";
  const rateColor = !all.length
    ? "slate"
    : rate >= 80
      ? "green"
      : rate >= 50
        ? "orange"
        : "red";

  const backendPanel =
    result.backend_runs?.length > 0 &&
    panel(
      null,
      sectionHead([t("各后端执行情况"), "server", "green"]),
      table(
        [t("后端"), t("状态"), t("执行次数"), t("失败原因")],
        result.backend_runs.map((run) => [
          backendLabel(result, run.backend_id),
          badge(run.state),
          run.attempt,
          run.failure?.message || run.failure?.code || "—",
        ]),
        { nowrap: [0, 1, 2] },
      ),
    );

  const infoPanel = panel(
    null,
    sectionHead([t("报告信息"), "info", "slate"]),
    el(
      "dl",
      { class: "kv" },
      el("dt", {}, t("提交时间")),
      el("dd", {}, shortDate(result.created_at || status.created_at)),
      el("dt", {}, t("最近更新")),
      el("dd", {}, shortDate(status.updated_at)),
      result.measurements?.[0]?.tested_at && [
        el("dt", {}, t("采样时间")),
        el("dd", {}, shortDate(result.measurements[0].tested_at)),
      ],
      el("dt", {}, t("执行后端")),
      el(
        "dd",
        {},
        (result.backends || []).map((b) => backendLabel(result, b)).join("、") ||
          "—",
      ),
      el("dt", {}, t("资源空间")),
      el("dd", {}, groupLabel(result.group_id || "")),
    ),
    disclosure,
  );

  return [
    head(
      t("检测报告"),
      [
        badge(status.state),
        ...withFlags(
          (single && result.node_names?.[keys[0]]
            ? result.node_names[keys[0]] + " · "
            : "") +
            taskName(status) +
            " · " +
            shortDate(result.created_at || status.created_at),
        ),
      ],
      ...actions,
    ),
    el(
      "div",
      { class: "stats" },
      stat(t("测试节点"), keys.length, null, { icon: "layers", color: "blue" }),
      stat(
        t("成功率"),
        el("span", {}, rate, el("small", {}, "%")),
        okCount + " / " + all.length,
        {
          icon: "ok",
          color: rateColor,
          tone: rateTone,
          progress: all.length ? rate : undefined,
        },
      ),
      stat(t("含失败项的节点"), failed.size, null, {
        icon: "alert",
        color: failed.size ? "red" : "slate",
        tone: failed.size ? "bad" : "",
      }),
      stat(t("执行后端"), (result.backends || []).length, null, {
        icon: "server",
        color: "violet",
      }),
    ),
    status.failure &&
      note(t(status.failure.message || status.failure.code), "bad"),
    el(
      "section",
      { class: "result-sheet", "aria-label": t("报告图") },
      el(
        "div",
        { class: "sheet-bar" },
        el(
          "h2",
          {},
          chipIcon(speeds.length ? "zap" : "image", speeds.length ? "cyan" : "violet"),
          speeds.length ? t("测速结果") : t("报告图"),
        ),
        el(
          "div",
          { class: "actions" },
          copyImgBtn,
          png,
          json,
        ),
      ),
      speeds.length
        ? el("div", { class: "speed-readouts" }, speeds.map(speedReadout))
        : canvas,
      speeds.length
        ? el(
            "details",
            { class: "sheet-expand" },
            el("summary", {}, icon("image"), t("查看完整报告图")),
            canvas,
          )
        : null,
    ),
    measurements(result),
    backendPanel
      ? el("div", { class: "report-meta-grid" }, backendPanel, infoPanel)
      : infoPanel,
  ];
}
