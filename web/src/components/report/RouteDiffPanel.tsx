import React, { useMemo, useState } from "react";
import {
  AlertTriangle,
  ArrowRight,
  CheckCircle2,
  Filter,
  GitCompareArrows,
  Info,
  MinusCircle,
  PlusCircle,
  Route,
} from "lucide-react";
import { FlagSprite, FlagText } from "@/components/FlagText";
import { AlertBanner, Badge } from "@/components/ui";
import { t } from "@/i18n";
import {
  buildRouteDiff,
  diagnosticLabels,
  diagnosticMs as ms,
  diagnosticNumber as num,
  hopNetwork,
  hopRTT,
  labelForSegment,
  routeSides,
  type Hop,
  type Observation,
  type RouteDiffMismatchReason,
  type RouteDiffResult,
  type RouteDiffRow,
  type Segment,
} from "@/lib/diagnostics";

export interface RouteDiffPanelProps {
  a?: Observation;
  b?: Observation;
  backendA: string;
  backendB: string;
  backendNameA?: string;
  backendNameB?: string;
  labelA?: string;
  labelB?: string;
  nodeName?: string;
  protocol?: string;
}

export interface RouteQuickSummary {
  sides: Segment["side"][];
  comparableSides: number;
  incomparableSides: number;
  missingSides: number;
  changedHops: number;
  destinationChanged: boolean;
}

function isSegmentDestinationChanged(
  diff: RouteDiffResult,
  left?: Segment,
  right?: Segment
): boolean {
  return Boolean(
    diff.destination?.stateChanged ||
      diff.destination?.leftRttMs !== diff.destination?.rightRttMs ||
      diff.destination?.leftLossPct !== diff.destination?.rightLossPct ||
      left?.destination?.avg_ms !== right?.destination?.avg_ms ||
      left?.destination?.loss_pct !== right?.destination?.loss_pct
  );
}

export function summarizeRouteDiffPair(
  a?: Observation,
  b?: Observation,
  backendA = "",
  backendB = ""
): RouteQuickSummary {
  const sideSet = new Set<Segment["side"]>([
    ...routeSides(a?.mode ?? ""),
    ...routeSides(b?.mode ?? ""),
  ]);
  const sides = (["entry", "exit"] as const).filter((s) => sideSet.has(s));
  let comparableSides = 0;
  let incomparableSides = 0;
  let missingSides = 0;
  let changedHops = 0;
  let destinationChanged = false;
  for (const side of sides) {
    const left = a?.segments?.find((s) => s.side === side);
    const right = b?.segments?.find((s) => s.side === side);
    const diff = buildRouteDiff(left, right, backendA, backendB);
    if (diff.comparable) {
      comparableSides++;
      changedHops += diff.changedCount;
      if (isSegmentDestinationChanged(diff, left, right)) {
        destinationChanged = true;
      }
    } else if (diff.reason === "missing_segment") {
      missingSides++;
    } else {
      incomparableSides++;
    }
  }
  return {
    sides,
    comparableSides,
    incomparableSides,
    missingSides,
    changedHops,
    destinationChanged,
  };
}

function mismatchReasonLabel(reason: RouteDiffMismatchReason): string {
  switch (reason) {
    case "backend":
      return t("测速后端不同");
    case "condition":
      return t("诊断策略版本不同");
    case "side":
      return t("观测方向不同");
    case "origin":
      return t("观测起点不同");
    case "target":
      return t("观测目标不同");
    case "family":
      return t("地址族不同");
    case "protocol":
      return t("协议不同");
    case "port":
      return t("端口不同");
  }
}

function formatSignedDelta(value?: number, unit = ""): string {
  if (value == null || !Number.isFinite(value)) return "—";
  if (Math.abs(value) < 0.005) return `0${unit}`;
  const sign = value > 0 ? "+" : "";
  return `${sign}${Number(value.toFixed(2))}${unit}`;
}

