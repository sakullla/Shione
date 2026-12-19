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
  unlockKind: "ok" | "warn" | "bad";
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
    unlockKind: "ok",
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
    unlockKind: "warn",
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
    unlockKind: "bad",
  },
];

const LOSS_LABELS = ["0%", "≤1%", "≤5%", ">5%"] as const;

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
  const h = 20;
  const n = samplesMbps.length;
  const pts = samplesMbps.map((mbps, i) => {
    const x = n > 1 ? (i / (n - 1)) * w : 0;
    const ratio = mbps > 0 && refMax > 0 ? Math.min(1, mbps / refMax) : 0;
    const frac = mbps > 0 ? 0.16 + 0.76 * Math.pow(ratio, 0.48) : 0;
    const y = mbps > 0 ? Math.max(2, h - h * frac) : h - 1;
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

  return (
    <svg
      viewBox={`0 0 ${w} ${h}`}
      preserveAspectRatio="none"
      className="h-[20px] w-[78px] shrink-0 overflow-hidden rounded"
      style={{
        backgroundColor: scales.chrome.surfaceSubtle,
        border: `1px solid ${scales.chrome.border}`,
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
          <stop offset="0%" stopColor="white" stopOpacity={0.58} />
          <stop offset="100%" stopColor="white" stopOpacity={0.12} />
        </linearGradient>
        <mask id={maskId}>
          <rect x={0} y={0} width={w} height={h} fill={`url(#${maskGradId})`} />
        </mask>
      </defs>
      <path d={area} fill={`url(#${fillGradId})`} mask={`url(#${maskId})`} />
      <path
        d={line}
        fill="none"
        stroke={`url(#${strokeGradId})`}
        strokeWidth={1.6}
        strokeLinecap="round"
        strokeLinejoin="round"
        vectorEffect="non-scaling-stroke"
      />
    </svg>
  );
}

function LegendChip({
  label,
  cell,
  borderColor,
  isHighContrast,
}: {
  label: string;
  cell: HeatCell;
  borderColor: string;
  isHighContrast: boolean;
}) {
  return (
    <span
      className="rounded-md px-1.5 py-0.5 font-mono text-[10.5px] font-semibold leading-tight tabular-nums"
      style={{
        backgroundColor: cell.bg,
        color: cell.fg,
        border: `1px solid ${isHighContrast ? borderColor : "color-mix(in srgb, currentColor 20%, transparent)"}`,
      }}
    >
      {label}
    </span>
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
  const cellBorder = isClassic ? chrome.borderStrong : chrome.border;
  const rate75Color = getRateTone(scales, 75);

  return (
    <div
      data-testid="report-visual-preview"
      className="relative overflow-hidden rounded-xl border p-3.5 transition-colors sm:p-4"
      style={{
        backgroundColor: chrome.surface,
        borderColor: chrome.borderStrong,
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

      <div className="relative z-0 space-y-3 text-xs">
        {/* Preview Header */}
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-1.5">
            <span className="font-semibold">
              {t("实时视觉预览")} · {t(presetLabel)}
            </span>
            <span
              className="rounded-md px-1.5 py-0.5 text-[10.5px] font-medium"
              style={{
                backgroundColor: chrome.surfaceSubtle,
                color: chrome.inkSecondary,
                border: `1px solid ${chrome.border}`,
              }}
            >
              {t(styleLabel)}
            </span>
            <span
              className="rounded-md px-1.5 py-0.5 font-mono text-[10.5px] font-medium tabular-nums"
              style={{
                backgroundColor: chrome.surfaceSubtle,
                color: chrome.inkSecondary,
                border: `1px solid ${chrome.border}`,
              }}
            >
              {scales.latencyCells.length}T · {unit}
            </span>
          </div>
          <span className="text-[11px]" style={{ color: chrome.muted }}>
            {watermarkEnabled ? t("水印 {0}%", wmOpacity) : t("无水印")}
          </span>
        </div>

        {/* Layer 1: Authentic {bg, fg} Legend Strips */}
        <div
          className="space-y-2 rounded-lg p-2.5"
          style={{
            backgroundColor: chrome.surfaceSubtle,
            border: `1px solid ${chrome.border}`,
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
                  borderColor={chrome.borderStrong}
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
                  borderColor={chrome.borderStrong}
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
                  borderColor={chrome.borderStrong}
                  isHighContrast={isHC}
                />
              ))}
            </div>
          </div>
        </div>

        {/* Layer 2: Compact Realistic 4-Row Speedtest Matrix */}
        <div
          className="overflow-x-auto rounded-lg"
          style={{ border: `1px solid ${cellBorder}` }}
        >
          <table className="w-full min-w-[540px] border-collapse text-left text-[11px] tabular-nums">
            <thead>
              <tr
                style={{
                  backgroundColor: chrome.headerBg,
                  color: chrome.muted,
                  borderBottom: `1px solid ${cellBorder}`,
                }}
              >
                <th className="px-2.5 py-1.5 font-semibold">{t("代理节点")}</th>
                <th className="px-2 py-1.5 text-center font-semibold">
                  {t("延迟")}
                </th>
                <th className="px-2 py-1.5 text-center font-semibold">
                  {t("丢包")}
                </th>
                <th className="px-2 py-1.5 text-center font-semibold">
                  {t("平均速度")}
                </th>
                <th className="px-2 py-1.5 text-center font-semibold">
                  {t("峰值速度")}
                </th>
                <th className="px-2 py-1.5 text-center font-semibold">
                  {t("每秒波形")}
                </th>
                <th className="px-2 py-1.5 font-semibold">{t("解锁")}</th>
              </tr>
            </thead>
            <tbody>
              {MOCK_MATRIX_ROWS.map((row, rowIdx) => {
                const latCell = getLatencyCell(scales, row.latencyMs);
                const lossCell = getLossCell(scales, row.lossPct);
                const avgCell = getSpeedCell(scales, row.avgMbps);
                const peakCell = getSpeedCell(scales, row.peakMbps);
                const rowBg = rowIdx % 2 === 1 ? chrome.rowStripe : chrome.surface;
                const unlockStyle =
                  row.unlockKind === "ok"
                    ? { backgroundColor: chrome.okBg, color: chrome.okFg }
                    : row.unlockKind === "warn"
                      ? { backgroundColor: chrome.warnBg, color: chrome.warnFg }
                      : { backgroundColor: chrome.badBg, color: chrome.badFg };

                return (
                  <tr
                    key={row.id}
                    style={{
                      backgroundColor: rowBg,
                      borderBottom: `1px solid ${cellBorder}`,
                    }}
                  >
                    <td className="px-2.5 py-1.5">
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
                            border: `1px solid ${chrome.border}`,
                          }}
                        >
                          {row.protocol}
                        </span>
                      </div>
                    </td>
                    <td
                      className="px-2 py-1.5 text-center font-mono font-semibold"
                      style={{
                        backgroundColor: latCell.bg,
                        color: latCell.fg,
                        borderLeft: `1px solid ${cellBorder}`,
                      }}
                    >
                      {row.latencyMs} ms
                    </td>
                    <td
                      className="px-2 py-1.5 text-center font-mono font-semibold"
                      style={{
                        backgroundColor: lossCell.bg,
                        color: lossCell.fg,
                        borderLeft: `1px solid ${cellBorder}`,
                      }}
                    >
                      {row.lossPct}%
                    </td>
                    <td
                      className="px-2 py-1.5 text-center font-mono font-semibold"
                      style={{
                        backgroundColor: avgCell.bg,
                        color: avgCell.fg,
                        borderLeft: `1px solid ${cellBorder}`,
                      }}
                    >
                      {formatSpeedCompact(row.avgMbps, unit)}
                    </td>
                    <td
                      className="px-2 py-1.5 text-center font-mono font-semibold"
                      style={{
                        backgroundColor: peakCell.bg,
                        color: peakCell.fg,
                        borderLeft: `1px solid ${cellBorder}`,
                      }}
                    >
                      {formatSpeedCompact(row.peakMbps, unit)}
                    </td>
                    <td
                      className="px-2 py-1 text-center"
                      style={{ borderLeft: `1px solid ${cellBorder}` }}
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
                    <td
                      className="px-2 py-1.5"
                      style={{ borderLeft: `1px solid ${cellBorder}` }}
                    >
                      <span
                        className="inline-flex items-center rounded-full px-2 py-0.5 text-[10px] font-semibold"
                        style={unlockStyle}
                      >
                        {t(row.unlockLabel)}
                      </span>
                    </td>
                  </tr>
                );
              })}
            </tbody>
            <tfoot>
              <tr style={{ backgroundColor: chrome.headerBg }}>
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
