import React, { useLayoutEffect, useMemo, useState } from "react";
import {
  ArrowDown,
  ArrowUp,
  ArrowUpDown,
  Award,
  ChevronRight,
  Columns3,
  Loader2,
  RotateCcw,
  Sparkles,
} from "lucide-react";
import { t } from "@/i18n";
import { FlagSprite, FlagText } from "@/components/FlagText";
import { PagedList } from "@/components/PagedList";
import {
  MetricCellView,
  SpeedHeatBadge,
  type ColumnPeaks,
} from "@/components/NodeMetricBadges";
import { SpeedSparkbar } from "@/components/SpeedSparkbar";
import { parseFlagCode } from "@/lib/flags";
import {
  Badge,
  Card,
  DropdownMenu,
  SearchInput,
  SegmentedControl,
  Select,
  type DropdownMenuItem,
} from "@/components/ui";
import {
  formatMetricCell,
  readableReason,
  statusLabel,
  statusTone,
  type Tone,
} from "@/lib/format";
import {
  defaultSortDirForColumn,
  type NormalizedReportRow,
  type ReportRowFilter,
  type ReportSortDir,
} from "@/lib/reportMetrics";
import {
  DEFAULT_DARK_COLOR_SCALES,
  DEFAULT_LIGHT_COLOR_SCALES,
  getLatencyCell,
  getRateTone,
  getSpeedCell,
  type ResolvedColorScales,
} from "@/lib/colorScales";
import {
  DEFAULT_SPEED_UNIT,
  extractAvgSpeedMbps,
  extractPeakSpeedMbps,
  formatSpeedCompact,
  type SpeedUnit,
} from "@/lib/speedUnit";
import type {
  CompareCell,
  CompareMetric,
  CompareNodeRow,
} from "@/lib/multiBackendCompare";
import type { Measurement, NetworkInfo, TaskResult } from "@/types/api";

export const COMPARE_METRICS: { id: CompareMetric; label: string }[] = [
  { id: "overview", label: "综合概览" },
  { id: "latency", label: "延迟" },
  { id: "download", label: "下载速度" },
  { id: "upload", label: "上传速度" },
  { id: "unlocks", label: "解锁数量" },
];

type ColumnCategory = "all" | "connectivity" | "bandwidth" | "topology" | "service" | "script";

const CATEGORY_FILTER_LABELS: Record<ColumnCategory, string> = {
  all: "全部列",
  connectivity: "连通延迟",
  bandwidth: "带宽",
  topology: "拓扑",
  service: "解锁",
  script: "脚本",
};

function inferItemCategory(
  itemId: string,
  offeredMap: Map<string, string>
): ColumnCategory {
  const fromOffered = offeredMap.get(itemId);
  if (fromOffered === "latency" || fromOffered === "connectivity") {
    return "connectivity";
  }
  if (
    fromOffered === "bandwidth" ||
    fromOffered === "topology" ||
    fromOffered === "service" ||
    fromOffered === "script"
  ) {
    return fromOffered;
  }
  if (itemId.startsWith("service.")) return "service";
  if (itemId.startsWith("bandwidth.")) return "bandwidth";
  if (itemId.startsWith("topology.")) return "topology";
  if (itemId.startsWith("script.")) return "script";
  return "connectivity";
}

function isBandwidthItemId(itemId: string): boolean {
  return (
    itemId === "bandwidth.download" ||
    itemId === "bandwidth.upload" ||
    itemId.includes("download") ||
    itemId.includes("upload")
  );
}

function bandwidthSubColumnLabels(
  itemId: string,
  fallbackLabel: string
): { avg: string; max: string; series: string } {
  if (itemId === "bandwidth.download") {
    return {
      avg: t("平均下载"),
      max: t("最大下载"),
      series: t("每秒下载"),
    };
  }
  if (itemId === "bandwidth.upload") {
    return {
      avg: t("平均上传"),
      max: t("最大上传"),
      series: t("每秒上传"),
    };
  }
  return {
    avg: `${fallbackLabel} · ${t("平均")}`,
    max: `${fallbackLabel} · ${t("最大")}`,
    series: `${fallbackLabel} · ${t("时序")}`,
  };
}

function renderCompareValue(
  cell: CompareCell,
  metric: CompareMetric,
  speedUnit: SpeedUnit,
  colorScales: ResolvedColorScales
) {
  if (cell.status === "offline") {
    return <Badge tone="bad">{t("离线")}</Badge>;
  }
  if (
    cell.status === "pending" &&
    cell.minLatency === null &&
    cell.maxDownload === null &&
    cell.maxUpload === null &&
    cell.unlockCount === 0
  ) {
    return (
      <span className="inline-flex items-center gap-1 text-[var(--muted)]">
        <Loader2 className="h-3 w-3 animate-spin text-[var(--brand)]" />
        {t("检测中")}
      </span>
    );
  }
  if (cell.status === "failed") {
    return <span className="font-medium text-[var(--bad)]">{t("失败")}</span>;
  }
  if (cell.status === "empty") {
    return <span className="text-[var(--muted)]">—</span>;
  }

  if (metric === "latency") {
    if (cell.minLatency === null) {
      return <span className="text-[var(--muted)]">—</span>;
    }
    const v = Math.round(cell.minLatency);
    const latCell = getLatencyCell(colorScales, cell.minLatency);
    return (
      <span
        className="rounded-md px-1.5 py-0.5 text-xs font-semibold tabular-nums"
        style={{ backgroundColor: latCell.bg, color: latCell.fg }}
      >
        {v} ms
      </span>
    );
  }

  if (metric === "download") {
    if (cell.maxDownload === null) {
      return <span className="text-[var(--muted)]">—</span>;
    }
    const spdCell = getSpeedCell(colorScales, cell.maxDownload);
    return (
      <span className="inline-flex items-center gap-1.5 tabular-nums">
        <span
          className="rounded-md px-1.5 py-0.5 text-xs font-semibold"
          style={{
            backgroundColor: spdCell.bg,
            color: spdCell.fg,
          }}
        >
          {formatSpeedCompact(cell.maxDownload, speedUnit)}
        </span>
        {cell.peakDownload !== null &&
          cell.peakDownload > cell.maxDownload * 1.05 && (
            <span className="text-[10.5px] text-[var(--muted)]">
              ↑{formatSpeedCompact(cell.peakDownload, speedUnit)}
            </span>
          )}
      </span>
    );
  }

  if (metric === "upload") {
    if (cell.maxUpload === null) {
      return <span className="text-[var(--muted)]">—</span>;
    }
    const spdCell = getSpeedCell(colorScales, cell.maxUpload);
    return (
      <span className="inline-flex items-center gap-1.5 tabular-nums">
        <span
          className="rounded-md px-1.5 py-0.5 text-xs font-semibold"
          style={{
            backgroundColor: spdCell.bg,
            color: spdCell.fg,
          }}
        >
          {formatSpeedCompact(cell.maxUpload, speedUnit)}
        </span>
        {cell.peakUpload !== null &&
          cell.peakUpload > cell.maxUpload * 1.05 && (
            <span className="text-[10.5px] text-[var(--muted)]">
              ↑{formatSpeedCompact(cell.peakUpload, speedUnit)}
            </span>
          )}
      </span>
    );
  }

  if (metric === "unlocks") {
    if (cell.serviceTotal === 0 && cell.unlockCount === 0) {
      return <span className="text-[var(--muted)]">—</span>;
    }
    return (
      <span
        className={`font-semibold tabular-nums ${
          cell.unlockCount > 0 ? "text-[var(--ok)]" : "text-[var(--muted)]"
        }`}
      >
        {cell.serviceTotal > 0
          ? `${cell.unlockCount}/${cell.serviceTotal}`
          : cell.unlockCount}
      </span>
    );
  }

  const parts: string[] = [];
  if (cell.minLatency !== null) parts.push(`${Math.round(cell.minLatency)}ms`);
  if (cell.maxDownload !== null) {
    parts.push(formatSpeedCompact(cell.maxDownload, speedUnit));
  }
  if (cell.unlockCount > 0) parts.push(`${cell.unlockCount} ${t("解锁")}`);
  return (
    <span className="inline-flex items-center gap-1.5 tabular-nums">
      <span
        className={`h-1.5 w-1.5 shrink-0 rounded-full ${
          cell.status === "ok"
            ? "bg-[var(--ok)]"
            : cell.status === "partial"
              ? "bg-[var(--warn)]"
              : "bg-[var(--info)] animate-pulse"
        }`}
      />
      <span className="font-medium text-[var(--ink)]">
        {parts.length > 0 ? parts.join(" · ") : statusLabel(cell.status)}
      </span>
    </span>
  );
}

