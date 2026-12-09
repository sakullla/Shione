import React from "react";
import {
  ArrowRight,
  CheckCircle2,
  CircleAlert,
  Clock,
  Database,
  Globe,
  HardDrive,
  Radio,
  Server,
  Shield,
  Sparkles,
} from "lucide-react";
import { t } from "@/i18n";
import { formatDateTime, retentionLabel } from "@/lib/format";
import { navigateTo } from "@/lib/router";
import { Badge, Card, MetricStat } from "@/components/ui";
import type { AdminBackendDetail, SystemSettingsView } from "@/types/api";

export function AdminOverview({
  settings,
  backends,
}: {
  settings: SystemSettingsView;
  backends: AdminBackendDetail[];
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
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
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

        <div className="card-surface flex flex-col justify-between rounded-xl px-3.5 py-3 sm:px-4 sm:py-3.5">
          <div className="flex items-center justify-between gap-2 text-[11px] font-medium text-[var(--muted)]">
            <span>{t("运行集成")}</span>
            <Radio className="h-3.5 w-3.5" aria-hidden="true" />
          </div>
          <div className="mt-2 flex flex-wrap gap-1.5">
            <Badge tone={settings.runtime?.telegram_running ? "ok" : "neutral"}>
              Telegram
            </Badge>
            <Badge tone={settings.runtime?.compat_running ? "ok" : "neutral"}>
              Koipy
            </Badge>
            <Badge tone={settings.substore?.base_url ? "info" : "neutral"}>
              Sub-Store
            </Badge>
          </div>
          <div className="mt-2 flex items-center gap-1 text-[11px] text-[var(--muted)] tabular-nums">
            <Shield className="h-3 w-3 shrink-0" />
            <span>{t("单次最多 {0} 个后端", settings.task?.max_backends || 1)}</span>
          </div>
        </div>
      </div>

      {/* Getting Started Checklist */}
      <Card
        title={
          <span className="inline-flex items-center gap-2">
            <Sparkles className="h-4 w-4 text-[var(--brand)]" />
            {t("开箱检查清单")}
          </span>
        }
        subtitle={t(
          "已完成 {0}/{1} 项核心准备，缺失项可一键直达配置。",
          completedSteps,
          checklist.length
        )}
        actions={
          <div className="flex items-center gap-2 text-xs tabular-nums">
            <div className="h-1.5 w-20 overflow-hidden rounded-full bg-[var(--surface-2)]">
              <div
                className={`h-full rounded-full transition-[width] duration-300 ${
                  completedSteps === checklist.length
                    ? "bg-[var(--ok)]"
                    : "bg-[var(--brand)]"
                }`}
                style={{ width: `${checklistPct}%` }}
              />
            </div>
            <Badge tone={completedSteps === checklist.length ? "ok" : "brand"}>
              {completedSteps}/{checklist.length}
            </Badge>
          </div>
        }
      >
        <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
          {checklist.map((item) => (
            <div
              key={item.id}
              className={`flex flex-col justify-between gap-3 rounded-xl border p-3.5 transition-colors ${
                item.ok
                  ? "border-[var(--line)] bg-[var(--surface-2)]/30"
                  : "border-[var(--warn-line)] bg-[var(--warn-soft)]/30"
              }`}
            >
              <div className="flex items-start gap-2.5">
                {item.ok ? (
                  <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0 text-[var(--ok)]" />
                ) : (
                  <CircleAlert className="mt-0.5 h-4 w-4 shrink-0 text-[var(--warn)]" />
                )}
                <div className="min-w-0 flex-1">
                  <div className="text-[13px] font-semibold text-[var(--ink)]">
                    {item.title}
                  </div>
                  <p className="mt-0.5 break-words text-xs leading-relaxed text-[var(--muted)]">
                    {item.desc}
                  </p>
                </div>
              </div>
              <div className="flex justify-end">
                <button
                  type="button"
                  onClick={() => navigateTo(item.target)}
                  className="btn-secondary inline-flex items-center gap-1 rounded-lg px-2.5 py-1 text-xs font-medium"
                >
                  {item.actionLabel}
                  <ArrowRight className="h-3 w-3" />
                </button>
              </div>
            </div>
          ))}
        </div>
      </Card>

      {/* Retention Details & Geo DB Status */}
      <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
        <Card
          title={
            <span className="inline-flex items-center gap-2">
              <HardDrive className="h-4 w-4 text-[var(--brand)]" />
              {t("留存与清理状态")}
            </span>
          }
          actions={
            <button
              type="button"
              onClick={() => navigateTo("admin/members/retention")}
              className="btn-ghost inline-flex items-center gap-1 rounded-lg px-2 py-1 text-xs font-medium text-[var(--brand-ink)]"
            >
              {t("调整策略")}
              <ArrowRight className="h-3 w-3" />
            </button>
          }
        >
          <dl className="grid grid-cols-2 gap-3 text-xs">
            <div className="rounded-lg border border-[var(--line)] bg-[var(--surface-2)]/35 px-3 py-2">
              <dt className="text-[11px] text-[var(--muted)]">{t("留存周期")}</dt>
              <dd className="mt-0.5 font-semibold text-[var(--ink)]">
                {retentionLabel(retention?.days ?? 7)}
              </dd>
            </div>
            <div className="rounded-lg border border-[var(--line)] bg-[var(--surface-2)]/35 px-3 py-2">
              <dt className="text-[11px] text-[var(--muted)]">
                {t("落盘 / 内存临时")}
              </dt>
              <dd className="mt-0.5 font-semibold tabular-nums text-[var(--ink)]">
                {storedTasks} / {ephemeralTasks}
              </dd>
            </div>
            <div className="rounded-lg border border-[var(--line)] bg-[var(--surface-2)]/35 px-3 py-2">
              <dt className="text-[11px] text-[var(--muted)]">
                {t("最早落盘记录")}
              </dt>
              <dd className="mt-0.5 truncate tabular-nums text-[var(--ink-2)]">
                {retention?.oldest_task_at
                  ? formatDateTime(retention.oldest_task_at)
                  : "—"}
              </dd>
            </div>
            <div className="rounded-lg border border-[var(--line)] bg-[var(--surface-2)]/35 px-3 py-2">
              <dt className="text-[11px] text-[var(--muted)]">
                {t("最近清理")}
              </dt>
              <dd className="mt-0.5 truncate tabular-nums text-[var(--ink-2)]">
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
          title={
            <span className="inline-flex items-center gap-2">
              <Database className="h-4 w-4 text-[var(--brand)]" />
              {t("地理与 ASN 数据库状态")}
            </span>
          }
          actions={
            <Badge tone={geoReady ? "ok" : "warn"}>
              {geoLoadedCount}/{geoList.length}
            </Badge>
          }
        >
          {geoList.length === 0 ? (
            <p className="text-xs text-[var(--muted)]">
              {t("暂无地理数据库状态上报。")}
            </p>
          ) : (
            <div className="space-y-2">
              {geoList.map((g, i) => (
                <div
                  key={`${g.kind}-${i}`}
                  className="rounded-lg border border-[var(--line)] bg-[var(--surface-2)]/35 px-3 py-2.5 text-xs"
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
                      <Badge tone={g.source ? "ok" : "warn"}>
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
