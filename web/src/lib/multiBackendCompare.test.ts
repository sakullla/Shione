import { describe, it } from "node:test";
import assert from "node:assert/strict";
import {
  buildMultiBackendComparison,
  filterAndSortCompareRows,
  type CompareResultLike,
} from "./multiBackendCompare.ts";

const sampleResult: CompareResultLike = {
  backends: ["hk", "jp", "us"],
  node_order: ["n1", "n2"],
  node_names: { n1: "Tokyo-01", n2: "US-02" },
  node_protocols: { n1: "vless", n2: "ss" },
  selected_items: [
    "latency.tcp",
    "bandwidth.download",
    "bandwidth.upload",
    "service.netflix",
    "service.chatgpt",
  ],
  backend_states: {
    hk: { state: "completed" },
    jp: { state: "completed" },
    us: { state: "offline", reason: "backend offline" },
  },
  measurements: [
    // n1 on hk: 45ms, 150 Mbps down (4T), 60 Mbps up, 1 unlock
    { node_id: "n1", backend_id: "hk", item_id: "latency.tcp", kind: "latency", unit: "ms", status: "success", has_value: true, value: 45 },
    { node_id: "n1", backend_id: "hk", item_id: "bandwidth.download", kind: "download", unit: "Mbps", status: "success", has_value: true, value: 150, threads: 4 },
    { node_id: "n1", backend_id: "hk", item_id: "bandwidth.upload", kind: "upload", unit: "Mbps", status: "success", has_value: true, value: 60 },
    { node_id: "n1", backend_id: "hk", item_id: "service.netflix", kind: "service", unit: "text", status: "success", has_value: false, value: 0 },
    { node_id: "n1", backend_id: "hk", item_id: "service.chatgpt", kind: "service", unit: "text", status: "restricted", has_value: false, value: 0 },

    // n1 on jp: 20ms (best latency), 120 Mbps down, 90 Mbps up (best upload), 2 unlocks (best unlocks)
    { node_id: "n1", backend_id: "jp", item_id: "latency.tcp", kind: "latency", unit: "ms", status: "success", has_value: true, value: 20 },
    { node_id: "n1", backend_id: "jp", item_id: "bandwidth.download", kind: "download", unit: "Mbps", status: "success", has_value: true, value: 120, threads: 2 },
    { node_id: "n1", backend_id: "jp", item_id: "bandwidth.upload", kind: "upload", unit: "Mbps", status: "success", has_value: true, value: 90 },
    { node_id: "n1", backend_id: "jp", item_id: "service.netflix", kind: "service", unit: "text", status: "success", has_value: false, value: 0 },
    { node_id: "n1", backend_id: "jp", item_id: "service.chatgpt", kind: "service", unit: "text", status: "partial", has_value: false, value: 0 },

    // n2: failed on hk, ok on jp
    { node_id: "n2", backend_id: "hk", item_id: "latency.tcp", kind: "latency", unit: "ms", status: "failed", has_value: false, value: 0 },
    { node_id: "n2", backend_id: "jp", item_id: "latency.tcp", kind: "latency", unit: "ms", status: "success", has_value: true, value: 110 },
  ],
};