const UNLOCK_BADGE_TONE: Record<Tone, string> = {
  ok: "border-[var(--ok-line)] bg-[var(--ok-soft)] text-[var(--ok)]",
  warn: "border-[var(--warn-line)] bg-[var(--warn-soft)] text-[var(--warn)]",
  bad: "border-[var(--bad-line)] bg-[var(--bad-soft)] text-[var(--bad)]",
  info: "border-[var(--info-line)] bg-[var(--info-soft)] text-[var(--info)]",
  neutral: "border-[var(--line)] bg-[var(--surface-2)]/80 text-[var(--muted)]",
};

const UNLOCK_DOT_TONE: Record<Tone, string> = {
  ok: "bg-[var(--ok)]",
  warn: "bg-[var(--warn)]",
  bad: "bg-[var(--bad)]",
  info: "bg-[var(--info)]",
  neutral: "bg-[var(--muted)]",
};

function UnlockBadgeChip({
  label,
  measurement,
  colorScales,
}: {
  label: string;
  measurement?: Measurement | null;
  colorScales: ResolvedColorScales;
}) {
  const cell = formatMetricCell(measurement);
  const titleText = [label, cell.text, cell.sub || readableReason(measurement)]
    .filter(Boolean)
    .join(" · ");
  const region = measurement?.service_region;
  const suffix =
    measurement?.status === "success"
      ? region || ""
      : measurement?.status === "partial"
        ? region
          ? `${measurement.partial_label || t("部分")}·${region}`
          : measurement.partial_label || t("部分")
        : cell.text;

  const flagCode = parseFlagCode(region);
  const chrome = colorScales.chrome;
  const isDNSUnlock =
    measurement?.kind === "service" &&
    measurement.status === "success" &&
    measurement.unlock_relation === "cross_region";
  const isServiceRestricted =
    measurement?.kind === "service" && measurement.status === "restricted";

  const customPillStyle = isDNSUnlock
    ? {
        backgroundColor: chrome.dnsBg,
        borderColor: chrome.dnsBorder,
        color: chrome.dnsFg,
      }
    : isServiceRestricted
      ? {
          backgroundColor: chrome.restrictedBg,
          borderColor: chrome.restrictedBorder,
          color: chrome.restrictedFg,
        }
      : undefined;
  const customDotColor = isDNSUnlock
    ? chrome.accent2
    : isServiceRestricted
      ? chrome.restricted
      : undefined;

  return (
    <span
      title={titleText}
      className={`inline-flex max-w-full items-center gap-1 rounded-full border px-2 py-0.5 text-[11px] font-medium leading-tight ${
        customPillStyle ? "" : UNLOCK_BADGE_TONE[cell.tone]
      }`}
      style={customPillStyle}
    >
      <span
        aria-hidden="true"
        className={`h-1.5 w-1.5 shrink-0 rounded-full ${
          customDotColor ? "" : UNLOCK_DOT_TONE[cell.tone]
        }`}
        style={customDotColor ? { backgroundColor: customDotColor } : undefined}
      />
      <span className="truncate font-semibold">{label}</span>
      {flagCode && <FlagSprite code={flagCode} size="xs" />}
      {suffix && (
        <span className="shrink-0 opacity-85">{suffix}</span>
      )}
      {cell.badge && (
        <span
          className={`rounded-full px-1 font-mono text-[9px] font-bold ${
            isDNSUnlock ? "" : "bg-[var(--surface)]/80"
          }`}
          style={
            isDNSUnlock
              ? {
                  backgroundColor: `color-mix(in srgb, ${chrome.dnsBorder} 35%, ${chrome.dnsBg})`,
                  color: chrome.dnsFg,
                }
              : undefined
          }
        >
          {cell.badge}
        </span>
      )}
    </span>
  );
}

export interface NodeResultsTableProps {
  mode: "table" | "compare";
  listKey: string;
  result: TaskResult;
  rows: NormalizedReportRow<Measurement, NetworkInfo>[];
  compareRows?: CompareNodeRow[];
  compareMetric?: CompareMetric;
  onCompareMetricChange?: (metric: CompareMetric) => void;
  itemLabels: Map<string, string>;
  columnPeaks: ColumnPeaks;
  search: string;
  onSearchChange: (val: string) => void;
  rowFilter: ReportRowFilter;
  onRowFilterChange: (val: ReportRowFilter) => void;
  sortCol: string;
  sortDir?: ReportSortDir;
  onSortColChange: (val: string) => void;
  onSortDirChange?: (dir: ReportSortDir) => void;
  drawerOpen: boolean;
  onSelectNode: (nodeId: string) => void;
  onSelectCompareCell?: (nodeId: string, backendId: string) => void;
  counts?: { all: number; healthy: number; issues: number };
  speedUnit?: SpeedUnit;
  onSpeedUnitChange?: (unit: SpeedUnit) => void;
  colorScales?: ResolvedColorScales;
}

