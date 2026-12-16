import { describe, test } from "node:test";
import assert from "node:assert/strict";
import {
  deselectVisibleItems,
  filterBackendPickerItems,
  paginatePickerItems,
  selectVisibleItems,
  type BackendPickerItem,
} from "./backendPicker.ts";

function makeBackends(count: number): BackendPickerItem[] {
  return Array.from({ length: count }, (_, idx) => {
    const i = idx + 1;
    const region = i % 3 === 0 ? "河南联通" : i % 3 === 1 ? "西安电信" : "香港节点";
    const online = i % 5 !== 0;
    return {
      id: `node-${String(i).padStart(3, "0")}`,
      name: `${region}-${i}`,
      state: online ? "online" : "offline",
      online,
      searchText: i % 2 === 0 ? "miaospeed" : "agent",
    };
  });
}

describe("backendPicker helpers", () => {
  test("multi-term search and status/selected filters scale cleanly over 500 backends", () => {
    const items = makeBackends(500);
    const selected = new Set(["node-003", "node-006", "node-015"]);

    const multiTerm = filterBackendPickerItems(items, selected, "河南 003", "all");
    assert.deepEqual(
      multiTerm.map((x) => x.id),
      ["node-003"]
    );

    const onlineOnly = filterBackendPickerItems(items, selected, "", "online");
    assert.equal(onlineOnly.length, 400);

    const selectedOnly = filterBackendPickerItems(items, selected, "", "selected");
    assert.deepEqual(
      selectedOnly.map((x) => x.id),
      ["node-003", "node-006", "node-015"]
    );

    const selectedOnline = filterBackendPickerItems(items, selected, "node-015", "online");
    assert.equal(selectedOnline.length, 0);
  });

  test("paginatePickerItems clamps out-of-range pages and computes exact slices", () => {
    const items = makeBackends(250);
    const first = paginatePickerItems(items, 0, 48);
    assert.equal(first.page, 0);
    assert.equal(first.totalPages, 6);
    assert.equal(first.start, 0);
    assert.equal(first.end, 48);
    assert.equal(first.items.length, 48);

    const last = paginatePickerItems(items, 99, 48);
    assert.equal(last.page, 5);
    assert.equal(last.start, 240);
    assert.equal(last.end, 250);
    assert.equal(last.items.length, 10);

    const negative = paginatePickerItems(items, -3, 48);
    assert.equal(negative.page, 0);
  });

  test("batch select and deselect operate only on filtered items while preserving other selections", () => {
    const items = makeBackends(12);
    items[1].disabled = true;
    const filtered = items.slice(0, 4);

    const selected = selectVisibleItems(["node-010"], filtered);
    assert.deepEqual(selected, ["node-010", "node-001", "node-003", "node-004"]);

    const deselected = deselectVisibleItems(selected, filtered);
    assert.deepEqual(deselected, ["node-010"]);
  });
});
