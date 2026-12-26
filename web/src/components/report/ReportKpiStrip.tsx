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

  return (
    <section
      aria-label={t("报告概览")}
      className="border-y border-[var(--line)] py-2.5"
    >
      <div className="flex flex-wrap items-center gap-x-5 gap-y-2 tabular-nums">
        {(scopeLabel || isActive) && (
          <div className="flex shrink-0 items-center gap-2 pr-1 sm:border-r sm:border-[var(--line)] sm:pr-4">
            {scopeLabel && (
              <span className="max-w-[180px] truncate text-xs font-medium text-[var(--ink-2)]">
                {scopeLabel}
              </span>
            )}
            {isActive && (
              <span className="inline-flex shrink-0 items-center gap-1.5 text-[11px] font-medium text-[var(--info)]">
                <span
                  className="h-1.5 w-1.5 rounded-full bg-current animate-pulse"
                  aria-hidden="true"
                />
                {t("实时")}
              </span>
            )}
          </div>
        )}

        {/* 1. Availability Pass Rate */}
        <div className="flex items-baseline gap-2">
          <span className="text-xs text-[var(--muted)]">
            {routeOnly ? t("观测成功率") : t("可用率")}
          </span>
          {pending ? (
            <span className="skeleton-box inline-block h-4 w-14 rounded align-middle" />
          ) : (
            <span className="inline-flex items-baseline gap-1">
              <span
                className="text-base font-semibold leading-none tracking-tight"
                style={{ color: kpis.rate !== null ? rateColor : "var(--ink)" }}
              >
                {kpis.rate !== null ? `${kpis.rate}%` : "—"}
              </span>
              <span className="text-xs text-[var(--muted)]">
                ({kpis.healthy}/{kpis.evaluated}
                {kpis.total > 0 && kpis.evaluated < kpis.total
                  ? ` · ${kpis.total}`
                  : ""}
                )
              </span>
            </span>
          )}
        </div>

        <span
          aria-hidden="true"
          className="hidden h-3.5 w-px bg-[var(--line)] sm:inline-block"
        />

        {/* 2. Healthy / Issue Nodes */}
        <div className="flex items-baseline gap-2">
          <span className="text-xs text-[var(--muted)]">
            {routeOnly ? t("成功 / 异常观测") : t("正常 / 异常")}
          </span>
          {pending ? (
            <span className="skeleton-box inline-block h-4 w-12 rounded align-middle" />
          ) : (
            <span className="inline-flex items-baseline gap-1.5">
              <span className="inline-flex items-baseline gap-0.5 text-base font-semibold leading-none tracking-tight">
                <span className="text-[var(--ok)]">{kpis.healthy}</span>
                <span className="text-xs font-normal text-[var(--muted)]">/</span>
                <span
                  className={
                    kpis.issues > 0 ? "text-[var(--bad)]" : "text-[var(--muted)]"
                  }
                >
                  {kpis.issues}
                </span>
              </span>
              {onShowIssues && kpis.issues > 0 && (
                <button
                  type="button"
                  onClick={onShowIssues}
                  className="text-xs font-medium text-[var(--brand-ink)] underline-offset-4 hover:underline"
                >
                  {t("查看异常节点")}
                </button>
              )}
            </span>
          )}
        </div>

        {!routeOnly && (
          <>
            <span
              aria-hidden="true"
              className="hidden h-3.5 w-px bg-[var(--line)] sm:inline-block"
            />

            {/* 3. Lowest & Average Latency */}
            <div className="flex items-baseline gap-2">
              <span className="text-xs text-[var(--muted)]">
                {t("最低延迟")}
              </span>
              {pending ? (
                <span className="skeleton-box inline-block h-4 w-12 rounded align-middle" />
              ) : (
                <span className="inline-flex items-baseline gap-1.5">
                  <span className="text-base font-semibold leading-none tracking-tight text-[var(--ink)]">
                    {kpis.fastestMs !== null ? kpis.fastestMs : "—"}
                    {kpis.fastestMs !== null && (
                      <span className="ml-0.5 text-xs font-normal text-[var(--muted)]">
                        ms
                      </span>
                    )}
                  </span>
                  {avgLatencyMs !== null && (
                    <span className="text-xs text-[var(--muted)]">
                      {t("平均")} {avgLatencyMs}ms
                    </span>
                  )}
                </span>
              )}
            </div>

            <span
              aria-hidden="true"
              className="hidden h-3.5 w-px bg-[var(--line)] sm:inline-block"
            />

            {/* 4. Peak Bandwidth (or Total Nodes fallback) */}
            <div className="flex items-baseline gap-2">
              <span className="text-xs text-[var(--muted)]">
                {!download && !upload
                  ? t("节点总数")
                  : download
                    ? peak
                      ? t("峰值下载")
                      : t("最高下载均速")
                    : peak
                      ? t("峰值上传")
                      : t("最高上传均速")}
              </span>
              {pending ? (
                <span className="skeleton-box inline-block h-4 w-16 rounded align-middle" />
              ) : (
                <span className="inline-flex flex-wrap items-baseline gap-1.5">
                  <span className="text-base font-semibold leading-none tracking-tight text-[var(--ink)]">
                    {download || upload
                      ? formatSpeedCompactNumber(speed, speedUnit)
                      : kpis.total}
                    {(download || upload) && (
                      <span className="ml-0.5 text-xs font-normal text-[var(--muted)]">
                        {speedUnit}
                      </span>
                    )}
                  </span>
                  {peak && hasAverage && (
                    <span className="text-xs text-[var(--muted)]">
                      {t("最高均速")}{" "}
                      {formatSpeedCompactNumber(highestAverage, speedUnit)}{" "}
                      {speedUnit}
                    </span>
                  )}
                  {download && upload && (
                    <span className="text-xs text-[var(--muted)]">
                      ↑{" "}
                      {formatSpeedCompactNumber(
                        kpis.hasUploadPeak
                          ? kpis.peakUploadBurstMbps
                          : kpis.peakUploadMbps,
                        speedUnit
                      )}{" "}
                      {speedUnit}
                    </span>
                  )}
                </span>
              )}
            </div>
          </>
        )}

        {/* 5. Streaming / AI Unlock Overview */}
        {!routeOnly && kpis.hasServiceItems && (
          <>
            <span
              aria-hidden="true"
              className="hidden h-3.5 w-px bg-[var(--line)] sm:inline-block"
            />
            <div className="flex items-baseline gap-2">
              <span className="text-xs text-[var(--muted)]">
                {t("解锁命中")}
              </span>
              {pending ? (
                <span className="skeleton-box inline-block h-4 w-14 rounded align-middle" />
              ) : (
                <span className="inline-flex items-baseline gap-1">
                  <span className="text-base font-semibold leading-none tracking-tight text-[var(--brand-ink)]">
                    {kpis.totalUnlocks}
                  </span>
                  <span className="text-xs text-[var(--muted)]">
                    ({t("{0} 节点解锁", kpis.unlockedNodes)})
                  </span>
                </span>
              )}
            </div>
          </>
        )}
      </div>
    </section>
  );
}
