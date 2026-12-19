import { describe, it } from "node:test";
import assert from "node:assert/strict";
import {
  buildTopologyFlow,
  computeReportKpis,
  filterAndSortReportRows,
  findNodeBandwidthMeasurements,
  normalizeReportRows,
  resolveActiveBackendRunning,
  type ReportResultLike,
} from "./reportMetrics.ts";

const sampleResult: ReportResultLike = {
  backends: ["hk-01", "jp-01"],
  backend_states: {
    "hk-01": { state: "completed" },
    "jp-01": { state: "running" },
  },
  node_order: ["n1", "n2", "n3", "n4"],
  node_names: {
    n1: "HK-IPLC-01",
    n2: "HK-IPLC-02",
    n3: "JP-BGP-01",
    n4: "Broken-Node",
  },
  node_protocols: {
    n1: "vless",
    n2: "trojan",
    n3: "ss",
    n4: "vmess",
  },
  node_entrances: {
    n1: [{ flag: "🇨🇳", region: "广东深圳", region_en: "Shenzhen", asn: 4134, organization: "ChinaTelecom", ip: "1.1.1.1" }],
    n2: [{ flag: "🇨🇳", region: "广东深圳", region_en: "Shenzhen", asn: 4134, organization: "ChinaTelecom", ip: "1.1.1.2" }],
    n3: [{ flag: "🇨🇳", region: "广东深圳", region_en: "Shenzhen", asn: 4134, organization: "ChinaTelecom", ip: "1.1.1.3" }],
  },
  selected_items: [
    "latency.tcp",
    "bandwidth.download",
    "bandwidth.upload",
    "service.netflix",
    "topology.exit",
  ],
  measurements: [
    // n1: healthy, 35ms, 12.5 MB/s (=100 Mbps), 50 Mbps upload, netflix ok, HK exit
    { node_id: "n1", backend_id: "hk-01", item_id: "latency.tcp", kind: "latency", unit: "ms", status: "success", has_value: true, value: 35 },
    { node_id: "n1", backend_id: "hk-01", item_id: "bandwidth.download", kind: "download", unit: "B/s", status: "success", has_value: true, value: 12_500_000 },
    { node_id: "n1", backend_id: "hk-01", item_id: "bandwidth.upload", kind: "upload", unit: "Mbps", status: "success", has_value: true, value: 50 },
    { node_id: "n1", backend_id: "hk-01", item_id: "service.netflix", kind: "service", unit: "text", status: "success", has_value: false, value: 0 },
    { node_id: "n1", backend_id: "hk-01", item_id: "topology.exit", kind: "topology", unit: "text", status: "success", has_value: false, value: 0, network: { flag: "🇭🇰", region: "香港", region_en: "Hong Kong", asn: 9269, organization: "HKBN" } },

    // n2: healthy, 42ms, 220 Mbps download, same entry & same HK exit as n1
    { node_id: "n2", backend_id: "hk-01", item_id: "latency.tcp", kind: "latency", unit: "ms", status: "success", has_value: true, value: 42 },
    { node_id: "n2", backend_id: "hk-01", item_id: "bandwidth.download", kind: "download", unit: "Mbps", status: "success", has_value: true, value: 220 },
    { node_id: "n2", backend_id: "hk-01", item_id: "service.netflix", kind: "service", unit: "text", status: "partial", has_value: false, value: 0 },
    { node_id: "n2", backend_id: "hk-01", item_id: "topology.exit", kind: "topology", unit: "text", status: "success", has_value: false, value: 0, network: { flag: "🇭🇰", region: "香港", region_en: "Hong Kong", asn: 9269, organization: "HKBN" } },

    // n3: healthy, 88ms, different JP exit under same entry
    { node_id: "n3", backend_id: "hk-01", item_id: "latency.tcp", kind: "latency", unit: "ms", status: "success", has_value: true, value: 88 },
    { node_id: "n3", backend_id: "hk-01", item_id: "topology.exit", kind: "topology", unit: "text", status: "success", has_value: false, value: 0, network: { flag: "🇯🇵", region: "东京", region_en: "Tokyo", asn: 2516, organization: "KDDI" } },

    // n4: failed timeout, direct/unresolved entry with US exit
    { node_id: "n4", backend_id: "hk-01", item_id: "latency.tcp", kind: "latency", unit: "ms", status: "timeout", has_value: false, value: 0 },
    { node_id: "n4", backend_id: "hk-01", item_id: "topology.exit", kind: "topology", unit: "text", status: "success", has_value: false, value: 0, network: { flag: "🇺🇸", region: "洛杉矶", region_en: "Los Angeles", asn: 174, organization: "Cogent" } },
  ],
};

