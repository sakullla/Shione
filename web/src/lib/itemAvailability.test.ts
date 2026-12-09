import { test } from "node:test";
import assert from "node:assert/strict";
import {
  backendNotice,
  itemAvailability,
  resolveInitialWorkbenchSelection,
  type BackendNoticeContext,
} from "./itemAvailability.ts";

const item = { id: "latency.http", enabled: true };
const matrix = {
  a: { "latency.http": "available", "bandwidth.download": "unavailable" },
  b: { "latency.http": "unknown", "bandwidth.download": "unavailable" },
  c: { "latency.http": "unavailable", "bandwidth.download": "available" },
};

test("available status keeps the item selectable", () => {
  assert.deepEqual(itemAvailability(item, ["a"], matrix), { available: true });
});

test("unknown status (remote backend) keeps the item selectable", () => {
  assert.deepEqual(itemAvailability(item, ["b"], matrix), { available: true });
});

test("status strings are not mistaken for unavailable reasons", () => {
  // Regression: every status string used to disable the item.
  for (const bid of ["a", "b"]) {
    assert.equal(itemAvailability(item, [bid], matrix).available, true);
  }
});

test("unavailable on every selected backend disables with a reason", () => {
  const got = itemAvailability(item, ["c"], matrix);
  assert.equal(got.available, false);
  assert.equal(got.reason, "所选测速后端不支持此检测项");
  const dl = { id: "bandwidth.download", enabled: true, reason: "需要测速目标" };
  const both = itemAvailability(dl, ["a", "b"], matrix);
  assert.equal(both.available, false);
  assert.equal(both.reason, "所选测速后端不支持此检测项（需要测速目标）");
});

test("any selected backend supporting the item is enough", () => {
  assert.equal(itemAvailability(item, ["c", "a"], matrix).available, true);
  const dl = { id: "bandwidth.download", enabled: false };
  assert.equal(itemAvailability(dl, ["a", "c"], matrix).available, true);
});

test("without selected backends the catalog flag decides", () => {
  assert.equal(itemAvailability(item, [], matrix).available, true);
  const off = { id: "x", enabled: false, reason: "脚本已停用" };
  assert.deepEqual(itemAvailability(off, [], matrix), {
    available: false,
    reason: "脚本已停用",
  });
  assert.deepEqual(itemAvailability({ id: "x", enabled: false }, undefined, null), {
    available: false,
    reason: "此检测项当前不可用",
  });
});

test("missing matrix or missing entries count as unknown", () => {
  // No matrix at all: fall back to item.enabled.
  assert.equal(itemAvailability(item, ["a"], undefined).available, true);
  assert.equal(itemAvailability(item, ["a"], {}).available, true);
  assert.equal(
    itemAvailability({ id: "y", enabled: false }, ["zz"], matrix).available,
    false
  );
  // Matrix row present but the item is missing: treated as unknown.
  assert.equal(itemAvailability({ id: "new.item", enabled: false }, ["a"], matrix).available, true);
  // One backend has no row, the other marks unavailable: the row decides.
  assert.equal(itemAvailability(item, ["c", "zz"], matrix).available, false);
});

test("the translator receives the reason keys", () => {
  const seen: string[] = [];
  const t = (k: string) => {
    seen.push(k);
    return "EN:" + k;
  };
  const got = itemAvailability(item, ["c"], matrix, t);
  assert.equal(got.reason, "EN:所选测速后端不支持此检测项");
  assert.deepEqual(seen, ["所选测速后端不支持此检测项"]);
});

const member: BackendNoticeContext = { inGroup: true, canManageGroup: false, instanceAdmin: false };
const groupAdmin: BackendNoticeContext = { inGroup: true, canManageGroup: true, instanceAdmin: false };
const personal: BackendNoticeContext = { inGroup: false, canManageGroup: false, instanceAdmin: false };

test("ok state has no notice", () => {
  assert.equal(backendNotice("ok", true, member), null);
  assert.equal(backendNotice("ok", false, member), null);
  assert.equal(backendNotice(undefined, true, personal), null);
});

test("unallocated group", () => {
  const n = backendNotice("unallocated", false, member)!;
  assert.equal(n.title, "本群尚未分配测速后端");
  assert.equal(n.action, "personal_space");
  // Group admins cannot fix a missing grant: no management entry.
  assert.equal(backendNotice("unallocated", false, groupAdmin)!.action, "personal_space");
});

test("not enabled in group: admin is sent to group management", () => {
  const a = backendNotice("not_enabled", false, groupAdmin)!;
  assert.equal(a.title, "本群未启用测速后端");
  assert.equal(a.action, "manage_group");
  assert.match(a.message, /群空间管理/);
  const m = backendNotice("not_enabled", false, member)!;
  assert.equal(m.action, "personal_space");
  assert.match(m.message, /联系群管理员启用/);
});

