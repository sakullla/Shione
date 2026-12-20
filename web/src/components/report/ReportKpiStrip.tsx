import React, { useMemo } from "react";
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
  /** Accepted for caller compatibility; speed unit switcher lives in NodeResultsTable. */
  onSpeedUnitChange?: (unit: SpeedUnit) => void;
  colorScales?: ResolvedColorScales;
  onShowIssues?: () => void;
  scopeLabel?: string;
  routeOnly?: boolean;
}

export function ReportKpiStrip<
  M extends ReportMeasurementLike = ReportMeasurementLike,
  N extends ReportNetworkLike = ReportNetworkLike,
>({
  kpis,
  rows,
  isActive = false,
  pending = false,
  speedUnit = DEFAULT_SPEED_UNIT,
  colorScales,
  onShowIssues,
  scopeLabel,
  routeOnly,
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
      if (Number.isFinite(r.minLatency) && r.minLatency >= 0) {
        sum += r.minLatency;
        count++;
      }
    }
    return count > 0 ? Math.round(sum / count) : null;
  }, [rows]);

  const rateColor =
    kpis.rate === null ? "var(--muted)" : getRateTone(scales, kpis.rate);

  const download = kpis.hasDownload || kpis.hasDownloadPeak;
  const upload = kpis.hasUpload || kpis.hasUploadPeak;
  const peak = download ? kpis.hasDownloadPeak : kpis.hasUploadPeak;
  const highestAverage = download ? kpis.peakMbps : kpis.peakUploadMbps;
  const hasAverage = download ? kpis.hasDownload : kpis.hasUpload;
  const speed = peak
    ? download
      ? kpis.peakDownloadBurstMbps
      : kpis.peakUploadBurstMbps
    : highestAverage;

  const gridCols = routeOnly
    ? "grid-cols-2"
    : kpis.hasServiceItems
      ? "grid-cols-2 sm:grid-cols-3 lg:grid-cols-5"
      : "grid-cols-2 sm:grid-cols-4";

  return (
    <section aria-label={t("报告概览")}>
      <div className="card-surface overflow-hidden rounded-2xl">
        {(scopeLabel || isActive) && (
          <div className="flex items-center justify-between gap-2 border-b border-[var(--line)] bg-[var(--surface-2)]/35 px-3.5 py-2 sm:px-4">
            <span className="truncate text-[11.5px] font-medium text-[var(--ink-2)]">
              {scopeLabel || t("报告概览")}
            </span>
            {isActive && (
              <span className="inline-flex shrink-0 items-center gap-1 rounded-full bg-[var(--info-soft,var(--brand-soft))] px-2 py-0.5 text-[10.5px] font-semibold text-[var(--info)]">
                <span className="h-1.5 w-1.5 rounded-full bg-current animate-pulse" aria-hidden="true" />
                {t("实时")}
              </span>
            )}
          </div>
        )}
        <div className={`grid -mb-px -mr-px ${gridCols}`}>
          {/* 1. Availability Pass Rate */}
          <div className="border-b border-r border-[var(--line)] px-3.5 py-2.5 sm:px-4 sm:py-3">
          <div className="text-[11.5px] font-medium text-[var(--muted)]">
            {routeOnly ? t("观测成功率") : t("可用率")}
          </div>
          {pending ? (
            <div className="skeleton-box mt-2 h-6 w-20 rounded-md" />
          ) : (
            <>
              <div className="mt-1 flex items-baseline gap-1.5 tabular-nums">
                <span
                  className="text-xl font-bold leading-none tracking-tight"
                  style={{ color: kpis.rate !== null ? rateColor : "var(--ink)" }}
                >
                  {kpis.rate !== null ? `${kpis.rate}%` : "—"}
                </span>
                <span className="text-xs text-[var(--muted)]">
                  {kpis.healthy}/{kpis.evaluated}
                </span>
              </div>
              {kpis.total > 0 && kpis.evaluated < kpis.total && (
                <div className="mt-1 text-[11px] text-[var(--muted)] tabular-nums">
                  {t("共 {0} 节点", kpis.total)}
                </div>
              )}
            </>
          )}
        </div>

        {/* 2. Healthy / Issue Nodes */}
        <div className="border-b border-r border-[var(--line)] px-3.5 py-2.5 sm:px-4 sm:py-3">
          <div className="text-[11.5px] font-medium text-[var(--muted)]">
            {routeOnly ? t("成功 / 异常观测") : t("正常 / 异常节点")}
          </div>
          {pending ? (
            <div className="skeleton-box mt-2 h-6 w-16 rounded-md" />
          ) : (
            <>
              <div className="mt-1 flex items-baseline gap-1 tabular-nums">
                <span className="text-xl font-bold leading-none tracking-tight text-[var(--ok)]">
                  {kpis.healthy}
                </span>
                <span className="text-xs text-[var(--muted)]">/</span>
                <span
                  className={`text-xl font-bold leading-none tracking-tight ${
                    kpis.issues > 0 ? "text-[var(--bad)]" : "text-[var(--muted)]"
                  }`}
                >
                  {kpis.issues}
                </span>
              </div>
              {kpis.total > 0 && (
                <div className="mt-1 text-[11px] text-[var(--muted)] tabular-nums">
                  {onShowIssues && kpis.issues > 0 ? (
                    <button
                      type="button"
                      onClick={onShowIssues}
                      className="font-medium text-[var(--brand-ink)] hover:underline underline-offset-4"
                    >
                      {t("查看异常节点")}
                    </button>
                  ) : (
                    <>
                      {t("节点总数")} {kpis.total}
                    </>
                  )}
                </div>
              )}
            </>
          )}
        </div>

        {!routeOnly && (
          <>
            {/* 3. Lowest & Average Latency */}
            <div className="border-b border-r border-[var(--line)] px-3.5 py-2.5 sm:px-4 sm:py-3">
              <div className="text-[11.5px] font-medium text-[var(--muted)]">
                {t("最低延迟")}
              </div>
              {pending ? (
                <div className="skeleton-box mt-2 h-6 w-16 rounded-md" />
              ) : (
                <>
                  <div className="mt-1 flex items-baseline gap-1 tabular-nums">
                    <span className="text-xl font-bold leading-none tracking-tight text-[var(--ink)]">
                      {kpis.fastestMs !== null ? kpis.fastestMs : "—"}
                    </span>
                    {kpis.fastestMs !== null && (
                      <span className="text-xs text-[var(--muted)]">ms</span>
                    )}
                  </div>
                  {avgLatencyMs !== null && (
                    <div className="mt-1 text-[11px] text-[var(--muted)] tabular-nums">
                      {t("平均延迟")} {avgLatencyMs} ms
                    </div>
                  )}
                </>
              )}
            </div>

            {/* 4. Peak Bandwidth (or Total Nodes fallback) */}
            <div className="border-b border-r border-[var(--line)] px-3.5 py-2.5 sm:px-4 sm:py-3">
              <div className="text-[11.5px] font-medium text-[var(--muted)]">
                {!download && !upload
                  ? t("节点总数")
                  : download
                    ? peak
                      ? t("峰值下载")
                      : t("最高下载均速")
                    : peak
                      ? t("峰值上传")
                      : t("最高上传均速")}
              </div>
              {pending ? (
                <div className="skeleton-box mt-2 h-6 w-20 rounded-md" />
              ) : (
                <>
                  <div className="mt-1 flex flex-wrap items-baseline gap-1 tabular-nums">
                    <span className="text-xl font-bold leading-none tracking-tight text-[var(--ink)]">
                      {download || upload
                        ? formatSpeedCompactNumber(speed, speedUnit)
                        : kpis.total}
                    </span>
                    {(download || upload) && (
                      <span className="text-xs text-[var(--muted)]">
                        {speedUnit}
                      </span>
                    )}
                  </div>
                  {(peak && hasAverage) || (download && upload) ? (
                    <div className="mt-1 flex flex-wrap gap-x-2 gap-y-0.5 text-[11px] text-[var(--muted)] tabular-nums">
                      {peak && hasAverage && (
                        <span>
                          {t("最高均速")}{" "}
                          {formatSpeedCompactNumber(highestAverage, speedUnit)}{" "}
                          {speedUnit}
                        </span>
                      )}
                      {download && upload && (
                        <span>
                          {kpis.hasUploadPeak
                            ? t("峰值上传")
                            : t("最高上传均速")}{" "}
                          {formatSpeedCompactNumber(
                            kpis.hasUploadPeak
                              ? kpis.peakUploadBurstMbps
                              : kpis.peakUploadMbps,
                            speedUnit
                          )}{" "}
                          {speedUnit}
                        </span>
                      )}
                    </div>
                  ) : null}
                </>
              )}
            </div>
          </>
        )}

        {/* 5. Streaming / AI Unlock Overview */}
        {kpis.hasServiceItems && (
          <div className="col-span-2 border-b border-r border-[var(--line)] px-3.5 py-2.5 sm:col-span-1 sm:px-4 sm:py-3">
            <div className="text-[11.5px] font-medium text-[var(--muted)]">
              {t("解锁命中")}
            </div>
            {pending ? (
              <div className="skeleton-box mt-2 h-6 w-20 rounded-md" />
            ) : (
              <div className="mt-1 flex items-baseline gap-1.5 tabular-nums">
                <span className="text-xl font-bold leading-none tracking-tight text-[var(--brand-ink)]">
                  {kpis.totalUnlocks}
                </span>
                <span className="text-xs text-[var(--muted)]">
                  {t("{0} 节点解锁", kpis.unlockedNodes)}
                </span>
              </div>
            )}
          </div>
        )}
        </div>
      </div>
    </section>
  );
}
