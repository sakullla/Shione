// Captures workspace screenshots for the UI review (see screens_test.go).
const { chromium } = require(process.argv[3]);
const path = require("node:path");
const fs = require("node:fs");
const base = process.argv[2],
  out = process.argv[4],
  sub = process.env.TIDEECHO_FIXTURE_SUB;

// Full-page shots grow the viewport to the document height so fixed chrome
// (sidebar, bottom navigation) renders where a user would see it.
async function shot(page, name, full = true) {
  await page.waitForTimeout(350);
  const size = page.viewportSize();
  if (full) {
    await page.evaluate(() => window.scrollTo(0, 0));
    const height = await page.evaluate(() => document.documentElement.scrollHeight);
    if (height > size.height) {
      await page.setViewportSize({ width: size.width, height });
      await page.waitForTimeout(250);
    }
  }
  await page.screenshot({ path: path.join(out, name + ".png") });
  if (full) await page.setViewportSize(size);
  console.log("shot", name);
}
async function login(page) {
  await page.goto(base);
  await page.getByRole("heading", { name: "登录汐音" }).waitFor();
  await page.getByLabel("账号", { exact: true }).fill("test-admin");
  await page.getByLabel("密码", { exact: true }).fill("workspace-fixture");
  await page.locator("#login-form").evaluate((f) => f.requestSubmit());
  await page.getByRole("heading", { name: "检测工作台" }).waitFor();
}
async function settled(page) {
  await page.waitForFunction(
    () => document.querySelector("#content")?.getAttribute("aria-busy") === "false",
  );
}
async function savePNG(page, name) {
  const src = await page.locator(".result-image").first().getAttribute("src");
  const res = await page.request.get(new URL(src, base).href);
  fs.writeFileSync(path.join(out, name + ".png"), await res.body());
  console.log("png", name);
}
async function visit(page, hash, heading) {
  await page.goto(base + "/#" + hash);
  await page.getByRole("heading", { name: heading }).first().waitFor();
}
async function preview(page, url) {
  await visit(page, "new", "导入测试节点");
  await page.getByLabel("订阅或节点配置").fill(url);
  await page.getByLabel("HTTP(S) 地址用途").selectOption("subscription_url");
  await page.getByRole("button", { name: "解析并预览" }).click();
  await page.getByRole("heading", { name: "调整检测条件" }).waitFor();
}
async function runTask(page, speed) {
  await page.getByRole("button", { name: "轻量连通性检查" }).click();
  if (speed) {
    await page.getByLabel("下载速度").check();
    await page.getByLabel("上传速度").check();
    await page.getByText("测速参数与单节点流量上限").click();
    await page.getByLabel("下载时长（秒）").fill("3");
    await page.getByLabel("上传时长（秒）").fill("3");
  }
  await page.getByRole("button", { name: "检查额度与测试范围" }).click();
  await page.getByRole("heading", { name: "提交前确认" }).waitFor();
}

