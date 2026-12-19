import React, { useMemo, useState } from "react";
import { ChevronDown, ChevronUp, RotateCcw } from "lucide-react";
import { t } from "@/i18n";
import { SegmentedControl } from "@/components/ui";
import {
  DEFAULT_LATENCY_THRESHOLDS_7,
  DEFAULT_LATENCY_THRESHOLDS_9,
  DEFAULT_SPEED_THRESHOLDS_7,
  DEFAULT_SPEED_THRESHOLDS_9,
  MONO_CHIP_BASE_HEX,
  isPositiveLatencyChip,
  normalizeReportColorPreset,
  normalizeReportLatencyColor,
  normalizeReportSpeedColor,
  normalizeScaleTiers,
  resolveColorScales,
  type MonoChipId,
  type ReportColorPreset,
  type ReportLatencyColor,
  type ReportScaleTiers,
  type ReportSpeedColor,
} from "@/lib/colorScales";
import {
  DEFAULT_SPEED_UNIT,
  formatThresholdNumber,
  mbpsToDisplayValue,
  normalizeSpeedUnit,
  type SpeedUnit,
} from "@/lib/speedUnit";

export const COLOR_PRESET_META: readonly {
  id: ReportColorPreset;
  label: string;
  desc: string;
}[] = [
  {
    id: "default",
    label: "潮汐标准",
    desc: "单调健康延迟 + 潮汐冷调宝石速度",
  },
  {
    id: "vivid",
    label: "经典热力",
    desc: "鲜明红绿灯延迟 + 校准暖焰速度",
  },
  {
    id: "ocean_grad",
    label: "深海单色",
    desc: "色盲友好延迟 + 深海蓝青单色速度",
  },
  {
    id: "high_contrast",
    label: "高对比度",
    desc: "纯净底面 + WCAG AAA 强对比文字",
  },
];

const LATENCY_MONO_CHIPS: readonly {
  id: ReportLatencyColor;
  label: string;
  dot?: string;
}[] = [
  { id: "follow", label: "跟随方案" },
  { id: "emerald", label: "翡翠绿", dot: MONO_CHIP_BASE_HEX.emerald },
  { id: "teal", label: "潮汐青", dot: MONO_CHIP_BASE_HEX.teal },
  { id: "sky", label: "晴海蓝", dot: MONO_CHIP_BASE_HEX.sky },
  { id: "amber", label: "琥珀金", dot: MONO_CHIP_BASE_HEX.amber },
  { id: "orange", label: "暖焰橙", dot: MONO_CHIP_BASE_HEX.orange },
  { id: "rose", label: "绯樱红", dot: MONO_CHIP_BASE_HEX.rose },
];

const SPEED_MONO_CHIPS: readonly {
  id: ReportSpeedColor;
  label: string;
  dot?: string;
}[] = [
  { id: "follow", label: "跟随方案" },
  { id: "emerald", label: "翡翠绿", dot: MONO_CHIP_BASE_HEX.emerald },
  { id: "teal", label: "潮汐青", dot: MONO_CHIP_BASE_HEX.teal },
  { id: "sky", label: "晴海蓝", dot: MONO_CHIP_BASE_HEX.sky },
  { id: "violet", label: "星辉紫", dot: MONO_CHIP_BASE_HEX.violet },
  { id: "orange", label: "暖焰橙", dot: MONO_CHIP_BASE_HEX.orange },
  { id: "rose", label: "绯樱红", dot: MONO_CHIP_BASE_HEX.rose },
];

export interface ReportColorControlsProps {
  mode: "admin" | "group" | "studio";
  theme?: string;
  style?: string;
  speedUnit?: SpeedUnit | string;
  colorPreset?: ReportColorPreset | string;
  onColorPresetChange: (v: ReportColorPreset) => void;
  latencyColor?: ReportLatencyColor | string;
  onLatencyColorChange: (v: ReportLatencyColor) => void;
  speedColor?: ReportSpeedColor | string;
  onSpeedColorChange: (v: ReportSpeedColor) => void;
  scaleTiers?: ReportScaleTiers | number;
  onScaleTiersChange: (v: ReportScaleTiers) => void;
  /** Optional custom threshold inputs (rendered in collapsible block in admin mode). */
  latencyThresholdsText?: string;
  onLatencyThresholdsTextChange?: (v: string) => void;
  latencyThresholdsError?: string;
  speedThresholdsText?: string;
  onSpeedThresholdsTextChange?: (v: string) => void;
  speedThresholdsError?: string;
  onResetThresholds?: () => void;
}

