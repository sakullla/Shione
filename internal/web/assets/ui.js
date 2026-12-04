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
  arrowUp: "M12 19V5 M6 11l6-6 6 6",
  arrowDown: "M12 5v14 M6 13l6 6 6-6",
  chevronDown: "M6 9l6 6 6-6",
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
export function show(message, bad = false) {
  const n = $("#notice");
  const close = el(
    "button",
    { type: "button", class: "toast-close", "aria-label": t("关闭提示") },
    icon("close"),
  );
  close.addEventListener("click", () => (n.hidden = true));
  n.replaceChildren(
    icon(bad ? "alert" : "ok"),
    el("span", { class: "toast-text" }, message),
    close,
  );
  n.setAttribute("role", bad ? "alert" : "status");
  n.className = bad ? "error" : "";
  n.hidden = false;
  n.style.animation = "none";
  void n.offsetWidth;
  n.style.animation = "";
  haptic(bad ? "error" : "success");
  clearTimeout(n.hideTimer);
  const hide = () => {
    n.hideTimer = setTimeout(() => (n.hidden = true), bad ? 10000 : 4500);
  };
  n.onmouseenter = () => clearTimeout(n.hideTimer);
  n.onmouseleave = hide;
  hide();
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
// confirmLeave resolves true when there is nothing unsaved in root or the user
// chooses to discard it (the forms are then marked clean).
export async function confirmLeave(root) {
  if (!unsavedForms(root).length) return true;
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
export const empty = (text, ...actions) =>
  el(
    "div",
    { class: "empty" },
    icon("inbox", "icon empty-icon"),
    el("p", {}, text),
    actions.length ? el("div", { class: "actions" }, actions) : null,
  );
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
        : "";
export const toneColor = (s) => tone(s);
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
    statusName(s),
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
// table(cols, rows, {nowrap}) — nowrap lists column indexes that hold short
// values (names, states) so long free-text columns take the remaining width.
export function table(cols, rows, { nowrap = [] } = {}) {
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
          cols.map((c, i) =>
            el("th", { scope: "col", class: nowrap.includes(i) ? "nowrap" : null }, c),
          ),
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
                  class: nowrap.includes(i) ? "nowrap" : null,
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
// quotaUnit picks the largest unit that shows every given byte limit exactly,
// so a prefilled form saves back the same values.
function quotaUnit(...values) {
  const set = values.filter((b) => Number.isFinite(b) && b > 0);
  for (const u of [GiB, MiB]) if (set.every((b) => b % u === 0)) return u;
  return 1;
}
// limitsFromForm reads the fields rendered by limitsFields. Only exactly -1
// means unlimited; any other negative traffic value is rejected instead of
// being silently saved as unlimited.
export const limitsFromForm = (d) => {
  const unit = Number(d.get("quota_unit") || 1);
  const scale = (raw) => {
    const n = Number(raw);
    if (n === -1) return -1;
    if (!Number.isFinite(n) || n < 0)
      throw new Error(t("流量额度只能填 -1（不限）或不小于 0 的数值。"));
    if (n === 0) return 0;
    return Math.round(n * unit);
  };
  return {
    tasks: Number(d.get("tasks")),
    download_bytes: scale(d.get("download_val")),
    upload_bytes: scale(d.get("upload_val")),
  };
};
// limitsFields renders monthly quota inputs prefilled with v (GroupLimits).
export const limitsFields = (
  v = { tasks: -1, download_bytes: -1, upload_bytes: -1 },
) => {
  v = v || {};
  const unitVal = quotaUnit(v.download_bytes, v.upload_bytes);
  const toUnit = (b) => {
    if (b === undefined || b === null || b < 0) return -1;
    if (b === 0) return 0;
    return b / unitVal;
  };
  const unitSelect = select(
    "quota_unit",
    [
      [String(GiB), "GiB"],
      [String(MiB), "MiB"],
      ["1", t("字节 (B)")],
    ],
    String(unitVal),
  );
  return el(
    "div",
    { class: "field-grid" },
    field(
      t("月任务数"),
      input("tasks", "number", v.tasks ?? -1, {
        min: -1,
        max: Number.MAX_SAFE_INTEGER,
        step: 1,
        required: true,
      }),
      t("-1 不限，0 无额度"),
    ),
    field(
      t("月下载额度"),
      input("download_val", "number", toUnit(v.download_bytes), {
        min: -1,
        step: "any",
        required: true,
      }),
      t("-1 不限"),
    ),
    field(
      t("月上传额度"),
      input("upload_val", "number", toUnit(v.upload_bytes), {
        min: -1,
        step: "any",
        required: true,
      }),
      t("-1 不限"),
    ),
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
    // Everything behind the dialog becomes inert: no focus, clicks or reading.
    const inerted = [];
    let settled = false;
    const restoreFocus = () => {
      if (!prevFocus?.isConnected || typeof prevFocus.focus !== "function") return;
      prevFocus.focus();
      // act() re-enables the triggering button right after the dialog
      // resolves; retry once it can take focus again.
      if (document.activeElement !== prevFocus)
        setTimeout(() => {
          if (
            prevFocus.isConnected &&
            !document.querySelector(".modal-backdrop") &&
            [document.body, document.documentElement, null].includes(document.activeElement)
          )
            prevFocus.focus();
        }, 0);
    };
    const finish = (ok) => {
      if (settled) return;
      settled = true;
      document.removeEventListener("keydown", onKey, true);
      for (const n of inerted) n.inert = false;
      backdrop.remove();
      restoreFocus();
      resolve(ok);
    };
    const onKey = (e) => {
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        finish(false);
      } else if (e.key === "Tab") {
        // Keep Tab and Shift+Tab cycling inside the dialog.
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
        "aria-labelledby": "modal-title",
        onclick: (e) => e.stopPropagation(),
      },
      el(
        "div",
        { class: "modal-head" },
        chipIcon(danger ? "alert" : "info", danger ? "bad" : "info"),
        el("h2", { id: "modal-title" }, title || t("确认操作")),
      ),
      message && el("p", { class: "modal-body" }, message),
      el("div", { class: "modal-actions" }, cancelBtn, okBtn),
    );
    const backdrop = el(
      "div",
      { class: "modal-backdrop", onclick: () => finish(false) },
      dialog,
    );
    for (const n of document.body.children) {
      if (n.inert || n.tagName === "SCRIPT" || n.id === "notice") continue;
      n.inert = true;
      inerted.push(n);
    }
    document.body.append(backdrop);
    document.addEventListener("keydown", onKey, true);
    (danger ? cancelBtn : okBtn).focus();
  });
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
