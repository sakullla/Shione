import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  ChevronLeft,
  ChevronRight,
  Clock,
  Database,
  FileText,
  KeyRound,
  Loader2,
  Palette,
  Plus,
  RotateCcw,
  Shield,
  ShieldAlert,
  Sliders,
  Trash2,
  UserCheck,
  UserPlus,
  Users,
  UserX,
} from "lucide-react";
import { t } from "@/i18n";
import { useApp } from "@/context/AppContext";
import { useToast } from "@/context/ToastContext";
import { api, apiPost, apiPut } from "@/lib/api";
import { formatBytes, formatDateTime, retentionLabel } from "@/lib/format";
import {
  Badge,
  Card,
  EmptyState,
  LimitsEditor,
  MetricStat,
  Modal,
  SearchInput,
  SegmentedControl,
  Select,
  Toggle,
} from "@/components/ui";
import { ReportThemePicker } from "@/components/ReportThemePicker";
import type {
  Account,
  AdminBackendDetail,
  AuditEntry,
  Group,
  GroupAllocation,
  GroupLimits,
  ReportPreferences,
  SystemSettingsView,
} from "@/types/api";

const RETENTION_TILES = [
  { days: 0, label: "零存留", desc: "任务完成后不落盘，仅内存临时保留 15 分钟" },
  { days: 7, label: "7 天", desc: "默认推荐，自动清理过期任务记录" },
  { days: 30, label: "30 天", desc: "保留最近一个月的检测报告" },
  { days: -1, label: "永久保留", desc: "不自动过期删除任何记录" },
];

const AUDIT_PAGE_SIZE = 50;

