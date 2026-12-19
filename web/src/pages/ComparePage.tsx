import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  ArrowDown,
  ArrowLeftRight,
  ArrowUp,
  Columns3,
  Filter,
  GitCompareArrows,
  Loader2,
  RefreshCw,
  Route,
} from "lucide-react";
import {
  RouteDiffPanel,
  summarizeRouteDiffPair,
  type RouteQuickSummary,
} from "@/components/report/RouteDiffPanel";
import { t } from "@/i18n";
import { useApp } from "@/context/AppContext";
import { api } from "@/lib/api";
import {
  diagnosticLabels,
  isDiagnosticMode,
  resolveDiagnosticMode,
} from "@/lib/diagnostics";
import { formatDateTime, isTerminalState } from "@/lib/format";
import { navigateTo } from "@/lib/router";
import {
  buildTaskComparison,
  filterAndSortTaskCompareRows,
  type TaskCompareDiffKind,
  type TaskCompareSortKey,
} from "@/lib/taskCompare";
import { PagedList } from "@/components/PagedList";
import { FlagText } from "@/components/FlagText";
import {
  AlertBanner,
  Badge,
  Card,
  EmptyState,
  PageHeader,
  SearchInput,
  Select,
  Skeleton,
} from "@/components/ui";
import type { TaskResult, TaskStatus } from "@/types/api";

function formatSigned(
  val: number | null,
  unit: string,
  digits = 1
): string {
  if (val === null || !Number.isFinite(val)) return "—";
  if (Math.abs(val) < 10 ** -digits / 2) return `0${unit ? " " + unit : ""}`;
  const sign = val > 0 ? "+" : "";
  const formatted = digits === 0 ? String(Math.round(val)) : val.toFixed(digits);
  return `${sign}${formatted}${unit ? " " + unit : ""}`;
}

function deltaToneClass(
  delta: number | null,
  higherIsBetter: boolean
): string {
  if (delta === null || !Number.isFinite(delta) || Math.abs(delta) < 0.05) {
    return "text-[var(--muted)]";
  }
  const improved = higherIsBetter ? delta > 0 : delta < 0;
  return improved ? "text-[var(--ok)] font-semibold" : "text-[var(--bad)] font-semibold";
}

function peakChange(a: number | null | undefined, b: number | null | undefined, delta: number | null) {
  if (a == null && b == null) return null;
  return (
    <div className="mt-1 text-[11px] tabular-nums text-[var(--muted)]">
      {t("峰值")} {a?.toFixed(2) ?? "—"} → {b?.toFixed(2) ?? "—"} Mbps
      {delta !== null && (
        <span className={deltaToneClass(delta, true)}> ({formatSigned(delta, "", 2)})</span>
      )}
    </div>
  );
}

function diffBadge(kind: TaskCompareDiffKind) {
  switch (kind) {
    case "incomparable":
      return <Badge tone="neutral">{t("无法比较")}</Badge>;
    case "changed":
      return <Badge tone="info">{t("变化")}</Badge>;
    case "added":
      return <Badge tone="ok">{t("新增")}</Badge>;
    case "removed":
      return <Badge tone="bad">{t("移除")}</Badge>;
    default:
      return <Badge tone="neutral">{t("无变化")}</Badge>;
  }
}

function routeQuickStatus(quick: RouteQuickSummary): {
  tone: "info" | "warn" | "ok";
  shortLabel: string;
  pillLabel: string;
} {
  if (quick.changedHops > 0) {
    return {
      tone: "info",
      shortLabel: t("{0} 跳变化", quick.changedHops),
      pillLabel: t("路由 · {0} 跳变化", quick.changedHops),
    };
  }
  if (quick.destinationChanged) {
    return {
      tone: "info",
      shortLabel: t("终点变化"),
      pillLabel: t("路由 · 终点变化"),
    };
  }
  if (quick.incomparableSides > 0) {
    return {
      tone: "warn",
      shortLabel: t("条件不匹配"),
      pillLabel: t("路由 · 条件不匹配"),
    };
  }
  if (quick.missingSides > 0 || quick.comparableSides === 0) {
    return {
      tone: "warn",
      shortLabel: t("缺少同段"),
      pillLabel: t("路由 · 缺少同段"),
    };
  }
  return {
    tone: "ok",
    shortLabel: t("一致"),
    pillLabel: t("路由 · 一致"),
  };
}

function taskOptionLabel(task: TaskStatus): string {
  const name =
    task.title ||
    task.source_label ||
    (task.report_number ? `#${task.report_number}` : task.task_id);
  return `${name} (${formatDateTime(task.created_at)})`;
}

