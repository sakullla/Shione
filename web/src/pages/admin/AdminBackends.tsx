import { DiagnosticSettings } from "./DiagnosticSettings";
import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  Activity,
  AlertTriangle,
  ArrowUpCircle,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  ChevronUp,
  Copy,
  Edit3,
  Eye,
  EyeOff,
  Loader2,
  MoreHorizontal,
  Plus,
  Radar,
  RefreshCw,
  Server,
  Trash2,
} from "lucide-react";
import { t } from "@/i18n";
import { useToast } from "@/context/ToastContext";
import { api, apiDel, apiPost, apiPut } from "@/lib/api";
import {
  copyText,
  formatDateTime,
  statusLabel,
  statusTone,
} from "@/lib/format";
import { paginatePickerItems } from "@/lib/backendPicker";
import {
  AlertBanner,
  Badge,
  Card,
  DropdownMenu,
  type DropdownMenuItem,
  EmptyState,
  SearchInput,
  Select,
  Toggle,
} from "@/components/ui";
import {
  EMPTY_SPEED_LIMITS,
  normalizeSpeedLimits,
  SpeedLimitsFields,
} from "./backends/SpeedLimitsFields";
import {
  AddOrKoipyBackendModal,
  cloneKoipyOption,
  DEFAULT_KOIPY_SPEC,
  LegacyAgentMigrationModal,
  StandardBackendEditModal,
  type KoipyViewHint,
  type StandardBackendFormState,
} from "./backends/BackendModals";
import type {
  AdminBackendDetail,
  AgentEnrollment,
  AgentEnrollmentIssued,
  KoipySlaveSpec,
  SpeedLimits,
  SystemSettingsView,
  TargetSpec,
} from "@/types/api";

interface ProbeRecord {
  state?: string;
  latency_ms?: number;
  error?: string;
  at: number;
}

