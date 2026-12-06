import React, { useCallback, useEffect, useMemo, useState } from "react";
import {
  CheckCircle2,
  Code2,
  Download,
  Edit3,
  FlaskConical,
  Gauge,
  Globe,
  Layers,
  Loader2,
  Play,
  Plus,
  Sparkles,
  Target,
  Trash2,
  Upload,
} from "lucide-react";
import { t } from "@/i18n";
import { useToast } from "@/context/ToastContext";
import { api, apiDel, apiPost, apiPut } from "@/lib/api";
import { downloadTextFile } from "@/lib/format";
import {
  AlertBanner,
  Badge,
  Card,
  EmptyState,
  Modal,
  Select,
  Toggle,
} from "@/components/ui";
import type {
  AdminBackendDetail,
  CustomProbe,
  ProbeMatch,
  ScriptDetail,
  SystemSettingsView,
  TargetSpec,
} from "@/types/api";

const PURPOSE_META: Record<string, { group: string; label: string }> = {
  latency: { group: "基础连通与延迟", label: "HTTP 延迟探测" },
  download: { group: "带宽测速", label: "下载测速目标" },
  upload: { group: "带宽测速", label: "上传测速目标" },
  speedtest: { group: "带宽测速", label: "Speedtest 测速" },
  entry_echo: { group: "入口与出口拓扑", label: "入口回显" },
  exit_echo: { group: "入口与出口拓扑", label: "出口回显（双栈）" },
  exit_echo_v4: { group: "入口与出口拓扑", label: "出口回显 IPv4" },
  exit_echo_v6: { group: "入口与出口拓扑", label: "出口回显 IPv6" },
  dns: { group: "入口与出口拓扑", label: "DNS 地区解析" },
  udp_echo: { group: "入口与出口拓扑", label: "UDP NAT 探测" },
  ip_risk: { group: "入口与出口拓扑", label: "IP 风险评估" },
  service: { group: "内置流媒体与 AI 解锁", label: "内置服务解锁" },
  ssh: { group: "其他", label: "SSH 连通探测" },
};

const EMPTY_PROBE: CustomProbe = {
  id: "",
  name: "",
  description: "",
  enabled: true,
  url: "",
  method: "GET",
  headers: {},
  body: "",
  follow_redirects: true,
  timeout_seconds: 8,
  restricted: {},
  full: { status_codes: [200] },
  partial: {},
  partial_label: "",
  region_regex: "",
  region_source: "body",
};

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

