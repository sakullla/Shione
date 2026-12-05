const { chromium } = require(process.argv[3]);
const assert = require("node:assert/strict");
const path = require("node:path");
const { createHmac } = require("node:crypto");
function signedLaunch(start) {
  const fields = new URLSearchParams({
    auth_date: String(Math.floor(Date.now() / 1000)),
    start_param: start,
    user: JSON.stringify({ id: 321 }),
  });
  const key = createHmac("sha256", "WebAppData")
    .update(process.env.TIDEECHO_FIXTURE_TOKEN)
    .digest();
  const data = Array.from(fields, ([key, value]) => key + "=" + value).join(
    "\n",
  );
  fields.set("hash", createHmac("sha256", key).update(data).digest("hex"));
  return fields.toString();
}
async function openNav(page, name) {
  const nav = page.locator("#nav");
  const destination = nav.getByRole("link", { name, exact: true });
  if (!(await destination.isVisible()))
    await nav.getByRole("button", { name: "更多" }).click();
  await destination.click();
}
async function verifyProxyAndDiscard(page, rule) {
  const proxy = new URL(process.env.TIDEECHO_FIXTURE_SUB);
  proxy.protocol = rule ? "https" : "http";
  proxy.username = "fixture";
  proxy.password = "fixture";
  proxy.search = "?flow=proxy";
  proxy.hash = "office-node";
  await page.getByLabel("订阅或节点配置").fill(proxy.href);
  await page.getByLabel("HTTP(S) 地址用途").selectOption("share_links");
  const response = page.waitForResponse(
    (r) => r.request().method() === "POST" && r.url().endsWith("/v1/preview"),
  );
  await page.getByRole("button", { name: "预览节点与额度" }).click();
  const preview = await (await response).json();
  assert.equal(preview.valid, 1);
  assert.equal(preview.nodes[0].name, "office-node");
  await page.locator(".preview-drawer").waitFor();
  // Legacy draft bookmark still restores the confirmation view cleanly.
  const other = await page.context().newPage();
  const draftURL = process.argv[2] + "/#draft/" + preview.draft_id;
  await other.goto(draftURL);
  await other.getByRole("heading", { name: "提交前确认" }).waitFor();
  const canceled = other.waitForResponse(
    (r) =>
      r.request().method() === "DELETE" &&
      r.url().endsWith("/v1/drafts/" + preview.draft_id),
  );
  await other.getByRole("button", { name: "取消草稿" }).click();
  assert.equal((await canceled).status(), 200);
  await other.getByRole("heading", { name: "检测工作台" }).waitFor();
  await other.goto(draftURL);
  await other.getByText(/此记录不存在或已不可访问/).waitFor();
  assert.equal(
    await other.getByRole("button", { name: "确认并开始测试" }).count(),
    0,
  );
  await other.close();
  await page.getByRole("button", { name: "关闭预览" }).click();
  // Clear input so the workbench dirty-guard returns to clean before navigation.
  const clearBtn = page.getByRole("button", { name: "清空输入" });
  if (await clearBtn.isVisible()) await clearBtn.click();
}
// Reverse backend onboarding: address validation, one-time commands, enrollment
// picked up by the 10 s refresh, agent row labels, and code revocation.
async function verifyAgentOnboarding(page) {
  const base = process.argv[2];
  await page.goto(base + "/#admin/backends");
  await page.getByRole("heading", { name: "反向节点接入" }).waitFor();
  // Only published release tags pin the image; other builds use latest.
  const tags = await page.evaluate(async () => {
    const { agentImageTag } = await import("/assets/settings.js");
    return ["v1.2.3", "v1.2.3-rc.1", "dev", "", "v1.2.3-4-gabc1234", "v1.2.3-dirty", "1.2.3", "main"].map(agentImageTag);
  });
  assert.deepEqual(tags, ["v1.2.3", "v1.2.3-rc.1", "latest", "latest", "latest", "latest", "latest", "latest"]);
  // Target keys match regardless of case and separators; strict mode rejects
  // unknown keys instead of dropping them.
  const mapped = await page.evaluate(async () => {
    const { toBackendTarget } = await import("/assets/settings.js");
    const strictErr = (x) => {
      try {
        toBackendTarget(x, true);
        return "";
      } catch (e) {
        return e.message;
      }
    };
    return {
      camel: toBackendTarget({ purpose: "download", Url: "https://d.example/x", sizeBytes: 5, itemId: "a", "http-header": "H: v" }, true),
      snake: toBackendTarget({ purpose: "download", url: "https://d.example/x", size_bytes: 5 }, true),
      unknown: strictErr({ purpose: "latency", url: "https://d.example/", size: 5 }),
      scalar: strictErr("x"),
      lenient: toBackendTarget({ purpose: "latency", extra: 1 }),
    };
  });
  assert.deepEqual(mapped.camel, { Purpose: "download", URL: "https://d.example/x", SizeBytes: 5, ItemID: "a", HTTPHeader: "H: v" });
  assert.deepEqual(mapped.snake, { Purpose: "download", URL: "https://d.example/x", SizeBytes: 5 });
  assert.match(mapped.unknown, /未知字段「size」/);
  assert.match(mapped.scalar, /JSON 对象/);
  assert.deepEqual(mapped.lenient, { Purpose: "latency" });
  // Guided onboarding modal offers reverse, remote, and local executor choices.
  await page.getByRole("button", { name: "添加执行节点" }).click();
  const onboardDialog = page.getByRole("dialog", { name: "添加执行节点" });
  await onboardDialog.waitFor();
  await onboardDialog.getByRole("button", { name: /反向回连节点/ }).click();
  await onboardDialog.waitFor({ state: "detached" });
  const server = page.getByLabel("控制端地址");
  assert.equal(await server.inputValue(), new URL(base).origin);
  // The fixture is served over http, so the plaintext warning is shown.
  await page.getByText(/明文传输/).waitFor();
  let created = 0;
  const countCreate = (r) => {
    if (r.method() === "POST" && r.url().endsWith("/v1/admin/agent-enrollments"))
      created++;
  };
  page.on("request", countCreate);
  for (const bad of ["ftp://shione.example", "shione.example", "https://a.example/?x=1"]) {
    await server.fill(bad);
    await page.locator("#content .note.bad").filter({ hasText: "绝对地址" }).waitFor();
    await page.getByRole("button", { name: "生成接入命令" }).click();
    await page.getByRole("alert").filter({ hasText: "绝对地址" }).waitFor();
  }
  assert.equal(created, 0);
  await server.fill("https://shione.example/base/");
  assert.equal(await page.getByText(/明文传输/).count(), 0);
  const generate = async (name, ttl) => {
    await page.getByLabel("节点名称").fill(name);
    await page.getByLabel("注册码有效期").selectOption(ttl);
    const response = page.waitForResponse(
      (r) => r.url().endsWith("/v1/admin/agent-enrollments") && r.request().method() === "POST",
    );
    await page.getByRole("button", { name: "生成接入命令" }).click();
    const issued = await (await response).json();
    assert.match(issued.code, /^shn_/);
    await page.getByText(/注册码只显示一次/).waitFor();
    return issued;
  };
  const issued = await generate("家里的执行机", "168");
  if (process.env.TIDEECHO_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.TIDEECHO_SCREENSHOT_DIR, "admin-agent.png"),
      fullPage: true,
    });
  page.off("request", countCreate);
  assert.equal(created, 1);
  const blocks = page.locator(".agent-result pre");
  const docker = await blocks.nth(0).innerText();
  const shell = await blocks.nth(1).innerText();
  // The commands use the lightweight agent image the server issued.
  const image = "ghcr.io/sakullla/shione-agent:latest";
  assert.equal(issued.commands.image, image);
  assert.equal(
    docker,
    `docker run --rm -v shione-agent:/var/lib/shione ${image} enroll --server 'https://shione.example/base' --code '${issued.code}' && docker run -d --name shione-agent --init --restart unless-stopped -v shione-agent:/var/lib/shione ${image}`,
  );
  assert.equal(
    shell,
    `curl -fsSL 'https://shione.example/base/install/agent.sh' | sudo sh -s -- --server 'https://shione.example/base' --code '${issued.code}'`,
  );
  await page.context().grantPermissions(["clipboard-read", "clipboard-write"], { origin: base });
  await page
    .locator(".agent-result")
    .getByRole("button", { name: "复制命令" })
    .nth(1)
    .click();
  await page.locator("#notice").filter({ hasText: "已复制 Shell 命令" }).waitFor();
  assert.equal(await page.evaluate(() => navigator.clipboard.readText()), shell);
  const pending = page.locator(".list-row").filter({ hasText: "家里的执行机" });
  await pending.getByText(/有效期至/).waitFor();
  assert(!(await page.locator(".list").allInnerTexts()).join("\n").includes(issued.code));

  // An agent redeems the code; the open page picks the backend up by itself.
  const enrolled = await page.request.post(base + "/v1/agent/enroll", {
    headers: { Authorization: "Enrollment " + issued.code },
    data: { hostname: "nas", version: "v9.9.9", platform: "linux/arm64" },
  });
  assert.equal(enrolled.status(), 200, await enrolled.text());
  const backendID = (await enrolled.json()).backend_id;
  const row = page
    .locator(".list-row")
    .filter({ hasText: "家里的执行机" })
    .filter({ hasText: "反向执行" });
  await row.waitFor({ timeout: 25000 });
  await row.getByText("反向", { exact: true }).waitFor();
  await row.getByText(/尚未连接 · 版本 v9\.9\.9 · linux\/arm64/).waitFor();
  await row.getByText("离线", { exact: true }).waitFor();
  // Enrolled without the lightweight build header: a main-program agent,
  // flagged with its migration commands (no new code needed).
  await row.getByText("建议迁移").waitFor();
  await row.locator(".agent-migration summary").click();
  const migration = await row.locator(".agent-migration pre").allInnerTexts();
  assert.equal(migration.length, 2);
  assert.match(migration[0], /^docker pull ghcr\.io\/sakullla\/shione-agent:\S+ && docker rm -f shione-agent && docker run -d /);
  assert.doesNotMatch(migration[0], /--code/);
  assert.match(migration[1], /install\/agent\.sh' \| sudo sh -s --$/);
  await row.locator(".agent-migration summary").click();
  // Hiding a backend marks the row and reaches the API; unhiding clears it.
  const hideSaved = page.waitForResponse(
    (r) => r.url().endsWith("/v1/admin/backends") && r.request().method() === "POST",
  );
  await row.getByRole("button", { name: "隐藏", exact: true }).click();
  assert.equal((await hideSaved).status(), 200);
  await row.locator(".backend-hidden-badge").filter({ hasText: "已隐藏" }).waitFor();
  const hiddenView = (await (await page.request.get(base + "/v1/admin/backends")).json()).backends.find(
    (b) => b.id === backendID,
  );
  assert.equal(hiddenView.hidden, true);
  assert.equal(hiddenView.name, "家里的执行机");
  if (process.env.TIDEECHO_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.TIDEECHO_SCREENSHOT_DIR, "admin-agent-hidden.png"),
      fullPage: true,
    });
  await row.getByRole("button", { name: "取消隐藏" }).click();
  await row.locator(".backend-hidden-badge").waitFor({ state: "detached" });
  assert.equal(
    (await (await page.request.get(base + "/v1/admin/backends")).json()).backends.find((b) => b.id === backendID)
      .hidden || false,
    false,
  );
  if (process.env.TIDEECHO_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.TIDEECHO_SCREENSHOT_DIR, "admin-agent-row.png"),
      fullPage: true,
    });
  const view = (await (await page.request.get(base + "/v1/admin/backends")).json()).backends.find(
    (b) => b.id === backendID,
  );
  assert.equal(view.kind, "agent");
  assert.equal(await row.getByText("未配置检测目标").count(), view.targets_missing ? 1 : 0);
  // The sidebar badge follows the polled backend count.
  const backendCount = (await (await page.request.get(base + "/v1/admin/backends")).json()).backends.length;
  await page
    .locator(".admin-nav")
    .getByRole("tab", { name: /执行节点/ })
    .locator(".admin-nav-badge")
    .filter({ hasText: new RegExp("^" + backendCount + "$") })
    .waitFor();
  // The used code leaves the unused list and its commands are withdrawn.
  assert.equal(await page.locator(".agent-result pre").count(), 0);
  assert.equal(await page.locator(".list-row").filter({ hasText: "有效期至" }).count(), 0);

  // An agent without targets is flagged (3-part fixed-footer modal editor).
  const backendDialog = page.getByRole("dialog", { name: "编辑执行节点" });
  await row.getByRole("button", { name: "编辑" }).click();
  await backendDialog.waitFor();
  // Fixed footer sits outside the scroll container and body has no horizontal overflow.
  const modalLayout = await backendDialog.evaluate((d) => {
    const body = d.querySelector(".modal-edit-body");
    const footer = d.querySelector(".modal-edit-footer");
    return {
      hasHead: Boolean(d.querySelector(".modal-edit-head")),
      hasBody: Boolean(body),
      hasFooter: Boolean(footer && !footer.hidden),
      footerOutsideBody: Boolean(body && footer && !body.contains(footer)),
      noHorizontalOverflow: Boolean(body && body.scrollWidth <= body.clientWidth + 1),
    };
  });
  assert.deepEqual(modalLayout, {
    hasHead: true,
    hasBody: true,
    hasFooter: true,
    footerOutsideBody: true,
    noHorizontalOverflow: true,
  });
  assert(await backendDialog.locator("select[name=kind]").isDisabled());
  await backendDialog.getByRole("button", { name: "JSON 模式" }).click();
  await backendDialog.locator("textarea[name=targets]").fill("");
  const cleared = page.waitForResponse(
    (r) => r.url().endsWith("/v1/admin/backends") && r.request().method() === "POST",
  );
  await backendDialog.getByRole("button", { name: "保存修改" }).click();
  assert.equal((await cleared).status(), 200);
  await backendDialog.waitFor({ state: "detached" });
  await page
    .locator(".list-row")
    .filter({ hasText: "家里的执行机" })
    .getByText("未配置检测目标")
    .waitFor();

  // Recommended presets fill the agent's targets without hand-written JSON.
  await row.getByRole("button", { name: "编辑" }).click();
  await backendDialog.waitFor();
  const targetsArea = backendDialog.locator("textarea[name=targets]");
  assert.equal(await targetsArea.inputValue(), "");
  await backendDialog.getByRole("button", { name: "基础连通性与出口归属" }).click();
  await backendDialog.getByRole("button", { name: "一键填入全部推荐" }).click();
  const filled = JSON.parse(await targetsArea.inputValue());
  assert.equal(filled.length, 16);
  assert.equal(new Set(filled.map((x) => x.purpose + x.service + x.url)).size, 16);
  // Applying the same preset twice adds nothing.
  await backendDialog.getByRole("button", { name: "带宽测速（下载与上传）" }).click();
  await page.locator("#notice").filter({ hasText: "已全部在列表中" }).waitFor();
  assert.equal(JSON.parse(await targetsArea.inputValue()).length, 16);
  const saved = page.waitForResponse(
    (r) => r.url().endsWith("/v1/admin/backends") && r.request().method() === "POST",
  );
  await backendDialog.getByRole("button", { name: "保存修改" }).click();
  assert.equal((await saved).status(), 200);
  await backendDialog.waitFor({ state: "detached" });
  await page
    .locator(".list-row")
    .filter({ hasText: "家里的执行机" })
    .getByText("16 个目标")
    .waitFor();
  assert.equal(await row.getByText("未配置检测目标").count(), 0);
  const withTargets = (await (await page.request.get(base + "/v1/admin/backends")).json()).backends.find(
    (b) => b.id === backendID,
  );
  assert(!withTargets.targets_missing);
  const stored = withTargets.targets || [];
  assert.equal(stored.length, 16);
  assert(
    stored.some(
      (x) =>
        x.purpose === "download" &&
        x.url === "https://speed.cloudflare.com/__down?bytes=104857600" &&
        !x.size_bytes,
    ),
  );
  assert(
    stored.some(
      (x) =>
        x.purpose === "upload" &&
        x.url === "https://speed.cloudflare.com/__up" &&
        !x.size_bytes,
    ),
  );
  assert(stored.some((x) => x.purpose === "service" && x.service === "netflix"));
  // Editing again round-trips the listed form without losing targets.
  await row.getByRole("button", { name: "编辑" }).click();
  await backendDialog.waitFor();
  const resaved = page.waitForResponse(
    (r) => r.url().endsWith("/v1/admin/backends") && r.request().method() === "POST",
  );
  await backendDialog.getByRole("button", { name: "保存修改" }).click();
  assert.equal((await resaved).status(), 200);
  await backendDialog.waitFor({ state: "detached" });
  const again = (await (await page.request.get(base + "/v1/admin/backends")).json()).backends.find(
    (b) => b.id === backendID,
  );
  assert.deepEqual(again.targets, stored);
  // The edit modal explains shared target hot-sync vs per-agent overrides, and
  // an unknown target key is rejected with its name instead of being dropped.
  await row.getByRole("button", { name: "编辑" }).click();
  await backendDialog.waitFor();
  await backendDialog
    .locator(".note")
    .filter({ hasText: "沿用全局目标的在线反向节点" })
    .waitFor();
  let posted = 0;
  const countPost = (r) => {
    if (r.method() === "POST" && r.url().endsWith("/v1/admin/backends")) posted++;
  };
  page.on("request", countPost);
  await backendDialog.getByRole("button", { name: "JSON 模式" }).click();
  await targetsArea.fill('[{"purpose":"latency","url":"https://d.example/","bogus":1}]');
  await backendDialog.getByRole("button", { name: "保存修改" }).click();
  await backendDialog.getByRole("alert").filter({ hasText: "未知字段「bogus」" }).waitFor();
  page.off("request", countPost);
  assert.equal(posted, 0);
  await backendDialog.getByRole("button", { name: "取消", exact: true }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "放弃修改" }).click();
  await backendDialog.waitFor({ state: "detached" });

  await page.getByRole("button", { name: "生成注册码" }).click();
  await page.getByLabel("控制端地址").fill("https://shione.example");
  await generate("待撤销的码", "1");
  // In-page backend actions keep the one-time command on screen.
  await row.getByRole("button", { name: "探活" }).click();
  await page.locator("#notice").filter({ hasText: /探活失败|节点在线/ }).waitFor();
  assert.equal(await page.locator(".agent-result pre").count(), 2);
  const revocable = page.locator(".list-row").filter({ hasText: "待撤销的码" });
  await revocable.getByRole("button", { name: "撤销" }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "确认撤销" }).click();
  await revocable.waitFor({ state: "detached" });
  await page.getByText("暂无未使用的注册码。").waitFor();
  assert.equal(await page.locator(".agent-result pre").count(), 0);
  // Testing module: shared targets hot-sync note, on-demand 13-region preset
  // library modal, and 3-tab Studio Custom Probe modal.
  await page.locator(".admin-nav").getByRole("tab", { name: /检测与测速/ }).click();
  await page
    .locator("#content .note")
    .filter({ hasText: "沿用全局目标的在线反向节点" })
    .waitFor();
  await page.locator(".admin-subtabs").getByRole("tab", { name: /流媒体与自定义解锁/ }).click();
  await page.getByRole("button", { name: "区域预设库（13 分区）" }).click();
  const packsDialog = page.getByRole("dialog", { name: "分区域流媒体与 AI 解锁预设库" });
  await packsDialog.waitFor();
  await packsDialog.locator(".probe-pack-grid").waitFor();
  await packsDialog.getByRole("button", { name: "关闭", exact: true }).click();
  await packsDialog.waitFor({ state: "detached" });

  await page.getByRole("button", { name: "新建规则" }).first().click();
  const probeDialog = page.getByRole("dialog", { name: "新建自定义探测规则" });
  await probeDialog.waitFor();
  await probeDialog.locator(".studio-url-row").waitFor();
  await probeDialog.getByRole("tab", { name: /2\. 判定规则与地区/ }).click();
  await probeDialog.locator(".studio-tier-switcher").waitFor();
  await probeDialog.getByRole("tab", { name: /完整解锁/ }).waitFor();
  await probeDialog.getByRole("tab", { name: /地区受限/ }).waitFor();
  await probeDialog.getByRole("tab", { name: /部分解锁/ }).waitFor();
  await probeDialog.getByRole("tab", { name: /3\. 在线试测/ }).click();
  await probeDialog.getByRole("heading", { name: "在线规则试测器" }).waitFor();
  await probeDialog.getByRole("button", { name: "取消", exact: true }).click();
  await probeDialog.waitFor({ state: "detached" });

  await page.locator(".admin-nav").getByRole("tab", { name: /报告与隐私/ }).click();
  await page.getByRole("heading", { name: "PNG 报告默认外观" }).waitFor();
}
// Shared building blocks in ui.js: field-level errors, number validation,
// unsaved-change marking, back link and status names.
async function verifyBaselineHelpers(page) {
  const checks = await page.evaluate(async () => {
    const ui = await import("/assets/ui.js");
    const box = document.createElement("div");
    const n = ui.input("timeout", "number", "999", { min: 5, max: 300, step: 1 });
    const req = ui.input("name", "text", "", { required: true });
    const free = ui.input("free", "number", "", {});
    box.append(ui.field("超时", n), ui.field("名称", req), ui.field("自由", free));
    document.body.append(box);
    const first = ui.validateNumbers(box, { focus: false });
    const out = {
      first: first === n,
      invalid: [n.getAttribute("aria-invalid"), req.getAttribute("aria-invalid"), free.getAttribute("aria-invalid")],
      message: box.querySelector(".field-error")?.textContent,
      described: document.getElementById(n.getAttribute("aria-describedby"))?.textContent,
    };
    n.value = "30";
    req.value = "ok";
    out.after = ui.validateNumbers(box, { focus: false });
    out.cleared = box.querySelectorAll(".field-error").length;
    ui.fieldError(req, "自定义错误");
    ui.clearFieldErrors(box);
    out.clearedAll = box.querySelectorAll(".field-error, [aria-invalid]").length;
    box.remove();
    const h = ui.head("标题", "", { back: ["返回历史", "history"] }, ui.btn("操作", () => {}));
    out.back = [h.querySelector(".page-back")?.getAttribute("href"), h.querySelector(".page-back")?.textContent];
    out.backBeforeTitle = h.firstChild.firstChild.classList.contains("page-back");
    out.actions = h.querySelector(".actions").textContent;
    out.state = [ui.statusName("reconciling"), ui.tone("reconciling")];
    out.skeletons = ["list", "report", "form", ""].map((k) => ui.skeleton(k).className);
    return out;
  });
  assert.equal(checks.first, true);
  assert.deepEqual(checks.invalid, ["true", "true", null]);
  assert.match(checks.message, /5–300/);
  assert.match(checks.described, /5–300/);
  assert.equal(checks.after, null);
  assert.equal(checks.cleared, 0);
  assert.equal(checks.clearedAll, 0);
  assert.deepEqual(checks.back, ["#history", "返回历史"]);
  assert.equal(checks.backBeforeTitle, true);
  assert.equal(checks.actions, "操作");
  assert.deepEqual(checks.state, ["核对中", "warn"]);
  assert.deepEqual(checks.skeletons, ["skeleton sk-list-page", "skeleton sk-report-page", "skeleton sk-form-page", "skeleton"]);
  // form() marks itself dirty on user input and clean after a successful
  // submit; search-style forms opt out.
  await page.evaluate(async () => {
    const ui = await import("/assets/ui.js");
    const guarded = ui.form(
      async () => new Promise((r) => setTimeout(r, 50)),
      ui.field("守卫输入", ui.input("guarded")),
      ui.submit("保存守卫表单"),
    );
    guarded.id = "guard-probe";
    const open = ui.form(async () => {}, { dirtyGuard: false }, ui.field("筛选输入", ui.input("open")));
    open.id = "open-probe";
    document.querySelector("#content").append(guarded, open);
  });
  await page.getByLabel("筛选输入").fill("x");
  assert.equal(await page.locator("#open-probe").getAttribute("data-dirty"), null);
  await page.getByLabel("守卫输入").fill("x");
  assert.equal(await page.locator("#guard-probe").getAttribute("data-dirty"), "true");
  await page.getByRole("button", { name: "保存守卫表单" }).click();
  await page.locator("#guard-probe:not([data-dirty])").waitFor();
  await page.evaluate(() => {
    document.querySelector("#guard-probe").remove();
    document.querySelector("#open-probe").remove();
  });
}
// Same-row controls share one height (R1); measured in the workbench's
// parameters pane where a select sits next to a number input.
async function verifyControlHeights(page, expected) {
  await page.getByRole("tab", { name: /参数与排序/ }).click();
  const pane = page.locator("#wb-pane-params");
  await pane.waitFor();
  const heights = await pane.evaluate((n) =>
    [...n.querySelectorAll(".field-grid > label > select, .field-grid > label > input:not([type=checkbox]):not([type=radio])")]
      .filter((c) => c.getClientRects().length)
      .map((c) => [c.tagName, c.getBoundingClientRect().height]),
  );
  assert(heights.some(([tag]) => tag === "SELECT"), JSON.stringify(heights));
  assert(heights.some(([tag]) => tag === "INPUT"), JSON.stringify(heights));
  const values = heights.map(([, h]) => h);
  assert(Math.max(...values) - Math.min(...values) <= 1, JSON.stringify(heights));
  if (expected) assert(Math.abs(values[0] - expected) <= 1, JSON.stringify(heights));
}
// New-test dual-column workbench (#new): visual scene cards, progressive-
// disclosure customization tabs, conditional bandwidth controls, sticky live
// summary aside, and field-level checks before anything is sent.
async function verifyWorkbench(page) {
  const root = page.locator(".workbench-root");
  const summary = root.locator(".workbench-summary-card");
  const desktopStart = summary.locator("button[data-main]");
  await root.locator(".workbench-grid").waitFor();
  assert.equal(await root.locator("h2").filter({ hasText: "单页直测工作台" }).count(), 0);
  // Visual scene cards render and customization starts collapsed for focus.
  assert((await root.locator(".scene-card").count()) >= 1);
  assert.equal(
    await root.getByRole("button", { name: "展开微调" }).getAttribute("aria-expanded"),
    "false",
  );
  // The back link sits above the page title, not among the actions.
  const back = page.locator(".page-head .page-back");
  assert.equal(await back.textContent(), "返回工作台");
  assert.equal(await back.getAttribute("href"), "#home");
  assert.equal(await page.locator(".page-head .actions a").count(), 0);
  // Conditional bandwidth parameters stay hidden when download/upload speed items are not selected.
  await root.getByRole("tab", { name: /参数与排序/ }).click();
  assert.equal(
    await root.getByRole("button", { name: "收起微调" }).getAttribute("aria-expanded"),
    "true",
  );
  assert.equal(await root.locator(".param-context-box").isVisible(), false);
  // If bandwidth.download is available on the selected backend, checking it reveals bandwidth duration controls.
  await root.getByRole("tab", { name: /检测项目/ }).click();
  const dlItem = root.locator('input[name="items"][value="bandwidth.download"]');
  if (await dlItem.count()) {
    const dlWas = await dlItem.isChecked();
    await dlItem.check();
    await root.getByRole("tab", { name: /参数与排序/ }).click();
    assert.equal(await root.locator(".param-context-box").isVisible(), true);
    await root.getByRole("tab", { name: /检测项目/ }).click();
    await dlItem.setChecked(dlWas);
  }
  // Live item search filters the checks list and can be cleared.
  const itemSearch = root.getByLabel("搜索检测项目");
  await itemSearch.fill("___no_such_item___");
  await root.getByText("没有匹配的检测项目。").waitFor();
  await root.getByRole("button", { name: "清除搜索" }).click();
  // The sticky summary follows item and backend changes immediately.
  const itemCount = async () => Number((/(\d+) 项检测/.exec(await summary.innerText()) || [])[1]);
  const before = await itemCount();
  const itemID = await root.locator('input[name="items"]:checked').first().getAttribute("value");
  const firstItem = root.locator(`input[name="items"][value="${itemID}"]`);
  await firstItem.uncheck();
  assert.equal(await itemCount(), before - 1);
  await firstItem.check();
  assert.equal(await itemCount(), before);
  // Backends are step 3, always on screen (N = 2 here).
  await root.locator(".backend-count").filter({ hasText: /最多 2/ }).waitFor();
  const remote = page.getByLabel(/未公布目录的远端/);
  const remoteWas = await remote.isChecked();
  await remote.setChecked(!remoteWas);
  assert.equal((await summary.innerText()).includes("未公布目录的远端"), !remoteWas);
  await remote.setChecked(remoteWas);
  assert.equal((await summary.innerText()).includes("未公布目录的远端"), remoteWas);
  assert.match(await summary.innerText(), /原提交顺序|节点名称|延迟升序|下载降序|上传降序|解锁数降序/);
  // Out-of-range numbers and an empty source stay on the page as field errors:
  // checkFields() opens the exact tab/fold, focuses the field, no task, no toast.
  let created = 0;
  const countTasks = (r) => {
    if (r.method() === "POST" && /\/v1\/(tasks|preview)$/.test(r.url())) created++;
  };
  page.on("request", countTasks);
  const source = page.getByLabel("订阅或节点配置");
  await source.fill("proxies:\n  - {name: check-node, type: socks5, server: 127.0.0.1, port: 1}");
  await root.getByRole("tab", { name: /参数与排序/ }).click();
  const advFold = root.locator("#wb-pane-params details.fold-card");
  if (!(await advFold.evaluate((d) => d.open))) {
    await advFold.locator("summary").click();
  }
  const timeout = page.getByLabel("总超时（秒）");
  await timeout.fill("999");
  await desktopStart.click();
  assert.equal(await timeout.getAttribute("aria-invalid"), "true");
  const describedBy = await timeout.getAttribute("aria-describedby");
  assert.match(await page.locator("#" + describedBy).innerText(), /5–300/);
  assert(await timeout.evaluate((n) => n === document.activeElement));
  await page.getByRole("button", { name: "预览节点与额度" }).click();
  assert(await timeout.evaluate((n) => n === document.activeElement));
  await timeout.fill("");
  assert.equal(await timeout.getAttribute("aria-invalid"), null);
  await source.fill("");
  await desktopStart.click();
  assert.equal(await source.getAttribute("aria-invalid"), "true");
  await root.locator(".field-error").filter({ hasText: "请添加订阅" }).waitFor();
  assert(await source.evaluate((n) => n === document.activeElement));
  await page.waitForTimeout(200);
  page.off("request", countTasks);
  assert.equal(created, 0);
  assert.equal(await page.locator("#notice").isVisible(), false);
  assert.equal(await root.locator(".diag-card").count(), 0);
  await verifyQuickFilter(page);
  // On desktop the sticky aside keeps Start reachable while scrolled; on mobile
  // the sticky bottom bar keeps Start visible above the bottom nav.
  const size = page.viewportSize();
  for (const viewport of [
    { width: 1440, height: 900 },
    { width: 390, height: 844 },
  ]) {
    await page.setViewportSize(viewport);
    for (const heading of ["检测内容", "执行后端"])
      await verifyStartReachable(page, heading, viewport);
    await verifyInjectedToast(page, viewport);
  }
  await page.setViewportSize(size);
}
// Quick filter (step 1): after the nodes are loaded once, the include field
// and the region tags change the hit count at once; a filter that keeps no
// node blocks Start with a reason.
async function verifyQuickFilter(page) {
  const root = page.locator(".workbench-root");
  const start = root.locator(".workbench-summary-card button[data-main]");
  const hit = root.locator(".quick-hit");
  await page
    .getByLabel("订阅或节点配置")
    .fill(
      [
        "proxies:",
        "  - {name: \"Hong Kong 01\", type: socks5, server: 127.0.0.1, port: 1}",
        "  - {name: \"日本 东京 02\", type: socks5, server: 127.0.0.1, port: 1}",
        "  - {name: \"JP Osaka 03\", type: socks5, server: 127.0.0.1, port: 1}",
        "  - {name: \"US 洛杉矶 04 过期\", type: socks5, server: 127.0.0.1, port: 1}",
        "  - {name: \"HK05-IPLC\", type: socks5, server: 127.0.0.1, port: 1}",
        "  - {name: \"Network Ukraine 06\", type: socks5, server: 127.0.0.1, port: 1}",
      ].join("\n"),
    );
  await hit.filter({ hasText: "载入节点后可实时查看命中数" }).waitFor();
  const loaded = page.waitForResponse(
    (r) => r.request().method() === "POST" && r.url().endsWith("/v1/preview"),
  );
  await hit.getByRole("button", { name: "载入节点" }).click();
  const preview = await (await loaded).json();
  assert.equal(preview.candidates.length, 6);
  await hit.filter({ hasText: "命中 6 / 共 6 个节点" }).waitFor();
  // Typing narrows the count without another request.
  let requests = 0;
  const count = (r) => {
    if (r.url().includes("/v1/preview")) requests++;
  };
  page.on("request", count);
  const include = page.getByLabel("包含（关键字或正则）");
  await include.fill("Hong Kong");
  await hit.filter({ hasText: "命中 1 / 共 6 个节点" }).waitFor();
  await include.fill("");
  await hit.filter({ hasText: "命中 6 / 共 6 个节点" }).waitFor();
  // Region tags come from the node names. Short codes only match as a whole
  // code: "HK05-IPLC" is Hong Kong, while "Network Ukraine" is neither
  // Taiwan (TW), Korea (KR) nor the UK.
  const japan = root.locator(".quick-tag[data-region=JP]");
  const hongKong = root.locator(".quick-tag[data-region=HK]");
  const tagText = async (tag) => (await tag.innerText()).replace(/\s+/g, " ").trim();
  assert.equal(await tagText(japan), "日本 2");
  assert.equal(await tagText(hongKong), "香港 2");
  assert.equal(await tagText(root.locator(".quick-tag[data-region=US]")), "美国 1");
  for (const code of ["KR", "TW", "GB", "SG", "DE"])
    assert.equal(await root.locator(".quick-tag[data-region=" + code + "]").isVisible(), false, code);
  await japan.click();
  assert.equal(await japan.getAttribute("aria-pressed"), "true");
  await hit.filter({ hasText: "命中 2 / 共 6 个节点" }).waitFor();
  // The tag is written into the include expression; tags add up (any
  // region matches) and click again to remove.
  assert.match(await include.inputValue(), /日本/);
  await hongKong.click();
  await hit.filter({ hasText: "命中 4 / 共 6 个节点" }).waitFor();
  await hongKong.click();
  assert.equal(await hongKong.getAttribute("aria-pressed"), "false");
  await hit.filter({ hasText: "命中 2 / 共 6 个节点" }).waitFor();
  assert.doesNotMatch(await include.inputValue(), /香港/);
  await page.getByLabel("排除（关键字或正则）").fill("osaka");
  await hit.filter({ hasText: "命中 1 / 共 6 个节点" }).waitFor();
  await root.locator(".quick-hit-list summary").click();
  assert.deepEqual(
    (await root.locator(".quick-hit-list li > span:first-child").allInnerTexts()).map((x) => x.trim()),
    ["日本 东京 02"],
  );
  // Nothing left: Start is disabled and says why.
  await include.fill("no-such-node");
  await hit.filter({ hasText: "命中 0 / 共 6 个节点" }).waitFor();
  assert.equal(await japan.getAttribute("aria-pressed"), "false");
  assert(await start.isDisabled());
  await root.locator(".launch-blockers").filter({ hasText: "筛选后没有命中节点" }).waitFor();
  // An invalid expression is reported in place.
  await include.fill("(");
  await root.locator(".launch-blockers").filter({ hasText: "正则表达式语法无效" }).waitFor();
  assert(await start.isDisabled());
  // Expressions the browser accepts but the server's RE2 rejects are
  // reported too, before anything is sent.
  for (const [pattern, reason] of [
    ["HK(?=0)", "前瞻/后顾"],
    ["(?<!Net)work", "前瞻/后顾"],
    ["(H)\\1", "反向引用"],
  ]) {
    await include.fill(pattern);
    await root.locator(".launch-blockers").filter({ hasText: reason }).waitFor();
    await hit.filter({ hasText: reason }).waitFor();
    assert(await start.isDisabled());
  }
  await root.getByRole("button", { name: "重置筛选" }).click();
  await hit.filter({ hasText: "命中 6 / 共 6 个节点" }).waitFor();
  assert.equal(await japan.getAttribute("aria-pressed"), "false");
  assert(await start.isEnabled());
  page.off("request", count);
  assert.equal(requests, 0);
  // A new source drops the loaded nodes.
  await page.getByRole("button", { name: "关闭预览" }).click();
  await page.getByLabel("订阅或节点配置").fill("");
  await hit.filter({ hasText: "载入节点后可实时查看命中数" }).waitFor();
}
// Backend selection with the default limit N = 1: picking a backend replaces
// the previous one, an empty selection or no checks disable Start with the
// reason, and a rule with more backends than allowed is cut down with a note.
async function verifyBackendLimitSingle(page) {
  const base = process.argv[2];
  await page.goto(base + "/#new");
  await page.getByRole("heading", { name: "新建测试" }).waitFor();
  const root = page.locator(".workbench-root");
  const start = root.locator(".workbench-summary-card button[data-main]");
  const blockers = root.locator(".workbench-summary-card .launch-blockers");
  await root.getByRole("heading", { name: "来源与快速筛选" }).waitFor();
  await root.getByRole("heading", { name: "检测内容" }).waitFor();
  await root.getByRole("heading", { name: "执行后端" }).waitFor();
  await root.locator(".backend-count").filter({ hasText: "已选 1 / 最多 1" }).waitFor();
  await root.locator(".backend-limit-note").filter({ hasText: "点选其他后端即替换" }).waitFor();
  const local = root.locator('input[name="backends"][value="local-fixture"]');
  const remote = root.locator('input[name="backends"][value="z-remote-fixture"]');
  const checked = () => root.locator('input[name="backends"]:checked').count();
  assert.equal(await checked(), 1);
  // Each backend card names its type, state and what it can run.
  const card = root.locator(".backend-card").filter({ hasText: "受控执行点" });
  assert.match(await card.innerText(), /本机/);
  assert.match(await card.innerText(), /在线/);
  await remote.check();
  assert.equal(await local.isChecked(), false);
  assert.equal(await checked(), 1);
  await local.check();
  assert.equal(await remote.isChecked(), false);
  assert.equal(await checked(), 1);
  assert.equal(await remote.isDisabled(), false);
  // No backend: Start is disabled and says why; picking one restores it.
  await local.uncheck();
  assert(await start.isDisabled());
  await blockers.filter({ hasText: "未选择执行后端" }).waitFor();
  await root.locator(".backend-count").filter({ hasText: "已选 0 / 最多 1" }).waitFor();
  await local.check();
  assert(await start.isEnabled());
  assert.equal(await blockers.isVisible(), false);
  // No check items: the same.
  await root.getByRole("tab", { name: /检测项目/ }).click();
  const items = await root.locator('input[name="items"]:checked').evaluateAll((n) => n.map((x) => x.value));
  assert(items.length > 0);
  await root.locator("#wb-pane-items").getByRole("button", { name: "清空", exact: true }).first().click();
  assert(await start.isDisabled());
  await blockers.filter({ hasText: "未选择检测项目" }).waitFor();
  for (const id of items) await root.locator(`input[name="items"][value="${id}"]`).check();
  assert(await start.isEnabled());
  if (process.env.TIDEECHO_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.TIDEECHO_SCREENSHOT_DIR, "new-backends-n1.png"),
      fullPage: true,
    });
  // A saved rule with three backends is cut to the limit with a note.
  await page.evaluate(async () => (await import("/assets/ui.js")).clearUnsaved(document.body));
  const pattern = /\/v1\/catalog(\?|$)/;
  await page.route(pattern, async (route) => {
    const response = await route.fetch();
    const json = await response.json();
    json.rules = [
      ...(json.rules || []),
      {
        id: "rule-three-backends",
        name: "三后端旧规则",
        owner_id: "someone-else",
        items: ["latency.tcp"],
        backends: ["local-fixture", "z-remote-fixture", "gone-backend"],
        filter: {},
        params: {},
      },
    ];
    await route.fulfill({ response, json });
  });
  await page.reload();
  await page.getByRole("heading", { name: "新建测试" }).waitFor();
  await root.locator(".scene-card").filter({ hasText: "三后端旧规则" }).click();
  await root
    .locator(".backend-adjust")
    .filter({ hasText: "已剔除 1 个离线或不可用的后端" })
    .filter({ hasText: "单次测试最多 1 个后端，已截断为 1 个" })
    .waitFor();
  await page.locator("#notice").filter({ hasText: "三后端旧规则" }).waitFor();
  assert.equal(await checked(), 1);
  assert(await local.isChecked());
  await page.unroute(pattern);
  while (await page.locator("#notice .toast-close").count())
    await page.locator("#notice .toast-close").first().click();
  await page.evaluate(async () => (await import("/assets/ui.js")).clearUnsaved(document.body));
}
// The administrator raises N on the Testing page: invalid values stay on the
// page with a field error, a valid one is saved and the workbench follows.
async function verifyMaxBackendsSetting(page, n) {
  const base = process.argv[2];
  await page.goto(base + "/#admin/testing/targets");
  const field = page.getByLabel("单次测试最多后端数");
  await field.waitFor();
  assert.equal(await field.inputValue(), "1");
  let puts = 0;
  const count = (r) => {
    if (r.method() === "PUT" && r.url().endsWith("/v1/admin/settings/task")) puts++;
  };
  page.on("request", count);
  await field.fill("0");
  await page.getByRole("button", { name: "保存上限" }).click();
  await page.locator(".field-error").filter({ hasText: "请输入不小于 1 的整数" }).waitFor();
  assert.equal(await field.getAttribute("aria-invalid"), "true");
  page.off("request", count);
  assert.equal(puts, 0);
  // The server refuses 0 as well.
  const refused = await page.evaluate(async () => {
    const { put } = await import("/assets/ui.js");
    try {
      await put("/v1/admin/settings/task", { max_backends: 0 });
      return "";
    } catch (e) {
      return e.message;
    }
  });
  assert(refused, "max_backends 0 must be refused");
  const saved = page.waitForResponse(
    (r) => r.url().endsWith("/v1/admin/settings/task") && r.request().method() === "PUT",
  );
  await field.fill(String(n));
  await page.getByRole("button", { name: "保存上限" }).click();
  assert.equal((await saved).status(), 200);
  await page.locator("#notice").filter({ hasText: "单次测试最多后端数已设为 " + n }).waitFor();
  const catalog = await (await page.request.get(base + "/v1/catalog")).json();
  assert.equal(catalog.max_backends, n);
  await page.goto(base + "/#new");
  await page.getByRole("heading", { name: "新建测试" }).waitFor();
  await page.locator(".backend-count").filter({ hasText: "最多 " + n }).waitFor();
}
// With N = 2 and three online backends, the third cannot be picked once two
// are selected; freeing one makes it selectable again.
async function verifyBackendCap(page) {
  const base = process.argv[2];
  await page.evaluate(async () => {
    const { post } = await import("/assets/ui.js");
    await post("/v1/admin/backends", {
      id: "y-remote-fixture",
      name: "第三远端",
      kind: "remote",
      state: "online",
      address: "http://127.0.0.1:1",
      max_concurrent_nodes: 1,
      targets: [],
    });
  });
  await page.reload();
  await page.getByRole("heading", { name: "新建测试" }).waitFor();
  const root = page.locator(".workbench-root");
  const box = (id) => root.locator(`input[name="backends"][value="${id}"]`);
  for (const id of ["local-fixture", "z-remote-fixture", "y-remote-fixture"]) await box(id).uncheck();
  await box("local-fixture").check();
  await box("z-remote-fixture").check();
  await root.locator(".backend-count").filter({ hasText: "已选 2 / 最多 2" }).waitFor();
  assert(await box("y-remote-fixture").isDisabled());
  assert.match(await root.locator(".backend-card.is-capped").innerText(), /第三远端/);
  await box("z-remote-fixture").uncheck();
  assert.equal(await box("y-remote-fixture").isDisabled(), false);
  await box("y-remote-fixture").check();
  assert.equal(await box("z-remote-fixture").isDisabled(), true);
  await page.evaluate(async () => {
    const ui = await import("/assets/ui.js");
    await ui.del("/v1/admin/backends/y-remote-fixture");
    ui.clearUnsaved(document.body);
  });
  await page.goto(base + "/#home");
  await page.getByRole("heading", { name: "检测工作台" }).waitFor();
}
// openReportWhenDone follows a started test to its report: the progress page
// offers "查看报告" once the task has ended.
async function openReportWhenDone(page, { keyboard = false, timeout = 40000 } = {}) {
  const report = page.getByRole("heading", { name: "检测报告" });
  const view = page.locator(".page-head .progress-head-actions").getByRole("button", { name: "查看报告" });
  await report.or(view).first().waitFor({ timeout });
  if (await report.isVisible()) return;
  if (keyboard) {
    await tabTo(page, view);
    await page.keyboard.press("Enter");
  } else await view.click();
  await report.waitFor({ timeout });
}
// Scrolls the heading to the top and checks that the active start button is
// fully visible, clear of the mobile bottom navigation and clickable.
async function verifyStartReachable(page, heading, viewport) {
  await page
    .getByRole("heading", { name: heading, exact: true })
    .evaluate((n) => n.scrollIntoView({ block: "start" }));
  await page.waitForTimeout(100);
  const start =
    viewport.width <= 960
      ? page.locator(".workbench-mobile-bar button[data-main]")
      : page.locator(".workbench-summary-card button[data-main]");
  const placement = await start.evaluate((b) => {
    const r = b.getBoundingClientRect();
    const nav = [...document.querySelectorAll(".sidebar nav")].find((n) => n.getClientRects().length);
    const navRect = nav?.getBoundingClientRect();
    const navTop = navRect && navRect.top > innerHeight / 2 ? navRect.top : innerHeight;
    const hit = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
    return {
      inside: r.top >= 0 && r.left >= 0 && r.bottom <= innerHeight && r.right <= innerWidth,
      clearOfNav: r.bottom <= navTop,
      hit: b === hit || b.contains(hit),
    };
  });
  assert.deepEqual(
    placement,
    { inside: true, clearOfNav: true, hit: true },
    JSON.stringify([viewport, heading]),
  );
  await start.click({ trial: true });
}
// A visible toast must not cover the active Start action (desktop summary Start
// button or mobile sticky .workbench-mobile-bar).
async function verifyToastClearsActionBar(page, text, viewport) {
  await page.locator("#notice").filter({ hasText: text }).waitFor();
  const mobile = viewport ? viewport.width <= 960 : (page.viewportSize()?.width ?? 1440) <= 960;
  const layout = await page.evaluate((isMobile) => {
    const toast = document.querySelector("#notice").getBoundingClientRect();
    const target = isMobile
      ? document.querySelector(".workbench-mobile-bar")
      : document.querySelector(".workbench-summary-card button[data-main]");
    const start = isMobile
      ? document.querySelector(".workbench-mobile-bar button[data-main]")
      : target;
    const box = target.getBoundingClientRect();
    const r = start.getBoundingClientRect();
    const hit = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
    const overlap =
      toast.left < box.right && box.left < toast.right && toast.top < box.bottom && box.top < toast.bottom;
    return {
      overlap,
      startHit: start === hit || start.contains(hit),
      toastInView: toast.top >= 0 && toast.bottom <= innerHeight,
    };
  }, mobile);
  assert.deepEqual(layout, { overlap: false, startHit: true, toastInView: true }, text);
}
// Shows a toast through the page's own ui.js and checks it against Start.
async function verifyInjectedToast(page, viewport) {
  await page.evaluate(async () => (await import("/assets/ui.js")).show("toast-over-bar-check"));
  await page.waitForTimeout(100);
  await verifyToastClearsActionBar(page, "toast-over-bar-check", viewport);
  while (await page.locator("#notice .toast-close").count()) {
    await page.locator("#notice .toast-close").first().click();
  }
  assert.equal(await page.locator("#notice").isVisible(), false, JSON.stringify(viewport));
}
// With every backend offline, the launch card (home and #new) explains why
// start is disabled; only administrators get the backend management link.
async function verifyAllBackendsOffline(page, admin, urls) {
  const pattern = /\/v1\/catalog(\?|$)/;
  await page.route(pattern, async (route) => {
    const response = await route.fetch();
    const json = await response.json();
    const backends = (json.backends || []).map((b) => ({ ...b, state: "offline" }));
    if (!backends.length)
      backends.push({ id: "ghost-offline", name: "演示离线后端", kind: "remote", state: "offline" });
    // A member without personal backends gets an error here; serve a list.
    await route.fulfill({ response, status: 200, json: { ...json, backends } });
  });
  for (const url of urls) {
    await page.goto(url);
    const card = page.locator(".launch-card, .workbench-root");
    const hint = card.locator(".backend-offline-hint").filter({ hasText: "暂无在线的执行位置" });
    await hint.waitFor();
    const mainButtons = card.locator("button[data-main]");
    const mainCount = await mainButtons.count();
    assert(mainCount >= 1, url);
    for (let i = 0; i < mainCount; i++) {
      assert.equal(await mainButtons.nth(i).isDisabled(), true, url);
    }
    const links = hint.getByRole("link", { name: "管理后端" });
    if (admin) assert.equal(await links.getAttribute("href"), "#admin/backends", url);
    else assert.equal(await hint.getByRole("link").count(), 0);
  }
  await page.unroute(pattern);
}
// Personal-space users without groups must not see an orphaned "资源空间" label.
async function verifyHiddenScope(page) {
  const pattern = /\/v1\/groups(\?|$)/;
  await page.route(pattern, (route) => route.fulfill({ status: 200, json: [] }));
  await page.evaluate(() => window.dispatchEvent(new Event("tide-groups")));
  await page.waitForFunction(() => document.querySelector(".topbar .scope")?.hidden === true);
  const scopeState = await page.evaluate(() => {
    const wrap = document.querySelector(".topbar .scope");
    return {
      hidden: wrap?.hidden,
      display: wrap ? getComputedStyle(wrap).display : "",
    };
  });
  assert.deepEqual(scopeState, { hidden: true, display: "none" });
  assert.equal(await page.locator(".topbar .scope").isVisible(), false);
  await page.unroute(pattern);
  await page.evaluate(() => window.dispatchEvent(new Event("tide-groups")));
  await page.waitForFunction(() => document.querySelector(".topbar .scope")?.hidden === false);
  // The groups event re-renders the page; let it land before using it.
  await page.locator("#content[aria-busy=false]").waitFor();
}
// With some backends offline the home page says how many above the quick
// launch; administrators get a link to manage them.
async function verifyOfflineBackendHint(page) {
  const backends = (await (await page.request.get(process.argv[2] + "/v1/backends")).json()).backends;
  const offline = backends.filter((b) => b.state === "offline").length;
  assert(offline > 0 && offline < backends.length, JSON.stringify(backends));
  await page.goto(process.argv[2] + "/#home");
  const hint = page.locator(".backend-offline-hint");
  await hint.filter({ hasText: offline + " 个执行后端离线" }).waitFor();
  assert.equal(await hint.getByRole("link", { name: "管理后端" }).getAttribute("href"), "#admin/backends");
  // The hint comes before the quick launch card.
  assert(
    await hint.evaluate(
      (n) => !!(n.compareDocumentPosition(document.querySelector(".launch-card")) & Node.DOCUMENT_POSITION_FOLLOWING),
    ),
  );
}
// Phone layout: touch-size controls with 16px text, and language/theme moved
// from the top bar into the "More" panel.
async function verifyMobileBaseline(page) {
  const metrics = await page.evaluate(() => {
    const box = (sel) => {
      const n = [...document.querySelectorAll(sel)].find((x) => x.getClientRects().length);
      if (!n) return null;
      return [n.getBoundingClientRect().height, getComputedStyle(n).fontSize];
    };
    return {
      textarea: box('#content textarea[name="source"]'),
      select: box('#content select[name="address_kind"]'),
      input: box('#content input[name="concurrency"], #content input[type="text"], #content input[type="number"]'),
      primary: box("#content button.primary"),
      scope: box("#scope"),
    };
  });
  assert.equal(metrics.textarea[1], "16px");
  assert.deepEqual(metrics.select, [44, "16px"]);
  assert.equal(metrics.primary[0], 44);
  assert.equal(metrics.scope[1], "16px");
  if (metrics.input) assert.deepEqual(metrics.input, [44, "16px"]);
  // The top bar keeps brand, retention icon and space selector only.
  const topbar = page.locator(".topbar");
  assert.equal(await topbar.locator(".lang-toggle").isVisible(), false);
  assert.equal(await topbar.locator(".theme-toggle").isVisible(), false);
  assert(await topbar.locator(".mobile-brand").isVisible());
  assert(await page.getByLabel("资源空间").isVisible());
  await page.getByRole("button", { name: "更多" }).click();
  const prefs = page.locator("#nav-extra .nav-prefs");
  await prefs.getByRole("button", { name: "English" }).waitFor();
  const before = await page.evaluate(() => document.documentElement.dataset.theme);
  const toggle = prefs.getByRole("button", { name: before === "dark" ? "切换到浅色" : "切换到深色" });
  await toggle.click();
  assert.notEqual(await page.evaluate(() => document.documentElement.dataset.theme), before);
  await prefs.locator(".theme-toggle").click();
  assert.equal(await page.evaluate(() => document.documentElement.dataset.theme), before);
  await page.keyboard.press("Escape");
  await prefs.waitFor({ state: "hidden" });
  assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
}
// The confirmation dialog traps Tab/Shift+Tab, makes the page behind it
// inert and returns focus to the button that opened it.
async function verifyDialogFocus(page) {
  const trigger = page.getByRole("button", { name: "删除记录" });
  await trigger.click();
  const dialog = page.getByRole("alertdialog");
  await dialog.waitFor();
  assert.equal(await page.evaluate(() => document.querySelector("#workspace").inert), true);
  const inside = () => page.evaluate(() => Boolean(document.activeElement?.closest(".modal-dialog")));
  for (const key of ["Tab", "Tab", "Tab", "Shift+Tab", "Shift+Tab", "Shift+Tab"]) {
    await page.keyboard.press(key);
    assert(await inside(), "focus left the dialog after " + key);
  }
  await page.keyboard.press("Escape");
  await dialog.waitFor({ state: "detached" });
  assert.equal(await page.evaluate(() => document.querySelector("#workspace").inert), false);
  await page.waitForFunction(() => document.activeElement?.textContent?.trim() === "删除记录");
  // Canceled: the record is still there.
  await page.getByRole("heading", { name: "节点观测" }).waitFor();
}
// tabTo presses Tab (or Shift+Tab) until the target has keyboard focus and
// checks that focus is shown.
async function tabTo(page, target, { back = false, max = 160 } = {}) {
  await target.waitFor();
  for (let i = 0; i <= max; i++) {
    if (await target.evaluate((n) => n === document.activeElement)) {
      assert(
        await target.evaluate((n) => n.matches(":focus-visible")),
        "keyboard focus is not visible",
      );
      return;
    }
    await page.keyboard.press(back ? "Shift+Tab" : "Tab");
  }
  throw new Error("keyboard focus never reached the target");
}
// Keyboard only (R11): sign in, start a new test, open its report from the
// history and delete it through the confirmation dialog.
async function verifyKeyboardPath(browser) {
  const base = process.argv[2];
  const ctx = await browser.newContext({
    viewport: { width: 1360, height: 850 },
    locale: "zh-CN",
  });
  const page = await ctx.newPage();
  page.setDefaultTimeout(12000);
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await page.goto(base);
  await page.getByRole("heading", { name: "登录汐音" }).waitFor();
  await tabTo(page, page.getByLabel("账号", { exact: true }));
  await page.keyboard.type("test-admin");
  await tabTo(page, page.getByLabel("密码", { exact: true }));
  await page.keyboard.type("workspace-fixture");
  await page.keyboard.press("Enter");
  await page.getByRole("heading", { name: "检测工作台" }).waitFor();
  await page.locator("#content[aria-busy=false]").waitFor();

  await tabTo(page, page.locator("#nav").getByRole("link", { name: "新建测试", exact: true }));
  await page.keyboard.press("Enter");
  await page.getByRole("heading", { name: "新建测试" }).waitFor();
  await page.locator("#content[aria-busy=false]").waitFor();
  await tabTo(page, page.getByLabel("订阅或节点配置"));
  await page.keyboard.type(process.env.TIDEECHO_FIXTURE_SUB + "?flow=ordinary");
  await page.getByLabel("HTTP(S) 地址用途").waitFor();
  await tabTo(page, page.locator(".workbench-summary-card button[data-main]"));
  await page.keyboard.press("Enter");
  await openReportWhenDone(page, { keyboard: true });
  const report = new URL(page.url()).searchParams.get("report");
  assert(report, "the started test opened its report");

  // The navigation precedes the page content: go back to it.
  await tabTo(page, page.locator("#nav").getByRole("link", { name: "任务历史", exact: true }), { back: true });
  await page.keyboard.press("Enter");
  await page.getByRole("heading", { name: "任务历史" }).waitFor();
  const row = page.locator(`#content .task-row[href$="report=${report}"]`);
  await tabTo(page, row);
  await page.keyboard.press("Enter");
  await page.getByRole("heading", { name: "节点观测" }).waitFor();
  assert.equal(new URL(page.url()).searchParams.get("report"), report);

  await tabTo(page, page.getByRole("button", { name: "删除记录" }));
  await page.keyboard.press("Enter");
  const dialog = page.getByRole("alertdialog");
  await dialog.waitFor();
  assert(await page.evaluate(() => Boolean(document.activeElement?.closest(".modal-dialog"))));
  await tabTo(page, dialog.getByRole("button", { name: "确认删除" }), { max: 4 });
  await page.keyboard.press("Enter");
  await page.locator("#notice").filter({ hasText: "测试记录已删除。" }).waitFor();
  await page.getByRole("heading", { name: "任务历史" }).waitFor();
  await page.locator("#content[aria-busy=false]").waitFor();
  assert.equal(await row.count(), 0);
  assert.deepEqual(errors, []);
  await ctx.close();
}
// Dark theme status badges (ok/warn/bad and neutral) keep text contrast at
// WCAG AA (4.5:1) against the badge background composited on its card.
async function verifyDarkBadgeContrast(page) {
  const ratios = await page.evaluate(async () => {
    const { badge } = await import("/assets/ui.js");
    const prev = document.documentElement.dataset.theme;
    document.documentElement.dataset.theme = "dark";
    const host = document.createElement("section");
    host.className = "panel";
    host.append(
      ...["completed", "partial", "failed", "canceled"].map((s) => badge(s)),
    );
    document.querySelector("#content").append(host);
    const parse = (c) => {
      const m = c.match(/rgba?\(([^)]+)\)/);
      if (!m) throw new Error("unparsed color " + c);
      const [r, g, b, a = 1] = m[1].split(/[\s,/]+/).filter(Boolean).map(Number);
      return [r, g, b, a];
    };
    // Background as seen: alpha-composite this element over its ancestors.
    const backdrop = (n) => {
      const layers = [];
      for (let x = n; x; x = x.parentElement) {
        const c = parse(getComputedStyle(x).backgroundColor);
        if (c[3] > 0) layers.push(c);
        if (c[3] >= 1) break;
      }
      let out = [0, 0, 0];
      for (const [r, g, b, a] of layers.reverse())
        out = [r * a + out[0] * (1 - a), g * a + out[1] * (1 - a), b * a + out[2] * (1 - a)];
      return out;
    };
    const lum = ([r, g, b]) => {
      const f = (v) => ((v /= 255) <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4);
      return 0.2126 * f(r) + 0.7152 * f(g) + 0.0722 * f(b);
    };
    const out = {};
    for (const n of host.querySelectorAll(".badge")) {
      const fg = lum(parse(getComputedStyle(n).color));
      const bg = lum(backdrop(n));
      out[n.className.replace("badge", "").trim() || "neutral"] =
        (Math.max(fg, bg) + 0.05) / (Math.min(fg, bg) + 0.05);
    }
    host.remove();
    if (prev) document.documentElement.dataset.theme = prev;
    else delete document.documentElement.dataset.theme;
    return out;
  });
  for (const tone of ["ok", "warn", "bad", "neutral"]) {
    assert(ratios[tone], "missing " + tone + " badge: " + JSON.stringify(ratios));
    assert(ratios[tone] >= 4.5, tone + " badge contrast " + ratios[tone].toFixed(2) + " < 4.5");
  }
  console.log(
    "dark badge contrast " +
      Object.entries(ratios)
        .map(([k, v]) => k + "=" + v.toFixed(2))
        .join(" "),
  );
}
// A browser offline event shows a status banner that clears once back online.
async function verifyOfflineBanner(page) {
  const banner = page.getByRole("status").filter({ hasText: "网络已断开" });
  await page.context().setOffline(true);
  await banner.waitFor();
  await page.context().setOffline(false);
  await banner.waitFor({ state: "detached" });
}
// Editing a form() and then navigating asks first; staying keeps the URL and
// the typed value, leaving continues to the destination.
async function verifyUnsavedGuard(page) {
  const current = page.getByLabel("当前密码");
  await current.fill("draft-value");
  const url = page.url();
  await openNav(page, "工作台");
  const dialog = page.getByRole("alertdialog").filter({ hasText: "有未保存的修改" });
  await dialog.waitFor();
  await dialog.getByRole("button", { name: "留在此页" }).click();
  await dialog.waitFor({ state: "detached" });
  assert.equal(page.url(), url);
  assert.equal(await current.inputValue(), "draft-value");
  await page.getByRole("heading", { name: "登录身份" }).waitFor();
  // A hash route typed or pushed by code is rolled back the same way.
  await page.evaluate(() => (location.hash = "#usage"));
  await dialog.waitFor();
  await page.waitForFunction(() => location.hash === "#account");
  await dialog.getByRole("button", { name: "留在此页" }).click();
  await dialog.waitFor({ state: "detached" });
  assert.equal(await current.inputValue(), "draft-value");
  await verifyBackWithoutHash(page);
  await verifyBackDuringPrompt(page);
  await openNav(page, "管理");
  await dialog.waitFor();
  await dialog.getByRole("button", { name: "离开" }).click();
  await page.getByRole("heading", { name: "实例管理" }).waitFor();
  assert.equal(new URL(page.url()).hash, "#admin");
}
// Back to an entry without a hash fires popstate and then hashchange. Staying
// must keep the typed value and the history entries (one prompt, no
// re-render); leaving goes back to that entry.
async function verifyBackWithoutHash(page) {
  const dialog = page.getByRole("alertdialog").filter({ hasText: "有未保存的修改" });
  const current = page.getByLabel("当前密码");
  await page.goto(process.argv[2] + "/");
  await page.getByRole("heading", { name: "检测工作台" }).waitFor();
  await openNav(page, "账号设置");
  await page.getByRole("heading", { name: "登录身份" }).waitFor();
  await current.fill("probe-value");
  const depth = await page.evaluate(() => history.length);
  await page.evaluate(() => history.back());
  await dialog.waitFor();
  // The trailing hashchange has fired and the rollback has landed.
  await page.waitForFunction(() => location.hash === "#account" && !navigation.transition);
  assert.equal(await dialog.count(), 1);
  await dialog.getByRole("button", { name: "留在此页" }).click();
  await dialog.waitFor({ state: "detached" });
  await page.waitForFunction(() => !navigation.transition);
  assert.equal(new URL(page.url()).hash, "#account");
  assert.equal(await current.inputValue(), "probe-value");
  assert.equal(await page.evaluate(() => history.length), depth);
  // The page that was left is still one step back...
  await page.evaluate(() => history.back());
  await dialog.waitFor();
  await dialog.getByRole("button", { name: "离开" }).click();
  await page.getByRole("heading", { name: "检测工作台" }).waitFor();
  const back = new URL(page.url());
  assert.equal(back.hash, "");
  assert.equal(back.pathname, "/");
  // ...and the settings page is still one step forward.
  await page.evaluate(() => history.forward());
  await page.getByRole("heading", { name: "登录身份" }).waitFor();
  assert.equal(new URL(page.url()).hash, "#account");
  assert.equal(await current.inputValue(), "");
  await current.fill("draft-value");
}
// Pressing Back again while the prompt is open is undone too, and leaving
// then goes to the page the first Back asked for.
async function verifyBackDuringPrompt(page) {
  const dialog = page.getByRole("alertdialog").filter({ hasText: "有未保存的修改" });
  const current = page.getByLabel("当前密码");
  await page.goto(process.argv[2] + "/");
  await page.getByRole("heading", { name: "检测工作台" }).waitFor();
  await openNav(page, "资源用量");
  await page.getByRole("heading", { name: "当期额度" }).waitFor();
  await openNav(page, "工作台");
  await page.getByRole("heading", { name: "检测工作台" }).waitFor();
  const homeHash = new URL(page.url()).hash;
  await openNav(page, "账号设置");
  await page.getByRole("heading", { name: "登录身份" }).waitFor();
  await current.fill("probe-value");
  const settled = () =>
    page.waitForFunction(() => location.hash === "#account" && !navigation.transition);
  await page.evaluate(() => history.back());
  await dialog.waitFor();
  await settled();
  // Count entry changes so the wait covers both the move and its rollback.
  await page.evaluate(() => {
    window.__moves = 0;
    navigation.addEventListener("currententrychange", () => window.__moves++);
    history.back();
  });
  await page.waitForFunction(() => window.__moves >= 2);
  await settled();
  assert.equal(await dialog.count(), 1);
  assert.equal(await current.inputValue(), "probe-value");
  await dialog.getByRole("button", { name: "离开" }).click();
  await page.getByRole("heading", { name: "检测工作台" }).waitFor();
  await page.waitForFunction(() => !navigation.transition);
  assert.equal(new URL(page.url()).hash, homeHash);
  await page.evaluate(() => history.back());
  await page.getByRole("heading", { name: "当期额度" }).waitFor();
  await openNav(page, "账号设置");
  await page.getByRole("heading", { name: "登录身份" }).waitFor();
  await current.fill("draft-value");
}
// Admin 6-module navigation: defaults to Overview dashboard, maps all legacy
// 12-tab anchors cleanly, and clicking the nav link returns to Overview.
async function verifyAdminTabNavigation(page) {
  const nav = page.locator(".admin-nav");
  const selected = (name) => nav.getByRole("tab", { name, selected: true });
  const subSelected = (name) => page.locator(".admin-subtabs").getByRole("tab", { name, selected: true });
  const hash = () => new URL(page.url()).hash;
  await openNav(page, "管理");
  await page.waitForFunction(() => location.hash === "#admin");
  await selected(/实例总览/).waitFor();
  assert.equal(await page.locator(".overview-kpi-grid .overview-kpi").count(), 4);
  await page.locator(".overview-alerts").waitFor();
  assert.equal(await page.locator(".overview-quick-grid .overview-quick-card").count(), 6);
  // Switch to Testing module -> defaults to Targets & Speed subtab.
  await nav.getByRole("tab", { name: /检测与测速/ }).click();
  await selected(/检测与测速/).waitFor();
  await subSelected(/基础检测与测速/).waitFor();
  assert.equal(hash(), "#admin/testing/targets");
  // Returning to #admin via main nav restores Overview.
  await openNav(page, "管理");
  await page.waitForFunction(() => location.hash === "#admin");
  await selected(/实例总览/).waitFor();
  // Legacy 12-tab anchors redirect to the matching 6-module route & subtab.
  for (const [legacy, modRe, subRe] of [
    ["#admin/speed", /检测与测速/, /基础检测与测速/],
    ["#admin/probes", /检测与测速/, /流媒体与自定义解锁/],
    ["#admin/scripts", /检测与测速/, /扩展脚本/],
    ["#admin/retention", /报告与隐私/, /数据留存与隐私/],
    ["#admin/accounts", /成员与审计/, /账号与授权/],
    ["#admin/audit", /成员与审计/, /操作记录/],
  ]) {
    await page.evaluate((h) => (location.hash = h), legacy);
    await selected(modRe).waitFor();
    await subSelected(subRe).waitFor();
  }
  await page.evaluate(() => (location.hash = "#admin/telegram"));
  await selected(/接入与集成/).waitFor();
  await page.locator(".integration-grid .integration-card.is-selected").filter({ hasText: "Telegram" }).waitFor();
  await openNav(page, "管理");
  await page.waitForFunction(() => location.hash === "#admin");
  await selected(/实例总览/).waitFor();
}
// Admin modules: instant-save Detection Targets (no sticky save bar), dirty-
// guarded module switching, vertical tablist arrow-key navigation, and
// retention policy dirty tracking.
async function verifyAdminTabs(page) {
  const nav = page.locator(".admin-nav");
  const dialog = page.getByRole("alertdialog").filter({ hasText: "有未保存的修改" });
  const selected = (name) => nav.getByRole("tab", { name, selected: true });
  const hash = () => new URL(page.url()).hash;
  const tabpanel = page.locator("#content [role=tabpanel]");
  await nav.getByRole("tab", { name: /检测与测速/ }).click();
  await selected(/检测与测速/).waitFor();
  // Instant-save Detection Targets: submitting the modal saves immediately via PUT.
  await tabpanel.getByRole("button", { name: "新增目标" }).first().click();
  const targetDialog = page.getByRole("dialog", { name: "新增检测目标" });
  await targetDialog.waitFor();
  await targetDialog.getByLabel("探测 URL").fill("https://example.com/instant-target");
  const targetSaved = page.waitForResponse(
    (r) => r.url().endsWith("/v1/admin/settings/targets") && r.request().method() === "PUT",
  );
  await targetDialog.getByRole("button", { name: "添加并生效" }).click();
  assert.equal((await targetSaved).status(), 200);
  await targetDialog.waitFor({ state: "detached" });
  await page.locator("#notice").filter({ hasText: "检测目标已添加并即时生效。" }).waitFor();
  assert.equal(await tabpanel.locator(".sticky-save-bar").count(), 0);
  const addedRow = tabpanel.locator(".target-row").filter({ hasText: "https://example.com/instant-target" });
  await addedRow.waitFor();
  // Removing the target also instant-saves cleanly.
  const targetRemoved = page.waitForResponse(
    (r) => r.url().endsWith("/v1/admin/settings/targets") && r.request().method() === "PUT",
  );
  await addedRow.getByRole("button", { name: "移除" }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "确认移除" }).click();
  assert.equal((await targetRemoved).status(), 200);
  await addedRow.waitFor({ state: "detached" });
  // Unsaved edits in Global Speed Durations guard module switches cleanly.
  await tabpanel.getByLabel("默认下载时长（秒）").fill("20");
  await nav.getByRole("tab", { name: /报告与隐私/ }).click();
  await dialog.waitFor();
  await dialog.getByRole("button", { name: "留在此页" }).click();
  await dialog.waitFor({ state: "detached" });
  await selected(/检测与测速/).waitFor();
  assert.equal(await tabpanel.getByLabel("默认下载时长（秒）").inputValue(), "20");
  assert.equal(hash(), "#admin/testing/targets");
  await nav.getByRole("tab", { name: /报告与隐私/ }).click();
  await dialog.waitFor();
  await dialog.getByRole("button", { name: "离开" }).click();
  await selected(/报告与隐私/).waitFor();
  assert.equal(hash(), "#admin/report");
  assert(
    await tabpanel.evaluate((n) => {
      const top = n.getBoundingClientRect().top;
      const bar = document.querySelector(".topbar").getBoundingClientRect().bottom;
      return top >= bar - 1 && top < window.innerHeight;
    }),
    "the new section should start below the top bar",
  );
  // The rewritten URL is the page on screen: reloading shows no placeholder.
  const flashed = await page.evaluate(() => {
    window.dispatchEvent(new Event("tide-refresh"));
    return !!document.querySelector("#content .skeleton");
  });
  assert.equal(flashed, false);
  await page.waitForFunction(() => document.querySelector("#content").getAttribute("aria-busy") === "false");
  await selected(/报告与隐私/).waitFor();
  // Keyboard: one tab stop in sidebar, arrows move and select across all 6 modules.
  assert.equal(await nav.locator('[role=tab][tabindex="0"]').count(), 1);
  const linked = () =>
    page.evaluate(() => {
      const tab = document.activeElement;
      const panel = document.getElementById(tab.getAttribute("aria-controls"));
      return (
        tab.getAttribute("role") === "tab" &&
        tab.getAttribute("aria-selected") === "true" &&
        panel?.getAttribute("role") === "tabpanel" &&
        panel.getAttribute("aria-labelledby") === tab.id &&
        tab.tabIndex === 0
      );
    });
  await selected(/报告与隐私/).focus();
  await page.keyboard.press("ArrowDown");
  await selected(/成员与审计/).waitFor();
  assert(await linked(), "focused tab should be selected and label the tabpanel");
  assert.equal(hash(), "#admin/members/accounts");
  await page.keyboard.press("ArrowRight");
  await selected(/实例总览/).waitFor();
  assert(await linked());
  assert.equal(hash(), "#admin/overview");
  await page.keyboard.press("ArrowUp");
  await page.keyboard.press("ArrowLeft");
  await selected(/报告与隐私/).waitFor();
  assert(await linked());
  assert.equal(hash(), "#admin/report");
  // Retention: a policy other than the stored one is unsaved, whether picked
  // from a tile or typed as custom days; picking the stored one again is not.
  const retentionSub = page.locator(".admin-subtabs").getByRole("tab", { name: /数据留存与隐私/ });
  await retentionSub.click();
  await page.waitForFunction(() => location.hash === "#admin/report/retention");
  await tabpanel.locator(".danger-zone").waitFor();
  const tile = (val) => tabpanel.locator(`.retention-tile[data-val="${val}"]`);
  const stored = await tabpanel.locator('.retention-tile[aria-pressed="true"]').getAttribute("data-val");
  const other = await tabpanel.locator('.retention-tile[aria-pressed="false"]').first().getAttribute("data-val");
  await tile(other).click();
  await nav.getByRole("tab", { name: /检测与测速/ }).click();
  await dialog.waitFor();
  await dialog.getByRole("button", { name: "留在此页" }).click();
  await dialog.waitFor({ state: "detached" });
  await selected(/报告与隐私/).waitFor();
  assert.equal(await tile(other).getAttribute("aria-pressed"), "true");
  assert.equal(hash(), "#admin/report/retention");
  await tile(stored).click();
  await nav.getByRole("tab", { name: /检测与测速/ }).click();
  await selected(/检测与测速/).waitFor();
  assert.equal(await dialog.count(), 0);
  await nav.getByRole("tab", { name: /报告与隐私/ }).click();
  await page.locator(".admin-subtabs").getByRole("tab", { name: /数据留存与隐私/ }).click();
  await tabpanel.locator('[name="custom_days"]').fill(stored === "45" ? "46" : "45");
  await nav.getByRole("tab", { name: /检测与测速/ }).click();
  await dialog.waitFor();
  await dialog.getByRole("button", { name: "离开" }).click();
  await selected(/检测与测速/).waitFor();
  assert.equal(hash(), "#admin/testing/targets");
}
// Account settings: four blocks, each with a title, a description and its
// actions last, aligned to the right edge.
async function verifyAccountLayout(page) {
  const blocks = await page.locator("#content .account-section").evaluateAll((nodes) =>
    nodes.map((n) => {
      const style = getComputedStyle(n);
      const box = n.getBoundingClientRect();
      const right = box.right - parseFloat(style.borderRightWidth) - parseFloat(style.paddingRight);
      const bottom = box.bottom - parseFloat(style.borderBottomWidth) - parseFloat(style.paddingBottom);
      const head = n.querySelector(":scope > .section-head");
      const rows = [...n.querySelectorAll(".panel-actions")].filter((a) => a.getClientRects().length);
      const row = rows.at(-1)?.getBoundingClientRect();
      const last = rows.at(-1)?.lastElementChild?.getBoundingClientRect();
      return {
        title: head?.querySelector("h2")?.textContent.trim(),
        desc: Boolean(head?.querySelector("h2 + p")?.textContent.trim()),
        right: last ? Math.abs(last.right - right) <= 1 : null,
        bottom: row ? Math.abs(row.bottom - bottom) <= 2 : null,
      };
    }),
  );
  assert.deepEqual(
    blocks.map((b) => b.title),
    ["个人资料", "登录身份", "修改登录密码", "Telegram 绑定"],
  );
  for (const b of blocks) {
    assert(b.desc, b.title + " should have a description");
    assert.equal(b.right, true, b.title + " actions should end at the right edge");
    assert.equal(b.bottom, true, b.title + " actions should be the last row");
  }
  // Unbound admin account shows 3-step Telegram binding guidance explaining admin sync.
  const bindSteps = page.locator("#content .bind-steps .bind-step");
  assert.equal(await bindSteps.count(), 3);
  await page
    .locator("#content .bind-steps")
    .filter({ hasText: "实例管理员可直接绑定未注册或普通角色的空闲 Telegram ID" })
    .waitFor();
}
// The confirmation flags a mismatch while typing; a form with field errors
// sends no request.
async function verifyPasswordCheck(page) {
  let posted = 0;
  const count = (r) => {
    if (r.method() === "POST" && r.url().endsWith("/v1/auth/password")) posted++;
  };
  page.on("request", count);
  const form = page.locator("#content form").filter({ has: page.locator('[name="confirm_password"]') });
  const next = form.locator('[name="new_password"]');
  const confirm = form.locator('[name="confirm_password"]');
  const mismatch = form.locator(".field-error").filter({ hasText: "两次输入的密码不一致" });
  await form.locator('[name="current_password"]').fill("workspace-fixture");
  await next.fill("new-secret-1");
  await confirm.pressSequentially("new-sec");
  assert.equal(await confirm.getAttribute("aria-invalid"), null);
  await confirm.fill("new-secret-2");
  await mismatch.waitFor();
  assert.equal(await confirm.getAttribute("aria-invalid"), "true");
  const describedBy = await confirm.getAttribute("aria-describedby");
  assert.equal(await mismatch.getAttribute("id"), describedBy);
  await form.getByRole("button", { name: "更新密码" }).click();
  await page.waitForFunction(() => document.activeElement?.name === "confirm_password");
  // Matching again clears the note at once.
  await confirm.fill("new-secret-1");
  await mismatch.waitFor({ state: "detached" });
  assert.equal(await confirm.getAttribute("aria-invalid"), null);
  // Too short: the new password field carries the error.
  await next.fill("short");
  await confirm.fill("short");
  await form.getByRole("button", { name: "更新密码" }).click();
  await form.locator(".field-error").filter({ hasText: "密码长度需至少 8 位" }).waitFor();
  await page.waitForFunction(() => document.activeElement?.name === "new_password");
  await page.waitForTimeout(300);
  assert.equal(posted, 0);
  assert(await form.locator(".error-text").isHidden());
  page.off("request", count);
  await next.fill("");
  await form.evaluate((f) => f.reset());
}
// An expired session shows the login page with a note and returns to the same
// page after signing in again.
async function verifySessionExpiry(page) {
  await page.context().clearCookies();
  await openNav(page, "常用规则");
  await page.getByRole("heading", { name: "登录汐音" }).waitFor();
  await page.locator("#login-hint").filter({ hasText: "登录后将回到刚才的页面" }).waitFor();
  assert.equal(new URL(page.url()).hash, "#rules");
  await page.getByLabel("账号", { exact: true }).fill("test-admin");
  await page.getByLabel("密码", { exact: true }).fill("workspace-fixture");
  await page.locator("#login-form").evaluate((form) => form.requestSubmit());
  await page.getByRole("heading", { name: "常用规则" }).first().waitFor();
  assert.equal(new URL(page.url()).hash, "#rules");
  assert.equal(await page.locator("#login-hint").textContent(), "");
}
// A task limit used to 80% or more turns its meter (and a backend card's
// meter) to the warning colour. Served from a stubbed /v1/usage.
async function verifyUsageWarning(page) {
  const pattern = /\/v1\/usage(\?|$)/;
  await page.route(pattern, async (route) => {
    const response = await route.fetch();
    const json = await response.json();
    json.limits = { ...json.limits, tasks: 20 };
    json.used = { ...json.used, tasks: 17 };
    json.reserved = { ...json.reserved, tasks: 0 };
    json.remaining = { ...json.remaining, tasks: 3 };
    json.backends = (json.backends || []).map((b) => ({
      ...b,
      scope_limits: { ...b.scope_limits, tasks: 10 },
      scope_used: { ...b.scope_used, tasks: 9 },
      scope_reserved: { ...b.scope_reserved, tasks: 0 },
      remaining: { ...b.remaining, tasks: 1 },
    }));
    await route.fulfill({ response, json });
  });
  await page.reload();
  const tasks = page.locator(".stats .meter").filter({ hasText: "任务数" });
  await tasks.filter({ hasText: "17 / 20" }).waitFor();
  assert.match(await tasks.getAttribute("class"), /\bwarn\b/);
  assert.match(await page.locator(".stats .stat").filter({ hasText: "任务数" }).innerText(), /可用 3/);
  const card = page.locator(".quota-backend-card").first();
  assert.match(await card.locator(".meter").filter({ hasText: "任务数" }).getAttribute("class"), /\bwarn\b/);
  await page.unroute(pattern);
  await page.reload();
  await page.locator(".stats .meter").filter({ hasText: "下载流量" }).waitFor();
}
// Report page: back link above the title, actions ordered by weight, and the
// running-task progress view with per-backend runs (served from stubs until
// the real, finished task takes over and the report appears by itself).
async function verifyReportHeadAndProgress(page, taskURL) {
  await page.goto(taskURL);
  await page.getByRole("heading", { name: "检测报告" }).waitFor();
  const head = page.locator(".page-head");
  assert.equal(await head.locator(".page-back").getAttribute("href"), "#history");
  const actions = await head
    .locator(".actions > *")
    .evaluateAll((nodes) => nodes.map((n) => [n.textContent.trim(), n.className]));
  assert.deepEqual(
    actions.map(([text]) => text),
    ["复制摘要", "仅复测失败节点", "删除记录", "一键复测"],
  );
  assert.match(actions[0][1], /\bsecondary\b/);
  assert.match(actions[1][1], /\bsecondary\b/);
  assert.match(actions[2][1], /\bghost-danger\b/);
  assert.match(actions[3][1], /\bprimary\b/);
  // Every report image opens the zoomable viewer.
  await page.getByRole("button", { name: "查看报告原图" }).click();
  await page.getByRole("dialog", { name: "查看报告原图" }).waitFor();
  await page.getByRole("button", { name: "关闭预览" }).click();

  const base = process.argv[2];
  const number = new URL(taskURL).searchParams.get("report");
  const link = await (await page.request.get(base + "/v1/workspace/task/" + number)).json();
  const real = link.resource;
  let phase = "pending";
  const localID = real.backends?.[0] || "local-fixture";
  const fake = () => {
    const runs = [
      { backend_id: localID, state: phase === "pending" ? "pending" : "running", attempt: 1 },
      { backend_id: "z-remote-fixture", state: "pending", attempt: 2 },
    ];
    const progress =
      phase === "pending"
        ? { total: 0, done: 0, failed: 0, skipped: 0 }
        : {
            started_at: new Date(Date.now() - 65000).toISOString(),
            nodes_total: 4,
            nodes_done: 1,
            total: 8,
            done: 3,
            failed: 1,
            skipped: 1,
          };
    return {
      ...real,
      state: phase,
      failure: undefined,
      source_kind: "rule",
      source_label: "每日巡检",
      progress,
      backend_names: { ...(real.backend_names || {}), "z-remote-fixture": "未公布目录的远端" },
      backend_runs: runs,
      // Per-backend split in the same units (2 backends × 4 nodes × 1 item).
      backend_progress:
        phase === "pending"
          ? undefined
          : {
              [localID]: { total: 4, done: 2, failed: 1, skipped: 0, nodes_done: 3, nodes_total: 4 },
              "z-remote-fixture": { total: 4, done: 1, failed: 0, skipped: 1, nodes_done: 2, nodes_total: 4 },
            },
    };
  };
  // Results so far: the second backend still runs, so its cells wait.
  const realResult = await (await page.request.get(base + "/v1/tasks/" + real.task_id + "/result")).json();
  const resultPattern = new RegExp("/v1/tasks/" + real.task_id + "/result$");
  await page.route(resultPattern, (route) =>
    phase === "done"
      ? route.continue()
      : phase === "notes"
        ? route.fulfill({
            json: {
              ...realResult,
              backends: [localID, "z-remote-fixture"],
              backend_names: { ...(realResult.backend_names || {}), "z-remote-fixture": "未公布目录的远端" },
              backend_states: {
                [localID]: { state: "completed", notice: "该后端按自身 DNS 解析节点服务器", notice_en: "This backend resolved node servers with its own DNS" },
                "z-remote-fixture": { state: "canceled" },
              },
              node_entrance_notes: { [realResult.node_order[0]]: "入口为域名且未选择入口解析" },
              node_entrance_notes_en: { [realResult.node_order[0]]: "Domain entry without entry resolution" },
            },
          })
        : route.fulfill({
          json: {
            ...realResult,
            // A second node (no result yet from anyone) makes it a matrix.
            node_order: [...realResult.node_order, "z-extra-node"],
            node_names: { ...realResult.node_names, "z-extra-node": "补充节点 02" },
            state: "running",
            backends: [localID, "z-remote-fixture"],
            backend_names: { ...(realResult.backend_names || {}), "z-remote-fixture": "未公布目录的远端" },
            backend_states: { [localID]: { state: "completed" }, "z-remote-fixture": { state: "running" } },
          },
        }),
  );
  const linkPattern = new RegExp("/v1/workspace/task/" + number + "$");
  const statusPattern = new RegExp("/v1/tasks/" + real.task_id + "$");
  await page.route(linkPattern, (route) =>
    phase === "done" || phase === "notes" ? route.continue() : route.fulfill({ json: { ...link, resource: fake() } }),
  );
  await page.route(statusPattern, (route) =>
    phase === "done" || phase === "notes" ? route.continue() : route.fulfill({ json: fake() }),
  );
  await page.goto(taskURL);
  await page.getByRole("heading", { name: "任务进度" }).waitFor();
  assert.equal(await page.locator(".page-head .page-back").getAttribute("href"), "#history");
  // The breadcrumb and window title name the progress page, then the report.
  assert.equal(await page.locator("#crumb").textContent(), "任务进度 #" + number);
  assert.match(await page.title(), /^任务进度 #/);
  // Not started yet: the waiting explanation and a queued badge.
  await page.getByText("任务已提交，等待执行后端领取…").waitFor();
  await page.locator(".progress-state .badge").filter({ hasText: "排队中" }).waitFor();
  // The title area names the task, its source, when it was submitted (not
  // yet started) and its state, beside the cancel action.
  const meta = page.locator(".page-head .progress-meta");
  await meta.locator(".progress-meta-name").filter({ hasText: /\S/ }).waitFor();
  assert.equal(await meta.locator(".progress-meta-source").innerText(), "规则「每日巡检」");
  await meta.locator(".progress-meta-start").filter({ hasText: /^提交时间：.+（尚未开始）$/ }).waitFor();
  await meta.locator(".progress-meta-state .badge").filter({ hasText: "排队中" }).waitFor();
  await page.locator(".page-head .actions").getByRole("button", { name: "取消任务" }).waitFor();
  const stats = page.locator(".progress-stats");
  for (const label of ["检测项", "节点", "成功", "失败", "跳过", "已用时"])
    await stats.locator(".progress-stat > span", { hasText: new RegExp("^" + label + "$") }).waitFor();
  const cards = page.locator(".backend-progress-card");
  assert.equal(await cards.count(), 2);
  await cards.filter({ hasText: "未公布目录的远端" }).filter({ hasText: "第 2 次执行" }).waitFor();
  // Running: counts, percentage and a ticking elapsed time.
  phase = "running";
  const cell = (label) =>
    stats
      .locator(".progress-stat")
      .filter({ has: page.locator("span", { hasText: new RegExp("^" + label + "$") }) })
      .locator("strong");
  await page.locator(".progress-percent").filter({ hasText: "62%" }).waitFor();
  // Once started the title shows the start time instead.
  await meta.locator(".progress-meta-start").filter({ hasText: /^开始时间：/ }).waitFor();
  assert.doesNotMatch(await meta.innerText(), /尚未开始/);
  // Items and nodes are labelled apart; the outcome counts are check items
  // and never exceed the item total.
  assert.equal(await cell("检测项").innerText(), "5 / 8");
  assert.equal(await cell("节点").innerText(), "1 / 4");
  assert.equal(await cell("成功").innerText(), "3");
  assert.equal(await cell("失败").innerText(), "1");
  assert.equal(await cell("跳过").innerText(), "1");
  const units = await stats.locator(".progress-unit").allInnerTexts();
  assert.deepEqual(units.slice(0, 5), ["已完成 / 总数", "全部后端完成 / 总数", "检测项", "检测项", "检测项"]);
  const sum = ["成功", "失败", "跳过"].map(async (l) => Number(await cell(l).innerText()));
  assert((await Promise.all(sum)).reduce((a, b) => a + b, 0) <= 8);
  await page.locator(".progress-caption").filter({ hasText: "检测项 5 / 8 已完成" }).waitFor();
  // Every backend card counts its own work.
  const remoteCard = cards.filter({ hasText: "未公布目录的远端" });
  await remoteCard.filter({ hasText: "检测项 2 / 4" }).filter({ hasText: "节点 2 / 4" }).waitFor();
  await remoteCard.filter({ hasText: "跳过 1" }).waitFor();
  await cards.filter({ hasText: "检测项 3 / 4" }).filter({ hasText: "节点 3 / 4" }).filter({ hasText: "失败 1" }).waitFor();
  // Results so far: cells of the running backend are waiting, not failures.
  await page.getByText("查看已出结果").click();
  const live = page.locator(".live-results");
  await live.locator(".val-pill.waiting").filter({ hasText: "等待中" }).first().waitFor();
  // Availability counts finished cells only: the running backend's columns
  // have no finished cell (no rate, labelled 0 / total) and every rate is
  // ok / finished, never ok / all nodes.
  const rates = await live.locator(".matrix-summary td.col-metric").evaluateAll((tds) =>
    tds.map((td) => ({
      ok: Number(td.dataset.ok),
      done: Number(td.dataset.done),
      total: Number(td.dataset.total),
      value: td.querySelector("strong").textContent,
      label: td.querySelector(".rate-done")?.textContent || "",
      title: td.title,
    })),
  );
  assert(rates.length >= 2, "matrix summary row present");
  const waitingCols = rates.filter((r) => r.done === 0);
  assert(waitingCols.length >= 1, "the running backend's columns have no finished cell");
  for (const r of waitingCols) {
    assert.equal(r.value, "—");
    assert.equal(r.label, "已完成 0 / " + r.total);
  }
  for (const r of rates.filter((r) => r.done > 0)) {
    assert(r.done <= r.total);
    assert.equal(r.value, ((100 * r.ok) / r.done).toFixed(1) + "%");
    assert.match(r.title, new RegExp("可用 " + r.ok + " / 已完成 " + r.done));
  }
  await live.locator(".matrix-summary .col-node .rate-done").filter({ hasText: "按已完成计" }).waitFor();
  assert(await page.getByText("任务已提交，等待执行后端领取…").isHidden());
  const first = await cell("已用时").innerText();
  assert.match(first, /^1:0\d$/);
  await page.waitForFunction(
    (before) =>
      [...document.querySelectorAll(".progress-stat")]
        .find((n) => n.textContent.includes("已用时"))
        ?.querySelector("strong").textContent !== before,
    first,
  );
  await cards.filter({ hasText: "执行中" }).waitFor();
  if (process.env.TIDEECHO_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.TIDEECHO_SCREENSHOT_DIR, "task-progress-running.png"),
    });
  // The real task is finished: the next poll offers the report.
  phase = "done";
  const viewReport = page.locator(".page-head .progress-head-actions").getByRole("button", { name: "查看报告" });
  await viewReport.waitFor();
  await page.locator(".progress-done:not([hidden])").waitFor();
  assert.equal(await page.getByRole("button", { name: "取消任务" }).isVisible(), false);
  await viewReport.click();
  await page.getByRole("heading", { name: "检测报告" }).waitFor();
  await page.locator("#crumb").filter({ hasText: new RegExp("^检测报告 #" + number + "$") }).waitFor();
  assert.match(await page.title(), /^检测报告 #/);
  // The report shows backend notices and unattributed entries; canceled
  // cells stay out of the availability rate, which says so.
  phase = "notes";
  await page.reload();
  await page.getByRole("heading", { name: "检测报告" }).waitFor();
  const notes = page.locator(".report-notes");
  await notes.locator(".backend-notice").filter({ hasText: "该后端按自身 DNS 解析节点服务器" }).waitFor();
  await notes.locator(".entrance-note").filter({ hasText: "入口为域名且未选择入口解析" }).waitFor();
  assert.equal(await notes.locator(".entrance-note small").innerText(), realResult.node_names[realResult.node_order[0]]);
  const rateStat = page.locator(".stats .stat").filter({ hasText: "可用率" });
  const doneCells = realResult.node_order.length * (realResult.selected_items || []).length;
  await rateStat.filter({ hasText: "已完成 " + doneCells + " / " + doneCells * 2 }).waitFor();
  await page.unroute(linkPattern);
  await page.unroute(statusPattern);
  await page.unroute(resultPattern);
}
// History: named delete buttons, a clear confirmation naming the space, the
// no-match state with its reset, and keyboard access to a row.
async function verifyHistoryPage(page) {
  await page.goto(process.argv[2] + "/#history");
  await page.getByRole("heading", { name: "任务历史" }).waitFor();
  const del = page.locator(".row-delete").first();
  assert.match(await del.getAttribute("aria-label"), /^删除「.+」$/);
  await page.getByRole("button", { name: "清空历史" }).click();
  const dialog = page.getByRole("alertdialog");
  await dialog.filter({ hasText: "「个人空间」" }).waitFor();
  await dialog.getByRole("button", { name: "取消" }).click();
  await dialog.waitFor({ state: "detached" });
  const rows = await page.locator(".task-row").count();
  assert(rows > 0);
  const search = page.getByLabel("搜索任务");
  await search.fill("不存在的检测名称-xyz");
  await page.getByText("没有符合条件的测试。").waitFor();
  assert.equal(await page.locator(".task-row").count(), 0);
  await page.getByRole("button", { name: "清除筛选" }).click();
  await page.locator(".task-row").first().waitFor();
  assert.equal(await page.locator(".task-row").count(), rows);
  // Tab from the search field reaches the first row; Enter opens it.
  await search.focus();
  for (let i = 0; i < 12; i++) {
    await page.keyboard.press("Tab");
    if (await page.evaluate(() => document.activeElement?.classList.contains("task-row"))) break;
  }
  assert(await page.evaluate(() => document.activeElement?.classList.contains("task-row")));
  await page.keyboard.press("Enter");
  await page.getByRole("heading", { name: /检测报告|任务进度/ }).waitFor();
}
// Administrators edit quotas in place; forms open with the current values and
// a backend quota refusal names the backend and the resource.
async function verifyQuotaEditing(page) {
  const base = process.argv[2];
  const GiB = 1073741824;
  await page.goto(base + "/#usage");
  await page.getByRole("heading", { name: "当期额度" }).waitFor();
  const download = page.locator(".stats .meter").filter({ hasText: "下载流量" });
  // Unlimited reads "已用 X · 不限" once; "/ 不限" is never stacked.
  assert.match(await download.innerText(), /已用\s*\S+.*·\s*不限/s);
  await page.locator(".quota-backend-card").first().waitFor();
  assert(!(await page.locator("#content").innerText()).includes("/ 不限"));
  await verifyUsageWarning(page);
  await page.getByRole("button", { name: "编辑额度" }).click();
  const space = page.locator(".quota-editor").first();
  assert(await space.locator('input[name="tasks_unlimited"]').isChecked());
  assert(await space.getByLabel("月任务数").isDisabled());
  assert(await space.locator('input[name="download_unlimited"]').isChecked());
  assert(await space.getByLabel("月下载额度").isDisabled());
  await space.locator('input[name="download_unlimited"]').uncheck();
  await space.getByLabel("月下载额度").fill("5");
  await space.getByRole("button", { name: "保存额度" }).click();
  await page.locator("#notice").filter({ hasText: "额度已保存。" }).waitFor();
  await page
    .locator(".stats .meter")
    .filter({ hasText: "下载流量" })
    .filter({ hasText: "5 GiB" })
    .waitFor();
  await page.reload();
  await page
    .locator(".stats .meter")
    .filter({ hasText: "下载流量" })
    .filter({ hasText: "5 GiB" })
    .waitFor();
  const usage = await page.evaluate(async () => (await fetch("/v1/usage")).json());
  assert.equal(usage.limits.download_bytes, 5 * GiB);
  assert.equal(usage.editable, true);

  // Each backend is a card with three mini meters for the space's share;
  // administrators also see a finite backend total. Both are editable in one
  // unified prefilled form.
  await page.getByRole("heading", { name: "按后端" }).waitFor();
  const row = () =>
    page
      .locator(".quota-backend-card")
      .filter({ has: page.getByRole("heading", { name: "受控执行点", exact: true }) });
  assert.equal(await row().locator(".meter").count(), 3);
  assert.equal(await row().locator(".quota-total-note").count(), 0);
  await row().getByRole("button", { name: "编辑「受控执行点」的额度" }).click();
  const editor = page.locator(".quota-editor").last();
  const backendForm = editor.locator("form").first();
  assert(await backendForm.locator('input[name="scope_tasks_unlimited"]').isChecked());
  await backendForm.locator('input[name="scope_tasks_unlimited"]').uncheck();
  await backendForm.locator('input[name="scope_tasks"]').fill("7");
  await backendForm.getByRole("button", { name: "保存后端额度" }).click();
  await row().locator(".meter").filter({ hasText: /任务数\s*\d+ \/ 7/ }).waitFor();
  // Exhaust the backend total so the next submission is refused.
  await row().getByRole("button", { name: "编辑「受控执行点」的额度" }).click();
  assert.equal(await backendForm.locator('input[name="scope_tasks"]').inputValue(), "7");
  assert(await backendForm.locator('input[name="total_tasks_unlimited"]').isChecked());
  await backendForm.locator('input[name="total_tasks_unlimited"]').uncheck();
  await backendForm.locator('input[name="total_tasks"]').fill("0");
  await backendForm.getByRole("button", { name: "保存后端额度" }).click();
  await row().locator(".quota-total-note").filter({ hasText: /后端总量：任务数 \d+ \/ 0/ }).waitFor();
  // The exhausted total caps what the space can still use there.
  await row().locator(".meter.bad").filter({ hasText: "任务数" }).waitFor();

  // The account quota modal opens with the saved personal quota (no nested details folds).
  await page.goto(base + "/#admin/members/accounts");
  const tabpanel = page.locator("#content [role=tabpanel]");
  await tabpanel.locator(".entity-row").first().waitFor();
  assert.equal(await tabpanel.locator("details.fold-card").count(), 0);
  const accountRow = tabpanel.locator(".entity-row").filter({ hasText: "test-admin" });
  await accountRow.getByRole("button", { name: "月度额度" }).click();
  const limitDialog = page.getByRole("dialog", { name: "设置个人月度额度" });
  await limitDialog.waitFor();
  await limitDialog.getByLabel("月下载额度").waitFor();
  assert.equal(await limitDialog.getByLabel("月下载额度").inputValue(), "5");
  assert.equal(await limitDialog.getByLabel("流量单位").inputValue(), String(GiB));
  assert(await limitDialog.locator('input[name="tasks_unlimited"]').isChecked());
  await limitDialog.locator('input[name="download_unlimited"]').check();
  await limitDialog.getByRole("button", { name: "保存个人额度" }).click();
  await limitDialog.waitFor({ state: "detached" });
  await page.locator("#notice").filter({ hasText: "个人额度已保存。" }).waitFor();
  // The group allocation modal opens with the group's current allocation.
  await page.locator(".admin-subtabs").getByRole("tab", { name: /群资源分配/ }).click();
  await tabpanel
    .locator(".entity-row")
    .filter({ hasText: "受控测试群" })
    .getByRole("button", { name: "编辑分配" })
    .click();
  const grantDialog = page.getByRole("dialog", { name: "编辑群资源分配" });
  await grantDialog.waitFor();
  assert.equal(await grantDialog.getByLabel("群 ID").inputValue(), "-100321");
  assert.equal(await grantDialog.getByLabel("群名称").inputValue(), "受控测试群");
  assert.equal(await grantDialog.getByLabel("月任务数").inputValue(), "2");
  assert.equal(await grantDialog.getByLabel("月下载额度").inputValue(), "1024");
  assert.equal(await grantDialog.getByLabel("流量单位").inputValue(), "1");
  assert(await grantDialog.getByLabel("受控执行点").isChecked());
  assert(await grantDialog.getByLabel("启用群入口").isChecked());
  await grantDialog.getByRole("button", { name: "取消", exact: true }).click();
  await grantDialog.waitFor({ state: "detached" });
  // Typing the ID of an existing group in a new allocation modal auto-loads it
  // and switches the modal title to "编辑群资源分配".
  await tabpanel.getByRole("button", { name: "新增群分配" }).click();
  const newGrantDialog = page.getByRole("dialog", { name: "新增群资源分配" });
  await newGrantDialog.waitFor();
  assert(await newGrantDialog.locator('input[name="tasks_unlimited"]').isChecked());
  const activeModal = page.locator(".modal-dialog");
  await activeModal.getByLabel("群 ID").fill("-100321");
  await activeModal.getByLabel("群 ID").blur();
  const loadedGrantDialog = page.getByRole("dialog", { name: "编辑群资源分配" });
  await loadedGrantDialog.waitFor();
  await loadedGrantDialog.getByText("已自动载入「受控测试群」的现有分配配置。").waitFor();
  assert.equal(await loadedGrantDialog.getByLabel("月任务数").inputValue(), "2");
  await loadedGrantDialog.getByRole("button", { name: "取消", exact: true }).click();
  await loadedGrantDialog.waitFor({ state: "detached" });

  // Direct launch refusal names the exhausted backend and resource in place.
  await page.goto(base + "/#new");
  await page.getByRole("heading", { name: "新建测试" }).waitFor();
  await page
    .getByLabel("订阅或节点配置")
    .fill("proxies:\n  - {name: quota-node, type: socks5, server: 127.0.0.1, port: 1}");
  for (const box of await page.locator('input[name="backends"]').all())
    if (await box.isEnabled()) await box.uncheck();
  await page.getByLabel(/受控执行点/).check();
  await page.getByRole("button", { name: "预览节点与额度" }).click();
  await page.locator(".preview-drawer").waitFor();
  await page.getByText("各后端剩余额度", { exact: true }).click();
  const remaining = page
    .locator(".backend-remaining tr")
    .filter({ hasText: "受控执行点" })
    .locator("td");
  assert.equal(await remaining.nth(1).innerText(), "0");
  assert.equal(await remaining.nth(2).innerText(), "不限");
  await page.locator(".workbench-summary-card button[data-main]").click();
  await page
    .locator(".diag-card")
    .filter({ hasText: "后端「受控执行点」的任务数总额度不足（剩余 0）" })
    .waitFor();
  // Restore the backend so later steps can submit to it.
  const restore = await page.evaluate(async () => {
    const { put } = await import("/assets/ui.js");
    await put("/v1/admin/quota", {
      scope: "*",
      backend_id: "local-fixture",
      limits: { tasks: -1, download_bytes: -1, upload_bytes: -1 },
    });
    return (await (await fetch("/v1/usage")).json()).backends.find((b) => b.id === "local-fixture");
  });
  assert.equal(restore.total_limits.tasks, -1);
  assert.equal(restore.scope_limits.tasks, 7);
  // Other refusal kinds name their source as well.
  const texts = await page.evaluate(async () => {
    const { friendlyMessage } = await import("/assets/ui.js");
    const q = (details) => friendlyMessage("insufficient remaining quota for this scope", { code: "quota_exceeded", details });
    return [
      q({ limit_kind: "scope_backend", backend_id: "b", backend_name: "东京", resource: "download", remaining: 1048576 }),
      q({ limit_kind: "scope", resource: "upload", remaining: 0 }),
    ];
  });
  assert.equal(texts[0], "当前空间在后端「东京」上的下载流量额度不足（剩余 1 MiB）。可减少节点、改选其他后端或切换资源空间。");
  assert.match(texts[1], /^当前空间的上传流量额度不足（剩余 0 B）/);
  // Clear dirty launch workbench state before subsequent navigation checks.
  await page.evaluate(async () => (await import("/assets/ui.js")).clearUnsaved(document.body));
  await page.goto(base + "/#home");
  await page.getByRole("heading", { name: "检测工作台" }).waitFor();
}

