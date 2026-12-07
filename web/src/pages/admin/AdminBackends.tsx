import React, { useCallback, useEffect, useState } from "react";
import {
  Activity,
  AlertTriangle,
  ArrowUpCircle,
  Check,
  ChevronDown,
  ChevronUp,
  Code2,
  Copy,
  Download,
  Edit3,
  Eye,
  EyeOff,
  FileCode2,
  KeyRound,
  Loader2,
  Plus,
  RefreshCw,
  Server,
  Terminal,
  Trash2,
} from "lucide-react";
import { t } from "@/i18n";
import { useToast } from "@/context/ToastContext";
import { api, apiDel, apiPost, apiPut } from "@/lib/api";
import {
  copyText,
  downloadTextFile,
  formatDateTime,
  statusLabel,
  statusTone,
} from "@/lib/format";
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
  AgentCommands,
  AgentEnrollment,
  AgentEnrollmentIssued,
  KoipySlaveSpec,
  SystemSettingsView,
  TargetSpec,
} from "@/types/api";

type CmdTab = "compose" | "docker" | "shell";

function CommandTabsPanel({
  commands,
  filename = "compose.yaml",
  title,
  onCopyOrDownload,
}: {
  commands: AgentCommands;
  filename?: string;
  title?: string;
  onCopyOrDownload?: () => void;
}) {
  const { toast } = useToast();
  const [tab, setTab] = useState<CmdTab>("compose");

  const activeText =
    tab === "compose"
      ? commands.compose
      : tab === "docker"
        ? commands.docker
        : commands.shell;

  return (
    <div className="space-y-3 rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/40 p-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="inline-flex max-w-full flex-wrap rounded-lg border border-[var(--line)] bg-[var(--surface)] p-0.5 text-xs">
          {(
            [
              ["compose", "Docker Compose", true],
              ["docker", "docker run", false],
              ["shell", "Shell", false],
            ] as const
          ).map(([id, label, rec]) => (
            <button
              key={id}
              type="button"
              onClick={() => setTab(id)}
              className={`inline-flex items-center gap-1 rounded-md px-2.5 py-1 font-medium transition-colors ${
                tab === id
                  ? "bg-[var(--brand)] text-[var(--brand-on)]"
                  : "text-[var(--muted)] hover:text-[var(--ink)]"
              }`}
            >
              <span>{label}</span>
              {rec && (
                <span
                  className={`rounded px-1 text-[10px] ${
                    tab === id
                      ? "bg-[var(--brand-on)]/15 text-[var(--brand-on)]"
                      : "bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                  }`}
                >
                  {t("推荐")}
                </span>
              )}
            </button>
          ))}
        </div>

        <div className="flex items-center gap-1.5">
          {tab === "compose" && (
            <button
              type="button"
              onClick={() => {
                downloadTextFile(filename, commands.compose, "application/yaml");
                onCopyOrDownload?.();
                toast(t("已下载 {0}", filename), "ok");
              }}
              className="btn-secondary inline-flex items-center gap-1 rounded-lg px-2.5 py-1.5 text-xs font-medium"
            >
              <Download className="h-3.5 w-3.5" />
              {t("下载 compose.yaml")}
            </button>
          )}
          <button
            type="button"
            onClick={async () => {
              const ok = await copyText(activeText);
              if (ok) onCopyOrDownload?.();
              toast(
                ok ? t("已复制到剪贴板。") : t("复制失败"),
                ok ? "ok" : "error"
              );
            }}
            className="btn-primary inline-flex items-center gap-1 rounded-lg px-2.5 py-1.5 text-xs font-medium"
          >
            <Copy className="h-3.5 w-3.5" />
            {tab === "compose" ? t("复制 YAML") : t("复制命令")}
          </button>
        </div>
      </div>

      {title && (
        <div className="text-xs font-medium text-[var(--ink-2)]">{title}</div>
      )}

      {tab === "compose" && (
        <ol className="list-decimal space-y-0.5 pl-4 text-xs text-[var(--muted)]">
          <li>{t("将下方内容保存为目标机器上的 compose.yaml（或点击右上角一键下载）")}</li>
          <li>
            {t("在同一目录运行")}{" "}
            <code className="rounded bg-[var(--surface)] px-1.5 py-0.5 font-mono text-[var(--ink)]">
              docker compose up -d
            </code>
          </li>
        </ol>
      )}

      <pre className="max-h-72 overflow-x-auto rounded-xl border border-[var(--line)] bg-[var(--surface)] p-3.5 font-mono text-xs leading-relaxed text-[var(--ink)]">
        {activeText}
      </pre>
    </div>
  );
}

const DEFAULT_KOIPY_SPEC: KoipySlaveSpec = {
  id: "",
  name: "",
  mode: "forward",
  address: "",
  path: "/",
  token: "",
  build_token: "",
  tls: false,
  skip_cert_verify: false,
  api_version: 2,
  option: {},
  hidden: false,
};

