import React, { useCallback, useEffect, useMemo, useState } from "react";
import {
  ChevronRight,
  Globe,
  History,
  LogOut,
  Moon,
  PanelLeftClose,
  PanelLeftOpen,
  Search,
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
import { CommandPalette } from "@/components/CommandPalette";
import { t } from "@/i18n";
import { useApp } from "@/context/AppContext";
import { retentionLabel } from "@/lib/format";
import {
  navigateTo,
  type AdminModule,
  type ParsedRoute,
  type PrimaryPage,
} from "@/lib/router";
import { getTelegramBridge } from "@/lib/telegram";

const SIDEBAR_STORAGE_KEY = "shione-sidebar-collapsed";

function readSidebarCollapsed(): boolean {
  try {
    return localStorage.getItem(SIDEBAR_STORAGE_KEY) === "1";
  } catch {
    return false;
  }
}

function detectMacPlatform(): boolean {
  if (typeof navigator === "undefined") return false;
  const plat =
    (navigator as Navigator & { userAgentData?: { platform?: string } })
      .userAgentData?.platform ||
    navigator.platform ||
    navigator.userAgent ||
    "";
  return /mac|iphone|ipad|ipod/i.test(plat);
}

interface Crumb {
  label: string;
  href?: string;
}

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

  const [sidebarCollapsed, setSidebarCollapsed] = useState<boolean>(
    readSidebarCollapsed
  );
  const [paletteOpen, setPaletteOpen] = useState(false);
  const isMac = useMemo(detectMacPlatform, []);

  const toggleSidebar = useCallback(() => {
    setSidebarCollapsed((prev) => {
      const next = !prev;
      try {
        localStorage.setItem(SIDEBAR_STORAGE_KEY, next ? "1" : "0");
      } catch {
        // ignore storage errors
      }
      return next;
    });
  }, []);

  // Global ⌘K / Ctrl+K shortcut for CommandPalette
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.defaultPrevented) return;
      if ((e.metaKey || e.ctrlKey) && !e.altKey && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setPaletteOpen((prev) => !prev);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);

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

  const breadcrumbs = useMemo<Crumb[]>(() => {
    const crumbs: Crumb[] = [
      {
        label: activeGroupObj ? activeGroupObj.name : t("汐音"),
        href: "#home",
      },
    ];

    const primaryLabel =
      navItems.find((i) => i.id === route.page)?.label || t("测速");
    const primaryHref =
      navItems.find((i) => i.id === route.page)?.href || "#home";

    if (route.page === "test") {
      if (route.rawPage === "draft") {
        crumbs.push({ label: primaryLabel, href: "#home" });
        crumbs.push({ label: t("测试预览") });
      } else if (route.rawPage === "rule") {
        crumbs.push({ label: primaryLabel, href: "#home" });
        crumbs.push({ label: t("使用规则") });
      } else {
        crumbs.push({ label: primaryLabel });
      }
      return crumbs;
    }

    if (route.page === "history") {
      if (route.rawPage === "task" && route.id) {
        crumbs.push({ label: primaryLabel, href: "#history" });
        const shortId =
          route.id.length > 10 ? route.id.slice(0, 8) : route.id;
        crumbs.push({ label: `${t("检测报告")} #${shortId}` });
      } else {
        crumbs.push({ label: primaryLabel });
      }
      return crumbs;
    }

    if (route.page === "account") {
      const tabLabels: Record<"profile" | "usage" | "rules", string> = {
        profile: t("个人资料"),
        usage: t("资源用量"),
        rules: t("常用规则"),
      };
      const tab = route.accountTab || "profile";
      crumbs.push({ label: primaryLabel, href: "#account" });
      crumbs.push({ label: tabLabels[tab] });
      return crumbs;
    }

    if (route.page === "admin") {
      if (activeGroup) {
        crumbs.push({ label: t("群空间管理") });
        return crumbs;
      }

      const modLabels: Record<AdminModule, string> = {
        overview: t("总览"),
        backends: t("执行节点"),
        testing: t("检测能力"),
        integrations: t("集成与接入"),
        members: t("成员与系统"),
      };
      const subLabels: Record<string, string> = {
        targets: t("测速目标"),
        probes: t("自定义探测"),
        scripts: t("扩展脚本"),
        telegram: "Telegram Bot",
        substore: "Sub-Store",
        compat: t("兼容入口"),
        accounts: t("账号管理"),
        groups: t("群组配额"),
        report: t("报告外观"),
        retention: t("留存策略"),
        audit: t("审计日志"),
      };

      crumbs.push({ label: primaryLabel, href: primaryHref });
      const modLabel = modLabels[route.adminModule];
      const subLabel = route.adminSub ? subLabels[route.adminSub] : "";
      if (subLabel) {
        crumbs.push({
          label: modLabel,
          href: `#admin/${route.adminModule}`,
        });
        crumbs.push({ label: subLabel });
      } else {
        crumbs.push({ label: modLabel });
      }
      return crumbs;
    }

    crumbs.push({ label: primaryLabel });
    return crumbs;
  }, [
    activeGroup,
    activeGroupObj,
    lang,
    route.accountTab,
    route.adminModule,
    route.adminSub,
    route.id,
    route.page,
    route.rawPage,
    showAdmin,
  ]);

  return (
    <div className="tide-backdrop flex min-h-screen bg-[var(--bg)] text-[var(--ink)]">
      <a
        href="#content"
        className="sr-only focus:not-sr-only focus:fixed focus:left-3 focus:top-3 focus:z-[100] focus:rounded-lg focus:border focus:border-[var(--brand-line)] focus:bg-[var(--surface)] focus:px-3 focus:py-1.5 focus:text-xs focus:font-medium focus:text-[var(--ink)] focus:shadow-[var(--shadow-md)]"
      >
        {t("跳到主要内容")}
      </a>

      {/* Desktop Collapsible Precision Sidebar */}
      <aside
        className={`sticky top-0 hidden h-screen shrink-0 flex-col border-r border-[var(--line)] bg-[var(--surface)]/95 backdrop-blur-md transition-[width] duration-200 ease-out lg:flex ${
          sidebarCollapsed ? "w-16" : "w-[220px]"
        }`}
      >
        {/* Brand Row (aligned to 48px top header) */}
        <div
          className={`flex h-12 shrink-0 items-center border-b border-[var(--line)] ${
            sidebarCollapsed ? "justify-center px-2" : "justify-between px-3.5"
          }`}
        >
          <a
            href="#home"
            title={sidebarCollapsed ? `Shione · ${t("汐音工作台")}` : undefined}
            className="group flex min-w-0 items-center gap-2.5"
          >
            <img
              src="/assets/mark.svg"
              alt=""
              width={26}
              height={26}
              className="h-6.5 w-6.5 shrink-0 rounded-lg shadow-[var(--shadow-xs)] transition-transform duration-150 group-hover:scale-[1.03]"
            />
            {!sidebarCollapsed && (
              <div className="min-w-0 leading-tight">
                <div className="truncate text-[13px] font-semibold tracking-tight text-[var(--ink)]">
                  Shione
                </div>
                <div className="truncate text-[10px] text-[var(--muted)]">
                  {t("汐音工作台")}
                </div>
              </div>
            )}
          </a>

          {!sidebarCollapsed && (
            <button
              type="button"
              onClick={toggleSidebar}
              title={t("折叠侧边栏")}
              aria-label={t("折叠侧边栏")}
              className="btn-ghost shrink-0 rounded-md p-1.5 text-[var(--muted)]"
            >
              <PanelLeftClose className="h-4 w-4" />
            </button>
          )}
        </div>

        {/* Expand button when collapsed */}
        {sidebarCollapsed && (
          <div className="flex justify-center border-b border-[var(--line)] py-2">
            <button
              type="button"
              onClick={toggleSidebar}
              title={t("展开侧边栏")}
              aria-label={t("展开侧边栏")}
              className="btn-ghost rounded-lg p-1.5 text-[var(--muted)]"
            >
              <PanelLeftOpen className="h-4 w-4" />
            </button>
          </div>
        )}

        {/* Workspace Scope Switcher */}
        {groups.length > 0 && (
          <div
            className={`border-b border-[var(--line)] ${
              sidebarCollapsed ? "flex justify-center px-2 py-2.5" : "px-3 py-2.5"
            }`}
          >
            {sidebarCollapsed ? (
              <button
                type="button"
                onClick={() => setPaletteOpen(true)}
                title={`${t("资源空间")}：${activeGroupObj ? activeGroupObj.name : t("个人空间")}`}
                aria-label={t("资源空间")}
                className="flex h-9 w-9 items-center justify-center rounded-lg border border-[var(--line)] bg-[var(--surface-2)]/80 text-[var(--ink-2)] transition-colors hover:border-[var(--line-strong)] hover:text-[var(--ink)]"
              >
                {activeGroupObj ? (
                  <Users className="h-4 w-4 text-[var(--brand)]" />
                ) : (
                  <User className="h-4 w-4" />
                )}
              </button>
            ) : (
              <>
                <label
                  htmlFor="desktop-workspace-select"
                  className="block px-0.5 text-[10px] font-medium uppercase tracking-wider text-[var(--muted)]"
                >
                  {t("资源空间")}
                </label>
                <Select
                  id="desktop-workspace-select"
                  ariaLabel={t("资源空间")}
                  value={activeGroup}
                  onChange={setActiveGroup}
                  options={workspaceOptions}
                  minMenuWidth={204}
                  className="mt-1 py-1.5 text-xs font-medium"
                />
              </>
            )}
          </div>
        )}

        {/* Main Navigation */}
        <nav
          aria-label={t("主导航")}
          className={`flex-1 space-y-0.5 overflow-y-auto ${
            sidebarCollapsed ? "px-2 py-2.5" : "p-2.5"
          }`}
        >
          {navItems.map((item) => {
            const active = route.page === item.id;
            return (
              <a
                key={item.id}
                href={item.href}
                aria-current={active ? "page" : undefined}
                title={sidebarCollapsed ? item.label : undefined}
                className={`relative flex items-center rounded-lg text-[13px] font-medium transition-all ${
                  sidebarCollapsed
                    ? "h-9 justify-center px-0"
                    : "gap-2.5 px-2.5 py-2"
                } ${
                  active
                    ? "bg-[var(--brand-soft)] text-[var(--brand-ink)] ring-1 ring-inset ring-[var(--brand-line)]"
                    : "text-[var(--ink-2)] hover:bg-[var(--surface-2)] hover:text-[var(--ink)]"
                }`}
              >
                {active && !sidebarCollapsed && (
                  <span
                    aria-hidden="true"
                    className="absolute left-0 top-1/2 h-4 w-[3px] -translate-y-1/2 rounded-r-full bg-[var(--brand)]"
                  />
                )}
                <span
                  className={
                    active ? "text-[var(--brand)]" : "text-[var(--muted)]"
                  }
                >
                  {item.icon}
                </span>
                <span className={sidebarCollapsed ? "sr-only" : "truncate"}>
                  {item.label}
                </span>
              </a>
            );
          })}
        </nav>

        {/* Bottom User Profile */}
        <div
          className={`border-t border-[var(--line)] ${
            sidebarCollapsed ? "flex flex-col items-center gap-1.5 p-2" : "p-2.5"
          }`}
        >
          {sidebarCollapsed ? (
            <>
              <a
                href="#account"
                title={displayName}
                className="flex h-8 w-8 items-center justify-center rounded-lg bg-[var(--brand)] text-xs font-semibold text-[var(--brand-on)] shadow-[var(--shadow-xs)]"
              >
                {avatarChar}
              </a>
              <button
                type="button"
                onClick={logout}
                title={t("退出登录")}
                aria-label={t("退出登录")}
                className="btn-ghost rounded-lg p-1.5 text-[var(--muted)]"
              >
                <LogOut className="h-4 w-4" />
              </button>
            </>
          ) : (
            <div className="flex items-center gap-2 rounded-lg border border-[var(--line)] bg-[var(--surface-2)]/65 px-2 py-1.5">
              <a
                href="#account"
                className="flex min-w-0 flex-1 items-center gap-2 rounded-md focus-visible:ring-0"
              >
                <div className="flex h-7 w-7 shrink-0 items-center justify-center rounded-md bg-[var(--brand)] text-xs font-semibold text-[var(--brand-on)] shadow-[var(--shadow-xs)]">
                  {avatarChar}
                </div>
                <div className="min-w-0 flex-1">
                  <div className="truncate text-xs font-semibold text-[var(--ink)]">
                    {displayName}
                  </div>
                  <div className="truncate text-[10px] text-[var(--muted)]">
                    {account?.role === "admin" ? t("实例管理员") : t("成员")}
                  </div>
                </div>
              </a>
              <button
                type="button"
                onClick={logout}
                title={t("退出登录")}
                aria-label={t("退出登录")}
                className="shrink-0 rounded-md p-1.5 text-[var(--muted)] transition-colors hover:bg-[var(--surface)] hover:text-[var(--ink)]"
              >
                <LogOut className="h-3.5 w-3.5" />
              </button>
            </div>
          )}
        </div>
      </aside>

      {/* Main Column */}
      <div className="flex min-w-0 flex-1 flex-col">
        {/* Minimal 48px Top Header */}
        <header className="sticky top-0 z-30 flex h-12 items-center justify-between gap-2 border-b border-[var(--line)] bg-[var(--surface)]/88 px-3 backdrop-blur-lg sm:gap-3 sm:px-4 lg:px-6">
          {/* Left: Mobile Brand / Desktop Multi-level Breadcrumbs */}
          <div className="flex min-w-0 items-center gap-2">
            <a
              href="#home"
              className="flex shrink-0 items-center gap-2 lg:hidden"
            >
              <img
                src="/assets/mark.svg"
                alt=""
                width={24}
                height={24}
                className="h-6 w-6 shrink-0 rounded-md shadow-[var(--shadow-xs)]"
              />
              <span className="text-[13px] font-semibold tracking-tight text-[var(--ink)]">
                Shione
              </span>
            </a>

            <nav
              aria-label={t("当前位置")}
              className="hidden min-w-0 items-center gap-1 text-xs text-[var(--muted)] lg:flex"
            >
              {breadcrumbs.map((crumb, idx) => {
                const isLast = idx === breadcrumbs.length - 1;
                return (
                  <React.Fragment key={`${crumb.label}-${idx}`}>
                    {idx > 0 && (
                      <ChevronRight
                        aria-hidden="true"
                        className="h-3.5 w-3.5 shrink-0 opacity-45"
                      />
                    )}
                    {isLast || !crumb.href ? (
                      <span
                        className={`truncate ${
                          isLast
                            ? "font-medium text-[var(--ink)]"
                            : "text-[var(--muted)]"
                        }`}
                      >
                        {crumb.label}
                      </span>
                    ) : (
                      <a
                        href={crumb.href}
                        className="truncate rounded px-1 py-0.5 text-[var(--muted)] transition-colors hover:bg-[var(--surface-2)] hover:text-[var(--ink)]"
                      >
                        {crumb.label}
                      </a>
                    )}
                  </React.Fragment>
                );
              })}
            </nav>
          </div>

          {/* Right: Command Palette Trigger + Workspace (Mobile) + Controls */}
          <div className="flex min-w-0 items-center gap-1 sm:gap-1.5">
            {/* Desktop Command Palette trigger */}
            <button
              type="button"
              onClick={() => setPaletteOpen(true)}
              aria-label={t("命令面板")}
              className="hidden h-7.5 items-center gap-2 rounded-lg border border-[var(--line-strong)] bg-[var(--surface-2)]/70 px-2.5 text-xs text-[var(--muted)] transition-colors hover:border-[var(--line-strong)] hover:bg-[var(--surface-2)] hover:text-[var(--ink)] md:inline-flex"
            >
              <Search className="h-3.5 w-3.5 shrink-0" />
              <span className="max-w-[130px] truncate">{t("快速跳转…")}</span>
              <kbd className="kbd-chip ml-1">
                {isMac ? "⌘K" : "Ctrl K"}
              </kbd>
            </button>

            {/* Mobile Command Palette trigger */}
            <button
              type="button"
              onClick={() => setPaletteOpen(true)}
              title={t("命令面板")}
              aria-label={t("命令面板")}
              className="btn-ghost shrink-0 rounded-lg p-1.5 md:hidden"
            >
              <Search className="h-4 w-4" />
            </button>

            {groups.length > 0 && (
              <div className="min-w-0 lg:hidden">
                <Select
                  ariaLabel={t("资源空间")}
                  value={activeGroup}
                  onChange={setActiveGroup}
                  options={workspaceOptions}
                  align="right"
                  minMenuWidth={204}
                  className="max-w-[112px] px-2 py-1 text-xs font-medium min-[400px]:max-w-[144px] sm:max-w-[180px]"
                />
              </div>
            )}

            {systemInfo && !activeGroup && (
              <a
                href={
                  account?.role === "admin"
                    ? "#admin/members/retention"
                    : undefined
                }
                title={t("当前实例测试记录留存策略")}
                className={`hidden items-center gap-1 rounded-full border px-2 py-0.5 text-[11px] font-medium transition-colors sm:inline-flex ${
                  systemInfo.retention_days === 0
                    ? "border-[var(--warn-line)] bg-[var(--warn-soft)] text-[var(--warn)]"
                    : "border-[var(--line)] bg-[var(--surface-2)]/75 text-[var(--ink-2)] hover:border-[var(--line-strong)]"
                }`}
              >
                {systemInfo.retention_days === 0 ? (
                  <Shield className="h-3 w-3" />
                ) : (
                  <ShieldCheck className="h-3 w-3 text-[var(--ok)]" />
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
              className="btn-ghost shrink-0 rounded-lg p-1.5"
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
              className="btn-ghost shrink-0 rounded-lg p-1.5 lg:hidden"
            >
              <LogOut className="h-4 w-4" />
            </button>
          </div>
        </header>

        {/* Offline banner */}
        {!online && (
          <div
            role="status"
            className="flex items-center justify-center gap-2 border-b border-[var(--warn-line)] bg-[var(--warn-soft)] px-4 py-1.5 text-xs font-medium text-[var(--warn)]"
          >
            <WifiOff className="h-3.5 w-3.5" />
            <span>{t("网络已断开，恢复后将自动重试。")}</span>
          </div>
        )}

        {/* Main Content */}
        <main
          id="content"
          tabIndex={-1}
          className="mx-auto w-full max-w-6xl flex-1 px-3.5 pb-24 pt-4 sm:px-6 sm:pt-5 lg:pb-10 lg:pt-6"
        >
          {children}
        </main>
      </div>

      {/* Mobile Native-Feel Frosted Bottom Navigation */}
      <nav
        aria-label={t("主导航")}
        className="safe-bottom fixed inset-x-0 bottom-0 z-40 flex border-t border-[var(--line)] bg-[var(--surface)]/90 px-2 backdrop-blur-xl lg:hidden"
      >
        {navItems.map((item) => {
          const active = route.page === item.id;
          return (
            <a
              key={item.id}
              href={item.href}
              aria-current={active ? "page" : undefined}
              className={`flex min-h-[54px] flex-1 flex-col items-center justify-center gap-0.5 py-1.5 text-[11px] font-medium transition-colors ${
                active ? "text-[var(--brand-ink)]" : "text-[var(--muted)]"
              }`}
            >
              <span
                className={`flex h-7 w-11 items-center justify-center rounded-full transition-colors ${
                  active
                    ? "bg-[var(--brand-soft)] text-[var(--brand)] ring-1 ring-inset ring-[var(--brand-line)]"
                    : ""
                }`}
              >
                {item.icon}
              </span>
              <span>{item.label}</span>
            </a>
          );
        })}
      </nav>

      {/* Global Command Palette (⌘K / Ctrl+K) */}
      <CommandPalette
        open={paletteOpen}
        onClose={() => setPaletteOpen(false)}
        sidebarCollapsed={sidebarCollapsed}
        onToggleSidebar={toggleSidebar}
      />
    </div>
  );
}
