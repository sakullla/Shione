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
import type { Measurement } from "@/types/api";

const VIEW_W = 380;
const VIEW_H = 152;
const PLOT = { x: 42, y: 14, width: 324, height: 108 };

function formatMbps(v: number): string {
  if (!Number.isFinite(v)) return "0";
  return v >= 100 ? v.toFixed(0) : v.toFixed(1);
}

export function SpeedChart({
  download,
  upload,
}: {
  download?: Measurement | null;
  upload?: Measurement | null;
}) {
  const uid = useId().replace(/:/g, "");
  const dlSeries = useMemo(() => normalizeSpeedSeries(download), [download]);
  const ulSeries = useMemo(() => normalizeSpeedSeries(upload), [upload]);

  const [mode, setMode] = useState<"both" | "download" | "upload">("both");
  const [activeSec, setActiveSec] = useState<number | null>(null);

  if (!dlSeries && !ulSeries) return null;

  const showDl = Boolean(dlSeries) && (mode === "both" || mode === "download" || !ulSeries);
  const showUl = Boolean(ulSeries) && (mode === "both" || mode === "upload" || !dlSeries);

  const visibleDl = showDl ? dlSeries : null;
  const visibleUl = showUl ? ulSeries : null;

  const bounds = computeChartBounds([visibleDl, visibleUl]);
  const dlGeom = visibleDl ? buildSvgPath(visibleDl.points, bounds, PLOT) : null;
  const ulGeom = visibleUl ? buildSvgPath(visibleUl.points, bounds, PLOT) : null;

  // All unique sample seconds across visible series for interactive scrubbing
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
    PLOT.y + PLOT.height - (Math.min(mbps, bounds.maxMbps) / Math.max(0.001, bounds.maxMbps)) * PLOT.height;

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

  const activeDl = findPointAt(visibleDl, activeSec);
  const activeUl = findPointAt(visibleUl, activeSec);
  const activeX = activeSec !== null ? xForSec(activeSec) : null;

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
    <div
      data-testid="speed-chart"
      className="rounded-2xl border border-[var(--line)] bg-[var(--surface-2)]/45 p-3.5 shadow-[var(--shadow-xs)]"
    >
      <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-1.5 text-xs font-semibold text-[var(--ink)]">
          <Gauge className="h-3.5 w-3.5 text-[var(--brand)]" />
          <span>{t("逐秒速度采样曲线")}</span>
        </div>
        {dlSeries && ulSeries && (
          <div className="inline-flex rounded-lg bg-[var(--surface)] p-0.5 text-[11px] border border-[var(--line)]">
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
                onClick={() => {
                  setMode(k);
                  setActiveSec(null);
                }}
                className={`rounded-md px-2 py-0.5 font-medium transition-colors ${
                  mode === k
                    ? "bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                    : "text-[var(--muted)] hover:text-[var(--ink)]"
                }`}
              >
                {lbl}
              </button>
            ))}
          </div>
        )}
      </div>

      {/* Interactive SVG chart */}
      <div className="relative select-none">
        <svg
          viewBox={`0 0 ${VIEW_W} ${VIEW_H}`}
          role="img"
          aria-label={t("逐秒速度采样曲线")}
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
              <stop offset="0%" stopColor="var(--brand)" stopOpacity="0.28" />
              <stop offset="100%" stopColor="var(--brand)" stopOpacity="0.02" />
            </linearGradient>
            <linearGradient id={`ul-grad-${uid}`} x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor="var(--ok)" stopOpacity="0.24" />
              <stop offset="100%" stopColor="var(--ok)" stopOpacity="0.02" />
            </linearGradient>
          </defs>

          {/* Horizontal grid lines & Y ticks */}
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
                  strokeOpacity="0.55"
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
                  {formatMbps(tick)}
                </text>
              </g>
            );
          })}

          {/* X-axis second ticks */}
          {[bounds.minSec, Number(((bounds.minSec + bounds.maxSec) / 2).toFixed(1)), bounds.maxSec].map(
            (sec, idx) => (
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
            )
          )}

          {/* Download area, line, average baseline */}
          {visibleDl && dlGeom && (
            <>
              <path d={dlGeom.areaPath} fill={`url(#dl-grad-${uid})`} />
              <line
                x1={PLOT.x}
                y1={yForMbps(visibleDl.avgMbps)}
                x2={PLOT.x + PLOT.width}
                y2={yForMbps(visibleDl.avgMbps)}
                stroke="var(--brand)"
                strokeOpacity="0.55"
                strokeDasharray="4 3"
                strokeWidth="1.2"
              />
              <path
                d={dlGeom.linePath}
                fill="none"
                stroke="var(--brand)"
                strokeWidth="2"
                strokeLinecap="round"
                strokeLinejoin="round"
              />
            </>
          )}

          {/* Upload area, line, average baseline */}
          {visibleUl && ulGeom && (
            <>
              <path d={ulGeom.areaPath} fill={`url(#ul-grad-${uid})`} />
              <line
                x1={PLOT.x}
                y1={yForMbps(visibleUl.avgMbps)}
                x2={PLOT.x + PLOT.width}
                y2={yForMbps(visibleUl.avgMbps)}
                stroke="var(--ok)"
                strokeOpacity="0.55"
                strokeDasharray="4 3"
                strokeWidth="1.2"
              />
              <path
                d={ulGeom.linePath}
                fill="none"
                stroke="var(--ok)"
                strokeWidth="2"
                strokeLinecap="round"
                strokeLinejoin="round"
              />
            </>
          )}

          {/* Active hover/touch crosshair & dots */}
          {activeX !== null && (
            <g>
              <line
                x1={activeX}
                y1={PLOT.y}
                x2={activeX}
                y2={PLOT.y + PLOT.height}
                stroke="var(--ink-2)"
                strokeOpacity="0.45"
                strokeDasharray="2 2"
                strokeWidth="1"
              />
              {activeDl && (
                <circle
                  cx={xForSec(activeDl.sec)}
                  cy={yForMbps(activeDl.mbps)}
                  r="4"
                  fill="var(--brand)"
                  stroke="var(--surface)"
                  strokeWidth="1.5"
                />
              )}
              {activeUl && (
                <circle
                  cx={xForSec(activeUl.sec)}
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

        {/* Live hover/tap readout bar */}
        <div className="mt-1 flex min-h-[20px] flex-wrap items-center justify-between gap-2 text-[11px] tabular-nums">
          {activeSec !== null ? (
            <div className="inline-flex flex-wrap items-center gap-2.5 rounded-lg bg-[var(--surface)] px-2.5 py-0.5 border border-[var(--line)]">
              <span className="font-semibold text-[var(--ink)]">
                {t("第 {0} 秒", activeSec)}
              </span>
              {activeDl && (
                <span className="inline-flex items-center gap-1 font-medium text-[var(--brand-ink)]">
                  <span className="h-1.5 w-1.5 rounded-full bg-[var(--brand)]" />
                  {t("下载")} {formatMbps(activeDl.mbps)} Mbps
                </span>
              )}
              {activeUl && (
                <span className="inline-flex items-center gap-1 font-medium text-[var(--ok)]">
                  <span className="h-1.5 w-1.5 rounded-full bg-[var(--ok)]" />
                  {t("上传")} {formatMbps(activeUl.mbps)} Mbps
                </span>
              )}
            </div>
          ) : (
            <span className="text-[var(--muted)]">
              {t("悬停或点击曲线查看逐秒实时速率（虚线为均值）")}
            </span>
          )}
          <span className="text-[10px] text-[var(--muted)]">Mbps</span>
        </div>
      </div>

      {/* Per-series summary stats */}
      <div className="mt-2.5 space-y-1.5 border-t border-[var(--line)] pt-2.5 text-[11px] tabular-nums">
        {statItems.map(({ key, label, color, series }) => (
          <div
            key={key}
            className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1"
          >
            <span className="inline-flex items-center gap-1.5 font-semibold text-[var(--ink)]">
              <span
                className="h-2 w-2 rounded-full"
                style={{ backgroundColor: color }}
              />
              {label}
              <span className="rounded bg-[var(--surface)] px-1.5 py-0.5 font-mono text-[10px] font-medium text-[var(--muted)] border border-[var(--line)]">
                {series.threads}T
              </span>
            </span>
            <div className="flex flex-wrap items-center gap-x-2.5 gap-y-0.5 text-[var(--ink-2)]">
              <span>
                {t("平均")} <strong>{formatMbps(series.avgMbps)}</strong> Mbps
              </span>
              <span>
                {t("峰值")} <strong>{formatMbps(series.peakMbps)}</strong> Mbps
              </span>
              {series.stddevMbps !== null && (
                <span className="text-[var(--muted)]">
                  σ {formatMbps(series.stddevMbps)}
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
