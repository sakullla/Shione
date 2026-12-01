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
    await page.getByRole("heading", { name: "群资源分配" }).waitFor();
    await page.getByRole("link", { name: "工作台", exact: true }).click();
    await page.getByRole("heading", { name: "检测工作台" }).waitFor();
    await save("mobile-home");
    await page.goto(taskURL);
    await page.getByRole("heading", { name: "节点观测" }).waitFor();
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
      "PASS independent Chrome desktop/mobile: login, task preview and confirm, rule, completed report, usage, account, management, history, logout; signed Mini App fixture, cross-account denial, group billing, zero-value and ambiguous-node report comparisons",
    );
  } finally {
    await browser.close();
  }
})().catch((e) => {
  console.error(e);
  process.exitCode = 1;
});
