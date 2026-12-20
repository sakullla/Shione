import { ReportASN } from "./ReportASN";
import { DiagnosticReport } from "./DiagnosticReport";
import React, { useEffect, useMemo, useState } from "react";
import {
  AlertTriangle,
  ArrowRight,
  Check,
  ChevronLeft,
  ChevronRight,
  Copy,
  Globe,
  ShieldCheck,
  Sparkles,
} from "lucide-react";
import { t } from "@/i18n";
import { FlagSprite, FlagText } from "@/components/FlagText";
import { Badge, Drawer, SegmentedControl } from "@/components/ui";
import {
  LatencyBadge,
  LossBadge,
  ServiceMetricBadge,
  SpeedHeatBadge,
} from "@/components/NodeMetricBadges";
import { SpeedChart } from "@/components/SpeedChart";
import type { ResolvedColorScales } from "@/lib/colorScales";
import {
  bandwidthStopNote,
  copyText,
  failureOwnerLabel,
  formatBytes,
  formatIPType,
  formatMetricCell,
  isPacketLossMeasurement,
  readableReason,
} from "@/lib/format";
import { parseFlagCode } from "@/lib/flags";
import {
  findNodeBandwidthMeasurements,
  formatNetworkSummary,
  type NormalizedReportRow,
} from "@/lib/reportMetrics";
import {
  DEFAULT_SPEED_UNIT,
  extractPeakSpeedMbps,
  formatSpeed,
  formatSpeedDelta,
  rawValueToMbps,
  type SpeedUnit,
} from "@/lib/speedUnit";
import type { Measurement, NetworkInfo } from "@/types/api";

export interface NodeDiagnosticDrawerProps {
  diagnosticAction?: React.ReactNode;
  reviewDiagnostic?: boolean;
  privateView?: boolean;
  bgpGroup?: string;
  open: boolean;
  onClose: () => void;
  row: NormalizedReportRow<Measurement, NetworkInfo> | null;
  selectedItems: string[];
  itemLabels: Map<string, string>;
  lang?: "zh" | "en" | string;
  backends?: string[];
  backendNames?: Record<string, string>;
  activeBackend?: string;
  onSelectBackend?: (backendId: string) => void;
  speedUnit?: SpeedUnit;
  onSpeedUnitChange?: (unit: SpeedUnit) => void;
  colorScales?: ResolvedColorScales;
  /** Optional 0-based index & navigation callbacks for rapid node-to-node inspection. */
  nodeIndex?: number;
  totalNodes?: number;
  onPrevNode?: () => void;
  onNextNode?: () => void;
}

