import React, { useMemo, useState } from "react";
import {
  AlertTriangle,
  Bookmark,
  Check,
  ChevronDown,
  ChevronUp,
  Gauge,
  Globe,
  Loader2,
  Pin,
  Plus,
  Sparkles,
  X,
  Zap,
} from "lucide-react";
import { t } from "@/i18n";
import { PagedList } from "@/components/PagedList";
import { Badge, SearchInput } from "@/components/ui";
import type { ItemAvailability } from "@/lib/itemAvailability";
import type { QuickPreset, Rule, TestItem } from "@/types/api";

const CATEGORY_LABELS: Record<string, string> = {
  connectivity: "基础连通与延迟",
  latency: "基础连通与延迟",
  bandwidth: "带宽测速",
  topology: "入口与出口拓扑",
  service: "流媒体与 AI 解锁",
  script: "扩展脚本",
};

function presetIcon(id: string): React.ReactNode {
  switch (id) {
    case "fast":
      return <Zap className="h-3.5 w-3.5" />;
    case "unlock":
      return <Sparkles className="h-3.5 w-3.5" />;
    case "speed":
      return <Gauge className="h-3.5 w-3.5" />;
    case "topology":
      return <Globe className="h-3.5 w-3.5" />;
    default:
      return <Sparkles className="h-3.5 w-3.5" />;
  }
}

export interface TestItemsBarProps {
  groupId?: string;
  quickPresets: QuickPreset[];
  rules: Rule[];
  items: TestItem[];
  itemsById: Map<string, TestItem>;
  selectedItems: string[];
  activePresetId: string;
  editingRuleId: string;
  ruleModified: boolean;
  defaultItemsSource: string;
  unavailableSelected: string[];
  availabilityOf: (item: TestItem) => ItemAvailability;
  onSelectPreset: (presetId: string) => void;
  onSelectRule: (rule: Rule) => void;
  onToggleItem: (item: TestItem, checked: boolean) => void;
  onSelectCategoryAll: (list: TestItem[]) => void;
  onClearCategory: (list: TestItem[]) => void;
  onRemoveUnavailable: () => void;
  canSaveSpaceDefault: boolean;
  savingSpaceDefault: boolean;
  onOpenSaveSpaceDefault: () => void;
}

