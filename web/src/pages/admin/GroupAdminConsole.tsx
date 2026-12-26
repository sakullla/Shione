import React, { useCallback, useEffect, useId, useMemo, useState } from "react";
import {
  AlertCircle,
  ArrowLeft,
  Check,
  ChevronDown,
  ChevronUp,
  Eye,
  FileText,
  Gauge,
  Globe,
  Image as ImageIcon,
  Loader2,
  Lock,
  Palette,
  Pin,
  Plus,
  RotateCcw,
  Save,
  Server,
  Shield,
  Sparkles,
  X,
  Zap,
} from "lucide-react";
import { t } from "@/i18n";
import { useApp } from "@/context/AppContext";
import { useToast } from "@/context/ToastContext";
import { api, apiPut } from "@/lib/api";
import { formatBytes, formatDateTime } from "@/lib/format";
import { groupBackendOptions } from "@/lib/groupBackends";
import { navigateTo } from "@/lib/router";
import {
  AlertBanner,
  Badge,
  Card,
  EmptyState,
  LimitsEditor,
  PageHeader,
  SearchInput,
  SegmentedControl,
  Skeleton,
  Toggle,
} from "@/components/ui";
import { BackendPicker, type BackendPickerItem } from "@/components/BackendPicker";
import { ReportThemePicker } from "@/components/ReportThemePicker";
import {
  ReportColorControls,
  ReportVisualPreview,
} from "@/components/report";
import {
  mergeReportPreferences,
  normalizeReportColorPreset,
  normalizeReportLatencyColor,
  normalizeReportSpeedColor,
  normalizeReportStyle,
  normalizeReportTheme,
  normalizeScaleTiers,
} from "@/lib/colorScales";
import { normalizeSpeedUnit } from "@/lib/speedUnit";
import type {
  AuditEntry,
  CatalogView,
  GroupManageView,
  GroupPolicy,
  QuickPreset,
  ReportPreferences,
  ReportStyle,
  SpeedUnit,
  TestItem,
} from "@/types/api";

function hasGroupReportOverride(rp?: ReportPreferences | null): boolean {
  if (!rp) return false;
  return Boolean(
    rp.theme ||
      rp.style ||
      rp.speed_unit ||
      rp.color_preset ||
      rp.latency_color ||
      rp.speed_color ||
      rp.scale_tiers ||
      typeof rp.watermark_enabled === "boolean" ||
      rp.watermark_text ||
      rp.watermark_opacity ||
      rp.scale ||
      rp.single_node_view ||
      rp.title ||
      rp.brand ||
      rp.footer ||
      rp.sort_by ||
      typeof rp.mask_ip === "boolean" ||
      rp.page_size ||
      rp.view_mode ||
      (Array.isArray(rp.hide_columns) && rp.hide_columns.length >= 0) ||
      (Array.isArray(rp.latency_thresholds) && rp.latency_thresholds.length > 0) ||
      (Array.isArray(rp.speed_thresholds) && rp.speed_thresholds.length > 0)
  );
}

type ResultVisibilityMode = "direct" | "summary" | "private";
type GroupConsoleTab = "policy" | "defaults" | "quota";

const CATEGORY_LABELS: Record<string, string> = {
  connectivity: "基础连通与延迟",
  latency: "基础连通与延迟",
  bandwidth: "带宽测速",
  topology: "入口与出口拓扑",
  service: "流媒体与 AI 解锁",
  script: "扩展脚本",
};

function presetIcon(id: string): React.ReactNode {
  switch (id) {
    case "fast":
      return <Zap className="h-3.5 w-3.5" />;
    case "unlock":
      return <Sparkles className="h-3.5 w-3.5" />;
    case "speed":
    case "uspeed":
      return <Gauge className="h-3.5 w-3.5" />;
    case "topology":
      return <Globe className="h-3.5 w-3.5" />;
    default:
      return <Sparkles className="h-3.5 w-3.5" />;
  }
}

function parseAllowUsers(raw: string): { users: string[]; invalid: string[] } {
  const tokens = raw
    .split(/[,，\s]+/)
    .map((s) => s.trim())
    .filter(Boolean);
  const seen = new Set<string>();
  const users: string[] = [];
  const invalid: string[] = [];
  for (const tok of tokens) {
    if (seen.has(tok)) continue;
    seen.add(tok);
    if (/^[1-9]\d{0,18}$/.test(tok)) {
      users.push(tok);
    } else {
      invalid.push(tok);
    }
  }
  return { users, invalid };
}

