import React from "react";
import { ChevronDown } from "lucide-react";
import { FlagSprite } from "@/components/FlagText";
import { ReportASN } from "./ReportASN";
import { t } from "@/i18n";
import {
  diagnosticLabels, groupHops, hopNetwork, hopRTT, changedHops, sameConditions, labelForSegment, routeSides, routeSummary,
  diagnosticNumber as num, diagnosticMs as ms, phases, httpLabels, loadedDelta,
  type Distribution, type Hop, type Observation, type Segment,
} from "@/lib/diagnostics";
import type { Measurement } from "@/types/api";

function Region({ hop }: { hop: Hop }) {
  const { country, name } = hopNetwork(hop);
  return <span className="inline-flex min-w-0 items-center gap-1.5 align-middle font-semibold text-[var(--ink)]">
    {country && <FlagSprite code={country} />}
    <span className="truncate" title={name}>{name}</span>
  </span>;
}

function LatencyRange({ hop, peak }: { hop: Hop; peak: number }) {
  const avg = hopRTT(hop);
  if (avg == null) return null;
  const pos = (v: number) => Math.min(100, Math.max(0, v * 100 / peak));
  const low = pos(hop.best_ms ?? avg);
  const high = pos(hop.worst_ms ?? avg);
  return <span aria-hidden className="relative mx-1 block h-0.5 rounded-full bg-[var(--line)]">
    {high > low && <span className="absolute -top-0.5 h-1.5 rounded-full bg-[var(--brand)] opacity-60"
      style={{ left: low + "%", width: high - low + "%" }} />}
    <span className="absolute -top-0.5 size-1.5 -translate-x-1/2 rounded-full bg-[var(--brand-ink)]"
      style={{ left: pos(avg) + "%" }} />
  </span>;
}

function HopTable({ segment, trace, privateView, group }: {
  segment: Segment; trace: boolean; privateView?: boolean; group?: string;
}) {
  const groups = groupHops(segment);
  if (!groups.size) return null;
  const peak = Math.max(0.001, ...(segment.hops ?? []).map(h => Math.max(hopRTT(h) ?? 0, h.worst_ms ?? 0)));
  const limited = segment.hops?.some(h => h.hop !== segment.destination?.hop && (h.received === 0 || (h.loss_pct ?? 0) > 0));
  return (
    <details className="mt-1">
      <summary className="cursor-pointer py-2 font-semibold text-[var(--brand-ink)]">{t("逐跳观测（{0} 跳）", groups.size)}</summary>
      <div className="flex flex-wrap justify-between gap-x-2 text-[11px] text-[var(--muted)]">
        <span>IPv{segment.family} {segment.protocol.toUpperCase()}{segment.port ? "/" + segment.port : ""}
          {" · "}{num(segment.rounds)} / {num(segment.requested_rounds)} {t("轮")}</span>
        <span>{trace ? "RTT" : t("平均 RTT")}</span>
      </div>
      <div className="divide-y divide-[var(--line)]">
        {[...groups].flatMap(([number, hops]) => hops.map((h, i) => {
          const { asn, name } = hopNetwork(h);
          const details = privateView && !h.local_network ? [h.detail, h.organization].filter(Boolean).join(" · ") : "";
          const aliases = h.responders?.filter(v => /^H[0-9]{1,4}$/.test(v)).join(" / ");
          const replies = num(h.received) + " / " + num(h.sent);
          const key = number + "-" + i;
          if (!h.received) return <div key={key} className="flex min-h-10 items-center gap-2 text-[var(--muted)]">
            <span className="w-4 text-center">{number}</span>
            <span>{name}</span><span className="ml-auto">{replies}</span>
          </div>;
          return (
            <details key={key} className="group/hop">
              <summary className="flex cursor-pointer list-none items-center gap-2 py-2 [&::-webkit-details-marker]:hidden">
                <span className="w-4 shrink-0 text-center text-[var(--muted)]">{number}</span>
                <span className="min-w-0 flex-1">
                  <Region hop={h} />
                  <span className="block truncate text-[11px] text-[var(--muted)]">
                    {[asn && "AS" + asn, aliases].filter(Boolean).join(" · ")}
                  </span>
                </span>
                <span className="w-[22%]"><LatencyRange hop={h} peak={peak} /></span>
                <span className="min-w-15 shrink-0 text-right">
                  <strong className="text-[13px] text-[var(--ink)]">{ms(hopRTT(h))}</strong>
                  {!trace && <span className="block text-[11px] text-[var(--muted)]">{replies}</span>}
                </span>
                <ChevronDown size={13} className="shrink-0 text-[var(--muted)] group-open/hop:rotate-180" />
              </summary>
              <div className="mb-2 space-y-2 rounded-lg bg-[var(--surface-2)]/60 p-2">
                {(details || (privateView && asn && group !== undefined)) && (
                  <div className="flex flex-wrap items-center gap-x-2 break-words">
                    {asn && <ReportASN key={JSON.stringify([group, asn])} asn={asn} group={group} />}
                    {details && <span className="min-w-0">{details}</span>}
                  </div>
                )}
                <dl className="grid grid-cols-2 gap-2">
                  <Metric label={t("响应 / 发送")} value={replies} />
                  {!trace && <>
                    <Metric label={t("未响应")} value={num(h.loss_pct, "%")} />
                    <Metric label={t("最近")} value={ms(h.last_ms)} />
                    <Metric label={t("标准差")} value={ms(h.stddev_ms)} />
                    <Metric label={t("最佳")} value={ms(h.best_ms)} />
                    <Metric label={t("最差")} value={ms(h.worst_ms)} />
                  </>}
                </dl>
              </div>
            </details>
          );
        }))}
      </div>
      {limited && <p className="mt-1 text-[11px] text-[var(--muted)]">{t("中间跳可能限制回复，未响应不代表转发失败。")}</p>}
      {segment.started_unix > 0 && <p className="text-[11px] text-[var(--muted)]">{new Date(segment.started_unix * 1000).toLocaleString()}</p>}
    </details>
  );
}

