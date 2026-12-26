import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  Calendar,
  CalendarClock,
  Check,
  Edit3,
  ExternalLink,
  Gauge,
  History,
  Layers,
  LayoutGrid,
  List,
  Loader2,
  Lock,
  MoreHorizontal,
  Play,
  Plus,
  RefreshCw,
  Shield,
  SlidersHorizontal,
  Trash2,
  TrendingUp,
  Zap,
} from "lucide-react";
import { t } from "@/i18n";
import { notifyActiveTasksChanged, useApp } from "@/context/AppContext";
import { useToast } from "@/context/ToastContext";
import { api, apiDel, apiPost, apiPut } from "@/lib/api";
import {
  detectInputSummary,
  formatBytes,
  formatRelativeTime,
  formatUnixDate,
  MiB,
  statusTone,
} from "@/lib/format";
import { navigateTo } from "@/lib/router";
import {
  DEFAULT_SPEED_UNIT,
  formatSpeed,
  normalizeSpeedUnit,
} from "@/lib/speedUnit";
import {
  AlertBanner,
  Badge,
  Card,
  Drawer,
  DropdownMenu,
  EmptyState,
  Modal,
  PageHeader,
  SearchInput,
  SegmentedControl,
  Select,
  Skeleton,
  type DropdownMenuItem,
} from "@/components/ui";
import { TrendChart } from "@/components/TrendChart";
import type {
  CatalogView,
  Subscription,
  SubscriptionInput,
  SubscriptionListResponse,
  SubscriptionRefreshResponse,
  SubscriptionSourceKind,
  SubscriptionTrendsResponse,
  TaskStatus,
  TrendWindow,
} from "@/types/api";

const MAX_SOURCE_BYTES = 16 * MiB;

function sourceKindLabel(kind: SubscriptionSourceKind): string {
  switch (kind) {
    case "url":
      return t("订阅链接");
    case "share_links":
      return t("分享链接");
    case "native_yaml":
      return t("YAML 配置");
    default:
      return t("节点来源");
  }
}

function parseTagsInput(raw: string): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const part of raw.split(/[,，\n]/)) {
    const clean = part.trim();
    if (!clean) continue;
    const key = clean.toLowerCase();
    if (seen.has(key)) continue;
    seen.add(key);
    out.push(clean);
  }
  return out;
}

function passRateTone(rate: number): "ok" | "warn" | "bad" {
  if (rate >= 80) return "ok";
  if (rate >= 40) return "warn";
  return "bad";
}

function statusDotClass(state?: string): string {
  switch (statusTone(state)) {
    case "ok":
      return "bg-[var(--ok)]";
    case "warn":
      return "bg-[var(--warn)]";
    case "bad":
      return "bg-[var(--bad)]";
    case "info":
      return "bg-[var(--info)]";
    default:
      return "bg-[var(--muted)]";
  }
}

function SubTrafficMini({ sub }: { sub: Subscription }) {
  const info = sub.sub_info;
  // Hide traffic strip cleanly when upstream provides no traffic headers
  if (!info) return null;

  const upload = Math.max(0, Number(info.upload || 0));
  const download = Math.max(0, Number(info.download || 0));
  const used = upload + download;
  const total = Math.max(0, Number(info.total || 0));
  const pct = total > 0 ? Math.min(100, Math.round((used / total) * 100)) : 0;
  const expireSec = Number(info.expire || 0);
  const expireDate = formatUnixDate(expireSec);
  const daysLeft =
    expireSec > 0 ? Math.ceil((expireSec - Math.floor(Date.now() / 1000)) / 86400) : null;
  const isExpired = daysLeft !== null && daysLeft < 0;

  const barColor =
    pct >= 95
      ? "bg-[var(--bad)]"
      : pct >= 80
        ? "bg-[var(--warn)]"
        : "bg-[var(--brand)]";

  return (
    <div className="space-y-1.5 border-t border-[var(--line)] pt-2.5 text-[11px] tabular-nums">
      <div className="flex flex-wrap items-center justify-between gap-1.5">
        <span className="inline-flex items-center gap-1.5 font-medium text-[var(--ink-2)]">
          <Gauge className="h-3 w-3 text-[var(--muted)]" />
          <span>
            {formatBytes(used)}
            {total > 0 ? ` / ${formatBytes(total)}` : ""}
          </span>
          {total > 0 && (
            <span
              className={`font-mono font-semibold ${
                pct >= 95
                  ? "text-[var(--bad)]"
                  : pct >= 80
                    ? "text-[var(--warn)]"
                    : "text-[var(--muted)]"
              }`}
            >
              {pct}%
            </span>
          )}
        </span>

        {expireDate && (
          <span
            className={`inline-flex items-center gap-1 font-medium ${
              isExpired
                ? "text-[var(--bad)]"
                : daysLeft !== null && daysLeft <= 7
                  ? "text-[var(--warn)]"
                  : "text-[var(--muted)]"
            }`}
          >
            <Calendar className="h-3 w-3" />
            {isExpired
              ? t("已过期 ({0})", expireDate)
              : daysLeft !== null
                ? t("剩余 {0} 天", daysLeft)
                : expireDate}
          </span>
        )}
      </div>

      {total > 0 && (
        <div className="h-1 w-full overflow-hidden rounded-full bg-[var(--surface-3)]">
          <div
            className={`h-full rounded-full transition-[width] duration-300 ${barColor}`}
            style={{ width: `${Math.max(used > 0 ? 2 : 0, pct)}%` }}
          />
        </div>
      )}
    </div>
  );
}

