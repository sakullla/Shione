import React, { useState } from "react";
import {
  ChevronDown,
  ChevronUp,
  Copy,
  Download,
  Loader2,
  Maximize2,
  Save,
  SlidersHorizontal,
} from "lucide-react";
import { t } from "@/i18n";
import { ReportThemePicker } from "@/components/ReportThemePicker";
import { Card, Select, Toggle } from "@/components/ui";

const HIDEABLE_COLUMNS = [
  { id: "protocol", label: "协议" },
  { id: "entrance", label: "入口" },
  { id: "exit", label: "出口" },
];

export interface PngStudioPanelProps {
  pngUrl: string;
  title: string;
  downloadName: string;
  pngLoading: boolean;
  onImageLoad: () => void;
  onImageError: () => void;
  copyingPng: boolean;
  onCopyPng: () => void;
  onOpenLightbox: () => void;
  pngTheme: string;
  onPngThemeChange: (v: string) => void;
  pngScale: number;
  onPngScaleChange: (v: number) => void;
  pngSortBy: string;
  onPngSortByChange: (v: string) => void;
  pngMaskIP: boolean;
  onPngMaskIPChange: (v: boolean) => void;
  pngTitle: string;
  onPngTitleChange: (v: string) => void;
  pngBrand: string;
  onPngBrandChange: (v: string) => void;
  pngFooter: string;
  onPngFooterChange: (v: string) => void;
  pngHideCols: string[];
  onToggleHideCol: (colId: string) => void;
  onSavePrefs?: () => void;
  savingPrefs?: boolean;
}

