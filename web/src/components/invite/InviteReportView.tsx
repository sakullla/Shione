import { resolveDiagnosticMode } from "@/lib/diagnostics";
import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  Activity,
  Columns3,
  Copy,
  FileSpreadsheet,
  GitBranch,
  Image as ImageIcon,
  Loader2,
  MoreHorizontal,
  RefreshCw,
  Sparkles,
  Table as TableIcon,
} from "lucide-react";
import { t } from "@/i18n";
import { useApp } from "@/context/AppContext";
import { useToast } from "@/context/ToastContext";
import {
  buildCSV,
  buildTextSummary,
  copyText,
  downloadTextFile,
  formatDateTime,
  isTerminalState,
  statusLabel,
  statusTone,
} from "@/lib/format";
import {
  buildMultiBackendComparison,
  filterAndSortCompareRows,
  type CompareMetric,
} from "@/lib/multiBackendCompare";
import {
  buildTopologyFlow,
  computeReportKpis,
  defaultSortDirForColumn,
  filterAndSortReportRows,
  normalizeReportRows,
  resolveActiveBackendRunning,
  type ReportRowFilter,
  type ReportSortDir,
} from "@/lib/reportMetrics";
import {
  buildPngReportUrl,
  computeFallbackTotalPages,
} from "@/lib/pngReport";
import {
  normalizeReportColorPreset,
  normalizeReportLatencyColor,
  normalizeReportSpeedColor,
  normalizeReportStyle,
  normalizeScaleTiers,
  resolveWebColorConfig,
} from "@/lib/colorScales";
import {
  DEFAULT_SPEED_UNIT,
  normalizeSpeedUnit,
  type SpeedUnit,
} from "@/lib/speedUnit";
import { getTelegramBridge, haptic } from "@/lib/telegram";
import type { TaskStreamMode } from "@/lib/taskStream";
import { computeColumnPeaks } from "@/components/NodeMetricBadges";
import { PngLightbox } from "@/components/PngLightbox";
import {
  DiagnosticWorkspace,
  LiveProgressBanner,
  NodeDiagnosticDrawer,
  NodeResultsTable,
  PngStudioPanel,
  ReportInsightsPanel,
  ReportKpiStrip,
  TopologyFlowView,
  UnlockMatrixView,
  extractUnlockServiceItems,
  matchesInsightFacet,
  usePngPreview,
  type InsightFacetFilter,
} from "@/components/report";
import {
  AlertBanner,
  Badge,
  Card,
  DropdownMenu,
  EmptyState,
  SegmentedControl,
  Skeleton,
} from "@/components/ui";
import {
  describeInviteError,
  type InviteErrorInfo,
} from "@/components/invite/InviteStates";
import type {
  InviteContext,
  ReportColorPreset,
  ReportLatencyColor,
  ReportScaleTiers,
  ReportSpeedColor,
  ReportStyle,
  SingleNodeView,
  TaskResult,
  TaskStatus,
} from "@/types/api";

type InviteReportTab =
  | "diagnostic"
  | "png"
  | "table"
  | "unlocks"
  | "compare"
  | "topology";

export interface InviteReportViewProps {
  cleanId: string;
  invite: InviteContext;
  mini: boolean;
  taskStatus: TaskStatus | null;
  taskLoading: boolean;
  taskError: InviteErrorInfo | null;
  result: TaskResult | null;
  resultLoading: boolean;
  resultError: string;
  streamMode?: TaskStreamMode;
  onRetryTask: () => void;
  onRetryResult: () => void;
  onCloseToGroup: () => void;
}

