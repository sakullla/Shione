export type BackendPickerFilter = "all" | "online" | "selected";

export interface BackendPickerItem {
  id: string;
  name: string;
  state?: string;
  /** Whether the backend counts as online/available for the "online" filter. */
  online?: boolean;
  hidden?: boolean;
  disabled?: boolean;
  pinned?: boolean;
  badge?: string;
  badgeTone?: "warn" | "neutral" | "info" | "brand";
  /** Extra searchable keywords such as address, kind, or region. */
  searchText?: string;
  title?: string;
}

export function isItemOnline(item: Pick<BackendPickerItem, "online" | "state">): boolean {
  if (typeof item.online === "boolean") return item.online;
  return Boolean(item.state && item.state !== "offline");
}

export function filterBackendPickerItems<T extends BackendPickerItem>(
  items: readonly T[],
  selectedSet: ReadonlySet<string>,
  query: string,
  filter: BackendPickerFilter
): T[] {
  const terms = query
    .trim()
    .toLowerCase()
    .split(/\s+/)
    .filter(Boolean);

  if (terms.length === 0 && filter === "all") {
    return items.slice();
  }

  const out: T[] = [];
  for (const item of items) {
    if (filter === "online" && !isItemOnline(item)) continue;
    if (filter === "selected" && !selectedSet.has(item.id)) continue;
    if (terms.length > 0) {
      const hay = `${item.name} ${item.id} ${item.searchText || ""} ${item.badge || ""}`.toLowerCase();
      let matched = true;
      for (const term of terms) {
        if (!hay.includes(term)) {
          matched = false;
          break;
        }
      }
      if (!matched) continue;
    }
    out.push(item);
  }
  return out;
}

export interface PageSlice<T> {
  page: number;
  totalPages: number;
  start: number;
  end: number;
  items: T[];
}

export function paginatePickerItems<T>(
  items: readonly T[],
  requestedPage: number,
  pageSize: number
): PageSlice<T> {
  const size = Math.max(1, Math.floor(pageSize));
  const totalPages = Math.max(1, Math.ceil(items.length / size));
  const page = Math.max(0, Math.min(Math.floor(requestedPage) || 0, totalPages - 1));
  const start = page * size;
  const end = Math.min(items.length, start + size);
  return {
    page,
    totalPages,
    start,
    end,
    items: items.slice(start, end),
  };
}

export function selectVisibleItems(
  currentSelected: readonly string[],
  visibleItems: readonly BackendPickerItem[]
): string[] {
  const next = [...currentSelected];
  const seen = new Set(next);
  for (const item of visibleItems) {
    if (item.disabled || seen.has(item.id)) continue;
    seen.add(item.id);
    next.push(item.id);
  }
  return next;
}

export function deselectVisibleItems(
  currentSelected: readonly string[],
  visibleItems: readonly BackendPickerItem[]
): string[] {
  if (currentSelected.length === 0 || visibleItems.length === 0) {
    return [...currentSelected];
  }
  const drop = new Set(visibleItems.map((item) => item.id));
  return currentSelected.filter((id) => !drop.has(id));
}