function Route({ observation, privateView, backend, group }: {
  observation: Observation; privateView: boolean; backend: string; group?: string;
}) {
  const trace = observation.mode.startsWith("trace_");
  const sides = routeSides(observation.mode);
  const single = sides.length === 1;
  return (
    <>
      {sides.map(side => {
        const segment = observation.segments?.find(s => s.side === side);
        const entry = side === "entry";
        const label = single ? t(diagnosticLabels[observation.mode]) : t(entry ? "入口线路" : "出口线路");
        if (!segment) return <p key={side}>{label} · {t("未收到该段结果")}</p>;
        const dest = segment.destination;
        const network = dest && hopNetwork(dest);
        const target = privateView && (entry ? segment.address : segment.target)
          || t(entry ? "授权节点入口" : "预设目标");
        return (
          <div key={side} className={single ? "space-y-1" : "space-y-1 border-t border-[var(--line)] pt-3"}>
            <div className="flex flex-wrap items-baseline justify-between gap-x-2">
              {single ? <h3 className="text-sm font-semibold text-[var(--ink)]">{label}</h3>
                : <h4 className="text-[13px] font-semibold text-[var(--ink)]">{label}</h4>}
              <span className={segment.state === "reached" && !dest?.loss_pct ? "text-[var(--brand-ink)]" : "text-[var(--warn)]"}>{labelForSegment(segment)}</span>
            </div>
            <p className="break-words text-[var(--muted)]">{entry ? backend : t("绑定的出口探针")} → {target}
              {entry && segment.candidate && " · " + t("候选入口")}</p>
            {dest && (
              <div className="mt-2 rounded-xl bg-[var(--brand-soft)] px-3 py-2">
                {(network?.country || network?.asn) && <div className="mb-2 flex flex-wrap items-center gap-x-2 text-[13px]">
                  <Region hop={dest} />
                  {network.asn && <ReportASN asn={network.asn} key={JSON.stringify([group, network.asn])} group={privateView ? group : undefined} />}
                </div>}
                <dl className="flex flex-wrap justify-between gap-x-2 gap-y-1">
                  <Metric label={trace ? "RTT" : t("平均 RTT")} value={ms(hopRTT(dest))} />
                  <Metric label={t("响应 / 发送")} value={num(dest.received) + " / " + num(dest.sent)} />
                  {!trace && <Metric label={t("未响应")} value={num(dest.loss_pct, "%")} />}
                </dl>
              </div>
            )}
            <HopTable segment={segment} trace={trace} privateView={privateView} group={group} />
          </div>
        );
      })}
    </>
  );
}

