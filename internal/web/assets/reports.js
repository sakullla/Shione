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
  t,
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
function historyRows(data, { onDelete } = {}) {
  return el(
    "div",
    { class: "task-list" },
    data.map((task) => {
      const nodes = task.progress?.nodes_total;
      const canDel = onDelete && terminal(task.state);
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
      return el(
        "div",
        { class: "task-row-wrap" },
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
  const hasFinished = rows.some((x) => terminal(x.state));
  const retentionNote =
    state.system && !state.group
      ? el(
          "span",
          { class: "chip" + (state.system.retention_days === 0 ? " warn" : "") },
          icon("shield"),
          retentionLabel(state.system.retention_days),
        )
      : null;
  const clearBtn =
    hasFinished &&
    btn(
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
    if (!rows.length) {
      reload();
      return;
    }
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
    total.textContent =
      hits.length === rows.length
        ? t("共 {0} 项", rows.length)
        : t("{0} / {1} 项", hits.length, rows.length);
    list.replaceChildren(
      hits.length
        ? historyRows(hits.slice(0, limit), { onDelete: handleDelete })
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
  renderPills();
  draw();
  if (rows.some((x) => !terminal(x.state))) {
    let timer,
      last = rows.map((x) => x.task_id + x.state + progress(x)).join();
    const tick = async () => {
      try {
        const fresh =
          (await api("/v1/tasks" + groupQuery(), { signal })).tasks || [];
        if (signal.aborted) return;
        const key = fresh.map((x) => x.task_id + x.state + progress(x)).join();
        if (key !== last) {
          last = key;
          rows = fresh;
          renderPills();
          draw();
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
          ["rules", t("选择检测方案"), t("使用预设方案，或在「自定义条件」中挑选检测项与后端。")],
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
    const write = (key) => async (d) => {
      await put("/v1/admin/quota", {
        scope: key,
        backend_id: b.id,
        limits: limitsFromForm(d),
      });
      saved(false);
    };
    openEditor(
      backendEditor,
      el(
        "h3",
        { class: "sub-heading" },
        t("「{0}」在后端「{1}」上的额度", spaceName, name),
      ),
      form(
        write(scope),
        limitsFields(b.scope_limits),
        editorActions(t("保存本空间额度"), backendEditor),
      ),
      el("h3", { class: "sub-heading" }, t("后端「{0}」的总量额度", name)),
      note(t("后端总量限制所有空间在该后端上的当月合计用量。"), "plain"),
      form(
        write("*"),
        limitsFields(b.total_limits),
        editorActions(t("保存后端总量"), backendEditor),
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
  const [{ rules }, prefsRes] = await Promise.all([
    api("/v1/rules" + groupQuery(), { signal }),
    api("/v1/preferences", { signal }).catch(() => ({})),
  ]);
  const effectiveDefaultID =
    prefsRes?.default_rule_id ||
    (rules || []).find((r) => r.is_default)?.id ||
    "";
  return [
    head(
      t("常用规则"),
      [icon("layers"), groupLabel(state.group)],
      link(t("新建方案"), "new", "primary", "plus"),
    ),
    panel(
      null,
      rules?.length
        ? el(
            "div",
            { class: "list" },
            rules.map((r) => {
              const isDef = Boolean(effectiveDefaultID && r.id === effectiveDefaultID);
              const filterCount =
                (r.filter?.include?.length || 0) +
                (r.filter?.exclude?.length || 0) +
                (r.filter?.include_regex ? 1 : 0) +
                (r.filter?.exclude_regex ? 1 : 0) +
                (r.filter?.protocols?.length || 0);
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
                  "span",
                  { class: "chips" },
                  r.description && el("span", { class: "muted" }, r.description),
                  el(
                    "span",
                    { class: "chip" },
                    t("{0} 项检测", r.items?.length || 0),
                  ),
                  el(
                    "span",
                    { class: "chip" },
                    t("{0} 个后端", (r.backends || []).length),
                  ),
                  filterCount > 0 &&
                    el("span", { class: "chip info" }, t("筛选 ×{0}", filterCount)),
                  r.params?.concurrency > 0 &&
                    el("span", { class: "chip" }, t("并发 {0}", r.params.concurrency)),
                ),
                !isDef &&
                  btn(
                    t("设为默认"),
                    async () => {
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
                el(
                  "a",
                  { class: "secondary btn-sm", href: "?rule=" + r.number },
                  icon("play"),
                  t("使用规则"),
                ),
                (state.account?.role === "admin" ||
                  r.owner_id === state.account?.id) &&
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
          )
        : empty(
            t("在测试页的「自定义条件」中可把常用配置存为快捷方案。"),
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
  const friendly = friendlyMessage(raw);
  if (friendly) return { text: friendly, raw };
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
  const { text: reason } = readableReason(m.message);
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
function measurements(r, { retest } = {}) {
  const all = observations(r),
    nodesOrder = r.node_order || [],
    selectedItems = r.selected_items || [],
    backends = r.backends || [],
    multi = backends.length > 1,
    namesMap = labels(r),
    holder = el("div", {}),
    inspector = el("div", { class: "matrix-inspector", hidden: true }),
    total = el("span", { class: "result-count", "aria-live": "polite" }),
    search = input("search", "search", "", { placeholder: t("按名称或协议搜索") });

  const canMatrix = nodesOrder.length > 1 && selectedItems.length > 0;
  let viewMode = canMatrix ? "matrix" : "list";
  let matrixFilter = "all"; // all | ok | unlocked | fail
  let matrixSortCol = -1; // -1: original, -2: name, >=0: metric col index
  let matrixSortDir = 1;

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
  const protoField = protocols.length > 1 ? field(t("协议"), protoSelect) : null;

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
    ["partial", t("部分解锁")],
    ["restricted", t("受限")],
    ["failed", t("执行失败")],
    ["timeout", t("超时")],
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
  let selectedPill = null;
  function openInspector(nr, colLabel, m, pill) {
    if (selectedPill) selectedPill.classList.remove("is-selected");
    selectedPill = pill;
    pill.classList.add("is-selected");
    const { text: reason, raw } = readableReason(m.message);
    const metaChips = [badge(m.status)];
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
      metaChips.push(el("span", { class: "chip warn" }, t("归属：") + m.failure_owner));
    }
    const copyDetailText = [
      `${nr.name} · ${colLabel}: ${formatValue(m)} (${statusName(m.status)})`,
      m.service_region ? `region=${m.service_region}` : "",
      m.evidence ? `evidence=${m.evidence}` : "",
      reason || "",
    ]
      .filter(Boolean)
      .join(" | ");
    inspector.replaceChildren(
      ...[
        el(
          "div",
          { class: "inspector-head" },
          el(
            "span",
            { class: "node-name" },
            ...withFlags(nr.name),
            nr.proto && el("span", { class: "proto-tag" }, nr.proto.toUpperCase()),
            el("small", {}, " · " + colLabel),
          ),
          el(
            "div",
            { class: "actions" },
            btn(
              t("复制详情"),
              () => copyText(copyDetailText, t("已复制节点观测详情。")),
              "ghost btn-sm",
              "copy",
            ),
            el(
              "button",
              {
                type: "button",
                class: "icon-button",
                "aria-label": t("关闭提示"),
                onclick: () => {
                  inspector.hidden = true;
                  if (selectedPill) {
                    selectedPill.classList.remove("is-selected");
                    selectedPill = null;
                  }
                },
              },
              icon("close"),
            ),
          ),
        ),
        el("div", { class: "inspector-kv" }, ...metaChips),
        reason && el("p", { class: "inspector-text" }, reason),
        raw && el("code", {}, raw),
      ].filter(Boolean),
    );
    inspector.hidden = false;
    inspector.scrollIntoView({ behavior: "smooth", block: "nearest" });
  }

  function redrawMatrix() {
    inspector.hidden = true;
    selectedPill = null;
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
          return (unlockRank(mb) - unlockRank(ma)) * matrixSortDir;
        }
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
        if (m.status === "success" || m.status === "partial") okTotals[ci]++;
        const { text: reason } = readableReason(m.message);
        const pill = metricPill(m, { compact: true });
        const clickable = Boolean(
          reason ||
            isServiceMetric(m) ||
            m.service_region ||
            m.evidence ||
            m.site_region,
        );
        if (clickable) {
          pill.classList.add("has-detail");
          pill.setAttribute("tabindex", "0");
          pill.setAttribute("role", "button");
          const showDetail = () => openInspector(nr, matrixCols[ci].label, m, pill);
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
      el("td", { class: "col-node sticky-col" }, t("本页可用率")),
      okTotals.map((ok) => {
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

  for (const n of [search, protoSelect, where, failure, metric, order])
    n.addEventListener("input", () => {
      page = 0;
      redraw();
    });
  for (const c of listOnlyControls) c.hidden = viewMode === "matrix";
  matrixQuickBar.hidden = viewMode !== "matrix";

  // Nothing measured, or nothing succeeded: explain instead of leaving the
  // reader with an empty or all-red table.
  const tried = all.filter((m) => m.status !== "unselected");
  const anyOk = tried.some((m) => m.status === "success" || m.status === "partial");
  const nothing = !(r.measurements || []).length;
  const reasons = [
    ...tried
      .filter(
        (m) =>
          !["success", "partial"].includes(m.status) &&
          !(nothing && m.status === "missing"),
      )
      .reduce((acc, m) => {
        const text = readableReason(m.message).text || statusName(m.status);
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
    (nothing || !anyOk) &&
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
      retest &&
        el("div", { class: "actions" }, btn(t("一键复测"), retest, "primary", "refresh")),
    );
  if (nothing)
    return panel(null, sectionHead([t("节点观测"), "activity"]), explanation);
  redraw();

  return panel(
    null,
    sectionHead([t("节点观测"), "activity"], null, modeSwitch),
    explanation,
    el(
      "div",
      { class: "filters" },
      field(t("节点"), search),
      protoField,
      whereField,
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
      role: "img",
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
        { class: "speed-bar-slot", title: tip },
        fill,
      );
      slot.addEventListener("mouseenter", () => {
        hoverLabel.textContent = tip;
        hoverLabel.classList.add("active");
      });
      slot.addEventListener("mouseleave", () => {
        hoverLabel.textContent = "";
        hoverLabel.classList.remove("active");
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
function buildTextSummary(result, status) {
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
  for (const [idx, nodeID] of (result.node_order || []).entries()) {
    const name = result.node_names?.[nodeID] || t("节点 {0}", idx + 1);
    const proto = result.node_protocols?.[nodeID]
      ? ` [${String(result.node_protocols[nodeID]).toUpperCase()}]`
      : "";
    const parts = [];
    for (const backendID of backends) {
      const bPrefix = multi ? `[${backendLabel(result, backendID)}] ` : "";
      for (const itemID of selected) {
        const m = byKey.get(JSON.stringify([nodeID, backendID, itemID]));
        if (!m) continue;
        const val =
          m.status === "success" || m.status === "partial"
            ? formatValue(m)
            : statusName(m.status);
        parts.push(`${bPrefix}${namesMap.get(itemID) || itemID}: ${val}`);
      }
    }
    lines.push(`${idx + 1}. ${name}${proto} — ${parts.join(" | ")}`);
  }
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
    const cancelBtn =
      !["canceling", "cancelling"].includes(status.state) &&
      btn(
        t("取消任务"),
        async () => {
          if (
            await confirmDialog({
              title: t("取消测试任务"),
              message: t("停止这项任务？已完成的测量会保留。"),
              confirmText: t("确认停止"),
              danger: true,
            })
          ) {
            await post(path + "/cancel");
            reload();
          }
        },
        "danger",
        "stop",
      );
    const stateBadge = el("span", { class: "progress-state" });
    const big = el("strong", { class: "progress-percent" }, "—");
    const bar = el("progress", { class: "bar", "aria-label": t("检测进度") });
    const connection = el("p", { class: "hint", role: "status" });
    const waiting = el(
      "p",
      { class: "note plain progress-waiting", hidden: true },
      icon("clock"),
      el("span", {}, t("任务已提交，等待执行后端领取…")),
    );
    const cell = (label, tone) => {
      const value = el("strong", {}, "—");
      return {
        value,
        node: el(
          "div",
          { class: "progress-stat" + (tone ? " " + tone : "") },
          el("span", {}, label),
          value,
        ),
      };
    };
    const nodesCell = cell(t("节点")),
      okCell = cell(t("成功"), "ok"),
      failCell = cell(t("失败"), "bad"),
      skipCell = cell(t("跳过")),
      timeCell = cell(t("已用时"));
    const backendProgress = el("div", { class: "backend-progress-grid" });
    const runsPanel = panel(
      null,
      sectionHead([t("各后端执行情况"), "server"]),
      backendProgress,
    );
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
    const paint = (current) => {
      const p = current.progress || {};
      const finished = (p.done || 0) + (p.failed || 0) + (p.skipped || 0);
      if (stateBadge.dataset.state !== current.state) {
        stateBadge.dataset.state = current.state;
        stateBadge.replaceChildren(badge(current.state));
      }
      big.textContent = p.total
        ? Math.floor((100 * finished) / p.total) + "%"
        : t("准备中");
      bar.max = Math.max(1, p.total || 0);
      if (p.total) bar.value = finished;
      else bar.removeAttribute("value");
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
      waiting.hidden = !(current.state === "pending" || !startedAt);
      const runs = current.backend_runs || [];
      runsPanel.hidden = !runs.length;
      backendProgress.replaceChildren(
        ...runs.map((run) =>
          el(
            "div",
            { class: "backend-progress-card" },
            el(
              "div",
              {},
              el("strong", {}, backendLabel(current, run.backend_id)),
              el("small", { class: "muted" }, t("第 {0} 次执行", run.attempt || 1)),
            ),
            badge(run.state),
          ),
        ),
      );
    };
    paint(status);
    const clock = setInterval(paintElapsed, 1000);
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
      timer = setTimeout(refresh, 2000);
    }
    timer = setTimeout(refresh, 1500);
    signal.addEventListener(
      "abort",
      () => {
        clearTimeout(timer);
        clearInterval(clock);
      },
      { once: true },
    );
    return [
      head(
        t("任务进度"),
        taskName(status) + " · " + shortDate(status.created_at),
        back,
        cancelBtn,
      ),
      panel(
        null,
        sectionHead([t("执行进度"), "activity"], null, stateBadge),
        el(
          "div",
          { class: "progress-box" },
          el("div", { class: "progress-numbers" }, big),
          bar,
          el(
            "div",
            { class: "progress-stats" },
            [nodesCell, okCell, failCell, skipCell, timeCell].map((c) => c.node),
          ),
          waiting,
          connection,
        ),
      ),
      runsPanel,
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
  const okCount = all.filter(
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
  const imageIssue = el(
    "div",
    { class: "image-issue", hidden: true },
    note(t("报告图未载入，明细见下方。"), "warn"),
    btn(
      t("重新载入"),
      () => {
        image.src = buildReportImageURL(styleState.page) + "&_r=" + Date.now();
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

  function syncReportImage() {
    const pages = totalReportPages();
    if (styleState.page > pages) styleState.page = pages;
    if (styleState.page < 1) styleState.page = 1;
    const href = buildReportImageURL(styleState.page);
    const dlName = currentDownloadName(styleState.page);
    png.href = href;
    png.download = dlName;
    fullSize.href = href;
    image.src = href;
    reportPager.hidden = pages <= 1;
    pageStatus.textContent = t("第 {0} / {1} 页", styleState.page, pages);
    prevPageBtn.disabled = styleState.page <= 1;
    nextPageBtn.disabled = styleState.page >= pages;
  }

  let debounceTimer;
  function scheduleRefresh() {
    clearTimeout(debounceTimer);
    debounceTimer = setTimeout(syncReportImage, 220);
  }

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
  maskCheck.querySelector("input").addEventListener("change", (e) => {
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
  pageSizeInput.addEventListener("input", () => {
    const n = Number(pageSizeInput.value);
    if (Number.isInteger(n) && n >= 5 && n <= 500) {
      styleState.page_size = n;
      styleState.page = 1;
      scheduleRefresh();
    }
  });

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
      return pill;
    }),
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

  const openOriginal = () =>
    openLightbox({
      getSrc: () => buildReportImageURL(styleState.page),
      getDownload: () => currentDownloadName(styleState.page),
      count: totalReportPages(),
      getPage: () => styleState.page,
      setPage: (p) => {
        styleState.page = p;
        syncReportImage();
      },
    });
  // Every report image opens the zoomable viewer (the image itself is a link
  // to it as well; this button is the explicit, touch-friendly entry).
  const viewImgBtn = btn(t("查看报告原图"), openOriginal, "secondary btn-sm", "zoom");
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
        openOriginal();
      },
    },
    image,
    el("span", { class: "zoom-hint", "aria-hidden": "true" }, icon("zoom"), t("点击放大")),
  );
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
  // Actions by weight: copy (secondary), delete (quiet danger), retest
  // (primary, last).
  const actions = [
    btn(
      t("复制摘要"),
      () => copyText(buildTextSummary(result, status), t("已复制测试结果摘要。")),
      "secondary",
      "copy",
    ),
  ];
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
  const canvas = el("div", { class: "sheet-canvas" }, fullSize, imageIssue);
  const rate = all.length ? Math.round((100 * okCount) / all.length) : 0;
  const rateTone = !all.length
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
          return [
            el("dt", {}, backendLabel(result, run.backend_id)),
            el(
              "dd",
              {},
              badge(run.state),
              el("small", { class: "muted" }, t("第 {0} 次执行", run.attempt || 1)),
              reason && el("small", { class: "run-reason" }, reason),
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
        el("span", {}, rate, el("small", {}, "%")),
        okCount + " / " + all.length,
        {
          icon: "ok",
          tone: rateTone,
          progress: all.length ? rate : undefined,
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
      reportCustomizer,
      speeds.length
        ? el("div", { class: "speed-readouts" }, speeds.map(speedReadout))
        : canvas,
      speeds.length
        ? el(
            "details",
            { class: "sheet-expand", open: "open" },
            el("summary", {}, icon("image"), t("查看完整报告图")),
            canvas,
          )
        : null,
      reportPager,
    ),
    measurements(result, { retest: !isEphemeral && retest }),
    backendPanel
      ? el("div", { class: "report-meta-grid" }, backendPanel, infoPanel)
      : infoPanel,
  ];
}
