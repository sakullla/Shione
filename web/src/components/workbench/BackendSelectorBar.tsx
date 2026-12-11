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
      <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-xl border border-[var(--brand-line)] bg-[var(--brand-soft)] text-[var(--brand)]">
            <Server className="h-3.5 w-3.5" />
          </span>
          <span className="text-[15px] font-semibold tracking-tight text-[var(--ink)]">
            {t("测速后端")}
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

        <span className="rounded-full bg-[var(--surface-2)]/80 px-2.5 py-0.5 text-xs font-medium text-[var(--muted)] tabular-nums">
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
          className="mb-3 flex items-center gap-2.5 rounded-2xl border border-[var(--warn-line)] bg-[var(--warn-soft)]/70 px-3.5 py-2.5 text-xs font-medium text-[var(--ink)]"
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

      <div className="flex flex-wrap gap-2">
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
              className={`inline-flex items-center gap-2 rounded-2xl border px-4 py-2.5 text-[13px] font-medium transition-all duration-150 ${
                offline
                  ? "cursor-not-allowed border-[var(--line)] bg-[var(--surface-2)]/70 text-[var(--muted)] opacity-55"
                  : checked
                    ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)] shadow-[0_2px_10px_-4px_var(--brand-glow)] ring-1 ring-inset ring-[var(--brand-line)]"
                    : needsSelection
                      ? "border-[var(--brand-line)]/75 bg-[var(--surface)] text-[var(--ink)] shadow-[var(--shadow-xs)] hover:-translate-y-px hover:border-[var(--brand)] hover:bg-[var(--brand-soft)]/45"
                      : "border-[var(--line-strong)] bg-[var(--surface)] text-[var(--ink-2)] shadow-[var(--shadow-xs)] hover:-translate-y-px hover:border-[var(--brand-line)] hover:bg-[var(--surface-2)]/55 hover:text-[var(--ink)]"
              }`}
            >
              <span
                aria-hidden="true"
                className={`h-2 w-2 shrink-0 rounded-full ${
                  offline
                    ? "bg-[var(--muted)]"
                    : b.state === "degraded"
                      ? "bg-[var(--warn)]"
                      : "bg-[var(--ok)]"
                }`}
              />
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
                <span className="flex h-4 w-4 shrink-0 items-center justify-center rounded-full bg-[var(--brand)] text-[var(--brand-on)]">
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
