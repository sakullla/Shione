import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  ChevronDown,
  ChevronUp,
  Code2,
  Copy,
  Download,
  Edit3,
  FileCode2,
  Globe,
  Loader2,
  MoreHorizontal,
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
import { copyText, downloadTextFile } from "@/lib/format";
import {
  AlertBanner,
  Badge,
  Card,
  DropdownMenu,
  type DropdownMenuItem,
  EmptyState,
  Modal,
  SearchInput,
  SegmentedControl,
  Select,
  Toggle,
} from "@/components/ui";
import { ProbeStudioModal } from "./testing/ProbeStudioModal";
import { PresetPacksModal } from "./testing/PresetPacksModal";
import type {
  AdminBackendDetail,
  CustomProbe,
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

const TARGET_GROUPS = Array.from(
  new Set(Object.values(PURPOSE_META).map((m) => m.group))
);

const MAX_SCRIPT_FILE_BYTES = 512 * 1024;

const MIAOSPEED_SCRIPT_TEMPLATE = `// MiaoSpeed / Koipy 兼容脚本（所有后端通用：本机 / Agent / Remote / MiaoSpeed）
function handler() {
  var resp = fetch("https://www.cloudflare.com/cdn-cgi/trace");
  var code = resp ? (resp.statusCode || resp.status || 0) : 0;
  if (code !== 200) {
    return { text: "失败", background: "#ef4444" };
  }
  var m = String(resp.body || "").match(/loc=([A-Z]{2})/);
  var region = m ? m[1] : "OK";
  return { text: "解锁(" + region + ")", background: "#22c55e" };
}
`;

const SHIONE_SCRIPT_TEMPLATE = `// Shione 原生脚本格式（使用 __request 经节点代理发起请求）
function Export() {
  var res = __request("https://www.cloudflare.com/cdn-cgi/trace", "GET", {}, "", 0);
  if (!res || res.error || res.status !== 200) {
    return { success: false, text: String((res && res.error) || "请求失败") };
  }
  return {
    success: true,
    text: "HTTP " + res.status + (res.host ? " " + res.host : ""),
    value: res.duration_ms,
  };
}
`;

function detectScriptFormatFromCode(
  code: string
): "miaospeed" | "shione" | "auto" {
  if (/\bfunction\s+handler\s*\(/.test(code) || /\bconst\s+handler\s*=/.test(code)) {
    return "miaospeed";
  }
  if (/\bfunction\s+Export\s*\(/.test(code) || /\b__request\s*\(/.test(code)) {
    return "shione";
  }
  return "auto";
}

function slugFromFilename(filename: string): string {
  const stem = filename.replace(/\.[^.]+$/, "").trim().toLowerCase();
  return stem
    .replace(/[^a-z0-9._-]+/g, "_")
    .replace(/^[^a-z0-9]+/, "")
    .slice(0, 48);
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

  // Target list search & filter
  const [targetSearch, setTargetSearch] = useState("");
  const [targetGroupFilter, setTargetGroupFilter] = useState("all");
  const [targetPresetsOpen, setTargetPresetsOpen] = useState(false);

  // Target edit modal (instant-save, preserving all TargetSpec fields)
  const [targetModalOpen, setTargetModalOpen] = useState(false);
  const [targetEditIdx, setTargetEditIdx] = useState<number>(-1);
  const [targetForm, setTargetForm] = useState<TargetSpec>({
    purpose: "latency",
    url: "",
    service: "",
    http_header: "",
  });
  const [targetAdvOpen, setTargetAdvOpen] = useState(false);
  const [targetSaving, setTargetSaving] = useState(false);
  const [targetSaveError, setTargetSaveError] = useState("");
  const [targetTesting, setTargetTesting] = useState(false);
  const [targetTestRes, setTargetTestRes] = useState<{
    ok: boolean;
    status_code?: number;
    latency_ms?: number;
    error?: string;
  } | null>(null);

  // Custom Probes search/filter + modals
  const [probeSearch, setProbeSearch] = useState("");
  const [probeStatusFilter, setProbeStatusFilter] = useState("all");
  const [packsOpen, setPacksOpen] = useState(false);
  const [applyingPack, setApplyingPack] = useState("");
  const [studioOpen, setStudioOpen] = useState(false);
  const [studioIsEdit, setStudioIsEdit] = useState(false);
  const [studioProbe, setStudioProbe] = useState<CustomProbe | null>(null);

  // Scripts CRUD + search/filter
  const [scripts, setScripts] = useState<ScriptDetail[]>([]);
  const [scriptsLoading, setScriptsLoading] = useState(false);
  const [scriptSearch, setScriptSearch] = useState("");
  const [scriptStatusFilter, setScriptStatusFilter] = useState("all");
  const [scriptModalOpen, setScriptModalOpen] = useState(false);
  const [scriptEditId, setScriptEditId] = useState<string | null>(null);
  const scriptFileInputRef = useRef<HTMLInputElement | null>(null);
  const [scriptForm, setScriptForm] = useState<{
    id: string;
    name: string;
    item_id: string;
    version: string;
    description: string;
    kind: string;
    format: "auto" | "shione" | "miaospeed";
    timeout_seconds: number;
    enabled: boolean;
    code: string;
  }>({
    id: "",
    name: "",
    item_id: "",
    version: "1",
    description: "",
    kind: "",
    format: "auto",
    timeout_seconds: 20,
    enabled: true,
    code: "",
  });
  const [scriptSaving, setScriptSaving] = useState(false);
  const [scriptSaveError, setScriptSaveError] = useState("");

  // JSON import state
  const [importJson, setImportJson] = useState("");
  const [importKind, setImportKind] = useState<"targets" | "probes">("targets");
  const [importing, setImporting] = useState(false);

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
    const q = targetSearch.trim().toLowerCase();
    const map = new Map<string, { item: TargetSpec; index: number }[]>();
    (settings.targets || []).forEach((item, index) => {
      const group = PURPOSE_META[item.purpose]?.group || "其他";
      if (targetGroupFilter !== "all" && group !== targetGroupFilter) return;
      if (q) {
        const meta = PURPOSE_META[item.purpose];
        const hay = [
          item.purpose,
          meta?.label,
          group,
          item.url,
          item.service,
          item.item_id,
          item.match,
          item.http_header,
        ]
          .filter(Boolean)
          .join(" ")
          .toLowerCase();
        if (!hay.includes(q)) return;
      }
      if (!map.has(group)) map.set(group, []);
      map.get(group)!.push({ item, index });
    });
    return Array.from(map.entries());
  }, [settings.targets, targetSearch, targetGroupFilter]);

  const existingProbeIds = useMemo(
    () => new Set((settings.custom_probes || []).map((p) => p.id)),
    [settings.custom_probes]
  );

  const filteredProbes = useMemo(() => {
    const q = probeSearch.trim().toLowerCase();
    return (settings.custom_probes || []).filter((p) => {
      if (probeStatusFilter === "enabled" && !p.enabled) return false;
      if (probeStatusFilter === "disabled" && p.enabled) return false;
      if (q) {
        const hay = [
          p.name,
          p.name_en,
          p.id,
          p.group,
          p.description,
          p.url,
          p.method,
        ]
          .filter(Boolean)
          .join(" ")
          .toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });
  }, [settings.custom_probes, probeSearch, probeStatusFilter]);

  const filteredScripts = useMemo(() => {
    const q = scriptSearch.trim().toLowerCase();
    return scripts.filter((s) => {
      if (scriptStatusFilter === "enabled" && !s.enabled) return false;
      if (scriptStatusFilter === "disabled" && s.enabled) return false;
      if (q) {
        const hay = [s.name, s.id, s.item_id, s.description, s.version]
          .filter(Boolean)
          .join(" ")
          .toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });
  }, [scripts, scriptSearch, scriptStatusFilter]);

  async function applyTargetPreset(presetId: string) {
    const preset = settings.target_presets?.find((p) => p.id === presetId);
    if (!preset) return;
    const cur = [...(settings.targets || [])];
    const seen = new Set(
      cur.map((x) => `${x.purpose}|${x.service || ""}|${x.url}`)
    );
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
    setTargetSaveError("");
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
      const msg = err instanceof Error ? err.message : t("保存目标失败");
      setTargetSaveError(msg);
      toast(msg, "error");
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

  function openProbeStudio(probe?: CustomProbe) {
    setStudioIsEdit(Boolean(probe));
    setStudioProbe(probe || null);
    setStudioOpen(true);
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

  async function openEditScript(s: ScriptDetail) {
    try {
      const full = await api<ScriptDetail>(
        `/v1/admin/scripts/${encodeURIComponent(s.id)}`
      );
      const fmt =
        full.format === "shione" || full.format === "miaospeed"
          ? full.format
          : "auto";
      setScriptEditId(full.id);
      setScriptForm({
        id: full.id,
        name: full.name,
        item_id: full.item_id,
        version: full.version || "1",
        description: full.description || "",
        kind: full.kind || "",
        format: fmt,
        timeout_seconds: full.timeout_seconds || 20,
        enabled: full.enabled,
        code: full.code || "",
      });
      setScriptSaveError("");
      setScriptModalOpen(true);
    } catch (e) {
      toast(e instanceof Error ? e.message : t("读取脚本失败"), "error");
    }
  }

  function handleScriptFileImport(file: File) {
    if (file.size > MAX_SCRIPT_FILE_BYTES) {
      toast(t("脚本文件超过 512 KiB 上限。"), "error");
      return;
    }
    const reader = new FileReader();
    reader.onload = () => {
      const text = String(reader.result || "");
      const detected = detectScriptFormatFromCode(text);
      const slug = slugFromFilename(file.name);
      setScriptForm((prev) => ({
        ...prev,
        code: text,
        format: detected !== "auto" ? detected : prev.format,
        ...(!scriptEditId && slug
          ? {
              id: prev.id.trim() ? prev.id : slug,
              name: prev.name.trim() ? prev.name : slug,
              item_id: prev.item_id.trim() ? prev.item_id : `script.${slug}`,
            }
          : {}),
      }));
      toast(t("已导入脚本文件「{0}」。", file.name), "ok");
    };
    reader.readAsText(file);
  }

  async function applyScriptTemplate(kind: "miaospeed" | "shione") {
    if (scriptForm.code.trim()) {
      const ok = await confirm({
        title: t("替换为示例模板？"),
        message: t("当前编辑器中已有脚本内容，插入模板将覆盖现有代码。"),
        confirmText: t("确认替换"),
      });
      if (!ok) return;
    }
    setScriptForm((prev) => ({
      ...prev,
      format: kind,
      code:
        kind === "miaospeed"
          ? MIAOSPEED_SCRIPT_TEMPLATE
          : SHIONE_SCRIPT_TEMPLATE,
    }));
  }

  async function saveScript(e: React.FormEvent) {
    e.preventDefault();
    setScriptSaveError("");
    setScriptSaving(true);
    const normalizedFormat =
      scriptForm.format === "auto" ? "" : scriptForm.format;
    try {
      if (scriptEditId) {
        await apiPut(`/v1/admin/scripts/${encodeURIComponent(scriptEditId)}`, {
          name: scriptForm.name,
          item_id: scriptForm.item_id,
          version: scriptForm.version,
          description: scriptForm.description,
          ...(scriptForm.kind ? { kind: scriptForm.kind } : {}),
          format: normalizedFormat,
          timeout_seconds: Number(scriptForm.timeout_seconds) || 20,
          enabled: scriptForm.enabled,
          code: scriptForm.code,
        });
      } else {
        await apiPost("/v1/admin/scripts", {
          id: scriptForm.id,
          name: scriptForm.name,
          item_id: scriptForm.item_id,
          version: scriptForm.version,
          description: scriptForm.description,
          ...(scriptForm.kind ? { kind: scriptForm.kind } : {}),
          format: normalizedFormat,
          timeout_seconds: Number(scriptForm.timeout_seconds) || 20,
          enabled: scriptForm.enabled,
          source: scriptForm.code,
        });
      }
      setScriptModalOpen(false);
      toast(t("扩展脚本已保存。"), "ok");
      await loadScripts();
    } catch (err) {
      const msg = err instanceof Error ? err.message : t("保存脚本失败");
      setScriptSaveError(msg);
      toast(msg, "error");
    } finally {
      setScriptSaving(false);
    }
  }

  async function importJSONConfig() {
    let parsed: unknown;
    try {
      parsed = JSON.parse(importJson);
      if (!Array.isArray(parsed)) {
        throw new Error(t("请输入 JSON 数组"));
      }
    } catch (e) {
      toast(e instanceof Error ? e.message : t("JSON 格式无效"), "error");
      return;
    }

    const existingCount =
      importKind === "targets"
        ? (settings.targets || []).length
        : (settings.custom_probes || []).length;
    const kindName =
      importKind === "targets" ? t("共享检测目标") : t("自定义解锁探测");

    const ok = await confirm({
      title: t("确认覆盖导入{0}？", kindName),
      message: t(
        "此操作将用新导入的 {0} 条配置完全替换当前全部 {1} 条{2}，且保存后立即热生效，原有未包含的条目将被移除！",
        parsed.length,
        existingCount,
        kindName
      ),
      confirmText: t("确认覆盖导入"),
      danger: true,
    });
    if (!ok) return;

    setImporting(true);
    try {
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

  return (
    <div className="space-y-5">
      {/* Sub-tabs */}
      <SegmentedControl<"targets" | "probes" | "scripts">
        ariaLabel={t("检测能力分区")}
        value={activeTab}
        onChange={onSubTabChange}
        options={[
          {
            value: "targets",
            label: t("基础检测目标"),
            icon: <Target className="h-3.5 w-3.5" />,
            badge: (settings.targets || []).length,
          },
          {
            value: "probes",
            label: t("自定义解锁探测"),
            icon: <Globe className="h-3.5 w-3.5" />,
            badge: (settings.custom_probes || []).length,
          },
          {
            value: "scripts",
            label: t("高级（脚本与导入导出）"),
            icon: <Code2 className="h-3.5 w-3.5" />,
          },
        ]}
      />

      {/* Sub-tab 1: Base Targets */}
      {activeTab === "targets" && (
        <div className="space-y-5">
          <Card
            title={t("共享检测目标")}
            subtitle={t(
              "保存即热生效，所有本机与沿用全局目标的在线测速后端将自动同步。"
            )}
            actions={
              <>
                {(settings.target_presets || []).length > 0 && (
                  <button
                    type="button"
                    onClick={() => setTargetPresetsOpen((v) => !v)}
                    className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium"
                  >
                    <Sparkles className="h-3.5 w-3.5 text-[var(--brand-ink)]" />
                    {targetPresetsOpen
                      ? t("收起目标预设")
                      : t("预览并启用目标预设")}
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
                    setTargetAdvOpen(false);
                    setTargetSaveError("");
                    setTargetTestRes(null);
                    setTargetModalOpen(true);
                  }}
                  className="btn-primary inline-flex items-center gap-1 rounded-lg px-3 py-1.5 text-xs font-semibold"
                >
                  <Plus className="h-3.5 w-3.5" />
                  {t("新增目标")}
                </button>
              </>
            }
            noPadding
          >
            {targetPresetsOpen && (settings.target_presets || []).length > 0 && (
              <div className="grid grid-cols-1 gap-3 border-b border-[var(--line)] bg-[var(--surface-2)]/20 px-5 py-4 sm:grid-cols-2 sm:px-6">
                {(settings.target_presets || []).map((preset) => (
                  <div
                    key={preset.id}
                    className="flex flex-col justify-between rounded-lg bg-[var(--surface)] p-3.5 text-xs"
                  >
                    <div>
                      <div className="flex items-center justify-between gap-2">
                        <span className="font-semibold text-[var(--ink)]">
                          {preset.name}
                        </span>
                        <span className="text-[11px] tabular-nums text-[var(--muted)]">
                          {t("{0} 条目标", preset.targets.length)}
                        </span>
                      </div>
                      <p className="mt-1 text-[11px] leading-relaxed text-[var(--muted)]">
                        {preset.description}
                      </p>
                      <ul className="mt-2.5 max-h-28 space-y-1 overflow-y-auto border-t border-[var(--line)] pt-2 font-mono text-[10px] text-[var(--ink-2)]">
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
                      className="btn-secondary mt-3 w-full rounded-lg py-1.5 text-xs font-medium"
                    >
                      + {t("启用此预设目标")}
                    </button>
                  </div>
                ))}
              </div>
            )}

            {/* Target Search & Group Filter */}
            {(settings.targets || []).length > 0 && (
              <div className="flex flex-col gap-2.5 border-b border-[var(--line)] bg-[var(--surface-2)]/25 px-5 py-3 sm:flex-row sm:items-center sm:px-6">
                <SearchInput
                  value={targetSearch}
                  onChange={setTargetSearch}
                  size="sm"
                  placeholder={t("搜索 URL、用途、服务标识或请求头…")}
                  containerClassName="min-w-0 flex-1"
                />
                <Select
                  ariaLabel={t("按分类筛选")}
                  value={targetGroupFilter}
                  onChange={setTargetGroupFilter}
                  minMenuWidth={168}
                  className="w-full py-1.5 text-xs sm:w-44"
                  options={[
                    { value: "all", label: t("全部分类") },
                    ...TARGET_GROUPS.map((g) => ({ value: g, label: t(g) })),
                  ]}
                />
              </div>
            )}

            {(settings.targets || []).length === 0 ? (
              <div className="p-6">
                <EmptyState
                  icon={<Target className="h-5 w-5" />}
                  title={t("尚未配置检测目标")}
                  description={t(
                    "点击上方预设按钮即可一键添加推荐的延迟、测速与流媒体目标。"
                  )}
                />
              </div>
            ) : groupedTargets.length === 0 ? (
              <div className="py-8 text-center text-xs text-[var(--muted)]">
                {t("没有符合筛选条件的检测目标。")}
              </div>
            ) : (
              <div className="divide-y divide-[var(--line)]">
                {groupedTargets.map(([group, rows]) => (
                  <div key={group}>
                    <div className="flex items-center justify-between bg-[var(--surface-2)]/30 px-5 py-2 text-[11px] font-semibold uppercase tracking-wider text-[var(--muted)] sm:px-6">
                      <span>{t(group)}</span>
                      <span className="tabular-nums">{rows.length}</span>
                    </div>
                    <div className="divide-y divide-[var(--line)]">
                      {rows.map(({ item, index }) => (
                        <div
                          key={index}
                          className="flex flex-col gap-2 px-5 py-3 text-xs transition-colors hover:bg-[var(--surface-2)]/30 sm:flex-row sm:items-center sm:justify-between sm:px-6"
                        >
                          <div className="min-w-0 flex-1">
                            <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                              <span className="font-medium text-[var(--ink)]">
                                {t(
                                  PURPOSE_META[item.purpose]?.label ||
                                    item.purpose
                                )}
                              </span>
                              {item.service && (
                                <Badge tone="brand">{item.service}</Badge>
                              )}
                              {item.item_id && (
                                <>
                                  <span
                                    aria-hidden="true"
                                    className="text-[var(--line-strong)]"
                                  >
                                    ·
                                  </span>
                                  <span className="font-mono text-[11px] text-[var(--muted)]">
                                    {item.item_id}
                                  </span>
                                </>
                              )}
                            </div>
                            <div className="mt-0.5 break-all font-mono text-[11px] text-[var(--muted)] sm:truncate">
                              {item.url}
                            </div>
                          </div>
                          <div className="flex items-center gap-1 border-t border-[var(--line)] pt-2 sm:shrink-0 sm:border-t-0 sm:pt-0">
                            <button
                              type="button"
                              onClick={() => {
                                setTargetEditIdx(index);
                                setTargetForm({ ...item });
                                setTargetAdvOpen(
                                  Boolean(
                                    item.size_bytes || item.match || item.item_id
                                  )
                                );
                                setTargetSaveError("");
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
          subtitle={t(
            "支持按状态码、响应体/响应头/重定向 URL 正则判定解锁与地区，修改即热生效。"
          )}
          actions={
            <>
              <button
                type="button"
                onClick={() => setPacksOpen(true)}
                className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium"
              >
                <Sparkles className="h-3.5 w-3.5" />
                {t(
                  "区域预设库（{0} 分区）",
                  settings.probe_preset_packs?.length || 13
                )}
              </button>
              <button
                type="button"
                onClick={() => openProbeStudio()}
                className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-3.5 py-1.5 text-xs font-semibold"
              >
                <Plus className="h-3.5 w-3.5" />
                {t("新建规则")}
              </button>
            </>
          }
          noPadding
        >
          {(settings.custom_probes || []).length > 0 && (
            <div className="flex flex-col gap-2.5 border-b border-[var(--line)] bg-[var(--surface-2)]/30 px-5 py-3.5 sm:flex-row sm:items-center sm:px-6">
              <SearchInput
                value={probeSearch}
                onChange={setProbeSearch}
                size="sm"
                placeholder={t("搜索规则名称、ID、描述或 URL…")}
                containerClassName="min-w-0 flex-1"
              />
              <Select
                ariaLabel={t("按状态筛选")}
                value={probeStatusFilter}
                onChange={setProbeStatusFilter}
                minMenuWidth={128}
                className="w-full py-1.5 text-xs sm:w-32"
                options={[
                  { value: "all", label: t("全部状态") },
                  { value: "enabled", label: t("仅已启用") },
                  { value: "disabled", label: t("仅已停用") },
                ]}
              />
            </div>
          )}

          {(settings.custom_probes || []).length === 0 ? (
            <div className="p-6">
              <EmptyState
                icon={<Globe className="h-5 w-5" />}
                title={t("暂无自定义解锁规则")}
                description={t(
                  "可点击「区域预设库」一键导入常用流媒体/AI 规则，或「新建规则」自定义探测。"
                )}
              />
            </div>
          ) : filteredProbes.length === 0 ? (
            <div className="p-6 text-center text-xs text-[var(--muted)]">
              {t("没有符合筛选条件的探测规则。")}
            </div>
          ) : (
            <div className="divide-y divide-[var(--line)]">
              {filteredProbes.map((probe) => {
                const probeMeta: React.ReactNode[] = [
                  <span key="id" className="font-mono">
                    {probe.id}
                  </span>,
                ];
                if (probe.name_en && probe.name_en !== probe.name) {
                  probeMeta.push(probe.name_en);
                }
                if (typeof probe.order === "number" && probe.order !== 0) {
                  probeMeta.push(`#${probe.order}`);
                }
                const overflowItems: DropdownMenuItem[] = [
                  {
                    id: "copy-url",
                    label: t("复制链接"),
                    icon: <Copy className="h-3.5 w-3.5" />,
                    onSelect: async () => {
                      const ok = await copyText(probe.url);
                      toast(
                        ok ? t("已复制到剪贴板。") : t("复制失败"),
                        ok ? "ok" : "error"
                      );
                    },
                  },
                  {
                    id: "delete",
                    label: t("删除"),
                    icon: <Trash2 className="h-3.5 w-3.5" />,
                    tone: "danger",
                    dividerBefore: true,
                    onSelect: () => void deleteProbe(probe),
                  },
                ];

                return (
                  <div
                    key={probe.id}
                    className="flex flex-col gap-2.5 px-5 py-3.5 text-xs transition-colors hover:bg-[var(--surface-2)]/30 sm:flex-row sm:items-center sm:justify-between sm:px-6"
                  >
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                        <span
                          title={probe.enabled ? t("已启用") : t("已停用")}
                          className={`h-2 w-2 shrink-0 rounded-full ${
                            probe.enabled
                              ? "bg-[var(--ok)]"
                              : "bg-[var(--muted)]/45"
                          }`}
                        />
                        <span className="break-words text-sm font-semibold text-[var(--ink)]">
                          {probe.name}
                        </span>
                        {probe.group && (
                          <Badge tone="info">{probe.group}</Badge>
                        )}
                        <span className="flex flex-wrap items-center gap-x-1.5 text-[11px] text-[var(--muted)] tabular-nums">
                          {probeMeta.map((part, idx) => (
                            <React.Fragment key={idx}>
                              {idx > 0 && (
                                <span
                                  aria-hidden="true"
                                  className="text-[var(--line-strong)]"
                                >
                                  ·
                                </span>
                              )}
                              <span>{part}</span>
                            </React.Fragment>
                          ))}
                        </span>
                      </div>
                      {probe.description && (
                        <p className="mt-0.5 text-xs text-[var(--ink-2)]">
                          {probe.description}
                        </p>
                      )}
                      <div className="mt-0.5 break-all font-mono text-[11px] text-[var(--muted)] sm:truncate">
                        {probe.method || "GET"} {probe.url}
                      </div>
                    </div>
                    <div className="flex items-center gap-1.5 border-t border-[var(--line)] pt-2 sm:shrink-0 sm:border-t-0 sm:pt-0">
                      <Toggle
                        checked={probe.enabled}
                        onChange={() => toggleProbeEnabled(probe)}
                      />
                      <button
                        type="button"
                        onClick={() => openProbeStudio(probe)}
                        className="btn-ghost inline-flex items-center gap-1 whitespace-nowrap rounded-lg px-2.5 py-1.5 text-xs font-medium text-[var(--ink-2)] hover:text-[var(--ink)]"
                      >
                        <Edit3 className="h-3.5 w-3.5" />
                        {t("编辑")}
                      </button>
                      <DropdownMenu
                        ariaLabel={t("更多操作")}
                        items={overflowItems}
                        minWidth={152}
                        triggerClassName="btn-ghost inline-flex h-8 w-8 items-center justify-center rounded-lg text-[var(--muted)] hover:text-[var(--ink)]"
                        trigger={<MoreHorizontal className="h-4 w-4" />}
                      />
                    </div>
                  </div>
                );
              })}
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
                    kind: "",
                    format: "auto",
                    timeout_seconds: 20,
                    enabled: true,
                    code: "",
                  });
                  setScriptSaveError("");
                  setScriptModalOpen(true);
                }}
                className="btn-primary inline-flex items-center gap-1 rounded-lg px-3 py-1.5 text-xs font-semibold"
              >
                <Plus className="h-3.5 w-3.5" />
                {t("新增脚本")}
              </button>
            }
            noPadding
          >
            {scripts.length > 0 && (
              <div className="flex flex-col gap-2.5 border-b border-[var(--line)] bg-[var(--surface-2)]/30 px-5 py-3.5 sm:flex-row sm:items-center sm:px-6">
                <SearchInput
                  value={scriptSearch}
                  onChange={setScriptSearch}
                  size="sm"
                  placeholder={t("搜索脚本名称、ID、检测项 ID 或描述…")}
                  containerClassName="min-w-0 flex-1"
                />
                <Select
                  ariaLabel={t("按状态筛选")}
                  value={scriptStatusFilter}
                  onChange={setScriptStatusFilter}
                  minMenuWidth={128}
                  className="w-full py-1.5 text-xs sm:w-32"
                  options={[
                    { value: "all", label: t("全部状态") },
                    { value: "enabled", label: t("仅已启用") },
                    { value: "disabled", label: t("仅已停用") },
                  ]}
                />
              </div>
            )}

            {scriptsLoading ? (
              <div className="p-5 text-xs text-[var(--muted)]">
                {t("加载中…")}
              </div>
            ) : scripts.length === 0 ? (
              <div className="p-6">
                <EmptyState
                  icon={<Code2 className="h-5 w-5" />}
                  title={t("暂无扩展脚本")}
                />
              </div>
            ) : filteredScripts.length === 0 ? (
              <div className="p-6 text-center text-xs text-[var(--muted)]">
                {t("没有符合筛选条件的扩展脚本。")}
              </div>
            ) : (
              <div className="divide-y divide-[var(--line)]">
                {filteredScripts.map((s) => {
                  const scriptMeta: React.ReactNode[] = [
                    <span key="item" className="break-all font-mono">
                      {s.item_id}
                    </span>,
                  ];
                  if (s.version) scriptMeta.push(`v${s.version}`);
                  if (!s.format || (s.format !== "miaospeed" && s.format !== "shione")) {
                    scriptMeta.push(t("自动识别"));
                  }
                  if (s.builtin) scriptMeta.push(t("内置"));

                  return (
                    <div
                      key={s.id}
                      className="flex flex-col gap-2.5 px-5 py-3.5 text-xs transition-colors hover:bg-[var(--surface-2)]/30 sm:flex-row sm:items-center sm:justify-between sm:px-6"
                    >
                      <div className="min-w-0 flex-1">
                        <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                          <span
                            title={s.enabled ? t("已启用") : t("已停用")}
                            className={`h-2 w-2 shrink-0 rounded-full ${
                              s.enabled
                                ? "bg-[var(--ok)]"
                                : "bg-[var(--muted)]/45"
                            }`}
                          />
                          <span className="break-words text-sm font-semibold text-[var(--ink)]">
                            {s.name}
                          </span>
                          {(s.format === "miaospeed" || s.format === "shione") && (
                            <Badge
                              tone={s.format === "miaospeed" ? "info" : "brand"}
                            >
                              {s.format === "miaospeed" ? "MiaoSpeed" : "Shione"}
                            </Badge>
                          )}
                        </div>
                        <div className="mt-0.5 flex flex-wrap items-center gap-x-1.5 text-[11px] text-[var(--muted)] tabular-nums">
                          {scriptMeta.map((part, idx) => (
                            <React.Fragment key={idx}>
                              {idx > 0 && (
                                <span
                                  aria-hidden="true"
                                  className="text-[var(--line-strong)]"
                                >
                                  ·
                                </span>
                              )}
                              <span>{part}</span>
                            </React.Fragment>
                          ))}
                        </div>
                        {s.description && (
                          <p className="mt-0.5 text-xs text-[var(--muted)]">
                            {s.description}
                          </p>
                        )}
                      </div>
                      <div className="flex items-center gap-1.5 border-t border-[var(--line)] pt-2 sm:shrink-0 sm:border-t-0 sm:pt-0">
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
                                e instanceof Error
                                  ? e.message
                                  : t("切换状态失败"),
                                "error"
                              );
                            }
                          }}
                        />
                        <button
                          type="button"
                          onClick={() => openEditScript(s)}
                          className="btn-ghost inline-flex items-center gap-1 whitespace-nowrap rounded-lg px-2.5 py-1.5 text-xs font-medium text-[var(--ink-2)] hover:text-[var(--ink)]"
                        >
                          <Edit3 className="h-3.5 w-3.5" />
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
                            aria-label={t("删除")}
                          >
                            <Trash2 className="h-3.5 w-3.5" />
                          </button>
                        )}
                      </div>
                    </div>
                  );
                })}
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
                className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3 py-2 text-xs font-medium"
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
                className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3 py-2 text-xs font-medium"
              >
                <Download className="h-3.5 w-3.5" />
                {t("导出自定义探测 JSON")}
              </button>
            </div>

            <div className="mt-4 space-y-2.5 border-t border-[var(--line)] pt-4">
              <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
                <div className="flex items-center gap-2">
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
                <span className="text-[11px] text-[var(--warn)]">
                  {t("覆盖导入会替换该分类下的全部现有配置")}
                </span>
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
                className="btn-danger inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold"
              >
                {importing ? (
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                ) : (
                  <Upload className="h-3.5 w-3.5" />
                )}
                {t("覆盖导入")}
              </button>
            </div>
          </Card>
        </div>
      )}

      {/* Edit/Add Target Modal (Instant Save + Connectivity Test + Preserve All Fields) */}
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
              className="btn-secondary mr-auto inline-flex items-center gap-1.5 rounded-lg px-3.5 py-2 text-xs font-medium"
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
              className="btn-secondary rounded-lg px-4 py-2 text-xs font-medium"
            >
              {t("取消")}
            </button>
            <button
              type="submit"
              form="target-modal-form"
              disabled={targetSaving}
              className="btn-primary rounded-lg px-4 py-2 text-xs font-semibold"
            >
              {t("保存并生效")}
            </button>
          </>
        }
      >
        <form
          id="target-modal-form"
          onSubmit={saveTargetModal}
          className="space-y-3.5"
        >
          {targetSaveError && (
            <AlertBanner tone="bad">{targetSaveError}</AlertBanner>
          )}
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
                    ? "https://my.ippure.com/v1/info"
                    : "https://www.gstatic.com/generate_204"
              }
              className="field-input font-mono text-xs"
            />
            {targetForm.purpose === "udp_echo" && (
              <span className="block text-[11px] font-normal text-[var(--muted)]">
                {t(
                  "支持标准 STUN 地址（stun://host:3478，可添加多条辅助判定 NAT）或自定义 UDP 回显地址。"
                )}
              </span>
            )}
            {targetForm.purpose === "ip_risk" && (
              <span className="block text-[11px] font-normal text-[var(--muted)]">
                {t(
                  "支持结构化 JSON IP 质量接口（风险分/住宅/机房/代理标记）及纯 0–100 风险分接口。"
                )}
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

          {/* Optional Advanced Target Fields (size_bytes, match, item_id) */}
          <div className="border-t border-[var(--line)] pt-3">
            <button
              type="button"
              onClick={() => setTargetAdvOpen((v) => !v)}
              className="flex w-full items-center justify-between py-1 text-left text-xs font-semibold text-[var(--ink-2)] transition-colors hover:text-[var(--ink)]"
            >
              <span>{t("高级字段（size_bytes / match / item_id）")}</span>
              {targetAdvOpen ? (
                <ChevronUp className="h-3.5 w-3.5 text-[var(--muted)]" />
              ) : (
                <ChevronDown className="h-3.5 w-3.5 text-[var(--muted)]" />
              )}
            </button>
            {targetAdvOpen && (
              <div className="mt-3 grid grid-cols-1 gap-3 sm:grid-cols-3">
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>size_bytes</span>
                  <input
                    type="number"
                    min={0}
                    value={targetForm.size_bytes ?? ""}
                    onChange={(e) =>
                      setTargetForm((p) => ({
                        ...p,
                        size_bytes: e.target.value
                          ? Number(e.target.value)
                          : undefined,
                      }))
                    }
                    className="field-input font-mono text-xs tabular-nums"
                  />
                </label>
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>match</span>
                  <input
                    type="text"
                    value={targetForm.match || ""}
                    onChange={(e) =>
                      setTargetForm((p) => ({
                        ...p,
                        match: e.target.value || undefined,
                      }))
                    }
                    className="field-input font-mono text-xs"
                  />
                </label>
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>item_id</span>
                  <input
                    type="text"
                    value={targetForm.item_id || ""}
                    onChange={(e) =>
                      setTargetForm((p) => ({
                        ...p,
                        item_id: e.target.value || undefined,
                      }))
                    }
                    className="field-input font-mono text-xs"
                  />
                </label>
              </div>
            )}
          </div>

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

      {/* Extracted Modals */}
      <PresetPacksModal
        open={packsOpen}
        onClose={() => setPacksOpen(false)}
        packs={settings.probe_preset_packs || []}
        existingProbeIds={existingProbeIds}
        applyingPack={applyingPack}
        onApplyPack={applyProbePack}
      />

      <ProbeStudioModal
        open={studioOpen}
        onClose={() => setStudioOpen(false)}
        initialProbe={studioProbe}
        isEdit={studioIsEdit}
        backends={backends}
        onSaved={onReload}
      />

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
              className="btn-secondary rounded-lg px-4 py-2 text-xs font-medium"
            >
              {t("取消")}
            </button>
            <button
              type="submit"
              form="script-edit-form"
              disabled={scriptSaving}
              className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold"
            >
              {scriptSaving && (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              )}
              {t("保存脚本")}
            </button>
          </>
        }
      >
        <form id="script-edit-form" onSubmit={saveScript} className="space-y-3">
          {scriptSaveError && (
            <AlertBanner tone="bad">{scriptSaveError}</AlertBanner>
          )}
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
            <div className="grid grid-cols-2 gap-2">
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
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("超时（秒）")}</span>
                <input
                  type="number"
                  min={1}
                  max={300}
                  value={scriptForm.timeout_seconds}
                  onChange={(e) =>
                    setScriptForm((p) => ({
                      ...p,
                      timeout_seconds: Number(e.target.value) || 20,
                    }))
                  }
                  className="field-input tabular-nums"
                />
              </label>
            </div>
          </div>
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("脚本格式")}</span>
              <Select
                ariaLabel={t("脚本格式")}
                value={scriptForm.format}
                onChange={(v) =>
                  setScriptForm((p) => ({
                    ...p,
                    format: v as "auto" | "shione" | "miaospeed",
                  }))
                }
                options={[
                  { value: "auto", label: t("自动识别 (auto)") },
                  {
                    value: "miaospeed",
                    label: t("MiaoSpeed / Koipy (handler / fetch)"),
                  },
                  {
                    value: "shione",
                    label: t("Shione 原生 (Export / __request)"),
                  },
                ]}
              />
            </label>
            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("脚本说明（可选）")}</span>
              <input
                type="text"
                value={scriptForm.description}
                onChange={(e) =>
                  setScriptForm((p) => ({ ...p, description: e.target.value }))
                }
                className="field-input"
              />
            </label>
          </div>
          <div className="space-y-1.5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-xs font-medium text-[var(--ink-2)]">
                {t("脚本内容")}
              </span>
              <div className="flex flex-wrap items-center gap-1.5">
                <input
                  ref={scriptFileInputRef}
                  type="file"
                  accept=".js,.mjs,.txt,text/javascript,application/javascript"
                  className="hidden"
                  onChange={(e) => {
                    const f = e.target.files?.[0];
                    if (f) handleScriptFileImport(f);
                    e.target.value = "";
                  }}
                />
                <button
                  type="button"
                  onClick={() => scriptFileInputRef.current?.click()}
                  className="btn-secondary inline-flex items-center gap-1 rounded-lg px-2.5 py-1 text-[11px] font-medium"
                >
                  <Upload className="h-3 w-3" />
                  {t("导入 .js 文件")}
                </button>
                <button
                  type="button"
                  onClick={() => {
                    void applyScriptTemplate("miaospeed");
                  }}
                  className="btn-secondary inline-flex items-center gap-1 rounded-lg px-2.5 py-1 text-[11px] font-medium"
                >
                  <FileCode2 className="h-3 w-3" />
                  {t("插入 MiaoSpeed 模板")}
                </button>
                <button
                  type="button"
                  onClick={() => {
                    void applyScriptTemplate("shione");
                  }}
                  className="btn-secondary inline-flex items-center gap-1 rounded-lg px-2.5 py-1 text-[11px] font-medium"
                >
                  <Code2 className="h-3 w-3" />
                  {t("插入 Shione 模板")}
                </button>
              </div>
            </div>
            <textarea
              rows={9}
              required
              value={scriptForm.code}
              onChange={(e) =>
                setScriptForm((p) => ({ ...p, code: e.target.value }))
              }
              placeholder={t(
                "粘贴 MiaoSpeed handler() 或 Shione Export() 脚本，或点击上方按钮导入 .js 文件…"
              )}
              className="field-input font-mono text-xs"
            />
            <p className="text-[11px] text-[var(--muted)]">
              {t(
                "支持全后端运行（本机 / Agent / Remote / MiaoSpeed）：MiaoSpeed 格式提供 handler()、fetch()、netcat()、safeParse()、get()；Shione 格式提供 Export() 与 __request()。"
              )}
            </p>
          </div>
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