function MonoChipButton({
  active,
  label,
  dot,
  compact,
  onClick,
}: {
  active: boolean;
  label: string;
  dot?: string;
  compact?: boolean;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      aria-pressed={active}
      onClick={onClick}
      className={`inline-flex items-center gap-1.5 rounded-full border font-medium transition-all ${
        compact ? "px-2 py-0.5 text-[11px]" : "px-2.5 py-1 text-xs"
      } ${
        active
          ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)] ring-1 ring-inset ring-[var(--brand-line)]"
          : "border-[var(--line)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--line-strong)] hover:text-[var(--ink)]"
      }`}
    >
      {dot ? (
        <span
          aria-hidden="true"
          className="h-2.5 w-2.5 shrink-0 rounded-full ring-1 ring-black/15"
          style={{ backgroundColor: dot }}
        />
      ) : (
        <span
          aria-hidden="true"
          className="h-2.5 w-2.5 shrink-0 rounded-full"
          style={{
            background:
              "conic-gradient(#10B981, #0EA5E9, #6366F1, #F59E0B, #E11D48, #10B981)",
          }}
        />
      )}
      <span>{t(label)}</span>
    </button>
  );
}

export function ReportColorControls({
  mode,
  theme = "light",
  style = "modern",
  speedUnit = DEFAULT_SPEED_UNIT,
  colorPreset = "default",
  onColorPresetChange,
  latencyColor = "follow",
  onLatencyColorChange,
  speedColor = "follow",
  onSpeedColorChange,
  scaleTiers = 7,
  onScaleTiersChange,
  latencyThresholdsText = "",
  onLatencyThresholdsTextChange,
  latencyThresholdsError = "",
  speedThresholdsText = "",
  onSpeedThresholdsTextChange,
  speedThresholdsError = "",
  onResetThresholds,
}: ReportColorControlsProps) {
  const isStudio = mode === "studio";
  const isAdmin = mode === "admin";
  const unit = normalizeSpeedUnit(speedUnit);
  const activePreset = normalizeReportColorPreset(colorPreset);
  const activeLatColor = normalizeReportLatencyColor(latencyColor);
  const activeSpdColor = normalizeReportSpeedColor(speedColor);
  const activeTiers = normalizeScaleTiers(scaleTiers);

  const hasCustomThresholds = Boolean(
    latencyThresholdsText.trim() || speedThresholdsText.trim()
  );
  const [thresholdsOpen, setThresholdsOpen] = useState(
    () =>
      Boolean(
        latencyThresholdsText.trim() ||
          speedThresholdsText.trim() ||
          latencyThresholdsError ||
          speedThresholdsError
      )
  );

  // Precompute real swatches for each of the 4 presets in the active theme/style
  const presetSwatches = useMemo(() => {
    return COLOR_PRESET_META.map((meta) => {
      const resolved = resolveColorScales({
        theme,
        style,
        preset: meta.id,
        scaleTiers: activeTiers,
      });
      return {
        meta,
        latBars: resolved.latencyCells.map((c) => c.bar),
        spdBars: resolved.speedCells.map((c) => c.bar),
      };
    });
  }, [theme, style, activeTiers]);

  const latPlaceholder = (
    activeTiers === 9
      ? DEFAULT_LATENCY_THRESHOLDS_9
      : DEFAULT_LATENCY_THRESHOLDS_7
  ).join(", ");

  const spdPlaceholder = (
    activeTiers === 9
      ? DEFAULT_SPEED_THRESHOLDS_9
      : DEFAULT_SPEED_THRESHOLDS_7
  )
    .map((mbps) => formatThresholdNumber(mbpsToDisplayValue(mbps, unit)))
    .join(", ");

  const latDirectionHint =
    activeLatColor === "follow"
      ? ""
      : isPositiveLatencyChip(activeLatColor as MonoChipId)
        ? t("低延迟浓烈 → 高延迟浅淡")
        : t("低延迟浅淡 → 高延迟浓烈");

  return (
    <div className={isStudio ? "space-y-3" : "space-y-3.5"}>
      {/* 1. Overall Color Preset Cards */}
      <div className="space-y-2">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span
            className={
              isStudio
                ? "text-xs font-medium text-[var(--ink-2)]"
                : "text-xs font-semibold text-[var(--ink)]"
            }
          >
            {t("整体配色方案")}
          </span>
          {!isStudio && (
            <span className="text-[11px] text-[var(--muted)]">
              {t("4 套差异化方案，自动适配四主题与三风格并满足 WCAG 对比度")}
            </span>
          )}
        </div>

        <div
          className={
            isStudio
              ? "grid grid-cols-2 gap-1.5"
              : "grid grid-cols-1 gap-2.5 sm:grid-cols-2 lg:grid-cols-4"
          }
        >
          {presetSwatches.map(({ meta, latBars, spdBars }) => {
            const active = activePreset === meta.id;
            return (
              <button
                key={meta.id}
                type="button"
                aria-pressed={active}
                onClick={() => onColorPresetChange(meta.id)}
                className={`flex flex-col items-start rounded-xl border text-left transition-all ${
                  isStudio ? "p-2" : "p-3"
                } ${
                  active
                    ? "border-[var(--brand)] bg-[var(--brand-soft)]/70 ring-1 ring-inset ring-[var(--brand-line)]"
                    : "border-[var(--line)] bg-[var(--surface)] hover:border-[var(--line-strong)]"
                }`}
              >
                <span
                  className={`font-semibold text-[var(--ink)] ${
                    isStudio ? "text-[11.5px]" : "text-xs"
                  }`}
                >
                  {t(meta.label)}
                </span>
                {!isStudio && (
                  <span className="mt-1 text-[11px] leading-snug text-[var(--muted)]">
                    {t(meta.desc)}
                  </span>
                )}
                <div className="mt-2 w-full space-y-1">
                  <div className="flex w-full gap-0.5">
                    {latBars.map((hex, idx) => (
                      <span
                        key={`l-${idx}`}
                        className="h-1.5 flex-1 rounded-full"
                        style={{ backgroundColor: hex }}
                      />
                    ))}
                  </div>
                  <div className="flex w-full gap-0.5">
                    {spdBars.map((hex, idx) => (
                      <span
                        key={`s-${idx}`}
                        className="h-1.5 flex-1 rounded-full"
                        style={{ backgroundColor: hex }}
                      />
                    ))}
                  </div>
                </div>
              </button>
            );
          })}
        </div>
      </div>

      {/* 2. Latency Monochrome Chip Override */}
      <div className="space-y-1.5">
        <div className="flex flex-wrap items-center justify-between gap-1.5">
          <span
            className={
              isStudio
                ? "text-[11.5px] font-medium text-[var(--ink-2)]"
                : "text-xs font-medium text-[var(--ink-2)]"
            }
          >
            {t("延迟单一色谱")}
          </span>
          {latDirectionHint && (
            <span className="text-[10.5px] text-[var(--muted)]">
              {latDirectionHint}
            </span>
          )}
        </div>
        <div className="flex flex-wrap gap-1.5">
          {LATENCY_MONO_CHIPS.map((chip) => (
            <MonoChipButton
              key={chip.id}
              active={activeLatColor === chip.id}
              label={chip.label}
              dot={chip.dot}
              compact={isStudio}
              onClick={() => onLatencyColorChange(chip.id)}
            />
          ))}
        </div>
      </div>

      {/* 3. Speed Monochrome Chip Override */}
      <div className="space-y-1.5">
        <div className="flex flex-wrap items-center justify-between gap-1.5">
          <span
            className={
              isStudio
                ? "text-[11.5px] font-medium text-[var(--ink-2)]"
                : "text-xs font-medium text-[var(--ink-2)]"
            }
          >
            {t("速度单一色谱")}
          </span>
          {activeSpdColor !== "follow" && (
            <span className="text-[10.5px] text-[var(--muted)]">
              {t("低速浅淡 → 高速浓烈")}
            </span>
          )}
        </div>
        <div className="flex flex-wrap gap-1.5">
          {SPEED_MONO_CHIPS.map((chip) => (
            <MonoChipButton
              key={chip.id}
              active={activeSpdColor === chip.id}
              label={chip.label}
              dot={chip.dot}
              compact={isStudio}
              onClick={() => onSpeedColorChange(chip.id)}
            />
          ))}
        </div>
      </div>

      {/* 4. Scale Tiers Switcher (7-tier Standard vs 9-tier Fine) */}
      <div className="space-y-1.5">
        <div className="flex flex-wrap items-center justify-between gap-1.5">
          <span
            className={
              isStudio
                ? "text-[11.5px] font-medium text-[var(--ink-2)]"
                : "text-xs font-medium text-[var(--ink-2)]"
            }
          >
            {t("色阶档位细度")}
          </span>
          {!isStudio && (
            <span className="text-[11px] text-[var(--muted)]">
              {t("MB/s 与 Mbps 下均为整洁无小数刻度")}
            </span>
          )}
        </div>
        <SegmentedControl<"7" | "9">
          size="sm"
          fullWidth={isStudio}
          ariaLabel={t("色阶档位细度")}
          value={String(activeTiers) as "7" | "9"}
          onChange={(v) => onScaleTiersChange(v === "9" ? 9 : 7)}
          options={[
            { value: "7", label: t("7 档标准") },
            { value: "9", label: t("9 档精细") },
          ]}
        />
      </div>

      {/* 5. Admin-Only Collapsible Custom Threshold Inputs (2..8 values) */}
      {isAdmin &&
        onLatencyThresholdsTextChange &&
        onSpeedThresholdsTextChange && (
          <div className="border-t border-[var(--line)] pt-2.5">
            <button
              type="button"
              aria-expanded={thresholdsOpen}
              onClick={() => setThresholdsOpen((v) => !v)}
              className="flex w-full items-center justify-between gap-2 rounded-lg py-1 text-left text-xs font-medium text-[var(--ink-2)] transition-colors hover:text-[var(--ink)]"
            >
              <span className="inline-flex items-center gap-1.5">
                <span>{t("自定义分段阈值（高级）")}</span>
                {hasCustomThresholds && (
                  <span className="rounded-full bg-[var(--brand-soft)] px-1.5 py-px text-[10px] font-semibold text-[var(--brand-ink)]">
                    {t("已自定义")}
                  </span>
                )}
              </span>
              {thresholdsOpen ? (
                <ChevronUp className="h-3.5 w-3.5 text-[var(--muted)]" />
              ) : (
                <ChevronDown className="h-3.5 w-3.5 text-[var(--muted)]" />
              )}
            </button>

            {thresholdsOpen && (
              <div className="mt-2.5 space-y-2.5 rounded-xl border border-[var(--line)] bg-[var(--surface)]/75 p-3">
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <div className="space-y-1">
                    <label className="block text-xs font-medium text-[var(--ink-2)]">
                      {t("自定义延迟分段阈值 (ms，逗号分隔 2–8 个)")}
                    </label>
                    <input
                      type="text"
                      value={latencyThresholdsText}
                      onChange={(e) =>
                        onLatencyThresholdsTextChange(e.target.value)
                      }
                      placeholder={latPlaceholder}
                      className="field-input font-mono text-xs"
                    />
                    {latencyThresholdsError && (
                      <p className="text-[11px] text-[var(--bad)]">
                        {latencyThresholdsError}
                      </p>
                    )}
                  </div>
                  <div className="space-y-1">
                    <label className="block text-xs font-medium text-[var(--ink-2)]">
                      {t(
                        "自定义速度分段阈值 ({0}，逗号分隔 2–8 个)",
                        unit
                      )}
                    </label>
                    <input
                      type="text"
                      value={speedThresholdsText}
                      onChange={(e) =>
                        onSpeedThresholdsTextChange(e.target.value)
                      }
                      placeholder={spdPlaceholder}
                      className="field-input font-mono text-xs"
                    />
                    {speedThresholdsError && (
                      <p className="text-[11px] text-[var(--bad)]">
                        {speedThresholdsError}
                      </p>
                    )}
                  </div>
                </div>
                <div className="flex flex-wrap items-center justify-between gap-2 text-[11px] text-[var(--muted)]">
                  <span>
                    {t(
                      "留空自动套用当前 {0} 档内置刻度；速度阈值按 {1} 展示并以 Mbps 统一存储。",
                      activeTiers,
                      unit
                    )}
                  </span>
                  {hasCustomThresholds && onResetThresholds && (
                    <button
                      type="button"
                      onClick={onResetThresholds}
                      className="inline-flex items-center gap-1 font-medium text-[var(--brand-ink)] hover:underline"
                    >
                      <RotateCcw className="h-3 w-3" />
                      {t("清空并恢复内置刻度")}
                    </button>
                  )}
                </div>
              </div>
            )}
          </div>
        )}
    </div>
  );
}