function Metric({label, value}: {label: string; value: string}) {
  return <div><dt className="text-[var(--muted)]">{label}</dt>
    <dd className="text-sm font-semibold text-[var(--ink)]">{value}</dd></div>;
}

function DistributionView({ data, title, peak }: { data?: Distribution; title: string; peak?: number }) {
  if (!data) return <p>{title} · {t("样本不足")}</p>;
  return (
    <div className="space-y-2 border-t border-[var(--line)] pt-2">
      <div className="flex flex-wrap items-center justify-between gap-x-2">
        <strong>{title}</strong>
        <span className="text-[11px] text-[var(--muted)]">{t("有效样本")} {num(data.count)}
          {!!data.timeouts && " · " + t("超时") + " " + num(data.timeouts)}
          {!!data.failed && " · " + t("失败") + " " + num(data.failed)}</span>
      </div>
      <dl className="grid grid-cols-3 gap-2">
        <Metric label={t("中位数")} value={ms(data.median_ms)} />
        <Metric label="P95" value={ms(data.p95_ms)} />
        <Metric label={t("相邻波动")} value={data.variation_ms == null ? t("样本不足") : ms(data.variation_ms)} />
      </dl>
      {!!peak && data.median_ms != null && <DurationBar value={data.median_ms} peak={peak} />}
    </div>
  );
}

function DurationBar({ value, peak }: { value: number; peak: number }) {
  return <div aria-hidden className="h-1.5 overflow-hidden rounded-full bg-[var(--line)]">
    <div className="h-full rounded-full bg-linear-to-r from-[var(--brand)] to-[var(--brand-2)]"
      style={{ width: (peak ? Math.min(100, Math.max(0, 100 * value / peak)) : 0) + "%" }} />
  </div>;
}

function Application({ observation: o, backend, direction }: { observation: Observation; backend: string; direction: string }) {
  const loaded = o.mode === "loaded";
  const peak = loaded ? Math.max(o.idle?.median_ms ?? 0, o.load?.median_ms ?? 0) : undefined;
  const timings = Object.entries(phases).flatMap(([key, label]) => {
    const value = o.phases_ms?.[key];
    return value != null && Number.isFinite(value) && value >= 0 ? [{key, label, value}] : [];
  });
  const longest = Math.max(0, ...timings.map(item => item.value));
  return (
    <>
      <p className="text-[var(--muted)]">{backend} → {t("经所选节点访问受控服务")}</p>
      {o.mode === "http_timing" ? (
        <>
          <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl bg-[var(--brand-soft)] p-3">
            <span>{t(httpLabels[o.http_state || ""] || "未知")} {o.http_status ? "HTTP " + o.http_status : ""}
              {o.reused && " · " + t("已复用连接")}</span>
            {o.phases_ms?.ttfb != null && <strong className="text-sm text-[var(--brand-ink)]">TTFB {ms(o.phases_ms.ttfb)}</strong>}
          </div>
          {timings.filter(item => item.key !== "ttfb").map(({key, label, value}) => (
            <div key={key} className="space-y-1.5">
              <div className="flex justify-between gap-2"><span>{t(label)}</span><strong>{ms(value)}</strong></div>
              <DurationBar value={value} peak={longest} />
            </div>
          ))}
        </>
      ) : (
        <>
          {loaded && <div className="flex flex-wrap items-center justify-between gap-1 rounded-xl bg-[var(--brand-soft)] px-3 py-2">
            <span>{t("中位数增量")}</span><strong className="text-sm text-[var(--brand-ink)]">{loadedDelta(o)}</strong>
          </div>}
          <DistributionView data={o.idle} title={t(loaded ? "空闲" : "握手延迟")} peak={peak} />
          {loaded && <DistributionView data={o.load} title={t(direction)} peak={peak} />}
        </>
      )}
    </>
  );
}

