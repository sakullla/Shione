import { resolveDiagnosticMode } from "@/lib/diagnostics";
import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  Activity,
  Clock,
  Columns3,
  Copy,
  Download,
  FileSpreadsheet,
  GitBranch,
  Globe,
  Image as ImageIcon,
  Loader2,
  Moon,
  MoreHorizontal,
  RefreshCw,
  Shield,
  Sparkles,
  Sun,
  Table as TableIcon,
} from "lucide-react";
import { t } from "@/i18n";
import { useApp } from "@/context/AppContext";
import { useToast } from "@/context/ToastContext";
import { api, ApiError } from "@/lib/api";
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
import {
  mergeTaskMeasurements,
  subscribeTaskStream,
  type TaskStreamMode,
} from "@/lib/taskStream";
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
  Badge,
  Card,
  DropdownMenu,
  EmptyState,
  SegmentedControl,
  Skeleton,
} from "@/components/ui";
import type {
  Measurement,
  ReportColorPreset,
  ReportLatencyColor,
  ReportScaleTiers,
  ReportSpeedColor,
  ReportStyle,
  SharedMeta,
  SharedTaskView,
  SingleNodeView,
  TaskResult,
  TaskStatus,
} from "@/types/api";

type ShareViewMode =
  | "diagnostic"
  | "table"
  | "unlocks"
  | "compare"
  | "topology"
  | "png";

