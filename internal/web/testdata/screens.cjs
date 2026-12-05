// Captures workspace screenshots for the UI review (see screens_test.go).
const { chromium } = require(process.argv[3]);
const path = require("node:path");
const fs = require("node:fs");
const base = process.argv[2],
  out = process.argv[4],
  sub = process.env.TIDEECHO_FIXTURE_SUB;

// Layout problems found on any captured page; reported together at the end.
const layoutIssues = [];
// checkText flags buttons, badges, chips, proto-tags and tabs whose text
// overflows the control or wraps onto a second line (R1/R12: nothing clipped,
// also in English). Multi-line card buttons still check horizontal overflow.
async function checkText(page, name) {
  const found = await page.evaluate(() => {
    const out = [];
    const sel =
      "button, a.primary, a.secondary, a.ghost, a.chip-link, .badge, .chip, .proto-tag, .filter-pill, [role=tab], .page-back, .retention-pill";
    const cardBtnSel =
      ".scene-card, .overview-kpi, .overview-quick-card, .integration-card, .retention-tile";
    for (const n of document.querySelectorAll(sel)) {
      if (!n.getClientRects().length || n.closest("[hidden], .sk-card, .modal-backdrop")) continue;
      const box = n.getBoundingClientRect();
      if (box.width < 2 || box.height < 2) continue;
      const label = (n.innerText || n.getAttribute("aria-label") || "").trim().replace(/\s+/g, " ");
      if (!label) continue;
      // Text boxes of the control's own text: overflow is text reaching past
      // the control (touch hit-area pseudo elements do not count), wrapping
      // is text boxes on different lines.
      const tops = [];
      let spill = false;
      const walk = document.createTreeWalker(n, NodeFilter.SHOW_TEXT);
      while (walk.nextNode()) {
        const text = walk.currentNode;
        if (!text.textContent.trim()) continue;
        const range = document.createRange();
        range.selectNodeContents(text);
        for (const r of range.getClientRects()) {
          if (!(r.width > 0)) continue;
          tops.push(r.top + r.height / 2);
          if (r.right > box.right + 1 || r.left < box.left - 1) spill = true;
        }
      }
      if (spill) out.push("overflow: " + label);
      if (n.matches(cardBtnSel)) continue;
      const lineH = parseFloat(getComputedStyle(n).fontSize) * 0.9;
      if (tops.length && Math.max(...tops) - Math.min(...tops) > lineH) out.push("wrapped: " + label);
    }
    return out;
  });
  for (const issue of found) layoutIssues.push(name + " · " + issue);
}
// checkEndClear (mobile): scrolled to the bottom, the page's last block ends
// above the bottom navigation (R10).
async function checkEndClear(page, name) {
  const gap = await page.evaluate(async () => {
    window.scrollTo(0, document.documentElement.scrollHeight);
    await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
    const nav = document.querySelector(".sidebar");
    const last = [...document.querySelectorAll("#content > *")]
      .filter((n) => n.getClientRects().length)
      .pop();
    if (!nav || !last || getComputedStyle(nav).position !== "fixed") return null;
    return nav.getBoundingClientRect().top - last.getBoundingClientRect().bottom;
  });
  if (gap !== null && gap < 0) layoutIssues.push(name + " · last block hidden behind the bottom navigation by " + -gap + "px");
}
// checkHorizontalOverflow flags document-level horizontal overflow as well as
// launch/content containers extending past their parent or the viewport edge.
async function checkHorizontalOverflow(page, name) {
  const found = await page.evaluate(() => {
    const out = [];
    const doc = document.documentElement;
    const vw = doc.clientWidth;
    if (doc.scrollWidth > vw + 1) {
      out.push(`horizontal overflow: scrollWidth=${doc.scrollWidth} > clientWidth=${vw}`);
    }
    for (const bar of document.querySelectorAll(".launch-action-bar, .workbench-mobile-bar, .home-quick-actions")) {
      if (!bar.getClientRects().length || bar.closest("[hidden], .sk-card, .modal-backdrop")) continue;
      const barBox = bar.getBoundingClientRect();
      if (barBox.right > vw + 1) {
        out.push(`${bar.className} overflows viewport by ${Math.round(barBox.right - vw)}px`);
      }
      const chips = bar.querySelector(".launch-summary-chips");
      if (chips && chips.getClientRects().length) {
        const chipsBox = chips.getBoundingClientRect();
        if (chipsBox.right > barBox.right + 1) {
          out.push(`launch-summary-chips overflows action bar by ${Math.round(chipsBox.right - barBox.right)}px`);
        }
        if (chipsBox.right > vw + 1) {
          out.push(`launch-summary-chips overflows viewport by ${Math.round(chipsBox.right - vw)}px`);
        }
      }
    }
    return out;
  });
  for (const issue of found) layoutIssues.push(name + " · " + issue);
}

