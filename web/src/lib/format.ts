import { diagnosticExport, routeSummary } from "./diagnostics.ts";
import { getLang, getLocale, t } from "../i18n/index.ts";
import {
  DEFAULT_LATENCY_THRESHOLDS_7,
  DEFAULT_SPEED_THRESHOLDS_7,
  latencyBucket,
  lossBucket,
  speedBucket,
  type ResolvedColorScales,
} from "./colorScales.ts";
import {
  DEFAULT_SPEED_UNIT,
  extractPeakSpeedMbps,
  formatSpeed,
  normalizeSpeedUnit,
  rawValueToMbps,
  type SpeedUnit,
} from "./speedUnit.ts";
import { normalizeReportRows, computeReportKpis } from "./reportMetrics.ts";
import type { Measurement, TaskResult } from "@/types/api";

export const GiB = 1073741824;
export const MiB = 1048576;

export function isTerminalState(state?: string): boolean {
  return ["completed", "partial", "failed", "canceled"].includes(
    String(state || "")
  );
}

export function statusLabel(state?: string): string {
  const map: Record<string, string> = {
    pending: "等待中",
    running: "进行中",
    completed: "已完成",
    partial: "部分完成",
    failed: "失败",
    canceling: "取消中",
    canceled: "已取消",
    online: "在线",
    offline: "离线",
    degraded: "波动",
    unknown: "未知",
    reconciling: "核对中",
    success: "正常",
    timeout: "超时",
    restricted: "受限",
    unsupported: "不支持",
    skipped: "已跳过",
  };
  const key = map[String(state || "")] || String(state || "");
  return key ? t(key) : "";
}

export type Tone = "ok" | "warn" | "bad" | "info" | "neutral";

export function statusTone(state?: string): Tone {
  switch (state) {
    case "completed":
    case "online":
    case "success":
      return "ok";
    case "partial":
    case "degraded":
    case "timeout":
    case "restricted":
    case "canceling":
    case "reconciling":
      return "warn";
    case "failed":
    case "offline":
      return "bad";
    case "running":
    case "pending":
      return "info";
    default:
      return "neutral";
  }
}

export function retentionLabel(days: number): string {
  if (days === 0) return t("零存留");
  if (days === -1) return t("永久保留");
  if (Number.isFinite(days) && days > 0) return t("保留 {0} 天", days);
  return t("保留 {0} 天", 7);
}

export function formatBytes(bytes: number | undefined | null): string {
  if (bytes === undefined || bytes === null || bytes < 0) return t("不限");
  if (bytes === 0) return "0 B";
  const units = ["B", "KiB", "MiB", "GiB", "TiB"];
  let val = bytes;
  let idx = 0;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx++;
  }
  return `${val >= 100 || idx === 0 ? val.toFixed(0) : val.toFixed(val >= 10 ? 1 : 2)} ${units[idx]}`;
}

export function formatDateTime(iso?: string | null): string {
  if (!iso) return "—";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "—";
  return new Intl.DateTimeFormat(getLocale(), {
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
    hour12: false,
  }).format(d);
}

export function formatRelativeTime(iso?: string | null): string {
  if (!iso) return "—";
  const ts = Date.parse(iso);
  if (Number.isNaN(ts)) return "—";
  const diff = Math.max(0, Math.floor((Date.now() - ts) / 1000));
  if (diff < 60) return t("刚刚");
  if (diff < 3600) return t("{0} 分钟前", Math.floor(diff / 60));
  if (diff < 86400) return t("{0} 小时前", Math.floor(diff / 3600));
  return formatDateTime(iso);
}

export function formatElapsed(startedAt?: string | null): string {
  if (!startedAt) return "0s";
  const ms = Math.max(0, Date.now() - Date.parse(startedAt));
  const sec = Math.floor(ms / 1000);
  if (sec < 60) return `${sec}s`;
  const min = Math.floor(sec / 60);
  return `${min}m ${sec % 60}s`;
}

export function failureOwnerLabel(owner?: string): string {
  switch (owner) {
    case "node":
      return t("节点侧问题");
    case "target":
      return t("目标站限制");
    case "backend":
      return t("测速后端环境");
    case "config":
      return t("配置不完整");
    default:
      return "";
  }
}

export function isRawBandwidthTelemetry(msg?: string | null): boolean {
  if (!msg) return false;
  return /^direction=(?:download|upload)\b/i.test(msg.trim());
}

