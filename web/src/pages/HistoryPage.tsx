import React, { useCallback, useEffect, useMemo, useState } from "react";
import {
  Activity,
  CheckSquare,
  ChevronRight,
  History,
  Loader2,
  RefreshCw,
  RotateCcw,
  Search,
  Shield,
  Square,
  Trash2,
  Zap,
} from "lucide-react";
import { PagedList } from "@/components/PagedList";
import { t } from "@/i18n";
import { useApp } from "@/context/AppContext";
import { useToast } from "@/context/ToastContext";
import { api, apiDel, apiPost } from "@/lib/api";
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
  Skeleton,
} from "@/components/ui";
import type { TaskStatus } from "@/types/api";

export function HistoryPage() {
  const { activeGroup } = useApp();
  const { toast, confirm } = useToast();

  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [tasks, setTasks] = useState<TaskStatus[]>([]);
  const [query, setQuery] = useState("");
  const [stateFilter, setStateFilter] = useState<string>("all");
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [busyId, setBusyId] = useState<string>("");
  const [batchBusy, setBatchBusy] = useState(false);

  const loadTasks = useCallback(
    async (opts?: { silent?: boolean }) => {
      if (!opts?.silent) {
        setLoading(true);
        setError("");
      }
      try {
        const qs = activeGroup
          ? `?group_id=${encodeURIComponent(activeGroup)}`
          : "";
        const res = await api<{ tasks: TaskStatus[] }>(`/v1/tasks${qs}`);
        setTasks(res.tasks || []);
        if (!opts?.silent) {
          setSelected(new Set());
        }
      } catch (e) {
        if (!opts?.silent) {
          setError(e instanceof Error ? e.message : t("加载任务历史失败。"));
        }
      } finally {
        if (!opts?.silent) {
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

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    return tasks.filter((item) => {
      if (stateFilter === "running" && isTerminalState(item.state)) return false;
      if (stateFilter === "completed" && item.state !== "completed") return false;
      if (
        stateFilter === "issues" &&
        !["partial", "failed", "canceled"].includes(item.state)
      )
        return false;
      if (!q) return true;
      const hay = [
        item.title,
        item.source_label,
        item.report_number ? `#${item.report_number}` : "",
        ...(item.item_labels || []),
        formatDateTime(item.created_at),
      ]
        .join(" ")
        .toLowerCase();
      return hay.includes(q);
    });
  }, [tasks, query, stateFilter]);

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
      setSelected(new Set());
    } else {
      setSelected(new Set(deletableVisible.map((x) => x.task_id)));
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
    const ok = await confirm({
      title: t("批量删除"),
      message: t("确定删除已选中的 {0} 条任务记录？删除后不可恢复。", ids.length),
      confirmText: t("批量删除"),
      danger: true,
    });
    if (!ok) return;
    setBatchBusy(true);
    try {
      const res = await apiPost<{ deleted: number }>("/v1/tasks/batch-delete", {
        task_ids: ids,
      });
      toast(t("已删除 {0} 条记录。", res.deleted || ids.length), "ok");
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
    <div className="space-y-5">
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
        subtitle={t("查看进行中的任务进度与历史检测报告，支持筛选、复测与清理。")}
        actions={
          <>
            <button
              type="button"
              onClick={() => loadTasks()}
              className="btn-secondary inline-flex items-center gap-1.5 rounded-xl px-3.5 py-2 text-xs font-medium"
            >
              <RefreshCw className="h-3.5 w-3.5" />
              {t("刷新")}
            </button>
            <a
              href="#home"
              className="btn-primary inline-flex items-center gap-1.5 rounded-xl px-3.5 py-2 text-xs font-semibold"
            >
              <Zap className="h-3.5 w-3.5" />
              {t("发起新测速")}
            </a>
          </>
        }
      />

      {error && <AlertBanner tone="bad">{error}</AlertBanner>}

      {/* Filter & Batch Bar */}
      <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2">
          <div className="relative w-full min-w-0 sm:min-w-[200px] sm:flex-1 sm:max-w-xs">
            <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-[var(--muted)]" />
            <input
              type="text"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder={t("搜索名称、项目或日期…")}
              className="field-input pl-9 text-xs"
            />
          </div>
          <div className="flex max-w-full flex-wrap items-center gap-1 rounded-xl border border-[var(--line)] bg-[var(--surface)] p-1">
            {[
              { id: "all", label: t("全部") },
              { id: "running", label: t("进行中") },
              { id: "completed", label: t("已完成") },
              { id: "issues", label: t("异常 / 取消") },
            ].map((tab) => (
              <button
                key={tab.id}
                type="button"
                onClick={() => setStateFilter(tab.id)}
                className={`whitespace-nowrap rounded-lg px-2.5 py-1 text-xs font-medium transition-colors ${
                  stateFilter === tab.id
                    ? "bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                    : "text-[var(--muted)] hover:text-[var(--ink)]"
                }`}
              >
                {tab.label}
              </button>
            ))}
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          {selected.size > 0 && (
            <button
              type="button"
              disabled={batchBusy}
              onClick={batchDelete}
              className="btn-danger inline-flex items-center gap-1.5 rounded-xl px-3 py-1.5 text-xs font-medium"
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
              className="btn-ghost inline-flex items-center gap-1 rounded-xl px-3 py-1.5 text-xs font-medium text-[var(--muted)] hover:text-[var(--bad)]"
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
          description={t("前往「测速」粘贴订阅链接或配置文件即可快速发起一次检测。")}
          action={
            <a
              href="#home"
              className="btn-primary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-semibold"
            >
              <Zap className="h-3.5 w-3.5" />
              {t("去测速")}
            </a>
          }
        />
      ) : (
        <Card noPadding>
          <div className="flex items-center justify-between border-b border-[var(--line)] bg-[var(--surface-2)]/50 px-2.5 py-1.5 text-xs text-[var(--muted)] sm:px-3">
            <button
              type="button"
              onClick={toggleSelectAll}
              className="inline-flex min-h-[36px] items-center gap-2 rounded-lg px-2 py-1 font-medium transition-colors hover:bg-[var(--surface)] hover:text-[var(--ink)]"
            >
              {deletableVisible.length > 0 &&
              deletableVisible.every((x) => selected.has(x.task_id)) ? (
                <CheckSquare className="h-4 w-4 text-[var(--brand)]" />
              ) : (
                <Square className="h-4 w-4" />
              )}
              <span>{t("共 {0} 条记录", filtered.length)}</span>
            </button>
          </div>

          <PagedList
            key={JSON.stringify([activeGroup, query, stateFilter])}
            items={filtered}
            pageSize={25}
          >
            {(page) => (
              <div className="divide-y divide-[var(--line)]">
                {page.map((task) => {
                  const terminal = isTerminalState(task.state);
                  const checked = selected.has(task.task_id);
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

                  return (
                    <div
                      key={task.task_id}
                      className="flex flex-col gap-2 px-3 py-3 transition-colors hover:bg-[var(--surface-2)]/45 sm:flex-row sm:items-center sm:gap-3 sm:px-4"
                    >
                      <div className="flex min-w-0 flex-1 items-start gap-1.5 sm:items-center">
                        <button
                          type="button"
                          disabled={!terminal}
                          onClick={() => terminal && toggleSelect(task.task_id)}
                          aria-label={t("选择此任务")}
                          aria-pressed={checked}
                          className={`flex h-9 w-9 shrink-0 items-center justify-center rounded-xl transition-colors ${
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
                          <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                            <span className="max-w-full truncate text-sm font-semibold text-[var(--ink)]">
                              {task.title ||
                                task.source_label ||
                                (task.report_number
                                  ? `${t("检测报告")} #${task.report_number}`
                                  : task.task_id)}
                            </span>
                            {task.report_number ? (
                              <span className="font-mono text-xs text-[var(--muted)]">
                                #{task.report_number}
                              </span>
                            ) : null}
                            <Badge tone={statusTone(task.state)}>
                              {statusLabel(task.state)}
                              {!terminal ? ` ${pct}%` : ""}
                            </Badge>
                            {task.ephemeral && (
                              <Badge tone="warn">
                                <Shield className="h-3 w-3" />
                                {t("零存留")}
                              </Badge>
                            )}
                          </div>
                          {!terminal && (
                            <div className="mt-1.5 h-1.5 w-full max-w-xs overflow-hidden rounded-full bg-[var(--surface-2)]">
                              <div
                                className="h-full rounded-full bg-gradient-to-r from-[var(--brand)] to-[var(--brand-2)] transition-all duration-300"
                                style={{ width: `${Math.max(4, pct)}%` }}
                              />
                            </div>
                          )}
                          <div className="mt-1 flex flex-wrap items-center gap-x-2.5 gap-y-0.5 text-xs text-[var(--muted)] tabular-nums">
                            <span>{formatDateTime(task.created_at)}</span>
                            {task.progress?.nodes_total ? (
                              <span>
                                {task.progress.nodes_total} {t("节点")}
                              </span>
                            ) : null}
                            {task.backends?.length ? (
                              <span className="max-w-full truncate">
                                {task.backends
                                  .map((id) => task.backend_names?.[id] || id)
                                  .join(", ")}
                              </span>
                            ) : null}
                            {task.item_labels?.length ? (
                              <span className="max-w-full truncate">
                                {task.item_labels.slice(0, 4).join(" · ")}
                                {task.item_labels.length > 4 ? "…" : ""}
                              </span>
                            ) : null}
                          </div>
                        </a>
                      </div>

                      <div className="flex shrink-0 items-center justify-end gap-1 border-t border-[var(--line)] pt-2 sm:border-t-0 sm:pt-0">
                        {terminal && !task.ephemeral && (
                          <button
                            type="button"
                            disabled={busyId === task.task_id}
                            title={t("一键复测")}
                            onClick={() => retestTask(task)}
                            className="btn-ghost rounded-lg p-2 text-[var(--muted)] hover:text-[var(--brand-ink)]"
                          >
                            {busyId === task.task_id ? (
                              <Loader2 className="h-4 w-4 animate-spin" />
                            ) : (
                              <RotateCcw className="h-4 w-4" />
                            )}
                          </button>
                        )}
                        {terminal && (
                          <button
                            type="button"
                            disabled={busyId === task.task_id}
                            title={t("删除记录")}
                            onClick={() => deleteSingle(task)}
                            className="btn-ghost rounded-lg p-2 text-[var(--muted)] hover:text-[var(--bad)]"
                          >
                            <Trash2 className="h-4 w-4" />
                          </button>
                        )}
                        <a
                          href={`#task/${encodeURIComponent(task.task_id)}`}
                          className="btn-ghost rounded-lg p-2 text-[var(--muted)]"
                          aria-label={t("查看详情")}
                        >
                          <ChevronRight className="h-4 w-4" />
                        </a>
                      </div>
                    </div>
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
