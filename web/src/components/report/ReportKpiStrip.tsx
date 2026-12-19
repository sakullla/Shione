import React, { useMemo } from "react";
import {
  Activity,
  CheckCircle2,
  Gauge,
  Sparkles,
  Timer,
} from "lucide-react";
import { t } from "@/i18n";
import {
  type NormalizedReportRow,
  type ReportKpis,
  type ReportMeasurementLike,
  type ReportNetworkLike,
} from "@/lib/reportMetrics";
import {
  DEFAULT_DARK_COLOR_SCALES,
  DEFAULT_LIGHT_COLOR_SCALES,
  getRateTone,
  type ResolvedColorScales,
} from "@/lib/colorScales";
import {
  DEFAULT_SPEED_UNIT,
  formatSpeedCompactNumber,
  type SpeedUnit,
} from "@/lib/speedUnit";

export interface ReportKpiStripProps<
  M extends ReportMeasurementLike = ReportMeasurementLike,
  N extends ReportNetworkLike = ReportNetworkLike,
> {
  kpis: ReportKpis;
  rows?: readonly NormalizedReportRow<M, N>[];
  isActive?: boolean;
  pending?: boolean;
  /** When true and no download speed is present, show total nodes in the 4th tile. */
  fallbackTotalNodes?: boolean;
  speedUnit?: SpeedUnit;
  onSpeedUnitChange?: (unit: SpeedUnit) => void;
  colorScales?: ResolvedColorScales;
}

export function ReportKpiStrip<
  M extends ReportMeasurementLike = ReportMeasurementLike,
  N extends ReportNetworkLike = ReportNetworkLike,
