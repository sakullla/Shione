const { chromium } = require(process.argv[3]);
const path = require("node:path");

(async () => {
  const base = process.argv[2];
  const outDir = process.argv[4];
  const browser = await chromium.launch();
  try {
    const context = await browser.newContext({
      viewport: { width: 1366, height: 900 },
      locale: "zh-CN",
    });
    const page = await context.newPage();
    await page.goto(base);
    await page.screenshot({ path: path.join(outDir, "login.png"), fullPage: true });

    await page.getByLabel("账号").fill("test-admin");
    await page.getByLabel("密码").fill("workspace-fixture");
    await page.getByRole("button", { name: "登录" }).click();
    await page.getByRole("heading", { name: "代理节点来源" }).waitFor();
    await page.screenshot({ path: path.join(outDir, "workbench.png"), fullPage: true });

    await page.goto(base + "/#history");
    await page.getByRole("heading", { name: "记录", exact: true }).waitFor();
    await page.screenshot({ path: path.join(outDir, "history.png"), fullPage: true });

    await page.goto(base + "/#admin/overview");
    await page.getByRole("heading", { name: "开箱检查清单" }).waitFor();
    await page.screenshot({ path: path.join(outDir, "admin-overview.png"), fullPage: true });

    await page.goto(base + "/#admin/backends");
    await page.getByRole("heading", { name: "测速后端列表" }).waitFor();
    await page.screenshot({ path: path.join(outDir, "admin-backends.png"), fullPage: true });

    console.log("screens.cjs captured screenshots into", outDir);
  } finally {
    await browser.close();
  }
})();