function rttDeltaClass(delta?: number): string {
  if (delta == null || !Number.isFinite(delta) || Math.abs(delta) < 0.05) {
    return "text-[var(--muted)]";
  }
  return delta < 0
    ? "text-[var(--ok)] font-semibold"
    : "text-[var(--bad)] font-semibold";
}

function segmentProtoLabel(segment: Segment): string {
  const proto = ["icmp", "tcp", "udp"].includes(segment.protocol)
    ? segment.protocol.toUpperCase()
    : segment.protocol?.toUpperCase() || "—";
  return `IPv${segment.family} ${proto}${segment.port ? `/${segment.port}` : ""}`;
}

function HopMiniTrack({ hop, peak }: { hop: Hop; peak: number }) {
  const avg = hopRTT(hop);
  if (!hop.received || avg == null) {
    return <span className="rtt-track-empty" aria-hidden="true" />;
  }
  const safePeak = Math.max(0.001, peak, hop.worst_ms ?? avg, avg);
  const pct = (v: number) => Math.min(100, Math.max(0, (v / safePeak) * 100));
  const best = pct(hop.best_ms ?? avg);
  const worst = pct(hop.worst_ms ?? avg);
  const mid = pct(avg);
  return (
    <span className="rtt-track" aria-hidden="true">
      {worst > best && (
        <span
          className="rtt-track-range"
          style={{ left: `${best}%`, width: `${Math.max(2, worst - best)}%` }}
        />
      )}
      <span className="rtt-track-avg" style={{ left: `${mid}%` }} />
    </span>
  );
}

function HopSideCell({
  hops,
  peak,
  trace,
  emptyLabel,
  highlightAsn,
  highlightRegion,
  sideTag,
}: {
  hops: Hop[];
  peak: number;
  trace: boolean;
  emptyLabel: string;
  highlightAsn: boolean;
  highlightRegion: boolean;
  sideTag: "A" | "B";
}) {
  if (!hops.length) {
    return (
      <div className="flex min-h-[44px] items-center gap-2 rounded-xl border border-dashed border-[var(--line)] bg-[var(--surface-2)]/30 px-3 py-2 text-[11.5px] text-[var(--muted)]">
        <span className="font-mono text-[10px] font-bold uppercase opacity-75">
          {sideTag}
        </span>
        <span>{emptyLabel}</span>
      </div>
    );
  }

  return (
    <div className="space-y-1.5">
      {hops.map((hop, idx) => {
        const net = hopNetwork(hop);
        const noReply = !hop.received || hop.received <= 0;
        const rtt = hopRTT(hop);
        const safeAliases = (hop.responders ?? [])
          .filter((v) => /^H[0-9]{1,4}$/.test(v))
          .join(" / ");
        const replies = `${num(hop.received)}/${num(hop.sent)}`;
        const hasLoss = !noReply && ((hop.loss_pct ?? 0) > 0 || (hop.received ?? 0) < hop.sent);

        return (
          <div
            key={`${hop.hop}-${idx}`}
            className={`rounded-xl border px-3 py-2 text-xs ${
              noReply
                ? "border-[var(--line)] bg-[var(--surface-2)]/35 text-[var(--muted)]"
                : "border-[var(--diag-border)] bg-[var(--diag-surface)]"
            }`}
          >
            <div className="flex items-start justify-between gap-2">
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-center gap-1.5">
                  <span
                    className={`inline-flex min-w-0 items-center gap-1 font-semibold ${
                      noReply
                        ? "text-[var(--muted)]"
                        : highlightRegion
                          ? "text-[var(--brand-ink)]"
                          : "text-[var(--ink)]"
                    }`}
                  >
                    {net.country && <FlagSprite code={net.country} size="xs" />}
                    <span className="truncate" title={net.name}>
                      {net.name}
                    </span>
                  </span>
                  {net.asn && (
                    <span
                      className={`inline-flex items-center rounded-md border px-1.5 py-px font-mono text-[10.5px] font-semibold tabular-nums ${
                        highlightAsn
                          ? "border-[var(--warn-line)] bg-[var(--warn-soft)] text-[var(--warn)]"
                          : "border-[var(--line)] bg-[var(--surface-2)]/70 text-[var(--ink-2)]"
                      }`}
                    >
                      AS{net.asn}
                    </span>
                  )}
                  {safeAliases && hops.length > 1 && (
                    <span className="rounded bg-[var(--surface-2)] px-1 font-mono text-[10px] text-[var(--muted)]">
                      {safeAliases}
                    </span>
                  )}
                </div>
              </div>

              <div className="shrink-0 text-right tabular-nums">
                <div
                  className={`font-semibold ${
                    noReply ? "text-[var(--muted)]" : "text-[var(--ink)]"
                  }`}
                >
                  {noReply ? t("未响应") : ms(rtt)}
                </div>
                <div
                  className={`text-[10.5px] ${
                    noReply
                      ? "text-[var(--muted)]"
                      : hasLoss
                        ? "text-[var(--warn)] font-medium"
                        : "text-[var(--muted)]"
                  }`}
                >
                  {replies}
                  {!trace && !noReply && hop.loss_pct != null && hop.loss_pct > 0
                    ? ` · ${num(hop.loss_pct, "%")}`
                    : ""}
                </div>
              </div>
            </div>

            <div className="mt-1.5 flex items-center gap-2">
              <div className="min-w-0 flex-1">
                <HopMiniTrack hop={hop} peak={peak} />
              </div>
              {!noReply && !trace && (hop.best_ms != null || hop.worst_ms != null) && (
                <span className="shrink-0 font-mono text-[10px] text-[var(--muted)] tabular-nums">
                  {num(hop.best_ms)}–{num(hop.worst_ms)} ms
                </span>
              )}
            </div>
          </div>
        );
      })}
    </div>
  );
}

