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
  route,
  reload,
} from "./ui.js";
function historyRows(data) {
  return table(
    ["任务", "状态", "执行进度", "更新时间"],
    data.map((t) => [
      link(t.task_id, "task/" + enc(t.task_id), "chip-link"),
      badge(t.state),
      progress(t),
      shortDate(t.updated_at),
    ]),
  );
}
function progress(t) {
  const p = t.progress || {};
  return (
    Number(p.done || 0) +
    Number(p.failed || 0) +
    Number(p.skipped || 0) +
    " / " +
    Number(p.total || 0)
  );
}
export async function history(signal) {
  const { tasks } = await api("/v1/tasks" + groupQuery(), { signal });
  const rows = tasks || [];
  return [
    head(
      "任务历史",
      groupLabel(state.group),
      link("新建测试", "new", "primary"),
    ),
    panel(
      null,
      rows.length ? historyRows(rows) : empty("这个空间还没有测试记录。"),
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
    el("p", { class: "subtitle" }, groupLabel(state.group)),
    el("h1", {}, "检测工作台"),
    link("＋ 新建测试", "new", "primary"),
  );
  return [
    hero,
    el(
      "div",
      { class: "stats" },
      stat(
        "执行中",
        tasks.status === "fulfilled"
          ? rows.filter((t) => !terminal(t.state)).length
          : "—",
        "当前空间",
      ),
      stat(
        "累计测速流量",
        data
          ? bytes(
              (data.used?.download_bytes || 0) + (data.used?.upload_bytes || 0),
            )
          : "—",
        data?.period ? data.period + " · UTC" : "本计量周期",
      ),
      stat(
        "在线后端",
        backends.status === "fulfilled"
          ? bs.filter((b) => b.state === "online").length
          : "—",
        "执行位置",
      ),
    ),
    panel(
      null,
      el(
        "div",
        { class: "section-head" },
        el("h2", {}, "近期任务"),
        link("查看全部 →", "history", "chip-link"),
      ),
      tasks.status === "rejected"
        ? note(tasks.reason.message)
        : rows.length
          ? historyRows(rows.slice(0, 6))
          : empty("还没有测试。添加订阅或节点配置，开始首次检测。"),
    ),
    panel(
      null,
      el("div", { class: "section-head" }, el("h2", {}, "测试后端")),
      backends.status === "rejected"
        ? note(backends.reason.message)
        : bs.length
          ? el(
              "div",
              { class: "list" },
              bs.map((b) =>
                listRow(
                  b.name || b.id,
                  b.kind === "local" ? "本机执行" : b.id,
                  badge(b.state),
                ),
              ),
            )
          : empty("当前空间还没有分配后端。"),
    ),
  ];
}
export async function usagePage(signal) {
  const u = await api("/v1/usage" + groupQuery(), { signal });
  const rows = ["tasks", "download_bytes", "upload_bytes"].map((k, i) => {
    const format = (n) =>
      k === "tasks" ? (n === -1 ? "不限" : (n ?? "未知")) : bytes(n);
    return [
      ["任务数", "下载流量", "上传流量"][i],
      format(u.limits?.[k]),
      format(u.used?.[k]),
      format(u.reserved?.[k]),
      format(u.remaining?.[k]),
    ];
  });
  const members = Object.entries(u.members || {});
  return [
    head("资源用量", groupLabel(state.group)),
    panel(
      "当期额度",
      el("p", { class: "muted" }, u.period + " · UTC 月度周期"),
      table(["资源", "额度", "已用", "已预留", "可用"], rows),
      u.legacy_unknown ? note("升级前的历史用量未知。") : null,
      u.pending_reconciliation
        ? note("有执行用量待核对，相应预留将在后端回报后结算。")
        : null,
    ),
    members.length &&
      panel(
        "群成员用量",
        table(
          ["成员", "任务数", "下载", "上传"],
          members.map(([id, v]) => [
            id,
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
    head("常用规则", groupLabel(state.group)),
    panel(
      null,
      rules?.length
        ? el(
            "div",
            { class: "list" },
            rules.map((r) =>
              listRow(
                r.name,
                [
                  r.items?.length + " 项检测",
                  (r.backends || []).join("、"),
                ].join(" · "),
                link("使用规则", "rule/" + enc(r.id)),
              ),
            ),
          )
        : empty("在新建测试的确认页可以保存筛选、检测项目和后端为规则。"),
    ),
  ];
}
const labels = (r) =>
  new Map((r.selection?.offered || []).map((i) => [i.id, i.label || i.id]));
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
  for (const id of r.node_order || []) {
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
          name: r.node_names?.[id] || id,
          label: names.get(item) || item,
        });
      }
  }
  return out;
}
function numeric(v) {
  return Number.isFinite(v) ? Number(v.toFixed(3)).toString() : "—";
}
function formatValue(m) {
  if (m.has_value) return numeric(m.value) + (m.unit ? " " + m.unit : "");
  if (m.has_text) return m.text;
  return "—";
}
function reason(m) {
  return [m.failure_owner, m.message].filter(Boolean).join(" · ");
}
function measurements(r) {
  const all = observations(r),
    holder = el("div", {}),
    search = input("search", "search", "", { placeholder: "按名称搜索" });
  const where = select("where", [
    ["", "所有后端"],
    ...(r.backends || []).map((b) => [b, b]),
  ]);
  const failure = select("failure", [
    ["", "已选项目"],
    ["any", "全部项目"],
    ["unselected", "未选"],
    ...Array.from(
      new Set(all.flatMap((m) => (m.failure_owner ? [m.failure_owner] : []))),
    ).map((o) => [o, "失败归属 · " + o]),
    ["failed", "执行失败"],
    ["timeout", "超时"],
    ["restricted", "受限"],
    ["missing", "无结果"],
  ]);
  const metric = select("metric", [["", "全部指标"], ...labels(r).entries()]);
  const order = select("order", [
    ["original", "提交顺序"],
    ["name", "节点名称"],
    ["asc", "数值升序"],
    ["desc", "数值降序"],
  ]);
  let page = 0;
  function redraw() {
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
    holder.replaceChildren(
      slice.length
        ? table(
            ["节点", "后端", "指标", "结果", "状态", "原因"],
            slice.map((m) => [
              m.name,
              m.backend_id,
              m.label,
              el("span", { class: "metric-value" }, formatValue(m)),
              badge(m.status),
              reason(m) || "—",
            ]),
          )
        : empty("没有符合条件的观测。"),
    );
    if (last) {
      const lastBtn = btn("上一页", () => {
          page--;
          redraw();
        }),
        next = btn("下一页", () => {
          page++;
          redraw();
        });
      lastBtn.disabled = page === 0;
      next.disabled = page === last;
      holder.append(
        el(
          "div",
          { class: "actions" },
          lastBtn,
          el("small", {}, page + 1 + " / " + (last + 1)),
          next,
        ),
      );
    }
  }
  for (const n of [search, where, failure, metric, order])
    n.addEventListener("input", () => {
      page = 0;
      redraw();
    });
  redraw();
  return panel(
    "节点观测",
    el(
      "div",
      { class: "filters" },
      field("节点", search),
      field("执行位置", where),
      field("指标", metric),
      field("显示", failure),
      field("排序", order),
    ),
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
      r.node_names?.[m.node_id] || m.node_id,
      m.backend_id,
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
        ? "节点无法唯一匹配"
        : !n
          ? "对照任务无此后端或项目"
          : !compatible
            ? "单位不同"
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
        "对照任务独有或无法匹配",
      );
  return rows;
}
async function comparison(result, signal) {
  const query = result.group_id ? "?group_id=" + enc(result.group_id) : "";
  const { tasks } = await api("/v1/tasks" + query, { signal });
  const options = (tasks || []).filter(
    (x) => x.task_id !== result.task_id && terminal(x.state),
  );
  if (!options.length) return note("当前空间暂无其他可比较的已结束任务。");
  const selectTask = select(
    "task",
    options.map((t) => [
      t.task_id,
      shortDate(t.updated_at) + " · " + t.task_id,
    ]),
  );
  const view = el("div", {});
  return el(
    "div",
    { class: "flow" },
    field("对照任务", selectTask),
    btn("比较两次测量", async () => {
      const other = await api(
        "/v1/tasks/" + enc(selectTask.value) + "/result",
        { signal },
      );
      const rows = compareReports(result, other);
      view.replaceChildren(
        note(
          "本次后端：" +
            (result.backends || []).join("、") +
            "；对照后端：" +
            (other.backends || []).join("、") +
            "。本次选项：" +
            (result.selected_items || []).join("、") +
            "；对照选项：" +
            (other.selected_items || []).join("、") +
            "。",
        ),
        rows.length
          ? table(
              [
                "节点",
                "后端",
                "项目",
                "当前任务",
                "对照任务",
                "差值（对照−当前）",
              ],
              rows,
            )
          : empty("这两项任务均无测量。"),
      );
    }),
    view,
  );
}
export async function detail(id, signal) {
  const path = "/v1/tasks/" + enc(id);
  const status = await api(path, { signal });
  const live = !terminal(status.state);
  const info = panel(
    "执行进度",
    el(
      "div",
      { class: "row" },
      badge(status.state),
      el("span", {}, progress(status)),
    ),
    el("progress", {
      class: "bar",
      max: Math.max(1, status.progress?.total || 0),
      value:
        (status.progress?.done || 0) +
        (status.progress?.failed || 0) +
        (status.progress?.skipped || 0),
    }),
    status.failure && note(status.failure.message || status.failure.code),
  );
  const actions = [link("返回历史", "history"), btn("刷新", reload)];
  if (live && !["canceling", "cancelling"].includes(status.state))
    actions.push(
      btn(
        "取消任务",
        async () => {
          if (
            window.confirm("停止这项任务？已完成的测量和实际用量将被保留。")
          ) {
            await post(path + "/cancel");
            reload();
          }
        },
        "danger",
      ),
    );
  if (live) {
    const timer = setTimeout(() => {
      if (!signal.aborted) reload();
    }, 3500);
    signal.addEventListener("abort", () => clearTimeout(timer), { once: true });
    return [head("任务进度", id, ...actions), info];
  }
  const result = await api(path + "/result", { signal });
  const keys = result.node_order || [],
    failed = new Set(
      (result.measurements || [])
        .filter((m) => ["failed", "timeout"].includes(m.status))
        .map((m) => m.node_id),
    );
  const count = Math.max(1, Math.ceil(keys.length / 20));
  const selected = select(
    "page",
    Array.from({ length: count }, (_, i) => [
      String(i + 1),
      "图片第 " + (i + 1) + " 页",
    ]),
  );
  const png = el(
    "a",
    {
      class: "secondary",
      href: path + "/report.png?page=1&page_size=20",
      download: id + "-1.png",
    },
    "下载 PNG",
  );
  selected.onchange = () => {
    png.href = path + "/report.png?page=" + selected.value + "&page_size=20";
    png.download = id + "-" + selected.value + ".png";
  };
  const compareBox = el("div", {});
  const disclosure = el(
    "details",
    {},
    el("summary", {}, "与历史任务比较"),
    compareBox,
  );
  disclosure.addEventListener("toggle", async () => {
    if (!disclosure.open || compareBox.childNodes.length) return;
    try {
      compareBox.append(await comparison(result, signal));
    } catch (e) {
      if (!signal.aborted) compareBox.append(note(e.message));
    }
  });
  return [
    head("检测报告", id, ...actions),
    el(
      "div",
      { class: "stats" },
      stat("测试节点", keys.length),
      stat("含失败项的节点", failed.size),
      stat("执行后端", (result.backends || []).length),
    ),
    info,
    result.backend_runs?.length &&
      panel(
        "各后端执行情况",
        table(
          ["后端", "状态", "执行次数", "失败原因"],
          result.backend_runs.map((run) => [
            run.backend_id,
            badge(run.state),
            run.attempt,
            run.failure?.message || run.failure?.code || "—",
          ]),
        ),
      ),
    panel(
      "报告操作",
      el(
        "p",
        { class: "muted" },
        "提交于 " +
          shortDate(result.created_at || status.created_at) +
          " · 最近状态 " +
          shortDate(status.updated_at) +
          (result.measurements?.[0]?.tested_at
            ? " · 采样 " + shortDate(result.measurements[0].tested_at)
            : ""),
      ),
      el(
        "div",
        { class: "actions" },
        btn(
          "按原条件复测",
          async () => {
            const p = await post(path + "/retest-preview");
            route("draft/" + enc(p.draft_id));
          },
          "primary",
        ),
        el(
          "a",
          {
            href: path + "/result",
            download: id + ".json",
            class: "secondary",
          },
          "下载 JSON",
        ),
        png,
        count > 1 && field("报告页", selected),
      ),
      disclosure,
    ),
    measurements(result),
  ];
}
