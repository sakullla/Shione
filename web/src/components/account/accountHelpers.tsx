import React from "react";
import { Gauge, Globe, Sparkles, Zap } from "lucide-react";
import { t } from "@/i18n";
import { MiB, type Tone } from "@/lib/format";
import type { BackendDispatchMode, NodeFilter, Rule } from "@/types/api";

export type AccountTab = "profile" | "usage" | "rules";

export const CATEGORY_LABELS: Record<string, string> = {
  connectivity: "基础连通与延迟",
  latency: "基础连通与延迟",
  bandwidth: "带宽测速",
  topology: "入口与出口拓扑",
  service: "流媒体与 AI 解锁",
  script: "扩展脚本",
};

export const PROTOCOL_OPTIONS = [
  "ss",
  "vmess",
  "vless",
  "trojan",
  "hysteria2",
  "tuic",
  "socks5",
  "http",
  "wireguard",
  "anytls",
];

export const SORT_OPTIONS = [
  { value: "", label: "默认顺序（保持原序）" },
  { value: "latency_asc", label: "延迟从低到高" },
  { value: "download_desc", label: "下载速度从高到低" },
  { value: "upload_desc", label: "上传速度从高到低" },
  { value: "unlocks_desc", label: "解锁数量从多到少" },
  { value: "name", label: "节点名称排序" },
];

export function presetIcon(id: string): React.ReactNode {
  switch (id) {
    case "fast":
      return <Zap className="h-3.5 w-3.5" />;
    case "unlock":
      return <Sparkles className="h-3.5 w-3.5" />;
    case "speed":
      return <Gauge className="h-3.5 w-3.5" />;
    case "topology":
      return <Globe className="h-3.5 w-3.5" />;
    default:
      return <Sparkles className="h-3.5 w-3.5" />;
  }
}

export function parseCommaList(raw: string): string[] {
  return raw
    .split(/[,，\n]/)
    .map((s) => s.trim())
    .filter(Boolean);
}