export function DiagnosticReport({ measurements, privateView = false, group, backend }: {
  measurements: Measurement[]; privateView?: boolean; group?: string; backend: string;
}) {
  return <>{measurements.map(m => {
    const o = m.diagnostic;
    if (!o || !o.mode || !Object.hasOwn(diagnosticLabels, o.mode)) return null;
    if (o.mode === "loaded" && m.item_id === "latency.tcp" &&
        measurements.some(item => item.item_id.startsWith("bandwidth.") && item.diagnostic?.mode === "loaded")) return null;
    return (
      <section key={m.item_id} className="min-w-0 space-y-3 py-2 text-xs leading-relaxed text-[var(--ink-2)] tabular-nums">
        {routeSides(o.mode).length !== 1 && (
          <h3 className="text-sm font-semibold text-[var(--ink)]">{t(diagnosticLabels[o.mode])}</h3>
        )}
        {routeSides(o.mode).length
          ? <Route observation={o} privateView={privateView} backend={backend} group={group} />
          : <Application observation={o} backend={backend} direction={m.item_id.includes("upload") ? "上传中" : m.item_id.includes("download") ? "下载中" : "传输中"} />}
      </section>
    );
  })}</>;
}

export function DiagnosticSummary({ measurements, backend, onSelect }: {
  measurements?: Measurement[]; backend: string; onSelect: (node: string) => void;
}) {
  const all = measurements?.filter(m => m.backend_id === backend && m.diagnostic?.mode) ?? [];
  const first = all[0];
  const o = first?.diagnostic;
  if (!o || !Object.hasOwn(diagnosticLabels, o.mode)) return null;
  const total = new Set(all.map(m => m.node_id)).size;
  return (
    <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-[var(--line)] bg-[var(--surface)] px-4 py-3 text-xs">
      <span>{t(diagnosticLabels[o.mode])} · {t("{0} 个节点", total)}
        {total === 1 && routeSides(o.mode).length > 0 && " · " + routeSummary(o)}
      </span>
      <button type="button" className="btn-secondary rounded-lg px-3 py-2" onClick={() => onSelect(first.node_id)}>
        {total === 1 ? t("查看诊断详情") : t("查看首个节点")}
      </button>
    </div>
  );
}

export function RouteComparison({ a, b, backendA, backendB }: {
  a?: Observation; b?: Observation; backendA: string; backendB: string;
}) {
  const sides = new Set([...routeSides(a?.mode ?? ""), ...routeSides(b?.mode ?? "")]);
  return (
    <div className="mt-2 min-w-44 space-y-2 whitespace-normal text-xs font-normal">
      {[...sides].map(side => {
        const left = a?.segments?.find(s => s.side === side);
        const right = b?.segments?.find(s => s.side === side);
        const label = t(side === "entry" ? "入口线路" : "出口线路");
        if (!left || !right) return <p key={side}>{label} · {t("缺少同段观测")}</p>;
        if (!sameConditions(left, right, backendA, backendB)) {
          return <p key={side}>{label} · {t("测量条件不同或无法核对，不计算变化。")}</p>;
        }
        const changed = changedHops(left, right);
        return (
          <details key={side}>
            <summary className="cursor-pointer text-[var(--brand-ink)]">
              {label} · {t("{0} 个跳号的观测值变化", changed.length)}
            </summary>
            <p>{labelForSegment(left)} → {labelForSegment(right)}</p>
            <p>{t("平均 RTT")} {ms(hopRTT(left.destination))} → {ms(hopRTT(right.destination))}</p>
            {changed.length > 0 && <p>{t("变化跳号")} {changed.join(", ")}</p>}
            <p className="text-[var(--muted)]">{t("仅对照同一跳号的观测值，不能据此判断路由器身份。")}</p>
            {[left, right].map((segment, index) => (
              <div className="mt-2" key={index}>
                <strong>{index ? "B" : "A"} · {num(segment.rounds)} / {num(segment.requested_rounds)}</strong>
                <HopTable segment={segment} trace={Boolean((index ? b : a)?.mode.startsWith("trace_"))} />
              </div>
            ))}
          </details>
        );
      })}
    </div>
  );
}
