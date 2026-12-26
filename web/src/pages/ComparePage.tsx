import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  ArrowDown,
  ArrowLeftRight,
  ArrowUp,
  ArrowUpRight,
  ChevronRight,
  Columns3,
  GitCompareArrows,
  Loader2,
  RefreshCw,
  Route,
  X,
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
  DEFAULT_SPEED_UNIT,
  formatSpeedCompactNumber,
  mbpsToDisplayValue,
  normalizeSpeedUnit,
  type SpeedUnit,
} from "@/lib/speedUnit";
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
  SegmentedControl,
  Select,
  Skeleton,
} from "@/components/ui";
import type { TaskResult, TaskStatus } from "@/types/api";

const VALID_SORT_KEYS: readonly TaskCompareSortKey[] = [
  "original",
  "name",
  "delayDelta",
  "downDelta",
  "upDelta",
  "lossDelta",
  "unlockDelta",
  "diffKind",
];

const VALID_DIFF_KINDS: readonly TaskCompareDiffKind[] = [
  "changed",
  "added",
  "removed",
  "unchanged",
  "incomparable",
];

const PREF_SPEED_UNIT = "shione-speed-unit";

function readStoredSpeedUnit(): SpeedUnit | null {
  try {
    if (typeof window !== "undefined" && window.localStorage) {
      const raw = window.localStorage.getItem(PREF_SPEED_UNIT);
      if (raw === "MB/s" || raw === "Mbps") return raw;
    }
  } catch {
    // ignore storage errors
  }
  return null;
}

function writeStoredSpeedUnit(unit: SpeedUnit): void {
  try {
    if (typeof window !== "undefined" && window.localStorage) {
      window.localStorage.setItem(PREF_SPEED_UNIT, unit);
    }
  } catch {
    // ignore storage errors
  }
}

interface CompareUiSnapshot {
  diffKinds: TaskCompareDiffKind[];
  search: string;
  sortBy: TaskCompareSortKey;
  sortDir: "asc" | "desc";
  speedUnit: SpeedUnit;
  selectedRouteKey: string;
}

function parseDiffParam(raw: string | null): TaskCompareDiffKind[] | null {
  if (raw === null) return null;
  if (raw === "1" || raw === "true") {
    return ["changed", "added", "removed"];
  }
  const parts = raw
    .split(",")
    .map((s) => s.trim())
    .filter((s): s is TaskCompareDiffKind =>
      (VALID_DIFF_KINDS as readonly string[]).includes(s)
    );
  return Array.from(new Set(parts));
}

// In-memory session persistence scoped by `${accountId}|${activeGroup}|${pairKey}`
// (with same-scope `__last__` fallback) so returning from other pages restores
// filters/search/unit without leaking across accounts/spaces or writing searches to storage.
const compareUiSession = new Map<string, CompareUiSnapshot>();

function compareSessionScope(
  accountId: string | undefined,
  activeGroup: string
): string {
  return `${accountId || ""}|${activeGroup || ""}`;
}

function isCompareHash(hash: string): boolean {
  return /^#\/?compare(?:[/?]|$)/i.test(hash);
}

function hashMatchesPair(
  hash: string,
  taskAId: string,
  taskBId: string
): boolean {
  if (!isCompareHash(hash)) return false;
  const hashQuery = hash.split("?")[1] || "";
  const params = new URLSearchParams(hashQuery);
  return (
    (params.get("a") || "").trim() === taskAId &&
    (params.get("b") || "").trim() === taskBId
  );
}

function readInitialCompareUi(
  scopeKey: string,
  taskAId: string,
  taskBId: string,
  hash: string = window.location.hash
): CompareUiSnapshot {
  const pairKey = `${taskAId}:${taskBId}`;
  const hashQuery = hashMatchesPair(hash, taskAId, taskBId)
    ? hash.split("?")[1] || ""
    : "";
  const params = new URLSearchParams(hashQuery);
  const cached =
    compareUiSession.get(`${scopeKey}|${pairKey}`) ||
    compareUiSession.get(`${scopeKey}|__last__`);

  const hasExplicitUrlViewParams =
    params.has("diff") ||
    params.has("sort") ||
    params.has("dir") ||
    params.has("unit");
  const viewFallback = hasExplicitUrlViewParams ? undefined : cached;

  const parsedDiff = parseDiffParam(params.get("diff"));
  const diffKinds: TaskCompareDiffKind[] =
    parsedDiff !== null ? parsedDiff : viewFallback?.diffKinds ?? [];

  const rawSort = params.get("sort") as TaskCompareSortKey | null;
  const sortBy: TaskCompareSortKey =
    rawSort && VALID_SORT_KEYS.includes(rawSort)
      ? rawSort
      : viewFallback?.sortBy ?? "original";

  const rawDir = params.get("dir");
  const sortDir: "asc" | "desc" =
    rawDir === "desc" || rawDir === "asc"
      ? rawDir
      : viewFallback?.sortDir ?? "asc";

  const rawUnit = params.get("unit");
  const speedUnit: SpeedUnit = rawUnit
    ? normalizeSpeedUnit(rawUnit)
    : viewFallback?.speedUnit ?? readStoredSpeedUnit() ?? DEFAULT_SPEED_UNIT;

  return {
    diffKinds,
    search: cached?.search ?? "",
    sortBy,
    sortDir,
    speedUnit,
    selectedRouteKey: cached?.selectedRouteKey ?? "",
  };
}