(async () => {
  const browser = await chromium.launch({
    headless: true,
    executablePath: process.env.TIDEECHO_CHROME || undefined,
  });
  try {
    const desk = await browser.newContext({
      viewport: { width: 1440, height: 900 },
      locale: "zh-CN",
      deviceScaleFactor: 1,
    });
    const page = await desk.newPage();
    page.setDefaultTimeout(20000);
    const errors = [];
    page.on("pageerror", (e) => errors.push(e.message));
    await page.goto(base);
    await page.getByRole("heading", { name: "登录汐音" }).waitFor();
    await page.waitForTimeout(400);
    await shot(page, "01-login", false);
    await page.getByLabel("账号", { exact: true }).fill("test-admin");
    await page.getByLabel("密码", { exact: true }).fill("wrong-password");
    await page.locator("#login-form").evaluate((f) => f.requestSubmit());
    await page.getByText("账号或密码不正确").waitFor();
    await shot(page, "01b-login-error", false);
    await login(page);
    await shot(page, "02-home-empty");
    await visit(page, "new", "导入测试节点");
    await shot(page, "03-new-import");
    await preview(page, sub + "?set=single");
    await shot(page, "04-new-options");
    await runTask(page, true);
    await shot(page, "05-new-confirm");
    await page.getByRole("button", { name: "确认并开始测试" }).click();
    await page.getByRole("heading", { name: /任务进度|检测报告/ }).waitFor();
    await shot(page, "06-task-progress", false);
    await page.getByRole("heading", { name: "检测报告" }).waitFor({ timeout: 90000 });
    await page.evaluate(() => document.querySelector(".result-image")?.decode().catch(() => {}));
    await shot(page, "07-report-single");
    await savePNG(page, "png-single-node");
    const single = page.url();
    await preview(page, sub + "?set=multi");
    await runTask(page, false);
    await page.getByRole("button", { name: "确认并开始测试" }).click();
    await page.getByRole("heading", { name: "检测报告" }).waitFor({ timeout: 90000 });
    await page.evaluate(() => document.querySelector(".result-image")?.decode().catch(() => {}));
    await shot(page, "08-report-multi");
    await savePNG(page, "png-multi-node");
    const multi = page.url();
    await visit(page, "home", "检测工作台");
    await shot(page, "09-home");
    await visit(page, "history", "任务历史");
    await shot(page, "10-history");
    await visit(page, "rules", "常用规则");
    await shot(page, "11-rules-empty");
    await visit(page, "usage", "资源用量");
    await shot(page, "12-usage");
    await visit(page, "account", "账号设置");
    await shot(page, "13-account");
    await visit(page, "admin", "实例管理");
    await shot(page, "14-admin");
    await page.goto(base + "/?report=999999");
    await page.getByRole("button", { name: "重试" }).waitFor();
    await shot(page, "15-error");
    await page.goto(single);
    await page.getByRole("heading", { name: "检测报告" }).waitFor();

    // Dark theme and English, same session data.
    for (const [prefix, opts, init] of [
      ["dark-", { locale: "zh-CN", colorScheme: "dark" }, null],
      ["en-", { locale: "en-US" }, null],
    ]) {
      const ctx = await browser.newContext({
        viewport: { width: 1440, height: 900 },
        ...opts,
      });
      const p = await ctx.newPage();
      p.setDefaultTimeout(20000);
      p.on("pageerror", (e) => errors.push(e.message));
      await p.goto(base);
      await p.locator("#login-form").waitFor();
      await p.waitForTimeout(400);
      await shot(p, prefix + "01-login", false);
      await p.locator('#login-form [name="username"]').fill("test-admin");
      await p.locator('#login-form [name="password"]').fill("workspace-fixture");
      await p.locator("#login-form").evaluate((f) => f.requestSubmit());
      await p.locator("#content .page-head h1").waitFor();
      await settled(p);
      await shot(p, prefix + "02-home");
      for (const [hash, name] of [
        ["new", "03-new-import"],
        ["history", "10-history"],
        ["usage", "12-usage"],
        ["admin", "14-admin"],
      ]) {
        await p.goto(base + "/#" + hash);
        await settled(p);
        await shot(p, prefix + name);
      }
      for (const [url, name] of [
        [multi, "08-report-multi"],
        [single, "07-report-single"],
      ]) {
        await p.goto(url);
        await settled(p);
        await p.evaluate(() => document.querySelector(".result-image")?.decode().catch(() => {}));
        await shot(p, prefix + name);
      }
      await ctx.close();
    }

    const phone = await browser.newContext({
      viewport: { width: 390, height: 844 },
      locale: "zh-CN",
      deviceScaleFactor: 2,
      isMobile: true,
      hasTouch: true,
    });
    const m = await phone.newPage();
    m.setDefaultTimeout(20000);
    m.on("pageerror", (e) => errors.push(e.message));
    await m.goto(base);
    await m.getByRole("heading", { name: "登录汐音" }).waitFor();
    await m.waitForTimeout(400);
    await shot(m, "m01-login", false);
    await login(m);
    await shot(m, "m02-home");
    await visit(m, "new", "导入测试节点");
    await shot(m, "m03-new-import");
    await preview(m, sub + "?set=multi");
    await shot(m, "m04-new-options", false);
    await m.goto(multi);
    await m.getByRole("heading", { name: "检测报告" }).waitFor();
    await m.evaluate(() => document.querySelector(".result-image")?.decode().catch(() => {}));
    await shot(m, "m05-report");
    await m.goto(single);
    await m.getByRole("heading", { name: "检测报告" }).waitFor();
    await shot(m, "m06-report-single");
    await visit(m, "history", "任务历史");
    await shot(m, "m07-history");
    await visit(m, "usage", "资源用量");
    await m.getByRole("button", { name: "更多" }).click();
    await shot(m, "m08-more-menu", false);
    await m.evaluate(() => localStorage.setItem("tide-theme", "dark"));
    await m.goto(base + "/#home");
    await settled(m);
    await shot(m, "m09-home-dark");
    await m.goto(multi);
    await settled(m);
    await shot(m, "m10-report-dark");
    if (errors.length) throw Error("page errors: " + errors.join("; "));
  } finally {
    await browser.close();
  }
})().catch((e) => {
  console.error(e);
  process.exitCode = 1;
});
