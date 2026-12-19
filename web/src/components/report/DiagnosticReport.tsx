import React from "react";
import { t } from "@/i18n";
import {
  diagnosticLabels, groupHops, changedHops, sameConditions, labelForSegment, routeSides, routeSummary,
  diagnosticNumber as num, diagnosticMs as ms, phases, httpLabels, loadedDelta,
  type Distribution, type Hop, type Observation, type Segment,
} from "@/lib/diagnostics";
import type { Measurement } from "@/types/api";

function rtt(h: Hop, key: "last_ms" | "avg_ms" | "best_ms" | "worst_ms" | "stddev_ms") {
  return h.received ? num(h[key]) : "—";
}
function HopTable({ segment, trace }: { segment: Segment; trace: boolean }) {
  const groups = groupHops(segment);
  if (!groups.size) return null;
  const limited = segment.hops?.some(h => h.received === 0 || (h.loss_pct ?? 0) > 0);
  return (
    <details className="mt-2">
      <summary className="cursor-pointer font-semibold text-[var(--brand-ink)]">{t("逐跳观测（{0} 跳）", groups.size)}</summary>
      {limited && <p className="my-1">{t("中间跳可能限制回复，未响应不代表转发失败。")}</p>}
      <p className="my-1">{t("同一跳的多行是不同应答。代号仅在本段有效，RTT 单位为毫秒。")}</p>
      <div className="max-h-72 overflow-auto rounded-lg border border-[var(--line)]" tabIndex={0}>
        <table className="w-full whitespace-nowrap text-right tabular-nums [&_td]:px-2 [&_td]:py-1.5 [&_th]:px-2 [&_th]:py-2">
          <thead className="sticky top-0 z-10 bg-[var(--surface-2)]">
            <tr>{["跳号","应答","发送","收到", ...(trace ? [] : ["未响应"]), "最近","平均","最佳","最差","标准差"].map(label =>
              <th key={label}>{t(label)}</th>)}</tr>
          </thead>
          <tbody>
            {[...groups].map(([number, hops]) => hops.map((h, i) => (
              <tr key={number + "-" + i} className="border-t border-[var(--line)]">
                <th className="sticky left-0 bg-[var(--surface)]">{number}</th>
                <td>{h.responders?.filter(v => /^H[0-9]{1,4}$/.test(v)).join(" / ") || t("未知")}</td>
                <td>{num(h.sent)}</td><td>{num(h.received)}</td>
                {!trace && <td>{num(h.loss_pct, "%")}</td>}
                <td>{rtt(h, "last_ms")}</td><td>{rtt(h, "avg_ms")}</td>
                <td>{rtt(h, "best_ms")}</td><td>{rtt(h, "worst_ms")}</td><td>{rtt(h, "stddev_ms")}</td>
              </tr>
            )))}
          </tbody>
        </table>
      </div>
    </details>
  );
}

function Route({ observation, privateView, backend }: { observation: Observation; privateView: boolean; backend: string }) {
  const trace = observation.mode.startsWith("trace_");
  return (
    <>
      {routeSides(observation.mode).map(side => {
        const segment = observation.segments?.find(s => s.side === side);
        const entry = side === "entry";
        const label = t(entry ? "入口线路" : "出口线路");
        if (!segment) return <p key={side}>{label} · {t("未收到该段结果")}</p>;
        const dest = segment.destination;
        const target = privateView && (entry ? segment.address : segment.target)
          || t(entry ? "授权节点入口" : "预设目标");
        return (
          <div key={side} className="space-y-1.5 border-t border-[var(--line)] pt-2">
            <h4 className="font-semibold">{label} · {labelForSegment(segment)}</h4>
            <p className="break-all">{entry ? backend : t("绑定的出口探针")} → {target}</p>
            {dest && (
              <p className="tabular-nums">
                {t("终点收到 / 发送")} {num(dest.received)} / {num(dest.sent)}
                {!trace && <> · {t("未响应")} {num(dest.loss_pct, "%")}</>}
                {" · "}{t("平均 RTT")} {ms(dest.received ? dest.avg_ms : undefined)}
              </p>
            )}
            <p className="text-[var(--muted)]">
              IPv{segment.family} · {segment.protocol.toUpperCase()}{segment.port ? " " + segment.port : ""}
              {" · "}{t("已测 / 计划轮次")} {num(segment.rounds)} / {num(segment.requested_rounds)}
              {segment.started_unix > 0 && " · " + new Date(segment.started_unix * 1000).toLocaleString()}
            </p>
            {entry && segment.candidate && <p>{t("本次测量使用候选入口，可能与业务连接不同。")}</p>}
            {!entry && <p>{t("仅代表探针所在网络，不保证与实际出口相同。")}</p>}
            <HopTable segment={segment} trace={trace} />
          </div>
        );
      })}
      <p className="text-[var(--muted)]">
        {trace && t("单轮快照不能推断长期丢包。")}
        {t("各段独立观测，不能相加或推断隧道、回程及应用可用性。")}
      </p>
    </>
  );
}