interface CompareUiState extends CompareUiSnapshot {
  hydrationKey: string;
}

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

function formatSignedSpeed(
  deltaMbps: number | null,
  speedUnit: SpeedUnit,
  includeUnit = true
): string {
  if (deltaMbps === null || !Number.isFinite(deltaMbps)) return "—";
  const sign = deltaMbps < 0 ? -1 : 1;
  const converted = sign * mbpsToDisplayValue(Math.abs(deltaMbps), speedUnit);
  const digits = speedUnit === "MB/s" && Math.abs(converted) < 10 ? 2 : 1;
  return formatSigned(converted, includeUnit ? speedUnit : "", digits);
}

function formatSpeedVal(
  valMbps: number | null | undefined,
  speedUnit: SpeedUnit
): string {
  if (valMbps === null || valMbps === undefined || !Number.isFinite(valMbps)) {
    return "—";
  }
  return formatSpeedCompactNumber(valMbps, speedUnit);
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

function peakChange(
  a: number | null | undefined,
  b: number | null | undefined,
  delta: number | null,
  speedUnit: SpeedUnit
) {
  if (a == null && b == null) return null;
  return (
    <div className="mt-1 text-[11px] tabular-nums text-[var(--muted)]">
      {t("峰值")} {formatSpeedVal(a, speedUnit)} → {formatSpeedVal(b, speedUnit)}{" "}
      {speedUnit}
      {delta !== null && (
        <span className={deltaToneClass(delta, true)}>
          {" "}
          ({formatSignedSpeed(delta, speedUnit, false)})
        </span>
      )}
    </div>
  );
}

function CompareScrollTable({ children }: { children: React.ReactNode }) {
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
    if (el.firstElementChild) ro.observe(el.firstElementChild);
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
  const { activeGroup, account } = useApp();
  const scopeKey = compareSessionScope(account?.id, activeGroup);
  const pairKey = `${taskAId}:${taskBId}`;
  const sessionKey = `${scopeKey}|${pairKey}`;
  const lastSessionKey = `${scopeKey}|__last__`;
  const [navSeq, setNavSeq] = useState(0);
  const hydrationKey = `${sessionKey}|${navSeq}`;

  const [historyTasks, setHistoryTasks] = useState<TaskStatus[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [statusA, setStatusA] = useState<TaskStatus | null>(null);
  const [statusB, setStatusB] = useState<TaskStatus | null>(null);
  const [resultA, setResultA] = useState<TaskResult | null>(null);
  const [resultB, setResultB] = useState<TaskResult | null>(null);

  const [backendA, setBackendA] = useState("");
  const [backendB, setBackendB] = useState("");
  const [uiState, setUiState] = useState<CompareUiState>(() => ({
    hydrationKey,
    ...readInitialCompareUi(scopeKey, taskAId, taskBId),
  }));
  const { diffKinds, search, sortBy, sortDir, speedUnit, selectedRouteKey } =
    uiState;
  const routeDiffRef = useRef<HTMLElement | null>(null);

  const toggleDiffKind = useCallback((kind: TaskCompareDiffKind) => {
    setUiState((prev) => {
      const exists = prev.diffKinds.includes(kind);
      return {
        ...prev,
        diffKinds: exists
          ? prev.diffKinds.filter((k) => k !== kind)
          : [...prev.diffKinds, kind],
      };
    });
  }, []);
  const clearDiffKinds = useCallback(() => {
    setUiState((prev) => ({ ...prev, diffKinds: [] }));
  }, []);
  const setSearch = useCallback((next: string) => {
    setUiState((prev) => ({ ...prev, search: next }));
  }, []);
  const setSortBy = useCallback((next: TaskCompareSortKey) => {
    setUiState((prev) => ({ ...prev, sortBy: next }));
  }, []);
  const setSortDir = useCallback(
    (next: "asc" | "desc" | ((prev: "asc" | "desc") => "asc" | "desc")) => {
      setUiState((prev) => ({
        ...prev,
        sortDir: typeof next === "function" ? next(prev.sortDir) : next,
      }));
    },
    []
  );
  const setSpeedUnit = useCallback((next: SpeedUnit) => {
    writeStoredSpeedUnit(next);
    setUiState((prev) => ({ ...prev, speedUnit: next }));
  }, []);
  const setSelectedRouteKey = useCallback((next: string) => {
    setUiState((prev) => ({ ...prev, selectedRouteKey: next }));
  }, []);

  // Track external hashchange/popstate navigation so URL query params are re-hydrated
  // even when ComparePage stays mounted across pair or back/forward transitions.
  useEffect(() => {
    const onNav = () => {
      if (!isCompareHash(window.location.hash)) return;
      setNavSeq((n) => n + 1);
    };
    window.addEventListener("hashchange", onNav);
    window.addEventListener("popstate", onNav);
    return () => {
      window.removeEventListener("hashchange", onNav);
      window.removeEventListener("popstate", onNav);
    };
  }, []);

  // Re-hydrate UI state first whenever pair, account/space scope, or URL navigation changes;
  // persistence below is gated on `uiState.hydrationKey === hydrationKey` to skip stale write-backs.
  useEffect(() => {
    if (uiState.hydrationKey === hydrationKey) return;
    if (
      isCompareHash(window.location.hash) &&
      !hashMatchesPair(window.location.hash, taskAId, taskBId)
    ) {
      return;
    }
    const next = readInitialCompareUi(scopeKey, taskAId, taskBId);
    setUiState({ hydrationKey, ...next });
  }, [hydrationKey, scopeKey, taskAId, taskBId, uiState.hydrationKey]);

  // Persist compare filters/unit/sort in scoped session cache and non-sensitive options in hash URL
  useEffect(() => {
    if (uiState.hydrationKey !== hydrationKey) return;
    const snap: CompareUiSnapshot = {
      diffKinds,
      search,
      sortBy,
      sortDir,
      speedUnit,
      selectedRouteKey,
    };
    compareUiSession.set(sessionKey, snap);
    compareUiSession.set(lastSessionKey, snap);

    if (!taskAId && !taskBId) return;
    if (!hashMatchesPair(window.location.hash, taskAId, taskBId)) return;
    const params = new URLSearchParams();
    if (taskAId) params.set("a", taskAId);
    if (taskBId) params.set("b", taskBId);
    if (diffKinds.length > 0) params.set("diff", diffKinds.join(","));
    if (sortBy !== "original") params.set("sort", sortBy);
    if (sortDir !== "asc") params.set("dir", sortDir);
    if (speedUnit !== DEFAULT_SPEED_UNIT) params.set("unit", speedUnit);
    const nextHash = `#compare?${params.toString()}`;
    if (window.location.hash !== nextHash) {
      const url = new URL(window.location.href);
      url.hash = nextHash;
      window.history.replaceState(null, "", url);
    }
  }, [
    hydrationKey,
    sessionKey,
    lastSessionKey,
    taskAId,
    taskBId,
    uiState.hydrationKey,
    diffKinds,
    search,
    sortBy,
    sortDir,
    speedUnit,
    selectedRouteKey,
  ]);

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
    if (diffKinds.length > 0) params.set("diff", diffKinds.join(","));
    if (sortBy !== "original") params.set("sort", sortBy);
    if (sortDir !== "asc") params.set("dir", sortDir);
    if (speedUnit !== DEFAULT_SPEED_UNIT) params.set("unit", speedUnit);
    navigateTo(`compare?${params.toString()}`);
  };

  const report = useMemo(() => {
    if (!resultA || !resultB) return null;
    return buildTaskComparison(resultA, resultB, { backendA, backendB });
  }, [resultA, resultB, backendA, backendB]);

  const displayedRows = useMemo(() => {
    if (!report) return [];
    const sorted = filterAndSortTaskCompareRows(report.rows, {
      onlyDiff: false,
      search,
      sortBy,
      sortDir,
    });
    if (diffKinds.length === 0) return sorted;
    return sorted.filter((row) => diffKinds.includes(row.diffKind));
  }, [report, diffKinds, search, sortBy, sortDir]);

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
        title={t("双任务历史对比")}
        actions={
          taskAId && taskBId ? (
            <button
              type="button"
              onClick={() => void loadPair()}
              className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3 py-2 text-xs font-medium"
            >
              <RefreshCw className="h-3.5 w-3.5" />
              {t("刷新")}
            </button>
          ) : undefined
        }
      />

      {/* Sleek Compact A ⇄ B Comparison Bar (Selectors + Integrated Summary Strip) */}
      <div className="card-surface rounded-xl px-4 py-3.5 sm:px-5">
        <div className="grid grid-cols-1 gap-2.5 md:grid-cols-[minmax(0,1fr)_auto_minmax(0,1fr)] md:items-end">
          <div className="space-y-1">
            <div className="flex items-center justify-between gap-2 text-xs">
              <span className="inline-flex flex-wrap items-center gap-1.5 font-medium text-[var(--ink-2)]">
                <span className="inline-flex h-4 w-4 items-center justify-center rounded bg-[var(--surface-2)] font-mono text-[10px] font-bold text-[var(--ink)]">
                  A
                </span>
                <span>{t("基准任务")}</span>
                {isDiagnosticMode(diagModeA) && (
                  <span className="text-[11px] text-[var(--brand-ink)]">
                    · {t(diagnosticLabels[diagModeA])}
                  </span>
                )}
              </span>
              <div className="flex items-center gap-1.5">
                {taskAId && (
                  <a
                    href={`#task/${encodeURIComponent(taskAId)}`}
                    className="inline-flex items-center gap-0.5 text-[11px] font-medium text-[var(--muted)] hover:text-[var(--brand-ink)]"
                  >
                    <span>{t("查看报告")}</span>
                    <ArrowUpRight className="h-3 w-3" />
                  </a>
                )}
                {resultA && (resultA.backends || []).length > 1 && (
                  <Select
                    ariaLabel={t("任务 A 测速后端")}
                    value={backendA}
                    onChange={setBackendA}
                    className="w-auto min-w-[112px] py-1 text-[11px]"
                    options={(resultA.backends || []).map((bid) => ({
                      value: bid,
                      label: resultA.backend_names?.[bid] || bid,
                    }))}
                  />
                )}
              </div>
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
              className="btn-ghost inline-flex h-9 items-center justify-center gap-1.5 rounded-lg px-2.5 text-xs font-medium text-[var(--muted)] hover:text-[var(--brand-ink)] md:w-9 md:px-0"
            >
              <ArrowLeftRight className="h-4 w-4" />
              <span className="md:hidden">{t("互换基准")}</span>
            </button>
          </div>

          <div className="space-y-1">
            <div className="flex items-center justify-between gap-2 text-xs">
              <span className="inline-flex flex-wrap items-center gap-1.5 font-medium text-[var(--ink-2)]">
                <span className="inline-flex h-4 w-4 items-center justify-center rounded bg-[var(--brand-soft)] font-mono text-[10px] font-bold text-[var(--brand-ink)]">
                  B
                </span>
                <span>{t("对比任务")}</span>
                {isDiagnosticMode(diagModeB) && (
                  <span className="text-[11px] text-[var(--brand-ink)]">
                    · {t(diagnosticLabels[diagModeB])}
                  </span>
                )}
              </span>
              <div className="flex items-center gap-1.5">
                {taskBId && (
                  <a
                    href={`#task/${encodeURIComponent(taskBId)}`}
                    className="inline-flex items-center gap-0.5 text-[11px] font-medium text-[var(--muted)] hover:text-[var(--brand-ink)]"
                  >
                    <span>{t("查看报告")}</span>
                    <ArrowUpRight className="h-3 w-3" />
                  </a>
                )}
                {resultB && (resultB.backends || []).length > 1 && (
                  <Select
                    ariaLabel={t("任务 B 测速后端")}
                    value={backendB}
                    onChange={setBackendB}
                    className="w-auto min-w-[112px] py-1 text-[11px]"
                    options={(resultB.backends || []).map((bid) => ({
                      value: bid,
                      label: resultB.backend_names?.[bid] || bid,
                    }))}
                  />
                )}
              </div>
            </div>
            <Select
              ariaLabel={t("选择对比任务 B")}
              value={taskBId}
              onChange={(val) => updatePair(taskAId, val)}
              options={taskOptions}
            />
          </div>
        </div>

        {/* Integrated Compact Delta Summary Strip */}
        {!loading && report && (
          <div className="mt-3.5 border-t border-[var(--line)] pt-3">
            {isRouteOnlyCompare ? (
              <div className="grid grid-cols-2 gap-x-5 gap-y-2.5 lg:grid-cols-4">
                <div className="tabular-nums">
                  <div className="text-[11px] text-[var(--muted)]">
                    {t("观测成功节点")}
                  </div>
                  <div className="mt-0.5 flex items-baseline gap-1.5 text-sm font-semibold text-[var(--ink)]">
                    <span>
                      {report.summary.healthyA} → {report.summary.healthyB}
                    </span>
                    <span
                      className={`text-xs ${deltaToneClass(report.summary.healthyDelta, true)}`}
                    >
                      {formatSigned(report.summary.healthyDelta, "", 0)}
                    </span>
                  </div>
                </div>
                <div className="tabular-nums">
                  <div className="text-[11px] text-[var(--muted)]">
                    {t("匹配节点")}
                  </div>
                  <div className="mt-0.5 flex items-baseline gap-1.5 text-sm font-semibold text-[var(--ink)]">
                    <span>{report.summary.matchedCount}</span>
                    <span className="text-xs font-normal text-[var(--muted)]">
                      +{report.summary.addedCount} / -{report.summary.removedCount}
                    </span>
                  </div>
                </div>
                <div className="tabular-nums">
                  <div className="text-[11px] text-[var(--muted)]">
                    {t("路由变化节点")}
                  </div>
                  <div className="mt-0.5 flex items-baseline gap-1.5 text-sm font-semibold text-[var(--brand-ink)]">
                    <span>{report.summary.changedCount}</span>
                    <span className="text-xs font-normal text-[var(--muted)]">
                      {t("无变化")} {report.summary.unchangedCount}
                    </span>
                  </div>
                </div>
                <div className="tabular-nums">
                  <div className="text-[11px] text-[var(--muted)]">
                    {t("无法比较")}
                  </div>
                  <div className="mt-0.5 text-sm font-semibold text-[var(--ink)]">
                    {report.summary.incomparableCount}
                  </div>
                </div>
              </div>
            ) : (
              <div className="grid grid-cols-2 gap-x-5 gap-y-2.5 sm:grid-cols-3 lg:grid-cols-5">
                <div className="tabular-nums">
                  <div className="text-[11px] text-[var(--muted)]">
                    {hasAnyRoute ? t("观测成功节点") : t("可用节点")}
                  </div>
                  <div className="mt-0.5 flex items-baseline gap-1.5 text-sm font-semibold text-[var(--ink)]">
                    <span>
                      {report.summary.healthyA} → {report.summary.healthyB}
                    </span>
                    <span
                      className={`text-xs ${deltaToneClass(report.summary.healthyDelta, true)}`}
                    >
                      {formatSigned(report.summary.healthyDelta, "", 0)}
                    </span>
                  </div>
                </div>

                <div className="tabular-nums">
                  <div className="text-[11px] text-[var(--muted)]">
                    {t("平均延迟")}
                  </div>
                  <div className="mt-0.5 flex flex-wrap items-baseline gap-1.5 text-sm font-semibold text-[var(--ink)]">
                    <span>
                      {report.summary.avgLatencyA !== null
                        ? `${Math.round(report.summary.avgLatencyA)}`
                        : "—"}{" "}
                      →{" "}
                      {report.summary.avgLatencyB !== null
                        ? `${Math.round(report.summary.avgLatencyB)} ms`
                        : "—"}
                    </span>
                    <span
                      className={`text-xs ${deltaToneClass(report.summary.avgLatencyDelta, false)}`}
                    >
                      {formatSigned(report.summary.avgLatencyDelta, "ms", 0)}
                    </span>
                  </div>
                </div>

                <div className="tabular-nums">
                  <div className="text-[11px] text-[var(--muted)]">
                    {t("平均 / 峰值下载")}
                  </div>
                  <div className="mt-0.5 flex flex-wrap items-baseline gap-1.5 text-sm font-semibold text-[var(--ink)]">
                    <span>
                      {formatSpeedVal(report.summary.avgDownA, speedUnit)} →{" "}
                      {report.summary.avgDownB !== null
                        ? `${formatSpeedVal(report.summary.avgDownB, speedUnit)} ${speedUnit}`
                        : "—"}
                    </span>
                    <span
                      className={`text-xs ${deltaToneClass(report.summary.avgDownDelta, true)}`}
                    >
                      {formatSignedSpeed(report.summary.avgDownDelta, speedUnit)}
                    </span>
                  </div>
                </div>

                <div className="tabular-nums">
                  <div className="text-[11px] text-[var(--muted)]">
                    {t("平均 / 峰值上传")}
                  </div>
                  <div className="mt-0.5 flex flex-wrap items-baseline gap-1.5 text-sm font-semibold text-[var(--ink)]">
                    <span>
                      {formatSpeedVal(report.summary.avgUpA, speedUnit)} →{" "}
                      {report.summary.avgUpB !== null
                        ? `${formatSpeedVal(report.summary.avgUpB, speedUnit)} ${speedUnit}`
                        : "—"}
                    </span>
                    <span
                      className={`text-xs ${deltaToneClass(report.summary.avgUpDelta, true)}`}
                    >
                      {formatSignedSpeed(report.summary.avgUpDelta, speedUnit)}
                    </span>
                  </div>
                </div>

                <div className="tabular-nums">
                  <div className="text-[11px] text-[var(--muted)]">
                    {t("流媒体通过项")}
                  </div>
                  <div className="mt-0.5 flex items-baseline gap-1.5 text-sm font-semibold text-[var(--ink)]">
                    <span>
                      {report.summary.unlockPassA} → {report.summary.unlockPassB}
                    </span>
                    <span
                      className={`text-xs ${deltaToneClass(report.summary.unlockPassDelta, true)}`}
                    >
                      {formatSigned(report.summary.unlockPassDelta, "", 0)}
                    </span>
                  </div>
                </div>
              </div>
            )}
          </div>
        )}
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
          {/* Full-Width Hop-by-Hop Route Diff Workspace */}
          {hasAnyRoute && (
            <section
              ref={routeDiffRef}
              className="diag-canvas space-y-4 rounded-xl p-4 sm:p-5"
              aria-label={t("全宽逐跳路由 Diff 对照")}
            >
              <div className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--line)] pb-3">
                <div className="flex min-w-0 items-center gap-2">
                  <GitCompareArrows className="h-4 w-4 shrink-0 text-[var(--brand)]" />
                  <h2 className="text-sm font-semibold text-[var(--ink)] sm:text-[15px]">
                    {t("逐跳路由 Diff 对照")}
                  </h2>
                </div>
                {routeRows.length > 0 && (
                  <span className="text-xs text-[var(--muted)] tabular-nums">
                    {t("{0} 个路由节点", routeRows.length)}
                  </span>
                )}
              </div>

              {routeRows.length === 0 ? (
                <div className="py-6 text-center text-xs text-[var(--muted)]">
                  <p>
                    {diffKinds.length > 0 || search.trim()
                      ? t("当前筛选条件下暂无可展示的路由差异节点。")
                      : t("存在同名未匹配节点，无法自动配对逐跳路由对比。")}
                  </p>
                  {(diffKinds.length > 0 || search.trim()) && (
                    <button
                      type="button"
                      onClick={() => {
                        clearDiffKinds();
                        setSearch("");
                      }}
                      className="btn-secondary mt-3 rounded-lg px-3.5 py-1.5 text-xs font-medium"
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

          {/* Filter & Sort Toolbar (Clickable Summary Quick-Filter Toggles) */}
          <Card noPadding>
            <div className="flex flex-col gap-2.5 border-b border-[var(--line)] px-4 py-3 sm:flex-row sm:flex-wrap sm:items-center sm:justify-between sm:px-5">
              <div className="flex flex-wrap items-center gap-2">
                <SearchInput
                  size="sm"
                  value={search}
                  onChange={setSearch}
                  placeholder={t("搜索节点名称或协议…")}
                  containerClassName="w-full sm:w-52"
                />
                <div
                  className="flex flex-wrap items-center gap-1.5 text-xs tabular-nums"
                  role="group"
                  aria-label={t("按差异类型")}
                >
                  {(
                    [
                      {
                        kind: "changed" as const,
                        label: t("变化"),
                        count: report.summary.changedCount,
                        dot: "bg-[var(--info)]",
                        activeCls:
                          "border-[var(--info-line)] bg-[var(--info-soft)] text-[var(--info)]",
                      },
                      {
                        kind: "added" as const,
                        label: t("新增"),
                        count: report.summary.addedCount,
                        dot: "bg-[var(--ok)]",
                        activeCls:
                          "border-[var(--ok-line)] bg-[var(--ok-soft)] text-[var(--ok)]",
                      },
                      {
                        kind: "removed" as const,
                        label: t("移除"),
                        count: report.summary.removedCount,
                        dot: "bg-[var(--bad)]",
                        activeCls:
                          "border-[var(--bad-line)] bg-[var(--bad-soft)] text-[var(--bad)]",
                      },
                      {
                        kind: "unchanged" as const,
                        label: t("无变化"),
                        count: report.summary.unchangedCount,
                        dot: "bg-[var(--muted)]",
                        activeCls:
                          "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]",
                      },
                      ...(report.summary.incomparableCount > 0
                        ? [
                            {
                              kind: "incomparable" as const,
                              label: t("无法比较"),
                              count: report.summary.incomparableCount,
                              dot: "bg-[var(--warn)]",
                              activeCls:
                                "border-[var(--warn-line)] bg-[var(--warn-soft)] text-[var(--warn)]",
                            },
                          ]
                        : []),
                    ]
                  ).map((item) => {
                    const active = diffKinds.includes(item.kind);
                    return (
                      <button
                        key={item.kind}
                        type="button"
                        aria-pressed={active}
                        onClick={() => toggleDiffKind(item.kind)}
                        className={`inline-flex items-center gap-1.5 rounded-md border px-2 py-1 text-xs font-medium transition-colors ${
                          active
                            ? item.activeCls
                            : "border-[var(--line)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--line-strong)] hover:text-[var(--ink)]"
                        }`}
                      >
                        <span
                          aria-hidden="true"
                          className={`h-1.5 w-1.5 rounded-full ${item.dot}`}
                        />
                        <span>{item.label}</span>
                        <span className="opacity-75">{item.count}</span>
                      </button>
                    );
                  })}
                  {diffKinds.length > 0 && (
                    <button
                      type="button"
                      onClick={clearDiffKinds}
                      className="btn-ghost inline-flex items-center gap-1 rounded-md px-2 py-1 text-xs font-medium text-[var(--muted)] hover:text-[var(--ink)]"
                    >
                      <X className="h-3 w-3" />
                      <span>{t("重置筛选")}</span>
                    </button>
                  )}
                </div>
              </div>

              <div className="flex flex-wrap items-center gap-1.5">
                {!isRouteOnlyCompare && (
                  <SegmentedControl<SpeedUnit>
                    size="sm"
                    ariaLabel={t("速度单位")}
                    value={speedUnit}
                    onChange={setSpeedUnit}
                    options={[
                      { value: "MB/s", label: "MB/s" },
                      { value: "Mbps", label: "Mbps" },
                    ]}
                  />
                )}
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
                  className="btn-secondary inline-flex h-8 w-8 items-center justify-center rounded-lg"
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
                {diffKinds.length > 0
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
                  diffKinds,
                  search,
                  sortBy,
                  sortDir,
                ])}
                items={displayedRows}
                pageSize={50}
              >
                {(page) => (
                  <>
                    {/* Mobile responsive compare rows: flat 2-column key-value layout */}
                    <div className="divide-y divide-[var(--line)] md:hidden">
                      {page.map((row) => (
                        <div key={row.matchKey} className="space-y-2.5 px-4 py-3 text-xs">
                          <div className="flex items-start justify-between gap-2">
                            <div className="min-w-0 flex-1">
                              <div className="truncate text-sm font-semibold text-[var(--ink)]">
                                <FlagText text={row.name} size="sm" />
                              </div>
                              <div className="mt-0.5 flex flex-wrap items-center gap-1.5">
                                {row.protocol && (
                                  <span className="font-mono text-[10.5px] uppercase text-[var(--muted)]">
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
                                      ? "border-[var(--warn-line)] bg-[var(--warn-soft)] text-[var(--warn)]"
                                      : quickStatus.tone === "ok"
                                        ? "border-[var(--ok-line)] bg-[var(--ok-soft)] text-[var(--ok)]"
                                        : "border-[var(--brand-line)] bg-[var(--brand-soft)] text-[var(--brand-ink)]";
                                  return (
                                    <button
                                      type="button"
                                      onClick={() => focusRouteNode(row.matchKey)}
                                      className={`inline-flex items-center gap-1 rounded-md border px-1.5 py-0.5 text-[10.5px] font-semibold ${pillClass}`}
                                    >
                                      <Route className="h-3 w-3" />
                                      <span>{quickStatus.pillLabel}</span>
                                    </button>
                                  );
                                })()}
                              </div>
                            </div>
                            <div className="shrink-0">
                              {row.ambiguous ? (
                                <Badge tone="warn">{t("同名未匹配")}</Badge>
                              ) : (
                                diffBadge(row.diffKind)
                              )}
                            </div>
                          </div>

                          <div className="grid grid-cols-2 gap-x-4 gap-y-2 tabular-nums">
                            <div>
                              <div className="text-[11px] text-[var(--muted)]">{t("延迟")}</div>
                              <div className="mt-0.5 flex flex-wrap items-baseline gap-1.5">
                                <span className="font-medium text-[var(--ink)]">
                                  {row.a?.latencyMs !== null && row.a?.latencyMs !== undefined
                                    ? `${Math.round(row.a.latencyMs)}`
                                    : "—"}{" "}
                                  →{" "}
                                  {row.b?.latencyMs !== null && row.b?.latencyMs !== undefined
                                    ? `${Math.round(row.b.latencyMs)} ms`
                                    : "—"}
                                </span>
                                {row.delayDeltaMs !== null && (
                                  <span className={`text-[11px] ${deltaToneClass(row.delayDeltaMs, false)}`}>
                                    {formatSigned(row.delayDeltaMs, "ms", 0)}
                                  </span>
                                )}
                              </div>
                            </div>

                            <div>
                              <div className="text-[11px] text-[var(--muted)]">{t("丢包")}</div>
                              <div className="mt-0.5 flex flex-wrap items-baseline gap-1.5">
                                <span className="font-medium text-[var(--ink)]">
                                  {row.a?.lossPercent !== null &&
                                  row.a?.lossPercent !== undefined
                                    ? `${Number(row.a.lossPercent.toFixed(1))}%`
                                    : "—"}{" "}
                                  →{" "}
                                  {row.b?.lossPercent !== null &&
                                  row.b?.lossPercent !== undefined
                                    ? `${Number(row.b.lossPercent.toFixed(1))}%`
                                    : "—"}
                                </span>
                                {row.lossDelta !== null && (
                                  <span className={`text-[11px] ${deltaToneClass(row.lossDelta, false)}`}>
                                    {formatSigned(
                                      row.lossDelta,
                                      "%",
                                      Math.abs(row.lossDelta % 1) > 0.05 ? 1 : 0
                                    )}
                                  </span>
                                )}
                              </div>
                            </div>

                            <div>
                              <div className="text-[11px] text-[var(--muted)]">{t("下载速度")}</div>
                              <div className="mt-0.5 flex flex-wrap items-baseline gap-1.5">
                                <span className="font-medium text-[var(--ink)]">
                                  {formatSpeedVal(row.a?.downloadMbps, speedUnit)} →{" "}
                                  {row.b?.downloadMbps !== null && row.b?.downloadMbps !== undefined
                                    ? `${formatSpeedVal(row.b.downloadMbps, speedUnit)} ${speedUnit}`
                                    : "—"}
                                </span>
                                {row.downDeltaMbps !== null && (
                                  <span className={`text-[11px] ${deltaToneClass(row.downDeltaMbps, true)}`}>
                                    {formatSignedSpeed(row.downDeltaMbps, speedUnit)}
                                  </span>
                                )}
                              </div>
                              {peakChange(
                                row.a?.downloadPeakMbps,
                                row.b?.downloadPeakMbps,
                                row.downPeakDeltaMbps,
                                speedUnit
                              )}
                            </div>

                            <div>
                              <div className="text-[11px] text-[var(--muted)]">{t("上传速度")}</div>
                              <div className="mt-0.5 flex flex-wrap items-baseline gap-1.5">
                                <span className="font-medium text-[var(--ink)]">
                                  {formatSpeedVal(row.a?.uploadMbps, speedUnit)} →{" "}
                                  {row.b?.uploadMbps !== null && row.b?.uploadMbps !== undefined
                                    ? `${formatSpeedVal(row.b.uploadMbps, speedUnit)} ${speedUnit}`
                                    : "—"}
                                </span>
                                {row.upDeltaMbps !== null && (
                                  <span className={`text-[11px] ${deltaToneClass(row.upDeltaMbps, true)}`}>
                                    {formatSignedSpeed(row.upDeltaMbps, speedUnit)}
                                  </span>
                                )}
                              </div>
                              {peakChange(
                                row.a?.uploadPeakMbps,
                                row.b?.uploadPeakMbps,
                                row.upPeakDeltaMbps,
                                speedUnit
                              )}
                            </div>
                          </div>

                          {(row.gainedUnlocks.length > 0 || row.lostUnlocks.length > 0) && (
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
                        </div>
                      ))}
                    </div>

                    {/* Desktop table with frozen first column & scroll boundary cue */}
                    <CompareScrollTable>
                      <table className="w-full min-w-[820px] border-collapse text-left text-xs">
                        <thead>
                          <tr className="border-b border-[var(--line)] bg-[var(--surface-2)]/55 text-xs font-semibold text-[var(--muted)]">
                            <th className="sticky-col-shadow sticky left-0 z-10 min-w-[180px] max-w-[260px] border-r border-[var(--line)] bg-[var(--surface)] px-4 py-2.5">
                              {t("代理节点")}
                            </th>
                            <th className="whitespace-nowrap px-3 py-2.5">{t("状态")}</th>
                            <th className="whitespace-nowrap px-3 py-2.5">
                              {t("延迟")} ({labelA} → {labelB})
                            </th>
                            <th className="whitespace-nowrap px-3 py-2.5">{t("丢包")}</th>
                            <th className="whitespace-nowrap px-3 py-2.5">
                              {t("下载速度")} ({speedUnit})
                            </th>
                            <th className="whitespace-nowrap px-3 py-2.5">
                              {t("上传速度")} ({speedUnit})
                            </th>
                            <th className="whitespace-nowrap px-3 py-2.5">{t("解锁变化")}</th>
                          </tr>
                        </thead>
                        <tbody className="divide-y divide-[var(--line)]">
                          {page.map((row) => (
                            <tr
                              key={row.matchKey}
                              className="group transition-colors hover:bg-[var(--surface-2)]/45"
                            >
                              <td className="sticky-col-shadow sticky left-0 z-10 min-w-[180px] max-w-[260px] border-r border-[var(--line)] bg-[var(--surface)] px-4 py-2.5 transition-colors group-hover:bg-[var(--surface-2)]">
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
                              <td className="whitespace-nowrap px-3 py-2.5">
                                {row.ambiguous ? (
                                  <Badge tone="warn">{t("同名未匹配")}</Badge>
                                ) : (
                                  diffBadge(row.diffKind)
                                )}
                              </td>
                              <td className="whitespace-nowrap px-3 py-2.5 tabular-nums">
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
                              <td className="whitespace-nowrap px-3 py-2.5 tabular-nums">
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
                              <td className="whitespace-nowrap px-3 py-2.5 tabular-nums">
                                <div className="text-[var(--ink-2)]">
                                  {formatSpeedVal(row.a?.downloadMbps, speedUnit)} →{" "}
                                  {row.b?.downloadMbps !== null && row.b?.downloadMbps !== undefined
                                    ? `${formatSpeedVal(row.b.downloadMbps, speedUnit)} ${speedUnit}`
                                    : "—"}
                                </div>
                                {row.downDeltaMbps !== null && (
                                  <div
                                    className={`text-[11px] ${deltaToneClass(row.downDeltaMbps, true)}`}
                                  >
                                    {formatSignedSpeed(row.downDeltaMbps, speedUnit)}
                                  </div>
                                )}
                                {peakChange(
                                  row.a?.downloadPeakMbps,
                                  row.b?.downloadPeakMbps,
                                  row.downPeakDeltaMbps,
                                  speedUnit
                                )}
                              </td>
                              <td className="whitespace-nowrap px-3 py-2.5 tabular-nums">
                                <div className="text-[var(--ink-2)]">
                                  {formatSpeedVal(row.a?.uploadMbps, speedUnit)} →{" "}
                                  {row.b?.uploadMbps !== null && row.b?.uploadMbps !== undefined
                                    ? `${formatSpeedVal(row.b.uploadMbps, speedUnit)} ${speedUnit}`
                                    : "—"}
                                </div>
                                {row.upDeltaMbps !== null && (
                                  <div
                                    className={`text-[11px] ${deltaToneClass(row.upDeltaMbps, true)}`}
                                  >
                                    {formatSignedSpeed(row.upDeltaMbps, speedUnit)}
                                  </div>
                                )}
                                {peakChange(
                                  row.a?.uploadPeakMbps,
                                  row.b?.uploadPeakMbps,
                                  row.upPeakDeltaMbps,
                                  speedUnit
                                )}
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
                    </CompareScrollTable>
                  </>
                )}
              </PagedList>
            )}
          </Card>
        </>
      )}
    </div>
  );
}
