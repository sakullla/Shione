import React from "react";
import { formatMetricCell, readableReason, type Tone } from "@/lib/format";
import type { Measurement } from "@/types/api";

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

const TONE_SOFT_BG: Record<Tone, string> = {
  ok: "bg-[var(--ok-soft)] text-[var(--ok)]",
  warn: "bg-[var(--warn-soft)] text-[var(--warn)]",
  bad: "bg-[var(--bad-soft)] text-[var(--bad)]",
  info: "bg-[var(--info-soft)] text-[var(--info)]",
  neutral: "bg-[var(--surface-2)] text-[var(--muted)]",
};

export function LatencyBadge({
  ms,
  compact = false,
}: {
  ms: number;
  compact?: boolean;
}) {
  const v = Math.round(ms);
  const tone: Tone = v <= 150 ? "ok" : v <= 350 ? "warn" : "bad";
  // Visual fill: faster nodes get a fuller bar, or proportional scale clamped 12%-100%
  const ratio = Math.max(12, Math.min(100, Math.round((v / 500) * 100)));
  const barColor =
    tone === "ok"
      ? "bg-[var(--ok)]"
      : tone === "warn"
        ? "bg-[var(--warn)]"
        : "bg-[var(--bad)]";

  return (
    <div
      className={`inline-flex flex-col gap-1 tabular-nums ${
        compact ? "min-w-[54px]" : "min-w-[66px]"
      }`}
    >
      <span className={`font-semibold leading-none ${TONE_TEXT[tone]}`}>
        {v} ms
      </span>
      <span className="h-1 w-full overflow-hidden rounded-full bg-[var(--surface-3)]/80">
        <span
          className={`block h-full rounded-full ${barColor}`}
          style={{ width: `${ratio}%` }}
        />
      </span>
    </div>
  );
}

export function BandwidthBar({
  mbps,
  maxMbps,
  direction = "download",
  threads,
  compact = false,
}: {
  mbps: number;
  maxMbps: number;
  direction?: "download" | "upload";
  threads?: number;
  compact?: boolean;
}) {
  const label = mbps >= 100 ? mbps.toFixed(0) : mbps.toFixed(1);
  const pct =
    maxMbps > 0 ? Math.max(8, Math.min(100, Math.round((mbps / maxMbps) * 100))) : 50;
  const isPeak = maxMbps > 0 && mbps >= maxMbps * 0.995 && mbps > 0;
  const tone: Tone = mbps >= 50 ? "ok" : mbps >= 10 ? "info" : "warn";
  const fillStyle =
    direction === "upload"
      ? {
          width: `${pct}%`,
          background: "linear-gradient(90deg, var(--ok), var(--brand-2))",
        }
      : {
          width: `${pct}%`,
          background: "linear-gradient(90deg, var(--brand), var(--brand-2))",
        };

  return (
    <div
      className={`inline-flex flex-col gap-1 tabular-nums ${
        compact ? "min-w-[74px]" : "min-w-[92px]"
      }`}
    >
      <div className="flex items-center gap-1 leading-none">
        <span
          className={`font-semibold ${
            isPeak ? "text-[var(--brand-ink)]" : TONE_TEXT[tone]
          }`}
        >
          {label} Mbps
        </span>
        {threads && threads > 1 && (
          <span className="rounded bg-[var(--surface-2)] px-1 py-0.5 font-mono text-[9px] font-semibold text-[var(--muted)]">
            {threads}T
          </span>
        )}
      </div>
      <span className="h-1.5 w-full overflow-hidden rounded-full bg-[var(--surface-3)]/80">
        <span className="block h-full rounded-full transition-all" style={fillStyle} />
      </span>
    </div>
  );
}

export function MetricCellView({
  measurement,
  peaks,
  compact = false,
}: {
  measurement?: Measurement | null;
  peaks?: ColumnPeaks;
  compact?: boolean;
}) {
  const cell = formatMetricCell(measurement);
  const titleText = cell.sub || readableReason(measurement) || undefined;

  // Latency with visual 4px capsule bar
  if (
    measurement &&
    measurement.has_value &&
    measurement.unit === "ms" &&
    measurement.status === "success"
  ) {
    return (
      <div title={titleText} className="inline-flex items-center">
        <LatencyBadge ms={measurement.value} compact={compact} />
      </div>
    );
  }

  // Bandwidth download / upload with relative speed bar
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
            compact={compact}
          />
        </div>
      );
    }
  }

  // Service unlock / IP risk / STUN NAT: borderless soft semantic micro-block + status dot
  if (
    measurement &&
    (measurement.kind === "service" ||
      measurement.nat_type ||
      measurement.ip_quality ||
      measurement.item_id === "network.ip_risk")
  ) {
    return (
      <span
        title={titleText}
        className={`inline-flex items-center gap-1.5 rounded-md px-2 py-0.5 text-[11px] font-medium leading-snug ${TONE_SOFT_BG[cell.tone]}`}
      >
        <span className={`h-1.5 w-1.5 shrink-0 rounded-full ${TONE_DOT[cell.tone]}`} />
        <span className="truncate">{cell.text}</span>
        {cell.badge && (
          <span
            className={`rounded px-1 py-0.5 font-mono text-[9px] font-semibold ${
              cell.badgeTone === "warn"
                ? "bg-[var(--warn-soft)] text-[var(--warn)]"
                : "bg-[var(--surface)]/70 text-[var(--muted)]"
            }`}
          >
            {cell.badge}
          </span>
        )}
      </span>
    );
  }

  // Fallback for text, errors, skipped, percentage, topology, etc.
  return (
    <span
      title={titleText}
      className={`inline-flex items-center gap-1 font-medium tabular-nums ${TONE_TEXT[cell.tone]}`}
    >
      <span>{cell.text}</span>
      {cell.badge && (
        <span
          className={`rounded px-1 py-0.5 font-mono text-[10px] font-semibold ${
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