function rowToneClass(row: RouteDiffRow): string {
  if (row.status === "added") return "diff-row-added";
  if (row.status === "removed") return "diff-row-removed";
  if (row.status === "changed") {
    const worsened =
      (row.lossDeltaPct != null && row.lossDeltaPct > 0) ||
      (row.rttDeltaMs != null && row.rttDeltaMs >= 20);
    return worsened ? "diff-row-warn" : "diff-row-changed";
  }
  return "diff-row-unchanged";
}

function rowStatusBadge(row: RouteDiffRow) {
  switch (row.status) {
    case "added":
      return (
        <Badge tone="ok" className="text-[10px]">
          <PlusCircle className="h-3 w-3" />
          {t("新增")}
        </Badge>
      );
    case "removed":
      return (
        <Badge tone="bad" className="text-[10px]">
          <MinusCircle className="h-3 w-3" />
          {t("消失")}
        </Badge>
      );
    case "changed":
      return (
        <Badge tone="info" className="text-[10px]">
          {t("变化")}
        </Badge>
      );
    default:
      return (
        <Badge tone="neutral" className="text-[10px]">
          {t("无变化")}
        </Badge>
      );
  }
}

function SegmentDiffSection({
  side,
  left,
  right,
  diff,
  traceLeft,
  traceRight,
  backendNameA,
  backendNameB,
  labelA,
  labelB,
  onlyChangedHops,
  onShowAllHops,
}: {
  side: Segment["side"];
  left?: Segment;
  right?: Segment;
  diff: RouteDiffResult;
  traceLeft: boolean;
  traceRight: boolean;
  backendNameA: string;
  backendNameB: string;
  labelA: string;
  labelB: string;
  onlyChangedHops: boolean;
  onShowAllHops: () => void;
}) {
  const sideTitle = t(side === "entry" ? "入口线路" : "出口线路");
  const bothTrace = traceLeft && traceRight;

  if (!diff.comparable) {
    const isMissing = diff.reason === "missing_segment";
    return (
      <div className="diag-card rounded-2xl p-4 sm:p-5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-2">
            <span className="inline-flex h-7 w-7 items-center justify-center rounded-xl bg-[var(--warn-soft)] text-[var(--warn)]">
              <AlertTriangle className="h-4 w-4" />
            </span>
            <h4 className="text-sm font-semibold text-[var(--ink)]">{sideTitle}</h4>
            <Badge tone="warn">
              {isMissing ? t("缺少同段观测") : t("条件不匹配")}
            </Badge>
          </div>
        </div>

        <div className="mt-3">
          <AlertBanner tone="warn">
            {isMissing
              ? t("仅其中一份任务包含该段路由观测，无法计算逐跳变化。")
              : t("测量条件不同或无法核对，不计算变化。")}
          </AlertBanner>
        </div>

        {diff.mismatchReasons.length > 0 && (
          <div className="mt-3 flex flex-wrap items-center gap-1.5">
            <span className="text-[11px] font-medium text-[var(--muted)]">
              {t("差异原因")}：
            </span>
            {diff.mismatchReasons.map((reason) => (
              <Badge key={reason} tone="warn">
                {mismatchReasonLabel(reason)}
              </Badge>
            ))}
          </div>
        )}

        <div className="mt-3 grid grid-cols-1 gap-2.5 sm:grid-cols-2">
          {[
            { tag: "A", label: labelA, seg: left, backend: backendNameA },
            { tag: "B", label: labelB, seg: right, backend: backendNameB },
          ].map((item) => (
            <div
              key={item.tag}
              className="diag-card-subtle rounded-xl px-3.5 py-2.5 text-xs"
            >
              <div className="flex flex-wrap items-center justify-between gap-1.5">
                <span className="inline-flex items-center gap-1.5 font-semibold text-[var(--ink)]">
                  <Badge tone={item.tag === "A" ? "neutral" : "brand"}>
                    {item.tag}
                  </Badge>
                  <span className="truncate">{item.label}</span>
                </span>
                {item.backend && (
                  <span className="font-mono text-[11px] text-[var(--muted)]">
                    {item.backend}
                  </span>
                )}
              </div>
              {item.seg ? (
                <div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-[11.5px] text-[var(--ink-2)] tabular-nums">
                  <span className="font-mono">{segmentProtoLabel(item.seg)}</span>
                  <span>
                    {num(item.seg.rounds)} / {num(item.seg.requested_rounds)}{" "}
                    {t("轮")}
                  </span>
                  <span>{labelForSegment(item.seg)}</span>
                </div>
              ) : (
                <div className="mt-2 text-[11.5px] text-[var(--muted)]">
                  {t("未收到该段结果")}
                </div>
              )}
            </div>
          ))}
        </div>
      </div>
    );
  }

  const dest = diff.destination;
  const destChanged = isSegmentDestinationChanged(diff, left, right);
  const visibleRows = onlyChangedHops
    ? diff.rows.filter((r) => r.changed)
    : diff.rows;

  return (
    <div className="diag-card overflow-hidden rounded-2xl">
      {/* Segment Header & Condition Verification */}
      <div className="border-b border-[var(--line)] bg-[var(--diag-surface-subtle)]/70 px-4 py-3.5 sm:px-5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-2">
            <span className="inline-flex h-7 w-7 items-center justify-center rounded-xl bg-[var(--brand-soft)] text-[var(--brand)]">
              <Route className="h-4 w-4" />
            </span>
            <h4 className="text-sm font-semibold text-[var(--ink)]">{sideTitle}</h4>
            <Badge tone="ok">
              <CheckCircle2 className="h-3 w-3" />
              {t("同条件可比")}
            </Badge>
            {left && (
              <span className="rounded-lg border border-[var(--line)] bg-[var(--diag-surface)] px-2 py-0.5 font-mono text-[11px] text-[var(--ink-2)]">
                {segmentProtoLabel(left)}
              </span>
            )}
            {backendNameA && (
              <span className="text-[11.5px] text-[var(--muted)]">
                {backendNameA}
              </span>
            )}
          </div>

          <div className="flex flex-wrap items-center gap-1.5 text-[11px] tabular-nums">
            {left && right && (
              <span className="rounded-lg bg-[var(--surface-2)]/80 px-2 py-0.5 text-[var(--muted)]">
                A {num(left.rounds)}/{num(left.requested_rounds)} {t("轮")} · B{" "}
                {num(right.rounds)}/{num(right.requested_rounds)} {t("轮")}
              </span>
            )}
            {destChanged && diff.changedCount === 0 && (
              <Badge tone="info">{t("终点变化")}</Badge>
            )}
            <Badge
              tone={
                diff.changedCount > 0
                  ? "info"
                  : destChanged
                    ? "neutral"
                    : "ok"
              }
            >
              {t("{0} 个跳号的观测值变化", diff.changedCount)}
            </Badge>
          </div>
        </div>

        {/* Summary Strip: Endpoint Status, RTT Change, Hop Diff Breakdown */}
        <div className="mt-3 grid grid-cols-1 gap-2.5 sm:grid-cols-3">
          <div className="rounded-xl border border-[var(--line)] bg-[var(--diag-surface)] px-3.5 py-2.5">
            <div className="text-[11px] font-medium text-[var(--muted)]">
              {t("终点状态变化")}
            </div>
            <div className="mt-1 flex flex-wrap items-center gap-1.5 text-xs font-semibold text-[var(--ink)]">
              <span>{left ? labelForSegment(left) : "—"}</span>
              <ArrowRight className="h-3.5 w-3.5 shrink-0 text-[var(--muted)]" />
              <span
                className={
                  dest?.stateChanged ? "text-[var(--warn)]" : "text-[var(--ink)]"
                }
              >
                {right ? labelForSegment(right) : "—"}
              </span>
            </div>
          </div>

          <div className="rounded-xl border border-[var(--line)] bg-[var(--diag-surface)] px-3.5 py-2.5 tabular-nums">
            <div className="text-[11px] font-medium text-[var(--muted)]">
              {bothTrace ? t("终点 RTT 变化") : t("终点平均 RTT 变化")}
            </div>
            <div className="mt-1 flex flex-wrap items-baseline gap-2 text-xs">
              <span className="font-semibold text-[var(--ink)]">
                {ms(dest?.leftRttMs)} → {ms(dest?.rightRttMs)}
              </span>
              {dest?.rttDeltaMs != null && (
                <span className={rttDeltaClass(dest.rttDeltaMs)}>
                  ({formatSignedDelta(dest.rttDeltaMs, " ms")})
                </span>
              )}
            </div>
            {!bothTrace &&
              (dest?.leftLossPct != null || dest?.rightLossPct != null) && (
                <div className="mt-0.5 text-[11px] text-[var(--muted)]">
                  {t("未响应")} {num(dest?.leftLossPct, "%")} →{" "}
                  {num(dest?.rightLossPct, "%")}
                  {dest?.lossDeltaPct != null && dest.lossDeltaPct !== 0 && (
                    <span className={`ml-1 ${rttDeltaClass(dest.lossDeltaPct)}`}>
                      ({formatSignedDelta(dest.lossDeltaPct, "%")})
                    </span>
                  )}
                </div>
              )}
          </div>

          <div className="rounded-xl border border-[var(--line)] bg-[var(--diag-surface)] px-3.5 py-2.5 tabular-nums">
            <div className="text-[11px] font-medium text-[var(--muted)]">
              {t("逐跳变化汇总")} ({t("共 {0} 跳", diff.totalHops)})
            </div>
            <div className="mt-1.5 flex flex-wrap items-center gap-1.5">
              <Badge tone="info">
                {t("变化")} {diff.modifiedCount}
              </Badge>
              <Badge tone="ok">
                {t("新增")} {diff.addedCount}
              </Badge>
              <Badge tone="bad">
                {t("消失")} {diff.removedCount}
              </Badge>
              <Badge tone="neutral">
                {t("无变化")} {diff.unchangedCount}
              </Badge>
            </div>
          </div>
        </div>

        {/* Router identity semantic boundary disclaimer */}
        <div className="mt-3 flex items-start gap-2 rounded-xl border border-[var(--line)] bg-[var(--diag-surface)]/75 px-3 py-2 text-[11.5px] text-[var(--muted)]">
          <Info className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--brand)]" />
          <span>{t("仅对照同一跳号的观测值，不能据此判断路由器身份。")}</span>
        </div>
      </div>

      {/* Hop-by-Hop Side-by-Side Diff */}
      {visibleRows.length === 0 ? (
        <div className="flex flex-col items-center justify-center gap-2 px-4 py-8 text-center text-xs text-[var(--muted)]">
          <p>
            {onlyChangedHops
              ? t("该段所有跳号观测值均无变化。")
              : t("该段暂无逐跳明细。")}
          </p>
          {onlyChangedHops && diff.totalHops > 0 && (
            <button
              type="button"
              onClick={onShowAllHops}
              className="btn-secondary rounded-xl px-3 py-1.5 text-xs font-medium"
            >
              {t("显示全部 {0} 跳", diff.totalHops)}
            </button>
          )}
        </div>
      ) : (
        <div>
          {/* Desktop Column Headers */}
          <div className="hidden border-b border-[var(--line)] bg-[var(--surface-2)]/40 px-4 py-2 text-[11px] font-semibold text-[var(--muted)] md:grid md:grid-cols-[84px_minmax(0,1fr)_132px_minmax(0,1fr)] md:gap-3 sm:px-5">
            <div>{t("跳号")}</div>
            <div className="flex items-center gap-1.5 truncate">
              <Badge tone="neutral">A</Badge>
              <span className="truncate">{labelA}</span>
            </div>
            <div className="text-center">{t("变化对比")}</div>
            <div className="flex items-center gap-1.5 truncate">
              <Badge tone="brand">B</Badge>
              <span className="truncate">{labelB}</span>
            </div>
          </div>

          <div className="divide-y divide-[var(--line)]">
            {visibleRows.map((row) => {
              const changeTags: string[] = [];
              if (row.asnChanged) changeTags.push("ASN");
              if (row.regionChanged) changeTags.push(t("地区"));
              if (row.responderCountChanged) changeTags.push(t("多应答"));
              if (row.lossChanged && row.lossDeltaPct == null) changeTags.push(t("丢包"));
              if (row.rttChanged && row.rttDeltaMs == null) changeTags.push("RTT");

              return (
                <div
                  key={row.hop}
                  className={`px-4 py-3 sm:px-5 ${rowToneClass(row)}`}
                >
                  <div className="grid grid-cols-1 gap-2.5 md:grid-cols-[84px_minmax(0,1fr)_132px_minmax(0,1fr)] md:items-start md:gap-3">
                    {/* Hop index & status */}
                    <div className="flex flex-wrap items-center gap-2 md:flex-col md:items-start md:gap-1.5 md:pt-1">
                      <span className="inline-flex h-6 min-w-[2.25rem] items-center justify-center rounded-lg border border-[var(--line-strong)] bg-[var(--diag-surface)] px-2 font-mono text-xs font-bold text-[var(--ink)] tabular-nums">
                        #{row.hop}
                      </span>
                      {rowStatusBadge(row)}
                    </div>

                    {/* Task A Hop */}
                    <div className="min-w-0">
                      <div className="mb-1 flex items-center gap-1.5 text-[10.5px] font-semibold text-[var(--muted)] md:hidden">
                        <Badge tone="neutral">A</Badge>
                        <span className="truncate">{labelA}</span>
                      </div>
                      <HopSideCell
                        hops={row.leftHops}
                        peak={diff.peakRttMs}
                        trace={traceLeft}
                        emptyLabel={t("基准任务无此跳")}
                        highlightAsn={row.asnChanged}
                        highlightRegion={row.regionChanged}
                        sideTag="A"
                      />
                    </div>

                    {/* Delta Center Column */}
                    <div className="flex flex-wrap items-center justify-start gap-1.5 rounded-xl border border-[var(--line)] bg-[var(--diag-surface)]/80 px-2.5 py-2 text-[11px] tabular-nums md:flex-col md:justify-center md:text-center">
                      {row.status === "added" ? (
                        <span className="font-semibold text-[var(--ok)]">
                          {t("B 新增此跳")}
                        </span>
                      ) : row.status === "removed" ? (
                        <span className="font-semibold text-[var(--bad)]">
                          {t("B 无此跳")}
                        </span>
                      ) : !row.changed ? (
                        <span className="text-[var(--muted)]">{t("观测一致")}</span>
                      ) : (
                        <>
                          {row.rttDeltaMs != null && (
                            <div className={rttDeltaClass(row.rttDeltaMs)}>
                              RTT {formatSignedDelta(row.rttDeltaMs, " ms")}
                            </div>
                          )}
                          {!bothTrace &&
                            row.lossDeltaPct != null &&
                            Math.abs(row.lossDeltaPct) >= 0.05 && (
                              <div className={rttDeltaClass(row.lossDeltaPct)}>
                                {t("未响应")}{" "}
                                {formatSignedDelta(row.lossDeltaPct, "%")}
                              </div>
                            )}
                          {changeTags.length > 0 && (
                            <div className="flex flex-wrap justify-center gap-1">
                              {changeTags.map((tag) => (
                                <span
                                  key={tag}
                                  className="rounded-md bg-[var(--warn-soft)] px-1.5 py-px text-[10px] font-semibold text-[var(--warn)]"
                                >
                                  {tag}
                                </span>
                              ))}
                            </div>
                          )}
                          {row.rttDeltaMs == null &&
                            (bothTrace ||
                              row.lossDeltaPct == null ||
                              Math.abs(row.lossDeltaPct) < 0.05) &&
                            changeTags.length === 0 && (
                              <span className="font-medium text-[var(--brand-ink)]">
                                {t("分布变化")}
                              </span>
                            )}
                        </>
                      )}
                    </div>

                    {/* Task B Hop */}
                    <div className="min-w-0">
                      <div className="mb-1 flex items-center gap-1.5 text-[10.5px] font-semibold text-[var(--muted)] md:hidden">
                        <Badge tone="brand">B</Badge>
                        <span className="truncate">{labelB}</span>
                      </div>
                      <HopSideCell
                        hops={row.rightHops}
                        peak={diff.peakRttMs}
                        trace={traceRight}
                        emptyLabel={t("对比任务无此跳")}
                        highlightAsn={row.asnChanged}
                        highlightRegion={row.regionChanged}
                        sideTag="B"
                      />
                    </div>
                  </div>
                </div>
              );
            })}
          </div>
        </div>
      )}
    </div>
  );
}

