import { useMemo, useState, type ReactNode } from "react";
import { t } from "@/i18n";

type Props<T> = {
  items: readonly T[];
  pageSize: number;
  nameOf?: (item: T) => string;
  children: (page: readonly T[], offset: number) => ReactNode;
};

export function PagedList<T>({ items, pageSize, nameOf, children }: Props<T>) {
  const [page, setPage] = useState(0);
  const [search, setSearch] = useState("");
  const searchable = Boolean(nameOf && items.length > pageSize);
  const matches = useMemo(() => {
    const query = search.trim().toLowerCase();
    return searchable && nameOf && query
      ? items.filter((item) => nameOf(item).toLowerCase().includes(query))
      : items;
  }, [items, nameOf, search, searchable]);
  const pages = Math.ceil(matches.length / pageSize);
  const current = Math.min(page, Math.max(0, pages - 1));
  const offset = current * pageSize;
  return (
    <>
      {searchable && (
        <input
          className="field-input w-full max-w-xs text-sm"
          type="search"
          aria-label={t("按名称搜索")}
          placeholder={t("按名称搜索")}
          value={search}
          onChange={(event) => { setSearch(event.target.value); setPage(0); }}
        />
      )}
      {children(pages > 1 ? matches.slice(offset, offset + pageSize) : matches, offset)}
      {searchable && !matches.length && <span className="text-sm text-[var(--muted)]">0 / {items.length}</span>}
      {pages > 1 && (
        <div className="flex items-center gap-2 p-2 text-xs tabular-nums">
          <button type="button" className="btn-secondary" disabled={!current}
            onClick={() => setPage(current - 1)}>{t("上一页")}</button>
          <span aria-live="polite">{current + 1} / {pages}</span>
          <button type="button" className="btn-secondary" disabled={current + 1 === pages}
            onClick={() => setPage(current + 1)}>{t("下一页")}</button>
        </div>
      )}
    </>
  );
}
