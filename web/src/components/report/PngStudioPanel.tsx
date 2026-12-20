import React, { useState } from "react";
import {
  AlertCircle,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  ChevronUp,
  Copy,
  Download,
  Loader2,
  Maximize2,
  RefreshCw,
  Save,
  SlidersHorizontal,
} from "lucide-react";
import { t } from "@/i18n";
import { ReportThemePicker } from "@/components/ReportThemePicker";
import { ReportColorControls } from "./ReportColorControls";
import { Card, SegmentedControl, Select, Toggle } from "@/components/ui";
import {
  normalizeReportColorPreset,
  normalizeReportLatencyColor,
  normalizeReportSpeedColor,
  normalizeScaleTiers,
} from "@/lib/colorScales";
import type {
  ReportColorPreset,
  ReportLatencyColor,
  ReportScaleTiers,
  ReportSpeedColor,
  ReportStyle,
  SingleNodeView,
  SpeedUnit,
} from "@/types/api";

// Column hide keys MUST match Go internal/report/matrix.go
// ("protocol", "entry", "exit", "speed_max", "speed_series").
const HIDEABLE_COLUMNS = [
  { id: "protocol", label: "协议" },
  { id: "entry", label: "入口" },
  { id: "exit", label: "出口" },
  { id: "speed_max", label: "最大速度" },
  { id: "speed_series", label: "每秒时序图" },
];

export interface PngStudioPanelProps {
  pngUrl: string;
  /** Optional blob/object URL fetched by usePngPreview so <img> never fires a duplicate request. */
  previewSrc?: string;
  title: string;
  downloadName: string;
  pngLoading: boolean;
  pngError?: boolean;
  onImageLoad?: () => void;
  onImageError?: () => void;
  onRetryPng?: () => void;
  copyingPng: boolean;
  onCopyPng: () => void;
  onOpenLightbox: () => void;
  pngTheme: string;
  onPngThemeChange: (v: string) => void;
  pngStyle?: ReportStyle | string;
  onPngStyleChange?: (v: ReportStyle) => void;
  pngSpeedUnit?: SpeedUnit;
  onPngSpeedUnitChange?: (v: SpeedUnit) => void;
  pngSingleNodeView?: SingleNodeView | string;
  onPngSingleNodeViewChange?: (v: SingleNodeView) => void;
  isSingleNode?: boolean;
  pngScale: number;
  onPngScaleChange: (v: number) => void;
  pngSortBy: string;
  onPngSortByChange: (v: string) => void;
  pngMaskIP: boolean;
  onPngMaskIPChange: (v: boolean) => void;
  maskIPLocked?: boolean;
  pngColorPreset?: ReportColorPreset | string;
  onPngColorPresetChange?: (v: ReportColorPreset) => void;
  pngLatencyColor?: ReportLatencyColor | string;
  onPngLatencyColorChange?: (v: ReportLatencyColor) => void;
  pngSpeedColor?: ReportSpeedColor | string;
  onPngSpeedColorChange?: (v: ReportSpeedColor) => void;
  pngScaleTiers?: ReportScaleTiers | number;
  onPngScaleTiersChange?: (v: ReportScaleTiers) => void;
  pngWatermarkEnabled?: boolean;
  onPngWatermarkEnabledChange?: (v: boolean) => void;
  pngWatermarkText?: string;
  onPngWatermarkTextChange?: (v: string) => void;
  pngWatermarkOpacity?: number;
  onPngWatermarkOpacityChange?: (v: number) => void;
  /** Hide watermark override controls (enforced on SharePage so anonymous viewers cannot tamper). */
  hideWatermarkControls?: boolean;
  pngTitle: string;
  onPngTitleChange: (v: string) => void;
  pngBrand: string;
  onPngBrandChange: (v: string) => void;
  pngFooter: string;
  onPngFooterChange: (v: string) => void;
  pngHideCols: string[];
  onToggleHideCol: (colId: string) => void;
  pngPage?: number;
  totalPngPages?: number;
  onPngPageChange?: (page: number) => void;
  pngPageSize?: number;
  onPngPageSizeChange?: (size: number) => void;
  hasTopology?: boolean;
  pngViewMode?: "matrix" | "topology";
  onPngViewModeChange?: (mode: "matrix" | "topology") => void;
  onSavePrefs?: () => void;
  savingPrefs?: boolean;
}

