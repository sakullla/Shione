import React, { useState } from "react";
import {
  Activity,
  ChevronDown,
  ChevronRight,
  ChevronUp,
  Clock,
  Loader2,
  RotateCcw,
  Shield,
} from "lucide-react";
import { t } from "@/i18n";
import { Badge } from "@/components/ui";
import {
  formatRelativeTime,
  isTerminalState,
  statusLabel,
  statusTone,
} from "@/lib/format";
import type { TaskStatus } from "@/types/api";

export function RecentTasksBar({
  tasks,
  onlineBackendsCount,
  totalBackendsCount,
  onRetest,
  retestingTaskId,
}: {
  tasks: TaskStatus[];
  onlineBackendsCount: number;
  totalBackendsCount: number;
  onRetest?: (taskId: string) => void;
  retestingTaskId?: string | null;
}) {
  const activeCount = tasks.filter((item) => !isTerminalState(item.state)).length;
  const [expanded, setExpanded] = useState(activeCount > 0);
  const latest = tasks[0] || null;

  return (
    <div className="card-surface overflow-hidden rounded-2xl">
      <div className="flex flex-wrap items-center justify-between gap-2.5 px-4 py-2.5 sm:px-5">
        {/* Left: live backend status & latest task jump */}
        <div className="flex min-w-0 flex-wrap items-center gap-2 text-xs">
          <span className="inline-flex items-center gap-2 rounded-full border border-[var(--line)] bg-[var(--surface-2)]/70 px-2.5 py-1 font-medium text-[var(--ink)]">
            <span className="relative flex h-2 w-2">
              {onlineBackendsCount > 0 && (
                <span className="absolute inline-flex h-full w-full animate-ping rounded-full bg-[var(--ok)] opacity-45" />
              )}
              <span
                className={`relative inline-flex h-2 w-2 rounded-full ${
                  onlineBackendsCount > 0 ? "bg-[var(--ok)]" : "bg-[var(--bad)]"
                }`}
              />
            </span>
            <span className="tabular-nums">
              {t("在线后端 {0}/{1}", onlineBackendsCount, totalBackendsCount)}
            </span>
          </span>

          {activeCount > 0 && (
            <Badge tone="info" className="tabular-nums">
              <Activity className="h-3 w-3 animate-pulse" />
              {t("{0} 个任务进行中", activeCount)}
            </Badge>
          )}

          {!expanded && latest && (
            <a
              href={`#task/${encodeURIComponent(latest.task_id)}`}
              className="hidden items-center gap-1.5 rounded-full px-2 py-0.5 text-[var(--muted)] transition-colors hover:bg-[var(--surface-2)]/70 hover:text-[var(--brand-ink)] md:inline-flex"
            >
              <span className="max-w-[200px] truncate font-medium text-[var(--ink-2)]">
                {latest.title ||
                  latest.source_label ||
                  (latest.report_number
                    ? `${t("检测报告")} #${latest.report_number}`
                    : latest.task_id)}
              </span>
              <Badge tone={statusTone(latest.state)}>
                {statusLabel(latest.state)}
              </Badge>
              <span className="text-[11px] tabular-nums">
                {formatRelativeTime(latest.created_at)}
              </span>
            </a>
          )}
        </div>

        {/* Right: collapsible recent tasks capsule & history link */}
        <div className="flex items-center gap-1.5 sm:gap-2">
          {tasks.length > 0 && (
            <button
              type="button"
              aria-expanded={expanded}
              onClick={() => setExpanded((v) => !v)}
              className="btn-ghost inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 text-xs font-medium"
            >
              <Clock className="h-3.5 w-3.5 text-[var(--muted)]" />
              <span>{t("近期任务")}</span>
              <span className="rounded-full bg-[var(--surface-2)] px-1.5 py-px text-[10px] font-semibold tabular-nums text-[var(--ink-2)]">
                {tasks.length}
              </span>
              {expanded ? (
                <ChevronUp className="h-3.5 w-3.5 text-[var(--muted)]" />
              ) : (
                <ChevronDown className="h-3.5 w-3.5 text-[var(--muted)]" />
              )}
            </button>
          )}
          <a
            href="#history"
            className="inline-flex items-center gap-0.5 rounded-full px-2 py-1 text-xs font-medium text-[var(--brand-ink)] transition-colors hover:bg-[var(--brand-soft)]"
          >
            {t("查看全部记录")}
            <ChevronRight className="h-3.5 w-3.5" />
          </a>
        </div>
      </div>

      {/* Collapsible lightweight recent tasks list */}
      {expanded && tasks.length > 0 && (
        <div className="divide-y divide-[var(--line)] border-t border-[var(--line)] bg-[var(--surface-2)]/30">
          {tasks.map((task) => {
            const terminal = isTerminalState(task.state);
            const isRetesting = retestingTaskId === task.task_id;
            return (
              <div
                key={task.task_id}
                className="flex items-center justify-between gap-2 px-4 py-2.5 transition-colors hover:bg-[var(--surface-2)]/65 sm:px-5"
              >
                <a
                  href={`#task/${encodeURIComponent(task.task_id)}`}
                  className="flex min-w-0 flex-1 items-center gap-2.5"
                >
                  <span
                    className={`h-2 w-2 shrink-0 rounded-full ${
                      !terminal
                        ? "bg-[var(--info)] animate-pulse"
                        : task.state === "completed"
                          ? "bg-[var(--ok)]"
                          : task.state === "partial"
                            ? "bg-[var(--warn)]"
                            : "bg-[var(--bad)]"
                    }`}
                  />
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5">
                      <span className="max-w-full truncate text-[13px] font-medium text-[var(--ink)]">
                        {task.title ||
                          task.source_label ||
                          (task.report_number
                            ? `${t("检测报告")} #${task.report_number}`
                            : task.task_id)}
                      </span>
                      <Badge tone={statusTone(task.state)}>
                        {statusLabel(task.state)}
                      </Badge>
                      {task.ephemeral && (
                        <Badge tone="warn">
                          <Shield className="h-2.5 w-2.5" />
                          {t("零存留")}
                        </Badge>
                      )}
                    </div>
                    <div className="mt-0.5 flex flex-wrap items-center gap-x-2 text-[11px] text-[var(--muted)] tabular-nums">
                      <span>{formatRelativeTime(task.created_at)}</span>
                      {task.progress?.nodes_total ? (
                        <span>
                          · {task.progress.nodes_total} {t("节点")}
                        </span>
                      ) : null}
                      {task.item_labels?.length ? (
                        <span className="max-w-[260px] truncate">
                          · {task.item_labels.slice(0, 3).join(", ")}
                          {task.item_labels.length > 3 ? "…" : ""}
                        </span>
                      ) : null}
                    </div>
                  </div>
                </a>

                <div className="flex shrink-0 items-center gap-1">
                  {terminal && !task.ephemeral && onRetest && (
                    <button
                      type="button"
                      disabled={Boolean(retestingTaskId)}
                      onClick={() => onRetest(task.task_id)}
                      title={t("重新测试")}
                      className="btn-ghost inline-flex items-center gap-1 rounded-full px-2.5 py-1 text-[11px] font-medium"
                    >
                      {isRetesting ? (
                        <Loader2 className="h-3 w-3 animate-spin" />
                      ) : (
                        <RotateCcw className="h-3 w-3" />
                      )}
                      <span className="hidden sm:inline">{t("复测")}</span>
                    </button>
                  )}
                  <a
                    href={`#task/${encodeURIComponent(task.task_id)}`}
                    aria-label={t("查看详情")}
                    className="rounded-full p-1.5 text-[var(--muted)] transition-colors hover:bg-[var(--surface)] hover:text-[var(--ink)]"
                  >
                    <ChevronRight className="h-3.5 w-3.5" />
                  </a>
                </div>
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}
