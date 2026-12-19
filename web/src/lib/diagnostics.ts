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

export function isDiagnosticMode(value: unknown): value is Exclude<DiagnosticMode, ""> {
  return typeof value === "string" && (modes as readonly string[]).includes(value);
}

export function resolveDiagnosticMode(
  status?: { diagnostic_mode?: DiagnosticMode | string } | null,
  result?: { measurements?: readonly { diagnostic?: Observation }[] } | null
): DiagnosticMode {
  if (isDiagnosticMode(status?.diagnostic_mode)) {
    return status.diagnostic_mode;
  }
  for (const item of result?.measurements ?? []) {
    if (isDiagnosticMode(item?.diagnostic?.mode)) {
      return item.diagnostic.mode;
    }
  }
  return "";
}

export type DiagnosticHopFilterMode = "all" | "anomalous" | "no_reply";

export interface DiagnosticHopFilterOptions {
  mode?: DiagnosticHopFilterMode;
  query?: string;
  privateView?: boolean;
}

export interface FilteredDiagnosticHop {
  hop: Hop;
  hopNumber: number;
  indexInHop: number;
  siblingCount: number;
  network: { name: string; country?: string; asn?: number };
  rttMs?: number;
  noReply: boolean;
  hasLoss: boolean;
  anomalous: boolean;
  isDestination: boolean;
}

export function filterDiagnosticHops(
  segment: Segment,
  opts: DiagnosticHopFilterOptions = {}
): FilteredDiagnosticHop[] {
  const mode = opts.mode ?? "all";
  const query = String(opts.query ?? "").trim().toLowerCase();
  const privateView = Boolean(opts.privateView);
  const exactHopMatch = /^#(\d+)$/.exec(query);
  const exactHopNumber = exactHopMatch ? Number(exactHopMatch[1]) : null;

  const grouped = [...groupHops(segment).entries()].sort(([a], [b]) => a - b);
  const out: FilteredDiagnosticHop[] = [];

  for (const [hopNumber, hops] of grouped) {
    const siblingCount = hops.length;
    for (let indexInHop = 0; indexInHop < siblingCount; indexInHop++) {
      const hop = hops[indexInHop];
      const noReply = !hop.received || hop.received <= 0;
      const hasLoss =
        noReply ||
        (hop.loss_pct ?? 0) > 0 ||
        (hop.sent > 0 && (hop.received ?? 0) < hop.sent);
      const multiResponder = (hop.responders?.length ?? 0) > 1;
      const highJitter =
        !noReply &&
        typeof hop.stddev_ms === "number" &&
        Number.isFinite(hop.stddev_ms) &&
        hop.stddev_ms >= 30;
      const anomalous = noReply || hasLoss || multiResponder || highJitter;

      if (mode === "no_reply" && !noReply) continue;
      if (mode === "anomalous" && !anomalous) continue;

      const network = hopNetwork(hop);
      if (query) {
        if (exactHopNumber !== null) {
          if (hopNumber !== exactHopNumber) continue;
        } else {
          const safeAliases = (hop.responders ?? []).filter(v => /^H[0-9]{1,4}$/.test(v));
          const haystackParts: string[] = [
            String(hopNumber),
            network.name,
            network.country ?? "",
            network.asn ? `as${network.asn}` : "",
            ...safeAliases,
          ];
          if (privateView && !hop.local_network) {
            if (hop.detail) haystackParts.push(hop.detail);
            if (hop.organization) haystackParts.push(hop.organization);
          }
          const hay = haystackParts.join(" ").toLowerCase();
          if (!hay.includes(query)) continue;
        }
      }

      out.push({
        hop,
        hopNumber,
        indexInHop,
        siblingCount,
        network,
        rttMs: hopRTT(hop),
        noReply,
        hasLoss,
        anomalous,
        isDestination: segment.destination != null && segment.destination.hop === hop.hop,
      });
    }
  }

  return out;
}

export type RouteDiffMismatchReason =
  | "backend"
  | "condition"
  | "side"
  | "origin"
  | "target"
  | "family"
  | "protocol"
  | "port";

export type RouteDiffRowStatus = "unchanged" | "changed" | "added" | "removed";

export interface RouteDiffRow {
  hop: number;
  status: RouteDiffRowStatus;
  changed: boolean;
  leftHops: Hop[];
  rightHops: Hop[];
  leftRttMs?: number;
  rightRttMs?: number;
  rttDeltaMs?: number;
  leftLossPct?: number;
  rightLossPct?: number;
  lossDeltaPct?: number;
  rttChanged: boolean;
  lossChanged: boolean;
  asnChanged: boolean;
  regionChanged: boolean;
  responderCountChanged: boolean;
}

