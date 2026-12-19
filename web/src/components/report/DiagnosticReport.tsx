import React, { useCallback, useMemo, useState } from "react";
import {
  Activity,
  ArrowRight,
  Check,
  ChevronDown,
  ChevronUp,
  Copy,
  Gauge,
  Globe,
  Info,
  Minus,
  Search,
  Timer,
  TrendingDown,
  TrendingUp,
  X,
} from "lucide-react";
import { FlagSprite } from "@/components/FlagText";
import { Badge } from "@/components/ui";
import { ReportASN } from "./ReportASN";
import { t } from "@/i18n";
import { copyText } from "@/lib/format";
import {
  changedHops,
  diagnosticLabels,
  diagnosticMs as ms,
  diagnosticNumber as num,
  filterDiagnosticHops,
  formatDiagnosticSummaryCopy,
  groupHops,
  hopNetwork,
  hopRTT,
  httpLabels,
  labelForSegment,
  loadedDelta,
  phases,
  routeSides,
  routeSummary,
  sameConditions,
  type DiagnosticHopFilterMode,
  type Distribution,
  type FilteredDiagnosticHop,
  type Hop,
  type Observation,
  type Segment,
} from "@/lib/diagnostics";
import type { Measurement } from "@/types/api";

type HopColumnMode = "compact" | "full";

const HOP_COLUMNS_PREF_KEY = "shione-diag-hop-columns";

function readHopColumnPref(): HopColumnMode {
  try {
    if (typeof window !== "undefined" && window.localStorage) {
      const saved = window.localStorage.getItem(HOP_COLUMNS_PREF_KEY);
      if (saved === "compact" || saved === "full") return saved;
    }
  } catch {
    // Fallback cleanly to in-memory state when storage is blocked
  }
  return "compact";
}

function writeHopColumnPref(mode: HopColumnMode): void {
  try {
    if (typeof window !== "undefined" && window.localStorage) {
      window.localStorage.setItem(HOP_COLUMNS_PREF_KEY, mode);
    }
  } catch {
    // Ignore storage write failures (private mode / quota)
  }
}

function Region({ hop }: { hop: Hop }) {
  const { country, name } = hopNetwork(hop);
  return (
    <span className="inline-flex min-w-0 items-center gap-1.5 align-middle font-semibold text-[var(--ink)]">
      {country && <FlagSprite code={country} size="sm" />}
      <span className="truncate" title={name}>
        {name}
      </span>
    </span>
  );
}

function lossTone(noReply: boolean, lossPct?: number, received?: number, sent?: number): "ok" | "warn" | "bad" | "neutral" {
  if (noReply) return "neutral";
  const pct =
    lossPct != null
      ? lossPct
      : sent && sent > 0 && received != null
        ? ((sent - received) / sent) * 100
        : 0;
  if (pct <= 0) return "ok";
  if (pct < 30) return "warn";
  return "bad";
}

function lossTextClass(tone: "ok" | "warn" | "bad" | "neutral"): string {
  if (tone === "ok") return "text-[var(--ok)]";
  if (tone === "warn") return "text-[var(--warn)]";
  if (tone === "bad") return "text-[var(--bad)]";
  return "text-[var(--muted)]";
}

function LatencyRangeTrack({
  hop,
  peak,
  trace,
}: {
  hop: Hop;
  peak: number;
  trace: boolean;
}) {
  // Never draw a 0 ms point or bar for hops with no replies.
  if (!hop.received || hop.received <= 0) {
    return (
      <div className="flex items-center gap-2" title={t("未响应")}>
        <span aria-hidden="true" className="rtt-track-empty" />
      </div>
    );
  }
  const avg = hopRTT(hop);
  if (avg == null) {
    return (
      <div className="flex items-center gap-2" title={t("暂无 RTT 数值")}>
        <span aria-hidden="true" className="rtt-track-empty" />
      </div>
    );
  }

  const safePeak = Math.max(peak, avg, hop.worst_ms ?? avg, 0.001);
  const pos = (v: number) => Math.min(100, Math.max(0, (v * 100) / safePeak));
  const best = hop.best_ms ?? avg;
  const worst = hop.worst_ms ?? avg;
  const low = pos(best);
  const high = pos(worst);
  const avgPos = pos(avg);

  const tooltip = trace
    ? `RTT ${ms(avg)}`
    : [
        `${t("最佳")} ${ms(best)}`,
        `${t("平均 RTT")} ${ms(avg)}`,
        `${t("最差")} ${ms(worst)}`,
        hop.last_ms != null ? `${t("最近")} ${ms(hop.last_ms)}` : "",
        hop.stddev_ms != null ? `${t("标准差")} ${ms(hop.stddev_ms)}` : "",
      ]
        .filter(Boolean)
        .join(" · ");

  return (
    <div className="py-1" title={tooltip}>
      <span aria-hidden="true" className="rtt-track">
        {high > low && (
          <span
            className="rtt-track-range"
            style={{
              left: `${low}%`,
              width: `${Math.max(2, high - low)}%`,
            }}
          />
        )}
        <span
          className="rtt-track-avg"
          style={{ left: `${avgPos}%` }}
        />
      </span>
    </div>
  );
}

function CopySummaryButton({
  observation,
  nodeName,
  backend,
  includeHops = false,
}: {
  observation: Observation;
  nodeName?: string;
  backend: string;
  includeHops?: boolean;
}) {
  const [copied, setCopied] = useState(false);

  const handleCopy = useCallback(async () => {
    const text = formatDiagnosticSummaryCopy(observation, {
      nodeName,
      backendName: backend,
      includeHops,
    });
    if (!text) return;
    const ok = await copyText(text);
    if (ok) {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1800);
    }
  }, [observation, nodeName, backend, includeHops]);

  return (
    <button
      type="button"
      onClick={() => void handleCopy()}
      className="btn-secondary inline-flex shrink-0 items-center gap-1.5 rounded-xl px-2.5 py-1.5 text-xs font-medium"
      title={t("复制脱敏诊断摘要（不含原始地址、探针 ID 或私密归属）")}
    >
      {copied ? (
        <>
          <Check className="h-3.5 w-3.5 text-[var(--ok)]" />
          <span className="text-[var(--ok)]">{t("已复制脱敏摘要")}</span>
        </>
      ) : (
        <>
          <Copy className="h-3.5 w-3.5 text-[var(--brand-ink)]" />
          <span>{t("复制脱敏摘要")}</span>
        </>
      )}
    </button>
  );
}

