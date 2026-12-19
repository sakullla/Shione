import React, { useId, useMemo, useState } from "react";
import { t } from "@/i18n";
import { formatMetricCell, readableReason, type Tone } from "@/lib/format";
import {
  DEFAULT_DARK_COLOR_SCALES,
  DEFAULT_LIGHT_COLOR_SCALES,
  getSpeedCell,
  speedBucket,
  type HeatCell,
  type ResolvedColorScales,
} from "@/lib/colorScales";
import {
  DEFAULT_SPEED_UNIT,
  formatSpeed,
  formatSpeedCompact,
  normalizeSpeedSparkData,
  type SpeedSamplePoint,
  type SpeedUnit,
} from "@/lib/speedUnit";
import type { Measurement } from "@/types/api";

function resolveSparkScales(
  colorScales?: ResolvedColorScales
): ResolvedColorScales {
  if (colorScales) return colorScales;
  if (
    typeof document !== "undefined" &&
    document.documentElement.getAttribute("data-theme") === "dark"
  ) {
    return DEFAULT_DARK_COLOR_SCALES;
  }
  return DEFAULT_LIGHT_COLOR_SCALES;
}

const STATUS_PILL_CLASSES: Record<Tone, string> = {
  ok: "bg-[var(--ok-soft)] text-[var(--ok)] border-[var(--ok-line)]/80",
  warn: "bg-[var(--warn-soft)] text-[var(--warn)] border-[var(--warn-line)]/80",
  bad: "bg-[var(--bad-soft)] text-[var(--bad)] border-[var(--bad-line)]/80",
  info: "bg-[var(--info-soft)] text-[var(--info)] border-[var(--info-line)]/80",
  neutral: "bg-[var(--surface-2)] text-[var(--muted)] border-[var(--line)]",
};

export interface SpeedSparkbarProps {
  measurement?: Measurement | null;
  speedUnit?: SpeedUnit;
  /** Column-wide peak speed (Mbps) so heights compare truthfully across rows. */
  scaleMaxMbps?: number;
  compact?: boolean;
  interactive?: boolean;
  /** Flip hover tooltip below the waveform (e.g. first table row) to prevent clipping. */
  tooltipPlacement?: "top" | "bottom";
  colorScales?: ResolvedColorScales;
  className?: string;
}

/**
 * Perceptual height curve matching internal/report/speed_series.go so slow vs
 * fast nodes are visually distinct across rows while keeping wave detail crisp.
 */
function speedHeightFrac(mbps: number, refMax: number): number {
  if (!Number.isFinite(mbps) || mbps <= 0 || refMax <= 0) return 0;
  const ratio = Math.max(0, Math.min(1, mbps / refMax));
  return 0.14 + 0.76 * Math.pow(ratio, 0.48);
}

interface PlotPoint {
  x: number;
  y: number;
  pt: SpeedSamplePoint;
  tier: number;
  cell: HeatCell;
}

function buildSmoothPaths(
  pts: PlotPoint[],
  bottomY: number
): { linePath: string; areaPath: string } {
  if (pts.length === 0) return { linePath: "", areaPath: "" };
  if (pts.length === 1) {
    const p = pts[0];
    const line = `M ${p.x.toFixed(2)} ${p.y.toFixed(2)} L ${(p.x + 1).toFixed(2)} ${p.y.toFixed(2)}`;
    const area = `${line} L ${(p.x + 1).toFixed(2)} ${bottomY.toFixed(2)} L ${p.x.toFixed(2)} ${bottomY.toFixed(2)} Z`;
    return { linePath: line, areaPath: area };
  }

  let line = `M ${pts[0].x.toFixed(2)} ${pts[0].y.toFixed(2)}`;
  for (let i = 0; i < pts.length - 1; i++) {
    const p0 = pts[i];
    const p1 = pts[i + 1];
    if (p0.pt.mbps <= 0 || p1.pt.mbps <= 0) {
      // Linear segment across zero drops so stalls remain crisp without overshoot.
      line += ` L ${p1.x.toFixed(2)} ${p1.y.toFixed(2)}`;
    } else {
      const mx = ((p0.x + p1.x) / 2).toFixed(2);
      line += ` C ${mx} ${p0.y.toFixed(2)}, ${mx} ${p1.y.toFixed(2)}, ${p1.x.toFixed(2)} ${p1.y.toFixed(2)}`;
    }
  }
  const first = pts[0];
  const last = pts[pts.length - 1];
  const area = `${line} L ${last.x.toFixed(2)} ${bottomY.toFixed(2)} L ${first.x.toFixed(2)} ${bottomY.toFixed(2)} Z`;
  return { linePath: line, areaPath: area };
}