export function PngStudioPanel({
  pngUrl,
  previewSrc,
  title,
  downloadName,
  pngLoading,
  pngError = false,
  onImageLoad,
  onImageError,
  onRetryPng,
  copyingPng,
  onCopyPng,
  onOpenLightbox,
  pngTheme,
  onPngThemeChange,
  pngStyle = "modern",
  onPngStyleChange,
  pngSpeedUnit = "MB/s",
  onPngSpeedUnitChange,
  pngSingleNodeView = "card",
  onPngSingleNodeViewChange,
  isSingleNode = false,
  pngScale,
  onPngScaleChange,
  pngSortBy,
  onPngSortByChange,
  pngMaskIP,
  onPngMaskIPChange,
  maskIPLocked = false,
  pngColorPreset = "default",
  onPngColorPresetChange,
  pngLatencyColor = "follow",
  onPngLatencyColorChange,
  pngSpeedColor = "follow",
  onPngSpeedColorChange,
  pngScaleTiers = 7,
  onPngScaleTiersChange,
  pngWatermarkEnabled = false,
  onPngWatermarkEnabledChange,
  pngWatermarkText = "",
  onPngWatermarkTextChange,
  pngWatermarkOpacity = 10,
  onPngWatermarkOpacityChange,
  hideWatermarkControls = false,
  pngTitle,
  onPngTitleChange,
  pngBrand,
  onPngBrandChange,
  pngFooter,
  onPngFooterChange,
  pngHideCols,
  onToggleHideCol,
  pngPage = 1,
  totalPngPages = 1,
  onPngPageChange,
  pngPageSize,
  onPngPageSizeChange,
  hasTopology = false,
  pngViewMode = "matrix",
  onPngViewModeChange,
  onSavePrefs,
  savingPrefs = false,
}: PngStudioPanelProps) {
  const [mobileControlsOpen, setMobileControlsOpen] = useState(false);
  const [advancedOpen, setAdvancedOpen] = useState(false);

  const normalizedStyle: ReportStyle =
    pngStyle === "classic" || pngStyle === "minimal" ? pngStyle : "modern";
  const normalizedSingleView: SingleNodeView =
    pngSingleNodeView === "table" ? "table" : "card";
  const normalizedPreset: ReportColorPreset =
    normalizeReportColorPreset(pngColorPreset);
  const normalizedLatencyColor: ReportLatencyColor =
    normalizeReportLatencyColor(pngLatencyColor);
  const normalizedSpeedColor: ReportSpeedColor =
    normalizeReportSpeedColor(pngSpeedColor);
  const normalizedScaleTiers: ReportScaleTiers =
    normalizeScaleTiers(pngScaleTiers);

  const showSingleNodeControl =
    Boolean(onPngSingleNodeViewChange) &&
    (isSingleNode || Boolean(onSavePrefs));

  const advancedCustomizedCount =
    (pngScale !== 2 ? 1 : 0) +
    (pngSortBy ? 1 : 0) +
    (pngHideCols.length > 0 ? 1 : 0) +
    (normalizedPreset !== "default" ? 1 : 0) +
    (normalizedLatencyColor !== "follow" ? 1 : 0) +
    (normalizedSpeedColor !== "follow" ? 1 : 0) +
    (normalizedScaleTiers === 9 ? 1 : 0) +
    (!hideWatermarkControls && pngWatermarkEnabled ? 1 : 0) +
    (pngTitle.trim() ? 1 : 0) +
    (pngBrand.trim() ? 1 : 0) +
    (pngFooter.trim() ? 1 : 0);

  const controlsBody = (
    <div className="space-y-4 text-xs">
      {/* Tier 1: Essential Controls (View, Theme, Style, Speed Unit, Page Size, IP Mask) */}
      <div className="space-y-3">
        {hasTopology && onPngViewModeChange && (
          <div className="space-y-1.5 font-medium text-[var(--ink-2)]">
            <span>{t("报告视图")}</span>
            <SegmentedControl<"matrix" | "topology">
              size="sm"
              fullWidth
              ariaLabel={t("PNG 报告视图")}
              value={pngViewMode}
              onChange={onPngViewModeChange}
              options={[
                { value: "matrix", label: t("测速矩阵") },
                { value: "topology", label: t("独立拓扑图") },
              ]}
            />
          </div>
        )}

        <div className="space-y-1.5 font-medium text-[var(--ink-2)]">
          <span>{t("主题")}</span>
          <ReportThemePicker
            ariaLabel={t("主题")}
            value={pngTheme}
            onChange={(v) => onPngThemeChange(v)}
          />
        </div>

        {onPngStyleChange && (
          <div className="space-y-1.5 font-medium text-[var(--ink-2)]">
            <span>{t("视觉风格")}</span>
            <SegmentedControl<ReportStyle>
              size="sm"
              fullWidth
              ariaLabel={t("视觉风格")}
              value={normalizedStyle}
              onChange={onPngStyleChange}
              options={[
                { value: "modern", label: t("现代热力") },
                { value: "classic", label: t("经典饱满") },
                { value: "minimal", label: t("克制极简") },
              ]}
            />
          </div>
        )}

        {onPngSpeedUnitChange && (
          <div className="space-y-1.5 font-medium text-[var(--ink-2)]">
            <span>{t("速度单位")}</span>
            <SegmentedControl<SpeedUnit>
              size="sm"
              fullWidth
              ariaLabel={t("速度单位")}
              value={pngSpeedUnit}
              onChange={onPngSpeedUnitChange}
              options={[
                { value: "MB/s", label: "MB/s" },
                { value: "Mbps", label: "Mbps" },
              ]}
            />
          </div>
        )}

        {onPngPageSizeChange && pngPageSize !== undefined && (() => {
          const presetSizes = [20, 35, 50, 100];
          const sizes =
            pngPageSize > 0 && !presetSizes.includes(pngPageSize)
              ? [...presetSizes, pngPageSize].sort((a, b) => a - b)
              : presetSizes;
          return (
            <label className="block space-y-1 font-medium text-[var(--ink-2)]">
              <span>{t("单页节点数")}</span>
              <Select
                ariaLabel={t("单页节点数")}
                value={pngPageSize}
                onChange={(v) => onPngPageSizeChange(v)}
                className="py-1.5 text-xs"
                options={[
                  { value: 0, label: t("自动分页（清晰度优先）") },
                  ...sizes.map((n) => ({
                    value: n,
                    label: t("每页 {0} 个", n),
                  })),
                ]}
              />
            </label>
          );
        })()}

        <div className="pt-0.5">
          {maskIPLocked ? (
            <div className="rounded-lg bg-[var(--surface-2)]/60 px-3 py-2 text-[11.5px] text-[var(--muted)]">
              {t("只读分享页已强制开启 IP 地址脱敏保护。")}
            </div>
          ) : (
            <Toggle
              checked={pngMaskIP}
              onChange={onPngMaskIPChange}
              label={t("隐藏 / 脱敏 IP 地址")}
            />
          )}
        </div>
      </div>

      {/* Tier 2: Collapsed More Options (Scale, Sort, Columns, Single-Node View, Color Scales, Watermark, Custom Text) */}
      <div className="border-t border-[var(--line)] pt-3">
        <button
          type="button"
          aria-expanded={advancedOpen}
          onClick={() => setAdvancedOpen((v) => !v)}
          className="flex w-full items-center justify-between gap-2 rounded-lg px-1 py-1 text-left font-semibold text-[var(--ink-2)] transition-colors hover:text-[var(--ink)]"
        >
          <span className="inline-flex items-center gap-1.5">
            <span>{t("进阶自定义")}</span>
            {advancedCustomizedCount > 0 && (
              <span className="rounded-md bg-[var(--brand-soft)] px-1.5 py-px text-[10px] font-semibold text-[var(--brand-ink)] tabular-nums">
                {advancedCustomizedCount}
              </span>
            )}
          </span>
          {advancedOpen ? (
            <ChevronUp className="h-3.5 w-3.5 text-[var(--muted)]" />
          ) : (
            <ChevronDown className="h-3.5 w-3.5 text-[var(--muted)]" />
          )}
        </button>

        {advancedOpen && (
          <div className="mt-3 space-y-3.5 rounded-lg border border-[var(--line)] bg-[var(--surface-2)]/45 p-3">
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

            {showSingleNodeControl && onPngSingleNodeViewChange && (
              <div className="space-y-1.5 font-medium text-[var(--ink-2)]">
                <div className="flex items-center justify-between gap-2">
                  <span>{t("单节点视图")}</span>
                  {!isSingleNode && (
                    <span className="text-[10.5px] font-normal text-[var(--muted)]">
                      {t("单节点任务生效")}
                    </span>
                  )}
                </div>
                <SegmentedControl<SingleNodeView>
                  size="sm"
                  fullWidth
                  ariaLabel={t("单节点视图")}
                  value={normalizedSingleView}
                  onChange={onPngSingleNodeViewChange}
                  options={[
                    { value: "card", label: t("详单卡片") },
                    { value: "table", label: t("紧凑表格") },
                  ]}
                />
              </div>
            )}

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
                      data-hide-col={col.id}
                      onClick={() => onToggleHideCol(col.id)}
                      className={`rounded-lg border px-2.5 py-1 text-xs font-medium transition-colors ${
                        active
                          ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                          : "border-[var(--line)] bg-[var(--surface)] text-[var(--muted)] hover:text-[var(--ink)]"
                      }`}
                    >
                      {t(col.label)}
                    </button>
                  );
                })}
              </div>
            </div>

            {onPngColorPresetChange && (
              <div className="border-t border-[var(--line)] pt-2.5">
                <ReportColorControls
                  mode="studio"
                  theme={pngTheme}
                  style={normalizedStyle}
                  speedUnit={pngSpeedUnit}
                  colorPreset={normalizedPreset}
                  onColorPresetChange={onPngColorPresetChange}
                  latencyColor={normalizedLatencyColor}
                  onLatencyColorChange={onPngLatencyColorChange || (() => {})}
                  speedColor={normalizedSpeedColor}
                  onSpeedColorChange={onPngSpeedColorChange || (() => {})}
                  scaleTiers={normalizedScaleTiers}
                  onScaleTiersChange={onPngScaleTiersChange || (() => {})}
                />
              </div>
            )}

            {!hideWatermarkControls && onPngWatermarkEnabledChange && (
              <div className="space-y-2.5 border-t border-[var(--line)] pt-2.5">
                <Toggle
                  checked={pngWatermarkEnabled}
                  onChange={onPngWatermarkEnabledChange}
                  label={t("斜向防盗水印")}
                />
                {pngWatermarkEnabled && (
                  <div className="space-y-2.5">
                    {onPngWatermarkTextChange && (
                      <label className="block space-y-1 font-medium text-[var(--ink-2)]">
                        <span>{t("水印文案")}</span>
                        <input
                          type="text"
                          maxLength={64}
                          value={pngWatermarkText}
                          onChange={(e) =>
                            onPngWatermarkTextChange(e.target.value)
                          }
                          placeholder={pngBrand || "Shione"}
                          className="field-input py-1.5 text-xs"
                        />
                      </label>
                    )}
                    {onPngWatermarkOpacityChange && (
                      <label className="block space-y-1 font-medium text-[var(--ink-2)]">
                        <div className="flex items-center justify-between">
                          <span>{t("水印透明度")}</span>
                          <span className="font-mono text-[11px] text-[var(--brand-ink)] tabular-nums">
                            {pngWatermarkOpacity}%
                          </span>
                        </div>
                        <input
                          type="range"
                          min={1}
                          max={35}
                          value={pngWatermarkOpacity}
                          onChange={(e) =>
                            onPngWatermarkOpacityChange(Number(e.target.value))
                          }
                          className="w-full accent-[var(--brand)]"
                        />
                      </label>
                    )}
                  </div>
                )}
              </div>
            )}

            <div className="space-y-2.5 border-t border-[var(--line)] pt-2.5">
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
            </div>
          </div>
        )}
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

  const hasLoadedFrame = Boolean(
    previewSrc !== undefined ? previewSrc : pngUrl
  );

  return (
    <div className="grid grid-cols-1 gap-4 lg:grid-cols-[340px_minmax(0,1fr)] lg:items-start">
      {/* Preview canvas: first on mobile, right on desktop */}
      <Card
        className="order-1 lg:order-2"
        title={t("PNG 报告预览")}
        subtitle={t(
          "导出当前页 · 第 {0} / {1} 页 · 不应用列表筛选",
          pngPage,
          totalPngPages
        )}
        actions={
          <>
            <button
              type="button"
              disabled={copyingPng || pngError || pngLoading}
              onClick={onCopyPng}
              className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium"
            >
              {copyingPng ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <Copy className="h-3.5 w-3.5" />
              )}
              {t("复制 PNG")}
            </button>
            <a
              aria-disabled={pngLoading || pngError}
              href={pngLoading || pngError ? undefined : pngUrl}
              download={downloadName}
              className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-3.5 py-1.5 text-xs font-semibold"
            >
              <Download className="h-3.5 w-3.5" />
              <span>{t("下载 PNG")}</span>
            </a>
            <button
              type="button"
              aria-label={t("全屏查看")}
              disabled={pngLoading || pngError || (previewSrc !== undefined && !previewSrc)}
              onClick={pngLoading || pngError ? undefined : onOpenLightbox}
              className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium"
            >
              <Maximize2 className="h-3.5 w-3.5" />
              <span className="hidden sm:inline">{t("全屏查看")}</span>
            </button>
          </>
        }
      >
        <div
          className="relative flex min-h-[340px] items-center justify-center overflow-auto rounded-xl border border-[var(--line-strong)] bg-[var(--surface-2)]/70 p-4 sm:p-6"
          style={{
            backgroundImage:
              "radial-gradient(color-mix(in srgb, var(--line-strong) 85%, transparent) 1px, transparent 1px)",
            backgroundSize: "16px 16px",
          }}
        >
          {/* Smooth non-flickering loading indicator: keep prior frame visible while updating */}
          {pngLoading && !pngError && (
            hasLoadedFrame ? (
              <div
                role="status"
                className="pointer-events-none absolute right-3 top-3 z-20 inline-flex items-center gap-1.5 rounded-lg border border-[var(--line-strong)] bg-[var(--surface-elevated)]/95 px-2.5 py-1 text-xs font-medium text-[var(--ink-2)] shadow-[var(--shadow-sm)] backdrop-blur-sm"
              >
                <Loader2 className="h-3.5 w-3.5 animate-spin text-[var(--brand)]" />
                <span>{t("正在更新预览…")}</span>
              </div>
            ) : (
              <div
                role="status"
                className="absolute inset-0 z-10 flex items-center justify-center gap-2 bg-[var(--surface)]/75 text-xs font-medium text-[var(--ink-2)] backdrop-blur-[2px]"
              >
                <Loader2 className="h-5 w-5 animate-spin text-[var(--brand)]" />
                <span>{t("正在渲染报告图…")}</span>
              </div>
            )
          )}

          {pngError ? (
            <div className="flex flex-col items-center justify-center gap-3 py-10 text-center">
              <div className="flex h-10 w-10 items-center justify-center rounded-xl border border-[var(--bad-line)] bg-[var(--bad-soft)] text-[var(--bad)]">
                <AlertCircle className="h-5 w-5" />
              </div>
              <div className="space-y-1">
                <div className="text-sm font-semibold text-[var(--ink)]">
                  {t("报告图加载失败")}
                </div>
                <p className="text-xs text-[var(--muted)]">
                  {t("可能因网络波动或渲染超时导致，请点击重试。")}
                </p>
              </div>
              {onRetryPng && (
                <button
                  type="button"
                  onClick={onRetryPng}
                  className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3.5 py-1.5 text-xs font-medium"
                >
                  <RefreshCw className="h-3.5 w-3.5" />
                  {t("重新加载")}
                </button>
              )}
              {previewSrc && (
                <>
                  <span className="text-xs text-[var(--muted)]">{t("下方是上次成功的预览")}</span>
                  <img src={previewSrc} alt={title} className="max-w-full rounded-lg opacity-60" />
                </>
              )}
            </div>
          ) : previewSrc !== undefined ? (
            previewSrc ? (
              <img
                src={previewSrc}
                alt={title}
                onLoad={onImageLoad}
                onError={onImageError}
                className={`max-w-full cursor-zoom-in rounded-lg border border-[var(--line)] shadow-[var(--shadow-md)] transition-opacity duration-200 ${
                  pngLoading ? "opacity-75" : "opacity-100"
                }`}
                onClick={pngLoading || pngError ? undefined : onOpenLightbox}
              />
            ) : null
          ) : (
            <img
              src={pngUrl}
              alt={title}
              onLoad={onImageLoad}
              onError={onImageError}
              className={`max-w-full cursor-zoom-in rounded-lg border border-[var(--line)] shadow-[var(--shadow-md)] transition-opacity duration-200 ${
                pngLoading ? "opacity-75" : "opacity-100"
              }`}
              onClick={pngLoading || pngError ? undefined : onOpenLightbox}
            />
          )}
        </div>

        {totalPngPages > 1 && onPngPageChange && (
          <div className="mt-3.5 flex items-center justify-between gap-2 rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/50 px-3.5 py-2 text-xs">
            <button
              type="button"
              disabled={pngPage <= 1}
              onClick={() => onPngPageChange(Math.max(1, pngPage - 1))}
              className="btn-secondary inline-flex items-center gap-1 rounded-lg px-3 py-1 font-medium disabled:opacity-40"
            >
              <ChevronLeft className="h-3.5 w-3.5" />
              {t("上一页")}
            </button>
            <span className="font-semibold text-[var(--ink-2)] tabular-nums">
              {t("第 {0} / {1} 页", pngPage, totalPngPages)}
            </span>
            <button
              type="button"
              disabled={pngPage >= totalPngPages}
              onClick={() =>
                onPngPageChange(Math.min(totalPngPages, pngPage + 1))
              }
              className="btn-secondary inline-flex items-center gap-1 rounded-lg px-3 py-1 font-medium disabled:opacity-40"
            >
              {t("下一页")}
              <ChevronRight className="h-3.5 w-3.5" />
            </button>
          </div>
        )}
      </Card>

      {/* Appearance customizer: collapsible on mobile, left sticky panel on desktop */}
      <div className="order-2 lg:sticky lg:top-[68px] lg:order-1">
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

        <div className="hidden lg:block">
          <Card
            className="max-h-[calc(100vh-88px)] overflow-y-auto"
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
