import React, { useEffect, useRef, useState } from "react";
import {
  ChevronDown,
  ChevronRight,
  ChevronUp,
  Clock,
  Loader2,
  RotateCcw,
} from "lucide-react";
import { t } from "@/i18n";
import {
  formatRelativeTime,
  isTerminalState,
  statusLabel,
} from "@/lib/format";
import {
  diagnosticLabels,
  diagnosticReviewLink,
  isDiagnosticMode,
} from "@/lib/diagnostics";
import type { TaskStatus } from "@/types/api";

export function RecentTasksBar({
  tasks,
  onlineBackendsCount,
  totalBackendsCount,
  actorId,
  onRetest,
  retestingTaskId,
}: {
  tasks: TaskStatus[];
  onlineBackendsCount: number;
  totalBackendsCount: number;
  actorId?: string;
  onRetest?: (taskId: string) => void;
  retestingTaskId?: string | null;
}) {
  const activeCount = tasks.filter((item) => !isTerminalState(item.state)).length;
  // Collapsed by default unless tasks are actively running
  const userToggledRef = useRef(false);
  const [expanded, setExpanded] = useState(activeCount > 0);

  useEffect(() => {
    if (!userToggledRef.current && activeCount > 0) {
      setExpanded(true);
    }
  }, [activeCount]);

  return (
    <div className="overflow-hidden rounded-xl border border-[var(--line)] bg-[var(--surface)]">
      <div className="flex flex-wrap items-center justify-between gap-2 px-3.5 py-2.5">
        {/* Left: quiet live status */}
        <div className="flex min-w-0 flex-wrap items-center gap-2.5 text-xs">
          <span className="inline-flex items-center gap-1.5 font-medium text-[var(--ink-2)]">
            <span
              aria-hidden="true"
              className={`h-1.5 w-1.5 shrink-0 rounded-full ${
                onlineBackendsCount > 0 ? "bg-[var(--ok)]" : "bg-[var(--bad)]"
              }`}
            />
            <span className="tabular-nums">
              {t("在线后端 {0}/{1}", onlineBackendsCount, totalBackendsCount)}
            </span>
          </span>

          {activeCount > 0 && (
            <span className="inline-flex items-center gap-1.5 font-medium text-[var(--brand-ink)] tabular-nums">
              <span
                aria-hidden="true"
                className="status-pulse h-1.5 w-1.5 shrink-0 rounded-full bg-[var(--brand)] text-[var(--brand)]"
              />
              {t("{0} 个任务进行中", activeCount)}
            </span>
          )}
        </div>

        {/* Right: toggle & history link */}
        <div className="flex items-center gap-1">
          {tasks.length > 0 && (
            <button
              type="button"
              aria-expanded={expanded}
              onClick={() => {
                userToggledRef.current = true;
                setExpanded((v) => !v);
              }}
              className="btn-ghost inline-flex items-center gap-1 rounded-md px-1.5 py-1 text-xs font-medium text-[var(--ink-2)]"
            >
              <Clock className="h-3 w-3 text-[var(--muted)]" />
              <span>{t("近期任务")}</span>
              <span className="font-mono text-[11px] tabular-nums text-[var(--muted)]">
                {tasks.length}
              </span>
              {expanded ? (
                <ChevronUp className="h-3 w-3 text-[var(--muted)]" />
              ) : (
                <ChevronDown className="h-3 w-3 text-[var(--muted)]" />
              )}
            </button>
          )}
          <a
            href="#history"
            className="btn-ghost inline-flex items-center gap-0.5 rounded-md px-1.5 py-1 text-xs font-medium text-[var(--muted)] hover:text-[var(--brand-ink)]"
          >
            <span>{t("查看全部记录")}</span>
            <ChevronRight className="h-3 w-3" />
          </a>
        </div>
      </div>

      {/* Clean, badge-free recent tasks list */}
      {expanded && tasks.length > 0 && (
        <div className="divide-y divide-[var(--line)] border-t border-[var(--line)]">
          {tasks.map((task) => {
            const reviewLink = diagnosticReviewLink(task, actorId);
            const terminal = isTerminalState(task.state);
            const isRetesting = retestingTaskId === task.task_id;
            const diagMode = isDiagnosticMode(task.diagnostic_mode)
              ? task.diagnostic_mode
              : "";
            const title =
              task.title ||
              task.source_label ||
              (task.report_number
                ? `${t("检测报告")} #${task.report_number}`
                : task.task_id);

            const metaParts: string[] = [];
            if (task.progress?.nodes_total) {
              metaParts.push(`${task.progress.nodes_total} ${t("节点")}`);
            }
            metaParts.push(formatRelativeTime(task.created_at));
            if (diagMode) {
              metaParts.push(t(diagnosticLabels[diagMode]));
            } else if (task.schedule_id) {
              metaParts.push(t("巡检"));
            } else if (task.subscription_id) {
              metaParts.push(t("订阅"));
            }
            if (!terminal || task.state !== "completed") {
              metaParts.push(statusLabel(task.state));
            } else if (task.ephemeral) {
              metaParts.push(t("零存留"));
            }

            return (
              <div
                key={task.task_id}
                className="group flex items-center gap-2 px-3.5 py-2 transition-colors hover:bg-[var(--surface-2)]/60"
              >
                <a
                  href={`#task/${encodeURIComponent(task.task_id)}`}
                  className="flex min-w-0 flex-1 items-center gap-2.5"
                >
                  <span
                    aria-hidden="true"
                    className={`h-1.5 w-1.5 shrink-0 rounded-full ${
                      !terminal
                        ? "status-pulse bg-[var(--brand)] text-[var(--brand)]"
                        : task.state === "completed"
                          ? "bg-[var(--ok)]"
                          : task.state === "partial"
                            ? "bg-[var(--warn)]"
                            : "bg-[var(--bad)]"
                    }`}
                  />
                  <div className="min-w-0 flex-1">
                    <div className="truncate text-xs font-medium text-[var(--ink)]">
                      {title}
                    </div>
                    <div className="mt-0.5 truncate text-[11px] tabular-nums text-[var(--muted)]">
                      {metaParts.join(" · ")}
                    </div>
                  </div>
                </a>

                <div className="flex shrink-0 items-center gap-0.5 sm:opacity-0 sm:transition-opacity sm:group-hover:opacity-100 sm:focus-within:opacity-100">
                  {terminal && reviewLink && (
                    <a
                      href={reviewLink}
                      aria-label={t("重新诊断")}
                      title={t("重新诊断")}
                      className="btn-ghost inline-flex h-6 w-6 items-center justify-center rounded-md text-[var(--brand-ink)]"
                    >
                      <RotateCcw className="h-3 w-3 shrink-0" />
                    </a>
                  )}
                  {terminal && !task.diagnostic_mode && !task.ephemeral && onRetest && (
                    <button
                      type="button"
                      disabled={Boolean(retestingTaskId)}
                      onClick={() => onRetest(task.task_id)}
                      title={t("重新测试")}
                      aria-label={t("重新测试")}
                      className="btn-ghost inline-flex h-6 w-6 items-center justify-center rounded-md text-[var(--muted)] hover:text-[var(--brand-ink)]"
                    >
                      {isRetesting ? (
                        <Loader2 className="h-3 w-3 animate-spin" />
                      ) : (
                        <RotateCcw className="h-3 w-3" />
                      )}
                    </button>
                  )}
                </div>
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}
