import React, { useId, useMemo, useState } from "react";
import { Activity, ArrowUpRight, Gauge, ShieldCheck, Timer } from "lucide-react";
import { Badge, SegmentedControl } from "@/components/ui";
import { t } from "@/i18n";
import { formatDateTime, statusLabel, statusTone } from "@/lib/format";
import {
  DEFAULT_SPEED_UNIT,
  formatSpeed,
  type SpeedUnit,
} from "@/lib/speedUnit";
import type { SubscriptionMetricPoint } from "@/types/api";

export type TrendMetricKey =
  | "pass_rate"
  | "latency"
  | "download"
  | "upload"
  | "unlock_hits";

export interface TrendChartProps {
  points: SubscriptionMetricPoint[];
  metric?: TrendMetricKey;
  onMetricChange?: (metric: TrendMetricKey) => void;
  showMetricSwitcher?: boolean;
  speedUnit?: SpeedUnit;
  height?: number;
  onSelectPoint?: (point: SubscriptionMetricPoint) => void;
  emptyText?: string;
  className?: string;
}

interface SeriesPoint {
  raw: SubscriptionMetricPoint;
  ts: number;
  primary: number | null;
  secondary?: number | null;
}

function formatShortAxisTime(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "—";
  const mm = String(d.getMonth() + 1).padStart(2, "0");
  const dd = String(d.getDate()).padStart(2, "0");
  const hh = String(d.getHours()).padStart(2, "0");
  const mi = String(d.getMinutes()).padStart(2, "0");
  return `${mm}-${dd} ${hh}:${mi}`;
}

function buildLinePath(coords: Array<{ x: number; y: number } | null>): string {
  let d = "";
  let inSegment = false;
  for (const pt of coords) {
    if (!pt) {
      inSegment = false;
      continue;
    }
    d += `${inSegment ? "L" : "M"}${pt.x.toFixed(1)} ${pt.y.toFixed(1)} `;
    inSegment = true;
  }
  return d.trim();
}

function buildAreaPath(
  coords: Array<{ x: number; y: number } | null>,
  baselineY: number
): string {
  const segments: Array<Array<{ x: number; y: number }>> = [];
  let cur: Array<{ x: number; y: number }> = [];
  for (const pt of coords) {
    if (!pt) {
      if (cur.length >= 2) segments.push(cur);
      cur = [];
    } else {
      cur.push(pt);
    }
  }
  if (cur.length >= 2) segments.push(cur);

  return segments
    .map((seg) => {
      const line = seg
        .map((p, i) => `${i === 0 ? "M" : "L"}${p.x.toFixed(1)} ${p.y.toFixed(1)}`)
        .join(" ");
      const last = seg[seg.length - 1];
      const first = seg[0];
      return `${line} L${last.x.toFixed(1)} ${baselineY.toFixed(1)} L${first.x.toFixed(1)} ${baselineY.toFixed(1)} Z`;
    })
    .join(" ");
}

