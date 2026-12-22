import React, { useEffect, useRef, useState } from "react";
import {
  CalendarClock,
  ChevronDown,
  ChevronRight,
  ChevronUp,
  Clock,
  Gauge,
  Layers,
  Loader2,
  RotateCcw,
  Route,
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
import {
  diagnosticLabels,
  diagnosticReviewLink,
  isDiagnosticMode,
  routeSides,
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
    <div className="card-surface overflow-hidden rounded-xl">
      <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-3">
        {/* Left: calm live backend status */}
        <div className="flex min-w-0 flex-wrap items-center gap-2 text-xs">
          <span className="inline-flex items-center gap-1.5 font-medium text-[var(--ink-2)]">
            <span
              aria-hidden="true"
              className={`h-2 w-2 shrink-0 rounded-full ${
                onlineBackendsCount > 0 ? "bg-[var(--ok)]" : "bg-[var(--bad)]"
              }`}
            />
            <span className="tabular-nums">
              {t("在线后端 {0}/{1}", onlineBackendsCount, totalBackendsCount)}
            </span>
          </span>

          {activeCount > 0 && (
            <Badge tone="brand" dot pulse className="tabular-nums">
              {t("{0} 个任务进行中", activeCount)}
            </Badge>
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
              className="btn-ghost inline-flex items-center gap-1 rounded-lg px-2 py-1 text-xs font-medium text-[var(--ink-2)]"
            >
              <Clock className="h-3.5 w-3.5 text-[var(--muted)]" />
              <span>{t("近期任务")}</span>
              <span className="font-mono text-[11px] tabular-nums text-[var(--muted)]">
                ({tasks.length})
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
            className="btn-ghost inline-flex items-center gap-0.5 rounded-lg px-2 py-1 text-xs font-medium text-[var(--brand-ink)]"
          >
            <span>{t("查看全部记录")}</span>
            <ChevronRight className="h-3.5 w-3.5" />
          </a>
        </div>
      </div>

      {/* Collapsible scannable recent tasks list */}
      {expanded && tasks.length > 0 && (
        <div className="divide-y divide-[var(--line)] border-t border-[var(--line)]">
          {tasks.map((task) => {
            const reviewLink = diagnosticReviewLink(task, actorId);
            const terminal = isTerminalState(task.state);
            const isRetesting = retestingTaskId === task.task_id;
            const diagMode = isDiagnosticMode(task.diagnostic_mode)
              ? task.diagnostic_mode
              : "";
            const isRouteDiag = diagMode ? routeSides(diagMode).length > 0 : false;
            const showStateBadge = !terminal || task.state !== "completed";
            return (
              <div
                key={task.task_id}
                className="flex items-center justify-between gap-2 px-4 py-2.5 transition-colors hover:bg-[var(--surface-2)]/45"
              >
                <a
                  href={`#task/${encodeURIComponent(task.task_id)}`}
                  className="flex min-w-0 flex-1 items-start gap-2"
                >
                  <span
                    className={`mt-1.5 h-2 w-2 shrink-0 rounded-full ${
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
                      {task.title ||
                        task.source_label ||
                        (task.report_number
                          ? `${t("检测报告")} #${task.report_number}`
                          : task.task_id)}
                    </div>
                    <div className="mt-1 flex flex-wrap items-center gap-1.5 text-[11px] text-[var(--muted)] tabular-nums">
                      <span>{formatRelativeTime(task.created_at)}</span>
                      {task.progress?.nodes_total ? (
                        <span>
                          · {task.progress.nodes_total} {t("节点")}
                        </span>
                      ) : null}
                      {task.schedule_id ? (
                        <Badge tone="info">
                          <CalendarClock className="h-2.5 w-2.5 shrink-0" />
                          {t("巡检")}
                        </Badge>
                      ) : task.subscription_id ? (
                        <Badge tone="neutral">
                          <Layers className="h-2.5 w-2.5 shrink-0" />
                          {t("订阅")}
                        </Badge>
                      ) : null}
                      {diagMode && (
                        <Badge tone="brand">
                          {isRouteDiag ? (
                            <Route className="h-2.5 w-2.5 shrink-0" />
                          ) : (
                            <Gauge className="h-2.5 w-2.5 shrink-0" />
                          )}
                          <span className="truncate">
                            {t(diagnosticLabels[diagMode])}
                          </span>
                        </Badge>
                      )}
                      {showStateBadge && (
                        <Badge tone={statusTone(task.state)}>
                          {statusLabel(task.state)}
                        </Badge>
                      )}
                      {task.ephemeral && !showStateBadge && (
                        <Badge tone="warn">
                          <Shield className="h-2.5 w-2.5" />
                          {t("零存留")}
                        </Badge>
                      )}
                    </div>
                  </div>
                </a>

                <div className="flex shrink-0 items-center gap-0.5">
                  {terminal && reviewLink && (
                    <a
                      href={reviewLink}
                      aria-label={t("重新诊断")}
                      title={t("重新诊断")}
                      className="btn-ghost inline-flex h-7 w-7 items-center justify-center rounded-lg text-[var(--brand-ink)]"
                    >
                      <RotateCcw className="h-3.5 w-3.5 shrink-0" />
                    </a>
                  )}
                  {terminal && !task.diagnostic_mode && !task.ephemeral && onRetest && (
                    <button
                      type="button"
                      disabled={Boolean(retestingTaskId)}
                      onClick={() => onRetest(task.task_id)}
                      title={t("重新测试")}
                      aria-label={t("重新测试")}
                      className="btn-ghost inline-flex h-7 w-7 items-center justify-center rounded-lg text-[var(--muted)] hover:text-[var(--brand-ink)]"
                    >
                      {isRetesting ? (
                        <Loader2 className="h-3.5 w-3.5 animate-spin" />
                      ) : (
                        <RotateCcw className="h-3.5 w-3.5" />
                      )}
                    </button>
                  )}
                  <a
                    href={`#task/${encodeURIComponent(task.task_id)}`}
                    aria-label={t("查看详情")}
                    className="inline-flex h-7 w-7 items-center justify-center rounded-lg text-[var(--muted)] transition-colors hover:bg-[var(--surface-2)] hover:text-[var(--ink)]"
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