>({
  kpis,
  rows,
  isActive = false,
  pending = false,
  fallbackTotalNodes = false,
  speedUnit = DEFAULT_SPEED_UNIT,
  onSpeedUnitChange,
  colorScales,
}: ReportKpiStripProps<M, N>) {
  const scales =
    colorScales ||
    (typeof document !== "undefined" &&
    document.documentElement.getAttribute("data-theme") === "dark"
      ? DEFAULT_DARK_COLOR_SCALES
      : DEFAULT_LIGHT_COLOR_SCALES);
  const avgLatencyMs = useMemo(() => {
    if (!rows || rows.length === 0) return null;
    let sum = 0;
    let count = 0;
    for (const r of rows) {
      if (Number.isFinite(r.minLatency) && r.minLatency > 0) {
        sum += r.minLatency;
        count++;
      }
    }
    return count > 0 ? Math.round(sum / count) : null;
  }, [rows]);

  const rateColor =
    kpis.rate === null ? "var(--muted)" : getRateTone(scales, kpis.rate);

  return (
    <div
      className={`grid grid-cols-2 gap-3 ${
        kpis.hasServiceItems
          ? "sm:grid-cols-3 lg:grid-cols-5"
          : "sm:grid-cols-4"
      }`}
    >
      {/* 1. Availability Pass Rate */}
      <div className="card-surface relative overflow-hidden rounded-2xl px-4 py-3.5">
        <div
          aria-hidden="true"
          className="absolute inset-x-0 top-0 h-[2.5px] opacity-90"
          style={{ backgroundColor: rateColor }}
        />
        <div className="flex items-center justify-between gap-1.5 text-[11.5px] font-semibold text-[var(--muted)]">
          <span className="inline-flex items-center gap-1.5">
            <span className="flex h-5.5 w-5.5 items-center justify-center rounded-lg bg-[var(--ok-soft)] text-[var(--ok)]">
              <CheckCircle2 className="h-3.5 w-3.5" />
            </span>
            <span>{t("可用率")}</span>
          </span>
          {isActive && (
            <span className="inline-flex items-center gap-1 rounded-full bg-[var(--info-soft)] px-1.5 py-px text-[10px] font-semibold text-[var(--info)]">
              <Activity className="h-2.5 w-2.5 animate-pulse" />
              {t("实时")}
            </span>
          )}
        </div>
        {pending ? (
          <div className="skeleton-box mt-2.5 h-7 w-24 rounded-lg" />
        ) : (
          <>
            <div className="mt-2 flex items-baseline gap-2 tabular-nums">
              <span className="text-2xl font-bold tracking-tight text-[var(--ink)]">
                {kpis.rate !== null ? `${kpis.rate}%` : "—"}
              </span>
              <span className="text-xs font-medium text-[var(--muted)]">
                {kpis.healthy}/{kpis.evaluated}
              </span>
            </div>
            {kpis.rate !== null && (
              <div className="mt-2.5 h-1.5 w-full overflow-hidden rounded-full bg-[var(--surface-2)]">
                <div
                  className="h-full rounded-full transition-[width] duration-300"
                  style={{
                    width: `${kpis.rate}%`,
                    backgroundColor: rateColor,
                  }}
                />
              </div>
            )}
          </>
        )}
      </div>

      {/* 2. Healthy / Issue Nodes */}
      <div className="card-surface relative overflow-hidden rounded-2xl px-4 py-3.5">
        <div
          aria-hidden="true"
          className="absolute inset-x-0 top-0 h-[2.5px] bg-gradient-to-r from-[var(--ok)] to-[var(--brand)] opacity-80"
        />
        <div className="flex items-center justify-between gap-1.5 text-[11.5px] font-semibold text-[var(--muted)]">
          <span>{t("正常 / 异常节点")}</span>
          {isActive && (
            <span className="text-[10px] font-semibold text-[var(--info)]">
              {t("实时")}
            </span>
          )}
        </div>
        {pending ? (
          <div className="skeleton-box mt-2.5 h-7 w-20 rounded-lg" />
        ) : (
          <>
            <div className="mt-2 flex items-baseline gap-1.5 tabular-nums">
              <span className="text-2xl font-bold tracking-tight text-[var(--ok)]">
                {kpis.healthy}
              </span>
              <span className="text-sm font-medium text-[var(--muted)]">/</span>
              <span
                className={`text-2xl font-bold tracking-tight ${
                  kpis.issues > 0 ? "text-[var(--bad)]" : "text-[var(--muted)]"
                }`}
              >
                {kpis.issues}
              </span>
            </div>
            {kpis.total > 0 && (
              <div className="mt-1.5 text-[11px] text-[var(--muted)] tabular-nums">
                {t("节点总数")} {kpis.total}
              </div>
            )}
          </>
        )}
      </div>

      {/* 3. Lowest & Average Latency */}
      <div className="card-surface relative overflow-hidden rounded-2xl px-4 py-3.5">
        <div
          aria-hidden="true"
          className="absolute inset-x-0 top-0 h-[2.5px] bg-gradient-to-r from-[var(--brand)] to-[var(--brand-2)] opacity-85"
        />
        <div className="flex items-center gap-1.5 text-[11.5px] font-semibold text-[var(--muted)]">
          <span className="flex h-5.5 w-5.5 items-center justify-center rounded-lg bg-[var(--brand-soft)] text-[var(--brand)]">
            <Timer className="h-3.5 w-3.5" />
          </span>
          <span>{t("最低延迟")}</span>
        </div>
        {pending ? (
          <div className="skeleton-box mt-2.5 h-7 w-20 rounded-lg" />
        ) : (
          <>
            <div className="mt-2 flex items-baseline gap-1 tabular-nums">
              <span className="text-2xl font-bold tracking-tight text-[var(--ink)]">
                {kpis.fastestMs !== null ? kpis.fastestMs : "—"}
              </span>
              {kpis.fastestMs !== null && (
                <span className="text-xs font-medium text-[var(--muted)]">
                  ms
                </span>
              )}
            </div>
            {avgLatencyMs !== null && (
              <div className="mt-1.5 text-[11px] text-[var(--muted)] tabular-nums">
                {t("平均延迟")} {avgLatencyMs} ms
              </div>
            )}
          </>
        )}
      </div>

      {/* 4. Peak Bandwidth (or Total Nodes fallback) */}
      <div className="card-surface relative overflow-hidden rounded-2xl px-4 py-3.5">
        <div
          aria-hidden="true"
          className="absolute inset-x-0 top-0 h-[2.5px] bg-gradient-to-r from-[var(--brand-2)] to-[var(--brand-3)] opacity-85"
        />
        <div className="flex items-center justify-between gap-1.5 text-[11.5px] font-semibold text-[var(--muted)]">
          <span className="inline-flex items-center gap-1.5">
            <span className="flex h-5.5 w-5.5 items-center justify-center rounded-lg bg-[var(--info-soft)] text-[var(--brand-2)]">
              <Gauge className="h-3.5 w-3.5" />
            </span>
            <span>
              {fallbackTotalNodes && kpis.peakMbps <= 0 && kpis.peakUploadMbps <= 0
                ? t("节点总数")
                : t("峰值下载")}
            </span>
          </span>
          {onSpeedUnitChange &&
            (kpis.peakMbps > 0 || kpis.peakUploadMbps > 0 || !fallbackTotalNodes) && (
              <button
                type="button"
                onClick={() =>
                  onSpeedUnitChange(speedUnit === "MB/s" ? "Mbps" : "MB/s")
                }
                title={t("点击切换速度单位")}
                className="rounded-md border border-[var(--line)] bg-[var(--surface-2)]/75 px-1.5 py-0.5 font-mono text-[10px] font-semibold text-[var(--ink-2)] transition-colors hover:border-[var(--brand-line)] hover:text-[var(--brand-ink)]"
              >
                {speedUnit}
              </button>
            )}
        </div>
        {pending ? (
          <div className="skeleton-box mt-2.5 h-7 w-24 rounded-lg" />
        ) : fallbackTotalNodes && kpis.peakMbps <= 0 && kpis.peakUploadMbps <= 0 ? (
          <div className="mt-2 text-2xl font-bold tracking-tight tabular-nums text-[var(--ink)]">
            {kpis.total || "—"}
          </div>
        ) : (
          <>
            <div className="mt-2 flex items-baseline gap-1 tabular-nums">
              <span className="text-2xl font-bold tracking-tight text-[var(--ink)]">
                {kpis.peakDownloadBurstMbps > 0 || kpis.peakMbps > 0
                  ? formatSpeedCompactNumber(
                      Math.max(kpis.peakDownloadBurstMbps || 0, kpis.peakMbps),
                      speedUnit
                    )
                  : "—"}
              </span>
              {(kpis.peakDownloadBurstMbps > 0 || kpis.peakMbps > 0) && (
                <span className="text-xs font-medium text-[var(--muted)]">
                  {speedUnit}
                </span>
              )}
            </div>
            {(kpis.peakUploadMbps > 0 ||
              (kpis.peakDownloadBurstMbps > kpis.peakMbps * 1.05 &&
                kpis.peakMbps > 0)) && (
              <div className="mt-1.5 flex flex-wrap items-center gap-x-2 text-[11px] text-[var(--muted)] tabular-nums">
                {kpis.peakDownloadBurstMbps > kpis.peakMbps * 1.05 &&
                  kpis.peakMbps > 0 && (
                    <span>
                      {t("均速")} {formatSpeedCompactNumber(kpis.peakMbps, speedUnit)}{" "}
                      {speedUnit}
                    </span>
                  )}
                {(kpis.peakUploadBurstMbps > 0 || kpis.peakUploadMbps > 0) && (
                  <span>
                    ↑{" "}
                    {formatSpeedCompactNumber(
                      Math.max(
                        kpis.peakUploadBurstMbps || 0,
                        kpis.peakUploadMbps
                      ),
                      speedUnit
                    )}{" "}
                    {speedUnit}
                  </span>
                )}
              </div>
            )}
          </>
        )}
      </div>

      {/* 5. Streaming / AI Unlock Overview */}
      {kpis.hasServiceItems && (
        <div className="card-surface relative col-span-2 overflow-hidden rounded-2xl px-4 py-3.5 sm:col-span-1">
          <div aria-hidden="true" className="prism-ribbon absolute inset-x-0 top-0 opacity-90" />
          <div className="flex items-center gap-1.5 text-[11.5px] font-semibold text-[var(--muted)]">
            <span className="flex h-5.5 w-5.5 items-center justify-center rounded-lg bg-[var(--brand-soft)] text-[var(--brand)]">
              <Sparkles className="h-3.5 w-3.5" />
            </span>
            <span>{t("解锁命中")}</span>
          </div>
          {pending ? (
            <div className="skeleton-box mt-2.5 h-7 w-24 rounded-lg" />
          ) : (
            <>
              <div className="mt-2 flex items-baseline gap-2 tabular-nums">
                <span className="text-2xl font-bold tracking-tight text-[var(--brand-ink)]">
                  {kpis.totalUnlocks}
                </span>
                <span className="text-xs font-medium text-[var(--muted)]">
                  {t("{0} 节点解锁", kpis.unlockedNodes)}
                </span>
              </div>
            </>
          )}
        </div>
      )}
    </div>
  );
}
