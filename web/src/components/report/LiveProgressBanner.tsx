import React from "react";
import { Activity, Clock, Layers } from "lucide-react";
import { t } from "@/i18n";
import { formatElapsed } from "@/lib/format";
import type { TaskStatus } from "@/types/api";

export function LiveProgressBanner({
  status,
  subtitle,
  actions,
  className = "",
}: {
  status: TaskStatus;
  subtitle?: string;
  actions?: React.ReactNode;
  className?: string;
}) {
  const progressTotal = status.progress?.total || 0;
  const progressDone =
    (status.progress?.done || 0) +
    (status.progress?.failed || 0) +
    (status.progress?.skipped || 0);
  const progressPct =
    progressTotal > 0
      ? Math.min(100, Math.round((progressDone / progressTotal) * 100))
      : 0;

  const backendEntries = Object.entries(status.backend_progress || {});

  return (
    <section
      className={`card-surface hud-frame relative overflow-hidden rounded-2xl p-4.5 sm:p-5 ${className}`}
      aria-live="polite"
    >
      <div aria-hidden="true" className="prism-ribbon absolute inset-x-0 top-0" />
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex min-w-0 items-center gap-3.5">
          <div className="relative flex h-11 w-11 shrink-0 items-center justify-center rounded-2xl border border-[var(--brand-line)] bg-gradient-to-br from-[var(--brand-soft)] to-transparent text-[var(--brand)] shadow-[0_4px_16px_-6px_var(--brand-glow)]">
            <Activity className="h-5 w-5 animate-pulse" />
          </div>
          <div className="min-w-0">
            <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1 tabular-nums">
              <span className="text-2xl font-bold tracking-tight text-[var(--ink)]">
                {progressPct}%
              </span>
              <span className="inline-flex items-center gap-1 rounded-full border border-[var(--line)] bg-[var(--surface-2)]/75 px-2.5 py-0.5 text-xs font-medium text-[var(--ink-2)]">
                {t("节点完成")} {status.progress?.nodes_done || 0} /{" "}
                {status.progress?.nodes_total || 0}
              </span>
              <span className="inline-flex items-center gap-1 text-xs text-[var(--muted)]">
                <Layers className="h-3.5 w-3.5" />
                {t("检测项")} {progressDone} / {progressTotal}
              </span>
              <span className="inline-flex items-center gap-1 text-xs text-[var(--muted)]">
                <Clock className="h-3.5 w-3.5" />
                {t("已耗时")}{" "}
                {formatElapsed(status.progress?.started_at || status.created_at)}
              </span>
            </div>
            <p className="mt-1 text-xs text-[var(--muted)]">
              {subtitle ||
                t("已完成的节点将实时流式展示在下方表格中，无需等待全部完成。")}
            </p>
          </div>
        </div>
        {actions && (
          <div className="flex shrink-0 items-center gap-2">{actions}</div>
        )}
      </div>

      {/* Flowing Luminous Tidal Progress Bar */}
      <div className="mt-4 h-2.5 w-full overflow-hidden rounded-full bg-[var(--surface-2)] p-0.5">
        <div
          className="tide-progress-bar h-full rounded-full transition-[width] duration-300"
          style={{
            width: `${Math.max(4, progressPct)}%`,
          }}
        />
      </div>

      {/* Per-backend micro-grid when multiple backends are active */}
      {backendEntries.length > 1 && (
        <div className="mt-4 grid grid-cols-1 gap-2.5 border-t border-[var(--line)] pt-3.5 sm:grid-cols-2 lg:grid-cols-3">
          {backendEntries.map(([bid, bp]) => {
            const bDone = bp.done + bp.failed + bp.skipped;
            const bPct =
              bp.total > 0
                ? Math.min(100, Math.round((bDone / bp.total) * 100))
                : 0;
            return (
              <div
                key={bid}
                className="rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/55 px-3.5 py-2.5"
              >
                <div className="flex items-center justify-between gap-2 text-xs">
                  <span className="truncate font-semibold text-[var(--ink)]">
                    {status.backend_names?.[bid] || bid}
                  </span>
                  <span className="shrink-0 font-mono text-[11px] font-medium text-[var(--muted)] tabular-nums">
                    {bp.nodes_done}/{bp.nodes_total} · {bPct}%
                  </span>
                </div>
                <div className="mt-2 h-1.5 overflow-hidden rounded-full bg-[var(--surface-3)]/80">
                  <div
                    className="tide-progress-bar h-full rounded-full transition-[width] duration-300"
                    style={{ width: `${Math.max(2, bPct)}%` }}
                  />
                </div>
              </div>
            );
          })}
        </div>
      )}
    </section>
  );
}
