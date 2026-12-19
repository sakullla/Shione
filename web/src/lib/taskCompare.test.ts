import { describe, it } from "node:test";
import assert from "node:assert/strict";
import {
  buildTaskComparison,
  filterAndSortTaskCompareRows,
  type CompareResultLike,
} from "./taskCompare.ts";

describe("buildTaskComparison & filterAndSortTaskCompareRows", () => {
  it("matches nodes by node_keys first, computes deltas and unlock gains/losses, and tracks added/removed nodes", () => {
    const taskA: CompareResultLike = {
      task_id: "tA",
      backends: ["b1"],
      node_order: ["a1", "a2", "a3"],
      node_names: { a1: "HK 01", a2: "JP 01", a3: "SG Old" },
      node_keys: { a1: "key-hk", a2: "key-jp", a3: "key-sg" },
      node_protocols: { a1: "vmess", a2: "trojan", a3: "ss" },
      measurements: [
        { node_id: "a1", backend_id: "b1", item_id: "latency.http", kind: "latency", unit: "ms", status: "success", has_value: true, value: 120, stats: { loss_percent: 0 } },
        { node_id: "a1", backend_id: "b1", item_id: "bandwidth.download", kind: "bandwidth", unit: "Mbps", status: "success", has_value: true, value: 100 },
        { node_id: "a1", backend_id: "b1", item_id: "service.netflix", kind: "service", unit: "", status: "success", has_value: false, value: 0 },
        { node_id: "a2", backend_id: "b1", item_id: "latency.http", kind: "latency", unit: "ms", status: "success", has_value: true, value: 80 },
        { node_id: "a2", backend_id: "b1", item_id: "bandwidth.download", kind: "bandwidth", unit: "Mbps", status: "success", has_value: true, value: 50 },
        { node_id: "a3", backend_id: "b1", item_id: "latency.http", kind: "latency", unit: "ms", status: "success", has_value: true, value: 90 },
      ],
    };

    const taskB: CompareResultLike = {
      task_id: "tB",
      backends: ["b1"],
      node_order: ["b1_n", "b2_n", "b4_n"],
      node_names: { b1_n: "HK 01 Renamed", b2_n: "JP 01", b4_n: "US New" },
      node_keys: { b1_n: "key-hk", b2_n: "key-jp", b4_n: "key-us" },
      node_protocols: { b1_n: "vmess", b2_n: "trojan", b4_n: "vless" },
      measurements: [
        { node_id: "b1_n", backend_id: "b1", item_id: "latency.http", kind: "latency", unit: "ms", status: "success", has_value: true, value: 90, stats: { loss_percent: 0 } },
        { node_id: "b1_n", backend_id: "b1", item_id: "bandwidth.download", kind: "bandwidth", unit: "B/s", status: "success", has_value: true, value: 20_000_000 }, // 160 Mbps
        { node_id: "b1_n", backend_id: "b1", item_id: "service.disney", kind: "service", unit: "", status: "success", has_value: false, value: 0 },
        { node_id: "b2_n", backend_id: "b1", item_id: "latency.http", kind: "latency", unit: "ms", status: "success", has_value: true, value: 82 },
        { node_id: "b2_n", backend_id: "b1", item_id: "bandwidth.download", kind: "bandwidth", unit: "Mbps", status: "success", has_value: true, value: 50.2 },
        { node_id: "b4_n", backend_id: "b1", item_id: "latency.http", kind: "latency", unit: "ms", status: "success", has_value: true, value: 180 },
      ],
    };

    const report = buildTaskComparison(taskA, taskB);
    assert.equal(report.summary.matchedCount, 2);
    assert.equal(report.summary.changedCount, 1);
    assert.equal(report.summary.unchangedCount, 1);
    assert.equal(report.summary.removedCount, 1);
    assert.equal(report.summary.addedCount, 1);

    const hk = report.rows.find((r) => r.matchKey === "k:key-hk")!;
    assert.equal(hk.diffKind, "changed");
    assert.equal(hk.delayDeltaMs, -30);
    assert.equal(hk.downDeltaMbps, 60);
    assert.deepEqual(hk.gainedUnlocks, ["service.disney"]);
    assert.deepEqual(hk.lostUnlocks, ["service.netflix"]);

    const jp = report.rows.find((r) => r.matchKey === "k:key-jp")!;
    assert.equal(jp.diffKind, "unchanged");

    const sg = report.rows.find((r) => r.matchKey === "k:key-sg")!;
    assert.equal(sg.diffKind, "removed");

    const us = report.rows.find((r) => r.matchKey === "k:key-us")!;
    assert.equal(us.diffKind, "added");

    // Filter onlyDiff hides unchanged JP row
    const diffOnly = filterAndSortTaskCompareRows(report.rows, {
      onlyDiff: true,
      sortBy: "delayDelta",
      sortDir: "asc",
    });
    assert.equal(diffOnly.length, 3);
    assert.equal(diffOnly[0].matchKey, "k:key-hk");
  });

  it("falls back to normalized node names when node_keys are absent", () => {
    const taskA: CompareResultLike = {
      backends: ["b1"],
      node_order: ["1"],
      node_names: { "1": "  Tokyo   01 " },
      measurements: [
        { node_id: "1", backend_id: "b1", item_id: "latency.tcp", kind: "latency", unit: "ms", status: "success", has_value: true, value: 100 },
      ],
    };
    const taskB: CompareResultLike = {
      backends: ["b1"],
      node_order: ["9"],
      node_names: { "9": "tokyo 01" },
      measurements: [
        { node_id: "9", backend_id: "b1", item_id: "latency.tcp", kind: "latency", unit: "ms", status: "success", has_value: true, value: 150 },
      ],
    };
    const report = buildTaskComparison(taskA, taskB);
    assert.equal(report.rows.length, 1);
    assert.equal(report.rows[0].diffKind, "changed");
    assert.equal(report.rows[0].delayDeltaMs, 50);
  });

  it("extracts 100% packet loss on failed/timeout latency items and sorts by lossDelta", () => {
    const taskA: CompareResultLike = {
      backends: ["b1"],
      node_order: ["n1", "n2"],
      node_names: { n1: "HK 01", n2: "JP 01" },
      node_keys: { n1: "k-hk", n2: "k-jp" },
      measurements: [
        {
          node_id: "n1",
          backend_id: "b1",
          item_id: "latency.http",
          kind: "latency",
          unit: "ms",
          status: "success",
          has_value: true,
          value: 60,
          stats: { loss_percent: 0 },
        },
        {
          node_id: "n2",
          backend_id: "b1",
          item_id: "latency.http",
          kind: "latency",
          unit: "ms",
          status: "success",
          has_value: true,
          value: 80,
          stats: { loss_percent: 25 },
        },
      ],
    };
    const taskB: CompareResultLike = {
      backends: ["b1"],
      node_order: ["m1", "m2"],
      node_names: { m1: "HK 01", m2: "JP 01" },
      node_keys: { m1: "k-hk", m2: "k-jp" },
      measurements: [
        {
          node_id: "m1",
          backend_id: "b1",
          item_id: "latency.http",
          kind: "latency",
          unit: "ms",
          status: "timeout",
          has_value: false,
          value: 0,
          stats: { loss_percent: 100 },
        },
        {
          node_id: "m2",
          backend_id: "b1",
          item_id: "latency.http",
          kind: "latency",
          unit: "ms",
          status: "success",
          has_value: true,
          value: 78,
          stats: { loss_percent: 0 },
        },
      ],
    };

    const report = buildTaskComparison(taskA, taskB);
    const hk = report.rows.find((r) => r.matchKey === "k:k-hk")!;
    const jp = report.rows.find((r) => r.matchKey === "k:k-jp")!;

    assert.equal(hk.a?.lossPercent, 0);
    assert.equal(hk.b?.lossPercent, 100);
    assert.equal(hk.lossDelta, 100);
    assert.equal(hk.diffKind, "changed");

    assert.equal(jp.a?.lossPercent, 25);
    assert.equal(jp.b?.lossPercent, 0);
    assert.equal(jp.lossDelta, -25);
    assert.equal(jp.diffKind, "changed");

    const byLossDesc = filterAndSortTaskCompareRows(report.rows, {
      sortBy: "lossDelta",
      sortDir: "desc",
    });
    assert.equal(byLossDesc[0].matchKey, "k:k-hk");
    assert.equal(byLossDesc[1].matchKey, "k:k-jp");
  });
});

