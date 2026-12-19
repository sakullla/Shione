import React, {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
} from "react";
import { createPortal } from "react-dom";
import {
  AlertCircle,
  ExternalLink,
  Globe2,
  RefreshCw,
  X,
} from "lucide-react";
import { api } from "@/lib/api";
import { t } from "@/i18n";
import { Badge } from "@/components/ui";
import type { BGPSummary } from "@/types/api";

// Session-scoped cache keyed by `${group}:${asn}` to avoid duplicate lookups
// and stay well within the server's per-user BGP rate limit.
const bgpCache = new Map<string, BGPSummary>();

// Ensure only one ASN popover/sheet stays open at a time.
let closeActivePopover: (() => void) | null = null;

interface PopoverCoords {
  top: number;
  left: number;
  width: number;
  maxHeight: number;
  placement: "bottom" | "top";
}

function isNarrowViewport(): boolean {
  return typeof window !== "undefined" && window.innerWidth < 640;
}

function computePopoverCoords(anchor: DOMRect): PopoverCoords {
  const margin = 12;
  const gap = 8;
  const width = Math.min(340, Math.max(260, window.innerWidth - margin * 2));
  const estimatedHeight = 296;
  const maxViewportHeight = Math.max(120, window.innerHeight - margin * 2);
  const spaceBelow = window.innerHeight - anchor.bottom - margin;
  const spaceAbove = anchor.top - margin;

  const rawLeft = anchor.left;
  const left = Math.max(
    margin,
    Math.min(rawLeft, window.innerWidth - width - margin)
  );

  if (spaceBelow >= estimatedHeight) {
    const top = Math.max(margin, anchor.bottom + gap);
    const maxHeight = Math.min(
      maxViewportHeight,
      Math.max(120, window.innerHeight - top - margin)
    );
    return { top, left, width, maxHeight, placement: "bottom" };
  }

  if (spaceAbove >= estimatedHeight) {
    const top = Math.min(window.innerHeight - margin, anchor.top - gap);
    const maxHeight = Math.min(maxViewportHeight, Math.max(120, top - margin));
    return { top, left, width, maxHeight, placement: "top" };
  }

  // Short viewport or mid-viewport anchor where neither side fits the full card:
  // keep the popover strictly inside [margin, innerHeight - margin] with internal scrolling.
  if (spaceBelow >= spaceAbove && spaceBelow >= 180) {
    const top = Math.max(margin, anchor.bottom + gap);
    const maxHeight = Math.min(
      maxViewportHeight,
      Math.max(120, window.innerHeight - top - margin)
    );
    return { top, left, width, maxHeight, placement: "bottom" };
  }

  if (spaceAbove >= 180) {
    const top = Math.min(window.innerHeight - margin, anchor.top - gap);
    const maxHeight = Math.min(maxViewportHeight, Math.max(120, top - margin));
    return { top, left, width, maxHeight, placement: "top" };
  }

  return {
    top: margin,
    left,
    width,
    maxHeight: maxViewportHeight,
    placement: "bottom",
  };
}

export interface ReportASNProps {
  asn: number;
  /** Only authenticated, authorized task views supply a group scope ("" for personal). Undefined renders a static label with zero network requests. */
  group?: string;
  className?: string;
}

