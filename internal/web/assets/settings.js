import {
  api,
  post,
  put,
  del,
  el,
  field,
  form,
  input,
  select,
  check,
  toggleSwitch,
  actionMenu,
  btn,
  act,
  submit,
  head,
  panel,
  empty,
  note,
  split,
  shortDate,
  table,
  badge,
  enc,
  state,
  show,
  reload,
  groupLabel,
  listRow,
  sectionHead,
  fold,
  icon,
  chipIcon,
  stat,
  tone,
  copyText,
  errorText,
  confirmDialog,
  confirmLeave,
  openModal,
  fieldError,
  clearFieldErrors,
  validateNumbers,
  retentionLabel,
  limitsFields,
  limitsFromForm,
  t,
} from "./ui.js";

const val = (d, k) => String(d.get(k) || "").trim();

const PURPOSE_LABELS = {
  latency: "延迟与连通性",
  download: "下载测速",
  upload: "上传测速",
  exit_echo: "出口 IP 与归属",
  exit_echo_v4: "IPv4 出口检测",
  exit_echo_v6: "IPv6 出口检测",
  entry_echo: "后端入口识别",
  dns: "DNS 地区检测",
  udp_echo: "UDP 转发与 NAT 检测",
  ip_risk: "IP 风险评分",
  speedtest: "测速劫持与 TLS 检测",
  ssh: "SSH 22 端口连通",
  service: "内置流媒体 / 服务解锁",
};
const PURPOSE_OPTIONS = Object.entries(PURPOSE_LABELS);

const TARGET_GROUPS = [
  {
    id: "connectivity",
    title: "连通与延迟",
    icon: "zap",
    purposes: ["latency"],
  },
  {
    id: "bandwidth",
    title: "带宽测速",
    icon: "activity",
    purposes: ["download", "upload", "speedtest"],
  },
  {
    id: "network",
    title: "网络与出口识别",
    icon: "globe",
    purposes: [
      "exit_echo",
      "exit_echo_v4",
      "exit_echo_v6",
      "entry_echo",
      "dns",
      "udp_echo",
      "ip_risk",
      "ssh",
    ],
  },
  {
    id: "service",
    title: "内置流媒体与服务",
    icon: "spark",
    purposes: ["service"],
  },
];

const SERVICE_OPTIONS = [
  ["netflix", "Netflix"],
  ["youtube", "YouTube"],
  ["disney", "Disney+"],
  ["openai", "OpenAI"],
  ["chatgpt", "ChatGPT"],
  ["tiktok", "TikTok"],
  ["spotify", "Spotify"],
  ["claude", "Claude"],
  ["bilibili", "Bilibili"],
  ["copilot", "Copilot"],
  ["viu", "Viu"],
  ["wikipedia", "Wikipedia"],
];

function purposeLabel(p) {
  const hit = PURPOSE_OPTIONS.find(([k]) => k === p);
  return hit ? t(hit[1]) : p;
}

function serviceLabel(s) {
  const hit = SERVICE_OPTIONS.find(([k]) => k === s);
  return hit ? hit[1] : s;
}

function modalSubmitBtn(formId, label, iconName = "save", kind = "primary") {
  return el(
    "button",
    { type: "submit", form: formId, class: kind },
    iconName && icon(iconName),
    label,
  );
}

// Account settings: every block is a panel with a sectionHead (title and
// description) and keeps its actions in one row at its bottom right.
const accountSection = (title, desc, ...nodes) =>
  el("section", { class: "panel account-section" }, sectionHead(title, desc), nodes);
const accountActions = (...nodes) =>
  el("div", { class: "actions panel-actions" }, nodes);

// Live check of the confirmation field: it is flagged as soon as it can no
// longer match (not a prefix of the new password, or complete but different).
function confirmMismatch(next, confirm, settled = false) {
  if (!confirm) return false;
  if (settled || confirm.length >= next.length) return confirm !== next;
  return !next.startsWith(confirm);
}

function passwordScore(pw) {
  if (!pw) return { level: 0, label: "", tone: "" };
  let score = 0;
  if (pw.length >= 8) score++;
  if (pw.length >= 12) score++;
  if (/[A-Z]/.test(pw) && /[a-z]/.test(pw)) score++;
  if (/[0-9]/.test(pw)) score++;
  if (/[^A-Za-z0-9]/.test(pw)) score++;
  if (pw.length < 8) return { level: 1, label: t("至少需要 8 位字符"), tone: "bad" };
  if (score <= 2) return { level: 1, label: t("密码强度：较弱"), tone: "warn" };
  if (score <= 3) return { level: 2, label: t("密码强度：良好"), tone: "info" };
  return { level: 3, label: t("密码强度：强"), tone: "ok" };
}

function passwordForm() {
  const current = input("current_password", "password", "", {
    required: true,
    autocomplete: "current-password",
  });
  const next = input("new_password", "password", "", {
    required: true,
    minlength: 8,
    autocomplete: "new-password",
    placeholder: t("至少 8 位字符"),
  });
  const confirm = input("confirm_password", "password", "", {
    required: true,
    minlength: 8,
    autocomplete: "new-password",
    placeholder: t("再次输入新密码"),
  });
  const strengthText = el("small", { class: "hint" });
  const strengthBars = el("div", { class: "strength-bars" }, el("i"), el("i"), el("i"));
  const updateStrength = () => {
    const s = passwordScore(next.value);
    strengthText.textContent = s.label;
    strengthBars.dataset.level = String(s.level || 0);
    strengthBars.dataset.tone = s.tone || "";
  };
  next.addEventListener("input", updateStrength);
  updateStrength();

  let showPasswords = false;
  const toggleBtn = el("button", {
    type: "button",
    class: "ghost btn-sm",
    "aria-pressed": "false",
    onclick: () => {
      showPasswords = !showPasswords;
      const type = showPasswords ? "text" : "password";
      current.type = type;
      next.type = type;
      confirm.type = type;
      syncToggle();
    },
  });
  function syncToggle() {
    toggleBtn.replaceChildren(
      icon(showPasswords ? "eyeOff" : "eye"),
      showPasswords ? t("隐藏密码") : t("显示密码"),
    );
    toggleBtn.setAttribute("aria-pressed", String(showPasswords));
  }
  syncToggle();

  const mismatch = t("两次输入的密码不一致。");
  // Field-level checks run before the request; a failing form never posts.
  const invalid = (f) => {
    clearFieldErrors(f);
    let first = validateNumbers(f, { focus: false });
    const flag = (control, message) => {
      fieldError(control, message);
      first ||= control;
    };
    if (next.value && next.value.length < 8) flag(next, t("密码长度需至少 8 位。"));
    if (confirm.value && confirm.value !== next.value) flag(confirm, mismatch);
    if (first) first.focus();
    return first;
  };
  const f = form(
    async (d, f) => {
      const sess = await post("/v1/auth/password", {
        current_password: String(d.get("current_password") || ""),
        new_password: String(d.get("new_password") || ""),
      });
      if (sess?.csrf_token) state.csrf = sess.csrf_token;
      f.reset();
      showPasswords = false;
      current.type = "password";
      next.type = "password";
      confirm.type = "password";
      syncToggle();
      updateStrength();
      clearFieldErrors(f);
      show(t("密码已更新，其他设备会话已自动失效。"));
    },
    el(
      "div",
      { class: "field-grid" },
      field(t("当前密码"), current),
      field(t("新密码"), next),
      field(t("确认新密码"), confirm),
    ),
    el("div", { class: "strength-row" }, strengthBars, strengthText),
    accountActions(toggleBtn, submit(t("更新密码"), "primary", "key")),
  );
  f.noValidate = true;
  // fieldError clears a field from a listener on the field itself; the live
  // check listens on the form, so it runs after that within the same event.
  const liveCheck = (event) => {
    if (event.target !== confirm && event.target !== next) return;
    if (event.target === next && !confirm.value) return;
    const settled = event.type === "change" && event.target === confirm;
    fieldError(
      confirm,
      confirmMismatch(next.value, confirm.value, settled) ? mismatch : "",
    );
  };
  f.addEventListener("input", liveCheck);
  f.addEventListener("change", liveCheck);
  // Capturing listeners on the form run before form()'s own submit handler.
  f.addEventListener(
    "submit",
    (event) => {
      if (!invalid(f)) return;
      event.preventDefault();
      event.stopImmediatePropagation();
    },
    true,
  );
  return f;
}

function bindStepItem(num, title, ...details) {
  return el(
    "li",
    { class: "bind-step" },
    el("span", { class: "bind-step-num", "aria-hidden": "true" }, String(num)),
    el("div", { class: "bind-step-body" }, el("strong", {}, title), details),
  );
}

export async function account(signal) {
  try {
    const me = await api("/v1/auth/me", { signal });
    if (me?.account) state.account = me.account;
    if (me?.csrf_token) state.csrf = me.csrf_token;
    if (me?.source) state.source = me.source;
  } catch (e) {
    if (e.name === "AbortError") throw e;
    if (!state.account) throw e;
  }
  const a = state.account;
  const display = a.name || a.username || t("Telegram 用户");
  const profileForm = form(
    async (d) => {
      const name = val(d, "name");
      if (!name) throw Error(t("请填写显示名称。"));
      const updated = await put("/v1/auth/profile", { name });
      state.account.name = updated.name;
      window.dispatchEvent(
        new CustomEvent("tide-profile", { detail: { name: updated.name } }),
      );
      show(t("显示名称已更新。"));
      reload();
    },
    field(
      t("显示名称"),
      input("name", "text", a.name || "", { required: true, maxlength: 128 }),
    ),
    accountActions(submit(t("保存资料"), "secondary", "save")),
  );

  const sections = [
    head(t("账号设置")),
    accountSection(
      [t("个人资料"), "account"],
      t("显示名称会出现在顶栏、群任务与操作记录中。"),
      el(
        "div",
        { class: "user-card" },
        el(
          "div",
          { class: "avatar", "aria-hidden": "true" },
          Array.from(display)[0]?.toUpperCase() || "汐",
        ),
        el(
          "div",
          { class: "stack" },
          el("h3", {}, display),
          el(
            "div",
            { class: "chips" },
            el(
              "span",
              { class: "chip" },
              a.role === "admin" ? t("实例管理员") : t("成员"),
            ),
            el(
              "span",
              { class: "chip " + (a.authorized ? "ok" : "warn") },
              a.authorized ? t("个人测试已开通") : t("个人测试未开通"),
            ),
          ),
        ),
      ),
      profileForm,
    ),
    accountSection(
      [t("登录身份"), "key"],
      t("当前会话使用的账号与登录方式。"),
      el(
        "dl",
        { class: "kv" },
        el("dt", {}, t("账号")),
        el("dd", {}, a.username || "Telegram"),
        el("dt", {}, t("登录方式")),
        el("dd", {}, state.source === "telegram" ? "Telegram" : t("账号密码")),
      ),
      accountActions(
        btn(
          t("退出当前会话"),
          () => window.dispatchEvent(new Event("tide-logout")),
          "secondary",
          "logout",
        ),
      ),
    ),
  ];

  if (state.source === "password")
    sections.push(
      accountSection(
        [t("修改登录密码"), "shield"],
        t("修改后当前浏览器保持登录，其余旧会话将立即失效。"),
        passwordForm(),
      ),
    );

  const tgSection = (...nodes) =>
    accountSection(
      [t("Telegram 绑定"), "telegram"],
      t("绑定后可在 Telegram 机器人与 Mini App 中同步使用本账号的权限、额度、历史与规则。"),
      nodes,
    );
  const boundCard = () =>
    el(
      "div",
      { class: "tg-bound-card" },
      el(
        "div",
        { class: "tg-bound-head" },
        el(
          "div",
          { class: "tg-bound-id" },
          el("span", { class: "badge ok" }, t("已绑定")),
          el("span", {}, "Telegram ID"),
          el("code", {}, String(a.telegram_id)),
        ),
        btn(
          t("复制 ID"),
          () => copyText(String(a.telegram_id), t("已复制 Telegram ID。")),
          "secondary btn-sm",
          "copy",
        ),
      ),
      el(
        "p",
        { class: "tg-bound-note" },
        t("当前账号已绑定该 Telegram 身份，不支持重复绑定；如需更换绑定的 Telegram 账号，请先解除当前绑定。"),
      ),
    );

  if (state.source !== "password") {
    sections.push(
      tgSection(
        a.telegram_id ? boundCard() : null,
        note(t("请在浏览器中用账号密码登录后管理绑定。"), "plain"),
      ),
    );
    return sections;
  }
  if (a.telegram_id) {
    sections.push(
      tgSection(
        boundCard(),
        accountActions(
          btn(
            t("解除绑定"),
            async () => {
              if (
                !(await confirmDialog({
                  title: t("解除 Telegram 绑定"),
                  message: t("解除 Telegram 绑定并结束现有会话？"),
                  confirmText: t("确认解绑"),
                  danger: true,
                }))
              )
                return;
              await post("/v1/auth/telegram/unlink");
              window.dispatchEvent(new Event("tide-expired"));
            },
            "danger",
          ),
        ),
      ),
    );
    return sections;
  }

  const box = el("div", { class: "flow" });
  const guideSteps = el(
    "ol",
    { class: "bind-steps" },
    bindStepItem(
      1,
      t("获取您的数字 Telegram ID"),
      el(
        "small",
        { class: "muted" },
        t("在汐音机器人私聊中发送 /start 或 /whoami，点击复制显示的纯数字 Telegram ID。"),
      ),
    ),
    bindStepItem(
      2,
      t("生成一次性绑定码并在机器人私聊确认"),
      el(
        "small",
        { class: "muted" },
        a.role === "admin"
          ? t("实例管理员可直接绑定未注册或普通角色的空闲 Telegram ID，绑定后在机器人中即同步拥有管理员权限。")
          : t("在下方填写 Telegram ID 生成绑定码后，将 /link 绑定命令发给机器人完成双向确认。"),
      ),
    ),
    bindStepItem(
      3,
      t("回到本页完成绑定"),
      el(
        "small",
        { class: "muted" },
        t("在机器人私聊确认后，点击「检查状态」并确认归入历史与规则，完成绑定后需重新登录。"),
      ),
    ),
  );

  const start = el(
    "div",
    { class: "flow" },
    guideSteps,
    form(
      async (d) => {
        const c = await post("/v1/auth/telegram/link", {
          telegram_id: val(d, "id"),
        });
        display2(c, c.code);
      },
      field(
        t("Telegram 数字 ID"),
        input("id", "text", "", {
          required: true,
          inputmode: "numeric",
          pattern: "[1-9][0-9]*",
          placeholder: t("在机器人私聊中发送 /whoami 查看"),
        }),
      ),
      accountActions(submit(t("开始绑定"), "primary", "link")),
    ),
  );

  function display2(c, code) {
    const secret = input("code", "text", code || "", {
      required: true,
      autocomplete: "off",
    });
    const verify = async () => {
      try {
        const current = await api("/v1/auth/telegram/link");
        if (current?.telegram_id) {
          display2(current, code);
        } else {
          show(t("当前没有进行中的绑定请求，请重新发起绑定。"), true);
          box.replaceChildren(start);
        }
      } catch (err) {
        if (err.status === 404) {
          show(t("绑定请求已过期或已完成，正在刷新状态。"));
          reload();
          return;
        }
        throw err;
      }
    };
    box.replaceChildren(
      ...[
        note(
          "Telegram ID " +
            c.telegram_id +
            " · " +
            t("有效期至") +
            " " +
            shortDate(c.expires_at),
          "plain",
        ),
        !code &&
          !c.proved &&
          note(
            t("存在进行中的绑定请求（出于安全原因，刷新页面后不再回显原绑定码）。若尚未向机器人发送绑定命令，请点击「重新生成绑定码」；若已在私聊中确认，请点击「检查状态」。"),
            "warn",
          ),
        code &&
          !c.proved &&
          el(
            "ol",
            { class: "bind-steps" },
            bindStepItem(
              1,
              t("在汐音机器人私聊发送绑定命令"),
              el(
                "span",
                { class: "inline-copy" },
                el("code", {}, "/link " + code),
                btn(
                  t("复制命令"),
                  () => copyText("/link " + code, t("已复制绑定命令。")),
                  "secondary btn-sm",
                  "copy",
                ),
              ),
            ),
            bindStepItem(
              2,
              t("在机器人私聊中点击确认目标账号"),
              el("small", { class: "muted" }, t("核对显示的网页账号名无误后点击确认按钮。")),
            ),
            bindStepItem(
              3,
              t("回到本页检查状态并完成绑定"),
              el("small", { class: "muted" }, t("点击下方「检查状态」获取确认结果。")),
            ),
          ),
        c.proved
          ? form(
              async (d) => {
                if (
                  !(await confirmDialog({
                    title: t("确认完成绑定"),
                    message: t("将该 Telegram 身份的历史和规则归入当前账号？"),
                    confirmText: t("完成绑定"),
                  }))
                )
                  return;
                await post("/v1/auth/telegram/confirm", { code: val(d, "code") });
                window.dispatchEvent(new Event("tide-expired"));
              },
              note(
                t(
                  "Telegram 已确认，将归入 {0} 项任务、{1} 条规则。",
                  c.personal_tasks || 0,
                  c.personal_rules || 0,
                ),
                "ok",
              ),
              note(t("完成绑定后当前会话将失效，需重新登录。"), "plain"),
              field(
                t("绑定码"),
                secret,
                !code
                  ? t("刷新页面后未回显绑定码，请输入之前生成的绑定码或重新生成。")
                  : null,
              ),
              accountActions(
                !code && btn(t("重新生成绑定码"), () => box.replaceChildren(start), "ghost"),
                submit(t("完成绑定"), "primary", "check"),
              ),
            )
          : accountActions(
              btn(t("重新生成绑定码"), () => box.replaceChildren(start), "secondary", "refresh"),
              btn(t("检查状态"), verify, "primary", "check"),
            ),
      ].filter(Boolean),
    );
  }
  box.append(start);
  try {
    const c = await api("/v1/auth/telegram/link", { signal });
    if (c.telegram_id) display2(c, "");
  } catch (e) {
    if (e.name === "AbortError") throw e;
    if (![400, 404, 409].includes(e.status)) show(e.message, true);
  }
  sections.push(tgSection(box));
  return sections;
}

const AUDIT_PAGE_SIZE = 25;

const AUDIT_ACTION_FILTERS = [
  ["", "全部动作"],
  ["settings", "系统设置"],
  ["backend", "执行节点"],
  ["account", "账号管理"],
  ["user", "权限与角色"],
  ["group", "群组配置"],
  ["rule", "常用规则"],
  ["script", "扩展脚本"],
  ["telegram", "Telegram 绑定"],
  ["limits", "额度调整"],
  ["password", "密码变更"],
  ["tasks", "任务清理"],
];

function auditTable(entries, records = []) {
  const names = new Map(
    [...state.groups, ...records, state.account]
      .filter(Boolean)
      .map((r) => [r.id, r.name || r.username]),
  );
  const actions = {
    "account.create": "开通账号",
    "password.reset": "重置密码",
    "password.change": "修改密码",
    "telegram.bind": "绑定 Telegram",
    "telegram.unlink": "解绑 Telegram",
    "group.allocate": "分配群资源",
    "group.configure": "更新群设置",
    "user.grant": "开通个人测试",
    "user.revoke": "收回个人测试",
    "limits.set": "调整额度",
    "backend.configure": "配置执行位置",
    "backend.delete": "删除执行位置",
    "user.role.admin": "设为管理员",
    "user.role.user": "设为成员",
    "rule.create": "新建规则",
    "rule.update": "更新规则",
    "rule.delete": "删除规则",
    "script.enable": "启用脚本",
    "script.disable": "停用脚本",
    "script.add": "登记脚本",
    "script.configure": "登记脚本",
    "script.update": "更新脚本",
    "script.delete": "删除脚本",
    "settings.retention": "更新记录留存策略",
    "settings.targets": "更新检测目标",
    "settings.substore": "更新 Sub-Store 配置",
    "settings.telegram": "更新 Telegram 配置",
    "settings.compat": "更新兼容入口配置",
    "settings.speed": "更新测速参数",
    "settings.probes": "更新自定义探测规则",
    "settings.probes.create": "新增自定义探测规则",
    "settings.probes.update": "修改自定义探测规则",
    "settings.probes.delete": "删除自定义探测规则",
    "settings.probes.presets": "启用区域探测预设包",
    "settings.report": "更新报告默认外观",
    "tasks.purge_all": "清空全部测试记录",
    "tasks.batch_delete": "批量删除任务",
  };
  return entries?.length
    ? table(
        [t("时间"), t("操作者"), t("动作"), t("对象")],
        entries.map((e) => [
          shortDate(e.at),
          e.actor_name || names.get(e.actor) || t("成员"),
          t(actions[e.action] || "更新设置"),
          names.get(e.subject) ||
            (e.action === "telegram.bind"
              ? t("Telegram 账号")
              : e.action?.startsWith("rule.")
                ? t("群规则")
                : e.subject || "—"),
        ]),
        { nowrap: [0, 2] },
      )
    : empty(t("暂无管理记录。"));
}

function buildAuditSection(endpoint, { records = [], signal, initialEntries = null } = {}) {
  let page = 0;
  let hasMore = false;
  let query = { q: "", action: "", actor: "" };
  let reqSeq = 0;

  const qInput = input("q", "search", "", {
    placeholder: t("搜索操作者、动作或对象…"),
  });
  const actionSel = select(
    "action",
    AUDIT_ACTION_FILTERS.map(([k, l]) => [k, t(l)]),
    "",
  );
  const actorInput = input("actor", "search", "", {
    placeholder: t("按操作者筛选…"),
  });
  const resetBtn = btn(
    t("重置"),
    async () => {
      qInput.value = "";
      actionSel.value = "";
      actorInput.value = "";
      query = { q: "", action: "", actor: "" };
      page = 0;
      await loadPage();
    },
    "ghost btn-sm",
  );
  resetBtn.hidden = true;

  const listHost = el("div", { class: "flow" });
  const pageInfo = el("span", { class: "muted" });
  const prevBtn = btn(
    t("上一页"),
    async () => {
      if (page <= 0) return;
      page--;
      await loadPage();
    },
    "secondary btn-sm",
    "back",
  );
  const nextBtn = btn(
    t("下一页"),
    async () => {
      if (!hasMore) return;
      page++;
      await loadPage();
    },
    "secondary btn-sm",
    "chevron",
  );
  const pager = el(
    "div",
    { class: "form-footer" },
    pageInfo,
    el("div", { class: "actions" }, prevBtn, nextBtn),
  );

  function syncFilterUI() {
    resetBtn.hidden = !(query.q || query.action || query.actor);
  }

  function paintEntries(raw) {
    const arr = Array.isArray(raw) ? raw : [];
    hasMore = arr.length > AUDIT_PAGE_SIZE;
    const shown = hasMore ? arr.slice(0, AUDIT_PAGE_SIZE) : arr;
    listHost.replaceChildren(auditTable(shown, records));
    prevBtn.disabled = page <= 0;
    nextBtn.disabled = !hasMore;
    pageInfo.textContent = shown.length
      ? t("第 {0} 页 · 本页 {1} 条", page + 1, shown.length)
      : page > 0
        ? t("第 {0} 页 · 无更多记录", page + 1)
        : "";
    pager.hidden = page === 0 && !hasMore && shown.length === 0;
    syncFilterUI();
  }

  let everConnected = false;
  async function loadPage() {
    const seq = ++reqSeq;
    if (listHost.isConnected) everConnected = true;
    const params = new URLSearchParams();
    params.set("limit", String(AUDIT_PAGE_SIZE + 1));
    params.set("offset", String(page * AUDIT_PAGE_SIZE));
    if (query.q) params.set("q", query.q);
    if (query.action) params.set("action", query.action);
    if (query.actor) params.set("actor", query.actor);
    listHost.setAttribute("aria-busy", "true");
    try {
      const res = await api(`${endpoint}?${params.toString()}`, { signal });
      if (listHost.isConnected) everConnected = true;
      if (seq !== reqSeq || signal?.aborted || (everConnected && !listHost.isConnected))
        return;
      paintEntries(res);
    } catch (err) {
      if (listHost.isConnected) everConnected = true;
      if (
        err.name !== "AbortError" &&
        seq === reqSeq &&
        !signal?.aborted &&
        (!everConnected || listHost.isConnected)
      ) {
        listHost.replaceChildren(note(errorText(err), "bad"));
      }
    } finally {
      if (seq === reqSeq) listHost.setAttribute("aria-busy", "false");
    }
  }

  const filterForm = form(
    async (d) => {
      query = {
        q: val(d, "q"),
        action: val(d, "action"),
        actor: val(d, "actor"),
      };
      page = 0;
      await loadPage();
    },
    { dirtyGuard: false },
    el(
      "div",
      { class: "field-grid" },
      field(t("关键词搜索"), qInput),
      field(t("动作分类"), actionSel),
      field(t("操作者"), actorInput),
    ),
    el(
      "div",
      { class: "actions" },
      submit(t("筛选"), "secondary btn-sm", "filter"),
      btn(t("刷新"), () => loadPage(), "ghost btn-sm", "refresh"),
      resetBtn,
    ),
  );
  actionSel.addEventListener("change", () => {
    query = {
      q: qInput.value.trim(),
      action: actionSel.value,
      actor: actorInput.value.trim(),
    };
    page = 0;
    loadPage();
  });

  if (Array.isArray(initialEntries)) {
    paintEntries(initialEntries);
  } else {
    pager.hidden = true;
    listHost.replaceChildren(note(t("正在加载操作记录…"), "plain"));
    loadPage();
  }

  return el("div", { class: "flow" }, filterForm, listHost, pager);
}

// ---- Exported helpers (backends & speed) -----------------------------------