export function AdminBackends({
  settings,
  backends,
  onReload,
}: {
  settings: SystemSettingsView;
  backends: AdminBackendDetail[];
  onReload: () => Promise<void>;
}) {
  const { toast, confirm } = useToast();

  const [enrollments, setEnrollments] = useState<AgentEnrollment[]>([]);
  const [probingId, setProbingId] = useState("");
  const [busyId, setBusyId] = useState("");

  // Add Node Modal (3 modes: agent / koipy / standard)
  const [addOpen, setAddOpen] = useState(false);
  const [addMode, setAddMode] = useState<"agent" | "koipy" | "standard">("agent");

  // Agent onboarding state
  const [agentName, setAgentName] = useState("");
  const [agentTTL, setAgentTTL] = useState(24);
  const [agentCreating, setAgentCreating] = useState(false);
  const [issued, setIssued] = useState<AgentEnrollmentIssued | null>(null);
  const [issuedSaved, setIssuedSaved] = useState(false);

  // Migration modal for legacy agent
  const [migrateBackend, setMigrateBackend] = useState<AdminBackendDetail | null>(
    null
  );

  // Koipy form + YAML import state
  const [koipyEditId, setKoipyEditId] = useState<string | null>(null);
  const [koipyViewHint, setKoipyViewHint] = useState<{
    hasToken: boolean;
    tokenHint?: string;
    hasBuildToken: boolean;
    buildTokenHint?: string;
  } | null>(null);
  const [koipyTab, setKoipyTab] = useState<"form" | "yaml">("form");
  const [koipyForm, setKoipyForm] = useState<KoipySlaveSpec>(DEFAULT_KOIPY_SPEC);
  const [koipyAdvOpen, setKoipyAdvOpen] = useState(false);
  const [koipyYaml, setKoipyYaml] = useState("");
  const [koipyParsing, setKoipyParsing] = useState(false);
  const [koipyParsedList, setKoipyParsedList] = useState<KoipySlaveSpec[]>([]);
  const [koipySaving, setKoipySaving] = useState(false);
  const [koipySavedReverse, setKoipySavedReverse] =
    useState<AdminBackendDetail | null>(null);

  // Standard (Local / Remote / Agent edit) Modal
  const [stdEditOpen, setStdEditOpen] = useState(false);
  const [stdEditing, setStdEditing] = useState<AdminBackendDetail | null>(null);
  const [stdId, setStdId] = useState("");
  const [stdName, setStdName] = useState("");
  const [stdKind, setStdKind] = useState<"remote" | "local" | "agent">("remote");
  const [stdAddress, setStdAddress] = useState("");
  const [stdToken, setStdToken] = useState("");
  const [stdConcurrency, setStdConcurrency] = useState(4);
  const [stdHidden, setStdHidden] = useState(false);
  const [stdTargetsJson, setStdTargetsJson] = useState("");
  const [stdDefDlSec, setStdDefDlSec] = useState(0);
  const [stdMaxDlSec, setStdMaxDlSec] = useState(0);
  const [stdDefUlSec, setStdDefUlSec] = useState(0);
  const [stdMaxUlSec, setStdMaxUlSec] = useState(0);
  const [stdDefDlThreads, setStdDefDlThreads] = useState(0);
  const [stdMaxDlThreads, setStdMaxDlThreads] = useState(0);
  const [stdDefUlThreads, setStdDefUlThreads] = useState(0);
  const [stdMaxUlThreads, setStdMaxUlThreads] = useState(0);
  const [stdSaving, setStdSaving] = useState(false);

  const loadEnrollments = useCallback(async () => {
    try {
      const res = await api<{ enrollments: AgentEnrollment[] }>(
        "/v1/admin/agent-enrollments"
      );
      setEnrollments(res.enrollments || []);
    } catch {
      setEnrollments([]);
    }
  }, []);

  useEffect(() => {
    loadEnrollments();
  }, [loadEnrollments]);

  // Poll enrollments & backends while waiting for an agent to connect
  useEffect(() => {
    if (!issued) return;
    const timer = window.setInterval(async () => {
      await Promise.all([onReload(), loadEnrollments()]);
    }, 8000);
    return () => window.clearInterval(timer);
  }, [issued, onReload, loadEnrollments]);

  // Warn before browser refresh/close while an uncopied one-time code is shown
  useEffect(() => {
    if (!issued || issuedSaved) return;
    const onBeforeUnload = (e: BeforeUnloadEvent) => {
      e.preventDefault();
      e.returnValue = "";
    };
    window.addEventListener("beforeunload", onBeforeUnload);
    return () => window.removeEventListener("beforeunload", onBeforeUnload);
  }, [issued, issuedSaved]);

  async function probeBackend(b: AdminBackendDetail) {
    setProbingId(b.id);
    try {
      const res = await apiPost<{
        state: string;
        latency_ms: number;
        error?: string;
      }>(`/v1/admin/backends/${encodeURIComponent(b.id)}/probe`);
      if (res.error) {
        toast(t("探活失败：{0}", res.error), "warn");
      } else {
        toast(
          t("节点在线（延迟 {0} ms）。", res.latency_ms || 0),
          "ok"
        );
      }
      await onReload();
    } catch (e) {
      toast(e instanceof Error ? e.message : t("探活失败"), "error");
    } finally {
      setProbingId("");
    }
  }

  async function toggleHidden(b: AdminBackendDetail) {
    setBusyId(b.id);
    try {
      if (b.kind === "miaospeed" && b.koipy?.source === "web") {
        await apiPut(`/v1/admin/backends/koipy/${encodeURIComponent(b.id)}`, {
          id: b.id,
          name: b.name,
          mode: b.koipy.mode,
          address: b.koipy.address || "",
          path: b.koipy.path || "/",
          tls: Boolean(b.koipy.tls),
          skip_cert_verify: Boolean(b.koipy.skip_cert_verify),
          api_version: b.koipy.api_version,
          option: b.koipy.option || {},
          hidden: !b.hidden,
        });
      } else {
        await apiPost("/v1/admin/backends", {
          id: b.id,
          name: b.name,
          kind: b.kind,
          state: b.state,
          address: b.address || "",
          base_url: b.base_url || "",
          max_concurrent_nodes: b.max_concurrent_nodes || 1,
          targets: b.targets || [],
          hidden: !b.hidden,
        });
      }
      toast(!b.hidden ? t("已隐藏该执行节点。") : t("已恢复显示该执行节点。"), "ok");
      await onReload();
    } catch (e) {
      toast(e instanceof Error ? e.message : t("更新失败"), "error");
    } finally {
      setBusyId("");
    }
  }

  async function deleteBackend(b: AdminBackendDetail) {
    const ok = await confirm({
      title: t("删除执行节点「{0}」", b.name),
      message: t("删除后该节点将立即停止接收任务，正在运行的任务会同步结算。确定删除？"),
      confirmText: t("确认删除"),
      danger: true,
    });
    if (!ok) return;
    setBusyId(b.id);
    try {
      await apiDel(`/v1/admin/backends/${encodeURIComponent(b.id)}`);
      toast(t("已删除执行节点。"), "ok");
      await onReload();
    } catch (e) {
      toast(e instanceof Error ? e.message : t("删除失败"), "error");
    } finally {
      setBusyId("");
    }
  }

  async function createEnrollment(e: React.FormEvent) {
    e.preventDefault();
    setAgentCreating(true);
    try {
      const res = await apiPost<AgentEnrollmentIssued>(
        "/v1/admin/agent-enrollments",
        {
          name: agentName.trim(),
          ttl_hours: agentTTL,
        }
      );
      setIssued(res);
      setIssuedSaved(false);
      await loadEnrollments();
      toast(t("已生成一次性接入命令（默认 Docker Compose）。"), "ok");
    } catch (err) {
      toast(err instanceof Error ? err.message : t("生成接入命令失败"), "error");
    } finally {
      setAgentCreating(false);
    }
  }

  async function revokeEnrollment(enr: AgentEnrollment) {
    const ok = await confirm({
      title: t("撤销未使用的注册码"),
      message: t("撤销后该注册码将立即失效。"),
      confirmText: t("确认撤销"),
      danger: true,
    });
    if (!ok) return;
    try {
      await apiDel(`/v1/admin/agent-enrollments/${encodeURIComponent(enr.id)}`);
      if (issued?.id === enr.id) setIssued(null);
      await loadEnrollments();
      toast(t("已撤销注册码。"), "ok");
    } catch (e) {
      toast(e instanceof Error ? e.message : t("撤销失败"), "error");
    }
  }

  async function closeAddModal() {
    if (issued && !issuedSaved) {
      const ok = await confirm({
        title: t("注册码尚未复制或下载"),
        message: t("一次性注册码关闭后不会再次显示，确定直接关闭吗？"),
        confirmText: t("仍要关闭"),
        cancelText: t("返回复制"),
        danger: true,
      });
      if (!ok) return;
    }
    setAddOpen(false);
    setIssued(null);
    setKoipyEditId(null);
    setKoipyViewHint(null);
    setKoipySavedReverse(null);
  }

  // Koipy YAML parsing
  async function parseKoipyYaml() {
    if (!koipyYaml.trim()) {
      toast(t("请先粘贴 Koipy YAML 片段。"), "warn");
      return;
    }
    setKoipyParsing(true);
    try {
      const res = await apiPost<{ slaves: KoipySlaveSpec[] }>(
        "/v1/admin/backends/koipy/parse",
        { yaml: koipyYaml }
      );
      const list = res.slaves || [];
      setKoipyParsedList(list);
      if (list.length === 1) {
        setKoipyForm({
          ...DEFAULT_KOIPY_SPEC,
          ...list[0],
          mode: list[0].mode === "reverse" ? "reverse" : "forward",
          option: list[0].option || {},
        });
        setKoipyTab("form");
        toast(t("已解析 1 条 Koipy 节点配置并填入表单。"), "ok");
      } else if (list.length > 1) {
        toast(t("已解析 {0} 条 Koipy 节点，请选择导入。", list.length), "ok");
      } else {
        toast(t("未在 YAML 中识别到有效节点。"), "warn");
      }
    } catch (e) {
      toast(e instanceof Error ? e.message : t("YAML 解析失败"), "error");
    } finally {
      setKoipyParsing(false);
    }
  }

  async function saveKoipy(e: React.FormEvent) {
    e.preventDefault();
    setKoipySaving(true);
    try {
      const payload: KoipySlaveSpec = {
        ...koipyForm,
        id: koipyForm.id.trim(),
        name: koipyForm.name.trim() || koipyForm.id.trim(),
        address:
          koipyForm.mode === "forward" ? (koipyForm.address || "").trim() : "",
        path: (koipyForm.path || "/").trim() || "/",
        token: (koipyForm.token || "").trim(),
        build_token: (koipyForm.build_token || "").trim(),
        create_only: !koipyEditId,
      };
      const saved = koipyEditId
        ? await apiPut<AdminBackendDetail>(
            `/v1/admin/backends/koipy/${encodeURIComponent(koipyEditId)}`,
            payload
          )
        : await apiPost<AdminBackendDetail>("/v1/admin/backends/koipy", payload);
      await onReload();
      toast(
        t("Koipy 节点「{0}」已保存并热生效。", saved.name),
        "ok"
      );
      if (saved.koipy?.mode === "reverse" && saved.koipy?.reverse_url) {
        setKoipySavedReverse(saved);
      } else {
        setAddOpen(false);
        setKoipyEditId(null);
        setKoipyViewHint(null);
      }
    } catch (err) {
      toast(err instanceof Error ? err.message : t("保存 Koipy 节点失败"), "error");
    } finally {
      setKoipySaving(false);
    }
  }

  function openEditBackend(b: AdminBackendDetail) {
    if (b.kind === "miaospeed") {
      if (b.koipy?.source === "config") {
        toast(t("该 Koipy 节点来自静态配置文件，为只读状态。"), "info");
        return;
      }
      setKoipyEditId(b.id);
      setKoipyViewHint({
        hasToken: Boolean(b.koipy?.has_token || b.has_token),
        tokenHint: b.koipy?.token_hint || b.token_hint,
        hasBuildToken: Boolean(b.koipy?.has_build_token || b.has_build_token),
        buildTokenHint: b.koipy?.build_token_hint || b.build_token_hint,
      });
      setKoipyForm({
        id: b.id,
        name: b.name,
        mode: b.koipy?.mode === "reverse" ? "reverse" : "forward",
        address: b.koipy?.address || "",
        path: b.koipy?.path || "/",
        token: "",
        build_token: "",
        tls: Boolean(b.koipy?.tls),
        skip_cert_verify: Boolean(b.koipy?.skip_cert_verify),
        api_version: b.koipy?.api_version ?? 2,
        option: b.koipy?.option || {},
        hidden: Boolean(b.hidden),
      });
      setKoipyTab("form");
      setKoipySavedReverse(null);
      setAddMode("koipy");
      setAddOpen(true);
      return;
    }

    setStdEditing(b);
    setStdId(b.id);
    setStdName(b.name);
    setStdKind(
      b.kind === "local" ? "local" : b.kind === "agent" ? "agent" : "remote"
    );
    setStdAddress(b.address || b.base_url || "");
    setStdToken("");
    setStdConcurrency(b.max_concurrent_nodes || 4);
    setStdHidden(Boolean(b.hidden));
    setStdTargetsJson(
      (b.targets || []).length > 0 ? JSON.stringify(b.targets, null, 2) : ""
    );
    setStdDefDlSec(b.default_download_seconds || 0);
    setStdMaxDlSec(b.max_download_seconds || 0);
    setStdDefUlSec(b.default_upload_seconds || 0);
    setStdMaxUlSec(b.max_upload_seconds || 0);
    setStdDefDlThreads(b.default_download_threads || 0);
    setStdMaxDlThreads(b.max_download_threads || 0);
    setStdDefUlThreads(b.default_upload_threads || 0);
    setStdMaxUlThreads(b.max_upload_threads || 0);
    setStdEditOpen(true);
  }

  function applyTargetPresetToStd(presetId: string) {
    const preset = settings.target_presets?.find((p) => p.id === presetId);
    if (!preset) return;
    let cur: TargetSpec[] = [];
    if (stdTargetsJson.trim()) {
      try {
        cur = JSON.parse(stdTargetsJson);
      } catch {
        cur = [];
      }
    }
    const seen = new Set(cur.map((x) => `${x.purpose}|${x.service || ""}|${x.url}`));
    const merged = [...cur];
    for (const item of preset.targets) {
      const k = `${item.purpose}|${item.service || ""}|${item.url}`;
      if (!seen.has(k)) {
        seen.add(k);
        merged.push(item);
      }
    }
    setStdTargetsJson(JSON.stringify(merged, null, 2));
  }

  async function saveStandardBackend(e: React.FormEvent) {
    e.preventDefault();
    let parsedTargets: TargetSpec[] = [];
    if (stdTargetsJson.trim()) {
      try {
        const parsed = JSON.parse(stdTargetsJson);
        if (!Array.isArray(parsed)) throw new Error(t("目标配置必须是 JSON 数组"));
        parsedTargets = parsed;
      } catch (err) {
        toast(
          err instanceof Error ? err.message : t("检测目标 JSON 格式无效"),
          "error"
        );
        return;
      }
    }
    setStdSaving(true);
    try {
      await apiPost("/v1/admin/backends", {
        id: stdId.trim(),
        name: stdName.trim() || stdId.trim(),
        kind: stdKind,
        state: stdEditing
          ? stdEditing.state
          : stdKind === "local"
            ? "online"
            : "unknown",
        address: stdKind === "remote" ? stdAddress.trim() : "",
        base_url: stdEditing?.base_url || "",
        token: stdToken.trim() || undefined,
        max_concurrent_nodes: Math.max(1, Number(stdConcurrency) || 1),
        hidden: stdHidden,
        targets: parsedTargets,
        default_download_seconds: Math.max(0, Number(stdDefDlSec) || 0),
        max_download_seconds: Math.max(0, Number(stdMaxDlSec) || 0),
        default_upload_seconds: Math.max(0, Number(stdDefUlSec) || 0),
        max_upload_seconds: Math.max(0, Number(stdMaxUlSec) || 0),
        default_download_threads: Math.max(0, Number(stdDefDlThreads) || 0),
        max_download_threads: Math.max(0, Number(stdMaxDlThreads) || 0),
        default_upload_threads: Math.max(0, Number(stdDefUlThreads) || 0),
        max_upload_threads: Math.max(0, Number(stdMaxUlThreads) || 0),
      });
      setStdEditOpen(false);
      setAddOpen(false);
      toast(t("执行节点已保存。"), "ok");
      await onReload();
    } catch (err) {
      toast(err instanceof Error ? err.message : t("保存执行节点失败"), "error");
    } finally {
      setStdSaving(false);
    }
  }

  function kindBadge(b: AdminBackendDetail) {
    if (b.kind === "agent") return <Badge tone="brand">{t("反向 Agent")}</Badge>;
    if (b.kind === "miaospeed") {
      return (
        <Badge tone="info">
          {b.koipy?.mode === "reverse" ? t("Koipy 反向") : t("Koipy 正向")}
        </Badge>
      );
    }
    if (b.kind === "local") return <Badge tone="neutral">{t("本机执行器")}</Badge>;
    return <Badge tone="neutral">{t("远端 Worker")}</Badge>;
  }

  return (
    <div className="space-y-5">
      <Card
        title={t("执行节点列表")}
        subtitle={t(
          "统一管理反向 Agent、Koipy（MiaoSpeed）正向/反向节点、远端 Worker 与本机执行器。"
        )}
        actions={
          <>
            <button
              type="button"
              onClick={() => Promise.all([onReload(), loadEnrollments()])}
              className="btn-secondary inline-flex items-center gap-1.5 rounded-xl px-3 py-2 text-xs font-medium"
            >
              <RefreshCw className="h-3.5 w-3.5" />
              {t("刷新")}
            </button>
            <button
              type="button"
              onClick={() => {
                setAddMode("agent");
                setIssued(null);
                setAgentName("");
                setStdEditing(null);
                setStdId("");
                setStdName("");
                setStdKind("remote");
                setStdAddress("");
                setStdToken("");
                setStdConcurrency(4);
                setStdHidden(false);
                setStdTargetsJson("");
                setStdDefDlSec(0);
                setStdMaxDlSec(0);
                setStdDefUlSec(0);
                setStdMaxUlSec(0);
                setStdDefDlThreads(0);
                setStdMaxDlThreads(0);
                setStdDefUlThreads(0);
                setStdMaxUlThreads(0);
                setKoipyEditId(null);
                setKoipyViewHint(null);
                setKoipyForm(DEFAULT_KOIPY_SPEC);
                setKoipyParsedList([]);
                setKoipySavedReverse(null);
                setKoipyTab("form");
                setAddOpen(true);
              }}
              className="btn-primary inline-flex items-center gap-1.5 rounded-xl px-3.5 py-2 text-xs font-semibold"
            >
              <Plus className="h-4 w-4" />
              {t("添加执行节点")}
            </button>
          </>
        }
        noPadding
      >
        {backends.length === 0 ? (
          <div className="p-6">
            <EmptyState
              icon={<Server className="h-5 w-5" />}
              title={t("暂无执行节点")}
              description={t(
                "点击右上角「添加执行节点」，推荐使用 Docker Compose 一键接入轻量 shione-agent，或热接入 Koipy 节点。"
              )}
            />
          </div>
        ) : (
          <div className="divide-y divide-[var(--line)]">
            {backends.map((b) => (
              <div key={b.id} className="px-4 py-4 sm:px-5">
                <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-x-2 gap-y-1.5">
                      <span
                        className={`h-2.5 w-2.5 shrink-0 rounded-full ${
                          b.state === "online"
                            ? "bg-[var(--ok)]"
                            : b.state === "offline"
                              ? "bg-[var(--bad)]"
                              : "bg-[var(--warn)]"
                        }`}
                      />
                      <span className="break-words text-sm font-semibold text-[var(--ink)]">
                        {b.name}
                      </span>
                      <span className="break-all font-mono text-xs text-[var(--muted)]">
                        ({b.id})
                      </span>
                      {kindBadge(b)}
                      <Badge tone={statusTone(b.state)}>
                        {statusLabel(b.state)}
                      </Badge>
                      {b.hidden && <Badge tone="neutral">{t("已隐藏")}</Badge>}
                      {b.koipy?.source === "config" && (
                        <Badge tone="warn">{t("配置文件只读")}</Badge>
                      )}
                      {b.targets_missing && (
                        <Badge tone="warn">{t("未配置检测目标")}</Badge>
                      )}
                      {b.legacy_agent && (
                        <Badge tone="warn">{t("建议迁移")}</Badge>
                      )}
                    </div>

                    <div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-[var(--muted)]">
                      {b.version && (
                        <span>
                          {t("版本")} {b.version}
                          {b.platform ? ` · ${b.platform}` : ""}
                        </span>
                      )}
                      {b.address && (
                        <span className="break-all font-mono">{b.address}</span>
                      )}
                      {b.kind !== "miaospeed" && (
                        <span>
                          {t("并发上限")} {b.max_concurrent_nodes || 1}
                        </span>
                      )}
                      {b.kind !== "miaospeed" &&
                        ((b.default_download_threads || 0) > 0 ||
                          (b.max_download_threads || 0) > 0 ||
                          (b.default_upload_threads || 0) > 0 ||
                          (b.max_upload_threads || 0) > 0) && (
                          <span className="tabular-nums">
                            {t("线程覆盖")}{" "}
                            {t("下")} {b.default_download_threads || "—"}/{b.max_download_threads || "∞"} ·{" "}
                            {t("上")} {b.default_upload_threads || "—"}/{b.max_upload_threads || "∞"}
                          </span>
                        )}
                      {b.kind !== "miaospeed" && b.kind !== "remote" && (
                        <span>
                          {(b.targets || []).length} {t("个专属目标")}
                        </span>
                      )}
                      {b.koipy && (
                        <span>
                          API v{b.koipy.api_version}
                          {b.koipy.has_token && b.koipy.token_hint
                            ? ` · Token ${b.koipy.token_hint}`
                            : ""}
                        </span>
                      )}
                    </div>

                    {/* Reverse Koipy copyable URL */}
                    {b.koipy?.mode === "reverse" && b.koipy.reverse_url && (
                      <div className="mt-2.5 flex max-w-full items-center gap-2 rounded-lg border border-[var(--line)] bg-[var(--surface-2)] px-2.5 py-1.5 text-xs sm:inline-flex">
                        <span className="shrink-0 text-[var(--muted)]">
                          {t("反向回连地址")}:
                        </span>
                        <code className="min-w-0 flex-1 truncate font-mono text-[var(--ink)]">
                          {b.koipy.reverse_url}
                        </code>
                        <button
                          type="button"
                          onClick={async () => {
                            await copyText(b.koipy!.reverse_url!);
                            toast(t("已复制反向回连地址。"), "ok");
                          }}
                          className="btn-ghost shrink-0 rounded p-0.5 text-[var(--brand-ink)]"
                          title={t("复制")}
                        >
                          <Copy className="h-3.5 w-3.5" />
                        </button>
                      </div>
                    )}
                  </div>

                  {/* Row Actions */}
                  <div className="flex flex-wrap items-center gap-1.5 border-t border-[var(--line)] pt-2.5 sm:shrink-0 sm:border-t-0 sm:pt-0">
                    <button
                      type="button"
                      disabled={probingId === b.id}
                      onClick={() => probeBackend(b)}
                      className="btn-secondary inline-flex items-center gap-1 whitespace-nowrap rounded-lg px-2.5 py-1.5 text-xs font-medium"
                    >
                      {probingId === b.id ? (
                        <Loader2 className="h-3.5 w-3.5 animate-spin" />
                      ) : (
                        <Activity className="h-3.5 w-3.5" />
                      )}
                      {t("探活")}
                    </button>

                    {b.legacy_agent && b.migration && (
                      <button
                        type="button"
                        onClick={() => setMigrateBackend(b)}
                        className="btn-secondary inline-flex items-center gap-1 whitespace-nowrap rounded-lg px-2.5 py-1.5 text-xs font-medium text-[var(--warn)]"
                      >
                        <ArrowUpCircle className="h-3.5 w-3.5" />
                        {t("迁移升级")}
                      </button>
                    )}

                    {b.koipy?.source !== "config" && (
                      <>
                        <button
                          type="button"
                          onClick={() => openEditBackend(b)}
                          className="btn-secondary inline-flex items-center gap-1 whitespace-nowrap rounded-lg px-2.5 py-1.5 text-xs font-medium"
                        >
                          <Edit3 className="h-3.5 w-3.5" />
                          {t("编辑")}
                        </button>
                        <button
                          type="button"
                          disabled={busyId === b.id}
                          onClick={() => toggleHidden(b)}
                          className="btn-ghost inline-flex items-center gap-1 whitespace-nowrap rounded-lg px-2.5 py-1.5 text-xs font-medium"
                        >
                          {b.hidden ? (
                            <>
                              <Eye className="h-3.5 w-3.5" />
                              {t("取消隐藏")}
                            </>
                          ) : (
                            <>
                              <EyeOff className="h-3.5 w-3.5" />
                              {t("隐藏")}
                            </>
                          )}
                        </button>
                        <button
                          type="button"
                          disabled={busyId === b.id}
                          onClick={() => deleteBackend(b)}
                          className="btn-ghost rounded-lg p-1.5 text-[var(--muted)] hover:text-[var(--bad)]"
                          title={t("删除")}
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                        </button>
                      </>
                    )}
                  </div>
                </div>
              </div>
            ))}
          </div>
        )}
      </Card>

      {/* Pending unused Agent enrollment codes */}
      {enrollments.length > 0 && (
        <Card
          title={t("待接入的一次性注册码")}
          subtitle={t("节点完成首次注册后将自动从此列表移除。")}
          noPadding
        >
          <div className="divide-y divide-[var(--line)]">
            {enrollments.map((enr) => (
              <div
                key={enr.id}
                className="flex flex-col gap-2.5 px-4 py-3 text-xs sm:flex-row sm:items-center sm:justify-between sm:px-5"
              >
                <div className="min-w-0 flex-1">
                  <span className="break-words font-semibold text-[var(--ink)]">
                    {enr.name || enr.id}
                  </span>
                  <span className="mt-0.5 block text-[var(--muted)] tabular-nums sm:ml-2 sm:mt-0 sm:inline">
                    {t("有效期至")} {formatDateTime(enr.expires_at)}
                  </span>
                </div>
                <div className="flex items-center gap-1.5 border-t border-[var(--line)] pt-2 sm:shrink-0 sm:border-t-0 sm:pt-0">
                  <button
                    type="button"
                    onClick={() => revokeEnrollment(enr)}
                    className="btn-secondary whitespace-nowrap rounded-lg px-2.5 py-1.5 text-xs font-medium text-[var(--bad)]"
                  >
                    {t("撤销")}
                  </button>
                </div>
              </div>
            ))}
          </div>
        </Card>
      )}

      {/* Add / Edit Execution Node Modal (Agent Compose / Koipy / Remote) */}
      <Modal
        open={addOpen}
        onClose={closeAddModal}
        title={
          koipyEditId
            ? t("编辑 Koipy（MiaoSpeed）节点")
            : t("添加执行节点")
        }
        subtitle={
          koipyEditId
            ? t("修改后立即热生效；Token 留空则保持原密钥不变。")
            : t("支持轻量反向 Agent（首选 Docker Compose）、Koipy 热接入与远端 Worker。")
        }
        size="lg"
      >
        {/* 3-Mode Switcher (only when adding) */}
        {!koipyEditId && (
          <div className="mb-5 grid grid-cols-1 gap-2 sm:grid-cols-3">
            {(
              [
                ["agent", t("反向 Agent"), t("Docker Compose 首选")],
                ["koipy", t("Koipy 节点"), t("正向 / 反向热接入")],
                ["standard", t("远端 / 本机"), t("Worker 或本机执行")],
              ] as const
            ).map(([id, title, sub]) => (
              <button
                key={id}
                type="button"
                onClick={() => {
                  setAddMode(id);
                  setKoipySavedReverse(null);
                }}
                className={`rounded-xl border p-3 text-left transition-all ${
                  addMode === id
                    ? "border-[var(--brand)] bg-[var(--brand-soft)]"
                    : "border-[var(--line)] hover:border-[var(--line-strong)]"
                }`}
              >
                <div className="text-xs font-semibold text-[var(--ink)]">
                  {title}
                </div>
                <div className="mt-0.5 text-[11px] text-[var(--muted)]">
                  {sub}
                </div>
              </button>
            ))}
          </div>
        )}

        {/* Mode 1: Reverse Agent with Docker Compose Default */}
        {addMode === "agent" && (
          <div className="space-y-4">
            {!issued ? (
              <form onSubmit={createEnrollment} className="space-y-4">
                <div className="grid grid-cols-1 gap-3.5 sm:grid-cols-2">
                  <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                    <span>{t("节点名称")}</span>
                    <input
                      type="text"
                      required
                      value={agentName}
                      onChange={(e) => setAgentName(e.target.value)}
                      placeholder={t("例如：香港家宽 / 东京执行机")}
                      className="field-input"
                    />
                  </label>
                  <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                    <span>{t("注册码有效期")}</span>
                    <Select
                      ariaLabel={t("注册码有效期")}
                      value={agentTTL}
                      onChange={setAgentTTL}
                      options={[
                        { value: 1, label: t("1 小时") },
                        { value: 24, label: t("24 小时（推荐）") },
                        { value: 168, label: t("7 天") },
                      ]}
                    />
                  </label>
                </div>
                <AlertBanner tone="info">
                  {t(
                    "反向 Agent 无需在执行机开放入站端口，启动后主动加密回连当前控制端；容器重启或升级镜像时自动复用卷内凭证，无需重新生成注册码。"
                  )}
                </AlertBanner>
                <div className="flex justify-end">
                  <button
                    type="submit"
                    disabled={agentCreating}
                    className="btn-primary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-semibold"
                  >
                    {agentCreating ? (
                      <Loader2 className="h-3.5 w-3.5 animate-spin" />
                    ) : (
                      <KeyRound className="h-3.5 w-3.5" />
                    )}
                    {t("生成接入命令")}
                  </button>
                </div>
              </form>
            ) : (
              <div className="space-y-4">
                <AlertBanner tone="warn" title={t("注册码只显示一次，请及时复制或下载 compose.yaml")}>
                  {t("有效期至 {0} · 镜像：{1}", formatDateTime(issued.expires_at), issued.commands.image)}
                </AlertBanner>
                <CommandTabsPanel
                  commands={issued.commands}
                  filename="compose.yaml"
                  onCopyOrDownload={() => setIssuedSaved(true)}
                />
                <div className="flex justify-end gap-2">
                  <button
                    type="button"
                    onClick={() => {
                      setIssued(null);
                      setIssuedSaved(false);
                    }}
                    className="btn-secondary rounded-xl px-3.5 py-2 text-xs font-medium"
                  >
                    {t("再生成一个")}
                  </button>
                  <button
                    type="button"
                    onClick={closeAddModal}
                    className="btn-primary rounded-xl px-4 py-2 text-xs font-semibold"
                  >
                    {t("完成")}
                  </button>
                </div>
              </div>
            )}
          </div>
        )}

        {/* Mode 2: Koipy (MiaoSpeed) Forward & Reverse + YAML Import */}
        {addMode === "koipy" && (
          <div className="space-y-4">
            {koipySavedReverse?.koipy?.reverse_url ? (
              <div className="space-y-4">
                <AlertBanner
                  tone="ok"
                  title={t("反向 Koipy 节点「{0}」已就绪并热生效", koipySavedReverse.name)}
                >
                  {t("已自动复用当前 Shione 主端口挂载反向回连路径，无需在宿主机额外开放新端口。")}
                </AlertBanner>
                <div className="space-y-3 rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/50 p-4 text-xs">
                  <div>
                    <div className="font-semibold text-[var(--ink-2)]">
                      {t("MiaoSpeed 反向回连 WebSocket 地址")}
                    </div>
                    <div className="mt-1 flex items-center justify-between gap-2 rounded-lg border border-[var(--line)] bg-[var(--surface)] px-3 py-2 font-mono">
                      <code className="break-all">
                        {koipySavedReverse.koipy.reverse_url}
                      </code>
                      <button
                        type="button"
                        onClick={async () => {
                          await copyText(koipySavedReverse.koipy!.reverse_url!);
                          toast(t("已复制反向回连地址。"), "ok");
                        }}
                        className="btn-secondary shrink-0 rounded-md px-2 py-1 text-xs"
                      >
                        {t("复制")}
                      </button>
                    </div>
                  </div>
                  <div>
                    <div className="font-semibold text-[var(--ink-2)]">
                      {t("挂载路径")}
                    </div>
                    <code className="mt-1 block rounded-lg border border-[var(--line)] bg-[var(--surface)] px-3 py-1.5 font-mono">
                      {koipySavedReverse.koipy.reverse_path}
                    </code>
                  </div>
                </div>
                <div className="flex justify-end">
                  <button
                    type="button"
                    onClick={() => {
                      setKoipySavedReverse(null);
                      setAddOpen(false);
                    }}
                    className="btn-primary rounded-xl px-4 py-2 text-xs font-semibold"
                  >
                    {t("完成")}
                  </button>
                </div>
              </div>
            ) : (
              <>
                {!koipyEditId && (
                  <div className="inline-flex rounded-lg border border-[var(--line)] bg-[var(--surface-2)] p-0.5 text-xs">
                    <button
                      type="button"
                      onClick={() => setKoipyTab("form")}
                      className={`inline-flex items-center gap-1.5 rounded-md px-3 py-1.5 font-medium ${
                        koipyTab === "form"
                          ? "bg-[var(--surface)] text-[var(--ink)] shadow-xs"
                          : "text-[var(--muted)]"
                      }`}
                    >
                      <Server className="h-3.5 w-3.5" />
                      {t("可视化表单")}
                    </button>
                    <button
                      type="button"
                      onClick={() => setKoipyTab("yaml")}
                      className={`inline-flex items-center gap-1.5 rounded-md px-3 py-1.5 font-medium ${
                        koipyTab === "yaml"
                          ? "bg-[var(--surface)] text-[var(--ink)] shadow-xs"
                          : "text-[var(--muted)]"
                      }`}
                    >
                      <FileCode2 className="h-3.5 w-3.5" />
                      {t("粘贴 Koipy YAML 导入")}
                    </button>
                  </div>
                )}

                {koipyTab === "yaml" ? (
                  <div className="space-y-3">
                    <p className="text-xs text-[var(--muted)]">
                      {t(
                        "直接粘贴原版 Koipy 的 slaveConfig.slaves、slaves 列表或单条 slave YAML 片段，系统将自动解析并校验字段。"
                      )}
                    </p>
                    <textarea
                      rows={8}
                      value={koipyYaml}
                      onChange={(e) => setKoipyYaml(e.target.value)}
                      placeholder={`id: hk-ms\ncomment: 香港 MiaoSpeed\naddress: 1.2.3.4:8765\npath: /ws\ntoken: your-secret-token\ntls: true`}
                      className="field-input font-mono text-xs"
                    />
                    <div className="flex justify-end gap-2">
                      <button
                        type="button"
                        disabled={koipyParsing}
                        onClick={parseKoipyYaml}
                        className="btn-primary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-semibold"
                      >
                        {koipyParsing && (
                          <Loader2 className="h-3.5 w-3.5 animate-spin" />
                        )}
                        {t("解析并填充表单")}
                      </button>
                    </div>

                    {koipyParsedList.length > 1 && (
                      <div className="space-y-2 rounded-xl border border-[var(--line)] p-3">
                        <div className="text-xs font-semibold text-[var(--ink)]">
                          {t("识别到多个节点，点击任意一条填入表单：")}
                        </div>
                        {koipyParsedList.map((item, idx) => (
                          <div
                            key={idx}
                            className="flex items-center justify-between rounded-lg bg-[var(--surface-2)] px-3 py-2 text-xs"
                          >
                            <div>
                              <span className="font-semibold">{item.name}</span>{" "}
                              <span className="font-mono text-[var(--muted)]">
                                ({item.id} · {item.mode})
                              </span>
                            </div>
                            <button
                              type="button"
                              onClick={() => {
                                setKoipyForm({
                                  ...DEFAULT_KOIPY_SPEC,
                                  ...item,
                                  mode:
                                    item.mode === "reverse"
                                      ? "reverse"
                                      : "forward",
                                  option: item.option || {},
                                });
                                setKoipyTab("form");
                              }}
                              className="btn-secondary rounded-lg px-2.5 py-1 text-xs"
                            >
                              {t("填入表单")}
                            </button>
                          </div>
                        ))}
                      </div>
                    )}
                  </div>
                ) : (
                  <form onSubmit={saveKoipy} className="space-y-4">
                    <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                      <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                        <span>{t("节点 ID")}</span>
                        <input
                          type="text"
                          required
                          disabled={Boolean(koipyEditId)}
                          value={koipyForm.id}
                          onChange={(e) =>
                            setKoipyForm((p) => ({ ...p, id: e.target.value }))
                          }
                          placeholder="hk-miaospeed"
                          className="field-input font-mono"
                        />
                      </label>
                      <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                        <span>{t("显示名称")}</span>
                        <input
                          type="text"
                          value={koipyForm.name}
                          onChange={(e) =>
                            setKoipyForm((p) => ({ ...p, name: e.target.value }))
                          }
                          placeholder={t("例如：香港 MiaoSpeed")}
                          className="field-input"
                        />
                      </label>
                    </div>

                    <div>
                      <span className="mb-1.5 block text-xs font-medium text-[var(--ink-2)]">
                        {t("连接模式")}
                      </span>
                      <div className="grid grid-cols-2 gap-2">
                        {(
                          [
                            ["forward", t("正向直连 (ws / wss)"), t("控制端主动连接 MiaoSpeed")],
                            ["reverse", t("反向回连 (msr-v1)"), t("复用 Shione 主端口，无需额外开端口")],
                          ] as const
                        ).map(([mode, title, desc]) => (
                          <button
                            key={mode}
                            type="button"
                            onClick={() =>
                              setKoipyForm((p) => ({ ...p, mode }))
                            }
                            className={`rounded-xl border p-3 text-left transition-colors ${
                              koipyForm.mode === mode
                                ? "border-[var(--brand)] bg-[var(--brand-soft)]"
                                : "border-[var(--line)]"
                            }`}
                          >
                            <div className="text-xs font-semibold text-[var(--ink)]">
                              {title}
                            </div>
                            <div className="mt-0.5 text-[11px] text-[var(--muted)]">
                              {desc}
                            </div>
                          </button>
                        ))}
                      </div>
                    </div>

                    <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                      {koipyForm.mode === "forward" ? (
                        <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                          <span>{t("节点地址 (host:port)")}</span>
                          <input
                            type="text"
                            required
                            value={koipyForm.address || ""}
                            onChange={(e) =>
                              setKoipyForm((p) => ({
                                ...p,
                                address: e.target.value,
                              }))
                            }
                            placeholder="1.2.3.4:8765"
                            className="field-input font-mono"
                          />
                        </label>
                      ) : (
                        <div className="rounded-xl bg-[var(--surface-2)]/70 p-3 text-xs text-[var(--muted)]">
                          <div>{t("反向挂载路径预览")}：</div>
                          <code className="mt-1 block break-all font-mono text-[var(--ink)]">
                            {(() => {
                              const idPart = koipyForm.id.trim() || "<id>";
                              const sub = (koipyForm.path || "")
                                .trim()
                                .replace(/^\/+|\/+$/g, "");
                              const prefix = `v1/compat/reverse/${idPart}`;
                              const cleanSub =
                                sub === prefix
                                  ? ""
                                  : sub.startsWith(prefix + "/")
                                    ? sub.slice(prefix.length + 1)
                                    : sub;
                              return cleanSub
                                ? `/v1/compat/reverse/${idPart}/${cleanSub}`
                                : `/v1/compat/reverse/${idPart}`;
                            })()}
                          </code>
                        </div>
                      )}

                      <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                        <span>
                          {koipyForm.mode === "forward"
                            ? t("WebSocket 路径")
                            : t("自定义子路径（可选）")}
                        </span>
                        <input
                          type="text"
                          value={koipyForm.path || ""}
                          onChange={(e) =>
                            setKoipyForm((p) => ({ ...p, path: e.target.value }))
                          }
                          placeholder={koipyForm.mode === "forward" ? "/" : "/ws"}
                          className="field-input font-mono"
                        />
                      </label>

                      <label className="space-y-1 text-xs font-medium text-[var(--ink-2)] sm:col-span-2">
                        <span>
                          {t("连接 Token")}
                          {koipyViewHint?.hasToken && (
                            <span className="ml-2 font-normal text-[var(--muted)]">
                              ({t("已配置")} {koipyViewHint.tokenHint} ·{" "}
                              {t("留空保持不变")})
                            </span>
                          )}
                        </span>
                        <input
                          type="password"
                          required={!koipyEditId}
                          value={koipyForm.token || ""}
                          onChange={(e) =>
                            setKoipyForm((p) => ({
                              ...p,
                              token: e.target.value,
                            }))
                          }
                          placeholder={
                            koipyEditId
                              ? t("留空则保留现有 Token")
                              : t("输入 MiaoSpeed 共享 Token")
                          }
                          className="field-input font-mono"
                        />
                      </label>
                    </div>

                    {koipyForm.mode === "forward" && (
                      <div className="flex flex-wrap gap-5">
                        <Toggle
                          checked={Boolean(koipyForm.tls)}
                          onChange={(v) =>
                            setKoipyForm((p) => ({ ...p, tls: v }))
                          }
                          label={t("启用 TLS (wss://)")}
                        />
                        {koipyForm.tls && (
                          <Toggle
                            checked={Boolean(koipyForm.skip_cert_verify)}
                            onChange={(v) =>
                              setKoipyForm((p) => ({
                                ...p,
                                skip_cert_verify: v,
                              }))
                            }
                            label={t("跳过证书校验")}
                          />
                        )}
                      </div>
                    )}

                    {/* Collapsible Advanced Koipy Options */}
                    <div className="rounded-xl border border-[var(--line)]">
                      <button
                        type="button"
                        onClick={() => setKoipyAdvOpen((v) => !v)}
                        className="flex w-full items-center justify-between px-3.5 py-2.5 text-xs font-medium text-[var(--ink-2)]"
                      >
                        <span>{t("高级选项（Build Token / API 版本 / 测速参数）")}</span>
                        {koipyAdvOpen ? (
                          <ChevronUp className="h-4 w-4" />
                        ) : (
                          <ChevronDown className="h-4 w-4" />
                        )}
                      </button>
                      {koipyAdvOpen && (
                        <div className="space-y-3 border-t border-[var(--line)] p-3.5">
                          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                              <span>
                                Build Token
                                {koipyViewHint?.hasBuildToken && (
                                  <span className="ml-1 font-normal text-[var(--muted)]">
                                    ({koipyViewHint.buildTokenHint})
                                  </span>
                                )}
                              </span>
                              <input
                                type="password"
                                value={koipyForm.build_token || ""}
                                onChange={(e) =>
                                  setKoipyForm((p) => ({
                                    ...p,
                                    build_token: e.target.value,
                                  }))
                                }
                                placeholder={t("可选，留空保持不变")}
                                className="field-input font-mono"
                              />
                            </label>
                            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                              <span>{t("API 版本 (0–3)")}</span>
                              <Select
                                ariaLabel={t("API 版本 (0–3)")}
                                value={koipyForm.api_version}
                                onChange={(v) =>
                                  setKoipyForm((p) => ({
                                    ...p,
                                    api_version: v,
                                    option: {
                                      ...(p.option || {}),
                                      ApiVersion: v,
                                    },
                                  }))
                                }
                                options={[
                                  { value: 0, label: "0" },
                                  { value: 1, label: "1" },
                                  { value: 2, label: `2 (${t("推荐")})` },
                                  { value: 3, label: "3" },
                                ]}
                              />
                            </label>
                            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                              <span>Download URL</span>
                              <input
                                type="text"
                                value={koipyForm.option?.DownloadURL || ""}
                                onChange={(e) =>
                                  setKoipyForm((p) => ({
                                    ...p,
                                    option: {
                                      ...(p.option || {}),
                                      DownloadURL: e.target.value,
                                    },
                                  }))
                                }
                                placeholder="https://speed.cloudflare.com/__down?bytes=..."
                                className="field-input text-xs"
                              />
                            </label>
                            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                              <span>Upload URL</span>
                              <input
                                type="text"
                                value={koipyForm.option?.UploadURL || ""}
                                onChange={(e) =>
                                  setKoipyForm((p) => ({
                                    ...p,
                                    option: {
                                      ...(p.option || {}),
                                      UploadURL: e.target.value,
                                    },
                                  }))
                                }
                                placeholder="https://speed.cloudflare.com/__up"
                                className="field-input text-xs"
                              />
                            </label>
                            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                              <span>{t("下载时长（秒）")}</span>
                              <input
                                type="number"
                                min={0}
                                value={koipyForm.option?.DownloadDuration || ""}
                                onChange={(e) =>
                                  setKoipyForm((p) => ({
                                    ...p,
                                    option: {
                                      ...(p.option || {}),
                                      DownloadDuration: Number(e.target.value) || 0,
                                    },
                                  }))
                                }
                                className="field-input tabular-nums"
                              />
                            </label>
                            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                              <span>{t("下载线程数")}</span>
                              <input
                                type="number"
                                min={0}
                                value={koipyForm.option?.DownloadThreading || ""}
                                onChange={(e) =>
                                  setKoipyForm((p) => ({
                                    ...p,
                                    option: {
                                      ...(p.option || {}),
                                      DownloadThreading:
                                        Number(e.target.value) || 0,
                                    },
                                  }))
                                }
                                className="field-input tabular-nums"
                              />
                            </label>
                          </div>
                          <Toggle
                            checked={Boolean(koipyForm.hidden)}
                            onChange={(v) =>
                              setKoipyForm((p) => ({ ...p, hidden: v }))
                            }
                            label={t("对普通成员隐藏此节点（仅管理员可见）")}
                          />
                        </div>
                      )}
                    </div>

                    <p className="text-[11px] text-[var(--muted)]">
                      {t("提示：Koipy 节点的测速时长与线程数由其自身配置决定，不受任务级带宽时长参数覆盖。")}
                    </p>

                    <div className="flex justify-end gap-2">
                      <button
                        type="button"
                        onClick={closeAddModal}
                        className="btn-secondary rounded-xl px-4 py-2 text-xs font-medium"
                      >
                        {t("取消")}
                      </button>
                      <button
                        type="submit"
                        disabled={koipySaving}
                        className="btn-primary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-semibold"
                      >
                        {koipySaving && (
                          <Loader2 className="h-3.5 w-3.5 animate-spin" />
                        )}
                        {t("保存并热生效")}
                      </button>
                    </div>
                  </form>
                )}
              </>
            )}
          </div>
        )}

        {/* Mode 3: Remote Worker / Local */}
        {addMode === "standard" && (
          <form onSubmit={saveStandardBackend} className="space-y-4">
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("节点 ID")}</span>
                <input
                  type="text"
                  required
                  value={stdId}
                  onChange={(e) => setStdId(e.target.value)}
                  placeholder="remote-jp-1"
                  className="field-input font-mono"
                />
              </label>
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("显示名称")}</span>
                <input
                  type="text"
                  value={stdName}
                  onChange={(e) => setStdName(e.target.value)}
                  placeholder={t("东京远端执行点")}
                  className="field-input"
                />
              </label>
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("节点类型")}</span>
                <Select
                  ariaLabel={t("节点类型")}
                  value={stdKind}
                  onChange={setStdKind}
                  options={[
                    { value: "remote", label: t("远端 Worker") },
                    { value: "local", label: t("本机执行器") },
                  ]}
                />
              </label>
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("最大并发节点数")}</span>
                <input
                  type="number"
                  min={1}
                  max={128}
                  value={stdConcurrency}
                  onChange={(e) => setStdConcurrency(Number(e.target.value))}
                  className="field-input tabular-nums"
                />
              </label>
              {stdKind === "remote" && (
                <>
                  <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                    <span>{t("Worker 地址")}</span>
                    <input
                      type="url"
                      required
                      value={stdAddress}
                      onChange={(e) => setStdAddress(e.target.value)}
                      placeholder="https://worker.example.com"
                      className="field-input font-mono"
                    />
                  </label>
                  <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                    <span>{t("认证 Token（可选）")}</span>
                    <input
                      type="password"
                      value={stdToken}
                      onChange={(e) => setStdToken(e.target.value)}
                      className="field-input font-mono"
                    />
                  </label>
                </>
              )}
            </div>
            <div className="space-y-2.5 border-t border-[var(--line)] pt-3">
              <div>
                <div className="text-xs font-semibold text-[var(--ink)]">
                  {t("单节点测速时长与线程覆盖（0 = 沿用全局设置）")}
                </div>
                <p className="mt-0.5 text-[11px] text-[var(--muted)]">
                  {t("留 0 则自动继承「检测能力 → 全局测速与任务上限」的设置。")}
                </p>
              </div>
              <div className="grid grid-cols-2 gap-2.5 sm:grid-cols-4">
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("默认下载时长(秒)")}</span>
                  <input
                    type="number"
                    min={0}
                    value={stdDefDlSec}
                    onChange={(e) => setStdDefDlSec(Number(e.target.value))}
                    className="field-input tabular-nums"
                  />
                </label>
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("最大下载时长(秒)")}</span>
                  <input
                    type="number"
                    min={0}
                    value={stdMaxDlSec}
                    onChange={(e) => setStdMaxDlSec(Number(e.target.value))}
                    className="field-input tabular-nums"
                  />
                </label>
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("默认上传时长(秒)")}</span>
                  <input
                    type="number"
                    min={0}
                    value={stdDefUlSec}
                    onChange={(e) => setStdDefUlSec(Number(e.target.value))}
                    className="field-input tabular-nums"
                  />
                </label>
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("最大上传时长(秒)")}</span>
                  <input
                    type="number"
                    min={0}
                    value={stdMaxUlSec}
                    onChange={(e) => setStdMaxUlSec(Number(e.target.value))}
                    className="field-input tabular-nums"
                  />
                </label>
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("默认下载线程")}</span>
                  <input
                    type="number"
                    min={0}
                    max={32}
                    value={stdDefDlThreads}
                    onChange={(e) => setStdDefDlThreads(Number(e.target.value))}
                    className="field-input tabular-nums"
                  />
                </label>
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("最大下载线程")}</span>
                  <input
                    type="number"
                    min={0}
                    max={32}
                    value={stdMaxDlThreads}
                    onChange={(e) => setStdMaxDlThreads(Number(e.target.value))}
                    className="field-input tabular-nums"
                  />
                </label>
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("默认上传线程")}</span>
                  <input
                    type="number"
                    min={0}
                    max={32}
                    value={stdDefUlThreads}
                    onChange={(e) => setStdDefUlThreads(Number(e.target.value))}
                    className="field-input tabular-nums"
                  />
                </label>
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("最大上传线程")}</span>
                  <input
                    type="number"
                    min={0}
                    max={32}
                    value={stdMaxUlThreads}
                    onChange={(e) => setStdMaxUlThreads(Number(e.target.value))}
                    className="field-input tabular-nums"
                  />
                </label>
              </div>
            </div>
            <div className="flex justify-end gap-2">
              <button
                type="button"
                onClick={closeAddModal}
                className="btn-secondary rounded-xl px-4 py-2 text-xs font-medium"
              >
                {t("取消")}
              </button>
              <button
                type="submit"
                disabled={stdSaving}
                className="btn-primary rounded-xl px-4 py-2 text-xs font-semibold"
              >
                {t("保存节点")}
              </button>
            </div>
          </form>
        )}
      </Modal>

      {/* Edit Standard (Local / Remote / Agent) Modal */}
      <Modal
        open={stdEditOpen}
        onClose={() => setStdEditOpen(false)}
        title={t("编辑执行节点")}
        subtitle={stdEditing?.name}
        size="lg"
        footer={
          <>
            <button
              type="button"
              onClick={() => setStdEditOpen(false)}
              className="btn-secondary rounded-xl px-4 py-2 text-sm font-medium"
            >
              {t("取消")}
            </button>
            <button
              type="submit"
              form="std-edit-form"
              disabled={stdSaving}
              className="btn-primary rounded-xl px-4 py-2 text-sm font-medium"
            >
              {t("保存修改")}
            </button>
          </>
        }
      >
        <form id="std-edit-form" onSubmit={saveStandardBackend} className="space-y-4">
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("显示名称")}</span>
              <input
                type="text"
                required
                value={stdName}
                onChange={(e) => setStdName(e.target.value)}
                className="field-input"
              />
            </label>
            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("最大并发节点数")}</span>
              <input
                type="number"
                min={1}
                max={128}
                value={stdConcurrency}
                onChange={(e) => setStdConcurrency(Number(e.target.value))}
                className="field-input tabular-nums"
              />
            </label>
            {stdKind === "remote" && (
              <>
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("Worker 地址")}</span>
                  <input
                    type="url"
                    required
                    value={stdAddress}
                    onChange={(e) => setStdAddress(e.target.value)}
                    className="field-input font-mono"
                  />
                </label>
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("认证 Token（留空保持不变）")}</span>
                  <input
                    type="password"
                    value={stdToken}
                    onChange={(e) => setStdToken(e.target.value)}
                    placeholder={
                      stdEditing?.has_token
                        ? stdEditing.token_hint || "••••"
                        : ""
                    }
                    className="field-input font-mono"
                  />
                </label>
              </>
            )}
          </div>

          <Toggle
            checked={stdHidden}
            onChange={setStdHidden}
            label={t("对普通成员隐藏此节点")}
          />

          <div className="space-y-2.5 border-t border-[var(--line)] pt-3">
            <div>
              <div className="text-xs font-semibold text-[var(--ink)]">
                {t("单节点测速时长与线程覆盖（0 = 沿用全局设置）")}
              </div>
              <p className="mt-0.5 text-[11px] text-[var(--muted)] tabular-nums">
                {t(
                  "当前全局参考：下载 {0}s/{1}T（上限 {2}s/{3}T）· 上传 {4}s/{5}T（上限 {6}s/{7}T）",
                  settings.speed?.default_download_seconds || 15,
                  settings.speed?.default_download_threads || 1,
                  settings.speed?.max_download_seconds || "∞",
                  settings.speed?.max_download_threads || "∞",
                  settings.speed?.default_upload_seconds || 15,
                  settings.speed?.default_upload_threads || 1,
                  settings.speed?.max_upload_seconds || "∞",
                  settings.speed?.max_upload_threads || "∞"
                )}
              </p>
            </div>
            <div className="grid grid-cols-2 gap-2.5 sm:grid-cols-4">
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("默认下载时长(秒)")}</span>
                <input
                  type="number"
                  min={0}
                  value={stdDefDlSec}
                  onChange={(e) => setStdDefDlSec(Number(e.target.value))}
                  className="field-input tabular-nums"
                />
              </label>
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("最大下载时长(秒)")}</span>
                <input
                  type="number"
                  min={0}
                  value={stdMaxDlSec}
                  onChange={(e) => setStdMaxDlSec(Number(e.target.value))}
                  className="field-input tabular-nums"
                />
              </label>
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("默认上传时长(秒)")}</span>
                <input
                  type="number"
                  min={0}
                  value={stdDefUlSec}
                  onChange={(e) => setStdDefUlSec(Number(e.target.value))}
                  className="field-input tabular-nums"
                />
              </label>
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("最大上传时长(秒)")}</span>
                <input
                  type="number"
                  min={0}
                  value={stdMaxUlSec}
                  onChange={(e) => setStdMaxUlSec(Number(e.target.value))}
                  className="field-input tabular-nums"
                />
              </label>
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("默认下载线程")}</span>
                <input
                  type="number"
                  min={0}
                  max={32}
                  value={stdDefDlThreads}
                  onChange={(e) => setStdDefDlThreads(Number(e.target.value))}
                  className="field-input tabular-nums"
                />
              </label>
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("最大下载线程")}</span>
                <input
                  type="number"
                  min={0}
                  max={32}
                  value={stdMaxDlThreads}
                  onChange={(e) => setStdMaxDlThreads(Number(e.target.value))}
                  className="field-input tabular-nums"
                />
              </label>
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("默认上传线程")}</span>
                <input
                  type="number"
                  min={0}
                  max={32}
                  value={stdDefUlThreads}
                  onChange={(e) => setStdDefUlThreads(Number(e.target.value))}
                  className="field-input tabular-nums"
                />
              </label>
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("最大上传线程")}</span>
                <input
                  type="number"
                  min={0}
                  max={32}
                  value={stdMaxUlThreads}
                  onChange={(e) => setStdMaxUlThreads(Number(e.target.value))}
                  className="field-input tabular-nums"
                />
              </label>
            </div>
          </div>

          {stdKind !== "remote" && (
            <div className="space-y-2 border-t border-[var(--line)] pt-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="text-xs font-semibold text-[var(--ink)]">
                  {t("专属检测目标（JSON，留空沿用全局目标）")}
                </span>
                <div className="flex flex-wrap gap-1.5">
                  {(settings.target_presets || []).map((p) => (
                    <button
                      key={p.id}
                      type="button"
                      onClick={() => applyTargetPresetToStd(p.id)}
                      className="btn-secondary rounded-lg px-2 py-1 text-[11px]"
                    >
                      + {p.name}
                    </button>
                  ))}
                </div>
              </div>
              <textarea
                rows={7}
                value={stdTargetsJson}
                onChange={(e) => setStdTargetsJson(e.target.value)}
                placeholder="[]"
                className="field-input font-mono text-xs"
              />
            </div>
          )}
        </form>
      </Modal>

      {/* Legacy Agent Migration Modal (Docker Compose Default) */}
      <Modal
        open={Boolean(migrateBackend?.migration)}
        onClose={() => setMigrateBackend(null)}
        title={t("迁移到轻量 shione-agent")}
        subtitle={
          migrateBackend
            ? t(
                "节点「{0}」当前运行主程序 Agent，迁移后可自动复用现有数据卷凭证，无需重新生成注册码。",
                migrateBackend.name
              )
            : ""
        }
        size="lg"
      >
        {migrateBackend?.migration && (
          <CommandTabsPanel
            commands={migrateBackend.migration}
            filename="compose.yaml"
            title={t("推荐使用 Docker Compose 无缝替换升级：")}
          />
        )}
      </Modal>
    </div>
  );
}
