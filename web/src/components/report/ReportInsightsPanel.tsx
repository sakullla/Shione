import React, { useMemo, useState } from "react";
import {
  ChevronDown,
  ChevronRight,
  ChevronUp,
  Gauge,
  Globe,
  Layers,
  Sparkles,
  Timer,
  Trophy,
  X,
  Zap,
} from "lucide-react";
import { t } from "@/i18n";
import { FlagSprite, FlagText } from "@/components/FlagText";
import { LatencyBadge, SpeedHeatBadge } from "@/components/NodeMetricBadges";
import { Badge } from "@/components/ui";
import { parseFlagCode } from "@/lib/flags";
import {
  formatNetworkSummary,
  type NormalizedReportRow,
  type ReportMeasurementLike,
  type ReportNetworkLike,
} from "@/lib/reportMetrics";
import { DEFAULT_SPEED_UNIT, type SpeedUnit } from "@/lib/speedUnit";
import type { ResolvedColorScales } from "@/lib/colorScales";

export type InsightLatencyBucket = "fast" | "medium" | "slow" | "high";

export type InsightFacetFilter =
  | { kind: "region"; key: string; label: string }
  | { kind: "protocol"; key: string; label: string }
  | { kind: "latency"; key: InsightLatencyBucket; label: string };

export interface ExitRegionInfo {
  key: string;
  label: string;
  flagCode: string | null;
}

export function getRowExitRegion<
  M extends ReportMeasurementLike = ReportMeasurementLike,
  N extends ReportNetworkLike = ReportNetworkLike,
>(
  row: NormalizedReportRow<M, N>,
  lang: string = "zh"
): ExitRegionInfo | null {
  const net = row.exitNetwork;
  if (!net) return null;
  const flagCode = parseFlagCode(net.country || net.flag);
  const summary = formatNetworkSummary(net, lang, "");
  const label = (summary.region || net.country || "").trim();
  if (!label && !flagCode) return null;
  const key = flagCode ? flagCode.toUpperCase() : label.toLowerCase();
  return {
    key,
    label: label || flagCode || "",
    flagCode,
  };
}

export function matchesInsightFacet<
  M extends ReportMeasurementLike = ReportMeasurementLike,
  N extends ReportNetworkLike = ReportNetworkLike,
>(
  row: NormalizedReportRow<M, N>,
  facet: InsightFacetFilter | null | undefined,
  lang: string = "zh"
): boolean {
  if (!facet) return true;
  if (facet.kind === "region") {
    const reg = getRowExitRegion(row, lang);
    return Boolean(reg && reg.key === facet.key);
  }
  if (facet.kind === "protocol") {
    return (row.protocol || "").trim().toLowerCase() === facet.key;
  }
  if (facet.kind === "latency") {
    if (!Number.isFinite(row.minLatency) || row.minLatency < 0) return false;
    switch (facet.key) {
      case "fast":
        return row.minLatency < 80;
      case "medium":
        return row.minLatency >= 80 && row.minLatency < 180;
      case "slow":
        return row.minLatency >= 180 && row.minLatency < 350;
      case "high":
        return row.minLatency >= 350;
    }
  }
  return true;
}

export interface ReportInsightsPanelProps<
  M extends ReportMeasurementLike = ReportMeasurementLike,
  N extends ReportNetworkLike = ReportNetworkLike,
> {
  rows: readonly NormalizedReportRow<M, N>[];
  lang?: string;
  speedUnit?: SpeedUnit;
  colorScales?: ResolvedColorScales;
  activeFacet?: InsightFacetFilter | null;
  onToggleFacet?: (facet: InsightFacetFilter | null) => void;
  onSelectNode?: (nodeId: string) => void;
}

function isSameFacet(
  a: InsightFacetFilter | null | undefined,
  b: InsightFacetFilter
): boolean {
  return Boolean(a && a.kind === b.kind && a.key === b.key);
}

export function ReportInsightsPanel<
  M extends ReportMeasurementLike = ReportMeasurementLike,
  N extends ReportNetworkLike = ReportNetworkLike,