export function TestItemsBar({
  groupId,
  quickPresets,
  rules,
  items,
  itemsById,
  selectedItems,
  activePresetId,
  editingRuleId,
  ruleModified,
  defaultItemsSource,
  unavailableSelected,
  availabilityOf,
  onSelectPreset,
  onSelectRule,
  onToggleItem,
  onSelectCategoryAll,
  onClearCategory,
  onRemoveUnavailable,
  canSaveSpaceDefault,
  savingSpaceDefault,
  onOpenSaveSpaceDefault,
}: TestItemsBarProps) {
  const [pickerOpen, setPickerOpen] = useState(false);
  const [itemSearch, setItemSearch] = useState("");
  const unavailableSet = useMemo(
    () => new Set(unavailableSelected),
    [unavailableSelected]
  );

  const groupedItems = useMemo(() => {
    const q = itemSearch.trim().toLowerCase();
    const groups = new Map<string, TestItem[]>();
    for (const item of items) {
      if (
        q &&
        !item.label.toLowerCase().includes(q) &&
        !item.id.toLowerCase().includes(q) &&
        !(item.description || "").toLowerCase().includes(q)
      ) {
        continue;
      }
      const cat = item.category || "connectivity";
      if (!groups.has(cat)) groups.set(cat, []);
      groups.get(cat)!.push(item);
    }
    return Array.from(groups.entries());
  }, [items, itemSearch]);

  return (
    <div className="border-b border-[var(--line)] px-4 py-3.5 sm:px-5 sm:py-4">
      {/* Row 1: Header + Space Default action */}
      <div className="mb-2.5 flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <h2 className="text-[14px] font-semibold tracking-tight text-[var(--ink)]">
            {t("测试项目")}
          </h2>
          <Badge tone={selectedItems.length > 0 ? "neutral" : "warn"}>
            {t("已选 {0} 项", selectedItems.length)}
          </Badge>
          {defaultItemsSource === "custom" && !activePresetId && !editingRuleId && (
            <Badge tone="brand">{t("空间默认")}</Badge>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-1.5">
          {canSaveSpaceDefault && selectedItems.length > 0 && (
            <button
              type="button"
              disabled={savingSpaceDefault}
              onClick={onOpenSaveSpaceDefault}
              className="btn-ghost inline-flex items-center gap-1 rounded-lg px-2.5 py-1 text-xs font-medium text-[var(--brand-ink)] hover:bg-[var(--brand-soft)]"
            >
              {savingSpaceDefault ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <Pin className="h-3.5 w-3.5" />
              )}
              {groupId ? t("设为群默认") : t("设为默认配置")}
            </button>
          )}

          <button
            type="button"
            aria-expanded={pickerOpen}
            onClick={() => setPickerOpen((v) => !v)}
            className="btn-secondary inline-flex items-center gap-1 rounded-lg px-2.5 py-1 text-xs font-medium"
          >
            <Plus className="h-3.5 w-3.5" />
            <span>{t("自选检测项")}</span>
            {pickerOpen ? (
              <ChevronUp className="h-3.5 w-3.5 text-[var(--muted)]" />
            ) : (
              <ChevronDown className="h-3.5 w-3.5 text-[var(--muted)]" />
            )}
          </button>
        </div>
      </div>

      {/* Row 2: One-row Quick Presets & Saved Presets strip */}
      <div className="flex flex-wrap items-center gap-1.5">
        {quickPresets.map((preset) => {
          const active = activePresetId === preset.id;
          return (
            <button
              key={preset.id}
              type="button"
              aria-pressed={active}
              title={preset.description}
              onClick={() => onSelectPreset(preset.id)}
              className={`inline-flex items-center gap-1.5 rounded-lg border px-3 py-1.5 text-xs font-medium transition-all ${
                active
                  ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)] ring-1 ring-inset ring-[var(--brand-line)]"
                  : "border-[var(--line-strong)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--brand-line)] hover:bg-[var(--surface-2)]/60 hover:text-[var(--ink)]"
              }`}
            >
              <span
                className={
                  active ? "text-[var(--brand)]" : "text-[var(--muted)]"
                }
              >
                {presetIcon(preset.id)}
              </span>
              <span>{preset.name}</span>
              <span className="text-[11px] opacity-65 tabular-nums">
                {(preset.items ?? []).length}
              </span>
            </button>
          );
        })}

        {rules.length > 0 && (
          <>
            <span
              aria-hidden="true"
              className="mx-1 hidden h-4 w-px bg-[var(--line-strong)] sm:inline-block"
            />
            <span className="inline-flex items-center gap-1 text-xs font-medium text-[var(--muted)]">
              <Bookmark className="h-3.5 w-3.5" />
              {t("常用预设")}
            </span>
            <PagedList
              key={groupId || "personal"}
              items={rules}
              pageSize={16}
              nameOf={(rule) => rule.name}
              searchClassName="w-full pt-1"
              pagerClassName="w-full rounded-xl border border-[var(--line)]"
            >
              {(page) =>
                page.map((rule) => {
                  const active = editingRuleId === rule.id;
                  return (
                    <button
                      key={rule.id}
                      type="button"
                      aria-pressed={active}
                      onClick={() => onSelectRule(rule)}
                      className={`inline-flex items-center gap-1 rounded-full border px-2.5 py-1 text-xs font-medium transition-colors ${
                        active
                          ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                          : "border-[var(--line-strong)] bg-[var(--surface)] text-[var(--ink-2)] hover:bg-[var(--surface-2)]"
                      }`}
                    >
                      <span>{rule.name}</span>
                      {active && ruleModified && (
                        <span className="text-[10px] text-[var(--warn)]">•</span>
                      )}
                    </button>
                  );
                })
              }
            </PagedList>
          </>
        )}
      </div>

      {/* Row 3: Selected Test Item Tags (always visible on first screen) */}
      <div className="mt-3 flex flex-wrap items-center gap-1.5">
        {selectedItems.length === 0 ? (
          <span className="text-xs text-[var(--warn)]">
            {t("尚未选择检测项，请点击上方预设或「自选检测项」勾选。")}
          </span>
        ) : (
          selectedItems.map((id) => {
            const item = itemsById.get(id);
            const label = item?.label || id;
            const isUnavailable = unavailableSet.has(id);
            return (
              <span
                key={id}
                className={`inline-flex items-center gap-1 rounded-md border px-2 py-0.5 text-xs font-medium ${
                  isUnavailable
                    ? "border-[var(--warn-line)] bg-[var(--warn-soft)] text-[var(--warn)]"
                    : "border-[var(--line)] bg-[var(--surface-2)]/75 text-[var(--ink-2)]"
                }`}
              >
                {isUnavailable && <AlertTriangle className="h-3 w-3 shrink-0" />}
                <span>{label}</span>
                {item && (
                  <button
                    type="button"
                    aria-label={t("移除 {0}", label)}
                    onClick={() => onToggleItem(item, true)}
                    className="ml-0.5 rounded p-0.5 text-[var(--muted)] transition-colors hover:bg-[var(--surface-3)] hover:text-[var(--ink)]"
                  >
                    <X className="h-3 w-3" />
                  </button>
                )}
              </span>
            );
          })
        )}

        {unavailableSelected.length > 0 && (
          <button
            type="button"
            onClick={onRemoveUnavailable}
            className="inline-flex items-center gap-1 rounded-md border border-[var(--warn-line)] bg-[var(--warn-soft)] px-2.5 py-0.5 text-xs font-medium text-[var(--warn)] transition-colors hover:bg-[var(--warn)] hover:text-white"
          >
            <AlertTriangle className="h-3 w-3" />
            {t("移除 {0} 个不可用项", unavailableSelected.length)}
          </button>
        )}
      </div>

      {/* Expandable Categorized Item Picker */}
      {pickerOpen && (
        <div className="mt-3.5 rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/30 p-3.5">
          <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
            <span className="text-xs font-semibold text-[var(--ink)]">
              {t("全部可用检测项")}
            </span>
            <SearchInput
              size="sm"
              value={itemSearch}
              onChange={setItemSearch}
              placeholder={t("搜索检测项名称或 ID…")}
              aria-label={t("搜索检测项名称或 ID…")}
              containerClassName="w-full sm:w-60"
            />
          </div>

          <div className="space-y-3.5">
            {groupedItems.map(([cat, list]) => {
              const availableList = list.filter(
                (it) => availabilityOf(it).available
              );
              const pickedCount = list.filter((it) =>
                selectedItems.includes(it.id)
              ).length;
              return (
                <div key={cat}>
                  <div className="mb-1.5 flex flex-wrap items-center justify-between gap-2">
                    <span className="text-[11px] font-semibold uppercase tracking-wider text-[var(--muted)]">
                      {t(CATEGORY_LABELS[cat] || cat)}{" "}
                      <span className="font-normal tabular-nums">
                        ({pickedCount}/{availableList.length})
                      </span>
                    </span>
                    <div className="flex items-center gap-2 text-[11px]">
                      {availableList.length > 0 &&
                        pickedCount < availableList.length && (
                          <button
                            type="button"
                            onClick={() => onSelectCategoryAll(availableList)}
                            className="font-medium text-[var(--brand-ink)] hover:underline"
                          >
                            {t("全选")}
                          </button>
                        )}
                      {pickedCount > 0 && (
                        <button
                          type="button"
                          onClick={() => onClearCategory(list)}
                          className="font-medium text-[var(--muted)] hover:text-[var(--bad)]"
                        >
                          {t("清空")}
                        </button>
                      )}
                    </div>
                  </div>

                  <div className="flex flex-wrap gap-1.5">
                    {list.map((item) => {
                      const checked = selectedItems.includes(item.id);
                      const avail = availabilityOf(item);
                      return (
                        <button
                          key={item.id}
                          type="button"
                          aria-pressed={checked}
                          data-item-id={item.id}
                          aria-disabled={
                            !avail.available && !checked ? true : undefined
                          }
                          data-unavailable={
                            !avail.available ? "true" : undefined
                          }
                          onClick={() => onToggleItem(item, checked)}
                          title={
                            avail.available
                              ? item.description || ""
                              : avail.reason || ""
                          }
                          className={`inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1.5 text-xs font-medium transition-colors ${
                            checked && !avail.available
                              ? "border-[var(--warn)] bg-[var(--warn-soft)] text-[var(--warn)]"
                              : checked
                                ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                                : avail.available
                                  ? "border-[var(--line)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--line-strong)]"
                                  : "cursor-not-allowed border-[var(--line)] bg-[var(--surface-2)] text-[var(--muted)] opacity-55"
                          }`}
                        >
                          {checked && !avail.available ? (
                            <AlertTriangle className="h-3 w-3" />
                          ) : (
                            checked && <Check className="h-3 w-3" />
                          )}
                          <span>{item.label}</span>
                        </button>
                      );
                    })}
                  </div>
                </div>
              );
            })}
          </div>
        </div>
      )}
    </div>
  );
}
