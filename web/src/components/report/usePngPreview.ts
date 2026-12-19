import { useEffect, useRef, useState } from "react";
import {
  parsePngPaginationHeaders,
  shouldClampPageToFirst,
} from "@/lib/pngReport";

export interface UsePngPreviewOptions {
  pngUrl: string;
  enabled: boolean;
  page: number;
  pageSize: number;
  viewMode?: "matrix" | "topology";
  fallbackTotalPages: number;
  retryTick: number;
  onAccessLost?: () => void;
  onClampPage?: (nextPage: number) => void;
}

export interface UsePngPreviewResult {
  previewSrc: string;
  loading: boolean;
  error: boolean;
  totalPages: number;
  resolvedPageSize: number;
  hasServerMeta: boolean;
  blob: Blob | null;
}

/**
 * usePngPreview fetches a report PNG via a single `fetch()` call, reads
 * `X-Report-Total-Pages` / `X-Report-Page` / `X-Report-Page-Size` headers,
 * manages the blob object URL lifecycle cleanly (revoking on change/unmount),
 * aborts stale in-flight requests, and handles HTTP 400 out-of-range clamping.
 */
export function usePngPreview({
  pngUrl,
  enabled,
  page,
  pageSize,
  viewMode = "matrix",
  fallbackTotalPages,
  retryTick,
  onAccessLost,
  onClampPage,
}: UsePngPreviewOptions): UsePngPreviewResult {
  const [previewSrc, setPreviewSrc] = useState("");
  const [loadedUrl, setLoadedUrl] = useState("");
  const [blob, setBlob] = useState<Blob | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState(false);
  const [serverTotalPages, setServerTotalPages] = useState<number | null>(null);
  const [resolvedPageSize, setResolvedPageSize] = useState<number>(pageSize);

  const objectUrlRef = useRef<string>("");
  const onAccessLostRef = useRef(onAccessLost);
  onAccessLostRef.current = onAccessLost;
  const onClampPageRef = useRef(onClampPage);
  onClampPageRef.current = onClampPage;

  // Revoke any retained object URL on unmount
  useEffect(() => {
    return () => {
      if (objectUrlRef.current) {
        URL.revokeObjectURL(objectUrlRef.current);
        objectUrlRef.current = "";
      }
    };
  }, []);

  // Reset cached server page count when pagination mode or view mode changes
  useEffect(() => {
    setServerTotalPages(null);
    setResolvedPageSize(pageSize);
  }, [pageSize, viewMode]);

  // Reset server metadata when URL becomes unavailable
  useEffect(() => {
    if (!pngUrl) {
      setServerTotalPages(null);
      setResolvedPageSize(pageSize);
      setBlob(null);
      setLoadedUrl("");
      if (objectUrlRef.current) {
        URL.revokeObjectURL(objectUrlRef.current);
        objectUrlRef.current = "";
      }
      setPreviewSrc("");
      setLoading(false);
      setError(false);
    }
  }, [pngUrl, pageSize]);

  useEffect(() => {
    if (!enabled || !pngUrl) return;

    const controller = new AbortController();
    let cancelled = false;

    setLoading(true);
    setError(false);

    (async () => {
      try {
        const resp = await fetch(pngUrl, {
          credentials: "same-origin",
          cache: "no-store",
          signal: controller.signal,
        });
        if (cancelled) return;

        if (!resp.ok) {
          if ([401, 403, 404, 410].includes(resp.status)) {
            if (objectUrlRef.current) URL.revokeObjectURL(objectUrlRef.current);
            objectUrlRef.current = "";
            setLoadedUrl("");
            setPreviewSrc("");
            setBlob(null);
            onAccessLostRef.current?.();
          }
          const errText = await resp.text().catch(() => "");
          if (cancelled) return;
          if (shouldClampPageToFirst(resp.status, page, errText)) {
            setServerTotalPages(null);
            onClampPageRef.current?.(1);
            return;
          }
          setError(true);
          setLoading(false);
          return;
        }

        const meta = parsePngPaginationHeaders(resp.headers, {
          totalPages: fallbackTotalPages,
          page,
          pageSize,
        });
        const nextBlob = await resp.blob();
        if (cancelled) return;

        const nextUrl = URL.createObjectURL(nextBlob);
        if (objectUrlRef.current) {
          URL.revokeObjectURL(objectUrlRef.current);
        }
        objectUrlRef.current = nextUrl;

        setPreviewSrc(nextUrl);
        setLoadedUrl(pngUrl);
        setBlob(nextBlob);
        setServerTotalPages(meta.hasServerMeta ? meta.totalPages : null);
        setResolvedPageSize(meta.pageSize);
        setError(false);
        setLoading(false);

        if (meta.hasServerMeta && page > meta.totalPages) {
          onClampPageRef.current?.(meta.totalPages);
        }
      } catch (err) {
        if (cancelled) return;
        if (err instanceof DOMException && err.name === "AbortError") return;
        setError(true);
        setLoading(false);
      }
    })();

    return () => {
      cancelled = true;
      controller.abort();
    };
  }, [enabled, pngUrl, page, pageSize, fallbackTotalPages, retryTick]);

  const effectiveTotalPages =
    serverTotalPages !== null
      ? Math.max(1, serverTotalPages)
      : Math.max(1, fallbackTotalPages);

  return {
    previewSrc,
    loading: loading || (enabled && !error && loadedUrl !== pngUrl),
    error,
    totalPages: effectiveTotalPages,
    resolvedPageSize,
    hasServerMeta: serverTotalPages !== null,
    blob: loadedUrl === pngUrl ? blob : null,
  };
}