export function bandwidthStopNote(msg?: string | null): string {
  if (!msg) return "";
  if (/stopped at the duration cap/i.test(msg)) {
    return t("已达时长上限");
  }
  return "";
}

export function readableReason(m?: Measurement | null): string {
  if (!m) return "";
  const explicit = getLang() === "en" ? m.reason_en || m.reason : m.reason;
  if (explicit) return explicit;
  if (m.status === "success" && isRawBandwidthTelemetry(m.message)) {
    return "";
  }
  return m.message || "";
}

export function formatIPType(ipType?: string): string {
  switch (String(ipType || "").toLowerCase().trim()) {
    case "residential":
    case "isp":
      return t("住宅");
    case "hosting":
    case "datacenter":
    case "dch":
      return t("机房");
    case "business":
    case "commercial":
      return t("商宽");
    case "mobile":
    case "cellular":
      return t("移动");
    case "education":
    case "edu":
      return t("教育");
    case "government":
    case "gov":
      return t("政务");
    default:
      return ipType ? String(ipType) : "";
  }
}

export function formatNATType(natType?: string): {
  text: string;
  tone: Tone;
  sub: string;
} | null {
  switch (String(natType || "").toLowerCase().trim()) {
    case "full_cone":
      return { text: "Full Cone", tone: "ok", sub: t("完全锥形 NAT (NAT1)") };
    case "restricted_cone":
      return { text: "Restricted", tone: "info", sub: t("地址受限锥形 NAT (NAT2)") };
    case "port_restricted_cone":
      return { text: "Port Restricted", tone: "warn", sub: t("端口受限锥形 NAT (NAT3)") };
    case "symmetric":
      return { text: "Symmetric", tone: "warn", sub: t("对称形 NAT (NAT4)") };
    case "udp_blocked":
      return { text: "UDP Blocked", tone: "bad", sub: t("UDP 被屏蔽或全部超时") };
    case "unsupported":
      return { text: t("不支持"), tone: "neutral", sub: t("当前代理协议不支持 UDP") };
    case "unknown":
      return {
        text: t("UDP 可通 (NAT 未知)"),
        tone: "info",
        sub: t("UDP 转发正常，但 STUN 目标未提供变更地址属性"),
      };
    default:
      return null;
  }
}

export function isPacketLossMeasurement(m?: Measurement | null): boolean {
  if (!m || !m.has_value || m.status !== "success" || m.unit !== "%") {
    return false;
  }
  if (m.ip_quality || m.item_id === "network.ip_risk") {
    return false;
  }
  return (
    m.item_id === "latency.loss" ||
    m.kind === "packet_loss" ||
    m.kind === "loss"
  );
}