function DistributionView({ data, title }: { data?: Distribution; title: string }) {
  if (!data) return <p>{title} · {t("样本不足")}</p>;
  return (
    <div className="space-y-1">
      <strong>{title}</strong>
      <p>{t("有效样本")} {num(data.count)} · {t("超时")} {num(data.timeouts)} · {t("失败")} {num(data.failed)}</p>
      <p>{t("中位数")} {ms(data.median_ms)} · P95 {ms(data.p95_ms)}</p>
      <p>{t("相邻有效 RTT 绝对差均值")} {data.variation_ms == null ? t("样本不足") : ms(data.variation_ms)}</p>
    </div>
  );
}

function Application({ observation: o, backend, direction }: { observation: Observation; backend: string; direction: string }) {
  return (
    <>
      <p>{backend} → {t("经所选节点访问受控服务")}</p>
      {o.mode === "http_timing" ? (
        <>
          <p>{t(httpLabels[o.http_state || ""] || "未知")} {o.http_status ? "HTTP " + o.http_status : ""} {o.reused && t("已复用连接")}</p>
          <dl className="grid grid-cols-2 gap-2">
            {Object.entries(phases).map(([key, label]) => (
              <div key={key}><dt className="text-[var(--muted)]">{t(label)}</dt><dd>{ms(o.phases_ms?.[key])}</dd></div>
            ))}
          </dl>
          <p>{t("连接可能包含 DNS 和 TLS。首字节总耗时不与各阶段相加。复用连接、代理端解析或请求中断时，部分阶段不可见。")}</p>
        </>
      ) : (
        <>
          <DistributionView data={o.idle} title={t(o.mode === "loaded" ? "空闲" : "握手延迟")} />
          {o.mode === "loaded" && (
            <>
              <DistributionView data={o.load} title={t(direction)} />
              <p>{t("中位数增量")} {loadedDelta(o)}</p>
            </>
          )}
        </>
      )}
    </>
  );
}

export function DiagnosticReport({ measurements, privateView = false, backend }: {
  measurements: Measurement[]; privateView?: boolean; backend: string;
}) {
  return <>{measurements.map(m => {
    const o = m.diagnostic;
    if (!o || !o.mode || !Object.hasOwn(diagnosticLabels, o.mode)) return null;
    if (o.mode === "loaded" && m.item_id === "latency.tcp" &&
        measurements.some(item => item.item_id.startsWith("bandwidth.") && item.diagnostic?.mode === "loaded")) return null;
    return (
      <section key={m.item_id} className="space-y-2 rounded-xl border border-[var(--line)] p-3 text-xs leading-relaxed text-[var(--ink-2)] tabular-nums">
        <h3 className="text-sm font-semibold text-[var(--ink)]">{t(diagnosticLabels[o.mode])}</h3>
        {routeSides(o.mode).length
          ? <Route observation={o} privateView={privateView} backend={backend} />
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
            <p>{t("平均 RTT")} {ms(left.destination?.avg_ms)} → {ms(right.destination?.avg_ms)}</p>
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