describe("buildMultiBackendComparison", () => {
  it("highlights lowest latency, highest download/upload, and most unlocks per node", () => {
    const lat = buildMultiBackendComparison(sampleResult, ["n1", "n2"], "latency");
    assert.deepEqual(lat[0].bestBackends, ["jp"]);
    assert.equal(lat[0].cells.jp.isBest, true);
    assert.equal(lat[0].cells.hk.isBest, false);
    assert.equal(lat[0].cells.us.status, "offline");
    assert.deepEqual(lat[1].bestBackends, ["jp"]);
    assert.equal(lat[1].cells.hk.status, "failed");

    const dl = buildMultiBackendComparison(sampleResult, ["n1"], "download");
    assert.deepEqual(dl[0].bestBackends, ["hk"]);
    assert.equal(dl[0].cells.hk.downloadThreads, 4);
    assert.equal(dl[0].cells.hk.peakDownload, null); // Average-only measurement.
    assert.equal(dl[0].cells.hk.maxDownload, 150);

    const ul = buildMultiBackendComparison(sampleResult, ["n1"], "upload");
    assert.deepEqual(ul[0].bestBackends, ["jp"]);

    const ulk = buildMultiBackendComparison(sampleResult, ["n1"], "unlocks");
    assert.deepEqual(ulk[0].bestBackends, ["jp"]);
    assert.equal(ulk[0].cells.jp.unlockCount, 2);
    assert.equal(ulk[0].cells.hk.unlockCount, 1);
  });

  it("picks best overview backend while ignoring offline/failed backends", () => {
    const ov = buildMultiBackendComparison(sampleResult, ["n1", "n2"], "overview");
    assert.deepEqual(ov[0].bestBackends, ["hk"]); // both ok, hk has higher download
    assert.deepEqual(ov[1].bestBackends, ["jp"]); // hk failed, us offline
  });

  it("marks backends with partial or missing measurements as pending while task is active", () => {
    const activeRes: CompareResultLike = {
      backends: ["hk", "jp"],
      node_order: ["n1"],
      selected_items: ["latency.tcp", "bandwidth.download"],
      backend_states: { hk: { state: "running" }, jp: { state: "pending" } },
      measurements: [
        { node_id: "n1", backend_id: "hk", item_id: "latency.tcp", kind: "latency", unit: "ms", status: "success", has_value: true, value: 30 },
      ],
    };
    const rows = buildMultiBackendComparison(activeRes, ["n1"], "latency", true);
    assert.equal(rows[0].cells.hk.status, "pending");
    assert.equal(rows[0].cells.jp.status, "pending");
    assert.deepEqual(rows[0].bestBackends, ["hk"]);
    assert.equal(rows[0].allPending, true);
    assert.equal(rows[0].hasIssue, false);
  });

  it("filters and sorts across all backends even when the first backend is offline or failed", () => {
    const firstOfflineResult: CompareResultLike = {
      backends: ["b-offline", "b-healthy"],
      node_order: ["n1", "n2", "n3"],
      node_names: { n1: "Slow-JP", n2: "Fast-HK", n3: "Broken-US" },
      node_protocols: { n1: "vless", n2: "ss", n3: "trojan" },
      selected_items: ["latency.tcp", "bandwidth.download", "service.netflix"],
      backend_states: {
        "b-offline": { state: "offline" },
        "b-healthy": { state: "completed" },
      },
      measurements: [
        { node_id: "n1", backend_id: "b-healthy", item_id: "latency.tcp", kind: "latency", unit: "ms", status: "success", has_value: true, value: 180 },
        { node_id: "n1", backend_id: "b-healthy", item_id: "bandwidth.download", kind: "download", unit: "Mbps", status: "success", has_value: true, value: 40 },
        { node_id: "n1", backend_id: "b-healthy", item_id: "service.netflix", kind: "service", unit: "text", status: "success", has_value: false, value: 0 },

        { node_id: "n2", backend_id: "b-healthy", item_id: "latency.tcp", kind: "latency", unit: "ms", status: "success", has_value: true, value: 25 },
        { node_id: "n2", backend_id: "b-healthy", item_id: "bandwidth.download", kind: "download", unit: "Mbps", status: "success", has_value: true, value: 250 },
        { node_id: "n2", backend_id: "b-healthy", item_id: "service.netflix", kind: "service", unit: "text", status: "restricted", has_value: false, value: 0 },

        { node_id: "n3", backend_id: "b-healthy", item_id: "latency.tcp", kind: "latency", unit: "ms", status: "failed", has_value: false, value: 0 },
      ],
    };

    const allRows = buildMultiBackendComparison(
      firstOfflineResult,
      firstOfflineResult.node_order!,
      "overview"
    );

    // Healthy filter keeps nodes healthy on b-healthy despite b-offline being offline
    const healthyOnly = filterAndSortCompareRows(allRows, {
      rowFilter: "healthy",
      sortCol: "latency",
    });
    assert.deepEqual(
      healthyOnly.map((r) => r.nodeId),
      ["n2", "n1"]
    );

    // Download sort orders by b-healthy download speed descending
    const byDownload = filterAndSortCompareRows(allRows, {
      rowFilter: "all",
      sortCol: "download",
    });
    assert.deepEqual(
      byDownload.map((r) => r.nodeId),
      ["n2", "n1", "n3"]
    );

    // Unlocks sort puts n1 (1 unlock) ahead of n2 and n3
    const byUnlocks = filterAndSortCompareRows(allRows, {
      rowFilter: "all",
      sortCol: "unlocks",
    });
    assert.equal(byUnlocks[0].nodeId, "n1");

    // Issues filter includes Broken-US (n3) and excludes fully ok-on-healthy n1/n2
    const issuesOnly = filterAndSortCompareRows(allRows, {
      rowFilter: "issues",
    });
    assert.deepEqual(
      issuesOnly.map((r) => r.nodeId),
      ["n3"]
    );

    // Upload sort orders by bestUpload descending (and supports explicit sortDir)
    const uploadResult: MultiBackendResultLike = {
      backends: ["b1", "b2"],
      node_order: ["u1", "u2", "u3"],
      node_names: { u1: "U1", u2: "U2", u3: "U3" },
      selected_items: ["bandwidth.upload"],
      measurements: [
        { node_id: "u1", backend_id: "b1", item_id: "bandwidth.upload", kind: "upload", unit: "Mbps", status: "success", has_value: true, value: 30 },
        { node_id: "u2", backend_id: "b2", item_id: "bandwidth.upload", kind: "upload", unit: "Mbps", status: "success", has_value: true, value: 180 },
        { node_id: "u3", backend_id: "b1", item_id: "bandwidth.upload", kind: "upload", unit: "Mbps", status: "success", has_value: true, value: 90 },
      ],
    };
    const upRows = buildMultiBackendComparison(uploadResult, ["u1", "u2", "u3"], "upload");
    assert.deepEqual(
      filterAndSortCompareRows(upRows, { sortCol: "upload" }).map((r) => r.nodeId),
      ["u2", "u3", "u1"]
    );
    assert.deepEqual(
      filterAndSortCompareRows(upRows, { sortCol: "upload", sortDir: "asc" }).map((r) => r.nodeId),
      ["u1", "u3", "u2"]
    );
  });

  it("aggregates bestPeakDownload/bestPeakUpload and sorts by download_peak and upload_peak", () => {
    const peakCompareResult: CompareResultLike = {
      backends: ["b1", "b2"],
      node_order: ["steady", "bursty", "slow"],
      node_names: { steady: "Steady", bursty: "Bursty", slow: "Slow" },
      selected_items: ["bandwidth.download", "bandwidth.upload"],
      measurements: [
        {
          node_id: "steady",
          backend_id: "b1",
          item_id: "bandwidth.download",
          kind: "download",
          unit: "Mbps",
          status: "success",
          has_value: true,
          value: 200,
          stats: { peak: 220 },
        },
        {
          node_id: "steady",
          backend_id: "b1",
          item_id: "bandwidth.upload",
          kind: "upload",
          unit: "Mbps",
          status: "success",
          has_value: true,
          value: 100,
          stats: { peak: 110 },
        },
        {
          node_id: "bursty",
          backend_id: "b2",
          item_id: "bandwidth.download",
          kind: "download",
          unit: "Mbps",
          status: "success",
          has_value: true,
          value: 150,
          stats: { peak: 420 },
        },
        {
          node_id: "bursty",
          backend_id: "b2",
          item_id: "bandwidth.upload",
          kind: "upload",
          unit: "Mbps",
          status: "success",
          has_value: true,
          value: 80,
          stats: { peak: 260 },
        },
        {
          node_id: "slow",
          backend_id: "b1",
          item_id: "bandwidth.download",
          kind: "download",
          unit: "Mbps",
          status: "success",
          has_value: true,
          value: 40,
        },
      ],
    };

    const rows = buildMultiBackendComparison(
      peakCompareResult,
      ["steady", "bursty", "slow"],
      "download"
    );
    assert.equal(rows[0].bestPeakDownload, 220);
    assert.equal(rows[1].bestPeakDownload, 420);
    assert.equal(rows[1].bestPeakUpload, 260);

    // Average download puts steady (200) before bursty (150)
    assert.deepEqual(
      filterAndSortCompareRows(rows, { sortCol: "download" }).map((r) => r.nodeId),
      ["steady", "bursty", "slow"]
    );
    // Peak download puts bursty (420) before steady (220)
    assert.deepEqual(
      filterAndSortCompareRows(rows, { sortCol: "download_peak" }).map((r) => r.nodeId),
      ["bursty", "steady", "slow"]
    );
    // Peak upload puts bursty (260) before steady (110)
    assert.deepEqual(
      filterAndSortCompareRows(rows, { sortCol: "upload_peak" }).map((r) => r.nodeId),
      ["bursty", "steady", "slow"]
    );
  });
});

it("sorts missing peaks after measured peaks including zero in either direction", () => {
  for (const direction of ["download", "upload"]) {
    const order = ["missing", "measured", "zero"];
    const rows = buildMultiBackendComparison({
      backends: ["A", "B"],
      node_order: order,
      measurements: order.map((node_id, index) => ({
        node_id, backend_id: "A", item_id: "bandwidth." + direction,
        kind: "bandwidth", status: "success", unit: "Mbps", has_value: true,
        value: [300, 80, 0][index],
        samples: index === 0 ? [] : [{ offset: 1e9, value: index === 1 ? 240 : 0 }],
      })),
    }, order, "overview", false);
    const sorted = (sortDir: "asc" | "desc") => filterAndSortCompareRows(rows, {
      sortCol: direction + "_peak", sortDir,
    }).map(r => r.nodeId);
    assert.deepEqual(sorted("desc"), ["measured", "zero", "missing"]);
    assert.deepEqual(sorted("asc"), ["zero", "measured", "missing"]);
  }
});
