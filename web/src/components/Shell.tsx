import React, { useEffect, useMemo, useRef, useState } from "react";
import {
  Activity,
  ArrowLeft,
  ArrowUpRight,
  CalendarClock,
  ChevronRight,
  Globe,
  History,
  Layers,
  LayoutDashboard,
  LogOut,
  Menu,
  Moon,
  PanelLeftClose,
  PanelLeftOpen,
  Plug,
  Search,
  Server,
  SlidersHorizontal,
  Sun,
  Target,
  User,
  Users,
  WifiOff,
  X,
  Zap,
} from "lucide-react";
import { Badge, Drawer, Select, useOverlayLayer } from "@/components/ui";
import { CommandPalette } from "@/components/CommandPalette";
import { t } from "@/i18n";
import { useApp } from "@/context/AppContext";
import {
  formatElapsed,
  statusLabel,
  statusTone,
} from "@/lib/format";
import {
  navigateTo,
  type AdminModule,
  type ParsedRoute,
  type PrimaryPage,
} from "@/lib/router";
import { getTelegramBridge } from "@/lib/telegram";
import type { TaskStatus } from "@/types/api";

const SIDEBAR_STORAGE_KEY = "shione-sidebar-collapsed";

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

function readInitialSidebarCollapsed(): boolean {
  try {
    return localStorage.getItem(SIDEBAR_STORAGE_KEY) === "1";
  } catch {
    return false;
  }
}

function taskPercent(task: TaskStatus): number {
  const total = task.progress?.total || 0;
  if (total <= 0) return task.state === "running" ? 8 : 0;
  const done =
    (task.progress.done || 0) +
    (task.progress.failed || 0) +
    (task.progress.skipped || 0);
  return Math.max(0, Math.min(100, Math.round((done / total) * 100)));
}