export function RouteDiffPanel({
  a,
  b,
  backendA,
  backendB,
  backendNameA,
  backendNameB,
  labelA = "A",
  labelB = "B",
  nodeName,
  protocol,
}: RouteDiffPanelProps) {
  const [sideFilter, setSideFilter] = useState<"all" | Segment["side"]>("all");
  const [onlyChangedHops, setOnlyChangedHops] = useState(false);

  const sideDiffs = useMemo(() => {
    const sideSet = new Set<Segment["side"]>([
      ...routeSides(a?.mode ?? ""),
      ...routeSides(b?.mode ?? ""),
    ]);
    const orderedSides = (["entry", "exit"] as const).filter((s) =>
      sideSet.has(s)
    );
    return orderedSides.map((side) => {
      const left = a?.segments?.find((s) => s.side === side);
      const right = b?.segments?.find((s) => s.side === side);
      const diff = buildRouteDiff(left, right, backendA, backendB);
      return { side, left, right, diff };
    });
  }, [a, b, backendA, backendB]);

  if (sideDiffs.length === 0) return null;

  const activeSideFilter =
    sideFilter !== "all" && !sideDiffs.some((s) => s.side === sideFilter)
      ? "all"
      : sideFilter;

  const visibleSegments =
    activeSideFilter === "all"
      ? sideDiffs
      : sideDiffs.filter((s) => s.side === activeSideFilter);

  const totalChangedCount = sideDiffs.reduce(
    (sum, s) => sum + (s.diff.comparable ? s.diff.changedCount : 0),
    0
  );
  const hasComparable = sideDiffs.some((s) => s.diff.comparable);
  const traceLeft = Boolean(a?.mode?.startsWith("trace_"));
  const traceRight = Boolean(b?.mode?.startsWith("trace_"));
  const modeA = a?.mode && Object.hasOwn(diagnosticLabels, a.mode) ? t(diagnosticLabels[a.mode]) : "";
  const modeB = b?.mode && Object.hasOwn(diagnosticLabels, b.mode) ? t(diagnosticLabels[b.mode]) : "";

  return (
    <div className="space-y-3.5">
      {/* Panel Top Bar */}
      <div className="flex flex-col gap-2.5 sm:flex-row sm:flex-wrap sm:items-center sm:justify-between">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <span className="inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-xl bg-[var(--brand-soft)] text-[var(--brand)]">
            <GitCompareArrows className="h-4 w-4" />
          </span>
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-2">
              {nodeName && (
                <span className="truncate text-sm font-bold text-[var(--ink)]">
                  <FlagText text={nodeName} size="sm" />
                </span>
              )}
              {protocol && (
                <span className="rounded-md bg-[var(--surface-2)] px-1.5 py-0.5 font-mono text-[10.5px] uppercase text-[var(--muted)]">
                  {protocol}
                </span>
              )}
              {modeA && modeB && modeA === modeB ? (
                <Badge tone="brand">{modeA}</Badge>
              ) : (
                <>
                  {modeA && <Badge tone="neutral">A · {modeA}</Badge>}
                  {modeB && <Badge tone="brand">B · {modeB}</Badge>}
                </>
              )}
            </div>
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          {sideDiffs.length > 1 && (
            <div className="diag-pill-group" role="group" aria-label={t("分段筛选")}>
              <button
                type="button"
                className="diag-pill"
                data-active={activeSideFilter === "all"}
                onClick={() => setSideFilter("all")}
              >
                {t("全部段")}
              </button>
              {sideDiffs.map((s) => (
                <button
                  key={s.side}
                  type="button"
                  className="diag-pill"
                  data-active={activeSideFilter === s.side}
                  onClick={() => setSideFilter(s.side)}
                >
                  {t(s.side === "entry" ? "入口线路" : "出口线路")}
                </button>
              ))}
            </div>
          )}

          {hasComparable && (
            <button
              type="button"
              aria-pressed={onlyChangedHops}
              onClick={() => setOnlyChangedHops((v) => !v)}
              className={`inline-flex items-center gap-1.5 rounded-xl border px-3 py-1.5 text-xs font-semibold transition-colors ${
                onlyChangedHops
                  ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                  : "border-[var(--line-strong)] bg-[var(--diag-surface)] text-[var(--ink-2)] hover:text-[var(--ink)]"
              }`}
            >
              <Filter className="h-3.5 w-3.5" />
              <span>{t("仅看变化跳")}</span>
              <span className="rounded-full bg-[var(--surface-2)] px-1.5 py-px font-mono text-[10.5px] tabular-nums">
                {totalChangedCount}
              </span>
            </button>
          )}
        </div>
      </div>

      {/* Segments */}
      <div className="space-y-3.5">
        {visibleSegments.map(({ side, left, right, diff }) => (
          <SegmentDiffSection
            key={side}
            side={side}
            left={left}
            right={right}
            diff={diff}
            traceLeft={traceLeft}
            traceRight={traceRight}
            backendNameA={backendNameA || backendA}
            backendNameB={backendNameB || backendB}
            labelA={labelA}
            labelB={labelB}
            onlyChangedHops={onlyChangedHops}
            onShowAllHops={() => setOnlyChangedHops(false)}
          />
        ))}
      </div>
    </div>
  );
}
