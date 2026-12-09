import React, { useCallback, useEffect, useMemo, useState } from "react";
import {
  Eye,
  FileText,
  Image as ImageIcon,
  LayoutDashboard,
  Loader2,
  Lock,
  Plug,
  Server,
  Shield,
  Target,
  Users,
} from "lucide-react";
import { t } from "@/i18n";
import { useApp } from "@/context/AppContext";
import { useToast } from "@/context/ToastContext";
import { api, apiPut } from "@/lib/api";
import { formatBytes, formatDateTime } from "@/lib/format";
import { groupBackendOptions } from "@/lib/groupBackends";
import { navigateTo, type AdminModule } from "@/lib/router";
import {
  AlertBanner,
  Badge,
  Card,
  EmptyState,
  LimitsEditor,
  PageHeader,
  SearchInput,
  Select,
  Skeleton,
  Toggle,
} from "@/components/ui";
import { AdminOverview } from "./AdminOverview";
import { AdminBackends } from "./AdminBackends";
import { AdminTesting } from "./AdminTesting";
import { AdminIntegrations } from "./AdminIntegrations";
import { AdminMembers } from "./AdminMembers";
import type {
  AdminBackendDetail,
  AuditEntry,
  GroupManageView,
  GroupPolicy,
  SystemSettingsView,
} from "@/types/api";

type ResultVisibilityMode = "direct" | "summary" | "private";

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

