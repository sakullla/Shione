// Pure speed unit conversion, formatting, 7/9-tier heatmap color grading, peak
// extraction, and 0/1/N per-second sample normalization shared across Web UI,
// Mini App, and SharePage.
// Zero app imports so `node --test src/lib/*.test.ts` runs it directly.

import {
  DEFAULT_DARK_COLOR_SCALES,
  DEFAULT_LIGHT_COLOR_SCALES,
  DEFAULT_SPEED_THRESHOLDS_7,
  DEFAULT_SPEED_THRESHOLDS_9,
  speedBucket,
} from "./colorScales.ts";

export type SpeedUnit = "MB/s" | "Mbps";

export const DEFAULT_SPEED_UNIT: SpeedUnit = "MB/s";

/**
 * Default 7-tier standard speed thresholds in internal Mbps, matching
 * internal/report/color_scales.go (`[8, 40, 80, 200, 400, 800]` Mbps =
 * `[1, 5, 10, 25, 50, 100]` MB/s).
 */
export const DEFAULT_SPEED_THRESHOLDS_MBPS = DEFAULT_SPEED_THRESHOLDS_7;

/**
 * Fine 9-tier speed thresholds in internal Mbps, matching
 * internal/report/color_scales.go (`[8, 16, 40, 80, 200, 400, 800, 1600]` Mbps
 * = `[1, 2, 5, 10, 25, 50, 100, 200]` MB/s).
 */
export const DEFAULT_SPEED_THRESHOLDS_9_MBPS = DEFAULT_SPEED_THRESHOLDS_9;

export type SpeedHeatTier = 0 | 1 | 2 | 3 | 4 | 5 | 6;

export interface SpeedHeatTone {
  tier: SpeedHeatTier;
  cssVarPrefix: `--heat-s${SpeedHeatTier}`;
  lightBg: string;
  lightFg: string;
  lightBar: string;
  lightBarTop: string;
  darkBg: string;
  darkFg: string;
  darkBar: string;
  darkBarTop: string;
}

/**
 * Calibrated 7-tier Tidal cool jewel speed palette aligned 1:1 with
 * internal/report/color_scales.go (slate mist -> mint -> emerald teal ->
 * tidal cyan -> sky blue -> royal indigo -> starlight violet).
 */
export const SPEED_HEAT_TONES: readonly SpeedHeatTone[] =
  DEFAULT_LIGHT_COLOR_SCALES.speedCells.map((light, idx) => {
    const dark = DEFAULT_DARK_COLOR_SCALES.speedCells[idx];
    const tier = idx as SpeedHeatTier;
    return {
      tier,
      cssVarPrefix: `--heat-s${tier}`,
      lightBg: light.bg,
      lightFg: light.fg,
      lightBar: light.bar,
      lightBarTop: light.barTop,
      darkBg: dark.bg,
      darkFg: dark.fg,
      darkBar: dark.bar,
      darkBarTop: dark.barTop,
    };
  });

export interface SpeedSampleRaw {
  offset: number;
  value: number;
}

export interface SpeedSampleMeasurementLike {
  status?: string;
  unit?: string;
  has_value?: boolean;
  value?: number;
  samples?: readonly SpeedSampleRaw[] | null;
  stats?: {
    count?: number;
    min?: number;
    max?: number;
    mean?: number;
    total?: number;
    stddev?: number;
    peak?: number;
  } | null;
}

export interface SpeedSamplePoint {
  sec: number;
  mbps: number;
}

export type SpeedSparkKind = "status" | "zero" | "flat" | "bars";

export interface NormalizedSpeedSparkData {
  kind: SpeedSparkKind;
  status: string;
  points: SpeedSamplePoint[];
  avgMbps: number;
  peakMbps: number;
  scaleMaxMbps: number;
}

/**
 * normalizeSpeedUnit normalizes any user/stored speed unit string into
 * canonical "MB/s" (default) or "Mbps".
 */
export function normalizeSpeedUnit(raw?: string | null): SpeedUnit {
  if (String(raw || "").trim().toLowerCase() === "mbps") {
    return "Mbps";
  }
  return "MB/s";
}

