import React from "react";
import { Activity, Clock, Hourglass, Layers, Radio } from "lucide-react";
import { t } from "@/i18n";
import { formatElapsed } from "@/lib/format";
import type { TaskStreamMode } from "@/lib/taskStream";
import { Badge } from "@/components/ui";
import type { TaskStatus } from "@/types/api";

export function LiveProgressBanner({
  status,
  subtitle,
  actions,
  streamMode,
  className = "",
}: {
  status: TaskStatus;
  subtitle?: string;
  actions?: React.ReactNode;
  streamMode?: TaskStreamMode;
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

  const isQueued =
    status.state === "pending";
  const queuePos = Number(status.queue_position || 0);
  const queueLen = Math.max(queuePos, Number(status.queue_length || 0));

  const backendEntries = Object.entries(status.backend_progress || {});

  const streamBadge =
    streamMode === "sse" ? (
      <Badge tone="ok" className="text-[11px]">
        <Radio className="h-3 w-3" />
        {t("实时推送")}
      </Badge>
    ) : streamMode === "reconnecting" ? (
      <Badge tone="warn" className="text-[11px]">
        <Radio className="h-3 w-3 animate-pulse" />
        {t("重连中…")}
      </Badge>
    ) : streamMode === "polling" ? (
      <Badge tone="neutral" className="text-[11px]">
        {t("轮询同步")}
      </Badge>
    ) : null;

  return (
    <section
      className={`card-surface relative overflow-hidden rounded-2xl p-4.5 sm:p-5 ${className}`}
      aria-live="polite"
    >
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex min-w-0 items-center gap-3.5">
          <div
            className={`relative flex h-11 w-11 shrink-0 items-center justify-center rounded-2xl border ${
              isQueued
                ? "border-[var(--warn-line)] bg-gradient-to-br from-[var(--warn-soft)] to-transparent text-[var(--warn)]"
                : "border-[var(--brand-line)] bg-gradient-to-br from-[var(--brand-soft)] to-transparent text-[var(--brand)]"
            }`}
          >
            {isQueued ? (
              <Hourglass className="h-5 w-5 animate-pulse" />
            ) : (
              <Activity className="h-5 w-5 animate-pulse" />
            )}
          </div>
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1 tabular-nums">
              {status.state === "canceling" ? <span className="font-semibold">{t("正在停止…")}</span> : isQueued ? (
                <span className="text-lg font-bold tracking-tight text-[var(--ink)] sm:text-xl">
                  {queuePos > 0 ? t("排队等待中 · 第 {0} / {1} 位", queuePos, queueLen) : t("排队中")}
                </span>
              ) : (
                <span className="text-2xl font-bold tracking-tight text-[var(--ink)]">
                  {progressPct}%
                </span>
              )}
              {!isQueued && (
                <span className="inline-flex items-center gap-1 rounded-full border border-[var(--line)] bg-[var(--surface-2)]/75 px-2.5 py-0.5 text-xs font-medium text-[var(--ink-2)]">
                  {t("节点完成")} {status.progress?.nodes_done || 0} /{" "}
                  {status.progress?.nodes_total || 0}
                </span>
              )}
              {!isQueued && (
                <span className="inline-flex items-center gap-1 text-xs text-[var(--muted)]">
                  <Layers className="h-3.5 w-3.5" />
                  {t("检测项")} {progressDone} / {progressTotal}
                </span>
              )}
              <span className="inline-flex items-center gap-1 text-xs text-[var(--muted)]">
                <Clock className="h-3.5 w-3.5" />
                {isQueued ? t("已等待") : t("已耗时")}{" "}
                {formatElapsed(status.progress?.started_at || status.created_at)}
              </span>
              {streamBadge}
              {streamMode && streamMode !== "sse" && Number.isFinite(Date.parse(status.updated_at)) && (
                <span className="text-xs text-[var(--muted)]">
                  {t("上次更新 {0}", new Date(status.updated_at).toLocaleTimeString())}
                </span>
              )}
            </div>
            <p className="mt-1 text-xs text-[var(--muted)]">
              {isQueued
                ? t(
                    "正在等待空闲的测速后端，轮到后会自动开始。"
                  )
                : subtitle ||
                  t("已完成的节点会陆续显示，可随时查看。")}
            </p>
          </div>
        </div>
        {actions && (
          <div className="flex shrink-0 items-center gap-2">{actions}</div>
        )}
      </div>

      {/* Flowing Luminous Tidal Progress Bar */}
      <div className="mt-4 h-2.5 w-full overflow-hidden rounded-full bg-[var(--surface-2)] p-0.5">
        {isQueued ? (
          <div
            className="h-full rounded-full bg-[var(--warn)]/45 transition-[width] duration-300"
            style={{ width: "100%" }}
          />
        ) : (
          <div
            className="tide-progress-bar h-full rounded-full transition-[width] duration-300"
            style={{
              width: `${progressPct}%`,
            }}
          />
        )}
      </div>

      {/* Per-backend micro-grid when multiple backends are active */}
      {!isQueued && backendEntries.length > 1 && (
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
