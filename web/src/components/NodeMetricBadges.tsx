import React from "react";
import { Crown } from "lucide-react";
import { getLang, t } from "@/i18n";
import { FlagSprite, FlagText } from "@/components/FlagText";
import {
  formatMetricCell,
  isPacketLossMeasurement,
  readableReason,
  type Tone,
} from "@/lib/format";
import { parseFlagCode } from "@/lib/flags";
import {
  DEFAULT_DARK_COLOR_SCALES,
  DEFAULT_LIGHT_COLOR_SCALES,
  getLatencyCell,
  getLossCell,
  getSpeedCell,
  type ResolvedColorScales,
} from "@/lib/colorScales";
import {
  DEFAULT_SPEED_UNIT,
  formatSpeedNumber,
  type SpeedUnit,
} from "@/lib/speedUnit";
import type { Measurement, NetworkInfo } from "@/types/api";

function effectiveScales(colorScales?: ResolvedColorScales): ResolvedColorScales {
  if (colorScales) return colorScales;
  if (
    typeof document !== "undefined" &&
    document.documentElement.getAttribute("data-theme") === "dark"
  ) {
    return DEFAULT_DARK_COLOR_SCALES;
  }
  return DEFAULT_LIGHT_COLOR_SCALES;
}

export interface ColumnPeaks {
  maxDownloadMbps: number;
  maxUploadMbps: number;
}

export function measurementMbps(m?: Measurement | null): number | null {
  if (!m || !m.has_value || m.status !== "success") return null;
  if (m.unit === "B/s") return (m.value * 8) / 1_000_000;
  if (m.unit === "Mbps") return m.value;
  return null;
}

export function isDownloadMeasurement(m?: Measurement | null): boolean {
  if (!m) return false;
  return (
    m.kind === "download" ||
    m.direction === "download" ||
    m.item_id === "bandwidth.download" ||
    m.item_id.includes("download")
  );
}

export function isUploadMeasurement(m?: Measurement | null): boolean {
  if (!m) return false;
  return (
    m.kind === "upload" ||
    m.direction === "upload" ||
    m.item_id === "bandwidth.upload" ||
    m.item_id.includes("upload")
  );
}

export function computeColumnPeaks(
  measurements: Measurement[] | undefined,
  backendId?: string
): ColumnPeaks {
  let maxDownloadMbps = 0;
  let maxUploadMbps = 0;
  for (const m of measurements || []) {
    if (backendId && m.backend_id !== backendId) continue;
    const mbps = measurementMbps(m);
    if (mbps === null || mbps <= 0) continue;
    if (isDownloadMeasurement(m)) {
      maxDownloadMbps = Math.max(maxDownloadMbps, mbps);
    } else if (isUploadMeasurement(m)) {
      maxUploadMbps = Math.max(maxUploadMbps, mbps);
    }
  }
  return { maxDownloadMbps, maxUploadMbps };
}

const TONE_TEXT: Record<Tone, string> = {
  ok: "text-[var(--ok)]",
  warn: "text-[var(--warn)]",
  bad: "text-[var(--bad)]",
  info: "text-[var(--info)]",
  neutral: "text-[var(--muted)]",
};

const TONE_DOT: Record<Tone, string> = {
  ok: "bg-[var(--ok)]",
  warn: "bg-[var(--warn)]",
  bad: "bg-[var(--bad)]",
  info: "bg-[var(--info)]",
  neutral: "bg-[var(--muted)]",
};

const TONE_PILL: Record<Tone, string> = {
  ok: "bg-[var(--ok-soft)] text-[var(--ok)] border-[var(--ok-line)]/80",
  warn: "bg-[var(--warn-soft)] text-[var(--warn)] border-[var(--warn-line)]/80",
  bad: "bg-[var(--bad-soft)] text-[var(--bad)] border-[var(--bad-line)]/80",
  info: "bg-[var(--info-soft)] text-[var(--info)] border-[var(--info-line)]/80",
  neutral: "bg-[var(--surface-2)] text-[var(--ink-2)] border-[var(--line)]",
};