/**
 * SpeedSparkbar renders a sleek, cross-row-scaled per-second speed area
 * waveform inside NodeResultsTable desktop cells (interactive crosshair +
 * tooltip) and mobile node cards, cleanly degrading for 0/1-sample,
 * zero-drop, all-zero, and non-success states.
 */
export const SpeedSparkbar = React.memo(function SpeedSparkbar({
  measurement,
  speedUnit = DEFAULT_SPEED_UNIT,
  scaleMaxMbps,
  compact = false,
  interactive = !compact,
  tooltipPlacement = "top",
  colorScales,
  className = "",
}: SpeedSparkbarProps) {
  const scales = resolveSparkScales(colorScales);
  const uid = useId().replace(/:/g, "");
  const maxBars = compact ? 24 : 36;
  const data = useMemo(
    () => normalizeSpeedSparkData(measurement, maxBars),
    [measurement, maxBars]
  );
  const peakIdx = useMemo(() => {
    const pts = data.points;
    if (pts.length === 0) return 0;
    let best = 0;
    for (let i = 1; i < pts.length; i++) {
      if (pts[i].mbps > pts[best].mbps) best = i;
    }
    return best;
  }, [data.points]);
  const [activeIdx, setActiveIdx] = useState<number | null>(null);

  // Non-success / missing states render unified semantic status chip.
  if (data.kind === "status") {
    if (!measurement) {
      return (
        <span className="inline-flex h-[26px] items-center text-xs text-[var(--muted)]">
          —
        </span>
      );
    }
    const cell = formatMetricCell(measurement, { speedUnit });
    const titleText = cell.sub || readableReason(measurement) || undefined;
    return (
      <span
        title={titleText}
        className={`inline-flex items-center rounded-md border px-2 py-0.5 text-[11px] font-medium leading-tight ${STATUS_PILL_CLASSES[cell.tone]} ${className}`}
      >
        {cell.text}
      </span>
    );
  }

  const svgW = compact ? 240 : 124;
  const svgH = compact ? 30 : 28;
  const topPad = 3;
  const bottomY = svgH;
  const plotH = svgH - topPad;

  // All-zero speed -> quiet baseline + subtle "0" marker.
  if (data.kind === "zero") {
    return (
      <div
        className={`relative inline-flex items-center justify-center rounded-lg border border-[var(--line)]/80 bg-[var(--surface-2)]/50 ${
          compact ? "h-[30px] w-full" : "h-[28px] w-[124px]"
        } ${className}`}
        title={`0 ${speedUnit}`}
      >
        <svg
          viewBox={`0 0 ${svgW} ${svgH}`}
          preserveAspectRatio="none"
          className="h-full w-full"
          aria-label={`0 ${speedUnit}`}
        >
          <line
            x1={0}
            y1={svgH - 1.5}
            x2={svgW}
            y2={svgH - 1.5}
            stroke="var(--line-strong)"
            strokeWidth={2}
            vectorEffect="non-scaling-stroke"
          />
        </svg>
        <span className="pointer-events-none absolute text-[10px] font-medium text-[var(--muted)] tabular-nums">
          0
        </span>
      </div>
    );
  }

  // Column-relative reference max with sensible 40 Mbps (5 MB/s) floor.
  let refMax = Math.max(data.scaleMaxMbps, scaleMaxMbps ?? 0);
  if (scaleMaxMbps && scaleMaxMbps > 0 && refMax < 40) {
    refMax = 40;
  }
  if (refMax <= 0) refMax = 1;

  // Calibrated area gradient opacities aligned with internal/report/speed_series.go
  const isClassicStyle = scales.style === "classic";
  const isMinimalStyle = scales.style === "minimal";
  const baseTopOpacity = isClassicStyle ? 0.58 : isMinimalStyle ? 0.26 : 0.36;
  const baseBotOpacity = isClassicStyle ? 0.22 : isMinimalStyle ? 0.03 : 0.05;
  const fillTopOpacity = scales.chrome.dark
    ? Math.min(0.72, baseTopOpacity + 0.08)
    : baseTopOpacity;
  const fillBotOpacity = scales.chrome.dark
    ? Math.min(0.32, baseBotOpacity + 0.04)
    : baseBotOpacity;

  // Flat 0- or 1-sample -> proportional smooth horizon waveform.
  if (data.kind === "flat") {
    const pt = data.points[0];
    const flatCell = getSpeedCell(scales, pt.mbps);
    const barColor = flatCell.bar;
    const topColor = flatCell.barTop;
    const hFrac = speedHeightFrac(pt.mbps, refMax);
    const lineY = Math.max(topPad, bottomY - plotH * hFrac);
    const isHovered = interactive && activeIdx !== null;
    const singleLabel =
      Array.isArray(measurement?.samples) && measurement.samples.length === 1
        ? `${pt.sec}s · ${formatSpeed(pt.mbps, speedUnit)}`
        : `${t("平均")} ${formatSpeed(data.avgMbps, speedUnit)}`;
    const fillId = `sp-flat-${uid}`;

    const tooltipPosClass =
      tooltipPlacement === "bottom" ? "top-full mt-1.5" : "bottom-full mb-1.5";

    return (
      <div
        className={`relative inline-flex select-none items-center rounded-lg border border-[var(--line)]/80 bg-[var(--surface-2)]/45 ${
          compact ? "h-[30px] w-full" : "h-[28px] w-[124px]"
        } ${interactive ? "focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--brand)]" : ""} ${className}`}
        tabIndex={interactive ? 0 : undefined}
        role={interactive ? "group" : undefined}
        aria-label={singleLabel}
        title={interactive ? undefined : singleLabel}
        onMouseEnter={interactive ? () => setActiveIdx(0) : undefined}
        onMouseLeave={interactive ? () => setActiveIdx(null) : undefined}
        onFocus={interactive ? () => setActiveIdx(0) : undefined}
        onBlur={interactive ? () => setActiveIdx(null) : undefined}
      >
        <svg
          viewBox={`0 0 ${svgW} ${svgH}`}
          preserveAspectRatio="none"
          className="h-full w-full overflow-hidden rounded-[7px]"
          aria-hidden="true"
        >
          <defs>
            <linearGradient id={fillId} x1="0" y1="0" x2="0" y2="1">
              <stop
                offset="0%"
                stopColor={barColor}
                stopOpacity={isHovered ? Math.min(0.75, fillTopOpacity + 0.12) : fillTopOpacity}
              />
              <stop offset="100%" stopColor={barColor} stopOpacity={fillBotOpacity} />
            </linearGradient>
          </defs>
          <rect
            x={0}
            y={lineY}
            width={svgW}
            height={Math.max(1, bottomY - lineY)}
            fill={`url(#${fillId})`}
          />
          <line
            x1={0}
            y1={lineY}
            x2={svgW}
            y2={lineY}
            stroke={topColor}
            strokeWidth={1.75}
            vectorEffect="non-scaling-stroke"
          />
        </svg>

        {isHovered && (
          <div
            className={`pointer-events-none absolute left-1/2 z-30 -translate-x-1/2 whitespace-nowrap rounded-lg border border-[var(--line-strong)] bg-[var(--surface-elevated)] px-2 py-1 text-[11px] font-medium text-[var(--ink)] shadow-[var(--shadow-md)] tabular-nums ${tooltipPosClass}`}
          >
            {singleLabel}
          </div>
        )}
      </div>
    );
  }

  // Multi-sample smooth area waveform (N >= 2).
  const bars = data.points;
  const n = bars.length;
  const plotPts: PlotPoint[] = bars.map((pt, i) => {
    const x = n > 1 ? (i / (n - 1)) * svgW : 0;
    const hFrac = speedHeightFrac(pt.mbps, refMax);
    const y =
      pt.mbps <= 0 ? bottomY - 1 : Math.max(topPad, bottomY - plotH * hFrac);
    const tier = speedBucket(pt.mbps, scales.speedThresholds);
    const cell = scales.speedCells[Math.min(tier, scales.speedCells.length - 1)];
    return { x, y, pt, tier, cell };
  });

  const { linePath, areaPath } = buildSmoothPaths(plotPts, bottomY);
  const clampedActiveIdx =
    activeIdx !== null && activeIdx >= 0 && activeIdx < n ? activeIdx : null;
  const activePlot =
    clampedActiveIdx !== null ? plotPts[clampedActiveIdx] : null;
  const activePoint = activePlot?.pt ?? null;

  const avgCell = getSpeedCell(
    scales,
    data.avgMbps > 0 ? data.avgMbps : data.peakMbps
  );
  const hasTierVariance = plotPts.some((p) => p.tier !== plotPts[0].tier);
  const areaGradId = `sp-area-${uid}`;
  const strokeGradId = `sp-stroke-${uid}`;
  const maskGradId = `sp-vfade-${uid}`;
  const areaMaskId = `sp-mask-${uid}`;

  const handlePointer = (clientX: number, rect: DOMRect) => {
    if (rect.width <= 0 || n === 0) return;
    const rel = Math.max(0, Math.min(1, (clientX - rect.left) / rect.width));
    const idx = Math.round(rel * (n - 1));
    setActiveIdx(Math.max(0, Math.min(n - 1, idx)));
  };

  const handleKeyDown = (e: React.KeyboardEvent<HTMLDivElement>) => {
    if (!interactive || n === 0) return;
    if (e.key === "ArrowRight") {
      e.preventDefault();
      setActiveIdx((prev) => (prev === null ? 0 : Math.min(n - 1, prev + 1)));
    } else if (e.key === "ArrowLeft") {
      e.preventDefault();
      setActiveIdx((prev) =>
        prev === null ? n - 1 : Math.max(0, prev - 1)
      );
    } else if (e.key === "Escape") {
      setActiveIdx(null);
    }
  };

  const summaryAria = `${t("平均")} ${formatSpeedCompact(data.avgMbps, speedUnit)}, ${t("峰值")} ${formatSpeedCompact(data.peakMbps, speedUnit)}`;

  return (
    <div
      className={`relative inline-flex select-none items-center rounded-lg border border-[var(--line)]/80 bg-[var(--surface-2)]/45 ${
        compact ? "h-[30px] w-full" : "h-[28px] w-[124px]"
      } ${interactive ? "cursor-crosshair focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--brand)]" : ""} ${className}`}
      tabIndex={interactive ? 0 : undefined}
      role={interactive ? "group" : undefined}
      aria-label={summaryAria}
      title={interactive ? undefined : summaryAria}
      onMouseMove={
        interactive
          ? (e) =>
              handlePointer(e.clientX, e.currentTarget.getBoundingClientRect())
          : undefined
      }
      onMouseLeave={interactive ? () => setActiveIdx(null) : undefined}
      onFocus={interactive ? () => setActiveIdx(peakIdx) : undefined}
      onBlur={interactive ? () => setActiveIdx(null) : undefined}
      onKeyDown={interactive ? handleKeyDown : undefined}
    >
      <svg
        viewBox={`0 0 ${svgW} ${svgH}`}
        preserveAspectRatio="none"
        className="h-full w-full overflow-hidden rounded-[7px]"
        aria-hidden="true"
      >
        <defs>
          {hasTierVariance ? (
            <>
              <linearGradient id={areaGradId} x1="0" y1="0" x2="1" y2="0">
                {plotPts.map((p, i) => (
                  <stop
                    key={i}
                    offset={`${((i / (n - 1)) * 100).toFixed(1)}%`}
                    stopColor={p.cell.bar}
                  />
                ))}
              </linearGradient>
              <linearGradient id={strokeGradId} x1="0" y1="0" x2="1" y2="0">
                {plotPts.map((p, i) => (
                  <stop
                    key={i}
                    offset={`${((i / (n - 1)) * 100).toFixed(1)}%`}
                    stopColor={p.cell.barTop}
                  />
                ))}
              </linearGradient>
              <linearGradient id={maskGradId} x1="0" y1="0" x2="0" y2="1">
                <stop offset="0%" stopColor="white" stopOpacity={fillTopOpacity} />
                <stop offset="100%" stopColor="white" stopOpacity={fillBotOpacity} />
              </linearGradient>
              <mask id={areaMaskId}>
                <rect x={0} y={0} width={svgW} height={svgH} fill={`url(#${maskGradId})`} />
              </mask>
            </>
          ) : (
            <linearGradient id={areaGradId} x1="0" y1="0" x2="0" y2="1">
              <stop
                offset="0%"
                stopColor={avgCell.bar}
                stopOpacity={fillTopOpacity}
              />
              <stop
                offset="100%"
                stopColor={avgCell.bar}
                stopOpacity={fillBotOpacity}
              />
            </linearGradient>
          )}
        </defs>

        {/* Subtle 50% horizontal reference guide */}
        <line
          x1={0}
          y1={svgH * 0.5}
          x2={svgW}
          y2={svgH * 0.5}
          stroke="var(--line)"
          strokeOpacity={0.35}
          strokeDasharray="2 3"
          strokeWidth={1}
          vectorEffect="non-scaling-stroke"
        />

        {/* Smooth translucent gradient area fill */}
        <path
          d={areaPath}
          fill={`url(#${areaGradId})`}
          mask={hasTierVariance ? `url(#${areaMaskId})` : undefined}
        />

        {/* Crisp anti-aliased top ridge curve */}
        <path
          d={linePath}
          fill="none"
          stroke={
            hasTierVariance
              ? `url(#${strokeGradId})`
              : avgCell.barTop
          }
          strokeWidth={1.75}
          strokeLinecap="round"
          strokeLinejoin="round"
          vectorEffect="non-scaling-stroke"
        />

        {/* Interactive hover vertical crosshair */}
        {activePlot && (
          <line
            x1={activePlot.x}
            y1={0}
            x2={activePlot.x}
            y2={svgH}
            stroke="var(--ink)"
            strokeOpacity={0.32}
            strokeWidth={1}
            vectorEffect="non-scaling-stroke"
          />
        )}
      </svg>

      {/* Non-distorted active dot indicator positioned via % coordinates */}
      {activePlot && (
        <span
          aria-hidden="true"
          className="pointer-events-none absolute h-2 w-2 -translate-x-1/2 -translate-y-1/2 rounded-full ring-2 ring-[var(--surface)]"
          style={{
            left: `${(activePlot.x / svgW) * 100}%`,
            top: `${(activePlot.y / svgH) * 100}%`,
            backgroundColor:
              activePlot.pt.mbps <= 0
                ? "var(--bad)"
                : activePlot.cell.barTop,
          }}
        />
      )}

      {interactive && activePoint && (
        <div
          className={`pointer-events-none absolute left-1/2 z-30 -translate-x-1/2 whitespace-nowrap rounded-lg border border-[var(--line-strong)] bg-[var(--surface-elevated)] px-2.5 py-1 text-[11px] font-medium text-[var(--ink)] shadow-[var(--shadow-md)] tabular-nums ${
            tooltipPlacement === "bottom" ? "top-full mt-1.5" : "bottom-full mb-1.5"
          }`}
        >
          <span className="font-semibold text-[var(--muted)]">
            {activePoint.sec}s
          </span>
          <span className="mx-1.5 opacity-40">·</span>
          <span className="font-semibold">
            {activePoint.mbps <= 0
              ? `0 ${speedUnit}`
              : formatSpeed(activePoint.mbps, speedUnit)}
          </span>
          {clampedActiveIdx === peakIdx && activePoint.mbps > 0 && (
            <span className="ml-1.5 rounded bg-[var(--brand-soft)] px-1 py-px text-[9.5px] font-semibold text-[var(--brand-ink)]">
              {t("峰值")}
            </span>
          )}
        </div>
      )}
    </div>
  );
});
