export const state = {
  account: null,
  csrf: "",
  source: "",
  groups: [],
  group: "",
  launch: null,
};
export const $ = (sel) => document.querySelector(sel);
export function el(tag, attr = {}, ...children) {
  const n = document.createElement(tag);
  for (const [key, v] of Object.entries(attr || {})) {
    if (v === undefined || v === null || v === false) continue;
    if (key === "class") n.className = v;
    else if (key.startsWith("on") && typeof v === "function")
      n.addEventListener(key.slice(2), v);
    else if (
      key === "checked" ||
      key === "disabled" ||
      key === "selected" ||
      key === "required" ||
      key === "hidden"
    )
      n[key] = Boolean(v);
    else n.setAttribute(key, String(v));
  }
  for (const c of children.flat(Infinity))
    if (c !== null && c !== undefined && c !== false)
      n.append(c instanceof Node ? c : document.createTextNode(String(c)));
  return n;
}
export function show(message, bad = false) {
  const n = $("#notice");
  n.textContent = message;
  n.setAttribute("role", bad ? "alert" : "status");
  n.className = bad ? "error" : "";
  n.hidden = false;
  clearTimeout(n.hideTimer);
  n.hideTimer = setTimeout(() => (n.hidden = true), bad ? 10000 : 5000);
}
export function errorText(e) {
  return e.message || "操作失败，请稍后重试。";
}
export async function act(target, fn) {
  if (target?.disabled) return;
  if (target) {
    target.disabled = true;
    target.setAttribute("aria-busy", "true");
  }
  try {
    return await fn();
  } catch (e) {
    if (e.name !== "AbortError") show(errorText(e), true);
  } finally {
    if (target) {
      target.disabled = false;
      target.removeAttribute("aria-busy");
    }
  }
}
export const btn = (text, fn, kind = "secondary") =>
  el(
    "button",
    { type: "button", class: kind, onclick: (e) => act(e.currentTarget, fn) },
    text,
  );
export const link = (label, hash, kind = "secondary") =>
  el("a", { href: "#" + hash, class: kind }, label);
export const head = (title, sub, ...actions) =>
  el(
    "div",
    { class: "page-head" },
    el("div", {}, el("h1", {}, title), sub && el("p", { class: "muted" }, sub)),
    el("div", { class: "actions" }, actions),
  );
export const panel = (title, ...nodes) =>
  el("section", { class: "panel" }, title && el("h2", {}, title), nodes);
export const field = (title, node, hint) =>
  el("label", {}, title, node, hint && el("small", { class: "hint" }, hint));
export const input = (name, type = "text", value = "", opts = {}) =>
  el("input", { name, type, value, ...opts });
export const check = (
  name,
  label,
  checked = false,
  value = "1",
  disabled = false,
) =>
  el(
    "label",
    { class: "check" },
    el("input", { name, type: "checkbox", value, checked, disabled }),
    label,
  );
export function select(name, choices, current) {
  const s = el(
    "select",
    { name },
    choices.map(([v, l]) => el("option", { value: v }, l)),
  );
  if (current !== undefined && current !== null) s.value = String(current);
  return s;
}
export const split = (v) =>
  String(v || "")
    .split(/[,，\n]/)
    .map((x) => x.trim())
    .filter(Boolean);
export function form(handler, ...nodes) {
  const issue = el("p", { class: "error-text", role: "alert", hidden: true });
  return el(
    "form",
    {
      class: "flow",
      onsubmit: (event) => {
        event.preventDefault();
        const f = event.currentTarget;
        issue.hidden = true;
        act(event.submitter, async () => {
          try {
            await handler(new FormData(f), f);
          } catch (error) {
            if (error.name === "AbortError" || !f.isConnected) return;
            issue.textContent = errorText(error);
            issue.hidden = false;
            issue.scrollIntoView({ block: "nearest" });
          }
        });
      },
    },
    nodes,
    issue,
  );
}
export const submit = (label, kind = "primary") =>
  el("button", { class: kind, type: "submit" }, label);
export const empty = (text) => el("p", { class: "empty" }, text);
export const note = (text) => el("p", { class: "note" }, text);
export const groupLabel = (id) =>
  state.groups.find((x) => x.id === id)?.name ||
  (id ? "群共享空间" : "个人空间");
export const groupQuery = () =>
  state.group ? "?group_id=" + encodeURIComponent(state.group) : "";
export const enc = encodeURIComponent;
export function openBookmark(key, number) {
  window.history.pushState(null, "", "?" + new URLSearchParams({[key]:number}));
  window.scrollTo(0, 0);
  reload();
}
export function route(path) {
  location.hash = path;
}
export function reload() {
  window.dispatchEvent(new Event("tide-refresh"));
}
export const shortDate = (value) => {
  const d = new Date(value);
  return !value || isNaN(d)
    ? "—"
    : d.toLocaleString("zh-CN", {
        month: "numeric",
        day: "numeric",
        hour: "2-digit",
        minute: "2-digit",
        hour12: false,
      });
};
export function bytes(n) {
  if (n === -1) return "不限";
  if (!Number.isFinite(n)) return "未知";
  const v = Math.abs(n);
  for (const [k, u] of [
    [2 ** 30, "GiB"],
    [2 ** 20, "MiB"],
    [2 ** 10, "KiB"],
  ])
    if (v >= k) return Number((n / k).toFixed(2)) + " " + u;
  return n + " B";
}
const states = {
  pending: "排队中",
  running: "执行中",
  canceling: "正在取消",
  cancelling: "正在取消",
  canceled: "已取消",
  partial: "部分完成",
  completed: "已完成",
  failed: "失败",
  online: "在线",
  offline: "离线",
  degraded: "服务受限",
  unknown: "未知",
  success: "成功",
  timeout: "超时",
  unsupported: "不支持",
  skipped: "已跳过",
  restricted: "受限",
  unselected: "未选",
  missing: "无结果",
};
export const statusName = (s) => states[s] || s || "未知";
export const badge = (s) =>
  el(
    "span",
    {
      class:
        "badge " +
        (["completed", "online", "success"].includes(s)
          ? "ok"
          : ["failed", "offline", "timeout"].includes(s)
            ? "bad"
            : [
                  "pending",
                  "running",
                  "partial",
                  "restricted",
                  "canceling",
                ].includes(s)
              ? "warn"
              : ""),
    },
    statusName(s),
  );