// Reverse (agent) backends dial the control service themselves. The helpers
// below build the one-time install commands shown after a code is issued.
// The lightweight agent image (Dockerfile.agent): only the agent, no control
// service, Web, report renderer, Chromium or geo databases.
const AGENT_IMAGE = "ghcr.io/sakullla/shione-agent";
const AGENT_REFRESH_MS = 10000;
const shellQuote = (s) => "'" + String(s).replace(/'/g, "'\\''") + "'";

// agentServer mirrors agent.NormalizeServer: an absolute http(s) URL without
// credentials, query or fragment. It returns null when the address is unusable.
export function agentServer(raw) {
  const v = String(raw || "").trim();
  if (!/^https?:\/\/[^/?#]/i.test(v)) return null;
  let u;
  try {
    u = new URL(v);
  } catch {
    return null;
  }
  if (
    !/^https?:$/.test(u.protocol) ||
    !u.host ||
    u.username ||
    u.password ||
    /[?#]/.test(v)
  )
    return null;
  return u.origin + u.pathname.replace(/\/+$/, "");
}

// agentImageTag pins the agent image to the control build when it is a
// published release tag (vX.Y.Z or vX.Y.Z-pre). Development, git-describe
// (vX.Y.Z-N-gHASH) and dirty builds have no image and use latest.
export function agentImageTag(version) {
  const v = String(version || "").trim();
  return /^v\d+\.\d+\.\d+(-[0-9A-Za-z][0-9A-Za-z.]*)?$/.test(v) &&
    !/-\d+-g[0-9a-f]{4,}$|dirty/i.test(v) &&
    v.length <= 64
    ? v
    : "latest";
}

// The admin API lists backend targets in the snake_case TargetSpec form, but
// POST /v1/admin/backends decodes engine.Target (Go field names). Without this
// mapping size_bytes, item_id and http_header would be dropped on save.
const TARGET_FIELDS = [
  "Purpose",
  "URL",
  "SizeBytes",
  "Match",
  "Service",
  "ItemID",
  "HTTPHeader",
];
const targetFieldKey = (k) => String(k).replace(/[_-]/g, "").toLowerCase();
const TARGET_FIELD_BY_KEY = new Map(TARGET_FIELDS.map((f) => [targetFieldKey(f), f]));
export function toBackendTarget(item, strict = false) {
  if (!item || typeof item !== "object" || Array.isArray(item)) {
    if (strict) throw Error(t("检测目标数组中的每一项都需为 JSON 对象。"));
    return item;
  }
  const out = {};
  for (const [k, v] of Object.entries(item)) {
    const goName = TARGET_FIELD_BY_KEY.get(targetFieldKey(k));
    if (!goName) {
      if (strict) throw Error(t("检测目标包含未知字段「{0}」。", k));
      continue;
    }
    if (v !== undefined && v !== null && v !== "" && out[goName] === undefined)
      out[goName] = v;
  }
  return out;
}

const AGENT_TARGETS_NOTE = () =>
  t("全局检测目标保存后会立即同步至本机执行器与沿用全局目标的在线反向节点；若某反向节点单独配置了专属目标，则保留其自定义配置。");

const backendTargetKey = (x) => {
  const g = toBackendTarget(x) || {};
  return [g.Purpose, g.Service, g.ItemID, g.URL]
    .map((v) => String(v || "").trim().toLowerCase())
    .join("|");
};

// mergeBackendTargets appends specs missing from the JSON array in text and
// returns the new text with the number of targets added.
export function mergeBackendTargets(text, specs) {
  let list = [];
  if (String(text || "").trim()) {
    try {
      list = JSON.parse(text);
    } catch {
      list = null;
    }
    if (!Array.isArray(list)) throw Error(t("检测目标需为 JSON 数组。"));
  }
  const seen = new Set(list.map(backendTargetKey));
  let added = 0;
  for (const spec of specs) {
    const key = backendTargetKey(spec);
    if (seen.has(key)) continue;
    seen.add(key);
    list.push({ ...spec });
    added++;
  }
  return { text: list.length ? JSON.stringify(list, null, 2) : "", added };
}

// agentCommands mirrors control.AgentJoinCommands for the address typed on
// the page. image is the reference the server issued with the code (it pins
// the release); without it the image follows agentImageTag(version).
export function agentCommands(server, code, version, image = "") {
  const ref = image || AGENT_IMAGE + ":" + agentImageTag(version);
  const s = shellQuote(server),
    c = shellQuote(code);
  return {
    docker:
      "docker run --rm -v shione-agent:/var/lib/shione " +
      ref +
      " enroll --server " +
      s +
      " --code " +
      c +
      " && " +
      agentRunCommand(ref),
    shell:
      "curl -fsSL " +
      shellQuote(server + "/install/agent.sh") +
      " | sudo sh -s -- --server " +
      s +
      " --code " +
      c,
  };
}

const agentRunCommand = (image) =>
  "docker run -d --name shione-agent --init --restart unless-stopped -v shione-agent:/var/lib/shione " +
  image;

// agentMigrationCommands moves an agent run by the main program to the
// lightweight agent, keeping its data directory and credential (no code).
export function agentMigrationCommands(server, version, image = "") {
  const ref = image || AGENT_IMAGE + ":" + agentImageTag(version);
  return {
    docker: "docker pull " + ref + " && docker rm -f shione-agent && " + agentRunCommand(ref),
    shell: "curl -fsSL " + shellQuote(server + "/install/agent.sh") + " | sudo sh -s --",
  };
}

const TTL_OPTIONS = [
  ["1", "1 小时"],
  ["24", "24 小时"],
  ["168", "7 天"],
];

function fromBackendTarget(item, strict = false) {
  const g = toBackendTarget(item, strict);
  if (!g || typeof g !== "object") return {};
  const out = {};
  if (g.Purpose !== undefined) out.purpose = g.Purpose;
  if (g.URL !== undefined) out.url = g.URL;
  if (g.SizeBytes !== undefined && Number(g.SizeBytes) > 0)
    out.size_bytes = Number(g.SizeBytes);
  if (g.Match !== undefined) out.match = g.Match;
  if (g.Service !== undefined) out.service = g.Service;
  if (g.ItemID !== undefined) out.item_id = g.ItemID;
  if (g.HTTPHeader !== undefined) out.http_header = g.HTTPHeader;
  return out;
}

const SPEED_FIELDS = [
  ["default_download_seconds", "默认下载时长（秒）"],
  ["default_upload_seconds", "默认上传时长（秒）"],
  ["max_download_seconds", "最大下载时长（秒）"],
  ["max_upload_seconds", "最大上传时长（秒）"],
];

// speedFields renders the four duration inputs. Zero is shown empty: unset.
function speedFields(values, { default: placeholder } = {}) {
  return el(
    "div",
    { class: "field-grid" },
    SPEED_FIELDS.map(([key, label]) =>
      field(
        t(label),
        input(key, "number", values?.[key] > 0 ? values[key] : "", {
          min: 1,
          step: 1,
          placeholder: placeholder ? placeholder(key) : "",
        }),
      ),
    ),
  );
}

// speedPayload reads the four duration inputs; empty means 0 (unset). A
// default above its own maximum is refused before it reaches the server.
export function speedPayload(d) {
  const out = {};
  for (const [key] of SPEED_FIELDS) {
    const raw = String(d.get(key) || "").trim();
    const n = raw === "" ? 0 : Number(raw);
    if (!Number.isInteger(n) || n < 0) throw Error(t("测速时长须为非负整数秒。"));
    out[key] = n;
  }
  for (const dir of ["download", "upload"]) {
    const def = out["default_" + dir + "_seconds"],
      max = out["max_" + dir + "_seconds"];
    if (max > 0 && def > max) throw Error(t("默认时长不能大于最大时长。"));
  }
  return out;
}

function normalizeTargetHeaders(raw) {
  const text = String(raw || "").replace(/\r\n/g, "\n");
  if (text.includes("\r")) {
    throw Error(t("附加请求头不能包含回车符 (\\r)。"));
  }
  const lines = [];
  for (const line of text.split("\n")) {
    const trimmed = line.trim();
    if (!trimmed) continue;
    const idx = trimmed.indexOf(":");
    if (idx <= 0 || !trimmed.slice(0, idx).trim()) {
      throw Error(t("附加请求头格式须为 Name: Value（问题行：{0}）。", trimmed));
    }
    lines.push(trimmed);
  }
  return lines.join("\n");
}

function buildTargetSpecFromForm(d, existingItemID = "") {
  const p = val(d, "purpose");
  const u = val(d, "url");
  if (!/^https?:\/\/\S+$/i.test(u) && !["ssh", "udp_echo"].includes(p)) {
    throw Error(t("请填写以 http:// 或 https:// 开头的有效地址。"));
  }
  if (!u) throw Error(t("请填写探测地址。"));
  const entry = { purpose: p, url: u };
  if (existingItemID) entry.item_id = existingItemID;
  if (p === "service") entry.service = val(d, "service");
  if (["download", "upload"].includes(p)) {
    const rawSize = String(d.get("size_mib") ?? "").trim();
    if (rawSize !== "") {
      const mib = Number(rawSize);
      if (!Number.isFinite(mib) || mib < 0) {
        throw Error(t("测速字节上限须为不小于 0 的数字（留空或 0 表示按时长持续测速）。"));
      }
      if (mib > 0) entry.size_bytes = Math.round(mib * 1048576);
    }
  }
  const m = val(d, "match");
  if (m) entry.match = m;
  const h = normalizeTargetHeaders(d.get("http_header"));
  if (h) entry.http_header = h;
  return entry;
}

function headerLineCount(raw) {
  return String(raw || "")
    .split(/\r?\n/)
    .map((l) => l.trim())
    .filter(Boolean).length;
}

// ---- Module 1: Overview Dashboard ------------------------------------------

function buildOverviewModule({ settingsData, bs, users, scriptList, navigate }) {
  const rt = settingsData.runtime || {};
  const ret = settingsData.retention || { days: 7, stored_tasks: 0, ephemeral_tasks: 0 };
  const sub = settingsData.substore || {};
  const speed = settingsData.speed || {};
  const targets = settingsData.targets || [];
  const probes = settingsData.custom_probes || [];

  const onlineBackends = bs.filter((b) => b.state === "online");
  const offlineBackends = bs.filter((b) => b.state === "offline");
  const missingTargetBackends = bs.filter((b) => b.kind === "agent" && b.targets_missing);
  const enabledProbes = probes.filter((p) => p.enabled !== false);
  const enabledScripts = scriptList.filter((s) => s.enabled);
  const defaultDlSec = speed.default_download_seconds > 0 ? speed.default_download_seconds : 15;
  const defaultUlSec = speed.default_upload_seconds > 0 ? speed.default_upload_seconds : 15;
  const speedSummary =
    defaultDlSec === defaultUlSec
      ? t("默认测速 {0}s", defaultDlSec)
      : t("默认测速 下 {0}s / 上 {1}s", defaultDlSec, defaultUlSec);

  const backendTone =
    onlineBackends.length === 0 ? "bad" : offlineBackends.length > 0 || missingTargetBackends.length > 0 ? "warn" : "ok";
  const backendCaption =
    bs.length === 0
      ? t("尚未注册任何执行节点")
      : offlineBackends.length > 0
        ? t("{0} 个离线 · {1} 个在线", offlineBackends.length, onlineBackends.length)
        : missingTargetBackends.length > 0
          ? t("{0} 个反向节点待补目标", missingTargetBackends.length)
          : t("全部执行节点在线可用");

  const integrationErr = Boolean(rt.telegram_error || rt.compat_error);
  const activeIntegrations = [
    rt.telegram_running && "Telegram",
    sub.base_url && "Sub-Store",
    rt.compat_running && "Koipy",
  ].filter(Boolean);
  const integrationTone = integrationErr ? "bad" : activeIntegrations.length > 0 ? "ok" : "";
  const integrationValue = integrationErr
    ? t("存在异常")
    : activeIntegrations.length > 0
      ? t("{0} 项运行中", activeIntegrations.length)
      : t("未启用");
  const integrationCaption = integrationErr
    ? [rt.telegram_error && t("Telegram 异常"), rt.compat_error && t("兼容入口异常")]
        .filter(Boolean)
        .join(" · ")
    : activeIntegrations.length > 0
      ? activeIntegrations.join(" · ")
      : t("可按需配置 Bot、Sub-Store 或兼容入口");

  const kpiCard = ({ label, value, caption, iconName, kpiTone = "", onClick }) =>
    el(
      "button",
      {
        type: "button",
        class: "overview-kpi" + (kpiTone ? " " + kpiTone : ""),
        onclick: onClick,
      },
      el("div", { class: "overview-kpi-head" }, el("span", {}, label), icon(iconName)),
      el("strong", {}, value),
      caption && el("small", { class: "muted" }, caption),
    );

  const alerts = [];
  if (bs.length === 0) {
    alerts.push({
      tone: "bad",
      icon: "alert",
      title: t("尚未配置执行节点"),
      desc: t("当前没有任何可执行测试的节点，请先接入反向节点或注册本机 / 远端执行器。"),
      action: t("配置执行节点"),
      onClick: () => navigate("backends"),
    });
  } else if (onlineBackends.length === 0) {
    alerts.push({
      tone: "bad",
      icon: "alert",
      title: t("所有执行节点均处于离线状态"),
      desc: t("在线节点数为 0，新测试任务将无法执行，请检查网络连通性或执行探活。"),
      action: t("排查节点状态"),
      onClick: () => navigate("backends"),
    });
  } else if (offlineBackends.length > 0) {
    alerts.push({
      tone: "warn",
      icon: "alert",
      title: t("有 {0} 个执行节点离线", offlineBackends.length),
      desc: offlineBackends.map((b) => b.name || b.id).join("、"),
      action: t("查看节点"),
      onClick: () => navigate("backends"),
    });
  }

  if (missingTargetBackends.length > 0) {
    alerts.push({
      tone: "warn",
      icon: "target",
      title: t("有 {0} 个反向节点尚未配置检测目标", missingTargetBackends.length),
      desc: t("{0} 仅可执行不依赖目标的项目，建议编辑节点套用推荐目标。", missingTargetBackends.map((b) => b.name || b.id).join("、")),
      action: t("前往补充"),
      onClick: () => navigate("backends"),
    });
  }

  if (targets.length === 0) {
    alerts.push({
      tone: "warn",
      icon: "target",
      title: t("尚未配置全局检测目标"),
      desc: t("建议从推荐模板库一键填入基础连通、测速与流媒体目标，保存即刻生效。"),
      action: t("配置检测目标"),
      onClick: () => navigate("testing", "targets"),
    });
  }

  if (rt.telegram_error) {
    alerts.push({
      tone: "bad",
      icon: "telegram",
      title: t("Telegram 机器人运行异常"),
      desc: rt.telegram_error,
      action: t("检查 Bot 配置"),
      onClick: () => navigate("integrations", "telegram"),
    });
  }

  if (rt.compat_error) {
    alerts.push({
      tone: "bad",
      icon: "terminal",
      title: t("Koipy 兼容入口启动失败"),
      desc: rt.compat_error,
      action: t("排查兼容入口"),
      onClick: () => navigate("integrations", "compat"),
    });
  }

  if (ret.days === 0) {
    alerts.push({
      tone: "",
      icon: "shield",
      title: t("当前已启用全站零存留模式"),
      desc: t("所有测试任务不会写入历史数据库，仅在内存中保留 15 分钟供查看导出。"),
      action: t("查看留存策略"),
      onClick: () => navigate("report", "retention"),
    });
  }

  const alertNodes = alerts.length
    ? alerts.map((a) =>
        el(
          "div",
          { class: "overview-alert" + (a.tone ? " " + a.tone : "") },
          el(
            "div",
            { class: "overview-alert-copy" },
            chipIcon(a.icon, a.tone === "bad" ? "bad" : a.tone === "warn" ? "warn" : "info"),
            el("div", {}, el("strong", {}, a.title), el("p", {}, a.desc)),
          ),
          btn(a.action, a.onClick, "secondary btn-sm", "arrowRight"),
        ),
      )
    : [
        el(
          "div",
          { class: "overview-alert ok" },
          el(
            "div",
            { class: "overview-alert-copy" },
            chipIcon("ok", "ok"),
            el(
              "div",
              {},
              el("strong", {}, t("实例运行健康")),
              el(
                "p",
                {},
                t("所有执行节点在线，基础检测目标与运行集成均处于正常状态。"),
              ),
            ),
          ),
        ),
      ];

  const quickCard = (iconName, title, desc, onClick) =>
    el(
      "button",
      { type: "button", class: "overview-quick-card", onclick: onClick },
      chipIcon(iconName, "info"),
      el("div", {}, el("strong", {}, title), el("small", { class: "muted" }, desc)),
    );

  return [
    el(
      "div",
      { class: "overview-kpi-grid" },
      kpiCard({
        label: t("在线执行节点"),
        value: `${onlineBackends.length} / ${bs.length}`,
        caption: backendCaption,
        iconName: "server",
        kpiTone: backendTone,
        onClick: () => navigate("backends"),
      }),
      kpiCard({
        label: t("检测与探测能力"),
        value: `${targets.length} + ${enabledProbes.length}`,
        caption: t(
          "{0} 个目标 · {1} 条探测 · {2} 个脚本 · {3}",
          targets.length,
          enabledProbes.length,
          enabledScripts.length,
          speedSummary,
        ),
        iconName: "target",
        kpiTone: targets.length === 0 ? "warn" : "ok",
        onClick: () => navigate("testing", "targets"),
      }),
      kpiCard({
        label: t("接入与外部集成"),
        value: integrationValue,
        caption: integrationCaption,
        iconName: "plug",
        kpiTone: integrationTone,
        onClick: () =>
          navigate(
            "integrations",
            rt.compat_error ? "compat" : "telegram",
          ),
      }),
      kpiCard({
        label: t("留存与成员规模"),
        value: retentionLabel(ret.days),
        caption: t(
          "{0} 条历史 · {1} 个账号 · {2} 个群组",
          ret.stored_tasks ?? 0,
          users.length,
          state.groups.length,
        ),
        iconName: "shield",
        kpiTone: ret.days === 0 ? "warn" : "",
        onClick: () => navigate("report", "retention"),
      }),
    ),
    panel(
      null,
      sectionHead(
        [t("健康检查与待办事项"), "activity"],
        t("自动聚合节点离线、目标缺失、集成异常与隐私策略提醒，点击右侧按钮即可直达处理。"),
      ),
      el("div", { class: "overview-alerts" }, alertNodes),
    ),
    panel(
      null,
      sectionHead(
        [t("常用管理入口"), "spark"],
        t("按业务场景直达常用配置项，修改后均为热生效，无需重启服务。"),
      ),
      el(
        "div",
        { class: "overview-quick-grid" },
        quickCard(
          "server",
          t("接入与管理执行节点"),
          t("生成反向接入命令、注册远端 Worker 或探活"),
          () => navigate("backends"),
        ),
        quickCard(
          "target",
          t("测速时长与检测目标"),
          t("调整全局测速默认值并即时维护探测地址"),
          () => navigate("testing", "targets"),
        ),
        quickCard(
          "flask",
          t("流媒体与自定义解锁"),
          t("启用 13 分区预设库或使用工作室编辑器试测"),
          () => navigate("testing", "probes"),
        ),
        quickCard(
          "telegram",
          t("Telegram 机器人集成"),
          t("热配置 Bot Token、Mini App 与推送行为"),
          () => navigate("integrations", "telegram"),
        ),
        quickCard(
          "palette",
          t("报告默认外观"),
          t("统一 2x 清晰度、深浅主题、水印与列显隐"),
          () => navigate("report", "report"),
        ),
        quickCard(
          "users",
          t("账号授权与群资源"),
          t("开通账号、调整月度配额与分配群节点"),
          () => navigate("members", "accounts"),
        ),
      ),
    ),
  ];
}

// ---- Module 2: Backends ----------------------------------------------------

function buildAgentEnrollment(signal) {
  const listHost = el("div", { class: "flow" });
  // Wrap the one-time command output in a form so setting data-dirty protects
  // it via confirmLeave() and beforeunload until redeemed, revoked, or dismissed.
  const resultHost = el("form", {
    class: "flow agent-result",
    "data-guard": "off",
    novalidate: true,
    onsubmit: (e) => e.preventDefault(),
  });
  const formHost = el("div", { class: "flow", hidden: true });
  let issuedID = "";

  function clearIssued() {
    issuedID = "";
    delete resultHost.dataset.dirty;
    resultHost.replaceChildren();
  }

  async function refresh() {
    let list;
    try {
      list = (await api("/v1/admin/agent-enrollments", { signal }))?.enrollments || [];
    } catch (e) {
      if (e.name !== "AbortError" && listHost.isConnected)
        listHost.replaceChildren(note(errorText(e), "bad"));
      return;
    }
    if (issuedID && !list.some((x) => x.id === issuedID)) {
      // The shown code was used, revoked or expired: its commands are void.
      clearIssued();
    }
    listHost.replaceChildren(
      list.length
        ? el(
            "div",
            { class: "list" },
            list.map((x) =>
              listRow(
                { icon: "key", text: x.name || t("未命名") },
                t("有效期至 {0}", shortDate(x.expires_at)),
                btn(
                  t("撤销"),
                  async () => {
                    if (
                      !(await confirmDialog({
                        title: t("撤销注册码"),
                        message: t(
                          "撤销后使用该注册码的命令将无法接入。确定撤销「{0}」？",
                          x.name || x.id,
                        ),
                        confirmText: t("确认撤销"),
                        danger: true,
                      }))
                    )
                      return;
                    await del("/v1/admin/agent-enrollments/" + enc(x.id));
                    show(t("注册码已撤销。"));
                    await refresh();
                  },
                  "ghost btn-sm",
                  "trash",
                ),
              ),
            ),
          )
        : empty(t("暂无未使用的注册码。")),
    );
  }

  function commandBlock(title, text, done) {
    return el(
      "div",
      { class: "flow" },
      el(
        "div",
        { class: "section-head" },
        el("h3", {}, title),
        btn(t("复制命令"), () => copyText(text, done), "secondary btn-sm", "copy"),
      ),
      el("pre", { class: "code-block wrap" }, text),
    );
  }

  function showIssued(issued, server) {
    issuedID = issued.id;
    resultHost.dataset.dirty = "true";
    const cmd = agentCommands(server, issued.code, issued.version, issued.commands?.image);
    resultHost.replaceChildren(
      note(
        t(
          "注册码只显示一次，离开、刷新页面或切换模块后无法再次查看，请立即复制命令。有效期至 {0}，用过一次即失效。",
          shortDate(issued.expires_at),
        ),
        "warn",
      ),
      commandBlock(t("Docker 命令"), cmd.docker, t("已复制 Docker 命令。")),
      commandBlock(t("Shell 命令（systemd）"), cmd.shell, t("已复制 Shell 命令。")),
      el(
        "div",
        { class: "actions" },
        btn(
          t("我已复制命令，隐藏此提示"),
          () => clearIssued(),
          "ghost btn-sm",
          "check",
        ),
      ),
    );
  }

  function renderForm() {
    const serverInput = input("server", "text", location.origin, {
      required: true,
      spellcheck: "false",
      autocomplete: "off",
      placeholder: "https://shione.example.org",
    });
    const hint = el("div", { "aria-live": "polite" });
    const sync = () => {
      const raw = serverInput.value.trim();
      const server = agentServer(raw);
      hint.replaceChildren(
        !raw
          ? ""
          : !server
            ? note(
                t("控制端地址需为 http:// 或 https:// 开头的绝对地址，且不能包含账号、查询参数或 #。"),
                "bad",
              )
            : server.startsWith("http:")
              ? note(
                  t("使用 http:// 时注册码与凭据以明文传输，仅建议在可信内网中使用。"),
                  "warn",
                )
              : "",
      );
    };
    serverInput.addEventListener("input", sync);
    sync();
    const f = form(
      async (d) => {
        const server = agentServer(val(d, "server"));
        sync();
        if (!server)
          throw Error(
            t("控制端地址需为 http:// 或 https:// 开头的绝对地址，且不能包含账号、查询参数或 #。"),
          );
        const issued = await post("/v1/admin/agent-enrollments", {
          name: val(d, "name"),
          ttl_hours: Number(d.get("ttl_hours") || 24),
        });
        showIssued(issued, server);
        show(t("接入命令已生成。"));
        f.querySelector("[name=name]").value = "";
        await refresh();
        resultHost.scrollIntoView({ behavior: "smooth", block: "nearest" });
      },
      el(
        "div",
        { class: "field-grid" },
        field(
          t("节点名称"),
          input("name", "text", "", {
            maxlength: 64,
            placeholder: t("例如：家里的 NAS"),
          }),
          t("留空时使用执行机器的主机名。"),
        ),
        field(
          t("注册码有效期"),
          select(
            "ttl_hours",
            TTL_OPTIONS.map(([v, l]) => [v, t(l)]),
            "24",
          ),
        ),
      ),
      field(
        t("控制端地址"),
        serverInput,
        t("执行机器访问控制端使用的地址，默认取当前浏览器地址。"),
      ),
      hint,
      el(
        "div",
        { class: "actions" },
        submit(t("生成接入命令"), "primary", "terminal"),
        btn(
          t("收起"),
          () => {
            formHost.hidden = true;
          },
          "ghost",
        ),
      ),
    );
    formHost.replaceChildren(f);
  }
  renderForm();
  refresh();

  const open = () => {
    formHost.hidden = false;
    formHost.scrollIntoView({ behavior: "smooth", block: "nearest" });
    formHost.querySelector("[name=name]")?.focus({ preventScroll: true });
  };

  const node = panel(
    null,
    sectionHead(
      [t("反向节点接入"), "link"],
      t("执行机器主动回连控制端，无需公网 IP 或开放入站端口。生成一次性注册码后运行 Docker 或 Shell 命令即可接入。"),
      btn(t("生成注册码"), open, "secondary btn-sm", "plus"),
    ),
    formHost,
    resultHost,
    el("h3", { class: "sub-heading" }, t("未使用的注册码")),
    listHost,
  );
  return { node, open, refresh };
}

// backendPayload rebuilds the POST /v1/admin/backends body of a listed
// backend so a single field (hidden) can change without touching the rest.
// The token is omitted (kept) and speed limits are left as stored.
function backendPayload(b, extra = {}) {
  return {
    id: b.id,
    name: b.name || b.id,
    kind: b.kind,
    state: b.state,
    address: b.address || "",
    base_url: b.base_url || "",
    max_concurrent_nodes: Math.max(1, Number(b.max_concurrent_nodes || 1)),
    targets: (b.targets || []).map((x) => toBackendTarget(x)),
    hidden: Boolean(b.hidden),
    ...extra,
  };
}

function buildBackendsTab(backendsList, signal, opts = {}) {
  const presets = opts.presets || [];
  const globalTargets = opts.globalTargets || [];
  const globalSpeed = opts.speed || {};

  function openOnboardingModal() {
    openModal({
      title: t("添加执行节点"),
      subtitle: t("根据网络环境选择合适的接入方式。"),
      icon: "server",
      size: "md",
      guardDirty: false,
      body: (modal) =>
        el(
          "div",
          { class: "flow" },
          el(
            "button",
            {
              type: "button",
              class: "overview-quick-card",
              onclick: () => {
                modal.close(true);
                agentPanel.open();
              },
            },
            chipIcon("link", "ok"),
            el(
              "div",
              {},
              el("strong", {}, t("反向回连节点（推荐）")),
              el(
                "small",
                { class: "muted" },
                t("适用于 NAT、家庭宽带或内网机器，无需公网地址，一键生成 Docker / Shell 接入命令。"),
              ),
            ),
          ),
          el(
            "button",
            {
              type: "button",
              class: "overview-quick-card",
              onclick: () => {
                modal.close(true);
                openBackendModal(null, "remote");
              },
            },
            chipIcon("globe", "info"),
            el(
              "div",
              {},
              el("strong", {}, t("远端 Worker 节点")),
              el(
                "small",
                { class: "muted" },
                t("控制端主动连接具备固定地址的远端汐音 Worker（支持 Bearer Token 认证）。"),
              ),
            ),
          ),
          el(
            "button",
            {
              type: "button",
              class: "overview-quick-card",
              onclick: () => {
                modal.close(true);
                openBackendModal(null, "local");
              },
            },
            chipIcon("server", "info"),
            el(
              "div",
              {},
              el("strong", {}, t("本机同进程执行器")),
              el(
                "small",
                { class: "muted" },
                t("直接在本实例所在主机执行检测与测速任务，无需额外进程。"),
              ),
            ),
          ),
        ),
      footer: (modal) => [
        el("span"),
        el("div", { class: "actions" }, btn(t("取消"), () => modal.close(true), "ghost")),
      ],
    });
  }

  function openBackendModal(editing = null, defaultKind = "remote") {
    const b = editing || {};
    const agent = b.kind === "agent";
    // A koipy slave runs the durations of its own koipy configuration.
    const speedEditable = b.speed_configurable !== false;
    let itemEditorDirty = false;

    openModal({
      title: editing ? t("编辑执行节点") : t("注册执行节点"),
      subtitle: editing
        ? `${b.name || b.id} (${b.id})`
        : t("配置本机或远端 Worker 执行器参数、测速时长与专属检测目标。"),
      icon: "server",
      size: "xl",
      guardDirty: true,
      isDirty: () => itemEditorDirty,
      body: (modal) => {
        const kindSel = select(
          "kind",
          agent
            ? [["agent", t("反向")]]
            : [
                ["local", t("本机")],
                ["remote", t("远端")],
              ],
          b.kind || defaultKind,
        );
        if (agent) kindSel.disabled = true;
        const addrInput = input("address", "url", b.address || "", {
          placeholder: "https://worker.example.org",
        });
        const tokenInput = input("token", "password", "", {
          placeholder: b.has_token
            ? t("已保存 ({0})，留空保持不变", b.token_hint)
            : t("可选：远端 Worker Bearer Token"),
          autocomplete: "new-password",
        });
        const addrField = field(t("远端 Worker 地址"), addrInput);
        const tokenField = field(t("远端认证 Token"), tokenInput);
        const clearToken =
          b.has_token && check("clear_token", t("清除已保存的 Token"), false);

        const statusField = field(
          t("状态"),
          select(
            "status",
            [
              ["online", t("在线")],
              ["offline", t("离线")],
              ["degraded", t("服务受限")],
            ],
            b.state || "online",
          ),
        );
        const hiddenSwitch = toggleSwitch("hidden", t("对普通用户隐藏"), Boolean(b.hidden), {
          description: t("隐藏后普通用户在 Web、Bot、Mini App 与 API 中都看不到这个节点，也无法选用；管理员仍可见可用。"),
        });
        const baseInput = input("base_url", "url", b.base_url || "");
        const baseField = field(t("基础 URL（可选）"), baseInput);
        statusField.hidden = agent;
        baseField.hidden = agent;
        baseInput.disabled = agent;
        const syncKind = () => {
          const remote = kindSel.value === "remote";
          addrField.hidden = !remote;
          tokenField.hidden = !remote;
          addrInput.disabled = !remote;
          tokenInput.disabled = !remote;
          if (clearToken) {
            clearToken.hidden = !remote;
            const cb = clearToken.querySelector("input");
            if (cb) cb.disabled = !remote;
          }
        };
        kindSel.addEventListener("change", syncKind);
        syncKind();

        // Integrated visual target editor + JSON toggle
        let targetMode = "visual";
        let targetItems = (b.targets || []).map((x) => fromBackendTarget(x, false));
        let targetEditIdx = -1;
        let showItemEditor = false;

        const area = el(
          "textarea",
          {
            name: "targets",
            class: "code",
            rows: 7,
            spellcheck: false,
            hidden: true,
            placeholder:
              '[{"purpose":"latency","url":"https://your-target.example/ping"}]',
          },
          targetItems.length ? JSON.stringify(targetItems, null, 2) : "",
        );
        const targetErrHost = el("div", { class: "flow" });
        const visualHost = el("div", { class: "flow" });
        const visualListHost = el("div", { class: "flow" });
        const markItemDraftDirty = (e) => {
          if (e.isTrusted) itemEditorDirty = true;
        };
        const visualEditorHost = el("div", {
          class: "flow",
          "data-dirty-ignore": "true",
          oninput: markItemDraftDirty,
          onchange: markItemDraftDirty,
        });

        let parentForm = null;
        const markBackendDirty = () => {
          if (parentForm) parentForm.dataset.dirty = "true";
        };
        const syncAreaFromVisual = () => {
          area.value = targetItems.length ? JSON.stringify(targetItems, null, 2) : "";
        };

        async function confirmDiscardItemDraft() {
          if (!showItemEditor || !itemEditorDirty) return true;
          const ok = await confirmDialog({
            title: t("放弃未应用的目标编辑"),
            message: t("当前目标条目有尚未应用的更改，继续将丢失这些更改。"),
            confirmText: t("放弃更改"),
            cancelText: t("继续编辑"),
            danger: true,
          });
          if (ok) itemEditorDirty = false;
          return ok;
        }

        function renderVisualItemEditor() {
          if (!showItemEditor) {
            itemEditorDirty = false;
            visualEditorHost.replaceChildren();
            return;
          }
          const cur = targetEditIdx >= 0 ? targetItems[targetEditIdx] : null;
          const pSel = select(
            "bt_purpose",
            PURPOSE_OPTIONS.map(([k, l]) => [k, t(l)]),
            cur?.purpose || "latency",
          );
          const sSel = select("bt_service", SERVICE_OPTIONS, cur?.service || "netflix");
          const sField = field(t("目标服务"), sSel);
          const uInput = input("bt_url", "text", cur?.url || "", {
            placeholder: "https://www.gstatic.com/generate_204",
            spellcheck: "false",
          });
          const szInput = input(
            "bt_size_mib",
            "number",
            cur?.size_bytes ? Number((cur.size_bytes / 1048576).toFixed(2)) : "",
            {
              min: 0,
              step: "any",
              placeholder: t("留空或 0 表示按指定时长持续测速"),
            },
          );
          const szField = field(
            t("测速字节上限（MiB，可选）"),
            szInput,
            t("留空或填 0 将按指定测速时长持续循环传输。"),
          );
          const mInput = input("bt_match", "text", cur?.match || "", {
            placeholder: t("可选：回显匹配规则"),
          });
          const hArea = el(
            "textarea",
            {
              name: "bt_http_header",
              rows: 2,
              class: "code",
              spellcheck: "false",
              placeholder: "Name: Value",
            },
            cur?.http_header || "",
          );
          const itemErr = el("div", { class: "flow" });
          const syncVis = () => {
            sField.hidden = pSel.value !== "service";
            szField.hidden = !["download", "upload"].includes(pSel.value);
          };
          pSel.addEventListener("change", syncVis);
          syncVis();

          visualEditorHost.replaceChildren(
            el(
              "div",
              { class: "panel" },
              el("h3", { class: "sub-heading" }, cur ? t("编辑目标条目") : t("新增目标条目")),
              el("div", { class: "field-grid" }, field(t("检测用途"), pSel), sField),
              field(t("探测 URL"), uInput),
              szField,
              field(t("匹配规则（可选）"), mInput),
              field(t("附加请求头（可选，支持多行 Name: Value）"), hArea),
              itemErr,
              el(
                "div",
                { class: "actions" },
                btn(
                  cur ? t("应用修改") : t("加入目标列表"),
                  () => {
                    try {
                      const fd = new FormData();
                      fd.set("purpose", pSel.value);
                      fd.set("service", sSel.value);
                      fd.set("url", uInput.value);
                      fd.set("size_mib", szInput.value);
                      fd.set("match", mInput.value);
                      fd.set("http_header", hArea.value);
                      const entry = buildTargetSpecFromForm(fd, cur?.item_id || "");
                      if (targetEditIdx >= 0 && targetEditIdx < targetItems.length) {
                        targetItems[targetEditIdx] = entry;
                      } else {
                        targetItems.push(entry);
                      }
                      itemEditorDirty = false;
                      showItemEditor = false;
                      targetEditIdx = -1;
                      syncAreaFromVisual();
                      markBackendDirty();
                      renderVisualTargets({ rerenderEditor: true });
                    } catch (err) {
                      itemErr.replaceChildren(note(errorText(err), "bad"));
                    }
                  },
                  "secondary btn-sm",
                  "check",
                ),
                btn(
                  t("取消"),
                  async () => {
                    if (!(await confirmDiscardItemDraft())) return;
                    showItemEditor = false;
                    targetEditIdx = -1;
                    renderVisualItemEditor();
                  },
                  "ghost btn-sm",
                ),
              ),
            ),
          );
        }

        function renderVisualTargets({ rerenderEditor = false } = {}) {
          if (!targetItems.length) {
            visualListHost.replaceChildren(
              note(
                agent
                  ? t("当前未配置检测目标，请套用推荐目标或手动添加。")
                  : t("当前未配置专属目标，将自动沿用全局检测目标。"),
                "plain",
              ),
            );
          } else {
            visualListHost.replaceChildren(
              el(
                "div",
                { class: "list" },
                targetItems.map((item, idx) => {
                  const isBw = ["download", "upload"].includes(item.purpose);
                  return el(
                    "div",
                    { class: "list-row target-row" },
                    el(
                      "div",
                      {},
                      chipIcon("target", "info"),
                      el(
                        "div",
                        { class: "row-text" },
                        el(
                          "span",
                          { class: "target-title-line" },
                          el("strong", {}, purposeLabel(item.purpose)),
                          item.service &&
                            el("span", { class: "chip" }, serviceLabel(item.service)),
                          item.size_bytes > 0
                            ? el(
                                "span",
                                { class: "chip" },
                                Math.round((item.size_bytes / 1048576) * 10) / 10 + " MiB",
                              )
                            : isBw && el("span", { class: "chip info" }, t("按时长持续")),
                        ),
                        el("small", { class: "mono" }, item.url),
                      ),
                    ),
                    el(
                      "div",
                      { class: "actions" },
                      btn(
                        t("编辑"),
                        async () => {
                          if (!(await confirmDiscardItemDraft())) return;
                          targetEditIdx = idx;
                          showItemEditor = true;
                          itemEditorDirty = false;
                          renderVisualItemEditor();
                        },
                        "ghost btn-sm",
                        "edit",
                      ),
                      btn(
                        t("移除"),
                        async () => {
                          if (targetEditIdx === idx && !(await confirmDiscardItemDraft()))
                            return;
                          targetItems.splice(idx, 1);
                          let shouldRerenderEditor = false;
                          if (targetEditIdx === idx) {
                            targetEditIdx = -1;
                            showItemEditor = false;
                            itemEditorDirty = false;
                            shouldRerenderEditor = true;
                          } else if (targetEditIdx > idx) {
                            targetEditIdx--;
                          }
                          syncAreaFromVisual();
                          markBackendDirty();
                          renderVisualTargets({ rerenderEditor: shouldRerenderEditor });
                        },
                        "ghost btn-sm",
                        "trash",
                      ),
                    ),
                  );
                }),
              ),
            );
          }
          if (rerenderEditor) renderVisualItemEditor();
        }

        const visualModeBtn = el(
          "button",
          {
            type: "button",
            class: "is-selected",
            "aria-pressed": "true",
            onclick: () => switchTargetMode("visual"),
          },
          t("可视化编辑"),
        );
        const jsonModeBtn = el(
          "button",
          {
            type: "button",
            "aria-pressed": "false",
            onclick: () => switchTargetMode("json"),
          },
          t("JSON 模式"),
        );

        async function switchTargetMode(nextMode) {
          if (nextMode === targetMode) return;
          targetErrHost.replaceChildren();
          if (nextMode === "visual") {
            const raw = area.value.trim();
            if (!raw) {
              targetItems = [];
            } else {
              let parsed;
              try {
                parsed = JSON.parse(raw);
              } catch {
                targetErrHost.replaceChildren(note(t("检测目标需为 JSON 数组。"), "bad"));
                return;
              }
              if (!Array.isArray(parsed)) {
                targetErrHost.replaceChildren(note(t("检测目标需为 JSON 数组。"), "bad"));
                return;
              }
              try {
                targetItems = parsed.map((x) => fromBackendTarget(x, true));
              } catch (err) {
                targetErrHost.replaceChildren(note(errorText(err), "bad"));
                return;
              }
            }
            targetEditIdx = -1;
            showItemEditor = false;
            itemEditorDirty = false;
            renderVisualTargets({ rerenderEditor: true });
          } else {
            if (!(await confirmDiscardItemDraft())) return;
            targetEditIdx = -1;
            showItemEditor = false;
            itemEditorDirty = false;
            renderVisualItemEditor();
            syncAreaFromVisual();
          }
          targetMode = nextMode;
          visualHost.hidden = targetMode !== "visual";
          area.hidden = targetMode !== "json";
          visualModeBtn.classList.toggle("is-selected", targetMode === "visual");
          visualModeBtn.setAttribute("aria-pressed", String(targetMode === "visual"));
          jsonModeBtn.classList.toggle("is-selected", targetMode === "json");
          jsonModeBtn.setAttribute("aria-pressed", String(targetMode === "json"));
        }

        const fill = (specs) => {
          targetErrHost.replaceChildren();
          const baseText =
            targetMode === "visual"
              ? targetItems.length
                ? JSON.stringify(targetItems, null, 2)
                : ""
              : area.value;
          const res = mergeBackendTargets(baseText, specs);
          area.value = res.text;
          if (res.text) {
            try {
              targetItems = JSON.parse(res.text).map((x) => fromBackendTarget(x, false));
            } catch {}
          }
          if (res.added > 0) markBackendDirty();
          if (targetMode === "visual") renderVisualTargets();
          show(
            res.added > 0
              ? t("已填入 {0} 个目标，请保存节点使其生效。", res.added)
              : t("该模板中的目标已全部在列表中。"),
          );
        };

        const presetBar =
          (presets.length > 0 || globalTargets.length > 0) &&
          el(
            "div",
            { class: "flow" },
            el("small", { class: "muted" }, t("可套用推荐目标，填入后可继续编辑：")),
            el(
              "div",
              { class: "actions preset-fill" },
              presets.length > 0 &&
                btn(
                  t("一键填入全部推荐"),
                  () => fill(presets.flatMap((p) => p.targets || [])),
                  "secondary btn-sm",
                  "zap",
                ),
              presets.map((p) =>
                btn(t(p.name), () => fill(p.targets || []), "ghost btn-sm", "plus"),
              ),
              globalTargets.length > 0 &&
                btn(
                  t("填入全局检测目标"),
                  () => fill(globalTargets),
                  "ghost btn-sm",
                  "target",
                ),
            ),
          );

        visualHost.append(
          el(
            "div",
            { class: "actions" },
            btn(
              t("添加目标"),
              async () => {
                if (!(await confirmDiscardItemDraft())) return;
                targetEditIdx = -1;
                showItemEditor = true;
                itemEditorDirty = false;
                renderVisualItemEditor();
              },
              "secondary btn-sm",
              "plus",
            ),
            btn(
              t("清空目标"),
              async () => {
                if (!targetItems.length && !showItemEditor) return;
                if (!(await confirmDiscardItemDraft())) return;
                targetItems = [];
                targetEditIdx = -1;
                showItemEditor = false;
                itemEditorDirty = false;
                syncAreaFromVisual();
                markBackendDirty();
                renderVisualTargets({ rerenderEditor: true });
              },
              "ghost btn-sm",
              "trash",
            ),
          ),
          visualEditorHost,
          visualListHost,
        );
        renderVisualTargets({ rerenderEditor: true });

        const targetsSection = fold(
          agent
            ? t("检测目标（反向节点需配置后才能执行依赖目标的检测）")
            : t("专属检测目标（留空则沿用全局检测目标）"),
          el(
            "div",
            { class: "flow" },
            el(
              "div",
              { class: "section-head" },
              el("span", { class: "muted" }, t("编辑模式")),
              el("div", { class: "segmented" }, visualModeBtn, jsonModeBtn),
            ),
            presetBar,
            targetErrHost,
            visualHost,
            area,
          ),
        );
        if (agent || targetItems.length > 0) targetsSection.open = true;

        parentForm = form(
          async (d) => {
            if (targetMode === "visual" && showItemEditor && itemEditorDirty) {
              visualEditorHost.scrollIntoView({ behavior: "smooth", block: "nearest" });
              throw Error(
                t("当前目标条目有尚未应用的更改，请先点击「应用修改」或「加入目标列表」，或取消该条目编辑后再保存节点。"),
              );
            }
            if (targetMode === "visual") syncAreaFromVisual();
            let targets = [];
            const rawT = String(area.value || "").trim();
            if (rawT) {
              try {
                targets = JSON.parse(rawT);
              } catch {
                throw Error(t("检测目标需为 JSON 数组。"));
              }
              if (!Array.isArray(targets))
                throw Error(t("检测目标需为 JSON 数组。"));
              targets = targets.map((x) => toBackendTarget(x, true));
            }
            const id = val(d, "id");
            if (
              !editing &&
              backendsList.some((x) => x.id === id) &&
              !(await confirmDialog({
                title: t("覆盖同名节点"),
                message: t("同名执行节点已存在，确认替换？"),
                confirmText: t("确认替换"),
              }))
            )
              return;
            const payload = {
              id,
              name: val(d, "name"),
              kind: agent ? "agent" : val(d, "kind"),
              state: val(d, "status"),
              address: val(d, "address"),
              base_url: val(d, "base_url"),
              max_concurrent_nodes: Math.max(1, Number(d.get("max_concurrent_nodes") || 1)),
              targets,
              hidden: d.has("hidden"),
              ...(speedEditable ? speedPayload(d) : {}),
            };
            const tok = val(d, "token");
            if (tok) payload.token = tok;
            if (d.has("clear_token")) payload.clear_token = true;
            await post("/v1/admin/backends", payload);
            show(t("执行节点已保存并生效。"));
            modal.close(true);
            await refreshBackends();
          },
          el(
            "div",
            { class: "field-grid" },
            field(
              t("节点 ID"),
              input("id", "text", b.id || "", {
                required: true,
                readonly: editing ? "readonly" : null,
                placeholder: "hk-worker-1",
              }),
            ),
            field(
              t("显示名称"),
              input("name", "text", b.name || "", {
                required: true,
                placeholder: t("例如：香港测速节点"),
              }),
            ),
            field(t("节点类型"), kindSel),
            statusField,
          ),
          hiddenSwitch,
          agent &&
            note(
              t("反向节点的在线状态由连接自动维护；保存后名称、并发与检测目标会经隧道下发到执行机器。"),
              "plain",
            ),
          el("div", { class: "field-grid" }, addrField, tokenField),
          clearToken,
          el(
            "div",
            { class: "field-grid" },
            field(
              t("并发节点数"),
              input("max_concurrent_nodes", "number", b.max_concurrent_nodes || 1, {
                min: 1,
                max: 32,
              }),
            ),
            baseField,
          ),
          speedEditable
            ? fold(
                t("测速时长（留空沿用全局设置）"),
                el(
                  "div",
                  { class: "flow" },
                  speedFields(b, {
                    default: (k) =>
                      t(
                        "沿用全局：{0}",
                        globalSpeed[k]
                          ? globalSpeed[k] + "s"
                          : k.startsWith("max")
                            ? t("不限")
                            : "15s",
                      ),
                  }),
                ),
              )
            : note(t("该节点的测速时长由 koipy 配置决定，不受此处设置影响。"), "plain"),
          agent && note(AGENT_TARGETS_NOTE(), "plain"),
          targetsSection,
        );
        parentForm.id = modal.formId;
        return parentForm;
      },
      footer: (modal) => [
        el("span"),
        el(
          "div",
          { class: "actions" },
          btn(t("取消"), () => modal.requestClose("cancel"), "ghost"),
          modalSubmitBtn(modal.formId, editing ? t("保存修改") : t("保存节点"), "save"),
        ),
      ],
    });
  }

  const listHost = el("div", { class: "flow" });
  const agentPanel = buildAgentEnrollment(signal);

  function backendRow(b) {
    const agent = b.kind === "agent";
    const kindLabel = agent
      ? t("反向执行")
      : b.kind === "local"
        ? t("本机执行")
        : t("远端执行");
    const sub = agent
      ? [
          kindLabel,
          !(new Date(b.last_seen).getFullYear() > 2000)
            ? t("尚未连接")
            : b.state === "online"
              ? t("已连接 · 最近活动 {0}", shortDate(b.last_seen))
              : t("最后连接 {0}", shortDate(b.last_seen)),
          b.version && t("版本 {0}", b.version),
          b.platform,
          b.targets?.length ? t("{0} 个目标", b.targets.length) : null,
        ]
      : [
          kindLabel,
          b.address || b.id,
          b.max_concurrent_nodes ? t("并发 {0}", b.max_concurrent_nodes) : null,
          b.targets?.length ? t("{0} 个专属目标", b.targets.length) : null,
        ];
    const row = listRow(
      {
        icon: "server",
        tone: tone(b.state),
        text: [
          b.name || b.id,
          agent && [" ", el("span", { class: "chip info" }, t("反向"))],
          b.hidden && [
            " ",
            el(
              "span",
              { class: "chip warn backend-hidden-badge", title: t("已隐藏：仅管理员可见") },
              icon("eyeOff"),
              t("已隐藏"),
            ),
          ],
          b.legacy_agent && [
            " ",
            el(
              "span",
              {
                class: "chip warn",
                title: t("该节点由主程序运行（shione agent），建议迁移到轻量 agent。"),
              },
              icon("alert"),
              t("建议迁移"),
            ),
          ],
          agent &&
            b.targets_missing && [
              " ",
              el(
                "span",
                {
                  class: "chip warn",
                  title: t("尚未配置检测目标，只能执行不依赖目标的检测项。请编辑节点套用推荐目标或手动补充。"),
                },
                icon("alert"),
                t("未配置检测目标"),
              ),
            ],
        ],
      },
      sub.filter(Boolean).join(" · "),
      badge(b.state),
      btn(
        t("探活"),
        async () => {
          const res = await post("/v1/admin/backends/" + enc(b.id) + "/probe");
          if (res.error) show(t("探活失败：{0}", res.error), true);
          else show(t("节点在线 · 响应耗时 {0} ms", res.latency_ms ?? 0));
          await refreshBackends();
        },
        "secondary btn-sm",
        "activity",
      ),
      btn(
        b.hidden ? t("取消隐藏") : t("隐藏"),
        async () => {
          await post("/v1/admin/backends", backendPayload(b, { hidden: !b.hidden }));
          show(
            b.hidden
              ? t("「{0}」已对所有用户可见。", b.name || b.id)
              : t("「{0}」已隐藏，普通用户不可见。", b.name || b.id),
          );
          await refreshBackends();
        },
        "ghost btn-sm",
        b.hidden ? "eye" : "eyeOff",
      ),
      btn(t("编辑"), () => openBackendModal(b), "ghost btn-sm", "edit"),
      btn(
        t("删除"),
        async () => {
          if (
            !(await confirmDialog({
              title: t("删除执行节点"),
              message: agent
                ? t(
                    "确定删除反向节点「{0}」？其凭据会被吊销并立即断开，执行机器需使用新命令才能再次接入。已有历史报告不会丢失。",
                    b.name || b.id,
                  )
                : t("确定删除执行节点「{0}」？已有历史报告不会丢失。", b.name || b.id),
              confirmText: t("确认删除"),
              danger: true,
            }))
          )
            return;
          await del("/v1/admin/backends/" + enc(b.id));
          show(t("执行节点已删除。"));
          await refreshBackends();
        },
        "ghost btn-sm",
        "trash",
      ),
    );
    if (b.legacy_agent) {
      const cmds = b.migration?.docker
        ? b.migration
        : agentMigrationCommands(location.origin, state.system?.version || "");
      row.classList.add("has-migration");
      row.append(
        el(
          "details",
          { class: "fold-card agent-migration" },
          el("summary", {}, t("迁移到轻量 agent")),
          note(
            t("该节点由主程序运行（shione agent）。在执行机器上运行以下任一命令即可换成轻量 agent，沿用原数据目录与凭据，无需新的注册码。"),
            "plain",
          ),
          el(
            "div",
            { class: "flow" },
            el(
              "div",
              { class: "section-head" },
              el("h3", {}, t("Docker 部署")),
              btn(t("复制命令"), () => copyText(cmds.docker, t("已复制 Docker 命令。")), "secondary btn-sm", "copy"),
            ),
            el("pre", { class: "code-block wrap" }, cmds.docker),
            el(
              "div",
              { class: "section-head" },
              el("h3", {}, t("Shell 安装（systemd）")),
              btn(t("复制命令"), () => copyText(cmds.shell, t("已复制 Shell 命令。")), "secondary btn-sm", "copy"),
            ),
            el("pre", { class: "code-block wrap" }, cmds.shell),
          ),
        ),
      );
    }
    return row;
  }

  function renderList() {
    listHost.replaceChildren(
      backendsList.length
        ? el("div", { class: "list" }, backendsList.map(backendRow))
        : empty(
            t("暂无执行节点，请先通过引导添加反向节点、远端 Worker 或本机执行器。"),
            btn(t("添加执行节点"), openOnboardingModal, "primary btn-sm", "plus"),
          ),
    );
  }
  renderList();

  // Backend changes refresh this section in place rather than re-rendering the
  // page, so a one-time install command on screen survives probe/edit/delete.
  async function refreshBackends() {
    const res = await api("/v1/admin/backends", { signal });
    if (!listHost.isConnected) return;
    backendsList.splice(0, backendsList.length, ...(res?.backends || []));
    renderList();
    opts.onChange?.(backendsList);
  }

  // Reverse backends go online and offline on their own; poll while this tab
  // is shown so connection state and used codes appear without a reload.
  const timer = setInterval(async () => {
    if (signal?.aborted || !listHost.isConnected) {
      clearInterval(timer);
      return;
    }
    if (document.hidden) return;
    try {
      await refreshBackends();
      await agentPanel.refresh();
    } catch {}
  }, AGENT_REFRESH_MS);
  signal?.addEventListener?.("abort", () => clearInterval(timer), { once: true });

  return [
    panel(
      null,
      sectionHead(
        [t("执行节点"), "server"],
        t("支持主动回连的反向节点、多地远端 Worker 与本机同进程执行器，可随时一键探活或弹窗编辑。"),
        btn(t("添加执行节点"), openOnboardingModal, "primary btn-sm", "plus"),
      ),
      listHost,
    ),
    agentPanel.node,
  ];
}

// ---- Module 3A: Testing -> task admission and geo databases ----------------

// buildTaskLimitPanel edits the instance-wide "backends per test" limit N.
// It applies to every user, administrators included, from the next test on.
function buildTaskLimitPanel(settingsData) {
  const current = Math.max(1, Number(settingsData.task?.max_backends) || 1);
  const box = input("max_backends", "number", current, { min: 1, step: 1, required: true });
  const status = el("span", { class: "chip info" }, t("当前上限 {0}", current));
  const f = form(
    async (d, node) => {
      clearFieldErrors(node);
      const raw = String(d.get("max_backends") ?? "").trim();
      const n = Number(raw);
      if (!raw || !Number.isInteger(n) || n < 1) {
        fieldError(box, t("请输入不小于 1 的整数。"));
        box.focus();
        throw Error(t("单次测试最多后端数需为不小于 1 的整数。"));
      }
      const saved = await put("/v1/admin/settings/task", { max_backends: n });
      const value = Math.max(1, Number(saved?.max_backends) || n);
      settingsData.task = { ...(settingsData.task || {}), max_backends: value };
      status.textContent = t("当前上限 {0}", value);
      box.value = String(value);
      show(t("单次测试最多后端数已设为 {0}，新建测试立即生效。", value));
    },
    field(
      t("单次测试最多后端数"),
      box,
      t("正整数，默认 1。对所有用户（含管理员）生效；为 1 时新建测试按单选处理。"),
    ),
    el("div", { class: "actions" }, submit(t("保存上限"), "primary btn-sm", "save")),
  );
  f.noValidate = true;
  return panel(
    null,
    sectionHead(
      [t("单次测试后端上限"), "server"],
      t("限制一次测试可同时选用的执行后端数量，Web、Telegram Bot、Mini App 与 API 共同遵守。"),
      status,
    ),
    f,
  );
}

const GEO_KIND = { country: "国家 / 地区库", asn: "ASN 与组织库" };
const GEO_SOURCE = {
  env: "环境变量指定的自备库",
  data: "数据目录（自动更新）",
  builtin: "镜像内置库",
};

// buildGeoStatusPanel shows where the country and ASN databases come from
// and the latest automatic update. Without a database, reports say
// "未配置地区库" instead of a region.
function buildGeoStatusPanel(settingsData) {
  const list = Array.isArray(settingsData.geo) ? settingsData.geo : [];
  if (!list.length) return null;
  const when = (v) => (v && new Date(v).getFullYear() > 2000 ? shortDate(v) : "");
  return panel(
    null,
    sectionHead(
      [t("地区与 ASN 数据库"), "globe"],
      t("用于补全入口与出口的地区、ASN 与组织。镜像内置库每 30 天自动更新，下载失败时继续使用已有库。"),
    ),
    el(
      "div",
      { class: "list geo-status" },
      list.map((g) =>
        listRow(
          {
            icon: "globe",
            tone: g.source ? (g.load_error || g.update_error ? "warn" : "ok") : "bad",
            text: t(GEO_KIND[g.kind] || g.kind || "数据库"),
          },
          [
            g.source ? t(GEO_SOURCE[g.source] || g.source) : t("未配置地区库"),
            g.database_type,
            when(g.built_at) && t("构建于 {0}", when(g.built_at)),
            when(g.last_update) && t("最近更新 {0}", when(g.last_update)),
            g.load_error && t("载入失败：{0}", g.load_error),
            g.update_error && t("更新失败：{0}", g.update_error),
          ]
            .filter(Boolean)
            .join(" · "),
          el(
            "span",
            { class: "badge " + (g.source ? "ok" : "bad") },
            g.source ? t("已启用") : t("未配置"),
          ),
        ),
      ),
    ),
    el(
      "small",
      { class: "muted" },
      t("数据来源：MetaCubeX/meta-rules-dat 国家库与 MaxMind GeoLite2 ASN 库。"),
    ),
  );
}

// ---- Module 3A: Testing -> Speed Defaults + Instant-Save Grouped Targets ---

function buildTestingTargetsSubtab(settingsData, opts = {}) {
  const speed = settingsData.speed || {};
  let targets = (settingsData.targets || []).map((x) => ({ ...x }));
  const presets = settingsData.target_presets || [];
  const listBox = el("div", { class: "flow" });

  // Global speed defaults panel
  const speedForm = form(
    async (d) => {
      const payload = speedPayload(d);
      await put("/v1/admin/settings/speed", payload);
      settingsData.speed = { ...speed, ...payload };
      show(t("测速参数已保存，新建任务立即生效。"));
    },
    speedFields(speed, {
      default: (k) => (k.startsWith("max") ? t("不限") : "15"),
    }),
    note(
      t("留空表示未设置：默认时长为 15 秒，最大时长不限。每个执行节点可在节点表单中单独覆盖；koipy 兼容入口超过上限时按上限截断。"),
      "plain",
    ),
    el("div", { class: "actions" }, submit(t("保存测速参数"), "primary btn-sm", "save")),
  );

  // Instant-save targets commit helper: never mutates `targets` before server
  // accepts, so any validation/network error cleanly preserves the saved list.
  async function commitTargets(nextTargets, successMsg) {
    const res = await put("/v1/admin/settings/targets", { targets: nextTargets });
    targets = (Array.isArray(res?.targets) ? res.targets : nextTargets).map((x) => ({
      ...x,
    }));
    settingsData.targets = targets;
    renderList();
    opts.onCount?.(targets.length);
    window.dispatchEvent(new Event("tide-system"));
    if (successMsg) show(successMsg);
    return targets;
  }

  function openTargetModal(idx = -1) {
    const editing = idx >= 0 ? targets[idx] : null;
    openModal({
      title: editing ? t("编辑检测目标") : t("新增检测目标"),
      subtitle: editing
        ? purposeLabel(editing.purpose)
        : t("配置探测地址与可选请求头，提交后立即保存并同步生效。"),
      icon: "target",
      size: "lg",
      guardDirty: true,
      body: (modal) => {
        const purposeSel = select(
          "purpose",
          PURPOSE_OPTIONS.map(([k, l]) => [k, t(l)]),
          editing?.purpose || "latency",
        );
        const serviceSel = select("service", SERVICE_OPTIONS, editing?.service || "netflix");
        const serviceField = field(t("目标服务"), serviceSel);
        const urlInput = input("url", "text", editing?.url || "", {
          required: true,
          placeholder: "https://www.gstatic.com/generate_204",
          spellcheck: "false",
        });
        const sizeMiBInput = input(
          "size_mib",
          "number",
          editing?.size_bytes ? Number((editing.size_bytes / 1048576).toFixed(2)) : "",
          {
            min: 0,
            step: "any",
            placeholder: t("留空或 0 表示按指定时长持续测速"),
          },
        );
        const sizeField = field(
          t("测速字节上限（MiB，可选）"),
          sizeMiBInput,
          t("留空或填 0 将按指定测速时长持续循环传输，避免高速节点提前结束。"),
        );
        const matchInput = input("match", "text", editing?.match || "", {
          placeholder: t("可选：回显匹配规则"),
        });
        const headerArea = el(
          "textarea",
          {
            name: "http_header",
            rows: 3,
            class: "code",
            spellcheck: "false",
            placeholder: "Accept: application/json\nUser-Agent: Mozilla/5.0",
          },
          editing?.http_header || "",
        );
        const testResultHost = el("div", { class: "flow" });

        const syncVisibility = () => {
          const p = purposeSel.value;
          const isService = p === "service";
          const isBw = ["download", "upload"].includes(p);
          serviceField.hidden = !isService;
          serviceSel.disabled = !isService;
          sizeField.hidden = !isBw;
          sizeMiBInput.disabled = !isBw;
        };
        purposeSel.addEventListener("change", syncVisibility);
        syncVisibility();

        const editorForm = form(
          async (d) => {
            const entry = buildTargetSpecFromForm(d, editing?.item_id || "");
            const next = targets.map((x) => ({ ...x }));
            if (idx >= 0 && idx < next.length) {
              next[idx] = entry;
            } else {
              next.push(entry);
            }
            await commitTargets(
              next,
              editing ? t("检测目标已更新并即时生效。") : t("检测目标已添加并即时生效。"),
            );
            modal.close(true);
          },
          el(
            "div",
            { class: "field-grid" },
            field(t("检测用途"), purposeSel),
            serviceField,
          ),
          field(t("探测 URL"), urlInput),
          sizeField,
          field(t("匹配规则（可选）"), matchInput),
          field(
            t("附加请求头（可选，支持多行 Name: Value）"),
            headerArea,
            t("每行一条 Name: Value，支持多行附加请求头。"),
          ),
          testResultHost,
        );
        editorForm.id = modal.formId;
        modal.__runTargetTest = async () => {
          let spec;
          try {
            spec = buildTargetSpecFromForm(new FormData(editorForm), editing?.item_id || "");
          } catch (err) {
            testResultHost.replaceChildren(note(errorText(err), "bad"));
            return;
          }
          testResultHost.replaceChildren(note(t("正在测试目标连通性…"), "plain"));
          try {
            const res = await post("/v1/admin/settings/targets/test", spec);
            if (res.ok) {
              const statusPart = res.status_code ? `HTTP ${res.status_code} · ` : "";
              testResultHost.replaceChildren(
                note(
                  t("连通正常 · {0}耗时 {1} ms", statusPart, res.latency_ms ?? 0),
                  "ok",
                ),
              );
            } else {
              const detail =
                res.error || (res.status_code ? "HTTP " + res.status_code : t("请求失败"));
              testResultHost.replaceChildren(
                note(
                  t("连通失败：{0}（耗时 {1} ms）", detail, res.latency_ms ?? 0),
                  "bad",
                ),
              );
            }
          } catch (err) {
            testResultHost.replaceChildren(
              note(t("连通测试失败：{0}", errorText(err)), "bad"),
            );
          }
        };
        return editorForm;
      },
      footer: (modal) => [
        btn(
          t("测试连通性"),
          () => modal.__runTargetTest?.(),
          "secondary",
          "activity",
        ),
        el(
          "div",
          { class: "actions" },
          btn(t("取消"), () => modal.requestClose("cancel"), "ghost"),
          modalSubmitBtn(
            modal.formId,
            editing ? t("保存并生效") : t("添加并生效"),
            "check",
          ),
        ),
      ],
    });
  }

  async function applyPresetTargets(presetTargets) {
    const key = (x) =>
      [x.purpose || "", x.service || "", x.item_id || "", x.url || ""].join("|");
    const existing = new Set(targets.map(key));
    const next = targets.map((x) => ({ ...x }));
    let added = 0;
    for (const item of presetTargets) {
      if (!existing.has(key(item))) {
        next.push({ ...item });
        existing.add(key(item));
        added++;
      }
    }
    if (!added) {
      show(t("该模板中的目标已全部在列表中。"));
      return 0;
    }
    await commitTargets(next, t("已套用并即时保存 {0} 个推荐目标。", added));
    return added;
  }

  function openPresetsModal() {
    openModal({
      title: t("推荐检测目标模板库"),
      subtitle: t("套用后立即保存并热同步至本机执行器，无需重启服务。"),
      icon: "spark",
      size: "lg",
      guardDirty: false,
      body: () => {
        const host = el("div", { class: "preset-list" });
        const key = (x) =>
          [x.purpose || "", x.service || "", x.item_id || "", x.url || ""].join("|");
        function paintPresets() {
          const existing = new Set(targets.map(key));
          host.replaceChildren(
            ...presets.map((p) => {
              const items = p.targets || [];
              const missing = items.filter((item) => !existing.has(key(item))).length;
              return el(
                "div",
                { class: "preset-card" },
                el(
                  "div",
                  { class: "preset-head" },
                  el(
                    "div",
                    { class: "preset-copy" },
                    el("strong", {}, t(p.name)),
                    el("small", { class: "muted" }, t(p.description)),
                  ),
                  btn(
                    missing > 0 ? t("套用并保存") : t("已全部包含"),
                    async () => {
                      await applyPresetTargets(items);
                      paintPresets();
                    },
                    missing > 0 ? "secondary btn-sm" : "ghost btn-sm",
                    missing > 0 ? "plus" : "check",
                  ),
                ),
                el(
                  "details",
                  { class: "preset-urls" },
                  el("summary", {}, t("查看包含的探测地址") + " · " + items.length),
                  el(
                    "ul",
                    { class: "url-preview-list" },
                    items.map((item) =>
                      el(
                        "li",
                        {},
                        el(
                          "span",
                          { class: "chip" + (existing.has(key(item)) ? " ok" : "") },
                          item.service ? serviceLabel(item.service) : purposeLabel(item.purpose),
                        ),
                        el("code", {}, item.url),
                      ),
                    ),
                  ),
                ),
              );
            }),
          );
        }
        paintPresets();
        return host;
      },
      footer: (modal) => [
        el("span"),
        el(
          "div",
          { class: "actions" },
          presets.length > 0 &&
            btn(
              t("一键填入全部推荐"),
              async () => {
                await applyPresetTargets(presets.flatMap((p) => p.targets || []));
                modal.close(true);
              },
              "primary",
              "zap",
            ),
          btn(t("关闭"), () => modal.close(true), "ghost"),
        ),
      ],
    });
  }

  function openTargetJsonModal() {
    openModal({
      title: t("检测目标 JSON 批量管理"),
      subtitle: t("支持导出备份或以 JSON 数组替换全部检测目标，提交后立即保存生效。"),
      icon: "code",
      size: "lg",
      guardDirty: true,
      body: (modal) => {
        const jsonArea = el(
          "textarea",
          {
            name: "targets_json",
            class: "code",
            rows: 12,
            spellcheck: false,
            placeholder:
              '[{"purpose":"latency","url":"https://www.gstatic.com/generate_204"}]',
          },
          JSON.stringify(targets, null, 2),
        );
        const f = form(
          async (d) => {
            let parsed;
            try {
              parsed = JSON.parse(String(d.get("targets_json") || "").trim() || "[]");
            } catch {
              throw Error(t("检测目标需为 JSON 数组。"));
            }
            if (!Array.isArray(parsed)) throw Error(t("检测目标需为 JSON 数组。"));
            await commitTargets(
              parsed,
              t("已从 JSON 保存并同步 {0} 个检测目标。", parsed.length),
            );
            modal.close(true);
          },
          el(
            "div",
            { class: "actions" },
            btn(
              t("复制 JSON"),
              () => copyText(jsonArea.value, t("已复制检测目标 JSON。")),
              "secondary btn-sm",
              "copy",
            ),
          ),
          jsonArea,
        );
        f.id = modal.formId;
        return f;
      },
      footer: (modal) => [
        el("span"),
        el(
          "div",
          { class: "actions" },
          btn(t("取消"), () => modal.requestClose("cancel"), "ghost"),
          modalSubmitBtn(modal.formId, t("保存并替换目标"), "save"),
        ),
      ],
    });
  }

  function renderTargetRow(item, idx) {
    const hdrCount = headerLineCount(item.http_header);
    const isBandwidth = ["download", "upload"].includes(item.purpose);
    return el(
      "div",
      { class: "list-row target-row" },
      el(
        "div",
        {},
        chipIcon("target", "info"),
        el(
          "div",
          { class: "row-text" },
          el(
            "span",
            { class: "target-title-line" },
            el("strong", {}, purposeLabel(item.purpose)),
            item.service && el("span", { class: "chip" }, serviceLabel(item.service)),
            item.size_bytes > 0
              ? el(
                  "span",
                  { class: "chip" },
                  Math.round((item.size_bytes / 1048576) * 10) / 10 + " MiB",
                )
              : isBandwidth && el("span", { class: "chip info" }, t("按时长持续")),
            hdrCount > 0 && el("span", { class: "chip" }, t("{0} 条请求头", hdrCount)),
          ),
          el("small", { class: "mono" }, item.url),
        ),
      ),
      el(
        "div",
        { class: "actions" },
        btn(t("编辑"), () => openTargetModal(idx), "ghost btn-sm", "edit"),
        btn(
          t("移除"),
          async () => {
            if (
              !(await confirmDialog({
                title: t("移除检测目标"),
                message: t(
                  "确定移除「{0}」目标并立即同步生效？",
                  item.service
                    ? `${purposeLabel(item.purpose)} · ${serviceLabel(item.service)}`
                    : purposeLabel(item.purpose),
                ),
                confirmText: t("确认移除"),
                danger: true,
              }))
            )
              return;
            const next = targets.filter((_, i) => i !== idx).map((x) => ({ ...x }));
            await commitTargets(next, t("检测目标已移除并即时生效。"));
          },
          "ghost btn-sm",
          "trash",
        ),
      ),
    );
  }

  function renderList() {
    if (!targets.length) {
      listBox.replaceChildren(
        empty(
          t("尚未配置检测目标，可打开推荐模板库一键填入，或点击「新增目标」手动添加。"),
          presets.length > 0 &&
            btn(t("推荐模板库"), openPresetsModal, "primary btn-sm", "spark"),
          btn(t("新增目标"), () => openTargetModal(-1), "secondary btn-sm", "plus"),
        ),
      );
      return;
    }

    const grouped = TARGET_GROUPS.map((g) => ({
      ...g,
      items: [],
    }));
    const otherItems = [];
    targets.forEach((item, idx) => {
      const hit = grouped.find((g) => g.purposes.includes(item.purpose));
      if (hit) hit.items.push({ item, idx });
      else otherItems.push({ item, idx });
    });
    if (otherItems.length) {
      grouped.push({
        id: "other",
        title: "其他检测目标",
        icon: "target",
        items: otherItems,
      });
    }

    listBox.replaceChildren(
      ...grouped
        .filter((g) => g.items.length > 0)
        .map((g) =>
          el(
            "div",
            { class: "target-group-card" },
            el(
              "div",
              { class: "target-group-head" },
              el("h3", {}, icon(g.icon), t(g.title)),
              el("span", { class: "chip" }, g.items.length),
            ),
            el(
              "div",
              { class: "list" },
              g.items.map(({ item, idx }) => renderTargetRow(item, idx)),
            ),
          ),
        ),
    );
  }

  renderList();

  return [
    buildTaskLimitPanel(settingsData),
    panel(
      null,
      sectionHead(
        [t("全局测速时长"), "activity"],
        t("设置测速下载 / 上传时长的全局默认值与上限，保存后对新建任务立即生效。"),
      ),
      speedForm,
    ),
    buildGeoStatusPanel(settingsData),
    panel(
      null,
      sectionHead(
        [t("检测目标"), "target"],
        t("按业务类别管理探测地址，新增、编辑、移除或套用模板均即时保存并同步至执行节点。"),
        presets.length > 0 &&
          btn(t("推荐模板库"), openPresetsModal, "secondary btn-sm", "spark"),
        btn(t("JSON 批量管理"), openTargetJsonModal, "ghost btn-sm", "code"),
        btn(t("新增目标"), () => openTargetModal(-1), "primary btn-sm", "plus"),
      ),
      note(AGENT_TARGETS_NOTE(), "plain"),
      listBox,
    ),
  ];
}

// ---- Module 3B: Testing -> Custom Probes & 3-Tab Studio Modal --------------

function parseStatusCodes(raw) {
  return String(raw || "")
    .split(/[,，\s]+/)
    .map((s) => s.trim())
    .filter(Boolean)
    .map((s) => {
      const n = Number(s);
      if (!Number.isInteger(n) || n < 100 || n > 599)
        throw Error(t("状态码须为 100–599 之间的整数（无效值：{0}）。", s));
      return n;
    });
}

function parseHeadersText(raw) {
  const out = {};
  for (const line of String(raw || "").split(/\r?\n/)) {
    const trimmed = line.trim();
    if (!trimmed) continue;
    const idx = trimmed.indexOf(":");
    if (idx <= 0)
      throw Error(t("请求头格式须为 Name: Value（问题行：{0}）。", trimmed));
    const k = trimmed.slice(0, idx).trim();
    const v = trimmed.slice(idx + 1).trim();
    if (!k) throw Error(t("请求头名称不能为空。"));
    out[k] = v;
  }
  return Object.keys(out).length ? out : undefined;
}

function formatHeadersText(headers) {
  if (!headers || typeof headers !== "object") return "";
  return Object.entries(headers)
    .map(([k, v]) => `${k}: ${v}`)
    .join("\n");
}

function validateProbeRegex(pattern, fieldName, { requireCapture = false } = {}) {
  const s = String(pattern || "").trim();
  if (!s) return;
  // Normalize Go RE2 inline flags like (?i) or (?s:...) before JS syntax precheck.
  const jsSafe = s
    .replace(/\(\?[imsU-]+\)/g, "")
    .replace(/\(\?[imsU-]+:/g, "(?:");
  let re;
  try {
    re = new RegExp(jsSafe);
  } catch (err) {
    throw Error(t("{0} 正则语法无效：{1}", fieldName, err.message));
  }
  if (requireCapture) {
    try {
      const probe = new RegExp(jsSafe + "|");
      if ((probe.exec("")?.length || 1) <= 1) {
        throw Error(
          t("{0} 须至少包含一个正则捕获组，例如 \"country\":\"([A-Z]{2})\"。", fieldName),
        );
      }
    } catch (err) {
      if (err instanceof Error && err.message.includes(fieldName)) throw err;
    }
  }
  return re;
}

function buildProbesTab(settingsData, bs, opts = {}) {
  let probes = (settingsData.custom_probes || []).map((p) => ({ ...p }));
  const packs = settingsData.probe_preset_packs || [];
  let searchTerm = "";
  let statusFilter = "all"; // all | enabled | disabled
  let lastTestBackend = "";
  let lastTestNode = "";

  const listHost = el("div", { class: "flow" });
  const filterBar = el("div", { class: "toolbar" });
  const probeSearch = input("probe-search", "search", "", {
    placeholder: t("按名称、ID 或 URL 筛选已配置规则…"),
  });
  probeSearch.addEventListener("input", () => {
    searchTerm = probeSearch.value;
    renderList();
  });

  const filterPills = [
    ["all", t("全部")],
    ["enabled", t("已启用")],
    ["disabled", t("已停用")],
  ].map(([k, label]) =>
    el(
      "button",
      {
        type: "button",
        class: "filter-pill",
        "data-filter": k,
        "aria-pressed": String(k === statusFilter),
        onclick: () => {
          statusFilter = k;
          for (const pill of filterPills) {
            pill.setAttribute("aria-pressed", String(pill.dataset.filter === statusFilter));
          }
          renderList();
        },
      },
      label,
    ),
  );
  filterBar.append(
    el("div", { class: "item-search-bar" }, probeSearch),
    el("div", { class: "filter-pills" }, filterPills),
  );

  function syncProbes(nextList) {
    probes = (nextList || []).map((x) => ({ ...x }));
    settingsData.custom_probes = probes;
    opts.onCount?.(probes.length);
    renderList();
  }

  const eligibleBackends = (bs || []).filter(
    (b) => b.state !== "offline" && b.kind !== "miaospeed",
  );

  function buildTestControls() {
    const backendSel = select(
      "test_backend",
      [
        ["", t("控制端直连试测（不经代理节点）")],
        ...eligibleBackends.map((b) => [
          b.id,
          (b.name || b.id) +
            " (" +
            (b.kind === "local" ? t("本机") : b.kind === "agent" ? t("反向") : t("远端")) +
            ")",
        ]),
      ],
      lastTestBackend,
    );
    const nodeArea = el(
      "textarea",
      {
        name: "test_node",
        rows: 2,
        class: "code",
        spellcheck: "false",
        placeholder: t("可选：粘贴一条代理分享链接或单节点 YAML（选非本机节点时必填）"),
      },
      lastTestNode,
    );
    backendSel.addEventListener("change", () => {
      lastTestBackend = backendSel.value;
    });
    nodeArea.addEventListener("input", () => {
      lastTestNode = nodeArea.value;
    });
    return { backendSel, nodeArea };
  }

  function readProbeFromForm(formEl) {
    const d = new FormData(formEl);
    const fail = (message, tab = "basic", tier = "") => {
      const err = Error(message);
      err.studioTab = tab;
      err.studioTier = tier;
      throw err;
    };
    const id = val(d, "id").toLowerCase();
    const name = val(d, "name");
    const url = val(d, "url");
    if (!/^[a-z0-9][a-z0-9_-]{0,31}$/.test(id)) {
      fail(
        t("规则 ID 须以小写字母或数字开头，仅含小写字母、数字、_ 或 -（最长 32 位）。"),
        "basic",
      );
    }
    if (!name) fail(t("请填写规则显示名称。"), "basic");
    if (!/^https?:\/\/\S+$/i.test(url)) {
      fail(t("探测 URL 须以 http:// 或 https:// 开头。"), "basic");
    }
    const timeout = Number(d.get("timeout_seconds") || 8);
    if (!Number.isInteger(timeout) || timeout < 1 || timeout > 30) {
      fail(t("超时时间须为 1–30 秒之间的整数。"), "basic");
    }
    let headers;
    try {
      headers = parseHeadersText(d.get("headers"));
    } catch (err) {
      fail(err.message, "basic");
    }
    const buildTier = (prefix) => {
      const tier = {};
      try {
        const codes = parseStatusCodes(d.get(prefix + "_codes"));
        if (codes.length) tier.status_codes = codes;
        const bodyRegex = val(d, prefix + "_body_regex");
        if (bodyRegex) {
          validateProbeRegex(bodyRegex, `${prefix}.body_regex`);
          tier.body_regex = bodyRegex;
        }
        const headerRegex = val(d, prefix + "_header_regex");
        if (headerRegex) {
          validateProbeRegex(headerRegex, `${prefix}.header_regex`);
          tier.header_regex = headerRegex;
        }
        const urlRegex = val(d, prefix + "_url_regex");
        if (urlRegex) {
          validateProbeRegex(urlRegex, `${prefix}.url_regex`);
          tier.url_regex = urlRegex;
        }
      } catch (err) {
        fail(err.message, "rules", prefix);
      }
      return tier;
    };
    const restricted = buildTier("restricted");
    const full = buildTier("full");
    const partial = buildTier("partial");
    const hasAny =
      Object.keys(restricted).length > 0 ||
      Object.keys(full).length > 0 ||
      Object.keys(partial).length > 0;
    if (!hasAny) {
      fail(t("请至少在「完整解锁」「地区受限」或「部分解锁」中配置一项判定条件。"), "rules", "full");
    }
    const body = String(d.get("body") || "");
    const followRedirects = d.has("follow_redirects");
    const regionRegex = val(d, "region_regex");
    const regionSource = val(d, "region_source") || "body";
    const payload = {
      id,
      name,
      description: val(d, "description"),
      enabled: d.has("enabled"),
      order: Number(d.get("order") || 0),
      url,
      method: val(d, "method") || "GET",
      follow_redirects: followRedirects,
      timeout_seconds: timeout,
      restricted,
      full,
      partial,
      partial_label: val(d, "partial_label"),
    };
    if (headers) payload.headers = headers;
    if (body) payload.body = body;
    if (regionRegex) {
      try {
        validateProbeRegex(regionRegex, "region_regex", { requireCapture: true });
      } catch (err) {
        fail(err.message, "rules");
      }
      payload.region_regex = regionRegex;
      payload.region_source = regionSource;
    }
    return payload;
  }

  const liveTestSeq = new WeakMap();
  async function runLiveTest(probeObj, resultHost, backendID, nodeText) {
    const seq = (liveTestSeq.get(resultHost) || 0) + 1;
    liveTestSeq.set(resultHost, seq);
    resultHost.replaceChildren(note(t("正在执行在线试测…"), "plain"));
    try {
      const req = { probe: probeObj };
      if (backendID) req.backend_id = backendID;
      if (nodeText) req.node = { kind: "auto", value: nodeText };
      const res = await post("/v1/admin/probes/test", req);
      if (liveTestSeq.get(resultHost) !== seq || !resultHost.isConnected) return;
      const toneCls =
        res.status === "success"
          ? "ok"
          : res.status === "partial" || res.status === "restricted"
            ? "warn"
            : res.status === "failed" || res.status === "timeout"
              ? "bad"
              : "info";
      resultHost.replaceChildren(
        el(
          "div",
          { class: "probe-test-result" },
          el(
            "div",
            { class: "probe-test-meta" },
            el("span", { class: "badge " + toneCls }, res.summary || res.status),
            res.region && el("span", { class: "chip ok" }, t("识别地区：") + res.region),
            res.http_status > 0 && el("span", { class: "chip" }, "HTTP " + res.http_status),
            res.matched_rule &&
              el("span", { class: "chip info" }, t("命中规则：") + res.matched_rule),
            el("span", { class: "chip" }, (res.duration_ms ?? 0) + " ms"),
          ),
          res.final_url &&
            el("small", { class: "mono muted" }, t("最终 URL：") + res.final_url),
          res.message && note(res.message, toneCls === "ok" ? "plain" : "warn"),
          res.body_snippet && el("pre", { class: "probe-snippet" }, res.body_snippet),
        ),
      );
      resultHost.scrollIntoView({ behavior: "smooth", block: "nearest" });
    } catch (err) {
      if (liveTestSeq.get(resultHost) !== seq) return;
      if (err.name === "AbortError") {
        if (resultHost.isConnected) resultHost.replaceChildren();
        return;
      }
      if (resultHost.isConnected) {
        resultHost.replaceChildren(note(t("试测失败：{0}", errorText(err)), "bad"));
      }
      show(errorText(err), true);
    }
  }

  function cloneProbe(src) {
    const existing = new Set(probes.map((x) => x.id));
    const rawBase = String(src.id || "probe")
      .toLowerCase()
      .replace(/[^a-z0-9_-]/g, "")
      .replace(/^[^a-z0-9]+/, "");
    const base = (rawBase || "probe").slice(0, 24);
    let nextID = `${base}_copy`.slice(0, 32);
    let n = 2;
    while (existing.has(nextID)) {
      const suffix = `_copy${n++}`;
      nextID = base.slice(0, Math.max(1, 32 - suffix.length)) + suffix;
    }
    const copy = JSON.parse(JSON.stringify(src));
    copy.id = nextID;
    const suffixLabel = ` (${t("副本")})`;
    const baseName = String(src.name || src.id || "").slice(
      0,
      Math.max(1, 64 - suffixLabel.length),
    );
    copy.name = baseName + suffixLabel;
    copy.order = (probes.length + 1) * 10;
    return copy;
  }

  function openProbeTestModal(probeObj) {
    openModal({
      title: t("在线试测：{0}", probeObj.name || probeObj.id),
      subtitle: `service.custom.${probeObj.id} · ${probeObj.url}`,
      icon: "play",
      size: "lg",
      guardDirty: false,
      body: (modal) => {
        const { backendSel, nodeArea } = buildTestControls();
        const resultHost = el("div", { class: "flow" });
        const trigger = () =>
          runLiveTest(probeObj, resultHost, backendSel.value, nodeArea.value.trim());
        modal.__retest = trigger;
        trigger();
        return el(
          "div",
          { class: "flow" },
          el(
            "div",
            { class: "field-grid" },
            field(t("试测执行位置"), backendSel),
            field(t("示例节点（可选）"), nodeArea),
          ),
          resultHost,
        );
      },
      footer: (modal) => [
        el("span"),
        el(
          "div",
          { class: "actions" },
          btn(t("关闭"), () => modal.close(true), "ghost"),
          btn(t("重新试测"), () => modal.__retest?.(), "primary", "play"),
        ),
      ],
    });
  }

  function openProbeModal(editing = null, { isNew = false } = {}) {
    const isEdit = Boolean(editing) && !isNew;
    const p = editing || {
      enabled: true,
      method: "GET",
      timeout_seconds: 8,
      follow_redirects: true,
      region_source: "body",
      order: (probes.length + 1) * 10,
    };

    let formElRef = null;
    let enabledHiddenInput = null;
    let switchStudioTabRef = null;
    let runStudioTestRef = null;

    const headerSwitch = toggleSwitch("enabled_header", t("启用此规则"), p.enabled !== false, {
      compact: true,
      onChange: (checked) => {
        if (enabledHiddenInput) enabledHiddenInput.checked = checked;
        if (formElRef) formElRef.dataset.dirty = "true";
      },
    });

    openModal({
      title: isEdit
        ? t("编辑自定义探测规则")
        : isNew
          ? t("克隆并新建探测规则")
          : t("新建自定义探测规则"),
      subtitle: isEdit
        ? `service.custom.${p.id}`
        : t("按步骤配置探测请求、分级判定规则与地区提取，并可随时在线试测。"),
      icon: "flask",
      size: "xl",
      guardDirty: true,
      headerExtra: headerSwitch,
      body: (modal) => {
        let activeTab = "basic";
        let activeTier = "full";
        const { backendSel, nodeArea } = buildTestControls();
        const modalTestResultHost = el("div", { class: "flow" });

        enabledHiddenInput = el("input", {
          type: "checkbox",
          name: "enabled",
          value: "1",
          checked: p.enabled !== false,
          hidden: true,
        });

        const methodSel = select(
          "method",
          [
            ["GET", "GET"],
            ["HEAD", "HEAD"],
            ["POST", "POST"],
          ],
          p.method || "GET",
        );
        const urlInput = input("url", "url", p.url || "", {
          required: true,
          placeholder: "https://example.com/api/region",
          spellcheck: "false",
        });
        const headersArea = el(
          "textarea",
          {
            name: "headers",
            rows: 3,
            class: "code",
            spellcheck: "false",
            placeholder: "Accept: application/json\nOrigin: https://example.com",
          },
          formatHeadersText(p.headers),
        );
        const bodyArea = el(
          "textarea",
          {
            name: "body",
            rows: 3,
            class: "code",
            spellcheck: "false",
            placeholder: '{"region":"check"}',
          },
          p.body || "",
        );
        const reqExtraSummary = el("span", {});
        const reqExtraFold = el(
          "details",
          { class: "fold-card" },
          el("summary", {}, reqExtraSummary),
          el(
            "div",
            { class: "field-grid" },
            field(t("自定义请求头（可选，每行一条 Name: Value）"), headersArea),
            field(t("请求体 Body（可选，POST 时常用）"), bodyArea),
          ),
        );
        const syncReqExtraSummary = () => {
          const hCount = headerLineCount(headersArea.value);
          const hasBody = Boolean(bodyArea.value.trim());
          const parts = [];
          if (hCount > 0) parts.push(t("{0} 条请求头", hCount));
          if (hasBody) parts.push(t("已填请求体"));
          reqExtraSummary.textContent = parts.length
            ? t("请求头与请求体（{0}）", parts.join(" · "))
            : t("请求头与请求体（可选）");
        };
        headersArea.addEventListener("input", syncReqExtraSummary);
        bodyArea.addEventListener("input", syncReqExtraSummary);
        methodSel.addEventListener("change", () => {
          if (methodSel.value === "POST") reqExtraFold.open = true;
        });
        if (
          (p.method || "GET") === "POST" ||
          headerLineCount(formatHeadersText(p.headers)) > 0 ||
          Boolean(p.body)
        ) {
          reqExtraFold.open = true;
        }
        syncReqExtraSummary();

        // Studio Pane 1: Basic & Request
        const basicPane = el(
          "div",
          { class: "studio-pane", "data-studio-pane": "basic" },
          el(
            "div",
            { class: "studio-url-row" },
            field(t("HTTP 方法"), methodSel),
            field(t("探测目标 URL"), urlInput),
          ),
          el(
            "div",
            { class: "field-grid" },
            field(
              t("规则唯一 ID"),
              input("id", "text", p.id || "", {
                required: true,
                readonly: isEdit ? "readonly" : null,
                pattern: "[a-z0-9][a-z0-9_-]{0,31}",
                placeholder: "my_stream",
                spellcheck: "false",
              }),
              t("将注册为 service.custom.<id>"),
            ),
            field(
              t("显示名称"),
              input("name", "text", p.name || "", {
                required: true,
                maxlength: 64,
                placeholder: t("例如：Prime Video"),
              }),
            ),
            field(
              t("超时（秒）"),
              input("timeout_seconds", "number", p.timeout_seconds || 8, {
                min: 1,
                max: 30,
                step: 1,
              }),
            ),
            field(
              t("排序权重"),
              input("order", "number", p.order || 0, { step: 1 }),
            ),
          ),
          field(
            t("说明（可选）"),
            input("description", "text", p.description || "", {
              placeholder: t("简述该规则的探测原理与解锁特征"),
            }),
          ),
          toggleSwitch(
            "follow_redirects",
            t("跟随 HTTP 重定向"),
            p.follow_redirects !== false,
            {
              description: t("开启后自动追踪 301/302 跳转并检查最终响应；关闭则检查首次跳转响应。"),
            },
          ),
          reqExtraFold,
        );

        // Studio Pane 2: Match Tiers & Region Extraction
        const tierDefs = [
          {
            id: "full",
            label: t("完整解锁 (Full)"),
            cls: "tier-full",
            tier: p.full,
            extraURL: p.full_url_regex,
          },
          {
            id: "restricted",
            label: t("地区受限 (Restricted)"),
            cls: "tier-restricted",
            tier: p.restricted,
            extraURL: p.restricted_url_regex,
          },
          {
            id: "partial",
            label: t("部分解锁 (Partial)"),
            cls: "tier-partial",
            tier: p.partial,
            extraURL: p.partial_url_regex,
          },
        ];

        const tierPanels = new Map();
        const tierButtons = new Map();
        const tierCountBadges = new Map();
        const rulesTabCount = el("span", { class: "studio-tab-count" }, "0");

        function countTierRules(prefix) {
          const panelNode = tierPanels.get(prefix);
          if (!panelNode) return 0;
          let count = 0;
          for (const suffix of ["_codes", "_body_regex", "_header_regex", "_url_regex"]) {
            const ctrl = panelNode.querySelector(`[name="${prefix + suffix}"]`);
            if (ctrl && ctrl.value.trim()) count++;
          }
          return count;
        }

        function syncRuleCounts() {
          let total = 0;
          for (const def of tierDefs) {
            const n = countTierRules(def.id);
            total += n;
            const b = tierCountBadges.get(def.id);
            if (b) {
              b.textContent = String(n);
              b.hidden = n === 0;
            }
          }
          rulesTabCount.textContent = String(total);
        }

        function selectTier(tierID) {
          activeTier = tierID;
          for (const [id, button] of tierButtons) {
            const on = id === tierID;
            button.classList.toggle("is-selected", on);
            button.setAttribute("aria-selected", String(on));
          }
          for (const [id, panelNode] of tierPanels) {
            panelNode.hidden = id !== tierID;
          }
        }

        const tierSwitcher = el(
          "div",
          { class: "studio-tier-switcher", role: "tablist", "aria-label": t("解锁判定档位") },
          tierDefs.map((def) => {
            const countBadge = el("span", { class: "studio-tab-count", hidden: true }, "0");
            tierCountBadges.set(def.id, countBadge);
            const b = el(
              "button",
              {
                type: "button",
                role: "tab",
                class: "studio-tier-btn " + def.cls,
                "aria-selected": String(def.id === activeTier),
                onclick: () => selectTier(def.id),
              },
              el("span", {}, def.label),
              countBadge,
            );
            tierButtons.set(def.id, b);
            return b;
          }),
        );

        const tierPanelNodes = tierDefs.map((def) => {
          const tObj = def.tier || {};
          const urlReg = tObj.url_regex || def.extraURL || "";
          const panelNode = el(
            "div",
            {
              class: "studio-tier-panel " + def.cls,
              hidden: def.id !== activeTier,
              oninput: syncRuleCounts,
              onchange: syncRuleCounts,
            },
            el(
              "div",
              { class: "field-grid" },
              field(
                t("HTTP 状态码"),
                input(def.id + "_codes", "text", (tObj.status_codes || []).join(", "), {
                  placeholder: t("例如：200, 204"),
                }),
              ),
              def.id === "partial" &&
                field(
                  t("部分解锁标签（可选）"),
                  input("partial_label", "text", p.partial_label || "", {
                    maxlength: 24,
                    placeholder: t("例如：仅自制 / 仅大陆"),
                  }),
                ),
            ),
            field(
              t("响应体正则 (Body Regex)"),
              input(def.id + "_body_regex", "text", tObj.body_regex || "", {
                class: "code",
                spellcheck: "false",
                placeholder: t("可选：正则匹配响应正文"),
              }),
            ),
            el(
              "div",
              { class: "field-grid" },
              field(
                t("响应头正则 (Header Regex)"),
                input(def.id + "_header_regex", "text", tObj.header_regex || "", {
                  class: "code",
                  spellcheck: "false",
                  placeholder: t("可选：正则匹配响应头"),
                }),
              ),
              field(
                t("最终 URL 正则 (URL Regex)"),
                input(def.id + "_url_regex", "text", urlReg, {
                  class: "code",
                  spellcheck: "false",
                  placeholder: t("可选：正则匹配跳转后地址"),
                }),
              ),
            ),
          );
          tierPanels.set(def.id, panelNode);
          return panelNode;
        });

        // Pick first tier that already has rules when editing an existing probe.
        if (isEdit || isNew) {
          const firstPopulated = tierDefs.find((d) => countTierRules(d.id) > 0);
          if (firstPopulated) activeTier = firstPopulated.id;
        }
        selectTier(activeTier);
        syncRuleCounts();

        const rulesPane = el(
          "div",
          { class: "studio-pane", "data-studio-pane": "rules", hidden: true },
          note(
            t("判定优先级：节点错误/超时 → 1. 地区受限 → 2. 完整解锁 → 3. 部分解锁 → 429/风控 → 未知。同一档位内所有非空条件须同时命中。"),
            "plain",
          ),
          tierSwitcher,
          ...tierPanelNodes,
          el(
            "div",
            { class: "panel" },
            el("h3", { class: "sub-heading" }, t("地区代码提取（可选）")),
            el(
              "div",
              { class: "field-grid" },
              field(
                t("地区代码提取正则（须含捕获组）"),
                input("region_regex", "text", p.region_regex || "", {
                  class: "code",
                  spellcheck: "false",
                  placeholder: '"countryCode"\\s*:\\s*"([A-Z]{2})"',
                }),
              ),
              field(
                t("地区提取来源"),
                select(
                  "region_source",
                  [
                    ["body", t("响应正文 (body)")],
                    ["header", t("响应头 (header)")],
                    ["url", t("最终跳转 URL (url)")],
                  ],
                  p.region_source || "body",
                ),
              ),
            ),
          ),
        );

        // Studio Pane 3: Dedicated Live Test Panel
        const runStudioTest = async () => {
          let probeObj;
          try {
            probeObj = readProbeFromForm(f);
          } catch (err) {
            modalTestResultHost.replaceChildren(note(errorText(err), "bad"));
            return;
          }
          await runLiveTest(
            probeObj,
            modalTestResultHost,
            backendSel.value,
            nodeArea.value.trim(),
          );
        };
        runStudioTestRef = runStudioTest;

        const testPane = el(
          "div",
          {
            class: "studio-pane",
            "data-studio-pane": "test",
            "data-dirty-ignore": "true",
            hidden: true,
          },
          el(
            "div",
            { class: "studio-test-panel" },
            sectionHead(
              [t("在线规则试测器"), "play"],
              t("无需先保存，可即时通过控制端直连或在线节点验证匹配结果与地区提取。"),
              btn(t("立即试测当前配置"), runStudioTest, "primary btn-sm", "play"),
            ),
            el(
              "div",
              { class: "field-grid" },
              field(t("试测执行位置"), backendSel),
              field(t("示例节点（可选）"), nodeArea),
            ),
            modalTestResultHost,
          ),
        );

        const studioTabButtons = new Map();
        const studioPanes = new Map([
          ["basic", basicPane],
          ["rules", rulesPane],
          ["test", testPane],
        ]);

        function switchStudioTab(nextTab) {
          activeTab = nextTab;
          for (const [id, button] of studioTabButtons) {
            const on = id === nextTab;
            button.classList.toggle("is-selected", on);
            button.setAttribute("aria-selected", String(on));
          }
          for (const [id, pane] of studioPanes) {
            pane.hidden = id !== nextTab;
          }
        }
        switchStudioTabRef = switchStudioTab;

        const studioTabDefs = [
          { id: "basic", label: t("1. 基础与请求"), icon: "globe" },
          { id: "rules", label: t("2. 判定规则与地区"), icon: "sliders", extra: rulesTabCount },
          { id: "test", label: t("3. 在线试测"), icon: "play" },
        ];
        const studioTabsBar = el(
          "div",
          { class: "studio-tabs", role: "tablist", "aria-label": t("探测规则编辑步骤") },
          studioTabDefs.map((tab) => {
            const b = el(
              "button",
              {
                type: "button",
                role: "tab",
                class: "studio-tab" + (tab.id === activeTab ? " is-selected" : ""),
                "data-studio-tab": tab.id,
                "aria-selected": String(tab.id === activeTab),
                onclick: () => switchStudioTab(tab.id),
              },
              icon(tab.icon),
              el("span", {}, tab.label),
              tab.extra,
            );
            studioTabButtons.set(tab.id, b);
            return b;
          }),
        );

        const f = form(
          async (_d, formEl) => {
            let payload;
            try {
              payload = readProbeFromForm(formEl);
            } catch (err) {
              if (err.studioTab) switchStudioTab(err.studioTab);
              if (err.studioTier) selectTier(err.studioTier);
              throw err;
            }
            if (isEdit) {
              const updated = await put(
                "/v1/admin/probes/" + enc(editing.id),
                payload,
              );
              const next = probes.map((x) => (x.id === updated.id ? updated : x));
              syncProbes(next);
              show(t("自定义探测规则已更新并热同步。"));
            } else {
              const created = await post("/v1/admin/probes", payload);
              const next = [...probes, created];
              syncProbes(next);
              show(t("自定义探测规则已创建并热同步。"));
            }
            modal.close(true);
          },
          enabledHiddenInput,
          studioTabsBar,
          basicPane,
          rulesPane,
          testPane,
        );
        f.noValidate = true;
        f.id = modal.formId;
        formElRef = f;
        return f;
      },
      footer: (modal) => [
        btn(
          t("在线试测"),
          () => {
            switchStudioTabRef?.("test");
            return runStudioTestRef?.();
          },
          "secondary",
          "play",
        ),
        el(
          "div",
          { class: "actions" },
          btn(t("取消"), () => modal.requestClose("cancel"), "ghost"),
          modalSubmitBtn(
            modal.formId,
            isEdit ? t("保存规则修改") : t("创建自定义规则"),
            "save",
          ),
        ),
      ],
    });
  }

  function openPacksModal() {
    const footerSummary = el("small", { class: "muted" });
    const syncFooterSummary = () => {
      footerSummary.textContent = t(
        "共 {0} 个分区预设包 · 当前已配置 {1} 条规则",
        packs.length,
        probes.length,
      );
    };
    syncFooterSummary();

    openModal({
      title: t("分区域流媒体与 AI 解锁预设库"),
      subtitle: t("覆盖全球 13 个分区，可一键启用单个分区或全量预设，启用后支持自由二次编辑。"),
      icon: "spark",
      size: "xl",
      guardDirty: false,
      body: () => {
        const searchPack = input("pack-search", "search", "", {
          placeholder: t("搜索分区或服务名，例如：日本、Netflix、AI…"),
        });
        const packsHost = el("div", { class: "flow" });

        function renderPacks() {
          syncFooterSummary();
          const q = searchPack.value.trim().toLowerCase();
          const existingIDs = new Set(probes.map((p) => p.id));
          const visible = packs.filter((pack) => {
            if (!q) return true;
            const hay = [
              pack.name,
              t(pack.name),
              pack.region,
              pack.region ? t(pack.region) : "",
              pack.description,
              pack.description ? t(pack.description) : "",
              ...(pack.probes || []).map((x) => `${x.id} ${x.name}`),
            ]
              .filter(Boolean)
              .join(" ")
              .toLowerCase();
            return hay.includes(q);
          });

          if (!visible.length) {
            packsHost.replaceChildren(empty(t("没有匹配的区域预设包。")));
            return;
          }

          packsHost.replaceChildren(
            el(
              "div",
              { class: "probe-pack-grid" },
              visible.map((pack) => {
                const total = (pack.probes || []).length;
                const installed = (pack.probes || []).filter((p) =>
                  existingIDs.has(p.id),
                ).length;
                const allAdded = total > 0 && installed === total;
                return el(
                  "div",
                  { class: "probe-pack-card" },
                  el(
                    "div",
                    { class: "flow" },
                    el(
                      "div",
                      { class: "probe-pack-head" },
                      el("strong", {}, t(pack.name)),
                      pack.region && el("span", { class: "chip" }, t(pack.region)),
                    ),
                    pack.description &&
                      el("small", { class: "muted" }, t(pack.description)),
                    el(
                      "details",
                      { class: "preset-urls" },
                      el("summary", {}, t("包含 {0} 项服务", total)),
                      el(
                        "div",
                        { class: "chips" },
                        (pack.probes || []).map((p) =>
                          el(
                            "span",
                            { class: "chip" + (existingIDs.has(p.id) ? " ok" : "") },
                            p.name,
                          ),
                        ),
                      ),
                    ),
                  ),
                  el(
                    "div",
                    { class: "probe-pack-foot" },
                    el(
                      "small",
                      { class: "muted" },
                      installed > 0
                        ? t("已启用 {0} / {1}", installed, total)
                        : t("共 {0} 项", total),
                    ),
                    btn(
                      allAdded ? t("已全部启用") : t("启用此分区"),
                      async () => {
                        const res = await post("/v1/admin/probes/presets", {
                          pack_ids: [pack.id],
                        });
                        syncProbes(res.probes || []);
                        renderPacks();
                        show(
                          res.added > 0
                            ? t(
                                "已启用「{0}」分区，新增 {1} 条探测规则并热同步。",
                                t(pack.name),
                                res.added,
                              )
                            : t("该分区规则均已存在。"),
                        );
                      },
                      allAdded ? "ghost btn-sm" : "secondary btn-sm",
                      allAdded ? "check" : "plus",
                    ),
                  ),
                );
              }),
            ),
          );
        }

        searchPack.addEventListener("input", renderPacks);
        renderPacks();
        return el("div", { class: "flow" }, searchPack, packsHost);
      },
      footer: (modal) => [
        footerSummary,
        el(
          "div",
          { class: "actions" },
          btn(
            t("一键启用全部分区"),
            async () => {
              const res = await post("/v1/admin/probes/presets", { all: true });
              syncProbes(res.probes || []);
              show(
                res.added > 0
                  ? t("已启用全部分区预设，共新增 {0} 条探测规则并热同步。", res.added)
                  : t("全部预设规则均已启用。"),
              );
              modal.close(true);
            },
            "primary",
            "zap",
          ),
          btn(t("关闭"), () => modal.close(true), "ghost"),
        ),
      ],
    });
  }

  function parseProbesJSON(raw) {
    let parsed;
    try {
      parsed = JSON.parse(String(raw || "").trim() || "[]");
    } catch {
      throw Error(t("自定义探测规则 JSON 格式无效。"));
    }
    const list = Array.isArray(parsed) ? parsed : [parsed];
    if (!list.every((item) => item && typeof item === "object" && !Array.isArray(item))) {
      throw Error(t("自定义探测规则需为 JSON 对象数组。"));
    }
    return list;
  }

  function openProbesJsonModal() {
    const initialJson = JSON.stringify(probes, null, 2);
    let dirty = false;

    openModal({
      title: t("自定义探测规则 JSON 导入导出"),
      subtitle: t("支持备份导出、合并导入或全量替换当前自定义探测规则。"),
      icon: "code",
      size: "lg",
      guardDirty: true,
      isDirty: () => dirty,
      body: (modal) => {
        const probeJsonArea = el(
          "textarea",
          {
            class: "code",
            rows: 12,
            spellcheck: false,
            placeholder:
              '[{"id":"my_probe","name":"My Service","url":"https://example.com","full":{"status_codes":[200]}}]',
            oninput: () => {
              dirty = probeJsonArea.value !== initialJson;
            },
          },
          initialJson,
        );
        const errHost = el("div", { class: "flow" });
        modal.__getJsonArea = () => probeJsonArea;
        modal.__setErr = (msg) =>
          errHost.replaceChildren(msg ? note(msg, "bad") : "");
        return el(
          "div",
          { class: "flow" },
          el(
            "div",
            { class: "actions" },
            btn(
              t("复制 JSON"),
              () => copyText(probeJsonArea.value, t("已复制自定义探测规则 JSON。")),
              "secondary btn-sm",
              "copy",
            ),
            btn(
              t("下载 JSON"),
              () => {
                const blob = new Blob([probeJsonArea.value], {
                  type: "application/json;charset=utf-8",
                });
                const url = URL.createObjectURL(blob);
                const a = el("a", { href: url, download: "shione-custom-probes.json" });
                a.click();
                setTimeout(() => URL.revokeObjectURL(url), 1000);
              },
              "secondary btn-sm",
              "download",
            ),
          ),
          probeJsonArea,
          errHost,
        );
      },
      footer: (modal) => [
        btn(
          t("替换全部规则"),
          async () => {
            modal.__setErr?.("");
            let incoming;
            try {
              incoming = parseProbesJSON(modal.__getJsonArea?.().value);
            } catch (err) {
              modal.__setErr?.(errorText(err));
              return;
            }
            if (
              !(await confirmDialog({
                title: t("替换全部自定义探测规则"),
                message: t(
                  "将使用 JSON 中的 {0} 条规则覆盖当前全部自定义探测规则，确认继续？",
                  incoming.length,
                ),
                confirmText: t("确认替换"),
                danger: true,
              }))
            )
              return;
            try {
              const res = await put("/v1/admin/probes", { probes: incoming });
              syncProbes(res.probes || incoming);
              dirty = false;
              show(
                t("已替换并热同步 {0} 条自定义探测规则。", (res.probes || incoming).length),
              );
              modal.close(true);
            } catch (err) {
              modal.__setErr?.(errorText(err));
            }
          },
          "danger",
          "upload",
        ),
        el(
          "div",
          { class: "actions" },
          btn(t("取消"), () => modal.requestClose("cancel"), "ghost"),
          btn(
            t("合并导入"),
            async () => {
              modal.__setErr?.("");
              let incoming;
              try {
                incoming = parseProbesJSON(modal.__getJsonArea?.().value);
                if (!incoming.length) throw Error(t("请先粘贴要导入的规则 JSON。"));
              } catch (err) {
                modal.__setErr?.(errorText(err));
                return;
              }
              const byId = new Map(probes.map((x) => [x.id, x]));
              for (const item of incoming) {
                if (!item.id) {
                  modal.__setErr?.(t("导入的每条规则均须包含 id 字段。"));
                  return;
                }
                byId.set(String(item.id).toLowerCase(), item);
              }
              const merged = [...byId.values()];
              try {
                const res = await put("/v1/admin/probes", { probes: merged });
                syncProbes(res.probes || merged);
                dirty = false;
                show(t("已合并导入 {0} 条自定义探测规则并热同步。", incoming.length));
                modal.close(true);
              } catch (err) {
                modal.__setErr?.(errorText(err));
              }
            },
            "primary",
            "plus",
          ),
        ),
      ],
    });
  }

  async function moveProbe(idx, delta) {
    const target = idx + delta;
    if (target < 0 || target >= probes.length) return;
    const copy = probes.map((p) => ({ ...p }));
    const [item] = copy.splice(idx, 1);
    copy.splice(target, 0, item);
    copy.forEach((p, i) => {
      p.order = (i + 1) * 10;
    });
    const res = await put("/v1/admin/probes", { probes: copy });
    syncProbes(res.probes || copy);
    show(t("探测规则排序已更新。"));
  }

  function renderList() {
    filterBar.hidden = probes.length === 0;
    const q = searchTerm.trim().toLowerCase();
    const filtered = probes
      .map((p, idx) => ({ p, idx }))
      .filter(({ p }) => {
        if (statusFilter === "enabled" && p.enabled === false) return false;
        if (statusFilter === "disabled" && p.enabled !== false) return false;
        if (!q) return true;
        return [p.id, p.name, p.description, p.url]
          .filter(Boolean)
          .join(" ")
          .toLowerCase()
          .includes(q);
      });

    if (!probes.length) {
      listHost.replaceChildren(
        empty(
          t("尚未配置自定义探测规则，可打开 13 分区区域预设库一键启用，或点击「新建规则」可视化创建。"),
          packs.length > 0 &&
            btn(t("打开区域预设库"), openPacksModal, "primary btn-sm", "spark"),
          btn(t("新建规则"), () => openProbeModal(null), "secondary btn-sm", "plus"),
        ),
      );
      return;
    }
    if (!filtered.length) {
      listHost.replaceChildren(empty(t("没有匹配的自定义探测规则。")));
      return;
    }

    const canReorder = !q && statusFilter === "all";
    listHost.replaceChildren(
      el(
        "div",
        { class: "flow" },
        filtered.map(({ p, idx }) => {
          const sw = toggleSwitch("", "", p.enabled !== false, {
            compact: true,
            dirtyIgnore: true,
            ariaLabel: t("启用或停用「{0}」", p.name || p.id),
            onChange: async (nextEnabled) => {
              sw.input.disabled = true;
              try {
                const updated = await put("/v1/admin/probes/" + enc(p.id), {
                  ...p,
                  enabled: nextEnabled,
                });
                const next = probes.map((x) => (x.id === p.id ? updated : x));
                syncProbes(next);
                show(
                  updated.enabled
                    ? t("已启用规则「{0}」。", updated.name)
                    : t("已停用规则「{0}」。", updated.name),
                );
              } catch (err) {
                sw.input.checked = !nextEnabled;
                show(errorText(err), true);
              } finally {
                if (sw.input.isConnected) sw.input.disabled = false;
              }
            },
          });

          const more = actionMenu([
            {
              label: t("克隆规则"),
              icon: "copy",
              onClick: () => openProbeModal(cloneProbe(p), { isNew: true }),
            },
            canReorder && {
              label: t("上移"),
              icon: "arrowUp",
              disabled: idx === 0,
              onClick: () => moveProbe(idx, -1),
            },
            canReorder && {
              label: t("下移"),
              icon: "arrowDown",
              disabled: idx === probes.length - 1,
              onClick: () => moveProbe(idx, 1),
            },
            "---",
            {
              label: t("删除规则"),
              icon: "trash",
              danger: true,
              onClick: async () => {
                if (
                  !(await confirmDialog({
                    title: t("删除自定义探测规则"),
                    message: t("确定删除规则「{0}」？历史报告记录将保留不受影响。", p.name),
                    confirmText: t("确认删除"),
                    danger: true,
                  }))
                )
                  return;
                await del("/v1/admin/probes/" + enc(p.id));
                const next = probes.filter((x) => x.id !== p.id);
                syncProbes(next);
                show(t("自定义探测规则已删除。"));
              },
            },
          ]);

          return el(
            "div",
            { class: "entity-row" },
            el(
              "div",
              { class: "entity-row-main" },
              chipIcon("flask", p.enabled !== false ? "ok" : ""),
              el(
                "div",
                { class: "entity-row-copy" },
                el(
                  "div",
                  { class: "entity-row-title" },
                  el("span", {}, p.name),
                  el("span", { class: "chip" }, p.method || "GET"),
                  p.region_regex && el("span", { class: "chip info" }, t("地区提取")),
                ),
                el(
                  "small",
                  { class: "mono muted" },
                  `service.custom.${p.id} · ${p.url}`,
                ),
              ),
            ),
            el(
              "div",
              { class: "entity-row-actions" },
              sw,
              btn(t("试测"), () => openProbeTestModal(p), "secondary btn-sm", "play"),
              btn(t("编辑"), () => openProbeModal(p), "ghost btn-sm", "edit"),
              more,
            ),
          );
        }),
      ),
    );
  }

  renderList();

  return [
    panel(
      null,
      sectionHead(
        [t("流媒体与自定义解锁"), "flask"],
        t("已配置规则优先展示；启停切换与编辑保存后自动热同步至检测目录。"),
        packs.length > 0 &&
          btn(t("区域预设库（13 分区）"), openPacksModal, "secondary btn-sm", "spark"),
        btn(t("JSON 导入导出"), openProbesJsonModal, "ghost btn-sm", "code"),
        btn(t("新建规则"), () => openProbeModal(null), "primary btn-sm", "plus"),
      ),
      filterBar,
      listHost,
    ),
  ];
}

// ---- Module 3C: Testing -> Advanced Scripts --------------------------------

function buildScriptsTab(scriptList) {
  async function deleteScript(s, onDeleted) {
    if (
      !(await confirmDialog({
        title: t("删除检测脚本"),
        message: t("确定删除自定义脚本「{0}」？此操作不可撤销。", s.name || s.id),
        confirmText: t("确认删除"),
        danger: true,
      }))
    )
      return;
    await del("/v1/admin/scripts/" + enc(s.id));
    show(t("脚本已删除。"));
    onDeleted?.();
    reload();
  }

  function openScriptModal(detail = null) {
    const isEdit = Boolean(detail);
    const isBuiltin = Boolean(detail?.builtin);
    const sourceText = detail?.code ?? detail?.source ?? "";

    openModal({
      title: isEdit
        ? isBuiltin
          ? t("查看内置脚本")
          : t("编辑检测脚本")
        : t("登记检测脚本"),
      subtitle: isEdit
        ? `${detail.id} · ${detail.item_id || ""}`
        : t("填写脚本元信息与源码，保存后可按需启用。"),
      icon: "code",
      size: "xl",
      guardDirty: !isBuiltin,
      body: (modal) => {
        const idInput = input("id", "text", detail?.id || "", {
          required: true,
          readonly: isEdit ? "readonly" : null,
          placeholder: "my_script",
          spellcheck: "false",
        });
        const nameInput = input("name", "text", detail?.name || "", {
          required: true,
          readonly: isBuiltin ? "readonly" : null,
          placeholder: t("例如：自定义出口检查"),
        });
        const itemInput = input("item_id", "text", detail?.item_id || "", {
          required: true,
          readonly: isBuiltin ? "readonly" : null,
          placeholder: "script.my_check",
          spellcheck: "false",
        });
        const versionInput = input("version", "text", detail?.version || "1.0.0", {
          required: true,
          readonly: isBuiltin ? "readonly" : null,
          placeholder: "1.0.0",
        });
        const timeoutInput = input(
          "timeout_seconds",
          "number",
          detail?.timeout_seconds > 0 ? detail.timeout_seconds : "",
          {
            min: 0,
            max: 120,
            step: 1,
            readonly: isBuiltin ? "readonly" : null,
            placeholder: t("留空或 0 使用默认"),
          },
        );
        const descInput = input("description", "text", detail?.description || "", {
          readonly: isBuiltin ? "readonly" : null,
          placeholder: t("可选：简述脚本用途"),
        });
        const sourceArea = el(
          "textarea",
          {
            name: "source",
            class: "code",
            rows: 12,
            required: true,
            readonly: isBuiltin ? "readonly" : null,
            spellcheck: false,
          },
          sourceText,
        );

        if (isBuiltin) {
          return el(
            "div",
            { class: "flow" },
            note(
              t("此为内置示例脚本，支持查看与复制源码以及启停控制，不支持编辑源码或删除。"),
              "plain",
            ),
            el(
              "div",
              { class: "field-grid" },
              field(t("脚本 ID"), idInput),
              field(t("名称"), nameInput),
              field(t("项目 ID"), itemInput),
              field(t("版本"), versionInput),
            ),
            el(
              "div",
              { class: "field-grid" },
              field(t("说明（可选）"), descInput),
              field(t("超时（秒）"), timeoutInput),
            ),
            field(t("脚本源码"), sourceArea),
          );
        }

        const f = form(
          async (d) => {
            const timeoutRaw = val(d, "timeout_seconds");
            const timeoutSeconds = timeoutRaw === "" ? 0 : Number(timeoutRaw);
            if (
              timeoutRaw !== "" &&
              (!Number.isInteger(timeoutSeconds) ||
                timeoutSeconds < 0 ||
                timeoutSeconds > 120)
            ) {
              throw Error(t("超时时间须为 0–120 秒之间的整数（0 或留空表示默认）。"));
            }
            const source = String(d.get("source") || "");
            if (!source.trim()) throw Error(t("请填写脚本源码。"));
            if (isEdit) {
              await put("/v1/admin/scripts/" + enc(detail.id), {
                name: val(d, "name"),
                item_id: val(d, "item_id"),
                version: val(d, "version"),
                description: val(d, "description"),
                timeout_seconds: timeoutSeconds,
                code: source,
                enabled: d.has("enabled"),
              });
              show(t("脚本已更新。"));
            } else {
              const payload = {
                id: val(d, "id"),
                name: val(d, "name"),
                item_id: val(d, "item_id"),
                version: val(d, "version"),
                description: val(d, "description"),
                source,
                enabled: d.has("enabled"),
              };
              if (timeoutSeconds > 0) payload.timeout_seconds = timeoutSeconds;
              await post("/v1/admin/scripts", payload);
              show(t("脚本已登记。"));
            }
            modal.close(true);
            reload();
          },
          el(
            "div",
            { class: "field-grid" },
            field(t("脚本 ID"), idInput),
            field(t("名称"), nameInput),
            field(t("项目 ID"), itemInput),
            field(t("版本"), versionInput),
          ),
          el(
            "div",
            { class: "field-grid" },
            field(t("说明（可选）"), descInput),
            field(t("超时（秒）"), timeoutInput),
          ),
          field(t("脚本源码"), sourceArea),
          toggleSwitch(
            "enabled",
            isEdit ? t("启用此脚本") : t("保存后启用"),
            isEdit ? Boolean(detail.enabled) : false,
          ),
        );
        f.id = modal.formId;
        return f;
      },
      footer: (modal) => {
        if (isBuiltin) {
          return [
            btn(
              t("复制源码"),
              () => copyText(sourceText, t("已复制脚本源码。")),
              "secondary",
              "copy",
            ),
            el(
              "div",
              { class: "actions" },
              btn(
                detail.enabled ? t("停用") : t("启用"),
                async () => {
                  await post(
                    "/v1/admin/scripts/" +
                      enc(detail.id) +
                      (detail.enabled ? "/disable" : "/enable"),
                  );
                  show(detail.enabled ? t("脚本已停用。") : t("脚本已启用。"));
                  modal.close(true);
                  reload();
                },
                detail.enabled ? "secondary" : "primary",
              ),
              btn(t("关闭"), () => modal.close(true), "ghost"),
            ),
          ];
        }
        return [
          isEdit
            ? btn(
                t("删除脚本"),
                () => deleteScript(detail, () => modal.close(true)),
                "danger",
                "trash",
              )
            : el("span"),
          el(
            "div",
            { class: "actions" },
            btn(t("取消"), () => modal.requestClose("cancel"), "ghost"),
            modalSubmitBtn(modal.formId, isEdit ? t("保存修改") : t("保存脚本"), "save"),
          ),
        ];
      },
    });
  }

  async function openScriptDetail(s) {
    const detail = await api("/v1/admin/scripts/" + enc(s.id));
    openScriptModal(detail);
  }

  return [
    panel(
      null,
      sectionHead(
        [t("扩展脚本（高级）"), "code"],
        t("面向进阶定制的脚本扩展；常规流媒体与 HTTP 服务解锁建议优先使用「流媒体与自定义解锁」。"),
        btn(t("登记检测脚本"), () => openScriptModal(null), "primary btn-sm", "plus"),
      ),
      scriptList.length
        ? el(
            "div",
            { class: "flow" },
            scriptList.map((s) => {
              const sw = toggleSwitch("", "", Boolean(s.enabled), {
                compact: true,
                dirtyIgnore: true,
                ariaLabel: t("启用或停用「{0}」", s.name || s.id),
                onChange: async (nextEnabled) => {
                  sw.input.disabled = true;
                  try {
                    await post(
                      "/v1/admin/scripts/" +
                        enc(s.id) +
                        (nextEnabled ? "/enable" : "/disable"),
                    );
                    show(nextEnabled ? t("脚本已启用。") : t("脚本已停用。"));
                    reload();
                  } catch (err) {
                    sw.input.checked = !nextEnabled;
                    show(errorText(err), true);
                  } finally {
                    if (sw.input.isConnected) sw.input.disabled = false;
                  }
                },
              });
              return el(
                "div",
                { class: "entity-row" },
                el(
                  "div",
                  { class: "entity-row-main" },
                  chipIcon("code", s.enabled ? "ok" : ""),
                  el(
                    "div",
                    { class: "entity-row-copy" },
                    el(
                      "div",
                      { class: "entity-row-title" },
                      el("span", {}, s.name),
                      s.version && el("span", { class: "chip" }, s.version),
                      s.builtin && el("span", { class: "chip info" }, t("内置")),
                    ),
                    el(
                      "small",
                      { class: "muted" },
                      el("code", {}, s.item_id),
                      s.description && " · " + s.description,
                    ),
                  ),
                ),
                el(
                  "div",
                  { class: "entity-row-actions" },
                  sw,
                  btn(t("查看 / 编辑"), () => openScriptDetail(s), "ghost btn-sm", "edit"),
                  !s.builtin &&
                    btn(t("删除"), () => deleteScript(s), "ghost btn-sm", "trash"),
                ),
              );
            }),
          )
        : empty(
            t("暂无扩展脚本。"),
            btn(t("登记检测脚本"), () => openScriptModal(null), "secondary btn-sm", "plus"),
          ),
    ),
  ];
}

// ---- Module 4: Integrations (Telegram / Sub-Store / Compat) ----------------

function buildTelegramPanel(settingsData) {
  const tg = settingsData.telegram || {};
  const rt = settingsData.runtime || {};

  const statusChip = rt.telegram_running
    ? badge("online")
    : rt.telegram_error
      ? badge("failed")
      : el("span", { class: "chip" }, t("未启用"));

  const f = form(
    async (d) => {
      await put("/v1/admin/settings/telegram", {
        token: val(d, "token"),
        clear_token: d.has("clear_token"),
        username: val(d, "username"),
        mini_app_name: val(d, "mini_app_name"),
        base_url: val(d, "base_url"),
        file_base_url: val(d, "file_base_url"),
        page_size: Number(d.get("page_size") || 0),
        upload_kib_per_second: Number(d.get("upload_kib_per_second") || 0),
        disable_auto_report: d.has("disable_auto_report"),
      });
      window.dispatchEvent(new Event("tide-system"));
      show(t("Telegram 机器人配置已保存并热重载。"));
      reload();
    },
    el(
      "div",
      { class: "field-grid" },
      field(
        t("Bot Token"),
        input("token", "password", "", {
          autocomplete: "new-password",
          placeholder: tg.has_token
            ? t("已保存 ({0})，留空保持不变", tg.token_hint)
            : t("从 @BotFather 获取的 Token"),
        }),
      ),
      field(
        t("机器人用户名（可选）"),
        input("username", "text", tg.username || "", {
          placeholder: t("不含 @，例如 shione_bot"),
        }),
      ),
      field(
        t("Mini App 短名称（可选）"),
        input("mini_app_name", "text", tg.mini_app_name || "", {
          placeholder: t("在 BotFather 配置的短名称"),
        }),
      ),
    ),
    tg.has_token && check("clear_token", t("清除 Bot Token 并停用机器人"), false),
    toggleSwitch(
      "disable_auto_report",
      t("关闭任务完成后自动发送报告图片"),
      Boolean(tg.disable_auto_report),
      {
        description: t("开启后仅推送摘要，仍可点击按钮按页查看完整报告图片。"),
      },
    ),
    fold(
      t("高级选项（分页、限速与自建 Bot API）"),
      el(
        "div",
        { class: "field-grid" },
        field(
          t("单页节点数（0 为自动）"),
          input("page_size", "number", tg.page_size || 0, { min: 0 }),
        ),
        field(
          t("上传限速 KiB/s（0 不限）"),
          input("upload_kib_per_second", "number", tg.upload_kib_per_second || 0, {
            min: 0,
          }),
        ),
        field(
          t("自定义 Bot API Base URL"),
          input("base_url", "url", tg.base_url || "", {
            placeholder: "https://api.telegram.org",
          }),
        ),
        field(
          t("自定义 File Base URL"),
          input("file_base_url", "url", tg.file_base_url || ""),
        ),
      ),
    ),
    el("div", { class: "actions" }, submit(t("保存并热重载"), "primary", "save")),
  );

  return panel(
    null,
    sectionHead(
      [t("Telegram 机器人"), "telegram"],
      t("直接在此填写或更换 Bot Token，保存后立即启动或重载长轮询与 Mini App 鉴权，无需重启容器。"),
      statusChip,
    ),
    rt.telegram_error && note(t("机器人运行异常：") + rt.telegram_error, "bad"),
    f,
  );
}

function buildSubStorePanel(settingsData) {
  const sub = settingsData.substore || { target: "ClashMeta", timeout_seconds: 30 };
  const urlInput = input("base_url", "url", sub.base_url || "", {
    placeholder: "http://127.0.0.1:3001",
  });
  const probeNote = el("div", { class: "flow" });

  const testBtn = btn(
    t("测试连通性"),
    async () => {
      const targetUrl = urlInput.value.trim();
      if (!targetUrl) throw Error(t("请先填写 Sub-Store 服务地址。"));
      const res = await post("/v1/admin/settings/substore/test", {
        base_url: targetUrl,
      });
      if (res.ok) {
        probeNote.replaceChildren(
          note(t("连接正常 · HTTP {0} · 耗时 {1} ms", res.status, res.latency_ms), "ok"),
        );
      } else {
        probeNote.replaceChildren(
          note(t("连接失败：{0}", res.error || "HTTP " + res.status), "bad"),
        );
      }
    },
    "secondary",
    "activity",
  );

  const f = form(
    async (d) => {
      await put("/v1/admin/settings/substore", {
        base_url: val(d, "base_url"),
        target: val(d, "target") || "ClashMeta",
        subscription_name: val(d, "subscription_name"),
        convert_content: d.has("convert_content"),
        timeout_seconds: Number(d.get("timeout_seconds") || 30),
      });
      show(t("Sub-Store 配置已保存并立即生效。"));
      reload();
    },
    field(t("Sub-Store 服务地址（留空则直接内置解析）"), urlInput),
    probeNote,
    fold(
      t("高级选项（转换格式、订阅名与超时）"),
      el(
        "div",
        { class: "field-grid" },
        field(t("转换目标格式"), input("target", "text", sub.target || "ClashMeta")),
        field(
          t("固定订阅名称（可选）"),
          input("subscription_name", "text", sub.subscription_name || "", {
            placeholder: t("留空使用无状态预览接口"),
          }),
        ),
        field(
          t("请求超时（秒）"),
          input("timeout_seconds", "number", sub.timeout_seconds || 30, {
            min: 5,
            max: 120,
          }),
        ),
      ),
      toggleSwitch(
        "convert_content",
        t("同时通过 Sub-Store 转换粘贴的分享链接与 Base64 文本"),
        Boolean(sub.convert_content),
      ),
    ),
    el(
      "div",
      { class: "actions" },
      testBtn,
      submit(t("保存并即时生效"), "primary", "save"),
    ),
  );

  return panel(
    null,
    sectionHead(
      [t("Sub-Store 订阅转换"), "globe"],
      t("不配置时汐音会自动直接下载订阅并在本地解析常见协议与 Clash / Mihomo YAML。"),
      sub.base_url
        ? el("span", { class: "badge ok" }, t("已启用"))
        : el("span", { class: "chip" }, t("内置解析")),
    ),
    f,
  );
}

function buildCompatPanel(settingsData) {
  const c = settingsData.compat || { path: "/ws" };
  const rt = settingsData.runtime || {};
  const statusChip = rt.compat_running
    ? badge("online")
    : rt.compat_error
      ? badge("failed")
      : el("span", { class: "chip" }, t("未启用"));

  const snippet = [
    "slaveConfig:",
    "  slaves:",
    "    - id: " + (c.backend_id || "shione"),
    "      type: miaospeed",
    '      address: "' + (c.listen || "your-host:9443") + '"',
    '      path: "' + (c.path || "/ws") + '"',
    '      token: "<your-shared-token>"',
    "      tls: true",
    "      reverse: false",
  ].join("\n");

  const f = form(
    async (d) => {
      await put("/v1/admin/settings/compat", {
        enabled: d.has("enabled"),
        listen: val(d, "listen"),
        path: val(d, "path") || "/ws",
        token: val(d, "token"),
        clear_token: d.has("clear_token"),
        build_token: val(d, "build_token"),
        upload_enabled: d.has("upload_enabled"),
        backend_id: val(d, "backend_id"),
        version: val(d, "version"),
      });
      show(t("兼容入口配置已保存并热生效。"));
      reload();
    },
    toggleSwitch("enabled", t("启用 MiaoSpeed / Koipy 正向 WSS 兼容服务端"), Boolean(c.enabled)),
    el(
      "div",
      { class: "field-grid" },
      field(
        t("监听地址"),
        input("listen", "text", c.listen || "0.0.0.0:9443", {
          placeholder: "0.0.0.0:9443",
        }),
      ),
      field(
        t("WebSocket 路径"),
        input("path", "text", c.path || "/ws", { placeholder: "/ws" }),
      ),
      field(
        t("共享 Token"),
        input("token", "password", "", {
          autocomplete: "new-password",
          placeholder: c.has_token
            ? t("已保存 ({0})，留空保持不变", c.token_hint)
            : t("与客户端一致的签名密钥"),
        }),
      ),
    ),
    c.has_token && check("clear_token", t("清除共享 Token"), false),
    toggleSwitch(
      "upload_enabled",
      t("允许兼容客户端执行上传测速 (/uspeed)"),
      Boolean(c.upload_enabled),
    ),
    fold(
      t("高级参数"),
      el(
        "div",
        { class: "field-grid" },
        field(t("兼容后端 ID（可选）"), input("backend_id", "text", c.backend_id || "")),
        field(t("Build Token（可选）"), input("build_token", "text", c.build_token || "")),
        field(t("兼容版本号（可选）"), input("version", "text", c.version || "")),
      ),
    ),
    el("div", { class: "actions" }, submit(t("保存并热重载"), "primary", "save")),
  );

  const refFold = fold(
    t("Koipy 客户端参考配置"),
    el(
      "div",
      { class: "flow" },
      el(
        "div",
        { class: "actions" },
        btn(
          t("复制配置片段"),
          () => copyText(snippet, t("已复制配置片段。")),
          "secondary btn-sm",
          "copy",
        ),
      ),
      el("pre", { class: "code-block" }, snippet),
    ),
  );
  if (c.enabled) refFold.open = true;

  return panel(
    null,
    sectionHead(
      [t("Koipy / MiaoSpeed 兼容入口"), "terminal"],
      t("启用后可让原版 koipy 机器人通过正向 WSS 直接调用汐音检测能力。"),
      statusChip,
    ),
    rt.compat_url && note(t("当前监听地址：") + rt.compat_url, "ok"),
    rt.compat_error && note(t("启动失败：") + rt.compat_error, "bad"),
    f,
    refFold,
  );
}

function buildIntegrationsModule(settingsData, activeSub, onSelectSub) {
  const rt = settingsData.runtime || {};
  const tg = settingsData.telegram || {};
  const sub = settingsData.substore || {};
  const c = settingsData.compat || {};

  const cards = [
    {
      id: "telegram",
      title: t("Telegram 机器人"),
      icon: "telegram",
      status: rt.telegram_running
        ? badge("online")
        : rt.telegram_error
          ? badge("failed")
          : el("span", { class: "chip" }, t("未启用")),
      desc: rt.telegram_error
        ? rt.telegram_error
        : tg.username
          ? `@${tg.username}`
          : t("配置 Bot Token 启用机器人与 Mini App"),
    },
    {
      id: "substore",
      title: "Sub-Store",
      icon: "globe",
      status: sub.base_url
        ? el("span", { class: "badge ok" }, t("已启用"))
        : el("span", { class: "chip" }, t("内置解析")),
      desc: sub.base_url || t("未配置时使用内置订阅解析器"),
    },
    {
      id: "compat",
      title: t("Koipy 兼容入口"),
      icon: "terminal",
      status: rt.compat_running
        ? badge("online")
        : rt.compat_error
          ? badge("failed")
          : el("span", { class: "chip" }, t("未启用")),
      desc: rt.compat_error
        ? rt.compat_error
        : rt.compat_url || (c.enabled ? c.listen : t("提供正向 WSS 兼容协议接口")),
    },
  ];

  const cardGrid = el(
    "div",
    { class: "integration-grid", role: "tablist", "aria-label": t("接入与集成模块") },
    cards.map((card) =>
      el(
        "button",
        {
          type: "button",
          role: "tab",
          class: "integration-card" + (card.id === activeSub ? " is-selected" : ""),
          "data-subtab": card.id,
          "aria-selected": String(card.id === activeSub),
          onclick: () => onSelectSub(card.id),
        },
        el(
          "div",
          { class: "integration-card-head" },
          el("span", { class: "integration-card-title" }, icon(card.icon), card.title),
          card.status,
        ),
        el("small", { class: "muted integration-card-desc", title: card.desc }, card.desc),
      ),
    ),
  );

  let detailPanel;
  if (activeSub === "substore") detailPanel = buildSubStorePanel(settingsData);
  else if (activeSub === "compat") detailPanel = buildCompatPanel(settingsData);
  else detailPanel = buildTelegramPanel(settingsData);

  return [cardGrid, detailPanel];
}

// ---- Module 5: Report Defaults & Retention / Privacy -----------------------

function buildReportDefaultsTab(settingsData) {
  const rd = settingsData.report_defaults || {
    scale: 2,
    theme: "light",
    brand: "Shione",
    sort_by: "original",
    mask_ip: true,
  };
  const hiddenSet = new Set(rd.hide_columns || []);
  const extraHidden = (rd.hide_columns || []).filter(
    (c) => !["protocol", "entry", "exit"].includes(c),
  );
  const sortLabels = {
    original: "原提交顺序",
    name: "节点名称",
    latency_asc: "延迟升序",
    download_desc: "下载降序",
    upload_desc: "上传降序",
    unlocks_desc: "解锁数降序",
  };
  const colLabels = {
    protocol: "协议列",
    entry: "入口列",
    exit: "出口列",
  };

  const themeSel = select(
    "theme",
    [
      ["light", t("浅色主题 (Light)")],
      ["dark", t("深色主题 (Dark)")],
    ],
    rd.theme || "light",
  );
  const scaleSel = select(
    "scale",
    [
      ["2", t("2x 高清 HiDPI（默认）")],
      ["1", t("1x 标准清晰度")],
    ],
    String(rd.scale === 1 ? 1 : 2),
  );
  const sortSel = select(
    "sort_by",
    Object.entries(sortLabels).map(([k, l]) => [k, t(l)]),
    rd.sort_by || "original",
  );
  const pageSizeInput = input("page_size", "number", rd.page_size || 0, {
    min: 0,
    max: 500,
    step: 1,
  });
  const titleInput = input("title", "text", rd.title || "", {
    maxlength: 120,
    placeholder: t("留空则按任务自动生成标题"),
  });
  const brandInput = input("brand", "text", rd.brand || "Shione", {
    maxlength: 64,
    placeholder: "Shione",
  });
  const footerInput = input("footer", "text", rd.footer || "", {
    maxlength: 160,
    placeholder: t("例如：内部节点巡检报告"),
  });
  const hideExtraInput = input("hide_extra", "text", extraHidden.join(", "), {
    placeholder: "latency.loss, service.wikipedia",
  });
  const extraFold = fold(
    t("高级：其他默认隐藏项 ID"),
    field(
      t("自定义隐藏项 ID（逗号分隔）"),
      hideExtraInput,
      t("填写检测项或字段 ID，未自定义导出偏好时将默认隐藏这些列。"),
    ),
  );
  if (extraHidden.length > 0) extraFold.open = true;

  const hideColChecks = [
    check("hide_col", t("隐藏协议列"), hiddenSet.has("protocol"), "protocol"),
    check("hide_col", t("隐藏入口列"), hiddenSet.has("entry"), "entry"),
    check("hide_col", t("隐藏出口列"), hiddenSet.has("exit"), "exit"),
  ];
  const maskSwitch = toggleSwitch("mask_ip", t("默认启用 IP 脱敏 / 隐藏"), rd.mask_ip !== false, {
    description: t("普通用户底层始终强制脱敏；关闭后仅管理员导出默认展示完整 IP。"),
  });

  const summaryChipsHost = el("div", { class: "chips" });
  const summaryKvHost = el("dl", { class: "kv" });
  const summaryCard = el(
    "div",
    { class: "target-group-card report-defaults-summary" },
    el(
      "div",
      { class: "target-group-head" },
      el("h3", {}, icon("eye"), t("当前生效默认值摘要")),
      summaryChipsHost,
    ),
    summaryKvHost,
  );

  function updateSummary() {
    const themeVal = themeSel.value === "dark" ? "dark" : "light";
    const scaleVal = scaleSel.value === "1" ? "1x" : "2x";
    const sortText = t(sortLabels[sortSel.value] || "原提交顺序");
    const pageNum = Number(pageSizeInput.value || 0);
    const pageText =
      Number.isFinite(pageNum) && pageNum > 0
        ? t("每页 {0} 个节点", Math.round(pageNum))
        : t("自动分页");
    const brandText = brandInput.value.trim() || "Shione";
    const titleText = titleInput.value.trim();
    const footerText = footerInput.value.trim();
    const brandSummary = [
      brandText,
      titleText && t("自定义标题"),
      footerText && t("自定义页脚"),
    ]
      .filter(Boolean)
      .join(" · ");

    const checkedCols = hideColChecks
      .map((wrap) => wrap.querySelector("input"))
      .filter((cb) => cb?.checked)
      .map((cb) => cb.value);
    const allHidden = [...new Set([...checkedCols, ...split(hideExtraInput.value)])];
    const hiddenText = allHidden.length
      ? allHidden.map((c) => (colLabels[c] ? t(colLabels[c]) : c)).join("、")
      : t("全部列默认显示");
    const masked = Boolean(maskSwitch.input?.checked);

    summaryChipsHost.replaceChildren(
      el("span", { class: "chip" }, themeVal === "dark" ? t("深色主题") : t("浅色主题")),
      el("span", { class: "chip info" }, scaleVal),
      el(
        "span",
        { class: "chip " + (masked ? "ok" : "warn") },
        masked ? t("IP 默认脱敏") : t("管理员可见原 IP"),
      ),
    );
    summaryKvHost.replaceChildren(
      el("dt", {}, t("默认排序与分页")),
      el("dd", {}, `${sortText} · ${pageText}`),
      el("dt", {}, t("品牌水印与标题")),
      el("dd", {}, brandSummary),
      el("dt", {}, t("默认隐藏列")),
      el("dd", {}, hiddenText),
      el("dt", {}, t("IP 隐私策略")),
      el(
        "dd",
        {},
        masked
          ? t("默认启用 IP 脱敏 / 隐藏")
          : t("管理员默认展示完整 IP（普通用户仍强制脱敏）"),
      ),
    );
  }

  const f = form(
    async (d) => {
      const hideCols = [...d.getAll("hide_col"), ...split(d.get("hide_extra"))];
      const pageSize = Number(d.get("page_size") || 0);
      await put("/v1/admin/settings/report", {
        theme: val(d, "theme") || "light",
        scale: Number(d.get("scale") || 2),
        title: val(d, "title"),
        brand: val(d, "brand"),
        footer: val(d, "footer"),
        sort_by: val(d, "sort_by") || "original",
        page_size: pageSize > 0 ? pageSize : 0,
        hide_columns: [...new Set(hideCols)],
        mask_ip: d.has("mask_ip"),
      });
      show(t("实例默认报告外观已保存，所有未自定义偏好的导出将立即生效。"));
      reload();
    },
    el(
      "div",
      { class: "field-grid" },
      field(t("默认主题风格"), themeSel),
      field(t("默认清晰度倍率"), scaleSel),
      field(t("默认节点排序"), sortSel),
      field(t("默认每页节点数（0 为自动）"), pageSizeInput),
    ),
    el(
      "div",
      { class: "field-grid" },
      field(t("默认报告标题（可选）"), titleInput),
      field(t("品牌名 / 水印"), brandInput),
      field(t("默认页脚说明（可选）"), footerInput),
    ),
    el(
      "fieldset",
      {},
      el("legend", {}, t("默认隐藏列（勾选即默认不显示）")),
      el("div", { class: "check-list" }, ...hideColChecks),
    ),
    extraFold,
    maskSwitch,
    note(
      t("优先级：单次导出参数 > 个人报告偏好 > 实例默认外观 > 内置默认（2x 浅色）。"),
      "plain",
    ),
    el("div", { class: "actions" }, submit(t("保存默认外观"), "primary", "save")),
  );
  f.addEventListener("input", updateSummary);
  f.addEventListener("change", updateSummary);
  updateSummary();

  return [
    panel(
      null,
      sectionHead(
        [t("PNG 报告默认外观"), "palette"],
        t("统一配置 2x 高清渲染、主题风格、品牌水印、默认排序与列显隐，Web 与 Telegram 报告导出共用。"),
      ),
      summaryCard,
      f,
    ),
  ];
}

function buildRetentionTab(settingsData) {
  const ret = settingsData.retention || { days: 7, stored_tasks: 0, ephemeral_tasks: 0 };
  let selectedDays = ret.days;
  const presets = [
    [0, t("零存留"), t("不写入历史库，仅内存中保留 15 分钟供查看导出")],
    [1, t("1 天"), t("保留最近 24 小时已完成记录")],
    [3, t("3 天"), t("短期留存，轻量化管理")],
    [7, t("7 天（默认）"), t("平衡隐私与日常对比需求")],
    [30, t("30 天"), t("保留近一个月测试记录")],
    [90, t("90 天"), t("适合长期质量追踪")],
    [-1, t("永久保留"), t("不自动清理，仅手动删除")],
  ];

  const customDaysError = t("请输入 1–3650 之间的整数天数。");
  let customEdited = !presets.some(([v]) => v === selectedDays);
  let customInvalid = false;

  const customInput = input(
    "custom_days",
    "number",
    selectedDays > 0 ? selectedDays : 7,
    { min: 1, max: 3650, step: 1 },
  );

  function validateCustomDays() {
    const raw = String(customInput.value || "").trim();
    const n = Number(raw);
    const ok =
      raw !== "" &&
      !customInput.validity?.badInput &&
      Number.isInteger(n) &&
      n >= 1 &&
      n <= 3650;
    if (ok) {
      customInvalid = false;
      selectedDays = n;
      fieldError(customInput, "");
      return true;
    }
    customInvalid = true;
    fieldError(customInput, customDaysError);
    return false;
  }

  const tiles = presets.map(([v, label, desc]) =>
    el(
      "button",
      {
        type: "button",
        class: "retention-tile",
        "data-val": String(v),
        onclick: () => {
          selectedDays = v;
          customEdited = false;
          customInvalid = false;
          fieldError(customInput, "");
          if (v > 0) customInput.value = String(v);
          syncTiles();
        },
      },
      el("strong", {}, label),
      el("small", {}, desc),
    ),
  );

  let editor = null;
  function syncTiles() {
    for (const tile of tiles) {
      const active = !customInvalid && Number(tile.dataset.val) === selectedDays;
      tile.classList.toggle("is-selected", active);
      tile.setAttribute("aria-pressed", String(active));
    }
    if (!editor) return;
    if (customInvalid || selectedDays !== ret.days) editor.dataset.dirty = "true";
    else delete editor.dataset.dirty;
  }
  syncTiles();

  const saveBtn = btn(
    t("保存留存策略"),
    async () => {
      if (customEdited && !validateCustomDays()) {
        syncTiles();
        customInput.focus();
        return;
      }
      const res = await put("/v1/admin/settings/retention", {
        days: selectedDays,
      });
      if (editor) delete editor.dataset.dirty;
      window.dispatchEvent(new Event("tide-system"));
      const msg =
        res.purged > 0
          ? t("留存策略已更新，并已自动清理 {0} 条过期记录。", res.purged)
          : t("留存策略已保存并立即生效。");
      show(msg);
      reload();
    },
    "primary",
    "save",
  );

  const purgeExpiredBtn = btn(
    t("立即清理过期记录"),
    async () => {
      const res = await post("/v1/admin/retention/purge", { all: false });
      show(t("清理完成，共移除 {0} 条过期记录。", res.purged || 0));
      reload();
    },
    "secondary btn-sm",
    "refresh",
  );

  const purgeAllBtn = btn(
    t("清空全部历史记录"),
    async () => {
      if (
        !(await confirmDialog({
          title: t("清空全站历史测试记录"),
          message: t(
            "将永久删除所有用户的已完成测试记录与节点明细（月度用量统计不受影响）。确认继续？",
          ),
          confirmText: t("确认清空全部"),
          danger: true,
        }))
      )
        return;
      const res = await post("/v1/admin/retention/purge", { all: true });
      show(t("已清空 {0} 条历史记录。", res.purged || 0));
      reload();
    },
    "danger btn-sm",
    "trash",
  );

  const onCustomDaysEdit = (e) => {
    if (e.target !== customInput) return;
    customEdited = true;
    validateCustomDays();
    syncTiles();
  };
  const customDaysRow = el(
    "div",
    {
      class: "custom-days-row",
      oninput: onCustomDaysEdit,
      onchange: onCustomDaysEdit,
    },
    el("span", { class: "muted" }, t("或自定义保留天数（1–3650 天）：")),
    customInput,
  );

  editor = el(
    "form",
    {
      class: "flow",
      novalidate: true,
      onsubmit: (event) => {
        event.preventDefault();
        saveBtn.click();
      },
    },
    el("div", { class: "retention-grid" }, tiles),
    customDaysRow,
    el("div", { class: "actions" }, saveBtn),
  );
  syncTiles();

  return [
    panel(
      null,
      sectionHead(
        [t("数据概览"), "shield"],
        t("删除或自动过期清理仅移除测试任务与节点明细，月度流量与次数统计不受影响。"),
      ),
      el(
        "div",
        { class: "stats" },
        stat(t("当前策略"), retentionLabel(ret.days), null, {
          icon: "shield",
          tone: ret.days === 0 ? "warn" : "ok",
        }),
        stat(t("已保存记录"), ret.stored_tasks ?? 0, null, { icon: "history" }),
        stat(t("内存临时报告"), ret.ephemeral_tasks ?? 0, t("零存留查看窗口"), {
          icon: "clock",
        }),
        stat(
          t("最早记录时间"),
          ret.oldest_task_at ? shortDate(ret.oldest_task_at) : "—",
          ret.last_cleanup_at
            ? t("上次清理：{0}", shortDate(ret.last_cleanup_at))
            : null,
          { icon: "activity" },
        ),
      ),
    ),
    panel(
      null,
      sectionHead(
        [t("测试记录保留周期"), "sliders"],
        t("默认保留 7 天。调低天数或设为零存留时将自动清理超期的已完成记录。"),
      ),
      editor,
    ),
    el(
      "section",
      { class: "danger-zone" },
      el("h3", {}, icon("alert"), t("维护与危险操作")),
      el(
        "p",
        { class: "muted" },
        t("以下清理操作会立即从数据库移除历史任务与逐节点明细，不可撤销；月度用量统计保持不变。"),
      ),
      el(
        "div",
        { class: "actions" },
        purgeExpiredBtn,
        purgeAllBtn,
      ),
    ),
  ];
}

// ---- Module 6: Members & Audit (Modal-Based Accounts, Groups, Audit) -------

function buildMembersAccountsSubtab(users) {
  let roleFilter = "all"; // all | admin | authorized | unauthorized
  const searchInput = input("account-search", "search", "", {
    placeholder: t("按名称、登录名或 Telegram ID 搜索账号…"),
  });
  const listHost = el("div", { class: "flow" });

  function openCreateAccountModal() {
    openModal({
      title: t("开通独立账号"),
      subtitle: t("创建可通过浏览器账号密码登录的新成员，支持后续绑定 Telegram 身份。"),
      icon: "users",
      size: "md",
      guardDirty: true,
      body: (modal) => {
        const f = form(
          async (d) => {
            await post("/v1/admin/accounts", {
              username: val(d, "username"),
              name: val(d, "name"),
              password: String(d.get("password")),
              grant: d.has("grant"),
            });
            show(t("账号已开通。"));
            modal.close(true);
            reload();
          },
          field(
            t("登录名"),
            input("username", "text", "", { required: true, autocomplete: "off" }),
          ),
          field(t("显示名称"), input("name", "text", "", { placeholder: t("可选，默认同登录名") })),
          field(
            t("初始密码"),
            input("password", "password", "", {
              required: true,
              minlength: 8,
              autocomplete: "new-password",
              placeholder: t("至少 8 位"),
            }),
          ),
          toggleSwitch("grant", t("同时开通个人测试权限"), true, {
            description: t("开启后该成员登录后即可直接发起个人测试任务。"),
          }),
        );
        f.id = modal.formId;
        return f;
      },
      footer: (modal) => [
        el("span"),
        el(
          "div",
          { class: "actions" },
          btn(t("取消"), () => modal.requestClose("cancel"), "ghost"),
          modalSubmitBtn(modal.formId, t("开通账号"), "plus"),
        ),
      ],
    });
  }

  function openResetPasswordModal(a) {
    openModal({
      title: t("重置登录密码"),
      subtitle: [a.name, a.username].filter(Boolean).join(" · "),
      icon: "key",
      size: "sm",
      guardDirty: true,
      body: (modal) => {
        const f = form(
          async (d) => {
            await post("/v1/admin/accounts/" + enc(a.id) + "/reset", {
              password: String(d.get("password")),
            });
            show(t("密码已重置，旧会话已失效。"));
            modal.close(true);
            reload();
          },
          note(t("重置后该账号在所有设备上的现有登录会话将立即失效。"), "warn"),
          field(
            t("新密码"),
            input("password", "password", "", {
              required: true,
              minlength: 8,
              autocomplete: "new-password",
              placeholder: t("至少 8 位字符"),
            }),
          ),
        );
        f.id = modal.formId;
        return f;
      },
      footer: (modal) => [
        el("span"),
        el(
          "div",
          { class: "actions" },
          btn(t("取消"), () => modal.requestClose("cancel"), "ghost"),
          modalSubmitBtn(modal.formId, t("确认重置"), "key"),
        ),
      ],
    });
  }

  function openUserLimitsModal(a) {
    const modal = openModal({
      title: t("设置个人月度额度"),
      subtitle: [a.name, a.username].filter(Boolean).join(" · ") || t("Telegram 用户"),
      icon: "sliders",
      size: "lg",
      guardDirty: true,
      body: note(t("正在读取当前额度…"), "plain"),
      footer: (m) => [
        el("span"),
        el("div", { class: "actions" }, btn(t("关闭"), () => m.close(true), "ghost")),
      ],
    });

    async function loadLimits() {
      try {
        const current = await api("/v1/admin/users/" + enc(a.id) + "/limits");
        if (modal.isClosed()) return;
        const f = form(
          async (d) => {
            await put("/v1/admin/users/" + enc(a.id) + "/limits", limitsFromForm(d));
            show(t("个人额度已保存。"));
            modal.close(true);
          },
          limitsFields(current),
        );
        f.id = modal.formId;
        modal.setBody(f);
        modal.setFooter([
          el("span"),
          el(
            "div",
            { class: "actions" },
            btn(t("取消"), () => modal.requestClose("cancel"), "ghost"),
            modalSubmitBtn(modal.formId, t("保存个人额度"), "save"),
          ),
        ]);
      } catch (err) {
        if (modal.isClosed()) return;
        modal.setBody(
          el(
            "div",
            { class: "flow" },
            note(errorText(err), "bad"),
            el("div", { class: "actions" }, btn(t("重试"), loadLimits, "secondary btn-sm", "refresh")),
          ),
        );
      }
    }
    loadLimits();
  }

  const filterPills = [
    ["all", t("全部")],
    ["admin", t("管理员")],
    ["authorized", t("已授权")],
    ["unauthorized", t("未授权")],
  ].map(([k, label]) =>
    el(
      "button",
      {
        type: "button",
        class: "filter-pill",
        "data-filter": k,
        "aria-pressed": String(k === roleFilter),
        onclick: () => {
          roleFilter = k;
          for (const pill of filterPills) {
            pill.setAttribute("aria-pressed", String(pill.dataset.filter === roleFilter));
          }
          renderUsers();
        },
      },
      label,
    ),
  );

  function renderUsers() {
    const q = searchInput.value.trim().toLowerCase();
    const filtered = users.filter((a) => {
      if (roleFilter === "admin" && a.role !== "admin") return false;
      if (roleFilter === "authorized" && !(a.role === "admin" || a.authorized)) return false;
      if (roleFilter === "unauthorized" && (a.role === "admin" || a.authorized)) return false;
      if (!q) return true;
      return [a.name, a.username, a.id, a.telegram_id]
        .filter(Boolean)
        .join(" ")
        .toLowerCase()
        .includes(q);
    });
    if (!filtered.length) {
      listHost.replaceChildren(empty(t("没有匹配的账号。")));
      return;
    }

    listHost.replaceChildren(
      el(
        "div",
        { class: "flow" },
        filtered.map((a) => {
          const displayName = a.name || a.username || t("Telegram 用户");
          const isSelf = a.id === state.account.id;
          const roleChip =
            a.role === "admin"
              ? el("span", { class: "chip ok" }, t("实例管理员"))
              : el(
                  "span",
                  { class: "chip" + (a.authorized ? " ok" : "") },
                  a.authorized ? t("已授权") : t("未授权"),
                );
          const metaParts = [
            a.username && "@" + a.username,
            a.telegram_id && "TG " + a.telegram_id,
          ].filter(Boolean);

          const menuItems = [];
          if (a.username) {
            menuItems.push({
              label: t("重置密码"),
              icon: "key",
              onClick: () => openResetPasswordModal(a),
            });
          }
          if (!isSelf) {
            if (menuItems.length) menuItems.push("---");
            menuItems.push({
              label: a.role === "admin" ? t("降为普通成员") : t("设为管理员"),
              icon: "shield",
              danger: a.role === "admin",
              onClick: async () => {
                const nextRole = a.role === "admin" ? "user" : "admin";
                if (
                  !(await confirmDialog({
                    title: t("变更账号角色"),
                    message:
                      nextRole === "admin"
                        ? t("确认授予「{0}」实例管理员权限？", displayName)
                        : t("确认将「{0}」调整为普通成员？", displayName),
                    confirmText: t("确认变更"),
                    danger: nextRole === "user",
                  }))
                )
                  return;
                await put("/v1/admin/accounts/" + enc(a.id) + "/role", {
                  role: nextRole,
                });
                show(t("账号角色已更新。"));
                reload();
              },
            });
          }

          return el(
            "div",
            { class: "entity-row" },
            el(
              "div",
              { class: "entity-row-main" },
              chipIcon("account", a.role === "admin" ? "info" : a.authorized ? "ok" : ""),
              el(
                "div",
                { class: "entity-row-copy" },
                el(
                  "div",
                  { class: "entity-row-title" },
                  el("span", {}, displayName),
                  roleChip,
                  isSelf && el("span", { class: "chip info" }, t("当前账号")),
                ),
                el("small", { class: "muted mono" }, metaParts.join(" · ") || a.id),
              ),
            ),
            el(
              "div",
              { class: "entity-row-actions" },
              a.role !== "admin" &&
                btn(
                  a.authorized ? t("撤销测试权限") : t("授予测试权限"),
                  async () => {
                    await post(
                      "/v1/admin/users/" +
                        enc(a.id) +
                        (a.authorized ? "/revoke" : "/grant"),
                    );
                    show(a.authorized ? t("已撤销个人测试权限。") : t("已授予个人测试权限。"));
                    reload();
                  },
                  a.authorized ? "ghost btn-sm" : "primary btn-sm",
                ),
              btn(t("月度额度"), () => openUserLimitsModal(a), "secondary btn-sm", "sliders"),
              menuItems.length > 0 && actionMenu(menuItems),
            ),
          );
        }),
      ),
    );
  }
  searchInput.addEventListener("input", renderUsers);
  renderUsers();

  return [
    panel(
      null,
      sectionHead(
        [t("账号与授权"), "users"],
        t("开通独立账号、管理个人测试授权与角色，或在独立弹窗中重置密码与配置月度额度。"),
        btn(t("开通独立账号"), openCreateAccountModal, "primary btn-sm", "plus"),
      ),
      el(
        "div",
        { class: "toolbar" },
        el("div", { class: "item-search-bar" }, searchInput),
        el("div", { class: "filter-pills" }, filterPills),
      ),
      listHost,
    ),
  ];
}

function buildMembersGroupsSubtab(bs) {
  const knownGroup = (id) => state.groups.find((g) => g.id === id);

  function openGroupAllocationModal(initialGroup = null) {
    let currentGroup = initialGroup;
    openModal({
      title: initialGroup ? t("编辑群资源分配") : t("新增群资源分配"),
      subtitle: initialGroup
        ? `${initialGroup.name || initialGroup.id} (${initialGroup.id})`
        : t("填写 Telegram 群 ID，分配可用执行节点、并发上限与月度配额。"),
      icon: "telegram",
      size: "lg",
      guardDirty: true,
      body: (modal) => {
        const host = el("div", { class: "flow" });

        function mountForm(g, focusField = "") {
          currentGroup = g;
          modal.setTitle(g ? t("编辑群资源分配") : t("新增群资源分配"));
          modal.setSubtitle(
            g
              ? `${g.name || g.id} (${g.id})`
              : t("填写 Telegram 群 ID，分配可用执行节点、并发上限与月度配额。"),
          );
          const idInput = input("id", "text", g?.id || "", {
            required: true,
            readonly: initialGroup ? "readonly" : null,
            pattern: "-[1-9][0-9]*",
            placeholder: "-100…",
          });
          if (!initialGroup) {
            idInput.addEventListener("change", () => {
              const found = knownGroup(idInput.value.trim());
              if (found && found !== currentGroup) mountForm(found, "name");
            });
          }

          const f = form(
            async (d) => {
              const id = val(d, "id");
              await put("/v1/admin/groups/" + enc(id), {
                name: val(d, "name"),
                enabled: d.has("enabled"),
                backends: d.getAll("backends"),
                limits: limitsFromForm(d),
                max_concurrency: Math.max(0, Number(d.get("max_concurrency") || 0)),
              });
              show(t("群资源分配已保存。"));
              modal.close(true);
              window.dispatchEvent(new Event("tide-groups"));
            },
            g &&
              !initialGroup &&
              note(t("已自动载入「{0}」的现有分配配置。", g.name || g.id), "plain"),
            el(
              "div",
              { class: "field-grid" },
              field(t("群 ID"), idInput),
              field(
                t("群名称"),
                input("name", "text", g?.name || "", { required: true }),
              ),
              field(
                t("最大并发节点数（0 跟随后端上限）"),
                input("max_concurrency", "number", g?.max_concurrency || 0, {
                  min: 0,
                  max: 64,
                  step: 1,
                }),
              ),
            ),
            toggleSwitch("enabled", t("启用群入口"), g ? g.enabled : true),
            el(
              "fieldset",
              {},
              el("legend", {}, t("可分配执行节点")),
              bs.length
                ? el(
                    "div",
                    { class: "check-list" },
                    bs.map((b) =>
                      check(
                        "backends",
                        b.hidden ? (b.name || b.id) + " · " + t("已隐藏") : b.name || b.id,
                        !!g?.backends?.includes(b.id),
                        b.id,
                      ),
                    ),
                  )
                : note(t("当前暂无可分配的执行节点，请先在「执行节点」中配置。"), "warn"),
              bs.some((b) => b.hidden) &&
                note(t("已隐藏的节点即使分配给群，群内非管理员也无法看到或使用。"), "plain"),
            ),
            limitsFields(g?.limits),
          );
          f.id = modal.formId;
          host.replaceChildren(f);
          if (focusField) host.querySelector(`[name="${focusField}"]`)?.focus();
        }

        mountForm(initialGroup);
        return host;
      },
      footer: (modal) => [
        el("span"),
        el(
          "div",
          { class: "actions" },
          btn(t("取消"), () => modal.requestClose("cancel"), "ghost"),
          modalSubmitBtn(modal.formId, t("保存分配"), "save"),
        ),
      ],
    });
  }

  return [
    panel(
      null,
      sectionHead(
        [t("群资源分配"), "telegram"],
        t("为 Telegram 群组配置可用执行节点、并发限制与月度流量额度，所有配置在弹窗中完成。"),
        btn(t("新增群分配"), () => openGroupAllocationModal(null), "primary btn-sm", "plus"),
      ),
      state.groups.length
        ? el(
            "div",
            { class: "flow" },
            state.groups.map((g) =>
              el(
                "div",
                { class: "entity-row" },
                el(
                  "div",
                  { class: "entity-row-main" },
                  chipIcon("users", g.enabled ? "ok" : ""),
                  el(
                    "div",
                    { class: "entity-row-copy" },
                    el(
                      "div",
                      { class: "entity-row-title" },
                      el("span", {}, g.name || g.id),
                      el(
                        "span",
                        { class: "chip" + (g.enabled ? " ok" : "") },
                        g.enabled ? t("已启用") : t("已停用"),
                      ),
                    ),
                    el(
                      "small",
                      { class: "muted mono" },
                      [
                        g.id,
                        t("{0} 个节点", g.backends?.length || 0),
                        g.max_concurrency > 0 ? t("并发上限 {0}", g.max_concurrency) : null,
                      ]
                        .filter(Boolean)
                        .join(" · "),
                    ),
                  ),
                ),
                el(
                  "div",
                  { class: "entity-row-actions" },
                  btn(
                    t("编辑分配"),
                    () => openGroupAllocationModal(g),
                    "secondary btn-sm",
                    "edit",
                  ),
                ),
              ),
            ),
          )
        : empty(
            t("尚未分配群资源。"),
            btn(t("新增群分配"), () => openGroupAllocationModal(null), "secondary btn-sm", "plus"),
          ),
    ),
  ];
}

// ---- 6-Module Admin Shell & Legacy 12-Tab Routing --------------------------

const LEGACY_ADMIN_ROUTES = {
  targets: ["testing", "targets"],
  speed: ["testing", "targets"],
  probes: ["testing", "probes"],
  scripts: ["testing", "scripts"],
  backends: ["backends", ""],
  telegram: ["integrations", "telegram"],
  substore: ["integrations", "substore"],
  compat: ["integrations", "compat"],
  report: ["report", "report"],
  retention: ["report", "retention"],
  accounts: ["members", "accounts"],
  audit: ["members", "audit"],
};

const MODULE_SUBTABS = {
  testing: ["targets", "probes", "scripts"],
  integrations: ["telegram", "substore", "compat"],
  report: ["report", "retention"],
  members: ["accounts", "groups", "audit"],
};

const VALID_ADMIN_MODULES = new Set([
  "overview",
  "backends",
  "testing",
  "integrations",
  "report",
  "members",
]);

function resolveAdminTarget(rawKey) {
  const clean = String(rawKey || "").replace(/^\/+|\/+$/g, "");
  if (!clean) return { module: "overview", sub: "" };
  const [first, second = ""] = clean.split("/");
  if (VALID_ADMIN_MODULES.has(first)) {
    const subs = MODULE_SUBTABS[first];
    if (!subs) return { module: first, sub: "" };
    return { module: first, sub: subs.includes(second) ? second : subs[0] };
  }
  if (Object.hasOwn(LEGACY_ADMIN_ROUTES, first)) {
    const [mod, defaultSub] = LEGACY_ADMIN_ROUTES[first];
    const subs = MODULE_SUBTABS[mod];
    if (!subs) return { module: mod, sub: "" };
    return { module: mod, sub: subs.includes(second) ? second : defaultSub };
  }
  return { module: "overview", sub: "" };
}

export async function administration(signal, initialTab = "") {
  if (state.group) return groupAdmin(state.group, signal);
  if (state.account.role !== "admin") throw Error(t("需要实例管理员权限。"));
  const [settingsData, adminBackends, accounts, scripts] = await Promise.all([
    api("/v1/admin/settings", { signal }),
    api("/v1/admin/backends", { signal }),
    api("/v1/admin/accounts", { signal }),
    api("/v1/admin/scripts", { signal }),
  ]);

  const users = accounts || [];
  const bs = adminBackends?.backends || [];
  const scriptList = scripts?.scripts || [];

  const rt = settingsData.runtime || {};
  const modules = [
    { id: "overview", label: t("实例总览"), icon: "dashboard" },
    { id: "backends", label: t("执行节点"), icon: "server", badge: bs.length },
    {
      id: "testing",
      label: t("检测与测速"),
      icon: "target",
      badge: (settingsData.targets?.length || 0) + (settingsData.custom_probes?.length || 0),
    },
    { id: "integrations", label: t("接入与集成"), icon: "plug" },
    { id: "report", label: t("报告与隐私"), icon: "palette" },
    { id: "members", label: t("成员与审计"), icon: "users", badge: users.length },
  ];

  const initial = resolveAdminTarget(initialTab);
  let activeModule = initial.module;
  let activeSub = initial.sub;

  const contentHost = el("div", {
    class: "admin-main admin-panel",
    id: "admin-tabpanel",
    role: "tabpanel",
  });

  const desktopButtons = new Map();
  const mobileButtons = new Map();
  const subtabCountNodes = new Map();

  function integrationHealthTone() {
    if (rt.telegram_error || rt.compat_error) return "bad";
    if (rt.telegram_running || rt.compat_running || settingsData.substore?.base_url) return "ok";
    return "";
  }

  function syncNavBadges() {
    const testingTotal =
      (settingsData.targets?.length || 0) + (settingsData.custom_probes?.length || 0);
    const badgeValues = {
      backends: bs.length,
      testing: testingTotal,
      members: users.length,
    };
    for (const [modId, count] of Object.entries(badgeValues)) {
      const d = desktopButtons.get(modId)?.querySelector(".admin-nav-badge");
      if (d) d.textContent = String(count);
      const m = mobileButtons.get(modId)?.querySelector(".admin-nav-badge");
      if (m) m.textContent = String(count);
    }
  }

  function buildSubtabBar(items, currentSub, onSelect) {
    subtabCountNodes.clear();
    return el(
      "div",
      { class: "admin-subtabs", role: "tablist" },
      items.map((item) => {
        const countEl =
          item.badge !== undefined
            ? el("small", { class: "admin-nav-badge" }, item.badge)
            : null;
        if (countEl) subtabCountNodes.set(item.id, countEl);
        return el(
          "button",
          {
            type: "button",
            role: "tab",
            class: "admin-subtab" + (item.id === currentSub ? " is-selected" : ""),
            "data-subtab": item.id,
            "aria-selected": String(item.id === currentSub),
            onclick: () => onSelect(item.id),
          },
          icon(item.icon),
          el("span", {}, item.label),
          countEl,
        );
      }),
    );
  }

  function hashFor(mod, sub) {
    if (!sub || sub === mod) return "#admin/" + mod;
    return "#admin/" + mod + "/" + sub;
  }

  function showInURL(mod, sub) {
    const nextHash = hashFor(mod, sub);
    if (location.hash === nextHash) return;
    window.history.replaceState(null, "", nextHash);
    window.dispatchEvent(new Event("tide-route-replaced"));
  }

  function revealPanel() {
    const bar = document.querySelector(".topbar")?.getBoundingClientRect().bottom || 0;
    const top = contentHost.getBoundingClientRect().top;
    if (top < bar || top > window.innerHeight * 0.6) {
      contentHost.scrollIntoView({ block: "start" });
    }
  }

  function renderCurrent() {
    for (const [id, b] of desktopButtons) {
      const selected = id === activeModule;
      b.classList.toggle("is-selected", selected);
      b.setAttribute("aria-selected", String(selected));
      b.tabIndex = selected ? 0 : -1;
      if (selected) b.setAttribute("aria-current", "page");
      else b.removeAttribute("aria-current");
    }
    for (const [id, b] of mobileButtons) {
      const selected = id === activeModule;
      b.classList.toggle("is-selected", selected);
      b.setAttribute("aria-pressed", String(selected));
    }
    contentHost.setAttribute("aria-labelledby", "admin-nav-" + activeModule);

    let nodes = [];
    switch (activeModule) {
      case "overview":
        nodes = buildOverviewModule({
          settingsData,
          bs,
          users,
          scriptList,
          navigate: (mod, sub = "") => selectView(mod, sub),
        });
        break;
      case "backends":
        nodes = buildBackendsTab(bs, signal, {
          presets: settingsData.target_presets || [],
          globalTargets: settingsData.targets || [],
          speed: settingsData.speed || {},
          onChange: () => syncNavBadges(),
        });
        break;
      case "testing": {
        const sub = MODULE_SUBTABS.testing.includes(activeSub) ? activeSub : "targets";
        activeSub = sub;
        const subBar = buildSubtabBar(
          [
            {
              id: "targets",
              label: t("基础检测与测速"),
              icon: "target",
              badge: settingsData.targets?.length || 0,
            },
            {
              id: "probes",
              label: t("流媒体与自定义解锁"),
              icon: "flask",
              badge: settingsData.custom_probes?.length || 0,
            },
            {
              id: "scripts",
              label: t("扩展脚本（高级）"),
              icon: "code",
              badge: scriptList.length,
            },
          ],
          sub,
          (nextSub) => selectView("testing", nextSub),
        );
        let bodyNodes;
        if (sub === "probes") {
          bodyNodes = buildProbesTab(settingsData, bs, {
            onCount: (n) => {
              const c = subtabCountNodes.get("probes");
              if (c) c.textContent = String(n);
              syncNavBadges();
            },
          });
        } else if (sub === "scripts") {
          bodyNodes = buildScriptsTab(scriptList);
        } else {
          bodyNodes = buildTestingTargetsSubtab(settingsData, {
            onCount: (n) => {
              const c = subtabCountNodes.get("targets");
              if (c) c.textContent = String(n);
              syncNavBadges();
            },
          });
        }
        nodes = [subBar, ...bodyNodes];
        break;
      }
      case "integrations": {
        const sub = MODULE_SUBTABS.integrations.includes(activeSub)
          ? activeSub
          : "telegram";
        activeSub = sub;
        nodes = buildIntegrationsModule(settingsData, sub, (nextSub) =>
          selectView("integrations", nextSub),
        );
        break;
      }
      case "report": {
        const sub = MODULE_SUBTABS.report.includes(activeSub) ? activeSub : "report";
        activeSub = sub;
        const subBar = buildSubtabBar(
          [
            { id: "report", label: t("报告默认外观"), icon: "palette" },
            { id: "retention", label: t("数据留存与隐私"), icon: "shield" },
          ],
          sub,
          (nextSub) => selectView("report", nextSub),
        );
        const bodyNodes =
          sub === "retention"
            ? buildRetentionTab(settingsData)
            : buildReportDefaultsTab(settingsData);
        nodes = [subBar, ...bodyNodes];
        break;
      }
      case "members": {
        const sub = MODULE_SUBTABS.members.includes(activeSub) ? activeSub : "accounts";
        activeSub = sub;
        const subBar = buildSubtabBar(
          [
            { id: "accounts", label: t("账号与授权"), icon: "users", badge: users.length },
            {
              id: "groups",
              label: t("群资源分配"),
              icon: "telegram",
              badge: state.groups.length,
            },
            { id: "audit", label: t("操作记录"), icon: "history" },
          ],
          sub,
          (nextSub) => selectView("members", nextSub),
        );
        let bodyNodes;
        if (sub === "groups") {
          bodyNodes = buildMembersGroupsSubtab(bs);
        } else if (sub === "audit") {
          bodyNodes = [
            panel(
              null,
              sectionHead(
                [t("操作记录"), "history"],
                t("支持按关键词、动作分类与操作者筛选实例管理审计记录。"),
              ),
              buildAuditSection("/v1/admin/audit", {
                records: [...users, ...bs, ...scriptList],
                signal,
              }),
            ),
          ];
        } else {
          bodyNodes = buildMembersAccountsSubtab(users);
        }
        nodes = [subBar, ...bodyNodes];
        break;
      }
      default:
        nodes = buildOverviewModule({
          settingsData,
          bs,
          users,
          scriptList,
          navigate: (mod, sub = "") => selectView(mod, sub),
        });
    }
    contentHost.replaceChildren(...nodes.filter(Boolean));
  }

  let switching = false;
  async function selectView(mod, sub = "", { focus = false } = {}) {
    if (switching) return;
    const resolved = resolveAdminTarget(sub ? `${mod}/${sub}` : mod);
    if (resolved.module === activeModule && resolved.sub === activeSub) {
      showInURL(resolved.module, resolved.sub);
      if (focus) desktopButtons.get(resolved.module)?.focus();
      return;
    }
    switching = true;
    let leave;
    try {
      leave = await confirmLeave(contentHost);
    } finally {
      switching = false;
    }
    if (signal?.aborted || !contentHost.isConnected) return;
    if (!leave) {
      if (focus) desktopButtons.get(activeModule)?.focus();
      return;
    }
    activeModule = resolved.module;
    activeSub = resolved.sub;
    showInURL(activeModule, activeSub);
    renderCurrent();
    if (focus) desktopButtons.get(activeModule)?.focus({ preventScroll: true });
    revealPanel();
  }

  const order = modules.map((m) => m.id);
  function onNavKey(event) {
    const at = order.indexOf(event.target.closest?.('[role="tab"]')?.dataset.module);
    if (at < 0) return;
    let next;
    if (event.key === "ArrowDown" || event.key === "ArrowRight")
      next = (at + 1) % order.length;
    else if (event.key === "ArrowUp" || event.key === "ArrowLeft")
      next = (at - 1 + order.length) % order.length;
    else if (event.key === "Home") next = 0;
    else if (event.key === "End") next = order.length - 1;
    else return;
    event.preventDefault();
    selectView(order[next], "", { focus: true });
  }

  const desktopNav = el(
    "aside",
    {
      class: "admin-nav",
      role: "tablist",
      "aria-label": t("实例管理导航"),
      "aria-orientation": "vertical",
      onkeydown: onNavKey,
    },
    el("span", { class: "admin-nav-label" }, t("管理模块")),
    modules.map((m) => {
      const dotTone = m.id === "integrations" ? integrationHealthTone() : "";
      const b = el(
        "button",
        {
          type: "button",
          role: "tab",
          id: "admin-nav-" + m.id,
          class: "admin-nav-item",
          "data-module": m.id,
          "aria-controls": contentHost.id,
          "aria-selected": String(m.id === activeModule),
          onclick: () => selectView(m.id),
        },
        icon(m.icon),
        el("span", {}, m.label),
        dotTone && m.badge === undefined && el("span", { class: "admin-nav-dot " + dotTone }),
        m.badge !== undefined && el("small", { class: "admin-nav-badge" }, m.badge),
      );
      desktopButtons.set(m.id, b);
      return b;
    }),
  );

  const mobileSwitcher = el(
    "nav",
    { class: "admin-mobile-switcher", "aria-label": t("实例管理导航") },
    modules.map((m) => {
      const b = el(
        "button",
        {
          type: "button",
          class: "admin-nav-item",
          "data-mobile-module": m.id,
          "aria-pressed": String(m.id === activeModule),
          onclick: () => selectView(m.id),
        },
        icon(m.icon),
        el("span", {}, m.label),
        m.badge !== undefined && el("small", { class: "admin-nav-badge" }, m.badge),
      );
      mobileButtons.set(m.id, b);
      return b;
    }),
  );

  const shell = el("div", { class: "admin-shell" }, desktopNav, contentHost);
  renderCurrent();

  return [
    head(
      t("实例管理"),
      t("在 Web 中一站式查看实例健康状态，管理执行节点、检测与测速、外部集成、报告隐私与成员权限。"),
    ),
    mobileSwitcher,
    shell,
  ];
}

// ---- Upgraded Group Admin --------------------------------------------------

async function groupAdmin(id, signal) {
  const path = "/v1/groups/" + enc(id);
  const fetchBackends = async () => {
    try {
      const endpoint =
        state.account?.role === "admin" ? "/v1/admin/backends" : "/v1/backends";
      const res = await api(endpoint, { signal });
      return res?.backends || [];
    } catch (e) {
      if (e.name === "AbortError") throw e;
      try {
        const res = await api("/v1/backends?group_id=" + enc(id), { signal });
        return res?.backends || [];
      } catch (e2) {
        if (e2.name === "AbortError") throw e2;
        return [];
      }
    }
  };
  const [g, audit, backendList] = await Promise.all([
    api(path + "/policy", { signal }),
    api(`${path}/audit?limit=${AUDIT_PAGE_SIZE + 1}&offset=0`, { signal }),
    fetchBackends(),
  ]);
  const backendNames = new Map(backendList.map((b) => [b.id, b.name || b.id]));
  const p = g.policy;

  const f = form(
    async (d) => {
      await put(path + "/policy", {
        enabled: d.has("enabled"),
        backends: d.getAll("backends"),
        limits: limitsFromForm(d),
        max_concurrency: Math.max(0, Number(d.get("max_concurrency") || 0)),
        listed_only: d.has("listed_only"),
        telegram_users: split(d.get("members")),
        private_details: d.has("private_details"),
      });
      show(t("群策略已保存。"));
      reload();
    },
    panel(
      null,
      sectionHead(
        [t("基础开关与可用节点"), "server"],
        t("控制群任务入口状态及群成员可调用的执行节点范围。"),
      ),
      toggleSwitch("enabled", t("启用群任务"), p.enabled, {
        description: t("关闭后群内成员将无法发起新的测试任务。"),
      }),
      el(
        "fieldset",
        {},
        el("legend", {}, t("群可用后端")),
        g.backends?.length
          ? el(
              "div",
              { class: "check-list" },
              g.backends.map((b) =>
                check("backends", backendNames.get(b) || b, p.backends.includes(b), b),
              ),
            )
          : note(t("当前实例尚未为该群分配可用执行节点。"), "warn"),
      ),
    ),
    panel(
      null,
      sectionHead(
        [t("配额与并发上限"), "sliders"],
        t("限制本群每月的任务数、流量消耗与单任务最大并发节点数。"),
      ),
      limitsFields(p.limits),
      field(
        t("群最大并发节点数（0 跟随分配上限）"),
        input("max_concurrency", "number", p.max_concurrency || 0, {
          min: 0,
          max: g.max_concurrency > 0 ? g.max_concurrency : 64,
          step: 1,
        }),
        g.max_concurrency > 0
          ? t("实例分配上限：{0}", g.max_concurrency)
          : t("0 表示跟随后端上限"),
      ),
    ),
    panel(
      null,
      sectionHead(
        [t("成员白名单与隐私控制"), "shield"],
        t("按需限制发起人白名单，并保护逐节点明细不对外暴露。"),
      ),
      toggleSwitch("listed_only", t("仅允许指定成员发起测试"), p.listed_only, {
        description: t("开启后仅下方白名单内的 Telegram 数字 ID 可在群内使用测试功能。"),
      }),
      field(
        t("白名单成员 Telegram ID"),
        el(
          "textarea",
          { name: "members", rows: 4, placeholder: t("每行一个数字 ID") },
          (p.telegram_users || []).join("\n"),
        ),
      ),
      toggleSwitch(
        "private_details",
        t("逐节点详情仅发起人和管理员可见"),
        p.private_details,
        {
          description: t("群内其他成员仍可查看汇总结果，但无法查看节点地址与逐节点明细。"),
        },
      ),
      el("div", { class: "actions panel-actions" }, submit(t("保存群策略"), "primary", "save")),
    ),
  );

  return [
    head(t("群管理"), [icon("users"), groupLabel(id)]),
    f,
    panel(
      null,
      sectionHead([t("群操作记录"), "history"]),
      buildAuditSection(path + "/audit", {
        records: backendList,
        signal,
        initialEntries: audit,
      }),
    ),
  ];
}
