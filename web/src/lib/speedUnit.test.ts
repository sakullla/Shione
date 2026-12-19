import { describe, it } from "node:test";
import assert from "node:assert/strict";
import {
  DEFAULT_SPEED_UNIT,
  displayValueToMbps,
  downsampleSpeedPoints,
  extractAvgSpeedMbps,
  extractPeakSpeedMbps,
  formatSpeed,
  formatSpeedCompact,
  formatSpeedDelta,
  formatSpeedNumber,
  formatThresholdNumber,
  getSpeedHeatTone,
  mbpsToDisplayValue,
  normalizeSpeedSparkData,
  normalizeSpeedUnit,
  rawValueToMbps,
  speedHeatTier,
} from "./speedUnit.ts";

describe("speedUnit normalization, conversion, and formatting", () => {
  it("normalizes speed units case-insensitively with MB/s default", () => {
    assert.equal(DEFAULT_SPEED_UNIT, "MB/s");
    assert.equal(normalizeSpeedUnit(""), "MB/s");
    assert.equal(normalizeSpeedUnit(null), "MB/s");
    assert.equal(normalizeSpeedUnit("mb/s"), "MB/s");
    assert.equal(normalizeSpeedUnit("MB/s"), "MB/s");
    assert.equal(normalizeSpeedUnit("mbps"), "Mbps");
    assert.equal(normalizeSpeedUnit(" Mbps "), "Mbps");
    assert.equal(normalizeSpeedUnit("unknown"), "MB/s");
  });

  it("converts Mbps <-> MB/s using canonical 1 MB/s = 8 Mbps", () => {
    assert.equal(mbpsToDisplayValue(80, "MB/s"), 10);
    assert.equal(mbpsToDisplayValue(80, "Mbps"), 80);
    assert.equal(mbpsToDisplayValue(-5, "MB/s"), 0);
    assert.equal(mbpsToDisplayValue(Number.NaN, "Mbps"), 0);
    assert.equal(displayValueToMbps(10, "MB/s"), 80);
    assert.equal(displayValueToMbps(80, "Mbps"), 80);
    assert.equal(displayValueToMbps(-1, "MB/s"), 0);
    assert.equal(formatThresholdNumber(25), "25");
    assert.equal(formatThresholdNumber(12.5), "12.5");
    assert.equal(rawValueToMbps(12_500_000, "B/s"), 100);
    assert.equal(rawValueToMbps(100, "Mbps"), 100);
  });

  it("formats speed values and deltas matching Go renderer precision", () => {
    assert.equal(formatSpeed(1032.48, "MB/s"), "129.06 MB/s");
    assert.equal(formatSpeed(99.2, "MB/s"), "12.40 MB/s");
    assert.equal(formatSpeed(8800, "MB/s"), "1100 MB/s");
    assert.equal(formatSpeed(486.2, "Mbps"), "486.2 Mbps");
    assert.equal(formatSpeed(35.79, "Mbps"), "35.79 Mbps");
    assert.equal(formatSpeedNumber(80, "MB/s"), "10.00");
    assert.equal(formatSpeedCompact(1000, "MB/s"), "125.0 MB/s");
    assert.equal(formatSpeedCompact(1000, "Mbps"), "1000 Mbps");
    assert.equal(formatSpeedDelta(16, "MB/s"), "±2.00 MB/s");
    assert.equal(formatSpeedDelta(16, "Mbps"), "±16.0 Mbps");
  });

  it("assigns 7-tier Tidal heatmap tiers consistently with Go thresholds", () => {
    assert.equal(speedHeatTier(0), 0);
    assert.equal(speedHeatTier(7.99), 0);
    assert.equal(speedHeatTier(8), 1);
    assert.equal(speedHeatTier(40), 2);
    assert.equal(speedHeatTier(80), 3);
    assert.equal(speedHeatTier(200), 4);
    assert.equal(speedHeatTier(400), 5);
    assert.equal(speedHeatTier(800), 6);
    assert.equal(speedHeatTier(1600), 6);

    const tone = getSpeedHeatTone(900);
    assert.equal(tone.tier, 6);
    assert.equal(tone.cssVarPrefix, "--heat-s6");
    assert.equal(tone.lightFg, "#532385");
    assert.equal(tone.darkFg, "#D1B3FF");
  });
});

