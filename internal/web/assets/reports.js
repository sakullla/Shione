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
} from "./ui.js";
function taskName(t) {
  if (t.title) return t.title;
  const items = t.item_labels || [];
  if (!items.length) return "节点检测";
  return items.length === 1
    ? items[0]
    : items[0] + "等 " + items.length + " 项检测";
}
function historyRows(data) {
  return el(
    "div",
    { class: "task-list" },
    data.map((t) => {
      const nodes = t.progress?.nodes_total;
      return el(
        "a",
        { class: "task-row", href: "?report=" + t.report_number },
        el(
          "span",
          { class: "task-summary" },
          el("strong", {}, taskName(t)),
          el(
            "small",
            {},
            [
              shortDate(t.created_at || t.updated_at),
              nodes && nodes + " 个节点",
            ]
              .filter(Boolean)
              .join(" · "),
          ),
        ),
        badge(t.state),
        el("span", { class: "task-count" }, progress(t)),
        el("span", { class: "task-arrow", "aria-hidden": "true" }, "›"),
      );
    }),
  );
}
function progress(t) {
  const p = t.progress || {};
  if (!p.total) return terminal(t.state) ? "无检测记录" : "等待执行";
  const done = (p.done || 0) + (p.failed || 0) + (p.skipped || 0);
  return done + " / " + p.total + " 项";
}
export async function history(signal) {
  const { tasks } = await api("/v1/tasks" + groupQuery(), { signal });
  const rows = tasks || [];
  const heading = head(
    "任务历史",
    groupLabel(state.group),
    link("新建测试", "new", "primary"),
  );
  if (!rows.length)
    return [heading, panel(null, empty("这个空间还没有测试记录。"))];
  const query = input("history-search", "search", "", {
    placeholder: "搜索检测名称或日期",
  });
  const filter = select("task-state", [
    ["", "全部状态"],
    ["active", "进行中"],
    ["completed", "已完成"],
    ["partial", "部分完成"],
    ["failed", "失败"],
    ["canceled", "已取消"],
  ]);
  const list = el("div", {});
  let limit = 20;
  function draw() {
    const term = query.value.trim().toLocaleLowerCase();
    const hits = rows.filter(
      (t) =>
        (!filter.value ||
          (filter.value === "active"
            ? !terminal(t.state)
            : t.state === filter.value)) &&
        [taskName(t), ...(t.item_labels || []), shortDate(t.created_at)]
          .join(" ")
          .toLocaleLowerCase()
          .includes(term),
    );
    list.replaceChildren(
      hits.length
        ? historyRows(hits.slice(0, limit))
        : empty("没有符合条件的测试。"),
    );
    if (hits.length > limit)
      list.append(
        btn("显示更多测试", () => {
          limit += 20;
          draw();
        }),
      );
    if (!hits.length)
      list.append(
        btn("清除筛选", () => {
          query.value = "";
          filter.value = "";
          reset();
          query.focus();
        }),
      );
  }
  function reset() {
    limit = 20;
    draw();
  }
  query.addEventListener("input", reset);
  filter.addEventListener("change", reset);
  draw();
  return [
    heading,
    panel(
      null,
      el(
        "div",
        { class: "filters" },
        field("搜索任务", query),
        field("任务状态", filter),
      ),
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
                  b.kind === "local" ? "本机执行" : "远端执行",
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
    members.length > 0 &&
      panel(
        "群成员用量",
        table(
          ["成员", "任务数", "下载", "上传"],
          members.map(([id, v], index) => [
            u.member_names?.[id] || (id === state.account.id ? "我" : "成员 " + (index + 1)),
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
                  (r.backends || []).length + " 个执行位置",
                ].join(" · "),
                el("a", {class:"secondary", href:"?rule="+r.number}, "使用规则"),
              ),
            ),
          )
        : empty("在新建测试的确认页可以保存筛选、检测项目和后端为规则。"),
    ),
  ];
}
const labels = (r) =>
  new Map((r.selection?.offered || []).map((i) => [i.id, i.label || i.id]));
