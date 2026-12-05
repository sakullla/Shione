import {
  state,
  $,
  el,
  api,
  post,
  show,
  head,
  note,
  btn,
  link,
  enc,
  route,
  icon,
  skeleton,
  t,
  lang,
  haptic,
  confirmDialog,
  confirmLeave,
  hasUnsaved,
  retentionLabel,
  terminal,
} from "./ui.js";
import { home, history, usagePage, rules, detail } from "./reports.js";
import { wizard } from "./wizard.js";
import { account, administration } from "./settings.js";
import { renderSetupWizard } from "./setup.js";

const names = Object.fromEntries(
  Object.entries({
    home: "工作台",
    new: "新建测试",
    history: "任务历史",
    rules: "常用规则",
    usage: "资源用量",
    account: "账号设置",
    admin: "管理",
    task: "检测报告",
    draft: "测试预览",
    rule: "使用规则",
  }).map(([k, v]) => [k, t(v)]),
);
const adminTabNames = {
  overview: "实例总览",
  backends: "执行节点",
  testing: "检测与测速",
  integrations: "接入与集成",
  report: "报告与隐私",
  members: "成员与审计",
};
const adminSubNames = {
  targets: "检测目标",
  probes: "自定义探测",
  speed: "测速参数",
  scripts: "扩展脚本",
  report: "报告外观",
  retention: "留存与隐私",
  telegram: "Telegram",
  substore: "Sub-Store",
  compat: "兼容入口",
  accounts: "账号与群组",
  groups: "群资源分配",
  audit: "操作记录",
};
const legacyAdminRoutes = {
  targets: ["testing", "targets"],
  speed: ["testing", "targets"],
  probes: ["testing", "probes"],
  scripts: ["testing", "scripts"],
  backends: ["backends", ""],
  telegram: ["integrations", "telegram"],
  substore: ["integrations", "substore"],
  compat: ["integrations", "compat"],
  report: ["report", ""],
  retention: ["report", "retention"],
  accounts: ["members", "accounts"],
  audit: ["members", "audit"],
};
function resolveAdminRoute(rawKey) {
  const clean = String(rawKey || "").replace(/^\/+|\/+$/g, "");
  if (!clean) return { module: "overview", sub: "" };
  const [first, second = ""] = clean.split("/");
  if (Object.hasOwn(adminTabNames, first)) {
    return { module: first, sub: second };
  }
  if (Object.hasOwn(legacyAdminRoutes, first)) {
    const [module, defaultSub] = legacyAdminRoutes[first];
    return { module, sub: second || defaultSub };
  }
  return { module: "overview", sub: "" };
}
let renderController,
  renderedPath = "",
  currentRouteMeta = { page: "home", key: "", number: "" },
  // URL of the page currently on screen; a navigation the user declines in
  // the unsaved-changes prompt restores it.
  shownURL = location.href,
  // Session-history entry key of that page (Navigation API, undefined when
  // absent), used to undo a declined back/forward without rewriting history.
  shownKey = entryKey(),
  renderFailed = false,
  canManageGroup = false;
