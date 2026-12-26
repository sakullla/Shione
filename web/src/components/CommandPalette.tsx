import React, { useEffect, useId, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import {
  Activity,
  Bookmark,
  CalendarClock,
  Check,
  FileSearch,
  FileText,
  Globe,
  History,
  Layers,
  LayoutDashboard,
  LogOut,
  Moon,
  Plug,
  Search,
  Server,
  Shield,
  SlidersHorizontal,
  Sun,
  Target,
  User,
  Users,
  X,
  Zap,
} from "lucide-react";
import { t } from "@/i18n";
import { useApp } from "@/context/AppContext";
import { Badge, useOverlayLayer } from "@/components/ui";
import { api } from "@/lib/api";
import {
  formatRelativeTime,
  statusLabel,
  statusTone,
  type Tone,
} from "@/lib/format";
import { navigateTo } from "@/lib/router";
import type {
  Subscription,
  SubscriptionListResponse,
  TaskListResponse,
  TaskStatus,
} from "@/types/api";

interface CommandItem {
  id: string;
  group: "navigation" | "subscriptions" | "tasks" | "workspace" | "action";
  label: string;
  description?: string;
  meta?: string;
  keywords: string;
  icon: React.ReactNode;
  active?: boolean;
  badgeText?: string;
  badgeTone?: Tone | "brand";
  tone?: "default" | "danger";
  run: () => void;
}

export interface CommandPaletteProps {
  open: boolean;
  onClose: () => void;
}

export function CommandPalette({ open, onClose }: CommandPaletteProps) {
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
  } = useApp();

  const listboxId = useId();
  const [query, setQuery] = useState("");
  const [activeIndex, setActiveIndex] = useState(0);
  const [subscriptions, setSubscriptions] = useState<Subscription[]>([]);
  const [recentTasks, setRecentTasks] = useState<TaskStatus[]>([]);
  const dialogRef = useRef<HTMLDivElement | null>(null);
  const inputRef = useRef<HTMLInputElement | null>(null);
  const itemRefs = useRef<Array<HTMLButtonElement | null>>([]);
  const skipRestoreFocusRef = useRef(false);

  useOverlayLayer({
    open,
    onClose,
    containerRef: dialogRef,
    skipRestoreFocusRef,
  });

  // Lazily fetch saved subscriptions and recent tasks when palette opens
  useEffect(() => {
    if (!open || !account) return;
    const ctrl = new AbortController();
    const subPath = activeGroup
      ? `/v1/subscriptions?group_id=${encodeURIComponent(activeGroup)}`
      : "/v1/subscriptions";
    const taskQs = new URLSearchParams({ limit: "8" });
    if (activeGroup) taskQs.set("group_id", activeGroup);
    const taskPath = `/v1/tasks?${taskQs.toString()}`;

    void Promise.allSettled([
      api<SubscriptionListResponse>(subPath, { signal: ctrl.signal }),
      api<TaskListResponse>(taskPath, { signal: ctrl.signal }),
    ]).then(([subRes, taskRes]) => {
      if (ctrl.signal.aborted) return;
      if (subRes.status === "fulfilled" && Array.isArray(subRes.value?.subscriptions)) {
        setSubscriptions(subRes.value.subscriptions.slice(0, 20));
      } else {
        setSubscriptions([]);
      }
      if (taskRes.status === "fulfilled" && Array.isArray(taskRes.value?.tasks)) {
        setRecentTasks(taskRes.value.tasks.slice(0, 8));
      } else {
        setRecentTasks([]);
      }
    });

    return () => ctrl.abort();
  }, [open, account, activeGroup]);

  const showAdmin = activeGroup
    ? canManageGroup
    : account?.role === "admin";

  const allItems = useMemo<CommandItem[]>(() => {
    const list: CommandItem[] = [
      {
        id: "nav-home",
        group: "navigation",
        label: t("测速工作台"),
        description: t("解析订阅、筛选节点并发起检测"),
        keywords: "home test workbench speed proxy 测速 工作台 新建测试",
        icon: <Zap className="h-4 w-4" />,
        run: () => navigateTo("home"),
      },
      {
        id: "nav-subscriptions",
        group: "navigation",
        label: t("订阅库"),
        description: t("管理常用订阅源、流量概览与一键开测"),
        keywords: "subscriptions library subs sources 订阅 订阅库 收藏 流量",
        icon: <Layers className="h-4 w-4" />,
        run: () => navigateTo("subscriptions"),
      },
      {
        id: "nav-history",
        group: "navigation",
        label: t("历史与趋势"),
        description: t("查看过往检测任务、报告与订阅趋势"),
        keywords: "history tasks reports records trends 历史 记录 任务 报告 趋势",
        icon: <History className="h-4 w-4" />,
        run: () => navigateTo("history"),
      },
      {
        id: "nav-schedules",
        group: "navigation",
        label: t("定时巡检"),
        description: t("配置周期自动测速计划、Cron 触发与异常告警"),
        keywords: "schedules cron monitor alerts 定时 巡检 计划 告警 监控",
        icon: <CalendarClock className="h-4 w-4" />,
        run: () => navigateTo("schedules"),
      },
      {
        id: "nav-account",
        group: "navigation",
        label: t("账号设置"),
        description: t("管理个人资料与安全凭据"),
        keywords: "account profile password telegram 账号 资料 设置",
        icon: <User className="h-4 w-4" />,
        run: () => navigateTo("account/profile"),
      },
      {
        id: "nav-usage",
        group: "navigation",
        label: t("资源用量"),
        description: t("查看本月任务次数与流量配额"),
        keywords: "usage quota traffic bandwidth 用量 额度 配额 流量",
        icon: <Activity className="h-4 w-4" />,
        run: () => navigateTo("account/usage"),
      },
      {
        id: "nav-rules",
        group: "navigation",
        label: t("默认配置与常用预设"),
        description: t("管理个人默认测试项、默认测速后端与常用预设"),
        keywords: "rules presets defaults templates 规则 方案 预设 默认配置",
        icon: <Bookmark className="h-4 w-4" />,
        run: () => navigateTo("account/rules"),
      },
    ];

    if (showAdmin && activeGroup) {
      list.push({
        id: "nav-group-admin",
        group: "navigation",
        label: t("群空间管理"),
        description: t("配置群内可用测速后端、默认测试项与成员策略"),
        keywords: "group admin policy 群 空间 策略 管理",
        icon: <SlidersHorizontal className="h-4 w-4" />,
        run: () => navigateTo("admin"),
      });
    } else if (showAdmin) {
      list.push(
        {
          id: "nav-admin-overview",
          group: "navigation",
          label: t("管理控制台 · 总览"),
          description: t("查看实例状态与运行健康"),
          keywords: "admin overview dashboard 管理 控制台 总览",
          icon: <LayoutDashboard className="h-4 w-4" />,
          run: () => navigateTo("admin/overview"),
        },
        {
          id: "nav-admin-backends",
          group: "navigation",
          label: t("管理控制台 · 测速后端"),
          description: t("管理 Agent、远程与 Koipy 测速后端"),
          keywords: "admin backends nodes agent koipy 测速后端 执行节点 后端",
          icon: <Server className="h-4 w-4" />,
          run: () => navigateTo("admin/backends"),
        },
        {
          id: "nav-admin-testing",
          group: "navigation",
          label: t("管理控制台 · 检测能力"),
          description: t("配置测速目标、解锁探测与扩展脚本"),
          keywords: "admin testing targets probes scripts 检测 目标 探测 脚本",
          icon: <Target className="h-4 w-4" />,
          run: () => navigateTo("admin/testing"),
        },
        {
          id: "nav-admin-integrations",
          group: "navigation",
          label: t("管理控制台 · 集成与接入"),
          description: t("配置 Telegram Bot、Webhook 告警、Sub-Store 与兼容入口"),
          keywords: "admin integrations telegram webhook substore compat 集成 机器人 通知",
          icon: <Plug className="h-4 w-4" />,
          run: () => navigateTo("admin/integrations"),
        },
        {
          id: "nav-admin-members",
          group: "navigation",
          label: t("管理控制台 · 成员与系统"),
          description: t("管理账号、群组配额与默认报告外观"),
          keywords: "admin members accounts groups 成员 账号 群组 系统",
          icon: <Users className="h-4 w-4" />,
          run: () => navigateTo("admin/members"),
        },
        {
          id: "nav-admin-retention",
          group: "navigation",
          label: t("留存策略"),
          description: t("配置任务与报告保留周期"),
          keywords: "admin retention cleanup zero 留存 清理 零存留",
          icon: <Shield className="h-4 w-4" />,
          run: () => navigateTo("admin/members/retention"),
        },
        {
          id: "nav-admin-audit",
          group: "navigation",
          label: t("审计日志"),
          description: t("检索管理变更与关键操作记录"),
          keywords: "admin audit logs 审计 日志 记录",
          icon: <FileSearch className="h-4 w-4" />,
          run: () => navigateTo("admin/members/audit"),
        }
      );
    }

    // Dynamic saved subscriptions section
    for (const sub of subscriptions) {
      const tagsText = Array.isArray(sub.tags) && sub.tags.length > 0
        ? sub.tags.join(" · ")
        : "";
      const descParts = [sub.source_preview, tagsText].filter(Boolean);
      const passRate =
        sub.last_summary && sub.last_summary.nodes_total > 0
          ? `${Math.round(sub.last_summary.pass_rate)}%`
          : undefined;
      list.push({
        id: `sub-${sub.id}`,
        group: "subscriptions",
        label: sub.name,
        description: descParts.join(" · ") || sub.note || t("已保存订阅源"),
        keywords: `subscription sub 订阅 ${sub.name} ${sub.source_preview} ${tagsText} ${sub.note || ""}`,
        icon: <Layers className="h-4 w-4" />,
        badgeText: passRate,
        badgeTone:
          sub.last_summary && sub.last_summary.nodes_total > 0
            ? sub.last_summary.pass_rate >= 80
              ? "ok"
              : sub.last_summary.pass_rate >= 40
                ? "warn"
                : "bad"
            : undefined,
        run: () => navigateTo(`subscriptions/${encodeURIComponent(sub.id)}`),
      });
    }

    // Dynamic recent tasks section
    for (const task of recentTasks) {
      const title =
        task.title?.trim() ||
        task.source_label?.trim() ||
        (task.report_number ? `#${task.report_number}` : task.task_id.slice(0, 12));
      const relTime = formatRelativeTime(task.created_at);
      const nodesInfo =
        task.progress?.nodes_total
          ? t("{0} 节点", task.progress.nodes_total)
          : "";
      const descParts = [
        task.report_number ? `#${task.report_number}` : "",
        nodesInfo,
        relTime,
      ].filter(Boolean);
      list.push({
        id: `task-${task.task_id}`,
        group: "tasks",
        label: title,
        description: descParts.join(" · "),
        meta: relTime || undefined,
        keywords: `task report 任务 报告 ${title} ${task.task_id} ${task.report_number || ""} ${task.source_label || ""}`,
        icon: <FileText className="h-4 w-4" />,
        badgeText: statusLabel(task.state),
        badgeTone: statusTone(task.state),
        run: () => navigateTo(`task/${encodeURIComponent(task.task_id)}`),
      });
    }

    if (groups.length > 0) {
      list.push({
        id: "ws-personal",
        group: "workspace",
        label: t("个人空间"),
        description: t("切换到个人资源空间"),
        keywords: "workspace personal space 个人 空间 切换",
        icon: <User className="h-4 w-4" />,
        active: !activeGroup,
        run: () => {
          void setActiveGroup("");
        },
      });
      for (const g of groups) {
        list.push({
          id: `ws-${g.id}`,
          group: "workspace",
          label: g.name,
          description: t("群共享空间"),
          keywords: `workspace group space 群 空间 ${g.name} ${g.id}`,
          icon: <Users className="h-4 w-4" />,
          active: activeGroup === g.id,
          run: () => {
            void setActiveGroup(g.id);
          },
        });
      }
    }

    list.push({
      id: "act-theme",
      group: "action",
      label: theme === "dark" ? t("切换到浅色") : t("切换到深色"),
      description: t("切换明暗主题外观"),
      keywords: "theme dark light appearance 主题 浅色 深色 暗色 外观",
      icon:
        theme === "dark" ? (
          <Sun className="h-4 w-4" />
        ) : (
          <Moon className="h-4 w-4" />
        ),
      run: () => toggleTheme(),
    });

    list.push({
      id: "act-lang",
      group: "action",
      label: lang === "en" ? t("切换为简体中文") : t("切换为英文"),
      description:
        lang === "en"
          ? "Switch interface to Chinese"
          : "Switch interface to English",
      keywords: "language lang english chinese zh en 语言 中文 英文",
      icon: <Globe className="h-4 w-4" />,
      run: () => toggleLang(),
    });

    list.push({
      id: "act-logout",
      group: "action",
      label: t("退出登录"),
      description: t("结束当前会话并返回登录页"),
      keywords: "logout signout exit 退出 登录 注销",
      icon: <LogOut className="h-4 w-4" />,
      tone: "danger",
      run: () => {
        void logout();
      },
    });

    return list;
  }, [
    showAdmin,
    activeGroup,
    groups,
    subscriptions,
    recentTasks,
    theme,
    lang,
    setActiveGroup,
    toggleTheme,
    toggleLang,
    logout,
  ]);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) {
      // Keep default unfiltered list crisp: cap dynamic items to 4 subscriptions + 4 tasks
      let subShown = 0;
      let taskShown = 0;
      return allItems.filter((item) => {
        if (item.group === "subscriptions") {
          subShown += 1;
          return subShown <= 4;
        }
        if (item.group === "tasks") {
          taskShown += 1;
          return taskShown <= 4;
        }
        return true;
      });
    }
    const tokens = q.split(/\s+/).filter(Boolean);
    return allItems.filter((item) => {
      const hay =
        `${item.label} ${item.description || ""} ${item.keywords}`.toLowerCase();
      return tokens.every((tok) => hay.includes(tok));
    });
  }, [allItems, query]);

  const sections = useMemo(() => {
    const defs: { key: CommandItem["group"]; title: string }[] = [
      { key: "navigation", title: t("页面导航") },
      { key: "subscriptions", title: t("常用订阅源") },
      { key: "tasks", title: t("最近任务") },
      { key: "workspace", title: t("资源空间") },
      { key: "action", title: t("快捷操作") },
    ];
    let cursor = 0;
    return defs
      .map((def) => {
        const items = filtered
          .filter((item) => item.group === def.key)
          .map((item) => ({ item, index: cursor++ }));
        return { ...def, items };
      })
      .filter((sec) => sec.items.length > 0);
  }, [filtered]);

  const flatItems = useMemo(
    () => sections.flatMap((sec) => sec.items.map((x) => x.item)),
    [sections]
  );

  useEffect(() => {
    if (!open) return;
    skipRestoreFocusRef.current = false;
    setQuery("");
    setActiveIndex(0);
    const raf = window.requestAnimationFrame(() => {
      inputRef.current?.focus();
    });
    return () => {
      window.cancelAnimationFrame(raf);
    };
  }, [open]);

  useEffect(() => {
    setActiveIndex((prev) => {
      if (flatItems.length === 0) return -1;
      return prev >= 0 && prev < flatItems.length ? prev : 0;
    });
  }, [flatItems.length]);

  useEffect(() => {
    if (!open || activeIndex < 0) return;
    itemRefs.current[activeIndex]?.scrollIntoView({ block: "nearest" });
  }, [open, activeIndex]);

  const isSearching = query.trim().length > 0;

  if (!open || typeof document === "undefined") return null;

  const activeOptionId =
    activeIndex >= 0 && flatItems[activeIndex]
      ? `${listboxId}-opt-${flatItems[activeIndex].id}`
      : undefined;

  const execute = (item: CommandItem) => {
    if (
      item.group === "navigation" ||
      item.group === "subscriptions" ||
      item.group === "tasks" ||
      item.id === "act-logout"
    ) {
      skipRestoreFocusRef.current = true;
    }
    onClose();
    item.run();
  };

  const handleInputKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (flatItems.length === 0) return;
    if (e.key === "ArrowDown") {
      e.preventDefault();
      setActiveIndex((prev) => (prev + 1) % flatItems.length);
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      setActiveIndex(
        (prev) => (prev - 1 + flatItems.length) % flatItems.length
      );
    } else if (e.key === "Enter" && !e.nativeEvent.isComposing) {
      e.preventDefault();
      const target = flatItems[activeIndex];
      if (target) execute(target);
    }
  };

  return createPortal(
    <div
      className="overlay-backdrop backdrop-enter fixed inset-0 z-[85] flex items-start justify-center px-3 pt-[10vh] backdrop-blur-sm sm:px-4 sm:pt-[12vh]"
      onClick={onClose}
    >
      <div
        ref={dialogRef}
        role="dialog"
        aria-modal="true"
        aria-label={t("命令面板")}
        tabIndex={-1}
        className="panel-elevated palette-enter flex max-h-[72vh] w-full max-w-lg flex-col overflow-hidden rounded-xl focus:outline-none"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex items-center gap-2.5 border-b border-[var(--line)] px-4 py-3">
          <Search
            aria-hidden="true"
            className="h-4 w-4 shrink-0 text-[var(--muted)]"
          />
          <input
            ref={inputRef}
            type="text"
            role="combobox"
            aria-expanded={true}
            aria-autocomplete="list"
            aria-controls={listboxId}
            aria-activedescendant={activeOptionId}
            value={query}
            onChange={(e) => {
              setQuery(e.target.value);
              setActiveIndex(0);
            }}
            onKeyDown={handleInputKeyDown}
            placeholder={t("跳转页面、搜索订阅源、最近任务或切换空间…")}
            aria-label={t("搜索命令")}
            className="min-w-0 flex-1 bg-transparent text-sm text-[var(--ink)] placeholder:text-[var(--muted)] focus:outline-none focus-visible:outline-none focus:shadow-none"
          />
          {query && (
            <button
              type="button"
              aria-label={t("清空搜索")}
              onClick={() => {
                setQuery("");
                setActiveIndex(0);
                inputRef.current?.focus();
              }}
              className="shrink-0 rounded-md p-1 text-[var(--muted)] transition-colors hover:bg-[var(--surface-2)] hover:text-[var(--ink)]"
            >
              <X className="h-3.5 w-3.5" />
            </button>
          )}
          <kbd className="kbd-chip shrink-0">Esc</kbd>
        </div>

        <div
          id={listboxId}
          role="listbox"
          aria-label={t("命令面板")}
          className="flex-1 overflow-y-auto p-1.5"
        >
          {sections.length === 0 ? (
            <div className="px-4 py-12 text-center text-xs text-[var(--muted)]">
              {t("未找到匹配的页面、订阅或任务")}
            </div>
          ) : (
            <div className="space-y-2">
              {sections.map((section) => (
                <div
                  key={section.key}
                  role="group"
                  aria-labelledby={`${listboxId}-grp-${section.key}`}
                >
                  <div
                    id={`${listboxId}-grp-${section.key}`}
                    className="px-2.5 pb-1 pt-1 text-[11px] font-medium text-[var(--muted)]"
                  >
                    {section.title}
                  </div>
                  <div className="space-y-0.5">
                    {section.items.map(({ item, index }) => {
                      const isHighlighted = index === activeIndex;
                      const isDanger = item.tone === "danger";
                      return (
                        <button
                          key={item.id}
                          id={`${listboxId}-opt-${item.id}`}
                          ref={(el) => {
                            itemRefs.current[index] = el;
                          }}
                          type="button"
                          role="option"
                          aria-selected={isHighlighted}
                          tabIndex={-1}
                          onMouseEnter={() => setActiveIndex(index)}
                          onClick={() => execute(item)}
                          className={`flex w-full items-center gap-2.5 rounded-lg px-2.5 text-left transition-colors ${
                            isSearching ? "py-2" : "py-1.5"
                          } ${
                            isHighlighted
                              ? isDanger
                                ? "bg-[var(--bad-soft)] text-[var(--bad)]"
                                : "bg-[var(--brand-soft)] text-[var(--ink)]"
                              : isDanger
                                ? "text-[var(--bad)] hover:bg-[var(--bad-soft)]"
                                : "text-[var(--ink-2)] hover:bg-[var(--surface-2)] hover:text-[var(--ink)]"
                          }`}
                        >
                          <span
                            className={`flex h-5 w-5 shrink-0 items-center justify-center transition-colors ${
                              isHighlighted
                                ? isDanger
                                  ? "text-[var(--bad)]"
                                  : "text-[var(--brand-ink)]"
                                : "text-[var(--muted)]"
                            }`}
                          >
                            {item.icon}
                          </span>
                          <span className="min-w-0 flex-1">
                            <span className="block truncate text-[13px] font-medium">
                              {item.label}
                            </span>
                            {isSearching && item.description && (
                              <span className="block truncate text-[11px] text-[var(--muted)]">
                                {item.description}
                              </span>
                            )}
                          </span>
                          {!isSearching && item.meta && (
                            <span className="hidden shrink-0 text-[11px] tabular-nums text-[var(--muted)] sm:inline">
                              {item.meta}
                            </span>
                          )}
                          {item.badgeText && (
                            <Badge tone={item.badgeTone || "neutral"}>
                              {item.badgeText}
                            </Badge>
                          )}
                          {item.active && (
                            <span className="inline-flex shrink-0 items-center gap-1 rounded-md bg-[var(--brand-soft)] px-1.5 py-0.5 text-[11px] font-medium text-[var(--brand-ink)]">
                              <Check className="h-3 w-3" />
                              {t("当前")}
                            </span>
                          )}
                        </button>
                      );
                    })}
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>

        <div className="flex items-center justify-between gap-3 border-t border-[var(--line)] bg-[var(--surface-2)]/50 px-4 py-2 text-xs text-[var(--muted)]">
          <div className="flex items-center gap-3">
            <span className="inline-flex items-center gap-1">
              <kbd className="kbd-chip">↑</kbd>
              <kbd className="kbd-chip">↓</kbd>
              <span>{t("选择")}</span>
            </span>
            <span className="inline-flex items-center gap-1">
              <kbd className="kbd-chip">↵</kbd>
              <span>{t("执行")}</span>
            </span>
          </div>
          <span className="inline-flex items-center gap-1">
            <kbd className="kbd-chip">Esc</kbd>
            <span>{t("关闭")}</span>
          </span>
        </div>
      </div>
    </div>,
    document.body
  );
}
