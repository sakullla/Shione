import { t, lang, locale, has } from "./i18n.js";
export { t, lang };
export const state = {
  account: null,
  csrf: "",
  source: "",
  groups: [],
  group: "",
  launch: null,
  system: null,
  quickInput: "",
};
export const $ = (sel) => document.querySelector(sel);
export const tg =
  document.documentElement.dataset.mini === "true"
    ? window.Telegram?.WebApp
    : null;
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
const paths = {
  home: "M3 3h7v7H3z M14 3h7v7h-7z M3 14h7v7H3z M14 14h7v7h-7z",
  new: "M12 5v14 M5 12h14",
  history: "M3 12a9 9 0 1 0 3-6.7 M3 4v5h5 M12 7v5l3 2",
  rules: "M5 4h14v16H5z M9 8h6 M9 12h6 M9 16h3",
  usage: "M4 20h16 M7 16v-5 M12 16V6 M17 16v-8",
  account: "M15.5 7.5a3.5 3.5 0 1 1-7 0 3.5 3.5 0 1 1 7 0 M4.5 20c.8-4 4-6 7.5-6s6.7 2 7.5 6",
  admin: "M12 3l8 3v6c0 4.5-3.5 7.5-8 9-4.5-1.5-8-4.5-8-9V6z M9 12l2 2 4-4.5",
  check: "M5 12.5l4.5 4.5L19 7.5",
  close: "M6 6l12 12 M18 6L6 18",
  info: "M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18z M12 11v5 M12 7.5v.5",
  alert: "M12 3.5l9.5 16.5h-19z M12 10v4.5 M12 17.5v.5",
  ok: "M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18z M8 12.5l3 3 5-6",
  x: "M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18z M9 9l6 6 M15 9l-6 6",
  clock: "M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18z M12 7v5l3 2",
  stop: "M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18z M9.5 9.5h5v5h-5z",
  server: "M4 4h16v6H4z M4 14h16v6H4z M8 7h.01 M8 17h.01",
  download: "M12 4v11 M7 10.5l5 5 5-5 M5 20h14",
  upload: "M12 20V9 M7 13.5l5-5 5 5 M5 4h14",
  refresh: "M20 11a8 8 0 0 0-14.6-4.5L4 8 M4 4v4h4 M4 13a8 8 0 0 0 14.6 4.5L20 16 M20 20v-4h-4",
  back: "M15 6l-6 6 6 6",
  chevron: "M9 6l6 6-6 6",
  file: "M14 3H6v18h12V7z M14 3v4h4 M9 13h6 M9 17h4",
  image: "M4 5h16v14H4z M4 16l4.5-4.5 4 4 3-3L20 17 M15.5 9.5h.01",
  activity: "M3 12h4l3-8 4 16 3-8h4",
  layers: "M12 3l9 5-9 5-9-5z M3 13l9 5 9-5",
  users: "M9 11a3.5 3.5 0 1 0 0-7 3.5 3.5 0 0 0 0 7z M2.5 20c.6-3.4 3.2-5.5 6.5-5.5s5.9 2.1 6.5 5.5 M16 4.5a3.3 3.3 0 0 1 0 6.3 M18 14.8c1.9.7 3.1 2.6 3.5 5.2",
  link: "M10 14a4 4 0 0 0 5.7 0l3-3a4 4 0 0 0-5.7-5.7l-1 1 M14 10a4 4 0 0 0-5.7 0l-3 3a4 4 0 0 0 5.7 5.7l1-1",
  code: "M8 8l-4 4 4 4 M16 8l4 4-4 4 M13.5 5l-3 14",
  inbox: "M3 13l3-8h12l3 8 M3 13v6h18v-6 M3 13h5l1.5 2.5h5L16 13h5",
  play: "M7 4.5v15l12.5-7.5z",
  compare: "M8 4v16 M16 4v16 M4 8h4 M16 16h4",
  telegram: "M21 4L3 11l6 2.5 M21 4l-3 16-9-6.5 M21 4L9 13.5V19l3.5-3.5",
  key: "M15 9a3 3 0 1 0 0-.01z M13 11.5L4 20.5 M7 17.5l2.5 2.5 M5.5 19l1.5 1.5",
  menu: "M4 7h16 M4 12h16 M4 17h16",
  sun: "M12 16a4 4 0 1 0 0-8 4 4 0 0 0 0 8z M12 2v2 M12 20v2 M4.9 4.9l1.4 1.4 M17.7 17.7l1.4 1.4 M2 12h2 M20 12h2 M4.9 19.1l1.4-1.4 M17.7 6.3l1.4-1.4",
  moon: "M20 14.5A8 8 0 0 1 9.5 4a8 8 0 1 0 10.5 10.5z",
  globe: "M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18z M3 12h18 M12 3c2.5 2.7 3.8 5.7 3.8 9s-1.3 6.3-3.8 9c-2.5-2.7-3.8-5.7-3.8-9S9.5 5.7 12 3z",
  zap: "M13 3L4 14h7l-1 7 9-11h-7z",
  filter: "M4 5h16l-6 8v6l-4-2v-4z",
  sliders: "M4 7h10 M18 7h2 M4 17h4 M12 17h8 M14 5v4 M8 15v4",
  save: "M5 4h11l3 3v13H5z M8 4v5h7V4 M8 20v-6h8v6",
  logout: "M15 4h3a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2h-3 M10 17l5-5-5-5 M15 12H4",
  spark: "M12 3l2 5.5L19.5 10 14 12l-2 6-2-6-5.5-2L10 8.5z",
  copy: "M9 9h10v11H9z M5 15H4a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1h10a1 1 0 0 1 1 1v1",
  zoom: "M11 19a8 8 0 1 0 0-16 8 8 0 0 0 0 16z M21 21l-4.35-4.35 M11 8v6 M8 11h6",
  grid: "M3 5h18v14H3z M3 10h18 M9 5v14 M15 5v14",
  list: "M8 6h13 M8 12h13 M8 18h13 M3.5 6h.01 M3.5 12h.01 M3.5 18h.01",
  external: "M14 4h6v6 M10 14L20 4 M18 13v6a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V7a1 1 0 0 1 1-1h6",
  trash: "M4 7h16 M10 11v6 M14 11v6 M6 7l1 13a1.5 1.5 0 0 0 1.5 1.4h7A1.5 1.5 0 0 0 17 20l1-13 M9 7V4.5A1.5 1.5 0 0 1 10.5 3h3A1.5 1.5 0 0 1 15 4.5V7",
  shield: "M12 3l7.5 3v6c0 4.5-3.2 7.5-7.5 9-4.3-1.5-7.5-4.5-7.5-9V6z",
  target: "M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18z M12 16a4 4 0 1 0 0-8 4 4 0 0 0 0 8z M12 12.5a.5.5 0 1 0 0-1 .5.5 0 0 0 0 1z",
  edit: "M4 20h4l10.5-10.5a2 2 0 0 0-2.8-2.8L5.2 17.2 4 20z M13.5 6.5l4 4",
  plus: "M12 5v14 M5 12h14",
  terminal: "M4 5h16v14H4z M8 9l3 3-3 3 M13 15h4",
  star: "M12 3l2.9 5.9 6.5.9-4.7 4.6 1.1 6.5L12 17.8 6.2 20.9l1.1-6.5L2.6 9.8l6.5-.9z",
  flask: "M9 3h6 M10 3v5.5L5.2 17.8A2 2 0 0 0 7 20.5h10a2 2 0 0 0 1.8-2.7L14 8.5V3 M8 14h8",
  palette: "M12 3a9 9 0 1 0 0 18h1.5a2.5 2.5 0 0 0 0-5H12a2 2 0 0 1 0-4h4a5 5 0 0 0 5-5 4 4 0 0 0-9-4z",
  eye: "M2 12s3.5-6 10-6 10 6 10 6-3.5 6-10 6-10-6-10-6z M12 15a3 3 0 1 0 0-6 3 3 0 0 0 0 6z",
  eyeOff: "M3 3l18 18 M10.6 10.6a2 2 0 0 0 2.8 2.8 M9.9 5.1A10.4 10.4 0 0 1 12 5c6.5 0 10 7 10 7a17.7 17.7 0 0 1-4.1 5.1 M6.6 6.6A17.7 17.7 0 0 0 2 12s3.5 7 10 7c1.6 0 3.1-.4 4.4-1",
  arrowUp: "M12 19V5 M6 11l6-6 6 6",
  arrowDown: "M12 5v14 M6 13l6 6 6-6",
  arrowRight: "M5 12h14 M13 6l6 6-6 6",
  chevronDown: "M6 9l6 6 6-6",
  more: "M12 6.5a1 1 0 1 0 0-.01z M12 12a1 1 0 1 0 0-.01z M12 17.5a1 1 0 1 0 0-.01z",
  search: "M11 19a8 8 0 1 0 0-16 8 8 0 0 0 0 16z M21 21l-4.35-4.35",
  plug: "M12 22v-5 M9 8V2 M15 8V2 M18 8v5a6 6 0 0 1-12 0V8z",
  dashboard: "M3 3h8v9H3z M13 3h8v5h-8z M13 10h8v11h-8z M3 14h8v7H3z",
  lock: "M5 11h14v10H5z M8 11V7a4 4 0 0 1 8 0v4",
  settings: "M12 15a3 3 0 1 0 0-6 3 3 0 0 0 0 6z M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09a1.65 1.65 0 0 0-1-1.51 1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09a1.65 1.65 0 0 0 1.51-1 1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9c.26.6.85 1 1.51 1H21a2 2 0 1 1 0 4h-.09c-.66 0-1.25.4-1.51 1z",
};
export function icon(name, cls = "icon") {
  const ns = "http://www.w3.org/2000/svg",
    n = document.createElementNS(ns, "svg"),
    p = document.createElementNS(ns, "path");
  n.setAttribute("viewBox", "0 0 24 24");
  n.setAttribute("aria-hidden", "true");
  n.setAttribute("class", cls);
  p.setAttribute("d", paths[name] || paths.info);
  n.append(p);
  return n;
}
// chipIcon renders a subtle icon container; tone is only used for semantic states (ok/warn/bad/info).
const semanticTones = new Set(["ok", "warn", "bad", "info"]);
export const chipIcon = (name, semanticTone = "") =>
  el(
    "span",
    {
      class:
        "chip-icon" +
        (semanticTones.has(semanticTone) ? " " + semanticTone : ""),
      "aria-hidden": "true",
    },
    icon(name),
  );
