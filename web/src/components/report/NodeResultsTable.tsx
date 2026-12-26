import React, {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { createPortal } from "react-dom";
import {
  ArrowDown,
  ArrowUp,
  ArrowUpDown,
  Award,
  Check,
  CheckSquare,
  ChevronDown,
  ChevronRight,
  Copy,
  EyeOff,
  Globe,
  LayoutGrid,
  Link2,
  List,
  Loader2,
  Lock,
  MoreHorizontal,
  PackageOpen,
  QrCode,
  RotateCcw,
  SlidersHorizontal,
  Sparkles,
  Square,
  X,
} from "lucide-react";
import { t } from "@/i18n";
import { useToast } from "@/context/ToastContext";
import { FlagSprite, FlagText } from "@/components/FlagText";
import { PagedList } from "@/components/PagedList";
import {
  LatencyBadge,
  MetricCellView,
  ServiceMetricBadge,
  SpeedHeatBadge,
  type ColumnPeaks,
} from "@/components/NodeMetricBadges";
import { SpeedSparkbar } from "@/components/SpeedSparkbar";
import {
  Badge,
  Card,
  DropdownMenu,
  FloatingActionBar,
  SearchInput,
  SegmentedControl,
  Select,
  type DropdownMenuItem,
} from "@/components/ui";
import {
  copyText,
  formatMaxSamples,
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
  getRateTone,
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
import { getRowExitRegion } from "./ReportInsightsPanel";

export const COMPARE_METRICS: { id: CompareMetric; label: string }[] = [
  { id: "overview", label: "综合概览" },
  { id: "latency", label: "延迟" },
  { id: "download", label: "下载速度" },
  { id: "upload", label: "上传速度" },
  { id: "unlocks", label: "解锁数量" },
];

type ColumnCategory =
  | "all"
  | "connectivity"
  | "bandwidth"
  | "topology"
  | "service"
  | "script";
type TableViewStyle = "table" | "cards";
type TableDensity = "comfortable" | "compact";
type TableGroupBy = "none" | "region" | "health";

const PREF_HIDDEN_COLS = "shione-report-hidden-cols";
const PREF_VIEW_STYLE = "shione-report-view-style";
const PREF_DENSITY = "shione-report-table-density";
const PREF_GROUP_BY = "shione-report-group-by";
const PREF_SPEED_UNIT = "shione-speed-unit";

function isNumericMetricItem(itemId: string): boolean {
  return (
    itemId.startsWith("latency.") ||
    itemId === "connectivity.http" ||
    itemId.includes("latency") ||
    itemId.includes("loss") ||
    isBandwidthItemId(itemId)
  );
}

function readStringPref<T extends string>(
  key: string,
  allowed: readonly T[],
  fallback: T
): T {
  try {
    if (typeof window !== "undefined" && window.localStorage) {
      const val = window.localStorage.getItem(key) as T | null;
      if (val && allowed.includes(val)) return val;
    }
  } catch {
    // ignore storage failures
  }
  return fallback;
}

function writeStringPref(key: string, value: string): void {
  try {
    if (typeof window !== "undefined" && window.localStorage) {
      window.localStorage.setItem(key, value);
    }
  } catch {
    // ignore storage failures
  }
}

function readHiddenColsPref(): string[] {
  try {
    if (typeof window !== "undefined" && window.localStorage) {
      const raw = window.localStorage.getItem(PREF_HIDDEN_COLS);
      if (raw) {
        const parsed = JSON.parse(raw);
        if (Array.isArray(parsed)) {
          return parsed.filter((x): x is string => typeof x === "string");
        }
      }
    }
  } catch {
    // ignore storage failures
  }
  return [];
}

function writeHiddenColsPref(cols: string[]): void {
  try {
    if (typeof window !== "undefined" && window.localStorage) {
      window.localStorage.setItem(PREF_HIDDEN_COLS, JSON.stringify(cols));
    }
  } catch {
    // ignore storage failures
  }
}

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

function rowStatusDotClass(
  row: NormalizedReportRow<Measurement, NetworkInfo>
): string {
  if (row.queued) return "bg-[var(--muted)]/60";
  if (row.inProgress && !row.hasFailure) return "bg-[var(--info)] animate-pulse";
  return row.healthy ? "bg-[var(--ok)]" : "bg-[var(--bad)]";
}

function HorizontalScrollTable({ children }: { children: React.ReactNode }) {
  const scrollerRef = useRef<HTMLDivElement | null>(null);
  const [canScrollRight, setCanScrollRight] = useState(false);

  const checkScroll = useCallback(() => {
    const el = scrollerRef.current;
    if (!el) return;
    const overflow = el.scrollWidth - el.clientWidth;
    setCanScrollRight(overflow > 6 && el.scrollLeft < overflow - 4);
  }, []);

  useEffect(() => {
    checkScroll();
    const el = scrollerRef.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(() => checkScroll());
    ro.observe(el);
    if (el.firstElementChild) {
      ro.observe(el.firstElementChild);
    }
    return () => ro.disconnect();
  }, [checkScroll]);

  return (
    <div className="relative hidden md:block">
      <div
        ref={scrollerRef}
        onScroll={checkScroll}
        className="overflow-x-auto"
      >
        {children}
      </div>
      {canScrollRight && (
        <>
          <div
            aria-hidden="true"
            className="pointer-events-none absolute inset-y-0 right-0 z-20 w-10 bg-gradient-to-l from-[var(--surface)] via-[var(--surface)]/75 to-transparent"
          />
          <button
            type="button"
            aria-label={t("更多")}
            title={t("更多")}
            onClick={() => {
              const el = scrollerRef.current;
              if (!el) return;
              el.scrollBy({
                left: Math.max(220, Math.round(el.clientWidth * 0.55)),
                behavior: "smooth",
              });
            }}
            className="btn-secondary absolute right-2 top-2 z-30 inline-flex h-6 w-6 items-center justify-center rounded-md text-[var(--muted)] hover:text-[var(--ink)]"
          >
            <ChevronRight className="h-3.5 w-3.5" />
          </button>
        </>
      )}
    </div>
  );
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
    return (
      <LatencyBadge ms={cell.minLatency} compact colorScales={colorScales} />
    );
  }

  if (metric === "download") {
    if (cell.maxDownload === null) {
      return <span className="text-[var(--muted)]">—</span>;
    }
    return (
      <span className="inline-flex items-center gap-1.5 tabular-nums">
        <SpeedHeatBadge
          mbps={cell.maxDownload}
          speedUnit={speedUnit}
          compact
          colorScales={colorScales}
        />
        {cell.peakDownload !== null &&
          cell.peakDownload > cell.maxDownload * 1.05 && (
            <span className="text-[11px] text-[var(--muted)]">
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
    return (
      <span className="inline-flex items-center gap-1.5 tabular-nums">
        <SpeedHeatBadge
          mbps={cell.maxUpload}
          speedUnit={speedUnit}
          compact
          colorScales={colorScales}
        />
        {cell.peakUpload !== null &&
          cell.peakUpload > cell.maxUpload * 1.05 && (
            <span className="text-[11px] text-[var(--muted)]">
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
  lang?: string;
  /** Whether the task is actively streaming live results (locks row order to avoid jumps). */
  isActive?: boolean;
  /** Optional insight facet badge & clear callback */
  activeFacetLabel?: string;
  onClearFacet?: () => void;
  /** Optional multi-select & batch/inline actions (strictly omitted on SharePage) */
  selectable?: boolean;
  selectedNodeIds?: Set<string>;
  onToggleSelectNode?: (nodeId: string) => void;
  onToggleSelectAll?: (nodeIds: string[], select: boolean) => void;
  onClearSelection?: () => void;
  onCopySelectedLinks?: (nodeIds: string[]) => void | Promise<void>;
  onExportSelected?: (nodeIds: string[]) => void;
  onRetestSelected?: (nodeIds: string[]) => void;
  onCopyNodeLink?: (nodeId: string) => void;
  onShowNodeQr?: (nodeId: string) => void;
  onRetestSingleNode?: (nodeId: string) => void;
  retestingBatch?: boolean;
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
  lang = "zh",
  isActive = false,
  activeFacetLabel,
  onClearFacet,
  selectable = false,
  selectedNodeIds,
  onToggleSelectNode,
  onToggleSelectAll,
  onClearSelection,
  onCopySelectedLinks,
  onExportSelected,
  onRetestSelected,
  onCopyNodeLink,
  onShowNodeQr,
  onRetestSingleNode,
  retestingBatch = false,
}: NodeResultsTableProps) {
  const { toast } = useToast();
  const effectiveColorScales =
    colorScales ||
    (typeof document !== "undefined" &&
    document.documentElement.getAttribute("data-theme") === "dark"
      ? DEFAULT_DARK_COLOR_SCALES
      : DEFAULT_LIGHT_COLOR_SCALES);
  const isCompare = mode === "compare";
  const canMultiSelect = Boolean(selectable && !isCompare && selectedNodeIds);

  // Live streaming order lock: freeze row re-sorting while `isActive` so rows
  // populate in place without jumping under the user's cursor.
  const [liveSortUnlocked, setLiveSortUnlocked] = useState(false);
  const liveOrderRef = useRef<Map<string, number>>(new Map());
  const prevTaskIdRef = useRef(result.task_id);

  useEffect(() => {
    if (prevTaskIdRef.current !== result.task_id) {
      prevTaskIdRef.current = result.task_id;
      liveOrderRef.current = new Map();
      setLiveSortUnlocked(false);
    }
  }, [result.task_id]);

  useEffect(() => {
    if (!isActive) {
      setLiveSortUnlocked(false);
      liveOrderRef.current = new Map();
    }
  }, [isActive]);

  const effectiveRows = useMemo(() => {
    if (!isActive || liveSortUnlocked || isCompare) return rows;
    const orderMap = liveOrderRef.current;
    // Register any new rows in their stable original index order
    const unseen = rows.filter((r) => !orderMap.has(r.nodeId));
    if (unseen.length > 0) {
      unseen
        .slice()
        .sort((a, b) => a.idx - b.idx)
        .forEach((r) => {
          orderMap.set(r.nodeId, orderMap.size);
        });
    }
    return rows
      .slice()
      .sort(
        (a, b) =>
          (orderMap.get(a.nodeId) ?? a.idx) - (orderMap.get(b.nodeId) ?? b.idx)
      );
  }, [rows, isActive, liveSortUnlocked, isCompare]);

  const liveSortLocked = Boolean(
    isActive && !liveSortUnlocked && !isCompare && sortCol !== "original"
  );

  // Keyboard navigation refs & active row highlight state
  const searchInputRef = useRef<HTMLInputElement | null>(null);
  const tableContainerRef = useRef<HTMLDivElement | null>(null);
  const [activeRowIndex, setActiveRowIndex] = useState<number | null>(null);

  useEffect(() => {
    setActiveRowIndex((prev) => {
      if (prev === null) return null;
      if (effectiveRows.length === 0) return null;
      return Math.min(prev, effectiveRows.length - 1);
    });
  }, [effectiveRows.length]);

  useEffect(() => {
    setActiveRowIndex(null);
  }, [listKey]);

  // A live sort can move the opener to another page while the drawer is open.
  const [opener, setOpener] = useState<{
    node: string;
    backend?: string;
  } | null>(null);
  const openDetails = useCallback(
    (node: string, backend?: string) => {
      setOpener({ node, backend });
      if (backend && onSelectCompareCell) onSelectCompareCell(node, backend);
      else onSelectNode(node);
    },
    [onSelectCompareCell, onSelectNode]
  );

  const revealIndex =
    !drawerOpen && opener
      ? (isCompare ? compareRows : effectiveRows).findIndex(
          (row) => row.nodeId === opener.node
        )
      : -1;
  useLayoutEffect(() => {
    if (drawerOpen || !opener) return;
    const trigger = Array.from(
      document.querySelectorAll<HTMLButtonElement>("button[data-report-node]")
    ).find(
      (el) =>
        el.dataset.reportNode === opener.node &&
        el.dataset.reportBackend === opener.backend &&
        el.getClientRects().length
    );
    const target = trigger ?? document.getElementById("node-results");
    target?.focus({ preventScroll: true });
    target?.scrollIntoView({ block: "nearest", inline: "nearest" });
    setOpener(null);
  }, [drawerOpen, opener]);

  const [categoryFilter, setCategoryFilter] = useState<ColumnCategory>("all");
  const [hiddenCols, setHiddenCols] = useState<string[]>(() =>
    readHiddenColsPref()
  );
  const [viewStyle, setViewStyle] = useState<TableViewStyle>(() =>
    readStringPref(PREF_VIEW_STYLE, ["table", "cards"] as const, "table")
  );
  const [density, setDensity] = useState<TableDensity>(() =>
    readStringPref(
      PREF_DENSITY,
      ["comfortable", "compact"] as const,
      "comfortable"
    )
  );
  const [groupBy, setGroupBy] = useState<TableGroupBy>(() =>
    readStringPref(PREF_GROUP_BY, ["none", "region", "health"] as const, "none")
  );
  const [collapsedGroups, setCollapsedGroups] = useState<
    Record<string, boolean>
  >({});

  // Consolidated Display Popover state & positioning
  const [displayOpen, setDisplayOpen] = useState(false);
  const displayTriggerRef = useRef<HTMLButtonElement | null>(null);
  const displayPanelRef = useRef<HTMLDivElement | null>(null);
  const [displayPos, setDisplayPos] = useState<{
    left: number;
    top?: number;
    bottom?: number;
    width: number;
    maxHeight: number;
  } | null>(null);

  const updateDisplayPos = useCallback(() => {
    const btn = displayTriggerRef.current;
    if (!btn) return;
    const rect = btn.getBoundingClientRect();
    const vw = window.innerWidth;
    const vh = window.innerHeight;
    if (
      (rect.width === 0 && rect.height === 0) ||
      rect.bottom < 0 ||
      rect.top > vh
    ) {
      setDisplayOpen(false);
      return;
    }
    const gap = 6;
    const edgePad = 10;
    const width = Math.min(288, Math.max(240, vw - edgePad * 2));
    const left = Math.max(edgePad, Math.min(rect.right - width, vw - width - edgePad));
    const spaceBelow = Math.max(0, vh - rect.bottom - gap - edgePad);
    const spaceAbove = Math.max(0, rect.top - gap - edgePad);
    if (spaceBelow < 240 && spaceAbove > spaceBelow) {
      setDisplayPos({
        left,
        bottom: Math.max(edgePad, vh - rect.top + gap),
        width,
        maxHeight: Math.min(480, Math.max(180, spaceAbove)),
      });
    } else {
      setDisplayPos({
        left,
        top: Math.max(edgePad, rect.bottom + gap),
        width,
        maxHeight: Math.min(480, Math.max(180, spaceBelow)),
      });
    }
  }, []);

  useLayoutEffect(() => {
    if (!displayOpen) {
      setDisplayPos(null);
      return;
    }
    updateDisplayPos();
    const raf = window.requestAnimationFrame(updateDisplayPos);
    return () => window.cancelAnimationFrame(raf);
  }, [displayOpen, updateDisplayPos]);

  useEffect(() => {
    if (!displayOpen) return;
    const onPointerDown = (e: PointerEvent) => {
      const target = e.target as Node | null;
      if (!target) return;
      if (displayTriggerRef.current?.contains(target)) return;
      if (displayPanelRef.current?.contains(target)) return;
      setDisplayOpen(false);
    };
    const onResize = () => updateDisplayPos();
    const onScroll = (e: Event) => {
      const target = e.target as Node | null;
      if (target && displayPanelRef.current?.contains(target)) return;
      updateDisplayPos();
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        setDisplayOpen(false);
        displayTriggerRef.current?.focus();
      }
    };
    document.addEventListener("pointerdown", onPointerDown);
    window.addEventListener("resize", onResize);
    window.addEventListener("scroll", onScroll, true);
    window.addEventListener("keydown", onKey, true);
    return () => {
      document.removeEventListener("pointerdown", onPointerDown);
      window.removeEventListener("resize", onResize);
      window.removeEventListener("scroll", onScroll, true);
      window.removeEventListener("keydown", onKey, true);
    };
  }, [displayOpen, updateDisplayPos]);

  const handleSpeedUnitSelect = useCallback(
    (next: SpeedUnit) => {
      writeStringPref(PREF_SPEED_UNIT, next);
      onSpeedUnitChange?.(next);
    },
    [onSpeedUnitChange]
  );

  useEffect(() => {
    writeHiddenColsPref(hiddenCols);
  }, [hiddenCols]);

  useEffect(() => {
    writeStringPref(PREF_VIEW_STYLE, viewStyle);
  }, [viewStyle]);

  useEffect(() => {
    writeStringPref(PREF_DENSITY, density);
  }, [density]);

  useEffect(() => {
    writeStringPref(PREF_GROUP_BY, groupBy);
  }, [groupBy]);

  // Keyboard ergonomics: `/` search, `J`/`K` (or `↓`/`↑` when focused) move row, `Enter` inspect, `Esc` clear
  useEffect(() => {
    if (drawerOpen) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey) return;
      const target = e.target as HTMLElement | null;
      const inEditable = Boolean(
        target &&
          (target.tagName === "INPUT" ||
            target.tagName === "TEXTAREA" ||
            target.tagName === "SELECT" ||
            target.isContentEditable)
      );

      if (e.key === "/" && !inEditable) {
        e.preventDefault();
        searchInputRef.current?.focus();
        searchInputRef.current?.select();
        return;
      }

      if (inEditable) {
        if (e.key === "Escape" && target === searchInputRef.current && !search) {
          searchInputRef.current?.blur();
        }
        return;
      }

      if (isCompare || effectiveRows.length === 0) return;

      const tableFocused = Boolean(
        target && tableContainerRef.current?.contains(target)
      );
      const isDown = e.key === "j" || e.key === "J" || (e.key === "ArrowDown" && tableFocused);
      const isUp = e.key === "k" || e.key === "K" || (e.key === "ArrowUp" && tableFocused);

      if (isDown) {
        e.preventDefault();
        setActiveRowIndex((prev) => {
          const next = prev === null ? 0 : Math.min(effectiveRows.length - 1, prev + 1);
          const nodeId = effectiveRows[next]?.nodeId;
          if (nodeId) {
            requestAnimationFrame(() => {
              document
                .querySelector(`[data-report-row="${CSS.escape(nodeId)}"]`)
                ?.scrollIntoView({ block: "nearest" });
            });
          }
          return next;
        });
        return;
      }

      if (isUp) {
        e.preventDefault();
        setActiveRowIndex((prev) => {
          const next = prev === null ? effectiveRows.length - 1 : Math.max(0, prev - 1);
          const nodeId = effectiveRows[next]?.nodeId;
          if (nodeId) {
            requestAnimationFrame(() => {
              document
                .querySelector(`[data-report-row="${CSS.escape(nodeId)}"]`)
                ?.scrollIntoView({ block: "nearest" });
            });
          }
          return next;
        });
        return;
      }

      if (
        e.key === "Enter" &&
        activeRowIndex !== null &&
        target &&
        target.tagName !== "BUTTON" &&
        target.tagName !== "A"
      ) {
        const chosen = effectiveRows[activeRowIndex];
        if (chosen) {
          e.preventDefault();
          openDetails(chosen.nodeId);
        }
        return;
      }

      if (e.key === "Escape") {
        if (activeRowIndex !== null) {
          e.preventDefault();
          setActiveRowIndex(null);
        } else if (selectedNodeIds && selectedNodeIds.size > 0 && onClearSelection) {
          e.preventDefault();
          onClearSelection();
        } else if (search) {
          e.preventDefault();
          onSearchChange("");
        }
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [
    drawerOpen,
    isCompare,
    effectiveRows,
    activeRowIndex,
    openDetails,
    selectedNodeIds,
    onClearSelection,
    search,
    onSearchChange,
  ]);

  const isCompact = density === "compact";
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
    if (isActive) setLiveSortUnlocked(true);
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

  const displayCustomizedCount =
    hiddenCols.length +
    (categoryFilter !== "all" ? 1 : 0) +
    (groupBy !== "none" ? 1 : 0) +
    (density === "compact" ? 1 : 0) +
    (viewStyle === "cards" ? 1 : 0);

  const hasActiveFilterOrSearch = Boolean(
    search.trim() || rowFilter !== "all" || activeFacetLabel
  );

  // Grouped rows for region / health grouping modes
  interface RowGroup {
    key: string;
    label: string;
    flagCode: string | null;
    dotTone?: "ok" | "bad" | "info";
    rows: NormalizedReportRow<Measurement, NetworkInfo>[];
    healthyCount: number;
  }

  const groupedRows = useMemo<RowGroup[] | null>(() => {
    if (isCompare || groupBy === "none") return null;

    if (groupBy === "health") {
      const healthy: NormalizedReportRow<Measurement, NetworkInfo>[] = [];
      const running: NormalizedReportRow<Measurement, NetworkInfo>[] = [];
      const issues: NormalizedReportRow<Measurement, NetworkInfo>[] = [];
      for (const r of effectiveRows) {
        if (r.queued || (r.inProgress && !r.hasFailure)) running.push(r);
        else if (r.healthy) healthy.push(r);
        else issues.push(r);
      }
      const out: RowGroup[] = [];
      if (healthy.length > 0) {
        out.push({
          key: "health:ok",
          label: t("正常节点"),
          flagCode: null,
          dotTone: "ok",
          rows: healthy,
          healthyCount: healthy.length,
        });
      }
      if (running.length > 0) {
        out.push({
          key: "health:running",
          label: t("检测中 / 排队"),
          flagCode: null,
          dotTone: "info",
          rows: running,
          healthyCount: 0,
        });
      }
      if (issues.length > 0) {
        out.push({
          key: "health:issues",
          label: t("异常节点"),
          flagCode: null,
          dotTone: "bad",
          rows: issues,
          healthyCount: 0,
        });
      }
      return out;
    }

    // groupBy === "region"
    const map = new Map<string, RowGroup>();
    for (const r of effectiveRows) {
      const reg = getRowExitRegion(r, lang);
      const key = reg?.key || "__unknown__";
      const label = reg?.label || t("未解析地区");
      const flagCode = reg?.flagCode || null;
      const cur = map.get(key);
      if (cur) {
        cur.rows.push(r);
        if (r.healthy) cur.healthyCount++;
      } else {
        map.set(key, {
          key,
          label,
          flagCode,
          rows: [r],
          healthyCount: r.healthy ? 1 : 0,
        });
      }
    }
    return Array.from(map.values()).sort(
      (a, b) =>
        (a.key === "__unknown__" ? 1 : b.key === "__unknown__" ? -1 : 0) ||
        b.rows.length - a.rows.length ||
        a.label.localeCompare(b.label)
    );
  }, [isCompare, groupBy, effectiveRows, lang]);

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
        if (top === undefined)
          return { text: "—", tone: "neutral" as Tone, title: "" };
        return {
          text: formatSpeedCompact(top, speedUnit),
          tone: "neutral" as Tone,
          title: t("本列最高"),
        };
      }
      if (col.kind === "bw_series") {
        return {
          text: formatMaxSamples(rows, col.itemId),
          tone: "neutral" as Tone,
          title: "",
        };
      }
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
      if (evaluated === 0)
        return {
          text: "—",
          color: undefined as string | undefined,
          title: "",
        };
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
  }, [
    isCompare,
    rows,
    desktopColumns,
    itemMaxPeaks,
    speedUnit,
    effectiveColorScales,
  ]);

  const sortOptions = useMemo(() => {
    const base = [
      { value: "original", label: t("原始顺序") },
      { value: "latency", label: t("延迟最低") },
      { value: "download", label: t("下载均速最快") },
      { value: "download_peak", label: t("下载峰值最快") },
      { value: "upload", label: t("上传均速最快") },
      { value: "upload_peak", label: t("上传峰值最快") },
      { value: "unlocks", label: t("解锁最多") },
      { value: "name", label: t("名称排序") },
    ];
    if (sortCol === "protocol") {
      return [...base, { value: "protocol", label: t("协议") }];
    }
    if (sortCol.startsWith("item:")) {
      const id = sortCol.slice(5);
      const baseLabel = itemLabels.get(id) || id;
      const colLabel = isBandwidthItemId(id)
        ? bandwidthSubColumnLabels(id, baseLabel).avg
        : baseLabel;
      return [...base, { value: sortCol, label: colLabel }];
    }
    if (sortCol.startsWith("item_peak:")) {
      const id = sortCol.slice(10);
      const baseLabel = itemLabels.get(id) || id;
      const colLabel = bandwidthSubColumnLabels(id, baseLabel).max;
      return [...base, { value: sortCol, label: colLabel }];
    }
    return base;
  }, [sortCol, itemLabels]);

  const buildRowQuickMenu = useCallback(
    (row: NormalizedReportRow<Measurement, NetworkInfo>): DropdownMenuItem[] => {
      const items: DropdownMenuItem[] = [
        {
          id: "open-drawer",
          label: t("查看节点详情"),
          icon: <ChevronRight className="h-3.5 w-3.5" />,
          onSelect: () => openDetails(row.nodeId),
        },
        {
          id: "copy-name",
          label: t("复制节点名"),
          icon: <Copy className="h-3.5 w-3.5" />,
          onSelect: async () => {
            const ok = await copyText(row.name);
            toast(
              ok ? t("已复制节点名。") : t("复制失败"),
              ok ? "ok" : "error"
            );
          },
        },
      ];
      if (onCopyNodeLink) {
        items.push({
          id: "copy-link",
          label: t("复制分享链接"),
          icon: <Link2 className="h-3.5 w-3.5" />,
          dividerBefore: true,
          onSelect: () => onCopyNodeLink(row.nodeId),
        });
      }
      if (onShowNodeQr) {
        items.push({
          id: "show-qr",
          label: t("离线二维码"),
          icon: <QrCode className="h-3.5 w-3.5" />,
          onSelect: () => onShowNodeQr(row.nodeId),
        });
      }
      if (onRetestSingleNode) {
        items.push({
          id: "retest-node",
          label: t("单节点重测"),
          icon: <RotateCcw className="h-3.5 w-3.5" />,
          disabled: retestingBatch,
          dividerBefore: !onCopyNodeLink && !onShowNodeQr,
          onSelect: () => onRetestSingleNode(row.nodeId),
        });
      }
      return items;
    },
    [onCopyNodeLink, onShowNodeQr, onRetestSingleNode, retestingBatch, toast]
  );

  const selectedIdsList = useMemo(
    () => (selectedNodeIds ? Array.from(selectedNodeIds) : []),
    [selectedNodeIds]
  );

  const handleCopySelectedNames = async () => {
    if (!selectedNodeIds || selectedNodeIds.size === 0) return;
    const names: string[] = [];
    for (const id of result.node_order || []) {
      if (selectedNodeIds.has(id)) {
        names.push(result.node_names?.[id] || id);
      }
    }
    if (names.length === 0) return;
    const ok = await copyText(names.join("\n"));
    toast(
      ok
        ? t("已复制 {0} 个节点名称到剪贴板。", names.length)
        : t("复制失败"),
      ok ? "ok" : "error"
    );
  };

  const renderMobileCard = (
    row: NormalizedReportRow<Measurement, NetworkInfo>
  ) => {
    const checked = Boolean(canMultiSelect && selectedNodeIds?.has(row.nodeId));
    const serviceItems = visibleItems.filter(
      (id) => inferItemCategory(id, offeredCatMap) === "service"
    );
    const bandwidthItems = visibleItems.filter((id) => isBandwidthItemId(id));
    const coreItems = visibleItems.filter(
      (id) =>
        inferItemCategory(id, offeredCatMap) !== "service" &&
        !isBandwidthItemId(id)
    );
    const isRouteItem = (id: string) => id.startsWith("topology.");
    const scalarItems = coreItems.filter((id) => !isRouteItem(id));
    const routeItems = coreItems
      .filter((id) => isRouteItem(id))
      .sort((a, b) => {
        const rank = (id: string) =>
          id === "topology.node_entry" ? 0 : id === "topology.exit_ip" ? 1 : 2;
        return rank(a) - rank(b);
      });

    return (
      <div
        key={row.nodeId}
        className={`flex items-start gap-1.5 px-3 py-3 transition-colors ${
          checked
            ? "bg-[var(--brand-soft)]/35"
            : "hover:bg-[var(--surface-2)]/50"
        }`}
      >
        {canMultiSelect && onToggleSelectNode && (
          <button
            type="button"
            aria-label={t("选择节点「{0}」", row.name)}
            aria-pressed={checked}
            onClick={(e) => {
              e.stopPropagation();
              onToggleSelectNode(row.nodeId);
            }}
            className="mt-0.5 flex h-7 w-7 shrink-0 items-center justify-center rounded-lg text-[var(--muted)] transition-colors hover:bg-[var(--surface-2)] hover:text-[var(--brand)]"
          >
            {checked ? (
              <CheckSquare className="h-4 w-4 text-[var(--brand)]" />
            ) : (
              <Square className="h-4 w-4" />
            )}
          </button>
        )}

        <div className="min-w-0 flex-1 space-y-2.5">
          <div className="flex items-center justify-between gap-2">
            <button
              type="button"
              data-report-node={row.nodeId}
              onClick={() => openDetails(row.nodeId)}
              className="flex min-w-0 flex-1 items-center gap-2 text-left"
            >
              <span
                className={`h-2.5 w-2.5 shrink-0 rounded-full ${rowStatusDotClass(row)}`}
              />
              <span className="truncate text-[14px] font-semibold text-[var(--ink)]">
                <FlagText text={row.name} size="sm" />
              </span>
            </button>
            <div className="flex shrink-0 items-center gap-1">
              {showProtocolCol && row.protocol && (
                <span className="rounded-md border border-[var(--line)] bg-[var(--surface-2)] px-1.5 py-0.5 font-mono text-[10px] font-medium uppercase text-[var(--muted)]">
                  {row.protocol}
                </span>
              )}
              <DropdownMenu
                ariaLabel={t("节点快捷操作")}
                align="right"
                minWidth={168}
                items={buildRowQuickMenu(row)}
                triggerClassName="btn-ghost inline-flex h-7 w-7 items-center justify-center rounded-md text-[var(--muted)] hover:text-[var(--ink)]"
                trigger={<MoreHorizontal className="h-4 w-4" />}
              />
            </div>
          </div>

          <button
            type="button"
            onClick={() => openDetails(row.nodeId)}
            className="flex w-full flex-col gap-2 text-left"
          >
            {bandwidthItems.length > 0 && (
              <div className="space-y-2">
                {bandwidthItems.map((itemId) => {
                  const meas = row.measurements.get(itemId);
                  const avgMbps = extractAvgSpeedMbps(meas);
                  const peakMbps = extractPeakSpeedMbps(meas);
                  return (
                    <div
                      key={itemId}
                      className="rounded-lg border border-[var(--line)] bg-[var(--surface-2)]/40 px-2.5 py-2"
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
                    ? "flex items-center justify-between gap-2 rounded-lg border border-[var(--line)] bg-[var(--surface-2)]/35 px-3 py-2 text-xs"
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
                      className="flex min-w-0 flex-col gap-1 rounded-lg border border-[var(--line)] bg-[var(--surface-2)]/35 px-2.5 py-2 [&:last-child:nth-child(odd)]:col-span-2 [&:last-child:nth-child(odd)]:flex-row [&:last-child:nth-child(odd)]:items-center [&:last-child:nth-child(odd)]:justify-between"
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
              <div className="divide-y divide-[var(--line)]/60 rounded-lg border border-[var(--line)] bg-[var(--surface-2)]/35 text-xs">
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
                          className="inline-flex items-center gap-1 rounded-md border border-[var(--line)] bg-[var(--surface-2)]/60 px-2 py-0.5 text-[11px] text-[var(--muted)]"
                        >
                          {row.inProgress && (
                            <Loader2 className="h-2.5 w-2.5 animate-spin text-[var(--brand)]" />
                          )}
                          <span>{label}</span>
                        </span>
                      );
                    }
                    return (
                      <ServiceMetricBadge
                        key={itemId}
                        label={label}
                        measurement={meas}
                        compact
                        colorScales={effectiveColorScales}
                      />
                    );
                  })}
                </div>
              </div>
            )}
          </button>
        </div>
      </div>
    );
  };

  const renderDesktopCardGrid = (
    items: readonly NormalizedReportRow<Measurement, NetworkInfo>[]
  ) => (
    <div
      className={`hidden md:grid md:grid-cols-2 xl:grid-cols-3 ${
        isCompact ? "gap-2.5 p-3" : "gap-3 p-4"
      }`}
    >
      {items.map((row) => {
        const checked = Boolean(
          canMultiSelect && selectedNodeIds?.has(row.nodeId)
        );
        const reg = getRowExitRegion(row, lang);
        const dlMeas = row.measurements.get("bandwidth.download");
        const ulMeas = row.measurements.get("bandwidth.upload");
        const serviceItems = visibleItems.filter(
          (id) => inferItemCategory(id, offeredCatMap) === "service"
        );
        const unlockedServices = serviceItems.filter((id) => {
          const st = row.measurements.get(id)?.status;
          return st === "success" || st === "partial";
        });

        return (
          <div
            key={row.nodeId}
            onClick={() => openDetails(row.nodeId)}
            className={`group flex cursor-pointer flex-col justify-between rounded-xl border transition-all ${
              isCompact ? "gap-2 p-2.5" : "gap-2.5 p-3.5"
            } ${
              checked
                ? "border-[var(--brand)] bg-[var(--brand-soft)]/35 ring-1 ring-inset ring-[var(--brand-line)]"
                : "border-[var(--line)] bg-[var(--surface)] hover:border-[var(--line-strong)] hover:bg-[var(--surface-2)]/35"
            }`}
          >
            {/* Card header */}
            <div className="flex items-start justify-between gap-2">
              <div className="flex min-w-0 flex-1 items-center gap-1.5">
                {canMultiSelect && onToggleSelectNode && (
                  <button
                    type="button"
                    aria-label={t("选择节点「{0}」", row.name)}
                    aria-pressed={checked}
                    onClick={(e) => {
                      e.stopPropagation();
                      onToggleSelectNode(row.nodeId);
                    }}
                    className="flex h-6 w-6 shrink-0 items-center justify-center rounded-md text-[var(--muted)] transition-colors hover:bg-[var(--surface-2)] hover:text-[var(--brand)]"
                  >
                    {checked ? (
                      <CheckSquare className="h-3.5 w-3.5 text-[var(--brand)]" />
                    ) : (
                      <Square className="h-3.5 w-3.5" />
                    )}
                  </button>
                )}
                <span
                  className={`h-2 w-2 shrink-0 rounded-full ${rowStatusDotClass(row)}`}
                />
                {reg?.flagCode && <FlagSprite code={reg.flagCode} size="xs" />}
                <button
                  type="button"
                  data-report-node={row.nodeId}
                  onClick={(e) => {
                    e.stopPropagation();
                    openDetails(row.nodeId);
                  }}
                  className="truncate text-left text-xs font-semibold text-[var(--ink)]"
                >
                  <FlagText text={row.name} size="xs" />
                </button>
              </div>
              <div
                className="flex shrink-0 items-center gap-1"
                onClick={(e) => e.stopPropagation()}
              >
                {showProtocolCol && row.protocol && (
                  <span className="rounded border border-[var(--line)] bg-[var(--surface-2)] px-1.5 py-px font-mono text-[10px] uppercase text-[var(--muted)]">
                    {row.protocol}
                  </span>
                )}
                <DropdownMenu
                  ariaLabel={t("节点快捷操作")}
                  align="right"
                  minWidth={168}
                  items={buildRowQuickMenu(row)}
                  triggerClassName="btn-ghost inline-flex h-6 w-6 items-center justify-center rounded-md text-[var(--muted)] opacity-75 hover:opacity-100 hover:text-[var(--ink)]"
                  trigger={<MoreHorizontal className="h-3.5 w-3.5" />}
                />
              </div>
            </div>

            {/* Key metrics strip */}
            <div className="flex flex-wrap items-center gap-1.5 tabular-nums">
              {Number.isFinite(row.minLatency) && (
                <LatencyBadge
                  ms={row.minLatency}
                  compact
                  colorScales={effectiveColorScales}
                />
              )}
              {row.maxDownload > 0 && (
                <SpeedHeatBadge
                  mbps={row.maxDownload}
                  speedUnit={speedUnit}
                  compact
                  colorScales={effectiveColorScales}
                />
              )}
              {row.maxUpload > 0 && row.maxDownload === 0 && (
                <SpeedHeatBadge
                  mbps={row.maxUpload}
                  speedUnit={speedUnit}
                  compact
                  colorScales={effectiveColorScales}
                />
              )}
              {reg?.label && (
                <span className="inline-flex max-w-[120px] items-center gap-1 truncate rounded-md border border-[var(--line)] bg-[var(--surface-2)]/65 px-1.5 py-0.5 text-[11px] text-[var(--ink-2)]">
                  <span className="truncate">{reg.label}</span>
                </span>
              )}
              {row.queued && <Badge tone="info">{t("排队中")}</Badge>}
              {!row.queued && row.inProgress && !row.hasFailure && (
                <Badge tone="info">{t("检测中")}</Badge>
              )}
              {!row.queued && !row.inProgress && !row.healthy && (
                <Badge tone="bad">{t("异常")}</Badge>
              )}
            </div>

            {/* Compact sparkbar if download/upload samples exist */}
            {showSpeedSeries && (dlMeas || ulMeas) && (
              <SpeedSparkbar
                measurement={dlMeas || ulMeas}
                speedUnit={speedUnit}
                scaleMaxMbps={
                  dlMeas
                    ? columnPeaks.maxDownloadMbps
                    : columnPeaks.maxUploadMbps
                }
                compact
                interactive={false}
                colorScales={effectiveColorScales}
              />
            )}

            {/* Unlock summary footer */}
            {serviceItems.length > 0 && (
              <div className="flex flex-wrap items-center gap-1 border-t border-[var(--line)]/70 pt-2">
                {unlockedServices.length > 0 ? (
                  <>
                    {unlockedServices.slice(0, 4).map((sid) => (
                      <ServiceMetricBadge
                        key={sid}
                        label={itemLabels.get(sid) || sid}
                        measurement={row.measurements.get(sid)}
                        compact
                        colorScales={effectiveColorScales}
                      />
                    ))}
                    {unlockedServices.length > 4 && (
                      <Badge tone="neutral" className="text-[10.5px] tabular-nums">
                        +{unlockedServices.length - 4}
                      </Badge>
                    )}
                  </>
                ) : (
                  <span className="text-[11px] text-[var(--muted)]">
                    {t("解锁")} 0/{serviceItems.length}
                  </span>
                )}
              </div>
            )}
          </div>
        );
      })}
    </div>
  );

  const renderDesktopTable = (
    items: readonly NormalizedReportRow<Measurement, NetworkInfo>[],
    showFooter: boolean
  ) => {
    const allInListSelected =
      canMultiSelect &&
      items.length > 0 &&
      items.every((r) => selectedNodeIds?.has(r.nodeId));
    const cellPy = isCompact ? "py-1.5" : "py-3";
    const cellBwPy = isCompact ? "py-1.5" : "py-2.5";

    return (
      <HorizontalScrollTable>
        <table
          className={`w-full border-collapse text-left ${
            isCompact ? "text-xs" : "text-[13px]"
          }`}
        >
          <thead>
            <tr className="border-b border-[var(--line)] bg-[var(--surface-2)]/55 text-xs font-semibold tracking-wide text-[var(--muted)]">
              <th className="sticky-col-shadow sticky left-0 z-10 border-r border-[var(--line)] bg-[var(--surface)] px-3 py-2.5 sm:px-4">
                <div className="flex items-center gap-2">
                  {canMultiSelect && onToggleSelectAll && (
                    <button
                      type="button"
                      aria-label={
                        allInListSelected
                          ? t("取消全选当前页节点")
                          : t("全选当前页节点")
                      }
                      aria-pressed={allInListSelected}
                      onClick={() =>
                        onToggleSelectAll(
                          items.map((r) => r.nodeId),
                          !allInListSelected
                        )
                      }
                      className="flex h-5 w-5 shrink-0 items-center justify-center rounded text-[var(--muted)] transition-colors hover:text-[var(--brand)]"
                    >
                      {allInListSelected ? (
                        <CheckSquare className="h-3.5 w-3.5 text-[var(--brand)]" />
                      ) : (
                        <Square className="h-3.5 w-3.5" />
                      )}
                    </button>
                  )}
                  <button
                    type="button"
                    onClick={() => handleHeaderSort("name")}
                    className="group/th inline-flex items-center gap-1 text-left transition-colors hover:text-[var(--ink)]"
                  >
                    <span>{t("代理节点")}</span>
                    {renderSortIcon("name")}
                  </button>
                </div>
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
              {desktopColumns.map((col) => {
                const alignRight =
                  col.kind === "bw_avg" ||
                  col.kind === "bw_max" ||
                  (col.kind === "metric" && isNumericMetricItem(col.itemId));
                return (
                  <th
                    key={col.key}
                    className={`whitespace-nowrap px-3 py-2.5 ${
                      col.kind === "bw_series" ? "min-w-[132px]" : ""
                    } ${alignRight ? "text-right" : ""}`}
                  >
                    {col.sortKey ? (
                      <button
                        type="button"
                        onClick={() => handleHeaderSort(col.sortKey!)}
                        className={`group/th inline-flex items-center gap-1 transition-colors hover:text-[var(--ink)] ${
                          alignRight ? "justify-end text-right" : "text-left"
                        } ${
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
                );
              })}
              <th
                className="w-10 whitespace-nowrap px-2 py-2.5 text-right"
                aria-label={t("操作")}
              />
            </tr>
          </thead>
          <tbody className="divide-y divide-[var(--line)]/70">
            {items.map((row, rowIdx) => {
              const checked = Boolean(
                canMultiSelect && selectedNodeIds?.has(row.nodeId)
              );
              const isKbActive =
                activeRowIndex !== null &&
                effectiveRows[activeRowIndex]?.nodeId === row.nodeId;
              return (
                <tr
                  key={row.nodeId}
                  data-report-row={row.nodeId}
                  onClick={() => {
                    const idx = effectiveRows.findIndex(
                      (r) => r.nodeId === row.nodeId
                    );
                    if (idx >= 0) setActiveRowIndex(idx);
                    openDetails(row.nodeId);
                  }}
                  className={`group cursor-pointer transition-colors ${
                    isKbActive
                      ? "bg-[var(--brand-soft)]/35 ring-1 ring-inset ring-[var(--brand-line)]"
                      : checked
                        ? "bg-[var(--brand-soft)]/25 hover:bg-[var(--brand-soft)]/40"
                        : "hover:bg-[var(--surface-2)]/55"
                  }`}
                >
                  <td
                    className={`sticky-col-shadow sticky left-0 z-10 max-w-[280px] border-r border-[var(--line)]/60 px-3 ${cellPy} font-medium text-[var(--ink)] transition-colors sm:px-4 ${
                      isKbActive
                        ? "bg-[var(--surface)]"
                        : "bg-[var(--surface)] group-hover:bg-[var(--surface-2)]"
                    }`}
                  >
                    <div className="flex items-center gap-2">
                      {canMultiSelect && onToggleSelectNode && (
                        <button
                          type="button"
                          aria-label={t("选择节点「{0}」", row.name)}
                          aria-pressed={checked}
                          onClick={(e) => {
                            e.stopPropagation();
                            onToggleSelectNode(row.nodeId);
                          }}
                          className="flex h-5 w-5 shrink-0 items-center justify-center rounded text-[var(--muted)] transition-colors hover:text-[var(--brand)]"
                        >
                          {checked ? (
                            <CheckSquare className="h-3.5 w-3.5 text-[var(--brand)]" />
                          ) : (
                            <Square className="h-3.5 w-3.5" />
                          )}
                        </button>
                      )}
                      <button
                        type="button"
                        data-report-node={row.nodeId}
                        onClick={(event) => {
                          event.stopPropagation();
                          openDetails(row.nodeId);
                        }}
                        className={`flex min-w-0 flex-1 items-center justify-between gap-2 rounded text-left ${
                          isCompact ? "min-h-6" : "min-h-7"
                        }`}
                      >
                        <span className="inline-flex min-w-0 items-center gap-2">
                          <span
                            className={`h-1.5 w-1.5 shrink-0 rounded-full ${rowStatusDotClass(row)}`}
                          />
                          <span className="truncate">
                            <FlagText
                              text={row.name}
                              size={isCompact ? "xs" : "sm"}
                            />
                          </span>
                        </span>
                        <ChevronRight
                          aria-hidden="true"
                          className="h-3.5 w-3.5 shrink-0 text-[var(--muted)] opacity-0 transition-all group-hover:translate-x-0.5 group-hover:opacity-75"
                        />
                      </button>
                    </div>
                  </td>
                  {showProtocolCol && (
                    <td
                      className={`whitespace-nowrap px-3 ${cellPy} font-mono text-[11px] uppercase text-[var(--muted)]`}
                    >
                      {row.protocol || "—"}
                    </td>
                  )}
                  {desktopColumns.map((col) => {
                    const meas = row.measurements.get(col.itemId);
                    const alignRight =
                      col.kind === "bw_avg" ||
                      col.kind === "bw_max" ||
                      (col.kind === "metric" && isNumericMetricItem(col.itemId));
                    if (!meas && (row.queued || row.inProgress)) {
                      return (
                        <td
                          key={col.key}
                          className={`whitespace-nowrap px-3 ${cellPy} text-[var(--muted)]/80 ${
                            alignRight ? "text-right" : ""
                          }`}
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
                          className={`whitespace-nowrap px-3 ${cellBwPy} text-right tabular-nums`}
                        >
                          {avgMbps !== null ? (
                            <SpeedHeatBadge
                              mbps={avgMbps}
                              speedUnit={speedUnit}
                              isPeak={isPeak}
                              compact={isCompact}
                              ratio={maxRef > 0 ? avgMbps / maxRef : undefined}
                              colorScales={effectiveColorScales}
                            />
                          ) : (
                            <MetricCellView
                              measurement={meas}
                              peaks={columnPeaks}
                              speedUnit={speedUnit}
                              compact={isCompact}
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
                          className={`whitespace-nowrap px-3 ${cellBwPy} text-right tabular-nums`}
                        >
                          {peakMbps !== null ? (
                            <SpeedHeatBadge
                              mbps={peakMbps}
                              speedUnit={speedUnit}
                              isPeak={isTopPeak}
                              compact={isCompact}
                              ratio={colTop > 0 ? peakMbps / colTop : undefined}
                              colorScales={effectiveColorScales}
                            />
                          ) : (
                            <MetricCellView
                              measurement={meas}
                              peaks={columnPeaks}
                              speedUnit={speedUnit}
                              compact={isCompact}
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
                          className={`whitespace-nowrap px-3 ${isCompact ? "py-1" : "py-1.5"} tabular-nums`}
                        >
                          <SpeedSparkbar
                            measurement={meas}
                            speedUnit={speedUnit}
                            compact={isCompact}
                            tooltipPlacement={
                              rowIdx === 0 && items.length > 1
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
                        className={`whitespace-nowrap px-3 ${cellPy} tabular-nums ${
                          alignRight ? "text-right" : ""
                        }`}
                      >
                        <MetricCellView
                          measurement={meas}
                          peaks={columnPeaks}
                          speedUnit={speedUnit}
                          compact={isCompact}
                          colorScales={effectiveColorScales}
                        />
                      </td>
                    );
                  })}
                  <td
                    className={`whitespace-nowrap px-2 ${cellPy} text-right`}
                    onClick={(e) => e.stopPropagation()}
                  >
                    <DropdownMenu
                      ariaLabel={t("节点快捷操作")}
                      align="right"
                      minWidth={168}
                      items={buildRowQuickMenu(row)}
                      triggerClassName="btn-ghost inline-flex h-7 w-7 items-center justify-center rounded-md text-[var(--muted)] opacity-0 transition-opacity group-hover:opacity-100 focus-visible:opacity-100 hover:text-[var(--ink)]"
                      trigger={<MoreHorizontal className="h-3.5 w-3.5" />}
                    />
                  </td>
                </tr>
              );
            })}
          </tbody>
          {showFooter && desktopFooterStats.length > 0 && effectiveRows.length >= 2 && (
            <tfoot>
              <tr className="border-t border-[var(--line)] bg-[var(--surface-2)]/40 text-xs font-semibold tabular-nums text-[var(--ink-2)]">
                <td className="sticky-col-shadow sticky left-0 z-10 border-r border-[var(--line)]/60 bg-[var(--surface-2)] px-4 py-2">
                  <span className="inline-flex items-center gap-1.5">
                    <span className="font-mono text-[11px] text-[var(--muted)]">
                      Σ
                    </span>
                    <span>{t("汇总")}</span>
                    <span className="font-mono text-[11px] font-medium text-[var(--muted)]">
                      ({effectiveRows.length})
                    </span>
                  </span>
                </td>
                {showProtocolCol && <td className="px-3 py-2" />}
                {desktopFooterStats.map((stat, idx) => {
                  const col = desktopColumns[idx];
                  const alignRight =
                    col &&
                    (col.kind === "bw_avg" ||
                      col.kind === "bw_max" ||
                      (col.kind === "metric" && isNumericMetricItem(col.itemId)));
                  return (
                    <td
                      key={col?.key || idx}
                      title={stat.title || undefined}
                      className={`whitespace-nowrap px-3 py-2 ${
                        alignRight ? "text-right" : ""
                      }`}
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
                  );
                })}
                <td className="px-2 py-2" />
              </tr>
            </tfoot>
          )}
        </table>
      </HorizontalScrollTable>
    );
  };

  const showCategorySection =
    availableCategories.length > 1 && selectedItems.length > 4;

  return (
    <Card noPadding>
      {/* Calm 4-Control Toolbar: Search, Status (+Hide dead), Sort, Display popover */}
      <div
        ref={tableContainerRef}
        id="node-results"
        tabIndex={-1}
        className="flex flex-col gap-2 border-b border-[var(--line)] px-3.5 py-2.5 focus:outline-none sm:flex-row sm:flex-wrap sm:items-center sm:justify-between sm:gap-2.5 sm:px-4"
      >
        {/* Control 1: Search (with `/` shortcut) + active facet / live-sort-lock pill */}
        <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2">
          <SearchInput
            ref={searchInputRef}
            size="sm"
            shortcut="/"
            value={search}
            onChange={onSearchChange}
            placeholder={t("搜索代理节点名或协议…")}
            aria-label={t("搜索代理节点名或协议…")}
            containerClassName="w-full min-w-0 sm:min-w-[190px] sm:flex-1 sm:max-w-xs"
          />

          {activeFacetLabel && onClearFacet && (
            <button
              type="button"
              onClick={onClearFacet}
              className="inline-flex items-center gap-1 rounded-md border border-[var(--brand-line)] bg-[var(--brand-soft)] px-2 py-1 text-xs font-semibold text-[var(--brand-ink)] transition-colors hover:bg-[var(--brand-soft)]/80"
            >
              <span className="max-w-[160px] truncate">{activeFacetLabel}</span>
              <X className="h-3 w-3 shrink-0" />
            </button>
          )}

          {liveSortLocked && (
            <button
              type="button"
              onClick={() => setLiveSortUnlocked(true)}
              title={t("点击立即按所选排序重排")}
              className="inline-flex items-center gap-1 rounded-md bg-[var(--surface-2)] px-2 py-1 text-[11px] font-medium text-[var(--muted)] transition-colors hover:text-[var(--ink)]"
            >
              <Lock className="h-3 w-3 shrink-0" />
              <span>{t("测试中已锁定排序")}</span>
            </button>
          )}
        </div>

        {/* Controls 2, 3, 4: Status (+ Hide dead), Sort, Display popover */}
        <div className="flex flex-wrap items-center justify-between gap-1.5 sm:justify-end sm:gap-2">
          {/* Control 2: Status quick filter + Hide dead quick toggle */}
          <div className="flex items-center gap-1.5">
            <SegmentedControl<ReportRowFilter>
              className="max-w-full overflow-x-auto"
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
                  label: t("正常"),
                  badge: counts ? counts.healthy : undefined,
                },
                {
                  value: "issues",
                  label: t("异常"),
                  badge: counts ? counts.issues : undefined,
                },
              ]}
            />
            {counts && counts.issues > 0 && (
              <button
                type="button"
                aria-pressed={rowFilter === "healthy"}
                onClick={() =>
                  onRowFilterChange(rowFilter === "healthy" ? "all" : "healthy")
                }
                title={t("隐藏失效节点")}
                className={`hidden items-center gap-1 rounded-lg border px-2 py-1.5 text-xs font-medium transition-colors lg:inline-flex ${
                  rowFilter === "healthy"
                    ? "border-[var(--brand-line)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                    : "border-[var(--line)] bg-[var(--surface)] text-[var(--muted)] hover:text-[var(--ink)]"
                }`}
              >
                <EyeOff className="h-3.5 w-3.5" />
                <span>{t("隐藏失效")}</span>
              </button>
            )}
          </div>

          {/* Control 3: Sort */}
          <Select
            ariaLabel={t("排序方式")}
            value={sortCol}
            onChange={(next) => {
              if (isActive) setLiveSortUnlocked(true);
              onSortColChange(next);
              onSortDirChange?.(defaultSortDirForColumn(next));
            }}
            align="right"
            minMenuWidth={152}
            className="w-auto min-w-[112px] py-1.5 text-xs"
            options={sortOptions}
          />

          {/* Control 4: Consolidated Display Popover */}
          {!isCompare && (
            <button
              ref={displayTriggerRef}
              type="button"
              aria-haspopup="dialog"
              aria-expanded={displayOpen}
              onClick={() => setDisplayOpen((v) => !v)}
              className={`btn-secondary inline-flex items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-xs font-medium ${
                displayOpen ? "border-[var(--brand-line)] bg-[var(--brand-soft)] text-[var(--brand-ink)]" : ""
              }`}
            >
              <SlidersHorizontal className="h-3.5 w-3.5" />
              <span>{t("显示")}</span>
              {displayCustomizedCount > 0 && (
                <span className="rounded bg-[var(--brand-soft)] px-1 text-[10px] font-semibold text-[var(--brand-ink)] tabular-nums">
                  {displayCustomizedCount}
                </span>
              )}
            </button>
          )}
        </div>
      </div>

      {/* Portaled Display Popover (Density, View, GroupBy, Speed Unit, Columns) */}
      {displayOpen &&
        displayPos &&
        typeof document !== "undefined" &&
        createPortal(
          <div
            ref={displayPanelRef}
            role="dialog"
            aria-label={t("显示设置")}
            style={{
              position: "fixed",
              left: `${displayPos.left}px`,
              top: displayPos.top !== undefined ? `${displayPos.top}px` : undefined,
              bottom:
                displayPos.bottom !== undefined
                  ? `${displayPos.bottom}px`
                  : undefined,
              width: `${displayPos.width}px`,
              maxHeight: `${displayPos.maxHeight}px`,
            }}
            className="select-menu z-[95] flex flex-col overflow-y-auto p-3 text-xs"
          >
            <div className="space-y-3">
              {/* Density & View Style */}
              <div className="space-y-1.5">
                <div className="text-[11px] font-medium text-[var(--muted)]">
                  {t("行距密度")}
                </div>
                <SegmentedControl<TableDensity>
                  size="sm"
                  fullWidth
                  ariaLabel={t("行距密度")}
                  value={density}
                  onChange={setDensity}
                  options={[
                    { value: "comfortable", label: t("舒适行距") },
                    { value: "compact", label: t("紧凑行距") },
                  ]}
                />
              </div>

              <div className="hidden space-y-1.5 md:block">
                <div className="text-[11px] font-medium text-[var(--muted)]">
                  {t("视图样式")}
                </div>
                <SegmentedControl<TableViewStyle>
                  size="sm"
                  fullWidth
                  ariaLabel={t("视图样式")}
                  value={viewStyle}
                  onChange={setViewStyle}
                  options={[
                    {
                      value: "table",
                      label: t("表格"),
                      icon: <List className="h-3.5 w-3.5" />,
                    },
                    {
                      value: "cards",
                      label: t("卡片"),
                      icon: <LayoutGrid className="h-3.5 w-3.5" />,
                    },
                  ]}
                />
              </div>

              {/* Group By */}
              <div className="space-y-1.5">
                <div className="text-[11px] font-medium text-[var(--muted)]">
                  {t("节点分组方式")}
                </div>
                <SegmentedControl<TableGroupBy>
                  size="sm"
                  fullWidth
                  ariaLabel={t("节点分组方式")}
                  value={groupBy}
                  onChange={setGroupBy}
                  options={[
                    { value: "none", label: t("不分组") },
                    { value: "region", label: t("按地区") },
                    { value: "health", label: t("按状态") },
                  ]}
                />
              </div>

              {/* Speed Unit */}
              {onSpeedUnitChange && hasBandwidthItems && (
                <div className="space-y-1.5">
                  <div className="text-[11px] font-medium text-[var(--muted)]">
                    {t("速度单位")}
                  </div>
                  <SegmentedControl<SpeedUnit>
                    size="sm"
                    fullWidth
                    ariaLabel={t("速度单位")}
                    value={speedUnit}
                    onChange={handleSpeedUnitSelect}
                    options={[
                      { value: "MB/s", label: "MB/s" },
                      { value: "Mbps", label: "Mbps" },
                    ]}
                  />
                </div>
              )}

              {/* Column Category Quick Filter */}
              {showCategorySection && (
                <div className="space-y-1.5 border-t border-[var(--line)] pt-2.5">
                  <div className="text-[11px] font-medium text-[var(--muted)]">
                    {t("列分类")}
                  </div>
                  <div className="flex flex-wrap gap-1">
                    {(["all", ...availableCategories] as ColumnCategory[]).map(
                      (cat) => (
                        <button
                          key={cat}
                          type="button"
                          onClick={() => setCategoryFilter(cat)}
                          className={`rounded-md px-2 py-0.5 text-[11px] font-medium transition-colors ${
                            categoryFilter === cat
                              ? "bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                              : "bg-[var(--surface-2)] text-[var(--muted)] hover:text-[var(--ink)]"
                          }`}
                        >
                          {t(CATEGORY_FILTER_LABELS[cat])}
                        </button>
                      )
                    )}
                  </div>
                </div>
              )}

              {/* Column Visibility Toggles */}
              {selectedItems.length > 0 && (
                <div className="space-y-1.5 border-t border-[var(--line)] pt-2.5">
                  <div className="flex items-center justify-between">
                    <span className="text-[11px] font-medium text-[var(--muted)]">
                      {t("显示列")}
                    </span>
                    {(hiddenCols.length > 0 || categoryFilter !== "all") && (
                      <button
                        type="button"
                        onClick={() => {
                          setHiddenCols([]);
                          setCategoryFilter("all");
                        }}
                        className="text-[11px] font-medium text-[var(--brand-ink)] hover:underline"
                      >
                        {t("恢复显示全部列")}
                      </button>
                    )}
                  </div>
                  <div className="max-h-44 space-y-0.5 overflow-y-auto pr-0.5">
                    {[
                      {
                        id: "__protocol__",
                        label: t("协议"),
                        visible: showProtocolCol,
                      },
                      ...(hasBandwidthItems
                        ? [
                            {
                              id: "speed_max",
                              label: t("最大速度列"),
                              visible: showSpeedMax,
                            },
                            {
                              id: "speed_series",
                              label: t("每秒时序图列"),
                              visible: showSpeedSeries,
                            },
                          ]
                        : []),
                      ...selectedItems.map((id) => ({
                        id,
                        label: itemLabels.get(id) || id,
                        visible: !hiddenCols.includes(id),
                      })),
                    ].map((colItem) => (
                      <button
                        key={colItem.id}
                        type="button"
                        onClick={() =>
                          setHiddenCols((prev) =>
                            prev.includes(colItem.id)
                              ? prev.filter((x) => x !== colItem.id)
                              : [...prev, colItem.id]
                          )
                        }
                        className="flex w-full items-center justify-between gap-2 rounded-md px-2 py-1 text-left text-xs text-[var(--ink-2)] transition-colors hover:bg-[var(--surface-2)] hover:text-[var(--ink)]"
                      >
                        <span className="truncate">{colItem.label}</span>
                        <span
                          className={`flex h-4 w-4 shrink-0 items-center justify-center rounded border ${
                            colItem.visible
                              ? "border-[var(--brand)] bg-[var(--brand)] text-[var(--brand-on)]"
                              : "border-[var(--line-strong)] bg-transparent"
                          }`}
                        >
                          {colItem.visible && <Check className="h-3 w-3" />}
                        </span>
                      </button>
                    ))}
                  </div>
                </div>
              )}
            </div>
          </div>,
          document.body
        )}

      {/* Compare Dimension Bar */}
      {isCompare && onCompareMetricChange && (
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--line)] bg-[var(--surface-2)]/25 px-4 py-2">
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
          {onSpeedUnitChange && hasBandwidthItems && (
            <SegmentedControl<SpeedUnit>
              size="sm"
              ariaLabel={t("速度单位")}
              value={speedUnit}
              onChange={handleSpeedUnitSelect}
              options={[
                { value: "MB/s", label: "MB/s" },
                { value: "Mbps", label: "Mbps" },
              ]}
            />
          )}
        </div>
      )}

      {/* Mode 1: Single-backend table / compact card grid / grouped view */}
      {!isCompare && (
        <>
          {effectiveRows.length === 0 ? (
            <div className="flex flex-col items-center justify-center gap-2.5 px-4 py-10 text-center text-xs text-[var(--muted)]">
              <span>{t("没有符合当前筛选条件的节点")}</span>
              {hasActiveFilterOrSearch && (
                <button
                  type="button"
                  onClick={() => {
                    onSearchChange("");
                    onRowFilterChange("all");
                    onClearFacet?.();
                  }}
                  className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium"
                >
                  <RotateCcw className="h-3.5 w-3.5" />
                  {t("重置筛选")}
                </button>
              )}
            </div>
          ) : groupedRows ? (
            <div className="divide-y divide-[var(--line)]">
              {groupedRows.map((grp) => {
                const collapsed = Boolean(collapsedGroups[grp.key]);
                const grpIds = grp.rows.map((r) => r.nodeId);
                const allGrpSelected =
                  canMultiSelect &&
                  grpIds.length > 0 &&
                  grpIds.every((id) => selectedNodeIds?.has(id));
                return (
                  <div key={grp.key}>
                    <div className="flex items-center justify-between gap-2 bg-[var(--surface-2)]/45 px-3.5 py-2 sm:px-4">
                      <div className="flex min-w-0 items-center gap-2">
                        {canMultiSelect && onToggleSelectAll && (
                          <button
                            type="button"
                            aria-label={t("选择分组「{0}」全部节点", grp.label)}
                            aria-pressed={allGrpSelected}
                            onClick={() =>
                              onToggleSelectAll(grpIds, !allGrpSelected)
                            }
                            className="flex h-6 w-6 shrink-0 items-center justify-center rounded text-[var(--muted)] transition-colors hover:text-[var(--brand)]"
                          >
                            {allGrpSelected ? (
                              <CheckSquare className="h-3.5 w-3.5 text-[var(--brand)]" />
                            ) : (
                              <Square className="h-3.5 w-3.5" />
                            )}
                          </button>
                        )}
                        <button
                          type="button"
                          aria-expanded={!collapsed}
                          onClick={() =>
                            setCollapsedGroups((prev) => ({
                              ...prev,
                              [grp.key]: !prev[grp.key],
                            }))
                          }
                          className="inline-flex min-w-0 items-center gap-2 text-left text-xs font-semibold text-[var(--ink)]"
                        >
                          {collapsed ? (
                            <ChevronRight className="h-3.5 w-3.5 shrink-0 text-[var(--muted)]" />
                          ) : (
                            <ChevronDown className="h-3.5 w-3.5 shrink-0 text-[var(--muted)]" />
                          )}
                          {grp.flagCode ? (
                            <FlagSprite code={grp.flagCode} size="sm" />
                          ) : grp.dotTone ? (
                            <span
                              className={`h-2 w-2 shrink-0 rounded-full ${
                                grp.dotTone === "ok"
                                  ? "bg-[var(--ok)]"
                                  : grp.dotTone === "bad"
                                    ? "bg-[var(--bad)]"
                                    : "bg-[var(--info)]"
                              }`}
                            />
                          ) : (
                            <Globe className="h-3.5 w-3.5 shrink-0 text-[var(--muted)]" />
                          )}
                          <span className="truncate">{grp.label}</span>
                        </button>
                      </div>
                      <div className="flex shrink-0 items-center gap-1.5 text-[11px] tabular-nums">
                        {groupBy === "region" && (
                          <span className="text-[var(--muted)]">
                            {t("正常")} {grp.healthyCount}/{grp.rows.length}
                          </span>
                        )}
                        <Badge tone="neutral">
                          {grp.rows.length} {t("节点")}
                        </Badge>
                      </div>
                    </div>

                    {!collapsed && (
                      <>
                        <div className="divide-y divide-[var(--line)] md:hidden">
                          {grp.rows.map(renderMobileCard)}
                        </div>
                        {viewStyle === "cards"
                          ? renderDesktopCardGrid(grp.rows)
                          : renderDesktopTable(grp.rows, false)}
                      </>
                    )}
                  </div>
                );
              })}
            </div>
          ) : (
            <PagedList
              key={listKey}
              items={effectiveRows}
              pageSize={100}
              revealIndex={revealIndex}
            >
              {(page) => (
                <>
                  <div className="divide-y divide-[var(--line)] md:hidden">
                    {page.map(renderMobileCard)}
                  </div>
                  {viewStyle === "cards"
                    ? renderDesktopCardGrid(page)
                    : renderDesktopTable(page, true)}
                </>
              )}
            </PagedList>
          )}

          {/* Unified FloatingActionBar when nodes are selected */}
          <FloatingActionBar open={Boolean(canMultiSelect && selectedIdsList.length > 0)}>
            <div className="flex items-center gap-2 text-xs">
              <Badge tone="brand" className="tabular-nums">
                {t("已选 {0} 个节点", selectedIdsList.length)}
              </Badge>
              {onClearSelection && (
                <button
                  type="button"
                  onClick={onClearSelection}
                  className="btn-ghost inline-flex items-center gap-1 rounded-md px-2 py-1 text-[11px] font-medium text-[var(--muted)] hover:text-[var(--ink)]"
                >
                  <X className="h-3 w-3" />
                  {t("清空")}
                </button>
              )}
            </div>

            <div className="flex flex-wrap items-center gap-1.5">
              {onCopySelectedLinks ? (
                <button
                  type="button"
                  onClick={() => void onCopySelectedLinks(selectedIdsList)}
                  className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-xs font-medium"
                >
                  <Link2 className="h-3.5 w-3.5 text-[var(--brand-ink)]" />
                  <span>{t("复制链接")}</span>
                </button>
              ) : (
                <button
                  type="button"
                  onClick={() => void handleCopySelectedNames()}
                  className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-xs font-medium"
                >
                  <Copy className="h-3.5 w-3.5" />
                  <span>{t("复制节点名")}</span>
                </button>
              )}
              {onRetestSelected && (
                <button
                  type="button"
                  disabled={retestingBatch}
                  onClick={() => onRetestSelected(selectedIdsList)}
                  className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-xs font-medium"
                >
                  {retestingBatch ? (
                    <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  ) : (
                    <RotateCcw className="h-3.5 w-3.5 text-[var(--brand-ink)]" />
                  )}
                  <span>{t("复测所选节点")}</span>
                </button>
              )}
              {onExportSelected && (
                <button
                  type="button"
                  onClick={() => onExportSelected(selectedIdsList)}
                  className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-semibold"
                >
                  <PackageOpen className="h-3.5 w-3.5" />
                  <span>{t("导出所选节点")}</span>
                </button>
              )}
            </div>
          </FloatingActionBar>
        </>
      )}

      {/* Mode 2: Multi-backend comparison (Desktop table + Mobile cards) */}
      {isCompare && (
        <PagedList
          key={listKey}
          items={compareRows}
          pageSize={100}
          revealIndex={revealIndex}
        >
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
                      onClearFacet?.();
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
                                  <span className="inline-flex shrink-0 items-center gap-0.5 rounded-md bg-[var(--ok-soft)] px-1.5 py-px text-[10px] font-semibold text-[var(--ok)]">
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

                <HorizontalScrollTable>
                  <table className="w-full border-collapse text-left text-[13px]">
                    <thead>
                      <tr className="border-b border-[var(--line)] bg-[var(--surface-2)]/55 text-xs font-semibold tracking-wide text-[var(--muted)]">
                        <th className="sticky-col-shadow sticky left-0 z-10 min-w-[160px] max-w-[240px] border-r border-[var(--line)] bg-[var(--surface)] px-4 py-2.5">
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
                                  <span className="sr-only">
                                    {row.name} ·{" "}
                                    {result.backend_names?.[bid] || bid}
                                  </span>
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
                </HorizontalScrollTable>
              </>
            )
          }
        </PagedList>
      )}
    </Card>
  );
}