export interface RouteDiffDestinationSummary {
  leftState: string;
  rightState: string;
  stateChanged: boolean;
  leftRttMs?: number;
  rightRttMs?: number;
  rttDeltaMs?: number;
  leftLossPct?: number;
  rightLossPct?: number;
  lossDeltaPct?: number;
}

export interface RouteDiffResult {
  comparable: boolean;
  reason?: "missing_segment" | "condition_mismatch";
  mismatchReasons: RouteDiffMismatchReason[];
  rows: RouteDiffRow[];
  totalHops: number;
  changedCount: number;
  addedCount: number;
  removedCount: number;
  modifiedCount: number;
  unchangedCount: number;
  peakRttMs: number;
  destination?: RouteDiffDestinationSummary;
}

function hopRttSignature(hops: Hop[]): string {
  return hops
    .map(h => [h.avg_ms, h.best_ms, h.worst_ms, h.last_ms, h.stddev_ms].join("/"))
    .sort()
    .join("|");
}

function hopLossSignature(hops: Hop[]): string {
  return hops
    .map(h => [h.received, h.sent, h.loss_pct].join("/"))
    .sort()
    .join("|");
}

function hopResponderCountSignature(hops: Hop[]): string {
  return hops
    .map(h => String(h.responders?.length ?? 0))
    .sort()
    .join("|");
}

function hopAsnSignature(hops: Hop[]): string {
  return hops
    .map(h => String(hopNetwork(h).asn ?? ""))
    .sort()
    .join("|");
}

function hopRegionSignature(hops: Hop[]): string {
  return hops
    .map(h => {
      const n = hopNetwork(h);
      return `${n.country ?? ""}:${h.local_network ? 1 : 0}:${n.name}`;
    })
    .sort()
    .join("|");
}

function roundDelta(a?: number, b?: number): number | undefined {
  if (a == null || b == null || !Number.isFinite(a) || !Number.isFinite(b)) return undefined;
  return Number((b - a).toFixed(2));
}

