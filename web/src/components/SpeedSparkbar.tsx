import React, { useMemo, useState } from "react";
import { t } from "@/i18n";
import { formatMetricCell, readableReason, type Tone } from "@/lib/format";
import {
  DEFAULT_SPEED_UNIT,
  formatSpeed,
  formatSpeedCompact,
  normalizeSpeedSparkData,
  speedHeatTier,
  type SpeedUnit,
} from "@/lib/speedUnit";
import type { Measurement } from "@/types/api";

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
  compact?: boolean;
  interactive?: boolean;
  className?: string;
}

/**
 * SpeedSparkbar renders a compact per-second speed heatmap bar chart inside
 * NodeResultsTable desktop cells (interactive hover/focus tooltip) and mobile
 * node cards (compact mini bar), deterministically degrading for 0/1-sample,
 * zero-drop, all-zero, and non-success states.
 */
export const SpeedSparkbar = React.memo(function SpeedSparkbar({
  measurement,
  speedUnit = DEFAULT_SPEED_UNIT,
  compact = false,
  interactive = !compact,
  className = "",
}: SpeedSparkbarProps) {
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

  // Non-success / missing states render unified semantic status chip (no fake bars).
  if (data.kind === "status") {
    if (!measurement) {
      return (
        <span className="inline-flex h-[24px] items-center text-xs text-[var(--muted)]">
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

  const svgW = compact ? 96 : 116;
  const svgH = compact ? 18 : 26;
  const padX = compact ? 1 : 2;
  const padY = compact ? 1 : 2;
  const plotW = svgW - padX * 2;
  const plotH = svgH - padY * 2;

  // All-zero speed -> quiet baseline + subtle "0" marker.
  if (data.kind === "zero") {
    return (
      <div
        className={`relative inline-flex items-center justify-center rounded-md border border-[var(--line)] bg-[var(--surface-2)]/55 ${
          compact ? "h-[18px] w-full" : "h-[26px] w-[116px]"
        } ${className}`}
        title={`0 ${speedUnit}`}
      >
        <svg
          viewBox={`0 0 ${svgW} ${svgH}`}
          className="h-full w-full"
          aria-label={`0 ${speedUnit}`}
        >
          <rect
            x={padX}
            y={svgH - padY - 2}
            width={plotW}
            height={2}
            rx={1}
            fill="var(--line-strong)"
          />
        </svg>
        <span className="pointer-events-none absolute text-[10px] font-medium text-[var(--muted)] tabular-nums">
          0
        </span>
      </div>
    );
  }

  // Flat 0- or 1-sample ribbon -> smooth full-width speed-tier ribbon.
  if (data.kind === "flat") {
    const pt = data.points[0];
    const tier = speedHeatTier(pt.mbps);
    const barColor = `var(--heat-s${tier}-bar)`;
    const topColor = `var(--heat-s${tier}-top)`;
    const bgColor = `var(--heat-s${tier}-bg)`;
    const ribbonH = Math.max(4, Math.round(plotH * 0.58));
    const ribbonY = padY + plotH - ribbonH;
    const isHovered = interactive && activeIdx !== null;
    const singleLabel =
      Array.isArray(measurement?.samples) && measurement.samples.length === 1
        ? `${pt.sec}s · ${formatSpeed(pt.mbps, speedUnit)}`
        : `${t("平均")} ${formatSpeed(data.avgMbps, speedUnit)}`;

    return (
      <div
        className={`relative inline-flex select-none items-center rounded-md border border-[var(--line)] ${
          compact ? "h-[18px] w-full" : "h-[26px] w-[116px]"
        } ${interactive ? "focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--brand)]" : ""} ${className}`}
        style={{ backgroundColor: bgColor }}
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
          className="h-full w-full overflow-hidden rounded-[5px]"
          aria-hidden="true"
        >
          <rect
            x={padX}
            y={ribbonY}
            width={plotW}
            height={ribbonH}
            rx={1.5}
            fill={barColor}
            fillOpacity={isHovered ? 1 : 0.92}
          />
          <rect
            x={padX}
            y={ribbonY}
            width={plotW}
            height={Math.min(ribbonH, 1.8)}
            rx={1}
            fill={topColor}
          />
        </svg>

        {isHovered && (
          <div className="pointer-events-none absolute bottom-full left-1/2 z-30 mb-1.5 -translate-x-1/2 whitespace-nowrap rounded-lg border border-[var(--line-strong)] bg-[var(--surface-elevated)] px-2 py-1 text-[11px] font-medium text-[var(--ink)] shadow-[var(--shadow-md)] tabular-nums">
            {singleLabel}
          </div>
        )}
      </div>
    );
  }

  // Multi-sample heatmap bar series (N >= 2).
  const bars = data.points;
  const n = bars.length;
  const gap = n <= 16 && plotW / n >= 5 ? 1.2 : n <= 24 ? 0.6 : 0;
  const slotW = plotW / n;
  const clampedActiveIdx =
    activeIdx !== null && activeIdx >= 0 && activeIdx < n ? activeIdx : null;
  const activePoint = clampedActiveIdx !== null ? bars[clampedActiveIdx] : null;

  const handlePointer = (clientX: number, rect: DOMRect) => {
    if (rect.width <= 0 || n === 0) return;
    const rel = Math.max(0, Math.min(0.9999, (clientX - rect.left) / rect.width));
    const idx = Math.floor(rel * n);
    setActiveIdx(idx);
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
      className={`relative inline-flex select-none items-center rounded-md border border-[var(--line)] bg-[var(--surface-2)]/55 ${
        compact ? "h-[18px] w-full" : "h-[26px] w-[116px]"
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
        className="h-full w-full overflow-hidden rounded-[5px]"
        aria-hidden="true"
      >
        {bars.map((pt, i) => {
          const x = padX + i * slotW;
          const bw = Math.max(1, slotW - gap);
          const isActive = clampedActiveIdx === i;
          const dimmed = clampedActiveIdx !== null && !isActive;

          if (pt.mbps <= 0) {
            return (
              <rect
                key={i}
                x={Number(x.toFixed(2))}
                y={svgH - padY - 2}
                width={Number(bw.toFixed(2))}
                height={2}
                fill={isActive ? "var(--bad)" : "var(--line-strong)"}
                fillOpacity={dimmed ? 0.45 : 0.9}
              />
            );
          }

          const ratio = Math.max(0, Math.min(1, pt.mbps / data.scaleMaxMbps));
          const hFrac = 0.14 + 0.86 * ratio;
          const bh = Math.max(2.5, Math.min(plotH, plotH * hFrac));
          const y = padY + plotH - bh;
          const tier = speedHeatTier(pt.mbps);
          return (
            <g key={i} opacity={dimmed ? 0.55 : 1}>
              <rect
                x={Number(x.toFixed(2))}
                y={Number(y.toFixed(2))}
                width={Number(bw.toFixed(2))}
                height={Number(bh.toFixed(2))}
                rx={bw >= 3.5 ? 0.8 : 0}
                fill={`var(--heat-s${tier}-bar)`}
              />
              <rect
                x={Number(x.toFixed(2))}
                y={Number(y.toFixed(2))}
                width={Number(bw.toFixed(2))}
                height={Number(Math.min(bh, 1.6).toFixed(2))}
                fill={`var(--heat-s${tier}-top)`}
              />
            </g>
          );
        })}
      </svg>

      {interactive && activePoint && (
        <div
          className="pointer-events-none absolute bottom-full left-1/2 z-30 mb-1.5 -translate-x-1/2 whitespace-nowrap rounded-lg border border-[var(--line-strong)] bg-[var(--surface-elevated)] px-2.5 py-1 text-[11px] font-medium text-[var(--ink)] shadow-[var(--shadow-md)] tabular-nums"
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
