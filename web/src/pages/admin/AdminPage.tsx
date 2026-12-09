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
import {
  AlertBanner,
  PageHeader,
  Skeleton,
} from "@/components/ui";
import { AdminOverview } from "./AdminOverview";
import { AdminBackends } from "./AdminBackends";
import { AdminTesting } from "./AdminTesting";
import { AdminIntegrations } from "./AdminIntegrations";
import { AdminMembers } from "./AdminMembers";
import { GroupAdminConsole } from "./GroupAdminConsole";
import type { AdminBackendDetail, SystemSettingsView } from "@/types/api";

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
      label: t("测速后端"),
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
          "扁平化实例管理视图：总览、测速后端与执行参数、检测能力、集成接入及成员与系统。"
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

      {/* Flattened Horizontal Module Navigation (replaces nested inner desktop sidebar) */}
      <nav
        aria-label={t("管理模块")}
        role="tablist"
        className="-mx-1 flex items-center gap-1 overflow-x-auto border-b border-[var(--line)] px-1 pb-px"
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
              className={`group relative inline-flex shrink-0 items-center gap-2 whitespace-nowrap rounded-t-lg px-3.5 py-2.5 text-[13px] font-medium transition-colors ${
                active
                  ? "text-[var(--brand-ink)]"
                  : "text-[var(--ink-2)] hover:bg-[var(--surface-2)]/60 hover:text-[var(--ink)]"
              }`}
            >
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
              {m.badge && (
                <span
                  className={`rounded-full px-1.5 py-0.5 text-[10px] font-medium tabular-nums ${
                    active
                      ? "bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                      : "bg-[var(--surface-2)] text-[var(--muted)]"
                  }`}
                >
                  {m.badge}
                </span>
              )}
              {active && (
                <span
                  aria-hidden="true"
                  className="absolute inset-x-2 -bottom-px h-0.5 rounded-full bg-[var(--brand)]"
                />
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
  );
}