function HopDetailPanel({
  entry,
  trace,
  privateView,
}: {
  entry: FilteredDiagnosticHop;
  trace: boolean;
  privateView: boolean;
}) {
  const { hop: h, siblingCount } = entry;
  const details =
    privateView && !h.local_network
      ? [h.detail, h.organization].filter(Boolean).join(" · ")
      : "";
  const aliases = (h.responders ?? []).filter((v) => /^H[0-9]{1,4}$/.test(v));
  const isMultiResponder = siblingCount > 1 || aliases.length > 1;
  const replies = `${num(h.received)} / ${num(h.sent)}`;

  return (
    <div className="diag-card-subtle space-y-2.5 rounded-xl p-3 text-xs tabular-nums">
      {details && (
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-[var(--ink)]">
          <Badge tone="brand">{t("授权明细")}</Badge>
          <span className="min-w-0 break-words font-medium">{details}</span>
        </div>
      )}

      {(aliases.length > 0 || isMultiResponder) && (
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-[11px] text-[var(--muted)]">
          {aliases.length > 0 && (
            <span className="rounded-md border border-[var(--line)] bg-[var(--surface)] px-1.5 py-0.5 font-mono text-[10.5px] text-[var(--ink-2)]">
              {aliases.join(" / ")}
            </span>
          )}
          {isMultiResponder && (
            <span>
              {t("同跳存在多个应答节点，仅代表该跳数下的并列观测，不表示串行路径。")}
            </span>
          )}
        </div>
      )}

      <dl className="grid grid-cols-2 gap-2 sm:grid-cols-3 lg:grid-cols-4">
        <MetricCell label={t("响应 / 发送")} value={replies} />
        {!trace && (
          <>
            <MetricCell label={t("未响应")} value={num(h.loss_pct, "%")} />
            <MetricCell label={t("最近")} value={ms(h.last_ms)} />
            <MetricCell label={t("平均 RTT")} value={ms(hopRTT(h))} />
            <MetricCell label={t("最佳")} value={ms(h.best_ms)} />
            <MetricCell label={t("最差")} value={ms(h.worst_ms)} />
            <MetricCell label={t("标准差")} value={ms(h.stddev_ms)} />
          </>
        )}
        {trace && <MetricCell label="RTT" value={ms(hopRTT(h))} />}
      </dl>
    </div>
  );
}

function MetricCell({
  label,
  value,
  tone,
}: {
  label: string;
  value: string;
  tone?: "ok" | "warn" | "bad" | "neutral";
}) {
  return (
    <div className="rounded-lg border border-[var(--line)] bg-[var(--diag-surface)] px-2.5 py-1.5">
      <dt className="text-[10.5px] text-[var(--muted)]">{label}</dt>
      <dd
        className={`mt-0.5 font-mono text-xs font-semibold tabular-nums ${
          tone ? lossTextClass(tone) : "text-[var(--ink)]"
        }`}
      >
        {value}
      </dd>
    </div>
  );
}

