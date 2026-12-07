import React, { useEffect, useMemo } from "react";
import {
  Globe,
  History,
  LogOut,
  Moon,
  Shield,
  ShieldCheck,
  SlidersHorizontal,
  Sun,
  User,
  Users,
  WifiOff,
  Zap,
} from "lucide-react";
import { Select } from "@/components/ui";
import { t } from "@/i18n";
import { useApp } from "@/context/AppContext";
import { retentionLabel } from "@/lib/format";
import { navigateTo, type ParsedRoute, type PrimaryPage } from "@/lib/router";
import { getTelegramBridge } from "@/lib/telegram";

export function Shell({
  route,
  children,
}: {
  route: ParsedRoute;
  children: React.ReactNode;
}) {
  const {
    account,
    groups,
    activeGroup,
    canManageGroup,
    setActiveGroup,
    systemInfo,
    theme,
    toggleTheme,
    lang,
    toggleLang,
    logout,
    online,
  } = useApp();

  const showAdmin = activeGroup
    ? canManageGroup
    : account?.role === "admin";

  const navItems: {
    id: PrimaryPage;
    href: string;
    label: string;
    icon: React.ReactNode;
  }[] = [
    {
      id: "test",
      href: "#home",
      label: t("测速"),
      icon: <Zap className="h-4 w-4" />,
    },
    {
      id: "history",
      href: "#history",
      label: t("记录"),
      icon: <History className="h-4 w-4" />,
    },
    {
      id: "account",
      href: "#account",
      label: lang === "en" ? "Account" : "账号",
      icon: <User className="h-4 w-4" />,
    },
  ];
  if (showAdmin) {
    navItems.push({
      id: "admin",
      href: "#admin",
      label: t("管理"),
      icon: <SlidersHorizontal className="h-4 w-4" />,
    });
  }

  // Sync Telegram Mini App BackButton
  useEffect(() => {
    const bridge = getTelegramBridge();
    if (!bridge?.isVersionAtLeast?.("6.1") || !bridge.BackButton) return;
    const isRoot = route.page === "test" && route.rawPage === "home";
    if (isRoot) {
      bridge.BackButton.hide();
      return;
    }
    bridge.BackButton.show();
    const handler = () => {
      if (route.rawPage === "task") navigateTo("history");
      else if (route.page === "admin" && route.adminModule !== "overview")
        navigateTo("admin");
      else navigateTo("home");
    };
    bridge.BackButton.onClick(handler);
    return () => {
      bridge.BackButton?.offClick?.(handler);
    };
  }, [route.adminModule, route.page, route.rawPage]);

  // Document title
  useEffect(() => {
    const titles: Record<PrimaryPage, string> = {
      test: t("测速"),
      history: route.rawPage === "task" ? t("检测报告") : t("记录"),
      account: lang === "en" ? "Account" : "账号",
      admin: t("管理"),
    };
    document.title = `${titles[route.page]} · ${t("汐音")}`;
  }, [route.page, route.rawPage, lang]);

  const displayName =
    account?.name || account?.username || t("Telegram 用户");
  const avatarChar = Array.from(displayName)[0]?.toUpperCase() || "汐";

  const workspaceOptions = useMemo(
    () => [
      {
        value: "",
        label: t("个人空间"),
        icon: <User className="h-3.5 w-3.5" />,
      },
      ...groups.map((g) => ({
        value: g.id,
        label: g.name,
        icon: <Users className="h-3.5 w-3.5" />,
      })),
    ],
    [groups, lang]
  );

  const activeGroupObj = useMemo(
    () => (activeGroup ? groups.find((g) => g.id === activeGroup) || null : null),
    [activeGroup, groups]
  );

  return (
    <div className="tide-backdrop flex min-h-screen bg-[var(--bg)] text-[var(--ink)]">
      {/* Desktop Left Sidebar */}
      <aside className="sticky top-0 hidden h-screen w-60 shrink-0 flex-col border-r border-[var(--line)] bg-[var(--surface)]/95 backdrop-blur-md lg:flex">
        <div className="flex h-15 items-center gap-2.5 border-b border-[var(--line)] px-4">
          <a href="#home" className="group flex items-center gap-2.5">
            <img
              src="/assets/mark.svg"
              alt=""
              width={30}
              height={30}
              className="h-7.5 w-7.5 rounded-xl shadow-[var(--shadow-xs)] transition-transform duration-150 group-hover:scale-[1.03]"
            />
            <div>
              <div className="text-sm font-bold tracking-tight text-[var(--ink)]">
                Shione
              </div>
              <div className="text-[11px] leading-none text-[var(--muted)]">
                {t("汐音工作台")}
              </div>
            </div>
          </a>
        </div>

        {/* Workspace Scope Switcher (when user has groups) */}
        {groups.length > 0 && (
          <div className="border-b border-[var(--line)] px-3 py-3">
            <label
              htmlFor="desktop-workspace-select"
              className="block px-0.5 text-[10px] font-semibold uppercase tracking-wider text-[var(--muted)]"
            >
              {t("资源空间")}
            </label>
            <Select
              id="desktop-workspace-select"
              ariaLabel={t("资源空间")}
              value={activeGroup}
              onChange={setActiveGroup}
              options={workspaceOptions}
              minMenuWidth={216}
              className="mt-1.5 py-1.5 text-xs font-medium"
            />
          </div>
        )}

        <nav aria-label={t("主导航")} className="flex-1 space-y-1 p-3">
          {navItems.map((item) => {
            const active = route.page === item.id;
            return (
              <a
                key={item.id}
                href={item.href}
                aria-current={active ? "page" : undefined}
                className={`relative flex items-center gap-2.5 rounded-xl px-3 py-2.5 text-sm font-medium transition-all ${
                  active
                    ? "bg-[var(--brand-soft)] text-[var(--brand-ink)] shadow-[var(--shadow-xs)] ring-1 ring-inset ring-[var(--brand-line)]"
                    : "text-[var(--ink-2)] hover:bg-[var(--surface-2)] hover:text-[var(--ink)]"
                }`}
              >
                {active && (
                  <span
                    aria-hidden="true"
                    className="absolute left-0 top-1/2 h-4 w-1 -translate-y-1/2 rounded-r-full bg-[var(--brand)]"
                  />
                )}
                <span className={active ? "text-[var(--brand)]" : "text-[var(--muted)]"}>
                  {item.icon}
                </span>
                <span>{item.label}</span>
              </a>
            );
          })}
        </nav>

        {/* Bottom User Profile */}
        <div className="border-t border-[var(--line)] p-3">
          <div className="flex items-center gap-2.5 rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/70 px-2.5 py-2">
            <div
              className="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg text-xs font-bold text-[var(--brand-on)] shadow-[var(--shadow-xs)]"
              style={{
                background: "linear-gradient(135deg, var(--brand), var(--brand-2))",
              }}
            >
              {avatarChar}
            </div>
            <div className="min-w-0 flex-1">
              <div className="truncate text-xs font-semibold text-[var(--ink)]">
                {displayName}
              </div>
              <div className="text-[11px] text-[var(--muted)]">
                {account?.role === "admin" ? t("实例管理员") : t("成员")}
              </div>
            </div>
            <button
              type="button"
              onClick={logout}
              title={t("退出登录")}
              aria-label={t("退出登录")}
              className="rounded-lg p-1.5 text-[var(--muted)] transition-colors hover:bg-[var(--surface)] hover:text-[var(--ink)]"
            >
              <LogOut className="h-4 w-4" />
            </button>
          </div>
        </div>
      </aside>

      {/* Main Column */}
      <div className="flex min-w-0 flex-1 flex-col">
        {/* Top Header */}
        <header className="sticky top-0 z-30 flex h-14 items-center justify-between gap-2 border-b border-[var(--line)] bg-[var(--surface)]/86 px-3 backdrop-blur-lg sm:gap-3 sm:px-4 lg:px-6">
          <div className="flex min-w-0 shrink-0 items-center gap-2">
            <a href="#home" className="flex shrink-0 items-center gap-2 lg:hidden">
              <img
                src="/assets/mark.svg"
                alt=""
                width={26}
                height={26}
                className="h-6.5 w-6.5 shrink-0 rounded-lg shadow-[var(--shadow-xs)]"
              />
              <span className="text-sm font-bold tracking-tight">Shione</span>
            </a>
            <div className="hidden items-center gap-1.5 text-xs text-[var(--muted)] lg:flex">
              <span className="font-medium text-[var(--ink-2)]">
                {activeGroupObj ? activeGroupObj.name : t("汐音")}
              </span>
              <span className="opacity-50">/</span>
              <span className="font-semibold text-[var(--ink)]">
                {navItems.find((i) => i.id === route.page)?.label || t("测速")}
              </span>
            </div>
          </div>

          <div className="flex min-w-0 items-center gap-1 sm:gap-1.5">
            {groups.length > 0 && (
              <div className="min-w-0 lg:hidden">
                <Select
                  ariaLabel={t("资源空间")}
                  value={activeGroup}
                  onChange={setActiveGroup}
                  options={workspaceOptions}
                  align="right"
                  minMenuWidth={208}
                  className="max-w-[120px] px-2 py-1 text-xs font-medium min-[400px]:max-w-[148px] sm:max-w-[180px]"
                />
              </div>
            )}

            {systemInfo && !activeGroup && (
              <a
                href={account?.role === "admin" ? "#admin/members/retention" : undefined}
                title={t("当前实例测试记录留存策略")}
                className={`hidden items-center gap-1 rounded-full border px-2.5 py-1 text-[11px] font-medium transition-colors sm:inline-flex ${
                  systemInfo.retention_days === 0
                    ? "border-[var(--warn-line)] bg-[var(--warn-soft)] text-[var(--warn)]"
                    : "border-[var(--line)] bg-[var(--surface-2)]/80 text-[var(--ink-2)] hover:border-[var(--line-strong)]"
                }`}
              >
                {systemInfo.retention_days === 0 ? (
                  <Shield className="h-3.5 w-3.5" />
                ) : (
                  <ShieldCheck className="h-3.5 w-3.5 text-[var(--ok)]" />
                )}
                <span>{retentionLabel(systemInfo.retention_days)}</span>
              </a>
            )}

            <button
              type="button"
              onClick={toggleLang}
              className="btn-ghost inline-flex shrink-0 items-center gap-1 whitespace-nowrap rounded-lg px-2 py-1.5 text-xs font-medium"
            >
              <Globe className="h-3.5 w-3.5" />
              <span>{lang === "en" ? "中文" : "EN"}</span>
            </button>

            <button
              type="button"
              onClick={toggleTheme}
              aria-label={theme === "dark" ? t("切换到浅色") : t("切换到深色")}
              title={theme === "dark" ? t("切换到浅色") : t("切换到深色")}
              className="btn-ghost shrink-0 rounded-lg p-1.5 sm:p-2"
            >
              {theme === "dark" ? (
                <Sun className="h-4 w-4" />
              ) : (
                <Moon className="h-4 w-4" />
              )}
            </button>

            <button
              type="button"
              onClick={logout}
              title={t("退出登录")}
              aria-label={t("退出登录")}
              className="btn-ghost shrink-0 rounded-lg p-1.5 sm:p-2 lg:hidden"
            >
              <LogOut className="h-4 w-4" />
            </button>
          </div>
        </header>

        {/* Offline banner */}
        {!online && (
          <div
            role="status"
            className="flex items-center justify-center gap-2 border-b border-[var(--warn-line)] bg-[var(--warn-soft)] px-4 py-2 text-xs font-medium text-[var(--warn)]"
          >
            <WifiOff className="h-3.5 w-3.5" />
            <span>{t("网络已断开，恢复后将自动重试。")}</span>
          </div>
        )}

        {/* Content */}
        <main
          id="content"
          tabIndex={-1}
          className="mx-auto w-full max-w-6xl flex-1 px-3.5 pb-24 pt-4 sm:px-6 sm:pt-5 lg:pb-10 lg:pt-7"
        >
          {children}
        </main>
      </div>

      {/* Mobile Bottom Navigation (frosted glass, 3 or 4 clean destinations) */}
      <nav
        aria-label={t("主导航")}
        className="safe-bottom fixed inset-x-0 bottom-0 z-40 flex border-t border-[var(--line)] bg-[var(--surface)]/88 px-2 backdrop-blur-xl lg:hidden"
      >
        {navItems.map((item) => {
          const active = route.page === item.id;
          return (
            <a
              key={item.id}
              href={item.href}
              aria-current={active ? "page" : undefined}
              className={`flex flex-1 flex-col items-center justify-center gap-0.5 py-2 text-[11px] font-medium transition-colors ${
                active ? "text-[var(--brand-ink)]" : "text-[var(--muted)]"
              }`}
            >
              <span
                className={`flex h-7 w-11 items-center justify-center rounded-full transition-colors ${
                  active ? "bg-[var(--brand-soft)] text-[var(--brand)]" : ""
                }`}
              >
                {item.icon}
              </span>
              <span>{item.label}</span>
            </a>
          );
        })}
      </nav>
    </div>
  );
}
