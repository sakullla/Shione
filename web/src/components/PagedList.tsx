import { useLayoutEffect, useMemo, useState, type ReactNode } from "react";
import { ChevronLeft, ChevronRight } from "lucide-react";
import { SearchInput } from "@/components/ui";
import { t } from "@/i18n";

type Props<T> = {
  items: readonly T[];
  pageSize: number;
  initialPage?: number;
  revealIndex?: number;
  onPageChange?: (index: number) => void;
  nameOf?: (item: T) => string;
  searchClassName?: string;
  pagerClassName?: string;
  children: (page: readonly T[], offset: number) => ReactNode;
};

export function PagedList<T>({
  items,
  pageSize,
  initialPage = 0,
  revealIndex = -1,
  onPageChange,
  nameOf,
  searchClassName = "",
  pagerClassName = "",
  children,
}: Props<T>) {
  const [page, setPageIndex] = useState(initialPage);
  function setPage(index: number) {
    setPageIndex(index);
    onPageChange?.(index);
  }
  const [search, setSearch] = useState("");
  const searchable = Boolean(nameOf && items.length > pageSize);
  const matches = useMemo(() => {
    const query = search.trim().toLowerCase();
    return searchable && nameOf && query
      ? items.filter((item) => nameOf(item).toLowerCase().includes(query))
      : items;
  }, [items, nameOf, search, searchable]);
  const pages = Math.ceil(matches.length / pageSize);
  const revealPage = revealIndex >= 0 ? Math.floor(revealIndex / pageSize) : null;
  const current = Math.min(revealPage ?? page, Math.max(0, pages - 1));
  useLayoutEffect(() => {
    if (revealPage !== null) setPageIndex(revealPage);
  }, [revealPage]);
  const offset = current * pageSize;

  return (
    <>
      {searchable && (
        <div className={`col-span-full ${searchClassName || "px-4 py-3"}`}>
          <SearchInput
            size="sm"
            containerClassName="w-full max-w-xs"
            aria-label={t("按名称搜索")}
            placeholder={t("按名称搜索")}
            value={search}
            onChange={(next) => {
              setSearch(next);
              setPage(0);
            }}
          />
        </div>
      )}
      {children(
        pages > 1 ? matches.slice(offset, offset + pageSize) : matches,
        offset
      )}
      {searchable && !matches.length && (
        <div className="col-span-full px-4 py-5 text-center text-xs text-[var(--muted)] tabular-nums">
          0 / {items.length}
        </div>
      )}
      {pages > 1 && (
        <div
          className={`col-span-full flex flex-wrap items-center justify-between gap-2.5 border-t border-[var(--line)] bg-[var(--surface-2)]/30 px-4 py-2.5 text-xs tabular-nums ${pagerClassName}`}
        >
          <span className="text-[var(--muted)]">
            {t("共 {0} 项 · 第 {1} / {2} 页", matches.length, current + 1, pages)}
          </span>
          <div className="flex items-center gap-1.5">
            <button
              type="button"
              className="btn-secondary inline-flex items-center gap-1 rounded-lg px-2.5 py-1.5 text-xs font-medium"
              disabled={!current}
              onClick={() => setPage(current - 1)}
            >
              <ChevronLeft className="h-3.5 w-3.5" />
              {t("上一页")}
            </button>
            <span
              aria-live="polite"
              className="min-w-[48px] text-center font-medium text-[var(--ink-2)]"
            >
              {current + 1} / {pages}
            </span>
            <button
              type="button"
              className="btn-secondary inline-flex items-center gap-1 rounded-lg px-2.5 py-1.5 text-xs font-medium"
              disabled={current + 1 === pages}
              onClick={() => setPage(current + 1)}
            >
              {t("下一页")}
              <ChevronRight className="h-3.5 w-3.5" />
            </button>
          </div>
        </div>
      )}
    </>
  );
}