export function SubscriptionsPage({
  initialSubscriptionId,
}: {
  initialSubscriptionId?: string;
} = {}) {
  const { activeGroup } = useApp();
  const { toast, confirm } = useToast();

  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");
  const [subscriptions, setSubscriptions] = useState<Subscription[]>([]);
  const [canManage, setCanManage] = useState(true);
  const [zeroRetention, setZeroRetention] = useState(false);
  const [catalog, setCatalog] = useState<CatalogView | null>(null);

  // Filters & view state
  const [search, setSearch] = useState("");
  const [activeTag, setActiveTag] = useState("");
  const [viewMode, setViewMode] = useState<"cards" | "list">("cards");

  // Per-item action states
  const [runningId, setRunningId] = useState<string | null>(null);
  const [refreshingId, setRefreshingId] = useState<string | null>(null);
  const [refreshNoticeById, setRefreshNoticeById] = useState<
    Record<string, { tone: "warn" | "info"; text: string }>
  >({});
  const [deletingId, setDeletingId] = useState<string | null>(null);

  // Create / Edit modal state
  const [editorOpen, setEditorOpen] = useState(false);
  const [editingSub, setEditingSub] = useState<Subscription | null>(null);
  const [loadingSource, setLoadingSource] = useState(false);
  const [formName, setFormName] = useState("");
  const [formNote, setFormNote] = useState("");
  const [formTags, setFormTags] = useState("");
  const [formKind, setFormKind] = useState<SubscriptionSourceKind>("url");
  const [formSource, setFormSource] = useState("");
  const [formPresetId, setFormPresetId] = useState("");
  const [formRuleId, setFormRuleId] = useState("");
  const [formBackends, setFormBackends] = useState<string[]>([]);
  const [formError, setFormError] = useState("");
  const [saving, setSaving] = useState(false);

  // Trend drawer state
  const [trendSub, setTrendSub] = useState<Subscription | null>(null);
  const [trendWindow, setTrendWindow] = useState<TrendWindow>("30d");
  const [trendLoading, setTrendLoading] = useState(false);
  const [trendError, setTrendError] = useState("");
  const [trendData, setTrendData] = useState<SubscriptionTrendsResponse | null>(
    null
  );

  const reqSeqRef = useRef(0);
  const trendReqRef = useRef(0);
  const editReqSeqRef = useRef(0);
  const formKindManualRef = useRef(false);
  const handledInitialRef = useRef("");

  const speedUnit = useMemo(
    () =>
      normalizeSpeedUnit(
        catalog?.preferences?.report_prefs?.speed_unit ||
          catalog?.report_defaults?.speed_unit ||
          DEFAULT_SPEED_UNIT
      ),
    [catalog]
  );

  const loadData = useCallback(async () => {
    const seq = ++reqSeqRef.current;
    setLoading(true);
    setLoadError("");
    try {
      const qs = activeGroup
        ? `?group_id=${encodeURIComponent(activeGroup)}`
        : "";
      const [subRes, catRes] = await Promise.all([
        api<SubscriptionListResponse>(`/v1/subscriptions${qs}`),
        api<CatalogView>(`/v1/catalog${qs}`).catch(() => null),
      ]);
      if (seq !== reqSeqRef.current) return;
      setSubscriptions(Array.isArray(subRes.subscriptions) ? subRes.subscriptions : []);
      setCanManage(Boolean(subRes.can_manage));
      setZeroRetention(Boolean(subRes.zero_retention));
      setCatalog(catRes);
    } catch (err) {
      if (seq !== reqSeqRef.current) return;
      setLoadError(
        err instanceof Error ? err.message : t("无法加载订阅库数据。")
      );
    } finally {
      if (seq === reqSeqRef.current) setLoading(false);
    }
  }, [activeGroup]);

  useEffect(() => {
    editReqSeqRef.current += 1;
    setLoadingSource(false);
    setActiveTag("");
    setSearch("");
    setTrendSub(null);
    setEditorOpen(false);
    setRefreshNoticeById({});
    void loadData();
    return () => {
      reqSeqRef.current += 1;
      trendReqRef.current += 1;
      editReqSeqRef.current += 1;
    };
  }, [loadData]);

  const loadTrends = useCallback(
    async (subId: string, win: TrendWindow) => {
      const seq = ++trendReqRef.current;
      setTrendLoading(true);
      setTrendError("");
      try {
        const res = await api<SubscriptionTrendsResponse>(
          `/v1/subscriptions/${encodeURIComponent(subId)}/trends?window=${encodeURIComponent(win)}`
        );
        if (seq !== trendReqRef.current) return;
        setTrendData(res);
      } catch (err) {
        if (seq !== trendReqRef.current) return;
        setTrendError(
          err instanceof Error ? err.message : t("无法加载该订阅的历史趋势。")
        );
      } finally {
        if (seq === trendReqRef.current) setTrendLoading(false);
      }
    },
    []
  );

  const openTrendDrawer = useCallback(
    (sub: Subscription) => {
      setTrendSub(sub);
      setTrendData(null);
      void loadTrends(sub.id, trendWindow);
    },
    [loadTrends, trendWindow]
  );

  // Auto-open subscription detail/trend drawer when navigated via #subscriptions/:id
  useEffect(() => {
    const targetId = (initialSubscriptionId || "").trim();
    if (!targetId || loading || handledInitialRef.current === targetId) return;
    const found = subscriptions.find((s) => s.id === targetId);
    if (found) {
      handledInitialRef.current = targetId;
      openTrendDrawer(found);
    }
  }, [initialSubscriptionId, loading, subscriptions, openTrendDrawer]);

  const allTags = useMemo(() => {
    const counts = new Map<string, number>();
    for (const sub of subscriptions) {
      for (const tag of sub.tags || []) {
        counts.set(tag, (counts.get(tag) || 0) + 1);
      }
    }
    return Array.from(counts.entries()).sort((a, b) => b[1] - a[1]);
  }, [subscriptions]);

  const filteredSubscriptions = useMemo(() => {
    const q = search.trim().toLowerCase();
    const tagLower = activeTag.toLowerCase();
    return subscriptions.filter((sub) => {
      if (tagLower) {
        const hasTag = (sub.tags || []).some(
          (tg) => tg.toLowerCase() === tagLower
        );
        if (!hasTag) return false;
      }
      if (!q) return true;
      return (
        sub.name.toLowerCase().includes(q) ||
        (sub.note || "").toLowerCase().includes(q) ||
        (sub.source_preview || "").toLowerCase().includes(q) ||
        (sub.tags || []).some((tg) => tg.toLowerCase().includes(q))
      );
    });
  }, [subscriptions, search, activeTag]);

  const stats = useMemo(() => {
    const total = subscriptions.length;
    const tested = subscriptions.filter(
      (s) => s.last_summary && s.last_summary.nodes_total > 0
    );
    const healthySubs = tested.filter(
      (s) => (s.last_summary?.pass_rate || 0) >= 80
    ).length;
    const avgPass =
      tested.length > 0
        ? tested.reduce((acc, s) => acc + (s.last_summary?.pass_rate || 0), 0) /
          tested.length
        : null;
    const totalSchedules = subscriptions.reduce(
      (acc, s) => acc + (s.schedule_count || 0),
      0
    );
    const coveredSubs = subscriptions.filter(
      (s) => (s.schedule_count || 0) > 0
    ).length;
    return { total, testedCount: tested.length, healthySubs, avgPass, totalSchedules, coveredSubs };
  }, [subscriptions]);

  const onlineBackends = useMemo(
    () => (catalog?.backends || []).filter((b) => b.state !== "offline"),
    [catalog]
  );

  function closeEditorModal() {
    editReqSeqRef.current += 1;
    setLoadingSource(false);
    setEditorOpen(false);
  }

  function openCreateModal() {
    editReqSeqRef.current += 1;
    formKindManualRef.current = false;
    setEditingSub(null);
    setFormName("");
    setFormNote("");
    setFormTags("");
    setFormKind("url");
    setFormSource("");
    setFormPresetId("");
    setFormRuleId("");
    setFormBackends([]);
    setFormError("");
    setLoadingSource(false);
    setEditorOpen(true);
  }

  async function openEditModal(sub: Subscription) {
    const seq = ++editReqSeqRef.current;
    formKindManualRef.current = false;
    setEditingSub(sub);
    setFormName(sub.name);
    setFormNote(sub.note || "");
    setFormTags((sub.tags || []).join(", "));
    setFormKind(sub.source_kind || "url");
    setFormSource("");
    setFormPresetId(sub.default_preset_id || "");
    setFormRuleId(sub.default_rule_id || "");
    setFormBackends(sub.default_backends || []);
    setFormError("");
    setEditorOpen(true);
    setLoadingSource(true);
    try {
      const full = await api<Subscription>(
        `/v1/subscriptions/${encodeURIComponent(sub.id)}?include_source=1`
      );
      if (seq !== editReqSeqRef.current) return;
      setFormSource(full.source || "");
      setFormKind(full.source_kind || sub.source_kind || "url");
    } catch {
      // Allow metadata-only edit even if source decrypt fails
    } finally {
      if (seq === editReqSeqRef.current) {
        setLoadingSource(false);
      }
    }
  }

  const formSourceBytes = useMemo(
    () => new Blob([formSource]).size,
    [formSource]
  );
  const formSourceSummary = useMemo(
    () => detectInputSummary(formSource),
    [formSource]
  );

  async function handleSaveSubscription(e: React.FormEvent) {
    e.preventDefault();
    const cleanName = formName.trim();
    if (!cleanName) {
      setFormError(t("请填写订阅名称。"));
      return;
    }
    if (!editingSub && !formSource.trim()) {
      setFormError(t("请粘贴订阅链接、分享链接或 YAML 节点配置。"));
      return;
    }
    if (formSourceBytes > MAX_SOURCE_BYTES) {
      setFormError(
        t(
          "输入内容已超过 16 MiB 上限（当前 {0}），请精简后再试。",
          formatBytes(formSourceBytes)
        )
      );
      return;
    }
    if (formKind === "url" && formSource.trim()) {
      const trimmed = formSource.trim();
      if (!/^https?:\/\/\S+$/i.test(trimmed)) {
        setFormError(t("订阅链接需为有效的 http:// 或 https:// 地址。"));
        return;
      }
    }

    setFormError("");
    setSaving(true);
    try {
      const payload: SubscriptionInput = {
        group_id: activeGroup || undefined,
        name: cleanName,
        note: formNote.trim(),
        tags: parseTagsInput(formTags),
        source_kind: formKind,
        default_rule_id: formRuleId || undefined,
        default_preset_id: formRuleId ? undefined : formPresetId || undefined,
        default_items:
          editingSub &&
          formRuleId === (editingSub.default_rule_id || "") &&
          formPresetId === (editingSub.default_preset_id || "")
            ? editingSub.default_items
            : undefined,
        default_backends: formBackends,
      };
      if (formSource.trim()) {
        payload.source = formSource.trim();
      }
      const saved = editingSub
        ? await apiPut<Subscription>(
            `/v1/subscriptions/${encodeURIComponent(editingSub.id)}`,
            payload
          )
        : await apiPost<Subscription>("/v1/subscriptions", payload);

      setSubscriptions((prev) => {
        if (editingSub) {
          return prev.map((item) => (item.id === saved.id ? saved : item));
        }
        return [saved, ...prev];
      });
      if (trendSub?.id === saved.id) {
        setTrendSub(saved);
      }
      closeEditorModal();
      toast(
        editingSub
          ? t("已更新订阅「{0}」。", saved.name)
          : t("已收藏订阅「{0}」。", saved.name),
        "ok"
      );
    } catch (err) {
      setFormError(err instanceof Error ? err.message : t("保存订阅失败。"));
    } finally {
      setSaving(false);
    }
  }

  async function handleRefreshInfo(sub: Subscription) {
    if (refreshingId) return;
    setRefreshingId(sub.id);
    setRefreshNoticeById((prev) => {
      const next = { ...prev };
      delete next[sub.id];
      return next;
    });
    try {
      const res = await apiPost<SubscriptionRefreshResponse>(
        `/v1/subscriptions/${encodeURIComponent(sub.id)}/refresh-info`
      );
      if (res.subscription) {
        setSubscriptions((prev) =>
          prev.map((item) =>
            item.id === res.subscription.id ? res.subscription : item
          )
        );
        if (trendSub?.id === res.subscription.id) {
          setTrendSub(res.subscription);
        }
      }
      if (res.available) {
        toast(t("已刷新「{0}」的流量与到期信息。", sub.name), "ok");
      } else {
        const msg = res.message || t("该订阅未提供流量信息或上游暂不可达。");
        setRefreshNoticeById((prev) => ({
          ...prev,
          [sub.id]: { tone: "warn", text: msg },
        }));
        toast(msg, "info");
      }
    } catch (err) {
      const msg = err instanceof Error ? err.message : t("刷新流量信息失败。");
      setRefreshNoticeById((prev) => ({
        ...prev,
        [sub.id]: { tone: "warn", text: msg },
      }));
      toast(msg, "error");
    } finally {
      setRefreshingId(null);
    }
  }

  async function handleQuickRun(sub: Subscription) {
    if (runningId) return;
    setRunningId(sub.id);
    try {
      const task = await apiPost<TaskStatus>(
        `/v1/subscriptions/${encodeURIComponent(sub.id)}/run`,
        {}
      );
      notifyActiveTasksChanged();
      toast(t("已为「{0}」发起一键测速。", sub.name), "ok");
      navigateTo(`task/${encodeURIComponent(task.task_id)}`);
    } catch (err) {
      toast(
        err instanceof Error ? err.message : t("一键开测失败，可载入工作台调整配置后重试。"),
        "error"
      );
    } finally {
      setRunningId(null);
    }
  }

  async function handleDelete(sub: Subscription) {
    const ok = await confirm({
      title: t("删除订阅源"),
      message: t(
        "确定删除订阅「{0}」？关联的定时巡检计划也将被移除，但已生成的历史报告与任务记录会完整保留。",
        sub.name
      ),
      confirmText: t("确认删除"),
      danger: true,
    });
    if (!ok) return;
    setDeletingId(sub.id);
    try {
      await apiDel(`/v1/subscriptions/${encodeURIComponent(sub.id)}`);
      setSubscriptions((prev) => prev.filter((item) => item.id !== sub.id));
      if (trendSub?.id === sub.id) setTrendSub(null);
      toast(t("已删除订阅「{0}」。", sub.name), "ok");
    } catch (err) {
      toast(err instanceof Error ? err.message : t("删除订阅失败。"), "error");
    } finally {
      setDeletingId(null);
    }
  }

  if (loading) return <Skeleton kind="list" />;

  function buildSubMenuItems(sub: Subscription): DropdownMenuItem[] {
    const items: DropdownMenuItem[] = [
      {
        id: "trend",
        label: t("查看历史趋势"),
        icon: <TrendingUp className="h-3.5 w-3.5" />,
        onSelect: () => openTrendDrawer(sub),
      },
    ];
    if (sub.can_edit && sub.source_kind === "url") {
      items.push({
        id: "refresh",
        label: t("刷新流量"),
        icon: (
          <RefreshCw
            className={`h-3.5 w-3.5 ${refreshingId === sub.id ? "animate-spin" : ""}`}
          />
        ),
        disabled: Boolean(refreshingId),
        onSelect: () => void handleRefreshInfo(sub),
      });
    }
    if (sub.can_edit) {
      items.push(
        {
          id: "schedule",
          label: t("配置定时巡检"),
          icon: <CalendarClock className="h-3.5 w-3.5" />,
          onSelect: () =>
            navigateTo(`schedules?sub=${encodeURIComponent(sub.id)}`),
        },
        {
          id: "edit",
          label: t("编辑订阅"),
          icon: <Edit3 className="h-3.5 w-3.5" />,
          onSelect: () => void openEditModal(sub),
        },
        {
          id: "delete",
          label: t("删除订阅"),
          icon: <Trash2 className="h-3.5 w-3.5" />,
          tone: "danger",
          dividerBefore: true,
          disabled: deletingId === sub.id,
          onSelect: () => void handleDelete(sub),
        }
      );
    }
    return items;
  }

  return (
    <div className="space-y-4 sm:space-y-5">
      <PageHeader
        title={t("订阅库")}
        actions={
          <>
            <button
              type="button"
              onClick={() => navigateTo("schedules")}
              className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3 py-2 text-xs font-medium"
            >
              <CalendarClock className="h-3.5 w-3.5 text-[var(--brand)]" />
              <span>{t("定时巡检")}</span>
            </button>
            {canManage && (
              <button
                type="button"
                onClick={openCreateModal}
                className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-3.5 py-2 text-xs font-semibold"
              >
                <Plus className="h-3.5 w-3.5" />
                <span>{t("新增订阅")}</span>
              </button>
            )}
          </>
        }
      />

      {loadError && (
        <AlertBanner
          tone="bad"
          title={t("加载订阅库失败")}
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

      {zeroRetention && (
        <AlertBanner tone="warn" title={t("当前实例处于零存留模式")}>
          {t(
            "订阅源配置会继续安全加密保存，但关联任务的历史趋势数据与任务快照不会持久化保留。"
          )}
        </AlertBanner>
      )}

      {activeGroup && !canManage && (
        <AlertBanner tone="info" title={t("群共享订阅库（只读模式）")}>
          {t(
            "仅群管理员可新增、编辑、刷新或删除群订阅源；您可以直接点击一键开测、载入工作台按群策略测速或查看历史趋势。"
          )}
        </AlertBanner>
      )}

      {/* Quiet Inline Summary Strip + Borderless Filter Toolbar */}
      {subscriptions.length > 0 && (
        <div className="space-y-2.5">
          <div className="flex flex-wrap items-center justify-between gap-2.5">
            <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2.5">
              <SearchInput
                size="sm"
                value={search}
                onChange={setSearch}
                placeholder={t("搜索订阅名称、域名摘要、备注或标签…")}
                aria-label={t("搜索订阅")}
                containerClassName="w-full sm:w-72"
              />
              <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-xs text-[var(--muted)] tabular-nums">
                <span>
                  <strong className="font-semibold text-[var(--ink)]">
                    {stats.total}
                  </strong>{" "}
                  {t("订阅")}
                </span>
                {stats.avgPass !== null && (
                  <>
                    <span aria-hidden="true" className="opacity-45">
                      ·
                    </span>
                    <span>
                      {t("平均可用率")}{" "}
                      <strong
                        className={`font-semibold ${
                          stats.avgPass >= 80
                            ? "text-[var(--ok)]"
                            : stats.avgPass >= 40
                              ? "text-[var(--warn)]"
                              : "text-[var(--bad)]"
                        }`}
                      >
                        {stats.avgPass.toFixed(1)}%
                      </strong>
                    </span>
                  </>
                )}
                {stats.totalSchedules > 0 && (
                  <>
                    <span aria-hidden="true" className="opacity-45">
                      ·
                    </span>
                    <span>
                      <strong className="font-semibold text-[var(--ink)]">
                        {stats.totalSchedules}
                      </strong>{" "}
                      {t("定时巡检")}
                    </span>
                  </>
                )}
              </div>
            </div>

            <SegmentedControl<"cards" | "list">
              size="sm"
              ariaLabel={t("视图切换")}
              value={viewMode}
              onChange={setViewMode}
              options={[
                {
                  value: "cards",
                  label: t("卡片"),
                  icon: <LayoutGrid className="h-3.5 w-3.5" />,
                },
                {
                  value: "list",
                  label: t("列表"),
                  icon: <List className="h-3.5 w-3.5" />,
                },
              ]}
            />
          </div>

          {allTags.length > 0 && (
            <div className="flex flex-wrap items-center gap-1.5">
              <button
                type="button"
                aria-pressed={!activeTag}
                onClick={() => setActiveTag("")}
                className={`rounded-md px-2 py-0.5 text-xs font-medium transition-colors ${
                  !activeTag
                    ? "bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                    : "text-[var(--muted)] hover:bg-[var(--surface-2)] hover:text-[var(--ink)]"
                }`}
              >
                {t("全部")} ({subscriptions.length})
              </button>
              {allTags.map(([tag, count]) => {
                const active = activeTag.toLowerCase() === tag.toLowerCase();
                return (
                  <button
                    key={tag}
                    type="button"
                    aria-pressed={active}
                    onClick={() => setActiveTag(active ? "" : tag)}
                    className={`rounded-md px-2 py-0.5 text-xs font-medium tabular-nums transition-colors ${
                      active
                        ? "bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                        : "text-[var(--muted)] hover:bg-[var(--surface-2)] hover:text-[var(--ink)]"
                    }`}
                  >
                    #{tag} <span className="opacity-70">{count}</span>
                  </button>
                );
              })}
            </div>
          )}
        </div>
      )}

      {/* Main Subscriptions Grid / List */}
      {subscriptions.length === 0 ? (
        <EmptyState
          icon={<Layers className="h-5 w-5" />}
          title={
            activeGroup
              ? t("本群尚未添加共享订阅源")
              : t("还没有收藏的订阅源")
          }
          description={
            canManage
              ? t(
                  "将常用订阅链接、分享链接或 YAML 配置存入订阅库（静态加密存储），即可随时查看流量与健康趋势、一键开测或配置定时巡检。"
                )
              : t("当前群空间尚未由群管理员配置共享订阅源，请先在测速工作台手动输入节点来源。")
          }
          action={
            canManage ? (
              <button
                type="button"
                onClick={openCreateModal}
                className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold"
              >
                <Plus className="h-3.5 w-3.5" />
                {t("添加第一个订阅")}
              </button>
            ) : (
              <button
                type="button"
                onClick={() => navigateTo("home")}
                className="btn-secondary rounded-lg px-4 py-2 text-xs font-medium"
              >
                {t("前往测速工作台")}
              </button>
            )
          }
        />
      ) : filteredSubscriptions.length === 0 ? (
        <EmptyState
          icon={<Layers className="h-5 w-5" />}
          title={t("没有匹配的订阅源")}
          description={t("请调整搜索关键词或切换标签筛选条件。")}
          action={
            <button
              type="button"
              onClick={() => {
                setSearch("");
                setActiveTag("");
              }}
              className="btn-secondary rounded-lg px-3.5 py-1.5 text-xs font-medium"
            >
              {t("清空筛选")}
            </button>
          }
        />
      ) : viewMode === "cards" ? (
        <div className="grid grid-cols-1 gap-3.5 md:grid-cols-2">
          {filteredSubscriptions.map((sub) => {
            const summary = sub.last_summary;
            const isRunning = runningId === sub.id;
            const notice = refreshNoticeById[sub.id];
            const hasHealth = Boolean(summary && summary.nodes_total > 0);
            const rateTone =
              hasHealth && summary ? passRateTone(summary.pass_rate) : null;
            return (
              <article
                key={sub.id}
                className="card-surface flex flex-col justify-between rounded-xl p-4 sm:p-5"
              >
                <div className="space-y-2.5">
                  {/* Top Title & Quiet Metadata */}
                  <div className="flex items-start justify-between gap-2.5">
                    <div className="min-w-0 flex-1">
                      <div className="flex items-center gap-2">
                        <h3 className="truncate text-sm font-semibold tracking-tight text-[var(--ink)] sm:text-[15px]">
                          {sub.name}
                        </h3>
                        {!sub.can_edit && (
                          <span className="inline-flex shrink-0 items-center gap-0.5 text-[11px] text-[var(--muted)]">
                            <Lock className="h-2.5 w-2.5" />
                            {t("只读")}
                          </span>
                        )}
                      </div>
                      <div className="mt-1 flex flex-wrap items-center gap-x-1.5 gap-y-0.5 text-xs text-[var(--muted)]">
                        <span>{sourceKindLabel(sub.source_kind)}</span>
                        {sub.source_preview && (
                          <>
                            <span aria-hidden="true" className="opacity-45">
                              ·
                            </span>
                            <span className="max-w-[200px] truncate font-mono text-[11px]">
                              {sub.source_preview}
                            </span>
                          </>
                        )}
                        {(sub.schedule_count || 0) > 0 && (
                          <>
                            <span aria-hidden="true" className="opacity-45">
                              ·
                            </span>
                            <button
                              type="button"
                              onClick={() =>
                                navigateTo(
                                  `schedules?sub=${encodeURIComponent(sub.id)}`
                                )
                              }
                              className="inline-flex items-center gap-1 font-medium text-[var(--brand-ink)] hover:underline"
                            >
                              {t("{0} 个巡检", sub.schedule_count || 0)}
                            </button>
                          </>
                        )}
                        {(sub.tags || []).length > 0 && (
                          <>
                            <span aria-hidden="true" className="opacity-45">
                              ·
                            </span>
                            {sub.tags.map((tag) => (
                              <button
                                key={tag}
                                type="button"
                                onClick={() =>
                                  setActiveTag((prev) =>
                                    prev === tag ? "" : tag
                                  )
                                }
                                className="text-[11px] font-medium text-[var(--ink-2)] transition-colors hover:text-[var(--brand-ink)]"
                              >
                                #{tag}
                              </button>
                            ))}
                          </>
                        )}
                      </div>
                    </div>

                    {hasHealth && summary && rateTone && (
                      <span
                        className={`inline-flex shrink-0 items-center gap-1.5 text-xs font-semibold tabular-nums ${
                          rateTone === "ok"
                            ? "text-[var(--ok)]"
                            : rateTone === "warn"
                              ? "text-[var(--warn)]"
                              : "text-[var(--bad)]"
                        }`}
                      >
                        <span
                          aria-hidden="true"
                          className={`h-1.5 w-1.5 rounded-full ${
                            rateTone === "ok"
                              ? "bg-[var(--ok)]"
                              : rateTone === "warn"
                                ? "bg-[var(--warn)]"
                                : "bg-[var(--bad)]"
                          }`}
                        />
                        {Math.round(summary.pass_rate)}%
                      </span>
                    )}
                  </div>

                  {sub.note && (
                    <p className="line-clamp-2 text-xs leading-relaxed text-[var(--ink-2)]">
                      {sub.note}
                    </p>
                  )}

                  {/* Flat Traffic & Expiry (omitted cleanly when unavailable) */}
                  <SubTrafficMini sub={sub} />

                  {notice && (
                    <p className="text-[11px] text-[var(--warn)]">
                      {notice.text}
                    </p>
                  )}

                  {/* Flat Hairline-Separated Health Summary */}
                  <div className="border-t border-[var(--line)] pt-2.5 text-xs">
                    {hasHealth && summary ? (
                      <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 text-[11px] tabular-nums text-[var(--muted)]">
                        <div className="flex flex-wrap items-center gap-x-1.5 gap-y-0.5">
                          <span
                            aria-hidden="true"
                            className={`h-1.5 w-1.5 rounded-full ${statusDotClass(summary.state)}`}
                          />
                          <span>{formatRelativeTime(sub.last_run_at)}</span>
                          <span aria-hidden="true" className="opacity-45">
                            ·
                          </span>
                          <span className="text-[var(--ink-2)]">
                            {t("可用")}{" "}
                            <strong className="font-semibold text-[var(--ink)]">
                              {summary.nodes_healthy}/{summary.nodes_total}
                            </strong>
                          </span>
                          {summary.min_latency_ms ? (
                            <>
                              <span aria-hidden="true" className="opacity-45">
                                ·
                              </span>
                              <span>{Math.round(summary.min_latency_ms)} ms</span>
                            </>
                          ) : null}
                          {summary.avg_download_mbps ? (
                            <>
                              <span aria-hidden="true" className="opacity-45">
                                ·
                              </span>
                              <span>
                                {formatSpeed(summary.avg_download_mbps, speedUnit)}
                              </span>
                            </>
                          ) : null}
                          {summary.unlock_hits ? (
                            <>
                              <span aria-hidden="true" className="opacity-45">
                                ·
                              </span>
                              <span>
                                {t("解锁命中")} {summary.unlock_hits}
                              </span>
                            </>
                          ) : null}
                        </div>
                        {sub.last_task_id && (
                          <a
                            href={`#task/${encodeURIComponent(sub.last_task_id)}`}
                            className="inline-flex shrink-0 items-center gap-0.5 font-medium text-[var(--brand-ink)] hover:underline"
                          >
                            <span>{t("上次报告")}</span>
                            <ExternalLink className="h-3 w-3" />
                          </a>
                        )}
                      </div>
                    ) : (
                      <p className="text-[11px] text-[var(--muted)]">
                        {t("尚未运行测速，点击下方「一键开测」建立基线")}
                      </p>
                    )}
                  </div>
                </div>

                {/* Clean 2 Primary Actions + Overflow DropdownMenu */}
                <div className="mt-3.5 flex items-center justify-between gap-2 border-t border-[var(--line)] pt-3">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <button
                      type="button"
                      disabled={Boolean(runningId)}
                      onClick={() => void handleQuickRun(sub)}
                      className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-semibold"
                    >
                      {isRunning ? (
                        <Loader2 className="h-3.5 w-3.5 animate-spin" />
                      ) : (
                        <Play className="h-3.5 w-3.5 fill-current" />
                      )}
                      <span>{t("一键开测")}</span>
                    </button>
                    <button
                      type="button"
                      onClick={() =>
                        navigateTo(`home?sub=${encodeURIComponent(sub.id)}`)
                      }
                      className="btn-secondary inline-flex items-center gap-1 rounded-lg px-2.5 py-1.5 text-xs font-medium"
                    >
                      <Zap className="h-3.5 w-3.5 text-[var(--brand)]" />
                      <span>{t("载入工作台")}</span>
                    </button>
                  </div>

                  <DropdownMenu
                    ariaLabel={t("更多操作")}
                    align="right"
                    minWidth={172}
                    items={buildSubMenuItems(sub)}
                    triggerClassName="btn-ghost inline-flex h-8 w-8 items-center justify-center rounded-lg text-[var(--muted)] hover:text-[var(--ink)]"
                    trigger={<MoreHorizontal className="h-4 w-4" />}
                  />
                </div>
              </article>
            );
          })}
        </div>
      ) : (
        /* Clean Flat List View */
        <Card noPadding className="overflow-hidden">
          <div className="divide-y divide-[var(--line)]">
            {filteredSubscriptions.map((sub) => {
              const summary = sub.last_summary;
              const hasHealth = Boolean(summary && summary.nodes_total > 0);
              const isRunning = runningId === sub.id;
              const rateTone =
                hasHealth && summary ? passRateTone(summary.pass_rate) : null;
              return (
                <div
                  key={sub.id}
                  className="flex flex-col gap-2.5 px-4 py-3.5 transition-colors hover:bg-[var(--surface-2)]/35 sm:flex-row sm:items-center sm:justify-between sm:px-5"
                >
                  <div className="min-w-0 flex-1 space-y-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="truncate text-sm font-semibold text-[var(--ink)]">
                        {sub.name}
                      </span>
                      {hasHealth && summary && rateTone && (
                        <span
                          className={`inline-flex items-center gap-1.5 text-xs font-semibold tabular-nums ${
                            rateTone === "ok"
                              ? "text-[var(--ok)]"
                              : rateTone === "warn"
                                ? "text-[var(--warn)]"
                                : "text-[var(--bad)]"
                          }`}
                        >
                          <span
                            aria-hidden="true"
                            className={`h-1.5 w-1.5 rounded-full ${
                              rateTone === "ok"
                                ? "bg-[var(--ok)]"
                                : rateTone === "warn"
                                  ? "bg-[var(--warn)]"
                                  : "bg-[var(--bad)]"
                            }`}
                          />
                          {Math.round(summary.pass_rate)}% ({summary.nodes_healthy}/
                          {summary.nodes_total})
                        </span>
                      )}
                      {!sub.can_edit && (
                        <span className="inline-flex items-center gap-0.5 text-[11px] text-[var(--muted)]">
                          <Lock className="h-2.5 w-2.5" />
                          {t("只读")}
                        </span>
                      )}
                    </div>
                    <div className="flex flex-wrap items-center gap-x-1.5 gap-y-0.5 text-xs text-[var(--muted)] tabular-nums">
                      <span>{sourceKindLabel(sub.source_kind)}</span>
                      {sub.source_preview && (
                        <>
                          <span aria-hidden="true" className="opacity-45">
                            ·
                          </span>
                          <span className="max-w-[200px] truncate font-mono text-[11px]">
                            {sub.source_preview}
                          </span>
                        </>
                      )}
                      {sub.sub_info && sub.sub_info.total > 0 && (
                        <>
                          <span aria-hidden="true" className="opacity-45">
                            ·
                          </span>
                          <span>
                            {formatBytes(
                              (sub.sub_info.upload || 0) +
                                (sub.sub_info.download || 0)
                            )}{" "}
                            / {formatBytes(sub.sub_info.total)}
                          </span>
                        </>
                      )}
                      {(sub.schedule_count || 0) > 0 && (
                        <>
                          <span aria-hidden="true" className="opacity-45">
                            ·
                          </span>
                          <button
                            type="button"
                            onClick={() =>
                              navigateTo(
                                `schedules?sub=${encodeURIComponent(sub.id)}`
                              )
                            }
                            className="font-medium text-[var(--brand-ink)] hover:underline"
                          >
                            {t("{0} 个巡检", sub.schedule_count || 0)}
                          </button>
                        </>
                      )}
                      {sub.last_run_at && (
                        <>
                          <span aria-hidden="true" className="opacity-45">
                            ·
                          </span>
                          <span>
                            {t("上次测速")} {formatRelativeTime(sub.last_run_at)}
                          </span>
                        </>
                      )}
                    </div>
                  </div>

                  <div className="flex shrink-0 flex-wrap items-center gap-1.5">
                    <button
                      type="button"
                      disabled={Boolean(runningId)}
                      onClick={() => void handleQuickRun(sub)}
                      className="btn-primary inline-flex items-center gap-1 rounded-lg px-2.5 py-1.5 text-xs font-semibold"
                    >
                      {isRunning ? (
                        <Loader2 className="h-3 w-3 animate-spin" />
                      ) : (
                        <Play className="h-3 w-3 fill-current" />
                      )}
                      <span>{t("一键开测")}</span>
                    </button>
                    <button
                      type="button"
                      onClick={() =>
                        navigateTo(`home?sub=${encodeURIComponent(sub.id)}`)
                      }
                      className="btn-secondary rounded-lg px-2.5 py-1.5 text-xs font-medium"
                    >
                      {t("载入工作台")}
                    </button>
                    <DropdownMenu
                      ariaLabel={t("更多操作")}
                      align="right"
                      minWidth={172}
                      items={buildSubMenuItems(sub)}
                      triggerClassName="btn-ghost inline-flex h-8 w-8 items-center justify-center rounded-lg text-[var(--muted)] hover:text-[var(--ink)]"
                      trigger={<MoreHorizontal className="h-4 w-4" />}
                    />
                  </div>
                </div>
              );
            })}
          </div>
        </Card>
      )}

      {/* Add / Edit Subscription Modal */}
      <Modal
        open={editorOpen}
        onClose={() => !saving && closeEditorModal()}
        title={editingSub ? t("编辑订阅源") : t("新增订阅源")}
        subtitle={t(
          "原始订阅链接与节点配置将在服务端经 AES-256-GCM 静态加密保存，列表页绝不暴露明文凭证。"
        )}
        size="lg"
        footer={
          <>
            <button
              type="button"
              disabled={saving}
              onClick={closeEditorModal}
              className="btn-secondary rounded-lg px-3.5 py-2 text-xs font-medium"
            >
              {t("取消")}
            </button>
            <button
              type="submit"
              form="subscription-editor-form"
              disabled={saving || loadingSource}
              className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold"
            >
              {saving && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
              <span>{editingSub ? t("保存修改") : t("保存订阅")}</span>
            </button>
          </>
        }
      >
        <form
          id="subscription-editor-form"
          onSubmit={(e) => void handleSaveSubscription(e)}
          className="space-y-4"
        >
          {formError && (
            <AlertBanner tone="bad" title={formError} />
          )}

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("订阅名称")} *</span>
              <input
                type="text"
                required
                maxLength={100}
                value={formName}
                onChange={(e) => setFormName(e.target.value)}
                placeholder={t("例如：主力机场 / 日本专线节点")}
                className="field-input"
              />
            </label>

            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("来源类型")}</span>
              <Select
                ariaLabel={t("来源类型")}
                value={formKind}
                onChange={(v) => {
                  formKindManualRef.current = true;
                  setFormKind(v as SubscriptionSourceKind);
                }}
                options={[
                  { value: "url", label: t("订阅链接 (HTTP/HTTPS)") },
                  { value: "share_links", label: t("分享链接集合") },
                  { value: "native_yaml", label: t("Clash / Mihomo YAML") },
                ]}
              />
            </label>
          </div>

          <div className="space-y-1">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <label
                htmlFor="sub-source-input"
                className="text-xs font-medium text-[var(--ink-2)]"
              >
                {t("节点来源内容")}{" "}
                {editingSub ? (
                  <span className="font-normal text-[var(--muted)]">
                    （{t("留空将保留原加密内容")}）
                  </span>
                ) : (
                  "*"
                )}
              </label>
              <div className="flex items-center gap-2 text-[11px] text-[var(--muted)] tabular-nums">
                {loadingSource && (
                  <span className="inline-flex items-center gap-1 text-[var(--brand-ink)]">
                    <Loader2 className="h-3 w-3 animate-spin" />
                    {t("正在解密载入…")}
                  </span>
                )}
                {formSourceSummary.kindLabel && (
                  <Badge tone="brand">{formSourceSummary.kindLabel}</Badge>
                )}
                {formSourceBytes >= 1024 * 1024 && (
                  <span
                    className={
                      formSourceBytes > MAX_SOURCE_BYTES
                        ? "font-semibold text-[var(--bad)]"
                        : ""
                    }
                  >
                    {formatBytes(formSourceBytes)} / 16 MiB
                  </span>
                )}
              </div>
            </div>
            <textarea
              id="sub-source-input"
              rows={formKind === "url" ? 2 : 5}
              value={formSource}
              onChange={(e) => {
                const val = e.target.value;
                setFormSource(val);
                if (!editingSub && !formKindManualRef.current && val.trim()) {
                  const trimmed = val.trim();
                  if (/^https?:\/\/\S+$/i.test(trimmed) && !trimmed.includes("\n")) {
                    setFormKind("url");
                  } else if (/^\s*proxies\s*:/m.test(trimmed)) {
                    setFormKind("native_yaml");
                  } else {
                    setFormKind("share_links");
                  }
                }
              }}
              placeholder={
                formKind === "url"
                  ? "https://example.com/api/v1/client/subscribe?token=..."
                  : t("粘贴分享链接（每行一条）、Base64 或 Clash YAML 配置…")
              }
              autoCapitalize="off"
              autoCorrect="off"
              spellCheck={false}
              className="field-input font-mono text-xs leading-relaxed"
            />
          </div>

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("分组标签（逗号分隔）")}</span>
              <input
                type="text"
                value={formTags}
                onChange={(e) => setFormTags(e.target.value)}
                placeholder={t("例如：主力, 亚太, 流媒体")}
                className="field-input"
              />
            </label>
            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("备注（可选）")}</span>
              <input
                type="text"
                maxLength={500}
                value={formNote}
                onChange={(e) => setFormNote(e.target.value)}
                placeholder={t("记录套餐周期、特点或使用说明")}
                className="field-input"
              />
            </label>
          </div>

          {/* Optional Default Execution Preferences */}
          {catalog && (
            <div className="space-y-3 border-t border-[var(--line)] pt-4">
              <div className="flex items-center gap-1.5 text-xs font-semibold text-[var(--ink)]">
                <SlidersHorizontal className="h-3.5 w-3.5 text-[var(--brand)]" />
                <span>{t("一键开测默认配置（可选）")}</span>
              </div>

              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("关联快速方案")}</span>
                  <Select
                    ariaLabel={t("关联快速方案")}
                    value={formPresetId}
                    disabled={Boolean(formRuleId)}
                    onChange={setFormPresetId}
                    options={[
                      { value: "", label: t("跟随空间默认") },
                      ...(catalog.quick_presets || []).map((p) => ({
                        value: p.id,
                        label: p.name,
                      })),
                    ]}
                  />
                </label>

                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("关联常用预设（优先于快速方案）")}</span>
                  <Select
                    ariaLabel={t("关联常用预设")}
                    value={formRuleId}
                    onChange={(v) => {
                      setFormRuleId(v);
                      if (v) setFormPresetId("");
                    }}
                    options={[
                      { value: "", label: t("不指定") },
                      ...(catalog.rules || []).map((r) => ({
                        value: r.id,
                        label: r.name,
                      })),
                    ]}
                  />
                </label>
              </div>

              {onlineBackends.length > 0 && (
                <div className="space-y-1.5">
                  <span className="block text-xs font-medium text-[var(--ink-2)]">
                    {t("默认测速后端（留空跟随空间默认）")}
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
                              : "border-[var(--line-strong)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--brand-line)]"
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
            </div>
          )}
        </form>
      </Modal>

      {/* Subscription Health & Trend Drawer */}
      <Drawer
        open={Boolean(trendSub)}
        onClose={() => setTrendSub(null)}
        title={trendSub ? `${trendSub.name} · ${t("健康趋势")}` : ""}
        subtitle={
          trendSub
            ? `${sourceKindLabel(trendSub.source_kind)} · ${trendSub.source_preview}`
            : ""
        }
        size="xl"
        footer={
          trendSub && (
            <>
              <button
                type="button"
                onClick={() => {
                  const id = trendSub.id;
                  setTrendSub(null);
                  navigateTo(`history?tab=trends&sub=${encodeURIComponent(id)}`);
                }}
                className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3 py-2 text-xs font-medium"
              >
                <History className="h-3.5 w-3.5" />
                <span>{t("在历史与趋势中打开")}</span>
              </button>
              {trendSub.can_edit && (
                <button
                  type="button"
                  onClick={() => {
                    const id = trendSub.id;
                    setTrendSub(null);
                    navigateTo(`schedules?sub=${encodeURIComponent(id)}`);
                  }}
                  className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3 py-2 text-xs font-medium"
                >
                  <CalendarClock className="h-3.5 w-3.5" />
                  <span>{t("配置定时巡检")}</span>
                </button>
              )}
              <button
                type="button"
                disabled={Boolean(runningId)}
                onClick={() => void handleQuickRun(trendSub)}
                className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold"
              >
                {runningId === trendSub.id ? (
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                ) : (
                  <Play className="h-3.5 w-3.5 fill-current" />
                )}
                <span>{t("一键开测")}</span>
              </button>
            </>
          )
        }
      >
        {trendSub && (
          <div className="space-y-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-xs font-medium text-[var(--muted)]">
                {t("时间窗口")}
              </span>
              <SegmentedControl<TrendWindow>
                size="sm"
                ariaLabel={t("时间窗口")}
                value={trendWindow}
                onChange={(next) => {
                  setTrendWindow(next);
                  void loadTrends(trendSub.id, next);
                }}
                options={[
                  { value: "7d", label: t("近 7 天") },
                  { value: "30d", label: t("近 30 天") },
                  { value: "90d", label: t("近 90 天") },
                  { value: "all", label: t("全部") },
                ]}
              />
            </div>

            {trendData?.zero_retention && (
              <AlertBanner tone="warn" title={t("零存留模式不记录历史趋势")}>
                <div className="flex items-center gap-1.5">
                  <Shield className="h-3.5 w-3.5 shrink-0" />
                  <span>
                    {t("如需追踪订阅可用率、延迟与速率走势，请联系管理员开启任务留存天数。")}
                  </span>
                </div>
              </AlertBanner>
            )}

            {trendError && (
              <AlertBanner
                tone="bad"
                title={trendError}
                actions={
                  <button
                    type="button"
                    onClick={() => void loadTrends(trendSub.id, trendWindow)}
                    className="btn-secondary rounded-lg px-2.5 py-1 text-xs font-medium"
                  >
                    {t("重试")}
                  </button>
                }
              />
            )}

            {trendLoading ? (
              <Skeleton kind="report" />
            ) : (
              <TrendChart
                points={trendData?.points || []}
                speedUnit={speedUnit}
                onSelectPoint={(pt) => {
                  if (pt.task_id) {
                    setTrendSub(null);
                    navigateTo(`task/${encodeURIComponent(pt.task_id)}`);
                  }
                }}
                emptyText={
                  trendData?.zero_retention
                    ? t("零存留模式下不持久化趋势点")
                    : t("该订阅在此时间窗口内暂无完成的测速或巡检记录")
                }
              />
            )}

            <SubTrafficMini sub={trendSub} />
          </div>
        )}
      </Drawer>
    </div>
  );
}
