import React, { useEffect, useRef, useState } from "react";
import {
  Clock,
  Database,
  Loader2,
  Palette,
  Shield,
  ShieldAlert,
  Trash2,
} from "lucide-react";
import { t } from "@/i18n";
import { useApp } from "@/context/AppContext";
import { useToast } from "@/context/ToastContext";
import { apiPost, apiPut } from "@/lib/api";
import { formatDateTime, retentionLabel } from "@/lib/format";
import {
  Badge,
  Card,
  MetricStat,
  Select,
  Toggle,
} from "@/components/ui";
import { ReportThemePicker } from "@/components/ReportThemePicker";
import type { ReportPreferences, SystemSettingsView } from "@/types/api";

const RETENTION_TILES = [
  { days: 0, label: "零存留", desc: "任务完成后不落盘，仅内存临时保留 15 分钟" },
  { days: 7, label: "7 天", desc: "默认推荐，自动清理过期任务记录" },
  { days: 30, label: "30 天", desc: "保留最近一个月的检测报告" },
  { days: -1, label: "永久保留", desc: "不自动过期删除任何记录" },
];

export function AdminReportRetentionTab({
  settings,
  onReload,
  focusRetention = false,
}: {
  settings: SystemSettingsView;
  onReload: () => Promise<void>;
  focusRetention?: boolean;
}) {
  const { refreshSystem } = useApp();
  const { toast, confirm } = useToast();
  const retentionRef = useRef<HTMLDivElement | null>(null);

  const [reportPrefs, setReportPrefs] = useState<ReportPreferences>(() => ({
    ...(settings.report_defaults || {}),
  }));
  const [savingReport, setSavingReport] = useState(false);

  const [retDays, setRetDays] = useState<number>(settings.retention?.days ?? 7);
  const [customDays, setCustomDays] = useState<string>(
    settings.retention?.days && settings.retention.days > 0
      ? String(settings.retention.days)
      : "14"
  );
  const [retSaving, setRetSaving] = useState(false);
  const [purging, setPurging] = useState(false);

  useEffect(() => {
    setReportPrefs({ ...(settings.report_defaults || {}) });
    setRetDays(settings.retention?.days ?? 7);
    if (settings.retention?.days && settings.retention.days > 0) {
      setCustomDays(String(settings.retention.days));
    }
  }, [settings]);

  useEffect(() => {
    if (focusRetention && retentionRef.current) {
      retentionRef.current.scrollIntoView({
        behavior: "smooth",
        block: "start",
      });
    }
  }, [focusRetention]);

  async function saveReportDefaults(e: React.FormEvent) {
    e.preventDefault();
    setSavingReport(true);
    try {
      await apiPut("/v1/admin/settings/report", reportPrefs);
      toast(t("默认报告外观已保存。"), "ok");
      await onReload();
    } catch (err) {
      toast(
        err instanceof Error ? err.message : t("保存默认外观失败"),
        "error"
      );
    } finally {
      setSavingReport(false);
    }
  }

  async function saveRetention(days: number) {
    if (!Number.isInteger(days) || days < -1 || days > 3650) {
      toast(t("保留天数需在 1–3650 之间，或选择零存留 / 永久保留。"), "error");
      return;
    }
    const currentDays = settings.retention?.days ?? 7;
    if (days === currentDays) return;

    const storedCount = settings.retention?.stored_tasks ?? 0;
    const isZero = days === 0;
    const isShortening =
      days > 0 &&
      (currentDays < 0 || (currentDays > 0 && days < currentDays));

    if (isZero) {
      const ok = await confirm({
        title: t("确认切换为零存留模式？"),
        message: t(
          "切换为零存留将立即清空数据库中的全部 {0} 条历史记录，且后续任务仅在内存中临时保留 15 分钟。此操作不可撤销！",
          storedCount
        ),
        confirmText: t("确认切换并清空历史"),
        danger: true,
      });
      if (!ok) return;
    } else if (isShortening) {
      const ok = await confirm({
        title: t("确认缩短留存周期至 {0} 天？", days),
        message: t(
          "当前策略为「{0}」，缩短至 {1} 天将立即永久清理超过 {1} 天的历史任务记录（当前共 {2} 条记录）。",
          retentionLabel(currentDays),
          days,
          storedCount
        ),
        confirmText: t("确认缩短并清理过期记录"),
        danger: true,
      });
      if (!ok) return;
    }

    setRetSaving(true);
    try {
      const res = await apiPut<{ purged?: number }>(
        "/v1/admin/settings/retention",
        { days }
      );
      setRetDays(days);
      toast(
        res.purged
          ? t("留存策略已更新，并清理了 {0} 条过期记录。", res.purged)
          : t("留存策略已更新。"),
        "ok"
      );
      await Promise.all([onReload(), refreshSystem()]);
    } catch (e) {
      toast(e instanceof Error ? e.message : t("保存留存策略失败"), "error");
    } finally {
      setRetSaving(false);
    }
  }

  async function purgeTasks(all: boolean) {
    const ok = await confirm({
      title: all ? t("立即清空全部测试记录") : t("立即清理过期测试记录"),
      message: all
        ? t("将永久删除数据库中所有已保存的测试记录与报告快照，此操作不可撤销！")
        : t("按当前留存策略立即清理已过期的测试记录。"),
      confirmText: all ? t("确认全部清空") : t("立即清理"),
      danger: all,
    });
    if (!ok) return;
    setPurging(true);
    try {
      const res = await apiPost<{ purged?: number }>(
        "/v1/admin/retention/purge",
        { all }
      );
      toast(t("已清理 {0} 条记录。", res.purged ?? 0), "ok");
      await onReload();
    } catch (e) {
      toast(e instanceof Error ? e.message : t("清理失败"), "error");
    } finally {
      setPurging(false);
    }
  }

  const retention = settings.retention;

  return (
    <div className="space-y-5">
      {/* Default Report Appearance */}
      <Card
        title={
          <span className="inline-flex items-center gap-2">
            <Palette className="h-4 w-4 text-[var(--brand)]" />
            {t("PNG 报告默认外观")}
          </span>
        }
        subtitle={t(
          "对全实例新生成的报告生效，用户个人偏好与 URL 参数优先级更高。"
        )}
      >
        <form onSubmit={saveReportDefaults} className="space-y-4">
          <div className="space-y-1.5 text-xs font-medium text-[var(--ink-2)]">
            <span>{t("默认主题")}</span>
            <ReportThemePicker
              ariaLabel={t("默认主题")}
              value={reportPrefs.theme || "light"}
              onChange={(v) => setReportPrefs((p) => ({ ...p, theme: v }))}
              compact
            />
          </div>
          <div className="grid grid-cols-1 gap-3.5 sm:grid-cols-2 lg:grid-cols-3">
            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("清晰度")}</span>
              <Select
                ariaLabel={t("清晰度")}
                value={reportPrefs.scale || 2}
                onChange={(v) => setReportPrefs((p) => ({ ...p, scale: v }))}
                options={[
                  { value: 2, label: "2x HiDPI" },
                  { value: 1, label: `1x ${t("标准")}` },
                ]}
              />
            </label>
            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("默认节点排序")}</span>
              <Select
                ariaLabel={t("默认节点排序")}
                value={reportPrefs.sort_by || "original"}
                onChange={(v) => setReportPrefs((p) => ({ ...p, sort_by: v }))}
                options={[
                  { value: "original", label: t("原始顺序") },
                  { value: "latency_asc", label: t("延迟从低到高") },
                  { value: "download_desc", label: t("下载速度从高到低") },
                  { value: "upload_desc", label: t("上传速度从高到低") },
                  { value: "unlocks_desc", label: t("解锁数量从多到少") },
                  { value: "name", label: t("节点名称") },
                ]}
              />
            </label>
            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("默认每页节点数（0 = 自动）")}</span>
              <input
                type="number"
                min={0}
                max={500}
                value={reportPrefs.page_size ?? 0}
                onChange={(e) =>
                  setReportPrefs((p) => ({
                    ...p,
                    page_size: Math.max(0, Number(e.target.value) || 0),
                  }))
                }
                className="field-input tabular-nums"
              />
            </label>
            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("默认标题")}</span>
              <input
                type="text"
                value={reportPrefs.title || ""}
                onChange={(e) =>
                  setReportPrefs((p) => ({ ...p, title: e.target.value }))
                }
                className="field-input"
              />
            </label>
            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("默认品牌名")}</span>
              <input
                type="text"
                value={reportPrefs.brand || ""}
                onChange={(e) =>
                  setReportPrefs((p) => ({ ...p, brand: e.target.value }))
                }
                placeholder="Shione"
                className="field-input"
              />
            </label>
            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("默认页脚")}</span>
              <input
                type="text"
                value={reportPrefs.footer || ""}
                onChange={(e) =>
                  setReportPrefs((p) => ({ ...p, footer: e.target.value }))
                }
                className="field-input"
              />
            </label>
          </div>

          <Toggle
            checked={Boolean(reportPrefs.mask_ip)}
            onChange={(v) => setReportPrefs((p) => ({ ...p, mask_ip: v }))}
            label={t("默认在报告中隐藏/脱敏 IP 地址")}
          />

          <div>
            <button
              type="submit"
              disabled={savingReport}
              className="btn-primary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-semibold"
            >
              {savingReport && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
              {t("保存默认外观")}
            </button>
          </div>
        </form>
      </Card>

      {/* Retention & Privacy */}
      <div ref={retentionRef} className="space-y-5 scroll-mt-16">
        <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
          <MetricStat
            compact
            label={t("已落盘记录")}
            value={retention?.stored_tasks ?? 0}
            tone="neutral"
            hint={retentionLabel(retention?.days ?? 7)}
          />
          <MetricStat
            compact
            label={t("内存临时任务")}
            value={retention?.ephemeral_tasks ?? 0}
            tone={(retention?.ephemeral_tasks ?? 0) > 0 ? "info" : "neutral"}
            hint={t("零存留 15 分钟内存缓存")}
          />
          <MetricStat
            compact
            label={t("最早落盘记录")}
            value={
              retention?.oldest_task_at
                ? formatDateTime(retention.oldest_task_at)
                : "—"
            }
            tone="neutral"
          />
          <MetricStat
            compact
            label={t("最近清理")}
            value={
              retention?.last_cleanup_at
                ? t("{0} 条", retention.last_purged_count ?? 0)
                : "—"
            }
            hint={
              retention?.last_cleanup_at
                ? formatDateTime(retention.last_cleanup_at)
                : t("尚未触发清理")
            }
            tone="neutral"
          />
        </div>

        <Card
          title={
            <span className="inline-flex items-center gap-2">
              <Shield className="h-4 w-4 text-[var(--brand)]" />
              {t("数据留存策略")}
            </span>
          }
          subtitle={t(
            "当前策略：{0} · 数据库现存 {1} 条记录",
            retentionLabel(retention?.days ?? 7),
            retention?.stored_tasks ?? 0
          )}
        >
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
            {RETENTION_TILES.map((tile) => {
              const active = retDays === tile.days;
              return (
                <button
                  key={tile.days}
                  type="button"
                  disabled={retSaving}
                  onClick={() => saveRetention(tile.days)}
                  className={`rounded-2xl border p-4 text-left transition-all ${
                    active
                      ? "border-[var(--brand)] bg-[var(--brand-soft)]/75 shadow-[var(--shadow-xs)] ring-1 ring-inset ring-[var(--brand-line)]"
                      : tile.days === 0
                        ? "border-[var(--line)] bg-[var(--surface)] hover:border-[var(--bad-line)]"
                        : "border-[var(--line)] bg-[var(--surface)] hover:border-[var(--line-strong)]"
                  }`}
                >
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-sm font-semibold text-[var(--ink)]">
                      {t(tile.label)}
                    </span>
                    {tile.days === 0 && !active && (
                      <Badge tone="warn">{t("清空历史")}</Badge>
                    )}
                  </div>
                  <div className="mt-1 text-xs leading-relaxed text-[var(--muted)]">
                    {t(tile.desc)}
                  </div>
                </button>
              );
            })}
          </div>

          <div className="mt-4 flex flex-wrap items-center gap-2 border-t border-[var(--line)] pt-4 text-xs">
            <span className="font-medium text-[var(--ink-2)]">
              {t("自定义保留天数（1–3650）")}：
            </span>
            <input
              type="number"
              min={1}
              max={3650}
              value={customDays}
              onChange={(e) => setCustomDays(e.target.value)}
              className="field-input w-28 py-1.5 text-xs tabular-nums"
            />
            <button
              type="button"
              disabled={retSaving}
              onClick={() => {
                const trimmed = customDays.trim();
                if (!trimmed || !/^\d+$/.test(trimmed)) {
                  toast(t("自定义保留天数需为 1–3650 之间的整数。"), "error");
                  return;
                }
                const days = Number(trimmed);
                if (!Number.isInteger(days) || days < 1 || days > 3650) {
                  toast(t("自定义保留天数需为 1–3650 之间的整数。"), "error");
                  return;
                }
                saveRetention(days);
              }}
              className="btn-secondary rounded-xl px-3 py-1.5 text-xs font-medium"
            >
              {t("应用天数")}
            </button>
          </div>
        </Card>

        {(settings.geo || []).length > 0 && (
          <Card
            title={
              <span className="inline-flex items-center gap-1.5">
                <Database className="h-4 w-4 text-[var(--brand)]" />
                {t("地理与 ASN 数据库状态")}
              </span>
            }
          >
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              {settings.geo!.map((g, i) => (
                <div
                  key={i}
                  className="rounded-2xl border border-[var(--line)] bg-[var(--surface-2)]/35 p-4 text-xs"
                >
                  <div className="flex items-center justify-between gap-2">
                    <span className="font-semibold uppercase text-[var(--ink)]">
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
                  >
                    {g.source || g.error || "—"}
                  </div>
                </div>
              ))}
            </div>
          </Card>
        )}

        <Card
          className="border-[var(--bad-line)]"
          title={
            <span className="inline-flex items-center gap-1.5 text-[var(--bad)]">
              <ShieldAlert className="h-4 w-4" />
              {t("隐私清理与危险操作")}
            </span>
          }
        >
          <div className="flex flex-wrap items-center gap-3">
            <button
              type="button"
              disabled={purging}
              onClick={() => purgeTasks(false)}
              className="btn-secondary rounded-xl px-4 py-2 text-xs font-medium"
            >
              {t("立即清理过期记录")}
            </button>
            <button
              type="button"
              disabled={purging}
              onClick={() => purgeTasks(true)}
              className="btn-danger inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-semibold"
            >
              <Trash2 className="h-3.5 w-3.5" />
              {t("立即清空全部测试记录")}
            </button>
          </div>
        </Card>
      </div>
    </div>
  );
}
