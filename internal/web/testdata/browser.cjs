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
  const destination = page.getByRole("link", { name, exact: true });
  if (!(await destination.isVisible()))
    await page.getByRole("button", { name: "更多" }).click();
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
    (r) => r.request().method() === "POST" && r.url().endsWith("/preview"),
  );
  await page.getByRole("button", { name: "解析并预览" }).click();
  const preview = await (await response).json();
  assert.equal(preview.valid, 1);
  assert.equal(preview.nodes[0].name, "office-node");
  await page.getByRole("heading", { name: "调整检测条件" }).waitFor();
  assert.match(page.url(), /[?&]draft=\d+/);
  await page.reload();
  await page.getByRole("heading", { name: "调整检测条件" }).waitFor();
  const other = await page.context().newPage();
  const draftURL = process.argv[2] + "/#draft/" + preview.draft_id;
  await other.goto(draftURL);
  await other.getByRole("heading", { name: "提交前确认" }).waitFor();
  if (rule) {
    await page.getByRole("button", { name: "检查额度与测试范围" }).click();
    await page.getByRole("heading", { name: "提交前确认" }).waitFor();
  }
  const canceled = page.waitForResponse(
    (r) =>
      r.request().method() === "DELETE" &&
      r.url().endsWith("/v1/drafts/" + preview.draft_id),
  );
  await page
    .getByRole("button", { name: rule ? "取消草稿" : "重新导入" })
    .click();
  assert.equal((await canceled).status(), 200);
  if (rule) {
    await page.getByRole("heading", { name: "检测工作台" }).waitFor();
  } else {
    await page.getByLabel("订阅或节点配置").waitFor();
    assert.equal(new URL(page.url()).hash, "#new");
    assert.equal(await page.getByLabel("订阅或节点配置").inputValue(), "");
  }
  const replay = other.waitForResponse(
    (r) => r.url().endsWith("/v1/tasks") && r.request().method() === "POST",
  );
  await other.getByRole("button", { name: "确认并开始测试" }).click();
  assert.equal((await replay).status(), 404);
  await other.getByRole("heading", { name: "草稿已失效" }).waitFor();
  await other.reload();
  await other.getByText(/此记录不存在或已不可访问/).waitFor();
  assert.equal(
    await other.getByRole("button", { name: "确认并开始测试" }).count(),
    0,
  );
  await other.close();
}
// Reverse backend onboarding: address validation, one-time commands, enrollment
// picked up by the 10 s refresh, agent row labels, and code revocation.
async function verifyAgentOnboarding(page) {
  const base = process.argv[2];
  await page.goto(base + "/#admin/backends");
  await page.getByRole("heading", { name: "反向后端接入" }).waitFor();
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
  await page.getByRole("button", { name: "添加反向后端" }).click();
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
    await page.getByLabel(/^名称/).fill(name);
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
  const image = "ghcr.io/sakullla/shione:latest";
  assert.equal(
    docker,
    `docker run --rm -v shione-agent:/var/lib/shione ${image} agent enroll --server 'https://shione.example/base' --code '${issued.code}' && docker run -d --name shione-agent --init --restart unless-stopped -v shione-agent:/var/lib/shione ${image} agent run`,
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
  // The tab badge follows the polled backend count.
  const backendCount = (await (await page.request.get(base + "/v1/admin/backends")).json()).backends.length;
  await page
    .getByRole("tab", { name: /执行后端/ })
    .locator(".tab-count")
    .filter({ hasText: new RegExp("^" + backendCount + "$") })
    .waitFor();
  // The used code leaves the unused list and its commands are withdrawn.
  assert.equal(await page.locator(".agent-result pre").count(), 0);
  assert.equal(await page.locator(".list-row").filter({ hasText: "有效期至" }).count(), 0);

  // An agent without targets is flagged.
  await row.getByRole("button", { name: "编辑" }).click();
  assert(await page.locator("select[name=kind]").isDisabled());
  await page.locator("textarea[name=targets]").fill("");
  // Wait for the save to finish: it resets the form, which would otherwise
  // detach the next edit form opened below.
  const cleared = page.waitForResponse(
    (r) => r.url().endsWith("/v1/admin/backends") && r.request().method() === "POST",
  );
  await page.getByRole("button", { name: "保存修改" }).click();
  assert.equal((await cleared).status(), 200);
  await page.getByRole("button", { name: "保存后端" }).waitFor();
  await page
    .locator(".list-row")
    .filter({ hasText: "家里的执行机" })
    .getByText("未配置检测目标")
    .waitFor();

  // Recommended presets fill the agent's targets without hand-written JSON.
  await row.getByRole("button", { name: "编辑" }).click();
  const targetsArea = page.locator("textarea[name=targets]");
  assert.equal(await targetsArea.inputValue(), "");
  await page.getByRole("button", { name: "基础连通性与出口归属" }).click();
  await page.getByRole("button", { name: "一键填入全部推荐" }).click();
  const filled = JSON.parse(await targetsArea.inputValue());
  assert.equal(filled.length, 11);
  assert.equal(new Set(filled.map((x) => x.purpose + x.service + x.url)).size, 11);
  // Applying the same preset twice adds nothing.
  await page.getByRole("button", { name: "带宽测速（下载与上传）" }).click();
  await page.locator("#notice").filter({ hasText: "已全部在列表中" }).waitFor();
  assert.equal(JSON.parse(await targetsArea.inputValue()).length, 11);
  const saved = page.waitForResponse(
    (r) => r.url().endsWith("/v1/admin/backends") && r.request().method() === "POST",
  );
  await page.getByRole("button", { name: "保存修改" }).click();
  assert.equal((await saved).status(), 200);
  await page
    .locator(".list-row")
    .filter({ hasText: "家里的执行机" })
    .getByText("11 个目标")
    .waitFor();
  assert.equal(await row.getByText("未配置检测目标").count(), 0);
  const withTargets = (await (await page.request.get(base + "/v1/admin/backends")).json()).backends.find(
    (b) => b.id === backendID,
  );
  assert(!withTargets.targets_missing);
  const stored = withTargets.targets || [];
  assert.equal(stored.length, 11);
  assert(stored.some((x) => x.purpose === "download" && x.size_bytes === 26214400));
  assert(stored.some((x) => x.purpose === "service" && x.service === "netflix"));
  // Editing again round-trips the listed form without losing sizes.
  await row.getByRole("button", { name: "编辑" }).click();
  const resaved = page.waitForResponse(
    (r) => r.url().endsWith("/v1/admin/backends") && r.request().method() === "POST",
  );
  await page.getByRole("button", { name: "保存修改" }).click();
  assert.equal((await resaved).status(), 200);
  const again = (await (await page.request.get(base + "/v1/admin/backends")).json()).backends.find(
    (b) => b.id === backendID,
  );
  assert.deepEqual(again.targets, stored);
  // The edit form says shared targets only seed a reverse backend once, and
  // an unknown target key is rejected with its name instead of being dropped.
  await row.getByRole("button", { name: "编辑" }).click();
  await page
    .locator("#content form .note")
    .filter({ hasText: "之后修改全局检测目标不会同步到已注册的反向后端" })
    .waitFor();
  const keptTargets = await targetsArea.inputValue();
  let posted = 0;
  const countPost = (r) => {
    if (r.method() === "POST" && r.url().endsWith("/v1/admin/backends")) posted++;
  };
  page.on("request", countPost);
  await page.locator("#content form summary").filter({ hasText: "检测目标 JSON" }).click();
  await targetsArea.fill('[{"purpose":"latency","url":"https://d.example/","bogus":1}]');
  await page.getByRole("button", { name: "保存修改" }).click();
  await page.getByRole("alert").filter({ hasText: "未知字段「bogus」" }).waitFor();
  page.off("request", countPost);
  assert.equal(posted, 0);
  await targetsArea.fill(keptTargets);
  await page.getByRole("button", { name: "取消编辑" }).click();

  await page.getByRole("button", { name: "添加反向后端" }).click();
  await page.getByLabel("控制端地址").fill("https://shione.example");
  await generate("待撤销的码", "1");
  // In-page backend actions keep the one-time command on screen.
  await row.getByRole("button", { name: "探活" }).click();
  await page.locator("#notice").filter({ hasText: /探活失败|后端在线/ }).waitFor();
  assert.equal(await page.locator(".agent-result pre").count(), 2);
  const revocable = page.locator(".list-row").filter({ hasText: "待撤销的码" });
  await revocable.getByRole("button", { name: "撤销" }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "确认撤销" }).click();
  await revocable.waitFor({ state: "detached" });
  await page.getByText("暂无未使用的注册码。").waitFor();
  assert.equal(await page.locator(".agent-result pre").count(), 0);
  // The shared targets tab warns that changes do not reach enrolled agents.
  await page.getByRole("tab", { name: /检测目标/ }).click();
  await page
    .locator("#content .note")
    .filter({ hasText: "只在反向后端注册时复制一次" })
    .waitFor();
}
// Administrators edit quotas in place; forms open with the current values and
// a backend quota refusal names the backend and the resource.
async function verifyQuotaEditing(page) {
  const base = process.argv[2];
  const GiB = 1073741824;
  await page.goto(base + "/#usage");
  await page.getByRole("heading", { name: "当期额度" }).waitFor();
  const download = page.locator(".stats .meter").filter({ hasText: "下载流量" });
  assert.match(await download.innerText(), /不限/);
  await page.getByRole("button", { name: "编辑额度" }).click();
  const space = page.locator(".quota-editor").first();
  assert.equal(await space.getByLabel("月任务数").inputValue(), "-1");
  assert.equal(await space.getByLabel("月下载额度").inputValue(), "-1");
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

  // The per-backend table shows the space's share and, to administrators, the
  // backend total; both are editable with prefilled forms.
  await page.getByRole("heading", { name: "按后端" }).waitFor();
  assert.equal(
    await page.getByRole("columnheader", { name: "后端总量已用 / 上限" }).count(),
    1,
  );
  const row = () =>
    page.locator("tr").filter({ has: page.getByRole("cell", { name: "受控执行点", exact: true }) });
  await row().getByRole("button", { name: "编辑" }).click();
  const editor = page.locator(".quota-editor").last();
  const forms = editor.locator("form");
  assert.equal(await forms.nth(0).getByLabel("月任务数").inputValue(), "-1");
  await forms.nth(0).getByLabel("月任务数").fill("7");
  await forms.nth(0).getByRole("button", { name: "保存本空间额度" }).click();
  await row().getByRole("cell").nth(1).filter({ hasText: /任务数 \d+ \/ 7/ }).waitFor();
  // Exhaust the backend total so the next submission is refused.
  await row().getByRole("button", { name: "编辑" }).click();
  assert.equal(await forms.nth(0).getByLabel("月任务数").inputValue(), "7");
  assert.equal(await forms.nth(1).getByLabel("月任务数").inputValue(), "-1");
  await forms.nth(1).getByLabel("月任务数").fill("0");
  await forms.nth(1).getByRole("button", { name: "保存后端总量" }).click();
  await row().getByRole("cell").nth(2).filter({ hasText: /任务数 \d+ \/ 0/ }).waitFor();

  // The account quota form opens with the saved personal quota.
  await page.goto(base + "/#admin");
  await page.getByRole("tab", { name: /账号与群组/ }).click();
  const account = page.locator("details.fold-card").filter({ hasText: "test-admin" });
  await account.locator("summary").first().click();
  await account.getByText("替换月度额度").click();
  const limitForm = account.locator("form").filter({ has: page.getByLabel("月下载额度") });
  await limitForm.waitFor();
  assert.equal(await limitForm.getByLabel("月下载额度").inputValue(), "5");
  assert.equal(await limitForm.getByLabel("流量单位").inputValue(), String(GiB));
  assert.equal(await limitForm.getByLabel("月任务数").inputValue(), "-1");
  await limitForm.getByLabel("月下载额度").fill("-1");
  await limitForm.getByRole("button", { name: "设置个人额度" }).click();
  await page.locator("#notice").filter({ hasText: "个人额度已保存。" }).waitFor();
  // The group allocation form opens with the group's current allocation.
  await page
    .locator(".list-row")
    .filter({ hasText: "受控测试群" })
    .getByRole("button", { name: "修改分配" })
    .click();
  const grant = page
    .locator("details.fold-card")
    .filter({ hasText: "创建或替换群分配" });
  assert.equal(await grant.getByLabel("群 ID").inputValue(), "-100321");
  assert.equal(await grant.getByLabel("群名称").inputValue(), "受控测试群");
  assert.equal(await grant.getByLabel("月任务数").inputValue(), "2");
  assert.equal(await grant.getByLabel("月下载额度").inputValue(), "1024");
  assert.equal(await grant.getByLabel("流量单位").inputValue(), "1");
  assert(await grant.getByLabel("受控执行点").isChecked());
  assert(await grant.getByLabel("启用群入口").isChecked());
  // Typing the ID of an existing group in a blank form fills it too.
  await grant.getByRole("button", { name: "新建其他群分配" }).click();
  assert.equal(await grant.getByLabel("月任务数").inputValue(), "-1");
  await grant.getByLabel("群 ID").fill("-100321");
  await grant.getByLabel("群 ID").blur();
  await grant.getByText("正在修改「受控测试群」的现有分配。").waitFor();
  assert.equal(await grant.getByLabel("月任务数").inputValue(), "2");

  // The confirm step lists each selected backend's remaining quota, and the
  // refusal names the backend and the resource.
  await page.goto(base + "/#new");
  await page.getByRole("heading", { name: "导入测试节点" }).waitFor();
  await page
    .getByLabel("订阅或节点配置")
    .fill("proxies:\n  - {name: quota-node, type: socks5, server: 127.0.0.1, port: 1}");
  await page.getByRole("button", { name: "解析并预览" }).click();
  await page.getByRole("heading", { name: "调整检测条件" }).waitFor();
  for (const box of await page.locator('input[name="backends"]').all())
    if (await box.isEnabled()) await box.uncheck();
  await page.getByLabel(/受控执行点/).check();
  await page.getByRole("button", { name: "轻量连通性检查" }).click();
  await page.getByRole("button", { name: "检查额度与测试范围" }).click();
  await page.getByRole("heading", { name: "提交前确认" }).waitFor();
  await page.getByRole("heading", { name: "各后端剩余额度" }).waitFor();
  const remaining = page
    .locator(".backend-remaining tr")
    .filter({ hasText: "受控执行点" })
    .locator("td");
  assert.equal(await remaining.nth(1).innerText(), "0");
  assert.equal(await remaining.nth(2).innerText(), "不限");
  await page.getByRole("button", { name: "确认并开始测试" }).click();
  await page
    .locator("#notice")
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
    page.on("pageerror", (e) => errors.push(e.message));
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
    await page.getByRole("link", { name: "＋ 新建测试" }).click();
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
    await page.getByLabel("订阅或节点配置").fill("");
    await page.getByRole("button", { name: "解析并预览" }).click();
    await page.getByRole("alert").filter({ hasText: "请添加订阅" }).waitFor();
    await verifyProxyAndDiscard(page, false);
    await page.getByLabel(/未公布目录的远端/).check();
    await page.getByLabel(/受控执行点/).check();
    await page
      .getByLabel("订阅或节点配置")
      .fill(process.env.TIDEECHO_FIXTURE_SUB + "?flow=ordinary");
    await page.getByLabel("HTTP(S) 地址用途").selectOption("subscription_url");
    await page.getByRole("button", { name: "解析并预览" }).click();
    await page.getByRole("heading", { name: "调整检测条件" }).waitFor();
    await page.getByText("各后端检测能力", { exact: true }).click();
    const matrix = page
      .locator("details")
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
    await save("wizard-options");
    await page.getByRole("button", { name: "轻量连通性检查" }).click();
    await page.getByRole("button", { name: "检查额度与测试范围" }).click();
    await page.getByRole("heading", { name: "提交前确认" }).waitFor();
    await page.getByText("将检测条件保存为规则").click();
    await page.getByLabel("规则名称").fill("浏览器首测");
    const saved = page.waitForResponse(
      (r) => r.url().endsWith("/v1/rules") && r.request().method() === "POST",
    );
    await page.getByRole("button", { name: "保存规则", exact: true }).click();
    const savedResponse = await saved;
    assert(savedResponse.ok(), await savedResponse.text());
    await page.getByRole("button", { name: "确认并开始测试" }).click();
    await page
      .getByRole("heading", { name: "检测报告" })
      .waitFor({ timeout: 40000 });
    await page.evaluate(() => document.querySelector(".result-image").decode());
    await save("desktop-report");
    const taskURL = page.url();
    assert.match(taskURL, /[?&]report=\d+/);
    assert.equal(new URL(taskURL).hash, "");
    await page.getByRole("link", { name: "下载 JSON" }).waitFor();
    assert(!/task_[0-9a-f]+/.test(await page.locator("#content").innerText()));
    assert(
      !/task_/.test(
        await page
          .getByRole("link", { name: "下载 PNG" })
          .getAttribute("download"),
      ),
    );
    await page.getByLabel("节点", { exact: true }).fill("boundary-node");
    await page
      .locator("td")
      .filter({ hasText: "boundary-node" })
      .first()
      .waitFor();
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
    await page.getByRole("button", { name: "解析并预览" }).click();
    await page.getByRole("button", { name: "检查额度与测试范围" }).click();
    await page.getByText("将检测条件保存为规则").click();
    await page.getByLabel("规则名称").fill("更新后的连通性规则");
    const updated = page.waitForResponse(
      (r) => r.url().includes("/v1/rules/") && r.request().method() === "PUT",
    );
    await page.getByRole("button", { name: "更新此规则" }).click();
    const updatedResponse = await updated;
    assert(updatedResponse.ok(), await updatedResponse.text());
    await openNav(page, "常用规则");
    await page.getByText("更新后的连通性规则", { exact: true }).waitFor();
    assert.equal(await page.getByRole("link", { name: "使用规则" }).count(), 1);
    await openNav(page, "资源用量");
    await page.getByRole("heading", { name: "当期额度" }).waitFor();
    await openNav(page, "账号设置");
    await page.getByRole("heading", { name: "登录身份" }).waitFor();
    await openNav(page, "管理");
    // Administration opens on its first tab; group allocation is under accounts.
    await page.getByRole("tab", { name: /账号与群组/ }).click();
    await page.getByRole("heading", { name: "群资源分配" }).waitFor();
    await page.getByRole("link", { name: "工作台", exact: true }).click();
    await page.getByRole("heading", { name: "检测工作台" }).waitFor();
    await save("mobile-home");
    await page.goto(taskURL);
    await page.getByRole("heading", { name: "节点观测" }).waitFor();
    await page.setViewportSize({ width: 1360, height: 850 });
    await verifyAgentOnboarding(page);
    await verifyQuotaEditing(page);
    await page.setViewportSize({ width: 390, height: 844 });
    await openNav(page, "账号设置");
    await page.getByRole("button", { name: "退出当前会话" }).click();
    await page.getByRole("heading", { name: "登录汐音" }).waitFor();
    assert.deepEqual(errors, []);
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
    await mini.goto(process.argv[2] + "/mini-app");
    await mini.getByRole("heading", { name: "检测工作台" }).waitFor();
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
    await mini.getByRole("link", { name: "＋ 新建测试" }).click();
    await mini
      .getByLabel("订阅或节点配置")
      .fill(
        "proxies:\n  - {name: group-node, type: socks5, server: 127.0.0.1, port: 1}",
      );
    await mini.getByRole("button", { name: "解析并预览" }).click();
    await mini.getByRole("button", { name: "轻量连通性检查" }).click();
    const draftResponse = mini.waitForResponse((r) =>
      r.url().endsWith("/v1/preview"),
    );
    await mini.getByRole("button", { name: "检查额度与测试范围" }).click();
    await mini.getByText("使用群「受控测试群」额度").waitFor();
    const preview = await (await draftResponse).json();
    const groupID = "-100321";
    start = "launch_cross_device";
    await mini.route("**/v1/telegram/launch/cross_device", (r) =>
      r.fulfill({ json: { group_id: groupID, draft_id: preview.draft_id } }),
    );
    await mini.goto(process.argv[2] + "/mini-app");
    await mini.getByRole("heading", { name: "提交前确认" }).waitFor();
    assert.equal(await mini.getByLabel("资源空间").inputValue(), groupID);
    await mini.getByRole("button", { name: "确认并开始测试" }).click();
    await mini.getByRole("heading", { name: "检测报告" }).waitFor();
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
    assert.equal(await mini.getByText("后端总量已用 / 上限").count(), 0);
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
      "PASS independent Chrome desktop/mobile: login, task preview and confirm, rule, completed report, usage, account, management, history, reverse backend onboarding, quota editing and backend quota refusal, logout; signed Mini App fixture, cross-account denial, group billing, zero-value and ambiguous-node report comparisons",
    );
  } finally {
    await browser.close();
  }
})().catch((e) => {
  console.error(e);
  process.exitCode = 1;
});
