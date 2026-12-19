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

function presetAccent(id: string): {
  icon: React.ReactNode;
  iconBg: string;
  bar: string;
} {
  switch (id) {
    case "fast":
      return {
        icon: <Zap className="h-4 w-4" />,
        iconBg: "from-sky-500 to-cyan-400",
        bar: "from-sky-400 to-cyan-400",
      };
    case "unlock":
      return {
        icon: <Sparkles className="h-4 w-4" />,
        iconBg: "from-violet-500 to-pink-400",
        bar: "from-violet-400 to-pink-400",
      };
    case "speed":
    case "uspeed":
      return {
        icon: <Gauge className="h-4 w-4" />,
        iconBg:
          id === "uspeed"
            ? "from-cyan-500 to-emerald-400"
            : "from-emerald-500 to-teal-400",
        bar:
          id === "uspeed"
            ? "from-cyan-400 to-emerald-400"
            : "from-emerald-400 to-teal-400",
      };
    case "topology":
      return {
        icon: <Globe className="h-4 w-4" />,
        iconBg: "from-amber-500 to-sky-400",
        bar: "from-amber-400 to-sky-400",
      };
    case "full":
      return {
        icon: <Layers className="h-4 w-4" />,
        iconBg: "from-sky-500 via-indigo-500 to-pink-400",
        bar: "from-sky-400 via-indigo-400 to-pink-400",
      };
    default:
      return {
        icon: <Sparkles className="h-4 w-4" />,
        iconBg: "from-[var(--brand)] to-[var(--brand-2)]",
        bar: "from-[var(--brand)] to-[var(--brand-2)]",
      };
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
    <div className="px-4 py-3.5 sm:px-6 sm:py-5">
      {/* Row 1: Header + Space Default & Picker Toggle */}
      <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-1.5 sm:gap-2">
          <span className="step-pill shrink-0">03</span>
          <h2 className="inline-flex items-center gap-1.5 text-[15px] font-bold tracking-tight text-[var(--ink)]">
            <Sparkles className="h-4 w-4 text-[var(--brand)]" aria-hidden="true" />
            <span>{t("测试项目")}</span>
          </h2>
          <Badge tone={selectedItems.length > 0 ? "neutral" : "warn"}>
            {t("已选 {0} 项", selectedItems.length)}
          </Badge>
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
              className="btn-ghost inline-flex items-center gap-1 rounded-xl px-2 py-1.5 text-xs font-semibold text-[var(--brand-ink)] hover:bg-[var(--brand-soft)] sm:gap-1.5 sm:px-2.5"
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
            className={`inline-flex items-center gap-1 rounded-xl px-2.5 py-1.5 text-xs font-semibold transition-all sm:gap-1.5 sm:px-3 ${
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

      {/* Row 2: Color-Coded Modern Scenario Preset Cards (balanced 3x2 for 6 presets) */}
      {quickPresets.length > 0 && (
        <div
          className={`grid grid-cols-2 gap-2.5 ${
            quickPresets.length === 6
              ? "sm:grid-cols-3"
              : quickPresets.length === 5
                ? "sm:grid-cols-3 xl:grid-cols-5"
                : quickPresets.length >= 4
                  ? "sm:grid-cols-4"
                  : quickPresets.length === 3
                    ? "sm:grid-cols-3"
                    : "sm:grid-cols-2"
          }`}
        >
          {quickPresets.map((preset) => {
            const active = effectiveActivePresetId === preset.id;
            const accent = presetAccent(preset.id);
            return (
              <button
                key={preset.id}
                type="button"
                aria-pressed={active}
                title={preset.description}
                onClick={() => onSelectPreset(preset.id)}
                className={`group relative flex flex-col items-start gap-2 overflow-hidden rounded-2xl border p-3.5 text-left transition-all duration-150 ${
                  active
                    ? "border-[var(--brand)] bg-[var(--brand-soft)] shadow-[0_6px_18px_-8px_var(--brand-glow)] ring-1 ring-inset ring-[var(--brand-line)]"
                    : "border-[var(--line)] bg-[var(--surface-2)]/38 hover:-translate-y-0.5 hover:border-[var(--brand-line)] hover:bg-[var(--surface)] hover:shadow-[var(--shadow-sm)]"
                }`}
              >
                {/* Top color-coded accent bar: prominent when active, subtle reveal on hover */}
                <span
                  aria-hidden="true"
                  className={`absolute inset-x-0 top-0 h-[2.5px] bg-gradient-to-r ${accent.bar} transition-opacity duration-150 ${
                    active ? "opacity-100" : "opacity-0 group-hover:opacity-75"
                  }`}
                />

                <div className="flex w-full items-center justify-between gap-2">
                  <span
                    className={`flex h-8 w-8 shrink-0 items-center justify-center rounded-xl transition-all ${
                      active
                        ? `bg-gradient-to-br ${accent.iconBg} text-white shadow-[0_3px_10px_-3px_var(--brand-glow)]`
                        : "border border-[var(--line)] bg-[var(--surface)] text-[var(--muted)] shadow-[var(--shadow-xs)] group-hover:text-[var(--brand)]"
                    }`}
                  >
                    {accent.icon}
                  </span>
                  <div className="flex items-center gap-1">
                    {active && (
                      <Check className="h-3.5 w-3.5 text-[var(--brand)]" />
                    )}
                    <span
                      className={`rounded-full px-2 py-0.5 font-mono text-[10.5px] font-bold tabular-nums ${
                        active
                          ? "bg-[var(--surface)]/90 text-[var(--brand-ink)]"
                          : "bg-[var(--surface)] text-[var(--muted)]"
                      }`}
                    >
                      {(preset.items ?? []).length}
                    </span>
                  </div>
                </div>

                <div className="min-w-0 w-full">
                  <div
                    className={`truncate text-[13px] font-bold ${
                      active ? "text-[var(--brand-ink)]" : "text-[var(--ink)]"
                    }`}
                  >
                    {preset.name}
                  </div>
                  {preset.description && (
                    <div className="mt-0.5 line-clamp-2 text-[11px] leading-snug text-[var(--muted)]">
                      {preset.description}
                    </div>
                  )}
                </div>
              </button>
            );
          })}
        </div>
      )}

      {/* Row 2B: Saved Custom Presets Strip */}
      {rules.length > 0 && (
        <div className="mt-3.5 flex flex-wrap items-center gap-1.5">
          <span className="inline-flex items-center gap-1 text-xs font-semibold text-[var(--muted)]">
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
                    className={`inline-flex items-center gap-1.5 rounded-full border px-3 py-1 text-xs font-semibold transition-all ${
                      active
                        ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)] shadow-[var(--shadow-xs)]"
                        : "border-[var(--line-strong)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--brand-line)] hover:bg-[var(--surface-2)]"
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

      {/* Row 3: Selected Test Item Tags (collapsible scannable pill strip) */}
      <div className="mt-3.5 flex flex-wrap items-center gap-1.5">
        {selectedItems.length === 0 ? (
          <span className="text-xs font-medium text-[var(--warn)]">
            {t("尚未选择检测项，请点击上方预设或「自选检测项」勾选。")}
          </span>
        ) : (
          <>
            {visibleSelectedTags.map((id) => {
              const item = itemsById.get(id);
              const label = item?.label || id;
              const isUnavailable = unavailableSet.has(id);
              return (
                <span
                  key={id}
                  className={`inline-flex items-center gap-1 rounded-full border px-2.5 py-0.5 text-xs font-medium ${
                    isUnavailable
                      ? "border-[var(--warn-line)] bg-[var(--warn-soft)] text-[var(--warn)]"
                      : "border-[var(--line)] bg-[var(--surface-2)]/80 text-[var(--ink-2)]"
                  }`}
                >
                  {isUnavailable && <AlertTriangle className="h-3 w-3 shrink-0" />}
                  <span>{label}</span>
                  {item && (
                    <button
                      type="button"
                      aria-label={t("移除 {0}", label)}
                      onClick={() => onToggleItem(item, true)}
                      className="ml-0.5 rounded-full p-0.5 text-[var(--muted)] transition-colors hover:bg-[var(--surface-3)] hover:text-[var(--ink)]"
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
                className="inline-flex items-center gap-1 rounded-full border border-dashed border-[var(--line-strong)] bg-[var(--surface)] px-2.5 py-0.5 text-xs font-semibold text-[var(--brand-ink)] transition-colors hover:border-[var(--brand-line)] hover:bg-[var(--brand-soft)]"
              >
                +{hiddenTagCount} {t("展开全部")}
              </button>
            )}
            {tagsExpanded && selectedItems.length > MAX_COLLAPSED_TAGS && (
              <button
                type="button"
                onClick={() => setTagsExpanded(false)}
                className="inline-flex items-center gap-1 rounded-full border border-[var(--line)] px-2.5 py-0.5 text-xs font-medium text-[var(--muted)] transition-colors hover:text-[var(--ink)]"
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
            className="inline-flex items-center gap-1 rounded-full border border-[var(--warn-line)] bg-[var(--warn-soft)] px-3 py-0.5 text-xs font-semibold text-[var(--warn)] transition-colors hover:bg-[var(--warn)] hover:text-white"
          >
            <AlertTriangle className="h-3 w-3" />
            {t("移除 {0} 个不可用项", unavailableSelected.length)}
          </button>
        )}
      </div>

      {/* Expandable Categorized Item Picker Panel */}
      {pickerOpen && (
        <div className="mt-4 rounded-2xl border border-[var(--line-strong)] bg-[var(--surface-2)]/42 p-4">
          <div className="mb-3.5 flex flex-wrap items-center justify-between gap-2.5">
            <span className="text-xs font-bold text-[var(--ink)]">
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

          <div className="space-y-4">
            {groupedItems.map(([cat, list]) => {
              const availableList = list.filter(
                (it) => availabilityOf(it).available
              );
              const pickedCount = list.filter((it) =>
                selectedItems.includes(it.id)
              ).length;
              return (
                <div key={cat}>
                  <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
                    <span className="text-[11px] font-bold uppercase tracking-wider text-[var(--muted)]">
                      {t(CATEGORY_LABELS[cat] || cat)}{" "}
                      <span className="font-mono font-normal tabular-nums">
                        ({pickedCount}/{availableList.length})
                      </span>
                    </span>
                    <div className="flex items-center gap-2.5 text-[11px]">
                      {availableList.length > 0 &&
                        pickedCount < availableList.length && (
                          <button
                            type="button"
                            onClick={() => onSelectCategoryAll(availableList)}
                            className="font-semibold text-[var(--brand-ink)] hover:underline"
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
                          className={`inline-flex items-center gap-1.5 rounded-xl border px-3 py-1.5 text-xs font-medium transition-all ${
                            checked && !avail.available
                              ? "border-[var(--warn)] bg-[var(--warn-soft)] text-[var(--warn)]"
                              : checked
                                ? "border-[var(--brand)] bg-[var(--brand-soft)] font-semibold text-[var(--brand-ink)] shadow-[var(--shadow-xs)]"
                                : avail.available
                                  ? "border-[var(--line)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--brand-line)] hover:text-[var(--ink)]"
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
