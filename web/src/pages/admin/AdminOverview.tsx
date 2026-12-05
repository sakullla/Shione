import React from "react";
import {
  ArrowRight,
  CheckCircle2,
  CircleAlert,
  Database,
  Globe,
  Radio,
  Server,
  Shield,
  Sparkles,
} from "lucide-react";
import { t } from "@/i18n";
import { retentionLabel } from "@/lib/format";
import { navigateTo } from "@/lib/router";
import { Badge, Card } from "@/components/ui";
import type { AdminBackendDetail, SystemSettingsView } from "@/types/api";

export function AdminOverview({
  settings,
  backends,
}: {
  settings: SystemSettingsView;
  backends: AdminBackendDetail[];
}) {
  const onlineCount = backends.filter((b) => b.state === "online").length;
  const hasTargets =
    (settings.targets || []).length > 0 ||
    backends.some(
      (b) =>
        (b.targets || []).length > 0 ||
        b.kind === "remote" ||
        b.kind === "miaospeed"
    );
  const tgReady = Boolean(settings.runtime?.telegram_running);
  const geoReady =
    (settings.geo || []).length > 0 &&
    (settings.geo || []).every((g) => Boolean(g.source));

  const checklist = [
    {
      id: "backends",
      ok: onlineCount > 0,
      title: t("至少 1 个在线执行节点"),
      desc:
        onlineCount > 0
          ? t("当前已有 {0}/{1} 个节点在线。", onlineCount, backends.length)
          : t("接入反向 Agent、Koipy 节点或启用本机执行器后即可运行测速。"),
      actionLabel: t("配置执行节点"),
      target: "admin/backends",
    },
    {
      id: "targets",
      ok: hasTargets,
      title: t("基础检测目标已就绪"),
      desc: hasTargets
        ? t("已配置 {0} 条全局共享检测目标。", settings.targets?.length || 0)
        : t("尚未配置延迟、出口与流媒体检测目标，点击一键启用推荐预设。"),
      actionLabel: t("配置检测目标"),
      target: "admin/testing/targets",
    },
    {
      id: "telegram",
      ok: tgReady,
      title: t("Telegram Bot 接入"),
      desc: tgReady
        ? t("Bot 运行中{0}。", settings.telegram?.username ? ` (@${settings.telegram.username})` : "")
        : settings.runtime?.telegram_error
          ? settings.runtime.telegram_error
          : t("可选：填写 Bot Token 即可在 Telegram 私聊与群组直接发订阅测速。"),
      actionLabel: t("配置 Telegram"),
      target: "admin/integrations",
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

  return (
    <div className="space-y-5">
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
      >
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          {checklist.map((item) => (
            <div
              key={item.id}
              className={`flex flex-col justify-between gap-3 rounded-xl border p-4 ${
                item.ok
                  ? "border-[var(--line)] bg-[var(--surface-2)]/35"
                  : "border-[var(--warn-line)] bg-[var(--warn-soft)]/35"
              }`}
            >
              <div className="flex items-start gap-2.5">
                {item.ok ? (
                  <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0 text-[var(--ok)]" />
                ) : (
                  <CircleAlert className="mt-0.5 h-4 w-4 shrink-0 text-[var(--warn)]" />
                )}
                <div className="min-w-0">
                  <div className="text-sm font-semibold text-[var(--ink)]">
                    {item.title}
                  </div>
                  <p className="mt-0.5 text-xs leading-relaxed text-[var(--muted)]">
                    {item.desc}
                  </p>
                </div>
              </div>
              <div className="flex justify-end">
                <button
                  type="button"
                  onClick={() => navigateTo(item.target)}
                  className="btn-secondary inline-flex items-center gap-1 rounded-lg px-2.5 py-1.5 text-xs font-medium"
                >
                  {item.actionLabel}
                  <ArrowRight className="h-3 w-3" />
                </button>
              </div>
            </div>
          ))}
        </div>
      </Card>

      {/* Instance Health KPIs */}
      <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
        <div className="card-surface rounded-2xl p-4">
          <div className="flex items-center justify-between text-xs text-[var(--muted)]">
            <span>{t("执行节点")}</span>
            <Server className="h-4 w-4 text-[var(--brand)]" />
          </div>
          <div className="mt-2 text-2xl font-bold tabular-nums">
            {onlineCount}
            <span className="text-sm font-normal text-[var(--muted)]">
              {" "}
              / {backends.length}
            </span>
          </div>
          <div className="mt-1 text-xs text-[var(--muted)]">{t("在线 / 总计")}</div>
        </div>

        <div className="card-surface rounded-2xl p-4">
          <div className="flex items-center justify-between text-xs text-[var(--muted)]">
            <span>{t("检测能力")}</span>
            <Globe className="h-4 w-4 text-[var(--brand)]" />
          </div>
          <div className="mt-2 text-2xl font-bold tabular-nums">
            {(settings.targets?.length || 0) +
              (settings.custom_probes?.filter((p) => p.enabled).length || 0)}
          </div>
          <div className="mt-1 text-xs text-[var(--muted)]">
            {t(
              "{0} 基础目标 · {1} 自定义探测",
              settings.targets?.length || 0,
              settings.custom_probes?.length || 0
            )}
          </div>
        </div>

        <div className="card-surface rounded-2xl p-4">
          <div className="flex items-center justify-between text-xs text-[var(--muted)]">
            <span>{t("记录留存")}</span>
            <Database className="h-4 w-4 text-[var(--brand)]" />
          </div>
          <div className="mt-2 text-2xl font-bold tabular-nums">
            {settings.retention?.stored_tasks ?? 0}
          </div>
          <div className="mt-1 text-xs text-[var(--muted)]">
            {retentionLabel(settings.retention?.days ?? 7)}
          </div>
        </div>

        <div className="card-surface rounded-2xl p-4">
          <div className="flex items-center justify-between text-xs text-[var(--muted)]">
            <span>{t("运行集成")}</span>
            <Radio className="h-4 w-4 text-[var(--brand)]" />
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
          <div className="mt-2 text-xs text-[var(--muted)]">
            <Shield className="mr-1 inline h-3 w-3" />
            {t("单次最多 {0} 节点", settings.task?.max_backends || 1)}
          </div>
        </div>
      </div>
    </div>
  );
}
