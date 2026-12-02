import {
  api,
  post,
  put,
  el,
  field,
  form,
  input,
  select,
  check,
  btn,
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
  tone,
  copyText,
  t,
} from "./ui.js";
const val = (d, k) => String(d.get(k) || "").trim();
export async function account() {
  const a = state.account;
  const display = a.name || a.username || t("Telegram 用户");
  const sections = [
    head(t("账号设置")),
    panel(
      null,
      el(
        "div",
        { class: "user-card" },
        el("div", { class: "avatar", "aria-hidden": "true" }, Array.from(display)[0]?.toUpperCase() || "汐"),
        el(
          "div",
          { class: "stack" },
          el("h2", {}, display),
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
    ),
    panel(
      null,
      sectionHead([t("登录身份"), "key"]),
      el(
        "dl",
        { class: "kv" },
        el("dt", {}, t("账号")),
        el("dd", {}, a.username || "Telegram"),
        el("dt", {}, t("登录方式")),
        el("dd", {}, state.source === "telegram" ? "Telegram" : t("账号密码")),
      ),
      el(
        "div",
        { class: "actions" },
        btn(
          t("退出当前会话"),
          () => window.dispatchEvent(new Event("tide-logout")),
          "secondary",
          "logout",
        ),
      ),
    ),
  ];
  const tgHead = sectionHead([t("Telegram 绑定"), "telegram"]);
  if (state.source !== "password") {
    sections.push(panel(null, tgHead, note(t("请在浏览器中用账号密码登录后管理绑定。"), "plain")));
    return sections;
  }
  if (a.telegram_id) {
    sections.push(
      panel(
        null,
        tgHead,
        el(
          "dl",
          { class: "kv" },
          el("dt", {}, "Telegram ID"),
          el("dd", {}, a.telegram_id),
        ),
        btn(
          t("解除绑定"),
          async () => {
            if (!window.confirm(t("解除 Telegram 绑定并结束现有会话？")))
              return;
            await post("/v1/auth/telegram/unlink");
            window.dispatchEvent(new Event("tide-expired"));
          },
          "danger",
        ),
      ),
    );
    return sections;
  }
  const box = el("div", { class: "flow" });
  const start = form(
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
    el("div", { class: "actions" }, submit(t("开始绑定"), "primary", "link")),
  );
  // The plain challenge is returned once. If the page was refreshed a proved
  // challenge may still be finished by pasting the private-chat command's code.
  function display2(c, code) {
    const secret = input("code", "text", code || "", {
      required: true,
      autocomplete: "off",
    });
    const verify = async () => {
      const current = await api("/v1/auth/telegram/link");
      display2(current, code);
    };
    box.replaceChildren(
      note(
        "Telegram ID " + c.telegram_id + " · " + t("有效期至") + " " + shortDate(c.expires_at),
        "plain",
      ),
      code &&
        !c.proved &&
        el(
          "ol",
          { class: "steps-list" },
          el(
            "li",
            {},
            t("在汐音机器人私聊发送："),
            " ",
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
          el("li", {}, t("在私聊中确认目标账号。")),
          el("li", {}, t("回到这里检查状态。")),
        ),
      c.proved
        ? form(
            async (d) => {
              if (!window.confirm(t("将该 Telegram 身份的历史和规则归入当前账号？")))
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
            field(t("绑定码"), secret),
            el("div", { class: "actions" }, submit(t("完成绑定"))),
          )
        : el(
            "div",
            { class: "actions" },
            btn(t("检查状态"), verify, "primary", "refresh"),
            btn(t("重新生成绑定码"), () => box.replaceChildren(start), "ghost"),
          ),
    );
  }
  box.append(start);
  try {
    const c = await api("/v1/auth/telegram/link");
    if (c.telegram_id) display2(c, "");
  } catch (e) {
    if (![400, 404, 409].includes(e.status)) show(e.message, true);
  }
  sections.push(panel(null, tgHead, box));
  return sections;
}
const limits = (d) =>
  Object.fromEntries(
    ["tasks", "download_bytes", "upload_bytes"].map((k) => [
      k,
      Number(d.get(k)),
    ]),
  );
const limitsFields = (
  v = { tasks: -1, download_bytes: -1, upload_bytes: -1 },
) =>
  el(
    "div",
    { class: "field-grid" },
    ...[
      [t("月任务数"), "tasks"],
      [t("月下载量（字节）"), "download_bytes"],
      [t("月上传量（字节）"), "upload_bytes"],
    ].map(([l, k]) =>
      field(
        l,
        input(k, "number", v[k] ?? -1, {
          min: -1,
          max: Number.MAX_SAFE_INTEGER,
          step: 1,
          required: true,
        }),
        k === "tasks" ? t("-1 不限，0 无额度") : null,
      ),
    ),
  );
function auditTable(entries, records = []) {
  const names = new Map(
    [...state.groups, ...records, state.account]
      .filter(Boolean)
      .map((r) => [r.id, r.name || r.username]),
  );
  const actions = {
    "account.create": "开通账号",
    "password.reset": "重置密码",
    "telegram.bind": "绑定 Telegram",
    "telegram.unlink": "解绑 Telegram",
    "group.allocate": "分配群资源",
    "group.configure": "更新群设置",
    "user.grant": "开通个人测试",
    "user.revoke": "收回个人测试",
    "limits.set": "调整额度",
    "backend.configure": "配置执行位置",
    "user.role.admin": "设为管理员",
    "user.role.user": "设为成员",
    "rule.create": "新建规则",
    "rule.update": "更新规则",
    "script.enable": "启用脚本",
    "script.disable": "停用脚本",
    "script.add": "登记脚本",
  };
  return entries?.length
    ? table(
        [t("时间"), t("操作者"), t("动作"), t("对象")],
        entries.map((e) => [
          shortDate(e.at),
          names.get(e.actor) || t("成员"),
          t(actions[e.action] || "更新设置"),
          names.get(e.subject) ||
            (e.action === "telegram.bind"
              ? t("Telegram 账号")
              : e.action?.startsWith("rule.")
                ? t("群规则")
                : "—"),
        ]),
        { nowrap: [0, 2] },
      )
    : empty(t("暂无管理记录。"));
}
export async function administration(signal) {
  if (state.group) return groupAdmin(state.group, signal);
  if (state.account.role !== "admin") throw Error(t("需要实例管理员权限。"));
  const [accounts, scripts, backends, audit] = await Promise.all([
    api("/v1/admin/accounts", { signal }),
    api("/v1/admin/scripts", { signal }),
    api("/v1/backends", { signal }),
    api("/v1/admin/audit", { signal }),
  ]);
  const users = accounts || [],
    bs = backends.backends || [];
  const accountForm = form(
    async (d) => {
      await post("/v1/admin/accounts", {
        username: val(d, "username"),
        name: val(d, "name"),
        password: String(d.get("password")),
        grant: d.has("grant"),
      });
      show(t("账号已开通。"));
      reload();
    },
    el(
      "div",
      { class: "field-grid" },
      field(
        t("登录名"),
        input("username", "text", "", { required: true, autocomplete: "off" }),
      ),
      field(t("显示名称"), input("name")),
      field(
        t("初始密码"),
        input("password", "password", "", {
          required: true,
          minlength: 8,
          autocomplete: "new-password",
          placeholder: t("至少 8 位"),
        }),
      ),
    ),
    check("grant", t("同时开通个人测试"), true),
    el("div", { class: "actions" }, submit(t("开通账号"))),
  );
  const usersUI = users.map((a) => {
    const reset = form(
      async (d) => {
        await post("/v1/admin/accounts/" + enc(a.id) + "/reset", {
          password: String(d.get("password")),
        });
        show(t("密码已重置，旧会话已失效。"));
        reload();
      },
      field(
        t("新密码"),
        input("password", "password", "", {
          required: true,
          minlength: 8,
          autocomplete: "new-password",
        }),
      ),
      el("div", { class: "actions" }, submit(t("重置密码"), "secondary")),
    );
    const setLimit = form(
      async (d) => {
        await put("/v1/admin/users/" + enc(a.id) + "/limits", limits(d));
        show(t("个人额度已保存。"));
      },
      limitsFields(),
      el("div", { class: "actions" }, submit(t("设置个人额度"), "secondary")),
    );
    const role =
      a.role === "admin"
        ? el("span", { class: "chip" }, t("实例管理员"))
        : el(
            "span",
            { class: "chip" + (a.authorized ? " ok" : "") },
            a.authorized ? t("已授权") : t("未授权"),
          );
    return el(
      "details",
      { class: "fold-card" },
      el(
        "summary",
        {},
        [a.name, a.username].filter(Boolean).join(" · ") || t("Telegram 用户"),
        role,
      ),
      a.role !== "admin" &&
        el(
          "div",
          { class: "actions" },
          btn(
            a.authorized ? t("撤销测试权限") : t("授予测试权限"),
            async () => {
              await post(
                "/v1/admin/users/" +
                  enc(a.id) +
                  (a.authorized ? "/revoke" : "/grant"),
              );
              reload();
            },
            a.authorized ? "danger" : "primary",
          ),
        ),
      a.username && el("details", {}, el("summary", {}, t("重置密码")), reset),
      el("details", {}, el("summary", {}, t("替换月度额度")), setLimit),
    );
  });
  const backend = form(
    async (d) => {
      let targets;
      try {
        targets = JSON.parse(val(d, "targets") || "[]");
      } catch {
        throw Error(t("检测目标需为 JSON 数组。"));
      }
      if (!Array.isArray(targets)) throw Error(t("检测目标需为 JSON 数组。"));
      const id = val(d, "id");
      if (
        bs.some((b) => b.id === id) &&
        !window.confirm(t("同名后端已存在，确认替换？"))
      )
        return;
      await post("/v1/admin/backends", {
        id,
        name: val(d, "name"),
        kind: val(d, "kind"),
        state: val(d, "status"),
        address: val(d, "address"),
        base_url: val(d, "base_url"),
        targets,
      });
      show(t("后端已保存。"));
      reload();
    },
    el(
      "div",
      { class: "field-grid" },
      field(t("后端 ID"), input("id", "text", "", { required: true })),
      field(t("显示名称"), input("name", "text", "", { required: true })),
      field(
        t("后端类型"),
        select("kind", [
          ["local", t("本机")],
          ["remote", t("远端")],
        ]),
      ),
      field(
        t("状态"),
        select("status", [
          ["online", t("在线")],
          ["offline", t("离线")],
          ["degraded", t("服务受限")],
        ]),
      ),
    ),
    el(
      "div",
      { class: "field-grid" },
      field(
        t("远端 Worker 地址"),
        input("address", "url", "", {
          placeholder: "https://worker.example.org",
        }),
      ),
      field(t("基础 URL（可选）"), input("base_url", "url")),
    ),
    field(
      t("检测目标 JSON"),
      el("textarea", {
        name: "targets",
        class: "code",
        spellcheck: false,
        placeholder:
          '[{"purpose":"latency","url":"https://your-target.example/ping"}]',
      }),
    ),
    el("div", { class: "actions" }, submit(t("保存后端"))),
  );
  const addScript = form(
    async (d) => {
      await post("/v1/admin/scripts", {
        id: val(d, "id"),
        name: val(d, "name"),
        item_id: val(d, "item_id"),
        version: val(d, "version"),
        source: String(d.get("source")),
        enabled: d.has("enabled"),
      });
      show(t("脚本已登记。"));
      reload();
    },
    el(
      "div",
      { class: "field-grid" },
      ...["id", "name", "item_id", "version"].map((k, i) =>
        field(
          t(["脚本 ID", "名称", "项目 ID", "版本"][i]),
          input(k, "text", "", { required: true }),
        ),
      ),
    ),
    field(
      t("脚本源码"),
      el("textarea", { name: "source", class: "code", required: true, spellcheck: false }),
    ),
    check("enabled", t("保存后启用")),
    el("div", { class: "actions" }, submit(t("保存脚本"))),
  );
  const groupGrant = form(
    async (d) => {
      const id = val(d, "id");
      await put("/v1/admin/groups/" + enc(id), {
        name: val(d, "name"),
        enabled: d.has("enabled"),
        backends: d.getAll("backends"),
        limits: limits(d),
      });
      show(t("群资源分配已保存。"));
      window.dispatchEvent(new Event("tide-groups"));
    },
    el(
      "div",
      { class: "field-grid" },
      field(
        t("群 ID"),
        input("id", "text", "", {
          required: true,
          pattern: "-[1-9][0-9]*",
          placeholder: "-100…",
        }),
      ),
      field(t("群名称"), input("name", "text", "", { required: true })),
    ),
    check("enabled", t("启用群入口"), true),
    el(
      "fieldset",
      {},
      el("legend", {}, t("可分配后端")),
      el(
        "div",
        { class: "check-list" },
        bs.map((b) => check("backends", b.name || b.id, false, b.id)),
      ),
    ),
    limitsFields(),
    el("div", { class: "actions" }, submit(t("保存分配"))),
  );
  const scriptList = scripts.scripts || [];
  return [
    head(t("实例管理")),
    panel(
      null,
      sectionHead([t("账号与授权"), "users"], null, el("span", { class: "chip" }, users.length)),
      fold(t("开通独立账号"), accountForm),
      usersUI,
    ),
    panel(
      null,
      sectionHead([t("群资源分配"), "telegram"]),
      state.groups.length
        ? el(
            "div",
            { class: "list" },
            state.groups.map((g) =>
              listRow(
                { icon: "users", tone: g.enabled ? "ok" : "", text: g.name },
                t("Telegram 群"),
                el(
                  "span",
                  { class: "chip" + (g.enabled ? " ok" : "") },
                  g.enabled ? t("已启用") : t("已停用"),
                ),
              ),
            ),
          )
        : empty(t("尚未分配群资源。")),
      fold(t("创建或替换群分配"), groupGrant),
    ),
    panel(
      null,
      sectionHead([t("执行后端"), "server"]),
      bs.length
        ? el(
            "div",
            { class: "list" },
            bs.map((b) =>
              listRow(
                {
                  icon: "server",
                  tone: tone(b.state),
                  text: b.name,
                },
                b.kind === "local" ? t("本机执行") : t("远端执行"),
                badge(b.state),
              ),
            ),
          )
        : empty(t("暂无后端。")),
      fold(t("注册或更新后端"), backend),
    ),
    panel(
      null,
      sectionHead([t("检测脚本"), "code"]),
      scriptList.length
        ? el(
            "div",
            { class: "list" },
            scriptList.map((s) =>
              listRow(
                { icon: "code", tone: s.enabled ? "ok" : "", text: s.name },
                el("code", {}, s.item_id),
                btn(
                  s.enabled ? t("停用") : t("启用"),
                  async () => {
                    await post(
                      "/v1/admin/scripts/" +
                        enc(s.id) +
                        (s.enabled ? "/disable" : "/enable"),
                    );
                    reload();
                  },
                  s.enabled ? "secondary" : "primary",
                ),
              ),
            ),
          )
        : empty(t("暂无脚本。")),
      fold(t("登记检测脚本"), addScript),
    ),
    panel(
      null,
      sectionHead([t("操作记录"), "history"]),
      auditTable(audit, [...users, ...bs, ...scriptList]),
    ),
  ];
}
async function groupAdmin(id, signal) {
  const path = "/v1/groups/" + enc(id);
  const [g, audit] = await Promise.all([
    api(path + "/policy", { signal }),
    api(path + "/audit", { signal }),
  ]);
  const p = g.policy;
  const f = form(
    async (d) => {
      await put(path + "/policy", {
        enabled: d.has("enabled"),
        backends: d.getAll("backends"),
        limits: limits(d),
        listed_only: d.has("listed_only"),
        telegram_users: split(d.get("members")),
        private_details: d.has("private_details"),
      });
      show(t("群策略已保存。"));
      reload();
    },
    check("enabled", t("启用群任务"), p.enabled),
    el(
      "fieldset",
      {},
      el("legend", {}, t("群可用后端")),
      el(
        "div",
        { class: "check-list" },
        g.backends.map((b) => check("backends", b, p.backends.includes(b), b)),
      ),
    ),
    limitsFields(p.limits),
    check("listed_only", t("仅允许指定成员"), p.listed_only),
    field(
      t("成员 Telegram ID"),
      el(
        "textarea",
        { name: "members", placeholder: t("每行一个 ID") },
        (p.telegram_users || []).join("\n"),
      ),
    ),
    check("private_details", t("逐节点详情仅发起人和管理员可见"), p.private_details),
    el("div", { class: "actions" }, submit(t("保存群策略"))),
  );
  return [
    head(t("群管理"), [icon("users"), groupLabel(id)]),
    panel(null, sectionHead([t("成员与资源策略"), "admin"]), f),
    panel(null, sectionHead([t("群操作记录"), "history"]), auditTable(audit)),
  ];
}
