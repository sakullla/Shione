import React, { useEffect, useMemo, useState } from "react";
import {
  ArrowLeft,
  History,
  LogOut,
  Moon,
  Search,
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
import {
  navigateTo,
  type ParsedRoute,
  type PrimaryPage,
} from "@/lib/router";
import { getTelegramBridge } from "@/lib/telegram";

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
    theme,
    toggleTheme,
    lang,
    toggleLang,
    logout,
    online,
  } = useApp();

  const [paletteOpen, setPaletteOpen] = useState(false);
  const isMac = useMemo(detectMacPlatform, []);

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

  const isAdminMode = route.page === "admin" && showAdmin;

  const dailyNavItems: {
    id: PrimaryPage;
    href: string;
    label: string;
    icon: React.ReactNode;
  }[] = [
    {
      id: "test",
      href: "#home",
      label: t("测速"),
      icon: <Zap aria-hidden="true" className="h-4 w-4" />,
    },
    {
      id: "history",
      href: "#history",
      label: t("记录"),
      icon: <History aria-hidden="true" className="h-4 w-4" />,
    },
    {
      id: "account",
      href: "#account",
      label: lang === "en" ? "Account" : "账号",
      icon: <User aria-hidden="true" className="h-4 w-4" />,
    },
  ];

  const navItems = showAdmin
    ? [
        ...dailyNavItems,
        {
          id: "admin" as PrimaryPage,
          href: "#admin",
          label: t("管理"),
          icon: <SlidersHorizontal aria-hidden="true" className="h-4 w-4" />,
        },
      ]
    : dailyNavItems;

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
      admin: showAdmin
        ? activeGroup
          ? t("群空间管理")
          : t("管理控制台")
        : t("管理"),
    };
    document.title = `${titles[route.page]} · ${t("汐音")}`;
  }, [route.page, route.rawPage, activeGroup, showAdmin, lang]);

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
    () =>
      activeGroup ? groups.find((g) => g.id === activeGroup) || null : null,
    [activeGroup, groups]
  );

  // Standardised two Shell widths (1200px daily workspace/lists, 1360px reports/admin);
  // focused standalone pages (Login/Setup/Invite) own the third tier.
  const mainMaxWidth =
    isAdminMode ||
    (route.page === "history" &&
      (route.rawPage === "task" || route.rawPage === "compare"))
      ? "max-w-[1360px]"
      : "max-w-[1200px]";

  const shortcutLabel = isMac ? "⌘K" : "Ctrl+K";
  const paletteTooltip = `${t("命令面板")} (${shortcutLabel})`;

  return (
    <div className="flex min-h-screen flex-col bg-[var(--bg)] text-[var(--ink)]">
      <a
        href="#content"
        className="sr-only focus:not-sr-only focus:fixed focus:left-3 focus:top-3 focus:z-[100] focus:rounded-lg focus:border focus:border-[var(--brand-line)] focus:bg-[var(--surface)] focus:px-3 focus:py-1.5 focus:text-xs focus:font-medium focus:text-[var(--ink)] focus:shadow-[var(--shadow-sm)]"
      >
        {t("跳到主要内容")}
      </a>

      {/* Restrained 52px Sticky Top Navigation Bar */}
      <header className="nav-glass sticky top-0 z-30 border-b border-[var(--line)]">
        <div className="mx-auto flex h-[52px] w-full max-w-[1360px] items-center justify-between gap-2 px-3 sm:gap-3 sm:px-6">
          {isAdminMode ? (
            /* Admin Workspace Header Left: One-click Return + Context */
            <div className="flex min-w-0 items-center gap-2.5">
              <a
                href="#home"
                title={t("返回测速")}
                className={`btn-ghost inline-flex shrink-0 items-center justify-center gap-1.5 rounded-lg text-xs font-medium text-[var(--ink-2)] hover:text-[var(--ink)] ${
                  groups.length > 0
                    ? "h-8 w-8 sm:h-auto sm:w-auto sm:px-2.5 sm:py-1.5"
                    : "px-2.5 py-1.5"
                }`}
              >
                <ArrowLeft aria-hidden="true" className="h-3.5 w-3.5 shrink-0" />
                <span className={groups.length > 0 ? "sr-only sm:not-sr-only" : ""}>
                  {t("返回测速")}
                </span>
              </a>

              <span
                aria-hidden="true"
                className="hidden h-4 w-px bg-[var(--line-strong)] sm:block"
              />

              <div className="hidden min-w-0 items-center gap-2 sm:flex">
                <img
                  src="/assets/mark.svg"
                  alt=""
                  width={22}
                  height={22}
                  className="h-5.5 w-5.5 shrink-0 rounded-md"
                />
                <span className="truncate text-sm font-semibold tracking-tight text-[var(--ink)]">
                  {activeGroup ? t("群空间管理") : t("管理控制台")}
                </span>
                {activeGroupObj && (
                  <span className="hidden max-w-[180px] truncate rounded-md bg-[var(--brand-soft)] px-2 py-0.5 text-xs font-medium text-[var(--brand-ink)] md:inline-block">
                    {activeGroupObj.name}
                  </span>
                )}
              </div>
            </div>
          ) : (
            /* Daily Header Left: Crisp Brand Lockup */
            <div className="flex min-w-0 items-center">
              <a
                href="#home"
                className="flex shrink-0 items-center gap-2 rounded-lg py-1 pr-1.5 transition-opacity hover:opacity-85"
              >
                <img
                  src="/assets/mark.svg"
                  alt=""
                  width={24}
                  height={24}
                  className="h-6 w-6 shrink-0 rounded-md"
                />
                <span
                  className={`text-sm font-semibold tracking-tight text-[var(--ink)] ${
                    groups.length > 0 ? "hidden min-[400px]:inline" : "inline"
                  }`}
                >
                  Shione
                </span>
              </a>
            </div>
          )}

          {/* Daily Header Center: Flat Primary Navigation */}
          {!isAdminMode && (
            <nav
              aria-label={t("主导航")}
              className="hidden items-center gap-1 md:flex"
            >
              {navItems.map((item) => {
                const active = route.page === item.id;
                return (
                  <a
                    key={item.id}
                    href={item.href}
                    aria-current={active ? "page" : undefined}
                    className={`inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-sm font-medium transition-colors ${
                      active
                        ? "bg-[var(--brand-soft)] font-semibold text-[var(--brand-ink)]"
                        : "text-[var(--muted)] hover:bg-[var(--surface-2)] hover:text-[var(--ink)]"
                    }`}
                  >
                    {item.icon}
                    <span>{item.label}</span>
                  </a>
                );
              })}
            </nav>
          )}

          {/* Right Utilities: Workspace Switcher + Command Palette Search + Icon Actions */}
          <div className="flex min-w-0 items-center gap-1 sm:gap-1.5">
            {groups.length > 0 && (
              <div className="mr-0.5 min-w-0">
                <Select
                  ariaLabel={t("资源空间")}
                  value={activeGroup}
                  onChange={setActiveGroup}
                  options={workspaceOptions}
                  align="right"
                  minMenuWidth={216}
                  className={`min-w-[76px] max-w-[136px] rounded-lg px-2.5 py-1 text-xs font-medium min-[420px]:max-w-[164px] sm:max-w-[196px] ${
                    activeGroup
                      ? "border-[var(--brand-line)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                      : "border-[var(--line)] bg-[var(--surface-2)]/70"
                  }`}
                />
              </div>
            )}

            <button
              type="button"
              onClick={() => setPaletteOpen(true)}
              title={paletteTooltip}
              aria-label={t("命令面板")}
              className="inline-flex h-8 shrink-0 items-center justify-center gap-2 rounded-lg border border-transparent text-[var(--muted)] transition-colors hover:bg-[var(--surface-2)] hover:text-[var(--ink)] active:bg-[var(--surface-3)] max-sm:w-8 sm:border-[var(--line-strong)] sm:bg-[var(--surface)] sm:px-2.5 sm:shadow-[var(--shadow-xs)] sm:hover:border-[var(--brand-line)] sm:hover:bg-[var(--surface)]"
            >
              <Search aria-hidden="true" className="h-3.5 w-3.5 shrink-0" />
              <span className="hidden text-xs font-normal text-[var(--muted)] lg:inline">
                {t("搜索命令")}
              </span>
              <kbd className="kbd-chip hidden sm:inline-flex">
                {shortcutLabel}
              </kbd>
            </button>

            <button
              type="button"
              onClick={toggleLang}
              className="btn-ghost inline-flex h-8 shrink-0 items-center whitespace-nowrap rounded-lg px-2 text-xs font-medium text-[var(--muted)] hover:text-[var(--ink)]"
            >
              {lang === "en" ? "中文" : "EN"}
            </button>

            <button
              type="button"
              onClick={toggleTheme}
              aria-label={
                theme === "dark" ? t("切换到浅色") : t("切换到深色")
              }
              title={theme === "dark" ? t("切换到浅色") : t("切换到深色")}
              className="btn-ghost inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-lg text-[var(--muted)] hover:text-[var(--ink)]"
            >
              {theme === "dark" ? (
                <Sun aria-hidden="true" className="h-4 w-4" />
              ) : (
                <Moon aria-hidden="true" className="h-4 w-4" />
              )}
            </button>

            <button
              type="button"
              onClick={logout}
              title={t("退出登录")}
              aria-label={t("退出登录")}
              className="btn-ghost inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-lg text-[var(--muted)] hover:text-[var(--bad)]"
            >
              <LogOut aria-hidden="true" className="h-4 w-4" />
            </button>
          </div>
        </div>
      </header>

      {/* Offline banner */}
      {!online && (
        <div
          role="status"
          className="flex items-center justify-center gap-2 border-b border-[var(--warn-line)] bg-[var(--warn-soft)] px-4 py-2 text-xs font-medium text-[var(--warn)]"
        >
          <WifiOff aria-hidden="true" className="h-3.5 w-3.5 shrink-0" />
          <span>{t("网络已断开，恢复后将自动重试。")}</span>
        </div>
      )}

      {/* Main Content Canvas */}
      <main
        id="content"
        tabIndex={-1}
        className={`mx-auto w-full flex-1 px-3 pb-24 pt-4 focus:outline-none focus-visible:outline-none sm:px-6 sm:pt-6 md:pb-12 lg:px-8 ${mainMaxWidth}`}
      >
        {children}
      </main>

      {/* Mobile Bottom Navigation Dock */}
      <nav
        aria-label={t("主导航")}
        className="safe-bottom fixed inset-x-0 bottom-0 z-40 flex border-t border-[var(--line)] bg-[var(--surface)]/95 px-2 backdrop-blur-md md:hidden"
      >
        {navItems.map((item) => {
          const active = route.page === item.id;
          return (
            <a
              key={item.id}
              href={item.href}
              aria-current={active ? "page" : undefined}
              className={`relative flex min-h-[54px] flex-1 flex-col items-center justify-center gap-0.5 rounded-lg py-1.5 text-[11px] font-medium transition-colors focus:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-[var(--brand)] ${
                active
                  ? "font-semibold text-[var(--brand-ink)]"
                  : "text-[var(--muted)]"
              }`}
            >
              <span
                className={`flex h-6 w-10 items-center justify-center rounded-full transition-colors ${
                  active ? "bg-[var(--brand-soft)] text-[var(--brand-ink)]" : ""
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
      />
    </div>
  );
}