export function buildRouteDiff(
  left?: Segment,
  right?: Segment,
  backendA = "",
  backendB = ""
): RouteDiffResult {
  if (!left || !right) {
    return {
      comparable: false,
      reason: "missing_segment",
      mismatchReasons: [],
      rows: [],
      totalHops: 0,
      changedCount: 0,
      addedCount: 0,
      removedCount: 0,
      modifiedCount: 0,
      unchangedCount: 0,
      peakRttMs: 0,
    };
  }

  if (!sameConditions(left, right, backendA, backendB)) {
    const mismatchReasons: RouteDiffMismatchReason[] = [];
    if (!backendA || backendA !== backendB) mismatchReasons.push("backend");
    if (!left.condition || left.condition !== right.condition) mismatchReasons.push("condition");
    if (left.side !== right.side) mismatchReasons.push("side");
    if (left.origin !== right.origin) mismatchReasons.push("origin");
    if (left.target !== right.target) mismatchReasons.push("target");
    if (left.family !== right.family) mismatchReasons.push("family");
    if (left.protocol !== right.protocol) mismatchReasons.push("protocol");
    if ((left.port || 0) !== (right.port || 0)) mismatchReasons.push("port");
    return {
      comparable: false,
      reason: "condition_mismatch",
      mismatchReasons,
      rows: [],
      totalHops: 0,
      changedCount: 0,
      addedCount: 0,
      removedCount: 0,
      modifiedCount: 0,
      unchangedCount: 0,
      peakRttMs: 0,
    };
  }

  const leftGroups = groupHops(left);
  const rightGroups = groupHops(right);
  const changedSet = new Set(changedHops(left, right));
  const hopNumbers = [...new Set([...leftGroups.keys(), ...rightGroups.keys()])].sort((a, b) => a - b);

  const allHops = [
    ...(left.hops ?? []),
    ...(right.hops ?? []),
    ...(left.destination ? [left.destination] : []),
    ...(right.destination ? [right.destination] : []),
  ];
  const peakRttMs = Math.max(
    0,
    ...allHops.map(h => Math.max(hopRTT(h) ?? 0, h.worst_ms ?? 0))
  );

  let addedCount = 0;
  let removedCount = 0;
  let modifiedCount = 0;
  let unchangedCount = 0;

  const rows: RouteDiffRow[] = hopNumbers.map(hop => {
    const leftHops = leftGroups.get(hop) ?? [];
    const rightHops = rightGroups.get(hop) ?? [];

    let status: RouteDiffRowStatus;
    if (leftHops.length === 0 && rightHops.length > 0) {
      status = "added";
      addedCount++;
    } else if (leftHops.length > 0 && rightHops.length === 0) {
      status = "removed";
      removedCount++;
    } else if (changedSet.has(hop)) {
      status = "changed";
      modifiedCount++;
    } else {
      status = "unchanged";
      unchangedCount++;
    }

    const leftRttMs = leftHops.length === 1 ? hopRTT(leftHops[0]) : undefined;
    const rightRttMs = rightHops.length === 1 ? hopRTT(rightHops[0]) : undefined;
    const rttDeltaMs = roundDelta(leftRttMs, rightRttMs);
    const leftLossPct = leftHops.length === 1 ? leftHops[0].loss_pct : undefined;
    const rightLossPct = rightHops.length === 1 ? rightHops[0].loss_pct : undefined;
    const lossDeltaPct = roundDelta(leftLossPct, rightLossPct);

    const bothPresent = leftHops.length > 0 && rightHops.length > 0;
    const responderCountChanged =
      bothPresent &&
      (leftHops.length !== rightHops.length ||
        hopResponderCountSignature(leftHops) !== hopResponderCountSignature(rightHops));
    const asnChanged = bothPresent && hopAsnSignature(leftHops) !== hopAsnSignature(rightHops);
    const regionChanged = bothPresent && hopRegionSignature(leftHops) !== hopRegionSignature(rightHops);
    const rttChanged = bothPresent && hopRttSignature(leftHops) !== hopRttSignature(rightHops);
    const lossChanged = bothPresent && hopLossSignature(leftHops) !== hopLossSignature(rightHops);

    return {
      hop,
      status,
      changed: status !== "unchanged",
      leftHops,
      rightHops,
      leftRttMs,
      rightRttMs,
      rttDeltaMs,
      leftLossPct,
      rightLossPct,
      lossDeltaPct,
      rttChanged,
      lossChanged,
      asnChanged,
      regionChanged,
      responderCountChanged,
    };
  });

  const leftDestRtt = hopRTT(left.destination);
  const rightDestRtt = hopRTT(right.destination);
  const leftDestLoss = left.destination?.loss_pct;
  const rightDestLoss = right.destination?.loss_pct;

  return {
    comparable: true,
    mismatchReasons: [],
    rows,
    totalHops: rows.length,
    changedCount: addedCount + removedCount + modifiedCount,
    addedCount,
    removedCount,
    modifiedCount,
    unchangedCount,
    peakRttMs,
    destination: {
      leftState: left.state,
      rightState: right.state,
      stateChanged: left.state !== right.state,
      leftRttMs: leftDestRtt,
      rightRttMs: rightDestRtt,
      rttDeltaMs: roundDelta(leftDestRtt, rightDestRtt),
      leftLossPct: leftDestLoss,
      rightLossPct: rightDestLoss,
      lossDeltaPct: roundDelta(leftDestLoss, rightDestLoss),
    },
  };
}

export const MAX_DIAGNOSTIC_ENTRIES = 256;

export type DiagnosticEntryInvalidReason =
  | "cidr"
  | "invalid"
  | "wrong_family"
  | "non_public";

export interface DiagnosticEntryIssue {
  raw: string;
  reason: DiagnosticEntryInvalidReason;
}

export interface ParsedDiagnosticEntries {
  valid: string[];
  invalid: DiagnosticEntryIssue[];
  duplicates: string[];
  duplicateCount: number;
  overLimit: boolean;
  limit: number;
  overflowCount: number;
  totalTokens: number;
}

const IPV4_RE = /^(?:0|[1-9]\d{0,2})\.(?:0|[1-9]\d{0,2})\.(?:0|[1-9]\d{0,2})\.(?:0|[1-9]\d{0,2})$/;
const HEX16_RE = /^[0-9a-fA-F]{1,4}$/;

function parseIPv4(token: string): [number, number, number, number] | null {
  if (!IPV4_RE.test(token)) return null;
  const parts = token.split(".").map(Number);
  if (parts.length !== 4 || parts.some(n => !Number.isInteger(n) || n < 0 || n > 255)) return null;
  return [parts[0], parts[1], parts[2], parts[3]];
}

