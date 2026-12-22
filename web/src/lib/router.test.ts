import { describe, it } from "node:test";
import assert from "node:assert/strict";
import { parseLocation } from "./router.ts";

describe("parseLocation", () => {
  it("parses pathname /share/:token as anonymous share route", () => {
    const r = parseLocation({
      href: "https://shione.example/share/tok_abc123",
      pathname: "/share/tok_abc123",
      hash: "",
    });
    assert.equal(r.rawPage, "share");
    assert.equal(r.shareToken, "tok_abc123");
    assert.equal(r.id, "tok_abc123");
  });

  it("parses hash #/share/:token and #share/:token as share route", () => {
    const r1 = parseLocation({
      href: "https://shione.example/#/share/tok_hash_1",
      pathname: "/",
      hash: "#/share/tok_hash_1",
    });
    assert.equal(r1.rawPage, "share");
    assert.equal(r1.shareToken, "tok_hash_1");

    const r2 = parseLocation({
      href: "https://shione.example/#share/tok_hash_2",
      pathname: "/",
      hash: "#share/tok_hash_2",
    });
    assert.equal(r2.rawPage, "share");
    assert.equal(r2.shareToken, "tok_hash_2");
  });

  it("parses #compare?a=idA&b=idB and #/compare?a=idA&b=idB", () => {
    const r = parseLocation({
      href: "https://shione.example/#/compare?a=task_1&b=task_2",
      pathname: "/",
      hash: "#/compare?a=task_1&b=task_2",
    });
    assert.equal(r.page, "history");
    assert.equal(r.rawPage, "compare");
    assert.equal(r.compareA, "task_1");
    assert.equal(r.compareB, "task_2");
  });

  it("preserves existing task, invite, and admin routes", () => {
    const inv = parseLocation({
      href: "https://shione.example/?invite=inv_42",
      pathname: "/",
      hash: "",
    });
    assert.equal(inv.rawPage, "invite");
    assert.equal(inv.inviteId, "inv_42");

    const task = parseLocation({
      href: "https://shione.example/#task/task_99",
      pathname: "/",
      hash: "#task/task_99",
    });
    assert.equal(task.page, "history");
    assert.equal(task.rawPage, "task");
    assert.equal(task.id, "task_99");

    const admin = parseLocation({
      href: "https://shione.example/#admin/members/report",
      pathname: "/",
      hash: "#admin/members/report",
    });
    assert.equal(admin.page, "admin");
    assert.equal(admin.adminModule, "members");
    assert.equal(admin.adminSub, "report");
  });

  it("parses #subscriptions, #subscriptions/:id, #schedules and #history?tab=trends", () => {
    const subs = parseLocation({
      href: "https://shione.example/#subscriptions",
      pathname: "/",
      hash: "#subscriptions",
    });
    assert.equal(subs.page, "subscriptions");
    assert.equal(subs.rawPage, "subscriptions");
    assert.equal(subs.id, "");
    assert.equal(subs.subscriptionId, undefined);

    const subDetail = parseLocation({
      href: "https://shione.example/#/subscriptions/sub_42",
      pathname: "/",
      hash: "#/subscriptions/sub_42",
    });
    assert.equal(subDetail.page, "subscriptions");
    assert.equal(subDetail.rawPage, "subscriptions");
    assert.equal(subDetail.id, "sub_42");
    assert.equal(subDetail.subscriptionId, "sub_42");

    const sched = parseLocation({
      href: "https://shione.example/#schedules?sub=sub_42",
      pathname: "/",
      hash: "#schedules?sub=sub_42",
    });
    assert.equal(sched.page, "schedules");
    assert.equal(sched.rawPage, "schedules");
    assert.equal(sched.subscriptionId, "sub_42");

    const trends = parseLocation({
      href: "https://shione.example/#history?tab=trends&sub=sub_99",
      pathname: "/",
      hash: "#history?tab=trends&sub=sub_99",
    });
    assert.equal(trends.page, "history");
    assert.equal(trends.rawPage, "history");
    assert.equal(trends.historyTab, "trends");
    assert.equal(trends.subscriptionId, "sub_99");

    const homeSub = parseLocation({
      href: "https://shione.example/#home?sub=sub_7",
      pathname: "/",
      hash: "#home?sub=sub_7",
    });
    assert.equal(homeSub.page, "test");
    assert.equal(homeSub.rawPage, "home");
    assert.equal(homeSub.subscriptionId, "sub_7");
  });
});