// Full-page shots grow the viewport to the document height so fixed chrome
// (sidebar, bottom navigation) renders where a user would see it.
async function shot(page, name, full = true) {
  await page.waitForTimeout(350);
  const size = page.viewportSize();
  await checkText(page, name);
  await checkHorizontalOverflow(page, name);
  if (full && size.width <= 720) await checkEndClear(page, name);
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
// openReportWhenDone follows a started test from its progress page to the
// report ("查看报告" appears when the task has ended).
async function openReportWhenDone(page, timeout = 90000) {
  const report = page.getByRole("heading", { name: "检测报告" });
  const view = page.locator(".page-head .progress-head-actions").getByRole("button", { name: "查看报告" });
  await report.or(view).first().waitFor({ timeout });
  if (!(await report.isVisible())) {
    await view.click();
    await report.waitFor({ timeout });
  }
}
// checkRowsFit flags list rows, integration cards and backend cards whose
// content reaches past their own box (long names, URLs, badges).
async function checkRowsFit(page, name) {
  const found = await page.evaluate(() => {
    const out = [];
    for (const n of document.querySelectorAll(".integration-card, .list-row, .backend-card, .quick-filter")) {
      if (!n.getClientRects().length || n.closest("[hidden], .modal-backdrop")) continue;
      const box = n.getBoundingClientRect();
      if (n.scrollWidth > n.clientWidth + 1) out.push("scrolls: " + n.className + " " + n.innerText.slice(0, 40));
      for (const c of n.querySelectorAll("*")) {
        if (!c.getClientRects().length || c.closest("pre, details:not([open]) > :not(summary)")) continue;
        const r = c.getBoundingClientRect();
        if (r.width > 0 && (r.right > box.right + 1 || r.left < box.left - 1)) {
          out.push("spills: " + n.className + " > " + (c.className || c.tagName) + " " + (c.innerText || "").slice(0, 40));
          break;
        }
      }
    }
    return out;
  });
  for (const issue of found) layoutIssues.push(name + " · " + issue);
}
async function visit(page, hash, heading) {
  await page.goto(base + "/#" + hash);
  await page.getByRole("heading", { name: heading }).first().waitFor();
}
async function preview(page, url) {
  await visit(page, "new", "新建测试");
  await page.getByLabel("订阅或节点配置").fill(url);
  await page.getByLabel("HTTP(S) 地址用途").selectOption("subscription_url");
  await page.locator(".workbench-summary-card").waitFor();
}
async function runTask(page, speed) {
  await page.locator(".scene-card").filter({ hasText: "极速连通" }).click();
  if (speed) {
    // Conditional bandwidth controls stay hidden until download/upload speed items are checked.
    await page.getByRole("tab", { name: /参数与排序/ }).click();
    assert.equal(await page.locator(".param-context-box").isVisible(), false);
    await page.getByRole("tab", { name: /检测项目/ }).click();
    await page.getByLabel("下载速度").check();
    await page.getByLabel("上传速度").check();
    await page.getByRole("tab", { name: /参数与排序/ }).click();
    await page.locator(".param-context-box").waitFor();
    await page.getByLabel("下载时长（秒）").fill("3");
    await page.getByLabel("上传时长（秒）").fill("3");
  }
  await page.getByRole("button", { name: "预览节点与额度" }).click();
  await page.locator(".preview-drawer").waitFor();
}

const assert = require("node:assert/strict");
// Quick filter chips on the multi-node report: counts match the rows shown.
async function checkQuickFilters(page, expected) {
  const pill = (name) => page.locator(".filter-pill").filter({ hasText: name });
  for (const [name, n] of Object.entries(expected)) {
    assert.equal(await pill(name).locator(".pill-count").innerText(), String(n), name);
    if (!n) {
      assert(await pill(name).isDisabled(), name + " should be disabled");
      continue;
    }
    await pill(name).click();
    await page.waitForFunction(
      (want) => document.querySelectorAll(".matrix-table tbody tr").length === want,
      n,
    );
  }
  await pill("全部节点").click();
}
// Mobile: scrolled to the far right, the node name column is still in view.
async function checkStickyNodeColumn(page) {
  const wrap = page.locator(".matrix-wrap");
  await wrap.waitFor();
  const placement = await wrap.evaluate(async (w) => {
    w.scrollLeft = w.scrollWidth;
    await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
    const box = w.getBoundingClientRect();
    const cell = w.querySelector("tbody .sticky-col").getBoundingClientRect();
    return {
      scrolls: w.scrollWidth > w.clientWidth,
      atEnd: Math.abs(w.scrollLeft + w.clientWidth - w.scrollWidth) <= 1,
      visible: cell.left >= box.left - 1 && cell.right <= box.right + 1 && cell.width > 40,
      fade: w.parentElement.classList.contains("more-left"),
    };
  });
  assert.equal(placement.atEnd, true);
  assert.equal(placement.visible, true, JSON.stringify(placement));
  if (placement.scrolls) assert.equal(placement.fade, true);
  await wrap.evaluate((w) => (w.scrollLeft = 0));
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
    // First use: the three-step guide replaces the counters and is the only
    // guide; the empty recent list is one line without a second button.
    await page.locator(".getting-started").getByRole("heading", { name: "开始使用" }).waitFor();
    assert.equal(await page.locator("#content .stats").count(), 0);
    await page.locator(".recent-empty").waitFor();
    assert.equal(await page.getByRole("link", { name: "开始首次检测" }).count(), 0);
    await shot(page, "02-home-empty");
    await visit(page, "new", "新建测试");
    await shot(page, "03-new-import");
    await preview(page, sub + "?set=single");
    await page.getByRole("tab", { name: /检测项目/ }).click();
    await shot(page, "04-new-options");
    await runTask(page, true);
    await shot(page, "05-new-confirm");
    await page.locator(".workbench-summary-card button[data-main]").click();
    // The speed test runs for several seconds: the progress page shows counts,
    // a ticking elapsed time and the backend runs, then the report by itself.
    await page.getByRole("heading", { name: "任务进度" }).waitFor();
    const progressStats = page.locator(".progress-stats");
    for (const label of ["检测项", "节点", "成功", "失败", "跳过", "已用时"])
      await progressStats.locator(".progress-stat > span", { hasText: new RegExp("^" + label + "$") }).waitFor();
    await page.locator(".backend-progress-card").filter({ hasText: "上海 · 本机执行点" }).waitFor();
    await page.waitForFunction(() =>
      /^\d+:\d\d$/.test(
        [...document.querySelectorAll(".progress-stat")]
          .find((n) => n.textContent.includes("已用时"))
          ?.querySelector("strong").textContent || "",
      ),
    );
    await shot(page, "06-task-progress", false);
    await openReportWhenDone(page);
    await page.evaluate(() => document.querySelector(".result-image")?.decode().catch(() => {}));
    await page.locator(".obs-single-header .proto-tag").waitFor();
    assert.equal(await page.getByLabel("节点", { exact: true }).count(), 0);
    await shot(page, "07-report-single");
    await savePNG(page, "png-single-node");
    const single = page.url();
    await preview(page, sub + "?set=multi");
    await runTask(page, false);
    await page.locator(".workbench-summary-card button[data-main]").click();
    await openReportWhenDone(page);
    await page.evaluate(() => document.querySelector(".result-image")?.decode().catch(() => {}));
    await shot(page, "08-report-multi");
    await savePNG(page, "png-multi-node");
    // 4 nodes, one dead: 3 all-OK, 1 with failures.
    await checkQuickFilters(page, { 全部节点: 4, 全部成功: 3, 含失败项: 1 });
    const multi = page.url();
    await visit(page, "home", "检测工作台");
    await page.locator("#content .stats .stat").first().waitFor();
    assert.equal(await page.locator(".getting-started").count(), 0);
    assert((await page.locator("#content .task-row").count()) >= 2);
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
    await page.locator(".overview-kpi-grid").waitFor();
    await shot(page, "14-admin");
    // Verify 6-module Testing subtabs, modal target editor, and 3-tab Studio probe modal.
    await page.locator(".admin-nav").getByRole("tab", { name: /检测与测速/ }).click();
    await page.getByRole("button", { name: "新增目标" }).first().click();
    const targetModal = page.getByRole("dialog", { name: "新增检测目标" });
    await targetModal.waitFor();
    await targetModal.getByLabel("探测 URL").waitFor();
    await page.keyboard.press("Escape");
    await targetModal.waitFor({ state: "detached" });
    await page.locator(".admin-subtabs").getByRole("tab", { name: /流媒体与自定义解锁/ }).click();
    await page.getByRole("button", { name: "新建规则" }).first().click();
    const probeModal = page.getByRole("dialog", { name: "新建自定义探测规则" });
    await probeModal.waitFor();
    await probeModal.locator(".studio-tabs").waitFor();
    await page.keyboard.press("Escape");
    await probeModal.waitFor({ state: "detached" });
    await page.locator(".admin-nav").getByRole("tab", { name: /成员与审计/ }).click();
    await page.locator(".entity-row").first().waitFor();
    // A reverse agent run by the main program, with a long name: its row
    // shows the migration hint; the hidden remote shows its badge.
    await page.evaluate(async () => {
      const { post } = await import("/assets/ui.js");
      const issued = await post("/v1/admin/agent-enrollments", {
        name: "法兰克福 · 家庭宽带反向执行节点（长名称用于检查换行与溢出）",
        ttl_hours: 1,
      });
      await fetch("/v1/agent/enroll", {
        method: "POST",
        headers: { Authorization: "Enrollment " + issued.code, "Content-Type": "application/json" },
        body: JSON.stringify({ hostname: "nas", version: "v1.2.3", platform: "linux/arm64" }),
      });
    });
    await visit(page, "admin/backends", "实例管理");
    await page.locator(".list-row").filter({ hasText: "建议迁移" }).waitFor();
    await page.locator(".list-row .backend-hidden-badge").waitFor();
    await checkRowsFit(page, "16-admin-backends");
    await shot(page, "16-admin-backends");
    await visit(page, "admin/testing/targets", "实例管理");
    await page.getByLabel("单次测试最多后端数").waitFor();
    await shot(page, "17-admin-testing");
    await page.goto(base + "/?report=999999");
    // A missing report offers the way back to history instead of a retry.
    await page.getByRole("link", { name: "返回历史" }).waitFor();
    if (await page.getByRole("button", { name: "重试" }).count())
      throw new Error("missing report still offers retry");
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
        ["admin/backends", "16-admin-backends"],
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
        if (prefix === "en-") {
          const imgSrc = await p.locator(".result-image").first().getAttribute("src");
          assert.equal(new URL(imgSrc, base).searchParams.get("lang"), "en");
        }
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
    await visit(m, "new", "新建测试");
    await shot(m, "m03-new-import");
    await preview(m, sub + "?set=multi");
    await m.getByRole("tab", { name: /检测项目/ }).click();
    await shot(m, "m04-new-options", false);
    await m.goto(multi);
    await m.getByRole("heading", { name: "检测报告" }).waitFor();
    await m.evaluate(() => document.querySelector(".result-image")?.decode().catch(() => {}));
    await checkStickyNodeColumn(m);
    await shot(m, "m05-report");
    await m.goto(single);
    await m.getByRole("heading", { name: "检测报告" }).waitFor();
    await shot(m, "m06-report-single");
    await visit(m, "history", "任务历史");
    await shot(m, "m07-history");
    for (const [hash, heading, name] of [
      ["usage", "资源用量", "m11-usage"],
      ["account", "账号设置", "m12-account"],
      ["admin", "实例管理", "m13-admin"],
      ["admin/backends", "实例管理", "m14-admin-backends"],
    ]) {
      await visit(m, hash, heading);
      await settled(m);
      if (hash === "admin") await m.locator(".admin-mobile-switcher").waitFor();
      if (hash === "admin/backends") await checkRowsFit(m, name);
      await shot(m, name);
    }
    // Verify mobile (390px) Studio probe modal tabs are all visible without clipping or overflow.
    await m.locator(".admin-mobile-switcher .admin-nav-item").filter({ hasText: "检测与测速" }).click();
    await m.locator(".admin-subtabs").getByRole("tab", { name: /流媒体与自定义解锁/ }).click();
    await m.getByRole("button", { name: "新建规则" }).first().click();
    const mobileProbeModal = m.getByRole("dialog", { name: "新建自定义探测规则" });
    await mobileProbeModal.waitFor();
    const mobileTabsCheck = await mobileProbeModal.locator(".studio-tabs").evaluate((bar) => {
      const vw = document.documentElement.clientWidth;
      const barBox = bar.getBoundingClientRect();
      const tabs = [...bar.querySelectorAll(".studio-tab")];
      return {
        count: tabs.length,
        barOverflows: bar.scrollWidth > bar.clientWidth + 1 || barBox.right > vw + 1,
        allVisible: tabs.every((t) => {
          const r = t.getBoundingClientRect();
          return r.width > 0 && r.left >= barBox.left - 1 && r.right <= barBox.right + 1 && r.right <= vw + 1 && t.scrollWidth <= t.clientWidth + 1;
        }),
      };
    });
    assert.equal(mobileTabsCheck.count, 3);
    assert.equal(mobileTabsCheck.barOverflows, false, JSON.stringify(mobileTabsCheck));
    assert.equal(mobileTabsCheck.allVisible, true, JSON.stringify(mobileTabsCheck));
    await m.keyboard.press("Escape");
    await mobileProbeModal.waitFor({ state: "detached" });
    await visit(m, "usage", "资源用量");
    await m.getByRole("button", { name: "更多" }).click();
    await shot(m, "m08-more-menu", false);
    await m.evaluate(() => localStorage.setItem("tide-theme", "dark"));
    // A hash-only goto stays in the same document; reload to apply the theme.
    await m.goto(base + "/#home");
    await m.reload();
    await m.getByRole("heading", { name: "检测工作台" }).waitFor();
    await settled(m);
    assert.equal(await m.evaluate(() => document.documentElement.dataset.theme), "dark");
    await shot(m, "m09-home-dark");
    await m.goto(multi);
    await settled(m);
    await shot(m, "m10-report-dark");

    // 360 px: the narrowest supported width, light theme.
    const narrow = await browser.newContext({
      viewport: { width: 360, height: 780 },
      locale: "zh-CN",
      deviceScaleFactor: 2,
      isMobile: true,
      hasTouch: true,
    });
    const n = await narrow.newPage();
    n.setDefaultTimeout(20000);
    n.on("pageerror", (e) => errors.push(e.message));
    await login(n);
    await shot(n, "n01-home");
    await preview(n, sub + "?set=multi");
    await n.locator(".quick-hit").getByRole("button", { name: "载入节点" }).click();
    await n.locator(".preview-drawer").waitFor();
    await n.locator(".quick-hit").filter({ hasText: "命中 4 / 共 4 个节点" }).waitFor();
    await checkRowsFit(n, "n02-new");
    await shot(n, "n02-new");
    await n.evaluate(async () => (await import("/assets/ui.js")).clearUnsaved(document.body));
    await n.goto(multi);
    await n.getByRole("heading", { name: "检测报告" }).waitFor();
    await shot(n, "n03-report");
    await visit(n, "admin/backends", "实例管理");
    await checkRowsFit(n, "n04-admin-backends");
    await shot(n, "n04-admin-backends");

    // Integrations: a long Sub-Store address and its badge stay inside their
    // card at every width. Set last, since Sub-Store then handles imports.
    await page.evaluate(async () => {
      const { put } = await import("/assets/ui.js");
      await put("/v1/admin/settings/substore", {
        base_url:
          "https://sub-store.example-very-long-domain-name-for-overflow-checks.example.org/a-really-long-backend-path-segment/" +
          "x".repeat(48),
        target: "ClashMeta",
      });
    });
    for (const [p, name] of [
      [page, "18-admin-integrations"],
      [m, "m15-admin-integrations"],
      [n, "n05-admin-integrations"],
    ]) {
      await visit(p, "admin/integrations", "实例管理");
      await p.locator(".integration-card").first().waitFor();
      await checkRowsFit(p, name);
      await shot(p, name);
    }
    await narrow.close();
    if (errors.length) throw Error("page errors: " + errors.join("; "));
    if (layoutIssues.length) throw Error("layout issues:\n" + layoutIssues.join("\n"));
  } finally {
    await browser.close();
  }
})().catch((e) => {
  console.error(e);
  process.exitCode = 1;
});