export function LatencyBadge({
  ms,
  compact = false,
  colorScales,
}: {
  ms: number;
  compact?: boolean;
  colorScales?: ResolvedColorScales;
}) {
  const v = Math.round(ms);
  const scales = effectiveScales(colorScales);
  const cell = getLatencyCell(scales, ms);

  return (
    <span
      className={`inline-flex items-center gap-1.5 rounded-md font-semibold leading-tight tabular-nums ${
        compact ? "px-1.5 py-0.5 text-[11px]" : "px-2 py-0.5 text-xs"
      }`}
      style={{
        backgroundColor: cell.bg,
        color: cell.fg,
        boxShadow:
          scales.preset === "high_contrast"
            ? "inset 0 0 0 1px var(--line-strong)"
            : "inset 0 0 0 1px color-mix(in srgb, currentColor 18%, transparent)",
      }}
    >
      <span
        aria-hidden="true"
        className="h-1.5 w-1.5 shrink-0 rounded-full"
        style={{ backgroundColor: cell.bar }}
      />
      <span>
        {v}
        <span className="ml-0.5 text-[10px] font-medium opacity-80">ms</span>
      </span>
    </span>
  );
}

export function LossBadge({
  pct,
  compact = false,
  colorScales,
}: {
  pct: number;
  compact?: boolean;
  colorScales?: ResolvedColorScales;
}) {
  const scales = effectiveScales(colorScales);
  const cell = getLossCell(scales, pct);
  const label = Number.isInteger(pct)
    ? String(pct)
    : String(Number(pct.toFixed(1)));

  return (
    <span
      className={`inline-flex items-center gap-1.5 rounded-md font-semibold leading-tight tabular-nums ${
        compact ? "px-1.5 py-0.5 text-[11px]" : "px-2 py-0.5 text-xs"
      }`}
      style={{
        backgroundColor: cell.bg,
        color: cell.fg,
        boxShadow:
          scales.preset === "high_contrast"
            ? "inset 0 0 0 1px var(--line-strong)"
            : "inset 0 0 0 1px color-mix(in srgb, currentColor 18%, transparent)",
      }}
    >
      <span
        aria-hidden="true"
        className="h-1.5 w-1.5 shrink-0 rounded-full"
        style={{ backgroundColor: cell.bar }}
      />
      <span>{label}%</span>
    </span>
  );
}

export function SpeedHeatBadge({
  mbps,
  speedUnit = DEFAULT_SPEED_UNIT,
  isPeak = false,
  compact = false,
  colorScales,
}: {
  mbps: number;
  speedUnit?: SpeedUnit;
  isPeak?: boolean;
  compact?: boolean;
  colorScales?: ResolvedColorScales;
}) {
  const scales = effectiveScales(colorScales);
  const cell = getSpeedCell(scales, mbps);
  const numStr = formatSpeedNumber(mbps, speedUnit);
  return (
    <span
      title={isPeak ? t("本列最高") : undefined}
      className={`inline-flex items-center gap-1 rounded-md font-semibold leading-tight tabular-nums ${
        compact ? "px-1.5 py-0.5 text-[11px]" : "px-2 py-0.5 text-xs"
      }`}
      style={{
        backgroundColor: cell.bg,
        color: cell.fg,
        boxShadow: isPeak
          ? `inset 0 0 0 1px color-mix(in srgb, ${cell.barTop} 50%, transparent)`
          : scales.preset === "high_contrast"
            ? "inset 0 0 0 1px var(--line-strong)"
            : "inset 0 0 0 1px color-mix(in srgb, currentColor 18%, transparent)",
      }}
    >
      {isPeak && (
        <Crown
          aria-hidden="true"
          className="h-3 w-3 shrink-0 opacity-90"
          style={{ color: cell.barTop }}
        />
      )}
      <span>
        {numStr}
        <span className="ml-0.5 text-[10px] font-medium opacity-80">
          {speedUnit}
        </span>
      </span>
    </span>
  );
}