// Placeholder shape per destination while its data loads.
const skeletonKind = {
  history: "list",
  rules: "list",
  task: "report",
  usage: "report",
  account: "form",
  admin: "form",
};
const mini = document.documentElement.dataset.mini === "true";
const bridge = mini ? window.Telegram?.WebApp : null;
const bookmarkKeys = { task: "report", draft: "draft", rule: "rule" };
function parseRoute() {
  if (!location.hash) {
    const params = new URL(location.href).searchParams;
    for (const [kind, key] of Object.entries(bookmarkKeys))
      if (params.has(key)) return [kind, params.get(key)];
  }
  const match = location.hash.slice(1).split("/");
  const page = Object.hasOwn(names, match[0]) ? match[0] : "home";
  let id = "";
  try {
    id =
      page === "admin" && match.length > 2
        ? match
            .slice(1)
            .map((part) => decodeURIComponent(part || ""))
            .filter(Boolean)
            .join("/")
        : decodeURIComponent(match[1] || "");
  } catch {}
  return [page, id];
}
// The breadcrumb and document title name the page on screen: a task that is
// still running shows its progress page, a finished one its report.
const progressName = t("任务进度");
function pageName(page, resource) {
  if (page === "task" && resource?.state && !terminal(resource.state))
    return progressName;
  return names[page] || names.home;
}
function announceRoute(label) {
  const live = $("#route-announcer");
  if (!live || !label) return;
  live.textContent = "";
  requestAnimationFrame(() => {
    if (live.isConnected) live.textContent = t("已切换至：{0}", label);
  });
}
function paintTitle(label, meta) {
  if (meta) currentRouteMeta = { ...currentRouteMeta, ...meta };
  const { page, key, number } = currentRouteMeta;
  let currentLabel = label || pageName(page);
  const parts = [
    page === "home"
      ? el("span", {}, t("汐音"))
      : el("a", { class: "crumb-link", href: "#home" }, t("汐音")),
  ];
  if (page === "task") {
    parts.push(el("a", { class: "crumb-link", href: "#history" }, names.history));
    if (number && !String(currentLabel).endsWith("#" + number))
      currentLabel = `${currentLabel} #${number}`;
  } else if (page === "rule") {
    parts.push(el("a", { class: "crumb-link", href: "#rules" }, names.rules));
  } else if (page === "draft") {
    parts.push(el("a", { class: "crumb-link", href: "#new" }, names.new));
  } else if (page === "admin" && !state.group) {
    const resolved = resolveAdminRoute(key);
    parts.push(el("a", { class: "crumb-link", href: "#admin" }, names.admin));
    if (
      resolved.sub &&
      Object.hasOwn(adminSubNames, resolved.sub) &&
      resolved.sub !== resolved.module
    ) {
      parts.push(
        el(
          "a",
          { class: "crumb-link", href: "#admin/" + resolved.module },
          t(adminTabNames[resolved.module]),
        ),
      );
      currentLabel = t(adminSubNames[resolved.sub]);
    } else {
      currentLabel = t(adminTabNames[resolved.module]);
    }
  }
  parts.push(el("span", { id: "crumb", "aria-current": "page" }, currentLabel));
  const crumbs = $(".crumbs");
  if (crumbs) {
    const nodes = [];
    for (let i = 0; i < parts.length; i++) {
      if (i > 0) nodes.push(el("span", { class: "sep", "aria-hidden": "true" }, "/"));
      nodes.push(parts[i]);
    }
    crumbs.replaceChildren(...nodes);
  }
  document.title = currentLabel + " · " + t("汐音");
  return currentLabel;
}
function syncBackButton() {
  if (!bridge?.isVersionAtLeast?.("6.1")) return;
  const [page] = parseRoute();
  const hasOverlay = Boolean(
    document.querySelector(".lightbox-backdrop, .modal-backdrop, .cell-drawer.is-open"),
  );
  if (page === "home" && !hasOverlay) bridge.BackButton?.hide();
  else bridge.BackButton?.show();
}
function paintNav(page, label = pageName(page), meta) {
  const options = ["home", "new", "history", "rules", "usage", "account"];
  if (state.group ? canManageGroup : state.account.role === "admin")
    options.push("admin");
  const nav = $("#nav");
  const makeLink = (k) =>
    el(
      "a",
      {
        class: "nav-link",
        href: "#" + k,
        "aria-current":
          page === k ||
          (k === "history" && page === "task") ||
          (k === "new" && ["draft", "rule"].includes(page))
            ? "page"
            : null,
      },
      icon(k),
      names[k],
    );
  // On phones the language and theme switches live at the bottom of "More".
  const prefs = el(
    "div",
    { class: "nav-prefs" },
    el(
      "button",
      { type: "button", class: "lang-toggle", lang: lang === "en" ? "zh-CN" : "en" },
      icon("globe"),
      lang === "en" ? "中文" : "English",
    ),
    el("button", { type: "button", class: "theme-toggle with-label" }),
  );
  const extra = el(
    "div",
    { id: "nav-extra" },
    el("p", { class: "nav-label", "aria-hidden": "true" }, t("管理与设置")),
    options.slice(3).map(makeLink),
    prefs,
  );
  const more = el(
    "button",
    {
      type: "button",
      id: "nav-more",
      class: "nav-link",
      "aria-expanded": "false",
      "aria-controls": "nav-extra",
    },
    icon("menu"),
    t("更多"),
  );
  more.addEventListener("click", () => {
    const open = more.getAttribute("aria-expanded") !== "true";
    more.setAttribute("aria-expanded", String(open));
    if (open) extra.querySelector("a")?.focus();
  });
  if (extra.querySelector('[aria-current="page"]'))
    more.classList.add("current");
  // Desktop groups the navigation: everyday testing first, then management
  // (inside #nav-extra, which is the "More" panel on phones).
  nav.replaceChildren(
    el("p", { class: "nav-label", "aria-hidden": "true" }, t("测试与报告")),
    ...options.slice(0, 3).map(makeLink),
    more,
    extra,
  );
  paintThemeButtons();
  paintTitle(label, { page, ...meta });
  syncBackButton();
}
function closeMore(restoreFocus = false) {
  const more = $("#nav-more");
  if (more?.getAttribute("aria-expanded") !== "true") return;
  more.setAttribute("aria-expanded", "false");
  if (restoreFocus) more.focus();
}
document.addEventListener("keydown", (event) => {
  if (event.key === "Escape") closeMore(true);
});
document.addEventListener("click", (event) => {
  if (!event.target.closest("#nav") || event.target.closest("#nav a"))
    closeMore();
});
function selectGroup() {
  const s = $("#scope");
  const wrap = s?.closest(".scope");
  const hasGroups = Array.isArray(state.groups) && state.groups.length > 0;
  if (wrap) wrap.hidden = !hasGroups;
  if (s) s.hidden = !hasGroups;
  s.replaceChildren(
    el("option", { value: "" }, t("个人空间")),
    ...state.groups.map((g) => el("option", { value: g.id }, g.name)),
  );
  if (state.group && !state.groups.some((g) => g.id === state.group))
    state.group = "";
  s.value = state.group;
}
async function groupPermissions() {
  const current = state.group;
  if (!current) {
    canManageGroup = false;
    return;
  }
  try {
    await api("/v1/groups/" + enc(current) + "/policy");
    if (state.group === current) canManageGroup = true;
  } catch {
    if (state.group === current) canManageGroup = false;
  }
}
async function loadGroups() {
  state.groups = (await api("/v1/groups")) || [];
  selectGroup();
  await groupPermissions();
}
function writeScope(group, path, bookmark) {
  const url = new URL(location.href);
  if (group) url.searchParams.set("group_id", group);
  else url.searchParams.delete("group_id");
  if (path || url.hash || bookmark) {
    for (const key of Object.values(bookmarkKeys)) url.searchParams.delete(key);
  }
  if (path) url.hash = path;
  if (bookmark) {
    url.hash = "";
    url.searchParams.set(bookmark.key, bookmark.number);
  }
  window.history.replaceState(bookmark ? window.history.state : null, "", url);
}
async function restoreScope(group, page, signal, bookmark, label, meta) {
  if (group && !state.groups.some((g) => g.id === group))
    throw Error(t("此账号没有对应群空间的访问权限。"));
  if (state.group !== group) {
    state.group = group;
    canManageGroup = false;
    selectGroup();
    await groupPermissions();
    if (signal.aborted) return;
  }
  writeScope(group, null, bookmark);
  paintNav(page, label, meta);
}
async function render() {
  if (!state.account) return;
  renderController?.abort();
  const ac = new AbortController();
  renderController = ac;
  const [path, key] = parseRoute();
  let id = key;
  if (state.launch && path !== "new" && path !== "draft") state.launch = null;
  // A new destination shows a placeholder at once; refreshing the same page
  // keeps the current content (and its inputs and title) until fresh data
  // arrives.
  const where = path + "/" + key + location.search;
  const same = where === renderedPath;
  paintNav(
    path,
    same ? $("#crumb")?.textContent : undefined,
    { key, number: same ? currentRouteMeta.number : "" },
  );
  markShown();
  renderFailed = false;
  const target = $("#content");
  target.setAttribute("aria-busy", "true");
  if (!same) target.replaceChildren(skeleton(skeletonKind[path]));
  renderedPath = where;
  try {
    let resource, bookmark;
    if (Object.hasOwn(bookmarkKeys, path)) {
      const resolved = await api("/v1/workspace/" + path + "/" + enc(key), {
        signal: ac.signal,
      });
      resource = resolved.resource;
      id = resource.task_id || resource.draft_id || resource.id;
      if (path === "draft" && state.launch && state.launch.draft_id !== id)
        state.launch = null;
      bookmark = { key: bookmarkKeys[path], number: resolved.number };
    }
    const group = resource
      ? resource.group_id || ""
      : new URL(location.href).searchParams.get("group_id") || "";
    if (ac.signal.aborted) return;
    await restoreScope(
      group,
      path,
      ac.signal,
      bookmark,
      pageName(path, resource),
      { key, number: path === "task" && bookmark ? bookmark.number : "" },
    );
    if (ac.signal.aborted) return;
    const canSave = !group || canManageGroup;
    let nodes;
    switch (path) {
      case "new":
        nodes = await wizard({ canSave, signal: ac.signal });
        break;
      case "draft":
        nodes = await wizard({ draft: resource, canSave, signal: ac.signal });
        break;
      case "rule":
        nodes = await wizard({ rule: id, canSave, signal: ac.signal });
        break;
      case "history":
        nodes = await history(ac.signal);
        break;
      case "rules":
        nodes = await rules(ac.signal);
        break;
      case "usage":
        nodes = await usagePage(ac.signal);
        break;
      case "task":
        nodes = await detail(id, resource, ac.signal, bookmark.number);
        break;
      case "account":
        nodes = await account();
        break;
      case "admin":
        nodes = await administration(ac.signal, key);
        break;
      default:
        nodes = await home(ac.signal, { canSave });
    }
    if (ac.signal.aborted) return;
    target.replaceChildren(...nodes.filter(Boolean));
    // The task page decides on fresh status whether it shows progress or
    // the report; the breadcrumb follows its heading.
    let announced = $("#crumb")?.textContent.trim() || pageName(path, resource);
    if (path === "task") {
      const title = target.querySelector(".page-head h1")?.textContent.trim();
      if (title) announced = paintTitle(title);
    }
    markShown();
    syncMainButton();
    syncBackButton();
    if (!same) {
      announceRoute(announced);
      if (!document.querySelector(".modal-backdrop, .lightbox-backdrop")) {
        const active = document.activeElement;
        if (
          !active ||
          active === document.body ||
          active === document.documentElement ||
          !target.contains(active)
        ) {
          target.focus({ preventScroll: true });
        }
      }
    }
  } catch (e) {
    if (!ac.signal.aborted) {
      renderedPath = "";
      renderFailed = true;
      // A missing or forbidden task will not come back on retry; send the
      // user to history, where the task would be listed.
      const gone = [403, 404].includes(e.status);
      const taskGone = gone && path === "task";
      target.replaceChildren(
        head(names[path]),
        note(e.message, gone ? "warn" : "bad"),
        el(
          "div",
          { class: "actions" },
          !taskGone && btn(t("重试"), render, "secondary", "refresh"),
          taskGone
            ? link(t("返回历史"), "history", "secondary")
            : link(t("返回工作台"), "home", "ghost"),
        ),
      );
    }
  } finally {
    if (!ac.signal.aborted) target.setAttribute("aria-busy", "false");
  }
}
function paintRetentionPill() {
  const pill = $("#retention-pill");
  if (!pill) return;
  if (!state.system || state.group) {
    pill.hidden = true;
    return;
  }
  const days = state.system.retention_days;
  pill.hidden = false;
  pill.replaceChildren(icon("shield"), el("span", {}, retentionLabel(days)));
  pill.className = "retention-pill" + (days === 0 ? " is-zero" : "");
  if (state.account?.role === "admin") {
    pill.setAttribute("href", "#admin/retention");
    pill.title = t("点击管理测试记录留存策略");
  } else {
    pill.removeAttribute("href");
    pill.title = t("当前实例测试记录留存策略");
  }
}
async function loadSystemInfo() {
  try {
    state.system = await api("/v1/system/info");
  } catch {
    state.system = null;
  }
  paintRetentionPill();
}
function closeOverlaysForNavigation() {
  for (const lb of [...document.querySelectorAll(".lightbox-backdrop")].reverse()) {
    if (typeof lb.__forceClose === "function") lb.__forceClose();
    else if (typeof lb.__closeModal === "function") lb.__closeModal();
    else {
      const closeBtn = lb.querySelector(".lightbox-close");
      if (closeBtn) closeBtn.click();
      else lb.remove();
    }
  }
  for (const mb of [...document.querySelectorAll(".modal-backdrop")].reverse()) {
    if (typeof mb.__forceClose === "function") mb.__forceClose();
    else mb.remove();
  }
  for (const drawer of document.querySelectorAll(".cell-drawer.is-open")) {
    const closeBtn = drawer.querySelector(".cell-drawer-close, .drawer-close");
    if (closeBtn) closeBtn.click();
    else drawer.classList.remove("is-open");
  }
  for (const trigger of document.querySelectorAll(
    '.action-menu-trigger[aria-expanded="true"]',
  )) {
    trigger.click();
  }
  if (!document.querySelector(".modal-backdrop, .lightbox-backdrop")) {
    document.documentElement.classList.remove("modal-open");
    for (const child of document.body.children) {
      if (child.inert) child.inert = false;
    }
  }
  syncBackButton();
  syncMainButton();
}
function showSetup(info) {
  closeOverlaysForNavigation();
  renderController?.abort();
  renderedPath = "";
  state.account = null;
  state.csrf = "";
  $("#workspace").hidden = true;
  $("#login").hidden = true;
  $("#initial").hidden = true;
  const setupEl = $("#setup");
  setupEl.hidden = false;
  renderSetupWizard(setupEl, info, async () => {
    setupEl.hidden = true;
    setupEl.replaceChildren();
    await enter();
  });
}
// login(reason, hint): reason is an error shown under the form; hint is a
// neutral note above it (e.g. after the session expired).
function login(reason = "", hint = "") {
  closeOverlaysForNavigation();
  renderController?.abort();
  renderedPath = "";
  state.account = null;
  state.csrf = "";
  state.group = "";
  state.groups = [];
  state.launch = null;
  state.system = null;
  $("#setup").hidden = true;
  $("#workspace").hidden = true;
  $("#login").hidden = false;
  $("#initial").hidden = true;
  $("#content").replaceChildren();
  setLoginError(reason);
  $("#login-hint").textContent = hint;
  $("#login-form").reset();
  $('#login-form [name="password"]').type = "password";
  $("#password-toggle").textContent = t("显示");
  $("#password-toggle").setAttribute("aria-pressed", "false");
}
function setLoginError(message) {
  $("#login-error").textContent = message;
  for (const n of $("#login-form").querySelectorAll("input"))
    if (message) n.setAttribute("aria-invalid", "true");
    else n.removeAttribute("aria-invalid");
}
async function enter(start = "", miniCSRF = "") {
  const me = await api("/v1/auth/me");
  if (mini && (me.source !== "telegram" || me.csrf_token !== miniCSRF)) {
    throw Error(t("Telegram 会话未建立，请从机器人重新打开。"));
  }
  state.account = me.account;
  state.csrf = me.csrf_token || "";
  state.source = me.source || "";
  await Promise.all([loadGroups(), loadSystemInfo()]);
  let path;
  if (start) {
    if (start.startsWith("launch_")) {
      const launch = await api("/v1/telegram/launch/" + enc(start.slice(7)));
      state.launch = launch;
      writeScope(launch.group_id || "");
      path = launch.draft_id ? "draft/" + enc(launch.draft_id) : "new";
    } else if (start.startsWith("draft_")) path = "draft/" + enc(start);
    else if (start.startsWith("task_")) path = "task/" + enc(start);
    else throw Error(t("此任务入口无法识别，请重新从机器人打开。"));
  }
  $("#setup").hidden = true;
  $("#login").hidden = true;
  $("#login-hint").textContent = "";
  $("#initial").hidden = true;
  $("#workspace").hidden = false;
  paintNetwork();
  $("#user-name").textContent =
    state.account.name || state.account.username || t("Telegram 用户");
  $("#role-label").textContent =
    state.account.role === "admin" ? t("实例管理员") : t("成员");
  $("#avatar").textContent =
    Array.from($("#user-name").textContent)[0]?.toUpperCase() || "汐";
  paintRetentionPill();
  if (path) window.history.replaceState(null, "", "#" + path);
  await render();
}
async function logout() {
  if (!(await confirmLeave())) return;
  closeOverlaysForNavigation();
  try {
    await post("/v1/auth/logout");
  } catch (e) {
    if (e.status !== 401) {
      show(e.message, true);
      return;
    }
  }
  window.history.replaceState(null, "", location.pathname);
  if (mini && bridge) {
    state.account = null;
    $("#workspace").hidden = true;
    $("#content").replaceChildren();
    $("#initial").hidden = false;
    $("#initial").textContent = t("已退出。请从机器人重新打开工作台。");
    bridge.close();
    return;
  }
  login();
}
async function boot() {
  if (mini) {
    try {
      if (!bridge?.initData)
        throw Error(t("请从 Telegram 机器人重新打开此入口。"));
      const auth = await post("/v1/auth/mini-app", {
        init_data: bridge.initData,
        framed: window.top !== window.self,
      });
      // Strip Telegram's original fragment once the SDK has consumed it.
      if (location.hash.includes("tgWebApp"))
        window.history.replaceState(null, "", location.pathname);
      bridge.ready();
      bridge.expand();
      setupTelegram();
      if (bridge.isVersionAtLeast?.("6.1"))
        bridge.BackButton?.onClick(handleMiniBack);
      const savedRoute = ["task", "draft"].includes(parseRoute()[0]);
      await enter(savedRoute ? "" : auth.start_param, auth.csrf_token);
    } catch (e) {
      state.account = null;
      $("#workspace").hidden = true;
      $("#initial").hidden = false;
      $("#initial").replaceChildren(
        document.createTextNode(e.message + " "),
        el(
          "a",
          { href: "/", target: "_blank", rel: "noopener" },
          t("在浏览器使用独立账号"),
        ),
      );
    }
    return;
  }
  try {
    await enter();
  } catch (e) {
    if (e.status === 401) {
      try {
        const st = await api("/v1/setup/status");
        if (st.needs_setup) {
          showSetup(st);
          return;
        }
      } catch {}
    }
    login(e.status === 401 ? "" : e.message);
  }
}
$("#login-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const f = e.currentTarget,
    b = e.submitter ?? f.querySelector('button[type="submit"]');
  if (b.disabled) return;
  b.disabled = true;
  b.setAttribute("aria-busy", "true");
  setLoginError("");
  try {
    const d = new FormData(f);
    await post("/v1/auth/login", {
      username: String(d.get("username")).trim(),
      password: String(d.get("password")),
    });
    f.reset();
    await enter();
  } catch (err) {
    setLoginError(err.status === 401 ? t("账号或密码不正确。") : err.message);
    haptic("error");
    f.querySelector('[name="password"]').select();
  } finally {
    b.disabled = false;
    b.removeAttribute("aria-busy");
  }
});
$("#password-toggle").addEventListener("click", (e) => {
  const field = $('#login-form [name="password"]');
  const visible = field.type === "password";
  field.type = visible ? "text" : "password";
  e.currentTarget.textContent = visible ? t("隐藏") : t("显示");
  e.currentTarget.setAttribute("aria-pressed", String(visible));
  field.focus();
});
$("#scope").addEventListener("change", async (e) => {
  const id = e.target.value;
  if (!(await confirmLeave())) {
    selectGroup();
    return;
  }
  if (
    state.launch &&
    id !== (state.launch.group_id || "") &&
    !(await confirmDialog({
      title: t("切换资源空间"),
      message: t("切换资源空间并放弃本次群内操作？"),
      confirmText: t("切换空间"),
    }))
  ) {
    selectGroup();
    return;
  }
  closeOverlaysForNavigation();
  state.group = id;
  state.launch = null;
  renderController?.abort();
  canManageGroup = false;
  renderedPath = "";
  paintRetentionPill();
  $("#content").replaceChildren(skeleton());
  $("#content").setAttribute("aria-busy", "true");
  await groupPermissions();
  if (!state.account || state.group !== id) return;
  writeScope(id, "home");
  render();
});
$(".skip").addEventListener("click", (e) => {
  e.preventDefault();
  $("#content").focus();
});
$("#logout").addEventListener("click", logout);
// ---- unsaved changes guard ---------------------------------------------------
// In-app links, hash routes, the browser back button, the space switcher and
// reloads all ask before discarding edits in a form() marked data-dirty.
const plainClick = (event) =>
  !event.defaultPrevented &&
  !event.button &&
  !event.metaKey &&
  !event.ctrlKey &&
  !event.shiftKey &&
  !event.altKey;