export function GroupAdminConsole({ groupId }: { groupId: string }) {
  const { account, setActiveGroup } = useApp();
  const { toast, confirm } = useToast();
  const formId = useId();
  const [activeTab, setActiveTab] = useState<GroupConsoleTab>("policy");
  const [loading, setLoading] = useState(true);
  const [group, setGroup] = useState<GroupManageView | null>(null);
  const [policy, setPolicy] = useState<GroupPolicy | null>(null);
  const [allowUsersText, setAllowUsersText] = useState("");
  const [audit, setAudit] = useState<AuditEntry[]>([]);
  const [auditSearch, setAuditSearch] = useState("");
  const [saving, setSaving] = useState(false);
  const [savedSnapshot, setSavedSnapshot] = useState<{
    policy: GroupPolicy;
    allowUsersText: string;
    customReportEnabled: boolean;
    reportOverrides: ReportPreferences;
  } | null>(null);
  const [savedDraft, setSavedDraft] = useState("");
  const [loadError, setLoadError] = useState("");
  const [saveError, setSaveError] = useState("");

  // Catalog metadata for default items, max_backends & instance report defaults
  const [offeredItems, setOfferedItems] = useState<TestItem[]>([]);
  const [quickPresets, setQuickPresets] = useState<QuickPreset[]>([]);
  const [maxBackends, setMaxBackends] = useState<number>(0);
  const [itemSearch, setItemSearch] = useState("");
  const [itemsPickerOpen, setItemsPickerOpen] = useState(false);
  const [instanceReportDefaults, setInstanceReportDefaults] =
    useState<ReportPreferences>({});
  const [customReportEnabled, setCustomReportEnabled] = useState(false);
  const [reportOverrides, setGroupReportPrefs] = useState<ReportPreferences>(
    {}
  );

  // Keep the stored override separate from the effective preview. An explicit
  // tier selection clears inherited thresholds in ReportPreferences.Merge.
  const groupReportPrefs = mergeReportPreferences(instanceReportDefaults, reportOverrides);

  const load = useCallback(async () => {
    setLoading(true);
    setLoadError("");
    try {
      const q = encodeURIComponent(groupId);
      const [g, a, cat] = await Promise.all([
        api<GroupManageView>(`/v1/groups/${q}/policy`),
        api<AuditEntry[]>(`/v1/groups/${q}/audit?limit=50`).catch(() => []),
        api<CatalogView>(`/v1/catalog?group_id=${q}`).catch(() => null),
      ]);
      setGroup(g);
      const nextPolicy: GroupPolicy = {
        enabled: Boolean(g.policy.enabled),
        backends: [...(g.policy.backends ?? [])],
        limits: { ...g.policy.limits },
        ...(typeof g.policy.max_concurrency === "number"
          ? { max_concurrency: g.policy.max_concurrency }
          : {}),
        listed_only: Boolean(g.policy.listed_only),
        telegram_users: [...(g.policy.telegram_users ?? [])],
        private_details: Boolean(g.policy.private_details),
        ...(g.policy.direct_image !== undefined
          ? { direct_image: g.policy.direct_image }
          : {}),
        default_items: [...(g.policy.default_items ?? [])],
        default_backends: [...(g.policy.default_backends ?? [])],
        allow_public_share: Boolean(g.policy.allow_public_share),
        schedules_enabled: g.policy.schedules_enabled !== false,
        max_schedules:
          typeof g.policy.max_schedules === "number" &&
          g.policy.max_schedules > 0
            ? g.policy.max_schedules
            : 0,
      };
      const nextUsers = (g.policy.telegram_users || []).join(", ");
      setPolicy(nextPolicy);
      setAllowUsersText(nextUsers);
      setAudit(a || []);

      let resolvedCat = cat;
      if (
        (!resolvedCat || (resolvedCat.items || []).length === 0) &&
        account?.role === "admin"
      ) {
        resolvedCat = await api<CatalogView>("/v1/catalog").catch(() => null);
      }
      setOfferedItems(resolvedCat?.items || []);
      setQuickPresets(resolvedCat?.quick_presets || []);
      setMaxBackends(resolvedCat?.max_backends || 0);
      const instDefaults = resolvedCat?.report_defaults || {};
      setInstanceReportDefaults(instDefaults);
      const hasOverride = hasGroupReportOverride(g.policy.report_prefs);
      setCustomReportEnabled(hasOverride);
      const nextPrefs = g.policy.report_prefs ?? {};
      setGroupReportPrefs(nextPrefs);
      setSavedSnapshot({
        policy: nextPolicy,
        allowUsersText: nextUsers,
        customReportEnabled: hasOverride,
        reportOverrides: nextPrefs,
      });
      setSavedDraft(JSON.stringify([nextPolicy, nextUsers, hasOverride && nextPrefs]));
    } catch (e) {
      setLoadError(e instanceof Error ? e.message : t("加载群配置失败"));
    } finally {
      setLoading(false);
    }
  }, [groupId, account?.role]);

  useEffect(() => {
    load();
  }, [load]);

  const parsedAllowlist = useMemo(
    () => parseAllowUsers(allowUsersText),
    [allowUsersText]
  );

  const filteredAudit = useMemo(() => {
    const q = auditSearch.trim().toLowerCase();
    if (!q) return audit;
    return audit.filter((a) =>
      `${a.actor_name || ""} ${a.actor || ""} ${a.action || ""} ${a.subject || ""}`
        .toLowerCase()
        .includes(q)
    );
  }, [audit, auditSearch]);

  const itemsById = useMemo(() => {
    const map = new Map<string, TestItem>();
    for (const item of offeredItems) {
      map.set(item.id, item);
    }
    return map;
  }, [offeredItems]);

  const groupedItems = useMemo(() => {
    const q = itemSearch.trim().toLowerCase();
    const map = new Map<string, TestItem[]>();
    for (const item of offeredItems) {
      if (
        q &&
        !item.label.toLowerCase().includes(q) &&
        !item.id.toLowerCase().includes(q) &&
        !(item.description || "").toLowerCase().includes(q)
      ) {
        continue;
      }
      const cat = item.category || "connectivity";
      if (!map.has(cat)) map.set(cat, []);
      map.get(cat)!.push(item);
    }
    return Array.from(map.entries());
  }, [offeredItems, itemSearch]);

  async function save(e: React.FormEvent) {
    e.preventDefault();
    if (!policy || saving) return;
    setSaveError("");
    if (policy.listed_only && parsedAllowlist.invalid.length > 0) {
      setActiveTab("policy");
      toast(
        t(
          "白名单包含无效的 Telegram 数字 ID：{0}",
          parsedAllowlist.invalid.slice(0, 3).join(", ")
        ),
        "error"
      );
      return;
    }

    const schedulesEnabled = policy.schedules_enabled !== false;
    const maxSchedulesValue = policy.max_schedules ?? 0;
    const isMaxSchedulesValid =
      typeof maxSchedulesValue === "number" &&
      Number.isInteger(maxSchedulesValue) &&
      maxSchedulesValue >= 0 &&
      maxSchedulesValue <= 200;

    if (schedulesEnabled && !isMaxSchedulesValid) {
      const msg = t("请输入 {0}–{1} 之间的整数", 0, 200);
      setActiveTab("policy");
      setSaveError(msg);
      toast(msg, "error");
      return;
    }

    const enabledSet = new Set(policy.backends);
    const cleanedDefaultBackends = (policy.default_backends ?? []).filter(
      (id) => enabledSet.has(id)
    );

    // Explicit GroupPolicy payload strictly adhering to backend DisallowUnknownFields().
    const payload: GroupPolicy = {
      enabled: Boolean(policy.enabled),
      backends: [...policy.backends],
      limits: {
        tasks: policy.limits.tasks,
        download_bytes: policy.limits.download_bytes,
        upload_bytes: policy.limits.upload_bytes,
      },
      listed_only: Boolean(policy.listed_only),
      telegram_users: parsedAllowlist.users,
      private_details: Boolean(policy.private_details),
      default_items: [...(policy.default_items ?? [])],
      default_backends: cleanedDefaultBackends,
      allow_public_share: Boolean(policy.allow_public_share),
      schedules_enabled: schedulesEnabled,
    };
    const effectiveMaxSchedules = schedulesEnabled
      ? maxSchedulesValue
      : isMaxSchedulesValid
        ? maxSchedulesValue
        : (savedSnapshot?.policy.max_schedules ?? 0);
    if (
      typeof effectiveMaxSchedules === "number" &&
      Number.isInteger(effectiveMaxSchedules) &&
      effectiveMaxSchedules > 0 &&
      effectiveMaxSchedules <= 200
    ) {
      payload.max_schedules = Math.floor(effectiveMaxSchedules);
    }
    if (
      typeof policy.max_concurrency === "number" &&
      policy.max_concurrency > 0
    ) {
      payload.max_concurrency = policy.max_concurrency;
    }
    if (policy.direct_image !== undefined) {
      payload.direct_image = policy.direct_image;
    }
    if (customReportEnabled) {
      payload.report_prefs = {
        ...reportOverrides,
        theme: normalizeReportTheme(groupReportPrefs.theme),
        style: normalizeReportStyle(groupReportPrefs.style),
        speed_unit: normalizeSpeedUnit(groupReportPrefs.speed_unit),
        color_preset: normalizeReportColorPreset(groupReportPrefs.color_preset),
        latency_color: normalizeReportLatencyColor(
          groupReportPrefs.latency_color
        ),
        speed_color: normalizeReportSpeedColor(groupReportPrefs.speed_color),
        watermark_enabled: Boolean(groupReportPrefs.watermark_enabled),
        watermark_text: (groupReportPrefs.watermark_text || "").trim(),
        watermark_opacity: Math.min(
          35,
          Math.max(
            0,
            Math.round(Number(groupReportPrefs.watermark_opacity ?? 10))
          )
        ),
      };
    }

    setSaving(true);
    try {
      await apiPut(`/v1/groups/${encodeURIComponent(groupId)}/policy`, payload);
      toast(t("群组策略已保存。"), "ok");
      await load();
    } catch (err) {
      setSaveError(err instanceof Error ? err.message : t("保存失败"));
    } finally {
      setSaving(false);
    }
  }

  async function backToInstanceGroups() {
    await setActiveGroup("");
    navigateTo("admin/members/groups");
  }

  if (loadError) {
    return (
      <AlertBanner tone="warn">
        {loadError}
        <button type="button" className="btn-secondary ml-2 px-3 py-2" onClick={load}>
          {t("重新加载")}
        </button>
      </AlertBanner>
    );
  }
  if (loading || !group || !policy) return <Skeleton kind="form" />;

  const dirty = savedDraft !== JSON.stringify([
    policy, allowUsersText, customReportEnabled && reportOverrides,
  ]);

  const granted = group.backends ?? [];
  const grantedOptions = groupBackendOptions(
    granted,
    group.allocated_backends,
    t
  );
  const enabledOptions = grantedOptions.filter((o) =>
    policy.backends.includes(o.id)
  );
  const enabledCount = enabledOptions.length;
  const defaultBackends = (policy.default_backends ?? []).filter((id) =>
    policy.backends.includes(id)
  );
  const defaultItems = policy.default_items ?? [];
  const offlinePinned = enabledOptions.filter(
    (o) =>
      defaultBackends.includes(o.id) &&
      (!o.state || o.state === "offline")
  );

  const inherited = !policy.private_details && policy.direct_image === undefined;
  const effectiveDirectImage =
    !policy.private_details &&
    (policy.direct_image !== undefined
      ? policy.direct_image
      : Boolean(group.default_direct_image));

  const visibilityMode: ResultVisibilityMode = policy.private_details
    ? "private"
    : effectiveDirectImage
      ? "direct"
      : "summary";

  function setVisibilityMode(mode: ResultVisibilityMode) {
    setPolicy((p) => {
      if (!p) return p;
      if (mode === "direct") {
        return { ...p, direct_image: true, private_details: false };
      }
      if (mode === "private") {
        return { ...p, direct_image: false, private_details: true };
      }
      return { ...p, direct_image: false, private_details: false };
    });
  }

  function setEnabledBackends(nextBackends: string[]) {
    setPolicy((p) => {
      if (!p) return p;
      const enabledSet = new Set(nextBackends);
      const nextDefaultBackends = (p.default_backends ?? []).filter((id) =>
        enabledSet.has(id)
      );
      return {
        ...p,
        backends: nextBackends,
        default_backends: nextDefaultBackends,
      };
    });
  }

  function toggleBackend(id: string) {
    setPolicy((p) => {
      if (!p) return p;
      const removing = p.backends.includes(id);
      const nextBackends = removing
        ? p.backends.filter((x) => x !== id)
        : [...p.backends, id];
      const nextDefaultBackends = removing
        ? (p.default_backends ?? []).filter((x) => x !== id)
        : p.default_backends ?? [];
      return {
        ...p,
        backends: nextBackends,
        default_backends: nextDefaultBackends,
      };
    });
  }

  function toggleDefaultBackend(id: string) {
    const opt = enabledOptions.find((o) => o.id === id);
    setPolicy((p) => {
      if (!p) return p;
      const cur = (p.default_backends ?? []).filter((x) =>
        p.backends.includes(x)
      );
      if (cur.includes(id)) {
        return { ...p, default_backends: cur.filter((x) => x !== id) };
      }
      if (!opt?.state || opt.state === "offline") {
        toast(
          !opt?.state
            ? t("该测速后端当前不可用，不可固定为默认后端。")
            : t("该测速后端当前离线，不可固定为默认后端。"),
          "warn"
        );
        return p;
      }
      const limit = maxBackends > 0 ? maxBackends : 0;
      if (limit === 1) {
        return { ...p, default_backends: [id] };
      }
      if (limit > 1 && cur.length >= limit) {
        toast(t("单次测试最多同时选择 {0} 个测速后端。", limit), "warn");
        return p;
      }
      return { ...p, default_backends: [...cur, id] };
    });
  }

  function toggleDefaultItem(item: TestItem) {
    setPolicy((p) => {
      if (!p) return p;
      const cur = p.default_items ?? [];
      if (cur.includes(item.id)) {
        return { ...p, default_items: cur.filter((x) => x !== item.id) };
      }
      if (!item.enabled) {
        toast(item.reason || t("该检测项当前不可用。"), "warn");
        return p;
      }
      return { ...p, default_items: [...cur, item.id] };
    });
  }

  const ceilingTasks =
    group.limits.tasks < 0 ? t("不限") : String(group.limits.tasks);
  const ceilingDl =
    group.limits.download_bytes < 0
      ? t("不限")
      : formatBytes(group.limits.download_bytes);
  const ceilingUl =
    group.limits.upload_bytes < 0
      ? t("不限")
      : formatBytes(group.limits.upload_bytes);

  const visibilityCards: {
    id: ResultVisibilityMode;
    title: string;
    desc: string;
    icon: React.ReactNode;
  }[] = [
    {
      id: "direct",
      title: t("群内自动直出图"),
      desc: t(
        "测试完成后自动发送报告图至群聊，不受全局「禁用自动推送」限制。"
      ),
      icon: <ImageIcon className="h-3.5 w-3.5" />,
    },
    {
      id: "summary",
      title: t("仅发摘要卡片"),
      desc: t("群内仅展示完成摘要与入口卡片，不自动发送大图，成员可按需查看。"),
      icon: <Eye className="h-3.5 w-3.5" />,
    },
    {
      id: "private",
      title: t("仅发起人与管理员可见详情"),
      desc: t("私密模式：不自动直出报告图，仅任务发起人与管理员可打开完整报告。"),
      icon: <Lock className="h-3.5 w-3.5" />,
    },
  ];

  const hasInvalidAllowlist =
    policy.listed_only && parsedAllowlist.invalid.length > 0;
  const schedulesEnabled = policy.schedules_enabled !== false;
  const maxSchedulesValue = policy.max_schedules ?? 0;
  const hasInvalidMaxSchedules =
    schedulesEnabled &&
    (!Number.isInteger(maxSchedulesValue) ||
      maxSchedulesValue < 0 ||
      maxSchedulesValue > 200);

  function discardDraft() {
    if (!savedSnapshot) return;
    setPolicy({
      ...savedSnapshot.policy,
      backends: [...savedSnapshot.policy.backends],
      limits: { ...savedSnapshot.policy.limits },
      telegram_users: [...(savedSnapshot.policy.telegram_users ?? [])],
      default_items: [...(savedSnapshot.policy.default_items ?? [])],
      default_backends: [...(savedSnapshot.policy.default_backends ?? [])],
    });
    setAllowUsersText(savedSnapshot.allowUsersText);
    setCustomReportEnabled(savedSnapshot.customReportEnabled);
    setGroupReportPrefs({ ...savedSnapshot.reportOverrides });
    setSaveError("");
  }

  const activeVisibilityCard = visibilityCards.find(
    (c) => c.id === visibilityMode
  );

  return (
    <div className="mx-auto max-w-5xl space-y-5 pb-6">
      <PageHeader
        title={t("群空间管理")}
        subtitle={`${group.name} (${group.id})`}
        actions={
          <>
            {account?.role === "admin" && (
              <button
                type="button"
                onClick={backToInstanceGroups}
                className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3.5 py-1.5 text-xs font-medium"
              >
                <ArrowLeft className="h-3.5 w-3.5" />
                {t("返回群组管理")}
              </button>
            )}
            <Badge
              dot
              tone={group.enabled ? (policy.enabled ? "ok" : "warn") : "bad"}
            >
              {!group.enabled
                ? t("实例已停用此群")
                : policy.enabled
                  ? t("群内测速已启用")
                  : t("群内测速已暂停")}
            </Badge>
          </>
        }
      />

      {!group.enabled && (
        <AlertBanner tone="warn">
          {t("实例管理员当前已停用本群空间分配，恢复前成员无法在本群发起测试。")}
        </AlertBanner>
      )}

      {/* Calm Inline Group Summary Strip */}
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1 rounded-lg bg-[var(--surface-2)]/45 px-3.5 py-2 text-xs tabular-nums text-[var(--muted)]">
        <span className="inline-flex items-center gap-1.5 font-medium text-[var(--ink)]">
          <span
            aria-hidden="true"
            className={`h-1.5 w-1.5 rounded-full ${
              !group.enabled
                ? "bg-[var(--bad)]"
                : policy.enabled
                  ? "bg-[var(--ok)]"
                  : "bg-[var(--warn)]"
            }`}
          />
          {!group.enabled
            ? t("已停用")
            : policy.enabled
              ? t("已启用")
              : t("已暂停")}
        </span>
        <span aria-hidden="true">·</span>
        <span>
          {enabledCount}/{grantedOptions.length} {t("后端")}
          {defaultBackends.length > 0
            ? ` (${t("已固定 {0} 个后端", defaultBackends.length)})`
            : ""}
        </span>
        <span aria-hidden="true">·</span>
        <span>
          {t("月任务")}{" "}
          {policy.limits.tasks < 0 ? t("不限") : policy.limits.tasks}
          {group.limits.tasks >= 0 ? `/${ceilingTasks}` : ""}
        </span>
        <span aria-hidden="true">·</span>
        <span>
          {t("流量")} ↓{" "}
          {policy.limits.download_bytes < 0
            ? t("不限")
            : formatBytes(policy.limits.download_bytes)}{" "}
          / ↑{" "}
          {policy.limits.upload_bytes < 0
            ? t("不限")
            : formatBytes(policy.limits.upload_bytes)}
        </span>
        <span aria-hidden="true">·</span>
        <span>{activeVisibilityCard?.title || t("仅发摘要卡片")}</span>
      </div>

      {/* Sub-tab Segmented Control */}
      <div className="max-w-full overflow-x-auto pb-0.5">
        <SegmentedControl<GroupConsoleTab>
          ariaLabel={t("群空间管理")}
          value={activeTab}
          onChange={setActiveTab}
          options={[
            {
              value: "policy",
              label: t("策略与后端"),
              icon: <Server className="h-3.5 w-3.5" />,
            },
            {
              value: "defaults",
              label: t("默认项与外观"),
              icon: <Palette className="h-3.5 w-3.5" />,
            },
            {
              value: "quota",
              label: t("配额与审计"),
              icon: <Shield className="h-3.5 w-3.5" />,
            },
          ]}
        />
      </div>

      <form id={formId} onSubmit={save}>
        <fieldset disabled={saving} className="min-w-0 space-y-5">
        {activeTab === "policy" && (
        <>
        {/* Card 1: Core Switches, Result Visibility & Whitelist */}
        <Card
          title={t("群内测试策略与默认配置")}
          subtitle={t(
            "一站式管理本群测速开关、结果可见性、可用测速后端、群默认测试项、群默认测速后端、白名单与月度额度。"
          )}
        >
          <div className="space-y-4">
            {/* Master Enable + Whitelist toggles */}
            <div className="flex flex-wrap gap-x-8 gap-y-3">
              <Toggle
                checked={policy.enabled}
                onChange={(v) =>
                  setPolicy((p) => (p ? { ...p, enabled: v } : p))
                }
                label={t("启用群内测速")}
              />
              <Toggle
                checked={policy.listed_only}
                onChange={(v) =>
                  setPolicy((p) => (p ? { ...p, listed_only: v } : p))
                }
                label={t("仅白名单成员可使用")}
              />
              <Toggle
                checked={Boolean(policy.allow_public_share)}
                onChange={(v) =>
                  setPolicy((p) => (p ? { ...p, allow_public_share: v } : p))
                }
                label={t("允许创建匿名只读分享链接")}
                description={t(
                  "开启后，本群任务发起人与实例管理员可创建脱敏只读分享链接；关闭将立即令已创建的群分享失效。"
                )}
              />
            </div>

            {/* Group Scheduled Inspection Governance */}
            <div className="flex flex-col gap-3 border-t border-[var(--line)] pt-4 sm:flex-row sm:items-center sm:justify-between">
              <Toggle
                checked={schedulesEnabled}
                onChange={(v) => {
                  setPolicy((p) => (p ? { ...p, schedules_enabled: v } : p));
                  if (saveError) setSaveError("");
                }}
                label={t("允许本群运行定时巡检")}
                description={t(
                  "关闭后将阻止本群新建或触发定时巡检计划，不影响已有历史记录。"
                )}
              />
              {schedulesEnabled && (
                <label className="w-full shrink-0 space-y-1 text-xs font-medium text-[var(--ink-2)] sm:w-52">
                  <span>{t("本群巡检计划上限 (0=跟随全局)")}</span>
                  <input
                    type="number"
                    min={0}
                    max={200}
                    aria-invalid={hasInvalidMaxSchedules}
                    value={policy.max_schedules ?? 0}
                    onChange={(e) => {
                      const raw = Number(e.target.value);
                      setPolicy((p) =>
                        p
                          ? {
                              ...p,
                              max_schedules: Number.isFinite(raw) ? raw : 0,
                            }
                          : p
                      );
                    }}
                    className="field-input py-1.5 text-xs tabular-nums"
                  />
                  {hasInvalidMaxSchedules && (
                    <span className="block text-[11px] font-normal text-[var(--bad)]">
                      {t("请输入 {0}–{1} 之间的整数", 0, 200)}
                    </span>
                  )}
                </label>
              )}
            </div>

            {/* 3-State Result Visibility Selector */}
            <div className="space-y-2.5 border-t border-[var(--line)] pt-4">
              <div className="flex items-center justify-between gap-2">
                <span className="text-xs font-semibold text-[var(--ink)]">
                  {t("群内结果可见性与推送策略")}
                </span>
                <button
                  type="button"
                  disabled={inherited}
                  onClick={() => setPolicy({ ...policy, direct_image: undefined, private_details: false })}
                  className="btn-ghost rounded-lg px-2 py-1 text-xs font-medium text-[var(--brand-ink)]"
                >
                  {inherited ? t("继承实例默认") : t("恢复继承")}
                </button>
              </div>
              <div
                role="radiogroup"
                aria-label={t("群内结果可见性与推送策略")}
                className="grid grid-cols-1 gap-3 sm:grid-cols-3"
              >
                {visibilityCards.map((card) => {
                  const active = visibilityMode === card.id;
                  return (
                    <button
                      key={card.id}
                      type="button"
                      role="radio"
                      aria-checked={active}
                      onClick={() => setVisibilityMode(card.id)}
                      className={`flex flex-col items-start rounded-xl border p-4 text-left transition-colors ${
                        active
                          ? "border-[var(--brand)] bg-[var(--brand-soft)]/70"
                          : "border-[var(--line)] bg-[var(--surface)] hover:border-[var(--line-strong)]"
                      }`}
                    >
                      <div className="flex w-full items-center justify-between gap-2">
                        <span
                          className={`inline-flex items-center gap-1.5 text-xs font-semibold ${
                            active
                              ? "text-[var(--brand-ink)]"
                              : "text-[var(--ink)]"
                          }`}
                        >
                          {card.icon}
                          {card.title}
                        </span>
                        <span
                          className={`flex h-4 w-4 shrink-0 items-center justify-center rounded-full border-2 ${
                            active
                              ? "border-[var(--brand)] bg-[var(--brand)] text-[var(--brand-on)]"
                              : "border-[var(--line-strong)]"
                          }`}
                        >
                          {active && <Check className="h-2.5 w-2.5" />}
                        </span>
                      </div>
                      <p className="mt-2 text-[11.5px] leading-relaxed text-[var(--muted)]">
                        {card.desc}
                      </p>
                    </button>
                  );
                })}
              </div>
              <div aria-live="polite" className="space-y-1 text-xs leading-relaxed text-[var(--ink-2)]">
                <p className="font-semibold">{t("普通成员视角")}</p>
                <p>
                  {!group.enabled || !policy.enabled
                    ? t("本群额度已停用。")
                    : policy.listed_only
                      ? t("仅白名单成员可使用本群额度。白名单不影响发图。")
                      : t("群成员可使用本群额度。")}
                </p>
                <p>
                  {visibilityMode === "private"
                    ? t("仅发起人与管理员可见详情")
                    : inherited
                      ? effectiveDirectImage
                        ? t("群额度自动发图到群内，个人额度私聊看图。")
                        : t("群额度仅发摘要，可按需在群内发图。个人额度私聊看图。")
                      : effectiveDirectImage
                        ? t("群额度和个人额度均自动发图到群内，所有群成员可见。")
                        : t("群额度仅发摘要，可按需在群内发图。个人额度私聊看图。")}
                </p>
              </div>
            </div>

            {/* Allowlist */}
            {policy.listed_only && (
              <div className="space-y-1.5 border-t border-[var(--line)] pt-4">
                <label className="block space-y-1.5 text-xs font-medium text-[var(--ink-2)]">
                  <div className="flex items-center justify-between gap-2">
                    <span>{t("白名单 Telegram ID（逗号分隔）")}</span>
                    <span className="font-normal tabular-nums text-[var(--muted)]">
                      {t("已识别 {0} 个有效 ID", parsedAllowlist.users.length)}
                    </span>
                  </div>
                  <input
                    type="text"
                    value={allowUsersText}
                    onChange={(e) => setAllowUsersText(e.target.value)}
                    placeholder="123456789, 987654321"
                    aria-invalid={hasInvalidAllowlist}
                    className={`field-input font-mono ${
                      hasInvalidAllowlist ? "border-[var(--bad)]" : ""
                    }`}
                  />
                </label>
                {hasInvalidAllowlist ? (
                  <p className="text-[11px] text-[var(--bad)]">
                    {t(
                      "白名单仅支持正整数 Telegram 用户 ID，以下条目格式无效：{0}",
                      parsedAllowlist.invalid.join(", ")
                    )}
                  </p>
                ) : (
                  <p className="text-[11px] text-[var(--muted)]">
                    {t("使用逗号、空格或换行分隔多个数字 Telegram ID。")}
                  </p>
                )}
              </div>
            )}
          </div>
        </Card>

        {/* Card 2: Group Enabled & Default Backends */}
        <Card
          title={
            <span className="inline-flex items-center gap-2">
              <Server className="h-4 w-4 text-[var(--brand)]" />
              {t("测速后端")}
            </span>
          }
          actions={
            <Badge tone={defaultBackends.length > 0 ? "brand" : "neutral"}>
              {defaultBackends.length > 0
                ? t("已固定 {0} 个后端", defaultBackends.length)
                : t("每次手动选择")}
            </Badge>
          }
        >
          <div className="space-y-5">
            {/* Allocated & Enabled Backends — preserves exact role="group" / role="checkbox" / innerText contract */}
            <fieldset className="space-y-2">
              <legend className="mb-1.5 text-xs font-semibold text-[var(--ink)]">
                {t("群内可用测速后端")}
              </legend>
              {grantedOptions.length === 0 ? (
                <p className="text-xs text-[var(--muted)]">
                  {t("实例管理员尚未给本群分配测速后端。")}
                </p>
              ) : (
                <BackendPicker
                  items={grantedOptions.map(
                    (o): BackendPickerItem => ({
                      id: o.id,
                      name: o.label,
                      state: o.state,
                      online: o.state === "online" || o.state === "degraded",
                    })
                  )}
                  selectedIds={policy.backends}
                  onToggle={toggleBackend}
                  onChangeSelected={setEnabledBackends}
                  compactThreshold={8}
                  itemRole="checkbox"
                  columns={3}
                  maxHeightClass="max-h-60"
                />
              )}
              <p className="text-[11px] text-[var(--muted)]">
                {grantedOptions.length > 0 && enabledCount === 0
                  ? t("未启用任何测速后端时，群成员无法在本群发起测试。")
                  : t("选项为实例管理员分配给本群的测速后端；新分配的后端默认启用。")}
              </p>
            </fieldset>

            {/* Group Default Backends */}
            <div className="space-y-2.5 border-t border-[var(--line)] pt-5">
              <span className="block text-xs font-semibold text-[var(--ink)]">
                {t("群默认测速后端")}
              </span>
              <p className="text-[11.5px] leading-relaxed text-[var(--muted)]">
                {t(
                  "未固定时：仅 1 个在线测速后端自动选中；2 个及以上在线后端时，群内 /invite、/test@bot 与 Web 群空间均先引导点选，绝不静默代选。"
                )}
              </p>

              {enabledOptions.length === 0 ? (
                <p className="text-xs text-[var(--muted)]">
                  {t("请先在上方启用至少 1 个测速后端。")}
                </p>
              ) : (
                <BackendPicker
                  items={enabledOptions.map((o): BackendPickerItem => {
                    const checked = defaultBackends.includes(o.id);
                    const unavailable = !o.state || o.state === "offline";
                    return {
                      id: o.id,
                      name: o.label,
                      state: o.state || "offline",
                      online: !unavailable,
                      disabled: unavailable && !checked,
                      badge: !o.state ? t("不可用") : undefined,
                      badgeTone: !o.state ? "neutral" : undefined,
                    };
                  })}
                  selectedIds={defaultBackends}
                  onToggle={toggleDefaultBackend}
                  compactThreshold={8}
                  columns={3}
                  maxHeightClass="max-h-60"
                  leadingSlot={
                    <button
                      type="button"
                      aria-pressed={defaultBackends.length === 0}
                      onClick={() =>
                        setPolicy((p) =>
                          p ? { ...p, default_backends: [] } : p
                        )
                      }
                      className={`inline-flex items-center gap-1.5 rounded-lg border px-3 py-1.5 text-xs font-medium transition-colors ${
                        defaultBackends.length === 0
                          ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                          : "border-[var(--line-strong)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--brand-line)]"
                      }`}
                    >
                      {defaultBackends.length === 0 && (
                        <Check className="h-3 w-3 text-[var(--brand)]" />
                      )}
                      {t("每次手动选择（推荐）")}
                    </button>
                  }
                />
              )}

              {offlinePinned.length > 0 && (
                <div className="flex items-center gap-2 rounded-lg bg-[var(--warn-soft)]/70 px-3 py-2 text-xs text-[var(--ink)]">
                  <AlertCircle className="h-4 w-4 shrink-0 text-[var(--warn)]" />
                  <span>
                    {t(
                      "已固定的群默认后端（{0}）当前离线；离线期间多后端模式下将自动退回手动选择。",
                      offlinePinned.map((o) => o.label).join(", ")
                    )}
                  </span>
                </div>
              )}
            </div>
          </div>
        </Card>
        </>
        )}

        {activeTab === "defaults" && (
        <>
        {/* Card 3: Group Default Test Items */}
        <Card
          title={
            <span className="inline-flex items-center gap-2">
              <Pin className="h-4 w-4 text-[var(--brand)]" />
              {t("群默认测试项目")}
            </span>
          }
          subtitle={t(
            "本群 /invite、/test@bot 与 Web 群空间默认采用此测试项目组合，不受成员个人默认配置覆盖。"
          )}
          actions={
            <div className="flex flex-wrap items-center gap-2">
              <Badge tone={defaultItems.length > 0 ? "brand" : "neutral"}>
                {defaultItems.length > 0
                  ? t("已自定义 {0} 项", defaultItems.length)
                  : t("沿用系统默认（极速连通）")}
              </Badge>
              {defaultItems.length > 0 && (
                <button
                  type="button"
                  onClick={() =>
                    setPolicy((p) => (p ? { ...p, default_items: [] } : p))
                  }
                  className="btn-ghost inline-flex items-center gap-1 rounded-lg px-2.5 py-1 text-xs font-medium text-[var(--muted)] hover:text-[var(--ink)]"
                >
                  <RotateCcw className="h-3 w-3" />
                  {t("恢复系统默认")}
                </button>
              )}
              {offeredItems.length > 0 && (
                <button
                  type="button"
                  aria-expanded={itemsPickerOpen}
                  onClick={() => setItemsPickerOpen((v) => !v)}
                  className={`inline-flex items-center gap-1 rounded-lg px-3 py-1.5 text-xs font-medium transition-colors ${
                    itemsPickerOpen
                      ? "border border-[var(--brand-line)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                      : "btn-secondary"
                  }`}
                >
                  <Plus className="h-3.5 w-3.5" />
                  <span>{t("自选检测项")}</span>
                  {itemsPickerOpen ? (
                    <ChevronUp className="h-3.5 w-3.5 text-[var(--brand)]" />
                  ) : (
                    <ChevronDown className="h-3.5 w-3.5 text-[var(--muted)]" />
                  )}
                </button>
              )}
            </div>
          }
        >
          <div className="space-y-3.5">
            {quickPresets.length > 0 && (
              <div className="flex flex-wrap items-center gap-1.5">
                <span className="text-xs text-[var(--muted)]">
                  {t("快速填入")}：
                </span>
                {quickPresets.map((qp) => (
                  <button
                    key={qp.id}
                    type="button"
                    title={qp.description}
                    onClick={() =>
                      setPolicy((p) =>
                        p ? { ...p, default_items: [...(qp.items || [])] } : p
                      )
                    }
                    className="inline-flex items-center gap-1.5 rounded-lg border border-[var(--line-strong)] bg-[var(--surface)] px-2.5 py-1 text-xs font-medium text-[var(--ink-2)] transition-colors hover:border-[var(--brand-line)] hover:bg-[var(--brand-soft)]/55 hover:text-[var(--brand-ink)]"
                  >
                    <span className="text-[var(--brand)]">
                      {presetIcon(qp.id)}
                    </span>
                    <span>{qp.name}</span>
                    <span className="text-[10px] opacity-65 tabular-nums">
                      {(qp.items || []).length}
                    </span>
                  </button>
                ))}
              </div>
            )}

            {defaultItems.length > 0 && (
              <div className="flex flex-wrap items-center gap-1.5">
                {defaultItems.map((id) => (
                  <span
                    key={id}
                    className="inline-flex items-center gap-1 rounded-md border border-[var(--brand-line)] bg-[var(--brand-soft)]/65 px-2.5 py-0.5 text-xs font-medium text-[var(--brand-ink)]"
                  >
                    <span>{itemsById.get(id)?.label || id}</span>
                    <button
                      type="button"
                      aria-label={t("移除 {0}", itemsById.get(id)?.label || id)}
                      onClick={() =>
                        setPolicy((p) =>
                          p
                            ? {
                                ...p,
                                default_items: (p.default_items ?? []).filter(
                                  (x) => x !== id
                                ),
                              }
                            : p
                        )
                      }
                      className="rounded-full p-0.5 hover:bg-[var(--brand-soft)]"
                    >
                      <X className="h-3 w-3" />
                    </button>
                  </span>
                ))}
              </div>
            )}

            {offeredItems.length > 0 ? (
              itemsPickerOpen && (
                <div className="border-t border-[var(--line)] pt-4">
                <div className="mb-3.5 flex flex-wrap items-center justify-between gap-2">
                  <span className="text-xs font-semibold text-[var(--ink)]">
                    {t("勾选群默认测试项目")}
                  </span>
                  <SearchInput
                    size="sm"
                    value={itemSearch}
                    onChange={setItemSearch}
                    placeholder={t("搜索检测项名称或 ID…")}
                    containerClassName="w-full sm:w-60"
                  />
                </div>
                <div className="space-y-3.5">
                  {groupedItems.map(([cat, list]) => {
                    const enabledList = list.filter((it) => it.enabled);
                    const pickedCount = list.filter((it) =>
                      defaultItems.includes(it.id)
                    ).length;
                    return (
                      <div key={cat}>
                        <div className="mb-1.5 flex flex-wrap items-center justify-between gap-2">
                          <span className="text-[11px] font-semibold uppercase tracking-wider text-[var(--muted)]">
                            {t(CATEGORY_LABELS[cat] || cat)}{" "}
                            <span className="font-normal tabular-nums">
                              ({pickedCount}/{enabledList.length})
                            </span>
                          </span>
                          <div className="flex items-center gap-2.5 text-[11px]">
                            {enabledList.length > 0 &&
                              pickedCount < enabledList.length && (
                                <button
                                  type="button"
                                  onClick={() =>
                                    setPolicy((p) => {
                                      if (!p) return p;
                                      const set = new Set(
                                        p.default_items ?? []
                                      );
                                      for (const it of enabledList) {
                                        set.add(it.id);
                                      }
                                      return {
                                        ...p,
                                        default_items: Array.from(set),
                                      };
                                    })
                                  }
                                  className="font-medium text-[var(--brand-ink)] hover:underline"
                                >
                                  {t("全选")}
                                </button>
                              )}
                            {pickedCount > 0 && (
                              <button
                                type="button"
                                onClick={() =>
                                  setPolicy((p) => {
                                    if (!p) return p;
                                    const drop = new Set(
                                      list.map((it) => it.id)
                                    );
                                    return {
                                      ...p,
                                      default_items: (
                                        p.default_items ?? []
                                      ).filter((id) => !drop.has(id)),
                                    };
                                  })
                                }
                                className="font-medium text-[var(--muted)] hover:text-[var(--bad)]"
                              >
                                {t("清空")}
                              </button>
                            )}
                          </div>
                        </div>
                        <div className="flex flex-wrap gap-1.5">
                          {list.map((item) => {
                            const checked = defaultItems.includes(item.id);
                            return (
                              <button
                                key={item.id}
                                type="button"
                                aria-pressed={checked}
                                disabled={!item.enabled && !checked}
                                onClick={() => toggleDefaultItem(item)}
                                title={
                                  item.enabled
                                    ? item.description || ""
                                    : item.reason || t("当前不可用")
                                }
                                className={`inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1.5 text-xs font-medium transition-colors ${
                                  checked
                                    ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                                    : item.enabled
                                      ? "border-[var(--line)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--line-strong)]"
                                      : "cursor-not-allowed border-[var(--line)] bg-[var(--surface-2)] text-[var(--muted)] opacity-55"
                                }`}
                              >
                                {checked && <Check className="h-3 w-3" />}
                                <span>{item.label}</span>
                              </button>
                            );
                          })}
                        </div>
                      </div>
                    );
                  })}
                </div>
              </div>
              )
            ) : (
              <p className="border-t border-[var(--line)] pt-3 text-xs text-[var(--muted)]">
                {t(
                  "启用群内测速及至少 1 个在线测速后端并保存后，即可在此勾选群默认测试项。"
                )}
              </p>
            )}
          </div>
        </Card>

        {/* Card 3.5: Group Independent Report Appearance */}
        <Card
          title={
            <span className="inline-flex items-center gap-2">
              <Palette className="h-4 w-4 text-[var(--brand)]" />
              {t("群报告外观配置")}
            </span>
          }
          subtitle={t(
            "独立定制本群 Web 报告、PNG 出图与 Telegram 群发图的外观配色，不影响其他群与实例默认。"
          )}
          actions={
            <div className="flex flex-wrap items-center gap-2">
              <Badge tone={customReportEnabled ? "brand" : "neutral"}>
                {customReportEnabled ? t("群独立外观已启用") : t("沿用实例默认")}
              </Badge>
              {customReportEnabled && (
                <button
                  type="button"
                  onClick={() => {
                    setCustomReportEnabled(false);
                    setGroupReportPrefs({});
                  }}
                  className="btn-ghost inline-flex items-center gap-1 rounded-lg px-2.5 py-1 text-xs font-medium text-[var(--muted)] hover:text-[var(--ink)]"
                >
                  <RotateCcw className="h-3 w-3" />
                  {t("恢复继承实例默认")}
                </button>
              )}
            </div>
          }
        >
          <div className="space-y-4">
            <Toggle
              checked={customReportEnabled}
              onChange={setCustomReportEnabled}
              label={t("启用群独立外观")}
              description={t(
                "开启后，本群任务详情、PNG 导出、群分享与 Telegram 群发图优先采用以下外观；关闭并保存即恢复沿用实例默认。"
              )}
            />

            {customReportEnabled && (
              <div className="space-y-4 border-t border-[var(--line)] pt-4">
                <div className="space-y-1.5 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("主题")}</span>
                  <ReportThemePicker
                    ariaLabel={t("主题")}
                    value={normalizeReportTheme(groupReportPrefs.theme)}
                    onChange={(v) =>
                      setGroupReportPrefs((p) => ({ ...p, theme: v }))
                    }
                    compact
                  />
                </div>

                <div className="grid grid-cols-1 gap-3.5 sm:grid-cols-2">
                  <div className="space-y-1.5 text-xs font-medium text-[var(--ink-2)]">
                    <span>{t("视觉风格")}</span>
                    <SegmentedControl<ReportStyle>
                      size="sm"
                      fullWidth
                      ariaLabel={t("视觉风格")}
                      value={normalizeReportStyle(groupReportPrefs.style)}
                      onChange={(v) =>
                        setGroupReportPrefs((p) => ({ ...p, style: v }))
                      }
                      options={[
                        { value: "modern", label: t("现代热力") },
                        { value: "classic", label: t("经典饱满") },
                        { value: "minimal", label: t("克制极简") },
                      ]}
                    />
                  </div>
                  <div className="space-y-1.5 text-xs font-medium text-[var(--ink-2)]">
                    <span>{t("速度单位")}</span>
                    <SegmentedControl<SpeedUnit>
                      size="sm"
                      fullWidth
                      ariaLabel={t("速度单位")}
                      value={normalizeSpeedUnit(groupReportPrefs.speed_unit)}
                      onChange={(v) =>
                        setGroupReportPrefs((p) => ({ ...p, speed_unit: v }))
                      }
                      options={[
                        { value: "MB/s", label: "MB/s" },
                        { value: "Mbps", label: "Mbps" },
                      ]}
                    />
                  </div>
                </div>

                <div className="space-y-4 border-t border-[var(--line)] pt-4">
                  <ReportColorControls
                    mode="group"
                    theme={normalizeReportTheme(groupReportPrefs.theme)}
                    style={normalizeReportStyle(groupReportPrefs.style)}
                    speedUnit={normalizeSpeedUnit(groupReportPrefs.speed_unit)}
                    colorPreset={normalizeReportColorPreset(
                      groupReportPrefs.color_preset
                    )}
                    onColorPresetChange={(v) =>
                      setGroupReportPrefs((p) => ({ ...p, color_preset: v }))
                    }
                    latencyColor={normalizeReportLatencyColor(
                      groupReportPrefs.latency_color
                    )}
                    onLatencyColorChange={(v) =>
                      setGroupReportPrefs((p) => ({ ...p, latency_color: v }))
                    }
                    speedColor={normalizeReportSpeedColor(
                      groupReportPrefs.speed_color
                    )}
                    onSpeedColorChange={(v) =>
                      setGroupReportPrefs((p) => ({ ...p, speed_color: v }))
                    }
                    scaleTiers={normalizeScaleTiers(
                      groupReportPrefs.scale_tiers
                    )}
                    onScaleTiersChange={async (v) => {
                      if (groupReportPrefs.latency_thresholds?.length || groupReportPrefs.speed_thresholds?.length) {
                        const accepted = await confirm({
                          title: t("切换到 {0} 档", v),
                          message: t("将用内置档位覆盖本群当前使用的延迟和速度阈值。保存后生效，实例默认不变。"),
                          confirmText: t("切换档位"),
                        });
                        if (!accepted) return;
                      }
                      setGroupReportPrefs((p) => {
                        const {
                          latency_thresholds: _lt,
                          speed_thresholds: _st,
                          ...rest
                        } = p;
                        return { ...rest, scale_tiers: v };
                      });
                    }}
                  />

                  <div className="space-y-3 border-t border-[var(--line)] pt-4">
                    <Toggle
                      checked={Boolean(groupReportPrefs.watermark_enabled)}
                      onChange={(v) =>
                        setGroupReportPrefs((p) => ({
                          ...p,
                          watermark_enabled: v,
                          watermark_opacity: p.watermark_opacity || 10,
                        }))
                      }
                      label={t("斜向防盗水印")}
                    />
                    {groupReportPrefs.watermark_enabled && (
                      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                        <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                          <span>{t("水印文案")}</span>
                          <input
                            type="text"
                            maxLength={64}
                            value={groupReportPrefs.watermark_text || ""}
                            onChange={(e) =>
                              setGroupReportPrefs((p) => ({
                                ...p,
                                watermark_text: e.target.value,
                              }))
                            }
                            placeholder={group.name || "Shione"}
                            className="field-input"
                          />
                        </label>
                        <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                          <div className="flex items-center justify-between">
                            <span>{t("水印透明度 (1%–35%)")}</span>
                            <span className="font-mono text-[var(--brand-ink)] tabular-nums">
                              {groupReportPrefs.watermark_opacity || 10}%
                            </span>
                          </div>
                          <input
                            type="range"
                            min={1}
                            max={35}
                            value={groupReportPrefs.watermark_opacity || 10}
                            onChange={(e) =>
                              setGroupReportPrefs((p) => ({
                                ...p,
                                watermark_opacity: Number(e.target.value),
                              }))
                            }
                            className="mt-2 w-full accent-[var(--brand)]"
                          />
                        </label>
                      </div>
                    )}
                  </div>

                  <div className="border-t border-[var(--line)] pt-4">
                    <ReportVisualPreview
                      latencyThresholds={groupReportPrefs.latency_thresholds}
                      speedThresholds={groupReportPrefs.speed_thresholds}
                      theme={normalizeReportTheme(groupReportPrefs.theme)}
                      style={normalizeReportStyle(groupReportPrefs.style)}
                      speedUnit={normalizeSpeedUnit(groupReportPrefs.speed_unit)}
                      colorPreset={normalizeReportColorPreset(
                        groupReportPrefs.color_preset
                      )}
                      latencyColor={normalizeReportLatencyColor(
                        groupReportPrefs.latency_color
                      )}
                      speedColor={normalizeReportSpeedColor(
                        groupReportPrefs.speed_color
                      )}
                      scaleTiers={normalizeScaleTiers(
                        groupReportPrefs.scale_tiers
                      )}
                      watermarkEnabled={Boolean(
                        groupReportPrefs.watermark_enabled
                      )}
                      watermarkText={groupReportPrefs.watermark_text || ""}
                      watermarkOpacity={groupReportPrefs.watermark_opacity || 10}
                      brand={group.name || instanceReportDefaults.brand || "Shione"}
                    />
                  </div>
                </div>
              </div>
            )}
          </div>
        </Card>
        </>
        )}

        {activeTab === "quota" && (
        /* Card 4: Monthly Limits */
        <Card
          title={
            <span className="inline-flex items-center gap-2">
              <Shield className="h-4 w-4 text-[var(--brand)]" />
              {t("群月度额度上限")}
            </span>
          }
          actions={
            <span className="text-xs tabular-nums text-[var(--muted)]">
              {t(
                "实例分配上限：任务 {0} · 下载 {1} · 上传 {2}",
                ceilingTasks,
                ceilingDl,
                ceilingUl
              )}
              {group.max_concurrency && group.max_concurrency > 0
                ? ` · ${t("并发 {0}", group.max_concurrency)}`
                : ""}
            </span>
          }
        >
          <LimitsEditor
            value={policy.limits}
            ceiling={group.limits}
            onChange={(limits) =>
              setPolicy((p) => (p ? { ...p, limits } : p))
            }
          />
        </Card>
        )}
        </fieldset>
      </form>

      {/* Group Audit Section */}
      {activeTab === "quota" && (
      <Card
        title={
          <span className="inline-flex items-center gap-2">
            <FileText className="h-4 w-4 text-[var(--brand)]" />
            {t("群组操作记录")}
          </span>
        }
        subtitle={t("记录本群策略与配额变更历史（最近 50 条）。")}
        actions={
          audit.length > 0 ? (
            <SearchInput
              value={auditSearch}
              onChange={setAuditSearch}
              size="sm"
              placeholder={t("筛选操作者或动作…")}
              containerClassName="w-full sm:w-56"
            />
          ) : undefined
        }
        noPadding
      >
        {audit.length === 0 ? (
          <div className="p-6">
            <EmptyState
              icon={<FileText className="h-5 w-5" />}
              title={t("暂无群组操作记录")}
              description={t("保存群策略或调整群配置后，审计记录将显示在此处。")}
            />
          </div>
        ) : filteredAudit.length === 0 ? (
          <div className="p-6 text-center text-xs text-[var(--muted)]">
            {t("暂无匹配的审计记录。")}
          </div>
        ) : (
          <div className="divide-y divide-[var(--line)] text-xs">
            {filteredAudit.map((a, i) => (
              <div
                key={`${a.at}-${i}`}
                className="flex flex-col gap-1.5 px-4 py-3 transition-colors hover:bg-[var(--surface-2)]/30 sm:flex-row sm:items-center sm:justify-between sm:gap-3 sm:px-6"
              >
                <div className="min-w-0 flex-1 space-y-0.5">
                  <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5">
                    <span className="font-medium text-[var(--ink)]">
                      {a.actor_name || a.actor}
                    </span>
                    <span className="break-all rounded-md bg-[var(--brand-soft)]/60 px-1.5 py-0.5 font-mono text-[11px] text-[var(--brand-ink)]">
                      {a.action}
                    </span>
                  </div>
                  {a.subject && (
                    <div className="truncate font-mono text-[11px] text-[var(--muted)]">
                      {a.subject}
                    </div>
                  )}
                </div>
                <span className="shrink-0 tabular-nums text-[var(--muted)]">
                  {formatDateTime(a.at)}
                </span>
              </div>
            ))}
          </div>
        )}
      </Card>
      )}

      {/* Sticky Unsaved Action Bar — persists across all sub-tabs */}
      <div
        className={`sticky bottom-[calc(4rem+max(env(safe-area-inset-bottom,0px),var(--tg-safe-area-inset-bottom,0px)))] z-20 rounded-xl px-4 py-3 transition-colors md:bottom-4 ${
          dirty
            ? "panel-elevated border-[var(--brand-line)]"
            : "card-surface"
        }`}
      >
        {saveError && (
          <p
            role="alert"
            className="mb-2.5 rounded-lg border border-[var(--bad-line)] bg-[var(--bad-soft)] px-3 py-2 text-xs font-medium text-[var(--bad)]"
          >
            {saveError}
          </p>
        )}
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex items-center gap-2">
            <span
              aria-hidden="true"
              className={`h-2 w-2 rounded-full ${
                saving
                  ? "bg-[var(--brand)]"
                  : dirty
                    ? "bg-[var(--warn)]"
                    : "bg-[var(--ok)]"
              }`}
            />
            <span
              role="status"
              className="text-xs font-medium text-[var(--ink-2)]"
            >
              {saving
                ? t("保存中…")
                : dirty
                  ? t("有未保存的修改")
                  : t("已生效")}
            </span>
          </div>
          <div className="flex items-center gap-2">
            {dirty && (
              <button
                type="button"
                disabled={saving}
                onClick={discardDraft}
                className="btn-secondary rounded-lg px-3.5 py-2 text-xs font-medium"
              >
                {t("放弃更改")}
              </button>
            )}
            <button
              type="submit"
              form={formId}
              disabled={
                saving ||
                !dirty ||
                hasInvalidAllowlist ||
                hasInvalidMaxSchedules
              }
              className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold"
            >
              {saving ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <Save className="h-3.5 w-3.5" />
              )}
              {t("保存群策略")}
            </button>
          </div>
        </div>
      </div>
    </div>
  );
}
