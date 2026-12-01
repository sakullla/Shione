import {
  api,
  post,
  put,
  el,
  field,
  form,
  input,
  check,
  btn,
  submit,
  head,
  panel,
  empty,
  note,
  split,
  bytes,
  groupLabel,
  state,
  enc,
  route,
  reload,
  show,
  link,
  table,
  select,
} from "./ui.js";

const picked = (form, key) => form.getAll(key).map(String);
function limitValue(form, key) {
  const value = String(form.get(key) || "").trim();
  return value === "" ? undefined : Math.round(Number(value) * 1048576);
}
function numberField(label, key, value, extra = {}) {
  return field(label, input(key, "number", value ?? "", { min: 0, ...extra }));
}

export async function wizard({ draft, rule = "", canSave, signal } = {}) {
  if (draft) {
    const available = await api(
      "/v1/backends" +
        (draft.group_id ? "?group_id=" + enc(draft.group_id) : ""),
      { signal },
    );
    return [
      head("确认测试", groupLabel(draft.group_id)),
      editor(draft, true, available.backends || [], canSave),
    ];
  }
  const groupID = state.launch?.group_id ?? state.group;
  const query = groupID ? "?group_id=" + enc(groupID) : "";
  const [all, catalog] = await Promise.all([
    api("/v1/backends" + query, { signal }),
    rule ? api("/v1/rules" + query, { signal }) : null,
  ]);
  const original = catalog?.rules?.find((r) => r.id === rule);
  if (rule && !original) throw Error("当前空间没有这条规则。");
  const backends = all.backends || [];
  const available = backends.filter((b) => b.state !== "offline");
  const file = el("input", {
    type: "file",
    name: "file",
    "aria-label": "节点配置文件",
  });
  const source = el("textarea", {
    name: "source",
    rows: 5,
    placeholder: "粘贴订阅地址、节点分享链接或配置内容",
    spellcheck: "false",
    autocomplete: "off",
  });
  const singleHTTP = (value) => /^https?:\/\/\S+$/i.test(value.trim());
  const addressKind = select("address_kind", [
    ["", "选择地址用途"],
    ["subscription_url", "订阅地址（下载节点列表）"],
    ["share_links", "HTTP(S) 代理节点（直接解析）"],
  ]);
  const addressField = field("HTTP(S) 地址用途", addressKind);
  addressField.hidden = true;
  source.addEventListener("input", () => {
    addressField.hidden = !singleHTTP(source.value);
    addressKind.required = !addressField.hidden;
  });
  const root = el("div", { class: "flow" });
  const setup = form(
    async (data) => {
      const upload = data.get("file"),
        text = String(data.get("source") || "").trim();
      if (upload?.size > 16 * 1024 * 1024)
        throw Error("文件过大，请使用 16 MiB 以内的文件。");
      if (upload?.size && text)
        throw Error("请选择上传文件或粘贴内容其中一种。");
      if (!upload?.size && !text)
        throw Error("请添加订阅、分享链接或节点配置。");
      const content = upload?.size ? await upload.text() : text;
      const kind =
        !upload?.size && singleHTTP(text) ? data.get("address_kind") : "auto";
      if (!kind) throw Error("请选择 HTTP(S) 地址用途。");
      const payload = {
        input: {
          kind,
          value: content,
          file_name: upload?.size ? upload.name : "",
        },
        group_id: groupID,
      };
      if (state.launch?.continuation_id)
        payload.continuation_id = state.launch.continuation_id;
      let preview;
      if (rule)
        preview = await post("/v1/rules/" + enc(rule) + "/preview", {
          input: payload.input,
          ...(payload.continuation_id
            ? { continuation_id: payload.continuation_id }
            : {}),
        });
      else {
        const ids = picked(data, "backends");
        if (!ids.length) throw Error("请选择至少一个测试后端。");
        preview = await post("/v1/preview", {
          ...payload,
          filter: {
            include: split(data.get("include")),
            exclude: split(data.get("exclude")),
          },
          backends: ids,
        });
      }
      root.replaceChildren(editor(preview, false, backends, canSave, original));
    },
    field("订阅或节点配置", source),
    addressField,
    field("从设备导入文件", file, "支持原生 YAML、分享链接、Base64 文本。"),
    !rule &&
      el(
        "div",
        { class: "field-grid" },
        field(
          "名称包含",
          input("include", "text", "", { placeholder: "多个关键词用逗号分隔" }),
        ),
        field(
          "名称排除",
          input("exclude", "text", "", { placeholder: "可选" }),
        ),
      ),
    !rule &&
      el(
        "fieldset",
        {},
        el("legend", {}, "测试后端"),
        backends.length
          ? el(
              "div",
              { class: "check-list" },
              backends.map((b) =>
                check(
                  "backends",
                  (b.name || b.id) +
                    " · " +
                    (b.state === "offline"
                      ? "离线"
                      : b.kind === "local"
                        ? "本机"
                        : "远端"),
                  b.id === available[0]?.id,
                  b.id,
                  b.state === "offline",
                ),
              ),
            )
          : empty("这个空间还没有可用的测试后端。"),
      ),
    el(
      "div",
      { class: "actions" },
      submit("解析并预览"),
      link("返回工作台", "home"),
    ),
  );
  root.append(panel(rule ? "按规则导入" : "导入测试节点", setup));
  return [
    head(
      "新建测试",
      groupLabel(groupID) + (state.launch ? " · 来自 Telegram" : ""),
    ),
    root,
  ];
}