export function SharePage({ token }: { token: string }) {
  const { theme, lang, toggleTheme, toggleLang } = useApp();
  const { toast } = useToast();
  const cleanToken = (token || "").trim();

  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [shareMeta, setShareMeta] = useState<SharedMeta | null>(null);
  const [status, setStatus] = useState<TaskStatus | null>(null);
  const [result, setResult] = useState<TaskResult | null>(null);
  const [streamMode, setStreamMode] = useState<TaskStreamMode>("sse");

  // View state
  const [viewMode, setViewMode] = useState<ShareViewMode>("table");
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

  const handleViewModeChange = useCallback((next: ShareViewMode) => {
    userPickedViewRef.current = true;
    setViewMode(next);
  }, []);

  // Global display speed unit (synced across table, KPI, SpeedChart, CSV & PNG Studio)
  const [speedUnit, setSpeedUnit] = useState<SpeedUnit>(() => {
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

  // PNG Studio state (MaskIP and server watermark protection are strictly enforced for shares)
  const [pngTheme, setPngTheme] = useState<string>(theme);
  const [pngStyle, setPngStyle] = useState<ReportStyle>("modern");
  const [pngSingleNodeView, setPngSingleNodeView] =
    useState<SingleNodeView>("card");
  const [pngColorPreset, setPngColorPreset] =
    useState<ReportColorPreset>("default");
  const [pngLatencyColor, setPngLatencyColor] =
    useState<ReportLatencyColor>("follow");
  const [pngSpeedColor, setPngSpeedColor] =
    useState<ReportSpeedColor>("follow");
  const [pngScaleTiers, setPngScaleTiers] = useState<ReportScaleTiers>(7);
  const [effectiveThresholds, setEffectiveThresholds] = useState<{
    latency?: number[];
    speed?: number[];
  }>({});
  // Omit unmodified appearance params so shared PNGs honor group/instance defaults until changed.
  const [pngOverrides, setPngOverrides] = useState({
    theme: false,
    style: false,
    speedUnit: false,
    singleNodeView: false,
    colorPreset: false,
    latencyColor: false,
    speedColor: false,
    scaleTiers: false,
  });
  const [pngScale, setPngScale] = useState<number>(2);
  const [pngSortBy, setPngSortBy] = useState<string>("");
  const [pngTitle, setPngTitle] = useState<string>("");
  const [pngBrand, setPngBrand] = useState<string>("");
  const [pngFooter, setPngFooter] = useState<string>("");
  const [debouncedPngText, setDebouncedPngText] = useState({
    title: "",
    brand: "",
    footer: "",
  });
  const [pngHideCols, setPngHideCols] = useState<string[]>([]);
  const [pngPageSize, setPngPageSize] = useState<number>(0);
  const [pngPage, setPngPage] = useState<number>(1);
  const [pngViewMode, setPngViewMode] = useState<"matrix" | "topology">("matrix");
  const [pngRetryTick, setPngRetryTick] = useState(0);
  const [copyingPng, setCopyingPng] = useState(false);
  const [lightboxOpen, setLightboxOpen] = useState(false);

  useEffect(() => {
    if (!pngOverrides.theme) {
      setPngTheme(theme);
    }
  }, [theme, pngOverrides.theme]);

  useEffect(() => {
    document.title = `${t("只读分享报告")} · ${t("汐音")}`;
  }, [lang]);

  useEffect(() => {
    const timer = window.setTimeout(() => {
      setDebouncedPngText({
        title: pngTitle.trim(),
        brand: pngBrand.trim(),
        footer: pngFooter.trim(),
      });
    }, 350);
    return () => window.clearTimeout(timer);
  }, [pngTitle, pngBrand, pngFooter]);

  const shareRequest = useRef(0);
  const clearShare = useCallback(() => {
    ++shareRequest.current;
    setShareMeta(null);
    setStatus(null);
    setResult(null);
    setLightboxOpen(false);
    setDrawerNodeId(null);
    setLoading(false);
    setError(t("该分享链接无效、已撤销或已过期。"));
  }, []);
  const loadShare = useCallback(
    async (
      opts?: { silent?: boolean }
    ): Promise<{ data: SharedTaskView | null; fatal: boolean }> => {
      const request = ++shareRequest.current;
      if (!cleanToken) {
        setShareMeta(null);
        setStatus(null);
        setResult(null);
        setError(t("分享链接无效或已过期。"));
        setLoading(false);
        return { data: null, fatal: true };
      }
      if (!opts?.silent) {
        setLoading(true);
        setError("");
      }
      try {
        const data = await api<SharedTaskView>(
          `/v1/shares/${encodeURIComponent(cleanToken)}`
        );
        if (request !== shareRequest.current) return { data: null, fatal: false };
        setShareMeta(data.share);
        setStatus(data.status);
        setResult(data.result);
        setError("");
        if (
          !opts?.silent &&
          !userPickedViewRef.current &&
          resolveDiagnosticMode(data.status, data.result)
        ) {
          autoDiagViewRef.current = cleanToken;
          setViewMode("diagnostic");
        }
        if (!opts?.silent) {
          const rp = data.report_prefs;
          if (rp?.theme) {
            setPngTheme(rp.theme);
            setPngOverrides((prev) => ({ ...prev, theme: true }));
          }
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
          setEffectiveThresholds({
            latency:
              Array.isArray(rp?.latency_thresholds) &&
              rp.latency_thresholds.length >= 2
                ? rp.latency_thresholds
                : undefined,
            speed:
              Array.isArray(rp?.speed_thresholds) &&
              rp.speed_thresholds.length >= 2
                ? rp.speed_thresholds
                : undefined,
          });
        }
        if (data.result?.backends?.length) {
          setActiveBackendTab((prev) =>
            prev && data.result.backends.includes(prev)
              ? prev
              : data.result.backends[0]
          );
        }
        return { data, fatal: false };
      } catch (e) {
        if (request !== shareRequest.current) return { data: null, fatal: false };
        const isFatal =
          e instanceof ApiError &&
          [401, 403, 404, 410].includes(e.status);
        if (!opts?.silent || isFatal) {
          if (isFatal) {
            setShareMeta(null);
            setStatus(null);
            setResult(null);
          }
          setError(
            e instanceof Error ? e.message : t("该分享链接无效、已撤销或已过期。")
          );
        }
        return { data: null, fatal: isFatal };
      } finally {
        if (!opts?.silent) {
          setLoading(false);
        }
      }
    },
    [cleanToken]
  );

  useEffect(() => {
    userPickedViewRef.current = false;
    autoDiagViewRef.current = "";
    setDiagNodeId("");
    setViewMode("table");
    setDrawerNodeId(null);
    setActiveFacet(null);
    setPngPage(1);
    setPngViewMode("matrix");
    setPngOverrides({
      theme: false,
      style: false,
      speedUnit: false,
      singleNodeView: false,
      colorPreset: false,
      latencyColor: false,
      speedColor: false,
      scaleTiers: false,
    });
    setPngStyle("modern");
    setPngSingleNodeView("card");
    setPngColorPreset("default");
    setPngLatencyColor("follow");
    setPngSpeedColor("follow");
    setPngScaleTiers(7);
    setEffectiveThresholds({});
    void loadShare();
  }, [loadShare]);

  const handleSpeedUnitChange = useCallback((next: SpeedUnit) => {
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
  }, []);

  const isTerminal = Boolean(status && isTerminalState(status.state));
  const isActive = Boolean(status && !isTerminal);

  useEffect(() => {
    if (!shareMeta) return;
    const expiry = Date.parse(shareMeta.expires_at ?? "");
    let timer: number | undefined;
    const checkExpiry = () => {
      if (!Number.isFinite(expiry)) return;
      const remaining = expiry - Date.now();
      if (remaining > 0) {
        timer = window.setTimeout(checkExpiry, Math.min(remaining, 2_147_483_647));
        return;
      }
      clearShare();
    };
    const refresh = () => {
      if (!document.hidden && isTerminal) void loadShare({ silent: true });
    };
    checkExpiry();
    document.addEventListener("visibilitychange", refresh);
    return () => {
      window.clearTimeout(timer);
      document.removeEventListener("visibilitychange", refresh);
    };
  }, [shareMeta, isTerminal, loadShare, clearShare]);

  // SSE incremental stream while shared task is active, with exponential backoff + 1.5s polling fallback
  useEffect(() => {
    if (!cleanToken || !isActive) return;
    const handle = subscribeTaskStream<TaskStatus, Measurement>({
      eventsUrl: `/v1/shares/${encodeURIComponent(cleanToken)}/events`,
      onModeChange: setStreamMode,
      onStatus: (fresh) => {
        setStatus((prev) => ({
          ...fresh,
          diagnostic_mode: fresh.diagnostic_mode || prev?.diagnostic_mode,
        }));
      },
      onMeasurements: (payload) => {
        setResult((prev) => {
          if (!prev) return prev;
          if (payload.task_id && prev.task_id && payload.task_id !== prev.task_id) {
            return prev;
          }
          return mergeTaskMeasurements(prev, payload.measurements);
        });
      },
      onDone: (finalStatus) => {
        setStatus((prev) => ({
          ...finalStatus,
          diagnostic_mode: finalStatus.diagnostic_mode || prev?.diagnostic_mode,
        }));
        void loadShare({ silent: true });
      },
      pollFn: async () => {
        const { data, fatal } = await loadShare({ silent: true });
        return {
          terminal:
            fatal || Boolean(data?.status && isTerminalState(data.status.state)),
        };
      },
    });
    return () => handle.close();
  }, [cleanToken, isActive, loadShare]);

  const itemMeta = useMemo(() => {
    const map = new Map<string, string>([["diagnostics.route", t("线路诊断")]]);
    for (const it of result?.selection?.offered || []) {
      map.set(it.id, it.label || it.id);
    }
    return map;
  }, [result]);

  const activeBackend = useMemo(() => {
    if (!result?.backends?.length) return "";
    if (activeBackendTab && result.backends.includes(activeBackendTab)) {
      return activeBackendTab;
    }
    return result.backends[0];
  }, [result, activeBackendTab]);

  const isActiveBackendRunning = useMemo(
    () => resolveActiveBackendRunning(result, activeBackend, isActive),
    [result, activeBackend, isActive]
  );

  const hasMultiBackend =
    (result?.backends?.length || status?.backends?.length || 0) >= 2;

  const rows = useMemo(
    () => normalizeReportRows(result, activeBackend, isActiveBackendRunning),
    [result, activeBackend, isActiveBackendRunning]
  );

  const kpis = useMemo(() => computeReportKpis(rows, isActive), [rows, isActive]);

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

  const allCompareRows = useMemo(() => {
    if (!result || !hasMultiBackend || viewMode !== "compare") return [];
    return buildMultiBackendComparison(
      result,
      result.node_order || [],
      compareMetric,
      isActive
    );
  }, [result, hasMultiBackend, viewMode, compareMetric, isActive]);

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
            : effectiveThresholds.latency,
          speed_thresholds: pngOverrides.scaleTiers
            ? undefined
            : effectiveThresholds.speed,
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
      effectiveThresholds,
      theme,
    ]
  );

  const diagnosticMode = useMemo(
    () => resolveDiagnosticMode(status, result),
    [status, result]
  );
  const isDiagnosticTask = Boolean(diagnosticMode);

  useEffect(() => {
    if (
      isDiagnosticTask &&
      !userPickedViewRef.current &&
      autoDiagViewRef.current !== cleanToken
    ) {
      autoDiagViewRef.current = cleanToken;
      setViewMode("diagnostic");
    }
  }, [isDiagnosticTask, cleanToken]);

  useEffect(() => {
    if (viewMode === "diagnostic" && !isDiagnosticTask && !loading) setViewMode("table");
    if (viewMode === "unlocks" && !hasUnlockMatrix) setViewMode("table");
    if (viewMode === "compare" && !hasMultiBackend) setViewMode("table");
    if (viewMode === "topology" && !hasTopology) setViewMode("table");
    if (!hasTopology && pngViewMode === "topology") {
      setPngViewMode("matrix");
      setPngPage(1);
    }
  }, [
    viewMode,
    isDiagnosticTask,
    loading,
    hasUnlockMatrix,
    hasMultiBackend,
    hasTopology,
    pngViewMode,
  ]);

  const fallbackTotalPngPages = useMemo(() => {
    const count =
      result?.node_order?.length || status?.progress?.nodes_total || 0;
    return computeFallbackTotalPages(count, pngPageSize, pngViewMode);
  }, [
    pngViewMode,
    pngPageSize,
    result?.node_order?.length,
    status?.progress?.nodes_total,
  ]);

  const pngUrl = useMemo(() => {
    if (!cleanToken || !result || !status) return "";
    return buildPngReportUrl(
      `/v1/shares/${encodeURIComponent(cleanToken)}/report.png`,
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
        scale: pngScale,
        lang,
        maskIP: true,
        hideColumns: pngHideCols,
        page: pngPage,
        pageSize: pngPageSize,
        viewMode: pngViewMode,
        sortBy: pngSortBy,
        title: debouncedPngText.title,
        brand: debouncedPngText.brand,
        footer: debouncedPngText.footer,
      }
    );
  }, [
    cleanToken,
    status,
    result,
    pngTheme,
    pngOverrides,
    pngStyle,
    speedUnit,
    pngSingleNodeView,
    pngColorPreset,
    pngLatencyColor,
    pngSpeedColor,
    pngScaleTiers,
    pngScale,
    lang,
    pngHideCols,
    pngPage,
    pngPageSize,
    pngViewMode,
    pngSortBy,
    debouncedPngText,
  ]);

  const editingPng = pngTitle.trim() !== debouncedPngText.title ||
    pngBrand.trim() !== debouncedPngText.brand || pngFooter.trim() !== debouncedPngText.footer;
  const pngPreview = usePngPreview({
    pngUrl,
    enabled: viewMode === "png" && isTerminal && Boolean(pngUrl),
    page: pngPage,
    pageSize: pngPageSize,
    viewMode: pngViewMode,
    fallbackTotalPages: fallbackTotalPngPages,
    retryTick: pngRetryTick,
    onClampPage: setPngPage,
    onAccessLost: clearShare,
  });

  const pendingPng = editingPng || (viewMode === "png" && (pngPreview.loading || pngPreview.error));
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
      const request = shareRequest.current;
      // Validate share access again before copying, even if the preview is cached.
      const resp = await fetch(pngUrl, { cache: "no-store" });
      if (!resp.ok) {
        if ([401, 403, 404, 410].includes(resp.status)) clearShare();
        throw new Error(t("获取报告图片失败。"));
      }
      const blob = await resp.blob();
      if (request !== shareRequest.current) return;
      await navigator.clipboard.write([
        new ClipboardItem({ "image/png": blob }),
      ]);
      toast(t("已复制 PNG 报告图到剪贴板。"), "ok");
    } catch {
      toast(t("当前浏览器不支持直接复制图片，请点击「下载 PNG」。"), "warn");
    } finally {
      setCopyingPng(false);
    }
  }

  const titleText =
    status?.title ||
    (status?.report_number
      ? `${t("检测报告")} #${status.report_number}`
      : t("检测报告"));

  const drawerRow = drawerNodeId
    ? rows.find((r) => r.nodeId === drawerNodeId) || null
    : null;
  const drawerNavList = useMemo(() => {
    if (!drawerNodeId) return displayedRows;
    return displayedRows.some((r) => r.nodeId === drawerNodeId)
      ? displayedRows
      : rows;
  }, [drawerNodeId, displayedRows, rows]);
  const drawerNodeIdx = drawerNodeId
    ? drawerNavList.findIndex((r) => r.nodeId === drawerNodeId)
    : -1;

  const viewOptions: {
    value: ShareViewMode;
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
    ...(isTerminal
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
    <div className="min-h-screen bg-[var(--bg)] text-[var(--ink)]">
      {/* Standalone Anonymous Share Chrome — aligned with Shell 52px / 1360px rhythm */}
      <header className="nav-glass sticky top-0 z-30 border-b border-[var(--line)]">
        <div className="mx-auto flex h-[52px] w-full max-w-[1360px] items-center justify-between gap-2 px-3 sm:gap-3 sm:px-6">
          <div className="flex min-w-0 items-center gap-2.5">
            <img
              src="/assets/mark.svg"
              alt=""
              width={24}
              height={24}
              className="h-6 w-6 shrink-0 rounded-md"
            />
            <span className="truncate text-sm font-semibold tracking-tight text-[var(--ink)]">
              {t("汐音")}
            </span>
            <span
              title={t(
                "当前正在查看脱敏只读分享报告：所有 IP 地址、原始节点配置与订阅来源均已自动隐藏。"
              )}
              className="inline-flex items-center gap-1 rounded-md bg-[var(--brand-soft)] px-2 py-0.5 text-xs font-medium text-[var(--brand-ink)]"
            >
              <Shield className="h-3 w-3 shrink-0" />
              <span>{t("脱敏只读分享")}</span>
            </span>
          </div>

          <div className="flex shrink-0 items-center gap-1.5">
            {shareMeta?.expires_at && (
              <span className="hidden items-center gap-1.5 rounded-md border border-[var(--line)] bg-[var(--surface-2)]/70 px-2.5 py-1 text-xs text-[var(--muted)] tabular-nums sm:inline-flex">
                <Clock className="h-3 w-3" />
                {t("有效期至")} {formatDateTime(shareMeta.expires_at)}
              </span>
            )}
            <button
              type="button"
              onClick={toggleLang}
              aria-label={t("切换语言")}
              className="btn-ghost inline-flex h-8 items-center gap-1 rounded-lg px-2 text-xs font-medium text-[var(--muted)] hover:text-[var(--ink)]"
            >
              <Globe className="h-3.5 w-3.5" />
              <span>{lang === "en" ? "中文" : "EN"}</span>
            </button>
            <button
              type="button"
              onClick={toggleTheme}
              aria-label={theme === "dark" ? t("切换到浅色") : t("切换到深色")}
              className="btn-ghost inline-flex h-8 w-8 items-center justify-center rounded-lg text-[var(--muted)] hover:text-[var(--ink)]"
            >
              {theme === "dark" ? (
                <Sun className="h-4 w-4" />
              ) : (
                <Moon className="h-4 w-4" />
              )}
            </button>
          </div>
        </div>
      </header>

      <main className="mx-auto w-full max-w-[1360px] space-y-4 px-3 py-5 sm:space-y-5 sm:px-6">
        {loading ? (
          <Skeleton kind="report" />
        ) : error || !status ? (
          <div className="mx-auto max-w-xl py-10">
            <EmptyState
              icon={<Shield className="h-5 w-5" />}
              title={t("分享报告不可访问")}
              description={
                error ||
                t("该分享链接无效、已过期、已被发起人撤销，或所在群已关闭公开分享。")
              }
              action={
                <button
                  type="button"
                  onClick={() => void loadShare()}
                  className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-medium"
                >
                  <RefreshCw className="h-3.5 w-3.5" />
                  {t("重新检查")}
                </button>
              }
            />
          </div>
        ) : (
          <>
            {/* Report Title & Read-Only Export Strip — aligned with PageHeader scale */}
            <div className="flex flex-wrap items-start justify-between gap-3">
              <div className="min-w-0 max-w-full">
                <div className="flex flex-wrap items-center gap-2">
                  <h1 className="break-words text-xl font-semibold tracking-tight text-[var(--ink)] sm:text-2xl">
                    {titleText}
                  </h1>
                  <Badge tone={statusTone(status.state)} dot={isActive}>
                    {statusLabel(status.state)}
                  </Badge>
                </div>
                <p className="mt-1 break-words text-sm leading-relaxed text-[var(--muted)] tabular-nums">
                  {formatDateTime(status.created_at)}
                  {(result?.backends || status.backends || []).length > 0 &&
                    ` · ${(result?.backends || status.backends || [])
                      .map(
                        (id) =>
                          result?.backend_names?.[id] ||
                          status.backend_names?.[id] ||
                          id
                      )
                      .join(", ")}`}
                </p>
              </div>

              {isTerminal && (
                <div className="flex flex-wrap items-center gap-2">
                  {viewMode !== "png" && (
                    <>
                      <button
                        type="button"
                        disabled={copyingPng || pendingPng}
                        onClick={() => void copyPngImage()}
                        className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3 py-2 text-xs font-medium"
                      >
                        {copyingPng ? (
                          <Loader2 className="h-3.5 w-3.5 animate-spin" />
                        ) : (
                          <Copy className="h-3.5 w-3.5" />
                        )}
                        <span>{t("复制 PNG")}</span>
                      </button>
                      <a
                        aria-disabled={pendingPng}
                        href={pendingPng ? undefined : pngUrl}
                        download={`shione-share-${cleanToken.slice(0, 8)}.png`}
                        className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-3.5 py-2 text-xs font-semibold"
                      >
                        <Download className="h-3.5 w-3.5" />
                        <span>{t("下载 PNG")}</span>
                      </a>
                    </>
                  )}
                  {result && (
                    <DropdownMenu
                      ariaLabel={t("更多操作")}
                      align="right"
                      minWidth={172}
                      triggerClassName="btn-secondary inline-flex h-[34px] w-[34px] items-center justify-center rounded-lg text-[var(--ink-2)] hover:text-[var(--ink)]"
                      trigger={<MoreHorizontal className="h-4 w-4" />}
                      items={[
                        {
                          id: "share-copy-summary",
                          label: t("复制摘要"),
                          icon: <Copy className="h-3.5 w-3.5" />,
                          onSelect: async () => {
                            const ok = await copyText(
                              buildTextSummary(result, status.report_number, activeBackend)
                            );
                            toast(
                              ok ? t("已复制文字摘要。") : t("复制失败"),
                              ok ? "ok" : "error"
                            );
                          },
                        },
                        {
                          id: "share-export-csv",
                          label: t("导出 CSV"),
                          icon: <FileSpreadsheet className="h-3.5 w-3.5" />,
                          onSelect: () =>
                            downloadTextFile(
                              `shione-share-${cleanToken.slice(0, 8)}.csv`,
                              buildCSV(result, speedUnit),
                              "text/csv;charset=utf-8"
                            ),
                        },
                      ]}
                    />
                  )}
                </div>
              )}
            </div>

            {isActive && (
              <LiveProgressBanner status={status} streamMode={streamMode} />
            )}

            {viewMode !== "diagnostic" && (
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
                  handleViewModeChange("table");
                  requestAnimationFrame(() => {
                    const table = document.getElementById("node-results");
                    table?.focus({ preventScroll: true });
                    table?.scrollIntoView({ block: "start" });
                  });
                }}
                kpis={kpis}
                rows={rows}
                isActive={isActive}
                pending={!result && isActive}
                speedUnit={speedUnit}
                colorScales={colorScales}
              />
            )}

            {viewMode !== "diagnostic" &&
              viewMode !== "png" &&
              result &&
              rows.length > 0 && (
                <ReportInsightsPanel
                  rows={rows}
                  lang={lang}
                  speedUnit={speedUnit}
                  colorScales={colorScales}
                  activeFacet={activeFacet}
                  onToggleFacet={(next) => {
                    setActiveFacet(next);
                    if (next && viewMode !== "table") {
                      handleViewModeChange("table");
                    }
                  }}
                  onSelectNode={setDrawerNodeId}
                />
              )}

            {/* View Switcher + Multi-Backend Tabs */}
            <div className="flex flex-wrap items-center justify-between gap-2.5">
              <div className="max-w-full overflow-x-auto">
                <SegmentedControl<ShareViewMode>
                  ariaLabel={t("报告视图切换")}
                  value={viewMode}
                  onChange={handleViewModeChange}
                  options={viewOptions}
                />
              </div>

              {(viewMode === "table" ||
                viewMode === "unlocks" ||
                viewMode === "topology") &&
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

            {viewMode === "diagnostic" && isDiagnosticTask && (!result || rows.length === 0) && (
              <div className="card-surface flex items-center justify-center gap-2 rounded-xl px-4 py-10 text-xs text-[var(--muted)]">
                {isActive ? (
                  <>
                    <Loader2 className="h-4 w-4 animate-spin text-[var(--brand)]" />
                    <span>{t("正在接收诊断观测结果…")}</span>
                  </>
                ) : (
                  <span>{t("暂无可展示的诊断结果。")}</span>
                )}
              </div>
            )}

            {viewMode !== "png" && viewMode !== "diagnostic" && !result && (
              <Card>
                <div
                  className="space-y-3"
                  aria-busy="true"
                  aria-label={t("正在加载节点明细…")}
                >
                  <div className="flex items-center justify-between gap-3">
                    <div className="skeleton-box h-8 w-52 rounded-lg" />
                    <div className="skeleton-box h-8 w-36 rounded-lg" />
                  </div>
                  <div className="space-y-2 pt-1">
                    {[0, 1, 2, 3, 4].map((idx) => (
                      <div key={idx} className="skeleton-box h-10 w-full rounded-lg" />
                    ))}
                  </div>
                </div>
              </Card>
            )}

            {viewMode !== "png" && viewMode !== "diagnostic" && result && rows.length === 0 && (
              <EmptyState
                icon={<TableIcon className="h-5 w-5" />}
                title={t("暂无节点明细")}
                description={t("本次任务未产生可展示的节点检测结果。")}
              />
            )}

            {viewMode === "diagnostic" &&
              isDiagnosticTask &&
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
                  isActive={isActive}
                  onOpenNodeDrawer={setDrawerNodeId}
                />
              )}

            {viewMode === "table" && result && rows.length > 0 && (
              <NodeResultsTable
                drawerOpen={Boolean(drawerRow)}
                mode="table"
                listKey={JSON.stringify([
                  cleanToken,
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
                isActive={isActive}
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

            {viewMode === "unlocks" &&
              hasUnlockMatrix &&
              result &&
              rows.length > 0 && (
                <UnlockMatrixView
                  result={result}
                  rows={rows}
                  itemLabels={itemMeta}
                  lang={lang}
                  colorScales={colorScales}
                  onSelectNode={setDrawerNodeId}
                  listKey={`${cleanToken}:${activeBackend}:unlocks`}
                />
              )}

            {viewMode === "compare" && result && hasMultiBackend && rows.length > 0 && (
              <NodeResultsTable
                drawerOpen={Boolean(drawerRow)}
                mode="compare"
                listKey={JSON.stringify([
                  cleanToken,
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

            {viewMode === "topology" && result && hasTopology && (
              <TopologyFlowView
                flow={topologyFlow}
                listKey={`${cleanToken}:${activeBackend}:tab`}
                onSelectNode={setDrawerNodeId}
              />
            )}

            {viewMode === "png" && isTerminal && (
              <PngStudioPanel
                pngUrl={pngUrl}
                previewSrc={pngPreview.previewSrc}
                title={titleText}
                downloadName={`shione-share-${cleanToken.slice(0, 8)}${totalPngPages > 1 ? `-p${effectivePngPage}` : ""}.png`}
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
                    prev.singleNodeView
                      ? prev
                      : { ...prev, singleNodeView: true }
                  );
                  setPngPage(1);
                }}
                isSingleNode={
                  (result?.node_order?.length || status?.progress?.nodes_total || 0) === 1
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
                hideWatermarkControls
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
                pngMaskIP={true}
                onPngMaskIPChange={() => {}}
                maskIPLocked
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

            <PngLightbox
              open={lightboxOpen && !pendingPng && Boolean(pngPreview.previewSrc)}
              src={pngPreview.previewSrc || pngUrl}
              alt={titleText}
              title={titleText}
              downloadName={`shione-share-${cleanToken.slice(0, 8)}${totalPngPages > 1 ? `-p${effectivePngPage}` : ""}.png`}
              onClose={() => setLightboxOpen(false)}
              onCopy={copyPngImage}
              copying={copyingPng}
            />
          </>
        )}
      </main>
    </div>
  );
}