/**
 * rawValueToMbps converts a raw measurement value in "Mbps" or "B/s" into
 * internal Mbps, clamping invalid or negative values safely to 0.
 */
export function rawValueToMbps(val: number, unit?: string): number {
  if (!Number.isFinite(val) || val <= 0) return 0;
  if (unit === "B/s") return (val * 8) / 1_000_000;
  return val;
}

/**
 * mbpsToDisplayValue converts internal Mbps into the chosen display unit using
 * the canonical 1 MB/s = 8 Mbps relation.
 */
export function mbpsToDisplayValue(
  mbps: number,
  unit: SpeedUnit = DEFAULT_SPEED_UNIT
): number {
  if (!Number.isFinite(mbps) || mbps <= 0) return 0;
  return normalizeSpeedUnit(unit) === "MB/s" ? mbps / 8 : mbps;
}

/**
 * displayValueToMbps converts a display speed value in "MB/s" or "Mbps" into
 * internal Mbps using the canonical 1 MB/s = 8 Mbps relation.
 */
export function displayValueToMbps(
  val: number,
  unit: SpeedUnit = DEFAULT_SPEED_UNIT
): number {
  if (!Number.isFinite(val) || val <= 0) return 0;
  return normalizeSpeedUnit(unit) === "MB/s" ? val * 8 : val;
}

/**
 * formatThresholdNumber formats a threshold value cleanly without trailing
 * decimals for whole integers (e.g. 1, 5, 10, 25, 50, 100).
 */
export function formatThresholdNumber(val: number): string {
  if (!Number.isFinite(val)) return "";
  if (Number.isInteger(val)) return String(val);
  return String(Number(val.toFixed(2)));
}

/**
 * formatSpeedNumber formats an internal Mbps value into the numeric part for
 * the requested display unit, matching internal/report/speed_series.go.
 */
export function formatSpeedNumber(
  mbps: number,
  unit: SpeedUnit = DEFAULT_SPEED_UNIT
): string {
  const u = normalizeSpeedUnit(unit);
  const v = mbpsToDisplayValue(mbps, u);
  if (u === "MB/s") {
    return v >= 1000 ? v.toFixed(0) : v.toFixed(2);
  }
  return v >= 100 ? v.toFixed(1) : v.toFixed(2);
}

/**
 * formatSpeedCompactNumber formats an internal Mbps value into a compact
 * numeric string suitable for tight KPI tiles, pills, and axis labels.
 */
export function formatSpeedCompactNumber(
  mbps: number,
  unit: SpeedUnit = DEFAULT_SPEED_UNIT
): string {
  const u = normalizeSpeedUnit(unit);
  const v = mbpsToDisplayValue(mbps, u);
  if (u === "MB/s") {
    if (v >= 1000) return v.toFixed(0);
    if (v >= 100) return v.toFixed(1);
    return v.toFixed(2);
  }
  return v >= 100 ? v.toFixed(0) : v.toFixed(1);
}

export function formatSpeed(
  mbps: number,
  unit: SpeedUnit = DEFAULT_SPEED_UNIT
): string {
  const u = normalizeSpeedUnit(unit);
  return `${formatSpeedNumber(mbps, u)} ${u}`;
}

export function formatSpeedCompact(
  mbps: number,
  unit: SpeedUnit = DEFAULT_SPEED_UNIT
): string {
  const u = normalizeSpeedUnit(unit);
  return `${formatSpeedCompactNumber(mbps, u)} ${u}`;
}

export function formatSpeedDelta(
  mbps: number,
  unit: SpeedUnit = DEFAULT_SPEED_UNIT
): string {
  const u = normalizeSpeedUnit(unit);
  const v = mbpsToDisplayValue(mbps, u);
  if (u === "MB/s") {
    return v >= 100 ? `±${v.toFixed(1)} ${u}` : `±${v.toFixed(2)} ${u}`;
  }
  return `±${v.toFixed(1)} ${u}`;
}