export function AdminTesting({
  subTab,
  settings,
  backends,
  onReload,
  onSubTabChange,
}: {
  subTab: string;
  settings: SystemSettingsView;
  backends: AdminBackendDetail[];
  onReload: () => Promise<void>;
  onSubTabChange: (sub: string) => void;
}) {
  const { toast, confirm } = useToast();
  const activeTab: "targets" | "probes" | "scripts" =
    subTab === "probes"
      ? "probes"
      : subTab === "scripts"
        ? "scripts"
        : "targets";

  // Global task & speed settings
  const [maxBackends, setMaxBackends] = useState(
    settings.task?.max_backends || 1
  );
  const [defDl, setDefDl] = useState(
    settings.speed?.default_download_seconds || 0
  );
  const [maxDl, setMaxDl] = useState(settings.speed?.max_download_seconds || 0);
  const [defUl, setDefUl] = useState(
    settings.speed?.default_upload_seconds || 0
  );
  const [maxUl, setMaxUl] = useState(settings.speed?.max_upload_seconds || 0);
  const [defDlThreads, setDefDlThreads] = useState(
    settings.speed?.default_download_threads || 0
  );
  const [maxDlThreads, setMaxDlThreads] = useState(
    settings.speed?.max_download_threads || 0
  );
  const [defUlThreads, setDefUlThreads] = useState(
    settings.speed?.default_upload_threads || 0
  );
  const [maxUlThreads, setMaxUlThreads] = useState(
    settings.speed?.max_upload_threads || 0
  );
  const [savingLimits, setSavingLimits] = useState(false);
  const [targetPresetsOpen, setTargetPresetsOpen] = useState(false);

  // Target edit modal (instant-save)
  const [targetModalOpen, setTargetModalOpen] = useState(false);
  const [targetEditIdx, setTargetEditIdx] = useState<number>(-1);
  const [targetForm, setTargetForm] = useState<TargetSpec>({
    purpose: "latency",
    url: "",
    service: "",
    http_header: "",
  });
  const [targetSaving, setTargetSaving] = useState(false);
  const [targetTesting, setTargetTesting] = useState(false);
  const [targetTestRes, setTargetTestRes] = useState<{
    ok: boolean;
    status_code?: number;
    latency_ms?: number;
    error?: string;
  } | null>(null);

  // Custom Probes & 13-Pack Preset Library & 3-Tab Studio Modal
  const [packsOpen, setPacksOpen] = useState(false);
  const [applyingPack, setApplyingPack] = useState("");
  const [studioOpen, setStudioOpen] = useState(false);
  const [studioIsEdit, setStudioIsEdit] = useState(false);
  const [studioTab, setStudioTab] = useState<"basic" | "match" | "test">("basic");
  const [tierTab, setTierTab] = useState<"full" | "restricted" | "partial">("full");
  const [probeForm, setProbeForm] = useState<CustomProbe>(EMPTY_PROBE);
  const [probeHeadersText, setProbeHeadersText] = useState("");
  const [probeSaving, setProbeSaving] = useState(false);
  const [probeTestBackend, setProbeTestBackend] = useState("");
  const [probeTestNode, setProbeTestNode] = useState("");
  const [probeTesting, setProbeTesting] = useState(false);
  const [probeTestRes, setProbeTestRes] = useState<Record<string, unknown> | null>(
    null
  );

  // Scripts CRUD
  const [scripts, setScripts] = useState<ScriptDetail[]>([]);
  const [scriptsLoading, setScriptsLoading] = useState(false);
  const [scriptModalOpen, setScriptModalOpen] = useState(false);
  const [scriptEditId, setScriptEditId] = useState<string | null>(null);
  const [scriptForm, setScriptForm] = useState({
    id: "",
    name: "",
    item_id: "",
    version: "1",
    description: "",
    timeout_seconds: 20,
    enabled: true,
    code: "",
  });
  const [scriptSaving, setScriptSaving] = useState(false);

  // JSON import modal
  const [importJson, setImportJson] = useState("");
  const [importKind, setImportKind] = useState<"targets" | "probes">("targets");
  const [importing, setImporting] = useState(false);

  useEffect(() => {
    setMaxBackends(settings.task?.max_backends || 1);
    setDefDl(settings.speed?.default_download_seconds || 0);
    setMaxDl(settings.speed?.max_download_seconds || 0);
    setDefUl(settings.speed?.default_upload_seconds || 0);
    setMaxUl(settings.speed?.max_upload_seconds || 0);
    setDefDlThreads(settings.speed?.default_download_threads || 0);
    setMaxDlThreads(settings.speed?.max_download_threads || 0);
    setDefUlThreads(settings.speed?.default_upload_threads || 0);
    setMaxUlThreads(settings.speed?.max_upload_threads || 0);
  }, [settings]);

  const loadScripts = useCallback(async () => {
    setScriptsLoading(true);
    try {
      const res = await api<{ scripts: ScriptDetail[] }>("/v1/admin/scripts");
      setScripts(res.scripts || []);
    } catch {
      setScripts([]);
    } finally {
      setScriptsLoading(false);
    }
  }, []);

  useEffect(() => {
    if (activeTab === "scripts") loadScripts();
  }, [activeTab, loadScripts]);

  const groupedTargets = useMemo(() => {
    const map = new Map<string, { item: TargetSpec; index: number }[]>();
    (settings.targets || []).forEach((item, index) => {
      const group = PURPOSE_META[item.purpose]?.group || "其他";
      if (!map.has(group)) map.set(group, []);
      map.get(group)!.push({ item, index });
    });
    return Array.from(map.entries());
  }, [settings.targets]);

  async function saveSpeedAndTask(e: React.FormEvent) {
    e.preventDefault();
    setSavingLimits(true);
    try {
      await Promise.all([
        apiPut("/v1/admin/settings/task", {
          max_backends: Math.max(1, Number(maxBackends) || 1),
        }),
        apiPut("/v1/admin/settings/speed", {
          default_download_seconds: Math.max(0, Number(defDl) || 0),
          max_download_seconds: Math.max(0, Number(maxDl) || 0),
          default_upload_seconds: Math.max(0, Number(defUl) || 0),
          max_upload_seconds: Math.max(0, Number(maxUl) || 0),
          default_download_threads: Math.max(0, Number(defDlThreads) || 0),
          max_download_threads: Math.max(0, Number(maxDlThreads) || 0),
          default_upload_threads: Math.max(0, Number(defUlThreads) || 0),
          max_upload_threads: Math.max(0, Number(maxUlThreads) || 0),
        }),
      ]);
      toast(t("全局测速与任务上限已保存。"), "ok");
      await onReload();
    } catch (err) {
      toast(err instanceof Error ? err.message : t("保存失败"), "error");
    } finally {
      setSavingLimits(false);
    }
  }

  async function applyTargetPreset(presetId: string) {
    const preset = settings.target_presets?.find((p) => p.id === presetId);
    if (!preset) return;
    const cur = [...(settings.targets || [])];
    const seen = new Set(cur.map((x) => `${x.purpose}|${x.service || ""}|${x.url}`));
    let added = 0;
    for (const item of preset.targets) {
      const k = `${item.purpose}|${item.service || ""}|${item.url}`;
      if (!seen.has(k)) {
        seen.add(k);
        cur.push(item);
        added++;
      }
    }
    if (added === 0) {
      toast(t("该预设目标已全部在列表中。"), "info");
      return;
    }
    try {
      await apiPut("/v1/admin/settings/targets", { targets: cur });
      toast(t("已添加 {0} 条检测目标并热生效。", added), "ok");
      await onReload();
    } catch (e) {
      toast(e instanceof Error ? e.message : t("应用预设失败"), "error");
    }
  }

  async function saveTargetModal(e: React.FormEvent) {
    e.preventDefault();
    setTargetSaving(true);
    try {
      const next = [...(settings.targets || [])];
      if (targetEditIdx >= 0) next[targetEditIdx] = targetForm;
      else next.push(targetForm);
      await apiPut("/v1/admin/settings/targets", { targets: next });
      setTargetModalOpen(false);
      toast(t("检测目标已保存并热生效。"), "ok");
      await onReload();
    } catch (err) {
      toast(err instanceof Error ? err.message : t("保存目标失败"), "error");
    } finally {
      setTargetSaving(false);
    }
  }

  async function deleteTarget(idx: number) {
    const ok = await confirm({
      title: t("删除此检测目标"),
      message: t("删除后立即生效，沿用全局目标的节点将同步更新。"),
      confirmText: t("删除"),
      danger: true,
    });
    if (!ok) return;
    const next = (settings.targets || []).filter((_, i) => i !== idx);
    try {
      await apiPut("/v1/admin/settings/targets", { targets: next });
      toast(t("已删除检测目标。"), "ok");
      await onReload();
    } catch (e) {
      toast(e instanceof Error ? e.message : t("删除失败"), "error");
    }
  }

  async function testSingleTarget() {
    setTargetTesting(true);
    setTargetTestRes(null);
    try {
      const res = await apiPost<{
        ok: boolean;
        status_code?: number;
        latency_ms?: number;
        error?: string;
      }>("/v1/admin/settings/targets/test", targetForm);
      setTargetTestRes(res);
    } catch (e) {
      setTargetTestRes({
        ok: false,
        error: e instanceof Error ? e.message : t("测试失败"),
      });
    } finally {
      setTargetTesting(false);
    }
  }

  // Custom Probes actions
  function openProbeStudio(probe?: CustomProbe) {
    if (probe) {
      setStudioIsEdit(true);
      setProbeForm({
        ...EMPTY_PROBE,
        ...probe,
        restricted: { ...(probe.restricted || {}) },
        full: { ...(probe.full || {}) },
        partial: { ...(probe.partial || {}) },
      });
      setProbeHeadersText(headersToText(probe.headers));
    } else {
      setStudioIsEdit(false);
      setProbeForm({ ...EMPTY_PROBE });
      setProbeHeadersText("");
    }
    setStudioTab("basic");
    setTierTab("full");
    setProbeTestRes(null);
    setStudioOpen(true);
  }

  function updateProbeTier(
    tier: "full" | "restricted" | "partial",
    patch: Partial<ProbeMatch>
  ) {
    setProbeForm((prev) => ({
      ...prev,
      [tier]: { ...(prev[tier] || {}), ...patch },
    }));
  }

  async function saveProbe(e: React.FormEvent) {
    e.preventDefault();
    setProbeSaving(true);
    try {
      const payload: CustomProbe = {
        ...probeForm,
        id: probeForm.id.trim(),
        name: probeForm.name.trim(),
        url: probeForm.url.trim(),
        headers: textToHeaders(probeHeadersText),
      };
      if (studioIsEdit) {
        await apiPut(`/v1/admin/probes/${encodeURIComponent(payload.id)}`, payload);
      } else {
        await apiPost("/v1/admin/probes", payload);
      }
      setStudioOpen(false);
      toast(t("自定义探测规则已保存并热生效。"), "ok");
      await onReload();
    } catch (err) {
      toast(err instanceof Error ? err.message : t("保存规则失败"), "error");
    } finally {
      setProbeSaving(false);
    }
  }

  async function toggleProbeEnabled(p: CustomProbe) {
    try {
      await apiPut(`/v1/admin/probes/${encodeURIComponent(p.id)}`, {
        ...p,
        enabled: !p.enabled,
      });
      await onReload();
    } catch (e) {
      toast(e instanceof Error ? e.message : t("切换状态失败"), "error");
    }
  }

  async function deleteProbe(p: CustomProbe) {
    const ok = await confirm({
      title: t("删除探测规则「{0}」", p.name),
      message: t("历史任务报告保留快照不受影响，确定删除？"),
      confirmText: t("删除"),
      danger: true,
    });
    if (!ok) return;
    try {
      await apiDel(`/v1/admin/probes/${encodeURIComponent(p.id)}`);
      toast(t("已删除探测规则。"), "ok");
      await onReload();
    } catch (e) {
      toast(e instanceof Error ? e.message : t("删除失败"), "error");
    }
  }

  async function applyProbePack(packId: string) {
    setApplyingPack(packId);
    try {
      const res = await apiPost<{ added?: number }>(
        "/v1/admin/probes/presets",
        packId === "all" ? { all: true } : { pack_ids: [packId] }
      );
      toast(t("已导入 {0} 条区域解锁规则。", res.added ?? 0), "ok");
      await onReload();
    } catch (e) {
      toast(e instanceof Error ? e.message : t("导入预设包失败"), "error");
    } finally {
      setApplyingPack("");
    }
  }

  async function runProbeLiveTest() {
    setProbeTesting(true);
    setProbeTestRes(null);
    try {
      const payload: Record<string, unknown> = {
        probe: {
          ...probeForm,
          id: probeForm.id.trim() || "live_test",
          name: probeForm.name.trim() || "Live Test",
          headers: textToHeaders(probeHeadersText),
        },
      };
      if (probeTestBackend) payload.backend_id = probeTestBackend;
      if (probeTestNode.trim()) {
        payload.node = { kind: "auto", value: probeTestNode.trim() };
      }
      const res = await apiPost<Record<string, unknown>>(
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

  // Scripts CRUD
  async function openEditScript(s: ScriptDetail) {
    try {
      const full = await api<ScriptDetail>(
        `/v1/admin/scripts/${encodeURIComponent(s.id)}`
      );
      setScriptEditId(full.id);
      setScriptForm({
        id: full.id,
        name: full.name,
        item_id: full.item_id,
        version: full.version || "1",
        description: full.description || "",
        timeout_seconds: full.timeout_seconds || 20,
        enabled: full.enabled,
        code: full.code || "",
      });
      setScriptModalOpen(true);
    } catch (e) {
      toast(e instanceof Error ? e.message : t("读取脚本失败"), "error");
    }
  }

  async function saveScript(e: React.FormEvent) {
    e.preventDefault();
    setScriptSaving(true);
    try {
      if (scriptEditId) {
        await apiPut(`/v1/admin/scripts/${encodeURIComponent(scriptEditId)}`, {
          name: scriptForm.name,
          item_id: scriptForm.item_id,
          version: scriptForm.version,
          description: scriptForm.description,
          timeout_seconds: Number(scriptForm.timeout_seconds) || 20,
          enabled: scriptForm.enabled,
          code: scriptForm.code,
        });
      } else {
        await apiPost("/v1/admin/scripts", {
          ...scriptForm,
          source: scriptForm.code,
        });
      }
      setScriptModalOpen(false);
      toast(t("扩展脚本已保存。"), "ok");
      await loadScripts();
    } catch (err) {
      toast(err instanceof Error ? err.message : t("保存脚本失败"), "error");
    } finally {
      setScriptSaving(false);
    }
  }

  async function importJSONConfig() {
    setImporting(true);
    try {
      const parsed = JSON.parse(importJson);
      if (!Array.isArray(parsed)) throw new Error(t("请输入 JSON 数组"));
      if (importKind === "targets") {
        await apiPut("/v1/admin/settings/targets", { targets: parsed });
        toast(t("已导入 {0} 条检测目标。", parsed.length), "ok");
      } else {
        await apiPut("/v1/admin/probes", { probes: parsed });
        toast(t("已导入 {0} 条自定义探测规则。", parsed.length), "ok");
      }
      setImportJson("");
      await onReload();
    } catch (e) {
      toast(e instanceof Error ? e.message : t("JSON 导入失败"), "error");
    } finally {
      setImporting(false);
    }
  }

  const currentTierMatch = probeForm[tierTab] || {};

  return (
    <div className="space-y-5">
      {/* Sub-tabs */}
      <div className="flex w-full flex-wrap gap-1 rounded-xl border border-[var(--line)] bg-[var(--surface)] p-1 sm:inline-flex sm:w-auto">
        {[
          { id: "targets", label: t("基础检测目标与测速"), icon: <Target className="h-3.5 w-3.5" /> },
          { id: "probes", label: t("自定义解锁探测"), icon: <Globe className="h-3.5 w-3.5" /> },
          { id: "scripts", label: t("高级（脚本与导入导出）"), icon: <Code2 className="h-3.5 w-3.5" /> },
        ].map((item) => (
          <button
            key={item.id}
            type="button"
            onClick={() => onSubTabChange(item.id)}
            className={`inline-flex items-center gap-1.5 rounded-lg px-3.5 py-1.5 text-xs font-medium transition-colors ${
              activeTab === item.id
                ? "bg-[var(--brand)] text-[var(--brand-on)]"
                : "text-[var(--muted)] hover:text-[var(--ink)]"
            }`}
          >
            {item.icon}
            {item.label}
          </button>
        ))}
      </div>

      {/* Sub-tab 1: Base Targets & Global Speed Limits */}
      {activeTab === "targets" && (
        <div className="space-y-5">
          <Card
            title={
              <span className="inline-flex items-center gap-1.5">
                <Gauge className="h-4 w-4 text-[var(--brand)]" />
                {t("全局测速与任务上限")}
              </span>
            }
            subtitle={t(
              "时长设为 0 表示引擎默认（15 秒）或不设上限；线程设为 0 表示默认 1 线程或不设上限（硬上限 32）。"
            )}
          >
            <form onSubmit={saveSpeedAndTask} className="space-y-4">
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-5">
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("单次最多选执行节点数")}</span>
                  <input
                    type="number"
                    min={1}
                    max={20}
                    value={maxBackends}
                    onChange={(e) => setMaxBackends(Number(e.target.value))}
                    className="field-input tabular-nums"
                  />
                </label>
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("默认下载时长（秒）")}</span>
                  <input
                    type="number"
                    min={0}
                    value={defDl}
                    onChange={(e) => setDefDl(Number(e.target.value))}
                    className="field-input tabular-nums"
                  />
                </label>
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("最大下载时长（秒）")}</span>
                  <input
                    type="number"
                    min={0}
                    value={maxDl}
                    onChange={(e) => setMaxDl(Number(e.target.value))}
                    className="field-input tabular-nums"
                  />
                </label>
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("默认上传时长（秒）")}</span>
                  <input
                    type="number"
                    min={0}
                    value={defUl}
                    onChange={(e) => setDefUl(Number(e.target.value))}
                    className="field-input tabular-nums"
                  />
                </label>
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("最大上传时长（秒）")}</span>
                  <input
                    type="number"
                    min={0}
                    value={maxUl}
                    onChange={(e) => setMaxUl(Number(e.target.value))}
                    className="field-input tabular-nums"
                  />
                </label>
              </div>

              <div className="grid grid-cols-1 gap-3 border-t border-[var(--line)] pt-3.5 sm:grid-cols-2 lg:grid-cols-4">
                <div className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("默认下载线程数")}</span>
                  <input
                    type="number"
                    min={0}
                    max={32}
                    value={defDlThreads}
                    onChange={(e) => setDefDlThreads(Number(e.target.value))}
                    className="field-input tabular-nums"
                  />
                  <div className="flex flex-wrap gap-1 pt-0.5">
                    {[1, 4, 8].map((n) => (
                      <button
                        key={n}
                        type="button"
                        onClick={() => setDefDlThreads(n)}
                        className={`rounded-md border px-2 py-0.5 text-[10px] font-medium tabular-nums ${
                          defDlThreads === n
                            ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                            : "border-[var(--line)] text-[var(--muted)]"
                        }`}
                      >
                        {n}T
                      </button>
                    ))}
                  </div>
                </div>
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("最大下载线程数 (0=不限)")}</span>
                  <input
                    type="number"
                    min={0}
                    max={32}
                    value={maxDlThreads}
                    onChange={(e) => setMaxDlThreads(Number(e.target.value))}
                    className="field-input tabular-nums"
                  />
                </label>
                <div className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("默认上传线程数")}</span>
                  <input
                    type="number"
                    min={0}
                    max={32}
                    value={defUlThreads}
                    onChange={(e) => setDefUlThreads(Number(e.target.value))}
                    className="field-input tabular-nums"
                  />
                  <div className="flex flex-wrap gap-1 pt-0.5">
                    {[1, 4, 8].map((n) => (
                      <button
                        key={n}
                        type="button"
                        onClick={() => setDefUlThreads(n)}
                        className={`rounded-md border px-2 py-0.5 text-[10px] font-medium tabular-nums ${
                          defUlThreads === n
                            ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                            : "border-[var(--line)] text-[var(--muted)]"
                        }`}
                      >
                        {n}T
                      </button>
                    ))}
                  </div>
                </div>
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("最大上传线程数 (0=不限)")}</span>
                  <input
                    type="number"
                    min={0}
                    max={32}
                    value={maxUlThreads}
                    onChange={(e) => setMaxUlThreads(Number(e.target.value))}
                    className="field-input tabular-nums"
                  />
                </label>
              </div>

              <div>
                <button
                  type="submit"
                  disabled={savingLimits}
                  className="btn-primary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-semibold"
                >
                  {savingLimits && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                  {t("保存全局参数")}
                </button>
              </div>
            </form>
          </Card>

          <Card
            title={t("共享检测目标")}
            subtitle={t("保存即热生效，所有本机与沿用全局目标的在线反向节点将自动同步。")}
            actions={
              <>
                {(settings.target_presets || []).length > 0 && (
                  <button
                    type="button"
                    onClick={() => setTargetPresetsOpen((v) => !v)}
                    className="btn-secondary inline-flex items-center gap-1.5 rounded-xl px-3 py-1.5 text-xs font-medium"
                  >
                    <Sparkles className="h-3.5 w-3.5 text-[var(--brand-ink)]" />
                    {targetPresetsOpen ? t("收起目标预设") : t("预览并启用目标预设")}
                  </button>
                )}
                <button
                  type="button"
                  onClick={() => {
                    setTargetEditIdx(-1);
                    setTargetForm({
                      purpose: "latency",
                      url: "",
                      service: "",
                      http_header: "",
                    });
                    setTargetTestRes(null);
                    setTargetModalOpen(true);
                  }}
                  className="btn-primary inline-flex items-center gap-1 rounded-xl px-3 py-1.5 text-xs font-semibold"
                >
                  <Plus className="h-3.5 w-3.5" />
                  {t("新增目标")}
                </button>
              </>
            }
          >
            {targetPresetsOpen && (settings.target_presets || []).length > 0 && (
              <div className="mb-4 grid grid-cols-1 gap-3 rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/40 p-3.5 sm:grid-cols-2">
                {(settings.target_presets || []).map((preset) => (
                  <div
                    key={preset.id}
                    className="flex flex-col justify-between rounded-xl border border-[var(--line)] bg-[var(--surface)] p-3 text-xs"
                  >
                    <div>
                      <div className="flex items-center justify-between gap-2">
                        <span className="font-semibold text-[var(--ink)]">
                          {preset.name}
                        </span>
                        <Badge tone="neutral">
                          {t("{0} 条目标", preset.targets.length)}
                        </Badge>
                      </div>
                      <p className="mt-1 text-[11px] leading-relaxed text-[var(--muted)]">
                        {preset.description}
                      </p>
                      <ul className="mt-2 max-h-28 space-y-1 overflow-y-auto rounded-lg bg-[var(--surface-2)]/60 p-2 font-mono text-[10px] text-[var(--ink-2)]">
                        {preset.targets.map((tg, i) => (
                          <li key={i} className="truncate" title={tg.url}>
                            <span className="text-[var(--muted)]">
                              [{tg.service || tg.purpose}]
                            </span>{" "}
                            {tg.url}
                          </li>
                        ))}
                      </ul>
                    </div>
                    <button
                      type="button"
                      onClick={() => applyTargetPreset(preset.id)}
                      className="btn-secondary mt-2.5 w-full rounded-lg py-1.5 text-xs font-medium"
                    >
                      + {t("启用此预设目标")}
                    </button>
                  </div>
                ))}
              </div>
            )}
            {groupedTargets.length === 0 ? (
              <EmptyState
                icon={<Target className="h-5 w-5" />}
                title={t("尚未配置检测目标")}
                description={t("点击上方预设按钮即可一键添加推荐的延迟、测速与流媒体目标。")}
              />
            ) : (
              <div className="space-y-4">
                {groupedTargets.map(([group, rows]) => (
                  <div key={group} className="space-y-2">
                    <div className="text-xs font-semibold text-[var(--muted)]">
                      {t(group)} ({rows.length})
                    </div>
                    <div className="divide-y divide-[var(--line)] rounded-xl border border-[var(--line)]">
                      {rows.map(({ item, index }) => (
                        <div
                          key={index}
                          className="flex flex-col gap-2.5 px-3.5 py-3 text-xs sm:flex-row sm:items-center sm:justify-between sm:py-2.5"
                        >
                          <div className="min-w-0 flex-1">
                            <div className="flex flex-wrap items-center gap-1.5">
                              <Badge tone="neutral">
                                {t(PURPOSE_META[item.purpose]?.label || item.purpose)}
                              </Badge>
                              {item.service && (
                                <Badge tone="brand">{item.service}</Badge>
                              )}
                            </div>
                            <div className="mt-1.5 break-all font-mono text-[11px] text-[var(--muted)] sm:mt-1 sm:truncate">
                              {item.url}
                            </div>
                          </div>
                          <div className="flex items-center gap-1 border-t border-[var(--line)] pt-2 sm:shrink-0 sm:border-t-0 sm:pt-0">
                            <button
                              type="button"
                              onClick={() => {
                                setTargetEditIdx(index);
                                setTargetForm({ ...item });
                                setTargetTestRes(null);
                                setTargetModalOpen(true);
                              }}
                              className="btn-ghost rounded-lg p-1.5 text-[var(--muted)] hover:text-[var(--ink)]"
                              aria-label={t("编辑")}
                            >
                              <Edit3 className="h-3.5 w-3.5" />
                            </button>
                            <button
                              type="button"
                              onClick={() => deleteTarget(index)}
                              className="btn-ghost rounded-lg p-1.5 text-[var(--muted)] hover:text-[var(--bad)]"
                              aria-label={t("删除")}
                            >
                              <Trash2 className="h-3.5 w-3.5" />
                            </button>
                          </div>
                        </div>
                      ))}
                    </div>
                  </div>
                ))}
              </div>
            )}
          </Card>
        </div>
      )}

      {/* Sub-tab 2: Custom Unlock Probes */}
      {activeTab === "probes" && (
        <Card
          title={t("自定义解锁探测")}
          subtitle={t("支持按状态码、响应体/响应头/重定向 URL 正则判定解锁与地区，修改即热生效。")}
          actions={
            <>
              <button
                type="button"
                onClick={() => setPacksOpen(true)}
                className="btn-secondary inline-flex items-center gap-1.5 rounded-xl px-3 py-1.5 text-xs font-medium"
              >
                <Sparkles className="h-3.5 w-3.5" />
                {t("区域预设库（{0} 分区）", settings.probe_preset_packs?.length || 13)}
              </button>
              <button
                type="button"
                onClick={() => openProbeStudio()}
                className="btn-primary inline-flex items-center gap-1.5 rounded-xl px-3.5 py-1.5 text-xs font-semibold"
              >
                <Plus className="h-3.5 w-3.5" />
                {t("新建规则")}
              </button>
            </>
          }
          noPadding
        >
          {(settings.custom_probes || []).length === 0 ? (
            <div className="p-6">
              <EmptyState
                icon={<Globe className="h-5 w-5" />}
                title={t("暂无自定义解锁规则")}
                description={t("可点击「区域预设库」一键导入常用流媒体/AI 规则，或「新建规则」自定义探测。")}
              />
            </div>
          ) : (
            <div className="divide-y divide-[var(--line)]">
              {(settings.custom_probes || []).map((probe) => (
                <div
                  key={probe.id}
                  className="flex flex-col gap-3 px-4 py-3.5 text-xs sm:flex-row sm:items-center sm:justify-between sm:px-5"
                >
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-x-2 gap-y-1.5">
                      <span className="break-words text-sm font-semibold text-[var(--ink)]">
                        {probe.name}
                      </span>
                      <span className="break-all font-mono text-[11px] text-[var(--muted)]">
                        {probe.id}
                      </span>
                      <Badge tone={probe.enabled ? "ok" : "neutral"}>
                        {probe.enabled ? t("已启用") : t("已停用")}
                      </Badge>
                    </div>
                    <div className="mt-1 break-all font-mono text-[11px] text-[var(--muted)] sm:mt-0.5 sm:truncate">
                      {probe.method || "GET"} {probe.url}
                    </div>
                  </div>
                  <div className="flex flex-wrap items-center gap-2 border-t border-[var(--line)] pt-2.5 sm:shrink-0 sm:border-t-0 sm:pt-0">
                    <Toggle
                      checked={probe.enabled}
                      onChange={() => toggleProbeEnabled(probe)}
                    />
                    <button
                      type="button"
                      onClick={() => openProbeStudio(probe)}
                      className="btn-secondary whitespace-nowrap rounded-lg px-2.5 py-1.5 text-xs font-medium"
                    >
                      {t("编辑")}
                    </button>
                    <button
                      type="button"
                      onClick={() => deleteProbe(probe)}
                      className="btn-ghost rounded-lg p-1.5 text-[var(--muted)] hover:text-[var(--bad)]"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </button>
                  </div>
                </div>
              ))}
            </div>
          )}
        </Card>
      )}

      {/* Sub-tab 3: Advanced (Scripts + JSON Export/Import) */}
      {activeTab === "scripts" && (
        <div className="space-y-5">
          <Card
            title={t("扩展检测脚本")}
            subtitle={t("管理自定义检测脚本（内置脚本可停用但不可删除）。")}
            actions={
              <button
                type="button"
                onClick={() => {
                  setScriptEditId(null);
                  setScriptForm({
                    id: "",
                    name: "",
                    item_id: "",
                    version: "1",
                    description: "",
                    timeout_seconds: 20,
                    enabled: true,
                    code: "",
                  });
                  setScriptModalOpen(true);
                }}
                className="btn-primary inline-flex items-center gap-1 rounded-xl px-3 py-1.5 text-xs font-semibold"
              >
                <Plus className="h-3.5 w-3.5" />
                {t("新增脚本")}
              </button>
            }
            noPadding
          >
            {scriptsLoading ? (
              <div className="p-5 text-xs text-[var(--muted)]">{t("加载中…")}</div>
            ) : scripts.length === 0 ? (
              <div className="p-6">
                <EmptyState
                  icon={<Code2 className="h-5 w-5" />}
                  title={t("暂无扩展脚本")}
                />
              </div>
            ) : (
              <div className="divide-y divide-[var(--line)]">
                {scripts.map((s) => (
                  <div
                    key={s.id}
                    className="flex flex-col gap-3 px-4 py-3.5 text-xs sm:flex-row sm:items-center sm:justify-between sm:px-5 sm:py-3"
                  >
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center gap-x-2 gap-y-1.5">
                        <span className="break-words text-sm font-semibold text-[var(--ink)]">
                          {s.name}
                        </span>
                        <span className="break-all font-mono text-[var(--muted)]">
                          {s.item_id}
                        </span>
                        {s.builtin && <Badge tone="neutral">{t("内置")}</Badge>}
                      </div>
                    </div>
                    <div className="flex flex-wrap items-center gap-2 border-t border-[var(--line)] pt-2.5 sm:shrink-0 sm:border-t-0 sm:pt-0">
                      <Toggle
                        checked={s.enabled}
                        onChange={async () => {
                          try {
                            await apiPost(
                              `/v1/admin/scripts/${encodeURIComponent(s.id)}/${
                                s.enabled ? "disable" : "enable"
                              }`
                            );
                            await loadScripts();
                          } catch (e) {
                            toast(
                              e instanceof Error ? e.message : t("切换状态失败"),
                              "error"
                            );
                          }
                        }}
                      />
                      <button
                        type="button"
                        onClick={() => openEditScript(s)}
                        className="btn-secondary whitespace-nowrap rounded-lg px-2.5 py-1.5 text-xs font-medium"
                      >
                        {t("编辑")}
                      </button>
                      {!s.builtin && (
                        <button
                          type="button"
                          onClick={async () => {
                            const ok = await confirm({
                              title: t("删除脚本「{0}」", s.name),
                              confirmText: t("删除"),
                              danger: true,
                            });
                            if (!ok) return;
                            try {
                              await apiDel(
                                `/v1/admin/scripts/${encodeURIComponent(s.id)}`
                              );
                              toast(t("已删除扩展脚本。"), "ok");
                              await loadScripts();
                            } catch (e) {
                              toast(
                                e instanceof Error ? e.message : t("删除失败"),
                                "error"
                              );
                            }
                          }}
                          className="btn-ghost rounded-lg p-1.5 text-[var(--muted)] hover:text-[var(--bad)]"
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                        </button>
                      )}
                    </div>
                  </div>
                ))}
              </div>
            )}
          </Card>

          <Card
            title={t("配置 JSON 导入 / 导出")}
            subtitle={t("批量备份或迁移共享检测目标与自定义解锁探测规则。")}
          >
            <div className="flex flex-wrap gap-2">
              <button
                type="button"
                onClick={() =>
                  downloadTextFile(
                    "shione-targets.json",
                    JSON.stringify(settings.targets || [], null, 2),
                    "application/json"
                  )
                }
                className="btn-secondary inline-flex items-center gap-1.5 rounded-xl px-3 py-2 text-xs font-medium"
              >
                <Download className="h-3.5 w-3.5" />
                {t("导出检测目标 JSON")}
              </button>
              <button
                type="button"
                onClick={() =>
                  downloadTextFile(
                    "shione-probes.json",
                    JSON.stringify(settings.custom_probes || [], null, 2),
                    "application/json"
                  )
                }
                className="btn-secondary inline-flex items-center gap-1.5 rounded-xl px-3 py-2 text-xs font-medium"
              >
                <Download className="h-3.5 w-3.5" />
                {t("导出自定义探测 JSON")}
              </button>
            </div>

            <div className="mt-4 space-y-2 border-t border-[var(--line)] pt-4">
              <div className="flex items-center gap-2 text-xs">
                <span className="font-medium text-[var(--ink-2)]">
                  {t("导入类型")}：
                </span>
                <Select
                  ariaLabel={t("导入类型")}
                  value={importKind}
                  onChange={setImportKind}
                  minMenuWidth={168}
                  className="w-auto min-w-[148px] py-1 text-xs"
                  options={[
                    { value: "targets", label: t("共享检测目标") },
                    { value: "probes", label: t("自定义解锁探测") },
                  ]}
                />
              </div>
              <textarea
                rows={5}
                value={importJson}
                onChange={(e) => setImportJson(e.target.value)}
                placeholder="[ ... ]"
                className="field-input font-mono text-xs"
              />
              <button
                type="button"
                disabled={importing || !importJson.trim()}
                onClick={importJSONConfig}
                className="btn-primary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-semibold"
              >
                <Upload className="h-3.5 w-3.5" />
                {t("覆盖导入")}
              </button>
            </div>
          </Card>
        </div>
      )}

      {/* Edit/Add Target Modal (Instant Save + Connectivity Test) */}
      <Modal
        open={targetModalOpen}
        onClose={() => setTargetModalOpen(false)}
        title={targetEditIdx >= 0 ? t("编辑检测目标") : t("新增检测目标")}
        size="md"
        footer={
          <>
            <button
              type="button"
              disabled={targetTesting || !targetForm.url.trim()}
              onClick={testSingleTarget}
              className="btn-secondary mr-auto inline-flex items-center gap-1.5 rounded-xl px-3.5 py-2 text-xs font-medium"
            >
              {targetTesting ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <Play className="h-3.5 w-3.5" />
              )}
              {t("测试连通性")}
            </button>
            <button
              type="button"
              onClick={() => setTargetModalOpen(false)}
              className="btn-secondary rounded-xl px-4 py-2 text-xs font-medium"
            >
              {t("取消")}
            </button>
            <button
              type="submit"
              form="target-modal-form"
              disabled={targetSaving}
              className="btn-primary rounded-xl px-4 py-2 text-xs font-semibold"
            >
              {t("保存并生效")}
            </button>
          </>
        }
      >
        <form id="target-modal-form" onSubmit={saveTargetModal} className="space-y-3.5">
          <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
            <span>{t("目标用途")}</span>
            <Select
              ariaLabel={t("目标用途")}
              value={targetForm.purpose}
              onChange={(v) => setTargetForm((p) => ({ ...p, purpose: v }))}
              options={Object.entries(PURPOSE_META).map(([k, m]) => ({
                value: k,
                label: `${t(m.label)} (${k})`,
              }))}
            />
          </label>
          <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
            <span>{t("目标 URL / 地址")}</span>
            <input
              type="text"
              required
              value={targetForm.url}
              onChange={(e) =>
                setTargetForm((p) => ({ ...p, url: e.target.value }))
              }
              placeholder={
                targetForm.purpose === "udp_echo"
                  ? "stun://stun.miwifi.com:3478"
                  : targetForm.purpose === "ip_risk"
                    ? "https://api.ipapi.is/"
                    : "https://www.gstatic.com/generate_204"
              }
              className="field-input font-mono text-xs"
            />
            {targetForm.purpose === "udp_echo" && (
              <span className="block text-[11px] font-normal text-[var(--muted)]">
                {t("支持标准 STUN 地址（stun://host:3478，可添加多条辅助判定 NAT）或自定义 UDP 回显地址。")}
              </span>
            )}
            {targetForm.purpose === "ip_risk" && (
              <span className="block text-[11px] font-normal text-[var(--muted)]">
                {t("支持结构化 JSON IP 质量接口（风险分/住宅/机房/代理标记）及纯 0–100 风险分接口。")}
              </span>
            )}
          </label>
          {targetForm.purpose === "service" && (
            <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("服务标识 (service)")}</span>
              <input
                type="text"
                required
                value={targetForm.service || ""}
                onChange={(e) =>
                  setTargetForm((p) => ({ ...p, service: e.target.value }))
                }
                placeholder="netflix / youtube / chatgpt"
                className="field-input font-mono text-xs"
              />
            </label>
          )}
          <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
            <span>{t("自定义请求头（每行 Key: Value，可选）")}</span>
            <textarea
              rows={2}
              value={targetForm.http_header || ""}
              onChange={(e) =>
                setTargetForm((p) => ({ ...p, http_header: e.target.value }))
              }
              className="field-input font-mono text-xs"
            />
          </label>
          {targetTestRes && (
            <AlertBanner tone={targetTestRes.ok ? "ok" : "bad"}>
              {targetTestRes.ok
                ? targetTestRes.status_code
                  ? t(
                      "连通正常：HTTP {0} · {1} ms",
                      targetTestRes.status_code,
                      targetTestRes.latency_ms || 0
                    )
                  : t("连通正常：{0} ms", targetTestRes.latency_ms || 0)
                : targetTestRes.error || t("目标不可达")}
            </AlertBanner>
          )}
        </form>
      </Modal>

      {/* 13-Pack Probe Preset Library Modal */}
      <Modal
        open={packsOpen}
        onClose={() => setPacksOpen(false)}
        title={t("分区域流媒体与 AI 解锁预设库")}
        subtitle={t("按区域按需一键导入，已存在的规则 ID 将自动跳过不覆盖。")}
        size="xl"
        footer={
          <>
            <button
              type="button"
              disabled={applyingPack === "all"}
              onClick={() => applyProbePack("all")}
              className="btn-secondary mr-auto rounded-xl px-4 py-2 text-xs font-medium"
            >
              {t("一键导入全部预设")}
            </button>
            <button
              type="button"
              onClick={() => setPacksOpen(false)}
              className="btn-primary rounded-xl px-4 py-2 text-xs font-semibold"
            >
              {t("关闭")}
            </button>
          </>
        }
      >
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
          {(settings.probe_preset_packs || []).map((pack) => (
            <div
              key={pack.id}
              className="flex flex-col justify-between rounded-xl border border-[var(--line)] p-3.5"
            >
              <div>
                <div className="flex items-center justify-between gap-2">
                  <span className="text-sm font-semibold text-[var(--ink)]">
                    {pack.name}
                  </span>
                  <Badge tone="neutral">{pack.probes.length}</Badge>
                </div>
                {pack.description && (
                  <p className="mt-1 text-xs leading-relaxed text-[var(--muted)]">
                    {pack.description}
                  </p>
                )}
              </div>
              <button
                type="button"
                disabled={applyingPack === pack.id}
                onClick={() => applyProbePack(pack.id)}
                className="btn-secondary mt-3 w-full rounded-lg py-1.5 text-xs font-medium"
              >
                {applyingPack === pack.id ? t("导入中…") : t("导入此分区")}
              </button>
            </div>
          ))}
        </div>
      </Modal>

      {/* 3-Tab Custom Probe Studio Modal */}
      <Modal
        open={studioOpen}
        onClose={() => setStudioOpen(false)}
        title={studioIsEdit ? t("编辑自定义探测规则") : t("新建自定义探测规则")}
        size="lg"
        footer={
          <>
            <button
              type="button"
              onClick={() => setStudioOpen(false)}
              className="btn-secondary rounded-xl px-4 py-2 text-xs font-medium"
            >
              {t("取消")}
            </button>
            <button
              type="submit"
              form="probe-studio-form"
              disabled={probeSaving}
              className="btn-primary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-semibold"
            >
              {probeSaving && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
              {t("保存规则")}
            </button>
          </>
        }
      >
        <div className="mb-4 flex gap-1 border-b border-[var(--line)] pb-3 text-xs">
          {[
            ["basic", t("1. 基本信息与请求")],
            ["match", t("2. 判定规则与地区")],
            ["test", t("3. 在线试测")],
          ].map(([id, label]) => (
            <button
              key={id}
              type="button"
              role="tab"
              aria-selected={studioTab === id}
              onClick={() => setStudioTab(id as "basic" | "match" | "test")}
              className={`rounded-lg px-3 py-1.5 font-medium ${
                studioTab === id
                  ? "bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                  : "text-[var(--muted)] hover:text-[var(--ink)]"
              }`}
            >
              {label}
            </button>
          ))}
        </div>

        <form id="probe-studio-form" onSubmit={saveProbe} className="space-y-4">
          {studioTab === "basic" && (
            <div className="space-y-3.5">
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("规则 ID（小写字母/数字/下划线）")}</span>
                  <input
                    type="text"
                    required
                    disabled={studioIsEdit}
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
                  className="field-input font-mono text-xs"
                />
              </label>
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
                <div className="flex items-end pb-1.5">
                  <Toggle
                    checked={probeForm.follow_redirects !== false}
                    onChange={(v) =>
                      setProbeForm((p) => ({ ...p, follow_redirects: v }))
                    }
                    label={t("跟随 HTTP 重定向")}
                  />
                </div>
              </div>
            </div>
          )}

          {studioTab === "match" && (
            <div className="space-y-4">
              <div className="inline-flex rounded-lg border border-[var(--line)] bg-[var(--surface-2)] p-0.5 text-xs">
                {(
                  [
                    ["full", t("完整解锁")],
                    ["restricted", t("地区受限")],
                    ["partial", t("部分解锁")],
                  ] as const
                ).map(([id, label]) => (
                  <button
                    key={id}
                    type="button"
                    role="tab"
                    aria-selected={tierTab === id}
                    onClick={() => setTierTab(id)}
                    className={`rounded-md px-3 py-1 font-medium ${
                      tierTab === id
                        ? "bg-[var(--surface)] text-[var(--ink)] shadow-xs"
                        : "text-[var(--muted)]"
                    }`}
                  >
                    {label}
                  </button>
                ))}
              </div>

              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("匹配 HTTP 状态码（逗号分隔）")}</span>
                  <input
                    type="text"
                    value={(currentTierMatch.status_codes || []).join(", ")}
                    onChange={(e) =>
                      updateProbeTier(tierTab, {
                        status_codes: parseStatusCodes(e.target.value),
                      })
                    }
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
                  <span>{t("最终 URL 正则 (url_regex)")}</span>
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
                  <span>{t("执行节点（留空直连本机）")}</span>
                  <Select
                    ariaLabel={t("执行节点（留空直连本机）")}
                    value={probeTestBackend}
                    onChange={setProbeTestBackend}
                    options={[
                      { value: "", label: t("控制端直接请求") },
                      ...backends
                        .filter(
                          (b) => b.kind !== "miaospeed" && b.state === "online"
                        )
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
                disabled={probeTesting}
                onClick={runProbeLiveTest}
                className="btn-secondary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-medium"
              >
                {probeTesting ? (
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                ) : (
                  <FlaskConical className="h-3.5 w-3.5" />
                )}
                {t("立即试测")}
              </button>

              {probeTestRes && (
                <pre className="max-h-56 overflow-auto rounded-xl border border-[var(--line)] bg-[var(--surface-2)] p-3 font-mono text-xs">
                  {JSON.stringify(probeTestRes, null, 2)}
                </pre>
              )}
            </div>
          )}
        </form>
      </Modal>

      {/* Script CRUD Modal */}
      <Modal
        open={scriptModalOpen}
        onClose={() => setScriptModalOpen(false)}
        title={scriptEditId ? t("编辑扩展脚本") : t("新增扩展脚本")}
        size="lg"
        footer={
          <>
            <button
              type="button"
              onClick={() => setScriptModalOpen(false)}
              className="btn-secondary rounded-xl px-4 py-2 text-xs font-medium"
            >
              {t("取消")}
            </button>
            <button
              type="submit"
              form="script-edit-form"
              disabled={scriptSaving}
              className="btn-primary rounded-xl px-4 py-2 text-xs font-semibold"
            >
              {t("保存脚本")}
            </button>
          </>
        }
      >
        <form id="script-edit-form" onSubmit={saveScript} className="space-y-3">
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("脚本 ID")}</span>
              <input
                type="text"
                required
                disabled={Boolean(scriptEditId)}
                value={scriptForm.id}
                onChange={(e) =>
                  setScriptForm((p) => ({ ...p, id: e.target.value }))
                }
                className="field-input font-mono"
              />
            </label>
            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("名称")}</span>
              <input
                type="text"
                required
                value={scriptForm.name}
                onChange={(e) =>
                  setScriptForm((p) => ({ ...p, name: e.target.value }))
                }
                className="field-input"
              />
            </label>
            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("检测项 ID (item_id)")}</span>
              <input
                type="text"
                required
                value={scriptForm.item_id}
                onChange={(e) =>
                  setScriptForm((p) => ({ ...p, item_id: e.target.value }))
                }
                placeholder="script.custom_check"
                className="field-input font-mono"
              />
            </label>
            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("版本")}</span>
              <input
                type="text"
                value={scriptForm.version}
                onChange={(e) =>
                  setScriptForm((p) => ({ ...p, version: e.target.value }))
                }
                className="field-input"
              />
            </label>
          </div>
          <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
            <span>{t("脚本内容")}</span>
            <textarea
              rows={8}
              required
              value={scriptForm.code}
              onChange={(e) =>
                setScriptForm((p) => ({ ...p, code: e.target.value }))
              }
              className="field-input font-mono text-xs"
            />
          </label>
          <Toggle
            checked={scriptForm.enabled}
            onChange={(v) => setScriptForm((p) => ({ ...p, enabled: v }))}
            label={t("启用此脚本")}
          />
        </form>
      </Modal>
    </div>
  );
}
