import React, { useCallback, useEffect, useState } from "react";
import {
  LayoutDashboard,
  Plug,
  Server,
  Target,
  Users,
} from "lucide-react";
import { t } from "@/i18n";
import { useApp } from "@/context/AppContext";
import { api } from "@/lib/api";
import { navigateTo, type AdminModule } from "@/lib/router";
import { AlertBanner, Skeleton } from "@/components/ui";
import { AdminOverview } from "./AdminOverview";
import { AdminBackends } from "./AdminBackends";
import { AdminTesting } from "./AdminTesting";
import { AdminIntegrations } from "./AdminIntegrations";
import { AdminMembers } from "./AdminMembers";
import { GroupAdminConsole } from "./GroupAdminConsole";
import type {
  AdminBackendDetail,
  NotificationSettingsView,
  SystemSettingsView,
} from "@/types/api";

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
  const [notificationSettings, setNotificationSettings] =
    useState<NotificationSettingsView | null>(null);
  const [notificationSettingsError, setNotificationSettingsError] =
    useState("");

  const reloadNotificationSettings = useCallback(async () => {
    setNotificationSettingsError("");
    try {
      const n = await api<NotificationSettingsView>(
        "/v1/admin/settings/notifications"
      );
      setNotificationSettings(n);
      return n;
    } catch (e) {
      setNotificationSettings(null);
      setNotificationSettingsError(
        e instanceof Error ? e.message : t("加载通知与巡检配置失败。")
      );
      return null;
    }
  }, []);

  const loadAll = useCallback(async () => {
    setError("");
    setNotificationSettingsError("");
    try {
      const notifPromise = api<NotificationSettingsView>(
        "/v1/admin/settings/notifications"
      )
        .then((data) => ({ ok: true as const, data }))
        .catch((err) => ({
          ok: false as const,
          error:
            err instanceof Error
              ? err.message
              : t("加载通知与巡检配置失败。"),
        }));
      const [s, b, nRes] = await Promise.all([
        api<SystemSettingsView>("/v1/admin/settings"),
        api<{ backends: AdminBackendDetail[] }>("/v1/admin/backends"),
        notifPromise,
      ]);
      setSettings(s);
      setBackends(b.backends || []);
      if (nRes.ok) {
        setNotificationSettings(nRes.data);
        setNotificationSettingsError("");
      } else {
        setNotificationSettings(null);
        setNotificationSettingsError(nRes.error);
      }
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
    return <GroupAdminConsole key={activeGroup} groupId={activeGroup} />;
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
    badgeTone?: "ok" | "neutral";
  }[] = [
    {
      id: "overview",
      label: t("总览"),
      icon: <LayoutDashboard className="h-4 w-4" />,
    },
    {
      id: "backends",
      label: t("测速后端"),
      icon: <Server className="h-4 w-4" />,
      badge: `${onlineBackends}/${backends.length}`,
      badgeTone: onlineBackends > 0 ? "ok" : "neutral",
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

  const activeModuleMeta =
    modules.find((m) => m.id === module) || modules[0];

  return (
    <div className="space-y-5">
      {error && (
        <AlertBanner
          tone="bad"
          actions={
            <button
              type="button"
              onClick={loadAll}
              className="btn-secondary rounded-lg px-3.5 py-1.5 text-xs font-medium"
            >
              {t("重试")}
            </button>
          }
        >
          {error}
        </AlertBanner>
      )}

      {/* Standalone Admin Workspace: Flat Module Rail + Spacious Content Canvas */}
      <div className="flex flex-col gap-5 lg:flex-row lg:items-start lg:gap-7">
        <aside className="lg:sticky lg:top-[68px] lg:w-52 lg:shrink-0 lg:border-r lg:border-[var(--line)] lg:pr-5">
          <div className="mb-3 hidden px-2.5 lg:block">
            <h1 className="text-[15px] font-semibold tracking-tight text-[var(--ink)]">
              {t("管理控制台")}
            </h1>
            <p className="mt-0.5 text-xs text-[var(--muted)]">
              {activeModuleMeta.label}
            </p>
          </div>

          <nav
            aria-label={t("管理模块")}
            role="tablist"
            className="no-scrollbar flex items-center gap-1 overflow-x-auto border-b border-[var(--line)] pb-2 lg:flex-col lg:items-stretch lg:overflow-visible lg:border-b-0 lg:pb-0"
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
                  className={`group relative inline-flex shrink-0 items-center justify-between gap-2 whitespace-nowrap rounded-lg px-2.5 py-2 text-xs font-medium transition-colors lg:w-full lg:text-[13px] ${
                    active
                      ? "bg-[var(--surface-2)] font-semibold text-[var(--ink)]"
                      : "text-[var(--ink-2)] hover:bg-[var(--surface-2)]/60 hover:text-[var(--ink)]"
                  }`}
                >
                  {active && (
                    <span
                      aria-hidden="true"
                      className="hidden lg:block absolute left-0 top-2 bottom-2 w-0.5 rounded-full bg-[var(--brand)]"
                    />
                  )}
                  <span className="inline-flex min-w-0 items-center gap-2.5">
                    <span
                      className={
                        active
                          ? "text-[var(--brand)]"
                          : "text-[var(--muted)] group-hover:text-[var(--ink-2)]"
                      }
                    >
                      {m.icon}
                    </span>
                    <span className="truncate">{m.label}</span>
                  </span>
                  {m.badge && (
                    <span
                      className={`inline-flex items-center gap-1 text-[11px] font-medium tabular-nums ${
                        m.badgeTone === "ok"
                          ? "text-[var(--ok)]"
                          : "text-[var(--muted)]"
                      }`}
                    >
                      <span
                        aria-hidden="true"
                        className={`h-1.5 w-1.5 rounded-full ${
                          m.badgeTone === "ok"
                            ? "bg-[var(--ok)]"
                            : "bg-[var(--muted)]"
                        }`}
                      />
                      {m.badge}
                    </span>
                  )}
                </button>
              );
            })}
          </nav>
        </aside>

        <div className="min-w-0 flex-1">
          {loading || !settings ? (
            <Skeleton kind="form" />
          ) : module === "overview" ? (
            <AdminOverview
              settings={settings}
              backends={backends}
              notificationSettings={notificationSettings}
              notificationSettingsError={notificationSettingsError}
              onRetryNotifications={reloadNotificationSettings}
            />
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
              notificationSettings={notificationSettings}
              notificationSettingsError={notificationSettingsError}
              onReload={loadAll}
              onReloadNotifications={reloadNotificationSettings}
              onSubTabChange={(nextSub) =>
                navigateTo(
                  nextSub
                    ? `admin/integrations/${nextSub}`
                    : "admin/integrations"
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
