import { getLang, t } from "../i18n/index.ts";

export const modes = ["mtr_entry", "mtr_exit", "mtr_both", "trace_entry", "trace_exit", "trace_both", "stability", "loaded", "http_timing"] as const;
export type DiagnosticMode = typeof modes[number] | "";
export interface Limits {
  family: number;
  protocol: string;
  port?: number;
  rounds: number;
  hops: number;
  timeout_seconds: number;
  max_nodes: number;
}
export interface DiagnosticBudget {
  latency_samples?: number;
  single_timeout_seconds?: number;
  timeout_seconds?: number;
  download_seconds?: number;
  upload_seconds?: number;
}
export interface Offer extends Limits {
  version?: string;
  defaults?: DiagnosticBudget;
  unavailable_items?: string[];
  entry: boolean;
  exit: boolean;
  target?: string;
  entry_reason?: string;
  exit_reason?: string;
  unavailable?: string;
}
export interface DiagnosticBackend {
  id: string;
  name?: string;
  state?: string;
  diagnostics?: Offer;
  unavailableItems?: string[];
}
export interface Hop {
  hop: number;
  country?: string;
  asn?: number;
  local_network?: boolean;
  detail?: string;
  organization?: string;
  responders?: string[];
  sent: number;
  received?: number;
  loss_pct?: number;
  last_ms?: number;
  avg_ms?: number;
  best_ms?: number;
  worst_ms?: number;
  stddev_ms?: number;
}
export interface Segment {
  side: "entry" | "exit";
  origin: string;
  target: string;
  condition?: string;
  address?: string;
  family: number;
  protocol: string;
  port?: number;
  started_unix: number;
  rounds: number;
  requested_rounds?: number;
  state: string;
  candidate?: boolean;
  destination?: Hop;
  hops?: Hop[];
}
export interface Distribution {
  count: number;
  timeouts?: number;
  failed: number;
  median_ms?: number;
  p95_ms?: number;
  variation_ms?: number;
}
export interface Observation {
  mode: DiagnosticMode;
  segments?: Segment[];
  idle?: Distribution;
  load?: Distribution;
  delta_ms?: number;
  phases_ms?: Record<string, number>;
  reused?: boolean;
  http_state?: string;
  http_status?: number;
}
export const diagnosticLabels: Record<DiagnosticMode, string> = {
  "": "普通测试", mtr_entry: "MTR · 入口线路", mtr_exit: "MTR · 出口线路",
  mtr_both: "MTR · 两段对照", trace_entry: "快速跟踪 · 入口线路",
  trace_exit: "快速跟踪 · 出口线路", trace_both: "快速跟踪 · 两段对照",
  stability: "延迟稳定性", loaded: "负载延迟", http_timing: "HTTP 分段耗时",
};
const reasons: Record<string, string> = {
  worker_unsupported: "执行端不支持高级测试",
  worker_unreachable: "无法连接执行端",
  no_authorized_entry: "未授权节点入口",
  no_probe: "未绑定出口探针",
  probe_unavailable: "出口探针离线或绑定失效",
  mtr_unavailable: "未安装可用的 MTR 工具",
  mode_unsupported: "地址族、协议或端口不匹配",
  permission_denied: "执行组件权限不足",
  json_unavailable: "工具不支持 JSON 结果",
  invalid_report: "无法读取观测结果",
  unauthorized_entry: "入口未获授权或解析已变化",
  unauthorized_target: "诊断目标未获授权",
  mtr_failed: "工具执行失败",
  timeout: "观测超时",
  canceled: "已取消",
  unavailable: "当前不可用",
};
export function diagnosticReason(code?: string) {
  return t(code && Object.hasOwn(reasons, code) ? reasons[code] : "当前不可用");
}

export function diagnosticReviewLink(
  task: { task_id: string; diagnostic_mode?: DiagnosticMode; actor_id: string; ephemeral?: boolean }, actor?: string
) {
  if (!task.diagnostic_mode || task.ephemeral || !actor || actor !== task.actor_id) return "";
  return `#task/${encodeURIComponent(task.task_id)}?review=diagnostic`;
}

export function routeSides(mode: DiagnosticMode): Segment["side"][] {
  if (mode.endsWith("_both")) return ["entry", "exit"];
  if (mode.endsWith("_entry")) return ["entry"];
  if (mode.endsWith("_exit")) return ["exit"];
  return [];
}
export function diagnosticItems(mode: DiagnosticMode, items: string[]) {
  if (!mode) return items;
  if (routeSides(mode).length) return ["diagnostics.route"];
  if (mode === "http_timing") return ["connectivity.http"];
  const directions = ["bandwidth.download", "bandwidth.upload"].filter(id => items.includes(id));
  return mode === "loaded" ? ["latency.tcp", ...directions] : ["latency.tcp"];
}

