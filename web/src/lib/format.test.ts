import { describe, it } from "node:test";
import assert from "node:assert/strict";
import {
  bandwidthStopNote,
  buildCSV,
  buildTextSummary,
  detectInputSummary,
  formatMetricCell,
  formatMaxSamples,
  isPacketLossMeasurement,
  isRawBandwidthTelemetry,
  readableReason,
  SUPPORTED_SHARE_SCHEME_RE,
} from "./format.ts";
import { normalizeSpeedSeries } from "./speedChart.ts";
import { t } from "../i18n/index.ts";
import { normalizeReportRows } from "./reportMetrics.ts";
import { buildTaskComparison } from "./taskCompare.ts";
import type { Measurement, TaskResult } from "../types/api.ts";

describe("detectInputSummary", () => {
  it("recognizes single HTTP(S) subscription URL", () => {
    const res = detectInputSummary("https://example.com/sub?token=abc");
    assert.equal(res.isHTTPURL, true);
    assert.equal(res.unsupportedCount, 0);
    assert.deepEqual(res.unsupportedSchemes, []);
  });

  it("recognizes all backend-supported share link schemes including socks5, socks, and ssr", () => {
    const lines = [
      "ss://YWVzLTEyOC1nY206cGFzcw==@1.2.3.4:8388#SS",
      "ssr://MS4yLjMuNDo4Mzg4Om9yaWdpbjphZXMtMjU2LWNmYjpwbGFpbjpZWE5r",
      "vmess://eyJhZGQiOiIxLjIuMy40In0=",
      "vless://uuid@1.2.3.4:443#VLESS",
      "trojan://pass@1.2.3.4:443#Trojan",
      "hysteria://1.2.3.4:443#HY",
      "hysteria2://pass@1.2.3.4:443#HY2",
      "hy2://pass@1.2.3.4:443#HY2Short",
      "tuic://uuid:pass@1.2.3.4:443#TUIC",
      "socks5://user:pass@1.2.3.4:1080#S5",
      "socks://user:pass@1.2.3.4:1080#Socks",
      "anytls://pass@1.2.3.4:443#AnyTLS",
      "http://user:pass@1.2.3.4:8080#HTTP",
      "https://user:pass@1.2.3.4:8443#HTTPS",
    ];
    for (const line of lines) {
      assert.equal(SUPPORTED_SHARE_SCHEME_RE.test(line), true, `expected supported: ${line}`);
    }
    const res = detectInputSummary(lines.join("\n"));
    assert.equal(res.isHTTPURL, false);
    assert.equal(res.supportedCount, lines.length);
    assert.equal(res.approxCount, lines.length);
    assert.equal(res.unsupportedCount, 0);
    assert.deepEqual(res.unsupportedSchemes, []);
  });

  it("flags unsupported share link schemes like wireguard, wg, mieru, snell, juicity, and naive", () => {
    const res = detectInputSummary(
      [
        "wireguard://privkey@1.2.3.4:51820#WG1",
        "wg://privkey@1.2.3.4:51820#WG2",
        "mieru://user:pass@1.2.3.4:443#Mieru",
        "snell://psk@1.2.3.4:443#Snell",
        "juicity://uuid:pass@1.2.3.4:443#Juicity",
        "naive+https://user:pass@1.2.3.4:443#Naive",
      ].join("\n")
    );
    assert.equal(res.supportedCount, 0);
    assert.equal(res.approxCount, 0);
    assert.equal(res.unsupportedCount, 6);
    assert.deepEqual(res.unsupportedSchemes, [
      "wireguard",
      "wg",
      "mieru",
      "snell",
      "juicity",
      "naive+https",
    ]);
  });

  it("reports both supported and unsupported counts in mixed share links", () => {
    const res = detectInputSummary(
      [
        "socks5://u:p@1.1.1.1:1080#OK1",
        "ssr://abc123#OK2",
        "wireguard://k@1.1.1.1:51820#Bad1",
        "wireguard://k2@2.2.2.2:51820#Bad2",
      ].join("\n")
    );
    assert.equal(res.supportedCount, 2);
    assert.equal(res.approxCount, 2);
    assert.equal(res.unsupportedCount, 2);
    assert.deepEqual(res.unsupportedSchemes, ["wireguard"]);
  });

  it("recognizes Clash/Mihomo YAML and Base64 without false unsupported warnings", () => {
    const yaml = detectInputSummary("proxies:\n  - name: WG\n    type: wireguard\n    server: 1.2.3.4");
    assert.equal(yaml.approxCount, 1);
    assert.equal(yaml.unsupportedCount, 0);

    const b64 = detectInputSummary("c3M6Ly9ZV1Z6TFRFeU9DMW5ZMjA2Y0dGemN3PT1AMS4yLjMuNDo4Mzg4I1NT");
    assert.equal(b64.isHTTPURL, false);
    assert.equal(b64.unsupportedCount, 0);
  });
});

