import { PagedList } from "@/components/PagedList";
import { SpeedChart } from "@/components/SpeedChart";
import { ExportNodesModal } from "@/components/ExportNodesModal";
import { ReportThemePicker } from "@/components/ReportThemePicker";
import { PngLightbox } from "@/components/PngLightbox";
import {
  computeColumnPeaks,
  MetricCellView,
} from "@/components/NodeMetricBadges";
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
  Activity,
  AlertTriangle,
  Award,
  ChevronRight,
  Columns3,
  Copy,
  Download,
  FileSpreadsheet,
  Image as ImageIcon,
  Layers,
  Loader2,
  Maximize2,
  MoreHorizontal,
  PackageOpen,
  RefreshCw,
  RotateCcw,
  Save,
  Search,
  StopCircle,
  Table as TableIcon,
  X,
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
  failureOwnerLabel,
  formatBytes,
  formatDateTime,
  formatElapsed,
  formatIPType,
  formatMetricCell,
  isTerminalState,
  readableReason,
  statusLabel,
  statusTone,
} from "@/lib/format";
import {
  buildMultiBackendComparison,
  filterAndSortCompareRows,
  type CompareCell,
  type CompareMetric,
} from "@/lib/multiBackendCompare";
import { navigateTo } from "@/lib/router";
import {
  AlertBanner,
  Badge,
  Card,
  EmptyState,
  PageHeader,
  Select,
  Skeleton,
  Toggle,
} from "@/components/ui";
import type {
  Measurement,
  NetworkInfo,
  ReportPreferences,
  TaskResult,
  TaskStatus,
  UserPreferences,
} from "@/types/api";

const HIDEABLE_COLUMNS = [
  { id: "protocol", label: "协议" },
  { id: "entrance", label: "入口" },
  { id: "exit", label: "出口" },
];

const COMPARE_METRICS: { id: CompareMetric; label: string }[] = [
  { id: "overview", label: "综合概览" },
  { id: "latency", label: "延迟" },
  { id: "download", label: "下载速度" },
  { id: "upload", label: "上传速度" },
  { id: "unlocks", label: "解锁数量" },
];

