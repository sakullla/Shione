// Pure data normalization & geometry helpers for the interactive SVG SpeedChart.

import {
  mbpsToDisplayValue,
  normalizeSpeedUnit,
  type SpeedUnit,
} from "./speedUnit.ts";

export interface RawSample {
  offset: number;
  value: number;
}

export interface SpeedMeasurementLike {
  status?: string;
  unit?: string;
  has_value?: boolean;
  value?: number;
  threads?: number;
  payload_bytes?: number;
  samples?: RawSample[] | null;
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

export interface NormalizedPoint {
  sec: number;
  mbps: number;
}

export interface SpeedSeries {
  points: NormalizedPoint[];
  avgMbps: number;
  peakMbps: number;
  minMbps: number;
  stddevMbps: number | null;
  durationSec: number;
  threads: number;
  payloadBytes: number;
}

function toMbps(val: number, unit?: string): number {
  if (!Number.isFinite(val) || val < 0) return 0;
  if (unit === "B/s") return (val * 8) / 1_000_000;
  return val;
}

function toSeconds(offset: number, fallbackIdx: number): number {
  if (!Number.isFinite(offset) || offset < 0) return fallbackIdx + 1;
  // Go time.Duration marshals as nanoseconds (e.g. 1_000_000_000 = 1s).
  // Values >= 1e6 are treated as nanoseconds; smaller positive numbers as seconds.
  if (offset >= 1_000_000) {
    return Number((offset / 1_000_000_000).toFixed(2));
  }
  return Number(offset.toFixed(2));
}

export function normalizeSpeedSeries(
  m?: SpeedMeasurementLike | null
): SpeedSeries | null {
  if (!m || !Array.isArray(m.samples) || m.samples.length < 1) {
    return null;
  }
  // Failed, timed-out, restricted, or value-less speed measurements must degrade
  // gracefully to text statistics and failure reason rather than plotting a curve.
  if (m.status && m.status !== "success") {
    return null;
  }
  if (m.has_value === false) {
    return null;
  }
  const points: NormalizedPoint[] = [];
  for (let i = 0; i < m.samples.length; i++) {
    const s = m.samples[i];
    if (!s || !Number.isFinite(s.value) || s.value < 0) continue;
    const mbps = toMbps(s.value, m.unit);
    if (!Number.isFinite(mbps)) continue;
    points.push({
      sec: toSeconds(s.offset, i),
      mbps,
    });
  }
  if (points.length < 1) return null;
  points.sort((a, b) => a.sec - b.sec);

  const sampleMax = points.reduce((acc, p) => Math.max(acc, p.mbps), 0);
  const sampleMin = points.reduce(
    (acc, p) => Math.min(acc, p.mbps),
    points[0].mbps
  );
  const sampleAvg =
    points.reduce((acc, p) => acc + p.mbps, 0) / points.length;

  const avgMbps =
    m.has_value && typeof m.value === "number" && Number.isFinite(m.value) && m.value >= 0
      ? toMbps(m.value, m.unit)
      : m.stats && typeof m.stats.mean === "number" && Number.isFinite(m.stats.mean)
        ? toMbps(m.stats.mean, m.unit)
        : sampleAvg;

  const peakMbps =
    m.stats && typeof m.stats.peak === "number" && Number.isFinite(m.stats.peak) && m.stats.peak > 0
      ? Math.max(toMbps(m.stats.peak, m.unit), sampleMax)
      : m.stats && typeof m.stats.max === "number" && Number.isFinite(m.stats.max) && m.stats.max > 0
        ? Math.max(toMbps(m.stats.max, m.unit), sampleMax)
        : sampleMax;

  const minMbps =
    m.stats &&
    typeof m.stats.min === "number" &&
    Number.isFinite(m.stats.min) &&
    m.stats.min >= 0 &&
    (m.stats.min > 0 || sampleMin === 0)
      ? Math.min(toMbps(m.stats.min, m.unit), sampleMin)
      : sampleMin;

  const stddevMbps =
    m.stats && typeof m.stats.stddev === "number" && Number.isFinite(m.stats.stddev) && m.stats.stddev >= 0
      ? toMbps(m.stats.stddev, m.unit)
      : null;

  const lastSec = points[points.length - 1].sec;
  const durationSec = lastSec > 0 ? Number(lastSec.toFixed(1)) : points.length;

  return {
    points,
    avgMbps,
    peakMbps,
    minMbps,
    stddevMbps,
    durationSec,
    threads: m.threads && m.threads > 0 ? Math.floor(m.threads) : 1,
    payloadBytes:
      typeof m.payload_bytes === "number" && m.payload_bytes > 0
        ? m.payload_bytes
        : 0,
  };
}

export interface ChartBounds {
  minSec: number;
  maxSec: number;
  maxMbps: number;
  yTicks: number[];
}

export function computeChartBounds(
  seriesList: readonly (SpeedSeries | null | undefined)[],
  speedUnit?: SpeedUnit
): ChartBounds {
  let minSec = Infinity;
  let maxSec = 0;
  let rawMax = 0;

  for (const s of seriesList) {
    if (!s) continue;
    for (const p of s.points) {
      if (p.sec < minSec) minSec = p.sec;
      if (p.sec > maxSec) maxSec = p.sec;
      if (p.mbps > rawMax) rawMax = p.mbps;
    }
    if (s.avgMbps > rawMax) rawMax = s.avgMbps;
  }

  if (!Number.isFinite(minSec)) minSec = 0;
  if (maxSec <= minSec) {
    if (minSec > 0) {
      minSec = 0;
    } else {
      maxSec = minSec + 1;
    }
  }

  // When a display unit is provided (e.g. MB/s), compute nice rounded ticks in
  // display space and convert back to internal Mbps so Y-axis labels stay clean.
  const unit = speedUnit ? normalizeSpeedUnit(speedUnit) : "Mbps";
  const rawDisplayMax =
    unit === "MB/s" ? mbpsToDisplayValue(rawMax, "MB/s") : rawMax;
  const minDisplayCeil = unit === "MB/s" ? 1 : 1;
  const padded = rawDisplayMax <= 0 ? (unit === "MB/s" ? 2 : 10) : rawDisplayMax * 1.15;
  const magnitude = Math.pow(10, Math.floor(Math.log10(padded)));
  const normalized = padded / magnitude;
  const step =
    normalized <= 1.2 ? 1.2 : normalized <= 2 ? 2 : normalized <= 5 ? 5 : 10;
  const maxDisplay = Math.max(minDisplayCeil, Number((step * magnitude).toFixed(2)));
  const maxMbps = unit === "MB/s" ? Number((maxDisplay * 8).toFixed(4)) : maxDisplay;
  const yTicks = [0, Number((maxMbps / 2).toFixed(4)), Number(maxMbps.toFixed(4))];

  return { minSec, maxSec, maxMbps, yTicks };
}

export function buildSvgPath(
  points: readonly NormalizedPoint[],
  bounds: ChartBounds,
  plot: { x: number; y: number; width: number; height: number }
): {
  linePath: string;
  areaPath: string;
  splinePath: string;
  splineAreaPath: string;
  coords: { x: number; y: number; sec: number; mbps: number }[];
} {
  const secSpan = Math.max(0.001, bounds.maxSec - bounds.minSec);
  const ySpan = Math.max(0.001, bounds.maxMbps);

  const coords = points.map((p) => {
    const cx = plot.x + ((p.sec - bounds.minSec) / secSpan) * plot.width;
    const cy =
      plot.y + plot.height - (Math.min(p.mbps, ySpan) / ySpan) * plot.height;
    return {
      x: Number(cx.toFixed(2)),
      y: Number(cy.toFixed(2)),
      sec: p.sec,
      mbps: p.mbps,
    };
  });

  if (coords.length === 0) {
    return {
      linePath: "",
      areaPath: "",
      splinePath: "",
      splineAreaPath: "",
      coords: [],
    };
  }

  const baselineY = Number((plot.y + plot.height).toFixed(2));
  if (coords.length === 1) {
    return { linePath: "", areaPath: "", splinePath: "", splineAreaPath: "", coords };
  }

  // Samples arrive at one-second intervals. Never interpolate across a missing tick.
  const gaps: number[] = [];
  for (let i = 1; i < points.length; i++) {
    if (points[i].sec - points[i - 1].sec > 1.5) gaps.push(i);
  }
  if (gaps.length) {
    const parts = [...gaps, points.length].map((end, i) =>
      buildSvgPath(points.slice(i ? gaps[i - 1] : 0, end), bounds, plot)
    );
    return {
      linePath: parts.map(p => p.linePath).join(" "),
      areaPath: parts.map(p => p.areaPath).join(" "),
      splinePath: parts.map(p => p.splinePath).join(" "),
      splineAreaPath: parts.map(p => p.splineAreaPath).join(" "),
      coords,
    };
  }

  const linePath = coords
    .map((c, idx) => `${idx === 0 ? "M" : "L"}${c.x},${c.y}`)
    .join(" ");
  const areaPath = `${linePath} L${coords[coords.length - 1].x},${baselineY} L${coords[0].x},${baselineY} Z`;

  // Fritsch-Carlson monotone cubic spline (monotoneX): smooth without vertical
  // overshoot above peaks/below zero or horizontal loops on uneven intervals
  // such as a trailing partial-second sample (e.g. 11.0s -> 11.4s).
  const n = coords.length;
  const h: number[] = new Array(n - 1);
  const delta: number[] = new Array(n - 1);
  for (let i = 0; i < n - 1; i++) {
    const dx = coords[i + 1].x - coords[i].x;
    h[i] = dx > 1e-6 ? dx : 1e-6;
    delta[i] = (coords[i + 1].y - coords[i].y) / h[i];
  }
  const m: number[] = new Array(n).fill(0);
  if (n === 2) {
    m[0] = delta[0];
    m[1] = delta[0];
  } else {
    m[0] = delta[0];
    m[n - 1] = delta[n - 2];
    for (let i = 1; i < n - 1; i++) {
      if (delta[i - 1] * delta[i] <= 0) {
        m[i] = 0;
      } else {
        const w1 = 2 * h[i] + h[i - 1];
        const w2 = h[i] + 2 * h[i - 1];
        m[i] = (w1 + w2) / (w1 / delta[i - 1] + w2 / delta[i]);
      }
    }
    for (let i = 0; i < n - 1; i++) {
      if (Math.abs(delta[i]) < 1e-9) {
        m[i] = 0;
        m[i + 1] = 0;
      } else {
        const alpha = m[i] / delta[i];
        const beta = m[i + 1] / delta[i];
        const s = alpha * alpha + beta * beta;
        if (s > 9) {
          const tau = 3 / Math.sqrt(s);
          m[i] = tau * alpha * delta[i];
          m[i + 1] = tau * beta * delta[i];
        }
      }
    }
  }

  const clampY = (y: number) =>
    Number(Math.max(plot.y, Math.min(baselineY, y)).toFixed(2));
  let splinePath = `M${coords[0].x},${coords[0].y}`;
  for (let i = 0; i < n - 1; i++) {
    const p1 = coords[i];
    const p2 = coords[i + 1];
    const dx = p2.x - p1.x;
    const cp1x = Number((p1.x + dx / 3).toFixed(2));
    const cp1y = clampY(p1.y + (m[i] * dx) / 3);
    const cp2x = Number((p2.x - dx / 3).toFixed(2));
    const cp2y = clampY(p2.y - (m[i + 1] * dx) / 3);
    splinePath += ` C${cp1x},${cp1y} ${cp2x},${cp2y} ${p2.x},${p2.y}`;
  }
  const splineAreaPath = `${splinePath} L${coords[coords.length - 1].x},${baselineY} L${coords[0].x},${baselineY} Z`;

  return { linePath, areaPath, splinePath, splineAreaPath, coords };
}

export interface SpeedBarGeometry {
  x: number;
  width: number;
  point: NormalizedPoint;
}

/**
 * computeSeriesBarGeometry calculates non-overlapping bar X/width placements
 * using each sample's actual neighboring X spacing so trailing partial-second
 * samples (e.g. 11.0s -> 11.4s on a 15s axis) never collide.
 */
export function computeSeriesBarGeometry(
  points: readonly NormalizedPoint[],
  xForSec: (sec: number) => number,
  plot: { x: number; width: number },
  slotOffset: "full" | "left" | "right"
): SpeedBarGeometry[] {
  const n = points.length;
  if (n <= 1) return [];
  const xs = points.map((p) => xForSec(p.sec));
  const avgSlotW = plot.width / Math.max(n, 2);
  const gap = n <= 20 ? 3 : n <= 40 ? 1.5 : 0.75;
  const maxSlotW = Math.min(28, avgSlotW);

  return points.map((pt, idx) => {
    const cx = xs[idx];
    const leftDist = idx > 0 ? cx - xs[idx - 1] : Infinity;
    const rightDist = idx < n - 1 ? xs[idx + 1] - cx : Infinity;
    const localDist = Math.min(leftDist, rightDist);
    const effectiveSlot = Number.isFinite(localDist)
      ? Math.min(maxSlotW, localDist)
      : maxSlotW;
    const halfGap = Math.min(gap, effectiveSlot * 0.28) / 2;
    const minLeft = idx > 0 ? (xs[idx - 1] + cx) / 2 + halfGap : plot.x;
    const maxRight =
      idx < n - 1 ? (cx + xs[idx + 1]) / 2 - halfGap : plot.x + plot.width;
    const availW = Math.max(1.5, maxRight - minLeft);
    const totalBarW = Math.min(
      availW,
      Math.max(2, effectiveSlot - halfGap * 2)
    );
    const bw =
      slotOffset === "full"
        ? totalBarW
        : Math.max(1.5, Math.min(availW / 2 - 0.5, totalBarW / 2 - 0.5));

    let bx = cx - bw / 2;
    if (slotOffset === "left") {
      bx = cx - bw - 0.5;
    } else if (slotOffset === "right") {
      bx = cx + 0.5;
    }
    const clampLeft = Math.max(plot.x, minLeft);
    const clampRight = Math.min(plot.x + plot.width, maxRight) - bw;
    if (clampRight >= clampLeft) {
      bx = Math.max(clampLeft, Math.min(clampRight, bx));
    } else {
      bx = clampLeft;
    }
    return {
      x: Number(bx.toFixed(2)),
      width: Number(bw.toFixed(2)),
      point: pt,
    };
  });
}

/**
 * formatSpeedAxisTick formats chart Y-axis ticks cleanly without mixing
 * decimal precisions (e.g. "120", "60", "0" instead of "120.0", "60.00", "0.00").
 */
export function formatSpeedAxisTick(mbps: number, speedUnit?: SpeedUnit): string {
  const unit = speedUnit ? normalizeSpeedUnit(speedUnit) : "Mbps";
  const val = unit === "MB/s" ? mbpsToDisplayValue(mbps, "MB/s") : mbps;
  if (!Number.isFinite(val) || Math.abs(val) < 1e-6) return "0";
  if (Math.abs(val - Math.round(val)) < 0.05) return String(Math.round(val));
  return val >= 10 ? val.toFixed(1) : val.toFixed(1);
}