export const terminal = (s) =>
  ["completed", "failed", "partial", "canceled"].includes(s);
export function table(cols, rows) {
  return el(
    "div",
    { class: "table-wrap cards" },
    el(
      "table",
      {},
      el(
        "thead",
        {},
        el(
          "tr",
          {},
          cols.map((c) => el("th", { scope: "col" }, c)),
        ),
      ),
      el(
        "tbody",
        {},
        rows.map((r) =>
          el(
            "tr",
            {},
            r.map((v, i) => el("td", { "data-label": cols[i] }, v)),
          ),
        ),
      ),
    ),
  );
}
export const stat = (label, value, caption) =>
  el(
    "div",
    { class: "stat" },
    el("small", {}, label),
    el("strong", {}, value),
    caption && el("small", {}, caption),
  );
export function listRow(main, sub, ...end) {
  return el(
    "div",
    { class: "list-row" },
    el("div", {}, el("span", {}, main), sub && el("small", {}, sub)),
    el("div", { class: "actions" }, end),
  );
}
export async function api(path, { method = "GET", body, signal } = {}) {
  const headers = { Accept: "application/json" };
  if (body !== undefined) headers["Content-Type"] = "application/json";
  if (method !== "GET" && state.csrf) headers["X-CSRF-Token"] = state.csrf;
  let r;
  try {
    r = await fetch(path, {
      method,
      headers,
      body: body === undefined ? undefined : JSON.stringify(body),
      credentials: "same-origin",
      cache: "no-store",
      signal,
    });
  } catch (error) {
    if (error.name === "AbortError") throw error;
    throw Error("暂时无法连接工作台，请检查网络后重试。");
  }
  let data = {};
  try {
    data = await r.json();
  } catch {}
  if (!r.ok) {
    const msgs = {
      401: "会话已失效，请重新登录。",
      403: "当前账号没有此操作的权限。",
      404: "此记录不存在或已不可访问。",
      409: "内容已变更，请重新预览并确认。",
    };
    const message = typeof data.error === "string" ? data.error : "";
    const useful =
      /[\u3400-\u9fff]/.test(message) &&
      !/(?:task|draft|acct|rule)_[0-9a-f]{8}/i.test(message);
    let detail = msgs[r.status];
    if (message === "insufficient remaining quota for this scope")
      detail =
        "当前空间的剩余额度不足。可减少节点、改做轻量检查，或切换资源空间。";
    else if (useful && r.status < 500) detail = message;
    else if (!detail)
      detail =
        r.status >= 500
          ? "工作台暂时没有响应，请稍后重试。"
          : "未能完成操作，请检查填写的内容后重试。";
    const error = new Error(detail);
    error.status = r.status;
    error.data = data;
    if (r.status === 401 && state.account && path !== "/v1/auth/mini-app")
      window.dispatchEvent(new Event("tide-expired"));
    throw error;
  }
  return data;
}
export const post = (p, body = {}) => api(p, { method: "POST", body });
export const put = (p, body) => api(p, { method: "PUT", body });
export function waves(box) {
  const canvas = document.createElement("canvas");
  box.append(canvas);
  const draw = () => {
    const { width: w, height: h } = box.getBoundingClientRect();
    if (!w || !h) return;
    const dpr = Math.min(2, devicePixelRatio || 1);
    canvas.width = w * dpr;
    canvas.height = h * dpr;
    const g = canvas.getContext("2d");
    g.scale(dpr, dpr);
    for (let i = 0; i < 34; i++) {
      const t = i / 33;
      g.beginPath();
      for (let px = 0; px <= w + 3; px += 3) {
        const x = px / w,
          depth = h * (0.52 + 0.49 * t);
        const y =
          depth +
          h *
            (0.115 * Math.sin(x * 7.2 - t * 1.1) +
              0.11 * Math.sin(x * 12.7 + t * 1.7)) *
            (0.25 + 0.75 * x) +
          h * 0.084 * Math.cos(x * 4.5 + t * 5);
        if (px === 0) g.moveTo(px, y);
        else g.lineTo(px, y);
      }
      g.strokeStyle = "rgba(153,232,193," + (0.17 + 0.4 * (1 - t)) + ")";
      g.lineWidth = 0.85;
      g.stroke();
    }
  };
  draw();
  if (!box.resizeObserver) {
    const observer = new ResizeObserver(() => {
      if (!box.isConnected) {
        observer.disconnect();
        return;
      }
      draw();
    });
    observer.observe(box);
    box.resizeObserver = observer;
  }
}