export function diagnosticBlock(mode: DiagnosticMode, backends: DiagnosticBackend[], items: string[], count?: number) {
  if (!mode) return "";
  if (!backends.length) return t("请先选择测速后端");
  if (mode === "loaded" && diagnosticItems(mode, items).length < 2)
    return t("负载延迟需先选择下载或上传，不会自动添加流量测试。");
  const sides = routeSides(mode);
  const required = sides.length ? [] : diagnosticItems(mode, items);
  for (const b of backends) {
    const o = b.diagnostics;
    const missing = required.find(id =>
      b.unavailableItems?.includes(id) || o?.unavailable_items?.includes(id));
    let message = "";
    if (b.state === "offline") message = diagnosticReason("worker_unreachable");
    else if (!o) message = t("未启用高级测试");
    else if (o.unavailable) message = diagnosticReason(o.unavailable);
    else if (!o.version) message = t("请刷新以获取最新诊断配置");
    else if (missing) message = t("所需项目不可用：{0}", missing);
    else if (count !== undefined && count > o.max_nodes) message = t("超出 {0} 个节点上限", o.max_nodes);
    else if (sides.includes("entry") && !o.entry) message = diagnosticReason(o.entry_reason);
    else if (sides.includes("exit") && !o.exit) message = diagnosticReason(o.exit_reason);
    if (message) return (b.name || b.id) + " · " + message;
  }
  return "";
}

const applicationItems = ["latency.tcp", "connectivity.http", "bandwidth.download", "bandwidth.upload"];

export function diagnosticBackends(ids: string[], catalog: DiagnosticBackend[] = [],
  offered?: readonly { id: string; enabled: boolean }[], matrix?: Record<string, Record<string, string>>
): DiagnosticBackend[] {
  return ids.map(id => {
    const host = catalog.find(b => b.id === id) ?? { id };
    if (!offered && !matrix) return host;
    const unavailableItems = applicationItems.filter(item => {
      const status = matrix?.[id]?.[item];
      if (status) return status === "unavailable";
      return offered ? !offered.some(o => o.id === item && o.enabled) : false;
    });
    return { ...host, unavailableItems };
  });
}

export function diagnosticVersions(hosts: DiagnosticBackend[]) {
  return Object.fromEntries(hosts.map(b => [b.id, b.diagnostics?.version ?? ""]));
}

export function diagnosticBudget(offer: Offer, params?: DiagnosticBudget) {
  const value = (key: keyof DiagnosticBudget) => params?.[key] || offer.defaults?.[key];
  return {
    samples: value("latency_samples"), single: value("single_timeout_seconds"), timeout: value("timeout_seconds"),
    download: value("download_seconds"), upload: value("upload_seconds"),
  };
}
export function labelForSegment(s: Segment) {
  if (s.state === "no_destination_reply") return t("本次未收到终点响应");
  if (s.state === "reached") {
    const d = s.destination;
    return t(d?.received != null && d.received < d.sent ? "终点部分响应" : "终点已响应");
  }
  return diagnosticReason(s.state);
}
export function routeSummary(o: Observation) {
  const sides = routeSides(o.mode);
  return sides.map(side => {
    const s = o.segments?.find(x => x.side === side);
    return t(side === "entry" ? "入口" : "出口") + " · " + (s ? labelForSegment(s) : t("未收到该段结果"));
  }).join(" / ");
}

// Hop aliases belong to a single observation. Never infer router identity across reports.
export function sameConditions(a: Segment, b: Segment, backendA: string, backendB: string) {
  return Boolean(backendA && backendA === backendB && a.condition && a.condition === b.condition &&
    a.side === b.side && a.origin === b.origin && a.target === b.target &&
    a.family === b.family && a.protocol === b.protocol && (a.port || 0) === (b.port || 0));
}

export function hopRTT(h?: Hop) {
  if (!h?.received) return undefined;
  return h.avg_ms ?? (h.received === 1 ? h.last_ms : undefined);
}

const regions = new Map<string, Intl.DisplayNames>();
export function hopNetwork(h: Hop): { name: string; country?: string; asn?: number } {
  if (!h.received) return { name: t(h.received === 0 ? "未响应" : "未知") };
  if ((h.responders?.length ?? 0) > 1) return { name: t("地区未知") };
  if (h.local_network) return { name: t("私有网络") };
  const asn = h.asn && Number.isInteger(h.asn) && h.asn > 0 && h.asn <= 4294967295 ? h.asn : undefined;
  const country = h.country;
  if (!country || !/^[A-Z]{2}$/.test(country) || country === "XX" || country === "ZZ") return { name: t("地区未知"), asn };
  const lang = getLang();
  if (typeof Intl.DisplayNames === "undefined") return { country, asn, name: country };
  if (!regions.has(lang)) regions.set(lang, new Intl.DisplayNames(lang, {type: "region", style: "short", fallback: "none"}));
  const name = regions.get(lang)?.of(country);
  return name ? { name, country, asn } : { name: t("地区未知"), asn };
}