describe("normalizeReportRows & computeReportKpis", () => {
  it("normalizes terminal rows with B/s conversion, health flags, and KPI aggregates", () => {
    const rows = normalizeReportRows(sampleResult, "hk-01", false);
    assert.equal(rows.length, 4);

    assert.equal(rows[0].healthy, true);
    assert.equal(rows[0].minLatency, 35);
    assert.equal(rows[0].maxDownload, 100);
    assert.equal(rows[0].maxUpload, 50);
    assert.equal(rows[0].unlockCount, 1);

    assert.equal(rows[3].healthy, false);
    assert.equal(rows[3].hasFailure, true);

    const kpis = computeReportKpis(rows, false);
    assert.equal(kpis.total, 4);
    assert.equal(kpis.evaluated, 4);
    assert.equal(kpis.healthy, 3);
    assert.equal(kpis.issues, 1);
    assert.equal(kpis.rate, 75);
    assert.equal(kpis.fastestMs, 35);
    assert.equal(kpis.peakMbps, 220);
    assert.equal(kpis.peakUploadMbps, 50);
    assert.equal(kpis.totalUnlocks, 2);
    assert.equal(kpis.unlockedNodes, 2);
    assert.equal(kpis.hasServiceItems, true);

    const bw = findNodeBandwidthMeasurements(rows[0].measurements);
    assert.equal(bw.download?.item_id, "bandwidth.download");
    assert.equal(bw.upload?.item_id, "bandwidth.upload");
  });

  it("distinguishes queued and inProgress rows while backend is actively running", () => {
    const activeResult: ReportResultLike = {
      backends: ["jp-01"],
      backend_states: { "jp-01": { state: "running" } },
      node_order: ["a", "b", "c"],
      node_names: { a: "A", b: "B", c: "C" },
      selected_items: ["latency.tcp", "bandwidth.download"],
      measurements: [
        // a: partial items done, no failure -> inProgress (not yet counted in KPI rate)
        { node_id: "a", backend_id: "jp-01", item_id: "latency.tcp", kind: "latency", unit: "ms", status: "success", has_value: true, value: 28 },
        // b: first item already failed -> counted as issue immediately
        { node_id: "b", backend_id: "jp-01", item_id: "latency.tcp", kind: "latency", unit: "ms", status: "failed", has_value: false, value: 0 },
        // c: no measurements yet -> queued
      ],
    };

    assert.equal(resolveActiveBackendRunning(activeResult, "jp-01", true), true);
    assert.equal(resolveActiveBackendRunning(activeResult, "jp-01", false), false);

    const rows = normalizeReportRows(activeResult, "jp-01", true);
    assert.equal(rows[0].inProgress, true);
    assert.equal(rows[0].healthy, false);
    assert.equal(rows[1].hasFailure, true);
    assert.equal(rows[2].queued, true);

    const kpis = computeReportKpis(rows, true);
    assert.equal(kpis.evaluated, 1);
    assert.equal(kpis.healthy, 0);
    assert.equal(kpis.issues, 1);
    assert.equal(kpis.fastestMs, 28);
  });

  it("treats connected nodes with streaming geo-restriction or non-core unknown/unsupported as healthy while flagging core failures (R10)", () => {
    const r10Result: ReportResultLike = {
      backends: ["b1"],
      node_order: ["ok-restricted", "core-bw-restricted", "core-tcp-unknown", "core-dead", "noncore-only-unknown"],
      node_names: {
        "ok-restricted": "Connected-GeoBlocked",
        "core-bw-restricted": "Download-429",
        "core-tcp-unknown": "TCP-Unknown",
        "core-dead": "Dead-Node",
        "noncore-only-unknown": "No-Observed",
      },
      selected_items: [
        "latency.tcp",
        "bandwidth.download",
        "service.netflix",
        "network.ip_risk",
        "network.nat",
      ],
      measurements: [
        // Connected node: latency & download ok, netflix restricted, ip_risk unknown, nat unsupported -> HEALTHY
        { node_id: "ok-restricted", backend_id: "b1", item_id: "latency.tcp", kind: "latency", unit: "ms", status: "success", has_value: true, value: 45 },
        { node_id: "ok-restricted", backend_id: "b1", item_id: "bandwidth.download", kind: "download", unit: "Mbps", status: "success", has_value: true, value: 120 },
        { node_id: "ok-restricted", backend_id: "b1", item_id: "service.netflix", kind: "service", unit: "text", status: "restricted", has_value: false, value: 0 },
        { node_id: "ok-restricted", backend_id: "b1", item_id: "network.ip_risk", kind: "quality", unit: "text", status: "unknown", has_value: false, value: 0 },
        { node_id: "ok-restricted", backend_id: "b1", item_id: "network.nat", kind: "nat", unit: "text", status: "unsupported", has_value: false, value: 0 },

        // Non-service download restricted (0 bytes + 429) -> ISSUE
        { node_id: "core-bw-restricted", backend_id: "b1", item_id: "latency.tcp", kind: "latency", unit: "ms", status: "success", has_value: true, value: 50 },
        { node_id: "core-bw-restricted", backend_id: "b1", item_id: "bandwidth.download", kind: "download", unit: "Mbps", status: "restricted", has_value: false, value: 0 },

        // Core latency unknown -> ISSUE
        { node_id: "core-tcp-unknown", backend_id: "b1", item_id: "latency.tcp", kind: "latency", unit: "ms", status: "unknown", has_value: false, value: 0 },
        { node_id: "core-tcp-unknown", backend_id: "b1", item_id: "service.netflix", kind: "service", unit: "text", status: "success", has_value: false, value: 0 },

        // Core latency failed -> ISSUE
        { node_id: "core-dead", backend_id: "b1", item_id: "latency.tcp", kind: "latency", unit: "ms", status: "failed", has_value: false, value: 0 },
        { node_id: "core-dead", backend_id: "b1", item_id: "service.netflix", kind: "service", unit: "text", status: "failed", has_value: false, value: 0 },

        // Only non-core unknown (nothing observed) -> ISSUE
        { node_id: "noncore-only-unknown", backend_id: "b1", item_id: "network.ip_risk", kind: "quality", unit: "text", status: "unknown", has_value: false, value: 0 },
      ],
    };

    const rows = normalizeReportRows(r10Result, "b1", false);
    const byId = new Map(rows.map((r) => [r.nodeId, r]));

    assert.equal(byId.get("ok-restricted")?.healthy, true);
    assert.equal(byId.get("ok-restricted")?.hasFailure, false);

    assert.equal(byId.get("core-bw-restricted")?.healthy, false);
    assert.equal(byId.get("core-bw-restricted")?.hasFailure, true);

    assert.equal(byId.get("core-tcp-unknown")?.healthy, false);
    assert.equal(byId.get("core-dead")?.healthy, false);
    assert.equal(byId.get("noncore-only-unknown")?.healthy, false);

    const kpis = computeReportKpis(rows, false);
    assert.equal(kpis.healthy, 1);
    assert.equal(kpis.issues, 4);
    assert.equal(kpis.rate, 20);
  });
});

