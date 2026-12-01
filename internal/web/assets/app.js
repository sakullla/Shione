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
  waves,
} from "./ui.js";
import { home, history, usagePage, rules, detail } from "./reports.js";
import { wizard } from "./wizard.js";
import { account, administration } from "./settings.js";

const names = {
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
};
const icons = {
  home: "M3 3h7v7H3z M14 3h7v7h-7z M3 14h7v7H3z M14 14h7v7h-7z",
  new: "M12 4v16 M4 12h16",
  history: "M3 12a9 9 0 1 0 3-6.7 M3 4v5h5 M12 7v5l3 2",
  rules: "M4 5h16v15H4z M8 9h8 M8 13h6 M8 17h4",
  usage: "M3 20h18 M6 16v-4 M12 16V5 M18 16V9",
  account: "M15.5 7.5a3.5 3.5 0 1 1-7 0 3.5 3.5 0 1 1 7 0 M4 20c0-8 16-8 16 0",
  admin: "M12 3l8 3v6c0 4-4 7-8 9-4-2-8-5-8-9V6z M9 12l2 2 4-5",
};
let renderController,
  canManageGroup = false;
const mini = document.documentElement.dataset.mini === "true";
const bridge = mini ? window.Telegram?.WebApp : null;
function icon(key) {
  const ns = "http://www.w3.org/2000/svg",
    n = document.createElementNS(ns, "svg"),
    p = document.createElementNS(ns, "path");
  n.setAttribute("viewBox", "0 0 24 24");
  n.setAttribute("aria-hidden", "true");
  p.setAttribute("d", icons[key]);
  n.append(p);
  return n;
}
function parseRoute() {
  const match = location.hash.slice(1).split("/");
  let id = "";
  try {
    id = decodeURIComponent(match[1] || "");
  } catch {}
  return [Object.hasOwn(names, match[0]) ? match[0] : "home", id];
}
function paintNav(page) {
  const options = ["home", "new", "history", "rules", "usage", "account"];
  if (state.group ? canManageGroup : state.account.role === "admin")
    options.push("admin");
  $("#nav").replaceChildren(
    ...options.map((k) =>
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
      ),
    ),
  );
  $("#crumb").textContent = names[page] || names.home;
  document.title = names[page] + " · 听潮";
  if (bridge?.isVersionAtLeast?.("6.1")) {
    if (page === "home") bridge.BackButton?.hide();
    else bridge.BackButton?.show();
  }
}
function selectGroup() {
  const s = $("#scope");
  s.replaceChildren(
    el("option", { value: "" }, "个人空间"),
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
function writeScope(group, path) {
  const url = new URL(location.href);
  if (group) url.searchParams.set("group_id", group);
  else url.searchParams.delete("group_id");
  if (path) url.hash = path;
  window.history.replaceState(null, "", url);
}
async function restoreScope(group, page, signal) {
  if (group && !state.groups.some((g) => g.id === group))
    throw Error("此账号没有对应群空间的访问权限。");
  if (state.group !== group) {
    state.group = group;
    canManageGroup = false;
    selectGroup();
    await groupPermissions();
    if (signal.aborted) return;
  }
  writeScope(group);
  paintNav(page);
}
async function render() {
  if (!state.account) return;
  renderController?.abort();
  const ac = new AbortController();
  renderController = ac;
  const [path, id] = parseRoute();
  if (
    state.launch &&
    path !== "new" &&
    !(path === "draft" && state.launch.draft_id === id)
  )
    state.launch = null;
  paintNav(path);
  const target = $("#content");
  target.setAttribute("aria-busy", "true");
  try {
    let resource;
    if (path === "task" || path === "draft")
      resource = await api(
        (path === "task" ? "/v1/tasks/" : "/v1/drafts/") + enc(id),
        { signal: ac.signal },
      );
    const group = resource
      ? resource.group_id || ""
      : new URL(location.href).searchParams.get("group_id") || "";
    if (ac.signal.aborted) return;
    await restoreScope(group, path, ac.signal);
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
        nodes = await detail(id, resource, ac.signal);
        break;
      case "account":
        nodes = await account();
        break;
      case "admin":
        nodes = await administration(ac.signal);
        break;
      default:
        nodes = await home(ac.signal);
    }
    if (ac.signal.aborted) return;
    target.replaceChildren(...nodes.filter(Boolean));
    target.querySelectorAll(".ocean").forEach(waves);
  } catch (e) {
    if (!ac.signal.aborted)
      target.replaceChildren(
        head(names[path]),
        note(e.message),
        el(
          "div",
          { class: "actions" },
          btn("重试", render),
          link("返回工作台", "home"),
        ),
      );
  } finally {
    if (!ac.signal.aborted) target.setAttribute("aria-busy", "false");
  }
}
function login(reason = "") {
  renderController?.abort();
  state.account = null;
  state.csrf = "";
  state.group = "";
  state.groups = [];
  state.launch = null;
  $("#workspace").hidden = true;
  $("#login").hidden = false;
  $("#initial").hidden = true;
  $("#content").replaceChildren();
  $("#login-error").textContent = reason;
  $("#login-form").reset();
  if (!$("#login .ocean").childElementCount) waves($("#login .ocean"));
}
async function enter(start = "", miniCSRF = "") {
  const me = await api("/v1/auth/me");
  if (mini && (me.source !== "telegram" || me.csrf_token !== miniCSRF)) {
    throw Error("Telegram 会话未建立，请从机器人重新打开。");
  }
  state.account = me.account;
  state.csrf = me.csrf_token || "";
  state.source = me.source || "";
  await loadGroups();
  let path;
  if (start) {
    if (start.startsWith("launch_")) {
      const launch = await api("/v1/telegram/launch/" + enc(start.slice(7)));
      state.launch = launch;
      writeScope(launch.group_id || "");
      path = launch.draft_id ? "draft/" + enc(launch.draft_id) : "new";
    } else if (start.startsWith("draft_")) path = "draft/" + enc(start);
    else if (start.startsWith("task_")) path = "task/" + enc(start);
    else throw Error("此任务入口无法识别，请重新从机器人打开。");
  }
  $("#login").hidden = true;
  $("#initial").hidden = true;
  $("#workspace").hidden = false;
  $("#user-name").textContent =
    state.account.name || state.account.username || state.account.id;
  $("#role-label").textContent =
    state.account.role === "admin" ? "实例管理员" : "成员";
  $("#avatar").textContent =
    Array.from($("#user-name").textContent)[0]?.toUpperCase() || "听";
  if (path) window.history.replaceState(null, "", "#" + path);
  await render();
}
async function logout() {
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
    $("#initial").textContent = "已退出。请从机器人重新打开工作台。";
    bridge.close();
    return;
  }
  login();
}
async function boot() {
  if (mini) {
    try {
      if (!bridge?.initData)
        throw Error("请从 Telegram 机器人重新打开此入口。");
      const auth = await post("/v1/auth/mini-app", {
        init_data: bridge.initData,
        framed: window.top !== window.self,
      });
      // Strip Telegram's original fragment once the SDK has consumed it.
      if (location.hash.includes("tgWebApp"))
        window.history.replaceState(null, "", location.pathname);
      bridge.ready();
      bridge.expand();
      if (bridge.isVersionAtLeast?.("6.1"))
        bridge.BackButton?.onClick(() => {
          const [p] = parseRoute();
          route(p === "task" ? "history" : "home");
        });
      const savedRoute = /^(task|draft)\/[A-Za-z0-9_-]+$/.test(
        location.hash.slice(1),
      );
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
          "在浏览器使用独立账号",
        ),
      );
    }
    return;
  }
  try {
    await enter();
  } catch (e) {
    login(e.status === 401 ? "" : e.message);
  }
}
$("#login-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const f = e.currentTarget,
    b = e.submitter ?? f.querySelector('button[type="submit"]');
  if (b.disabled) return;
  b.disabled = true;
  $("#login-error").textContent = "";
  try {
    const d = new FormData(f);
    await post("/v1/auth/login", {
      username: String(d.get("username")).trim(),
      password: String(d.get("password")),
    });
    f.reset();
    await enter();
  } catch (err) {
    $("#login-error").textContent =
      err.status === 401 ? "账号或密码不正确。" : err.message;
  } finally {
    b.disabled = false;
  }
});
$("#scope").addEventListener("change", async (e) => {
  const id = e.target.value;
  if (
    state.launch &&
    id !== (state.launch.group_id || "") &&
    !window.confirm("切换资源空间并放弃本次群内操作？")
  ) {
    selectGroup();
    return;
  }
  state.group = id;
  state.launch = null;
  renderController?.abort();
  canManageGroup = false;
  $("#content").replaceChildren();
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
window.addEventListener("hashchange", () => {
  window.scrollTo(0, 0);
  render();
});
window.addEventListener("tide-refresh", render);
window.addEventListener("tide-logout", logout);
window.addEventListener("tide-expired", () => {
  if (mini) {
    renderController?.abort();
    state.account = null;
    $("#workspace").hidden = true;
    $("#content").replaceChildren();
    $("#initial").hidden = false;
    $("#initial").textContent = "会话已失效，请从机器人重新进入。";
  } else login("请重新登录。");
});
window.addEventListener("tide-groups", async () => {
  try {
    await loadGroups();
    await render();
  } catch (e) {
    show(e.message, true);
  }
});
boot();