export function formatMetricCell(
  m?: Measurement | null,
  opts?: {
    speedUnit?: SpeedUnit;
    showThreadsBadge?: boolean;
    colorScales?: ResolvedColorScales;
  }
): {
  text: string;
  tone: Tone;
  sub?: string;
  badge?: string;
  badgeTone?: Tone;
  hint?: string;
} {
  if (!m) return { text: "—", tone: "neutral" };
  if (m.diagnostic && m.item_id === "diagnostics.route") {
    return { text: routeSummary(m.diagnostic) || t("未收到该段结果"), tone: "neutral" };
  }
  if (m.status === "skipped") return { text: t("跳过"), tone: "neutral" };
  if (m.status === "unsupported") return { text: t("不支持"), tone: "neutral" };

  // STUN UDP NAT semantic classification (handle before generic status === restricted)
  if (m.nat_type) {
    const nat = formatNATType(m.nat_type);
    if (nat) {
      return {
        text: nat.text,
        tone: nat.tone,
        sub: readableReason(m) || nat.sub,
      };
    }
  }

  if (m.status === "timeout") return { text: t("超时"), tone: "warn" };
  if (m.status === "restricted") {
    return {
      text: m.service_region ? `${t("受限")} (${m.service_region})` : t("受限"),
      tone: "warn",
      sub: readableReason(m),
    };
  }
  if (m.status === "failed") {
    return { text: t("失败"), tone: "bad", sub: readableReason(m) };
  }

  // Structured IP Quality (network.ip_risk)
  if (m.ip_quality || m.item_id === "network.ip_risk") {
    const iq = m.ip_quality;
    const score =
      iq && typeof iq.score === "number" && Number.isFinite(iq.score)
        ? iq.score
        : m.has_value && Number.isFinite(m.value)
          ? m.value
          : null;
    const levelRaw = String(iq?.risk_level || "").toLowerCase();
    const tone: Tone =
      levelRaw === "low"
        ? "ok"
        : levelRaw === "medium"
          ? "warn"
          : levelRaw === "high"
            ? "bad"
            : score !== null
              ? score <= 15
                ? "ok"
                : score <= 50
                  ? "warn"
                  : "bad"
              : statusTone(m.status);
    const typeLabel = formatIPType(iq?.ip_type);
    const parts: string[] = [];
    if (score !== null) parts.push(`${Math.round(score)}`);
    if (typeLabel) parts.push(typeLabel);
    const flags: string[] = [];
    if (iq?.native === true) flags.push(t("原生"));
    if (iq?.native === false) flags.push(t("广播"));
    if (iq?.proxy) flags.push("Proxy");
    if (iq?.vpn) flags.push("VPN");
    if (iq?.tor) flags.push("Tor");
    if (parts.length > 0) {
      return {
        text: parts.join(" · "),
        tone,
        sub: flags.length > 0 ? flags.join(" / ") : readableReason(m) || m.text,
      };
    }
  }

  if (m.kind === "service") {
    const crossHint =
      m.unlock_relation === "cross_region"
        ? m.exit_region && m.service_region
          ? t("跨区 / 疑似 DNS 解锁（出口 {0} → 服务 {1}）", m.exit_region, m.service_region)
          : t("跨区 / 疑似 DNS 解锁")
        : m.unlock_relation === "native"
          ? m.exit_region
            ? t("原生 / 同区解锁（{0}）", m.exit_region)
            : t("原生 / 同区解锁")
          : undefined;
    const crossBadge = m.unlock_relation === "cross_region" ? "DNS?" : undefined;
    if (m.status === "partial") {
      const lbl = m.partial_label || t("部分解锁");
      return {
        text: m.service_region ? `${lbl} · ${m.service_region}` : lbl,
        tone: "warn",
        badge: crossBadge,
        badgeTone: crossBadge ? "warn" : undefined,
        hint: crossHint,
        sub: crossHint || readableReason(m),
      };
    }
    if (m.status === "success") {
      return {
        text: m.service_region ? `${t("解锁")} · ${m.service_region}` : t("解锁"),
        tone: "ok",
        badge: crossBadge,
        badgeTone: crossBadge ? "warn" : undefined,
        hint: crossHint,
        sub: crossHint,
      };
    }
    return { text: m.text || statusLabel(m.status), tone: statusTone(m.status) };
  }
  if (m.has_text && m.text) {
    return { text: m.text, tone: statusTone(m.status) };
  }
  if (m.has_value) {
    if (m.unit === "ms") {
      const v = Math.round(m.value);
      const th =
        opts?.colorScales?.latencyThresholds ?? DEFAULT_LATENCY_THRESHOLDS_7;
      const bucket = latencyBucket(m.value, th);
      const total = th.length + 1;
      const frac = total > 1 ? bucket / (total - 1) : 0;
      const tone: Tone = frac <= 0.35 ? "ok" : frac <= 0.68 ? "warn" : "bad";
      return { text: `${v} ms`, tone };
    }
    if (m.unit === "Mbps" || m.unit === "B/s") {
      const mbps = rawValueToMbps(m.value, m.unit);
      const speedUnit = normalizeSpeedUnit(opts?.speedUnit ?? DEFAULT_SPEED_UNIT);
      const th =
        opts?.colorScales?.speedThresholds ?? DEFAULT_SPEED_THRESHOLDS_7;
      const bucket = speedBucket(mbps, th);
      const total = th.length + 1;
      const frac = total > 1 ? bucket / (total - 1) : 0;
      const tone: Tone = bucket === 0 ? "warn" : frac >= 0.5 ? "ok" : "info";
      const threadBadge =
        opts?.showThreadsBadge && m.threads && m.threads > 1
          ? `${m.threads}T`
          : undefined;
      return {
        text: formatSpeed(mbps, speedUnit),
        tone,
        badge: threadBadge,
        badgeTone: threadBadge ? "neutral" : undefined,
      };
    }
    if (m.unit === "%") {
      const lb = lossBucket(m.value);
      const tone: Tone = lb === 0 ? "ok" : lb <= 2 ? "warn" : "bad";
      const numText = Number.isInteger(m.value)
        ? String(m.value)
        : String(Number(m.value.toFixed(1)));
      return { text: `${numText}%`, tone };
    }
    return {
      text: `${Number(m.value.toFixed(2))}${m.unit ? " " + m.unit : ""}`,
      tone: statusTone(m.status),
    };
  }
  return { text: statusLabel(m.status), tone: statusTone(m.status) };
}

