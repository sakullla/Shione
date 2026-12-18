import React, { useMemo } from "react";
import { AlertCircle, Pin, Server } from "lucide-react";
import { t } from "@/i18n";
import { Badge } from "@/components/ui";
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

  return (
    <div className="border-b border-[var(--line)] px-4 py-3.5 sm:px-6 sm:py-5">
      <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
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

        <span
          className={`rounded-full border px-2.5 py-0.5 font-mono text-[11px] font-semibold tabular-nums ${
            needsSelection
              ? "border-[var(--warn-line)] bg-[var(--warn-soft)] text-[var(--warn)]"
              : "border-[var(--line)] bg-[var(--surface-2)]/80 text-[var(--muted)]"
          }`}
        >
          {maxBackends > 1
            ? t("已选 {0} / 最多 {1} 个", selectedBackends.length, maxBackends)
            : selectedBackends.length > 0
              ? t("已选 1 个（单选）")
              : t("待选择（单选）")}
        </span>
      </div>

      {needsSelection && pinnedOfflineNames.length > 0 ? (
        <div
          role="status"
          data-testid="backend-selection-prompt"
          className="mb-3 flex items-center gap-2 rounded-xl border border-[var(--warn-line)] bg-[var(--warn-soft)]/65 px-3 py-2 text-xs font-medium text-[var(--ink)]"
        >
          <AlertCircle className="h-4 w-4 shrink-0 text-[var(--warn)]" />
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
        compactThreshold={8}
        columns={3}
        maxHeightClass="max-h-72"
        highlightUnselected={needsSelection}
      />
    </div>
  );
}