/**
 * speedHeatTier maps an internal Mbps speed to a 0..6 heatmap bucket index
 * aligned with internal/report/color_scales.go 7-tier standard thresholds.
 */
export function speedHeatTier(
  mbps: number,
  thresholds: readonly number[] = DEFAULT_SPEED_THRESHOLDS_MBPS
): SpeedHeatTier {
  const th =
    thresholds.length >= 2 ? thresholds : DEFAULT_SPEED_THRESHOLDS_MBPS;
  const bucket = speedBucket(mbps, th);
  const totalBuckets = th.length + 1;
  if (totalBuckets === 7) {
    return Math.max(0, Math.min(6, bucket)) as SpeedHeatTier;
  }
  const scaled = Math.round((bucket / Math.max(1, totalBuckets - 1)) * 6);
  return Math.max(0, Math.min(6, scaled)) as SpeedHeatTier;
}

export function getSpeedHeatTone(
  mbps: number,
  thresholds: readonly number[] = DEFAULT_SPEED_THRESHOLDS_MBPS
): SpeedHeatTone {
  return SPEED_HEAT_TONES[speedHeatTier(mbps, thresholds)];
}

/**
 * extractAvgSpeedMbps extracts the average speed in internal Mbps for a
 * successful bandwidth measurement.
 */
export function extractAvgSpeedMbps(
  m?: SpeedSampleMeasurementLike | null
): number | null {
  if (!m || m.status !== "success") return null;
  if (m.has_value && typeof m.value === "number" && Number.isFinite(m.value)) {
    return rawValueToMbps(m.value, m.unit);
  }
  if (
    m.stats &&
    typeof m.stats.mean === "number" &&
    Number.isFinite(m.stats.mean)
  ) {
    return rawValueToMbps(m.stats.mean, m.unit);
  }
  return null;
}

/**
 * extractPeakSpeedMbps extracts the peak bandwidth speed (in internal Mbps)
 * following the canonical priority matching internal/report/speed_series.go:
 * Stats.Peak (>0) -> Stats.Max (>0) -> max(Samples) (>0) -> Value.
 */
export function extractPeakSpeedMbps(
  m?: SpeedSampleMeasurementLike | null
): number | null {
  if (!m || m.status !== "success") return null;
  if (m.stats) {
    if (
      typeof m.stats.peak === "number" &&
      Number.isFinite(m.stats.peak) &&
      m.stats.peak > 0
    ) {
      return rawValueToMbps(m.stats.peak, m.unit);
    }
    if (
      typeof m.stats.max === "number" &&
      Number.isFinite(m.stats.max) &&
      m.stats.max > 0
    ) {
      return rawValueToMbps(m.stats.max, m.unit);
    }
  }
  let samplePeak = 0;
  if (Array.isArray(m.samples)) {
    for (const s of m.samples) {
      if (!s || typeof s.value !== "number" || !Number.isFinite(s.value)) {
        continue;
      }
      const mbps = rawValueToMbps(s.value, m.unit);
      if (mbps > samplePeak) samplePeak = mbps;
    }
  }
  if (samplePeak > 0) return samplePeak;
  if (m.has_value && typeof m.value === "number" && Number.isFinite(m.value)) {
    return rawValueToMbps(m.value, m.unit);
  }
  if (Array.isArray(m.samples) && m.samples.length > 0) {
    return 0;
  }
  return null;
}

function sampleOffsetToSec(offset: number, fallbackIdx: number): number {
  if (!Number.isFinite(offset) || offset < 0) return fallbackIdx + 1;
  if (offset >= 1_000_000) {
    return Number((offset / 1_000_000_000).toFixed(2));
  }
  return Number(offset.toFixed(2));
}

/**
 * downsampleSpeedPoints aggregates very long sample arrays into at most
 * maxBars buckets using bucket averages while preserving zero-only drop intervals.
 */