describe("formatMetricCell & buildCSV speedUnit support", () => {
  const dlMeas: Measurement = {
    task_id: "t1",
    node_id: "n1",
    backend_id: "b1",
    item_id: "bandwidth.download",
    kind: "download",
    unit: "Mbps",
    status: "success",
    has_value: true,
    value: 160,
    threads: 4,
    stats: { count: 5, min: 100, max: 240, mean: 160, peak: 240, loss_percent: 0 },
  };

  it("formats bandwidth in MB/s by default and switches cleanly to Mbps without row thread noise", () => {
    const mbs = formatMetricCell(dlMeas);
    assert.equal(mbs.text, "20.00 MB/s");
    assert.equal(mbs.badge, undefined);

    const mbps = formatMetricCell(dlMeas, { speedUnit: "Mbps" });
    assert.equal(mbps.text, "160.0 Mbps");
    assert.equal(mbps.badge, undefined);
  });

  it("grades latency and packet loss using calibrated 7-tier latency & 4-tier loss thresholds", () => {
    const mkLat = (value: number): Measurement => ({
      task_id: "t1",
      node_id: "n1",
      backend_id: "b1",
      item_id: "latency.tcp",
      kind: "latency",
      unit: "ms",
      status: "success",
      has_value: true,
      value,
    });
    assert.equal(formatMetricCell(mkLat(25)).tone, "ok");
    assert.equal(formatMetricCell(mkLat(160)).tone, "warn");
    assert.equal(formatMetricCell(mkLat(450)).tone, "bad");

    const mkLoss = (value: number): Measurement => ({
      task_id: "t1",
      node_id: "n1",
      backend_id: "b1",
      item_id: "latency.loss",
      kind: "loss",
      unit: "%",
      status: "success",
      has_value: true,
      value,
    });
    assert.equal(formatMetricCell(mkLoss(0)).tone, "ok");
    assert.equal(formatMetricCell(mkLoss(0.5)).text, "0.5%");
    assert.equal(formatMetricCell(mkLoss(0.5)).tone, "warn");
    assert.equal(formatMetricCell(mkLoss(3)).tone, "warn");
    assert.equal(formatMetricCell(mkLoss(8)).tone, "bad");
  });

  it("distinguishes packet loss from network.ip_risk percent measurements", () => {
    const lossBackend: Measurement = {
      task_id: "t1",
      node_id: "n1",
      backend_id: "b1",
      item_id: "latency.loss",
      kind: "packet_loss",
      unit: "%",
      status: "success",
      has_value: true,
      value: 8,
    };
    const ipRiskStructured: Measurement = {
      task_id: "t1",
      node_id: "n1",
      backend_id: "b1",
      item_id: "network.ip_risk",
      kind: "topology",
      unit: "%",
      status: "success",
      has_value: true,
      value: 12,
      ip_quality: {
        score: 12,
        risk_level: "low",
        ip_type: "residential",
      },
    };
    const ipRiskLegacyNumeric: Measurement = {
      task_id: "t1",
      node_id: "n1",
      backend_id: "b1",
      item_id: "network.ip_risk",
      kind: "topology",
      unit: "%",
      status: "success",
      has_value: true,
      value: 10,
    };

    assert.equal(isPacketLossMeasurement(lossBackend), true);
    assert.equal(isPacketLossMeasurement(ipRiskStructured), false);
    assert.equal(isPacketLossMeasurement(ipRiskLegacyNumeric), false);

    const riskCell = formatMetricCell(ipRiskStructured);
    assert.equal(riskCell.tone, "ok");
    assert.match(riskCell.text, /^12/);

    const legacyRiskCell = formatMetricCell(ipRiskLegacyNumeric);
    assert.equal(legacyRiskCell.tone, "ok");
    assert.equal(legacyRiskCell.text, "10");
  });

  it("exports avg and max bandwidth columns in buildCSV using selected speedUnit", () => {
    const result: TaskResult = {
      task_id: "t1",
      state: "completed",
      actor_id: "u1",
      created_at: "2026-12-18T00:00:00Z",
      node_order: ["n1"],
      node_names: { n1: "HK-01" },
      node_protocols: { n1: "vless" },
      backends: ["b1"],
      backend_names: { b1: "Local" },
      selected_items: ["bandwidth.download"],
      measurements: [dlMeas],
    };
    const averageOnly = buildCSV({
      ...result, measurements: [{ ...dlMeas, stats: undefined, samples: [] }],
    }, "Mbps");
    assert.equal(averageOnly.match(/160\.0 Mbps/g)?.length, 1);
    assert.ok(averageOnly.includes("—"));
    const csvMBs = buildCSV(result, "MB/s");
    assert.match(csvMBs, /20\.00 MB\/s/);
    assert.match(csvMBs, /30\.00 MB\/s/);

    const csvMbps = buildCSV(result, "Mbps");
    assert.match(csvMbps, /160\.0 Mbps/);
    assert.match(csvMbps, /240\.0 Mbps/);
  });
});

