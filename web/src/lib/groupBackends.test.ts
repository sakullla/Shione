import { test } from "node:test";
import assert from "node:assert/strict";
import { groupBackendOptions } from "./groupBackends.ts";

test("named allocated backends use their real name and state, enabled or not", () => {
  const opts = groupBackendOptions(
    ["a", "b"],
    [
      { id: "a", name: "Tokyo", state: "online", enabled: true },
      { id: "b", name: "Osaka", state: "offline", enabled: false },
    ]
  );
  assert.deepEqual(opts, [
    { id: "a", label: "Tokyo", state: "online" },
    { id: "b", label: "Osaka", state: "offline" },
  ]);
});

test("hidden or missing backends get a neutral placeholder without state", () => {
  const opts = groupBackendOptions(
    ["a", "secret", "gone", "b"],
    [
      { id: "a", name: "Tokyo", state: "online", enabled: true },
      { id: "secret", enabled: true, hidden: true },
      { id: "b", name: "Osaka", state: "online", enabled: false },
    ]
  );
  assert.deepEqual(opts, [
    { id: "a", label: "Tokyo", state: "online" },
    { id: "secret", label: "不可用节点 1" },
    { id: "gone", label: "不可用节点 2" },
    { id: "b", label: "Osaka", state: "online" },
  ]);
});

test("an old server without allocated_backends still lists every allocated ID", () => {
  const opts = groupBackendOptions(["x"], undefined, (k, ...a) => `${k}|${a.join(",")}`);
  assert.deepEqual(opts, [{ id: "x", label: "不可用节点 {0}|1" }]);
});
