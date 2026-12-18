// Pure speed unit conversion, formatting, 6-tier heatmap color grading, peak
// extraction, and 0/1/N per-second sample normalization shared across Web UI,
// Mini App, and SharePage.
// Zero app imports so `node --test src/lib/*.test.ts` runs it directly.

export type SpeedUnit = "MB/s" | "Mbps";

export const DEFAULT_SPEED_UNIT: SpeedUnit = "MB/s";

/**
 * Default 6-tier speed heatmap thresholds in internal Mbps, matching
 * internal/report/theme.go (`[10, 50, 150, 300, 600]` Mbps =
 * `[1.25, 6.25, 18.75, 37.5, 75]` MB/s).
 */
export const DEFAULT_SPEED_THRESHOLDS_MBPS = [10, 50, 150, 300, 600] as const;

export type SpeedHeatTier = 0 | 1 | 2 | 3 | 4 | 5;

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
 * Calibrated 6-tier speed heatmap palette aligned 1:1 with
 * internal/report/theme.go (cool slate -> sky -> emerald -> warm gold ->
 * coral orange -> ultra-fast rose-magenta).
 */
export const SPEED_HEAT_TONES: readonly SpeedHeatTone[] = [
  {
    tier: 0,
    cssVarPrefix: "--heat-s0",
    lightBg: "#eef2f6",
    lightFg: "#334155",
    lightBar: "#94a3b8",
    lightBarTop: "#64748b",
    darkBg: "#162132",
    darkFg: "#cbd5e1",
    darkBar: "#64748b",
    darkBarTop: "#94a3b8",
  },
  {
    tier: 1,
    cssVarPrefix: "--heat-s1",
    lightBg: "#dff2fe",
    lightFg: "#075985",
    lightBar: "#38bdf8",
    lightBarTop: "#0284c7",
    darkBg: "#0c2d44",
    darkFg: "#7dd3fc",
    darkBar: "#38bdf8",
    darkBarTop: "#bae6fd",
  },
  {
    tier: 2,
    cssVarPrefix: "--heat-s2",
    lightBg: "#d1fae5",
    lightFg: "#065f46",
    lightBar: "#34d399",
    lightBarTop: "#059669",
    darkBg: "#083429",
    darkFg: "#6ee7b7",
    darkBar: "#34d399",
    darkBarTop: "#a7f3d0",
  },
  {
    tier: 3,
    cssVarPrefix: "--heat-s3",
    lightBg: "#fef08a",
    lightFg: "#713f12",
    lightBar: "#fbbf24",
    lightBarTop: "#d97706",
    darkBg: "#362609",
    darkFg: "#fde047",
    darkBar: "#fbbf24",
    darkBarTop: "#fef08a",
  },
  {
    tier: 4,
    cssVarPrefix: "--heat-s4",
    lightBg: "#fed7aa",
    lightFg: "#7c2d12",
    lightBar: "#fb923c",
    lightBarTop: "#ea580c",
    darkBg: "#3d200c",
    darkFg: "#fdba74",
    darkBar: "#fb923c",
    darkBarTop: "#fed7aa",
  },
  {
    tier: 5,
    cssVarPrefix: "--heat-s5",
    lightBg: "#fec3d2",
    lightFg: "#881337",
    lightBar: "#f43f6e",
    lightBarTop: "#c81e4b",
    darkBg: "#44132a",
    darkFg: "#f9a8d4",
    darkBar: "#f472b6",
    darkBarTop: "#fbcfe8",
  },
] as const;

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
 * speedHeatTier maps an internal Mbps speed to a 0..5 heatmap bucket index
 * aligned with internal/report/theme.go thresholds.
 */
export function speedHeatTier(
  mbps: number,
  thresholds: readonly number[] = DEFAULT_SPEED_THRESHOLDS_MBPS
): SpeedHeatTier {
  const v = Number.isFinite(mbps) && mbps > 0 ? mbps : 0;
  const th =
    thresholds.length >= 2 ? thresholds : DEFAULT_SPEED_THRESHOLDS_MBPS;
  let bucket = 0;
  for (let i = 0; i < th.length; i++) {
    if (v >= th[i]) {
      bucket = i + 1;
    } else {
      break;
    }
  }
  const totalBuckets = th.length + 1;
  if (totalBuckets === 6) {
    return Math.max(0, Math.min(5, bucket)) as SpeedHeatTier;
  }
  const scaled = Math.round((bucket / Math.max(1, totalBuckets - 1)) * 5);
  return Math.max(0, Math.min(5, scaled)) as SpeedHeatTier;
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