export function ReportASN({ asn, group, className = "" }: ReportASNProps) {
  const [open, setOpen] = useState(false);
  const [narrow, setNarrow] = useState(false);
  const [coords, setCoords] = useState<PopoverCoords | null>(null);
  const [result, setResult] = useState<BGPSummary | undefined>(() =>
    group !== undefined ? bgpCache.get(`${group}:${asn}`) : undefined
  );
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [retryTick, setRetryTick] = useState(0);

  const triggerRef = useRef<HTMLButtonElement | null>(null);
  const panelRef = useRef<HTMLDivElement | null>(null);

  const close = useCallback(() => {
    setOpen(false);
    if (closeActivePopover === closeRef.current) {
      closeActivePopover = null;
    }
  }, []);

  const closeRef = useRef(close);
  closeRef.current = close;

  // Reset local state if asn/group changes
  useEffect(() => {
    setOpen(false);
    setError("");
    setLoading(false);
    setResult(group !== undefined ? bgpCache.get(`${group}:${asn}`) : undefined);
  }, [asn, group]);

  // Clean up singleton reference on unmount
  useEffect(() => {
    return () => {
      if (closeActivePopover === closeRef.current) {
        closeActivePopover = null;
      }
    };
  }, []);

  // Fetch BGP summary when open (using session cache unless retrying)
  useEffect(() => {
    if (!open || group === undefined) return;
    const cacheKey = `${group}:${asn}`;
    const cached = retryTick === 0 ? bgpCache.get(cacheKey) : undefined;
    if (cached) {
      setResult(cached);
      setError("");
      setLoading(false);
      return;
    }

    const controller = new AbortController();
    setLoading(true);
    setError("");
    const qs = group ? "?group_id=" + encodeURIComponent(group) : "";
    api<BGPSummary>("/v1/bgp/" + asn + qs, { signal: controller.signal })
      .then((data) => {
        if (controller.signal.aborted) return;
        bgpCache.set(cacheKey, data);
        setResult(data);
        setLoading(false);
      })
      .catch((e) => {
        if (controller.signal.aborted) return;
        setLoading(false);
        setError(
          e instanceof Error
            ? e.message
            : t("暂时无法获取 BGP 数据，请稍后重试。")
        );
      });

    return () => controller.abort();
  }, [asn, group, open, retryTick]);

  // Position calculation on open & viewport changes
  const updatePosition = useCallback(() => {
    const mobile = isNarrowViewport();
    setNarrow(mobile);
    if (mobile) {
      setCoords(null);
      return;
    }
    const el = triggerRef.current;
    if (!el) return;
    setCoords(computePopoverCoords(el.getBoundingClientRect()));
  }, []);

  useLayoutEffect(() => {
    if (!open) return;
    updatePosition();
  }, [open, updatePosition]);

  useEffect(() => {
    if (!open) return;
    const handleViewport = () => updatePosition();
    window.addEventListener("resize", handleViewport);
    window.addEventListener("scroll", handleViewport, true);
    return () => {
      window.removeEventListener("resize", handleViewport);
      window.removeEventListener("scroll", handleViewport, true);
    };
  }, [open, updatePosition]);

  // Outside click & Escape dismissal (capture phase so Escape closes popover before parent drawer)
  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        close();
        triggerRef.current?.focus();
      }
    };
    const onPointerDown = (e: MouseEvent | TouchEvent) => {
      const target = e.target as Node | null;
      if (!target) return;
      if (panelRef.current?.contains(target)) return;
      if (triggerRef.current?.contains(target)) return;
      close();
    };
    window.addEventListener("keydown", onKeyDown, true);
    document.addEventListener("mousedown", onPointerDown);
    document.addEventListener("touchstart", onPointerDown);
    return () => {
      window.removeEventListener("keydown", onKeyDown, true);
      document.removeEventListener("mousedown", onPointerDown);
      document.removeEventListener("touchstart", onPointerDown);
    };
  }, [open, close]);

  // Static read-only rendering for shared/unprivileged views — zero click handler, zero requests.
  if (group === undefined) {
    return (
      <span
        className={`inline-flex items-center rounded-md border border-[var(--line)] bg-[var(--surface-2)]/70 px-1.5 py-0.5 font-mono text-[11px] font-medium leading-none text-[var(--ink-2)] tabular-nums ${className}`}
      >
        AS{asn}
      </span>
    );
  }

  const label = t("BGP 路由查询") + " · AS" + asn;

  const handleToggle = (e: React.MouseEvent<HTMLButtonElement>) => {
    e.stopPropagation();
    if (open) {
      close();
      return;
    }
    if (closeActivePopover && closeActivePopover !== closeRef.current) {
      closeActivePopover();
    }
    closeActivePopover = closeRef.current;
    setRetryTick(0);
    setError("");
    setOpen(true);
  };

  const handleRetry = (e: React.MouseEvent<HTMLButtonElement>) => {
    e.stopPropagation();
    setResult(undefined);
    setError("");
    setRetryTick((n) => n + 1);
  };

  const metrics: { label: string; value?: number }[] = [
    { label: t("IPv4 前缀"), value: result?.ipv4_prefixes },
    { label: t("IPv6 前缀"), value: result?.ipv6_prefixes },
    { label: t("观测邻居"), value: result?.neighbours },
  ];

  const cardBody = (
    <div className="space-y-3 font-sans text-xs text-[var(--ink-2)]">
      {/* Header */}
      <div className="flex items-start justify-between gap-2 border-b border-[var(--line)] pb-2.5">
        <div className="flex min-w-0 items-center gap-2">
          <span className="inline-flex h-7 w-7 shrink-0 items-center justify-center rounded-lg border border-[var(--diag-border-strong)] bg-[var(--brand-soft)] text-[var(--brand-ink)]">
            <Globe2 className="h-3.5 w-3.5" />
          </span>
          <div className="min-w-0">
            <div className="flex items-center gap-1.5">
              <span className="font-mono text-xs font-bold text-[var(--ink)] tabular-nums">
                AS{asn}
              </span>
              <span className="text-[11px] text-[var(--muted)]">
                {t("BGP 路由查询")}
              </span>
            </div>
            {result?.holder && (
              <p
                className="mt-0.5 truncate text-[12px] font-semibold text-[var(--ink)]"
                title={result.holder}
              >
                {result.holder}
              </p>
            )}
          </div>
        </div>
        <button
          type="button"
          onClick={(e) => {
            e.stopPropagation();
            close();
          }}
          aria-label={t("关闭")}
          className="btn-ghost inline-flex h-7 w-7 shrink-0 items-center justify-center rounded-lg text-[var(--muted)] hover:text-[var(--ink)]"
        >
          <X className="h-4 w-4" />
        </button>
      </div>

      {/* Loading skeleton */}
      {loading && (
        <div
          role="status"
          aria-busy="true"
          aria-label={t("加载中…")}
          className="space-y-2.5 py-1"
        >
          <div className="flex items-center justify-between gap-2">
            <div className="skeleton-box h-4 w-36 rounded-md" />
            <div className="skeleton-box h-5 w-16 rounded-full" />
          </div>
          <div className="grid grid-cols-3 gap-2">
            <div className="skeleton-box h-12 rounded-xl" />
            <div className="skeleton-box h-12 rounded-xl" />
            <div className="skeleton-box h-12 rounded-xl" />
          </div>
          <div className="skeleton-box h-3 w-44 rounded" />
        </div>
      )}

      {/* Error + In-place Retry */}
      {!loading && error && (
        <div
          role="alert"
          className="space-y-2.5 rounded-xl border border-[var(--bad-line)] bg-[var(--bad-soft)] p-3"
        >
          <div className="flex items-start gap-2 text-[var(--bad)]">
            <AlertCircle className="mt-0.5 h-4 w-4 shrink-0" />
            <p className="min-w-0 break-words leading-relaxed">{error}</p>
          </div>
          <button
            type="button"
            onClick={handleRetry}
            className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-semibold"
          >
            <RefreshCw className="h-3.5 w-3.5" />
            {t("重试")}
          </button>
        </div>
      )}

      {/* Loaded BGP Summary */}
      {!loading && !error && result && (
        <div className="space-y-3" role="status">
          <div className="flex flex-wrap items-center justify-between gap-2">
            {!result.holder && (
              <span className="font-semibold text-[var(--ink)]">AS{asn}</span>
            )}
            {result.announced != null && (
              <Badge tone={result.announced ? "ok" : "warn"} dot>
                {result.announced ? t("已宣告") : t("未观测到路由宣告")}
              </Badge>
            )}
            {result.observed_at && (
              <span className="text-[11px] text-[var(--muted)] tabular-nums">
                {new Date(result.observed_at).toLocaleString()}
              </span>
            )}
          </div>

          <dl className="grid grid-cols-3 gap-2 tabular-nums">
            {metrics.map((m) => (
              <div
                key={m.label}
                className="rounded-xl border border-[var(--line)] bg-[var(--diag-surface-subtle)] px-2.5 py-2"
              >
                <dt className="truncate text-[10.5px] text-[var(--muted)]">
                  {m.label}
                </dt>
                <dd className="mt-0.5 font-mono text-sm font-bold text-[var(--ink)]">
                  {m.value != null ? m.value.toLocaleString() : "—"}
                </dd>
              </div>
            ))}
          </dl>

          {result.partial && (
            <p className="rounded-lg border border-[var(--warn-line)] bg-[var(--warn-soft)] px-2.5 py-1.5 text-[11px] text-[var(--warn)]">
              {t("部分数据暂不可用")}
            </p>
          )}

          <div className="flex flex-wrap items-center justify-between gap-2 pt-0.5">
            <a
              target="_blank"
              rel="noreferrer"
              href={"https://stat.ripe.net/AS" + asn}
              onClick={(e) => e.stopPropagation()}
              className="inline-flex items-center gap-1 font-semibold text-[var(--brand-ink)] hover:underline"
            >
              <span>RIPEstat</span>
              <ExternalLink className="h-3 w-3" />
            </a>
            <button
              type="button"
              onClick={handleRetry}
              className="btn-ghost inline-flex items-center gap-1 rounded-md px-2 py-1 text-[11px] text-[var(--muted)] hover:text-[var(--ink)]"
              title={t("刷新数据")}
            >
              <RefreshCw className="h-3 w-3" />
              {t("刷新")}
            </button>
          </div>
        </div>
      )}

      {/* Attribution Disclaimer (R5) */}
      <p className="border-t border-[var(--line)] pt-2 text-[10.5px] leading-relaxed text-[var(--muted)]">
        {t("逐跳 ASN 归属基于离线库估计，不能直接等同于 BGP AS Path。")}
      </p>
    </div>
  );

  const portalNode =
    open && typeof document !== "undefined"
      ? createPortal(
          narrow ? (
            <div
              className="backdrop-enter fixed inset-0 z-[95] flex items-end bg-slate-950/40 backdrop-blur-[2px]"
              onClick={(e) => {
                e.stopPropagation();
                close();
              }}
            >
              <div
                ref={panelRef}
                role="dialog"
                aria-modal="true"
                aria-label={label}
                onClick={(e) => e.stopPropagation()}
                className="diag-sheet safe-bottom max-h-[85vh] w-full overflow-y-auto rounded-t-2xl px-4 pb-5 pt-3"
              >
                <div
                  aria-hidden="true"
                  className="mx-auto mb-3 h-1 w-10 rounded-full bg-[var(--line-strong)]"
                />
                {cardBody}
              </div>
            </div>
          ) : coords ? (
            <div
              ref={panelRef}
              role="dialog"
              aria-label={label}
              onClick={(e) => e.stopPropagation()}
              style={{
                position: "fixed",
                top: coords.top,
                left: coords.left,
                width: coords.width,
                maxHeight: coords.maxHeight,
                transform:
                  coords.placement === "top" ? "translateY(-100%)" : undefined,
              }}
              className="diag-popover z-[96] overflow-y-auto rounded-2xl p-3.5"
            >
              {cardBody}
            </div>
          ) : null,
          document.body
        )
      : null;

  return (
    <>
      <button
        ref={triggerRef}
        type="button"
        onClick={handleToggle}
        title={label}
        aria-label={label}
        aria-expanded={open}
        aria-haspopup="dialog"
        className={`inline-flex items-center gap-1 rounded-md border px-1.5 py-0.5 font-mono text-[11px] font-semibold leading-none tabular-nums transition-colors ${
          open
            ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
            : "border-[var(--diag-border)] bg-[var(--brand-soft)]/55 text-[var(--brand-ink)] hover:border-[var(--brand)] hover:bg-[var(--brand-soft)]"
        } ${className}`}
      >
        <span>AS{asn}</span>
      </button>
      {portalNode}
    </>
  );
}
