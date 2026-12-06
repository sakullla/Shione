const { chromium } = require(process.argv[3]);
const assert = require("node:assert/strict");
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
  const data = Array.from(fields, ([k, v]) => `${k}=${v}`).join("\n");
  fields.set("hash", createHmac("sha256", key).update(data).digest("hex"));
  return fields.toString();
}

(async () => {
  const base = process.argv[2];
  const subURL = process.env.TIDEECHO_FIXTURE_SUB;
  const browser = await chromium.launch();
  try {
    const context = await browser.newContext({
      viewport: { width: 1280, height: 840 },
      locale: "zh-CN",
    });
    const page = await context.newPage();

    // 1. Login flow
    await page.goto(base);
    await page.getByLabel("账号").fill("test-admin");
    await page.getByLabel("密码").fill("workspace-fixture");
    await page.getByRole("button", { name: "登录" }).click();
    await page.getByRole("heading", { name: "节点来源" }).waitFor();

    // 2. Primary nav has streamlined 4 destinations for admin
    for (const label of ["测速", "记录", "账号", "管理"]) {
      await page.getByRole("link", { name: label, exact: true }).first().waitFor();
    }

    // 3. HTTP proxy purpose selection does not fetch proxy URL as subscription
    const proxy = new URL(subURL);
    proxy.protocol = "http";
    proxy.username = "fixture";
    proxy.password = "fixture";
    proxy.search = "?flow=proxy";
    proxy.hash = "office-node";
    await page.getByLabel("订阅或节点配置").fill(proxy.href);
    const httpKindTrigger = page.getByRole("combobox", { name: "HTTP(S) 地址用途" });
    await httpKindTrigger.click();
    await page.getByRole("option", { name: "作为单个 HTTP(S) 代理节点" }).click();
    const previewResp = page.waitForResponse(
      (r) => r.request().method() === "POST" && r.url().endsWith("/v1/preview"),
    );
    await page.getByRole("button", { name: "预览节点" }).click();
    const preview = await (await previewResp).json();
    assert.equal(preview.valid, 1);
    assert.equal(preview.nodes[0].name, "office-node");

    // 4. Ordinary direct subscription launch
    await page.getByLabel("订阅或节点配置").fill(subURL + "?flow=ordinary");
    await httpKindTrigger.click();
    await page.getByRole("option", { name: "自动识别（订阅链接）" }).click();
    const clearPrev = page.getByRole("button", { name: "清除预览" });
    if (await clearPrev.isVisible()) await clearPrev.click();
    const taskResp = page.waitForResponse(
      (r) => r.request().method() === "POST" && r.url().endsWith("/v1/tasks"),
    );
    await page.getByRole("button", { name: "开始测试" }).click();
    assert.equal((await taskResp).status(), 201);

    // 5. Save & run rule workflow
    await page.goto(base + "/#home");
    await page.getByRole("button", { name: "保存为常用方案" }).click();
    const saveDialog = page.getByRole("dialog", { name: "保存为常用方案" });
    await saveDialog.waitFor();
    await saveDialog.getByLabel("方案名称").fill("Browser QA Rule");
    const ruleResp = page.waitForResponse(
      (r) => r.request().method() === "POST" && r.url().endsWith("/v1/rules"),
    );
    await saveDialog.getByRole("button", { name: "保存方案" }).click();
    const savedRule = await (await ruleResp).json();
    await page.goto(base + "/#rule/" + savedRule.id);
    await page.getByLabel("订阅或节点配置").fill(subURL + "?flow=rule");
    const ruleTaskResp = page.waitForResponse(
      (r) => r.request().method() === "POST" && r.url().endsWith("/v1/tasks"),
    );
    await page.getByRole("button", { name: "开始测试" }).click();
    assert.equal((await ruleTaskResp).status(), 201);

    // 6. Admin 5-module console: Overview, Backends (Agent Compose + Koipy), Testing, Integrations, Members
    await page.goto(base + "/#admin/backends");
    await page.getByRole("button", { name: "添加执行节点" }).click();
    const addDialog = page.getByRole("dialog", { name: "添加执行节点" });
    await addDialog.waitFor();
    await addDialog.getByLabel("节点名称").fill("Browser Compose Agent");
    const enrResp = page.waitForResponse(
      (r) => r.request().method() === "POST" && r.url().endsWith("/v1/admin/agent-enrollments"),
    );
    await addDialog.getByRole("button", { name: "生成接入命令" }).click();
    const issued = await (await enrResp).json();
    assert.ok(issued.commands.compose.includes("SHIONE_AGENT_CODE"));

    // 7. Mini App HMAC auth boot check
    const miniContext = await browser.newContext({ locale: "zh-CN" });
    await miniContext.route("https://telegram.org/**", (route) =>
      route.fulfill({
        status: 200,
        contentType: "application/javascript",
        body: "",
      }),
    );
    const miniPage = await miniContext.newPage();
    await miniPage.addInitScript((initData) => {
      window.Telegram = {
        WebApp: {
          initData,
          colorScheme: "dark",
          themeParams: { bg_color: "#111827", text_color: "#f1f5f9", button_color: "#4f46e5" },
          ready() {},
          expand() {},
          disableVerticalSwipes() {},
          isVersionAtLeast() { return true; },
          setHeaderColor() {},
          setBackgroundColor() {},
          setBottomBarColor() {},
          onEvent() {},
          BackButton: { show() {}, hide() {}, onClick() {}, offClick() {} },
        },
      };
    }, signedLaunch(""));
    await miniPage.goto(base + "/mini-app?group_id=-100321");
    await miniPage.getByRole("heading", { name: "节点来源" }).waitFor();
    await miniContext.close();

    console.log("browser.cjs checks passed");
  } finally {
    await browser.close();
  }
})();
