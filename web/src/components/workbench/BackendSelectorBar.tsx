import React, { useMemo } from "react";
import { AlertCircle, Check } from "lucide-react";
import { t } from "@/i18n";
import { BackendPicker, type BackendPickerItem } from "@/components/BackendPicker";
import type { BackendView } from "@/types/api";

export interface BackendSelectorBarProps {
  backends: BackendView[];
  selectedBackends: string[];
  pinnedBackends: string[];
  pinnedOfflineNames: string[];
  maxBackends: number;
  selectionMode: string;
  onToggleBackend: (id: string) => void;
  onChangeSelectedBackends?: (next: string[]) => void;
}

export function BackendSelectorBar({
  backends,
  selectedBackends,
  pinnedBackends,
  pinnedOfflineNames,
  maxBackends,
  selectionMode,
  onToggleBackend,
  onChangeSelectedBackends,
}: BackendSelectorBarProps) {
  const needsSelection =
    selectedBackends.length === 0 &&
    backends.some((b) => b.state !== "offline");

  const pickerItems = useMemo<BackendPickerItem[]>(() => {
    const pinnedSet = new Set(pinnedBackends);
    return backends.map((b) => {
      const offline = b.state === "offline";
      return {
        id: b.id,
        name: b.name || b.id,
        state: b.state,
        online: !offline,
        hidden: b.hidden,
        disabled: offline,
        pinned: pinnedSet.has(b.id),
        searchText: b.kind,
        title: offline ? t("该测速后端当前离线，不可选择") : b.name || b.id,
      };
    });
  }, [backends, pinnedBackends]);

  // Compact 1-line strip when auto_single with a single backend
  if (
    selectionMode === "auto_single" &&
    backends.length === 1 &&
    selectedBackends.length === 1
  ) {
    const sole = backends[0];
    return (
      <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-3 sm:px-5">
        <span className="text-sm font-semibold tracking-tight text-[var(--ink)] sm:text-[15px]">
          {t("测速后端")}
        </span>
        <button
          type="button"
          data-backend-id={sole.id}
          aria-pressed={true}
          onClick={() => onToggleBackend(sole.id)}
          className="inline-flex max-w-full items-center gap-2 rounded-lg border border-[var(--brand-line)] bg-[var(--brand-soft)] px-2.5 py-1 text-xs font-medium text-[var(--brand-ink)]"
        >
          <span
            aria-hidden="true"
            className={`h-1.5 w-1.5 shrink-0 rounded-full ${
              sole.state === "degraded" ? "bg-[var(--warn)]" : "bg-[var(--ok)]"
            }`}
          />
          <span className="truncate">{sole.name || sole.id}</span>
          <Check className="h-3 w-3 shrink-0 text-[var(--brand)]" />
        </button>
      </div>
    );
  }

  return (
    <div className="p-4 sm:p-5">
      <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
        <span className="text-sm font-semibold tracking-tight text-[var(--ink)] sm:text-[15px]">
          {t("测速后端")}
        </span>

        {(needsSelection || maxBackends > 1 || backends.length > 1) && (
          <span
            className={`text-xs font-medium tabular-nums ${
              needsSelection ? "text-[var(--warn)]" : "text-[var(--muted)]"
            }`}
          >
            {maxBackends > 1
              ? t("已选 {0} / 最多 {1} 个", selectedBackends.length, maxBackends)
              : selectedBackends.length > 0
                ? t("已选 1 个（单选）")
                : t("待选择（单选）")}
          </span>
        )}
      </div>

      {needsSelection && pinnedOfflineNames.length > 0 ? (
        <div
          role="status"
          data-testid="backend-selection-prompt"
          className="mb-3 flex items-center gap-2 rounded-xl border border-[var(--warn-line)] bg-[var(--warn-soft)]/70 px-3 py-2 text-xs font-medium text-[var(--ink)]"
        >
          <AlertCircle className="h-3.5 w-3.5 shrink-0 text-[var(--warn)]" />
          <span>
            {t(
              "默认测速后端（{0}）当前离线，请手动点选在线测速后端后开测。",
              pinnedOfflineNames.join(", ")
            )}
          </span>
        </div>
      ) : needsSelection ? (
        <p
          role="status"
          data-testid="backend-selection-prompt"
          className="mb-2.5 text-xs text-[var(--muted)]"
        >
          {t("当前存在多个在线测速后端，请先点选本次要使用的测速后端。")}
        </p>
      ) : null}

      <BackendPicker
        items={pickerItems}
        selectedIds={selectedBackends}
        onToggle={onToggleBackend}
        onChangeSelected={maxBackends > 1 ? onChangeSelectedBackends : undefined}
        compactThreshold={8}
        columns={2}
        maxHeightClass="max-h-72"
        highlightUnselected={needsSelection}
      />
    </div>
  );
}
