// Pure data normalization & geometry helpers for the interactive SVG SpeedChart.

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
  stddevMbps: number | null;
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
  if (!m || !Array.isArray(m.samples) || m.samples.length < 2) {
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
  if (points.length < 2) return null;
  points.sort((a, b) => a.sec - b.sec);

  const sampleMax = points.reduce((acc, p) => Math.max(acc, p.mbps), 0);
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

  const stddevMbps =
    m.stats && typeof m.stats.stddev === "number" && Number.isFinite(m.stats.stddev) && m.stats.stddev >= 0
      ? toMbps(m.stats.stddev, m.unit)
      : null;

  return {
    points,
    avgMbps,
    peakMbps,
    stddevMbps,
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
  seriesList: readonly (SpeedSeries | null | undefined)[]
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
  if (maxSec <= minSec) maxSec = minSec + 1;

  // Nice rounded upper bound for Y axis (at least 1 Mbps)
  const padded = rawMax <= 0 ? 10 : rawMax * 1.15;
  const magnitude = Math.pow(10, Math.floor(Math.log10(padded)));
  const normalized = padded / magnitude;
  const step =
    normalized <= 1.2 ? 1.2 : normalized <= 2 ? 2 : normalized <= 5 ? 5 : 10;
  const maxMbps = Math.max(1, Number((step * magnitude).toFixed(2)));
  const yTicks = [0, Number((maxMbps / 2).toFixed(1)), Number(maxMbps.toFixed(1))];

  return { minSec, maxSec, maxMbps, yTicks };
}

export function buildSvgPath(
  points: readonly NormalizedPoint[],
  bounds: ChartBounds,
  plot: { x: number; y: number; width: number; height: number }
): {
  linePath: string;
  areaPath: string;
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
    return { linePath: "", areaPath: "", coords: [] };
  }

  const linePath = coords
    .map((c, idx) => `${idx === 0 ? "M" : "L"}${c.x},${c.y}`)
    .join(" ");
  const baselineY = Number((plot.y + plot.height).toFixed(2));
  const areaPath = `${linePath} L${coords[coords.length - 1].x},${baselineY} L${coords[0].x},${baselineY} Z`;

  return { linePath, areaPath, coords };
}
