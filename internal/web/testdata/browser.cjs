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
    await page.getByRole("heading", { name: "代理节点来源" }).waitFor();

    // 2. Primary nav has streamlined 4 destinations for admin
    for (const label of ["测速", "记录", "账号", "管理"]) {
      await page.getByRole("link", { name: label, exact: true }).first().waitFor();
    }

    // 2b. Multi-backend explicit selection prompt: when >=2 online backends and
    // unpinned, no backend is silently pre-selected until user picks one.
    await page.getByTestId("backend-selection-prompt").waitFor();
    await page.locator('[data-backend-id="local-fixture"]').click();
    assert.equal(
      await page.locator('[data-backend-id="local-fixture"]').getAttribute("aria-pressed"),
      "true",
    );

    // 3. HTTP proxy purpose selection does not fetch proxy URL as subscription
    const proxy = new URL(subURL);
    proxy.protocol = "http";
    proxy.username = "fixture";
    proxy.password = "fixture";
    proxy.search = "?flow=proxy";
    proxy.hash = "office-node";
    await page.getByLabel("订阅或代理节点配置").fill(proxy.href);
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
    await page.getByLabel("订阅或代理节点配置").fill(subURL + "?flow=ordinary");
    await httpKindTrigger.click();
    await page.getByRole("option", { name: "自动识别（订阅链接）" }).click();
    const clearPrev = page.getByRole("button", { name: "清除预览" });
    if (await clearPrev.isVisible()) await clearPrev.click();
    const taskResp = page.waitForResponse(
      (r) => r.request().method() === "POST" && r.url().endsWith("/v1/tasks"),
    );
    await page.getByRole("button", { name: "开始测试" }).click();
    assert.equal((await taskResp).status(), 201);

    // 5. Save & run preset workflow
    await page.goto(base + "/#home");
    await page.locator('[data-backend-id="local-fixture"]').click();
    await page.getByRole("button", { name: "保存为常用预设" }).click();
    const saveDialog = page.getByRole("dialog", { name: "保存为常用预设" });
    await saveDialog.waitFor();
    await saveDialog.getByLabel("预设名称").fill("Browser QA Rule");
    const ruleResp = page.waitForResponse(
      (r) => r.request().method() === "POST" && r.url().endsWith("/v1/rules"),
    );
    await saveDialog.getByRole("button", { name: "保存预设" }).click();
    const savedRule = await (await ruleResp).json();
    await page.goto(base + "/#rule/" + savedRule.id);
    await page.getByLabel("订阅或代理节点配置").fill(subURL + "?flow=rule");
    const ruleTaskResp = page.waitForResponse(
      (r) => r.request().method() === "POST" && r.url().endsWith("/v1/tasks"),
    );
    await page.getByRole("button", { name: "开始测试" }).click();
    assert.equal((await ruleTaskResp).status(), 201);

    // 5b. Test items stay selectable once a backend is selected. Status
    // strings in backend_items used to disable every unchecked item.
    await page.goto(base + "/#home");
    await page.getByRole("heading", { name: "代理节点来源" }).waitFor();
    await page.locator('[data-backend-id="local-fixture"]').click();
    await page.getByRole("button", { name: "自选检测项" }).click();
    await page.locator("[data-item-id]").first().waitFor();
    const pickable = page.locator(
      '[data-item-id][aria-pressed="false"]:not([data-unavailable])',
    );
    assert.ok((await pickable.count()) > 0, "no selectable unchecked test item");
    const pickId = await pickable.first().getAttribute("data-item-id");
    const pickBtn = page.locator(`[data-item-id="${pickId}"]`);
    assert.equal(await pickBtn.isDisabled(), false);
    await pickBtn.click();
    assert.equal(await pickBtn.getAttribute("aria-pressed"), "true");
    await pickBtn.click();
    assert.equal(await pickBtn.getAttribute("aria-pressed"), "false");
    // An unavailable item explains itself on tap instead of being inert.
    const blocked = page.locator(
      '[data-item-id][aria-pressed="false"][data-unavailable="true"]',
    );
    if ((await blocked.count()) > 0) {
      const first = blocked.first();
      assert.equal(await first.getAttribute("aria-disabled"), "true");
      const reason = await first.getAttribute("title");
      assert.ok(reason, "unavailable item has no reason");
      // aria-disabled keeps the button clickable for users; Playwright
      // treats it as disabled, so force the tap.
      await first.click({ force: true });
      assert.equal(await first.getAttribute("aria-pressed"), "false");
      await page.locator('[aria-live="polite"]').getByText(reason).first().waitFor();
    }

    // 6. Admin 5-module console: Overview (dual-mode return), Backends (Agent Compose + Koipy), Testing, Integrations, Members
    await page.goto(base + "/#admin/overview");
    await page.getByRole("heading", { name: "开箱检查清单" }).waitFor();
    await page.getByRole("link", { name: "返回测速" }).click();
    await page.getByRole("heading", { name: "代理节点来源" }).waitFor();

    await page.goto(base + "/#admin/backends");
    await page.getByRole("button", { name: "添加测速后端" }).click();
    const addDialog = page.getByRole("dialog", { name: "添加测速后端" });
    await addDialog.waitFor();
    await addDialog.getByLabel("节点名称").fill("Browser Compose Agent");
    const enrResp = page.waitForResponse(
      (r) => r.request().method() === "POST" && r.url().endsWith("/v1/admin/agent-enrollments"),
    );
    await addDialog.getByRole("button", { name: "生成接入命令" }).click();
    const issued = await (await enrResp).json();
    assert.ok(issued.commands.compose.includes("SHIONE_AGENT_CODE"));

    // 6b. ErrorBoundary: a render error shows a short notice (no stack)
    // instead of a blank page; retry re-renders the page, home leaves it.
    {
      const crash = page.getByRole("alert").filter({ hasText: "页面出错了" });
      const breakOnce = (path, mutate) =>
        page.route(
          (u) => u.pathname === path,
          async (route) => {
            if (route.request().method() !== "GET") return route.fallback();
            const res = await route.fetch();
            const body = await res.json();
            mutate(body);
            await route.fulfill({ response: res, json: body });
          },
          { times: 1 },
        );
      await page.goto(base + "/#home");
      await page.getByRole("heading", { name: "代理节点来源" }).waitFor();
      // A non-iterable item list breaks the workbench render.
      await page.goto(base + "/#history");
      await breakOnce("/v1/catalog", (b) => { b.items = { broken: true }; });
      await page.goto(base + "/#home");
      await crash.waitFor();
      assert.doesNotMatch(await crash.innerText(), /TypeError|at \w+ \(/);
      await crash.getByRole("button", { name: "重试" }).click();
      await page.getByRole("heading", { name: "代理节点来源" }).waitFor();
      assert.equal(await crash.count(), 0);
      // The history page breaks the same way; home returns to the workbench.
      await breakOnce("/v1/tasks", (b) => { b.tasks = { broken: true }; });
      await page.goto(base + "/#history");
      await crash.waitFor();
      await crash.getByRole("button", { name: "返回首页" }).click();
      await page.getByRole("heading", { name: "代理节点来源" }).waitFor();
      assert.equal(new URL(page.url()).hash, "#home");
      assert.equal(await crash.count(), 0);
    }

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
    await miniPage.getByRole("heading", { name: "代理节点来源" }).waitFor();
    await miniContext.close();

    // 7b. group_<id> start parameter opens that group space; a member who
    // may not manage it lands on its workbench.
    const openMini = async (start) => {
      const ctx = await browser.newContext({ locale: "zh-CN" });
      await ctx.route("https://telegram.org/**", (route) =>
        route.fulfill({ status: 200, contentType: "application/javascript", body: "" }),
      );
      const p = await ctx.newPage();
      await p.addInitScript((initData) => {
        window.Telegram = {
          WebApp: {
            initData,
            colorScheme: "light",
            themeParams: {},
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
      }, signedLaunch(start));
      await p.goto(base + "/mini-app");
      return { ctx, p };
    };
    {
      const { ctx, p } = await openMini("group_-100321");
      await p.getByRole("heading", { name: "代理节点来源" }).waitFor();
      const landed = new URL(p.url());
      assert.equal(landed.searchParams.get("group_id"), "-100321");
      assert.equal(landed.hash, "#home");
      await ctx.close();
    }

    // 7c. A group granted a backend its policy does not enable: the group
    // admin enters through group_<id>, the workbench shows the reason (no
    // blank page) and the admin enables the backend in group management.
    {
      const { ctx, p } = await openMini("group_-100322");
      const pageErrors = [];
      p.on("pageerror", (e) => pageErrors.push(String(e)));
      await p.getByRole("heading", { name: "群空间管理" }).waitFor();
      assert.equal(new URL(p.url()).searchParams.get("group_id"), "-100322");
      await p.evaluate(() => { window.location.hash = "#home"; });
      const noBackend = p.getByTestId("no-backend-state");
      await noBackend.getByText("本群未启用测速后端").waitFor();
      assert.deepEqual(pageErrors, []);
      await noBackend.getByRole("button", { name: "前往群空间管理" }).click();
      await p.getByRole("heading", { name: "群空间管理" }).waitFor();
      const groupBackend = p.getByRole("group", { name: "群内可用测速后端" }).getByRole("checkbox");
      assert.equal(await groupBackend.count(), 1);
      assert.equal(await groupBackend.getAttribute("aria-checked"), "false");
      // 321 is only a group administrator (no personal grant) and still
      // sees the allocated backend's real name from allocated_backends.
      assert.equal((await groupBackend.innerText()).trim(), "受控执行点");
      await groupBackend.click();
      const policyResp = p.waitForResponse(
        (r) => r.request().method() === "PUT" && r.url().endsWith("/v1/groups/-100322/policy"),
      );
      await p.getByRole("button", { name: "保存群策略" }).click();
      const saved = await (await policyResp).json();
      assert.deepEqual(saved.policy.backends, ["local-fixture"]);
      await p.evaluate(() => { window.location.hash = "#home"; });
      await p.getByRole("heading", { name: "代理节点来源" }).waitFor();
      assert.deepEqual(pageErrors, []);
      await ctx.close();
    }

    // 7d. Unallocated and offline group spaces: the workbench gives the
    // reason and only the personal space entry, even to a group admin
    // (enabling is not the fix).
    for (const [gid, title] of [
      ["-100323", "本群尚未分配测速后端"],
      ["-100324", "本群测速后端离线或不可用"],
    ]) {
      const { ctx, p } = await openMini("group_" + gid);
      const pageErrors = [];
      p.on("pageerror", (e) => pageErrors.push(String(e)));
      await p.getByRole("heading", { name: "群空间管理" }).waitFor();
      await p.evaluate(() => { window.location.hash = "#home"; });
      const noBackend = p.getByTestId("no-backend-state");
      await noBackend.getByText(title).waitFor();
      assert.equal(await noBackend.getByRole("button", { name: "前往群空间管理" }).count(), 0);
      await noBackend.getByRole("button", { name: "切换到个人空间" }).click();
      await p.waitForFunction(() => !new URL(window.location.href).searchParams.has("group_id"));
      assert.deepEqual(pageErrors, []);
      await ctx.close();
    }

    console.log("browser.cjs checks passed");
  } finally {
    await browser.close();
  }
})();