export function NodeResultsTable({
  mode,
  listKey,
  result,
  rows,
  compareRows = [],
  compareMetric = "overview",
  onCompareMetricChange,
  itemLabels,
  columnPeaks,
  search,
  onSearchChange,
  rowFilter,
  onRowFilterChange,
  sortCol,
  sortDir,
  onSortColChange,
  onSortDirChange,
  drawerOpen,
  onSelectNode,
  onSelectCompareCell,
  counts,
  speedUnit = DEFAULT_SPEED_UNIT,
  onSpeedUnitChange,
  colorScales,
}: NodeResultsTableProps) {
  const effectiveColorScales =
    colorScales ||
    (typeof document !== "undefined" &&
    document.documentElement.getAttribute("data-theme") === "dark"
      ? DEFAULT_DARK_COLOR_SCALES
      : DEFAULT_LIGHT_COLOR_SCALES);
  const isCompare = mode === "compare";
  // A live sort can move the opener to another page while the drawer is open.
  const [opener, setOpener] = useState<{ node: string; backend?: string } | null>(null);
  function openDetails(node: string, backend?: string) {
    setOpener({ node, backend });
    if (backend && onSelectCompareCell) onSelectCompareCell(node, backend);
    else onSelectNode(node);
  }

  const revealIndex = !drawerOpen && opener
    ? (isCompare ? compareRows : rows).findIndex(row => row.nodeId === opener.node)
    : -1;
  useLayoutEffect(() => {
    if (drawerOpen || !opener) return;
    const trigger = Array.from(document.querySelectorAll<HTMLButtonElement>(
      "button[data-report-node]"
    )).find(el => el.dataset.reportNode === opener.node &&
      el.dataset.reportBackend === opener.backend && el.getClientRects().length);
    const target = trigger ?? document.getElementById("node-results");
    target?.focus({ preventScroll: true });
    target?.scrollIntoView({ block: "nearest", inline: "nearest" });
    setOpener(null);
  }, [drawerOpen, opener]);

  const [categoryFilter, setCategoryFilter] = useState<ColumnCategory>("all");
  const [hiddenCols, setHiddenCols] = useState<string[]>([]);

  const effectiveSortDir: ReportSortDir =
    sortDir || defaultSortDirForColumn(sortCol);

  const offeredCatMap = useMemo(() => {
    const map = new Map<string, string>();
    for (const it of result.selection?.offered || []) {
      if (it.category) map.set(it.id, it.category);
    }
    return map;
  }, [result.selection?.offered]);

  const selectedItems = useMemo(
    () => result.selected_items || [],
    [result.selected_items]
  );

  const availableCategories = useMemo(() => {
    const set = new Set<ColumnCategory>();
    for (const id of selectedItems) {
      set.add(inferItemCategory(id, offeredCatMap));
    }
    const order: ColumnCategory[] = [
      "connectivity",
      "bandwidth",
      "service",
      "topology",
      "script",
    ];
    return order.filter((c) => set.has(c));
  }, [selectedItems, offeredCatMap]);

  const visibleItems = useMemo(() => {
    const hiddenSet = new Set(hiddenCols);
    return selectedItems.filter((id) => {
      if (hiddenSet.has(id)) return false;
      if (categoryFilter === "all") return true;
      return inferItemCategory(id, offeredCatMap) === categoryFilter;
    });
  }, [selectedItems, hiddenCols, categoryFilter, offeredCatMap]);

  const showProtocolCol = !hiddenCols.includes("__protocol__");
  const showSpeedMax = !hiddenCols.includes("speed_max");
  const showSpeedSeries = !hiddenCols.includes("speed_series");

  const hasBandwidthItems = useMemo(
    () => selectedItems.some((id) => isBandwidthItemId(id)),
    [selectedItems]
  );

  // Peak bandwidth thresholds & valid counts per item for highlighting top-performing cells
  const { itemMaxPeaks, itemValidAvgCount, itemValidPeakCount } = useMemo(() => {
    const peaks = new Map<string, number>();
    const avgCnt = new Map<string, number>();
    const peakCnt = new Map<string, number>();
    for (const r of rows) {
      for (const id of visibleItems) {
        if (!isBandwidthItemId(id)) continue;
        const meas = r.measurements.get(id);
        const avg = extractAvgSpeedMbps(meas);
        if (avg !== null && avg >= 0) {
          avgCnt.set(id, (avgCnt.get(id) ?? 0) + 1);
        }
        const pk = extractPeakSpeedMbps(meas);
        if (pk !== null && pk >= 0) {
          peakCnt.set(id, (peakCnt.get(id) ?? 0) + 1);
          if (pk > (peaks.get(id) ?? -1)) {
            peaks.set(id, pk);
          }
        }
      }
    }
    return {
      itemMaxPeaks: peaks,
      itemValidAvgCount: avgCnt,
      itemValidPeakCount: peakCnt,
    };
  }, [rows, visibleItems]);

  type DesktopCol =
    | {
        key: string;
        itemId: string;
        kind: "metric";
        label: string;
        sortKey: string;
      }
    | {
        key: string;
        itemId: string;
        kind: "bw_avg" | "bw_max" | "bw_series";
        label: string;
        sortKey?: string;
      };

  const desktopColumns = useMemo<DesktopCol[]>(() => {
    const cols: DesktopCol[] = [];
    for (const itemId of visibleItems) {
      const baseLabel = itemLabels.get(itemId) || itemId;
      if (isBandwidthItemId(itemId)) {
        const sub = bandwidthSubColumnLabels(itemId, baseLabel);
        cols.push({
          key: `${itemId}:avg`,
          itemId,
          kind: "bw_avg",
          label: sub.avg,
          sortKey: `item:${itemId}`,
        });
        if (showSpeedMax) {
          cols.push({
            key: `${itemId}:max`,
            itemId,
            kind: "bw_max",
            label: sub.max,
            sortKey: `item_peak:${itemId}`,
          });
        }
        if (showSpeedSeries) {
          cols.push({
            key: `${itemId}:series`,
            itemId,
            kind: "bw_series",
            label: sub.series,
          });
        }
      } else {
        cols.push({
          key: itemId,
          itemId,
          kind: "metric",
          label: baseLabel,
          sortKey: `item:${itemId}`,
        });
      }
    }
    return cols;
  }, [visibleItems, itemLabels, showSpeedMax, showSpeedSeries]);

  function handleHeaderSort(targetCol: string) {
    if (sortCol === targetCol) {
      const nextDir: ReportSortDir = effectiveSortDir === "asc" ? "desc" : "asc";
      if (onSortDirChange) {
        onSortDirChange(nextDir);
      } else {
        onSortColChange("original");
      }
    } else {
      onSortColChange(targetCol);
      onSortDirChange?.(defaultSortDirForColumn(targetCol));
    }
  }

  function renderSortIcon(targetCol: string) {
    if (sortCol !== targetCol) {
      return (
        <ArrowUpDown className="h-3 w-3 shrink-0 opacity-35 transition-opacity group-hover/th:opacity-80" />
      );
    }
    return effectiveSortDir === "asc" ? (
      <ArrowUp className="h-3 w-3 shrink-0 text-[var(--brand)]" />
    ) : (
      <ArrowDown className="h-3 w-3 shrink-0 text-[var(--brand)]" />
    );
  }

  const columnToggleItems = useMemo<DropdownMenuItem[]>(() => {
    const list: DropdownMenuItem[] = [
      {
        id: "col-protocol",
        label: t("协议"),
        active: showProtocolCol,
        onSelect: () =>
          setHiddenCols((prev) =>
            prev.includes("__protocol__")
              ? prev.filter((x) => x !== "__protocol__")
              : [...prev, "__protocol__"]
          ),
      },
      ...(hasBandwidthItems
        ? [
            {
              id: "col-speed-max",
              label: t("最大速度列"),
              active: showSpeedMax,
              onSelect: () =>
                setHiddenCols((prev) =>
                  prev.includes("speed_max")
                    ? prev.filter((x) => x !== "speed_max")
                    : [...prev, "speed_max"]
                ),
            },
            {
              id: "col-speed-series",
              label: t("每秒时序图列"),
              active: showSpeedSeries,
              onSelect: () =>
                setHiddenCols((prev) =>
                  prev.includes("speed_series")
                    ? prev.filter((x) => x !== "speed_series")
                    : [...prev, "speed_series"]
                ),
            },
          ]
        : []),
      ...selectedItems.map((id, idx) => ({
        id: `col-${id}`,
        label: itemLabels.get(id) || id,
        active: !hiddenCols.includes(id),
        dividerBefore: idx === 0,
        onSelect: () =>
          setHiddenCols((prev) =>
            prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]
          ),
      })),
    ];
    if (hiddenCols.length > 0) {
      list.push({
        id: "col-reset",
        label: t("恢复显示全部列"),
        dividerBefore: true,
        onSelect: () => setHiddenCols([]),
      });
    }
    return list;
  }, [
    selectedItems,
    itemLabels,
    hiddenCols,
    showProtocolCol,
    hasBandwidthItems,
    showSpeedMax,
    showSpeedSeries,
  ]);

  const hasActiveFilterOrSearch = Boolean(search.trim() || rowFilter !== "all");

  // Compute live per-column summary stats over the currently filtered rows
  const desktopFooterStats = useMemo(() => {
    if (isCompare || rows.length === 0) return [];
    return desktopColumns.map((col) => {
      if (col.kind === "bw_avg") {
        let sum = 0;
        let cnt = 0;
        for (const r of rows) {
          const v = extractAvgSpeedMbps(r.measurements.get(col.itemId));
          if (v !== null && v >= 0) {
            sum += v;
            cnt++;
          }
        }
        if (cnt === 0) return { text: "—", tone: "neutral" as Tone, title: "" };
        const avg = sum / cnt;
        return {
          text: formatSpeedCompact(avg, speedUnit),
          tone: "neutral" as Tone,
          title: `${t("平均")} (${cnt}/${rows.length})`,
        };
      }
      if (col.kind === "bw_max") {
        const top = itemMaxPeaks.get(col.itemId);
        if (top === undefined) return { text: "—", tone: "neutral" as Tone, title: "" };
        return {
          text: formatSpeedCompact(top, speedUnit),
          tone: "neutral" as Tone,
          title: t("本列最高"),
        };
      }
      if (col.kind === "bw_series") {
        let maxSamples = 0;
        for (const r of rows) {
          const n = r.measurements.get(col.itemId)?.samples?.length ?? 0;
          if (n > maxSamples) maxSamples = n;
        }
        return {
          text: maxSamples > 0 ? `${maxSamples}s` : "—",
          tone: "neutral" as Tone,
          title: maxSamples > 0 ? t("采样时长") : "",
        };
      }
      // Regular metric: compute success rate (plus min latency for ms columns)
      let ok = 0;
      let evaluated = 0;
      let bestMs = Infinity;
      let isMs = false;
      for (const r of rows) {
        const m = r.measurements.get(col.itemId);
        if (!m) continue;
        evaluated++;
        if (m.status === "success") {
          ok++;
          if (m.unit === "ms" && m.has_value && Number.isFinite(m.value)) {
            isMs = true;
            if (m.value < bestMs) bestMs = m.value;
          }
        }
      }
      if (evaluated === 0) return { text: "—", color: undefined as string | undefined, title: "" };
      const pct = Math.round((ok / evaluated) * 100);
      const color = getRateTone(effectiveColorScales, pct);
      if (isMs && Number.isFinite(bestMs)) {
        return {
          text: `${pct}%`,
          sub: `${t("最低")} ${Math.round(bestMs)}ms`,
          color,
          title: `${ok}/${evaluated}`,
        };
      }
      return {
        text: `${pct}%`,
        color,
        title: `${ok}/${evaluated}`,
      };
    });
  }, [isCompare, rows, desktopColumns, itemMaxPeaks, speedUnit, effectiveColorScales]);

  const sortSelectValue =
    sortCol.startsWith("item:") ||
    sortCol.startsWith("item_peak:") ||
    sortCol === "protocol"
      ? "original"
      : sortCol;

  return (
    <Card noPadding>
      {/* Unified Precision Toolbar */}
      <div id="node-results" tabIndex={-1} className="flex flex-col gap-2 border-b border-[var(--line)] px-3.5 py-2.5 sm:flex-row sm:flex-wrap sm:items-center sm:justify-between sm:gap-2.5 sm:px-4 sm:py-3">
        <SearchInput
          size="sm"
          value={search}
          onChange={onSearchChange}
          placeholder={t("搜索代理节点名或协议…")}
          aria-label={t("搜索代理节点名或协议…")}
          containerClassName="w-full min-w-0 sm:min-w-[180px] sm:flex-1 sm:max-w-xs"
        />

        <div className="flex flex-wrap items-center justify-between gap-1.5 sm:justify-end sm:gap-2">
          <SegmentedControl<ReportRowFilter>
            size="sm"
            ariaLabel={t("节点状态筛选")}
            value={rowFilter}
            onChange={onRowFilterChange}
            options={[
              {
                value: "all",
                label: t("全部"),
                badge: counts ? counts.all : undefined,
              },
              {
                value: "healthy",
                label: t("仅正常"),
                badge: counts ? counts.healthy : undefined,
              },
              {
                value: "issues",
                label: t("仅异常"),
                badge: counts ? counts.issues : undefined,
              },
            ]}
          />

          {onSpeedUnitChange && hasBandwidthItems && (
            <SegmentedControl<SpeedUnit>
              size="sm"
              ariaLabel={t("速度单位")}
              value={speedUnit}
              onChange={onSpeedUnitChange}
              options={[
                { value: "MB/s", label: "MB/s" },
                { value: "Mbps", label: "Mbps" },
              ]}
            />
          )}

          <Select
            ariaLabel={t("排序方式")}
            value={sortSelectValue}
            onChange={(next) => {
              onSortColChange(next);
              onSortDirChange?.(defaultSortDirForColumn(next));
            }}
            align="right"
            minMenuWidth={152}
            className="w-auto min-w-[116px] py-1.5 text-xs"
            options={[
              { value: "original", label: t("原始顺序") },
              { value: "latency", label: t("延迟最低") },
              { value: "download", label: t("下载均速最快") },
              { value: "download_peak", label: t("下载峰值最快") },
              { value: "upload", label: t("上传均速最快") },
              { value: "upload_peak", label: t("上传峰值最快") },
              { value: "unlocks", label: t("解锁最多") },
              { value: "name", label: t("名称排序") },
            ]}
          />

          {!isCompare && selectedItems.length > 0 && (
            <DropdownMenu
              ariaLabel={t("列显隐")}
              align="right"
              minWidth={200}
              items={columnToggleItems}
              triggerClassName="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-xs font-medium"
              trigger={
                <>
                  <Columns3 className="h-3.5 w-3.5" />
                  <span className="hidden sm:inline">{t("显示列")}</span>
                  {hiddenCols.length > 0 && (
                    <span className="rounded-full bg-[var(--brand-soft)] px-1.5 text-[10px] font-semibold text-[var(--brand-ink)] tabular-nums">
                      -{hiddenCols.length}
                    </span>
                  )}
                </>
              }
            />
          )}
        </div>
      </div>

      {/* Column Category Quick Filter Bar (when table has many columns across categories) */}
      {!isCompare && availableCategories.length > 1 && selectedItems.length > 4 && (
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--line)] bg-[var(--surface-2)]/30 px-4 py-2">
          <div className="flex flex-wrap items-center gap-1.5">
            {(["all", ...availableCategories] as ColumnCategory[]).map((cat) => {
              const active = categoryFilter === cat;
              return (
                <button
                  key={cat}
                  type="button"
                  aria-pressed={active}
                  onClick={() => setCategoryFilter(cat)}
                  className={`rounded-md border px-2.5 py-1 text-xs font-medium transition-colors ${
                    active
                      ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                      : "border-[var(--line)] bg-[var(--surface)] text-[var(--muted)] hover:border-[var(--line-strong)] hover:text-[var(--ink)]"
                  }`}
                >
                  {t(CATEGORY_FILTER_LABELS[cat])}
                </button>
              );
            })}
          </div>
          <span className="hidden text-[11px] text-[var(--muted)] md:inline">
            {t("点击表头可按任意列排序")}
          </span>
        </div>
      )}

      {/* Compare Dimension Bar */}
      {isCompare && onCompareMetricChange && (
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--line)] bg-[var(--surface-2)]/35 px-4 py-2">
          <div className="max-w-full overflow-x-auto">
            <SegmentedControl<CompareMetric>
              size="sm"
              ariaLabel={t("对比维度")}
              value={compareMetric}
              onChange={onCompareMetricChange}
              options={COMPARE_METRICS.map((cm) => ({
                value: cm.id,
                label: t(cm.label),
              }))}
            />
          </div>
          <span className="hidden items-center gap-1.5 text-[11px] text-[var(--muted)] md:inline-flex">
            <Award className="h-3.5 w-3.5 text-[var(--ok)]" />
            {t("每行高亮最优测速后端；点击单元格查看该节点详情")}
          </span>
        </div>
      )}

      {/* Mode 1: Single-backend table & full mobile cards */}
      {!isCompare && (
        <PagedList key={listKey} items={rows} pageSize={100} revealIndex={revealIndex}>
          {(page) =>
            page.length === 0 ? (
              <div className="flex flex-col items-center justify-center gap-2.5 px-4 py-10 text-center text-xs text-[var(--muted)]">
                <span>{t("没有符合当前筛选条件的节点")}</span>
                {hasActiveFilterOrSearch && (
                  <button
                    type="button"
                    onClick={() => {
                      onSearchChange("");
                      onRowFilterChange("all");
                    }}
                    className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium"
                  >
                    <RotateCcw className="h-3.5 w-3.5" />
                    {t("重置筛选")}
                  </button>
                )}
              </div>
            ) : (
              <>
                {/* Mobile high-readability structured node cards */}
                <div className="divide-y divide-[var(--line)] md:hidden">
                  {page.map((row) => {
                    const serviceItems = visibleItems.filter(
                      (id) => inferItemCategory(id, offeredCatMap) === "service"
                    );
                    const bandwidthItems = visibleItems.filter((id) =>
                      isBandwidthItemId(id)
                    );
                    const coreItems = visibleItems.filter(
                      (id) =>
                        inferItemCategory(id, offeredCatMap) !== "service" &&
                        !isBandwidthItemId(id)
                    );
                    const isRouteItem = (id: string) =>
                      id.startsWith("topology.");
                    const scalarItems = coreItems.filter(
                      (id) => !isRouteItem(id)
                    );
                    const routeItems = coreItems
                      .filter((id) => isRouteItem(id))
                      .sort((a, b) => {
                        const rank = (id: string) =>
                          id === "topology.node_entry"
                            ? 0
                            : id === "topology.exit_ip"
                              ? 1
                              : 2;
                        return rank(a) - rank(b);
                      });
                    return (
                      <button
                        key={row.nodeId}
                        type="button"
                        data-report-node={row.nodeId}
                        onClick={() => openDetails(row.nodeId)}
                        className="flex w-full flex-col gap-2.5 px-3.5 py-3 text-left transition-colors hover:bg-[var(--surface-2)]/50 active:bg-[var(--surface-2)]"
                      >
                        <div className="flex items-center justify-between gap-2">
                          <div className="flex min-w-0 items-center gap-2">
                            <span
                              className={`h-2.5 w-2.5 shrink-0 rounded-full ${
                                row.queued
                                  ? "bg-[var(--muted)]/60"
                                  : row.inProgress && !row.hasFailure
                                    ? "bg-[var(--info)] animate-pulse"
                                    : row.healthy
                                      ? "bg-[var(--ok)]"
                                      : "bg-[var(--bad)]"
                              }`}
                            />
                            <span className="truncate text-[14px] font-semibold text-[var(--ink)]">
                              <FlagText text={row.name} size="sm" />
                            </span>
                          </div>
                          <div className="flex shrink-0 items-center gap-1.5">
                            {showProtocolCol && row.protocol && (
                              <span className="rounded-full border border-[var(--line)] bg-[var(--surface-2)] px-2 py-0.5 font-mono text-[10px] font-medium uppercase text-[var(--muted)]">
                                {row.protocol}
                              </span>
                            )}
                            <ChevronRight className="h-4 w-4 text-[var(--muted)]" />
                          </div>
                        </div>

                        {bandwidthItems.length > 0 && (
                          <div className="space-y-2">
                            {bandwidthItems.map((itemId) => {
                              const meas = row.measurements.get(itemId);
                              const avgMbps = extractAvgSpeedMbps(meas);
                              const peakMbps = extractPeakSpeedMbps(meas);
                              return (
                                <div
                                  key={itemId}
                                  className="rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/40 px-2.5 py-2"
                                >
                                  <div className="mb-1.5 flex flex-wrap items-center justify-between gap-1.5">
                                    <span className="text-[11px] font-semibold text-[var(--muted)]">
                                      {itemLabels.get(itemId) || itemId}
                                    </span>
                                    {!meas && (row.queued || row.inProgress) ? (
                                      <span className="inline-flex items-center gap-1 text-[11px] text-[var(--muted)]">
                                        {row.inProgress && (
                                          <Loader2 className="h-3 w-3 animate-spin text-[var(--brand)]" />
                                        )}
                                        {row.queued ? t("排队中") : t("检测中")}
                                      </span>
                                    ) : avgMbps !== null ? (
                                      <div className="flex flex-wrap items-center gap-1.5 tabular-nums">
                                        <span className="inline-flex items-center gap-1 text-[10.5px] text-[var(--muted)]">
                                          <span>{t("平均")}</span>
                                          <SpeedHeatBadge
                                            mbps={avgMbps}
                                            speedUnit={speedUnit}
                                            compact
                                            colorScales={effectiveColorScales}
                                          />
                                        </span>
                                        {showSpeedMax && peakMbps !== null && (
                                          <span className="inline-flex items-center gap-1 text-[10.5px] text-[var(--muted)]">
                                            <span>{t("峰值")}</span>
                                            <SpeedHeatBadge
                                              mbps={peakMbps}
                                              speedUnit={speedUnit}
                                              compact
                                              colorScales={effectiveColorScales}
                                            />
                                          </span>
                                        )}
                                      </div>
                                    ) : (
                                      <MetricCellView
                                        measurement={meas}
                                        peaks={columnPeaks}
                                        speedUnit={speedUnit}
                                        compact
                                        colorScales={effectiveColorScales}
                                      />
                                    )}
                                  </div>
                                  {showSpeedSeries && avgMbps !== null && (
                                    <SpeedSparkbar
                                      measurement={meas}
                                      speedUnit={speedUnit}
                                      scaleMaxMbps={
                                        itemMaxPeaks.get(itemId) ||
                                        (itemId.includes("upload")
                                          ? columnPeaks.maxUploadMbps
                                          : columnPeaks.maxDownloadMbps)
                                      }
                                      compact
                                      interactive={false}
                                      colorScales={effectiveColorScales}
                                    />
                                  )}
                                </div>
                              );
                            })}
                          </div>
                        )}

                        {scalarItems.length > 0 && (
                          <div
                            className={
                              scalarItems.length === 1
                                ? "flex items-center justify-between gap-2 rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/35 px-3 py-2 text-xs"
                                : "grid grid-cols-2 gap-2 text-xs"
                            }
                          >
                            {scalarItems.map((itemId) => {
                              const meas = row.measurements.get(itemId);
                              if (scalarItems.length === 1) {
                                return (
                                  <React.Fragment key={itemId}>
                                    <span className="truncate text-[11px] font-medium text-[var(--muted)]">
                                      {itemLabels.get(itemId) || itemId}
                                    </span>
                                    {!meas && (row.queued || row.inProgress) ? (
                                      <span className="inline-flex items-center gap-1 text-[11px] text-[var(--muted)]">
                                        {row.inProgress && (
                                          <Loader2 className="h-3 w-3 animate-spin text-[var(--brand)]" />
                                        )}
                                        {row.queued ? t("排队中") : t("检测中")}
                                      </span>
                                    ) : (
                                      <MetricCellView
                                        measurement={meas}
                                        peaks={columnPeaks}
                                        speedUnit={speedUnit}
                                        compact
                                        colorScales={effectiveColorScales}
                                      />
                                    )}
                                  </React.Fragment>
                                );
                              }
                              return (
                                <div
                                  key={itemId}
                                  className="flex min-w-0 flex-col gap-1 rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/35 px-2.5 py-2 [&:last-child:nth-child(odd)]:col-span-2 [&:last-child:nth-child(odd)]:flex-row [&:last-child:nth-child(odd)]:items-center [&:last-child:nth-child(odd)]:justify-between"
                                >
                                  <span className="truncate text-[10.5px] font-medium text-[var(--muted)]">
                                    {itemLabels.get(itemId) || itemId}
                                  </span>
                                  {!meas && (row.queued || row.inProgress) ? (
                                    <span className="inline-flex items-center gap-1 text-[11px] text-[var(--muted)]">
                                      {row.inProgress && (
                                        <Loader2 className="h-3 w-3 animate-spin text-[var(--brand)]" />
                                      )}
                                      {row.queued ? t("排队中") : t("检测中")}
                                    </span>
                                  ) : (
                                    <MetricCellView
                                      measurement={meas}
                                      peaks={columnPeaks}
                                      speedUnit={speedUnit}
                                      compact
                                      colorScales={effectiveColorScales}
                                    />
                                  )}
                                </div>
                              );
                            })}
                          </div>
                        )}

                        {routeItems.length > 0 && (
                          <div className="divide-y divide-[var(--line)]/60 rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/35 text-xs">
                            {routeItems.map((itemId) => {
                              const meas = row.measurements.get(itemId);
                              const shortLabel =
                                itemId === "topology.node_entry"
                                  ? t("入口")
                                  : itemId === "topology.exit_ip"
                                    ? t("出口")
                                    : itemLabels.get(itemId) || itemId;
                              return (
                                <div
                                  key={itemId}
                                  className="flex items-center justify-between gap-3 px-3 py-1.5"
                                >
                                  <span className="shrink-0 text-[11px] font-medium text-[var(--muted)]">
                                    {shortLabel}
                                  </span>
                                  <div className="min-w-0 truncate text-right">
                                    {!meas && (row.queued || row.inProgress) ? (
                                      <span className="inline-flex items-center gap-1 text-[11px] text-[var(--muted)]">
                                        {row.inProgress && (
                                          <Loader2 className="h-3 w-3 animate-spin text-[var(--brand)]" />
                                        )}
                                        {row.queued ? t("排队中") : t("检测中")}
                                      </span>
                                    ) : (
                                      <MetricCellView
                                        measurement={meas}
                                        peaks={columnPeaks}
                                        speedUnit={speedUnit}
                                        compact
                                        colorScales={effectiveColorScales}
                                      />
                                    )}
                                  </div>
                                </div>
                              );
                            })}
                          </div>
                        )}

                        {serviceItems.length > 0 && (
                          <div className="space-y-1.5">
                            <div className="inline-flex items-center gap-1 text-[10.5px] font-semibold text-[var(--muted)]">
                              <Sparkles className="h-3 w-3 text-[var(--brand)]" />
                              <span>{t("流媒体与 AI 解锁")}</span>
                            </div>
                            <div className="flex flex-wrap gap-1.5">
                              {serviceItems.map((itemId) => {
                                const meas = row.measurements.get(itemId);
                                const label = itemLabels.get(itemId) || itemId;
                                if (!meas && (row.queued || row.inProgress)) {
                                  return (
                                    <span
                                      key={itemId}
                                      className="inline-flex items-center gap-1 rounded-full border border-[var(--line)] bg-[var(--surface-2)]/60 px-2 py-0.5 text-[11px] text-[var(--muted)]"
                                    >
                                      {row.inProgress && (
                                        <Loader2 className="h-2.5 w-2.5 animate-spin text-[var(--brand)]" />
                                      )}
                                      <span>{label}</span>
                                    </span>
                                  );
                                }
                                return (
                                  <UnlockBadgeChip
                                    key={itemId}
                                    label={label}
                                    measurement={meas}
                                    colorScales={effectiveColorScales}
                                  />
                                );
                              })}
                            </div>
                          </div>
                        )}
                      </button>
                    );
                  })}
                </div>

                {/* Desktop borderless precision table with clickable sortable headers */}
                <div className="hidden overflow-x-auto md:block">
                  <table className="w-full border-collapse text-left text-[13px]">
                    <thead>
                      <tr className="border-b border-[var(--line)] bg-[var(--surface-2)]/55 text-xs font-semibold tracking-wide text-[var(--muted)]">
                        <th className="sticky-col-shadow sticky left-0 z-10 border-r border-[var(--line)] bg-[var(--surface)] px-4 py-2.5">
                          <button
                            type="button"
                            onClick={() => handleHeaderSort("name")}
                            className="group/th inline-flex items-center gap-1 text-left transition-colors hover:text-[var(--ink)]"
                          >
                            <span>{t("代理节点")}</span>
                            {renderSortIcon("name")}
                          </button>
                        </th>
                        {showProtocolCol && (
                          <th className="whitespace-nowrap px-3 py-2.5">
                            <button
                              type="button"
                              onClick={() => handleHeaderSort("protocol")}
                              className="group/th inline-flex items-center gap-1 text-left transition-colors hover:text-[var(--ink)]"
                            >
                              <span>{t("协议")}</span>
                              {renderSortIcon("protocol")}
                            </button>
                          </th>
                        )}
                        {desktopColumns.map((col) => (
                          <th
                            key={col.key}
                            className={`whitespace-nowrap px-3 py-2.5 ${
                              col.kind === "bw_series" ? "min-w-[132px]" : ""
                            }`}
                          >
                            {col.sortKey ? (
                              <button
                                type="button"
                                onClick={() => handleHeaderSort(col.sortKey!)}
                                className={`group/th inline-flex items-center gap-1 text-left transition-colors hover:text-[var(--ink)] ${
                                  sortCol === col.sortKey
                                    ? "text-[var(--brand-ink)]"
                                    : ""
                                }`}
                              >
                                <span>{col.label}</span>
                                {renderSortIcon(col.sortKey)}
                              </button>
                            ) : (
                              <span>{col.label}</span>
                            )}
                          </th>
                        ))}
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-[var(--line)]">
                      {page.map((row, rowIdx) => (
                        <tr
                          key={row.nodeId}
                          onClick={() => openDetails(row.nodeId)}
                          className="group cursor-pointer transition-colors hover:bg-[var(--surface-2)]/65"
                        >
                          <td className="sticky-col-shadow sticky left-0 z-10 max-w-[270px] border-r border-[var(--line)] bg-[var(--surface)] px-4 py-3 font-medium text-[var(--ink)] transition-colors group-hover:bg-[var(--surface-2)]">
                            <button
                              type="button"
                              data-report-node={row.nodeId}
                              onClick={(event) => {
                                event.stopPropagation();
                                openDetails(row.nodeId);
                              }}
                              className="flex min-h-8 w-full items-center justify-between gap-2 rounded text-left"
                            >
                              <span className="inline-flex min-w-0 items-center gap-2">
                                <span
                                  className={`h-2 w-2 shrink-0 rounded-full ${
                                    row.queued
                                      ? "bg-[var(--muted)]/60"
                                      : row.inProgress && !row.hasFailure
                                        ? "bg-[var(--info)] animate-pulse"
                                        : row.healthy
                                          ? "bg-[var(--ok)]"
                                          : "bg-[var(--bad)]"
                                  }`}
                                />
                                <span className="truncate">
                                  <FlagText text={row.name} size="sm" />
                                </span>
                              </span>
                              <ChevronRight
                                aria-hidden="true"
                                className="h-3.5 w-3.5 shrink-0 text-[var(--muted)] opacity-0 transition-all group-hover:translate-x-0.5 group-hover:opacity-75"
                              />
                            </button>
                          </td>
                          {showProtocolCol && (
                            <td className="whitespace-nowrap px-3 py-3 font-mono text-[11px] uppercase text-[var(--muted)]">
                              <span className="rounded-full border border-[var(--line)] bg-[var(--surface-2)]/70 px-2 py-0.5 text-[10px]">
                                {row.protocol || "—"}
                              </span>
                            </td>
                          )}
                          {desktopColumns.map((col) => {
                            const meas = row.measurements.get(col.itemId);
                            if (!meas && (row.queued || row.inProgress)) {
                              return (
                                <td
                                  key={col.key}
                                  className="whitespace-nowrap px-3 py-3 text-[var(--muted)]/80"
                                >
                                  <span className="inline-flex items-center gap-1 text-xs">
                                    {row.inProgress && (
                                      <Loader2 className="h-3 w-3 animate-spin text-[var(--brand)]" />
                                    )}
                                    {row.queued ? t("排队中") : t("检测中")}
                                  </span>
                                </td>
                              );
                            }

                            if (col.kind === "bw_avg") {
                              const avgMbps = extractAvgSpeedMbps(meas);
                              const maxRef = col.itemId.includes("upload")
                                ? columnPeaks.maxUploadMbps
                                : columnPeaks.maxDownloadMbps;
                              const isPeak =
                                (itemValidAvgCount.get(col.itemId) ?? 0) >= 2 &&
                                avgMbps !== null &&
                                maxRef > 0 &&
                                avgMbps >= maxRef * 0.995 &&
                                avgMbps > 0;
                              return (
                                <td
                                  key={col.key}
                                  className="whitespace-nowrap px-3 py-2.5 tabular-nums"
                                >
                                  {avgMbps !== null ? (
                                    <SpeedHeatBadge
                                      mbps={avgMbps}
                                      speedUnit={speedUnit}
                                      isPeak={isPeak}
                                      colorScales={effectiveColorScales}
                                    />
                                  ) : (
                                    <MetricCellView
                                      measurement={meas}
                                      peaks={columnPeaks}
                                      speedUnit={speedUnit}
                                      colorScales={effectiveColorScales}
                                    />
                                  )}
                                </td>
                              );
                            }

                            if (col.kind === "bw_max") {
                              const peakMbps = extractPeakSpeedMbps(meas);
                              const colTop = itemMaxPeaks.get(col.itemId) ?? 0;
                              const isTopPeak =
                                (itemValidPeakCount.get(col.itemId) ?? 0) >= 2 &&
                                peakMbps !== null &&
                                colTop > 0 &&
                                peakMbps >= colTop * 0.995 &&
                                peakMbps > 0;
                              return (
                                <td
                                  key={col.key}
                                  className="whitespace-nowrap px-3 py-2.5 tabular-nums"
                                >
                                  {peakMbps !== null ? (
                                    <SpeedHeatBadge
                                      mbps={peakMbps}
                                      speedUnit={speedUnit}
                                      isPeak={isTopPeak}
                                      colorScales={effectiveColorScales}
                                    />
                                  ) : (
                                    <MetricCellView
                                      measurement={meas}
                                      peaks={columnPeaks}
                                      speedUnit={speedUnit}
                                      colorScales={effectiveColorScales}
                                    />
                                  )}
                                </td>
                              );
                            }

                            if (col.kind === "bw_series") {
                              return (
                                <td
                                  key={col.key}
                                  className="whitespace-nowrap px-3 py-2 tabular-nums"
                                >
                                  <SpeedSparkbar
                                    measurement={meas}
                                    speedUnit={speedUnit}
                                    tooltipPlacement={
                                      rowIdx === 0 && page.length > 1
                                        ? "bottom"
                                        : "top"
                                    }
                                    scaleMaxMbps={
                                      itemMaxPeaks.get(col.itemId) ||
                                      (col.itemId.includes("upload")
                                        ? columnPeaks.maxUploadMbps
                                        : columnPeaks.maxDownloadMbps)
                                    }
                                    colorScales={effectiveColorScales}
                                  />
                                </td>
                              );
                            }

                            return (
                              <td
                                key={col.key}
                                className="whitespace-nowrap px-3 py-3 tabular-nums"
                              >
                                <MetricCellView
                                  measurement={meas}
                                  peaks={columnPeaks}
                                  speedUnit={speedUnit}
                                  colorScales={effectiveColorScales}
                                />
                              </td>
                            );
                          })}
                        </tr>
                      ))}
                    </tbody>
                    {desktopFooterStats.length > 0 && rows.length >= 2 && (
                      <tfoot>
                        <tr className="border-t border-[var(--line-strong)] bg-[var(--surface-2)]/55 text-xs font-semibold tabular-nums text-[var(--ink-2)]">
                          <td className="sticky-col-shadow sticky left-0 z-10 border-r border-[var(--line)] bg-[var(--surface-2)] px-4 py-2.5">
                            <span className="inline-flex items-center gap-1.5">
                              <span className="font-mono text-[11px] text-[var(--muted)]">
                                Σ
                              </span>
                              <span>{t("汇总")}</span>
                              <span className="font-mono text-[11px] font-medium text-[var(--muted)]">
                                ({rows.length})
                              </span>
                            </span>
                          </td>
                          {showProtocolCol && <td className="px-3 py-2.5" />}
                          {desktopFooterStats.map((stat, idx) => (
                            <td
                              key={desktopColumns[idx]?.key || idx}
                              title={stat.title || undefined}
                              className="whitespace-nowrap px-3 py-2.5"
                            >
                              <span
                                style={
                                  "color" in stat && stat.color
                                    ? { color: stat.color }
                                    : undefined
                                }
                                className={
                                  "color" in stat && stat.color
                                    ? undefined
                                    : "text-[var(--ink-2)]"
                                }
                              >
                                {stat.text}
                              </span>
                              {"sub" in stat && stat.sub && (
                                <span className="ml-1.5 text-[10.5px] font-normal text-[var(--muted)]">
                                  {stat.sub}
                                </span>
                              )}
                            </td>
                          ))}
                        </tr>
                      </tfoot>
                    )}
                  </table>
                </div>
              </>
            )
          }
        </PagedList>
      )}

      {/* Mode 2: Multi-backend comparison (Desktop table + Mobile cards) */}
      {isCompare && (
        <PagedList key={listKey} items={compareRows} pageSize={100} revealIndex={revealIndex}>
          {(page) =>
            page.length === 0 ? (
              <div className="flex flex-col items-center justify-center gap-2.5 px-4 py-10 text-center text-xs text-[var(--muted)]">
                <span>{t("没有符合当前筛选条件的节点")}</span>
                {hasActiveFilterOrSearch && (
                  <button
                    type="button"
                    onClick={() => {
                      onSearchChange("");
                      onRowFilterChange("all");
                    }}
                    className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium"
                  >
                    <RotateCcw className="h-3.5 w-3.5" />
                    {t("重置筛选")}
                  </button>
                )}
              </div>
            ) : (
              <>
                <div className="divide-y divide-[var(--line)] md:hidden">
                  {page.map((row) => (
                    <div key={row.nodeId} className="space-y-2 px-4 py-3">
                      <div className="flex items-center justify-between gap-2">
                        <div className="flex min-w-0 items-center gap-2">
                          <span
                            className={`h-2 w-2 shrink-0 rounded-full ${
                              row.allPending
                                ? "bg-[var(--info)] animate-pulse"
                                : row.anyHealthy
                                  ? "bg-[var(--ok)]"
                                  : "bg-[var(--bad)]"
                            }`}
                          />
                          <span className="truncate text-[13.5px] font-semibold text-[var(--ink)]">
                            <FlagText text={row.name} size="sm" />
                          </span>
                        </div>
                        {row.protocol && (
                          <span className="shrink-0 rounded border border-[var(--line)] bg-[var(--surface-2)] px-1.5 py-0.5 font-mono text-[10px] uppercase text-[var(--muted)]">
                            {row.protocol}
                          </span>
                        )}
                      </div>

                      <div className="grid grid-cols-1 gap-1.5">
                        {result.backends.map((bid) => {
                          const cell = row.cells[bid];
                          const bName = result.backend_names?.[bid] || bid;
                          return (
                            <button
                              key={bid}
                              type="button"
                              data-report-node={row.nodeId}
                              data-report-backend={bid}
                              onClick={() => openDetails(row.nodeId, bid)}
                              className={`flex w-full items-center justify-between gap-2 rounded-lg border px-2.5 py-2 text-left text-xs transition-colors ${
                                cell?.isBest
                                  ? "border-[var(--ok-line)] bg-[var(--ok-soft)]/60"
                                  : "border-[var(--line)] bg-[var(--surface-2)]/40 hover:bg-[var(--surface-2)]"
                              }`}
                            >
                              <div className="flex min-w-0 items-center gap-1.5">
                                <span className="truncate font-medium text-[var(--ink-2)]">
                                  {bName}
                                </span>
                                {cell?.isBest && (
                                  <span className="inline-flex shrink-0 items-center gap-0.5 rounded-full bg-[var(--ok-soft)] px-1.5 py-px text-[10px] font-semibold text-[var(--ok)]">
                                    <Award className="h-2.5 w-2.5" />
                                    {t("最优")}
                                  </span>
                                )}
                              </div>
                              <div className="flex shrink-0 items-center gap-1.5">
                                {cell ? (
                                  renderCompareValue(
                                    cell,
                                    compareMetric,
                                    speedUnit,
                                    effectiveColorScales
                                  )
                                ) : (
                                  <span className="text-[var(--muted)]">—</span>
                                )}
                                <ChevronRight className="h-3.5 w-3.5 text-[var(--muted)]" />
                              </div>
                            </button>
                          );
                        })}
                      </div>
                    </div>
                  ))}
                </div>

                <div className="hidden overflow-x-auto md:block">
                  <table className="w-full border-collapse text-left text-[13px]">
                    <thead>
                      <tr className="border-b border-[var(--line)] bg-[var(--surface-2)]/55 text-xs font-semibold tracking-wide text-[var(--muted)]">
                        <th className="sticky left-0 z-10 min-w-[160px] max-w-[240px] border-r border-[var(--line)] bg-[var(--surface)] px-4 py-2.5">
                          <button
                            type="button"
                            onClick={() => handleHeaderSort("name")}
                            className="group/th inline-flex items-center gap-1 text-left transition-colors hover:text-[var(--ink)]"
                          >
                            <span>{t("代理节点")}</span>
                            {renderSortIcon("name")}
                          </button>
                        </th>
                        <th className="whitespace-nowrap px-3 py-2.5">
                          {t("协议")}
                        </th>
                        {result.backends.map((bid) => {
                          const bState = result.backend_states?.[bid]?.state;
                          return (
                            <th
                              key={bid}
                              className="min-w-[140px] whitespace-nowrap px-3.5 py-2.5"
                            >
                              <span className="inline-flex items-center gap-1.5">
                                <span className="text-[var(--ink)]">
                                  {result.backend_names?.[bid] || bid}
                                </span>
                                {bState && bState !== "completed" && (
                                  <Badge tone={statusTone(bState)}>
                                    {statusLabel(bState)}
                                  </Badge>
                                )}
                              </span>
                            </th>
                          );
                        })}
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-[var(--line)]">
                      {page.map((row) => (
                        <tr
                          key={row.nodeId}
                          className="group transition-colors hover:bg-[var(--surface-2)]/65"
                        >
                          <td className="sticky-col-shadow sticky left-0 z-10 min-w-[160px] max-w-[240px] truncate border-r border-[var(--line)] bg-[var(--surface)] px-4 py-2.5 font-medium text-[var(--ink)] transition-colors group-hover:bg-[var(--surface-2)]">
                            <FlagText text={row.name} size="sm" />
                          </td>
                          <td className="whitespace-nowrap px-3 py-2.5 font-mono text-[11px] uppercase text-[var(--muted)]">
                            {row.protocol || "—"}
                          </td>
                          {result.backends.map((bid) => {
                            const cell = row.cells[bid];
                            if (!cell) {
                              return (
                                <td
                                  key={bid}
                                  className="whitespace-nowrap px-3.5 py-2.5 text-[var(--muted)]"
                                >
                                  —
                                </td>
                              );
                            }
                            return (
                              <td
                                key={bid}
                                className={`whitespace-nowrap tabular-nums transition-colors ${
                                  cell.isBest
                                    ? "bg-[var(--ok-soft)]/55 ring-1 ring-inset ring-[var(--ok-line)]"
                                    : "hover:bg-[var(--surface-2)]"
                                }`}
                              >
                                <button
                                  type="button"
                                  data-report-node={row.nodeId}
                                  data-report-backend={bid}
                                  onClick={() => openDetails(row.nodeId, bid)}
                                  className="inline-flex w-full items-center gap-1.5 px-3.5 py-2.5 text-left"
                                >
                                  <span className="sr-only">{row.name} · {result.backend_names?.[bid] || bid}</span>
                                  {renderCompareValue(
                                    cell,
                                    compareMetric,
                                    speedUnit,
                                    effectiveColorScales
                                  )}
                                  {cell.isBest && (
                                    <Award
                                      aria-label={t("最优")}
                                      className="h-3.5 w-3.5 shrink-0 text-[var(--ok)]"
                                    />
                                  )}
                                </button>
                              </td>
                            );
                          })}
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </>
            )
          }
        </PagedList>
      )}
    </Card>
  );
}