export function AdminMembers({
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
  const { account: selfAccount, refreshSystem, refreshGroups } = useApp();
  const { toast, confirm } = useToast();

  const activeTab: "accounts" | "groups" | "report" | "retention" | "audit" =
    subTab === "groups"
      ? "groups"
      : subTab === "report"
        ? "report"
        : subTab === "retention"
          ? "retention"
          : subTab === "audit"
            ? "audit"
            : "accounts";

  // Accounts state + search/filter
  const [accounts, setAccounts] = useState<Account[]>([]);
  const [accountsLoading, setAccountsLoading] = useState(false);
  const [accountSearch, setAccountSearch] = useState("");
  const [accountFilter, setAccountFilter] = useState("all");
  const [createOpen, setCreateOpen] = useState(false);
  const [newUser, setNewUser] = useState({
    username: "",
    name: "",
    password: "",
    grant: true,
  });
  const [resetTarget, setResetTarget] = useState<Account | null>(null);
  const [resetPwd, setResetPwd] = useState("");
  const [limitsTarget, setLimitsTarget] = useState<Account | null>(null);
  const [limitsDraft, setLimitsDraft] = useState<GroupLimits>({
    tasks: -1,
    download_bytes: -1,
    upload_bytes: -1,
  });

  // Groups state + search/filter
  const [groups, setGroups] = useState<Group[]>([]);
  const [groupsLoading, setGroupsLoading] = useState(false);
  const [groupSearch, setGroupSearch] = useState("");
  const [groupStatusFilter, setGroupStatusFilter] = useState("all");
  const [groupModalOpen, setGroupModalOpen] = useState(false);
  const [groupForm, setGroupForm] = useState<GroupAllocation>({
    id: "",
    name: "",
    enabled: true,
    backends: [],
    limits: { tasks: -1, download_bytes: -1, upload_bytes: -1 },
    max_concurrency: 0,
  });
  const [groupIsEdit, setGroupIsEdit] = useState(false);

  // Report defaults state (preserving hide_columns & page_size)
  const [reportPrefs, setReportPrefs] = useState<ReportPreferences>(() => ({
    ...(settings.report_defaults || {}),
  }));
  const [savingReport, setSavingReport] = useState(false);

  // Retention state
  const [retDays, setRetDays] = useState<number>(settings.retention?.days ?? 7);
  const [customDays, setCustomDays] = useState<string>(
    settings.retention?.days && settings.retention.days > 0
      ? String(settings.retention.days)
      : "14"
  );
  const [retSaving, setRetSaving] = useState(false);
  const [purging, setPurging] = useState(false);

  // Audit state with separated input drafts and applied query (q/action/actor/offset)
  const [auditList, setAuditList] = useState<AuditEntry[]>([]);
  const [auditLoading, setAuditLoading] = useState(false);
  const [auditQuery, setAuditQuery] = useState("");
  const [auditAction, setAuditAction] = useState("");
  const [auditActor, setAuditActor] = useState("");
  const [appliedAudit, setAppliedAudit] = useState({
    q: "",
    action: "",
    actor: "",
    offset: 0,
    nonce: 0,
  });
  const auditReqSeqRef = useRef(0);

  const [modalSaving, setModalSaving] = useState(false);

  useEffect(() => {
    setReportPrefs({ ...(settings.report_defaults || {}) });
    setRetDays(settings.retention?.days ?? 7);
    if (settings.retention?.days && settings.retention.days > 0) {
      setCustomDays(String(settings.retention.days));
    }
  }, [settings]);

  const loadAccounts = useCallback(async () => {
    setAccountsLoading(true);
    try {
      const list = (await api<Account[]>("/v1/admin/accounts")) || [];
      setAccounts(list);
    } catch {
      setAccounts([]);
    } finally {
      setAccountsLoading(false);
    }
  }, []);

  const loadGroups = useCallback(async () => {
    setGroupsLoading(true);
    try {
      const list = (await api<Group[]>("/v1/groups")) || [];
      setGroups(list);
    } catch {
      setGroups([]);
    } finally {
      setGroupsLoading(false);
    }
  }, []);

  useEffect(() => {
    if (activeTab === "accounts") loadAccounts();
    if (activeTab === "groups") loadGroups();
  }, [activeTab, loadAccounts, loadGroups]);

  useEffect(() => {
    if (activeTab !== "audit") return;
    const controller = new AbortController();
    const reqSeq = ++auditReqSeqRef.current;

    setAuditLoading(true);
    const params = new URLSearchParams();
    params.set("limit", String(AUDIT_PAGE_SIZE));
    params.set("offset", String(Math.max(0, appliedAudit.offset)));
    if (appliedAudit.q) params.set("q", appliedAudit.q);
    if (appliedAudit.action) params.set("action", appliedAudit.action);
    if (appliedAudit.actor) params.set("actor", appliedAudit.actor);

    api<AuditEntry[]>(`/v1/admin/audit?${params.toString()}`, {
      signal: controller.signal,
    })
      .then((list) => {
        if (controller.signal.aborted || reqSeq !== auditReqSeqRef.current) {
          return;
        }
        setAuditList(list || []);
      })
      .catch((err) => {
        if (
          controller.signal.aborted ||
          reqSeq !== auditReqSeqRef.current ||
          (err instanceof DOMException && err.name === "AbortError")
        ) {
          return;
        }
        setAuditList([]);
      })
      .finally(() => {
        if (!controller.signal.aborted && reqSeq === auditReqSeqRef.current) {
          setAuditLoading(false);
        }
      });

    return () => {
      controller.abort();
    };
  }, [activeTab, appliedAudit]);

  const filteredAccounts = useMemo(() => {
    const q = accountSearch.trim().toLowerCase();
    return accounts.filter((acc) => {
      if (accountFilter === "admin" && acc.role !== "admin") return false;
      if (accountFilter === "authorized" && !acc.authorized) return false;
      if (accountFilter === "revoked" && acc.authorized) return false;
      if (q) {
        const hay = [acc.name, acc.username, acc.id, acc.telegram_id]
          .filter(Boolean)
          .join(" ")
          .toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });
  }, [accounts, accountSearch, accountFilter]);

  const filteredGroups = useMemo(() => {
    const q = groupSearch.trim().toLowerCase();
    return groups.filter((g) => {
      if (groupStatusFilter === "enabled" && !g.enabled) return false;
      if (groupStatusFilter === "disabled" && g.enabled) return false;
      if (q) {
        const hay = `${g.name} ${g.id}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });
  }, [groups, groupSearch, groupStatusFilter]);

  // Account actions
  async function createAccount(e: React.FormEvent) {
    e.preventDefault();
    setModalSaving(true);
    try {
      await apiPost("/v1/admin/accounts", newUser);
      setCreateOpen(false);
      setNewUser({ username: "", name: "", password: "", grant: true });
      toast(t("已创建新账号。"), "ok");
      await loadAccounts();
    } catch (err) {
      toast(err instanceof Error ? err.message : t("创建账号失败"), "error");
    } finally {
      setModalSaving(false);
    }
  }

  async function resetPassword(e: React.FormEvent) {
    e.preventDefault();
    if (!resetTarget) return;
    setModalSaving(true);
    try {
      await apiPost(
        `/v1/admin/accounts/${encodeURIComponent(resetTarget.id)}/reset`,
        { password: resetPwd }
      );
      setResetTarget(null);
      setResetPwd("");
      toast(t("已重置该账号密码。"), "ok");
    } catch (err) {
      toast(err instanceof Error ? err.message : t("重置密码失败"), "error");
    } finally {
      setModalSaving(false);
    }
  }

  async function openUserLimits(acc: Account) {
    setLimitsTarget(acc);
    try {
      const lim = await api<GroupLimits>(
        `/v1/admin/users/${encodeURIComponent(acc.id)}/limits`
      );
      setLimitsDraft(lim);
    } catch {
      setLimitsDraft({ tasks: -1, download_bytes: -1, upload_bytes: -1 });
    }
  }

  async function saveUserLimits(e: React.FormEvent) {
    e.preventDefault();
    if (!limitsTarget) return;
    setModalSaving(true);
    try {
      await apiPut(
        `/v1/admin/users/${encodeURIComponent(limitsTarget.id)}/limits`,
        {
          tasks: limitsDraft.tasks,
          download_bytes: limitsDraft.download_bytes,
          upload_bytes: limitsDraft.upload_bytes,
        }
      );
      setLimitsTarget(null);
      toast(t("已保存个人月度额度。"), "ok");
    } catch (err) {
      toast(err instanceof Error ? err.message : t("保存额度失败"), "error");
    } finally {
      setModalSaving(false);
    }
  }

  async function toggleGrant(acc: Account) {
    try {
      await apiPost(
        `/v1/admin/users/${encodeURIComponent(acc.id)}/${
          acc.authorized ? "revoke" : "grant"
        }`
      );
      toast(
        acc.authorized ? t("已停用测试权限。") : t("已开通测试权限。"),
        "ok"
      );
      await loadAccounts();
    } catch (e) {
      toast(e instanceof Error ? e.message : t("操作失败"), "error");
    }
  }

  async function toggleRole(acc: Account) {
    const nextRole = acc.role === "admin" ? "user" : "admin";
    const ok = await confirm({
      title:
        nextRole === "admin"
          ? t("提升「{0}」为实例管理员？", acc.name)
          : t("将「{0}」降为普通成员？", acc.name),
      confirmText: t("确认变更"),
    });
    if (!ok) return;
    try {
      await apiPut(`/v1/admin/accounts/${encodeURIComponent(acc.id)}/role`, {
        role: nextRole,
      });
      toast(t("已更新账号角色。"), "ok");
      await loadAccounts();
    } catch (e) {
      toast(e instanceof Error ? e.message : t("更新角色失败"), "error");
    }
  }

  // Group allocation (explicit payload strictly obeying DisallowUnknownFields)
  async function saveGroupAllocation(e: React.FormEvent) {
    e.preventDefault();
    const idTrimmed = groupForm.id.trim();
    if (!groupIsEdit && !/^-[1-9]\d{0,18}$/.test(idTrimmed)) {
      toast(t("Telegram 群 ID 必须为负整数（例如 -1001234567890）。"), "error");
      return;
    }

    const payload: GroupAllocation = {
      id: idTrimmed,
      name: groupForm.name.trim(),
      enabled: Boolean(groupForm.enabled),
      backends: [...groupForm.backends],
      limits: {
        tasks: groupForm.limits.tasks,
        download_bytes: groupForm.limits.download_bytes,
        upload_bytes: groupForm.limits.upload_bytes,
      },
      ...(groupForm.max_concurrency && groupForm.max_concurrency > 0
        ? { max_concurrency: groupForm.max_concurrency }
        : {}),
    };

    setModalSaving(true);
    try {
      await apiPut(`/v1/admin/groups/${encodeURIComponent(idTrimmed)}`, payload);
      setGroupModalOpen(false);
      toast(t("群资源分配已保存。"), "ok");
      await Promise.all([loadGroups(), refreshGroups()]);
    } catch (err) {
      toast(err instanceof Error ? err.message : t("保存群分配失败"), "error");
    } finally {
      setModalSaving(false);
    }
  }

  // Report defaults (preserves hide_columns and page_size)
  async function saveReportDefaults(e: React.FormEvent) {
    e.preventDefault();
    setSavingReport(true);
    try {
      await apiPut("/v1/admin/settings/report", reportPrefs);
      toast(t("默认报告外观已保存。"), "ok");
      await onReload();
    } catch (err) {
      toast(
        err instanceof Error ? err.message : t("保存默认外观失败"),
        "error"
      );
    } finally {
      setSavingReport(false);
    }
  }

  // Retention with mandatory danger confirmation for zero-retention or shortening
  async function saveRetention(days: number) {
    if (!Number.isInteger(days) || days < -1 || days > 3650) {
      toast(t("保留天数需在 1–3650 之间，或选择零存留 / 永久保留。"), "error");
      return;
    }
    const currentDays = settings.retention?.days ?? 7;
    if (days === currentDays) return;

    const storedCount = settings.retention?.stored_tasks ?? 0;
    const isZero = days === 0;
    const isShortening =
      days > 0 &&
      (currentDays < 0 || (currentDays > 0 && days < currentDays));

    if (isZero) {
      const ok = await confirm({
        title: t("确认切换为零存留模式？"),
        message: t(
          "切换为零存留将立即清空数据库中的全部 {0} 条历史记录，且后续任务仅在内存中临时保留 15 分钟。此操作不可撤销！",
          storedCount
        ),
        confirmText: t("确认切换并清空历史"),
        danger: true,
      });
      if (!ok) return;
    } else if (isShortening) {
      const ok = await confirm({
        title: t("确认缩短留存周期至 {0} 天？", days),
        message: t(
          "当前策略为「{0}」，缩短至 {1} 天将立即永久清理超过 {1} 天的历史任务记录（当前共 {2} 条记录）。",
          retentionLabel(currentDays),
          days,
          storedCount
        ),
        confirmText: t("确认缩短并清理过期记录"),
        danger: true,
      });
      if (!ok) return;
    }

    setRetSaving(true);
    try {
      const res = await apiPut<{ purged?: number }>(
        "/v1/admin/settings/retention",
        { days }
      );
      setRetDays(days);
      toast(
        res.purged
          ? t("留存策略已更新，并清理了 {0} 条过期记录。", res.purged)
          : t("留存策略已更新。"),
        "ok"
      );
      await Promise.all([onReload(), refreshSystem()]);
    } catch (e) {
      toast(e instanceof Error ? e.message : t("保存留存策略失败"), "error");
    } finally {
      setRetSaving(false);
    }
  }

  async function purgeTasks(all: boolean) {
    const ok = await confirm({
      title: all ? t("立即清空全部测试记录") : t("立即清理过期测试记录"),
      message: all
        ? t("将永久删除数据库中所有已保存的测试记录与报告快照，此操作不可撤销！")
        : t("按当前留存策略立即清理已过期的测试记录。"),
      confirmText: all ? t("确认全部清空") : t("立即清理"),
      danger: all,
    });
    if (!ok) return;
    setPurging(true);
    try {
      const res = await apiPost<{ purged?: number }>(
        "/v1/admin/retention/purge",
        { all }
      );
      toast(t("已清理 {0} 条记录。", res.purged ?? 0), "ok");
      await onReload();
    } catch (e) {
      toast(e instanceof Error ? e.message : t("清理失败"), "error");
    } finally {
      setPurging(false);
    }
  }

  const retention = settings.retention;
  const currentPage = Math.floor(appliedAudit.offset / AUDIT_PAGE_SIZE) + 1;
  const hasPrevAudit = appliedAudit.offset > 0;
  const hasNextAudit = auditList.length >= AUDIT_PAGE_SIZE;
  const hasAuditFilters = Boolean(
    auditQuery.trim() ||
      auditAction.trim() ||
      auditActor.trim() ||
      appliedAudit.q ||
      appliedAudit.action ||
      appliedAudit.actor
  );

  return (
    <div className="space-y-5">
      {/* Segmented Sub-tabs */}
      <SegmentedControl<
        "accounts" | "groups" | "report" | "retention" | "audit"
      >
        ariaLabel={t("成员与系统分区")}
        value={activeTab}
        onChange={onSubTabChange}
        options={[
          {
            value: "accounts",
            label: t("账号管理"),
            icon: <Users className="h-3.5 w-3.5" />,
          },
          {
            value: "groups",
            label: t("群资源分配"),
            icon: <Sliders className="h-3.5 w-3.5" />,
          },
          {
            value: "report",
            label: t("默认报告外观"),
            icon: <Palette className="h-3.5 w-3.5" />,
          },
          {
            value: "retention",
            label: t("数据留存与隐私"),
            icon: <Shield className="h-3.5 w-3.5" />,
          },
          {
            value: "audit",
            label: t("操作审计"),
            icon: <FileText className="h-3.5 w-3.5" />,
          },
        ]}
      />

      {/* Sub-tab 1: Accounts */}
      {activeTab === "accounts" && (
        <Card
          title={t("账号列表")}
          subtitle={t("管理实例成员的访问权限、角色与月度配额。")}
          actions={
            <button
              type="button"
              onClick={() => setCreateOpen(true)}
              className="btn-primary inline-flex items-center gap-1.5 rounded-xl px-3.5 py-2 text-xs font-semibold"
            >
              <UserPlus className="h-3.5 w-3.5" />
              {t("新建账号")}
            </button>
          }
          noPadding
        >
          {accounts.length > 0 && (
            <div className="flex flex-col gap-2 border-b border-[var(--line)] bg-[var(--surface-2)]/30 px-4 py-3 sm:flex-row sm:items-center sm:px-5">
              <SearchInput
                value={accountSearch}
                onChange={setAccountSearch}
                size="sm"
                placeholder={t("搜索名称、用户名、账号 ID 或 Telegram ID…")}
                containerClassName="min-w-0 flex-1"
              />
              <Select
                ariaLabel={t("筛选账号状态")}
                value={accountFilter}
                onChange={setAccountFilter}
                minMenuWidth={136}
                className="w-full py-1.5 text-xs sm:w-36"
                options={[
                  { value: "all", label: t("全部账号") },
                  { value: "admin", label: t("仅管理员") },
                  { value: "authorized", label: t("仅已授权") },
                  { value: "revoked", label: t("仅已停用") },
                ]}
              />
            </div>
          )}

          {accountsLoading ? (
            <div className="p-5 text-xs text-[var(--muted)]">
              {t("加载中…")}
            </div>
          ) : filteredAccounts.length === 0 ? (
            <div className="p-6 text-center text-xs text-[var(--muted)]">
              {t("没有符合筛选条件的账号。")}
            </div>
          ) : (
            <div className="divide-y divide-[var(--line)]">
              {filteredAccounts.map((acc) => (
                <div
                  key={acc.id}
                  className="flex flex-col gap-3 px-4 py-3.5 text-xs sm:flex-row sm:items-center sm:justify-between sm:px-5"
                >
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-x-2 gap-y-1.5">
                      <span className="break-words text-sm font-semibold text-[var(--ink)]">
                        {acc.name || acc.username || acc.id}
                      </span>
                      {acc.username && (
                        <span className="break-all font-mono text-[var(--muted)]">
                          @{acc.username}
                        </span>
                      )}
                      <Badge tone={acc.role === "admin" ? "brand" : "neutral"}>
                        {acc.role === "admin" ? t("管理员") : t("成员")}
                      </Badge>
                      <Badge tone={acc.authorized ? "ok" : "bad"}>
                        {acc.authorized ? t("已授权") : t("已停用")}
                      </Badge>
                      {acc.telegram_id && (
                        <Badge tone="info">TG: {acc.telegram_id}</Badge>
                      )}
                    </div>
                  </div>
                  <div className="flex flex-wrap items-center gap-1.5 border-t border-[var(--line)] pt-2.5 sm:shrink-0 sm:border-t-0 sm:pt-0">
                    <button
                      type="button"
                      onClick={() => openUserLimits(acc)}
                      className="btn-secondary whitespace-nowrap rounded-lg px-2.5 py-1.5 text-xs font-medium"
                    >
                      {t("额度")}
                    </button>
                    {acc.username && (
                      <button
                        type="button"
                        onClick={() => {
                          setResetTarget(acc);
                          setResetPwd("");
                        }}
                        className="btn-secondary inline-flex items-center gap-1 whitespace-nowrap rounded-lg px-2.5 py-1.5 text-xs font-medium"
                      >
                        <KeyRound className="h-3 w-3" />
                        {t("重置密码")}
                      </button>
                    )}
                    {acc.id !== selfAccount?.id && (
                      <>
                        <button
                          type="button"
                          onClick={() => toggleGrant(acc)}
                          className="btn-ghost inline-flex items-center gap-1 whitespace-nowrap rounded-lg px-2 py-1.5 text-xs font-medium"
                        >
                          {acc.authorized ? (
                            <>
                              <UserX className="h-3.5 w-3.5 text-[var(--bad)]" />
                              {t("停用")}
                            </>
                          ) : (
                            <>
                              <UserCheck className="h-3.5 w-3.5 text-[var(--ok)]" />
                              {t("授权")}
                            </>
                          )}
                        </button>
                        <button
                          type="button"
                          onClick={() => toggleRole(acc)}
                          className="btn-ghost whitespace-nowrap rounded-lg px-2 py-1.5 text-xs font-medium text-[var(--muted)]"
                        >
                          {acc.role === "admin" ? t("降为成员") : t("设为管理员")}
                        </button>
                      </>
                    )}
                  </div>
                </div>
              ))}
            </div>
          )}
        </Card>
      )}

      {/* Sub-tab 2: Groups & Quotas */}
      {activeTab === "groups" && (
        <Card
          title={t("Telegram 群空间分配")}
          subtitle={t("为指定群组分配可用执行节点与月度测试/流量额度。")}
          actions={
            <button
              type="button"
              onClick={() => {
                setGroupIsEdit(false);
                setGroupForm({
                  id: "",
                  name: "",
                  enabled: true,
                  backends: backends.map((b) => b.id),
                  limits: { tasks: 100, download_bytes: -1, upload_bytes: -1 },
                  max_concurrency: 0,
                });
                setGroupModalOpen(true);
              }}
              className="btn-primary inline-flex items-center gap-1 rounded-xl px-3.5 py-2 text-xs font-semibold"
            >
              <Plus className="h-3.5 w-3.5" />
              {t("分配群空间")}
            </button>
          }
          noPadding
        >
          {groups.length > 0 && (
            <div className="flex flex-col gap-2 border-b border-[var(--line)] bg-[var(--surface-2)]/30 px-4 py-3 sm:flex-row sm:items-center sm:px-5">
              <SearchInput
                value={groupSearch}
                onChange={setGroupSearch}
                size="sm"
                placeholder={t("搜索群名称或群 ID…")}
                containerClassName="min-w-0 flex-1"
              />
              <Select
                ariaLabel={t("按状态筛选")}
                value={groupStatusFilter}
                onChange={setGroupStatusFilter}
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

          {groupsLoading ? (
            <div className="p-5 text-xs text-[var(--muted)]">
              {t("加载中…")}
            </div>
          ) : groups.length === 0 ? (
            <div className="p-6">
              <EmptyState
                icon={<Users className="h-5 w-5" />}
                title={t("暂未分配群空间")}
              />
            </div>
          ) : filteredGroups.length === 0 ? (
            <div className="p-6 text-center text-xs text-[var(--muted)]">
              {t("没有符合筛选条件的群空间。")}
            </div>
          ) : (
            <div className="divide-y divide-[var(--line)]">
              {filteredGroups.map((g) => (
                <div
                  key={g.id}
                  className="flex flex-col gap-3 px-4 py-3.5 text-xs sm:flex-row sm:items-center sm:justify-between sm:px-5"
                >
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-x-2 gap-y-1.5">
                      <span className="break-words text-sm font-semibold text-[var(--ink)]">
                        {g.name}
                      </span>
                      <span className="break-all font-mono text-[var(--muted)]">
                        {g.id}
                      </span>
                      <Badge tone={g.enabled ? "ok" : "neutral"}>
                        {g.enabled ? t("已启用") : t("已停用")}
                      </Badge>
                    </div>
                    <div className="mt-1.5 flex flex-wrap items-center gap-x-2 gap-y-0.5 tabular-nums text-[var(--muted)]">
                      <span>
                        {t("节点")}：{g.backends.length}
                      </span>
                      <span>·</span>
                      <span>
                        {t("月任务")}：
                        {g.limits.tasks < 0 ? t("不限") : g.limits.tasks}
                      </span>
                      <span>·</span>
                      <span>
                        {t("下载")}：{formatBytes(g.limits.download_bytes)}
                      </span>
                      <span>·</span>
                      <span>
                        {t("上传")}：{formatBytes(g.limits.upload_bytes)}
                      </span>
                      {g.max_concurrency && g.max_concurrency > 0 ? (
                        <>
                          <span>·</span>
                          <span>{t("并发 {0}", g.max_concurrency)}</span>
                        </>
                      ) : null}
                    </div>
                  </div>
                  <div className="flex flex-wrap items-center gap-1.5 border-t border-[var(--line)] pt-2.5 sm:shrink-0 sm:border-t-0 sm:pt-0">
                    <button
                      type="button"
                      onClick={() => {
                        setGroupIsEdit(true);
                        setGroupForm({
                          id: g.id,
                          name: g.name,
                          enabled: g.enabled,
                          backends: [...g.backends],
                          limits: { ...g.limits },
                          max_concurrency: g.max_concurrency || 0,
                        });
                        setGroupModalOpen(true);
                      }}
                      className="btn-secondary whitespace-nowrap rounded-lg px-3 py-1.5 text-xs font-medium"
                    >
                      {t("编辑分配")}
                    </button>
                  </div>
                </div>
              ))}
            </div>
          )}
        </Card>
      )}

      {/* Sub-tab 3: Default Report Appearance */}
      {activeTab === "report" && (
        <Card
          title={t("PNG 报告默认外观")}
          subtitle={t("对全实例新生成的报告生效，用户个人偏好与 URL 参数优先级更高。")}
        >
          <form onSubmit={saveReportDefaults} className="space-y-4">
            <div className="space-y-1.5 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("默认主题")}</span>
              <ReportThemePicker
                ariaLabel={t("默认主题")}
                value={reportPrefs.theme || "light"}
                onChange={(v) => setReportPrefs((p) => ({ ...p, theme: v }))}
                compact
              />
            </div>
            <div className="grid grid-cols-1 gap-3.5 sm:grid-cols-2 lg:grid-cols-3">
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("清晰度")}</span>
                <Select
                  ariaLabel={t("清晰度")}
                  value={reportPrefs.scale || 2}
                  onChange={(v) => setReportPrefs((p) => ({ ...p, scale: v }))}
                  options={[
                    { value: 2, label: "2x HiDPI" },
                    { value: 1, label: `1x ${t("标准")}` },
                  ]}
                />
              </label>
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("默认节点排序")}</span>
                <Select
                  ariaLabel={t("默认节点排序")}
                  value={reportPrefs.sort_by || "original"}
                  onChange={(v) => setReportPrefs((p) => ({ ...p, sort_by: v }))}
                  options={[
                    { value: "original", label: t("原始顺序") },
                    { value: "latency_asc", label: t("延迟从低到高") },
                    { value: "download_desc", label: t("下载速度从高到低") },
                    { value: "upload_desc", label: t("上传速度从高到低") },
                    { value: "unlocks_desc", label: t("解锁数量从多到少") },
                    { value: "name", label: t("节点名称") },
                  ]}
                />
              </label>
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("默认每页节点数（0 = 自动）")}</span>
                <input
                  type="number"
                  min={0}
                  max={500}
                  value={reportPrefs.page_size ?? 0}
                  onChange={(e) =>
                    setReportPrefs((p) => ({
                      ...p,
                      page_size: Math.max(0, Number(e.target.value) || 0),
                    }))
                  }
                  className="field-input tabular-nums"
                />
              </label>
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("默认标题")}</span>
                <input
                  type="text"
                  value={reportPrefs.title || ""}
                  onChange={(e) =>
                    setReportPrefs((p) => ({ ...p, title: e.target.value }))
                  }
                  className="field-input"
                />
              </label>
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("默认品牌名")}</span>
                <input
                  type="text"
                  value={reportPrefs.brand || ""}
                  onChange={(e) =>
                    setReportPrefs((p) => ({ ...p, brand: e.target.value }))
                  }
                  placeholder="Shione"
                  className="field-input"
                />
              </label>
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("默认页脚")}</span>
                <input
                  type="text"
                  value={reportPrefs.footer || ""}
                  onChange={(e) =>
                    setReportPrefs((p) => ({ ...p, footer: e.target.value }))
                  }
                  className="field-input"
                />
              </label>
            </div>

            <Toggle
              checked={Boolean(reportPrefs.mask_ip)}
              onChange={(v) => setReportPrefs((p) => ({ ...p, mask_ip: v }))}
              label={t("默认在报告中隐藏/脱敏 IP 地址")}
            />

            <div>
              <button
                type="submit"
                disabled={savingReport}
                className="btn-primary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-semibold"
              >
                {savingReport && (
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                )}
                {t("保存默认外观")}
              </button>
            </div>
          </form>
        </Card>
      )}

      {/* Sub-tab 4: Retention & Privacy + Geo DB */}
      {activeTab === "retention" && (
        <div className="space-y-5">
          {/* Retention Telemetry Bento */}
          <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
            <MetricStat
              compact
              label={t("已落盘记录")}
              value={retention?.stored_tasks ?? 0}
              tone="neutral"
              hint={retentionLabel(retention?.days ?? 7)}
            />
            <MetricStat
              compact
              label={t("内存临时任务")}
              value={retention?.ephemeral_tasks ?? 0}
              tone={(retention?.ephemeral_tasks ?? 0) > 0 ? "info" : "neutral"}
              hint={t("零存留 15 分钟内存缓存")}
            />
            <MetricStat
              compact
              label={t("最早落盘记录")}
              value={
                retention?.oldest_task_at
                  ? formatDateTime(retention.oldest_task_at)
                  : "—"
              }
              tone="neutral"
            />
            <MetricStat
              compact
              label={t("最近清理")}
              value={
                retention?.last_cleanup_at
                  ? t("{0} 条", retention.last_purged_count ?? 0)
                  : "—"
              }
              hint={
                retention?.last_cleanup_at
                  ? formatDateTime(retention.last_cleanup_at)
                  : t("尚未触发清理")
              }
              tone="neutral"
            />
          </div>

          <Card
            title={t("数据留存策略")}
            subtitle={t(
              "当前策略：{0} · 数据库现存 {1} 条记录",
              retentionLabel(retention?.days ?? 7),
              retention?.stored_tasks ?? 0
            )}
          >
            <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2 lg:grid-cols-4">
              {RETENTION_TILES.map((tile) => {
                const active = retDays === tile.days;
                return (
                  <button
                    key={tile.days}
                    type="button"
                    disabled={retSaving}
                    onClick={() => saveRetention(tile.days)}
                    className={`rounded-xl border p-3.5 text-left transition-all ${
                      active
                        ? "border-[var(--brand)] bg-[var(--brand-soft)]/75"
                        : tile.days === 0
                          ? "border-[var(--line)] hover:border-[var(--bad-line)]"
                          : "border-[var(--line)] hover:border-[var(--line-strong)]"
                    }`}
                  >
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-sm font-semibold text-[var(--ink)]">
                        {t(tile.label)}
                      </span>
                      {tile.days === 0 && !active && (
                        <Badge tone="warn">{t("清空历史")}</Badge>
                      )}
                    </div>
                    <div className="mt-1 text-xs leading-relaxed text-[var(--muted)]">
                      {t(tile.desc)}
                    </div>
                  </button>
                );
              })}
            </div>

            <div className="mt-4 flex flex-wrap items-center gap-2 border-t border-[var(--line)] pt-4 text-xs">
              <span className="font-medium text-[var(--ink-2)]">
                {t("自定义保留天数（1–3650）")}：
              </span>
              <input
                type="number"
                min={1}
                max={3650}
                value={customDays}
                onChange={(e) => setCustomDays(e.target.value)}
                className="field-input w-28 py-1.5 text-xs tabular-nums"
              />
              <button
                type="button"
                disabled={retSaving}
                onClick={() => {
                  const trimmed = customDays.trim();
                  if (!trimmed || !/^\d+$/.test(trimmed)) {
                    toast(t("自定义保留天数需为 1–3650 之间的整数。"), "error");
                    return;
                  }
                  const days = Number(trimmed);
                  if (!Number.isInteger(days) || days < 1 || days > 3650) {
                    toast(t("自定义保留天数需为 1–3650 之间的整数。"), "error");
                    return;
                  }
                  saveRetention(days);
                }}
                className="btn-secondary rounded-xl px-3 py-1.5 text-xs font-medium"
              >
                {t("应用天数")}
              </button>
            </div>
          </Card>

          {/* Geo DB Status */}
          {(settings.geo || []).length > 0 && (
            <Card
              title={
                <span className="inline-flex items-center gap-1.5">
                  <Database className="h-4 w-4 text-[var(--brand)]" />
                  {t("地理与 ASN 数据库状态")}
                </span>
              }
            >
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                {settings.geo!.map((g, i) => (
                  <div
                    key={i}
                    className="rounded-xl border border-[var(--line)] p-3.5 text-xs"
                  >
                    <div className="flex items-center justify-between gap-2">
                      <span className="font-semibold uppercase text-[var(--ink)]">
                        {g.kind}
                      </span>
                      <div className="flex items-center gap-2">
                        {g.updated_at && (
                          <span className="inline-flex items-center gap-1 text-[11px] tabular-nums text-[var(--muted)]">
                            <Clock className="h-3 w-3" />
                            {formatDateTime(g.updated_at)}
                          </span>
                        )}
                        <Badge tone={g.source ? "ok" : "warn"}>
                          {g.source ? t("已加载") : t("未配置")}
                        </Badge>
                      </div>
                    </div>
                    <div
                      className={`mt-1 truncate font-mono text-[11px] ${
                        g.error && !g.source
                          ? "text-[var(--bad)]"
                          : "text-[var(--muted)]"
                      }`}
                    >
                      {g.source || g.error || "—"}
                    </div>
                  </div>
                ))}
              </div>
            </Card>
          )}

          {/* Danger Zone */}
          <Card
            title={
              <span className="inline-flex items-center gap-1.5 text-[var(--bad)]">
                <ShieldAlert className="h-4 w-4" />
                {t("隐私清理与危险操作")}
              </span>
            }
          >
            <div className="flex flex-wrap items-center gap-3">
              <button
                type="button"
                disabled={purging}
                onClick={() => purgeTasks(false)}
                className="btn-secondary rounded-xl px-4 py-2 text-xs font-medium"
              >
                {t("立即清理过期记录")}
              </button>
              <button
                type="button"
                disabled={purging}
                onClick={() => purgeTasks(true)}
                className="btn-danger inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-semibold"
              >
                <Trash2 className="h-3.5 w-3.5" />
                {t("立即清空全部测试记录")}
              </button>
            </div>
          </Card>
        </div>
      )}

      {/* Sub-tab 5: Audit Log with q/action/actor filter, pagination & mobile cards */}
      {activeTab === "audit" && (
        <Card
          title={t("操作审计记录")}
          subtitle={t("记录账号变更、节点配置、策略修改等管理操作（绝不包含明文密钥）。")}
          noPadding
        >
          {/* Filter Toolbar */}
          <form
            onSubmit={(e) => {
              e.preventDefault();
              setAppliedAudit((prev) => ({
                q: auditQuery.trim(),
                action: auditAction.trim(),
                actor: auditActor.trim(),
                offset: 0,
                nonce: prev.nonce + 1,
              }));
            }}
            className="flex flex-col gap-2 border-b border-[var(--line)] bg-[var(--surface-2)]/30 px-4 py-3 sm:flex-row sm:flex-wrap sm:items-center sm:px-5"
          >
            <SearchInput
              value={auditQuery}
              onChange={setAuditQuery}
              size="sm"
              placeholder={t("关键词（动作 / 对象 / 操作者）…")}
              containerClassName="min-w-0 flex-1 sm:min-w-[180px]"
            />
            <input
              type="text"
              value={auditAction}
              onChange={(e) => setAuditAction(e.target.value)}
              placeholder={t("动作前缀（如 settings / backend）")}
              aria-label={t("按动作筛选")}
              className="field-input w-full py-1.5 font-mono text-xs sm:w-44"
            />
            <input
              type="text"
              value={auditActor}
              onChange={(e) => setAuditActor(e.target.value)}
              placeholder={t("操作者 ID 或名称")}
              aria-label={t("按操作者筛选")}
              className="field-input w-full py-1.5 text-xs sm:w-36"
            />
            <div className="flex items-center gap-1.5">
              <button
                type="submit"
                className="btn-primary shrink-0 whitespace-nowrap rounded-lg px-3 py-1.5 text-xs font-medium"
              >
                {t("查询")}
              </button>
              {hasAuditFilters && (
                <button
                  type="button"
                  onClick={() => {
                    setAuditQuery("");
                    setAuditAction("");
                    setAuditActor("");
                    setAppliedAudit((prev) => ({
                      q: "",
                      action: "",
                      actor: "",
                      offset: 0,
                      nonce: prev.nonce + 1,
                    }));
                  }}
                  className="btn-ghost inline-flex shrink-0 items-center gap-1 rounded-lg px-2 py-1.5 text-xs text-[var(--muted)] hover:text-[var(--ink)]"
                >
                  <RotateCcw className="h-3 w-3" />
                  {t("重置")}
                </button>
              )}
            </div>
          </form>

          {auditLoading ? (
            <div className="p-5 text-xs text-[var(--muted)]">
              {t("加载中…")}
            </div>
          ) : auditList.length === 0 ? (
            <div className="p-6 text-center text-xs text-[var(--muted)]">
              {t("暂无匹配的审计记录。")}
            </div>
          ) : (
            <>
              {/* Desktop Table */}
              <div className="hidden overflow-x-auto sm:block">
                <table className="w-full text-left text-xs">
                  <thead>
                    <tr className="border-b border-[var(--line)] bg-[var(--surface-2)]/50 text-[11px] text-[var(--muted)]">
                      <th className="px-4 py-2.5">{t("时间")}</th>
                      <th className="px-4 py-2.5">{t("操作者")}</th>
                      <th className="px-4 py-2.5">{t("动作")}</th>
                      <th className="px-4 py-2.5">{t("对象")}</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-[var(--line)]">
                    {auditList.map((entry, idx) => (
                      <tr
                        key={`${entry.at}-${idx}`}
                        className="hover:bg-[var(--surface-2)]/30"
                      >
                        <td className="whitespace-nowrap px-4 py-2.5 tabular-nums text-[var(--muted)]">
                          {formatDateTime(entry.at)}
                        </td>
                        <td className="px-4 py-2.5 font-medium text-[var(--ink)]">
                          {entry.actor_name || entry.actor}
                        </td>
                        <td className="px-4 py-2.5 font-mono text-[var(--brand-ink)]">
                          {entry.action}
                        </td>
                        <td className="break-all px-4 py-2.5 font-mono text-[var(--muted)]">
                          {entry.subject || "—"}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>

              {/* Mobile Cards */}
              <div className="divide-y divide-[var(--line)] sm:hidden">
                {auditList.map((entry, idx) => (
                  <div
                    key={`${entry.at}-${idx}`}
                    className="space-y-1.5 px-4 py-3 text-xs"
                  >
                    <div className="flex items-center justify-between gap-2">
                      <span className="font-semibold text-[var(--ink)]">
                        {entry.actor_name || entry.actor}
                      </span>
                      <span className="shrink-0 text-[11px] tabular-nums text-[var(--muted)]">
                        {formatDateTime(entry.at)}
                      </span>
                    </div>
                    <div className="break-all font-mono text-[var(--brand-ink)]">
                      {entry.action}
                    </div>
                    {entry.subject && (
                      <div className="break-all font-mono text-[11px] text-[var(--muted)]">
                        {entry.subject}
                      </div>
                    )}
                  </div>
                ))}
              </div>
            </>
          )}

          {/* Pagination Footer */}
          {(appliedAudit.offset > 0 || auditList.length > 0) && (
            <div className="flex flex-wrap items-center justify-between gap-2 border-t border-[var(--line)] bg-[var(--surface-2)]/25 px-4 py-2.5 text-xs sm:px-5">
              <span className="tabular-nums text-[var(--muted)]">
                {t(
                  "第 {0} 页 · 本页 {1} 条",
                  currentPage,
                  auditList.length
                )}
              </span>
              <div className="flex items-center gap-1.5">
                <button
                  type="button"
                  disabled={!hasPrevAudit || auditLoading}
                  onClick={() => {
                    setAppliedAudit((prev) => ({
                      ...prev,
                      offset: Math.max(0, prev.offset - AUDIT_PAGE_SIZE),
                    }));
                  }}
                  className="btn-secondary inline-flex items-center gap-1 rounded-lg px-2.5 py-1 text-xs font-medium"
                >
                  <ChevronLeft className="h-3.5 w-3.5" />
                  {t("上一页")}
                </button>
                <button
                  type="button"
                  disabled={!hasNextAudit || auditLoading}
                  onClick={() => {
                    setAppliedAudit((prev) => ({
                      ...prev,
                      offset: prev.offset + AUDIT_PAGE_SIZE,
                    }));
                  }}
                  className="btn-secondary inline-flex items-center gap-1 rounded-lg px-2.5 py-1 text-xs font-medium"
                >
                  {t("下一页")}
                  <ChevronRight className="h-3.5 w-3.5" />
                </button>
              </div>
            </div>
          )}
        </Card>
      )}

      {/* Modals */}
      <Modal
        open={createOpen}
        onClose={() => setCreateOpen(false)}
        title={t("新建成员账号")}
        size="sm"
        footer={
          <>
            <button
              type="button"
              onClick={() => setCreateOpen(false)}
              className="btn-secondary rounded-xl px-4 py-2 text-xs font-medium"
            >
              {t("取消")}
            </button>
            <button
              type="submit"
              form="create-acc-form"
              disabled={modalSaving}
              className="btn-primary rounded-xl px-4 py-2 text-xs font-semibold"
            >
              {t("创建账号")}
            </button>
          </>
        }
      >
        <form id="create-acc-form" onSubmit={createAccount} className="space-y-3">
          <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
            <span>{t("登录用户名")}</span>
            <input
              type="text"
              required
              value={newUser.username}
              onChange={(e) =>
                setNewUser((p) => ({ ...p, username: e.target.value }))
              }
              className="field-input"
            />
          </label>
          <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
            <span>{t("显示名称")}</span>
            <input
              type="text"
              value={newUser.name}
              onChange={(e) =>
                setNewUser((p) => ({ ...p, name: e.target.value }))
              }
              className="field-input"
            />
          </label>
          <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
            <span>{t("初始密码（至少 8 位）")}</span>
            <input
              type="password"
              required
              minLength={8}
              value={newUser.password}
              onChange={(e) =>
                setNewUser((p) => ({ ...p, password: e.target.value }))
              }
              className="field-input"
            />
          </label>
          <Toggle
            checked={newUser.grant}
            onChange={(v) => setNewUser((p) => ({ ...p, grant: v }))}
            label={t("创建后立即开通测试权限")}
          />
        </form>
      </Modal>

      <Modal
        open={Boolean(resetTarget)}
        onClose={() => setResetTarget(null)}
        title={t("重置密码")}
        subtitle={resetTarget?.name || resetTarget?.username}
        size="sm"
        footer={
          <>
            <button
              type="button"
              onClick={() => setResetTarget(null)}
              className="btn-secondary rounded-xl px-4 py-2 text-xs font-medium"
            >
              {t("取消")}
            </button>
            <button
              type="submit"
              form="reset-pwd-form"
              disabled={modalSaving}
              className="btn-primary rounded-xl px-4 py-2 text-xs font-semibold"
            >
              {t("确认重置")}
            </button>
          </>
        }
      >
        <form id="reset-pwd-form" onSubmit={resetPassword} className="space-y-3">
          <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
            <span>{t("新密码（至少 8 位）")}</span>
            <input
              type="password"
              required
              minLength={8}
              value={resetPwd}
              onChange={(e) => setResetPwd(e.target.value)}
              className="field-input"
            />
          </label>
        </form>
      </Modal>

      <Modal
        open={Boolean(limitsTarget)}
        onClose={() => setLimitsTarget(null)}
        title={t("设置个人月度额度")}
        subtitle={limitsTarget?.name || limitsTarget?.username}
        size="md"
        footer={
          <>
            <button
              type="button"
              onClick={() => setLimitsTarget(null)}
              className="btn-secondary rounded-xl px-4 py-2 text-xs font-medium"
            >
              {t("取消")}
            </button>
            <button
              type="submit"
              form="user-limits-form"
              disabled={modalSaving}
              className="btn-primary rounded-xl px-4 py-2 text-xs font-semibold"
            >
              {t("保存额度")}
            </button>
          </>
        }
      >
        <form id="user-limits-form" onSubmit={saveUserLimits}>
          <LimitsEditor value={limitsDraft} onChange={setLimitsDraft} />
        </form>
      </Modal>

      <Modal
        open={groupModalOpen}
        onClose={() => setGroupModalOpen(false)}
        title={groupIsEdit ? t("编辑群资源分配") : t("分配群空间")}
        size="md"
        footer={
          <>
            <button
              type="button"
              onClick={() => setGroupModalOpen(false)}
              className="btn-secondary rounded-xl px-4 py-2 text-xs font-medium"
            >
              {t("取消")}
            </button>
            <button
              type="submit"
              form="group-alloc-form"
              disabled={modalSaving}
              className="btn-primary rounded-xl px-4 py-2 text-xs font-semibold"
            >
              {t("保存分配")}
            </button>
          </>
        }
      >
        <form
          id="group-alloc-form"
          onSubmit={saveGroupAllocation}
          className="space-y-4"
        >
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("Telegram 群 ID（负数）")}</span>
              <input
                type="text"
                required
                disabled={groupIsEdit}
                value={groupForm.id}
                onChange={(e) =>
                  setGroupForm((p) => ({ ...p, id: e.target.value }))
                }
                placeholder="-1001234567890"
                className="field-input font-mono"
              />
            </label>
            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("群名称")}</span>
              <input
                type="text"
                required
                value={groupForm.name}
                onChange={(e) =>
                  setGroupForm((p) => ({ ...p, name: e.target.value }))
                }
                className="field-input"
              />
            </label>
          </div>

          <div className="flex flex-wrap items-center justify-between gap-3">
            <Toggle
              checked={groupForm.enabled}
              onChange={(v) => setGroupForm((p) => ({ ...p, enabled: v }))}
              label={t("启用此群空间")}
            />
            <label className="inline-flex items-center gap-2 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("最大节点并发（0 = 不限）")}</span>
              <input
                type="number"
                min={0}
                max={128}
                value={groupForm.max_concurrency || 0}
                onChange={(e) =>
                  setGroupForm((p) => ({
                    ...p,
                    max_concurrency: Math.max(0, Number(e.target.value) || 0),
                  }))
                }
                className="field-input w-20 py-1 text-xs tabular-nums"
              />
            </label>
          </div>

          <div>
            <span className="mb-1.5 block text-xs font-medium text-[var(--ink-2)]">
              {t("允许使用的执行节点")}
            </span>
            <p className="mb-1.5 text-[11px] text-[var(--muted)]">
              {t(
                "新分配的节点默认在群内启用；标有「群内未启用」的节点已由群管理员关闭。"
              )}
            </p>
            <div className="flex flex-wrap gap-1.5">
              {backends.map((b) => {
                const active = groupForm.backends.includes(b.id);
                const editing = groupIsEdit
                  ? groups.find((g) => g.id === groupForm.id)
                  : undefined;
                const notEnabled =
                  active &&
                  Boolean(editing) &&
                  (editing!.backends ?? []).includes(b.id) &&
                  !(editing!.policy?.backends ?? []).includes(b.id);
                return (
                  <button
                    key={b.id}
                    type="button"
                    onClick={() =>
                      setGroupForm((p) => ({
                        ...p,
                        backends: active
                          ? p.backends.filter((x) => x !== b.id)
                          : [...p.backends, b.id],
                      }))
                    }
                    className={`inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1 text-xs font-medium ${
                      active
                        ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                        : "border-[var(--line-strong)] text-[var(--muted)]"
                    }`}
                  >
                    <span>{b.name}</span>
                    {notEnabled && (
                      <Badge tone="warn">{t("群内未启用")}</Badge>
                    )}
                  </button>
                );
              })}
            </div>
          </div>
          <LimitsEditor
            value={groupForm.limits}
            onChange={(limits) => setGroupForm((p) => ({ ...p, limits }))}
          />
        </form>
      </Modal>
    </div>
  );
}
