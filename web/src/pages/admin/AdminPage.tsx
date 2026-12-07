import React, { useCallback, useEffect, useState } from "react";
import {
  LayoutDashboard,
  Loader2,
  Plug,
  Server,
  Target,
  Users,
} from "lucide-react";
import { t } from "@/i18n";
import { useApp } from "@/context/AppContext";
import { useToast } from "@/context/ToastContext";
import { api, apiPut } from "@/lib/api";
import { formatDateTime } from "@/lib/format";
import { groupBackendOptions } from "@/lib/groupBackends";
import { navigateTo, type AdminModule } from "@/lib/router";
import {
  AlertBanner,
  Card,
  LimitsEditor,
  PageHeader,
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

function GroupAdminConsole({ groupId }: { groupId: string }) {
  const { toast } = useToast();
  const [loading, setLoading] = useState(true);
  const [group, setGroup] = useState<GroupManageView | null>(null);
  const [policy, setPolicy] = useState<GroupPolicy | null>(null);
  const [allowUsersText, setAllowUsersText] = useState("");
  const [audit, setAudit] = useState<AuditEntry[]>([]);
  const [saving, setSaving] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const q = encodeURIComponent(groupId);
      // The policy view names every allocated backend for group and instance
      // administrators; hidden backends carry no name for others.
      const [g, a] = await Promise.all([
        api<GroupManageView>(`/v1/groups/${q}/policy`),
        api<AuditEntry[]>(`/v1/groups/${q}/audit?limit=30`).catch(() => []),
      ]);
      setGroup(g);
      setPolicy({ ...g.policy, backends: g.policy.backends ?? [] });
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

  async function save(e: React.FormEvent) {
    e.preventDefault();
    if (!policy) return;
    setSaving(true);
    try {
      const users = allowUsersText
        .split(/[,，\s]+/)
        .map((s) => s.trim())
        .filter(Boolean);
      await apiPut(`/v1/groups/${encodeURIComponent(groupId)}/policy`, {
        ...policy,
        telegram_users: users,
      });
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

  return (
    <div className="space-y-5">
      <PageHeader
        title={t("群空间管理")}
        subtitle={`${group.name} (${group.id})`}
      />
      <Card title={t("群内测试策略")}>
        <form onSubmit={save} className="space-y-4">
          <div className="space-y-1.5">
            <div className="flex flex-wrap gap-5">
              <Toggle
                checked={policy.enabled}
                onChange={(v) => setPolicy((p) => (p ? { ...p, enabled: v } : p))}
                label={t("启用群内测速")}
              />
              <Toggle
                checked={effectiveDirectImage}
                onChange={(v) =>
                  setPolicy((p) =>
                    p
                      ? {
                          ...p,
                          direct_image: v,
                          ...(v ? { private_details: false } : {}),
                        }
                      : p
                  )
                }
                label={t("群内直出图")}
              />
              <Toggle
                checked={policy.private_details}
                onChange={(v) =>
                  setPolicy((p) =>
                    p
                      ? {
                          ...p,
                          private_details: v,
                          ...(v ? { direct_image: false } : {}),
                        }
                      : p
                  )
                }
                label={t("仅发起人与管理员可查看详情")}
              />
              <Toggle
                checked={policy.listed_only}
                onChange={(v) =>
                  setPolicy((p) => (p ? { ...p, listed_only: v } : p))
                }
                label={t("仅白名单成员可使用")}
              />
            </div>
            <p className="text-[11px] text-[var(--muted)]">
              {policy.private_details
                ? t(
                    "已开启私密详情，群内不自动直出报告图；开启「群内直出图」将自动关闭私密详情。"
                  )
                : effectiveDirectImage
                  ? t(
                      "开启「群内直出图」后，本群测试（含本群与个人额度）完成后将自动直出报告图，且不受全局「禁用自动推送」限制；与「仅发起人与管理员可查看详情」互斥。"
                    )
                  : t(
                      "关闭「群内直出图」后，群内测试完成仅展示摘要卡片，不自动发送报告图。"
                    )}
            </p>
          </div>

          <fieldset className="space-y-1.5">
            <legend className="mb-1.5 text-xs font-medium text-[var(--ink-2)]">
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
                      className={`inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1 text-xs font-medium ${
                        active
                          ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                          : "border-[var(--line-strong)] text-[var(--muted)]"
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

          {policy.listed_only && (
            <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("白名单 Telegram ID（逗号分隔）")}</span>
              <input
                type="text"
                value={allowUsersText}
                onChange={(e) => setAllowUsersText(e.target.value)}
                className="field-input font-mono"
              />
            </label>
          )}

          <LimitsEditor
            value={policy.limits}
            onChange={(limits) =>
              setPolicy((p) => (p ? { ...p, limits } : p))
            }
          />

          <button
            type="submit"
            disabled={saving}
            className="btn-primary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-semibold"
          >
            {saving && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
            {t("保存群策略")}
          </button>
        </form>
      </Card>

      {audit.length > 0 && (
        <Card title={t("群组操作记录")} noPadding>
          <div className="divide-y divide-[var(--line)] text-xs">
            {audit.map((a, i) => (
              <div
                key={i}
                className="flex flex-col gap-1.5 px-4 py-3 sm:flex-row sm:items-center sm:justify-between sm:gap-2 sm:px-5 sm:py-2.5"
              >
                <div className="min-w-0 flex-1 break-words">
                  <span className="font-medium">{a.actor_name || a.actor}</span>{" "}
                  <span className="break-all font-mono text-[var(--brand-ink)]">
                    {a.action}
                  </span>
                </div>
                <span className="shrink-0 tabular-nums text-[var(--muted)]">
                  {formatDateTime(a.at)}
                </span>
              </div>
            ))}
          </div>
        </Card>
      )}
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

  const modules: {
    id: AdminModule;
    label: string;
    icon: React.ReactNode;
    badge?: number;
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
      badge: backends.length,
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
        subtitle={t("任务导向的 5 大核心管理视角：总览、执行节点、检测能力、集成与接入、成员与系统。")}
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
            label: m.label,
            icon: m.icon,
          }))}
        />
      </div>

      {/* Desktop Left Rail + Main Panel */}
      <div className="grid grid-cols-1 gap-6 md:grid-cols-[200px_1fr]">
        <nav
          aria-label={t("管理模块")}
          className="hidden flex-col gap-1 md:flex"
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
                className={`flex items-center justify-between rounded-xl px-3.5 py-2.5 text-left text-sm font-medium transition-colors ${
                  active
                    ? "bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                    : "text-[var(--ink-2)] hover:bg-[var(--surface-2)] hover:text-[var(--ink)]"
                }`}
              >
                <span className="inline-flex items-center gap-2.5">
                  {m.icon}
                  <span>{m.label}</span>
                </span>
                {typeof m.badge === "number" && (
                  <span className="rounded-full bg-[var(--surface)] px-2 py-0.5 text-[11px] tabular-nums text-[var(--muted)]">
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
              settings={settings}
              backends={backends}
              onReload={loadAll}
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
