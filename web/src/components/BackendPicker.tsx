import React, { useMemo, useState } from "react";
import { Check, ChevronLeft, ChevronRight, Pin, X } from "lucide-react";
import { t } from "@/i18n";
import { Badge, SearchInput } from "@/components/ui";
import {
  deselectVisibleItems,
  filterBackendPickerItems,
  isItemOnline,
  paginatePickerItems,
  selectVisibleItems,
  type BackendPickerFilter,
  type BackendPickerItem,
} from "@/lib/backendPicker";

export type { BackendPickerFilter, BackendPickerItem };

export interface BackendPickerProps {
  items: BackendPickerItem[];
  selectedIds: string[];
  onToggle: (id: string) => void;
  /** Enables batch actions (select filtered / clear filtered / clear all). */
  onChangeSelected?: (next: string[]) => void;
  /** Show search/filter toolbar even when item count is small. */
  alwaysShowToolbar?: boolean;
  /** Automatically switch to scalable searchable/paginated panel above this count. */
  compactThreshold?: number;
  /** Maximum items rendered per page in scalable mode. */
  pageSize?: number;
  /** Column density for scalable grid layout. */
  columns?: 2 | 3;
  /** Scroll viewport max-height class for scalable mode. */
  maxHeightClass?: string;
  /** Accessibility role for option buttons ("checkbox" preserves role="checkbox" contracts). */
  itemRole?: "button" | "checkbox";
  /** Visual emphasis when selection is currently required (e.g. Workbench Step 02). */
  highlightUnselected?: boolean;
  /** Optional leading action rendered above the grid (e.g. "每次手动选择（不固定）"). */
  leadingSlot?: React.ReactNode;
  /** Show compact secondary ID hint when name differs from id. */
  showId?: boolean;
  searchPlaceholder?: string;
  emptyText?: string;
  /** Number of selected preview chips before collapsing into "+N". */
  maxSummaryChips?: number;
}

