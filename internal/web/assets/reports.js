import {
  api,
  post,
  del,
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
  route,
  reload,
  show,
  icon,
  chipIcon,
  tone,
  stateIcon,
  sectionHead,
  friendlyMessage,
  confirmDialog,
  retentionLabel,
  put,
  form,
  submit,
  limitsFields,
  limitsFromForm,
  copyText,
  check,
  fieldError,
  clearFieldErrors,
  openModal,
  split,
  t,
  lang,
} from "./ui.js";
import { itemLabel } from "./i18n.js";
import { launchWorkbench } from "./wizard.js";
function taskName(t0) {
  if (t0.title) return itemLabel(t0.title);
  const items = t0.item_labels || [];
  if (!items.length) return t("节点检测");
  return items.length === 1
    ? itemLabel(items[0])
    : t("{0}等 {1} 项检测", itemLabel(items[0]), items.length);
}
// taskSource names where a task's nodes came from (saved rule, subscription,
// pasted links or an uploaded file). The server never sends the
// subscription address itself, only its kind and a safe label.
const sourceKinds = {
  subscription_url: "订阅链接",
  share_links: "节点分享链接",
  native_yaml: "YAML 配置",
  clash_meta: "Clash 配置",
  base64_file: "Base64 节点列表",
  auto: "粘贴或上传的内容",
};
function taskSource(t0) {
  const kind = t0?.source_kind || "";
  const label = String(t0?.source_label || "").trim();
  if (!kind) return "";
  if (kind === "rule") return label ? t("规则「{0}」", label) : t("已保存的规则");
  const name = sourceKinds[kind] ? t(sourceKinds[kind]) : kind;
  return label ? name + " · " + label : name;
}
function historyRows(
  data,
  { onDelete, selectable = false, selectedIds = null, onToggleSelect = null } = {},
) {
  return el(
    "div",
    { class: "task-list" },
    data.map((task) => {
      const p = task.progress || {};
      const nodes = p.nodes_total;
      const isDone = terminal(task.state);
      const canDel = onDelete && isDone;
      const delLabel = t("删除「{0}」", taskName(task));
      const delBtn =
        canDel &&
        el(
          "button",
          {
            type: "button",
            class: "icon-button row-delete",
            "aria-label": delLabel,
            title: delLabel,
            onclick: async (e) => {
              e.preventDefault();
              e.stopPropagation();
              await onDelete(task);
            },
          },
          icon("trash"),
        );
      const checkBox =
        selectable &&
        el(
          "label",
          {
            class: "batch-check",
            onclick: (e) => e.stopPropagation(),
          },
          el("input", {
            type: "checkbox",
            checked: Boolean(isDone && selectedIds?.has(task.task_id)),
            disabled: !isDone,
            "aria-label": t("选择「{0}」", taskName(task)),
            onchange: (e) => {
              e.stopPropagation();
              onToggleSelect?.(task.task_id, e.currentTarget.checked);
            },
          }),
        );
      const breakdown =
        p.total > 0 && (p.done > 0 || p.failed > 0 || p.skipped > 0)
          ? el(
              "span",
              { class: "task-breakdown" },
              p.done > 0 && el("span", { class: "ok" }, t("通过 {0}", p.done)),
              p.failed > 0 && el("span", { class: "bad" }, t("失败 {0}", p.failed)),
              p.skipped > 0 && el("span", { class: "muted" }, t("跳过 {0}", p.skipped)),
            )
          : null;
      return el(
        "div",
        { class: "task-row-wrap" },
        checkBox,
        el(
          "a",
          { class: "task-row", href: "?report=" + task.report_number },
          chipIcon(stateIcon(task.state), tone(task.state)),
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
            breakdown,
          ),
          badge(task.state),
          el("span", { class: "task-count" }, progress(task)),
          el(
            "span",
            { class: "task-arrow", "aria-hidden": "true" },
            icon("chevron"),
          ),
        ),
        delBtn,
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
  let rows = tasks || [];
  const selectedIds = new Set();
  const retentionNote =
    state.system && !state.group
      ? el(
          "span",
          { class: "chip" + (state.system.retention_days === 0 ? " warn" : "") },
          icon("shield"),
          retentionLabel(state.system.retention_days),
        )
      : null;
  const clearBtn = btn(
    t("清空历史"),
    async () => {
      if (
        !(await confirmDialog({
          title: t("清空已完成的历史记录"),
          message: t(
            "将永久删除「{0}」中全部已完成的测试记录（月度用量统计会保留），确认继续？",
            groupLabel(state.group),
          ),
          confirmText: t("确认清空"),
          danger: true,
        }))
      )
        return;
      const res = await post("/v1/tasks/clear" + groupQuery());
      show(t("已清理 {0} 条历史记录。", res.deleted || 0));
      reload();
    },
    "ghost",
    "trash",
  );
  const syncClearBtn = () => {
    clearBtn.hidden = !rows.some((x) => terminal(x.state));
  };
  syncClearBtn();
  const heading = head(
    t("任务历史"),
    [icon("layers"), groupLabel(state.group), retentionNote].filter(Boolean),
    clearBtn,
    link(t("新建测试"), "new", "primary", "new"),
  );
  if (!rows.length)
    return [
      heading,
      state.system?.retention_days === 0 &&
        !state.group &&
        note(t("当前实例已启用全局零存留模式，已完成的测试记录不会保存在历史列表中。"), "plain"),
      panel(
        null,
        empty(t("还没有测试记录。"), link(t("开始首次检测"), "new", "primary")),
      ),
    ];
  const query = input("history-search", "search", "", {
    placeholder: t("名称、项目或日期"),
  });
  let activeState = "";
  let visibleSlice = [];
  const pillBar = el("div", {
    class: "filter-pills",
    role: "group",
    "aria-label": t("任务状态"),
  });
  function renderPills() {
    const count = (fn) => rows.filter(fn).length;
    const statesList = [
      ["", t("全部状态"), rows.length],
      ["active", t("进行中"), count((x) => !terminal(x.state))],
      ["completed", t("已完成"), count((x) => x.state === "completed")],
      ["partial", t("部分完成"), count((x) => x.state === "partial")],
      ["failed", t("失败"), count((x) => x.state === "failed")],
      ["canceled", t("已取消"), count((x) => x.state === "canceled")],
    ];
    if (
      activeState &&
      !statesList.some(([val, , n]) => val === activeState && n > 0)
    ) {
      activeState = "";
    }
    pillBar.replaceChildren(
      ...statesList
        .filter(([val, , n]) => val === "" || n > 0)
        .map(([val, label, n]) =>
          el(
            "button",
            {
              type: "button",
              class: "filter-pill",
              "aria-pressed": String(val === activeState),
              onclick: () => {
                activeState = val;
                renderPills();
                reset();
              },
            },
            label,
            el("span", { class: "pill-count" }, n),
          ),
        ),
    );
  }
  const batchCount = el("span", { class: "batch-bar-count" });
  const batchBar = el(
    "div",
    { class: "batch-bar", hidden: true },
    batchCount,
    el(
      "div",
      { class: "actions" },
      btn(
        t("全选当前页"),
        () => {
          for (const task of visibleSlice) {
            if (terminal(task.state)) selectedIds.add(task.task_id);
          }
          syncBatchBar();
          draw();
        },
        "ghost btn-sm",
      ),
      btn(
        t("取消选择"),
        () => {
          selectedIds.clear();
          syncBatchBar();
          draw();
        },
        "ghost btn-sm",
      ),
      btn(
        t("批量删除"),
        async () => {
          const ids = [...selectedIds];
          if (!ids.length) return;
          if (
            !(await confirmDialog({
              title: t("批量删除测试记录"),
              message: t(
                "确定永久删除已选的 {0} 条已完成记录？月度用量统计会保留。",
                ids.length,
              ),
              confirmText: t("确认删除"),
              danger: true,
            }))
          )
            return;
          const res = await post("/v1/tasks/batch-delete", { task_ids: ids });
          const skippedSet = new Set(res.skipped || []);
          const deletedSet = new Set(ids.filter((id) => !skippedSet.has(id)));
          rows = rows.filter((x) => !deletedSet.has(x.task_id));
          selectedIds.clear();
          const deletedCount = res.deleted ?? deletedSet.size;
          if (skippedSet.size > 0) {
            show(
              t("已删除 {0} 条记录，跳过 {1} 条不可删除项。", deletedCount, skippedSet.size),
            );
          } else {
            show(t("已删除 {0} 条历史记录。", deletedCount));
          }
          if (!rows.length) {
            reload();
            return;
          }
          syncClearBtn();
          syncBatchBar();
          renderPills();
          draw();
        },
        "danger btn-sm",
        "trash",
      ),
    ),
  );
  function pruneSelection() {
    const valid = new Set(
      rows.filter((x) => terminal(x.state)).map((x) => x.task_id),
    );
    for (const id of [...selectedIds]) {
      if (!valid.has(id)) selectedIds.delete(id);
    }
  }
  function syncBatchBar() {
    pruneSelection();
    batchBar.hidden = selectedIds.size === 0;
    batchCount.textContent = t("已选 {0} 条记录", selectedIds.size);
  }
  const list = el("div", {});
  const total = el("span", { class: "result-count", "aria-live": "polite" });
  let limit = 20;
  function taskSearchText(x) {
    const rawItems = x.item_labels || [];
    const translatedItems = rawItems.map(itemLabel);
    const backends = [
      ...Object.values(x.backend_names || {}),
      ...(x.backends || []),
    ];
    return [
      taskName(x),
      x.title || "",
      ...rawItems,
      ...translatedItems,
      ...backends,
      statusName(x.state),
      shortDate(x.created_at || x.updated_at),
    ]
      .join(" ")
      .toLocaleLowerCase();
  }
  async function handleDelete(task) {
    if (
      !(await confirmDialog({
        title: t("删除测试记录"),
        message: t("删除后无法恢复该任务的报告和节点明细（月度用量统计会保留）。"),
        confirmText: t("确认删除"),
        danger: true,
      }))
    )
      return;
    await del("/v1/tasks/" + enc(task.task_id));
    show(t("测试记录已删除。"));
    rows = rows.filter((x) => x.task_id !== task.task_id);
    selectedIds.delete(task.task_id);
    if (!rows.length) {
      reload();
      return;
    }
    syncClearBtn();
    syncBatchBar();
    renderPills();
    draw();
  }
  function draw() {
    const term = query.value.trim().toLocaleLowerCase();
    const hits = rows.filter(
      (x) =>
        (!activeState ||
          (activeState === "active"
            ? !terminal(x.state)
            : x.state === activeState)) &&
        (!term || taskSearchText(x).includes(term)),
    );
    visibleSlice = hits.slice(0, limit);
    total.textContent =
      hits.length === rows.length
        ? t("共 {0} 项", rows.length)
        : t("{0} / {1} 项", hits.length, rows.length);
    list.replaceChildren(
      hits.length
        ? historyRows(visibleSlice, {
            onDelete: handleDelete,
            selectable: rows.some((x) => terminal(x.state)),
            selectedIds,
            onToggleSelect: (taskId, checked) => {
              if (checked) selectedIds.add(taskId);
              else selectedIds.delete(taskId);
              syncBatchBar();
            },
          })
        : empty(
            t("没有符合条件的测试。"),
            btn(t("清除筛选"), () => {
              query.value = "";
              activeState = "";
              renderPills();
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
  const onSlash = (e) => {
    if (e.key !== "/" || e.ctrlKey || e.metaKey || e.altKey) return;
    if (document.querySelector(".modal-backdrop, .lightbox-backdrop")) return;
    const activeEl = document.activeElement;
    if (
      activeEl &&
      (["INPUT", "TEXTAREA", "SELECT"].includes(activeEl.tagName) ||
        activeEl.isContentEditable)
    )
      return;
    if (!query.isConnected) return;
    e.preventDefault();
    query.focus();
    query.select();
  };
  document.addEventListener("keydown", onSlash);
  signal.addEventListener("abort", () => document.removeEventListener("keydown", onSlash), {
    once: true,
  });
  renderPills();
  syncBatchBar();
  draw();
  if (rows.some((x) => !terminal(x.state))) {
    let timer = 0,
      last = rows.map((x) => x.task_id + x.state + progress(x)).join();
    const schedule = (ms) => {
      clearTimeout(timer);
      if (signal.aborted || document.hidden) return;
      timer = setTimeout(tick, ms);
    };
    const tick = async () => {
      if (signal.aborted || document.hidden) return;
      try {
        const fresh =
          (await api("/v1/tasks" + groupQuery(), { signal })).tasks || [];
        if (signal.aborted) return;
        const key = fresh.map((x) => x.task_id + x.state + progress(x)).join();
        if (key !== last) {
          last = key;
          rows = fresh;
          syncClearBtn();
          syncBatchBar();
          renderPills();
          draw();
        }
        if (fresh.some((x) => !terminal(x.state))) schedule(4000);
      } catch {
        if (!signal.aborted) schedule(8000);
      }
    };
    const onVis = () => {
      if (document.hidden) clearTimeout(timer);
      else if (rows.some((x) => !terminal(x.state))) tick();
    };
    document.addEventListener("visibilitychange", onVis);
    schedule(4000);
    signal.addEventListener(
      "abort",
      () => {
        clearTimeout(timer);
        document.removeEventListener("visibilitychange", onVis);
      },
      { once: true },
    );
  }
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
      batchBar,
      total,
      list,
    ),
  ];
}
export async function home(signal, { canSave = true } = {}) {
  const [tasks, usage, backends, catalogRes] = await Promise.allSettled(
    ["/v1/tasks", "/v1/usage", "/v1/backends", "/v1/catalog"].map((path) =>
      api(path + groupQuery(), { signal }),
    ),
  );
  const rows = tasks.value?.tasks || [],
    data = usage.value || catalogRes.value?.usage,
    bs = backends.value?.backends || catalogRes.value?.backends || [];
  const header = head(
    t("检测工作台"),
    [icon("layers"), groupLabel(state.group)],
    link(t("＋ 新建测试"), "new", "secondary"),
    rows.length > 0 && link(t("任务历史"), "history", "ghost"),
  );
  const active = (list) => list.filter((x) => !terminal(x.state)).length;
  const activeValue = el(
    "span",
    {},
    tasks.status === "fulfilled" ? active(rows) : "—",
  );
  const online = bs.filter((b) => b.state === "online").length;
  const taskLimit = data?.limits?.tasks;
  // Without any task the "getting started" card above is the only guide, so
  // the recent list just says where tasks will appear (no second call to
  // action).
  const recent = el(
    "div",
    {},
    tasks.status === "rejected"
      ? note(tasks.reason.message, "bad")
      : rows.length
        ? historyRows(rows.slice(0, 6))
        : el(
            "p",
            { class: "muted recent-empty" },
            t("完成第一次检测后，任务会显示在这里。"),
          ),
  );
  // Keep the recent list current while tasks run, without re-rendering the page.
  if (rows.some((x) => !terminal(x.state))) {
    let timer = 0,
      hasActive = true,
      last = rows
        .slice(0, 6)
        .map((x) => x.task_id + x.state + progress(x))
        .join();
    const schedule = (ms) => {
      clearTimeout(timer);
      if (signal.aborted || document.hidden) return;
      timer = setTimeout(tick, ms);
    };
    const tick = async () => {
      if (signal.aborted || document.hidden) return;
      try {
        const fresh =
          (await api("/v1/tasks" + groupQuery(), { signal })).tasks || [];
        if (signal.aborted) return;
        const top = fresh.slice(0, 6);
        const key = top.map((x) => x.task_id + x.state + progress(x)).join();
        if (key !== last) {
          last = key;
          recent.replaceChildren(
            top.length
              ? historyRows(top)
              : el(
                  "p",
                  { class: "muted recent-empty" },
                  t("完成第一次检测后，任务会显示在这里。"),
                ),
          );
          activeValue.textContent = active(fresh);
        }
        hasActive = fresh.some((x) => !terminal(x.state));
        if (hasActive) schedule(4000);
      } catch {
        if (!signal.aborted) schedule(8000);
      }
    };
    const onVis = () => {
      if (document.hidden) clearTimeout(timer);
      else if (hasActive) tick();
    };
    document.addEventListener("visibilitychange", onVis);
    schedule(4000);
    signal.addEventListener(
      "abort",
      () => {
        clearTimeout(timer);
        document.removeEventListener("visibilitychange", onVis);
      },
      { once: true },
    );
  }
  const quickInput = input("quick-source", "text", "", {
    placeholder: t("粘贴订阅链接或分享链接，一键开始检测…"),
    autocomplete: "off",
    spellcheck: "false",
  });
  const quickLaunch =
    catalogRes.status === "fulfilled" && catalogRes.value
      ? launchWorkbench({
          mode: "home",
          catalog: catalogRes.value,
          canSave,
          signal,
        })
      : online > 0 &&
        el(
          "form",
          {
            class: "quick-launch",
            onsubmit: (e) => {
              e.preventDefault();
              const v = quickInput.value.trim();
              if (v) state.quickInput = v;
              route("new");
            },
          },
          icon("zap", "icon quick-launch-icon"),
          quickInput,
          el(
            "button",
            { type: "submit", class: "primary btn-sm" },
            t("快速检测"),
            icon("chevron"),
          ),
        );
  // Some (not all) backends offline: say how many above the quick launch so a
  // run is not silently limited; administrators get a shortcut to fix it. With
  // every backend offline the launch card itself explains and disables start.
  const offlineCount = bs.filter((b) => b.state === "offline").length;
  const offlineHint =
    offlineCount > 0 &&
    offlineCount < bs.length &&
    el(
      "p",
      { class: "note warn backend-offline-hint", role: "status" },
      icon("alert"),
      el("span", {}, t("{0} 个执行后端离线，测试仅使用在线后端。", offlineCount)),
      state.account?.role === "admin" &&
        !state.group &&
        link(t("管理后端"), "admin/backends", "chip-link"),
    );
  const setupGuide =
    state.account?.role === "admin" &&
    !state.group &&
    state.system &&
    !state.system.has_targets &&
    el(
      "section",
      { class: "guide-card" },
      el(
        "div",
        { class: "guide-body" },
        chipIcon("target", "info"),
        el(
          "div",
          { class: "guide-copy" },
          el("strong", {}, t("还差一步即可开始测速")),
          el(
            "p",
            { class: "muted" },
            t("当前尚未配置检测目标。在系统设置中一键启用推荐目标模板或添加自有探测地址，立即生效无需重启。"),
          ),
        ),
      ),
      el(
        "div",
        { class: "actions" },
        link(t("前往配置检测目标"), "admin/targets", "primary", "target"),
      ),
    );
  // A space without any task yet gets a short three-step guide instead of a
  // row of zero counters; the counters appear with the first task.
  const firstUse = tasks.status === "fulfilled" && rows.length === 0;
  const gettingStarted =
    firstUse &&
    el(
      "section",
      { class: "getting-started", "aria-labelledby": "getting-started-title" },
      el(
        "div",
        { class: "getting-started-head" },
        el("h2", { id: "getting-started-title" }, icon("zap", "icon section-icon"), t("开始使用")),
        el("p", { class: "muted" }, t("三步完成第一次节点检测。")),
      ),
      el(
        "ol",
        { class: "getting-started-steps" },
        [
          ["link", t("粘贴订阅或节点"), t("支持订阅链接、分享链接或 Clash / sing-box 配置。")],
          ["rules", t("选择检测方案"), t("选择快捷场景，或进入「高级自定义」挑选检测项与后端。")],
          ["image", t("查看报告"), t("任务完成后自动打开报告，可下载 PNG 与 JSON。")],
        ].map(([iconName, title, desc], i) =>
          el(
            "li",
            {},
            el("span", { class: "step-index", "aria-hidden": "true" }, String(i + 1)),
            el(
              "div",
              {},
              el("strong", {}, icon(iconName), title),
              el("small", { class: "muted" }, desc),
            ),
          ),
        ),
      ),
    );
  // With tasks, zero counters are de-emphasised so the non-zero ones stand out.
  const dimZero = (node, zero) => {
    node.classList.toggle("is-zero", zero);
    return node;
  };
  const activeStat = dimZero(
    stat(t("执行中"), activeValue, null, { icon: "activity" }),
    activeValue.textContent === "0",
  );
  new MutationObserver(() =>
    dimZero(activeStat, activeValue.textContent === "0"),
  ).observe(activeValue, { childList: true, characterData: true, subtree: true });
  const spent = (data?.used?.download_bytes || 0) + (data?.used?.upload_bytes || 0);
  return [
    header,
    setupGuide,
    offlineHint,
    quickLaunch,
    usage.status === "rejected" &&
      note(t("当前无法加载资源用量：") + usage.reason.message, "warn"),
    gettingStarted ||
      el(
        "div",
        { class: "stats" },
        activeStat,
        dimZero(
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
            { icon: "rules" },
          ),
          !!data && !data.used?.tasks,
        ),
        dimZero(
          stat(t("测速流量"), data ? bytes(spent) : "—", null, { icon: "download" }),
          !!data && !spent,
        ),
        stat(
          t("在线后端"),
          backends.status === "fulfilled" || catalogRes.status === "fulfilled"
            ? el("span", {}, online, el("small", {}, " / " + bs.length))
            : "—",
          null,
          {
            icon: "server",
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
          [t("近期任务"), "history"],
          null,
          rows.length > 0 && link(t("查看全部"), "history", "chip-link"),
        ),
        recent,
      ),
      panel(
        null,
        sectionHead(
          [t("测试后端"), "server"],
          null,
          state.account?.role === "admin" &&
            !state.group &&
            link(t("管理后端"), "admin/backends", "chip-link"),
        ),
        backends.status === "rejected" && catalogRes.status === "rejected"
          ? note(backends.reason.message, "bad")
          : bs.length
            ? el(
                "div",
                { class: "list" },
                bs.map((b) =>
                  listRow(
                    {
                      icon: "server",
                      tone: tone(b.state),
                      text: b.name || b.id,
                    },
                    b.kind === "local"
                      ? t("本机执行")
                      : b.kind === "agent"
                        ? t("反向执行")
                        : t("远端执行"),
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
    titles = [t("任务数"), t("下载流量"), t("上传流量")];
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
  // Administrators edit the viewed space's quotas in place; the server marks
  // the view editable and rejects writes from anyone else.
  const group = state.group;
  const scope = group ? "g:" + group : "u:" + state.account.id;
  const spaceName = groupLabel(group);
  const editable = !!u.editable;
  const quotaBackends = u.backends || [];
  const saved = (groupAllocation) => {
    show(t("额度已保存。"));
    // A group's overall quota is its allocation, cached in state.groups.
    if (groupAllocation) window.dispatchEvent(new Event("tide-groups"));
    else reload();
  };
  const closeEditor = (host) => {
    host.hidden = true;
    host.replaceChildren();
  };
  const editorActions = (label, host) =>
    el(
      "div",
      { class: "actions" },
      submit(label, "primary", "save"),
      btn(t("取消"), () => closeEditor(host), "ghost"),
    );
  const openEditor = (host, ...nodes) => {
    host.replaceChildren(...nodes);
    host.hidden = false;
    host.scrollIntoView({ block: "nearest" });
    host.querySelector("input")?.focus();
  };
  const spaceEditor = el("div", { class: "quota-editor flow", hidden: true });
  const editSpace = () =>
    openEditor(
      spaceEditor,
      el("h3", { class: "sub-heading" }, t("编辑「{0}」的月度额度", spaceName)),
      group &&
        note(
          t("群额度即群分配额度；群管理员设置的更严格限制会保留。"),
          "plain",
        ),
      form(
        async (d) => {
          await put("/v1/admin/quota", { scope, limits: limitsFromForm(d) });
          saved(!!group);
        },
        limitsFields(
          (group && state.groups.find((g) => g.id === group)?.limits) ||
            u.limits,
        ),
        editorActions(t("保存额度"), spaceEditor),
      ),
    );
  const backendEditor = el("div", { class: "quota-editor flow", hidden: true });
  const editBackend = (b) => {
    const name = b.name || b.id;
    openEditor(
      backendEditor,
      form(
        async (d) => {
          const scopeLimits = limitsFromForm(d, "scope_");
          const totalLimits = limitsFromForm(d, "total_");
          await put("/v1/admin/quota", {
            scope,
            backend_id: b.id,
            limits: scopeLimits,
          });
          await put("/v1/admin/quota", {
            scope: "*",
            backend_id: b.id,
            limits: totalLimits,
          });
          saved(false);
        },
        el(
          "h3",
          { class: "sub-heading" },
          t("「{0}」在后端「{1}」上的额度", spaceName, name),
        ),
        limitsFields(b.scope_limits, { prefix: "scope_" }),
        el("h3", { class: "sub-heading" }, t("后端「{0}」的总量额度", name)),
        note(t("后端总量限制所有空间在该后端上的当月合计用量。"), "plain"),
        limitsFields(b.total_limits, { prefix: "total_" }),
        editorActions(t("保存后端额度"), backendEditor),
      ),
    );
  };
  const short = [t("任务数"), t("下载"), t("上传")];
  const isUnlimited = (v) => v == null || v < 0 || !Number.isFinite(v);
  // usageMeter shows used against limit: "X / Y" with a warn (80%) / bad
  // (95%) bar, or one line "已用 X · 不限" with a neutral bar when unlimited.
  // Reservations count towards the level.
  const usageMeter = (label, used, reserved, limit, fmt, mini = false) => {
    const unlimited = isUnlimited(limit);
    const pct = (v) => (limit > 0 ? Math.min(100, Math.max(0, (100 * v) / limit)) : 100);
    const u = unlimited ? 0 : pct(used || 0),
      r = unlimited || limit <= 0 ? 0 : Math.min(100 - u, pct(reserved || 0));
    const level = unlimited
      ? " unlimited"
      : u + r >= 95
        ? " bad"
        : u + r >= 80
          ? " warn"
          : "";
    const usedBar = el("i");
    usedBar.style.width = u + "%";
    const reservedBar = el("i", { class: "reserved" });
    reservedBar.style.left = u + "%";
    reservedBar.style.width = r + "%";
    const value = unlimited
      ? el(
          "span",
          { class: "meter-value" },
          t("已用") + " ",
          el("strong", {}, fmt(used || 0)),
          el("small", {}, " · " + t("不限")),
        )
      : el(
          "span",
          { class: "meter-value" },
          el("strong", {}, fmt(used || 0)),
          el("small", {}, " / " + fmt(limit)),
        );
    return el(
      "div",
      { class: "meter" + (mini ? " meter-mini" : "") + level },
      el("div", { class: "meter-head" }, el("span", {}, label), value),
      el(
        "div",
        {
          class: "meter-track",
          role: "img",
          "aria-label": unlimited
            ? label + " · " + t("已用") + " " + fmt(used || 0) + " · " + t("不限")
            : label + " · " + Math.round(u + r) + "%",
        },
        usedBar,
        r > 0 && reservedBar,
      ),
    );
  };
  // Each backend gets a card with three mini meters. Their limit is what this
  // space can still use there (its own quota and the backend total, whichever
  // is tighter), so "remaining" never needs a separate column.
  const backendCard = (b) => {
    const name = b.name || b.id;
    const cap = (k) =>
      isUnlimited(b.remaining?.[k])
        ? -1
        : (b.scope_used?.[k] || 0) + (b.scope_reserved?.[k] || 0) + b.remaining[k];
    const finiteTotals = keys.filter((k) => b.total_limits && !isUnlimited(b.total_limits[k]));
    const edit =
      editable && btn(t("编辑"), () => editBackend(b), "ghost btn-sm", "edit");
    if (edit) edit.setAttribute("aria-label", t("编辑「{0}」的额度", name));
    return el(
      "article",
      { class: "quota-backend-card" },
      el("div", { class: "quota-backend-head" }, el("h3", {}, icon("server"), name), edit),
      el(
        "div",
        { class: "quota-backend-meters" },
        keys.map((k, i) =>
          usageMeter(short[i], b.scope_used?.[k], b.scope_reserved?.[k], cap(k), format(k), true),
        ),
      ),
      finiteTotals.length > 0 &&
        el(
          "small",
          { class: "quota-total-note" },
          t("后端总量") +
            "：" +
            finiteTotals
              .map(
                (k) =>
                  short[keys.indexOf(k)] +
                  " " +
                  format(k)(b.total_used?.[k] ?? 0) +
                  " / " +
                  format(k)(b.total_limits[k]),
              )
              .join(" · "),
        ),
    );
  };
  return [
    head(t("资源用量"), [icon("layers"), groupLabel(state.group)]),
    panel(
      null,
      sectionHead(
        [t("当期额度"), "usage"],
        (u.period || "") + " · UTC",
        editable &&
          btn(t("编辑额度"), editSpace, "secondary btn-sm", "edit"),
      ),
      el(
        "div",
        { class: "stats usage-stats" },
        keys.map((k, i) => {
          const caption = [
            !isUnlimited(u.remaining?.[k]) && t("可用") + " " + format(k)(u.remaining[k]),
            u.reserved?.[k] > 0 && t("预留") + " " + format(k)(u.reserved[k]),
          ]
            .filter(Boolean)
            .join(" · ");
          return el(
            "div",
            { class: "stat" },
            usageMeter(titles[i], u.used?.[k], u.reserved?.[k], u.limits?.[k], format(k)),
            caption && el("small", {}, caption),
          );
        }),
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
      spaceEditor,
    ),
    quotaBackends.length > 0 &&
      panel(
        null,
        sectionHead(
          [t("按后端"), "server"],
          t("本空间在各执行后端上的当月用量。可用为本空间额度与后端总量共同限制后的剩余。"),
        ),
        el("div", { class: "quota-backend-grid" }, quotaBackends.map(backendCard)),
        backendEditor,
      ),
    members.length > 0 &&
      panel(
        null,
        sectionHead([t("群成员用量"), "users"]),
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
  const [{ rules }, prefsRes, catalogRes, groupPolicyRes] = await Promise.all([
    api("/v1/rules" + groupQuery(), { signal }),
    api("/v1/preferences", { signal }).catch(() => ({})),
    api("/v1/catalog" + groupQuery(), { signal }).catch(() => ({})),
    state.group
      ? api("/v1/groups/" + enc(state.group) + "/policy", { signal }).catch(() => null)
      : Promise.resolve(null),
  ]);
  const listData = rules || [];
  const canManageGroup = Boolean(state.group && groupPolicyRes);
  const canEditRule = (rule) =>
    rule.group_id
      ? canManageGroup
      : Boolean(state.account?.id && rule.owner_id === state.account.id);
  const canDeleteRule = (rule) =>
    rule.group_id
      ? canManageGroup
      : Boolean(
          state.account?.role === "admin" ||
            (state.account?.id && rule.owner_id === state.account.id),
        );
  const isFallbackDefaultCandidate = (rule) =>
    rule.group_id
      ? Boolean(rule.is_default)
      : Boolean(
          rule.is_default &&
            state.account?.id &&
            rule.owner_id === state.account.id,
        );
  const offeredItems = catalogRes?.items || [];
  const allBackends = catalogRes?.backends || [];
  const itemNameMap = new Map(
    offeredItems.map((i) => [i.id, itemLabel(i.label || i.id)]),
  );
  const backendNameMap = new Map(
    allBackends.map((b) => [b.id, b.name || b.id]),
  );
  const effectiveDefaultID =
    prefsRes?.default_rule_id ||
    listData.find((r) => isFallbackDefaultCandidate(r))?.id ||
    "";

  function ruleSummaryParts(r) {
    const parts = [];
    const itemNames = (r.items || []).map((id) => itemNameMap.get(id) || id);
    if (itemNames.length) {
      const preview = itemNames.slice(0, 4).join("、");
      parts.push(
        itemNames.length > 4
          ? t("项目：{0} 等 {1} 项", preview, itemNames.length)
          : t("项目：{0}", preview),
      );
    }
    // Backends this account cannot see (hidden or removed) are not named.
    const bNames = (r.backends || []).map((id) => backendNameMap.get(id)).filter(Boolean);
    const unavailable = (r.backends || []).length - bNames.length;
    if (bNames.length || unavailable)
      parts.push(
        t("后端：{0}", bNames.join("、") || "—") +
          (unavailable ? " " + t("（{0} 个不可用）", unavailable) : ""),
      );
    const f = r.filter || {};
    const fBits = [];
    if (f.include?.length) fBits.push(t("含「{0}」", f.include.join("/")));
    if (f.exclude?.length) fBits.push(t("排「{0}」", f.exclude.join("/")));
    if (f.include_regex) fBits.push(t("含正则 {0}", f.include_regex));
    if (f.exclude_regex) fBits.push(t("排正则 {0}", f.exclude_regex));
    if (f.protocols?.length)
      fBits.push(f.protocols.map((p) => String(p).toUpperCase()).join("/"));
    if (fBits.length) parts.push(t("筛选：{0}", fBits.join(" · ")));
    const p = r.params || {};
    const pBits = [];
    if (p.concurrency > 0) pBits.push(t("并发 {0}", p.concurrency));
    if (p.download_seconds > 0) pBits.push(t("下载 {0}s", p.download_seconds));
    if (p.upload_seconds > 0) pBits.push(t("上传 {0}s", p.upload_seconds));
    if (p.timeout_seconds > 0) pBits.push(t("超时 {0}s", p.timeout_seconds));
    if (r.per_node_limit) {
      pBits.push(
        t(
          "单节点 {0}/{1}",
          bytes(r.per_node_limit.download_bytes),
          bytes(r.per_node_limit.upload_bytes),
        ),
      );
    }
    if (pBits.length) parts.push(pBits.join(" · "));
    return parts;
  }

  function ruleUpdatePayload(rule, isDefault) {
    return {
      name: rule.name,
      description: rule.description || "",
      is_default: Boolean(isDefault),
      sort_by: rule.sort_by || rule.params?.sort_by || "original",
      group_id: rule.group_id || "",
      items: rule.items || [],
      backends: rule.backends || [],
      filter: rule.filter || {},
      params: rule.params || {},
      ...(rule.per_node_limit ? { per_node_limit: rule.per_node_limit } : {}),
    };
  }
  async function clearEditableDefaultFlags(excludeID = "") {
    for (const defRule of listData) {
      if (defRule.is_default && defRule.id !== excludeID && canEditRule(defRule)) {
        await put(
          "/v1/rules/" + enc(defRule.id),
          ruleUpdatePayload(defRule, false),
        );
      }
    }
  }

  function openRuleEditModal(r) {
    const isDef = Boolean(effectiveDefaultID && r.id === effectiveDefaultID);
    const nameEl = input("name", "text", r.name || "", { required: true });
    const descEl = input("description", "text", r.description || "", {
      placeholder: t("可选：方案用途说明"),
    });
    const defBox = check("is_default", t("设为默认测试方案"), isDef);
    const includeEl = input("include", "text", (r.filter?.include || []).join(", "), {
      placeholder: t("关键词，逗号分隔"),
    });
    const excludeEl = input("exclude", "text", (r.filter?.exclude || []).join(", "), {
      placeholder: t("关键词，逗号分隔"),
    });
    const incRegexEl = input("include_regex", "text", r.filter?.include_regex || "", {
      class: "code",
    });
    const excRegexEl = input("exclude_regex", "text", r.filter?.exclude_regex || "", {
      class: "code",
    });
    const protosEl = input("protocols", "text", (r.filter?.protocols || []).join(", "), {
      placeholder: "vmess, vless, trojan, hy2",
    });
    const concEl = input("concurrency", "number", r.params?.concurrency || "", {
      min: 1,
      step: 1,
    });
    const dlSecEl = input("download_seconds", "number", r.params?.download_seconds || "", {
      min: 1,
      step: 1,
      placeholder: "15",
    });
    const ulSecEl = input("upload_seconds", "number", r.params?.upload_seconds || "", {
      min: 1,
      step: 1,
      placeholder: "15",
    });
    const timeoutEl = input("timeout_seconds", "number", r.params?.timeout_seconds || "", {
      min: 5,
      max: 300,
      step: 1,
      placeholder: "60",
    });
    const sortEl = select(
      "sort_by",
      [
        ["original", t("原提交顺序")],
        ["name", t("节点名称")],
        ["latency_asc", t("延迟升序")],
        ["download_desc", t("下载降序")],
        ["upload_desc", t("上传降序")],
        ["unlocks_desc", t("解锁数降序")],
      ],
      r.sort_by || r.params?.sort_by || "original",
    );
    const selectedItems = new Set(r.items || []);
    const itemPool = offeredItems.length
      ? offeredItems.filter((i) => i.enabled || selectedItems.has(i.id))
      : [...selectedItems].map((id) => ({ id, label: id }));
    const selectedBackends = new Set(r.backends || []);
    const backendPool = allBackends.length
      ? allBackends
      : [...selectedBackends].map((id) => ({ id, name: id }));

    let modalHandle;
    const editForm = form(
      async (d) => {
        clearFieldErrors(editForm);
        const title = nameEl.value.trim();
        if (!title) {
          fieldError(nameEl, t("请填写规则名称。"));
          nameEl.focus();
          return;
        }
        for (const [box, label] of [
          [incRegexEl, t("包含")],
          [excRegexEl, t("排除")],
        ]) {
          const pat = box.value.trim();
          if (pat) {
            try {
              new RegExp(pat);
            } catch {
              fieldError(box, t("{0}正则表达式语法无效，请检查后重试。", label));
              box.focus();
              return;
            }
          }
        }
        const items = d.getAll("items").map(String);
        const backends = d.getAll("backends").map(String);
        if (!items.length) throw Error(t("请至少选择一个检测项目。"));
        if (!backends.length) throw Error(t("请至少选择一个执行后端。"));
        const wantDefault = d.get("is_default") === "1";
        const payload = {
          name: title,
          description: descEl.value.trim(),
          is_default: wantDefault,
          sort_by: sortEl.value || "original",
          group_id: r.group_id || "",
          items,
          backends,
          filter: {
            include: split(includeEl.value),
            exclude: split(excludeEl.value),
            include_regex: incRegexEl.value.trim(),
            exclude_regex: excRegexEl.value.trim(),
            protocols: split(protosEl.value).map((p) => p.toLowerCase()),
          },
          params: {
            ...(r.params || {}),
            concurrency: Math.max(0, Number(concEl.value || 0)),
            download_seconds: Math.max(0, Number(dlSecEl.value || 0)),
            upload_seconds: Math.max(0, Number(ulSecEl.value || 0)),
            timeout_seconds: Math.max(0, Number(timeoutEl.value || 0)),
            sort_by: sortEl.value || "original",
          },
          ...(r.per_node_limit ? { per_node_limit: r.per_node_limit } : {}),
        };
        const updated = await put("/v1/rules/" + enc(r.id), payload);
        if (wantDefault) {
          await put("/v1/preferences", {
            ...(prefsRes || {}),
            default_rule_id: updated.id || r.id,
          });
        } else if (isDef) {
          await clearEditableDefaultFlags(r.id);
          await put("/v1/preferences", {
            ...(prefsRes || {}),
            default_rule_id: "",
          });
        }
        delete editForm.dataset.dirty;
        await modalHandle.close(true);
        show(t("规则已更新。"));
        reload();
      },
      el(
        "div",
        { class: "field-grid" },
        field(t("规则名称"), nameEl),
        field(t("方案说明（可选）"), descEl),
      ),
      defBox,
      el(
        "div",
        { class: "flow" },
        el("strong", {}, t("检测项目")),
        el(
          "div",
          { class: "check-list" },
          itemPool.map((item) =>
            check(
              "items",
              itemLabel(item.label) || item.id,
              selectedItems.has(item.id),
              item.id,
            ),
          ),
        ),
      ),
      el(
        "div",
        { class: "flow" },
        el("strong", {}, t("执行后端")),
        el(
          "div",
          { class: "check-list" },
          backendPool.map((b) =>
            check(
              "backends",
              b.name || b.id,
              selectedBackends.has(b.id),
              b.id,
            ),
          ),
        ),
      ),
      el(
        "div",
        { class: "field-grid" },
        field(t("名称包含"), includeEl),
        field(t("名称排除"), excludeEl),
        field(t("包含正则（可选）"), incRegexEl),
        field(t("排除正则（可选）"), excRegexEl),
        field(t("协议筛选"), protosEl),
        field(t("报告默认排序"), sortEl),
        field(t("并发节点数"), concEl),
        field(t("总超时（秒）"), timeoutEl),
        field(t("下载时长（秒）"), dlSecEl),
        field(t("上传时长（秒）"), ulSecEl),
      ),
      el(
        "div",
        { class: "actions" },
        submit(t("保存规则"), "primary", "save"),
        btn(t("取消"), () => modalHandle.requestClose("cancel"), "ghost"),
      ),
    );
    editForm.noValidate = true;
    modalHandle = openModal({
      title: t("编辑规则 · {0}", r.name),
      icon: "rules",
      size: "lg",
      body: editForm,
      initialFocus: nameEl,
    });
  }

  const heading = head(
    t("常用规则"),
    [icon("layers"), groupLabel(state.group)],
    link(t("新建方案"), "new", "primary", "plus"),
  );
  if (!listData.length) {
    return [
      heading,
      panel(
        null,
        empty(
          t("在新建测试页点击「保存为常用方案」，即可将常用配置存为快捷方案。"),
          link(t("去新建测试"), "new", "primary"),
        ),
      ),
    ];
  }

  const searchInput = input("rules-search", "search", "", {
    placeholder: t("搜索规则名称、说明、项目或筛选条件"),
  });
  const countEl = el("span", { class: "result-count", "aria-live": "polite" });
  const listHost = el("div", {});

  function drawRules() {
    const term = searchInput.value.trim().toLocaleLowerCase();
    const hits = listData.filter((r) => {
      if (!term) return true;
      const hay = [
        r.name || "",
        r.description || "",
        ...ruleSummaryParts(r),
        ...(r.items || []),
      ]
        .join(" ")
        .toLocaleLowerCase();
      return hay.includes(term);
    });
    countEl.textContent =
      hits.length === listData.length
        ? t("共 {0} 条规则", listData.length)
        : t("{0} / {1} 条规则", hits.length, listData.length);
    if (!hits.length) {
      listHost.replaceChildren(
        empty(
          t("没有符合条件的规则。"),
          btn(t("清除筛选"), () => {
            searchInput.value = "";
            drawRules();
            searchInput.focus();
          }),
        ),
      );
      return;
    }
    listHost.replaceChildren(
      el(
        "div",
        { class: "list" },
        hits.map((r) => {
          const isDef = Boolean(effectiveDefaultID && r.id === effectiveDefaultID);
          const summaryParts = ruleSummaryParts(r);
          const canEdit = canEditRule(r);
          const canUnsetDefault = Boolean(
            isDef && (prefsRes?.default_rule_id === r.id || canEdit),
          );
          return listRow(
            {
              icon: isDef ? "star" : "rules",
              tone: isDef ? "info" : "",
              text: [
                r.name,
                isDef && [" ", el("span", { class: "chip ok" }, t("默认方案"))],
              ],
            },
            el(
              "div",
              { class: "flow" },
              r.description && el("span", { class: "muted" }, r.description),
              el(
                "span",
                { class: "chips" },
                ...summaryParts.map((part) => el("span", { class: "chip" }, part)),
              ),
            ),
            isDef
              ? canUnsetDefault &&
                  btn(
                    t("取消默认"),
                    async () => {
                      await clearEditableDefaultFlags();
                      await put("/v1/preferences", {
                        ...(prefsRes || {}),
                        default_rule_id: "",
                      });
                      show(t("已取消默认测试方案。"));
                      reload();
                    },
                    "ghost btn-sm",
                    "close",
                  )
              : btn(
                  t("设为默认"),
                  async () => {
                    if (canEdit) {
                      await put("/v1/rules/" + enc(r.id), ruleUpdatePayload(r, true));
                    } else {
                      await clearEditableDefaultFlags();
                    }
                    await put("/v1/preferences", {
                      ...(prefsRes || {}),
                      default_rule_id: r.id,
                    });
                    show(t("已将「{0}」设为默认方案。", r.name));
                    reload();
                  },
                  "ghost btn-sm",
                  "star",
                ),
            canEdit &&
              btn(
                t("编辑"),
                () => openRuleEditModal(r),
                "ghost btn-sm",
                "edit",
              ),
            el(
              "a",
              { class: "secondary btn-sm", href: "?rule=" + r.number },
              icon("play"),
              t("使用规则"),
            ),
            canDeleteRule(r) &&
              btn(
                t("删除"),
                async () => {
                  if (
                    !(await confirmDialog({
                      title: t("删除常用规则"),
                      message: t("确定删除规则「{0}」？此操作不可撤销。", r.name),
                      confirmText: t("确认删除"),
                      danger: true,
                    }))
                  )
                    return;
                  await del("/v1/rules/" + enc(r.id));
                  show(t("规则已删除。"));
                  reload();
                },
                "ghost btn-sm",
                "trash",
              ),
          );
        }),
      ),
    );
  }
  searchInput.addEventListener("input", drawRules);
  drawRules();

  return [
    heading,
    panel(
      null,
      el("div", { class: "history-bar" }, field(t("搜索规则"), searchInput)),
      countEl,
      listHost,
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
// missingCell describes a selected cell the backend has not reported. While
// its backend still runs the cell is waiting (not a failure); after the task
// was canceled it is canceled; a backend that ended without results gives
// its reason. Only a finished backend's gap is "no result".
export function missingCell(r, nodeID, backendID, itemID) {
  const cell = { node_id: nodeID, backend_id: backendID, item_id: itemID, status: "missing" };
  const o = r?.backend_states?.[backendID];
  if (o) {
    if (o.state === "pending" || o.state === "running") cell.status = "waiting";
    else if (o.state === "canceled") cell.status = "canceled";
    else if (o.state === "failed" && (o.reason || o.reason_en)) {
      cell.reason = o.reason;
      cell.reason_en = o.reason_en;
      cell.message = o.detail || "";
    }
  } else if (r?.state && !terminal(r.state)) {
    cell.status = "waiting";
  }
  return cell;
}
// measurementReason is the reader-facing explanation of a measurement: the
// server's localized reason when it has one, otherwise the local reading of
// the raw message. raw is the technical detail kept behind it.
export function measurementReason(m) {
  const localized = lang === "en" ? m?.reason_en || "" : m?.reason || "";
  if (localized) {
    const raw = String(m.message || "").trim();
    return { text: localized, raw: raw && raw !== localized ? raw : "" };
  }
  return readableReason(m?.message);
}
// backendNotice is a caveat of one backend run in the reader's language.
export function backendNotice(r, backendID) {
  const o = r?.backend_states?.[backendID];
  if (!o) return "";
  return String((lang === "en" ? o.notice_en || o.notice : o.notice) || "").trim();
}
// entranceNote explains why a node has no entry attribution, in the
// reader's language.
export function entranceNote(r, nodeID) {
  const zh = r?.node_entrance_notes?.[nodeID] || "";
  const en = r?.node_entrance_notes_en?.[nodeID] || "";
  return String((lang === "en" ? en || zh : zh) || "").trim();
}
// reportNotes lists the caveats of a report: backend notices and, grouped by
// text, the nodes whose entry could not be attributed.
function reportNotes(r) {
  const rows = [];
  for (const id of r?.backends || []) {
    const text = backendNotice(r, id);
    if (text)
      rows.push(
        el(
          "li",
          { class: "report-note backend-notice" },
          el("strong", {}, backendLabel(r, id)),
          el("span", {}, text),
        ),
      );
  }
  const byText = new Map();
  for (const [idx, id] of (r?.node_order || []).entries()) {
    const text = entranceNote(r, id);
    if (!text) continue;
    if (!byText.has(text)) byText.set(text, []);
    byText.get(text).push(r.node_names?.[id] || t("节点 {0}", idx + 1));
  }
  for (const [text, names] of byText) {
    const shown = names.slice(0, 5).join("、");
    rows.push(
      el(
        "li",
        { class: "report-note entrance-note" },
        el("strong", {}, t("入口信息")),
        el("span", {}, text),
        el(
          "small",
          { class: "muted", title: names.join("、") },
          names.length > 5 ? t("{0} 等 {1} 个节点", shown, names.length) : shown,
        ),
      ),
    );
  }
  if (!rows.length) return null;
  return panel(
    null,
    sectionHead([t("检测说明"), "info"]),
    el("ul", { class: "report-notes" }, rows),
  );
}
const unfinished = (m) => m.status === "waiting" || m.status === "canceled";
// countsForRate tells whether a cell enters an availability denominator:
// only finished, selected cells do.
const countsForRate = (m) => m.status !== "unselected" && !unfinished(m);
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
        const m =
          found.get(JSON.stringify([id, b, item])) ||
          (selected.has(item)
            ? missingCell(r, id, b, item)
            : { node_id: id, backend_id: b, item_id: item, status: "unselected" });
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
const FAILURE_OWNER_LABELS = {
  input: "输入配置问题",
  node: "节点连接问题",
  kernel: "代理内核异常",
  backend: "执行后端异常",
  service: "目标服务受限",
  target: "目标站点受限",
  script: "扩展脚本异常",
  task: "任务执行异常",
  network: "网络传输异常",
  policy: "策略限制",
  canceled: "已取消",
};

export function failureOwnerLabel(owner) {
  const key = String(owner || "").trim().toLowerCase();
  if (!key) return "";
  return FAILURE_OWNER_LABELS[key] ? t(FAILURE_OWNER_LABELS[key]) : t(key);
}

function failureOwnerTone(owner) {
  const key = String(owner || "").trim().toLowerCase();
  if (["node", "kernel", "backend", "script", "task"].includes(key)) return "bad";
  if (["target", "service", "network", "policy", "input"].includes(key)) return "warn";
  return "";
}

function renderNodeName(name, proto) {
  const p = String(proto || "").trim().toLowerCase();
  return el(
    "span",
    { class: "node-name" },
    el("span", { class: "node-name-text" }, ...withFlags(name)),
    p && el("span", { class: "proto-tag" }, p.toUpperCase()),
  );
}

function observationCategoryRank(itemID) {
  const id = String(itemID || "");
  if (id.startsWith("latency.") || id.startsWith("connectivity.")) return 0;
  if (id.startsWith("bandwidth.")) return 1;
  if (id.startsWith("topology.")) return 2;
  if (id.startsWith("service.custom.")) return 4;
  if (id.startsWith("service.")) return 3;
  if (id.startsWith("script.")) return 5;
  return 6;
}

// Worker messages are kept verbatim in JSON. The table shows a short reading
// first and keeps the original text one click away.
export function readableReason(raw) {
  raw = String(raw || "").trim();
  if (!raw) return { text: "", raw: "" };
  const friendly = friendlyMessage(raw);
  if (friendly) return { text: friendly, raw };
  const kv = Object.fromEntries(
    [...raw.matchAll(/(\w+)=([^\s;,]+)/g)].map((x) => [x[1], x[2]]),
  );
  if (kv.total_bytes && kv.elapsed) {
    const dur = kv.elapsed
      .replace(/[;,]+$/, "")
      .replace(/ms$/, " ms")
      .replace(/(\d)s$/, "$1 s");
    return {
      text: t("传输 {0} · 用时 {1}", bytes(Number(kv.total_bytes)), dur),
      raw,
    };
  }
  let m,
    text = "";
  if ((m = raw.match(/^source=([^\s;,]+)/))) {
    const srcMap = {
      "latency.tcp": t("TCP 延迟"),
      "connectivity.http": t("HTTP 连通"),
      "latency.http": t("HTTP 延迟"),
    };
    const srcNames = m[1]
      .split("+")
      .filter(Boolean)
      .map((id) => srcMap[id] || itemLabel(id))
      .join(" / ");
    return { text: t("基于 {0} 采样计算", srcNames), raw };
  }
  if (/no latency samples; select TCP latency or HTTP latency/i.test(raw))
    text = t("未勾选延迟测速项，无法计算丢包率");
  else if (/every latency attempt failed to connect through the node/i.test(raw))
    text = t("所有延迟探测均未能经节点连通");
  else if ((m = raw.match(/all (\d+) HTTP requests timed out/i)))
    text = t("全部 {0} 次 HTTP 请求超时", m[1]);
  else if ((m = raw.match(/(\d+)\/(\d+) TCP dials through the node failed/)))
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
function reasonCell(m, extraRaw = []) {
  const { text, raw } = measurementReason(m);
  const rawLines = [raw, ...extraRaw].filter(Boolean);
  const combinedRaw = rawLines.join("\n");
  if (!text) {
    if (!combinedRaw) return el("span", { class: "reason none" }, "—");
    return el(
      "details",
      { class: "reason" },
      el("summary", { "data-more": t("技术详情"), "data-less": t("收起") }, t("探测详情")),
      el("code", {}, combinedRaw),
    );
  }
  if (!combinedRaw) return el("span", { class: "reason" }, text);
  return el(
    "details",
    { class: "reason" },
    el("summary", { "data-more": t("技术详情"), "data-less": t("收起") }, text),
    el("code", {}, combinedRaw),
  );
}
function isServiceMetric(m) {
  return m?.kind === "service" || String(m?.item_id || "").startsWith("service.");
}
function unlockRank(m) {
  if (!m) return 0;
  if (m.status === "success") return 5;
  if (m.status === "partial") return 4;
  if (m.status === "restricted") return 3;
  if (m.status === "unknown") return 2;
  if (m.status === "timeout" || m.status === "failed") return 1;
  return 0;
}
function unlockLevelLabel(m) {
  if (!m) return "";
  const lvl = m.unlock_level || "";
  const map = {
    full: "完整解锁",
    partial: "部分解锁 / 仅自制",
    restricted: "地区受限",
    rate_limited: "限流 / 风控",
    challenge: "需人机验证",
    timeout: "请求超时",
    failed: "节点失败",
    unsupported: "不支持",
    unknown: "未知",
  };
  if (lvl && map[lvl]) return t(map[lvl]);
  if (m.status === "success") return t("完整解锁");
  if (m.status === "partial") return t(m.partial_label || "部分解锁 / 仅自制");
  if (m.status === "restricted") return t("地区受限");
  return statusName(m.status);
}
function regionCodeToFlag(cc) {
  const s = String(cc || "").trim().toUpperCase();
  if (!/^[A-Z]{2}$/.test(s)) return s;
  return String.fromCodePoint(
    0x1f1e6 + s.charCodeAt(0) - 65,
    0x1f1e6 + s.charCodeAt(1) - 65,
  ) + " " + s;
}
function metricToneClass(m) {
  if (["failed", "timeout"].includes(m.status)) return "bad";
  if (m.status === "partial") return "partial";
  if (m.status === "restricted") return "restricted";
  if (m.status === "unknown") return "info";
  if (m.status === "waiting") return "waiting";
  if (["unselected", "missing", "skipped", "unsupported", "canceled"].includes(m.status))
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
    if (isServiceMetric(m)) return "ok";
    return "neutral";
  }
  return "neutral";
}
function metricPill(m, { compact = false } = {}) {
  const cls = metricToneClass(m);
  let text = formatValue(m);
  if (m.status !== "success" && (text === "—" || !text)) {
    text = m.status === "partial" && m.partial_label ? m.partial_label : statusName(m.status);
  }
  if (compact && m.status === "success" && m.has_value && Number.isFinite(m.value)) {
    const decimals = m.unit === "%" ? (m.value % 1 === 0 ? 0 : 1) : 2;
    text = Number(m.value.toFixed(decimals)).toString() + (m.unit ? " " + m.unit : "");
  }
  const { text: reason } = measurementReason(m);
  return el(
    "span",
    {
      class: "val-pill " + cls,
      title: reason || (isServiceMetric(m) ? unlockLevelLabel(m) : undefined),
    },
    ...withFlags(text),
  );
}
// scrollHints wraps a horizontally scrolling table: edge fades show that
// more columns sit left or right (the left fade starts after the sticky
// node column, which stays in view).
function scrollHints(wrap) {
  const box = el("div", { class: "scroll-hints" }, wrap);
  const sync = () => {
    const sticky = wrap.querySelector("thead .sticky-col");
    box.style.setProperty("--sticky-w", (sticky ? sticky.offsetWidth : 0) + "px");
    const max = wrap.scrollWidth - wrap.clientWidth;
    box.classList.toggle("more-left", wrap.scrollLeft > 1);
    box.classList.toggle("more-right", wrap.scrollLeft < max - 1);
  };
  wrap.addEventListener("scroll", sync, { passive: true });
  if (typeof ResizeObserver === "function") new ResizeObserver(sync).observe(wrap);
  requestAnimationFrame(sync);
  return box;
}
function csvCell(v) {
  const s = String(v ?? "");
  return /[",\r\n]/.test(s) ? '"' + s.replace(/"/g, '""') + '"' : s;
}
function triggerCSVDownload(csvText, name) {
  const blob = new Blob(["\uFEFF" + csvText], { type: "text/csv;charset=utf-8" });
  const url = URL.createObjectURL(blob);
  const a = el("a", { href: url, download: name, style: "display:none" });
  document.body.append(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1500);
}
function listDetailCell(m) {
  const norm = (s) => String(s || "").trim().toLowerCase();
  const resultNorm = norm(formatValue(m));
  const statusNorm = norm(statusName(m.status));
  const chips = [];
  const extraRaw = [];

  if (m.failure_owner) {
    const ownerTone = failureOwnerTone(m.failure_owner);
    chips.push(
      el(
        "span",
        { class: "obs-owner-badge" + (ownerTone ? " " + ownerTone : "") },
        failureOwnerLabel(m.failure_owner),
      ),
    );
    extraRaw.push("failure_owner=" + m.failure_owner);
  }

  const levelText = isServiceMetric(m) ? unlockLevelLabel(m) : "";
  const levelNorm = norm(levelText);
  if (
    levelText &&
    (!resultNorm || !resultNorm.includes(levelNorm)) &&
    levelNorm !== statusNorm
  ) {
    chips.push(el("span", { class: "chip info" }, levelText));
  }

  if (
    m.service_region &&
    (!resultNorm || !resultNorm.includes(norm(m.service_region)))
  ) {
    chips.push(
      el(
        "span",
        { class: "chip ok" },
        ...withFlags(regionCodeToFlag(m.service_region)),
      ),
    );
  }

  if (
    m.site_region &&
    norm(m.site_region) !== norm(m.service_region)
  ) {
    chips.push(
      el(
        "span",
        { class: "chip" },
        t("站点："),
        ...withFlags(regionCodeToFlag(m.site_region)),
      ),
    );
  }

  if (m.evidence) extraRaw.push("evidence=" + m.evidence);
  if (m.service_region_source) extraRaw.push("region_source=" + m.service_region_source);

  const networkNote = lang === "en" ? m.network_note_en || m.network_note : m.network_note;
  if (networkNote) chips.push(el("span", { class: "chip warn" }, networkNote));

  const parsed = measurementReason(m);
  const textNorm = norm(parsed.text);
  const redundantText =
    !parsed.text ||
    (isServiceMetric(m) &&
      (textNorm === levelNorm ||
        textNorm === statusNorm ||
        (resultNorm && resultNorm.includes(textNorm))));

  if (redundantText && m.message && !parsed.raw) {
    extraRaw.unshift(String(m.message).trim());
  }
  const effectiveMsg = redundantText ? "" : m.message;
  const reasonNode = reasonCell(
    redundantText
      ? { ...m, message: effectiveMsg, reason: "", reason_en: "" }
      : { ...m, message: effectiveMsg },
    redundantText && parsed.raw ? [parsed.raw, ...extraRaw] : extraRaw,
  );
  const hasReason = !reasonNode.classList.contains("none");

  if (!chips.length) return reasonNode;
  return el(
    "div",
    { class: "obs-reason-wrap" },
    ...chips,
    hasReason && reasonNode,
  );
}
function measurements(
  r,
  { retest, retestFailed, exportRef = null, filename = "report", signal } = {},
) {
  const all = observations(r),
    nodesOrder = r.node_order || [],
    selectedItems = r.selected_items || [],
    backends = r.backends || [],
    multi = backends.length > 1,
    namesMap = labels(r),
    holder = el("div", {}),
    total = el("span", { class: "result-count", "aria-live": "polite" }),
    search = input("search", "search", "", { placeholder: t("按名称或协议搜索") });

  const drawerTitle = el("strong", {});
  const drawerActions = el("div", { class: "actions" });
  const drawerBody = el("div", { class: "cell-drawer-body" });
  const drawer = el(
    "aside",
    {
      class: "cell-drawer",
      role: "dialog",
      "aria-modal": "false",
      "aria-label": t("观测详情"),
      hidden: true,
    },
    el("div", { class: "cell-drawer-head" }, drawerTitle, drawerActions),
    drawerBody,
  );

  const isSingleNode = nodesOrder.length <= 1;
  const canMatrix = nodesOrder.length > 1 && selectedItems.length > 0;
  let viewMode = canMatrix ? "matrix" : "list";
  let matrixFilter = "all"; // all | ok | unlocked | fail
  let matrixSortCol = -1; // -1: original, -2: name, >=0: metric col index
  let matrixSortDir = 1; // 1: ascending (↑), -1: descending (↓)

  const protocols = Array.from(
    new Set(
      Object.values(r.node_protocols || {})
        .map((p) => String(p || "").trim().toLowerCase())
        .filter(Boolean),
    ),
  ).sort();
  const protoSelect = select("proto", [
    ["", t("全部协议")],
    ...protocols.map((p) => [p, p.toUpperCase()]),
  ]);
  const protoField = !isSingleNode && protocols.length > 1 ? field(t("协议"), protoSelect) : null;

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
    ).map((o) => [o, t("失败归属") + " · " + failureOwnerLabel(o)]),
    ["partial", t("部分解锁")],
    ["restricted", t("受限")],
    ["failed", t("执行失败")],
    ["timeout", t("超时")],
    ["missing", t("无结果")],
  ]);
  const metric = select("metric", [["", t("全部指标")], ...namesMap.entries()]);
  const order = select(
    "order",
    [
      ["original", isSingleNode ? t("按分类顺序") : t("提交顺序")],
      ...(!isSingleNode ? [["name", t("节点名称")]] : []),
      ["asc", t("数值升序")],
      ["desc", t("数值降序")],
    ],
  );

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

  const hasServiceCols = selectedItems.some((id) => String(id).startsWith("service."));
  // Quick status pills for matrix view
  const matrixFilterButtons = [];
  const quickChoices = [
    ["all", t("全部节点")],
    ["ok", t("全部成功")],
    ...(hasServiceCols ? [["unlocked", t("含解锁项")]] : []),
    ["fail", t("含失败项")],
  ];
  // One predicate per quick filter: the chip counts and the filtered table
  // rows come from the same function, so the numbers always agree.
  const quickMatch = {
    all: () => true,
    ok: (n) => n.allOk,
    unlocked: (n) => n.hasUnlock,
    fail: (n) => n.hasFail,
  };
  const matrixQuickBar = el(
    "div",
    { class: "filter-pills", role: "group", "aria-label": t("快速筛选") },
    quickChoices.map(([val, label]) => {
      const count = el("span", { class: "pill-count" });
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
        count,
      );
      matrixFilterButtons.push({ val, btn: b, count });
      return b;
    }),
  );

  const whereField = multi ? field(t("执行位置"), where) : null;
  const listOnlyControls = [
    field(t("指标"), metric),
    field(t("显示"), failure),
    field(t("排序"), order),
  ];

  let selectedPill = null;
  function closeInspector({ restoreFocus = true } = {}) {
    const wasOpen = drawer.classList.contains("is-open") || !drawer.hidden;
    drawer.classList.remove("is-open");
    drawer.hidden = true;
    const prev = selectedPill;
    if (selectedPill) {
      selectedPill.classList.remove("is-selected");
      selectedPill = null;
    }
    if (wasOpen) window.dispatchEvent(new Event("tide-overlay-change"));
    if (restoreFocus && prev?.isConnected) prev.focus({ preventScroll: true });
  }
  const onDrawerKey = (e) => {
    if (
      e.key === "Escape" &&
      drawer.classList.contains("is-open") &&
      !document.querySelector(".modal-backdrop, .lightbox-backdrop")
    ) {
      e.preventDefault();
      e.stopPropagation();
      closeInspector({ restoreFocus: true });
    }
  };
  document.addEventListener("keydown", onDrawerKey);
  signal?.addEventListener(
    "abort",
    () => {
      document.removeEventListener("keydown", onDrawerKey);
      closeInspector({ restoreFocus: false });
    },
    { once: true },
  );

  function resetAllFilters() {
    search.value = "";
    protoSelect.value = "";
    where.value = "";
    matrixFilter = "all";
    for (const x of matrixFilterButtons)
      x.btn.setAttribute("aria-pressed", String(x.val === "all"));
    metric.value = "";
    failure.value = "";
    order.value = "original";
    page = 0;
    redraw();
    if (!isSingleNode && search.isConnected) search.focus({ preventScroll: true });
  }

  function setViewMode(mode) {
    viewMode = mode;
    modeMatrixBtn.setAttribute("aria-pressed", String(mode === "matrix"));
    modeListBtn.setAttribute("aria-pressed", String(mode === "list"));
    for (const c of listOnlyControls) c.hidden = mode === "matrix";
    matrixQuickBar.hidden = mode !== "matrix";
    closeInspector({ restoreFocus: false });
    page = 0;
    redraw();
  }

  // Build lookup for fast matrix rendering
  const byKey = new Map(
    all.map((m) => [JSON.stringify([m.node_id, m.backend_id, m.item_id]), m]),
  );
  const allMatrixCols = [];
  for (const itemID of selectedItems) {
    for (const b of backends) {
      allMatrixCols.push({
        itemID,
        backendID: b,
        label: namesMap.get(itemID) || itemID,
        backend: multi ? backendLabel(r, b) : "",
      });
    }
  }

  let page = 0;
  let currentExportSnapshot = {
    nodes: nodesOrder.map((id, idx) => ({
      id,
      idx,
      name: r.node_names?.[id] || t("节点 {0}", idx + 1),
      proto: String(r.node_protocols?.[id] || "").trim().toLowerCase(),
    })),
    cols: allMatrixCols,
    listRows: null,
  };
  if (exportRef) exportRef.getSnapshot = () => currentExportSnapshot;

  function openInspector(nr, colLabel, m, pill) {
    if (selectedPill) selectedPill.classList.remove("is-selected");
    selectedPill = pill;
    pill.classList.add("is-selected");
    const { text: reason, raw } = measurementReason(m);
    const metaChips = [metricPill(m), badge(m.status)];
    const entryNote = entranceNote(r, nr.id);
    if (entryNote)
      metaChips.push(el("span", { class: "chip warn entrance-note" }, t("入口：") + entryNote));
    const runNotice = backendNotice(r, m.backend_id);
    if (runNotice) metaChips.push(el("span", { class: "chip warn backend-notice" }, runNotice));
    if (isServiceMetric(m)) {
      metaChips.push(el("span", { class: "chip info" }, unlockLevelLabel(m)));
    }
    if (m.service_region) {
      metaChips.push(
        el(
          "span",
          { class: "chip ok" },
          t("服务地区："),
          ...withFlags(regionCodeToFlag(m.service_region)),
        ),
      );
    }
    if (m.service_region_source) {
      metaChips.push(
        el("span", { class: "chip" }, t("地区来源：") + m.service_region_source),
      );
    }
    if (m.site_region) {
      metaChips.push(
        el(
          "span",
          { class: "chip" },
          t("站点地区："),
          ...withFlags(regionCodeToFlag(m.site_region)),
        ),
      );
    }
    if (m.evidence) {
      metaChips.push(el("span", { class: "chip" }, t("命中证据：") + m.evidence));
    }
    if (m.failure_owner) {
      const ownerTone = failureOwnerTone(m.failure_owner);
      metaChips.push(
        el(
          "span",
          { class: "obs-owner-badge" + (ownerTone ? " " + ownerTone : "") },
          t("归属：") + failureOwnerLabel(m.failure_owner),
        ),
      );
    }
    const copyDetailText = [
      `${nr.name} · ${colLabel}: ${formatValue(m)} (${statusName(m.status)})`,
      m.service_region ? `region=${m.service_region}` : "",
      m.evidence ? `evidence=${m.evidence}` : "",
      reason || "",
    ]
      .filter(Boolean)
      .join(" | ");
    const closeBtn = el(
      "button",
      {
        type: "button",
        class: "icon-button cell-drawer-close",
        "aria-label": t("关闭详情"),
        onclick: () => closeInspector({ restoreFocus: true }),
      },
      icon("close"),
    );
    drawerTitle.replaceChildren(
      renderNodeName(nr.name, nr.proto),
      el("small", { class: "muted", style: "display:block;font-weight:500" }, colLabel),
    );
    drawerActions.replaceChildren(
      btn(
        t("复制详情"),
        () => copyText(copyDetailText, t("已复制节点观测详情。")),
        "ghost btn-sm",
        "copy",
      ),
      closeBtn,
    );
    drawerBody.replaceChildren(
      ...[
        el("div", { class: "inspector-kv" }, ...metaChips),
        reason && el("p", { class: "inspector-text" }, reason),
        raw && el("code", {}, raw),
      ].filter(Boolean),
    );
    drawer.hidden = false;
    drawer.classList.add("is-open");
    window.dispatchEvent(new Event("tide-overlay-change"));
    closeBtn.focus({ preventScroll: true });
  }

  function isDescFirstCol(col, nodeRows) {
    if (!col) return false;
    if (
      String(col.itemID || "").startsWith("service.") ||
      col.itemID === "bandwidth.download" ||
      col.itemID === "bandwidth.upload"
    )
      return true;
    const colIdx = allMatrixCols.indexOf(col);
    if (colIdx < 0) return false;
    return nodeRows.some((nr) => {
      const m = byKey.get(JSON.stringify([nr.id, col.backendID, col.itemID]));
      return m && (isServiceMetric(m) || m.unit === "Mbps");
    });
  }

  function redrawMatrix() {
    closeInspector({ restoreFocus: false });
    const matrixCols = where.value
      ? allMatrixCols.filter((col) => col.backendID === where.value)
      : allMatrixCols;
    if (matrixSortCol >= matrixCols.length) {
      matrixSortCol = -1;
      matrixSortDir = 1;
    }
    const term = search.value.trim().toLocaleLowerCase();
    const wantedProto = protoSelect.value;
    let nodeRows = nodesOrder.map((id, idx) => {
      const name = r.node_names?.[id] || t("节点 {0}", idx + 1);
      const proto = String(r.node_protocols?.[id] || "").trim().toLowerCase();
      const cells = matrixCols.map(
        (col) =>
          byKey.get(JSON.stringify([id, col.backendID, col.itemID])) ||
          missingCell(r, id, col.backendID, col.itemID),
      );
      // Waiting and canceled cells are neither failures nor successes.
      const hasFail = cells.some((m) =>
        ["failed", "timeout", "restricted", "missing"].includes(m.status),
      );
      const hasUnlock = cells.some(
        (m) => isServiceMetric(m) && (m.status === "success" || m.status === "partial"),
      );
      const allOk = cells.length > 0 && cells.every((m) => m.status === "success");
      return { id, idx, name, proto, cells, hasFail, hasUnlock, allOk };
    });

    nodeRows = nodeRows.filter(
      (n) =>
        (!term ||
          n.name.toLocaleLowerCase().includes(term) ||
          n.proto.includes(term)) &&
        (!wantedProto || n.proto === wantedProto),
    );
    for (const x of matrixFilterButtons) {
      const n = nodeRows.filter(quickMatch[x.val]).length;
      x.count.textContent = n;
      // An empty choice cannot be picked (the active one stays usable).
      x.btn.disabled = n === 0 && x.val !== matrixFilter;
    }
    nodeRows = nodeRows.filter(quickMatch[matrixFilter]);

    if (matrixSortCol === -2) {
      nodeRows.sort((a, b) => a.name.localeCompare(b.name, "zh-CN") * matrixSortDir);
    } else if (matrixSortCol >= 0) {
      nodeRows.sort((a, b) => {
        const ma = a.cells[matrixSortCol],
          mb = b.cells[matrixSortCol];
        if (isServiceMetric(ma) || isServiceMetric(mb)) {
          const diff = (unlockRank(ma) - unlockRank(mb)) * matrixSortDir;
          if (diff !== 0) return diff;
          return a.idx - b.idx;
        }
        const va = ma?.status === "success" && ma?.has_value ? ma.value : null;
        const vb = mb?.status === "success" && mb?.has_value ? mb.value : null;
        if (va === null && vb === null) {
          const ta = ma?.status === "success" && ma?.has_text ? ma.text : "";
          const tb = mb?.status === "success" && mb?.has_text ? mb.text : "";
          if (!ta && !tb) return a.idx - b.idx;
          if (!ta) return 1;
          if (!tb) return -1;
          return ta.localeCompare(tb, "zh-CN") * matrixSortDir;
        }
        if (va === null) return 1;
        if (vb === null) return -1;
        return (va - vb) * matrixSortDir;
      });
    }

    currentExportSnapshot = { nodes: nodeRows, cols: matrixCols, listRows: null };

    const size = 50,
      last = Math.max(0, Math.ceil(nodeRows.length / size) - 1);
    page = Math.min(page, last);
    const slice = nodeRows.slice(page * size, (page + 1) * size);
    total.textContent = t("共 {0} 个节点", nodeRows.length);

    if (!slice.length) {
      holder.replaceChildren(
        empty(
          t("没有符合条件的观测。"),
          btn(t("清除筛选"), resetAllFilters, "secondary btn-sm"),
        ),
      );
      return;
    }

    const toggleSort = (colIdx) => {
      const firstDir =
        colIdx >= 0 && isDescFirstCol(matrixCols[colIdx], nodeRows) ? -1 : 1;
      if (matrixSortCol !== colIdx) {
        matrixSortCol = colIdx;
        matrixSortDir = firstDir;
      } else if (matrixSortDir === firstDir) {
        matrixSortDir = -firstDir;
      } else {
        matrixSortCol = -1;
        matrixSortDir = 1;
      }
      redraw();
    };

    const sortArrow = (colIdx) =>
      matrixSortCol === colIdx ? (matrixSortDir === 1 ? " ↑" : " ↓") : "";
    const ariaSort = (colIdx) =>
      matrixSortCol === colIdx
        ? matrixSortDir === 1
          ? "ascending"
          : "descending"
        : "none";

    const headRow = el(
      "tr",
      {},
      el("th", { scope: "col", class: "col-idx nowrap" }, "#"),
      el(
        "th",
        { scope: "col", class: "col-node sticky-col", "aria-sort": ariaSort(-2) },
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
          { scope: "col", class: "col-metric nowrap", "aria-sort": ariaSort(ci) },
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

    // Compute availability across ALL filtered nodes (not just current page).
    // Only finished cells count: waiting, canceled and unselected cells are
    // neither available nor unavailable (R11).
    const okTotals = matrixCols.map(() => 0);
    const doneTotals = matrixCols.map(() => 0);
    for (const nr of nodeRows) {
      nr.cells.forEach((m, ci) => {
        if (!countsForRate(m)) return;
        doneTotals[ci]++;
        if (m.status === "success" || m.status === "partial") okTotals[ci]++;
      });
    }

    const bodyRows = slice.map((nr) => {
      const tds = nr.cells.map((m, ci) => {
        const { text: reason } = measurementReason(m);
        const pill = metricPill(m, { compact: true });
        const clickable = Boolean(
          reason ||
            isServiceMetric(m) ||
            m.service_region ||
            m.evidence ||
            m.site_region ||
            m.failure_owner,
        );
        if (clickable) {
          pill.classList.add("has-detail");
          pill.setAttribute("tabindex", "0");
          pill.setAttribute("role", "button");
          const colTitle = matrixCols[ci].backend
            ? `${matrixCols[ci].label} · ${matrixCols[ci].backend}`
            : matrixCols[ci].label;
          const showDetail = () => openInspector(nr, colTitle, m, pill);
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
          renderNodeName(nr.name, nr.proto),
        ),
        ...tds,
      );
    });

    const summaryRow = el(
      "tr",
      { class: "matrix-summary" },
      el("td", { class: "col-idx" }),
      el(
        "td",
        { class: "col-node sticky-col" },
        nodeRows.length < nodesOrder.length ? t("筛选可用率") : t("整体可用率"),
        doneTotals.some((d) => d < nodeRows.length) &&
          el("small", { class: "rate-done muted" }, t("按已完成计")),
      ),
      okTotals.map((ok, ci) => {
        const done = doneTotals[ci],
          totalCells = nodeRows.length;
        const pct = done ? (100 * ok) / done : 0;
        const toneCls = !done ? "" : pct >= 80 ? "ok" : pct >= 50 ? "warn" : "bad";
        const bar = el("i");
        bar.style.width = pct.toFixed(1) + "%";
        const doneLabel = t("已完成 {0} / {1}", done, totalCells);
        return el(
          "td",
          {
            class: "col-metric nowrap",
            title: t("可用 {0} / 已完成 {1}", ok, done) + " · " + doneLabel,
            "data-ok": ok,
            "data-done": done,
            "data-total": totalCells,
          },
          el(
            "div",
            { class: "rate-cell " + toneCls },
            el("strong", {}, done ? pct.toFixed(1) + "%" : "—"),
            el("span", { class: "rate-bar", "aria-hidden": "true" }, bar),
            done < totalCells && el("small", { class: "rate-done muted" }, doneLabel),
          ),
        );
      }),
    );

    holder.replaceChildren(
      scrollHints(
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
    closeInspector({ restoreFocus: false });
    const term = search.value.trim().toLowerCase();
    const wantedProto = protoSelect.value;
    let rows = all.filter((m) => {
      const proto = String(r.node_protocols?.[m.node_id] || "").trim().toLowerCase();
      return (
        (!term || m.name.toLowerCase().includes(term) || proto.includes(term)) &&
        (!wantedProto || proto === wantedProto) &&
        (!where.value || where.value === m.backend_id) &&
        (!metric.value || m.item_id === metric.value) &&
        (!failure.value
          ? m.status !== "unselected"
          : failure.value === "any" ||
            failure.value === m.status ||
            failure.value === m.failure_owner)
      );
    });
    if (order.value === "original" && isSingleNode) {
      rows = rows
        .map((m, idx) => ({ m, idx }))
        .sort(
          (a, b) =>
            observationCategoryRank(a.m.item_id) - observationCategoryRank(b.m.item_id) ||
            a.idx - b.idx,
        )
        .map((x) => x.m);
    } else if (order.value === "name")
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

    // Build filter/sort-aware snapshot for summary/CSV/node-names export in list mode.
    const seenNodeIds = [];
    const seenSet = new Set();
    for (const m of rows) {
      if (!seenSet.has(m.node_id)) {
        seenSet.add(m.node_id);
        seenNodeIds.push(m.node_id);
      }
    }
    const filteredCols = allMatrixCols.filter(
      (col) =>
        (!where.value || col.backendID === where.value) &&
        (!metric.value || col.itemID === metric.value),
    );
    currentExportSnapshot = {
      nodes: seenNodeIds.map((id, i) => ({
        id,
        idx: i,
        name: r.node_names?.[id] || t("节点 {0}", i + 1),
        proto: String(r.node_protocols?.[id] || "").trim().toLowerCase(),
      })),
      cols: filteredCols.length ? filteredCols : allMatrixCols,
      listRows: rows,
    };

    const size = 50,
      last = Math.max(0, Math.ceil(rows.length / size) - 1);
    page = Math.min(page, last);
    const slice = rows.slice(page * size, (page + 1) * size);
    total.textContent = t("共 {0} 条", rows.length);
    const cols = isSingleNode
      ? multi
        ? [t("后端"), t("指标"), t("结果"), t("状态"), t("说明")]
        : [t("指标"), t("结果"), t("状态"), t("说明")]
      : multi
        ? [t("节点"), t("后端"), t("指标"), t("结果"), t("状态"), t("说明")]
        : [t("节点"), t("指标"), t("结果"), t("状态"), t("说明")];
    const nowrapCols = isSingleNode
      ? multi
        ? [0, 1, 2, 3]
        : [0, 1, 2]
      : multi
        ? [1, 2, 3, 4]
        : [1, 2, 3];
    holder.replaceChildren(
      slice.length
        ? table(
            cols,
            slice.map((m) => {
              const proto = String(r.node_protocols?.[m.node_id] || "")
                .trim()
                .toLowerCase();
              return [
                !isSingleNode && renderNodeName(m.name, proto),
                multi && backendLabel(r, m.backend_id),
                m.label,
                metricPill(m),
                badge(m.status),
                listDetailCell(m),
              ].filter((c) => c !== false);
            }),
            { nowrap: nowrapCols },
          )
        : empty(
            t("没有符合条件的观测。"),
            btn(t("清除筛选"), resetAllFilters, "secondary btn-sm"),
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

  function redraw() {
    if (viewMode === "matrix") redrawMatrix();
    else redrawList();
  }

  for (const n of [search, protoSelect, where, failure, metric, order])
    n.addEventListener("input", () => {
      page = 0;
      redraw();
    });
  for (const c of listOnlyControls) c.hidden = viewMode === "matrix";
  matrixQuickBar.hidden = viewMode !== "matrix";

  const exportCsvBtn = btn(
    t("导出 CSV"),
    () => {
      const snap = currentExportSnapshot;
      if (!snap.nodes.length) {
        show(t("当前筛选没有可导出的节点。"), true);
        return;
      }
      const cols = snap.cols;
      const header = [
        "#",
        t("节点"),
        t("协议"),
        ...cols.map((c) => (c.backend ? `${c.label} (${c.backend})` : c.label)),
      ];
      const csvRows = [header.map(csvCell).join(",")];
      snap.nodes.forEach((nr, i) => {
        const vals = cols.map((col) => {
          const m = byKey.get(JSON.stringify([nr.id, col.backendID, col.itemID]));
          if (!m) return statusName(missingCell(r, nr.id, col.backendID, col.itemID).status);
          return m.status === "success" || m.status === "partial"
            ? formatValue(m)
            : statusName(m.status);
        });
        csvRows.push(
          [i + 1, nr.name, nr.proto ? nr.proto.toUpperCase() : "", ...vals]
            .map(csvCell)
            .join(","),
        );
      });
      triggerCSVDownload(csvRows.join("\r\n"), filename + ".csv");
      show(t("已导出 {0} 个节点到 CSV。", snap.nodes.length));
    },
    "secondary btn-sm",
    "download",
  );
  const copyNamesBtn = btn(
    t("复制节点名"),
    () => {
      const names = currentExportSnapshot.nodes.map((nr) => nr.name).filter(Boolean);
      if (!names.length) {
        show(t("当前筛选没有命中节点。"), true);
        return;
      }
      copyText(names.join("\n"), t("已复制 {0} 个命中节点名。", names.length));
    },
    "secondary btn-sm",
    "copy",
  );

  // Nothing measured, or nothing succeeded: explain instead of leaving the
  // reader with an empty or all-red table.
  const tried = all.filter((m) => m.status !== "unselected" && !unfinished(m));
  const anyOk = tried.some((m) => m.status === "success" || m.status === "partial");
  const nothing = !(r.measurements || []).length;
  const stillRunning = Boolean(r.state) && !terminal(r.state);
  if (nothing && stillRunning)
    return panel(
      null,
      sectionHead([t("节点观测"), "activity"]),
      empty(t("暂无已出结果，后端回报后会显示在这里。")),
    );
  const reasons = [
    ...tried
      .filter(
        (m) =>
          !["success", "partial"].includes(m.status) &&
          !unfinished(m) &&
          !(nothing && m.status === "missing"),
      )
      .reduce((acc, m) => {
        const text = measurementReason(m).text || statusName(m.status);
        return acc.set(text, (acc.get(text) || 0) + 1);
      }, new Map()),
    ...(r.backend_runs || [])
      .filter((run) => run.failure)
      .map((run) => [
        backendLabel(r, run.backend_id) +
          " · " +
          (readableReason(run.failure.message || run.failure.code).text ||
            statusName(run.state)),
        0,
      ]),
  ]
    .sort((a, b) => b[1] - a[1])
    .slice(0, 4);
  const explanation =
    (nothing || (!anyOk && !stillRunning)) &&
    el(
      "div",
      { class: "empty report-empty", role: "status" },
      icon("alert", "icon empty-icon"),
      el(
        "p",
        {},
        el(
          "strong",
          {},
          nothing ? t("本次任务没有测量结果") : t("全部检测项均未成功"),
        ),
      ),
      el(
        "p",
        { class: "muted" },
        nothing
          ? t("执行后端没有回报任何测量，常见原因是任务被取消、后端离线或节点无法连接。")
          : t("所有节点的检测项都失败或无结果，主要原因如下；可检查节点或稍后复测。"),
      ),
      reasons.length > 0 &&
        el(
          "ul",
          { class: "reason-summary" },
          reasons.map(([text, n]) =>
            el("li", {}, el("span", {}, text), n > 0 && el("span", { class: "pill-count" }, "× " + n)),
          ),
        ),
      (retest || retestFailed) &&
        el(
          "div",
          { class: "actions" },
          retestFailed &&
            btn(t("仅复测失败节点"), retestFailed, "secondary", "refresh"),
          retest && btn(t("一键复测"), retest, "primary", "refresh"),
        ),
    );
  if (nothing)
    return panel(null, sectionHead([t("节点观测"), "activity"]), explanation);
  redraw();

  let singleNodeHeader = null;
  if (isSingleNode && nodesOrder.length === 1) {
    const sid = nodesOrder[0];
    const sName = r.node_names?.[sid] || t("节点 {0}", 1);
    const sProto = String(r.node_protocols?.[sid] || "").trim().toLowerCase();
    const sTried = tried.filter((m) => m.node_id === sid);
    const sOk = sTried.filter((m) => m.status === "success" || m.status === "partial").length;
    const sFail = sTried.filter((m) => ["failed", "timeout"].includes(m.status)).length;
    const sRestricted = sTried.filter((m) => m.status === "restricted").length;
    singleNodeHeader = el(
      "div",
      { class: "obs-single-header" },
      el(
        "div",
        { class: "obs-single-identity" },
        el("span", { class: "obs-single-name" }, ...withFlags(sName)),
        sProto && el("span", { class: "proto-tag" }, sProto.toUpperCase()),
      ),
      el(
        "div",
        { class: "obs-single-stats" },
        el(
          "span",
          { class: "chip" + (sOk === sTried.length && sTried.length ? " ok" : "") },
          icon("check"),
          t("通过 {0} / {1}", sOk, sTried.length),
        ),
        sRestricted > 0 &&
          el("span", { class: "chip warn" }, icon("alert"), t("受限 {0}", sRestricted)),
        sFail > 0 &&
          el("span", { class: "chip bad" }, icon("x"), t("失败 {0}", sFail)),
      ),
    );
  }

  return panel(
    null,
    sectionHead(
      [t("节点观测"), "activity"],
      null,
      exportCsvBtn,
      copyNamesBtn,
      modeSwitch,
    ),
    explanation,
    singleNodeHeader,
    el(
      "div",
      { class: "filters" },
      !isSingleNode && field(t("节点"), search),
      protoField,
      whereField,
      matrixQuickBar,
      ...listOnlyControls,
    ),
    total,
    holder,
    drawer,
  );
}
function classifyComparison(m, n) {
  if (!m || !n) return "other";
  if (isServiceMetric(m) || isServiceMetric(n)) {
    const ra = unlockRank(m),
      rb = unlockRank(n);
    if (ra > rb) return "up";
    if (ra < rb) return "down";
    if (m.status === n.status && (m.service_region || "") === (n.service_region || ""))
      return "same";
    return "other";
  }
  if (m.unit === n.unit && m.has_value && n.has_value) {
    const diff = m.value - n.value;
    if (Math.abs(diff) < 1e-9 && m.status === n.status) return "same";
    if (m.unit === "ms" || m.item_id === "latency.loss" || m.unit === "%") {
      return diff < 0 ? "up" : "down";
    }
    if (m.unit === "Mbps") {
      return diff > 0 ? "up" : "down";
    }
    return diff === 0 ? "same" : "other";
  }
  if (m.status === n.status && formatValue(m) === formatValue(n)) return "same";
  if (m.status === "success" && n.status !== "success") return "up";
  if (m.status !== "success" && n.status === "success") return "down";
  return "other";
}
function compareReportsDetailed(a, b) {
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
    entries = [];
  let up = 0,
    down = 0,
    same = 0;
  const append = (r, m, valueA, valueB, verdict, kind) => {
    if (kind === "up") up++;
    else if (kind === "down") down++;
    else if (kind === "same") same++;
    entries.push({
      kind,
      row: [
        r.node_names?.[m.node_id] || t("未命名节点"),
        backendLabel(r, m.backend_id),
        labels(r).get(m.item_id) || m.item_id,
        valueA,
        valueB,
        verdict,
      ],
    });
  };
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
    const verdict = !unique
      ? t("节点无法唯一匹配")
      : !n
        ? t("对照任务无此后端或项目")
        : !compatible
          ? t("单位不同")
          : delta;
    const kind = unique && n && compatible ? classifyComparison(m, n) : "other";
    append(
      a,
      m,
      formatValue(m) + " · " + statusName(m.status),
      n ? formatValue(n) + " · " + statusName(n.status) : "—",
      verdict,
      kind,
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
        "other",
      );
  return { entries, up, down, same };
}
export function compareReports(a, b) {
  return compareReportsDetailed(a, b).entries.map((e) => e.row);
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
    options.map((x) => {
      const nodeCnt = x.progress?.nodes_total;
      return [
        x.task_id,
        [
          shortDate(x.created_at || x.updated_at),
          taskName(x),
          nodeCnt ? t("{0} 个节点", nodeCnt) : "",
        ]
          .filter(Boolean)
          .join(" · "),
      ];
    }),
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
          const detailed = compareReportsDetailed(result, other);
          let onlyChanges = false;
          const onlyChangesBox = check("only_changes", t("仅看变化"), false);
          const tableHost = el("div", {});
          const renderDiffTable = () => {
            const visible = onlyChanges
              ? detailed.entries.filter((e) => e.kind !== "same")
              : detailed.entries;
            if (!visible.length) {
              tableHost.replaceChildren(
                empty(
                  onlyChanges
                    ? t("两次测量结果完全一致，没有指标变化。")
                    : t("这两项任务均无测量。"),
                ),
              );
              return;
            }
            const formatted = visible.map((e) => {
              const cls =
                e.kind === "up"
                  ? "diff-up"
                  : e.kind === "down"
                    ? "diff-down"
                    : e.kind === "same"
                      ? "diff-same"
                      : "";
              const verdictNode = cls
                ? el("span", { class: cls }, e.row[5])
                : e.row[5];
              return [...e.row.slice(0, 5), verdictNode];
            });
            tableHost.replaceChildren(
              table(
                [
                  t("节点"),
                  t("后端"),
                  t("项目"),
                  t("当前任务"),
                  t("对照任务"),
                  t("差值（对照−当前）"),
                ],
                formatted,
                { nowrap: [2] },
              ),
            );
          };
          onlyChangesBox.querySelector("input").addEventListener("change", (e) => {
            onlyChanges = e.target.checked;
            renderDiffTable();
          });
          renderDiffTable();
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
            el(
              "div",
              { class: "diff-summary" },
              el(
                "div",
                { class: "chips" },
                el("span", { class: "chip ok diff-up" }, t("提升 {0}", detailed.up)),
                el("span", { class: "chip bad diff-down" }, t("退步 {0}", detailed.down)),
                el("span", { class: "chip diff-same" }, t("不变 {0}", detailed.same)),
              ),
              onlyChangesBox,
            ),
            tableHost,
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
function speedReadout(m) {
  const upload = m.item_id === "bandwidth.upload";
  const valid =
    m.status === "success" && m.has_value && Number.isFinite(m.value);
  const samples = valid ? m.samples || [] : [];
  const peak = samples.reduce((p, s) => Math.max(p, s.value), 0);
  const totalNs = samples.length ? samples[samples.length - 1].offset : 0;
  const durText = formatDurationNs(totalNs);
  const metaParts = [
    durText,
    samples.length > 0 &&
      t(samples.length === 1 ? "1 段采样" : "{0} 段采样", samples.length),
  ].filter(Boolean);

  const defaultSummary = samples.length
    ? t("峰值") + " " + peak.toFixed(2) + " Mbps"
    : t("无速率样本");
  const hoverLabel = el("span", { class: "speed-hover-readout" }, "");

  let chart = null;
  let pinnedSlot = null;
  let pinnedTip = "";
  const showSample = (tip) => {
    hoverLabel.textContent = tip;
    hoverLabel.classList.toggle("active", Boolean(tip));
  };
  if (samples.length === 1) {
    const gauge = el("i");
    gauge.style.width = "100%";
    chart = el(
      "div",
      { class: "speed-single-gauge", "aria-label": t("分段速率") },
      el("div", { class: "speed-gauge-track" }, gauge),
    );
  } else if (samples.length > 1) {
    const plot = el("div", {
      class: "speed-bars",
      role: "group",
      "aria-label": t("分段速率"),
    });
    if (peak > 0 && valid && m.value > 0) {
      const avgPct = Math.min(100, Math.max(0, (100 * m.value) / peak));
      const avgLine = el("div", {
        class: "speed-avg-line",
        "aria-hidden": "true",
      });
      avgLine.style.bottom = avgPct.toFixed(1) + "%";
      plot.append(avgLine);
    }
    samples.forEach((s) => {
      const pct =
        peak > 0 && s.value > 0 ? Math.max(6, (100 * s.value) / peak) : 0;
      const tip =
        (s.offset / 1e9).toFixed(2) + " s · " + numeric(s.value) + " Mbps";
      const fill = el("span", { class: "speed-bar-fill" });
      fill.style.height = pct.toFixed(1) + "%";
      const slot = el(
        "div",
        {
          class: "speed-bar-slot",
          title: tip,
          tabindex: "0",
          role: "button",
          "aria-label": tip,
          "aria-pressed": "false",
        },
        fill,
      );
      const togglePin = () => {
        if (pinnedSlot === slot) {
          pinnedSlot.classList.remove("is-selected");
          pinnedSlot.setAttribute("aria-pressed", "false");
          pinnedSlot = null;
          pinnedTip = "";
          showSample("");
          return;
        }
        if (pinnedSlot) {
          pinnedSlot.classList.remove("is-selected");
          pinnedSlot.setAttribute("aria-pressed", "false");
        }
        pinnedSlot = slot;
        pinnedTip = tip;
        slot.classList.add("is-selected");
        slot.setAttribute("aria-pressed", "true");
        showSample(tip);
      };
      slot.addEventListener("mouseenter", () => showSample(tip));
      slot.addEventListener("mouseleave", () => showSample(pinnedTip));
      slot.addEventListener("focus", () => showSample(tip));
      slot.addEventListener("blur", () => showSample(pinnedTip));
      slot.addEventListener("click", togglePin);
      slot.addEventListener("keydown", (e) => {
        if (e.key === "Enter" || e.key === " ") {
          e.preventDefault();
          togglePin();
        }
      });
      plot.append(slot);
    });
    chart = el("div", { class: "speed-chart-box" }, plot);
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
        icon(upload ? "upload" : "download"),
        upload ? t("平均上传") : t("平均下载"),
      ),
      metaParts.length > 0 &&
        el("span", { class: "speed-dur" }, metaParts.join(" · ")),
    ),
    el(
      "div",
      { class: "speed-metric-row" },
      el(
        "div",
        { class: "speed-value" },
        valid ? m.value.toFixed(2) : statusName(m.status),
        valid && el("small", {}, "Mbps"),
      ),
      el("span", { class: "speed-peak" }, defaultSummary),
    ),
    chart,
    samples.length > 1 && el("small", { class: "speed-foot" }, hoverLabel),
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
function openLightbox({
  getSrc,
  getDownload,
  count,
  getPage,
  setPage,
  isDark = () => false,
  returnFocus = null,
}) {
  const prevFocus =
    returnFocus ||
    (document.activeElement &&
    document.activeElement !== document.body &&
    document.activeElement !== document.documentElement
      ? document.activeElement
      : null);
  let zoomed = false;
  let closed = false;
  const inerted = [];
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
      onclick: () => close(true),
    },
    icon("close"),
  );
  const stage = el(
    "div",
    {
      class: "lightbox-stage",
      onclick: (e) => {
        if (e.target === stage) close(true);
      },
    },
    img,
  );
  img.addEventListener("click", () => {
    zoomed = !zoomed;
    img.classList.toggle("zoomed", zoomed);
  });
  const dialog = el(
    "div",
    {
      class: "lightbox-backdrop",
      role: "dialog",
      "aria-modal": "true",
      "aria-label": t("查看报告原图"),
      onclick: (e) => {
        if (e.target === dialog) close(true);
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
  function sync() {
    zoomed = false;
    img.classList.remove("zoomed");
    const dark = Boolean(isDark());
    dialog.classList.toggle("dark-canvas", dark);
    img.classList.toggle("dark-canvas", dark);
    img.src = getSrc();
    dlLink.href = getSrc();
    dlLink.download = getDownload();
    rawLink.href = getSrc();
    pageText.textContent = getPage() + " / " + count;
    prevBtn.disabled = getPage() <= 1;
    nextBtn.disabled = getPage() >= count;
  }
  const focusables = () =>
    [
      ...dialog.querySelectorAll(
        'button, a[href], input, select, textarea, [tabindex]:not([tabindex="-1"])',
      ),
    ].filter((n) => !n.disabled && n.getClientRects().length);
  function onKey(e) {
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      close(true);
    } else if (e.key === "Tab") {
      const items = focusables();
      if (!items.length) return;
      const first = items[0],
        last = items[items.length - 1];
      const inside = dialog.contains(document.activeElement);
      if (e.shiftKey && (!inside || document.activeElement === first)) {
        e.preventDefault();
        last.focus();
      } else if (!e.shiftKey && (!inside || document.activeElement === last)) {
        e.preventDefault();
        first.focus();
      }
    } else if (e.key === "ArrowLeft" && count > 1 && getPage() > 1) {
      setPage(getPage() - 1);
      sync();
    } else if (e.key === "ArrowRight" && count > 1 && getPage() < count) {
      setPage(getPage() + 1);
      sync();
    }
  }
  function close(restoreFocus = true) {
    if (closed) return;
    closed = true;
    document.removeEventListener("keydown", onKey, true);
    for (const n of inerted) n.inert = false;
    dialog.remove();
    if (!document.querySelector(".modal-backdrop, .lightbox-backdrop")) {
      document.documentElement.classList.remove("modal-open");
    }
    window.dispatchEvent(new Event("tide-overlay-change"));
    if (restoreFocus && prevFocus?.isConnected && typeof prevFocus.focus === "function") {
      prevFocus.focus({ preventScroll: true });
    }
  }
  dialog.__closeModal = () => close(true);
  dialog.__forceClose = () => close(false);
  for (const n of document.body.children) {
    if (n.inert || n.tagName === "SCRIPT" || n.id === "notice") continue;
    n.inert = true;
    inerted.push(n);
  }
  document.documentElement.classList.add("modal-open");
  sync();
  document.body.append(dialog);
  window.dispatchEvent(new Event("tide-overlay-change"));
  document.addEventListener("keydown", onKey, true);
  closeBtn.focus();
}
function buildTextSummary(result, status, snapshot = null) {
  const namesMap = labels(result);
  const byKey = new Map(
    (result.measurements || []).map((m) => [
      JSON.stringify([m.node_id, m.backend_id, m.item_id]),
      m,
    ]),
  );
  const selected = result.selected_items || [];
  const backends = result.backends || [];
  const multi = backends.length > 1;
  const lines = [
    `${t("汐音")} · ${taskName(status)} (${shortDate(result.created_at || status.created_at)})`,
    "",
  ];
  const nodeList = snapshot?.nodes
    ? snapshot.nodes
    : (result.node_order || []).map((id, idx) => ({
        id,
        idx,
        name: result.node_names?.[id] || t("节点 {0}", idx + 1),
        proto: String(result.node_protocols?.[id] || "").trim().toLowerCase(),
      }));
  const cols = snapshot?.cols
    ? snapshot.cols
    : selected.flatMap((itemID) =>
        backends.map((backendID) => ({
          itemID,
          backendID,
          label: namesMap.get(itemID) || itemID,
          backend: multi ? backendLabel(result, backendID) : "",
        })),
      );
  nodeList.forEach((nr, i) => {
    const proto = nr.proto ? ` [${nr.proto.toUpperCase()}]` : "";
    const parts = [];
    for (const col of cols) {
      const m = byKey.get(JSON.stringify([nr.id, col.backendID, col.itemID]));
      if (!m) continue;
      const bPrefix = col.backend ? `[${col.backend}] ` : "";
      const val =
        m.status === "success" || m.status === "partial"
          ? formatValue(m)
          : statusName(m.status);
      parts.push(`${bPrefix}${col.label}: ${val}`);
    }
    lines.push(`${i + 1}. ${nr.name}${proto} — ${parts.join(" | ")}`);
  });
  return lines.join("\n");
}

export async function detail(id, status, signal, number) {
  const path = "/v1/tasks/" + enc(id);
  const live = !terminal(status.state);
  const back = { back: [t("返回历史"), "history"] };
  if (live) {
    // The status endpoint adds per-backend runs (the bookmark lookup does not).
    try {
      const fresh = await api(path, { signal });
      if (terminal(fresh.state)) return detail(id, fresh, signal, number);
      status = fresh;
    } catch (error) {
      if (signal.aborted) throw error;
    }
  }
  if (live) {
    let latestState = status.state;
    let cancelPending = false;
    const cancelBtn = el(
      "button",
      { type: "button", class: "danger" },
      icon("stop"),
      t("取消任务"),
    );
    const syncCancelBtn = (st = latestState) => {
      latestState = st;
      const canceling = cancelPending || ["canceling", "cancelling"].includes(st);
      cancelBtn.disabled = canceling;
      cancelBtn.replaceChildren(
        icon(canceling ? "clock" : "stop"),
        canceling ? t("正在取消…") : t("取消任务"),
      );
    };
    cancelBtn.addEventListener("click", async () => {
      if (cancelBtn.disabled) return;
      const confirmed = await confirmDialog({
        title: t("取消测试任务"),
        message: t("停止这项任务？已完成的测量会保留。"),
        confirmText: t("确认停止"),
        danger: true,
      });
      if (!confirmed || !cancelBtn.isConnected) return;
      cancelPending = true;
      cancelBtn.setAttribute("aria-busy", "true");
      syncCancelBtn(latestState);
      try {
        await post(path + "/cancel");
        latestState = "canceling";
        cancelBtn.removeAttribute("aria-busy");
        syncCancelBtn("canceling");
        reload();
      } catch (error) {
        cancelPending = false;
        cancelBtn.removeAttribute("aria-busy");
        syncCancelBtn(latestState);
        if (error.name !== "AbortError") {
          show(error.message || t("操作失败，请稍后重试。"), true);
        }
      }
    });
    const stateBadge = el("span", { class: "progress-state" });
    // Title area: what is tested, where the nodes came from, when it started
    // and its state; the actions (cancel, later report/retest) sit beside it.
    const headState = el("span", { class: "progress-meta-state" });
    const headStart = el("span", { class: "progress-meta-start" });
    const metaItem = (label, value) =>
      el(
        "span",
        { class: "progress-meta-item" },
        el("span", { class: "progress-meta-label" }, label + t("：")),
        value,
      );
    const headActions = el("span", { class: "progress-head-actions", hidden: true });
    const sourceText = taskSource(status);
    const headMeta = el(
      "span",
      { class: "progress-meta" },
      el("strong", { class: "progress-meta-name" }, taskName(status)),
      sourceText && metaItem(t("来源"), el("span", { class: "progress-meta-source" }, sourceText)),
      headStart,
      metaItem(t("状态"), headState),
    );
    const paintHead = (current) => {
      const started = current.progress?.started_at;
      headStart.replaceChildren(
        started
          ? metaItem(t("开始时间"), shortDate(started))
          : metaItem(
              t("提交时间"),
              shortDate(current.created_at || status.created_at) + " " + t("（尚未开始）"),
            ),
      );
      if (headState.dataset.state !== current.state) {
        headState.dataset.state = current.state;
        headState.replaceChildren(badge(current.state));
      }
    };
    const big = el("strong", { class: "progress-percent" }, "—");
    const bigCaption = el("span", { class: "progress-caption muted" });
    const bar = el("progress", { class: "bar", "aria-label": t("检测进度") });
    const connection = el("p", { class: "hint", role: "status" });
    const waiting = el(
      "p",
      { class: "note plain progress-waiting", hidden: true },
      icon("clock"),
      el("span", {}, t("任务已提交，等待执行后端领取…")),
    );
    const cell = (label, tone, unit = "") => {
      const value = el("strong", {}, "—");
      return {
        value,
        node: el(
          "div",
          { class: "progress-stat" + (tone ? " " + tone : "") },
          el("span", {}, label),
          value,
          unit && el("small", { class: "progress-unit" }, unit),
        ),
      };
    };
    // Every count names its unit: check items (node × item × backend) or
    // nodes. Success + failure + skipped never exceed the item total.
    const itemsCell = cell(t("检测项"), "", t("已完成 / 总数")),
      nodesCell = cell(t("节点"), "", t("全部后端完成 / 总数")),
      okCell = cell(t("成功"), "ok", t("检测项")),
      failCell = cell(t("失败"), "bad", t("检测项")),
      skipCell = cell(t("跳过"), "", t("检测项")),
      timeCell = cell(t("已用时"));
    const backendProgress = el("div", { class: "backend-progress-grid" });
    const runsPanel = panel(
      null,
      sectionHead([t("各后端执行情况"), "server"]),
      backendProgress,
    );
    const doneHost = el("div", { class: "progress-done", hidden: true, role: "status" });
    // Results so far: missing cells of running backends show as waiting.
    const liveResults = el("div", { class: "flow" });
    let liveLoaded = false;
    const loadLiveResults = async () => {
      liveResults.replaceChildren(note(t("正在加载已出结果…"), "plain"));
      try {
        const partial = await api(path + "/result", { signal });
        if (signal.aborted) return;
        liveResults.replaceChildren(
          btn(t("刷新结果"), loadLiveResults, "ghost btn-sm", "refresh"),
          measurements(partial, { signal }),
        );
        liveLoaded = true;
      } catch (error) {
        if (!signal.aborted)
          liveResults.replaceChildren(note(error.message || t("操作失败，请稍后重试。"), "bad"));
      }
    };
    const liveFold = el(
      "details",
      { class: "fold-card live-results" },
      el("summary", {}, t("查看已出结果")),
      liveResults,
    );
    liveFold.addEventListener("toggle", () => {
      if (liveFold.open && !liveLoaded) loadLiveResults();
    });
    let startedAt = null;
    const paintElapsed = () => {
      if (!startedAt) {
        timeCell.value.textContent = "—";
        return;
      }
      const s = Math.max(0, Math.floor((Date.now() - startedAt) / 1000));
      const hh = Math.floor(s / 3600),
        mm = Math.floor((s % 3600) / 60),
        ss = String(s % 60).padStart(2, "0");
      timeCell.value.textContent = hh
        ? hh + ":" + String(mm).padStart(2, "0") + ":" + ss
        : mm + ":" + ss;
    };
    const finishedOf = (p) => (p.done || 0) + (p.failed || 0) + (p.skipped || 0);
    const runReason = (run) =>
      run?.failure ? readableReason(run.failure.message || run.failure.code).text : "";
    const paint = (current) => {
      const p = current.progress || {};
      const finished = Math.min(finishedOf(p), p.total || 0);
      const overallPct = p.total ? Math.floor((100 * finished) / p.total) : 0;
      syncCancelBtn(current.state);
      paintHead(current);
      if (stateBadge.dataset.state !== current.state) {
        stateBadge.dataset.state = current.state;
        stateBadge.replaceChildren(badge(current.state));
      }
      big.textContent = p.total ? overallPct + "%" : t("准备中");
      bigCaption.textContent = p.total
        ? t("检测项 {0} / {1} 已完成", finished, p.total)
        : "";
      bar.max = Math.max(1, p.total || 0);
      if (p.total) bar.value = finished;
      else bar.removeAttribute("value");
      itemsCell.value.textContent = p.total ? finished + " / " + p.total : "—";
      nodesCell.value.textContent = p.nodes_total
        ? (p.nodes_done || 0) + " / " + p.nodes_total
        : "—";
      okCell.value.textContent = p.done || 0;
      failCell.value.textContent = p.failed || 0;
      skipCell.value.textContent = p.skipped || 0;
      failCell.node.classList.toggle("is-zero", !p.failed);
      const started = p.started_at ? Date.parse(p.started_at) : NaN;
      startedAt = Number.isFinite(started) ? started : null;
      paintElapsed();
      waiting.hidden = terminal(current.state) || !(current.state === "pending" || !startedAt);
      const runs = current.backend_runs || [];
      const split = current.backend_progress || {};
      runsPanel.hidden = !runs.length;
      backendProgress.replaceChildren(
        ...runs.map((run) => {
          const bp = split[run.backend_id];
          const runDone = ["completed", "partial", "failed", "offline"].includes(run.state);
          const runActive = run.state === "running" || run.state === "reconciling";
          let pct;
          if (bp && bp.total > 0) pct = Math.floor((100 * Math.min(finishedOf(bp), bp.total)) / bp.total);
          else pct = runDone ? 100 : runActive ? Math.max(8, overallPct) : 0;
          const fill = el("i");
          fill.style.width = pct + "%";
          const counts = bp
            ? el(
                "div",
                { class: "backend-progress-counts" },
                el(
                  "span",
                  {},
                  t("检测项 {0} / {1}", Math.min(finishedOf(bp), bp.total || 0), bp.total || 0),
                ),
                el("span", {}, t("节点 {0} / {1}", bp.nodes_done || 0, bp.nodes_total || 0)),
                el("span", { class: "ok" }, t("成功 {0}", bp.done || 0)),
                el("span", { class: bp.failed ? "bad" : "" }, t("失败 {0}", bp.failed || 0)),
                bp.skipped > 0 && el("span", {}, t("跳过 {0}", bp.skipped)),
              )
            : null;
          const reason = runReason(run);
          return el(
            "div",
            { class: "backend-progress-card", "data-backend": run.backend_id },
            el(
              "div",
              { class: "backend-progress-main" },
              el("strong", {}, backendLabel(current, run.backend_id)),
              el(
                "small",
                { class: "muted" },
                [t("第 {0} 次执行", run.attempt || 1), (bp || runDone || runActive) && pct + "%"]
                  .filter(Boolean)
                  .join(" · "),
              ),
              el(
                "div",
                { class: "backend-progress-bar", "aria-hidden": "true" },
                fill,
              ),
              counts,
              reason && el("small", { class: "run-reason" }, reason),
            ),
            badge(run.state),
          );
        }),
      );
    };
    // finish replaces the live controls once the task has ended: the report
    // is one click away, and a failed or canceled task says why and offers a
    // new run.
    const finish = (current) => {
      paint(current);
      clearInterval(clock);
      cancelBtn.hidden = true;
      waiting.hidden = true;
      const ok = current.state === "completed" || current.state === "partial";
      const reason = current.failure
        ? readableReason(current.failure.message || current.failure.code).text
        : "";
      const viewBtn = btn(t("查看报告"), () => reload(), ok ? "primary" : "secondary", "eye");
      doneHost.hidden = false;
      doneHost.replaceChildren(
        el(
          "div",
          { class: "progress-done-head" },
          icon(ok ? "ok" : "alert", "icon section-icon"),
          el(
            "strong",
            {},
            current.state === "canceled"
              ? t("任务已取消")
              : current.state === "failed"
                ? t("任务未完成")
                : current.state === "partial"
                  ? t("检测已结束，部分项目未成功")
                  : t("检测已完成"),
          ),
        ),
        reason && note(reason, current.state === "canceled" ? "warn" : "bad"),
      );
      // The finished task's actions replace the cancel button in the title.
      headActions.hidden = false;
      headActions.replaceChildren(
        !ok &&
          btn(
            t("重新测试"),
            async () => {
              const next = await post(path + "/retest");
              openBookmark("report", next.report_number);
            },
            "primary",
            "refresh",
          ),
        viewBtn,
      );
      if (document.activeElement === document.body || !document.activeElement || cancelBtn.contains(document.activeElement))
        viewBtn.focus({ preventScroll: true });
    };
    paint(status);
    const clock = setInterval(paintElapsed, 1000);
    let timer = 0;
    let ended = false;
    const scheduleRefresh = (ms) => {
      clearTimeout(timer);
      if (signal.aborted || document.hidden || ended) return;
      timer = setTimeout(refresh, ms);
    };
    async function refresh() {
      if (signal.aborted || document.hidden || ended) return;
      try {
        const current = await api(path, { signal });
        if (signal.aborted) return;
        if (terminal(current.state)) {
          ended = true;
          finish(current);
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
      scheduleRefresh(2000);
    }
    const onVisibility = () => {
      if (document.hidden) clearTimeout(timer);
      else refresh();
    };
    document.addEventListener("visibilitychange", onVisibility);
    scheduleRefresh(1500);
    signal.addEventListener(
      "abort",
      () => {
        clearTimeout(timer);
        clearInterval(clock);
        document.removeEventListener("visibilitychange", onVisibility);
      },
      { once: true },
    );
    return [
      head(t("任务进度"), headMeta, back, cancelBtn, headActions),
      panel(
        null,
        sectionHead([t("执行进度"), "activity"], null, stateBadge),
        el(
          "div",
          { class: "progress-box" },
          el("div", { class: "progress-numbers" }, big, bigCaption),
          bar,
          el(
            "div",
            { class: "progress-stats" },
            [itemsCell, nodesCell, okCell, failCell, skipCell, timeCell].map((c) => c.node),
          ),
          waiting,
          connection,
          doneHost,
        ),
      ),
      runsPanel,
      panel(null, liveFold),
    ];
  }
  const [result, userPrefs, catalogDefaults] = await Promise.all([
    api(path + "/result", { signal }),
    api("/v1/preferences", { signal }).catch(() => ({})),
    api("/v1/catalog" + groupQuery(), { signal }).catch(() => ({})),
  ]);
  const keys = result.node_order || [],
    all = result.measurements || [],
    failed = new Set(
      all
        .filter((m) => ["failed", "timeout"].includes(m.status))
        .map((m) => m.node_id),
    );
  const expectedPerNode =
    (result.selected_items || []).length * (result.backends || []).length;
  const nodeMeasCounts = new Map();
  for (const m of all) {
    nodeMeasCounts.set(m.node_id, (nodeMeasCounts.get(m.node_id) || 0) + 1);
  }
  const retestableFailed = new Set(failed);
  for (const nid of keys) {
    const count = nodeMeasCounts.get(nid) || 0;
    if (count === 0 || (expectedPerNode > 0 && count < expectedPerNode)) {
      retestableFailed.add(nid);
    }
  }
  // The availability rate only counts finished cells: waiting (backend still
  // running) and canceled cells are not in the denominator (R11).
  const cellsAll = observations(result).filter((m) => m.status !== "unselected");
  const cellsDone = cellsAll.filter((m) => !unfinished(m));
  const okCount = cellsDone.filter(
    (m) => m.status === "success" || m.status === "partial",
  ).length;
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

  // PNG Report Appearance Customizer state (user report_prefs > instance report_defaults > built-in 2x light)
  const instReport = catalogDefaults?.report_defaults || {};
  const savedReport = userPrefs?.report_prefs || {};
  const defaultReportStyle = {
    theme: instReport.theme || "light",
    scale: instReport.scale === 1 ? 1 : 2,
    sort_by: instReport.sort_by || "original",
    title: instReport.title || "",
    brand: instReport.brand || "",
    footer: instReport.footer || "",
    mask_ip: instReport.mask_ip !== false,
    page_size: instReport.page_size > 0 ? instReport.page_size : 50,
    hide_columns: Array.isArray(instReport.hide_columns)
      ? instReport.hide_columns
      : [],
  };
  const effectiveReport = {
    theme: savedReport.theme || instReport.theme || "light",
    scale:
      savedReport.scale === 1 || savedReport.scale === 2
        ? savedReport.scale
        : instReport.scale === 1
          ? 1
          : 2,
    sort_by: result.sort_by || savedReport.sort_by || instReport.sort_by || "original",
    title: savedReport.title || instReport.title || "",
    brand: savedReport.brand || instReport.brand || "",
    footer: savedReport.footer || instReport.footer || "",
    mask_ip:
      savedReport.mask_ip !== undefined
        ? Boolean(savedReport.mask_ip)
        : instReport.mask_ip !== false,
    page_size:
      savedReport.page_size > 0
        ? savedReport.page_size
        : instReport.page_size > 0
          ? instReport.page_size
          : 50,
    hide_columns: Array.isArray(savedReport.hide_columns)
      ? savedReport.hide_columns
      : Array.isArray(instReport.hide_columns)
        ? instReport.hide_columns
        : [],
  };
  const styleState = {
    theme: effectiveReport.theme,
    scale: effectiveReport.scale,
    sort_by: effectiveReport.sort_by,
    title: effectiveReport.title,
    brand: effectiveReport.brand,
    footer: effectiveReport.footer,
    mask_ip: effectiveReport.mask_ip,
    page_size: effectiveReport.page_size,
    hide_columns: new Set(effectiveReport.hide_columns),
    page: 1,
  };

  function totalReportPages() {
    const sz = Math.max(1, Number(styleState.page_size || 50));
    return Math.max(1, Math.ceil(keys.length / sz));
  }

  function buildReportImageURL(pageNum = styleState.page) {
    const params = new URLSearchParams();
    params.set("scale", String(styleState.scale));
    params.set("theme", styleState.theme);
    params.set("lang", lang);
    if (styleState.title.trim()) params.set("title", styleState.title.trim());
    if (styleState.brand.trim()) params.set("brand", styleState.brand.trim());
    if (styleState.footer.trim()) params.set("footer", styleState.footer.trim());
    params.set("sort_by", styleState.sort_by || "original");
    params.set("hide_columns", [...styleState.hide_columns].join(","));
    params.set("mask_ip", String(styleState.mask_ip));
    if (styleState.page_size > 0)
      params.set("page_size", String(styleState.page_size));
    if (pageNum > 1) params.set("page", String(pageNum));
    return downloadPath + "/image.png?" + params.toString();
  }

  function currentDownloadName(pageNum = styleState.page) {
    const pages = totalReportPages();
    return pages > 1 ? `${filename}-p${pageNum}.png` : `${filename}.png`;
  }

  const png = el(
    "a",
    {
      class: "secondary btn-sm",
      href: buildReportImageURL(1),
      download: currentDownloadName(1),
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
  const pngLoading = el(
    "div",
    { class: "png-loading", hidden: true, role: "status" },
    el("span", { class: "png-loading-pill" }, t("正在生成报告图…")),
  );
  let imgReqSeq = 0;
  let lastLoadedHref = "";
  function loadReportImage(href, { force = false } = {}) {
    const seq = ++imgReqSeq;
    if (!force && href === lastLoadedHref && !image.hidden) {
      pngLoading.hidden = true;
      return;
    }
    pngLoading.hidden = false;
    imageIssue.hidden = true;
    const probe = new Image();
    probe.decoding = "async";
    probe.onload = () => {
      if (seq !== imgReqSeq || signal.aborted) return;
      lastLoadedHref = href;
      image.src = href;
      image.hidden = false;
      imageIssue.hidden = true;
      pngLoading.hidden = true;
    };
    probe.onerror = () => {
      if (seq !== imgReqSeq || signal.aborted) return;
      image.hidden = true;
      imageIssue.hidden = false;
      pngLoading.hidden = true;
    };
    probe.src = href;
  }
  const imageIssue = el(
    "div",
    { class: "image-issue", hidden: true },
    note(t("报告图未载入，明细见下方。"), "warn"),
    btn(
      t("重新载入"),
      () => {
        loadReportImage(buildReportImageURL(styleState.page) + "&_r=" + Date.now(), {
          force: true,
        });
      },
      "secondary",
      "refresh",
    ),
  );

  // Multi-page PNG pager
  const pageStatus = el("span", { class: "muted" });
  const prevPageBtn = btn(
    t("上一页"),
    () => {
      if (styleState.page > 1) {
        styleState.page--;
        syncReportImage();
      }
    },
    "secondary btn-sm",
    "back",
  );
  const nextPageBtn = btn(
    t("下一页"),
    () => {
      if (styleState.page < totalReportPages()) {
        styleState.page++;
        syncReportImage();
      }
    },
    "secondary btn-sm",
    "chevron",
  );
  const reportPager = el(
    "div",
    { class: "report-pager", hidden: true },
    prevPageBtn,
    pageStatus,
    nextPageBtn,
  );

  function syncReportImage({ force = false } = {}) {
    const pages = totalReportPages();
    if (styleState.page > pages) styleState.page = pages;
    if (styleState.page < 1) styleState.page = 1;
    const href = buildReportImageURL(styleState.page);
    const dlName = currentDownloadName(styleState.page);
    const dark = styleState.theme === "dark";
    png.href = href;
    png.download = dlName;
    fullSize.href = href;
    canvas.classList.toggle("dark-canvas", dark);
    fullSize.classList.toggle("dark-canvas", dark);
    reportPager.hidden = pages <= 1;
    pageStatus.textContent = t("第 {0} / {1} 页", styleState.page, pages);
    prevPageBtn.disabled = styleState.page <= 1;
    nextPageBtn.disabled = styleState.page >= pages;
    loadReportImage(href, { force });
  }

  let debounceTimer;
  function scheduleRefresh() {
    clearTimeout(debounceTimer);
    debounceTimer = setTimeout(() => syncReportImage(), 220);
  }
  signal.addEventListener("abort", () => clearTimeout(debounceTimer), { once: true });

  // Inline PNG Report Appearance Customizer UI
  const themeLightBtn = el(
    "button",
    {
      type: "button",
      class: "btn-sm",
      "aria-pressed": String(styleState.theme === "light"),
      onclick: () => {
        styleState.theme = "light";
        themeLightBtn.setAttribute("aria-pressed", "true");
        themeDarkBtn.setAttribute("aria-pressed", "false");
        syncReportImage();
      },
    },
    icon("sun"),
    t("浅色"),
  );
  const themeDarkBtn = el(
    "button",
    {
      type: "button",
      class: "btn-sm",
      "aria-pressed": String(styleState.theme === "dark"),
      onclick: () => {
        styleState.theme = "dark";
        themeLightBtn.setAttribute("aria-pressed", "false");
        themeDarkBtn.setAttribute("aria-pressed", "true");
        syncReportImage();
      },
    },
    icon("moon"),
    t("深色"),
  );
  const scale2Btn = el(
    "button",
    {
      type: "button",
      class: "btn-sm",
      "aria-pressed": String(styleState.scale === 2),
      onclick: () => {
        styleState.scale = 2;
        scale2Btn.setAttribute("aria-pressed", "true");
        scale1Btn.setAttribute("aria-pressed", "false");
        syncReportImage();
      },
    },
    "2x " + t("高清"),
  );
  const scale1Btn = el(
    "button",
    {
      type: "button",
      class: "btn-sm",
      "aria-pressed": String(styleState.scale === 1),
      onclick: () => {
        styleState.scale = 1;
        scale2Btn.setAttribute("aria-pressed", "false");
        scale1Btn.setAttribute("aria-pressed", "true");
        syncReportImage();
      },
    },
    "1x " + t("标准"),
  );
  const sortSel = select(
    "report_sort",
    [
      ["original", t("原顺序")],
      ["name", t("按名称")],
      ["latency_asc", t("延迟升序")],
      ["download_desc", t("下载降序")],
      ["upload_desc", t("上传降序")],
      ["unlocks_desc", t("解锁降序")],
    ],
    styleState.sort_by,
  );
  sortSel.setAttribute("aria-label", t("报告排序"));
  sortSel.addEventListener("change", () => {
    styleState.sort_by = sortSel.value;
    syncReportImage();
  });
  const maskCheck = check("mask_ip", t("IP 脱敏"), styleState.mask_ip);
  const maskInput = maskCheck.querySelector("input");
  maskInput.addEventListener("change", (e) => {
    styleState.mask_ip = e.target.checked;
    syncReportImage();
  });

  const titleInput = input("report_title", "text", styleState.title, {
    maxlength: 120,
    placeholder: t("留空使用默认报告标题"),
  });
  const brandInput = input("report_brand", "text", styleState.brand, {
    maxlength: 64,
    placeholder: "Shione",
  });
  const footerInput = input("report_footer", "text", styleState.footer, {
    maxlength: 160,
    placeholder: t("可选：自定义页脚说明"),
  });
  const pageSizeInput = input("report_page_size", "number", styleState.page_size, {
    min: 5,
    max: 500,
    step: 1,
  });
  function validatePageSize() {
    const raw = String(pageSizeInput.value ?? "").trim();
    const n = Number(raw);
    if (!raw || !Number.isInteger(n) || n < 5 || n > 500) {
      fieldError(pageSizeInput, t("请输入 5–500 之间的整数。"));
      return null;
    }
    fieldError(pageSizeInput, "");
    return n;
  }
  const onPageSizeChange = () => {
    const n = validatePageSize();
    if (n !== null) {
      styleState.page_size = n;
      styleState.page = 1;
      scheduleRefresh();
    }
  };
  // Prevent ui.js fieldError() from attaching a second clearing listener after
  // onPageSizeChange, which would wipe invalid errors on subsequent edits/blur.
  pageSizeInput.fieldErrorListener = onPageSizeChange;
  titleInput.addEventListener("input", () => {
    styleState.title = titleInput.value;
    scheduleRefresh();
  });
  brandInput.addEventListener("input", () => {
    styleState.brand = brandInput.value;
    scheduleRefresh();
  });
  footerInput.addEventListener("input", () => {
    styleState.footer = footerInput.value;
    scheduleRefresh();
  });
  pageSizeInput.addEventListener("input", onPageSizeChange);
  pageSizeInput.addEventListener("change", onPageSizeChange);

  const namesMap = labels(result);
  const columnChoices = [
    ["protocol", t("协议列")],
    ["entry", t("入口列")],
    ["exit", t("出口列")],
    ...(result.selected_items || []).map((itemID) => [
      itemID,
      namesMap.get(itemID) || itemID,
    ]),
  ];
  const colToggleRefs = [];
  const colToggles = el(
    "div",
    { class: "column-toggles" },
    columnChoices.map(([colID, colLabel]) => {
      const visible = !styleState.hide_columns.has(colID);
      const cb = el("input", {
        type: "checkbox",
        checked: visible,
        onchange: () => {
          if (cb.checked) styleState.hide_columns.delete(colID);
          else styleState.hide_columns.add(colID);
          pill.classList.toggle("is-hidden-col", !cb.checked);
          syncReportImage();
        },
      });
      const pill = el(
        "label",
        { class: "column-toggle" + (visible ? "" : " is-hidden-col") },
        cb,
        colLabel,
      );
      colToggleRefs.push({ colID, cb, pill });
      return pill;
    }),
  );

  const resetStyleBtn = btn(
    t("恢复默认样式"),
    () => {
      styleState.theme = defaultReportStyle.theme;
      styleState.scale = defaultReportStyle.scale;
      styleState.sort_by = defaultReportStyle.sort_by;
      styleState.title = defaultReportStyle.title;
      styleState.brand = defaultReportStyle.brand;
      styleState.footer = defaultReportStyle.footer;
      styleState.mask_ip = defaultReportStyle.mask_ip;
      styleState.page_size = defaultReportStyle.page_size;
      styleState.hide_columns = new Set(defaultReportStyle.hide_columns);
      styleState.page = 1;

      themeLightBtn.setAttribute("aria-pressed", String(styleState.theme === "light"));
      themeDarkBtn.setAttribute("aria-pressed", String(styleState.theme === "dark"));
      scale2Btn.setAttribute("aria-pressed", String(styleState.scale === 2));
      scale1Btn.setAttribute("aria-pressed", String(styleState.scale === 1));
      sortSel.value = styleState.sort_by;
      maskInput.checked = styleState.mask_ip;
      titleInput.value = styleState.title;
      brandInput.value = styleState.brand;
      footerInput.value = styleState.footer;
      pageSizeInput.value = String(styleState.page_size);
      fieldError(pageSizeInput, "");
      for (const { colID, cb, pill } of colToggleRefs) {
        const vis = !styleState.hide_columns.has(colID);
        cb.checked = vis;
        pill.classList.toggle("is-hidden-col", !vis);
      }
      syncReportImage();
      show(t("已恢复默认报告样式。"));
    },
    "ghost btn-sm",
    "refresh",
  );

  let moreStyleOpen = false;
  const moreStyleBox = el(
    "div",
    { class: "customizer-more", hidden: true },
    el(
      "div",
      { class: "customizer-grid" },
      field(t("自定义标题"), titleInput),
      field(t("品牌 / 水印"), brandInput),
      field(t("页脚说明"), footerInput),
      field(t("每页节点数"), pageSizeInput),
    ),
    el(
      "div",
      { class: "flow" },
      el("small", { class: "muted" }, t("勾选要在 PNG 报告中显示的列：")),
      colToggles,
    ),
    el("div", { class: "actions" }, resetStyleBtn),
  );
  const moreStyleBtn = el(
    "button",
    {
      type: "button",
      class: "ghost btn-sm",
      "aria-expanded": "false",
      onclick: () => {
        moreStyleOpen = !moreStyleOpen;
        moreStyleBox.hidden = !moreStyleOpen;
        moreStyleBtn.setAttribute("aria-expanded", String(moreStyleOpen));
      },
    },
    icon("palette"),
    t("定制外观与列"),
  );
  const saveStyleBtn = btn(
    t("保存为默认样式"),
    async () => {
      const validPageSize = validatePageSize();
      if (validPageSize === null) {
        if (!moreStyleOpen) {
          moreStyleOpen = true;
          moreStyleBox.hidden = false;
          moreStyleBtn.setAttribute("aria-expanded", "true");
        }
        pageSizeInput.focus({ preventScroll: true });
        return;
      }
      styleState.page_size = validPageSize;
      const report_prefs = {
        scale: styleState.scale,
        theme: styleState.theme,
        title: styleState.title.trim(),
        brand: styleState.brand.trim(),
        footer: styleState.footer.trim(),
        sort_by: styleState.sort_by,
        hide_columns: [...styleState.hide_columns],
        mask_ip: styleState.mask_ip,
        page_size: styleState.page_size,
      };
      const saved = await put("/v1/preferences", {
        ...(userPrefs || {}),
        report_prefs,
      });
      if (userPrefs && typeof userPrefs === "object") {
        userPrefs.report_prefs = saved?.report_prefs || report_prefs;
      }
      syncReportImage();
      show(t("个人报告样式已保存，Web 与 Telegram 共享生效。"));
    },
    "secondary btn-sm",
    "save",
  );

  const reportCustomizer = el(
    "div",
    { class: "report-customizer" },
    el(
      "div",
      { class: "customizer-bar" },
      el(
        "div",
        { class: "customizer-controls" },
        el("div", { class: "segmented", role: "group", "aria-label": t("报告主题") }, themeLightBtn, themeDarkBtn),
        el("div", { class: "segmented", role: "group", "aria-label": t("报告清晰度") }, scale2Btn, scale1Btn),
        sortSel,
        maskCheck,
      ),
      el(
        "div",
        { class: "actions" },
        moreStyleBtn,
        saveStyleBtn,
      ),
    ),
    moreStyleBox,
  );

  const openOriginal = (trigger = null) =>
    openLightbox({
      getSrc: () => buildReportImageURL(styleState.page),
      getDownload: () => currentDownloadName(styleState.page),
      count: totalReportPages(),
      getPage: () => styleState.page,
      setPage: (p) => {
        styleState.page = p;
        syncReportImage();
      },
      isDark: () => styleState.theme === "dark",
      returnFocus: trigger,
    });
  // Every report image opens the zoomable viewer (the image itself is a link
  // to it as well; this button is the explicit, touch-friendly entry).
  const viewImgBtn = el(
    "button",
    {
      type: "button",
      class: "secondary btn-sm",
      onclick: () => openOriginal(viewImgBtn),
    },
    icon("zoom"),
    t("查看报告原图"),
  );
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
        openOriginal(fullSize);
      },
    },
    image,
    pngLoading,
    el("span", { class: "zoom-hint", "aria-hidden": "true" }, icon("zoom"), t("点击放大")),
  );
  const canvas = el("div", { class: "sheet-canvas" }, fullSize, imageIssue);
  syncReportImage();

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
  const isEphemeral = Boolean(status.ephemeral || result.ephemeral);
  const expiresAt = status.expires_at || result.expires_at;
  const destroyRecord = async () => {
    if (
      !(await confirmDialog({
        title: isEphemeral ? t("立即销毁临时报告") : t("删除测试记录"),
        message: isEphemeral
          ? t("销毁后该零存留报告将立刻从内存中清除，无法再次打开。")
          : t("删除后无法恢复该任务的报告和节点明细（月度用量统计会保留）。"),
        confirmText: isEphemeral ? t("立即销毁") : t("确认删除"),
        danger: true,
      }))
    )
      return;
    await del(path);
    show(isEphemeral ? t("临时报告已彻底销毁。") : t("测试记录已删除。"));
    route("history");
  };
  const retest = async () => {
    const next = await post(path + "/retest");
    openBookmark("report", next.report_number);
  };
  const retestFailed = async () => {
    const next = await post(path + "/retest", { failed_only: true });
    openBookmark("report", next.report_number);
  };
  const exportRef = { getSnapshot: null };
  // Actions by weight: copy (secondary), optional failed-only retest, delete
  // (quiet danger), retest (primary, last).
  const actions = [
    btn(
      t("复制摘要"),
      () =>
        copyText(
          buildTextSummary(result, status, exportRef.getSnapshot?.()),
          t("已复制测试结果摘要。"),
        ),
      "secondary",
      "copy",
    ),
  ];
  if (!isEphemeral && retestableFailed.size > 0) {
    actions.push(
      btn(t("仅复测失败节点"), retestFailed, "secondary", "refresh"),
    );
  }
  if (!isEphemeral)
    actions.push(
      btn(t("删除记录"), destroyRecord, "ghost ghost-danger", "trash"),
      btn(t("一键复测"), retest, "primary", "refresh"),
    );
  let ephemeralBanner = null;
  if (isEphemeral) {
    const minsLeft = expiresAt
      ? Math.max(1, Math.ceil((new Date(expiresAt).getTime() - Date.now()) / 60000))
      : 15;
    ephemeralBanner = el(
      "div",
      { class: "ephemeral-banner", role: "status" },
      el(
        "div",
        { class: "ephemeral-copy" },
        chipIcon("shield", "warn"),
        el(
          "div",
          {},
          el("strong", {}, t("零存留模式 · 未写入历史数据库")),
          el(
            "p",
            { class: "muted" },
            t("此报告仅保存在当前服务内存中，预计约 {0} 分钟后自动过期销毁，请及时下载 PNG 或 JSON。", minsLeft),
          ),
        ),
      ),
      btn(t("立即销毁记录"), destroyRecord, "danger btn-sm", "trash"),
    );
  }
  const rate = cellsDone.length ? Math.round((100 * okCount) / cellsDone.length) : 0;
  const rateTone = !cellsDone.length
    ? ""
    : rate >= 80
      ? "ok"
      : rate >= 50
        ? "warn"
        : "bad";

  const backendPanel =
    result.backend_runs?.length > 0 &&
    panel(
      null,
      sectionHead([t("各后端执行情况"), "server"]),
      el(
        "dl",
        { class: "kv backend-runs" },
        result.backend_runs.map((run) => {
          const reason = run.failure
            ? readableReason(run.failure.message || run.failure.code).text
            : "";
          const runNotice = backendNotice(result, run.backend_id);
          return [
            el("dt", {}, backendLabel(result, run.backend_id)),
            el(
              "dd",
              {},
              badge(run.state),
              el("small", { class: "muted" }, t("第 {0} 次执行", run.attempt || 1)),
              reason && el("small", { class: "run-reason" }, reason),
              runNotice && el("small", { class: "run-notice" }, runNotice),
            ),
          ];
        }),
      ),
    );

  const infoPanel = panel(
    null,
    sectionHead([t("报告信息"), "info"]),
    el(
      "dl",
      { class: "kv" },
      taskSource(status) && [el("dt", {}, t("来源")), el("dd", {}, taskSource(status))],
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
  infoPanel.classList.add("report-info");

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
      { back: [t("返回历史"), "history"] },
      ...actions,
    ),
    ephemeralBanner,
    el(
      "div",
      { class: "stats" },
      stat(t("测试节点"), keys.length, null, { icon: "layers" }),
      stat(
        t("可用率"),
        cellsDone.length
          ? el("span", {}, rate, el("small", {}, "%"))
          : el("span", {}, "—"),
        okCount +
          " / " +
          cellsDone.length +
          (cellsDone.length < cellsAll.length
            ? " · " + t("已完成 {0} / {1}", cellsDone.length, cellsAll.length)
            : ""),
        {
          icon: "ok",
          tone: rateTone,
          progress: cellsDone.length ? rate : undefined,
        },
      ),
      stat(t("含失败项的节点"), failed.size, null, {
        icon: "alert",
        tone: failed.size ? "bad" : "",
      }),
      stat(t("执行后端"), (result.backends || []).length, null, {
        icon: "server",
      }),
    ),
    status.failure &&
      note(t(status.failure.message || status.failure.code), "bad"),
    reportNotes(result),
    el(
      "section",
      { class: "result-sheet", "aria-label": t("报告图") },
      el(
        "div",
        { class: "sheet-bar" },
        el(
          "h2",
          {},
          icon(speeds.length ? "zap" : "image", "icon section-icon"),
          speeds.length ? t("测速结果") : t("报告图"),
        ),
        el(
          "div",
          { class: "actions" },
          viewImgBtn,
          copyImgBtn,
          png,
          json,
        ),
      ),
      speeds.length
        ? el("div", { class: "speed-readouts" }, speeds.map(speedReadout))
        : reportCustomizer,
      speeds.length
        ? el(
            "details",
            { class: "sheet-expand", open: "open" },
            el("summary", {}, icon("image"), t("查看完整报告图与外观定制")),
            reportCustomizer,
            canvas,
            reportPager,
          )
        : canvas,
      !speeds.length && reportPager,
    ),
    measurements(result, {
      retest: !isEphemeral && retest,
      retestFailed: !isEphemeral && retestableFailed.size > 0 && retestFailed,
      exportRef,
      filename,
      signal,
    }),
    backendPanel
      ? el("div", { class: "report-meta-grid" }, backendPanel, infoPanel)
      : infoPanel,
  ];
}
