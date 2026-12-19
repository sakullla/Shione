import React, { useId, useMemo, useState } from "react";
import { Gauge } from "lucide-react";
import { t } from "@/i18n";
import { formatBytes } from "@/lib/format";
import {
  buildSvgPath,
  computeChartBounds,
  normalizeSpeedSeries,
  type SpeedSeries,
} from "@/lib/speedChart";
import {
  DEFAULT_DARK_COLOR_SCALES,
  DEFAULT_LIGHT_COLOR_SCALES,
  getSpeedCell,
  type ResolvedColorScales,
} from "@/lib/colorScales";
import {
  DEFAULT_SPEED_UNIT,
  formatSpeed,
  formatSpeedCompactNumber,
  formatSpeedDelta,
  type SpeedUnit,
} from "@/lib/speedUnit";
import type { Measurement } from "@/types/api";

function resolveChartScales(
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

const VIEW_W = 420;
const VIEW_H = 164;
const PLOT = { x: 46, y: 14, width: 360, height: 116 };

type ChartVisualMode = "combined" | "spline" | "bars";

export interface SpeedChartProps {
  download?: Measurement | null;
  upload?: Measurement | null;
  speedUnit?: SpeedUnit;
  onSpeedUnitChange?: (unit: SpeedUnit) => void;
  colorScales?: ResolvedColorScales;
}

export function SpeedChart({
  download,
  upload,
  speedUnit = DEFAULT_SPEED_UNIT,
  onSpeedUnitChange,
  colorScales,
}: SpeedChartProps) {
  const scales = resolveChartScales(colorScales);
  const uid = useId().replace(/:/g, "");
  const dlSeries = useMemo(() => normalizeSpeedSeries(download), [download]);
  const ulSeries = useMemo(() => normalizeSpeedSeries(upload), [upload]);

  const [dirMode, setDirMode] = useState<"both" | "download" | "upload">("both");
  const [visualMode, setVisualMode] = useState<ChartVisualMode>("combined");
  const [activeSec, setActiveSec] = useState<number | null>(null);

  if (!dlSeries && !ulSeries) return null;

  const showDl =
    Boolean(dlSeries) &&
    (dirMode === "both" || dirMode === "download" || !ulSeries);
  const showUl =
    Boolean(ulSeries) &&
    (dirMode === "both" || dirMode === "upload" || !dlSeries);

  const visibleDl = showDl ? dlSeries : null;
  const visibleUl = showUl ? ulSeries : null;

  const bounds = computeChartBounds([visibleDl, visibleUl], speedUnit);
  const dlGeom = visibleDl ? buildSvgPath(visibleDl.points, bounds, PLOT) : null;
  const ulGeom = visibleUl ? buildSvgPath(visibleUl.points, bounds, PLOT) : null;

  const sampleSecs = Array.from(
    new Set([
      ...(visibleDl ? visibleDl.points.map((p) => p.sec) : []),
      ...(visibleUl ? visibleUl.points.map((p) => p.sec) : []),
    ])
  ).sort((a, b) => a - b);

  const secSpan = Math.max(0.001, bounds.maxSec - bounds.minSec);
  const xForSec = (sec: number) =>
    PLOT.x + ((sec - bounds.minSec) / secSpan) * PLOT.width;
  const yForMbps = (mbps: number) =>
    PLOT.y +
    PLOT.height -
    (Math.min(mbps, bounds.maxMbps) / Math.max(0.001, bounds.maxMbps)) *
      PLOT.height;

  const findPointAt = (series: SpeedSeries | null, sec: number | null) => {
    if (!series || sec === null) return null;
    let best = series.points[0];
    let bestDist = Math.abs(best.sec - sec);
    for (const p of series.points) {
      const d = Math.abs(p.sec - sec);
      if (d < bestDist) {
        best = p;
        bestDist = d;
      }
    }
    return bestDist <= 0.75 ? best : null;
  };

  const findPeakPoint = (series: SpeedSeries | null) => {
    if (!series || series.points.length === 0) return null;
    let best = series.points[0];
    for (const p of series.points) {
      if (p.mbps > best.mbps) best = p;
    }
    return best.mbps > 0 ? best : null;
  };

  const dlPeakPt = findPeakPoint(visibleDl);
  const ulPeakPt = findPeakPoint(visibleUl);

  const activeDl = findPointAt(visibleDl, activeSec);
  const activeUl = findPointAt(visibleUl, activeSec);
  const activeX =
    activeSec !== null
      ? sampleSecs.length === 1
        ? PLOT.x + PLOT.width / 2
        : xForSec(activeSec)
      : null;

  const handlePointer = (clientX: number, rect: DOMRect) => {
    if (sampleSecs.length === 0 || rect.width <= 0) return;
    const svgX = ((clientX - rect.left) / rect.width) * VIEW_W;
    const ratio = Math.max(0, Math.min(1, (svgX - PLOT.x) / PLOT.width));
    const targetSec = bounds.minSec + ratio * secSpan;
    let nearest = sampleSecs[0];
    let minDiff = Math.abs(nearest - targetSec);
    for (const s of sampleSecs) {
      const d = Math.abs(s - targetSec);
      if (d < minDiff) {
        nearest = s;
        minDiff = d;
      }
    }
    setActiveSec(nearest);
  };

  const showBars = visualMode === "combined" || visualMode === "bars";
  const showSpline = visualMode === "combined" || visualMode === "spline";
  const barOpacity = visualMode === "combined" ? 0.52 : 0.92;
  const bothActive = Boolean(visibleDl && visibleUl);

  const renderSeriesBars = (
    series: SpeedSeries,
    slotOffset: "full" | "left" | "right",
    keyPrefix: string
  ) => {
    const n = series.points.length;
    if (n <= 1) return null;
    const baselineY = PLOT.y + PLOT.height;
    const baseSlotW =
      n === 1 ? Math.min(48, PLOT.width * 0.25) : PLOT.width / Math.max(n, 2);
    const gap = n <= 20 ? 3 : n <= 40 ? 1.5 : 0.5;
    const totalBarW = Math.max(2, Math.min(28, baseSlotW - gap));
    const bw =
      slotOffset === "full" ? totalBarW : Math.max(1.5, totalBarW / 2 - 0.75);

    return series.points.map((pt, idx) => {
      const cx = n === 1 ? PLOT.x + PLOT.width / 2 : xForSec(pt.sec);
      let bx = cx - bw / 2;
      if (slotOffset === "left") {
        bx = cx - bw - 0.5;
      } else if (slotOffset === "right") {
        bx = cx + 0.5;
      }
      // Keep bars cleanly inside plot bounds
      bx = Math.max(PLOT.x, Math.min(PLOT.x + PLOT.width - bw, bx));

      if (pt.mbps <= 0) {
        return (
          <rect
            key={`${keyPrefix}-bar-${idx}`}
            x={Number(bx.toFixed(2))}
            y={baselineY - 2}
            width={Number(bw.toFixed(2))}
            height={2}
            fill="var(--line-strong)"
            fillOpacity={0.65}
          />
        );
      }

      const topY = yForMbps(pt.mbps);
      const bh = Math.max(2, baselineY - topY);
      const cell = getSpeedCell(scales, pt.mbps);
      const isHovered = activeSec !== null && Math.abs(pt.sec - activeSec) < 0.01;
      return (
        <g
          key={`${keyPrefix}-bar-${idx}`}
          opacity={isHovered ? 1 : barOpacity}
        >
          <rect
            x={Number(bx.toFixed(2))}
            y={Number(topY.toFixed(2))}
            width={Number(bw.toFixed(2))}
            height={Number(bh.toFixed(2))}
            rx={bw >= 4 ? 1.5 : 0.5}
            fill={cell.bar}
          />
          <rect
            x={Number(bx.toFixed(2))}
            y={Number(topY.toFixed(2))}
            width={Number(bw.toFixed(2))}
            height={Number(Math.min(bh, 2).toFixed(2))}
            rx={bw >= 4 ? 1 : 0}
            fill={cell.barTop}
          />
        </g>
      );
    });
  };

  const statItems: {
    key: string;
    label: string;
    color: string;
    series: SpeedSeries;
  }[] = [];
  if (visibleDl) {
    statItems.push({
      key: "dl",
      label: t("下载"),
      color: "var(--brand)",
      series: visibleDl,
    });
  }
  if (visibleUl) {
    statItems.push({
      key: "ul",
      label: t("上传"),
      color: "var(--ok)",
      series: visibleUl,
    });
  }

  return (
    <div data-testid="speed-chart" className="card-surface rounded-2xl p-4">
      <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2 text-xs font-semibold tracking-tight text-[var(--ink)]">
          <span className="flex h-6 w-6 items-center justify-center rounded-lg bg-[var(--brand-soft)] text-[var(--brand)]">
            <Gauge className="h-3.5 w-3.5" />
          </span>
          <span>{t("逐秒速度时序图")}</span>
        </div>

        <div className="flex flex-wrap items-center gap-1.5">
          {/* Chart visual style switcher: combined / spline / bars */}
          <div className="inline-flex rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/90 p-0.5 text-[11px]">
            {(
              [
                ["combined", t("柱+曲线")],
                ["spline", t("曲线")],
                ["bars", t("热力柱")],
              ] as const
            ).map(([k, lbl]) => (
              <button
                key={k}
                type="button"
                aria-pressed={visualMode === k}
                onClick={() => setVisualMode(k)}
                className={`rounded-lg px-2 py-1 font-medium transition-all ${
                  visualMode === k
                    ? "bg-[var(--surface)] text-[var(--ink)] shadow-[var(--shadow-xs)] ring-1 ring-[var(--line)]"
                    : "text-[var(--muted)] hover:text-[var(--ink)]"
                }`}
              >
                {lbl}
              </button>
            ))}
          </div>

          {dlSeries && ulSeries && (
            <div className="inline-flex rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/90 p-0.5 text-[11px]">
              {(
                [
                  ["both", t("全部")],
                  ["download", t("下载")],
                  ["upload", t("上传")],
                ] as const
              ).map(([k, lbl]) => (
                <button
                  key={k}
                  type="button"
                  aria-pressed={dirMode === k}
                  onClick={() => {
                    setDirMode(k);
                    setActiveSec(null);
                  }}
                  className={`rounded-lg px-2 py-1 font-medium transition-all ${
                    dirMode === k
                      ? "bg-[var(--surface)] text-[var(--ink)] shadow-[var(--shadow-xs)] ring-1 ring-[var(--line)]"
                      : "text-[var(--muted)] hover:text-[var(--ink)]"
                  }`}
                >
                  {lbl}
                </button>
              ))}
            </div>
          )}
        </div>
      </div>

      {/* Interactive SVG chart */}
      <div className="relative select-none rounded-xl border border-[var(--line)] bg-[var(--bg)]/65 px-2.5 pt-2.5 pb-2">
        <svg
          viewBox={`0 0 ${VIEW_W} ${VIEW_H}`}
          role="img"
          aria-label={t("逐秒速度时序图")}
          className="h-auto w-full touch-pan-y overflow-visible"
          onMouseMove={(e) =>
            handlePointer(e.clientX, e.currentTarget.getBoundingClientRect())
          }
          onMouseLeave={() => setActiveSec(null)}
          onClick={(e) =>
            handlePointer(e.clientX, e.currentTarget.getBoundingClientRect())
          }
          onTouchStart={(e) => {
            if (e.touches[0]) {
              handlePointer(
                e.touches[0].clientX,
                e.currentTarget.getBoundingClientRect()
              );
            }
          }}
          onTouchMove={(e) => {
            if (e.touches[0]) {
              handlePointer(
                e.touches[0].clientX,
                e.currentTarget.getBoundingClientRect()
              );
            }
          }}
        >
          <defs>
            <linearGradient id={`dl-grad-${uid}`} x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor="var(--brand)" stopOpacity="0.22" />
              <stop offset="100%" stopColor="var(--brand)" stopOpacity="0.01" />
            </linearGradient>
            <linearGradient id={`ul-grad-${uid}`} x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor="var(--ok)" stopOpacity="0.18" />
              <stop offset="100%" stopColor="var(--ok)" stopOpacity="0.01" />
            </linearGradient>
          </defs>

          {bounds.yTicks.map((tick) => {
            const y = yForMbps(tick);
            return (
              <g key={tick}>
                <line
                  x1={PLOT.x}
                  y1={y}
                  x2={PLOT.x + PLOT.width}
                  y2={y}
                  stroke="var(--line-strong)"
                  strokeOpacity={tick === 0 ? "0.7" : "0.42"}
                  strokeDasharray={tick === 0 ? undefined : "2 3"}
                  strokeWidth="1"
                />
                <text
                  x={PLOT.x - 6}
                  y={y + 3}
                  textAnchor="end"
                  fill="var(--muted)"
                  fontSize="9.5"
                  className="tabular-nums"
                >
                  {formatSpeedCompactNumber(tick, speedUnit)}
                </text>
              </g>
            );
          })}

          {[
            bounds.minSec,
            Number(((bounds.minSec + bounds.maxSec) / 2).toFixed(1)),
            bounds.maxSec,
          ].map((sec, idx) => (
            <text
              key={`${sec}-${idx}`}
              x={xForSec(sec)}
              y={PLOT.y + PLOT.height + 16}
              textAnchor={idx === 0 ? "start" : idx === 2 ? "end" : "middle"}
              fill="var(--muted)"
              fontSize="9.5"
              className="tabular-nums"
            >
              {sec}s
            </text>
          ))}

          {/* Per-second heatmap bars layer */}
          {showBars && visibleDl &&
            renderSeriesBars(
              visibleDl,
              bothActive ? "left" : "full",
              "dl"
            )}
          {showBars && visibleUl &&
            renderSeriesBars(
              visibleUl,
              bothActive ? "right" : "full",
              "ul"
            )}

          {/* Download spline & avg reference */}
          {visibleDl && dlGeom && (
            <>
              {showSpline && visualMode === "spline" && (
                <path d={dlGeom.splineAreaPath} fill={`url(#dl-grad-${uid})`} />
              )}
              <line
                x1={PLOT.x}
                y1={yForMbps(visibleDl.avgMbps)}
                x2={PLOT.x + PLOT.width}
                y2={yForMbps(visibleDl.avgMbps)}
                stroke="var(--brand)"
                strokeOpacity="0.6"
                strokeDasharray="4 3"
                strokeWidth="1.2"
              />
              {showSpline && (
                <path
                  d={dlGeom.splinePath}
                  fill="none"
                  stroke="var(--brand)"
                  strokeWidth="2"
                  strokeLinecap="round"
                  strokeLinejoin="round"
                />
              )}
              {dlGeom.coords.map((point, i, coords) =>
                coords.length > 1 &&
                (!i || point.sec - coords[i - 1].sec > 1.5) &&
                (i === coords.length - 1 || coords[i + 1].sec - point.sec > 1.5)
                  ? <circle key={i} cx={point.x} cy={point.y} r="3" fill="var(--brand)" />
                  : null
              )}
              {dlPeakPt && (
                <circle
                  cx={
                    visibleDl.points.length === 1
                      ? PLOT.x + PLOT.width / 2
                      : xForSec(dlPeakPt.sec)
                  }
                  cy={yForMbps(dlPeakPt.mbps)}
                  r="3.2"
                  fill="var(--brand)"
                  stroke="var(--surface)"
                  strokeWidth="1.4"
                />
              )}
            </>
          )}

          {/* Upload spline & avg reference */}
          {visibleUl && ulGeom && (
            <>
              {showSpline && visualMode === "spline" && (
                <path d={ulGeom.splineAreaPath} fill={`url(#ul-grad-${uid})`} />
              )}
              <line
                x1={PLOT.x}
                y1={yForMbps(visibleUl.avgMbps)}
                x2={PLOT.x + PLOT.width}
                y2={yForMbps(visibleUl.avgMbps)}
                stroke="var(--ok)"
                strokeOpacity="0.6"
                strokeDasharray="4 3"
                strokeWidth="1.2"
              />
              {showSpline && (
                <path
                  d={ulGeom.splinePath}
                  fill="none"
                  stroke="var(--ok)"
                  strokeWidth="2"
                  strokeLinecap="round"
                  strokeLinejoin="round"
                />
              )}
              {ulGeom.coords.map((point, i, coords) =>
                coords.length > 1 &&
                (!i || point.sec - coords[i - 1].sec > 1.5) &&
                (i === coords.length - 1 || coords[i + 1].sec - point.sec > 1.5)
                  ? <circle key={i} cx={point.x} cy={point.y} r="3" fill="var(--ok)" />
                  : null
              )}
              {ulPeakPt && (
                <circle
                  cx={
                    visibleUl.points.length === 1
                      ? PLOT.x + PLOT.width / 2
                      : xForSec(ulPeakPt.sec)
                  }
                  cy={yForMbps(ulPeakPt.mbps)}
                  r="3.2"
                  fill="var(--ok)"
                  stroke="var(--surface)"
                  strokeWidth="1.4"
                />
              )}
            </>
          )}

          {activeX !== null && (
            <g>
              <line
                x1={activeX}
                y1={PLOT.y}
                x2={activeX}
                y2={PLOT.y + PLOT.height}
                stroke="var(--ink-2)"
                strokeOpacity="0.4"
                strokeDasharray="2 2"
                strokeWidth="1"
              />
              {activeDl && (
                <circle
                  cx={
                    visibleDl?.points.length === 1
                      ? PLOT.x + PLOT.width / 2
                      : xForSec(activeDl.sec)
                  }
                  cy={yForMbps(activeDl.mbps)}
                  r="4"
                  fill="var(--brand)"
                  stroke="var(--surface)"
                  strokeWidth="1.5"
                />
              )}
              {activeUl && (
                <circle
                  cx={
                    visibleUl?.points.length === 1
                      ? PLOT.x + PLOT.width / 2
                      : xForSec(activeUl.sec)
                  }
                  cy={yForMbps(activeUl.mbps)}
                  r="4"
                  fill="var(--ok)"
                  stroke="var(--surface)"
                  strokeWidth="1.5"
                />
              )}
            </g>
          )}
        </svg>

        <div className="mt-1.5 flex min-h-[24px] flex-wrap items-center justify-between gap-2 px-1 text-[11px] tabular-nums">
          {activeSec !== null ? (
            <div className="inline-flex flex-wrap items-center gap-2.5 rounded-full border border-[var(--line)] bg-[var(--surface)] px-3 py-0.5 shadow-[var(--shadow-xs)]">
              <span className="font-semibold text-[var(--ink)]">
                {t("第 {0} 秒", activeSec)}
              </span>
              {activeDl && (
                <span className="inline-flex items-center gap-1 font-medium text-[var(--brand-ink)]">
                  <span className="h-1.5 w-1.5 rounded-full bg-[var(--brand)]" />
                  {t("下载")} {formatSpeed(activeDl.mbps, speedUnit)}
                </span>
              )}
              {activeUl && (
                <span className="inline-flex items-center gap-1 font-medium text-[var(--ok)]">
                  <span className="h-1.5 w-1.5 rounded-full bg-[var(--ok)]" />
                  {t("上传")} {formatSpeed(activeUl.mbps, speedUnit)}
                </span>
              )}
            </div>
          ) : (
            <span className="text-[var(--muted)]">
              {t("悬停或点击图表查看逐秒实时速率（虚线为均值）")}
            </span>
          )}
          {onSpeedUnitChange ? (
            <button
              type="button"
              onClick={() =>
                onSpeedUnitChange(speedUnit === "MB/s" ? "Mbps" : "MB/s")
              }
              title={t("点击切换速度单位")}
              className="rounded-md border border-[var(--line)] bg-[var(--surface)] px-1.5 py-0.5 font-mono text-[10px] font-semibold text-[var(--ink-2)] transition-colors hover:border-[var(--brand-line)] hover:text-[var(--brand-ink)]"
            >
              {speedUnit}
            </button>
          ) : (
            <span className="font-mono text-[10px] text-[var(--muted)]">
              {speedUnit}
            </span>
          )}
        </div>
      </div>

      {/* Per-series summary telemetry (avg, peak, min, stddev, duration, transfer) */}
      <div className="mt-3 space-y-2 text-[11px] tabular-nums">
        {statItems.map(({ key, label, color, series }) => (
          <div
            key={key}
            className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1.5 rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/50 px-3 py-2"
          >
            <span className="inline-flex items-center gap-1.5 font-semibold text-[var(--ink)]">
              <span
                className="h-2 w-2 rounded-full"
                style={{ backgroundColor: color }}
              />
              {label}
              <span className="rounded-full border border-[var(--line)] bg-[var(--surface)] px-1.5 py-px font-mono text-[10px] font-medium text-[var(--muted)]">
                {series.threads}T
              </span>
              <span className="rounded-full border border-[var(--line)] bg-[var(--surface)] px-1.5 py-px font-mono text-[10px] font-medium text-[var(--muted)]">
                {series.durationSec}s
              </span>
            </span>
            <div className="flex flex-wrap items-center gap-x-2.5 gap-y-0.5 text-[var(--ink-2)]">
              <span>
                {t("平均")}{" "}
                <strong className="text-[var(--ink)]">
                  {formatSpeed(series.avgMbps, speedUnit)}
                </strong>
              </span>
              <span>
                {t("峰值")}{" "}
                <strong className="text-[var(--ink)]">
                  {formatSpeed(series.peakMbps, speedUnit)}
                </strong>
              </span>
              <span className="text-[var(--muted)]">
                {t("最低")} {formatSpeed(series.minMbps, speedUnit)}
              </span>
              {series.stddevMbps !== null && (
                <span className="text-[var(--muted)]">
                  {formatSpeedDelta(series.stddevMbps, speedUnit)}
                </span>
              )}
              {series.payloadBytes > 0 && (
                <span className="text-[var(--muted)]">
                  {formatBytes(series.payloadBytes)}
                </span>
              )}
            </div>
          </div>
        ))}
      </div>
    </div>
  );
}
