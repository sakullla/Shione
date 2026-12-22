import React, { useMemo, useState } from "react";
import {
  AlertTriangle,
  Bookmark,
  Check,
  ChevronDown,
  ChevronUp,
  Gauge,
  Globe,
  Layers,
  Loader2,
  Pin,
  Plus,
  Sparkles,
  X,
  Zap,
} from "lucide-react";
import { getLang, t } from "@/i18n";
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
    case "uspeed":
      return <Gauge className="h-3.5 w-3.5" />;
    case "topology":
      return <Globe className="h-3.5 w-3.5" />;
    case "full":
      return <Layers className="h-3.5 w-3.5" />;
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
  const [tagsExpanded, setTagsExpanded] = useState(false);
  const unavailableSet = useMemo(
    () => new Set(unavailableSelected),
    [unavailableSelected]
  );

  // When loaded from space defaults without an explicit preset click, highlight
  // the quick preset whose item set matches selectedItems identically so the
  // user gets instant visual confirmation of what is currently active.
  const effectiveActivePresetId = useMemo(() => {
    if (activePresetId) return activePresetId;
    if (editingRuleId || selectedItems.length === 0) return "";
    const selSet = new Set(selectedItems);
    for (const preset of quickPresets) {
      const pItems = preset.items ?? [];
      if (
        pItems.length === selSet.size &&
        pItems.every((id) => selSet.has(id))
      ) {
        return preset.id;
      }
    }
    return "";
  }, [activePresetId, editingRuleId, quickPresets, selectedItems]);

  const MAX_COLLAPSED_TAGS = 10;
  const visibleSelectedTags = useMemo(
    () =>
      tagsExpanded || selectedItems.length <= MAX_COLLAPSED_TAGS
        ? selectedItems
        : selectedItems.slice(0, MAX_COLLAPSED_TAGS),
    [selectedItems, tagsExpanded]
  );
  const hiddenTagCount = Math.max(
    0,
    selectedItems.length - visibleSelectedTags.length
  );

  const isEn = getLang() === "en";
  const displayItemLabel = (item?: TestItem | null, fallback = "") =>
    isEn ? item?.label_en || item?.label || fallback : item?.label || fallback;

  const groupedItems = useMemo(() => {
    const q = itemSearch.trim().toLowerCase();
    const groups = new Map<string, TestItem[]>();
    for (const item of items) {
      if (
        q &&
        !item.label.toLowerCase().includes(q) &&
        !(item.label_en || "").toLowerCase().includes(q) &&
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

  const showSelectedChips =
    !effectiveActivePresetId ||
    Boolean(editingRuleId) ||
    unavailableSelected.length > 0 ||
    selectedItems.length === 0;

  return (
    <div className="p-4 sm:p-5">
      {/* Row 1: Header + Space Default & Picker Toggle */}
      <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <h2 className="text-sm font-semibold tracking-tight text-[var(--ink)] sm:text-[15px]">
            {t("测试项目")}
          </h2>
          <span
            className={`text-xs font-medium tabular-nums ${
              selectedItems.length > 0 ? "text-[var(--muted)]" : "text-[var(--warn)]"
            }`}
          >
            {t("已选 {0} 项", selectedItems.length)}
          </span>
          {defaultItemsSource === "custom" && !activePresetId && !editingRuleId && (
            <Badge tone="brand" className="hidden sm:inline-flex">
              {t("空间默认")}
            </Badge>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-1.5">
          {canSaveSpaceDefault && selectedItems.length > 0 && (
            <button
              type="button"
              disabled={savingSpaceDefault}
              onClick={onOpenSaveSpaceDefault}
              className="btn-ghost inline-flex items-center gap-1 rounded-lg px-2 py-1.5 text-xs font-medium text-[var(--muted)] hover:text-[var(--brand-ink)]"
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
            className={`inline-flex items-center gap-1 rounded-lg px-2.5 py-1.5 text-xs font-medium transition-colors ${
              pickerOpen
                ? "border border-[var(--brand-line)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                : "btn-secondary"
            }`}
          >
            <Plus className="h-3.5 w-3.5" />
            <span>{t("自选检测项")}</span>
            {pickerOpen ? (
              <ChevronUp className="h-3.5 w-3.5 text-[var(--brand)]" />
            ) : (
              <ChevronDown className="h-3.5 w-3.5 text-[var(--muted)]" />
            )}
          </button>
        </div>
      </div>

      {/* Row 2: Compact Uniform Quick Preset Tiles */}
      {quickPresets.length > 0 && (
        <div
          className={`grid grid-cols-2 gap-2 ${
            quickPresets.length >= 3 ? "sm:grid-cols-3" : "sm:grid-cols-2"
          }`}
        >
          {quickPresets.map((preset) => {
            const active = effectiveActivePresetId === preset.id;
            return (
              <button
                key={preset.id}
                type="button"
                aria-pressed={active}
                title={preset.description}
                onClick={() => onSelectPreset(preset.id)}
                className={`group flex min-w-0 items-center justify-between gap-2 rounded-lg border px-3 py-2 text-left transition-colors ${
                  active
                    ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                    : "border-[var(--line-strong)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--brand-line)] hover:text-[var(--ink)] active:bg-[var(--surface-2)]"
                }`}
              >
                <span className="flex min-w-0 items-center gap-2">
                  <span
                    className={`shrink-0 ${
                      active
                        ? "text-[var(--brand)]"
                        : "text-[var(--muted)] group-hover:text-[var(--ink)]"
                    }`}
                  >
                    {presetIcon(preset.id)}
                  </span>
                  <span className="truncate text-xs font-semibold">
                    {preset.name}
                  </span>
                </span>
                <span className="flex shrink-0 items-center gap-1">
                  <span className="font-mono text-[11px] tabular-nums opacity-70">
                    {(preset.items ?? []).length}
                  </span>
                  {active && <Check className="h-3.5 w-3.5 text-[var(--brand)]" />}
                </span>
              </button>
            );
          })}
        </div>
      )}

      {/* Row 2B: Saved Custom Presets Strip */}
      {rules.length > 0 && (
        <div className="mt-3 flex flex-wrap items-center gap-1.5">
          <span className="inline-flex items-center gap-1 text-xs font-medium text-[var(--muted)]">
            <Bookmark className="h-3 w-3" />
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
                    className={`inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1 text-xs font-medium transition-colors ${
                      active
                        ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                        : "border-[var(--line-strong)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--brand-line)] hover:text-[var(--ink)]"
                    }`}
                  >
                    <span>{rule.name}</span>
                    {active && ruleModified && (
                      <span className="h-1.5 w-1.5 rounded-full bg-[var(--warn)]" />
                    )}
                  </button>
                );
              })
            }
          </PagedList>
        </div>
      )}

      {/* Row 3: Selected Test Item Chips (only shown for custom selections, rules, empty, or unavailable warnings) */}
      {showSelectedChips && (
        <div className="mt-3 flex flex-wrap items-center gap-1.5">
          {selectedItems.length === 0 ? (
            <span className="text-xs font-medium text-[var(--warn)]">
              {t("尚未选择检测项，请点击上方预设或「自选检测项」勾选。")}
            </span>
          ) : (
            <>
              {visibleSelectedTags.map((id) => {
                const item = itemsById.get(id);
                const label = displayItemLabel(item, id);
                const isUnavailable = unavailableSet.has(id);
                return (
                  <span
                    key={id}
                    className={`inline-flex items-center gap-1 rounded-md border px-2 py-0.5 text-xs font-medium ${
                      isUnavailable
                        ? "border-[var(--warn-line)] bg-[var(--warn-soft)] text-[var(--warn)]"
                        : "border-[var(--line)] bg-[var(--surface-2)] text-[var(--ink-2)]"
                    }`}
                  >
                    {isUnavailable && (
                      <AlertTriangle className="h-3 w-3 shrink-0" />
                    )}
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
              })}
              {hiddenTagCount > 0 && (
                <button
                  type="button"
                  onClick={() => setTagsExpanded(true)}
                  className="inline-flex items-center gap-1 rounded-md bg-[var(--surface-2)] px-2 py-0.5 text-xs font-medium text-[var(--brand-ink)] transition-colors hover:bg-[var(--brand-soft)]"
                >
                  +{hiddenTagCount} {t("展开全部")}
                </button>
              )}
              {tagsExpanded && selectedItems.length > MAX_COLLAPSED_TAGS && (
                <button
                  type="button"
                  onClick={() => setTagsExpanded(false)}
                  className="inline-flex items-center gap-1 rounded-md px-2 py-0.5 text-xs font-medium text-[var(--muted)] transition-colors hover:text-[var(--ink)]"
                >
                  {t("收起")}
                </button>
              )}
            </>
          )}

          {unavailableSelected.length > 0 && (
            <button
              type="button"
              onClick={onRemoveUnavailable}
              className="inline-flex items-center gap-1 rounded-lg border border-[var(--warn-line)] bg-[var(--warn-soft)] px-2.5 py-0.5 text-xs font-semibold text-[var(--warn)] transition-colors hover:bg-[var(--warn)] hover:text-white"
            >
              <AlertTriangle className="h-3 w-3" />
              {t("移除 {0} 个不可用项", unavailableSelected.length)}
            </button>
          )}
        </div>
      )}

      {/* Expandable Categorized Item Picker Panel */}
      {pickerOpen && (
        <div className="mt-3.5 rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/40 p-3.5 sm:p-4">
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
              containerClassName="w-full sm:w-64"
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
                    <span className="text-xs font-semibold text-[var(--muted)]">
                      {t(CATEGORY_LABELS[cat] || cat)}{" "}
                      <span className="font-mono font-normal tabular-nums">
                        ({pickedCount}/{availableList.length})
                      </span>
                    </span>
                    <div className="flex items-center gap-2.5 text-xs">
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
                                ? "border-[var(--brand)] bg-[var(--brand-soft)] font-semibold text-[var(--brand-ink)]"
                                : avail.available
                                  ? "border-[var(--line-strong)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--brand-line)] hover:text-[var(--ink)]"
                                  : "cursor-not-allowed border-[var(--line)] bg-[var(--surface-2)] text-[var(--muted)] opacity-55"
                          }`}
                        >
                          {checked && !avail.available ? (
                            <AlertTriangle className="h-3 w-3" />
                          ) : (
                            checked && <Check className="h-3 w-3" />
                          )}
                          <span>{displayItemLabel(item, item.id)}</span>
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
