const { chromium } = require(process.argv[3]);
const assert = require("node:assert/strict");
const path = require("node:path");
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
    await page.getByRole("heading", { name: "登录听潮" }).waitFor();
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
    await page
      .getByLabel("订阅或节点配置")
      .fill(
        "proxies:\n  - {name: boundary-node, type: socks5, server: 127.0.0.1, port: 1}",
      );
    await page.getByRole("button", { name: "解析并预览" }).click();
    await page.getByRole("heading", { name: "调整检测条件" }).waitFor();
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
    const taskURL = page.url();
    assert.match(taskURL, /#task\/task_/);
    await page.getByRole("link", { name: "下载 JSON" }).waitFor();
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
    await save("mobile-report");
    await page.getByRole("link", { name: "常用规则" }).click();
    await page.getByText("浏览器首测", { exact: true }).waitFor();
    await page.getByRole("link", { name: "资源用量" }).click();
    await page.getByRole("heading", { name: "当期额度" }).waitFor();
    await page.getByRole("link", { name: "账号设置" }).click();
    await page.getByRole("heading", { name: "登录身份" }).waitFor();
    await page.getByRole("link", { name: "管理", exact: true }).click();
    await page.getByRole("heading", { name: "群资源分配" }).waitFor();
    await page.getByRole("link", { name: "工作台", exact: true }).click();
    await page.getByRole("heading", { name: "检测工作台" }).waitFor();
    await save("mobile-home");
    await page.goto(taskURL);
    await page.getByRole("heading", { name: "节点观测" }).waitFor();
    await page.getByRole("link", { name: "账号设置" }).click();
    await page.getByRole("button", { name: "退出当前会话" }).click();
    await page.getByRole("heading", { name: "登录听潮" }).waitFor();
    assert.deepEqual(errors, []);
    // A native-like Telegram bridge supplies a server-signed fixture. All
    // account and task calls continue to hit the real Go controller.
    const second = await browser.newContext({
      viewport: { width: 390, height: 844 },
    });
    const mini = await second.newPage();
    await mini.route("https://telegram.org/js/telegram-web-app.js", (route) =>
      route.fulfill({
        contentType: "text/javascript",
        body:
          "window.Telegram={WebApp:{initData:" +
          JSON.stringify(process.env.TIDEECHO_FIXTURE_INIT) +
          ",ready(){},expand(){},isVersionAtLeast(){return false;}}};",
      }),
    );
    await mini.goto(process.argv[2] + "/mini-app");
    await mini.getByRole("heading", { name: "检测工作台" }).waitFor();
    await mini.goto(process.argv[2] + "/mini-app" + new URL(taskURL).hash);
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
    await mini.getByRole("button", { name: "检查额度与测试范围" }).click();
    await mini.getByText("使用群「受控测试群」额度").waitFor();
    await mini.getByRole("button", { name: "确认并开始测试" }).click();
    await mini.getByRole("heading", { name: "检测报告" }).waitFor();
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
