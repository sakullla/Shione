import React, { useId, useMemo } from "react";
import { t } from "@/i18n";
import {
  getLatencyCell,
  getLossCell,
  getRateTone,
  getSpeedCell,
  resolveColorScales,
  type HeatCell,
  type ReportColorPreset,
  type ReportLatencyColor,
  type ReportScaleTiers,
  type ReportSpeedColor,
  type ReportStyle,
  type ReportTheme,
  type ResolvedColorScales,
  type ThemeChrome,
} from "@/lib/colorScales";
import {
  DEFAULT_SPEED_UNIT,
  formatSpeedCompact,
  formatThresholdNumber,
  mbpsToDisplayValue,
  normalizeSpeedUnit,
  type SpeedUnit,
} from "@/lib/speedUnit";
import { COLOR_PRESET_META } from "./ReportColorControls";

export interface ReportVisualPreviewProps {
  theme?: ReportTheme | string;
  style?: ReportStyle | string;
  speedUnit?: SpeedUnit | string;
  colorPreset?: ReportColorPreset | string;
  latencyColor?: ReportLatencyColor | string;
  speedColor?: ReportSpeedColor | string;
  scaleTiers?: ReportScaleTiers | number;
  latencyThresholds?: readonly number[];
  speedThresholds?: readonly number[];
  watermarkEnabled?: boolean;
  watermarkText?: string;
  watermarkOpacity?: number;
  brand?: string;
}

type MockUnlockKind = "ok" | "dns" | "partial" | "restricted" | "bad";

interface MockMatrixRow {
  id: string;
  name: string;
  protocol: string;
  latencyMs: number;
  lossPct: number;
  avgMbps: number;
  peakMbps: number;
  samplesMbps: readonly number[];
  unlockLabel: string;
  unlockBadge?: string;
  unlockKind: MockUnlockKind;
}

const MOCK_MATRIX_ROWS: readonly MockMatrixRow[] = [
  {
    id: "hk",
    name: "HK · IPLC 专线",
    protocol: "VLESS",
    latencyMs: 18,
    lossPct: 0,
    avgMbps: 920,
    peakMbps: 1120,
    samplesMbps: [680, 820, 940, 1060, 1120, 990, 960, 890],
    unlockLabel: "Netflix · HK",
    unlockKind: "ok",
  },
  {
    id: "jp",
    name: "JP · 优质均衡",
    protocol: "TROJAN",
    latencyMs: 76,
    lossPct: 0,
    avgMbps: 260,
    peakMbps: 340,
    samplesMbps: [180, 240, 290, 340, 280, 250, 270, 230],
    unlockLabel: "YouTube · JP",
    unlockBadge: "DNS?",
    unlockKind: "dns",
  },
  {
    id: "us",
    name: "US · 跨洲波动",
    protocol: "HY2",
    latencyMs: 235,
    lossPct: 2.5,
    avgMbps: 48,
    peakMbps: 96,
    samplesMbps: [72, 96, 44, 18, 52, 64, 38, 28],
    unlockLabel: "仅自制 · US",
    unlockKind: "partial",
  },
  {
    id: "eu",
    name: "EU · 高丢包异常",
    protocol: "SS",
    latencyMs: 560,
    lossPct: 8.0,
    avgMbps: 4,
    peakMbps: 6,
    samplesMbps: [5, 6, 3, 0, 4, 5, 2, 3],
    unlockLabel: "受限",
    unlockKind: "restricted",
  },
];

const LOSS_LABELS = ["0%", "≤1%", "≤5%", ">5%"] as const;

interface UnlockBadgeStyle {
  bg: string;
  border: string;
  fg: string;
  dot: string;
}

function getUnlockBadgeStyle(
  chrome: ThemeChrome,
  kind: MockUnlockKind
): UnlockBadgeStyle {
  switch (kind) {
    case "ok":
      return {
        bg: chrome.okBg,
        border: chrome.okBorder,
        fg: chrome.okFg,
        dot: chrome.success,
      };
    case "dns":
      return {
        bg: chrome.dnsBg,
        border: chrome.dnsBorder,
        fg: chrome.dnsFg,
        dot: chrome.accent2,
      };
    case "partial":
      return {
        bg: chrome.warnBg,
        border: chrome.warnBorder,
        fg: chrome.warnFg,
        dot: chrome.partial,
      };
    case "restricted":
      return {
        bg: chrome.restrictedBg,
        border: chrome.restrictedBorder,
        fg: chrome.restrictedFg,
        dot: chrome.restricted,
      };
    default:
      return {
        bg: chrome.badBg,
        border: chrome.badBorder,
        fg: chrome.badFg,
        dot: chrome.failure,
      };
  }
}

