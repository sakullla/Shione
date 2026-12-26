import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  CalendarClock,
  Check,
  CheckCircle2,
  Clock,
  Edit3,
  ExternalLink,
  History,
  Layers,
  Loader2,
  Lock,
  MoreHorizontal,
  Pause,
  Play,
  Plus,
  RotateCcw,
  Shield,
  SlidersHorizontal,
  Trash2,
  Zap,
} from "lucide-react";
import { t } from "@/i18n";
import { notifyActiveTasksChanged, useApp } from "@/context/AppContext";
import { useToast } from "@/context/ToastContext";
import { api, apiDel, apiPost, apiPut } from "@/lib/api";
import {
  formatDateTime,
  formatRelativeTime,
  statusLabel,
  statusTone,
} from "@/lib/format";
import { navigateTo } from "@/lib/router";
import {
  AlertBanner,
  Badge,
  Card,
  DropdownMenu,
  EmptyState,
  Modal,
  PageHeader,
  SearchInput,
  SegmentedControl,
  Select,
  Skeleton,
  Toggle,
  type DropdownMenuItem,
} from "@/components/ui";
import type {
  AlertConfig,
  CatalogView,
  CronPreviewResponse,
  NodeFilter,
  Schedule,
  ScheduleInput,
  ScheduleListResponse,
  Subscription,
  SubscriptionListResponse,
  TaskStatus,
} from "@/types/api";

interface CronPreset {
  id: string;
  label: string;
  expr: string;
  intervalMinutes: number;
}

const CRON_PRESETS: readonly CronPreset[] = [
  { id: "30m", label: "每 30 分钟", expr: "*/30 * * * *", intervalMinutes: 30 },
  { id: "1h", label: "每小时", expr: "0 * * * *", intervalMinutes: 60 },
  { id: "6h", label: "每 6 小时", expr: "0 */6 * * *", intervalMinutes: 360 },
  { id: "12h", label: "每 12 小时", expr: "0 */12 * * *", intervalMinutes: 720 },
  { id: "daily-8", label: "每天 08:00", expr: "0 8 * * *", intervalMinutes: 1440 },
  { id: "daily-0", label: "每天 00:00", expr: "0 0 * * *", intervalMinutes: 1440 },
  { id: "weekly", label: "每周一 09:00", expr: "0 9 * * 1", intervalMinutes: 10080 },
];

function parseCommaList(raw: string): string[] {
  return raw
    .split(/[,，\n]/)
    .map((s) => s.trim())
    .filter(Boolean);
}

