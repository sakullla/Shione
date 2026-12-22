import React, { useEffect, useMemo, useState } from "react";
import {
  AlertTriangle,
  Check,
  ChevronLeft,
  ChevronRight,
  Copy,
  Download,
  QrCode,
  ShieldCheck,
} from "lucide-react";
import { AlertBanner, Badge, Modal } from "@/components/ui";
import { t } from "@/i18n";
import { useToast } from "@/context/ToastContext";
import {
  canEncodeQr,
  encodeQrMatrix,
  encodeQrSvg,
  MAX_QR_BYTES,
  qrMatrixToSvgPath,
} from "@/lib/qrcode";

export interface QrCodeItem {
  label: string;
  value: string;
  protocol?: string;
}

export interface QrCodeModalProps {
  open: boolean;
  onClose: () => void;
  value?: string;
  title?: string;
  subtitle?: string;
  nodeName?: string;
  /** Optional extra control slot (e.g. naming mode toggle) */
  headerSlot?: React.ReactNode;
  /** Optional multi-node list for one-by-one QR scanning */
  items?: QrCodeItem[];
  initialIndex?: number;
}

async function copyText(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    try {
      const ta = document.createElement("textarea");
      ta.value = text;
      ta.style.position = "fixed";
      ta.style.opacity = "0";
      document.body.appendChild(ta);
      ta.select();
      const ok = document.execCommand("copy");
      document.body.removeChild(ta);
      return ok;
    } catch {
      return false;
    }
  }
}