const DEFAULT_STD_FORM: StandardBackendFormState = {
  id: "",
  name: "",
  kind: "remote",
  address: "",
  base_url: "",
  token: "",
  clear_token: false,
  max_concurrent_nodes: 4,
  hidden: false,
  targetsJson: "",
  speed: { ...EMPTY_SPEED_LIMITS },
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
  const [probeResults, setProbeResults] = useState<Record<string, ProbeRecord>>(
    {}
  );
  const [busyId, setBusyId] = useState("");

  // Global task & speed execution settings (relocated from AdminTesting)
  const [limitsOpen, setLimitsOpen] = useState(false);
  const [diagnosticBackend, setDiagnosticBackend] = useState<AdminBackendDetail | null>(null);
  const [maxBackends, setMaxBackends] = useState(
    settings.task?.max_backends || 1
  );
  const [maxConcurrentTasks, setMaxConcurrentTasks] = useState(
    settings.task?.max_concurrent_tasks ?? 4
  );
  const [serializeBandwidth, setSerializeBandwidth] = useState(
    settings.task?.serialize_same_backend_bandwidth ?? true
  );
  const [submitRateLimit, setSubmitRateLimit] = useState(
    settings.task?.submit_rate_limit_per_minute ?? 10
  );
  const [groupSubmitRateLimit, setGroupSubmitRateLimit] = useState(
    settings.task?.group_submit_rate_limit_per_minute ?? 20
  );
  const [probeIntervalSec, setProbeIntervalSec] = useState(
    settings.task?.health_probe_interval_seconds ?? 60
  );
  const [probeFailureThreshold, setProbeFailureThreshold] = useState(
    settings.task?.health_probe_failure_threshold ?? 2
  );
  const [speedLimits, setSpeedLimits] = useState<SpeedLimits>(() =>
    normalizeSpeedLimits(settings.speed)
  );
  const [savingLimits, setSavingLimits] = useState(false);
  const [limitsSaveError, setLimitsSaveError] = useState("");

  const resetGlobalLimits = useCallback(() => {
    setMaxBackends(settings.task?.max_backends || 1);
    setMaxConcurrentTasks(settings.task?.max_concurrent_tasks ?? 4);
    setSerializeBandwidth(
      settings.task?.serialize_same_backend_bandwidth ?? true
    );
    setSubmitRateLimit(settings.task?.submit_rate_limit_per_minute ?? 10);
    setGroupSubmitRateLimit(
      settings.task?.group_submit_rate_limit_per_minute ?? 20
    );
    setProbeIntervalSec(settings.task?.health_probe_interval_seconds ?? 60);
    setProbeFailureThreshold(
      settings.task?.health_probe_failure_threshold ?? 2
    );
    setSpeedLimits(normalizeSpeedLimits(settings.speed));
    setLimitsSaveError("");
  }, [settings]);

  useEffect(() => {
    resetGlobalLimits();
  }, [resetGlobalLimits]);

  const limitsFieldErrors = useMemo(() => {
    const errs: Record<string, string> = {};
    const conc = Number(maxConcurrentTasks);
    if (!Number.isInteger(conc) || conc < 1 || conc > 32) {
      errs.maxConcurrentTasks = t("请输入 {0}–{1} 之间的整数", 1, 32);
    }
    const maxB = Number(maxBackends);
    if (!Number.isInteger(maxB) || maxB < 1 || maxB > 20) {
      errs.maxBackends = t("请输入 {0}–{1} 之间的整数", 1, 20);
    }
    const probeInt = Number(probeIntervalSec);
    if (
      !Number.isInteger(probeInt) ||
      probeInt < 0 ||
      (probeInt > 0 && (probeInt < 15 || probeInt > 3600))
    ) {
      errs.probeIntervalSec = t("正向后端巡检间隔需为 0（暂停）或 15–3600 秒。");
    }
    const threshold = Number(probeFailureThreshold);
    if (!Number.isInteger(threshold) || threshold < 1 || threshold > 5) {
      errs.probeFailureThreshold = t("请输入 {0}–{1} 之间的整数", 1, 5);
    }
    return errs;
  }, [
    maxConcurrentTasks,
    maxBackends,
    probeIntervalSec,
    probeFailureThreshold,
  ]);

  const hasLimitsFieldError = Object.keys(limitsFieldErrors).length > 0;

  const limitsDirty = useMemo(() => {
    const baseSpeed = normalizeSpeedLimits(settings.speed);
    const curSpeed = normalizeSpeedLimits(speedLimits);
    return (
      maxBackends !== (settings.task?.max_backends || 1) ||
      maxConcurrentTasks !== (settings.task?.max_concurrent_tasks ?? 4) ||
      serializeBandwidth !==
        (settings.task?.serialize_same_backend_bandwidth ?? true) ||
      submitRateLimit !==
        (settings.task?.submit_rate_limit_per_minute ?? 10) ||
      groupSubmitRateLimit !==
        (settings.task?.group_submit_rate_limit_per_minute ?? 20) ||
      probeIntervalSec !==
        (settings.task?.health_probe_interval_seconds ?? 60) ||
      probeFailureThreshold !==
        (settings.task?.health_probe_failure_threshold ?? 2) ||
      JSON.stringify(curSpeed) !== JSON.stringify(baseSpeed)
    );
  }, [
    settings,
    maxBackends,
    maxConcurrentTasks,
    serializeBandwidth,
    submitRateLimit,
    groupSubmitRateLimit,
    probeIntervalSec,
    probeFailureThreshold,
    speedLimits,
  ]);

  async function saveSpeedAndTask(e: React.FormEvent) {
    e.preventDefault();
    setLimitsSaveError("");
    if (hasLimitsFieldError) {
      const firstErr = Object.values(limitsFieldErrors)[0];
      setLimitsSaveError(firstErr);
      toast(firstErr, "error");
      return;
    }
    const probeInt = Math.max(0, Math.floor(Number(probeIntervalSec) || 0));
    setSavingLimits(true);
    try {
      await Promise.all([
        apiPut("/v1/admin/settings/task", {
          max_backends: Math.max(1, Math.floor(Number(maxBackends) || 1)),
          max_concurrent_tasks: Math.min(
            32,
            Math.max(1, Math.floor(Number(maxConcurrentTasks) || 4))
          ),
          serialize_same_backend_bandwidth: Boolean(serializeBandwidth),
          submit_rate_limit_per_minute: Math.min(
            10000,
            Math.max(0, Math.floor(Number(submitRateLimit) || 0))
          ),
          group_submit_rate_limit_per_minute: Math.min(
            10000,
            Math.max(0, Math.floor(Number(groupSubmitRateLimit) || 0))
          ),
          health_probe_interval_seconds: probeInt,
          health_probe_failure_threshold: Math.min(
            5,
            Math.max(1, Math.floor(Number(probeFailureThreshold) || 2))
          ),
        }),
        apiPut("/v1/admin/settings/speed", normalizeSpeedLimits(speedLimits)),
      ]);
      toast(t("全局调度、限流、巡检与测速参数已保存。"), "ok");
      await onReload();
    } catch (err) {
      const msg = err instanceof Error ? err.message : t("保存失败");
      setLimitsSaveError(msg);
      toast(msg, "error");
    } finally {
      setSavingLimits(false);
    }
  }

  // List search & filters
  const [search, setSearch] = useState("");
  const [kindFilter, setKindFilter] = useState<string>("all");
  const [stateFilter, setStateFilter] = useState<string>("all");
  const [hiddenFilter, setHiddenFilter] = useState<string>("all");
  const [listPage, setListPage] = useState(0);

  // Add Node Modal (3 modes: agent / koipy / standard)
  const [addOpen, setAddOpen] = useState(false);
  const [addMode, setAddMode] = useState<"agent" | "koipy" | "standard">(
    "agent"
  );

  // Agent onboarding state
  const [agentName, setAgentName] = useState("");
  const [agentTTL, setAgentTTL] = useState(24);
  const [agentCreating, setAgentCreating] = useState(false);
  const [issued, setIssued] = useState<AgentEnrollmentIssued | null>(null);
  const [issuedSaved, setIssuedSaved] = useState(false);

  // Migration modal for legacy agent
  const [migrateBackend, setMigrateBackend] =
    useState<AdminBackendDetail | null>(null);

  // Koipy form + YAML import state
  const [koipyEditId, setKoipyEditId] = useState<string | null>(null);
  const [koipyViewHint, setKoipyViewHint] = useState<KoipyViewHint | null>(null);
  const [koipyTab, setKoipyTab] = useState<"form" | "yaml">("form");
  const [koipyForm, setKoipyForm] = useState<KoipySlaveSpec>(DEFAULT_KOIPY_SPEC);
  const [koipyYaml, setKoipyYaml] = useState("");
  const parseVersion = useRef(0);
  const [koipyParsing, setKoipyParsing] = useState(false);
  const [koipyParsedList, setKoipyParsedList] = useState<KoipySlaveSpec[]>([]);
  const [koipySaving, setKoipySaving] = useState(false);
  const [koipySavedReverse, setKoipySavedReverse] =
    useState<AdminBackendDetail | null>(null);

  // Standard (Local / Remote / Agent edit) Modal
  const [stdEditOpen, setStdEditOpen] = useState(false);
  const [stdEditing, setStdEditing] = useState<AdminBackendDetail | null>(null);
  const [stdForm, setStdForm] =
    useState<StandardBackendFormState>(DEFAULT_STD_FORM);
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

  const stats = useMemo(() => {
    const online = backends.filter((b) => b.state === "online").length;
    const offline = backends.filter((b) => b.state !== "online").length;
    const hidden = backends.filter((b) => b.hidden).length;
    return { online, offline, hidden };
  }, [backends]);

  const filteredBackends = useMemo(() => {
    const terms = search
      .trim()
      .toLowerCase()
      .split(/\s+/)
      .filter(Boolean);
    return backends.filter((b) => {
      if (kindFilter !== "all" && b.kind !== kindFilter) return false;
      if (stateFilter === "online" && b.state !== "online") return false;
      if (stateFilter === "offline" && b.state === "online") return false;
      if (hiddenFilter === "visible" && b.hidden) return false;
      if (hiddenFilter === "hidden" && !b.hidden) return false;
      if (terms.length > 0) {
        const hay = [
          b.name,
          b.id,
          b.address,
          b.version,
          b.platform,
          b.kernel?.name,
          b.kernel?.version,
          b.koipy?.address,
          b.koipy?.reverse_url,
          b.koipy?.invoker,
          b.koipy?.proxy_hint,
          b.failure?.message,
        ]
          .filter(Boolean)
          .join(" ")
          .toLowerCase();
        if (!terms.every((term) => hay.includes(term))) return false;
      }
      return true;
    });
  }, [backends, search, kindFilter, stateFilter, hiddenFilter]);

  const pagedBackends = useMemo(
    () => paginatePickerItems(filteredBackends, listPage, 24),
    [filteredBackends, listPage]
  );

  useEffect(() => {
    setListPage(0);
  }, [search, kindFilter, stateFilter, hiddenFilter]);

  const hasActiveFilter =
    Boolean(search.trim()) ||
    kindFilter !== "all" ||
    stateFilter !== "all" ||
    hiddenFilter !== "all";

  async function probeBackend(b: AdminBackendDetail) {
    setProbingId(b.id);
    try {
      const res = await apiPost<{
        state: string;
        latency_ms: number;
        error?: string;
      }>(`/v1/admin/backends/${encodeURIComponent(b.id)}/probe`);
      setProbeResults((prev) => ({
        ...prev,
        [b.id]: {
          state: res.state,
          latency_ms: res.latency_ms,
          error: res.error,
          at: Date.now(),
        },
      }));
      if (res.error) {
        toast(t("探活失败：{0}", res.error), "warn");
      } else {
        toast(t("节点在线（延迟 {0} ms）。", res.latency_ms || 0), "ok");
      }
      await onReload();
    } catch (e) {
      const msg = e instanceof Error ? e.message : t("探活失败");
      setProbeResults((prev) => ({
        ...prev,
        [b.id]: { error: msg, at: Date.now() },
      }));
      toast(msg, "error");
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
          invoker: b.koipy.invoker || "",
          speed_files: b.koipy.speed_files ? [...b.koipy.speed_files] : [],
          pool_size: b.koipy.pool_size || 0,
          tls: Boolean(b.koipy.tls),
          skip_cert_verify: Boolean(b.koipy.skip_cert_verify),
          mtls: Boolean(b.koipy.mtls),
          api_version: b.koipy.api_version,
          option: cloneKoipyOption(b.koipy.option),
          max_concurrent_nodes: b.max_concurrent_nodes || 0,
          hidden: !b.hidden,
        });
      } else {
        // Omit SpeedLimits fields so backend keeps existing speed settings;
        // explicitly preserve targets and base_url.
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
      toast(
        !b.hidden ? t("已隐藏该测速后端。") : t("已恢复显示该测速后端。"),
        "ok"
      );
      await onReload();
    } catch (e) {
      toast(e instanceof Error ? e.message : t("更新失败"), "error");
    } finally {
      setBusyId("");
    }
  }

  async function deleteBackend(b: AdminBackendDetail) {
    const ok = await confirm({
      title: t("删除测速后端「{0}」", b.name),
      message: t(
        "删除后该后端将立即停止接收任务，正在运行的任务会同步结算。确定删除？"
      ),
      confirmText: t("确认删除"),
      danger: true,
    });
    if (!ok) return;
    setBusyId(b.id);
    try {
      await apiDel(`/v1/admin/backends/${encodeURIComponent(b.id)}`);
      toast(t("已删除测速后端。"), "ok");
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
      toast(
        err instanceof Error ? err.message : t("生成接入命令失败"),
        "error"
      );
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
    clearKoipyImport();
    setIssued(null);
    setKoipyEditId(null);
    setKoipyViewHint(null);
    setKoipySavedReverse(null);
  }

  function clearKoipyImport() {
    parseVersion.current++;
    setKoipyParsing(false);
    setKoipyYaml("");
    setKoipyParsedList([]);
    setKoipyForm({ ...DEFAULT_KOIPY_SPEC, option: {} });
  }

  async function parseKoipyYaml() {
    if (!koipyYaml.trim()) {
      toast(t("请先粘贴配置或链接。"), "warn");
      return;
    }
    const version = ++parseVersion.current;
    setKoipyParsing(true);
    try {
      const res = await apiPost<{ slaves: KoipySlaveSpec[] }>(
        "/v1/admin/backends/koipy/parse",
        { yaml: koipyYaml }
      );
      if (version !== parseVersion.current) return;
      const list = res.slaves || [];
      setKoipyParsedList(list.length > 1 ? list : []);
      setKoipyYaml("");
      if (list.length === 1) {
        setKoipyForm({
          ...DEFAULT_KOIPY_SPEC,
          ...list[0],
          mode: list[0].mode === "reverse" ? "reverse" : "forward",
          speed_files: list[0].speed_files ? [...list[0].speed_files] : [],
          option: cloneKoipyOption(list[0].option),
        });
        setKoipyTab("form");
        toast(t("已填入表单，请核对地址和 TLS 设置。"), "ok");
      } else if (list.length > 1) {
        toast(t("已解析 {0} 条 Koipy 节点，请选择导入。", list.length), "ok");
      } else {
        toast(t("未在 YAML 中识别到有效节点。"), "warn");
      }
    } catch (e) {
      if (version !== parseVersion.current) return;
      toast(e instanceof Error ? e.message : t("YAML 解析失败"), "error");
    } finally {
      if (version === parseVersion.current) setKoipyParsing(false);
    }
  }

  async function saveKoipy(e: React.FormEvent) {
    e.preventDefault();
    setKoipySaving(true);
    try {
      const isForward = koipyForm.mode === "forward";
      const speed = normalizeSpeedLimits(koipyForm);
      const payload: KoipySlaveSpec = {
        ...koipyForm,
        id: koipyForm.id.trim(),
        name: koipyForm.name.trim() || koipyForm.id.trim(),
        address: isForward ? (koipyForm.address || "").trim() : "",
        path: (koipyForm.path || "/").trim() || "/",
        token: (koipyForm.token || "").trim(),
        clear_token: false,
        build_token: koipyForm.clear_build_token
          ? ""
          : (koipyForm.build_token || "").trim(),
        clear_build_token: Boolean(koipyForm.clear_build_token),
        invoker: (koipyForm.invoker || "").trim(),
        proxy:
          isForward && !koipyForm.clear_proxy
            ? (koipyForm.proxy || "").trim()
            : "",
        clear_proxy: isForward && Boolean(koipyForm.clear_proxy),
        speed_files: (koipyForm.speed_files || [])
          .map((u) => u.trim())
          .filter(Boolean),
        pool_size: !isForward
          ? Math.max(0, Math.min(16, Number(koipyForm.pool_size) || 0))
          : 0,
        tls: isForward && Boolean(koipyForm.tls),
        skip_cert_verify:
          isForward && Boolean(koipyForm.tls) && Boolean(koipyForm.skip_cert_verify),
        mtls: isForward && Boolean(koipyForm.tls) && Boolean(koipyForm.mtls),
        ca_pem:
          isForward && Boolean(koipyForm.tls) && !koipyForm.clear_ca
            ? (koipyForm.ca_pem || "").trim()
            : "",
        clear_ca: isForward && Boolean(koipyForm.clear_ca),
        cert_pem:
          isForward && Boolean(koipyForm.tls) && !koipyForm.clear_client_cert
            ? (koipyForm.cert_pem || "").trim()
            : "",
        clear_client_cert: isForward && Boolean(koipyForm.clear_client_cert),
        key_pem:
          isForward && Boolean(koipyForm.tls) && !koipyForm.clear_client_key
            ? (koipyForm.key_pem || "").trim()
            : "",
        clear_client_key: isForward && Boolean(koipyForm.clear_client_key),
        max_concurrent_nodes: Math.max(
          0,
          Number(koipyForm.max_concurrent_nodes) || 0
        ),
        ...speed,
        option: cloneKoipyOption(koipyForm.option),
        create_only: !koipyEditId,
      };
      const saved = koipyEditId
        ? await apiPut<AdminBackendDetail>(
            `/v1/admin/backends/koipy/${encodeURIComponent(koipyEditId)}`,
            payload
          )
        : await apiPost<AdminBackendDetail>("/v1/admin/backends/koipy", payload);
      await onReload();
      toast(t("Koipy 节点「{0}」已保存并热生效。", saved.name), "ok");
      if (saved.koipy?.mode === "reverse" && saved.koipy?.reverse_url) {
        setKoipySavedReverse(saved);
      } else {
        setAddOpen(false);
        clearKoipyImport();
        setKoipyEditId(null);
        setKoipyViewHint(null);
      }
    } catch (err) {
      toast(
        err instanceof Error ? err.message : t("保存 Koipy 节点失败"),
        "error"
      );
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
        hasProxy: Boolean(b.koipy?.has_proxy),
        proxyHint: b.koipy?.proxy_hint,
        hasCA: Boolean(b.koipy?.has_ca),
        hasClientCert: Boolean(b.koipy?.has_client_cert),
        hasClientKey: Boolean(b.koipy?.has_client_key),
        version: b.version,
        connected: Boolean(b.koipy?.connected),
        controlConnected: Boolean(b.koipy?.control_connected),
        activeSessions: b.koipy?.active_sessions,
      });
      setKoipyForm({
        ...DEFAULT_KOIPY_SPEC,
        id: b.id,
        name: b.name,
        mode: b.koipy?.mode === "reverse" ? "reverse" : "forward",
        address: b.koipy?.address || "",
        path: b.koipy?.path || "/",
        token: "",
        clear_token: false,
        build_token: "",
        clear_build_token: false,
        invoker: b.koipy?.invoker || "",
        proxy: "",
        clear_proxy: false,
        speed_files: b.koipy?.speed_files ? [...b.koipy.speed_files] : [],
        pool_size: b.koipy?.pool_size || 0,
        tls: Boolean(b.koipy?.tls),
        skip_cert_verify: Boolean(b.koipy?.skip_cert_verify),
        mtls: Boolean(b.koipy?.mtls),
        ca_pem: "",
        clear_ca: false,
        cert_pem: "",
        clear_client_cert: false,
        key_pem: "",
        clear_client_key: false,
        api_version: b.koipy?.api_version ?? 2,
        option: cloneKoipyOption(b.koipy?.option),
        hidden: Boolean(b.hidden),
        max_concurrent_nodes: b.max_concurrent_nodes || 0,
        ...normalizeSpeedLimits(b),
      });
      setKoipyTab("form");
      setKoipySavedReverse(null);
      setAddMode("koipy");
      setAddOpen(true);
      return;
    }

    setStdEditing(b);
    setStdForm({
      id: b.id,
      name: b.name,
      kind:
        b.kind === "local" ? "local" : b.kind === "agent" ? "agent" : "remote",
      address: b.address || b.base_url || "",
      base_url: b.base_url || "",
      token: "",
      clear_token: false,
      max_concurrent_nodes: b.max_concurrent_nodes || 4,
      hidden: Boolean(b.hidden),
      targetsJson:
        (b.targets || []).length > 0 ? JSON.stringify(b.targets, null, 2) : "",
      speed: normalizeSpeedLimits(b),
    });
    setStdEditOpen(true);
  }

  function applyTargetPresetToStd(presetId: string) {
    const preset = settings.target_presets?.find((p) => p.id === presetId);
    if (!preset) return;
    let cur: TargetSpec[] = [];
    if (stdForm.targetsJson.trim()) {
      try {
        cur = JSON.parse(stdForm.targetsJson);
      } catch {
        cur = [];
      }
    }
    const seen = new Set(
      cur.map((x) => `${x.purpose}|${x.service || ""}|${x.url}`)
    );
    const merged = [...cur];
    for (const item of preset.targets) {
      const k = `${item.purpose}|${item.service || ""}|${item.url}`;
      if (!seen.has(k)) {
        seen.add(k);
        merged.push(item);
      }
    }
    setStdForm((p) => ({
      ...p,
      targetsJson: JSON.stringify(merged, null, 2),
    }));
  }

  async function saveStandardBackend(e: React.FormEvent) {
    e.preventDefault();
    let parsedTargets: TargetSpec[] = [];
    if (stdForm.kind === "remote") {
      parsedTargets = stdEditing?.targets || [];
    } else if (stdForm.targetsJson.trim()) {
      try {
        const parsed = JSON.parse(stdForm.targetsJson);
        if (!Array.isArray(parsed)) {
          throw new Error(t("目标配置必须是 JSON 数组"));
        }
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
      const speed = normalizeSpeedLimits(stdForm.speed);
      await apiPost("/v1/admin/backends", {
        id: stdForm.id.trim(),
        name: stdForm.name.trim() || stdForm.id.trim(),
        kind: stdForm.kind,
        state: stdEditing
          ? stdEditing.state
          : stdForm.kind === "local"
            ? "online"
            : "unknown",
        address: stdForm.kind === "remote" ? stdForm.address.trim() : "",
        base_url: stdForm.base_url || stdEditing?.base_url || "",
        token: stdForm.clear_token
          ? ""
          : stdForm.token.trim() || undefined,
        clear_token: stdForm.clear_token || undefined,
        max_concurrent_nodes: Math.max(
          1,
          Number(stdForm.max_concurrent_nodes) || 1
        ),
        hidden: stdForm.hidden,
        targets: parsedTargets,
        ...speed,
      });
      setStdEditOpen(false);
      setAddOpen(false);
      clearKoipyImport();
      toast(t("测速后端已保存。"), "ok");
      await onReload();
    } catch (err) {
      toast(
        err instanceof Error ? err.message : t("保存测速后端失败"),
        "error"
      );
    } finally {
      setStdSaving(false);
    }
  }

  function kindLabel(b: AdminBackendDetail): string {
    if (b.kind === "agent") return t("反向 Agent");
    if (b.kind === "miaospeed") {
      return b.koipy?.mode === "reverse" ? t("Koipy 反向") : t("Koipy 正向");
    }
    if (b.kind === "local") return t("本机执行器");
    return t("远端 Worker");
  }

  function openAddModal() {
    setAddMode("agent");
    setIssued(null);
    setIssuedSaved(false);
    setAgentName("");
    setStdEditing(null);
    setStdForm({ ...DEFAULT_STD_FORM, speed: { ...EMPTY_SPEED_LIMITS } });
    setKoipyEditId(null);
    setKoipyViewHint(null);
    setKoipyForm({ ...DEFAULT_KOIPY_SPEC, option: {} });
    setKoipyParsedList([]);
    setKoipySavedReverse(null);
    setKoipyTab("form");
    setAddOpen(true);
  }

  return (
    <div className="space-y-4">
      {/* Quiet Inline Fleet Summary */}
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 px-0.5 text-xs text-[var(--muted)] tabular-nums">
        <span className="inline-flex items-center gap-1.5">
          <span
            aria-hidden="true"
            className={`h-2 w-2 rounded-full ${
              stats.online > 0 ? "bg-[var(--ok)]" : "bg-[var(--warn)]"
            }`}
          />
          <span>{t("在线后端")}</span>
          <span className="font-semibold text-[var(--ink)]">{stats.online}</span>
        </span>
        <span aria-hidden="true" className="text-[var(--line-strong)]">·</span>
        <span className="inline-flex items-center gap-1.5">
          {stats.offline > 0 && (
            <span
              aria-hidden="true"
              className="h-2 w-2 rounded-full bg-[var(--bad)]"
            />
          )}
          <span>{t("离线 / 异常")}</span>
          <span
            className={`font-semibold ${
              stats.offline > 0 ? "text-[var(--bad)]" : "text-[var(--ink)]"
            }`}
          >
            {stats.offline}
          </span>
        </span>
        <span aria-hidden="true" className="text-[var(--line-strong)]">·</span>
        <span className="inline-flex items-center gap-1.5">
          <span>{t("隐藏后端")}</span>
          <span className="font-semibold text-[var(--ink)]">{stats.hidden}</span>
        </span>
        {enrollments.length > 0 && (
          <>
            <span aria-hidden="true" className="text-[var(--line-strong)]">·</span>
            <span className="inline-flex items-center gap-1.5">
              <span
                aria-hidden="true"
                className="h-2 w-2 rounded-full bg-[var(--info)]"
              />
              <span>{t("待接入注册码")}</span>
              <span className="font-semibold text-[var(--ink)]">
                {enrollments.length}
              </span>
            </span>
          </>
        )}
      </div>

      {/* Global Execution & Speed Limits */}
      <section className="card-surface overflow-hidden rounded-xl">
        <button
          type="button"
          onClick={() => setLimitsOpen((v) => !v)}
          aria-expanded={limitsOpen}
          className="flex w-full flex-wrap items-center justify-between gap-3 px-5 py-3.5 text-left transition-colors hover:bg-[var(--surface-2)]/35 sm:px-6"
        >
          <div className="min-w-0 space-y-0.5">
            <div className="flex flex-wrap items-center gap-2 text-sm font-semibold text-[var(--ink)]">
              <span>{t("全局执行与测速参数")}</span>
              {limitsDirty && <Badge tone="warn">{t("未保存变更")}</Badge>}
            </div>
            <div className="flex flex-wrap items-center gap-x-2.5 gap-y-0.5 text-xs text-[var(--muted)] tabular-nums">
              <span>{t("并发上限 {0}", maxConcurrentTasks)}</span>
              <span>· {t("单次最多 {0} 个测速后端", maxBackends)}</span>
              <span>
                ·{" "}
                {probeIntervalSec > 0
                  ? t("巡检 {0}s", probeIntervalSec)
                  : t("巡检已暂停")}
              </span>
            </div>
          </div>
          <span className="inline-flex shrink-0 items-center gap-1 text-xs font-medium text-[var(--brand-ink)]">
            {limitsOpen ? t("收起") : t("展开调整")}
            {limitsOpen ? (
              <ChevronUp className="h-3.5 w-3.5" />
            ) : (
              <ChevronDown className="h-3.5 w-3.5" />
            )}
          </span>
        </button>

        {limitsOpen && (
          <form
            onSubmit={saveSpeedAndTask}
            noValidate
            className="space-y-4 border-t border-[var(--line)] bg-[var(--surface-2)]/20 p-5 sm:p-6"
          >
            <div className="space-y-4">
              <div className="grid grid-cols-1 gap-3.5 sm:grid-cols-2 lg:grid-cols-3">
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("全局并发任务上限 (1–32)")}</span>
                  <input
                    type="number"
                    min={1}
                    max={32}
                    aria-invalid={Boolean(limitsFieldErrors.maxConcurrentTasks)}
                    value={maxConcurrentTasks}
                    onChange={(e) => {
                      setMaxConcurrentTasks(Number(e.target.value));
                      if (limitsSaveError) setLimitsSaveError("");
                    }}
                    className="field-input tabular-nums"
                  />
                  {limitsFieldErrors.maxConcurrentTasks && (
                    <span className="block text-[11px] font-normal text-[var(--bad)]">
                      {limitsFieldErrors.maxConcurrentTasks}
                    </span>
                  )}
                </label>
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("单次最多选测速后端数")}</span>
                  <input
                    type="number"
                    min={1}
                    max={20}
                    aria-invalid={Boolean(limitsFieldErrors.maxBackends)}
                    value={maxBackends}
                    onChange={(e) => {
                      setMaxBackends(Number(e.target.value));
                      if (limitsSaveError) setLimitsSaveError("");
                    }}
                    className="field-input tabular-nums"
                  />
                  {limitsFieldErrors.maxBackends && (
                    <span className="block text-[11px] font-normal text-[var(--bad)]">
                      {limitsFieldErrors.maxBackends}
                    </span>
                  )}
                </label>
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("用户每分钟提交上限 (0=不限)")}</span>
                  <input
                    type="number"
                    min={0}
                    max={10000}
                    value={submitRateLimit}
                    onChange={(e) => setSubmitRateLimit(Number(e.target.value))}
                    className="field-input tabular-nums"
                  />
                </label>
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("群每分钟提交上限 (0=不限)")}</span>
                  <input
                    type="number"
                    min={0}
                    max={10000}
                    value={groupSubmitRateLimit}
                    onChange={(e) =>
                      setGroupSubmitRateLimit(Number(e.target.value))
                    }
                    className="field-input tabular-nums"
                  />
                </label>
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("正向后端巡检间隔秒数 (0=暂停, 15–3600)")}</span>
                  <input
                    type="number"
                    min={0}
                    max={3600}
                    aria-invalid={Boolean(limitsFieldErrors.probeIntervalSec)}
                    value={probeIntervalSec}
                    onChange={(e) => {
                      setProbeIntervalSec(Number(e.target.value));
                      if (limitsSaveError) setLimitsSaveError("");
                    }}
                    className="field-input tabular-nums"
                  />
                  {limitsFieldErrors.probeIntervalSec && (
                    <span className="block text-[11px] font-normal text-[var(--bad)]">
                      {limitsFieldErrors.probeIntervalSec}
                    </span>
                  )}
                </label>
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("巡检连续失败离线阈值 (1–5)")}</span>
                  <input
                    type="number"
                    min={1}
                    max={5}
                    aria-invalid={Boolean(
                      limitsFieldErrors.probeFailureThreshold
                    )}
                    value={probeFailureThreshold}
                    onChange={(e) => {
                      setProbeFailureThreshold(Number(e.target.value));
                      if (limitsSaveError) setLimitsSaveError("");
                    }}
                    className="field-input tabular-nums"
                  />
                  {limitsFieldErrors.probeFailureThreshold && (
                    <span className="block text-[11px] font-normal text-[var(--bad)]">
                      {limitsFieldErrors.probeFailureThreshold}
                    </span>
                  )}
                </label>
              </div>

              <div className="border-t border-[var(--line)] pt-3.5">
                <Toggle
                  checked={serializeBandwidth}
                  onChange={setSerializeBandwidth}
                  label={t("同后端带宽测速串行保护")}
                  description={t(
                    "开启后，指向同一后端的下载/上传带宽测速任务自动串行排队，避免争抢带宽导致结果失真。"
                  )}
                />
              </div>

              <div className="border-t border-[var(--line)] pt-4">
                <SpeedLimitsFields
                  value={speedLimits}
                  onChange={setSpeedLimits}
                  title={t("测速参数")}
                  subtitle={t(
                    "时长设为 0 表示引擎默认（15 秒）或不设上限；线程设为 0 表示默认 1 线程或不设上限（硬上限 32）。"
                  )}
                  showThreadPresets
                />
              </div>
            </div>

            {limitsSaveError && (
              <AlertBanner tone="bad">{limitsSaveError}</AlertBanner>
            )}

            <div className="flex flex-wrap items-center justify-between gap-2.5 border-t border-[var(--line)] pt-4">
              <span className="text-xs text-[var(--muted)]">
                {limitsDirty ? t("有未保存的修改") : t("配置已同步")}
              </span>
              <div className="flex items-center gap-2">
                {limitsDirty && (
                  <button
                    type="button"
                    disabled={savingLimits}
                    onClick={resetGlobalLimits}
                    className="btn-secondary rounded-lg px-3.5 py-1.5 text-xs font-medium"
                  >
                    {t("放弃更改")}
                  </button>
                )}
                <button
                  type="submit"
                  disabled={savingLimits || !limitsDirty || hasLimitsFieldError}
                  className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-1.5 text-xs font-semibold"
                >
                  {savingLimits && (
                    <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  )}
                  {t("保存全局参数")}
                </button>
              </div>
            </div>
          </form>
        )}
      </section>

      <Card
        title={t("测速后端列表")}
        subtitle={t(
          "统一管理反向 Agent、Koipy（MiaoSpeed）正向/反向后端、远端 Worker 与本机执行器。"
        )}
        actions={
          <>
            <button
              type="button"
              onClick={() => Promise.all([onReload(), loadEnrollments()])}
              className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium"
            >
              <RefreshCw className="h-3.5 w-3.5" />
              {t("刷新")}
            </button>
            <button
              type="button"
              onClick={openAddModal}
              className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-3.5 py-1.5 text-xs font-semibold"
            >
              <Plus className="h-4 w-4" />
              {t("添加测速后端")}
            </button>
          </>
        }
        noPadding
      >
        {/* Filter & Search Toolbar */}
        {backends.length > 0 && (
          <div className="flex flex-col gap-2.5 border-b border-[var(--line)] bg-[var(--surface-2)]/30 px-5 py-3.5 sm:flex-row sm:flex-wrap sm:items-center sm:px-6">
            <SearchInput
              value={search}
              onChange={setSearch}
              size="sm"
              placeholder={t("搜索节点名称、ID、地址或内核…")}
              containerClassName="min-w-0 flex-1 sm:min-w-[200px]"
            />
            <div className="flex flex-wrap items-center gap-2">
              <Select
                ariaLabel={t("按类型筛选")}
                value={kindFilter}
                onChange={setKindFilter}
                minMenuWidth={140}
                className="w-auto min-w-[116px] py-1.5 text-xs"
                options={[
                  { value: "all", label: t("全部类型") },
                  { value: "agent", label: t("反向 Agent") },
                  { value: "miaospeed", label: "Koipy" },
                  { value: "remote", label: t("远端 Worker") },
                  { value: "local", label: t("本机执行器") },
                ]}
              />
              <Select
                ariaLabel={t("按状态筛选")}
                value={stateFilter}
                onChange={setStateFilter}
                minMenuWidth={128}
                className="w-auto min-w-[104px] py-1.5 text-xs"
                options={[
                  { value: "all", label: t("全部状态") },
                  { value: "online", label: t("仅在线") },
                  { value: "offline", label: t("仅离线/异常") },
                ]}
              />
              <Select
                ariaLabel={t("按可见性筛选")}
                value={hiddenFilter}
                onChange={setHiddenFilter}
                minMenuWidth={128}
                className="w-auto min-w-[104px] py-1.5 text-xs"
                options={[
                  { value: "all", label: t("全部可见性") },
                  { value: "visible", label: t("仅公开") },
                  { value: "hidden", label: t("仅已隐藏") },
                ]}
              />
              {hasActiveFilter && (
                <button
                  type="button"
                  onClick={() => {
                    setSearch("");
                    setKindFilter("all");
                    setStateFilter("all");
                    setHiddenFilter("all");
                  }}
                  className="btn-ghost rounded-lg px-2 py-1 text-xs text-[var(--muted)] hover:text-[var(--ink)]"
                >
                  {t("重置")}
                </button>
              )}
            </div>
          </div>
        )}

        {backends.length === 0 ? (
          <div className="p-6">
            <EmptyState
              icon={<Server className="h-5 w-5" />}
              title={t("暂无测速后端")}
              description={t(
                "点击右上角「添加测速后端」，推荐使用 Docker Compose 一键接入轻量 shione-agent，或热接入 Koipy 后端。"
              )}
            />
          </div>
        ) : filteredBackends.length === 0 ? (
          <div className="p-6 text-center text-xs text-[var(--muted)]">
            {t("没有符合筛选条件的测速后端。")}
          </div>
        ) : (
          <>
            <div className="divide-y divide-[var(--line)]">
              {pagedBackends.items.map((b) => {
              const probe = probeResults[b.id];
              const diag = b.diagnostic_summary;
              const diagSpec =
                diag?.enabled && diag.family && diag.protocol
                  ? `IPv${diag.family} ${diag.protocol.toUpperCase()}${
                      diag.protocol !== "icmp" && diag.port ? `:${diag.port}` : ""
                    }`
                  : "";
              const kernelLabel =
                b.kernel && (b.kernel.name || b.kernel.version)
                  ? [b.kernel.name, b.kernel.version].filter(Boolean).join(" ")
                  : "";
              const failureText = b.failure?.message || b.failure?.detail || "";

              // Cap to <=2 semantic indicators per row: status dot + at most 1 actionable badge
              type RowSignalKey =
                | "probe_err"
                | "failures"
                | "state"
                | "wait_reverse"
                | "targets_missing"
                | "legacy"
                | "hidden"
                | "readonly"
                | null;
              let primarySignal: {
                key: RowSignalKey;
                tone: "ok" | "warn" | "bad" | "info" | "brand" | "neutral";
                label: string;
              } | null = null;
              if (probe?.error) {
                primarySignal = { key: "probe_err", tone: "bad", label: t("探活异常") };
              } else if ((b.consecutive_failures || 0) > 0) {
                primarySignal = {
                  key: "failures",
                  tone: "warn",
                  label: t("连续失败 {0} 次", b.consecutive_failures || 0),
                };
              } else if (b.state !== "online") {
                primarySignal = {
                  key: "state",
                  tone: statusTone(b.state),
                  label: statusLabel(b.state),
                };
              } else if (b.koipy?.mode === "reverse" && !b.koipy.connected) {
                primarySignal = {
                  key: "wait_reverse",
                  tone: "warn",
                  label: t("等待回连"),
                };
              } else if (b.targets_missing) {
                primarySignal = {
                  key: "targets_missing",
                  tone: "warn",
                  label: t("未配置检测目标"),
                };
              } else if (b.legacy_agent) {
                primarySignal = {
                  key: "legacy",
                  tone: "warn",
                  label: t("建议迁移"),
                };
              } else if (b.hidden) {
                primarySignal = {
                  key: "hidden",
                  tone: "neutral",
                  label: t("已隐藏"),
                };
              } else if (b.koipy?.source === "config") {
                primarySignal = {
                  key: "readonly",
                  tone: "warn",
                  label: t("配置文件只读"),
                };
              }

              const latencyMs =
                probe && !probe.error
                  ? probe.latency_ms ?? 0
                  : b.probe_latency_ms && b.probe_latency_ms > 0
                    ? b.probe_latency_ms
                    : null;
              const latencyToneClass =
                latencyMs === null
                  ? ""
                  : latencyMs <= 300
                    ? "text-[var(--ok)]"
                    : latencyMs <= 800
                      ? "text-[var(--warn)]"
                      : "text-[var(--bad)]";

              const metaParts: React.ReactNode[] = [kindLabel(b)];
              if (b.hidden && primarySignal?.key !== "hidden") {
                metaParts.push(t("已隐藏"));
              }
              if (b.koipy?.source === "config" && primarySignal?.key !== "readonly") {
                metaParts.push(t("配置文件只读"));
              }
              if (b.targets_missing && primarySignal?.key !== "targets_missing") {
                metaParts.push(t("未配置检测目标"));
              }
              if (b.legacy_agent && primarySignal?.key !== "legacy") {
                metaParts.push(t("建议迁移"));
              }
              if (b.koipy?.mode === "reverse" && b.koipy.connected) {
                metaParts.push(
                  t("已回连 · {0} 会话", b.koipy.active_sessions ?? 0)
                );
                if (b.koipy.control_connected) {
                  metaParts.push(t("控制链"));
                }
              }
              if (kernelLabel) {
                metaParts.push(
                  <span key="kernel" className="font-mono text-[var(--ink-2)]">
                    {kernelLabel}
                  </span>
                );
              }
              if (b.version) {
                metaParts.push(
                  b.kind === "miaospeed"
                    ? `MiaoSpeed ${b.version}`
                    : `${t("版本")} ${b.version}${b.platform ? ` (${b.platform})` : ""}`
                );
              }
              if (b.agent_build) {
                metaParts.push(b.agent_build);
              }
              if (b.address) {
                metaParts.push(
                  <span key="addr" className="break-all font-mono">
                    {b.address}
                  </span>
                );
              }
              metaParts.push(`${t("并发上限")} ${b.max_concurrent_nodes || 1}`);
              if (
                (b.default_download_threads || 0) > 0 ||
                (b.max_download_threads || 0) > 0 ||
                (b.default_upload_threads || 0) > 0 ||
                (b.max_upload_threads || 0) > 0
              ) {
                metaParts.push(
                  `${t("线程覆盖")} ${t("下")} ${b.default_download_threads || "—"}/${
                    b.max_download_threads || "∞"
                  } / ${t("上")} ${b.default_upload_threads || "—"}/${
                    b.max_upload_threads || "∞"
                  }`
                );
              }
              if (
                b.kind !== "miaospeed" &&
                b.kind !== "remote" &&
                (b.targets || []).length > 0
              ) {
                metaParts.push(`${(b.targets || []).length} ${t("个专属目标")}`);
              }
              if (b.koipy) {
                metaParts.push(`API v${b.koipy.api_version}`);
                if (b.koipy.mtls) metaParts.push("mTLS");
                else if (b.koipy.has_ca) metaParts.push("CA");
                if (
                  b.koipy.option?.DownloadURL?.toUpperCase() === "DYNAMIC:ALL"
                ) {
                  metaParts.push(
                    <span key="dyn" className="font-mono">
                      DYNAMIC:ALL
                    </span>
                  );
                }
                if (b.koipy.has_token && b.koipy.token_hint) {
                  metaParts.push(`Token ${b.koipy.token_hint}`);
                }
                if (b.koipy.invoker) {
                  metaParts.push(`${t("调用方")} ${b.koipy.invoker}`);
                }
                if (b.koipy.has_proxy && b.koipy.proxy_hint) {
                  metaParts.push(`${t("代理")} ${b.koipy.proxy_hint}`);
                }
                if ((b.koipy.speed_files || []).length > 0) {
                  metaParts.push(
                    t("测速池 {0}", b.koipy.speed_files!.length)
                  );
                }
                if (b.koipy.option?.STUNURL) {
                  metaParts.push("STUN");
                }
                if (
                  b.koipy.mode === "reverse" &&
                  (b.koipy.pool_size || 0) > 0
                ) {
                  metaParts.push(t("池 {0}", b.koipy.pool_size!));
                }
              }
              if (b.last_seen) {
                metaParts.push(`${t("最近活跃")} ${formatDateTime(b.last_seen)}`);
              }
              if (b.probe_checked_at) {
                metaParts.push(
                  `${t("最近巡检")} ${formatDateTime(b.probe_checked_at)}`
                );
              }

              const hasReverseUrl = Boolean(
                b.koipy?.mode === "reverse" && b.koipy.reverse_url
              );
              const hasFailure = Boolean(failureText || probe?.error);
              const hasSubLines = Boolean(
                diag?.enabled || hasReverseUrl || hasFailure
              );

              return (
                <div
                  key={b.id}
                  className="px-5 py-3.5 transition-colors hover:bg-[var(--surface-2)]/30 sm:px-6"
                >
                  <div className="flex flex-col gap-2.5 sm:flex-row sm:items-start sm:justify-between">
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                        <span
                          title={statusLabel(b.state)}
                          className={`h-2 w-2 shrink-0 rounded-full ${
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
                          {b.id}
                        </span>
                        {primarySignal && (
                          <Badge
                            tone={primarySignal.tone}
                            className="tabular-nums"
                          >
                            {primarySignal.label}
                          </Badge>
                        )}
                        {latencyMs !== null && (
                          <span
                            className={`font-mono text-xs font-medium tabular-nums ${latencyToneClass}`}
                          >
                            {latencyMs} ms
                          </span>
                        )}
                      </div>

                      <div className="mt-1 flex flex-wrap items-center gap-x-1.5 gap-y-0.5 text-xs text-[var(--muted)] tabular-nums">
                        {metaParts.map((part, idx) => (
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

                      {/* Hairline-separated active sub-lines (shown ONLY when configured/failing) */}
                      {hasSubLines && (
                        <div className="mt-2.5 space-y-1.5 border-t border-[var(--line)] pt-2">
                          {diag?.enabled && (
                            <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[11.5px] text-[var(--muted)] tabular-nums">
                              <span className="inline-flex items-center gap-1 font-medium text-[var(--brand-ink)]">
                                <Radar className="h-3 w-3 shrink-0" />
                                {diag.entry_count > 0
                                  ? t("授权入口 {0} 个", diag.entry_count)
                                  : t("仅应用诊断")}
                              </span>
                              {diagSpec && (diag.entry_count > 0 || diag.probe) && (
                                <>
                                  <span aria-hidden="true" className="text-[var(--line-strong)]">·</span>
                                  <span className="font-mono text-[11px] text-[var(--ink-2)]">
                                    {diagSpec}
                                  </span>
                                </>
                              )}
                              {diag.max_nodes ? (
                                <>
                                  <span aria-hidden="true" className="text-[var(--line-strong)]">·</span>
                                  <span>{t("上限 {0} 节点", diag.max_nodes)}</span>
                                </>
                              ) : null}
                              <span aria-hidden="true" className="text-[var(--line-strong)]">·</span>
                              <span className="min-w-0 truncate">
                                {diag.probe ? (
                                  <span className="font-mono text-[11px] text-[var(--ink-2)]">
                                    {diag.probe}
                                    {diag.target ? ` → ${diag.target}` : ""}
                                  </span>
                                ) : (
                                  t("未绑定出口探针")
                                )}
                              </span>
                            </div>
                          )}

                          {hasReverseUrl && (
                            <div className="flex items-center gap-2 text-xs">
                              <span className="shrink-0 text-[var(--muted)]">
                                {t("反向回连地址")}
                              </span>
                              <code className="min-w-0 flex-1 truncate font-mono text-[11px] text-[var(--ink-2)]">
                                {b.koipy!.reverse_url}
                              </code>
                              <button
                                type="button"
                                onClick={async () => {
                                  await copyText(b.koipy!.reverse_url!);
                                  toast(t("已复制反向回连地址。"), "ok");
                                }}
                                className="btn-ghost shrink-0 rounded-md p-1 text-[var(--muted)] hover:text-[var(--ink)]"
                                title={t("复制")}
                              >
                                <Copy className="h-3.5 w-3.5" />
                              </button>
                            </div>
                          )}

                          {hasFailure && (
                            <div className="flex items-start gap-1.5 text-[11.5px] text-[var(--bad)]">
                              <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                              <span className="break-words">
                                {probe?.error || failureText}
                              </span>
                            </div>
                          )}
                        </div>
                      )}
                    </div>

                    {/* Row Actions: keep Probe / Diagnostics / Edit crisp, fold low-frequency actions into DropdownMenu */}
                    <div className="flex flex-wrap items-center gap-1 border-t border-[var(--line)] pt-2 sm:shrink-0 sm:border-t-0 sm:pt-0">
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

                      <button
                        type="button"
                        onClick={() => setDiagnosticBackend(b)}
                        className="btn-ghost inline-flex items-center gap-1 whitespace-nowrap rounded-lg px-2 py-1.5 text-xs font-medium text-[var(--ink-2)] hover:text-[var(--ink)]"
                      >
                        <Radar className="h-3.5 w-3.5" />
                        {t("高级测试")}
                      </button>

                      {b.koipy?.source !== "config" && (
                        <button
                          type="button"
                          onClick={() => openEditBackend(b)}
                          className="btn-ghost inline-flex items-center gap-1 whitespace-nowrap rounded-lg px-2 py-1.5 text-xs font-medium text-[var(--ink-2)] hover:text-[var(--ink)]"
                        >
                          <Edit3 className="h-3.5 w-3.5" />
                          {t("编辑")}
                        </button>
                      )}

                      {(() => {
                        const overflowItems: DropdownMenuItem[] = [];
                        if (b.legacy_agent && b.migration) {
                          overflowItems.push({
                            id: "migrate",
                            label: t("迁移升级"),
                            icon: (
                              <ArrowUpCircle className="h-3.5 w-3.5 text-[var(--warn)]" />
                            ),
                            onSelect: () => setMigrateBackend(b),
                          });
                        }
                        if (
                          b.koipy?.mode === "reverse" &&
                          b.koipy.reverse_url
                        ) {
                          overflowItems.push({
                            id: "copy-reverse-url",
                            label: t("复制反向回连地址"),
                            icon: <Copy className="h-3.5 w-3.5" />,
                            onSelect: async () => {
                              await copyText(b.koipy!.reverse_url!);
                              toast(t("已复制反向回连地址。"), "ok");
                            },
                          });
                        }
                        if (b.koipy?.source !== "config") {
                          overflowItems.push({
                            id: "toggle-hidden",
                            label: b.hidden ? t("取消隐藏") : t("隐藏"),
                            icon: b.hidden ? (
                              <Eye className="h-3.5 w-3.5" />
                            ) : (
                              <EyeOff className="h-3.5 w-3.5" />
                            ),
                            disabled: busyId === b.id,
                            onSelect: () => void toggleHidden(b),
                          });
                          overflowItems.push({
                            id: "delete",
                            label: t("删除"),
                            icon: <Trash2 className="h-3.5 w-3.5" />,
                            tone: "danger",
                            dividerBefore: true,
                            disabled: busyId === b.id,
                            onSelect: () => void deleteBackend(b),
                          });
                        }
                        if (overflowItems.length === 0) return null;
                        return (
                          <DropdownMenu
                            ariaLabel={t("更多操作")}
                            items={overflowItems}
                            minWidth={172}
                            triggerClassName="btn-ghost inline-flex h-8 w-8 items-center justify-center rounded-lg text-[var(--muted)] hover:text-[var(--ink)]"
                            trigger={<MoreHorizontal className="h-4 w-4" />}
                          />
                        );
                      })()}
                    </div>
                  </div>
                </div>
              );
            })}
            </div>
            {pagedBackends.totalPages > 1 && (
              <div className="flex flex-wrap items-center justify-between gap-2.5 border-t border-[var(--line)] bg-[var(--surface-2)]/40 px-5 py-3 text-xs tabular-nums sm:px-6">
                <span className="text-[var(--muted)]">
                  {t(
                    "显示 {0}–{1} / 共 {2} 个",
                    pagedBackends.start + 1,
                    pagedBackends.end,
                    filteredBackends.length
                  )}
                </span>
                <div className="flex items-center gap-1.5">
                  <button
                    type="button"
                    disabled={pagedBackends.page === 0}
                    onClick={() => setListPage(pagedBackends.page - 1)}
                    className="btn-secondary inline-flex items-center gap-1 rounded-lg px-3 py-1.5 text-xs font-medium"
                  >
                    <ChevronLeft className="h-3.5 w-3.5" />
                    {t("上一页")}
                  </button>
                  <span className="min-w-[48px] text-center font-medium text-[var(--ink-2)]">
                    {pagedBackends.page + 1} / {pagedBackends.totalPages}
                  </span>
                  <button
                    type="button"
                    disabled={pagedBackends.page + 1 >= pagedBackends.totalPages}
                    onClick={() => setListPage(pagedBackends.page + 1)}
                    className="btn-secondary inline-flex items-center gap-1 rounded-lg px-3 py-1.5 text-xs font-medium"
                  >
                    {t("下一页")}
                    <ChevronRight className="h-3.5 w-3.5" />
                  </button>
                </div>
              </div>
            )}
          </>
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
                className="flex flex-col gap-2.5 px-5 py-3.5 text-xs transition-colors hover:bg-[var(--surface-2)]/30 sm:flex-row sm:items-center sm:justify-between sm:px-6"
              >
                <div className="min-w-0 flex-1">
                  <span className="break-words font-semibold text-[var(--ink)]">
                    {enr.name || enr.id}
                  </span>
                  <span className="mt-0.5 block tabular-nums text-[var(--muted)] sm:ml-2 sm:mt-0 sm:inline">
                    {t("有效期至")} {formatDateTime(enr.expires_at)}
                  </span>
                </div>
                <div className="flex items-center gap-1.5 border-t border-[var(--line)] pt-2 sm:shrink-0 sm:border-t-0 sm:pt-0">
                  <button
                    type="button"
                    onClick={() => revokeEnrollment(enr)}
                    className="btn-secondary whitespace-nowrap rounded-lg px-3 py-1.5 text-xs font-medium text-[var(--bad)]"
                  >
                    {t("撤销")}
                  </button>
                </div>
              </div>
            ))}
          </div>
        </Card>
      )}

      {/* Modular Modals */}
      <AddOrKoipyBackendModal
        open={addOpen}
        onClose={closeAddModal}
        settings={settings}
        addMode={addMode}
        setAddMode={setAddMode}
        agentName={agentName}
        setAgentName={setAgentName}
        agentTTL={agentTTL}
        setAgentTTL={setAgentTTL}
        agentCreating={agentCreating}
        issued={issued}
        setIssued={setIssued}
        setIssuedSaved={setIssuedSaved}
        onCreateEnrollment={createEnrollment}
        koipyEditId={koipyEditId}
        koipyViewHint={koipyViewHint}
        koipyTab={koipyTab}
        setKoipyTab={setKoipyTab}
        koipyForm={koipyForm}
        setKoipyForm={setKoipyForm}
        koipyYaml={koipyYaml}
        setKoipyYaml={value => { setKoipyYaml(value); setKoipyParsedList([]); }}
        koipyParsing={koipyParsing}
        koipyParsedList={koipyParsedList}
        koipySaving={koipySaving}
        koipySavedReverse={koipySavedReverse}
        setKoipySavedReverse={setKoipySavedReverse}
        onParseKoipyYaml={parseKoipyYaml}
        onSaveKoipy={saveKoipy}
        stdForm={stdForm}
        setStdForm={setStdForm}
        stdSaving={stdSaving}
        onSaveStandard={saveStandardBackend}
      />

      {diagnosticBackend && (
        <DiagnosticSettings
          key={diagnosticBackend.id}
          backend={diagnosticBackend}
          onSaved={onReload}
          close={() => setDiagnosticBackend(null)}
        />
      )}
      <StandardBackendEditModal
        open={stdEditOpen}
        onClose={() => setStdEditOpen(false)}
        editing={stdEditing}
        settings={settings}
        form={stdForm}
        setForm={setStdForm}
        saving={stdSaving}
        onSave={saveStandardBackend}
        onApplyPreset={applyTargetPresetToStd}
      />

      <LegacyAgentMigrationModal
        backend={migrateBackend}
        onClose={() => setMigrateBackend(null)}
      />
    </div>
  );
}
