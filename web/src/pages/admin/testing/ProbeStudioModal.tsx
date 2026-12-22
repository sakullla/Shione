import React, { useEffect, useState } from "react";
import {
  ChevronDown,
  ChevronUp,
  Clock,
  Copy,
  FlaskConical,
  Globe,
  Link2,
  Loader2,
  Terminal,
} from "lucide-react";
import { t } from "@/i18n";
import { useToast } from "@/context/ToastContext";
import { apiPost, apiPut } from "@/lib/api";
import { copyText, type Tone } from "@/lib/format";
import {
  Badge,
  Modal,
  SegmentedControl,
  Select,
  Toggle,
} from "@/components/ui";
import type {
  AdminBackendDetail,
  CustomProbe,
  ProbeMatch,
} from "@/types/api";

export const EMPTY_PROBE: CustomProbe = {
  id: "",
  name: "",
  name_en: "",
  group: "",
  description: "",
  enabled: true,
  order: 0,
  url: "",
  method: "GET",
  headers: {},
  body: "",
  follow_redirects: true,
  timeout_seconds: 8,
  restricted: {},
  full: { status_codes: [200] },
  partial: {},
  restricted_url_regex: "",
  full_url_regex: "",
  partial_url_regex: "",
  partial_label: "",
  region_regex: "",
  region_source: "body",
};

interface ProbeTestResultView {
  status?: string;
  unlock_level?: string;
  summary?: string;
  region?: string;
  http_status?: number;
  final_url?: string;
  matched_rule?: string;
  duration_ms?: number;
  body_snippet?: string;
  message?: string;
  [key: string]: unknown;
}

type TierKey = "full" | "restricted" | "partial";

function parseStatusCodes(raw: string): number[] {
  return raw
    .split(/[,，\s]+/)
    .map((s) => Number(s.trim()))
    .filter((n) => Number.isInteger(n) && n >= 100 && n <= 599);
}

function headersToText(h?: Record<string, string>): string {
  if (!h) return "";
  return Object.entries(h)
    .map(([k, v]) => `${k}: ${v}`)
    .join("\n");
}

function textToHeaders(raw: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const line of raw.split(/\r?\n/)) {
    const idx = line.indexOf(":");
    if (idx <= 0) continue;
    const k = line.slice(0, idx).trim();
    const v = line.slice(idx + 1).trim();
    if (k) out[k] = v;
  }
  return out;
}

function unlockLevelTone(level?: string, status?: string): Tone {
  const v = (level || "").toLowerCase();
  if (v === "full" || v === "unlocked" || status === "ok") return "ok";
  if (v === "partial") return "warn";
  if (v === "restricted" || v === "blocked" || status === "failed" || status === "timeout") {
    return "bad";
  }
  return "neutral";
}

function unlockLevelLabel(level?: string): string {
  switch ((level || "").toLowerCase()) {
    case "full":
      return t("完整解锁");
    case "partial":
      return t("部分解锁");
    case "restricted":
      return t("地区受限");
    case "unknown":
      return t("未命中 / 未知");
    default:
      return level || t("未知");
  }
}

