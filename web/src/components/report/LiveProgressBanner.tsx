import React from "react";
import { Activity } from "lucide-react";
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
      className={`card-surface rounded-xl p-4 sm:p-4.5 ${className}`}
      aria-live="polite"
    >
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex min-w-0 items-center gap-3">
          <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg border border-[var(--brand-line)] bg-[var(--brand-soft)] text-[var(--brand-ink)]">
            <Activity className="h-4 w-4 animate-pulse" />
          </div>
          <div className="min-w-0">
            <div className="flex flex-wrap items-baseline gap-x-2.5 gap-y-0.5 tabular-nums">
              <span className="text-lg font-semibold tracking-tight text-[var(--ink)]">
                {progressPct}%
              </span>
              <span className="text-xs text-[var(--muted)]">
                {t("节点完成")} {status.progress?.nodes_done || 0} /{" "}
                {status.progress?.nodes_total || 0}
              </span>
              <span className="text-xs text-[var(--muted)]">
                · {t("检测项")} {progressDone} / {progressTotal}
              </span>
              <span className="text-xs text-[var(--muted)]">
                · {t("已耗时")}{" "}
                {formatElapsed(status.progress?.started_at || status.created_at)}
              </span>
            </div>
            <p className="mt-0.5 text-[11px] text-[var(--muted)]">
              {subtitle ||
                t("已完成的节点将实时流式展示在下方表格中，无需等待全部完成。")}
            </p>
          </div>
        </div>
        {actions && (
          <div className="flex shrink-0 items-center gap-2">{actions}</div>
        )}
      </div>

      {/* Precision hairline progress bar */}
      <div className="mt-3 h-1.5 w-full overflow-hidden rounded-full bg-[var(--surface-2)]">
        <div
          className="h-full rounded-full transition-[width] duration-300"
          style={{
            width: `${Math.max(3, progressPct)}%`,
            background: "linear-gradient(90deg, var(--brand), var(--brand-2))",
          }}
        />
      </div>

      {/* Per-backend micro-grid when multiple backends are active */}
      {backendEntries.length > 1 && (
        <div className="mt-3 grid grid-cols-1 gap-2 border-t border-[var(--line)] pt-3 sm:grid-cols-2 lg:grid-cols-3">
          {backendEntries.map(([bid, bp]) => {
            const bDone = bp.done + bp.failed + bp.skipped;
            const bPct =
              bp.total > 0
                ? Math.min(100, Math.round((bDone / bp.total) * 100))
                : 0;
            return (
              <div
                key={bid}
                className="rounded-lg border border-[var(--line)] bg-[var(--surface-2)]/55 px-3 py-2"
              >
                <div className="flex items-center justify-between gap-2 text-xs">
                  <span className="truncate font-medium text-[var(--ink)]">
                    {status.backend_names?.[bid] || bid}
                  </span>
                  <span className="shrink-0 font-mono text-[11px] text-[var(--muted)] tabular-nums">
                    {bp.nodes_done}/{bp.nodes_total} · {bPct}%
                  </span>
                </div>
                <div className="mt-1.5 h-1 overflow-hidden rounded-full bg-[var(--surface-3)]/80">
                  <div
                    className="h-full rounded-full bg-[var(--brand)] transition-[width] duration-300"
                    style={{ width: `${bPct}%` }}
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