export function PngStudioPanel({
  pngUrl,
  title,
  downloadName,
  pngLoading,
  onImageLoad,
  onImageError,
  copyingPng,
  onCopyPng,
  onOpenLightbox,
  pngTheme,
  onPngThemeChange,
  pngScale,
  onPngScaleChange,
  pngSortBy,
  onPngSortByChange,
  pngMaskIP,
  onPngMaskIPChange,
  pngTitle,
  onPngTitleChange,
  pngBrand,
  onPngBrandChange,
  pngFooter,
  onPngFooterChange,
  pngHideCols,
  onToggleHideCol,
  onSavePrefs,
  savingPrefs = false,
}: PngStudioPanelProps) {
  const [mobileControlsOpen, setMobileControlsOpen] = useState(false);

  const controlsBody = (
    <div className="space-y-3.5 text-xs">
      <div className="space-y-1.5 font-medium text-[var(--ink-2)]">
        <span>{t("主题")}</span>
        <ReportThemePicker
          ariaLabel={t("主题")}
          value={pngTheme}
          onChange={(v) => onPngThemeChange(v)}
        />
      </div>

      <div className="grid grid-cols-2 gap-2.5">
        <label className="space-y-1 font-medium text-[var(--ink-2)]">
          <span>{t("清晰度")}</span>
          <Select
            ariaLabel={t("清晰度")}
            value={pngScale}
            onChange={(v) => onPngScaleChange(v)}
            className="py-1.5 text-xs"
            options={[
              { value: 2, label: "2x HiDPI" },
              { value: 1, label: `1x ${t("标准")}` },
            ]}
          />
        </label>
        <label className="space-y-1 font-medium text-[var(--ink-2)]">
          <span>{t("节点排序")}</span>
          <Select
            ariaLabel={t("节点排序")}
            value={pngSortBy}
            onChange={(v) => onPngSortByChange(v)}
            className="py-1.5 text-xs"
            options={[
              { value: "", label: t("跟随任务默认") },
              { value: "original", label: t("原始顺序") },
              { value: "latency_asc", label: t("延迟从低到高") },
              { value: "download_desc", label: t("下载速度从高到低") },
              { value: "upload_desc", label: t("上传速度从高到低") },
              { value: "unlocks_desc", label: t("解锁数量从多到少") },
              { value: "name", label: t("节点名称") },
            ]}
          />
        </label>
      </div>

      <label className="block space-y-1 font-medium text-[var(--ink-2)]">
        <span>{t("自定义标题")}</span>
        <input
          type="text"
          value={pngTitle}
          onChange={(e) => onPngTitleChange(e.target.value)}
          placeholder={t("留空使用默认")}
          className="field-input py-1.5 text-xs"
        />
      </label>

      <label className="block space-y-1 font-medium text-[var(--ink-2)]">
        <span>{t("品牌标识")}</span>
        <input
          type="text"
          value={pngBrand}
          onChange={(e) => onPngBrandChange(e.target.value)}
          placeholder="Shione"
          className="field-input py-1.5 text-xs"
        />
      </label>

      <label className="block space-y-1 font-medium text-[var(--ink-2)]">
        <span>{t("自定义页脚")}</span>
        <input
          type="text"
          value={pngFooter}
          onChange={(e) => onPngFooterChange(e.target.value)}
          placeholder={t("可选页脚说明")}
          className="field-input py-1.5 text-xs"
        />
      </label>

      <div>
        <span className="mb-1.5 block font-medium text-[var(--ink-2)]">
          {t("隐藏列")}
        </span>
        <div className="flex flex-wrap gap-1.5">
          {HIDEABLE_COLUMNS.map((col) => {
            const active = pngHideCols.includes(col.id);
            return (
              <button
                key={col.id}
                type="button"
                aria-pressed={active}
                onClick={() => onToggleHideCol(col.id)}
                className={`rounded-lg border px-2.5 py-1 text-xs font-medium transition-colors ${
                  active
                    ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                    : "border-[var(--line-strong)] bg-[var(--surface)] text-[var(--muted)] hover:text-[var(--ink)]"
                }`}
              >
                {t(col.label)}
              </button>
            );
          })}
        </div>
      </div>

      <div className="pt-1">
        <Toggle
          checked={pngMaskIP}
          onChange={onPngMaskIPChange}
          label={t("隐藏 / 脱敏 IP 地址")}
        />
      </div>

      {onSavePrefs && (
        <button
          type="button"
          disabled={savingPrefs}
          onClick={onSavePrefs}
          className="btn-secondary mt-2 flex w-full items-center justify-center gap-1.5 rounded-lg px-3 py-2 text-xs font-medium"
        >
          {savingPrefs ? (
            <Loader2 className="h-3.5 w-3.5 animate-spin" />
          ) : (
            <Save className="h-3.5 w-3.5" />
          )}
          {t("保存为我的默认外观")}
        </button>
      )}
    </div>
  );

  return (
    <div className="grid grid-cols-1 gap-4 lg:grid-cols-[312px_1fr]">
      {/* Preview canvas: first on mobile, right on desktop */}
      <Card
        className="order-1 lg:order-2"
        title={t("PNG 报告预览")}
        actions={
          <>
            <button
              type="button"
              disabled={copyingPng}
              onClick={onCopyPng}
              className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-xs font-medium"
            >
              {copyingPng ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <Copy className="h-3.5 w-3.5" />
              )}
              {t("复制 PNG")}
            </button>
            <a
              href={pngUrl}
              download={downloadName}
              className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-xs font-medium"
            >
              <Download className="h-3.5 w-3.5" />
              <span className="hidden sm:inline">{t("下载 PNG")}</span>
            </a>
            <button
              type="button"
              onClick={onOpenLightbox}
              className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-xs font-medium"
            >
              <Maximize2 className="h-3.5 w-3.5" />
              <span className="hidden sm:inline">{t("全屏查看")}</span>
            </button>
          </>
        }
      >
        <div className="relative flex min-h-[280px] items-center justify-center overflow-auto rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/55 p-3">
          {pngLoading && (
            <div className="absolute inset-0 z-10 flex items-center justify-center gap-2 bg-[var(--surface)]/75 text-xs font-medium text-[var(--ink-2)] backdrop-blur-[2px]">
              <Loader2 className="h-5 w-5 animate-spin text-[var(--brand)]" />
              <span>{t("正在渲染报告图…")}</span>
            </div>
          )}
          <img
            src={pngUrl}
            alt={title}
            onLoad={onImageLoad}
            onError={onImageError}
            className="max-w-full cursor-zoom-in rounded-lg shadow-[var(--shadow-sm)]"
            onClick={onOpenLightbox}
          />
        </div>
      </Card>

      {/* Appearance customizer: collapsible on mobile, sticky left panel on desktop */}
      <div className="order-2 lg:order-1">
        {/* Mobile toggle button */}
        <div className="lg:hidden">
          <button
            type="button"
            aria-expanded={mobileControlsOpen}
            onClick={() => setMobileControlsOpen((v) => !v)}
            className="card-surface flex w-full items-center justify-between gap-2 rounded-xl px-4 py-3 text-left text-xs font-semibold text-[var(--ink)]"
          >
            <span className="inline-flex items-center gap-2">
              <SlidersHorizontal className="h-3.5 w-3.5 text-[var(--brand)]" />
              {t("外观自定义")}
            </span>
            {mobileControlsOpen ? (
              <ChevronUp className="h-4 w-4 text-[var(--muted)]" />
            ) : (
              <ChevronDown className="h-4 w-4 text-[var(--muted)]" />
            )}
          </button>
          {mobileControlsOpen && (
            <Card className="mt-2.5">{controlsBody}</Card>
          )}
        </div>

        {/* Desktop always-visible panel */}
        <div className="hidden lg:block">
          <Card
            title={t("外观自定义")}
            subtitle={
              onSavePrefs
                ? t("调整实时生效，可保存为个人默认偏好。")
                : t("调整实时生效，所见即所得。")
            }
          >
            {controlsBody}
          </Card>
        </div>
      </div>
    </div>
  );
}