export function ProbeStudioModal({
  open,
  onClose,
  initialProbe,
  isEdit,
  backends,
  onSaved,
}: {
  open: boolean;
  onClose: () => void;
  initialProbe: CustomProbe | null;
  isEdit: boolean;
  backends: AdminBackendDetail[];
  onSaved: () => Promise<void>;
}) {
  const { toast } = useToast();
  const [studioTab, setStudioTab] = useState<"basic" | "match" | "test">("basic");
  const [tierTab, setTierTab] = useState<TierKey>("full");
  const [probeForm, setProbeForm] = useState<CustomProbe>(EMPTY_PROBE);
  const [probeHeadersText, setProbeHeadersText] = useState("");
  const [statusDrafts, setStatusDrafts] = useState<Record<TierKey, string>>({
    full: "200",
    restricted: "",
    partial: "",
  });
  const [probeSaving, setProbeSaving] = useState(false);
  const [saveError, setSaveError] = useState("");

  // Live test state
  const [probeTestBackend, setProbeTestBackend] = useState("");
  const [probeTestNode, setProbeTestNode] = useState("");
  const [probeTesting, setProbeTesting] = useState(false);
  const [probeTestRes, setProbeTestRes] = useState<ProbeTestResultView | null>(
    null
  );
  const [rawJsonOpen, setRawJsonOpen] = useState(false);

  useEffect(() => {
    if (!open) return;
    const base: CustomProbe = initialProbe
      ? {
          ...EMPTY_PROBE,
          ...initialProbe,
          restricted: { ...(initialProbe.restricted || {}) },
          full: { ...(initialProbe.full || {}) },
          partial: { ...(initialProbe.partial || {}) },
        }
      : {
          ...EMPTY_PROBE,
          full: { status_codes: [200] },
          restricted: {},
          partial: {},
        };
    setProbeForm(base);
    setProbeHeadersText(headersToText(base.headers));
    setStatusDrafts({
      full: (base.full?.status_codes || []).join(", "),
      restricted: (base.restricted?.status_codes || []).join(", "),
      partial: (base.partial?.status_codes || []).join(", "),
    });
    setStudioTab("basic");
    setTierTab("full");
    setProbeTestRes(null);
    setRawJsonOpen(false);
    setSaveError("");
  }, [open, initialProbe]);

  function updateProbeTier(tier: TierKey, patch: Partial<ProbeMatch>) {
    setProbeForm((prev) => ({
      ...prev,
      [tier]: { ...(prev[tier] || {}), ...patch },
    }));
  }

  function commitStatusDraft(tier: TierKey, raw = statusDrafts[tier]) {
    const codes = parseStatusCodes(raw);
    updateProbeTier(tier, {
      status_codes: codes.length > 0 ? codes : undefined,
    });
    setStatusDrafts((prev) => ({
      ...prev,
      [tier]: codes.join(", "),
    }));
  }

  function buildProbePayload(fallbackForTest = false): CustomProbe {
    const fullCodes = parseStatusCodes(statusDrafts.full);
    const restrictedCodes = parseStatusCodes(statusDrafts.restricted);
    const partialCodes = parseStatusCodes(statusDrafts.partial);

    return {
      // Spread probeForm first to preserve optional fields cleanly
      ...probeForm,
      id: probeForm.id.trim() || (fallbackForTest ? "live_test" : ""),
      name: probeForm.name.trim() || (fallbackForTest ? "Live Test" : ""),
      name_en: (probeForm.name_en || "").trim(),
      group: (probeForm.group || "").trim(),
      description: (probeForm.description || "").trim(),
      order: Number.isFinite(Number(probeForm.order))
        ? Number(probeForm.order)
        : 0,
      enabled: Boolean(probeForm.enabled),
      url: probeForm.url.trim(),
      method: probeForm.method || "GET",
      headers: textToHeaders(probeHeadersText),
      body: probeForm.body || "",
      full: {
        ...(probeForm.full || {}),
        status_codes: fullCodes.length > 0 ? fullCodes : undefined,
      },
      restricted: {
        ...(probeForm.restricted || {}),
        status_codes: restrictedCodes.length > 0 ? restrictedCodes : undefined,
      },
      partial: {
        ...(probeForm.partial || {}),
        status_codes: partialCodes.length > 0 ? partialCodes : undefined,
      },
      restricted_url_regex: (probeForm.restricted_url_regex || "").trim(),
      full_url_regex: (probeForm.full_url_regex || "").trim(),
      partial_url_regex: (probeForm.partial_url_regex || "").trim(),
      partial_label: (probeForm.partial_label || "").trim(),
      region_regex: (probeForm.region_regex || "").trim(),
    };
  }

  async function saveProbe(e: React.FormEvent) {
    e.preventDefault();
    setSaveError("");
    setProbeSaving(true);
    try {
      const payload = buildProbePayload(false);
      if (isEdit) {
        await apiPut(`/v1/admin/probes/${encodeURIComponent(payload.id)}`, payload);
      } else {
        await apiPost("/v1/admin/probes", payload);
      }
      onClose();
      toast(t("自定义探测规则已保存并热生效。"), "ok");
      await onSaved();
    } catch (err) {
      const msg = err instanceof Error ? err.message : t("保存规则失败");
      setSaveError(msg);
      toast(msg, "error");
    } finally {
      setProbeSaving(false);
    }
  }

  async function runProbeLiveTest() {
    setProbeTesting(true);
    setProbeTestRes(null);
    setRawJsonOpen(false);
    try {
      const payload: Record<string, unknown> = {
        probe: buildProbePayload(true),
      };
      if (probeTestBackend) payload.backend_id = probeTestBackend;
      if (probeTestNode.trim()) {
        payload.node = { kind: "auto", value: probeTestNode.trim() };
      }
      const res = await apiPost<ProbeTestResultView>(
        "/v1/admin/probes/test",
        payload
      );
      setProbeTestRes(res);
    } catch (e) {
      toast(e instanceof Error ? e.message : t("在线试测失败"), "error");
    } finally {
      setProbeTesting(false);
    }
  }

  const currentTierMatch = probeForm[tierTab] || {};
  const tierTopUrlKey:
    | "full_url_regex"
    | "restricted_url_regex"
    | "partial_url_regex" =
    tierTab === "restricted"
      ? "restricted_url_regex"
      : tierTab === "partial"
        ? "partial_url_regex"
        : "full_url_regex";
  const showBodyField =
    (probeForm.method || "GET") === "POST" || Boolean(probeForm.body);

  function hasTierRule(tier: TierKey): boolean {
    const m = probeForm[tier] || {};
    const topKey =
      tier === "restricted"
        ? "restricted_url_regex"
        : tier === "partial"
          ? "partial_url_regex"
          : "full_url_regex";
    return Boolean(
      parseStatusCodes(statusDrafts[tier]).length > 0 ||
        (m.body_regex || "").trim() ||
        (m.header_regex || "").trim() ||
        (m.url_regex || "").trim() ||
        (probeForm[topKey] || "").trim()
    );
  }

  return (
    <Modal
      open={open}
      onClose={onClose}
      title={isEdit ? t("编辑自定义探测规则") : t("新建自定义探测规则")}
      subtitle={
        isEdit
          ? `${probeForm.name} (${probeForm.id})`
          : t("配置 HTTP 探测请求、多级正则判定规则并实时在线试测。")
      }
      size="lg"
      footer={
        <>
          <button
            type="button"
            onClick={onClose}
            className="btn-secondary rounded-lg px-4 py-2 text-xs font-medium"
          >
            {t("取消")}
          </button>
          <button
            type="submit"
            form="probe-studio-form"
            disabled={probeSaving}
            className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold"
          >
            {probeSaving && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
            {t("保存规则")}
          </button>
        </>
      }
    >
      <div className="mb-4">
        <SegmentedControl<"basic" | "match" | "test">
          size="sm"
          ariaLabel={t("探测编辑器步骤")}
          value={studioTab}
          onChange={setStudioTab}
          options={[
            { value: "basic", label: t("1. 基本信息与请求") },
            { value: "match", label: t("2. 判定规则与地区") },
            { value: "test", label: t("3. 在线试测") },
          ]}
        />
      </div>

      {saveError && (
        <div
          role="alert"
          className="mb-4 rounded-lg border border-[var(--bad-line)] bg-[var(--bad-soft)] px-3.5 py-2.5 text-xs font-medium text-[var(--bad)]"
        >
          {saveError}
        </div>
      )}

      <form id="probe-studio-form" onSubmit={saveProbe} className="space-y-4">
        {studioTab === "basic" && (
          <div className="space-y-3.5">
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("规则 ID（小写字母/数字/下划线）")}</span>
                <input
                  type="text"
                  required
                  disabled={isEdit}
                  value={probeForm.id}
                  onChange={(e) =>
                    setProbeForm((p) => ({ ...p, id: e.target.value }))
                  }
                  placeholder="my_stream"
                  className="field-input font-mono"
                />
              </label>
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("显示名称")}</span>
                <input
                  type="text"
                  required
                  value={probeForm.name}
                  onChange={(e) =>
                    setProbeForm((p) => ({ ...p, name: e.target.value }))
                  }
                  placeholder="My Streaming Service"
                  className="field-input"
                />
              </label>
            </div>

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("英文名称（可选，用于英文报告）")}</span>
                <input
                  type="text"
                  maxLength={64}
                  value={probeForm.name_en || ""}
                  onChange={(e) =>
                    setProbeForm((p) => ({ ...p, name_en: e.target.value }))
                  }
                  placeholder="My Streaming Service"
                  className="field-input"
                />
              </label>
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("分组标识（可选）")}</span>
                <input
                  type="text"
                  maxLength={32}
                  value={probeForm.group || ""}
                  onChange={(e) =>
                    setProbeForm((p) => ({ ...p, group: e.target.value }))
                  }
                  placeholder={t("例如：ai / global / jp / tw")}
                  className="field-input font-mono text-xs"
                />
              </label>
            </div>

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-[1fr_110px]">
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("说明描述（可选）")}</span>
                <input
                  type="text"
                  value={probeForm.description || ""}
                  onChange={(e) =>
                    setProbeForm((p) => ({ ...p, description: e.target.value }))
                  }
                  placeholder={t("简述该探测项用途，将显示在工作台选择提示中")}
                  className="field-input"
                />
              </label>
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("排序权重")}</span>
                <input
                  type="number"
                  value={probeForm.order ?? 0}
                  onChange={(e) =>
                    setProbeForm((p) => ({
                      ...p,
                      order: Number(e.target.value) || 0,
                    }))
                  }
                  className="field-input tabular-nums"
                />
              </label>
            </div>

            <div className="grid grid-cols-[110px_1fr] gap-2">
              <Select
                ariaLabel="HTTP Method"
                value={probeForm.method || "GET"}
                onChange={(v) => setProbeForm((p) => ({ ...p, method: v }))}
                className="font-mono text-xs"
                options={[
                  { value: "GET", label: "GET" },
                  { value: "POST", label: "POST" },
                  { value: "HEAD", label: "HEAD" },
                ]}
              />
              <input
                type="url"
                required
                value={probeForm.url}
                onChange={(e) =>
                  setProbeForm((p) => ({ ...p, url: e.target.value }))
                }
                placeholder="https://example.com/api/check"
                className="field-input font-mono text-xs"
              />
            </div>

            <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("请求头（每行 Key: Value）")}</span>
              <textarea
                rows={3}
                value={probeHeadersText}
                onChange={(e) => setProbeHeadersText(e.target.value)}
                placeholder="Accept: application/json"
                className="field-input font-mono text-xs"
              />
            </label>

            {showBodyField && (
              <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("请求体 (Body)")}</span>
                <textarea
                  rows={3}
                  value={probeForm.body || ""}
                  onChange={(e) =>
                    setProbeForm((p) => ({ ...p, body: e.target.value }))
                  }
                  placeholder={`{"query":"..."}`}
                  className="field-input font-mono text-xs"
                />
              </label>
            )}

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("超时（1–30 秒）")}</span>
                <input
                  type="number"
                  min={1}
                  max={30}
                  value={probeForm.timeout_seconds || 8}
                  onChange={(e) =>
                    setProbeForm((p) => ({
                      ...p,
                      timeout_seconds: Number(e.target.value),
                    }))
                  }
                  className="field-input tabular-nums"
                />
              </label>
              <div className="flex flex-wrap items-end gap-4 pb-1.5">
                <Toggle
                  checked={probeForm.follow_redirects !== false}
                  onChange={(v) =>
                    setProbeForm((p) => ({ ...p, follow_redirects: v }))
                  }
                  label={t("跟随 HTTP 重定向")}
                />
                <Toggle
                  checked={Boolean(probeForm.enabled)}
                  onChange={(v) =>
                    setProbeForm((p) => ({ ...p, enabled: v }))
                  }
                  label={t("启用规则")}
                />
              </div>
            </div>
          </div>
        )}

        {studioTab === "match" && (
          <div className="space-y-4">
            <SegmentedControl<TierKey>
              size="sm"
              ariaLabel={t("判定级别")}
              value={tierTab}
              onChange={setTierTab}
              options={[
                {
                  value: "full",
                  label: t("完整解锁"),
                  badge: hasTierRule("full") ? "✓" : undefined,
                },
                {
                  value: "restricted",
                  label: t("地区受限"),
                  badge: hasTierRule("restricted") ? "✓" : undefined,
                },
                {
                  value: "partial",
                  label: t("部分解锁"),
                  badge: hasTierRule("partial") ? "✓" : undefined,
                },
              ]}
            />

            <div className="space-y-3 rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/30 p-3.5">
              <div className="text-[11px] font-semibold text-[var(--muted)]">
                {t("组合判定条件（以下非空字段需同时满足 AND）")}
              </div>
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("匹配 HTTP 状态码（逗号分隔）")}</span>
                  <input
                    type="text"
                    value={statusDrafts[tierTab]}
                    onChange={(e) =>
                      setStatusDrafts((prev) => ({
                        ...prev,
                        [tierTab]: e.target.value,
                      }))
                    }
                    onBlur={() => commitStatusDraft(tierTab)}
                    placeholder="200, 204"
                    className="field-input font-mono text-xs"
                  />
                </label>
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("响应体正则 (body_regex)")}</span>
                  <input
                    type="text"
                    value={currentTierMatch.body_regex || ""}
                    onChange={(e) =>
                      updateProbeTier(tierTab, { body_regex: e.target.value })
                    }
                    placeholder={`"available":true`}
                    className="field-input font-mono text-xs"
                  />
                </label>
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("响应头正则 (header_regex)")}</span>
                  <input
                    type="text"
                    value={currentTierMatch.header_regex || ""}
                    onChange={(e) =>
                      updateProbeTier(tierTab, { header_regex: e.target.value })
                    }
                    className="field-input font-mono text-xs"
                  />
                </label>
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("组合最终 URL 正则 (url_regex)")}</span>
                  <input
                    type="text"
                    value={currentTierMatch.url_regex || ""}
                    onChange={(e) =>
                      updateProbeTier(tierTab, { url_regex: e.target.value })
                    }
                    className="field-input font-mono text-xs"
                  />
                </label>
              </div>
            </div>

            <div className="space-y-1.5 rounded-xl border border-[var(--line)] bg-[var(--surface)] p-3.5">
              <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span>{t("顶层独立 URL 正则（OR 命中）")}</span>
                  <code className="rounded bg-[var(--surface-2)] px-1.5 py-0.5 font-mono text-[11px] text-[var(--brand-ink)]">
                    {tierTopUrlKey}
                  </code>
                </div>
                <input
                  type="text"
                  value={probeForm[tierTopUrlKey] || ""}
                  onChange={(e) =>
                    setProbeForm((p) => ({
                      ...p,
                      [tierTopUrlKey]: e.target.value,
                    }))
                  }
                  placeholder={
                    tierTab === "restricted"
                      ? "(?i)/not-available|/unsupported|/geo-block"
                      : tierTab === "partial"
                        ? "(?i)/preview|/lite"
                        : "(?i)/app|/watch"
                  }
                  className="field-input font-mono text-xs"
                />
              </label>
              <p className="text-[11px] leading-relaxed text-[var(--muted)]">
                {t(
                  "独立于上方组合条件：只要最终跳转 URL 匹配此正则即直接判定为当前级别，无需同时满足状态码或响应体条件。"
                )}
              </p>
            </div>

            {tierTab === "partial" && (
              <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("部分解锁标签（如：仅自制剧）")}</span>
                <input
                  type="text"
                  value={probeForm.partial_label || ""}
                  onChange={(e) =>
                    setProbeForm((p) => ({
                      ...p,
                      partial_label: e.target.value,
                    }))
                  }
                  className="field-input"
                />
              </label>
            )}

            <div className="grid grid-cols-1 gap-3 border-t border-[var(--line)] pt-3 sm:grid-cols-2">
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("地区提取正则（第 1 捕获组）")}</span>
                <input
                  type="text"
                  value={probeForm.region_regex || ""}
                  onChange={(e) =>
                    setProbeForm((p) => ({
                      ...p,
                      region_regex: e.target.value,
                    }))
                  }
                  placeholder={`"country":"([A-Z]{2})"`}
                  className="field-input font-mono text-xs"
                />
              </label>
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("地区提取来源")}</span>
                <Select
                  ariaLabel={t("地区提取来源")}
                  value={probeForm.region_source || "body"}
                  onChange={(v) =>
                    setProbeForm((p) => ({ ...p, region_source: v }))
                  }
                  options={[
                    { value: "body", label: t("响应体 (body)") },
                    { value: "header", label: t("响应头 (header)") },
                    { value: "url", label: t("最终 URL (url)") },
                  ]}
                />
              </label>
            </div>
          </div>
        )}

        {studioTab === "test" && (
          <div className="space-y-3.5">
            <div className="text-xs font-semibold text-[var(--ink)]">
              {t("在线规则试测器")}
            </div>
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("测速后端（留空直连本机）")}</span>
                <Select
                  ariaLabel={t("测速后端（留空直连本机）")}
                  value={probeTestBackend}
                  onChange={setProbeTestBackend}
                  options={[
                    { value: "", label: t("控制端直接请求") },
                    ...backends
                      .filter((b) => b.state === "online")
                      .map((b) => ({ value: b.id, label: b.name })),
                  ]}
                />
              </label>
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("示例代理节点（可选）")}</span>
                <input
                  type="text"
                  value={probeTestNode}
                  onChange={(e) => setProbeTestNode(e.target.value)}
                  placeholder="ss://... / vless://..."
                  className="field-input font-mono text-xs"
                />
              </label>
            </div>

            <button
              type="button"
              disabled={probeTesting || !probeForm.url.trim()}
              onClick={runProbeLiveTest}
              className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-medium"
            >
              {probeTesting ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <FlaskConical className="h-3.5 w-3.5" />
              )}
              {t("立即试测")}
            </button>

            {/* Structured Live Diagnostic Card */}
            {probeTestRes && (
              <div className="space-y-3 rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/35 p-3.5 text-xs">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <Badge
                      tone={unlockLevelTone(
                        probeTestRes.unlock_level,
                        probeTestRes.status
                      )}
                    >
                      {unlockLevelLabel(probeTestRes.unlock_level)}
                    </Badge>
                    {probeTestRes.region && (
                      <Badge tone="brand">
                        <Globe className="h-3 w-3" />
                        {probeTestRes.region}
                      </Badge>
                    )}
                    {typeof probeTestRes.http_status === "number" &&
                      probeTestRes.http_status > 0 && (
                        <Badge tone="neutral" className="font-mono tabular-nums">
                          HTTP {probeTestRes.http_status}
                        </Badge>
                      )}
                    {probeTestRes.matched_rule && (
                      <Badge tone="info" className="font-mono">
                        {t("命中")}: {probeTestRes.matched_rule}
                      </Badge>
                    )}
                  </div>
                  {typeof probeTestRes.duration_ms === "number" && (
                    <span className="inline-flex items-center gap-1 font-mono text-[11px] tabular-nums text-[var(--muted)]">
                      <Clock className="h-3 w-3" />
                      {probeTestRes.duration_ms} ms
                    </span>
                  )}
                </div>

                {(probeTestRes.summary || probeTestRes.message) && (
                  <div className="space-y-1 text-[var(--ink)]">
                    {probeTestRes.summary && (
                      <div className="font-medium">{probeTestRes.summary}</div>
                    )}
                    {probeTestRes.message &&
                      probeTestRes.message !== probeTestRes.summary && (
                        <div className="text-[11px] text-[var(--muted)]">
                          {probeTestRes.message}
                        </div>
                      )}
                  </div>
                )}

                {probeTestRes.final_url && (
                  <div className="flex items-center gap-2 rounded-lg border border-[var(--line)] bg-[var(--surface)] px-2.5 py-1.5">
                    <Link2 className="h-3.5 w-3.5 shrink-0 text-[var(--muted)]" />
                    <code className="min-w-0 flex-1 truncate font-mono text-[11px] text-[var(--ink-2)]">
                      {probeTestRes.final_url}
                    </code>
                    <button
                      type="button"
                      onClick={async () => {
                        await copyText(probeTestRes.final_url || "");
                        toast(t("已复制最终 URL。"), "ok");
                      }}
                      className="btn-ghost shrink-0 rounded p-0.5 text-[var(--muted)] hover:text-[var(--ink)]"
                      title={t("复制")}
                    >
                      <Copy className="h-3 w-3" />
                    </button>
                  </div>
                )}

                {probeTestRes.body_snippet && (
                  <div className="space-y-1">
                    <div className="text-[11px] font-medium text-[var(--muted)]">
                      {t("响应片段")}
                    </div>
                    <pre className="max-h-24 overflow-auto rounded-lg border border-[var(--line)] bg-[var(--surface)] p-2 font-mono text-[11px] leading-relaxed text-[var(--ink-2)]">
                      {probeTestRes.body_snippet}
                    </pre>
                  </div>
                )}

                <div className="border-t border-[var(--line)] pt-2">
                  <button
                    type="button"
                    onClick={() => setRawJsonOpen((v) => !v)}
                    className="inline-flex items-center gap-1 text-[11px] font-medium text-[var(--muted)] hover:text-[var(--ink)]"
                  >
                    <Terminal className="h-3 w-3" />
                    {rawJsonOpen ? t("收起原始 JSON") : t("查看原始 JSON")}
                    {rawJsonOpen ? (
                      <ChevronUp className="h-3 w-3" />
                    ) : (
                      <ChevronDown className="h-3 w-3" />
                    )}
                  </button>
                  {rawJsonOpen && (
                    <pre className="mt-2 max-h-48 overflow-auto rounded-lg border border-[var(--line)] bg-[var(--surface)] p-2.5 font-mono text-[11px] text-[var(--ink-2)]">
                      {JSON.stringify(probeTestRes, null, 2)}
                    </pre>
                  )}
                </div>
              </div>
            )}
          </div>
        )}
      </form>
    </Modal>
  );
}