(async () => {
  const browser = await chromium.launch({
    headless: true,
    executablePath: process.env.TIDEECHO_CHROME || undefined,
  });
  try {
    const ctx = await browser.newContext({
      viewport: { width: 1360, height: 850 },
      locale: "zh-CN",
    });
    const page = await ctx.newPage();
    page.setDefaultTimeout(12000);
    const errors = [];
    page.on("pageerror", (e) => {
      errors.push(e.message);
      console.error("pageerror:", e.message);
    });
    await page.goto(process.argv[2]);
    await page.getByRole("heading", { name: "登录汐音" }).waitFor();
    await page.getByLabel("账号", { exact: true }).fill("test-admin");
    await page.getByLabel("密码", { exact: true }).fill("workspace-fixture");
    await page.locator("#login-form").evaluate((form) => form.requestSubmit());
    await page.getByRole("heading", { name: "检测工作台" }).waitFor();
    const save = async (n) => {
      if (process.env.TIDEECHO_SCREENSHOT_DIR)
        await page.screenshot({
          path: path.join(process.env.TIDEECHO_SCREENSHOT_DIR, n + ".png"),
        });
    };
    await save("desktop");
    // The home quick launch stays lightweight without embedding the advanced wall.
    await page.locator(".home-quick-card.launch-card h2").filter({ hasText: "极速直测" }).waitFor();
    assert.equal(await page.locator(".home-quick-card .custom-tabs").count(), 0);
    await page.locator(".home-quick-card").getByRole("button", { name: "高级自定义" }).waitFor();
    await verifyHiddenScope(page);
    // A new instance shows the three-step guide instead of zero counters.
    const guide = page.locator(".getting-started");
    await guide.getByRole("heading", { name: "开始使用" }).waitFor();
    assert.equal(await guide.locator("li").count(), 3);
    assert.equal(await page.locator("#content .stats").count(), 0);
    // The guide is the only call to action: the empty recent list is one line.
    await page.locator(".recent-empty").waitFor();
    assert.equal(await page.getByRole("link", { name: "开始首次检测" }).count(), 0);
    await verifyBaselineHelpers(page);
    // Backend limit: N = 1 by default, then 2 for the multi-backend flows.
    await verifyBackendLimitSingle(page);
    await verifyMaxBackendsSetting(page, 2);
    await verifyBackendCap(page);
    // "高级自定义" on #home carries current input directly into #new.
    await page.getByLabel("订阅或节点配置").fill("https://example.test/from-home");
    await page.locator(".home-quick-card").getByRole("button", { name: "高级自定义" }).click();
    await page.getByRole("heading", { name: "新建测试" }).waitFor();
    assert.equal(
      await page.getByLabel("订阅或节点配置").inputValue(),
      "https://example.test/from-home",
    );
    await page.getByRole("button", { name: "清空输入" }).click();
    await verifyWorkbench(page);
    await page.getByLabel("订阅或节点配置").fill("https://example.test/sub");
    assert.equal(
      await page.getByLabel("HTTP(S) 地址用途").inputValue(),
      "subscription_url",
    );
    await page.getByRole("button", { name: "选择文件" }).click();
    assert(await page.getByLabel("节点配置文件").isVisible());
    await page.getByRole("button", { name: "粘贴内容" }).click();
    assert.equal(
      await page.getByLabel("订阅或节点配置").inputValue(),
      "https://example.test/sub",
    );
    await verifyProxyAndDiscard(page, false);
    await verifyControlHeights(page, 38);
    await page.getByLabel(/未公布目录的远端/).check();
    await page.getByLabel(/受控执行点/).check();
    await page
      .getByLabel("订阅或节点配置")
      .fill(process.env.TIDEECHO_FIXTURE_SUB + "?flow=ordinary");
    await page.getByLabel("HTTP(S) 地址用途").selectOption("subscription_url");
    await page.getByRole("button", { name: "预览节点与额度" }).click();
    await page.locator(".preview-drawer").waitFor();
    // The sticky summary card picks up the preview's node count.
    await page.locator(".workbench-summary-card").filter({ hasText: "1 个命中节点" }).waitFor();
    await page.getByText("各后端检测能力", { exact: true }).click();
    const matrix = page
      .locator(".preview-drawer details")
      .filter({ has: page.getByText("各后端检测能力", { exact: true }) });
    const local = matrix
      .getByRole("row")
      .filter({ hasText: "受控执行点" })
      .locator("td");
    const remote = matrix
      .getByRole("row")
      .filter({ hasText: "未公布目录的远端" })
      .locator("td");
    assert.notEqual(await local.nth(1).innerText(), "—");
    assert.notEqual(await local.nth(2).innerText(), "—");
    assert.notEqual(await remote.nth(3).innerText(), "—");
    await page.getByLabel(/未公布目录的远端/).uncheck();
    // The preview no longer matches the configuration: its count leaves the summary and drawer turns stale.
    assert.equal(
      await page.locator(".workbench-summary-card").filter({ hasText: "个命中节点" }).count(),
      0,
    );
    await page.locator(".preview-drawer.is-stale").waitFor();
    await save("wizard-options");
    // Saving a reusable preset happens cleanly in the modal dialog.
    await page.getByRole("button", { name: "保存为常用方案" }).click();
    const saveRuleDialog = page.getByRole("dialog", { name: "保存为常用方案" });
    await saveRuleDialog.waitFor();
    await saveRuleDialog.getByLabel("规则名称").fill("浏览器首测");
    const saved = page.waitForResponse(
      (r) => r.url().endsWith("/v1/rules") && r.request().method() === "POST",
    );
    await saveRuleDialog.getByRole("button", { name: "保存规则", exact: true }).click();
    const savedResponse = await saved;
    assert(savedResponse.ok(), await savedResponse.text());
    await saveRuleDialog.waitFor({ state: "detached" });
    // The "saved" toast sits clear of the desktop summary Start button.
    await verifyToastClearsActionBar(page, "规则已保存");
    await page.locator(".workbench-summary-card button[data-main]").click();
    await openReportWhenDone(page);
    await page.locator(".report-customizer").waitFor();
    await page.evaluate(() => document.querySelector(".result-image").decode());
    assert(
      new URL(
        await page.locator(".result-image").getAttribute("src"),
        process.argv[2],
      ).searchParams.has("hide_columns"),
    );
    await save("desktop-report");
    const taskURL = page.url();
    assert.match(taskURL, /[?&]report=\d+/);
    assert.equal(new URL(taskURL).hash, "");
    await page.getByRole("link", { name: "下载 JSON" }).waitFor();
    await verifyDialogFocus(page);
    await verifyOfflineBanner(page);
    assert(!/task_[0-9a-f]+/.test(await page.locator("#content").innerText()));
    assert(
      !/task_/.test(
        await page
          .getByRole("link", { name: "下载 PNG" })
          .getAttribute("download"),
      ),
    );
    // Single-node Report Observations view: clean node summary header, single-
    // line proto tag, no redundant node search box or repeated node column,
    // and human-readable failure owners & reasons.
    const singleHeader = page.locator(".obs-single-header");
    await singleHeader.locator(".obs-single-name").filter({ hasText: "boundary-node" }).waitFor();
    const protoTag = singleHeader.locator(".proto-tag");
    await protoTag.filter({ hasText: "SOCKS5" }).waitFor();
    const protoSingleLine = await protoTag.evaluate((n) => {
      const range = document.createRange();
      range.selectNodeContents(n);
      const rects = [...range.getClientRects()].filter((r) => r.width > 0);
      const tops = rects.map((r) => r.top + r.height / 2);
      const lineH = parseFloat(getComputedStyle(n).fontSize) * 0.9;
      return tops.length > 0 && Math.max(...tops) - Math.min(...tops) <= lineH;
    });
    assert.equal(protoSingleLine, true, "proto-tag must not wrap across lines");
    assert.equal(await page.getByLabel("节点", { exact: true }).count(), 0);
    assert.equal(await page.locator("#content table th").filter({ hasText: /^节点$/ }).count(), 0);
    const obsHelpers = await page.evaluate(async () => {
      const { failureOwnerLabel, readableReason } = await import("/assets/reports.js");
      return {
        nodeOwner: failureOwnerLabel("node"),
        serviceOwner: failureOwnerLabel("service"),
        srcReason: readableReason("source=latency.tcp").text,
        bwReason: readableReason("total_bytes=1048576; elapsed=1200ms;").text,
      };
    });
    assert.equal(obsHelpers.nodeOwner, "节点连接问题");
    assert.equal(obsHelpers.serviceOwner, "目标服务受限");
    assert.equal(obsHelpers.srcReason, "基于 TCP 延迟 采样计算");
    assert.match(obsHelpers.bwReason, /^传输 1 MiB · 用时 1200 ms$/);
    await page.setViewportSize({ width: 390, height: 844 });
    assert(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth,
      ),
    );
    await page.evaluate(() => document.querySelector(".result-image").decode());
    assert(
      await page
        .locator(".result-image")
        .evaluate((img) => img.naturalWidth >= 690),
    );
    await page.evaluate(() => window.scrollTo(0, 0));
    await save("mobile-report");
    await openNav(page, "常用规则");
    await page.getByText("浏览器首测", { exact: true }).waitFor();
    await page.getByRole("link", { name: "使用规则" }).click();
    await verifyProxyAndDiscard(page, true);
    await openNav(page, "常用规则");
    await page.getByRole("link", { name: "使用规则" }).click();
    await page
      .getByLabel("订阅或节点配置")
      .fill(process.env.TIDEECHO_FIXTURE_SUB + "?flow=rule");
    await page.getByLabel("HTTP(S) 地址用途").selectOption("subscription_url");
    await verifyControlHeights(page, 44);
    await verifyMobileBaseline(page);
    await page.getByRole("button", { name: "更新或另存方案" }).click();
    const updateRuleDialog = page.getByRole("dialog", { name: "保存或更新常用方案" });
    await updateRuleDialog.waitFor();
    await updateRuleDialog.getByLabel("规则名称").fill("更新后的连通性规则");
    const updated = page.waitForResponse(
      (r) => r.url().includes("/v1/rules/") && r.request().method() === "PUT",
    );
    await updateRuleDialog.getByRole("button", { name: "更新此规则" }).click();
    const updatedResponse = await updated;
    assert(updatedResponse.ok(), await updatedResponse.text());
    await updateRuleDialog.waitFor({ state: "detached" });
    await page.locator(".workbench-summary-card button[data-main]").click();
    await openReportWhenDone(page);
    await openNav(page, "常用规则");
    await page.getByText("更新后的连通性规则", { exact: true }).waitFor();
    assert.equal(await page.getByRole("link", { name: "使用规则" }).count(), 1);
    await openNav(page, "资源用量");
    await page.getByRole("heading", { name: "当期额度" }).waitFor();
    await openNav(page, "账号设置");
    await page.getByRole("heading", { name: "登录身份" }).waitFor();
    await verifyAccountLayout(page);
    await verifyPasswordCheck(page);
    await verifyUnsavedGuard(page);
    // On mobile, administration renders compact 6-module switcher.
    await page.locator(".admin-mobile-switcher").waitFor();
    await page.locator(".admin-mobile-switcher .admin-nav-item").filter({ hasText: "成员与审计" }).click();
    await page.locator(".admin-subtabs").getByRole("tab", { name: /群资源分配/ }).click();
    await page.getByRole("heading", { name: "群资源分配" }).waitFor();
    // Desktop viewport: verify Overview, 6-module sidebar navigation, instant-save targets, and retention guard.
    await page.setViewportSize({ width: 1360, height: 850 });
    await verifyAdminTabNavigation(page);
    await verifyAdminTabs(page);
    await page.locator(".admin-nav").getByRole("tab", { name: /成员与审计/ }).click();
    await page.locator(".admin-subtabs").getByRole("tab", { name: /群资源分配/ }).click();
    await page.getByRole("heading", { name: "群资源分配" }).waitFor();
    await page.setViewportSize({ width: 390, height: 844 });
    await page.locator("#nav").getByRole("link", { name: "工作台", exact: true }).click();
    await page.getByRole("heading", { name: "检测工作台" }).waitFor();
    // After the first tests: counters and recent tasks replace the guide.
    await page.locator("#content .stats .stat").first().waitFor();
    assert.equal(await page.locator(".getting-started").count(), 0);
    assert((await page.locator("#content .task-row").count()) > 0);
    await save("mobile-home");
    await page.goto(taskURL);
    await page.getByRole("heading", { name: "节点观测" }).waitFor();
    await page.setViewportSize({ width: 1360, height: 850 });
    await verifyHistoryPage(page);
    await verifyDarkBadgeContrast(page);
    await verifyReportHeadAndProgress(page, taskURL);
    await verifyAgentOnboarding(page);
    await verifyOfflineBackendHint(page);
    await verifyAllBackendsOffline(page, true, [
      process.argv[2] + "/#new",
      process.argv[2] + "/#home",
    ]);
    await verifyQuotaEditing(page);
    await page.setViewportSize({ width: 390, height: 844 });
    await verifySessionExpiry(page);
    await openNav(page, "账号设置");
    await page.getByRole("button", { name: "退出当前会话" }).click();
    await page.getByRole("heading", { name: "登录汐音" }).waitFor();
    assert.deepEqual(errors, []);
    await verifyKeyboardPath(browser);
    // A native-like Telegram bridge supplies a server-signed fixture. All
    // account and task calls continue to hit the real Go controller.
    const second = await browser.newContext({
      viewport: { width: 390, height: 844 },
      locale: "zh-CN",
    });
    const mini = await second.newPage();
    let start = "";
    await mini.route("https://telegram.org/js/telegram-web-app.js", (route) =>
      route.fulfill({
        contentType: "text/javascript",
        body:
          "window.Telegram={WebApp:{initData:" +
          JSON.stringify(signedLaunch(start)) +
          ",ready(){},expand(){},isVersionAtLeast(){return false;}}};",
      }),
    );
    // Members see the offline-backend count too, but without the admin link.
    await mini.route(/\/v1\/backends(\?|$)/, async (route) => {
      const response = await route.fetch();
      const json = await response.json().catch(() => ({}));
      const list = json.backends || [];
      if (!list.some((b) => b.state === "online"))
        list.push({ id: "ghost-online", name: "演示在线后端", kind: "remote", state: "online" });
      list.push({ id: "ghost-offline", name: "演示离线后端", kind: "remote", state: "offline" });
      // Members may have no personal backends (an error); serve a list anyway.
      await route.fulfill({ status: 200, json: { ...json, backends: list } });
    });
    await mini.goto(process.argv[2] + "/mini-app");
    await mini.getByRole("heading", { name: "检测工作台" }).waitFor();
    const memberHint = mini.locator(".backend-offline-hint");
    await memberHint.filter({ hasText: /\d+ 个执行后端离线/ }).waitFor();
    assert.equal(await memberHint.getByRole("link").count(), 0);
    await mini.unroute(/\/v1\/backends(\?|$)/);
    await verifyAllBackendsOffline(mini, false, [process.argv[2] + "/mini-app"]);
    await mini.goto(process.argv[2] + "/mini-app" + new URL(taskURL).search);
    await mini.getByRole("heading", { name: "检测报告" }).waitFor();
    await mini
      .locator("#content .note")
      .filter({ hasText: /当前账号没有此操作的权限/ })
      .waitFor();
    assert.equal(
      await mini.getByRole("link", { name: "下载 JSON" }).count(),
      0,
    );
    await mini.getByLabel("资源空间").selectOption("-100321");
    await mini.getByRole("heading", { name: "检测工作台" }).waitFor();
    // The start button is still the page's only Mini App main action.
    await mini.locator(".launch-card").waitFor();
    assert.equal(await mini.locator("#content [data-main]").count(), 1);
    assert.equal(
      await mini.locator("#content [data-main]").innerText(),
      "开始测试",
    );
    await mini
      .getByLabel("订阅或节点配置")
      .fill(
        "proxies:\n  - {name: group-node, type: socks5, server: 127.0.0.1, port: 1}",
      );
    await mini.locator(".home-quick-card").getByRole("button", { name: "高级自定义" }).click();
    await mini.getByRole("heading", { name: "新建测试" }).waitFor();
    const draftResponse = mini.waitForResponse((r) =>
      r.url().endsWith("/v1/preview"),
    );
    await mini.getByRole("button", { name: "预览节点与额度" }).click();
    await mini.locator(".preview-drawer").waitFor();
    const preview = await (await draftResponse).json();
    const groupID = "-100321";
    start = "launch_cross_device";
    await mini.route("**/v1/telegram/launch/cross_device", (r) =>
      r.fulfill({ json: { group_id: groupID, draft_id: preview.draft_id } }),
    );
    await mini.goto(process.argv[2] + "/mini-app");
    await mini.getByRole("heading", { name: "提交前确认" }).waitFor();
    await mini.getByText("使用群「受控测试群」额度").waitFor();
    assert.equal(await mini.getByLabel("资源空间").inputValue(), groupID);
    await mini.getByRole("button", { name: "确认并开始测试" }).click();
    await openReportWhenDone(mini);
    const groupSearch = new URL(mini.url()).search;
    start = "";
    await mini.getByRole("link", { name: "返回历史" }).click();
    await mini.reload();
    const reportNumber = new URLSearchParams(groupSearch).get("report");
    const recent = mini.locator(".task-row").first();
    await recent.waitFor();
    assert(!/task_[0-9a-f]+/.test(await recent.innerText()));
    await mini.getByLabel("搜索任务").fill("无匹配的检测名称");
    await mini.getByRole("button", { name: "清除筛选" }).click();
    await recent.waitFor();
    assert.equal(await recent.getAttribute("href"), "?report=" + reportNumber);
    assert.equal(await mini.getByLabel("资源空间").inputValue(), groupID);
    await mini.goto(process.argv[2] + "/mini-app" + groupSearch);
    await mini.getByRole("heading", { name: "节点观测" }).waitFor();
    assert.equal(await mini.getByLabel("资源空间").inputValue(), groupID);
    start = await mini.evaluate(
      async (number) =>
        (await (await fetch("/v1/workspace/task/" + number)).json()).resource
          .task_id,
      reportNumber,
    );
    await mini.goto(process.argv[2] + "/mini-app");
    await mini.getByRole("heading", { name: "节点观测" }).waitFor();
    assert.equal(await mini.getByLabel("资源空间").inputValue(), groupID);
    const selectedUsage = await mini.evaluate(
      async () => await (await fetch("/v1/usage?group_id=-100321")).json(),
    );
    assert.equal(selectedUsage.used.tasks, 1);
    // Members see their space's per-backend usage without edit controls or
    // backend totals.
    assert.equal(selectedUsage.editable, false);
    assert(selectedUsage.backends.every((b) => !("total_limits" in b)));
    await openNav(mini, "资源用量");
    await mini.getByRole("heading", { name: "按后端" }).waitFor();
    await mini.getByText("受控执行点", { exact: true }).first().waitFor();
    assert.equal(await mini.getByRole("button", { name: "编辑额度" }).count(), 0);
    assert.equal(await mini.getByRole("button", { name: "编辑" }).count(), 0);
    assert.equal(await mini.locator(".quota-total-note").count(), 0);
    const comparison = await mini.evaluate(async () => {
      const { compareReports } = await import("/assets/reports.js");
      const result = (id, keys) => ({
        node_order: Object.keys(keys),
        node_names: Object.fromEntries(
          Object.keys(keys).map((k) => [k, "同名节点"]),
        ),
        node_keys: keys,
        measurements: Object.keys(keys).map((k) => ({
          node_id: k,
          backend_id: "local",
          item_id: "latency.tcp",
          status: "success",
          unit: "ms",
          has_value: true,
          value: id,
        })),
      });
      return [
        compareReports(
          result(0, { a: "shared" }),
          result(2, { b: "shared" }),
        )[0][5],
        compareReports(
          result(0, { a: "same", c: "same" }),
          result(2, { b: "same" }),
        )[0][5],
      ];
    });
    assert.deepEqual(comparison, ["2 ms", "节点无法唯一匹配"]);
    await second.close();
    console.log(
      "PASS independent Chrome desktop/mobile: login, lightweight home quick-launch & Advanced transfer, hidden .scope check, first-use guide, ui baseline helpers, dual-column new-test workbench (scene cards, progressive customization, conditional bandwidth controls, sticky summary, modal rule saving, field-level checks), offline backend hint, control heights, Report Observations (single-node header, non-wrapping proto-tag, human-readable failure owners & reasons), report actions and progress page, history delete names and keyboard rows, usage meters, dialog focus trap, offline banner, unsaved-change guard, session expiry return, mobile touch sizes and More-panel preferences, task preview and confirm, rule, completed report, usage, account (block layout, 3-step Telegram binding guide, live password check), 6-module admin (Overview KPIs/alerts, legacy 12-tab redirects, instant-save targets, 3-tab Studio probe modal, modal accounts & groups, vertical tablist keys, guarded switch), task page breadcrumb, history, reverse backend guided onboarding & fixed-footer modal, quota editing and backend quota refusal, dark badge contrast (AA), logout, keyboard-only login/start/open report/delete; signed Mini App fixture, cross-account denial, group billing, zero-value and ambiguous-node report comparisons",
    );
  } finally {
    await browser.close();
  }
})().catch((e) => {
  console.error(e);
  process.exitCode = 1;
});