export function SchedulesPage({
  initialSubscriptionId,
}: {
  initialSubscriptionId?: string;
} = {}) {
  const { account, activeGroup, canManageGroup } = useApp();
  const { toast, confirm } = useToast();

  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");
  const [schedules, setSchedules] = useState<Schedule[]>([]);
  const [subscriptions, setSubscriptions] = useState<Subscription[]>([]);
  const [catalog, setCatalog] = useState<CatalogView | null>(null);
  const [meta, setMeta] = useState({
    canManage: true,
    schedulesEnabled: true,
    groupSchedulesEnabled: true,
    minCronIntervalMinutes: 15,
    maxSchedules: 0,
    zeroRetention: false,
    telegramConfigured: false,
    webhookConfigured: false,
  });

  // Filters
  const [search, setSearch] = useState("");
  const [filterSubId, setFilterSubId] = useState(
    (initialSubscriptionId || "").trim()
  );
  const [statusFilter, setStatusFilter] = useState<
    "all" | "enabled" | "paused" | "tripped"
  >("all");

  // Row action states
  const [togglingId, setTogglingId] = useState<string | null>(null);
  const [runningId, setRunningId] = useState<string | null>(null);
  const [deletingId, setDeletingId] = useState<string | null>(null);

  // Create / Edit modal state
  const [editorOpen, setEditorOpen] = useState(false);
  const [editingSchedule, setEditingSchedule] = useState<Schedule | null>(null);
  const [formSubId, setFormSubId] = useState("");
  const [formName, setFormName] = useState("");
  const [formCron, setFormCron] = useState("0 */6 * * *");
  const [formEnabled, setFormEnabled] = useState(true);
  const [formBackends, setFormBackends] = useState<string[]>([]);
  const [formRuleId, setFormRuleId] = useState("");
  const [formItems, setFormItems] = useState<string[]>([]);
  const [formInclude, setFormInclude] = useState("");
  const [formExclude, setFormExclude] = useState("");
  const [formAlertEnabled, setFormAlertEnabled] = useState(true);
  const [formMinPassRate, setFormMinPassRate] = useState("80");
  const [formAlertAllFailed, setFormAlertAllFailed] = useState(true);
  const [formMaxLatency, setFormMaxLatency] = useState("");
  const [formRequiredUnlocks, setFormRequiredUnlocks] = useState<string[]>([]);
  const [formNotifyTelegram, setFormNotifyTelegram] = useState(false);
  const [formNotifyWebhook, setFormNotifyWebhook] = useState(false);
  const [formTelegramChatId, setFormTelegramChatId] = useState("");
  const [formError, setFormError] = useState("");
  const [saving, setSaving] = useState(false);

  // Live Cron preview state
  const [cronPreview, setCronPreview] = useState<CronPreviewResponse | null>(
    null
  );
  const [cronPreviewLoading, setCronPreviewLoading] = useState(false);
  const cronSeqRef = useRef(0);
  const reqSeqRef = useRef(0);
  const prevGroupRef = useRef(activeGroup);

  const loadData = useCallback(async () => {
    const seq = ++reqSeqRef.current;
    setLoading(true);
    setLoadError("");
    try {
      const qs = activeGroup
        ? `?group_id=${encodeURIComponent(activeGroup)}`
        : "";
      const [schedRes, subRes, catRes] = await Promise.all([
        api<ScheduleListResponse>(`/v1/schedules${qs}`),
        api<SubscriptionListResponse>(`/v1/subscriptions${qs}`).catch(() => ({
          subscriptions: [],
          can_manage: false,
          zero_retention: false,
          retention_days: 7,
        })),
        api<CatalogView>(`/v1/catalog${qs}`).catch(() => null),
      ]);
      if (seq !== reqSeqRef.current) return;
      const nextSchedules = Array.isArray(schedRes.schedules)
        ? schedRes.schedules
        : [];
      const nextSubs = Array.isArray(subRes.subscriptions)
        ? subRes.subscriptions
        : [];
      setSchedules(nextSchedules);
      setSubscriptions(nextSubs);
      setFilterSubId((prev) => {
        if (!prev) return "";
        const exists =
          nextSubs.some((s) => s.id === prev) ||
          nextSchedules.some((sc) => sc.subscription_id === prev);
        return exists ? prev : "";
      });
      setCatalog(catRes);
      setMeta({
        canManage: Boolean(schedRes.can_manage),
        schedulesEnabled: Boolean(schedRes.schedules_enabled),
        groupSchedulesEnabled: Boolean(schedRes.group_schedules_enabled),
        minCronIntervalMinutes: schedRes.min_cron_interval_minutes || 15,
        maxSchedules: schedRes.max_schedules || 0,
        zeroRetention: Boolean(schedRes.zero_retention),
        telegramConfigured: Boolean(schedRes.telegram_configured),
        webhookConfigured: Boolean(schedRes.webhook_configured),
      });
    } catch (err) {
      if (seq !== reqSeqRef.current) return;
      setLoadError(
        err instanceof Error ? err.message : t("无法加载定时巡检计划。")
      );
    } finally {
      if (seq === reqSeqRef.current) setLoading(false);
    }
  }, [activeGroup]);

  useEffect(() => {
    setFilterSubId((initialSubscriptionId || "").trim());
  }, [initialSubscriptionId]);

  useEffect(() => {
    if (prevGroupRef.current !== activeGroup) {
      prevGroupRef.current = activeGroup;
      setFilterSubId("");
    }
    setSearch("");
    setStatusFilter("all");
    setEditorOpen(false);
    void loadData();
    return () => {
      reqSeqRef.current += 1;
      cronSeqRef.current += 1;
    };
  }, [activeGroup, loadData]);

  // Debounced Cron preview while modal is open
  useEffect(() => {
    if (!editorOpen) return;
    const expr = formCron.trim();
    if (!expr) {
      setCronPreview(null);
      return;
    }
    const seq = ++cronSeqRef.current;
    const timer = window.setTimeout(() => {
      setCronPreviewLoading(true);
      apiPost<CronPreviewResponse>("/v1/schedules/preview-cron", {
        cron_expr: expr,
        count: 5,
      })
        .then((res) => {
          if (seq !== cronSeqRef.current) return;
          setCronPreview(res);
        })
        .catch(() => {
          if (seq !== cronSeqRef.current) return;
          setCronPreview(null);
        })
        .finally(() => {
          if (seq === cronSeqRef.current) setCronPreviewLoading(false);
        });
    }, 260);
    return () => window.clearTimeout(timer);
  }, [editorOpen, formCron]);

  const spaceSchedulingAllowed =
    meta.schedulesEnabled && meta.groupSchedulesEnabled;
  const reachedCap =
    meta.maxSchedules > 0 && schedules.length >= meta.maxSchedules;
  const canCreate =
    meta.canManage &&
    spaceSchedulingAllowed &&
    subscriptions.length > 0 &&
    !reachedCap;

  const onlineBackends = useMemo(
    () => (catalog?.backends || []).filter((b) => b.state !== "offline"),
    [catalog]
  );

  const serviceItems = useMemo(
    () =>
      (catalog?.items || []).filter(
        (it) => it.category === "service" || it.id.startsWith("service.")
      ),
    [catalog]
  );

  const backendNameById = useMemo(
    () =>
      new Map((catalog?.backends || []).map((b) => [b.id, b.name || b.id])),
    [catalog]
  );

  const itemLabelById = useMemo(
    () => new Map((catalog?.items || []).map((it) => [it.id, it.label || it.id])),
    [catalog]
  );

  const ruleNameById = useMemo(
    () => new Map((catalog?.rules || []).map((r) => [r.id, r.name])),
    [catalog]
  );

  const stats = useMemo(() => {
    const total = schedules.length;
    const enabled = schedules.filter((s) => s.enabled).length;
    const tripped = schedules.filter((s) => !s.enabled && Boolean(s.paused_reason)).length;
    return { total, enabled, tripped };
  }, [schedules]);

  const filteredSchedules = useMemo(() => {
    const q = search.trim().toLowerCase();
    return schedules.filter((sc) => {
      if (filterSubId && sc.subscription_id !== filterSubId) return false;
      if (statusFilter === "enabled" && !sc.enabled) return false;
      if (statusFilter === "paused" && sc.enabled) return false;
      if (statusFilter === "tripped" && (sc.enabled || !sc.paused_reason)) {
        return false;
      }
      if (!q) return true;
      return (
        sc.name.toLowerCase().includes(q) ||
        (sc.subscription_name || "").toLowerCase().includes(q) ||
        sc.cron_expr.toLowerCase().includes(q)
      );
    });
  }, [schedules, filterSubId, statusFilter, search]);

  function openCreateModal(preselectedSubId?: string) {
    const defaultSub =
      (preselectedSubId &&
        subscriptions.find((s) => s.id === preselectedSubId)) ||
      (filterSubId && subscriptions.find((s) => s.id === filterSubId)) ||
      subscriptions[0] ||
      null;
    const defaultPreset =
      CRON_PRESETS.find(
        (p) => p.intervalMinutes >= Math.max(360, meta.minCronIntervalMinutes)
      ) || CRON_PRESETS[CRON_PRESETS.length - 1];
    setEditingSchedule(null);
    setFormSubId(defaultSub?.id || "");
    setFormName(defaultSub ? `${defaultSub.name} · ${t("定时巡检")}` : "");
    setFormCron(defaultPreset.expr);
    setFormEnabled(true);
    setFormBackends(defaultSub?.default_backends || []);
    setFormRuleId(defaultSub?.default_rule_id || "");
    setFormItems(defaultSub?.default_items || []);
    setFormInclude("");
    setFormExclude("");
    setFormAlertEnabled(meta.telegramConfigured || meta.webhookConfigured);
    setFormMinPassRate("80");
    setFormAlertAllFailed(true);
    setFormMaxLatency("");
    setFormRequiredUnlocks([]);
    setFormNotifyTelegram(meta.telegramConfigured);
    setFormNotifyWebhook(meta.webhookConfigured);
    setFormTelegramChatId("");
    setFormError("");
    setCronPreview(null);
    setEditorOpen(true);
  }

  function openEditModal(sc: Schedule) {
    setEditingSchedule(sc);
    setFormSubId(sc.subscription_id);
    setFormName(sc.name);
    setFormCron(sc.cron_expr);
    setFormEnabled(sc.enabled);
    setFormBackends(sc.backends || []);
    setFormRuleId(sc.rule_id || "");
    setFormItems(sc.items || []);
    setFormInclude((sc.filter?.include || []).join(", "));
    setFormExclude((sc.filter?.exclude || []).join(", "));
    setFormAlertEnabled(Boolean(sc.alert_config?.enabled));
    setFormMinPassRate(
      sc.alert_config?.min_pass_rate ? String(sc.alert_config.min_pass_rate) : ""
    );
    setFormAlertAllFailed(Boolean(sc.alert_config?.alert_on_all_failed));
    setFormMaxLatency(
      sc.alert_config?.max_min_latency_ms
        ? String(sc.alert_config.max_min_latency_ms)
        : ""
    );
    setFormRequiredUnlocks(sc.alert_config?.required_unlocks || []);
    setFormNotifyTelegram(Boolean(sc.alert_config?.notify_telegram));
    setFormNotifyWebhook(Boolean(sc.alert_config?.notify_webhook));
    setFormTelegramChatId(
      sc.alert_config?.telegram_chat_id
        ? String(sc.alert_config.telegram_chat_id)
        : ""
    );
    setFormError("");
    setCronPreview(null);
    setEditorOpen(true);
  }

  async function handleSaveSchedule(e: React.FormEvent) {
    e.preventDefault();
    if (!formSubId) {
      setFormError(t("请选择要巡检的已保存订阅源。"));
      return;
    }
    if (!formName.trim()) {
      setFormError(t("请填写定时巡检计划名称。"));
      return;
    }
    if (!formCron.trim()) {
      setFormError(t("请填写 Cron 调度表达式。"));
      return;
    }
    if (cronPreview && !cronPreview.valid) {
      setFormError(cronPreview.error || t("Cron 表达式无效或触发频率超过策略限制。"));
      return;
    }

    const minPass = formMinPassRate.trim() ? Number(formMinPassRate) : 0;
    if (Number.isNaN(minPass) || minPass < 0 || minPass > 100) {
      setFormError(t("最低可用率阈值需在 0 至 100 之间。"));
      return;
    }
    const maxLat = formMaxLatency.trim() ? Number(formMaxLatency) : 0;
    if (Number.isNaN(maxLat) || maxLat < 0) {
      setFormError(t("最低延迟告警阈值不能为负数。"));
      return;
    }
    let chatId = 0;
    if (formTelegramChatId.trim()) {
      const parsed = Number(formTelegramChatId.trim());
      if (!Number.isInteger(parsed)) {
        setFormError(t("Telegram Chat ID 必须为整数（群组通常为负数）。"));
        return;
      }
      chatId = parsed;
    }

    const filter: NodeFilter = {};
    const inc = parseCommaList(formInclude);
    const exc = parseCommaList(formExclude);
    if (inc.length) filter.include = inc;
    if (exc.length) filter.exclude = exc;

    const alertConfig: AlertConfig = {
      enabled: formAlertEnabled,
      min_pass_rate: formAlertEnabled && minPass > 0 ? minPass : undefined,
      alert_on_all_failed: formAlertEnabled ? formAlertAllFailed : false,
      max_min_latency_ms: formAlertEnabled && maxLat > 0 ? maxLat : undefined,
      required_unlocks:
        formAlertEnabled && formRequiredUnlocks.length > 0
          ? formRequiredUnlocks
          : undefined,
      notify_telegram: formAlertEnabled ? formNotifyTelegram : false,
      notify_webhook: formAlertEnabled ? formNotifyWebhook : false,
      telegram_chat_id:
        formAlertEnabled && formNotifyTelegram && chatId !== 0
          ? chatId
          : undefined,
    };

    const payload: ScheduleInput = {
      group_id: activeGroup || undefined,
      subscription_id: formSubId,
      name: formName.trim(),
      cron_expr: formCron.trim(),
      enabled: formEnabled,
      backends: formBackends,
      rule_id: formRuleId || undefined,
      items: formRuleId ? undefined : formItems.length > 0 ? formItems : undefined,
      filter,
      alert_config: alertConfig,
    };

    setFormError("");
    setSaving(true);
    try {
      const saved = editingSchedule
        ? await apiPut<Schedule>(
            `/v1/schedules/${encodeURIComponent(editingSchedule.id)}`,
            payload
          )
        : await apiPost<Schedule>("/v1/schedules", payload);
      setSchedules((prev) =>
        editingSchedule
          ? prev.map((item) => (item.id === saved.id ? saved : item))
          : [saved, ...prev]
      );
      setEditorOpen(false);
      toast(
        editingSchedule
          ? t("已更新定时巡检「{0}」。", saved.name)
          : t("已创建定时巡检「{0}」。", saved.name),
        "ok"
      );
    } catch (err) {
      setFormError(err instanceof Error ? err.message : t("保存定时巡检失败。"));
    } finally {
      setSaving(false);
    }
  }

  async function handleToggle(sc: Schedule, targetEnabled: boolean) {
    if (togglingId) return;
    setTogglingId(sc.id);
    try {
      const updated = await apiPost<Schedule>(
        `/v1/schedules/${encodeURIComponent(sc.id)}/toggle`,
        { enabled: targetEnabled }
      );
      setSchedules((prev) =>
        prev.map((item) => (item.id === updated.id ? updated : item))
      );
      toast(
        updated.enabled
          ? t("已启用并恢复巡检计划「{0}」。", updated.name)
          : t("已暂停巡检计划「{0}」。", updated.name),
        "ok"
      );
    } catch (err) {
      toast(err instanceof Error ? err.message : t("切换计划状态失败。"), "error");
    } finally {
      setTogglingId(null);
    }
  }

  async function handleRunNow(sc: Schedule) {
    if (runningId) return;
    setRunningId(sc.id);
    try {
      const st = await apiPost<TaskStatus>(
        `/v1/schedules/${encodeURIComponent(sc.id)}/run-now`,
        {}
      );
      notifyActiveTasksChanged();
      toast(t("已立即触发巡检「{0}」。", sc.name), "ok");
      navigateTo(`task/${encodeURIComponent(st.task_id)}`);
    } catch (err) {
      toast(err instanceof Error ? err.message : t("立即执行巡检失败。"), "error");
    } finally {
      setRunningId(null);
    }
  }

  async function handleDelete(sc: Schedule) {
    const ok = await confirm({
      title: t("删除定时巡检"),
      message: t(
        "确定删除定时巡检「{0}」？已执行的历史任务与趋势记录会继续保留。",
        sc.name
      ),
      confirmText: t("确认删除"),
      danger: true,
    });
    if (!ok) return;
    setDeletingId(sc.id);
    try {
      await apiDel(`/v1/schedules/${encodeURIComponent(sc.id)}`);
      setSchedules((prev) => prev.filter((item) => item.id !== sc.id));
      toast(t("已删除定时巡检「{0}」。", sc.name), "ok");
    } catch (err) {
      toast(err instanceof Error ? err.message : t("删除定时巡检失败。"), "error");
    } finally {
      setDeletingId(null);
    }
  }

  if (loading) return <Skeleton kind="list" />;

  const channelSummary =
    meta.telegramConfigured && meta.webhookConfigured
      ? "Telegram + Webhook"
      : meta.telegramConfigured
        ? "Telegram"
        : meta.webhookConfigured
          ? "Webhook"
          : "";

  const noNotifyChannels = !meta.telegramConfigured && !meta.webhookConfigured;

  function buildScheduleMenuItems(sc: Schedule): DropdownMenuItem[] {
    const items: DropdownMenuItem[] = [];
    if (sc.can_edit) {
      items.push(
        {
          id: "toggle",
          label: sc.enabled ? t("暂停") : t("启用"),
          icon: sc.enabled ? (
            <Pause className="h-3.5 w-3.5" />
          ) : (
            <Play className="h-3.5 w-3.5" />
          ),
          disabled:
            Boolean(togglingId) || (!sc.enabled && !spaceSchedulingAllowed),
          onSelect: () => void handleToggle(sc, !sc.enabled),
        },
        {
          id: "edit",
          label: t("编辑计划"),
          icon: <Edit3 className="h-3.5 w-3.5" />,
          onSelect: () => openEditModal(sc),
        }
      );
    }
    items.push({
      id: "history",
      label: t("历史与趋势"),
      icon: <History className="h-3.5 w-3.5" />,
      onSelect: () =>
        navigateTo(
          `history?tab=trends&sub=${encodeURIComponent(sc.subscription_id)}`
        ),
    });
    if (sc.can_edit) {
      items.push({
        id: "delete",
        label: t("删除计划"),
        icon: <Trash2 className="h-3.5 w-3.5" />,
        tone: "danger",
        dividerBefore: true,
        disabled: deletingId === sc.id,
        onSelect: () => void handleDelete(sc),
      });
    }
    return items;
  }

  return (
    <div className="space-y-4 sm:space-y-5">
      <PageHeader
        title={t("定时巡检")}
        actions={
          <>
            <button
              type="button"
              onClick={() => navigateTo("subscriptions")}
              className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3 py-2 text-xs font-medium"
            >
              <Layers className="h-3.5 w-3.5 text-[var(--brand)]" />
              <span>{t("管理订阅库")}</span>
            </button>
            {meta.canManage && (
              <button
                type="button"
                disabled={!canCreate}
                title={
                  !spaceSchedulingAllowed
                    ? t("当前空间未开启定时巡检")
                    : subscriptions.length === 0
                      ? t("请先在订阅库添加一个订阅源")
                      : reachedCap
                        ? t("已达到当前空间计划数量上限（{0}）", meta.maxSchedules)
                        : undefined
                }
                onClick={() => openCreateModal()}
                className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-3.5 py-2 text-xs font-semibold"
              >
                <Plus className="h-3.5 w-3.5" />
                <span>{t("新建巡检计划")}</span>
              </button>
            )}
          </>
        }
      />

      {loadError && (
        <AlertBanner
          tone="bad"
          title={t("加载定时巡检失败")}
          actions={
            <button
              type="button"
              onClick={() => void loadData()}
              className="btn-secondary rounded-lg px-3 py-1.5 text-xs font-medium"
            >
              {t("重试")}
            </button>
          }
        >
          {loadError}
        </AlertBanner>
      )}

      {!meta.schedulesEnabled ? (
        <AlertBanner
          tone="warn"
          title={t("实例全局定时巡检已关闭")}
          actions={
            account?.role === "admin" && !activeGroup ? (
              <a
                href="#admin/integrations"
                className="btn-secondary rounded-lg px-3 py-1.5 text-xs font-medium"
              >
                {t("前往系统治理开启")}
              </a>
            ) : undefined
          }
        >
          {t("实例管理员当前已暂停全站定时巡检调度，开启后方可创建与自动执行计划。")}
        </AlertBanner>
      ) : activeGroup && !meta.groupSchedulesEnabled ? (
        <AlertBanner
          tone="warn"
          title={t("当前群空间策略未开启定时巡检")}
          actions={
            canManageGroup ? (
              <a
                href="#admin"
                className="btn-secondary rounded-lg px-3 py-1.5 text-xs font-medium"
              >
                {t("前往群空间管理")}
              </a>
            ) : undefined
          }
        >
          {t("群管理员可在「群空间管理」中启用本群定时巡检并配置计划数量上限。")}
        </AlertBanner>
      ) : null}

      {activeGroup && !meta.canManage && (
        <AlertBanner tone="info" title={t("群定时巡检（只读模式）")}>
          {t("仅群管理员可创建、修改、启停或手动触发群定时巡检计划。")}
        </AlertBanner>
      )}

      {meta.zeroRetention && (
        <AlertBanner tone="warn" title={t("零存留模式提示")}>
          <div className="flex items-center gap-1.5">
            <Shield className="h-3.5 w-3.5 shrink-0" />
            <span>
              {t("巡检计划仍可按周期执行并触发异常告警，但历史趋势点与任务快照不会落盘留存。")}
            </span>
          </div>
        </AlertBanner>
      )}

      {/* Quiet Inline Summary Strip + Borderless Filter Bar */}
      <div className="space-y-2.5">
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-[var(--muted)] tabular-nums">
          <span>
            {t("巡检计划")}{" "}
            <strong className="font-semibold text-[var(--ink)]">
              {meta.maxSchedules > 0
                ? `${stats.total} / ${meta.maxSchedules}`
                : stats.total}
            </strong>
          </span>
          <span aria-hidden="true" className="opacity-45">
            ·
          </span>
          <span>
            <strong className="font-semibold text-[var(--ok)]">
              {stats.enabled}
            </strong>{" "}
            {t("运行中")}
          </span>
          {stats.tripped > 0 && (
            <>
              <span aria-hidden="true" className="opacity-45">
                ·
              </span>
              <span className="font-semibold text-[var(--bad)]">
                {stats.tripped} {t("熔断暂停")}
              </span>
            </>
          )}
          <span aria-hidden="true" className="opacity-45">
            ·
          </span>
          <span>
            {t("最小调度间隔")} {t("{0} 分钟", meta.minCronIntervalMinutes)}
          </span>
          {channelSummary && (
            <>
              <span aria-hidden="true" className="opacity-45">
                ·
              </span>
              <span className="text-[var(--ink-2)]">{channelSummary}</span>
            </>
          )}
        </div>

        {(schedules.length > 0 || filterSubId) && (
          <div className="flex flex-wrap items-center justify-between gap-2.5">
            <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2">
              <SearchInput
                size="sm"
                value={search}
                onChange={setSearch}
                placeholder={t("搜索计划名称、订阅源或 Cron…")}
                aria-label={t("搜索巡检计划")}
                containerClassName="w-full sm:w-64"
              />
              {subscriptions.length > 0 && (
                <Select
                  ariaLabel={t("按订阅筛选")}
                  value={filterSubId}
                  onChange={setFilterSubId}
                  className="min-h-8 w-full py-1 text-xs sm:w-52"
                  options={[
                    { value: "", label: t("全部订阅源") },
                    ...subscriptions.map((s) => ({
                      value: s.id,
                      label: s.name,
                    })),
                  ]}
                />
              )}
            </div>

            <SegmentedControl<"all" | "enabled" | "paused" | "tripped">
              size="sm"
              ariaLabel={t("按状态筛选")}
              value={statusFilter}
              onChange={setStatusFilter}
              options={[
                { value: "all", label: t("全部") },
                { value: "enabled", label: t("运行中") },
                { value: "paused", label: t("已暂停") },
                {
                  value: "tripped",
                  label: t("熔断"),
                  badge: stats.tripped > 0 ? stats.tripped : undefined,
                },
              ]}
            />
          </div>
        )}
      </div>

      {/* Main List / Empty States */}
      {subscriptions.length === 0 && schedules.length === 0 ? (
        <EmptyState
          icon={<Layers className="h-5 w-5" />}
          title={t("请先添加订阅源")}
          description={t(
            "定时巡检基于订阅库中的已保存订阅运行。先收藏至少一个常用订阅源，即可一键配置周期自动巡检与告警。"
          )}
          action={
            <button
              type="button"
              onClick={() => navigateTo("subscriptions")}
              className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold"
            >
              <Layers className="h-3.5 w-3.5" />
              {t("前往订阅库")}
            </button>
          }
        />
      ) : schedules.length === 0 ? (
        <EmptyState
          icon={<CalendarClock className="h-5 w-5" />}
          title={t("还没有定时巡检计划")}
          description={
            noNotifyChannels
              ? t(
                  "未配置 Telegram 或 Webhook 时，定时巡检仍会照常执行并记录健康趋势，仅不发送外部告警推送。"
                )
              : t(
                  "为重要订阅配置每小时、每 6 小时或每日自动测速，自动绘制可用率/延迟/速率趋势并在节点异常时及时推送通知。"
                )
          }
          action={
            <div className="flex flex-wrap items-center justify-center gap-2">
              {canCreate && (
                <button
                  type="button"
                  onClick={() => openCreateModal(filterSubId || undefined)}
                  className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold"
                >
                  <Plus className="h-3.5 w-3.5" />
                  {t("创建第一个巡检计划")}
                </button>
              )}
              {noNotifyChannels && account?.role === "admin" && !activeGroup && (
                <a
                  href="#admin/integrations"
                  className="btn-secondary rounded-lg px-3.5 py-2 text-xs font-medium"
                >
                  {t("配置通知通道")}
                </a>
              )}
            </div>
          }
        />
      ) : filteredSchedules.length === 0 ? (
        <EmptyState
          icon={<CalendarClock className="h-5 w-5" />}
          title={t("当前筛选下没有巡检计划")}
          description={
            filterSubId
              ? t("该订阅尚未配置定时巡检计划，可直接为其创建一条新计划。")
              : t("请调整搜索关键词或状态筛选条件。")
          }
          action={
            <div className="flex flex-wrap items-center justify-center gap-2">
              {filterSubId && canCreate && (
                <button
                  type="button"
                  onClick={() => openCreateModal(filterSubId)}
                  className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-3.5 py-1.5 text-xs font-semibold"
                >
                  <Plus className="h-3.5 w-3.5" />
                  {t("为此订阅创建巡检")}
                </button>
              )}
              <button
                type="button"
                onClick={() => {
                  setSearch("");
                  setFilterSubId("");
                  setStatusFilter("all");
                }}
                className="btn-secondary rounded-lg px-3.5 py-1.5 text-xs font-medium"
              >
                {t("显示全部计划")}
              </button>
            </div>
          }
        />
      ) : (
        <Card noPadding className="overflow-hidden">
          <div className="divide-y divide-[var(--line)]">
            {filteredSchedules.map((sc) => {
              const tripped = !sc.enabled && Boolean(sc.paused_reason);
              const isToggling = togglingId === sc.id;
              const isRunning = runningId === sc.id;
              const alert = sc.alert_config || { enabled: false };
              const alertParts: string[] = [];
              if (alert.enabled) {
                if (alert.min_pass_rate) {
                  alertParts.push(t("可用率 < {0}%", alert.min_pass_rate));
                }
                if (alert.alert_on_all_failed) {
                  alertParts.push(t("全失败"));
                }
                if (alert.max_min_latency_ms) {
                  alertParts.push(t("延迟 > {0}ms", alert.max_min_latency_ms));
                }
                if (alert.required_unlocks && alert.required_unlocks.length > 0) {
                  alertParts.push(
                    t("必解锁 {0} 项", alert.required_unlocks.length)
                  );
                }
              }
              const notifyTargets: string[] = [];
              if (alert.enabled && alert.notify_telegram) notifyTargets.push("Telegram");
              if (alert.enabled && alert.notify_webhook) notifyTargets.push("Webhook");

              const dotClass = sc.enabled
                ? "bg-[var(--ok)] text-[var(--ok)] status-pulse"
                : tripped
                  ? "bg-[var(--bad)]"
                  : "bg-[var(--muted)]";

              const lastTone = sc.last_status ? statusTone(sc.last_status) : "neutral";
              const lastToneTextClass =
                lastTone === "ok"
                  ? "text-[var(--ok)]"
                  : lastTone === "warn"
                    ? "text-[var(--warn)]"
                    : lastTone === "bad"
                      ? "text-[var(--bad)]"
                      : "text-[var(--ink-2)]";

              return (
                <div
                  key={sc.id}
                  className={`space-y-2.5 px-4 py-3.5 transition-colors hover:bg-[var(--surface-2)]/35 sm:px-5 ${
                    tripped ? "bg-[var(--bad-soft)]/15" : ""
                  }`}
                >
                  <div className="flex flex-col gap-2.5 sm:flex-row sm:items-center sm:justify-between">
                    <div className="min-w-0 flex-1 space-y-1">
                      {/* Tier 1: Status dot + Name + Subscription Link */}
                      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                        <span
                          aria-hidden="true"
                          title={
                            sc.enabled
                              ? t("运行中")
                              : tripped
                                ? t("熔断暂停")
                                : t("已暂停")
                          }
                          className={`h-2 w-2 shrink-0 rounded-full ${dotClass}`}
                        />
                        <h3 className="truncate text-sm font-semibold tracking-tight text-[var(--ink)]">
                          {sc.name}
                        </h3>
                        {tripped && (
                          <Badge tone="bad">{t("熔断暂停")}</Badge>
                        )}
                        {!sc.can_edit && (
                          <span className="inline-flex items-center gap-0.5 text-[11px] text-[var(--muted)]">
                            <Lock className="h-2.5 w-2.5" />
                            {t("只读")}
                          </span>
                        )}
                        <span aria-hidden="true" className="text-xs text-[var(--muted)] opacity-45">
                          ·
                        </span>
                        <button
                          type="button"
                          onClick={() =>
                            navigateTo(
                              `subscriptions/${encodeURIComponent(sc.subscription_id)}`
                            )
                          }
                          className="truncate text-xs font-medium text-[var(--brand-ink)] hover:underline"
                        >
                          {sc.subscription_name || sc.subscription_id}
                        </button>
                      </div>

                      {/* Tier 2: Flat inline cron · next run · last result · alert metadata */}
                      <div className="flex flex-wrap items-center gap-x-1.5 gap-y-0.5 text-xs text-[var(--muted)] tabular-nums">
                        <code className="font-mono text-[11px] font-medium text-[var(--ink-2)]">
                          {sc.cron_expr}
                        </code>
                        <span aria-hidden="true" className="opacity-45">
                          ·
                        </span>
                        <span>
                          {t("下次计划执行")}{" "}
                          <span className="font-mono text-[11px] text-[var(--ink-2)]">
                            {sc.enabled && sc.next_run_at
                              ? formatDateTime(sc.next_run_at)
                              : t("已停用")}
                          </span>
                        </span>
                        <span aria-hidden="true" className="opacity-45">
                          ·
                        </span>
                        {sc.last_run_at ? (
                          <span className="inline-flex flex-wrap items-center gap-1">
                            <span>
                              {t("最近一次巡检")}{" "}
                              {formatRelativeTime(sc.last_run_at)}
                            </span>
                            {sc.last_status && (
                              <span className={`font-medium ${lastToneTextClass}`}>
                                {statusLabel(sc.last_status)}
                              </span>
                            )}
                            {sc.last_task_id && (
                              <a
                                href={`#task/${encodeURIComponent(sc.last_task_id)}`}
                                className="inline-flex items-center gap-0.5 font-medium text-[var(--brand-ink)] hover:underline"
                              >
                                {t("查看报告")}
                                <ExternalLink className="h-3 w-3" />
                              </a>
                            )}
                          </span>
                        ) : (
                          <span>{t("尚未执行")}</span>
                        )}
                        {alert.enabled && (alertParts.length > 0 || notifyTargets.length > 0) && (
                          <>
                            <span aria-hidden="true" className="opacity-45">
                              ·
                            </span>
                            <span className="text-[var(--ink-2)]">
                              {[...alertParts, ...notifyTargets].join(" · ")}
                            </span>
                          </>
                        )}
                        {sc.backends && sc.backends.length > 0 && (
                          <>
                            <span aria-hidden="true" className="opacity-45">
                              ·
                            </span>
                            <span>
                              {sc.backends
                                .map((id) => backendNameById.get(id) || id)
                                .join(" + ")}
                            </span>
                          </>
                        )}
                        {sc.rule_id && (
                          <>
                            <span aria-hidden="true" className="opacity-45">
                              ·
                            </span>
                            <span>
                              {ruleNameById.get(sc.rule_id) || sc.rule_id}
                            </span>
                          </>
                        )}
                      </div>
                    </div>

                    {/* Primary Action + Overflow Menu */}
                    <div className="flex shrink-0 items-center gap-1.5">
                      {sc.can_edit && (
                        <button
                          type="button"
                          disabled={Boolean(runningId) || !spaceSchedulingAllowed}
                          onClick={() => void handleRunNow(sc)}
                          className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium"
                        >
                          {isRunning ? (
                            <Loader2 className="h-3.5 w-3.5 animate-spin" />
                          ) : (
                            <Zap className="h-3.5 w-3.5 text-[var(--brand)]" />
                          )}
                          <span>{t("立即执行")}</span>
                        </button>
                      )}
                      <DropdownMenu
                        ariaLabel={t("更多操作")}
                        align="right"
                        minWidth={164}
                        items={buildScheduleMenuItems(sc)}
                        triggerClassName="btn-ghost inline-flex h-8 w-8 items-center justify-center rounded-lg text-[var(--muted)] hover:text-[var(--ink)]"
                        trigger={<MoreHorizontal className="h-4 w-4" />}
                      />
                    </div>
                  </div>

                  {/* Circuit Breaker Alert Banner (only when tripped) */}
                  {tripped && (
                    <AlertBanner
                      tone="bad"
                      title={t(
                        "自动熔断已暂停（连续失败 {0} 次）",
                        sc.consecutive_failures
                      )}
                      actions={
                        sc.can_edit && spaceSchedulingAllowed ? (
                          <button
                            type="button"
                            disabled={Boolean(togglingId)}
                            onClick={() => void handleToggle(sc, true)}
                            className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-semibold"
                          >
                            {isToggling ? (
                              <Loader2 className="h-3.5 w-3.5 animate-spin" />
                            ) : (
                              <RotateCcw className="h-3.5 w-3.5" />
                            )}
                            <span>{t("重置并一键恢复")}</span>
                          </button>
                        ) : undefined
                      }
                    >
                      {sc.paused_reason}
                    </AlertBanner>
                  )}
                </div>
              );
            })}
          </div>
        </Card>
      )}

      {/* Create / Edit Schedule Modal (Clean Hairline-Divided Sections) */}
      <Modal
        open={editorOpen}
        onClose={() => !saving && setEditorOpen(false)}
        title={editingSchedule ? t("编辑定时巡检计划") : t("新建定时巡检计划")}
        subtitle={t(
          "按周期自动测速并沉淀订阅趋势；任务严格计入所属空间月度配额，连续失败达到阈值自动熔断暂停。"
        )}
        size="xl"
        footer={
          <>
            <button
              type="button"
              disabled={saving}
              onClick={() => setEditorOpen(false)}
              className="btn-secondary rounded-lg px-3.5 py-2 text-xs font-medium"
            >
              {t("取消")}
            </button>
            <button
              type="submit"
              form="schedule-editor-form"
              disabled={saving || Boolean(cronPreview && !cronPreview.valid)}
              className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold"
            >
              {saving && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
              <span>{editingSchedule ? t("保存修改") : t("创建计划")}</span>
            </button>
          </>
        }
      >
        <form
          id="schedule-editor-form"
          onSubmit={(e) => void handleSaveSchedule(e)}
          className="space-y-5"
        >
          {formError && <AlertBanner tone="bad" title={formError} />}

          {/* Section 1: Basic & Subscription */}
          <div className="grid grid-cols-1 gap-3.5 sm:grid-cols-2">
            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("关联订阅源")} *</span>
              <Select
                ariaLabel={t("关联订阅源")}
                value={formSubId}
                onChange={(nextId) => {
                  setFormSubId(nextId);
                  if (!editingSchedule) {
                    const matched = subscriptions.find((s) => s.id === nextId);
                    if (matched && !formName.trim()) {
                      setFormName(`${matched.name} · ${t("定时巡检")}`);
                    }
                  }
                }}
                options={subscriptions.map((s) => ({
                  value: s.id,
                  label: `${s.name} (${s.source_preview})`,
                }))}
              />
            </label>

            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("巡检计划名称")} *</span>
              <input
                type="text"
                required
                maxLength={100}
                value={formName}
                onChange={(e) => setFormName(e.target.value)}
                placeholder={t("例如：主力机场每日巡检")}
                className="field-input"
              />
            </label>
          </div>

          {/* Section 2: Cron Schedule & Live 5-Run Preview */}
          <div className="space-y-3 border-t border-[var(--line)] pt-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="inline-flex items-center gap-1.5 text-xs font-semibold text-[var(--ink)]">
                <Clock className="h-3.5 w-3.5 text-[var(--brand)]" />
                {t("调度周期与 Cron 表达式")}
              </span>
              <span className="text-[11px] text-[var(--muted)] tabular-nums">
                {t("最小间隔限制 ≥ {0} 分钟", meta.minCronIntervalMinutes)}
              </span>
            </div>

            <div className="flex flex-wrap gap-1.5">
              {CRON_PRESETS.map((preset) => {
                const blockedByMin =
                  preset.intervalMinutes < meta.minCronIntervalMinutes;
                const active = formCron.trim() === preset.expr;
                return (
                  <button
                    key={preset.id}
                    type="button"
                    disabled={blockedByMin}
                    onClick={() => setFormCron(preset.expr)}
                    className={`rounded-lg border px-2.5 py-1 text-xs font-medium transition-colors ${
                      active
                        ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                        : blockedByMin
                          ? "cursor-not-allowed border-[var(--line)] bg-[var(--surface-2)] text-[var(--muted)] opacity-50"
                          : "border-[var(--line)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--brand-line)]"
                    }`}
                  >
                    {t(preset.label)}
                  </button>
                );
              })}
            </div>

            <div className="grid grid-cols-1 gap-4 sm:grid-cols-[minmax(0,220px)_1fr] sm:items-start">
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("5 字段 Cron（分 时 日 月 周）")}</span>
                <input
                  type="text"
                  required
                  value={formCron}
                  onChange={(e) => setFormCron(e.target.value)}
                  placeholder="0 */6 * * *"
                  className="field-input font-mono text-xs"
                />
              </label>

              {/* Flat Live Next 5 Runs Preview */}
              <div className="rounded-lg bg-[var(--surface-2)]/45 px-3.5 py-2.5 text-xs">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="font-medium text-[var(--ink-2)]">
                    {t("未来 5 次触发预览")}
                  </span>
                  {cronPreviewLoading ? (
                    <span className="inline-flex items-center gap-1 text-[11px] text-[var(--muted)]">
                      <Loader2 className="h-3 w-3 animate-spin" />
                      {t("校验中…")}
                    </span>
                  ) : cronPreview ? (
                    <div className="flex items-center gap-2 text-[11px]">
                      <span
                        className={`inline-flex items-center gap-1 font-medium ${
                          cronPreview.valid
                            ? "text-[var(--ok)]"
                            : "text-[var(--bad)]"
                        }`}
                      >
                        {cronPreview.valid && (
                          <CheckCircle2 className="h-3 w-3" />
                        )}
                        {cronPreview.valid ? t("有效") : t("无效")}
                      </span>
                      {cronPreview.timezone && (
                        <span className="font-mono text-[var(--muted)]">
                          {cronPreview.timezone}
                        </span>
                      )}
                    </div>
                  ) : null}
                </div>

                {cronPreview?.error && (
                  <p className="mt-1.5 text-xs font-medium text-[var(--bad)]">
                    {cronPreview.error}
                  </p>
                )}

                {cronPreview?.next_runs && cronPreview.next_runs.length > 0 ? (
                  <ol className="mt-2 grid grid-cols-1 gap-1 sm:grid-cols-2">
                    {cronPreview.next_runs.map((iso, idx) => (
                      <li
                        key={iso}
                        className="flex items-center gap-1.5 font-mono text-[11px] tabular-nums text-[var(--ink-2)]"
                      >
                        <span className="text-[10px] text-[var(--muted)]">
                          {idx + 1}.
                        </span>
                        <span>{formatDateTime(iso)}</span>
                      </li>
                    ))}
                  </ol>
                ) : (
                  !cronPreviewLoading &&
                  !cronPreview?.error && (
                    <p className="mt-1.5 text-[11px] text-[var(--muted)]">
                      {t("输入 5 字段标准 Cron 或 @hourly / @daily 以实时计算触发时间。")}
                    </p>
                  )
                )}
              </div>
            </div>
          </div>

          {/* Section 3: Backends, Rule & Filter */}
          {catalog && (
            <div className="space-y-3 border-t border-[var(--line)] pt-4">
              <div className="flex items-center gap-1.5 text-xs font-semibold text-[var(--ink)]">
                <SlidersHorizontal className="h-3.5 w-3.5 text-[var(--brand)]" />
                <span>{t("测速配置（留空自动继承订阅或空间默认）")}</span>
              </div>

              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("关联常用预设")}</span>
                  <Select
                    ariaLabel={t("关联常用预设")}
                    value={formRuleId}
                    onChange={(v) => {
                      setFormRuleId(v);
                      if (v) setFormItems([]);
                    }}
                    options={[
                      { value: "", label: t("继承订阅 / 空间默认") },
                      ...(catalog.rules || []).map((r) => ({
                        value: r.id,
                        label: r.name,
                      })),
                    ]}
                  />
                </label>

                {!formRuleId && (catalog.quick_presets || []).length > 0 && (
                  <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                    <span className="flex items-center justify-between gap-2">
                      <span>{t("快速填充检测方案")}</span>
                      {formItems.length > 0 && (
                        <button
                          type="button"
                          onClick={() => setFormItems([])}
                          className="text-[11px] font-medium text-[var(--brand-ink)] hover:underline"
                        >
                          {t("恢复继承默认")}
                        </button>
                      )}
                    </span>
                    <Select
                      ariaLabel={t("快速填充检测方案")}
                      value=""
                      onChange={(presetId) => {
                        const found = (catalog.quick_presets || []).find(
                          (p) => p.id === presetId
                        );
                        if (found) setFormItems(found.items || []);
                      }}
                      options={[
                        {
                          value: "",
                          label:
                            formItems.length > 0
                              ? t("已指定 {0} 个检测项（可重新套用）", formItems.length)
                              : t("选择快速方案填充检测项…"),
                        },
                        ...(catalog.quick_presets || []).map((p) => ({
                          value: p.id,
                          label: `${p.name} (${(p.items || []).length})`,
                        })),
                      ]}
                    />
                  </label>
                )}
              </div>

              {onlineBackends.length > 0 && (
                <div className="space-y-1.5">
                  <span className="block text-xs font-medium text-[var(--ink-2)]">
                    {t("指定测速后端（留空自动跟随默认）")}
                  </span>
                  <div className="flex flex-wrap gap-1.5">
                    {onlineBackends.map((bk) => {
                      const active = formBackends.includes(bk.id);
                      return (
                        <button
                          key={bk.id}
                          type="button"
                          aria-pressed={active}
                          onClick={() =>
                            setFormBackends((prev) =>
                              prev.includes(bk.id)
                                ? prev.filter((id) => id !== bk.id)
                                : [...prev, bk.id]
                            )
                          }
                          className={`inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1 text-xs font-medium transition-colors ${
                            active
                              ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                              : "border-[var(--line)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--brand-line)]"
                          }`}
                        >
                          {active && <Check className="h-3 w-3" />}
                          <span>{bk.name || bk.id}</span>
                        </button>
                      );
                    })}
                  </div>
                </div>
              )}

              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("仅保留节点包含（逗号分隔）")}</span>
                  <input
                    type="text"
                    value={formInclude}
                    onChange={(e) => setFormInclude(e.target.value)}
                    placeholder={t("例如：香港, 日本")}
                    className="field-input"
                  />
                </label>
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("排除节点包含（逗号分隔）")}</span>
                  <input
                    type="text"
                    value={formExclude}
                    onChange={(e) => setFormExclude(e.target.value)}
                    placeholder={t("例如：过期, 官网, 剩余流量")}
                    className="field-input"
                  />
                </label>
              </div>
            </div>
          )}

          {/* Section 4: Anomaly Alert Rules & Channels */}
          <div className="space-y-3 border-t border-[var(--line)] pt-4">
            <Toggle
              checked={formAlertEnabled}
              onChange={setFormAlertEnabled}
              label={t("开启异常阈值告警")}
              description={t(
                "巡检完成后若节点可用率、延迟或关键解锁未达标，自动向已选通道推送摘要与报告直达链接。"
              )}
            />

            {noNotifyChannels && (
              <p className="text-xs leading-relaxed text-[var(--muted)]">
                {t(
                  "未配置 Telegram 或 Webhook 时，定时巡检仍会照常执行并记录健康趋势，仅不发送外部告警推送。"
                )}
                {account?.role === "admin" && !activeGroup && (
                  <>
                    {" "}
                    <a
                      href="#admin/integrations"
                      onClick={() => setEditorOpen(false)}
                      className="font-medium text-[var(--brand-ink)] hover:underline"
                    >
                      {t("配置通知通道")} →
                    </a>
                  </>
                )}
              </p>
            )}

            {formAlertEnabled && (
              <div className="space-y-3.5 pt-1">
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                    <span>{t("可用率低于 (%) 触发告警")}</span>
                    <input
                      type="number"
                      min={0}
                      max={100}
                      step="1"
                      value={formMinPassRate}
                      onChange={(e) => setFormMinPassRate(e.target.value)}
                      placeholder={t("例如：80（留空不检测）")}
                      className="field-input tabular-nums"
                    />
                  </label>
                  <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                    <span>{t("最低延迟超过 (ms) 触发告警")}</span>
                    <input
                      type="number"
                      min={0}
                      step="10"
                      value={formMaxLatency}
                      onChange={(e) => setFormMaxLatency(e.target.value)}
                      placeholder={t("例如：350（留空不检测）")}
                      className="field-input tabular-nums"
                    />
                  </label>
                </div>

                <Toggle
                  checked={formAlertAllFailed}
                  onChange={setFormAlertAllFailed}
                  label={t("全部节点失败时立即告警")}
                />

                {serviceItems.length > 0 && (
                  <div className="space-y-1.5">
                    <span className="block text-xs font-medium text-[var(--ink-2)]">
                      {t("必解锁关键服务（任一项全节点未命中则告警）")}
                    </span>
                    <div className="flex max-h-28 flex-wrap gap-1.5 overflow-y-auto py-1">
                      {serviceItems.map((it) => {
                        const active = formRequiredUnlocks.includes(it.id);
                        return (
                          <button
                            key={it.id}
                            type="button"
                            aria-pressed={active}
                            onClick={() =>
                              setFormRequiredUnlocks((prev) =>
                                prev.includes(it.id)
                                  ? prev.filter((id) => id !== it.id)
                                  : [...prev, it.id]
                              )
                            }
                            className={`inline-flex items-center gap-1 rounded-md border px-2 py-0.5 text-xs font-medium transition-colors ${
                              active
                                ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                                : "border-[var(--line)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--line-strong)]"
                            }`}
                          >
                            {active && <Check className="h-3 w-3" />}
                            <span>{itemLabelById.get(it.id) || it.label}</span>
                          </button>
                        );
                      })}
                    </div>
                  </div>
                )}

                <div className="grid grid-cols-1 gap-4 border-t border-[var(--line)] pt-3.5 sm:grid-cols-2">
                  <div className="space-y-2">
                    <div className="flex items-center justify-between gap-2">
                      <Toggle
                        checked={formNotifyTelegram}
                        onChange={setFormNotifyTelegram}
                        label="Telegram"
                      />
                      <span
                        className={`text-[11px] font-medium ${
                          meta.telegramConfigured
                            ? "text-[var(--ok)]"
                            : "text-[var(--muted)]"
                        }`}
                      >
                        {meta.telegramConfigured ? t("已就绪") : t("未配置")}
                      </span>
                    </div>
                    {formNotifyTelegram && (
                      <label className="block space-y-1 text-[11px] text-[var(--muted)]">
                        <span>{t("目标 Chat ID（留空默认发往绑定私聊或当前群）")}</span>
                        <input
                          type="text"
                          value={formTelegramChatId}
                          onChange={(e) => setFormTelegramChatId(e.target.value)}
                          placeholder={t("留空自动识别")}
                          className="field-input font-mono text-xs"
                        />
                      </label>
                    )}
                  </div>

                  <div className="space-y-2">
                    <div className="flex items-center justify-between gap-2">
                      <Toggle
                        checked={formNotifyWebhook}
                        onChange={setFormNotifyWebhook}
                        label="Webhook"
                      />
                      <span
                        className={`text-[11px] font-medium ${
                          meta.webhookConfigured
                            ? "text-[var(--ok)]"
                            : "text-[var(--muted)]"
                        }`}
                      >
                        {meta.webhookConfigured ? t("已就绪") : t("未配置")}
                      </span>
                    </div>
                    <p className="text-[11px] leading-relaxed text-[var(--muted)]">
                      {t("使用管理后台「集成与接入」中配置的 Webhook 回调地址与签名密钥推送 JSON 告警。")}
                    </p>
                  </div>
                </div>
              </div>
            )}
          </div>

          <div className="border-t border-[var(--line)] pt-4">
            <Toggle
              checked={formEnabled}
              onChange={setFormEnabled}
              label={t("保存后立即启用调度")}
              description={t("启用后将清除历史熔断状态，并按当前时间向前对齐至下一次触发。")}
            />
          </div>
        </form>
      </Modal>
    </div>
  );
}