it("uses the selected backend and consistent health in report, summary and comparison", () => {
  const result = {
    task_id: "t1", state: "completed", actor_id: "u1", created_at: "",
    node_order: ["n"], backends: ["a", "b"], backend_names: { a: "Alpha", b: "Beta" },
    measurements: [
      { node_id: "n", backend_id: "a", kind: "service", item_id: "service.video",
        status: "restricted", unit: "", value: 0, has_value: false },
      { node_id: "n", backend_id: "b", kind: "latency", item_id: "latency.tcp",
        status: "partial", unit: "ms", value: 0, has_value: true },
    ],
  } as TaskResult;
  for (const backend of ["a", "b"]) {
    const expected = backend === "a";
    assert.equal(normalizeReportRows(result, backend, false)[0].healthy, expected);
    const text = buildTextSummary(result, 7, backend);
    assert.ok(text.includes(expected ? "Alpha" : "Beta"));
    assert.ok(text.endsWith(`${t("正常")}: ${Number(expected)} · ${t("异常")}: ${Number(!expected)}`));
    const scoped = { ...result, backends: [backend] };
    assert.equal(buildTaskComparison(scoped, scoped).summary.healthyA, Number(expected));
  }
});

it("reports the largest successful sample count separately from elapsed time", () => {
  const id = "bandwidth.download";
  const samples = [1, 2, 10].map(sec => ({ offset: sec * 1e9, value: 0 }));
  const row = (points: typeof samples, status = "success") => ({
    measurements: new Map([[id, { samples: points, status }]]),
  });
  assert.equal(normalizeSpeedSeries({ samples })?.durationSec, 10);
  const single = row([samples[0], { offset: 2e9, value: -1 }, { offset: 3e9, value: NaN }]);
  const failed = row([...samples, ...samples], "failed");
  assert.equal(formatMaxSamples([failed, row([])], id), "—");
  assert.equal(formatMaxSamples([single], id), t("最多 1 个样本"));
  assert.equal(formatMaxSamples([failed, row(samples), single], id), t("最多 {0} 个样本", 3));
});

describe("bandwidth telemetry reason filtering", () => {
  it("suppresses raw direction=... engine telemetry on successful speed measurements while preserving stop notes", () => {
    const raw =
      "direction=download unit=Mbps total_bytes=485612609 elapsed=15.001s; stopped at the duration cap";
    assert.equal(isRawBandwidthTelemetry(raw), true);
    assert.equal(bandwidthStopNote(raw), t("已达时长上限"));
    assert.equal(
      readableReason({
        task_id: "t1",
        node_id: "n1",
        backend_id: "b1",
        item_id: "bandwidth.download",
        kind: "download",
        unit: "Mbps",
        status: "success",
        has_value: true,
        value: 258,
        message: raw,
      }),
      ""
    );
    assert.equal(
      readableReason({
        task_id: "t1",
        node_id: "n1",
        backend_id: "b1",
        item_id: "bandwidth.download",
        kind: "download",
        unit: "Mbps",
        status: "failed",
        has_value: false,
        value: 0,
        message: "dial tcp timeout",
      }),
      "dial tcp timeout"
    );
  });
});