function GroupAdminConsole({ groupId }: { groupId: string }) {
  const { toast } = useToast();
  const [loading, setLoading] = useState(true);
  const [group, setGroup] = useState<GroupManageView | null>(null);
  const [policy, setPolicy] = useState<GroupPolicy | null>(null);
  const [allowUsersText, setAllowUsersText] = useState("");
  const [audit, setAudit] = useState<AuditEntry[]>([]);
  const [auditSearch, setAuditSearch] = useState("");
  const [saving, setSaving] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const q = encodeURIComponent(groupId);
      // The policy view names every allocated backend for group and instance
      // administrators; hidden backends carry no name for others.
      const [g, a] = await Promise.all([
        api<GroupManageView>(`/v1/groups/${q}/policy`),
        api<AuditEntry[]>(`/v1/groups/${q}/audit?limit=50`).catch(() => []),
      ]);
      setGroup(g);
      setPolicy({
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
      });
      setAllowUsersText((g.policy.telegram_users || []).join(", "));
      setAudit(a || []);
    } catch (e) {
      toast(e instanceof Error ? e.message : t("加载群配置失败"), "error");
    } finally {
      setLoading(false);
    }
  }, [groupId, toast]);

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

  async function save(e: React.FormEvent) {
    e.preventDefault();
    if (!policy) return;
    if (policy.listed_only && parsedAllowlist.invalid.length > 0) {
      toast(
        t(
          "白名单包含无效的 Telegram 数字 ID：{0}",
          parsedAllowlist.invalid.slice(0, 3).join(", ")
        ),
        "error"
      );
      return;
    }

    // Build an explicit GroupPolicy payload strictly adhering to backend DisallowUnknownFields().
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
    };
    if (typeof policy.max_concurrency === "number" && policy.max_concurrency > 0) {
      payload.max_concurrency = policy.max_concurrency;
    }
    if (policy.direct_image !== undefined) {
      payload.direct_image = policy.direct_image;
    }

    setSaving(true);
    try {
      await apiPut(`/v1/groups/${encodeURIComponent(groupId)}/policy`, payload);
      toast(t("群组策略已保存。"), "ok");
      await load();
    } catch (err) {
      toast(err instanceof Error ? err.message : t("保存失败"), "error");
    } finally {
      setSaving(false);
    }
  }

  if (loading || !group || !policy) return <Skeleton kind="form" />;

  const granted = group.backends ?? [];
  const grantedOptions = groupBackendOptions(granted, group.allocated_backends, t);
  const enabledCount = policy.backends.filter((id) => granted.includes(id)).length;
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

  function toggleBackend(id: string) {
    setPolicy((p) =>
      p
        ? {
            ...p,
            backends: p.backends.includes(id)
              ? p.backends.filter((x) => x !== id)
              : [...p.backends, id],
          }
        : p
    );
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

  return (
    <div className="space-y-5">
      <PageHeader
        title={t("群空间管理")}
        subtitle={`${group.name} (${group.id})`}
        actions={
          <Badge tone={group.enabled ? (policy.enabled ? "ok" : "warn") : "bad"}>
            {!group.enabled
              ? t("实例已停用此群")
              : policy.enabled
                ? t("群内测速已启用")
                : t("群内测速已暂停")}
          </Badge>
        }
      />

      {!group.enabled && (
        <AlertBanner tone="warn">
          {t("实例管理员当前已停用本群空间分配，恢复前成员无法在本群发起测试。")}
        </AlertBanner>
      )}

      <Card
        title={t("群内测试策略")}
        subtitle={t("调整本群测速开关、结果可见性、可用节点、成员白名单与月度额度。")}
      >
        <form onSubmit={save} className="space-y-5">
          {/* Master Enable + Whitelist toggles */}
          <div className="flex flex-wrap gap-5 rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/35 px-3.5 py-3">
            <Toggle
              checked={policy.enabled}
              onChange={(v) => setPolicy((p) => (p ? { ...p, enabled: v } : p))}
              label={t("启用群内测速")}
            />
            <Toggle
              checked={policy.listed_only}
              onChange={(v) =>
                setPolicy((p) => (p ? { ...p, listed_only: v } : p))
              }
              label={t("仅白名单成员可使用")}
            />
          </div>

          {/* 3-State Result Visibility Selector */}
          <div className="space-y-2">
            <div className="flex items-center justify-between gap-2">
              <span className="text-xs font-semibold text-[var(--ink)]">
                {t("群内结果可见性与推送策略")}
              </span>
              <span className="text-[11px] text-[var(--muted)]">
                {t("互斥三选一")}
              </span>
            </div>
            <div
              role="radiogroup"
              aria-label={t("群内结果可见性与推送策略")}
              className="grid grid-cols-1 gap-2.5 sm:grid-cols-3"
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
                    className={`flex flex-col items-start rounded-xl border p-3 text-left transition-all ${
                      active
                        ? "border-[var(--brand)] bg-[var(--brand-soft)]/70 shadow-[var(--shadow-xs)]"
                        : "border-[var(--line)] bg-[var(--surface)] hover:border-[var(--line-strong)]"
                    }`}
                  >
                    <div className="flex w-full items-center justify-between gap-2">
                      <span
                        className={`inline-flex items-center gap-1.5 text-xs font-semibold ${
                          active ? "text-[var(--brand-ink)]" : "text-[var(--ink)]"
                        }`}
                      >
                        {card.icon}
                        {card.title}
                      </span>
                      <span
                        className={`h-3.5 w-3.5 shrink-0 rounded-full border-2 ${
                          active
                            ? "border-[var(--brand)] bg-[var(--brand)]"
                            : "border-[var(--line-strong)]"
                        }`}
                      />
                    </div>
                    <p className="mt-1.5 text-[11px] leading-relaxed text-[var(--muted)]">
                      {card.desc}
                    </p>
                  </button>
                );
              })}
            </div>
          </div>

          {/* Allocated Backends */}
          <fieldset className="space-y-1.5">
            <legend className="mb-1.5 text-xs font-semibold text-[var(--ink)]">
              {t("群内可用执行节点")}
            </legend>
            {grantedOptions.length === 0 ? (
              <p className="text-xs text-[var(--muted)]">
                {t("实例管理员尚未给本群分配执行节点。")}
              </p>
            ) : (
              <div className="flex flex-wrap gap-1.5">
                {grantedOptions.map((o) => {
                  const active = policy.backends.includes(o.id);
                  return (
                    <button
                      key={o.id}
                      type="button"
                      role="checkbox"
                      aria-checked={active}
                      onClick={() => toggleBackend(o.id)}
                      className={`inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1 text-xs font-medium transition-colors ${
                        active
                          ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                          : "border-[var(--line-strong)] text-[var(--muted)] hover:text-[var(--ink)]"
                      }`}
                    >
                      {o.state && (
                        <span
                          title={o.state === "online" ? t("在线") : t("离线")}
                          className={`h-2 w-2 rounded-full ${
                            o.state === "online"
                              ? "bg-[var(--ok)]"
                              : "bg-[var(--bad)]"
                          }`}
                        />
                      )}
                      <span>{o.label}</span>
                    </button>
                  );
                })}
              </div>
            )}
            <p className="text-[11px] text-[var(--muted)]">
              {grantedOptions.length > 0 && enabledCount === 0
                ? t("未启用任何执行节点时，群成员无法在本群发起测试。")
                : t("选项为实例管理员分配给本群的节点；新分配的节点默认启用。")}
            </p>
          </fieldset>

          {/* Allowlist */}
          {policy.listed_only && (
            <div className="space-y-1.5">
              <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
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

          {/* Monthly Limits with Instance Allocation Ceiling */}
          <div className="space-y-2.5 border-t border-[var(--line)] pt-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="inline-flex items-center gap-1.5 text-xs font-semibold text-[var(--ink)]">
                <Shield className="h-3.5 w-3.5 text-[var(--brand)]" />
                {t("群月度额度上限")}
              </span>
              <span className="rounded-md border border-[var(--line)] bg-[var(--surface-2)]/60 px-2 py-0.5 text-[11px] tabular-nums text-[var(--muted)]">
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
            </div>
            <LimitsEditor
              value={policy.limits}
              ceiling={group.limits}
              onChange={(limits) =>
                setPolicy((p) => (p ? { ...p, limits } : p))
              }
            />
          </div>

          <div className="flex items-center justify-end border-t border-[var(--line)] pt-4">
            <button
              type="submit"
              disabled={saving || hasInvalidAllowlist}
              className="btn-primary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-semibold"
            >
              {saving && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
              {t("保存群策略")}
            </button>
          </div>
        </form>
      </Card>

      {/* Group Audit Section (always visible with search + empty state) */}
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
              containerClassName="w-full sm:w-52"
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
                className="flex flex-col gap-1.5 px-4 py-3 sm:flex-row sm:items-center sm:justify-between sm:gap-3 sm:px-5 sm:py-2.5"
              >
                <div className="min-w-0 flex-1 space-y-0.5">
                  <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5">
                    <span className="font-medium text-[var(--ink)]">
                      {a.actor_name || a.actor}
                    </span>
                    <span className="break-all font-mono text-[var(--brand-ink)]">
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
    </div>
  );
}

export function AdminPage({
  module,
  sub,
}: {
  module: AdminModule;
  sub: string;
}) {
  const { account, activeGroup, canManageGroup } = useApp();
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [settings, setSettings] = useState<SystemSettingsView | null>(null);
  const [backends, setBackends] = useState<AdminBackendDetail[]>([]);

  const loadAll = useCallback(async () => {
    setError("");
    try {
      const [s, b] = await Promise.all([
        api<SystemSettingsView>("/v1/admin/settings"),
        api<{ backends: AdminBackendDetail[] }>("/v1/admin/backends"),
      ]);
      setSettings(s);
      setBackends(b.backends || []);
    } catch (e) {
      setError(e instanceof Error ? e.message : t("加载管理控制台失败。"));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    if (!activeGroup && account?.role === "admin") {
      loadAll();
    } else {
      setLoading(false);
    }
  }, [activeGroup, account?.role, loadAll]);

  if (activeGroup) {
    if (!canManageGroup) {
      return (
        <AlertBanner tone="bad">
          {t("当前账号没有此群空间的管理权限。")}
        </AlertBanner>
      );
    }
    return <GroupAdminConsole groupId={activeGroup} />;
  }

  if (account?.role !== "admin") {
    return (
      <AlertBanner tone="bad">{t("仅实例管理员可访问此页面。")}</AlertBanner>
    );
  }

  const onlineBackends = backends.filter((b) => b.state === "online").length;

  const modules: {
    id: AdminModule;
    label: string;
    icon: React.ReactNode;
    badge?: string;
  }[] = [
    {
      id: "overview",
      label: t("总览"),
      icon: <LayoutDashboard className="h-4 w-4" />,
    },
    {
      id: "backends",
      label: t("执行节点"),
      icon: <Server className="h-4 w-4" />,
      badge: `${onlineBackends}/${backends.length}`,
    },
    {
      id: "testing",
      label: t("检测能力"),
      icon: <Target className="h-4 w-4" />,
    },
    {
      id: "integrations",
      label: t("集成与接入"),
      icon: <Plug className="h-4 w-4" />,
    },
    {
      id: "members",
      label: t("成员与系统"),
      icon: <Users className="h-4 w-4" />,
    },
  ];

  return (
    <div className="space-y-5">
      <PageHeader
        title={t("管理控制台")}
        subtitle={t(
          "任务导向的 5 大核心管理视角：总览、执行节点、检测能力、集成与接入、成员与系统。"
        )}
      />

      {error && (
        <AlertBanner
          tone="bad"
          actions={
            <button
              type="button"
              onClick={loadAll}
              className="btn-secondary rounded-lg px-3 py-1.5 text-xs"
            >
              {t("重试")}
            </button>
          }
        >
          {error}
        </AlertBanner>
      )}

      {/* Mobile compact module switcher */}
      <div className="md:hidden">
        <Select
          ariaLabel={t("管理模块")}
          value={module}
          onChange={(v) => navigateTo(`admin/${v}`)}
          className="text-sm font-medium"
          options={modules.map((m) => ({
            value: m.id,
            label: m.badge ? `${m.label} (${m.badge})` : m.label,
            icon: m.icon,
          }))}
        />
      </div>

      {/* Desktop Left Rail + Main Panel */}
      <div className="grid grid-cols-1 gap-6 md:grid-cols-[204px_1fr]">
        <nav
          aria-label={t("管理模块")}
          className="hidden flex-col gap-0.5 md:flex"
        >
          {modules.map((m) => {
            const active = module === m.id;
            return (
              <button
                key={m.id}
                type="button"
                role="tab"
                aria-selected={active}
                onClick={() => navigateTo(`admin/${m.id}`)}
                className={`group flex items-center justify-between rounded-lg border px-3 py-2 text-left text-[13px] font-medium transition-colors ${
                  active
                    ? "border-[var(--brand-line)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                    : "border-transparent text-[var(--ink-2)] hover:bg-[var(--surface-2)] hover:text-[var(--ink)]"
                }`}
              >
                <span className="inline-flex items-center gap-2.5">
                  <span
                    className={
                      active
                        ? "text-[var(--brand)]"
                        : "text-[var(--muted)] group-hover:text-[var(--ink)]"
                    }
                  >
                    {m.icon}
                  </span>
                  <span>{m.label}</span>
                </span>
                {m.badge && (
                  <span
                    className={`rounded-full px-1.5 py-0.5 text-[10px] font-medium tabular-nums ${
                      active
                        ? "bg-[var(--surface)]/80 text-[var(--brand-ink)]"
                        : "bg-[var(--surface-2)] text-[var(--muted)]"
                    }`}
                  >
                    {m.badge}
                  </span>
                )}
              </button>
            );
          })}
        </nav>

        <div className="min-w-0">
          {loading || !settings ? (
            <Skeleton kind="form" />
          ) : module === "overview" ? (
            <AdminOverview settings={settings} backends={backends} />
          ) : module === "backends" ? (
            <AdminBackends
              settings={settings}
              backends={backends}
              onReload={loadAll}
            />
          ) : module === "testing" ? (
            <AdminTesting
              subTab={sub}
              settings={settings}
              backends={backends}
              onReload={loadAll}
              onSubTabChange={(nextSub) =>
                navigateTo(`admin/testing/${nextSub}`)
              }
            />
          ) : module === "integrations" ? (
            <AdminIntegrations
              subTab={sub}
              settings={settings}
              backends={backends}
              onReload={loadAll}
              onSubTabChange={(nextSub) =>
                navigateTo(
                  nextSub ? `admin/integrations/${nextSub}` : "admin/integrations"
                )
              }
            />
          ) : (
            <AdminMembers
              subTab={sub}
              settings={settings}
              backends={backends}
              onReload={loadAll}
              onSubTabChange={(nextSub) =>
                navigateTo(`admin/members/${nextSub}`)
              }
            />
          )}
        </div>
      </div>
    </div>
  );
}