describe("extractPeakSpeedMbps & extractAvgSpeedMbps", () => {
  it("follows Stats.Peak -> Stats.Max -> max(Samples) -> Value priority", () => {
    assert.equal(
      extractPeakSpeedMbps({
        status: "success",
        unit: "Mbps",
        has_value: true,
        value: 100,
        stats: { peak: 220, max: 180 },
        samples: [{ offset: 1e9, value: 150 }],
      }),
      220
    );
    assert.equal(
      extractPeakSpeedMbps({
        status: "success",
        unit: "Mbps",
        has_value: true,
        value: 100,
        stats: { peak: 0, max: 180 },
        samples: [{ offset: 1e9, value: 150 }],
      }),
      180
    );
    assert.equal(
      extractPeakSpeedMbps({
        status: "success",
        unit: "Mbps",
        has_value: true,
        value: 100,
        samples: [
          { offset: 1e9, value: 90 },
          { offset: 2e9, value: 165 },
        ],
      }),
      165
    );
    assert.equal(
      extractPeakSpeedMbps({
        status: "success",
        unit: "B/s",
        has_value: true,
        value: 12_500_000,
      }),
      100
    );
    assert.equal(
      extractPeakSpeedMbps({
        status: "timeout",
        unit: "Mbps",
        has_value: true,
        value: 100,
        stats: { peak: 200 },
      }),
      null
    );
    assert.equal(
      extractAvgSpeedMbps({
        status: "success",
        unit: "Mbps",
        has_value: true,
        value: 88.5,
      }),
      88.5
    );
  });
});

describe("normalizeSpeedSparkData 0/1/N and failure degradation", () => {
  it("handles missing and non-success states without fake bars", () => {
    const missing = normalizeSpeedSparkData(null);
    assert.equal(missing.kind, "status");
    assert.equal(missing.status, "missing");

    for (const status of ["failed", "timeout", "restricted", "unsupported", "skipped"]) {
      const res = normalizeSpeedSparkData({
        status,
        unit: "Mbps",
        has_value: false,
        value: 0,
        samples: [
          { offset: 1e9, value: 50 },
          { offset: 2e9, value: 60 },
        ],
      });
      assert.equal(res.kind, "status");
      assert.equal(res.status, status);
      assert.equal(res.points.length, 0);
    }
  });

  it("handles all-zero speed cleanly", () => {
    const res = normalizeSpeedSparkData({
      status: "success",
      unit: "Mbps",
      has_value: true,
      value: 0,
      samples: [
        { offset: 1e9, value: 0 },
        { offset: 2e9, value: 0 },
      ],
    });
    assert.equal(res.kind, "zero");
    assert.equal(res.avgMbps, 0);
    assert.equal(res.peakMbps, 0);
  });

  it("degrades 0-sample and 1-sample positive records to flat color ribbon", () => {
    const zeroSamples = normalizeSpeedSparkData({
      status: "success",
      unit: "Mbps",
      has_value: true,
      value: 120,
      samples: [],
    });
    assert.equal(zeroSamples.kind, "flat");
    assert.equal(zeroSamples.points.length, 1);
    assert.equal(zeroSamples.points[0].mbps, 120);

    const oneSample = normalizeSpeedSparkData({
      status: "success",
      unit: "Mbps",
      has_value: true,
      value: 95,
      samples: [{ offset: 1_000_000_000, value: 110 }],
    });
    assert.equal(oneSample.kind, "flat");
    assert.equal(oneSample.points.length, 1);
    assert.equal(oneSample.points[0].mbps, 110);
    assert.equal(oneSample.peakMbps, 110);
  });

  it("preserves zero-drop intervals and downsamples long N-sample series", () => {
    const withDrop = normalizeSpeedSparkData({
      status: "success",
      unit: "Mbps",
      has_value: true,
      value: 100,
      samples: [
        { offset: 1e9, value: 150 },
        { offset: 2e9, value: 0 },
        { offset: 3e9, value: 150 },
      ],
    });
    assert.equal(withDrop.kind, "bars");
    assert.deepEqual(
      withDrop.points.map((p) => p.mbps),
      [150, 0, 150]
    );
    assert.equal(withDrop.scaleMaxMbps, 150);

    const longPoints = Array.from({ length: 60 }, (_, i) => ({
      sec: i + 1,
      mbps: i >= 20 && i < 30 ? 0 : 200,
    }));
    const down = downsampleSpeedPoints(longPoints, 12);
    assert.equal(down.length, 12);
    assert.equal(down[4].mbps, 0); // zero interval preserved
  });
});
