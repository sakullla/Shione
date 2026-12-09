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
import { navigateTo } from "@/lib/router";
import { computeColumnPeaks } from "@/components/NodeMetricBadges";
import { ExportNodesModal } from "@/components/ExportNodesModal";
import { PngLightbox } from "@/components/PngLightbox";
import {
  LiveProgressBanner,
  NodeDiagnosticDrawer,
  NodeResultsTable,
  PngStudioPanel,
  TopologyFlowView,
} from "@/components/report";
import {
  AlertBanner,
  Badge,
  Card,
  DropdownMenu,
  EmptyState,
  PageHeader,
  SegmentedControl,
  Skeleton,
  type DropdownMenuItem,
} from "@/components/ui";
import type {
  ReportPreferences,
  TaskResult,
  TaskStatus,
  UserPreferences,
} from "@/types/api";

type ReportViewMode = "table" | "compare" | "topology" | "png";

export function TaskDetailPage({ taskKey }: { taskKey: string }) {
  const { theme, lang } = useApp();
  const { toast, confirm } = useToast();

  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [taskId, setTaskId] = useState("");
  const [reportNumber, setReportNumber] = useState<number>(0);
  const [status, setStatus] = useState<TaskStatus | null>(null);
  const [result, setResult] = useState<TaskResult | null>(null);
  const [resultLoading, setResultLoading] = useState(false);
  const [resultError, setResultError] = useState("");
  const [resultReloadTick, setResultReloadTick] = useState(0);
  const loadReqRef = useRef(0);
  const [canceling, setCanceling] = useState(false);
  const [retesting, setRetesting] = useState(false);

  // Report view state (preserved across live updates & terminal transition)
  const [viewMode, setViewMode] = useState<ReportViewMode>("table");
  const [compareMetric, setCompareMetric] = useState<CompareMetric>("overview");
  const [search, setSearch] = useState("");
  const [rowFilter, setRowFilter] = useState<ReportRowFilter>("all");
  const [sortCol, setSortCol] = useState<string>("original");
  const [sortDir, setSortDir] = useState<ReportSortDir>("asc");
  const [activeBackendTab, setActiveBackendTab] = useState<string>("");
  const [drawerNodeId, setDrawerNodeId] = useState<string | null>(null);
  const [exportModalOpen, setExportModalOpen] = useState(false);

  // PNG Studio state
  const [pngTheme, setPngTheme] = useState<string>(theme);
  const [pngScale, setPngScale] = useState<number>(2);
  const [pngSortBy, setPngSortBy] = useState<string>("");
  const [pngMaskIP, setPngMaskIP] = useState<boolean>(false);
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
  const [pngLoading, setPngLoading] = useState(false);
  const [pngError, setPngError] = useState(false);
  const [pngRetryTick, setPngRetryTick] = useState(0);
  const [copyingPng, setCopyingPng] = useState(false);
  const [lightboxOpen, setLightboxOpen] = useState(false);
  const [savingPrefs, setSavingPrefs] = useState(false);
  const [userPrefs, setUserPrefs] = useState<UserPreferences | null>(null);

  // Debounce free-text PNG inputs by 350ms
  useEffect(() => {
    const timer = window.setTimeout(() => {
      setDebouncedPngText((prev) => {
        const next = {
          title: pngTitle.trim(),
          brand: pngBrand.trim(),
          footer: pngFooter.trim(),
        };
        if (
          prev.title === next.title &&
          prev.brand === next.brand &&
          prev.footer === next.footer
        ) {
          return prev;
        }
        return next;
      });
    }, 350);
    return () => window.clearTimeout(timer);
  }, [pngTitle, pngBrand, pngFooter]);

  const loadInitial = useCallback(async () => {
    const reqId = ++loadReqRef.current;
    setLoading(true);
    setError("");
    setTaskId("");
    setReportNumber(0);
    setStatus(null);
    setResult(null);
    setResultError("");
    setResultLoading(false);
    setActiveBackendTab("");
    setDrawerNodeId(null);
    setViewMode("table");
    setExportModalOpen(false);

    try {
      const resolved = await api<{ number: number; resource: TaskStatus }>(
        `/v1/workspace/task/${encodeURIComponent(taskKey)}`
      );
      if (reqId !== loadReqRef.current) return;
      const st = resolved.resource;
      setTaskId(st.task_id);
      setReportNumber(resolved.number || st.report_number || 0);
      setStatus(st);

      try {
        const prefs = await api<UserPreferences>("/v1/preferences");
        if (reqId !== loadReqRef.current) return;
        setUserPrefs(prefs);
        const rp = prefs.report_prefs || {};
        if (rp.theme) setPngTheme(rp.theme);
        if (rp.scale) setPngScale(rp.scale);
        if (rp.sort_by) setPngSortBy(rp.sort_by);
        if (typeof rp.mask_ip === "boolean") setPngMaskIP(rp.mask_ip);
        if (rp.title) setPngTitle(rp.title);
        if (rp.brand) setPngBrand(rp.brand);
        if (rp.footer) setPngFooter(rp.footer);
        if (typeof rp.page_size === "number" && rp.page_size >= 0) {
          setPngPageSize(rp.page_size);
        }
        setDebouncedPngText({
          title: (rp.title || "").trim(),
          brand: (rp.brand || "").trim(),
          footer: (rp.footer || "").trim(),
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

  // Live streaming polling during active states
  useEffect(() => {
    if (!taskId || !isActive) return;
    let timer = 0;
    let stopped = false;

    const poll = async () => {
      if (stopped || document.hidden) return;
      try {
        const [freshStatus, freshResult] = await Promise.all([
          api<TaskStatus>(`/v1/tasks/${encodeURIComponent(taskId)}`),
          api<TaskResult>(`/v1/tasks/${encodeURIComponent(taskId)}/result`).catch(
            () => null
          ),
        ]);
        if (stopped) return;
        setStatus(freshStatus);
        if (freshResult && freshResult.task_id === taskId) {
          setResult(freshResult);
          setResultError("");
          if (freshResult.backends?.length) {
            setActiveBackendTab((prev) =>
              prev && freshResult.backends.includes(prev)
                ? prev
                : freshResult.backends[0]
            );
          }
        }
        if (isTerminalState(freshStatus.state)) {
          return;
        }
      } catch {
        // Keep rendered rows on transient errors
      }
      if (!stopped) {
        timer = window.setTimeout(poll, 1500);
      }
    };

    poll();
    const onVis = () => {
      if (!document.hidden && !stopped) {
        window.clearTimeout(timer);
        poll();
      }
    };
    document.addEventListener("visibilitychange", onVis);
    return () => {
      stopped = true;
      window.clearTimeout(timer);
      document.removeEventListener("visibilitychange", onVis);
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
      setStatus(updated);
      toast(t("已发送取消请求。"), "info");
    } catch (e) {
      toast(e instanceof Error ? e.message : t("取消失败"), "error");
    } finally {
      setCanceling(false);
    }
  }

  async function retest(failedOnly: boolean) {
    if (!taskId) return;
    setRetesting(true);
    try {
      const created = await apiPost<{ task_id: string }>(
        `/v1/tasks/${encodeURIComponent(taskId)}/retest`,
        { failed_only: failedOnly }
      );
      toast(
        failedOnly ? t("已发起失败节点复测。") : t("已重新发起测试。"),
        "ok"
      );
      navigateTo(`task/${encodeURIComponent(created.task_id)}`);
    } catch (e) {
      toast(e instanceof Error ? e.message : t("复测失败"), "error");
    } finally {
      setRetesting(false);
    }
  }

  const itemMeta = useMemo(() => {
    const map = new Map<string, string>();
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

  const displayedRows = useMemo(
    () => filterAndSortReportRows(rows, { search, rowFilter, sortCol, sortDir }),
    [rows, search, rowFilter, sortCol, sortDir]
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

  useEffect(() => {
    if (viewMode === "compare" && !hasMultiBackend) setViewMode("table");
    if (viewMode === "topology" && !hasTopology) setViewMode("table");
  }, [viewMode, hasMultiBackend, hasTopology]);

  const totalPngPages = useMemo(() => {
    if (pngViewMode === "topology" || pngPageSize <= 0) return 1;
    const count =
      result?.node_order?.length || status?.progress?.nodes_total || 0;
    if (count <= pngPageSize) return 1;
    return Math.max(1, Math.ceil(count / pngPageSize));
  }, [
    pngViewMode,
    pngPageSize,
    result?.node_order?.length,
    status?.progress?.nodes_total,
  ]);

  const effectivePngPage = Math.max(1, Math.min(pngPage, totalPngPages));

  useEffect(() => {
    setPngPage((p) => (p > totalPngPages ? totalPngPages : p < 1 ? 1 : p));
  }, [totalPngPages]);

  const pngUrl = useMemo(() => {
    if (!taskId) return "";
    const base = reportNumber
      ? `/v1/reports/${reportNumber}/image.png`
      : `/v1/tasks/${encodeURIComponent(taskId)}/report.png`;
    const params = new URLSearchParams();
    params.set("theme", pngTheme);
    params.set("scale", String(pngScale));
    params.set("lang", lang);
    params.set("mask_ip", String(pngMaskIP));
    params.set("hide_columns", pngHideCols.join(","));
    if (pngViewMode === "topology") {
      params.set("view", "topology");
    } else if (pngPageSize > 0) {
      params.set("page", String(effectivePngPage));
      params.set("page_size", String(pngPageSize));
    }
    if (pngSortBy) params.set("sort_by", pngSortBy);
    if (debouncedPngText.title) params.set("title", debouncedPngText.title);
    if (debouncedPngText.brand) params.set("brand", debouncedPngText.brand);
    if (debouncedPngText.footer) params.set("footer", debouncedPngText.footer);
    if (pngRetryTick > 0) params.set("_r", String(pngRetryTick));
    return `${base}?${params.toString()}`;
  }, [
    taskId,
    reportNumber,
    pngTheme,
    pngScale,
    lang,
    pngMaskIP,
    pngHideCols,
    pngViewMode,
    pngPageSize,
    effectivePngPage,
    pngSortBy,
    debouncedPngText,
    pngRetryTick,
  ]);

  useEffect(() => {
    if (viewMode === "png" && pngUrl) {
      setPngLoading(true);
      setPngError(false);
    }
  }, [viewMode, pngUrl]);

  async function copyPngImage() {
    if (!pngUrl || copyingPng) return;
    if (
      !navigator.clipboard?.write ||
      typeof ClipboardItem === "undefined"
    ) {
      toast(t("当前浏览器不支持直接复制图片，请点击「下载 PNG」。"), "warn");
      return;
    }
    setCopyingPng(true);
    try {
      const resp = await fetch(pngUrl, {
        credentials: "same-origin",
        cache: "no-store",
      });
      if (!resp.ok) throw new Error(t("获取报告图片失败。"));
      const blob = await resp.blob();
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
      const rp: ReportPreferences = {
        scale: pngScale,
        theme: pngTheme,
        title: pngTitle.trim(),
        brand: pngBrand.trim(),
        footer: pngFooter.trim(),
        sort_by: pngSortBy,
        mask_ip: pngMaskIP,
        hide_columns: pngHideCols,
        page_size: pngPageSize,
      };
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
  const drawerRow = drawerNodeId
    ? rows.find((r) => r.nodeId === drawerNodeId) || null
    : null;

  // Build shared DropdownMenu items for secondary header actions
  const moreMenuItems: DropdownMenuItem[] = [
    {
      id: "copy-png",
      label: t("复制 PNG"),
      icon: copyingPng ? (
        <Loader2 className="h-3.5 w-3.5 animate-spin" />
      ) : (
        <Copy className="h-3.5 w-3.5" />
      ),
      disabled: copyingPng,
      onSelect: () => {
        void copyPngImage();
      },
    },
    ...(result
      ? [
          {
            id: "copy-summary",
            label: t("复制摘要"),
            icon: <Copy className="h-3.5 w-3.5" />,
            onSelect: async () => {
              const ok = await copyText(buildTextSummary(result, reportNumber));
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
                buildCSV(result),
                "text/csv;charset=utf-8"
              );
            },
          },
        ]
      : []),
    ...(!status.ephemeral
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
    {
      value: "table",
      label: t("节点明细"),
      icon: <TableIcon className="h-3.5 w-3.5" />,
    },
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
            label: t("PNG 预览与导出"),
            icon: <ImageIcon className="h-3.5 w-3.5" />,
          },
        ]
      : []),
  ];

  return (
    <div className="space-y-4 sm:space-y-5">
      <PageHeader
        backHref="#history"
        backLabel={t("返回历史")}
        title={
          <span className="inline-flex flex-wrap items-center gap-2">
            <span>{titleText}</span>
            <Badge tone={statusTone(status.state)}>
              {statusLabel(status.state)}
            </Badge>
            {isActive && (
              <Badge tone="info">
                <Activity className="h-3 w-3 animate-pulse" />
                {t("检测中（实时）")}
              </Badge>
            )}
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
              className="btn-danger inline-flex items-center gap-1.5 rounded-lg px-3.5 py-2 text-xs font-semibold"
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
              {canExportNodes && (
                <button
                  type="button"
                  onClick={() => setExportModalOpen(true)}
                  className="btn-secondary inline-flex items-center gap-1.5 rounded-lg border-[var(--brand-line)] bg-[var(--brand-soft)]/50 px-3 py-2 text-xs font-semibold text-[var(--brand-ink)] hover:bg-[var(--brand-soft)]"
                >
                  <PackageOpen className="h-3.5 w-3.5" />
                  {t("导出可用节点")}
                </button>
              )}

              {viewMode !== "png" && (
                <a
                  href={pngUrl}
                  download={`shione-report-${reportNumber || taskId}.png`}
                  className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-3.5 py-2 text-xs font-semibold"
                >
                  <Download className="h-3.5 w-3.5" />
                  {t("下载 PNG")}
                </a>
              )}

              <DropdownMenu
                ariaLabel={t("更多操作")}
                align="right"
                minWidth={196}
                items={moreMenuItems}
                triggerClassName="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3 py-2 text-xs font-medium"
                trigger={
                  <>
                    <MoreHorizontal className="h-4 w-4" />
                    <span>{t("更多操作")}</span>
                  </>
                }
              />
            </div>
          )
        }
      />

      {/* Shared Live Progress Banner while Active */}
      {isActive && <LiveProgressBanner status={status} />}

      {status.ephemeral && (
        <AlertBanner tone="warn" title={t("零存留临时报告")}>
          {t(
            "此报告未写入数据库，仅在内存中临时保留，且未留存原始节点快照（不支持导出节点配置）。建议及时下载 PNG 或导出 CSV。"
          )}
        </AlertBanner>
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

      {/* Bento Core Insight Strip */}
      <div
        className={`grid grid-cols-2 gap-3 ${
          kpis.hasServiceItems
            ? "sm:grid-cols-3 lg:grid-cols-5"
            : "sm:grid-cols-4"
        }`}
      >
        {/* Availability Rate */}
        <div className="card-surface rounded-xl px-3.5 py-3 sm:px-4">
          <div className="flex items-center justify-between gap-1 text-[11px] font-medium text-[var(--muted)]">
            <span>{t("可用率")}</span>
            {isActive && (
              <span className="text-[10px] font-semibold text-[var(--info)]">
                {t("实时")}
              </span>
            )}
          </div>
          {kpiPending ? (
            <div className="skeleton-box mt-2 h-6 w-20 rounded-md" />
          ) : (
            <>
              <div className="mt-1.5 flex items-baseline gap-2 tabular-nums">
                <span className="text-xl font-semibold tracking-tight text-[var(--ink)]">
                  {kpis.rate !== null ? `${kpis.rate}%` : "—"}
                </span>
                <span className="text-xs text-[var(--muted)]">
                  {kpis.healthy}/{kpis.evaluated}
                </span>
              </div>
              {kpis.rate !== null && (
                <div className="mt-2 h-1 w-full overflow-hidden rounded-full bg-[var(--surface-2)]">
                  <div
                    className="h-full rounded-full transition-[width] duration-300"
                    style={{
                      width: `${kpis.rate}%`,
                      background:
                        kpis.rate >= 80
                          ? "var(--ok)"
                          : kpis.rate >= 50
                            ? "var(--warn)"
                            : "var(--bad)",
                    }}
                  />
                </div>
              )}
            </>
          )}
        </div>

        {/* Healthy / Issue Nodes */}
        <div className="card-surface rounded-xl px-3.5 py-3 sm:px-4">
          <div className="flex items-center justify-between gap-1 text-[11px] font-medium text-[var(--muted)]">
            <span>{t("正常 / 异常节点")}</span>
            {isActive && (
              <span className="text-[10px] font-semibold text-[var(--info)]">
                {t("实时")}
              </span>
            )}
          </div>
          {kpiPending ? (
            <div className="skeleton-box mt-2 h-6 w-16 rounded-md" />
          ) : (
            <div className="mt-1.5 flex items-baseline gap-1.5 tabular-nums">
              <span className="text-xl font-semibold tracking-tight text-[var(--ok)]">
                {kpis.healthy}
              </span>
              <span className="text-sm text-[var(--muted)]">/</span>
              <span className="text-xl font-semibold tracking-tight text-[var(--bad)]">
                {kpis.issues}
              </span>
            </div>
          )}
        </div>

        {/* Lowest Latency */}
        <div className="card-surface rounded-xl px-3.5 py-3 sm:px-4">
          <div className="text-[11px] font-medium text-[var(--muted)]">
            {t("最低延迟")}
          </div>
          {kpiPending ? (
            <div className="skeleton-box mt-2 h-6 w-16 rounded-md" />
          ) : (
            <div className="mt-1.5 text-xl font-semibold tracking-tight tabular-nums text-[var(--ink)]">
              {kpis.fastestMs !== null ? `${kpis.fastestMs} ms` : "—"}
            </div>
          )}
        </div>

        {/* Peak Download */}
        <div className="card-surface rounded-xl px-3.5 py-3 sm:px-4">
          <div className="text-[11px] font-medium text-[var(--muted)]">
            {t("峰值下载")}
          </div>
          {kpiPending ? (
            <div className="skeleton-box mt-2 h-6 w-20 rounded-md" />
          ) : (
            <div className="mt-1.5 text-xl font-semibold tracking-tight tabular-nums text-[var(--ink)]">
              {kpis.peakMbps > 0 ? `${kpis.peakMbps.toFixed(1)} Mbps` : "—"}
            </div>
          )}
        </div>

        {/* Unlock Overview (shown when service unlock items are included) */}
        {kpis.hasServiceItems && (
          <div className="card-surface col-span-2 rounded-xl px-3.5 py-3 sm:col-span-1 sm:px-4">
            <div className="text-[11px] font-medium text-[var(--muted)]">
              {t("解锁命中")}
            </div>
            {kpiPending ? (
              <div className="skeleton-box mt-2 h-6 w-20 rounded-md" />
            ) : (
              <>
                <div className="mt-1.5 flex items-baseline gap-1.5 tabular-nums">
                  <span className="text-xl font-semibold tracking-tight text-[var(--brand-ink)]">
                    {kpis.totalUnlocks}
                  </span>
                  <span className="text-[11px] text-[var(--muted)]">
                    {t("{0} 节点解锁", kpis.unlockedNodes)}
                  </span>
                </div>
              </>
            )}
          </div>
        )}
      </div>

      {/* View Switcher + Multi-backend Selector */}
      <div className="flex flex-wrap items-center justify-between gap-2.5">
        <div className="max-w-full overflow-x-auto">
          <SegmentedControl<ReportViewMode>
            ariaLabel={t("报告视图切换")}
            value={viewMode}
            onChange={(next) => {
              setViewMode(next);
              if (next === "png") setPngLoading(true);
            }}
            options={viewOptions}
          />
        </div>

        {/* Multi-backend switcher for single-backend table & topology modes */}
        {(viewMode === "table" || viewMode === "topology") &&
          (result?.backends?.length || 0) > 1 && (
            <div className="flex flex-wrap items-center gap-1.5">
              {result!.backends.map((bid) => (
                <button
                  key={bid}
                  type="button"
                  onClick={() => setActiveBackendTab(bid)}
                  className={`rounded-lg border px-2.5 py-1 text-xs font-medium transition-colors ${
                    activeBackend === bid
                      ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                      : "border-[var(--line)] bg-[var(--surface)] text-[var(--muted)] hover:text-[var(--ink)]"
                  }`}
                >
                  {result!.backend_names?.[bid] || bid}
                </button>
              ))}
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

      {/* Mode 1: Precision Node Details Table (topology decoupled to dedicated tab) */}
      {viewMode === "table" && hasMatchingResult && result && rows.length > 0 && (
        <NodeResultsTable
          mode="table"
          listKey={JSON.stringify([
            taskKey,
            activeBackend,
            search,
            rowFilter,
            sortCol,
            sortDir,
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
          counts={{
            all: rows.length,
            healthy: kpis.healthy,
            issues: kpis.issues,
          }}
        />
      )}

      {/* Mode 2: Multi-Backend Side-by-Side Comparison (Desktop + Mobile Cards) */}
      {viewMode === "compare" &&
        hasMatchingResult &&
        result &&
        hasMultiBackend &&
        rows.length > 0 && (
          <NodeResultsTable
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
          title={titleText}
          downloadName={`shione-report-${reportNumber || taskId}${totalPngPages > 1 ? `-p${effectivePngPage}` : ""}.png`}
          pngLoading={pngLoading}
          pngError={pngError}
          onImageLoad={() => {
            setPngLoading(false);
            setPngError(false);
          }}
          onImageError={() => {
            setPngLoading(false);
            setPngError(true);
          }}
          onRetryPng={() => {
            setPngError(false);
            setPngLoading(true);
            setPngRetryTick((n) => n + 1);
          }}
          copyingPng={copyingPng}
          onCopyPng={copyPngImage}
          onOpenLightbox={() => setLightboxOpen(true)}
          pngTheme={pngTheme}
          onPngThemeChange={(v) => {
            setPngTheme(v);
            setPngPage(1);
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
          onPngMaskIPChange={(v) => {
            setPngMaskIP(v);
            setPngLoading(true);
          }}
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
            setPngLoading(true);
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
      />

      {/* Initiator-only Filtered Node Export Modal */}
      {canExportNodes && result && (
        <ExportNodesModal
          open={exportModalOpen}
          onClose={() => setExportModalOpen(false)}
          taskId={taskId}
          result={result}
          initialSearch={search}
          initialStatus={rowFilter}
          initialBackendId={activeBackend}
          itemLabels={itemMeta}
        />
      )}

      {/* Shared Fullscreen PNG Lightbox */}
      <PngLightbox
        open={lightboxOpen}
        src={pngUrl}
        alt={titleText}
        title={titleText}
        downloadName={`shione-report-${reportNumber || taskId}.png`}
        onClose={() => setLightboxOpen(false)}
        onCopy={copyPngImage}
        copying={copyingPng}
      />
    </div>
  );
}
