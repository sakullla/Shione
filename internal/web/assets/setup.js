import { el, post, icon, note, t, lang, show, fieldError } from "./ui.js";

function passwordScore(pw) {
  if (!pw) return { level: 0, label: "" };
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

export function renderSetupWizard(container, setupInfo, onComplete) {
  const presets = setupInfo.target_presets || [];
  const probePacks = setupInfo.probe_preset_packs || [];
  let step = 0;
  const draft = {
    username: "admin",
    name: t("管理员"),
    password: "",
    confirm: "",
    presetIds: new Set(presets.length ? presets.map((p) => p.id) : []),
    probePresetIds: new Set(),
    retentionDays: setupInfo.retention_days ?? 7,
    customDays: setupInfo.retention_days > 0 ? setupInfo.retention_days : 7,
    customDaysRaw: String(setupInfo.retention_days > 0 ? setupInfo.retention_days : 7),
    useCustomDays: ![0, 7, 30, -1].includes(setupInfo.retention_days ?? 7),
    tgToken: "",
    tgUsername: "",
    substoreUrl: "",
  };

  function header() {
    return el(
      "div",
      { class: "setup-head" },
      el(
        "div",
        { class: "brand" },
        el("img", {
          class: "brand-mark",
          src: "/assets/mark.svg",
          alt: "",
          width: 30,
          height: 30,
        }),
        el(
          "span",
          { class: "brand-name" },
          "Shione",
          el("small", {}, t("首次使用引导")),
        ),
      ),
      el(
        "div",
        { class: "actions" },
        el("button", { type: "button", class: "ghost btn-sm lang-toggle" }, lang === "en" ? "中文" : "EN"),
        el("button", { type: "button", class: "icon-button theme-toggle" }),
      ),
    );
  }

  function stepBar() {
    const labels = [t("创建管理员账号"), t("检测目标与留存策略")];
    return el(
      "ol",
      { class: "wizard-steps setup-steps", "aria-label": t("初始化步骤") },
      labels.map((label, idx) =>
        el(
          "li",
          {
            class: idx < step ? "done" : "",
            "aria-current": idx === step ? "step" : null,
          },
          el("span", { "aria-hidden": "true" }, idx < step ? "✓" : idx + 1),
          el("em", { class: "step-label" }, label),
        ),
      ),
    );
  }

  function paint() {
    const errBox = el("p", {
      id: "setup-error",
      class: "error-text",
      role: "alert",
      hidden: true,
    });
    const showErr = (msg) => {
      errBox.textContent = msg;
      errBox.hidden = !msg;
    };

    let body;
    if (step === 0) {
      const userInput = el("input", {
        name: "username",
        type: "text",
        value: draft.username,
        autocomplete: "username",
        autocapitalize: "off",
        spellcheck: "false",
        required: true,
        placeholder: "admin",
      });
      const nameInput = el("input", {
        name: "name",
        type: "text",
        value: draft.name,
        placeholder: t("例如：实例管理员"),
      });
      const pwInput = el("input", {
        name: "password",
        type: "password",
        value: draft.password,
        autocomplete: "new-password",
        minlength: 8,
        required: true,
        placeholder: t("至少 8 位字符"),
      });
      const pwConfirm = el("input", {
        name: "confirm",
        type: "password",
        value: draft.confirm,
        autocomplete: "new-password",
        minlength: 8,
        required: true,
        placeholder: t("再次输入密码"),
      });
      const strengthText = el("small", { class: "hint" });
      const strengthBars = el("div", { class: "strength-bars" }, el("i"), el("i"), el("i"));
      const updateStrength = () => {
        const s = passwordScore(pwInput.value);
        strengthText.textContent = s.label;
        strengthBars.dataset.level = String(s.level || 0);
        strengthBars.dataset.tone = s.tone || "";
      };
      pwInput.addEventListener("input", updateStrength);
      updateStrength();

      const toggleBtn = el(
        "button",
        {
          type: "button",
          class: "password-toggle",
          "aria-pressed": "false",
          onclick: () => {
            const visible = pwInput.type === "password";
            pwInput.type = visible ? "text" : "password";
            pwConfirm.type = visible ? "text" : "password";
            toggleBtn.textContent = visible ? t("隐藏") : t("显示");
            toggleBtn.setAttribute("aria-pressed", String(visible));
          },
        },
        t("显示"),
      );

      body = el(
        "form",
        {
          class: "flow",
          "aria-describedby": "setup-error",
          onsubmit: (e) => {
            e.preventDefault();
            showErr("");
            const u = userInput.value.trim();
            const pw = pwInput.value;
            const cf = pwConfirm.value;
            if (!u) return showErr(t("请填写管理员登录名。"));
            if (pw.length < 8) return showErr(t("密码长度需至少 8 位。"));
            if (pw !== cf) return showErr(t("两次输入的密码不一致。"));
            draft.username = u;
            draft.name = nameInput.value.trim() || u;
            draft.password = pw;
            draft.confirm = cf;
            step = 1;
            paint();
          },
        },
        el(
          "div",
          { class: "setup-intro" },
          el("h1", {}, t("欢迎使用汐音 Shione")),
          el(
            "p",
            { class: "muted" },
            t("无需手动编辑配置文件，两步即可完成初始化并开始代理节点检测。"),
          ),
        ),
        el(
          "div",
          { class: "field-grid" },
          el("label", {}, t("管理员登录名"), userInput),
          el("label", {}, t("显示名称"), nameInput),
        ),
        el(
          "div",
          { class: "password-field" },
          el("label", {}, t("设置登录密码"), pwInput),
          toggleBtn,
        ),
        el("div", { class: "strength-row" }, strengthBars, strengthText),
        el("label", {}, t("确认登录密码"), pwConfirm),
        errBox,
        el(
          "div",
          { class: "form-footer" },
          el("span", { class: "muted" }, t("完成后初始化入口将自动锁定。")),
          el(
            "button",
            { type: "submit", class: "primary btn-lg" },
            t("下一步：快捷配置"),
            icon("chevron"),
          ),
        ),
      );
    } else {
      const presetCards = presets.map((p) => {
        const checked = draft.presetIds.has(p.id);
        const cb = el("input", {
          type: "checkbox",
          checked,
          onchange: () => {
            if (cb.checked) draft.presetIds.add(p.id);
            else draft.presetIds.delete(p.id);
            card.classList.toggle("is-selected", cb.checked);
          },
        });
        const card = el(
          "div",
          { class: "preset-card" + (checked ? " is-selected" : "") },
          el(
            "label",
            { class: "preset-head" },
            cb,
            el(
              "div",
              { class: "preset-copy" },
              el("strong", {}, t(p.name)),
              el("small", { class: "muted" }, t(p.description)),
            ),
            el("span", { class: "chip" }, t("{0} 个目标", (p.targets || []).length)),
          ),
          el(
            "details",
            { class: "preset-urls" },
            el("summary", {}, t("查看包含的探测地址")),
            el(
              "ul",
              { class: "url-preview-list" },
              (p.targets || []).map((item) =>
                el(
                  "li",
                  {},
                  el("span", { class: "chip" }, item.service || item.purpose),
                  el("code", {}, item.url),
                ),
              ),
            ),
          ),
        );
        return card;
      });

      const retentionOptions = [
        [0, t("零存留"), t("不落盘历史，仅内存保留 15 分钟查看")],
        [7, t("7 天（默认）"), t("自动清理 7 天前已完成记录")],
        [30, t("30 天"), t("适合高频对比历史报告")],
        [-1, t("永久保留"), t("仅手动清理时删除")],
      ];
      const customDaysError = t("请输入 1–3650 之间的整数天数。");
      const customInput = el("input", {
        type: "number",
        min: 1,
        max: 3650,
        step: 1,
        value: draft.customDaysRaw,
      });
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
          draft.customDays = n;
          draft.retentionDays = n;
          fieldError(customInput, "");
          return true;
        }
        fieldError(customInput, customDaysError);
        return false;
      }
      const retTiles = retentionOptions.map(([val, label, desc]) =>
        el(
          "button",
          {
            type: "button",
            class: "retention-tile",
            "data-val": String(val),
            onclick: () => {
              draft.retentionDays = val;
              draft.useCustomDays = false;
              if (val > 0) {
                draft.customDays = val;
                draft.customDaysRaw = String(val);
                customInput.value = String(val);
              }
              fieldError(customInput, "");
              showErr("");
              syncRetentionUI();
            },
          },
          el("strong", {}, label),
          el("small", {}, desc),
        ),
      );
      function syncRetentionUI() {
        for (const tile of retTiles) {
          const active =
            !draft.useCustomDays && Number(tile.dataset.val) === draft.retentionDays;
          tile.classList.toggle("is-selected", active);
          tile.setAttribute("aria-pressed", String(active));
        }
      }
      const onCustomDaysEdit = (e) => {
        if (e.target !== customInput) return;
        draft.useCustomDays = true;
        draft.customDaysRaw = customInput.value;
        validateCustomDays();
        syncRetentionUI();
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
      if (draft.useCustomDays) validateCustomDays();
      syncRetentionUI();

      const tgTokenInput = el("input", {
        type: "password",
        value: draft.tgToken,
        placeholder: t("可选：BotFather 颁发的 Token"),
        oninput: () => (draft.tgToken = tgTokenInput.value.trim()),
      });
      const tgUserInput = el("input", {
        type: "text",
        value: draft.tgUsername,
        placeholder: t("可选：不含 @ 的机器人用户名"),
        oninput: () => (draft.tgUsername = tgUserInput.value.trim()),
      });
      const subUrlInput = el("input", {
        type: "url",
        value: draft.substoreUrl,
        placeholder: t("可选：例如 http://127.0.0.1:3001"),
        oninput: () => (draft.substoreUrl = subUrlInput.value.trim()),
      });

      const finishBtn = el(
        "button",
        { type: "submit", class: "primary btn-lg" },
        icon("check"),
        t("完成初始化并进入工作台"),
      );

      body = el(
        "form",
        {
          class: "flow",
          novalidate: true,
          "aria-describedby": "setup-error",
          onsubmit: async (e) => {
            e.preventDefault();
            showErr("");
            if (draft.useCustomDays && !validateCustomDays()) {
              showErr(customDaysError);
              customInput.focus();
              return;
            }
            finishBtn.disabled = true;
            finishBtn.setAttribute("aria-busy", "true");
            try {
              const payload = {
                username: draft.username,
                name: draft.name,
                password: draft.password,
                preset_ids: [...draft.presetIds],
                ...(draft.probePresetIds.size
                  ? { probe_preset_ids: [...draft.probePresetIds] }
                  : {}),
                retention_days: draft.retentionDays,
              };
              if (draft.tgToken) {
                payload.telegram = {
                  token: draft.tgToken,
                  username: draft.tgUsername,
                };
              }
              if (draft.substoreUrl) {
                payload.substore = {
                  base_url: draft.substoreUrl,
                  target: "ClashMeta",
                  convert_content: true,
                  timeout_seconds: 30,
                };
              }
              await post("/v1/setup/complete", payload);
              show(t("初始化完成，欢迎使用汐音工作台！"));
              await onComplete();
            } catch (err) {
              showErr(err.message || t("初始化失败，请检查配置后重试。"));
            } finally {
              finishBtn.disabled = false;
              finishBtn.removeAttribute("aria-busy");
            }
          },
        },
        el(
          "div",
          { class: "setup-intro" },
          el("h1", {}, t("开箱配置")),
          el(
            "p",
            { class: "muted" },
            t("所有选项后续均可在「管理」页面随时修改并即时生效。"),
          ),
        ),
        el(
          "section",
          { class: "setup-section" },
          el("h2", {}, icon("target", "icon section-icon"), t("推荐检测目标预设")),
          el(
            "p",
            { class: "muted" },
            t("勾选后将自动配置对应公共探测地址（含轻量 HTTP/API 流媒体与 AI 解锁），立即可开始节点测试；也可全部取消稍后手动填写。"),
          ),
          el("div", { class: "preset-list" }, presetCards),
        ),
        probePacks.length > 0 &&
          el(
            "details",
            { class: "fold-card" },
            el(
              "summary",
              {},
              t("可选：分区域流媒体与 AI 解锁预设包（共 {0} 个分区，可稍后启用）", probePacks.length),
            ),
            el(
              "div",
              { class: "setup-probe-grid" },
              probePacks.map((pack) => {
                const checked = draft.probePresetIds.has(pack.id);
                const cb = el("input", {
                  type: "checkbox",
                  checked,
                  onchange: () => {
                    if (cb.checked) draft.probePresetIds.add(pack.id);
                    else draft.probePresetIds.delete(pack.id);
                    tile.classList.toggle("is-selected", cb.checked);
                  },
                });
                const tile = el(
                  "label",
                  { class: "setup-probe-tile" + (checked ? " is-selected" : "") },
                  cb,
                  el(
                    "div",
                    { class: "setup-probe-copy" },
                    el("strong", {}, t(pack.name)),
                    el("small", { class: "muted" }, t("{0} 项服务", (pack.probes || []).length)),
                  ),
                );
                return tile;
              }),
            ),
          ),
        el(
          "section",
          { class: "setup-section" },
          el("h2", {}, icon("shield", "icon section-icon"), t("测试记录留存策略")),
          el("div", { class: "retention-grid" }, retTiles),
          customDaysRow,
        ),
        el(
          "details",
          { class: "fold-card" },
          el("summary", {}, t("可选集成：Telegram 机器人与 Sub-Store（可稍后配置）")),
          el(
            "div",
            { class: "field-grid" },
            el("label", {}, t("Telegram Bot Token"), tgTokenInput),
            el("label", {}, t("机器人用户名"), tgUserInput),
          ),
          el("label", {}, t("Sub-Store 服务地址"), subUrlInput),
          note(t("留空将直接内置解析订阅与分享链接，不影响开箱使用。"), "plain"),
        ),
        errBox,
        el(
          "div",
          { class: "form-footer" },
          el(
            "button",
            {
              type: "button",
              class: "secondary",
              onclick: () => {
                step = 0;
                paint();
              },
            },
            icon("back"),
            t("上一步"),
          ),
          finishBtn,
        ),
      );
    }

    container.replaceChildren(
      el("main", { class: "setup-main" }, el("div", { class: "setup-card" }, header(), stepBar(), body)),
    );
    window.dispatchEvent(new Event("tide-paint-theme"));
  }

  paint();
}
