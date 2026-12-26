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
  /** Automatically switch to scalable searchable/paginated panel at or above this count. */
  compactThreshold?: number;
  /** Maximum items rendered per page in scalable mode. */
  pageSize?: number;
  /** Column density for card grid layout. */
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
  compactThreshold = 7,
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
  const scalable = alwaysShowToolbar || items.length >= compactThreshold;
  const isCompactChips = !scalable && items.length <= 6;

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
    (items.length >= compactThreshold || Boolean(query.trim()) || effectiveFilter !== "all");

  const showSecondaryId = showId || scalable;

  const gridClass =
    columns === 3
      ? "grid grid-cols-1 gap-1.5 sm:grid-cols-2 lg:grid-cols-3"
      : "grid grid-cols-1 gap-1.5 sm:grid-cols-2";

  const renderDot = (item: BackendPickerItem) => {
    if (!item.state) return null;
    const offline = item.state === "offline";
    const degraded = item.state === "degraded";
    return (
      <span
        aria-hidden="true"
        title={offline ? t("离线") : degraded ? t("波动") : t("在线")}
        className={`h-1.5 w-1.5 shrink-0 rounded-full ${
          offline
            ? "bg-[var(--muted)]"
            : degraded
              ? "bg-[var(--warn)]"
              : "bg-[var(--ok)]"
        }`}
      />
    );
  };

  const renderOptionCard = (item: BackendPickerItem) => {
    const checked = selectedSet.has(item.id);
    const blocked = Boolean(item.disabled);
    const offline = item.state === "offline";
    const degraded = item.state === "degraded";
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
        className={`flex min-w-0 items-center justify-between gap-2 rounded-lg border px-3 py-2 text-left text-xs transition-colors ${
          blocked
            ? "cursor-not-allowed border-transparent bg-[var(--surface-2)]/50 text-[var(--muted)] opacity-55"
            : checked
              ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
              : highlightUnselected
                ? "border-[var(--brand-line)] bg-[var(--surface)] text-[var(--ink)] hover:border-[var(--brand)] hover:bg-[var(--brand-soft)]/45"
                : "border-[var(--line)] bg-[var(--surface-2)]/40 text-[var(--ink-2)] hover:border-[var(--line-strong)] hover:bg-[var(--surface)] hover:text-[var(--ink)]"
        }`}
      >
        <div className="flex min-w-0 flex-1 items-center gap-2">
          {renderDot(item)}
          <div className="min-w-0 flex-1">
            <div className="flex items-center gap-1.5">
              <span
                className={`truncate ${
                  checked ? "font-semibold" : "font-medium"
                }`}
              >
                {item.name}
              </span>
              {!offline && item.pinned && (
                <Pin
                  aria-label={t("空间默认后端")}
                  className="h-3 w-3 shrink-0 opacity-65"
                />
              )}
            </div>
            {showSecondaryId && item.id !== item.name && (
              <div className="truncate font-mono text-[11px] opacity-65">
                {item.id}
              </div>
            )}
          </div>
        </div>

        <div className="flex shrink-0 items-center gap-1.5">
          {offline ? (
            <span className="text-[11px] font-medium text-[var(--muted)]">
              {t("离线")}
            </span>
          ) : degraded ? (
            <span className="text-[11px] font-medium text-[var(--warn)]">
              {t("波动")}
            </span>
          ) : null}
          {item.hidden && (
            <span className="text-[11px] text-[var(--muted)]">{t("隐藏")}</span>
          )}
          {item.badge && (
            <Badge tone={item.badgeTone || "warn"}>{item.badge}</Badge>
          )}
          {checked && (
            <Check
              aria-hidden="true"
              className="h-3.5 w-3.5 shrink-0 text-[var(--brand)]"
            />
          )}
        </div>
      </button>
    );
  };

  if (!scalable) {
    return (
      <div className="space-y-2">
        {leadingSlot && (
          <div className="flex flex-wrap items-center gap-2">{leadingSlot}</div>
        )}
        <div className={isCompactChips && !showSecondaryId ? "flex flex-wrap gap-1.5" : gridClass}>
          {items.map((item) =>
            isCompactChips && !showSecondaryId ? (
              <button
                key={item.id}
                type="button"
                disabled={Boolean(item.disabled)}
                data-backend-id={item.id}
                {...(itemRole === "checkbox"
                  ? { role: "checkbox" as const, "aria-checked": selectedSet.has(item.id) }
                  : { "aria-pressed": selectedSet.has(item.id) })}
                onClick={() => !item.disabled && onToggle(item.id)}
                title={
                  item.title ||
                  (item.name !== item.id ? `${item.name} (${item.id})` : item.name)
                }
                className={`inline-flex max-w-full items-center gap-2 rounded-lg border px-3 py-1.5 text-xs transition-colors ${
                  item.disabled
                    ? "cursor-not-allowed border-transparent bg-[var(--surface-2)]/50 text-[var(--muted)] opacity-55"
                    : selectedSet.has(item.id)
                      ? "border-[var(--brand)] bg-[var(--brand-soft)] font-semibold text-[var(--brand-ink)]"
                      : highlightUnselected
                        ? "border-[var(--brand-line)] bg-[var(--surface)] font-medium text-[var(--ink)] hover:border-[var(--brand)] hover:bg-[var(--brand-soft)]/45"
                        : "border-[var(--line)] bg-[var(--surface-2)]/45 font-medium text-[var(--ink-2)] hover:border-[var(--line-strong)] hover:bg-[var(--surface)] hover:text-[var(--ink)]"
                }`}
              >
                {renderDot(item)}
                <span className="truncate">{item.name}</span>
                {item.state !== "offline" && item.pinned && (
                  <Pin
                    aria-label={t("空间默认后端")}
                    className="h-3 w-3 shrink-0 opacity-65"
                  />
                )}
                {item.state === "offline" && (
                  <span className="text-[11px] font-normal text-[var(--muted)]">
                    {t("离线")}
                  </span>
                )}
                {item.state === "degraded" && (
                  <span className="text-[11px] font-normal text-[var(--warn)]">
                    {t("波动")}
                  </span>
                )}
                {item.hidden && (
                  <span className="text-[11px] font-normal text-[var(--muted)]">
                    {t("隐藏")}
                  </span>
                )}
                {item.badge && (
                  <Badge tone={item.badgeTone || "warn"}>{item.badge}</Badge>
                )}
                {selectedSet.has(item.id) && (
                  <Check
                    aria-hidden="true"
                    className="h-3.5 w-3.5 shrink-0 text-[var(--brand)]"
                  />
                )}
              </button>
            ) : (
              renderOptionCard(item)
            )
          )}
        </div>
      </div>
    );
  }

  const visibleSummaryIds = selectedIds.slice(0, maxSummaryChips);
  const hiddenSummaryCount = Math.max(0, selectedIds.length - visibleSummaryIds.length);

  return (
    <div className="rounded-lg border border-[var(--line)] bg-[var(--surface-2)]/25">
      {/* Search, filter & batch toolbar */}
      <div className="flex flex-col gap-2.5 border-b border-[var(--line)] p-3">
        {leadingSlot && (
          <div className="flex flex-wrap items-center gap-2">{leadingSlot}</div>
        )}

        <div className="flex flex-col gap-2 sm:flex-row sm:items-center">
          <SearchInput
            size="sm"
            value={query}
            onChange={(next) => {
              setQuery(next);
              setPage(0);
            }}
            placeholder={
              searchPlaceholder || t("搜索节点名称或 ID（支持空格多关键词）…")
            }
            containerClassName="min-w-0 flex-1"
          />

          <div className="flex flex-wrap items-center gap-1.5 text-xs">
            <button
              type="button"
              onClick={() => {
                setFilter("all");
                setPage(0);
              }}
              className={`rounded-lg border px-2.5 py-1 font-medium tabular-nums transition-colors ${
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
                className={`rounded-lg border px-2.5 py-1 font-medium tabular-nums transition-colors ${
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
                className={`rounded-lg border px-2.5 py-1 font-medium tabular-nums transition-colors ${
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
          <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-[var(--muted)]">
            <span className="tabular-nums">
              {query.trim() || effectiveFilter !== "all"
                ? t(
                    "匹配 {0} / 共 {1} 个 · 已选 {2} 个",
                    filtered.length,
                    items.length,
                    selectedIds.length
                  )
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
          <div className="flex flex-wrap items-center gap-1.5 border-t border-[var(--line)] pt-2">
            <span className="text-xs font-medium text-[var(--muted)]">
              {t("已选")}：
            </span>
            {visibleSummaryIds.map((id) => {
              const item = itemsById.get(id);
              const label = item?.name || id;
              return (
                <span
                  key={id}
                  className="inline-flex max-w-[168px] items-center gap-1 rounded-md bg-[var(--brand-soft)] px-2 py-0.5 text-xs font-medium text-[var(--brand-ink)]"
                >
                  <span className="truncate">{label}</span>
                  <button
                    type="button"
                    aria-label={t("移除 {0}", label)}
                    onClick={() => onToggle(id)}
                    className="shrink-0 rounded p-0.5 hover:bg-black/5 dark:hover:bg-white/10"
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
                className="rounded-md bg-[var(--surface-2)] px-2 py-0.5 text-xs font-medium tabular-nums text-[var(--ink-2)] hover:text-[var(--brand-ink)]"
              >
                +{hiddenSummaryCount}
              </button>
            )}
            {onChangeSelected && selectedIds.length > 1 && (
              <button
                type="button"
                onClick={() => onChangeSelected([])}
                className="ml-auto text-xs font-medium text-[var(--muted)] hover:text-[var(--bad)]"
              >
                {t("清空")}
              </button>
            )}
          </div>
        )}
      </div>

      {/* Bounded Scrollable Option Grid */}
      <div className={`${maxHeightClass} overflow-y-auto p-3`}>
        {paged.items.length === 0 ? (
          <div className="py-6 text-center text-xs text-[var(--muted)]">
            {emptyText || t("没有匹配的测速后端")}
          </div>
        ) : (
          <div className={gridClass}>{paged.items.map(renderOptionCard)}</div>
        )}
      </div>

      {/* Pagination Footer (when filtered results exceed pageSize) */}
      {paged.totalPages > 1 && (
        <div className="flex flex-wrap items-center justify-between gap-2 border-t border-[var(--line)] bg-[var(--surface-2)]/35 px-3 py-2 text-xs tabular-nums">
          <span className="text-[var(--muted)]">
            {t(
              "显示 {0}–{1} / 共 {2} 个",
              paged.start + 1,
              paged.end,
              filtered.length
            )}
          </span>
          <div className="flex items-center gap-1.5">
            <button
              type="button"
              disabled={paged.page === 0}
              onClick={() => setPage(paged.page - 1)}
              className="btn-secondary inline-flex items-center gap-0.5 rounded-lg px-2 py-1 text-xs font-medium"
            >
              <ChevronLeft className="h-3.5 w-3.5" />
              {t("上一页")}
            </button>
            <span className="min-w-[44px] text-center font-medium text-[var(--ink-2)]">
              {paged.page + 1} / {paged.totalPages}
            </span>
            <button
              type="button"
              disabled={paged.page + 1 >= paged.totalPages}
              onClick={() => setPage(paged.page + 1)}
              className="btn-secondary inline-flex items-center gap-0.5 rounded-lg px-2 py-1 text-xs font-medium"
            >
              {t("下一页")}
              <ChevronRight className="h-3.5 w-3.5" />
            </button>
          </div>
        </div>
      )}
    </div>
  );
}