export function QrCodeModal({
  open,
  onClose,
  value = "",
  title,
  subtitle,
  nodeName,
  headerSlot,
  items,
  initialIndex = 0,
}: QrCodeModalProps) {
  const { toast } = useToast();
  const [index, setIndex] = useState(initialIndex);
  const [copied, setCopied] = useState(false);

  const hasList = Boolean(items && items.length > 0);
  const listCount = items?.length ?? 0;

  useEffect(() => {
    if (!open) return;
    const clamped =
      listCount > 0 ? Math.max(0, Math.min(initialIndex, listCount - 1)) : 0;
    setIndex(clamped);
    setCopied(false);
  }, [open, initialIndex, listCount]);

  const activeItem = hasList && items ? items[Math.min(index, items.length - 1)] : null;
  const activeValue = (activeItem ? activeItem.value : value).trim();
  const activeLabel = activeItem ? activeItem.label : nodeName || "";
  const activeProtocol = activeItem?.protocol || "";

  const encoded = useMemo(() => {
    if (!open) return null;
    const check = canEncodeQr(activeValue, MAX_QR_BYTES);
    if (!check.ok) {
      return { ok: false as const, check };
    }
    try {
      const matrix = encodeQrMatrix(activeValue, { maxBytes: MAX_QR_BYTES });
      const { viewBoxSize, pathData } = qrMatrixToSvgPath(matrix, 4);
      return {
        ok: true as const,
        check,
        matrix,
        viewBoxSize,
        pathData,
      };
    } catch {
      return { ok: false as const, check };
    }
  }, [open, activeValue]);

  const handleCopy = async () => {
    if (!activeValue) return;
    const ok = await copyText(activeValue);
    if (ok) {
      setCopied(true);
      toast(t("分享链接已复制"), "ok");
      window.setTimeout(() => setCopied(false), 1800);
    } else {
      toast(t("复制失败，请手动复制"), "error");
    }
  };

  const handleDownloadSvg = () => {
    if (!activeValue || !encoded?.ok) return;
    const svg = encodeQrSvg(activeValue);
    const blob = new Blob([svg], { type: "image/svg+xml;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    const safeName = (activeLabel || "shione-node")
      .replace(/[^\w\u4e00-\u9fa5-]+/g, "_")
      .slice(0, 48);
    a.href = url;
    a.download = `${safeName || "shione-node"}-qr.svg`;
    document.body.appendChild(a);
    a.click();
    document.body.removeChild(a);
    window.setTimeout(() => URL.revokeObjectURL(url), 1000);
  };

  return (
    <Modal
      open={open}
      onClose={onClose}
      size="sm"
      title={title || t("离线二维码扫码导入")}
      subtitle={
        subtitle ||
        t("适用于 Shadowrocket、Stash、Loon、v2rayN/NG 等客户端直接扫码导入")
      }
      footer={
        <>
          {encoded?.ok && (
            <button
              type="button"
              onClick={handleDownloadSvg}
              className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium"
            >
              <Download className="h-3.5 w-3.5" />
              {t("保存 SVG")}
            </button>
          )}
          <button
            type="button"
            disabled={!activeValue}
            onClick={() => void handleCopy()}
            className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-3.5 py-1.5 text-xs font-medium"
          >
            {copied ? (
              <Check className="h-3.5 w-3.5" />
            ) : (
              <Copy className="h-3.5 w-3.5" />
            )}
            {copied ? t("已复制") : t("复制分享链接")}
          </button>
        </>
      }
    >
      <div className="space-y-4">
        {headerSlot && <div>{headerSlot}</div>}

        {/* Multi-node stepper when multiple links are provided */}
        {hasList && listCount > 1 && (
          <div className="flex items-center justify-between gap-2 rounded-lg border border-[var(--line)] bg-[var(--surface-2)]/65 px-2.5 py-2">
            <button
              type="button"
              disabled={index <= 0}
              onClick={() => setIndex((prev) => Math.max(0, prev - 1))}
              aria-label={t("上一个节点")}
              className="btn-secondary inline-flex h-7 w-7 shrink-0 items-center justify-center rounded-md"
            >
              <ChevronLeft className="h-3.5 w-3.5" />
            </button>
            <div className="min-w-0 flex-1 text-center">
              <div className="truncate text-xs font-semibold text-[var(--ink)]">
                {activeLabel || t("节点 {0}", index + 1)}
              </div>
              <div className="mt-0.5 flex items-center justify-center gap-1.5 text-[11px] tabular-nums text-[var(--muted)]">
                <span>
                  {index + 1} / {listCount}
                </span>
                {activeProtocol && (
                  <Badge tone="neutral">{activeProtocol.toUpperCase()}</Badge>
                )}
              </div>
            </div>
            <button
              type="button"
              disabled={index >= listCount - 1}
              onClick={() =>
                setIndex((prev) => Math.min(listCount - 1, prev + 1))
              }
              aria-label={t("下一个节点")}
              className="btn-secondary inline-flex h-7 w-7 shrink-0 items-center justify-center rounded-md"
            >
              <ChevronRight className="h-3.5 w-3.5" />
            </button>
          </div>
        )}

        {/* Single-node header badge */}
        {(!hasList || listCount === 1) && activeLabel && (
          <div className="flex items-center justify-between gap-2 rounded-lg border border-[var(--line)] bg-[var(--surface-2)]/55 px-3 py-2">
            <span className="flex min-w-0 items-center gap-2 text-xs font-semibold text-[var(--ink)]">
              <QrCode className="h-3.5 w-3.5 shrink-0 text-[var(--brand-ink)]" />
              <span className="truncate">{activeLabel}</span>
            </span>
            {activeProtocol && (
              <Badge tone="neutral">{activeProtocol.toUpperCase()}</Badge>
            )}
          </div>
        )}

        {/* Crisp offline QR display or capacity warning */}
        {encoded?.ok ? (
          <div className="flex flex-col items-center">
            <div className="rounded-2xl border border-[var(--line-strong)] bg-white p-4 shadow-[var(--shadow-sm)]">
              <svg
                xmlns="http://www.w3.org/2000/svg"
                viewBox={`0 0 ${encoded.viewBoxSize} ${encoded.viewBoxSize}`}
                shapeRendering="crispEdges"
                role="img"
                aria-label={
                  activeLabel
                    ? t("{0} 的二维码", activeLabel)
                    : t("节点分享链接二维码")
                }
                className="h-56 w-56 sm:h-60 sm:w-60"
              >
                <rect
                  width={encoded.viewBoxSize}
                  height={encoded.viewBoxSize}
                  fill="#ffffff"
                />
                <path d={encoded.pathData} fill="#0f172a" />
              </svg>
            </div>
            <div className="mt-2.5 flex flex-wrap items-center justify-center gap-2 text-[11px] tabular-nums text-[var(--muted)]">
              <span className="inline-flex items-center gap-1 text-[var(--ok)]">
                <ShieldCheck className="h-3.5 w-3.5" />
                {t("纯本地离线生成，不经过外部服务")}
              </span>
              <span>·</span>
              <span>
                QR v{encoded.matrix.version} ({encoded.check.byteLength} B)
              </span>
            </div>
          </div>
        ) : encoded?.check.reason === "too_large" ? (
          <AlertBanner
            tone="warn"
            title={t("内容超过扫码容量上限")}
          >
            <div className="space-y-1.5">
              <p>
                {t(
                  "当前内容共 {0} 字节，超出稳定扫码上限（{1} 字节）。为避免生成密麻不可扫的二维码，请改为逐条扫码、直接复制分享链接或下载配置文件。",
                  encoded.check.byteLength,
                  encoded.check.maxBytes
                )}
              </p>
            </div>
          </AlertBanner>
        ) : (
          <div className="flex flex-col items-center justify-center rounded-xl border border-dashed border-[var(--line-strong)] bg-[var(--surface-2)]/40 px-4 py-8 text-center">
            <AlertTriangle className="mb-2 h-5 w-5 text-[var(--muted)]" />
            <div className="text-xs font-medium text-[var(--muted)]">
              {t("暂无可生成二维码的分享链接")}
            </div>
          </div>
        )}

        {/* Read-only link preview */}
        {activeValue && (
          <div className="rounded-lg border border-[var(--line)] bg-[var(--surface-2)]/60 p-2.5">
            <div className="mb-1 flex items-center justify-between text-[11px] text-[var(--muted)]">
              <span>{t("分享链接")}</span>
              <span className="tabular-nums">
                {encoded?.check.byteLength ?? activeValue.length} B
              </span>
            </div>
            <code className="block max-h-20 overflow-y-auto break-all font-mono text-[11px] leading-relaxed text-[var(--ink-2)] select-all">
              {activeValue}
            </code>
          </div>
        )}
      </div>
    </Modal>
  );
}
