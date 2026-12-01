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
} from "./ui.js";
const val = (d, k) => String(d.get(k) || "").trim();
export async function account() {
  const a = state.account;
  const sections = [
    head("账号设置", a.name || a.username || "Telegram 用户"),
    panel(
      "登录身份",
      table(
        ["账号", "身份", "个人测试"],
        [
          [
            a.username || "Telegram",
            a.role === "admin" ? "实例管理员" : "成员",
            a.authorized ? "已授权" : "未授权",
          ],
        ],
      ),
      el(
        "div",
        { class: "actions" },
        btn("退出当前会话", () =>
          window.dispatchEvent(new Event("tide-logout")),
        ),
      ),
    ),
  ];
  if (state.source !== "password") {
    sections.push(
      panel(
        "Telegram 绑定",
        note("请在普通浏览器中使用独立账号和密码登录后管理绑定。"),
      ),
    );
    return sections;
  }
  if (a.telegram_id) {
    sections.push(
      panel(
        "Telegram 绑定",
        el("p", {}, "已绑定 Telegram ID " + a.telegram_id),
        btn(
          "解除绑定",
          async () => {
            if (
              !window.confirm(
                "解除 Telegram 绑定并结束现有会话？之后可继续用独立账号登录。",
              )
            )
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
      display(c, c.code);
    },
    field(
      "Telegram 数字 ID",
      input("id", "text", "", {
        required: true,
        inputmode: "numeric",
        pattern: "[1-9][0-9]*",
        placeholder: "在与机器人的私聊中查看",
      }),
    ),
    submit("开始绑定"),
  );
  // The plain challenge is returned once. If the page was refreshed a proved
  // challenge may still be finished by pasting the private-chat command's code.
  function display(c, code) {
    const secret = input("code", "text", code || "", {
      required: true,
      autocomplete: "off",
    });
    const verify = async () => {
      const current = await api("/v1/auth/telegram/link");
      display(current, code);
    };
    box.replaceChildren(
      note(
        "Telegram ID " + c.telegram_id + " · 截至 " + shortDate(c.expires_at),
      ),
      code &&
        !c.proved &&
        el(
          "div",
          { class: "flow" },
          el("p", {}, "在汐音机器人私聊中发送以下命令，并确认目标账号。"),
          el("code", {}, "/link " + code),
        ),
      c.proved
        ? form(
            async (d) => {
              if (
                !window.confirm(
                  "确认将此 Telegram 身份的个人历史和规则归入当前账号？",
                )
              )
                return;
              await post("/v1/auth/telegram/confirm", { code: val(d, "code") });
              window.dispatchEvent(new Event("tide-expired"));
            },
            note(
              "Telegram 已确认。将归入个人历史 " +
                (c.personal_tasks || 0) +
                " 项任务、" +
                (c.personal_rules || 0) +
                " 条规则。",
            ),
            field("绑定码", secret),
            submit("确认归属并完成绑定"),
          )
        : btn("我已在私聊确认，检查状态", verify),
      btn("生成新的绑定码", () => box.replaceChildren(start)),
    );
  }
  box.append(start);
  try {
    const c = await api("/v1/auth/telegram/link");
    if (c.telegram_id) display(c, "");
  } catch (e) {
    if (![400, 404, 409].includes(e.status)) show(e.message, true);
  }
  sections.push(panel("绑定 Telegram", box));
  return sections;
}
const fold = (label, ...nodes) =>
  el("details", {}, el("summary", {}, label), nodes);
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
      ["月任务数", "tasks"],
      ["月下载量（字节）", "download_bytes"],
      ["月上传量（字节）", "upload_bytes"],
    ].map(([l, k]) =>
      field(
        l,
        input(k, "number", v[k] ?? -1, {
          min: -1,
          max: Number.MAX_SAFE_INTEGER,
          step: 1,
          required: true,
        }),
      ),
    ),
    el("p", { class: "hint" }, "填写 -1 表示不限，0 表示没有额度。"),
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
        ["时间", "操作者", "动作", "对象"],
        entries.map((e) => [
          shortDate(e.at),
          names.get(e.actor) || "成员",
          actions[e.action] || "更新设置",
          names.get(e.subject) ||
            (e.action === "telegram.bind"
              ? "Telegram 账号"
              : e.action?.startsWith("rule.")
                ? "群规则"
                : "—"),
        ]),
      )
    : empty("暂无管理记录。");
}
export async function administration(signal) {
  if (state.group) return groupAdmin(state.group, signal);
  if (state.account.role !== "admin") throw Error("需要实例管理员权限。");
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
      show("账号已开通。");
      reload();
    },
    field(
      "登录名",
      input("username", "text", "", { required: true, autocomplete: "off" }),
    ),
    field("显示名称", input("name")),
    field(
      "初始密码",
      input("password", "password", "", {
        required: true,
        minlength: 8,
        autocomplete: "new-password",
      }),
    ),
    check("grant", "同时授予个人测试权限", true),
    submit("开通账号"),
  );
  const usersUI = users.map((a) => {
    const reset = form(
      async (d) => {
        await post("/v1/admin/accounts/" + enc(a.id) + "/reset", {
          password: String(d.get("password")),
        });
        show("密码已重置，旧会话已失效。");
        reload();
      },
      field(
        "新密码",
        input("password", "password", "", {
          required: true,
          minlength: 8,
          autocomplete: "new-password",
        }),
      ),
      submit("重置密码", "secondary"),
    );
    const setLimit = form(
      async (d) => {
        await put("/v1/admin/users/" + enc(a.id) + "/limits", limits(d));
        show("个人额度已保存。");
      },
      limitsFields(),
      submit("设置个人额度", "secondary"),
    );
    return fold(
      [a.name, a.username].filter(Boolean).join(" · ") || "Telegram 用户",
      el(
        "p",
        { class: "hint" },
        a.role === "admin" ? "实例管理员" : a.authorized ? "已授权" : "未授权",
      ),
      a.role !== "admin" &&
        btn(
          a.authorized ? "撤销测试权限" : "授予测试权限",
          async () => {
            await post(
              "/v1/admin/users/" +
                enc(a.id) +
                (a.authorized ? "/revoke" : "/grant"),
            );
            reload();
          },
          a.authorized ? "danger" : "secondary",
        ),
      a.username && fold("重置密码", reset),
      fold("替换月度额度", setLimit),
    );
  });
  const backend = form(
    async (d) => {
      let targets;
      try {
        targets = JSON.parse(val(d, "targets") || "[]");
      } catch {
        throw Error("检测目标需为 JSON 数组。");
      }
      if (!Array.isArray(targets)) throw Error("检测目标需为 JSON 数组。");
      const id = val(d, "id");
      if (
        bs.some((b) => b.id === id) &&
        !window.confirm("同名后端已存在，确认替换注册信息及检测目标？")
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
      show("后端注册已保存。");
      reload();
    },
    el(
      "div",
      { class: "field-grid" },
      field("后端 ID", input("id", "text", "", { required: true })),
      field("显示名称", input("name", "text", "", { required: true })),
      field(
        "后端类型",
        select("kind", [
          ["local", "本机"],
          ["remote", "远端"],
        ]),
      ),
      field(
        "状态",
        select("status", [
          ["online", "在线"],
          ["offline", "离线"],
          ["degraded", "服务受限"],
        ]),
      ),
    ),
    field(
      "远端 Worker 地址",
      input("address", "url", "", {
        placeholder: "https://worker.example.org",
      }),
    ),
    field("基础 URL（可选）", input("base_url", "url")),
    field(
      "检测目标 JSON",
      el("textarea", {
        name: "targets",
        spellcheck: false,
        placeholder:
          '[{"purpose":"latency","url":"https://your-target.example/ping"}]',
      }),
    ),
    submit("保存后端"),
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
      show("脚本已登记。");
      reload();
    },
    el(
      "div",
      { class: "field-grid" },
      ...["id", "name", "item_id", "version"].map((k, i) =>
        field(
          ["脚本 ID", "名称", "项目 ID", "版本"][i],
          input(k, "text", "", { required: true }),
        ),
      ),
    ),
    field(
      "脚本源码",
      el("textarea", { name: "source", required: true, spellcheck: false }),
    ),
    check("enabled", "保存后启用"),
    submit("保存脚本"),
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
      show("群资源分配已保存。");
      window.dispatchEvent(new Event("tide-groups"));
    },
    el(
      "div",
      { class: "field-grid" },
      field(
        "群 ID",
        input("id", "text", "", { required: true, pattern: "-[1-9][0-9]*" }),
      ),
      field("群名称", input("name", "text", "", { required: true })),
    ),
    check("enabled", "启用群入口", true),
    el(
      "fieldset",
      {},
      el("legend", {}, "可分配后端"),
      bs.map((b) => check("backends", b.name || b.id, false, b.id)),
    ),
    limitsFields(),
    submit("保存分配"),
  );
  return [
    head("实例管理", "管理账号、检测资源与群接入"),
    panel("账号与授权", fold("开通独立账号", accountForm), usersUI),
    panel(
      "群资源分配",
      state.groups.length
        ? el(
            "div",
            { class: "list" },
            state.groups.map((g) =>
              listRow(g.name, "Telegram 群", g.enabled ? "已启用" : "已停用"),
            ),
          )
        : empty("尚未分配群资源。"),
      fold("创建或替换群分配", groupGrant),
    ),
    panel(
      "执行后端",
      bs.length
        ? el(
            "div",
            { class: "list" },
            bs.map((b) =>
              listRow(
                b.name,
                b.kind === "local" ? "本机执行" : "远端执行",
                badge(b.state),
              ),
            ),
          )
        : empty("暂无后端。"),
      fold("注册或更新后端与目标", backend),
    ),
    panel(
      "检测脚本",
      (scripts.scripts || []).map((s) =>
        listRow(
          s.name,
          s.item_id,
          btn(s.enabled ? "停用" : "启用", async () => {
            await post(
              "/v1/admin/scripts/" +
                enc(s.id) +
                (s.enabled ? "/disable" : "/enable"),
            );
            reload();
          }),
        ),
      ),
      fold("登记检测脚本", addScript),
    ),
    panel(
      "操作记录",
      auditTable(audit, [...users, ...bs, ...(scripts.scripts || [])]),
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
      show("群策略已保存。");
      reload();
    },
    check("enabled", "启用群任务", p.enabled),
    el(
      "fieldset",
      {},
      el("legend", {}, "群可用后端"),
      g.backends.map((b) => check("backends", b, p.backends.includes(b), b)),
    ),
    limitsFields(p.limits),
    check("listed_only", "仅允许指定成员", p.listed_only),
    field(
      "成员 Telegram ID",
      el(
        "textarea",
        { name: "members", placeholder: "每行一个 ID" },
        (p.telegram_users || []).join("\n"),
      ),
    ),
    check(
      "private_details",
      "逐节点详情仅发起人和管理员可见",
      p.private_details,
    ),
    submit("保存群策略"),
  );
  return [
    head("群管理", groupLabel(id)),
    panel("成员与资源策略", f),
    panel("群操作记录", auditTable(audit)),
  ];
}