function HopTable({
  segment,
  trace,
  privateView = false,
  group,
  colMode,
  onColModeChange,
}: {
  segment: Segment;
  trace: boolean;
  privateView?: boolean;
  group?: string;
  colMode: HopColumnMode;
  onColModeChange: (next: HopColumnMode) => void;
}) {
  const [filterMode, setFilterMode] = useState<DiagnosticHopFilterMode>("all");
  const [query, setQuery] = useState("");
  const [expandedKeys, setExpandedKeys] = useState<Set<string>>(() => new Set());

  const allEntries = useMemo(
    () => filterDiagnosticHops(segment, { mode: "all", privateView }),
    [segment, privateView]
  );

  const counts = useMemo(() => {
    let anomalous = 0;
    let noReply = 0;
    for (const item of allEntries) {
      if (item.anomalous) anomalous++;
      if (item.noReply) noReply++;
    }
    return { all: allEntries.length, anomalous, noReply };
  }, [allEntries]);

  const visibleEntries = useMemo(
    () =>
      filterDiagnosticHops(segment, {
        mode: filterMode,
        query,
        privateView,
      }),
    [segment, filterMode, query, privateView]
  );

  const peak = useMemo(
    () =>
      Math.max(
        0.001,
        ...(segment.hops ?? []).map((h) =>
          Math.max(hopRTT(h) ?? 0, h.worst_ms ?? 0)
        )
      ),
    [segment.hops]
  );

  const distinctHopCount = useMemo(() => groupHops(segment).size, [segment]);

  const hasIntermediateLimited = useMemo(
    () =>
      Boolean(
        segment.hops?.some(
          (h) =>
            h.hop !== segment.destination?.hop &&
            (!h.received || (h.loss_pct ?? 0) > 0)
        )
      ),
    [segment.hops, segment.destination?.hop]
  );

  const hasAnyGeoOrAsn = useMemo(
    () =>
      allEntries.some(
        (e) => Boolean(e.network.country || e.network.asn)
      ),
    [allEntries]
  );

  const toggleExpand = useCallback((rowKey: string) => {
    setExpandedKeys((prev) => {
      const next = new Set(prev);
      if (next.has(rowKey)) next.delete(rowKey);
      else next.add(rowKey);
      return next;
    });
  }, []);

  if (allEntries.length === 0) return null;

  const showFull = !trace && colMode === "full";
  const isFiltered = filterMode !== "all" || query.trim().length > 0;

  return (
    <div className="space-y-3 pt-1">
      {/* Toolbar: Header + Filters + Search + Column Density */}
      <div className="flex flex-col gap-2">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <span className="text-xs font-semibold text-[var(--ink)]">
              {t("逐跳观测（{0} 跳）", distinctHopCount)}
            </span>
            {isFiltered && (
              <span className="text-[11px] text-[var(--muted)] tabular-nums">
                {t("命中 {0} / {1}", visibleEntries.length, allEntries.length)}
              </span>
            )}
          </div>

          {!trace && (
            <div
              className="diag-pill-group"
              role="group"
              aria-label={t("列密度切换")}
            >
              <button
                type="button"
                data-active={colMode === "compact"}
                aria-pressed={colMode === "compact"}
                onClick={() => onColModeChange("compact")}
                className="diag-pill"
              >
                {t("精简")}
              </button>
              <button
                type="button"
                data-active={colMode === "full"}
                aria-pressed={colMode === "full"}
                onClick={() => onColModeChange("full")}
                className="diag-pill"
              >
                {t("完整")}
              </button>
            </div>
          )}
        </div>

        <div className="flex flex-wrap items-center justify-between gap-2">
          <div
            className="diag-pill-group max-w-full overflow-x-auto"
            role="group"
            aria-label={t("逐跳筛选")}
          >
            <button
              type="button"
              data-active={filterMode === "all"}
              aria-pressed={filterMode === "all"}
              onClick={() => setFilterMode("all")}
              className="diag-pill shrink-0"
            >
              <span>{t("全部")}</span>
              <span className="font-mono text-[10.5px] opacity-75 tabular-nums">
                {counts.all}
              </span>
            </button>
            <button
              type="button"
              data-active={filterMode === "anomalous"}
              aria-pressed={filterMode === "anomalous"}
              onClick={() => setFilterMode("anomalous")}
              className="diag-pill shrink-0"
            >
              <span>{t("异常跳")}</span>
              {counts.anomalous > 0 && (
                <span className="font-mono text-[10.5px] opacity-80 tabular-nums">
                  {counts.anomalous}
                </span>
              )}
            </button>
            <button
              type="button"
              data-active={filterMode === "no_reply"}
              aria-pressed={filterMode === "no_reply"}
              onClick={() => setFilterMode("no_reply")}
              className="diag-pill shrink-0"
            >
              <span>{t("未响应")}</span>
              {counts.noReply > 0 && (
                <span className="font-mono text-[10.5px] opacity-80 tabular-nums">
                  {counts.noReply}
                </span>
              )}
            </button>
          </div>

          <div className="relative min-w-0 flex-1 sm:max-w-[220px]">
            <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-[var(--muted)]" />
            <input
              type="search"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder={t("搜跳号 / 地区 / ASN…")}
              aria-label={t("搜索逐跳观测")}
              className="field-input h-8 w-full rounded-lg py-1 pl-8 pr-7 text-xs"
            />
            {query && (
              <button
                type="button"
                onClick={() => setQuery("")}
                aria-label={t("清除搜索")}
                className="absolute right-1.5 top-1/2 inline-flex h-5 w-5 -translate-y-1/2 items-center justify-center rounded text-[var(--muted)] hover:text-[var(--ink)]"
              >
                <X className="h-3 w-3" />
              </button>
            )}
          </div>
        </div>
      </div>

      {/* Filtered Empty State */}
      {visibleEntries.length === 0 ? (
        <div className="diag-card-subtle flex flex-wrap items-center justify-between gap-2 rounded-xl px-3.5 py-3 text-xs text-[var(--muted)]">
          <span>{t("当前筛选条件下没有匹配的跳数记录。")}</span>
          <button
            type="button"
            onClick={() => {
              setFilterMode("all");
              setQuery("");
            }}
            className="btn-secondary rounded-lg px-2.5 py-1 text-xs font-medium"
          >
            {t("重置筛选")}
          </button>
        </div>
      ) : (
        <div className="overflow-x-auto rounded-xl border border-[var(--line)] bg-[var(--diag-surface)]">
          <table className="w-full border-collapse text-left text-xs tabular-nums">
            <thead>
              <tr className="border-b border-[var(--line)] bg-[var(--diag-surface-subtle)] text-[11px] font-semibold text-[var(--muted)]">
                <th className="w-10 px-2.5 py-2 text-center">#</th>
                <th className="min-w-[140px] px-2.5 py-2">
                  {t("地区与归属")}
                </th>
                <th className="hidden min-w-[96px] px-2.5 py-2 sm:table-cell">
                  {t("RTT 区间")}
                </th>
                {showFull ? (
                  <>
                    <th className="whitespace-nowrap px-2 py-2 text-right">
                      {t("最近")}
                    </th>
                    <th className="whitespace-nowrap px-2 py-2 text-right">
                      {t("均值")}
                    </th>
                    <th className="whitespace-nowrap px-2 py-2 text-right">
                      {t("最佳")}
                    </th>
                    <th className="whitespace-nowrap px-2 py-2 text-right">
                      {t("最差")}
                    </th>
                    <th className="whitespace-nowrap px-2 py-2 text-right">
                      {t("标准差")}
                    </th>
                    <th className="whitespace-nowrap px-2 py-2 text-right">
                      {t("响应 / 发送")}
                    </th>
                    <th className="whitespace-nowrap px-2.5 py-2 text-right">
                      {t("未响应")}
                    </th>
                  </>
                ) : (
                  <>
                    <th className="whitespace-nowrap px-2.5 py-2 text-right">
                      {trace ? "RTT" : t("平均 RTT")}
                    </th>
                    <th className="whitespace-nowrap px-2.5 py-2 text-right">
                      {trace ? t("响应") : t("响应 / 未响应")}
                    </th>
                  </>
                )}
                <th className="w-8 px-1.5 py-2" aria-label={t("展开详情")} />
              </tr>
            </thead>
            <tbody className="divide-y divide-[var(--line)]">
              {visibleEntries.map((entry) => {
                const {
                  hop: h,
                  hopNumber,
                  indexInHop,
                  siblingCount,
                  network,
                  noReply,
                  anomalous,
                  isDestination,
                } = entry;
                const rowKey = `${hopNumber}-${indexInHop}`;
                const expanded = expandedKeys.has(rowKey);
                const aliases = (h.responders ?? []).filter((v) =>
                  /^H[0-9]{1,4}$/.test(v)
                );
                const hasPrivateDetail = Boolean(
                  privateView &&
                    !h.local_network &&
                    (h.detail || h.organization)
                );
                const replies = `${num(h.received)} / ${num(h.sent)}`;
                const lTone = lossTone(noReply, h.loss_pct, h.received, h.sent);
                const rowState = noReply
                  ? "no-reply"
                  : anomalous
                    ? "anomalous"
                    : "normal";
                const colSpan = showFull ? 11 : 6;

                return (
                  <React.Fragment key={rowKey}>
                    <tr
                      data-state={rowState}
                      data-destination={isDestination ? "true" : undefined}
                      className="diag-hop-row align-middle"
                    >
                      {/* Hop number */}
                      <td className="px-2.5 py-2 text-center font-mono text-[11px] font-semibold text-[var(--muted)]">
                        <span
                          className={
                            isDestination
                              ? "inline-flex h-5 min-w-5 items-center justify-center rounded-md bg-[var(--brand-soft)] px-1 text-[var(--brand-ink)]"
                              : undefined
                          }
                        >
                          {hopNumber}
                        </span>
                      </td>

                      {/* Region + ASN + multi-responder badge */}
                      <td className="max-w-[240px] px-2.5 py-2">
                        <div className="flex flex-wrap items-center gap-x-1.5 gap-y-1">
                          {noReply ? (
                            <span className="font-medium text-[var(--muted)]">
                              {network.name}
                            </span>
                          ) : (
                            <Region hop={h} />
                          )}
                          {isDestination && (
                            <Badge tone="brand">{t("终点")}</Badge>
                          )}
                          {siblingCount > 1 && (
                            <Badge tone="info">
                              {aliases[0] || t("多应答")}
                            </Badge>
                          )}
                        </div>
                        <div className="mt-1 flex flex-wrap items-center gap-1.5">
                          {network.asn && (
                            <ReportASN
                              key={`${group ?? "static"}:${network.asn}`}
                              asn={network.asn}
                              group={group}
                            />
                          )}
                          {siblingCount <= 1 && aliases.length > 0 && (
                            <span className="font-mono text-[10.5px] text-[var(--muted)]">
                              {aliases.join(" / ")}
                            </span>
                          )}
                          {hasPrivateDetail && (
                            <span
                              className="truncate text-[10.5px] text-[var(--muted)]"
                              title={[h.detail, h.organization]
                                .filter(Boolean)
                                .join(" · ")}
                            >
                              {[h.detail, h.organization]
                                .filter(Boolean)
                                .join(" · ")}
                            </span>
                          )}
                        </div>
                        {/* Compact mobile RTT range bar under region */}
                        <div className="mt-1.5 sm:hidden">
                          <LatencyRangeTrack
                            hop={h}
                            peak={peak}
                            trace={trace}
                          />
                        </div>
                      </td>

                      {/* RTT Range Track (desktop/tablet) */}
                      <td className="hidden px-2.5 py-2 sm:table-cell">
                        <LatencyRangeTrack
                          hop={h}
                          peak={peak}
                          trace={trace}
                        />
                      </td>

                      {/* Metric columns */}
                      {showFull ? (
                        <>
                          <td className="whitespace-nowrap px-2 py-2 text-right font-mono text-[var(--ink-2)]">
                            {noReply ? "—" : ms(h.last_ms)}
                          </td>
                          <td className="whitespace-nowrap px-2 py-2 text-right font-mono font-semibold text-[var(--ink)]">
                            {noReply ? "—" : ms(hopRTT(h))}
                          </td>
                          <td className="whitespace-nowrap px-2 py-2 text-right font-mono text-[var(--ink-2)]">
                            {noReply ? "—" : ms(h.best_ms)}
                          </td>
                          <td className="whitespace-nowrap px-2 py-2 text-right font-mono text-[var(--ink-2)]">
                            {noReply ? "—" : ms(h.worst_ms)}
                          </td>
                          <td className="whitespace-nowrap px-2 py-2 text-right font-mono text-[var(--muted)]">
                            {noReply ? "—" : ms(h.stddev_ms)}
                          </td>
                          <td className="whitespace-nowrap px-2 py-2 text-right font-mono text-[var(--muted)]">
                            {replies}
                          </td>
                          <td
                            className={`whitespace-nowrap px-2.5 py-2 text-right font-mono font-semibold ${lossTextClass(lTone)}`}
                          >
                            {noReply
                              ? t("未响应")
                              : num(h.loss_pct, "%")}
                          </td>
                        </>
                      ) : (
                        <>
                          <td className="whitespace-nowrap px-2.5 py-2 text-right font-mono font-semibold text-[var(--ink)]">
                            {noReply ? (
                              <span className="font-sans text-[11px] font-medium text-[var(--muted)]">
                                {t("未响应")}
                              </span>
                            ) : (
                              ms(hopRTT(h))
                            )}
                          </td>
                          <td className="whitespace-nowrap px-2.5 py-2 text-right font-mono">
                            <div className="text-[11px] text-[var(--ink-2)]">
                              {replies}
                            </div>
                            {!trace && !noReply && h.loss_pct != null && (
                              <div
                                className={`text-[10.5px] font-semibold ${lossTextClass(lTone)}`}
                              >
                                {num(h.loss_pct, "%")}
                              </div>
                            )}
                          </td>
                        </>
                      )}

                      {/* Expand details button */}
                      <td className="px-1.5 py-2 text-right">
                        <button
                          type="button"
                          onClick={() => toggleExpand(rowKey)}
                          aria-expanded={expanded}
                          aria-label={
                            expanded ? t("收起跳数明细") : t("展开跳数明细")
                          }
                          className="btn-ghost inline-flex h-7 w-7 items-center justify-center rounded-lg text-[var(--muted)] hover:text-[var(--ink)]"
                        >
                          {expanded ? (
                            <ChevronUp className="h-3.5 w-3.5" />
                          ) : (
                            <ChevronDown className="h-3.5 w-3.5" />
                          )}
                        </button>
                      </td>
                    </tr>

                    {expanded && (
                      <tr className="bg-[var(--diag-surface-subtle)]/55">
                        <td colSpan={colSpan} className="px-3 py-2.5">
                          <HopDetailPanel
                            entry={entry}
                            trace={trace}
                            privateView={privateView}
                          />
                        </td>
                      </tr>
                    )}
                  </React.Fragment>
                );
              })}
            </tbody>
          </table>
        </div>
      )}

      {/* Footer Explanatory Notes (R3 & R5 accuracy guards) */}
      <div className="space-y-1 text-[11px] leading-relaxed text-[var(--muted)]">
        {hasIntermediateLimited && (
          <p className="flex items-start gap-1.5">
            <Info className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--brand-ink)]" />
            <span>{t("中间跳可能限制回复，未响应不代表转发失败。")}</span>
          </p>
        )}
        {hasAnyGeoOrAsn && (
          <p className="pl-5 text-[10.5px] opacity-85">
            {t("逐跳地区与 ASN 基于离线库估计，不能直接等同于 BGP AS Path。")}
          </p>
        )}
      </div>
    </div>
  );
}