document.addEventListener(
  "click",
  async (event) => {
    const a = event.target.closest?.("a[href]");
    if (!a || !plainClick(event) || a.target === "_blank" || a.hasAttribute("download"))
      return;
    if (!state.account || !hasUnsaved(document.body)) return;
    const url = new URL(a.href, location.href);
    if (url.origin !== location.origin || url.href === location.href) return;
    event.preventDefault();
    event.stopImmediatePropagation();
    if (await confirmLeave(document.body)) {
      closeOverlaysForNavigation();
      a.click();
    }
  },
  true,
);
// A navigation that already changed the URL (hash route, back button) is
// rolled back while the prompt is open and resumed only if the user leaves.
// One traversal can fire both popstate and hashchange, and undoing it fires
// them again, so every event goes through navigated(). Only events that land
// on the very entry and URL already on screen (the second event of one
// traversal, the echo of a rollback) are skipped; any other navigation
// renders as usual, even to a URL that was shown before and then replaced in
// place (admin tabs). While the prompt is open no event renders or opens
// another prompt, and a further back/forward is undone again.
let leavePrompt = null, // pending unsaved-changes prompt
  rollback = null; // the guard's own traversal to the shown entry, until it commits
function navigationAPI() {
  const nav = window.navigation;
  return typeof nav?.traverseTo === "function" && nav.currentEntry ? nav : null;
}
function entryKey() {
  return navigationAPI()?.currentEntry.key;
}
function markShown() {
  shownURL = location.href;
  shownKey = entryKey();
}
const onShownEntry = () => shownKey !== undefined && entryKey() === shownKey;
// Returns to the page on screen. Traversing keeps both history entries; when
// that is not possible the new entry is rewritten in place.
function backToShown(oldURL) {
  const nav = navigationAPI();
  if (
    nav &&
    shownKey !== undefined &&
    nav.currentEntry.key !== shownKey &&
    nav.entries().some((entry) => entry.key === shownKey)
  ) {
    const pending = nav
      .traverseTo(shownKey)
      .committed.catch(() => {})
      .finally(() => {
        if (rollback === pending) rollback = null;
      });
    rollback = pending;
    return true;
  }
  window.history.replaceState(window.history.state, "", oldURL || shownURL);
  return false;
}
async function navigated(scroll, oldURL) {
  const next = location.href;
  if (onShownEntry() && next === shownURL) return;
  if (leavePrompt) {
    // Our own rollback still landing, or already back on the shown page.
    if (rollback || onShownEntry() || next === shownURL) return;
    // The user moved again while being asked.
    backToShown();
    return;
  }
  // Leaving clears the dirty marks and tears down any open modal/lightbox
  // overlays so a resumed traversal renders cleanly on an active workspace.
  if (!hasUnsaved(document.body)) {
    closeOverlaysForNavigation();
    if (scroll) window.scrollTo(0, 0);
    render();
    return;
  }
  const nextState = window.history.state,
    target = entryKey(),
    traversed = backToShown(oldURL);
  leavePrompt = confirmLeave(document.body);
  let leave;
  try {
    leave = await leavePrompt;
  } finally {
    leavePrompt = null;
  }
  if (!leave) return;
  closeOverlaysForNavigation();
  if (traversed) {
    await rollback;
    const nav = navigationAPI();
    if (nav?.entries().some((entry) => entry.key === target)) {
      nav.traverseTo(target).finished.catch(() => {});
      return;
    }
  }
  window.history.replaceState(nextState, "", next);
  if (scroll) window.scrollTo(0, 0);
  render();
}
window.addEventListener("beforeunload", (event) => {
  if (!state.account || !hasUnsaved(document.body)) return;
  event.preventDefault();
  event.returnValue = "";
});
$("#content").addEventListener("click", event => {
  const link = event.target.closest("a");
  if (!link || event.defaultPrevented || event.button || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
  const url = new URL(link.href);
  if (url.origin !== location.origin || url.pathname !== location.pathname || !Object.values(bookmarkKeys).some(key => url.searchParams.has(key)) || url.hash) return;
  event.preventDefault();
  window.history.pushState(null,"",url);
  window.scrollTo(0,0);
  render();
});
window.addEventListener("hashchange", (event) => navigated(true, event.oldURL));
window.addEventListener("popstate", () => {
  // Hash entries are handled by the hashchange that follows.
  if (!location.hash) navigated(false);
});
window.addEventListener("tide-refresh", render);
// A page that rewrote its own URL in place (admin sections) is still the page
// on screen: later reloads keep its content and the guard treats the new URL
// as the one shown.
window.addEventListener("tide-route-replaced", () => {
  if (!state.account) return;
  const [path, key] = parseRoute();
  renderedPath = path + "/" + key + location.search;
  const announced = paintTitle(pageName(path), { page: path, key, number: "" });
  announceRoute(announced);
  syncBackButton();
  syncMainButton();
  markShown();
});
window.addEventListener("tide-logout", logout);
window.addEventListener("tide-expired", () => {
  closeOverlaysForNavigation();
  if (mini) {
    renderController?.abort();
    state.account = null;
    $("#workspace").hidden = true;
    $("#content").replaceChildren();
    $("#initial").hidden = false;
    $("#initial").textContent = t("会话已失效，请从机器人重新进入。");
  } else
    // The URL (hash or report bookmark) is kept, so signing in again reopens
    // the same page.
    login("", t("会话已失效，请重新登录。登录后将回到刚才的页面。"));
});
// ---- connectivity ------------------------------------------------------------
function paintNetwork() {
  const banner = $("#net-status");
  if (!banner) return;
  if (navigator.onLine === false)
    banner.replaceChildren(
      icon("alert"),
      el("span", {}, t("网络已断开，恢复后将自动重试。")),
    );
  else banner.replaceChildren();
}
window.addEventListener("offline", paintNetwork);
window.addEventListener("online", () => {
  paintNetwork();
  // Reload a page that failed while offline; working pages keep their state.
  if (state.account && renderFailed) render();
});
window.addEventListener("tide-groups", async () => {
  try {
    await loadGroups();
    await render();
  } catch (e) {
    show(e.message, true);
  }
});
window.addEventListener("tide-system", async () => {
  await loadSystemInfo();
});
window.addEventListener("tide-profile", (e) => {
  if (!state.account) return;
  if (e.detail?.name) state.account.name = e.detail.name;
  $("#user-name").textContent =
    state.account.name || state.account.username || t("Telegram 用户");
  $("#avatar").textContent =
    Array.from($("#user-name").textContent)[0]?.toUpperCase() || "汐";
});
window.addEventListener("tide-paint-theme", paintTheme);

// ---- appearance: theme and language -------------------------------------
const root = document.documentElement;
function paintTheme() {
  const dark = root.dataset.theme === "dark";
  let saved = null;
  try {
    saved = localStorage.getItem("tide-theme");
  } catch {}
  const native =
    mini && !saved && typeof window.__applyTelegramTheme === "function"
      ? window.__applyTelegramTheme(true)
      : (typeof window.__applyTelegramTheme === "function" &&
          window.__applyTelegramTheme(false),
        null);
  // Mirrors the --bg / --surface / --brand tokens in workspace.css.
  const bg = native?.bg || (dark ? "#0b0d1c" : "#f5f6fb");
  const header = native?.header || (dark ? "#13162b" : "#ffffff");
  const bottom = native?.bottom || header;
  const meta = document.querySelector('meta[name="theme-color"]');
  if (meta) meta.content = bg;
  paintThemeButtons();
  try {
    if (bridge?.isVersionAtLeast?.("6.1")) {
      bridge.setHeaderColor(header);
      bridge.setBackgroundColor(bg);
      if (bridge.MainButton?.setParams) {
        bridge.MainButton.setParams({
          color: native?.button || (dark ? "#818cf8" : "#4f46e5"),
          text_color: native?.buttonText || (dark ? "#0b0d1c" : "#ffffff"),
        });
      }
    }
    if (bridge?.isVersionAtLeast?.("7.10")) bridge.setBottomBarColor(bottom);
  } catch {}
}
function paintThemeButtons() {
  const dark = root.dataset.theme === "dark";
  const label = dark ? t("切换到浅色") : t("切换到深色");
  for (const b of document.querySelectorAll(".theme-toggle")) {
    if (b.classList.contains("with-label")) {
      // Text buttons are named by their visible label.
      b.replaceChildren(icon(dark ? "sun" : "moon"), el("span", {}, label));
      b.removeAttribute("aria-label");
      continue;
    }
    b.replaceChildren(icon(dark ? "sun" : "moon"));
    b.setAttribute("aria-label", label);
    b.title = label;
  }
}
function setTheme(theme, remember = true) {
  root.dataset.theme = theme;
  if (remember)
    try {
      localStorage.setItem("tide-theme", theme);
    } catch {}
  paintTheme();
}
document.addEventListener("click", (e) => {
  const toggle = e.target.closest(".theme-toggle");
  if (toggle) {
    haptic("light");
    setTheme(root.dataset.theme === "dark" ? "light" : "dark");
  }
  const langBtn = e.target.closest(".lang-toggle");
  if (langBtn) switchLanguage();
});
async function switchLanguage() {
  if (!(await confirmLeave())) return;
  try {
    localStorage.setItem("tide-lang", lang === "en" ? "zh-CN" : "en");
  } catch {}
  location.reload();
}
matchMedia("(prefers-color-scheme: dark)").addEventListener?.("change", (e) => {
  let saved = null;
  try {
    saved = localStorage.getItem("tide-theme");
  } catch {}
  if (!saved && !mini) setTheme(e.matches ? "dark" : "light", false);
});
for (const n of document.querySelectorAll("[data-i18n]")) n.textContent = t(n.dataset.i18n);
for (const n of document.querySelectorAll("[data-i18n-label]")) {
  n.setAttribute("aria-label", t(n.dataset.i18nLabel));
  n.title = n.getAttribute("aria-label");
}
for (const b of document.querySelectorAll(".lang-toggle")) b.textContent = lang === "en" ? "中文" : "EN";
paintTheme();

async function handleMiniBack() {
  const lightbox = [...document.querySelectorAll(".lightbox-backdrop")].pop();
  if (lightbox) {
    if (typeof lightbox.__closeModal === "function") lightbox.__closeModal();
    else lightbox.querySelector(".lightbox-close")?.click();
    syncBackButton();
    syncMainButton();
    return;
  }
  const modals = [...document.querySelectorAll(".modal-backdrop")];
  if (modals.length) {
    const top = modals[modals.length - 1];
    if (typeof top.__closeModal === "function") await top.__closeModal();
    else top.querySelector(".modal-close")?.click();
    syncBackButton();
    syncMainButton();
    return;
  }
  const drawer = document.querySelector(".cell-drawer.is-open");
  if (drawer) {
    drawer.querySelector(".cell-drawer-close, .drawer-close")?.click();
    syncBackButton();
    return;
  }
  const openMenu = document.querySelector(
    '.action-menu-trigger[aria-expanded="true"]',
  );
  if (openMenu) {
    openMenu.click();
    return;
  }
  if (!(await confirmLeave())) return;
  const [p, key] = parseRoute();
  if (p === "task") route("history");
  else if (p === "rule") route("rules");
  else if (p === "draft") route("new");
  else if (p === "admin" && !state.group && resolveAdminRoute(key).module !== "overview")
    route("admin");
  else if (p !== "home") route("home");
}
// ---- Telegram Mini App ----------------------------------------------------
// The native MainButton mirrors the page's primary action ([data-main]), so the
// call to action stays reachable above the keyboard and Telegram's chrome.
let mainTarget = null;
function syncMainButton() {
  const main = bridge?.MainButton;
  if (!main || !bridge.isVersionAtLeast?.("6.1")) return;
  if (document.querySelector(".modal-backdrop, .lightbox-backdrop")) {
    mainTarget = null;
    root.classList.remove("tg-main");
    main.hide();
    return;
  }
  const next = [...document.querySelectorAll("#content [data-main]")].find(
    (b) => b.isConnected && !b.closest('[hidden], [aria-hidden="true"]'),
  );
  mainTarget = next || null;
  root.classList.toggle("tg-main", Boolean(next));
  if (!next) {
    main.hide();
    return;
  }
  main.setText(next.textContent.trim());
  if (next.disabled) {
    main.disable();
    if (next.getAttribute("aria-busy") === "true") main.showProgress?.(false);
    else main.hideProgress?.();
  } else {
    main.enable();
    main.hideProgress?.();
  }
  main.show();
}
function setupTelegram() {
  if (!bridge) return;
  paintTheme();
  bridge.onEvent?.("themeChanged", () => {
    let saved = null;
    try {
      saved = localStorage.getItem("tide-theme");
    } catch {}
    if (!saved) setTheme(bridge.colorScheme === "dark" ? "dark" : "light", false);
  });
  window.addEventListener("tide-overlay-change", () => {
    syncBackButton();
    syncMainButton();
  });
  new MutationObserver(() => {
    queueMicrotask(() => {
      syncBackButton();
      syncMainButton();
    });
  }).observe(document.body, { childList: true });
  if (!bridge.MainButton || !bridge.isVersionAtLeast?.("6.1")) return;
  bridge.MainButton.onClick(() => {
    haptic("light");
    mainTarget?.click();
  });
  new MutationObserver(() => queueMicrotask(syncMainButton)).observe($("#content"), {
    subtree: true,
    childList: true,
    characterData: true,
    attributes: true,
    attributeFilter: ["disabled", "hidden", "aria-busy", "aria-hidden"],
  });
  bridge.disableVerticalSwipes?.();
}
boot();
