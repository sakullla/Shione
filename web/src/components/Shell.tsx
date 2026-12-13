import React, { useEffect, useMemo, useState } from "react";
import {
  ArrowLeft,
  Globe,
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
import { StarGlint } from "@/components/AnimeVisuals";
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

  const mobileNavItems = showAdmin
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
    () =>
      activeGroup ? groups.find((g) => g.id === activeGroup) || null : null,
    [activeGroup, groups]
  );

  const mainMaxWidth = isAdminMode
    ? "max-w-[1340px]"
    : route.page === "history" && route.rawPage === "task"
      ? "max-w-[1380px]"
      : route.page === "test"
        ? "max-w-[1280px]"
        : "max-w-[1160px]";

  const paletteTooltip = `${t("命令面板")} (${isMac ? "⌘K" : "Ctrl+K"})`;

  return (
    <div className="tide-backdrop flex min-h-screen flex-col bg-[var(--bg)] text-[var(--ink)]">
      <a
        href="#content"
        className="sr-only focus:not-sr-only focus:fixed focus:left-3 focus:top-3 focus:z-[100] focus:rounded-xl focus:border focus:border-[var(--brand-line)] focus:bg-[var(--surface)] focus:px-3.5 focus:py-2 focus:text-xs focus:font-medium focus:text-[var(--ink)] focus:shadow-[var(--shadow-md)]"
      >
        {t("跳到主要内容")}
      </a>

      {/* Dual-Mode Floating Crystal Navigation Bar */}
      <header className="nav-glass sticky top-0 z-30 border-b border-[var(--line)]">
        <div aria-hidden="true" className="prism-ribbon opacity-90" />
        <div className="mx-auto flex h-14 w-full max-w-[1380px] items-center justify-between gap-2 px-3 sm:gap-3 sm:px-6">
          {isAdminMode ? (
            /* Admin Workspace Header Left: One-click Return + Workspace Context */
            <div className="flex min-w-0 items-center gap-2.5 sm:gap-3">
              <a
                href="#home"
                title={t("返回测速")}
                className={`inline-flex shrink-0 items-center justify-center gap-1.5 rounded-full border border-[var(--line-strong)] bg-[var(--surface)] text-xs font-medium text-[var(--ink-2)] shadow-[var(--shadow-xs)] transition-all hover:border-[var(--brand-line)] hover:bg-[var(--brand-soft)] hover:text-[var(--brand-ink)] ${
                  groups.length > 0
                    ? "h-8 w-8 sm:h-auto sm:w-auto sm:px-3 sm:py-1.5"
                    : "px-3 py-1.5"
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

              <div className="hidden min-w-0 items-center gap-2.5 sm:flex">
                <img
                  src="/assets/mark.svg"
                  alt=""
                  width={26}
                  height={26}
                  className="h-6.5 w-6.5 shrink-0 rounded-lg shadow-[var(--shadow-xs)]"
                />
                <span className="truncate text-[14px] font-bold tracking-tight text-[var(--ink)]">
                  {activeGroup ? t("群空间管理") : t("管理控制台")}
                </span>
                {activeGroupObj && (
                  <span className="hidden max-w-[180px] truncate rounded-full border border-[var(--brand-line)] bg-[var(--brand-soft)] px-2.5 py-0.5 text-[11px] font-semibold text-[var(--brand-ink)] md:inline-block">
                    {activeGroupObj.name}
                  </span>
                )}
              </div>
            </div>
          ) : (
            /* Daily Testing Header Left: Crystalline Brand Lockup */
            <div className="flex min-w-0 items-center gap-2.5">
              <a
                href="#home"
                className="group flex shrink-0 items-center gap-2.5 rounded-xl py-1 pr-1.5"
              >
                <span className="relative flex shrink-0">
                  <span
                    aria-hidden="true"
                    className="absolute -inset-1 rounded-xl opacity-0 blur-md transition-opacity duration-200 group-hover:opacity-75"
                    style={{
                      background:
                        "linear-gradient(135deg, var(--brand), var(--brand-2))",
                    }}
                  />
                  <img
                    src="/assets/mark.svg"
                    alt=""
                    width={30}
                    height={30}
                    className="relative h-7.5 w-7.5 shrink-0 rounded-xl shadow-[var(--shadow-xs)] transition-transform duration-200 group-hover:scale-[1.06]"
                  />
                </span>
                <span
                  className={`flex items-baseline gap-1.5 ${
                    groups.length > 0 ? "hidden min-[400px]:inline-flex" : "inline-flex"
                  }`}
                >
                  <span className="text-[15.5px] font-extrabold tracking-tight text-[var(--ink)]">
                    Shione
                  </span>
                  <span className="hidden items-center gap-0.5 rounded-md border border-[var(--brand-line)] bg-[var(--brand-soft)] px-1.5 py-px font-mono text-[10px] font-semibold tracking-wider text-[var(--brand-ink)] sm:inline-flex">
                    <StarGlint className="h-2.5 w-2.5" />
                    汐音
                  </span>
                </span>
              </a>
            </div>
          )}

          {/* Daily Testing Header Center: Crystalline Capsule Navigation */}
          {!isAdminMode && (
            <nav
              aria-label={t("主导航")}
              className="hidden items-center gap-1 rounded-full border border-[var(--line-strong)] bg-[var(--surface-2)]/75 p-1 shadow-[var(--shadow-xs)] md:flex"
            >
              {dailyNavItems.map((item) => {
                const active = route.page === item.id;
                return (
                  <a
                    key={item.id}
                    href={item.href}
                    aria-current={active ? "page" : undefined}
                    className={`relative inline-flex items-center gap-1.5 rounded-full px-4 py-1.5 text-[13px] font-semibold transition-all duration-150 ${
                      active
                        ? "bg-[var(--surface)] text-[var(--ink)] shadow-[var(--shadow-xs)] ring-1 ring-[var(--brand-line)]"
                        : "text-[var(--ink-2)] hover:text-[var(--ink)]"
                    }`}
                  >
                    <span
                      className={
                        active ? "text-[var(--brand)]" : "text-[var(--muted)]"
                      }
                    >
                      {item.icon}
                    </span>
                    <span>{item.label}</span>
                    {active && (
                      <StarGlint className="h-2.5 w-2.5 text-[var(--brand)]" />
                    )}
                  </a>
                );
              })}
            </nav>
          )}

          {/* Right Controls: Workspace Switcher, Admin Entry, Search Pill & Utilities */}
          <div className="flex min-w-0 items-center gap-1 sm:gap-1.5">
            {groups.length > 0 && (
              <div className="min-w-0">
                <Select
                  ariaLabel={t("资源空间")}
                  value={activeGroup}
                  onChange={setActiveGroup}
                  options={workspaceOptions}
                  align="right"
                  minMenuWidth={216}
                  className={`min-w-[112px] max-w-[144px] rounded-full px-2.5 py-1.5 text-xs font-semibold min-[420px]:max-w-[168px] sm:max-w-[196px] ${
                    activeGroup
                      ? "border-[var(--brand-line)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                      : "border-[var(--line)] bg-[var(--surface-2)]/75"
                  }`}
                />
              </div>
            )}

            {!isAdminMode && showAdmin && (
              <a
                href="#admin"
                className="hidden items-center gap-1.5 rounded-full border border-[var(--line-strong)] bg-[var(--surface)] px-3 py-1.5 text-xs font-semibold text-[var(--ink-2)] shadow-[var(--shadow-xs)] transition-all hover:border-[var(--brand-line)] hover:bg-[var(--brand-soft)] hover:text-[var(--brand-ink)] md:inline-flex"
              >
                <SlidersHorizontal aria-hidden="true" className="h-3.5 w-3.5" />
                <span>{t("管理")}</span>
              </a>
            )}

            <span
              aria-hidden="true"
              className="mx-0.5 hidden h-4 w-px bg-[var(--line-strong)] md:block"
            />

            <button
              type="button"
              onClick={() => setPaletteOpen(true)}
              title={paletteTooltip}
              aria-label={t("命令面板")}
              className="btn-ghost inline-flex h-8 shrink-0 items-center justify-center gap-1.5 rounded-full px-2 text-xs text-[var(--muted)] hover:text-[var(--ink)] lg:border lg:border-[var(--line)] lg:bg-[var(--surface)]/75 lg:px-2.5"
            >
              <Search aria-hidden="true" className="h-3.5 w-3.5" />
              <kbd className="hidden font-mono text-[10px] font-semibold text-[var(--muted)] lg:inline">
                {isMac ? "⌘K" : "Ctrl K"}
              </kbd>
            </button>

            <button
              type="button"
              onClick={toggleLang}
              className="btn-ghost inline-flex h-8 shrink-0 items-center gap-1 whitespace-nowrap rounded-full px-2 text-xs font-semibold sm:px-2.5"
            >
              <Globe aria-hidden="true" className="hidden h-3.5 w-3.5 sm:block" />
              <span>{lang === "en" ? "中文" : "EN"}</span>
            </button>

            <button
              type="button"
              onClick={toggleTheme}
              aria-label={
                theme === "dark" ? t("切换到浅色") : t("切换到深色")
              }
              title={theme === "dark" ? t("切换到浅色") : t("切换到深色")}
              className="btn-ghost inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-full"
            >
              {theme === "dark" ? (
                <Sun aria-hidden="true" className="h-4 w-4 text-amber-300" />
              ) : (
                <Moon aria-hidden="true" className="h-4 w-4 text-indigo-500" />
              )}
            </button>

            <a
              href="#account"
              title={displayName}
              aria-label={displayName}
              className="hidden h-8 w-8 shrink-0 items-center justify-center rounded-full bg-gradient-to-br from-[var(--brand)] via-[var(--brand-2)] to-[var(--brand-3)] text-xs font-bold text-white shadow-[0_2px_10px_-2px_var(--brand-glow)] ring-2 ring-[var(--surface)] transition-transform hover:scale-[1.06] sm:inline-flex"
            >
              {avatarChar}
            </a>

            <button
              type="button"
              onClick={logout}
              title={t("退出登录")}
              aria-label={t("退出登录")}
              className="btn-ghost inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-full text-[var(--muted)] hover:text-[var(--bad)]"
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
          <WifiOff aria-hidden="true" className="h-3.5 w-3.5" />
          <span>{t("网络已断开，恢复后将自动重试。")}</span>
        </div>
      )}

      {/* Centered Airy Main Canvas */}
      <main
        id="content"
        tabIndex={-1}
        className={`mx-auto w-full flex-1 px-4 pb-24 pt-5 sm:px-6 sm:pt-7 md:pb-14 lg:px-8 lg:pt-8 ${mainMaxWidth}`}
      >
        {children}
      </main>

      {/* Mobile Native-Feel Frosted Crystal Bottom Dock */}
      <nav
        aria-label={t("主导航")}
        className="nav-glass safe-bottom fixed inset-x-0 bottom-0 z-40 flex border-t border-[var(--line-strong)] px-2 md:hidden"
      >
        {mobileNavItems.map((item) => {
          const active = route.page === item.id;
          return (
            <a
              key={item.id}
              href={item.href}
              aria-current={active ? "page" : undefined}
              className={`relative flex min-h-[58px] flex-1 flex-col items-center justify-center gap-0.5 py-1.5 text-[11px] font-semibold transition-colors ${
                active ? "text-[var(--brand-ink)]" : "text-[var(--muted)]"
              }`}
            >
              {active && (
                <span
                  aria-hidden="true"
                  className="absolute top-0 h-[2.5px] w-8 rounded-b-full"
                  style={{
                    background:
                      "linear-gradient(90deg, var(--brand), var(--brand-2))",
                  }}
                />
              )}
              <span
                className={`flex h-7 w-12 items-center justify-center rounded-full transition-all ${
                  active
                    ? "bg-[var(--brand-soft)] text-[var(--brand)] shadow-[0_2px_10px_-3px_var(--brand-glow)] ring-1 ring-inset ring-[var(--brand-line)]"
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
      />
    </div>
  );
}