function SegmentCard({
  segment,
  side,
  mode,
  trace,
  single,
  privateView,
  backend,
  group,
  colMode,
  onColModeChange,
}: {
  segment?: Segment;
  side: Segment["side"];
  mode: Observation["mode"];
  trace: boolean;
  single: boolean;
  privateView: boolean;
  backend: string;
  group?: string;
  colMode: HopColumnMode;
  onColModeChange: (next: HopColumnMode) => void;
}) {
  const entry = side === "entry";
  const label = single
    ? t(diagnosticLabels[mode])
    : entry
      ? t("入口线路")
      : t("出口线路");

  if (!segment) {
    return (
      <div className="diag-card rounded-2xl p-4">
        <div className="flex items-center justify-between gap-2">
          <h4 className="text-sm font-semibold text-[var(--ink)]">{label}</h4>
          <Badge tone="neutral">{t("未收到该段结果")}</Badge>
        </div>
      </div>
    );
  }

  const dest = segment.destination;
  const destNetwork = dest ? hopNetwork(dest) : undefined;
  const target =
    (privateView && (entry ? segment.address : segment.target)) ||
    (entry ? t("授权节点入口") : t("预设目标"));
  const originLabel = entry ? backend : t("绑定的出口探针");

  const destTone: "ok" | "warn" | "bad" =
    segment.state === "reached"
      ? dest?.received != null && dest.received < dest.sent
        ? "warn"
        : "ok"
      : segment.state === "no_destination_reply"
        ? "warn"
        : "bad";

  const protocolLabel = `IPv${segment.family} ${segment.protocol.toUpperCase()}${
    segment.port ? `:${segment.port}` : ""
  }`;

  return (
    <div className="diag-card min-w-0 space-y-3.5 rounded-2xl p-4">
      {/* Segment Header & Path Diagram */}
      <div className="space-y-2">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-1.5">
            <Badge tone={entry ? "brand" : "info"}>
              {entry ? t("入口段") : t("出口段")}
            </Badge>
            <h4 className="text-sm font-semibold text-[var(--ink)]">{label}</h4>
            {entry && segment.candidate && (
              <Badge tone="warn">{t("候选入口")}</Badge>
            )}
          </div>
          <Badge tone={destTone} dot>
            {labelForSegment(segment)}
          </Badge>
        </div>

        {/* Route Origin -> Target Bar */}
        <div className="diag-card-subtle flex flex-wrap items-center gap-x-2 gap-y-1 rounded-xl px-3 py-2 text-xs">
          <span className="font-semibold text-[var(--ink)]">{originLabel}</span>
          <ArrowRight className="h-3.5 w-3.5 shrink-0 text-[var(--brand)]" />
          <span className="min-w-0 break-all font-mono text-[11.5px] font-medium text-[var(--ink-2)]">
            {target}
          </span>
        </div>

        {/* Protocol / Rounds / Time Pills */}
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-[var(--muted)] tabular-nums">
          <span className="rounded-md border border-[var(--line)] bg-[var(--surface-2)]/60 px-1.5 py-0.5 font-mono font-medium text-[var(--ink-2)]">
            {protocolLabel}
          </span>
          <span>
            {t("轮次")} {num(segment.rounds)} / {num(segment.requested_rounds)}
          </span>
          {segment.started_unix > 0 && (
            <span>
              {new Date(segment.started_unix * 1000).toLocaleString()}
            </span>
          )}
        </div>
      </div>

      {/* Destination Conclusion Card */}
      {dest && (
        <div className="rounded-xl border border-[var(--diag-border-strong)] bg-[var(--brand-soft)]/50 p-3.5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-2 text-[13px]">
              <span className="text-[11px] font-semibold uppercase tracking-wide text-[var(--brand-ink)]">
                {t("终点结论")}
              </span>
              {destNetwork && (destNetwork.country || destNetwork.name) && (
                <Region hop={dest} />
              )}
              {destNetwork?.asn && (
                <ReportASN
                  key={`${group ?? "static"}:dest:${destNetwork.asn}`}
                  asn={destNetwork.asn}
                  group={group}
                />
              )}
            </div>
            {dest.hop > 0 && (
              <span className="font-mono text-[11px] text-[var(--muted)] tabular-nums">
                {t("第 {0} 跳", dest.hop)}
              </span>
            )}
          </div>

          <dl className="mt-2.5 grid grid-cols-2 gap-2 sm:grid-cols-3 tabular-nums">
            <div className="rounded-lg bg-[var(--diag-surface)]/90 px-2.5 py-2">
              <dt className="text-[10.5px] text-[var(--muted)]">
                {trace ? "RTT" : t("平均 RTT")}
              </dt>
              <dd className="mt-0.5 font-mono text-sm font-bold text-[var(--ink)]">
                {dest.received ? ms(hopRTT(dest)) : t("未响应")}
              </dd>
            </div>
            <div className="rounded-lg bg-[var(--diag-surface)]/90 px-2.5 py-2">
              <dt className="text-[10.5px] text-[var(--muted)]">
                {t("响应 / 发送")}
              </dt>
              <dd className="mt-0.5 font-mono text-sm font-bold text-[var(--ink)]">
                {num(dest.received)} / {num(dest.sent)}
              </dd>
            </div>
            {!trace && (
              <div className="col-span-2 rounded-lg bg-[var(--diag-surface)]/90 px-2.5 py-2 sm:col-span-1">
                <dt className="text-[10.5px] text-[var(--muted)]">
                  {t("未响应")}
                </dt>
                <dd
                  className={`mt-0.5 font-mono text-sm font-bold ${lossTextClass(
                    lossTone(!dest.received, dest.loss_pct, dest.received, dest.sent)
                  )}`}
                >
                  {dest.received ? num(dest.loss_pct, "%") : t("未响应")}
                </dd>
              </div>
            )}
          </dl>
        </div>
      )}

      {/* Default-Expanded Interactive Hop Table */}
      <HopTable
        segment={segment}
        trace={trace}
        privateView={privateView}
        group={group}
        colMode={colMode}
        onColModeChange={onColModeChange}
      />
    </div>
  );
}