export function TrendChart({
  points,
  metric: controlledMetric,
  onMetricChange,
  showMetricSwitcher = true,
  speedUnit = DEFAULT_SPEED_UNIT,
  height = 220,
  onSelectPoint,
  emptyText,
  className = "",
}: TrendChartProps) {
  const [internalMetric, setInternalMetric] =
    useState<TrendMetricKey>("pass_rate");
  const [hoverIdx, setHoverIdx] = useState<number | null>(null);
  const gradId = useId();

  const metric = controlledMetric ?? internalMetric;
  const setMetric = (next: TrendMetricKey) => {
    if (onMetricChange) onMetricChange(next);
    else setInternalMetric(next);
  };

  const sortedPoints = useMemo(() => {
    return [...points].sort(
      (a, b) =>
        (Date.parse(a.recorded_at) || 0) - (Date.parse(b.recorded_at) || 0)
    );
  }, [points]);

  const series = useMemo<SeriesPoint[]>(() => {
    return sortedPoints.map((p) => {
      const ts = Date.parse(p.recorded_at) || 0;
      switch (metric) {
        case "pass_rate":
          return {
            raw: p,
            ts,
            primary: Number.isFinite(p.pass_rate) ? p.pass_rate : null,
          };
        case "latency":
          return {
            raw: p,
            ts,
            primary: p.avg_latency_ms > 0 ? p.avg_latency_ms : null,
            secondary: p.min_latency_ms > 0 ? p.min_latency_ms : null,
          };
        case "download":
          return {
            raw: p,
            ts,
            primary: p.avg_download_mbps > 0 ? p.avg_download_mbps : null,
            secondary: p.peak_download_mbps > 0 ? p.peak_download_mbps : null,
          };
        case "upload":
          return {
            raw: p,
            ts,
            primary: p.avg_upload_mbps > 0 ? p.avg_upload_mbps : null,
            secondary: p.peak_upload_mbps > 0 ? p.peak_upload_mbps : null,
          };
        case "unlock_hits":
          return {
            raw: p,
            ts,
            primary: Number.isFinite(p.unlock_hits) ? p.unlock_hits : null,
          };
      }
    });
  }, [sortedPoints, metric]);

  const chartMeta = useMemo(() => {
    switch (metric) {
      case "pass_rate":
        return {
          primaryLabel: t("可用率"),
          secondaryLabel: "",
          stroke: "var(--ok)",
          secondaryStroke: "var(--brand)",
          formatValue: (v: number) => `${v.toFixed(1)}%`,
          fixedMax: 100 as number | null,
        };
      case "latency":
        return {
          primaryLabel: t("平均延迟"),
          secondaryLabel: t("最低延迟"),
          stroke: "var(--brand)",
          secondaryStroke: "var(--ok)",
          formatValue: (v: number) => `${Math.round(v)} ms`,
          fixedMax: null,
        };
      case "download":
        return {
          primaryLabel: t("平均下载"),
          secondaryLabel: t("峰值下载"),
          stroke: "var(--brand)",
          secondaryStroke: "var(--brand-2)",
          formatValue: (v: number) => formatSpeed(v, speedUnit),
          fixedMax: null,
        };
      case "upload":
        return {
          primaryLabel: t("平均上传"),
          secondaryLabel: t("峰值上传"),
          stroke: "var(--info)",
          secondaryStroke: "var(--brand-2)",
          formatValue: (v: number) => formatSpeed(v, speedUnit),
          fixedMax: null,
        };
      case "unlock_hits":
        return {
          primaryLabel: t("解锁命中"),
          secondaryLabel: "",
          stroke: "var(--brand-2)",
          secondaryStroke: "var(--brand)",
          formatValue: (v: number) => `${Math.round(v)}`,
          fixedMax: null,
        };
    }
  }, [metric, speedUnit]);

  const width = 680;
  const padLeft = 52;
  const padRight = 18;
  const padTop = 18;
  const padBottom = 30;
  const plotW = width - padLeft - padRight;
  const plotH = Math.max(100, height - padTop - padBottom);

  const layout = useMemo(() => {
    const vals: number[] = [];
    for (const s of series) {
      if (s.primary !== null && Number.isFinite(s.primary)) vals.push(s.primary);
      if (s.secondary !== null && s.secondary !== undefined && Number.isFinite(s.secondary)) {
        vals.push(s.secondary);
      }
    }
    const rawMax = vals.length > 0 ? Math.max(...vals) : 0;
    const maxVal =
      chartMeta.fixedMax !== null
        ? chartMeta.fixedMax
        : rawMax > 0
          ? rawMax * 1.15
          : 10;
    const minVal = 0;
    const span = Math.max(1e-6, maxVal - minVal);

    const n = series.length;
    const xAt = (idx: number): number => {
      if (n <= 1) return padLeft + plotW / 2;
      return padLeft + (idx / (n - 1)) * plotW;
    };
    const yAt = (val: number): number => {
      const ratio = Math.max(0, Math.min(1, (val - minVal) / span));
      return padTop + (1 - ratio) * plotH;
    };

    const primaryCoords = series.map((s, idx) =>
      s.primary !== null && Number.isFinite(s.primary)
        ? { x: xAt(idx), y: yAt(s.primary) }
        : null
    );
    const secondaryCoords = series.map((s, idx) =>
      s.secondary !== null &&
      s.secondary !== undefined &&
      Number.isFinite(s.secondary)
        ? { x: xAt(idx), y: yAt(s.secondary) }
        : null
    );

    const yTicks = [0, 0.5, 1].map((ratio) => {
      const value = minVal + span * ratio;
      return { value, y: yAt(value) };
    });

    const xTickIndices =
      n <= 1
        ? n === 1
          ? [0]
          : []
        : n === 2
          ? [0, 1]
          : [0, Math.floor((n - 1) / 2), n - 1];

    return {
      maxVal,
      primaryCoords,
      secondaryCoords,
      primaryLine: buildLinePath(primaryCoords),
      primaryArea: buildAreaPath(primaryCoords, padTop + plotH),
      secondaryLine: buildLinePath(secondaryCoords),
      yTicks,
      xTickIndices,
      xAt,
    };
  }, [series, chartMeta.fixedMax, plotW, plotH]);

  const activeIdx =
    hoverIdx !== null && hoverIdx >= 0 && hoverIdx < series.length
      ? hoverIdx
      : null;
  const activePoint = activeIdx !== null ? series[activeIdx] : null;
  const activeCoord =
    activeIdx !== null
      ? layout.primaryCoords[activeIdx] || layout.secondaryCoords[activeIdx]
      : null;

  const latestSummary = useMemo(() => {
    for (let i = series.length - 1; i >= 0; i--) {
      if (series[i].primary !== null) return series[i];
    }
    return null;
  }, [series]);

  return (
    <div className={`space-y-3 ${className}`}>
      {showMetricSwitcher && (
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="max-w-full overflow-x-auto">
            <SegmentedControl<TrendMetricKey>
              size="sm"
              ariaLabel={t("趋势指标")}
              value={metric}
              onChange={setMetric}
              options={[
                {
                  value: "pass_rate",
                  label: t("可用率"),
                  icon: <Activity className="h-3.5 w-3.5" />,
                },
                {
                  value: "latency",
                  label: t("延迟"),
                  icon: <Timer className="h-3.5 w-3.5" />,
                },
                {
                  value: "download",
                  label: t("下载"),
                  icon: <Gauge className="h-3.5 w-3.5" />,
                },
                {
                  value: "upload",
                  label: t("上传"),
                  icon: <Gauge className="h-3.5 w-3.5" />,
                },
                {
                  value: "unlock_hits",
                  label: t("解锁"),
                  icon: <ShieldCheck className="h-3.5 w-3.5" />,
                },
              ]}
            />
          </div>

          <div className="flex flex-wrap items-center gap-3 text-xs text-[var(--muted)]">
            <span className="inline-flex items-center gap-1.5">
              <span
                aria-hidden="true"
                className="h-2 w-2 rounded-full"
                style={{ backgroundColor: chartMeta.stroke }}
              />
              <span>{chartMeta.primaryLabel}</span>
              {latestSummary?.primary !== null &&
                latestSummary?.primary !== undefined && (
                  <strong className="font-semibold tabular-nums text-[var(--ink)]">
                    {chartMeta.formatValue(latestSummary.primary)}
                  </strong>
                )}
            </span>
            {chartMeta.secondaryLabel && (
              <span className="inline-flex items-center gap-1.5">
                <span
                  aria-hidden="true"
                  className="h-0.5 w-3 rounded-full"
                  style={{ backgroundColor: chartMeta.secondaryStroke }}
                />
                <span>{chartMeta.secondaryLabel}</span>
                {latestSummary?.secondary !== null &&
                  latestSummary?.secondary !== undefined && (
                    <strong className="font-semibold tabular-nums text-[var(--ink-2)]">
                      {chartMeta.formatValue(latestSummary.secondary)}
                    </strong>
                  )}
              </span>
            )}
          </div>
        </div>
      )}

      {series.length === 0 ? (
        <div className="flex h-44 flex-col items-center justify-center rounded-xl border border-dashed border-[var(--line-strong)] bg-[var(--surface-2)]/35 px-4 text-center">
          <Activity className="mb-2 h-5 w-5 text-[var(--muted)]" />
          <p className="text-xs text-[var(--muted)]">
            {emptyText || t("暂无足够的历史巡检或测速趋势数据")}
          </p>
        </div>
      ) : (
        <div
          className="relative rounded-xl border border-[var(--line)] bg-[var(--surface)]/70 p-2 sm:p-3"
          onMouseLeave={() => setHoverIdx(null)}
        >
          <svg
            viewBox={`0 0 ${width} ${height}`}
            className="block w-full select-none overflow-visible"
            style={{ height: `${height}px` }}
            role="img"
            aria-label={chartMeta.primaryLabel}
          >
            <defs>
              <linearGradient id={gradId} x1="0" y1="0" x2="0" y2="1">
                <stop
                  offset="0%"
                  stopColor={chartMeta.stroke}
                  stopOpacity="0.22"
                />
                <stop
                  offset="100%"
                  stopColor={chartMeta.stroke}
                  stopOpacity="0.01"
                />
              </linearGradient>
            </defs>

            {/* Horizontal grid lines & Y axis labels */}
            {layout.yTicks.map((tick, idx) => (
              <g key={idx}>
                <line
                  x1={padLeft}
                  y1={tick.y}
                  x2={width - padRight}
                  y2={tick.y}
                  stroke="var(--line)"
                  strokeDasharray={idx === 0 ? undefined : "3 3"}
                  strokeWidth={1}
                />
                <text
                  x={padLeft - 8}
                  y={tick.y + 3.5}
                  textAnchor="end"
                  fill="var(--muted)"
                  fontSize="10"
                  className="tabular-nums"
                >
                  {chartMeta.formatValue(tick.value)}
                </text>
              </g>
            ))}

            {/* X axis labels */}
            {layout.xTickIndices.map((idx) => (
              <text
                key={idx}
                x={layout.xAt(idx)}
                y={height - 8}
                textAnchor={
                  idx === 0
                    ? "start"
                    : idx === series.length - 1
                      ? "end"
                      : "middle"
                }
                fill="var(--muted)"
                fontSize="10"
                className="tabular-nums"
              >
                {formatShortAxisTime(series[idx].raw.recorded_at)}
              </text>
            ))}

            {/* Primary gradient area fill */}
            {layout.primaryArea && (
              <path d={layout.primaryArea} fill={`url(#${gradId})`} />
            )}

            {/* Secondary dashed curve (peak speed / min latency) */}
            {layout.secondaryLine && (
              <path
                d={layout.secondaryLine}
                fill="none"
                stroke={chartMeta.secondaryStroke}
                strokeWidth={1.5}
                strokeDasharray="4 3"
                strokeLinecap="round"
                strokeLinejoin="round"
              />
            )}

            {/* Primary curve */}
            {layout.primaryLine && (
              <path
                d={layout.primaryLine}
                fill="none"
                stroke={chartMeta.stroke}
                strokeWidth={2.2}
                strokeLinecap="round"
                strokeLinejoin="round"
              />
            )}

            {/* Active vertical crosshair */}
            {activeIdx !== null && (
              <line
                x1={layout.xAt(activeIdx)}
                y1={padTop}
                x2={layout.xAt(activeIdx)}
                y2={padTop + plotH}
                stroke="var(--line-strong)"
                strokeWidth={1}
                strokeDasharray="3 3"
              />
            )}

            {/* Interactive data points */}
            {series.map((pt, idx) => {
              const pCoord = layout.primaryCoords[idx];
              const sCoord = layout.secondaryCoords[idx];
              const isActive = activeIdx === idx;
              const clickable = Boolean(onSelectPoint && pt.raw.task_id);
              const sliceW =
                series.length > 1
                  ? Math.max(12, plotW / Math.max(1, series.length - 1))
                  : plotW;
              const hitX = layout.xAt(idx) - sliceW / 2;

              return (
                <g key={pt.raw.id || `${pt.ts}-${idx}`}>
                  {sCoord && (
                    <circle
                      cx={sCoord.x}
                      cy={sCoord.y}
                      r={isActive ? 4 : 2.5}
                      fill="var(--surface)"
                      stroke={chartMeta.secondaryStroke}
                      strokeWidth={1.75}
                    />
                  )}
                  {pCoord && (
                    <circle
                      cx={pCoord.x}
                      cy={pCoord.y}
                      r={isActive ? 5 : series.length <= 16 ? 3.5 : 2.5}
                      fill={isActive ? chartMeta.stroke : "var(--surface)"}
                      stroke={chartMeta.stroke}
                      strokeWidth={2}
                    />
                  )}
                  <rect
                    x={Math.max(padLeft - 6, hitX)}
                    y={padTop}
                    width={sliceW}
                    height={plotH}
                    fill="transparent"
                    tabIndex={clickable ? 0 : -1}
                    role={clickable ? "button" : undefined}
                    aria-label={
                      clickable
                        ? `${formatDateTime(pt.raw.recorded_at)} · ${
                            pt.primary !== null
                              ? chartMeta.formatValue(pt.primary)
                              : "—"
                          }`
                        : undefined
                    }
                    className={
                      clickable ? "cursor-pointer focus:outline-none" : ""
                    }
                    onMouseEnter={() => setHoverIdx(idx)}
                    onFocus={() => setHoverIdx(idx)}
                    onBlur={() => setHoverIdx(null)}
                    onClick={() => {
                      if (clickable) onSelectPoint?.(pt.raw);
                    }}
                    onKeyDown={(e) => {
                      if (
                        clickable &&
                        (e.key === "Enter" || e.key === " ")
                      ) {
                        e.preventDefault();
                        onSelectPoint?.(pt.raw);
                      }
                    }}
                  />
                </g>
              );
            })}
          </svg>

          {/* Floating inspection tooltip */}
          {activePoint && activeCoord && (
            <div
              className="panel-elevated pointer-events-none absolute top-3 z-20 w-56 rounded-xl p-3 text-xs"
              style={{
                left:
                  activeCoord.x > width * 0.56
                    ? "12px"
                    : undefined,
                right:
                  activeCoord.x <= width * 0.56
                    ? "12px"
                    : undefined,
              }}
            >
              <div className="flex items-center justify-between gap-2">
                <span className="font-mono text-[11px] tabular-nums text-[var(--muted)]">
                  {formatDateTime(activePoint.raw.recorded_at)}
                </span>
                <Badge tone={statusTone(activePoint.raw.state)}>
                  {statusLabel(activePoint.raw.state)}
                </Badge>
              </div>
              <div className="mt-2 space-y-1 tabular-nums">
                <div className="flex items-center justify-between gap-2">
                  <span className="text-[var(--muted)]">
                    {chartMeta.primaryLabel}
                  </span>
                  <span className="font-semibold text-[var(--ink)]">
                    {activePoint.primary !== null
                      ? chartMeta.formatValue(activePoint.primary)
                      : "—"}
                  </span>
                </div>
                {chartMeta.secondaryLabel &&
                  activePoint.secondary !== null &&
                  activePoint.secondary !== undefined && (
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-[var(--muted)]">
                        {chartMeta.secondaryLabel}
                      </span>
                      <span className="font-medium text-[var(--ink-2)]">
                        {chartMeta.formatValue(activePoint.secondary)}
                      </span>
                    </div>
                  )}
                <div className="flex items-center justify-between gap-2 border-t border-[var(--line)] pt-1 text-[11px] text-[var(--muted)]">
                  <span>{t("健康节点")}</span>
                  <span className="font-medium text-[var(--ink-2)]">
                    {activePoint.raw.nodes_healthy} / {activePoint.raw.nodes_total}
                  </span>
                </div>
              </div>
              {onSelectPoint && activePoint.raw.task_id && (
                <div className="mt-2 flex items-center gap-1 text-[11px] font-medium text-[var(--brand-ink)]">
                  <span>{t("点击查看对应报告")}</span>
                  <ArrowUpRight className="h-3 w-3" />
                </div>
              )}
            </div>
          )}
        </div>
      )}
    </div>
  );
}