>({
  rows,
  lang = "zh",
  speedUnit = DEFAULT_SPEED_UNIT,
  colorScales,
  activeFacet,
  onToggleFacet,
  onSelectNode,
}: ReportInsightsPanelProps<M, N>) {
  const [expanded, setExpanded] = useState(false);

  const insights = useMemo(() => {
    let bestLatencyRow: NormalizedReportRow<M, N> | null = null;
    let bestSpeedRow: NormalizedReportRow<M, N> | null = null;
    type SpeedBasis =
      | "download_avg"
      | "download_peak"
      | "upload_avg"
      | "upload_peak"
      | null;
    let bestSpeedValue = 0;
    let bestUnlockRow: NormalizedReportRow<M, N> | null = null;

    const regionMap = new Map<
      string,
      { key: string; label: string; flagCode: string | null; count: number; healthy: number }
    >();
    const protoMap = new Map<string, { key: string; label: string; count: number }>();
    const latencyBuckets: Record<InsightLatencyBucket, number> = {
      fast: 0,
      medium: 0,
      slow: 0,
      high: 0,
    };
    let latencyTotal = 0;

    // Determine a single table-wide comparison metric so average speed and burst peak
    // are never mixed across rows.
    let hasDownloadAvg = false;
    let hasDownloadPeak = false;
    let hasUploadAvg = false;
    let hasUploadPeak = false;
    for (const r of rows) {
      if (r.maxDownload > 0) hasDownloadAvg = true;
      if (r.peakDownload > 0) hasDownloadPeak = true;
      if (r.maxUpload > 0) hasUploadAvg = true;
      if (r.peakUpload > 0) hasUploadPeak = true;
    }
    const bestSpeedBasis: SpeedBasis = hasDownloadAvg
      ? "download_avg"
      : hasDownloadPeak
        ? "download_peak"
        : hasUploadAvg
          ? "upload_avg"
          : hasUploadPeak
            ? "upload_peak"
            : null;

    for (const r of rows) {
      // Top lowest latency (prefer healthy nodes, fallback to any valid ms)
      if (Number.isFinite(r.minLatency) && r.minLatency >= 0) {
        latencyTotal++;
        if (r.minLatency < 80) latencyBuckets.fast++;
        else if (r.minLatency < 180) latencyBuckets.medium++;
        else if (r.minLatency < 350) latencyBuckets.slow++;
        else latencyBuckets.high++;

        if (
          !bestLatencyRow ||
          (r.healthy && !bestLatencyRow.healthy) ||
          (r.healthy === bestLatencyRow.healthy && r.minLatency < bestLatencyRow.minLatency)
        ) {
          bestLatencyRow = r;
        }
      }

      // Top highest speed (strictly using the single table-wide speed basis)
      const spd =
        bestSpeedBasis === "download_avg"
          ? r.maxDownload
          : bestSpeedBasis === "download_peak"
            ? r.peakDownload
            : bestSpeedBasis === "upload_avg"
              ? r.maxUpload
              : bestSpeedBasis === "upload_peak"
                ? r.peakUpload
                : 0;
      if (
        spd > 0 &&
        (spd > bestSpeedValue ||
          (spd === bestSpeedValue &&
            bestSpeedRow !== null &&
            r.minLatency < bestSpeedRow.minLatency))
      ) {
        bestSpeedValue = spd;
        bestSpeedRow = r;
      }

      // Top most unlocks
      if (r.unlockCount > 0) {
        if (
          !bestUnlockRow ||
          r.unlockCount > bestUnlockRow.unlockCount ||
          (r.unlockCount === bestUnlockRow.unlockCount &&
            r.minLatency < bestUnlockRow.minLatency)
        ) {
          bestUnlockRow = r;
        }
      }

      // Exit region distribution
      const reg = getRowExitRegion(r, lang);
      if (reg) {
        const cur = regionMap.get(reg.key);
        if (cur) {
          cur.count++;
          if (r.healthy) cur.healthy++;
        } else {
          regionMap.set(reg.key, {
            key: reg.key,
            label: reg.label,
            flagCode: reg.flagCode,
            count: 1,
            healthy: r.healthy ? 1 : 0,
          });
        }
      }

      // Protocol distribution
      const protoRaw = (r.protocol || "").trim();
      if (protoRaw) {
        const key = protoRaw.toLowerCase();
        const cur = protoMap.get(key);
        if (cur) cur.count++;
        else protoMap.set(key, { key, label: protoRaw.toUpperCase(), count: 1 });
      }
    }

    const regions = Array.from(regionMap.values())
      .sort((a, b) => b.count - a.count || a.label.localeCompare(b.label))
      .slice(0, 6);
    const protocols = Array.from(protoMap.values())
      .sort((a, b) => b.count - a.count || a.label.localeCompare(b.label))
      .slice(0, 6);

    return {
      bestLatencyRow,
      bestSpeedRow,
      bestSpeedBasis,
      bestSpeedValue,
      bestUnlockRow,
      regions,
      protocols,
      latencyBuckets,
      latencyTotal,
    };
  }, [rows, lang]);

  const hasRecommendations = Boolean(
    insights.bestLatencyRow || insights.bestSpeedRow || insights.bestUnlockRow
  );
  const hasDistributions =
    insights.regions.length > 0 ||
    insights.protocols.length > 1 ||
    insights.latencyTotal > 0;

  if (rows.length === 0 || (!hasRecommendations && !hasDistributions)) {
    return null;
  }

  const toggleFacet = (facet: InsightFacetFilter) => {
    if (!onToggleFacet) return;
    if (isSameFacet(activeFacet, facet)) {
      onToggleFacet(null);
    } else {
      onToggleFacet(facet);
    }
  };

  const latencyItems: {
    key: InsightLatencyBucket;
    label: string;
    count: number;
    toneClass: string;
    barColor: string;
  }[] = [
    {
      key: "fast",
      label: "< 80ms",
      count: insights.latencyBuckets.fast,
      toneClass: "text-[var(--ok)]",
      barColor: "var(--ok)",
    },
    {
      key: "medium",
      label: "80–180ms",
      count: insights.latencyBuckets.medium,
      toneClass: "text-[var(--brand-ink)]",
      barColor: "var(--brand)",
    },
    {
      key: "slow",
      label: "180–350ms",
      count: insights.latencyBuckets.slow,
      toneClass: "text-[var(--warn)]",
      barColor: "var(--warn)",
    },
    {
      key: "high",
      label: "≥ 350ms",
      count: insights.latencyBuckets.high,
      toneClass: "text-[var(--bad)]",
      barColor: "var(--bad)",
    },
  ];

  const recCards: React.ReactNode[] = [];
  if (insights.bestLatencyRow) {
    const r = insights.bestLatencyRow;
    const reg = getRowExitRegion(r, lang);
    recCards.push(
      <button
        key="best-latency"
        type="button"
        onClick={() => onSelectNode?.(r.nodeId)}
        className="group flex min-w-0 items-center justify-between gap-2.5 py-2.5 text-left transition-colors hover:bg-[var(--surface-2)]/40 md:px-3.5 first:md:pl-0 last:md:pr-0"
      >
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-1.5 text-[11px] font-medium text-[var(--muted)]">
            <Timer className="h-3.5 w-3.5 shrink-0 text-[var(--ok)]" />
            <span>{t("最低延迟推荐")}</span>
          </div>
          <div className="mt-0.5 flex items-center gap-1.5 text-xs font-semibold text-[var(--ink)]">
            {reg?.flagCode && <FlagSprite code={reg.flagCode} size="xs" />}
            <span className="truncate">
              <FlagText text={r.name} size="xs" />
            </span>
          </div>
        </div>
        <div className="flex shrink-0 items-center gap-1">
          <LatencyBadge ms={r.minLatency} compact colorScales={colorScales} />
          <ChevronRight className="h-3.5 w-3.5 text-[var(--muted)] transition-transform group-hover:translate-x-0.5 group-hover:text-[var(--brand-ink)]" />
        </div>
      </button>
    );
  }

  if (insights.bestSpeedRow && insights.bestSpeedValue > 0 && insights.bestSpeedBasis) {
    const r = insights.bestSpeedRow;
    const reg = getRowExitRegion(r, lang);
    const speedLabel =
      insights.bestSpeedBasis === "download_avg"
        ? t("最高下载均速推荐")
        : insights.bestSpeedBasis === "download_peak"
          ? t("最高下载峰值推荐")
          : insights.bestSpeedBasis === "upload_avg"
            ? t("最高上传均速推荐")
            : t("最高上传峰值推荐");
    recCards.push(
      <button
        key="best-speed"
        type="button"
        onClick={() => onSelectNode?.(r.nodeId)}
        className="group flex min-w-0 items-center justify-between gap-2.5 py-2.5 text-left transition-colors hover:bg-[var(--surface-2)]/40 md:px-3.5 first:md:pl-0 last:md:pr-0"
      >
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-1.5 text-[11px] font-medium text-[var(--muted)]">
            <Gauge className="h-3.5 w-3.5 shrink-0 text-[var(--brand)]" />
            <span>{speedLabel}</span>
          </div>
          <div className="mt-0.5 flex items-center gap-1.5 text-xs font-semibold text-[var(--ink)]">
            {reg?.flagCode && <FlagSprite code={reg.flagCode} size="xs" />}
            <span className="truncate">
              <FlagText text={r.name} size="xs" />
            </span>
          </div>
        </div>
        <div className="flex shrink-0 items-center gap-1">
          <SpeedHeatBadge
            mbps={insights.bestSpeedValue}
            speedUnit={speedUnit}
            compact
            isPeak
            colorScales={colorScales}
          />
          <ChevronRight className="h-3.5 w-3.5 text-[var(--muted)] transition-transform group-hover:translate-x-0.5 group-hover:text-[var(--brand-ink)]" />
        </div>
      </button>
    );
  }

  if (insights.bestUnlockRow) {
    const r = insights.bestUnlockRow;
    const reg = getRowExitRegion(r, lang);
    recCards.push(
      <button
        key="best-unlock"
        type="button"
        onClick={() => onSelectNode?.(r.nodeId)}
        className="group flex min-w-0 items-center justify-between gap-2.5 py-2.5 text-left transition-colors hover:bg-[var(--surface-2)]/40 md:px-3.5 first:md:pl-0 last:md:pr-0"
      >
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-1.5 text-[11px] font-medium text-[var(--muted)]">
            <Sparkles className="h-3.5 w-3.5 shrink-0 text-[var(--brand-2)]" />
            <span>{t("最多解锁推荐")}</span>
          </div>
          <div className="mt-0.5 flex items-center gap-1.5 text-xs font-semibold text-[var(--ink)]">
            {reg?.flagCode && <FlagSprite code={reg.flagCode} size="xs" />}
            <span className="truncate">
              <FlagText text={r.name} size="xs" />
            </span>
          </div>
        </div>
        <div className="flex shrink-0 items-center gap-1">
          <Badge tone="brand" className="tabular-nums">
            {r.serviceTotal > 0
              ? `${r.unlockCount}/${r.serviceTotal}`
              : r.unlockCount}
          </Badge>
          <ChevronRight className="h-3.5 w-3.5 text-[var(--muted)] transition-transform group-hover:translate-x-0.5 group-hover:text-[var(--brand-ink)]" />
        </div>
      </button>
    );
  }

  const distCardsCount =
    (insights.regions.length > 0 ? 1 : 0) +
    (insights.protocols.length > 1 ? 1 : 0) +
    (insights.latencyTotal > 0 ? 1 : 0);

  return (
    <section
      aria-label={t("报告洞察摘要")}
      className="rounded-lg border border-[var(--line)] bg-[var(--surface)]/75"
    >
      {/* Sleek collapsed-by-default single-line summary & toggle ribbon */}
      <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1.5 px-3 py-1.5">
        <div className="flex min-w-0 flex-1 flex-wrap items-center gap-x-3 gap-y-1 text-xs">
          <span className="inline-flex shrink-0 items-center gap-1.5 font-medium text-[var(--ink-2)]">
            <Trophy className="h-3.5 w-3.5 text-[var(--brand)]" />
            <span>{t("报告洞察")}</span>
          </span>

          {!expanded && insights.bestLatencyRow && (
            <button
              type="button"
              onClick={() => onSelectNode?.(insights.bestLatencyRow!.nodeId)}
              title={t("最低延迟推荐")}
              className="group inline-flex max-w-[220px] items-center gap-1.5 rounded-md px-1.5 py-0.5 text-left transition-colors hover:bg-[var(--surface-2)]"
            >
              <Timer className="h-3 w-3 shrink-0 text-[var(--ok)]" />
              <span className="truncate font-medium text-[var(--ink)]">
                <FlagText text={insights.bestLatencyRow.name} size="xs" />
              </span>
              <LatencyBadge
                ms={insights.bestLatencyRow.minLatency}
                compact
                colorScales={colorScales}
              />
            </button>
          )}

          {!expanded &&
            insights.bestSpeedRow &&
            insights.bestSpeedValue > 0 && (
              <button
                type="button"
                onClick={() => onSelectNode?.(insights.bestSpeedRow!.nodeId)}
                title={t("最高下载均速推荐")}
                className="group hidden max-w-[230px] items-center gap-1.5 rounded-md px-1.5 py-0.5 text-left transition-colors hover:bg-[var(--surface-2)] sm:inline-flex"
              >
                <Gauge className="h-3 w-3 shrink-0 text-[var(--brand)]" />
                <span className="truncate font-medium text-[var(--ink)]">
                  <FlagText text={insights.bestSpeedRow.name} size="xs" />
                </span>
                <SpeedHeatBadge
                  mbps={insights.bestSpeedValue}
                  speedUnit={speedUnit}
                  compact
                  colorScales={colorScales}
                />
              </button>
            )}

          {activeFacet && onToggleFacet && (
            <button
              type="button"
              onClick={() => onToggleFacet(null)}
              className="inline-flex items-center gap-1 rounded-md border border-[var(--brand-line)] bg-[var(--brand-soft)] px-2 py-0.5 text-[11px] font-semibold text-[var(--brand-ink)] transition-colors hover:bg-[var(--brand-soft)]/80"
            >
              <span>{t("已联动筛选：{0}", activeFacet.label)}</span>
              <X className="h-3 w-3" />
            </button>
          )}
        </div>

        <button
          type="button"
          aria-expanded={expanded}
          onClick={() => setExpanded((v) => !v)}
          className="inline-flex shrink-0 items-center gap-1 rounded-md px-2 py-1 text-xs font-medium text-[var(--muted)] transition-colors hover:bg-[var(--surface-2)] hover:text-[var(--ink)]"
        >
          <span>{expanded ? t("收起") : t("展开")}</span>
          {expanded ? (
            <ChevronUp className="h-3.5 w-3.5" />
          ) : (
            <ChevronDown className="h-3.5 w-3.5" />
          )}
        </button>
      </div>

      {/* Expanded flattened hairline-separated insights */}
      {expanded && (
        <div className="divide-y divide-[var(--line)] border-t border-[var(--line)] px-3.5">
          {/* Top Recommended Nodes */}
          {recCards.length > 0 && (
            <div
              className={`grid grid-cols-1 divide-y divide-[var(--line)] md:divide-x md:divide-y-0 ${
                recCards.length === 3
                  ? "md:grid-cols-3"
                  : recCards.length === 2
                    ? "md:grid-cols-2"
                    : ""
              }`}
            >
              {recCards}
            </div>
          )}

          {/* Clickable Distribution Facets */}
          {distCardsCount > 0 && (
            <div
              className={`grid grid-cols-1 divide-y divide-[var(--line)] lg:divide-x lg:divide-y-0 ${
                distCardsCount === 3
                  ? "lg:grid-cols-3"
                  : distCardsCount === 2
                    ? "lg:grid-cols-2"
                    : ""
              }`}
            >
              {/* Exit Region Top Distribution */}
              {insights.regions.length > 0 && (
                <div className="py-3 lg:px-3.5 first:lg:pl-0 last:lg:pr-0">
                  <div className="mb-2 flex items-center justify-between gap-2 text-[11px] font-medium text-[var(--muted)]">
                    <span className="inline-flex items-center gap-1.5">
                      <Globe className="h-3.5 w-3.5 text-[var(--brand)]" />
                      {t("出口地区分布")}
                    </span>
                    <span className="font-mono text-[10px] tabular-nums">
                      Top {insights.regions.length}
                    </span>
                  </div>
                  <div className="flex flex-wrap gap-1.5">
                    {insights.regions.map((reg) => {
                      const facet: InsightFacetFilter = {
                        kind: "region",
                        key: reg.key,
                        label: reg.label,
                      };
                      const active = isSameFacet(activeFacet, facet);
                      return (
                        <button
                          key={reg.key}
                          type="button"
                          aria-pressed={active}
                          onClick={() => toggleFacet(facet)}
                          className={`inline-flex items-center gap-1.5 rounded-md border px-2 py-0.5 text-xs font-medium tabular-nums transition-colors ${
                            active
                              ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                              : "border-[var(--line)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--line-strong)] hover:text-[var(--ink)]"
                          }`}
                        >
                          {reg.flagCode && (
                            <FlagSprite code={reg.flagCode} size="xs" />
                          )}
                          <span className="max-w-[96px] truncate">{reg.label}</span>
                          <span className="font-mono text-[10px] text-[var(--muted)]">
                            {reg.count}
                          </span>
                        </button>
                      );
                    })}
                  </div>
                </div>
              )}

              {/* Protocol Distribution */}
              {insights.protocols.length > 1 && (
                <div className="py-3 lg:px-3.5 first:lg:pl-0 last:lg:pr-0">
                  <div className="mb-2 flex items-center justify-between gap-2 text-[11px] font-medium text-[var(--muted)]">
                    <span className="inline-flex items-center gap-1.5">
                      <Layers className="h-3.5 w-3.5 text-[var(--brand-2)]" />
                      {t("协议分布")}
                    </span>
                    <span className="font-mono text-[10px] tabular-nums">
                      {insights.protocols.length}
                    </span>
                  </div>
                  <div className="flex flex-wrap gap-1.5">
                    {insights.protocols.map((p) => {
                      const facet: InsightFacetFilter = {
                        kind: "protocol",
                        key: p.key,
                        label: p.label,
                      };
                      const active = isSameFacet(activeFacet, facet);
                      return (
                        <button
                          key={p.key}
                          type="button"
                          aria-pressed={active}
                          onClick={() => toggleFacet(facet)}
                          className={`inline-flex items-center gap-1.5 rounded-md border px-2 py-0.5 font-mono text-[11px] font-medium tabular-nums transition-colors ${
                            active
                              ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                              : "border-[var(--line)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--line-strong)] hover:text-[var(--ink)]"
                          }`}
                        >
                          <span>{p.label}</span>
                          <span className="text-[10px] text-[var(--muted)]">
                            {p.count}
                          </span>
                        </button>
                      );
                    })}
                  </div>
                </div>
              )}

              {/* Latency Tier Distribution */}
              {insights.latencyTotal > 0 && (
                <div className="py-3 lg:px-3.5 first:lg:pl-0 last:lg:pr-0">
                  <div className="mb-2 flex items-center justify-between gap-2 text-[11px] font-medium text-[var(--muted)]">
                    <span className="inline-flex items-center gap-1.5">
                      <Zap className="h-3.5 w-3.5 text-[var(--ok)]" />
                      {t("延迟分段分布")}
                    </span>
                    <span className="font-mono text-[10px] tabular-nums">
                      {insights.latencyTotal}
                    </span>
                  </div>
                  <div className="grid grid-cols-2 gap-1.5 sm:grid-cols-4 lg:grid-cols-2 xl:grid-cols-4">
                    {latencyItems.map((bucket) => {
                      const facet: InsightFacetFilter = {
                        kind: "latency",
                        key: bucket.key,
                        label: bucket.label,
                      };
                      const active = isSameFacet(activeFacet, facet);
                      const pct =
                        insights.latencyTotal > 0
                          ? Math.round((bucket.count / insights.latencyTotal) * 100)
                          : 0;
                      return (
                        <button
                          key={bucket.key}
                          type="button"
                          disabled={bucket.count === 0}
                          aria-pressed={active}
                          onClick={() => toggleFacet(facet)}
                          className={`flex flex-col rounded-md border px-2 py-1 text-left tabular-nums transition-colors disabled:cursor-not-allowed disabled:opacity-45 ${
                            active
                              ? "border-[var(--brand)] bg-[var(--brand-soft)]"
                              : "border-[var(--line)] bg-[var(--surface)] hover:border-[var(--line-strong)]"
                          }`}
                        >
                          <div className="flex items-center justify-between gap-1 text-[10.5px]">
                            <span className="font-medium text-[var(--muted)]">
                              {bucket.label}
                            </span>
                            <span className={`font-semibold ${bucket.toneClass}`}>
                              {bucket.count}
                            </span>
                          </div>
                          <div className="mt-1 h-1 w-full overflow-hidden rounded-full bg-[var(--surface-2)]">
                            <div
                              className="h-full rounded-full transition-[width] duration-300"
                              style={{
                                width: `${bucket.count > 0 ? Math.max(8, pct) : 0}%`,
                                backgroundColor: bucket.barColor,
                              }}
                            />
                          </div>
                        </button>
                      );
                    })}
                  </div>
                </div>
              )}
            </div>
          )}
        </div>
      )}
    </section>
  );
}
