import React, { useEffect, useState } from "react";
import { createPortal } from "react-dom";
import {
  Copy,
  Download,
  Loader2,
  Maximize2,
  Minimize2,
  X,
} from "lucide-react";
import { t } from "@/i18n";

export function PngLightbox({
  open,
  src,
  alt,
  title,
  downloadName,
  onClose,
  onCopy,
  copying = false,
}: {
  open: boolean;
  src: string;
  alt: string;
  title?: string;
  downloadName?: string;
  onClose: () => void;
  onCopy?: () => void;
  copying?: boolean;
}) {
  const [actualSize, setActualSize] = useState(false);

  useEffect(() => {
    if (!open) return;
    setActualSize(false);
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented) return;
      if (e.key === "Escape") {
        e.preventDefault();
        onClose();
      }
    };
    const prevOverflow = document.body.style.overflow;
    window.addEventListener("keydown", onKey);
    document.body.style.overflow = "hidden";
    return () => {
      window.removeEventListener("keydown", onKey);
      document.body.style.overflow = prevOverflow;
    };
  }, [open, onClose]);

  if (!open || !src || typeof document === "undefined") return null;

  return createPortal(
    <div
      role="dialog"
      aria-modal="true"
      aria-label={title || alt}
      className="fixed inset-0 z-[90] flex flex-col bg-slate-950/90 backdrop-blur-sm"
      onClick={onClose}
    >
      {/* Floating top control bar */}
      <div
        className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-white/10 bg-slate-950/75 px-3 py-2.5 text-white backdrop-blur-md sm:px-5"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="min-w-0 flex-1 truncate text-xs font-semibold text-white/90 sm:text-sm">
          {title || alt}
        </div>
        <div className="flex flex-wrap items-center gap-1.5 sm:gap-2">
          <div className="inline-flex rounded-full border border-white/15 bg-white/10 p-0.5 text-[11px]">
            <button
              type="button"
              onClick={() => setActualSize(false)}
              className={`inline-flex items-center gap-1 rounded-full px-2.5 py-1 font-medium transition-colors ${
                !actualSize
                  ? "bg-white text-slate-950"
                  : "text-white/80 hover:text-white"
              }`}
            >
              <Minimize2 className="h-3 w-3" />
              {t("适应屏幕")}
            </button>
            <button
              type="button"
              onClick={() => setActualSize(true)}
              className={`inline-flex items-center gap-1 rounded-full px-2.5 py-1 font-medium transition-colors ${
                actualSize
                  ? "bg-white text-slate-950"
                  : "text-white/80 hover:text-white"
              }`}
            >
              <Maximize2 className="h-3 w-3" />
              {t("1:1 原图")}
            </button>
          </div>

          {onCopy && (
            <button
              type="button"
              disabled={copying}
              onClick={onCopy}
              className="inline-flex items-center gap-1.5 rounded-full border border-white/15 bg-white/10 px-3 py-1.5 text-xs font-medium text-white transition-colors hover:bg-white/20 disabled:opacity-50"
            >
              {copying ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <Copy className="h-3.5 w-3.5" />
              )}
              <span className="hidden sm:inline">{t("复制 PNG")}</span>
            </button>
          )}

          {downloadName && (
            <a
              href={src}
              download={downloadName}
              className="inline-flex items-center gap-1.5 rounded-full border border-white/15 bg-white/10 px-3 py-1.5 text-xs font-medium text-white transition-colors hover:bg-white/20"
            >
              <Download className="h-3.5 w-3.5" />
              <span className="hidden sm:inline">{t("下载 PNG")}</span>
            </a>
          )}

          <button
            type="button"
            aria-label={t("关闭窗口")}
            onClick={onClose}
            className="inline-flex items-center justify-center rounded-full border border-white/15 bg-white/10 p-1.5 text-white transition-colors hover:bg-white/25"
          >
            <X className="h-4 w-4" />
          </button>
        </div>
      </div>

      {/* Scrollable or fit-to-screen viewport */}
      <div
        className={`flex-1 overflow-auto p-3 sm:p-6 ${
          actualSize ? "text-center" : "flex items-center justify-center"
        }`}
      >
        <img
          src={src}
          alt={alt}
          onClick={(e) => {
            e.stopPropagation();
            setActualSize((v) => !v);
          }}
          title={
            actualSize
              ? t("点击切换回适应屏幕")
              : t("点击切换至 1:1 原图滚动查看")
          }
          className={
            actualSize
              ? "mx-auto inline-block max-w-none cursor-zoom-out rounded-xl shadow-2xl"
              : "max-h-full max-w-full cursor-zoom-in rounded-xl object-contain shadow-2xl"
          }
        />
      </div>
    </div>,
    document.body
  );
}
