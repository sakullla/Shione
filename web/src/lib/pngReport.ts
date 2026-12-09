// Pure helpers for PNG report URL construction and server pagination header
// synchronization shared by TaskDetailPage and InviteReportView.
// Zero app imports so `node --test src/lib/*.test.ts` executes directly.

export type PngViewMode = "matrix" | "topology";

export interface PngReportUrlOptions {
  theme: string;
  scale: number;
  lang: string;
  maskIP: boolean;
  hideColumns: readonly string[];
  page: number;
  pageSize: number;
  viewMode?: PngViewMode;
  sortBy?: string;
  title?: string;
  brand?: string;
  footer?: string;
}

export interface HeadersLike {
  get(name: string): string | null;
}

export interface PngPaginationMeta {
  totalPages: number;
  page: number;
  pageSize: number;
  hasServerMeta: boolean;
}

/**
 * computeFallbackTotalPages calculates the client-side fallback page count
 * before server pagination headers arrive or if a server omits them.
 */
export function computeFallbackTotalPages(
  nodeCount: number,
  pageSize: number,
  viewMode: PngViewMode = "matrix"
): number {
  if (viewMode === "topology") return 1;
  if (!Number.isFinite(pageSize) || pageSize <= 0) return 1;
  if (!Number.isFinite(nodeCount) || nodeCount <= pageSize) return 1;
  return Math.max(1, Math.ceil(nodeCount / Math.floor(pageSize)));
}

/**
 * buildPngReportUrl constructs the PNG report endpoint URL with explicit
 * `page_size` and `page` query parameters (including `page_size=0` so the
 * backend overrides any stored user/instance page_size preference and runs
 * AutoPageLayout).
 */
export function buildPngReportUrl(
  basePath: string,
  opts: PngReportUrlOptions
): string {
  if (!basePath) return "";
  const viewMode: PngViewMode =
    opts.viewMode === "topology" ? "topology" : "matrix";
  const normalizedPageSize =
    viewMode === "topology"
      ? 0
      : Number.isFinite(opts.pageSize) && opts.pageSize > 0
        ? Math.floor(opts.pageSize)
        : 0;
  const normalizedPage =
    viewMode === "topology"
      ? 1
      : Number.isFinite(opts.page) && opts.page >= 1
        ? Math.floor(opts.page)
        : 1;

  const params = new URLSearchParams();
  params.set("theme", opts.theme);
  params.set("scale", String(opts.scale));
  params.set("lang", opts.lang);
  params.set("mask_ip", String(opts.maskIP));
  params.set("hide_columns", opts.hideColumns.join(","));
  params.set("page_size", String(normalizedPageSize));
  params.set("page", String(normalizedPage));
  if (viewMode === "topology") {
    params.set("view", "topology");
  }
  if (opts.sortBy) params.set("sort_by", opts.sortBy);
  if (opts.title) params.set("title", opts.title);
  if (opts.brand) params.set("brand", opts.brand);
  if (opts.footer) params.set("footer", opts.footer);
  return `${basePath}?${params.toString()}`;
}

function parseNonNegativeInt(raw: string | null | undefined): number | null {
  if (!raw) return null;
  const trimmed = raw.trim();
  if (!/^\d+$/.test(trimmed)) return null;
  const n = Number.parseInt(trimmed, 10);
  return Number.isFinite(n) && n >= 0 ? n : null;
}

/**
 * parsePngPaginationHeaders reads `X-Report-Total-Pages`, `X-Report-Page`, and
 * `X-Report-Page-Size` from a report PNG HTTP response, falling back cleanly
 * when headers are absent or malformed.
 */
export function parsePngPaginationHeaders(
  headers: HeadersLike | null | undefined,
  fallback: {
    totalPages: number;
    page: number;
    pageSize: number;
  }
): PngPaginationMeta {
  const fbTotal = Math.max(1, Math.floor(fallback.totalPages || 1));
  const fbPage = Math.max(1, Math.min(fbTotal, Math.floor(fallback.page || 1)));
  const fbSize = Math.max(0, Math.floor(fallback.pageSize || 0));

  if (!headers) {
    return {
      totalPages: fbTotal,
      page: fbPage,
      pageSize: fbSize,
      hasServerMeta: false,
    };
  }

  const rawTotal = parseNonNegativeInt(headers.get("X-Report-Total-Pages"));
  const rawPage = parseNonNegativeInt(headers.get("X-Report-Page"));
  const rawSize = parseNonNegativeInt(headers.get("X-Report-Page-Size"));

  const hasServerMeta = rawTotal !== null && rawTotal >= 1;
  const totalPages = hasServerMeta ? rawTotal : fbTotal;
  const page =
    rawPage !== null && rawPage >= 1
      ? Math.min(totalPages, rawPage)
      : Math.min(totalPages, fbPage);
  const pageSize = rawSize !== null ? rawSize : fbSize;

  return {
    totalPages,
    page,
    pageSize,
    hasServerMeta,
  };
}

/**
 * shouldClampPageToFirst reports whether a failed PNG fetch for page > 1
 * likely indicates an out-of-range page error (e.g. HTTP 400 after theme/scale
 * or page_size reduced total pages) and should automatically clamp back to page 1.
 */
export function shouldClampPageToFirst(
  status: number,
  requestedPage: number,
  bodyText = ""
): boolean {
  if (requestedPage <= 1) return false;
  if (status !== 400) return false;
  if (!bodyText.trim()) return true;
  return /page out of range|invalid_request|页码超出范围/i.test(bodyText);
}