export async function copyText(text: string): Promise<boolean> {
  const value = String(text || "");
  if (!value) return false;
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(value);
      return true;
    }
  } catch {
    // fallback
  }
  const area = document.createElement("textarea");
  area.value = value;
  area.readOnly = true;
  area.style.position = "fixed";
  area.style.opacity = "0";
  area.style.pointerEvents = "none";
  document.body.appendChild(area);
  area.select();
  let ok = false;
  try {
    ok = document.execCommand("copy");
  } catch {
    ok = false;
  }
  area.remove();
  return ok;
}

export function downloadTextFile(
  filename: string,
  content: string,
  mime = "text/plain;charset=utf-8"
): void {
  const blob = new Blob([content], { type: mime });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

export interface InputSummary {
  kindLabel: string;
  approxCount: number;
  isHTTPURL: boolean;
  supportedCount: number;
  unsupportedCount: number;
  unsupportedSchemes: string[];
}

export const SUPPORTED_SHARE_SCHEME_RE =
  /^(?:ss|ssr|vmess|vless|trojan|hysteria2?|hy2|tuic|socks5?|http|https|anytls):\/\//i;

const GENERIC_SCHEME_RE = /^([a-z][a-z0-9+.-]*):\/\//i;

export function detectInputSummary(raw: string): InputSummary {
  const empty: InputSummary = {
    kindLabel: "",
    approxCount: 0,
    isHTTPURL: false,
    supportedCount: 0,
    unsupportedCount: 0,
    unsupportedSchemes: [],
  };
  const trimmed = raw.trim();
  if (!trimmed) return empty;
  const lines = trimmed
    .split(/\r?\n/)
    .map((l) => l.trim())
    .filter(Boolean);
  if (lines.length === 1 && /^https?:\/\/\S+$/i.test(lines[0])) {
    return {
      ...empty,
      kindLabel: t("订阅链接 / HTTP 地址"),
      isHTTPURL: true,
    };
  }
  if (/^\s*proxies\s*:/m.test(trimmed)) {
    const matches = trimmed.match(/^\s*-\s+/gm);
    return {
      ...empty,
      kindLabel: t("Clash / Mihomo YAML"),
      approxCount: matches ? matches.length : 0,
    };
  }
  let supportedCount = 0;
  let unsupportedCount = 0;
  const unsupportedSet = new Set<string>();
  for (const line of lines) {
    if (SUPPORTED_SHARE_SCHEME_RE.test(line)) {
      supportedCount++;
      continue;
    }
    const m = GENERIC_SCHEME_RE.exec(line);
    if (m) {
      unsupportedCount++;
      unsupportedSet.add(m[1].toLowerCase());
    }
  }
  if (supportedCount > 0 || unsupportedCount > 0) {
    return {
      kindLabel:
        supportedCount > 0
          ? t("节点分享链接")
          : t("不支持直接解析的分享链接"),
      approxCount: supportedCount,
      isHTTPURL: false,
      supportedCount,
      unsupportedCount,
      unsupportedSchemes: Array.from(unsupportedSet),
    };
  }
  if (/^[A-Za-z0-9+/=\r\n_-]{24,}$/.test(trimmed)) {
    return {
      ...empty,
      kindLabel: t("Base64 订阅内容"),
    };
  }
  return {
    ...empty,
    kindLabel: t("自定义文本配置"),
    approxCount: lines.length,
  };
}

export function formatUnixDate(unixSec?: number | null): string {
  if (!unixSec || !Number.isFinite(unixSec) || unixSec <= 0) return "";
  const d = new Date(unixSec * 1000);
  if (Number.isNaN(d.getTime())) return "";
  return new Intl.DateTimeFormat(getLocale(), {
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
  }).format(d);
}

export function buildCSV(
  result: TaskResult,
  speedUnit: SpeedUnit = DEFAULT_SPEED_UNIT
): string {
  const unit = normalizeSpeedUnit(speedUnit);
  const items = result.selected_items || [];
  const itemLabels = new Map<string, string>();
  for (const it of result.selection?.offered || []) {
    itemLabels.set(it.id, it.label || it.id);
  }
  const byNode = new Map<string, Map<string, Measurement>>();
  for (const m of result.measurements || []) {
    const key = `${m.node_id}|${m.backend_id}`;
    if (!byNode.has(key)) byNode.set(key, new Map());
    byNode.get(key)!.set(m.item_id, m);
  }
  const esc = (v: string) => `"${String(v || "").replace(/"/g, '""')}"`;
  const isBwId = (id: string) =>
    id === "bandwidth.download" ||
    id === "bandwidth.upload" ||
    id.includes("download") ||
    id.includes("upload");
  // Keep the idle measurement when no transfer window was recorded.
  const diagnosticIds = new Set(result.measurements?.filter(m => m.diagnostic).map(m => m.item_id));
  const itemHeaders: string[] = [];
  for (const id of items) {
    const lbl = id === "diagnostics.route" ? t("线路诊断") : itemLabels.get(id) || id;
    if (isBwId(id)) {
      itemHeaders.push(`${lbl} (${t("平均")})`, `${lbl} (${t("最大")})`);
    } else {
      itemHeaders.push(lbl);
    }
    if (diagnosticIds.has(id)) itemHeaders.push(lbl + " · " + t("高级测试"));
  }
  const headers = [
    t("代理节点"),
    t("协议"),
    t("测速后端"),
    ...itemHeaders,
  ];
  const rows: string[] = [headers.map(esc).join(",")];
  const backends = result.backends?.length ? result.backends : [""];
  for (const nid of result.node_order || []) {
    for (const bid of backends) {
      const mMap = byNode.get(`${nid}|${bid}`);
      const itemCols: string[] = [];
      for (const id of items) {
        const m = mMap?.get(id);
        const avgText = formatMetricCell(m, { speedUnit: unit }).text;
        if (isBwId(id)) {
          const peak = extractPeakSpeedMbps(m);
          itemCols.push(
            avgText,
            peak !== null ? formatSpeed(peak, unit) : "—"
          );
        } else {
          itemCols.push(avgText);
        }
        if (diagnosticIds.has(id)) {
          const transfer = id === "latency.tcp" && m?.diagnostic?.mode === "loaded" &&
            items.some(direction => isBwId(direction) && mMap?.get(direction)?.diagnostic?.mode === "loaded");
          itemCols.push(m?.diagnostic && !transfer ? diagnosticExport(m.diagnostic) : "—");
        }
      }
      const cols = [
        result.node_names?.[nid] || nid,
        result.node_protocols?.[nid] || "",
        result.backend_names?.[bid] || bid,
        ...itemCols,
      ];
      rows.push(cols.map(esc).join(","));
    }
  }
  return "\uFEFF" + rows.join("\n");
}

/** Match the PNG matrix summary. Gaps make sample counts distinct from seconds. */
export function formatMaxSamples(
  rows: readonly { measurements: ReadonlyMap<string, Pick<Measurement, "status" | "samples">> }[],
  itemId: string
): string {
  let max = 0;
  for (const row of rows) {
    const measurement = row.measurements.get(itemId);
    if (measurement?.status !== "success") continue;
    let count = 0;
    for (const sample of measurement.samples ?? []) {
      if (sample && Number.isFinite(sample.value) && sample.value >= 0) count++;
    }
    max = Math.max(max, count);
  }
  if (!max) return "—";
  return max === 1 ? t("最多 1 个样本") : t("最多 {0} 个样本", max);
}

export function buildTextSummary(
  result: TaskResult,
  reportNum?: number,
  backend = result.backends?.[0] ?? ""
): string {
  const rows = normalizeReportRows(result, backend, false);
  const { total, healthy, issues } = computeReportKpis(rows, false);
  const title = result.title || t("检测报告");
  const header = reportNum ? `${title} #${reportNum}` : title;
  const scope = t("全部节点 · {0}", result.backend_names?.[backend] || backend || t("测速后端"));
  return `${header}\n${scope}\n${t("节点总数")}: ${total} · ${result.selected_items?.includes("diagnostics.route") ? t("观测成功") : t("正常")}: ${healthy} · ${t("异常")}: ${issues}`;
}

export function agentImageTag(version: string): string {
  const v = String(version || "").trim();
  const releaseRe = /^v\d+\.\d+\.\d+(-[0-9A-Za-z][0-9A-Za-z.]*)?$/;
  const describeRe = /-\d+-g[0-9a-f]{4,}$|dirty/i;
  if (v.length <= 64 && releaseRe.test(v) && !describeRe.test(v)) {
    return v;
  }
  return "latest";
}