const backendLabel = (r, id) =>
  r.backend_names?.[id] ||
  (id === "local"
    ? "本机"
    : "执行位置 " + Math.max(1, (r.backends || []).indexOf(id) + 1));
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
          name: r.node_names?.[id] || "节点 " + (index + 1),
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
      const icon = el("span", {
        class: "region-flag",
        role: "img",
        "aria-label": String.fromCharCode(65 + a, 65 + b),
      });
      icon.style.backgroundPosition = -b * 20 + "px " + -a * 15 + "px";
      return icon;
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
function reason(m) {
  return m.message || "";
}
function measurements(r) {
  const all = observations(r),
    holder = el("div", {}),
    search = input("search", "search", "", { placeholder: "按名称搜索" });
  const where = select("where", [
    ["", "所有后端"],
    ...(r.backends || []).map((b) => [b, backendLabel(r, b)]),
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
              el("span", {}, ...withFlags(m.name)),
              backendLabel(r, m.backend_id),
              m.label,
              el(
                "span",
                { class: "metric-value" },
                ...withFlags(formatValue(m)),
              ),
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
      r.node_names?.[m.node_id] || "未命名节点",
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
      shortDate(t.created_at || t.updated_at) + " · " + taskName(t),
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
            (result.backends || [])
              .map((id) => backendLabel(result, id))
              .join("、") +
            "；对照后端：" +
            (other.backends || [])
              .map((id) => backendLabel(other, id))
              .join("、") +
            "。本次选项：" +
            (result.selected_items || [])
              .map((id) => labels(result).get(id) || "扩展检测")
              .join("、") +
            "；对照选项：" +
            (other.selected_items || [])
              .map((id) => labels(other).get(id) || "扩展检测")
              .join("、") +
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
function speedReadout(m) {
  const upload = m.item_id === "bandwidth.upload";
  const valid =
    m.status === "success" && m.has_value && Number.isFinite(m.value);
  const samples = valid ? m.samples || [] : [];
  const peak = samples.reduce((p, s) => Math.max(p, s.value), 0);
  let previous = 0;
  const bars = samples.map((s) => {
    const width = Math.max(0, s.offset - previous);
    previous = s.offset;
    const b = el("i", {
      title:
        (s.offset / 1e9).toFixed(2) + " 秒 · " + numeric(s.value) + " Mbps",
    });
    b.style.flexGrow = String(width);
    b.style.height =
      (peak && s.value > 0 ? Math.max(3, (100 * s.value) / peak) : 0) + "%";
    if (s.value > 0) b.className = "sample-value";
    return b;
  });
  return el(
    "div",
    { class: "speed-readout" + (upload ? " upload" : "") },
    el("h3", {}, upload ? "↑ 上传" : "↓ 下载"),
    el(
      "div",
      { class: "speed-value" },
      valid ? m.value.toFixed(2) : statusName(m.status),
      valid && el("small", {}, "Mbps"),
    ),
    samples.length
      ? el("div", { class: "speed-windows", "aria-label": "分段速率" }, bars)
      : null,
    el(
      "small",
      {},
      samples.length ? "峰值 " + peak.toFixed(2) + " Mbps" : "无速率样本",
    ),
  );
}
export async function detail(id, status, signal, number) {
  const path = "/v1/tasks/" + enc(id);
  const live = !terminal(status.state);
  const actions = [link("返回历史", "history")];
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
    const label = el("div", { class: "row", role: "status" });
    const bar = el("progress", { class: "bar", "aria-label": "检测进度" });
    const connection = el("p", { class: "hint", role: "status" });
    const paint = (current) => {
      const p = current.progress || {};
      const finished = (p.done || 0) + (p.failed || 0) + (p.skipped || 0);
      const text = [
        progress(current),
        p.nodes_total &&
          "已收齐 " + (p.nodes_done || 0) + " / " + p.nodes_total + " 个节点",
      ]
        .filter(Boolean)
        .join(" · ");
      if (label.textContent !== statusName(current.state) + text)
        label.replaceChildren(badge(current.state), el("span", {}, text));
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
        connection.textContent = "进度更新暂时中断，正在重新连接。";
      }
      timer = setTimeout(refresh, 2500);
    }
    timer = setTimeout(refresh, 2000);
    signal.addEventListener("abort", () => clearTimeout(timer), { once: true });
    return [
      head(
        "任务进度",
        taskName(status) + " · " + shortDate(status.created_at),
        ...actions,
      ),
      panel("执行进度", label, bar, connection),
    ];
  }
  const result = await api(path + "/result", { signal });
  const keys = result.node_order || [],
    failed = new Set(
      (result.measurements || [])
        .filter((m) => ["failed", "timeout"].includes(m.status))
        .map((m) => m.node_id),
    );
  const count = Math.max(1, Math.ceil(keys.length / 50));
  const single = keys.length === 1 && result.backends?.length === 1;
  const speeds = single
    ? (result.measurements || []).filter((m) =>
        ["bandwidth.download", "bandwidth.upload"].includes(m.item_id),
      )
    : [];
  const selected = select(
    "page",
    Array.from({ length: count }, (_, i) => [
      String(i + 1),
      "图片第 " + (i + 1) + " 页",
    ]),
  );
  const stamp = (result.created_at || status.created_at || "")
    .slice(0, 19)
    .replace(/:/g, "-")
    .replace("T", "_");
  const filename = ["汐音", "检测报告", stamp].filter(Boolean).join("-");
  const downloadPath = "/v1/reports/" + enc(number);
  const png = el(
    "a",
    {
      class: "secondary",
      href: downloadPath + "/image.png?page=1&page_size=50",
      download: filename + "-1.png",
    },
    "下载 PNG",
  );
  const image = el("img", {
    src: png.href,
    alt: "第 1 页节点检测报告，逐项读数可在下方测量明细中查看",
    class: "result-image",
  });
  const imageIssue = el(
    "div",
    { class: "image-issue", hidden: true },
    note("报告图暂时未载入，检测明细仍可在下方查看。"),
    btn("重新载入报告图", () => {
      image.src = png.href;
    }),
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
      "aria-label": "查看报告原图",
    },
    image,
  );
  selected.onchange = () => {
    png.href =
      downloadPath + "/image.png?page=" + selected.value + "&page_size=50";
    png.download = filename + "-" + selected.value + ".png";
    fullSize.href = png.href;
    image.src = png.href;
    image.alt = "第 " + selected.value + " 页节点检测报告";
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
  actions.unshift(
    btn(
      "按原条件复测",
      async () => {
        const p = await post(path + "/retest-preview");
        openBookmark("draft", p.draft_number);
      },
      "primary",
    ),
  );
  return [
    head(
      "检测报告",
      withFlags(
        (single && result.node_names?.[keys[0]]
          ? result.node_names[keys[0]] + " · "
          : "") +
          taskName(status) +
          " · " +
          shortDate(result.created_at || status.created_at),
      ),
      ...actions,
    ),
    el(
      "section",
      { class: "result-sheet", "aria-label": "节点检测图" },
      speeds.length
        ? el("div", { class: "speed-readouts" }, speeds.map(speedReadout))
        : [fullSize, imageIssue],
      speeds.length
        ? el(
            "details",
            { class: "sheet-expand" },
            el("summary", {}, "查看完整报告图"),
            fullSize,
            imageIssue,
          )
        : null,
      el(
        "div",
        { class: "actions" },
        count > 1 && field("报告页", selected),
        png,
      ),
    ),
    el(
      "div",
      { class: "stats" },
      stat("测试节点", keys.length),
      stat("含失败项的节点", failed.size),
      stat("执行后端", (result.backends || []).length),
    ),
    status.failure && note(status.failure.message || status.failure.code),
    measurements(result),
    result.backend_runs?.length > 0 &&
      panel(
        "各后端执行情况",
        table(
          ["后端", "状态", "执行次数", "失败原因"],
          result.backend_runs.map((run) => [
            backendLabel(result, run.backend_id),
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
        el(
          "a",
          {
            href: downloadPath + "/data.json",
            download: filename + ".json",
            class: "secondary",
          },
          "下载 JSON",
        ),
      ),
      disclosure,
    ),
  ];
}