it("does not pair repeated names without stable identifiers", () => {
  const run = { node_order: ["one", "two"], node_names: { one: "HK", two: " hk " } };
  const report = buildTaskComparison(run, run);
  assert.equal(report.summary.matchedCount, 0);
  assert.equal(report.summary.addedCount + report.summary.removedCount, 0);
  assert.equal(report.rows.length, 4);
  assert.ok(report.rows.every(row => row.ambiguous && row.downDeltaMbps === null));
});

it("keeps sample peak changes separate from average throughput", () => {
  const run = (peak?: number) => ({
    node_order: ["one"],
    backends: ["b"],
    measurements: [{
      node_id: "one", backend_id: "b", item_id: "bandwidth.download",
      kind: "bandwidth", unit: "Mbps", value: 80, has_value: true,
      status: "success", stats: { peak },
    }],
  });
  const { summary, rows } = buildTaskComparison(run(240), run(200));
  assert.equal(rows[0].diffKind, "changed");
  assert.equal(rows[0].downPeakDeltaMbps, -40);
  assert.equal(filterAndSortTaskCompareRows(rows, { onlyDiff: true }).length, 1);
  assert.equal(buildTaskComparison(run(200), run(240)).rows[0].downPeakDeltaMbps, 40);
  const noPeak = buildTaskComparison(run(), run(240)).rows[0];
  assert.equal(noPeak.diffKind, "changed");
  assert.equal(noPeak.downPeakDeltaMbps, null);
  assert.equal(summary.avgDownDelta, 0);
  assert.equal(summary.peakDownDelta, -40);
  assert.equal(buildTaskComparison(run(), run(200)).summary.peakDownDelta, null);
});
