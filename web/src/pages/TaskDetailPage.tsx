import {
  diagnosticBackends,
  resolveDiagnosticMode,
  type DiagnosticBackend,
} from "@/lib/diagnostics";
import { NodeDiagnosticLaunch } from "@/components/report/NodeDiagnosticLaunch";
import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  Activity,
  Columns3,
  Copy,
  Download,
  FileSpreadsheet,
  GitBranch,
  Image as ImageIcon,
  Loader2,
  MoreHorizontal,
  PackageOpen,
  RefreshCw,
  RotateCcw,
  Share2,
  Sparkles,
  StopCircle,
  Table as TableIcon,
} from "lucide-react";
import { t } from "@/i18n";
import { useApp } from "@/context/AppContext";
import { useToast } from "@/context/ToastContext";
import { api, apiPost, apiPut } from "@/lib/api";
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
  mergeReportPrefsForSave,
} from "@/lib/pngReport";
import {
  mergeReportPreferences,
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
import { navigateTo } from "@/lib/router";
import { computeColumnPeaks } from "@/components/NodeMetricBadges";
import { ExportNodesModal } from "@/components/ExportNodesModal";
import { PngLightbox } from "@/components/PngLightbox";
import { QrCodeModal } from "@/components/QrCodeModal";
import {
  DiagnosticWorkspace,
  LiveProgressBanner,
  NodeDiagnosticDrawer,
  NodeResultsTable,
  PngStudioPanel,
  ReportInsightsPanel,
  ReportKpiStrip,
  TaskShareModal,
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
  Modal,
  PageHeader,
  SegmentedControl,
  Skeleton,
  type DropdownMenuItem,
} from "@/components/ui";
import type {
  CatalogView,
  ExportNodesResponse,
  GroupManageView,
  Measurement,
  ReportColorPreset,
  ReportLatencyColor,
  ReportPreferences,
  ReportScaleTiers,
  ReportSpeedColor,
  ReportStyle,
  SingleNodeView,
  TaskResult,
  TaskStatus,
  UserPreferences,
} from "@/types/api";

type ReportViewMode =
  | "diagnostic"
  | "table"
  | "unlocks"
  | "compare"
  | "topology"
  | "png";

export function TaskDetailPage({ taskKey }: { taskKey: string }) {
  const { account, activeGroup, theme, lang } = useApp();
  const themeRef = useRef(theme);
  themeRef.current = theme;
  const { toast, confirm } = useToast();

  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [diagnosticHosts, setDiagnosticHosts] = useState<DiagnosticBackend[]>([]);
  const taskQuery = new URLSearchParams(window.location.hash.split("?")[1]);
  const fromTask = taskQuery.get("from");
  const reviewRequested = taskQuery.get("review") === "diagnostic";
  const reviewedTask = useRef("");
  const [taskId, setTaskId] = useState("");
  const [reportNumber, setReportNumber] = useState<number>(0);
  const [status, setStatus] = useState<TaskStatus | null>(null);
  const [result, setResult] = useState<TaskResult | null>(null);
  const [resultLoading, setResultLoading] = useState(false);
  const [resultError, setResultError] = useState("");
  const [resultReloadTick, setResultReloadTick] = useState(0);
  const [streamMode, setStreamMode] = useState<TaskStreamMode>("sse");
  const loadReqRef = useRef(0);
  const [canceling, setCanceling] = useState(false);
  const [retesting, setRetesting] = useState(false);

  // Share & Compare modals
  const [shareModalOpen, setShareModalOpen] = useState(false);
  const [comparePickerOpen, setComparePickerOpen] = useState(false);
  const [compareCandidates, setCompareCandidates] = useState<TaskStatus[]>([]);
  const [compareLoading, setCompareLoading] = useState(false);

  // Report view state (preserved across live updates & terminal transition)
  const [viewMode, setViewMode] = useState<ReportViewMode>("table");
  const userPickedViewRef = useRef(false);
  const autoDiagViewRef = useRef("");
  const [diagNodeId, setDiagNodeId] = useState<string>("");
  const [reviewPanelOpen, setReviewPanelOpen] = useState(false);
  const [compareMetric, setCompareMetric] = useState<CompareMetric>("overview");
  const [search, setSearch] = useState("");
  const [rowFilter, setRowFilter] = useState<ReportRowFilter>("all");
  const [sortCol, setSortCol] = useState<string>("original");
  const [sortDir, setSortDir] = useState<ReportSortDir>("asc");
  const [activeBackendTab, setActiveBackendTab] = useState<string>("");
  const [drawerNodeId, setDrawerNodeId] = useState<string | null>(null);
  const [exportModalOpen, setExportModalOpen] = useState(false);
  const [exportInitialNodeIds, setExportInitialNodeIds] = useState<
    string[] | undefined
  >(undefined);
  const [activeFacet, setActiveFacet] = useState<InsightFacetFilter | null>(
    null
  );
  const [selectedNodeIds, setSelectedNodeIds] = useState<Set<string>>(
    () => new Set()
  );
  const [nodeActionBusy, setNodeActionBusy] = useState("");
  const [singleQrState, setSingleQrState] = useState<{
    open: boolean;
    nodeId: string;
    nodeName: string;
    protocol: string;
    link: string;
    naming: "original" | "with_metrics";
    loading: boolean;
  }>({
    open: false,
    nodeId: "",
    nodeName: "",
    protocol: "",
    link: "",
    naming: "original",
    loading: false,
  });

  const handleViewModeChange = useCallback((next: ReportViewMode) => {
    userPickedViewRef.current = true;
    setViewMode(next);
  }, []);

  // Global report display speed unit (synced across table, KPI, SpeedChart, CSV & PNG Studio)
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

  // PNG Studio state (display values hydrated from effective instance + user prefs)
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
  const [pngWatermarkEnabled, setPngWatermarkEnabled] =
    useState<boolean>(false);
  const [pngWatermarkText, setPngWatermarkText] = useState<string>("");
  const [pngWatermarkOpacity, setPngWatermarkOpacity] = useState<number>(10);
  // Track which appearance fields the user actively overrode so untouched
  // controls stay omitted from pngUrl and inherit Group/User > Instance > Built-in
  // defaults (including admin-configured anti-theft watermarks).
  const [pngOverrides, setPngOverrides] = useState({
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
  const [pngRetryTick, setPngRetryTick] = useState(0);
  const [copyingPng, setCopyingPng] = useState(false);
  const [lightboxOpen, setLightboxOpen] = useState(false);
  const [savingPrefs, setSavingPrefs] = useState(false);
  const [userPrefs, setUserPrefs] = useState<UserPreferences | null>(null);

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

  const loadInitial = useCallback(async () => {
    const reqId = ++loadReqRef.current;
    setLoading(true);
    setError("");
    setTaskId("");
    setReportNumber(0);
    setDiagnosticHosts([]);
    setStatus(null);
    setResult(null);
    setResultError("");
    setResultLoading(false);
    setActiveBackendTab("");
    setDrawerNodeId(null);
    setDiagNodeId("");
    setReviewPanelOpen(false);
    userPickedViewRef.current = false;
    autoDiagViewRef.current = "";
    reviewedTask.current = "";
    setViewMode("table");
    setPngPage(1);
    setPngViewMode("matrix");
    setPngRetryTick(0);
    setPngOverrides({
      style: false,
      speedUnit: false,
      singleNodeView: false,
      colorPreset: false,
      latencyColor: false,
      speedColor: false,
      scaleTiers: false,
      watermark: false,
    });
    setPngTheme(themeRef.current);
    setPngColorPreset("default");
    setPngLatencyColor("follow");
    setPngSpeedColor("follow");
    setPngScaleTiers(7);
    setEffectiveThresholds({});
    setExportModalOpen(false);
    setExportInitialNodeIds(undefined);
    setActiveFacet(null);
    setSelectedNodeIds(new Set());
    setSingleQrState((prev) => ({ ...prev, open: false }));

    try {
      const resolved = await api<{ number: number; resource: TaskStatus }>(
        `/v1/workspace/task/${encodeURIComponent(taskKey)}`
      );
      if (reqId !== loadReqRef.current) return;
      const st = resolved.resource;
      setTaskId(st.task_id);
      setReportNumber(resolved.number || st.report_number || 0);
      setStatus(st);
      if (resolveDiagnosticMode(st, null)) {
        autoDiagViewRef.current = st.task_id;
        setViewMode("diagnostic");
      }

      try {
        const catalogPath = st.group_id
          ? `/v1/catalog?group_id=${encodeURIComponent(st.group_id)}`
          : "/v1/catalog";
        const [prefsRes, catalogRes] = await Promise.allSettled([
          api<UserPreferences>("/v1/preferences"),
          api<CatalogView>(catalogPath),
        ]);
        if (reqId !== loadReqRef.current) return;
        let resolvedCatalog: CatalogView | null =
          catalogRes.status === "fulfilled" ? catalogRes.value : null;
        setDiagnosticHosts(diagnosticBackends(resolvedCatalog?.backends.map(b => b.id) ?? [],
          resolvedCatalog?.backends, resolvedCatalog?.items, resolvedCatalog?.backend_items));
        let groupRp: ReportPreferences | null =
          st.group_id && resolvedCatalog
            ? resolvedCatalog.group_report_prefs || null
            : null;
        // Fallback for non-member instance admins when /v1/catalog?group_id=<gid>
        // fails (e.g. HTTP 403): read instance defaults from /v1/catalog and group
        // report_prefs from /v1/groups/<gid>/policy so group colors stay consistent.
        if (st.group_id && !resolvedCatalog) {
          const [fallbackCatalogRes, groupPolicyRes] = await Promise.allSettled([
            api<CatalogView>("/v1/catalog"),
            api<GroupManageView>(
              `/v1/groups/${encodeURIComponent(st.group_id)}/policy`
            ),
          ]);
          if (reqId !== loadReqRef.current) return;
          if (fallbackCatalogRes.status === "fulfilled") {
            resolvedCatalog = fallbackCatalogRes.value;
          }
          if (groupPolicyRes.status === "fulfilled") {
            groupRp = groupPolicyRes.value.policy?.report_prefs || null;
          }
        }
        const prefs =
          prefsRes.status === "fulfilled"
            ? prefsRes.value
            : resolvedCatalog?.preferences || null;
        if (prefs) setUserPrefs(prefs);
        const instDefaults = resolvedCatalog?.report_defaults || {};
        const userRp = prefs?.report_prefs || {};
        // Effective cascade matching ADR-2:
        // Group task: Group > Instance > Built-in
        // Personal task: User > Instance > Built-in
        const rp: ReportPreferences = st.group_id
          ? mergeReportPreferences(instDefaults, groupRp)
          : mergeReportPreferences(instDefaults, userRp);
        setPngTheme(rp.theme || themeRef.current);
        setPngStyle(normalizeReportStyle(rp.style));
        setSpeedUnit((prev) =>
          rp.speed_unit ? normalizeSpeedUnit(rp.speed_unit) : prev
        );
        setPngSingleNodeView(
          rp.single_node_view === "card" || rp.single_node_view === "table"
            ? rp.single_node_view
            : "card"
        );
        setPngColorPreset(normalizeReportColorPreset(rp.color_preset));
        setPngLatencyColor(normalizeReportLatencyColor(rp.latency_color));
        setPngSpeedColor(normalizeReportSpeedColor(rp.speed_color));
        setPngScaleTiers(normalizeScaleTiers(rp.scale_tiers));
        setEffectiveThresholds({
          latency:
            Array.isArray(rp.latency_thresholds) &&
            rp.latency_thresholds.length >= 2
              ? rp.latency_thresholds
              : undefined,
          speed:
            Array.isArray(rp.speed_thresholds) && rp.speed_thresholds.length >= 2
              ? rp.speed_thresholds
              : undefined,
        });
        const effWatermarkEnabled =
          typeof rp.watermark_enabled === "boolean"
            ? rp.watermark_enabled
            : false;
        setPngWatermarkEnabled(effWatermarkEnabled);
        const effWatermarkText = rp.watermark_text || "";
        setPngWatermarkText(effWatermarkText);
        const effWatermarkOpacity =
          typeof rp.watermark_opacity === "number" && rp.watermark_opacity > 0
            ? rp.watermark_opacity
            : 10;
        setPngWatermarkOpacity(effWatermarkOpacity);
        if (rp.scale) setPngScale(rp.scale);
        if (rp.sort_by) setPngSortBy(rp.sort_by);
        if (typeof rp.mask_ip === "boolean") setPngMaskIP(rp.mask_ip);
        if (rp.title) setPngTitle(rp.title);
        if (rp.brand) setPngBrand(rp.brand);
        if (rp.footer) setPngFooter(rp.footer);
        if (typeof rp.page_size === "number" && rp.page_size >= 0) {
          setPngPageSize(rp.page_size);
        }
        setDebouncedPngInputs({
          title: (rp.title || "").trim(),
          brand: (rp.brand || "").trim(),
          footer: (rp.footer || "").trim(),
          watermarkText: effWatermarkText.trim(),
          watermarkOpacity: effWatermarkOpacity,
        });
        if (Array.isArray(rp.hide_columns)) {
          // Migrate legacy "entrance" key to canonical "entry"
          setPngHideCols(
            rp.hide_columns.map((c) => (c === "entrance" ? "entry" : c))
          );
        }
      } catch {
        // ignore preference load errors
      }
    } catch (e) {
      if (reqId !== loadReqRef.current) return;
      setError(e instanceof Error ? e.message : t("无法加载任务详情。"));
    } finally {
      if (reqId === loadReqRef.current) {
        setLoading(false);
      }
    }
  }, [taskKey]);

  useEffect(() => {
    loadInitial();
  }, [loadInitial]);

  const isTerminal = Boolean(status && isTerminalState(status.state));
  const isActive = Boolean(status && !isTerminalState(status.state));

  // Live SSE incremental streaming during active states (with exponential backoff & 1.5s polling fallback)
  useEffect(() => {
    if (!taskId || !isActive) return;
    let stopped = false;

    let awaitingSnapshot = true;
    const buffered: Measurement[] = [];
    const applyResult = (freshResult: TaskResult | null) => {
      if (stopped || !freshResult || freshResult.task_id !== taskId) return;
      setResult(mergeTaskMeasurements(freshResult, buffered));
      awaitingSnapshot = false;
      buffered.length = 0;
      setResultError("");
      if (freshResult.backends?.length) {
        setActiveBackendTab((prev) =>
          prev && freshResult.backends.includes(prev)
            ? prev
            : freshResult.backends[0]
        );
      }
    };

    // Fetch initial result skeleton once so incremental SSE measurements have node_order/names
    api<TaskResult>(`/v1/tasks/${encodeURIComponent(taskId)}/result`)
      .then((res) => { if (awaitingSnapshot) applyResult(res); })
      .catch(() => {});

    const handle = subscribeTaskStream<TaskStatus, Measurement>({
      eventsUrl: `/v1/tasks/${encodeURIComponent(taskId)}/events`,
      onModeChange: (m) => {
        if (!stopped) setStreamMode(m);
      },
      onStatus: (freshStatus) => {
        if (stopped) return;
        setStatus((prev) => ({
          ...freshStatus,
          diagnostic_mode: freshStatus.diagnostic_mode || prev?.diagnostic_mode,
        }));
      },
      onMeasurements: (payload) => {
        if (stopped || payload.task_id !== taskId) return;
        if (awaitingSnapshot) buffered.push(...payload.measurements);
        setResult((prev) =>
          prev ? mergeTaskMeasurements(prev, payload.measurements) : prev
        );
      },
      onDone: (finalStatus) => {
        if (stopped) return;
        stopped = true;
        setStatus((prev) => ({
          ...finalStatus,
          diagnostic_mode: finalStatus.diagnostic_mode || prev?.diagnostic_mode,
        }));
      },
      pollFn: async () => {
        const [freshStatus, freshResult] = await Promise.all([
          api<TaskStatus>(`/v1/tasks/${encodeURIComponent(taskId)}`),
          api<TaskResult>(`/v1/tasks/${encodeURIComponent(taskId)}/result`).catch(
            () => null
          ),
        ]);
        if (stopped) return { terminal: true };
        setStatus((prev) => ({
          ...freshStatus,
          diagnostic_mode: freshStatus.diagnostic_mode || prev?.diagnostic_mode,
        }));
        applyResult(freshResult);
        return { terminal: isTerminalState(freshStatus.state) };
      },
    });

    return () => {
      stopped = true;
      handle.close();
    };
  }, [taskId, isActive]);

  // Final reconciliation TaskResult fetch when terminal
  useEffect(() => {
    if (!taskId || !isTerminal) return;
    let cancelled = false;

    const fetchResult = async () => {
      setResultLoading(true);
      setResultError("");
      let lastErr: unknown = null;
      for (let attempt = 0; attempt < 2; attempt++) {
        if (attempt > 0) {
          await new Promise((resolve) => window.setTimeout(resolve, 500));
          if (cancelled) return;
        }
        try {
          const res = await api<TaskResult>(
            `/v1/tasks/${encodeURIComponent(taskId)}/result`
          );
          if (cancelled) return;
          setResult(res);
          if (res.backends?.length) {
            setActiveBackendTab((prev) =>
              prev && res.backends.includes(prev) ? prev : res.backends[0]
            );
          }
          setResultError("");
          setResultLoading(false);
          return;
        } catch (err) {
          lastErr = err;
        }
      }
      if (!cancelled) {
        setResultError(
          lastErr instanceof Error ? lastErr.message : t("无法加载节点明细。")
        );
        setResultLoading(false);
      }
    };

    fetchResult();
    return () => {
      cancelled = true;
    };
  }, [taskId, isTerminal, resultReloadTick]);

  async function cancelTask() {
    if (!taskId) return;
    const ok = await confirm({
      title: t("中止测试任务"),
      message: t("将停止尚未完成的检测节点，已完成的部分结果仍可查看。"),
      confirmText: t("确认中止"),
      danger: true,
    });
    if (!ok) return;
    setCanceling(true);
    try {
      const updated = await apiPost<TaskStatus>(
        `/v1/tasks/${encodeURIComponent(taskId)}/cancel`
      );
      setStatus({ ...updated, diagnostic_mode: status?.diagnostic_mode });
      toast(t("已发送取消请求。"), "info");
    } catch (e) {
      toast(e instanceof Error ? e.message : t("取消失败"), "error");
    } finally {
      setCanceling(false);
    }
  }

  async function retest(failedOnly: boolean, nodeIds?: string[]) {
    if (!taskId || status?.diagnostic_mode || resolveDiagnosticMode(status, result)) return;
    setRetesting(true);
    if (nodeIds?.length === 1) {
      setNodeActionBusy(`retest:${nodeIds[0]}`);
    }
    try {
      const payload =
        nodeIds && nodeIds.length > 0
          ? { node_ids: nodeIds }
          : { failed_only: failedOnly };
      const created = await apiPost<{ task_id: string }>(
        `/v1/tasks/${encodeURIComponent(taskId)}/retest`,
        payload
      );
      toast(
        nodeIds && nodeIds.length > 0
          ? t("已对所选 {0} 个节点发起复测。", nodeIds.length)
          : failedOnly
            ? t("已发起失败节点复测。")
            : t("已重新发起测试。"),
        "ok"
      );
      navigateTo(`task/${encodeURIComponent(created.task_id)}`);
    } catch (e) {
      toast(e instanceof Error ? e.message : t("复测失败"), "error");
    } finally {
      setRetesting(false);
      setNodeActionBusy("");
    }
  }

  const handleCopySingleNodeLink = useCallback(
    async (nodeId: string) => {
      if (!taskId || !nodeId) return;
      setNodeActionBusy(`copy:${nodeId}`);
      try {
        const res = await apiPost<ExportNodesResponse>(
          `/v1/tasks/${encodeURIComponent(taskId)}/export-nodes`,
          {
            format: "share_links",
            naming: "original",
            node_ids: [nodeId],
            preview_only: false,
          }
        );
        const link = res.links?.[0]?.trim() || res.content?.trim() || "";
        if (link) {
          const ok = await copyText(link);
          toast(
            ok ? t("已复制该节点的分享链接。") : t("复制失败"),
            ok ? "ok" : "error"
          );
          return;
        }
        // Fallback to lossless Mihomo YAML for single node when URI cannot represent it
        const yamlRes = await apiPost<ExportNodesResponse>(
          `/v1/tasks/${encodeURIComponent(taskId)}/export-nodes`,
          {
            format: "mihomo_yaml",
            naming: "original",
            node_ids: [nodeId],
            preview_only: false,
          }
        );
        if (yamlRes.content) {
          const ok = await copyText(yamlRes.content);
          toast(
            ok
              ? t("该节点含复杂传输字段，已自动改用 Mihomo YAML 复制到剪贴板。")
              : t("复制失败"),
            ok ? "info" : "error"
          );
        } else {
          toast(t("无法导出该节点配置。"), "warn");
        }
      } catch (e) {
        toast(e instanceof Error ? e.message : t("导出节点链接失败"), "error");
      } finally {
        setNodeActionBusy("");
      }
    },
    [taskId, toast]
  );

  const fetchSingleNodeQrLink = useCallback(
    async (nodeId: string, naming: "original" | "with_metrics") => {
      const res = await apiPost<ExportNodesResponse>(
        `/v1/tasks/${encodeURIComponent(taskId)}/export-nodes`,
        {
          format: "share_links",
          naming,
          node_ids: [nodeId],
          preview_only: false,
        }
      );
      const link = res.links?.[0]?.trim() || res.content?.trim() || "";
      const skippedReason = res.skipped?.[0]
        ? lang === "en"
          ? res.skipped[0].reason_en || res.skipped[0].reason
          : res.skipped[0].reason
        : "";
      return { link, skippedReason };
    },
    [taskId, lang]
  );

  const handleShowSingleNodeQr = useCallback(
    async (nodeId: string) => {
      if (!taskId || !nodeId) return;
      const nodeName = result?.node_names?.[nodeId] || nodeId;
      const protocol = result?.node_protocols?.[nodeId] || "";
      setNodeActionBusy(`qr:${nodeId}`);
      try {
        const { link, skippedReason } = await fetchSingleNodeQrLink(
          nodeId,
          "original"
        );
        if (!link) {
          toast(
            skippedReason
              ? t("该节点无法无损生成分享链接（{0}），请改用 Mihomo YAML 或 sing-box JSON 导出。", skippedReason)
              : t("该节点无法无损生成分享链接，请改用 Mihomo YAML 或 sing-box JSON 导出。"),
            "warn"
          );
          return;
        }
        setSingleQrState({
          open: true,
          nodeId,
          nodeName,
          protocol,
          link,
          naming: "original",
          loading: false,
        });
      } catch (e) {
        toast(e instanceof Error ? e.message : t("生成二维码失败"), "error");
      } finally {
        setNodeActionBusy("");
      }
    },
    [taskId, result, fetchSingleNodeQrLink, toast]
  );

  const handleCopySelectedLinks = useCallback(
    async (nodeIds: string[]) => {
      if (!taskId || nodeIds.length === 0) return;
      try {
        const res = await apiPost<ExportNodesResponse>(
          `/v1/tasks/${encodeURIComponent(taskId)}/export-nodes`,
          {
            format: "share_links",
            naming: "original",
            node_ids: nodeIds,
            preview_only: false,
          }
        );
        const content = (res.links?.filter(Boolean).join("\n") || res.content || "").trim();
        if (content) {
          const ok = await copyText(content);
          toast(
            ok
              ? t("已复制 {0} 个节点配置到剪贴板。", res.exported_count || nodeIds.length)
              : t("复制失败"),
            ok ? "ok" : "error"
          );
          return;
        }
        const yamlRes = await apiPost<ExportNodesResponse>(
          `/v1/tasks/${encodeURIComponent(taskId)}/export-nodes`,
          {
            format: "mihomo_yaml",
            naming: "original",
            node_ids: nodeIds,
            preview_only: false,
          }
        );
        if (yamlRes.content) {
          const ok = await copyText(yamlRes.content);
          toast(
            ok
              ? t("已复制 {0} 个节点配置到剪贴板。", yamlRes.exported_count || nodeIds.length)
              : t("复制失败"),
            ok ? "ok" : "error"
          );
        } else {
          toast(t("无法导出该节点配置。"), "warn");
        }
      } catch (e) {
        toast(e instanceof Error ? e.message : t("导出节点链接失败"), "error");
      }
    },
    [taskId, toast]
  );

  const handleToggleSelectNode = useCallback((nodeId: string) => {
    setSelectedNodeIds((prev) => {
      const next = new Set(prev);
      if (next.has(nodeId)) next.delete(nodeId);
      else next.add(nodeId);
      return next;
    });
  }, []);

  const handleToggleSelectAll = useCallback(
    (nodeIds: string[], select: boolean) => {
      setSelectedNodeIds((prev) => {
        const next = new Set(prev);
        for (const id of nodeIds) {
          if (select) next.add(id);
          else next.delete(id);
        }
        return next;
      });
    },
    []
  );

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

  const openComparePicker = useCallback(async () => {
    setComparePickerOpen(true);
    setCompareLoading(true);
    try {
      const qs = activeGroup
        ? `?group_id=${encodeURIComponent(activeGroup)}`
        : "";
      const res = await api<{ tasks: TaskStatus[] }>(`/v1/tasks${qs}`);
      setCompareCandidates(
        (res.tasks || []).filter(
          (item) => isTerminalState(item.state) && item.task_id !== taskId
        )
      );
    } catch {
      setCompareCandidates([]);
    } finally {
      setCompareLoading(false);
    }
  }, [activeGroup, taskId]);

  const canManageShares = Boolean(
    status &&
      !status.ephemeral &&
      account &&
      (account.role === "admin" || account.id === status.actor_id)
  );

  const hasMultiBackend =
    (result?.backends?.length || status?.backends?.length || 0) >= 2;
  const canExportNodes = Boolean(
    isTerminal && result && (result.can_export_nodes ?? status?.can_export_nodes)
  );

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

  // Unified shared normalization, KPIs, filtering, and topology flow
  const rows = useMemo(
    () => normalizeReportRows(result, activeBackend, isActiveBackendRunning),
    [result, activeBackend, isActiveBackendRunning]
  );

  const kpis = useMemo(() => computeReportKpis(rows, isActive), [rows, isActive]);

  const diagnosticMode = useMemo(
    () => resolveDiagnosticMode(status, result),
    [status, result]
  );
  const isDiagnosticTask = Boolean(diagnosticMode);

  useEffect(() => {
    const key = taskId || taskKey;
    if (
      isDiagnosticTask &&
      !userPickedViewRef.current &&
      autoDiagViewRef.current !== key
    ) {
      autoDiagViewRef.current = key;
      setViewMode("diagnostic");
    }
  }, [isDiagnosticTask, taskId, taskKey]);

  const canReviewDiagnostic = Boolean(
    diagnosticMode && !status?.ephemeral && canExportNodes && rows.length
  );
  const reviewDiagnostic = useCallback(() => {
    userPickedViewRef.current = true;
    setViewMode("diagnostic");
    setReviewPanelOpen(true);
  }, []);
  useEffect(() => {
    if (!reviewRequested || !canReviewDiagnostic || loading || reviewedTask.current === taskId) return;
    reviewedTask.current = taskId;
    reviewDiagnostic();
  }, [reviewRequested, canReviewDiagnostic, loading, taskId, reviewDiagnostic]);

  const refreshDiagnosticHosts = useCallback(async () => {
    if (!status || !result) return;
    const request = loadReqRef.current;
    const qs = status.group_id
      ? "?group_id=" + encodeURIComponent(status.group_id)
      : "";
    const cat = await api<CatalogView>("/v1/catalog" + qs);
    if (request === loadReqRef.current) {
      setDiagnosticHosts(
        diagnosticBackends(
          result.backends,
          cat.backends,
          cat.items,
          cat.backend_items
        )
      );
    }
  }, [status, result]);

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
  const canRetestSubset = Boolean(
    isTerminal && canExportNodes && !status?.ephemeral && !diagnosticMode
  );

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
    if (!taskId) return "";
    const base = reportNumber
      ? `/v1/reports/${reportNumber}/image.png`
      : `/v1/tasks/${encodeURIComponent(taskId)}/report.png`;
    return buildPngReportUrl(base, {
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
    });
  }, [
    taskId,
    reportNumber,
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
    enabled: viewMode === "png" && isTerminal && Boolean(pngUrl),
    page: pngPage,
    pageSize: pngPageSize,
    viewMode: pngViewMode,
    fallbackTotalPages: fallbackTotalPngPages,
    retryTick: pngRetryTick,
    onClampPage: setPngPage,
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
      let blob: Blob;
      if (
        viewMode === "png" &&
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
      toast(t("已复制 PNG 报告图到剪贴板。"), "ok");
    } catch {
      toast(t("当前浏览器不支持直接复制图片，请点击「下载 PNG」。"), "warn");
    } finally {
      setCopyingPng(false);
    }
  }

  async function saveReportPrefs() {
    setSavingPrefs(true);
    try {
      const existing = userPrefs?.report_prefs;
      const patch: Partial<ReportPreferences> = {
        scale: pngScale,
        theme: pngTheme,
        style: pngStyle,
        speed_unit: speedUnit,
        single_node_view: pngSingleNodeView,
        title: pngTitle.trim(),
        brand: pngBrand.trim(),
        footer: pngFooter.trim(),
        sort_by: pngSortBy,
        mask_ip: pngMaskIP,
        hide_columns: pngHideCols,
        page_size: pngPageSize,
      };
      if (pngOverrides.colorPreset || existing?.color_preset) {
        patch.color_preset = pngColorPreset;
      }
      if (pngOverrides.latencyColor || existing?.latency_color) {
        patch.latency_color = pngLatencyColor;
      }
      if (pngOverrides.speedColor || existing?.speed_color) {
        patch.speed_color = pngSpeedColor;
      }
      if (pngOverrides.scaleTiers || existing?.scale_tiers) {
        patch.scale_tiers = pngScaleTiers;
      }
      if (
        pngOverrides.watermark ||
        typeof existing?.watermark_enabled === "boolean"
      ) {
        patch.watermark_enabled = pngWatermarkEnabled;
        patch.watermark_text = pngWatermarkText.trim();
        patch.watermark_opacity = pngWatermarkOpacity;
      }
      const rp: ReportPreferences = mergeReportPrefsForSave(existing, patch, {
        clearCustomThresholds: pngOverrides.scaleTiers,
      });
      const saved = await apiPut<UserPreferences>("/v1/preferences", {
        ...(userPrefs || {}),
        report_prefs: rp,
      });
      setUserPrefs(saved);
      toast(t("已保存为个人默认报告外观。"), "ok");
    } catch (e) {
      toast(e instanceof Error ? e.message : t("保存偏好失败"), "error");
    } finally {
      setSavingPrefs(false);
    }
  }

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

  if (loading) return <Skeleton kind="report" />;
  if (error || !status) {
    return (
      <AlertBanner
        tone="bad"
        title={error || t("此记录不存在或已不可访问。")}
        actions={
          <a
            href="#history"
            className="btn-secondary rounded-lg px-3 py-1.5 text-xs font-medium"
          >
            {t("返回历史")}
          </a>
        }
      />
    );
  }

  const titleText =
    status.title ||
    status.source_label ||
    (reportNumber ? `${t("检测报告")} #${reportNumber}` : t("检测报告"));

  const hasMatchingResult = Boolean(result && result.task_id === taskId);
  const awaitingResult = !hasMatchingResult && !resultError;
  const kpiPending = !hasMatchingResult && (awaitingResult || resultLoading);

  // Build shared DropdownMenu items for secondary header actions
  const moreMenuItems: DropdownMenuItem[] = [
    ...(canExportNodes
      ? [
          {
            id: "export-nodes",
            label: t("导出可用节点"),
            icon: <PackageOpen className="h-3.5 w-3.5" />,
            onSelect: () => {
              setExportInitialNodeIds(undefined);
              setExportModalOpen(true);
            },
          },
        ]
      : []),
    ...(result
      ? [
          {
            id: "copy-summary",
            label: t("复制摘要"),
            icon: <Copy className="h-3.5 w-3.5" />,
            dividerBefore: canExportNodes,
            onSelect: async () => {
              const ok = await copyText(buildTextSummary(result, reportNumber, activeBackend));
              toast(
                ok ? t("已复制文字摘要。") : t("复制失败"),
                ok ? "ok" : "error"
              );
            },
          },
          {
            id: "export-csv",
            label: t("导出 CSV"),
            icon: <FileSpreadsheet className="h-3.5 w-3.5" />,
            onSelect: () => {
              downloadTextFile(
                `shione-report-${reportNumber || taskId}.csv`,
                buildCSV(result, speedUnit),
                "text/csv;charset=utf-8"
              );
            },
          },
        ]
      : []),
    ...(isTerminal && !status.ephemeral
      ? [
          {
            id: "compare-history",
            label: t("与历史任务对比"),
            icon: <Columns3 className="h-3.5 w-3.5" />,
            dividerBefore: true,
            onSelect: () => {
              void openComparePicker();
            },
          },
        ]
      : []),
    ...(!status.ephemeral && !diagnosticMode
      ? [
          {
            id: "retest-all",
            label: t("重新测试"),
            icon: <RotateCcw className="h-3.5 w-3.5" />,
            disabled: retesting,
            dividerBefore: true,
            onSelect: () => {
              void retest(false);
            },
          },
          ...(kpis.issues > 0
            ? [
                {
                  id: "retest-failed",
                  label: t("仅复测失败节点"),
                  icon: <RefreshCw className="h-3.5 w-3.5" />,
                  disabled: retesting,
                  onSelect: () => {
                    void retest(true);
                  },
                },
              ]
            : []),
        ]
      : []),
  ];

  const viewOptions: {
    value: ReportViewMode;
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
    <div className="space-y-4 sm:space-y-5">
      <PageHeader
        backHref={fromTask ? "#task/" + encodeURIComponent(fromTask) : "#history"}
        backLabel={fromTask ? t("返回原报告") : t("返回历史")}
        title={
          <span className="inline-flex flex-wrap items-center gap-2">
            <span>{titleText}</span>
            <Badge tone={statusTone(status.state)} dot={isActive}>
              {statusLabel(status.state)}
            </Badge>
          </span>
        }
        subtitle={`${formatDateTime(status.created_at)} · ${(
          result?.backends ||
          status.backends ||
          []
        )
          .map(
            (id) =>
              result?.backend_names?.[id] || status.backend_names?.[id] || id
          )
          .join(", ")}`}
        actions={
          isActive ? (
            <button
              type="button"
              disabled={canceling || status.state === "canceling"}
              onClick={cancelTask}
              className="btn-danger inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold"
            >
              {canceling ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <StopCircle className="h-3.5 w-3.5" />
              )}
              {status.state === "canceling" ? t("取消中…") : t("中止测试")}
            </button>
          ) : (
            <div className="flex flex-wrap items-center gap-2">
              {viewMode !== "png" && (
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
              )}

              {canManageShares && (
                <button
                  type="button"
                  onClick={() => setShareModalOpen(true)}
                  className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3 py-2 text-xs font-medium"
                >
                  <Share2 className="h-3.5 w-3.5 text-[var(--brand)]" />
                  <span>{t("分享")}</span>
                </button>
              )}

              {viewMode !== "png" && (
                <a
                  aria-disabled={pendingPng}
                  href={pendingPng ? undefined : pngUrl}
                  download={`shione-report-${reportNumber || taskId}.png`}
                  className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-3.5 py-2 text-xs font-semibold"
                >
                  <Download className="h-3.5 w-3.5" />
                  <span>{t("下载 PNG")}</span>
                </a>
              )}

              {moreMenuItems.length > 0 && (
                <DropdownMenu
                  ariaLabel={t("更多操作")}
                  align="right"
                  minWidth={196}
                  items={moreMenuItems}
                  triggerClassName="btn-secondary inline-flex h-[34px] w-[34px] items-center justify-center rounded-lg text-[var(--ink-2)] hover:text-[var(--ink)]"
                  trigger={<MoreHorizontal className="h-4 w-4" />}
                />
              )}
            </div>
          )
        }
      />

      {/* Shared Live Progress Banner while Active */}
      {isActive && (
        <LiveProgressBanner status={status} streamMode={streamMode} />
      )}

      {status.ephemeral && (
        <AlertBanner tone="warn" title={t("零存留临时报告")}>
          {t(
            "此报告未写入数据库，仅在内存中临时保留，且未留存原始节点快照（不支持导出节点配置）。建议及时下载 PNG 或导出 CSV。"
          )}
        </AlertBanner>
      )}

      {canReviewDiagnostic && viewMode !== "diagnostic" && (
        <div className="diag-card flex flex-wrap items-center justify-between gap-2 rounded-xl px-4 py-3 text-sm">
          <span className="min-w-0 flex-1 basis-56 text-[var(--ink-2)]">
            {t("请在诊断视图中核对当前分段、目标和开销，再开始重新诊断。")}
          </span>
          <button
            type="button"
            onClick={reviewDiagnostic}
            className="btn-secondary rounded-lg px-3 py-1.5 text-xs font-semibold text-[var(--brand-ink)]"
          >
            {t("重新诊断")}
          </button>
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

      {/* Compact 1-Row KPI Summary Strip (shown on non-diagnostic overview tabs) */}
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
          pending={kpiPending}
          speedUnit={speedUnit}
          colorScales={colorScales}
        />
      )}

      {/* Report Insights Panel: Top Recommended Nodes & Clickable Distributions */}
      {viewMode !== "diagnostic" &&
        viewMode !== "png" &&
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
              if (next && viewMode !== "table") {
                handleViewModeChange("table");
              }
            }}
            onSelectNode={setDrawerNodeId}
          />
        )}

      {/* View Switcher + Multi-backend Selector */}
      <div className="flex flex-wrap items-center justify-between gap-2.5">
        <div className="max-w-full overflow-x-auto">
          <SegmentedControl<ReportViewMode>
            ariaLabel={t("报告视图切换")}
            value={viewMode}
            onChange={handleViewModeChange}
            options={viewOptions}
          />
        </div>

        {/* Multi-backend switcher for single-backend table, unlock matrix & topology modes */}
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

      {/* Loading / Error / Empty states for data views */}
      {viewMode !== "png" && !hasMatchingResult && !resultError && (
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

      {viewMode !== "png" &&
        !kpiPending &&
        resultError &&
        !hasMatchingResult && (
          <AlertBanner
            tone="bad"
            title={t("无法加载节点明细")}
            actions={
              <button
                type="button"
                onClick={() => setResultReloadTick((n) => n + 1)}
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

      {viewMode !== "png" && hasMatchingResult && rows.length === 0 && (
        <EmptyState
          icon={<TableIcon className="h-5 w-5" />}
          title={t("暂无节点明细")}
          description={t("本次任务未产生可展示的节点检测结果。")}
        />
      )}

      {/* Mode 0: First-Class Primary Diagnostic Workspace */}
      {viewMode === "diagnostic" &&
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
            privateView={canExportNodes && !pngMaskIP}
            bgpGroup={status.group_id ?? ""}
            isActive={isActive}
            reviewExpanded={reviewPanelOpen}
            onToggleReview={setReviewPanelOpen}
            onOpenNodeDrawer={setDrawerNodeId}
            renderDiagnosticAction={
              canExportNodes && !status.ephemeral && result
                ? (nodeId) => (
                    <NodeDiagnosticLaunch
                      key={nodeId}
                      task={taskId}
                      node={nodeId}
                      initialMode={diagnosticMode || status.diagnostic_mode}
                      group={Boolean(status.group_id)}
                      items={result.selected_items ?? []}
                      params={result.diagnostic_params}
                      refresh={refreshDiagnosticHosts}
                      backends={diagnosticBackends(
                        result.backends,
                        diagnosticHosts
                      )}
                    />
                  )
                : undefined
            }
          />
        )}

      {/* Mode 1: Precision Node Details Table / Card / Grouped View with Multi-Select */}
      {viewMode === "table" && hasMatchingResult && result && rows.length > 0 && (
        <NodeResultsTable
          drawerOpen={Boolean(drawerRow)}
          mode="table"
          listKey={JSON.stringify([
            taskKey,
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
          onClearFacet={activeFacet ? () => setActiveFacet(null) : undefined}
          selectable
          selectedNodeIds={selectedNodeIds}
          onToggleSelectNode={handleToggleSelectNode}
          onToggleSelectAll={handleToggleSelectAll}
          onClearSelection={() => setSelectedNodeIds(new Set())}
          onCopySelectedLinks={
            canExportNodes ? handleCopySelectedLinks : undefined
          }
          onExportSelected={
            canExportNodes
              ? (ids) => {
                  setExportInitialNodeIds(ids);
                  setExportModalOpen(true);
                }
              : undefined
          }
          onRetestSelected={
            canRetestSubset
              ? (ids) => {
                  void retest(false, ids);
                }
              : undefined
          }
          onCopyNodeLink={
            canExportNodes
              ? (nid) => {
                  void handleCopySingleNodeLink(nid);
                }
              : undefined
          }
          onShowNodeQr={
            canExportNodes
              ? (nid) => {
                  void handleShowSingleNodeQr(nid);
                }
              : undefined
          }
          onRetestSingleNode={
            canRetestSubset
              ? (nid) => {
                  void retest(false, [nid]);
                }
              : undefined
          }
          retestingBatch={retesting}
          counts={{
            all: rows.length,
            healthy: kpis.healthy,
            issues: kpis.issues,
          }}
        />
      )}

      {/* Mode 1B: High-Density Streaming & AI Unlock Matrix View */}
      {viewMode === "unlocks" &&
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
            listKey={`${taskKey}:${activeBackend}:unlocks`}
          />
        )}

      {/* Mode 2: Multi-Backend Side-by-Side Comparison (Desktop + Mobile Cards) */}
      {viewMode === "compare" &&
        hasMatchingResult &&
        result &&
        hasMultiBackend &&
        rows.length > 0 && (
          <NodeResultsTable
            drawerOpen={Boolean(drawerRow)}
            mode="compare"
            listKey={JSON.stringify([
              taskKey,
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

      {/* Mode 3: Full-Focus Interactive Entry -> Exit SVG Topology Flow */}
      {viewMode === "topology" &&
        hasMatchingResult &&
        result &&
        hasTopology && (
          <TopologyFlowView
            flow={topologyFlow}
            listKey={`${taskKey}:${activeBackend}:tab`}
            onSelectNode={setDrawerNodeId}
          />
        )}

      {/* Mode 4: WYSIWYG PNG Studio */}
      {viewMode === "png" && isTerminal && (
        <PngStudioPanel
          pngUrl={pngUrl}
          previewSrc={pngPreview.previewSrc}
          title={titleText}
          downloadName={`shione-report-${reportNumber || taskId}${totalPngPages > 1 ? `-p${effectivePngPage}` : ""}.png`}
          pngLoading={editingPng || pngPreview.loading}
          pngError={pngPreview.error}
          onRetryPng={() => setPngRetryTick((n) => n + 1)}
          copyingPng={copyingPng}
          onCopyPng={copyPngImage}
          onOpenLightbox={() => setLightboxOpen(true)}
          pngTheme={pngTheme}
          onPngThemeChange={(v) => {
            setPngTheme(v);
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
            (result?.node_order?.length || status.progress?.nodes_total || 0) === 1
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
          onSavePrefs={saveReportPrefs}
          savingPrefs={savingPrefs}
        />
      )}

      {/* Wide Shared Single-Node Diagnostic Drawer */}
      <NodeDiagnosticDrawer
        reviewDiagnostic={canReviewDiagnostic}
        privateView={canExportNodes && !pngMaskIP}
        bgpGroup={status.group_id ?? ""}
        diagnosticAction={canExportNodes && !status.ephemeral && drawerRow && result ? (
          <NodeDiagnosticLaunch key={drawerRow.nodeId} task={taskId} node={drawerRow.nodeId}
            initialMode={diagnosticMode || status.diagnostic_mode}
            group={Boolean(status.group_id)} items={result.selected_items ?? []}
            params={result.diagnostic_params}
            refresh={refreshDiagnosticHosts}
            backends={diagnosticBackends(result.backends, diagnosticHosts)} />
        ) : undefined}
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
        onCopyNodeLink={canExportNodes ? handleCopySingleNodeLink : undefined}
        onShowNodeQr={canExportNodes ? handleShowSingleNodeQr : undefined}
        onRetestNode={
          canRetestSubset
            ? (nid) => {
                void retest(false, [nid]);
              }
            : undefined
        }
        nodeActionBusy={nodeActionBusy}
      />

      {/* Initiator-only Filtered Node Export Modal */}
      {canExportNodes && result && (
        <ExportNodesModal
          open={exportModalOpen}
          onClose={() => {
            setExportModalOpen(false);
            setExportInitialNodeIds(undefined);
          }}
          taskId={taskId}
          result={result}
          initialSearch={search}
          initialStatus={rowFilter}
          initialBackendId={activeBackend}
          initialNodeIds={exportInitialNodeIds}
          itemLabels={itemMeta}
        />
      )}

      {/* Initiator-only Single-Node Offline QR Code Modal */}
      {canExportNodes && (
        <QrCodeModal
          open={singleQrState.open}
          onClose={() =>
            setSingleQrState((prev) => ({ ...prev, open: false }))
          }
          value={singleQrState.link}
          nodeName={singleQrState.nodeName}
          headerSlot={
            <div className="flex items-center justify-between gap-2">
              <span className="text-xs font-medium text-[var(--ink-2)]">
                {t("二维码节点命名")}
              </span>
              <div className="flex items-center gap-1.5">
                {singleQrState.loading && (
                  <Loader2 className="h-3.5 w-3.5 animate-spin text-[var(--brand)]" />
                )}
                <SegmentedControl<"original" | "with_metrics">
                  size="sm"
                  ariaLabel={t("二维码节点命名")}
                  value={singleQrState.naming}
                  onChange={async (nextNaming) => {
                    if (
                      nextNaming === singleQrState.naming ||
                      singleQrState.loading ||
                      !singleQrState.nodeId
                    ) {
                      return;
                    }
                    setSingleQrState((prev) => ({
                      ...prev,
                      naming: nextNaming,
                      loading: true,
                    }));
                    try {
                      const { link } = await fetchSingleNodeQrLink(
                        singleQrState.nodeId,
                        nextNaming
                      );
                      setSingleQrState((prev) => ({
                        ...prev,
                        link: link || prev.link,
                        loading: false,
                      }));
                    } catch (e) {
                      setSingleQrState((prev) => ({
                        ...prev,
                        loading: false,
                      }));
                      toast(
                        e instanceof Error ? e.message : t("更新二维码失败"),
                        "error"
                      );
                    }
                  }}
                  options={[
                    { value: "original", label: t("原名") },
                    { value: "with_metrics", label: t("附加实测") },
                  ]}
                />
              </div>
            </div>
          }
        />
      )}

      {/* Initiator / Admin Read-Only Share Modal */}
      {canManageShares && (
        <TaskShareModal
          open={shareModalOpen}
          onClose={() => setShareModalOpen(false)}
          taskId={taskId}
          taskTitle={titleText}
        />
      )}

      {/* Historical Task Compare Picker Modal */}
      <Modal
        open={comparePickerOpen}
        onClose={() => setComparePickerOpen(false)}
        title={t("选择要对比的历史任务")}
        subtitle={t("将以所选历史任务作为基准 A，与当前任务 B 进行同屏差值对比。")}
        size="md"
      >
        {compareLoading ? (
          <div className="flex items-center justify-center gap-2 py-8 text-xs text-[var(--muted)]">
            <Loader2 className="h-4 w-4 animate-spin" />
            {t("正在加载历史任务…")}
          </div>
        ) : compareCandidates.length === 0 ? (
          <div className="py-6 text-center text-xs text-[var(--muted)]">
            {t("当前空间暂无其他已完成的历史任务可供对比。")}
          </div>
        ) : (
          <div className="max-h-72 divide-y divide-[var(--line)] overflow-y-auto rounded-xl border border-[var(--line)]">
            {compareCandidates.slice(0, 25).map((item) => (
              <button
                key={item.task_id}
                type="button"
                onClick={() => {
                  setComparePickerOpen(false);
                  navigateTo(
                    `compare?a=${encodeURIComponent(item.task_id)}&b=${encodeURIComponent(taskId)}`
                  );
                }}
                className="flex w-full items-center justify-between gap-3 px-4 py-3 text-left text-xs transition-colors hover:bg-[var(--surface-2)]/50"
              >
                <div className="min-w-0 flex-1">
                  <div className="truncate font-semibold text-[var(--ink)]">
                    {item.title ||
                      item.source_label ||
                      (item.report_number
                        ? `${t("检测报告")} #${item.report_number}`
                        : item.task_id)}
                  </div>
                  <div className="mt-0.5 text-[11px] text-[var(--muted)] tabular-nums">
                    {formatDateTime(item.created_at)}
                    {item.progress?.nodes_total
                      ? ` · ${item.progress.nodes_total} ${t("个代理节点")}`
                      : ""}
                  </div>
                </div>
                <Badge tone={statusTone(item.state)}>
                  {statusLabel(item.state)}
                </Badge>
              </button>
            ))}
          </div>
        )}
      </Modal>

      {/* Shared Fullscreen PNG Lightbox */}
      <PngLightbox
        open={lightboxOpen && !pendingPng && Boolean(pngPreview.previewSrc)}
        src={pngPreview.previewSrc || pngUrl}
        alt={titleText}
        title={titleText}
        downloadName={`shione-report-${reportNumber || taskId}${totalPngPages > 1 ? `-p${effectivePngPage}` : ""}.png`}
        onClose={() => setLightboxOpen(false)}
        onCopy={copyPngImage}
        copying={copyingPng}
      />
    </div>
  );
}