export async function copyText(text, successMsg) {
  const value = String(text || "");
  if (!value) return;
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(value);
      show(successMsg || t("已复制到剪贴板。"));
      return;
    }
  } catch {}
  const area = el("textarea", {
    readonly: "readonly",
    style: "position:fixed;opacity:0;pointer-events:none",
  });
  area.value = value;
  document.body.append(area);
  area.select();
  let ok = false;
  try {
    ok = document.execCommand("copy");
  } catch {}
  area.remove();
  if (ok) show(successMsg || t("已复制到剪贴板。"));
  else show(t("无法自动复制，请手动选择复制。"), true);
}
// Telegram haptics are a no-op outside the Mini App.
export function haptic(kind) {
  try {
    if (!tg?.HapticFeedback) return;
    if (kind === "light") tg.HapticFeedback.impactOccurred("light");
    else tg.HapticFeedback.notificationOccurred(kind);
  } catch {}
}
const MAX_TOASTS = 3;
// Toast tones: true or "error" is an error (alert role, 10 s); "warn" and
// "info" are polite notices; false/"ok" is a success confirmation.
const toastTones = {
  ok: { cls: "", icon: "ok", role: "status", ms: 4500, haptic: "success" },
  info: { cls: " info", icon: "info", role: "status", ms: 6000, haptic: "light" },
  warn: { cls: " warn", icon: "alert", role: "status", ms: 8000, haptic: "warning" },
  error: { cls: " error", icon: "alert", role: "alert", ms: 10000, haptic: "error" },
};
export function show(message, bad = false) {
  const tone =
    toastTones[bad === true ? "error" : typeof bad === "string" ? bad : "ok"] ||
    toastTones.ok;
  const stack = $("#notice");
  if (!stack) return;
  while (stack.children.length >= MAX_TOASTS) {
    const oldest = stack.firstElementChild;
    if (typeof oldest?.__dismiss === "function") oldest.__dismiss();
    else oldest?.remove();
  }
  let timer = 0;
  let closed = false;
  const dismiss = () => {
    if (closed) return;
    closed = true;
    clearTimeout(timer);
    item.remove();
    if (!stack.children.length) stack.hidden = true;
  };
  const close = el(
    "button",
    {
      type: "button",
      class: "toast-close",
      "aria-label": t("关闭提示"),
      onclick: dismiss,
    },
    icon("close"),
  );
  const item = el(
    "div",
    {
      class: "toast" + tone.cls,
      role: tone.role,
    },
    icon(tone.icon),
    el("span", { class: "toast-text" }, message),
    close,
  );
  item.__dismiss = dismiss;
  const duration = tone.ms;
  const schedule = () => {
    clearTimeout(timer);
    if (!closed) timer = setTimeout(dismiss, duration);
  };
  const pause = () => clearTimeout(timer);
  item.addEventListener("mouseenter", pause);
  item.addEventListener("mouseleave", schedule);
  item.addEventListener("focusin", pause);
  item.addEventListener("focusout", schedule);
  stack.append(item);
  stack.hidden = false;
  haptic(tone.haptic);
  schedule();
  return dismiss;
}
export function errorText(e) {
  return e.message || t("操作失败，请稍后重试。");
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
// btn(text, fn, kind, iconName) — the icon is decorative; the text stays the
// accessible name. Pass already-translated text.
export const btn = (text, fn, kind = "secondary", iconName) =>
  el(
    "button",
    { type: "button", class: kind, onclick: (e) => act(e.currentTarget, fn) },
    iconName && icon(iconName),
    text,
  );
export const link = (label, hash, kind = "secondary", iconName) =>
  el("a", { href: "#" + hash, class: kind }, iconName && icon(iconName), label);
// iconButton(label, iconName, fn) is a square icon-only button; label is its
// accessible name and tooltip. Pass already-translated text.
export const iconButton = (label, iconName, fn, extraClass = "") =>
  el(
    "button",
    {
      type: "button",
      class: "icon-button" + (extraClass ? " " + extraClass : ""),
      "aria-label": label,
      title: label,
      onclick: (e) => act(e.currentTarget, fn),
    },
    icon(iconName),
  );
const plainObject = (v) =>
  v !== null &&
  typeof v === "object" &&
  !(v instanceof Node) &&
  !Array.isArray(v);
// head(title, sub, [options], ...actions). options.back = [label, target]
// renders a small back link above the title; target is a route ("history")
// or a ready-made href starting with "#" or "?". Actions stay business-only.
export const head = (title, sub, ...actions) => {
  const opts = plainObject(actions[0]) ? actions.shift() : {};
  let back = null;
  if (Array.isArray(opts.back) && opts.back[0]) {
    const [label, target = "home"] = opts.back;
    const href = /^[#?]/.test(target) ? target : "#" + target;
    back = el("a", { class: "page-back", href }, icon("back"), label);
  }
  return el(
    "div",
    { class: "page-head" },
    el(
      "div",
      {},
      back,
      el("h1", {}, title),
      sub && el("p", { class: "muted" }, sub),
    ),
    el("div", { class: "actions" }, actions),
  );
};
export const panel = (title, ...nodes) =>
  el("section", { class: "panel" }, title && el("h2", {}, title), nodes);
// sectionHead renders a clean panel heading with optional monochrome icon, description and actions.
export const sectionHead = (title, desc, ...actions) => {
  let lead = null;
  if (Array.isArray(title)) [title, lead] = [title[0], title[1] ? icon(title[1], "icon section-icon") : null];
  return el(
    "div",
    { class: "section-head" },
    el("div", {}, el("h2", {}, lead, title), desc && el("p", {}, desc)),
    actions.filter(Boolean).length ? el("div", { class: "actions" }, actions) : null,
  );
};
export const fold = (label, ...nodes) =>
  el("details", { class: "fold-card" }, el("summary", {}, label), nodes);
// skeleton(kind) is the placeholder shown while a page loads: "list"
// (history, rules), "report" (stats + large card), "form" (settings) or the
// default dashboard shape.
export function skeleton(kind = "") {
  const repeat = (n, make) => Array.from({ length: n }, make);
  const title = el("i", { class: "sk-title" });
  const stats = el("div", { class: "sk-row" }, repeat(4, () => el("i")));
  let body;
  if (kind === "list")
    body = [
      el("i", { class: "sk-bar" }),
      el("div", { class: "sk-list" }, repeat(6, () => el("i"))),
    ];
  else if (kind === "report")
    body = [stats, el("i", { class: "sk-card tall" }), el("i", { class: "sk-card" })];
  else if (kind === "form")
    body = [
      el("div", { class: "sk-form" }, repeat(6, () => el("i"))),
      el("i", { class: "sk-card" }),
    ];
  else body = [stats, el("i", { class: "sk-card" })];
  return el(
    "div",
    {
      class: "skeleton" + (kind ? " sk-" + kind + "-page" : ""),
      "aria-hidden": "true",
    },
    title,
    body,
  );
}
// ---- field-level validation ------------------------------------------------
let fieldErrorSeq = 0;
const describedBy = (control) =>
  (control.getAttribute("aria-describedby") || "").split(/\s+/).filter(Boolean);
// fieldError(control, message) marks control invalid and shows message right
// under it (linked through aria-describedby). An empty message clears it. The
// error clears itself once the user edits the field. Returns the control.
export function fieldError(control, message) {
  if (!control) return control;
  const old = control.fieldErrorNode;
  if (old) {
    old.remove();
    const ids = describedBy(control).filter((id) => id !== old.id);
    if (ids.length) control.setAttribute("aria-describedby", ids.join(" "));
    else control.removeAttribute("aria-describedby");
    control.fieldErrorNode = null;
  }
  if (!message) {
    control.removeAttribute("aria-invalid");
    return control;
  }
  const note = el(
    "small",
    { class: "field-error", id: "field-error-" + ++fieldErrorSeq },
    icon("alert"),
    el("span", {}, message),
  );
  control.fieldErrorNode = note;
  control.setAttribute("aria-invalid", "true");
  control.setAttribute("aria-describedby", [...describedBy(control), note.id].join(" "));
  control.after(note);
  if (!control.fieldErrorListener) {
    control.fieldErrorListener = () => fieldError(control, "");
    control.addEventListener("input", control.fieldErrorListener);
    control.addEventListener("change", control.fieldErrorListener);
  }
  return control;
}
// clearFieldErrors(root) removes every field-level error inside root.
export function clearFieldErrors(root = document) {
  for (const c of root.querySelectorAll('[aria-invalid="true"]')) fieldError(c, "");
  for (const n of root.querySelectorAll(".field-error")) n.remove();
}
const numberText = (n) => String(Number(n));
// validateNumbers(root) checks the enabled inputs in root against their
// required/min/max/step attributes, shows a field-level error on each invalid
// one and returns the first (focused and scrolled into view unless
// {focus:false}), or null when everything is valid.
export function validateNumbers(root, { focus = true } = {}) {
  let first = null;
  const controls = root.querySelectorAll(
    'input[type="number"], input[required], textarea[required], select[required]',
  );
  for (const c of controls) {
    if (c.disabled || c.type === "checkbox" || c.type === "radio" || c.type === "file")
      continue;
    const raw = String(c.value ?? "").trim();
    let message = "";
    if (!raw) {
      if (c.required) message = t("请填写此项。");
      else if (c.type === "number" && c.validity?.badInput) message = t("请输入数字。");
    } else if (c.type === "number") {
      const n = Number(raw);
      const min = c.min === "" ? NaN : Number(c.min);
      const max = c.max === "" ? NaN : Number(c.max);
      const step = c.step === "" || c.step === "any" ? NaN : Number(c.step);
      const range = Number.isFinite(min) && Number.isFinite(max);
      if (!Number.isFinite(n)) message = t("请输入数字。");
      else if (
        (Number.isFinite(min) && n < min) ||
        (Number.isFinite(max) && n > max)
      )
        message = range
          ? t("请输入 {0}–{1} 之间的数值。", numberText(min), numberText(max))
          : Number.isFinite(min)
            ? t("不能小于 {0}。", numberText(min))
            : t("不能大于 {0}。", numberText(max));
      else if (Number.isInteger(step) && step > 0 && !Number.isInteger(n))
        message = t("请输入整数。");
    }
    fieldError(c, message);
    if (message && !first) first = c;
  }
  if (first && focus) {
    first.closest("details:not([open])")?.setAttribute("open", "");
    first.focus({ preventScroll: true });
    first.scrollIntoView({ block: "center" });
  }
  return first;
}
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
// toggleSwitch renders a modern accessible switch control wrapping a native
// checkbox so it works seamlessly with FormData, keyboard Space, and dirty-guard.
export function toggleSwitch(
  name,
  label = "",
  checked = false,
  {
    value = "1",
    disabled = false,
    description = "",
    compact = false,
    onChange = null,
    ariaLabel = "",
    dirtyIgnore = false,
  } = {},
) {
  const box = el("input", {
    type: "checkbox",
    role: "switch",
    name: name || undefined,
    value,
    checked: Boolean(checked),
    disabled: Boolean(disabled),
    "aria-label": !label && ariaLabel ? ariaLabel : undefined,
    "data-dirty-ignore": dirtyIgnore ? "1" : undefined,
    onchange:
      typeof onChange === "function"
        ? (e) => onChange(e.currentTarget.checked, e)
        : undefined,
  });
  const track = el(
    "span",
    { class: "switch-track", "aria-hidden": "true" },
    el("span", { class: "switch-thumb" }),
  );
  const copy =
    label || description
      ? el(
          "span",
          { class: "switch-copy" },
          label && el("span", { class: "switch-label" }, label),
          description && el("small", { class: "switch-desc" }, description),
        )
      : null;
  const wrap = el(
    "label",
    {
      class:
        "toggle-switch" +
        (compact ? " is-compact" : "") +
        (disabled ? " is-disabled" : ""),
    },
    box,
    track,
    copy,
  );
  wrap.input = box;
  return wrap;
}
// actionMenu renders a compact dropdown menu for secondary row actions with
// click-outside and Escape dismissal.
export function actionMenu(
  items = [],
  { label = t("更多"), icon: iconName = "more", align = "end" } = {},
) {
  const validItems = items.filter(Boolean);
  const trigger = el(
    "button",
    {
      type: "button",
      class: "icon-button action-menu-trigger",
      "aria-haspopup": "menu",
      "aria-expanded": "false",
      "aria-label": label,
      title: label,
    },
    icon(iconName),
  );
  const menu = el("div", {
    class: "action-menu-pop" + (align === "start" ? " align-start" : ""),
    role: "menu",
    hidden: true,
  });
  const wrap = el("div", { class: "action-menu" }, trigger, menu);
  let open = false;
  const close = (restoreFocus = false) => {
    if (!open) return;
    open = false;
    menu.hidden = true;
    trigger.setAttribute("aria-expanded", "false");
    document.removeEventListener("pointerdown", onOutside, true);
    document.removeEventListener("keydown", onKey, true);
    if (restoreFocus && trigger.isConnected) trigger.focus();
  };
  const onOutside = (e) => {
    if (!wrap.isConnected) {
      close(false);
      return;
    }
    if (!wrap.contains(e.target)) close(false);
  };
  const onKey = (e) => {
    if (!wrap.isConnected) {
      close(false);
      return;
    }
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      close(true);
    }
  };
  for (const item of validItems) {
    if (item === "---" || item.divider) {
      menu.append(el("div", { class: "action-menu-sep", role: "separator" }));
      continue;
    }
    const row = el(
      "button",
      {
        type: "button",
        role: "menuitem",
        class: "action-menu-item" + (item.danger ? " is-danger" : ""),
        disabled: Boolean(item.disabled),
        onclick: (e) => {
          close(false);
          if (typeof item.onClick === "function")
            act(e.currentTarget, () => item.onClick(e));
        },
      },
      item.icon && icon(item.icon),
      el("span", {}, item.label),
    );
    menu.append(row);
  }
  trigger.addEventListener("click", (e) => {
    e.stopPropagation();
    if (open) {
      close(false);
      return;
    }
    for (const other of document.querySelectorAll(
      '.action-menu-trigger[aria-expanded="true"]',
    )) {
      if (other !== trigger) other.click();
    }
    open = true;
    menu.hidden = false;
    trigger.setAttribute("aria-expanded", "true");
    document.addEventListener("pointerdown", onOutside, true);
    document.addEventListener("keydown", onKey, true);
    menu.querySelector("button:not(:disabled)")?.focus();
  });
  wrap.close = close;
  return wrap;
}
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
// ---- unsaved changes ---------------------------------------------------------
// Forms built by form() carry data-dirty once the user edits them and lose it
// after a successful submit. The shell asks before navigating away from a page
// holding such a form. form(handler, { dirtyGuard: false }, ...nodes) opts out
// (search and filter forms).
export const unsavedForms = (root = document.getElementById("content")) =>
  root ? [...root.querySelectorAll("form[data-dirty]")] : [];
export function clearUnsaved(root) {
  for (const f of unsavedForms(root)) delete f.dataset.dirty;
}
// hasUnsaved reports whether root contains dirty forms (or open modals with
// unsaved edits when root covers document.body).
export function hasUnsaved(root = document.body) {
  if (unsavedForms(root).length) return true;
  if (root === document.body || root === document) {
    for (const b of document.querySelectorAll(".modal-backdrop")) {
      if (typeof b.__hasUnsaved === "function" && b.__hasUnsaved()) return true;
    }
  }
  return false;
}
// confirmLeave resolves true when there is nothing unsaved in root or the user
// chooses to discard it (the forms are then marked clean).
export async function confirmLeave(root = document.body) {
  if (!hasUnsaved(root)) return true;
  const ok = await confirmDialog({
    title: t("有未保存的修改"),
    message: t("离开后，本页已填写但尚未保存的内容将会丢失。"),
    confirmText: t("离开"),
    cancelText: t("留在此页"),
    danger: true,
  });
  if (ok) clearUnsaved(root);
  return ok;
}
export function form(handler, ...nodes) {
  const opts = plainObject(nodes[0]) ? nodes.shift() : {};
  const guard = opts.dirtyGuard !== false;
  const issue = el("p", { class: "error-text", role: "alert", hidden: true });
  const markDirty = (event) => {
    if (!guard || !event.isTrusted) return;
    if (event.target?.closest?.("[data-dirty-ignore]")) return;
    event.currentTarget.dataset.dirty = "true";
  };
  return el(
    "form",
    {
      class: "flow",
      "data-guard": guard ? null : "off",
      oninput: markDirty,
      onchange: markDirty,
      onreset: (event) => delete event.currentTarget.dataset.dirty,
      onsubmit: (event) => {
        event.preventDefault();
        const f = event.currentTarget;
        issue.hidden = true;
        act(event.submitter, async () => {
          try {
            await handler(new FormData(f), f);
            delete f.dataset.dirty;
          } catch (error) {
            if (error.name === "AbortError" || !f.isConnected) return;
            issue.textContent = errorText(error);
            issue.hidden = false;
            haptic("error");
            issue.scrollIntoView({ block: "nearest" });
          }
        });
      },
    },
    nodes,
    issue,
  );
}
export const submit = (label, kind = "primary", iconName) =>
  el("button", { class: kind, type: "submit" }, iconName && icon(iconName), label);
// empty(text, ...actions) or empty({ title, text, icon }, ...actions): the
// empty state with a tinted icon disc, optional title, text and actions.
export const empty = (text, ...actions) => {
  const o = plainObject(text) ? text : { text };
  return el(
    "div",
    { class: "empty" },
    icon(o.icon || "inbox", "icon empty-icon"),
    o.title && el("strong", { class: "empty-title" }, o.title),
    o.text && el("p", {}, o.text),
    actions.length ? el("div", { class: "actions" }, actions) : null,
  );
};
// card({ title, sub, icon, tone, badge, actions, body, foot, selected,
// interactive, compact, disabled, attrs }) builds the shared glass card.
// title/sub may be strings or nodes; body and foot take a node or an array.
// Long titles end with an ellipsis (full text in the title attribute).
export function card(opts = {}) {
  const {
    title,
    sub,
    icon: iconName,
    tone = "",
    badge: badgeNode,
    actions = [],
    body,
    foot,
    selected = false,
    interactive = false,
    compact = false,
    disabled = false,
    attrs = {},
  } = opts;
  const cls = [
    "card",
    compact && "compact",
    interactive && "is-interactive",
    selected && "is-selected",
    disabled && "is-disabled",
    attrs.class,
  ]
    .filter(Boolean)
    .join(" ");
  const acts = [actions].flat().filter(Boolean);
  const hasHead = title || sub || iconName || badgeNode || acts.length;
  const head =
    hasHead &&
    el(
      "div",
      { class: "card-head" },
      el(
        "div",
        { class: "card-heading" },
        iconName && chipIcon(iconName, tone),
        el(
          "div",
          {},
          title &&
            el(
              "strong",
              { class: "card-title", title: typeof title === "string" ? title : null },
              title,
            ),
          sub && el("span", { class: "card-sub" }, sub),
        ),
      ),
      badgeNode || null,
      acts.length ? el("div", { class: "actions" }, acts) : null,
    );
  const bodyNodes = [body].flat().filter(Boolean);
  const footNodes = [foot].flat().filter(Boolean);
  // An interactive card is operable by keyboard alone: it is a focusable
  // button (Enter/Space activate it) that reports its selection state.
  const interactiveAttrs = interactive
    ? {
        role: attrs.role || "button",
        tabindex: disabled ? "-1" : "0",
        "aria-pressed": String(Boolean(selected)),
        "aria-disabled": disabled ? "true" : null,
      }
    : {};
  const node = el(
    "section",
    { ...attrs, ...interactiveAttrs, class: cls },
    head,
    bodyNodes.length ? el("div", { class: "card-body" }, bodyNodes) : null,
    footNodes.length ? el("div", { class: "card-foot" }, footNodes) : null,
  );
  if (interactive) {
    const activate = (e) => {
      if (disabled) return;
      if (e.target !== node && e.target.closest("button, a, input, select, textarea, label")) return;
      opts.onActivate?.(e);
    };
    node.addEventListener("click", activate);
    node.addEventListener("keydown", (e) => {
      if (e.target !== node || (e.key !== "Enter" && e.key !== " ")) return;
      e.preventDefault();
      activate(e);
    });
  }
  return node;
}
const noteIcons = { ok: "ok", warn: "alert", bad: "alert", plain: "info" };
export const note = (text, tone = "") =>
  el(
    "p",
    { class: "note" + (tone ? " " + tone : "") },
    icon(noteIcons[tone] || "info"),
    el("span", {}, text),
  );
export const groupLabel = (id) =>
  state.groups.find((x) => x.id === id)?.name ||
  (id ? t("群共享空间") : t("个人空间"));
export const groupQuery = () =>
  state.group ? "?group_id=" + encodeURIComponent(state.group) : "";
export const enc = encodeURIComponent;
export function openBookmark(key, number) {
  window.history.pushState(null, "", "?" + new URLSearchParams({ [key]: number }));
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
    : d.toLocaleString(locale, {
        month: "numeric",
        day: "numeric",
        hour: "2-digit",
        minute: "2-digit",
        hour12: false,
      });
};
export function bytes(n) {
  if (n === -1) return t("不限");
  if (!Number.isFinite(n)) return t("未知");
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
  reconciling: "核对中",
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
  waiting: "等待中",
};
export const statusName = (s) => t(states[s] || s || "未知");
export const tone = (s) =>
  ["completed", "online", "success"].includes(s)
    ? "ok"
    : ["failed", "offline", "timeout"].includes(s)
      ? "bad"
      : [
            "pending",
            "running",
            "partial",
            "restricted",
            "canceling",
            "cancelling",
            "reconciling",
            "degraded",
          ].includes(s)
        ? "warn"
        : s === "waiting"
          ? "pending"
          : "";
export const toneColor = (s) => tone(s);
// tag(text, tone, opts) is a labelled badge for non-status facts (hidden,
// version, "selected 1 / 3"). tone: ok | warn | bad | info | pending | "".
// opts.dot = false drops the leading dot; opts.shrink lets it give way in a
// crowded row; opts.title sets the tooltip (defaults to the text).
export const tag = (text, toneName = "", opts = {}) =>
  el(
    "span",
    {
      class: [
        "badge",
        toneName,
        opts.dot === false && "plain",
        opts.shrink && "shrink",
        opts.class,
      ]
        .filter(Boolean)
        .join(" "),
      title: opts.title ?? (typeof text === "string" ? text : null),
    },
    el("span", { class: "badge-text" }, text),
  );
export const badge = (s) =>
  el(
    "span",
    {
      class:
        "badge " +
        tone(s) +
        (["pending", "running", "canceling", "cancelling", "reconciling"].includes(s)
          ? " live"
          : ""),
    },
    el("span", { class: "badge-text" }, statusName(s)),
  );
export const stateIcon = (s) =>
  ({
    completed: "ok",
    failed: "x",
    partial: "alert",
    canceled: "stop",
  })[s] || "clock";
export const terminal = (s) =>
  ["completed", "failed", "partial", "canceled"].includes(s);
// table(cols, rows, {nowrap, truncate, empty, cls}) — nowrap lists column
// indexes that hold short values (names, states) so long free-text columns
// take the remaining width; truncate lists columns cut to one line with an
// ellipsis (full text in the tooltip). With no rows and an empty text the
// shared empty state is shown instead. Phones render rows as cards.
export function table(cols, rows, { nowrap = [], truncate = [], empty: emptyText, cls = "" } = {}) {
  if (!rows.length && emptyText) return empty(emptyText);
  const cellClass = (i) =>
    [nowrap.includes(i) && "nowrap", truncate.includes(i) && "cell-truncate"]
      .filter(Boolean)
      .join(" ") || null;
  return el(
    "div",
    { class: "table-wrap cards" + (cls ? " " + cls : "") },
    el(
      "table",
      {},
      el(
        "thead",
        {},
        el(
          "tr",
          {},
          cols.map((c, i) => el("th", { scope: "col", class: cellClass(i) }, c)),
        ),
      ),
      el(
        "tbody",
        {},
        rows.map((r) =>
          el(
            "tr",
            {},
            r.map((v, i) =>
              el(
                "td",
                {
                  "data-label": cols[i],
                  class: cellClass(i),
                  title: truncate.includes(i) && typeof v === "string" ? v : null,
                },
                v,
              ),
            ),
          ),
        ),
      ),
    ),
  );
}
// stat(label, value, caption, {icon, tone, progress})
export const stat = (label, value, caption, opts = {}) => {
  const bar =
    Number.isFinite(opts.progress) &&
    el(
      "div",
      { class: "stat-progress", "aria-hidden": "true" },
      (() => {
        const fill = el("i");
        fill.style.width = Math.max(0, Math.min(100, opts.progress)) + "%";
        return fill;
      })(),
    );
  return el(
    "div",
    {
      class: "stat" + (opts.tone ? " " + opts.tone : ""),
    },
    el(
      "div",
      { class: "stat-label" },
      el("span", {}, label),
      opts.icon && icon(opts.icon, "icon stat-icon"),
    ),
    el("strong", {}, value),
    bar,
    caption && el("small", {}, caption),
  );
};
export function listRow(main, sub, ...end) {
  let lead = null;
  if (main && typeof main === "object" && !(main instanceof Node)) {
    lead = main.icon && chipIcon(main.icon, main.tone || "");
    main = main.text;
  }
  return el(
    "div",
    { class: "list-row" },
    el(
      "div",
      {},
      lead,
      el("div", { class: "row-text" }, el("span", {}, main), sub && el("small", {}, sub)),
    ),
    el("div", { class: "actions" }, end),
  );
}
// meter renders a used/reserved/limit bar; limit -1 means unlimited.
export function meter(label, used, reserved, limit, format) {
  const unlimited = limit === -1 || !Number.isFinite(limit);
  const pct = (v) =>
    unlimited || !limit ? 0 : Math.min(100, Math.max(0, (100 * v) / limit));
  const u = pct(used || 0),
    r = Math.min(100 - u, pct(reserved || 0));
  const level = unlimited ? "" : u + r >= 95 ? " bad" : u + r >= 80 ? " warn" : "";
  const usedBar = el("i");
  usedBar.style.width = u + "%";
  const reservedBar = el("i", { class: "reserved" });
  reservedBar.style.left = u + "%";
  reservedBar.style.width = r + "%";
  return el(
    "div",
    { class: "meter" + level },
    el(
      "div",
      { class: "meter-head" },
      el("span", {}, label),
      el(
        "span",
        {},
        el("strong", {}, format(used || 0)),
        el("small", {}, " / " + (unlimited ? t("不限") : format(limit))),
      ),
    ),
    el(
      "div",
      {
        class: "meter-track",
        role: "img",
        "aria-label": unlimited
          ? label + " · " + t("不限")
          : label + " · " + Math.round(u) + "%",
      },
      usedBar,
      r > 0 && reservedBar,
    ),
  );
}
const quotaResources = {
  tasks: "任务数",
  download: "下载流量",
  upload: "上传流量",
};
// quotaMessage explains a quota_exceeded refusal from its details: the space's
// overall quota, a backend's instance-wide total, or the space's share of one
// backend.
export function quotaMessage(d) {
  if (!d || typeof d !== "object" || !d.limit_kind) return "";
  const res = t(quotaResources[d.resource] || "下载流量");
  const remaining = Number(d.remaining) || 0;
  const left = d.resource === "tasks" ? String(remaining) : bytes(remaining);
  const name = d.backend_name || d.backend_id || "";
  if (d.limit_kind === "backend")
    return t(
      "后端「{0}」的{1}总额度不足（剩余 {2}），请改选其他后端或等待下月额度重置。",
      name,
      res,
      left,
    );
  if (d.limit_kind === "scope_backend")
    return t(
      "当前空间在后端「{0}」上的{1}额度不足（剩余 {2}）。可减少节点、改选其他后端或切换资源空间。",
      name,
      res,
      left,
    );
  return t(
    "当前空间的{0}额度不足（剩余 {1}）。可减少节点、改做轻量检查，或切换资源空间。",
    res,
    left,
  );
}
// friendlyMessage maps a server error to user-facing text. data is the full
// error body; quota_exceeded uses its details to name the refusing limit.
export function friendlyMessage(raw, data) {
  if (data?.code === "quota_exceeded") {
    const q = quotaMessage(data.details);
    if (q) return q;
  }
  if (data?.details && typeof data.details === "object" && data.details.max_concurrency > 0) {
    const d = data.details;
    const where = d.backend_name || d.backend_id || t("当前策略");
    return t(
      "并发数 {0} 超过「{1}」允许上限（最大 {2}）。",
      d.requested,
      where,
      d.max_concurrency,
    );
  }
  if (data?.details && typeof data.details === "object" && data.details.max_seconds > 0) {
    const d = data.details;
    const dirLabel = d.direction === "upload" ? t("上传") : t("下载");
    const where = d.backend_name || d.backend_id || t("当前策略");
    return t(
      "{0}时长 {1} 秒超过后端「{2}」的上限（最大 {3} 秒）。",
      dirLabel,
      d.requested_seconds ?? d.requested,
      where,
      d.max_seconds,
    );
  }
  const message = String(raw || "").trim();
  if (!message) return "";
  let m;
  if ((m = message.match(/unsupported share link protocol:\s*([a-z0-9+.-]+)/i))) {
    return t(
      "暂不支持 {0}:// 分享链接。请改用订阅链接、支持的分享链接（vmess/vless/trojan/ss/hy2/tuic/anytls/http）或 Clash/Mihomo YAML 配置。",
      m[1].toLowerCase(),
    );
  }
  if (message === "insufficient remaining quota for this scope")
    return t("当前空间的剩余额度不足。可减少节点、改做轻量检查，或切换资源空间。");
  if (message === "payload limit is too large")
    return t("单节点流量上限过大，请调小后重试。");
  if (message === "input required")
    return t("请添加订阅、分享链接或节点配置。");
  if (message === "draft has changed; open the current preview")
    return t("内容已变更，请重新预览并确认。");
  if (message === "no nodes matched the configured filter")
    return t("当前筛选条件未命中任何节点，请放宽关键词、正则或协议筛选。");
  if (
    message === "no online backend available in this scope" ||
    message === "all selected backends are offline"
  )
    return t("所选执行后端当前全部离线，请切换在线后端或稍后重试。");
  if (message === "selected test item is not available")
    return t("所选检测项中有当前后端不支持的项目，请剔除不支持项或切换后端。");
  if (message === "no test items selected")
    return t("请至少选择一个检测项目。");
  if (message === "backend capabilities do not support this budget")
    return t("所选后端暂不支持当前限额测速，请改选其他后端或切换为轻量检查。");
  if (/^invalid filter:/i.test(message))
    return t("节点筛选正则语法有误：{0}", message.replace(/^invalid filter:\s*/i, ""));
  if (/^no (?:valid|usable) nodes\b/i.test(message) || message === "empty_node_set")
    return t("未解析到有效节点，请检查链接格式或改发订阅链接 / YAML 配置。");
  if (
    message === "content_unparsable" ||
    /content is not a recognizable proxy input/i.test(message)
  )
    return t("无法解析输入内容，请改发订阅链接、支持的分享链接或 Clash/Mihomo YAML 配置。");
  if (message === "protocol_unsupported")
    return t(
      "包含暂不支持的分享链接协议。请改用订阅链接、支持的分享链接（vmess/vless/trojan/ss/hy2/tuic/anytls/http）或 Clash/Mihomo YAML 配置。",
    );
  if (/custom probe .* already exists/i.test(message))
    return t("该自定义探测规则 ID 已存在，请更换唯一标识。");
  if (/requires a sample node/i.test(message))
    return t("通过远端或反向后端试测时，请提供一个示例节点链接或 YAML。");
  if (/does not support custom HTTP probe testing/i.test(message))
    return t("MiaoSpeed 兼容后端不支持自定义 HTTP 探测试测，请改选本机、反向或远端后端。");
  if (message === "account already bound to Telegram")
    return t("当前账号已绑定 Telegram，请先解绑后再更换。");
  if (message === "telegram identity already bound to another account")
    return t("该 Telegram ID 已被其他账号绑定，无法重复绑定。");
  if (message === "account roles conflict")
    return t("账号角色与该 Telegram 身份冲突，无法绑定。");
  if (message === "binding challenge expired or belongs to another user")
    return t("绑定码已过期或不属于当前账号，请重新生成绑定码。");
  if (message === "binding requires both confirmations")
    return t("请先在 Telegram 机器人中发送绑定码完成确认。");
  if (message === "invalid Telegram user")
    return t("请输入有效的数字 Telegram ID。");
  if (message === "no removable binding")
    return t("当前没有可解绑的 Telegram 绑定。");
  if (message === "no failed nodes to retest")
    return t("本次任务没有可复测的失败节点。");
  if (message === "task snapshot is not retained and cannot be retested")
    return t("该任务节点快照未留存（零存留或已清理），无法复测。");
  if (message === "task node snapshots are not available for retest")
    return t("该任务缺少可复测的节点快照，请发起新测试。");
  if (message === "only the initiator can reuse this private input")
    return t("只有原任务发起人才能复测此任务。");
  if (message === "built-in scripts cannot be deleted; disable it instead")
    return t("内置脚本无法删除，如需停用请关闭启用开关。");
  if (/retention days must be/i.test(message))
    return t("留存天数需为 -1（永久）、0（零存留）或 1–3650 之间的整数。");
  if (message === "current password is incorrect")
    return t("当前密码不正确，请核对后重试。");
  if (message === "cannot demote the last instance administrator")
    return t("至少需要保留一位实例管理员。");
  if (message === "active task cannot be deleted; cancel it first")
    return t("进行中的任务无法直接删除，请先取消任务。");
  if (message === "instance is already initialized")
    return t("实例已完成初始化，请直接登录。");
  if (message === "login name already in use")
    return t("该登录名已被使用，请更换。");
  if (/password must be between/i.test(message))
    return t("密码长度需至少 8 位。");
  if (/invalid Sub-Store URL/i.test(message))
    return t("Sub-Store 地址格式无效，需以 http:// 或 https:// 开头。");
  if (/compat listen address is required/i.test(message))
    return t("启用兼容入口时请填写监听地址（如 0.0.0.0:9443）。");
  if (/compat token is required/i.test(message))
    return t("启用兼容入口时请设置共享 Token。");
  if (
    /^(?:probe\[\d+\][^:]*:|id:|name:|url:|method:|headers:|timeout_seconds:|single_timeout_seconds:|script_timeout_seconds:|concurrency:|(?:restricted|full|partial)(?:\.[a-z_]+|_url_regex)?:|partial_label:|region_regex:|region_source:|match:|scale:|theme:|sort_by:|page_size:|title:|brand:|footer:|invalid (?:report defaults|report preferences|report query):)/i.test(
      message,
    )
  )
    return message;
  return "";
}
const GiB = 1073741824,
  MiB = 1048576;
let limitFieldSeq = 0;
// quotaUnit picks the largest unit that shows every given byte limit exactly,
// so a prefilled form saves back the same values.
function quotaUnit(...values) {
  const set = values.filter((b) => Number.isFinite(b) && b > 0);
  for (const u of [GiB, MiB]) if (set.every((b) => b % u === 0)) return u;
  return 1;
}
function formatConvertedQuota(value, targetUnit) {
  if (!Number.isFinite(value) || value < 0) return "";
  if (value === 0) return "0";
  if (targetUnit === 1) return String(Math.round(value));
  return String(Number(value.toPrecision(10)));
}
// limitsFromForm reads the fields rendered by limitsFields. Unlimited toggles
// (and legacy -1 values) map to -1; any other negative value is rejected.
export const limitsFromForm = (d, prefix = "") => {
  const unit = Number(d.get(prefix + "quota_unit") || 1);
  const parseTasks = () => {
    if (d.get(prefix + "tasks_unlimited") === "1") return -1;
    const raw = String(d.get(prefix + "tasks") ?? "").trim();
    if (!raw) throw new Error(t("请填写月任务数或勾选「不限」。"));
    const n = Number(raw);
    if (n === -1) return -1;
    if (!Number.isFinite(n) || !Number.isInteger(n) || n < 0)
      throw new Error(t("月任务数需为不小于 0 的整数，或勾选「不限」。"));
    return n;
  };
  const scale = (fieldName, unlimitedName) => {
    if (d.get(prefix + unlimitedName) === "1") return -1;
    const raw = String(d.get(prefix + fieldName) ?? "").trim();
    if (!raw) throw new Error(t("请填写流量额度或勾选「不限」。"));
    const n = Number(raw);
    if (n === -1) return -1;
    if (!Number.isFinite(n) || n < 0)
      throw new Error(t("流量额度不能小于 0，如需不限请勾选「不限」。"));
    if (n === 0) return 0;
    return Math.round(n * unit);
  };
  return {
    tasks: parseTasks(),
    download_bytes: scale("download_val", "download_unlimited"),
    upload_bytes: scale("upload_val", "upload_unlimited"),
  };
};
// limitsFields renders monthly quota inputs prefilled with v (GroupLimits) with
// explicit "Unlimited" toggles and automatic unit conversion on unit change.
export const limitsFields = (
  v = { tasks: -1, download_bytes: -1, upload_bytes: -1 },
  { prefix = "" } = {},
) => {
  v = v || {};
  const unitVal = quotaUnit(v.download_bytes, v.upload_bytes);
  let prevUnit = unitVal;
  const toUnit = (b) => {
    if (b === undefined || b === null || b < 0) return "";
    if (b === 0) return "0";
    return formatConvertedQuota(b / unitVal, unitVal);
  };
  const buildLimitField = ({
    label,
    name,
    unlimitedName,
    initialValue,
    isUnlimited,
    step,
    hint,
  }) => {
    const id = "limit-input-" + ++limitFieldSeq;
    const ctrl = input(prefix + name, "number", isUnlimited ? "" : initialValue, {
      id,
      min: 0,
      max: step === 1 ? Number.MAX_SAFE_INTEGER : undefined,
      step,
      required: !isUnlimited,
      disabled: isUnlimited,
      placeholder: isUnlimited ? t("不限") : "0",
    });
    const toggle = el("input", {
      type: "checkbox",
      name: prefix + unlimitedName,
      value: "1",
      checked: isUnlimited,
    });
    toggle.addEventListener("change", () => {
      if (toggle.checked) {
        if (ctrl.value !== "") ctrl.dataset.prevValue = ctrl.value;
        ctrl.value = "";
        ctrl.disabled = true;
        ctrl.required = false;
        ctrl.placeholder = t("不限");
        fieldError(ctrl, "");
      } else {
        ctrl.disabled = false;
        ctrl.required = true;
        ctrl.placeholder = "0";
        if (ctrl.dataset.prevValue !== undefined) ctrl.value = ctrl.dataset.prevValue;
        ctrl.focus();
      }
    });
    return {
      ctrl,
      node: el(
        "div",
        { class: "limit-field" },
        el(
          "div",
          { class: "limit-field-head" },
          el("label", { for: id }, label),
          el("label", { class: "check limit-unlimited" }, toggle, el("span", {}, t("不限"))),
        ),
        ctrl,
        hint && el("small", { class: "hint" }, hint),
      ),
    };
  };
  const tasksUnlimited = v.tasks === undefined || v.tasks === null || v.tasks < 0;
  const dlUnlimited =
    v.download_bytes === undefined || v.download_bytes === null || v.download_bytes < 0;
  const ulUnlimited =
    v.upload_bytes === undefined || v.upload_bytes === null || v.upload_bytes < 0;
  const tasksField = buildLimitField({
    label: t("月任务数"),
    name: "tasks",
    unlimitedName: "tasks_unlimited",
    initialValue: tasksUnlimited ? "" : String(v.tasks),
    isUnlimited: tasksUnlimited,
    step: 1,
    hint: t("0 表示无额度"),
  });
  const dlField = buildLimitField({
    label: t("月下载额度"),
    name: "download_val",
    unlimitedName: "download_unlimited",
    initialValue: toUnit(v.download_bytes),
    isUnlimited: dlUnlimited,
    step: "any",
  });
  const ulField = buildLimitField({
    label: t("月上传额度"),
    name: "upload_val",
    unlimitedName: "upload_unlimited",
    initialValue: toUnit(v.upload_bytes),
    isUnlimited: ulUnlimited,
    step: "any",
  });
  const unitSelect = select(
    prefix + "quota_unit",
    [
      [String(GiB), "GiB"],
      [String(MiB), "MiB"],
      ["1", t("字节 (B)")],
    ],
    String(unitVal),
  );
  unitSelect.addEventListener("change", () => {
    const nextUnit = Number(unitSelect.value || 1);
    if (!Number.isFinite(nextUnit) || nextUnit <= 0 || nextUnit === prevUnit) return;
    const convertStr = (raw) => {
      const s = String(raw ?? "").trim();
      if (!s) return s;
      const n = Number(s);
      if (!Number.isFinite(n) || n < 0) return s;
      return formatConvertedQuota((n * prevUnit) / nextUnit, nextUnit);
    };
    for (const ctrl of [dlField.ctrl, ulField.ctrl]) {
      if (!ctrl.disabled && ctrl.value !== "") ctrl.value = convertStr(ctrl.value);
      if (ctrl.dataset.prevValue !== undefined && ctrl.dataset.prevValue !== "") {
        ctrl.dataset.prevValue = convertStr(ctrl.dataset.prevValue);
      }
    }
    prevUnit = nextUnit;
  });
  return el(
    "div",
    { class: "field-grid" },
    tasksField.node,
    dlField.node,
    ulField.node,
    field(t("流量单位"), unitSelect),
  );
};
export function retentionLabel(days) {
  if (days === 0) return t("零存留");
  if (days === -1) return t("永久保留");
  if (Number.isFinite(days) && days > 0) return t("保留 {0} 天", days);
  return t("保留 {0} 天", 7);
}
// The element that last received focus or a click: a button that act() has
// already disabled no longer reports as document.activeElement, yet focus
// should still return to it when a dialog it opened closes.
let lastTrigger = null;
for (const type of ["focusin", "pointerdown"])
  document.addEventListener(
    type,
    (e) => {
      const n = e.target?.closest?.("button, a[href], input, select, textarea, summary, [tabindex]");
      if (n && !n.closest(".modal-backdrop")) lastTrigger = n;
    },
    true,
  );
const focusables = (root) =>
  [
    ...root.querySelectorAll(
      'button, a[href], input, select, textarea, summary, [tabindex]:not([tabindex="-1"])',
    ),
  ].filter((n) => !n.disabled && n.getClientRects().length);
let modalSeq = 0;
function syncModalOverlayState() {
  const open = Boolean(document.querySelector(".modal-backdrop"));
  document.documentElement.classList.toggle("modal-open", open);
  window.dispatchEvent(new Event("tide-overlay-change"));
}
function isTopModal(backdrop) {
  const all = document.querySelectorAll(".modal-backdrop");
  return all.length > 0 && all[all.length - 1] === backdrop;
}
function trapTab(e, dialog) {
  const items = focusables(dialog);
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
}
function restoreModalFocus(prevFocus) {
  if (!prevFocus?.isConnected || typeof prevFocus.focus !== "function") return;
  prevFocus.focus();
  if (document.activeElement !== prevFocus)
    setTimeout(() => {
      if (
        prevFocus.isConnected &&
        !document.querySelector(".modal-backdrop") &&
        [document.body, document.documentElement, null].includes(document.activeElement)
      )
        prevFocus.focus();
    }, 0);
}
export function confirmDialog({
  title,
  message,
  confirmText,
  cancelText,
  danger = false,
} = {}) {
  return new Promise((resolve) => {
    const active = document.activeElement;
    const prevFocus =
      active && active !== document.body && active !== document.documentElement
        ? active
        : lastTrigger;
    const titleId = "modal-title-" + ++modalSeq;
    // Everything behind the dialog becomes inert: no focus, clicks or reading.
    const inerted = [];
    let settled = false;
    const finish = (ok, restore = true) => {
      if (settled) return;
      settled = true;
      document.removeEventListener("keydown", onKey, true);
      for (const n of inerted) n.inert = false;
      backdrop.remove();
      syncModalOverlayState();
      if (restore) restoreModalFocus(prevFocus);
      resolve(ok);
    };
    const onKey = (e) => {
      if (!isTopModal(backdrop)) return;
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        finish(false);
      } else if (e.key === "Tab") {
        trapTab(e, dialog);
      }
    };
    const cancelBtn = el(
      "button",
      { type: "button", class: "secondary", onclick: () => finish(false) },
      cancelText || t("取消"),
    );
    const okBtn = el(
      "button",
      {
        type: "button",
        class: danger ? "danger" : "primary",
        onclick: () => finish(true),
      },
      confirmText || t("确认"),
    );
    const dialog = el(
      "div",
      {
        class: "modal-dialog",
        role: "alertdialog",
        "aria-modal": "true",
        "aria-labelledby": titleId,
        onclick: (e) => e.stopPropagation(),
      },
      el(
        "div",
        { class: "modal-head" },
        chipIcon(danger ? "alert" : "info", danger ? "bad" : "info"),
        el("h2", { id: titleId }, title || t("确认操作")),
      ),
      message && el("p", { class: "modal-body" }, message),
      el("div", { class: "modal-actions" }, cancelBtn, okBtn),
    );
    const backdrop = el(
      "div",
      { class: "modal-backdrop", onclick: () => finish(false) },
      dialog,
    );
    backdrop.__closeModal = () => finish(false);
    backdrop.__forceClose = () => finish(false, false);
    for (const n of document.body.children) {
      if (n.inert || n.tagName === "SCRIPT" || n.id === "notice") continue;
      n.inert = true;
      inerted.push(n);
    }
    document.body.append(backdrop);
    syncModalOverlayState();
    document.addEventListener("keydown", onKey, true);
    (danger ? cancelBtn : okBtn).focus();
  });
}
// openModal renders an accessible modal dialog (role="dialog", inert
// background, focus trap, Esc close, unsaved-change confirmation) with a fixed
// header (optional headerExtra), independent vertical-scroll body, and
// independent fixed footer outside the scroll container.
export function openModal({
  title = "",
  subtitle = "",
  icon: iconName = "",
  size = "lg",
  headerExtra = null,
  body = null,
  footer = null,
  bodyClass = "",
  dialogClass = "",
  guardDirty = true,
  isDirty = null,
  onClose = null,
  closeOnBackdrop = true,
  initialFocus = null,
} = {}) {
  const active = document.activeElement;
  const prevFocus =
    active && active !== document.body && active !== document.documentElement
      ? active
      : lastTrigger;
  const seq = ++modalSeq;
  const titleId = "modal-title-" + seq;
  const descId = "modal-desc-" + seq;
  const formId = "modal-form-" + seq;
  const inerted = [];
  let closed = false;
  let closing = false;

  const titleEl = el("h2", { id: titleId }, title);
  const subtitleEl = el(
    "p",
    { id: descId, class: "muted", hidden: !subtitle },
    subtitle,
  );
  const headerExtraEl = el("div", {
    class: "modal-edit-head-extra",
    hidden: true,
  });
  const closeBtn = el(
    "button",
    {
      type: "button",
      class: "icon-button modal-close",
      "aria-label": t("关闭窗口"),
      onclick: () => requestClose("close"),
    },
    icon("close"),
  );
  const headEl = el(
    "div",
    { class: "modal-edit-head" },
    el(
      "div",
      { class: "modal-edit-title" },
      iconName && chipIcon(iconName),
      el("div", {}, titleEl, subtitleEl),
    ),
    el("div", { class: "modal-edit-head-right" }, headerExtraEl, closeBtn),
  );
  const bodyEl = el("div", {
    class: "modal-edit-body" + (bodyClass ? " " + bodyClass : ""),
  });
  const footerEl = el("div", { class: "modal-edit-footer", hidden: true });
  const sizeClass = ["sm", "md", "lg", "xl"].includes(size)
    ? " modal-size-" + size
    : " modal-size-lg";
  const dialog = el(
    "div",
    {
      class:
        "modal-dialog modal-edit" +
        sizeClass +
        (dialogClass ? " " + dialogClass : ""),
      role: "dialog",
      "aria-modal": "true",
      "aria-labelledby": titleId,
      "aria-describedby": subtitle ? descId : null,
      tabindex: "-1",
      onclick: (e) => e.stopPropagation(),
    },
    headEl,
    bodyEl,
    footerEl,
  );
  const backdrop = el(
    "div",
    {
      class: "modal-backdrop",
      onclick: () => {
        if (closeOnBackdrop) requestClose("backdrop");
      },
    },
    dialog,
  );

  const finishClose = (reason = "close", restore = true) => {
    if (closed) return;
    closed = true;
    document.removeEventListener("keydown", onKey, true);
    clearUnsaved(dialog);
    for (const n of inerted) n.inert = false;
    backdrop.remove();
    syncModalOverlayState();
    if (restore) restoreModalFocus(prevFocus);
    onClose?.(reason);
  };

  const hasUnsaved = () =>
    guardDirty !== false &&
    (unsavedForms(dialog).length > 0 || Boolean(typeof isDirty === "function" && isDirty()));

  async function requestClose(reason = "close") {
    if (closed || closing) return false;
    if (hasUnsaved()) {
      closing = true;
      let discard = false;
      try {
        discard = await confirmDialog({
          title: t("有未保存的修改"),
          message: t("关闭后，当前弹窗内尚未保存的内容将会丢失。"),
          confirmText: t("放弃修改"),
          cancelText: t("继续编辑"),
          danger: true,
        });
      } finally {
        closing = false;
      }
      if (!discard || closed) return false;
    }
    finishClose(reason);
    return true;
  }

  function close(force = false) {
    if (force) {
      finishClose("programmatic");
      return Promise.resolve(true);
    }
    return requestClose("programmatic");
  }

  const onKey = (e) => {
    if (!isTopModal(backdrop)) return;
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      requestClose("escape");
    } else if (e.key === "Tab") {
      trapTab(e, dialog);
    }
  };

  const renderSlot = (slot) => (typeof slot === "function" ? slot(handle) : slot);
  const mountSlot = (container, slot, hideWhenEmpty = false) => {
    const rendered = renderSlot(slot);
    const list = (
      Array.isArray(rendered) ? rendered.flat(Infinity) : [rendered]
    ).filter((item) => item !== null && item !== undefined && item !== false);
    container.replaceChildren(...list);
    if (hideWhenEmpty) container.hidden = list.length === 0;
  };

  const handle = {
    backdrop,
    dialog,
    headEl,
    headerExtraEl,
    bodyEl,
    footerEl,
    formId,
    close,
    requestClose,
    setTitle(nextTitle) {
      titleEl.textContent = String(nextTitle || "");
    },
    setSubtitle(nextSubtitle) {
      const text = String(nextSubtitle || "");
      subtitleEl.textContent = text;
      subtitleEl.hidden = !text;
      if (text) dialog.setAttribute("aria-describedby", descId);
      else dialog.removeAttribute("aria-describedby");
    },
    setHeaderExtra(slot) {
      mountSlot(headerExtraEl, slot, true);
    },
    setBody(slot) {
      mountSlot(bodyEl, slot, false);
    },
    setFooter(slot) {
      mountSlot(footerEl, slot, true);
    },
    isClosed: () => closed,
  };

  if (headerExtra !== null && headerExtra !== undefined)
    mountSlot(headerExtraEl, headerExtra, true);
  if (body !== null && body !== undefined) mountSlot(bodyEl, body, false);
  if (footer !== null && footer !== undefined) mountSlot(footerEl, footer, true);

  backdrop.__closeModal = () => requestClose("back");
  backdrop.__forceClose = () => finishClose("navigate", false);
  backdrop.__hasUnsaved = hasUnsaved;
  for (const n of document.body.children) {
    if (n.inert || n.tagName === "SCRIPT" || n.id === "notice") continue;
    n.inert = true;
    inerted.push(n);
  }
  document.body.append(backdrop);
  syncModalOverlayState();
  document.addEventListener("keydown", onKey, true);

  const visibleFocusables = focusables(bodyEl);
  let focusTarget = null;
  if (typeof initialFocus === "string") {
    const cand = dialog.querySelector(initialFocus);
    if (cand && focusables(dialog).includes(cand)) focusTarget = cand;
  } else if (
    initialFocus instanceof Element &&
    !initialFocus.disabled &&
    initialFocus.getClientRects().length
  ) {
    focusTarget = initialFocus;
  }
  if (!focusTarget) {
    focusTarget =
      visibleFocusables.find(
        (n) =>
          ["INPUT", "SELECT", "TEXTAREA"].includes(n.tagName) && n.type !== "hidden",
      ) ||
      visibleFocusables[0] ||
      focusables(footerEl)[0] ||
      dialog;
  }
  focusTarget.focus({ preventScroll: true });
  return handle;
}
export async function api(path, { method = "GET", body, signal } = {}) {
  const headers = { Accept: "application/json", "Accept-Language": locale };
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
    throw Error(t("暂时无法连接工作台，请检查网络后重试。"));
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
    const friendly = friendlyMessage(message, data);
    let detail = friendly || (msgs[r.status] && t(msgs[r.status]));
    if (!friendly && useful && r.status < 500 && has(message))
      detail = t(message);
    else if (!detail)
      detail =
        r.status >= 500
          ? t("工作台暂时没有响应，请稍后重试。")
          : t("未能完成操作，请检查填写的内容后重试。");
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
export const del = (p) => api(p, { method: "DELETE" });
