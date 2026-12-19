import React, { useState } from "react";
import {
  Activity,
  ChevronDown,
  ChevronRight,
  ChevronUp,
  Clock,
  Gauge,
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
  compact = false,
}: {
  tasks: TaskStatus[];
  onlineBackendsCount: number;
  totalBackendsCount: number;
  actorId?: string;
  onRetest?: (taskId: string) => void;
  retestingTaskId?: string | null;
  compact?: boolean;
}) {
  const activeCount = tasks.filter((item) => !isTerminalState(item.state)).length;
  const [expanded, setExpanded] = useState(compact || activeCount > 0);

  return (
    <div className="card-surface overflow-hidden rounded-2xl">
      <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-3">
        {/* Left: live backend status */}
        <div className="flex min-w-0 flex-wrap items-center gap-2 text-xs">
          <span className="inline-flex items-center gap-2 rounded-full border border-[var(--line)] bg-[var(--surface-2)]/75 px-2.5 py-1 font-semibold text-[var(--ink)]">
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
        </div>

        {/* Right: toggle & history link */}
        <div className="flex items-center gap-1">
          {tasks.length > 0 && (
            <button
              type="button"
              aria-expanded={expanded}
              onClick={() => setExpanded((v) => !v)}
              className="btn-ghost inline-flex items-center gap-1 rounded-full px-2 py-1 text-xs font-medium"
            >
              <Clock className="h-3.5 w-3.5 text-[var(--muted)]" />
              <span>{t("近期任务")}</span>
              <span className="rounded-full bg-[var(--surface-2)] px-1.5 py-px font-mono text-[10px] font-bold tabular-nums text-[var(--ink-2)]">
                {tasks.length}
              </span>
              {expanded ? (
                <ChevronUp className="h-3.5 w-3.5 text-[var(--muted)]" />
              ) : (
                <ChevronDown className="h-3.5 w-3.5 text-[var(--muted)]" />
              )}
            </button>
          )}
        </div>
      </div>

      {/* Collapsible recent tasks list */}
      {expanded && tasks.length > 0 && (
        <div className="divide-y divide-[var(--line)] border-t border-[var(--line)] bg-[var(--surface-2)]/28">
          {tasks.map((task) => {
            const reviewLink = diagnosticReviewLink(task, actorId);
            const terminal = isTerminalState(task.state);
            const isRetesting = retestingTaskId === task.task_id;
            const diagMode = isDiagnosticMode(task.diagnostic_mode)
              ? task.diagnostic_mode
              : "";
            const isRouteDiag = diagMode ? routeSides(diagMode).length > 0 : false;
            return (
              <div
                key={task.task_id}
                className="flex items-center justify-between gap-2 px-4 py-2.5 transition-colors hover:bg-[var(--surface-2)]/65"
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
                    <div className="flex flex-wrap items-center gap-x-1.5 gap-y-0.5">
                      <span className="max-w-full truncate text-[12.5px] font-semibold text-[var(--ink)]">
                        {task.title ||
                          task.source_label ||
                          (task.report_number
                            ? `${t("检测报告")} #${task.report_number}`
                            : task.task_id)}
                      </span>
                      <Badge tone={statusTone(task.state)}>
                        {statusLabel(task.state)}
                      </Badge>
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
                      {task.ephemeral && (
                        <Badge tone="warn">
                          <Shield className="h-2.5 w-2.5" />
                          {t("零存留")}
                        </Badge>
                      )}
                    </div>
                    <div className="mt-0.5 flex flex-wrap items-center gap-x-1.5 text-[11px] text-[var(--muted)] tabular-nums">
                      <span>{formatRelativeTime(task.created_at)}</span>
                      {task.progress?.nodes_total ? (
                        <span>
                          · {task.progress.nodes_total} {t("节点")}
                        </span>
                      ) : null}
                      {(() => {
                        const bNames = (task.backends || [])
                          .map((id) => task.backend_names?.[id] || id)
                          .filter(Boolean);
                        if (bNames.length === 0) return null;
                        const label =
                          bNames.length > 1
                            ? `${bNames[0]} +${bNames.length - 1}`
                            : bNames[0];
                        return (
                          <span className="max-w-[112px] truncate text-[var(--ink-2)]/80">
                            · {label}
                          </span>
                        );
                      })()}
                    </div>
                  </div>
                </a>

                <div className="flex shrink-0 items-center gap-1">
                  {terminal && reviewLink && (
                    <a
                      href={reviewLink}
                      aria-label={t("重新诊断")}
                      title={t("重新诊断")}
                      className="inline-flex items-center gap-1 rounded-lg border border-[var(--diag-border-strong)] bg-[var(--brand-soft)]/70 px-2 py-1 text-[11px] font-semibold text-[var(--brand-ink)] transition-colors hover:bg-[var(--brand-soft)]"
                    >
                      <RotateCcw className="h-3 w-3 shrink-0" />
                      <span>{t("重新诊断")}</span>
                    </a>
                  )}
                  {terminal && !task.diagnostic_mode && !task.ephemeral && onRetest && (
                    <button
                      type="button"
                      disabled={Boolean(retestingTaskId)}
                      onClick={() => onRetest(task.task_id)}
                      title={t("重新测试")}
                      aria-label={t("重新测试")}
                      className="btn-ghost inline-flex h-7 w-7 items-center justify-center rounded-full text-[var(--muted)] hover:text-[var(--brand-ink)]"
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
                    className="inline-flex h-7 w-7 items-center justify-center rounded-full text-[var(--muted)] transition-colors hover:bg-[var(--surface)] hover:text-[var(--ink)]"
                  >
                    <ChevronRight className="h-3.5 w-3.5" />
                  </a>
                </div>
              </div>
            );
          })}
          <div className="px-4 py-2 text-right">
            <a
              href="#history"
              className="inline-flex items-center gap-0.5 text-xs font-semibold text-[var(--brand-ink)] hover:underline"
            >
              {t("查看全部记录")}
              <ChevronRight className="h-3.5 w-3.5" />
            </a>
          </div>
        </div>
      )}
    </div>
  );
}