export function ServiceMetricBadge({
  measurement,
  label,
  compact = false,
  colorScales,
  titleText,
}: {
  measurement?: Measurement | null;
  label?: string;
  compact?: boolean;
  colorScales?: ResolvedColorScales;
  titleText?: string;
}) {
  const cell = formatMetricCell(measurement, { colorScales });
  const resolvedTitle =
    titleText ||
    [label, cell.text, cell.sub || readableReason(measurement)]
      .filter(Boolean)
      .join(" · ") ||
    undefined;

  const region = measurement?.service_region;
  const svcFlagCode =
    measurement?.kind === "service" || measurement?.item_id?.startsWith("service.")
      ? parseFlagCode(region)
      : null;

  const scales = effectiveScales(colorScales);
  const chrome = scales.chrome;
  const isService =
    measurement?.kind === "service" ||
    Boolean(measurement?.item_id?.startsWith("service."));
  const isDNSUnlock =
    isService &&
    measurement?.status === "success" &&
    measurement?.unlock_relation === "cross_region";
  const isServiceRestricted =
    isService && measurement?.status === "restricted";

  const customPillStyle = isDNSUnlock
    ? {
        backgroundColor: chrome.dnsBg,
        borderColor: chrome.dnsBorder,
        color: chrome.dnsFg,
      }
    : isServiceRestricted
      ? {
          backgroundColor: chrome.restrictedBg,
          borderColor: chrome.restrictedBorder,
          color: chrome.restrictedFg,
        }
      : undefined;
  const customDotColor = isDNSUnlock
    ? chrome.accent2
    : isServiceRestricted
      ? chrome.restricted
      : undefined;

  const valueText = label
    ? measurement?.status === "success"
      ? region || ""
      : measurement?.status === "partial"
        ? region
          ? `${measurement.partial_label || t("部分")}·${region}`
          : measurement.partial_label || t("部分")
        : cell.text
    : cell.text;

  return (
    <span
      title={resolvedTitle}
      className={`inline-flex max-w-full items-center gap-1.5 rounded-md border font-medium leading-tight tabular-nums ${
        compact ? "px-1.5 py-0.5 text-[11px]" : "px-2 py-0.5 text-xs"
      } ${customPillStyle ? "" : TONE_PILL[cell.tone]}`}
      style={customPillStyle}
    >
      <span
        aria-hidden="true"
        className={`h-1.5 w-1.5 shrink-0 rounded-full ${
          customDotColor ? "" : TONE_DOT[cell.tone]
        }`}
        style={customDotColor ? { backgroundColor: customDotColor } : undefined}
      />
      {label && <span className="truncate font-semibold">{label}</span>}
      {svcFlagCode && <FlagSprite code={svcFlagCode} size="xs" />}
      {valueText && (
        <span className={label ? "shrink-0 opacity-85" : "truncate"}>
          <FlagText text={valueText} size="xs" />
        </span>
      )}
      {cell.badge && (
        <span
          className={`rounded px-1 py-px font-mono text-[9.5px] font-semibold leading-none ${
            isDNSUnlock
              ? ""
              : cell.badgeTone === "warn"
                ? "bg-[var(--warn-soft)] text-[var(--warn)]"
                : "bg-[var(--surface)]/85 text-[var(--muted)]"
          }`}
          style={
            isDNSUnlock
              ? {
                  backgroundColor: `color-mix(in srgb, ${chrome.dnsBorder} 35%, ${chrome.dnsBg})`,
                  color: chrome.dnsFg,
                }
              : undefined
          }
        >
          {cell.badge}
        </span>
      )}
    </span>
  );
}

export function BandwidthBar({
  mbps,
  maxMbps,
  direction = "download",
  threads,
  speedUnit = DEFAULT_SPEED_UNIT,
  showThreads = false,
  compact = false,
  colorScales,
}: {
  mbps: number;
  maxMbps: number;
  direction?: "download" | "upload";
  threads?: number;
  speedUnit?: SpeedUnit;
  showThreads?: boolean;
  compact?: boolean;
  colorScales?: ResolvedColorScales;
}) {
  const label = formatSpeedNumber(mbps, speedUnit);
  const pct =
    maxMbps > 0 ? Math.max(8, Math.min(100, Math.round((mbps / maxMbps) * 100))) : 50;
  const isPeak = maxMbps > 0 && mbps >= maxMbps * 0.995 && mbps > 0;
  const scales = effectiveScales(colorScales);
  const cell = getSpeedCell(scales, mbps);
  const fillStyle =
    direction === "upload"
      ? {
          width: `${pct}%`,
          background: cell.bar,
        }
      : {
          width: `${pct}%`,
          background: cell.bar,
        };

  return (
    <div
      className={`inline-flex flex-col gap-1 tabular-nums ${
        compact ? "min-w-[78px]" : "min-w-[96px]"
      }`}
    >
      <div className="flex items-center gap-1 leading-none">
        {isPeak && (
          <span
            aria-hidden="true"
            className="h-1.5 w-1.5 shrink-0 rounded-full"
            style={{ backgroundColor: cell.barTop }}
          />
        )}
        <span
          className="rounded px-1.5 py-0.5 text-[12px] font-semibold"
          style={{
            backgroundColor: cell.bg,
            color: cell.fg,
          }}
        >
          {label}
          <span className="ml-0.5 text-[10px] font-medium opacity-80">
            {speedUnit}
          </span>
        </span>
        {showThreads && (threads ?? 0) > 1 && (
          <span className="rounded-md border border-[var(--line)] bg-[var(--surface-2)] px-1.5 py-px font-mono text-[10px] font-semibold text-[var(--muted)]">
            {threads}T
          </span>
        )}
      </div>
      <span className="h-1 w-full overflow-hidden rounded-full bg-[var(--surface-3)]/70">
        <span
          className="block h-full rounded-full transition-[width] duration-300"
          style={fillStyle}
        />
      </span>
    </div>
  );
}