function isPublicIPv4([a, b]: [number, number, number, number]): boolean {
  if (a === 0) return false; // 0.0.0.0/8
  if (a === 10) return false; // 10.0.0.0/8
  if (a === 100 && b >= 64 && b <= 127) return false; // 100.64.0.0/10
  if (a === 127) return false; // 127.0.0.0/8
  if (a === 169 && b === 254) return false; // 169.254.0.0/16
  if (a === 172 && b >= 16 && b <= 31) return false; // 172.16.0.0/12
  if (a === 192 && b === 168) return false; // 192.168.0.0/16
  if (a === 198 && (b === 18 || b === 19)) return false; // 198.18.0.0/15
  if (a >= 224) return false; // 224.0.0.0/4 multicast + 240.0.0.0/4 reserved
  return true;
}

function parseIPv6(token: string): { groups: number[]; isV4Mapped: boolean } | null {
  if (!token || !token.includes(":")) return null;
  if (token.includes(":::") || token.includes("%") || token.includes("[") || token.includes("]")) return null;

  const halves = token.split("::");
  if (halves.length > 2) return null;

  const parseSegmentList = (part: string, allowEmbeddedV4: boolean): number[] | null => {
    if (!part) return [];
    const pieces = part.split(":");
    const out: number[] = [];
    for (let i = 0; i < pieces.length; i++) {
      const piece = pieces[i];
      if (!piece) return null;
      if (allowEmbeddedV4 && i === pieces.length - 1 && piece.includes(".")) {
        const v4 = parseIPv4(piece);
        if (!v4) return null;
        out.push((v4[0] << 8) | v4[1], (v4[2] << 8) | v4[3]);
      } else {
        if (!HEX16_RE.test(piece)) return null;
        out.push(parseInt(piece, 16));
      }
    }
    return out;
  };

  let groups: number[];
  if (halves.length === 1) {
    const parsed = parseSegmentList(halves[0], true);
    if (!parsed || parsed.length !== 8) return null;
    groups = parsed;
  } else {
    const left = parseSegmentList(halves[0], false);
    const right = parseSegmentList(halves[1], true);
    if (!left || !right) return null;
    const missing = 8 - left.length - right.length;
    if (missing < 1) return null;
    groups = [...left, ...new Array<number>(missing).fill(0), ...right];
  }

  const isV4Mapped =
    groups[0] === 0 &&
    groups[1] === 0 &&
    groups[2] === 0 &&
    groups[3] === 0 &&
    groups[4] === 0 &&
    groups[5] === 0xffff;

  return { groups, isV4Mapped };
}

function formatCanonicalIPv6(groups: number[]): string {
  let bestStart = -1;
  let bestLen = 0;
  let curStart = -1;
  let curLen = 0;

  for (let i = 0; i < 8; i++) {
    if (groups[i] === 0) {
      if (curStart === -1) curStart = i;
      curLen++;
      if (curLen > bestLen) {
        bestStart = curStart;
        bestLen = curLen;
      }
    } else {
      curStart = -1;
      curLen = 0;
    }
  }

  if (bestLen < 2) {
    return groups.map(g => g.toString(16)).join(":");
  }
  const head = groups.slice(0, bestStart).map(g => g.toString(16)).join(":");
  const tail = groups.slice(bestStart + bestLen).map(g => g.toString(16)).join(":");
  return `${head}::${tail}`;
}

function isPublicIPv6(groups: number[]): boolean {
  const allZeroPrefix96 =
    groups[0] === 0 && groups[1] === 0 && groups[2] === 0 &&
    groups[3] === 0 && groups[4] === 0 && groups[5] === 0;
  if (allZeroPrefix96) return false; // ::/96 (includes :: and ::1)
  if (
    groups[0] === 0 && groups[1] === 0 && groups[2] === 0 &&
    groups[3] === 0 && groups[4] === 0 && groups[5] === 0xffff
  ) {
    return false; // ::ffff:0:0/96 IPv4-mapped
  }
  if (
    groups[0] === 0x0064 && groups[1] === 0xff9b &&
    groups[2] === 0 && groups[3] === 0 && groups[4] === 0 && groups[5] === 0
  ) {
    return false; // 64:ff9b::/96 NAT64
  }
  if (groups[0] === 0x2002) return false; // 2002::/16 6to4
  if ((groups[0] & 0xfe00) === 0xfc00) return false; // fc00::/7 ULA private
  if ((groups[0] & 0xffc0) === 0xfe80) return false; // fe80::/10 link-local
  if ((groups[0] & 0xff00) === 0xff00) return false; // ff00::/8 multicast
  return true;
}

