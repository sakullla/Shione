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
  fallbackTotalNodes = false,
  speedUnit = DEFAULT_SPEED_UNIT,
  onSpeedUnitChange,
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
    ? download ? kpis.peakDownloadBurstMbps : kpis.peakUploadBurstMbps
    : highestAverage;

  return (
    <section aria-label={t("报告概览")}>
      {scopeLabel && <p className="mb-2 text-xs text-[var(--muted)]">{scopeLabel}</p>}
    <div
      className={`grid grid-cols-2 gap-3 ${
        routeOnly ? "" : kpis.hasServiceItems
          ? "sm:grid-cols-3 lg:grid-cols-5"
          : "sm:grid-cols-4"
      }`}
    >
      {/* 1. Availability Pass Rate */}
      <div className="card-surface relative overflow-hidden rounded-2xl px-4 py-3.5">
        <div className="flex items-center justify-between gap-1.5 text-[11.5px] font-semibold text-[var(--muted)]">
          <span className="inline-flex items-center gap-1.5">
            <span className="flex h-5.5 w-5.5 items-center justify-center rounded-lg bg-[var(--ok-soft)] text-[var(--ok)]">
              <CheckCircle2 className="h-3.5 w-3.5" />
            </span>
            <span>{routeOnly ? t("观测成功率") : t("可用率")}</span>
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
        <div className="flex items-center justify-between gap-1.5 text-[11.5px] font-semibold text-[var(--muted)]">
          <span>{routeOnly ? t("成功 / 异常观测") : t("正常 / 异常节点")}</span>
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
                {onShowIssues && kpis.issues > 0 ? (
                  <button type="button" onClick={onShowIssues}
                    className="font-semibold text-[var(--brand-ink)] underline underline-offset-4">
                    {t("查看异常节点")}
                  </button>
                ) : <>{t("节点总数")} {kpis.total}</>}
              </div>
            )}
          </>
        )}
      </div>

      {!routeOnly && <>
      {/* 3. Lowest & Average Latency */}
      <div className="card-surface relative overflow-hidden rounded-2xl px-4 py-3.5">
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
        <div className="flex items-center justify-between gap-1.5 text-[11.5px] font-semibold text-[var(--muted)]">
          <span className="inline-flex items-center gap-1.5">
            <span className="flex h-5.5 w-5.5 items-center justify-center rounded-lg bg-[var(--info-soft)] text-[var(--brand-2)]">
              <Gauge className="h-3.5 w-3.5" />
            </span>
            <span>
              {!download && !upload
                ? t("节点总数")
                : download
                  ? peak ? t("峰值下载") : t("最高下载均速")
                  : peak ? t("峰值上传") : t("最高上传均速")}
            </span>
          </span>
          {onSpeedUnitChange && (download || upload) && (
            <button type="button" onClick={() => onSpeedUnitChange(speedUnit === "MB/s" ? "Mbps" : "MB/s")}
              title={t("点击切换速度单位")}
              className="rounded-md border border-[var(--line-strong)] px-1.5 py-0.5 text-xs text-[var(--brand-ink)]">
              {speedUnit}
            </button>
          )}
        </div>
        {pending ? (
          <div className="skeleton-box mt-2.5 h-7 w-24 rounded-lg" />
        ) : (
          <>
            <div className="mt-2 flex flex-wrap items-baseline gap-1 tabular-nums">
              <span className="text-2xl font-bold tracking-tight text-[var(--ink)]">
                {download || upload ? formatSpeedCompactNumber(speed, speedUnit) : kpis.total}
              </span>
              {(download || upload) && <span className="text-xs text-[var(--muted)]">{speedUnit}</span>}
            </div>
            <div className="mt-1.5 flex flex-wrap gap-x-2 text-xs text-[var(--muted)] tabular-nums">
              {peak && hasAverage && (
                <span>{t("最高均速")} {formatSpeedCompactNumber(highestAverage, speedUnit)} {speedUnit}</span>
              )}
              {download && upload && (
                <span>{kpis.hasUploadPeak ? t("峰值上传") : t("最高上传均速")} {formatSpeedCompactNumber(
                  kpis.hasUploadPeak ? kpis.peakUploadBurstMbps : kpis.peakUploadMbps, speedUnit)} {speedUnit}</span>
              )}
            </div>
          </>
        )}
      </div>

      </>}
      {/* 5. Streaming / AI Unlock Overview */}
      {kpis.hasServiceItems && (
        <div className="card-surface relative col-span-2 overflow-hidden rounded-2xl px-4 py-3.5 sm:col-span-1">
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
    </section>
  );
}