describe("filterAndSortReportRows", () => {
  it("filters by search/status and sorts by latency, download, unlocks, and name", () => {
    const rows = normalizeReportRows(sampleResult, "hk-01", false);

    const healthyOnly = filterAndSortReportRows(rows, {
      rowFilter: "healthy",
      sortCol: "download",
    });
    assert.deepEqual(
      healthyOnly.map((r) => r.nodeId),
      ["n2", "n1", "n3"]
    );

    const issuesOnly = filterAndSortReportRows(rows, { rowFilter: "issues" });
    assert.deepEqual(
      issuesOnly.map((r) => r.nodeId),
      ["n4"]
    );

    const searchProto = filterAndSortReportRows(rows, {
      search: "trojan",
      sortCol: "original",
    });
    assert.deepEqual(
      searchProto.map((r) => r.nodeId),
      ["n2"]
    );

    const byName = filterAndSortReportRows(rows, { sortCol: "name" });
    assert.equal(byName[0].nodeId, "n4"); // Broken-Node

    const byNameDesc = filterAndSortReportRows(rows, {
      sortCol: "name",
      sortDir: "desc",
    });
    assert.equal(byNameDesc[0].nodeId, "n3"); // JP-BGP-01

    const byProtocol = filterAndSortReportRows(rows, {
      sortCol: "protocol",
      sortDir: "asc",
    });
    assert.deepEqual(
      byProtocol.map((r) => r.protocol),
      ["ss", "trojan", "vless", "vmess"]
    );

    const byItemLatencyDesc = filterAndSortReportRows(rows, {
      sortCol: "item:latency.tcp",
      sortDir: "desc",
    });
    // Missing/failed n4 stays last even when descending
    assert.deepEqual(
      byItemLatencyDesc.map((r) => r.nodeId),
      ["n3", "n2", "n1", "n4"]
    );

    const byItemDownload = filterAndSortReportRows(rows, {
      sortCol: "item:bandwidth.download",
    });
    assert.equal(byItemDownload[0].nodeId, "n2"); // 220 Mbps
    assert.equal(byItemDownload[1].nodeId, "n1"); // 100 Mbps
  });

  it("extracts peak speeds and sorts by download_peak, upload_peak, and item_peak:*", () => {
    const peakResult: ReportResultLike = {
      backends: ["b1"],
      node_order: ["p1", "p2", "p3"],
      node_names: { p1: "Steady", p2: "Bursty", p3: "Failed" },
      selected_items: ["bandwidth.download", "bandwidth.upload"],
      measurements: [
        {
          node_id: "p1",
          backend_id: "b1",
          item_id: "bandwidth.download",
          kind: "download",
          unit: "Mbps",
          status: "success",
          has_value: true,
          value: 180,
          stats: { peak: 200 },
        },
        {
          node_id: "p2",
          backend_id: "b1",
          item_id: "bandwidth.download",
          kind: "download",
          unit: "Mbps",
          status: "success",
          has_value: true,
          value: 140,
          stats: { peak: 360 },
        },
        {
          node_id: "p3",
          backend_id: "b1",
          item_id: "bandwidth.download",
          kind: "download",
          unit: "Mbps",
          status: "timeout",
          has_value: false,
          value: 0,
        },
      ],
    };
    const rows = normalizeReportRows(peakResult, "b1", false);
    assert.equal(rows[0].peakDownload, 200);
    assert.equal(rows[1].peakDownload, 360);
    assert.equal(rows[2].peakDownload, 0);

    const kpis = computeReportKpis(rows, false);
    assert.equal(kpis.peakMbps, 180);
    assert.equal(kpis.peakDownloadBurstMbps, 360);

    const byPeak = filterAndSortReportRows(rows, { sortCol: "download_peak" });
    assert.deepEqual(
      byPeak.map((r) => r.nodeId),
      ["p2", "p1", "p3"]
    );

    const byItemPeak = filterAndSortReportRows(rows, {
      sortCol: "item_peak:bandwidth.download",
    });
    assert.deepEqual(
      byItemPeak.map((r) => r.nodeId),
      ["p2", "p1", "p3"]
    );
  });
});