function editor(preview, restored, allBackends, canSave, original) {
  const root = el("div", { class: "flow" });
  const telegramEntry = Boolean(
    state.launch || (restored && state.source === "telegram"),
  );
  function closed() {
    root.replaceChildren(
      panel(
        "草稿已失效",
        note(
          "该草稿已取消或不可访问。" +
            (telegramEntry ? "请回到原 Telegram 会话重新发起。" : ""),
        ),
        link("返回工作台", "home"),
      ),
    );
  }
  async function withDraft(work) {
    try {
      return await work();
    } catch (e) {
      if (e.status === 404) {
        closed();
        return;
      }
      throw e;
    }
  }
  async function discard(p, reimport) {
    const result = await withDraft(() =>
      api("/v1/drafts/" + enc(p.draft_id), { method: "DELETE" }),
    );
    if (!result) return;
    if (!root.isConnected) return;
    state.launch = null;
    show(
      telegramEntry
        ? "草稿已取消，请回到原 Telegram 会话重新发起。"
        : "草稿已取消。",
    );
    const path = reimport
      ? original
        ? "rule/" + enc(original.id)
        : "new"
      : "home";
    if (location.hash === "#" + path) reload();
    else route(path);
  }
  function discardActions(p) {
    return [
      !telegramEntry && btn("重新导入", () => discard(p, true)),
      btn("取消草稿", () => discard(p, false)),
    ];
  }
  function settings(p) {
    const offered = p.selection?.offered || [],
      chosen = new Set(p.selection?.selected || []);
    const opts = offered.filter((i) => i.enabled),
      light = opts.filter((i) =>
        ["latency.tcp", "connectivity.http", "latency.http"].includes(i.id),
      );
    const selectedBackends = p.selected_backends?.length
      ? p.selected_backends
      : (p.backends || []).map((b) => b.id);
    const checkboxes = el(
      "div",
      { class: "check-list" },
      offered.map((i) =>
        check("items", i.label || i.id, chosen.has(i.id), i.id, !i.enabled),
      ),
    );
    const per = p.per_node_limit;
    const edit = form(
      async (data) => {
        const items = picked(data, "items"),
          backends = picked(data, "backends");
        if (!items.length || !backends.length)
          throw Error("至少选择一个检测项目和一个后端。");
        const changes = {
          draft_id: p.draft_id,
          revision: p.revision,
          group_id: p.group_id || "",
          filter: {
            include: split(data.get("include")),
            exclude: split(data.get("exclude")),
          },
          backends,
          items,
          params: {
            ...(p.params || {}),
            latency_samples: Number(data.get("latency_samples")),
            download_seconds: Number(data.get("download_seconds")),
            upload_seconds: Number(data.get("upload_seconds")),
          },
        };
        const dl = limitValue(data, "limit_down"),
          ul = limitValue(data, "limit_up");
        if (dl !== undefined || ul !== undefined) {
          if (dl === undefined || ul === undefined)
            throw Error("请同时填写两个方向的上限，禁用的方向填写 0。");
          changes.per_node_limit = { download_bytes: dl, upload_bytes: ul };
        }
        const next = await withDraft(() => post("/v1/preview", changes));
        if (next) confirm(next);
      },
      el(
        "div",
        { class: "field-grid" },
        field(
          "名称包含",
          input("include", "text", p.filter?.include?.join(", ") || ""),
        ),
        field(
          "名称排除",
          input("exclude", "text", p.filter?.exclude?.join(", ") || ""),
        ),
      ),
      el(
        "fieldset",
        {},
        el("legend", {}, "执行后端"),
        el(
          "div",
          { class: "check-list" },
          allBackends.map((b) =>
            check(
              "backends",
              b.name || b.id,
              selectedBackends.includes(b.id),
              b.id,
              b.state === "offline",
            ),
          ),
        ),
      ),
      el(
        "fieldset",
        {},
        el("legend", {}, "检测项目"),
        el(
          "div",
          { class: "actions" },
          light.length &&
            btn("轻量连通性检查", () => {
              for (const n of checkboxes.querySelectorAll("input"))
                n.checked = light.some((i) => i.id === n.value);
            }),
          btn("选择全部可用项", () => {
            for (const n of checkboxes.querySelectorAll("input"))
              n.checked = !n.disabled;
          }),
        ),
        checkboxes,
      ),
      el(
        "details",
        {},
        el("summary", {}, "测速参数与单节点流量上限"),
        el(
          "div",
          { class: "field-grid" },
          numberField(
            "延迟采样次数",
            "latency_samples",
            p.params?.latency_samples,
            { min: 1 },
          ),
          numberField(
            "下载时长（秒）",
            "download_seconds",
            p.params?.download_seconds,
            { min: 1 },
          ),
          numberField(
            "上传时长（秒）",
            "upload_seconds",
            p.params?.upload_seconds,
            { min: 1 },
          ),
          numberField(
            "单节点下载（MiB）",
            "limit_down",
            per ? per.download_bytes / 1048576 : "",
            { step: "any", placeholder: "后端默认" },
          ),
          numberField(
            "单节点上传（MiB）",
            "limit_up",
            per ? per.upload_bytes / 1048576 : "",
            { step: "any", placeholder: "后端默认" },
          ),
        ),
      ),
      el(
        "div",
        { class: "actions" },
        submit("检查额度与测试范围"),
        discardActions(p),
      ),
    );
    root.replaceChildren(summary(p), panel("调整检测条件", edit));
  }
  function summary(p) {
    const labels = new Map(
      (p.selection?.offered || []).map((item) => [
        item.id,
        item.label || item.id,
      ]),
    );
    const capabilities = Object.entries(p.backend_items || {}).map(
      ([id, items]) => [
        allBackends.find((b) => b.id === id)?.name || id,
        ...["available", "unavailable", "unknown"].map(
          (state) =>
            Object.entries(items || {})
              .filter(([, value]) => value === state)
              .map(([item]) => labels.get(item) || item)
              .join("、") || "—",
        ),
      ],
    );
    return panel(
      "节点预览",
      el(
        "div",
        { class: "stats" },
        counter("已识别", p.recognized),
        counter("有效节点", p.valid),
        counter("筛选后", p.filtered),
      ),
      (p.failures || []).map((x) => note(x.message || x.code)),
      (p.warnings || []).map((x) => note(x)),
      (p.restrictions || []).map((x) => note("执行能力限制 · " + x)),
      (p.unavailable || []).length > 0 &&
        note("当前后端无法执行：" + p.unavailable.join("、")),
      capabilities.length > 0 &&
        el(
          "details",
          {},
          el("summary", {}, "各后端检测能力"),
          table(["后端", "可执行", "不可执行", "能力未知"], capabilities),
        ),
      (p.invalid?.length || 0) > 0 &&
        el(
          "details",
          {},
          el("summary", {}, "无效条目 · " + p.invalid.length),
          el(
            "ul",
            {},
            p.invalid.map((x) =>
              el("li", {}, x.reason || x.message || x.code || "无法识别"),
            ),
          ),
        ),
      p.nodes?.length > 0 &&
        el(
          "details",
          {},
          el("summary", {}, "查看节点清单"),
          el(
            "ul",
            {},
            p.nodes.map((n) => el("li", {}, n.name + " · " + n.protocol)),
          ),
        ),
    );
  }
  function confirm(p) {
    const est = p.estimate || {},
      remain = p.usage?.remaining || {};
    const chosen = new Set(p.selection?.selected || []),
      selected = (p.selection?.offered || [])
        .filter((i) => chosen.has(i.id))
        .map((i) => i.label || i.id);
    const backends = (p.selected_backends || []).map(
      (id) => (p.backends || []).find((b) => b.id === id)?.name || id,
    );
    const name = input("name", "text", original?.name || "", {
      required: true,
      placeholder: "例如：常用连通性",
    });
    function ruleData() {
      const title = name.value.trim();
      if (!title) throw Error("请填写规则名称。");
      return {
        name: title,
        group_id: p.group_id || "",
        items: [...chosen],
        filter: p.filter || {},
        backends: p.selected_backends || [],
        params: p.params || {},
        ...(p.per_node_limit ? { per_node_limit: p.per_node_limit } : {}),
      };
    }
    const saveRule = form(
      async () => {
        await post("/v1/rules", ruleData());
        show("规则已保存。");
        if (!original) name.value = "";
      },
      field("规则名称", name),
      el(
        "div",
        { class: "actions" },
        original &&
          (original.group_id || original.owner_id === state.account.id) &&
          btn("更新此规则", async () => {
            await put("/v1/rules/" + enc(original.id), ruleData());
            show("规则已更新。");
          }),
        submit(original ? "另存为新规则" : "保存规则", "secondary"),
      ),
    );
    const start = btn(
      "确认并开始测试",
      async () => {
        try {
          const result = await withDraft(() =>
            post("/v1/tasks", {
              draft_id: p.draft_id,
              revision: p.revision,
            }),
          );
          if (!result) return;
          state.launch = null;
          show("任务已受理。");
          route("task/" + enc(result.task_id));
        } catch (e) {
          if (e.status === 409) {
            const fresh = await withDraft(() =>
              api("/v1/drafts/" + enc(p.draft_id)),
            );
            if (!fresh) return;
            settings(fresh);
          }
          throw e;
        }
      },
      "primary",
    );
    start.disabled =
      !(p.filtered > 0 && chosen.size > 0 && backends.length > 0) ||
      !!p.restrictions?.length ||
      !!p.unavailable?.length;
    root.replaceChildren(
      summary(p),
      panel(
        "提交前确认",
        note(
          "使用" +
            (p.group_id ? "群「" + groupLabel(p.group_id) + "」" : "我的") +
            "额度",
        ),
        el("p", {}, "执行后端　" + backends.join("、")),
        el("p", {}, "检测项目　" + selected.join("、")),
        el(
          "div",
          { class: "stats" },
          counter("任务数", est.tasks ?? "—"),
          counter("下载上限", bytes(est.download_bytes)),
          counter("上传上限", bytes(est.upload_bytes)),
        ),
        el(
          "p",
          { class: "hint" },
          "当前可用　" +
            (remain.tasks === -1 ? "不限" : (remain.tasks ?? "未知")) +
            " 项任务 · 下载 " +
            bytes(remain.download_bytes) +
            " · 上传 " +
            bytes(remain.upload_bytes),
        ),
        el(
          "div",
          { class: "actions" },
          start,
          btn("修改条件", () => settings(p)),
          discardActions(p),
        ),
        canSave &&
          el(
            "details",
            {},
            el("summary", {}, "将检测条件保存为规则"),
            saveRule,
          ),
      ),
    );
  }
  if (restored) confirm(preview);
  else settings(preview);
  return root;
}
function counter(label, value) {
  return el(
    "div",
    { class: "stat" },
    el("small", {}, label),
    el("strong", {}, value ?? "—"),
  );
}