export function ComparePage({
  taskAId,
  taskBId,
}: {
  taskAId: string;
  taskBId: string;
}) {
  const { activeGroup } = useApp();

  const [historyTasks, setHistoryTasks] = useState<TaskStatus[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [statusA, setStatusA] = useState<TaskStatus | null>(null);
  const [statusB, setStatusB] = useState<TaskStatus | null>(null);
  const [resultA, setResultA] = useState<TaskResult | null>(null);
  const [resultB, setResultB] = useState<TaskResult | null>(null);

  const [backendA, setBackendA] = useState("");
  const [backendB, setBackendB] = useState("");
  const [onlyDiff, setOnlyDiff] = useState(false);
  const [search, setSearch] = useState("");
  const [sortBy, setSortBy] = useState<TaskCompareSortKey>("original");
  const [sortDir, setSortDir] = useState<"asc" | "desc">("asc");
  const [selectedRouteKey, setSelectedRouteKey] = useState("");
  const routeDiffRef = useRef<HTMLElement | null>(null);

  // Load recent terminal tasks for task selector dropdowns
  useEffect(() => {
    const qs = activeGroup ? `?group_id=${encodeURIComponent(activeGroup)}` : "";
    api<{ tasks: TaskStatus[] }>(`/v1/tasks${qs}`)
      .then((res) => {
        setHistoryTasks(
          (res.tasks || []).filter((item) => isTerminalState(item.state))
        );
      })
      .catch(() => setHistoryTasks([]));
  }, [activeGroup]);

  const pairRequest = useRef(0);
  const loadPair = useCallback(async () => {
    const request = ++pairRequest.current;
    setResultA(null);
    setResultB(null);
    if (!taskAId || !taskBId) {
      setLoading(false);
      setStatusA(null);
      setStatusB(null);
      setResultA(null);
      setResultB(null);
      setError("");
      return;
    }
    setLoading(true);
    setError("");
    try {
      const [sA, rA, sB, rB] = await Promise.all([
        api<TaskStatus>(`/v1/tasks/${encodeURIComponent(taskAId)}`),
        api<TaskResult>(`/v1/tasks/${encodeURIComponent(taskAId)}/result`),
        api<TaskStatus>(`/v1/tasks/${encodeURIComponent(taskBId)}`),
        api<TaskResult>(`/v1/tasks/${encodeURIComponent(taskBId)}/result`),
      ]);
      if (request !== pairRequest.current) return;
      setStatusA(sA);
      setResultA(rA);
      setStatusB(sB);
      setResultB(rB);
      setBackendA(rA.backends?.[0] || "");
      setBackendB(rB.backends?.[0] || "");
    } catch (e) {
      if (request === pairRequest.current) setError(e instanceof Error ? e.message : t("加载对比任务数据失败。"));
    } finally {
      if (request === pairRequest.current) setLoading(false);
    }
  }, [taskAId, taskBId]);

  useEffect(() => {
    void loadPair();
  }, [loadPair]);

  const updatePair = (nextA: string, nextB: string) => {
    const params = new URLSearchParams();
    if (nextA) params.set("a", nextA);
    if (nextB) params.set("b", nextB);
    navigateTo(`compare?${params.toString()}`);
  };

  const report = useMemo(() => {
    if (!resultA || !resultB) return null;
    return buildTaskComparison(resultA, resultB, { backendA, backendB });
  }, [resultA, resultB, backendA, backendB]);

  const displayedRows = useMemo(() => {
    if (!report) return [];
    return filterAndSortTaskCompareRows(report.rows, {
      onlyDiff,
      search,
      sortBy,
      sortDir,
    });
  }, [report, onlyDiff, search, sortBy, sortDir]);

  const hasAnyRoute = useMemo(
    () => Boolean(report?.rows.some((row) => row.a?.route || row.b?.route)),
    [report]
  );

  const routeRows = useMemo(
    () =>
      displayedRows.filter(
        (row) => !row.ambiguous && Boolean(row.a?.route || row.b?.route)
      ),
    [displayedRows]
  );

  const activeRouteRow = useMemo(() => {
    if (routeRows.length === 0) return null;
    const matched = routeRows.find((r) => r.matchKey === selectedRouteKey);
    if (matched) return matched;
    return (
      routeRows.find((r) => r.diffKind === "changed") ||
      routeRows.find((r) => r.diffKind === "incomparable") ||
      routeRows[0]
    );
  }, [routeRows, selectedRouteKey]);

  const isRouteOnlyCompare = useMemo(() => {
    if (!report || !hasAnyRoute) return false;
    const s = report.summary;
    return (
      s.avgLatencyA === null &&
      s.avgLatencyB === null &&
      s.avgDownA === null &&
      s.avgDownB === null &&
      s.avgUpA === null &&
      s.avgUpB === null &&
      s.unlockPassA === 0 &&
      s.unlockPassB === 0
    );
  }, [report, hasAnyRoute]);

  const diagModeA = useMemo(
    () => resolveDiagnosticMode(statusA, resultA),
    [statusA, resultA]
  );
  const diagModeB = useMemo(
    () => resolveDiagnosticMode(statusB, resultB),
    [statusB, resultB]
  );

  const backendNameA =
    (report && resultA?.backend_names?.[report.backendA]) ||
    report?.backendA ||
    "";
  const backendNameB =
    (report && resultB?.backend_names?.[report.backendB]) ||
    report?.backendB ||
    "";

  const focusRouteNode = useCallback((matchKey: string) => {
    setSelectedRouteKey(matchKey);
    routeDiffRef.current?.scrollIntoView({ behavior: "smooth", block: "start" });
  }, []);

  const taskOptions = useMemo(() => {
    const opts = historyTasks.map((tk) => ({
      value: tk.task_id,
      label: taskOptionLabel(tk),
    }));
    if (taskAId && !opts.some((o) => o.value === taskAId)) {
      opts.unshift({
        value: taskAId,
        label: statusA ? taskOptionLabel(statusA) : taskAId,
      });
    }
    if (taskBId && !opts.some((o) => o.value === taskBId)) {
      opts.unshift({
        value: taskBId,
        label: statusB ? taskOptionLabel(statusB) : taskBId,
      });
    }
    return [{ value: "", label: t("选择已完成任务…") }, ...opts];
  }, [historyTasks, taskAId, taskBId, statusA, statusB]);

  const labelA =
    statusA?.title ||
    statusA?.source_label ||
    (statusA?.report_number ? `#${statusA.report_number}` : taskAId || "A");
  const labelB =
    statusB?.title ||
    statusB?.source_label ||
    (statusB?.report_number ? `#${statusB.report_number}` : taskBId || "B");

  const unlockLabel = (id: string) =>
    report?.itemLabels[id] || id.replace(/^service\./, "");

  return (
    <div className="space-y-4 sm:space-y-5">
      <PageHeader
        backHref="#history"
        backLabel={t("返回历史")}
        title={
          <span className="inline-flex items-center gap-2">
            <Columns3 className="h-5 w-5 text-[var(--brand)]" />
            <span>{t("双任务历史对比")}</span>
          </span>
        }
        subtitle={t(
          "按节点唯一键或节点名自动对齐，对比延迟、带宽、丢包与流媒体解锁变化（以任务 A 为基准，展示任务 B 相对变化）。"
        )}
        actions={
          taskAId && taskBId ? (
            <button
              type="button"
              onClick={() => void loadPair()}
              className="btn-secondary inline-flex items-center gap-1.5 rounded-xl px-3 py-2 text-xs font-medium"
            >
              <RefreshCw className="h-3.5 w-3.5" />
              {t("刷新")}
            </button>
          ) : undefined
        }
      />

      {/* Compact A ⇄ B Selector Bar */}
      <div className="card-surface rounded-2xl p-4">
        <div className="grid grid-cols-1 gap-2.5 md:grid-cols-[minmax(0,1fr)_auto_minmax(0,1fr)] md:items-end">
          <div className="space-y-1.5">
            <div className="flex items-center justify-between gap-2 text-xs font-semibold text-[var(--ink-2)]">
              <span className="inline-flex flex-wrap items-center gap-1.5">
                <Badge tone="neutral">A</Badge>
                {t("基准任务")}
                {isDiagnosticMode(diagModeA) && (
                  <Badge tone="brand">{t(diagnosticLabels[diagModeA])}</Badge>
                )}
              </span>
              {resultA && (resultA.backends || []).length > 1 && (
                <Select
                  ariaLabel={t("任务 A 测速后端")}
                  value={backendA}
                  onChange={setBackendA}
                  className="w-auto min-w-[120px] py-1 text-[11px]"
                  options={(resultA.backends || []).map((bid) => ({
                    value: bid,
                    label: resultA.backend_names?.[bid] || bid,
                  }))}
                />
              )}
            </div>
            <Select
              ariaLabel={t("选择基准任务 A")}
              value={taskAId}
              onChange={(val) => updatePair(val, taskBId)}
              options={taskOptions}
            />
          </div>

          <div className="flex items-center justify-center md:pb-0.5">
            <button
              type="button"
              disabled={!taskAId || !taskBId}
              onClick={() => updatePair(taskBId, taskAId)}
              title={t("互换基准")}
              aria-label={t("互换基准")}
              className="btn-secondary inline-flex h-9 items-center justify-center gap-1.5 rounded-xl px-2.5 text-xs font-medium text-[var(--ink-2)] hover:text-[var(--brand-ink)] md:w-9 md:px-0"
            >
              <ArrowLeftRight className="h-4 w-4" />
              <span className="md:hidden">{t("互换基准")}</span>
            </button>
          </div>

          <div className="space-y-1.5">
            <div className="flex items-center justify-between gap-2 text-xs font-semibold text-[var(--ink-2)]">
              <span className="inline-flex flex-wrap items-center gap-1.5">
                <Badge tone="brand">B</Badge>
                {t("对比任务")}
                {isDiagnosticMode(diagModeB) && (
                  <Badge tone="brand">{t(diagnosticLabels[diagModeB])}</Badge>
                )}
              </span>
              {resultB && (resultB.backends || []).length > 1 && (
                <Select
                  ariaLabel={t("任务 B 测速后端")}
                  value={backendB}
                  onChange={setBackendB}
                  className="w-auto min-w-[120px] py-1 text-[11px]"
                  options={(resultB.backends || []).map((bid) => ({
                    value: bid,
                    label: resultB.backend_names?.[bid] || bid,
                  }))}
                />
              )}
            </div>
            <Select
              ariaLabel={t("选择对比任务 B")}
              value={taskBId}
              onChange={(val) => updatePair(taskAId, val)}
              options={taskOptions}
            />
          </div>
        </div>
      </div>

      {error && <AlertBanner tone="bad">{error}</AlertBanner>}

      {loading ? (
        <Skeleton kind="report" />
      ) : !taskAId || !taskBId ? (
        <EmptyState
          icon={<Columns3 className="h-5 w-5" />}
          title={t("请选择两个已完成任务进行对比")}
          description={t(
            "可在上方直接选择两个历史任务，或在「记录」页面勾选 2 条任务后点击「对比所选」。"
          )}
        />
      ) : !report ? (
        <div className="flex items-center justify-center py-8 text-xs text-[var(--muted)]">
          <Loader2 className="mr-2 h-4 w-4 animate-spin" />
          {t("正在准备对比数据…")}
        </div>
      ) : (
        <>
          {/* Unified Summary Diff Strip */}
          {isRouteOnlyCompare ? (
            <div className="card-surface overflow-hidden rounded-2xl">
              <div className="grid -mb-px -mr-px grid-cols-2 lg:grid-cols-4">
                <div className="border-b border-r border-[var(--line)] p-3.5 sm:p-4">
                  <div className="text-[11px] font-medium text-[var(--muted)]">
                    {t("观测成功节点")}
                  </div>
                  <div className="mt-1 flex items-baseline gap-2 tabular-nums">
                    <span className="text-base font-bold text-[var(--ink)] sm:text-lg">
                      {report.summary.healthyA} → {report.summary.healthyB}
                    </span>
                    <span
                      className={`text-xs ${deltaToneClass(report.summary.healthyDelta, true)}`}
                    >
                      {formatSigned(report.summary.healthyDelta, "", 0)}
                    </span>
                  </div>
                  <div className="mt-0.5 text-[11px] text-[var(--muted)] tabular-nums">
                    {t("总数")} {report.summary.totalA} → {report.summary.totalB}
                  </div>
                </div>

                <div className="border-b border-r border-[var(--line)] p-3.5 sm:p-4">
                  <div className="text-[11px] font-medium text-[var(--muted)]">
                    {t("匹配节点")}
                  </div>
                  <div className="mt-1 text-base font-bold text-[var(--ink)] tabular-nums sm:text-lg">
                    {report.summary.matchedCount}
                  </div>
                  <div className="mt-0.5 text-[11px] text-[var(--muted)] tabular-nums">
                    {t("新增")} {report.summary.addedCount} · {t("移除")}{" "}
                    {report.summary.removedCount}
                  </div>
                </div>

                <div className="border-b border-r border-[var(--line)] p-3.5 sm:p-4">
                  <div className="text-[11px] font-medium text-[var(--muted)]">
                    {t("路由变化节点")}
                  </div>
                  <div className="mt-1 text-base font-bold text-[var(--brand-ink)] tabular-nums sm:text-lg">
                    {report.summary.changedCount}
                  </div>
                  <div className="mt-0.5 text-[11px] text-[var(--muted)] tabular-nums">
                    {t("无变化")} {report.summary.unchangedCount}
                  </div>
                </div>

                <div className="border-b border-r border-[var(--line)] p-3.5 sm:p-4">
                  <div className="text-[11px] font-medium text-[var(--muted)]">
                    {t("无法比较")}
                  </div>
                  <div className="mt-1 text-base font-bold text-[var(--ink)] tabular-nums sm:text-lg">
                    {report.summary.incomparableCount}
                  </div>
                  <div className="mt-0.5 text-[11px] text-[var(--muted)]">
                    {report.summary.incomparableCount > 0
                      ? t("存在条件不匹配或缺少同段观测")
                      : t("全部匹配节点条件一致")}
                  </div>
                </div>
              </div>
            </div>
          ) : (
            <div className="card-surface overflow-hidden rounded-2xl">
              <div className="grid -mb-px -mr-px grid-cols-2 sm:grid-cols-3 lg:grid-cols-5">
                <div className="border-b border-r border-[var(--line)] p-3.5 sm:p-4">
                  <div className="text-[11px] font-medium text-[var(--muted)]">
                    {hasAnyRoute ? t("观测成功节点") : t("可用节点")}
                  </div>
                  <div className="mt-1 flex items-baseline gap-2 tabular-nums">
                    <span className="text-base font-bold text-[var(--ink)] sm:text-lg">
                      {report.summary.healthyA} → {report.summary.healthyB}
                    </span>
                    <span
                      className={`text-xs ${deltaToneClass(report.summary.healthyDelta, true)}`}
                    >
                      {formatSigned(report.summary.healthyDelta, "", 0)}
                    </span>
                  </div>
                  <div className="mt-0.5 text-[11px] text-[var(--muted)] tabular-nums">
                    {t("总数")} {report.summary.totalA} → {report.summary.totalB}
                  </div>
                </div>

                <div className="border-b border-r border-[var(--line)] p-3.5 sm:p-4">
                  <div className="text-[11px] font-medium text-[var(--muted)]">
                    {t("平均延迟")}
                  </div>
                  <div className="mt-1 flex items-baseline gap-2 tabular-nums">
                    <span className="text-base font-bold text-[var(--ink)] sm:text-lg">
                      {report.summary.avgLatencyA !== null
                        ? `${Math.round(report.summary.avgLatencyA)}`
                        : "—"}{" "}
                      →{" "}
                      {report.summary.avgLatencyB !== null
                        ? `${Math.round(report.summary.avgLatencyB)} ms`
                        : "—"}
                    </span>
                  </div>
                  <div
                    className={`mt-0.5 text-xs tabular-nums ${deltaToneClass(report.summary.avgLatencyDelta, false)}`}
                  >
                    {formatSigned(report.summary.avgLatencyDelta, "ms", 0)}
                  </div>
                </div>

                <div className="border-b border-r border-[var(--line)] p-3.5 sm:p-4">
                  <div className="text-[11px] font-medium text-[var(--muted)]">
                    {t("平均 / 峰值下载")}
                  </div>
                  <div className="mt-1 flex items-baseline gap-1.5 tabular-nums">
                    <span className="text-sm font-bold text-[var(--ink)] sm:text-base">
                      {report.summary.avgDownA !== null
                        ? report.summary.avgDownA.toFixed(1)
                        : "—"}{" "}
                      →{" "}
                      {report.summary.avgDownB !== null
                        ? `${report.summary.avgDownB.toFixed(1)} Mbps`
                        : "—"}
                    </span>
                  </div>
                  <div className="mt-0.5 flex items-center justify-between text-[11px] tabular-nums">
                    <span className={deltaToneClass(report.summary.avgDownDelta, true)}>
                      {formatSigned(report.summary.avgDownDelta, "Mbps", 1)}
                    </span>
                  </div>
                  {peakChange(report.summary.peakDownA, report.summary.peakDownB, report.summary.peakDownDelta)}
                </div>

                <div className="border-b border-r border-[var(--line)] p-3.5 sm:p-4">
                  <div className="text-[11px] font-medium text-[var(--muted)]">
                    {t("平均 / 峰值上传")}
                  </div>
                  <div className="mt-1 flex items-baseline gap-1.5 tabular-nums">
                    <span className="text-sm font-bold text-[var(--ink)] sm:text-base">
                      {report.summary.avgUpA !== null
                        ? report.summary.avgUpA.toFixed(1)
                        : "—"}{" "}
                      →{" "}
                      {report.summary.avgUpB !== null
                        ? `${report.summary.avgUpB.toFixed(1)} Mbps`
                        : "—"}
                    </span>
                  </div>
                  <div className="mt-0.5 flex items-center justify-between text-[11px] tabular-nums">
                    <span className={deltaToneClass(report.summary.avgUpDelta, true)}>
                      {formatSigned(report.summary.avgUpDelta, "Mbps", 1)}
                    </span>
                  </div>
                  {peakChange(report.summary.peakUpA, report.summary.peakUpB, report.summary.peakUpDelta)}
                </div>

                <div className="col-span-2 border-b border-r border-[var(--line)] p-3.5 sm:col-span-1 sm:p-4">
                  <div className="text-[11px] font-medium text-[var(--muted)]">
                    {t("流媒体通过项")}
                  </div>
                  <div className="mt-1 flex items-baseline gap-2 tabular-nums">
                    <span className="text-base font-bold text-[var(--ink)] sm:text-lg">
                      {report.summary.unlockPassA} → {report.summary.unlockPassB}
                    </span>
                    <span
                      className={`text-xs ${deltaToneClass(report.summary.unlockPassDelta, true)}`}
                    >
                      {formatSigned(report.summary.unlockPassDelta, "", 0)}
                    </span>
                  </div>
                  <div className="mt-0.5 text-[11px] text-[var(--muted)] tabular-nums">
                    {t("匹配 {0} 个节点", report.summary.matchedCount)}
                  </div>
                </div>
              </div>
            </div>
          )}

          {/* Full-Width Hop-by-Hop Route Diff Workspace */}
          {hasAnyRoute && (
            <section
              ref={routeDiffRef}
              className="diag-canvas space-y-4 rounded-2xl p-4 sm:p-5"
              aria-label={t("全宽逐跳路由 Diff 对照")}
            >
              <div className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--line)] pb-3">
                <div className="flex min-w-0 items-center gap-2">
                  <span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-xl bg-[var(--brand-soft)] text-[var(--brand)]">
                    <GitCompareArrows className="h-4 w-4" />
                  </span>
                  <div className="min-w-0">
                    <h2 className="text-sm font-bold text-[var(--ink)] sm:text-[15px]">
                      {t("逐跳路由 Diff 对照")}
                    </h2>
                    <p className="text-xs text-[var(--muted)]">
                      {t("自动核验观测条件，按跳号并排对照延迟、丢包、地区与 ASN 变化。")}
                    </p>
                  </div>
                </div>
                {routeRows.length > 0 && (
                  <Badge tone="brand" className="tabular-nums">
                    <Route className="h-3 w-3" />
                    {t("{0} 个路由节点", routeRows.length)}
                  </Badge>
                )}
              </div>

              {routeRows.length === 0 ? (
                <div className="diag-card rounded-2xl p-6 text-center text-xs text-[var(--muted)]">
                  <p>
                    {onlyDiff || search.trim()
                      ? t("当前筛选条件下暂无可展示的路由差异节点。")
                      : t("存在同名未匹配节点，无法自动配对逐跳路由对比。")}
                  </p>
                  {(onlyDiff || search.trim()) && (
                    <button
                      type="button"
                      onClick={() => {
                        setOnlyDiff(false);
                        setSearch("");
                      }}
                      className="btn-secondary mt-3 rounded-xl px-3.5 py-1.5 text-xs font-medium"
                    >
                      {t("重置筛选")}
                    </button>
                  )}
                </div>
              ) : (
                <>
                  {routeRows.length > 1 && (
                    <div
                      className="flex flex-wrap gap-2"
                      role="tablist"
                      aria-label={t("选择对比路由节点")}
                    >
                      {routeRows.map((row) => {
                        const selected = activeRouteRow?.matchKey === row.matchKey;
                        const quick = summarizeRouteDiffPair(
                          row.a?.route,
                          row.b?.route,
                          report.backendA,
                          report.backendB
                        );
                        const quickStatus = routeQuickStatus(quick);
                        return (
                          <button
                            key={row.matchKey}
                            type="button"
                            role="tab"
                            aria-selected={selected}
                            onClick={() => setSelectedRouteKey(row.matchKey)}
                            className={`diag-mode-card inline-flex max-w-full items-center gap-2 rounded-xl px-3 py-2 text-left text-xs ${
                              selected ? "" : "hover:bg-[var(--surface)]"
                            }`}
                            data-selected={selected}
                          >
                            <span className="max-w-[180px] truncate font-semibold text-[var(--ink)]">
                              <FlagText text={row.name} size="xs" />
                            </span>
                            <Badge
                              tone={quickStatus.tone}
                              className={
                                quick.changedHops > 0 ? "tabular-nums" : undefined
                              }
                            >
                              {quickStatus.shortLabel}
                            </Badge>
                          </button>
                        );
                      })}
                    </div>
                  )}

                  {activeRouteRow && (
                    <RouteDiffPanel
                      key={`${activeRouteRow.matchKey}|${report.backendA}|${report.backendB}`}
                      a={activeRouteRow.a?.route}
                      b={activeRouteRow.b?.route}
                      backendA={report.backendA}
                      backendB={report.backendB}
                      backendNameA={backendNameA}
                      backendNameB={backendNameB}
                      labelA={labelA}
                      labelB={labelB}
                      nodeName={activeRouteRow.name}
                      protocol={activeRouteRow.protocol}
                    />
                  )}
                </>
              )}
            </section>
          )}

          {/* Filter & Sort Toolbar */}
          <Card noPadding>
            <div className="flex flex-col gap-2.5 border-b border-[var(--line)] bg-[var(--surface-2)]/35 px-4 py-3 sm:flex-row sm:flex-wrap sm:items-center sm:justify-between sm:px-5">
              <div className="flex flex-wrap items-center gap-2">
                <SearchInput
                  size="sm"
                  value={search}
                  onChange={setSearch}
                  placeholder={t("搜索节点名称或协议…")}
                  containerClassName="w-full sm:w-52"
                />
                <button
                  type="button"
                  aria-pressed={onlyDiff}
                  onClick={() => setOnlyDiff((v) => !v)}
                  className={`inline-flex items-center gap-1.5 rounded-xl border px-3 py-1.5 text-xs font-medium transition-colors ${
                    onlyDiff
                      ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                      : "border-[var(--line-strong)] bg-[var(--surface)] text-[var(--ink-2)] hover:text-[var(--ink)]"
                  }`}
                >
                  <Filter className="h-3.5 w-3.5" />
                  {t("仅看差异")}
                </button>
                <div className="flex flex-wrap items-center gap-1.5 text-[11px] tabular-nums">
                  <Badge tone="info">
                    {t("变化")} {report.summary.changedCount}
                  </Badge>
                  <Badge tone="ok">
                    {t("新增")} {report.summary.addedCount}
                  </Badge>
                  <Badge tone="bad">
                    {t("移除")} {report.summary.removedCount}
                  </Badge>
                  <Badge tone="neutral">
                    {t("无变化")} {report.summary.unchangedCount}
                  </Badge>
                  {report.summary.incomparableCount > 0 && (
                    <Badge tone="neutral">{t("无法比较")} {report.summary.incomparableCount}</Badge>
                  )}
                </div>
              </div>

              <div className="flex items-center gap-1.5">
                <Select<TaskCompareSortKey>
                  ariaLabel={t("排序方式")}
                  value={sortBy}
                  onChange={setSortBy}
                  className="w-auto min-w-[136px] py-1.5 text-xs"
                  options={[
                    { value: "original", label: t("原始顺序") },
                    { value: "delayDelta", label: t("按延迟差值") },
                    { value: "downDelta", label: t("按下载差值") },
                    { value: "upDelta", label: t("按上传差值") },
                    { value: "lossDelta", label: t("按丢包差值") },
                    { value: "unlockDelta", label: t("按解锁变化") },
                    { value: "diffKind", label: t("按差异类型") },
                    { value: "name", label: t("按节点名称") },
                  ]}
                />
                <button
                  type="button"
                  onClick={() =>
                    setSortDir((d) => (d === "asc" ? "desc" : "asc"))
                  }
                  aria-label={t("切换排序方向")}
                  className="btn-secondary inline-flex h-8 w-8 items-center justify-center rounded-xl"
                >
                  {sortDir === "asc" ? (
                    <ArrowUp className="h-3.5 w-3.5" />
                  ) : (
                    <ArrowDown className="h-3.5 w-3.5" />
                  )}
                </button>
              </div>
            </div>

            {displayedRows.length === 0 ? (
              <div className="p-6 text-center text-xs text-[var(--muted)]">
                {onlyDiff
                  ? t("两次测试结果无显著差异。")
                  : t("没有匹配的对比节点。")}
              </div>
            ) : (
              <PagedList
                key={JSON.stringify([
                  taskAId,
                  taskBId,
                  backendA,
                  backendB,
                  onlyDiff,
                  search,
                  sortBy,
                  sortDir,
                ])}
                items={displayedRows}
                pageSize={50}
              >
                {(page) => (
                  <div className="overflow-x-auto">
                    <table className="w-full min-w-[820px] border-collapse text-left text-xs">
                      <thead>
                        <tr className="border-b border-[var(--line)] bg-[var(--surface-2)]/45 text-[11px] font-semibold text-[var(--muted)]">
                          <th className="px-4 py-2.5">{t("代理节点")}</th>
                          <th className="px-3 py-2.5">{t("状态")}</th>
                          <th className="px-3 py-2.5">
                            {t("延迟")} ({labelA} → {labelB})
                          </th>
                          <th className="px-3 py-2.5">{t("丢包")}</th>
                          <th className="px-3 py-2.5">{t("下载速度")}</th>
                          <th className="px-3 py-2.5">{t("上传速度")}</th>
                          <th className="px-3 py-2.5">{t("解锁变化")}</th>
                        </tr>
                      </thead>
                      <tbody className="divide-y divide-[var(--line)]">
                        {page.map((row) => (
                          <tr
                            key={row.matchKey}
                            className="transition-colors hover:bg-[var(--surface-2)]/35"
                          >
                            <td className="max-w-[240px] px-4 py-2.5">
                              <div className="truncate font-semibold text-[var(--ink)]">
                                <FlagText text={row.name} size="sm" />
                              </div>
                              <div className="mt-1 flex flex-wrap items-center gap-1.5">
                                {row.protocol && (
                                  <span className="font-mono text-[10px] uppercase text-[var(--muted)]">
                                    {row.protocol}
                                  </span>
                                )}
                                {(row.a?.route || row.b?.route) && !row.ambiguous && (() => {
                                  const quick = summarizeRouteDiffPair(
                                    row.a?.route,
                                    row.b?.route,
                                    report.backendA,
                                    report.backendB
                                  );
                                  const quickStatus = routeQuickStatus(quick);
                                  const pillClass =
                                    quickStatus.tone === "warn"
                                      ? "border-[var(--warn-line)] bg-[var(--warn-soft)] text-[var(--warn)] hover:bg-[var(--warn-soft)]/80"
                                      : quickStatus.tone === "ok"
                                        ? "border-[var(--ok-line)] bg-[var(--ok-soft)] text-[var(--ok)] hover:bg-[var(--ok-soft)]/80"
                                        : "border-[var(--brand-line)] bg-[var(--brand-soft)] text-[var(--brand-ink)] hover:bg-[var(--brand-soft)]/80";
                                  return (
                                    <button
                                      type="button"
                                      onClick={() => focusRouteNode(row.matchKey)}
                                      className={`inline-flex items-center gap-1 rounded-md border px-1.5 py-0.5 text-[10.5px] font-semibold transition-colors ${pillClass}`}
                                    >
                                      <Route className="h-3 w-3" />
                                      <span>{quickStatus.pillLabel}</span>
                                    </button>
                                  );
                                })()}
                              </div>
                            </td>
                            <td className="px-3 py-2.5">{row.ambiguous ? <Badge tone="warn">{t("同名未匹配")}</Badge> : diffBadge(row.diffKind)}</td>
                            <td className="px-3 py-2.5 tabular-nums">
                              <div className="text-[var(--ink-2)]">
                                {row.a?.latencyMs !== null && row.a?.latencyMs !== undefined
                                  ? `${Math.round(row.a.latencyMs)}`
                                  : "—"}{" "}
                                →{" "}
                                {row.b?.latencyMs !== null && row.b?.latencyMs !== undefined
                                  ? `${Math.round(row.b.latencyMs)} ms`
                                  : "—"}
                              </div>
                              {row.delayDeltaMs !== null && (
                                <div
                                  className={`text-[11px] ${deltaToneClass(row.delayDeltaMs, false)}`}
                                >
                                  {formatSigned(row.delayDeltaMs, "ms", 0)}
                                </div>
                              )}
                            </td>
                            <td className="px-3 py-2.5 tabular-nums">
                              <div className="text-[var(--ink-2)]">
                                {row.a?.lossPercent !== null &&
                                row.a?.lossPercent !== undefined
                                  ? `${Number(row.a.lossPercent.toFixed(1))}%`
                                  : "—"}{" "}
                                →{" "}
                                {row.b?.lossPercent !== null &&
                                row.b?.lossPercent !== undefined
                                  ? `${Number(row.b.lossPercent.toFixed(1))}%`
                                  : "—"}
                              </div>
                              {row.lossDelta !== null && (
                                <div
                                  className={`text-[11px] ${deltaToneClass(row.lossDelta, false)}`}
                                >
                                  {formatSigned(
                                    row.lossDelta,
                                    "%",
                                    Math.abs(row.lossDelta % 1) > 0.05 ? 1 : 0
                                  )}
                                </div>
                              )}
                            </td>
                            <td className="px-3 py-2.5 tabular-nums">
                              <div className="text-[var(--ink-2)]">
                                {row.a?.downloadMbps !== null && row.a?.downloadMbps !== undefined
                                  ? row.a.downloadMbps.toFixed(1)
                                  : "—"}{" "}
                                →{" "}
                                {row.b?.downloadMbps !== null && row.b?.downloadMbps !== undefined
                                  ? `${row.b.downloadMbps.toFixed(1)} Mbps`
                                  : "—"}
                              </div>
                              {row.downDeltaMbps !== null && (
                                <div
                                  className={`text-[11px] ${deltaToneClass(row.downDeltaMbps, true)}`}
                                >
                                  {formatSigned(row.downDeltaMbps, "Mbps", 1)}
                                </div>
                              )}
                              {peakChange(row.a?.downloadPeakMbps, row.b?.downloadPeakMbps, row.downPeakDeltaMbps)}
                            </td>
                            <td className="px-3 py-2.5 tabular-nums">
                              <div className="text-[var(--ink-2)]">
                                {row.a?.uploadMbps !== null && row.a?.uploadMbps !== undefined
                                  ? row.a.uploadMbps.toFixed(1)
                                  : "—"}{" "}
                                →{" "}
                                {row.b?.uploadMbps !== null && row.b?.uploadMbps !== undefined
                                  ? `${row.b.uploadMbps.toFixed(1)} Mbps`
                                  : "—"}
                              </div>
                              {row.upDeltaMbps !== null && (
                                <div
                                  className={`text-[11px] ${deltaToneClass(row.upDeltaMbps, true)}`}
                                >
                                  {formatSigned(row.upDeltaMbps, "Mbps", 1)}
                                </div>
                              )}
                              {peakChange(row.a?.uploadPeakMbps, row.b?.uploadPeakMbps, row.upPeakDeltaMbps)}
                            </td>
                            <td className="px-3 py-2.5">
                              {row.gainedUnlocks.length === 0 &&
                              row.lostUnlocks.length === 0 ? (
                                <span className="text-[var(--muted)]">—</span>
                              ) : (
                                <div className="flex flex-wrap gap-1">
                                  {row.gainedUnlocks.map((id) => (
                                    <Badge key={`+${id}`} tone="ok">
                                      +{unlockLabel(id)}
                                    </Badge>
                                  ))}
                                  {row.lostUnlocks.map((id) => (
                                    <Badge key={`-${id}`} tone="bad">
                                      -{unlockLabel(id)}
                                    </Badge>
                                  ))}
                                </div>
                              )}
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}
              </PagedList>
            )}
          </Card>
        </>
      )}
    </div>
  );
}