function cardElevationShadow(chrome: ThemeChrome, style: ReportStyle): string {
  if (style !== "modern") return "none";
  if (chrome.dark) {
    return chrome.theme === "ocean"
      ? "inset 0 1px 0 rgba(153, 246, 228, 0.14), 0 2px 6px rgba(1, 8, 13, 0.30)"
      : "inset 0 1px 0 rgba(226, 232, 240, 0.12), 0 2px 6px rgba(2, 4, 10, 0.32)";
  }
  return chrome.theme === "paper"
    ? "0 1px 2px rgba(54, 44, 30, 0.055), 0 4px 10px -3px rgba(54, 44, 30, 0.045)"
    : "0 1px 2px rgba(9, 17, 31, 0.045), 0 4px 10px -3px rgba(9, 17, 31, 0.04)";
}

function MiniPreviewSpark({
  samplesMbps,
  scales,
  refMax,
  uid,
}: {
  samplesMbps: readonly number[];
  scales: ResolvedColorScales;
  refMax: number;
  uid: string;
}) {
  const w = 78;
  const h = 22;
  const n = samplesMbps.length;
  const chrome = scales.chrome;
  const isClassic = scales.style === "classic";
  const isMinimal = scales.style === "minimal";

  let peakIdx = 0;
  const pts = samplesMbps.map((mbps, i) => {
    if (mbps > samplesMbps[peakIdx]) peakIdx = i;
    const x = n > 1 ? (i / (n - 1)) * w : 0;
    const ratio = mbps > 0 && refMax > 0 ? Math.min(1, mbps / refMax) : 0;
    const frac = mbps > 0 ? 0.14 + 0.76 * Math.pow(ratio, 0.48) : 0;
    const y = mbps > 0 ? Math.max(2.5, h - (h - 2) * frac) : h - 1;
    const cell = getSpeedCell(scales, mbps);
    return { x, y, mbps, cell };
  });

  let line = `M ${pts[0].x.toFixed(1)} ${pts[0].y.toFixed(1)}`;
  for (let i = 0; i < pts.length - 1; i++) {
    const p0 = pts[i];
    const p1 = pts[i + 1];
    if (p0.mbps <= 0 || p1.mbps <= 0) {
      line += ` L ${p1.x.toFixed(1)} ${p1.y.toFixed(1)}`;
    } else {
      const mx = ((p0.x + p1.x) / 2).toFixed(1);
      line += ` C ${mx} ${p0.y.toFixed(1)}, ${mx} ${p1.y.toFixed(1)}, ${p1.x.toFixed(1)} ${p1.y.toFixed(1)}`;
    }
  }
  const area = `${line} L ${pts[n - 1].x.toFixed(1)} ${h} L ${pts[0].x.toFixed(1)} ${h} Z`;
  const fillGradId = `rvp-f-${uid}`;
  const strokeGradId = `rvp-s-${uid}`;
  const maskId = `rvp-m-${uid}`;
  const maskGradId = `rvp-mg-${uid}`;

  // Calibrated gradient alphas mirroring internal/report/speed_series.go
  let topAlpha = isClassic ? 0.62 : isMinimal ? 0.24 : 0.34;
  let botAlpha = isClassic ? 0.28 : isMinimal ? 0.02 : 0.04;
  if (chrome.dark) {
    topAlpha = Math.min(0.75, topAlpha + 0.08);
    botAlpha = Math.min(0.36, botAlpha + 0.04);
  }
  const peakPt = pts[peakIdx];

  return (
    <svg
      viewBox={`0 0 ${w} ${h}`}
      preserveAspectRatio="none"
      className={`h-[22px] w-[78px] shrink-0 overflow-hidden ${
        isClassic ? "rounded-[3px]" : "rounded-[5px]"
      }`}
      style={{
        backgroundColor: isClassic ? chrome.surface : chrome.plotBg,
        border: `1px solid ${
          isClassic
            ? chrome.borderStrong
            : isMinimal
              ? chrome.rule
              : chrome.border
        }`,
      }}
      aria-hidden="true"
    >
      <defs>
        <linearGradient id={fillGradId} x1="0" y1="0" x2="1" y2="0">
          {pts.map((p, i) => (
            <stop
              key={i}
              offset={`${((i / (n - 1)) * 100).toFixed(0)}%`}
              stopColor={p.cell.bar}
            />
          ))}
        </linearGradient>
        <linearGradient id={strokeGradId} x1="0" y1="0" x2="1" y2="0">
          {pts.map((p, i) => (
            <stop
              key={i}
              offset={`${((i / (n - 1)) * 100).toFixed(0)}%`}
              stopColor={p.cell.barTop}
            />
          ))}
        </linearGradient>
        <linearGradient id={maskGradId} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stopColor="white" stopOpacity={topAlpha} />
          <stop offset="100%" stopColor="white" stopOpacity={botAlpha} />
        </linearGradient>
        <mask id={maskId}>
          <rect x={0} y={0} width={w} height={h} fill={`url(#${maskGradId})`} />
        </mask>
      </defs>
      {!isClassic && (
        <line
          x1={2}
          y1={h / 2}
          x2={w - 2}
          y2={h / 2}
          stroke={chrome.border}
          strokeOpacity={0.4}
          strokeDasharray="2 3"
          strokeWidth={1}
          vectorEffect="non-scaling-stroke"
        />
      )}
      <path d={area} fill={`url(#${fillGradId})`} mask={`url(#${maskId})`} />
      <path
        d={line}
        fill="none"
        stroke={`url(#${strokeGradId})`}
        strokeWidth={1.75}
        strokeLinecap="round"
        strokeLinejoin="round"
        vectorEffect="non-scaling-stroke"
      />
      {peakPt && peakPt.mbps > 0 && (
        <circle
          cx={peakPt.x}
          cy={peakPt.y}
          r={1.8}
          fill={peakPt.cell.barTop}
        />
      )}
    </svg>
  );
}

