import React, {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import {
  Activity,
  ArrowUpRight,
  Bookmark,
  CalendarClock,
  CheckSquare,
  ChevronRight,
  Columns3,
  Globe,
  History,
  Hourglass,
  Loader2,
  RefreshCw,
  RotateCcw,
  Route,
  Square,
  Trash2,
  TrendingUp,
  Zap,
} from "lucide-react";
import { PagedList } from "@/components/PagedList";
import { TrendChart } from "@/components/TrendChart";
import { getLocale, t } from "@/i18n";
import { useApp } from "@/context/AppContext";
import { useToast } from "@/context/ToastContext";
import { api, apiDel, apiPost } from "@/lib/api";
import {
  DEFAULT_DARK_COLOR_SCALES,
  DEFAULT_LIGHT_COLOR_SCALES,
  getRateTone,
} from "@/lib/colorScales";
import {
  formatDateTime,
  isTerminalState,
  statusLabel,
  statusTone,
} from "@/lib/format";
import { navigateTo, parseLocation } from "@/lib/router";
import {
  DEFAULT_SPEED_UNIT,
  formatSpeed,
  normalizeSpeedUnit,
  type SpeedUnit,
} from "@/lib/speedUnit";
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
import {
  diagnosticLabels,
  diagnosticReviewLink,
  isDiagnosticMode,
  routeSides,
  type DiagnosticMode,
} from "@/lib/diagnostics";
import type {
  CatalogView,
  Subscription,
  SubscriptionListResponse,
  SubscriptionTrendsResponse,
  TaskStatus,
  TrendWindow,
} from "@/types/api";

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

type HistoryTab = "tasks" | "trends";
type HistoryFilter = "all" | "running" | "completed" | "issues";
type HistoryTypeFilter = "all" | "regular" | "diagnostic";

function diagnosticModeIcon(mode: DiagnosticMode) {
  if (routeSides(mode).length > 0) {
    return <Route className="h-3 w-3 shrink-0" />;
  }
  if (mode === "http_timing") {
    return <Globe className="h-3 w-3 shrink-0" />;
  }
  return <Activity className="h-3 w-3 shrink-0" />;
}

function formatDurationMs(ms: number): string {
  if (!Number.isFinite(ms) || ms < 0) return "";
  const totalSec = Math.floor(ms / 1000);
  if (totalSec < 60) return `${totalSec}s`;
  const min = Math.floor(totalSec / 60);
  const sec = totalSec % 60;
  if (min < 60) return `${min}m ${sec}s`;
  const hr = Math.floor(min / 60);
  return `${hr}h ${min % 60}m`;
}

function getTaskDurationLabel(task: TaskStatus, nowMs: number): string {
  const startRaw = task.progress?.started_at || task.created_at;
  if (!startRaw) return "";
  const startMs = Date.parse(startRaw);
  if (Number.isNaN(startMs)) return "";

  const terminal = isTerminalState(task.state);
  const endMs = terminal ? Date.parse(task.updated_at || "") : nowMs;
  if (Number.isNaN(endMs) || endMs < startMs) return "";
  return formatDurationMs(endMs - startMs);
}

function formatTimelineDay(iso?: string | null): string {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  const now = new Date();
  const sameDay = (a: Date, b: Date) =>
    a.getFullYear() === b.getFullYear() &&
    a.getMonth() === b.getMonth() &&
    a.getDate() === b.getDate();
  if (sameDay(d, now)) return t("今天");
  const yesterday = new Date(now);
  yesterday.setDate(now.getDate() - 1);
  if (sameDay(d, yesterday)) return t("昨天");
  return new Intl.DateTimeFormat(getLocale(), {
    month: "2-digit",
    day: "2-digit",
  }).format(d);
}

function taskPassRate(task: TaskStatus): {
  pct: number;
  done: number;
  evaluated: number;
} | null {
  const done = task.progress?.done || 0;
  const failed = task.progress?.failed || 0;
  const evaluated = done + failed;
  if (evaluated <= 0) return null;
  return {
    pct: Math.round((done / evaluated) * 100),
    done,
    evaluated,
  };
}

function statusDotClass(state?: string): string {
  switch (statusTone(state)) {
    case "ok":
      return "bg-[var(--ok)]";
    case "warn":
      return "bg-[var(--warn)]";
    case "bad":
      return "bg-[var(--bad)]";
    case "info":
      return "bg-[var(--info)] text-[var(--info)] status-pulse";
    default:
      return "bg-[var(--muted)]";
  }
}

export interface HistoryBookmark {
  query: string;
  filter: HistoryFilter;
  typeFilter?: HistoryTypeFilter;
  selected: string[];
  offset: number;
  page: number;
  activeTab?: HistoryTab;
  trendSubId?: string;
  trendWindow?: TrendWindow;
}

export function HistoryPage({
  bookmark,
  initialTab,
  initialSubscriptionId,
}: {
  bookmark: React.MutableRefObject<HistoryBookmark | null>;
  initialTab?: HistoryTab;
  initialSubscriptionId?: string;
}) {
  const parsedInit = useMemo(() => parseLocation(), []);
  const initialBookmark = useRef(bookmark.current);
  const page = useRef(initialBookmark.current?.page ?? 0);
  const sequence = useRef(0);
  const foreground = useRef(false);
  const { account, activeGroup, groups, theme, lang } = useApp();
  const { toast, confirm } = useToast();
  const rateScales =
    theme === "dark" ? DEFAULT_DARK_COLOR_SCALES : DEFAULT_LIGHT_COLOR_SCALES;
  const groupNameMap = useMemo(() => {
    const map = new Map<string, string>();
    for (const g of groups) {
      map.set(g.id, g.name);
    }
    return map;
  }, [groups]);

  // Resolve initial tab: explicit URL/prop > bookmark > default "tasks"
  const explicitTab =
    initialTab ||
    (parsedInit.rawPage === "history" && parsedInit.historyTab === "trends"
      ? "trends"
      : undefined);
  const explicitSubId =
    initialSubscriptionId ||
    (parsedInit.rawPage === "history" ? parsedInit.subscriptionId : undefined);

  const [activeTab, setActiveTab] = useState<HistoryTab>(
    explicitTab ?? initialBookmark.current?.activeTab ?? "tasks"
  );
  const [trendSubId, setTrendSubId] = useState<string>(
    explicitSubId ?? initialBookmark.current?.trendSubId ?? ""
  );
  const [trendWindow, setTrendWindow] = useState<TrendWindow>(
    initialBookmark.current?.trendWindow ?? "30d"
  );
  const [trendSpeedUnit, setTrendSpeedUnitState] = useState<SpeedUnit>(
    () => readStoredSpeedUnit() ?? DEFAULT_SPEED_UNIT
  );
  const setTrendSpeedUnit = useCallback((next: SpeedUnit) => {
    setTrendSpeedUnitState(next);
    writeStoredSpeedUnit(next);
  }, []);

  // Sync default speed unit from user/space catalog preference when no explicit local override is saved
  useEffect(() => {
    if (readStoredSpeedUnit()) return;
    let cancelled = false;
    const qs = activeGroup ? `?group_id=${encodeURIComponent(activeGroup)}` : "";
    api<CatalogView>(`/v1/catalog${qs}`)
      .then((cat) => {
        if (cancelled || readStoredSpeedUnit()) return;
        const pref =
          cat?.preferences?.report_prefs?.speed_unit ||
          cat?.report_defaults?.speed_unit;
        if (pref) {
          setTrendSpeedUnitState(normalizeSpeedUnit(pref));
        }
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [activeGroup]);

  // Sync if URL hash or history state switches between #history and #history?tab=trends&sub=... while mounted
  useEffect(() => {
    const onRouteChange = () => {
      const parsed = parseLocation();
      if (parsed.rawPage !== "history") return;
      setActiveTab(parsed.historyTab === "trends" ? "trends" : "tasks");
      if (parsed.subscriptionId) {
        setTrendSubId(parsed.subscriptionId);
      }
    };
    window.addEventListener("hashchange", onRouteChange);
    window.addEventListener("popstate", onRouteChange);
    return () => {
      window.removeEventListener("hashchange", onRouteChange);
      window.removeEventListener("popstate", onRouteChange);
    };
  }, []);

  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [tasks, setTasks] = useState<TaskStatus[]>([]);
  const [query, setQuery] = useState(initialBookmark.current?.query ?? "");
  const [stateFilter, setStateFilter] = useState<HistoryFilter>(
    initialBookmark.current?.filter ?? "all"
  );
  const [typeFilter, setTypeFilter] = useState<HistoryTypeFilter>(
    initialBookmark.current?.typeFilter ?? "all"
  );
  const [selected, setSelected] = useState<Set<string>>(
    () => new Set(initialBookmark.current?.selected)
  );
  const [busyId, setBusyId] = useState<string>("");
  const [batchBusy, setBatchBusy] = useState(false);
  const [nowMs, setNowMs] = useState(() => Date.now());

  // Subscriptions & Trends state
  const [subsLoading, setSubsLoading] = useState(false);
  const [subscriptions, setSubscriptions] = useState<Subscription[]>([]);
  const [subsZeroRetention, setSubsZeroRetention] = useState(false);
  const [trendsLoading, setTrendsLoading] = useState(false);
  const [trendsError, setTrendsError] = useState("");
  const [trendsData, setTrendsData] =
    useState<SubscriptionTrendsResponse | null>(null);
  const trendReqRef = useRef(0);

  const subNameMap = useMemo(() => {
    const map = new Map<string, string>();
    for (const s of subscriptions) {
      map.set(s.id, s.name);
    }
    return map;
  }, [subscriptions]);

  const latest = useRef({
    query,
    stateFilter,
    typeFilter,
    selected,
    activeTab,
    trendSubId,
    trendWindow,
  });
  latest.current = {
    query,
    stateFilter,
    typeFilter,
    selected,
    activeTab,
    trendSubId,
    trendWindow,
  };
  useLayoutEffect(
    () => () => {
      const current = latest.current;
      bookmark.current = {
        query: current.query,
        filter: current.stateFilter,
        typeFilter: current.typeFilter,
        selected: Array.from(current.selected),
        page: page.current,
        offset: window.scrollY,
        activeTab: current.activeTab,
        trendSubId: current.trendSubId,
        trendWindow: current.trendWindow,
      };
    },
    [bookmark]
  );

  useLayoutEffect(() => {
    if (loading || error || !initialBookmark.current) return;
    window.scrollTo({
      top: initialBookmark.current.offset,
      behavior: "instant",
    });
    initialBookmark.current = null;
  }, [loading, error]);

  const loadTasks = useCallback(
    async (opts?: { silent?: boolean }) => {
      // A background poll must never supersede a user-initiated refresh.
      if (opts?.silent && foreground.current) return;
      const request = ++sequence.current;
      if (!opts?.silent) {
        foreground.current = true;
        setLoading(true);
        setError("");
      }
      try {
        const qs = activeGroup
          ? `?group_id=${encodeURIComponent(activeGroup)}`
          : "";
        const res = await api<{ tasks: TaskStatus[] }>(`/v1/tasks${qs}`);
        if (request !== sequence.current) return;
        const items = res.tasks || [];
        setTasks(items);
        const allowed = new Set(
          items
            .filter((task) => isTerminalState(task.state))
            .map((task) => task.task_id)
        );
        setSelected(
          (previous) =>
            new Set(Array.from(previous).filter((id) => allowed.has(id)))
        );
      } catch (e) {
        if (request === sequence.current && !opts?.silent) {
          setError(
            e instanceof Error ? e.message : t("加载任务历史失败。")
          );
        }
      } finally {
        if (request === sequence.current && !opts?.silent) {
          foreground.current = false;
          setLoading(false);
        }
      }
    },
    [activeGroup]
  );

  const loadSubscriptions = useCallback(async () => {
    setSubsLoading(true);
    try {
      const qs = activeGroup
        ? `?group_id=${encodeURIComponent(activeGroup)}`
        : "";
      const res = await api<SubscriptionListResponse>(`/v1/subscriptions${qs}`);
      const list = res.subscriptions || [];
      setSubscriptions(list);
      setSubsZeroRetention(Boolean(res.zero_retention));
      setTrendSubId((prev) => {
        if (prev && list.some((s) => s.id === prev)) return prev;
        return list[0]?.id || "";
      });
    } catch {
      setSubscriptions([]);
    } finally {
      setSubsLoading(false);
    }
  }, [activeGroup]);

  const loadTrends = useCallback(
    async (subId: string, windowVal: TrendWindow) => {
      const reqId = ++trendReqRef.current;
      if (!subId) {
        setTrendsData(null);
        setTrendsError("");
        setTrendsLoading(false);
        return;
      }
      setTrendsLoading(true);
      setTrendsError("");
      try {
        const res = await api<SubscriptionTrendsResponse>(
          `/v1/subscriptions/${encodeURIComponent(subId)}/trends?window=${encodeURIComponent(windowVal)}`
        );
        if (reqId !== trendReqRef.current) return;
        setTrendsData(res);
      } catch (e) {
        if (reqId !== trendReqRef.current) return;
        setTrendsData(null);
        setTrendsError(
          e instanceof Error ? e.message : t("加载订阅趋势失败。")
        );
      } finally {
        if (reqId === trendReqRef.current) {
          setTrendsLoading(false);
        }
      }
    },
    []
  );

  useEffect(() => {
    void loadTasks();
    void loadSubscriptions();
  }, [loadTasks, loadSubscriptions]);

  useEffect(() => {
    if (activeTab !== "trends") return;
    void loadTrends(trendSubId, trendWindow);
  }, [activeTab, trendSubId, trendWindow, loadTrends]);

  const hasActiveTasks = useMemo(
    () => tasks.some((item) => !isTerminalState(item.state)),
    [tasks]
  );

  // Live 1s elapsed timer only while active tasks exist
  useEffect(() => {
    if (!hasActiveTasks) return;
    setNowMs(Date.now());
    const id = window.setInterval(() => setNowMs(Date.now()), 1000);
    return () => window.clearInterval(id);
  }, [hasActiveTasks]);

  // Auto-refresh while any task is still running (pauses when tab is hidden)
  useEffect(() => {
    if (!hasActiveTasks) return;
    let timer = 0;
    let stopped = false;

    const poll = async () => {
      if (stopped || document.hidden) return;
      await loadTasks({ silent: true });
      if (!stopped) {
        timer = window.setTimeout(poll, 4000);
      }
    };

    timer = window.setTimeout(poll, 4000);
    const onVis = () => {
      if (!document.hidden && !stopped) {
        window.clearTimeout(timer);
        void poll();
      }
    };
    document.addEventListener("visibilitychange", onVis);
    return () => {
      stopped = true;
      window.clearTimeout(timer);
      document.removeEventListener("visibilitychange", onVis);
    };
  }, [hasActiveTasks, loadTasks]);

  // Real-time counts per task type & status category
  const typeCounts = useMemo(() => {
    let regular = 0;
    let diagnostic = 0;
    for (const item of tasks) {
      if (isDiagnosticMode(item.diagnostic_mode)) diagnostic++;
      else regular++;
    }
    return { all: tasks.length, regular, diagnostic };
  }, [tasks]);

  const statusCounts = useMemo(() => {
    let running = 0;
    let completed = 0;
    let issues = 0;
    for (const item of tasks) {
      const isDiag = isDiagnosticMode(item.diagnostic_mode);
      if (typeFilter === "regular" && isDiag) continue;
      if (typeFilter === "diagnostic" && !isDiag) continue;
      if (!isTerminalState(item.state)) {
        running++;
      } else if (item.state === "completed") {
        completed++;
      } else if (["partial", "failed", "canceled"].includes(item.state)) {
        issues++;
      }
    }
    return { all: running + completed + issues, running, completed, issues };
  }, [tasks, typeFilter]);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    return tasks.filter((item) => {
      const isDiag = isDiagnosticMode(item.diagnostic_mode);
      if (typeFilter === "regular" && isDiag) return false;
      if (typeFilter === "diagnostic" && !isDiag) return false;
      if (stateFilter === "running" && isTerminalState(item.state))
        return false;
      if (stateFilter === "completed" && item.state !== "completed")
        return false;
      if (
        stateFilter === "issues" &&
        !["partial", "failed", "canceled"].includes(item.state)
      )
        return false;
      if (!q) return true;
      const diagLabel = isDiag ? t(diagnosticLabels[item.diagnostic_mode!]) : "";
      const subName = item.subscription_id
        ? subNameMap.get(item.subscription_id) || ""
        : "";
      const hay = [
        item.title,
        item.source_label,
        subName,
        item.schedule_id ? t("定时巡检") : "",
        item.report_number ? `#${item.report_number}` : "",
        diagLabel,
        item.diagnostic_mode || "",
        ...(item.item_labels || []),
        ...(item.backends || []).map((id) => item.backend_names?.[id] || id),
        formatDateTime(item.created_at),
      ]
        .join(" ")
        .toLowerCase();
      return hay.includes(q);
    });
  }, [tasks, query, stateFilter, typeFilter, subNameMap, lang]);

  const deletableVisible = useMemo(
    () => filtered.filter((x) => isTerminalState(x.state)),
    [filtered]
  );

  const hasMixedSpaces = useMemo(() => {
    if (activeGroup) return false;
    const distinct = new Set(tasks.map((x) => x.group_id || ""));
    return distinct.size > 1;
  }, [tasks, activeGroup]);

  function toggleSelect(id: string) {
    setSelected((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  }

  function toggleSelectAll() {
    if (
      deletableVisible.length > 0 &&
      deletableVisible.every((x) => selected.has(x.task_id))
    ) {
      const visible = new Set(deletableVisible.map((item) => item.task_id));
      setSelected(
        new Set(Array.from(selected).filter((id) => !visible.has(id)))
      );
    } else {
      setSelected(
        new Set([...selected, ...deletableVisible.map((x) => x.task_id)])
      );
    }
  }

  async function retestTask(task: TaskStatus) {
    setBusyId(task.task_id);
    try {
      const created = await apiPost<{ task_id: string }>(
        `/v1/tasks/${encodeURIComponent(task.task_id)}/retest`,
        {}
      );
      toast(t("已重新发起测试。"), "ok");
      navigateTo(`task/${encodeURIComponent(created.task_id)}`);
    } catch (e) {
      toast(e instanceof Error ? e.message : t("复测失败"), "error");
    } finally {
      setBusyId("");
    }
  }

  async function deleteSingle(task: TaskStatus) {
    const label =
      task.title ||
      task.source_label ||
      (task.report_number ? `#${task.report_number}` : task.task_id);
    const ok = await confirm({
      title: t("删除「{0}」", label),
      message: t("删除后该任务报告将无法恢复，确定继续？"),
      confirmText: t("删除"),
      danger: true,
    });
    if (!ok) return;
    setBusyId(task.task_id);
    try {
      await apiDel(`/v1/tasks/${encodeURIComponent(task.task_id)}`);
      setTasks((prev) => prev.filter((x) => x.task_id !== task.task_id));
      setSelected((prev) => {
        if (!prev.has(task.task_id)) return prev;
        const next = new Set(prev);
        next.delete(task.task_id);
        return next;
      });
      toast(t("已删除任务记录。"), "ok");
    } catch (e) {
      toast(e instanceof Error ? e.message : t("删除失败"), "error");
    } finally {
      setBusyId("");
    }
  }

  async function batchDelete() {
    const ids = Array.from(selected);
    if (!ids.length) return;
    const visible = new Set(deletableVisible.map((item) => item.task_id));
    const hiddenCount = ids.filter((id) => !visible.has(id)).length;
    const ok = await confirm({
      title: t("批量删除"),
      message:
        t(
          "确定删除已选中的 {0} 条任务记录？删除后不可恢复。",
          ids.length
        ) + (hiddenCount ? t("含 {0} 条当前筛选之外的记录。", hiddenCount) : ""),
      confirmText: t("批量删除"),
      danger: true,
    });
    if (!ok) return;
    setBatchBusy(true);
    try {
      const res = await apiPost<{ deleted: number }>("/v1/tasks/batch-delete", {
        task_ids: ids,
      });
      toast(
        t("已删除 {0} 条记录。", res.deleted),
        res.deleted === ids.length ? "ok" : "warn"
      );
      await loadTasks();
    } catch (e) {
      toast(e instanceof Error ? e.message : t("批量删除失败"), "error");
    } finally {
      setBatchBusy(false);
    }
  }

  async function clearAll() {
    const ok = await confirm({
      title: t("清空历史记录"),
      message: t("将删除当前空间内所有已完成的任务历史，确定继续？"),
      confirmText: t("全部清空"),
      danger: true,
    });
    if (!ok) return;
    setBatchBusy(true);
    try {
      const qs = activeGroup
        ? `?group_id=${encodeURIComponent(activeGroup)}`
        : "";
      const res = await apiPost<{ deleted: number }>(`/v1/tasks/clear${qs}`);
      toast(t("已清空 {0} 条历史记录。", res.deleted || 0), "ok");
      await loadTasks();
    } catch (e) {
      toast(e instanceof Error ? e.message : t("清空失败"), "error");
    } finally {
      setBatchBusy(false);
    }
  }

  const activeSubscription = useMemo(
    () => subscriptions.find((s) => s.id === trendSubId) || null,
    [subscriptions, trendSubId]
  );

  const trendSummary = useMemo(() => {
    const pts = trendsData?.points || [];
    if (pts.length === 0) return null;
    const sorted = [...pts].sort(
      (a, b) =>
        (Date.parse(a.recorded_at) || 0) - (Date.parse(b.recorded_at) || 0)
    );
    const latestPt = sorted[sorted.length - 1];
    let rateSum = 0;
    let latSum = 0;
    let latCount = 0;
    let bestMinLat = Infinity;
    let bestPeakDl = 0;
    let dlSum = 0;
    let dlCount = 0;
    for (const p of sorted) {
      rateSum += p.pass_rate;
      if (p.avg_latency_ms > 0) {
        latSum += p.avg_latency_ms;
        latCount++;
      }
      if (p.min_latency_ms > 0 && p.min_latency_ms < bestMinLat) {
        bestMinLat = p.min_latency_ms;
      }
      if (p.peak_download_mbps > bestPeakDl) {
        bestPeakDl = p.peak_download_mbps;
      }
      if (p.avg_download_mbps > 0) {
        dlSum += p.avg_download_mbps;
        dlCount++;
      }
    }
    return {
      count: sorted.length,
      latestPassRate: latestPt.pass_rate,
      avgPassRate: rateSum / sorted.length,
      avgLatency: latCount > 0 ? Math.round(latSum / latCount) : null,
      bestMinLatency: Number.isFinite(bestMinLat) ? Math.round(bestMinLat) : null,
      avgDownload: dlCount > 0 ? dlSum / dlCount : null,
      peakDownload: bestPeakDl > 0 ? bestPeakDl : null,
      recentPoints: [...sorted].reverse().slice(0, 20),
    };
  }, [trendsData]);

  const handleTabChange = (next: HistoryTab) => {
    setActiveTab(next);
    if (next === "trends") {
      const subParam = trendSubId ? `&sub=${encodeURIComponent(trendSubId)}` : "";
      navigateTo(`history?tab=trends${subParam}`);
    } else {
      navigateTo("history");
    }
  };

  if (loading && activeTab === "tasks") return <Skeleton kind="list" />;

  return (
    <div className="space-y-4 sm:space-y-5">
      <PageHeader
        title={
          <span className="inline-flex flex-wrap items-center gap-2">
            <span>{t("历史与趋势")}</span>
            {hasActiveTasks && (
              <Badge tone="info" dot pulse>
                {t("自动刷新中")}
              </Badge>
            )}
          </span>
        }
        actions={
          <>
            <button
              type="button"
              onClick={() => {
                if (activeTab === "trends") {
                  void loadSubscriptions();
                  if (trendSubId) void loadTrends(trendSubId, trendWindow);
                } else {
                  void loadTasks();
                }
              }}
              className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3.5 py-2 text-xs font-medium"
            >
              <RefreshCw className="h-3.5 w-3.5" />
              {t("刷新")}
            </button>
            <a
              href="#home"
              className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold"
            >
              <Zap className="h-3.5 w-3.5" />
              {t("发起新测速")}
            </a>
          </>
        }
      />

      {/* Primary View Switcher: Task Records vs Subscription Trends */}
      <div className="flex flex-wrap items-center justify-between gap-2.5">
        <SegmentedControl<HistoryTab>
          ariaLabel={t("历史与趋势视图切换")}
          value={activeTab}
          onChange={handleTabChange}
          options={[
            {
              value: "tasks",
              label: t("任务记录"),
              icon: <History className="h-3.5 w-3.5" />,
              badge: tasks.length,
            },
            {
              value: "trends",
              label: t("订阅趋势"),
              icon: <TrendingUp className="h-3.5 w-3.5" />,
              badge: subscriptions.length > 0 ? subscriptions.length : undefined,
            },
          ]}
        />

        {activeTab === "trends" && (
          <div className="flex flex-wrap items-center gap-2">
            <a
              href="#subscriptions"
              className="btn-ghost inline-flex items-center gap-1 rounded-lg px-2.5 py-1.5 text-xs font-medium text-[var(--muted)] hover:text-[var(--brand-ink)]"
            >
              <Bookmark className="h-3.5 w-3.5" />
              {t("订阅库")}
            </a>
            <a
              href="#schedules"
              className="btn-ghost inline-flex items-center gap-1 rounded-lg px-2.5 py-1.5 text-xs font-medium text-[var(--muted)] hover:text-[var(--brand-ink)]"
            >
              <CalendarClock className="h-3.5 w-3.5" />
              {t("定时巡检")}
            </a>
          </div>
        )}
      </div>

      {/* ================= VIEW 1: TASK RECORDS ================= */}
      {activeTab === "tasks" && (
        <>
          {error && <AlertBanner tone="bad">{error}</AlertBanner>}

          <Card noPadding>
            {/* Merged Single Toolbar: Select-All + Search + Filters + Contextual Batch Actions */}
            <div className="flex flex-col gap-2.5 border-b border-[var(--line)] px-4 py-2.5 sm:px-5 lg:flex-row lg:items-center lg:justify-between">
              <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2">
                {deletableVisible.length > 0 && (
                  <button
                    type="button"
                    aria-label={t(
                      "全选匹配的已结束任务（{0}）",
                      deletableVisible.length
                    )}
                    title={t(
                      "全选匹配的已结束任务（{0}）",
                      deletableVisible.length
                    )}
                    aria-pressed={deletableVisible.every((item) =>
                      selected.has(item.task_id)
                    )}
                    onClick={toggleSelectAll}
                    className="inline-flex h-8 shrink-0 items-center gap-1.5 rounded-lg px-1.5 text-xs font-medium text-[var(--muted)] transition-colors hover:bg-[var(--surface-2)] hover:text-[var(--ink)]"
                  >
                    {deletableVisible.every((x) => selected.has(x.task_id)) ? (
                      <CheckSquare className="h-4 w-4 text-[var(--brand)]" />
                    ) : (
                      <Square className="h-4 w-4" />
                    )}
                    {selected.size > 0 && (
                      <span className="font-semibold text-[var(--brand-ink)] tabular-nums">
                        {selected.size}
                      </span>
                    )}
                  </button>
                )}

                <SearchInput
                  value={query}
                  onChange={(value) => {
                    page.current = 0;
                    setQuery(value);
                  }}
                  size="sm"
                  placeholder={t("搜索名称、订阅、项目或日期…")}
                  containerClassName="w-full min-w-0 sm:w-52 md:w-60"
                />

                <div className="max-w-full overflow-x-auto">
                  <SegmentedControl<HistoryFilter>
                    ariaLabel={t("任务状态筛选")}
                    className="max-sm:grid max-sm:w-full max-sm:grid-cols-2 max-sm:[&>button]:min-h-9 max-sm:[&>button]:min-w-0 max-sm:[&>button>span:first-child]:truncate"
                    size="sm"
                    value={stateFilter}
                    onChange={(value) => {
                      page.current = 0;
                      setStateFilter(value);
                    }}
                    options={[
                      { value: "all", label: t("全部"), badge: statusCounts.all },
                      {
                        value: "running",
                        label: t("进行中"),
                        badge: statusCounts.running,
                      },
                      {
                        value: "completed",
                        label: t("已完成"),
                        badge: statusCounts.completed,
                      },
                      {
                        value: "issues",
                        label: t("异常 / 取消"),
                        badge: statusCounts.issues,
                      },
                    ]}
                  />
                </div>

                {typeCounts.diagnostic > 0 && (
                  <Select<HistoryTypeFilter>
                    ariaLabel={t("测试类型筛选")}
                    value={typeFilter}
                    onChange={(value) => {
                      page.current = 0;
                      setTypeFilter(value);
                    }}
                    className="w-full py-1.5 text-xs sm:w-auto sm:min-w-[132px]"
                    options={[
                      { value: "all", label: `${t("全部")} (${typeCounts.all})` },
                      {
                        value: "regular",
                        label: `${t("普通测速")} (${typeCounts.regular})`,
                      },
                      {
                        value: "diagnostic",
                        label: `${t("高级诊断")} (${typeCounts.diagnostic})`,
                      },
                    ]}
                  />
                )}
              </div>

              <div className="flex flex-wrap items-center gap-2">
                {selected.size === 2 && (
                  <button
                    type="button"
                    onClick={() => {
                      const pair = Array.from(selected)
                        .map((id) => tasks.find((x) => x.task_id === id))
                        .filter((x): x is TaskStatus => Boolean(x))
                        .sort(
                          (a, b) =>
                            Date.parse(a.created_at || "") -
                            Date.parse(b.created_at || "")
                        );
                      const [idA, idB] =
                        pair.length === 2
                          ? [pair[0].task_id, pair[1].task_id]
                          : Array.from(selected);
                      navigateTo(
                        `compare?a=${encodeURIComponent(idA)}&b=${encodeURIComponent(idB)}`
                      );
                    }}
                    className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-semibold"
                  >
                    <Columns3 className="h-3.5 w-3.5" />
                    {t("对比所选")}
                  </button>
                )}
                {selected.size > 0 && (
                  <button
                    type="button"
                    disabled={batchBusy}
                    onClick={batchDelete}
                    className="btn-danger inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium"
                  >
                    {batchBusy ? (
                      <Loader2 className="h-3.5 w-3.5 animate-spin" />
                    ) : (
                      <Trash2 className="h-3.5 w-3.5" />
                    )}
                    {t("批量删除")} ({selected.size})
                  </button>
                )}
                {tasks.some((x) => isTerminalState(x.state)) && (
                  <button
                    type="button"
                    disabled={batchBusy}
                    onClick={clearAll}
                    className="btn-ghost inline-flex items-center gap-1 rounded-lg px-2.5 py-1.5 text-xs font-medium text-[var(--muted)] hover:text-[var(--bad)]"
                  >
                    {t("清空全部")}
                  </button>
                )}
              </div>
            </div>

            {filtered.length === 0 ? (
              <div className="p-6">
                <EmptyState
                  icon={<History className="h-5 w-5" />}
                  title={t("暂无匹配的测试记录")}
                  action={
                    query || stateFilter !== "all" || typeFilter !== "all" ? (
                      <button
                        type="button"
                        onClick={() => {
                          page.current = 0;
                          setQuery("");
                          setStateFilter("all");
                          setTypeFilter("all");
                        }}
                        className="btn-secondary rounded-lg px-3.5 py-2 text-xs font-medium"
                      >
                        {t("重置筛选")}
                      </button>
                    ) : (
                      <a
                        href="#home"
                        className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold"
                      >
                        <Zap className="h-3.5 w-3.5" />
                        {t("去测速")}
                      </a>
                    )
                  }
                />
              </div>
            ) : (
              <PagedList
                key={JSON.stringify([activeGroup, query, stateFilter, typeFilter])}
                items={filtered}
                pageSize={25}
                initialPage={page.current}
                onPageChange={(index) => {
                  page.current = index;
                  window.scrollTo({ top: 0 });
                }}
              >
                {(pageItems) => (
                  <div className="divide-y divide-[var(--line)]">
                    {pageItems.map((task, idx) => {
                      const reviewLink = diagnosticReviewLink(task, account?.id);
                      const terminal = isTerminalState(task.state);
                      const checked = selected.has(task.task_id);
                      const dayLabel = formatTimelineDay(task.created_at);
                      const prevDayLabel =
                        idx > 0
                          ? formatTimelineDay(pageItems[idx - 1].created_at)
                          : "";
                      const showDayHeader = Boolean(
                        dayLabel && dayLabel !== prevDayLabel
                      );

                      const pct =
                        task.progress?.total > 0
                          ? Math.min(
                              100,
                              Math.round(
                                ((task.progress.done +
                                  task.progress.failed +
                                  task.progress.skipped) /
                                  task.progress.total) *
                                  100
                              )
                            )
                          : terminal
                            ? 100
                            : 0;
                      const passInfo = terminal ? taskPassRate(task) : null;
                      const passColor = passInfo
                        ? getRateTone(rateScales, passInfo.pct)
                        : undefined;
                      const durationLabel = getTaskDurationLabel(task, nowMs);
                      const backendText = (task.backends || [])
                        .map((id) => task.backend_names?.[id] || id)
                        .join(", ");
                      const spaceLabel = task.group_id
                        ? groupNameMap.get(task.group_id) || task.group_id
                        : t("个人空间");
                      const linkedSubName = task.subscription_id
                        ? subNameMap.get(task.subscription_id)
                        : undefined;

                      // Build quiet ·-separated metadata fragments (no badge soup)
                      const metaParts: React.ReactNode[] = [];
                      if (task.schedule_id) {
                        metaParts.push(
                          <span key="sched" className="text-[var(--ink-2)]">
                            {t("定时巡检")}
                          </span>
                        );
                      }
                      if (task.subscription_id) {
                        metaParts.push(
                          <span
                            key="sub"
                            className="max-w-[140px] truncate text-[var(--ink-2)]"
                          >
                            {linkedSubName || t("订阅源")}
                          </span>
                        );
                      }
                      if (hasMixedSpaces) {
                        metaParts.push(
                          <span key="space" className="max-w-[140px] truncate">
                            {spaceLabel}
                          </span>
                        );
                      }
                      metaParts.push(
                        <span key="time">{formatDateTime(task.created_at)}</span>
                      );
                      if (durationLabel) {
                        metaParts.push(
                          <span key="dur" className="text-[var(--ink-2)]">
                            {durationLabel}
                          </span>
                        );
                      }
                      if (task.progress?.nodes_total) {
                        metaParts.push(
                          <span key="nodes">
                            {task.progress.nodes_total} {t("个节点")}
                          </span>
                        );
                      }
                      if (backendText) {
                        metaParts.push(
                          <span
                            key="backends"
                            className="max-w-[200px] truncate sm:max-w-[240px]"
                          >
                            {backendText}
                          </span>
                        );
                      }
                      if (task.ephemeral) {
                        metaParts.push(
                          <span key="eph" className="text-[var(--warn)]">
                            {t("零存留")}
                          </span>
                        );
                      }
                      if (task.item_labels?.length) {
                        metaParts.push(
                          <span
                            key="items"
                            className="hidden max-w-[260px] truncate md:inline"
                          >
                            {task.item_labels.slice(0, 4).join(" · ")}
                            {task.item_labels.length > 4 ? "…" : ""}
                          </span>
                        );
                      }

                      return (
                        <React.Fragment key={task.task_id}>
                          {showDayHeader && (
                            <div className="bg-[var(--surface-2)]/30 px-4 py-1.5 text-[11px] font-medium text-[var(--muted)] sm:px-5">
                              {dayLabel}
                            </div>
                          )}
                          <div
                            className={`group grid grid-cols-[auto_minmax(0,1fr)] items-start gap-2 px-3.5 py-3 transition-colors sm:flex sm:items-center sm:gap-3 sm:px-5 ${
                              checked
                                ? "bg-[var(--brand-soft)]/35"
                                : "hover:bg-[var(--surface-2)]/40"
                            }`}
                          >
                            <button
                              type="button"
                              disabled={!terminal}
                              onClick={() =>
                                terminal && toggleSelect(task.task_id)
                              }
                              aria-label={t("选择此任务")}
                              aria-pressed={checked}
                              className={`mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-lg transition-colors sm:mt-0 ${
                                terminal
                                  ? "text-[var(--muted)] hover:bg-[var(--surface-2)] hover:text-[var(--brand)]"
                                  : "cursor-not-allowed opacity-30"
                              }`}
                            >
                              {checked ? (
                                <CheckSquare className="h-4 w-4 text-[var(--brand)]" />
                              ) : (
                                <Square className="h-4 w-4" />
                              )}
                            </button>

                            <a
                              href={`#task/${encodeURIComponent(task.task_id)}`}
                              className="min-w-0 flex-1 py-0.5"
                            >
                              {/* Tier 1: Primary scan line (≤2 high-signal indicators) */}
                              <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1.5">
                                <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
                                  <span
                                    aria-hidden="true"
                                    className={`h-2 w-2 shrink-0 rounded-full ${statusDotClass(task.state)}`}
                                  />
                                  <span className="max-w-full truncate text-sm font-semibold text-[var(--ink)]">
                                    {task.title ||
                                      task.source_label ||
                                      (task.report_number
                                        ? `${t("检测报告")} #${task.report_number}`
                                        : task.task_id)}
                                  </span>
                                  {task.report_number ? (
                                    <span className="font-mono text-xs text-[var(--muted)] tabular-nums">
                                      #{task.report_number}
                                    </span>
                                  ) : null}
                                  {isDiagnosticMode(task.diagnostic_mode) && (
                                    <Badge
                                      tone={
                                        routeSides(task.diagnostic_mode)
                                          .length > 0
                                          ? "brand"
                                          : "info"
                                      }
                                    >
                                      {diagnosticModeIcon(task.diagnostic_mode)}
                                      <span>
                                        {t(
                                          diagnosticLabels[task.diagnostic_mode]
                                        )}
                                      </span>
                                    </Badge>
                                  )}
                                  {(!terminal ||
                                    task.state !== "completed" ||
                                    !passInfo) && (
                                    <Badge tone={statusTone(task.state)}>
                                      {task.state === "pending" &&
                                      Number(task.queue_position || 0) > 0 ? (
                                        <>
                                          <Hourglass className="h-3 w-3" />
                                          {t(
                                            "排队第 {0}/{1} 位",
                                            task.queue_position || 1,
                                            Math.max(
                                              task.queue_position || 1,
                                              task.queue_length || 0
                                            )
                                          )}
                                        </>
                                      ) : (
                                        <>
                                          {statusLabel(task.state)}
                                          {!terminal ? ` ${pct}%` : ""}
                                        </>
                                      )}
                                    </Badge>
                                  )}
                                </div>

                                {!terminal ? (
                                  task.state === "pending" &&
                                  Number(task.queue_position || 0) > 0 ? (
                                    <span className="inline-flex shrink-0 items-center gap-1 text-xs font-medium text-[var(--warn)]">
                                      <Hourglass className="h-3 w-3" />
                                      {t("排队中")}
                                    </span>
                                  ) : (
                                    <div className="flex shrink-0 items-center gap-2">
                                      <div className="h-1.5 w-20 overflow-hidden rounded-full bg-[var(--surface-2)] sm:w-24">
                                        <div
                                          className="tide-progress-bar h-full rounded-full transition-[width] duration-300"
                                          style={{
                                            width: `${Math.max(5, pct)}%`,
                                          }}
                                        />
                                      </div>
                                      <span className="text-xs font-semibold text-[var(--brand-ink)] tabular-nums">
                                        {pct}%
                                      </span>
                                    </div>
                                  )
                                ) : passInfo ? (
                                  <div
                                    className="flex shrink-0 items-center gap-2"
                                    title={t(
                                      "通过率 {0}% ({1}/{2})",
                                      passInfo.pct,
                                      passInfo.done,
                                      passInfo.evaluated
                                    )}
                                  >
                                    <div className="h-1.5 w-16 overflow-hidden rounded-full bg-[var(--surface-2)] sm:w-20">
                                      <div
                                        className="h-full rounded-full transition-[width] duration-300"
                                        style={{
                                          width: `${Math.max(passInfo.pct > 0 ? 4 : 0, passInfo.pct)}%`,
                                          backgroundColor: passColor,
                                        }}
                                      />
                                    </div>
                                    <span
                                      className="text-xs font-semibold tabular-nums"
                                      style={{ color: passColor }}
                                    >
                                      {passInfo.pct}%
                                    </span>
                                  </div>
                                ) : null}
                              </div>

                              {/* Tier 2: Quiet ·-separated inline metadata */}
                              <div className="mt-1 flex flex-wrap items-center gap-x-1.5 gap-y-0.5 text-xs text-[var(--muted)] tabular-nums">
                                {metaParts.map((part, i) => (
                                  <React.Fragment key={i}>
                                    {i > 0 && (
                                      <span aria-hidden="true" className="opacity-45">
                                        ·
                                      </span>
                                    )}
                                    {part}
                                  </React.Fragment>
                                ))}
                              </div>
                            </a>

                            <div className="col-start-2 flex shrink-0 items-center justify-end gap-1 self-center">
                              {terminal && reviewLink && (
                                <a
                                  href={reviewLink}
                                  aria-label={t("重新诊断")}
                                  className="inline-flex items-center gap-1 rounded-lg border border-[var(--brand-line)] bg-[var(--brand-soft)]/70 px-2.5 py-1.5 text-xs font-semibold text-[var(--brand-ink)] transition-colors hover:bg-[var(--brand-soft)]"
                                >
                                  <RotateCcw className="h-3.5 w-3.5" />
                                  <span>{t("重新诊断")}</span>
                                </a>
                              )}
                              {terminal &&
                                !task.diagnostic_mode &&
                                !task.ephemeral && (
                                  <button
                                    type="button"
                                    disabled={busyId === task.task_id}
                                    title={t("一键复测")}
                                    aria-label={t("一键复测")}
                                    onClick={() => retestTask(task)}
                                    className="btn-ghost inline-flex items-center gap-1 rounded-lg px-2.5 py-1.5 text-xs font-medium text-[var(--muted)] hover:text-[var(--brand-ink)]"
                                  >
                                    {busyId === task.task_id ? (
                                      <Loader2 className="h-3.5 w-3.5 animate-spin" />
                                    ) : (
                                      <RotateCcw className="h-3.5 w-3.5" />
                                    )}
                                    <span className="hidden sm:inline">
                                      {t("复测")}
                                    </span>
                                  </button>
                                )}
                              {terminal && (
                                <button
                                  type="button"
                                  disabled={busyId === task.task_id}
                                  title={t("删除记录")}
                                  aria-label={t("删除记录")}
                                  onClick={() => deleteSingle(task)}
                                  className="btn-ghost rounded-lg p-2 text-[var(--muted)] hover:text-[var(--bad)]"
                                >
                                  <Trash2 className="h-3.5 w-3.5" />
                                </button>
                              )}
                              <a
                                href={`#task/${encodeURIComponent(task.task_id)}`}
                                className="btn-ghost rounded-lg p-2 text-[var(--muted)] group-hover:text-[var(--ink)]"
                                aria-label={t("查看详情")}
                              >
                                <ChevronRight className="h-4 w-4" />
                              </a>
                            </div>
                          </div>
                        </React.Fragment>
                      );
                    })}
                  </div>
                )}
              </PagedList>
            )}
          </Card>
        </>
      )}

      {/* ================= VIEW 2: SUBSCRIPTION TRENDS ================= */}
      {activeTab === "trends" && (
        <div className="space-y-5">
          {(subsZeroRetention || trendsData?.zero_retention) && (
            <AlertBanner tone="warn" title={t("当前实例处于零存留模式")}>
              {t(
                "全局零存留（retention=0）模式下，历史测速与定时巡检趋势数据不会持久化存储，因此趋势曲线将保持为空。"
              )}
            </AlertBanner>
          )}

          {subsLoading && subscriptions.length === 0 ? (
            <Skeleton kind="report" />
          ) : subscriptions.length === 0 ? (
            <EmptyState
              icon={<TrendingUp className="h-5 w-5" />}
              title={t("当前空间暂无已保存的订阅源")}
              description={t(
                "将常用订阅保存到订阅库或配置定时巡检后，系统会自动记录每次测速的可用率、延迟、带宽与解锁走势。"
              )}
              action={
                <div className="flex flex-wrap items-center justify-center gap-2">
                  <a
                    href="#subscriptions"
                    className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold"
                  >
                    <Bookmark className="h-3.5 w-3.5" />
                    {t("前往订阅库")}
                  </a>
                  <a
                    href="#schedules"
                    className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3.5 py-2 text-xs font-medium"
                  >
                    <CalendarClock className="h-3.5 w-3.5" />
                    {t("配置定时巡检")}
                  </a>
                </div>
              }
            />
          ) : (
            <>
              {/* Borderless Subscription & Time Window Control Strip */}
              <div className="flex flex-col gap-2.5 sm:flex-row sm:flex-wrap sm:items-center sm:justify-between">
                <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2.5">
                  <div className="min-w-[200px] flex-1 sm:max-w-xs">
                    <Select<string>
                      ariaLabel={t("选择订阅源")}
                      value={trendSubId}
                      onChange={(nextId) => {
                        setTrendSubId(nextId);
                        navigateTo(
                          `history?tab=trends&sub=${encodeURIComponent(nextId)}`
                        );
                      }}
                      options={subscriptions.map((sub) => ({
                        value: sub.id,
                        label: sub.name,
                      }))}
                    />
                  </div>
                  {activeSubscription?.last_run_at && (
                    <span className="text-xs text-[var(--muted)] tabular-nums">
                      {t("最近测速")}{" "}
                      {formatDateTime(activeSubscription.last_run_at)}
                    </span>
                  )}
                </div>

                <div className="flex flex-wrap items-center gap-2">
                  <SegmentedControl<TrendWindow>
                    size="sm"
                    ariaLabel={t("趋势时间窗口")}
                    value={trendWindow}
                    onChange={setTrendWindow}
                    options={[
                      { value: "7d", label: t("7 天") },
                      { value: "30d", label: t("30 天") },
                      { value: "90d", label: t("90 天") },
                      { value: "all", label: t("全部") },
                    ]}
                  />
                  <SegmentedControl<SpeedUnit>
                    size="sm"
                    ariaLabel={t("速度单位")}
                    value={trendSpeedUnit}
                    onChange={setTrendSpeedUnit}
                    options={[
                      { value: "MB/s", label: "MB/s" },
                      { value: "Mbps", label: "Mbps" },
                    ]}
                  />
                </div>
              </div>

              {trendsError && <AlertBanner tone="bad">{trendsError}</AlertBanner>}

              {/* Flat Hairline-Divided Window Summary Strip */}
              {trendSummary && (
                <div className="grid grid-cols-2 gap-x-6 gap-y-3 border-y border-[var(--line)] py-3.5 lg:grid-cols-4">
                  <div>
                    <div className="text-xs text-[var(--muted)]">
                      {t("最新可用率")}
                    </div>
                    <div className="mt-1 flex items-baseline gap-2 tabular-nums">
                      <span
                        className="text-lg font-semibold leading-none tracking-tight"
                        style={{
                          color: getRateTone(
                            rateScales,
                            trendSummary.latestPassRate
                          ),
                        }}
                      >
                        {trendSummary.latestPassRate.toFixed(1)}%
                      </span>
                      <span className="text-xs text-[var(--muted)]">
                        {t("均值")} {trendSummary.avgPassRate.toFixed(1)}%
                      </span>
                    </div>
                  </div>

                  <div>
                    <div className="text-xs text-[var(--muted)]">
                      {t("区间平均 / 最低延迟")}
                    </div>
                    <div className="mt-1 flex items-baseline gap-2 tabular-nums">
                      <span className="text-lg font-semibold leading-none tracking-tight text-[var(--ink)]">
                        {trendSummary.avgLatency !== null
                          ? `${trendSummary.avgLatency} ms`
                          : "—"}
                      </span>
                      {trendSummary.bestMinLatency !== null && (
                        <span className="text-xs text-[var(--muted)]">
                          {t("最低")} {trendSummary.bestMinLatency} ms
                        </span>
                      )}
                    </div>
                  </div>

                  <div>
                    <div className="text-xs text-[var(--muted)]">
                      {t("区间平均 / 峰值下载")}
                    </div>
                    <div className="mt-1 flex items-baseline gap-2 tabular-nums">
                      <span className="text-lg font-semibold leading-none tracking-tight text-[var(--ink)]">
                        {trendSummary.avgDownload !== null
                          ? formatSpeed(
                              trendSummary.avgDownload,
                              trendSpeedUnit
                            )
                          : "—"}
                      </span>
                      {trendSummary.peakDownload !== null && (
                        <span className="text-xs text-[var(--muted)]">
                          {t("峰值")}{" "}
                          {formatSpeed(
                            trendSummary.peakDownload,
                            trendSpeedUnit
                          )}
                        </span>
                      )}
                    </div>
                  </div>

                  <div>
                    <div className="text-xs text-[var(--muted)]">
                      {t("窗口采样次数")}
                    </div>
                    <div className="mt-1 flex items-baseline gap-2 tabular-nums">
                      <span className="text-lg font-semibold leading-none tracking-tight text-[var(--brand-ink)]">
                        {trendSummary.count}
                      </span>
                      {activeSubscription && (
                        <a
                          href={`#schedules?sub=${encodeURIComponent(activeSubscription.id)}`}
                          className="text-xs font-medium text-[var(--muted)] transition-colors hover:text-[var(--brand-ink)]"
                        >
                          {t("定时巡检")} →
                        </a>
                      )}
                    </div>
                  </div>
                </div>
              )}

              {/* Unboxed Interactive Trend Chart (no double card border) */}
              <div>
                {trendsLoading ? (
                  <div className="flex h-52 items-center justify-center gap-2 text-xs text-[var(--muted)]">
                    <Loader2 className="h-4 w-4 animate-spin text-[var(--brand)]" />
                    <span>{t("正在加载趋势曲线…")}</span>
                  </div>
                ) : (
                  <TrendChart
                    points={trendsData?.points || []}
                    speedUnit={trendSpeedUnit}
                    height={240}
                    onSelectPoint={(pt) => {
                      if (pt.task_id) {
                        navigateTo(`task/${encodeURIComponent(pt.task_id)}`);
                      }
                    }}
                    emptyText={
                      trendsData?.zero_retention
                        ? t("零存留模式下不持久化历史趋势记录。")
                        : t(
                            "该订阅在所选时间窗口内暂无测速趋势点，完成测速或定时巡检后将自动记录。"
                          )
                    }
                  />
                )}
              </div>

              {/* Flat Hairline-Divided Recent Trend Samples */}
              {trendSummary && trendSummary.recentPoints.length > 0 && (
                <div className="space-y-2 border-t border-[var(--line)] pt-4">
                  <div className="flex items-baseline justify-between gap-2">
                    <h2 className="text-sm font-semibold text-[var(--ink)]">
                      {t("近期趋势记录")}
                    </h2>
                    <span className="text-xs text-[var(--muted)] tabular-nums">
                      {t("按时间倒序展示最近 {0} 次观测摘要", trendSummary.recentPoints.length)}
                    </span>
                  </div>
                  <div className="divide-y divide-[var(--line)] border-t border-[var(--line)]">
                    {trendSummary.recentPoints.map((pt) => {
                      const passColor = getRateTone(rateScales, pt.pass_rate);
                      const rowContent = (
                        <div className="flex flex-wrap items-center justify-between gap-2.5 py-2.5 text-xs">
                          <div className="flex min-w-0 flex-wrap items-center gap-2 tabular-nums">
                            <span
                              aria-hidden="true"
                              className={`h-1.5 w-1.5 shrink-0 rounded-full ${statusDotClass(pt.state)}`}
                            />
                            <span className="font-mono text-[11.5px] font-medium text-[var(--ink)]">
                              {formatDateTime(pt.recorded_at)}
                            </span>
                            {pt.state !== "completed" && (
                              <span className="text-[var(--muted)]">
                                {statusLabel(pt.state)}
                              </span>
                            )}
                            {pt.schedule_id && (
                              <>
                                <span aria-hidden="true" className="text-[var(--muted)] opacity-45">
                                  ·
                                </span>
                                <span className="text-[var(--muted)]">
                                  {t("定时巡检")}
                                </span>
                              </>
                            )}
                          </div>
                          <div className="flex flex-wrap items-center gap-3 tabular-nums text-[var(--muted)]">
                            <span
                              className="font-semibold"
                              style={{ color: passColor }}
                            >
                              {pt.pass_rate.toFixed(1)}% ({pt.nodes_healthy}/
                              {pt.nodes_total})
                            </span>
                            {pt.avg_latency_ms > 0 && (
                              <span>{Math.round(pt.avg_latency_ms)} ms</span>
                            )}
                            {pt.avg_download_mbps > 0 && (
                              <span>
                                {formatSpeed(
                                  pt.avg_download_mbps,
                                  trendSpeedUnit
                                )}
                              </span>
                            )}
                            {pt.unlock_hits > 0 && (
                              <span>
                                {pt.unlock_hits} {t("解锁")}
                              </span>
                            )}
                            {pt.task_id && (
                              <ArrowUpRight className="h-3.5 w-3.5 text-[var(--brand-ink)]" />
                            )}
                          </div>
                        </div>
                      );

                      return pt.task_id ? (
                        <a
                          key={pt.id}
                          href={`#task/${encodeURIComponent(pt.task_id)}`}
                          className="block rounded-lg px-2 transition-colors hover:bg-[var(--surface-2)]/45"
                        >
                          {rowContent}
                        </a>
                      ) : (
                        <div key={pt.id} className="px-2">
                          {rowContent}
                        </div>
                      );
                    })}
                  </div>
                </div>
              )}
            </>
          )}
        </div>
      )}
    </div>
  );
}
