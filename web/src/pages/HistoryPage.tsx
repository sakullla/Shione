import React, { useCallback, useEffect, useLayoutEffect, useRef, useMemo, useState } from "react";
import {
  Activity,
  CheckSquare,
  ChevronRight,
  Clock,
  Columns3,
  Globe,
  History,
  Hourglass,
  Loader2,
  RefreshCw,
  RotateCcw,
  Route,
  Shield,
  Square,
  Trash2,
  User,
  Users,
  Zap,
} from "lucide-react";
import { PagedList } from "@/components/PagedList";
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
import { navigateTo } from "@/lib/router";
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
import type { TaskStatus } from "@/types/api";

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
      return "bg-[var(--info)] animate-pulse";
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
}

export function HistoryPage({ bookmark }: {
  bookmark: React.MutableRefObject<HistoryBookmark | null>;
}) {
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

  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [tasks, setTasks] = useState<TaskStatus[]>([]);
  const [query, setQuery] = useState(initialBookmark.current?.query ?? "");
  const [stateFilter, setStateFilter] = useState<HistoryFilter>(initialBookmark.current?.filter ?? "all");
  const [typeFilter, setTypeFilter] = useState<HistoryTypeFilter>(initialBookmark.current?.typeFilter ?? "all");
  const [selected, setSelected] = useState<Set<string>>(() => new Set(initialBookmark.current?.selected));
  const [busyId, setBusyId] = useState<string>("");
  const [batchBusy, setBatchBusy] = useState(false);
  const [nowMs, setNowMs] = useState(() => Date.now());

  const latest = useRef({ query, stateFilter, typeFilter, selected });
  latest.current = { query, stateFilter, typeFilter, selected };
  useLayoutEffect(() => () => {
    const current = latest.current;
    bookmark.current = {
      query: current.query, filter: current.stateFilter,
      typeFilter: current.typeFilter,
      selected: Array.from(current.selected), page: page.current, offset: window.scrollY,
    };
  }, [bookmark]);

  useLayoutEffect(() => {
    if (loading || error || !initialBookmark.current) return;
    window.scrollTo({ top: initialBookmark.current.offset, behavior: "instant" });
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
        const allowed = new Set(items.filter(task => isTerminalState(task.state)).map(task => task.task_id));
        setSelected(previous => new Set(Array.from(previous).filter(id => allowed.has(id))));
      } catch (e) {
        if (request === sequence.current && !opts?.silent) {
          setError(e instanceof Error ? e.message : t("加载任务历史失败。"));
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

  useEffect(() => {
    loadTasks();
  }, [loadTasks]);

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
        poll();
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
      const hay = [
        item.title,
        item.source_label,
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
  }, [tasks, query, stateFilter, typeFilter, lang]);

  const deletableVisible = useMemo(
    () => filtered.filter((x) => isTerminalState(x.state)),
    [filtered]
  );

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
      const visible = new Set(deletableVisible.map(t => t.task_id));
      setSelected(new Set(Array.from(selected).filter(id => !visible.has(id))));
    } else {
      setSelected(new Set([...selected, ...deletableVisible.map((x) => x.task_id)]));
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
    const visible = new Set(deletableVisible.map(item => item.task_id));
    const hiddenCount = ids.filter(id => !visible.has(id)).length;
    const ok = await confirm({
      title: t("批量删除"),
      message: t(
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
      toast(t("已删除 {0} 条记录。", res.deleted), res.deleted === ids.length ? "ok" : "warn");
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

  if (loading) return <Skeleton kind="list" />;

  return (
    <div className="space-y-4 sm:space-y-5">
      <PageHeader
        title={
          <span className="inline-flex flex-wrap items-center gap-2">
            <span>{t("记录")}</span>
            {hasActiveTasks && (
              <Badge tone="info">
                <Activity className="h-3 w-3 animate-pulse" />
                {t("自动刷新中")}
              </Badge>
            )}
          </span>
        }
        actions={
          <>
            <button
              type="button"
              onClick={() => loadTasks()}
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

      {error && <AlertBanner tone="bad">{error}</AlertBanner>}

      {/* Single Unified Filter & Batch Toolbar */}
      <div className="flex flex-col gap-2.5 lg:flex-row lg:items-center lg:justify-between">
        <div className="flex min-w-0 flex-1 flex-col gap-2 sm:flex-row sm:flex-wrap sm:items-center">
          <SearchInput
            value={query}
            onChange={value => { page.current = 0; setQuery(value); }}
            size="sm"
            placeholder={t("搜索名称、项目或日期…")}
            containerClassName="w-full min-w-0 sm:w-52 md:w-60"
          />

          <div className="max-w-full overflow-x-auto">
            <SegmentedControl<HistoryFilter>
              ariaLabel={t("任务状态筛选")}
              className="max-sm:grid max-sm:w-full max-sm:grid-cols-2 max-sm:[&>button]:min-h-9 max-sm:[&>button]:min-w-0 max-sm:[&>button>span:first-child]:truncate"
              size="sm"
              value={stateFilter}
              onChange={value => { page.current = 0; setStateFilter(value); }}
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
              onChange={value => { page.current = 0; setTypeFilter(value); }}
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

      {/* Task List */}
      {filtered.length === 0 ? (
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
      ) : (
        <Card noPadding>
          <div className="flex items-center justify-between border-b border-[var(--line)] bg-[var(--surface-2)]/45 px-4 py-2 text-xs text-[var(--muted)] sm:px-5">
            <button
              type="button"
              disabled={!deletableVisible.length}
              aria-pressed={deletableVisible.length > 0 && deletableVisible.every(item => selected.has(item.task_id))}
              onClick={toggleSelectAll}
              className="inline-flex min-h-[32px] items-center gap-2 rounded-lg px-1.5 py-1 font-medium transition-colors hover:bg-[var(--surface)] hover:text-[var(--ink)]"
            >
              {deletableVisible.length > 0 &&
              deletableVisible.every((x) => selected.has(x.task_id)) ? (
                <CheckSquare className="h-3.5 w-3.5 text-[var(--brand)]" />
              ) : (
                <Square className="h-3.5 w-3.5" />
              )}
              <span className="tabular-nums">
                {t("全选匹配的已结束任务（{0}）", deletableVisible.length)}
              </span>
            </button>
            {selected.size > 0 && (
              <span className="rounded-md bg-[var(--brand-soft)] px-2 py-0.5 text-xs font-semibold text-[var(--brand-ink)] tabular-nums">
                {t("已选 {0} 条", selected.size)}
              </span>
            )}
          </div>

          <PagedList
            key={JSON.stringify([activeGroup, query, stateFilter, typeFilter])}
            items={filtered}
            pageSize={25}
            initialPage={page.current}
            onPageChange={index => { page.current = index; window.scrollTo({ top: 0 }); }}
          >
            {(page) => (
              <div className="divide-y divide-[var(--line)]">
                {page.map((task, idx) => {
                  const reviewLink = diagnosticReviewLink(task, account?.id);
                  const terminal = isTerminalState(task.state);
                  const checked = selected.has(task.task_id);
                  const dayLabel = formatTimelineDay(task.created_at);
                  const prevDayLabel =
                    idx > 0 ? formatTimelineDay(page[idx - 1].created_at) : "";
                  const showDayHeader = Boolean(dayLabel && dayLabel !== prevDayLabel);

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

                  return (
                    <React.Fragment key={task.task_id}>
                      {showDayHeader && (
                        <div className="flex items-center gap-2 bg-[var(--surface-2)]/35 px-4 py-1.5 text-xs font-medium text-[var(--muted)] sm:px-5">
                          <span className="h-1.5 w-1.5 rounded-full bg-[var(--brand)]/60" />
                          <span>{dayLabel}</span>
                        </div>
                      )}
                      <div
                        className={`group grid grid-cols-[auto_minmax(0,1fr)] items-start gap-2 px-3.5 py-3 transition-colors sm:flex sm:items-center sm:gap-3 sm:px-5 ${
                          checked
                            ? "bg-[var(--brand-soft)]/35"
                            : "hover:bg-[var(--surface-2)]/45"
                        }`}
                      >
                        <button
                          type="button"
                          disabled={!terminal}
                          onClick={() => terminal && toggleSelect(task.task_id)}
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
                          {/* Tier 1: Primary scan line — status, title, type/space tags, and inline pass-rate/progress */}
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
                                    routeSides(task.diagnostic_mode).length > 0
                                      ? "brand"
                                      : "info"
                                  }
                                >
                                  {diagnosticModeIcon(task.diagnostic_mode)}
                                  <span>{t(diagnosticLabels[task.diagnostic_mode])}</span>
                                </Badge>
                              )}
                              {(!terminal || task.state !== "completed" || !passInfo) && (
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
                              {task.ephemeral &&
                                !(isDiagnosticMode(task.diagnostic_mode) && (!terminal || task.state !== "completed" || !passInfo)) && (
                                  <Badge tone="warn">
                                    <Shield className="h-3 w-3" />
                                    {t("零存留")}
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
                                      style={{ width: `${Math.max(5, pct)}%` }}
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

                          {/* Tier 2: Secondary metadata line — space ownership, timestamp, duration, nodes, backends, items */}
                          <div className="mt-1.5 flex flex-wrap items-center gap-x-2.5 gap-y-1 text-xs text-[var(--muted)] tabular-nums">
                            <span className="inline-flex max-w-[160px] items-center gap-1 rounded-md bg-[var(--surface-2)] px-1.5 py-px text-[11px] font-medium text-[var(--ink-2)]">
                              {task.group_id ? (
                                <Users className="h-3 w-3 shrink-0 text-[var(--muted)]" />
                              ) : (
                                <User className="h-3 w-3 shrink-0 text-[var(--muted)]" />
                              )}
                              <span className="truncate">{spaceLabel}</span>
                            </span>
                            <span>{formatDateTime(task.created_at)}</span>
                            {durationLabel && (
                              <span className="inline-flex items-center gap-1 text-[var(--ink-2)]">
                                <Clock className="h-3 w-3 text-[var(--muted)]" />
                                {durationLabel}
                              </span>
                            )}
                            {task.progress?.nodes_total ? (
                              <span>
                                {task.progress.nodes_total} {t("个代理节点")}
                              </span>
                            ) : null}
                            {backendText && (
                              <span className="max-w-[200px] truncate sm:max-w-[240px]">
                                {backendText}
                              </span>
                            )}
                            {task.item_labels?.length ? (
                              <span className="hidden max-w-[280px] truncate md:inline">
                                {task.item_labels.slice(0, 4).join(" · ")}
                                {task.item_labels.length > 4 ? "…" : ""}
                              </span>
                            ) : null}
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
                          {terminal && !task.diagnostic_mode && !task.ephemeral && (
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
                              <span className="hidden sm:inline">{t("复测")}</span>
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
        </Card>
      )}
    </div>
  );
}