function formatCompactMbps(v: number): string {
  return v >= 100 ? v.toFixed(0) : v.toFixed(1);
}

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
  const [viewMode, setViewMode] = useState<"table" | "compare" | "png">("table");
  const [compareMetric, setCompareMetric] = useState<CompareMetric>("overview");
  const [search, setSearch] = useState("");
  const [rowFilter, setRowFilter] = useState<"all" | "healthy" | "issues">("all");
  const [sortCol, setSortCol] = useState<string>("original");
  const [activeBackendTab, setActiveBackendTab] = useState<string>("");
  const [drawerNodeId, setDrawerNodeId] = useState<string | null>(null);
  const [exportModalOpen, setExportModalOpen] = useState(false);

  // PNG customizer state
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
  const [pngLoading, setPngLoading] = useState(false);
  const [copyingPng, setCopyingPng] = useState(false);
  const [lightboxOpen, setLightboxOpen] = useState(false);
  const [savingPrefs, setSavingPrefs] = useState(false);
  const [userPrefs, setUserPrefs] = useState<UserPreferences | null>(null);
  const [moreMenuOpen, setMoreMenuOpen] = useState(false);
  const moreTriggerRef = useRef<HTMLButtonElement>(null);
  const moreMenuRef = useRef<HTMLDivElement>(null);
  const [moreMenuPos, setMoreMenuPos] = useState<{
    left: number;
    top?: number;
    bottom?: number;
    width: number;
    maxHeight: number;
    placement: "bottom" | "top";
  } | null>(null);

  const updateMoreMenuPos = useCallback(() => {
    const trigger = moreTriggerRef.current;
    if (!trigger) return;
    const rect = trigger.getBoundingClientRect();
    const vw = window.innerWidth;
    const vh = window.innerHeight;
    if (
      (rect.width === 0 && rect.height === 0) ||
      rect.bottom < 0 ||
      rect.top > vh
    ) {
      setMoreMenuOpen(false);
      return;
    }

    const gap = 6;
    const edgePad = 8;
    const width = Math.min(192, Math.max(140, vw - edgePad * 2));
    const left = Math.max(
      edgePad,
      Math.min(rect.right - width, vw - width - edgePad)
    );
    const spaceBelow = Math.max(0, vh - rect.bottom - gap - edgePad);
    const spaceAbove = Math.max(0, rect.top - gap - edgePad);
    const measuredHeight = moreMenuRef.current
      ? Math.min(moreMenuRef.current.scrollHeight + 10, 280)
      : 220;
    const flipTop =
      spaceBelow < Math.min(measuredHeight, 180) && spaceAbove > spaceBelow;

    if (flipTop) {
      setMoreMenuPos({
        left,
        bottom: Math.max(edgePad, vh - rect.top + gap),
        width,
        maxHeight: Math.min(280, Math.max(120, spaceAbove)),
        placement: "top",
      });
    } else {
      setMoreMenuPos({
        left,
        top: Math.max(edgePad, rect.bottom + gap),
        width,
        maxHeight: Math.min(280, Math.max(120, spaceBelow)),
        placement: "bottom",
      });
    }
  }, []);

  // Debounce free-text PNG inputs by 350ms to prevent firing image requests on every keystroke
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

  // Compute portal coordinates for header "more actions" dropdown
  useLayoutEffect(() => {
    if (!moreMenuOpen) {
      setMoreMenuPos(null);
      return;
    }
    updateMoreMenuPos();
    const raf = window.requestAnimationFrame(updateMoreMenuPos);
    return () => window.cancelAnimationFrame(raf);
  }, [moreMenuOpen, updateMoreMenuPos]);

  // Reposition on resize/scroll and close header "more actions" dropdown on outside click or Escape
  useEffect(() => {
    if (!moreMenuOpen) return;
    const onResize = () => updateMoreMenuPos();
    const onScroll = (e: Event) => {
      const target = e.target as Node | null;
      if (target && moreMenuRef.current?.contains(target)) return;
      updateMoreMenuPos();
    };
    const onPointerDown = (e: PointerEvent) => {
      const target = e.target as Node | null;
      if (!target) return;
      if (moreTriggerRef.current?.contains(target)) return;
      if (moreMenuRef.current?.contains(target)) return;
      setMoreMenuOpen(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        setMoreMenuOpen(false);
        moreTriggerRef.current?.focus();
      }
    };
    window.addEventListener("resize", onResize);
    window.addEventListener("scroll", onScroll, true);
    document.addEventListener("pointerdown", onPointerDown);
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("resize", onResize);
      window.removeEventListener("scroll", onScroll, true);
      document.removeEventListener("pointerdown", onPointerDown);
      window.removeEventListener("keydown", onKey);
    };
  }, [moreMenuOpen, updateMoreMenuPos]);

  // Diagnostic drawer Escape key & body scroll lock
  useEffect(() => {
    if (!drawerNodeId) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented) return;
      if (e.key === "Escape") {
        e.preventDefault();
        setDrawerNodeId(null);
      }
    };
    const prevOverflow = document.body.style.overflow;
    window.addEventListener("keydown", onKey);
    document.body.style.overflow = "hidden";
    return () => {
      window.removeEventListener("keydown", onKey);
      document.body.style.overflow = prevOverflow;
    };
  }, [drawerNodeId]);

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
    setMoreMenuOpen(false);

    try {
      const resolved = await api<{ number: number; resource: TaskStatus }>(
        `/v1/workspace/task/${encodeURIComponent(taskKey)}`
      );
      if (reqId !== loadReqRef.current) return;
      const st = resolved.resource;
      setTaskId(st.task_id);
      setReportNumber(resolved.number || st.report_number || 0);
      setStatus(st);

      // Load saved user report preferences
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
        setDebouncedPngText({
          title: (rp.title || "").trim(),
          brand: (rp.brand || "").trim(),
          footer: (rp.footer || "").trim(),
        });
        if (Array.isArray(rp.hide_columns)) setPngHideCols(rp.hide_columns);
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

  // Live streaming polling during active states (fetches both /tasks/{id} and /tasks/{id}/result).
  // Pauses when document.hidden, resumes immediately on visibilitychange, and preserves rendered
  // result + interactive UI state on transient errors.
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
        // Keep existing rendered result on transient network errors and retry on next tick
      }
      if (!stopped) {
        timer = window.setTimeout(poll, 1500);
      }
    };

    // Immediate first fetch for live node rows without waiting 1500ms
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

  // Final reconciliation TaskResult fetch when terminal (auto-retries once; never blanks existing live rows)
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

  // Measurements index for table & KPIs
  const itemMeta = useMemo(() => {
    const map = new Map<string, string>();
    for (const it of result?.selection?.offered || []) {
      map.set(it.id, it.label || it.id);
    }
    return map;
  }, [result]);

  const activeBackend = useMemo(() => {
    if (!result?.backends?.length) return "";
    if (activeBackendTab && result.backends.includes(activeBackendTab))
      return activeBackendTab;
    return result.backends[0];
  }, [result, activeBackendTab]);

  const isActiveBackendRunning = useMemo(() => {
    if (!isActive) return false;
    const st = result?.backend_states?.[activeBackend]?.state;
    if (st) return st === "pending" || st === "running";
    const run = result?.backend_runs?.find((r) => r.backend_id === activeBackend);
    if (run) return run.state === "pending" || run.state === "running";
    return true;
  }, [isActive, result, activeBackend]);

  const hasMultiBackend = (result?.backends?.length || status?.backends?.length || 0) >= 2;
  const canExportNodes = Boolean(
    isTerminal && result && (result.can_export_nodes ?? status?.can_export_nodes)
  );

  // Switch away from compare mode if task has only 1 backend
  useEffect(() => {
    if (viewMode === "compare" && !hasMultiBackend) {
      setViewMode("table");
    }
  }, [viewMode, hasMultiBackend]);

  // Backend notices (e.g. multi-thread downgrade or subscription DNS caveat)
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

  const rows = useMemo(() => {
    if (!result) return [];
    const expectedCount = (result.selected_items || []).length;
    const byNode = new Map<string, Map<string, Measurement>>();
    for (const m of result.measurements || []) {
      if (activeBackend && m.backend_id !== activeBackend) continue;
      if (!byNode.has(m.node_id)) byNode.set(m.node_id, new Map());
      byNode.get(m.node_id)!.set(m.item_id, m);
    }
    return (result.node_order || []).map((nid, idx) => {
      const mMap = byNode.get(nid) || new Map<string, Measurement>();
      const list = Array.from(mMap.values());
      const queued = isActiveBackendRunning && list.length === 0;
      const inProgress =
        isActiveBackendRunning &&
        list.length > 0 &&
        expectedCount > 0 &&
        list.length < expectedCount;
      const hasFailure = list.some((m) =>
        ["failed", "timeout"].includes(m.status)
      );
      const allOk =
        list.length > 0 &&
        list.every((m) =>
          ["success", "partial", "skipped", "unsupported"].includes(m.status)
        );
      let minLatency = Infinity;
      let maxDownload = 0;
      let unlockCount = 0;
      for (const m of list) {
        if (m.has_value && m.unit === "ms" && m.status === "success") {
          minLatency = Math.min(minLatency, m.value);
        }
        if (
          m.has_value &&
          (m.kind === "download" || m.item_id.includes("download")) &&
          m.status === "success"
        ) {
          const mbps = m.unit === "B/s" ? (m.value * 8) / 1_000_000 : m.value;
          maxDownload = Math.max(maxDownload, mbps);
        }
        if (
          m.kind === "service" &&
          (m.status === "success" || m.status === "partial")
        ) {
          unlockCount++;
        }
      }
      return {
        idx,
        nodeId: nid,
        name: result.node_names?.[nid] || nid,
        protocol: result.node_protocols?.[nid] || "",
        entrances: result.node_entrances?.[nid] || [],
        measurements: mMap,
        queued,
        inProgress,
        healthy: !queued && !inProgress && allOk && !hasFailure,
        hasFailure,
        minLatency,
        maxDownload,
        unlockCount,
      };
    });
  }, [result, activeBackend, isActiveBackendRunning]);

  const kpis = useMemo(() => {
    const total = rows.length;
    let evaluated = 0;
    let healthy = 0;
    let issues = 0;
    let lowestLatency = Infinity;
    let peakMbps = 0;
    for (const row of rows) {
      lowestLatency = Math.min(lowestLatency, row.minLatency);
      peakMbps = Math.max(peakMbps, row.maxDownload);
      if (isActive) {
        if (row.queued) continue;
        if (row.inProgress && !row.hasFailure) continue;
        evaluated++;
        if (row.healthy) healthy++;
        else issues++;
      } else {
        evaluated++;
        if (row.healthy) healthy++;
        else issues++;
      }
    }
    const fastestMs = Number.isFinite(lowestLatency) ? Math.round(lowestLatency) : null;
    const rate = evaluated > 0 ? Math.round((healthy / evaluated) * 100) : null;
    return { total, evaluated, healthy, issues, rate, fastestMs, peakMbps };
  }, [rows, isActive]);

  // Grouped topology overview (by entry network -> exits)
  const topologyGroups = useMemo(() => {
    if (!result) return [];
    const groups = new Map<
      string,
      {
        entryLabel: string;
        nodes: { name: string; exitLabel: string }[];
      }
    >();
    for (const r of rows) {
      const entry = r.entrances[0];
      const exitMeas = Array.from(r.measurements.values()).find(
        (m) => m.network && (m.item_id.includes("exit") || m.kind === "topology")
      );
      if (!entry && !exitMeas?.network) continue;
      const entryText = entry
        ? `${entry.flag || ""} ${
            lang === "en"
              ? entry.region_en || entry.region || entry.country || ""
              : entry.region || entry.country || ""
          } ${entry.asn ? `AS${entry.asn}` : ""} ${entry.organization || ""}`.trim()
        : t("直连 / 未解析入口");
      const ex: NetworkInfo | null | undefined = exitMeas?.network;
      const exitText = ex
        ? `${ex.flag || ""} ${
            lang === "en"
              ? ex.region_en || ex.region || ex.country || ""
              : ex.region || ex.country || ""
          } ${ex.asn ? `AS${ex.asn}` : ""} ${ex.organization || ""}`.trim()
        : "—";
      if (!groups.has(entryText)) {
        groups.set(entryText, { entryLabel: entryText, nodes: [] });
      }
      groups.get(entryText)!.nodes.push({ name: r.name, exitLabel: exitText });
    }
    return Array.from(groups.values());
  }, [result, rows, lang]);

  const displayedRows = useMemo(() => {
    const q = search.trim().toLowerCase();
    const list = rows.filter((r) => {
      if (rowFilter === "healthy" && !r.healthy) return false;
      if (rowFilter === "issues") {
        if (r.queued || (r.inProgress && !r.hasFailure) || r.healthy) return false;
      }
      if (!q) return true;
      return (
        r.name.toLowerCase().includes(q) ||
        r.protocol.toLowerCase().includes(q)
      );
    });
    if (sortCol === "latency") {
      list.sort((a, b) => a.minLatency - b.minLatency);
    } else if (sortCol === "download") {
      list.sort((a, b) => b.maxDownload - a.maxDownload);
    } else if (sortCol === "unlocks") {
      list.sort((a, b) => b.unlockCount - a.unlockCount);
    } else if (sortCol === "name") {
      list.sort((a, b) => a.name.localeCompare(b.name));
    }
    return list;
  }, [rows, search, rowFilter, sortCol]);

  const compareRows = useMemo(() => {
    if (!result || !hasMultiBackend || viewMode !== "compare") return [];
    const allRows = buildMultiBackendComparison(
      result,
      result.node_order || [],
      compareMetric,
      isActive
    );
    return filterAndSortCompareRows(allRows, { search, rowFilter, sortCol });
  }, [result, hasMultiBackend, viewMode, compareMetric, isActive, search, rowFilter, sortCol]);

  const columnPeaks = useMemo(
    () => computeColumnPeaks(result?.measurements, activeBackend),
    [result?.measurements, activeBackend]
  );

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
    if (pngSortBy) params.set("sort_by", pngSortBy);
    if (debouncedPngText.title) params.set("title", debouncedPngText.title);
    if (debouncedPngText.brand) params.set("brand", debouncedPngText.brand);
    if (debouncedPngText.footer) params.set("footer", debouncedPngText.footer);
    return `${base}?${params.toString()}`;
  }, [
    taskId,
    reportNumber,
    pngTheme,
    pngScale,
    lang,
    pngMaskIP,
    pngHideCols,
    pngSortBy,
    debouncedPngText,
  ]);

  useEffect(() => {
    if (viewMode === "png" && pngUrl) {
      setPngLoading(true);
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

  const progressTotal = status.progress?.total || 0;
  const progressDone =
    (status.progress?.done || 0) +
    (status.progress?.failed || 0) +
    (status.progress?.skipped || 0);
  const progressPct =
    progressTotal > 0
      ? Math.min(100, Math.round((progressDone / progressTotal) * 100))
      : 0;

  const hasMatchingResult = Boolean(result && result.task_id === taskId);
  const awaitingResult = !hasMatchingResult && !resultError;
  const kpiPending = !hasMatchingResult && (awaitingResult || resultLoading);
  const drawerRow = drawerNodeId
    ? rows.find((r) => r.nodeId === drawerNodeId) || null
    : null;

  const drawerDownloadMeas = drawerRow
    ? Array.from(drawerRow.measurements.values()).find(
        (m) =>
          m.kind === "download" ||
          m.direction === "download" ||
          m.item_id === "bandwidth.download"
      ) || null
    : null;
  const drawerUploadMeas = drawerRow
    ? Array.from(drawerRow.measurements.values()).find(
        (m) =>
          m.kind === "upload" ||
          m.direction === "upload" ||
          m.item_id === "bandwidth.upload"
      ) || null
    : null;

  function renderCompareCell(cell: CompareCell) {
    if (cell.status === "offline") {
      return <Badge tone="bad">{t("离线")}</Badge>;
    }
    if (cell.status === "pending" && cell.minLatency === null && cell.maxDownload === null && cell.maxUpload === null && cell.unlockCount === 0) {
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

    if (compareMetric === "latency") {
      if (cell.minLatency === null) {
        return <span className="text-[var(--muted)]">—</span>;
      }
      const v = Math.round(cell.minLatency);
      const tone = v <= 150 ? "text-[var(--ok)]" : v <= 350 ? "text-[var(--warn)]" : "text-[var(--bad)]";
      return <span className={`font-semibold ${tone}`}>{v} ms</span>;
    }

    if (compareMetric === "download") {
      if (cell.maxDownload === null) {
        return <span className="text-[var(--muted)]">—</span>;
      }
      const tone =
        cell.maxDownload >= 50
          ? "text-[var(--ok)]"
          : cell.maxDownload >= 10
            ? "text-[var(--info)]"
            : "text-[var(--warn)]";
      return (
        <span className="inline-flex items-center gap-1">
          <span className={`font-semibold ${tone}`}>
            {formatCompactMbps(cell.maxDownload)} Mbps
          </span>
          {cell.downloadThreads > 1 && (
            <span className="rounded bg-[var(--surface-2)] px-1 py-0.5 font-mono text-[10px] text-[var(--muted)]">
              {cell.downloadThreads}T
            </span>
          )}
        </span>
      );
    }

    if (compareMetric === "upload") {
      if (cell.maxUpload === null) {
        return <span className="text-[var(--muted)]">—</span>;
      }
      const tone =
        cell.maxUpload >= 50
          ? "text-[var(--ok)]"
          : cell.maxUpload >= 10
            ? "text-[var(--info)]"
            : "text-[var(--warn)]";
      return (
        <span className="inline-flex items-center gap-1">
          <span className={`font-semibold ${tone}`}>
            {formatCompactMbps(cell.maxUpload)} Mbps
          </span>
          {cell.uploadThreads > 1 && (
            <span className="rounded bg-[var(--surface-2)] px-1 py-0.5 font-mono text-[10px] text-[var(--muted)]">
              {cell.uploadThreads}T
            </span>
          )}
        </span>
      );
    }

    if (compareMetric === "unlocks") {
      if (cell.serviceTotal === 0 && cell.unlockCount === 0) {
        return <span className="text-[var(--muted)]">—</span>;
      }
      return (
        <span
          className={`font-semibold ${
            cell.unlockCount > 0 ? "text-[var(--ok)]" : "text-[var(--muted)]"
          }`}
        >
          {cell.serviceTotal > 0
            ? `${cell.unlockCount}/${cell.serviceTotal}`
            : cell.unlockCount}
        </span>
      );
    }

    // Overview
    const parts: string[] = [];
    if (cell.minLatency !== null) parts.push(`${Math.round(cell.minLatency)}ms`);
    if (cell.maxDownload !== null) {
      parts.push(
        `${formatCompactMbps(cell.maxDownload)}M${cell.downloadThreads > 1 ? `(${cell.downloadThreads}T)` : ""}`
      );
    }
    if (cell.unlockCount > 0) parts.push(`${cell.unlockCount} ${t("解锁")}`);
    return (
      <span className="inline-flex items-center gap-1.5">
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

  return (
    <div className="space-y-5">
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
        subtitle={`${formatDateTime(status.created_at)} · ${
          (result?.backends || status.backends || [])
            .map(
              (id) =>
                result?.backend_names?.[id] || status.backend_names?.[id] || id
            )
            .join(", ")
        }`}
        actions={
          isActive ? (
            <button
              type="button"
              disabled={canceling || status.state === "canceling"}
              onClick={cancelTask}
              className="btn-danger inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-semibold"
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
                  className="btn-secondary inline-flex items-center gap-1.5 rounded-xl border-[var(--brand-line)] bg-[var(--brand-soft)]/50 px-3 py-2 text-xs font-semibold text-[var(--brand-ink)] hover:bg-[var(--brand-soft)]"
                >
                  <PackageOpen className="h-3.5 w-3.5" />
                  {t("导出可用节点")}
                </button>
              )}

              <a
                href={pngUrl}
                download={`shione-report-${reportNumber || taskId}.png`}
                className="btn-primary inline-flex items-center gap-1.5 rounded-xl px-3.5 py-2 text-xs font-semibold"
              >
                <Download className="h-3.5 w-3.5" />
                {t("下载 PNG")}
              </a>

              {/* Consolidated secondary actions dropdown (portal + viewport clamped for all widths) */}
              <div className="relative">
                <button
                  ref={moreTriggerRef}
                  type="button"
                  aria-haspopup="menu"
                  aria-expanded={moreMenuOpen}
                  onClick={() => setMoreMenuOpen((v) => !v)}
                  className="btn-secondary inline-flex items-center gap-1.5 rounded-xl px-3 py-2 text-xs font-medium"
                >
                  <MoreHorizontal className="h-4 w-4" />
                  <span>{t("更多操作")}</span>
                </button>

                {moreMenuOpen &&
                  moreMenuPos &&
                  typeof document !== "undefined" &&
                  createPortal(
                    <div
                      ref={moreMenuRef}
                      role="menu"
                      data-placement={moreMenuPos.placement}
                      style={{
                        position: "fixed",
                        left: `${moreMenuPos.left}px`,
                        top:
                          moreMenuPos.top !== undefined
                            ? `${moreMenuPos.top}px`
                            : undefined,
                        bottom:
                          moreMenuPos.bottom !== undefined
                            ? `${moreMenuPos.bottom}px`
                            : undefined,
                        width: `${moreMenuPos.width}px`,
                        maxHeight: `${moreMenuPos.maxHeight}px`,
                      }}
                      className="select-menu z-[95] space-y-0.5 overflow-y-auto"
                    >
                      <button
                        type="button"
                        role="menuitem"
                        disabled={copyingPng}
                        onClick={() => {
                          setMoreMenuOpen(false);
                          void copyPngImage();
                        }}
                        className="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-xs font-medium text-[var(--ink-2)] transition-colors hover:bg-[var(--surface-2)] hover:text-[var(--ink)] disabled:opacity-50"
                      >
                        {copyingPng ? (
                          <Loader2 className="h-3.5 w-3.5 animate-spin" />
                        ) : (
                          <Copy className="h-3.5 w-3.5 text-[var(--muted)]" />
                        )}
                        {t("复制 PNG")}
                      </button>

                      {result && (
                        <>
                          <button
                            type="button"
                            role="menuitem"
                            onClick={async () => {
                              setMoreMenuOpen(false);
                              const ok = await copyText(
                                buildTextSummary(result, reportNumber)
                              );
                              toast(
                                ok ? t("已复制文字摘要。") : t("复制失败"),
                                ok ? "ok" : "error"
                              );
                            }}
                            className="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-xs font-medium text-[var(--ink-2)] transition-colors hover:bg-[var(--surface-2)] hover:text-[var(--ink)]"
                          >
                            <Copy className="h-3.5 w-3.5 text-[var(--muted)]" />
                            {t("复制摘要")}
                          </button>
                          <button
                            type="button"
                            role="menuitem"
                            onClick={() => {
                              setMoreMenuOpen(false);
                              downloadTextFile(
                                `shione-report-${reportNumber || taskId}.csv`,
                                buildCSV(result),
                                "text/csv;charset=utf-8"
                              );
                            }}
                            className="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-xs font-medium text-[var(--ink-2)] transition-colors hover:bg-[var(--surface-2)] hover:text-[var(--ink)]"
                          >
                            <FileSpreadsheet className="h-3.5 w-3.5 text-[var(--muted)]" />
                            {t("导出 CSV")}
                          </button>
                        </>
                      )}

                      {!status.ephemeral && (
                        <>
                          <div className="my-1 border-t border-[var(--line)]" />
                          <button
                            type="button"
                            role="menuitem"
                            disabled={retesting}
                            onClick={() => {
                              setMoreMenuOpen(false);
                              void retest(false);
                            }}
                            className="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-xs font-medium text-[var(--ink-2)] transition-colors hover:bg-[var(--surface-2)] hover:text-[var(--ink)] disabled:opacity-50"
                          >
                            <RotateCcw className="h-3.5 w-3.5 text-[var(--muted)]" />
                            {t("重新测试")}
                          </button>
                          {kpis.issues > 0 && (
                            <button
                              type="button"
                              role="menuitem"
                              disabled={retesting}
                              onClick={() => {
                                setMoreMenuOpen(false);
                                void retest(true);
                              }}
                              className="flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-xs font-medium text-[var(--warn)] transition-colors hover:bg-[var(--warn-soft)] disabled:opacity-50"
                            >
                              <RefreshCw className="h-3.5 w-3.5" />
                              {t("仅复测失败节点")}
                            </button>
                          )}
                        </>
                      )}
                    </div>,
                    document.body
                  )}
              </div>
            </div>
          )
        }
      />

      {/* Compact Live Progress Bar Card while Active */}
      {isActive && (
        <Card>
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="flex items-center gap-3">
              <div className="flex h-10 w-10 items-center justify-center rounded-xl bg-[var(--brand-soft)] text-[var(--brand-ink)]">
                <Activity className="h-5 w-5 animate-pulse" />
              </div>
              <div>
                <div className="flex items-center gap-2">
                  <span className="text-xl font-bold tabular-nums">
                    {progressPct}%
                  </span>
                  <span className="text-xs text-[var(--muted)] tabular-nums">
                    {t("节点完成")} {status.progress?.nodes_done || 0} /{" "}
                    {status.progress?.nodes_total || 0} · {t("检测项")}{" "}
                    {progressDone} / {progressTotal} · {t("已耗时")}{" "}
                    {formatElapsed(status.progress?.started_at || status.created_at)}
                  </span>
                </div>
                <div className="mt-0.5 text-[11px] text-[var(--muted)]">
                  {t("已完成的节点将实时流式展示在下方表格中，无需等待全部完成。")}
                </div>
              </div>
            </div>
          </div>

          <div className="mt-3 h-2 w-full overflow-hidden rounded-full bg-[var(--surface-2)]">
            <div
              className="h-full rounded-full bg-gradient-to-r from-[var(--brand)] to-[var(--brand-2)] transition-all duration-300"
              style={{ width: `${Math.max(4, progressPct)}%` }}
            />
          </div>

          {status.backend_progress &&
            Object.keys(status.backend_progress).length > 1 && (
              <div className="mt-3.5 grid grid-cols-1 gap-2 border-t border-[var(--line)] pt-3 sm:grid-cols-2 lg:grid-cols-3">
                {Object.entries(status.backend_progress).map(([bid, bp]) => {
                  const bDone = bp.done + bp.failed + bp.skipped;
                  const bPct =
                    bp.total > 0
                      ? Math.min(100, Math.round((bDone / bp.total) * 100))
                      : 0;
                  return (
                    <div
                      key={bid}
                      className="rounded-xl bg-[var(--surface-2)]/70 px-3 py-2"
                    >
                      <div className="flex items-center justify-between text-xs">
                        <span className="truncate font-medium text-[var(--ink)]">
                          {status.backend_names?.[bid] || bid}
                        </span>
                        <span className="shrink-0 text-[var(--muted)] tabular-nums">
                          {bp.nodes_done}/{bp.nodes_total} · {bPct}%
                        </span>
                      </div>
                      <div className="mt-1.5 h-1.5 overflow-hidden rounded-full bg-[var(--surface-3)]">
                        <div
                          className="h-full rounded-full bg-[var(--brand)] transition-all"
                          style={{ width: `${bPct}%` }}
                        />
                      </div>
                    </div>
                  );
                })}
              </div>
            )}
        </Card>
      )}

      {status.ephemeral && (
        <AlertBanner tone="warn" title={t("零存留临时报告")}>
          {t(
            "此报告未写入数据库，仅在内存中临时保留，且未留存原始节点快照（不支持导出节点配置）。建议及时下载 PNG 或导出 CSV。"
          )}
        </AlertBanner>
      )}

      {backendNotices.length > 0 && (
        <AlertBanner tone="info" title={t("执行节点说明")}>
          <ul className="space-y-0.5 text-xs">
            {backendNotices.map((n, i) => (
              <li key={i}>
                <strong>{n.backendName}</strong>: {n.text}
              </li>
            ))}
          </ul>
        </AlertBanner>
      )}

      {/* Hero KPI Strip (Live updating while active, smooth transition to terminal) */}
      <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
        <div className="card-surface rounded-2xl p-4">
          <div className="flex items-center justify-between gap-1 text-xs text-[var(--muted)]">
            <span>{t("可用率")}</span>
            {isActive && (
              <span className="text-[10px] font-medium text-[var(--info)]">
                {t("实时")}
              </span>
            )}
          </div>
          {kpiPending ? (
            <div className="skeleton-box mt-2 h-7 w-24 rounded-lg" />
          ) : (
            <>
              <div className="mt-1 flex items-baseline gap-2">
                <span className="text-2xl font-bold tabular-nums text-[var(--ink)]">
                  {kpis.rate !== null ? `${kpis.rate}%` : "—"}
                </span>
                <span className="text-xs text-[var(--muted)] tabular-nums">
                  {kpis.healthy}/{kpis.evaluated}
                </span>
              </div>
              {kpis.rate !== null && (
                <div className="mt-2 h-1.5 w-full overflow-hidden rounded-full bg-[var(--surface-2)]">
                  <div
                    className="h-full rounded-full transition-all"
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
        <div className="card-surface rounded-2xl p-4">
          <div className="flex items-center justify-between gap-1 text-xs text-[var(--muted)]">
            <span>{t("正常 / 异常节点")}</span>
            {isActive && (
              <span className="text-[10px] font-medium text-[var(--info)]">
                {t("实时")}
              </span>
            )}
          </div>
          {kpiPending ? (
            <div className="skeleton-box mt-2 h-7 w-20 rounded-lg" />
          ) : (
            <div className="mt-1 flex items-baseline gap-2 tabular-nums">
              <span className="text-2xl font-bold text-[var(--ok)]">
                {kpis.healthy}
              </span>
              <span className="text-sm text-[var(--muted)]">/</span>
              <span className="text-2xl font-bold text-[var(--bad)]">
                {kpis.issues}
              </span>
            </div>
          )}
        </div>
        <div className="card-surface rounded-2xl p-4">
          <div className="text-xs text-[var(--muted)]">{t("最低延迟")}</div>
          {kpiPending ? (
            <div className="skeleton-box mt-2 h-7 w-20 rounded-lg" />
          ) : (
            <div className="mt-1 text-2xl font-bold tabular-nums text-[var(--ink)]">
              {kpis.fastestMs !== null ? `${kpis.fastestMs} ms` : "—"}
            </div>
          )}
        </div>
        <div className="card-surface rounded-2xl p-4">
          <div className="text-xs text-[var(--muted)]">{t("峰值下载")}</div>
          {kpiPending ? (
            <div className="skeleton-box mt-2 h-7 w-24 rounded-lg" />
          ) : (
            <div className="mt-1 text-2xl font-bold tabular-nums text-[var(--ink)]">
              {kpis.peakMbps > 0 ? `${kpis.peakMbps.toFixed(1)} Mbps` : "—"}
            </div>
          )}
        </div>
      </div>

      {/* View Switcher: Node Details Table / Side-by-Side Comparison / PNG Preview */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="inline-flex flex-wrap rounded-xl border border-[var(--line)] bg-[var(--surface)] p-1">
          <button
            type="button"
            onClick={() => setViewMode("table")}
            className={`inline-flex items-center gap-1.5 rounded-lg px-3.5 py-1.5 text-xs font-medium transition-colors ${
              viewMode === "table"
                ? "bg-[var(--brand)] text-[var(--brand-on)]"
                : "text-[var(--muted)] hover:text-[var(--ink)]"
            }`}
          >
            <TableIcon className="h-3.5 w-3.5" />
            {t("节点明细")}
          </button>
          {hasMultiBackend && (
            <button
              type="button"
              onClick={() => setViewMode("compare")}
              className={`inline-flex items-center gap-1.5 rounded-lg px-3.5 py-1.5 text-xs font-medium transition-colors ${
                viewMode === "compare"
                  ? "bg-[var(--brand)] text-[var(--brand-on)]"
                  : "text-[var(--muted)] hover:text-[var(--ink)]"
              }`}
            >
              <Columns3 className="h-3.5 w-3.5" />
              {t("同屏对比")}
            </button>
          )}
          {isTerminal && (
            <button
              type="button"
              onClick={() => {
                setViewMode("png");
                setPngLoading(true);
              }}
              className={`inline-flex items-center gap-1.5 rounded-lg px-3.5 py-1.5 text-xs font-medium transition-colors ${
                viewMode === "png"
                  ? "bg-[var(--brand)] text-[var(--brand-on)]"
                  : "text-[var(--muted)] hover:text-[var(--ink)]"
              }`}
            >
              <ImageIcon className="h-3.5 w-3.5" />
              {t("PNG 长图预览与导出")}
            </button>
          )}
        </div>

        {/* Multi-backend switcher for single-backend table mode */}
        {viewMode === "table" && (result?.backends?.length || 0) > 1 && (
          <div className="flex flex-wrap items-center gap-1.5">
            {result!.backends.map((bid) => (
              <button
                key={bid}
                type="button"
                onClick={() => setActiveBackendTab(bid)}
                className={`rounded-lg border px-2.5 py-1 text-xs font-medium ${
                  activeBackend === bid
                    ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                    : "border-[var(--line)] bg-[var(--surface)] text-[var(--muted)]"
                }`}
              >
                {result!.backend_names?.[bid] || bid}
              </button>
            ))}
          </div>
        )}

        {/* Compare dimension switcher */}
        {viewMode === "compare" && hasMultiBackend && (
          <div className="flex flex-wrap items-center gap-1 rounded-xl border border-[var(--line)] bg-[var(--surface)] p-1">
            {COMPARE_METRICS.map((cm) => (
              <button
                key={cm.id}
                type="button"
                onClick={() => setCompareMetric(cm.id)}
                className={`rounded-lg px-2.5 py-1 text-xs font-medium transition-colors ${
                  compareMetric === cm.id
                    ? "bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                    : "text-[var(--muted)] hover:text-[var(--ink)]"
                }`}
              >
                {t(cm.label)}
              </button>
            ))}
          </div>
        )}
      </div>

      {/* Loading / Error states when result hasn't arrived yet */}
      {(viewMode === "table" || viewMode === "compare") &&
        !hasMatchingResult &&
        !resultError && (
          <Card>
            <div
              className="space-y-3"
              aria-busy="true"
              aria-label={t("正在加载节点明细…")}
            >
              <div className="flex items-center justify-between gap-3">
                <div className="skeleton-box h-8 w-52 rounded-xl" />
                <div className="skeleton-box h-8 w-36 rounded-xl" />
              </div>
              <div className="space-y-2 pt-1">
                {[0, 1, 2, 3, 4].map((idx) => (
                  <div key={idx} className="skeleton-box h-10 w-full rounded-xl" />
                ))}
              </div>
            </div>
          </Card>
        )}

      {(viewMode === "table" || viewMode === "compare") &&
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

      {(viewMode === "table" || viewMode === "compare") &&
        hasMatchingResult &&
        rows.length === 0 && (
          <EmptyState
            icon={<TableIcon className="h-5 w-5" />}
            title={t("暂无节点明细")}
            description={t("本次任务未产生可展示的节点检测结果。")}
          />
        )}

      {/* Mode 1: Interactive Node Details Table + Topology Groups */}
      {viewMode === "table" && hasMatchingResult && result && rows.length > 0 && (
        <div className="space-y-5">
          <Card noPadding>
            <div className="flex flex-col gap-3 border-b border-[var(--line)] px-4 py-3 sm:flex-row sm:flex-wrap sm:items-center sm:justify-between">
              <div className="relative w-full min-w-0 sm:min-w-[180px] sm:flex-1 sm:max-w-xs">
                <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-[var(--muted)]" />
                <input
                  type="text"
                  value={search}
                  onChange={(e) => setSearch(e.target.value)}
                  placeholder={t("搜索节点名或协议…")}
                  className="field-input py-1.5 pl-8 text-xs"
                />
              </div>

              <div className="flex flex-wrap items-center justify-between gap-2 sm:justify-start">
                <div className="flex items-center gap-1 rounded-lg bg-[var(--surface-2)] p-0.5 text-xs">
                  {(
                    [
                      ["all", t("全部")],
                      ["healthy", t("仅正常")],
                      ["issues", t("仅异常")],
                    ] as const
                  ).map(([id, lbl]) => (
                    <button
                      key={id}
                      type="button"
                      onClick={() => setRowFilter(id)}
                      className={`rounded-md px-2.5 py-1 font-medium ${
                        rowFilter === id
                          ? "bg-[var(--surface)] text-[var(--ink)] shadow-xs"
                          : "text-[var(--muted)]"
                      }`}
                    >
                      {lbl}
                    </button>
                  ))}
                </div>

                <Select
                  ariaLabel={t("排序方式")}
                  value={sortCol}
                  onChange={setSortCol}
                  align="right"
                  minMenuWidth={144}
                  className="w-auto min-w-[112px] py-1.5 text-xs"
                  options={[
                    { value: "original", label: t("原始顺序") },
                    { value: "latency", label: t("延迟最低") },
                    { value: "download", label: t("下载最快") },
                    { value: "unlocks", label: t("解锁最多") },
                    { value: "name", label: t("名称排序") },
                  ]}
                />
              </div>
            </div>

            <PagedList
              key={JSON.stringify([taskKey, activeBackend, search, rowFilter, sortCol])}
              items={displayedRows}
              pageSize={100}
            >
              {(page) => (
                <>
                  {/* Mobile dedicated node cards (eliminates horizontal scroll on phones) */}
                  <div className="divide-y divide-[var(--line)] md:hidden">
                    {page.map((row) => (
                      <button
                        key={row.nodeId}
                        type="button"
                        onClick={() => setDrawerNodeId(row.nodeId)}
                        className="flex w-full flex-col gap-2.5 px-4 py-3 text-left transition-colors hover:bg-[var(--surface-2)]/50 active:bg-[var(--surface-2)]"
                      >
                        <div className="flex items-center justify-between gap-2">
                          <div className="flex min-w-0 items-center gap-2">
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
                            <span className="truncate text-sm font-semibold text-[var(--ink)]">
                              {row.name}
                            </span>
                          </div>
                          <div className="flex shrink-0 items-center gap-1.5">
                            {row.protocol && (
                              <span className="rounded bg-[var(--surface-2)] px-1.5 py-0.5 font-mono text-[10px] uppercase text-[var(--muted)]">
                                {row.protocol}
                              </span>
                            )}
                            <ChevronRight className="h-4 w-4 text-[var(--muted)]" />
                          </div>
                        </div>

                        <div className="flex flex-wrap items-center gap-x-3 gap-y-2 text-xs">
                          {(result.selected_items || []).slice(0, 6).map((itemId) => {
                            const meas = row.measurements.get(itemId);
                            return (
                              <div
                                key={itemId}
                                className="flex flex-col gap-0.5"
                              >
                                <span className="text-[10px] text-[var(--muted)]">
                                  {itemMeta.get(itemId) || itemId}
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
                                    compact
                                  />
                                )}
                              </div>
                            );
                          })}
                          {(result.selected_items || []).length > 6 && (
                            <span className="self-end text-[11px] font-medium text-[var(--brand-ink)]">
                              +{result.selected_items.length - 6} {t("项详情")}
                            </span>
                          )}
                        </div>
                      </button>
                    ))}
                  </div>

                  {/* Desktop precision table with inline visualizations & matching sticky hover */}
                  <div className="hidden overflow-x-auto md:block">
                    <table className="w-full border-collapse text-left text-xs">
                      <thead>
                        <tr className="border-b border-[var(--line)] bg-[var(--surface-2)]/60 text-[11px] font-semibold uppercase tracking-wide text-[var(--muted)]">
                          <th className="sticky left-0 z-10 bg-[var(--surface)] px-4 py-2.5">
                            {t("节点")}
                          </th>
                          <th className="px-3 py-2.5">{t("协议")}</th>
                          {(result.selected_items || []).map((itemId) => (
                            <th key={itemId} className="whitespace-nowrap px-3 py-2.5">
                              {itemMeta.get(itemId) || itemId}
                            </th>
                          ))}
                        </tr>
                      </thead>
                      <tbody className="divide-y divide-[var(--line)]">
                        {page.map((row) => (
                          <tr
                            key={row.nodeId}
                            onClick={() => setDrawerNodeId(row.nodeId)}
                            className="group cursor-pointer transition-colors hover:bg-[var(--surface-2)]"
                          >
                            <td className="sticky left-0 z-10 max-w-[220px] truncate bg-[var(--surface)] px-4 py-2.5 font-medium text-[var(--ink)] transition-colors group-hover:bg-[var(--surface-2)]">
                              <span className="inline-flex items-center gap-1.5">
                                <span
                                  className={`h-1.5 w-1.5 shrink-0 rounded-full ${
                                    row.queued
                                      ? "bg-[var(--muted)]/60"
                                      : row.inProgress && !row.hasFailure
                                        ? "bg-[var(--info)] animate-pulse"
                                        : row.healthy
                                          ? "bg-[var(--ok)]"
                                          : "bg-[var(--bad)]"
                                  }`}
                                />
                                <span className="truncate">{row.name}</span>
                              </span>
                            </td>
                            <td className="whitespace-nowrap px-3 py-2.5 font-mono text-[11px] uppercase text-[var(--muted)]">
                              {row.protocol || "—"}
                            </td>
                            {(result.selected_items || []).map((itemId) => {
                              const meas = row.measurements.get(itemId);
                              if (!meas && (row.queued || row.inProgress)) {
                                return (
                                  <td
                                    key={itemId}
                                    className="whitespace-nowrap px-3 py-2.5 text-[var(--muted)]/80"
                                  >
                                    <span className="inline-flex items-center gap-1 text-[11px]">
                                      {row.inProgress && (
                                        <Loader2 className="h-3 w-3 animate-spin text-[var(--brand)]" />
                                      )}
                                      {row.queued ? t("排队中") : t("检测中")}
                                    </span>
                                  </td>
                                );
                              }
                              return (
                                <td
                                  key={itemId}
                                  className="whitespace-nowrap px-3 py-2.5 tabular-nums"
                                >
                                  <MetricCellView
                                    measurement={meas}
                                    peaks={columnPeaks}
                                  />
                                </td>
                              );
                            })}
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                </>
              )}
            </PagedList>
          </Card>

          {/* Grouped Topology Summary */}
          {topologyGroups.length > 0 && (
            <Card
              title={
                <span className="inline-flex items-center gap-2">
                  <Layers className="h-4 w-4 text-[var(--brand)]" />
                  {t("节点拓扑分析")}
                </span>
              }
              subtitle={t("按入口网络分组展示对应出口与归属节点。")}
            >
              <div className="space-y-3">
                <PagedList
                  key={JSON.stringify([taskKey, activeBackend])}
                  items={topologyGroups}
                  pageSize={10}
                >
                  {(groups, offset) =>
                    groups.map((g, i) => (
                      <div
                        key={g.entryLabel}
                        className="rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/40 p-3.5"
                      >
                        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--line)] pb-2">
                          <span className="text-xs font-semibold text-[var(--ink)]">
                            #{offset + i + 1} · {g.entryLabel}
                          </span>
                          <Badge tone="neutral">
                            {g.nodes.length} {t("节点")}
                          </Badge>
                        </div>
                        <div className="mt-2.5 grid grid-cols-1 gap-1.5 sm:grid-cols-2">
                          <PagedList items={g.nodes} pageSize={25}>
                            {(nodes) =>
                              nodes.map((n, j) => (
                                <div
                                  key={j}
                                  className="flex items-center justify-between gap-2 rounded-lg bg-[var(--surface)] px-2.5 py-1.5 text-xs"
                                >
                                  <span className="truncate font-medium text-[var(--ink)]">
                                    {n.name}
                                  </span>
                                  <span className="shrink-0 text-[var(--muted)]">
                                    {n.exitLabel}
                                  </span>
                                </div>
                              ))
                            }
                          </PagedList>
                        </div>
                      </div>
                    ))
                  }
                </PagedList>
              </div>
            </Card>
          )}
        </div>
      )}

      {/* Mode 2: Multi-Backend Side-by-Side Comparison View */}
      {viewMode === "compare" && hasMatchingResult && result && hasMultiBackend && (
        <Card noPadding>
          <div className="flex flex-col gap-3 border-b border-[var(--line)] px-4 py-3 sm:flex-row sm:flex-wrap sm:items-center sm:justify-between">
            <div className="relative w-full min-w-0 sm:min-w-[180px] sm:flex-1 sm:max-w-xs">
              <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-[var(--muted)]" />
              <input
                type="text"
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                placeholder={t("搜索节点名或协议…")}
                className="field-input py-1.5 pl-8 text-xs"
              />
            </div>

            <div className="flex flex-wrap items-center justify-between gap-2 sm:justify-start">
              <div className="flex items-center gap-1 rounded-lg bg-[var(--surface-2)] p-0.5 text-xs">
                {(
                  [
                    ["all", t("全部")],
                    ["healthy", t("仅正常")],
                    ["issues", t("仅异常")],
                  ] as const
                ).map(([id, lbl]) => (
                  <button
                    key={id}
                    type="button"
                    onClick={() => setRowFilter(id)}
                    className={`rounded-md px-2.5 py-1 font-medium ${
                      rowFilter === id
                        ? "bg-[var(--surface)] text-[var(--ink)] shadow-xs"
                        : "text-[var(--muted)]"
                    }`}
                  >
                    {lbl}
                  </button>
                ))}
              </div>

              <span className="hidden items-center gap-1 text-[11px] text-[var(--muted)] md:inline-flex">
                <Award className="h-3.5 w-3.5 text-[var(--ok)]" />
                {t("每行高亮最优执行节点；点击单元格查看该节点详情")}
              </span>
              <Select
                ariaLabel={t("排序方式")}
                value={sortCol}
                onChange={setSortCol}
                align="right"
                minMenuWidth={144}
                className="w-auto min-w-[112px] py-1.5 text-xs"
                options={[
                  { value: "original", label: t("原始顺序") },
                  { value: "latency", label: t("延迟最低") },
                  { value: "download", label: t("下载最快") },
                  { value: "unlocks", label: t("解锁最多") },
                  { value: "name", label: t("名称排序") },
                ]}
              />
            </div>
          </div>

          <PagedList
            key={JSON.stringify([taskKey, "compare", search, rowFilter, sortCol])}
            items={compareRows}
            pageSize={100}
          >
            {(page) => (
              <div className="overflow-x-auto">
                <table className="w-full border-collapse text-left text-xs">
                  <thead>
                    <tr className="border-b border-[var(--line)] bg-[var(--surface-2)]/60 text-[11px] font-semibold tracking-wide text-[var(--muted)]">
                      <th className="sticky left-0 z-10 min-w-[140px] max-w-[210px] bg-[var(--surface)] px-4 py-2.5">
                        {t("节点")}
                      </th>
                      <th className="whitespace-nowrap px-3 py-2.5">{t("协议")}</th>
                      {result.backends.map((bid) => {
                        const bState = result.backend_states?.[bid]?.state;
                        return (
                          <th
                            key={bid}
                            className="min-w-[130px] whitespace-nowrap px-3.5 py-2.5"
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
                        className="group transition-colors hover:bg-[var(--surface-2)]"
                      >
                        <td className="sticky left-0 z-10 min-w-[140px] max-w-[210px] truncate bg-[var(--surface)] px-4 py-2.5 font-medium text-[var(--ink)] transition-colors group-hover:bg-[var(--surface-2)]">
                          {row.name}
                        </td>
                        <td className="whitespace-nowrap px-3 py-2.5 uppercase text-[var(--muted)]">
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
                              onClick={() => {
                                setActiveBackendTab(bid);
                                setDrawerNodeId(row.nodeId);
                              }}
                              className={`cursor-pointer whitespace-nowrap px-3.5 py-2.5 tabular-nums transition-colors ${
                                cell.isBest
                                  ? "bg-[var(--ok-soft)]/60 ring-1 ring-inset ring-[var(--ok-line)]"
                                  : ""
                              }`}
                            >
                              <div className="inline-flex items-center gap-1.5">
                                {renderCompareCell(cell)}
                                {cell.isBest && (
                                  <Award
                                    aria-label={t("最优")}
                                    className="h-3.5 w-3.5 shrink-0 text-[var(--ok)]"
                                  />
                                )}
                              </div>
                            </td>
                          );
                        })}
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </PagedList>
        </Card>
      )}

      {/* Mode 3: PNG Long-Image Preview & Customizer Studio */}
      {viewMode === "png" && isTerminal && (
        <div className="grid grid-cols-1 gap-5 lg:grid-cols-[320px_1fr]">
          <Card
            title={t("外观自定义")}
            subtitle={t("调整实时生效，可保存为个人默认偏好。")}
          >
            <div className="space-y-3.5 text-xs">
              <div className="space-y-1.5 font-medium text-[var(--ink-2)]">
                <span>{t("主题")}</span>
                <ReportThemePicker
                  ariaLabel={t("主题")}
                  value={pngTheme}
                  onChange={(v) => setPngTheme(v)}
                />
              </div>

              <div className="grid grid-cols-2 gap-2.5">
                <label className="space-y-1 font-medium text-[var(--ink-2)]">
                  <span>{t("清晰度")}</span>
                  <Select
                    ariaLabel={t("清晰度")}
                    value={pngScale}
                    onChange={(v) => setPngScale(v)}
                    className="py-1.5 text-xs"
                    options={[
                      { value: 2, label: "2x HiDPI" },
                      { value: 1, label: `1x ${t("标准")}` },
                    ]}
                  />
                </label>
                <label className="space-y-1 font-medium text-[var(--ink-2)]">
                  <span>{t("节点排序")}</span>
                  <Select
                    ariaLabel={t("节点排序")}
                    value={pngSortBy}
                    onChange={(v) => setPngSortBy(v)}
                    className="py-1.5 text-xs"
                    options={[
                      { value: "", label: t("跟随任务默认") },
                      { value: "original", label: t("原始顺序") },
                      { value: "latency_asc", label: t("延迟从低到高") },
                      { value: "download_desc", label: t("下载速度从高到低") },
                      { value: "upload_desc", label: t("上传速度从高到低") },
                      { value: "unlocks_desc", label: t("解锁数量从多到少") },
                      { value: "name", label: t("节点名称") },
                    ]}
                  />
                </label>
              </div>

              <label className="block space-y-1 font-medium text-[var(--ink-2)]">
                <span>{t("自定义标题")}</span>
                <input
                  type="text"
                  value={pngTitle}
                  onChange={(e) => setPngTitle(e.target.value)}
                  placeholder={t("留空使用默认")}
                  className="field-input py-1.5 text-xs"
                />
              </label>

              <label className="block space-y-1 font-medium text-[var(--ink-2)]">
                <span>{t("品牌标识")}</span>
                <input
                  type="text"
                  value={pngBrand}
                  onChange={(e) => setPngBrand(e.target.value)}
                  placeholder="Shione"
                  className="field-input py-1.5 text-xs"
                />
              </label>

              <label className="block space-y-1 font-medium text-[var(--ink-2)]">
                <span>{t("自定义页脚")}</span>
                <input
                  type="text"
                  value={pngFooter}
                  onChange={(e) => setPngFooter(e.target.value)}
                  placeholder={t("可选页脚说明")}
                  className="field-input py-1.5 text-xs"
                />
              </label>

              <div>
                <span className="mb-1.5 block font-medium text-[var(--ink-2)]">
                  {t("隐藏列")}
                </span>
                <div className="flex flex-wrap gap-1.5">
                  {HIDEABLE_COLUMNS.map((col) => {
                    const active = pngHideCols.includes(col.id);
                    return (
                      <button
                        key={col.id}
                        type="button"
                        onClick={() => {
                          setPngHideCols((prev) =>
                            prev.includes(col.id)
                              ? prev.filter((x) => x !== col.id)
                              : [...prev, col.id]
                          );
                          setPngLoading(true);
                        }}
                        className={`rounded-lg border px-2.5 py-1 text-xs font-medium ${
                          active
                            ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                            : "border-[var(--line-strong)] text-[var(--muted)]"
                        }`}
                      >
                        {t(col.label)}
                      </button>
                    );
                  })}
                </div>
              </div>

              <div className="pt-1">
                <Toggle
                  checked={pngMaskIP}
                  onChange={(v) => {
                    setPngMaskIP(v);
                    setPngLoading(true);
                  }}
                  label={t("隐藏 / 脱敏 IP 地址")}
                />
              </div>

              <button
                type="button"
                disabled={savingPrefs}
                onClick={saveReportPrefs}
                className="btn-secondary mt-2 flex w-full items-center justify-center gap-1.5 rounded-xl px-3 py-2 text-xs font-medium"
              >
                {savingPrefs ? (
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                ) : (
                  <Save className="h-3.5 w-3.5" />
                )}
                {t("保存为我的默认外观")}
              </button>
            </div>
          </Card>

          <Card
            title={t("PNG 报告预览")}
            actions={
              <>
                <button
                  type="button"
                  disabled={copyingPng}
                  onClick={copyPngImage}
                  className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-xs font-medium"
                >
                  {copyingPng ? (
                    <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  ) : (
                    <Copy className="h-3.5 w-3.5" />
                  )}
                  {t("复制 PNG")}
                </button>
                <button
                  type="button"
                  onClick={() => setLightboxOpen(true)}
                  className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-xs font-medium"
                >
                  <Maximize2 className="h-3.5 w-3.5" />
                  {t("全屏查看")}
                </button>
              </>
            }
          >
            <div className="relative flex min-h-[280px] items-center justify-center overflow-auto rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/65 p-3">
              {pngLoading && (
                <div className="absolute inset-0 z-10 flex items-center justify-center gap-2 bg-[var(--surface)]/75 text-xs font-medium text-[var(--ink-2)] backdrop-blur-[2px]">
                  <Loader2 className="h-5 w-5 animate-spin text-[var(--brand)]" />
                  <span>{t("正在渲染报告图…")}</span>
                </div>
              )}
              <img
                src={pngUrl}
                alt={titleText}
                onLoad={() => setPngLoading(false)}
                onError={() => setPngLoading(false)}
                className="max-w-full cursor-zoom-in rounded-lg shadow-[var(--shadow-sm)]"
                onClick={() => setLightboxOpen(true)}
              />
            </div>
          </Card>
        </div>
      )}

      {/* Slide-over Single-Node Diagnostic Drawer with Interactive SVG SpeedChart (Portal + Escape + Scroll lock) */}
      {drawerRow &&
        typeof document !== "undefined" &&
        createPortal(
          <div
            className="fixed inset-0 z-[75] flex justify-end bg-black/50 backdrop-blur-[2px]"
            onClick={() => setDrawerNodeId(null)}
          >
            <div
              role="dialog"
              aria-modal="true"
              aria-label={drawerRow.name}
              className="flex h-full w-full max-w-md flex-col border-l border-[var(--line)] bg-[var(--surface)] shadow-[var(--shadow-lg)]"
              onClick={(e) => e.stopPropagation()}
            >
            <div className="flex items-start justify-between gap-3 border-b border-[var(--line)] px-5 py-4">
              <div className="min-w-0">
                <h3 className="truncate text-base font-semibold text-[var(--ink)]">
                  {drawerRow.name}
                </h3>
                <div className="mt-1 flex flex-wrap items-center gap-2 text-xs text-[var(--muted)]">
                  {drawerRow.protocol && (
                    <Badge tone="neutral">{drawerRow.protocol.toUpperCase()}</Badge>
                  )}
                  <Badge
                    tone={
                      drawerRow.queued || (drawerRow.inProgress && !drawerRow.hasFailure)
                        ? "info"
                        : drawerRow.healthy
                          ? "ok"
                          : "bad"
                    }
                  >
                    {drawerRow.queued
                      ? t("排队中")
                      : drawerRow.inProgress && !drawerRow.hasFailure
                        ? t("检测中")
                        : drawerRow.healthy
                          ? t("正常")
                          : t("存在异常")}
                  </Badge>
                  {activeBackend && (result?.backends?.length || 0) > 1 && (
                    <Badge tone="brand">
                      {result?.backend_names?.[activeBackend] || activeBackend}
                    </Badge>
                  )}
                </div>
              </div>
              <button
                type="button"
                aria-label={t("关闭窗口")}
                onClick={() => setDrawerNodeId(null)}
                className="rounded-lg p-1.5 text-[var(--muted)] hover:bg-[var(--surface-2)]"
              >
                <X className="h-4 w-4" />
              </button>
            </div>

            <div className="flex-1 space-y-3 overflow-y-auto p-5">
              {drawerRow.entrances.length > 0 && (
                <div className="rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/50 p-3">
                  <div className="text-[11px] font-semibold uppercase tracking-wide text-[var(--muted)]">
                    {t("入口归属")}
                  </div>
                  {drawerRow.entrances.map((ent, idx) => (
                    <div key={idx} className="mt-1 text-xs text-[var(--ink)]">
                      {ent.flag} {ent.region || ent.country} {ent.ip}{" "}
                      {ent.asn ? `· AS${ent.asn}` : ""} {ent.organization}
                    </div>
                  ))}
                </div>
              )}

              {/* Interactive SVG Speed Sampling Chart */}
              <SpeedChart
                download={drawerDownloadMeas}
                upload={drawerUploadMeas}
              />

              {(result?.selected_items || []).map((itemId) => {
                const m = drawerRow.measurements.get(itemId);
                if (!m && (drawerRow.queued || drawerRow.inProgress)) {
                  return (
                    <div
                      key={itemId}
                      className="rounded-xl border border-[var(--line)] p-3.5"
                    >
                      <div className="flex items-center justify-between gap-2">
                        <span className="text-xs font-semibold text-[var(--ink)]">
                          {itemMeta.get(itemId) || itemId}
                        </span>
                        <Badge tone="info">
                          {drawerRow.queued ? t("排队中") : t("检测中")}
                        </Badge>
                      </div>
                    </div>
                  );
                }
                const cell = formatMetricCell(m);
                const reason = readableReason(m);
                const owner = failureOwnerLabel(m?.failure_owner);
                const iq = m?.ip_quality;
                return (
                  <div
                    key={itemId}
                    className="rounded-xl border border-[var(--line)] p-3.5"
                  >
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-xs font-semibold text-[var(--ink)]">
                        {itemMeta.get(itemId) || itemId}
                      </span>
                      <div className="flex items-center gap-1.5">
                        {cell.badge && (
                          <Badge tone={cell.badgeTone || "neutral"}>
                            {cell.badge}
                          </Badge>
                        )}
                        <Badge tone={cell.tone}>{cell.text}</Badge>
                      </div>
                    </div>

                    {/* Cross-region / Native unlock hint */}
                    {cell.hint && (
                      <div
                        className={`mt-1.5 text-[11px] font-medium ${
                          m?.unlock_relation === "cross_region"
                            ? "text-[var(--warn)]"
                            : "text-[var(--ok)]"
                        }`}
                      >
                        {cell.hint}
                      </div>
                    )}

                    {/* Structured IP Quality attributes */}
                    {iq && (
                      <div className="mt-2 flex flex-wrap gap-1.5 text-[11px]">
                        {typeof iq.score === "number" && (
                          <Badge tone={cell.tone}>
                            {t("风险分")} {Math.round(iq.score)}/100
                          </Badge>
                        )}
                        {iq.ip_type && (
                          <Badge tone="neutral">{formatIPType(iq.ip_type)}</Badge>
                        )}
                        {iq.native === true && (
                          <Badge tone="ok">{t("原生 IP")}</Badge>
                        )}
                        {iq.native === false && (
                          <Badge tone="warn">{t("广播 IP")}</Badge>
                        )}
                        {iq.proxy && <Badge tone="warn">Proxy</Badge>}
                        {iq.vpn && <Badge tone="warn">VPN</Badge>}
                        {iq.tor && <Badge tone="bad">Tor</Badge>}
                        {(iq.tags || []).slice(0, 4).map((tag) => (
                          <Badge key={tag} tone="neutral">
                            {tag}
                          </Badge>
                        ))}
                      </div>
                    )}

                    {/* Bandwidth stats fallback / summary */}
                    {m &&
                      (m.kind === "download" ||
                        m.kind === "upload" ||
                        m.item_id.includes("download") ||
                        m.item_id.includes("upload")) &&
                      (m.stats || (m.payload_bytes && m.payload_bytes > 0) || (m.threads && m.threads > 1)) && (
                        <div className="mt-1.5 flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-[var(--muted)] tabular-nums">
                          {m.threads && m.threads > 0 && (
                            <span>
                              {t("线程数")} {m.threads}T
                            </span>
                          )}
                          {m.stats && m.stats.peak > 0 && (
                            <span>
                              {t("峰值")}{" "}
                              {formatCompactMbps(
                                m.unit === "B/s"
                                  ? (m.stats.peak * 8) / 1_000_000
                                  : m.stats.peak
                              )}{" "}
                              Mbps
                            </span>
                          )}
                          {m.stats && typeof m.stats.stddev === "number" && m.stats.stddev >= 0 && (
                            <span>
                              σ{" "}
                              {formatCompactMbps(
                                m.unit === "B/s"
                                  ? (m.stats.stddev * 8) / 1_000_000
                                  : m.stats.stddev
                              )}
                            </span>
                          )}
                          {m.payload_bytes && m.payload_bytes > 0 && (
                            <span>
                              {t("传输量")} {formatBytes(m.payload_bytes)}
                            </span>
                          )}
                        </div>
                      )}

                    {owner && (
                      <div className="mt-1.5 inline-flex items-center gap-1 text-[11px] font-medium text-[var(--warn)]">
                        <AlertTriangle className="h-3 w-3" />
                        {owner}
                      </div>
                    )}
                    {reason && (
                      <p className="mt-1 text-xs leading-relaxed text-[var(--ink-2)]">
                        {reason}
                      </p>
                    )}
                    {m?.network && (
                      <div className="mt-1.5 text-xs text-[var(--muted)]">
                        {m.network.flag} {m.network.region || m.network.country}{" "}
                        {m.network.ip} {m.network.asn ? `· AS${m.network.asn}` : ""}{" "}
                        {m.network.organization}
                      </div>
                    )}
                    {m?.message && m.message !== reason && (
                      <details className="mt-2">
                        <summary className="cursor-pointer text-[11px] text-[var(--muted)]">
                          {t("原始技术详情")}
                        </summary>
                        <pre className="mt-1 overflow-x-auto rounded-lg bg-[var(--surface-2)] p-2 font-mono text-[11px] text-[var(--ink-2)]">
                          {m.message}
                        </pre>
                      </details>
                    )}
                  </div>
                );
              })}
            </div>
          </div>
        </div>,
          document.body
        )}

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
