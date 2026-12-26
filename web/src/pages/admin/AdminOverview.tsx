import React, { useState } from "react";
import {
  ArrowRight,
  CalendarClock,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  CircleAlert,
  Database,
  Globe,
  Radio,
  Server,
} from "lucide-react";
import { t } from "@/i18n";
import { retentionLabel } from "@/lib/format";
import { navigateTo } from "@/lib/router";
import { AlertBanner, Card } from "@/components/ui";
import type {
  AdminBackendDetail,
  NotificationSettingsView,
  SystemSettingsView,
} from "@/types/api";

function StatusDot({ tone }: { tone: "ok" | "warn" | "bad" | "info" | "neutral" }) {
  const cls =
    tone === "ok"
      ? "bg-[var(--ok)]"
      : tone === "warn"
        ? "bg-[var(--warn)]"
        : tone === "bad"
          ? "bg-[var(--bad)]"
          : tone === "info"
            ? "bg-[var(--info)]"
            : "bg-[var(--muted)]/50";
  return (
    <span
      aria-hidden="true"
      className={`inline-block h-1.5 w-1.5 shrink-0 rounded-full ${cls}`}
    />
  );
}

export function AdminOverview({
  settings,
  backends,
  notificationSettings,
  notificationSettingsError,
  onRetryNotifications,
}: {
  settings: SystemSettingsView;
  backends: AdminBackendDetail[];
  notificationSettings?: NotificationSettingsView | null;
  notificationSettingsError?: string;
  onRetryNotifications?: () => Promise<unknown>;
}) {
  const [checklistExpanded, setChecklistExpanded] = useState(false);

  const onlineCount = backends.filter((b) => b.state === "online").length;
  const offlineCount = backends.length - onlineCount;
  const hiddenCount = backends.filter((b) => b.hidden).length;

  const targetCount = settings.targets?.length || 0;
  const probeCount = settings.custom_probes?.length || 0;
  const enabledProbeCount =
    settings.custom_probes?.filter((p) => p.enabled).length || 0;
  const hasTargets =
    targetCount > 0 ||
    backends.some(
      (b) =>
        (b.targets || []).length > 0 ||
        b.kind === "remote" ||
        b.kind === "miaospeed"
    );

  const tgReady = Boolean(settings.runtime?.telegram_running);
  const geoList = settings.geo || [];
  const geoLoadedCount = geoList.filter((g) => Boolean(g.source)).length;
  const geoReady = geoList.length > 0 && geoLoadedCount === geoList.length;

  const retention = settings.retention;
  const storedTasks = retention?.stored_tasks ?? 0;
  const ephemeralTasks = retention?.ephemeral_tasks ?? 0;

  const schedStats = notificationSettings?.stats;
  const schedulesGlobalOn = notificationSettings?.schedules_enabled ?? true;
  const pausedSchedules = schedStats?.schedules_paused ?? 0;
  const webhookActive = Boolean(
    notificationSettings?.webhook_enabled && notificationSettings?.has_webhook_url
  );
  const tgNotifyActive = Boolean(
    notificationSettings?.telegram_enabled &&
      (schedStats?.telegram_bot_running || tgReady)
  );

  const checklist = [
    {
      id: "backends",
      ok: onlineCount > 0,
      title: t("至少 1 个在线测速后端"),
      desc:
        onlineCount > 0
          ? t("当前已有 {0}/{1} 个后端在线。", onlineCount, backends.length)
          : t("接入反向 Agent、Koipy 后端或启用本机执行器后即可运行测速。"),
      actionLabel: t("配置测速后端"),
      target: "admin/backends",
    },
    {
      id: "targets",
      ok: hasTargets,
      title: t("基础检测目标已就绪"),
      desc: hasTargets
        ? t("已配置 {0} 条全局共享检测目标。", targetCount)
        : t("尚未配置延迟、出口与流媒体检测目标，点击一键启用推荐预设。"),
      actionLabel: t("配置检测目标"),
      target: "admin/testing/targets",
    },
    {
      id: "telegram",
      ok: tgReady,
      title: t("Telegram Bot 接入"),
      desc: tgReady
        ? t(
            "Bot 运行中{0}。",
            settings.telegram?.username
              ? ` (@${settings.telegram.username})`
              : ""
          )
        : settings.runtime?.telegram_error
          ? settings.runtime.telegram_error
          : t("可选：填写 Bot Token 即可在 Telegram 私聊与群组直接发订阅测速。"),
      actionLabel: t("配置 Telegram"),
      target: "admin/integrations/telegram",
    },
    {
      id: "geo",
      ok: geoReady,
      title: t("地区与 ASN 数据库"),
      desc: geoReady
        ? t("Country 与 ASN 数据库均已加载。")
        : t("部分地理数据库未加载，入口/出口拓扑可能缺少地区或 ASN 信息。"),
      actionLabel: t("查看状态"),
      target: "admin/members/retention",
    },
  ];

  const completedSteps = checklist.filter((c) => c.ok).length;
  const allChecksPassed = completedSteps === checklist.length;
  const showChecklistRows = !allChecksPassed || checklistExpanded;

  const backendTone =
    backends.length === 0
      ? "warn"
      : onlineCount === backends.length
        ? "ok"
        : onlineCount > 0
          ? "info"
          : "bad";

  const integrationsSummary = [
    { label: "Telegram", active: tgReady || tgNotifyActive, tone: "ok" as const },
    { label: "Webhook", active: webhookActive, tone: "ok" as const },
    {
      label: "Koipy",
      active: Boolean(settings.runtime?.compat_running),
      tone: "ok" as const,
    },
    {
      label: "Sub-Store",
      active: Boolean(settings.substore?.base_url),
      tone: "info" as const,
    },
  ];

  return (
    <div className="space-y-4">
      {/* Unified System Health Summary Strip */}
      <Card noPadding>
        <div className="grid grid-cols-1 divide-y divide-[var(--line)] sm:grid-cols-2 sm:divide-y-0 lg:grid-cols-4 lg:divide-x">
          {/* 1. Backends */}
          <button
            type="button"
            onClick={() => navigateTo("admin/backends")}
            className="group flex flex-col justify-between px-4 py-3.5 text-left transition-colors hover:bg-[var(--surface-2)]/40 sm:border-b sm:border-r lg:border-b-0 lg:border-r-0"
          >
            <div className="flex items-center justify-between gap-2 text-xs text-[var(--muted)]">
              <span className="inline-flex items-center gap-1.5 font-medium">
                <Server className="h-3.5 w-3.5" />
                {t("测速后端")}
              </span>
              <ArrowRight className="h-3.5 w-3.5 opacity-0 transition-opacity group-hover:opacity-100" />
            </div>
            <div className="mt-2 flex items-baseline gap-2 tabular-nums">
              <StatusDot tone={backendTone} />
              <span className="text-xl font-semibold tracking-tight text-[var(--ink)]">
                {onlineCount}
                <span className="text-sm font-normal text-[var(--muted)]">
                  {" "}
                  / {backends.length}
                </span>
              </span>
            </div>
            <div className="mt-1 truncate text-[11.5px] text-[var(--muted)] tabular-nums">
              {hiddenCount > 0
                ? t("{0} 离线 · {1} 已隐藏", offlineCount, hiddenCount)
                : t("单次最多 {0} 个后端", settings.task?.max_backends || 1)}
            </div>
          </button>

          {/* 2. Testing Capabilities */}
          <button
            type="button"
            onClick={() => navigateTo("admin/testing/targets")}
            className="group flex flex-col justify-between px-4 py-3.5 text-left transition-colors hover:bg-[var(--surface-2)]/40 sm:border-b lg:border-b-0"
          >
            <div className="flex items-center justify-between gap-2 text-xs text-[var(--muted)]">
              <span className="inline-flex items-center gap-1.5 font-medium">
                <Globe className="h-3.5 w-3.5" />
                {t("检测能力")}
              </span>
              <ArrowRight className="h-3.5 w-3.5 opacity-0 transition-opacity group-hover:opacity-100" />
            </div>
            <div className="mt-2 flex items-baseline gap-2 tabular-nums">
              <StatusDot tone={hasTargets ? "ok" : "warn"} />
              <span className="text-xl font-semibold tracking-tight text-[var(--ink)]">
                {targetCount + enabledProbeCount}
              </span>
            </div>
            <div className="mt-1 truncate text-[11.5px] text-[var(--muted)] tabular-nums">
              {t("{0} 基础目标 · {1} 自定义探测", targetCount, probeCount)}
            </div>
          </button>

          {/* 3. Subscriptions & Schedules */}
          <button
            type="button"
            onClick={() => navigateTo("admin/integrations/notifications")}
            className="group flex flex-col justify-between px-4 py-3.5 text-left transition-colors hover:bg-[var(--surface-2)]/40 sm:border-r lg:border-r-0"
          >
            <div className="flex items-center justify-between gap-2 text-xs text-[var(--muted)]">
              <span className="inline-flex items-center gap-1.5 font-medium">
                <CalendarClock className="h-3.5 w-3.5" />
                {t("定时巡检")}
              </span>
              <ArrowRight className="h-3.5 w-3.5 opacity-0 transition-opacity group-hover:opacity-100" />
            </div>
            <div className="mt-2 flex items-baseline gap-2 tabular-nums">
              <StatusDot
                tone={
                  !schedulesGlobalOn
                    ? "warn"
                    : pausedSchedules > 0
                      ? "warn"
                      : "ok"
                }
              />
              <span className="text-xl font-semibold tracking-tight text-[var(--ink)]">
                {schedStats?.schedules_enabled ?? 0}
                <span className="text-sm font-normal text-[var(--muted)]">
                  {" "}
                  / {schedStats?.schedules_total ?? 0}
                </span>
              </span>
            </div>
            <div className="mt-1 truncate text-[11.5px] text-[var(--muted)] tabular-nums">
              {notificationSettings
                ? `${schedStats?.subscriptions_total ?? 0} ${t("订阅源")}${
                    pausedSchedules > 0
                      ? ` · ${pausedSchedules} ${t("熔断暂停计划")}`
                      : !schedulesGlobalOn
                        ? ` · ${t("全局巡检已暂停")}`
                        : ""
                  }`
                : t("通知与巡检治理")}
            </div>
          </button>

          {/* 4. Integrations */}
          <button
            type="button"
            onClick={() => navigateTo("admin/integrations/telegram")}
            className="group flex flex-col justify-between px-4 py-3.5 text-left transition-colors hover:bg-[var(--surface-2)]/40"
          >
            <div className="flex items-center justify-between gap-2 text-xs text-[var(--muted)]">
              <span className="inline-flex items-center gap-1.5 font-medium">
                <Radio className="h-3.5 w-3.5" />
                {t("运行集成")}
              </span>
              <ArrowRight className="h-3.5 w-3.5 opacity-0 transition-opacity group-hover:opacity-100" />
            </div>
            <div className="mt-2 grid grid-cols-2 gap-x-3 gap-y-1 text-xs">
              {integrationsSummary.map((item) => (
                <span
                  key={item.label}
                  className={`inline-flex items-center gap-1.5 truncate ${
                    item.active
                      ? "font-medium text-[var(--ink)]"
                      : "text-[var(--muted)]"
                  }`}
                >
                  <StatusDot tone={item.active ? item.tone : "neutral"} />
                  <span className="truncate">{item.label}</span>
                </span>
              ))}
            </div>
          </button>
        </div>

        {/* Concise 1-line Retention & Geo DB Status Footer */}
        <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 border-t border-[var(--line)] bg-[var(--surface-2)]/25 px-4 py-2.5 text-xs">
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[var(--muted)] tabular-nums">
            <span className="inline-flex items-center gap-1.5 text-[var(--ink-2)]">
              <Database className="h-3.5 w-3.5 text-[var(--muted)]" />
              <span>{t("记录留存")}：</span>
              <span className="font-medium text-[var(--ink)]">
                {retentionLabel(retention?.days ?? 7)}
              </span>
            </span>
            <span>·</span>
            <span>
              {storedTasks} {t("已落盘记录")}
              {ephemeralTasks > 0
                ? ` / ${ephemeralTasks} ${t("内存临时任务")}`
                : ""}
            </span>
            <span>·</span>
            <span className="inline-flex items-center gap-1.5">
              <StatusDot tone={geoReady ? "ok" : "warn"} />
              <span>
                {t("地区与 ASN 数据库")} {geoLoadedCount}/{geoList.length}
              </span>
            </span>
          </div>
          <button
            type="button"
            onClick={() => navigateTo("admin/members/retention")}
            className="inline-flex items-center gap-1 font-medium text-[var(--brand-ink)] transition-colors hover:underline"
          >
            {t("调整策略")}
            <ArrowRight className="h-3 w-3" />
          </button>
        </div>
      </Card>

      {/* Actionable Warnings Only */}
      {pausedSchedules > 0 && (
        <AlertBanner
          tone="warn"
          actions={
            <button
              type="button"
              onClick={() => navigateTo("schedules")}
              className="btn-secondary rounded-lg px-3 py-1.5 text-xs font-medium"
            >
              {t("查看定时巡检")}
            </button>
          }
        >
          {t(
            "当前有 {0} 条定时巡检因连续失败或额度耗尽已自动熔断暂停，请检查后端连通性与配额后恢复。",
            pausedSchedules
          )}
        </AlertBanner>
      )}

      {!notificationSettings && notificationSettingsError && (
        <AlertBanner
          tone="warn"
          title={t("加载通知与巡检配置失败")}
          actions={
            onRetryNotifications ? (
              <button
                type="button"
                onClick={() => void onRetryNotifications()}
                className="btn-secondary rounded-lg px-3.5 py-1.5 text-xs font-medium"
              >
                {t("重试")}
              </button>
            ) : undefined
          }
        >
          {notificationSettingsError}
        </AlertBanner>
      )}

      {/* Getting Started Checklist — Auto-collapsed when 4/4 pass */}
      {allChecksPassed && !showChecklistRows ? (
        <div className="flex items-center justify-between gap-3 rounded-xl border border-[var(--line)] bg-[var(--surface)] px-4 py-2.5 text-xs">
          <div className="flex min-w-0 items-center gap-2 text-[var(--ink-2)]">
            <CheckCircle2 className="h-4 w-4 shrink-0 text-[var(--ok)]" />
            <span className="truncate font-medium">
              {t("已完成全部 {0} 项检查", checklist.length)}
            </span>
          </div>
          <button
            type="button"
            onClick={() => setChecklistExpanded(true)}
            className="btn-ghost inline-flex shrink-0 items-center gap-1 rounded-lg px-2 py-1 text-xs font-medium text-[var(--muted)] hover:text-[var(--ink)]"
          >
            {t("展开")}
            <ChevronDown className="h-3.5 w-3.5" />
          </button>
        </div>
      ) : (
        <Card
          noPadding
          title={t("开箱检查清单")}
          subtitle={t(
            "已完成 {0}/{1} 项核心准备，缺失项可一键直达配置。",
            completedSteps,
            checklist.length
          )}
          actions={
            <div className="flex items-center gap-2 text-xs tabular-nums">
              <span
                className={`font-medium ${
                  allChecksPassed ? "text-[var(--ok)]" : "text-[var(--muted)]"
                }`}
              >
                {completedSteps}/{checklist.length}
              </span>
              {allChecksPassed && (
                <button
                  type="button"
                  onClick={() => setChecklistExpanded(false)}
                  className="btn-ghost inline-flex items-center gap-1 rounded-lg px-2 py-1 text-xs font-medium text-[var(--muted)] hover:text-[var(--ink)]"
                >
                  {t("收起")}
                  <ChevronUp className="h-3.5 w-3.5" />
                </button>
              )}
            </div>
          }
        >
          <div className="divide-y divide-[var(--line)]">
            {checklist.map((item) => (
              <div
                key={item.id}
                className="flex flex-col justify-between gap-2.5 px-4 py-3 transition-colors hover:bg-[var(--surface-2)]/30 sm:flex-row sm:items-center sm:px-5"
              >
                <div className="flex min-w-0 flex-1 items-start gap-2.5">
                  <span
                    className={`mt-0.5 shrink-0 ${
                      item.ok ? "text-[var(--ok)]" : "text-[var(--warn)]"
                    }`}
                  >
                    {item.ok ? (
                      <CheckCircle2 className="h-4 w-4" />
                    ) : (
                      <CircleAlert className="h-4 w-4" />
                    )}
                  </span>
                  <div className="min-w-0 flex-1">
                    <div className="text-sm font-medium text-[var(--ink)]">
                      {item.title}
                    </div>
                    <p className="mt-0.5 break-words text-xs leading-relaxed text-[var(--muted)]">
                      {item.desc}
                    </p>
                  </div>
                </div>
                <div className="flex shrink-0 justify-end">
                  <button
                    type="button"
                    onClick={() => navigateTo(item.target)}
                    className="btn-ghost inline-flex items-center gap-1 rounded-lg px-2.5 py-1.5 text-xs font-medium text-[var(--ink-2)] hover:text-[var(--ink)]"
                  >
                    {item.actionLabel}
                    <ArrowRight className="h-3.5 w-3.5" />
                  </button>
                </div>
              </div>
            ))}
          </div>
        </Card>
      )}
    </div>
  );
}