function isTopologyAttributionItem(m: Measurement): boolean {
  return (
    m.item_id === "topology.exit_ip" ||
    m.item_id === "topology.node_entry" ||
    m.item_id === "topology.exit_v4" ||
    m.item_id === "topology.exit_v6"
  );
}

interface ParsedNetworkDisplay {
  flagCode: string | null;
  region: string;
  asn: string;
  cidr: string;
  extraCount: number;
  org: string;
}

function parseNetworkDisplay(m: Measurement): ParsedNetworkDisplay | null {
  const lang = getLang();
  const extraCount =
    m.item_id === "topology.node_entry" && (m.entrances?.length ?? 0) > 1
      ? (m.entrances?.length ?? 1) - 1
      : 0;
  const net: NetworkInfo | null | undefined =
    m.item_id === "topology.node_entry" && m.entrances?.length
      ? m.entrances[0]
      : m.network;

  if (net && (net.country || net.region || net.region_en || net.asn || net.ip)) {
    const flagCode = parseFlagCode(net.country || net.flag);
    const region =
      (lang === "en" ? net.region_en || net.region : net.region) ||
      net.country ||
      "";
    const asn = net.asn && net.asn > 0 ? `AS${net.asn}` : "";
    const cidr = net.ip || "";
    const org = net.organization || "";
    return { flagCode, region, asn, cidr, extraCount, org };
  }

  const raw = (m.text || "").trim();
  if (!raw) return null;
  const parts = raw
    .split(/\s*[·•]\s*/)
    .map((p) => p.trim())
    .filter(Boolean);
  if (parts.length === 0) return null;

  let region = "";
  let asn = "";
  let cidr = "";
  for (const part of parts) {
    if (!asn && /^AS\d+$/i.test(part)) {
      asn = part.toUpperCase();
    } else if (
      !cidr &&
      (/^(\d{1,3}\.){3}\d{1,3}(\/\d{1,2})?$/.test(part) ||
        /^[0-9a-f:]+:[0-9a-f:]*(\/\d{1,3})?$/i.test(part))
    ) {
      cidr = part;
    } else if (!region) {
      region = part;
    }
  }
  if (!region && !asn && !cidr) return null;
  return { flagCode: null, region, asn, cidr, extraCount, org: "" };
}

