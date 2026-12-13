import React from "react";
import { AlertCircle, Check, Pin, Server } from "lucide-react";
import { t } from "@/i18n";
import { Badge } from "@/components/ui";
import type { BackendView } from "@/types/api";

export interface BackendSelectorBarProps {
  backends: BackendView[];
  selectedBackends: string[];
  pinnedBackends: string[];
  pinnedOfflineNames: string[];
  maxBackends: number;
  selectionMode: string;
  onToggleBackend: (id: string) => void;
}

export function BackendSelectorBar({
  backends,
  selectedBackends,
  pinnedBackends,
  pinnedOfflineNames,
  maxBackends,
  selectionMode,
  onToggleBackend,
}: BackendSelectorBarProps) {
  const needsSelection =
    selectedBackends.length === 0 &&
    backends.some((b) => b.state !== "offline");
  const pinnedSet = new Set(pinnedBackends);

  return (
    <div className="border-b border-[var(--line)] px-5 py-4 sm:px-6 sm:py-5">
      <div className="mb-3.5 flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <span className="step-pill shrink-0">02</span>
          <span className="inline-flex items-center gap-1.5 text-[15px] font-bold tracking-tight text-[var(--ink)]">
            <Server className="h-4 w-4 text-[var(--brand)]" aria-hidden="true" />
            <span>{t("测速后端")}</span>
          </span>
          {selectionMode === "pinned" && selectedBackends.length > 0 && (
            <Badge tone="brand">
              <Pin className="h-3 w-3" />
              {t("默认已固定")}
            </Badge>
          )}
          {selectionMode === "auto_single" && selectedBackends.length === 1 && (
            <Badge tone="neutral">{t("单后端自动选中")}</Badge>
          )}
        </div>

        <span className="rounded-full border border-[var(--line)] bg-[var(--surface-2)]/80 px-2.5 py-0.5 font-mono text-[11px] font-semibold text-[var(--muted)] tabular-nums">
          {maxBackends > 1
            ? t("已选 {0} / 最多 {1} 个", selectedBackends.length, maxBackends)
            : selectedBackends.length > 0
              ? t("已选 1 个（单选）")
              : t("待选择（单选）")}
        </span>
      </div>

      {needsSelection && (
        <div
          role="status"
          data-testid="backend-selection-prompt"
          className="mb-3.5 flex items-center gap-2.5 rounded-2xl border border-[var(--warn-line)] bg-[var(--warn-soft)]/75 px-3.5 py-2.5 text-xs font-medium text-[var(--ink)]"
        >
          <AlertCircle className="h-4 w-4 shrink-0 text-[var(--warn)]" />
          <span>
            {pinnedOfflineNames.length > 0
              ? t(
                  "默认测速后端（{0}）当前离线，请手动点选在线测速后端后开测。",
                  pinnedOfflineNames.join(", ")
                )
              : t("当前存在多个在线测速后端，请先点选本次要使用的测速后端。")}
          </span>
        </div>
      )}

      <div className="flex flex-wrap gap-2.5">
        {backends.map((b) => {
          const offline = b.state === "offline";
          const checked = selectedBackends.includes(b.id);
          const isPinned = pinnedSet.has(b.id);

          return (
            <button
              key={b.id}
              type="button"
              disabled={offline}
              aria-pressed={checked}
              data-backend-id={b.id}
              onClick={() => !offline && onToggleBackend(b.id)}
              title={
                offline
                  ? t("该测速后端当前离线，不可选择")
                  : b.name
              }
              className={`group relative inline-flex items-center gap-2.5 rounded-2xl border px-4 py-2.5 text-[13px] font-semibold transition-all duration-150 ${
                offline
                  ? "cursor-not-allowed border-[var(--line)] bg-[var(--surface-2)]/70 text-[var(--muted)] opacity-55"
                  : checked
                    ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)] shadow-[0_4px_14px_-6px_var(--brand-glow)] ring-1 ring-inset ring-[var(--brand-line)]"
                    : needsSelection
                      ? "border-[var(--brand-line)]/80 bg-[var(--surface)] text-[var(--ink)] shadow-[var(--shadow-xs)] hover:-translate-y-0.5 hover:border-[var(--brand)] hover:bg-[var(--brand-soft)]/45 hover:shadow-[var(--shadow-sm)]"
                      : "border-[var(--line-strong)] bg-[var(--surface)] text-[var(--ink-2)] shadow-[var(--shadow-xs)] hover:-translate-y-0.5 hover:border-[var(--brand-line)] hover:bg-[var(--surface-2)]/55 hover:text-[var(--ink)] hover:shadow-[var(--shadow-sm)]"
              }`}
            >
              <span className="relative flex h-2.5 w-2.5 shrink-0 items-center justify-center">
                {!offline && checked && (
                  <span className="absolute inline-flex h-full w-full animate-ping rounded-full bg-[var(--ok)] opacity-45" />
                )}
                <span
                  aria-hidden="true"
                  className={`relative h-2 w-2 rounded-full ${
                    offline
                      ? "bg-[var(--muted)]"
                      : b.state === "degraded"
                        ? "bg-[var(--warn)]"
                        : "bg-[var(--ok)]"
                  }`}
                />
              </span>
              <span className="max-w-[180px] truncate">{b.name}</span>
              {offline && (
                <span className="rounded-full bg-[var(--surface-3)] px-2 py-px text-[10px] font-medium text-[var(--muted)]">
                  {t("离线")}
                </span>
              )}
              {!offline && isPinned && (
                <Pin
                  aria-label={t("空间默认后端")}
                  className="h-3 w-3 shrink-0 opacity-75"
                />
              )}
              {b.hidden && <Badge tone="neutral">{t("隐藏")}</Badge>}
              {checked && !offline && (
                <span className="flex h-4.5 w-4.5 shrink-0 items-center justify-center rounded-full bg-gradient-to-br from-[var(--brand)] to-[var(--brand-2)] text-white shadow-[0_2px_6px_-2px_var(--brand-glow)]">
                  <Check className="h-2.5 w-2.5 stroke-[3]" />
                </span>
              )}
            </button>
          );
        })}
      </div>
    </div>
  );
}
