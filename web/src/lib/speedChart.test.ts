import { describe, it } from "node:test";
import assert from "node:assert/strict";
import {
  buildSvgPath,
  computeChartBounds,
  normalizeSpeedSeries,
} from "./speedChart.ts";

describe("normalizeSpeedSeries", () => {
  it("returns null when samples are missing or fewer than 2 valid points", () => {
    assert.equal(normalizeSpeedSeries(null), null);
    assert.equal(normalizeSpeedSeries({ samples: [] }), null);
    assert.equal(
      normalizeSpeedSeries({ samples: [{ offset: 1e9, value: 50 }] }),
      null
    );
    assert.equal(
      normalizeSpeedSeries({
        samples: [
          { offset: 1e9, value: Number.NaN },
          { offset: 2e9, value: 40 },
        ],
      }),
      null
    );
  });

  it("returns null for failed, restricted, timeout, or has_value=false measurements even with >= 2 samples", () => {
    const samples = [
      { offset: 1_000_000_000, value: 25 },
      { offset: 2_000_000_000, value: 30 },
    ];
    for (const status of ["failed", "timeout", "restricted", "unsupported", "skipped", "unknown"]) {
      assert.equal(
        normalizeSpeedSeries({
          status,
          unit: "Mbps",
          has_value: false,
          value: 0,
          samples,
          stats: { mean: 27.5, peak: 30 },
        }),
        null,
        `status=${status} should return null`
      );
      assert.equal(
        normalizeSpeedSeries({
          status,
          unit: "Mbps",
          has_value: true,
          value: 27.5,
          samples,
        }),
        null,
        `status=${status} even with has_value=true should return null`
      );
    }
    assert.equal(
      normalizeSpeedSeries({
        status: "success",
        unit: "Mbps",
        has_value: false,
        value: 0,
        samples,
      }),
      null
    );
  });

  it("converts Go nanosecond offsets to seconds and preserves avg/peak/stddev/threads", () => {
    const series = normalizeSpeedSeries({
      unit: "Mbps",
      has_value: true,
      value: 120.5,
      threads: 4,
      payload_bytes: 52428800,
      samples: [
        { offset: 2_000_000_000, value: 140 },
        { offset: 1_000_000_000, value: 95 },
        { offset: 3_000_000_000, value: 126.5 },
      ],
      stats: { peak: 140, stddev: 18.4, mean: 120.5 },
    });
    assert.ok(series);
    assert.deepEqual(series.points, [
      { sec: 1, mbps: 95 },
      { sec: 2, mbps: 140 },
      { sec: 3, mbps: 126.5 },
    ]);
    assert.equal(series.avgMbps, 120.5);
    assert.equal(series.peakMbps, 140);
    assert.equal(series.stddevMbps, 18.4);
    assert.equal(series.threads, 4);
    assert.equal(series.payloadBytes, 52428800);
  });

  it("converts B/s unit to Mbps accurately", () => {
    const series = normalizeSpeedSeries({
      unit: "B/s",
      has_value: true,
      value: 12_500_000, // 100 Mbps
      samples: [
        { offset: 1_000_000_000, value: 10_000_000 }, // 80 Mbps
        { offset: 2_000_000_000, value: 15_000_000 }, // 120 Mbps
      ],
    });
    assert.ok(series);
    assert.equal(series.avgMbps, 100);
    assert.equal(series.points[0].mbps, 80);
    assert.equal(series.points[1].mbps, 120);
  });
});

describe("computeChartBounds & buildSvgPath", () => {
  it("produces finite SVG coordinates without NaN even for all-zero samples", () => {
    const zeroSeries = normalizeSpeedSeries({
      unit: "Mbps",
      has_value: true,
      value: 0,
      samples: [
        { offset: 1_000_000_000, value: 0 },
        { offset: 2_000_000_000, value: 0 },
      ],
    });
    assert.ok(zeroSeries);
    const bounds = computeChartBounds([zeroSeries]);
    assert.ok(bounds.maxMbps >= 1);
    const built = buildSvgPath(zeroSeries.points, bounds, {
      x: 40,
      y: 12,
      width: 300,
      height: 100,
    });
    assert.equal(built.coords.length, 2);
    assert.ok(!built.linePath.includes("NaN"));
    assert.ok(!built.areaPath.includes("NaN"));
    assert.equal(built.coords[0].x, 40);
    assert.equal(built.coords[1].x, 340);
  });
});