export function NodeDiagnosticDrawer({
  diagnosticAction,
  reviewDiagnostic,
  privateView = false,
  bgpGroup,
  open,
  onClose,
  row,
  selectedItems,
  itemLabels,
  lang = "zh",
  backends = [],
  backendNames,
  activeBackend = "",
  onSelectBackend,
  speedUnit = DEFAULT_SPEED_UNIT,
  onSpeedUnitChange,
  colorScales,
  nodeIndex,
  totalNodes,
  onPrevNode,
  onNextNode,
}: NodeDiagnosticDrawerProps) {
  const [copiedName, setCopiedName] = useState(false);

  useEffect(() => {
    setCopiedName(false);
  }, [row?.nodeId]);

  // Keyboard Up/Down navigation between nodes while drawer is open
  useEffect(() => {
    if (!open || (!onPrevNode && !onNextNode)) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey) return;
      const target = e.target as HTMLElement | null;
      if (
        target &&
        (target.tagName === "INPUT" ||
          target.tagName === "TEXTAREA" ||
          target.tagName === "SELECT" ||
          target.isContentEditable)
      ) {
        return;
      }
      if (e.key === "ArrowUp" && onPrevNode) {
        e.preventDefault();
        onPrevNode();
      } else if (e.key === "ArrowDown" && onNextNode) {
        e.preventDefault();
        onNextNode();
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [open, onPrevNode, onNextNode]);

  const showNodePager =
    typeof nodeIndex === "number" &&
    typeof totalNodes === "number" &&
    totalNodes > 1 &&
    (Boolean(onPrevNode) || Boolean(onNextNode));
  const { download: downloadMeas, upload: uploadMeas } = useMemo(
    () =>
      row
        ? findNodeBandwidthMeasurements(row.measurements)
        : { download: null, upload: null },
    [row]
  );

  // Extract first IP quality measurement if present for top risk overview
  const ipQualityMeas = useMemo(() => {
    if (!row) return null;
    for (const m of row.measurements.values()) {
      if (m.ip_quality) return m;
    }
    return null;
  }, [row]);

  // Extract streaming & AI unlock items (including queued/in-progress) for a single unified top badge matrix
  const unlockItems = useMemo(() => {
    if (!row) return [];
    const list: { id: string; label: string; m?: Measurement }[] = [];
    for (const id of selectedItems) {
      const m = row.measurements.get(id);
      if (m?.kind === "service" || id.startsWith("service.")) {
        list.push({ id, label: itemLabels.get(id) || id, m });
      }
    }
    return list;
  }, [row, selectedItems, itemLabels]);

  const entrySummary = row?.entrances?.[0]
    ? formatNetworkSummary(row.entrances[0], lang)
    : null;
  const exitSummary = row?.exitNetwork
    ? formatNetworkSummary(row.exitNetwork, lang)
    : null;

  const route = row?.measurements.get("diagnostics.route");
  const hasRoute = Boolean(route?.diagnostic);
  const partialRoute = route?.status === "partial" || (route?.status === "success" && !row?.healthy && hasRoute);

  // Deduplicate items already presented in dedicated top sections (route report, IP risk profile, unlock matrix)
  const unlockIdSet = useMemo(() => new Set(unlockItems.map((u) => u.id)), [unlockItems]);
  const detailItems = useMemo(
    () =>
      selectedItems.filter((id) => {
        if (hasRoute && id === "diagnostics.route") return false;
        if (ipQualityMeas && id === ipQualityMeas.item_id) return false;
        if (unlockIdSet.has(id)) return false;
        return true;
      }),
    [selectedItems, hasRoute, ipQualityMeas, unlockIdSet]
  );

  const unlockIssueNotes = useMemo(() => {
    const notes: { id: string; label: string; owner: string; reason: string; raw?: string }[] = [];
    for (const { id, label, m } of unlockItems) {
      if (!m) continue;
      const reason = readableReason(m);
      const owner = failureOwnerLabel(m.failure_owner);
      const raw = m.message && m.message !== reason ? m.message : undefined;
      if (reason || owner || raw) {
        notes.push({ id, label, owner, reason, raw });
      }
    }
    return notes;
  }, [unlockItems]);
  const statusTone = !row
    ? "neutral"
    : row.queued || (row.inProgress && !row.hasFailure)
      ? "info"
      : partialRoute ? "warn" : row.healthy
        ? "ok"
        : "bad";

  const statusText = !row
    ? ""
    : row.queued
      ? t("排队中")
      : row.inProgress && !row.hasFailure
        ? t("检测中")
        : partialRoute ? t("部分完成") : row.healthy
          ? hasRoute ? t("观测完成") : t("正常")
          : t("存在异常");

  return (
    <Drawer
      open={open && Boolean(row)}
      onClose={onClose}
      size="lg"
      ariaLabel={row?.name || t("节点诊断详情")}
      title={
        row ? (
          <div className="flex flex-col gap-1.5">
            <div className="flex items-start justify-between gap-2">
              <div className="flex min-w-0 items-center gap-1.5">
                <span className="break-words text-[15px] font-semibold text-[var(--ink)]">
                  <FlagText text={row.name} size="md" />
                </span>
                <button
                  type="button"
                  onClick={async () => {
                    const ok = await copyText(row.name);
                    if (ok) {
                      setCopiedName(true);
                      window.setTimeout(() => setCopiedName(false), 1500);
                    }
                  }}
                  title={copiedName ? t("已复制节点名") : t("复制节点名")}
                  aria-label={t("复制节点名")}
                  className="btn-ghost inline-flex h-6 w-6 shrink-0 items-center justify-center rounded-md text-[var(--muted)] hover:text-[var(--ink)]"
                >
                  {copiedName ? (
                    <Check className="h-3.5 w-3.5 text-[var(--ok)]" />
                  ) : (
                    <Copy className="h-3.5 w-3.5" />
                  )}
                </button>
              </div>
              {showNodePager && (
                <div className="flex shrink-0 items-center gap-1 rounded-lg border border-[var(--line)] bg-[var(--surface-2)]/70 p-0.5 text-[11px] font-mono tabular-nums text-[var(--muted)]">
                  <button
                    type="button"
                    disabled={!onPrevNode}
                    onClick={onPrevNode}
                    title={`${t("上一个节点")} (↑)`}
                    aria-label={t("上一个节点")}
                    className="inline-flex h-6 w-6 items-center justify-center rounded-md transition-colors hover:bg-[var(--surface)] hover:text-[var(--ink)] disabled:opacity-35"
                  >
                    <ChevronLeft className="h-3.5 w-3.5" />
                  </button>
                  <span className="px-1 text-[10.5px] font-semibold text-[var(--ink-2)]">
                    {(nodeIndex ?? 0) + 1}/{totalNodes}
                  </span>
                  <button
                    type="button"
                    disabled={!onNextNode}
                    onClick={onNextNode}
                    title={`${t("下一个节点")} (↓)`}
                    aria-label={t("下一个节点")}
                    className="inline-flex h-6 w-6 items-center justify-center rounded-md transition-colors hover:bg-[var(--surface)] hover:text-[var(--ink)] disabled:opacity-35"
                  >
                    <ChevronRight className="h-3.5 w-3.5" />
                  </button>
                </div>
              )}
            </div>
            <div className="flex flex-wrap items-center gap-2 text-xs">
              <Badge tone={statusTone}>{statusText}</Badge>
              {row.protocol && (
                <span className="font-mono text-[11px] font-medium uppercase text-[var(--muted)]">
                  {row.protocol}
                </span>
              )}
              {Number.isFinite(row.minLatency) && (
                <LatencyBadge
                  ms={row.minLatency}
                  compact
                  colorScales={colorScales}
                />
              )}
              {!Number.isFinite(row.minLatency) && row.maxDownload > 0 && (
                <SpeedHeatBadge
                  mbps={row.maxDownload}
                  speedUnit={speedUnit}
                  compact
                  colorScales={colorScales}
                />
              )}
            </div>
          </div>
        ) : (
          ""
        )
      }
    >
      {row && (
        <div className="space-y-4">
          {/* Quick multi-backend switcher & speed unit control inside drawer body */}
          {((backends.length > 1 && onSelectBackend) ||
            (onSpeedUnitChange && (downloadMeas || uploadMeas))) && (
            <div className="flex flex-wrap items-center justify-between gap-2">
              {backends.length > 1 && onSelectBackend ? (
                <div className="max-w-full overflow-x-auto">
                  <SegmentedControl<string>
                    size="sm"
                    ariaLabel={t("切换测速后端")}
                    value={activeBackend}
                    onChange={onSelectBackend}
                    options={backends.map((bid) => ({
                      value: bid,
                      label: backendNames?.[bid] || bid,
                    }))}
                  />
                </div>
              ) : (
                <span className="text-xs font-medium text-[var(--muted)]">
                  {activeBackend && backends.length > 1
                    ? backendNames?.[activeBackend] || activeBackend
                    : t("速度单位")}
                </span>
              )}
              {onSpeedUnitChange && (downloadMeas || uploadMeas) && (
                <SegmentedControl<SpeedUnit>
                  size="sm"
                  ariaLabel={t("速度单位")}
                  value={speedUnit}
                  onChange={onSpeedUnitChange}
                  options={[
                    { value: "MB/s", label: "MB/s" },
                    { value: "Mbps", label: "Mbps" },
                  ]}
                />
              )}
            </div>
          )}

          {reviewDiagnostic && diagnosticAction}
          <DiagnosticReport
            group={bgpGroup}
            measurements={Array.from(row.measurements.values())}
            privateView={privateView}
            backend={backendNames?.[activeBackend] || activeBackend}
            nodeName={row.name}
            layout="drawer"
          />
          {/* Entry -> Exit Network Attribution Card */}
          {(row.entrances.some(net => formatNetworkSummary(net, lang).label !== "—") || (exitSummary && exitSummary.label !== "—")) && (
            <div className="rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/40 p-3.5 sm:p-4">
              <div className="mb-2 flex items-center gap-1.5 text-[11px] font-semibold uppercase tracking-wide text-[var(--muted)]">
                <Globe className="h-3.5 w-3.5 text-[var(--brand)]" />
                <span>{t("入口与出口归属")}</span>
              </div>
              <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-[1fr_auto_1fr] sm:items-center">
                <div className="rounded-lg border border-[var(--line)] bg-[var(--surface)] p-2.5">
                  <div className="text-[10px] font-medium uppercase tracking-wide text-[var(--muted)]">
                    {t("入口归属")}
                  </div>
                  {row.entrances.length > 0 ? (
                    <div className="mt-1 space-y-1">
                      {row.entrances.map((ent, idx) => {
                        const info = formatNetworkSummary(ent, lang);
                        const flagCode = parseFlagCode(ent.country || info.flag);
                        return (
                          <div key={idx} className="text-xs leading-snug text-[var(--ink)]">
                            <div className="inline-flex items-center gap-1.5 font-medium">
                              {flagCode && <FlagSprite code={flagCode} size="sm" />}
                              <span>
                                <FlagText text={info.region || info.label} size="sm" />
                              </span>
                            </div>
                            <div className="mt-0.5 flex flex-wrap items-center gap-x-1.5 font-mono text-[11px] text-[var(--muted)]">
                              {info.ip && <span>{info.ip}</span>}
                              {info.asn && <ReportASN key={JSON.stringify([bgpGroup,row.nodeId,activeBackend,info.asn])} asn={info.asn} group={bgpGroup} />}
                              {info.organization && (
                                <span className="font-sans">{info.organization}</span>
                              )}
                            </div>
                          </div>
                        );
                      })}
                    </div>
                  ) : (
                    <div className="mt-1 text-xs text-[var(--muted)]">
                      {t("直连 / 未解析入口")}
                    </div>
                  )}
                </div>

                <div className="hidden items-center justify-center text-[var(--muted)] sm:flex">
                  <ArrowRight className="h-4 w-4" />
                </div>

                <div className="rounded-lg border border-[var(--line)] bg-[var(--surface)] p-2.5">
                  <div className="text-[10px] font-medium uppercase tracking-wide text-[var(--muted)]">
                    {t("出口归属")}
                  </div>
                  {exitSummary ? (
                    <div className="mt-1 text-xs leading-snug text-[var(--ink)]">
                      <div className="inline-flex items-center gap-1.5 font-medium">
                        {parseFlagCode(row.exitNetwork?.country || exitSummary.flag) && (
                          <FlagSprite
                            code={row.exitNetwork?.country || exitSummary.flag}
                            size="sm"
                          />
                        )}
                        <span>
                          <FlagText text={exitSummary.region || exitSummary.label} size="sm" />
                        </span>
                      </div>
                      <div className="mt-0.5 flex flex-wrap items-center gap-x-1.5 font-mono text-[11px] text-[var(--muted)]">
                        {exitSummary.ip && <span>{exitSummary.ip}</span>}
                        {exitSummary.asn && <ReportASN key={JSON.stringify([bgpGroup,row.nodeId,activeBackend,exitSummary.asn])} asn={exitSummary.asn} group={bgpGroup} />}
                        {exitSummary.organization && (
                          <span className="font-sans">{exitSummary.organization}</span>
                        )}
                      </div>
                    </div>
                  ) : (
                    <div className="mt-1 text-xs text-[var(--muted)]">
                      {entrySummary ? "—" : t("未解析出口")}
                    </div>
                  )}
                </div>
              </div>
            </div>
          )}

          {/* Interactive SVG Speed Sampling Chart */}
          <SpeedChart
            download={downloadMeas}
            upload={uploadMeas}
            speedUnit={speedUnit}
            onSpeedUnitChange={onSpeedUnitChange}
            colorScales={colorScales}
          />

          {/* IP Risk Quick Profile Card (single authoritative risk section) */}
          {ipQualityMeas?.ip_quality && (() => {
            const iqReason = readableReason(ipQualityMeas);
            const iqOwner = failureOwnerLabel(ipQualityMeas.failure_owner);
            const iqRaw =
              ipQualityMeas.message && ipQualityMeas.message !== iqReason
                ? ipQualityMeas.message
                : "";
            return (
              <div className="rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/35 p-3.5 sm:p-4">
                <div className="mb-2.5 flex items-center justify-between gap-2 text-[11px] font-semibold uppercase tracking-wide text-[var(--muted)]">
                  <span className="inline-flex items-center gap-1.5">
                    <ShieldCheck className="h-3.5 w-3.5 text-[var(--brand)]" />
                    <span>{t("IP 风险画像")}</span>
                  </span>
                  <ServiceMetricBadge
                    measurement={ipQualityMeas}
                    compact
                    colorScales={colorScales}
                  />
                </div>
                <div className="flex flex-wrap gap-1.5">
                  {typeof ipQualityMeas.ip_quality.score === "number" && (
                    <Badge tone={formatMetricCell(ipQualityMeas).tone}>
                      {t("风险分")} {Math.round(ipQualityMeas.ip_quality.score)}/100
                    </Badge>
                  )}
                  {ipQualityMeas.ip_quality.ip_type && (
                    <Badge tone="neutral">
                      {formatIPType(ipQualityMeas.ip_quality.ip_type)}
                    </Badge>
                  )}
                  {ipQualityMeas.ip_quality.native === true && (
                    <Badge tone="ok">{t("原生 IP")}</Badge>
                  )}
                  {ipQualityMeas.ip_quality.native === false && (
                    <Badge tone="warn">{t("广播 IP")}</Badge>
                  )}
                  {ipQualityMeas.ip_quality.proxy && <Badge tone="warn">Proxy</Badge>}
                  {ipQualityMeas.ip_quality.vpn && <Badge tone="warn">VPN</Badge>}
                  {ipQualityMeas.ip_quality.tor && <Badge tone="bad">Tor</Badge>}
                  {(ipQualityMeas.ip_quality.tags || []).slice(0, 6).map((tag) => (
                    <Badge key={tag} tone="neutral">
                      {tag}
                    </Badge>
                  ))}
                </div>
                {iqOwner && (
                  <div className="mt-2 inline-flex items-center gap-1 text-[11px] font-medium text-[var(--warn)]">
                    <AlertTriangle className="h-3 w-3" />
                    {iqOwner}
                  </div>
                )}
                {iqReason && (
                  <p className="mt-1.5 text-xs leading-relaxed text-[var(--ink-2)]">
                    {iqReason}
                  </p>
                )}
                {iqRaw && (
                  <details className="mt-2">
                    <summary className="cursor-pointer text-[11px] font-medium text-[var(--muted)] hover:text-[var(--ink-2)]">
                      {t("原始技术详情")}
                    </summary>
                    <pre className="mt-1.5 overflow-x-auto rounded-lg border border-[var(--line)] bg-[var(--surface)] p-2.5 font-mono text-[11px] leading-relaxed text-[var(--ink-2)]">
                      {iqRaw}
                    </pre>
                  </details>
                )}
              </div>
            );
          })()}

          {/* Streaming & AI Unlock Matrix Card (single authoritative unlock section using colorScales.chrome) */}
          {unlockItems.length > 0 && (
            <div className="rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/35 p-3.5 sm:p-4">
              <div className="mb-2.5 flex items-center justify-between gap-2 text-[11px] font-semibold uppercase tracking-wide text-[var(--muted)]">
                <span className="inline-flex items-center gap-1.5">
                  <Sparkles className="h-3.5 w-3.5 text-[var(--brand)]" />
                  <span>{t("流媒体与 AI 解锁")}</span>
                </span>
                <span className="font-mono tabular-nums">
                  {row.unlockCount}/{unlockItems.length}
                </span>
              </div>
              <div className="flex flex-wrap gap-1.5">
                {unlockItems.map(({ id, label, m }) =>
                  !m && (row.queued || row.inProgress) ? (
                    <Badge key={id} tone="info">
                      <span className="font-semibold">{label}</span>
                      <span className="opacity-80">
                        · {row.queued ? t("排队中") : t("检测中")}
                      </span>
                    </Badge>
                  ) : (
                    <ServiceMetricBadge
                      key={id}
                      label={label}
                      measurement={m}
                      compact
                      colorScales={colorScales}
                    />
                  )
                )}
              </div>
              {unlockIssueNotes.length > 0 && (
                <div className="mt-2.5 space-y-1.5 border-t border-[var(--line)] pt-2.5 text-xs">
                  {unlockIssueNotes.map((note) => (
                    <div key={note.id} className="space-y-1">
                      <div className="flex flex-wrap items-baseline gap-x-1.5 gap-y-0.5 text-[var(--ink-2)]">
                        <span className="font-semibold text-[var(--ink)]">
                          {note.label}
                        </span>
                        {note.owner && (
                          <span className="inline-flex items-center gap-1 text-[11px] font-medium text-[var(--warn)]">
                            <AlertTriangle className="h-3 w-3" />
                            {note.owner}
                          </span>
                        )}
                        {note.reason && <span>{note.reason}</span>}
                      </div>
                      {note.raw && (
                        <details>
                          <summary className="cursor-pointer text-[11px] font-medium text-[var(--muted)] hover:text-[var(--ink-2)]">
                            {t("原始技术详情")}
                          </summary>
                          <pre className="mt-1 overflow-x-auto rounded-lg border border-[var(--line)] bg-[var(--surface)] p-2 font-mono text-[11px] leading-relaxed text-[var(--ink-2)]">
                            {note.raw}
                          </pre>
                        </details>
                      )}
                    </div>
                  ))}
                </div>
              )}
            </div>
          )}

          {/* Per-Item Diagnostic List */}
          {detailItems.length > 0 && <div className="space-y-2.5">
            <div className="text-[11px] font-semibold uppercase tracking-wide text-[var(--muted)]">
              {t("检测明细")} ({detailItems.length})
            </div>

            {detailItems.map((itemId) => {
              const m = row.measurements.get(itemId);
              if (!m && (row.queued || row.inProgress)) {
                return (
                  <div
                    key={itemId}
                    className="rounded-xl border border-[var(--line)] bg-[var(--surface)] px-3.5 py-3"
                  >
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-xs font-semibold text-[var(--ink)]">
                        {itemLabels.get(itemId) || itemId}
                      </span>
                      <Badge tone="info">
                        {row.queued ? t("排队中") : t("检测中")}
                      </Badge>
                    </div>
                  </div>
                );
              }
              const cell = itemId === "diagnostics.route" && !m?.diagnostic && m?.status === "success"
                ? { text: t("未收到该段结果"), tone: "neutral" as const, hint: "" }
                : formatMetricCell(m, { speedUnit, colorScales });
              const reason = readableReason(m);
              const owner = failureOwnerLabel(m?.failure_owner);
              const iq = m?.ip_quality;
              const bwPeak = extractPeakSpeedMbps(m);
              const bwMin =
                m?.stats &&
                typeof m.stats.min === "number" &&
                Number.isFinite(m.stats.min) &&
                m.stats.min >= 0 &&
                (m.stats.min > 0 || (m.samples?.length || 0) > 0)
                  ? rawValueToMbps(m.stats.min, m.unit)
                  : null;
              const bwDuration =
                m?.samples && m.samples.length > 0
                  ? (() => {
                      const last = m.samples[m.samples.length - 1];
                      if (last && Number.isFinite(last.offset) && last.offset >= 1_000_000) {
                        return Number((last.offset / 1_000_000_000).toFixed(1));
                      }
                      if (last && Number.isFinite(last.offset) && last.offset > 0) {
                        return Number(last.offset.toFixed(1));
                      }
                      return m.samples.length;
                    })()
                  : null;
              return (
                <div
                  key={itemId}
                  className="rounded-xl border border-[var(--line)] bg-[var(--surface)] px-3.5 py-3"
                >
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-xs font-semibold text-[var(--ink)]">
                      {itemLabels.get(itemId) || itemId}
                    </span>
                    <div className="flex items-center gap-1.5">
                      {cell.badge && (
                        <Badge tone={cell.badgeTone || "neutral"}>
                          {cell.badge}
                        </Badge>
                      )}
                      {m &&
                      m.has_value &&
                      m.status === "success" &&
                      m.unit === "ms" ? (
                        <LatencyBadge
                          ms={m.value}
                          compact
                          colorScales={colorScales}
                        />
                      ) : m && isPacketLossMeasurement(m) ? (
                        <LossBadge
                          pct={m.value}
                          compact
                          colorScales={colorScales}
                        />
                      ) : m &&
                        m.has_value &&
                        m.status === "success" &&
                        (m.unit === "Mbps" || m.unit === "B/s") ? (
                        <SpeedHeatBadge
                          mbps={rawValueToMbps(m.value, m.unit)}
                          speedUnit={speedUnit}
                          compact
                          colorScales={colorScales}
                        />
                      ) : m &&
                        (m.kind === "service" ||
                          m.nat_type ||
                          m.ip_quality ||
                          m.item_id === "network.ip_risk") ? (
                        <ServiceMetricBadge
                          measurement={m}
                          compact
                          colorScales={colorScales}
                        />
                      ) : (
                        <Badge tone={cell.tone}>{cell.text}</Badge>
                      )}
                    </div>
                  </div>

                  {cell.hint && (
                    <div
                      className={`mt-1.5 text-[11px] font-medium ${
                        m?.unlock_relation === "cross_region"
                          ? "text-[var(--warn)]"
                          : "text-[var(--ok)]"
                      }`}
                    >
                      {cell.hint}
                    </div>
                  )}

                  {iq && (
                    <div className="mt-2 flex flex-wrap gap-1.5 text-[11px]">
                      {typeof iq.score === "number" && (
                        <Badge tone={cell.tone}>
                          {t("风险分")} {Math.round(iq.score)}/100
                        </Badge>
                      )}
                      {iq.ip_type && (
                        <Badge tone="neutral">{formatIPType(iq.ip_type)}</Badge>
                      )}
                      {iq.native === true && (
                        <Badge tone="ok">{t("原生 IP")}</Badge>
                      )}
                      {iq.native === false && (
                        <Badge tone="warn">{t("广播 IP")}</Badge>
                      )}
                      {iq.proxy && <Badge tone="warn">Proxy</Badge>}
                      {iq.vpn && <Badge tone="warn">VPN</Badge>}
                      {iq.tor && <Badge tone="bad">Tor</Badge>}
                      {(iq.tags || []).slice(0, 4).map((tag) => (
                        <Badge key={tag} tone="neutral">
                          {tag}
                        </Badge>
                      ))}
                    </div>
                  )}

                  {Boolean(
                    m &&
                      (m.kind === "download" ||
                        m.kind === "upload" ||
                        m.item_id.includes("download") ||
                        m.item_id.includes("upload")) &&
                      (m.stats ||
                        (m.payload_bytes ?? 0) > 0 ||
                        (m.threads ?? 0) > 1)
                  ) &&
                    m && (() => {
                      const stopNote = bandwidthStopNote(m.message);
                      const hasStddev =
                        m.stats &&
                        typeof m.stats.stddev === "number" &&
                        m.stats.stddev >= 0;
                      return (
                        <div className="mt-2 space-y-2 tabular-nums">
                          {(bwPeak !== null && bwPeak > 0 || bwMin !== null || hasStddev) && (
                            <div className="grid grid-cols-3 gap-2 rounded-lg bg-[var(--surface-2)]/45 px-2.5 py-2">
                              <div className="min-w-0">
                                <div className="text-[10px] text-[var(--muted)]">{t("峰值")}</div>
                                <div className="mt-0.5 truncate text-xs font-semibold text-[var(--ink)]">
                                  {bwPeak !== null && bwPeak > 0 ? formatSpeed(bwPeak, speedUnit) : "—"}
                                </div>
                              </div>
                              <div className="min-w-0">
                                <div className="text-[10px] text-[var(--muted)]">{t("最低")}</div>
                                <div className="mt-0.5 truncate text-xs font-medium text-[var(--ink-2)]">
                                  {bwMin !== null ? formatSpeed(bwMin, speedUnit) : "—"}
                                </div>
                              </div>
                              <div className="min-w-0">
                                <div className="text-[10px] text-[var(--muted)]">{t("波动")}</div>
                                <div className="mt-0.5 truncate text-xs font-medium text-[var(--ink-2)]">
                                  {hasStddev
                                    ? formatSpeedDelta(rawValueToMbps(m.stats!.stddev!, m.unit), speedUnit)
                                    : "—"}
                                </div>
                              </div>
                            </div>
                          )}
                          <div className="flex flex-wrap items-center gap-1.5 text-[10.5px] text-[var(--muted)]">
                            {(m.threads ?? 0) > 0 && (
                              <span className="rounded-md bg-[var(--surface-2)] px-1.5 py-0.5 font-mono font-medium text-[var(--ink-2)]">
                                {m.threads}T
                              </span>
                            )}
                            {bwDuration !== null && (
                              <span className="rounded-md bg-[var(--surface-2)] px-1.5 py-0.5 font-mono font-medium text-[var(--ink-2)]">
                                {bwDuration}s
                              </span>
                            )}
                            {(m.payload_bytes ?? 0) > 0 && (
                              <span className="rounded-md bg-[var(--surface-2)] px-1.5 py-0.5 font-mono font-medium text-[var(--ink-2)]">
                                {formatBytes(m.payload_bytes)}
                              </span>
                            )}
                            {stopNote && (
                              <span className="text-[var(--muted)]">
                                · {stopNote}
                              </span>
                            )}
                          </div>
                        </div>
                      );
                    })()}

                  {owner && (
                    <div className="mt-1.5 inline-flex items-center gap-1 text-[11px] font-medium text-[var(--warn)]">
                      <AlertTriangle className="h-3 w-3" />
                      {owner}
                    </div>
                  )}

                  {reason && (
                    <p className="mt-1.5 text-xs leading-relaxed text-[var(--ink-2)]">
                      {reason}
                    </p>
                  )}

                  {m?.network && (() => {
                    const netInfo = formatNetworkSummary(m.network, lang);
                    const flagCode = parseFlagCode(m.network.country || netInfo.flag);
                    const hasDetail = Boolean(
                      netInfo.organization || netInfo.asn || netInfo.ip
                    );
                    if (!hasDetail) return null;
                    return (
                      <div className="mt-2 flex flex-wrap items-center gap-x-2 gap-y-1 text-[11px] text-[var(--muted)]">
                        {flagCode && <FlagSprite code={flagCode} size="sm" />}
                        {netInfo.organization && (
                          <span className="font-medium text-[var(--ink-2)]">
                            {netInfo.organization}
                          </span>
                        )}
                        {netInfo.asn && (
                          <span className="font-mono">
                            <ReportASN
                              key={JSON.stringify([bgpGroup, row.nodeId, activeBackend, itemId, netInfo.asn])}
                              asn={netInfo.asn}
                              group={bgpGroup}
                            />
                          </span>
                        )}
                        {netInfo.ip && (
                          <span className="font-mono">{netInfo.ip}</span>
                        )}
                      </div>
                    );
                  })()}

                  {m?.message && m.message !== reason && (
                    <details className="mt-2">
                      <summary className="cursor-pointer text-[11px] font-medium text-[var(--muted)] hover:text-[var(--ink-2)]">
                        {t("原始技术详情")}
                      </summary>
                      <pre className="mt-1.5 overflow-x-auto rounded-lg border border-[var(--line)] bg-[var(--surface-2)]/70 p-2.5 font-mono text-[11px] leading-relaxed text-[var(--ink-2)]">
                        {m.message}
                      </pre>
                    </details>
                  )}
                </div>
              );
            })}
          </div>}
          {!reviewDiagnostic && diagnosticAction}
        </div>
      )}
    </Drawer>
  );
}