function LegendChip({
  label,
  cell,
  chrome,
  style,
  isHighContrast,
}: {
  label: string;
  cell: HeatCell;
  chrome: ThemeChrome;
  style: ReportStyle;
  isHighContrast: boolean;
}) {
  if (style === "minimal") {
    return (
      <span
        className="inline-flex items-center gap-1 rounded-[5px] px-1.5 py-0.5 font-mono text-[10.5px] font-semibold leading-tight tabular-nums"
        style={{
          backgroundColor: chrome.surface,
          color: cell.fg,
          border: `1px solid ${isHighContrast ? chrome.borderStrong : chrome.rule}`,
        }}
      >
        <span
          aria-hidden="true"
          className="h-1.5 w-1.5 shrink-0 rounded-full"
          style={{ backgroundColor: cell.bar }}
        />
        <span>{label}</span>
      </span>
    );
  }

  const isClassic = style === "classic";
  return (
    <span
      className={`${
        isClassic ? "rounded-[3px]" : "rounded-[5px]"
      } px-1.5 py-0.5 font-mono text-[10.5px] font-semibold leading-tight tabular-nums`}
      style={{
        backgroundColor: cell.bg,
        color: cell.fg,
        border: `1px solid ${
          isHighContrast || isClassic
            ? chrome.borderStrong
            : `color-mix(in srgb, ${cell.bar} 22%, ${cell.bg})`
        }`,
      }}
    >
      {label}
    </span>
  );
}