export function validateRegex(pattern: string): string {
  const clean = pattern.trim();
  if (!clean) return "";
  const normalized = clean
    .replace(/\(\?(?:[imsU]+(?:-[imsU]+)?|-[imsU]+)\)/g, "")
    .replace(/\(\?(?:[imsU]*(?:-[imsU]+)?):/g, "(?:");
  try {
    new RegExp(normalized);
    return "";
  } catch (e) {
    return e instanceof Error ? e.message : t("正则表达式语法无效");
  }
}

export function sameStringList(a: string[], b: string[]): boolean {
  if (a.length !== b.length) return false;
  for (let i = 0; i < a.length; i++) {
    if (a[i] !== b[i]) return false;
  }
  return true;
}

export function computeQuotaMeter(
  used: number,
  limit: number
): {
  unlimited: boolean;
  pct: number;
  tone: Tone;
  barColor: string;
} {
  if (limit < 0) {
    return {
      unlimited: true,
      pct: 0,
      tone: "neutral",
      barColor: "var(--brand)",
    };
  }
  const pct =
    limit === 0 ? 100 : Math.min(100, Math.round((used / limit) * 100));
  if (pct >= 90 || limit === 0) {
    return { unlimited: false, pct, tone: "bad", barColor: "var(--bad)" };
  }
  if (pct >= 75) {
    return { unlimited: false, pct, tone: "warn", barColor: "var(--warn)" };
  }
  return { unlimited: false, pct, tone: "ok", barColor: "var(--ok)" };
}

export interface PresetFormState {
  id: string;
  name: string;
  description: string;
  is_default: boolean;
  sort_by: string;
  items: string[];
  backends: string[];
  includeText: string;
  excludeText: string;
  includeRegex: string;
  excludeRegex: string;
  protocols: string[];
  downloadSec: string;
  uploadSec: string;
  downloadThreads: string;
  uploadThreads: string;
  concurrency: string;
  singleTimeout: string;
  scriptTimeout: string;
  perNodeDlMiB: string;
  perNodeUlMiB: string;
  backendMode: BackendDispatchMode;
}

export const EMPTY_PRESET_FORM: PresetFormState = {
  id: "",
  name: "",
  description: "",
  is_default: false,
  sort_by: "",
  items: [],
  backends: [],
  includeText: "",
  excludeText: "",
  includeRegex: "",
  excludeRegex: "",
  protocols: [],
  downloadSec: "",
  uploadSec: "",
  downloadThreads: "",
  uploadThreads: "",
  concurrency: "",
  singleTimeout: "",
  scriptTimeout: "",
  perNodeDlMiB: "",
  perNodeUlMiB: "",
  backendMode: "parallel",
};

export function ruleToForm(rule: Rule): PresetFormState {
  const mode = rule.params?.backend_mode;
  return {
    id: rule.id,
    name: rule.name || "",
    description: rule.description || "",
    is_default: Boolean(rule.is_default),
    sort_by: rule.sort_by || rule.params?.sort_by || "",
    items: [...(rule.items || [])],
    backends: [...(rule.backends || [])],
    includeText: (rule.filter?.include || []).join(", "),
    excludeText: (rule.filter?.exclude || []).join(", "),
    includeRegex: rule.filter?.include_regex || "",
    excludeRegex: rule.filter?.exclude_regex || "",
    protocols: [...(rule.filter?.protocols || [])],
    downloadSec: rule.params?.download_seconds
      ? String(rule.params.download_seconds)
      : "",
    uploadSec: rule.params?.upload_seconds
      ? String(rule.params.upload_seconds)
      : "",
    downloadThreads: rule.params?.download_threads
      ? String(rule.params.download_threads)
      : "",
    uploadThreads: rule.params?.upload_threads
      ? String(rule.params.upload_threads)
      : "",
    concurrency: rule.params?.concurrency
      ? String(rule.params.concurrency)
      : "",
    singleTimeout: rule.params?.single_timeout_seconds
      ? String(rule.params.single_timeout_seconds)
      : "",
    scriptTimeout: rule.params?.script_timeout_seconds
      ? String(rule.params.script_timeout_seconds)
      : "",
    perNodeDlMiB: rule.per_node_limit?.download_bytes
      ? String(Math.round(rule.per_node_limit.download_bytes / MiB))
      : "",
    perNodeUlMiB: rule.per_node_limit?.upload_bytes
      ? String(Math.round(rule.per_node_limit.upload_bytes / MiB))
      : "",
    backendMode:
      mode === "serial" || mode === "pipeline" ? mode : "parallel",
  };
}

export function backendModeLabel(mode?: string): string {
  switch (mode) {
    case "pipeline":
      return t("流水线");
    case "serial":
      return t("串行依次");
    default:
      return t("并发联测");
  }
}

export function sortLabel(sortBy?: string): string {
  const found = SORT_OPTIONS.find((o) => o.value === (sortBy || ""));
  return found ? t(found.label) : sortBy || t("原始顺序");
}

export function hasRuleFilter(f?: NodeFilter): boolean {
  if (!f) return false;
  return Boolean(
    (f.include && f.include.length > 0) ||
      (f.exclude && f.exclude.length > 0) ||
      f.include_regex ||
      f.exclude_regex ||
      (f.protocols && f.protocols.length > 0)
  );
}

export function hasRuleParams(r: Rule): boolean {
  const p = r.params;
  return Boolean(
    p?.download_seconds ||
      p?.upload_seconds ||
      p?.download_threads ||
      p?.upload_threads ||
      p?.concurrency ||
      p?.single_timeout_seconds ||
      p?.script_timeout_seconds ||
      p?.backend_mode === "pipeline" ||
      p?.backend_mode === "serial" ||
      r.per_node_limit?.download_bytes ||
      r.per_node_limit?.upload_bytes
  );
}