export function downsampleSpeedPoints(
  points: readonly SpeedSamplePoint[],
  maxBars: number
): SpeedSamplePoint[] {
  if (maxBars <= 0 || points.length <= maxBars) {
    return points.slice();
  }
  const n = points.length;
  const out: SpeedSamplePoint[] = [];
  for (let i = 0; i < maxBars; i++) {
    const start = Math.floor((i * n) / maxBars);
    let end = Math.floor(((i + 1) * n) / maxBars);
    if (end <= start) end = start + 1;
    if (end > n) end = n;
    let sum = 0;
    let secSum = 0;
    const count = end - start;
    for (let j = start; j < end; j++) {
      sum += points[j].mbps;
      secSum += points[j].sec;
    }
    out.push({
      sec: Number((secSum / count).toFixed(1)),
      mbps: sum / count,
    });
  }
  return out;
}

/**
 * normalizeSpeedSparkData deterministically normalizes 0/1/N bandwidth samples
 * and failure/zero edge cases for inline table sparkbars and mobile mini-bars.
 */
export function normalizeSpeedSparkData(
  m?: SpeedSampleMeasurementLike | null,
  maxBars = 36
): NormalizedSpeedSparkData {
  if (!m) {
    return {
      kind: "status",
      status: "missing",
      points: [],
      avgMbps: 0,
      peakMbps: 0,
      scaleMaxMbps: 0,
    };
  }
  if (m.status !== "success") {
    return {
      kind: "status",
      status: m.status || "unknown",
      points: [],
      avgMbps: 0,
      peakMbps: 0,
      scaleMaxMbps: 0,
    };
  }

  const rawPoints: SpeedSamplePoint[] = [];
  if (Array.isArray(m.samples)) {
    for (let i = 0; i < m.samples.length; i++) {
      const s = m.samples[i];
      if (!s || typeof s.value !== "number" || !Number.isFinite(s.value)) {
        continue;
      }
      rawPoints.push({
        sec: sampleOffsetToSec(s.offset, i),
        mbps: rawValueToMbps(s.value, m.unit),
      });
    }
  }
  if (rawPoints.length >= 2) {
    rawPoints.sort((a, b) => a.sec - b.sec);
  }

  const avgMbps = extractAvgSpeedMbps(m) ?? 0;
  let samplePeak = 0;
  for (const p of rawPoints) {
    if (p.mbps > samplePeak) samplePeak = p.mbps;
  }
  const peakMbps = extractPeakSpeedMbps(m) ?? Math.max(samplePeak, avgMbps);

  // Edge Case 1: All-zero speed (0 avg and all 0 samples) -> quiet zero baseline.
  if (avgMbps <= 0 && samplePeak <= 0 && peakMbps <= 0) {
    return {
      kind: "zero",
      status: "success",
      points: rawPoints,
      avgMbps: 0,
      peakMbps: 0,
      scaleMaxMbps: 0,
    };
  }

  // Edge Case 2: 0 or 1 sample with positive speed -> full-width smooth color ribbon.
  if (rawPoints.length <= 1) {
    const eff =
      rawPoints.length === 1 && rawPoints[0].mbps > 0
        ? rawPoints[0].mbps
        : avgMbps > 0
          ? avgMbps
          : peakMbps;
    const flatPoint: SpeedSamplePoint =
      rawPoints.length === 1
        ? { sec: rawPoints[0].sec, mbps: eff }
        : { sec: 1, mbps: eff };
    const effectivePeak = Math.max(peakMbps, eff);
    return {
      kind: "flat",
      status: "success",
      points: [flatPoint],
      avgMbps: avgMbps > 0 ? avgMbps : eff,
      peakMbps: effectivePeak,
      scaleMaxMbps: Math.max(effectivePeak, 1e-6),
    };
  }

  // Multi-sample heatmap bar series (N >= 2).
  const bars = downsampleSpeedPoints(rawPoints, maxBars);
  const scaleMaxMbps = Math.max(samplePeak, avgMbps, 1e-6);
  return {
    kind: "bars",
    status: "success",
    points: bars,
    avgMbps,
    peakMbps: Math.max(peakMbps, samplePeak),
    scaleMaxMbps,
  };
}
