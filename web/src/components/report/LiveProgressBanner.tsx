import React from "react";
import { t } from "@/i18n";
import { formatElapsed } from "@/lib/format";
import type { TaskStreamMode } from "@/lib/taskStream";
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
  const progressOk = status.progress?.done || 0;
  const progressFailed = status.progress?.failed || 0;
  const progressSkipped = status.progress?.skipped || 0;
  const progressDone = progressOk + progressFailed + progressSkipped;
  const progressRemaining = Math.max(0, progressTotal - progressDone);
  const progressPct =
    progressTotal > 0
      ? Math.min(100, Math.round((progressDone / progressTotal) * 100))
      : 0;

  const isQueued = status.state === "pending";
  const queuePos = Number(status.queue_position || 0);
  const queueLen = Math.max(queuePos, Number(status.queue_length || 0));

  const backendEntries = Object.entries(status.backend_progress || {});

  const stageLabel =
    status.state === "canceling"
      ? t("正在停止")
      : isQueued
        ? t("排队调度")
        : progressPct >= 92 && progressTotal > 0
          ? t("收尾汇总中")
          : progressDone > 0
            ? t("正在并发检测")
            : t("初始化连接");

  const streamLabel =
    streamMode === "sse"
      ? t("实时推送")
      : streamMode === "reconnecting"
        ? t("重连中…")
        : streamMode === "polling"
          ? t("轮询同步")
          : "";

  return (
    <section
      className={`card-surface rounded-xl px-4 py-3 sm:px-5 sm:py-3.5 ${className}`}
      aria-live="polite"
    >
      {/* Row 1: Percentage / State + Stage + Stream pill + Top-right actions */}
      <div className="flex items-center justify-between gap-2.5">
        <div className="flex min-w-0 flex-wrap items-center gap-2 tabular-nums">
          <span
            aria-hidden="true"
            className={`h-2 w-2 shrink-0 rounded-full ${
              isQueued
                ? "bg-[var(--warn)] text-[var(--warn)] status-pulse"
                : status.state === "canceling"
                  ? "bg-[var(--muted)]"
                  : "bg-[var(--brand)] text-[var(--brand)] status-pulse"
            }`}
          />
          {status.state === "canceling" ? (
            <span className="text-sm font-semibold text-[var(--ink)]">
              {t("正在停止…")}
            </span>
          ) : isQueued ? (
            <span className="text-sm font-semibold text-[var(--warn)]">
              {queuePos > 0
                ? t("排队等待中 · 第 {0} / {1} 位", queuePos, queueLen)
                : t("排队中")}
            </span>
          ) : (
            <span className="text-xl font-bold leading-none tracking-tight text-[var(--ink)]">
              {progressPct}%
            </span>
          )}
          <span className="inline-flex items-center rounded-md border border-[var(--line)] bg-[var(--surface-2)]/75 px-2 py-0.5 text-[11px] font-medium text-[var(--ink-2)]">
            {stageLabel}
          </span>
          {streamLabel && (
            <span
              className={`inline-flex items-center rounded-md px-2 py-0.5 text-[11px] font-medium ${
                streamMode === "reconnecting"
                  ? "bg-[var(--warn-soft)] text-[var(--warn)]"
                  : streamMode === "sse"
                    ? "bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                    : "bg-[var(--surface-2)] text-[var(--muted)]"
              }`}
            >
              {streamLabel}
            </span>
          )}
        </div>
        {actions && (
          <div className="flex shrink-0 items-center gap-2">{actions}</div>
        )}
      </div>

      {/* Row 2: Precision progress bar */}
      <div className="mt-2.5 h-2 w-full overflow-hidden rounded-full bg-[var(--surface-2)]">
        {isQueued ? (
          <div
            className="h-full rounded-full bg-[var(--warn)]/50 transition-[width] duration-300"
            style={{ width: "100%" }}
          />
        ) : (
          <div
            className="tide-progress-bar h-full rounded-full transition-[width] duration-300"
            style={{ width: `${Math.max(progressPct, 2)}%` }}
          />
        )}
      </div>

      {/* Row 3: Live counters + elapsed time */}
      <div className="mt-2 flex flex-wrap items-center justify-between gap-x-3 gap-y-1 text-xs text-[var(--muted)] tabular-nums">
        <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5">
          {!isQueued && (
            <>
              <span className="font-medium text-[var(--ink-2)]">
                {t("节点完成")} {status.progress?.nodes_done || 0}/{status.progress?.nodes_total || 0}
              </span>
              <span aria-hidden="true">·</span>
              <span>
                {t("检测项")} {progressDone}/{progressTotal}
              </span>
              {progressDone > 0 && (
                <>
                  <span aria-hidden="true">·</span>
                  <span className="text-[var(--ok)]">
                    {t("通过")} {progressOk}
                  </span>
                  {progressFailed > 0 && (
                    <span className="text-[var(--bad)]">
                      {t("失败")} {progressFailed}
                    </span>
                  )}
                  {progressRemaining > 0 && (
                    <span>
                      {t("待测")} {progressRemaining}
                    </span>
                  )}
                </>
              )}
              <span aria-hidden="true">·</span>
            </>
          )}
          <span>
            {isQueued ? t("已等待") : t("已耗时")}{" "}
            {formatElapsed(status.progress?.started_at || status.created_at)}
          </span>
          {streamMode &&
            streamMode !== "sse" &&
            Number.isFinite(Date.parse(status.updated_at)) && (
              <>
                <span aria-hidden="true">·</span>
                <span>
                  {t(
                    "上次更新 {0}",
                    new Date(status.updated_at).toLocaleTimeString()
                  )}
                </span>
              </>
            )}
        </div>
      </div>

      <p className="mt-1 text-xs text-[var(--muted)]">
        {isQueued
          ? t("正在等待空闲的测速后端，轮到后会自动开始。")
          : subtitle || t("已完成的节点会陆续显示，可随时查看。")}
      </p>

      {/* Per-backend micro-grid when multiple backends are active */}
      {!isQueued && backendEntries.length > 1 && (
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
                className="rounded-lg bg-[var(--surface-2)]/50 px-3 py-2"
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