export function parseDiagnosticEntries(raw: string, family: number): ParsedDiagnosticEntries {
  const tokens = String(raw ?? "")
    .split(/[\s,，;；、]+/)
    .map(s => s.trim())
    .filter(Boolean);

  const valid: string[] = [];
  const invalid: DiagnosticEntryIssue[] = [];
  const duplicates: string[] = [];
  const seenValid = new Set<string>();
  const seenDuplicates = new Set<string>();
  let duplicateCount = 0;

  for (const token of tokens) {
    if (token.includes("/")) {
      invalid.push({ raw: token, reason: "cidr" });
      continue;
    }

    const v4 = parseIPv4(token);
    if (v4) {
      if (family !== 4) {
        invalid.push({ raw: token, reason: "wrong_family" });
        continue;
      }
      if (!isPublicIPv4(v4)) {
        invalid.push({ raw: token, reason: "non_public" });
        continue;
      }
      const canonical = v4.join(".");
      if (seenValid.has(canonical)) {
        duplicateCount++;
        if (!seenDuplicates.has(canonical)) {
          seenDuplicates.add(canonical);
          duplicates.push(canonical);
        }
      } else {
        seenValid.add(canonical);
        valid.push(canonical);
      }
      continue;
    }

    const v6 = parseIPv6(token);
    if (v6) {
      if (v6.isV4Mapped) {
        invalid.push({ raw: token, reason: family === 6 ? "wrong_family" : "invalid" });
        continue;
      }
      if (family !== 6) {
        invalid.push({ raw: token, reason: "wrong_family" });
        continue;
      }
      if (!isPublicIPv6(v6.groups)) {
        invalid.push({ raw: token, reason: "non_public" });
        continue;
      }
      const canonical = formatCanonicalIPv6(v6.groups);
      if (seenValid.has(canonical)) {
        duplicateCount++;
        if (!seenDuplicates.has(canonical)) {
          seenDuplicates.add(canonical);
          duplicates.push(canonical);
        }
      } else {
        seenValid.add(canonical);
        valid.push(canonical);
      }
      continue;
    }

    invalid.push({ raw: token, reason: "invalid" });
  }

  const overflowCount = Math.max(0, valid.length - MAX_DIAGNOSTIC_ENTRIES);
  return {
    valid,
    invalid,
    duplicates,
    duplicateCount,
    overLimit: overflowCount > 0,
    limit: MAX_DIAGNOSTIC_ENTRIES,
    overflowCount,
    totalTokens: tokens.length,
  };
}

export interface DiagnosticSummaryCopyOptions {
  nodeName?: string;
  backendName?: string;
  includeHops?: boolean;
}

export function formatDiagnosticSummaryCopy(
  input: Observation | readonly Observation[],
  opts: DiagnosticSummaryCopyOptions = {}
): string {
  const list = Array.isArray(input) ? input : [input];
  const validObservations = list.filter(
    (o): o is Observation => Boolean(o && isDiagnosticMode(o.mode))
  );
  if (!validObservations.length) return "";

  const lines: string[] = [];
  const header = [opts.nodeName?.trim(), opts.backendName?.trim()]
    .filter(Boolean)
    .join(" · ");
  if (header) lines.push(header);

  for (const o of validObservations) {
    const exported = diagnosticExport(o);
    if (!exported) continue;
    lines.push(`${t(diagnosticLabels[o.mode])} | ${exported}`);

    const sides = routeSides(o.mode);
    if (opts.includeHops && sides.length > 0) {
      const isTrace = o.mode.startsWith("trace_");
      for (const side of sides) {
        const segment = o.segments?.find(s => s.side === side);
        if (!segment?.hops?.length) continue;
        const grouped = [...groupHops(segment).entries()].sort(([a], [b]) => a - b);
        lines.push(`[${t(side === "entry" ? "入口" : "出口")}]`);
        for (const [hopNumber, hops] of grouped) {
          for (const h of hops) {
            const net = hopNetwork(h);
            const rtt = hopRTT(h);
            const parts: string[] = [`#${hopNumber}`, net.name];
            if (net.asn) parts.push(`AS${net.asn}`);
            if (rtt != null) parts.push(ms(rtt));
            parts.push(`${num(h.received)}/${num(h.sent)}`);
            if (!isTrace && h.loss_pct != null) parts.push(num(h.loss_pct, "%"));
            lines.push(`  ${parts.join(" · ")}`);
          }
        }
      }
    }
  }

  return lines.join("\n");
}