function PreviewHeatMetricCell({
  text,
  cell,
  chrome,
  style,
  isHighContrast,
  borderLeft,
}: {
  text: string;
  cell: HeatCell;
  chrome: ThemeChrome;
  style: ReportStyle;
  isHighContrast: boolean;
  borderLeft?: string;
}) {
  if (style === "classic") {
    return (
      <td
        className="px-2 py-1.5 text-center font-mono font-semibold whitespace-nowrap"
        style={{
          backgroundColor: cell.bg,
          color: cell.fg,
          borderLeft,
        }}
      >
        {text}
      </td>
    );
  }

  if (style === "minimal") {
    return (
      <td
        className="px-2 py-1.5 text-center font-mono font-semibold whitespace-nowrap"
        style={{ borderLeft }}
      >
        <span
          className="inline-flex items-center justify-center gap-1.5"
          style={{ color: cell.fg }}
        >
          <span
            aria-hidden="true"
            className="h-1.5 w-1.5 shrink-0 rounded-full"
            style={{ backgroundColor: cell.bar }}
          />
          <span>{text}</span>
        </span>
      </td>
    );
  }

  // modern: inset rounded heat pill floating on clean row surface
  return (
    <td
      className="px-1.5 py-1 text-center whitespace-nowrap"
      style={{ borderLeft }}
    >
      <span
        className="inline-flex min-w-[54px] items-center justify-center rounded-[5px] px-2 py-0.5 font-mono text-[10.5px] font-semibold leading-tight"
        style={{
          backgroundColor: cell.bg,
          color: cell.fg,
          border: `1px solid ${
            isHighContrast
              ? chrome.borderStrong
              : `color-mix(in srgb, ${cell.bar} 20%, ${cell.bg})`
          }`,
        }}
      >
        {text}
      </span>
    </td>
  );
}