function Route({
  observation,
  privateView,
  backend,
  nodeName,
  group,
  layout,
  wide,
}: {
  observation: Observation;
  privateView: boolean;
  backend: string;
  nodeName?: string;
  group?: string;
  layout: "workspace" | "drawer";
  wide: boolean;
}) {
  const trace = observation.mode.startsWith("trace_");
  const sides = routeSides(observation.mode);
  const single = sides.length === 1;
  const [colMode, setColMode] = useState<HopColumnMode>(readHopColumnPref);
  const [mobileSideFilter, setMobileSideFilter] = useState<
    "both" | "entry" | "exit"
  >("both");

  const handleColModeChange = useCallback((next: HopColumnMode) => {
    setColMode(next);
    writeHopColumnPref(next);
  }, []);

  const gridClass =
    single || layout === "drawer"
      ? "grid grid-cols-1 gap-4"
      : wide
        ? "grid grid-cols-1 gap-4 lg:grid-cols-2"
        : "grid grid-cols-1 gap-4 xl:grid-cols-2";

  const hideThresholdClass = wide ? "lg:hidden" : "xl:hidden";

  return (
    <div className="space-y-3.5">
      {/* Observation Header Bar */}
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <span className="inline-flex h-7 w-7 items-center justify-center rounded-lg border border-[var(--diag-border-strong)] bg-[var(--brand-soft)] text-[var(--brand-ink)]">
            <Globe className="h-3.5 w-3.5" />
          </span>
          <div>
            <h3 className="text-sm font-semibold text-[var(--ink)]">
              {t(diagnosticLabels[observation.mode])}
            </h3>
            {!single && (
              <p className="text-[11px] text-[var(--muted)]">
                {t("入口与出口为独立观测段，各自计时与编号，不可直接相加。")}
              </p>
            )}
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          {!single && layout === "workspace" && (
            <div
              className={`diag-pill-group ${hideThresholdClass}`}
              role="group"
              aria-label={t("分段显示切换")}
            >
              <button
                type="button"
                data-active={mobileSideFilter === "both"}
                aria-pressed={mobileSideFilter === "both"}
                onClick={() => setMobileSideFilter("both")}
                className="diag-pill"
              >
                {t("全部两段")}
              </button>
              <button
                type="button"
                data-active={mobileSideFilter === "entry"}
                aria-pressed={mobileSideFilter === "entry"}
                onClick={() => setMobileSideFilter("entry")}
                className="diag-pill"
              >
                {t("入口")}
              </button>
              <button
                type="button"
                data-active={mobileSideFilter === "exit"}
                aria-pressed={mobileSideFilter === "exit"}
                onClick={() => setMobileSideFilter("exit")}
                className="diag-pill"
              >
                {t("出口")}
              </button>
            </div>
          )}

          <CopySummaryButton
            observation={observation}
            nodeName={nodeName}
            backend={backend}
            includeHops
          />
        </div>
      </div>

      {/* Segment Cards (side-by-side on desktop for dual-segment) */}
      <div className={gridClass}>
        {sides.map((side) => {
          const segment = observation.segments?.find((s) => s.side === side);
          const hiddenOnNarrow =
            !single &&
            layout === "workspace" &&
            mobileSideFilter !== "both" &&
            mobileSideFilter !== side;
          return (
            <div
              key={side}
              className={
                hiddenOnNarrow
                  ? wide
                    ? "hidden min-w-0 lg:block"
                    : "hidden min-w-0 xl:block"
                  : "min-w-0"
              }
            >
              <SegmentCard
                segment={segment}
                side={side}
                mode={observation.mode}
                trace={trace}
                single={single}
                privateView={privateView}
                backend={backend}
                group={group}
                colMode={colMode}
                onColModeChange={handleColModeChange}
              />
            </div>
          );
        })}
      </div>
    </div>
  );
}

function SampleHealthBar({ data }: { data: Distribution }) {
  const valid = Math.max(0, data.count || 0);
  const timeouts = Math.max(0, data.timeouts || 0);
  const failed = Math.max(0, data.failed || 0);
  const total = valid + timeouts + failed;
  if (total === 0) return null;

  const validPct = (valid / total) * 100;
  const timeoutPct = (timeouts / total) * 100;
  const failedPct = (failed / total) * 100;

  return (
    <div className="space-y-1.5">
      <div
        aria-hidden="true"
        className="flex h-2 w-full overflow-hidden rounded-full bg-[var(--rtt-track-bg)]"
      >
        {validPct > 0 && (
          <div
            className="h-full bg-[var(--ok)] transition-all"
            style={{ width: `${validPct}%` }}
          />
        )}
        {timeoutPct > 0 && (
          <div
            className="h-full bg-[var(--warn)] transition-all"
            style={{ width: `${timeoutPct}%` }}
          />
        )}
        {failedPct > 0 && (
          <div
            className="h-full bg-[var(--bad)] transition-all"
            style={{ width: `${failedPct}%` }}
          />
        )}
      </div>

      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] tabular-nums">
        <span className="inline-flex items-center gap-1 text-[var(--ink-2)]">
          <span className="h-2 w-2 rounded-full bg-[var(--ok)]" />
          {t("有效样本")} <strong>{num(valid)}</strong>
        </span>
        <span className="inline-flex items-center gap-1 text-[var(--muted)]">
          <span className="h-2 w-2 rounded-full bg-[var(--warn)]" />
          {t("超时")} <strong>{num(timeouts)}</strong>
        </span>
        <span className="inline-flex items-center gap-1 text-[var(--muted)]">
          <span className="h-2 w-2 rounded-full bg-[var(--bad)]" />
          {t("失败")} <strong>{num(failed)}</strong>
        </span>
      </div>
    </div>
  );
}

