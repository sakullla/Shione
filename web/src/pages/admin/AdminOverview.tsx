import React from "react";
import {
  ArrowRight,
  BellRing,
  CalendarClock,
  CheckCircle2,
  CircleAlert,
  Clock,
  Database,
  Globe,
  Layers,
  PauseCircle,
  Radio,
  Server,
  Shield,
} from "lucide-react";
import { t } from "@/i18n";
import { formatDateTime, retentionLabel } from "@/lib/format";
import { navigateTo } from "@/lib/router";
import { AlertBanner, Badge, Card, MetricStat } from "@/components/ui";
import type {
  AdminBackendDetail,
  NotificationSettingsView,
  SystemSettingsView,
} from "@/types/api";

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
  const onlineCount = backends.filter((b) => b.state === "online").length;
  const offlineCount = backends.length - onlineCount;
  const hiddenCount = backends.filter((b) => b.hidden).length;
  const onlinePct =
    backends.length > 0 ? Math.round((onlineCount / backends.length) * 100) : 0;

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
  const checklistPct = Math.round((completedSteps / checklist.length) * 100);

  return (
    <div className="space-y-5">
      {/* Instance Health Bento KPIs */}
      <div className="grid grid-cols-2 gap-3.5 xl:grid-cols-4">
        <MetricStat
          label={t("测速后端")}
          value={
            <span>
              {onlineCount}
              <span className="text-sm font-normal text-[var(--muted)]">
                {" "}
                / {backends.length}
              </span>
            </span>
          }
          icon={<Server className="h-3.5 w-3.5" />}
          tone={
            backends.length === 0
              ? "warn"
              : onlineCount === backends.length
                ? "ok"
                : onlineCount > 0
                  ? "brand"
                  : "bad"
          }
          progress={onlinePct}
          hint={
            hiddenCount > 0
              ? t("{0} 离线 · {1} 已隐藏", offlineCount, hiddenCount)
              : t("在线 / 总计")
          }
        />

        <MetricStat
          label={t("检测能力")}
          value={targetCount + enabledProbeCount}
          icon={<Globe className="h-3.5 w-3.5" />}
          tone={hasTargets ? "brand" : "warn"}
          hint={t(
            "{0} 基础目标 · {1} 自定义探测",
            targetCount,
            probeCount
          )}
        />

        <MetricStat
          label={t("记录留存")}
          value={storedTasks}
          icon={<Database className="h-3.5 w-3.5" />}
          tone={(retention?.days ?? 7) === 0 ? "info" : "neutral"}
          delta={retentionLabel(retention?.days ?? 7)}
          hint={
            ephemeralTasks > 0
              ? t("内存中临时任务：{0}", ephemeralTasks)
              : t("已落盘测试记录")
          }
        />

        <div className="card-surface flex flex-col justify-between rounded-xl px-4 py-3.5">
          <div className="flex items-center gap-1.5 text-xs font-medium text-[var(--muted)]">
            <Radio className="h-3.5 w-3.5 shrink-0 text-[var(--muted)]" aria-hidden="true" />
            <span className="truncate">{t("运行集成")}</span>
          </div>
          <div className="mt-2.5 flex flex-wrap gap-1.5">
            <Badge dot tone={settings.runtime?.telegram_running ? "ok" : "neutral"}>
              Telegram
            </Badge>
            <Badge dot tone={webhookActive ? "ok" : "neutral"}>
              Webhook
            </Badge>
            <Badge dot tone={settings.runtime?.compat_running ? "ok" : "neutral"}>
              Koipy
            </Badge>
            <Badge dot tone={settings.substore?.base_url ? "info" : "neutral"}>
              Sub-Store
            </Badge>
          </div>
          <div className="mt-2.5 flex items-center gap-1 text-[11.5px] text-[var(--muted)] tabular-nums">
            <Shield className="h-3 w-3 shrink-0" />
            <span>{t("单次最多 {0} 个后端", settings.task?.max_backends || 1)}</span>
          </div>
        </div>
      </div>

      {/* Subscriptions & Scheduled Inspections Runtime Overview */}
      {notificationSettings ? (
        <Card
          title={
            <span className="inline-flex items-center gap-2">
              <CalendarClock className="h-4 w-4 text-[var(--brand)]" />
              {t("订阅库与定时巡检运行概览")}
            </span>
          }
          subtitle={t(
            "全实例订阅源数量、周期巡检调度状态、连续失败熔断统计与异常告警通道就绪情况。"
          )}
          actions={
            <div className="flex flex-wrap items-center gap-2">
              <Badge dot tone={schedulesGlobalOn ? "ok" : "warn"}>
                {schedulesGlobalOn
                  ? t("全局巡检调度运行中")
                  : t("全局巡检已暂停")}
              </Badge>
              <button
                type="button"
                onClick={() => navigateTo("admin/integrations/notifications")}
                className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium"
              >
                {t("通知与巡检治理")}
                <ArrowRight className="h-3.5 w-3.5" />
              </button>
            </div>
          }
        >
          <div className="space-y-3.5">
            <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
              <div className="rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/45 px-3.5 py-3">
                <div className="flex items-center gap-1.5 text-[11px] font-medium text-[var(--muted)]">
                  <Layers className="h-3.5 w-3.5 text-[var(--brand)]" />
                  <span>{t("已保存订阅源")}</span>
                </div>
                <div className="mt-1.5 text-xl font-semibold tracking-tight tabular-nums text-[var(--ink)]">
                  {schedStats?.subscriptions_total ?? 0}
                </div>
                <div className="mt-0.5 text-[11px] text-[var(--muted)]">
                  {t("个人与群空间合计")}
                </div>
              </div>

              <div className="rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/45 px-3.5 py-3">
                <div className="flex items-center gap-1.5 text-[11px] font-medium text-[var(--muted)]">
                  <CalendarClock className="h-3.5 w-3.5 text-[var(--ok)]" />
                  <span>{t("运行中巡检计划")}</span>
                </div>
                <div className="mt-1.5 text-xl font-semibold tracking-tight tabular-nums text-[var(--ink)]">
                  {schedStats?.schedules_enabled ?? 0}
                  <span className="ml-1 text-xs font-normal text-[var(--muted)]">
                    / {schedStats?.schedules_total ?? 0}
                  </span>
                </div>
                <div className="mt-0.5 text-[11px] tabular-nums text-[var(--muted)]">
                  {t(
                    "最小间隔 {0} 分钟",
                    notificationSettings.min_cron_interval_minutes || 15
                  )}
                </div>
              </div>

              <div className="rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/45 px-3.5 py-3">
                <div className="flex items-center gap-1.5 text-[11px] font-medium text-[var(--muted)]">
                  <PauseCircle
                    className={`h-3.5 w-3.5 ${
                      (schedStats?.schedules_paused ?? 0) > 0
                        ? "text-[var(--warn)]"
                        : "text-[var(--muted)]"
                    }`}
                  />
                  <span>{t("熔断暂停计划")}</span>
                </div>
                <div
                  className={`mt-1.5 text-xl font-semibold tracking-tight tabular-nums ${
                    (schedStats?.schedules_paused ?? 0) > 0
                      ? "text-[var(--warn)]"
                      : "text-[var(--ink)]"
                  }`}
                >
                  {schedStats?.schedules_paused ?? 0}
                </div>
                <div className="mt-0.5 text-[11px] tabular-nums text-[var(--muted)]">
                  {t(
                    "连续失败 {0} 次自动熔断",
                    notificationSettings.max_consecutive_failures || 3
                  )}
                </div>
              </div>

              <div className="rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/45 px-3.5 py-3">
                <div className="flex items-center gap-1.5 text-[11px] font-medium text-[var(--muted)]">
                  <BellRing className="h-3.5 w-3.5 text-[var(--brand)]" />
                  <span>{t("异常告警通道")}</span>
                </div>
                <div className="mt-2 flex flex-wrap gap-1.5">
                  <Badge dot tone={tgNotifyActive ? "ok" : "neutral"}>
                    Telegram
                  </Badge>
                  <Badge dot tone={webhookActive ? "ok" : "neutral"}>
                    Webhook
                  </Badge>
                </div>
                <div className="mt-1.5 text-[11px] text-[var(--muted)]">
                  {tgNotifyActive || webhookActive
                    ? t("异常告警通道已就绪")
                    : t("暂未开启外部告警通道")}
                </div>
              </div>
            </div>

            {(schedStats?.schedules_paused ?? 0) > 0 && (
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
                  schedStats?.schedules_paused ?? 0
                )}
              </AlertBanner>
            )}
          </div>
        </Card>
      ) : notificationSettingsError ? (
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
      ) : null}

      {/* Getting Started Checklist */}
      <Card
        noPadding
        title={t("开箱检查清单")}
        subtitle={t(
          "已完成 {0}/{1} 项核心准备，缺失项可一键直达配置。",
          completedSteps,
          checklist.length
        )}
        actions={
          <div className="flex items-center gap-2.5 text-xs tabular-nums">
            <div className="h-1.5 w-20 overflow-hidden rounded-full bg-[var(--surface-2)]">
              <div
                className="h-full rounded-full transition-[width] duration-300"
                style={{
                  width: `${checklistPct}%`,
                  backgroundColor:
                    completedSteps === checklist.length
                      ? "var(--ok)"
                      : "var(--brand)",
                }}
              />
            </div>
            <Badge tone={completedSteps === checklist.length ? "ok" : "brand"}>
              {completedSteps}/{checklist.length}
            </Badge>
          </div>
        }
      >
        <div className="divide-y divide-[var(--line)]">
          {checklist.map((item) => (
            <div
              key={item.id}
              className="flex flex-col justify-between gap-3 px-4 py-3.5 transition-colors hover:bg-[var(--surface-2)]/30 sm:flex-row sm:items-center sm:px-5"
            >
              <div className="flex min-w-0 flex-1 items-start gap-3">
                <span
                  className={`mt-0.5 flex h-6 w-6 shrink-0 items-center justify-center rounded-md ${
                    item.ok
                      ? "bg-[var(--ok-soft)] text-[var(--ok)]"
                      : "bg-[var(--warn-soft)] text-[var(--warn)]"
                  }`}
                >
                  {item.ok ? (
                    <CheckCircle2 className="h-3.5 w-3.5" />
                  ) : (
                    <CircleAlert className="h-3.5 w-3.5" />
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
                  className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium"
                >
                  {item.actionLabel}
                  <ArrowRight className="h-3.5 w-3.5" />
                </button>
              </div>
            </div>
          ))}
        </div>
      </Card>

      {/* Retention Details & Geo DB Status */}
      <div className="grid grid-cols-1 gap-5 lg:grid-cols-2">
        <Card
          title={t("留存与清理状态")}
          actions={
            <button
              type="button"
              onClick={() => navigateTo("admin/members/retention")}
              className="btn-ghost inline-flex items-center gap-1 rounded-lg px-2.5 py-1 text-xs font-medium text-[var(--brand-ink)]"
            >
              {t("调整策略")}
              <ArrowRight className="h-3 w-3" />
            </button>
          }
        >
          <dl className="grid grid-cols-2 gap-3 text-xs">
            <div className="rounded-lg bg-[var(--surface-2)]/45 px-3 py-2.5">
              <dt className="text-[11px] text-[var(--muted)]">{t("留存周期")}</dt>
              <dd className="mt-1 font-semibold text-[var(--ink)]">
                {retentionLabel(retention?.days ?? 7)}
              </dd>
            </div>
            <div className="rounded-lg bg-[var(--surface-2)]/45 px-3 py-2.5">
              <dt className="text-[11px] text-[var(--muted)]">
                {t("落盘 / 内存临时")}
              </dt>
              <dd className="mt-1 font-semibold tabular-nums text-[var(--ink)]">
                {storedTasks} / {ephemeralTasks}
              </dd>
            </div>
            <div className="rounded-lg bg-[var(--surface-2)]/45 px-3 py-2.5">
              <dt className="text-[11px] text-[var(--muted)]">
                {t("最早落盘记录")}
              </dt>
              <dd className="mt-1 truncate tabular-nums text-[var(--ink-2)]">
                {retention?.oldest_task_at
                  ? formatDateTime(retention.oldest_task_at)
                  : "—"}
              </dd>
            </div>
            <div className="rounded-lg bg-[var(--surface-2)]/45 px-3 py-2.5">
              <dt className="text-[11px] text-[var(--muted)]">
                {t("最近清理")}
              </dt>
              <dd className="mt-1 truncate tabular-nums text-[var(--ink-2)]">
                {retention?.last_cleanup_at
                  ? t(
                      "{0}（清理 {1} 条）",
                      formatDateTime(retention.last_cleanup_at),
                      retention.last_purged_count ?? 0
                    )
                  : "—"}
              </dd>
            </div>
          </dl>
        </Card>

        <Card
          title={t("地理与 ASN 数据库状态")}
          actions={
            <Badge dot tone={geoReady ? "ok" : "warn"}>
              {geoLoadedCount}/{geoList.length}
            </Badge>
          }
        >
          {geoList.length === 0 ? (
            <p className="text-xs text-[var(--muted)]">
              {t("暂无地理数据库状态上报。")}
            </p>
          ) : (
            <div className="divide-y divide-[var(--line)]">
              {geoList.map((g, i) => (
                <div
                  key={`${g.kind}-${i}`}
                  className="py-2.5 text-xs first:pt-0 last:pb-0"
                >
                  <div className="flex items-center justify-between gap-2">
                    <span className="font-semibold uppercase tracking-wide text-[var(--ink)]">
                      {g.kind}
                    </span>
                    <div className="flex items-center gap-2">
                      {g.updated_at && (
                        <span className="inline-flex items-center gap-1 text-[11px] tabular-nums text-[var(--muted)]">
                          <Clock className="h-3 w-3" />
                          {formatDateTime(g.updated_at)}
                        </span>
                      )}
                      <Badge dot tone={g.source ? "ok" : "warn"}>
                        {g.source ? t("已加载") : t("未配置")}
                      </Badge>
                    </div>
                  </div>
                  <div
                    className={`mt-1 truncate font-mono text-[11px] ${
                      g.error && !g.source
                        ? "text-[var(--bad)]"
                        : "text-[var(--muted)]"
                    }`}
                    title={g.source || g.error || ""}
                  >
                    {g.source || g.error || "—"}
                  </div>
                </div>
              ))}
            </div>
          )}
        </Card>
      </div>
    </div>
  );
}