describe("buildTopologyFlow", () => {
  it("groups shared exits under the same entry, calculates shares, and sorts direct fallback last", () => {
    const rows = normalizeReportRows(sampleResult, "hk-01", false);
    const flow = buildTopologyFlow(rows, {
      lang: "en",
      directEntryLabel: "Direct / Unresolved",
    });

    assert.equal(flow.entryCount, 2);
    assert.equal(flow.exitCount, 3);
    assert.equal(flow.nodeCount, 4);

    // Primary entry with 3 nodes comes first, fallback comes last
    const sz = flow.entries[0];
    assert.equal(sz.isDirectFallback, false);
    assert.equal(sz.region, "Shenzhen");
    assert.equal(sz.totalNodes, 3);
    assert.equal(sz.healthyCount, 3);
    assert.equal(sz.exits.length, 2);

    // HK exit merges n1 and n2 (2/3 share)
    const hkExit = sz.exits[0];
    assert.equal(hkExit.region, "Hong Kong");
    assert.deepEqual(
      hkExit.nodes.map((n) => n.nodeId),
      ["n1", "n2"]
    );
    assert.equal(hkExit.healthyCount, 2);
    assert.ok(Math.abs(hkExit.share - 2 / 3) < 0.001);

    // Fallback entry has n4 with US exit
    const direct = flow.entries[1];
    assert.equal(direct.isDirectFallback, true);
    assert.equal(direct.label, "Direct / Unresolved");
    assert.equal(direct.totalNodes, 1);
    assert.equal(direct.healthyCount, 0);
    assert.equal(direct.exits[0].region, "Los Angeles");
  });
});

it("distinguishes the highest node mean, sampled peak and missing values", () => {
  const metrics = (pairs: [number, number?][]) => {
    const measurements = pairs.map(([value, peak], i) => ({
      node_id: String(i), backend_id: "b", item_id: "bandwidth.download",
      kind: "bandwidth", status: "success", has_value: true, unit: "Mbps", value,
      samples: peak === undefined ? [] : [{ offset: 1e9, value: peak }],
    }));
    return computeReportKpis(normalizeReportRows({
      node_order: measurements.map(m => m.node_id), measurements,
    }, "b", false), false);
  };
  const mixed = metrics([[80, 240], [160, 200]]);
  assert.equal(mixed.peakMbps, 160);
  assert.equal(mixed.peakDownloadBurstMbps, 240);
  assert.equal(metrics([[0]]).hasDownload, true);
  assert.equal(metrics([[0]]).hasDownloadPeak, false);
  assert.equal(metrics([[0, 0]]).hasDownloadPeak, true);
  assert.equal(metrics([]).hasDownload, false);
});