function StabilityRuler({ data }: { data: Distribution }) {
  if (data.median_ms == null && data.p95_ms == null) return null;
  const median = data.median_ms;
  const p95 = data.p95_ms;
  const maxVal = Math.max(median ?? 0, p95 ?? 0, 1);
  const scaleMax = Math.ceil((maxVal * 1.15) / 10) * 10 || maxVal;
  const pct = (v: number) => Math.min(100, Math.max(0, (v / scaleMax) * 100));

  const medPct = median != null ? pct(median) : null;
  const p95Pct = p95 != null ? pct(p95) : null;

  return (
    <div className="diag-card-subtle space-y-2 rounded-xl p-3">
      <div className="flex items-center justify-between text-[11px] text-[var(--muted)] tabular-nums">
        <span>{t("延迟分布标尺")}</span>
        <span>0 — {ms(scaleMax)}</span>
      </div>
      <div className="relative h-5">
        <div className="absolute inset-x-0 top-1/2 h-1.5 -translate-y-1/2 rounded-full bg-[var(--rtt-track-bg)]" />
        {medPct != null && p95Pct != null && p95Pct >= medPct && (
          <div
            className="absolute top-1/2 h-1.5 -translate-y-1/2 rounded-full bg-linear-to-r from-[var(--brand)] to-[var(--brand-2)] opacity-75"
            style={{ left: `${medPct}%`, width: `${Math.max(1.5, p95Pct - medPct)}%` }}
          />
        )}
        {medPct != null && (
          <div
            className="absolute top-1/2 h-3.5 w-3.5 -translate-x-1/2 -translate-y-1/2 rounded-full border-2 border-[var(--diag-surface)] bg-[var(--brand)] shadow-sm"
            style={{ left: `${medPct}%` }}
            title={`${t("中位数")} ${ms(median)}`}
          />
        )}
        {p95Pct != null && (
          <div
            className="absolute top-1/2 h-3.5 w-3.5 -translate-x-1/2 -translate-y-1/2 rounded-full border-2 border-[var(--diag-surface)] bg-[var(--brand-2)] shadow-sm"
            style={{ left: `${p95Pct}%` }}
            title={`P95 ${ms(p95)}`}
          />
        )}
      </div>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-[11px] text-[var(--ink-2)] tabular-nums">
        {median != null && (
          <span className="inline-flex items-center gap-1.5">
            <span className="h-2.5 w-2.5 rounded-full bg-[var(--brand)]" />
            {t("中位数")} <strong>{ms(median)}</strong>
          </span>
        )}
        {p95 != null && (
          <span className="inline-flex items-center gap-1.5">
            <span className="h-2.5 w-2.5 rounded-full bg-[var(--brand-2)]" />
            P95 <strong>{ms(p95)}</strong>
          </span>
        )}
      </div>
    </div>
  );
}

function DistributionCard({
  data,
  title,
  peak,
}: {
  data?: Distribution;
  title: string;
  peak?: number;
}) {
  if (!data || (data.count === 0 && !data.timeouts && !data.failed)) {
    return (
      <div className="diag-card space-y-2 rounded-2xl p-4">
        <div className="flex items-center justify-between gap-2">
          <h4 className="text-xs font-semibold text-[var(--ink)]">{title}</h4>
          <Badge tone="neutral">{t("样本不足")}</Badge>
        </div>
        <p className="text-xs text-[var(--muted)]">
          {t("有效样本不足，无法生成延迟分布。")}
        </p>
      </div>
    );
  }

  const barPct =
    peak && peak > 0 && data.median_ms != null
      ? Math.min(100, Math.max(0, (100 * data.median_ms) / peak))
      : 0;

  return (
    <div className="diag-card space-y-3 rounded-2xl p-4 tabular-nums">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h4 className="text-xs font-semibold text-[var(--ink)]">{title}</h4>
        {data.count === 0 && <Badge tone="warn">{t("无有效样本")}</Badge>}
      </div>

      <SampleHealthBar data={data} />

      <dl className="grid grid-cols-3 gap-2">
        <div className="diag-card-subtle rounded-xl px-2.5 py-2">
          <dt className="text-[10.5px] text-[var(--muted)]">{t("中位数")}</dt>
          <dd className="mt-0.5 font-mono text-sm font-bold text-[var(--ink)]">
            {ms(data.median_ms)}
          </dd>
        </div>
        <div className="diag-card-subtle rounded-xl px-2.5 py-2">
          <dt className="text-[10.5px] text-[var(--muted)]">P95</dt>
          <dd className="mt-0.5 font-mono text-sm font-bold text-[var(--ink)]">
            {ms(data.p95_ms)}
          </dd>
        </div>
        <div className="diag-card-subtle rounded-xl px-2.5 py-2">
          <dt
            className="truncate text-[10.5px] text-[var(--muted)]"
            title={t("相邻有效 RTT 绝对差均值")}
          >
            {t("相邻波动")}
          </dt>
          <dd className="mt-0.5 font-mono text-sm font-bold text-[var(--ink)]">
            {data.variation_ms == null ? t("样本不足") : ms(data.variation_ms)}
          </dd>
        </div>
      </dl>

      {Boolean(peak && data.median_ms != null) && (
        <div className="space-y-1">
          <div className="flex items-center justify-between text-[10.5px] text-[var(--muted)]">
            <span>{t("中位数比例")}</span>
            <span className="font-mono">{ms(data.median_ms)}</span>
          </div>
          <div aria-hidden="true" className="diag-stage-bar">
            <div className="diag-stage-fill" style={{ width: `${barPct}%` }} />
          </div>
        </div>
      )}
    </div>
  );
}

function httpStateTone(
  state?: string
): "ok" | "warn" | "bad" | "info" | "neutral" {
  switch (state) {
    case "complete":
      return "ok";
    case "redirect":
      return "info";
    case "restricted":
      return "warn";
    case "failed":
      return "bad";
    default:
      return "neutral";
  }
}