export function InviteReportView({
  cleanId,
  invite,
  mini,
  taskStatus,
  taskLoading,
  taskError,
  result,
  resultLoading,
  resultError,
  streamMode,
  onRetryTask,
  onRetryResult,
  onCloseToGroup,
}: InviteReportViewProps) {
  const { theme, lang } = useApp();
  const { toast } = useToast();

  const isTaskTerminal = Boolean(
    taskStatus && isTerminalState(taskStatus.state)
  );
  const isTaskActive = Boolean(taskStatus && !isTaskTerminal && !taskError);

  // View state — default to interactive node results table so first paint never blocks on PNG gen
  const [viewTab, setViewTab] = useState<InviteReportTab>("table");
  const userPickedViewRef = useRef(false);
  const autoDiagViewRef = useRef("");
  const [diagNodeId, setDiagNodeId] = useState<string>("");
  const [compareMetric, setCompareMetric] = useState<CompareMetric>("overview");
  const [search, setSearch] = useState("");
  const [rowFilter, setRowFilter] = useState<ReportRowFilter>("all");
  const [sortCol, setSortCol] = useState<string>("original");
  const [sortDir, setSortDir] = useState<ReportSortDir>("asc");
  const [activeBackendTab, setActiveBackendTab] = useState<string>("");
  const [drawerNodeId, setDrawerNodeId] = useState<string | null>(null);
  const [activeFacet, setActiveFacet] = useState<InsightFacetFilter | null>(
    null
  );

  const handleViewTabChange = useCallback((next: InviteReportTab) => {
    userPickedViewRef.current = true;
    setViewTab(next);
  }, []);

  // Global report display speed unit (synced across table, KPI, SpeedChart, CSV & PNG Studio)
  const [speedUnit, setSpeedUnit] = useState<SpeedUnit>(() => {
    if (invite.report_prefs?.speed_unit) {
      return normalizeSpeedUnit(invite.report_prefs.speed_unit);
    }
    try {
      const stored =
        typeof window !== "undefined" && window.localStorage
          ? window.localStorage.getItem("shione-speed-unit")
          : null;
      if (stored === "MB/s" || stored === "Mbps") return stored;
    } catch {
      // ignore storage errors
    }
    return DEFAULT_SPEED_UNIT;
  });

  // PNG Studio state
  const [pngTheme, setPngTheme] = useState<string>(
    () => invite.report_prefs?.theme || theme
  );
  const [pngStyle, setPngStyle] = useState<ReportStyle>(() =>
    normalizeReportStyle(invite.report_prefs?.style)
  );
  const [pngSingleNodeView, setPngSingleNodeView] = useState<SingleNodeView>(
    () =>
      invite.report_prefs?.single_node_view === "card" ||
      invite.report_prefs?.single_node_view === "table"
        ? invite.report_prefs.single_node_view
        : "card"
  );
  const [pngColorPreset, setPngColorPreset] = useState<ReportColorPreset>(() =>
    normalizeReportColorPreset(invite.report_prefs?.color_preset)
  );
  const [pngLatencyColor, setPngLatencyColor] = useState<ReportLatencyColor>(
    () => normalizeReportLatencyColor(invite.report_prefs?.latency_color)
  );
  const [pngSpeedColor, setPngSpeedColor] = useState<ReportSpeedColor>(() =>
    normalizeReportSpeedColor(invite.report_prefs?.speed_color)
  );
  const [pngScaleTiers, setPngScaleTiers] = useState<ReportScaleTiers>(() =>
    normalizeScaleTiers(invite.report_prefs?.scale_tiers)
  );
  const [pngWatermarkEnabled, setPngWatermarkEnabled] = useState<boolean>(() =>
    typeof invite.report_prefs?.watermark_enabled === "boolean"
      ? invite.report_prefs.watermark_enabled
      : false
  );
  const [pngWatermarkText, setPngWatermarkText] = useState<string>(
    () => invite.report_prefs?.watermark_text || ""
  );
  const [pngWatermarkOpacity, setPngWatermarkOpacity] = useState<number>(() =>
    typeof invite.report_prefs?.watermark_opacity === "number" &&
    invite.report_prefs.watermark_opacity > 0
      ? invite.report_prefs.watermark_opacity
      : 10
  );
  // Only forward appearance overrides to the server once the user explicitly
  // modifies them so default Mini App PNGs honor group/user/instance preferences
  // and admin-configured watermarks.
  const [pngOverrides, setPngOverrides] = useState({
    theme: false,
    style: false,
    speedUnit: false,
    singleNodeView: false,
    colorPreset: false,
    latencyColor: false,
    speedColor: false,
    scaleTiers: false,
    watermark: false,
  });
  const [pngScale, setPngScale] = useState<number>(2);
  const [pngSortBy, setPngSortBy] = useState<string>("");
  const [pngMaskIP, setPngMaskIP] = useState<boolean>(false);
  const [pngTitle, setPngTitle] = useState<string>("");
  const [pngBrand, setPngBrand] = useState<string>("");
  const [pngFooter, setPngFooter] = useState<string>("");
  const [debouncedPngInputs, setDebouncedPngInputs] = useState({
    title: "",
    brand: "",
    footer: "",
    watermarkText: "",
    watermarkOpacity: 10,
  });
  const [pngHideCols, setPngHideCols] = useState<string[]>([]);
  const [pngPageSize, setPngPageSize] = useState<number>(0);
  const [pngPage, setPngPage] = useState<number>(1);
  const [pngViewMode, setPngViewMode] = useState<"matrix" | "topology">("matrix");
  const [pngRetryTick, setPngRetryTick] = useState<number>(0);
  const [copyingPng, setCopyingPng] = useState<boolean>(false);
  const [lightboxOpen, setLightboxOpen] = useState<boolean>(false);

  // Reset per-invite presentation state on invite change (declared BEFORE
  // hydration so hydrated invite.report_prefs values are never overwritten).
  useEffect(() => {
    userPickedViewRef.current = false;
    autoDiagViewRef.current = "";
    setDiagNodeId("");
    setViewTab("table");
    setSearch("");
    setRowFilter("all");
    setSortCol("original");
    setActiveBackendTab("");
    setDrawerNodeId(null);
    setActiveFacet(null);
    setPngPageSize(0);
    setPngPage(1);
    setPngViewMode("matrix");
    setPngRetryTick(0);
    setPngOverrides({
      theme: false,
      style: false,
      speedUnit: false,
      singleNodeView: false,
      colorPreset: false,
      latencyColor: false,
      speedColor: false,
      scaleTiers: false,
      watermark: false,
    });
    setLightboxOpen(false);
  }, [cleanId]);

  // Hydrate effective appearance preferences from InviteContext.report_prefs,
  // always normalizing absent fields back to clean defaults so switching invites
  // never retains stale color presets or granularities.
  useEffect(() => {
    const rp = invite.report_prefs;
    setPngTheme(rp?.theme || theme);
    setPngStyle(normalizeReportStyle(rp?.style));
    setSpeedUnit((prev) =>
      rp?.speed_unit ? normalizeSpeedUnit(rp.speed_unit) : prev
    );
    setPngSingleNodeView(
      rp?.single_node_view === "card" || rp?.single_node_view === "table"
        ? rp.single_node_view
        : "card"
    );
    setPngColorPreset(normalizeReportColorPreset(rp?.color_preset));
    setPngLatencyColor(normalizeReportLatencyColor(rp?.latency_color));
    setPngSpeedColor(normalizeReportSpeedColor(rp?.speed_color));
    setPngScaleTiers(normalizeScaleTiers(rp?.scale_tiers));
    const effWatermarkEnabled =
      typeof rp?.watermark_enabled === "boolean" ? rp.watermark_enabled : false;
    setPngWatermarkEnabled(effWatermarkEnabled);
    setPngWatermarkText(rp?.watermark_text || "");
    setPngWatermarkOpacity(
      typeof rp?.watermark_opacity === "number" && rp.watermark_opacity > 0
        ? rp.watermark_opacity
        : 10
    );
  }, [cleanId, invite.report_prefs]);

  useEffect(() => {
    if (!pngOverrides.theme && !invite.report_prefs?.theme) {
      setPngTheme(theme);
    }
  }, [theme, pngOverrides.theme, invite.report_prefs?.theme]);

  // Sync Telegram Mini App native BackButton with open overlays (lightbox / diagnostic drawer)
  useEffect(() => {
    const bridge = getTelegramBridge();
    if (!bridge?.isVersionAtLeast?.("6.1") || !bridge.BackButton) return;
    if (!lightboxOpen && !drawerNodeId) {
      bridge.BackButton.hide();
      return;
    }
    bridge.BackButton.show();
    const handler = () => {
      haptic("light");
      if (lightboxOpen) {
        setLightboxOpen(false);
      } else {
        setDrawerNodeId(null);
      }
    };
    bridge.BackButton.onClick(handler);
    return () => {
      bridge.BackButton?.offClick?.(handler);
      bridge.BackButton?.hide?.();
    };
  }, [lightboxOpen, drawerNodeId]);

  const handleSpeedUnitChange = (next: SpeedUnit) => {
    setSpeedUnit(next);
    try {
      if (typeof window !== "undefined" && window.localStorage) {
        window.localStorage.setItem("shione-speed-unit", next);
      }
    } catch {
      // ignore storage errors
    }
    setPngOverrides((prev) =>
      prev.speedUnit ? prev : { ...prev, speedUnit: true }
    );
  };

  // Debounce free-text PNG inputs & watermark opacity slider by 350ms
  useEffect(() => {
    const timer = window.setTimeout(() => {
      setDebouncedPngInputs((prev) => {
        const next = {
          title: pngTitle.trim(),
          brand: pngBrand.trim(),
          footer: pngFooter.trim(),
          watermarkText: pngWatermarkText.trim(),
          watermarkOpacity: pngWatermarkOpacity,
        };
        if (
          prev.title === next.title &&
          prev.brand === next.brand &&
          prev.footer === next.footer &&
          prev.watermarkText === next.watermarkText &&
          prev.watermarkOpacity === next.watermarkOpacity
        ) {
          return prev;
        }
        return next;
      });
    }, 350);
    return () => window.clearTimeout(timer);
  }, [pngTitle, pngBrand, pngFooter, pngWatermarkText, pngWatermarkOpacity]);

  // Keep activeBackend valid when result arrives
  const activeBackend = useMemo(() => {
    if (!result?.backends?.length) return "";
    if (activeBackendTab && result.backends.includes(activeBackendTab)) {
      return activeBackendTab;
    }
    return result.backends[0];
  }, [result, activeBackendTab]);

  const itemMeta = useMemo(() => {
    const map = new Map<string, string>([["diagnostics.route", t("线路诊断")]]);
    for (const it of result?.selection?.offered || []) {
      map.set(it.id, it.label || it.id);
    }
    return map;
  }, [result]);

  const isActiveBackendRunning = useMemo(
    () => resolveActiveBackendRunning(result, activeBackend, isTaskActive),
    [result, activeBackend, isTaskActive]
  );

  const hasMultiBackend =
    (result?.backends?.length || taskStatus?.backends?.length || 0) >= 2;

  const backendNotices = useMemo(() => {
    if (!result?.backend_states) return [];
    const list: { backendName: string; text: string }[] = [];
    for (const bid of result.backends || []) {
      const outcome = result.backend_states[bid];
      if (!outcome) continue;
      const text =
        lang === "en"
          ? outcome.notice_en || outcome.notice || ""
          : outcome.notice || outcome.notice_en || "";
      if (text) {
        list.push({
          backendName: result.backend_names?.[bid] || bid,
          text,
        });
      }
    }
    return list;
  }, [result, lang]);

  // Unified shared normalization, KPIs, filtering/sorting, and topology flow
  const rows = useMemo(
    () => normalizeReportRows(result, activeBackend, isActiveBackendRunning),
    [result, activeBackend, isActiveBackendRunning]
  );

  const kpis = useMemo(
    () => computeReportKpis(rows, isTaskActive),
    [rows, isTaskActive]
  );

  const displayedRows = useMemo(() => {
    const base = filterAndSortReportRows(rows, {
      search,
      rowFilter,
      sortCol,
      sortDir,
    });
    if (!activeFacet) return base;
    return base.filter((row) => matchesInsightFacet(row, activeFacet, lang));
  }, [rows, search, rowFilter, sortCol, sortDir, activeFacet, lang]);

  const unlockServiceItems = useMemo(
    () => extractUnlockServiceItems(result),
    [result]
  );
  const hasUnlockMatrix = unlockServiceItems.length >= 2;

  const topologyFlow = useMemo(
    () =>
      buildTopologyFlow(rows, {
        lang,
        directEntryLabel: t("直连 / 未解析入口"),
        unknownExitLabel: t("未解析出口"),
      }),
    [rows, lang]
  );

  const hasTopology = topologyFlow.entries.length > 0;

  useEffect(() => {
    if (!hasTopology && pngViewMode === "topology") {
      setPngViewMode("matrix");
      setPngPage(1);
    }
  }, [hasTopology, pngViewMode]);

  const diagnosticMode = useMemo(
    () => resolveDiagnosticMode(taskStatus, result),
    [taskStatus, result]
  );
  const isDiagnosticTask = Boolean(diagnosticMode);

  useEffect(() => {
    if (
      isDiagnosticTask &&
      !userPickedViewRef.current &&
      autoDiagViewRef.current !== cleanId
    ) {
      autoDiagViewRef.current = cleanId;
      setViewTab("diagnostic");
    }
  }, [isDiagnosticTask, cleanId]);

  // Effective view mode (defaults to interactive table; PNG tab available when terminal)
  const effectiveView: InviteReportTab = useMemo(() => {
    if (viewTab === "diagnostic" && !isDiagnosticTask) {
      return "table";
    }
    if (viewTab === "png" && !isTaskTerminal) {
      return isDiagnosticTask ? "diagnostic" : "table";
    }
    if (viewTab === "compare" && !hasMultiBackend) {
      return isDiagnosticTask ? "diagnostic" : "table";
    }
    if (viewTab === "unlocks" && !hasUnlockMatrix) {
      return isDiagnosticTask ? "diagnostic" : "table";
    }
    if (viewTab === "topology" && !hasTopology) {
      return isDiagnosticTask ? "diagnostic" : "table";
    }
    return viewTab;
  }, [
    viewTab,
    isDiagnosticTask,
    isTaskTerminal,
    hasMultiBackend,
    hasUnlockMatrix,
    hasTopology,
  ]);

  const allCompareRows = useMemo(() => {
    if (!result || !hasMultiBackend || effectiveView !== "compare") return [];
    return buildMultiBackendComparison(
      result,
      result.node_order || [],
      compareMetric,
      isTaskActive
    );
  }, [result, hasMultiBackend, effectiveView, compareMetric, isTaskActive]);

  const compareRows = useMemo(
    () =>
      filterAndSortCompareRows(allCompareRows, {
        search,
        rowFilter,
        sortCol,
        sortDir,
      }),
    [allCompareRows, search, rowFilter, sortCol, sortDir]
  );

  const compareCounts = useMemo(() => {
    let healthy = 0;
    let issues = 0;
    for (const r of allCompareRows) {
      if (r.anyHealthy) healthy++;
      if (r.hasIssue) issues++;
    }
    return { all: allCompareRows.length, healthy, issues };
  }, [allCompareRows]);

  const columnPeaks = useMemo(
    () => computeColumnPeaks(result?.measurements, activeBackend),
    [result?.measurements, activeBackend]
  );

  const colorScales = useMemo(
    () =>
      resolveWebColorConfig(
        {
          style: pngStyle,
          color_preset: pngColorPreset,
          latency_color: pngLatencyColor,
          speed_color: pngSpeedColor,
          scale_tiers: pngScaleTiers,
          latency_thresholds: pngOverrides.scaleTiers
            ? undefined
            : invite.report_prefs?.latency_thresholds,
          speed_thresholds: pngOverrides.scaleTiers
            ? undefined
            : invite.report_prefs?.speed_thresholds,
        },
        theme
      ),
    [
      pngStyle,
      pngColorPreset,
      pngLatencyColor,
      pngSpeedColor,
      pngScaleTiers,
      pngOverrides.scaleTiers,
      invite.report_prefs?.latency_thresholds,
      invite.report_prefs?.speed_thresholds,
      theme,
    ]
  );

  const fallbackTotalPngPages = useMemo(() => {
    const count =
      result?.node_order?.length || taskStatus?.progress?.nodes_total || 0;
    return computeFallbackTotalPages(count, pngPageSize, pngViewMode);
  }, [
    pngViewMode,
    pngPageSize,
    result?.node_order?.length,
    taskStatus?.progress?.nodes_total,
  ]);

  const pngUrl = useMemo(() => {
    if (!cleanId || !isTaskTerminal) return "";
    return buildPngReportUrl(
      `/v1/telegram/invites/${encodeURIComponent(cleanId)}/report.png`,
      {
        theme: pngTheme,
        style: pngOverrides.style ? pngStyle : undefined,
        speedUnit: pngOverrides.speedUnit ? speedUnit : undefined,
        singleNodeView: pngOverrides.singleNodeView
          ? pngSingleNodeView
          : undefined,
        colorPreset: pngOverrides.colorPreset ? pngColorPreset : undefined,
        latencyColor: pngOverrides.latencyColor ? pngLatencyColor : undefined,
        speedColor: pngOverrides.speedColor ? pngSpeedColor : undefined,
        scaleTiers: pngOverrides.scaleTiers ? pngScaleTiers : undefined,
        watermarkEnabled: pngOverrides.watermark
          ? pngWatermarkEnabled
          : undefined,
        watermarkText:
          pngOverrides.watermark && pngWatermarkEnabled
            ? debouncedPngInputs.watermarkText
            : undefined,
        watermarkOpacity:
          pngOverrides.watermark && pngWatermarkEnabled
            ? debouncedPngInputs.watermarkOpacity
            : undefined,
        scale: pngScale,
        lang,
        maskIP: pngMaskIP,
        hideColumns: pngHideCols,
        page: pngPage,
        pageSize: pngPageSize,
        viewMode: pngViewMode,
        sortBy: pngSortBy,
        title: debouncedPngInputs.title,
        brand: debouncedPngInputs.brand,
        footer: debouncedPngInputs.footer,
      }
    );
  }, [
    cleanId,
    isTaskTerminal,
    pngTheme,
    pngOverrides,
    pngStyle,
    speedUnit,
    pngSingleNodeView,
    pngColorPreset,
    pngLatencyColor,
    pngSpeedColor,
    pngScaleTiers,
    pngWatermarkEnabled,
    pngScale,
    lang,
    pngMaskIP,
    pngHideCols,
    pngViewMode,
    pngPageSize,
    pngPage,
    pngSortBy,
    debouncedPngInputs,
  ]);

  const editingPng = pngTitle.trim() !== debouncedPngInputs.title ||
    pngBrand.trim() !== debouncedPngInputs.brand || pngFooter.trim() !== debouncedPngInputs.footer ||
    pngWatermarkText.trim() !== debouncedPngInputs.watermarkText ||
    pngWatermarkOpacity !== debouncedPngInputs.watermarkOpacity;
  const pngPreview = usePngPreview({
    pngUrl,
    enabled: effectiveView === "png" && isTaskTerminal && Boolean(pngUrl),
    page: pngPage,
    pageSize: pngPageSize,
    viewMode: pngViewMode,
    fallbackTotalPages: fallbackTotalPngPages,
    retryTick: pngRetryTick,
    onClampPage: setPngPage,
  });

  const pendingPng = editingPng || (effectiveView === "png" && (pngPreview.loading || pngPreview.error));
  const totalPngPages = pngPreview.totalPages;
  const effectivePngPage = Math.max(1, Math.min(pngPage, totalPngPages));

  useEffect(() => {
    setPngPage((p) => (p > totalPngPages ? totalPngPages : p < 1 ? 1 : p));
  }, [totalPngPages]);

  async function copyPngImage() {
    if (!pngUrl || copyingPng || pendingPng) return;
    if (
      !navigator.clipboard?.write ||
      typeof ClipboardItem === "undefined"
    ) {
      toast(t("当前浏览器不支持直接复制图片，请点击「下载 PNG」。"), "warn");
      return;
    }
    setCopyingPng(true);
    try {
      let blob: Blob;
      if (
        effectiveView === "png" &&
        !pngPreview.loading &&
        !pngPreview.error &&
        pngPreview.blob
      ) {
        blob = pngPreview.blob;
      } else {
        const resp = await fetch(pngUrl, {
          credentials: "same-origin",
          cache: "no-store",
        });
        if (!resp.ok) throw new Error(t("获取报告图片失败。"));
        blob = await resp.blob();
      }
      await navigator.clipboard.write([
        new ClipboardItem({ "image/png": blob }),
      ]);
      haptic("success");
      toast(t("已复制 PNG 报告图到剪贴板。"), "ok");
    } catch {
      toast(t("当前浏览器不支持直接复制图片，请点击「下载 PNG」。"), "warn");
    } finally {
      setCopyingPng(false);
    }
  }

  // Hooks must stay above the early returns below: the first render has no
  // taskStatus yet, so a later hook would change the hook count and crash.
  const drawerNavList = useMemo(() => {
    if (!drawerNodeId) return displayedRows;
    return displayedRows.some((r) => r.nodeId === drawerNodeId)
      ? displayedRows
      : rows;
  }, [drawerNodeId, displayedRows, rows]);

  if (taskError) {
    const desc = describeInviteError(taskError);
    return (
      <AlertBanner
        tone="bad"
        title={desc.title}
        actions={
          desc.retryable ? (
            <button
              type="button"
              onClick={onRetryTask}
              className="btn-secondary rounded-lg px-3 py-1.5 text-xs font-medium"
            >
              {t("重新加载")}
            </button>
          ) : undefined
        }
      >
        {desc.description}
      </AlertBanner>
    );
  }

  if (taskLoading || !taskStatus) {
    return <Skeleton kind="report" />;
  }

  const hasMatchingResult = Boolean(result);
  const kpiPending = !hasMatchingResult && (isTaskActive || resultLoading);
  const drawerRow = drawerNodeId
    ? rows.find((r) => r.nodeId === drawerNodeId) || null
    : null;
  const drawerNodeIdx = drawerNodeId
    ? drawerNavList.findIndex((r) => r.nodeId === drawerNodeId)
    : -1;
  const reportTitle = invite.group_title || t("检测报告");

  const viewOptions: {
    value: InviteReportTab;
    label: string;
    icon: React.ReactNode;
    badge?: number;
  }[] = [
    ...(isDiagnosticTask
      ? [
          {
            value: "diagnostic" as const,
            label: t("诊断视图"),
            icon: <Activity className="h-3.5 w-3.5" />,
          },
        ]
      : []),
    {
      value: "table",
      label: t("节点明细"),
      icon: <TableIcon className="h-3.5 w-3.5" />,
    },
    ...(hasUnlockMatrix
      ? [
          {
            value: "unlocks" as const,
            label: t("解锁矩阵"),
            icon: <Sparkles className="h-3.5 w-3.5" />,
            badge: unlockServiceItems.length,
          },
        ]
      : []),
    ...(hasMultiBackend
      ? [
          {
            value: "compare" as const,
            label: t("同屏对比"),
            icon: <Columns3 className="h-3.5 w-3.5" />,
          },
        ]
      : []),
    ...(hasTopology
      ? [
          {
            value: "topology" as const,
            label: t("拓扑分流"),
            icon: <GitBranch className="h-3.5 w-3.5" />,
            badge: topologyFlow.entryCount,
          },
        ]
      : []),
    ...(isTaskTerminal
      ? [
          {
            value: "png" as const,
            label: t("PNG 导出"),
            icon: <ImageIcon className="h-3.5 w-3.5" />,
          },
        ]
      : []),
  ];

  return (
    <div className="space-y-4">
      {/* Live progress banner while task is active */}
      {isTaskActive && (
        <LiveProgressBanner
          status={taskStatus}
          streamMode={streamMode}
          subtitle={t("已完成的节点会陆续显示，群聊卡片同步更新。")}
          actions={
            mini ? (
              <button
                type="button"
                onClick={onCloseToGroup}
                className="btn-secondary rounded-lg px-3 py-1.5 text-xs font-medium"
              >
                {t("返回群聊")}
              </button>
            ) : undefined
          }
        />
      )}

      {/* Calm borderless status & quick actions row when terminal */}
      {isTaskTerminal && (
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-2">
            <Badge tone={statusTone(taskStatus.state)} dot>
              {statusLabel(taskStatus.state)}
            </Badge>
            <span className="text-xs text-[var(--muted)] tabular-nums">
              {formatDateTime(taskStatus.updated_at || taskStatus.created_at)}
            </span>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            {effectiveView !== "png" && (
              <button
                type="button"
                disabled={copyingPng || pendingPng}
                onClick={() => void copyPngImage()}
                className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium"
              >
                {copyingPng ? (
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                ) : (
                  <Copy className="h-3.5 w-3.5" />
                )}
                <span>{t("复制 PNG")}</span>
              </button>
            )}
            {result && (
              <DropdownMenu
                ariaLabel={t("更多操作")}
                align="right"
                minWidth={168}
                triggerClassName="btn-secondary inline-flex h-[30px] w-[30px] items-center justify-center rounded-lg text-[var(--ink-2)] hover:text-[var(--ink)]"
                trigger={<MoreHorizontal className="h-4 w-4" />}
                items={[
                  {
                    id: "invite-copy-summary",
                    label: t("复制摘要"),
                    icon: <Copy className="h-3.5 w-3.5" />,
                    onSelect: async () => {
                      const ok = await copyText(
                        buildTextSummary(result, undefined, activeBackend)
                      );
                      toast(
                        ok ? t("已复制结果摘要。") : t("复制失败。"),
                        ok ? "ok" : "error"
                      );
                    },
                  },
                  {
                    id: "invite-export-csv",
                    label: t("导出 CSV"),
                    icon: <FileSpreadsheet className="h-3.5 w-3.5" />,
                    onSelect: () => {
                      downloadTextFile(
                        `shione-invite-${cleanId.slice(0, 8)}.csv`,
                        buildCSV(result, speedUnit),
                        "text/csv;charset=utf-8"
                      );
                    },
                  },
                ]}
              />
            )}
            {mini && (
              <button
                type="button"
                onClick={onCloseToGroup}
                className="btn-primary inline-flex items-center gap-1 rounded-lg px-3.5 py-1.5 text-xs font-semibold"
              >
                {t("返回群聊")}
              </button>
            )}
          </div>
        </div>
      )}

      {backendNotices.length > 0 && (
        <AlertBanner tone="info" title={t("测速后端说明")}>
          <ul className="space-y-0.5 text-xs">
            {backendNotices.map((n, i) => (
              <li key={i}>
                <strong>{n.backendName}</strong>: {n.text}
              </li>
            ))}
          </ul>
        </AlertBanner>
      )}

      {/* Compact 1-Row KPI Summary Strip */}
      {effectiveView !== "diagnostic" && (
        <ReportKpiStrip
          routeOnly={result?.selected_items?.includes("diagnostics.route")}
          scopeLabel={
            hasMultiBackend
              ? result?.backend_names?.[activeBackend] || activeBackend
              : undefined
          }
          onShowIssues={() => {
            setSearch("");
            setRowFilter("issues");
            setActiveFacet(null);
            handleViewTabChange("table");
            requestAnimationFrame(() => {
              const table = document.getElementById("node-results");
              table?.focus({ preventScroll: true });
              table?.scrollIntoView({ block: "start" });
            });
          }}
          kpis={kpis}
          rows={rows}
          isActive={isTaskActive}
          pending={kpiPending}
          speedUnit={speedUnit}
          colorScales={colorScales}
        />
      )}

      {/* Report Insights Panel */}
      {effectiveView !== "diagnostic" &&
        effectiveView !== "png" &&
        hasMatchingResult &&
        rows.length > 0 && (
          <ReportInsightsPanel
            rows={rows}
            lang={lang}
            speedUnit={speedUnit}
            colorScales={colorScales}
            activeFacet={activeFacet}
            onToggleFacet={(next) => {
              setActiveFacet(next);
              if (next && effectiveView !== "table") {
                handleViewTabChange("table");
              }
            }}
            onSelectNode={setDrawerNodeId}
          />
        )}

      {/* View Switcher + Multi-Backend Tabs */}
      <div className="flex flex-wrap items-center justify-between gap-2.5">
        <div className="max-w-full overflow-x-auto">
          <SegmentedControl<InviteReportTab>
            ariaLabel={t("报告视图切换")}
            value={effectiveView}
            onChange={handleViewTabChange}
            options={viewOptions}
          />
        </div>

        {(effectiveView === "table" ||
          effectiveView === "unlocks" ||
          effectiveView === "topology") &&
          (result?.backends?.length || 0) > 1 && (
            <div className="max-w-full overflow-x-auto">
              <SegmentedControl<string>
                size="sm"
                ariaLabel={t("切换测速后端")}
                value={activeBackend}
                onChange={setActiveBackendTab}
                options={result!.backends.map((bid) => ({
                  value: bid,
                  label: result!.backend_names?.[bid] || bid,
                }))}
              />
            </div>
          )}
      </div>

      {/* Data Loading / Error / Empty states for non-PNG tabs */}
      {effectiveView !== "png" && !hasMatchingResult && !resultError && (
        <Card>
          <div
            className="space-y-3"
            aria-busy="true"
            aria-label={t("正在加载节点明细…")}
          >
            <div className="flex items-center justify-between gap-3">
              <div className="skeleton-box h-8 w-44 rounded-lg" />
              <div className="skeleton-box h-8 w-32 rounded-lg" />
            </div>
            <div className="space-y-2 pt-1">
              {[0, 1, 2, 3].map((idx) => (
                <div
                  key={idx}
                  className="skeleton-box h-10 w-full rounded-lg"
                />
              ))}
            </div>
          </div>
        </Card>
      )}

      {effectiveView !== "png" &&
        !kpiPending &&
        resultError &&
        !hasMatchingResult && (
          <AlertBanner
            tone="bad"
            title={t("无法加载节点明细")}
            actions={
              <button
                type="button"
                onClick={onRetryResult}
                className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium"
              >
                <RefreshCw className="h-3.5 w-3.5" />
                {t("重新加载")}
              </button>
            }
          >
            {resultError}
          </AlertBanner>
        )}

      {effectiveView !== "png" && hasMatchingResult && rows.length === 0 && (
        <EmptyState
          icon={<TableIcon className="h-5 w-5" />}
          title={t("暂无节点明细")}
          description={t("本次任务未产生可展示的节点测试结果。")}
        />
      )}

      {/* Mode 0: First-Class Primary Diagnostic Workspace */}
      {effectiveView === "diagnostic" &&
        isDiagnosticTask &&
        hasMatchingResult &&
        result &&
        rows.length > 0 && (
          <DiagnosticWorkspace
            mode={diagnosticMode}
            result={result}
            rows={rows}
            activeBackend={activeBackend}
            backends={result.backends || []}
            backendNames={result.backend_names}
            onSelectBackend={hasMultiBackend ? setActiveBackendTab : undefined}
            selectedNodeId={diagNodeId}
            onSelectNodeId={setDiagNodeId}
            privateView={false}
            isActive={isTaskActive}
            onOpenNodeDrawer={setDrawerNodeId}
          />
        )}

      {/* Mode 1: Shared WYSIWYG PNG Studio + Integrated Pagination */}
      {effectiveView === "png" && isTaskTerminal && (
        <PngStudioPanel
          pngUrl={pngUrl}
          previewSrc={pngPreview.previewSrc}
          title={reportTitle}
          downloadName={`shione-invite-${cleanId.slice(0, 8)}${totalPngPages > 1 ? `-p${effectivePngPage}` : ""}.png`}
          pngLoading={editingPng || pngPreview.loading}
          pngError={pngPreview.error}
          onRetryPng={() => setPngRetryTick((n) => n + 1)}
          copyingPng={copyingPng}
          onCopyPng={copyPngImage}
          onOpenLightbox={() => setLightboxOpen(true)}
          pngTheme={pngTheme}
          onPngThemeChange={(v) => {
            setPngTheme(v);
            setPngOverrides((prev) =>
              prev.theme ? prev : { ...prev, theme: true }
            );
            setPngPage(1);
          }}
          pngStyle={pngStyle}
          onPngStyleChange={(v) => {
            setPngStyle(v);
            setPngOverrides((prev) =>
              prev.style ? prev : { ...prev, style: true }
            );
            setPngPage(1);
          }}
          pngSpeedUnit={speedUnit}
          onPngSpeedUnitChange={handleSpeedUnitChange}
          pngSingleNodeView={pngSingleNodeView}
          onPngSingleNodeViewChange={(v) => {
            setPngSingleNodeView(v);
            setPngOverrides((prev) =>
              prev.singleNodeView ? prev : { ...prev, singleNodeView: true }
            );
            setPngPage(1);
          }}
          isSingleNode={
            (result?.node_order?.length || taskStatus?.progress?.nodes_total || 0) === 1
          }
          pngColorPreset={pngColorPreset}
          onPngColorPresetChange={(v) => {
            setPngColorPreset(v);
            setPngOverrides((prev) =>
              prev.colorPreset ? prev : { ...prev, colorPreset: true }
            );
          }}
          pngLatencyColor={pngLatencyColor}
          onPngLatencyColorChange={(v) => {
            setPngLatencyColor(v);
            setPngOverrides((prev) =>
              prev.latencyColor ? prev : { ...prev, latencyColor: true }
            );
          }}
          pngSpeedColor={pngSpeedColor}
          onPngSpeedColorChange={(v) => {
            setPngSpeedColor(v);
            setPngOverrides((prev) =>
              prev.speedColor ? prev : { ...prev, speedColor: true }
            );
          }}
          pngScaleTiers={pngScaleTiers}
          onPngScaleTiersChange={(v) => {
            setPngScaleTiers(v);
            setPngOverrides((prev) =>
              prev.scaleTiers ? prev : { ...prev, scaleTiers: true }
            );
          }}
          pngWatermarkEnabled={pngWatermarkEnabled}
          onPngWatermarkEnabledChange={(v) => {
            setPngWatermarkEnabled(v);
            setPngOverrides((prev) =>
              prev.watermark ? prev : { ...prev, watermark: true }
            );
          }}
          pngWatermarkText={pngWatermarkText}
          onPngWatermarkTextChange={(v) => {
            setPngWatermarkText(v);
            setPngOverrides((prev) =>
              prev.watermark ? prev : { ...prev, watermark: true }
            );
          }}
          pngWatermarkOpacity={pngWatermarkOpacity}
          onPngWatermarkOpacityChange={(v) => {
            setPngWatermarkOpacity(v);
            setPngOverrides((prev) =>
              prev.watermark ? prev : { ...prev, watermark: true }
            );
          }}
          pngScale={pngScale}
          onPngScaleChange={(v) => {
            setPngScale(v);
            setPngPage(1);
          }}
          pngSortBy={pngSortBy}
          onPngSortByChange={(v) => {
            setPngSortBy(v);
            setPngPage(1);
          }}
          pngMaskIP={pngMaskIP}
          onPngMaskIPChange={setPngMaskIP}
          pngTitle={pngTitle}
          onPngTitleChange={setPngTitle}
          pngBrand={pngBrand}
          onPngBrandChange={setPngBrand}
          pngFooter={pngFooter}
          onPngFooterChange={setPngFooter}
          pngHideCols={pngHideCols}
          onToggleHideCol={(colId) => {
            setPngHideCols((prev) =>
              prev.includes(colId)
                ? prev.filter((x) => x !== colId)
                : [...prev, colId]
            );
          }}
          pngPage={effectivePngPage}
          totalPngPages={totalPngPages}
          onPngPageChange={setPngPage}
          pngPageSize={pngPageSize}
          onPngPageSizeChange={(size) => {
            setPngPageSize(size);
            setPngPage(1);
          }}
          hasTopology={hasTopology}
          pngViewMode={pngViewMode}
          onPngViewModeChange={(mode) => {
            setPngViewMode(mode);
            setPngPage(1);
          }}
        />
      )}

      {/* Mode 2: Shared Node Details Table (topology decoupled to dedicated tab) */}
      {effectiveView === "table" &&
        hasMatchingResult &&
        result &&
        rows.length > 0 && (
          <NodeResultsTable
            drawerOpen={Boolean(drawerRow)}
            mode="table"
            listKey={JSON.stringify([
              cleanId,
              activeBackend,
              search,
              rowFilter,
              sortCol,
              sortDir,
              activeFacet?.kind || "",
              activeFacet?.key || "",
            ])}
            result={result}
            rows={displayedRows}
            itemLabels={itemMeta}
            columnPeaks={columnPeaks}
            search={search}
            onSearchChange={setSearch}
            rowFilter={rowFilter}
            onRowFilterChange={setRowFilter}
            sortCol={sortCol}
            sortDir={sortDir}
            onSortColChange={(next) => {
              setSortCol(next);
              setSortDir(defaultSortDirForColumn(next));
            }}
            onSortDirChange={setSortDir}
            onSelectNode={setDrawerNodeId}
            speedUnit={speedUnit}
            onSpeedUnitChange={handleSpeedUnitChange}
            colorScales={colorScales}
            lang={lang}
            isActive={isTaskActive}
            activeFacetLabel={activeFacet?.label}
            onClearFacet={
              activeFacet ? () => setActiveFacet(null) : undefined
            }
            counts={{
              all: rows.length,
              healthy: kpis.healthy,
              issues: kpis.issues,
            }}
          />
        )}

      {/* Mode 2B: Unlock Matrix View */}
      {effectiveView === "unlocks" &&
        hasUnlockMatrix &&
        hasMatchingResult &&
        result &&
        rows.length > 0 && (
          <UnlockMatrixView
            result={result}
            rows={rows}
            itemLabels={itemMeta}
            lang={lang}
            colorScales={colorScales}
            onSelectNode={setDrawerNodeId}
            listKey={`${cleanId}:${activeBackend}:unlocks`}
          />
        )}

      {/* Mode 3: Multi-Backend Side-by-Side Comparison */}
      {effectiveView === "compare" &&
        hasMatchingResult &&
        result &&
        hasMultiBackend &&
        rows.length > 0 && (
          <NodeResultsTable
            drawerOpen={Boolean(drawerRow)}
            mode="compare"
            listKey={JSON.stringify([
              cleanId,
              "compare",
              search,
              rowFilter,
              sortCol,
              sortDir,
            ])}
            result={result}
            rows={displayedRows}
            compareRows={compareRows}
            compareMetric={compareMetric}
            onCompareMetricChange={setCompareMetric}
            itemLabels={itemMeta}
            columnPeaks={columnPeaks}
            search={search}
            onSearchChange={setSearch}
            rowFilter={rowFilter}
            onRowFilterChange={setRowFilter}
            sortCol={sortCol}
            sortDir={sortDir}
            onSortColChange={(next) => {
              setSortCol(next);
              setSortDir(defaultSortDirForColumn(next));
            }}
            onSortDirChange={setSortDir}
            onSelectNode={setDrawerNodeId}
            onSelectCompareCell={(nodeId, bid) => {
              setActiveBackendTab(bid);
              setDrawerNodeId(nodeId);
            }}
            speedUnit={speedUnit}
            onSpeedUnitChange={handleSpeedUnitChange}
            colorScales={colorScales}
            counts={compareCounts}
          />
        )}

      {/* Mode 4: Interactive Entry -> Exit SVG Topology Flow */}
      {effectiveView === "topology" &&
        hasMatchingResult &&
        result &&
        hasTopology && (
          <TopologyFlowView
            flow={topologyFlow}
            listKey={`${cleanId}:${activeBackend}:tab`}
            onSelectNode={setDrawerNodeId}
          />
        )}

      {/* Wide Shared Single-Node Diagnostic Drawer (SpeedChart + Bandwidth Stats + Raw Error Fold) */}
      <NodeDiagnosticDrawer
        open={Boolean(drawerRow)}
        onClose={() => setDrawerNodeId(null)}
        row={drawerRow}
        selectedItems={result?.selected_items || []}
        itemLabels={itemMeta}
        lang={lang}
        backends={result?.backends || []}
        backendNames={result?.backend_names}
        activeBackend={activeBackend}
        onSelectBackend={hasMultiBackend ? setActiveBackendTab : undefined}
        speedUnit={speedUnit}
        onSpeedUnitChange={handleSpeedUnitChange}
        colorScales={colorScales}
        nodeIndex={drawerNodeIdx >= 0 ? drawerNodeIdx : undefined}
        totalNodes={drawerNavList.length}
        onPrevNode={
          drawerNodeIdx > 0
            ? () => setDrawerNodeId(drawerNavList[drawerNodeIdx - 1].nodeId)
            : undefined
        }
        onNextNode={
          drawerNodeIdx >= 0 && drawerNodeIdx < drawerNavList.length - 1
            ? () => setDrawerNodeId(drawerNavList[drawerNodeIdx + 1].nodeId)
            : undefined
        }
      />

      {/* Shared Fullscreen PNG Lightbox */}
      <PngLightbox
        open={lightboxOpen && !pendingPng && Boolean(pngPreview.previewSrc)}
        src={pngPreview.previewSrc || pngUrl}
        alt={reportTitle}
        title={reportTitle}
        downloadName={`shione-invite-${cleanId.slice(0, 8)}${totalPngPages > 1 ? `-p${effectivePngPage}` : ""}.png`}
        onClose={() => setLightboxOpen(false)}
        onCopy={copyPngImage}
        copying={copyingPng}
      />
    </div>
  );
}