test("offline in group and in personal space", () => {
  const g = backendNotice("offline", false, member)!;
  assert.equal(g.title, "本群测速后端离线或不可用");
  assert.equal(g.action, "personal_space");
  // Offline (incl. all hidden) never offers the enable entry nor says "not enabled".
  const ga = backendNotice("offline", false, groupAdmin)!;
  assert.equal(ga.action, "personal_space");
  assert.doesNotMatch(ga.title + ga.message, /未启用/);
  const p = backendNotice("offline", false, personal)!;
  assert.equal(p.title, "暂无可用测速后端");
  assert.match(p.message, /离线或不可用/);
  assert.equal(p.action, "");
  const admin = backendNotice("offline", false, { ...personal, instanceAdmin: true })!;
  assert.equal(admin.action, "admin_backends");
});

test("missing state without online backend falls back to offline wording", () => {
  assert.equal(backendNotice(undefined, false, personal)!.title, "暂无可用测速后端");
  assert.equal(backendNotice("", false, member)!.title, "本群测速后端离线或不可用");
});

test("resolveInitialWorkbenchSelection never auto-selects when >=2 online backends and manual_required", () => {
  const got = resolveInitialWorkbenchSelection({
    backends: [
      { id: "hk", name: "HK", state: "online" },
      { id: "jp", name: "JP", state: "online" },
    ],
    default_backends: [],
    backend_selection_mode: "manual_required",
    default_items: ["latency.tcp", "service.netflix"],
    default_items_source: "custom",
    quick_presets: [{ id: "fast", items: ["latency.tcp"] }],
  });
  assert.deepEqual(got.backends, []);
  assert.equal(got.selectionMode, "manual_required");
  assert.deepEqual(got.items, ["latency.tcp", "service.netflix"]);
  assert.equal(got.itemsSource, "custom");
  assert.equal(got.activePresetId, "");
});

test("resolveInitialWorkbenchSelection auto-selects single online backend and reports offline pinned defaults", () => {
  const single = resolveInitialWorkbenchSelection({
    backends: [
      { id: "hk", name: "HK", state: "online" },
      { id: "jp", name: "JP", state: "offline" },
    ],
    default_backends: ["hk"],
    backend_selection_mode: "auto_single",
    default_items: ["latency.tcp"],
    default_items_source: "preset",
    quick_presets: [{ id: "fast", items: ["latency.tcp"], sort_by: "latency_asc" }],
  });
  assert.deepEqual(single.backends, ["hk"]);
  assert.equal(single.selectionMode, "auto_single");
  assert.equal(single.activePresetId, "fast");
  assert.equal(single.sortBy, "latency_asc");

  const pinnedOffline = resolveInitialWorkbenchSelection({
    backends: [
      { id: "hk", name: "香港主节点", state: "offline" },
      { id: "jp", name: "东京", state: "online" },
      { id: "sg", name: "新加坡", state: "online" },
    ],
    default_backends: [],
    default_backends_pinned: ["hk"],
    backend_selection_mode: "manual_required",
    default_items: ["latency.tcp"],
    default_items_source: "custom",
  });
  assert.deepEqual(pinnedOffline.backends, []);
  assert.equal(pinnedOffline.selectionMode, "manual_required");
  assert.deepEqual(pinnedOffline.pinnedOfflineNames, ["香港主节点"]);
});

test("resolveInitialWorkbenchSelection isolates group space from personal default_rule_id and preferences", () => {
  // Group uses its own is_default rule even when user has personal default_rule_id
  const groupWithRule = resolveInitialWorkbenchSelection({
    group_id: "-100123456",
    backends: [{ id: "b1", name: "B1", state: "online" }],
    default_backends: ["b1"],
    backend_selection_mode: "auto_single",
    default_items: ["latency.tcp", "service.netflix"],
    default_items_source: "rule",
    rules: [
      { id: "grp_rule_1", is_default: true, items: ["latency.tcp", "service.netflix"], sort_by: "unlocks_desc" },
    ],
    preferences: {
      default_rule_id: "personal_rule_999",
      default_items: ["bandwidth.download"],
      last_items: ["bandwidth.upload"],
    },
  });
  assert.equal(groupWithRule.activeRuleId, "grp_rule_1");
  assert.equal(groupWithRule.sortBy, "unlocks_desc");
  assert.deepEqual(groupWithRule.items, ["latency.tcp", "service.netflix"]);

  // Group fallback without default_items must NOT read personal preferences.default_items or last_items
  const groupFallback = resolveInitialWorkbenchSelection({
    group_id: "-100123456",
    backends: [{ id: "b1", name: "B1", state: "online" }],
    default_backends: ["b1"],
    backend_selection_mode: "auto_single",
    quick_presets: [{ id: "fast", items: ["latency.tcp"], sort_by: "latency_asc" }],
    rules: [],
    preferences: {
      default_rule_id: "personal_rule_999",
      default_items: ["bandwidth.download"],
      last_items: ["bandwidth.upload"],
    },
  });
  assert.equal(groupFallback.itemsSource, "preset");
  assert.equal(groupFallback.activePresetId, "fast");
  assert.deepEqual(groupFallback.items, ["latency.tcp"]);
});