function NetworkAttributionCell({
  measurement,
  compact = false,
  titleText,
}: {
  measurement: Measurement;
  compact?: boolean;
  titleText?: string;
}) {
  const parsed = parseNetworkDisplay(measurement);
  if (!parsed) {
    return (
      <span
        title={titleText}
        className="inline-flex items-center gap-1 text-[12px] font-medium text-[var(--ink)]"
      >
        <FlagText text={measurement.text || ""} size={compact ? "xs" : "sm"} />
      </span>
    );
  }

  const tooltip = [
    titleText,
    parsed.org,
    parsed.cidr && parsed.asn ? `${parsed.asn} · ${parsed.cidr}` : "",
  ]
    .filter(Boolean)
    .join(" · ");

  return (
    <span
      title={tooltip || undefined}
      className={`inline-flex max-w-full items-center gap-1.5 leading-tight ${
        compact ? "text-[11px]" : "text-[12px]"
      }`}
    >
      {parsed.flagCode && (
        <FlagSprite code={parsed.flagCode} size={compact ? "xs" : "sm"} />
      )}
      {parsed.region && (
        <span className="truncate font-medium text-[var(--ink)]">
          <FlagText text={parsed.region} size={compact ? "xs" : "sm"} />
        </span>
      )}
      {parsed.asn && (
        <span className="shrink-0 rounded border border-[var(--line)] bg-[var(--surface-2)]/85 px-1.5 py-px font-mono text-[10.5px] font-medium text-[var(--ink-2)] tabular-nums">
          {parsed.asn}
        </span>
      )}
      {parsed.cidr && !compact && (
        <span className="shrink-0 font-mono text-[11px] text-[var(--muted)] tabular-nums">
          {parsed.cidr}
        </span>
      )}
      {parsed.extraCount > 0 && (
        <span className="shrink-0 rounded-md bg-[var(--brand-soft)] px-1.5 py-px font-mono text-[10px] font-semibold text-[var(--brand-ink)] tabular-nums">
          +{parsed.extraCount}
        </span>
      )}
    </span>
  );
}

export function MetricCellView({
  measurement,
  peaks,
  speedUnit = DEFAULT_SPEED_UNIT,
  compact = false,
  colorScales,
}: {
  measurement?: Measurement | null;
  peaks?: ColumnPeaks;
  speedUnit?: SpeedUnit;
  compact?: boolean;
  colorScales?: ResolvedColorScales;
}) {
  const cell = formatMetricCell(measurement, { speedUnit, colorScales });
  const titleText = cell.sub || readableReason(measurement) || undefined;

  if (
    measurement &&
    measurement.status === "success" &&
    isTopologyAttributionItem(measurement)
  ) {
    return (
      <NetworkAttributionCell
        measurement={measurement}
        compact={compact}
        titleText={titleText}
      />
    );
  }

  if (
    measurement &&
    measurement.has_value &&
    measurement.unit === "ms" &&
    measurement.status === "success"
  ) {
    return (
      <div title={titleText} className="inline-flex items-center">
        <LatencyBadge
          ms={measurement.value}
          compact={compact}
          colorScales={colorScales}
        />
      </div>
    );
  }

  if (measurement && isPacketLossMeasurement(measurement)) {
    return (
      <div title={titleText} className="inline-flex items-center">
        <LossBadge
          pct={measurement.value}
          compact={compact}
          colorScales={colorScales}
        />
      </div>
    );
  }

  if (
    measurement &&
    measurement.has_value &&
    measurement.status === "success" &&
    (measurement.unit === "Mbps" || measurement.unit === "B/s")
  ) {
    const mbps = measurementMbps(measurement);
    if (mbps !== null) {
      const isUp = isUploadMeasurement(measurement);
      const maxRef = isUp
        ? peaks?.maxUploadMbps || mbps
        : peaks?.maxDownloadMbps || mbps;
      return (
        <div title={titleText} className="inline-flex items-center">
          <BandwidthBar
            mbps={mbps}
            maxMbps={maxRef}
            direction={isUp ? "upload" : "download"}
            threads={measurement.threads}
            speedUnit={speedUnit}
            compact={compact}
            colorScales={colorScales}
          />
        </div>
      );
    }
  }

  if (
    measurement &&
    (measurement.kind === "service" ||
      measurement.nat_type ||
      measurement.ip_quality ||
      measurement.item_id === "network.ip_risk")
  ) {
    return (
      <ServiceMetricBadge
        measurement={measurement}
        compact={compact}
        colorScales={colorScales}
        titleText={titleText}
      />
    );
  }

  return (
    <span
      title={titleText}
      className={`inline-flex items-center gap-1 text-[12px] font-medium tabular-nums ${TONE_TEXT[cell.tone]}`}
    >
      <FlagText text={cell.text} size={compact ? "xs" : "sm"} />
      {cell.badge && (
        <span
          className={`rounded px-1 py-px font-mono text-[10px] font-semibold ${
            cell.badgeTone === "warn"
              ? "bg-[var(--warn-soft)] text-[var(--warn)]"
              : "bg-[var(--surface-2)] text-[var(--muted)]"
          }`}
        >
          {cell.badge}
        </span>
      )}
    </span>
  );
}