export function BackendPicker({
  items,
  selectedIds,
  onToggle,
  onChangeSelected,
  alwaysShowToolbar = false,
  compactThreshold = 8,
  pageSize = 48,
  columns = 2,
  maxHeightClass = "max-h-64",
  itemRole = "button",
  highlightUnselected = false,
  leadingSlot,
  showId = false,
  searchPlaceholder,
  emptyText,
  maxSummaryChips = 6,
}: BackendPickerProps) {
  const [query, setQuery] = useState("");
  const [filter, setFilter] = useState<BackendPickerFilter>("all");
  const [page, setPage] = useState(0);

  const selectedSet = useMemo(() => new Set(selectedIds), [selectedIds]);
  const itemsById = useMemo(() => {
    const map = new Map<string, BackendPickerItem>();
    for (const item of items) map.set(item.id, item);
    return map;
  }, [items]);

  const onlineCount = useMemo(
    () => items.reduce((acc, item) => acc + (isItemOnline(item) ? 1 : 0), 0),
    [items]
  );
  const hasOffline = onlineCount < items.length && onlineCount > 0;
  const scalable = alwaysShowToolbar || items.length > compactThreshold;

  const effectiveFilter: BackendPickerFilter =
    filter === "selected" && selectedIds.length === 0
      ? "all"
      : filter === "online" && !hasOffline
        ? "all"
        : filter;

  const filtered = useMemo(
    () =>
      scalable
        ? filterBackendPickerItems(items, selectedSet, query, effectiveFilter)
        : items,
    [scalable, items, selectedSet, query, effectiveFilter]
  );

  const paged = useMemo(
    () =>
      scalable
        ? paginatePickerItems(filtered, page, pageSize)
        : {
            page: 0,
            totalPages: 1,
            start: 0,
            end: filtered.length,
            items: filtered,
          },
    [scalable, filtered, page, pageSize]
  );

  const selectableFilteredCount = useMemo(
    () => filtered.reduce((acc, item) => acc + (item.disabled ? 0 : 1), 0),
    [filtered]
  );
  const selectedFilteredCount = useMemo(
    () => filtered.reduce((acc, item) => acc + (selectedSet.has(item.id) ? 1 : 0), 0),
    [filtered, selectedSet]
  );

  const showSummaryBar =
    scalable &&
    selectedIds.length > 0 &&
    (items.length > compactThreshold || Boolean(query.trim()) || effectiveFilter !== "all");

  const gridClass =
    columns === 3
      ? "grid grid-cols-1 gap-1.5 sm:grid-cols-2 lg:grid-cols-3"
      : "grid grid-cols-1 gap-1.5 sm:grid-cols-2";

  const renderDot = (item: BackendPickerItem, checked: boolean) => {
    if (!item.state) return null;
    const offline = item.state === "offline";
    const degraded = item.state === "degraded";
    return (
      <span className="relative flex h-2 w-2 shrink-0 items-center justify-center">
        {!offline && checked && !scalable && (
          <span className="absolute inline-flex h-full w-full animate-ping rounded-full bg-[var(--ok)] opacity-45" />
        )}
        <span
          aria-hidden="true"
          title={offline ? t("离线") : degraded ? t("波动") : t("在线")}
          className={`relative h-2 w-2 rounded-full ${
            offline
              ? "bg-[var(--muted)]"
              : degraded
                ? "bg-[var(--warn)]"
                : "bg-[var(--ok)]"
          }`}
        />
      </span>
    );
  };

  if (!scalable) {
    return (
      <div className="space-y-2">
        {leadingSlot && <div className="flex flex-wrap gap-2">{leadingSlot}</div>}
        <div className="flex flex-wrap gap-2">
          {items.map((item) => {
            const checked = selectedSet.has(item.id);
            const blocked = Boolean(item.disabled);
            const offline = item.state === "offline";
            const a11yProps =
              itemRole === "checkbox"
                ? { role: "checkbox" as const, "aria-checked": checked }
                : { "aria-pressed": checked };

            return (
              <button
                key={item.id}
                type="button"
                disabled={blocked}
                data-backend-id={item.id}
                {...a11yProps}
                onClick={() => !blocked && onToggle(item.id)}
                title={item.title || item.name}
                className={`inline-flex items-center gap-2 rounded-2xl border px-3.5 py-2 text-xs font-semibold transition-all duration-150 ${
                  blocked
                    ? "cursor-not-allowed border-[var(--line)] bg-[var(--surface-2)]/70 text-[var(--muted)] opacity-55"
                    : checked
                      ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)] shadow-[0_4px_14px_-6px_var(--brand-glow)] ring-1 ring-inset ring-[var(--brand-line)]"
                      : highlightUnselected
                        ? "border-[var(--brand-line)]/80 bg-[var(--surface)] text-[var(--ink)] shadow-[var(--shadow-xs)] hover:-translate-y-0.5 hover:border-[var(--brand)] hover:bg-[var(--brand-soft)]/45"
                        : "border-[var(--line-strong)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--brand-line)] hover:text-[var(--ink)]"
                }`}
              >
                {renderDot(item, checked)}
                <span className="max-w-[180px] truncate">{item.name}</span>
                {offline && (
                  <span className="rounded-full bg-[var(--surface-3)] px-1.5 py-px text-[10px] font-medium text-[var(--muted)]">
                    {t("离线")}
                  </span>
                )}
                {!offline && item.pinned && (
                  <Pin
                    aria-label={t("空间默认后端")}
                    className="h-3 w-3 shrink-0 opacity-75"
                  />
                )}
                {item.hidden && <Badge tone="neutral">{t("隐藏")}</Badge>}
                {item.badge && (
                  <Badge tone={item.badgeTone || "warn"}>{item.badge}</Badge>
                )}
                {checked && !blocked && (
                  <Check className="h-3.5 w-3.5 shrink-0 text-[var(--brand)]" />
                )}
              </button>
            );
          })}
        </div>
      </div>
    );
  }

  const visibleSummaryIds = selectedIds.slice(0, maxSummaryChips);
  const hiddenSummaryCount = Math.max(0, selectedIds.length - visibleSummaryIds.length);
  const showSecondaryId = showId || items.length > compactThreshold;

  return (
    <div className="rounded-2xl border border-[var(--line)] bg-[var(--surface-2)]/30">
      {/* Search, filter & batch toolbar */}
      <div className="flex flex-col gap-2 border-b border-[var(--line)] p-3">
        {leadingSlot && <div className="flex flex-wrap items-center gap-2">{leadingSlot}</div>}

        <div className="flex flex-col gap-2 sm:flex-row sm:items-center">
          <SearchInput
            size="sm"
            value={query}
            onChange={(next) => {
              setQuery(next);
              setPage(0);
            }}
            placeholder={searchPlaceholder || t("搜索节点名称或 ID（支持空格多关键词）…")}
            containerClassName="min-w-0 flex-1"
          />

          <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
            <button
              type="button"
              onClick={() => {
                setFilter("all");
                setPage(0);
              }}
              className={`rounded-lg border px-2 py-1 font-medium tabular-nums transition-colors ${
                effectiveFilter === "all"
                  ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                  : "border-[var(--line)] bg-[var(--surface)] text-[var(--muted)] hover:text-[var(--ink)]"
              }`}
            >
              {t("全部")} ({items.length})
            </button>

            {hasOffline && (
              <button
                type="button"
                onClick={() => {
                  setFilter("online");
                  setPage(0);
                }}
                className={`rounded-lg border px-2 py-1 font-medium tabular-nums transition-colors ${
                  effectiveFilter === "online"
                    ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                    : "border-[var(--line)] bg-[var(--surface)] text-[var(--muted)] hover:text-[var(--ink)]"
                }`}
              >
                {t("在线")} ({onlineCount})
              </button>
            )}

            {selectedIds.length > 0 && (
              <button
                type="button"
                onClick={() => {
                  setFilter("selected");
                  setPage(0);
                }}
                className={`rounded-lg border px-2 py-1 font-medium tabular-nums transition-colors ${
                  effectiveFilter === "selected"
                    ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                    : "border-[var(--line)] bg-[var(--surface)] text-[var(--muted)] hover:text-[var(--ink)]"
                }`}
              >
                {t("已选")} ({selectedIds.length})
              </button>
            )}
          </div>
        </div>

        {/* Batch selection actions */}
        {onChangeSelected && (
          <div className="flex flex-wrap items-center justify-between gap-2 text-[11px] text-[var(--muted)]">
            <span className="tabular-nums">
              {query.trim() || effectiveFilter !== "all"
                ? t("匹配 {0} / 共 {1} 个 · 已选 {2} 个", filtered.length, items.length, selectedIds.length)
                : t("共 {0} 个 · 已选 {1} 个", items.length, selectedIds.length)}
            </span>
            <div className="flex flex-wrap items-center gap-2.5">
              {selectableFilteredCount > 0 &&
                selectedFilteredCount < selectableFilteredCount && (
                  <button
                    type="button"
                    onClick={() =>
                      onChangeSelected(selectVisibleItems(selectedIds, filtered))
                    }
                    className="font-medium text-[var(--brand-ink)] hover:underline"
                  >
                    {query.trim() || effectiveFilter !== "all"
                      ? t("全选当前筛选")
                      : t("全选")}
                  </button>
                )}
              {selectedFilteredCount > 0 && (
                <button
                  type="button"
                  onClick={() =>
                    onChangeSelected(deselectVisibleItems(selectedIds, filtered))
                  }
                  className="font-medium text-[var(--muted)] hover:text-[var(--bad)]"
                >
                  {query.trim() || effectiveFilter !== "all"
                    ? t("取消当前筛选")
                    : t("清空已选")}
                </button>
              )}
            </div>
          </div>
        )}

        {/* Compact Selected Summary Strip */}
        {showSummaryBar && (
          <div className="flex flex-wrap items-center gap-1.5 border-t border-[var(--line)]/70 pt-2">
            <span className="text-[11px] font-medium text-[var(--muted)]">
              {t("已选")}：
            </span>
            {visibleSummaryIds.map((id) => {
              const item = itemsById.get(id);
              const label = item?.name || id;
              return (
                <span
                  key={id}
                  className="inline-flex max-w-[160px] items-center gap-1 rounded-full border border-[var(--brand-line)] bg-[var(--brand-soft)]/70 px-2 py-0.5 text-[11px] font-medium text-[var(--brand-ink)]"
                >
                  <span className="truncate">{label}</span>
                  <button
                    type="button"
                    aria-label={t("移除 {0}", label)}
                    onClick={() => onToggle(id)}
                    className="shrink-0 rounded-full p-0.5 hover:bg-[var(--brand-soft)]"
                  >
                    <X className="h-2.5 w-2.5" />
                  </button>
                </span>
              );
            })}
            {hiddenSummaryCount > 0 && (
              <button
                type="button"
                onClick={() => {
                  setFilter("selected");
                  setPage(0);
                }}
                className="rounded-full border border-[var(--line-strong)] bg-[var(--surface)] px-2 py-0.5 text-[11px] font-medium tabular-nums text-[var(--ink-2)] hover:border-[var(--brand-line)] hover:text-[var(--brand-ink)]"
              >
                +{hiddenSummaryCount}
              </button>
            )}
            {onChangeSelected && selectedIds.length > 1 && (
              <button
                type="button"
                onClick={() => onChangeSelected([])}
                className="ml-auto text-[11px] font-medium text-[var(--muted)] hover:text-[var(--bad)]"
              >
                {t("清空")}
              </button>
            )}
          </div>
        )}
      </div>

      {/* Bounded Scrollable Option Grid */}
      <div className={`${maxHeightClass} overflow-y-auto p-2.5`}>
        {paged.items.length === 0 ? (
          <div className="py-6 text-center text-xs text-[var(--muted)]">
            {emptyText || t("没有匹配的测速后端")}
          </div>
        ) : (
          <div className={gridClass}>
            {paged.items.map((item) => {
              const checked = selectedSet.has(item.id);
              const blocked = Boolean(item.disabled);
              const offline = item.state === "offline";
              const a11yProps =
                itemRole === "checkbox"
                  ? { role: "checkbox" as const, "aria-checked": checked }
                  : { "aria-pressed": checked };

              return (
                <button
                  key={item.id}
                  type="button"
                  disabled={blocked}
                  data-backend-id={item.id}
                  {...a11yProps}
                  onClick={() => !blocked && onToggle(item.id)}
                  title={
                    item.title ||
                    (item.name !== item.id ? `${item.name} (${item.id})` : item.name)
                  }
                  className={`flex min-w-0 items-center justify-between gap-2 rounded-xl border px-2.5 py-2 text-left text-xs transition-all duration-150 ${
                    blocked
                      ? "cursor-not-allowed border-[var(--line)] bg-[var(--surface-2)]/70 text-[var(--muted)] opacity-55"
                      : checked
                        ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)] ring-1 ring-inset ring-[var(--brand-line)]"
                        : highlightUnselected
                          ? "border-[var(--brand-line)]/75 bg-[var(--surface)] text-[var(--ink)] hover:border-[var(--brand)] hover:bg-[var(--brand-soft)]/40"
                          : "border-[var(--line)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--brand-line)] hover:text-[var(--ink)]"
                  }`}
                >
                  <div className="flex min-w-0 flex-1 items-center gap-2">
                    {renderDot(item, checked)}
                    <div className="min-w-0 flex-1">
                      <div className="flex items-center gap-1.5">
                        <span className="truncate font-medium">{item.name}</span>
                        {!offline && item.pinned && (
                          <Pin
                            aria-label={t("空间默认后端")}
                            className="h-3 w-3 shrink-0 opacity-75"
                          />
                        )}
                      </div>
                      {showSecondaryId && item.id !== item.name && (
                        <div className="truncate font-mono text-[10px] opacity-65">
                          {item.id}
                        </div>
                      )}
                    </div>
                  </div>

                  <div className="flex shrink-0 items-center gap-1">
                    {offline && (
                      <span className="rounded-full bg-[var(--surface-3)] px-1.5 py-px text-[10px] font-medium text-[var(--muted)]">
                        {t("离线")}
                      </span>
                    )}
                    {item.hidden && <Badge tone="neutral">{t("隐藏")}</Badge>}
                    {item.badge && (
                      <Badge tone={item.badgeTone || "warn"}>{item.badge}</Badge>
                    )}
                    <span
                      aria-hidden="true"
                      className={`flex h-4 w-4 shrink-0 items-center justify-center rounded-full border transition-colors ${
                        checked
                          ? "border-[var(--brand)] bg-[var(--brand)] text-[var(--brand-on)]"
                          : "border-[var(--line-strong)] bg-transparent"
                      }`}
                    >
                      {checked && <Check className="h-2.5 w-2.5 stroke-[3]" />}
                    </span>
                  </div>
                </button>
              );
            })}
          </div>
        )}
      </div>

      {/* Pagination Footer (when filtered results exceed pageSize) */}
      {paged.totalPages > 1 && (
        <div className="flex flex-wrap items-center justify-between gap-2 border-t border-[var(--line)] bg-[var(--surface-2)]/40 px-3 py-2 text-[11px] tabular-nums">
          <span className="text-[var(--muted)]">
            {t(
              "显示 {0}–{1} / 共 {2} 个",
              paged.start + 1,
              paged.end,
              filtered.length
            )}
          </span>
          <div className="flex items-center gap-1">
            <button
              type="button"
              disabled={paged.page === 0}
              onClick={() => setPage(paged.page - 1)}
              className="btn-secondary inline-flex items-center gap-0.5 rounded-lg px-2 py-1 text-[11px] font-medium"
            >
              <ChevronLeft className="h-3 w-3" />
              {t("上一页")}
            </button>
            <span className="min-w-[44px] text-center font-medium text-[var(--ink-2)]">
              {paged.page + 1} / {paged.totalPages}
            </span>
            <button
              type="button"
              disabled={paged.page + 1 >= paged.totalPages}
              onClick={() => setPage(paged.page + 1)}
              className="btn-secondary inline-flex items-center gap-0.5 rounded-lg px-2 py-1 text-[11px] font-medium"
            >
              {t("下一页")}
              <ChevronRight className="h-3 w-3" />
            </button>
          </div>
        </div>
      )}
    </div>
  );
}
