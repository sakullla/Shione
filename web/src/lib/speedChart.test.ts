import { describe, it } from "node:test";
import assert from "node:assert/strict";
import {
  buildSvgPath,
  computeChartBounds,
  computeSeriesBarGeometry,
  formatSpeedAxisTick,
  normalizeSpeedSeries,
} from "./speedChart.ts";

describe("normalizeSpeedSeries", () => {
  it("returns null when samples are missing or have zero valid points", () => {
    assert.equal(normalizeSpeedSeries(null), null);
    assert.equal(normalizeSpeedSeries({ samples: [] }), null);
    assert.equal(
      normalizeSpeedSeries({
        samples: [{ offset: 1e9, value: Number.NaN }],
      }),
      null
    );
  });

  it("supports 1-point series with minMbps, durationSec, and a marker without a line", () => {
    const one = normalizeSpeedSeries({
      status: "success",
      unit: "Mbps",
      has_value: true,
      value: 80,
      samples: [{ offset: 1_000_000_000, value: 80 }],
    });
    assert.ok(one);
    assert.equal(one.points.length, 1);
    assert.equal(one.avgMbps, 80);
    assert.equal(one.peakMbps, 80);
    assert.equal(one.minMbps, 80);
    assert.equal(one.durationSec, 1);

    const boundsMBs = computeChartBounds([one], "MB/s");
    assert.ok(boundsMBs.maxMbps >= 80);
    assert.equal(boundsMBs.minSec, 0);
    assert.equal(boundsMBs.maxSec, 1);

    const built = buildSvgPath(one.points, boundsMBs, {
      x: 40,
      y: 12,
      width: 300,
      height: 100,
    });
    assert.equal(built.coords.length, 1);
    assert.equal(built.linePath + built.splinePath + built.areaPath + built.splineAreaPath, "");
    assert.ok(!built.linePath.includes("NaN"));
    assert.ok(!built.splinePath.includes("NaN"));
    assert.ok(!built.areaPath.includes("NaN"));

    // Also filters NaN out when 1 valid sample remains
    const filteredOne = normalizeSpeedSeries({
      status: "success",
      unit: "Mbps",
      has_value: true,
      value: 40,
      samples: [
        { offset: 1e9, value: Number.NaN },
        { offset: 2e9, value: 40 },
      ],
    });
    assert.ok(filteredOne);
    assert.equal(filteredOne.points.length, 1);
    assert.equal(filteredOne.minMbps, 40);
    assert.equal(filteredOne.durationSec, 2);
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
    assert.equal(series.minMbps, 95);
    assert.equal(series.durationSec, 3);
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

it("leaves a gap across missing samples for both line and fill", () => {
  const series = normalizeSpeedSeries({
    status: "success", unit: "Mbps",
    samples: [1, 2, 5, 6].map(sec => ({ offset: sec * 1e9, value: 80 })),
  });
  assert.ok(series);
  const paths = buildSvgPath(series.points, computeChartBounds([series], "Mbps"),
    { x: 0, y: 0, width: 300, height: 100 });
  for (const path of [paths.linePath, paths.splinePath, paths.areaPath, paths.splineAreaPath]) {
    assert.equal(path.match(/M/g)?.length, 2);
  }
});

describe("non-overlapping bar geometry, monotone spline, and axis ticks", () => {
  it("prevents adjacent bars from overlapping on trailing partial-second intervals (e.g. 11s -> 11.4s)", () => {
    const pts = [
      { sec: 1, mbps: 80 },
      { sec: 2, mbps: 120 },
      { sec: 10, mbps: 600 },
      { sec: 11, mbps: 620 },
      { sec: 11.4, mbps: 814 },
    ];
    const plot = { x: 46, width: 360 };
    const xForSec = (sec: number) => plot.x + ((sec - 1) / 14) * plot.width;
    for (const slot of ["full", "left", "right"] as const) {
      const bars = computeSeriesBarGeometry(pts, xForSec, plot, slot);
      assert.equal(bars.length, pts.length);
      for (let i = 1; i < bars.length; i++) {
        const prevRight = bars[i - 1].x + bars[i - 1].width;
        assert.ok(
          prevRight <= bars[i].x + 0.01,
          `slot=${slot}: bar ${i - 1} right (${prevRight}) overlapped bar ${i} x (${bars[i].x})`
        );
      }
    }
  });

  it("keeps monotone spline control points bounded without vertical overshoot or backward loops", () => {
    const pts = [
      { sec: 8, mbps: 0 },
      { sec: 9, mbps: 550 },
      { sec: 10, mbps: 700 },
      { sec: 11, mbps: 620 },
      { sec: 11.4, mbps: 814 },
    ];
    const bounds = computeChartBounds(
      [
        {
          points: pts,
          avgMbps: 380,
          peakMbps: 814,
          minMbps: 0,
          stddevMbps: null,
          durationSec: 11.4,
          threads: 1,
          payloadBytes: 0,
        },
      ],
      "MB/s"
    );
    const built = buildSvgPath(pts, bounds, { x: 46, y: 14, width: 360, height: 116 });
    const segments = Array.from(built.splinePath.matchAll(/C([\d.]+),([\d.]+) ([\d.]+),([\d.]+) ([\d.]+),([\d.]+)/g));
    assert.ok(segments.length >= 2);
    for (let i = 0; i < segments.length; i++) {
      const [, cp1xS, cp1yS, cp2xS, cp2yS, x2S, y2S] = segments[i];
      const p1 = built.coords[i];
      const p2 = built.coords[i + 1];
      const cp1x = Number(cp1xS), cp1y = Number(cp1yS);
      const cp2x = Number(cp2xS), cp2y = Number(cp2yS);
      assert.ok(cp1x >= p1.x - 0.01 && cp1x <= p2.x + 0.01);
      assert.ok(cp2x >= p1.x - 0.01 && cp2x <= p2.x + 0.01);
      const loY = Math.min(p1.y, p2.y) - 0.02;
      const hiY = Math.max(p1.y, p2.y) + 0.02;
      assert.ok(cp1y >= loY && cp1y <= hiY, `cp1y ${cp1y} outside [${loY}, ${hiY}]`);
      assert.ok(cp2y >= loY && cp2y <= hiY, `cp2y ${cp2y} outside [${loY}, ${hiY}]`);
      assert.equal(Number(x2S), p2.x);
      assert.equal(Number(y2S), p2.y);
    }
  });

  it("formats speed chart Y-axis ticks uniformly without mixed decimal precision", () => {
    assert.equal(formatSpeedAxisTick(0, "MB/s"), "0");
    assert.equal(formatSpeedAxisTick(480, "MB/s"), "60");
    assert.equal(formatSpeedAxisTick(960, "MB/s"), "120");
    assert.equal(formatSpeedAxisTick(12, "MB/s"), "1.5");
  });
});