function Application({
  observation: o,
  backend,
  nodeName,
  direction,
  layout,
}: {
  observation: Observation;
  backend: string;
  nodeName?: string;
  direction: string;
  layout: "workspace" | "drawer";
}) {
  const isLoaded = o.mode === "loaded";
  const isHttp = o.mode === "http_timing";

  const icon = isHttp ? (
    <Timer className="h-3.5 w-3.5" />
  ) : isLoaded ? (
    <Gauge className="h-3.5 w-3.5" />
  ) : (
    <Activity className="h-3.5 w-3.5" />
  );

  const subPhaseEntries = (["dns", "connection", "tls", "wait"] as const).map(
    (key) => {
      const value = o.phases_ms?.[key];
      const observable =
        value != null && Number.isFinite(value) && value >= 0;
      return { key, label: phases[key], value: observable ? value : undefined };
    }
  );
  const ttfbVal =
    o.phases_ms?.ttfb != null &&
    Number.isFinite(o.phases_ms.ttfb) &&
    o.phases_ms.ttfb >= 0
      ? o.phases_ms.ttfb
      : undefined;
  const longestHttp = Math.max(
    ttfbVal ?? 0,
    ...subPhaseEntries.map((item) => item.value ?? 0)
  );

  const loadedPeak = isLoaded
    ? Math.max(o.idle?.median_ms ?? 0, o.load?.median_ms ?? 0)
    : undefined;
  const hasValidLoadedDelta = Boolean(
    isLoaded &&
      o.delta_ms != null &&
      Number.isFinite(o.delta_ms) &&
      o.idle?.count &&
      (o.load?.count ?? 0) >= 2
  );
  const deltaTone: "ok" | "warn" | "bad" | "neutral" = !hasValidLoadedDelta
    ? "neutral"
    : (o.delta_ms ?? 0) <= 15
      ? "ok"
      : (o.delta_ms ?? 0) <= 60
        ? "warn"
        : "bad";

  const appTargetSummary = isHttp
    ? o.http_status != null && o.http_status > 0
      ? t("受控 HTTP 目标 · HTTP {0}", o.http_status)
      : t("受控 HTTP 目标（首次请求分段）")
    : isLoaded
      ? direction === "上传中"
        ? t("空闲 vs 上传负载握手对比")
        : t("空闲 vs 下载负载握手对比")
      : t("多次 TCP 握手延迟分布与波动");

  return (
    <div className="space-y-3.5">
      {/* Header */}
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 items-center gap-2">
          <span className="inline-flex h-7 w-7 shrink-0 items-center justify-center rounded-lg border border-[var(--diag-border-strong)] bg-[var(--brand-soft)] text-[var(--brand-ink)]">
            {icon}
          </span>
          <div className="min-w-0">
            <h3 className="text-sm font-semibold text-[var(--ink)]">
              {t(diagnosticLabels[o.mode])}
              {isLoaded && ` · ${t(direction)}`}
            </h3>
            <p className="truncate text-[11px] text-[var(--muted)]">
              {backend} → {nodeName || t("所选代理节点")} → {appTargetSummary}
            </p>
          </div>
        </div>
        <CopySummaryButton
          observation={o}
          nodeName={nodeName}
          backend={backend}
        />
      </div>

      {/* Visual From → Via → To Path Flow Bar */}
      <div className="flex flex-wrap items-center gap-1.5 rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/55 px-3 py-2 text-[11px]">
        <span className="inline-flex min-w-0 items-center gap-1.5">
          <span className="rounded-md border border-[var(--brand-line)] bg-[var(--brand-soft)] px-1.5 py-0.5 text-[10px] font-semibold text-[var(--brand-ink)]">
            {t("起点")}
          </span>
          <span className="max-w-[180px] truncate font-semibold text-[var(--ink)]">
            {backend}
          </span>
        </span>
        <span aria-hidden="true" className="text-[var(--muted)]">→</span>
        <span className="inline-flex min-w-0 items-center gap-1.5">
          <span className="rounded-md border border-[var(--info-line)] bg-[var(--info-soft)] px-1.5 py-0.5 text-[10px] font-semibold text-[var(--info)]">
            {t("经代理")}
          </span>
          <span className="max-w-[200px] truncate font-semibold text-[var(--ink)]">
            {nodeName || t("所选代理节点")}
          </span>
        </span>
        <span aria-hidden="true" className="text-[var(--muted)]">→</span>
        <span className="inline-flex min-w-0 items-center gap-1.5">
          <span className="rounded-md border border-[var(--ok-line)] bg-[var(--ok-soft)] px-1.5 py-0.5 text-[10px] font-semibold text-[var(--ok)]">
            {isHttp ? t("目标") : isLoaded ? t("对比") : t("探测")}
          </span>
          <span className="truncate font-medium text-[var(--ink-2)]">
            {appTargetSummary}
          </span>
        </span>
      </div>

      {/* Mode 1: HTTP Timing */}
      {isHttp && (
        <div className="diag-card space-y-4 rounded-2xl p-4 tabular-nums">
          <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-[var(--diag-border-strong)] bg-[var(--brand-soft)]/50 px-3.5 py-3">
            <div className="flex flex-wrap items-center gap-2">
              <Badge tone={httpStateTone(o.http_state)} dot>
                {t(httpLabels[o.http_state || ""] || "未知")}
              </Badge>
              {o.http_status != null && o.http_status > 0 && (
                <Badge tone="neutral" className="font-mono">
                  HTTP {o.http_status}
                </Badge>
              )}
              {o.reused && <Badge tone="info">{t("已复用连接")}</Badge>}
            </div>

            <div className="text-right">
              <div className="text-[10.5px] text-[var(--muted)]">
                {t("总首字节时间")} (TTFB)
              </div>
              <div className="font-mono text-lg font-bold text-[var(--brand-ink)]">
                {ttfbVal != null ? ms(ttfbVal) : t("无法观测")}
              </div>
            </div>
          </div>

          {/* Independent Observable Phase Bars */}
          <div className="space-y-2.5">
            {subPhaseEntries.map(({ key, label, value }) => {
              const widthPct =
                value != null && longestHttp > 0
                  ? Math.min(100, Math.max(2, (value / longestHttp) * 100))
                  : 0;
              const sharePct =
                value != null && ttfbVal != null && ttfbVal > 0
                  ? Math.round((value / ttfbVal) * 100)
                  : null;
              const unobservableHint =
                o.reused &&
                (key === "dns" || key === "connection" || key === "tls")
                  ? t("连接已复用，未重新耗时")
                  : key === "dns"
                    ? t("不可观测（可能由代理侧远端解析）")
                    : t("本次不可观测");

              return (
                <div key={key} className="space-y-1">
                  <div className="flex flex-wrap items-baseline justify-between gap-2 text-xs">
                    <span className="font-medium text-[var(--ink)]">
                      {t(label)}
                    </span>
                    {value != null ? (
                      <strong className="font-mono text-[var(--ink)]">
                        {ms(value)}
                        {sharePct != null && (
                          <span className="ml-1.5 text-[10.5px] font-normal text-[var(--muted)]">
                            ({sharePct}%)
                          </span>
                        )}
                      </strong>
                    ) : (
                      <span className="text-[11px] text-[var(--muted)]">
                        {unobservableHint}
                      </span>
                    )}
                  </div>
                  {value != null ? (
                    <div aria-hidden="true" className="diag-stage-bar">
                      <div
                        className="diag-stage-fill"
                        style={{ width: `${widthPct}%` }}
                      />
                    </div>
                  ) : (
                    <div aria-hidden="true" className="rtt-track-empty" />
                  )}
                </div>
              );
            })}
          </div>

          <p className="flex items-start gap-1.5 border-t border-[var(--line)] pt-2.5 text-[11px] leading-relaxed text-[var(--muted)]">
            <Info className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--brand-ink)]" />
            <span>
              {t(
                "总首字节时间（TTFB）与各分段耗时存在包含或并发重叠关系，不可直接简单相加。"
              )}
            </span>
          </p>
        </div>
      )}

      {/* Mode 2: Latency Stability */}
      {o.mode === "stability" && (
        <div className="diag-card space-y-4 rounded-2xl p-4 tabular-nums">
          {!o.idle || o.idle.count === 0 ? (
            <div className="space-y-3">
              {o.idle && <SampleHealthBar data={o.idle} />}
              <p className="rounded-xl border border-[var(--warn-line)] bg-[var(--warn-soft)] px-3.5 py-2.5 text-xs text-[var(--warn)]">
                {t("有效样本不足，无法生成延迟分布。")}
              </p>
            </div>
          ) : (
            <>
              <SampleHealthBar data={o.idle} />

              <dl className="grid grid-cols-1 gap-2.5 sm:grid-cols-3">
                <div className="diag-card-subtle rounded-xl p-3">
                  <dt className="text-[11px] font-medium text-[var(--muted)]">
                    {t("中位数")}
                  </dt>
                  <dd className="mt-1 font-mono text-xl font-bold text-[var(--ink)]">
                    {ms(o.idle.median_ms)}
                  </dd>
                </div>
                <div className="diag-card-subtle rounded-xl p-3">
                  <dt className="text-[11px] font-medium text-[var(--muted)]">
                    P95
                  </dt>
                  <dd className="mt-1 font-mono text-xl font-bold text-[var(--ink)]">
                    {ms(o.idle.p95_ms)}
                  </dd>
                </div>
                <div className="diag-card-subtle rounded-xl p-3">
                  <dt className="text-[11px] font-medium text-[var(--muted)]">
                    {t("相邻有效 RTT 绝对差均值")}
                  </dt>
                  <dd className="mt-1 font-mono text-xl font-bold text-[var(--ink)]">
                    {o.idle.variation_ms == null
                      ? t("样本不足")
                      : ms(o.idle.variation_ms)}
                  </dd>
                  <p className="mt-1 text-[10.5px] leading-snug text-[var(--muted)]">
                    {t("相邻两次有效样本差值的平均，非标准差")}
                  </p>
                </div>
              </dl>

              <StabilityRuler data={o.idle} />
            </>
          )}
        </div>
      )}

      {/* Mode 3: Loaded Latency */}
      {isLoaded && (
        <div className="space-y-3 tabular-nums">
          {/* Hero Delta Card */}
          <div className="diag-card flex flex-wrap items-center justify-between gap-3 rounded-2xl border-[var(--diag-border-strong)] bg-[var(--brand-soft)]/45 px-4 py-3">
            <div className="space-y-0.5">
              <div className="flex items-center gap-1.5 text-xs font-semibold text-[var(--ink)]">
                <span>{t("空闲")}</span>
                <ArrowRight className="h-3.5 w-3.5 text-[var(--brand)]" />
                <span>{t(direction)}</span>
              </div>
              <p className="text-[11px] text-[var(--muted)]">
                {t("负载下中位数相对空闲基准的变化量")}
              </p>
            </div>
            <div className="flex items-center gap-2">
              {hasValidLoadedDelta && (
                <span className={lossTextClass(deltaTone)}>
                  {(o.delta_ms ?? 0) > 1 ? (
                    <TrendingUp className="h-4 w-4" />
                  ) : (o.delta_ms ?? 0) < -1 ? (
                    <TrendingDown className="h-4 w-4" />
                  ) : (
                    <Minus className="h-4 w-4" />
                  )}
                </span>
              )}
              <Badge tone={deltaTone} className="px-3 py-1 font-mono text-xs font-bold">
                {loadedDelta(o)}
              </Badge>
            </div>
          </div>

          {/* Side-by-side Idle vs Active Transfer Comparison */}
          <div
            className={
              layout === "drawer"
                ? "grid grid-cols-1 gap-3"
                : "grid grid-cols-1 gap-3 md:grid-cols-2"
            }
          >
            <DistributionCard
              data={o.idle}
              title={t("空闲基准")}
              peak={loadedPeak}
            />
            <DistributionCard
              data={o.load}
              title={t(direction)}
              peak={loadedPeak}
            />
          </div>

          <p className="text-[11px] text-[var(--muted)]">
            {t("相邻波动为相邻有效 RTT 绝对差均值，并非标准差。")}
          </p>
        </div>
      )}
    </div>
  );
}