function taskDisplayTitle(task: TaskStatus): string {
  if (task.title?.trim()) return task.title.trim();
  if (task.source_label?.trim()) return task.source_label.trim();
  if (task.report_number) return `#${task.report_number}`;
  return task.task_id.slice(0, 12);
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
    activeTasks,
    setActiveGroup,
    theme,
    toggleTheme,
    lang,
    toggleLang,
    logout,
    online,
  } = useApp();

  const [paletteOpen, setPaletteOpen] = useState(false);
  const [sidebarCollapsed, setSidebarCollapsed] = useState<boolean>(
    readInitialSidebarCollapsed
  );
  const [mobileMenuOpen, setMobileMenuOpen] = useState(false);
  const [activePopoverOpen, setActivePopoverOpen] = useState(false);
  const activePopoverRef = useRef<HTMLDivElement | null>(null);
  const activePopoverTriggerRef = useRef<HTMLButtonElement | null>(null);
  const activePopoverSkipFocusRef = useRef(false);
  const isMac = useMemo(detectMacPlatform, []);

  const toggleSidebar = () => {
    setSidebarCollapsed((prev) => {
      const next = !prev;
      try {
        localStorage.setItem(SIDEBAR_STORAGE_KEY, next ? "1" : "0");
      } catch {
        // ignore storage restrictions
      }
      return next;
    });
  };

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

  // Coordinate active tasks popover focus entry, focus return, and stacked
  // Escape handling with ui.tsx's overlay layer stack (e.g. CommandPalette).
  useOverlayLayer({
    open: activePopoverOpen && activeTasks.length > 0,
    onClose: () => setActivePopoverOpen(false),
    containerRef: activePopoverRef,
    skipRestoreFocusRef: activePopoverSkipFocusRef,
    restoreFocusRef: activePopoverTriggerRef,
    autoFocusContainer: true,
    lockScroll: false,
  });

  // Close active tasks popover when empty or on outside pointer click
  useEffect(() => {
    if (activeTasks.length === 0 && activePopoverOpen) {
      setActivePopoverOpen(false);
    }
  }, [activeTasks.length, activePopoverOpen]);

  useEffect(() => {
    if (!activePopoverOpen) return;
    const onPointerDown = (e: PointerEvent) => {
      if (paletteOpen) return;
      const target = e.target as Node | null;
      if (!target) return;
      if (activePopoverRef.current?.contains(target)) return;
      const el = target instanceof Element ? target : target.parentElement;
      if (el?.closest("[data-active-tasks-trigger]")) return;
      // Preserve focus on another interactive element if the user clicked one
      activePopoverSkipFocusRef.current = Boolean(
        el?.closest(
          'a[href], button, input, select, textarea, [tabindex]:not([tabindex="-1"])'
        )
      );
      setActivePopoverOpen(false);
    };
    document.addEventListener("pointerdown", onPointerDown);
    return () => {
      document.removeEventListener("pointerdown", onPointerDown);
    };
  }, [activePopoverOpen, paletteOpen]);

  // Close mobile drawer on route change
  useEffect(() => {
    setMobileMenuOpen(false);
  }, [route.page, route.rawPage, route.id, route.adminModule]);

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
      icon: <Zap aria-hidden="true" className="h-4 w-4 shrink-0" />,
    },
    {
      id: "subscriptions",
      href: "#subscriptions",
      label: t("订阅库"),
      icon: <Layers aria-hidden="true" className="h-4 w-4 shrink-0" />,
    },
    {
      id: "history",
      href: "#history",
      label: t("记录"),
      icon: <History aria-hidden="true" className="h-4 w-4 shrink-0" />,
    },
    {
      id: "schedules",
      href: "#schedules",
      label: t("定时巡检"),
      icon: <CalendarClock aria-hidden="true" className="h-4 w-4 shrink-0" />,
    },
    {
      id: "account",
      href: "#account",
      label: lang === "en" ? "Account" : "账号",
      icon: <User aria-hidden="true" className="h-4 w-4 shrink-0" />,
    },
  ];

  const adminNavItem = {
    id: "admin" as PrimaryPage,
    href: "#admin",
    label: t("管理"),
    icon: <SlidersHorizontal aria-hidden="true" className="h-4 w-4 shrink-0" />,
  };

  const adminSubItems: {
    id: AdminModule;
    href: string;
    label: string;
    icon: React.ReactNode;
  }[] = [
    {
      id: "overview",
      href: "#admin/overview",
      label: t("总览"),
      icon: <LayoutDashboard aria-hidden="true" className="h-3.5 w-3.5 shrink-0" />,
    },
    {
      id: "backends",
      href: "#admin/backends",
      label: t("测速后端"),
      icon: <Server aria-hidden="true" className="h-3.5 w-3.5 shrink-0" />,
    },
    {
      id: "testing",
      href: "#admin/testing",
      label: t("检测能力"),
      icon: <Target aria-hidden="true" className="h-3.5 w-3.5 shrink-0" />,
    },
    {
      id: "integrations",
      href: "#admin/integrations",
      label: t("集成与接入"),
      icon: <Plug aria-hidden="true" className="h-3.5 w-3.5 shrink-0" />,
    },
    {
      id: "members",
      href: "#admin/members",
      label: t("成员与系统"),
      icon: <Users aria-hidden="true" className="h-3.5 w-3.5 shrink-0" />,
    },
  ];

  // Mobile dock stays within 5 items so 320px viewports never overflow or crowd
  const mobileDockItems = showAdmin
    ? [
        dailyNavItems[0], // 测速
        dailyNavItems[1], // 订阅库
        dailyNavItems[2], // 记录
        dailyNavItems[4], // 账号
        adminNavItem,     // 管理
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
      if (route.rawPage === "task" || route.rawPage === "compare") {
        navigateTo("history");
      } else if (route.page === "subscriptions" && route.id) {
        navigateTo("subscriptions");
      } else if (route.page === "admin" && route.adminModule !== "overview") {
        navigateTo("admin");
      } else {
        navigateTo("home");
      }
    };
    bridge.BackButton.onClick(handler);
    return () => {
      bridge.BackButton?.offClick?.(handler);
    };
  }, [route.adminModule, route.id, route.page, route.rawPage]);

  // Document title
  useEffect(() => {
    const titles: Record<PrimaryPage, string> = {
      test: t("测速"),
      subscriptions: t("订阅库"),
      history:
        route.rawPage === "task"
          ? t("检测报告")
          : route.rawPage === "compare"
            ? t("任务对比")
            : t("记录"),
      schedules: t("定时巡检"),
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

  const aggregateActiveProgress = useMemo(() => {
    if (activeTasks.length === 0) return 0;
    const sum = activeTasks.reduce((acc, task) => acc + taskPercent(task), 0);
    return Math.round(sum / activeTasks.length);
  }, [activeTasks]);

  const contextHeading = useMemo(() => {
    if (isAdminMode) {
      return activeGroup ? t("群空间管理") : t("管理控制台");
    }
    switch (route.page) {
      case "test":
        return t("测速工作台");
      case "subscriptions":
        return t("订阅库");
      case "schedules":
        return t("定时巡检");
      case "history":
        if (route.rawPage === "task") return t("检测报告");
        if (route.rawPage === "compare") return t("任务对比");
        return t("历史与趋势");
      case "account":
        return t("账号与偏好");
      default:
        return t("测速工作台");
    }
  }, [isAdminMode, activeGroup, route.page, route.rawPage]);

  const adminModuleLabel = useMemo(() => {
    if (!isAdminMode || activeGroup) return "";
    return (
      adminSubItems.find((item) => item.id === route.adminModule)?.label || ""
    );
  }, [isAdminMode, activeGroup, route.adminModule, lang]);

  const mainMaxWidth =
    isAdminMode ||
    (route.page === "history" &&
      (route.rawPage === "task" || route.rawPage === "compare"))
      ? "max-w-[1380px]"
      : "max-w-[1220px]";

  const shortcutLabel = isMac ? "⌘K" : "Ctrl+K";
  const paletteTooltip = `${t("命令面板")} (${shortcutLabel})`;

  return (
    <div className="flex min-h-screen bg-[var(--bg)] text-[var(--ink)]">
      <a
        href="#content"
        className="sr-only focus:not-sr-only focus:fixed focus:left-3 focus:top-3 focus:z-[100] focus:rounded-lg focus:border focus:border-[var(--brand-line)] focus:bg-[var(--surface)] focus:px-3 focus:py-1.5 focus:text-xs focus:font-medium focus:text-[var(--ink)] focus:shadow-[var(--shadow-sm)]"
      >
        {t("跳到主要内容")}
      </a>

      {/* Desktop Collapsible Modern Sidebar Rail (>= md) */}
      <aside
        aria-label={t("侧边导航")}
        className={`sidebar-surface sticky top-0 z-30 hidden h-screen shrink-0 flex-col transition-[width] duration-200 md:flex ${
          sidebarCollapsed ? "w-[64px]" : "w-[236px]"
        }`}
      >
        {/* Brand + Collapse Toggle */}
        <div
          className={`flex h-[52px] shrink-0 items-center border-b border-[var(--line)] ${
            sidebarCollapsed ? "justify-center px-2" : "justify-between px-3.5"
          }`}
        >
          {!sidebarCollapsed && (
            <a
              href="#home"
              className="flex min-w-0 items-center gap-2.5 rounded-lg py-1 pr-1.5 transition-opacity hover:opacity-85"
            >
              <img
                src="/assets/mark.svg"
                alt=""
                width={24}
                height={24}
                className="h-6 w-6 shrink-0 rounded-md"
              />
              <div className="min-w-0">
                <div className="truncate text-sm font-semibold tracking-tight text-[var(--ink)]">
                  Shione
                </div>
              </div>
            </a>
          )}
          <button
            type="button"
            onClick={toggleSidebar}
            aria-label={sidebarCollapsed ? t("展开侧边栏") : t("收起侧边栏")}
            aria-expanded={!sidebarCollapsed}
            title={sidebarCollapsed ? t("展开侧边栏") : t("收起侧边栏")}
            className="btn-ghost inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-lg text-[var(--muted)] hover:text-[var(--ink)]"
          >
            {sidebarCollapsed ? (
              <PanelLeftOpen aria-hidden="true" className="h-4 w-4" />
            ) : (
              <PanelLeftClose aria-hidden="true" className="h-4 w-4" />
            )}
          </button>
        </div>

        {/* Workspace Switcher inside expanded sidebar */}
        {!sidebarCollapsed && groups.length > 0 && (
          <div className="shrink-0 border-b border-[var(--line)] px-3 py-2.5">
            <Select
              ariaLabel={t("资源空间")}
              value={activeGroup}
              onChange={setActiveGroup}
              options={workspaceOptions}
              align="left"
              minMenuWidth={212}
              className={`w-full rounded-lg px-2.5 py-1.5 text-xs font-medium ${
                activeGroup
                  ? "border-[var(--brand-line)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                  : "border-[var(--line)] bg-[var(--surface-2)]/70"
              }`}
            />
          </div>
        )}

        {/* Primary & Admin Navigation */}
        <nav
          aria-label={t("主导航")}
          className="flex-1 space-y-1 overflow-y-auto px-2.5 py-3"
        >
          {dailyNavItems.map((item) => {
            const active = route.page === item.id;
            return (
              <a
                key={item.id}
                href={item.href}
                aria-current={active ? "page" : undefined}
                title={sidebarCollapsed ? item.label : undefined}
                className={`group relative flex items-center rounded-lg text-sm font-medium transition-colors ${
                  sidebarCollapsed
                    ? "h-9 justify-center px-0"
                    : "gap-2.5 px-2.5 py-2"
                } ${
                  active
                    ? "bg-[var(--brand-soft)] font-semibold text-[var(--brand-ink)]"
                    : "text-[var(--ink-2)] hover:bg-[var(--surface-2)] hover:text-[var(--ink)]"
                }`}
              >
                {active && (
                  <span
                    aria-hidden="true"
                    className="absolute left-0 top-1.5 bottom-1.5 w-[3px] rounded-r-full bg-[var(--brand)]"
                  />
                )}
                <span
                  className={
                    active
                      ? "text-[var(--brand-ink)]"
                      : "text-[var(--muted)] group-hover:text-[var(--ink)]"
                  }
                >
                  {item.icon}
                </span>
                <span
                  className={
                    sidebarCollapsed ? "sr-only" : "min-w-0 flex-1 truncate"
                  }
                >
                  {item.label}
                </span>
              </a>
            );
          })}

          {showAdmin && (
            <div className="pt-2.5">
              <div
                className={`mb-1.5 border-t border-[var(--line)] pt-2.5 ${
                  sidebarCollapsed ? "px-0" : "px-2.5"
                }`}
              >
                {!sidebarCollapsed && (
                  <span className="text-[11px] font-medium tracking-wide text-[var(--muted)]">
                    {activeGroup ? t("群空间") : t("系统管理")}
                  </span>
                )}
              </div>
              <a
                href={adminNavItem.href}
                aria-current={route.page === "admin" ? "page" : undefined}
                title={sidebarCollapsed ? adminNavItem.label : undefined}
                className={`group relative flex items-center rounded-lg text-sm font-medium transition-colors ${
                  sidebarCollapsed
                    ? "h-9 justify-center px-0"
                    : "gap-2.5 px-2.5 py-2"
                } ${
                  route.page === "admin"
                    ? "bg-[var(--brand-soft)] font-semibold text-[var(--brand-ink)]"
                    : "text-[var(--ink-2)] hover:bg-[var(--surface-2)] hover:text-[var(--ink)]"
                }`}
              >
                {route.page === "admin" && (
                  <span
                    aria-hidden="true"
                    className="absolute left-0 top-1.5 bottom-1.5 w-[3px] rounded-r-full bg-[var(--brand)]"
                  />
                )}
                <span
                  className={
                    route.page === "admin"
                      ? "text-[var(--brand-ink)]"
                      : "text-[var(--muted)] group-hover:text-[var(--ink)]"
                  }
                >
                  {adminNavItem.icon}
                </span>
                <span
                  className={
                    sidebarCollapsed ? "sr-only" : "min-w-0 flex-1 truncate"
                  }
                >
                  {adminNavItem.label}
                </span>
              </a>

              {/* Quick admin sub-module links when expanded & managing instance */}
              {!sidebarCollapsed && !activeGroup && isAdminMode && (
                <div className="mt-1 ml-3.5 space-y-0.5 border-l border-[var(--line)] pl-2.5">
                  {adminSubItems.map((sub) => {
                    const subActive = route.adminModule === sub.id;
                    return (
                      <a
                        key={sub.id}
                        href={sub.href}
                        aria-current={subActive ? "page" : undefined}
                        className={`flex items-center gap-2 rounded-md px-2 py-1.5 text-xs font-medium transition-colors ${
                          subActive
                            ? "bg-[var(--surface-2)] font-semibold text-[var(--ink)]"
                            : "text-[var(--muted)] hover:bg-[var(--surface-2)]/70 hover:text-[var(--ink)]"
                        }`}
                      >
                        <span
                          className={
                            subActive
                              ? "text-[var(--brand-ink)]"
                              : "text-[var(--muted)]"
                          }
                        >
                          {sub.icon}
                        </span>
                        <span className="truncate">{sub.label}</span>
                      </a>
                    );
                  })}
                </div>
              )}
            </div>
          )}
        </nav>

        {/* Sidebar Footer: Global Active Tasks Live Indicator */}
        {activeTasks.length > 0 && (
          <div className="shrink-0 border-t border-[var(--line)] p-2.5">
            <button
              type="button"
              data-active-tasks-trigger="sidebar"
              aria-haspopup="dialog"
              aria-expanded={activePopoverOpen}
              aria-label={t("进行中的任务（{0}）", activeTasks.length)}
              onClick={(e) => {
                activePopoverTriggerRef.current = e.currentTarget;
                activePopoverSkipFocusRef.current = false;
                setActivePopoverOpen((prev) => !prev);
              }}
              title={
                sidebarCollapsed
                  ? t("{0} 个任务进行中 ({1}%)", activeTasks.length, aggregateActiveProgress)
                  : undefined
              }
              className={`w-full rounded-xl border border-[var(--brand-line)] bg-[var(--brand-soft)] text-left transition-colors hover:bg-[var(--brand-soft)]/85 ${
                sidebarCollapsed
                  ? "flex h-10 items-center justify-center p-0"
                  : "p-2.5"
              }`}
            >
              {sidebarCollapsed ? (
                <div className="relative flex items-center justify-center">
                  <span
                    aria-hidden="true"
                    className="status-pulse h-2.5 w-2.5 rounded-full bg-[var(--brand)] text-[var(--brand)]"
                  />
                  <span className="ml-1.5 text-xs font-semibold tabular-nums text-[var(--brand-ink)]">
                    {activeTasks.length}
                  </span>
                </div>
              ) : (
                <div className="space-y-1.5">
                  <div className="flex items-center justify-between gap-2">
                    <span className="inline-flex min-w-0 items-center gap-2 text-xs font-semibold text-[var(--brand-ink)]">
                      <span
                        aria-hidden="true"
                        className="status-pulse h-2 w-2 shrink-0 rounded-full bg-[var(--brand)] text-[var(--brand)]"
                      />
                      <span className="truncate">
                        {t("{0} 个任务进行中", activeTasks.length)}
                      </span>
                    </span>
                    <span className="shrink-0 font-mono text-[11px] font-semibold tabular-nums text-[var(--brand-ink)]">
                      {aggregateActiveProgress}%
                    </span>
                  </div>
                  <div className="h-1 w-full overflow-hidden rounded-full bg-[var(--surface)]/70">
                    <div
                      className="tide-progress-bar h-full rounded-full"
                      style={{ width: `${Math.max(6, aggregateActiveProgress)}%` }}
                    />
                  </div>
                  <div className="truncate text-[11px] text-[var(--ink-2)]">
                    {taskDisplayTitle(activeTasks[0])}
                  </div>
                </div>
              )}
            </button>
          </div>
        )}
      </aside>

      {/* Right Shell Column: Compact Top Context Bar + Content Canvas */}
      <div className="flex min-w-0 flex-1 flex-col">
        <header className="nav-glass sticky top-0 z-30 border-b border-[var(--line)]">
          <div className="mx-auto flex h-[52px] w-full max-w-[1440px] items-center justify-between gap-1.5 px-3 sm:gap-3 sm:px-6">
            {/* Header Left: Mobile Menu + Brand / Desktop Page Context & Admin Return */}
            <div className="flex min-w-0 items-center gap-1.5 sm:gap-2">
              <button
                type="button"
                aria-label={t("打开导航菜单")}
                onClick={() => setMobileMenuOpen(true)}
                className="btn-ghost inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-lg text-[var(--muted)] hover:text-[var(--ink)] md:hidden"
              >
                <Menu aria-hidden="true" className="h-4.5 w-4.5" />
              </button>

              {/* Mobile brand lockup */}
              <a
                href="#home"
                aria-label="Shione"
                className="flex shrink-0 items-center gap-2 rounded-lg py-1 pr-0.5 transition-opacity hover:opacity-85 md:hidden"
              >
                <img
                  src="/assets/mark.svg"
                  alt=""
                  width={22}
                  height={22}
                  className="h-5.5 w-5.5 shrink-0 rounded-md"
                />
                <span
                  className={`text-sm font-semibold tracking-tight text-[var(--ink)] ${
                    isAdminMode ? "hidden" : "hidden min-[400px]:inline"
                  }`}
                >
                  Shione
                </span>
              </a>

              {/* Admin Return to Test Link (always accessible in Admin mode for desktop & browser.cjs) */}
              {isAdminMode ? (
                <div className="flex min-w-0 items-center gap-2">
                  <a
                    href="#home"
                    title={t("返回测速")}
                    className="btn-ghost inline-flex shrink-0 items-center gap-1.5 rounded-lg px-2 py-1.5 text-xs font-medium text-[var(--ink-2)] hover:text-[var(--ink)]"
                  >
                    <ArrowLeft aria-hidden="true" className="h-3.5 w-3.5 shrink-0" />
                    <span className="max-sm:sr-only">{t("返回测速")}</span>
                  </a>
                  <span
                    aria-hidden="true"
                    className="hidden h-4 w-px bg-[var(--line-strong)] md:block"
                  />
                  <div className="hidden min-w-0 items-center gap-1.5 text-sm md:flex">
                    <span className="truncate font-semibold tracking-tight text-[var(--ink)]">
                      {contextHeading}
                    </span>
                    {adminModuleLabel && (
                      <>
                        <ChevronRight
                          aria-hidden="true"
                          className="h-3.5 w-3.5 shrink-0 text-[var(--muted)]"
                        />
                        <span className="truncate text-xs font-medium text-[var(--muted)]">
                          {adminModuleLabel}
                        </span>
                      </>
                    )}
                    {activeGroupObj && (
                      <Badge tone="brand" className="ml-1 max-w-[160px] truncate">
                        {activeGroupObj.name}
                      </Badge>
                    )}
                  </div>
                </div>
              ) : (
                <div className="hidden min-w-0 items-center gap-2 md:flex">
                  <span className="truncate text-sm font-semibold tracking-tight text-[var(--ink)]">
                    {contextHeading}
                  </span>
                  {activeGroupObj && (
                    <Badge tone="brand" className="max-w-[160px] truncate">
                      {activeGroupObj.name}
                    </Badge>
                  )}
                </div>
              )}
            </div>

            {/* Header Right: Active Tasks (Mobile) + Workspace Switcher (Mobile/Collapsed) + Command Palette + Utilities */}
            <div className="flex min-w-0 items-center gap-1 sm:gap-1.5">
              {/* Mobile Active Tasks Capsule */}
              {activeTasks.length > 0 && (
                <button
                  type="button"
                  data-active-tasks-trigger="topbar"
                  aria-haspopup="dialog"
                  aria-expanded={activePopoverOpen}
                  aria-label={t("进行中的任务（{0}）", activeTasks.length)}
                  onClick={(e) => {
                    activePopoverTriggerRef.current = e.currentTarget;
                    activePopoverSkipFocusRef.current = false;
                    setActivePopoverOpen((prev) => !prev);
                  }}
                  className="inline-flex h-8 shrink-0 items-center gap-1.5 rounded-lg border border-[var(--brand-line)] bg-[var(--brand-soft)] px-2 text-xs font-semibold tabular-nums text-[var(--brand-ink)] transition-colors hover:bg-[var(--brand-soft)]/80 md:hidden"
                >
                  <span
                    aria-hidden="true"
                    className="status-pulse h-2 w-2 rounded-full bg-[var(--brand)] text-[var(--brand)]"
                  />
                  <span>{activeTasks.length}</span>
                  <span className="hidden min-[420px]:inline text-[11px] opacity-85">
                    {aggregateActiveProgress}%
                  </span>
                </button>
              )}

              {/* Workspace Switcher on mobile or when desktop sidebar is collapsed */}
              {groups.length > 0 && (
                <div
                  className={`mr-0.5 min-w-0 ${
                    sidebarCollapsed ? "block" : "md:hidden"
                  }`}
                >
                  <Select
                    ariaLabel={t("资源空间")}
                    value={activeGroup}
                    onChange={setActiveGroup}
                    options={workspaceOptions}
                    align="right"
                    minMenuWidth={212}
                    className={`min-w-[64px] max-w-[96px] rounded-lg px-2 py-1 text-xs font-medium min-[380px]:max-w-[132px] min-[440px]:max-w-[164px] sm:max-w-[118px] md:max-w-[188px] ${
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
                  {t("搜索命令、订阅或任务…")}
                </span>
                <kbd className="kbd-chip hidden sm:inline-flex">
                  {shortcutLabel}
                </kbd>
              </button>

              <button
                type="button"
                onClick={toggleLang}
                className="btn-ghost hidden h-8 shrink-0 items-center whitespace-nowrap rounded-lg px-2 text-xs font-medium text-[var(--muted)] hover:text-[var(--ink)] sm:inline-flex"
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
                className="btn-ghost hidden h-8 w-8 shrink-0 items-center justify-center rounded-lg text-[var(--muted)] hover:text-[var(--ink)] sm:inline-flex"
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
                className="btn-ghost hidden h-8 w-8 shrink-0 items-center justify-center rounded-lg text-[var(--muted)] hover:text-[var(--bad)] sm:inline-flex"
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
      </div>

      {/* Active Tasks Quick-View Popover */}
      {activePopoverOpen && activeTasks.length > 0 && (
        <div
          ref={activePopoverRef}
          role="dialog"
          aria-label={t("活跃任务速览")}
          tabIndex={-1}
          className={`panel-elevated diag-popover fixed z-50 w-[min(340px,calc(100vw-1.5rem))] overflow-hidden rounded-xl focus:outline-none ${
            sidebarCollapsed
              ? "right-3 top-[58px] md:bottom-4 md:left-[76px] md:right-auto md:top-auto"
              : "right-3 top-[58px] md:bottom-4 md:left-[248px] md:right-auto md:top-auto"
          }`}
        >
          <div className="flex items-center justify-between gap-2 border-b border-[var(--line)] px-3.5 py-2.5">
            <div className="flex items-center gap-2">
              <Activity className="h-3.5 w-3.5 text-[var(--brand-ink)]" />
              <span className="text-xs font-semibold text-[var(--ink)]">
                {t("进行中的任务")}
              </span>
              <Badge tone="brand" dot pulse>
                {activeTasks.length}
              </Badge>
            </div>
            <button
              type="button"
              aria-label={t("关闭窗口")}
              onClick={() => {
                activePopoverSkipFocusRef.current = false;
                setActivePopoverOpen(false);
              }}
              className="rounded-md p-1 text-[var(--muted)] transition-colors hover:bg-[var(--surface-2)] hover:text-[var(--ink)]"
            >
              <X className="h-3.5 w-3.5" />
            </button>
          </div>
          <div className="max-h-72 divide-y divide-[var(--line)] overflow-y-auto">
            {activeTasks.map((task) => {
              const pct = taskPercent(task);
              const nodesTotal = task.progress?.nodes_total || 0;
              const nodesDone = task.progress?.nodes_done || 0;
              return (
                <button
                  key={task.task_id}
                  type="button"
                  onClick={() => {
                    activePopoverSkipFocusRef.current = true;
                    setActivePopoverOpen(false);
                    navigateTo(`task/${encodeURIComponent(task.task_id)}`);
                  }}
                  className="flex w-full flex-col gap-1.5 px-3.5 py-2.5 text-left transition-colors hover:bg-[var(--surface-2)]/70"
                >
                  <div className="flex items-center justify-between gap-2">
                    <span className="min-w-0 truncate text-xs font-semibold text-[var(--ink)]">
                      {taskDisplayTitle(task)}
                    </span>
                    <div className="flex shrink-0 items-center gap-1.5">
                      <Badge tone={statusTone(task.state)}>
                        {statusLabel(task.state)}
                      </Badge>
                      <ArrowUpRight className="h-3.5 w-3.5 text-[var(--muted)]" />
                    </div>
                  </div>
                  <div className="h-1.5 w-full overflow-hidden rounded-full bg-[var(--surface-2)]">
                    <div
                      className="tide-progress-bar h-full rounded-full"
                      style={{ width: `${Math.max(4, pct)}%` }}
                    />
                  </div>
                  <div className="flex items-center justify-between gap-2 text-[11px] tabular-nums text-[var(--muted)]">
                    <span>
                      {nodesTotal > 0
                        ? t("节点 {0}/{1}", nodesDone, nodesTotal)
                        : task.queue_position
                          ? t("排队第 {0} 位", task.queue_position)
                          : t("准备中")}
                    </span>
                    <span>
                      {pct}% ·{" "}
                      {formatElapsed(task.progress?.started_at || task.created_at)}
                    </span>
                  </div>
                </button>
              );
            })}
          </div>
        </div>
      )}

      {/* Mobile Navigation Drawer for full module access */}
      <Drawer
        open={mobileMenuOpen}
        onClose={() => setMobileMenuOpen(false)}
        side="left"
        size="md"
        title={
          <span className="flex items-center gap-2">
            <img
              src="/assets/mark.svg"
              alt=""
              width={22}
              height={22}
              className="h-5.5 w-5.5 rounded-md"
            />
            <span>Shione</span>
          </span>
        }
        subtitle={
          activeGroupObj ? activeGroupObj.name : t("个人空间")
        }
        footer={
          <div className="flex w-full flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-1.5">
              <button
                type="button"
                onClick={toggleLang}
                className="btn-secondary inline-flex h-8 items-center gap-1.5 rounded-lg px-2.5 text-xs font-medium"
              >
                <Globe aria-hidden="true" className="h-3.5 w-3.5" />
                <span>{lang === "en" ? "中文" : "EN"}</span>
              </button>
              <button
                type="button"
                onClick={toggleTheme}
                aria-label={
                  theme === "dark" ? t("切换到浅色") : t("切换到深色")
                }
                className="btn-secondary inline-flex h-8 items-center gap-1.5 rounded-lg px-2.5 text-xs font-medium"
              >
                {theme === "dark" ? (
                  <Sun aria-hidden="true" className="h-3.5 w-3.5" />
                ) : (
                  <Moon aria-hidden="true" className="h-3.5 w-3.5" />
                )}
                <span>
                  {theme === "dark" ? t("切换到浅色") : t("切换到深色")}
                </span>
              </button>
            </div>
            <button
              type="button"
              onClick={() => {
                setMobileMenuOpen(false);
                void logout();
              }}
              className="btn-ghost inline-flex h-8 items-center gap-1.5 rounded-lg px-2.5 text-xs font-medium text-[var(--bad)] hover:bg-[var(--bad-soft)]"
            >
              <LogOut aria-hidden="true" className="h-3.5 w-3.5" />
              <span>{t("退出登录")}</span>
            </button>
          </div>
        }
      >
        <div className="space-y-4">
          {groups.length > 0 && (
            <div className="space-y-1.5">
              <div className="text-xs font-medium text-[var(--muted)]">
                {t("资源空间")}
              </div>
              <Select
                ariaLabel={t("资源空间")}
                value={activeGroup}
                onChange={(next) => {
                  setMobileMenuOpen(false);
                  void setActiveGroup(next);
                }}
                options={workspaceOptions}
              />
            </div>
          )}

          <div className="space-y-1">
            {dailyNavItems.map((item) => {
              const active = route.page === item.id;
              return (
                <a
                  key={item.id}
                  href={item.href}
                  onClick={() => setMobileMenuOpen(false)}
                  className={`flex items-center gap-3 rounded-lg px-3 py-2.5 text-sm font-medium transition-colors ${
                    active
                      ? "bg-[var(--brand-soft)] font-semibold text-[var(--brand-ink)]"
                      : "text-[var(--ink-2)] hover:bg-[var(--surface-2)] hover:text-[var(--ink)]"
                  }`}
                >
                  {item.icon}
                  <span>{item.label}</span>
                </a>
              );
            })}
            {showAdmin && (
              <>
                <div className="my-2 border-t border-[var(--line)]" />
                <a
                  href={adminNavItem.href}
                  onClick={() => setMobileMenuOpen(false)}
                  className={`flex items-center gap-3 rounded-lg px-3 py-2.5 text-sm font-medium transition-colors ${
                    route.page === "admin"
                      ? "bg-[var(--brand-soft)] font-semibold text-[var(--brand-ink)]"
                      : "text-[var(--ink-2)] hover:bg-[var(--surface-2)] hover:text-[var(--ink)]"
                  }`}
                >
                  {adminNavItem.icon}
                  <span>
                    {activeGroup ? t("群空间管理") : t("管理控制台")}
                  </span>
                </a>
              </>
            )}
          </div>
        </div>
      </Drawer>

      {/* Mobile Bottom Navigation Dock */}
      <nav
        aria-label={t("移动导航")}
        className="safe-bottom fixed inset-x-0 bottom-0 z-40 flex border-t border-[var(--line)] bg-[var(--surface)]/95 px-1.5 backdrop-blur-md md:hidden"
      >
        {mobileDockItems.map((item) => {
          const active = route.page === item.id;
          return (
            <a
              key={item.id}
              href={item.href}
              aria-current={active ? "page" : undefined}
              className={`relative flex min-h-[54px] min-w-0 flex-1 flex-col items-center justify-center gap-0.5 rounded-lg py-1.5 text-[11px] font-medium transition-colors focus:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-[var(--brand)] ${
                active
                  ? "font-semibold text-[var(--brand-ink)]"
                  : "text-[var(--muted)]"
              }`}
            >
              <span
                className={`flex h-6 w-9 items-center justify-center rounded-full transition-colors ${
                  active ? "bg-[var(--brand-soft)] text-[var(--brand-ink)]" : ""
                }`}
              >
                {item.icon}
              </span>
              <span className="max-w-full truncate px-0.5">{item.label}</span>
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