export function groupHops(segment: Segment) {
  const hops = new Map<number, Hop[]>();
  for (const h of segment.hops ?? []) {
    const group = hops.get(h.hop) ?? [];
    group.push(h);
    hops.set(h.hop, group);
  }
  return hops;
}
export function changedHops(a: Segment, b: Segment): number[] {
  const left = groupHops(a), right = groupHops(b);
  const shape = (hops?: Hop[]) => hops?.map(h =>
    [h.received, h.sent, h.loss_pct, h.last_ms, h.avg_ms, h.best_ms, h.worst_ms,
      h.stddev_ms, h.responders?.length ?? 0, h.country, h.asn, h.local_network].join("/")
  ).sort().join("|");
  return [...new Set([...left.keys(), ...right.keys()])]
    .filter(i => shape(left.get(i)) !== shape(right.get(i))).sort((x,y) => x-y);
}

const num = (v?: number, unit = "") =>
  typeof v === "number" && Number.isFinite(v) ? Number(v.toFixed(2)) + unit : "—";
const ms = (v?: number) => num(v, " ms");
const phases = { dns: "DNS", connection: "获取连接", tls: "TLS", wait: "发完请求至首字节", ttfb: "总首字节时间" };
const httpLabels: Record<string,string> = { failed: "请求失败", complete: "请求完成", restricted: "访问受限", redirect: "重定向", unobservable: "无法观测" };

export { num as diagnosticNumber, ms as diagnosticMs, phases, httpLabels };

export function loadedDelta(o: Observation) {
  return o.delta_ms == null || !o.idle?.count || (o.load?.count ?? 0) < 2
    ? t("基线或有效传输窗口不足") : (o.delta_ms > 0 ? "+" : "") + ms(o.delta_ms);
}

// Export only numerical fields, localized regions and translated labels. Addresses, probe IDs,
// matching tokens, raw responses and route aliases stay out of the CSV.
export function diagnosticExport(o: Observation) {
  if (!o.mode || !Object.hasOwn(diagnosticLabels, o.mode)) return "";
  const sides = routeSides(o.mode);
  if (sides.length) return sides.map(side => {
    const segment = o.segments?.find(s => s.side === side);
    const label = t(side === "entry" ? "入口" : "出口");
    if (!segment) return label + " · " + t("未收到该段结果");
    const d = segment.destination;
    const network = d && hopNetwork(d);
    const protocol = ["icmp", "tcp", "udp"].includes(segment.protocol) ? segment.protocol.toUpperCase() : "—";
    const data = [label, labelForSegment(segment),
      ...(network?.country ? [network.name] : []), ...(network?.asn ? ["AS" + network.asn] : []),
      "IPv" + num(segment.family) + " " + protocol + (segment.port ? " " + num(segment.port) : ""),
      t("已测 / 计划轮次") + " " + num(segment.rounds) + " / " + num(segment.requested_rounds),
      t("终点收到 / 发送") + " " + num(d?.received) + " / " + num(d?.sent),
      (o.mode.startsWith("trace_") ? "RTT" : t("平均 RTT")) + " " + ms(hopRTT(d))];
    if (!o.mode.startsWith("trace_")) data.push(t("未响应") + " " + num(d?.loss_pct, "%"));
    return data.join(" · ");
  }).join(" | ");
  if (o.mode === "http_timing") {
    const state = o.http_state && Object.hasOwn(httpLabels, o.http_state) ? httpLabels[o.http_state] : "未知";
    return [t(state), "HTTP " + num(o.http_status), ...(o.reused ? [t("已复用连接")] : []),
      ...Object.entries(phases).map(([key, label]) =>
      t(label) + " " + ms(o.phases_ms?.[key]))].join(" · ");
  }
  const distribution = (d?: Distribution) => d ? [
    t("有效样本") + " " + num(d.count), t("超时") + " " + num(d.timeouts), t("失败") + " " + num(d.failed),
    t("中位数") + " " + ms(d.median_ms), "P95 " + ms(d.p95_ms),
    t("相邻有效 RTT 绝对差均值") + " " + (d.variation_ms == null ? t("样本不足") : ms(d.variation_ms)),
  ].join(" · ") : t("样本不足");
  if (o.mode === "stability") return distribution(o.idle);
  return [t("空闲") + " " + distribution(o.idle), t("传输中") + " " + distribution(o.load),
    t("中位数增量") + " " + loadedDelta(o)].join(" | ");
}