export interface DiagnosticReportProps {
  measurements: Measurement[];
  privateView?: boolean;
  group?: string;
  backend: string;
  nodeName?: string;
  layout?: "workspace" | "drawer";
  wide?: boolean;
}

export function DiagnosticReport({
  measurements,
  privateView = false,
  group,
  backend,
  nodeName,
  layout = "drawer",
  wide = false,
}: DiagnosticReportProps) {
  const rendered = measurements.filter((m) => {
    const o = m.diagnostic;
    if (!o || !o.mode || !Object.hasOwn(diagnosticLabels, o.mode)) return false;
    if (
      o.mode === "loaded" &&
      m.item_id === "latency.tcp" &&
      measurements.some(
        (item) =>
          item.item_id.startsWith("bandwidth.") &&
          item.diagnostic?.mode === "loaded"
      )
    ) {
      return false;
    }
    return true;
  });

  if (!rendered.length) return null;

  return (
    <div className="space-y-5">
      {rendered.map((m) => {
        const o = m.diagnostic!;
        const direction = m.item_id.includes("upload")
          ? "上传中"
          : m.item_id.includes("download")
            ? "下载中"
            : "传输中";
        return (
          <section
            key={m.item_id}
            className="min-w-0 text-xs leading-relaxed text-[var(--ink-2)] tabular-nums"
          >
            {routeSides(o.mode).length ? (
              <Route
                observation={o}
                privateView={privateView}
                backend={backend}
                nodeName={nodeName}
                group={group}
                layout={layout}
                wide={wide}
              />
            ) : (
              <Application
                observation={o}
                backend={backend}
                nodeName={nodeName}
                direction={direction}
                layout={layout}
              />
            )}
          </section>
        );
      })}
    </div>
  );
}

export function DiagnosticSummary({
  measurements,
  backend,
  onSelect,
}: {
  measurements?: Measurement[];
  backend: string;
  onSelect: (node: string) => void;
}) {
  const all =
    measurements?.filter((m) => m.backend_id === backend && m.diagnostic?.mode) ??
    [];
  const first = all[0];
  const o = first?.diagnostic;
  if (!o || !Object.hasOwn(diagnosticLabels, o.mode)) return null;
  const total = new Set(all.map((m) => m.node_id)).size;
  return (
    <div className="diag-card flex flex-wrap items-center justify-between gap-2 rounded-xl px-4 py-3 text-xs">
      <span>
        {t(diagnosticLabels[o.mode])} · {t("{0} 个节点", total)}
        {total === 1 &&
          routeSides(o.mode).length > 0 &&
          " · " + routeSummary(o)}
      </span>
      <button
        type="button"
        className="btn-secondary rounded-lg px-3 py-1.5 text-xs font-medium"
        onClick={() => onSelect(first.node_id)}
      >
        {total === 1 ? t("查看诊断详情") : t("查看首个节点")}
      </button>
    </div>
  );
}

/** Retained for backwards-compatible consumers while ComparePage upgrades to full-width RouteDiffPanel. */
export function RouteComparison({
  a,
  b,
  backendA,
  backendB,
}: {
  a?: Observation;
  b?: Observation;
  backendA: string;
  backendB: string;
}) {
  const sides = new Set([
    ...routeSides(a?.mode ?? ""),
    ...routeSides(b?.mode ?? ""),
  ]);
  const [colMode, setColMode] = useState<HopColumnMode>("compact");
  return (
    <div className="mt-2 min-w-44 space-y-2 whitespace-normal text-xs font-normal">
      {[...sides].map((side) => {
        const left = a?.segments?.find((s) => s.side === side);
        const right = b?.segments?.find((s) => s.side === side);
        const label = side === "entry" ? t("入口线路") : t("出口线路");
        if (!left || !right) {
          return (
            <p key={side}>
              {label} · {t("缺少同段观测")}
            </p>
          );
        }
        if (!sameConditions(left, right, backendA, backendB)) {
          return (
            <p key={side}>
              {label} · {t("测量条件不同或无法核对，不计算变化。")}
            </p>
          );
        }
        const changed = changedHops(left, right);
        return (
          <div key={side} className="diag-card space-y-2 rounded-xl p-3">
            <div className="font-semibold text-[var(--brand-ink)]">
              {label} · {t("{0} 个跳号的观测值变化", changed.length)}
            </div>
            <p>
              {labelForSegment(left)} → {labelForSegment(right)}
            </p>
            <p>
              {t("平均 RTT")} {ms(hopRTT(left.destination))} →{" "}
              {ms(hopRTT(right.destination))}
            </p>
            {changed.length > 0 && (
              <p>
                {t("变化跳号")} {changed.join(", ")}
              </p>
            )}
            <p className="text-[var(--muted)]">
              {t("仅对照同一跳号的观测值，不能据此判断路由器身份。")}
            </p>
            {[left, right].map((segment, index) => (
              <div className="mt-2" key={index}>
                <strong>
                  {index ? "B" : "A"} · {num(segment.rounds)} /{" "}
                  {num(segment.requested_rounds)}
                </strong>
                <HopTable
                  segment={segment}
                  trace={Boolean((index ? b : a)?.mode.startsWith("trace_"))}
                  colMode={colMode}
                  onColModeChange={setColMode}
                />
              </div>
            ))}
          </div>
        );
      })}
    </div>
  );
}