export function ReportVisualPreview({
  theme = "light",
  style = "modern",
  speedUnit = DEFAULT_SPEED_UNIT,
  colorPreset = "default",
  latencyColor = "follow",
  speedColor = "follow",
  scaleTiers = 7,
  latencyThresholds,
  speedThresholds,
  watermarkEnabled = false,
  watermarkText = "",
  watermarkOpacity = 10,
  brand = "",
}: ReportVisualPreviewProps) {
  const uid = useId().replace(/:/g, "");
  const unit = normalizeSpeedUnit(speedUnit);

  const scales = useMemo(
    () =>
      resolveColorScales({
        theme,
        style,
        preset: colorPreset,
        latencyColor,
        speedColor,
        scaleTiers,
        latencyThresholds,
        speedThresholds,
      }),
    [
      theme,
      style,
      colorPreset,
      latencyColor,
      speedColor,
      scaleTiers,
      latencyThresholds,
      speedThresholds,
    ]
  );

  const presetLabel =
    COLOR_PRESET_META.find((p) => p.id === scales.preset)?.label || "潮汐标准";
  const styleLabel =
    scales.style === "classic"
      ? "经典饱满"
      : scales.style === "minimal"
        ? "克制极简"
        : "现代热力";

  const latLabels = useMemo(() => {
    const th = scales.latencyThresholds;
    return [
      `<${th[0]}`,
      ...th.slice(0, -1).map((v, i) => `${v}-${th[i + 1]}`),
      `≥${th[th.length - 1]}`,
    ];
  }, [scales.latencyThresholds]);

  const spdLabels = useMemo(() => {
    const th = scales.speedThresholds;
    const fmt = (mbps: number) =>
      formatThresholdNumber(mbpsToDisplayValue(mbps, unit));
    return [
      `<${fmt(th[0])}`,
      ...th.slice(0, -1).map((v, i) => `${fmt(v)}-${fmt(th[i + 1])}`),
      `≥${fmt(th[th.length - 1])}`,
    ];
  }, [scales.speedThresholds, unit]);

  const wmText = watermarkText.trim() || brand.trim() || "Shione";
  const wmOpacity = Math.min(35, Math.max(1, Number(watermarkOpacity || 10)));
  const chrome = scales.chrome;
  const isHC = scales.preset === "high_contrast";
  const isClassic = scales.style === "classic";
  const isMinimal = scales.style === "minimal";
  const isModern = scales.style === "modern";
  const rowDivider = isClassic ? chrome.borderStrong : chrome.rule;
  const groupSep = `1px solid ${isClassic ? chrome.borderStrong : chrome.rule}`;
  const innerColBorder = isClassic
    ? `1px solid ${chrome.borderStrong}`
    : undefined;
  const cardRadius = isClassic ? "4px" : isMinimal ? "6px" : "10px";
  const cardBorder = isClassic
    ? chrome.borderStrong
    : isMinimal
      ? chrome.rule
      : chrome.border;
  const cardShadow = cardElevationShadow(chrome, scales.style);
  const rate75Color = getRateTone(scales, 75);

  return (
    <div
      data-testid="report-visual-preview"
      className="relative overflow-hidden rounded-xl border transition-colors"
      style={{
        backgroundColor: chrome.paper,
        borderColor: isClassic ? chrome.borderStrong : chrome.border,
        color: chrome.ink,
      }}
    >
      {/* Diagonal -28deg watermark layer */}
      {watermarkEnabled && (
        <div
          aria-hidden="true"
          className="pointer-events-none absolute -inset-10 z-10 flex flex-wrap items-center justify-center gap-x-10 gap-y-8 overflow-hidden select-none"
          style={{
            transform: "rotate(-28deg)",
            opacity: wmOpacity / 100,
            color: chrome.ink,
          }}
        >
          {Array.from({ length: 16 }).map((_, i) => (
            <span
              key={i}
              className="whitespace-nowrap text-sm font-bold tracking-wider"
            >
              {wmText}
            </span>
          ))}
        </div>
      )}

      {/* Preview Header Chrome — matches redesigned Go chrome.go across 3 styles */}
      <div
        className="relative z-0 flex flex-wrap items-center justify-between gap-2 px-3.5 py-2.5 text-xs sm:px-4"
        style={{
          backgroundColor: isClassic ? chrome.headerBg : chrome.surface,
          borderTop: isClassic ? `2px solid ${chrome.borderStrong}` : undefined,
          borderBottom: `1px solid ${
            isClassic
              ? chrome.borderStrong
              : isMinimal
                ? chrome.rule
                : chrome.border
          }`,
        }}
      >
        <div className="flex flex-wrap items-center gap-1.5">
          {isModern && (
            <span
              aria-hidden="true"
              className="h-4 w-[3px] shrink-0 rounded-full"
              style={{ backgroundColor: chrome.accent }}
            />
          )}
          <span className="font-semibold">
            {t("实时视觉预览")} · {t(presetLabel)}
          </span>
          <span
            className="rounded-[5px] px-1.5 py-0.5 text-[10.5px] font-medium"
            style={{
              backgroundColor: chrome.surfaceSubtle,
              color: chrome.inkSecondary,
              border: `1px solid ${isMinimal ? chrome.rule : chrome.border}`,
            }}
          >
            {t(styleLabel)}
          </span>
          <span
            className="rounded-[5px] px-1.5 py-0.5 font-mono text-[10.5px] font-medium tabular-nums"
            style={{
              backgroundColor: chrome.surfaceSubtle,
              color: chrome.inkSecondary,
              border: `1px solid ${isMinimal ? chrome.rule : chrome.border}`,
            }}
          >
            {scales.latencyCells.length}T · {unit}
          </span>
        </div>
        <span className="text-[11px]" style={{ color: chrome.muted }}>
          {watermarkEnabled ? t("水印 {0}%", wmOpacity) : t("无水印")}
        </span>
      </div>

      <div className="relative z-0 space-y-3 p-3.5 text-xs sm:p-4">
        {/* Layer 1: Authentic {bg, fg} Legend Strips */}
        <div
          className="space-y-2 p-2.5"
          style={{
            borderRadius: cardRadius,
            backgroundColor: chrome.surface,
            border: `1px solid ${cardBorder}`,
            boxShadow: cardShadow,
          }}
        >
          <div className="flex flex-wrap items-center gap-1.5">
            <span
              className="w-16 shrink-0 text-[10.5px] font-medium"
              style={{ color: chrome.muted }}
            >
              {t("延迟")} (ms)
            </span>
            <div className="flex flex-wrap gap-1">
              {latLabels.map((lbl, idx) => (
                <LegendChip
                  key={`lat-${idx}`}
                  label={lbl}
                  cell={scales.latencyCells[idx]}
                  chrome={chrome}
                  style={scales.style}
                  isHighContrast={isHC}
                />
              ))}
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-1.5">
            <span
              className="w-16 shrink-0 text-[10.5px] font-medium"
              style={{ color: chrome.muted }}
            >
              {t("速度")} ({unit})
            </span>
            <div className="flex flex-wrap gap-1">
              {spdLabels.map((lbl, idx) => (
                <LegendChip
                  key={`spd-${idx}`}
                  label={lbl}
                  cell={scales.speedCells[idx]}
                  chrome={chrome}
                  style={scales.style}
                  isHighContrast={isHC}
                />
              ))}
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-1.5">
            <span
              className="w-16 shrink-0 text-[10.5px] font-medium"
              style={{ color: chrome.muted }}
            >
              {t("丢包率")}
            </span>
            <div className="flex flex-wrap gap-1">
              {LOSS_LABELS.map((lbl, idx) => (
                <LegendChip
                  key={`loss-${idx}`}
                  label={lbl}
                  cell={scales.lossCells[idx]}
                  chrome={chrome}
                  style={scales.style}
                  isHighContrast={isHC}
                />
              ))}
            </div>
          </div>
        </div>

        {/* Layer 2: Compact Realistic 4-Row Speedtest Matrix Card */}
        <div
          className="overflow-x-auto"
          style={{
            borderRadius: cardRadius,
            backgroundColor: chrome.surface,
            border: `1px solid ${cardBorder}`,
            boxShadow: cardShadow,
          }}
        >
          <table className="w-full min-w-[560px] border-collapse text-left text-[11px] tabular-nums">
            <thead>
              <tr
                style={{
                  backgroundColor: chrome.headerBg,
                  color: chrome.muted,
                  borderBottom: `1px solid ${
                    isClassic ? chrome.borderStrong : chrome.border
                  }`,
                }}
              >
                <th className="px-2.5 py-2 font-semibold">{t("代理节点")}</th>
                <th
                  className="px-2 py-2 text-center font-semibold"
                  style={{ borderLeft: groupSep }}
                >
                  {t("延迟")}
                </th>
                <th
                  className="px-2 py-2 text-center font-semibold"
                  style={{ borderLeft: innerColBorder }}
                >
                  {t("丢包")}
                </th>
                <th
                  className="px-2 py-2 text-center font-semibold"
                  style={{ borderLeft: innerColBorder }}
                >
                  {t("平均速度")}
                </th>
                <th
                  className="px-2 py-2 text-center font-semibold"
                  style={{ borderLeft: innerColBorder }}
                >
                  {t("峰值速度")}
                </th>
                <th
                  className="px-2 py-2 text-center font-semibold"
                  style={{ borderLeft: innerColBorder }}
                >
                  {t("每秒波形")}
                </th>
                <th
                  className="px-2.5 py-2 font-semibold"
                  style={{ borderLeft: groupSep }}
                >
                  {t("解锁")}
                </th>
              </tr>
            </thead>
            <tbody>
              {MOCK_MATRIX_ROWS.map((row, rowIdx) => {
                const latCell = getLatencyCell(scales, row.latencyMs);
                const lossCell = getLossCell(scales, row.lossPct);
                const avgCell = getSpeedCell(scales, row.avgMbps);
                const peakCell = getSpeedCell(scales, row.peakMbps);
                const rowBg = rowIdx % 2 === 1 ? chrome.rowStripe : chrome.surface;
                const unlockBadge = getUnlockBadgeStyle(chrome, row.unlockKind);

                return (
                  <tr
                    key={row.id}
                    style={{
                      backgroundColor: rowBg,
                      borderBottom: `1px solid ${rowDivider}`,
                    }}
                  >
                    <td className="px-2.5 py-1.5 whitespace-nowrap">
                      <div className="flex items-center gap-1.5">
                        <span
                          className="font-semibold"
                          style={{ color: chrome.ink }}
                        >
                          {t(row.name)}
                        </span>
                        <span
                          className="rounded px-1 py-px font-mono text-[9.5px]"
                          style={{
                            backgroundColor: chrome.surfaceSubtle,
                            color: chrome.muted,
                            border: `1px solid ${
                              isMinimal ? chrome.rule : chrome.border
                            }`,
                          }}
                        >
                          {row.protocol}
                        </span>
                      </div>
                    </td>
                    <PreviewHeatMetricCell
                      text={`${row.latencyMs} ms`}
                      cell={latCell}
                      chrome={chrome}
                      style={scales.style}
                      isHighContrast={isHC}
                      borderLeft={groupSep}
                    />
                    <PreviewHeatMetricCell
                      text={`${row.lossPct}%`}
                      cell={lossCell}
                      chrome={chrome}
                      style={scales.style}
                      isHighContrast={isHC}
                      borderLeft={innerColBorder}
                    />
                    <PreviewHeatMetricCell
                      text={formatSpeedCompact(row.avgMbps, unit)}
                      cell={avgCell}
                      chrome={chrome}
                      style={scales.style}
                      isHighContrast={isHC}
                      borderLeft={innerColBorder}
                    />
                    <PreviewHeatMetricCell
                      text={formatSpeedCompact(row.peakMbps, unit)}
                      cell={peakCell}
                      chrome={chrome}
                      style={scales.style}
                      isHighContrast={isHC}
                      borderLeft={innerColBorder}
                    />
                    <td
                      className="px-2 py-1 text-center"
                      style={{ borderLeft: innerColBorder }}
                    >
                      <div className="flex justify-center">
                        <MiniPreviewSpark
                          samplesMbps={row.samplesMbps}
                          scales={scales}
                          refMax={1120}
                          uid={`${uid}-${row.id}`}
                        />
                      </div>
                    </td>
                    {isClassic ? (
                      <td
                        className="px-2.5 py-1.5 whitespace-nowrap font-semibold"
                        style={{
                          backgroundColor: unlockBadge.bg,
                          color: unlockBadge.fg,
                          borderLeft: groupSep,
                        }}
                      >
                        <span className="inline-flex items-center gap-1 text-[10.5px]">
                          <span>{t(row.unlockLabel)}</span>
                          {row.unlockBadge && (
                            <span
                              className="rounded px-1 py-px font-mono text-[9px] font-bold"
                              style={{
                                border: `1px solid ${unlockBadge.border}`,
                              }}
                            >
                              {row.unlockBadge}
                            </span>
                          )}
                        </span>
                      </td>
                    ) : isMinimal ? (
                      <td
                        className="px-2.5 py-1.5 whitespace-nowrap"
                        style={{ borderLeft: groupSep }}
                      >
                        <span
                          className="inline-flex items-center gap-1.5 text-[10.5px] font-semibold"
                          style={{ color: unlockBadge.fg }}
                        >
                          <span
                            aria-hidden="true"
                            className="h-1.5 w-1.5 shrink-0 rounded-full"
                            style={{ backgroundColor: unlockBadge.dot }}
                          />
                          <span>{t(row.unlockLabel)}</span>
                          {row.unlockBadge && (
                            <span className="font-mono text-[9.5px] opacity-85">
                              · {row.unlockBadge}
                            </span>
                          )}
                        </span>
                      </td>
                    ) : (
                      <td
                        className="px-2 py-1 whitespace-nowrap"
                        style={{ borderLeft: groupSep }}
                      >
                        <span
                          className="inline-flex items-center gap-1 rounded-[5px] px-2 py-0.5 text-[10px] font-semibold leading-tight"
                          style={{
                            backgroundColor: unlockBadge.bg,
                            color: unlockBadge.fg,
                            border: `1px solid ${unlockBadge.border}`,
                          }}
                        >
                          <span>{t(row.unlockLabel)}</span>
                          {row.unlockBadge && (
                            <span className="font-mono text-[9px] font-bold opacity-85">
                              · {row.unlockBadge}
                            </span>
                          )}
                        </span>
                      </td>
                    )}
                  </tr>
                );
              })}
            </tbody>
            <tfoot>
              <tr
                style={{
                  backgroundColor: isClassic
                    ? chrome.headerBg
                    : chrome.surfaceSubtle,
                  borderTop: `1px solid ${
                    isClassic
                      ? chrome.borderStrong
                      : isMinimal
                        ? chrome.rule
                        : chrome.border
                  }`,
                }}
              >
                <td
                  colSpan={7}
                  className="px-2.5 py-1.5 text-[10.5px]"
                  style={{ color: chrome.muted }}
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <span>
                      {t("汇总")} ·{" "}
                      <strong style={{ color: rate75Color }}>
                        {t("可用率")} 75% (3/4)
                      </strong>
                    </span>
                    <span className="font-mono">
                      {t("模拟样本：专线 / 均衡 / 跨洲丢包 / 异常超时")}
                    </span>
                  </div>
                </td>
              </tr>
            </tfoot>
          </table>
        </div>
      </div>
    </div>
  );
}
