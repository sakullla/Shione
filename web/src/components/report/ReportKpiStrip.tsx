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
  speedUnit?: SpeedUnit;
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

  // 5-tile strip uses a 6-col mid grid (3 equal cards on row 1, 2 equal wide cards on row 2)
  // so sm-md viewports never leave an orphan 3+2 empty slot.
  const isFiveTile = !routeOnly && kpis.hasServiceItems;
  const gridCols = routeOnly
    ? "grid-cols-2"
    : isFiveTile
      ? "grid-cols-2 sm:grid-cols-6 lg:grid-cols-5"
      : "grid-cols-2 sm:grid-cols-4";
  const topRowSpan = isFiveTile ? "sm:col-span-2 lg:col-span-1" : "";
  const fourthTileSpan = isFiveTile ? "sm:col-span-3 lg:col-span-1" : "";

  return (
    <section aria-label={t("报告概览")}>
      <div className="card-surface overflow-hidden rounded-xl">
        {(scopeLabel || isActive) && (
          <div className="flex items-center justify-between gap-2 border-b border-[var(--line)] bg-[var(--surface-2)]/40 px-4 py-2">
            <span className="truncate text-xs font-medium text-[var(--ink-2)]">
              {scopeLabel || t("报告概览")}
            </span>
            {isActive && (
              <span className="inline-flex shrink-0 items-center gap-1.5 rounded-md bg-[var(--info-soft)] px-2 py-0.5 text-[11px] font-medium text-[var(--info)]">
                <span className="h-1.5 w-1.5 rounded-full bg-current animate-pulse" aria-hidden="true" />
                {t("实时")}
              </span>
            )}
          </div>
        )}
        <div className={`grid -mb-px -mr-px ${gridCols}`}>
          {/* 1. Availability Pass Rate */}
          <div className={`border-b border-r border-[var(--line)] px-4 py-3 ${topRowSpan}`}>
            <div className="text-xs font-medium text-[var(--muted)]">
              {routeOnly ? t("观测成功率") : t("可用率")}
            </div>
            {pending ? (
              <div className="skeleton-box mt-2 h-6 w-20 rounded-md" />
            ) : (
              <>
                <div className="mt-1.5 flex items-baseline gap-1.5 tabular-nums">
                  <span
                    className="text-xl font-semibold leading-none tracking-tight sm:text-[22px]"
                    style={{ color: kpis.rate !== null ? rateColor : "var(--ink)" }}
                  >
                    {kpis.rate !== null ? `${kpis.rate}%` : "—"}
                  </span>
                  <span className="text-xs text-[var(--muted)]">
                    {kpis.healthy}/{kpis.evaluated}
                  </span>
                </div>
                {kpis.total > 0 && kpis.evaluated < kpis.total && (
                  <div className="mt-1 text-xs text-[var(--muted)] tabular-nums">
                    {t("共 {0} 节点", kpis.total)}
                  </div>
                )}
              </>
            )}
          </div>

          {/* 2. Healthy / Issue Nodes */}
          <div className={`border-b border-r border-[var(--line)] px-4 py-3 ${topRowSpan}`}>
            <div className="text-xs font-medium text-[var(--muted)]">
              {routeOnly ? t("成功 / 异常观测") : t("正常 / 异常节点")}
            </div>
            {pending ? (
              <div className="skeleton-box mt-2 h-6 w-16 rounded-md" />
            ) : (
              <>
                <div className="mt-1.5 flex items-baseline gap-1 tabular-nums">
                  <span className="text-xl font-semibold leading-none tracking-tight text-[var(--ok)] sm:text-[22px]">
                    {kpis.healthy}
                  </span>
                  <span className="text-xs text-[var(--muted)]">/</span>
                  <span
                    className={`text-xl font-semibold leading-none tracking-tight sm:text-[22px] ${
                      kpis.issues > 0 ? "text-[var(--bad)]" : "text-[var(--muted)]"
                    }`}
                  >
                    {kpis.issues}
                  </span>
                </div>
                {kpis.total > 0 && (
                  <div className="mt-1 text-xs text-[var(--muted)] tabular-nums">
                    {onShowIssues && kpis.issues > 0 ? (
                      <button
                        type="button"
                        onClick={onShowIssues}
                        className="font-medium text-[var(--brand-ink)] underline-offset-4 hover:underline"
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
              <div className={`border-b border-r border-[var(--line)] px-4 py-3 ${topRowSpan}`}>
                <div className="text-xs font-medium text-[var(--muted)]">
                  {t("最低延迟")}
                </div>
                {pending ? (
                  <div className="skeleton-box mt-2 h-6 w-16 rounded-md" />
                ) : (
                  <>
                    <div className="mt-1.5 flex items-baseline gap-1 tabular-nums">
                      <span className="text-xl font-semibold leading-none tracking-tight text-[var(--ink)] sm:text-[22px]">
                        {kpis.fastestMs !== null ? kpis.fastestMs : "—"}
                      </span>
                      {kpis.fastestMs !== null && (
                        <span className="text-xs text-[var(--muted)]">ms</span>
                      )}
                    </div>
                    {avgLatencyMs !== null && (
                      <div className="mt-1 text-xs text-[var(--muted)] tabular-nums">
                        {t("平均延迟")} {avgLatencyMs} ms
                      </div>
                    )}
                  </>
                )}
              </div>

              {/* 4. Peak Bandwidth (or Total Nodes fallback) */}
              <div className={`border-b border-r border-[var(--line)] px-4 py-3 ${fourthTileSpan}`}>
                <div className="text-xs font-medium text-[var(--muted)]">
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
                    <div className="mt-1.5 flex flex-wrap items-baseline gap-1 tabular-nums">
                      <span className="text-xl font-semibold leading-none tracking-tight text-[var(--ink)] sm:text-[22px]">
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
                      <div className="mt-1 flex flex-wrap gap-x-2 gap-y-0.5 text-xs text-[var(--muted)] tabular-nums">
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
            <div
              className={`col-span-2 border-b border-r border-[var(--line)] px-4 py-3 ${fourthTileSpan}`}
            >
              <div className="text-xs font-medium text-[var(--muted)]">
                {t("解锁命中")}
              </div>
              {pending ? (
                <div className="skeleton-box mt-2 h-6 w-20 rounded-md" />
              ) : (
                <div className="mt-1.5 flex items-baseline gap-1.5 tabular-nums">
                  <span className="text-xl font-semibold leading-none tracking-tight text-[var(--brand-ink)] sm:text-[22px]">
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
